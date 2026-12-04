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
	"fmt"

	"manael.org/x/image/internal/jpegdata"
)

// This file writes the JPEG bitstream reconstruction data of a 'jbrd'
// box (Sneyers et al. 2025, Section 2.4.3): what a decoder needs besides
// the codestream to write the JPEG file that was recompressed byte for
// byte. Its fields are those of libjxl's JPEGData, in the order and with
// the codings of JPEGData::VisitFields in lib/jxl/jpeg/jpeg_data.cc,
// followed by a Brotli stream (RFC 7932) of the bytes that neither the
// fields nor the codestream hold, as EncodeJPEGData in
// lib/jxl/jpeg/enc_jpeg_data.cc writes them.

// appMarkerType is how the reconstruction data marks an APPn segment
// (AppMarkerType in libjxl's lib/jxl/jpeg/jpeg_data.h): one whose bytes
// it holds, or one of the ICC profile, the Exif or the XMP that a decoder
// writes again from the codestream or from a box.
type appMarkerType uint32

const (
	appUnknown appMarkerType = iota
	appICC
	appExif
	appXMP
)

// Distributions of the fields of the reconstruction data
// (JPEGData::VisitFields).
var (
	appTypeDist        = [4]dist{val(0), val(1), bitsOffset(1, 2), bitsOffset(2, 4)}
	quantCountDist     = [4]dist{val(1), val(2), val(3), val(4)}
	jpegComponentsDist = [4]dist{val(1), val(2), val(3), val(4)}
	huffmanCountDist   = [4]dist{val(4), bitsOffset(3, 2), bitsOffset(4, 10), bitsOffset(6, 26)}
	huffmanLengthDist  = [4]dist{val(0), val(1), bitsOffset(3, 2), bitsOffset(8, 0)}
	huffmanValueDist   = [4]dist{bitsOffset(2, 0), bitsOffset(2, 4), bitsOffset(4, 8), bitsOffset(8, 1)}
	scanComponentsDist = [4]dist{val(1), val(2), val(3), val(4)}
	lastPassDist       = [4]dist{val(0), val(1), val(2), bitsOffset(3, 3)}
	blockCountDist     = [4]dist{val(0), bitsOffset(2, 1), bitsOffset(4, 4), bitsOffset(16, 20)}
	blockIndexDist     = [4]dist{val(0), bitsOffset(3, 1), bitsOffset(5, 9), bitsOffset(28, 41)}
	zeroRunsDist       = [4]dist{val(1), bitsOffset(2, 2), bitsOffset(4, 5), bitsOffset(8, 20)}
	tailLengthDist     = [4]dist{val(0), bitsOffset(8, 1), bitsOffset(16, 257), bitsOffset(22, 65793)}
)

// Limits of the reconstruction data, past which libjxl's encoder or
// decoder rejects it (JPEGData::VisitFields).
const (
	maxJPEGMarkers     = 16384
	maxJPEGQuantTables = 3
	minHuffmanTables   = 2
	maxHuffmanTables   = 89
	maxJPEGBlockIndex  = 3 << 26
	// maxExtraZeroRuns bounds the ZRL symbols of a block that its end of
	// block follows, as a block of 63 AC coefficients holds at most 3
	// runs of 16 zeros and one fewer before the last.
	maxExtraZeroRuns = 4
	maxTailLength    = 4260096
	maxPaddingBits   = 1<<24 - 1
	// huffmanEnd is the symbol that libjxl's reader adds after the
	// values of each Huffman table, the code of all ones of its longest
	// length (ProcessDHT in lib/jxl/jpeg/enc_jpeg_data_reader.cc).
	huffmanEnd = 256
	// numDCSymbols is the number of symbols of a DC table of 8-bit
	// samples (T.81, Table F.1), kJpegDCAlphabetSize.
	numDCSymbols = 12
)

// jpegComponentType is how the reconstruction data gives the identifiers
// of the components (JPEGComponentType in lib/jxl/jpeg/jpeg_data.cc).
const (
	jpegGray = iota
	jpegYCbCr
	jpegRGB
	jpegCustom
)

