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
	"math/bits"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestDecodeFixtures decodes the lossless fixtures to the samples of the
// corpus images that cjxl encoded.
func TestDecodeFixtures(t *testing.T) {
	for _, fx := range modularFixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(p.codestream, p.headers, p.z.Level())
			if err != nil {
				t.Fatal(err)
			}
			want := corpusChannels(t, fx.corpus, len(p.headers.Metadata.ExtraChannels) != 0)
			if img.Width != int(p.headers.Size.Width) || img.Height != int(p.headers.Size.Height) || len(img.Channels) != len(want) {
				t.Fatalf("image of %d×%d with %d channels, want %v with %d", img.Width, img.Height, len(img.Channels), p.headers.Size, len(want))
			}
			for c, s := range img.Channels {
				if s.Float != nil || !slices.Equal(widen(s.Int), want[c]) {
					t.Errorf("channel %d differs from the image", c)
				}
			}
		})
	}
}

func widen(s []uint16) []int32 {
	w := make([]int32, len(s))
	for i, v := range s {
		w[i] = int32(v)
	}
	return w
}

func TestDecodeFixturesUnsupported(t *testing.T) {
	for name, want := range map[string]string{
		"lossy.jxl":       "VarDCT frame",
		"groups.jxl":      "XYB in a Modular frame",
		"progressive.jxl": "image of several frames",
		"upsampled.jxl":   "VarDCT frame",
	} {
		t.Run(name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Decode(p.codestream, p.headers, p.z.Level()); err != UnsupportedError(want) {
				t.Fatalf("returned %v, want an UnsupportedError for %s", err, want)
			}
		})
	}
}

// TestDecodeFixturesMalformed decodes truncated and corrupted copies of
// the lossless fixtures, which must return a documented error, or decode
// to an image of the size of their headers, and not panic.
func TestDecodeFixturesMalformed(t *testing.T) {
	for _, fx := range modularFixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
			if err != nil {
				t.Fatal(err)
			}
			check := func(t *testing.T, cs []byte, truncated bool) {
				t.Helper()
				h, err := ParseHeaders(cs, p.z.Level())
				if err == nil {
					var img *Image
					img, err = Decode(cs, h, p.z.Level())
					if err == nil {
						checkImage(t, img, h)
						return
					}
				}
				if k := errorKind(err); truncated && k != "eof" || k != "eof" && k != "format" && k != "unsupported" {
					t.Errorf("%d bytes: returned %v", len(cs), err)
				}
			}
			for _, cs := range imagetest.Truncations(p.codestream) {
				check(t, cs, true)
			}
			for _, cs := range imagetest.Mutations(p.codestream, 1, 300) {
				check(t, cs, false)
			}
		})
	}
}

// checkImage checks that img has the size of the image of headers h and
// a channel of samples of that size for each channel of the image, held
// as its bit depth says.
func checkImage(t testing.TB, img *Image, h *Headers) {
	t.Helper()
	m := &h.Metadata
	if img.Width != int(h.Size.Width) || img.Height != int(h.Size.Height) {
		t.Fatalf("image of %d×%d, want %v", img.Width, img.Height, h.Size)
	}
	numColor := len(img.Channels) - len(m.ExtraChannels)
	if numColor != 1 && numColor != 3 {
		t.Fatalf("%d channels for %d extra channels", len(img.Channels), len(m.ExtraChannels))
	}
	for c, s := range img.Channels {
		bd := m.BitDepth
		if c >= numColor {
			bd = m.ExtraChannels[c-numColor].BitDepth
		}
		n := img.Width * img.Height
		if !bd.FloatingPoint && bd.BitsPerSample <= 16 {
			if len(s.Int) != n || s.Float != nil {
				t.Fatalf("channel %d of %d integer and %d floating-point samples, want %d integers", c, len(s.Int), len(s.Float), n)
			}
			if i := slices.IndexFunc(s.Int, func(v uint16) bool { return v>>bd.BitsPerSample != 0 }); i >= 0 {
				t.Fatalf("channel %d has sample %d of %d bits", c, s.Int[i], bd.BitsPerSample)
			}
		} else if len(s.Float) != n || s.Int != nil {
			t.Fatalf("channel %d of %d integer and %d floating-point samples, want %d floating-point", c, len(s.Int), len(s.Float), n)
		}
	}
}

