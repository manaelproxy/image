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
	"errors"
	"fmt"
	"slices"
	"testing"

	"manael.org/x/image/internal/jpegdata"
)

// testJPEGFields are the fields of the reconstruction data that
// readJPEGFields reads.
type testJPEGFields struct {
	gray     bool
	markers  []byte
	appTypes []appMarkerType
	appSizes []int
	comSizes []int
	// quant holds the precision, the destination and whether it is the
	// last of its segment of each quantisation table.
	quant    [][3]int
	compType int
	ids      []int
	quantIdx []int
	// huffman holds each Huffman table as its class, destination, whether
	// it is the last of its segment, its 17 counts and its values.
	huffman      []testHuffmanCode
	scans        []jpegdata.Scan
	restart      int
	interMarker  []int
	tail         int
	paddingBits  []byte
	brotliOffset int
}

type testHuffmanCode struct {
	ac     bool
	id     int
	last   bool
	counts [17]int
	values []int
}

// readJPEGFields reads the fields of the reconstruction data b, in the
// order of JPEGData::VisitFields in libjxl's lib/jxl/jpeg/jpeg_data.cc,
// and the offset of the Brotli stream after them.
func readJPEGFields(b []byte) (*testJPEGFields, error) {
	r := newBitReader(b)
	f := &testJPEGFields{gray: r.bool()}
	apps, coms, dri := 0, 0, false
	for r.err == nil {
		m := byte(r.u(6)) + 0xc0
		f.markers = append(f.markers, m)
		switch {
		case m&0xf0 == 0xe0:
			apps++
		case m == 0xfe:
			coms++
		case m == 0xdd:
			dri = true
		}
		if m == 0xd9 {
			break
		}
	}
	for range apps {
		f.appTypes = append(f.appTypes, appMarkerType(r.u32(appTypeDist)))
		f.appSizes = append(f.appSizes, int(r.u(16))+1)
	}
	for range coms {
		f.comSizes = append(f.comSizes, int(r.u(16))+1)
	}
	for range r.u32(quantCountDist) {
		f.quant = append(f.quant, [3]int{int(r.u(1)), int(r.u(2)), int(r.u(1))})
	}
	f.compType = int(r.u(2))
	n := 1
	switch f.compType {
	case jpegGray:
	case jpegYCbCr, jpegRGB:
		n = 3
	default:
		n = int(r.u32(jpegComponentsDist))
		for range n {
			f.ids = append(f.ids, int(r.u(8)))
		}
	}
	for range n {
		f.quantIdx = append(f.quantIdx, int(r.u(2)))
	}
	for range r.u32(huffmanCountDist) {
		h := testHuffmanCode{ac: r.bool(), id: int(r.u(2)), last: r.bool()}
		total := 0
		for i := range h.counts {
			h.counts[i] = int(r.u32(huffmanLengthDist))
			total += h.counts[i]
		}
		for range total {
			h.values = append(h.values, int(r.u32(huffmanValueDist)))
		}
		f.huffman = append(f.huffman, h)
	}
	scans := 0
	for _, m := range f.markers {
		if m == 0xda {
			scans++
		}
	}
	for range scans {
		s := jpegdata.Scan{Components: make([]jpegdata.ScanComponent, r.u32(scanComponentsDist))}
		s.Ss, s.Se, s.Al, s.Ah = int(r.u(6)), int(r.u(6)), int(r.u(4)), int(r.u(4))
		for i := range s.Components {
			s.Components[i] = jpegdata.ScanComponent{Component: int(r.u(2)), Ta: int(r.u(2)), Td: int(r.u(2))}
		}
		if r.u32(lastPassDist) != 0 {
			return nil, errors.New("last_needed_pass not 0")
		}
		f.scans = append(f.scans, s)
	}
	if dri {
		f.restart = int(r.u(16))
	}
	for i := range f.scans {
		s := &f.scans[i]
		prev := -1
		for range r.u32(blockCountDist) {
			prev += int(r.u32(blockIndexDist)) + 1
			s.ResetPoints = append(s.ResetPoints, prev)
		}
		prev = -1
		for range r.u32(blockCountDist) {
			count := int(r.u32(zeroRunsDist))
			prev += int(r.u32(blockIndexDist)) + 1
			s.ExtraZeroRuns = append(s.ExtraZeroRuns, jpegdata.ZeroRuns{Block: prev, Count: count})
		}
	}
	for _, m := range f.markers {
		if m == jpegdata.MarkerData {
			f.interMarker = append(f.interMarker, int(r.u(16)))
		}
	}
	f.tail = int(r.u32(tailLengthDist))
	if r.bool() {
		f.paddingBits = []byte{}
		for range r.u(24) {
			f.paddingBits = append(f.paddingBits, byte(r.u(1)))
		}
	}
	r.zeroPadToByte()
	f.brotliOffset = int(r.pos / 8)
	return f, r.err
}

