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
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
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

// TestRecompressJPEG recompresses the JPEG files of testJPEGs and checks
// what checkRecompressed checks of each, and the orientation and the
// level of the file.
func TestRecompressJPEG(t *testing.T) {
	maxPixels := 256 * 192
	if raceEnabled {
		maxPixels = 64 * 64
	}
	for _, f := range testJPEGs(t, maxPixels) {
		t.Run(f.name, func(t *testing.T) {
			j, err := jpegdata.Decode(f.data, testMaxJPEGBlocks)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := RecompressJPEG(&buf, j); err != nil {
				t.Fatal(err)
			}
			h, level := checkRecompressed(t, j, buf.Bytes())
			if h.Metadata.Orientation != f.orientation {
				t.Errorf("orientation %d, want %d", h.Metadata.Orientation, f.orientation)
			}
			if level != f.level {
				t.Errorf("level %d, want %d", level, f.level)
			}
			t.Logf("%d bytes recompressed to %d", len(f.data), buf.Len())
		})
	}
}

// checkRecompressed checks the file that RecompressJPEG wrote of the JPEG
// file j, and returns its headers and its level:
//
//   - The container holds a 'jbrd' box, then an 'Exif' box of the first
//     Exif of j after 4 zero bytes and an 'xml ' box of its first XMP,
//     each if j has one that is not empty, and the codestream.
//   - The 'jbrd' box ends with the Brotli stream of the APPn segments that
//     hold neither the ICC profile, nor that Exif nor that XMP, of the
//     COM segments, of the bytes between segments and of those after EOI.
//   - The image is of the size of j and of 8 bits, with the ICC profile of
//     j, the concatenation of its chunks, if it has one, and greyscale if
//     j has one component.
//   - Its one frame is a VarDCT frame of the colour transform and the
//     chroma subsampling of j, with a varblock DCT8 of quantisation 1 at
//     each block, and a RAW quantisation table of DCT8 whose weights are
//     the quantisation table of each component, transposed.
//   - The LF image is the DC coefficients of j, offset as the colour
//     transform has them, and the HF coefficients are those of j,
//     transposed, and 0 in a channel of no component.
func checkRecompressed(tb testing.TB, j *jpegdata.JPEG, file []byte) (*Headers, int) {
	tb.Helper()
	z, err := jxlcontainer.NewReader(bytes.NewReader(file), true)
	if err != nil {
		tb.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		tb.Fatal(err)
	}
	md, err := jpegAppMetadata(j)
	if err != nil {
		tb.Fatal(err)
	}
	boxes := z.Boxes()
	if len(boxes) == 0 || boxes[0].Type != jxlcontainer.TypeJPEGReconstruction {
		tb.Fatalf("boxes %v without a 'jbrd' box first", boxes)
	}
	var unknown [][]byte
	for i, app := range j.Apps {
		if md.types[i] == appUnknown {
			unknown = append(unknown, segmentBytes(appMarkers(j)[i], app))
		}
	}
	for _, com := range j.Comments {
		unknown = append(unknown, segmentBytes(0xfe, com))
	}
	unknown = append(append(unknown, j.InterMarker...), j.Tail)
	var brotli bitWriter
	writeUncompressedBrotli(&brotli, unknown)
	if !bytes.HasSuffix(boxes[0].Data, brotli.b) {
		tb.Error("'jbrd' box without the Brotli stream of the segments it holds")
	}
	wantBoxes := []jxlcontainer.Box{boxes[0]}
	for i, app := range j.Apps {
		switch md.types[i] {
		case appExif:
			wantBoxes = append(wantBoxes, jxlcontainer.Box{Type: jxlcontainer.TypeExif, Data: append([]byte{0, 0, 0, 0}, app[6:]...)})
		case appXMP:
			wantBoxes = append(wantBoxes, jxlcontainer.Box{Type: jxlcontainer.TypeXML, Data: app[29:]})
		}
	}
	slices.SortStableFunc(wantBoxes[1:], func(a, b jxlcontainer.Box) int { return bytes.Compare(a.Type[:], b.Type[:]) })
	if !slices.EqualFunc(boxes, wantBoxes, func(a, b jxlcontainer.Box) bool { return a.Type == b.Type && bytes.Equal(a.Data, b.Data) }) {
		tb.Errorf("boxes %v, want %v", boxes, wantBoxes)
	}

	level := z.Level()
	h, err := ParseHeaders(cs, level)
	if err != nil {
		tb.Fatal(err)
	}
	m := &h.Metadata
	if h.Size != (Dimensions{Width: uint32(j.Width), Height: uint32(j.Height)}) || m.BitDepth != (BitDepth{BitsPerSample: 8}) || m.XYBEncoded {
		tb.Errorf("size %v, bit depth %+v, XYB %v", h.Size, m.BitDepth, m.XYBEncoded)
	}
	var icc []byte
	for i, app := range j.Apps {
		if md.types[i] == appICC {
			icc = append(icc, app[14:]...)
		}
	}
	if m.Color.WantICC != (icc != nil) || !bytes.Equal(h.ICC, icc) {
		tb.Errorf("ICC profile %v of %d bytes, want %d", m.Color.WantICC, len(h.ICC), len(icc))
	}
	if gray := len(j.Components) == 1; icc == nil && (m.Color.ColorSpace == Gray) != gray {
		tb.Errorf("colour space %v of %d components", m.Color.ColorSpace, len(j.Components))
	}

	fr, err := ParseFrame(cs, h.Len, h, level)
	if err != nil {
		tb.Fatal(err)
	}
	f := &fr.Header
	ct := jpegColorTransform(j)
	comps := jpegChannels(j, ct)
	if f.Encoding != VarDCT || f.ColorTransform != ct || !f.IsLast {
		tb.Fatalf("frame of encoding %d, colour transform %d, last %v", f.Encoding, f.ColorTransform, f.IsLast)
	}
	for ch, c := range comps {
		jc := &j.Components[max(c, 0)]
		if 1<<modeHShift[f.ChromaSubsampling[ch]] != jc.H || 1<<modeVShift[f.ChromaSubsampling[ch]] != jc.V {
			tb.Fatalf("chroma subsampling %v of sampling factors %d×%d of channel %d", f.ChromaSubsampling, jc.H, jc.V, ch)
		}
	}
	lf, err := DecodeLF(cs, h, fr)
	if err != nil {
		tb.Fatal(err)
	}
	hf, err := DecodeHF(cs, h, fr, lf)
	if err != nil {
		tb.Fatal(err)
	}
	if end := fr.Sections[len(fr.Sections)-1].End; end != len(cs) {
		tb.Errorf("codestream of %d bytes after its frame of %d", len(cs), end)
	}

	tables, err := jpegQuantTables(j, comps)
	if err != nil {
		tb.Fatal(err)
	}
	qt := &hf.quantTables[0]
	if qt.mode != quantRAW || qt.rawDen != float32(math.Float32frombits(uint32(f16Truncated(1.0/2040))<<13+(127-15)<<23)) {
		tb.Fatalf("quantisation table of DCT8 of mode %d and denominator %g", qt.mode, qt.rawDen)
	}
	for ch := range tables {
		for k, v := range tables[ch] {
			if got := qt.raw[64*ch+k%8*8+k/8]; got != int32(v) {
				tb.Fatalf("weight %d of channel %d is %d, want %d", k, ch, got, v)
			}
		}
	}
	steps := lf.quant.lfSteps(&lf.lfFactors)
	cshift := f.ChromaSubsampling
	for gi := range lf.Groups {
		g := &lf.Groups[gi]
		for ch := range g.LF {
			hs, vs := cshift.HShift(ch), cshift.VShift(ch)
			p := &g.LF[ch]
			for y := range p.Height {
				for x := range p.Width {
					want := int32(0)
					if c := comps[ch]; c >= 0 {
						jc := &j.Components[c]
						want = int32(jc.Coeffs[64*((g.Y0>>vs+y)*jc.BlocksX+g.X0>>hs+x)])
						if ct != ColorTransformYCbCr {
							want += 1024 / int32(tables[ch][0])
						}
					}
					if got := int32(math.Round(float64(p.Pix[y*p.Width+x] / steps[ch]))); got != want {
						tb.Fatalf("LF sample %d, %d of channel %d of LF group %d is %d, want %d", x, y, ch, gi, got, want)
					}
				}
			}
		}
	}
	for gi := range hf.Groups {
		g := &hf.Groups[gi]
		var n [3]int
		for _, v := range g.Varblocks {
			if v.Type != DCT8 || v.Quant != 1 {
				tb.Fatalf("varblock %+v", v)
			}
			for ch := range 3 {
				if !codes(cshift, ch, v) {
					continue
				}
				got := g.Coeffs[ch][n[ch]:][:64]
				n[ch] += 64
				var block []int16
				if c := comps[ch]; c >= 0 {
					jc := &j.Components[c]
					block = jc.Coeffs[64*((v.Y>>cshift.VShift(ch))*jc.BlocksX+v.X>>cshift.HShift(ch)):][:64]
				}
				for k := 1; k < 64; k++ {
					want := int32(0)
					if block != nil {
						want = int32(block[k])
					}
					if got[k%8*8+k/8] != want {
						tb.Fatalf("coefficient %d of channel %d of the block at %d, %d is %d, want %d", k, ch, v.X, v.Y, got[k%8*8+k/8], want)
					}
				}
			}
		}
	}
	return h, level
}

