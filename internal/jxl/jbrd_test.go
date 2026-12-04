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
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/jpegdata"
)

// writeTestJPEGFields writes the fields f of reconstruction data as
// readJPEGFields reads them, zero-padded to a byte, without the Brotli
// stream.
func writeTestJPEGFields(f *testJPEGFields) *bitWriter {
	w := &bitWriter{}
	w.bool(f.gray)
	for _, m := range f.markers {
		w.u(6, uint64(m-0xc0))
	}
	for i, t := range f.appTypes {
		w.u32(appTypeDist, uint32(t))
		w.u(16, uint64(f.appSizes[i]-1))
	}
	for _, n := range f.comSizes {
		w.u(16, uint64(n-1))
	}
	w.u32(quantCountDist, uint32(len(f.quant)))
	for _, q := range f.quant {
		w.u(1, uint64(q[0]))
		w.u(2, uint64(q[1]))
		w.u(1, uint64(q[2]))
	}
	w.u(2, uint64(f.compType))
	if f.compType == jpegCustom {
		w.u32(jpegComponentsDist, uint32(len(f.ids)))
		for _, id := range f.ids {
			w.u(8, uint64(id))
		}
	}
	for _, q := range f.quantIdx {
		w.u(2, uint64(q))
	}
	w.u32(huffmanCountDist, uint32(len(f.huffman)))
	for _, h := range f.huffman {
		w.bool(h.ac)
		w.u(2, uint64(h.id))
		w.bool(h.last)
		for _, n := range h.counts {
			w.u32(huffmanLengthDist, uint32(n))
		}
		for _, v := range h.values {
			w.u32(huffmanValueDist, uint32(v))
		}
	}
	for _, s := range f.scans {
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
	if slices.Contains(f.markers, 0xdd) {
		w.u(16, uint64(f.restart))
	}
	for _, s := range f.scans {
		w.u32(blockCountDist, uint32(len(s.ResetPoints)))
		prev := -1
		for _, b := range s.ResetPoints {
			w.u32(blockIndexDist, uint32(b-prev-1))
			prev = b
		}
		w.u32(blockCountDist, uint32(len(s.ExtraZeroRuns)))
		prev = -1
		for _, z := range s.ExtraZeroRuns {
			w.u32(zeroRunsDist, uint32(z.Count))
			w.u32(blockIndexDist, uint32(z.Block-prev-1))
			prev = z.Block
		}
	}
	for _, n := range f.interMarker {
		w.u(16, uint64(n))
	}
	w.u32(tailLengthDist, uint32(f.tail))
	w.bool(f.paddingBits != nil)
	if f.paddingBits != nil {
		w.u(24, uint64(len(f.paddingBits)))
		for _, b := range f.paddingBits {
			w.u(1, uint64(b))
		}
	}
	w.pad()
	return w
}

// testReconstruction returns a JPEG file of an APPn segment of an unknown
// type, a COM segment, bytes between segments and after EOI, a restart
// interval and padding bits, its reconstruction data, their fields and
// the bytes of their Brotli stream.
func testReconstruction(t *testing.T) (*jpegdata.JPEG, []byte, *testJPEGFields, []byte) {
	t.Helper()
	data := syntheticJPEG(t, jpegOptions{
		width: 17, height: 9, sampling: [][2]int{{2, 1}, {1, 1}, {1, 1}}, progressive: true, restart: 1,
		segments: []testSegment{{0xe5, []byte("unknown")}, {0xfe, []byte("comment")}},
		tail:     []byte("tail"),
	})
	sos := bytes.Index(data, []byte{0xff, testSOS})
	data = slices.Concat(data[:sos], []byte{0x55, 0x55}, data[sos:])
	j, err := jpegdata.Decode(data, testMaxJPEGBlocks)
	if err != nil {
		t.Fatal(err)
	}
	j.PaddingBits = []byte{1, 0, 1}
	md, err := jpegAppMetadata(j)
	if err != nil {
		t.Fatal(err)
	}
	b, err := writeJPEGReconstruction(j, md.types)
	if err != nil {
		t.Fatal(err)
	}
	f, err := readJPEGFields(b)
	if err != nil {
		t.Fatal(err)
	}
	if w := writeTestJPEGFields(f); !bytes.Equal(w.b, b[:f.brotliOffset]) {
		t.Fatal("writeTestJPEGFields does not write the fields that readJPEGFields read")
	}
	return j, b, f, b[f.brotliOffset:]
}

// TestReadJPEGReconstruction reads the reconstruction data of the JPEG
// files of testJPEGs, and of one of segments and bytes that the Brotli
// stream holds, as writeJPEGReconstruction wrote them, which must give
// what the JPEG file holds but the quantisation values, the sizes of the
// components and their coefficients, and the APPn segments that the
// codestream and the metadata boxes hold.
func TestReadJPEGReconstruction(t *testing.T) {
	maxPixels := 256 * 192
	if raceEnabled {
		maxPixels = 64 * 64
	}
	files := testJPEGs(t, maxPixels)
	j, _, _, _ := testReconstruction(t)
	for _, f := range files {
		j, err := jpegdata.Decode(f.data, testMaxJPEGBlocks)
		if err != nil {
			t.Fatal(err)
		}
		checkReadJPEGReconstruction(t, f.name, j)
	}
	checkReadJPEGReconstruction(t, "segments", j)
}

// checkReadJPEGReconstruction checks the reconstruction data of j as
// TestReadJPEGReconstruction describes.
func checkReadJPEGReconstruction(t *testing.T, name string, j *jpegdata.JPEG) {
	t.Run(name, func(t *testing.T) {
		md, err := jpegAppMetadata(j)
		if err != nil {
			t.Fatal(err)
		}
		b, err := writeJPEGReconstruction(j, md.types)
		if err != nil {
			t.Fatal(err)
		}
		rec, err := readJPEGReconstruction(b)
		if err != nil {
			t.Fatal(err)
		}
		got := rec.j
		if !slices.Equal(rec.types, md.types) {
			t.Errorf("APPn of types %v, want %v", rec.types, md.types)
		}
		for i, app := range j.Apps {
			if rec.appSizes[i] != len(app)+3 {
				t.Errorf("APPn %d of %d bytes, want %d", i, rec.appSizes[i], len(app)+3)
			}
			if md.types[i] == appUnknown && !bytes.Equal(got.Apps[i], app) || md.types[i] != appUnknown && got.Apps[i] != nil {
				t.Errorf("APPn %d of %q, want %q", i, got.Apps[i], app)
			}
		}
		if !bytes.Equal(got.Markers, j.Markers) || got.RestartInterval != j.RestartInterval || !bytes.Equal(got.Tail, j.Tail) ||
			!slices.EqualFunc(got.Comments, j.Comments, bytes.Equal) || !slices.EqualFunc(got.InterMarker, j.InterMarker, bytes.Equal) ||
			!bytes.Equal(got.PaddingBits, j.PaddingBits) {
			t.Errorf("markers, restart interval, tail, comments, bytes between segments or padding bits differ")
		}
		if len(got.Components) != len(j.Components) {
			t.Fatalf("%d components, want %d", len(got.Components), len(j.Components))
		}
		for i, c := range got.Components {
			if c.ID != j.Components[i].ID || c.Tq != j.Components[i].Tq {
				t.Errorf("component %d of identifier %d and table %d, want %d and %d", i, c.ID, c.Tq, j.Components[i].ID, j.Components[i].Tq)
			}
		}
		if len(got.QuantTables) != len(j.QuantTables) {
			t.Fatalf("%d DQT segments, want %d", len(got.QuantTables), len(j.QuantTables))
		}
		for i, seg := range got.QuantTables {
			if len(seg) != len(j.QuantTables[i]) {
				t.Fatalf("DQT segment %d of %d tables, want %d", i, len(seg), len(j.QuantTables[i]))
			}
			for k, q := range seg {
				if q.Pq != j.QuantTables[i][k].Pq || q.Tq != j.QuantTables[i][k].Tq {
					t.Errorf("quantisation table %d of segment %d differs", k, i)
				}
			}
		}
		if !slices.EqualFunc(got.HuffmanTables, j.HuffmanTables, func(a, b []jpegdata.HuffmanTable) bool {
			return slices.EqualFunc(a, b, func(a, b jpegdata.HuffmanTable) bool {
				return a.Tc == b.Tc && a.Th == b.Th && a.Counts == b.Counts && bytes.Equal(a.Values, b.Values)
			})
		}) {
			t.Errorf("Huffman tables differ")
		}
		if !slices.EqualFunc(got.Scans, j.Scans, func(a, b jpegdata.Scan) bool {
			return a.Ss == b.Ss && a.Se == b.Se && a.Ah == b.Ah && a.Al == b.Al && slices.Equal(a.Components, b.Components) &&
				slices.Equal(a.ResetPoints, b.ResetPoints) && slices.Equal(a.ExtraZeroRuns, b.ExtraZeroRuns)
		}) {
			t.Errorf("scans differ")
		}
	})
}

// TestReadJPEGReconstructionMalformed reads reconstruction data with one
// field or the Brotli stream changed, each of which must return a
// FormatError, and truncated copies, which must return errJBRDShort or,
// cut in the Brotli stream, a FormatError.
func TestReadJPEGReconstructionMalformed(t *testing.T) {
	_, data, base, stream := testReconstruction(t)
	if _, err := readJPEGReconstruction(data); err != nil {
		t.Fatal(err)
	}
	unknown, _, err := readUncompressedBrotli(stream)
	if err != nil {
		t.Fatal(err)
	}
	clone := func() *testJPEGFields {
		f := *base
		f.markers = slices.Clone(f.markers)
		f.appTypes = slices.Clone(f.appTypes)
		f.appSizes = slices.Clone(f.appSizes)
		f.comSizes = slices.Clone(f.comSizes)
		f.quant = slices.Clone(f.quant)
		f.quantIdx = slices.Clone(f.quantIdx)
		f.ids = slices.Clone(f.ids)
		f.huffman = slices.Clone(f.huffman)
		for i := range f.huffman {
			f.huffman[i].values = slices.Clone(f.huffman[i].values)
		}
		f.scans = slices.Clone(f.scans)
		for i := range f.scans {
			f.scans[i].Components = slices.Clone(f.scans[i].Components)
		}
		return &f
	}
	// with returns the fields changed by edit, and the Brotli stream of
	// the bytes that the stream of the fields holds.
	with := func(edit func(f *testJPEGFields)) []byte {
		f := clone()
		edit(f)
		w := writeTestJPEGFields(f)
		return append(w.b, stream...)
	}
	// brotliOf returns the fields of the data with the Brotli stream of b.
	brotliOf := func(b []byte) []byte {
		w := &bitWriter{}
		writeUncompressedBrotli(w, [][]byte{b})
		return append(slices.Clone(data[:base.brotliOffset]), w.b...)
	}
	// The DHT segment of AC tables, and its first table.
	ac := slices.IndexFunc(base.huffman, func(h testHuffmanCode) bool { return h.ac })
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"no scan", with(func(f *testJPEGFields) {
			f.markers = slices.DeleteFunc(f.markers, func(m byte) bool { return m == 0xda })
			f.scans = nil
		}), "no scan"},
		{"too many markers", with(func(f *testJPEGFields) {
			f.markers = append(bytes.Repeat([]byte{0xc4}, maxJPEGMarkers), f.markers...)
		}), "more than 16384 markers"},
		{"APPn of type 4", with(func(f *testJPEGFields) { f.appTypes[0] = 4 }), "of type 4"},
		{"APPn of no length", with(func(f *testJPEGFields) { f.appSizes[0] = 2 }), "APPn segment of no length"},
		{"COM of no length", with(func(f *testJPEGFields) { f.comSizes[0] = 2 }), "COM segment of no length"},
		{"4 quantisation tables", with(func(f *testJPEGFields) {
			f.quant = append(f.quant, [3]int{0, 2, 1}, [3]int{0, 3, 1})
		}), "4 quantisation tables"},
		{"quantisation table of no segment", with(func(f *testJPEGFields) { f.quant[len(f.quant)-1][2] = 0 }), "of no DQT segment"},
		{"component of no table", with(func(f *testJPEGFields) { f.quantIdx[1] = len(f.quant) }), "component of quantisation table"},
		{"table 0 unused", with(func(f *testJPEGFields) {
			f.quantIdx = []int{1, 1, 1}
		}), "table 0 that no component uses"},
		{"2 components", with(func(f *testJPEGFields) {
			f.compType, f.ids, f.quantIdx = jpegCustom, []int{1, 2}, []int{0, 1}
		}), "2 components"},
		{"Huffman value twice", with(func(f *testJPEGFields) {
			h := &f.huffman[0]
			h.values[1] = h.values[0]
		}), "twice"},
		{"Huffman without 256 last", with(func(f *testJPEGFields) {
			h := &f.huffman[ac]
			h.values[len(h.values)-1] = 255
		}), "without the value 256 last"},
		{"Huffman 256 before its last", with(func(f *testJPEGFields) {
			h := &f.huffman[ac]
			h.values[0], h.values[len(h.values)-1] = huffmanEnd, h.values[0]
		}), "before its last"},
		{"DC value 12", with(func(f *testJPEGFields) {
			h := &f.huffman[0]
			h.values[0] = numDCSymbols
		}), "DC Huffman table of the value 12"},
		{"Huffman of 258 values", with(func(f *testJPEGFields) {
			h := &f.huffman[ac]
			h.counts = [17]int{15: 200, 16: 58}
			h.values = nil
			for v := range 257 {
				h.values = append(h.values, v)
			}
			h.values = append(h.values, huffmanEnd)
		}), "258 values"},
		{"Huffman codes of length 0", with(func(f *testJPEGFields) {
			h := &f.huffman[0]
			i := slices.IndexFunc(h.counts[:], func(n int) bool { return n != 0 })
			h.counts[0], h.counts[i] = 1, h.counts[i]-1
		}), "codes of length 0"},
		{"Huffman table of no segment", with(func(f *testJPEGFields) { f.huffman[len(f.huffman)-1].last = false }), "of no DHT segment"},
		{"empty Huffman table after others", with(func(f *testJPEGFields) {
			f.huffman[0].last = false
			f.huffman = slices.Insert(f.huffman, 1, testHuffmanCode{last: true})
		}), "empty JPEG Huffman table after others"},
		{"scan of 4 components", with(func(f *testJPEGFields) {
			s := &f.scans[0]
			s.Components = append(s.Components, s.Components[0])
			s.Components = append(s.Components, s.Components...)[:4]
		}), "scan of 4 components"},
		{"scan of component 3", with(func(f *testJPEGFields) { f.scans[0].Components[0].Component = 3 }), "scan of component 3"},
		{"reset point past the blocks", with(func(f *testJPEGFields) {
			f.scans[0].ResetPoints = []int{maxJPEGBlockIndex}
		}), "JPEG block 201326592"},
		{"5 zero runs", with(func(f *testJPEGFields) {
			f.scans[0].ExtraZeroRuns = []jpegdata.ZeroRuns{{Block: 0, Count: 5}}
		}), "5 ZRL symbols"},
		{"zero runs past the blocks", with(func(f *testJPEGFields) {
			f.scans[0].ExtraZeroRuns = []jpegdata.ZeroRuns{{Block: maxJPEGBlockIndex + 1, Count: 1}}
		}), "JPEG block 201326593"},
		{"padding bits past the end", func() []byte {
			f := clone()
			f.paddingBits = []byte{1}
			w := writeTestJPEGFields(f)
			// The count of the padding bits is the last field, of 24 bits,
			// before the bit and the zero padding.
			at := w.n - 8 - 24
			for i := range uint64(24) {
				w.b[(at+i)/8] |= 1 << ((at + i) % 8)
			}
			return w.b
		}(), "ends before its fields"},
		{"Brotli stream of fewer bytes", brotliOf(unknown[:len(unknown)-1]), "of 25 bytes, not 26"},
		{"Brotli stream of more bytes", brotliOf(append(slices.Clone(unknown), 0)), "of more than 26 bytes"},
		{"Brotli stream cut short", append(slices.Clone(data[:base.brotliOffset]), stream[:len(stream)-1]...), "cut short"},
		{"bytes after the Brotli stream", append(slices.Clone(data), 0), "Brotli stream of JPEG reconstruction data: "},
		{"APPn of another marker", brotliOf(slices.Concat([]byte{0xe6}, unknown[1:])), "not its marker 0xe5"},
		{"APPn of another length", brotliOf(slices.Concat(unknown[:2], []byte{unknown[2] + 1}, unknown[3:])), "not its marker 0xe5"},
		{"COM of another marker", func() []byte {
			b := slices.Clone(unknown)
			b[base.appSizes[0]] = 0xfd
			return brotliOf(b)
		}(), "not its marker 0xfe"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := readJPEGReconstruction(c.data)
			var fe FormatError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("returned %v, want a FormatError of %q", err, c.want)
			}
		})
	}

	for n := range len(data) {
		_, err := readJPEGReconstruction(data[:n])
		var fe FormatError
		switch {
		case n < base.brotliOffset-1 && err != errJBRDShort:
			t.Errorf("%d bytes of fields: returned %v, want %v", n, err, errJBRDShort)
		case !errors.As(err, &fe):
			t.Errorf("%d bytes: returned %v, want a FormatError", n, err)
		}
	}
}
