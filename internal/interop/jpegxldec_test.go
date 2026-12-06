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

//go:build interop

package interop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/jpegxl"
	"manael.org/x/image/png"
)

// jpegxlSamples returns the samples of the pixel at (x, y) of m, an image
// that jpegxl.Decode returns, as m's type holds them: red, green, blue
// and alpha, grey in each of the first three for a greyscale image, and
// their bit depth, 8 or 16.
func jpegxlSamples(tb testing.TB, m image.Image, x, y int) ([4]int32, uint32) {
	switch m := m.(type) {
	case *image.Gray:
		v := int32(m.GrayAt(x, y).Y)
		return [4]int32{v, v, v, 0xff}, 8
	case *image.Gray16:
		v := int32(m.Gray16At(x, y).Y)
		return [4]int32{v, v, v, 0xffff}, 16
	case *image.RGBA:
		c := m.RGBAAt(x, y)
		return [4]int32{int32(c.R), int32(c.G), int32(c.B), int32(c.A)}, 8
	case *image.NRGBA:
		c := m.NRGBAAt(x, y)
		return [4]int32{int32(c.R), int32(c.G), int32(c.B), int32(c.A)}, 8
	case *image.RGBA64:
		c := m.RGBA64At(x, y)
		return [4]int32{int32(c.R), int32(c.G), int32(c.B), int32(c.A)}, 16
	case *image.NRGBA64:
		c := m.NRGBA64At(x, y)
		return [4]int32{int32(c.R), int32(c.G), int32(c.B), int32(c.A)}, 16
	}
	tb.Fatalf("jpegxl.Decode returned an image of type %T", m)
	return [4]int32{}, 0
}

// checkJPEGXLDecode decodes data, a file of headers h whose colour and
// alpha channels are of 8 or 16 bits, with jpegxl.Decode, and compares
// the image with the samples that djxl decodes, oriented as djxl orients
// them: the colour within tolerance of djxl's samples rounded to the bit
// depth of the image, and alpha exactly. Colour multiplied by alpha is
// compared once clamped to the alpha, as jpegxl.Decode clamps it.
// DecodeConfig, DecodeAll and image.Decode must agree with Decode.
func checkJPEGXLDecode(t *testing.T, data []byte, h *jxl.Headers, tolerance int32) {
	t.Helper()
	m, err := jpegxl.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("jpegxl.Decode: %v", err)
	}
	c, err := jpegxl.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width != m.Bounds().Dx() || c.Height != m.Bounds().Dy() || c.ColorModel != m.ColorModel() {
		t.Errorf("jpegxl.DecodeConfig = %+v, %v, for an image %T of %v", c, err, m, m.Bounds())
	}
	if _, format, err := image.Decode(bytes.NewReader(data)); err != nil || format != "jxl" {
		t.Errorf("image.Decode: %q, %v", format, err)
	}

	compareJPEGXL(t, m, h, djxlNPY(t, data), tolerance)
}

// compareJPEGXL compares m, an image that jpegxl.Decode or
// jpegxl.DecodeAll returns of a file of headers h, with ref, the first
// frame of the samples that djxl decodes from it, as checkJPEGXLDecode
// compares them.
func compareJPEGXL(t *testing.T, m image.Image, h *jxl.Headers, ref *npyImage, tolerance int32) {
	t.Helper()
	b := m.Bounds()
	if ref.width != b.Dx() || ref.height != b.Dy() {
		t.Fatalf("djxl decoded %d×%d, jpegxl %v", ref.width, ref.height, b)
	}
	numColor := 3
	if h.Metadata.Color.ColorSpace == jxl.Gray {
		numColor = 1
	}
	alpha, associated := -1, false
	for i, e := range h.Metadata.ExtraChannels {
		if e.Type == jxl.Alpha {
			alpha, associated = numColor+i, e.AlphaAssociated
			break
		}
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			got, bits := jpegxlSamples(t, m, x, y)
			px := ref.pix[(y*ref.width+x)*ref.channels:]
			want := [4]int32{3: 1<<bits - 1}
			if alpha >= 0 {
				want[3] = jxlToInt(px[alpha], bits)
			}
			for k := range 3 {
				want[k] = jxlToInt(px[min(k, numColor-1)], bits)
				if associated {
					want[k] = min(want[k], want[3])
				}
			}
			for k := range 4 {
				tol := tolerance
				if k == 3 {
					tol = 0
				}
				if d := got[k] - want[k]; d < -tol || d > tol {
					t.Fatalf("pixel (%d, %d): %v, djxl %v", x, y, got, want)
				}
			}
		}
	}
}

// jpegxlLossyTolerance is the most that a colour sample that
// jpegxl.Decode returns of a lossy file may differ from djxl's: 10^-4 of
// the range, which the internal/jxl tests allow for the rounding of
// float32, and 1 for rounding each to an integer.
func jpegxlLossyTolerance(bits uint32) int32 {
	return int32(float64(int(1)<<bits-1)*1e-4) + 1
}

// TestJPEGXLDecodeCjxl encodes every corpus image, and 16-bit copies of
// those of at most 128 × 128 pixels, with cjxl losslessly, lossily as
// VarDCT and as lossy Modular, and in a container, and checks the image
// that jpegxl.Decode returns against djxl.
func TestJPEGXLDecodeCjxl(t *testing.T) {
	for _, c := range append(imagetest.Corpus(), jxlDeepImages()...) {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			in := inputPNG(t, c.Image)
			for _, opts := range [][]string{{"-d", "0"}, {"-d", "1"}, {"-d", "1", "-m", "1"}, {"-d", "2", "-e", "3", "--container=1"}} {
				data := cjxlEncode(t, t.TempDir(), in, opts...)
				p, err := parseJXL(data)
				if err != nil {
					t.Fatal(err)
				}
				tol := int32(0)
				if opts[1] != "0" {
					tol = jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample)
				}
				t.Run(fmt.Sprint(opts), func(t *testing.T) { checkJPEGXLDecode(t, data, p.headers, tol) })
			}
		})
	}
}

