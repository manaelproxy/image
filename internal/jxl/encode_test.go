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
	"image/color"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// encoderCorpus returns the corpus images that the encoder's corpus tests
// encode: all of them, or under the race detector, the first of each kind
// cut to at most 64 × 64. The encoder starts no goroutines, so the race
// detector can find only data shared between tests running in parallel,
// which a few small images reach as well as the whole corpus, and it
// makes the encoder ten times as slow.
func encoderCorpus() []imagetest.Case {
	corpus := imagetest.Corpus()
	if !raceEnabled {
		return corpus
	}
	var cs []imagetest.Case
	for _, c := range corpus {
		if slices.ContainsFunc(cs, func(d imagetest.Case) bool { return d.Kind == c.Kind }) {
			continue
		}
		b := c.Image.Bounds()
		r := image.Rectangle{b.Min, b.Min.Add(image.Pt(64, 64))}.Intersect(b)
		c.Image = c.Image.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(r)
		cs = append(cs, c)
	}
	return cs
}

func TestEncodeModularCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		b := c.Image.Bounds()
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			for _, bits := range []int{8, 16} {
				// The 16-bit images check on the smaller images what the
				// larger ones would take as long again to, and are left
				// out under the race detector.
				if bits == 16 && (b.Dx()*b.Dy() > 256*256 || raceEnabled) {
					continue
				}
				t.Run(fmt.Sprint(bits), func(t *testing.T) {
					h, chans := corpusImage(t, c, bits == 16)
					level := 5
					if bits == 16 {
						level = 10
					}
					parsed := encodeRoundTrip(t, h, chans, level)
					if parsed.Metadata.Modular16BitBuffers != (bits == 8) {
						t.Errorf("Modular16BitBuffers %v", parsed.Metadata.Modular16BitBuffers)
					}
				})
			}
		})
	}
}

