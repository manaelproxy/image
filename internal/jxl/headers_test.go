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
	"image"
	"io"
	"reflect"
	"strings"
	"testing"
)

// TestThumbnail parses the smallest header that Sneyers et al. 2025,
// Section 3, describes: a 120×80 image with every default.
func TestThumbnail(t *testing.T) {
	// small = 1, height / 8 - 1 = 9, ratio = 4 (3:2), then the all_default
	// bits of the ImageMetadata and of the CustomTransformData, and zero
	// padding: 11 bits after the signature.
	h, err := ParseHeaders([]byte{0xff, 0x0a, 0b0001_0011, 0b0000_0111, 0xaa}, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := &Headers{
		Size: Dimensions{Width: 120, Height: 80},
		Metadata: ImageMetadata{
			Orientation:         1,
			BitDepth:            BitDepth{BitsPerSample: 8},
			Modular16BitBuffers: true,
			XYBEncoded:          true,
			Color: ColorEncoding{
				ColorSpace:       RGB,
				WhitePoint:       D65,
				Primaries:        SRGBPrimaries,
				TransferFunction: SRGB,
				RenderingIntent:  Relative,
			},
			ToneMapping: ToneMapping{IntensityTarget: 255},
		},
		Len: 4,
	}
	if !reflect.DeepEqual(h, want) {
		t.Errorf("got %+v\nwant %+v", h, want)
	}
}

func TestSizeHeader(t *testing.T) {
	for _, c := range []struct {
		name string
		bits func(w *bitWriter)
		want Dimensions
	}{
		{"small with a ratio", func(w *bitWriter) { w.bool(true); w.u(5, 0); w.u(3, 1) }, Dimensions{8, 8}},
		{"small without a ratio", func(w *bitWriter) { w.bool(true); w.u(5, 31); w.u(3, 0); w.u(5, 1) }, Dimensions{16, 256}},
		{"9 bits", func(w *bitWriter) {
			w.bool(false)
			w.u(2, 0)
			w.u(9, 0)
			w.u(3, 0)
			w.u(2, 0)
			w.u(9, 511)
		}, Dimensions{512, 1}},
		{"13 bits", func(w *bitWriter) {
			w.bool(false)
			w.u(2, 1)
			w.u(13, 8191)
			w.u(3, 0)
			w.u(2, 1)
			w.u(13, 2)
		}, Dimensions{3, 8192}},
		{"18 bits", func(w *bitWriter) { w.bool(false); w.u(2, 2); w.u(18, 1<<18-1); w.u(3, 2) }, Dimensions{314572, 1 << 18}},
		{"30 bits", func(w *bitWriter) {
			w.bool(false)
			w.u(2, 3)
			w.u(30, 1<<30-1)
			w.u(3, 0)
			w.u(2, 3)
			w.u(30, 0)
		}, Dimensions{1, 1 << 30}},
		{"ratio 6:5 truncates", func(w *bitWriter) { w.bool(false); w.u(2, 0); w.u(9, 6); w.u(3, 2) }, Dimensions{8, 7}},
		{"ratio 4:3", func(w *bitWriter) { w.bool(false); w.u(2, 0); w.u(9, 2); w.u(3, 3) }, Dimensions{4, 3}},
		{"ratio 3:2", func(w *bitWriter) { w.bool(true); w.u(5, 1); w.u(3, 4) }, Dimensions{24, 16}},
		{"ratio 16:9", func(w *bitWriter) { w.bool(false); w.u(2, 1); w.u(13, 1079); w.u(3, 5) }, Dimensions{1920, 1080}},
		{"ratio 5:4", func(w *bitWriter) { w.bool(false); w.u(2, 1); w.u(13, 1023); w.u(3, 6) }, Dimensions{1280, 1024}},
		{"ratio 2:1", func(w *bitWriter) { w.bool(false); w.u(2, 3); w.u(30, 1<<30-1); w.u(3, 7) }, Dimensions{1 << 31, 1 << 30}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var w bitWriter
			c.bits(&w)
			r := newBitReader(w.b)
			if got := readSizeHeader(r); got != c.want || r.err != nil || r.pos != w.n {
				t.Errorf("got %v, err %v, %d bits; want %v in %d bits", got, r.err, r.pos, c.want, w.n)
			}
		})
	}
}

