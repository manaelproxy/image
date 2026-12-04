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
	"bytes"
	"image"
	"image/jpeg"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
)

// This file writes the JPEG files that the tests of the recompression of
// JPEG files recompress: those that image/jpeg writes from the corpus
// images, and synthetic files of the sampling factors, scans, segments
// and tables that image/jpeg does not write, which jpegdata.Encode
// writes.

// testMaxJPEGBlocks bounds the blocks of the JPEG files that the tests
// parse.
const testMaxJPEGBlocks = 1 << 20

// JPEG markers that the synthetic files hold (T.81, Table B.1).
const (
	testSOF0 = 0xc0
	testSOF2 = 0xc2
	testDHT  = 0xc4
	testEOI  = 0xd9
	testSOS  = 0xda
	testDQT  = 0xdb
	testDRI  = 0xdd
	testAPP0 = 0xe0
	testCOM  = 0xfe
)

// testJPEG is a JPEG file of the tests, and what its recompression is
// expected to hold.
type testJPEG struct {
	name string
	data []byte
	// orientation is that of the Exif of the file, 1 without one.
	orientation uint32
	// level is the level that the recompression needs.
	level int
}

// jpegOptions describes a synthetic JPEG file.
type jpegOptions struct {
	width, height int
	// sampling holds the sampling factors of each component, and ids
	// their identifiers, 1, 2 and 3 by default.
	sampling [][2]int
	ids      []int
	// progressive codes the file in a DC scan and a scan of the AC
	// coefficients of each component, in two bands, and restart sets a
	// restart interval of that many MCUs.
	progressive bool
	restart     int
	// segments are the APPn and COM segments before the tables, as a
	// marker each and its payload, and tail the bytes after EOI.
	segments []testSegment
	tail     []byte
	// quant16 gives the quantisation table of Y the 16-bit value 40000 at
	// one position, and the others that value too.
	quant16 bool
	seed    uint64
}

// testSegment is an APPn or COM segment of a synthetic file.
type testSegment struct {
	marker  byte
	payload []byte
}

