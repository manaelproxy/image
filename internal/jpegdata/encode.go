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
	"fmt"
	"io"
	"math"
)

// Encode writes the JPEG file that j describes. A JPEG that Decode
// returns is written as the file it was parsed from, byte for byte; the
// coding choices that the model leaves to the writer are made as
// libjxl's writer makes them (lib/jxl/jpeg/dec_jpeg_data_writer.cc), so
// that a JPEG reconstructed from a JPEG XL file is written as libjxl
// writes it.
//
// Encode returns a FormatError, without panicking, for a JPEG that it
// cannot write: a marker without its segment, a segment that no marker
// writes, parameters out of range or that the scans of a progressive
// frame do not allow, a coefficient that a Huffman table of its scan does
// not code, or padding bits that are not as many as the file needs. It
// does not check what only reading the file would: a JPEG of scans in an
// order that T.81 does not allow is written as it is.
func Encode(w io.Writer, j *JPEG) error {
	e := &encoder{w: w, j: j}
	if err := e.check(); err != nil {
		return err
	}
	e.buf = append(e.buf, 0xff, markerSOI)
	if err := e.markers(); err != nil {
		return err
	}
	if len(e.padding) != 0 {
		return FormatError("more padding bits than the file has")
	}
	return e.flush()
}

// encoder holds the state of the writing of a file.
type encoder struct {
	w   io.Writer
	j   *JPEG
	buf []byte
	err error

	dc, ac [4]*huffmanCode
	dri    bool
	// progressive caches whether the frame header is SOF2, which every
	// block of every scan reads.
	progressive bool
	padding     []byte // the padding bits still to write, or nil for ones
}

// flushSize is the size of output that the encoder holds before it
// writes it.
const flushSize = 1 << 16

// flush writes the output held.
func (e *encoder) flush() error {
	if e.err == nil && len(e.buf) > 0 {
		_, e.err = e.w.Write(e.buf)
		e.buf = e.buf[:0]
	}
	return e.err
}

// check checks the frame of j, which every scan depends on.
func (e *encoder) check() error {
	j := e.j
	if j.Width < 1 || j.Width > 65535 || j.Height < 1 || j.Height > 65535 {
		return FormatError("frame size out of range")
	}
	if len(j.Components) < 1 || len(j.Components) > 4 {
		return FormatError("frame of a wrong number of components")
	}
	for i, c := range j.Components {
		if c.ID < 0 || c.ID > 255 || c.H < 1 || c.H > 4 || c.V < 1 || c.V > 4 || c.Tq < 0 || c.Tq > 3 {
			return FormatError("component parameters out of range")
		}
		for _, d := range j.Components[:i] {
			if d.ID == c.ID {
				return FormatError("two components of the same identifier")
			}
		}
	}
	// The sampling factors are checked before they size the MCUs, so
	// that none can overflow 8·Hmax.
	mx, my, _, _ := mcus(j.Width, j.Height, j.Components)
	for _, c := range j.Components {
		// The number of coefficients is checked not to overflow an
		// int, as it may on a 32-bit platform, before it is compared.
		if c.BlocksX != mx*c.H || c.BlocksY != my*c.V || c.BlocksX*c.BlocksY > math.MaxInt/64 || len(c.Coeffs) != c.BlocksX*c.BlocksY*64 {
			return FormatError("component of the wrong number of blocks")
		}
	}
	if j.RestartInterval < 0 || j.RestartInterval > 65535 {
		return FormatError("restart interval out of range")
	}
	for _, b := range j.PaddingBits {
		if b > 1 {
			return FormatError("padding bit other than 0 or 1")
		}
	}
	if j.PaddingBits != nil {
		e.padding = j.PaddingBits
	}
	return nil
}