// TestRecompressJPEGUnsupported checks that RecompressJPEG returns an
// UnsupportedError for the JPEG files that it cannot recompress, each a
// synthetic file changed as edit changes it, and writes nothing.
func TestRecompressJPEGUnsupported(t *testing.T) {
	ycc := [][2]int{{1, 1}, {1, 1}, {1, 1}}
	tests := []struct {
		name string
		o    jpegOptions
		edit func(j *jpegdata.JPEG)
	}{
		{"two components", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}, {1, 1}}}, nil},
		{"sampling 3×1", jpegOptions{width: 24, height: 8, sampling: [][2]int{{3, 1}, {1, 1}, {1, 1}}}, nil},
		{"sampling 4×4", jpegOptions{width: 32, height: 32, sampling: [][2]int{{4, 4}, {2, 2}, {1, 1}}}, nil},
		{"subsampled RGB", jpegOptions{width: 16, height: 16, sampling: [][2]int{{2, 2}, {1, 1}, {1, 1}}, ids: []int{'R', 'G', 'B'}}, nil},
		{"RGB of sampling 2×2", jpegOptions{width: 19, height: 9, sampling: [][2]int{{2, 2}, {2, 2}, {2, 2}}, ids: []int{'R', 'G', 'B'}}, nil},
		{"quantisation ratio", jpegOptions{width: 8, height: 8, sampling: ycc}, func(j *jpegdata.JPEG) {
			j.QuantTables[0][0].Pq = 1
			j.QuantTables[0][0].Values[5] = 256
			j.QuantTables[0][1].Values[5] = 1
		}},
		{"unused quantisation table", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			q := j.QuantTables[0][0]
			q.Tq, q.Values[0] = 3, 99
			j.QuantTables = append(j.QuantTables, []jpegdata.QuantTable{q})
		}},
		{"four quantisation tables", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			q := j.QuantTables[0][0]
			j.QuantTables = append(j.QuantTables, []jpegdata.QuantTable{q, q, q})
		}},
		{"ICC chunk out of order", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}, segments: []testSegment{
			{0xe2, iccChunk(2, 2, testICCProfile(40, "GRAY"))},
		}}, nil},
		{"ICC chunk missing", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}, segments: []testSegment{
			{0xe2, iccChunk(1, 2, testICCProfile(40, "GRAY"))},
		}}, nil},
		{"ICC profile of CMYK", jpegOptions{width: 8, height: 8, sampling: ycc, segments: []testSegment{
			{0xe2, iccChunk(1, 1, testICCProfile(40, "CMYK"))},
		}}, nil},
		{"DC coefficient", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			j.Components[0].Coeffs[0] = 2048
		}},
		{"DC Huffman symbol 12", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			j.HuffmanTables[0][0].Values = append(j.HuffmanTables[0][0].Values, 12)
			j.HuffmanTables[0][0].Counts[3]++
		}},
		{"255 codes of the longest length", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			t := &j.HuffmanTables[0][1]
			t.Counts = [16]uint8{}
			t.Counts[7] = 255
		}},
		{"90 Huffman tables", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			for range 44 {
				j.HuffmanTables = append(j.HuffmanTables, j.HuffmanTables[0])
			}
		}},
		{"five ZRL symbols", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			j.Scans[0].ExtraZeroRuns = []jpegdata.ZeroRuns{{Block: 0, Count: 5}}
		}},
		{"tail", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			j.Tail = make([]byte, maxTailLength+1)
		}},
		{"markers", jpegOptions{width: 8, height: 8, sampling: [][2]int{{1, 1}}}, func(j *jpegdata.JPEG) {
			j.Markers = append(make([]byte, maxJPEGMarkers), j.Markers...)
			for i := range maxJPEGMarkers {
				j.Markers[i] = testCOM
				j.Comments = append(j.Comments, nil)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j, err := jpegdata.Decode(syntheticJPEG(t, tt.o), testMaxJPEGBlocks)
			if err != nil {
				t.Fatal(err)
			}
			if tt.edit != nil {
				tt.edit(j)
			}
			checkRecompressUnsupported(t, j)
		})
	}
	// A file that image/jpeg writes of a grey image holds the
	// quantisation table of chroma, which no component uses.
	for _, c := range imagetest.Corpus() {
		if isGrayImage(c) {
			t.Run(c.Name, func(t *testing.T) {
				j, err := jpegdata.Decode(imageJPEG(t, c), testMaxJPEGBlocks)
				if err != nil {
					t.Fatal(err)
				}
				checkRecompressUnsupported(t, j)
			})
		}
	}
}