func TestPreviewHeader(t *testing.T) {
	for _, c := range []struct {
		name string
		bits func(w *bitWriter)
		want Dimensions
	}{
		{"div8 constants", func(w *bitWriter) { w.bool(true); w.u(2, 0); w.u(3, 0); w.u(2, 1) }, Dimensions{256, 128}},
		{"div8 largest", func(w *bitWriter) { w.bool(true); w.u(2, 3); w.u(9, 511); w.u(3, 7) }, Dimensions{8704, 4352}},
		{"div8 5 bits", func(w *bitWriter) {
			w.bool(true)
			w.u(2, 2)
			w.u(5, 0)
			w.u(3, 0)
			w.u(2, 2)
			w.u(5, 31)
		}, Dimensions{256, 8}},
		{"pixels", func(w *bitWriter) {
			w.bool(false)
			w.u(2, 0)
			w.u(6, 0)
			w.u(3, 0)
			w.u(2, 1)
			w.u(8, 0)
		}, Dimensions{65, 1}},
		{"pixels largest", func(w *bitWriter) {
			w.bool(false)
			w.u(2, 3)
			w.u(12, 4095)
			w.u(3, 0)
			w.u(2, 2)
			w.u(10, 1023)
		}, Dimensions{1344, 5440}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var w bitWriter
			c.bits(&w)
			r := newBitReader(w.b)
			if got := readPreviewHeader(r); got != c.want || r.err != nil || r.pos != w.n {
				t.Errorf("got %v, err %v, %d bits; want %v in %d bits", got, r.err, r.pos, c.want, w.n)
			}
		})
	}
}

func TestAnimationHeader(t *testing.T) {
	var w bitWriter
	w.u(2, 0)              // 100 ticks
	w.u(2, 1)              // per 1001 seconds
	w.u(2, 3)              // 32-bit loop count
	w.u(32, 0xdeadbeef)    //
	w.bool(true)           // timecodes
	w.u(2, 3)              // 1 + u(30)
	w.u(30, 1<<30-1)       //
	w.u(2, 3)              // 1 + u(10)
	w.u(10, 1023)          //
	w.u(2, 0)              // loop for ever
	w.bool(false)          //
	r := newBitReader(w.b) //
	for _, want := range []AnimationHeader{
		{100, 1001, 0xdeadbeef, true},
		{1 << 30, 1024, 0, false},
	} {
		if got := readAnimationHeader(r); got != want || r.err != nil {
			t.Errorf("got %+v, err %v; want %+v", got, r.err, want)
		}
	}
}

// rich returns headers that use every part of the syntax, within level 5.
func rich() *Headers {
	up2 := make([]float32, 15)
	for i := range up2 {
		up2[i] = float32(i)/8 - 1
	}
	up8 := make([]float32, 210)
	for i := range up8 {
		up8[i] = float32(i%7) - 3
	}
	return &Headers{
		Size: Dimensions{Width: 1000, Height: 750},
		Metadata: ImageMetadata{
			Orientation:   6,
			IntrinsicSize: &Dimensions{Width: 500, Height: 375},
			Preview:       &Dimensions{Width: 320, Height: 240},
			Animation:     &AnimationHeader{1000, 1, 3, true},
			BitDepth:      BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5},
			ExtraChannels: []ExtraChannelInfo{
				defaultExtraChannelInfo,
				{Type: Alpha, BitDepth: BitDepth{BitsPerSample: 10}, AlphaAssociated: true, CFAChannel: 1},
				{Type: SpotColor, BitDepth: defaultBitDepth, Name: "gold", SpotColor: [4]float32{1, 0.75, 0, 0.5}, CFAChannel: 1},
				{Type: CFA, BitDepth: BitDepth{BitsPerSample: 12}, DimShift: 1, Name: "ü", CFAChannel: 20},
			},
			Color: ColorEncoding{
				ColorSpace:       RGB,
				WhitePoint:       CustomWhitePoint,
				White:            Chromaticity{312700, 329000},
				Primaries:        CustomPrimaries,
				Red:              Chromaticity{640000, 330000},
				Green:            Chromaticity{300000, 600000},
				Blue:             Chromaticity{150000, -60000},
				HaveGamma:        true,
				Gamma:            4545455,
				TransferFunction: UnknownTransferFunction,
				RenderingIntent:  Perceptual,
			},
			ToneMapping: ToneMapping{IntensityTarget: 1000, MinNits: 0.5, LinearBelow: 100},
			Extensions:  0b1001,
		},
		Transform: CustomTransformData{Upsampling2: up2, Upsampling8: up8},
	}
}