// jpegxlOriented returns a file of the samples that jpegxl.Encode codes
// losslessly from m, with the orientation o in its image header.
func jpegxlOriented(tb testing.TB, m image.Image, o uint32) ([]byte, *jxl.Headers) {
	tb.Helper()
	codestream, level, err := jxl.EncodeImageCodestream(m, nil, nil)
	if err != nil {
		tb.Fatal(err)
	}
	h, err := jxl.ParseHeaders(codestream, level)
	if err != nil {
		tb.Fatal(err)
	}
	img, err := jxl.Decode(codestream, h, level)
	if err != nil {
		tb.Fatal(err)
	}
	chans := make([]jxl.Channel, len(img.Channels))
	for i, s := range img.Channels {
		pix := make([]int32, len(s.Int))
		for j, v := range s.Int {
			pix[j] = int32(v)
		}
		chans[i] = jxl.Channel{Width: img.Width, Height: img.Height, Pix: pix}
	}
	h.Metadata.Orientation = o
	if codestream, _, err = jxl.EncodeModular(h, chans, nil); err != nil {
		tb.Fatal(err)
	}
	return codestream, h
}

// TestJPEGXLDecodeOrientation checks that jpegxl.Decode turns the image
// by each orientation of the image header as djxl turns it, for an odd
// size in greyscale and in colour with alpha.
func TestJPEGXLDecodeOrientation(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Name != "odd-17x13" && c.Name != "alpha-ramp" && c.Name != "gradient-gray-vertical" {
			continue
		}
		for o := uint32(1); o <= 8; o++ {
			t.Run(fmt.Sprintf("%s/%d", c.Name, o), func(t *testing.T) {
				data, h := jpegxlOriented(t, c.Image, o)
				checkJPEGXLDecode(t, data, h, 0)
			})
		}
	}
}

// jxlCMYKProfile returns the ICC profile of the conformance case
// cmyk_layers, a CMYK profile, which the codestream of its input.jxl
// embeds.
func jxlCMYKProfile(tb testing.TB) []byte {
	tb.Helper()
	p, err := parseJXL(readFile(tb, filepath.Join(jxlConformanceDir(tb), "testcases", "cmyk_layers", "input.jxl")))
	if err != nil {
		tb.Fatal(err)
	}
	if len(p.headers.ICC) < 20 || string(p.headers.ICC[16:20]) != "CMYK" {
		tb.Fatal("cmyk_layers embeds no CMYK profile")
	}
	return p.headers.ICC
}

// jxlCMYKHeaders returns the headers of a CMYK image of the given size and
// bit depth, for jxl.EncodeModular and jxl.EncodeLayers: an RGB image of
// the CMYK profile icc, whose colour channels are C, M and Y, with the
// extra channels extra and then a black channel of the bit depth.
func jxlCMYKHeaders(width, height int, bits uint32, icc []byte, extra ...jxl.ExtraChannelInfo) *jxl.Headers {
	black := jxl.ExtraChannelInfo{Type: jxl.Black, BitDepth: jxl.BitDepth{BitsPerSample: bits}, CFAChannel: 1}
	h := jxlEncodeHeaders(width, height, bits, false, false, append(slices.Clone(extra), black)...)
	h.Metadata.Color.WantICC = true
	h.ICC = icc
	return h
}

// pamImage is an image that djxl writes as a PAM file: its size, the
// largest sample, the tuple types, the colour first and then one for
// each extra channel, and the samples of every channel of each pixel, row
// by row.
type pamImage struct {
	width, height, depth, maxval int
	types                        []string
	pix                          []int32
}

// readPAM reads a PAM file of samples of one or two big-endian bytes, as
// libjxl's lib/extras/enc/pnm.cc writes it.
func readPAM(tb testing.TB, data []byte) *pamImage {
	tb.Helper()
	m := &pamImage{}
	rest, ok := bytes.CutPrefix(data, []byte("P7\n"))
	for ok {
		var line []byte
		if line, rest, ok = bytes.Cut(rest, []byte("\n")); !ok {
			break
		}
		key, value, _ := strings.Cut(string(line), " ")
		var err error
		switch key {
		case "WIDTH":
			m.width, err = strconv.Atoi(value)
		case "HEIGHT":
			m.height, err = strconv.Atoi(value)
		case "DEPTH":
			m.depth, err = strconv.Atoi(value)
		case "MAXVAL":
			m.maxval, err = strconv.Atoi(value)
		case "TUPLTYPE":
			m.types = append(m.types, value)
		case "ENDHDR":
			size := 1
			if m.maxval > 0xff {
				size = 2
			}
			n := m.width * m.height * m.depth
			if m.maxval < 1 || m.maxval > 0xffff || len(rest) != n*size {
				tb.Fatalf("PAM file of %d bytes of samples for %d×%d×%d up to %d", len(rest), m.width, m.height, m.depth, m.maxval)
			}
			m.pix = make([]int32, n)
			for i := range m.pix {
				if size == 1 {
					m.pix[i] = int32(rest[i])
				} else {
					m.pix[i] = int32(rest[2*i])<<8 | int32(rest[2*i+1])
				}
			}
			return m
		default:
			tb.Fatalf("PAM header line %q", line)
		}
		if err != nil {
			tb.Fatalf("PAM header line %q", line)
		}
	}
	tb.Fatal("not a PAM file")
	return nil
}

// djxlPAM decodes data with djxl to a PAM file of the samples at the bit
// depth of the image, and reads it.
func djxlPAM(tb testing.TB, data []byte) *pamImage {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	djxl.run(tb, dir, "--quiet", "in.jxl", "out.pam")
	return readPAM(tb, readFile(tb, filepath.Join(dir, "out.pam")))
}

