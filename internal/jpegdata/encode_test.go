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
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"reflect"
	"testing"
)

// samplings are the sampling factors of the synthetic frames: those
// that image/jpeg decodes, which the tests compare it on, and others.
var samplings = []struct {
	name    string
	factors [][2]int
	decodes bool // image/jpeg decodes the frame
}{
	{"gray", [][2]int{{1, 1}}, true},
	{"gray-2x2", [][2]int{{2, 2}}, true},
	{"444", [][2]int{{1, 1}, {1, 1}, {1, 1}}, true},
	{"422", [][2]int{{2, 1}, {1, 1}, {1, 1}}, true},
	{"420", [][2]int{{2, 2}, {1, 1}, {1, 1}}, true},
	{"440", [][2]int{{1, 2}, {1, 1}, {1, 1}}, true},
	{"411", [][2]int{{4, 1}, {1, 1}, {1, 1}}, true},
	{"410", [][2]int{{4, 2}, {1, 1}, {1, 1}}, true},
	{"cmyk", [][2]int{{1, 1}, {1, 1}, {1, 1}, {1, 1}}, true},
	{"chroma-larger", [][2]int{{1, 1}, {2, 2}, {1, 1}}, false},
	{"non-integral", [][2]int{{2, 1}, {3, 1}, {1, 1}}, false},
	{"two", [][2]int{{1, 2}, {2, 1}}, false},
}

// sizes are the sizes of the synthetic frames.
var sizes = [][2]int{{1, 1}, {17, 13}, {33, 20}, {64, 64}}

// decodeImage returns what image/jpeg decodes from data.
func decodeImage(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	m, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		tb.Fatalf("image/jpeg: %v", err)
	}
	return m
}

// TestEncodeScans writes synthetic frames of every sampling and size in
// sequential and progressive scans, with and without restart intervals,
// and checks the coded data against image/jpeg, which decodes each to
// the image that it decodes from the frame in one sequential scan: that
// the progressive scans code the same coefficients, as T.81 has them
// coded. Decode must return the scans and coefficients written.
func TestEncodeScans(t *testing.T) {
	for _, sp := range samplings {
		for _, sz := range sizes {
			for _, ri := range []int{0, 1, 3} {
				name := fmt.Sprintf("%s/%dx%d/ri%d", sp.name, sz[0], sz[1], ri)
				t.Run(name, func(t *testing.T) {
					j := synthetic(sz[0], sz[1], sp.factors, uint64(sz[0]*31+sz[1]))
					if len(sp.factors) == 4 {
						// image/jpeg reads four components as CMYK
						// only after an Adobe APP14 segment.
						j.Apps = [][]byte{[]byte("Adobe\x00\x64\x00\x00\x00\x00\x00")}
						j.Markers = append([]byte{markerAPP0 + 14}, j.Markers...)
					}
					if ri > 0 {
						j.RestartInterval = ri
						j.Markers = append(j.Markers, markerDRI)
					}
					hv := 0
					for _, f := range sp.factors {
						hv += f[0] * f[1]
					}
					scripts := map[string]*JPEG{
						"separate":      withScans(j, sequentialScans(j, true), false),
						"spectral":      withScans(j, progressiveScans(j, false), true),
						"approximation": withScans(j, progressiveScans(j, true), true),
					}
					if hv <= 10 {
						// Section B.2.3: an MCU holds at most 10 blocks.
						scripts["interleaved"] = withScans(j, sequentialScans(j, false), false)
					}
					// image/jpeg counts the restart interval of a scan
					// of one component of a subsampled frame in MCUs of
					// the frame, where T.81 counts the blocks of the
					// component (Section A.2.2), so it is compared only
					// on the scan of every component there.
					compared := sp.decodes
					oneScan := false
					for _, f := range sp.factors {
						if f != sp.factors[0] && ri > 0 {
							oneScan = true
						}
					}
					var want image.Image
					if compared && !oneScan {
						want = decodeImage(t, encode(t, scripts["separate"]))
					} else if compared && scripts["interleaved"] != nil {
						want = decodeImage(t, encode(t, scripts["interleaved"]))
					}
					for name, k := range scripts {
						data := encode(t, k)
						got, err := Decode(data, testMaxBlocks)
						if err != nil {
							t.Fatalf("%s: Decode: %v", name, err)
						}
						checkSame(t, name, got, k)
						if want != nil && (!oneScan || name == "interleaved") {
							if m := decodeImage(t, data); !sameImage(m, want) {
								t.Errorf("%s: image/jpeg decodes another image", name)
							}
						}
					}
				})
			}
		}
	}
}

