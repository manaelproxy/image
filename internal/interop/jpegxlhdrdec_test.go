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
	"image/draw"
	"math"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
	"manael.org/x/image/jpegxl"
	"manael.org/x/image/png"
)

// checkJPEGXLDecodeHDR decodes data, a file of headers h, with
// jpegxl.DecodeHDR, and compares the image with the floating-point
// samples that djxl decodes: those of a *jpegxl.FloatImage as they are,
// the colour within tolerance, as a fraction of the range, and the alpha
// exactly, and those of the types of image/color rounded as
// checkJPEGXLDecode rounds them, the colour within the tolerance of
// jpegxlLossyTolerance unless tolerance is 0. DecodeHDRConfig must agree
// with DecodeHDR, and HDRImage.Color with the colour encoding and tone
// mapping that jxlinfo prints. It returns the image.
func checkJPEGXLDecodeHDR(t *testing.T, data []byte, h *jxl.Headers, tolerance float64) *jpegxl.HDRImage {
	t.Helper()
	m, err := jpegxl.DecodeHDR(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("jpegxl.DecodeHDR: %v", err)
	}
	px := m.Pixels
	f, float := px.(*jpegxl.FloatImage)
	b := px.Bounds()
	c, err := jpegxl.DecodeHDRConfig(bytes.NewReader(data))
	if err != nil || c.Width != b.Dx() || c.Height != b.Dy() || c.ColorModel != px.ColorModel() || c.Float != float || !reflect.DeepEqual(c.Color, m.Color) {
		t.Errorf("jpegxl.DecodeHDRConfig = %+v, %v, for an image %T of %v and %+v", c, err, px, b, m.Color)
	}
	info := runJXLInfo(t, data)
	for _, line := range describeJPEGXLColor(&m.Color) {
		if !slices.Contains(info.codestream, line) {
			t.Errorf("jxlinfo printed no line %q for %+v:\n%s", line, m.Color, strings.Join(info.codestream, "\n"))
		}
	}
	if !float {
		var tol int32
		if tolerance != 0 {
			tol = jpegxlLossyTolerance(h.Metadata.BitDepth.BitsPerSample)
		}
		checkHDRIntegers(t, data, h, px, tol)
		return m
	}

	ref := djxlNPY(t, data)
	if ref.width != b.Dx() || ref.height != b.Dy() {
		t.Fatalf("djxl decoded %d×%d, jpegxl.DecodeHDR %v", ref.width, ref.height, b)
	}
	numColor := 3
	if h.Metadata.Color.ColorSpace == jxl.Gray {
		numColor = 1
	}
	alpha := -1
	for i, e := range h.Metadata.ExtraChannels {
		if e.Type == jxl.Alpha {
			alpha = numColor + i
			break
		}
	}
	var worst float64
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl, a := f.FloatAt(x, y)
			px := ref.pix[(y*ref.width+x)*ref.channels:]
			want := [4]float32{3: 1}
			for k := range 3 {
				want[k] = px[min(k, numColor-1)]
			}
			if alpha >= 0 {
				want[3] = px[alpha]
			}
			for k, v := range [4]float32{r, g, bl, a} {
				d := math.Abs(float64(v) - float64(want[k]))
				if k == 3 && math.Float32bits(v) != math.Float32bits(want[k]) || d > tolerance || d != d {
					t.Fatalf("pixel (%d, %d): %v, djxl %v", x, y, [4]float32{r, g, bl, a}, want)
				}
				worst = max(worst, d)
			}
		}
	}
	t.Logf("largest difference from djxl %.3g", worst)
	return m
}