func TestCustomFloat(t *testing.T) {
	for _, tt := range []struct {
		v, bits, exp uint32
		want         float32
	}{
		// binary16
		{0x3c00, 16, 5, 1},
		{0xc000, 16, 5, -2},
		{0x7bff, 16, 5, 65504},
		{0x0001, 16, 5, 0x1p-24},
		{0x0200, 16, 5, 0x1p-15},
		{0x8000, 16, 5, float32(math.Copysign(0, -1))},
		{0x7c00, 16, 5, float32(math.Inf(1))},
		{0xfc00, 16, 5, float32(math.Inf(-1))},
		// bfloat16, whose subnormals are those of binary32.
		{0x3f80, 16, 8, 1},
		{0x0001, 16, 8, 0x1p-133},
		// 24 bits with 7 of exponent, the format of AMD's fp24.
		{0x3f0000, 24, 7, 1},
		{0x000001, 24, 7, 0x1p-78},
		// binary32 as it is.
		{math.Float32bits(-0.375), 32, 8, -0.375},
		// Bits above the sign bit make the number negative.
		{0x13c00, 16, 5, -1},
	} {
		got := customFloat(tt.v, tt.bits, tt.exp)
		if math.Float32bits(got) != math.Float32bits(tt.want) {
			t.Errorf("customFloat(%#x, %d, %d) = %v (%#x), want %v", tt.v, tt.bits, tt.exp, got, math.Float32bits(got), tt.want)
		}
	}
	// A NaN keeps its mantissa.
	if got := math.Float32bits(customFloat(0x7e01, 16, 5)); got != 0x7fc02000 {
		t.Errorf("NaN 0x7e01 converted to %#x", got)
	}
}

func TestToInt(t *testing.T) {
	for _, tt := range []struct {
		v, hi float32
		want  uint16
	}{
		{0, 255, 0}, {1, 255, 255}, {-0.5, 255, 0}, {2, 255, 255},
		{float32(math.NaN()), 255, 0}, {float32(math.Inf(1)), 255, 255},
		// Halves round to even.
		{0.5 / 255, 255, 0}, {1.5 / 255, 255, 2}, {2.5 / 4095, 4095, 2},
		{float32(100) / 4095, 4095, 100},
	} {
		if got := toInt(tt.v, tt.hi); got != tt.want {
			t.Errorf("toInt(%v, %v) = %d, want %d", tt.v, tt.hi, got, tt.want)
		}
	}
}

// TestIntegerRoundTrip checks that every integer sample of up to 16 bits
// converted to floating point as libjxl converts it converts back to
// itself, so that a channel that is blended by replacing keeps its
// samples.
func TestIntegerRoundTrip(t *testing.T) {
	r := &renderer{h: gray()}
	for bits := uint32(1); bits <= 16; bits++ {
		bd := BitDepth{BitsPerSample: bits}
		src := make([]int32, 1<<bits)
		for i := range src {
			src[i] = int32(i)
		}
		f := make([]float32, len(src))
		r.toFloat(f, src, bd)
		if got := fromFloat(f, bd).Int; !slices.Equal(widen(got), src) {
			t.Errorf("%d bits do not round trip", bits)
		}
	}
}

func TestUpsamplingKernels(t *testing.T) {
	for shift := 1; shift <= 3; shift++ {
		n := 1 << shift
		k := upsamplingKernels(shift, &CustomTransformData{})
		// The kernels mirror each other across the middle of the block,
		// horizontally, vertically and along the diagonal.
		for oy := range n {
			for ox := range n {
				for py := range 5 {
					for px := range 5 {
						w := k[oy*n+ox][py*5+px]
						if k[oy*n+n-1-ox][py*5+4-px] != w || k[(n-1-oy)*n+ox][(4-py)*5+px] != w || k[ox*n+oy][px*5+py] != w {
							t.Fatalf("shift %d: kernels are not symmetric at %d, %d, %d, %d", shift, ox, oy, px, py)
						}
					}
				}
			}
		}
		// The weights of a default kernel sum to about 1.
		for i, kernel := range k {
			var sum float64
			for _, w := range kernel {
				sum += float64(w)
			}
			if math.Abs(sum-1) > 0.01 {
				t.Errorf("shift %d: kernel %d sums to %v", shift, i, sum)
			}
		}
	}
}

