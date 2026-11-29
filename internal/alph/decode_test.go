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

package alph

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"runtime"
	"testing"

	xwebp "golang.org/x/image/webp"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
)

// filter applies the filtering method of RFC 9649, Section 2.7.1.2, to the
// width-wide rows of alpha and returns the residuals that unfilter undoes.
// Each residual is the value minus its predictor modulo 256, the
// predictor taken from the original values.
func filter(alpha []uint8, width int, method uint8) []uint8 {
	out := make([]uint8, len(alpha))
	at := func(x, y int) int { return int(alpha[y*width+x]) }
	for i := range alpha {
		x, y := i%width, i/width
		var pred int
		switch {
		case method == FilterNone || i == 0:
		case y == 0:
			pred = at(x-1, 0)
		case x == 0:
			pred = at(0, y-1)
		case method == FilterHorizontal:
			pred = at(x-1, y)
		case method == FilterVertical:
			pred = at(x, y-1)
		default:
			pred = int(clip(at(x-1, y) + at(x, y-1) - at(x-1, y-1)))
		}
		out[i] = alpha[i] - uint8(pred)
	}
	return out
}

// chunk returns the content of an 'ALPH' chunk for alpha, a width-wide
// plane, filtered with filtering and compressed with compression, with the
// given Preprocessing and Reserved bits.
func chunk(t testing.TB, alpha []uint8, width int, filtering, compression, preprocessing, reserved uint8) []byte {
	t.Helper()
	residuals := filter(alpha, width, filtering)
	header := reserved<<6 | preprocessing<<4 | filtering<<2 | compression
	if compression != CompressionLossless {
		return append([]byte{header}, residuals...)
	}
	bs, err := vp8l.EncodeAlpha(residuals, width, len(alpha)/width)
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte{header}, bs...)
}