// checkJPEGXLDecodeXYBHDR decodes data, an XYB image of headers h and of
// the PQ or HLG transfer function tf, with jpegxl.DecodeHDR, and compares
// its colour with the floating-point samples that djxl decodes, clamped
// as jpegxl.DecodeHDR clamps them for an image of integers, and its
// alpha exactly. A sample passes within jpegxlXYBTolerance in the
// signal, or within jxlXYBLightTolerance in the display light that
// jxlDisplayLight takes both back to: near 0, where the PQ and HLG
// signals rise steeply, and in HLG, whose inverse OOTF scales a pixel by
// a power of its luminance, a difference that the rounding of float32
// leaves in linear light grows past any tolerance in the signal. A
// pixel of a luminance of at most 0 in HLG, which jpegxl.DecodeHDR takes
// to black and libjxl multiplies by its approximation of a power of a
// negative number, passes when the luminance of the other is at most 0
// or within jxlXYBLightTolerance of 0.
func checkJPEGXLDecodeXYBHDR(t *testing.T, data []byte, h *jxl.Headers, tf jpegxl.Transfer) *jpegxl.HDRImage {
	t.Helper()
	m, err := jpegxl.DecodeHDR(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("jpegxl.DecodeHDR: %v", err)
	}
	px := m.Pixels
	b := px.Bounds()
	ref := djxlNPY(t, data)
	if ref.width != b.Dx() || ref.height != b.Dy() {
		t.Fatalf("djxl decoded %d×%d, jpegxl.DecodeHDR %v", ref.width, ref.height, b)
	}
	numColor := 3
	lum := hdrcolor.BT2100.Luminance()
	if h.Metadata.Color.ColorSpace == jxl.Gray {
		numColor = 1
		lum = [3]float64{0.2126, 0.7152, 0.0722}
	}
	alpha, associated := -1, false
	for i, e := range h.Metadata.ExtraChannels {
		if e.Type == jxl.Alpha {
			alpha, associated = numColor+i, e.AlphaAssociated
			break
		}
	}
	target := float64(h.Metadata.ToneMapping.IntensityTarget)
	f, float := px.(*jpegxl.FloatImage)
	var worstSignal, worstLinear float64
	for y := range b.Dy() {
		for x := range b.Dx() {
			s := ref.pix[(y*ref.width+x)*ref.channels:]
			var got, want [3]float64
			for k := range 3 {
				want[k] = float64(s[min(k, numColor-1)])
			}
			tol := jpegxlXYBTolerance
			if float {
				r, g, bl, a := f.FloatAt(x, y)
				got = [3]float64{float64(r), float64(g), float64(bl)}
				if alpha >= 0 && math.Float32bits(a) != math.Float32bits(s[alpha]) || alpha < 0 && a != 1 {
					t.Fatalf("pixel (%d, %d): alpha %v, djxl %v", x, y, a, s[alpha])
				}
			} else {
				v, bits := jpegxlSamples(t, px, x, y)
				one := float64(int(1)<<bits - 1)
				wantAlpha := int32(one)
				if alpha >= 0 {
					wantAlpha = jxlToInt(s[alpha], bits)
				}
				if v[3] != wantAlpha {
					t.Fatalf("pixel (%d, %d): alpha %d, djxl %d", x, y, v[3], wantAlpha)
				}
				for k := range 3 {
					got[k] = float64(v[k]) / one
					want[k] = min(max(want[k], 0), 1)
					if associated {
						want[k] = min(want[k], float64(wantAlpha)/one)
					}
				}
				tol += 0.5 / one
			}
			gl, gy := jxlDisplayLight(got, tf, lum, target)
			wl, wy := jxlDisplayLight(want, tf, lum, target)
			if gy <= 0 || wy <= 0 {
				// The luminance of one of the pixels is at most 0.
				if !(gy <= jxlXYBLightTolerance(0)) || !(wy <= jxlXYBLightTolerance(0)) {
					t.Fatalf("pixel (%d, %d): %v, djxl %v, display light %v and %v of luminances %v and %v", x, y, got, want, gl, wl, gy, wy)
				}
				continue
			}
			var bright float64
			for k := range 3 {
				bright = max(bright, math.Abs(gl[k]), math.Abs(wl[k]))
			}
			for k := range 3 {
				d := math.Abs(got[k] - want[k])
				dl := math.Abs(gl[k] - wl[k])
				if d != d || d > tol && !(dl <= jxlXYBLightTolerance(bright)) {
					t.Fatalf("pixel (%d, %d), channel %d: %v, djxl %v, display light %v and %v", x, y, k, got, want, gl, wl)
				}
				if d > tol {
					worstLinear = max(worstLinear, dl/jxlXYBLightTolerance(bright))
				} else {
					worstSignal = max(worstSignal, d)
				}
			}
		}
	}
	t.Logf("largest difference from djxl %.3g in the signal, and elsewhere %.3g of the tolerance in display light", worstSignal, worstLinear)
	return m
}

