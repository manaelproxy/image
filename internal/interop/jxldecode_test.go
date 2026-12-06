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
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	stdpng "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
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

// npyImage is an image that djxl writes as a NumPy array: the samples of
// each of its frames, one after another, each a float32 of every channel
// of each pixel, row by row, with the colour channels first and the extra
// channels after them. pix begins with the first frame.
type npyImage struct {
	frames, width, height, channels int
	pix                             []float32
}

// frame returns frame i of m as an npyImage of one frame.
func (m *npyImage) frame(i int) *npyImage {
	n := m.width * m.height * m.channels
	return &npyImage{frames: 1, width: m.width, height: m.height, channels: m.channels, pix: m.pix[i*n : (i+1)*n]}
}

// npyShapeRE matches the shape of the header of a NumPy file that djxl
// writes: frames, rows, columns and channels.
var npyShapeRE = regexp.MustCompile(`'shape': \((\d+), (\d+), (\d+), (\d+)\)`)

// readNPY reads a NumPy file of little-endian float32 samples in C order,
// of version 1.0, as libjxl's extras/enc/npy.cc writes it.
func readNPY(tb testing.TB, data []byte) *npyImage {
	tb.Helper()
	if len(data) < 10 || string(data[:6]) != "\x93NUMPY" || data[6] != 1 {
		tb.Fatalf("not a NumPy file of version 1")
	}
	n := int(binary.LittleEndian.Uint16(data[8:]))
	if len(data) < 10+n {
		tb.Fatal("truncated NumPy header")
	}
	header := string(data[10 : 10+n])
	m := npyShapeRE.FindStringSubmatch(header)
	if !strings.Contains(header, "'descr': '<f4'") || !strings.Contains(header, "'fortran_order': False") || m == nil {
		tb.Fatalf("NumPy header %q", header)
	}
	var shape [4]int
	for i := range shape {
		shape[i], _ = strconv.Atoi(m[i+1])
	}
	img := &npyImage{frames: shape[0], height: shape[1], width: shape[2], channels: shape[3]}
	body := data[10+n:]
	count := img.frames * img.width * img.height * img.channels
	if len(body) < 4*count {
		tb.Fatalf("NumPy file of %d bytes for shape %v", len(body), shape)
	}
	img.pix = make([]float32, count)
	for i := range img.pix {
		img.pix[i] = math.Float32frombits(binary.LittleEndian.Uint32(body[4*i:]))
	}
	return img
}

// djxlNPY decodes data with djxl to the floating-point samples of its
// render pipeline, every frame that it returns with coalescing.
func djxlNPY(tb testing.TB, data []byte) *npyImage {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	djxl.run(tb, dir, "--quiet", "in.jxl", "out.npy")
	return readNPY(tb, readFile(tb, filepath.Join(dir, "out.npy")))
}

// jxlToInt converts a floating-point sample of libjxl's decoder to an
// integer of the given bit depth as libjxl writes it into a buffer of
// 16-bit samples, which jxl.Decode documents for its integer samples:
// multiplied by 2^bits − 1 in float32, clamped and rounded half to even.
func jxlToInt(v float32, bits uint32) int32 {
	hi := float32(uint32(1)<<bits - 1)
	v = float32(v * hi)
	if !(v > 0) {
		return 0
	}
	return int32(math.RoundToEven(float64(min(v, hi))))
}

// decodeJXL decodes data, a file or a naked codestream, with jxl.Decode.
func decodeJXL(tb testing.TB, data []byte) (*parsedJXL, *jxl.Image, error) {
	tb.Helper()
	p, err := parseJXL(data)
	if err != nil {
		return p, nil, err
	}
	img, err := jxl.Decode(p.codestream, p.headers, p.level)
	return p, img, err
}

// jxlBitDepth returns the bit depth of channel c of an image of headers h
// with numColor colour channels.
func jxlBitDepth(h *jxl.Headers, numColor, c int) jxl.BitDepth {
	if c < numColor {
		return h.Metadata.BitDepth
	}
	return h.Metadata.ExtraChannels[c-numColor].BitDepth
}

// checkAgainstDjxl compares img, which jxl.Decode decoded from data of
// headers h, turned by the orientation of h as djxl turns it, with what
// djxl decodes from data: each floating-point sample exactly, as its
// bits, and each integer sample with that of djxl converted as jxlToInt
// converts it. A channel of channels lists the channels whose integer
// samples may differ from djxl's by tolerance; the rest must be equal.
func checkAgainstDjxl(t *testing.T, data []byte, h *jxl.Headers, img *jxl.Image, tolerance int32, channels ...int) {
	t.Helper()
	compareDjxl(t, djxlNPY(t, data), h, img, tolerance, channels...)
}

// compareDjxl compares img as checkAgainstDjxl does with ref, the first
// frame of what djxl decodes.
func compareDjxl(t *testing.T, ref *npyImage, h *jxl.Headers, img *jxl.Image, tolerance int32, channels ...int) {
	t.Helper()
	if o := h.Metadata.Orientation; o != 1 {
		img = orientImage(img, o)
	}
	if ref.width != img.Width || ref.height != img.Height || ref.channels != len(img.Channels) {
		t.Fatalf("djxl decoded %d×%d with %d channels, jxl.Decode %d×%d with %d", ref.width, ref.height, ref.channels, img.Width, img.Height, len(img.Channels))
	}
	numColor := len(img.Channels) - len(h.Metadata.ExtraChannels)
	for c, s := range img.Channels {
		bd := jxlBitDepth(h, numColor, c)
		tol := int32(0)
		if slices.Contains(channels, c) {
			tol = tolerance
		}
		var worst int32
		for i := range img.Width * img.Height {
			r := ref.pix[i*ref.channels+c]
			if s.Float != nil {
				if g := s.Float[i]; math.Float32bits(g) != math.Float32bits(r) && !(g != g && r != r) {
					t.Fatalf("channel %d, sample %d: %v (%#x), djxl %v (%#x)", c, i, g, math.Float32bits(g), r, math.Float32bits(r))
				}
				continue
			}
			d := int32(s.Int[i]) - jxlToInt(r, bd.BitsPerSample)
			worst = max(worst, d, -d)
		}
		if worst > tol {
			t.Errorf("channel %d differs from djxl by up to %d, more than %d", c, worst, tol)
		}
	}
}

// checkSamples compares the integer samples of img with want, a channel
// of samples for each channel of img.
func checkSamples(t *testing.T, img *jxl.Image, want [][]int32) {
	t.Helper()
	if len(img.Channels) != len(want) {
		t.Fatalf("%d channels, want %d", len(img.Channels), len(want))
	}
	for c, s := range img.Channels {
		got := make([]int32, len(s.Int))
		for i, v := range s.Int {
			got[i] = int32(v)
		}
		if s.Float != nil || !slices.Equal(got, want[c]) {
			t.Errorf("channel %d differs from the samples given to cjxl", c)
		}
	}
}

// jxlGray16Input returns the PNG file of m, a greyscale image, as 16-bit
// greyscale, each 8-bit sample scaled and given low bits that vary.
func jxlGray16Input(tb testing.TB, m image.Image) []byte {
	tb.Helper()
	b := m.Bounds()
	g := image.NewGray16(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			v := color.Gray16Model.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.Gray16).Y
			g.SetGray16(x, y, color.Gray16{Y: v | uint16(x*31+y*17)&0xff})
		}
	}
	var buf bytes.Buffer
	if err := stdpng.Encode(&buf, g); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// TestJXLDecodeCjxl decodes the files that cjxl writes losslessly from the
// corpus images, greyscale, RGB and with alpha, in 8 and 16 bits, with the
// options that libjxl chooses by default and with those of its fastest
// effort, which writes a colour transform in groups of 256 × 256, with
// jxl.Decode: it must return the samples given to cjxl, the colour of
// transparent pixels included, and those that djxl decodes.
func TestJXLDecodeCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			_, gray := c.Image.(*image.Gray)
			for _, deep := range []bool{false, true} {
				var in []byte
				switch {
				case deep && gray:
					in = jxlGray16Input(t, c.Image)
				default:
					in = jxlModularInput(t, c.Image, deep)
				}
				for _, opts := range [][]string{{"-d", "0"}, {"-d", "0", "-e", "1"}} {
					name := fmt.Sprintf("%d-bit%s", map[bool]int{false: 8, true: 16}[deep], strings.Join(opts[2:], ""))
					t.Run(name, func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), in, opts...)
						p, img, err := decodeJXL(t, data)
						if err != nil {
							t.Fatal(err)
						}
						alpha := len(p.headers.Metadata.ExtraChannels) != 0
						checkSamples(t, img, jxlModularWant(t, in, gray, alpha))
						checkAgainstDjxl(t, data, p.headers, img, 0)
					})
				}
			}
		})
	}
}

// jxlModularRestorationCases are the options of cjxl for the lossless
// Modular frames with restoration filters that the tests decode: the
// Gabor-like transform alone, each number of iterations of the
// edge-preserving filter alone, and both.
var jxlModularRestorationCases = []struct {
	name string
	opts []string
}{
	{"gaborish", []string{"--gaborish=1", "--epf=0"}},
	{"epf1", []string{"--gaborish=0", "--epf=1"}},
	{"epf2", []string{"--gaborish=0", "--epf=2"}},
	{"epf3", []string{"--gaborish=0", "--epf=3"}},
	{"both", []string{"--gaborish=1", "--epf=3"}},
}

// TestJXLDecodeRestorationCjxl decodes the Modular frames that cjxl
// writes losslessly from the corpus images, greyscale, RGB and with
// alpha, in 8 and 16 bits, with the restoration filters of
// jxlModularRestorationCases, which the decoder applies to the colour
// channels, with jxl.Decode, and compares them with the samples that
// djxl decodes. The extra channels must be equal, and a colour sample
// may differ by 1, where libjxl's sums, rounded in another order, round
// to the other integer. cjxl writes a sigma of 1 for these frames, which
// leaves most samples of 8 bits as they are; the conformance stream
// grayscale_public_university, of sigma 20, and the unit tests filter
// more.
func TestJXLDecodeRestorationCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 256*192 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			_, gray := c.Image.(*image.Gray)
			for _, deep := range []bool{false, true} {
				var in []byte
				switch {
				case deep && gray:
					in = jxlGray16Input(t, c.Image)
				default:
					in = jxlModularInput(t, c.Image, deep)
				}
				for _, rc := range jxlModularRestorationCases {
					name := fmt.Sprintf("%d-bit/%s", map[bool]int{false: 8, true: 16}[deep], rc.name)
					t.Run(name, func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), in, append([]string{"-d", "0"}, rc.opts...)...)
						p, img, err := decodeJXL(t, data)
						if err != nil {
							t.Fatal(err)
						}
						fr := p.frames[len(p.frames)-1]
						f := &fr.Header.Filter
						if fr.Header.Encoding != jxl.Modular || !f.Gaborish && f.EPFIterations == 0 {
							t.Fatalf("frame of encoding %v, Gaborish %v and %d EPF iterations", fr.Header.Encoding, f.Gaborish, f.EPFIterations)
						}
						var color []int
						for c := range len(img.Channels) - len(p.headers.Metadata.ExtraChannels) {
							color = append(color, c)
						}
						checkAgainstDjxl(t, data, p.headers, img, 1, color...)
					})
				}
			}
		})
	}
}