// xyb returns headers of an XYB-encoded image with a custom inverse.
func xyb() *Headers {
	return &Headers{
		Size: Dimensions{Width: 3, Height: 5},
		Metadata: ImageMetadata{
			Orientation:         1,
			BitDepth:            defaultBitDepth,
			Modular16BitBuffers: true,
			ExtraChannels: []ExtraChannelInfo{
				{Type: Depth, BitDepth: BitDepth{BitsPerSample: 31}, DimShift: 3, CFAChannel: 1},
				{Type: Optional, BitDepth: BitDepth{FloatingPoint: true, BitsPerSample: 32, ExponentBits: 8}, CFAChannel: 1},
			},
			XYBEncoded: true,
			Color: ColorEncoding{
				ColorSpace:       XYB,
				WhitePoint:       D65,
				Primaries:        SRGBPrimaries,
				HaveGamma:        true,
				Gamma:            xybGamma,
				TransferFunction: UnknownTransferFunction,
				RenderingIntent:  Perceptual,
			},
			ToneMapping: defaultToneMapping,
		},
		Transform: CustomTransformData{
			OpsinInverse: &OpsinInverseMatrix{
				Matrix:      [3][3]float32{{1, 2, 3}, {4, 5, 6}, {7, 8, 9}},
				Biases:      [3]float32{-0.25, 0.5, 0.125},
				QuantBiases: [4]float32{1, 0, -1, 0.0009765625},
			},
			Upsampling4: make([]float32, 55),
		},
	}
}

// gray returns headers of a grey image with an HLG transfer function.
func gray() *Headers {
	h := xyb()
	h.Metadata.ExtraChannels = nil
	h.Metadata.XYBEncoded = false
	h.Metadata.Color = ColorEncoding{
		ColorSpace:       Gray,
		WhitePoint:       E,
		Primaries:        SRGBPrimaries,
		TransferFunction: HLG,
		RenderingIntent:  Absolute,
	}
	h.Transform = CustomTransformData{}
	return h
}

func TestRoundTrip(t *testing.T) {
	for name, h := range map[string]*Headers{"rich": rich(), "XYB": xyb(), "gray": gray()} {
		t.Run(name, func(t *testing.T) {
			in := encodeHeaders(h, 0xff, 0xff)
			got, err := ParseHeaders(in, 5)
			if err != nil {
				t.Fatal(err)
			}
			want := *h
			want.Len = len(in) - 2
			if !reflect.DeepEqual(got, &want) {
				t.Errorf("got  %+v\nwant %+v", got, &want)
			}
		})
	}
}

// TestTruncated checks that every proper prefix of valid headers returns
// io.ErrUnexpectedEOF.
func TestTruncated(t *testing.T) {
	for name, h := range map[string]*Headers{"rich": rich(), "XYB": xyb(), "gray": gray()} {
		in := encodeHeaders(h)
		for n := range len(in) {
			if _, err := ParseHeaders(in[:n], 5); err != io.ErrUnexpectedEOF {
				t.Errorf("%s: %d of %d bytes: err %v", name, n, len(in), err)
			}
		}
	}
}