// readUncompressedBrotli reads a Brotli stream of uncompressed
// meta-blocks (RFC 7932, Sections 9.1 and 9.2), and returns its bytes
// and its size. It returns an error for any other stream, and for one
// whose lengths are not coded in the fewest nibbles, which RFC 7932
// does not allow.
func readUncompressedBrotli(b []byte) ([]byte, int, error) {
	r := newBitReader(b)
	if r.u(1) != 0 {
		return nil, 0, errors.New("window of other than 16 bits")
	}
	var out []byte
	for r.err == nil {
		if r.bool() {
			if !r.bool() {
				return nil, 0, errors.New("last meta-block not empty")
			}
			r.zeroPadToByte()
			return out, int(r.pos / 8), r.err
		}
		nibbles := int(r.u(2)) + 4
		if nibbles == 7 {
			return nil, 0, errors.New("metadata meta-block")
		}
		n := int(r.u(uint(4*nibbles))) + 1
		if nibbles > 4 && (n-1)>>(4*(nibbles-1)) == 0 {
			return nil, 0, fmt.Errorf("length %d in %d nibbles", n, nibbles)
		}
		if !r.bool() {
			return nil, 0, errors.New("compressed meta-block")
		}
		r.zeroPadToByte()
		if r.err != nil || uint64(n)*8 > r.remaining() {
			return nil, 0, errors.New("meta-block past the end of the stream")
		}
		at := r.pos / 8
		out = append(out, b[at:at+uint64(n)]...)
		r.pos += 8 * uint64(n)
	}
	return nil, 0, r.err
}

// TestWriteUncompressedBrotli checks that writeUncompressedBrotli writes
// slices of bytes as a Brotli stream that readUncompressedBrotli reads
// as their concatenation, in meta-blocks of at most maxMetaBlock bytes
// whose lengths take the fewest nibbles.
func TestWriteUncompressedBrotli(t *testing.T) {
	sizes := [][]int{{}, {0}, {1}, {3, 0, 5}, {1 << 16}, {1<<16 + 1}, {1 << 20}, {1<<20 + 1}}
	if !raceEnabled {
		sizes = append(sizes, []int{maxMetaBlock}, []int{maxMetaBlock - 1, 2})
	}
	for _, s := range sizes {
		t.Run(fmt.Sprint(s), func(t *testing.T) {
			var data [][]byte
			var want []byte
			for i, n := range s {
				d := make([]byte, n)
				for k := range d {
					d[k] = byte(k*31 + i)
				}
				data = append(data, d)
				want = append(want, d...)
			}
			var w bitWriter
			w.u(3, 5) // a field before the stream, which pads it
			w.pad()
			writeUncompressedBrotli(&w, data)
			got, n, err := readUncompressedBrotli(w.b[1:])
			if err != nil {
				t.Fatal(err)
			}
			if n != len(w.b)-1 {
				t.Errorf("stream of %d bytes, %d written", n, len(w.b)-1)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%d bytes read, want %d", len(got), len(want))
			}
		})
	}
}

// TestWriteJPEGReconstruction checks the reconstruction data of the JPEG
// files of testJPEGs, as readJPEGFields reads it, against the JPEG file
// that jpegdata.Decode parses: the markers, the APPn and COM segments,
// the tables, the components, the scans and what writes their coded data
// again, the bytes between segments and after EOI, and the Brotli stream
// of the bytes that only it holds.
func TestWriteJPEGReconstruction(t *testing.T) {
	maxPixels := 256 * 192
	if raceEnabled {
		maxPixels = 64 * 64
	}
	files := testJPEGs(t, maxPixels)
	// A file of an empty DHT segment, of a COM segment between scans, of
	// bytes between segments, and of padding bits that are not ones.
	prog := syntheticJPEG(t, jpegOptions{width: 17, height: 9, sampling: [][2]int{{2, 1}, {1, 1}, {1, 1}}, progressive: true})
	sos := bytes.Index(prog, []byte{0xff, testSOS})
	edited := slices.Concat(prog[:sos], []byte{0xff, testDHT, 0, 2, 0xff, testCOM, 0, 3, 'x', 0x55, 0x55}, prog[sos:])
	files = append(files, testJPEG{name: "segments", data: edited})
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			j, err := jpegdata.Decode(f.data, testMaxJPEGBlocks)
			if err != nil {
				t.Fatal(err)
			}
			md, err := jpegAppMetadata(j)
			if err != nil {
				t.Fatal(err)
			}
			b, err := writeJPEGReconstruction(j, md.types)
			if err != nil {
				t.Fatal(err)
			}
			got, err := readJPEGFields(b)
			if err != nil {
				t.Fatal(err)
			}
			checkJPEGFields(t, j, md, got)
			unknown, n, err := readUncompressedBrotli(b[got.brotliOffset:])
			if err != nil {
				t.Fatal(err)
			}
			if got.brotliOffset+n != len(b) {
				t.Errorf("%d bytes after the Brotli stream", len(b)-got.brotliOffset-n)
			}
			var want []byte
			for i, app := range j.Apps {
				if md.types[i] == appUnknown {
					want = append(want, segmentBytes(appMarkers(j)[i], app)...)
				}
			}
			for _, com := range j.Comments {
				want = append(want, segmentBytes(testCOM, com)...)
			}
			for _, d := range j.InterMarker {
				want = append(want, d...)
			}
			want = append(want, j.Tail...)
			if !bytes.Equal(unknown, want) {
				t.Errorf("Brotli stream of %q, want %q", unknown, want)
			}
		})
	}
}