// TestJPEGXLDecodeCMYK codes CMYK images, of the profile of the
// conformance case cmyk_layers and a black extra channel, with
// jxl.EncodeModular and jxl.EncodeLayers: of 8, 5 and 16 bits, of
// several groups, with another extra channel before the black one, in
// each orientation, and of two layers, the second cropped and added to
// the colour and replacing the black of the first. jpegxl.Decode must
// return an *image.CMYK of the colour and black samples that djxl writes
// to a PAM file, as djxl orients them, each scaled to 8 bits and
// inverted; DecodeConfig must report color.CMYKModel and DecodeAll return
// the same image and the profile.
func TestJPEGXLDecodeCMYK(t *testing.T) {
	icc := jxlCMYKProfile(t)
	depth := jxl.ExtraChannelInfo{Type: jxl.Depth, BitDepth: jxl.BitDepth{BitsPerSample: 8}, CFAChannel: 1}
	type testCase struct {
		name        string
		w, h        int
		bits        uint32
		extra       []jxl.ExtraChannelInfo
		orientation uint32
		opts        *jxl.ModularOptions
		layers      bool
	}
	cases := []testCase{
		{name: "8", w: 40, h: 30, bits: 8},
		{name: "5", w: 40, h: 30, bits: 5},
		{name: "16", w: 40, h: 30, bits: 16},
		{name: "groups", w: 300, h: 200, bits: 8, opts: &jxl.ModularOptions{GroupDim: 128}},
		{name: "depth-black", w: 40, h: 30, bits: 8, extra: []jxl.ExtraChannelInfo{depth}},
		{name: "layers", w: 40, h: 30, bits: 8, layers: true},
	}
	for o := uint32(2); o <= 8; o++ {
		cases = append(cases, testCase{name: fmt.Sprintf("orientation-%d", o), w: 17, h: 13, bits: 8, orientation: o})
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hd := jxlCMYKHeaders(tt.w, tt.h, tt.bits, icc, tt.extra...)
			hd.Metadata.Orientation = max(tt.orientation, 1)
			var data []byte
			if tt.layers {
				first := jxl.LayerHeader(hd)
				first.IsLast, first.SaveAsReference = false, 1
				second := jxl.LayerHeader(hd)
				second.CustomSizeOrOrigin = true
				second.X0, second.Y0, second.Width, second.Height = 5, 3, 20, 15
				second.Blending = jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 1}
				second.ExtraChannelBlending[0] = jxl.BlendingInfo{Source: 1}
				var err error
				data, _, err = jxl.EncodeLayers(hd, []jxl.Layer{
					{Header: first, Channels: jxlLayerSamples(hd, tt.w, tt.h, 1)},
					{Header: second, Channels: jxlLayerSamples(hd, 20, 15, 2)},
				})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				data = jxlEncodeFile(t, hd, jxlLayerSamples(hd, tt.w, tt.h, 1), tt.opts)
			}

			m, err := jpegxl.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("jpegxl.Decode: %v", err)
			}
			cm, ok := m.(*image.CMYK)
			if !ok {
				t.Fatalf("jpegxl.Decode returned %T, want *image.CMYK", m)
			}
			c, err := jpegxl.DecodeConfig(bytes.NewReader(data))
			if err != nil || c.ColorModel != color.CMYKModel || c.Width != cm.Rect.Dx() || c.Height != cm.Rect.Dy() {
				t.Errorf("jpegxl.DecodeConfig = %+v, %v, for an image of %v", c, err, cm.Rect)
			}
			a, err := jpegxl.DecodeAll(bytes.NewReader(data))
			if err != nil || len(a.Frames) != 1 || !bytes.Equal(a.Frames[0].Image.(*image.CMYK).Pix, cm.Pix) || !bytes.Equal(a.ICCProfile, icc) {
				t.Errorf("jpegxl.DecodeAll returned %v, which differs from jpegxl.Decode or the profile", err)
			}

			ref := djxlPAM(t, data)
			if ref.width != cm.Rect.Dx() || ref.height != cm.Rect.Dy() {
				t.Fatalf("djxl decoded %d×%d, jpegxl %v", ref.width, ref.height, cm.Rect)
			}
			if len(ref.types) == 0 || ref.types[0] != "RGB" || ref.depth != 3+len(ref.types)-1 {
				t.Fatalf("djxl wrote a PAM file of depth %d and tuple types %q", ref.depth, ref.types)
			}
			black := 2 + slices.Index(ref.types, "Black")
			if black < 3 {
				t.Fatalf("djxl wrote no black channel, but %q", ref.types)
			}
			scale := func(v int32) uint8 {
				return uint8(0xff - (int(v)*0xff*2+ref.maxval)/(2*ref.maxval))
			}
			for y := range ref.height {
				for x := range ref.width {
					px := ref.pix[(y*ref.width+x)*ref.depth:]
					want := color.CMYK{C: scale(px[0]), M: scale(px[1]), Y: scale(px[2]), K: scale(px[black])}
					if got := cm.CMYKAt(x, y); got != want {
						t.Fatalf("pixel (%d, %d): %v, djxl %v", x, y, got, want)
					}
				}
			}
		})
	}
}

// jxlSpotChannel returns the info of a spot colour channel of bits bits
// and of colour and solidity col, subsampled by 2^shift.
func jxlSpotChannel(bits uint32, shift uint32, col [4]float32) jxl.ExtraChannelInfo {
	return jxl.ExtraChannelInfo{Type: jxl.SpotColor, BitDepth: jxl.BitDepth{BitsPerSample: bits}, DimShift: shift, SpotColor: col, CFAChannel: 1}
}