// sameImage reports whether a and b have the same pixels. The buffers
// of image/jpeg also hold the blocks that pad the image to whole MCUs,
// which a scan of one component does not code.
func sameImage(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				return false
			}
		}
	}
	return true
}

// checkSame checks that Decode returned the frame, the scans and the
// coefficients of want.
func checkSame(tb testing.TB, name string, got, want *JPEG) {
	tb.Helper()
	if got.Width != want.Width || got.Height != want.Height || len(got.Components) != len(want.Components) {
		tb.Fatalf("%s: Decode returned a frame of %dx%d and %d components", name, got.Width, got.Height, len(got.Components))
	}
	for i := range got.Components {
		g, w := got.Components[i], want.Components[i]
		if g.ID != w.ID || g.H != w.H || g.V != w.V || g.Tq != w.Tq || g.BlocksX != w.BlocksX || g.BlocksY != w.BlocksY {
			tb.Fatalf("%s: component %d is %+v, want %+v", name, i, g, w)
		}
		if !reflect.DeepEqual(g.Coeffs, w.Coeffs) {
			tb.Fatalf("%s: component %d has other coefficients", name, i)
		}
	}
	if len(got.Scans) != len(want.Scans) {
		tb.Fatalf("%s: Decode returned %d scans, want %d", name, len(got.Scans), len(want.Scans))
	}
	for i := range got.Scans {
		g, w := got.Scans[i], want.Scans[i]
		if !reflect.DeepEqual(g.Components, w.Components) || g.Ss != w.Ss || g.Se != w.Se || g.Ah != w.Ah || g.Al != w.Al {
			tb.Fatalf("%s: scan %d is %+v, want %+v", name, i, g, w)
		}
		if len(g.ResetPoints)+len(w.ResetPoints) > 0 && !reflect.DeepEqual(g.ResetPoints, w.ResetPoints) {
			tb.Errorf("%s: scan %d has reset points %v, want %v", name, i, g.ResetPoints, w.ResetPoints)
		}
		if len(g.ExtraZeroRuns)+len(w.ExtraZeroRuns) > 0 && !reflect.DeepEqual(g.ExtraZeroRuns, w.ExtraZeroRuns) {
			tb.Errorf("%s: scan %d has extra zero runs %v, want %v", name, i, g.ExtraZeroRuns, w.ExtraZeroRuns)
		}
	}
	if !reflect.DeepEqual(got.PaddingBits, want.PaddingBits) {
		tb.Errorf("%s: padding bits %v, want %v", name, got.PaddingBits, want.PaddingBits)
	}
}

// TestEncodeChoices writes the coding choices that the model records,
// which no Huffman-coded data needs: extra ZRL symbols before the end of
// a block, end-of-band runs ended early, and padding bits of zeros, in
// sequential and progressive scans. image/jpeg must decode each file to
// the image it decodes without them, and Decode must return them.
func TestEncodeChoices(t *testing.T) {
	for _, sp := range samplings[:5] {
		t.Run(sp.name, func(t *testing.T) {
			j := synthetic(33, 20, sp.factors, 7)
			for _, progressive := range []bool{false, true} {
				k := withScans(j, sequentialScans(j, true), false)
				if progressive {
					k = withScans(j, progressiveScans(j, true), true)
				}
				want := decodeImage(t, encode(t, k))
				for si := range k.Scans {
					s := &k.Scans[si]
					s.ExtraZeroRuns, s.ResetPoints = extraZeroRuns(k, s), resetPoints(k, s)
				}
				// Find how many padding bits the file has.
				for n := 0; ; n++ {
					k.PaddingBits = make([]byte, n)
					if err := Encode(&bytes.Buffer{}, k); err == nil {
						break
					} else if n > 8*len(k.Scans)+8 {
						t.Fatal(err)
					}
				}
				if len(k.PaddingBits) == 0 {
					k.PaddingBits = nil
				}
				data := encode(t, k)
				got, err := Decode(data, testMaxBlocks)
				if err != nil {
					t.Fatalf("progressive %v: Decode: %v", progressive, err)
				}
				checkSame(t, fmt.Sprint("progressive ", progressive), got, k)
				if m := decodeImage(t, data); !sameImage(m, want) {
					t.Errorf("progressive %v: image/jpeg decodes another image", progressive)
				}
				var points, runs int
				for _, s := range got.Scans {
					points += len(s.ResetPoints)
					runs += len(s.ExtraZeroRuns)
				}
				if runs == 0 || progressive && points == 0 || got.PaddingBits == nil {
					t.Errorf("progressive %v: %d reset points, %d extra zero runs and padding bits %v coded", progressive, points, runs, got.PaddingBits)
				}
			}
		})
	}
}

