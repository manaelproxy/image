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

package jxl

import (
	"errors"
	"fmt"
	"io"

	"manael.org/x/image/internal/brotli"
	"manael.org/x/image/internal/jpegdata"
)

// This file reads the JPEG bitstream reconstruction data of a 'jbrd' box
// (Sneyers et al. 2025, Section 2.4.3), which jbrdenc.go writes: the
// fields of libjxl's JPEGData, in the order and with the codings of
// JPEGData::VisitFields in lib/jxl/jpeg/jpeg_data.cc and with the checks
// that its reader makes, and then a Brotli stream (RFC 7932) of the bytes
// that neither the fields nor the codestream hold, which DecodeJPEGData
// in lib/jxl/jpeg/dec_jpeg_data.cc decompresses.

// jpegReconstruction is what the reconstruction data of a 'jbrd' box
// give of a JPEG file: the JPEG, without what the codestream and the
// metadata boxes hold, and how to complete it from them.
type jpegReconstruction struct {
	// j holds the markers, the segments that the Brotli stream holds,
	// the Huffman tables, the scans, the bytes between segments and
	// after EOI, the restart interval and the padding bits, and the
	// identifiers of the components. j.Apps holds nil for each APPn
	// segment that a decoder writes from the codestream or a box, and
	// j.QuantTables the precision and destination of each table, whose
	// values the codestream holds.
	j *jpegdata.JPEG
	// types marks each APPn segment, and appSizes gives the size of each,
	// with its marker code and length, as libjxl's JPEGData holds it.
	types    []appMarkerType
	appSizes []int
	// quantIndex is the index of the table of each component among the
	// quantisation tables in the order of the file.
	quantIndex []int
	// comSizes and dataSizes are the sizes of the COM segments, with
	// their marker code and length, and of the bytes between segments,
	// and tail that of the bytes after EOI, which the Brotli stream
	// holds.
	comSizes, dataSizes []int
	tail                int
}

// errJBRDShort is the error of reconstruction data that end before their
// fields do: the 'jbrd' box holds them whole, so they are malformed.
var errJBRDShort = FormatError("'jbrd' box ends before its fields")

// readJPEGReconstruction reads the reconstruction data of a 'jbrd' box,
// data. It returns a FormatError for data that libjxl's decoder rejects,
// or that describe a JPEG that jpegdata cannot hold the markers of: an
// APPn or COM segment of the Brotli stream whose marker code differs
// from that of its marker, an empty DHT segment of other Huffman tables,
// and tables of a DQT or DHT segment that no table ends.
//
// What it allocates grows with the bits that it reads, but for the bytes
// of the segments, of the bytes between them and after EOI, which the
// Brotli stream decompresses to, at most as many as the fields declare:
// at most 64 KiB for each segment and each run of bytes between
// segments, of which the fields hold at most 16,384, and 4,260,096 bytes
// after EOI.
func readJPEGReconstruction(data []byte) (*jpegReconstruction, error) {
	r := newBitReader(data)
	rec, err := readReconstructionFields(r)
	if err == nil {
		r.zeroPadToByte()
		err = r.err
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errJBRDShort
	}
	if err != nil {
		return nil, err
	}
	if err := rec.readBrotli(data[r.pos/8:]); err != nil {
		return nil, err
	}
	return rec, nil
}

