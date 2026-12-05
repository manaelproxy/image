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

package jpegxl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// baseHeaders returns the headers that the encoder writes for an RGB
// image of w × h pixels with an alpha channel, in 8 bits, for a test to
// change before it codes channels with modularFile.
func baseHeaders(tb testing.TB, w, h int) *jxl.Headers {
	tb.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(i)
	}
	codestream, level, err := jxl.EncodeImageCodestream(m, nil, nil)
	if err != nil {
		tb.Fatal(err)
	}
	hd, err := jxl.ParseHeaders(codestream, level)
	if err != nil {
		tb.Fatal(err)
	}
	hd.ICC = nil
	return hd
}

// modularFile returns a file of the headers hd and a lossless Modular
// frame of the samples of chans, each of the size of the image, in a
// container when the codestream needs level 10.
func modularFile(tb testing.TB, hd *jxl.Headers, chans [][]int32) []byte {
	tb.Helper()
	cs := make([]jxl.Channel, len(chans))
	for i, pix := range chans {
		cs[i] = jxl.Channel{Width: int(hd.Size.Width), Height: int(hd.Size.Height), Pix: slices.Clone(pix)}
	}
	codestream, level, err := jxl.EncodeModular(hd, cs, nil)
	if err != nil {
		tb.Fatal(err)
	}
	if level == 5 {
		return codestream
	}
	var buf bytes.Buffer
	if err := jxlcontainer.Write(&buf, codestream, &jxlcontainer.WriteOptions{Level: level}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// extraChannel returns the description of an extra channel of type typ
// and bits bits, associated with the colour if it is an alpha channel and
// associated is set, with the defaults of the other fields that the
// encoder writes for alpha.
func extraChannel(tb testing.TB, typ jxl.ExtraChannelType, bits uint32, associated bool) jxl.ExtraChannelInfo {
	e := baseHeaders(tb, 1, 1).Metadata.ExtraChannels[0]
	e.Type, e.BitDepth.BitsPerSample, e.AlphaAssociated = typ, bits, associated
	return e
}

// ramp returns n samples that run through the values of the bit depth
// bits, from offset on.
func ramp(n int, bits uint32, offset int) []int32 {
	p := make([]int32, n)
	for i := range p {
		p[i] = int32((i*37 + offset) % (1 << bits))
	}
	return p
}

// scaled returns sample v of a bit depth of bits scaled to 8 bits, or to
// 16 if deep is set, rounded to the nearest, computed in floating point
// as a check of the integer arithmetic of scale.of.
func scaled(v int32, bits uint32, deep bool) uint32 {
	out := 255.0
	if deep {
		out = 65535
	}
	return uint32(float64(v)*out/float64(int(1)<<bits-1) + 0.5)
}

// TestDecodeSamples codes images of each layout that Decode returns, and
// of bit depths from 1 to 16, with the Modular encoder, and checks the
// colour model, the type and every sample of the image that Decode
// returns, and that DecodeConfig and DecodeAll agree with it.
func TestDecodeSamples(t *testing.T) {
	const w, h = 7, 5
	n := w * h
	alpha := func(bits uint32, associated bool) jxl.ExtraChannelInfo {
		return extraChannel(t, jxl.Alpha, bits, associated)
	}
	other := extraChannel(t, jxl.Depth, 12, false)
	for _, c := range []struct {
		name      string
		gray      bool
		bits      uint32
		extra     []jxl.ExtraChannelInfo
		wantModel color.Model
		wantType  string
	}{
		{"gray-8", true, 8, nil, color.GrayModel, "*image.Gray"},
		{"gray-1", true, 1, nil, color.GrayModel, "*image.Gray"},
		{"gray-5", true, 5, nil, color.GrayModel, "*image.Gray"},
		{"gray-12", true, 12, nil, color.Gray16Model, "*image.Gray16"},
		{"gray-16", true, 16, nil, color.Gray16Model, "*image.Gray16"},
		{"rgb-8", false, 8, nil, color.RGBAModel, "*image.RGBA"},
		{"rgb-10", false, 10, nil, color.RGBA64Model, "*image.RGBA64"},
		{"rgb-16", false, 16, nil, color.RGBA64Model, "*image.RGBA64"},
		{"rgba-8", false, 8, []jxl.ExtraChannelInfo{alpha(8, false)}, color.NRGBAModel, "*image.NRGBA"},
		{"rgba-3", false, 3, []jxl.ExtraChannelInfo{alpha(3, false)}, color.NRGBAModel, "*image.NRGBA"},
		{"rgba-16", false, 16, []jxl.ExtraChannelInfo{alpha(16, false)}, color.NRGBA64Model, "*image.NRGBA64"},
		{"rgba-8-alpha-12", false, 8, []jxl.ExtraChannelInfo{alpha(12, false)}, color.NRGBA64Model, "*image.NRGBA64"},
		{"rgba-associated", false, 8, []jxl.ExtraChannelInfo{alpha(8, true)}, color.RGBAModel, "*image.RGBA"},
		{"rgba-associated-16", false, 16, []jxl.ExtraChannelInfo{alpha(16, true)}, color.RGBA64Model, "*image.RGBA64"},
		{"gray-alpha", true, 8, []jxl.ExtraChannelInfo{alpha(8, false)}, color.NRGBAModel, "*image.NRGBA"},
		{"gray-alpha-associated-16", true, 16, []jxl.ExtraChannelInfo{alpha(16, true)}, color.RGBA64Model, "*image.RGBA64"},
		// The first alpha channel is the alpha of the image, and other
		// extra channels are left out.
		{"depth-alpha-alpha", false, 8, []jxl.ExtraChannelInfo{other, alpha(8, false), alpha(4, false)}, color.NRGBAModel, "*image.NRGBA"},
		{"gray-depth", true, 8, []jxl.ExtraChannelInfo{other}, color.GrayModel, "*image.Gray"},
	} {
		t.Run(c.name, func(t *testing.T) {
			hd := baseHeaders(t, w, h)
			md := &hd.Metadata
			md.BitDepth.BitsPerSample = c.bits
			md.ExtraChannels = c.extra
			numColor := 3
			if c.gray {
				md.Color.ColorSpace = jxl.Gray
				numColor = 1
			}
			var chans [][]int32
			for i := range numColor {
				chans = append(chans, ramp(n, c.bits, 11*i))
			}
			alphaIndex := -1
			for i, e := range c.extra {
				// Associated alpha is at least the colour, which the
				// samples of the ramp of alpha, the largest, are not;
				// Decode clamps the colour to it.
				chans = append(chans, ramp(n, e.BitDepth.BitsPerSample, 5+i))
				if e.Type == jxl.Alpha && alphaIndex < 0 {
					alphaIndex = numColor + i
				}
			}
			data := modularFile(t, hd, chans)

			m, err := Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%T", m); got != c.wantType || m.ColorModel() != c.wantModel {
				t.Fatalf("Decode returned %s, want %s", got, c.wantType)
			}
			if m.Bounds() != image.Rect(0, 0, w, h) {
				t.Fatalf("bounds %v", m.Bounds())
			}
			cfg, err := DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.ColorModel != c.wantModel || cfg.Width != w || cfg.Height != h {
				t.Errorf("DecodeConfig = %+v, %v", cfg, err)
			}
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if a.Config != cfg || a.LoopCount != 1 || len(a.Frames) != 1 || a.Frames[0].Duration != 0 ||
				!sameSamples(a.Frames[0].Image, m) || a.ICCProfile != nil || a.Exif != nil || a.XMP != nil {
				t.Errorf("DecodeAll = %+v, which differs from Decode and DecodeConfig", a)
			}

			deep := c.wantModel == color.Gray16Model || c.wantModel == color.RGBA64Model || c.wantModel == color.NRGBA64Model
			associated := c.wantModel == color.RGBAModel && alphaIndex >= 0 || c.wantModel == color.RGBA64Model && alphaIndex >= 0
			for y := range h {
				for x := range w {
					i := y*w + x
					var want [4]uint32
					for k := range 3 {
						want[k] = scaled(chans[min(k, numColor-1)][i], c.bits, deep)
					}
					want[3] = 255
					if deep {
						want[3] = 65535
					}
					if alphaIndex >= 0 {
						want[3] = scaled(chans[alphaIndex][i], c.extra[alphaIndex-numColor].BitDepth.BitsPerSample, deep)
					}
					if associated {
						for k := range 3 {
							want[k] = min(want[k], want[3])
						}
					}
					if got := samples(m, x, y); got != want {
						t.Fatalf("pixel (%d, %d) = %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}

// TestDecodeSpotColor codes images of 2 × 1 pixels of 8 bits with spot
// colour channels, which Decode must render into the colour channels, as
// libjxl's decoder does by default, and leave out of the image. The first
// pixel is 100, 50, 20, or 100 for greyscale, under a spot sample of 51,
// a fifth, of red 1 and blue 0.25 at solidity 1, which gives 0.2 · 255 +
// 0.8 · 100 = 131, 0.8 · 50 = 40 and 0.2 · 63.75 + 0.8 · 20 = 28.75, or
// a spot sample of 255 of grey 0.625, which gives 159; a second spot
// channel of 0 leaves it. The second pixel, under spot samples of 0, is
// left as it is. Alpha is not changed.
func TestDecodeSpotColor(t *testing.T) {
	spot := func(col [4]float32) jxl.ExtraChannelInfo {
		e := extraChannel(t, jxl.SpotColor, 8, false)
		e.SpotColor = col
		return e
	}
	for _, c := range []struct {
		name  string
		gray  bool
		extra []jxl.ExtraChannelInfo
		chans [][]int32
		want  image.Image
	}{
		{
			"rgba", false,
			[]jxl.ExtraChannelInfo{extraChannel(t, jxl.Alpha, 8, false), spot([4]float32{1, 0, 0.25, 1}), spot([4]float32{0, 1, 0, 1})},
			[][]int32{{100, 100}, {50, 50}, {20, 20}, {200, 255}, {51, 0}, {0, 0}},
			&image.NRGBA{Pix: []uint8{131, 40, 29, 200, 100, 50, 20, 255}, Stride: 8, Rect: image.Rect(0, 0, 2, 1)},
		},
		{
			"gray", true,
			[]jxl.ExtraChannelInfo{spot([4]float32{0.625, 0, 0, 1})},
			[][]int32{{100, 100}, {255, 0}},
			&image.Gray{Pix: []uint8{159, 100}, Stride: 2, Rect: image.Rect(0, 0, 2, 1)},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			hd := baseHeaders(t, 2, 1)
			hd.Metadata.ExtraChannels = c.extra
			if c.gray {
				hd.Metadata.Color.ColorSpace = jxl.Gray
			}
			data := modularFile(t, hd, c.chans)
			m, err := Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(m, c.want) {
				t.Errorf("Decode returned %v, want %v", m, c.want)
			}
			cfg, err := DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.ColorModel != c.want.ColorModel() {
				t.Errorf("DecodeConfig = %+v, %v", cfg, err)
			}
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil || len(a.Frames) != 1 || !sameSamples(a.Frames[0].Image, m) {
				t.Errorf("DecodeAll returned %v, which differs from Decode", err)
			}
		})
	}
}

// samples returns the samples of the pixel at (x, y) of m, as m's type
// holds them: red, green, blue and alpha, grey in each of the first three
// and alpha at the most for a greyscale image, and cyan, magenta, yellow
// and black for a CMYK image.
func samples(m image.Image, x, y int) [4]uint32 {
	switch m := m.(type) {
	case *image.CMYK:
		c := m.CMYKAt(x, y)
		return [4]uint32{uint32(c.C), uint32(c.M), uint32(c.Y), uint32(c.K)}
	case *image.Gray:
		v := uint32(m.GrayAt(x, y).Y)
		return [4]uint32{v, v, v, 0xff}
	case *image.Gray16:
		v := uint32(m.Gray16At(x, y).Y)
		return [4]uint32{v, v, v, 0xffff}
	case *image.RGBA:
		c := m.RGBAAt(x, y)
		return [4]uint32{uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)}
	case *image.NRGBA:
		c := m.NRGBAAt(x, y)
		return [4]uint32{uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)}
	case *image.RGBA64:
		c := m.RGBA64At(x, y)
		return [4]uint32{uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)}
	case *image.NRGBA64:
		c := m.NRGBA64At(x, y)
		return [4]uint32{uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)}
	}
	panic(fmt.Sprintf("image of type %T", m))
}

// sameSamples reports whether a and b are of the same type and bounds and
// hold the same samples.
func sameSamples(a, b image.Image) bool {
	if fmt.Sprintf("%T", a) != fmt.Sprintf("%T", b) || a.Bounds() != b.Bounds() {
		return false
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if samples(a, x, y) != samples(b, x, y) {
				return false
			}
		}
	}
	return true
}

// TestScale checks scale.of against the rounding of v / (2^bits − 1)
// times the largest sample of 8 or 16 bits, for every sample of each bit
// depth, those of more than 8 bits to 8 bits included, as a CMYK image
// scales them.
func TestScale(t *testing.T) {
	for bits := uint32(1); bits <= 16; bits++ {
		for _, deep := range []bool{false, true} {
			s := newScale(bits, deep)
			for v := range 1 << bits {
				if got, want := s.of(uint16(v)), scaled(int32(v), bits, deep); got != want {
					t.Fatalf("%d bits to deep %v: %d gives %d, want %d", bits, deep, v, got, want)
				}
			}
		}
	}
}

// TestDecodeUnsupported checks that Decode, DecodeConfig, DecodeAll and
// DecodeAllConfig return the same UnsupportedError for an image whose
// samples the package does not return, before they decode a frame.
func TestDecodeUnsupported(t *testing.T) {
	const w, h = 4, 3
	for _, c := range []struct {
		name string
		set  func(*jxl.Headers)
		want string
	}{
		{"black", func(hd *jxl.Headers) { hd.Metadata.ExtraChannels[0].Type = jxl.Black }, "black channel without a CMYK ICC profile"},
		{"pq", func(hd *jxl.Headers) { hd.Metadata.Color.TransferFunction = jxl.PQ }, "PQ or HLG transfer function"},
		{"hlg", func(hd *jxl.Headers) { hd.Metadata.Color.TransferFunction = jxl.HLG }, "PQ or HLG transfer function"},
		{"cmyk-alpha", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.ExtraChannels = append(hd.Metadata.ExtraChannels, extraChannel(t, jxl.Black, 8, false))
		}, "CMYK image with an alpha channel"},
		{"cmyk-without-black", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.ExtraChannels[0].Type = jxl.Depth
		}, "CMYK image without a black channel"},
		{"cmyk-without-extra-channels", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.ExtraChannels = nil
		}, "CMYK image without a black channel"},
		{"cmyk-gray", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.Color.ColorSpace = jxl.Gray
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		}, "CMYK ICC profile of a greyscale image"},
		// A profile shorter than its header, or of another colour space,
		// is not CMYK, whatever its bytes 16 to 19 hold.
		{"black-short-profile", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(127))
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		}, "black channel without a CMYK ICC profile"},
		{"black-rgb-profile", func(hd *jxl.Headers) {
			p := cmykTestProfile(256)
			copy(p[16:], "RGB ")
			setCMYK(hd, p)
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		}, "black channel without a CMYK ICC profile"},
		{"black-lowercase-profile", func(hd *jxl.Headers) {
			p := cmykTestProfile(256)
			copy(p[16:], "cmyk")
			setCMYK(hd, p)
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		}, "black channel without a CMYK ICC profile"},
	} {
		t.Run(c.name, func(t *testing.T) {
			hd := baseHeaders(t, w, h)
			c.set(hd)
			var chans [][]int32
			for i := range numChannels(hd) {
				chans = append(chans, ramp(w*h, 8, i))
			}
			data := modularFile(t, hd, chans)
			want := UnsupportedError(c.want)
			if _, err := Decode(bytes.NewReader(data)); err != want {
				t.Errorf("Decode: %v, want %v", err, want)
			}
			if _, err := DecodeConfig(bytes.NewReader(data)); err != want {
				t.Errorf("DecodeConfig: %v, want %v", err, want)
			}
			if _, err := DecodeAll(bytes.NewReader(data)); err != want {
				t.Errorf("DecodeAll: %v, want %v", err, want)
			}
			if _, err := DecodeAllConfig(bytes.NewReader(data)); err != want {
				t.Errorf("DecodeAllConfig: %v, want %v", err, want)
			}
		})
	}
}