// jxlSpotSamples returns the channels of a frame of w × h pixels of an
// image of headers hd, as jxlLayerSamples returns them, but for the extra
// channels of hd that are subsampled, of the size of the frame divided by
// their subsampling, rounded up, and of their bit depth.
func jxlSpotSamples(hd *jxl.Headers, w, h, seed int) []jxl.Channel {
	chans := jxlLayerSamples(hd, w, h, seed)
	numColor := len(chans) - len(hd.Metadata.ExtraChannels)
	for i, e := range hd.Metadata.ExtraChannels {
		step := 1 << e.DimShift
		cw, ch := (w+step-1)/step, (h+step-1)/step
		top := int32(1)<<e.BitDepth.BitsPerSample - 1
		pix := make([]int32, cw*ch)
		for j := range pix {
			x, y := j%cw, j/cw
			pix[j] = int32((x*(29+i*13)+y*(61+seed*5)+seed*31+i*17)*6151) % (top + 1)
		}
		chans[numColor+i] = jxl.Channel{Width: cw, Height: ch, Pix: pix}
	}
	return chans
}

// TestJPEGXLDecodeSpotColor codes images with spot colour channels, which
// djxl renders into the colour channels by default, and checks that
// jxl.Decode returns the samples that djxl decodes, of the colour with
// the spot colours rendered and of the spot colour channels, and that
// jpegxl.Decode returns the colour and alpha that djxl decodes. Lossless
// Modular frames, written by jxl.EncodeModular and jxl.EncodeLayers, must
// match exactly: of one and of several spot colours, of 8 and 16 bits,
// greyscale, with alpha, of colours and solidities outside 0 to 1,
// subsampled, of several groups, and of two layers, the second cropped
// and blended onto the first. Lossy XYB frames, which cjxl writes of a
// PAM file with spot colour channels, whose colours jxl.RewriteHeaders
// then sets, must match within the tolerance of lossy files: libjxl
// renders spot colours into their linear light, before the transfer
// function. So must the frames of a lossy animation that jpegxl.EncodeAll
// writes with alpha, whose alpha channel jxl.RewriteHeaders makes a spot
// colour channel: XYB frames kept in a reference slot after their colour
// transform or blended onto one, into which libjxl renders spot colours
// after the transfer function, once they are composited, as
// jxl.DecodeFrames and jpegxl.DecodeAll return them.
func TestJPEGXLDecodeSpotColor(t *testing.T) {
	type testCase struct {
		name   string
		w, h   int
		bits   uint32
		gray   bool
		alpha  bool
		spots  []jxl.ExtraChannelInfo
		opts   *jxl.ModularOptions
		layers bool
	}
	spot := func(col [4]float32) jxl.ExtraChannelInfo { return jxlSpotChannel(8, 0, col) }
	several := []jxl.ExtraChannelInfo{spot([4]float32{1, 0, 0.25, 1}), spot([4]float32{0, 0.75, 1, 0.5}), spot([4]float32{0.5, 0.5, 0, 1})}
	for _, tt := range []testCase{
		{name: "one", w: 40, h: 30, bits: 8, spots: []jxl.ExtraChannelInfo{spot([4]float32{0.25, 0.5, 1, 1})}},
		{name: "several", w: 40, h: 30, bits: 8, spots: several},
		{name: "several-alpha-16", w: 40, h: 30, bits: 16, alpha: true, spots: []jxl.ExtraChannelInfo{
			jxlSpotChannel(16, 0, [4]float32{1, 0, 0, 1}), jxlSpotChannel(16, 0, [4]float32{0, 1, 0.5, 0.5}),
		}},
		{name: "out-of-range", w: 40, h: 30, bits: 8, spots: []jxl.ExtraChannelInfo{spot([4]float32{2, -1, 0.25, 1.5}), spot([4]float32{0.5, 1.5, -0.5, -0.25})}},
		{name: "gray", w: 40, h: 30, bits: 8, gray: true, spots: []jxl.ExtraChannelInfo{spot([4]float32{0.75, 0, 0, 1}), spot([4]float32{0.25, 1, 1, 0.5})}},
		{name: "subsampled", w: 41, h: 29, bits: 8, spots: []jxl.ExtraChannelInfo{jxlSpotChannel(8, 1, [4]float32{1, 0.5, 0, 1}), jxlSpotChannel(8, 3, [4]float32{0, 0, 1, 0.75})}},
		{name: "groups", w: 300, h: 200, bits: 8, alpha: true, spots: several, opts: &jxl.ModularOptions{GroupDim: 128}},
		{name: "layers", w: 40, h: 30, bits: 8, alpha: true, spots: several, layers: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hd := jxlEncodeHeaders(tt.w, tt.h, tt.bits, tt.gray, tt.alpha, tt.spots...)
			var data []byte
			if tt.layers {
				first := jxl.LayerHeader(hd)
				first.IsLast, first.SaveAsReference = false, 1
				second := jxl.LayerHeader(hd)
				second.CustomSizeOrOrigin = true
				second.X0, second.Y0, second.Width, second.Height = 5, 3, 20, 15
				second.Blending = jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}
				for i := range second.ExtraChannelBlending {
					second.ExtraChannelBlending[i] = jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}
				}
				second.ExtraChannelBlending[2].Mode = jxl.BlendAdd
				var err error
				data, _, err = jxl.EncodeLayers(hd, []jxl.Layer{
					{Header: first, Channels: jxlSpotSamples(hd, tt.w, tt.h, 1)},
					{Header: second, Channels: jxlSpotSamples(hd, 20, 15, 2)},
				})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				data = jxlEncodeFile(t, hd, jxlSpotSamples(hd, tt.w, tt.h, 1), tt.opts)
			}
			p, img, err := decodeJXL(t, data)
			if err != nil {
				t.Fatal(err)
			}
			ref := djxlNPY(t, data)
			compareDjxl(t, ref, p.headers, img, 0)
			m, err := jpegxl.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("jpegxl.Decode: %v", err)
			}
			compareJPEGXL(t, m, p.headers, ref, 0)
		})
	}

	for _, spots := range [][][4]float32{
		{{1, 0.25, 0, 1}},
		{{1, 0.25, 0, 1}, {0, 0.5, 1, 0.75}, {0.25, 1, 0.5, 1}},
	} {
		t.Run(fmt.Sprintf("lossy-%d", len(spots)), func(t *testing.T) {
			t.Parallel()
			const w, h = 64, 48
			var pam bytes.Buffer
			fmt.Fprintf(&pam, "P7\nWIDTH %d\nHEIGHT %d\nDEPTH %d\nMAXVAL 255\nTUPLTYPE RGB\n", w, h, 3+len(spots))
			for range spots {
				pam.WriteString("TUPLTYPE SpotColor\n")
			}
			pam.WriteString("ENDHDR\n")
			for y := range h {
				for x := range w {
					pam.Write([]byte{uint8(x * 4), uint8(y * 5), uint8(x*y + 30)})
					for i := range spots {
						pam.WriteByte(uint8((x*(3+i) + y*(7-i)) * 2))
					}
				}
			}
			dir := t.TempDir()
			writeFile(t, dir, "in.pam", pam.Bytes())
			cjxl.run(t, dir, "--quiet", "in.pam", "out.jxl")
			p, err := parseJXL(readFile(t, filepath.Join(dir, "out.jxl")))
			if err != nil {
				t.Fatal(err)
			}
			if !p.headers.Metadata.XYBEncoded {
				t.Fatal("cjxl wrote an image that is not XYB encoded")
			}
			data, err := jxl.RewriteHeaders(p.codestream, p.level, func(h *jxl.Headers) {
				for i, col := range spots {
					h.Metadata.ExtraChannels[i].SpotColor = col
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			q, img, err := decodeJXL(t, data)
			if err != nil {
				t.Fatal(err)
			}
			ref := djxlNPY(t, data)
			compareLossy(t, ref, q.headers, img, jxlLossyTolerance)
			m, err := jpegxl.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("jpegxl.Decode: %v", err)
			}
			compareJPEGXL(t, m, q.headers, ref, jpegxlLossyTolerance(8))
		})
	}

	t.Run("lossy-animation", func(t *testing.T) {
		t.Parallel()
		const w, h = 40, 30
		a := &jpegxl.Animation{LoopCount: 0}
		for i := range 3 {
			m := image.NewNRGBA(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					c := color.NRGBA{uint8(x * 6), uint8(y * 8), uint8(x*y + 40), uint8(x*5 + y*3)}
					// Each frame after the first changes a rectangle.
					if i > 0 && x >= 4*i && x < 4*i+20 && y >= 3*i && y < 3*i+12 {
						c = color.NRGBA{uint8(200 - x*i), uint8(30 * i), uint8(y * 7), uint8(255 - x*4)}
					}
					m.SetNRGBA(x, y, c)
				}
			}
			a.Frames = append(a.Frames, jpegxl.Frame{Image: m, Duration: 100 * time.Millisecond})
		}
		var buf bytes.Buffer
		if err := jpegxl.EncodeAll(&buf, a, nil); err != nil {
			t.Fatal(err)
		}
		p, err := parseJXL(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if !p.headers.Metadata.XYBEncoded || len(p.headers.Metadata.ExtraChannels) != 1 || p.headers.Metadata.ExtraChannels[0].Type != jxl.Alpha {
			t.Fatal("jpegxl.EncodeAll wrote no XYB image with alpha")
		}
		if !slices.ContainsFunc(p.frames, func(f *jxl.Frame) bool { return f.Header.CustomSizeOrOrigin }) {
			t.Fatal("jpegxl.EncodeAll wrote no cropped frame")
		}
		data, err := jxl.RewriteHeaders(p.codestream, p.level, func(h *jxl.Headers) {
			e := &h.Metadata.ExtraChannels[0]
			e.Type, e.AlphaAssociated, e.SpotColor = jxl.SpotColor, false, [4]float32{1, 0.5, 0, 0.75}
		})
		if err != nil {
			t.Fatal(err)
		}
		q, err := parseJXL(data)
		if err != nil {
			t.Fatal(err)
		}
		var frames []*jxl.Image
		if err := jxl.DecodeFrames(q.codestream, q.headers, q.level, func(img *jxl.Image, _ uint32) error {
			frames = append(frames, img)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		ref := djxlNPY(t, data)
		got, err := jpegxl.DecodeAll(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if ref.frames != len(frames) || len(got.Frames) != len(frames) {
			t.Fatalf("djxl decoded %d frames, jxl.DecodeFrames %d and jpegxl.DecodeAll %d", ref.frames, len(frames), len(got.Frames))
		}
		for i, img := range frames {
			t.Run(fmt.Sprintf("frame-%d", i), func(t *testing.T) {
				compareLossy(t, ref.frame(i), q.headers, img, jxlLossyTolerance)
				compareJPEGXL(t, got.Frames[i].Image, q.headers, ref.frame(i), jpegxlLossyTolerance(8))
			})
		}
	})
}

// TestJPEGXLDecodeAllCjxl checks the metadata that jpegxl.DecodeAll
// returns of the files that cjxl writes: the Exif and XMP given to cjxl,
// in boxes it does not compress and in the 'brob' boxes it compresses
// them into by default; and the ICC profile that cjxl embeds, of a file
// that djxl decodes to the samples that jpegxl.Decode returns.
func TestJPEGXLDecodeAllCjxl(t *testing.T) {
	src := imagetest.Corpus()[1].Image // photo-rgba
	in := inputPNG(t, src)
	dir := t.TempDir()
	meta := jxlMetadata(t, dir)
	exif := readFile(t, filepath.Join(dir, "exif.bin"))
	xmp := readFile(t, filepath.Join(dir, "xmp.xml"))

	plain := cjxlEncode(t, dir, in, append([]string{"-d", "1", "--compress_boxes=0"}, meta...)...)
	a, err := jpegxl.DecodeAll(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Exif, exif) || !bytes.Equal(a.XMP, xmp) || a.ICCProfile != nil {
		t.Errorf("DecodeAll returned ICC %q, Exif %q and XMP %q, want Exif %q and XMP %q", a.ICCProfile, a.Exif, a.XMP, exif, xmp)
	}
	p, err := parseJXL(plain)
	if err != nil {
		t.Fatal(err)
	}
	checkJPEGXLDecode(t, plain, p.headers, jpegxlLossyTolerance(8))

	compressed := cjxlEncode(t, dir, in, append([]string{"-d", "1"}, meta...)...)
	if info := runJXLInfo(t, compressed); !slices.Contains(info.boxes, "brob") {
		t.Fatalf("cjxl wrote the boxes %q, without a 'brob' box", info.boxes)
	}
	if a, err = jpegxl.DecodeAll(bytes.NewReader(compressed)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Exif, exif) || !bytes.Equal(a.XMP, xmp) {
		t.Errorf("DecodeAll of Brotli-compressed boxes returned Exif %q and XMP %q, want %q and %q", a.Exif, a.XMP, exif, xmp)
	}

	// cjxl takes an ICC profile for a PPM file, but refuses the
	// greyscale profile of djxl for a PGM file, so only the colour
	// profile is checked here; TestJPEGXLEncodeMetadata checks the other.
	profile := jpegxlProfiles(t)["display-p3"]
	dir = t.TempDir()
	writeFile(t, dir, "profile.icc", profile)
	writeFile(t, dir, "in.ppm", ppm(src))
	cjxl.run(t, dir, "--quiet", "-d", "0", "-x", "icc_pathname=profile.icc", "in.ppm", "out.jxl")
	data := readFile(t, filepath.Join(dir, "out.jxl"))
	if a, err = jpegxl.DecodeAll(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.ICCProfile, profile) {
		t.Errorf("DecodeAll returned an ICC profile of %d bytes, want the %d bytes given to cjxl", len(a.ICCProfile), len(profile))
	}
	if p, err = parseJXL(data); err != nil {
		t.Fatal(err)
	}
	checkJPEGXLDecode(t, data, p.headers, 0)
}

// jxlAnimationInput returns the APNG file that png.EncodeAll writes of s,
// played without end: each frame at its offset on the canvas, of its
// duration, with its blending and disposal.
func jxlAnimationInput(tb testing.TB, s *imagetest.Sequence) []byte {
	tb.Helper()
	a := &png.Animation{Config: image.Config{Width: s.Width, Height: s.Height}, DefaultIsFrame: true}
	for _, f := range s.Frames {
		fr := png.Frame{Image: f.Image, DelayNum: uint16(f.DurationMS), DelayDen: 1000, Blend: png.BlendOver}
		if f.Overwrite {
			fr.Blend = png.BlendSource
		}
		if f.DisposeBackground {
			fr.Dispose = png.DisposalBackground
		}
		a.Frames = append(a.Frames, fr)
	}
	var buf bytes.Buffer
	if err := png.EncodeAll(&buf, a, nil); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// jxlinfoFrames returns the durations of the frames that a decoder that
// coalesces frames returns, from the lines that jxlinfo prints of the
// frames of a file, and its loop count: each frame that it prints as a
// Frame, which has a duration, and the last, which it may print as a
// Layer, of no duration. A duration is printed in milliseconds to a
// tenth.
func jxlinfoFrames(tb testing.TB, info jxlInfo) (durations []string, loops int) {
	tb.Helper()
	loops = -1
	var last string
	for _, line := range info.codestream {
		if n, ok := strings.CutPrefix(line, "Num loops: "); ok {
			loops, _ = strconv.Atoi(n)
		}
		if !strings.HasPrefix(line, "Frame: ") && !strings.HasPrefix(line, "Layer: ") {
			continue
		}
		_, d, ok := strings.Cut(line, ", duration: ")
		if !ok {
			tb.Fatalf("jxlinfo printed %q without a duration", line)
		}
		d, _, _ = strings.Cut(d, " ms")
		if strings.HasPrefix(line, "Frame: ") {
			durations = append(durations, d)
			last = ""
		} else {
			last = d
		}
	}
	if last != "" {
		durations = append(durations, last)
	}
	if loops < 0 {
		tb.Fatal("jxlinfo printed no loop count")
	}
	return durations, loops
}

// TestJPEGXLDecodeAllAnimationCjxl encodes every sequence of
// imagetest.Sequences with cjxl, from the APNG file that png.EncodeAll
// writes of it, with alpha, losslessly and lossily, played without end
// and three times, and decodes it with jpegxl.DecodeAll. cjxl 0.13 does
// not keep the loop count of an APNG file, so the animation header of
// the codestream that it writes is given the count with
// jxl.RewriteHeaders. Its frames must
// be those that djxl decodes, coalesced: those of a lossless file
// exactly, and those of a lossy one with the colour within the tolerance
// of jpegxlLossyTolerance and alpha exactly. Their durations and the loop
// count must be those that jxlinfo prints, and DecodeAllConfig must count
// the frames. jxl.Decode and jpegxl.Decode must return an UnsupportedError
// for a file of more than one frame.
func TestJPEGXLDecodeAllAnimationCjxl(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, c := range []struct {
			name  string
			opts  []string
			loops int
		}{
			{"lossless/loop-3", []string{"-d", "0"}, 3},
			{"lossless/loop-forever", []string{"-d", "0"}, 0},
			{"lossy/loop-3", []string{"-d", "1"}, 3},
			{"lossy/loop-forever", []string{"-d", "1"}, 0},
		} {
			t.Run(s.Name+"/"+c.name, func(t *testing.T) {
				data := cjxlEncode(t, t.TempDir(), jxlAnimationInput(t, &s), c.opts...)
				p, err := parseJXL(data)
				if err != nil {
					t.Fatal(err)
				}
				if p.headers.Metadata.Animation == nil {
					t.Fatal("cjxl wrote no animation")
				}
				if data, err = jxl.RewriteHeaders(p.codestream, p.level, func(h *jxl.Headers) {
					h.Metadata.Animation.NumLoops = uint32(c.loops)
				}); err != nil {
					t.Fatal(err)
				}
				if p, err = parseJXL(data); err != nil {
					t.Fatal(err)
				}
				a, err := jpegxl.DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				ref := djxlNPY(t, data)
				if len(a.Frames) != ref.frames {
					t.Fatalf("%d frames, djxl %d", len(a.Frames), ref.frames)
				}
				durations, loops := jxlinfoFrames(t, runJXLInfo(t, data))
				if a.LoopCount != loops || a.LoopCount != c.loops {
					t.Errorf("LoopCount %d, jxlinfo %d, given to cjxl %d", a.LoopCount, loops, c.loops)
				}
				var got []string
				for _, f := range a.Frames {
					got = append(got, fmt.Sprintf("%.1f", float64(f.Duration)/float64(time.Millisecond)))
				}
				if !slices.Equal(got, durations) {
					t.Errorf("durations %q ms, jxlinfo %q", got, durations)
				}
				ac, err := jpegxl.DecodeAllConfig(bytes.NewReader(data))
				if err != nil || ac.Config != a.Config || ac.Frames != len(a.Frames) || ac.FramePixels < ac.Frames*s.Width*s.Height {
					t.Errorf("DecodeAllConfig = %+v, %v, for %d frames of %+v", ac, err, len(a.Frames), a.Config)
				}
				tolerance := int32(0)
				if p.headers.Metadata.XYBEncoded {
					tolerance = jpegxlLossyTolerance(8)
				}
				for i, f := range a.Frames {
					t.Run(fmt.Sprintf("frame-%d", i), func(t *testing.T) {
						compareJPEGXL(t, f.Image, p.headers, ref.frame(i), tolerance)
					})
				}
				if len(a.Frames) > 1 {
					if _, err := jxl.Decode(p.codestream, p.headers, p.level); err != jxl.UnsupportedError("animation of more than one frame") {
						t.Errorf("jxl.Decode returned %v", err)
					}
				}
				if _, err := jpegxl.Decode(bytes.NewReader(data)); err != jpegxl.UnsupportedError("animation") {
					t.Errorf("jpegxl.Decode returned %v", err)
				}
			})
		}
	}
}

// ppm returns m as a binary PPM file of its 8-bit samples, a format for
// which cjxl takes an ICC profile.
func ppm(m image.Image) []byte {
	b := m.Bounds()
	out := fmt.Appendf(nil, "P6\n%d %d\n255\n", b.Dx(), b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
			out = append(out, c.R, c.G, c.B)
		}
	}
	return out
}

// jpegxlProfiles returns ICC profiles that djxl writes for the colour
// encodings that cjxl keeps from PNG files: Display P3, from the colour
// cases of TestJXLCjxlColor, and greyscale sRGB, from a greyscale PNG
// file.
func jpegxlProfiles(tb testing.TB) map[string][]byte {
	tb.Helper()
	profiles := map[string][]byte{}
	for _, cc := range jxlColorCases {
		if cc.name != "display-p3" {
			continue
		}
		var buf bytes.Buffer
		if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: imagetest.Corpus()[1].Image, Color: cc.color}, nil); err != nil {
			tb.Fatal(err)
		}
		profiles[cc.name] = djxlProfile(tb, cjxlEncode(tb, tb.TempDir(), buf.Bytes(), "-d", "1"))
	}
	profiles["gray"] = djxlProfile(tb, cjxlEncode(tb, tb.TempDir(), inputPNG(tb, imagetest.Corpus()[3].Image), "-d", "1"))
	return profiles
}

// djxlProfile returns the ICC profile that djxl writes for the colour
// encoding of data.
func djxlProfile(tb testing.TB, data []byte) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	djxl.run(tb, dir, "--quiet", "--icc_out=profile.icc", "in.jxl", "out.png")
	return readFile(tb, filepath.Join(dir, "profile.icc"))
}