func TestLevels(t *testing.T) {
	channels := func(n int) func(h *Headers) {
		return func(h *Headers) {
			h.Metadata.ExtraChannels = make([]ExtraChannelInfo, n)
			for i := range h.Metadata.ExtraChannels {
				h.Metadata.ExtraChannels[i] = defaultExtraChannelInfo
			}
		}
	}
	size := func(w, h uint32) func(*Headers) {
		return func(hd *Headers) { hd.Size = Dimensions{w, h} }
	}
	for _, c := range []struct {
		name          string
		mutate        func(*Headers)
		level5, lvl10 bool // whether each level accepts it
	}{
		{"2^18 wide", size(1<<18, 1), true, true},
		{"2^18 + 1 wide", size(1<<18+1, 1), false, true},
		{"2^18 + 1 high", size(1, 1<<18+1), false, true},
		{"2^28 pixels", size(1<<14, 1<<14), true, true},
		{"2^28 + 2^14 pixels", size(1<<14+1, 1<<14), false, true},
		{"2^30 high", size(1, 1<<30), false, true},
		{"2^40 pixels", size(1<<20, 1<<20), false, true},
		{"2^30 × 2^11", size(1<<30, 1<<11), false, false},
		{"2^31 wide by ratio", size(1<<31, 1<<30), false, false},
		{"4 extra channels", channels(4), true, true},
		{"5 extra channels", channels(5), false, true},
		{"256 extra channels", channels(256), false, true},
		{"257 extra channels", channels(257), false, false},
		{"4096 extra channels", channels(4096), false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := gray()
			c.mutate(h)
			in := encodeHeaders(h)
			for _, l := range []struct {
				level int
				ok    bool
			}{{5, c.level5}, {10, c.lvl10}} {
				_, err := ParseHeaders(in, l.level)
				var fe FormatError
				if l.ok && err != nil || !l.ok && !errors.As(err, &fe) {
					t.Errorf("level %d: err %v", l.level, err)
				}
			}
		})
	}
}

