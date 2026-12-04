// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package jpegdata

import (
	"errors"
	"fmt"
	"io"
	"math"
)

// Decode parses a JPEG file into its quantised DCT coefficients and what
// writes the file again byte for byte. The JPEG it returns refers to
// data, which must not change while it is used.
//
// Decode takes untrusted input. A file that is malformed returns a
// FormatError, one that ends early io.ErrUnexpectedEOF, and a valid file
// that the model cannot hold an UnsupportedError: see the package
// documentation. A frame whose components take more than maxBlocks
// blocks of 64 coefficients, or a component more coefficients than an
// int counts, as a large frame may on a 32-bit platform, returns an
// UnsupportedError before they are allocated.
//
// Decode writes the JPEG it parsed with Encode and compares the output
// with data, so that Encode is known to write the file again: a file
// that it would not, which a coding choice that the model does not
// record makes, returns an UnsupportedError.
func Decode(data []byte, maxBlocks int) (*JPEG, error) {
	j, err := parse(data, maxBlocks, false)
	if err != nil {
		return nil, err
	}
	c := &compareWriter{want: data}
	if err := Encode(c, j); err != nil || c.n != len(data) {
		return nil, UnsupportedError("a file that the model does not write again byte for byte")
	}
	return j, nil
}

// FrameSize returns the width and the height of the frame of the JPEG
// file data, which it parses as Decode does up to the end of the frame
// header, without allocating the coefficients, so that a caller rejects
// a frame larger than it takes before Decode allocates them. It returns
// the errors that Decode returns for the segments that it parses, the
// frame header included, and for a file that has none.
func FrameSize(data []byte) (width, height int, err error) {
	j, err := parse(data, 0, true)
	if err != nil {
		return 0, 0, err
	}
	return j.Width, j.Height, nil
}

// errDiffers stops Encode once its output differs from the file.
var errDiffers = errors.New("jpegdata: output differs")

// compareWriter compares what is written to it with want.
type compareWriter struct {
	want []byte
	n    int
}

func (c *compareWriter) Write(p []byte) (int, error) {
	if len(p) > len(c.want)-c.n || string(p) != string(c.want[c.n:c.n+len(p)]) {
		return 0, errDiffers
	}
	c.n += len(p)
	return len(p), nil
}

// parser holds the state of the parsing of a file.
type parser struct {
	j         *JPEG
	data      []byte
	pos       int
	maxBlocks int
	// headerOnly stops the parsing at the end of the frame header, before
	// the coefficients are allocated.
	headerOnly bool

	sof bool
	// progressive caches whether the frame header is SOF2, which every
	// scan reads, rather than JPEG.Progressive looking for it each time.
	progressive bool
	dri         bool
	dc, ac      [4]*huffmanCode // the Huffman tables of each destination
	tq          [4]bool         // the quantisation tables defined
	coded       [][64]int8      // the Al of the last scan of each coefficient of each component, or -1
	padding     []byte
	anyZeroP    bool
}

// isMarker reports whether 0xff followed by b is a marker that starts a
// segment or stands alone, as opposed to bytes between segments: 0xff
// fill bytes before a marker (T.81, Section B.1.1.2), and codes that
// T.81 reserves or that do not start a segment after SOI, which libjxl's
// reader also takes as such bytes (FindNextMarker in
// lib/jxl/jpeg/enc_jpeg_data_reader.cc). Unlike libjxl's reader, every
// marker of a coding process or segment that T.81 defines is a marker,
// so that one the package does not support is rejected rather than
// skipped.
func isMarker(b byte) bool {
	return b >= 0xc0 && b != markerSOI && b != 0xff
}

// parse parses data, or with headerOnly only up to the end of the frame
// header, which returns the JPEG of the frame header and the segments
// before it.
func parse(data []byte, maxBlocks int, headerOnly bool) (*JPEG, error) {
	if len(data) < 2 || data[0] != 0xff || data[1] != markerSOI {
		return nil, FormatError("missing SOI marker")
	}
	p := &parser{j: &JPEG{}, data: data, pos: 2, maxBlocks: maxBlocks, headerOnly: headerOnly}
	j := p.j
	for {
		start := p.pos
		for p.pos+1 < len(data) && (data[p.pos] != 0xff || !isMarker(data[p.pos+1])) {
			p.pos++
		}
		if p.pos > start {
			j.Markers = append(j.Markers, MarkerData)
			j.InterMarker = append(j.InterMarker, data[start:p.pos])
		}
		if p.pos+1 >= len(data) {
			return nil, io.ErrUnexpectedEOF
		}
		m := data[p.pos+1]
		p.pos += 2
		if err := p.marker(m); err != nil {
			return nil, err
		}
		j.Markers = append(j.Markers, m)
		if headerOnly && p.sof {
			return j, nil
		}
		if m == markerEOI {
			break
		}
	}
	if !p.sof {
		return nil, FormatError("missing frame header")
	}
	if len(j.Scans) == 0 {
		return nil, FormatError("missing scan")
	}
	for _, c := range j.Components {
		// libjxl's reader looks for the table of a component anywhere in
		// the file (FixupIndexes); T.81 wants it before the first scan
		// of the component (Section B.2.4.1).
		if !p.tq[c.Tq] {
			return nil, FormatError("component of an undefined quantisation table")
		}
	}
	j.Tail = data[p.pos:]
	if p.anyZeroP {
		j.PaddingBits = p.padding
	}
	return j, nil
}