// checkRecompressUnsupported checks that RecompressJPEG returns an
// UnsupportedError for j, and writes nothing.
func checkRecompressUnsupported(t *testing.T, j *jpegdata.JPEG) {
	t.Helper()
	var buf bytes.Buffer
	err := RecompressJPEG(&buf, j)
	var ue UnsupportedError
	if !errors.As(err, &ue) {
		t.Fatalf("returned %v, want an UnsupportedError", err)
	}
	if buf.Len() != 0 {
		t.Errorf("wrote %d bytes", buf.Len())
	}
}

// animationFrames returns frames of an animation of the colour forms that
// EncodeAnimationCodestream chooses between, of width × height pixels:
// the corpus photograph cut to that size and shifted by i pixels for
// frame i, as the image type of its kind.
func animationFrames(t testing.TB, kinds []string, width, height int) []image.Image {
	t.Helper()
	var photo image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			photo = c.Image
		}
	}
	if photo == nil {
		t.Fatal("no photograph in the corpus")
	}
	frames := make([]image.Image, len(kinds))
	for i, k := range kinds {
		r := image.Rect(0, 0, width, height)
		src := func(x, y int) color.NRGBA {
			c := color.NRGBAModel.Convert(photo.At(x+3*i, y+2*i)).(color.NRGBA)
			c.A = 0xff
			return c
		}
		// alphaAt is a ramp of translucency, with transparent pixels whose
		// colour an image of straight colour keeps.
		alphaAt := func(x, y int) uint8 { return uint8((x*7 + y*3 + 40*i) % 256) }
		switch k {
		case "gray":
			m := image.NewGray(r)
			for y := range height {
				for x := range width {
					m.SetGray(x, y, color.GrayModel.Convert(src(x, y)).(color.Gray))
				}
			}
			frames[i] = m
		case "gray16":
			m := image.NewGray16(r)
			for y := range height {
				for x := range width {
					m.SetGray16(x, y, color.Gray16{Y: uint16(src(x, y).R)*257 + uint16(x%3)})
				}
			}
			frames[i] = m
		case "rgba-opaque", "rgba":
			m := image.NewRGBA(r)
			for y := range height {
				for x := range width {
					c := src(x, y)
					if k == "rgba" {
						c.A = alphaAt(x, y)
					}
					m.Set(x, y, c)
				}
			}
			frames[i] = m
		case "nrgba-opaque", "nrgba":
			m := image.NewNRGBA(r)
			for y := range height {
				for x := range width {
					c := src(x, y)
					if k == "nrgba" {
						c.A = alphaAt(x, y)
					}
					m.SetNRGBA(x, y, c)
				}
			}
			frames[i] = m
		case "nrgba64":
			m := image.NewNRGBA64(r)
			for y := range height {
				for x := range width {
					c := src(x, y)
					m.SetNRGBA64(x, y, color.NRGBA64{
						R: uint16(c.R)*257 + uint16(x%5), G: uint16(c.G) * 257, B: uint16(c.B) * 257, A: 0xffff,
					})
				}
			}
			frames[i] = m
		default:
			t.Fatalf("frame kind %q", k)
		}
	}
	return frames
}