// writeJPEGReconstruction returns the reconstruction data of j, whose
// APPn segments are marked with types, as a decoder reads it: the fields,
// padded to a byte boundary, and then the Brotli stream of the payload of
// each APPn segment of an unknown type, of each COM segment, each with
// its marker and length, of the bytes between segments and of the bytes
// after EOI, in that order. It returns an UnsupportedError for a file
// whose reconstruction data cannot be coded, or that libjxl's decoder
// would reject.
func writeJPEGReconstruction(j *jpegdata.JPEG, types []appMarkerType) ([]byte, error) {
	var w bitWriter
	if err := writeJPEGFields(&w, j, types); err != nil {
		return nil, err
	}
	w.pad()
	var data [][]byte
	markers := appMarkers(j)
	for i, app := range j.Apps {
		if types[i] == appUnknown {
			data = append(data, segmentBytes(markers[i], app))
		}
	}
	for _, com := range j.Comments {
		data = append(data, segmentBytes(0xfe, com))
	}
	data = append(data, j.InterMarker...)
	data = append(data, j.Tail)
	writeUncompressedBrotli(&w, data)
	return w.b, nil
}

// appMarkers returns the marker of each APPn segment of j, in the order
// of j.Apps: the APPn markers of j.Markers.
func appMarkers(j *jpegdata.JPEG) []byte {
	var m []byte
	for _, c := range j.Markers {
		if c&0xf0 == 0xe0 {
			m = append(m, c)
		}
	}
	return m
}

// segmentBytes returns a segment of the given marker code and payload as
// libjxl's JPEGData holds it: the code, the length of the segment in two
// bytes, and the payload (ProcessAPP and ProcessCOM in
// lib/jxl/jpeg/enc_jpeg_data_reader.cc).
func segmentBytes(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{marker, byte(n >> 8), byte(n)}, payload...)
}