// numChannels returns the number of channels of an image of headers hd,
// the colour channels and the extra channels.
func numChannels(hd *jxl.Headers) int {
	n := 3 + len(hd.Metadata.ExtraChannels)
	if hd.Metadata.Color.ColorSpace == jxl.Gray {
		n -= 2
	}
	return n
}

// TestLayoutUnsupported checks the headers that layoutOf rejects that the
// encoder does not write, and which of them it accepts for DecodeHDR.
func TestLayoutUnsupported(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*jxl.Headers)
		want string
		// hdr reports that DecodeHDR returns the image as a *FloatImage.
		hdr bool
	}{
		{"animation", func(hd *jxl.Headers) { hd.Metadata.Animation = &jxl.AnimationHeader{} }, "animation", false},
		{"float", func(hd *jxl.Headers) {
			hd.Metadata.BitDepth = jxl.BitDepth{FloatingPoint: true, BitsPerSample: 32, ExponentBits: 8}
		}, "floating-point colour samples", true},
		{"24-bit", func(hd *jxl.Headers) { hd.Metadata.BitDepth.BitsPerSample = 24 }, "colour samples of 24 bits", true},
		{"float-alpha", func(hd *jxl.Headers) {
			hd.Metadata.ExtraChannels[0].BitDepth = jxl.BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
		}, "floating-point alpha samples", true},
		{"unknown", func(hd *jxl.Headers) {
			hd.Metadata.Color.ColorSpace = jxl.UnknownColorSpace
		}, "colour space other than RGB and greyscale", false},
		{"xyb-colour-space", func(hd *jxl.Headers) {
			hd.Metadata.Color.ColorSpace = jxl.XYB
		}, "colour space other than RGB and greyscale", false},
		{"xyb-icc", func(hd *jxl.Headers) {
			hd.Metadata.XYBEncoded = true
			hd.Metadata.Color.WantICC = true
		}, "XYB image of an ICC profile", false},
		// DecodeHDR returns no CMYK image of samples that image.CMYK does
		// not hold.
		{"cmyk-float", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
			hd.Metadata.BitDepth = jxl.BitDepth{FloatingPoint: true, BitsPerSample: 32, ExponentBits: 8}
		}, "floating-point colour samples", false},
		{"cmyk-24-bit", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
			hd.Metadata.BitDepth.BitsPerSample = 24
		}, "colour samples of 24 bits", false},
		{"cmyk-float-black", func(hd *jxl.Headers) {
			setCMYK(hd, cmykTestProfile(256))
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
			hd.Metadata.ExtraChannels[0].BitDepth = jxl.BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
		}, "floating-point black samples", false},
		{"float-black-without-cmyk", func(hd *jxl.Headers) {
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
			hd.Metadata.ExtraChannels[0].BitDepth = jxl.BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
		}, "black channel without a CMYK ICC profile", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			hd := baseHeaders(t, 4, 3)
			c.set(hd)
			if _, err := layoutOf(hd, false, false); err != UnsupportedError(c.want) {
				t.Errorf("layoutOf: %v, want an UnsupportedError for %s", err, c.want)
			}
			// DecodeAll and DecodeAllConfig return an animation, and
			// reject the others.
			_, err := layoutOf(hd, false, true)
			switch {
			case c.name == "animation" && err != nil:
				t.Errorf("layoutOf for DecodeAll: %v for an animation", err)
			case c.name != "animation" && err != UnsupportedError(c.want):
				t.Errorf("layoutOf for DecodeAll: %v, want an UnsupportedError for %s", err, c.want)
			}
			l, err := layoutOf(hd, true, false)
			switch {
			case !c.hdr && err != UnsupportedError(c.want):
				t.Errorf("layoutOf for DecodeHDR: %v, want an UnsupportedError for %s", err, c.want)
			case c.hdr && (err != nil || !l.float):
				t.Errorf("layoutOf for DecodeHDR: float %t, %v, want a FloatImage", l.float, err)
			}
		})
	}
	for _, hdr := range []bool{false, true} {
		if l, err := layoutOf(baseHeaders(t, 4, 3), hdr, false); err != nil || l.float {
			t.Errorf("layoutOf(hdr %t): float %t, %v for the headers of the encoder", hdr, l.float, err)
		}
	}
}