// checkJPEGFields checks the fields f of the reconstruction data of j,
// whose APPn segments md marks.
func checkJPEGFields(t *testing.T, j *jpegdata.JPEG, md *jpegMetadata, f *testJPEGFields) {
	t.Helper()
	if f.gray != (len(j.Components) == 1) || !bytes.Equal(f.markers, j.Markers) {
		t.Errorf("grey %v, markers % x, want % x", f.gray, f.markers, j.Markers)
	}
	var appSizes, comSizes []int
	for _, app := range j.Apps {
		appSizes = append(appSizes, len(app)+3)
	}
	for _, com := range j.Comments {
		comSizes = append(comSizes, len(com)+3)
	}
	if !slices.Equal(f.appTypes, md.types) || !slices.Equal(f.appSizes, appSizes) || !slices.Equal(f.comSizes, comSizes) {
		t.Errorf("APPn %v of sizes %v and COM of sizes %v, want %v, %v and %v", f.appTypes, f.appSizes, f.comSizes, md.types, appSizes, comSizes)
	}
	var quant [][3]int
	for _, seg := range j.QuantTables {
		for k, q := range seg {
			last := 0
			if k == len(seg)-1 {
				last = 1
			}
			quant = append(quant, [3]int{q.Pq, q.Tq, last})
		}
	}
	if !slices.Equal(f.quant, quant) {
		t.Errorf("quantisation tables %v, want %v", f.quant, quant)
	}
	var ids []int
	for _, c := range j.Components {
		ids = append(ids, c.ID)
	}
	switch f.compType {
	case jpegGray:
		f.ids = []int{1}
	case jpegYCbCr:
		f.ids = []int{1, 2, 3}
	case jpegRGB:
		f.ids = []int{'R', 'G', 'B'}
	}
	if !slices.Equal(f.ids, ids) {
		t.Errorf("components %v, want %v", f.ids, ids)
	}
	for i, q := range f.quantIdx {
		if quant[q][1] != j.Components[i].Tq {
			t.Errorf("component %d of quantisation table %d of destination %d, want %d", i, q, quant[q][1], j.Components[i].Tq)
		}
	}
	var huffman []testHuffmanCode
	for _, seg := range j.HuffmanTables {
		if len(seg) == 0 {
			huffman = append(huffman, testHuffmanCode{last: true})
		}
		for k, h := range seg {
			c := testHuffmanCode{ac: h.Tc == 1, id: h.Th, last: k == len(seg)-1}
			longest := 1
			for i, n := range h.Counts {
				c.counts[i+1] = int(n)
				if n != 0 {
					longest = i + 1
				}
			}
			c.counts[longest]++
			for _, v := range h.Values {
				c.values = append(c.values, int(v))
			}
			c.values = append(c.values, huffmanEnd)
			huffman = append(huffman, c)
		}
	}
	if !slices.EqualFunc(f.huffman, huffman, func(a, b testHuffmanCode) bool {
		return a.ac == b.ac && a.id == b.id && a.last == b.last && a.counts == b.counts && slices.Equal(a.values, b.values)
	}) {
		t.Errorf("Huffman tables %v, want %v", f.huffman, huffman)
	}
	if len(f.scans) != len(j.Scans) {
		t.Fatalf("%d scans, want %d", len(f.scans), len(j.Scans))
	}
	for i, s := range f.scans {
		w := &j.Scans[i]
		if !slices.Equal(s.Components, w.Components) || s.Ss != w.Ss || s.Se != w.Se || s.Al != w.Al || s.Ah != w.Ah ||
			!slices.Equal(s.ResetPoints, w.ResetPoints) || !slices.Equal(s.ExtraZeroRuns, w.ExtraZeroRuns) {
			t.Errorf("scan %d is %+v, want %+v", i, s, *w)
		}
	}
	if f.restart != j.RestartInterval {
		t.Errorf("restart interval %d, want %d", f.restart, j.RestartInterval)
	}
	var inter []int
	for _, d := range j.InterMarker {
		inter = append(inter, len(d))
	}
	if !slices.Equal(f.interMarker, inter) || f.tail != len(j.Tail) {
		t.Errorf("%v bytes between segments and %d after EOI, want %v and %d", f.interMarker, f.tail, inter, len(j.Tail))
	}
	if !bytes.Equal(f.paddingBits, j.PaddingBits) {
		t.Errorf("padding bits %v, want %v", f.paddingBits, j.PaddingBits)
	}
}