// writeJPEGFields writes the fields of the reconstruction data of j
// (JPEGData::VisitFields), whose APPn segments are marked with types.
func writeJPEGFields(w *bitWriter, j *jpegdata.JPEG, types []appMarkerType) error {
	w.bool(len(j.Components) == 1)
	if len(j.Markers) > maxJPEGMarkers {
		return UnsupportedError(fmt.Sprintf("JPEG file of %d markers", len(j.Markers)))
	}
	dri := false
	for _, m := range j.Markers {
		w.u(6, uint64(m-0xc0))
		dri = dri || m == 0xdd
	}
	for i, app := range j.Apps {
		w.u32(appTypeDist, uint32(types[i]))
		w.u(16, uint64(len(app)+2))
	}
	for _, com := range j.Comments {
		w.u(16, uint64(len(com)+2))
	}

	// The quantisation tables, in the order of the file, by which each
	// component names the first of its destination (FixupIndexes in
	// lib/jxl/jpeg/enc_jpeg_data_reader.cc). A decoder writes the values
	// of each from the codestream, of a table that no component uses
	// those of the table before it.
	var quant []jpegdata.QuantTable
	var last []bool
	for _, seg := range j.QuantTables {
		for k, t := range seg {
			quant = append(quant, t)
			last = append(last, k == len(seg)-1)
		}
	}
	if len(quant) > maxJPEGQuantTables {
		return UnsupportedError(fmt.Sprintf("JPEG file of %d quantisation tables", len(quant)))
	}
	w.u32(quantCountDist, uint32(len(quant)))
	for i, t := range quant {
		w.u(1, uint64(t.Pq))
		w.u(2, uint64(t.Tq))
		w.bool(last[i])
	}
	quantIndex, err := jpegQuantIndices(j, quant)
	if err != nil {
		return err
	}

	ct := jpegCustom
	ids := make([]int, len(j.Components))
	for i, c := range j.Components {
		ids[i] = c.ID
	}
	switch {
	case len(ids) == 1 && ids[0] == 1:
		ct = jpegGray
	case len(ids) == 3 && ids[0] == 1 && ids[1] == 2 && ids[2] == 3:
		ct = jpegYCbCr
	case len(ids) == 3 && ids[0] == 'R' && ids[1] == 'G' && ids[2] == 'B':
		ct = jpegRGB
	}
	w.u(2, uint64(ct))
	if ct == jpegCustom {
		w.u32(jpegComponentsDist, uint32(len(ids)))
		for _, id := range ids {
			w.u(8, uint64(id))
		}
	}
	for _, q := range quantIndex {
		w.u(2, uint64(q))
	}

	if err := writeHuffmanTables(w, j); err != nil {
		return err
	}

	for _, s := range j.Scans {
		w.u32(scanComponentsDist, uint32(len(s.Components)))
		w.u(6, uint64(s.Ss))
		w.u(6, uint64(s.Se))
		w.u(4, uint64(s.Al))
		w.u(4, uint64(s.Ah))
		for _, c := range s.Components {
			w.u(2, uint64(c.Component))
			w.u(2, uint64(c.Ta))
			w.u(2, uint64(c.Td))
		}
		w.u32(lastPassDist, 0)
	}

	// What writes the coded data again as the file has it.
	if dri {
		w.u(16, uint64(j.RestartInterval))
	}
	for _, s := range j.Scans {
		if len(s.ResetPoints) > 20+1<<16-1 || len(s.ExtraZeroRuns) > 20+1<<16-1 {
			return UnsupportedError("JPEG scan of too many end-of-band runs ended early or ZRL symbols")
		}
		w.u32(blockCountDist, uint32(len(s.ResetPoints)))
		prev := -1
		for _, b := range s.ResetPoints {
			if b >= maxJPEGBlockIndex || b <= prev {
				return UnsupportedError("JPEG scan of too many blocks")
			}
			w.u32(blockIndexDist, uint32(b-prev-1))
			prev = b
		}
		w.u32(blockCountDist, uint32(len(s.ExtraZeroRuns)))
		prev = -1
		for _, z := range s.ExtraZeroRuns {
			// libjxl's reader allows the block of an end of block one
			// more than the block of a reset point.
			if z.Block > maxJPEGBlockIndex || z.Block <= prev {
				return UnsupportedError("JPEG scan of too many blocks")
			}
			if z.Count < 1 || z.Count > maxExtraZeroRuns {
				return UnsupportedError(fmt.Sprintf("JPEG block of %d ZRL symbols before its end of block", z.Count))
			}
			w.u32(zeroRunsDist, uint32(z.Count))
			w.u32(blockIndexDist, uint32(z.Block-prev-1))
			prev = z.Block
		}
	}
	for _, b := range j.InterMarker {
		if len(b) > 1<<16-1 {
			return UnsupportedError(fmt.Sprintf("%d bytes between two JPEG segments", len(b)))
		}
		w.u(16, uint64(len(b)))
	}
	if len(j.Tail) > maxTailLength {
		return UnsupportedError(fmt.Sprintf("%d bytes after the end of the JPEG image", len(j.Tail)))
	}
	w.u32(tailLengthDist, uint32(len(j.Tail)))
	w.bool(j.PaddingBits != nil)
	if j.PaddingBits != nil {
		if len(j.PaddingBits) > maxPaddingBits {
			return UnsupportedError("JPEG file of too many padding bits")
		}
		w.u(24, uint64(len(j.PaddingBits)))
		for _, b := range j.PaddingBits {
			w.bool(b != 0)
		}
	}
	return nil
}

// jpegQuantIndices returns the index in quant, the quantisation tables of
// j in the order of the file, of the table of each component of j: the
// first of its destination, as libjxl's reader takes it (FixupIndexes).
// It returns an UnsupportedError for a file whose tables a decoder would
// not write again: one with a table that no component uses, unless it is
// not the first and has the values of the table before it, from which
// libjxl's decoder writes it (JPEGData::VisitFields).
func jpegQuantIndices(j *jpegdata.JPEG, quant []jpegdata.QuantTable) ([]int, error) {
	idx := make([]int, len(j.Components))
	used := make([]bool, len(quant))
	for i, c := range j.Components {
		idx[i] = -1
		for k, t := range quant {
			if t.Tq == c.Tq {
				idx[i] = k
				break
			}
		}
		if idx[i] < 0 {
			return nil, UnsupportedError("JPEG component without its quantisation table")
		}
		used[idx[i]] = true
	}
	for k, u := range used {
		if !u && (k == 0 || quant[k].Values != quant[k-1].Values) {
			return nil, UnsupportedError("JPEG quantisation table that no component uses")
		}
	}
	return idx, nil
}