// syntheticJPEG returns the synthetic JPEG file that o describes: sparse
// coefficients drawn from its seed, two quantisation tables, of Y and of
// the other components, and Huffman tables whose codes of each class
// all have the same length.
func syntheticJPEG(tb testing.TB, o jpegOptions) []byte {
	tb.Helper()
	j := &jpegdata.JPEG{Width: o.width, Height: o.height, RestartInterval: o.restart}
	hmax, vmax := 1, 1
	for _, s := range o.sampling {
		hmax, vmax = max(hmax, s[0]), max(vmax, s[1])
	}
	mx, my := (o.width+8*hmax-1)/(8*hmax), (o.height+8*vmax-1)/(8*vmax)
	rng := o.seed*0x9e3779b97f4a7c15 + 1
	intn := func(n int) int {
		rng ^= rng << 13
		rng ^= rng >> 7
		rng ^= rng << 17
		return int(rng % uint64(n))
	}
	for i, s := range o.sampling {
		id := i + 1
		if o.ids != nil {
			id = o.ids[i]
		}
		c := jpegdata.Component{ID: id, H: s[0], V: s[1], Tq: min(i, 1), BlocksX: mx * s[0], BlocksY: my * s[1]}
		c.Coeffs = make([]int16, 64*c.BlocksX*c.BlocksY)
		for b := 0; b < len(c.Coeffs); b += 64 {
			c.Coeffs[b] = int16(intn(801) - 400)
			for k := 1; k < 64; k++ {
				if intn(64+8*k) < 40 && b/64%7 != 3 {
					c.Coeffs[b+k] = int16(intn(2*(200-3*k)+1) - (200 - 3*k))
				}
			}
		}
		j.Components = append(j.Components, c)
	}
	var tables []jpegdata.QuantTable
	for t := range min(2, len(o.sampling)) {
		q := jpegdata.QuantTable{Tq: t}
		for k := range q.Values {
			q.Values[k] = uint16(1 + (k*(3+t))%23)
		}
		if o.quant16 {
			q.Pq = 1
			q.Values[63] = 40000
		}
		tables = append(tables, q)
	}
	j.QuantTables = [][]jpegdata.QuantTable{tables}
	j.HuffmanTables = [][]jpegdata.HuffmanTable{testHuffmanTables(0)}

	for _, s := range o.segments {
		j.Markers = append(j.Markers, s.marker)
		if s.marker == testCOM {
			j.Comments = append(j.Comments, s.payload)
		} else {
			j.Apps = append(j.Apps, s.payload)
		}
	}
	sof := byte(testSOF0)
	if o.progressive {
		sof = testSOF2
	}
	j.Markers = append(j.Markers, testDQT, sof, testDHT)
	if o.restart != 0 {
		j.Markers = append(j.Markers, testDRI)
	}
	var all []jpegdata.ScanComponent
	for i := range j.Components {
		all = append(all, jpegdata.ScanComponent{Component: i})
	}
	if o.progressive {
		j.Scans = append(j.Scans, jpegdata.Scan{Components: all, Ss: 0, Se: 0})
		for i := range j.Components {
			c := []jpegdata.ScanComponent{{Component: i}}
			j.Scans = append(j.Scans, jpegdata.Scan{Components: c, Ss: 1, Se: 5}, jpegdata.Scan{Components: c, Ss: 6, Se: 63})
		}
	} else {
		j.Scans = []jpegdata.Scan{{Components: all, Ss: 0, Se: 63}}
	}
	for range j.Scans {
		j.Markers = append(j.Markers, testSOS)
	}
	j.Markers = append(j.Markers, testEOI)
	j.Tail = o.tail
	var buf bytes.Buffer
	if err := jpegdata.Encode(&buf, j); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// testHuffmanTables returns Huffman tables of destination th: a DC table
// of the 12 categories of 8-bit samples in codes of 4 bits, and an AC
// table of every symbol of a sequential or a progressive scan in codes
// of 8 bits.
func testHuffmanTables(th int) []jpegdata.HuffmanTable {
	dc := jpegdata.HuffmanTable{Tc: 0, Th: th}
	dc.Counts[3] = 12
	for v := range 12 {
		dc.Values = append(dc.Values, uint8(v))
	}
	ac := jpegdata.HuffmanTable{Tc: 1, Th: th}
	for r := range 15 {
		ac.Values = append(ac.Values, uint8(r<<4))
	}
	ac.Values = append(ac.Values, 0xf0)
	for r := range 16 {
		for s := 1; s <= 10; s++ {
			ac.Values = append(ac.Values, uint8(r<<4|s))
		}
	}
	ac.Counts[7] = uint8(len(ac.Values))
	return []jpegdata.HuffmanTable{dc, ac}
}

// testExif returns an Exif of the TIFF byte order order, "MM" or "II",
// whose first IFD gives the orientation o.
func testExif(order string, o uint16) []byte {
	be := order == "MM"
	put16 := func(b []byte, v uint16) []byte {
		if be {
			return append(b, byte(v>>8), byte(v))
		}
		return append(b, byte(v), byte(v>>8))
	}
	put32 := func(b []byte, v uint32) []byte {
		if be {
			return append(b, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
		}
		return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	b := []byte(order)
	b = put16(b, 42)
	b = put32(b, 8)
	b = put16(b, 1) // one entry
	b = put16(b, 274)
	b = put16(b, 3) // SHORT
	b = put32(b, 1)
	b = put16(b, o)
	b = put16(b, 0)
	return put32(b, 0) // no next IFD
}

// testICCProfile returns a stand-in for an ICC profile of n bytes, of the
// colour space space, which the encoder reads from its header and does not
// parse otherwise.
func testICCProfile(n int, space string) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i * 7)
	}
	copy(p[16:20], space)
	return p
}

// iccChunk returns the payload of APP2 segment i of n that holds chunk
// of an ICC profile.
func iccChunk(i, n int, chunk []byte) []byte {
	return append(append([]byte("ICC_PROFILE\x00"), byte(i), byte(n)), chunk...)
}