// TestJXLDecodeUpsampledAlpha decodes the files that cjxl writes from the
// corpus images with alpha, the colour channels lossless and the alpha
// channel downsampled by 2, 4 and 8, which the decoder upsamples: the
// colour channels must be the samples given to cjxl, and every channel
// that djxl decodes. libjxl computes the filter with fused multiply-adds
// on processors that have them, as the x86-64 and arm64 processors that
// the tests run on do, and jxl.Decode rounds as they do.
func TestJXLDecodeUpsampledAlpha(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds().Dx() > 512 || !strings.HasPrefix(c.Name, "alpha") {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			in := jxlModularInput(t, c.Image, false)
			for _, up := range []string{"2", "4", "8"} {
				t.Run(up, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, "-d", "0", "-a", "1", "--ec_resampling="+up)
					p, img, err := decodeJXL(t, data)
					if err != nil {
						t.Fatal(err)
					}
					if len(p.headers.Metadata.ExtraChannels) == 0 {
						t.Skip("cjxl left out the alpha channel of an opaque image")
					}
					if got := p.frames[len(p.frames)-1].Header.ExtraChannelUpsampling; len(got) != 1 || fmt.Sprint(got[0]) != up {
						t.Fatalf("extra channels upsampled by %v, want %s", got, up)
					}
					checkSamples(t, &jxl.Image{Channels: img.Channels[:3]}, jxlModularWant(t, in, false, false))
					checkAgainstDjxl(t, data, p.headers, img, 0)
				})
			}
		})
	}
}

// jxlUpsampledCases are the files that TestJXLDecodeUpsampledCjxl has
// cjxl write (--resampling and --ec_resampling): the colour channels
// downsampled by 2, 4 and 8, losslessly, as Modular frames, and lossily,
// as VarDCT frames in XYB and as lossy Modular ones, with the alpha
// channel downsampled as they are, which libjxl upsamples with them, or
// by more than they are, which it upsamples first.
var jxlUpsampledCases = []struct {
	lossless, modular bool
	// up is the factor of the colour channels and alphaUp that of the
	// alpha channel.
	up, alphaUp uint32
}{
	{true, true, 2, 2},
	{true, true, 4, 4},
	{true, true, 8, 8},
	{false, false, 2, 2},
	{false, false, 4, 4},
	{false, false, 8, 8},
	{false, false, 2, 4},
	{false, true, 2, 2},
}

// TestJXLDecodeUpsampledCjxl decodes the files of jxlUpsampledCases that
// cjxl writes from the corpus images, whose colour channels the decoder
// upsamples, with jxl.Decode, and compares them with what djxl decodes:
// every sample of a lossless file exactly, as TestJXLDecodeUpsampledAlpha
// compares the upsampled alpha, and the colour of a lossy file within
// the tolerance of checkLossy, its alpha exactly. jpegxl.Decode must
// return the samples of djxl too, the colour of a lossy file within 1.
func TestJXLDecodeUpsampledCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds().Dx() > 512 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			in := jxlModularInput(t, c.Image, false)
			for _, uc := range jxlUpsampledCases {
				name := fmt.Sprintf("%s-%d-alpha-%d", map[bool]string{false: "lossy", true: "lossless"}[uc.lossless], uc.up, uc.alphaUp)
				if uc.modular && !uc.lossless {
					name = "modular-" + name
				}
				t.Run(name, func(t *testing.T) {
					opts := []string{"-d", "1", fmt.Sprintf("--resampling=%d", uc.up), fmt.Sprintf("--ec_resampling=%d", uc.alphaUp)}
					if uc.lossless {
						opts[1] = "0"
					} else if uc.modular {
						opts = append(opts, "-m", "1")
					}
					data := cjxlEncode(t, t.TempDir(), in, opts...)
					p, img, err := decodeJXL(t, data)
					if err != nil {
						t.Fatal(err)
					}
					f := &p.frames[len(p.frames)-1].Header
					if modular := f.Encoding == jxl.Modular; modular != uc.modular {
						t.Fatalf("Modular frame %v, want %v", modular, uc.modular)
					}
					if f.Upsampling != uc.up {
						t.Fatalf("colour channels upsampled by %d, want %d", f.Upsampling, uc.up)
					}
					if len(f.ExtraChannelUpsampling) > 0 && f.ExtraChannelUpsampling[0] != uc.alphaUp {
						t.Fatalf("alpha channel upsampled by %d, want %d", f.ExtraChannelUpsampling[0], uc.alphaUp)
					}
					if uc.lossless {
						checkAgainstDjxl(t, data, p.headers, img, 0)
						checkJPEGXLDecode(t, data, p.headers, 0)
						return
					}
					checkLossy(t, data, p.headers, img, jxlLossyTolerance)
					checkJPEGXLDecode(t, data, p.headers, 1)
				})
			}
		})
	}
}

// stamped returns an image of 256 × 192 pixels of a flat background, of
// the colour bg, onto which squares of 12 × 12 pixels, six of them taken
// from the top of src side by side, are stamped in turn, 8 pixels apart:
// repeated content, such as text, that cjxl codes with patches. The image
// is greyscale if src is.
func stamped(src image.Image, bg color.Color) image.Image {
	const size, gap, kinds = 12, 8, 6
	r := image.Rect(0, 0, 256, 192)
	var m draw.Image = image.NewNRGBA(r)
	if _, ok := src.(*image.Gray); ok {
		m = image.NewGray(r)
	}
	draw.Draw(m, r, image.NewUniform(bg), image.Point{}, draw.Src)
	b := src.Bounds()
	i := 0
	for y := gap; y+size <= r.Dy()-gap; y += size + gap {
		for x := gap; x+size <= r.Dx()-gap; x += size + gap {
			k := i * 5 % kinds
			i++
			draw.Draw(m, image.Rect(x, y, x+size, y+size), src, b.Min.Add(image.Pt(k*size, 0)), draw.Src)
		}
	}
	return m
}

// jxlPatchCases are the options with which TestJXLDecodePatchesCjxl has
// cjxl code the images of stamped, each of which it codes with patches:
// lossless and lossy, VarDCT and Modular, upsampled and with an LF frame.
var jxlPatchCases = []struct {
	name     string
	lossless bool
	opts     []string
}{
	{"lossless", true, []string{"-d", "0"}},
	{"lossless-e9", true, []string{"-d", "0", "-e", "9"}},
	{"lossless-upsampled", true, []string{"-d", "0", "--resampling=2"}},
	{"d1", false, []string{"-d", "1"}},
	{"q50", false, []string{"-q", "50"}},
	{"modular-d1", false, []string{"-d", "1", "-m", "1"}},
	{"upsampled-d1", false, []string{"-d", "1", "--resampling=2", "--ec_resampling=2"}},
	{"modular-upsampled-d1", false, []string{"-d", "1", "-m", "1", "--resampling=2"}},
	{"lf-frame", false, []string{"-d", "1", "--progressive_dc=1"}},
}

// TestJXLDecodePatchesCjxl decodes the files that cjxl writes, with the
// options of jxlPatchCases, from the images that stamped makes of corpus
// images, greyscale, RGB and with alpha, in 8 and 16 bits, whose last
// frame draws patches from a reference-only frame, with jxl.Decode, and
// compares them with what djxl decodes: every sample of a lossless file
// exactly, and a lossy file within the tolerance of checkLossy, its
// alpha exactly. jpegxl.Decode must return the samples of djxl too, the
// colour of a lossy file within 1.
func TestJXLDecodePatchesCjxl(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		bg        color.Color
		// lossless reports whether cjxl codes only a lossless file of the
		// image with patches.
		lossless bool
	}{
		{"rgb", "photo-rgba", color.White, false},
		{"gray", "photo-gray", color.White, false},
		{"alpha", "photo-rgba", color.Transparent, true},
		{"alpha-ramp", "alpha-ramp", color.Transparent, true},
	} {
		var src image.Image
		for _, c := range imagetest.Corpus() {
			if c.Name == tc.src {
				src = c.Image
			}
		}
		m := stamped(src, tc.bg)
		t.Run(tc.name, func(t *testing.T) {
			for _, deep := range []bool{false, true} {
				in := stampedInput(t, m, deep)
				for _, pc := range jxlPatchCases {
					if tc.lossless && !pc.lossless {
						continue
					}
					t.Run(fmt.Sprintf("%d-bit/%s", map[bool]int{false: 8, true: 16}[deep], pc.name), func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), in, pc.opts...)
						p, img, err := decodeJXL(t, data)
						if err != nil {
							t.Fatal(err)
						}
						if p.frames[len(p.frames)-1].Header.Flags&jxl.FlagPatches == 0 {
							t.Fatal("cjxl wrote no patches")
						}
						if pc.lossless {
							checkAgainstDjxl(t, data, p.headers, img, 0)
							checkJPEGXLDecode(t, data, p.headers, 0)
							return
						}
						checkLossy(t, data, p.headers, img, jxlLossyTolerance)
						checkJPEGXLDecode(t, data, p.headers, 1)
					})
				}
			}
		})
	}
}

// stampedInput returns the PNG file that cjxl encodes for m, an image of
// stamped: as jxlModularInput writes it, or with 16-bit samples, each
// 8-bit one given low bits that depend on it alone, so that the squares
// stamped stay repeated, when deep is set.
func stampedInput(tb testing.TB, m image.Image, deep bool) []byte {
	tb.Helper()
	if !deep {
		return jxlModularInput(tb, m, false)
	}
	b := m.Bounds()
	low := func(v uint16) uint16 { return v&0xff00 | (v >> 8) ^ 0x5a }
	var out image.Image
	if g, ok := m.(*image.Gray); ok {
		d := image.NewGray16(b)
		for i, v := range g.Pix {
			d.Pix[2*i], d.Pix[2*i+1] = v, v^0x5a
		}
		out = d
	} else {
		d := image.NewNRGBA64(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBA64Model.Convert(m.At(x, y)).(color.NRGBA64)
				c.R, c.G, c.B = low(c.R), low(c.G), low(c.B)
				if c.A != 0 && c.A != 0xffff {
					c.A = low(c.A)
				}
				d.SetNRGBA64(x, y, c)
			}
		}
		out = d
	}
	var buf bytes.Buffer
	if err := stdpng.Encode(&buf, out); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// pfm returns the PFM file of the floating-point samples of m, the 8-bit