// readReconstructionFields reads the fields of the reconstruction data
// (JPEGData::VisitFields), up to the Brotli stream.
func readReconstructionFields(r *bitReader) (*jpegReconstruction, error) {
	j := &jpegdata.JPEG{}
	rec := &jpegReconstruction{j: j}
	// is_gray, which the type of the components gives again below.
	r.bool()
	var numApps, numComs, numScans, numData int
	dri := false
	for {
		m := byte(0xc0 + r.u(6))
		if r.err != nil {
			return nil, r.err
		}
		j.Markers = append(j.Markers, m)
		if len(j.Markers) > maxJPEGMarkers {
			return nil, FormatError(fmt.Sprintf("JPEG reconstruction data of more than %d markers", maxJPEGMarkers))
		}
		switch {
		case m&0xf0 == 0xe0:
			numApps++
		case m == 0xfe:
			numComs++
		case m == 0xda:
			numScans++
		case m == jpegdata.MarkerData:
			numData++
		case m == 0xdd:
			dri = true
		}
		if m == 0xd9 {
			break
		}
	}
	if numScans == 0 {
		return nil, FormatError("JPEG reconstruction data of no scan")
	}

	// The type and the size of each APPn segment, and the size of each COM
	// segment, with its marker code and length.
	for range numApps {
		t := appMarkerType(r.u32(appTypeDist))
		size := int(r.u(16)) + 1
		if r.err != nil {
			return nil, r.err
		}
		if t > appXMP {
			return nil, FormatError(fmt.Sprintf("APPn segment of type %d in JPEG reconstruction data", t))
		}
		if size < 3 {
			return nil, FormatError("APPn segment of no length in JPEG reconstruction data")
		}
		rec.types = append(rec.types, t)
		rec.appSizes = append(rec.appSizes, size)
	}
	comSizes := make([]int, 0, min(numComs, 1024))
	for range numComs {
		size := int(r.u(16)) + 1
		if r.err != nil {
			return nil, r.err
		}
		if size < 3 {
			return nil, FormatError("COM segment of no length in JPEG reconstruction data")
		}
		comSizes = append(comSizes, size)
	}

	// The quantisation tables, in the order of the file: the precision and
	// the destination of each, and whether it ends its DQT segment.
	numQuant := int(r.u32(quantCountDist))
	if r.err == nil && numQuant > maxJPEGQuantTables {
		return nil, FormatError(fmt.Sprintf("JPEG reconstruction data of %d quantisation tables", numQuant))
	}
	var quant []jpegdata.QuantTable
	var lastQuant []bool
	for range numQuant {
		pq, tq, last := r.u(1), r.u(2), r.bool()
		quant = append(quant, jpegdata.QuantTable{Pq: int(pq), Tq: int(tq)})
		lastQuant = append(lastQuant, last)
	}
	if r.err != nil {
		return nil, r.err
	}

	// The components: their identifiers, by their type or given, and the
	// index of the table of each.
	var ids []int
	switch r.u(2) {
	case jpegGray:
		ids = []int{1}
	case jpegYCbCr:
		ids = []int{1, 2, 3}
	case jpegRGB:
		ids = []int{'R', 'G', 'B'}
	default:
		n := int(r.u32(jpegComponentsDist))
		if r.err == nil && n != 1 && n != 3 {
			return nil, FormatError(fmt.Sprintf("JPEG reconstruction data of %d components", n))
		}
		for range n {
			ids = append(ids, int(r.u(8)))
		}
	}
	used := 0
	for _, id := range ids {
		q := int(r.u(2))
		if r.err != nil {
			return nil, r.err
		}
		if q >= numQuant {
			return nil, FormatError(fmt.Sprintf("JPEG component of quantisation table %d of %d", q, numQuant))
		}
		j.Components = append(j.Components, jpegdata.Component{ID: id, Tq: quant[q].Tq})
		rec.quantIndex = append(rec.quantIndex, q)
		used |= 1 << q
	}
	// A decoder writes a table that no component uses as a copy of the
	// one before it, which the first does not have.
	if used&1 == 0 {
		return nil, FormatError("JPEG quantisation table 0 that no component uses")
	}

	huffman, err := readHuffmanTables(r)
	if err != nil {
		return nil, err
	}

	for range numScans {
		n := int(r.u32(scanComponentsDist))
		if r.err == nil && n > 3 {
			return nil, FormatError(fmt.Sprintf("JPEG scan of %d components", n))
		}
		s := jpegdata.Scan{Ss: int(r.u(6)), Se: int(r.u(6)), Al: int(r.u(4)), Ah: int(r.u(4))}
		for range n {
			c := jpegdata.ScanComponent{Component: int(r.u(2)), Ta: int(r.u(2)), Td: int(r.u(2))}
			if r.err == nil && c.Component >= len(ids) {
				return nil, FormatError(fmt.Sprintf("JPEG scan of component %d of %d", c.Component, len(ids)))
			}
			s.Components = append(s.Components, c)
		}
		// The last pass of the codestream that the scan needs, which
		// libjxl's decoder does not use.
		r.u32(lastPassDist)
		if r.err != nil {
			return nil, r.err
		}
		j.Scans = append(j.Scans, s)
	}

	// What writes the coded data of each scan again as the file had it.
	if dri {
		j.RestartInterval = int(r.u(16))
	}
	for i := range j.Scans {
		s := &j.Scans[i]
		n := int(r.u32(blockCountDist))
		prev := -1
		for range n {
			b := prev + 1 + int(r.u32(blockIndexDist))
			if r.err != nil {
				return nil, r.err
			}
			if b >= maxJPEGBlockIndex {
				return nil, FormatError(fmt.Sprintf("JPEG block %d in reconstruction data", b))
			}
			s.ResetPoints = append(s.ResetPoints, b)
			prev = b
		}
		n = int(r.u32(blockCountDist))
		prev = -1
		for range n {
			count := int(r.u32(zeroRunsDist))
			b := prev + 1 + int(r.u32(blockIndexDist))
			if r.err != nil {
				return nil, r.err
			}
			if count > maxExtraZeroRuns {
				return nil, FormatError(fmt.Sprintf("JPEG block of %d ZRL symbols before its end of block", count))
			}
			if b > maxJPEGBlockIndex {
				return nil, FormatError(fmt.Sprintf("JPEG block %d in reconstruction data", b))
			}
			s.ExtraZeroRuns = append(s.ExtraZeroRuns, jpegdata.ZeroRuns{Block: b, Count: count})
			prev = b
		}
	}
	dataSizes := make([]int, 0, min(numData, 1024))
	for range numData {
		dataSizes = append(dataSizes, int(r.u(16)))
	}
	tail := int(r.u32(tailLengthDist))
	if r.bool() {
		n := r.u(24)
		// libjxl's reader checks that the bits are there before it reads
		// them (CheckHasEnoughBits in lib/jxl/fields.cc).
		if r.err == nil && uint64(n) > r.remaining() {
			return nil, errJBRDShort
		}
		j.PaddingBits = make([]byte, n)
		for i := range j.PaddingBits {
			if r.bool() {
				j.PaddingBits[i] = 1
			}
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	if j.QuantTables, err = quantSegments(quant, lastQuant); err != nil {
		return nil, err
	}
	if j.HuffmanTables, err = huffmanSegments(huffman); err != nil {
		return nil, err
	}
	rec.comSizes, rec.dataSizes, rec.tail = comSizes, dataSizes, tail
	return rec, nil
}

// huffmanTable is a Huffman table of the reconstruction data, as
// jpegdata holds it, or an empty DHT segment.
type huffmanTable struct {
	jpegdata.HuffmanTable
	empty, last bool
}

// readHuffmanTables reads the Huffman tables of the reconstruction data,
// in the order of the file (JPEGData::VisitFields): the class, the
// destination and whether it ends its DHT segment, and then the number of
// codes of each length from 0 to 16 and the values, to which the encoder
// added the value 256, the code of all ones of the longest length. A
// table of no codes is an empty DHT segment. It returns a FormatError
// for a table that libjxl's reader rejects, of more than 257 values, a
// value twice, a last value other than 256 or a DC value above 11, or
// that libjxl's writer would not write: one of codes of length 0.
func readHuffmanTables(r *bitReader) ([]huffmanTable, error) {
	n := int(r.u32(huffmanCountDist))
	var tables []huffmanTable
	for range n {
		var t huffmanTable
		if r.bool() {
			t.Tc = 1
		}
		t.Th = int(r.u(2))
		t.last = r.bool()
		var counts [17]uint32
		total, longest := 0, 0
		for i := range counts {
			counts[i] = r.u32(huffmanLengthDist)
			total += int(counts[i])
			if counts[i] != 0 {
				longest = i
			}
		}
		if r.err != nil {
			return nil, r.err
		}
		if total == 0 {
			t.empty = true
			tables = append(tables, t)
			continue
		}
		if total > huffmanEnd+1 {
			return nil, FormatError(fmt.Sprintf("JPEG Huffman table of %d values", total))
		}
		var seen [huffmanEnd + 1]bool
		values := make([]uint8, 0, total-1)
		for i := range total {
			v := r.u32(huffmanValueDist)
			if r.err != nil {
				return nil, r.err
			}
			switch {
			case seen[v]:
				return nil, FormatError(fmt.Sprintf("JPEG Huffman table of the value %d twice", v))
			case i == total-1 && v != huffmanEnd:
				return nil, FormatError("JPEG Huffman table without the value 256 last")
			case i < total-1 && v == huffmanEnd:
				return nil, FormatError("JPEG Huffman table of the value 256 before its last")
			case t.Tc == 0 && v != huffmanEnd && v >= numDCSymbols:
				return nil, FormatError(fmt.Sprintf("JPEG DC Huffman table of the value %d", v))
			}
			seen[v] = true
			if v != huffmanEnd {
				values = append(values, uint8(v))
			}
		}
		if counts[0] != 0 {
			return nil, FormatError("JPEG Huffman table of codes of length 0")
		}
		for i := 1; i < len(counts); i++ {
			c := counts[i]
			if i == longest {
				c--
			}
			t.Counts[i-1] = uint8(c)
		}
		t.Values = values
		tables = append(tables, t)
	}
	return tables, nil
}

// quantSegments returns the quantisation tables of the file, in their
// order, as the DQT segments that hold them: each segment ends with a
// table marked last. It returns a FormatError for tables after the last
// one marked, which libjxl's writer rejects (EncodeDQT in
// lib/jxl/jpeg/dec_jpeg_data_writer.cc).
func quantSegments(quant []jpegdata.QuantTable, last []bool) ([][]jpegdata.QuantTable, error) {
	var segs [][]jpegdata.QuantTable
	var seg []jpegdata.QuantTable
	for i, t := range quant {
		seg = append(seg, t)
		if last[i] {
			segs = append(segs, seg)
			seg = nil
		}
	}
	if seg != nil {
		return nil, FormatError("JPEG quantisation table of no DQT segment")
	}
	return segs, nil
}

// huffmanSegments returns the Huffman tables of the file, in their order,
// as the DHT segments that hold them: each segment ends with a table
// marked last, and an empty table is a segment of none. It returns a
// FormatError for tables after the last one marked, and for an empty
// table after others in a segment, which libjxl's writer does not write
// as a segment (EncodeDHT in lib/jxl/jpeg/dec_jpeg_data_writer.cc).
func huffmanSegments(tables []huffmanTable) ([][]jpegdata.HuffmanTable, error) {
	var segs [][]jpegdata.HuffmanTable
	var seg []jpegdata.HuffmanTable
	open := false
	for _, t := range tables {
		if t.empty {
			if open {
				return nil, FormatError("empty JPEG Huffman table after others of its DHT segment")
			}
			segs = append(segs, []jpegdata.HuffmanTable{})
			continue
		}
		seg = append(seg, t.HuffmanTable)
		open = true
		if t.last {
			segs = append(segs, seg)
			seg, open = nil, false
		}
	}
	if open {
		return nil, FormatError("JPEG Huffman table of no DHT segment")
	}
	return segs, nil
}

// readBrotli reads the Brotli stream of the reconstruction data, which
// must decompress to the bytes that the fields declare, no more and no
// fewer: each APPn segment of an unknown type and each COM segment, with
// its marker code and length, then the bytes between segments and those
// after EOI (DecodeJPEGData in lib/jxl/jpeg/dec_jpeg_data.cc). It
// decompresses at most as many bytes as the fields declare, and returns
// a FormatError for a stream that is not valid or decompresses to other
// than them, and for a segment whose length or marker code differs from
// that of the fields.
func (rec *jpegReconstruction) readBrotli(stream []byte) error {
	j := rec.j
	total := rec.tail
	for i, t := range rec.types {
		if t == appUnknown {
			total += rec.appSizes[i]
		}
	}
	for _, n := range rec.comSizes {
		total += n
	}
	for _, n := range rec.dataSizes {
		total += n
	}
	out, err := brotli.Decode(stream, total)
	var bf brotli.FormatError
	var bu brotli.UnsupportedError
	switch {
	case errors.As(err, &bu):
		return FormatError(fmt.Sprintf("Brotli stream of JPEG reconstruction data of more than %d bytes", total))
	case errors.As(err, &bf):
		return FormatError("Brotli stream of JPEG reconstruction data: " + string(bf))
	case errors.Is(err, io.ErrUnexpectedEOF):
		return FormatError("Brotli stream of JPEG reconstruction data cut short")
	case err != nil:
		return err
	case len(out) != total:
		return FormatError(fmt.Sprintf("Brotli stream of JPEG reconstruction data of %d bytes, not %d", len(out), total))
	}

	next := func(n int) []byte {
		b := out[:n:n]
		out = out[n:]
		return b
	}
	segment := func(n int, marker byte) ([]byte, error) {
		b := next(n)
		if int(b[1])<<8|int(b[2]) != n-1 || b[0] != marker {
			return nil, FormatError(fmt.Sprintf("segment of JPEG reconstruction data that is not its marker 0x%02x of %d bytes", marker, n-3))
		}
		return b[3:], nil
	}
	markers := appMarkers(j)
	j.Apps = make([][]byte, len(rec.types))
	for i, t := range rec.types {
		if t != appUnknown {
			continue
		}
		if j.Apps[i], err = segment(rec.appSizes[i], markers[i]); err != nil {
			return err
		}
	}
	j.Comments = make([][]byte, len(rec.comSizes))
	for i, n := range rec.comSizes {
		if j.Comments[i], err = segment(n, 0xfe); err != nil {
			return err
		}
	}
	j.InterMarker = make([][]byte, len(rec.dataSizes))
	for i, n := range rec.dataSizes {
		j.InterMarker[i] = next(n)
	}
	j.Tail = next(rec.tail)
	return nil
}
