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
	"image/draw"
	"math"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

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
// the colour space that Color.Space names, the image that jpegxl.Decode
// returns where it decodes the file, and an UnsupportedError for the XYB
// images of PQ and HLG, which it does not convert yet.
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
						if hdr && lossy {
							want := jpegxl.UnsupportedError("XYB image of the " + map[string]string{"pq": "PQ", "hlg": "HLG"}[cc.name] + " transfer function")
							if _, err := jpegxl.DecodeHDR(bytes.NewReader(data)); err != want {
								t.Fatalf("jpegxl.DecodeHDR returned %v, want %v", err, want)
							}
							return
						}
						tol := 0.0
						if lossy {
							tol = jxlLossyTolerance
						}
						m := checkJPEGXLDecodeHDR(t, data, p.headers, tol)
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