// streamTransforms returns the transforms of the Modular streams that code
// the channels of the lossless frame fr of codestream: that of LfGlobal
// for a frame of one group, after the default LF dequantisation and the
// flag of no global tree, and that of each group otherwise.
func streamTransforms(t *testing.T, codestream []byte, fr *Frame) [][]transform {
	t.Helper()
	if fr.Dimensions.NumGroups() == 1 {
		s := fr.LFGlobal()
		r := newBitReader(codestream[s.Start:s.End])
		if !r.bool() || r.bool() {
			t.Fatal("LfGlobal with LF dequantisation or a global tree")
		}
		return [][]transform{readGroupHeader(r).transforms}
	}
	var ts [][]transform
	for i := range int(fr.Dimensions.NumGroups()) {
		s := fr.HFGroup(0, i)
		ts = append(ts, readGroupHeader(newBitReader(codestream[s.Start:s.End])).transforms)
	}
	return ts
}

// wantRegion returns the region of an image of the given width that a
// frame of samples cur codes after a frame of samples prev, read by
// wantImage, as EncodeAnimationCodestream documents it: the bounding
// rectangle of the pixels whose samples differ, or the pixel at the top
// left when none does.
func wantRegion(prev, cur [4][]uint16, width int) image.Rectangle {
	var r image.Rectangle
	for i := range cur[0] {
		for c := range cur {
			if cur[c][i] != prev[c][i] {
				r = r.Union(image.Rect(i%width, i/width, i%width+1, i/width+1))
				break
			}
		}
	}
	if r.Empty() {
		return image.Rect(0, 0, 1, 1)
	}
	return r
}