// imageJPEG returns the JPEG file that image/jpeg writes of the corpus
// image c at quality 90.
func imageJPEG(tb testing.TB, c imagetest.Case) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, c.Image, &jpeg.Options{Quality: 90}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// testJPEGs returns the JPEG files of the tests of the recompression:
// those that image/jpeg writes from the colour corpus images of at most
// maxPixels pixels, and the synthetic files. A file that image/jpeg
// writes of a grey image holds the quantisation table of chroma, which
// no component uses, and is not recompressed.
func testJPEGs(tb testing.TB, maxPixels int) []testJPEG {
	tb.Helper()
	var files []testJPEG
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > maxPixels || isGrayImage(c) {
			continue
		}
		files = append(files, testJPEG{name: c.Name, data: imageJPEG(tb, c), orientation: 1})
	}

	ycc := [][2]int{{1, 1}, {1, 1}, {1, 1}}
	icc := testICCProfile(300, "RGB ")
	synthetic := []struct {
		name        string
		o           jpegOptions
		orientation uint32
		level       int
	}{
		{name: "444", o: jpegOptions{width: 17, height: 13, sampling: ycc}},
		{name: "420", o: jpegOptions{width: 33, height: 17, sampling: [][2]int{{2, 2}, {1, 1}, {1, 1}}}},
		{name: "422", o: jpegOptions{width: 33, height: 17, sampling: [][2]int{{2, 1}, {1, 1}, {1, 1}}}},
		{name: "440", o: jpegOptions{width: 33, height: 17, sampling: [][2]int{{1, 2}, {1, 1}, {1, 1}}}},
		{name: "all-2x2", o: jpegOptions{width: 19, height: 9, sampling: [][2]int{{2, 2}, {2, 2}, {2, 2}}}},
		{name: "groups-420", o: jpegOptions{width: 300, height: 270, sampling: [][2]int{{2, 2}, {1, 1}, {1, 1}}, restart: 3}},
		{name: "gray", o: jpegOptions{width: 9, height: 23, sampling: [][2]int{{1, 1}}}},
		{name: "gray-id-7", o: jpegOptions{width: 9, height: 7, sampling: [][2]int{{1, 1}}, ids: []int{7}}},
		{name: "rgb-ids", o: jpegOptions{width: 17, height: 13, sampling: ycc, ids: []int{'R', 'G', 'B'}}},
		{name: "adobe-rgb", o: jpegOptions{width: 17, height: 13, sampling: ycc, segments: []testSegment{
			{0xee, []byte{'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0}},
		}}},
		{name: "rgb-ids-jfif", o: jpegOptions{width: 17, height: 13, sampling: ycc, ids: []int{'R', 'G', 'B'}, segments: []testSegment{
			{testAPP0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")},
		}}},
		{name: "custom-ids", o: jpegOptions{width: 17, height: 13, sampling: [][2]int{{2, 2}, {1, 1}, {1, 1}}, ids: []int{0, 1, 2}}},
		{name: "progressive", o: jpegOptions{width: 35, height: 21, sampling: [][2]int{{2, 2}, {1, 1}, {1, 1}}, progressive: true, restart: 2}},
		{name: "quant16", o: jpegOptions{width: 16, height: 8, sampling: ycc, quant16: true}, level: 10},
		{name: "metadata", o: jpegOptions{width: 17, height: 13, sampling: [][2]int{{2, 2}, {1, 1}, {1, 1}}, segments: []testSegment{
			{testAPP0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")},
			{0xe1, append([]byte("Exif\x00\x00"), testExif("MM", 6)...)},
			{0xe2, iccChunk(1, 2, icc[:200])},
			{0xe2, iccChunk(2, 2, icc[200:])},
			{0xe1, append([]byte("http://ns.adobe.com/xap/1.0/\x00"), "<x:xmpmeta/>"...)},
			{0xe1, append([]byte("Exif\x00\x00"), testExif("II", 3)...)},
			{0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<second/>")},
			{testCOM, []byte("a comment")},
			{0xef, []byte("APP15")},
		}, tail: []byte("trailing bytes")}, orientation: 6},
		{name: "exif-ii", o: jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}, segments: []testSegment{
			{0xe1, append([]byte("Exif\x00\x00"), testExif("II", 8)...)},
		}}, orientation: 8},
		{name: "empty-xmp", o: jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}, segments: []testSegment{
			{0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00")},
			{0xe1, []byte("Exif\x00\x00")},
		}}},
		{name: "gray-icc", o: jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}, segments: []testSegment{
			{0xe2, iccChunk(1, 1, testICCProfile(150, "GRAY"))},
		}}},
	}
	for i, s := range synthetic {
		s.o.seed = uint64(i)
		level := s.level
		if level == 0 {
			level = 5
		}
		orientation := s.orientation
		if orientation == 0 {
			orientation = 1
		}
		files = append(files, testJPEG{name: s.name, data: syntheticJPEG(tb, s.o), orientation: orientation, level: level})
	}
	for i := range files {
		if files[i].level == 0 {
			files[i].level = 5
		}
	}
	return files
}

// isGrayImage reports whether image/jpeg writes the corpus image c as a
// JPEG file of one component.
func isGrayImage(c imagetest.Case) bool {
	switch c.Image.(type) {
	case *image.Gray, *image.Gray16:
		return true
	}
	return false
}
