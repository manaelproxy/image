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

package ycbcr

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"
)

// decodeMatrices are the matrix coefficients that ToImage converts with.
var decodeMatrices = []uint16{BT709, Unspecified, BT470BG, BT601, BT2020NCL}

// newPlanes returns planes of w × h samples of bitDepth bits, 4:2:0 or
// monochrome, with strides wider than the rows so that a conversion that
// ignores them reads the wrong samples.
func newPlanes(w, h, bitDepth int, mono bool) *Planes {
	return newLayoutPlanes(w, h, bitDepth, mono, layout420)
}

// layout is a chroma subsampling of planes that are not monochrome.
type layout struct {
	name         string
	ssX, ssY     bool
	subsampleRat image.YCbCrSubsampleRatio
}

var (
	layout420 = layout{"4:2:0", true, true, image.YCbCrSubsampleRatio420}
	layout422 = layout{"4:2:2", true, false, image.YCbCrSubsampleRatio422}
	layout444 = layout{"4:4:4", false, false, image.YCbCrSubsampleRatio444}
	// layouts are the subsamplings that the AV1 decoding process
	// outputs.
	layouts = []layout{layout420, layout422, layout444}
)

// newLayoutPlanes returns planes as newPlanes does, with the chroma
// subsampling l unless they are monochrome.
func newLayoutPlanes(w, h, bitDepth int, mono bool, l layout) *Planes {
	if mono {
		l = layout420
	}
	p := &Planes{Width: w, Height: h, BitDepth: bitDepth, Monochrome: mono, SubsamplingX: l.ssX, SubsamplingY: l.ssY}
	p.YStride = w + 3
	p.Y = make([]uint16, (h-1)*p.YStride+w)
	if !mono {
		cw, ch := p.chromaSize()
		p.CStride = cw + 1
		p.Cb = make([]uint16, (ch-1)*p.CStride+cw)
		p.Cr = make([]uint16, (ch-1)*p.CStride+cw)
	}
	return p
}

// randomPlanes fills p with samples drawn from rng, over the whole range
// of the bit depth, so that some colours are outside the RGB cube.
func randomPlanes(p *Planes, rng *rand.Rand) *Planes {
	n := 1 << p.BitDepth
	for i := range p.Y {
		p.Y[i] = uint16(rng.IntN(n))
	}
	for i := range p.Cb {
		p.Cb[i], p.Cr[i] = uint16(rng.IntN(n)), uint16(rng.IntN(n))
	}
	return p
}

// chromaIndex returns the index in the chroma planes of p of the
// sample that covers the luma sample (x, y).
func chromaIndex(p *Planes, x, y int) int {
	if p.SubsamplingX {
		x /= 2
	}
	if p.SubsamplingY {
		y /= 2
	}
	return y*p.CStride + x
}

// inverseReference evaluates the inverse of equations 30 to 32, or 36 to
// 38, and of equations 45 to 47 of H.273, Section 8.3, in floating point
// for one luma sample and the chroma samples that cover it, and returns
// E′R, E′G and E′B clipped to the range from 0 to 1 and scaled by q. For
// the identity matrix it evaluates the inverse of equations 27 to 29, or
// 33 to 35, with Cr, Y and Cb as R, G and B (equations 48 to 50).
func inverseReference(d Description, bitDepth int, y, cb, cr uint16, q float64) [3]float64 {
	mc := d.MatrixCoefficients
	if mc == Identity {
		var out [3]float64
		for i, v := range [3]uint16{cr, y, cb} {
			e := (float64(v) - 16*math.Ldexp(1, bitDepth-8)) / (219 * math.Ldexp(1, bitDepth-8))
			if d.FullRange {
				e = float64(v) / (math.Ldexp(1, bitDepth) - 1)
			}
			out[i] = math.Min(math.Max(e, 0), 1) * q
		}
		return out
	}
	if mc == Unspecified {
		mc = BT601
	}
	kr, kb, _ := coefficients(uint8(mc))
	KR, KB := float64(kr)/kDen, float64(kb)/kDen
	s := math.Ldexp(1, bitDepth-8)
	var ey, pb, pr float64
	if d.FullRange {
		m := math.Ldexp(1, bitDepth) - 1
		ey = float64(y) / m
		pb = (float64(cb) - math.Ldexp(1, bitDepth-1)) / m
		pr = (float64(cr) - math.Ldexp(1, bitDepth-1)) / m
	} else {
		ey = (float64(y) - 16*s) / (219 * s)
		pb = (float64(cb) - 128*s) / (224 * s)
		pr = (float64(cr) - 128*s) / (224 * s)
	}
	r := ey + 2*(1-KR)*pr
	b := ey + 2*(1-KB)*pb
	g := (ey - KR*r - KB*b) / (1 - KR - KB)
	var out [3]float64
	for i, v := range [3]float64{r, g, b} {
		out[i] = math.Min(math.Max(v, 0), 1) * q
	}
	return out
}