// TestUpsample upsamples with custom weights that make each sample of a
// block that of the input sample, nearest-neighbour upsampling, and with
// the default weights, against a sum in float64.
func TestUpsample(t *testing.T) {
	const w, h = 5, 3
	src := make([]float32, w*h)
	for i := range src {
		src[i] = float32(i*i%7) / 7
	}
	for shift := 1; shift <= 3; shift++ {
		n := 1 << shift
		size := 5 * n / 2
		nn := make([]float32, size*(size+1)/2)
		for ky := range n / 2 {
			for kx := range n / 2 {
				lo, hi := min(5*kx+2, 5*ky+2), max(5*kx+2, 5*ky+2)
				nn[lo*size-lo*(lo-1)/2+hi-lo] = 1
			}
		}
		var tr CustomTransformData
		switch shift {
		case 1:
			tr.Upsampling2 = nn
		case 2:
			tr.Upsampling4 = nn
		case 3:
			tr.Upsampling8 = nn
		}
		dw, dh := w*n-1, h*n-2
		got := upsample(src, w, h, shift, upsamplingKernels(shift, &tr), 1, 1, dw, dh)
		for y := 1; y < dh; y++ {
			for x := 1; x < dw; x++ {
				if v := got[(y-1)*(dw-1)+x-1]; v != src[y>>shift*w+x>>shift] {
					t.Fatalf("shift %d: sample %d, %d is %v, want %v", shift, x, y, v, src[y>>shift*w+x>>shift])
				}
			}
		}

		k := upsamplingKernels(shift, &CustomTransformData{})
		got = upsample(src, w, h, shift, k, 0, 0, w*n, h*n)
		for y := range h * n {
			for x := range w * n {
				var sum float64
				lo, hi := math.Inf(1), math.Inf(-1)
				for iy := range 5 {
					for ix := range 5 {
						v := float64(src[mirror(y>>shift+iy-2, h)*w+mirror(x>>shift+ix-2, w)])
						sum += v * float64(k[(y%n)*n+x%n][iy*5+ix])
						lo, hi = min(lo, v), max(hi, v)
					}
				}
				want := min(max(sum, lo), hi)
				if v := float64(got[y*w*n+x]); math.Abs(v-want) > 1e-6 {
					t.Fatalf("shift %d: sample %d, %d is %v, want %v", shift, x, y, v, want)
				}
			}
		}
	}
}

func TestMirror(t *testing.T) {
	for _, tt := range []struct{ x, size, want int }{
		{-1, 5, 0}, {-2, 5, 1}, {5, 5, 4}, {6, 5, 3}, {-2, 1, 0}, {3, 1, 0}, {-3, 2, 1}, {4, 2, 0},
	} {
		if got := mirror(tt.x, tt.size); got != tt.want {
			t.Errorf("mirror(%d, %d) = %d, want %d", tt.x, tt.size, got, tt.want)
		}
	}
}

// rgba returns headers of an sRGB image of the given size with a single
// extra channel, alpha, of the given bit depth, and that bit depth for
// the colour channels, of 8 bits if bits is 0.
func rgba(size Dimensions, alpha ...ExtraChannelInfo) *Headers {
	h := gray()
	h.Size = size
	h.Metadata.Color = srgb
	h.Metadata.ExtraChannels = alpha
	return h
}

// plainFrame returns the header of a Modular frame of headers h that
// replaces the canvas without filters.
func plainFrame(h *Headers) FrameHeader {
	f := defaultFrameHeader(&h.Metadata, h.Size)
	f.Encoding = Modular
	f.Filter.Gaborish = false
	f.Filter.EPFIterations = 0
	return f
}

// decodeFrame decodes the codestream of headers h and the frame f, whose
// channels have the samples chans, one after another, coded with
// predictor 0 so that each residual is a sample.
func decodeFrame(t *testing.T, h *Headers, f *FrameHeader, chans ...[]int32) (*Image, error) {
	t.Helper()
	var res []residual
	for _, c := range chans {
		res = append(res, residuals(0, c...)...)
	}
	// LZ77 distances count rows of the widest channel, that of the frame.
	var sec bitWriter
	sec.bool(true)  // default LF dequantisation factors
	sec.bool(false) // no global tree
	sec.modularStream(t, nil, []testNode{leaf(predictorZero)}, res, f.Width)
	sec.pad()
	in := encodeHeaders(h)
	parsed, err := ParseHeaders(in, 5)
	if err != nil {
		t.Fatal(err)
	}
	var w bitWriter
	w.frameHeader(f, &parsed.Metadata, parsed.Size)
	w.toc(uint32(len(sec.b)))
	img, err := Decode(slices.Concat(in, w.b, sec.b), parsed, 5)
	if err == nil {
		checkImage(t, img, parsed)
	}
	return img, err
}