// file returns a WebP file in the extended format, RFC 9649, Section 2.7,
// with an 'ALPH' chunk of content alph and frame, a VP8 key frame of size
// width × height.
func file(t testing.TB, alph, frame []byte, width, height int) []byte {
	t.Helper()
	// Figure 7: the flags, 24 reserved bits, and the canvas size less one
	// in 24 bits each.
	vp8x := make([]byte, 11)
	vp8x[0] = 0x10 // Alpha (L)
	binary.LittleEndian.PutUint32(vp8x[4:], uint32(width-1))
	binary.LittleEndian.PutUint32(vp8x[7:], uint32(height-1))
	vp8x = vp8x[:10]
	var buf bytes.Buffer
	if err := riff.WriteForm(&buf, riff.FourCC{'W', 'E', 'B', 'P'}, []riff.Chunk{
		{ID: riff.FourCC{'V', 'P', '8', 'X'}, Data: [][]byte{vp8x}},
		{ID: riff.FourCC{'A', 'L', 'P', 'H'}, Data: [][]byte{alph}},
		{ID: riff.FourCC{'V', 'P', '8', ' '}, Data: [][]byte{frame}},
	}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var filterNames = [...]string{"none", "horizontal", "vertical", "gradient"}

// TestDecodeRoundTrip encodes the alpha of every corpus image with alpha,
// and of planes that make every filter wrap and clip, with every filtering
// method, raw and compressed, and checks that Decode returns it exactly.
// For the corpus it also wraps the chunk in a file with the image's VP8
// frame, and requires Combine to return what golang.org/x/image/webp
// decodes from that file, planes and alpha.
func TestDecodeRoundTrip(t *testing.T) {
	type plane struct {
		name          string
		alpha         []uint8
		width, height int
		src           image.Image
	}
	var planes []plane
	for _, c := range imagetest.Corpus() {
		if a := Plane(c.Image); a != nil {
			b := c.Image.Bounds()
			planes = append(planes, plane{c.Name, a, b.Dx(), b.Dy(), c.Image})
		}
	}
	// Extremes next to each other wrap modulo 256 in every filter, and
	// make the gradient predictor clip at both ends.
	extremes := make([]uint8, 17*9)
	for i := range extremes {
		extremes[i] = []uint8{0, 255, 1, 254, 128}[(i*7+i/17)%5]
	}
	planes = append(planes,
		plane{"extremes-17x9", extremes, 17, 9, nil},
		plane{"single", []uint8{0x5a}, 1, 1, nil},
		plane{"column", extremes[:9], 1, 9, nil},
		plane{"row", extremes[:17], 17, 1, nil},
	)
	for _, p := range planes {
		var frame []byte
		if p.src != nil {
			var err error
			if frame, err = vp8.Encode(p.src, 75); err != nil {
				t.Fatal(err)
			}
		}
		for f := range uint8(4) {
			for c := range uint8(2) {
				t.Run(fmt.Sprintf("%s/%s/compression%d", p.name, filterNames[f], c), func(t *testing.T) {
					data := chunk(t, p.alpha, p.width, f, c, PreprocessingNone, 0)
					got, err := Decode(data, p.width, p.height)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, p.alpha) {
						t.Fatal("decoded alpha differs")
					}
					if frame == nil {
						return
					}
					m, err := vp8.Decode(frame)
					if err != nil {
						t.Fatal(err)
					}
					nycc, err := Combine(m, got)
					if err != nil {
						t.Fatal(err)
					}
					ref, err := xwebp.Decode(bytes.NewReader(file(t, data, frame, p.width, p.height)))
					if err != nil {
						t.Fatalf("golang.org/x/image/webp: %v", err)
					}
					want, ok := ref.(*image.NYCbCrA)
					if !ok {
						t.Fatalf("golang.org/x/image/webp returned %T", ref)
					}
					if err := imagetest.CompareYCbCr(&nycc.YCbCr, &want.YCbCr); err != nil {
						t.Errorf("planes against golang.org/x/image/webp: %v", err)
					}
					for y := range p.height {
						if !bytes.Equal(nycc.A[nycc.AOffset(0, y):][:p.width], want.A[want.AOffset(0, y):][:p.width]) {
							t.Fatalf("alpha row %d differs from golang.org/x/image/webp", y)
						}
					}
				})
			}
		}
	}
}

// TestDecodeFilterValues checks unfilter on a 3 × 3 plane worked out by
// hand from the formulas of Section 2.7.1.2, independently of filter: the
// predictors at the edges, wrapping modulo 256, and the gradient
// predictor clipped at 0 and at 255.
func TestDecodeFilterValues(t *testing.T) {
	residuals := []uint8{
		10, 250, 3,
		200, 7, 100,
		1, 2, 255,
	}
	for _, tc := range []struct {
		method uint8
		want   []uint8
	}{
		{FilterNone, residuals},
		// Rows: 10, 10+250=4, 4+3=7; 10+200=210, 210+7=217, 217+100=61;
		// 210+1=211, 211+2=213, 213+255=212.
		{FilterHorizontal, []uint8{10, 4, 7, 210, 217, 61, 211, 213, 212}},
		// Top row from the left, then each from above: 210, 4+7=11,
		// 7+100=107; 210+1=211, 11+2=13, 107+255=106.
		{FilterVertical, []uint8{10, 4, 7, 210, 11, 107, 211, 13, 106}},
		// (1,1): clip(210+4-10)=204, +7=211. (2,1): clip(211+7-4)=214,
		// +100=58. (1,2): clip(211+211-210)=212, +2=214. (2,2):
		// clip(214+58-211)=61, +255=60. Then the clipped cases below.
		{FilterGradient, []uint8{10, 4, 7, 210, 211, 58, 211, 214, 60}},
	} {
		got := append([]uint8(nil), residuals...)
		unfilter(got, 3, tc.method)
		if !bytes.Equal(got, tc.want) {
			t.Errorf("%s: unfilter = %v, want %v", filterNames[tc.method], got, tc.want)
		}
	}

	// A + B - C below 0: A = 0, B = 0, C = 200 predicts 0, not -200.
	// Above 255: A = 200, B = 200, C = 0 predicts 255, not 400.
	for _, tc := range []struct {
		residuals []uint8
		want      uint8
	}{
		{[]uint8{200, 56, 56, 5}, 5},    // 200, 0; 0, then 0 + 5.
		{[]uint8{0, 200, 200, 3}, 2},    // 0, 200; 200, then 255 + 3.
		{[]uint8{100, 50, 30, 20}, 200}, // 100, 150; 130, then 180 + 20.
	} {
		got := append([]uint8(nil), tc.residuals...)
		unfilter(got, 2, FilterGradient)
		if got[3] != tc.want {
			t.Errorf("gradient of %v: last value %d, want %d", tc.residuals, got[3], tc.want)
		}
	}
}

// TestDecodeHeader checks how Decode reads each field of the header byte:
// the Reserved bits are ignored and Preprocessing is a hint, so neither
// changes the values, while the undefined values of Preprocessing and of
// the compression method are rejected.
func TestDecodeHeader(t *testing.T) {
	alpha := make([]uint8, 8*8)
	for i := range alpha {
		alpha[i] = uint8(i * 5)
	}
	for c := range uint8(2) {
		for _, tc := range []struct {
			preprocessing, reserved uint8
			ok                      bool
		}{
			{PreprocessingNone, 0, true},
			{PreprocessingLevelReduction, 0, true},
			{2, 0, false},
			{3, 0, false},
			{PreprocessingNone, 1, true},
			{PreprocessingNone, 2, true},
			{PreprocessingLevelReduction, 3, true},
		} {
			data := chunk(t, alpha, 8, FilterGradient, c, tc.preprocessing, tc.reserved)
			got, err := Decode(data, 8, 8)
			var fe FormatError
			switch {
			case !tc.ok && !errors.As(err, &fe):
				t.Errorf("header %#02x: err = %v, want a FormatError", data[0], err)
			case tc.ok && err != nil:
				t.Errorf("header %#02x: %v", data[0], err)
			case tc.ok && !bytes.Equal(got, alpha):
				t.Errorf("header %#02x: decoded alpha differs", data[0])
			}
		}
	}
	for _, c := range []uint8{2, 3} {
		data := append([]byte{c}, make([]byte, 64)...)
		var fe FormatError
		if _, err := Decode(data, 8, 8); !errors.As(err, &fe) {
			t.Errorf("compression method %d: err = %v, want a FormatError", c, err)
		}
	}
}

// TestDecodeSize checks the plane size and the length of raw data: data
// that ends before the plane does is truncated, raw data longer than the
// plane is malformed, and a size outside that of a WebP image is rejected
// before anything is read.
func TestDecodeSize(t *testing.T) {
	raw := append([]byte{CompressionNone}, make([]byte, 12)...)
	for _, tc := range []struct {
		name          string
		data          []byte
		width, height int
		want          error
	}{
		{"empty", nil, 1, 1, io.ErrUnexpectedEOF},
		{"header only", raw[:1], 1, 1, io.ErrUnexpectedEOF},
		{"short raw", raw, 13, 1, io.ErrUnexpectedEOF},
		{"short raw at the largest size", raw, maxDimension, maxDimension, io.ErrUnexpectedEOF},
		{"long raw", raw, 11, 1, FormatError("")},
		{"long raw by a row", raw, 4, 2, FormatError("")},
		{"exact raw", raw, 4, 3, nil},
		{"exact raw, a column", raw, 1, 12, nil},
		{"zero width", raw, 0, 12, FormatError("")},
		{"zero height", raw, 12, 0, FormatError("")},
		{"negative", raw, -1, -12, FormatError("")},
		{"too wide", raw, maxDimension + 1, 1, FormatError("")},
		{"too tall", raw, 1, maxDimension + 1, FormatError("")},
		{"lossless empty", []byte{CompressionLossless}, 4, 3, io.ErrUnexpectedEOF},
	} {
		got, err := Decode(tc.data, tc.width, tc.height)
		var fe FormatError
		switch want := tc.want.(type) {
		case nil:
			if err != nil || len(got) != tc.width*tc.height {
				t.Errorf("%s: %d values, %v", tc.name, len(got), err)
			}
		case FormatError:
			if !errors.As(err, &fe) {
				t.Errorf("%s: err = %v, want a FormatError", tc.name, err)
			}
		default:
			if err != want {
				t.Errorf("%s: err = %v, want %v", tc.name, err, want)
			}
		}
	}
}

// TestDecodeLeavesInput checks that unfiltering raw data does not write to
// the chunk it was read from.
func TestDecodeLeavesInput(t *testing.T) {
	alpha := []uint8{1, 2, 3, 4, 5, 6}
	data := chunk(t, alpha, 3, FilterHorizontal, CompressionNone, 0, 0)
	before := append([]byte(nil), data...)
	if _, err := Decode(data, 3, 2); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, before) {
		t.Error("Decode modified its input")
	}
}