// extraZeroRuns returns extra ZRL symbols for every third block of scan
// s that has room for them before the end of its band, as many as fit.
func extraZeroRuns(j *JPEG, s *Scan) []ZeroRuns {
	if s.Ah != 0 || s.Se == 0 {
		return nil
	}
	var runs []ZeroRuns
	for b, block := range scanBlocks(j, s) {
		last := s.Ss - 1
		for k := s.Ss; k <= s.Se; k++ {
			if v := block[zigzag[k]]; v>>s.Al != 0 && -v>>s.Al != 0 {
				last = k
			}
		}
		if n := min((s.Se-last)/16, 4); n > 0 && b%3 == 0 {
			runs = append(runs, ZeroRuns{Block: b, Count: n})
		}
	}
	return runs
}

// resetPoints returns reset points before every other block of
// progressive AC scan s that starts an end-of-band run after a block
// that ended one: one with no coefficient in its band that the scan
// codes as non-zero.
func resetPoints(j *JPEG, s *Scan) []int {
	if !j.Progressive() || s.Ss == 0 {
		return nil
	}
	blocks := scanBlocks(j, s)
	inRun := func(b int) bool {
		block := blocks[b]
		for k := s.Ss; k <= s.Se; k++ {
			v := int(block[zigzag[k]])
			if v < 0 {
				v = -v
			}
			if v>>s.Al != 0 && (s.Ah == 0 || v>>s.Al == 1) {
				return false
			}
		}
		return true
	}
	var points []int
	for b := 1; b < len(blocks); b++ {
		if inRun(b-1) && inRun(b) && len(points)%2 == 0 && b%2 == 0 {
			points = append(points, b)
		}
	}
	return points
}

