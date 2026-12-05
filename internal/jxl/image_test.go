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
)

func widen(s []uint16) []int32 {
	w := make([]int32, len(s))
	for i, v := range s {
		w[i] = int32(v)
	}
	return w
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

// checkFloatImage checks that fimg, which DecodeFloat decoded from a
// codestream of headers h, has every channel in floating point, and that
// it is img, which Decode decoded from the codestream, before Decode
// rounds the channels of integers of at most 16 bits: fromFloat converts
// each of them to the samples of img, and the other channels are those
// of img, bit for bit.
func checkFloatImage(t testing.TB, img, fimg *Image, h *Headers) {
	t.Helper()
	if fimg.Width != img.Width || fimg.Height != img.Height || len(fimg.Channels) != len(img.Channels) {
		t.Fatalf("DecodeFloat decoded %d×%d with %d channels, Decode %d×%d with %d", fimg.Width, fimg.Height, len(fimg.Channels), img.Width, img.Height, len(img.Channels))
	}
	m := &h.Metadata
	numColor := len(img.Channels) - len(m.ExtraChannels)
	for c, s := range fimg.Channels {
		if len(s.Float) != img.Width*img.Height || s.Int != nil {
			t.Fatalf("DecodeFloat: channel %d of %d integer and %d floating-point samples", c, len(s.Int), len(s.Float))
		}
		bd := m.BitDepth
		if c >= numColor {
			bd = m.ExtraChannels[c-numColor].BitDepth
		}
		want := img.Channels[c]
		if want.Int != nil {
			if got := fromFloat(s.Float, bd).Int; !slices.Equal(got, want.Int) {
				t.Fatalf("channel %d of DecodeFloat does not round to that of Decode", c)
			}
		} else if !slices.EqualFunc(s.Float, want.Float, func(a, b float32) bool { return math.Float32bits(a) == math.Float32bits(b) }) {
			t.Fatalf("channel %d of DecodeFloat differs from that of Decode", c)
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
	return decodeLayers(t, h, testLayer{*f, chans})
}

// decodeLayers decodes the codestream of headers h and the frames of ls,
// which layers writes, and checks the image it returns, if it returns
// one, and that DecodeFloat decodes it as checkFloatImage checks.
func decodeLayers(t *testing.T, h *Headers, ls ...testLayer) (*Image, error) {
	t.Helper()
	in, parsed := layers(t, h, ls...)
	img, err := Decode(in, parsed, 5)
	fimg, ferr := DecodeFloat(in, parsed, 5)
	if ferr != err {
		t.Fatalf("DecodeFloat returned %v, Decode %v", ferr, err)
	}
	if err == nil {
		checkImage(t, img, parsed)
		checkFloatImage(t, img, fimg, parsed)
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
			// DecodeFloat converts integers of 16 bits or fewer as Decode
			// converts those of more, without clamping them.
			if tt.ints == nil {
				return
			}
			cs, parsed := layers(t, h, testLayer{f, [][]int32{tt.in}})
			fimg, err := DecodeFloat(cs, parsed, 5)
			if err != nil {
				t.Fatal(err)
			}
			factor := float32(1 / float64(uint64(1)<<tt.depth.BitsPerSample-1))
			for i, v := range tt.in {
				if got, want := fimg.Channels[0].Float[i], float32(v)*factor; got != want {
					t.Errorf("DecodeFloat decoded %d to %v, want %v", v, got, want)
				}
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
		{1, 1, 2, 2}, {-1, -2, 3, 3}, {2, 0, 4, 3}, {-3, -2, 4, 3}, {4, 0, 2, 2}, {0, -2, 2, 2}, {0, 0, 4, 3},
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

// upsampledColor returns the colour channels that a Modular frame of
// headers h and header f, which code numColor channels of samples chans,
// decodes to before its colour transform: converted to floating point,
// greyscale into three, filtered at the size at which they are coded and
// upsampled to the size of the frame, as libjxl's render pipeline orders
// those stages.
func upsampledColor(h *Headers, f *FrameHeader, numColor int, chans [][]int32) [3]Plane {
	d := f.dimensions()
	w, ht := int(d.Width), int(d.Height)
	var color [3]Plane
	for c := range color {
		color[c] = Plane{Width: w, Height: ht, Pix: make([]float32, w*ht)}
		(&renderer{h: h}).toFloat(color[c].Pix, chans[min(c, numColor-1)], h.Metadata.BitDepth)
	}
	if f.Filter.Gaborish || f.Filter.EPFIterations > 0 {
		inv, bx := modularInvSigma(&f.Filter, w, ht)
		restore(&color, &f.Filter, inv, bx)
	}
	shift := bits.Len32(f.Upsampling) - 1
	for c := range color {
		color[c] = Plane{
			Width: int(d.UpsampledWidth), Height: int(d.UpsampledHeight),
			Pix: upsample(color[c].Pix, w, ht, shift, upsamplingKernels(shift, &h.Transform), 0, 0, int(d.UpsampledWidth), int(d.UpsampledHeight)),
		}
	}
	return color
}

// TestDecodeUpsampledColor decodes colour channels coded at a half, a
// quarter and an eighth of the resolution of the image, which are
// upsampled to its size with the filter of the extra channels, after the
// restoration filters: with alpha upsampled by as much and by more,
// greyscale, with the custom weights of the image, and blended.
func TestDecodeUpsampledColor(t *testing.T) {
	size := Dimensions{11, 6}
	for _, tt := range []struct {
		name        string
		up, alphaUp uint32
		gray        bool
		set         func(h *Headers, f *FrameHeader)
	}{
		{"by 2", 2, 2, false, nil},
		{"by 4", 4, 4, false, nil},
		{"by 8", 8, 8, false, nil},
		{"alpha by more", 2, 8, false, nil},
		{"greyscale", 4, 0, true, nil},
		{"filtered", 2, 2, false, func(_ *Headers, f *FrameHeader) {
			f.Filter.Gaborish, f.Filter.EPFIterations, f.Filter.EPFSigmaForModular = true, 2, 50
		}},
		{"custom weights", 2, 2, false, func(h *Headers, _ *FrameHeader) {
			h.Transform.Upsampling2 = make([]float32, 15)
			for i := range h.Transform.Upsampling2 {
				h.Transform.Upsampling2[i] = float32(i%5) / 16
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, numColor := rgba(size, defaultExtraChannelInfo), 3
			if tt.gray {
				h, numColor = gray(), 1
				h.Size = size
			}
			f := plainFrame(h)
			if tt.set != nil {
				tt.set(h, &f)
			}
			f.Upsampling = tt.up
			if !tt.gray {
				f.ExtraChannelUpsampling[0] = tt.alphaUp
			}
			var chans [][]int32
			for c := range numColor + len(h.Metadata.ExtraChannels) {
				up := uint64(tt.up)
				if c >= numColor {
					up = uint64(tt.alphaUp)
				}
				s := make([]int32, divCeil(11, up)*divCeil(6, up))
				for i := range s {
					s[i] = int32((i*37 + c*101) % 256)
				}
				chans = append(chans, s)
			}
			img, err := decodeFrame(t, h, &f, chans...)
			if err != nil {
				t.Fatal(err)
			}
			want := upsampledColor(h, &f, numColor, chans)
			for c := range numColor {
				if w := fromFloat(want[c].Pix, h.Metadata.BitDepth); !slices.Equal(img.Channels[c].Int, w.Int) {
					t.Errorf("channel %d: %v, want %v", c, img.Channels[c].Int, w.Int)
				}
			}
			if !tt.gray {
				alpha := h.Metadata.ExtraChannels[0].BitDepth
				aw, ah := int(divCeil(11, uint64(tt.alphaUp))), int(divCeil(6, uint64(tt.alphaUp)))
				src := make([]float32, aw*ah)
				(&renderer{h: h}).toFloat(src, chans[3], alpha)
				shift := bits.Len32(tt.alphaUp) - 1
				if w := fromFloat(upsample(src, aw, ah, shift, upsamplingKernels(shift, &h.Transform), 0, 0, 11, 6), alpha); !slices.Equal(img.Channels[3].Int, w.Int) {
					t.Errorf("alpha: %v, want %v", img.Channels[3].Int, w.Int)
				}
			}

			// Blended, the frame upsamples its part on the canvas.
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = -3, 2, 11, 6
			img, err = decodeFrame(t, h, &f, chans...)
			if err != nil {
				t.Fatal(err)
			}
			for c := range numColor {
				w := fromFloat(want[c].Pix, h.Metadata.BitDepth).Int
				for i, v := range img.Channels[c].Int {
					x, y := i%11, i/11
					var want uint16
					if x < 8 && y >= 2 {
						want = w[(y-2)*11+x+3]
					}
					if v != want {
						t.Fatalf("blended: channel %d is %d at %d, %d", c, v, x, y)
					}
				}
			}
		})
	}
}

// TestDecodeUpsampledLFFrame decodes an LF frame whose colour channels
// are upsampled: they are kept at the upsampled size of the frame, a
// 64th of the pixels of the image, as the frames that use it take them.
func TestDecodeUpsampledLFFrame(t *testing.T) {
	h := rgba(Dimensions{64, 40}, defaultExtraChannelInfo)
	f := plainFrame(h)
	f.Type, f.LFLevel, f.IsLast = LFFrame, 1, false
	f.Upsampling, f.ExtraChannelUpsampling[0] = 2, 2
	// The LF frame is 8 × 5 and its channels 4 × 3.
	var chans [][]int32
	for c := range 4 {
		s := make([]int32, 12)
		for i := range s {
			s[i] = int32((i*53 + c*29) % 256)
		}
		chans = append(chans, s)
	}
	in, parsed := layers(t, h, testLayer{f, chans})
	fr, err := ParseFrame(in, parsed.Len, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	color, _, _, err := frameColor(in, parsed, fr, &lfImages{}, &[4]reference{})
	if err != nil {
		t.Fatal(err)
	}
	want := upsampledColor(parsed, &fr.Header, 3, chans)
	for c := range color {
		if color[c].Width != 8 || color[c].Height != 5 || !slices.Equal(color[c].Pix, want[c].Pix) {
			t.Errorf("channel %d of %d×%d: %v, want 8×5 %v", c, color[c].Width, color[c].Height, color[c].Pix, want[c].Pix)
		}
	}
}

// TestFrameScan checks the frames that a FrameScan, given what
// ParseFrameHeader reads of each, accepts and the pixels it counts for
// them, and that it returns for the others the error that Decode returns,
// before Decode decodes a section: the sections are empty, so a Decode
// that went on would fail on them otherwise.
func TestFrameScan(t *testing.T) {
	h := rgba(Dimensions{4, 3})
	frame := func(set func(*FrameHeader)) FrameHeader {
		f := plainFrame(h)
		if set != nil {
			set(&f)
		}
		return f
	}
	lf := func(level uint32, set func(*FrameHeader)) FrameHeader {
		return frame(func(f *FrameHeader) {
			f.Type, f.LFLevel, f.IsLast = LFFrame, level, false
			if set != nil {
				set(f)
			}
		})
	}
	useLF := func(f *FrameHeader) { f.Encoding = VarDCT; f.Flags |= FlagUseLFFrame }
	for _, tt := range []struct {
		name   string
		frames []FrameHeader
		want   error
		pixels uint64
	}{
		{"one frame", []FrameHeader{frame(nil)}, nil, 12},
		{"cropped frame", []FrameHeader{frame(func(f *FrameHeader) {
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = 1, 1, 2, 1
		})}, nil, 12},
		{"LF frame", []FrameHeader{lf(1, nil), frame(useLF)}, nil, 12},
		{"LF frames of two levels", []FrameHeader{lf(2, nil), lf(1, useLF), frame(useLF)}, nil, 12},
		{"YCbCr", []FrameHeader{frame(func(f *FrameHeader) {
			f.ColorTransform, f.ChromaSubsampling = ColorTransformYCbCr, ChromaSubsampling{0, 1, 0}
		})}, nil, 12},
		// A frame counts its upsampled size.
		{"upsampling", []FrameHeader{frame(func(f *FrameHeader) { f.Upsampling = 2 })}, nil, 12},
		{"upsampled LF frame", []FrameHeader{lf(1, func(f *FrameHeader) { f.Upsampling = 2 }), frame(useLF)}, nil, 12},
		{"upsampled wider frame", []FrameHeader{frame(func(f *FrameHeader) {
			f.Upsampling = 8
			f.CustomSizeOrOrigin = true
			f.Width, f.Height = 9, 3
		})}, nil, 27},
		// A frame counts the larger of its size and the canvas's.
		{"wider frame", []FrameHeader{frame(func(f *FrameHeader) {
			f.CustomSizeOrOrigin = true
			f.X0, f.Width, f.Height = -1, 5, 3
		})}, nil, 15},
		{"several frames", []FrameHeader{frame(func(f *FrameHeader) { f.IsLast = false }), frame(nil)}, nil, 24},
		{"reference-only frame", []FrameHeader{frame(func(f *FrameHeader) {
			f.Type, f.IsLast, f.SaveAsReference, f.SaveBeforeColorTransform = ReferenceOnly, false, 1, true
			f.CustomSizeOrOrigin = true
			f.Width, f.Height = 1, 1
		}), frame(nil)}, nil, 24},
		{"LF frames of two frames", []FrameHeader{lf(1, nil), frame(func(f *FrameHeader) { useLF(f); f.IsLast = false }), lf(1, nil), frame(useLF)}, nil, 24},
		{"two LF frames of a level", []FrameHeader{lf(1, nil), lf(1, nil), frame(useLF)}, UnsupportedError("more than one LF frame of level 1 before a frame"), 0},
		{"colour blended onto a frame kept before its colour transform", []FrameHeader{
			frame(func(f *FrameHeader) { f.IsLast, f.SaveAsReference, f.SaveBeforeColorTransform = false, 1, true }),
			frame(func(f *FrameHeader) { f.Blending = BlendingInfo{Mode: BlendAdd, Source: 1} }),
		}, FormatError("frame blended onto reference slot 1, which holds a frame kept before its colour transform"), 0},
		{"no LF frame", []FrameHeader{frame(useLF)}, FormatError("frame uses an LF frame of level 1 that no frame coded"), 0},
		{"LF frame of another level", []FrameHeader{lf(2, nil), frame(useLF)}, FormatError("frame uses an LF frame of level 1 that no frame coded"), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := encodeHeaders(h)
			parsed, err := ParseHeaders(in, 5)
			if err != nil {
				t.Fatal(err)
			}
			for i := range tt.frames {
				in = append(in, encodeFrame(&tt.frames[i], parsed, false, emptySections(&tt.frames[i])...)...)
			}
			s := NewFrameScan(parsed)
			var serr error
			for offset, done := parsed.Len, false; !done && serr == nil; {
				fr, headerLen, sectionsLen, err := ParseFrameHeader(in[offset:], false, parsed, 5)
				if err != nil {
					t.Fatalf("ParseFrameHeader at %d: %v", offset, err)
				}
				offset += headerLen + int(sectionsLen)
				done, serr = s.Next(fr)
			}
			if serr != tt.want {
				t.Fatalf("Next returned %v, want %v", serr, tt.want)
			}
			if tt.want != nil {
				if _, err := Decode(in, parsed, 5); err != tt.want {
					t.Errorf("Decode returned %v, want %v", err, tt.want)
				}
				return
			}
			if got := s.FramePixels(); got != tt.pixels {
				t.Errorf("FramePixels = %d, want %d", got, tt.pixels)
			}
		})
	}
}

// TestFrameScanLimit checks that a FrameScan reads up to maxFrames
// frames, but for the preview frame, LF frames among them, and returns
// an UnsupportedError for one more.
func TestFrameScanLimit(t *testing.T) {
	h := gray()
	h.Size = Dimensions{2, 1}
	h.Metadata.Preview = &Dimensions{1, 1}
	s := NewFrameScan(h)
	if done, err := s.Next(&Frame{Preview: true, Header: plainFrame(h)}); done || err != nil {
		t.Fatalf("Next returned %v, %v for the preview frame", done, err)
	}
	lf := plainFrame(h)
	lf.Type, lf.LFLevel, lf.IsLast = LFFrame, 1, false
	if done, err := s.Next(&Frame{Header: lf}); done || err != nil {
		t.Fatalf("Next returned %v, %v for an LF frame", done, err)
	}
	kept := plainFrame(h)
	kept.IsLast, kept.SaveAsReference = false, 1
	fr := &Frame{Header: kept, Dimensions: kept.dimensions()}
	for i := 2; i < maxFrames; i++ {
		if done, err := s.Next(fr); done || err != nil {
			t.Fatalf("Next returned %v, %v for frame %d", done, err, i)
		}
	}
	last := &Frame{Header: plainFrame(h), Dimensions: kept.dimensions()}
	if done, err := s.Next(last); !done || err != nil {
		t.Fatalf("Next returned %v, %v for frame %d", done, err, maxFrames)
	}
	if got, want := s.FramePixels(), uint64(2*(maxFrames-1)); got != want {
		t.Errorf("FramePixels = %d, want %d", got, want)
	}

	s = NewFrameScan(h)
	for i := 1; i <= maxFrames; i++ {
		if _, err := s.Next(fr); err != nil {
			t.Fatalf("Next returned %v for frame %d", err, i)
		}
	}
	if _, err := s.Next(last); err != UnsupportedError("more than 65536 frames") {
		t.Fatalf("Next returned %v for frame %d", err, maxFrames+1)
	}
}