// jxlDisplayLight returns the display light of the signal e of transfer
// function tf, in cd/m², for an image of intensity target target, as libjxl's
// decoder converts it from, with the luminance of primaries of
// luminances lum: through the PQ EOTF, or the inverse of the HLG OETF and
// the HLG OOTF of ITU-R BT.2100, Tables 4 and 5, each applied to the
// magnitude of a negative sample. For HLG, a pixel whose scene light has
// a luminance of at most 0, which no display light gives, returns that
// luminance and the scene light.
func jxlDisplayLight(e [3]float64, tf jpegxl.Transfer, lum [3]float64, target float64) (light [3]float64, luminance float64) {
	for k, v := range e {
		a := math.Abs(v)
		var l float64
		switch {
		case tf == jpegxl.TransferPQ:
			p := math.Pow(a, 1/(2523.0/4096*128))
			l = math.Pow(max(p-3424.0/4096, 0)/(2413.0/4096*32-2392.0/4096*32*p), 1/(2610.0/16384)) * 10000
		case a <= 0.5:
			l = a * a / 3
		default:
			const ha = 0.17883277
			l = (math.Exp((a-(0.5-ha*math.Log(4*ha)))/ha) + 1 - 4*ha) / 12
		}
		light[k] = math.Copysign(l, v)
	}
	luminance = lum[0]*light[0] + lum[1]*light[1] + lum[2]*light[2]
	if tf == jpegxl.TransferHLG {
		gamma := 1.2 * math.Pow(1.111, math.Log2(target/1000))
		if luminance <= 0 {
			return light, luminance
		}
		k := target
		if math.Abs(1/gamma-1) > 0.01 {
			k *= math.Pow(luminance, gamma-1)
		}
		for i := range light {
			light[i] *= k
		}
		luminance *= k
	}
	return light, luminance
}

// jxlXYBLightTolerance returns the difference from djxl allowed in the
// display light of a sample, in cd/m², where the brightest channel of the
// pixel is bright cd/m²: 10^-5 of it, and 0.003 cd/m², 10^-5 of the
// 255 cd/m² of linear 1 in the XYB of libjxl, which the two decoders
// compute in float32 in their own ways, as jxlLossyTolerance allows in
// SDR images.
func jxlXYBLightTolerance(bright float64) float64 {
	return 1e-5*bright + 0.003
}

// jpegxlXYBTolerance is the difference from djxl allowed in a PQ or HLG
// signal that jpegxl.DecodeHDR converts from XYB. libjxl approximates the inverse PQ EOTF by rational polynomials
// that switch from one to the other at 10^-4 of the intensity target
// rather than of 10000 cd/m², which leaves an error of up to 4 × 10^-4 in
// the signal below an intensity target of 10000 cd/m².
const jpegxlXYBTolerance = 5e-4