// near reports whether got is Round(want), allowing either neighbour
// when want is so near a half that floating point cannot decide it.
func near(got int, want float64) bool {
	if float64(got) == math.Floor(want+0.5) {
		return true
	}
	return math.Abs(want-math.Floor(want)-0.5) < 1e-6 && math.Abs(float64(got)-want) <= 0.5+1e-6
}

// rgbaAt returns the stored values of an *image.NRGBA, *image.NRGBA64,
// *image.RGBA or *image.RGBA64 at (x, y), without converting them.
func rgbaAt(m image.Image, x, y int) [4]int {
	switch m := m.(type) {
	case *image.NRGBA:
		c := m.NRGBAAt(x, y)
		return [4]int{int(c.R), int(c.G), int(c.B), int(c.A)}
	case *image.NRGBA64:
		c := m.NRGBA64At(x, y)
		return [4]int{int(c.R), int(c.G), int(c.B), int(c.A)}
	case *image.RGBA:
		c := m.RGBAAt(x, y)
		return [4]int{int(c.R), int(c.G), int(c.B), int(c.A)}
	case *image.RGBA64:
		c := m.RGBA64At(x, y)
		return [4]int{int(c.R), int(c.G), int(c.B), int(c.A)}
	}
	panic(fmt.Sprintf("rgbaAt: %T", m))
}

// TestToImageReference checks every pixel that ToImage converts against
// a floating-point evaluation of H.273, for random samples over the
// whole range of each bit depth, every subsampling, matrix and range,
// the identity matrix for 4:4:4, and odd and even sizes, so that the
// last chroma sample of a row or column covers one luma sample or two.
func TestToImageReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, depth := range []int{8, 10, 12} {
		for _, l := range layouts {
			matrices := decodeMatrices
			if l == layout444 {
				matrices = append([]uint16{Identity}, matrices...)
			}
			for _, mc := range matrices {
				for _, full := range []bool{true, false} {
					for _, size := range [][2]int{{1, 1}, {33, 17}, {64, 48}} {
						d := Description{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: mc, FullRange: full}
						t.Run(fmt.Sprintf("%d-bit/%s/mc%d-full%t/%dx%d", depth, l.name, mc, full, size[0], size[1]), func(t *testing.T) {
							testToImageReference(t, randomPlanes(newLayoutPlanes(size[0], size[1], depth, false, l), rng), d)
						})
					}
				}
			}
		}
	}
}