// TestEncodeModularDecode decodes an encoded image to its samples with
// Decode.
func TestEncodeModularDecode(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	h := encodeHeadersOf(19, 7, srgb, 8, defaultExtraChannelInfo)
	sz := image.Pt(19, 7)
	chans := rampChannels(rng, 8, sz, sz, sz, sz)
	out, level, err := EncodeModular(h, chans, nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseHeaders(out, level)
	if err != nil {
		t.Fatal(err)
	}
	img, err := Decode(out, parsed, level)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range chans {
		for j, v := range c.Pix {
			if got := img.Channels[i].Int[j]; int32(got) != v {
				t.Fatalf("channel %d: sample %d at %d, want %d", i, got, j, v)
			}
		}
	}
}

func TestEncodeModularErrors(t *testing.T) {
	rgb := func() (*Headers, []Channel) {
		h := encodeHeadersOf(4, 3, srgb, 8)
		sz := image.Pt(4, 3)
		return h, rampChannels(rand.New(rand.NewPCG(7, 8)), 8, sz, sz, sz)
	}
	// withExtra adds the extra channel e and a channel of samples for it.
	withExtra := func(e ExtraChannelInfo) func(h *Headers, c []Channel) []Channel {
		return func(h *Headers, c []Channel) []Channel {
			h.Metadata.ExtraChannels = []ExtraChannelInfo{e}
			return append(c, c[0])
		}
	}
	alpha17 := defaultExtraChannelInfo
	alpha17.BitDepth.BitsPerSample = 17
	longName := defaultExtraChannelInfo
	longName.Name = string(make([]byte, 1072))
	shifted := defaultExtraChannelInfo
	shifted.DimShift = 9
	spot := defaultExtraChannelInfo
	spot.Type = SpotColor
	spot.SpotColor[0] = 0.1
	cases := []struct {
		name        string
		change      func(h *Headers, chans []Channel) []Channel
		unsupported bool
	}{
		{"xyb", func(h *Headers, c []Channel) []Channel { h.Metadata.XYBEncoded = true; return c }, true},
		{"xyb-color", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.ColorSpace = XYB; return c }, true},
		{"float", func(h *Headers, c []Channel) []Channel {
			h.Metadata.BitDepth = BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
			return c
		}, true},
		{"17-bit", func(h *Headers, c []Channel) []Channel { h.Metadata.BitDepth.BitsPerSample = 17; return c }, true},
		{"0-bit", func(h *Headers, c []Channel) []Channel { h.Metadata.BitDepth.BitsPerSample = 0; return c }, true},
		{"17-bit-alpha", withExtra(alpha17), true},
		{"preview", func(h *Headers, c []Channel) []Channel {
			h.Metadata.Preview = &Dimensions{Width: 1, Height: 1}
			return c
		}, true},
		{"animation", func(h *Headers, c []Channel) []Channel { h.Metadata.Animation = &AnimationHeader{}; return c }, true},
		{"extensions", func(h *Headers, c []Channel) []Channel { h.Metadata.Extensions = 1; return c }, true},
		{"beyond-level-5", func(h *Headers, c []Channel) []Channel { h.Size.Width = 1<<18 + 1; return c }, true},
		{"opsin", func(h *Headers, c []Channel) []Channel { h.Transform.OpsinInverse = &OpsinInverseMatrix{}; return c }, false},
		{"empty", func(h *Headers, c []Channel) []Channel { h.Size.Width = 0; return c }, false},
		{"orientation", func(h *Headers, c []Channel) []Channel { h.Metadata.Orientation = 0; return c }, false},
		{"intrinsic-size", func(h *Headers, c []Channel) []Channel { h.Metadata.IntrinsicSize = &Dimensions{}; return c }, false},
		{"enum", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.TransferFunction = 100; return c }, false},
		{"gamma", func(h *Headers, c []Channel) []Channel {
			h.Metadata.Color.HaveGamma = true
			h.Metadata.Color.Gamma = 1 << 24
			return c
		}, false},
		{"chromaticity", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.Red.X = 1 << 23; return c }, false},
		{"no-icc", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.WantICC = true; return c }, false},
		{"icc-unwanted", func(h *Headers, c []Channel) []Channel { h.ICC = []byte{1}; return c }, false},
		{"tone-mapping", func(h *Headers, c []Channel) []Channel { h.Metadata.ToneMapping.IntensityTarget = 0.1; return c }, false},
		{"tone-mapping-invalid", func(h *Headers, c []Channel) []Channel { h.Metadata.ToneMapping.IntensityTarget = -1; return c }, false},
		{"upsampling-weights", func(h *Headers, c []Channel) []Channel { h.Transform.Upsampling2 = []float32{0.1}; return c }, false},
		{"not-default", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.Gamma = 5; return c }, false},
		{"extra-name", withExtra(longName), false},
		{"extra-shift", withExtra(shifted), false},
		{"spot-color", withExtra(spot), false},
		{"too-many-extra-channels", func(h *Headers, c []Channel) []Channel {
			// One more than the U32 of their number codes, and each
			// valid.
			h.Metadata.ExtraChannels = make([]ExtraChannelInfo, 4097)
			for i := range h.Metadata.ExtraChannels {
				h.Metadata.ExtraChannels[i] = defaultExtraChannelInfo
				c = append(c, c[0])
			}
			return c
		}, false},
		{"257-extra-channels", func(h *Headers, c []Channel) []Channel {
			h.Metadata.ExtraChannels = make([]ExtraChannelInfo, 257)
			for i := range h.Metadata.ExtraChannels {
				h.Metadata.ExtraChannels[i] = defaultExtraChannelInfo
				c = append(c, c[0])
			}
			return c
		}, false},
		{"missing-channel", func(h *Headers, c []Channel) []Channel { return c[:2] }, false},
		{"extra-channel", func(h *Headers, c []Channel) []Channel { return append(c, c[0]) }, false},
		{"width", func(h *Headers, c []Channel) []Channel { c[1].Width = 3; return c }, false},
		{"samples", func(h *Headers, c []Channel) []Channel { c[2].Pix = c[2].Pix[1:]; return c }, false},
		{"negative", func(h *Headers, c []Channel) []Channel { c[0].Pix[5] = -1; return c }, false},
		{"too-large", func(h *Headers, c []Channel) []Channel { c[1].Pix[0] = 256; return c }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, chans := rgb()
			chans = c.change(h, chans)
			out, _, err := EncodeModular(h, chans, nil)
			if err == nil {
				t.Fatalf("no error, %d bytes", len(out))
			}
			var u UnsupportedError
			if errors.As(err, &u) != c.unsupported {
				t.Errorf("error %v, want unsupported %v", err, c.unsupported)
			}
		})
	}
}