// marker parses the segment of marker m, whose code is before p.pos.
func (p *parser) marker(m byte) error {
	switch {
	case m == markerSOF0 || m == markerSOF1 || m == markerSOF2:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		p.progressive = m == markerSOF2
		return p.frame(seg)
	case m == markerDHT:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		return p.huffmanTables(seg)
	case m == markerDQT:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		return p.quantTables(seg)
	case m == markerDRI:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		if len(seg) != 2 {
			return FormatError("DRI segment of a wrong length")
		}
		if p.dri {
			// T.81 lets a DRI segment change the interval between
			// scans; libjxl's JPEGData holds one.
			return UnsupportedError("more than one DRI segment")
		}
		p.dri = true
		p.j.RestartInterval = int(seg[0])<<8 | int(seg[1])
		return nil
	case m == markerSOS:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		return p.scan(seg)
	case m >= markerAPP0 && m <= markerAPP0+15:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		p.j.Apps = append(p.j.Apps, seg)
		return nil
	case m == markerCOM:
		seg, err := p.segment()
		if err != nil {
			return err
		}
		p.j.Comments = append(p.j.Comments, seg)
		return nil
	case m >= markerRST0 && m <= markerRST0+7, m == markerEOI:
		// An RSTn marker outside a scan stands alone, as libjxl's reader
		// keeps it.
		return nil
	case m == 0xcc:
		return UnsupportedError("arithmetic coding")
	case m == 0xdc:
		return UnsupportedError("DNL marker")
	case m == 0xde || m == 0xdf:
		return UnsupportedError("hierarchical process")
	case m == 0xc8 || m >= 0xf0 && m <= 0xfd:
		return UnsupportedError(fmt.Sprintf("reserved marker 0x%02x", m))
	case m >= 0xc0 && m <= 0xcf:
		// SOF3, SOF5 to SOF7, SOF9 to SOF11 and SOF13 to SOF15 (Table
		// B.1): lossless, hierarchical and arithmetic-coded frames.
		return UnsupportedError(fmt.Sprintf("coding process of SOF marker 0x%02x", m))
	}
	return FormatError(fmt.Sprintf("unexpected marker 0x%02x", m))
}

// segment returns the parameters of the segment at p.pos, after its
// length, and moves past it.
func (p *parser) segment() ([]byte, error) {
	if p.pos+2 > len(p.data) {
		return nil, io.ErrUnexpectedEOF
	}
	n := int(p.data[p.pos])<<8 | int(p.data[p.pos+1])
	if n < 2 {
		return nil, FormatError("segment length below 2")
	}
	if n > len(p.data)-p.pos {
		return nil, io.ErrUnexpectedEOF
	}
	seg := p.data[p.pos+2 : p.pos+n]
	p.pos += n
	return seg, nil
}