// writeHuffmanTables writes the Huffman tables of j as libjxl's JPEGData
// holds them (JPEGHuffmanCode in lib/jxl/jpeg/jpeg_data.h): each table
// of each DHT segment in the order of the file, an empty segment as a
// table of no codes, with the number of codes of each length from 0 to
// 16 and the values, to which the reader adds huffmanEnd, the code of
// all ones of the longest length (ProcessDHT in
// lib/jxl/jpeg/enc_jpeg_data_reader.cc).
func writeHuffmanTables(w *bitWriter, j *jpegdata.JPEG) error {
	n := 0
	for _, seg := range j.HuffmanTables {
		n += max(len(seg), 1)
	}
	if n < minHuffmanTables || n > maxHuffmanTables {
		return UnsupportedError(fmt.Sprintf("JPEG file of %d Huffman tables", n))
	}
	w.u32(huffmanCountDist, uint32(n))
	for _, seg := range j.HuffmanTables {
		if len(seg) == 0 {
			w.bool(false)
			w.u(2, 0)
			w.bool(true)
			for range 17 {
				w.u32(huffmanLengthDist, 0)
			}
			continue
		}
		for k, t := range seg {
			w.bool(t.Tc == 1)
			w.u(2, uint64(t.Th))
			w.bool(k == len(seg)-1)
			longest := 1
			for i, c := range t.Counts {
				if c != 0 {
					longest = i + 1
				}
			}
			w.u32(huffmanLengthDist, 0)
			for i, c := range t.Counts {
				count := uint32(c)
				if i+1 == longest {
					count++
					if count > 255 {
						// Bits(8) of huffmanLengthDist codes 255 at most.
						return UnsupportedError("JPEG Huffman table of 255 codes of its longest length")
					}
				}
				w.u32(huffmanLengthDist, count)
			}
			for _, v := range t.Values {
				if t.Tc == 0 && v >= numDCSymbols {
					return UnsupportedError(fmt.Sprintf("JPEG DC Huffman table of symbol %d", v))
				}
				w.u32(huffmanValueDist, uint32(v))
			}
			w.u32(huffmanValueDist, huffmanEnd)
		}
	}
	return nil
}

// maxMetaBlock is the most bytes that a meta-block of a Brotli stream
// holds (RFC 7932, Section 9.2: MLEN − 1 in at most six nibbles).
const maxMetaBlock = 1 << 24

// writeUncompressedBrotli writes data, one slice after another, as a
// Brotli stream of uncompressed meta-blocks (RFC 7932, Sections 9.1 and
// 9.2), which a Brotli decoder reads without a compressor having made
// it: the window size of 16 bits, each meta-block not the last, of at
// most maxMetaBlock bytes, in the fewest nibbles of its length, marked
// uncompressed and padded to a byte boundary before its bytes, and an
// empty last meta-block, padded to a byte boundary.
func writeUncompressedBrotli(w *bitWriter, data [][]byte) {
	w.u(1, 0) // WBITS 16
	var all []byte
	for _, d := range data {
		all = append(all, d...)
	}
	for len(all) > 0 {
		n := min(len(all), maxMetaBlock)
		w.u(1, 0) // ISLAST
		nibbles := 4
		for (n-1)>>(4*nibbles) != 0 {
			nibbles++
		}
		w.u(2, uint64(nibbles-4)) // MNIBBLES
		w.u(uint(4*nibbles), uint64(n-1))
		w.u(1, 1) // ISUNCOMPRESSED
		w.pad()
		w.appendBits(all[:n], 8*uint64(n))
		all = all[n:]
	}
	w.u(1, 1) // ISLAST
	w.u(1, 1) // ISLASTEMPTY
	w.pad()
}