// TestJPEGXLDecodeAllocations checks the allocations that the package
// documentation gives for jpegxl.Decode and jpegxl.DecodeAll on the files
// that cjxl and jpegxl.Encode write: at most 160 bytes for each pixel
// that jpegxl.DecodeAllConfig counts in FramePixels and 1 MiB besides
// twice the file, for every corpus image, the 16-bit copies of the small
// ones, and 16-bit copies of the photograph with and without alpha,
// lossy and lossless, with an LF frame, progressive and lossy Modular.
// FramePixels of one of those images is the image, or twice the image
// when repeated content is kept in a reference frame, which counts as
// well. It also checks still images of several frames, and the
// animations of the conformance suite and those that cjxl writes of
// the sequences of imagetest, lossless and lossy, which only
// jpegxl.DecodeAll decodes.
func TestJPEGXLDecodeAllocations(t *testing.T) {
	cases := append(imagetest.Corpus(), jxlDeepImages()...)
	photo := imagetest.Corpus()[0].Image
	b := photo.Bounds()
	for _, alpha := range []bool{false, true} {
		m := image.NewNRGBA64(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, _ := photo.At(x, y).RGBA()
				a := uint16(0xffff)
				if alpha {
					a = uint16(x*97 + y)
				}
				m.SetNRGBA64(x, y, color.NRGBA64{uint16(r) ^ uint16(x&0xff), uint16(g) ^ uint16(y&0xff), uint16(bl), a})
			}
		}
		cases = append(cases, imagetest.Case{Name: fmt.Sprintf("photo-16-alpha-%v", alpha), Image: m})
	}
	for _, c := range cases {
		in := inputPNG(t, c.Image)
		var files [][]byte
		for _, opts := range [][]string{{"-d", "1"}, {"-d", "0"}, {"-d", "1", "-p"}, {"-d", "1", "--progressive_dc=1"}, {"-d", "2", "-m", "1"}} {
			files = append(files, cjxlEncode(t, t.TempDir(), in, opts...))
		}
		for _, o := range []*jpegxl.Options{nil, {Lossless: true}} {
			var buf bytes.Buffer
			if err := jpegxl.Encode(&buf, c.Image, o); err != nil {
				t.Fatal(err)
			}
			files = append(files, buf.Bytes())
		}
		pixels := c.Image.Bounds().Dx() * c.Image.Bounds().Dy()
		for i, data := range files {
			name := fmt.Sprintf("%s, file %d", c.Name, i)
			// A reference frame is not displayed, and FramePixels counts
			// it at least as the size of the image, so a still image that
			// has one reports twice the image.
			if got := checkJPEGXLAllocations(t, name, data); got != pixels && got != 2*pixels {
				t.Errorf("%s: FramePixels %d, want %d or %d", name, got, pixels, 2*pixels)
			}
		}
	}

	// Files of several frames: those of the conformance suite, and those
	// that jxl.EncodeLayers writes of a frame much larger than the
	// image, and of many frames smaller than it, each of which counts the
	// image in FramePixels.
	dir := jxlConformanceDir(t)
	for _, name := range append(slices.Clone(jxlLayerConformance), jxlAnimationConformance...) {
		checkJPEGXLAllocations(t, name, readFile(t, filepath.Join(dir, "testcases", name, "input.jxl")))
	}
	for _, s := range imagetest.Sequences() {
		for _, d := range []string{"0", "1"} {
			checkJPEGXLAllocations(t, s.Name+" -d "+d, cjxlEncode(t, t.TempDir(), jxlAnimationInput(t, &s), "-d", d))
		}
	}
	hd := jxlEncodeHeaders(64, 48, 8, false, true)
	large := jxl.LayerHeader(hd)
	large.CustomSizeOrOrigin = true
	large.X0, large.Y0, large.Width, large.Height = -300, -200, 600, 400
	small := func(i int) jxl.Layer {
		f := jxl.LayerHeader(hd)
		f.CustomSizeOrOrigin = true
		f.X0, f.Y0, f.Width, f.Height = int32(i%7*8), int32(i%5*8), 8, 8
		f.Blending = jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}
		f.ExtraChannelBlending[0] = f.Blending
		f.IsLast, f.SaveAsReference = false, 1
		return jxl.Layer{Header: f, Channels: jxlLayerSamples(hd, 8, 8, i)}
	}
	var many []jxl.Layer
	for i := range 200 {
		many = append(many, small(i))
	}
	many[len(many)-1].Header.IsLast, many[len(many)-1].Header.SaveAsReference = true, 0
	for name, ls := range map[string][]jxl.Layer{
		"larger frame": {{Header: large, Channels: jxlLayerSamples(hd, 600, 400, 1)}},
		"many frames":  many,
	} {
		data, _, err := jxl.EncodeLayers(hd, ls)
		if err != nil {
			t.Fatal(err)
		}
		checkJPEGXLAllocations(t, name, data)
	}
}