// frame parses a frame header (T.81, Section B.2.2) and allocates the
// coefficients of its components.
func (p *parser) frame(seg []byte) error {
	if p.sof {
		return FormatError("more than one frame header")
	}
	p.sof = true
	if len(seg) < 6 {
		return FormatError("frame header too short")
	}
	if seg[0] != 8 {
		return UnsupportedError(fmt.Sprintf("samples of %d bits", seg[0]))
	}
	j := p.j
	j.Height = int(seg[1])<<8 | int(seg[2])
	j.Width = int(seg[3])<<8 | int(seg[4])
	nf := int(seg[5])
	if j.Height == 0 {
		return UnsupportedError("DNL marker")
	}
	if j.Width == 0 {
		return FormatError("frame of width 0")
	}
	if nf == 0 {
		return FormatError("frame of no components")
	}
	if nf > 4 {
		return UnsupportedError(fmt.Sprintf("frame of %d components", nf))
	}
	if len(seg) != 6+3*nf {
		return FormatError("frame header of a wrong length")
	}
	j.Components = make([]Component, nf)
	for i := range j.Components {
		b := seg[6+3*i:]
		c := &j.Components[i]
		c.ID, c.H, c.V, c.Tq = int(b[0]), int(b[1]>>4), int(b[1]&15), int(b[2])
		for _, d := range j.Components[:i] {
			if d.ID == c.ID {
				return FormatError("two components of the same identifier")
			}
		}
		if c.H < 1 || c.H > 4 || c.V < 1 || c.V > 4 {
			return FormatError("sampling factor out of range")
		}
		if c.Tq > 3 {
			return FormatError("quantisation table destination out of range")
		}
	}
	if p.headerOnly {
		return nil
	}
	mx, my, _, _ := mcus(j.Width, j.Height, j.Components)
	total := 0
	for i := range j.Components {
		c := &j.Components[i]
		c.BlocksX, c.BlocksY = mx*c.H, my*c.V
		n := c.BlocksX * c.BlocksY
		// On a 32-bit platform the coefficients of a frame of up to
		// 65535 × 65535 samples may not be counted in an int, whatever
		// the limit of the caller.
		if n > math.MaxInt/64 {
			return UnsupportedError("frame of more coefficients than an int counts")
		}
		total += n
	}
	if total > p.maxBlocks {
		return UnsupportedError(fmt.Sprintf("frame of %d blocks, more than %d", total, p.maxBlocks))
	}
	for i := range j.Components {
		c := &j.Components[i]
		c.Coeffs = make([]int16, c.BlocksX*c.BlocksY*64)
	}
	p.coded = make([][64]int8, nf)
	for i := range p.coded {
		for k := range p.coded[i] {
			p.coded[i][k] = -1
		}
	}
	return nil
}

// huffmanTables parses a DHT segment (T.81, Section B.2.4.2). An empty
// one, which libjxl's reader accepts, holds no table.
func (p *parser) huffmanTables(seg []byte) error {
	tables := []HuffmanTable{}
	for len(seg) > 0 {
		if len(seg) < 17 {
			return FormatError("DHT segment too short")
		}
		t := HuffmanTable{Tc: int(seg[0] >> 4), Th: int(seg[0] & 15)}
		if t.Tc > 1 || t.Th > 3 {
			return FormatError("Huffman table class or destination out of range")
		}
		n := 0
		for i := range t.Counts {
			t.Counts[i] = seg[1+i]
			n += int(seg[1+i])
		}
		if len(seg) < 17+n {
			return FormatError("DHT segment too short")
		}
		t.Values = seg[17 : 17+n]
		h, err := buildHuffman(&t)
		if err != nil {
			return err
		}
		if t.Tc == 0 {
			p.dc[t.Th] = h
		} else {
			p.ac[t.Th] = h
		}
		tables = append(tables, t)
		seg = seg[17+n:]
	}
	p.j.HuffmanTables = append(p.j.HuffmanTables, tables)
	return nil
}

// quantTables parses a DQT segment (T.81, Section B.2.4.1).
func (p *parser) quantTables(seg []byte) error {
	if len(seg) == 0 {
		// libjxl's reader rejects it (ProcessDQT).
		return FormatError("DQT segment of no tables")
	}
	var tables []QuantTable
	for len(seg) > 0 {
		t := QuantTable{Pq: int(seg[0] >> 4), Tq: int(seg[0] & 15)}
		if t.Pq > 1 || t.Tq > 3 {
			return FormatError("quantisation table precision or destination out of range")
		}
		size := 64 * (1 + t.Pq)
		if len(seg) < 1+size {
			return FormatError("DQT segment too short")
		}
		for i := range 64 {
			v := uint16(seg[1+i])
			if t.Pq == 1 {
				v = uint16(seg[1+2*i])<<8 | uint16(seg[2+2*i])
			}
			if v == 0 {
				return FormatError("quantisation value of 0")
			}
			t.Values[zigzag[i]] = v
		}
		p.tq[t.Tq] = true
		tables = append(tables, t)
		seg = seg[1+size:]
	}
	p.j.QuantTables = append(p.j.QuantTables, tables)
	return nil
}