// describeJPEGXLColor returns the lines that jxlinfo -v prints for the
// colour encoding and tone mapping of an image whose HDRImage.Color is c,
// as describeJXL gives them from the headers: the colour encoding when it
// is not an ICC profile, and the tone mapping when it is not the default.
func describeJPEGXLColor(c *jpegxl.Color) []string {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	xy := func(c jpegxl.Chromaticity) string {
		return fmt.Sprintf("(x=%f,y=%f)", float64(c.X)/1e6, float64(c.Y)/1e6)
	}
	if c.ICCProfile == nil {
		add("Color space: %s", jxlinfoName(jxlinfoColorSpaces, uint32(c.ColorSpace)))
		wp := "White point: " + jxlinfoName(jxlinfoWhitePoints, uint32(c.WhitePoint))
		if c.WhitePoint == jpegxl.WhitePointCustom {
			wp += " " + xy(c.White)
		}
		lines = append(lines, wp)
		if c.ColorSpace == jpegxl.ColorSpaceRGB || c.ColorSpace == jpegxl.ColorSpaceUnknown {
			pr := "Primaries: " + jxlinfoName(jxlinfoPrimaries, uint32(c.ColorPrimaries))
			if c.ColorPrimaries == jpegxl.ColorPrimariesCustom {
				pr += " - red" + xy(c.Red) + ", green" + xy(c.Green) + ", blue" + xy(c.Blue)
			}
			lines = append(lines, pr)
		}
		if c.Gamma != 0 {
			add("Transfer function: gamma(%f)", float64(c.Gamma)/1e7)
		} else {
			add("Transfer function: %s", jxlinfoName(jxlinfoTransfers, uint32(c.TransferFunction)))
		}
		add("Rendering intent: %s", jxlinfoName(jxlinfoIntents, uint32(c.RenderingIntent)))
	}
	if t := c.ToneMapping; t.IntensityTarget != 255 || t.MinNits != 0 || t.RelativeToMaxDisplay {
		add("Intensity target: %f nits", t.IntensityTarget)
		add("Min nits: %f", t.MinNits)
		add("Relative to max display: %d", b2i(t.RelativeToMaxDisplay))
		add("Linear below: %f", t.LinearBelow)
	}
	return lines
}

// checkHDRIntegers compares px, an image of a type of image/color that
// jpegxl.DecodeHDR returned for data, with the samples that djxl decodes,
// as checkJPEGXLDecode compares those of jpegxl.Decode.
func checkHDRIntegers(t *testing.T, data []byte, h *jxl.Headers, px image.Image, tolerance int32) {
	t.Helper()
	ref := djxlNPY(t, data)
	b := px.Bounds()
	if ref.width != b.Dx() || ref.height != b.Dy() {
		t.Fatalf("djxl decoded %d×%d, jpegxl.DecodeHDR %v", ref.width, ref.height, b)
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
			got, bits := jpegxlSamples(t, px, x, y)
			s := ref.pix[(y*ref.width+x)*ref.channels:]
			want := [4]int32{3: 1<<bits - 1}
			if alpha >= 0 {
				want[3] = jxlToInt(s[alpha], bits)
			}
			for k := range 3 {
				want[k] = jxlToInt(s[min(k, numColor-1)], bits)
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

// TestJPEGXLDecodeHDRColor encodes an opaque and a translucent corpus
// image in 16 bits with the colour chunks of jxlColorCases, losslessly and
// lossily, with cjxl, and checks what jpegxl.DecodeHDR returns: the
// samples that djxl decodes, those of the PNG file for a lossless file,
// the colour space that Color.Space names, and the image that
// jpegxl.Decode returns where it decodes the file.
func TestJPEGXLDecodeHDRColor(t *testing.T) {
	spaces := map[string]struct {
		p  jpegxl.Primaries
		tf jpegxl.Transfer
	}{
		"pq":         {jpegxl.BT2100, jpegxl.TransferPQ},
		"hlg":        {jpegxl.BT2100, jpegxl.TransferHLG},
		"display-p3": {jpegxl.DisplayP3, jpegxl.TransferSRGB},
		"linear":     {jpegxl.BT709, jpegxl.TransferLinear},
	}
	for _, c := range imagetest.Corpus() {
		if c.Name != "odd-129x67" && c.Name != "alpha-ramp" {
			continue
		}
		src := c.Image
		b := src.Bounds()
		for _, cc := range jxlColorCases {
			t.Run(c.Name+"/"+cc.name, func(t *testing.T) {
				t.Parallel()
				px := image.NewNRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
				draw.Draw(px, px.Bounds(), src, b.Min, draw.Src)
				var buf bytes.Buffer
				if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: px, Color: cc.color}, nil); err != nil {
					t.Fatal(err)
				}
				for _, opts := range [][]string{{"-d", "0"}, {"-d", "1"}} {
					t.Run(fmt.Sprint(opts), func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), buf.Bytes(), opts...)
						p, err := parseJXL(data)
						if err != nil {
							t.Fatal(err)
						}
						hdr := cc.name == "pq" || cc.name == "hlg"
						lossy := opts[1] != "0"
						var m *jpegxl.HDRImage
						switch {
						case hdr && lossy:
							m = checkJPEGXLDecodeXYBHDR(t, data, p.headers, spaces[cc.name].tf)
						case lossy:
							m = checkJPEGXLDecodeHDR(t, data, p.headers, jxlLossyTolerance)
						default:
							m = checkJPEGXLDecodeHDR(t, data, p.headers, 0)
						}
						if !lossy {
							for y := range b.Dy() {
								for x := range b.Dx() {
									got, _ := jpegxlSamples(t, m.Pixels, x, y)
									w := px.NRGBA64At(x, y)
									if want := [4]int32{int32(w.R), int32(w.G), int32(w.B), int32(w.A)}; got != want {
										t.Fatalf("pixel (%d, %d): %v, given %v", x, y, got, want)
									}
								}
							}
						}
						sdr, err := jpegxl.Decode(bytes.NewReader(data))
						switch {
						case hdr && err != jpegxl.UnsupportedError("PQ or HLG transfer function"):
							t.Errorf("jpegxl.Decode returned %v", err)
						case !hdr && err != nil:
							t.Errorf("jpegxl.Decode: %v", err)
						case !hdr && !reflect.DeepEqual(sdr, m.Pixels):
							t.Error("jpegxl.DecodeHDR returned other pixels than jpegxl.Decode")
						}
						want, ok := spaces[cc.name]
						pr, tf, err := m.Color.Space()
						switch {
						case !ok && err == nil:
							t.Errorf("Color.Space = %v, %v of %+v, want an error", pr, tf, m.Color)
						case ok && (err != nil || pr != want.p || tf != want.tf):
							t.Errorf("Color.Space = %v, %v, %v, want %v, %v", pr, tf, err, want.p, want.tf)
						}
						if ok {
							if _, err := m.Linear(jpegxl.ReferenceWhite, jpegxl.DefaultHLGPeak); err != nil {
								t.Errorf("Linear: %v", err)
							}
						}
					})
				}
			})
		}
	}
}