func TestInvalid(t *testing.T) {
	var (
		format      FormatError
		unsupported UnsupportedError
	)
	for _, c := range []struct {
		name   string
		mutate func(*Headers)
		want   any
	}{
		{"integer of 32 bits", func(h *Headers) { h.Metadata.BitDepth = BitDepth{BitsPerSample: 32} }, &format},
		{"integer of 64 bits", func(h *Headers) { h.Metadata.BitDepth = BitDepth{BitsPerSample: 64} }, &format},
		{"1 exponent bit", func(h *Headers) { h.Metadata.BitDepth = BitDepth{true, 16, 1} }, &format},
		{"9 exponent bits", func(h *Headers) { h.Metadata.BitDepth = BitDepth{true, 32, 9} }, &format},
		{"1 mantissa bit", func(h *Headers) { h.Metadata.BitDepth = BitDepth{true, 10, 8} }, &format},
		{"24 mantissa bits", func(h *Headers) { h.Metadata.BitDepth = BitDepth{true, 32, 7} }, &format},
		{"extra channel of 32 bits", func(h *Headers) { h.Metadata.ExtraChannels[1].BitDepth.BitsPerSample = 32 }, &format},
		{"reserved extra channel", func(h *Headers) { h.Metadata.ExtraChannels[1].Type = 7 }, &format},
		{"extra channel type 17", func(h *Headers) { h.Metadata.ExtraChannels[1].Type = 17 }, &format},
		{"NonOptional extra channel", func(h *Headers) { h.Metadata.ExtraChannels[1].Type = NonOptional }, &unsupported},
		{"dim_shift 4", func(h *Headers) { h.Metadata.ExtraChannels[1].DimShift = 4 }, &format},
		{"unknown colour space", func(h *Headers) { h.Metadata.Color.ColorSpace = UnknownColorSpace }, &format},
		{"colour space 4", func(h *Headers) { h.Metadata.Color.ColorSpace = 4 }, &format},
		{"white point 3", func(h *Headers) { h.Metadata.Color.WhitePoint = 3 }, &format},
		{"primaries 12", func(h *Headers) { h.Metadata.Color.Primaries = 12 }, &format},
		{"transfer function 3", func(h *Headers) {
			h.Metadata.Color.HaveGamma = false
			h.Metadata.Color.TransferFunction = 3
		}, &format},
		{"rendering intent 4", func(h *Headers) { h.Metadata.Color.RenderingIntent = 4 }, &format},
		{"unknown transfer function", func(h *Headers) {
			h.Metadata.Color.HaveGamma = false
			h.Metadata.Color.TransferFunction = UnknownTransferFunction
		}, &format},
		{"gamma of 0", func(h *Headers) { h.Metadata.Color.Gamma = 0 }, &format},
		{"gamma below 1/8192", func(h *Headers) { h.Metadata.Color.Gamma = 1220 }, &format},
		{"gamma above 1", func(h *Headers) { h.Metadata.Color.Gamma = gammaMul + 1 }, &format},
		{"white y of 0", func(h *Headers) { h.Metadata.Color.White.Y = 0 }, &format},
		{"white x below 0", func(h *Headers) { h.Metadata.Color.White.X = -1 }, &format},
		{"white y above 1", func(h *Headers) { h.Metadata.Color.White.Y = 1_000_001 }, &format},
		{"primaries on a line", func(h *Headers) { h.Metadata.Color.Blue = Chromaticity{470000, 465000} }, &format},
		{"intensity target 0", func(h *Headers) { h.Metadata.ToneMapping.IntensityTarget = 0 }, &format},
		{"negative intensity target", func(h *Headers) { h.Metadata.ToneMapping.IntensityTarget = -1 }, &format},
		{"min_nits above the target", func(h *Headers) { h.Metadata.ToneMapping.MinNits = 1024 }, &format},
		{"negative min_nits", func(h *Headers) { h.Metadata.ToneMapping.MinNits = -1 }, &format},
		{"negative linear_below", func(h *Headers) { h.Metadata.ToneMapping.LinearBelow = -1 }, &format},
		{"relative linear_below above 1", func(h *Headers) { h.Metadata.ToneMapping.RelativeToMaxDisplay = true }, &format},
		{"XYB with a relative intent", func(h *Headers) {
			*h = *xyb()
			h.Metadata.Color.RenderingIntent = Relative
		}, &format},
		{"long NonOptional name", func(h *Headers) {
			e := &h.Metadata.ExtraChannels[1]
			e.Type = NonOptional
			e.Name = strings.Repeat("n", 1071)
		}, &unsupported},
		{"level 7", nil, &unsupported},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := rich()
			level := 5
			if c.mutate != nil {
				c.mutate(h)
			} else {
				level = 7
			}
			_, err := ParseHeaders(encodeHeaders(h), level)
			if !errors.As(err, c.want) {
				t.Errorf("err %v, want %T", err, c.want)
			}
		})
	}
}