// markers writes the segments that j.Markers lists.
func (e *encoder) markers() error {
	j := e.j
	var apps, coms, dqts, dhts, scans, data int
	sof := false
	for i, m := range j.Markers {
		if len(e.buf) >= flushSize {
			if err := e.flush(); err != nil {
				return err
			}
		}
		switch {
		case m == MarkerData:
			if data >= len(j.InterMarker) {
				return FormatError("more MarkerData markers than bytes between segments")
			}
			e.buf = append(e.buf, j.InterMarker[data]...)
			data++
		case m == markerSOF0 || m == markerSOF1 || m == markerSOF2:
			if sof {
				return FormatError("more than one frame header")
			}
			sof = true
			e.progressive = m == markerSOF2
			e.frame(m)
		case m == markerDHT:
			if dhts >= len(j.HuffmanTables) {
				return FormatError("more DHT markers than DHT segments")
			}
			if err := e.huffmanTables(j.HuffmanTables[dhts]); err != nil {
				return err
			}
			dhts++
		case m == markerDQT:
			if dqts >= len(j.QuantTables) {
				return FormatError("more DQT markers than DQT segments")
			}
			if err := e.quantTables(j.QuantTables[dqts]); err != nil {
				return err
			}
			dqts++
		case m == markerDRI:
			if e.dri {
				return FormatError("more than one DRI segment")
			}
			e.dri = true
			ri := j.RestartInterval
			e.buf = append(e.buf, 0xff, markerDRI, 0, 4, byte(ri>>8), byte(ri))
		case m == markerSOS:
			if !sof {
				return FormatError("scan before the frame header")
			}
			if scans >= len(j.Scans) {
				return FormatError("more SOS markers than scans")
			}
			if err := e.scan(&j.Scans[scans]); err != nil {
				return err
			}
			scans++
		case m >= markerAPP0 && m <= markerAPP0+15:
			if apps >= len(j.Apps) {
				return FormatError("more APPn markers than APPn segments")
			}
			if err := e.segment(m, j.Apps[apps]); err != nil {
				return err
			}
			apps++
		case m == markerCOM:
			if coms >= len(j.Comments) {
				return FormatError("more COM markers than COM segments")
			}
			if err := e.segment(m, j.Comments[coms]); err != nil {
				return err
			}
			coms++
		case m >= markerRST0 && m <= markerRST0+7:
			e.buf = append(e.buf, 0xff, m)
		case m == markerEOI:
			if i != len(j.Markers)-1 {
				return FormatError("markers after EOI")
			}
			e.buf = append(e.buf, 0xff, markerEOI)
			e.buf = append(e.buf, j.Tail...)
		default:
			return FormatError(fmt.Sprintf("marker 0x%02x", m))
		}
	}
	if len(j.Markers) == 0 || j.Markers[len(j.Markers)-1] != markerEOI {
		return FormatError("missing EOI marker")
	}
	if !sof || scans == 0 {
		return FormatError("missing frame header or scan")
	}
	if apps != len(j.Apps) || coms != len(j.Comments) || dqts != len(j.QuantTables) || dhts != len(j.HuffmanTables) || scans != len(j.Scans) || data != len(j.InterMarker) {
		return FormatError("segments that no marker writes")
	}
	return nil
}

// segment writes an APPn or COM segment.
func (e *encoder) segment(m byte, payload []byte) error {
	n := len(payload) + 2
	if n > 65535 {
		return FormatError("segment longer than 65535 bytes")
	}
	e.buf = append(e.buf, 0xff, m, byte(n>>8), byte(n))
	e.buf = append(e.buf, payload...)
	return nil
}

// frame writes the frame header (T.81, Section B.2.2).
func (e *encoder) frame(m byte) {
	j := e.j
	n := 8 + 3*len(j.Components)
	e.buf = append(e.buf, 0xff, m, byte(n>>8), byte(n), 8,
		byte(j.Height>>8), byte(j.Height), byte(j.Width>>8), byte(j.Width), byte(len(j.Components)))
	for _, c := range j.Components {
		e.buf = append(e.buf, byte(c.ID), byte(c.H<<4|c.V), byte(c.Tq))
	}
}