// TestEncodeModularLeavesArguments checks that the encoder changes
// neither the headers nor the channels that it is given.
func TestEncodeModularLeavesArguments(t *testing.T) {
	h := encodeHeadersOf(6, 6, srgb, 8)
	h.Len = 99
	sz := image.Pt(6, 6)
	chans := rampChannels(rand.New(rand.NewPCG(9, 9)), 8, sz, sz, sz)
	before := *h
	pix := append([]int32(nil), chans[0].Pix...)
	if _, _, err := EncodeModular(h, chans, nil); err != nil {
		t.Fatal(err)
	}
	if h.Len != 99 || h.Metadata.Modular16BitBuffers || !sameHeaders(h, &before) {
		t.Errorf("headers changed to %+v", h)
	}
	for i, v := range pix {
		if chans[0].Pix[i] != v {
			t.Fatal("channel changed")
		}
	}
}

// TestEncodeModularOptions checks that EncodeModular writes groups of the
// size that its options give, and refuses another size.
func TestEncodeModularOptions(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	h, chans := imageChannels(rng, 600, 5, graySRGB, 8)
	out, level, err := EncodeModular(h, chans, &ModularOptions{GroupDim: 512})
	if err != nil {
		t.Fatal(err)
	}
	if fr := encodedFrame(t, out, level); fr.Dimensions.GroupDim != 512 || len(fr.Sections) != 2+1+2 {
		t.Errorf("groups of %d in %d sections, want 512 in 5", fr.Dimensions.GroupDim, len(fr.Sections))
	}
	for _, dim := range []int{-1, 64, 300, 2048} {
		if _, _, err := EncodeModular(h, chans, &ModularOptions{GroupDim: dim}); err == nil {
			t.Errorf("groups of %d encoded", dim)
		}
	}
}

// TestEncodeImageCorpus encodes the images of encoderCorpus with
// EncodeImage, in groups of the size that the encoder chooses, 0, and of
// 128 for an image larger than one, and checks that Decode returns its
// samples.
func TestEncodeImageCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		b := c.Image.Bounds()
		for _, dim := range []int{0, 128} {
			if dim != 0 && max(b.Dx(), b.Dy()) <= dim {
				continue
			}
			t.Run(fmt.Sprintf("%s/%d", c.Name, dim), func(t *testing.T) {
				t.Parallel()
				straight := straightAlpha(c.Image.ColorModel())
				want := wantImage(c.Image, straight)
				e := encodeImage(t, c.Image, &ModularOptions{GroupDim: dim})
				m := &e.headers.Metadata
				alpha := len(m.ExtraChannels) == 1
				if alpha == imagetest.Opaque(c.Image) {
					t.Errorf("alpha %v for an image opaque %v", alpha, !alpha)
				}
				level := 5
				if m.BitDepth.BitsPerSample == 16 {
					level = 10
				}
				e.check(t, want, b.Dx(), b.Dy(), m.Color.ColorSpace == Gray, alpha, alpha && !straight, m.BitDepth.BitsPerSample, level)
			})
		}
	}
}

// bigImage is an image of the given bounds whose pixels are never read.
type bigImage struct{ r image.Rectangle }

func (m bigImage) ColorModel() color.Model { return color.RGBAModel }
func (m bigImage) Bounds() image.Rectangle { return m.r }
func (m bigImage) At(x, y int) color.Color { panic("pixel read") }