// checkRegionHeader checks that f is the header of a frame of an
// animation of the given size that codes the region want and replaces it
// on the canvas that animationSlot keeps, and is kept there in turn
// unless it is the last.
func checkRegionHeader(t *testing.T, i int, f *FrameHeader, size image.Point, want image.Rectangle) {
	t.Helper()
	whole := want == image.Rectangle{Max: size}
	got := image.Rect(int(f.X0), int(f.Y0), int(f.X0)+int(f.Width), int(f.Y0)+int(f.Height))
	if got != want || f.CustomSizeOrOrigin == whole {
		t.Errorf("frame %d: region %v, custom %v, want %v", i, got, f.CustomSizeOrOrigin, want)
	}
	for _, b := range append([]BlendingInfo{f.Blending}, f.ExtraChannelBlending...) {
		if b.Mode != BlendReplace || !whole && b.Source != animationSlot {
			t.Errorf("frame %d: blending %+v", i, b)
		}
	}
	if !f.IsLast && f.SaveAsReference != animationSlot {
		t.Errorf("frame %d: kept in slot %d, want %d", i, f.SaveAsReference, animationSlot)
	}
	if f.Type != RegularFrame || f.SaveBeforeColorTransform {
		t.Errorf("frame %d: header %+v", i, f)
	}
}