// TestJPEGXLDecodeHDRXYB encodes the corpus images lossily with cjxl in
// the PQ and HLG transfer functions, which it codes in XYB, and checks
// that jpegxl.DecodeHDR converts their colour as djxl does: from 16-bit
// PNG files of the BT.2100 colour encodings, greyscale for the greyscale
// images and with alpha for those that have it, and from PFM files of
// 32-bit floating-point samples, which it returns unclamped, at the
// intensity target that cjxl chooses and at others, of which HLG takes a
// system gamma above and below 1. jpegxl.Decode must return an
// UnsupportedError for them.
func TestJPEGXLDecodeHDRXYB(t *testing.T) {
	transfers := []struct {
		name  string
		tf    jpegxl.Transfer
		cicp  uint8
		space string
	}{
		{"pq", jpegxl.TransferPQ, 16, "RGB_D65_202_Rel_PeQ"},
		{"hlg", jpegxl.TransferHLG, 18, "RGB_D65_202_Rel_HLG"},
	}
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds().Dx() > 512 {
			continue
		}
		for _, tr := range transfers {
			t.Run(c.Name+"/"+tr.name, func(t *testing.T) {
				t.Parallel()
				src := c.Image
				b := src.Bounds()
				var px draw.Image = image.NewNRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
				if src.ColorModel() == color.GrayModel {
					px = image.NewGray16(px.Bounds())
				}
				draw.Draw(px, px.Bounds(), src, b.Min, draw.Src)
				var buf bytes.Buffer
				hc := png.Color{CICP: &png.CICP{ColorPrimaries: 9, TransferFunction: tr.cicp, FullRange: true}}
				if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: px, Color: hc}, nil); err != nil {
					t.Fatal(err)
				}
				check := func(t *testing.T, data []byte, float bool) {
					t.Helper()
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					if !p.headers.Metadata.XYBEncoded {
						t.Fatal("cjxl wrote an image that is not XYB encoded")
					}
					m := checkJPEGXLDecodeXYBHDR(t, data, p.headers, tr.tf)
					if _, ok := m.Pixels.(*jpegxl.FloatImage); ok != float {
						t.Errorf("jpegxl.DecodeHDR returned a %T", m.Pixels)
					}
					// A greyscale image codes no primaries, and Color.Space
					// returns those of BT.709 for it.
					wantP := jpegxl.BT2100
					if p.headers.Metadata.Color.ColorSpace == jxl.Gray {
						wantP = jpegxl.BT709
					}
					if pr, tf, err := m.Color.Space(); err != nil || pr != wantP || tf != tr.tf {
						t.Errorf("Color.Space = %v, %v, %v, want %v and %v", pr, tf, err, wantP, tr.tf)
					}
					if _, err := jpegxl.Decode(bytes.NewReader(data)); err != jpegxl.UnsupportedError("PQ or HLG transfer function") {
						t.Errorf("jpegxl.Decode returned %v", err)
					}
				}
				t.Run("png", func(t *testing.T) {
					check(t, cjxlEncode(t, t.TempDir(), buf.Bytes(), "-d", "1"), false)
				})
				file, _ := pfm(src)
				for _, target := range []string{"", "255", "4000"} {
					t.Run("pfm"+target, func(t *testing.T) {
						dir := t.TempDir()
						writeFile(t, dir, "in.pfm", file)
						opts := []string{"--quiet", "-d", "1", "-x", "color_space=" + tr.space}
						if target != "" {
							opts = append(opts, "--intensity_target="+target)
						}
						cjxl.run(t, dir, append(opts, "in.pfm", "out.jxl")...)
						check(t, readFile(t, filepath.Join(dir, "out.jxl")), true)
					})
				}
			})
		}
	}
}