// addressSpaceImage is within the size that level 5 allows, but has more
// samples than maxImageSamples, which only an int of 32 bits reaches, so
// that EncodeImage and EncodeLossyImage return errAddressSpace before
// they read a pixel: 2^27 pixels of four samples of 4 bytes.
var addressSpaceImage = bigImage{image.Rect(0, 0, 1<<14, 1<<13)}

// errAddressSpace is the error for an image of more samples than
// maxImageSamples.
var errAddressSpace = UnsupportedError("image too large for the address space")

// failingWriter fails every write.
type failingWriter struct{}

var errWrite = errors.New("write failed")

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestEncodeImageErrors(t *testing.T) {
	px := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	type errorCase struct {
		name string
		m    image.Image
		opts *ModularOptions
		want error
	}
	cases := []errorCase{
		{name: "nil", m: nil, want: errEmptyImage},
		{name: "empty", m: image.NewNRGBA(image.Rect(4, 4, 4, 9)), want: errEmptyImage},
		{name: "inverted", m: bigImage{image.Rectangle{image.Pt(5, 5), image.Pt(1, 9)}}, want: errEmptyImage},
		{name: "too-wide", m: bigImage{image.Rect(0, 0, 1<<18+1, 1)}, want: errBeyondLevel5},
		{name: "too-high", m: bigImage{image.Rect(-1, -1, 0, 1<<18)}, want: errBeyondLevel5},
		{name: "too-many-pixels", m: bigImage{image.Rect(0, 0, 1<<14+1, 1<<14)}, want: errBeyondLevel5},
		{name: "uniform", m: image.NewUniform(color.White), want: errBeyondLevel5},
		{name: "group-size", m: px, opts: &ModularOptions{GroupDim: 64}},
	}
	if strconv.IntSize == 32 {
		cases = append(cases, errorCase{name: "address-space", m: addressSpaceImage, want: errAddressSpace})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := EncodeImage(&buf, c.m, c.opts)
			switch {
			case err == nil:
				t.Fatal("no error")
			case c.want != nil && !errors.Is(err, c.want):
				t.Fatalf("error %v, want %v", err, c.want)
			}
			if buf.Len() != 0 {
				t.Errorf("%d bytes written with an error", buf.Len())
			}
		})
	}
	for _, m := range []image.Image{px, image.NewNRGBA64(px.Rect)} {
		m.(interface{ Set(int, int, color.Color) }).Set(1, 1, color.NRGBA64{1, 2, 3, 4})
		if err := EncodeImage(failingWriter{}, m, nil); !errors.Is(err, errWrite) {
			t.Errorf("%T: error %v, want that of the writer", m, err)
		}
	}
}

// lossyPSNR gives, for each quality at which the tests encode images with
// EncodeLossyImage, the least PSNR of the colour channels that each image
// of the corpus decodes to. Each is 1 to 2 dB below the least that the
// encoder reaches on the corpus, which the illustrations and the binary
// alpha mask set: every varblock is a DCT8 of the same quantisation, with
// no filter, so that sharp edges ring, and the dead zone of quantizeHF
// sets small coefficients to 0, trading error for size.
// alpha-transparent, whose colour, under alpha 0 everywhere, is noise, is
// not held to them.
var lossyPSNR = []struct {
	quality int
	psnr    float64
}{
	{1, 15},
	{10, 18},
	{50, 23},
	{75, 26},
	{90, 29},
	{100, 38},
}

// encodeLossy encodes m with EncodeLossyImage and the options opts, and
// decodes the file it writes with decodeFile.
func encodeLossy(t testing.TB, m image.Image, opts *LossyOptions) *encodedImage {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeLossyImage(&buf, m, opts); err != nil {
		t.Fatalf("EncodeLossyImage: %v", err)
	}
	return decodeFile(t, buf.Bytes())
}