// testToImageReference checks every pixel that ToImage converts p to,
// with d, against inverseReference.
func testToImageReference(t *testing.T, p *Planes, d Description) {
	depth := p.BitDepth
	t.Helper()
	// Premultiplied with an opaque alpha image, so that every
	// combination returns RGB.
	a := newPlanes(p.Width, p.Height, depth, true)
	for i := range a.Y {
		a.Y[i] = uint16(1<<depth - 1)
	}
	m, err := ToImage(p, d, a, true)
	if err != nil {
		t.Fatal(err)
	}
	q := 255.0
	if depth > 8 {
		q = 65535
	}
	for y := range p.Height {
		for x := range p.Width {
			c := chromaIndex(p, x, y)
			want := inverseReference(d, depth, p.Y[y*p.YStride+x], p.Cb[c], p.Cr[c], q)
			got := rgbaAt(m, x, y)
			for i := range 3 {
				if !near(got[i], want[i]) {
					t.Fatalf("(%d, %d) channel %d = %d, want %.4f", x, y, i, got[i], want[i])
				}
			}
			if got[3] != int(q) {
				t.Fatalf("(%d, %d) alpha = %d, want %d", x, y, got[3], int(q))
			}
		}
	}
}

// TestToImageValues checks conversions worked out by hand.
func TestToImageValues(t *testing.T) {
	for _, tc := range []struct {
		name      string
		depth     int
		d         Description
		y, cb, cr uint16
		want      [3]int
	}{
		// Limited-range black and white, and the nominal peaks.
		{"limited 8-bit black", 8, Description{MatrixCoefficients: BT709}, 16, 128, 128, [3]int{0, 0, 0}},
		{"limited 8-bit white", 8, Description{MatrixCoefficients: BT709}, 235, 128, 128, [3]int{255, 255, 255}},
		{"limited 8-bit footroom", 8, Description{MatrixCoefficients: BT709}, 4, 128, 128, [3]int{0, 0, 0}},
		{"limited 8-bit headroom", 8, Description{MatrixCoefficients: BT709}, 250, 128, 128, [3]int{255, 255, 255}},
		{"limited 10-bit white", 10, Description{MatrixCoefficients: BT2020NCL}, 940, 512, 512, [3]int{65535, 65535, 65535}},
		{"full 10-bit grey", 10, Description{MatrixCoefficients: BT709, FullRange: true}, 512, 512, 512, [3]int{32800, 32800, 32800}},
		// BT.709 full-range red: E′Y = 0.2126, E′PB = −0.2126 / 1.8556 =
		// −0.11457 and E′PR = 0.5 code as Y = 54, Cb = 99 and Cr = 255,
		// after Clip1C. They decode to E′Y = 54 / 255 = 0.21176, E′PB =
		// −29 / 255 and E′PR = 127 / 255, so R = 0.21176 + 1.5748 ×
		// 0.49804 = 0.99607, B = 0.21176 − 1.8556 × 0.11373 = 0.00074 and
		// G = (0.21176 − 0.2126 R − 0.0722 B) / 0.7152 = −0.00007, which
		// is clipped to 0.
		{"full 8-bit BT.709 red", 8, Description{MatrixCoefficients: BT709, FullRange: true}, 54, 99, 255, [3]int{254, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlanes(2, 2, tc.depth, false)
			for i := range p.Y {
				p.Y[i] = tc.y
			}
			p.Cb[0], p.Cr[0] = tc.cb, tc.cr
			m, err := ToImage(p, tc.d, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			got := rgbaAt(m, 1, 1)
			if [3]int(got[:3]) != tc.want {
				t.Errorf("got %v, want %v", got[:3], tc.want)
			}
		})
	}
}

// TestToImageTypes checks the type that ToImage returns for each bit
// depth, layout, matrix, range and alpha, and that ColorModel returns
// its colour model from planes without samples.
func TestToImageTypes(t *testing.T) {
	jfif := Description{MatrixCoefficients: BT601, FullRange: true}
	unspec := Description{MatrixCoefficients: Unspecified, FullRange: true}
	bt470 := Description{MatrixCoefficients: BT470BG, FullRange: true}
	limited := Description{MatrixCoefficients: BT601}
	bt709 := Description{MatrixCoefficients: BT709, FullRange: true}
	identity := Description{MatrixCoefficients: Identity, FullRange: true}
	const none, straight, prem = 0, 1, 2
	for _, tc := range []struct {
		depth int
		mono  bool
		d     Description
		alpha int
		want  string
		l     layout
	}{
		{8, false, jfif, none, "*image.YCbCr", layout420},
		{8, false, unspec, none, "*image.YCbCr", layout420},
		{8, false, bt470, none, "*image.YCbCr", layout420},
		{8, false, jfif, straight, "*image.NYCbCrA", layout420},
		{8, false, jfif, prem, "*image.RGBA", layout420},
		{8, false, limited, none, "*image.NRGBA", layout420},
		{8, false, bt709, none, "*image.NRGBA", layout420},
		{8, false, bt709, straight, "*image.NRGBA", layout420},
		{8, false, bt709, prem, "*image.RGBA", layout420},
		{8, true, jfif, none, "*image.Gray", layout420},
		{8, true, limited, none, "*image.Gray", layout420},
		{8, true, bt709, straight, "*image.NRGBA", layout420},
		{8, true, bt709, prem, "*image.RGBA", layout420},
		{10, false, jfif, none, "*image.NRGBA64", layout420},
		{10, false, jfif, straight, "*image.NRGBA64", layout420},
		{10, false, bt709, prem, "*image.RGBA64", layout420},
		{10, true, limited, none, "*image.Gray16", layout420},
		{10, true, jfif, straight, "*image.NRGBA64", layout420},
		{10, true, jfif, prem, "*image.RGBA64", layout420},
		{12, false, jfif, none, "*image.NRGBA64", layout420},
		{12, false, bt709, prem, "*image.RGBA64", layout420},
		{12, true, limited, none, "*image.Gray16", layout420},
		{12, true, jfif, straight, "*image.NRGBA64", layout420},
		{8, false, jfif, none, "*image.YCbCr", layout422},
		{8, false, jfif, straight, "*image.NYCbCrA", layout422},
		{8, false, limited, none, "*image.NRGBA", layout422},
		{8, false, jfif, none, "*image.YCbCr", layout444},
		{8, false, jfif, straight, "*image.NYCbCrA", layout444},
		{8, false, jfif, prem, "*image.RGBA", layout444},
		{8, false, identity, none, "*image.NRGBA", layout444},
		{8, false, identity, prem, "*image.RGBA", layout444},
		{10, false, identity, none, "*image.NRGBA64", layout444},
		{12, false, jfif, none, "*image.NRGBA64", layout422},
		{12, false, identity, straight, "*image.NRGBA64", layout444},
	} {
		name := fmt.Sprintf("%d-bit/%s/mono%t/mc%d-full%t/alpha%d", tc.depth, tc.l.name, tc.mono, tc.d.MatrixCoefficients, tc.d.FullRange, tc.alpha)
		t.Run(name, func(t *testing.T) {
			var a *Planes
			if tc.alpha != none {
				a = newPlanes(3, 3, tc.depth, true)
			}
			m, err := ToImage(newLayoutPlanes(3, 3, tc.depth, tc.mono, tc.l), tc.d, a, tc.alpha == prem)
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%T", m); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
			var ycc *image.YCbCr
			switch m := m.(type) {
			case *image.YCbCr:
				ycc = m
			case *image.NYCbCrA:
				ycc = &m.YCbCr
			}
			if ycc != nil && ycc.SubsampleRatio != tc.l.subsampleRat {
				t.Errorf("subsample ratio %v, want %v", ycc.SubsampleRatio, tc.l.subsampleRat)
			}
			if m.Bounds() != image.Rect(0, 0, 3, 3) {
				t.Errorf("bounds %v, want (0,0)-(3,3)", m.Bounds())
			}
			p := newLayoutPlanes(3, 3, tc.depth, tc.mono, tc.l)
			p.Y, p.Cb, p.Cr = nil, nil, nil
			if a != nil {
				a.Y = nil
			}
			cm, err := ColorModel(p, tc.d, a, tc.alpha == prem)
			if err != nil {
				t.Fatalf("ColorModel: %v", err)
			}
			if cm != m.ColorModel() {
				t.Errorf("ColorModel %v, want that of %T", cm, m)
			}
		})
	}
}

// TestToImageJFIF checks that the planes that ToImage returns as an
// *image.YCbCr or *image.NYCbCrA hold the samples, alpha included, and
// that image/color reads them as the conversion would: its YCbCr to
// RGB conversion is in fixed point, so within 1.
func TestToImageJFIF(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, l := range layouts {
		t.Run(l.name, func(t *testing.T) {
			testToImageJFIF(t, randomPlanes(newLayoutPlanes(37, 21, 8, false, l), rng), randomPlanes(newPlanes(37, 21, 8, true), rng))
		})
	}
}

// testToImageJFIF checks the *image.NYCbCrA that ToImage returns for p
// with the alpha planes a, as TestToImageJFIF describes.
func testToImageJFIF(t *testing.T, p, a *Planes) {
	for _, mc := range []uint16{Unspecified, BT470BG, BT601} {
		d := Description{MatrixCoefficients: mc, FullRange: true}
		m, err := ToImage(p, d, a, false)
		if err != nil {
			t.Fatal(err)
		}
		n, ok := m.(*image.NYCbCrA)
		if !ok {
			t.Fatalf("%T, want *image.NYCbCrA", m)
		}
		ref := newInverse(8, 2990, 1140, true).rgb(p, a, false)
		for y := range p.Height {
			for x := range p.Width {
				c := n.NYCbCrAAt(x, y)
				ci := chromaIndex(p, x, y)
				if uint16(c.Y) != p.Y[y*p.YStride+x] || uint16(c.Cb) != p.Cb[ci] || uint16(c.Cr) != p.Cr[ci] || uint16(c.A) != a.Y[y*a.YStride+x] {
					t.Fatalf("(%d, %d) = %v, not the samples", x, y, c)
				}
				r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
				want := rgbaAt(ref, x, y)
				for i, v := range [3]uint8{r, g, b} {
					if absDiff(int(v), want[i]) > 1 {
						t.Fatalf("(%d, %d) image/color %v, conversion %v", x, y, [3]uint8{r, g, b}, want[:3])
					}
				}
			}
		}
	}
}

func absDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// TestToImageGray checks monochrome planes: full-range 8-bit samples as
// they are, and the others scaled from the range they are coded in.
func TestToImageGray(t *testing.T) {
	for _, tc := range []struct {
		depth int
		full  bool
		in    []uint16
		want  []int
	}{
		{8, true, []uint16{0, 1, 128, 254, 255}, []int{0, 1, 128, 254, 255}},
		{8, false, []uint16{0, 16, 17, 126, 235, 255}, []int{0, 0, 1, 128, 255, 255}},
		{10, true, []uint16{0, 1, 512, 1023}, []int{0, 64, 32800, 65535}},
		{10, false, []uint16{0, 64, 65, 940, 1023}, []int{0, 0, 75, 65535, 65535}},
		{12, true, []uint16{0, 1, 2048, 4095}, []int{0, 16, 32776, 65535}},
		{12, false, []uint16{0, 256, 257, 3760, 4095}, []int{0, 0, 19, 65535, 65535}},
	} {
		t.Run(fmt.Sprintf("%d-bit/full%t", tc.depth, tc.full), func(t *testing.T) {
			p := newPlanes(len(tc.in), 1, tc.depth, true)
			copy(p.Y, tc.in)
			m, err := ToImage(p, Description{MatrixCoefficients: BT709, FullRange: tc.full}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			for x, want := range tc.want {
				var got int
				switch m := m.(type) {
				case *image.Gray:
					got = int(m.GrayAt(x, 0).Y)
				case *image.Gray16:
					got = int(m.Gray16At(x, 0).Y)
				}
				if got != want {
					t.Errorf("sample %d: %d, want %d", tc.in[x], got, want)
				}
			}
		})
	}
}

// TestToImageAlpha checks alpha, scaled to 16 bits for 10-bit samples,
// and that premultiplied colour is lowered to alpha where lossy coding
// left it above.
func TestToImageAlpha(t *testing.T) {
	d := Description{MatrixCoefficients: BT709, FullRange: true}
	for _, depth := range []int{8, 10, 12} {
		maxv := uint16(1<<depth - 1)
		p := newPlanes(4, 2, depth, false)
		a := newPlanes(4, 2, depth, true)
		// White everywhere, so that premultiplied colour exceeds alpha
		// wherever alpha is below the maximum.
		for i := range p.Y {
			p.Y[i] = maxv
		}
		for i := range p.Cb {
			p.Cb[i], p.Cr[i] = 1<<(depth-1), 1<<(depth-1)
		}
		as := []uint16{0, 1, maxv / 2, maxv}
		for x, v := range as {
			a.Y[x], a.Y[a.YStride+x] = v, v
		}
		q := 255
		if depth > 8 {
			q = 65535
		}
		for _, prem := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-bit/premultiplied%t", depth, prem), func(t *testing.T) {
				m, err := ToImage(p, d, a, prem)
				if err != nil {
					t.Fatal(err)
				}
				for y := range 2 {
					for x, v := range as {
						wantA := int(math.Floor(float64(v)*float64(q)/float64(maxv) + 0.5))
						want := [4]int{q, q, q, wantA}
						if prem {
							want = [4]int{wantA, wantA, wantA, wantA}
						}
						if got := rgbaAt(m, x, y); got != want {
							t.Errorf("(%d, %d) = %v, want %v", x, y, got, want)
						}
					}
				}
			})
		}
	}
}