// huffmanTables writes a DHT segment (T.81, Section B.2.4.2) and makes
// its tables those of their destinations.
func (e *encoder) huffmanTables(tables []HuffmanTable) error {
	n := 2
	for i := range tables {
		n += 17 + len(tables[i].Values)
	}
	if n > 65535 {
		return FormatError("DHT segment longer than 65535 bytes")
	}
	e.buf = append(e.buf, 0xff, markerDHT, byte(n>>8), byte(n))
	for i := range tables {
		t := &tables[i]
		if t.Tc < 0 || t.Tc > 1 || t.Th < 0 || t.Th > 3 {
			return FormatError("Huffman table class or destination out of range")
		}
		h, err := buildHuffman(t)
		if err != nil {
			return err
		}
		if t.Tc == 0 {
			e.dc[t.Th] = h
		} else {
			e.ac[t.Th] = h
		}
		e.buf = append(e.buf, byte(t.Tc<<4|t.Th))
		e.buf = append(e.buf, t.Counts[:]...)
		e.buf = append(e.buf, t.Values...)
	}
	return nil
}

// quantTables writes a DQT segment (T.81, Section B.2.4.1).
func (e *encoder) quantTables(tables []QuantTable) error {
	if len(tables) == 0 {
		return FormatError("DQT segment of no tables")
	}
	n := 2
	for i := range tables {
		n += 1 + 64*(1+tables[i].Pq)
	}
	if n > 65535 {
		return FormatError("DQT segment longer than 65535 bytes")
	}
	e.buf = append(e.buf, 0xff, markerDQT, byte(n>>8), byte(n))
	for i := range tables {
		t := &tables[i]
		if t.Pq < 0 || t.Pq > 1 || t.Tq < 0 || t.Tq > 3 {
			return FormatError("quantisation table precision or destination out of range")
		}
		e.buf = append(e.buf, byte(t.Pq<<4|t.Tq))
		for k := range 64 {
			v := t.Values[zigzag[k]]
			if v == 0 || t.Pq == 0 && v > 255 {
				return FormatError("quantisation value out of range")
			}
			if t.Pq == 1 {
				e.buf = append(e.buf, byte(v>>8))
			}
			e.buf = append(e.buf, byte(v))
		}
	}
	return nil
}

// scan writes a scan header (T.81, Section B.2.3) and the coded data of
// the scan.
func (e *encoder) scan(s *Scan) error {
	j := e.j
	progressive := e.progressive
	if err := checkScan(s, progressive); err != nil {
		if _, ok := err.(UnsupportedError); ok {
			return FormatError(string(err.(UnsupportedError)))
		}
		return err
	}
	var dc, ac [4]*huffmanCode
	n := 6 + 2*len(s.Components)
	e.buf = append(e.buf, 0xff, markerSOS, byte(n>>8), byte(n), byte(len(s.Components)))
	for i, sc := range s.Components {
		if sc.Component < 0 || sc.Component >= len(j.Components) || sc.Td < 0 || sc.Td > 3 || sc.Ta < 0 || sc.Ta > 3 {
			return FormatError("scan component out of range")
		}
		for _, d := range s.Components[:i] {
			if d.Component == sc.Component {
				return FormatError("scan of a component twice")
			}
		}
		if s.Ss == 0 || !progressive {
			if dc[i] = e.dc[sc.Td]; dc[i] == nil {
				return FormatError("scan of an undefined DC Huffman table")
			}
		}
		if s.Se > 0 || !progressive {
			if ac[i] = e.ac[sc.Ta]; ac[i] == nil {
				return FormatError("scan of an undefined AC Huffman table")
			}
		}
		e.buf = append(e.buf, byte(j.Components[sc.Component].ID), byte(sc.Td<<4|sc.Ta))
	}
	e.buf = append(e.buf, byte(s.Ss), byte(s.Se), byte(s.Ah<<4|s.Al))
	ri := 0
	if e.dri {
		ri = j.RestartInterval
	}
	return e.encodeScan(s, dc, ac, ri)
}