// cmykTestProfile returns a profile of n bytes whose header, if it holds
// one, has the colour space CMYK in bytes 16 to 19, laid out as libjxl
// predicts the header of an ICC profile (kIccInitialHeaderPrediction in
// lib/jxl/icc_codec_common.cc): the size, the version, the profile class,
// the colour space, the connection space and the signature 'acsp'. The
// package reads only the colour space of a profile, which it returns
// without applying, so the rest is left empty.
func cmykTestProfile(n int) []byte {
	p := make([]byte, n)
	binary.BigEndian.PutUint32(p, uint32(n))
	p[8] = 4
	copy(p[12:], "prtrCMYKLab ")
	copy(p[36:], "acsp")
	return p
}

// setCMYK makes hd the headers of an image of the ICC profile icc.
func setCMYK(hd *jxl.Headers, icc []byte) {
	hd.Metadata.Color.WantICC = true
	hd.ICC = icc
}

// TestDecodeCMYK codes CMYK images, of a CMYK ICC profile and a black
// extra channel, of bit depths from 1 to 16 with the Modular encoder,
// and checks that Decode returns an *image.CMYK of every sample scaled to
// 8 bits and inverted, turned by the orientation, that DecodeConfig
// reports color.CMYKModel, that DecodeAll returns the same image and the
// profile, and that DecodeHDR and DecodeHDRConfig return what Decode and
// DecodeConfig return.
func TestDecodeCMYK(t *testing.T) {
	const w, h = 7, 5
	n := w * h
	black := func(bits uint32) jxl.ExtraChannelInfo { return extraChannel(t, jxl.Black, bits, false) }
	depth := extraChannel(t, jxl.Depth, 12, false)
	for _, c := range []struct {
		name        string
		bits        uint32
		extra       []jxl.ExtraChannelInfo
		orientation uint32
		// blackIndex is the index of the black channel among the extra
		// channels.
		blackIndex int
	}{
		{"8", 8, []jxl.ExtraChannelInfo{black(8)}, 1, 0},
		{"16", 16, []jxl.ExtraChannelInfo{black(16)}, 1, 0},
		{"1", 1, []jxl.ExtraChannelInfo{black(1)}, 1, 0},
		{"colour-12-black-5", 12, []jxl.ExtraChannelInfo{black(5)}, 1, 0},
		{"colour-8-black-16", 8, []jxl.ExtraChannelInfo{black(16)}, 1, 0},
		// The first black channel is K, and other extra channels are
		// left out.
		{"depth-black-black", 8, []jxl.ExtraChannelInfo{depth, black(8), black(4)}, 1, 1},
		{"turned", 8, []jxl.ExtraChannelInfo{black(8)}, 6, 0},
		{"mirrored", 10, []jxl.ExtraChannelInfo{black(10)}, 4, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			hd := baseHeaders(t, w, h)
			md := &hd.Metadata
			md.BitDepth.BitsPerSample = c.bits
			md.ExtraChannels = c.extra
			md.Orientation = c.orientation
			profile := cmykTestProfile(300)
			setCMYK(hd, profile)
			var chans [][]int32
			for i := range 3 {
				chans = append(chans, ramp(n, c.bits, 11*i))
			}
			for i, e := range c.extra {
				chans = append(chans, ramp(n, e.BitDepth.BitsPerSample, 5+i))
			}
			data := modularFile(t, hd, chans)

			m, err := Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			cm, ok := m.(*image.CMYK)
			if !ok {
				t.Fatalf("Decode returned %T, want *image.CMYK", m)
			}
			ow, oh := w, h
			if c.orientation >= 5 {
				ow, oh = h, w
			}
			if cm.Rect != image.Rect(0, 0, ow, oh) {
				t.Fatalf("bounds %v", cm.Rect)
			}
			cfg, err := DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.ColorModel != color.CMYKModel || cfg.Width != ow || cfg.Height != oh {
				t.Errorf("DecodeConfig = %+v, %v", cfg, err)
			}
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if a.Config != cfg || len(a.Frames) != 1 || !reflect.DeepEqual(a.Frames[0].Image, m) || !bytes.Equal(a.ICCProfile, profile) {
				t.Errorf("DecodeAll = %+v, which differs from Decode and DecodeConfig or the profile", a)
			}
			hm, err := DecodeHDR(bytes.NewReader(data))
			if err != nil || !reflect.DeepEqual(hm.Pixels, m) || !bytes.Equal(hm.Color.ICCProfile, profile) {
				t.Errorf("DecodeHDR = %+v, %v, which differs from Decode", hm, err)
			}
			hc, err := DecodeHDRConfig(bytes.NewReader(data))
			if err != nil || hc.Config != cfg || hc.Float {
				t.Errorf("DecodeHDRConfig = %+v, %v", hc, err)
			}

			kBits := c.extra[c.blackIndex].BitDepth.BitsPerSample
			for y := range oh {
				for x := range ow {
					sx, sy := orientSource(x, y, w, h, c.orientation)
					i := sy*w + sx
					want := color.CMYK{
						C: uint8(255 - scaled(chans[0][i], c.bits, false)),
						M: uint8(255 - scaled(chans[1][i], c.bits, false)),
						Y: uint8(255 - scaled(chans[2][i], c.bits, false)),
						K: uint8(255 - scaled(chans[3+c.blackIndex][i], kBits, false)),
					}
					if got := cm.CMYKAt(x, y); got != want {
						t.Fatalf("pixel (%d, %d) = %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}

// TestDecodeMalformed checks that every prefix of a file, naked and in a
// container, and the file with each byte changed, returns from Decode,
// DecodeConfig, DecodeAll and DecodeAllConfig an error of the kinds that
// they document, or an image, without a panic.
func TestDecodeMalformed(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 9, 7))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 13)
	}
	files := map[string]*Options{
		"lossy":     nil,
		"lossless":  {Lossless: true},
		"container": {Lossless: true, ICCProfile: []byte("profile"), Exif: []byte("II*\x00exif"), XMP: []byte("<x/>")},
	}
	for name, o := range files {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Encode(&buf, m, o); err != nil {
				t.Fatal(err)
			}
			data := buf.Bytes()
			for n := range len(data) {
				for _, d := range [][]byte{data[:n], flip(data, n)} {
					for fn, err := range decodeErrors(d) {
						if err != nil && !documented(err) {
							t.Fatalf("%s of %d bytes: %v", fn, n, err)
						}
					}
				}
				// DecodeConfig reads only the headers, which a prefix
				// may hold, and DecodeAllConfig and DecodeHDRConfig only
				// the codestream, which the boxes of a container may
				// follow.
				for fn, err := range decodeErrors(data[:n]) {
					if err == nil && fn != "DecodeConfig" && fn != "DecodeAllConfig" && fn != "DecodeHDRConfig" {
						t.Fatalf("%s of the first %d bytes of %d returned no error", fn, n, len(data))
					}
				}
			}
		})
	}
}

// flip returns a copy of data with byte i inverted.
func flip(data []byte, i int) []byte {
	d := slices.Clone(data)
	d[i] ^= 0xff
	return d
}

// decodeErrors returns the errors of Decode, DecodeConfig, DecodeAll,
// DecodeAllConfig, DecodeHDR and DecodeHDRConfig on data.
func decodeErrors(data []byte) map[string]error {
	_, de := Decode(bytes.NewReader(data))
	_, ce := DecodeConfig(bytes.NewReader(data))
	_, ae := DecodeAll(bytes.NewReader(data))
	_, ace := DecodeAllConfig(bytes.NewReader(data))
	_, he := DecodeHDR(bytes.NewReader(data))
	_, hce := DecodeHDRConfig(bytes.NewReader(data))
	return map[string]error{
		"Decode": de, "DecodeConfig": ce, "DecodeAll": ae, "DecodeAllConfig": ace,
		"DecodeHDR": he, "DecodeHDRConfig": hce,
	}
}

// documented reports whether err is of a kind that the decoders
// document: a FormatError, an UnsupportedError or io.ErrUnexpectedEOF.
func documented(err error) bool {
	var (
		fe FormatError
		ue UnsupportedError
	)
	return errors.As(err, &fe) || errors.As(err, &ue) || err == io.ErrUnexpectedEOF
}

// errReader returns its error after the bytes of r.
type errReader struct {
	r   io.Reader
	err error
}

func (e *errReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err == io.EOF {
		return n, e.err
	}
	return n, err
}

// TestDecodeReaderError checks that the decoders return an error of the
// reader as it is.
func TestDecodeReaderError(t *testing.T) {
	var buf bytes.Buffer
	if err := Encode(&buf, image.NewGray(image.Rect(0, 0, 3, 3)), nil); err != nil {
		t.Fatal(err)
	}
	want := errors.New("reader error")
	for _, n := range []int{0, 1, 5, buf.Len()} {
		r := func() io.Reader { return &errReader{bytes.NewReader(buf.Bytes()[:n]), want} }
		if _, err := Decode(r()); err != want {
			t.Errorf("Decode after %d bytes: %v", n, err)
		}
		if _, err := DecodeAll(r()); err != want {
			t.Errorf("DecodeAll after %d bytes: %v", n, err)
		}
		if _, err := DecodeConfig(r()); n < buf.Len() && err != want {
			t.Errorf("DecodeConfig after %d bytes: %v", n, err)
		}
		if _, err := DecodeAllConfig(r()); n < buf.Len() && err != want {
			t.Errorf("DecodeAllConfig after %d bytes: %v", n, err)
		}
	}
}

// TestDecodeConfigReadsHeaders checks that DecodeConfig reads no more of
// a file than the headers need, besides what it reads at a time: the
// first part of a large file and of one whose ICC profile ends past it.
func TestDecodeConfigReadsHeaders(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7 % 251)
	}
	profile := bytes.Repeat([]byte("a profile of several kilobytes "), 300)
	for _, o := range []*Options{{Lossless: true}, {Lossless: true, ICCProfile: profile}} {
		var buf bytes.Buffer
		if err := Encode(&buf, m, o); err != nil {
			t.Fatal(err)
		}
		r := bytes.NewReader(buf.Bytes())
		c, err := DecodeConfig(r)
		if err != nil || c.Width != 300 || c.Height != 200 {
			t.Fatalf("DecodeConfig = %+v, %v", c, err)
		}
		read := buf.Len() - r.Len()
		if read >= buf.Len() || read > 2*(len(o.ICCProfile)+headerChunk) {
			t.Errorf("DecodeConfig read %d bytes of %d", read, buf.Len())
		}
	}
}

