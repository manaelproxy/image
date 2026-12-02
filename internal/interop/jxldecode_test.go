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
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/hdrpng"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
)

// npyImage is an image that djxl writes as a NumPy array: the samples of
// its first frame, each a float32 of every channel of each pixel, row by
// row, with the colour channels first and the extra channels after them.
type npyImage struct {
	width, height, channels int
	pix                     []float32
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
	img := &npyImage{height: shape[1], width: shape[2], channels: shape[3]}
	body := data[10+n:]
	count := img.width * img.height * img.channels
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
// render pipeline.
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
// headers h, with what djxl decodes from data: each floating-point sample
// exactly, as its bits, and each integer sample with that of djxl
// converted as jxlToInt converts it. A channel of channels lists the
// channels whose integer samples may differ from djxl's by tolerance;
// the rest must be equal.
func checkAgainstDjxl(t *testing.T, data []byte, h *jxl.Headers, img *jxl.Image, tolerance int32, channels ...int) {
	t.Helper()
	if h.Metadata.Orientation != 1 {
		t.Fatalf("orientation %d, which djxl applies", h.Metadata.Orientation)
	}
	ref := djxlNPY(t, data)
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
	if err := png.Encode(&buf, g); err != nil {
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

// jxlLossyConformance are the test cases of the conformance suite whose
// lossy frame jxl.Decode decodes. Each is 8 bits. The others hold
// several frames, patches, noise or upsampled colour channels, or are XYB
// images of an ICC profile, as grayscale is, which only a colour
// management system converts to.
var jxlLossyConformance = []string{
	"alpha_premultiplied",  // VarDCT in XYB, with premultiplied alpha
	"bench_oriented_brg",   // a recompressed JPEG file of YCbCr, oriented
	"bench_oriented_brg_5", // the same at level 5
	"bicycles",             // lossy Modular in XYB
	"cafe",                 // a recompressed JPEG file of YCbCr
	"cafe_5",               // the same at level 5
	"grayscale_jpeg",       // a recompressed JPEG file of grey
	"grayscale_jpeg_5",     // the same at level 5
	"opsin_inverse",        // VarDCT with a custom inverse XYB transform
	"opsin_inverse_5",      // the same at level 5
}

// TestJXLDecodeConformance decodes the bitstreams of the libjxl
// conformance suite. Those of jxlDecodeConformance must match the
// reference image of their test case, ref.pfm for floating-point samples
// and otherwise ref.png, into which each integer sample is converted as
// jxlToInt converts it, and the samples that djxl decodes. Those of
// jxlLossyConformance, oriented as their headers say, must match the
// samples that djxl decodes within the tolerance of
// TestJXLDecodeLossyCjxl, and their reference image, if they have one,
// within the peak error that their test case allows. The others must
// return an UnsupportedError.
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
			if !lossy && !slices.Contains(jxlDecodeConformance, name) {
				var ue jxl.UnsupportedError
				if !errors.As(err, &ue) {
					t.Fatalf("returned %v, want an UnsupportedError", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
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
	ref := djxlNPY(t, data)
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
						data := cjxlEncode(t, t.TempDir(), in, append([]string{"--patches=0"}, lc.opts...)...)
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
// tolerance of checkLossy. The PQ and HLG transfer functions, of HDR
// images, are unsupported. cjxl replaces an ICC profile that describes
// one of these colour encodings by the encoding when it writes an XYB
// image, so the XYB images of an ICC profile, which are unsupported, are
// those of the conformance suite.
func TestJXLDecodeLossyColor(t *testing.T) {
	src := imagetest.Corpus()[1].Image // photo-rgba
	b := src.Bounds()
	cases := append(slices.Clone(jxlColorCases), struct {
		name  string
		color hdrpng.Color
	}{"bt709", hdrpng.Color{CICP: &hdrpng.CICP{ColorPrimaries: 1, TransferFunction: 1, FullRange: true}}})
	unsupported := map[string]string{
		"pq":  "XYB image of the PQ transfer function",
		"hlg": "XYB image of the HLG transfer function",
	}
	for _, cc := range cases {
		for _, depth := range []int{8, 16} {
			t.Run(fmt.Sprintf("%s-%d", cc.name, depth), func(t *testing.T) {
				var px draw.Image = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				if depth == 16 {
					px = image.NewNRGBA64(px.Bounds())
				}
				draw.Draw(px, px.Bounds(), src, b.Min, draw.Src)
				var buf bytes.Buffer
				if err := hdrpng.Encode(&buf, &hdrpng.Image{Pixels: px, Color: cc.color}, nil); err != nil {
					t.Fatal(err)
				}
				data := cjxlEncode(t, t.TempDir(), buf.Bytes(), "-d", "1")
				p, img, err := decodeJXL(t, data)
				if c := p.headers.Metadata.Color; c.WantICC || c.Primaries == jxl.SRGBPrimaries && c.TransferFunction == jxl.SRGB && !c.HaveGamma {
					t.Fatalf("colour encoding %+v, not that of the colour chunk", c)
				}
				if want, ok := unsupported[cc.name]; ok {
					if err != jxl.UnsupportedError(want) {
						t.Fatalf("returned %v, want an UnsupportedError for %s", err, want)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				checkLossy(t, data, p.headers, img, jxlLossyTolerance)
			})
		}
	}
}