// TestToImageRoundTrip converts images whose 2 × 2 blocks are each one
// colour with FromImage and back with ToImage, which must return each
// colour as near as the 8-bit samples of the format allow: within 1 in
// the full range and 2 in the limited range, whose luma has 220 levels.
func TestToImageRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	src := image.NewNRGBA(image.Rect(0, 0, 31, 17))
	for y := 0; y < 17; y += 2 {
		for x := 0; x < 31; x += 2 {
			c := color.NRGBA{uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256)), 0xff}
			for dy := range min(2, 17-y) {
				for dx := range min(2, 31-x) {
					src.SetNRGBA(x+dx, y+dy, c)
				}
			}
		}
	}
	for _, f := range formats {
		t.Run(fmt.Sprintf("mc%d-full%t", f.MatrixCoefficients, f.FullRange), func(t *testing.T) {
			yuv, _, err := FromImage(src, f)
			if err != nil {
				t.Fatal(err)
			}
			m := yuv.(*image.YCbCr)
			p := newPlanes(31, 17, 8, false)
			for y := range 17 {
				for x := range 31 {
					p.Y[y*p.YStride+x] = uint16(m.Y[m.YOffset(x, y)])
					p.Cb[y/2*p.CStride+x/2] = uint16(m.Cb[m.COffset(x, y)])
					p.Cr[y/2*p.CStride+x/2] = uint16(m.Cr[m.COffset(x, y)])
				}
			}
			got, err := ToImage(p, Description{MatrixCoefficients: uint16(f.MatrixCoefficients), FullRange: f.FullRange}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			tol := 1
			if !f.FullRange {
				tol = 2
			}
			for y := range 17 {
				for x := range 31 {
					r, g, b, _ := got.At(x, y).RGBA()
					s := src.NRGBAAt(x, y)
					for i, v := range [3]int{int(r >> 8), int(g >> 8), int(b >> 8)} {
						w := [3]int{int(s.R), int(s.G), int(s.B)}[i]
						if absDiff(v, w) > tol {
							t.Fatalf("(%d, %d) = %d, want %d within %d", x, y, v, w, tol)
						}
					}
				}
			}
		})
	}
}