// checkLossy checks that e is an XYB image of the samples want, read as
// EncodeLossyImage reads them, with the headers that check checks, whose
// alpha decodes exactly, and returns the PSNR of its colour channels
// against the colour of want, in decibels, the peak that of 16 bits.
func (e *encodedImage) checkLossy(t *testing.T, want [4][]uint16, width, height int, gray, alpha, associated bool, bits uint32, level int) float64 {
	t.Helper()
	if !e.headers.Metadata.XYBEncoded {
		t.Error("not XYB encoded")
	}
	chans := e.checkHeaders(t, want, width, height, gray, alpha, associated, bits, level)
	scale := uint16(1)
	if bits == 8 {
		scale = 257
	}
	numColor := len(chans)
	if alpha {
		numColor--
		got := e.img.Channels[numColor].Int
		for j, v := range chans[numColor] {
			if got[j]*scale != v {
				t.Fatalf("alpha %d at (%d, %d), want %d", got[j], j%width, j/width, v/scale)
			}
		}
	}
	var sum float64
	for i, w := range chans[:numColor] {
		got := e.img.Channels[i].Int
		for j, v := range w {
			d := float64(got[j]*scale) - float64(v)
			sum += d * d
		}
	}
	mse := sum / float64(numColor*width*height)
	if mse == 0 {
		return math.Inf(1)
	}
	return 10 * math.Log10(0xffff*0xffff/mse)
}

// TestEncodeLossyImageCorpus encodes the images of encoderCorpus with
// EncodeLossyImage at each quality of lossyPSNR and checks that Decode
// returns an image whose alpha is that of the image and whose colour is
// within the PSNR given for the quality.
func TestEncodeLossyImageCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		for _, q := range lossyPSNR {
			t.Run(fmt.Sprintf("%s/%d", c.Name, q.quality), func(t *testing.T) {
				t.Parallel()
				b := c.Image.Bounds()
				straight := straightAlpha(c.Image.ColorModel())
				want := wantImage(c.Image, straight)
				e := encodeLossy(t, c.Image, &LossyOptions{Quality: q.quality})
				m := &e.headers.Metadata
				alpha := len(m.ExtraChannels) == 1
				if alpha == imagetest.Opaque(c.Image) {
					t.Errorf("alpha %v for an image opaque %v", alpha, !alpha)
				}
				level := 5
				if m.BitDepth.BitsPerSample == 16 && alpha {
					level = 10
				}
				psnr := e.checkLossy(t, want, b.Dx(), b.Dy(), m.Color.ColorSpace == Gray, alpha, alpha && !straight, m.BitDepth.BitsPerSample, level)
				if psnr < q.psnr && c.Name != "alpha-transparent" {
					t.Errorf("PSNR %.2f dB, want at least %g", psnr, q.psnr)
				}
			})
		}
	}
}