// TestInvalidBits covers what the test encoder cannot write.
func TestInvalidBits(t *testing.T) {
	// head writes an 8×8 SizeHeader and the start of an ImageMetadata
	// with extra fields, up to the tone mapping, for an RGB image.
	head := func(w *bitWriter) {
		w.bool(true)
		w.u(5, 0)
		w.u(3, 1)
		w.bool(false) // all_default
		w.bool(true)  // extra_fields
		w.u(3, 0)     // orientation
		w.bool(false) // intrinsic size
		w.bool(false) // preview
		w.bool(false) // animation
		w.bitDepth(defaultBitDepth)
		w.bool(true)  // 16-bit buffers
		w.u(2, 0)     // no extra channels
		w.bool(false) // XYB
		w.color(defaultColorEncoding)
	}
	for _, c := range []struct {
		name string
		bits func(w *bitWriter)
		want error
	}{
		{"F16 infinity", func(w *bitWriter) {
			head(w)
			w.bool(false)
			w.u(16, 0x7c00)
		}, FormatError("F16 infinity or NaN")},
		{"extension lengths overflow", func(w *bitWriter) {
			head(w)
			w.toneMapping(defaultToneMapping)
			w.u64(0b11)
			w.u64(1 << 63)
			w.u64(1 << 63)
		}, FormatError("extension lengths overflow")},
		{"extension past the end", func(w *bitWriter) {
			head(w)
			w.toneMapping(defaultToneMapping)
			w.u64(1)
			w.u64(1 << 40)
		}, io.ErrUnexpectedEOF},
		{"name past the end", func(w *bitWriter) {
			w.size(Dimensions{8, 8})
			w.bool(false)
			w.bool(false)
			w.bitDepth(defaultBitDepth)
			w.bool(true)
			w.u(2, 1) // one extra channel
			w.bool(false)
			w.enum(uint32(Depth))
			w.bitDepth(defaultBitDepth)
			w.u(2, 0)
			w.u(2, 3)
			w.u(10, 1023) // a name of 1071 bytes
			w.u(8, 'a')
		}, io.ErrUnexpectedEOF},
		{"non-zero padding", func(w *bitWriter) {
			w.size(Dimensions{8, 8})
			w.bool(true)
			w.bool(true)
			w.u(1, 1)
		}, FormatError("non-zero padding bits")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var w bitWriter
			c.bits(&w)
			if _, err := ParseHeaders(w.codestream(), 5); err != c.want {
				t.Errorf("err %v, want %v", err, c.want)
			}
		})
	}
}

func TestSignature(t *testing.T) {
	for _, c := range []struct {
		in   []byte
		want error
	}{
		{nil, io.ErrUnexpectedEOF},
		{[]byte{0xff}, io.ErrUnexpectedEOF},
		{[]byte{0xff, 0x0a}, io.ErrUnexpectedEOF},
		{[]byte{0x0a}, FormatError("missing codestream signature")},
		{[]byte{0xff, 0x0b, 0}, FormatError("missing codestream signature")},
		{[]byte{0, 0, 0, 0x0c, 'J', 'X', 'L', ' '}, FormatError("missing codestream signature")},
	} {
		if _, err := ParseHeaders(c.in, 5); err != c.want {
			t.Errorf("ParseHeaders(% x): err %v, want %v", c.in, err, c.want)
		}
	}
}

// TestParseHeadersMaxICC checks that ParseHeadersMaxICC reads an embedded
// ICC profile of at most the bound it is given, as ParseHeaders reads it,
// and returns an UnsupportedError for a larger one: of a stream too short
// for its sizes to be checked as they are decoded, and of one whose sizes
// are checked once its first bytes are.
func TestParseHeadersMaxICC(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 3, 2))
	for _, n := range []int{11, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			profile := make([]byte, n)
			for i := range profile {
				profile[i] = byte(i * 7)
			}
			codestream, level, err := EncodeImageCodestream(m, profile, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, max := range []int{n, n + 1, 1 << 30} {
				h, err := ParseHeadersMaxICC(codestream, level, max)
				if err != nil || !bytes.Equal(h.ICC, profile) {
					t.Errorf("ParseHeadersMaxICC(%d) = %d bytes, %v; want the %d bytes of the profile", max, len(h.ICC), err, n)
				}
			}
			for _, max := range []int{n - 1, 0, -1} {
				var ue UnsupportedError
				if _, err := ParseHeadersMaxICC(codestream, level, max); !errors.As(err, &ue) {
					t.Errorf("ParseHeadersMaxICC(%d) = %v, want an UnsupportedError", max, err)
				}
			}
			if h, err := ParseHeaders(codestream, level); err != nil || !bytes.Equal(h.ICC, profile) {
				t.Errorf("ParseHeaders = %v", err)
			}
		})
	}
}