// TestJPEGXLDecodeHDRFloat decodes the files that cjxl writes losslessly
// and lossily from PFM files of the corpus images, of 32-bit
// floating-point samples, with jpegxl.DecodeHDR: it must return them as a
// *jpegxl.FloatImage of the samples that djxl decodes, those of the file
// for a lossless one, and jpegxl.Decode an UnsupportedError.
func TestJPEGXLDecodeHDRFloat(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds().Dx() > 512 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			file, want := pfm(c.Image)
			for _, d := range []string{"0", "1"} {
				t.Run("d"+d, func(t *testing.T) {
					dir := t.TempDir()
					writeFile(t, dir, "in.pfm", file)
					cjxl.run(t, dir, "--quiet", "-d", d, "in.pfm", "out.jxl")
					data := readFile(t, filepath.Join(dir, "out.jxl"))
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					tol := 0.0
					if d != "0" {
						tol = jxlLossyTolerance
					}
					m := checkJPEGXLDecodeHDR(t, data, p.headers, tol)
					f, ok := m.Pixels.(*jpegxl.FloatImage)
					if !ok {
						t.Fatalf("jpegxl.DecodeHDR returned a %T", m.Pixels)
					}
					if d == "0" {
						w := f.Rect.Dx()
						for i := range want[0] {
							r, g, b, _ := f.FloatAt(i%w, i/w)
							if r != want[0][i] || g != want[1][i] || b != want[2][i] {
								t.Fatalf("pixel %d: %v %v %v, given %v %v %v", i, r, g, b, want[0][i], want[1][i], want[2][i])
							}
						}
					}
					if _, err := jpegxl.Decode(bytes.NewReader(data)); err != jpegxl.UnsupportedError("floating-point colour samples") {
						t.Errorf("jpegxl.Decode returned %v", err)
					}
				})
			}
		})
	}
}