// declareSize returns a copy of the headers of codestream, a naked
// codestream of level 5 of 8 × 8 pixels, with its SizeHeader replaced by
// one of w × h pixels and no frame after them: a codestream of about a
// dozen bytes that declares an image of any size that a SizeHeader codes,
// for the reader to check against the level. The SizeHeader of 8 × 8 pixels
// that the encoder writes takes 9 bits after the signature, small set,
// a height of 8 in 5 bits and the ratio 1:1 in 3; the one of w × h codes
// both dimensions with sizeDist of internal/jxl, 1 + u(9), 1 + u(13),
// 1 + u(18) or 1 + u(30), with a ratio of 0 (Sneyers et al. 2025,
// Section 3.1.1).
func declareSize(tb testing.TB, codestream []byte, w, h uint32) []byte {
	tb.Helper()
	hd, err := jxl.ParseHeaders(codestream, 5)
	if err != nil {
		tb.Fatal(err)
	}
	if hd.Size.Width != 8 || hd.Size.Height != 8 {
		tb.Fatalf("ParseHeaders = %+v, want 8 × 8 pixels", hd.Size)
	}
	out := []byte(codestreamSignature)
	n := 0 // bits written after the signature
	put := func(bits int, v uint32) {
		for i := range bits {
			if n%8 == 0 {
				out = append(out, 0)
			}
			out[len(out)-1] |= byte(v>>i&1) << (n % 8)
			n++
		}
	}
	dimension := func(v uint32) {
		for k, bits := range []int{9, 13, 18, 30} {
			if v-1 < 1<<bits {
				put(2, uint32(k))
				put(bits, v-1)
				return
			}
		}
		tb.Fatalf("a SizeHeader cannot code %d", v)
	}
	put(1, 0) // small
	dimension(h)
	put(3, 0) // ratio
	dimension(w)
	for i := 8*(len(codestreamSignature)+1) + 1; i < 8*hd.Len; i++ {
		put(1, uint32(codestream[i/8]>>(i%8)))
	}
	return out
}

// TestDecodeConfigLargestImage checks that files of a few dozen bytes
// that declare the largest images of each level, which Decode would take
// tens of gigabytes to terabytes to decode, report their size through
// DecodeConfig without allocating for it, and that a larger image
// returns a FormatError for its size, so that the size DecodeConfig reports never
// exceeds the limits of the level.
func TestDecodeConfigLargestImage(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	m.Pix[3] = 0x80
	var src bytes.Buffer
	if err := Encode(&src, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		w, h  uint32
		level int
		ok    bool
	}{
		{"level 5, 2^18 × 2^10", 1 << 18, 1 << 10, 5, true},
		{"level 5, 2^10 × 2^18", 1 << 10, 1 << 18, 5, true},
		{"level 5, 2^14 × 2^14", 1 << 14, 1 << 14, 5, true},
		{"level 10, 2^30 × 2^10", 1 << 30, 1 << 10, 10, true},
		{"level 10, 2^20 × 2^20", 1 << 20, 1 << 20, 10, true},
		{"level 5, 2^18 + 1 × 1", 1<<18 + 1, 1, 5, false},
		{"level 5, 2^14 + 1 × 2^14", 1<<14 + 1, 1 << 14, 5, false},
		{"level 5, 2^30 × 2^10", 1 << 30, 1 << 10, 5, false},
		{"level 10, 2^30 × (2^10 + 1)", 1 << 30, 1<<10 + 1, 10, false},
		{"level 10, 2^20 + 1 × 2^20", 1<<20 + 1, 1 << 20, 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := declareSize(t, src.Bytes(), tc.w, tc.h)
			if tc.level == 10 {
				var buf bytes.Buffer
				if err := jxlcontainer.Write(&buf, data, &jxlcontainer.WriteOptions{Level: 10}); err != nil {
					t.Fatal(err)
				}
				data = buf.Bytes()
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := DecodeConfig(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			switch {
			case !tc.ok:
				if _, ok := err.(FormatError); !ok || !strings.Contains(err.Error(), "exceeds the limits of the level") {
					t.Errorf("DecodeConfig of %d × %d at level %d = %v, want a FormatError for the size", tc.w, tc.h, tc.level, err)
				}
				return
			case strconv.IntSize == 32:
				// Each image within the limits here has more samples
				// than Decode counts with an int of 32 bits, which
				// TestDecodeAddressSpace checks at the boundary.
				if err != errAddressSpace {
					t.Errorf("DecodeConfig of %d × %d at level %d = %v, want %v", tc.w, tc.h, tc.level, err, errAddressSpace)
				}
			case err != nil:
				t.Fatalf("DecodeConfig of %d bytes: %v", len(data), err)
			case c.Width != int(tc.w) || c.Height != int(tc.h) || c.ColorModel != color.NRGBAModel:
				t.Errorf("DecodeConfig = %dx%d %v, want %dx%d %v", c.Width, c.Height, c.ColorModel, tc.w, tc.h, color.NRGBAModel)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
				t.Errorf("DecodeConfig allocated %d bytes for a %d-byte file", n, len(data))
			}
		})
	}
}

// errAddressSpace is the UnsupportedError for an image of more samples
// than Decode counts, which only an int of 32 bits reaches within the
// limits of a level.
const errAddressSpace = UnsupportedError("image too large for the address space")

// TestDecodeAddressSpace checks that, where an int is 32 bits,
// DecodeConfig returns the UnsupportedError that Decode and DecodeAll
// return for an image of more samples than Decode counts, from the
// headers alone, so that the size it reports is one that Decode can
// decode. The limit is 2^28 − 1 samples, counting three colour channels
// and each extra channel, so an image of 2^13 × 2^13 pixels is within it
// in RGB and past it with alpha, and one of 2^13 × (2^13 − 1) pixels
// within it with alpha too. The files declare the size and hold no
// frame, so a Decode that went on past the headers would fail on them.
func TestDecodeAddressSpace(t *testing.T) {
	if strconv.IntSize != 32 {
		t.Skip("only an int of 32 bits reaches the sample limit of Decode")
	}
	rgb := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 3; i < len(rgb.Pix); i += 4 {
		rgb.Pix[i] = 0xff
	}
	alpha := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	alpha.Pix[3] = 0x80
	for _, tc := range []struct {
		name  string
		m     image.Image
		w, h  uint32
		level int
		ok    bool
	}{
		{"RGB, 2^13 × 2^13", rgb, 1 << 13, 1 << 13, 5, true},
		{"RGB, 2^14 × 2^13", rgb, 1 << 14, 1 << 13, 5, false},
		{"alpha, 2^13 × (2^13 − 1)", alpha, 1 << 13, 1<<13 - 1, 5, true},
		{"alpha, 2^13 × 2^13", alpha, 1 << 13, 1 << 13, 5, false},
		{"alpha, level 10, 2^30 × 2^10", alpha, 1 << 30, 1 << 10, 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var src bytes.Buffer
			if err := Encode(&src, tc.m, &Options{Lossless: true}); err != nil {
				t.Fatal(err)
			}
			data := declareSize(t, src.Bytes(), tc.w, tc.h)
			if tc.level == 10 {
				var buf bytes.Buffer
				if err := jxlcontainer.Write(&buf, data, &jxlcontainer.WriteOptions{Level: 10}); err != nil {
					t.Fatal(err)
				}
				data = buf.Bytes()
			}
			c, err := DecodeConfig(bytes.NewReader(data))
			if tc.ok {
				if err != nil || c.Width != int(tc.w) || c.Height != int(tc.h) {
					t.Errorf("DecodeConfig = %dx%d, %v, want %dx%d", c.Width, c.Height, err, tc.w, tc.h)
				}
				return
			}
			if err != errAddressSpace {
				t.Errorf("DecodeConfig returned %v, want %v", err, errAddressSpace)
			}
			if _, err := Decode(bytes.NewReader(data)); err != errAddressSpace {
				t.Errorf("Decode returned %v, want %v", err, errAddressSpace)
			}
			if _, err := DecodeAll(bytes.NewReader(data)); err != errAddressSpace {
				t.Errorf("DecodeAll returned %v, want %v", err, errAddressSpace)
			}
		})
	}
}