// TestEncodeAnimationCodestream encodes animations of frames of each
// colour form, losslessly and lossily, and checks that ParseHeaders reads
// the animation header and the colour form that EncodeAnimationCodestream
// documents, that ParseFrame reads for each frame one of the region that
// wantRegion gives, the whole image for the first, that replaces it on
// the canvas that the frame before leaves, with its duration and only the
// last flagged as the last, that no stream of a lossless frame has an
// RCT, and that DecodeFrames returns each frame with its duration, with
// its samples exactly when lossless and its alpha exactly when lossy.
func TestEncodeAnimationCodestream(t *testing.T) {
	cases := []struct {
		name       string
		kinds      []string
		size       int
		gray       bool
		alpha      bool
		associated bool
		bits       uint32
	}{
		{"gray", []string{"gray", "gray"}, 40, true, false, false, 8},
		{"gray-then-color", []string{"gray", "nrgba-opaque", "rgba-opaque"}, 40, false, false, false, 8},
		{"alpha-in-one", []string{"rgba-opaque", "nrgba", "nrgba-opaque"}, 40, false, true, false, 8},
		{"deep-in-one", []string{"nrgba-opaque", "nrgba64"}, 40, false, false, false, 16},
		{"gray-deep", []string{"gray", "gray16"}, 40, true, false, false, 16},
		{"associated", []string{"rgba", "rgba-opaque", "rgba"}, 40, false, true, true, 8},
		// The colour of the *image.RGBA frame divided by alpha is not an
		// 8-bit value multiplied by 257.
		{"premultiplied-and-straight", []string{"rgba", "nrgba"}, 40, false, true, false, 16},
		{"one-frame", []string{"nrgba"}, 40, false, true, false, 8},
		{"groups", []string{"nrgba-opaque", "rgba-opaque"}, 300, false, false, false, 8},
	}
	for _, c := range cases {
		for _, lossless := range []bool{true, false} {
			name := c.name + "/lossy"
			if lossless {
				name = c.name + "/lossless"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				if raceEnabled && c.size > 64 {
					t.Skip("the race detector makes the encoder ten times as slow")
				}
				frames := animationFrames(t, c.kinds, c.size, c.size*3/4+1)
				durations := make([]uint32, len(frames))
				for i := range durations {
					durations[i] = uint32(40 + 1000*i)
				}
				opts := &AnimationOptions{Lossless: lossless, Quality: 90, NumLoops: 3}
				codestream, level, err := EncodeAnimationCodestream(frames, durations, opts)
				if err != nil {
					t.Fatal(err)
				}
				h, err := ParseHeaders(codestream, level)
				if err != nil {
					t.Fatal(err)
				}
				md := &h.Metadata
				if a := md.Animation; a == nil || *a != (AnimationHeader{TicksPerSecondNumerator: 1000, TicksPerSecondDenominator: 1, NumLoops: 3}) {
					t.Fatalf("animation header %+v", a)
				}
				if md.XYBEncoded == lossless {
					t.Errorf("XYB %v for lossless %v", md.XYBEncoded, lossless)
				}
				if got := md.Color.ColorSpace == Gray; got != c.gray {
					t.Errorf("greyscale %v, want %v", got, c.gray)
				}
				if md.BitDepth.BitsPerSample != c.bits {
					t.Errorf("%d bits, want %d", md.BitDepth.BitsPerSample, c.bits)
				}
				if alpha := len(md.ExtraChannels) == 1; alpha != c.alpha {
					t.Fatalf("alpha %v, want %v", alpha, c.alpha)
				} else if alpha && md.ExtraChannels[0].AlphaAssociated != c.associated {
					t.Errorf("associated alpha %v, want %v", md.ExtraChannels[0].AlphaAssociated, c.associated)
				}
				offset := h.Len
				var prev [4][]uint16
				for i := range frames {
					fr, err := ParseFrame(codestream, offset, h, level)
					if err != nil {
						t.Fatalf("frame %d: %v", i, err)
					}
					f := &fr.Header
					size := frames[i].Bounds().Size()
					cur := wantImage(frames[i], !c.associated)
					want := image.Rectangle{Max: size}
					if i > 0 {
						want = wantRegion(prev, cur, size.X)
					}
					prev = cur
					checkRegionHeader(t, i, f, size, want)
					if f.Duration != durations[i] || f.IsLast != (i == len(frames)-1) {
						t.Errorf("frame %d: duration %d, last %v", i, f.Duration, f.IsLast)
					}
					if lossless {
						for g, ts := range streamTransforms(t, codestream, fr) {
							if slices.ContainsFunc(ts, func(tr transform) bool { return tr.id == transformRCT }) {
								t.Errorf("frame %d: stream %d with transforms %+v", i, g, ts)
							}
						}
					}
					offset = fr.End
				}
				if offset != len(codestream) {
					t.Errorf("%d bytes after the last frame", len(codestream)-offset)
				}
				scale := uint16(1)
				if c.bits == 8 {
					scale = 257
				}
				i := 0
				err = DecodeFrames(codestream, h, level, func(img *Image, d uint32) error {
					if d != durations[i] {
						t.Errorf("frame %d of duration %d, want %d", i, d, durations[i])
					}
					want := wantImage(frames[i], !c.associated)
					chans := want[:3]
					if c.gray {
						chans = want[:1]
					}
					if c.alpha {
						chans = append(chans, want[3])
					}
					if !lossless {
						// Only the alpha is coded exactly.
						chans = chans[len(chans)-1:]
						if !c.alpha {
							chans = nil
						}
					}
					for k, w := range chans {
						got := img.Channels[len(img.Channels)-len(chans)+k].Int
						for j, v := range w {
							if got[j]*scale != v {
								t.Fatalf("frame %d: channel %d: sample %d at (%d, %d), want %d", i, k, got[j], j%img.Width, j/img.Width, v/scale)
							}
						}
					}
					i++
					return nil
				})
				if err != nil || i != len(frames) {
					t.Errorf("DecodeFrames returned %d frames, %v", i, err)
				}
			})
		}
	}
}