// scan parses a scan header (T.81, Section B.2.3) and decodes the coded
// data that follows it.
func (p *parser) scan(seg []byte) error {
	j := p.j
	if !p.sof {
		return FormatError("scan before the frame header")
	}
	if len(seg) < 1 {
		return FormatError("scan header too short")
	}
	ns := int(seg[0])
	if ns < 1 || ns > len(j.Components) {
		return FormatError("scan of a wrong number of components")
	}
	if len(seg) != 4+2*ns {
		return FormatError("scan header of a wrong length")
	}
	s := Scan{Components: make([]ScanComponent, ns)}
	for i := range s.Components {
		id := int(seg[1+2*i])
		ci := -1
		for k, c := range j.Components {
			if c.ID == id {
				ci = k
			}
		}
		if ci < 0 {
			return FormatError("scan of a component not in the frame")
		}
		for _, d := range s.Components[:i] {
			if d.Component == ci {
				return FormatError("scan of a component twice")
			}
		}
		s.Components[i] = ScanComponent{Component: ci, Td: int(seg[2+2*i] >> 4), Ta: int(seg[2+2*i] & 15)}
		if s.Components[i].Td > 3 || s.Components[i].Ta > 3 {
			return FormatError("Huffman table destination out of range")
		}
	}
	b := seg[1+2*ns:]
	s.Ss, s.Se, s.Ah, s.Al = int(b[0]), int(b[1]), int(b[2]>>4), int(b[2]&15)
	progressive := p.progressive
	if err := checkScan(&s, progressive); err != nil {
		return err
	}
	var dc, ac [4]*huffmanCode
	for i, sc := range s.Components {
		// libjxl's reader wants a DC table for every scan that starts
		// at the DC coefficient and an AC table for every scan that
		// ends past it (ProcessSOS), and the scans of a sequential frame
		// decode with both.
		if s.Ss == 0 || !progressive {
			if dc[i] = p.dc[sc.Td]; dc[i] == nil {
				return FormatError("scan of an undefined DC Huffman table")
			}
		}
		if s.Se > 0 || !progressive {
			if ac[i] = p.ac[sc.Ta]; ac[i] == nil {
				return FormatError("scan of an undefined AC Huffman table")
			}
		}
		coded := &p.coded[sc.Component]
		if !progressive {
			// Section B.2.3: a sequential frame codes each component in
			// one scan.
			if coded[0] != -1 {
				return FormatError("component in more than one scan")
			}
			coded[0] = 0
		} else {
			for k := s.Ss; k <= s.Se; k++ {
				// Section G.1.1.1.2: each scan after the first of a
				// coefficient lowers its Al by one.
				if s.Ah == 0 && coded[k] != -1 || s.Ah != 0 && int(coded[k]) != s.Ah {
					return FormatError("scans out of the order of successive approximation")
				}
				coded[k] = int8(s.Al)
			}
		}
	}
	ri := 0
	if p.dri {
		ri = j.RestartInterval
	}
	j.Scans = append(j.Scans, s)
	sp := &j.Scans[len(j.Scans)-1]
	n := len(p.padding)
	pos, padding, err := decodeScan(j, sp, progressive, p.data, p.pos, dc, ac, ri, p.padding)
	if err != nil {
		return err
	}
	for _, bit := range padding[n:] {
		if bit == 0 {
			p.anyZeroP = true
		}
	}
	p.padding, p.pos = padding, pos
	return nil
}

// checkScan checks the parameters of a scan header, of a frame coded by
// the progressive process if progressive is set, for parsing and for
// writing alike; when writing, they come from a JPEG that may have been
// built from untrusted data, so none may be negative either. Every scan
// has its spectral selection within the 64 coefficients, as libjxl's
// reader wants (ProcessSOS). A progressive
// scan follows T.81, Section G.1.1.1: a DC scan codes no AC coefficient,
// an AC scan codes one component, and a refinement lowers Al by one.
// libjxl's reader also caps Al at 10 (ProcessScan).
func checkScan(s *Scan, progressive bool) error {
	if s.Ss < 0 || s.Ss > s.Se || s.Se > 63 || s.Ah < 0 || s.Ah > 15 || s.Al < 0 || s.Al > 15 || len(s.Components) == 0 || len(s.Components) > 4 {
		return FormatError("scan parameters out of range")
	}
	if !progressive {
		return nil
	}
	if s.Ss == 0 && s.Se != 0 {
		return FormatError("progressive scan of DC and AC coefficients")
	}
	if s.Ss > 0 && len(s.Components) != 1 {
		return FormatError("progressive AC scan of more than one component")
	}
	if s.Ah != 0 && s.Al != s.Ah-1 {
		return FormatError("refinement scan that does not lower Al by one")
	}
	if s.Al > 13 {
		return FormatError("Al above 13")
	}
	if s.Al > 10 {
		return UnsupportedError("Al above 10")
	}
	return nil
}