// TestEncodeLossyImage encodes images of each type that EncodeLossyImage
// reads, of odd bounds that do not start at the origin, in one group and
// in several, and checks the headers and the alpha that Decode returns,
// and that the colour is within a PSNR of 29 dB at quality 90, as
// lossyPSNR requires of the corpus. An image is greyscale and has alpha
// as its samples say.
func TestEncodeLossyImage(t *testing.T) {
	r := image.Rect(-3, 2, 14, 11)
	big := image.Rect(5, -7, 5+301, -7+263)
	smooth := func(x, y, c int) uint16 {
		return uint16(0x8000 + 0x6000*math.Sin(float64(x*(3+c)+y*(5-c))/40))
	}
	gray := image.NewGray(r)
	deepGray := image.NewGray16(r)
	nrgba := image.NewNRGBA(big)
	rgba := image.NewRGBA(r)
	deepNRGBA := image.NewNRGBA64(big)
	rgba64 := image.NewRGBA64(r)
	opaque := image.NewRGBA(big)
	tall := image.NewRGBA(image.Rect(0, 0, 3, 2049))
	for y := range 2049 {
		for x := range 3 {
			tall.SetRGBA(x, y, color.RGBA{uint8(smooth(x, y, 0) >> 8), uint8(smooth(x, y, 1) >> 8), uint8(smooth(x, y, 2) >> 8), 255})
		}
	}
	for y := big.Min.Y; y < big.Max.Y; y++ {
		for x := big.Min.X; x < big.Max.X; x++ {
			v := [3]uint16{smooth(x, y, 0), smooth(x, y, 1), smooth(x, y, 2)}
			a := uint16((x*7 + y*3) % 256 * 257)
			if (x+y)%5 == 0 {
				a = 0
			}
			gray.SetGray(x, y, color.Gray{uint8(v[0] >> 8)})
			deepGray.SetGray16(x, y, color.Gray16{v[0] | 1})
			// The colour of every pixel, those of alpha 0 included.
			nrgba.SetNRGBA(x, y, color.NRGBA{uint8(v[0] >> 8), uint8(v[1] >> 8), uint8(v[2] >> 8), uint8(a >> 8)})
			deepNRGBA.SetNRGBA64(x, y, color.NRGBA64{v[0], v[1], v[2], a | 1})
			p := uint32(a >> 8)
			rgba.SetRGBA(x, y, color.RGBA{uint8(uint32(v[0]>>8) * p / 255), uint8(uint32(v[1]>>8) * p / 255), uint8(uint32(v[2]>>8) * p / 255), uint8(p)})
			rgba64.SetRGBA64(x, y, color.RGBA64{uint16(uint32(v[0]) * uint32(a) / 0xffff), uint16(uint32(v[1]) * uint32(a) / 0xffff), v[2] / 0x100 * uint16(a>>8) / 0x100, a})
			opaque.SetRGBA(x, y, color.RGBA{uint8(v[0] >> 8), uint8(v[1] >> 8), uint8(v[2] >> 8), 255})
		}
	}
	cases := []struct {
		name     string
		m        image.Image
		straight bool
		bits     uint32
		level    int
	}{
		{"gray", gray, false, 8, 5},
		{"gray16", deepGray, false, 16, 5},
		{"nrgba-groups", nrgba, true, 8, 5},
		{"rgba", rgba, false, 8, 5},
		{"nrgba64-groups", deepNRGBA, true, 16, 10},
		{"rgba64", rgba64, false, 16, 10},
		{"opaque-groups", opaque, false, 8, 5},
		{"subimage", nrgba.SubImage(image.Rect(7, 3, 14, 4)), true, 8, 5},
		{"pixel", rgba.SubImage(image.Rect(5, 6, 6, 7)), false, 8, 5},
		// A frame two LF groups high.
		{"opaque-lf-groups", tall, false, 8, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := c.m.Bounds()
			want := wantImage(c.m, c.straight)
			gray, alpha := true, false
			for i := range want[0] {
				gray = gray && want[0][i] == want[1][i] && want[1][i] == want[2][i]
				alpha = alpha || want[3][i] != 0xffff
			}
			e := encodeLossy(t, c.m, &LossyOptions{Quality: 90})
			if psnr := e.checkLossy(t, want, b.Dx(), b.Dy(), gray, alpha, alpha && !c.straight, c.bits, c.level); psnr < 29 {
				t.Errorf("PSNR %.2f dB, want at least 29", psnr)
			}
		})
	}
}

// TestEncodeLossyImageTransparent checks that EncodeLossyImage codes the
// colour of fully transparent pixels of an image whose colour is not
// multiplied by alpha as it codes that of the others.
func TestEncodeLossyImageTransparent(t *testing.T) {
	n := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := 0; i < len(n.Pix); i += 4 {
		copy(n.Pix[i:], []uint8{200, 40, 90, 0})
	}
	n.Pix[3] = 255
	e := encodeLossy(t, n, &LossyOptions{Quality: 100})
	for i, want := range []uint16{200, 40, 90} {
		for j, v := range e.img.Channels[i].Int {
			if d := int(v) - int(want); d < -2 || d > 2 {
				t.Fatalf("channel %d: sample %d at %d, want %d", i, v, j, want)
			}
		}
	}
}