// regionFrames returns the frames of an animation of 40 × 30 pixels whose
// regions are those of the cases that EncodeAnimationCodestream
// documents, and those regions: a first frame of the corpus photograph
// with a ramp of alpha, the whole image; the same frame again, which
// changes nothing and codes the pixel at the top left; a frame that
// changes one pixel; one that changes only the alpha of a block, keeping
// its colour; and one that changes two opposite corners, the whole image.
func regionFrames(t testing.TB) ([]image.Image, []image.Rectangle) {
	t.Helper()
	base := animationFrames(t, []string{"nrgba"}, 40, 30)[0].(*image.NRGBA)
	frame := func(edit func(m *image.NRGBA)) image.Image {
		m := image.NewNRGBA(base.Rect)
		copy(m.Pix, base.Pix)
		if edit != nil {
			edit(m)
		}
		base = m
		return m
	}
	frames := []image.Image{
		frame(nil),
		frame(nil),
		frame(func(m *image.NRGBA) { m.Pix[m.PixOffset(17, 9)] ^= 0x80 }),
		frame(func(m *image.NRGBA) {
			for y := 20; y < 26; y++ {
				for x := 5; x < 13; x++ {
					m.Pix[m.PixOffset(x, y)+3] ^= 0x40
				}
			}
		}),
		frame(func(m *image.NRGBA) {
			m.Pix[m.PixOffset(0, 0)+1] ^= 0x01
			m.Pix[m.PixOffset(39, 29)+2] ^= 0x01
		}),
	}
	return frames, []image.Rectangle{
		image.Rect(0, 0, 40, 30),
		image.Rect(0, 0, 1, 1),
		image.Rect(17, 9, 18, 10),
		image.Rect(5, 20, 13, 26),
		image.Rect(0, 0, 40, 30),
	}
}

// TestEncodeAnimationCodestreamRegions encodes the frames of regionFrames,
// losslessly and lossily, and checks that ParseFrame reads for each frame
// the header of its region, and that DecodeFrames returns the
// reconstruction that the frames leave on the canvas: the samples of
// each frame exactly when lossless; and when lossy, its alpha exactly
// and, outside its region, the samples of the frame before as it
// returned them.
func TestEncodeAnimationCodestreamRegions(t *testing.T) {
	frames, regions := regionFrames(t)
	durations := slices.Repeat([]uint32{100}, len(frames))
	for _, lossless := range []bool{true, false} {
		t.Run(map[bool]string{true: "lossless", false: "lossy"}[lossless], func(t *testing.T) {
			t.Parallel()
			codestream, level, err := EncodeAnimationCodestream(frames, durations, &AnimationOptions{Lossless: lossless, Quality: 90})
			if err != nil {
				t.Fatal(err)
			}
			h, err := ParseHeaders(codestream, level)
			if err != nil {
				t.Fatal(err)
			}
			offset := h.Len
			for i := range frames {
				fr, err := ParseFrame(codestream, offset, h, level)
				if err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				checkRegionHeader(t, i, &fr.Header, image.Pt(40, 30), regions[i])
				offset = fr.End
			}
			if len(h.Metadata.ExtraChannels) != 1 || h.Metadata.BitDepth.BitsPerSample != 8 {
				t.Fatalf("metadata %+v", h.Metadata)
			}
			var prev *Image
			i := 0
			err = DecodeFrames(codestream, h, level, func(img *Image, _ uint32) error {
				want := wantImage(frames[i], true)
				for c, ch := range img.Channels {
					for j, v := range ch.Int {
						x, y := j%img.Width, j/img.Width
						switch {
						case lossless || c == 3:
							if v != want[c][j]/257 {
								t.Fatalf("frame %d: channel %d: sample %d at (%d, %d), want %d", i, c, v, x, y, want[c][j]/257)
							}
						case !image.Pt(x, y).In(regions[i]):
							if w := prev.Channels[c].Int[j]; v != w {
								t.Fatalf("frame %d: channel %d: sample %d at (%d, %d) outside %v, want %d of the frame before", i, c, v, x, y, regions[i], w)
							}
						}
					}
				}
				prev = img
				i++
				return nil
			})
			if err != nil || i != len(frames) {
				t.Errorf("DecodeFrames returned %d frames, %v", i, err)
			}
		})
	}
}