// TestDecodeAllMetadata checks the Exif and XMP that DecodeAll returns
// from the boxes of a file, and its errors for those it does not return.
func TestDecodeAllMetadata(t *testing.T) {
	var cs bytes.Buffer
	if err := Encode(&cs, image.NewGray(image.Rect(0, 0, 2, 2)), &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	codestream := cs.Bytes()
	box := func(typ string, data string) jxlcontainer.Box {
		return jxlcontainer.Box{Type: jxlcontainer.BoxType([]byte(typ)), Data: []byte(data)}
	}
	exif := "MM\x00*\x00\x00\x00\x08"
	for _, c := range []struct {
		name      string
		boxes     []jxlcontainer.Box
		exif, xmp string
		err       error
	}{
		{"none", nil, "", "", nil},
		{"exif-xmp", []jxlcontainer.Box{box("Exif", "\x00\x00\x00\x00"+exif), box("xml ", "<x/>")}, exif, "<x/>", nil},
		// The offset skips what comes before the TIFF header, such as
		// the identifier that JPEG puts before Exif.
		{"exif-offset", []jxlcontainer.Box{box("Exif", "\x00\x00\x00\x06Exif\x00\x00"+exif)}, exif, "", nil},
		{"first", []jxlcontainer.Box{box("xml ", "<a/>"), box("Exif", "\x00\x00\x00\x00II*\x00"), box("xml ", "<b/>"), box("Exif", "\x00\x00\x00\x00"+exif)}, "II*\x00", "<a/>", nil},
		{"empty", []jxlcontainer.Box{box("Exif", "\x00\x00\x00\x00"), box("xml ", "")}, "", "", nil},
		{"other-boxes", []jxlcontainer.Box{box("jumb", "x"), box("brob", "jumbxx"), box("abcd", "")}, "", "", nil},
		{"exif-short", []jxlcontainer.Box{box("Exif", "\x00\x00\x00")}, "", "", FormatError("'Exif' box too short for its offset")},
		{"exif-offset-past-end", []jxlcontainer.Box{box("Exif", "\x00\x00\x00\x05"+"abcd")}, "", "", FormatError("'Exif' box offset past its end")},
		{"exif-offset-to-end", []jxlcontainer.Box{box("Exif", "\x00\x00\x00\x04"+"abcd")}, "", "", nil},
		// Offsets that an int of 32 bits would turn negative.
		{"exif-offset-2^31", []jxlcontainer.Box{box("Exif", "\x80\x00\x00\x00"+"abcd")}, "", "", FormatError("'Exif' box offset past its end")},
		{"exif-offset-2^32-1", []jxlcontainer.Box{box("Exif", "\xff\xff\xff\xff"+"abcd")}, "", "", FormatError("'Exif' box offset past its end")},
		// Boxes compressed in 'brob' boxes are decompressed.
		{"brob-exif-xmp", []jxlcontainer.Box{box("brob", "Exif"+storedBrotli("\x00\x00\x00\x06Exif\x00\x00"+exif)), box("brob", "xml "+storedBrotli("<x/>"))}, exif, "<x/>", nil},
		{"brob-empty", []jxlcontainer.Box{box("brob", "Exif"+storedBrotli("\x00\x00\x00\x00")), box("brob", "xml "+storedBrotli(""))}, "", "", nil},
		{"brob-exif-short", []jxlcontainer.Box{box("brob", "Exif"+storedBrotli("\x00\x00\x00"))}, "", "", FormatError("'Exif' box too short for its offset")},
		{"brob-cut-short", []jxlcontainer.Box{box("brob", "Exif\x00")}, "", "", FormatError("Brotli stream of Exif cut short in its 'brob' box")},
		{"brob-invalid", []jxlcontainer.Box{box("brob", "xml \x11\x00")}, "", "", FormatError("Brotli stream of XMP in its 'brob' box: window size bit pattern 0010001")},
		{"brob-trailing", []jxlcontainer.Box{box("brob", "xml "+storedBrotli("<x/>")+"\x00")}, "", "", FormatError("Brotli stream of XMP in its 'brob' box: data after the end of the stream")},
		// Only the first box of a kind is read, compressed or not.
		{"brob-after", []jxlcontainer.Box{box("Exif", "\x00\x00\x00\x00"+exif), box("brob", "Exif\x00")}, exif, "", nil},
		{"brob-before", []jxlcontainer.Box{box("brob", "xml "+storedBrotli("<a/>")), box("xml ", "<b/>")}, "", "<a/>", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := jxlcontainer.Write(&buf, codestream, &jxlcontainer.WriteOptions{Boxes: c.boxes}); err != nil {
				t.Fatal(err)
			}
			a, err := DecodeAll(bytes.NewReader(buf.Bytes()))
			if err != c.err {
				t.Fatalf("DecodeAll: %v, want %v", err, c.err)
			}
			if _, derr := Decode(bytes.NewReader(buf.Bytes())); derr != nil {
				t.Errorf("Decode: %v", derr)
			}
			// DecodeAllConfig reads no box after the codestream.
			if _, cerr := DecodeAllConfig(bytes.NewReader(buf.Bytes())); cerr != nil {
				t.Errorf("DecodeAllConfig: %v", cerr)
			}
			if err != nil {
				return
			}
			if string(a.Exif) != c.exif || (a.Exif == nil) != (c.exif == "") || string(a.XMP) != c.xmp || (a.XMP == nil) != (c.xmp == "") {
				t.Errorf("Exif %q and XMP %q, want %q and %q", a.Exif, a.XMP, c.exif, c.xmp)
			}
		})
	}
}

// storedBrotli returns a Brotli stream of data in uncompressed
// meta-blocks, as the trivial compressor of RFC 7932, Section 11.1,
// writes it.
func storedBrotli(data string) string {
	if data == "" {
		return "\x06"
	}
	c := []byte{12}
	i := 0
	for ; i+65535 < len(data); i += 65536 {
		c = append(c, 248, 255, 15)
		c = append(c, data[i:i+65536]...)
	}
	if i < len(data) {
		r := len(data) - i - 1
		c = append(c, byte(r&31<<3), byte(r>>5), byte(8+r>>13))
		c = append(c, data[i:]...)
	}
	return string(append(c, 3))
}