// TestEncodeSegments writes the segments that Decode keeps as they are:
// APPn and COM segments, bytes between segments and after EOI, an RSTn
// marker outside a scan, an empty DHT segment, Huffman tables redefined
// between scans and 16-bit quantisation values.
func TestEncodeSegments(t *testing.T) {
	j := synthetic(17, 13, [][2]int{{2, 2}, {1, 1}, {1, 1}}, 3)
	k := withScans(j, progressiveScans(j, true), true)
	k.Apps = [][]byte{[]byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x00\x00"), {}}
	k.Comments = [][]byte{[]byte("a comment")}
	k.InterMarker = [][]byte{{0xff, 0xff}, []byte("junk\xff\x00"), {0xff}}
	k.Tail = []byte("after the end")
	q := k.QuantTables[0][0]
	q.Pq = 1
	q.Values[5] = 300
	k.QuantTables = append(k.QuantTables, []QuantTable{q})
	k.Components[2].Tq = 0
	k.HuffmanTables = append(k.HuffmanTables, []HuffmanTable{}, fixedTables(0, true))
	// The frame header and the first Huffman tables, then the scans
	// with the tables redefined before the refinement scans.
	markers := []byte{markerAPP0, MarkerData, markerAPP0 + 13, markerCOM, markerDQT, markerSOF2, markerDHT}
	for i := range k.Scans {
		if k.Scans[i].Ah != 0 && k.Scans[i-1].Ah == 0 {
			markers = append(markers, markerDHT, markerDHT, MarkerData, markerDQT)
		}
		markers = append(markers, markerSOS)
	}
	k.Markers = append(markers, MarkerData, markerRST0+5, markerEOI)
	data := encode(t, k)
	got, err := Decode(data, testMaxBlocks)
	if err != nil {
		t.Fatal(err)
	}
	checkSame(t, "segments", got, k)
	if !reflect.DeepEqual(got.Markers, k.Markers) || !reflect.DeepEqual(got.Apps, k.Apps) || !reflect.DeepEqual(got.Comments, k.Comments) ||
		!reflect.DeepEqual(got.InterMarker, k.InterMarker) || !bytes.Equal(got.Tail, k.Tail) ||
		!reflect.DeepEqual(got.QuantTables, k.QuantTables) || !reflect.DeepEqual(got.HuffmanTables, k.HuffmanTables) {
		t.Errorf("Decode returned the segments\n%x\n%q %q %q %q, want\n%x\n%q %q %q %q",
			got.Markers, got.Apps, got.Comments, got.InterMarker, got.Tail,
			k.Markers, k.Apps, k.Comments, k.InterMarker, k.Tail)
	}
}

// TestEncodeCoefficientCount checks that Encode returns a FormatError for
// a component of 8192 × 8192 blocks without coefficients: its 2^32
// coefficients wrap to 0 in a 32-bit int, the length of none.
func TestEncodeCoefficientCount(t *testing.T) {
	k := synthetic(8, 8, [][2]int{{1, 1}}, 1)
	j := withScans(k, sequentialScans(k, false), false)
	j.Width, j.Height = 65535, 65535
	j.Components = []Component{{ID: 1, H: 1, V: 1, BlocksX: 8192, BlocksY: 8192}}
	var fe FormatError
	if err := Encode(io.Discard, j); !errors.As(err, &fe) {
		t.Errorf("Encode returned %v", err)
	}
}

// TestEncodeInvalid checks that Encode returns a FormatError, without
// panicking, for JPEGs that describe no file Decode accepts.
func TestEncodeInvalid(t *testing.T) {
	j := synthetic(17, 13, [][2]int{{2, 2}, {1, 1}, {1, 1}}, 5)
	valid := func() *JPEG {
		k := withScans(j, progressiveScans(j, true), true)
		k.Components = append([]Component(nil), k.Components...)
		k.Scans = append([]Scan(nil), k.Scans...)
		return k
	}
	for _, c := range []struct {
		name   string
		change func(k *JPEG)
	}{
		{"no markers", func(k *JPEG) { k.Markers = nil }},
		{"no EOI", func(k *JPEG) { k.Markers = k.Markers[:len(k.Markers)-1] }},
		{"marker after EOI", func(k *JPEG) { k.Markers = append(k.Markers, markerCOM) }},
		{"unknown marker", func(k *JPEG) { k.Markers[0] = 0xc3 }},
		{"two frames", func(k *JPEG) { k.Markers[0] = markerSOF2 }},
		{"scan before frame", func(k *JPEG) { k.Markers[1], k.Markers[3] = k.Markers[3], k.Markers[1] }},
		{"missing segment", func(k *JPEG) { k.Markers = append([]byte{markerCOM}, k.Markers...) }},
		{"segment not written", func(k *JPEG) { k.Apps = [][]byte{{}} }},
		{"long segment", func(k *JPEG) {
			k.Apps = [][]byte{make([]byte, 65534)}
			k.Markers = append([]byte{markerAPP0}, k.Markers...)
		}},
		{"size", func(k *JPEG) { k.Width = 0 }},
		{"blocks", func(k *JPEG) { k.Components[0].BlocksX++ }},
		{"coefficients", func(k *JPEG) { k.Components[1].Coeffs = k.Components[1].Coeffs[1:] }},
		{"sampling", func(k *JPEG) { k.Components[1].H = 5 }},
		{"sampling that overflows the MCU width", func(k *JPEG) { k.Components[1].H = math.MaxInt>>2 + 1 }},
		{"sampling that overflows the MCU height", func(k *JPEG) { k.Components[0].V = math.MaxInt>>2 + 1 }},
		{"identifier", func(k *JPEG) { k.Components[1].ID = k.Components[0].ID }},
		{"scan component", func(k *JPEG) { k.Scans[0].Components = []ScanComponent{{Component: 3}} }},
		{"scan table", func(k *JPEG) { k.Scans[1].Components = []ScanComponent{{Component: 0, Ta: 2}} }},
		{"scan band", func(k *JPEG) { k.Scans[1].Se = 64 }},
		{"progressive DC and AC", func(k *JPEG) { k.Scans[0].Se = 5 }},
		{"Al", func(k *JPEG) { k.Scans[1].Al = 11 }},
		{"negative Ss", func(k *JPEG) { k.Scans[1].Ss = -1 }},
		{"negative Ah", func(k *JPEG) { k.Scans[1].Ah = -1 }},
		{"negative Al", func(k *JPEG) { k.Scans[1].Al = -1 }},
		{"negative DC Al", func(k *JPEG) { k.Scans[0].Al = -1 }},
		{"reset points", func(k *JPEG) { k.Scans[1].ResetPoints = []int{5, 3} }},
		{"reset point past the scan", func(k *JPEG) { k.Scans[1].ResetPoints = []int{1 << 20} }},
		{"zero runs", func(k *JPEG) { k.Scans[1].ExtraZeroRuns = []ZeroRuns{{Block: 1, Count: 0}} }},
		{"padding", func(k *JPEG) { k.PaddingBits = []byte{} }},
		{"padding bit", func(k *JPEG) { k.PaddingBits = []byte{2} }},
		{"coefficient", func(k *JPEG) { k.Components[0].Coeffs[1] = 30000 }},
		{"DC coefficient", func(k *JPEG) { k.Components[0].Coeffs[0] = -32768 }},
		{"quantisation", func(k *JPEG) { k.QuantTables = [][]QuantTable{{{Values: [64]uint16{256}}}} }},
		{"Huffman table", func(k *JPEG) {
			k.HuffmanTables = [][]HuffmanTable{{{Tc: 1, Counts: [16]uint8{2}, Values: []uint8{0, 1}}}}
		}},
		{"restart interval", func(k *JPEG) { k.RestartInterval = 1 << 16 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := valid()
			c.change(k)
			err := Encode(&bytes.Buffer{}, k)
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Errorf("Encode returned %v, want a FormatError", err)
			}
		})
	}
}