// samples of its colour divided by 255 and given a fraction that varies,
// and returns those samples, red, green and blue, row by row from the
// top. PFM stores its rows from the bottom.
func pfm(m image.Image) (file []byte, samples [][]float32) {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	samples = make([][]float32, 3)
	for c := range samples {
		samples[c] = make([]float32, w*h)
	}
	for y := range h {
		for x := range w {
			r, g, bl, _ := m.At(b.Min.X+x, b.Min.Y+y).RGBA()
			for c, v := range []uint32{r, g, bl} {
				samples[c][y*w+x] = float32(v>>8)/255 + float32((x*7+y*3+c)%13)*0x1p-20 - 0x1p-18
			}
		}
	}
	buf := fmt.Appendf(nil, "PF\n%d %d\n-1.0\n", w, h)
	for y := h - 1; y >= 0; y-- {
		for x := range w {
			for c := range 3 {
				buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(samples[c][y*w+x]))
			}
		}
	}
	return buf, samples
}

// readPFM reads a PFM file of three channels, little-endian, as djxl
// writes it, and returns its samples as pfm does.
func readPFM(tb testing.TB, data []byte) (w, h int, samples [][]float32) {
	tb.Helper()
	var scale float64
	n, err := fmt.Fscanf(bytes.NewReader(data), "PF\n%d %d\n%g\n", &w, &h, &scale)
	if err != nil || n != 3 || scale >= 0 {
		tb.Fatalf("PFM header: %v", err)
	}
	// The header is three lines.
	off := 0
	for range 3 {
		off += bytes.IndexByte(data[off:], '\n') + 1
	}
	if len(data)-off != 12*w*h {
		tb.Fatalf("PFM file of %d bytes of samples for %d×%d", len(data)-off, w, h)
	}
	samples = make([][]float32, 3)
	for c := range samples {
		samples[c] = make([]float32, w*h)
	}
	for i := range w * h {
		y, x := h-1-i/w, i%w
		for c := range 3 {
			samples[c][y*w+x] = math.Float32frombits(binary.LittleEndian.Uint32(data[off+12*i+4*c:]))
		}
	}
	return w, h, samples
}

// TestJXLDecodeFloat decodes the files that cjxl writes losslessly from
// PFM files of the corpus images, of 32-bit floating-point samples, with
// jxl.Decode: it must return the samples of the file, and those that
// djxl decodes.
func TestJXLDecodeFloat(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds().Dx() > 512 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			file, want := pfm(c.Image)
			dir := t.TempDir()
			writeFile(t, dir, "in.pfm", file)
			cjxl.run(t, dir, "--quiet", "-d", "0", "in.pfm", "out.jxl")
			data := readFile(t, filepath.Join(dir, "out.jxl"))
			p, img, err := decodeJXL(t, data)
			if err != nil {
				t.Fatal(err)
			}
			if bd := p.headers.Metadata.BitDepth; bd != (jxl.BitDepth{FloatingPoint: true, BitsPerSample: 32, ExponentBits: 8}) {
				t.Fatalf("bit depth %+v", bd)
			}
			if len(img.Channels) != 3 {
				t.Fatalf("%d channels", len(img.Channels))
			}
			for ch, s := range img.Channels {
				if !slices.Equal(s.Float, want[ch]) {
					t.Errorf("channel %d differs from the samples given to cjxl", ch)
				}
			}
			checkAgainstDjxl(t, data, p.headers, img, 0)
		})
	}
}

// jxlDecodeConformance are the test cases of the conformance suite that
// jxl.Decode decodes to the samples of a lossless Modular frame in the
// colour space of the image.
var jxlDecodeConformance = []string{
	"alpha_nonpremultiplied",      // 12 bits, with alpha
	"alpha_triangles",             // 9 bits, with alpha
	"delta_palette",               // 8 bits, with a lossy palette
	"grayscale_public_university", // 8 bits of grey, with restoration filters
	"lossless_pfm",                // 32-bit floating point
	"lz77_flower",                 // 8 bits
}

// jxlLayerConformance are the test cases of the conformance suite of
// several lossless Modular frames that jxl.Decode composites, whose
// reference image is reference_image.npy, the floating-point samples
// that the suite checks decoders against; their ref.png is a preview,
// of 8 bits, that differs from it.
var jxlLayerConformance = []string{
	"blendmodes",            // 12 bits with alpha, layers blended by each mode
	"blendmodes_5",          // the same at level 5
	"mul_no_extra_channels", // 8 bits, a layer multiplied without alpha
	"sunset_logo",           // 10 bits with alpha, layers larger than the image, oriented
	"spot",                  // 16 bits with alpha and two spot colours, a cropped layer
	"patches_lossless",      // 8 bits with alpha, patches of a reference-only frame
}

// jxlLossyConformance are the test cases of the conformance suite whose
// lossy frame jxl.Decode decodes. Each is 8 bits. The others hold
// several frames or noise, or are XYB images of an ICC profile, as
// grayscale, patches and patches_5 are, which only a colour management
// system converts to.
var jxlLossyConformance = []string{
	"alpha_premultiplied",  // VarDCT in XYB, with premultiplied alpha
	"bench_oriented_brg",   // a recompressed JPEG file of YCbCr, oriented
	"bench_oriented_brg_5", // the same at level 5
	"bicycles",             // lossy Modular in XYB
	"bike",                 // VarDCT in XYB, with patches
	"bike_5",               // the same at level 5
	"cafe",                 // a recompressed JPEG file of YCbCr
	"cafe_5",               // the same at level 5
	"grayscale_jpeg",       // a recompressed JPEG file of grey
	"grayscale_jpeg_5",     // the same at level 5
	"opsin_inverse",        // VarDCT with a custom inverse XYB transform
	"opsin_inverse_5",      // the same at level 5
	"upsampling",           // VarDCT in XYB upsampled by 2, with alpha
	"upsampling_5",         // the same at level 5
}

// jxlAnimationConformance are the test cases of the conformance suite of
// animations, whose frames jxl.DecodeFrames returns, and whose reference
// image, reference_image.npy, holds each frame that a decoder that
// coalesces frames returns.
var jxlAnimationConformance = []string{
	"animation_icos4d",         // 8 bits with alpha, lossy frames cropped
	"animation_icos4d_5",       // the same at level 5, of a larger peak error
	"animation_newtons_cradle", // 8 bits with alpha, lossless frames cropped
	"animation_spline",         // 8 bits, lossy frames with splines
	"animation_spline_5",       // the same at level 5
}