// TestJPEGXLDecodeHDRConformance decodes the lossless_pfm test case of the
// libjxl conformance suite, of 32-bit floating-point samples, with
// jpegxl.DecodeHDR, which must return the samples of its reference image
// and those that djxl decodes.
func TestJPEGXLDecodeHDRConformance(t *testing.T) {
	dir := filepath.Join(jxlConformanceDir(t), "testcases", "lossless_pfm")
	data := readFile(t, filepath.Join(dir, "input.jxl"))
	p, err := parseJXL(data)
	if err != nil {
		t.Fatal(err)
	}
	m := checkJPEGXLDecodeHDR(t, data, p.headers, 0)
	f, ok := m.Pixels.(*jpegxl.FloatImage)
	if !ok {
		t.Fatalf("jpegxl.DecodeHDR returned a %T", m.Pixels)
	}
	w, h, want := readPFM(t, readFile(t, filepath.Join(dir, "ref.pfm")))
	if f.Rect != image.Rect(0, 0, w, h) {
		t.Fatalf("bounds %v, reference %d×%d", f.Rect, w, h)
	}
	for i := range w * h {
		r, g, b, _ := f.FloatAt(i%w, i/w)
		for c, v := range []float32{r, g, b} {
			if math.Float32bits(v) != math.Float32bits(want[c][i]) {
				t.Fatalf("pixel %d, channel %d: %v, reference %v", i, c, v, want[c][i])
			}
		}
	}
}

// TestJPEGXLDecodeHDRMetadata checks that jpegxl.DecodeHDR returns the
// Exif and XMP of a PQ file that cjxl writes with them, in boxes that are
// compressed and that are not, as jpegxl.DecodeAll returns them for an
// SDR file.
func TestJPEGXLDecodeHDRMetadata(t *testing.T) {
	src := imagetest.Corpus()[0].Image
	b := src.Bounds()
	px := image.NewNRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(px, px.Bounds(), src, b.Min, draw.Src)
	var buf bytes.Buffer
	if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: px, Color: jxlColorCases[0].color}, nil); err != nil {
		t.Fatal(err)
	}
	for _, compress := range []string{"0", "1"} {
		t.Run("compress_boxes="+compress, func(t *testing.T) {
			dir := t.TempDir()
			opts := append([]string{"-d", "0", "--compress_boxes=" + compress}, jxlMetadata(t, dir)...)
			data := cjxlEncode(t, dir, buf.Bytes(), opts...)
			m, err := jpegxl.DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if want := readFile(t, filepath.Join(dir, "exif.bin")); !bytes.Equal(m.Exif, want) {
				t.Errorf("Exif %q, want %q", m.Exif, want)
			}
			if want := readFile(t, filepath.Join(dir, "xmp.xml")); !bytes.Equal(m.XMP, want) {
				t.Errorf("XMP %q, want %q", m.XMP, want)
			}
		})
	}
}

// TestJPEGXLDecodeHDRAllocations checks the allocations that the package
// documentation gives for jpegxl.DecodeHDR: at most 160 bytes for each
// pixel of the frames that jpegxl.DecodeHDRConfig counts in FramePixels,
// those of the image for these files of one frame, and 1 MiB besides
// twice the file, for the files that cjxl writes losslessly and
// lossily, as VarDCT and lossy Modular, from PFM files of every corpus
// image, of 32-bit floating-point samples, and losslessly from 16-bit PQ
// PNG files of them.
func TestJPEGXLDecodeHDRAllocations(t *testing.T) {
	var worst float64
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		px := image.NewNRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(px, px.Bounds(), c.Image, b.Min, draw.Src)
		var pq bytes.Buffer
		if err := png.EncodeHDR(&pq, &png.HDRImage{Pixels: px, Color: jxlColorCases[0].color}, nil); err != nil {
			t.Fatal(err)
		}
		file, _ := pfm(c.Image)
		files := [][]byte{cjxlEncode(t, t.TempDir(), pq.Bytes(), "-d", "0")}
		for _, opts := range [][]string{{"-d", "0"}, {"-d", "1"}, {"-d", "2", "-m", "1"}} {
			dir := t.TempDir()
			writeFile(t, dir, "in.pfm", file)
			cjxl.run(t, dir, append(append([]string{"--quiet"}, opts...), "in.pfm", "out.jxl")...)
			files = append(files, readFile(t, filepath.Join(dir, "out.jxl")))
		}
		for i, data := range files {
			hc, err := jpegxl.DecodeHDRConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s, file %d: jpegxl.DecodeHDRConfig: %v", c.Name, i, err)
			}
			if hc.FramePixels != hc.Width*hc.Height {
				t.Errorf("%s, file %d: jpegxl.DecodeHDRConfig reports %d frame pixels for an image of %d×%d", c.Name, i, hc.FramePixels, hc.Width, hc.Height)
			}
			pixels := uint64(hc.FramePixels)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err = jpegxl.DecodeHDR(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("%s, file %d: jpegxl.DecodeHDR: %v", c.Name, i, err)
			}
			n := after.TotalAlloc - before.TotalAlloc
			if limit := 160*pixels + 1<<20 + 2*uint64(len(data)); n > limit {
				t.Errorf("%s, file %d: jpegxl.DecodeHDR allocated %d bytes, more than %d", c.Name, i, n, limit)
			}
			worst = max(worst, float64(n-min(n, 1<<20+2*uint64(len(data))))/float64(pixels))
		}
	}
	t.Logf("at most %.1f bytes per pixel besides 1 MiB and twice the file", worst)
}