// TestEncodeCoefficientPositions writes an 8 × 8 greyscale frame of one
// coefficient, at each of the 64 positions in turn, in a sequential and
// in progressive scans, and checks the pixels that image/jpeg decodes
// against the inverse DCT of T.81, Section A.3.3, computed here: that the
// coefficients of the model are in natural order, row by row, the
// vertical frequency down and the horizontal across, as Decode returns
// them.
func TestEncodeCoefficientPositions(t *testing.T) {
	for pos := range 64 {
		j := synthetic(8, 8, [][2]int{{1, 1}}, 1)
		c := j.Components[0].Coeffs
		clear(c)
		c[pos] = 160
		for _, progressive := range []bool{false, true} {
			k := withScans(j, sequentialScans(j, false), false)
			if progressive {
				k = withScans(j, progressiveScans(j, true), true)
			}
			m := decodeImage(t, encode(t, k)).(*image.Gray)
			u, v := pos%8, pos/8
			for y := range 8 {
				for x := range 8 {
					cu, cv := 1.0, 1.0
					if u == 0 {
						cu = 1 / math.Sqrt2
					}
					if v == 0 {
						cv = 1 / math.Sqrt2
					}
					want := 128 + 0.25*cu*cv*160*math.Cos(float64((2*x+1)*u)*math.Pi/16)*math.Cos(float64((2*y+1)*v)*math.Pi/16)
					if got := float64(m.GrayAt(x, y).Y); math.Abs(got-want) > 1.5 {
						t.Fatalf("coefficient %d, progressive %v: pixel %d, %d is %v, want %.2f", pos, progressive, x, y, got, want)
					}
				}
			}
		}
	}
}