// TestJXLDecodeConformance decodes the bitstreams of the libjxl
// conformance suite. Those of jxlDecodeConformance must match the
// reference image of their test case, ref.pfm for floating-point samples
// and otherwise ref.png, into which each integer sample is converted as
// jxlToInt converts it, and the samples that djxl decodes. Those of
// jxlLossyConformance, oriented as their headers say, must match the
// samples that djxl decodes within the tolerance of
// TestJXLDecodeLossyCjxl, and their reference image, if they have one,
// within the peak error that their test case allows. Those of
// jxlLayerConformance must match the samples that djxl decodes and those
// of reference_image.npy, each converted as jxlToInt converts it, and so
// must the image that jpegxl.Decode returns of those of 8 or 16 bits.
// Those of jxlAnimationConformance are checked by
// checkAnimationConformance, and jxl.Decode and jpegxl.Decode must
// return an UnsupportedError for them, as for animations.
// For the others jpegxl.Decode must return an UnsupportedError:
// jxl.Decode returns one for most of them, and decodes the CMYK image
// with alpha of cmyk_layers, which image.CMYK does not hold.
func TestJXLDecodeConformance(t *testing.T) {
	dir := jxlConformanceDir(t)
	tests, err := filepath.Glob(filepath.Join(dir, "testcases", "*", "input.jxl"))
	if err != nil || len(tests) == 0 {
		t.Fatalf("no test cases in %s: %v", dir, err)
	}
	for _, path := range tests {
		name := filepath.Base(filepath.Dir(path))
		t.Run(name, func(t *testing.T) {
			data := readFile(t, path)
			p, img, err := decodeJXL(t, data)
			lossy := slices.Contains(jxlLossyConformance, name)
			layers := slices.Contains(jxlLayerConformance, name)
			if slices.Contains(jxlAnimationConformance, name) {
				if !isUnsupported(err, "animation of more than one frame") {
					t.Errorf("jxl.Decode returned %v for an animation", err)
				}
				if _, err := jpegxl.Decode(bytes.NewReader(data)); err != jpegxl.UnsupportedError("animation") {
					t.Errorf("jpegxl.Decode returned %v for an animation", err)
				}
				checkAnimationConformance(t, filepath.Dir(path), data, p)
				return
			}
			if !lossy && !layers && !slices.Contains(jxlDecodeConformance, name) {
				var ue jxl.UnsupportedError
				if err != nil && !errors.As(err, &ue) {
					t.Fatalf("returned %v, want an UnsupportedError", err)
				}
				var pe jpegxl.UnsupportedError
				_, err := jpegxl.Decode(bytes.NewReader(data))
				if !errors.As(err, &pe) {
					t.Fatalf("jpegxl.Decode returned %v, want an UnsupportedError", err)
				}
				if want := jpegxl.UnsupportedError("CMYK image with an alpha channel"); name == "cmyk_layers" && err != want {
					t.Fatalf("jpegxl.Decode returned %v, want %v", err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if layers {
				checkAgainstDjxl(t, data, p.headers, img, 0)
				checkReferenceNPY(t, filepath.Dir(path), p.headers, orientImage(img, p.headers.Metadata.Orientation))
				// jpegxl.Decode scales samples of other bit depths to 8
				// or 16 bits, which djxl does not.
				if bits := p.headers.Metadata.BitDepth.BitsPerSample; bits == 8 || bits == 16 {
					checkJPEGXLDecode(t, data, p.headers, 0)
				}
				return
			}
			if lossy {
				img = orientImage(img, p.headers.Metadata.Orientation)
				checkLossy(t, data, p.headers, img, jxlLossyTolerance)
				checkLossyReference(t, filepath.Dir(path), p.headers, img)
				return
			}
			checkConformanceImage(t, filepath.Dir(path), p.headers, img)
			checkAgainstDjxl(t, data, p.headers, img, 0)
		})
	}
}

// checkAnimationConformance decodes data, the animation of the test case
// of the conformance suite in dir, which parseJXL parsed to p, with
// jxl.DecodeFrames, and compares each frame, oriented, with the frame of
// reference_image.npy within the peak error that test.json gives for it,
// and with the frame that djxl decodes: those of a lossless animation
// exactly, and those of a lossy one within the tolerance of
// TestJXLDecodeLossyCjxl. The frames that jpegxl.DecodeAll returns, of 8
// bits, must be those of djxl, with the durations of test.json and the
// loop count of the animation header, and DecodeAllConfig must count them.
func checkAnimationConformance(t *testing.T, dir string, data []byte, p *parsedJXL) {
	t.Helper()
	var ref conformanceTest
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "test.json")), &ref); err != nil {
		t.Fatal(err)
	}
	h := p.headers
	var frames []*jxl.Image
	err := jxl.DecodeFrames(p.codestream, h, p.level, func(img *jxl.Image, _ uint32) error {
		frames = append(frames, img)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	refImage := readNPY(t, readFile(t, filepath.Join(dir, "reference_image.npy")))
	djxlImage := djxlNPY(t, data)
	if len(frames) != len(ref.Frames) || len(frames) != refImage.frames || len(frames) != djxlImage.frames {
		t.Fatalf("%d frames, test.json %d, reference image %d, djxl %d", len(frames), len(ref.Frames), refImage.frames, djxlImage.frames)
	}
	lossy := h.Metadata.XYBEncoded
	for i, img := range frames {
		t.Run(fmt.Sprintf("frame-%d", i), func(t *testing.T) {
			oriented := orientImage(img, h.Metadata.Orientation)
			compareReferenceNPY(t, refImage.frame(i), h, oriented, ref.Frames[i].PeakError)
			// compareDjxl orients the image itself.
			if lossy {
				compareLossy(t, djxlImage.frame(i), h, oriented, jxlLossyTolerance)
			} else {
				compareDjxl(t, djxlImage.frame(i), h, img, 0)
			}
		})
	}

	a, err := jpegxl.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("jpegxl.DecodeAll: %v", err)
	}
	ac, err := jpegxl.DecodeAllConfig(bytes.NewReader(data))
	if err != nil || ac.Config != a.Config || ac.Frames != len(a.Frames) {
		t.Errorf("jpegxl.DecodeAllConfig = %+v, %v, for %d frames of %+v", ac, err, len(a.Frames), a.Config)
	}
	if len(a.Frames) != len(frames) || a.LoopCount != int(h.Metadata.Animation.NumLoops) {
		t.Fatalf("jpegxl.DecodeAll returned %d frames, looped %d times; want %d, %d", len(a.Frames), a.LoopCount, len(frames), h.Metadata.Animation.NumLoops)
	}
	tolerance := int32(0)
	if lossy {
		tolerance = jpegxlLossyTolerance(8)
	}
	for i, f := range a.Frames {
		if want := time.Duration(math.Round(*ref.Frames[i].Duration * 1e9)); f.Duration != want {
			t.Errorf("frame %d of duration %v, want %v", i, f.Duration, want)
		}
		compareJPEGXL(t, f.Image, h, djxlImage.frame(i), tolerance)
	}
}

// orientImage returns img as orientation o of the image headers turns
// it, as djxl does.
func orientImage(img *jxl.Image, o uint32) *jxl.Image {
	w, h := img.Width, img.Height
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := &jxl.Image{Width: ow, Height: oh, Channels: make([]jxl.Samples, len(img.Channels))}
	for c, s := range img.Channels {
		var d jxl.Samples
		if s.Int != nil {
			d.Int = make([]uint16, len(s.Int))
		} else {
			d.Float = make([]float32, len(s.Float))
		}
		for y := range oh {
			for x := range ow {
				sx, sy := orientSource(x, y, w, h, o)
				if s.Int != nil {
					d.Int[y*ow+x] = s.Int[sy*w+sx]
				} else {
					d.Float[y*ow+x] = s.Float[sy*w+sx]
				}
			}
		}
		out.Channels[c] = d
	}
	return out
}

// checkLossyReference compares img, the oriented image of a lossy test
// case of the conformance suite in dir, of headers h, with its reference
// image, ref.png, of the samples of libjxl's decoder rounded to 8 or 16
// bits. A sample may differ from the reference by the peak error that
// test.json gives for the frame, as a fraction of the range, and the
// rounding of each. The colour of a transparent pixel, which the
// reference sets to 0, is not compared.
func checkLossyReference(t *testing.T, dir string, h *jxl.Headers, img *jxl.Image) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "ref.png")); errors.Is(err, os.ErrNotExist) {
		t.Log("the test case has no reference image")
		return
	}
	var ref struct {
		Frames []struct {
			PeakError float64 `json:"peak_error"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "test.json")), &ref); err != nil || len(ref.Frames) != 1 {
		t.Fatalf("test.json of %d frames: %v", len(ref.Frames), err)
	}
	m := readPNG(t, filepath.Join(dir, "ref.png"))
	b := m.Bounds()
	if b.Dx() != img.Width || b.Dy() != img.Height {
		t.Fatalf("reference of %v for an image of %d×%d", b, img.Width, img.Height)
	}
	refHi := 65535.0
	switch m.ColorModel() {
	case color.GrayModel, color.RGBAModel, color.NRGBAModel:
		refHi = 255
	}
	// The reference holds colour that is not multiplied by alpha, which an
	// image of associated alpha is decoded to. Its colour is multiplied by
	// its alpha, whose rounding adds to the tolerance, and is at most 1,
	// so that the colour decoded is compared at most as large as alpha.
	numColor := len(img.Channels) - len(h.Metadata.ExtraChannels)
	alpha := -1
	for i, e := range h.Metadata.ExtraChannels {
		if e.Type == jxl.Alpha && e.AlphaAssociated && alpha < 0 {
			alpha = numColor + i
		}
	}
	for c, s := range img.Channels {
		hi := float64(uint64(1)<<jxlBitDepth(h, numColor, c).BitsPerSample - 1)
		premultiplied := alpha >= 0 && c < numColor
		tolerance := ref.Frames[0].PeakError + 0.5/hi + 0.5/refHi
		if premultiplied {
			tolerance += 0.5 / refHi
		}
		var worst float64
		for i, v := range s.Int {
			x, y := i%img.Width, i/img.Width
			r, g, bl, a := pngSample(m.At(b.Min.X+x, b.Min.Y+y))
			if c < numColor && a == 0 {
				continue
			}
			want := float64([]uint32{r, g, bl, a}[min(c, 3)]) / 65535
			if numColor == 1 && c == 0 {
				want = float64(r) / 65535
			}
			got := float64(v) / hi
			if premultiplied {
				want *= float64(a) / 65535
				alphaHi := float64(uint64(1)<<jxlBitDepth(h, numColor, alpha).BitsPerSample - 1)
				got = min(got, float64(img.Channels[alpha].Int[i])/alphaHi)
			}
			d := math.Abs(got - want)
			if d > tolerance {
				t.Fatalf("channel %d, pixel %d, %d: %d of %d, reference %.6f, beyond the peak error %g", c, x, y, v, int(hi), want, ref.Frames[0].PeakError)
			}
			worst = max(worst, d)
		}
		t.Logf("channel %d: largest difference from the reference %.3g", c, worst)
	}
}

// checkConformanceImage compares img with the reference image in dir.
func checkConformanceImage(t *testing.T, dir string, h *jxl.Headers, img *jxl.Image) {
	t.Helper()
	numColor := len(img.Channels) - len(h.Metadata.ExtraChannels)
	if h.Metadata.BitDepth.FloatingPoint {
		w, ht, want := readPFM(t, readFile(t, filepath.Join(dir, "ref.pfm")))
		if w != img.Width || ht != img.Height || numColor != 3 {
			t.Fatalf("reference of %d×%d for an image of %d×%d with %d colour channels", w, ht, img.Width, img.Height, numColor)
		}
		for c := range 3 {
			if !slices.Equal(img.Channels[c].Float, want[c]) {
				t.Errorf("channel %d differs from the reference image", c)
			}
		}
		return
	}
	m := readPNG(t, filepath.Join(dir, "ref.png"))
	b := m.Bounds()
	if b.Dx() != img.Width || b.Dy() != img.Height {
		t.Fatalf("reference of %v for an image of %d×%d", b, img.Width, img.Height)
	}
	// The reference holds the samples of the PNG file as they are: 8 or
	// 16 bits of grey or colour, and of alpha if it has it. It holds 0 for
	// the colour of a transparent pixel, which is compared with djxl only.
	var depth uint32 = 16
	switch m.ColorModel() {
	case color.GrayModel, color.RGBAModel, color.NRGBAModel:
		depth = 8
	}
	for c, s := range img.Channels {
		bd := jxlBitDepth(h, numColor, c)
		for i, v := range s.Int {
			x, y := i%img.Width, i/img.Width
			r, g, bl, a := pngSample(m.At(b.Min.X+x, b.Min.Y+y))
			if c < numColor && a == 0 {
				continue
			}
			want := []uint32{r, g, bl, a}[min(c, 3)]
			if numColor == 1 && c == 0 {
				want = r
			}
			if depth == 8 {
				want >>= 8
			}
			f := float32(v) * float32(1/float64(uint64(1)<<bd.BitsPerSample-1))
			if got := jxlToInt(f, depth); uint32(got) != want {
				t.Fatalf("channel %d, pixel %d, %d: %d of %d bits is %d of %d, want %d", c, x, y, v, bd.BitsPerSample, got, depth, want)
			}
		}
	}
}

// checkReferenceNPY compares img, the oriented image of a test case of
// the conformance suite in dir, of headers h, with its reference image,
// reference_image.npy: each integer sample with that of the reference
// converted as jxlToInt converts it.
func checkReferenceNPY(t *testing.T, dir string, h *jxl.Headers, img *jxl.Image) {
	t.Helper()
	ref := readNPY(t, readFile(t, filepath.Join(dir, "reference_image.npy")))
	renderReferenceSpots(ref, h)
	compareReferenceNPY(t, ref, h, img, 0)
}

// renderReferenceSpots renders the spot colour channels of ref, the
// reference image of a test case of the conformance suite of headers h,
// into its colour channels, as libjxl's decoder renders them by default
// and jxl.Decode documents it, each in the order of the image metadata:
// a colour sample v becomes m · c + (1 − m) · v in float32, where c is
// the component of the colour of the channel and m its sample times its
// solidity. The reference images hold the colour before spot colours are
// rendered, as djxl --norender_spotcolors decodes it.
func renderReferenceSpots(ref *npyImage, h *jxl.Headers) {
	numColor := ref.channels - len(h.Metadata.ExtraChannels)
	for e, info := range h.Metadata.ExtraChannels {
		if info.Type != jxl.SpotColor {
			continue
		}
		col := info.SpotColor
		for i := 0; i < len(ref.pix); i += ref.channels {
			px := ref.pix[i : i+ref.channels]
			m := float32(col[3] * px[numColor+e])
			for c := range numColor {
				px[c] = float32(m*col[c]) + float32((1-m)*px[c])
			}
		}
	}
}

// compareReferenceNPY compares img as checkReferenceNPY does with ref,
// the first frame of a reference image: each integer sample within
// peakError, as a fraction of the range, of that of the reference
// converted as jxlToInt converts it, and so exactly when peakError is 0.
func compareReferenceNPY(t *testing.T, ref *npyImage, h *jxl.Headers, img *jxl.Image, peakError float64) {
	t.Helper()
	if ref.width != img.Width || ref.height != img.Height || ref.channels != len(img.Channels) {
		t.Fatalf("reference of %d×%d with %d channels for an image of %d×%d with %d", ref.width, ref.height, ref.channels, img.Width, img.Height, len(img.Channels))
	}
	numColor := len(img.Channels) - len(h.Metadata.ExtraChannels)
	for c, s := range img.Channels {
		bd := jxlBitDepth(h, numColor, c)
		if s.Int == nil {
			t.Fatalf("channel %d of floating-point samples", c)
		}
		// Each of the two samples is rounded to an integer.
		var tolerance int32
		if peakError > 0 {
			tolerance = int32(peakError*float64(uint64(1)<<bd.BitsPerSample-1)) + 1
		}
		var worst int32
		for i, v := range s.Int {
			want := jxlToInt(ref.pix[i*ref.channels+c], bd.BitsPerSample)
			if d := int32(v) - want; d < -tolerance || d > tolerance {
				t.Fatalf("channel %d, pixel %d, %d: %d of %d bits, reference %d", c, i%img.Width, i/img.Width, v, bd.BitsPerSample, want)
			} else {
				worst = max(worst, d, -d)
			}
		}
		if worst > 0 {
			t.Logf("channel %d: largest difference from the reference %d of %d bits", c, worst, bd.BitsPerSample)
		}
	}
}

// pngSample returns the samples of a pixel that image/png decoded, not
// premultiplied, at 16 bits.
func pngSample(c color.Color) (r, g, b, a uint32) {
	n := color.NRGBA64Model.Convert(c).(color.NRGBA64)
	return uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)
}

// TestJXLDecodeMalformed decodes truncated and corrupted copies of files
// that cjxl writes losslessly and lossily, VarDCT, with an LF frame and
// lossy Modular, which must return a documented error, or decode, and not
// panic; a truncated copy must return io.ErrUnexpectedEOF.
func TestJXLDecodeMalformed(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		for _, opts := range [][]string{{"-d", "0"}, {"-d", "1"}, {"-d", "1", "--progressive_dc=1"}, {"-d", "1", "-m", "1"}} {
			t.Run(c.Name+"/"+strings.Join(opts, ""), func(t *testing.T) {
				checkDecodeMalformed(t, cjxlEncode(t, t.TempDir(), jxlModularInput(t, c.Image, false), opts...))
			})
		}
	}
}

// checkDecodeMalformed decodes truncated and corrupted copies of the
// codestream of data as TestJXLDecodeMalformed describes.
func checkDecodeMalformed(t *testing.T, data []byte) {
	t.Helper()
	p, err := parseJXL(data)
	if err != nil {
		t.Fatal(err)
	}
	check := func(cs []byte, truncated bool) {
		h, err := jxl.ParseHeaders(cs, p.level)
		if err == nil {
			_, err = jxl.Decode(cs, h, p.level)
		}
		var fe jxl.FormatError
		var ue jxl.UnsupportedError
		switch {
		case errors.Is(err, io.ErrUnexpectedEOF):
		case truncated:
			t.Errorf("%d bytes: returned %v", len(cs), err)
		case err == nil, errors.As(err, &fe), errors.As(err, &ue):
		default:
			t.Errorf("returned %v", err)
		}
	}
	for _, cs := range imagetest.Truncations(p.codestream) {
		check(cs, true)
	}
	for _, cs := range imagetest.Mutations(p.codestream, 1, 300) {
		check(cs, false)
	}
}

// jxlLossyCases are the options of cjxl for the lossy files that
// TestJXLDecodeLossyCjxl decodes: VarDCT at distances from 0.5 to 6 and
// efforts from 1 to 9, with the HF coefficients in several passes, with
// an LF frame of one and of two levels, and lossy Modular, whose frames
// are XYB. Patches, which the package does not decode, are turned off.
var jxlLossyCases = []struct {
	name string
	opts []string
}{
	{"d0.5", []string{"-d", "0.5"}},
	{"d1-e1", []string{"-d", "1", "-e", "1"}},
	{"d1-e3", []string{"-d", "1", "-e", "3"}},
	{"d1", []string{"-d", "1"}},
	{"d1-e9", []string{"-d", "1", "-e", "9"}},
	{"d3", []string{"-d", "3"}},
	{"d6-e5", []string{"-d", "6", "-e", "5"}},
	{"d6-e9", []string{"-d", "6", "-e", "9"}},
	{"progressive", []string{"-d", "1", "-p"}},
	{"qprogressive-ac-d3", []string{"-d", "3", "--qprogressive_ac"}},
	{"lf-frame", []string{"-d", "1", "--progressive_dc=1"}},
	{"lf-frames-2", []string{"-d", "2", "--progressive_dc=2"}},
	{"modular-d1", []string{"-d", "1", "-m", "1"}},
}

// jxlLossyTolerance is the difference, as a fraction of the range, by
// which a colour sample that jxl.Decode decodes from a lossy frame may
// differ from that of djxl, besides the rounding of an integer sample.
// The package reconstructs and filters the channels in float32 as libjxl
// does, but adds some terms in another order, and computes the powers of
// the transfer functions exactly where libjxl approximates them by
// polynomials; the largest difference found is about 6 × 10^-5, in
// 16-bit sRGB samples. An 8-bit sample is then that of djxl, or one more
// or less where djxl's lies within the tolerance of a half.
const jxlLossyTolerance = 1e-4

// checkLossy compares img, which jxl.Decode decoded from data of headers
// h, with the floating-point samples that djxl decodes: a sample of a
// colour channel may differ from djxl's by tolerance, as a fraction of
// the range, and an integer sample by the rounding of half a step more,
// and the extra channels, which lossy files code losslessly, must be
// those of djxl, converted as jxlToInt converts them.
func checkLossy(t *testing.T, data []byte, h *jxl.Headers, img *jxl.Image, tolerance float64) {
	t.Helper()
	compareLossy(t, djxlNPY(t, data), h, img, tolerance)
}

// compareLossy compares img as checkLossy does with ref, the first frame
// of what djxl decodes.
func compareLossy(t *testing.T, ref *npyImage, h *jxl.Headers, img *jxl.Image, tolerance float64) {
	t.Helper()
	if ref.width != img.Width || ref.height != img.Height || ref.channels != len(img.Channels) {
		t.Fatalf("djxl decoded %d×%d with %d channels, jxl.Decode %d×%d with %d", ref.width, ref.height, ref.channels, img.Width, img.Height, len(img.Channels))
	}
	numColor := len(img.Channels) - len(h.Metadata.ExtraChannels)
	for c, s := range img.Channels {
		bd := jxlBitDepth(h, numColor, c)
		hi := float64(uint64(1)<<bd.BitsPerSample - 1)
		limit := tolerance
		if s.Int != nil {
			limit += 0.5 / hi
		}
		var worst, sum float64
		for i := range img.Width * img.Height {
			r := float64(ref.pix[i*ref.channels+c])
			var d float64
			switch {
			case c >= numColor && s.Int != nil:
				if got, want := int32(s.Int[i]), jxlToInt(float32(r), bd.BitsPerSample); got != want {
					t.Fatalf("extra channel %d, sample %d: %d, djxl %d", c-numColor, i, got, want)
				}
			case c >= numColor:
				if got := s.Float[i]; math.Float32bits(got) != math.Float32bits(float32(r)) {
					t.Fatalf("extra channel %d, sample %d: %v, djxl %v", c-numColor, i, got, r)
				}
			case s.Float != nil:
				d = math.Abs(float64(s.Float[i]) - r)
			default:
				d = math.Abs(float64(s.Int[i])/hi - min(max(r, 0), 1))
			}
			if d > limit {
				t.Fatalf("channel %d, pixel %d, %d: differs from djxl's %g by %.3g, more than %.3g", c, i%img.Width, i/img.Width, r, d, limit)
			}
			worst = max(worst, d)
			sum += d
		}
		t.Logf("channel %d: largest difference %.3g, mean %.3g", c, worst, sum/float64(img.Width*img.Height))
	}
}

// TestJXLDecodeLossyCjxl decodes the lossy files that cjxl writes from
// the corpus images, greyscale, RGB and with alpha, in 8 and 16 bits,
// with the options of jxlLossyCases, with jxl.Decode, and compares them
// with what djxl decodes, within the tolerance of checkLossy.
func TestJXLDecodeLossyCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			_, gray := c.Image.(*image.Gray)
			for _, deep := range []bool{false, true} {
				var in []byte
				switch {
				case deep && gray:
					in = jxlGray16Input(t, c.Image)
				default:
					in = jxlModularInput(t, c.Image, deep)
				}
				for _, lc := range jxlLossyCases {
					name := fmt.Sprintf("%d-bit/%s", map[bool]int{false: 8, true: 16}[deep], lc.name)
					t.Run(name, func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), in, lc.opts...)
						p, img, err := decodeJXL(t, data)
						if err != nil {
							t.Fatal(err)
						}
						checkLossy(t, data, p.headers, img, jxlLossyTolerance)
					})
				}
			}
		})
	}
}

// TestJXLDecodeLossyColor decodes the lossy files that cjxl writes from
// PNG files with the colour chunks of jxlColorCases and of BT.709, in 8
// and 16 bits, whose XYB frames jxl.Decode converts to the primaries,
// white point and transfer function of the colour encoding of the
// headers, and compares them with what djxl decodes, within the
// tolerance of checkLossy, or for the PQ and HLG transfer functions, of
// HDR images, of checkJPEGXLDecodeXYBHDR. cjxl replaces an ICC profile that describes
// one of these colour encodings by the encoding when it writes an XYB
// image, so the XYB images of an ICC profile, which are unsupported, are
// those of the conformance suite.
func TestJXLDecodeLossyColor(t *testing.T) {
	src := imagetest.Corpus()[1].Image // photo-rgba
	b := src.Bounds()
	cases := append(slices.Clone(jxlColorCases), struct {
		name  string
		color png.Color
	}{"bt709", png.Color{CICP: &png.CICP{ColorPrimaries: 1, TransferFunction: 1, FullRange: true}}})
	hdr := map[string]jpegxl.Transfer{"pq": jpegxl.TransferPQ, "hlg": jpegxl.TransferHLG}
	for _, cc := range cases {
		for _, depth := range []int{8, 16} {
			t.Run(fmt.Sprintf("%s-%d", cc.name, depth), func(t *testing.T) {
				var px draw.Image = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				if depth == 16 {
					px = image.NewNRGBA64(px.Bounds())
				}
				draw.Draw(px, px.Bounds(), src, b.Min, draw.Src)
				var buf bytes.Buffer
				if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: px, Color: cc.color}, nil); err != nil {
					t.Fatal(err)
				}
				data := cjxlEncode(t, t.TempDir(), buf.Bytes(), "-d", "1")
				p, img, err := decodeJXL(t, data)
				if c := p.headers.Metadata.Color; c.WantICC || c.Primaries == jxl.SRGBPrimaries && c.TransferFunction == jxl.SRGB && !c.HaveGamma {
					t.Fatalf("colour encoding %+v, not that of the colour chunk", c)
				}
				if err != nil {
					t.Fatal(err)
				}
				if tf, ok := hdr[cc.name]; ok {
					checkJPEGXLDecodeXYBHDR(t, data, p.headers, tf)
					return
				}
				checkLossy(t, data, p.headers, img, jxlLossyTolerance)
			})
		}
	}
}

// jxlLayerSamples returns the channels of a frame of w × h pixels of an
// image of headers hd, the colour channels and an alpha channel, of
// samples that vary with seed across the range of their bit depth.
func jxlLayerSamples(hd *jxl.Headers, w, h, seed int) []jxl.Channel {
	n := len(hd.Metadata.ExtraChannels) + 3
	if hd.Metadata.Color.ColorSpace == jxl.Gray {
		n -= 2
	}
	top := int32(1)<<hd.Metadata.BitDepth.BitsPerSample - 1
	chans := make([]jxl.Channel, n)
	for c := range chans {
		pix := make([]int32, w*h)
		for i := range pix {
			x, y := i%w, i/w
			pix[i] = int32((x*(37+c*11)+y*(53+seed*7)+seed*97+c*41)*4099) % (top + 1)
		}
		chans[c] = jxl.Channel{Width: w, Height: h, Pix: pix}
	}
	return chans
}

// TestJXLDecodeFramesLayers decodes animations that jxl.EncodeLayers
// writes, of lossless Modular frames of 8-bit RGB with alpha, with
// jxl.DecodeFrames, which must return the frames that djxl decodes with
// coalescing, sample for sample, with the durations of their headers:
// frames of no duration that are layers of the next, cropped and blended
// onto a frame kept in a slot; a frame that is shown and blended onto
// the slot that it is kept in, which no later frame uses; and one that
// is shown, kept before its colour transform and whose alpha is blended
// onto that slot, which a later frame uses. Both of the last two must
// blend onto what the slot held before them.
func TestJXLDecodeFramesLayers(t *testing.T) {
	const w, h = 40, 30
	hd := jxlEncodeHeaders(w, h, 8, false, true)
	hd.Metadata.Animation = &jxl.AnimationHeader{TicksPerSecondNumerator: 1000, TicksPerSecondDenominator: 1}
	// frame returns set after which the frame has duration d, is the
	// last if last is set and is kept in slot otherwise, and is blended
	// by colour and alpha.
	frame := func(d uint32, last bool, slot uint32, colour, alpha jxl.BlendingInfo, set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.Duration, f.IsLast, f.SaveAsReference = d, last, slot
			f.Blending, f.ExtraChannelBlending[0] = colour, alpha
			if set != nil {
				set(f)
			}
		}
	}
	crop := func(x0, y0 int32, cw, ch uint32) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = x0, y0, cw, ch
		}
	}
	before := func(f *jxl.FrameHeader) { f.SaveBeforeColorTransform = true }
	replace := jxl.BlendingInfo{}
	add := func(slot uint32) jxl.BlendingInfo { return jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: slot} }
	over := func(slot uint32) jxl.BlendingInfo { return jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: slot} }
	for _, tt := range []struct {
		name   string
		layers []func(*jxl.FrameHeader)
	}{
		{"layers", []func(*jxl.FrameHeader){
			frame(5, false, 1, replace, replace, nil),
			frame(0, false, 0, over(1), over(1), crop(5, 3, 20, 15)),
			frame(7, false, 2, over(0), add(0), crop(-4, 10, 30, 30)),
			frame(0, false, 0, over(2), over(2), crop(30, 20, 20, 20)),
			frame(9, true, 0, add(0), over(0), crop(0, 0, 10, 10)),
		}},
		{"shown frame blended onto the slot it is kept in, used by no later frame", []func(*jxl.FrameHeader){
			frame(5, false, 1, replace, replace, nil),
			frame(6, false, 1, add(1), add(1), crop(5, 3, 20, 15)),
			frame(7, true, 0, replace, replace, nil),
		}},
		{"shown frame kept before its colour transform, alpha blended onto its slot", []func(*jxl.FrameHeader){
			frame(5, false, 1, replace, replace, before),
			frame(6, false, 1, replace, add(1), before),
			frame(7, true, 0, replace, add(1), nil),
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var ls []jxl.Layer
			for i, set := range tt.layers {
				f := jxl.LayerHeader(hd)
				set(&f)
				ls = append(ls, jxl.Layer{Header: f, Channels: jxlLayerSamples(hd, int(f.Width), int(f.Height), i+1)})
			}
			data, _, err := jxl.EncodeLayers(hd, ls)
			if err != nil {
				t.Fatal(err)
			}
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			var frames []*jxl.Image
			var durations []uint32
			err = jxl.DecodeFrames(p.codestream, p.headers, p.level, func(img *jxl.Image, d uint32) error {
				frames, durations = append(frames, img), append(durations, d)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			var want []uint32
			for _, l := range ls {
				if l.Header.Duration > 0 || l.Header.IsLast {
					want = append(want, l.Header.Duration)
				}
			}
			if !slices.Equal(durations, want) {
				t.Errorf("durations %v, want %v", durations, want)
			}
			ref := djxlNPY(t, data)
			if ref.frames != len(frames) {
				t.Fatalf("djxl decoded %d frames, jxl.DecodeFrames %d", ref.frames, len(frames))
			}
			for i, img := range frames {
				t.Run(fmt.Sprintf("frame-%d", i), func(t *testing.T) {
					compareDjxl(t, ref.frame(i), p.headers, img, 0)
				})
			}
		})
	}
}

// TestJXLDecodeLayers composites the frames of codestreams that
// jxl.EncodeLayers writes, lossless Modular frames of 8-bit RGB with
// alpha, associated with the colour or not, and of 12-bit greyscale with
// alpha. jxl.Decode must decode the samples that djxl decodes, and so
// must jpegxl.Decode for the 8-bit images, of frames blended by each mode
// onto a frame kept in a reference slot, clamped or not, with the colour
// and the alpha blended by different modes and onto different slots;
// frames cropped inside the canvas, across its edges, larger than it, in
// several groups, and outside it; ReferenceOnly frames; empty slots;
// frames kept as they are blended; and frames kept before their colour
// transform, larger than the canvas, of which a later frame blends onto
// the alpha. A frame blended onto the colour of a frame kept before its
// colour transform, or onto a frame smaller than the canvas, which djxl
// refuses, must return a FormatError.
func TestJXLDecodeLayers(t *testing.T) {
	const w, h = 40, 30
	type layer struct {
		set  func(*jxl.FrameHeader)
		seed int
	}
	keep := func(slot uint32, set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.IsLast, f.SaveAsReference = false, slot
			if set != nil {
				set(f)
			}
		}
	}
	crop := func(x0, y0 int32, cw, ch uint32, set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = x0, y0, cw, ch
			if set != nil {
				set(f)
			}
		}
	}
	blend := func(colour, alpha jxl.BlendingInfo, set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.Blending, f.ExtraChannelBlending[0] = colour, alpha
			if set != nil {
				set(f)
			}
		}
	}
	reference := func(set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.Type = jxl.ReferenceOnly
			if set != nil {
				set(f)
			}
		}
	}
	before := func(f *jxl.FrameHeader) { f.SaveBeforeColorTransform = true }
	type testCase struct {
		name   string
		layers []layer
		want   error
	}
	var cases []testCase
	modes := []struct {
		name  string
		mode  jxl.BlendMode
		clamp bool
	}{
		{"replace", jxl.BlendReplace, false},
		{"add", jxl.BlendAdd, false},
		{"blend", jxl.BlendBlend, false},
		{"blend clamped", jxl.BlendBlend, true},
		{"alpha-weighted add", jxl.BlendAlphaWeightedAdd, false},
		{"alpha-weighted add clamped", jxl.BlendAlphaWeightedAdd, true},
		{"multiply", jxl.BlendMul, false},
		{"multiply clamped", jxl.BlendMul, true},
	}
	for _, m := range modes {
		b := jxl.BlendingInfo{Mode: m.mode, Clamp: m.clamp, Source: 1}
		cases = append(cases, testCase{name: m.name, layers: []layer{
			{keep(1, nil), 1},
			{crop(5, 3, 20, 15, blend(b, b, nil)), 2},
		}})
	}
	cases = append(cases,
		testCase{name: "colour blended, alpha replaced", layers: []layer{
			{keep(1, nil), 1},
			{crop(5, 3, 20, 15, blend(jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}, jxl.BlendingInfo{Source: 1}, nil)), 2},
		}},
		testCase{name: "colour multiplied, alpha added", layers: []layer{
			{keep(1, nil), 1},
			{crop(5, 3, 20, 15, blend(jxl.BlendingInfo{Mode: jxl.BlendMul, Source: 1}, jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 1}, nil)), 2},
		}},
	)
	for _, c := range []struct {
		x0, y0 int32
		cw, ch uint32
	}{{-7, -4, 30, 20}, {25, 20, 30, 20}, {-10, -10, 60, 50}, {-100, -60, 200, 160}, {45, 0, 5, 5}} {
		b := jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 2}
		cases = append(cases, testCase{name: fmt.Sprintf("%d×%d at %d, %d", c.cw, c.ch, c.x0, c.y0), layers: []layer{
			{keep(2, nil), 1},
			{crop(c.x0, c.y0, c.cw, c.ch, blend(b, b, nil)), 2},
		}})
	}
	cases = append(cases,
		testCase{name: "several slots", layers: []layer{
			{keep(1, nil), 1},
			{reference(keep(2, crop(0, 0, 50, 40, nil))), 2},
			{crop(-3, 4, 30, 30, blend(jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}, jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 2}, keep(3, nil))), 3},
			{crop(10, -5, 35, 20, blend(jxl.BlendingInfo{Mode: jxl.BlendAlphaWeightedAdd, Source: 3}, jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 3}, nil)), 4},
		}},
		testCase{name: "empty slot", layers: []layer{
			{keep(1, nil), 1},
			{crop(5, 3, 20, 15, blend(jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 2}, jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 2}, nil)), 2},
		}},
		testCase{name: "kept before the colour transform", layers: []layer{
			{reference(keep(1, before)), 1},
			{keep(2, nil), 2},
			{crop(4, 4, 30, 20, blend(jxl.BlendingInfo{Mode: jxl.BlendMul, Source: 2}, jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}, nil)), 3},
		}},
		// A frame that covers the canvas and replaces its colour may be
		// kept before its colour transform, as it is before it is
		// blended: at its own size, from its top left corner.
		testCase{name: "larger frame kept before the colour transform", layers: []layer{
			{crop(-6, -2, 50, 35, blend(jxl.BlendingInfo{}, jxl.BlendingInfo{Mode: jxl.BlendAdd}, keep(1, before))), 1},
			{crop(0, 0, 20, 10, blend(jxl.BlendingInfo{Mode: jxl.BlendAdd}, jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 1}, nil)), 2},
		}},
		testCase{name: "colour onto a frame kept before the colour transform", layers: []layer{
			{reference(keep(1, before)), 1},
			{crop(5, 3, 20, 15, blend(jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 1}, jxl.BlendingInfo{Mode: jxl.BlendAdd}, nil)), 2},
		}, want: jxl.FormatError("frame blended onto reference slot 1, which holds a frame kept before its colour transform")},
		testCase{name: "alpha onto a smaller frame", layers: []layer{
			{reference(keep(1, crop(0, 0, 20, 30, before))), 1},
			{crop(5, 3, 20, 15, blend(jxl.BlendingInfo{Mode: jxl.BlendAdd}, jxl.BlendingInfo{Mode: jxl.BlendAdd, Source: 1}, nil)), 2},
		}, want: jxl.FormatError(fmt.Sprintf("frame blended onto reference slot 1, which holds a frame of 20×30 smaller than the image of %d×%d", w, h))},
	)
	for _, img := range []struct {
		name          string
		bits          uint32
		gray          bool
		premultiplied bool
	}{
		{"rgba", 8, false, false},
		{"premultiplied", 8, false, true},
		{"gray-12", 12, true, false},
	} {
		hd := jxlEncodeHeaders(w, h, img.bits, img.gray, true)
		hd.Metadata.ExtraChannels[0].AlphaAssociated = img.premultiplied
		for _, tt := range cases {
			t.Run(img.name+"/"+tt.name, func(t *testing.T) {
				var ls []jxl.Layer
				for _, l := range tt.layers {
					f := jxl.LayerHeader(hd)
					l.set(&f)
					ls = append(ls, jxl.Layer{Header: f, Channels: jxlLayerSamples(hd, int(f.Width), int(f.Height), l.seed)})
				}
				data, level, err := jxl.EncodeLayers(hd, ls)
				if err != nil {
					t.Fatal(err)
				}
				if level != 5 {
					t.Fatalf("level %d", level)
				}
				p, got, err := decodeJXL(t, data)
				if tt.want != nil {
					if err != tt.want {
						t.Errorf("returned %v, want %v", err, tt.want)
					}
					dir := t.TempDir()
					writeFile(t, dir, "in.jxl", data)
					if _, err := djxl.tryRun(t, dir, "--quiet", "in.jxl", "out.npy"); err == nil {
						t.Error("djxl decoded the file")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				checkAgainstDjxl(t, data, p.headers, got, 0)
				if img.bits == 8 {
					// jpegxl.Decode scales 12-bit samples to 16 bits,
					// which djxl does not.
					checkJPEGXLDecode(t, data, p.headers, 0)
				}
			})
		}
	}
}

// TestJXLDecodePatchLayers decodes images of lossless Modular frames that
// jxl.EncodeLayers writes, whose frames draw patches from frames kept
// before their colour transform, with jxl.Decode, and compares them with
// what djxl decodes, sample for sample: each blend mode of patches, the
// clamped ones clamped and not, onto every channel and with the colour
// and the extra channels blended differently; patches that overlap, which
// are drawn in order, and that reach the edge of the frame; patches from
// two slots; a frame with patches that is a layer, blended onto the
// canvas and kept; and a frame of patches kept for the patches of a
// later frame. The images are of 8-bit RGB with alpha, premultiplied or
// not, of 12-bit grey with alpha, of RGB without alpha, and of RGB with
// alpha and a depth channel, whose blendings may name either as the
// alpha. Patches from an empty slot, from a frame kept after its colour
// transform and outside the frame of the slot or the frame drawn onto
// must give a FormatError, and djxl must refuse them.
func TestJXLDecodePatchLayers(t *testing.T) {
	const w, h = 40, 30
	type layer struct {
		set  func(*jxl.FrameHeader)
		seed int
		// patches returns the patches of the frame, for an image of n − 1
		// extra channels, or nil.
		patches func(n int) []jxl.Patch
	}
	keep := func(slot uint32, set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.IsLast, f.SaveAsReference = false, slot
			if set != nil {
				set(f)
			}
		}
	}
	crop := func(x0, y0 int32, cw, ch uint32, set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = x0, y0, cw, ch
			if set != nil {
				set(f)
			}
		}
	}
	reference := func(set func(*jxl.FrameHeader)) func(*jxl.FrameHeader) {
		return func(f *jxl.FrameHeader) {
			f.Type = jxl.ReferenceOnly
			if set != nil {
				set(f)
			}
		}
	}
	before := func(f *jxl.FrameHeader) { f.SaveBeforeColorTransform = true }
	// source is a frame of 20 × 15 kept in slot before its colour
	// transform.
	source := func(slot uint32, seed int) layer {
		return layer{reference(keep(slot, crop(0, 0, 20, 15, before))), seed, nil}
	}
	// same returns, for an image of n − 1 extra channels, the blendings
	// of a patch blended by b onto every channel.
	same := func(b jxl.PatchBlending) func(n int) []jxl.PatchBlending {
		return func(n int) []jxl.PatchBlending {
			bs := make([]jxl.PatchBlending, n)
			for i := range bs {
				bs[i] = b
			}
			return bs
		}
	}
	// patches returns the patches of a rectangle of 12 × 8 at 2, 3 of
	// slot, drawn at 5, 4, overlapping at 10, 9 and at the bottom right
	// corner of the frame, each blended as blendings says.
	patches := func(slot uint32, blendings func(n int) []jxl.PatchBlending) func(n int) []jxl.Patch {
		return func(n int) []jxl.Patch {
			b := blendings(n)
			return []jxl.Patch{{Slot: slot, X0: 2, Y0: 3, Width: 12, Height: 8, Positions: []jxl.PatchPosition{
				{X: 5, Y: 4, Blendings: b}, {X: 10, Y: 9, Blendings: b}, {X: w - 12, Y: h - 8, Blendings: b},
			}}}
		}
	}
	type testCase struct {
		name   string
		layers []layer
		// extra is the number of extra channels the case needs, at least.
		extra int
		bad   bool
	}
	var cases []testCase
	modes := []string{"none", "replace", "add", "multiply", "blend above", "blend below", "alpha-weighted add above", "alpha-weighted add below"}
	for m, name := range modes {
		for _, clamp := range []bool{false, true} {
			if clamp && m < 3 {
				continue
			}
			if clamp {
				name += " clamped"
			}
			b := jxl.PatchBlending{Mode: uint8(m), Clamp: clamp}
			cases = append(cases, testCase{name: name, layers: []layer{
				source(1, 1),
				{nil, 2, patches(1, same(b))},
			}})
		}
	}
	// colourAnd returns blendings of colour by c and of each extra
	// channel by e.
	colourAnd := func(c, e jxl.PatchBlending) func(n int) []jxl.PatchBlending {
		return func(n int) []jxl.PatchBlending {
			return append([]jxl.PatchBlending{c}, same(e)(n-1)...)
		}
	}
	cases = append(cases,
		testCase{name: "colour blended above, alpha added", layers: []layer{
			source(1, 1),
			{nil, 2, patches(1, colourAnd(jxl.PatchBlending{Mode: 4}, jxl.PatchBlending{Mode: 2}))},
		}},
		testCase{name: "colour added, alpha blended below", layers: []layer{
			source(1, 1),
			{nil, 2, patches(1, colourAnd(jxl.PatchBlending{Mode: 2}, jxl.PatchBlending{Mode: 5, Clamp: true}))},
		}},
		testCase{name: "colour multiplied, alpha left", layers: []layer{
			source(1, 1),
			{nil, 2, patches(1, colourAnd(jxl.PatchBlending{Mode: 3, Clamp: true}, jxl.PatchBlending{Mode: 0}))},
		}},
		// Added twice, the alpha of the frame exceeds 1, which the
		// clamped modes below clamp.
		testCase{name: "added then weighted below", layers: []layer{
			source(1, 1),
			{nil, 2, func(n int) []jxl.Patch {
				add := same(jxl.PatchBlending{Mode: 2})(n)
				below := same(jxl.PatchBlending{Mode: 7, Clamp: true})(n)
				return []jxl.Patch{
					{Slot: 1, X0: 0, Y0: 0, Width: 20, Height: 15, Positions: []jxl.PatchPosition{{X: 3, Y: 2, Blendings: add}, {X: 6, Y: 5, Blendings: add}}},
					{Slot: 1, X0: 4, Y0: 4, Width: 10, Height: 10, Positions: []jxl.PatchPosition{{X: 8, Y: 6, Blendings: below}, {X: 30, Y: 20, Blendings: below}}},
				}
			}},
		}},
		testCase{name: "two slots", layers: []layer{
			source(1, 1),
			source(2, 3),
			{nil, 2, func(n int) []jxl.Patch {
				return append(patches(2, same(jxl.PatchBlending{Mode: 4}))(n), patches(1, same(jxl.PatchBlending{Mode: 6, Clamp: true}))(n)...)
			}},
		}},
		testCase{name: "patched layer blended and kept", layers: []layer{
			source(1, 1),
			{crop(-4, 6, 36, 20, keep(2, func(f *jxl.FrameHeader) {
				f.Blending = jxl.BlendingInfo{Mode: jxl.BlendBlend}
				for i := range f.ExtraChannelBlending {
					f.ExtraChannelBlending[i] = jxl.BlendingInfo{Mode: jxl.BlendAdd}
				}
			})), 2, func(n int) []jxl.Patch {
				return []jxl.Patch{{Slot: 1, X0: 1, Y0: 1, Width: 16, Height: 12, Positions: []jxl.PatchPosition{
					{X: 0, Y: 0, Blendings: same(jxl.PatchBlending{Mode: 4})(n)},
					{X: 20, Y: 8, Blendings: same(jxl.PatchBlending{Mode: 1})(n)},
				}}}
			}},
			{crop(10, 2, 20, 20, func(f *jxl.FrameHeader) {
				f.Blending = jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 2}
				for i := range f.ExtraChannelBlending {
					f.ExtraChannelBlending[i] = jxl.BlendingInfo{Mode: jxl.BlendBlend, Source: 2}
				}
			}), 3, nil},
		}},
		testCase{name: "patches of patches", layers: []layer{
			source(1, 1),
			{reference(keep(2, crop(0, 0, 30, 20, before))), 3, func(n int) []jxl.Patch {
				return []jxl.Patch{{Slot: 1, X0: 0, Y0: 0, Width: 20, Height: 15, Positions: []jxl.PatchPosition{
					{X: 9, Y: 4, Blendings: same(jxl.PatchBlending{Mode: 5})(n)},
				}}}
			}},
			{nil, 2, patches(2, same(jxl.PatchBlending{Mode: 1}))},
		}},
		testCase{name: "colour by the depth channel", extra: 2, layers: []layer{
			source(1, 1),
			{nil, 2, patches(1, func(n int) []jxl.PatchBlending {
				bs := same(jxl.PatchBlending{Mode: 4, AlphaChannel: 1, Clamp: true})(n)
				bs[1] = jxl.PatchBlending{Mode: 7, AlphaChannel: 1}
				return bs
			})},
		}},
		testCase{name: "empty slot", bad: true, layers: []layer{
			source(1, 1),
			{nil, 2, patches(3, same(jxl.PatchBlending{Mode: 2}))},
		}},
		testCase{name: "kept after the colour transform", bad: true, layers: []layer{
			{reference(keep(1, nil)), 1, nil},
			{nil, 2, patches(1, same(jxl.PatchBlending{Mode: 2}))},
		}},
		testCase{name: "outside the frame of the slot", bad: true, layers: []layer{
			source(1, 1),
			{nil, 2, func(n int) []jxl.Patch {
				return []jxl.Patch{{Slot: 1, X0: 10, Y0: 3, Width: 12, Height: 8, Positions: []jxl.PatchPosition{{X: 0, Y: 0, Blendings: same(jxl.PatchBlending{Mode: 2})(n)}}}}
			}},
		}},
		testCase{name: "outside the frame", bad: true, layers: []layer{
			source(1, 1),
			{nil, 2, func(n int) []jxl.Patch {
				return []jxl.Patch{{Slot: 1, X0: 2, Y0: 3, Width: 12, Height: 8, Positions: []jxl.PatchPosition{{X: w - 11, Y: 0, Blendings: same(jxl.PatchBlending{Mode: 2})(n)}}}}
			}},
		}},
	)
	for _, img := range []struct {
		name          string
		bits          uint32
		gray, alpha   bool
		premultiplied bool
		extra         []jxl.ExtraChannelInfo
	}{
		{"rgba", 8, false, true, false, nil},
		{"premultiplied", 8, false, true, true, nil},
		{"gray-12", 12, true, true, false, nil},
		{"rgb", 8, false, false, false, nil},
		{"rgba-depth", 8, false, true, false, []jxl.ExtraChannelInfo{{Type: jxl.Depth, BitDepth: jxl.BitDepth{BitsPerSample: 8}, CFAChannel: 1}}},
	} {
		hd := jxlEncodeHeaders(w, h, img.bits, img.gray, img.alpha, img.extra...)
		if img.alpha {
			hd.Metadata.ExtraChannels[0].AlphaAssociated = img.premultiplied
		}
		n := 1 + len(hd.Metadata.ExtraChannels)
		for _, tt := range cases {
			if n-1 < tt.extra {
				continue
			}
			t.Run(img.name+"/"+tt.name, func(t *testing.T) {
				var ls []jxl.Layer
				for _, l := range tt.layers {
					f := jxl.LayerHeader(hd)
					if l.set != nil {
						l.set(&f)
					}
					var ps []jxl.Patch
					if l.patches != nil {
						ps = l.patches(n)
						f.Flags = jxl.FlagPatches
					}
					ls = append(ls, jxl.Layer{Header: f, Channels: jxlLayerSamples(hd, int(f.Width), int(f.Height), l.seed), Patches: ps})
				}
				data, _, err := jxl.EncodeLayers(hd, ls)
				if err != nil {
					t.Fatal(err)
				}
				p, got, err := decodeJXL(t, data)
				if tt.bad {
					var fe jxl.FormatError
					if !errors.As(err, &fe) {
						t.Errorf("returned %v, want a FormatError", err)
					}
					dir := t.TempDir()
					writeFile(t, dir, "in.jxl", data)
					if _, err := djxl.tryRun(t, dir, "--quiet", "in.jxl", "out.npy"); err == nil {
						t.Error("djxl decoded the file")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				checkAgainstDjxl(t, data, p.headers, got, 0)
				if img.bits == 8 && len(img.extra) == 0 {
					checkJPEGXLDecode(t, data, p.headers, 0)
				}
			})
		}
	}
}

// jxlYCbCrSamples returns the channels of a frame of header f in YCbCr
// of an image of headers hd: Cb, Y and Cr at the chroma subsampling of f,
// and then each extra channel at the size of the frame, of samples that
// vary with seed. Y takes the lower half of the range of the bit depth,
// and Cb and Cr its lower quarter, so that R, G and B, which offset Y by
// half the range, are spread across it and above it.
func jxlYCbCrSamples(hd *jxl.Headers, f *jxl.FrameHeader, seed int) []jxl.Channel {
	w, h := int(f.Width), int(f.Height)
	top := int32(1)<<hd.Metadata.BitDepth.BitsPerSample - 1
	chans := make([]jxl.Channel, 3+len(hd.Metadata.ExtraChannels))
	for c := range chans {
		cw, ch, hi := w, h, top
		if c < 3 {
			hs, vs := f.ChromaSubsampling.HShift(c), f.ChromaSubsampling.VShift(c)
			cw, ch = (w+1<<hs-1)>>hs, (h+1<<vs-1)>>vs
			hi = top / 4
			if c == 1 {
				hi = top / 2
			}
		}
		pix := make([]int32, cw*ch)
		for i := range pix {
			x, y := i%cw, i/cw
			pix[i] = int32((x*(37+c*11)+y*(53+seed*7)+seed*97+c*41)*4099) % (hi + 1)
		}
		chans[c] = jxl.Channel{Width: cw, Height: ch, Pix: pix}
	}
	return chans
}

// TestJXLDecodeModularYCbCr decodes lossless Modular frames in YCbCr that
// jxl.EncodeLayers writes: of 8-bit RGB with alpha at each chroma
// subsampling, in one group and in several, with the restoration
// filters, which apply after the chroma is upsampled, and of 8-bit
// greyscale, which takes R, and 16-bit RGB. jxl.DecodeFloat must decode
// the samples that djxl decodes, before they are clamped, within 10^-6,
// which the rounding of float32 and libjxl's fused multiply-adds leave,
// and jxl.Decode and jpegxl.Decode them rounded and clamped.
func TestJXLDecodeModularYCbCr(t *testing.T) {
	for _, tt := range []struct {
		name    string
		w, h    int
		bits    uint32
		gray    bool
		cs      jxl.ChromaSubsampling
		filters bool
	}{
		{"4:4:4", 40, 30, 8, false, jxl.ChromaSubsampling{}, false},
		{"4:2:0", 41, 31, 8, false, jxl.ChromaSubsampling{0, 1, 0}, false},
		{"4:2:2", 41, 31, 8, false, jxl.ChromaSubsampling{0, 2, 0}, false},
		{"4:4:0", 41, 31, 8, false, jxl.ChromaSubsampling{0, 3, 0}, false},
		{"4:2:0 in groups", 601, 403, 8, false, jxl.ChromaSubsampling{0, 1, 0}, false},
		{"4:2:2 in groups", 601, 403, 8, false, jxl.ChromaSubsampling{0, 2, 0}, false},
		{"4:2:0 with restoration filters", 41, 31, 8, false, jxl.ChromaSubsampling{0, 1, 0}, true},
		{"4:2:0 greyscale", 41, 31, 8, true, jxl.ChromaSubsampling{0, 1, 0}, false},
		{"4:2:2 16-bit", 41, 31, 16, false, jxl.ChromaSubsampling{0, 2, 0}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hd := jxlEncodeHeaders(tt.w, tt.h, tt.bits, tt.gray, true)
			f := jxl.LayerHeader(hd)
			f.ColorTransform, f.ChromaSubsampling = jxl.ColorTransformYCbCr, tt.cs
			if tt.filters {
				f.Filter.Gaborish, f.Filter.EPFIterations = true, 2
			}
			data, _, err := jxl.EncodeLayers(hd, []jxl.Layer{{Header: f, Channels: jxlYCbCrSamples(hd, &f, 1)}})
			if err != nil {
				t.Fatal(err)
			}
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			if fr := p.frames[0].Header; fr.ColorTransform != jxl.ColorTransformYCbCr || fr.ChromaSubsampling != tt.cs {
				t.Fatalf("frame of colour transform %d and chroma subsampling %v", fr.ColorTransform, fr.ChromaSubsampling)
			}
			ref := djxlNPY(t, data)
			fimg, err := jxl.DecodeFloat(p.codestream, p.headers, p.level)
			if err != nil {
				t.Fatal(err)
			}
			compareLossy(t, ref, p.headers, fimg, 1e-6)
			img, err := jxl.Decode(p.codestream, p.headers, p.level)
			if err != nil {
				t.Fatal(err)
			}
			compareLossy(t, ref, p.headers, img, 1e-6)
			checkJPEGXLDecode(t, data, p.headers, 1)
		})
	}
}