// TestQualityQuantizer checks that the quantiser of every quality can be
// coded, and that its steps of the HF coefficients and of the LF image
// grow, or stay, as the quality falls, within 3% of those that
// qualityQuantizer documents.
func TestQualityQuantizer(t *testing.T) {
	var lastHF, lastLF float64
	for quality := 100; quality >= 1; quality-- {
		q, quant := qualityQuantizer(quality)
		if err := checkQuantization(q, quant); err != nil {
			t.Fatalf("quality %d: %+v, %d: %v", quality, q, quant, err)
		}
		hf := globalScaleDenominator / float64(q.globalScale) / float64(quant)
		lf := globalScaleDenominator / float64(q.globalScale) / float64(q.quantLF)
		if hf < lastHF || lf < lastLF {
			t.Errorf("quality %d: steps of %g and %g, finer than %g and %g at quality %d", quality, hf, lf, lastHF, lastLF, quality+1)
		}
		lastHF, lastLF = hf, lf
		d := qualityDistance(quality)
		wantHF := hfStepPerDistance * d
		wantLF := lfStepPerDistance * math.Pow(d, lfStepExponent)
		if math.Abs(hf/wantHF-1) > 0.03 || math.Abs(lf/wantLF-1) > 0.03 {
			t.Errorf("quality %d: steps of %g and %g, want %g and %g", quality, hf, lf, wantHF, wantLF)
		}
	}
	if d := qualityDistance(100); math.Abs(d-0.1) > 1e-12 {
		t.Errorf("distance %g at quality 100", d)
	}
	if d := qualityDistance(1); math.Abs(d-38.9) > 0.1 {
		t.Errorf("distance %g at quality 1", d)
	}
}

// TestEncodeLossyImageQuality checks that the file that EncodeLossyImage
// writes from a photograph does not grow by more than sizeSlack, and its
// PSNR does not rise by more than psnrSlack, as the quality falls from
// 100 to 1, every 3, and that the options are clamped: nil gives
// DefaultQuality, and a quality out of range the nearest in it. A coarser
// step can bring a coefficient nearer its reconstruction by chance, and
// can make another partition into varblocks cost least, which codes the
// image better or in more bytes: over the photograph, the PSNR rises by
// 0.08 dB from quality 28 to 25, and over the 64 varblocks of the part
// of it that the race detector encodes, by 0.37 dB from quality 28 to 25,
// and the file grows by a byte from quality 64 to 61.
func TestEncodeLossyImageQuality(t *testing.T) {
	m := imagetest.Corpus()[1].Image
	if raceEnabled {
		m = m.(*image.RGBA).SubImage(image.Rect(0, 0, 64, 64))
	}
	b := m.Bounds()
	want := wantImage(m, false)
	encode := func(opts *LossyOptions) []byte {
		var buf bytes.Buffer
		if err := EncodeLossyImage(&buf, m, opts); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	psnrSlack, sizeSlack := 0.1, 1.0
	if raceEnabled {
		psnrSlack, sizeSlack = 0.5, 1.02
	}
	lastSize, lastPSNR := 0, math.Inf(1)
	for quality := 100; quality >= 1; quality -= 3 {
		data := encode(&LossyOptions{Quality: quality})
		e := decodeFile(t, data)
		psnr := e.checkLossy(t, want, b.Dx(), b.Dy(), false, false, false, 8, 5)
		if lastSize != 0 && (float64(len(data)) > float64(lastSize)*sizeSlack || psnr > lastPSNR+psnrSlack) {
			t.Errorf("quality %d: %d bytes at %.2f dB, after %d at %.2f", quality, len(data), psnr, lastSize, lastPSNR)
		}
		lastSize, lastPSNR = len(data), psnr
	}
	for _, c := range []struct {
		opts *LossyOptions
		same int
	}{
		{nil, DefaultQuality},
		{&LossyOptions{Quality: 0}, 1},
		{&LossyOptions{Quality: -20}, 1},
		{&LossyOptions{Quality: 101}, 100},
	} {
		if !bytes.Equal(encode(c.opts), encode(&LossyOptions{Quality: c.same})) {
			t.Errorf("options %+v: not the file of quality %d", c.opts, c.same)
		}
	}
}

func TestEncodeLossyImageErrors(t *testing.T) {
	type errorCase struct {
		name string
		m    image.Image
		want error
	}
	cases := []errorCase{
		{name: "nil", m: nil, want: errEmptyImage},
		{name: "empty", m: image.NewNRGBA(image.Rect(4, 4, 4, 9)), want: errEmptyImage},
		{name: "inverted", m: bigImage{image.Rectangle{image.Pt(5, 5), image.Pt(1, 9)}}, want: errEmptyImage},
		{name: "too-wide", m: bigImage{image.Rect(0, 0, 1<<18+1, 1)}, want: errBeyondLevel5},
		{name: "too-high", m: bigImage{image.Rect(-1, -1, 0, 1<<18)}, want: errBeyondLevel5},
		{name: "too-many-pixels", m: bigImage{image.Rect(0, 0, 1<<14+1, 1<<14)}, want: errBeyondLevel5},
		{name: "uniform", m: image.NewUniform(color.White), want: errBeyondLevel5},
	}
	if strconv.IntSize == 32 {
		cases = append(cases, errorCase{name: "address-space", m: addressSpaceImage, want: errAddressSpace})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := EncodeLossyImage(&buf, c.m, nil); !errors.Is(err, c.want) {
				t.Fatalf("error %v, want %v", err, c.want)
			}
			if buf.Len() != 0 {
				t.Errorf("%d bytes written with an error", buf.Len())
			}
		})
	}
	px := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for _, m := range []image.Image{px, image.NewNRGBA64(px.Rect)} {
		m.(interface{ Set(int, int, color.Color) }).Set(1, 1, color.NRGBA64{1, 2, 3, 4})
		if err := EncodeLossyImage(failingWriter{}, m, nil); !errors.Is(err, errWrite) {
			t.Errorf("%T: error %v, want that of the writer", m, err)
		}
	}
}