// TestToImageErrors checks what ToImage rejects, and that ColorModel
// returns the same error for all but the planes whose samples are
// missing, which it does not read.
func TestToImageErrors(t *testing.T) {
	good := func() *Planes { return newPlanes(4, 4, 8, false) }
	d := Description{MatrixCoefficients: BT709, FullRange: true}
	for _, tc := range []struct {
		name        string
		p           *Planes
		d           Description
		alpha       *Planes
		unsupported bool
	}{
		{"PQ", good(), Description{TransferCharacteristics: PQ, MatrixCoefficients: BT2020NCL}, nil, true},
		{"HLG", good(), Description{TransferCharacteristics: HLG, MatrixCoefficients: BT2020NCL}, nil, true},
		{"identity", good(), Description{MatrixCoefficients: 0}, nil, true},
		{"reserved matrix", good(), Description{MatrixCoefficients: 3}, nil, true},
		{"FCC", good(), Description{MatrixCoefficients: 4}, nil, true},
		{"SMPTE 240M", good(), Description{MatrixCoefficients: 7}, nil, true},
		{"YCgCo", good(), Description{MatrixCoefficients: 8}, nil, true},
		{"BT.2020 constant luminance", good(), Description{MatrixCoefficients: 10}, nil, true},
		{"chromaticity-derived", good(), Description{MatrixCoefficients: 13}, nil, true},
		{"ICtCp", good(), Description{MatrixCoefficients: 14}, nil, true},
		{"matrix above 8 bits", good(), Description{MatrixCoefficients: 0x101}, nil, true},
		{"monochrome YCgCo", newPlanes(4, 4, 8, true), Description{MatrixCoefficients: 8}, nil, true},
		{"identity for 4:2:2", newLayoutPlanes(4, 4, 8, false, layout422), Description{MatrixCoefficients: Identity}, nil, true},
		{"monochrome identity", newPlanes(4, 4, 8, true), Description{MatrixCoefficients: Identity}, nil, true},
		{"too wide", &Planes{Width: MaxSize + 1, Height: 1, BitDepth: 8, SubsamplingX: true, SubsamplingY: true}, d, nil, true},
		{"alpha of another size", good(), d, newPlanes(4, 3, 8, true), true},
		{"alpha of another bit depth", good(), d, newPlanes(4, 4, 10, true), true},
		{"12-bit alpha of 10-bit samples", newPlanes(4, 4, 10, false), d, newPlanes(4, 4, 12, true), true},
		{"empty", &Planes{BitDepth: 8, SubsamplingX: true, SubsamplingY: true}, d, nil, true},
		{"bit depth 9", newPlanes(4, 4, 9, false), d, nil, false},
		{"short luma", func() *Planes { p := good(); p.Y = p.Y[:len(p.Y)-1]; return p }(), d, nil, false},
		{"short chroma", func() *Planes { p := good(); p.Cr = p.Cr[:1]; return p }(), d, nil, false},
		{"narrow stride", func() *Planes { p := good(); p.YStride = 3; return p }(), d, nil, false},
		{"short alpha", good(), d, func() *Planes { p := newPlanes(4, 4, 8, true); p.Y = p.Y[:3]; return p }(), false},
		{"monochrome not subsampled", func() *Planes { p := newPlanes(4, 4, 8, true); p.SubsamplingX = false; return p }(), d, nil, false},
		{"4:4:0", func() *Planes { p := newLayoutPlanes(4, 4, 8, false, layout444); p.SubsamplingY = true; return p }(), d, nil, false},
		{"short 4:4:4 chroma", func() *Planes { p := newLayoutPlanes(4, 4, 8, false, layout444); p.Cb = p.Cb[:len(p.Cb)-1]; return p }(), d, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ToImage(tc.p, tc.d, tc.alpha, false)
			if err == nil {
				t.Fatalf("got %T, want an error", m)
			}
			var ue UnsupportedError
			if got := errors.As(err, &ue); got != tc.unsupported {
				t.Errorf("error %v: UnsupportedError %t, want %t", err, got, tc.unsupported)
			}
			cm, cmErr := ColorModel(tc.p, tc.d, tc.alpha, false)
			switch {
			case errors.Is(err, errBadPlanes) && tc.p.checkFormat("image") == nil:
				// Only the samples are missing, which ColorModel does
				// not read.
			case cmErr != err:
				t.Errorf("ColorModel: %v, %v; want the error %v", cm, cmErr, err)
			}
			// ToHDRImage converts PQ and HLG, and returns the error of
			// ToImage for the rest.
			hm, hErr := ToHDRImage(tc.p, tc.d, tc.alpha, false)
			switch tc.d.TransferCharacteristics {
			case PQ, HLG:
				if hErr != nil {
					t.Errorf("ToHDRImage: %v", hErr)
				}
			default:
				if hErr != err {
					t.Errorf("ToHDRImage: %T, %v; want the error %v", hm, hErr, err)
				}
			}
		})
	}
}