func TestDecodeSamples(t *testing.T) {
	size := Dimensions{4, 1}
	for _, tt := range []struct {
		name   string
		depth  BitDepth
		in     []int32
		ints   []uint16
		floats []float32
	}{
		{"12 bits clamped", BitDepth{BitsPerSample: 12}, []int32{-5, 0, 4095, 5000}, []uint16{0, 0, 4095, 4095}, nil},
		{"1 bit", BitDepth{BitsPerSample: 1}, []int32{0, 1, 2, -1}, []uint16{0, 1, 1, 0}, nil},
		{"16 bits", BitDepth{BitsPerSample: 16}, []int32{0, 1, 65535, 65536}, []uint16{0, 1, 65535, 65535}, nil},
		{
			"20 bits", BitDepth{BitsPerSample: 20}, []int32{0, 1, 1<<20 - 1, -1}, nil,
			[]float32{0, float32(1) * float32(1/float64(1<<20-1)), 1, -float32(1 / float64(1<<20-1))},
		},
		{
			"24 bits in float64", BitDepth{BitsPerSample: 24}, []int32{0, 3, 1<<24 - 1, 1 << 24}, nil,
			[]float32{0, float32(3 / float64(1<<24-1)), 1, float32(float64(1<<24) / float64(1<<24-1))},
		},
		{
			"binary16", BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}, []int32{0x3c00, 0xc000, 0x7c00, 0x0001}, nil,
			[]float32{1, -2, float32(math.Inf(1)), 0x1p-24},
		},
		{
			"binary32", BitDepth{FloatingPoint: true, BitsPerSample: 32, ExponentBits: 8}, []int32{int32(math.Float32bits(0.25)), int32(math.Float32bits(-3)), 0, int32(math.Float32bits(1e30))}, nil,
			[]float32{0.25, -3, 0, 1e30},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := gray()
			h.Size = size
			h.Metadata.BitDepth = tt.depth
			f := plainFrame(h)
			img, err := decodeFrame(t, h, &f, tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if s := img.Channels[0]; !slices.Equal(s.Int, tt.ints) || !slices.Equal(s.Float, tt.floats) {
				t.Errorf("decoded %v %v, want %v %v", s.Int, s.Float, tt.ints, tt.floats)
			}
		})
	}

	// An extra channel of 20 bits beside colour channels of 8 is
	// converted in float32, and one of 16 bits beside colour channels of
	// 24 keeps its integers.
	for _, tt := range []struct {
		colour, alpha uint32
	}{{8, 20}, {24, 16}} {
		alpha := defaultExtraChannelInfo
		alpha.BitDepth.BitsPerSample = tt.alpha
		h := rgba(size, alpha)
		h.Metadata.BitDepth.BitsPerSample = tt.colour
		f := plainFrame(h)
		a := []int32{0, 7, 1<<tt.alpha - 1, 1 << (tt.alpha - 1)}
		img, err := decodeFrame(t, h, &f, make([]int32, 4), make([]int32, 4), make([]int32, 4), a)
		if err != nil {
			t.Fatal(err)
		}
		if tt.alpha <= 16 {
			if !slices.Equal(widen(img.Channels[3].Int), a) {
				t.Errorf("alpha of %d bits decoded to %v", tt.alpha, img.Channels[3].Int)
			}
			continue
		}
		factor := float32(1 / float64(uint64(1)<<tt.alpha-1))
		for i, v := range a {
			if got := img.Channels[3].Float[i]; got != float32(v)*factor {
				t.Errorf("alpha %d of %d bits decoded to %v", v, tt.alpha, got)
			}
		}
	}
}