// TestDecodeAllMetadataSize checks that DecodeAll returns an
// UnsupportedError for Exif or XMP of more than 16 MiB, in a box or
// decompressed from a 'brob' box, and the metadata of 16 MiB.
func TestDecodeAllMetadataSize(t *testing.T) {
	if testing.Short() {
		t.Skip("writes files of 16 MiB")
	}
	var cs bytes.Buffer
	if err := Encode(&cs, image.NewGray(image.Rect(0, 0, 2, 2)), &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte("\x00\x00\x00\x00MM\x00*"), make([]byte, maxMetadataSize-4)...)
	xmp := make([]byte, maxMetadataSize)
	brob := func(typ string, data []byte) jxlcontainer.Box {
		return jxlcontainer.Box{Type: jxlcontainer.TypeBrotli, Data: []byte(typ + storedBrotli(string(data)))}
	}
	for _, c := range []struct {
		name string
		box  jxlcontainer.Box
		err  error
	}{
		{"exif", jxlcontainer.Box{Type: jxlcontainer.TypeExif, Data: exif}, nil},
		{"exif-large", jxlcontainer.Box{Type: jxlcontainer.TypeExif, Data: append(exif, 0)}, UnsupportedError("Exif of 16777217 bytes, more than 16 MiB")},
		{"xmp", jxlcontainer.Box{Type: jxlcontainer.TypeXML, Data: xmp}, nil},
		{"xmp-large", jxlcontainer.Box{Type: jxlcontainer.TypeXML, Data: append(xmp, 0)}, UnsupportedError("XMP of 16777217 bytes, more than 16 MiB")},
		{"brob-exif", brob("Exif", exif), nil},
		{"brob-exif-large", brob("Exif", append(exif, 0)), UnsupportedError("Exif of more than 16 MiB in a 'brob' box")},
		{"brob-xmp", brob("xml ", xmp), nil},
		{"brob-xmp-large", brob("xml ", append(xmp, 0)), UnsupportedError("XMP of more than 16 MiB in a 'brob' box")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := jxlcontainer.Write(&buf, cs.Bytes(), &jxlcontainer.WriteOptions{Boxes: []jxlcontainer.Box{c.box}}); err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeAll(&buf); err != c.err {
				t.Errorf("DecodeAll: %v, want %v", err, c.err)
			}
		})
	}
}

// TestDecodeICCSize checks that the decoders return an UnsupportedError
// for an ICC profile of more than 16 MiB, and DecodeAll the profile of
// 16 MiB, which the encoder writes into the codestream.
func TestDecodeICCSize(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes ICC profiles of 16 MiB")
	}
	m := image.NewGray(image.Rect(0, 0, 2, 2))
	for _, n := range []int{maxMetadataSize, maxMetadataSize + 1} {
		profile := make([]byte, n)
		codestream, level, err := jxl.EncodeImageCodestream(m, profile, nil)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := jxlcontainer.Write(&buf, codestream, &jxlcontainer.WriteOptions{Level: level}); err != nil {
			t.Fatal(err)
		}
		a, err := DecodeAll(bytes.NewReader(buf.Bytes()))
		_, cerr := DecodeConfig(bytes.NewReader(buf.Bytes()))
		if n == maxMetadataSize {
			if err != nil || len(a.ICCProfile) != n || cerr != nil {
				t.Errorf("DecodeAll of a profile of %d bytes: %v, DecodeConfig: %v", n, err, cerr)
			}
			continue
		}
		want := "ICC profile of 16777217 bytes, more than 16777216"
		if err != UnsupportedError(want) || cerr != UnsupportedError(want) {
			t.Errorf("DecodeAll: %v, DecodeConfig: %v, want an UnsupportedError for the profile", err, cerr)
		}
	}
}

// TestRegister checks that image.Decode and image.DecodeConfig read a
// naked codestream and a file in the container format as "jxl".
func TestRegister(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 3, 2))
	for _, o := range []*Options{nil, {XMP: []byte("<x/>")}} {
		var buf bytes.Buffer
		if err := Encode(&buf, m, o); err != nil {
			t.Fatal(err)
		}
		if _, format, err := image.Decode(bytes.NewReader(buf.Bytes())); err != nil || format != "jxl" {
			t.Errorf("image.Decode: %q, %v", format, err)
		}
		if c, format, err := image.DecodeConfig(bytes.NewReader(buf.Bytes())); err != nil || format != "jxl" || c.Width != 3 {
			t.Errorf("image.DecodeConfig: %+v, %q, %v", c, format, err)
		}
		if prefix := buf.String()[:2]; o != nil != strings.HasPrefix(buf.String(), containerSignature) || o == nil && prefix != codestreamSignature {
			t.Errorf("file starts with %q", buf.Bytes()[:12])
		}
	}
}

// recompressed returns the JPEG XL file that RecompressJPEG writes of the
// JPEG file data.
func recompressed(tb testing.TB, data []byte) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := RecompressJPEG(&buf, bytes.NewReader(data)); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// TestReconstructJPEG reconstructs the JPEG files that image/jpeg writes
// of the corpus images, but for the greyscale ones, which RecompressJPEG
// does not recompress, and one with Exif and XMP, from the files that
// RecompressJPEG writes of them: ReconstructJPEG must write each JPEG
// file again byte for byte.
func TestReconstructJPEG(t *testing.T) {
	jpegs := map[string][]byte{"metadata": metadataJPEG(t)}
	for _, c := range testCorpus() {
		if c.Image.ColorModel() != color.GrayModel {
			jpegs[c.Name] = testJPEG(t, c.Image)
		}
	}
	for name, data := range jpegs {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := ReconstructJPEG(&buf, bytes.NewReader(recompressed(t, data))); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), data) {
				t.Fatalf("reconstructed %d bytes, not the %d of the JPEG file", buf.Len(), len(data))
			}
		})
	}
}

// metadataJPEG returns the JPEG file that image/jpeg writes of a corpus
// image, with an Exif of orientation 6 and an XMP in APP1 segments.
func metadataJPEG(tb testing.TB) []byte {
	tb.Helper()
	jpg := testJPEG(tb, corpusImage(tb, "odd-17x13"))
	return slices.Concat(jpg[:2],
		jpegSegment(0xe1, []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")),
		jpegSegment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta xmlns:x=\"adobe:ns:meta/\"/>")),
		jpg[2:])
}

// box returns a box of the container format of the given type and
// payload (Sneyers et al. 2025, Section 2.1.2).
func box(typ string, payload []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
	return append(append(b, typ...), payload...)
}

// splitFile returns the file in the container format that holds the
// codestream and the boxes of the file data, with the codestream split
// into two 'jxlp' boxes after its first k bytes and the 'jbrd' box
// between them, where cjxl --lossless_jpeg=1 puts it after the headers.
func splitFile(tb testing.TB, data []byte, k int) []byte {
	tb.Helper()
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
	if err != nil {
		tb.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		tb.Fatal(err)
	}
	var jbrd []byte
	var others [][]byte
	for _, b := range z.Boxes() {
		if b.Type == jxlcontainer.TypeJPEGReconstruction {
			jbrd = box(string(b.Type[:]), b.Data)
		} else {
			others = append(others, box(string(b.Type[:]), b.Data))
		}
	}
	file := slices.Concat([]byte(containerSignature), box("ftyp", []byte("jxl \x00\x00\x00\x00jxl ")))
	file = append(file, slices.Concat(others...)...)
	file = append(file, box("jxlp", append([]byte{0, 0, 0, 0}, cs[:k]...))...)
	file = append(file, jbrd...)
	return append(file, box("jxlp", append([]byte{0x80, 0, 0, 1}, cs[k:]...))...)
}

// TestReconstructJPEGBoxOrder reconstructs a JPEG file from a file whose
// 'jbrd' box lies between two 'jxlp' boxes: after the headers, where
// cjxl puts it, and after the start of the frame, where libjxl's decoder
// does not use it, which returns an UnsupportedError.
func TestReconstructJPEGBoxOrder(t *testing.T) {
	data := testJPEG(t, corpusImage(t, "odd-17x13"))
	file := recompressed(t, data)
	z, err := jxlcontainer.NewReader(bytes.NewReader(file), false)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	h, err := jxl.ParseHeaders(cs, z.Level())
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ReconstructJPEG(&buf, bytes.NewReader(splitFile(t, file, h.Len))); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), data) {
		t.Fatalf("reconstructed %d bytes, not the %d of the JPEG file", buf.Len(), len(data))
	}
	var w countWriter
	err = ReconstructJPEG(&w, bytes.NewReader(splitFile(t, file, h.Len+1)))
	if want := UnsupportedError("'jbrd' box after the start of the first frame"); err != want || w.written != 0 {
		t.Errorf("'jbrd' box after the start of the frame: %v, %d bytes written, want %v", err, w.written, want)
	}
}