// TestToHDRImage checks that ToHDRImage converts the samples of PQ and
// HLG, of every kind of image, as ToImage converts the same samples
// described as sRGB, and that HDRColorModel returns the model of the
// image.
func TestToHDRImage(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for _, tc := range []struct {
		name          string
		bitDepth      int
		mono          bool
		alpha         bool
		premultiplied bool
		d             Description
	}{
		{"8-bit BT.601 full range", 8, false, false, false, Description{MatrixCoefficients: BT601, FullRange: true}},
		{"8-bit BT.601 full range with alpha", 8, false, true, false, Description{MatrixCoefficients: BT601, FullRange: true}},
		{"8-bit monochrome", 8, true, false, false, Description{MatrixCoefficients: BT2020NCL}},
		{"10-bit BT.2020 limited range", 10, false, false, false, Description{MatrixCoefficients: BT2020NCL}},
		{"10-bit BT.2020 full range premultiplied", 10, false, true, true, Description{MatrixCoefficients: BT2020NCL, FullRange: true}},
		{"10-bit monochrome", 10, true, false, false, Description{MatrixCoefficients: BT2020NCL, FullRange: true}},
		{"12-bit BT.2020 limited range", 12, false, false, false, Description{MatrixCoefficients: BT2020NCL}},
	} {
		for _, tf := range []uint16{PQ, HLG} {
			t.Run(fmt.Sprintf("%s TC %d", tc.name, tf), func(t *testing.T) {
				p := randomPlanes(newPlanes(9, 7, tc.bitDepth, tc.mono), rng)
				var a *Planes
				if tc.alpha {
					a = randomPlanes(newPlanes(9, 7, tc.bitDepth, true), rng)
				}
				d := tc.d
				d.ColourPrimaries, d.TransferCharacteristics = 9, tf
				got, err := ToHDRImage(p, d, a, tc.premultiplied)
				if err != nil {
					t.Fatal(err)
				}
				sdr := d
				sdr.ColourPrimaries, sdr.TransferCharacteristics = 1, 13
				want, err := ToImage(p, sdr, a, tc.premultiplied)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("ToHDRImage returned a %T that differs from the %T of ToImage", got, want)
				}
				m, err := HDRColorModel(p, d, a, tc.premultiplied)
				if err != nil || m != got.ColorModel() {
					t.Errorf("HDRColorModel: %v, %v; want %v", m, err, got.ColorModel())
				}
			})
		}
	}
}

// TestDescribe checks which colour description applies.
func TestDescribe(t *testing.T) {
	seq := Description{ColourPrimaries: 9, TransferCharacteristics: 14, MatrixCoefficients: BT2020NCL}
	colr := Description{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: BT709, FullRange: true}
	if got := Describe(seq, &colr); got != colr {
		t.Errorf("with 'colr': %+v, want %+v", got, colr)
	}
	if got := Describe(seq, nil); got != seq {
		t.Errorf("without 'colr': %+v, want %+v", got, seq)
	}
}