// TestDecodeAllocation checks that a chunk whose data is far shorter than
// the largest plane is rejected without allocating the plane, raw or
// compressed. A compressed plane can still take the full size from a few
// bytes, by LZ77 copies, but only as large as the frame already is.
func TestDecodeAllocation(t *testing.T) {
	for _, data := range [][]byte{
		append([]byte{CompressionNone}, make([]byte, 1000)...),
		{CompressionLossless},
		{CompressionLossless, 0x01},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Decode(data, maxDimension, maxDimension)
		runtime.ReadMemStats(&after)
		if err == nil {
			t.Errorf("Decode of %d bytes for the largest plane succeeded", len(data))
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
			t.Errorf("Decode of %d bytes for the largest plane allocated %d bytes", len(data), n)
		}
	}
}

// TestDecodeMalformed decodes every truncation and many mutations of
// compressed chunks, which must return a documented error or a whole
// plane.
func TestDecodeMalformed(t *testing.T) {
	var src []uint8
	var w, h int
	for _, c := range imagetest.Corpus() {
		if c.Name == "alpha-binary" {
			src = Plane(c.Image)
			b := c.Image.Bounds()
			w, h = b.Dx(), b.Dy()
		}
	}
	for f := range uint8(4) {
		data := chunk(t, src, w, f, CompressionLossless, 0, 0)
		inputs := append(imagetest.Truncations(data), imagetest.Mutations(data, uint64(f), 300)...)
		for i, v := range inputs {
			got, err := Decode(v, w, h)
			if err != nil {
				checkError(t, fmt.Sprintf("%s input %d", filterNames[f], i), err)
			} else if len(got) != w*h {
				t.Errorf("%s input %d: %d values for %dx%d", filterNames[f], i, len(got), w, h)
			}
		}
	}
}