// TestReconstructJPEGErrors checks the errors that ReconstructJPEG
// returns, without writing anything, for a file that is empty or ends
// early, one that is not a JPEG XL file, one without reconstruction data, naked or in
// the container format, and reconstruction data that are malformed.
func TestReconstructJPEGErrors(t *testing.T) {
	file := recompressed(t, testJPEG(t, corpusImage(t, "odd-17x13")))
	var encoded, contained bytes.Buffer
	if err := Encode(&encoded, corpusImage(t, "odd-17x13"), nil); err != nil {
		t.Fatal(err)
	}
	if err := Encode(&contained, corpusImage(t, "odd-17x13"), &Options{XMP: []byte("<x/>")}); err != nil {
		t.Fatal(err)
	}
	// The first fields of the reconstruction data, set to all ones,
	// declare more of them than the box holds.
	i := bytes.Index(file, []byte("jbrd"))
	if i < 0 {
		t.Fatal("no 'jbrd' box")
	}
	badJBRD := slices.Clone(file)
	badJBRD[i+4] = 0xff
	z, err := jxlcontainer.NewReader(bytes.NewReader(file), true)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	boxes := slices.DeleteFunc(z.Boxes(), func(b jxlcontainer.Box) bool { return b.Type == jxlcontainer.TypeJPEGReconstruction })
	var noJBRD bytes.Buffer
	if err := jxlcontainer.Write(&noJBRD, cs, &jxlcontainer.WriteOptions{Boxes: boxes}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		data []byte
		want func(error) bool
	}{
		{"empty", nil, func(err error) bool { return err == io.ErrUnexpectedEOF }},
		{"jpeg", testJPEG(t, corpusImage(t, "odd-17x13")), func(err error) bool { return errors.As(err, new(FormatError)) }},
		{"truncated", file[:len(file)-10], func(err error) bool { return err == io.ErrUnexpectedEOF }},
		{"naked", encoded.Bytes(), func(err error) bool { return err == UnsupportedError("JPEG XL file without JPEG reconstruction data") }},
		{"container", contained.Bytes(), func(err error) bool { return err == UnsupportedError("JPEG XL file without JPEG reconstruction data") }},
		{"removed", noJBRD.Bytes(), func(err error) bool { return err == UnsupportedError("JPEG XL file without JPEG reconstruction data") }},
		{"malformed", badJBRD, func(err error) bool { return errors.As(err, new(FormatError)) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			var w countWriter
			err := ReconstructJPEG(&w, bytes.NewReader(c.data))
			if !c.want(err) {
				t.Errorf("ReconstructJPEG: %v", err)
			}
			if w.written != 0 {
				t.Errorf("ReconstructJPEG wrote %d bytes with %v", w.written, err)
			}
		})
	}
}

// TestReconstructJPEGReadWriteError checks that ReconstructJPEG returns
// an error of the reader or of the writer as it is.
func TestReconstructJPEGReadWriteError(t *testing.T) {
	file := recompressed(t, testJPEG(t, corpusImage(t, "odd-17x13")))
	want := errors.New("reader error")
	if err := ReconstructJPEG(io.Discard, &errReader{r: bytes.NewReader(file), err: want}); err != want {
		t.Errorf("ReconstructJPEG with a reader error: %v", err)
	}
	want = errors.New("writer error")
	for _, n := range []int{0, 10} {
		if err := ReconstructJPEG(&countWriter{n: n, err: want}, bytes.NewReader(file)); err != want {
			t.Errorf("ReconstructJPEG with a writer error after %d bytes: %v", n, err)
		}
	}
}

// decodeAllConfigFiles returns files that Encode writes, lossy and
// lossless, of one group and of several, the codestreams of which
// DecodeAllConfig reads frame by frame.
func decodeAllConfigFiles(tb testing.TB) map[string][]byte {
	tb.Helper()
	small := image.NewNRGBA(image.Rect(0, 0, 13, 9))
	for i := range small.Pix {
		small.Pix[i] = uint8(i * 29)
	}
	large := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	for i := range large.Pix {
		large.Pix[i] = uint8(i * 7 % 251)
	}
	files := map[string][]byte{}
	for name, c := range map[string]struct {
		m image.Image
		o *Options
	}{
		"lossy":                    {small, nil},
		"lossless":                 {small, &Options{Lossless: true}},
		"lossy, several groups":    {large, nil},
		"lossless, several groups": {large, &Options{Lossless: true}},
	} {
		var buf bytes.Buffer
		if err := Encode(&buf, c.m, c.o); err != nil {
			tb.Fatal(err)
		}
		files[name] = buf.Bytes()
	}
	return files
}

// TestDecodeAllConfig checks that DecodeAllConfig reports what DecodeAll
// returns: the configuration of DecodeConfig, one frame and the pixels
// of the image, for naked codestreams, files in a container with
// metadata, and an image that the orientation turns.
func TestDecodeAllConfig(t *testing.T) {
	files := decodeAllConfigFiles(t)
	var buf bytes.Buffer
	if err := Encode(&buf, image.NewGray(image.Rect(0, 0, 7, 5)), &Options{Lossless: true, ICCProfile: []byte("profile"), Exif: []byte("II*\x00"), XMP: []byte("<x/>")}); err != nil {
		t.Fatal(err)
	}
	files["container"] = buf.Bytes()
	hd := baseHeaders(t, 3, 2)
	hd.Metadata.Orientation = 6
	files["orientation"] = modularFile(t, hd, [][]int32{{1, 2, 3, 4, 5, 6}, {7, 8, 9, 10, 11, 12}, {0, 0, 0, 0, 0, 0}, {255, 0, 255, 0, 255, 0}})
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			ac, err := DecodeAllConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			b := a.Frames[0].Image.Bounds()
			if ac.Config != a.Config || ac.Frames != len(a.Frames) || ac.FramePixels != b.Dx()*b.Dy() {
				t.Errorf("DecodeAllConfig = %+v, but DecodeAll returned %+v and %d frames of %v", ac, a.Config, len(a.Frames), b)
			}
		})
	}
}