// TestChangedRect checks the regions that changedRect returns of
// channels whose samples differ in one channel, in several, at the
// edges, or not at all.
func TestChangedRect(t *testing.T) {
	const w, h = 7, 5
	chans := func(diffs ...[3]int) []Channel {
		out := make([]Channel, 2)
		for c := range out {
			out[c] = Channel{Width: w, Height: h, Pix: make([]int32, w*h)}
		}
		for _, d := range diffs {
			out[d[0]].Pix[d[2]*w+d[1]] = 1
		}
		return out
	}
	for _, c := range []struct {
		name  string
		diffs [][3]int
		want  image.Rectangle
	}{
		{"none", nil, image.Rect(0, 0, 1, 1)},
		{"one", [][3]int{{0, 3, 2}}, image.Rect(3, 2, 4, 3)},
		{"bottom-right", [][3]int{{1, 6, 4}}, image.Rect(6, 4, 7, 5)},
		{"two-channels", [][3]int{{0, 5, 1}, {1, 2, 3}}, image.Rect(2, 1, 6, 4)},
		{"same-row", [][3]int{{1, 1, 2}, {1, 4, 2}}, image.Rect(1, 2, 5, 3)},
		{"corners", [][3]int{{0, 0, 0}, {1, 6, 4}}, image.Rect(0, 0, 7, 5)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := changedRect(chans(), chans(c.diffs...)); got != c.want {
				t.Errorf("changedRect = %v, want %v", got, c.want)
			}
		})
	}
}

// TestCropChannels checks that cropChannels returns the channels
// themselves for the whole image and copies of the samples of a region
// otherwise.
func TestCropChannels(t *testing.T) {
	ch := Channel{Width: 4, Height: 3, Pix: []int32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}}
	if got := cropChannels([]Channel{ch}, image.Rect(0, 0, 4, 3)); &got[0].Pix[0] != &ch.Pix[0] {
		t.Error("the whole image copied")
	}
	got := cropChannels([]Channel{ch}, image.Rect(1, 1, 3, 3))
	if len(got) != 1 || got[0].Width != 2 || got[0].Height != 2 || !slices.Equal(got[0].Pix, []int32{5, 6, 9, 10}) {
		t.Errorf("cropChannels = %+v, want 2×2 of 5, 6, 9, 10", got)
	}
	got[0].Pix[0] = -1
	if ch.Pix[5] != 5 {
		t.Error("the region shares samples with the channel")
	}
}

// TestEncodeAnimationCodestreamErrors checks the errors that
// EncodeAnimationCodestream documents.
func TestEncodeAnimationCodestreamErrors(t *testing.T) {
	small := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	other := image.NewNRGBA(image.Rect(0, 0, 8, 9))
	for _, c := range []struct {
		name      string
		frames    []image.Image
		durations []uint32
		opts      *AnimationOptions
		want      string
	}{
		{"no-frames", nil, nil, nil, errEmptyImage.Error()},
		{"nil-frame", []image.Image{small, nil}, []uint32{1, 1}, nil, errEmptyImage.Error()},
		{"empty", []image.Image{image.NewNRGBA(image.Rect(3, 3, 3, 3))}, []uint32{1}, nil, errEmptyImage.Error()},
		{"durations", []image.Image{small, small}, []uint32{1}, nil, "jxl: 1 durations for 2 frames"},
		{"size", []image.Image{small, other}, []uint32{1, 1}, nil, "jxl: frame 1 of 8x9, not the size of the first, 8x8"},
		{"beyond-level-5", []image.Image{bigImage{image.Rect(0, 0, 1<<18+1, 1)}}, []uint32{1}, nil, errBeyondLevel5.Error()},
		{"lossy-icc", []image.Image{small}, []uint32{1}, &AnimationOptions{ICC: []byte{1}}, UnsupportedError("ICC profile with lossy coding").Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, _, err := EncodeAnimationCodestream(c.frames, c.durations, c.opts); err == nil || err.Error() != c.want {
				t.Errorf("returned %v, want %s", err, c.want)
			}
		})
	}
}