// checkError fails t unless err is one that Decode documents.
func checkError(t *testing.T, name string, err error) {
	t.Helper()
	var fe FormatError
	var lfe vp8l.FormatError
	var lue vp8l.UnsupportedError
	if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &lfe) && !errors.As(err, &lue) {
		t.Errorf("%s: undocumented error %v", name, err)
	}
}

func TestCombine(t *testing.T) {
	frame := image.NewYCbCr(image.Rect(0, 0, 5, 3), image.YCbCrSubsampleRatio420)
	for i := range frame.Y {
		frame.Y[i] = uint8(i)
	}
	alpha := make([]uint8, 15)
	for i := range alpha {
		alpha[i] = uint8(i * 17)
	}
	m, err := Combine(frame, alpha)
	if err != nil {
		t.Fatal(err)
	}
	if m.Rect != frame.Rect || &m.Y[0] != &frame.Y[0] || &m.A[0] != &alpha[0] {
		t.Error("Combine does not share the frame and the plane")
	}
	for y := range 3 {
		for x := range 5 {
			if c := m.NYCbCrAAt(x, y); c.Y != frame.Y[frame.YOffset(x, y)] || c.A != alpha[y*5+x] {
				t.Errorf("(%d, %d) = %v", x, y, c)
			}
		}
	}
	for _, n := range []int{0, 14, 16} {
		if _, err := Combine(frame, make([]uint8, n)); err == nil {
			t.Errorf("Combine of %d values for 5x3 succeeded", n)
		}
	}
}

// fuzzMaxPixels bounds the planes that FuzzDecode decodes, so that a
// large size does not slow the search down.
const fuzzMaxPixels = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		a := Plane(c.Image)
		b := c.Image.Bounds()
		if a == nil || b.Dx()*b.Dy() > 128*96 {
			continue
		}
		d, err := Encode(a, b.Dx(), b.Dy())
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint16(b.Dx()), uint16(b.Dy()), append([]byte{d.Filtering<<2 | d.Compression}, d.Bitstream...))
	}
	plane := make([]uint8, 11*7)
	for i := range plane {
		plane[i] = uint8(i * 37 % 5 * 60)
	}
	for fm := range uint8(4) {
		for c := range uint8(2) {
			f.Add(uint16(11), uint16(7), chunk(f, plane, 11, fm, c, uint8(fm&1), 0))
		}
	}
	f.Fuzz(func(t *testing.T, width, height uint16, data []byte) {
		w, h := int(width%maxDimension)+1, int(height%maxDimension)+1
		if w*h > fuzzMaxPixels {
			return
		}
		got, err := Decode(data, w, h)
		if err != nil {
			checkError(t, "Decode", err)
			return
		}
		if len(got) != w*h {
			t.Fatalf("Decode returned %d values for %dx%d", len(got), w, h)
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	for _, c := range imagetest.Corpus() {
		a := Plane(c.Image)
		if a == nil {
			continue
		}
		bounds := c.Image.Bounds()
		for _, fm := range []uint8{FilterNone, FilterGradient} {
			data := chunk(b, a, bounds.Dx(), fm, CompressionLossless, 0, 0)
			b.Run(fmt.Sprintf("%s/%s", c.Name, filterNames[fm]), func(b *testing.B) {
				b.SetBytes(int64(len(a)))
				b.ReportAllocs()
				for b.Loop() {
					if _, err := Decode(data, bounds.Dx(), bounds.Dy()); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