// TestDecodeAllConfigTruncated checks that DecodeAllConfig returns
// io.ErrUnexpectedEOF for a codestream cut short in the header or the
// table of contents of its frame, or in its sections, which it skips
// without reading them, and reads the codestream whole.
func TestDecodeAllConfigTruncated(t *testing.T) {
	for name, data := range decodeAllConfigFiles(t) {
		h, err := jxl.ParseHeaders(data, 5)
		if err != nil {
			t.Fatal(err)
		}
		_, headerLen, sectionsLen, err := jxl.ParseFrameHeader(data[h.Len:], false, h, 5)
		if err != nil {
			t.Fatal(err)
		}
		tocEnd := h.Len + headerLen
		end := tocEnd + int(sectionsLen)
		if end != len(data) {
			t.Fatalf("%s: the frame ends at %d of %d bytes", name, end, len(data))
		}
		for _, c := range []struct {
			where      string
			start, end int
		}{
			{"frame header and table of contents", h.Len, tocEnd},
			{"sections", tocEnd, end},
		} {
			t.Run(name+", "+c.where, func(t *testing.T) {
				for n := c.start; n < c.end; n++ {
					if _, err := DecodeAllConfig(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
						t.Fatalf("cut at %d of %d bytes: %v", n, len(data), err)
					}
				}
			})
		}
		if _, err := DecodeAllConfig(bytes.NewReader(data)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestDecodeAllConfigAllocations checks that DecodeAllConfig allocates
// in proportion to the headers and the table of contents rather than to
// the sections it skips, which hold most of the bytes of a file of a
// large image. Under the race detector, which slows Encode, the image is
// smaller.
func TestDecodeAllConfigAllocations(t *testing.T) {
	w, h := 1000, 700
	if raceEnabled {
		w, h = 400, 300
	}
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7 % 251)
	}
	for _, o := range []*Options{nil, {Lossless: true}} {
		var buf bytes.Buffer
		if err := Encode(&buf, m, o); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		c, err := DecodeAllConfig(bytes.NewReader(buf.Bytes()))
		runtime.ReadMemStats(&after)
		if err != nil || c.FramePixels != w*h {
			t.Fatalf("DecodeAllConfig = %+v, %v", c, err)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
			t.Errorf("DecodeAllConfig allocated %d bytes for a %d-byte file", n, buf.Len())
		}
	}
}

// TestDecodeConfigsStopAtCodestream checks that DecodeConfig,
// DecodeAllConfig and DecodeHDRConfig read nothing of the boxes after the codestream of a
// container, even of a codestream shorter than what they read ahead of
// the headers: a large 'xml ' box after it is left unread, in a 'jxlc'
// box and in 'jxlp' boxes.
func TestDecodeConfigsStopAtCodestream(t *testing.T) {
	var cs bytes.Buffer
	if err := Encode(&cs, image.NewGray(image.Rect(0, 0, 3, 2)), &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	xml := bytes.Repeat([]byte("x"), 1<<16)
	trailing := append(binary.BigEndian.AppendUint32(nil, uint32(8+len(xml))), "xml "...)
	trailing = append(trailing, xml...)
	for _, part := range []int{0, 8} {
		var buf bytes.Buffer
		if err := jxlcontainer.Write(&buf, cs.Bytes(), &jxlcontainer.WriteOptions{PartSize: part}); err != nil {
			t.Fatal(err)
		}
		data := append(buf.Bytes(), trailing...)
		for name, decode := range map[string]func(io.Reader) error{
			"DecodeConfig": func(r io.Reader) error {
				_, err := DecodeConfig(r)
				return err
			},
			"DecodeAllConfig": func(r io.Reader) error {
				_, err := DecodeAllConfig(r)
				return err
			},
			"DecodeHDRConfig": func(r io.Reader) error {
				_, err := DecodeHDRConfig(r)
				return err
			},
		} {
			r := bytes.NewReader(data)
			if err := decode(r); err != nil {
				t.Fatalf("%s, parts of %d bytes: %v", name, part, err)
			}
			if r.Len() < len(trailing) {
				t.Errorf("%s, parts of %d bytes, read %d bytes of the %d after the codestream", name, part, len(trailing)-r.Len(), len(trailing))
			}
		}
	}
}

// floatAlphaCodestream returns the codestream that
// jxl.EncodeLossyImageCodestream writes of m, of 8-bit colour coded
// lossily and an alpha channel of 8 bits coded losslessly, and a copy of
// it whose headers declare the alpha channel of binary16 samples, so that
// its samples a, from 0 to 255, are the binary16 subnormals a · 2^−24.
// No encoder writes such an image, of integer colour and floating-point
// alpha, from a PNG, PAM or PFM file. m must need no more than level 5.
func floatAlphaCodestream(tb testing.TB, m image.Image) (codestream, float []byte) {
	tb.Helper()
	codestream, level, err := jxl.EncodeLossyImageCodestream(m, nil)
	if err != nil {
		tb.Fatal(err)
	}
	if level != 5 {
		tb.Fatalf("codestream of level %d", level)
	}
	float, err = jxl.RewriteHeaders(codestream, level, func(h *jxl.Headers) {
		h.Metadata.ExtraChannels[0].BitDepth = jxl.BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
		h.Metadata.Modular16BitBuffers = false
	})
	if err != nil {
		tb.Fatal(err)
	}
	return codestream, float
}

// TestDecodeHDRLossyFloatAlpha decodes with DecodeHDR an image of 8-bit
// colour coded lossily, with an alpha channel of binary16 samples, which
// it returns as a *FloatImage. The colour must be the floating-point
// samples that the VarDCT frame reconstructs, which jxl.DecodeFloat
// returns for the same frame with an 8-bit alpha channel: within half a
// step of 8 bits of the integers that jxl.Decode rounds them to, and not
// those integers divided by 255. The alpha must be the binary16 samples.
func TestDecodeHDRLossyFloatAlpha(t *testing.T) {
	src := odd17x13(t)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), src, b.Min, draw.Src)
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = uint8(i * 7)
	}
	codestream, float := floatAlphaCodestream(t, m)

	hdr, err := DecodeHDR(bytes.NewReader(float))
	if err != nil {
		t.Fatal(err)
	}
	f, ok := hdr.Pixels.(*FloatImage)
	if !ok {
		t.Fatalf("DecodeHDR returned a %T", hdr.Pixels)
	}
	if c, err := DecodeHDRConfig(bytes.NewReader(float)); err != nil || !c.Float {
		t.Errorf("DecodeHDRConfig = %+v, %v, want a FloatImage", c, err)
	}
	hd, err := jxl.ParseHeaders(codestream, 5)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := jxl.DecodeFloat(codestream, hd, 5)
	if err != nil {
		t.Fatal(err)
	}
	ints, err := jxl.Decode(codestream, hd, 5)
	if err != nil {
		t.Fatal(err)
	}
	unrounded := false
	for y := range h {
		for x := range w {
			i := y*w + x
			r, g, bl, a := f.FloatAt(x, y)
			for c, v := range [3]float32{r, g, bl} {
				if want := ref.Channels[c].Float[i]; math.Float32bits(v) != math.Float32bits(want) {
					t.Fatalf("(%d, %d) channel %d: %v, want %v", x, y, c, v, want)
				}
				k := ints.Channels[c].Int[i]
				if d := float64(min(max(v, 0), 1))*255 - float64(k); d < -0.5001 || d > 0.5001 {
					t.Fatalf("(%d, %d) channel %d: %v, %v steps from %d of jxl.Decode", x, y, c, v, d, k)
				}
				unrounded = unrounded || v != float32(k)*float32(1.0/255)
			}
			if want := float32(m.Pix[4*i+3]) * 0x1p-24; a != want {
				t.Fatalf("(%d, %d) alpha %v, want %v", x, y, a, want)
			}
		}
	}
	if !unrounded {
		t.Error("every colour sample is an integer divided by 255")
	}
}

// TestToFloatImage checks the FloatImage that toFloatImage makes of the
// channels that jxl.DecodeFloat returns, every one in floating point: of
// colour premultiplied by the alpha and not, of greyscale, with an alpha
// channel that is not the first extra channel, and turned by an
// orientation.
func TestToFloatImage(t *testing.T) {
	const w, h = 3, 2
	floats := func(off float32) []float32 {
		f := make([]float32, w*h)
		for i := range f {
			f[i] = off + float32(i)*0.75
		}
		return f
	}
	for _, tc := range []struct {
		name  string
		l     layout
		chans []jxl.Samples
		// want returns the samples of the pixel at index i of the image
		// before the orientation.
		want func(i int) [4]float32
	}{
		{
			name:  "RGB, alpha",
			l:     layout{width: w, height: h, orientation: 1, numColor: 3, alpha: 3, black: -1, colorBits: 32, alphaBits: 8},
			chans: []jxl.Samples{{Float: floats(0)}, {Float: floats(-1)}, {Float: floats(2)}, {Float: floats(0.25)}},
			want: func(i int) [4]float32 {
				return [4]float32{floats(0)[i], floats(-1)[i], floats(2)[i], floats(0.25)[i]}
			},
		},
		{
			name:  "grey, premultiplied alpha after another extra channel",
			l:     layout{width: w, height: h, orientation: 1, numColor: 1, alpha: 2, associated: true, black: -1, colorBits: 12, alphaBits: 16},
			chans: []jxl.Samples{{Float: floats(0.125)}, {Float: floats(3)}, {Float: floats(0.5)}},
			want: func(i int) [4]float32 {
				g := floats(0.125)[i]
				return [4]float32{g, g, g, floats(0.5)[i]}
			},
		},
		{
			name:  "grey, no alpha, turned",
			l:     layout{width: w, height: h, orientation: 6, numColor: 1, alpha: -1, black: -1, colorBits: 16},
			chans: []jxl.Samples{{Float: floats(-3)}},
			want: func(i int) [4]float32 {
				g := floats(-3)[i]
				return [4]float32{g, g, g, 1}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.l.float = true
			m := tc.l.toImage(&jxl.Image{Width: w, Height: h, Channels: tc.chans})
			f, ok := m.(*FloatImage)
			if !ok {
				t.Fatalf("toImage returned a %T", m)
			}
			if f.Premultiplied != (tc.l.alpha >= 0 && tc.l.associated) {
				t.Errorf("Premultiplied %t", f.Premultiplied)
			}
			if f.ColorModel() != tc.l.colorModel() {
				t.Errorf("ColorModel differs from that of the layout")
			}
			ow, oh := tc.l.orientedSize()
			if f.Rect != image.Rect(0, 0, ow, oh) {
				t.Fatalf("bounds %v", f.Rect)
			}
			for y := range oh {
				for x := range ow {
					sx, sy := orientSource(x, y, w, h, tc.l.orientation)
					r, g, b, a := f.FloatAt(x, y)
					if got, want := [4]float32{r, g, b, a}, tc.want(sy*w+sx); got != want {
						t.Errorf("(%d, %d) = %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}

// TestFrameDuration converts durations in ticks to time.Duration, rounded
// to the nearest nanosecond, up to the most that a time.Duration holds:
// 2^32 − 1 ticks of 2 s, but not of 3 s, nor of the 1024 s that the
// animation header codes at most.
func TestFrameDuration(t *testing.T) {
	tps := func(num, den uint32) *jxl.AnimationHeader {
		return &jxl.AnimationHeader{TicksPerSecondNumerator: num, TicksPerSecondDenominator: den}
	}
	for _, c := range []struct {
		ticks uint32
		a     *jxl.AnimationHeader
		want  time.Duration
		ok    bool
	}{
		{100, nil, 0, true},
		{0, tps(1000, 1), 0, true},
		{50, tps(1000, 1), 50 * time.Millisecond, true},
		{1, tps(30000, 1001), 33366667, true},
		{1, tps(3, 1), 333333333, true},
		{2, tps(3, 1), 666666667, true},
		{1, tps(1<<30, 1), 1, true},
		{1<<32 - 1, tps(1, 2), (1<<32 - 1) * 2 * time.Second, true},
		{1<<32 - 1, tps(1, 3), 0, false},
		{1<<32 - 1, tps(1, 1024), 0, false},
	} {
		got, err := frameDuration(c.ticks, c.a)
		if c.ok && (err != nil || got != c.want) || !c.ok && err == nil {
			t.Errorf("frameDuration(%d, %+v) = %v, %v; want %v", c.ticks, c.a, got, err, c.want)
		}
		if !c.ok && err != UnsupportedError(fmt.Sprintf("frame duration of %d ticks of %d/%d s, more than a time.Duration holds", c.ticks, c.a.TicksPerSecondDenominator, c.a.TicksPerSecondNumerator)) {
			t.Errorf("frameDuration(%d, %+v) returned %v", c.ticks, c.a, err)
		}
	}
}