// TestDecodeCrop decodes frames placed on the canvas at an origin, which
// cover part of it or more than it, and blend by replacing it: the part
// of the frame on the canvas is its samples, and the rest of the canvas
// zero.
func TestDecodeCrop(t *testing.T) {
	h := gray()
	h.Size = Dimensions{4, 3}
	for _, tt := range []struct {
		x0, y0        int32
		width, height uint32
	}{
		{1, 1, 2, 2}, {-1, -2, 3, 4}, {2, 0, 5, 5}, {-3, -3, 10, 10}, {4, 0, 2, 2}, {0, -2, 2, 2}, {0, 0, 4, 3},
	} {
		f := plainFrame(h)
		f.CustomSizeOrOrigin = true
		f.X0, f.Y0, f.Width, f.Height = tt.x0, tt.y0, tt.width, tt.height
		in := make([]int32, tt.width*tt.height)
		for i := range in {
			in[i] = int32(i + 1)
		}
		img, err := decodeFrame(t, h, &f, in)
		if err != nil {
			t.Fatal(err)
		}
		for y := range 3 {
			for x := range 4 {
				fx, fy := x-int(tt.x0), y-int(tt.y0)
				var want uint16
				if fx >= 0 && fy >= 0 && fx < int(tt.width) && fy < int(tt.height) {
					want = uint16(in[fy*int(tt.width)+fx])
				}
				if got := img.Channels[0].Int[y*4+x]; got != want {
					t.Errorf("frame of %d×%d at %d, %d: sample %d, %d is %d, want %d", tt.width, tt.height, tt.x0, tt.y0, x, y, got, want)
				}
			}
		}
	}
}

