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
	"math"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestSplinesDrawn decodes frames whose curves have no thickness, which
// leave the samples as they were coded, and frames whose curves do, which
// change a sample on the curve and leave one far from it.
func TestSplinesDrawn(t *testing.T) {
	h := rgba(Dimensions{16, 12})
	h.Metadata.ExtraChannels = nil
	const n = 16 * 12
	chans := make([][]int32, 3)
	for c := range chans {
		chans[c] = make([]int32, n)
		for i := range chans[c] {
			chans[c][i] = 40
		}
	}
	frame := func(curves []testSpline, adjust int32) (*Image, error) {
		t.Helper()
		stream := splineStream(t, adjust, curves)
		f := layer(h, func(f *FrameHeader) { f.Flags = FlagSplines })
		in, parsed := splineLayers(t, h, []*bitWriter{stream}, testLayer{f, chans})
		img, err := Decode(in, parsed, 5)
		if err == nil {
			checkImage(t, img, parsed)
		}
		fr, ferr := ParseFrame(in, parsed.Len, parsed, 5)
		if ferr != nil {
			t.Fatal(ferr)
		}
		if _, merr := DecodeModular(in, parsed, fr); merr != UnsupportedError("splines") {
			t.Errorf("DecodeModular returned %v", merr)
		}
		return img, err
	}
	points := [][2]int32{{2, 2}, {8, 6}, {13, 3}}
	img, err := frame([]testSpline{dcSpline(points, 1000, 0)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range pixels(img) {
		for c, v := range p {
			if v != 40 {
				t.Errorf("pixel %d channel %d = %d with a curve of no thickness", i, c, v)
			}
		}
	}
	img, err = frame([]testSpline{dcSpline(points, 1000, 4)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	pix := pixels(img)
	on := pix[2*16+2][1] != 40 || pix[6*16+8][1] != 40
	if !on {
		t.Error("a curve of some thickness left the samples on it unchanged")
	}
	if pix[11*16+0][0] != 40 || pix[11*16+0][1] != 40 || pix[11*16+0][2] != 40 {
		t.Errorf("pixel far from the curve = %v", pix[11*16])
	}
	if _, err := frame([]testSpline{dcSpline(points, 500, 16), dcSpline([][2]int32{{1, 10}, {12, 1}}, 500, 16)}, 3); err != nil {
		t.Fatal(err)
	}
}

// TestSplinesMalformed decodes curves that libjxl's decoder rejects, and
// truncated and corrupted copies of well-formed ones, which must return
// a documented error or decode, and not panic.
func TestSplinesMalformed(t *testing.T) {
	h := rgba(Dimensions{8, 8})
	h.Metadata.ExtraChannels = nil
	n := 8 * 8
	chans := make([][]int32, 3)
	for c := range chans {
		chans[c] = make([]int32, n)
	}
	decode := func(curves []testSpline) error {
		t.Helper()
		stream := splineStream(t, 0, curves)
		f := layer(h, func(f *FrameHeader) { f.Flags = FlagSplines })
		in, parsed := splineLayers(t, h, []*bitWriter{stream}, testLayer{f, chans})
		_, err := Decode(in, parsed, 5)
		return err
	}
	huge := dcSpline([][2]int32{{0, 0}, {4, 0}}, 0, 0)
	for i := range huge.sigma {
		huge.sigma[i] = 100000
	}
	weird := dcSpline([][2]int32{{1, 1}, {3, 2}}, 1, 1)
	weird.color[0][1] = math.MinInt32
	cases := []struct {
		name   string
		curves []testSpline
		kind   string
	}{
		{"too many", []testSpline{dcSpline([][2]int32{{0, 0}}, 0, 1)}, "format"},
		{"coordinates", []testSpline{dcSpline([][2]int32{{1 << 23, 0}}, 0, 1)}, "format"},
		{"delta", []testSpline{dcSpline([][2]int32{{0, 0}, {math.MaxInt32, 0}}, 0, 1)}, "format"},
		{"identical", []testSpline{dcSpline([][2]int32{{3, 3}, {3, 3}}, 0, 1)}, "format"},
		{"weird", []testSpline{weird}, "format"},
		{"area", []testSpline{huge}, "format"},
	}
	// A count past the bound is a symbol, not a curve of one point. The
	// "too many" case above is one point, which is within the bound of
	// an 8 × 8 frame; replace its count.
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := decode(tt.curves)
			if tt.name == "too many" {
				err = decodeTooManySplines(t, h, chans)
			}
			if errorKind(err) != tt.kind {
				t.Fatalf("returned %v, want %s", err, tt.kind)
			}
		})
	}
	for i, cs := range splineSeeds(t)[:4] {
		img, err := func() (*Image, error) {
			parsed, err := ParseHeaders(cs, 5)
			if err != nil {
				t.Fatal(err)
			}
			return Decode(cs, parsed, 5)
		}()
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		checkImage(t, img, mustHeaders(t, cs))
		check := func(in []byte, truncated bool) {
			parsed, err := ParseHeaders(in, 5)
			if err == nil {
				var got *Image
				if got, err = Decode(in, parsed, 5); err == nil {
					checkImage(t, got, parsed)
					return
				}
			}
			if k := errorKind(err); truncated && k != "eof" || k != "eof" && k != "format" && k != "unsupported" {
				t.Errorf("seed %d, %d bytes: returned %v", i, len(in), err)
			}
		}
		for _, in := range imagetest.Truncations(cs) {
			check(in, true)
		}
		for _, in := range imagetest.Mutations(cs, uint64(i), 80) {
			check(in, false)
		}
	}
}

func mustHeaders(t *testing.T, cs []byte) *Headers {
	t.Helper()
	h, err := ParseHeaders(cs, 5)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// decodeTooManySplines decodes a frame that codes more curves than its
// size allows.
func decodeTooManySplines(t *testing.T, h *Headers, chans [][]int32) error {
	t.Helper()
	var syms []entropySymbol
	add := func(ctx int, v uint32) { syms = append(syms, entropySymbol{ctx: uint32(ctx), value: v}) }
	add(splineCountContext, 1000)
	var w bitWriter
	if err := writeEntropyStream(&w, numSplineContexts, syms, entropyOptions{}); err != nil {
		t.Fatal(err)
	}
	f := layer(h, func(f *FrameHeader) { f.Flags = FlagSplines })
	in, parsed := splineLayers(t, h, []*bitWriter{&w}, testLayer{f, chans})
	_, err := Decode(in, parsed, 5)
	return err
}