// checkJPEGXLAllocations checks that jpegxl.Decode, jpegxl.DecodeAll and
// jpegxl.DecodeHDR allocate at most 160 bytes for each pixel that
// jpegxl.DecodeAllConfig counts in FramePixels of data, and 1 MiB besides
// twice the file, that jpegxl.DecodeHDRConfig counts as many, and returns
// FramePixels. Of an animation, which only jpegxl.DecodeAll decodes, it
// checks jpegxl.DecodeAll alone.
func checkJPEGXLAllocations(t *testing.T, name string, data []byte) int {
	t.Helper()
	ac, err := jpegxl.DecodeAllConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: jpegxl.DecodeAllConfig: %v", name, err)
	}
	_, err = jpegxl.DecodeConfig(bytes.NewReader(data))
	anim := err == jpegxl.UnsupportedError("animation")
	if !anim {
		hc, err := jpegxl.DecodeHDRConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: jpegxl.DecodeHDRConfig: %v", name, err)
		}
		if hc.FramePixels != ac.FramePixels {
			t.Errorf("%s: jpegxl.DecodeHDRConfig reports %d frame pixels, jpegxl.DecodeAllConfig %d", name, hc.FramePixels, ac.FramePixels)
		}
	}
	limit := 160*uint64(ac.FramePixels) + 1<<20 + 2*uint64(len(data))
	for fn, decode := range map[string]func(io.Reader) error{
		"jpegxl.Decode": func(r io.Reader) error {
			_, err := jpegxl.Decode(r)
			return err
		},
		"jpegxl.DecodeAll": func(r io.Reader) error {
			_, err := jpegxl.DecodeAll(r)
			return err
		},
		"jpegxl.DecodeHDR": func(r io.Reader) error {
			_, err := jpegxl.DecodeHDR(r)
			return err
		},
	} {
		if anim && fn != "jpegxl.DecodeAll" {
			continue
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := decode(bytes.NewReader(data))
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("%s: %s: %v", name, fn, err)
		}
		n := after.TotalAlloc - before.TotalAlloc
		if n > limit {
			t.Errorf("%s: %s allocated %d bytes, more than %d", name, fn, n, limit)
		}
		t.Logf("%s: %s: %.1f bytes for each of %d pixels", name, fn, float64(n)/float64(ac.FramePixels), ac.FramePixels)
	}
	return ac.FramePixels
}