// TestEncodeImageCodestreamICC checks that EncodeImageCodestream embeds
// the ICC profile it is given, which ParseHeaders reads back, codes the
// samples as they are, and takes greyscale from the colour model of the
// image rather than from its pixels; and that without a profile it
// returns the codestream that EncodeImage writes.
func TestEncodeImageCodestreamICC(t *testing.T) {
	profile := []byte("an ICC profile, which the encoder does not parse")
	grey := image.NewGray(image.Rect(2, 3, 13, 10))
	for i := range grey.Pix {
		grey.Pix[i] = uint8(i * 5)
	}
	// The same grey pixels in an image whose colour model is not
	// greyscale.
	rgba := image.NewRGBA(grey.Rect)
	for i, v := range grey.Pix {
		copy(rgba.Pix[4*i:], []uint8{v, v, v, 0xff})
	}
	for _, c := range []struct {
		name  string
		m     image.Image
		space ColorSpace
	}{
		{"gray", grey, Gray},
		{"rgba", rgba, RGB},
	} {
		t.Run(c.name, func(t *testing.T) {
			codestream, level, err := EncodeImageCodestream(c.m, profile, nil)
			if err != nil {
				t.Fatal(err)
			}
			h, err := ParseHeaders(codestream, level)
			if err != nil {
				t.Fatal(err)
			}
			if col := h.Metadata.Color; !col.WantICC || col.ColorSpace != c.space || !bytes.Equal(h.ICC, profile) {
				t.Errorf("colour encoding %+v with a profile of %d bytes, want the profile in colour space %d", col, len(h.ICC), c.space)
			}
			img, err := Decode(codestream, h, level)
			if err != nil {
				t.Fatal(err)
			}
			for i, ch := range img.Channels {
				for j, v := range ch.Int {
					if v != uint16(grey.Pix[j]) {
						t.Fatalf("channel %d, sample %d: %d, want %d", i, j, v, grey.Pix[j])
					}
				}
			}

			plain, _, err := EncodeImageCodestream(c.m, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := EncodeImage(&buf, c.m, nil); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(plain, buf.Bytes()) {
				t.Error("EncodeImageCodestream without a profile differs from EncodeImage")
			}
		})
	}
}