// TestDecodeBlending decodes a frame of one colour that covers part of
// the canvas, blended with each mode onto the canvas of zeros. The
// expected samples follow from blending the frame onto transparent
// black: alpha blending and replacing leave the frame as it is, alpha-
// weighted adding multiplies the colour by the alpha, and multiplying
// gives zero.
func TestDecodeBlending(t *testing.T) {
	const r, g, b, a = 200, 100, 3, 128
	type pixel [4]uint16
	for _, tt := range []struct {
		name          string
		mode          BlendMode
		clamp         bool
		premultiplied bool
		noAlpha       bool
		want          pixel
	}{
		{"replace", BlendReplace, false, false, false, pixel{r, g, b, a}},
		{"add", BlendAdd, false, false, false, pixel{r, g, b, a}},
		{"blend", BlendBlend, false, false, false, pixel{r, g, b, a}},
		{"blend clamped", BlendBlend, true, false, false, pixel{r, g, b, a}},
		{"blend premultiplied", BlendBlend, false, true, false, pixel{r, g, b, a}},
		{"blend without alpha", BlendBlend, false, false, true, pixel{r, g, b}},
		// 200 · 128/255 = 100.4, 100 · 128/255 = 50.2, 3 · 128/255 = 1.5;
		// alpha is weighted by itself, which leaves the canvas.
		{"alpha-weighted add", BlendAlphaWeightedAdd, false, false, false, pixel{100, 50, 2, 0}},
		{"alpha-weighted add without alpha", BlendAlphaWeightedAdd, false, false, true, pixel{r, g, b}},
		{"multiply", BlendMul, false, false, false, pixel{}},
		{"multiply clamped", BlendMul, true, false, false, pixel{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			alpha := defaultExtraChannelInfo
			alpha.AlphaAssociated = tt.premultiplied
			h := rgba(Dimensions{3, 2}, alpha)
			if tt.noAlpha {
				h.Metadata.ExtraChannels = nil
			}
			f := plainFrame(h)
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = 1, -1, 2, 2
			f.Blending = BlendingInfo{Mode: tt.mode, Clamp: tt.clamp}
			for i := range f.ExtraChannelBlending {
				f.ExtraChannelBlending[i] = f.Blending
			}
			chans := [][]int32{{r, r, r, r}, {g, g, g, g}, {b, b, b, b}, {a, a, a, a}}
			if tt.noAlpha {
				chans = chans[:3]
			}
			img, err := decodeFrame(t, h, &f, chans...)
			if err != nil {
				t.Fatal(err)
			}
			for y := range 2 {
				for x := range 3 {
					var want pixel
					if y == 0 && x > 0 {
						want = tt.want
					}
					var got pixel
					for c, s := range img.Channels {
						got[c] = s.Int[y*3+x]
					}
					if got != want {
						t.Errorf("pixel %d, %d is %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}

	// A frame that replaces the canvas without being cropped is not
	// blended, and blending by replacing leaves it as it is.
	f := plainFrame(gray())
	if needsBlending(&f) {
		t.Error("a frame that replaces the canvas needs blending")
	}
}

// TestDecodeUpsampledAlpha decodes an alpha channel coded at half and an
// eighth of the resolution of the image, upsampled to its size.
func TestDecodeUpsampledAlpha(t *testing.T) {
	size := Dimensions{11, 6}
	for _, up := range []uint32{2, 8} {
		alpha := defaultExtraChannelInfo
		h := rgba(size, alpha)
		f := plainFrame(h)
		f.ExtraChannelUpsampling[0] = up
		w, ht := int(divCeil(11, uint64(up))), int(divCeil(6, uint64(up)))
		a := make([]int32, w*ht)
		for i := range a {
			a[i] = int32(i * 37 % 256)
		}
		colour := make([]int32, 66)
		img, err := decodeFrame(t, h, &f, colour, colour, colour, a)
		if err != nil {
			t.Fatal(err)
		}
		src := make([]float32, len(a))
		(&renderer{h: h}).toFloat(src, a, alpha.BitDepth)
		shift := bits.Len32(up) - 1
		want := fromFloat(upsample(src, w, ht, shift, upsamplingKernels(shift, &h.Transform), 0, 0, 11, 6), alpha.BitDepth)
		if !slices.Equal(img.Channels[3].Int, want.Int) {
			t.Errorf("upsampled by %d: %v, want %v", up, img.Channels[3].Int, want.Int)
		}

		// A constant channel stays constant, which the clamping to the
		// samples around each guarantees.
		for i := range a {
			a[i] = 77
		}
		img, err = decodeFrame(t, h, &f, colour, colour, colour, a)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(img.Channels[3].Int, func(v uint16) bool { return v != 77 }); i >= 0 {
			t.Errorf("upsampled by %d: constant alpha decoded to %d at %d", up, img.Channels[3].Int[i], i)
		}

		// Blended, the frame upsamples its part on the canvas.
		f.CustomSizeOrOrigin = true
		f.X0, f.Y0, f.Width, f.Height = -3, 2, 11, 6
		img, err = decodeFrame(t, h, &f, colour, colour, colour, a)
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range img.Channels[3].Int {
			if x, y := i%11, i/11; (y >= 2 && x < 8) != (v == 77) || v != 77 && v != 0 {
				t.Fatalf("upsampled by %d and cropped: alpha %d at %d, %d", up, v, x, y)
			}
		}
	}
}

func TestDecodeUnsupported(t *testing.T) {
	h := rgba(Dimensions{2, 2})
	colour := make([]int32, 4)
	for _, tt := range []struct {
		name string
		set  func(*FrameHeader)
		want string
	}{
		{"YCbCr", func(f *FrameHeader) { f.ColorTransform = ColorTransformYCbCr }, "YCbCr in a Modular frame"},
		{"upsampling", func(f *FrameHeader) { f.Upsampling = 2 }, "upsampling of the colour channels"},
		{"Gabor-like transform", func(f *FrameHeader) { f.Filter.Gaborish = true }, "restoration filters"},
		{"edge-preserving filter", func(f *FrameHeader) { f.Filter.EPFIterations = 1 }, "restoration filters"},
		{"VarDCT", func(f *FrameHeader) { f.Encoding = VarDCT }, "VarDCT frame"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := plainFrame(h)
			tt.set(&f)
			var w bitWriter
			in := encodeHeaders(h)
			parsed, err := ParseHeaders(in, 5)
			if err != nil {
				t.Fatal(err)
			}
			w.frameHeader(&f, &parsed.Metadata, parsed.Size)
			w.toc(0)
			if _, err := Decode(append(in, w.b...), parsed, 5); err != UnsupportedError(tt.want) {
				t.Fatalf("returned %v, want an UnsupportedError for %s", err, tt.want)
			}
		})
	}

	// A frame that is not the last is one of several.
	f := plainFrame(h)
	f.IsLast = false
	codestream, parsed, _ := modularFrame(t, h, &f, nil, []testNode{leaf(predictorZero)}, residuals(0, slices.Concat(colour, colour, colour)...))
	if _, err := Decode(codestream, parsed, 5); err != UnsupportedError("image of several frames") {
		t.Fatalf("returned %v for the first of several frames", err)
	}
}