// TestJPEGXLDecodeHDRDeep encodes the corpus images, opaque and with
// alpha, losslessly with cjxl at 24 and 32 bits per sample, which it
// gives the colour and alpha channels alike, and checks that
// jpegxl.DecodeHDR returns them as a *jpegxl.FloatImage of the samples
// that djxl decodes, and jpegxl.Decode an UnsupportedError.
func TestJPEGXLDecodeHDRDeep(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds().Dx() > 512 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			in := inputPNG(t, c.Image)
			for _, bits := range []string{"24", "32"} {
				t.Run(bits, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, "-d", "0", "--override_bitdepth="+bits)
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					m := checkJPEGXLDecodeHDR(t, data, p.headers, 0)
					if _, ok := m.Pixels.(*jpegxl.FloatImage); !ok {
						t.Fatalf("jpegxl.DecodeHDR returned a %T", m.Pixels)
					}
					if _, err := jpegxl.Decode(bytes.NewReader(data)); err == nil {
						t.Error("jpegxl.Decode returned no error")
					}
				})
			}
		})
	}
}

// TestJPEGXLDecodeHDRLossyFloatAlpha codes the corpus images of at most
// 512 pixels across, each with an alpha channel, with
// jxl.EncodeLossyImageCodestream, as 8-bit colour coded lossily and 8-bit
// alpha coded losslessly, and rewrites the headers with
// jxl.RewriteHeaders so that the alpha channel holds binary16 or binary32
// samples, the bits of its 8-bit samples. Neither cjxl nor any other
// libjxl tool writes integer colour beside floating-point alpha: cjxl
// writes 8-bit alpha when it encodes such a file again. jpegxl.DecodeHDR
// must return a *jpegxl.FloatImage of the samples that djxl decodes, the
// colour within jxlLossyTolerance, much less than the half step of
// 8 bits that rounding it would cost, and the alpha exactly.
func TestJPEGXLDecodeHDRLossyFloatAlpha(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx() > 512 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			m := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			draw.Draw(m, m.Bounds(), c.Image, b.Min, draw.Src)
			for i := 3; i < len(m.Pix); i += 4 {
				m.Pix[i] = uint8(i/4*7 + 1)
			}
			cs, level, err := jxl.EncodeLossyImageCodestream(m, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, bd := range []jxl.BitDepth{
				{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5},
				{FloatingPoint: true, BitsPerSample: 32, ExponentBits: 8},
			} {
				t.Run(fmt.Sprint(bd.BitsPerSample), func(t *testing.T) {
					data, err := jxl.RewriteHeaders(cs, level, func(h *jxl.Headers) {
						h.Metadata.ExtraChannels[0].BitDepth = bd
						h.Metadata.Modular16BitBuffers = false
					})
					if err != nil {
						t.Fatal(err)
					}
					if level != 5 {
						var buf bytes.Buffer
						if err := jxlcontainer.Write(&buf, data, &jxlcontainer.WriteOptions{Level: level}); err != nil {
							t.Fatal(err)
						}
						data = buf.Bytes()
					}
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					hdr := checkJPEGXLDecodeHDR(t, data, p.headers, jxlLossyTolerance)
					if _, ok := hdr.Pixels.(*jpegxl.FloatImage); !ok {
						t.Fatalf("jpegxl.DecodeHDR returned a %T", hdr.Pixels)
					}
				})
			}
		})
	}
}
