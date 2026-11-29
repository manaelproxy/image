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

package vp8

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"

	xvp8 "golang.org/x/image/vp8"

	"manael.org/x/image/internal/imagetest"
)

// decode decodes a VP8 frame with golang.org/x/image/vp8, a decoder
// independent of this package.
func decode(tb testing.TB, frame []byte) *image.YCbCr {
	tb.Helper()
	d := xvp8.NewDecoder()
	d.Init(bytes.NewReader(frame), len(frame))
	if _, err := d.DecodeFrameHeader(); err != nil {
		tb.Fatalf("DecodeFrameHeader: %v", err)
	}
	m, err := d.DecodeFrame()
	if err != nil {
		tb.Fatalf("DecodeFrame: %v", err)
	}
	return m
}

// encodeWith encodes m with p and returns the frame and the encoder, whose
// reconstruction the frame must decode to when p.filterLevel is 0.
func encodeWith(tb testing.TB, m image.Image, p params) ([]byte, *encoder) {
	tb.Helper()
	e, err := newEncoder(m, p)
	if err != nil {
		tb.Fatal(err)
	}
	e.analyze()
	frame, err := e.frame()
	if err != nil {
		tb.Fatal(err)
	}
	return frame, e
}

// reconstruction returns the encoder's reconstruction cropped to the
// image, as a decoder returns it.
func (e *encoder) reconstruction() *image.YCbCr {
	m := image.NewYCbCr(image.Rect(0, 0, e.width, e.height), image.YCbCrSubsampleRatio420)
	for y := range e.height {
		copy(m.Y[y*m.YStride:], e.recY[y*e.yStride:y*e.yStride+e.width])
	}
	cw, ch := (e.width+1)/2, (e.height+1)/2
	for y := range ch {
		copy(m.Cb[y*m.CStride:], e.recU[y*e.uvStride:y*e.uvStride+cw])
		copy(m.Cr[y*m.CStride:], e.recV[y*e.uvStride:y*e.uvStride+cw])
	}
	return m
}

// TestReconstruction checks that a frame decodes to exactly the encoder's
// own reconstruction, with golang.org/x/image/vp8 and with Decode, over
// the corpus and a range of quantizer indices, with the loop filter off so
// that the planes are comparable. This holds only if the frame header, the
// modes, the tokens and the probability updates are coded as the decoder
// reads them, and if the encoder's prediction, dequantization and inverse
// transforms match the decoder's.
func TestReconstruction(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, q := range []int{0, 10, 40, 80, 127} {
			t.Run(fmt.Sprintf("%s/q%d", c.Name, q), func(t *testing.T) {
				frame, e := encodeWith(t, c.Image, params{qIndex: q})
				want := e.reconstruction()
				if err := imagetest.CompareYCbCr(decode(t, frame), want); err != nil {
					t.Errorf("golang.org/x/image/vp8: %v", err)
				}
				got, err := Decode(frame)
				if err != nil {
					t.Fatalf("Decode: %v", err)
				}
				if err := imagetest.CompareYCbCr(got, want); err != nil {
					t.Errorf("Decode: %v", err)
				}
			})
		}
	}
}

// TestSubblockModes checks that the encoder codes macroblocks both ways,
// with a 16x16 luma mode and with B_PRED, and every subblock mode, over
// the opaque corpus at the quantizer indices of TestReconstruction, so that
// the round trip there covers all of them. A flat image, which every
// 16x16 mode predicts exactly after the first macroblock, is coded with
// no B_PRED macroblock at all, since its subblock modes cost bits that buy
// nothing.
func TestSubblockModes(t *testing.T) {
	var yModes [numPredModes + 1]int
	var bModes [numBModes]int
	for _, c := range imagetest.Corpus() {
		if !imagetest.Opaque(c.Image) {
			continue
		}
		for _, q := range []int{0, 10, 40, 80, 127} {
			_, e := encodeWith(t, c.Image, params{qIndex: q})
			for _, mb := range e.mbs {
				yModes[mb.yMode]++
				if mb.yMode == predB {
					for _, m := range mb.bModes {
						bModes[m]++
					}
				}
			}
		}
	}
	t.Logf("luma modes %v, subblock modes %v", yModes, bModes)
	if yModes[predB] == 0 || yModes[predB] == yModes[predDC]+yModes[predV]+yModes[predH]+yModes[predTM]+yModes[predB] {
		t.Errorf("luma modes %v, want both B_PRED and 16x16 modes", yModes)
	}
	for m, n := range bModes {
		if n == 0 {
			t.Errorf("subblock mode %d never chosen", m)
		}
	}

	flat := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range flat.Pix {
		flat.Pix[i] = 0x60
	}
	_, e := encodeWith(t, flat, params{qIndex: 40})
	for i, mb := range e.mbs {
		if mb.yMode == predB {
			t.Errorf("flat image: macroblock %d is B_PRED", i)
		}
	}
}

// FuzzReconstruction checks the property of TestReconstruction on images
// of arbitrary size and content.
func FuzzReconstruction(f *testing.F) {
	f.Add(uint8(1), uint8(1), uint8(0), uint64(1))
	f.Add(uint8(33), uint8(17), uint8(64), uint64(2))
	f.Add(uint8(48), uint8(48), uint8(127), uint64(3))
	f.Fuzz(func(t *testing.T, w, h, q uint8, seed uint64) {
		if w == 0 || h == 0 {
			return
		}
		m := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
		for i := range m.Pix {
			// A xorshift generator, with runs of equal values so that
			// some blocks quantize to zero.
			seed ^= seed << 13
			seed ^= seed >> 7
			seed ^= seed << 17
			if seed%4 != 0 && i >= 4 {
				m.Pix[i] = m.Pix[i-4]
			} else {
				m.Pix[i] = uint8(seed >> 32)
			}
		}
		frame, e := encodeWith(t, m, params{qIndex: int(q) % 128})
		if err := imagetest.CompareYCbCr(decode(t, frame), e.reconstruction()); err != nil {
			t.Error(err)
		}
	})
}

// TestSkip checks both settings of mb_no_skip_coeff: a flat image, whose
// macroblocks after the first have no residual, and noise at the finest
// quantizer, where every macroblock has one.
func TestSkip(t *testing.T) {
	flat := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range flat.Pix {
		flat.Pix[i] = 0x60
	}
	noise := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(i * 7919 >> 3)
	}
	for _, tc := range []struct {
		name    string
		m       image.Image
		skipped bool
	}{
		{"flat", flat, true},
		{"noise", noise, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame, e := encodeWith(t, tc.m, params{qIndex: 0})
			if n := e.countSkipped(); (n > 0) != tc.skipped {
				t.Errorf("%d of %d macroblocks skipped", n, len(e.mbs))
			}
			if err := imagetest.CompareYCbCr(decode(t, frame), e.reconstruction()); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestFrameHeader checks the uncompressed data chunk, RFC 6386, Section
// 9.1, field by field.
func TestFrameHeader(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 300, 7))
	frame, err := Encode(m, 75)
	if err != nil {
		t.Fatal(err)
	}
	tag := uint32(frame[0]) | uint32(frame[1])<<8 | uint32(frame[2])<<16
	if tag&1 != 0 {
		t.Error("not a key frame")
	}
	if v := tag >> 1 & 7; v != 0 {
		t.Errorf("version %d, want 0", v)
	}
	if tag>>4&1 != 1 {
		t.Error("show_frame is not set")
	}
	if size := int(tag >> 5); size <= 0 || 10+size > len(frame) {
		t.Errorf("first_part_size %d does not fit in a %d-byte frame", size, len(frame))
	}
	if !bytes.Equal(frame[3:6], []byte{0x9d, 0x01, 0x2a}) {
		t.Errorf("start code % x", frame[3:6])
	}
	if w, h := binary.LittleEndian.Uint16(frame[6:]), binary.LittleEndian.Uint16(frame[8:]); w != 300 || h != 7 {
		t.Errorf("size fields %#04x x %#04x, want 300 x 7 with no scaling", w, h)
	}
}

func TestSizeLimits(t *testing.T) {
	for _, r := range []image.Rectangle{
		image.Rect(0, 0, 0, 0),
		image.Rect(0, 0, 0, 5),
		image.Rect(0, 0, MaxDimension+1, 1),
		image.Rect(0, 0, 1, MaxDimension+1),
	} {
		if _, err := Encode(image.NewGray(r), 75); err == nil {
			t.Errorf("%v: no error", r)
		}
	}
	if _, err := Encode(image.NewGray(image.Rect(0, 0, MaxDimension, 1)), 75); err != nil {
		t.Errorf("%dx1: %v", MaxDimension, err)
	}
}

// TestParamsForQuality checks the quantizer index at the ends of the range
// of quality, out of it, at DefaultQuality of package webp, and at every
// knot, and that the index never grows with quality.
func TestParamsForQuality(t *testing.T) {
	for _, tc := range []struct{ quality, qIndex int }{
		{-5, 127}, {0, 127}, {1, 127}, {50, 41}, {75, 24}, {100, 0}, {101, 0},
	} {
		if p := paramsForQuality(tc.quality); p.qIndex != tc.qIndex {
			t.Errorf("quality %d: index %d, want %d", tc.quality, p.qIndex, tc.qIndex)
		}
	}
	for _, k := range qualityKnots {
		if p := paramsForQuality(k.quality); p.qIndex != k.qIndex {
			t.Errorf("quality %d: index %d, want the knot's %d", k.quality, p.qIndex, k.qIndex)
		}
	}
	prev := -1
	for q := MinQuality; q <= MaxQuality; q++ {
		p := paramsForQuality(q)
		if prev >= 0 && p.qIndex > prev {
			t.Errorf("quality %d: index %d, above %d at quality %d", q, p.qIndex, prev, q-1)
		}
		prev = p.qIndex
		if p.filterLevel < 0 || p.filterLevel > 63 {
			t.Errorf("quality %d: filter level %d", q, p.filterLevel)
		}
	}
}

// encodeFrame encodes m at quality and fails the test on an error.
func encodeFrame(tb testing.TB, m image.Image, quality int) []byte {
	tb.Helper()
	frame, err := Encode(m, quality)
	if err != nil {
		tb.Fatal(err)
	}
	return frame
}

// TestUniformAlpha checks that alpha which is the same everywhere leaves
// the frame as it is for the opaque image: only the non-premultiplied
// colour is coded, and equal weights do not change the chroma.
func TestUniformAlpha(t *testing.T) {
	opaque := image.NewNRGBA(image.Rect(0, 0, 40, 24))
	for i := 0; i < len(opaque.Pix); i += 4 {
		opaque.SetNRGBA(i/4%40, i/4/40, color.NRGBA{uint8(i), uint8(i >> 3), uint8(i >> 5), 0xff})
	}
	want := encodeFrame(t, opaque, 75)
	for _, a := range []uint8{1, 0x80, 0xfe} {
		m := image.NewNRGBA(opaque.Rect)
		copy(m.Pix, opaque.Pix)
		for i := 3; i < len(m.Pix); i += 4 {
			m.Pix[i] = a
		}
		if !bytes.Equal(encodeFrame(t, m, 75), want) {
			t.Errorf("alpha %d: the frame differs from the opaque one", a)
		}
	}
}

// disc returns a width × height image whose pixels within radius of the
// centre are c and opaque, and whose other pixels have alpha 0 and the
// colour hidden(x, y).
func disc(width, height, radius int, c color.NRGBA, hidden func(x, y int) color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			dx, dy := x-width/2, y-height/2
			if dx*dx+dy*dy < radius*radius {
				m.SetNRGBA(x, y, c)
			} else {
				h := hidden(x, y)
				h.A = 0
				m.SetNRGBA(x, y, h)
			}
		}
	}
	return m
}

// noise returns a function of a pixel position with pseudo-random colours.
func noise(seed uint64) func(x, y int) color.NRGBA {
	return func(x, y int) color.NRGBA {
		v := seed ^ uint64(x)*0x9e3779b97f4a7c15 ^ uint64(y)*0xbf58476d1ce4e5b9
		v ^= v >> 31
		v *= 0x94d049bb133111eb
		v ^= v >> 29
		return color.NRGBA{uint8(v), uint8(v >> 8), uint8(v >> 16), 0}
	}
}

// TestHiddenColour checks that the colour of pixels with alpha 0 does not
// reach the frame: images that differ only there are coded identically,
// and a fully transparent image is coded with every macroblock skipped.
func TestHiddenColour(t *testing.T) {
	red := color.NRGBA{230, 20, 40, 0xff}
	black := disc(97, 61, 23, red, func(int, int) color.NRGBA { return color.NRGBA{} })
	for _, q := range []int{1, 75, 100} {
		want := encodeFrame(t, black, q)
		for seed := range uint64(3) {
			if !bytes.Equal(encodeFrame(t, disc(97, 61, 23, red, noise(seed)), q), want) {
				t.Errorf("quality %d, noise %d: the frame differs from the one over black", q, seed)
			}
		}
	}

	transparent := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	hide := noise(9)
	for y := range 48 {
		for x := range 64 {
			transparent.SetNRGBA(x, y, hide(x, y))
		}
	}
	frame, e := encodeWith(t, transparent, paramsForQuality(100))
	if n := e.countSkipped(); n != len(e.mbs) {
		t.Errorf("%d of %d macroblocks skipped, want all", n, len(e.mbs))
	}
	if err := imagetest.CompareYCbCr(decode(t, frame), e.reconstruction()); err != nil {
		t.Error(err)
	}
}

// TestAlphaEdges checks a saturated disc on a transparent background,
// whose straight colour is black as a premultiplied source leaves it. A
// chroma sample on the edge covers both, and without weighting by alpha
// the black would desaturate the visible pixels it shares a sample with,
// a fringe that no quality setting removes, at about 33 dB from quality 50
// to 90. Coding the edge as the disc's colour leaves only the quantization
// error.
func TestAlphaEdges(t *testing.T) {
	src := disc(96, 64, 25, color.NRGBA{230, 20, 40, 0xff}, func(int, int) color.NRGBA { return color.NRGBA{} })
	rgba := image.NewRGBA(src.Rect)
	for y := range 64 {
		for x := range 96 {
			rgba.Set(x, y, src.At(x, y))
		}
	}
	for _, q := range []int{50, 75, 90} {
		frame := encodeFrame(t, rgba, q)
		decoded := toRGB(decode(t, frame))
		got := image.NewNRGBA(src.Rect)
		for i := 0; i < len(got.Pix); i += 4 {
			copy(got.Pix[i:i+3], decoded.Pix[i:i+3])
			got.Pix[i+3] = src.Pix[i+3]
		}
		psnr, err := imagetest.PSNR(src, got)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("quality %d: %d bytes, PSNR %.2f dB", q, len(frame), psnr)
		if psnr < 40 {
			t.Errorf("quality %d: PSNR %.2f dB, want at least 40 dB", q, psnr)
		}
	}
}

// TestAlphaEdgeChroma checks the chroma samples on the transparent side of
// an edge, which cover only pixels with alpha 0 but which a decoder that
// interpolates chroma blends into the visible pixels beside them: each
// must decode to the colour of the visible side.
func TestAlphaEdgeChroma(t *testing.T) {
	red := color.NRGBA{230, 20, 40, 0xff}
	src := disc(96, 64, 25, red, noise(1))
	// The chroma of red, as toYCbCr computes it.
	r, g, b := 4*int32(red.R), 4*int32(red.G), 4*int32(red.B)
	wantU := int((cbR*r + cbG*g + cbB*b + 128<<18 + 1<<17) >> 18)
	wantV := int((crR*r + crG*g + crB*b + 128<<18 + 1<<17) >> 18)

	visible := func(cx, cy int) bool {
		for _, p := range []image.Point{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			if src.NRGBAAt(2*cx+p.X, 2*cy+p.Y).A != 0 {
				return true
			}
		}
		return false
	}
	for _, q := range []int{50, 75, 90} {
		m := decode(t, encodeFrame(t, src, q))
		n, worst := 0, 0
		for cy := range 32 {
			for cx := range 48 {
				if visible(cx, cy) {
					continue
				}
				edge := false
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						x, y := cx+dx, cy+dy
						if x >= 0 && x < 48 && y >= 0 && y < 32 && visible(x, y) {
							edge = true
						}
					}
				}
				if !edge {
					continue
				}
				n++
				i := m.COffset(2*cx, 2*cy)
				worst = max(worst, abs(int(m.Cb[i])-wantU), abs(int(m.Cr[i])-wantV))
			}
		}
		if n == 0 {
			t.Fatal("no chroma sample on the edge")
		}
		t.Logf("quality %d: %d samples, differing by up to %d", q, n, worst)
		if worst > 8 {
			t.Errorf("quality %d: chroma on the edge differs from the visible side by up to %d, want at most 8", q, worst)
		}
	}
}

// toRGB converts decoded planes to RGB with the inverse of the encoder's
// BT.601 conversion, upsampling chroma by repetition. image.YCbCr itself
// would convert with the full-range JFIF equations.
func toRGB(m *image.YCbCr) *image.RGBA {
	b := m.Bounds()
	out := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			yy := (float64(m.Y[m.YOffset(x, y)]) - 16) * 255 / 219
			cb := (float64(m.Cb[m.COffset(x, y)]) - 128) * 255 / 224
			cr := (float64(m.Cr[m.COffset(x, y)]) - 128) * 255 / 224
			r := yy + 1.402*cr
			g := yy - 0.344136*cb - 0.714136*cr
			bl := yy + 1.772*cb
			out.SetRGBA(x, y, color.RGBA{clampF(r), clampF(g), clampF(bl), 0xff})
		}
	}
	return out
}

func clampF(v float64) uint8 {
	return uint8(math.Round(min(max(v, 0), 255)))
}

// TestQuality checks the decoded frame, loop filter included, against the
// opaque images of the corpus: the PSNR at quality 75 must reach the floor
// of the interoperability tests, and higher quality must cost more bytes
// and give a higher PSNR, over the range from 1 to 100.
func TestQuality(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if !imagetest.Opaque(c.Image) {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			size := map[int]int{}
			psnr := map[int]float64{}
			for _, q := range []int{1, 75, 100} {
				frame, err := Encode(c.Image, q)
				if err != nil {
					t.Fatal(err)
				}
				size[q] = len(frame)
				if psnr[q], err = imagetest.PSNR(c.Image, toRGB(decode(t, frame))); err != nil {
					t.Fatal(err)
				}
				t.Logf("quality %3d: %6d bytes, PSNR %.2f dB", q, size[q], psnr[q])
			}
			if psnr[75] < 22 {
				t.Errorf("PSNR %.2f dB at quality 75, want at least 22 dB", psnr[75])
			}
			if size[100] <= size[1] {
				t.Errorf("%d bytes at quality 100, not more than %d at quality 1", size[100], size[1])
			}
			if psnr[100] <= psnr[1] {
				t.Errorf("PSNR %.2f dB at quality 100, not above %.2f dB at quality 1", psnr[100], psnr[1])
			}
		})
	}
}

// TestBlockCosts checks that the cost tables by which the encoder
// estimates the rate of a block add up what a tokenWriter coding it with
// the default probabilities does, over blocks with runs of zeros and
// magnitudes in every token class, for every block type, start position
// and context.
func TestBlockCosts(t *testing.T) {
	seed := uint64(1)
	next := func() uint64 {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return seed
	}
	for n := range 2000 {
		var coeffs [16]int16
		for i := range coeffs {
			r := next()
			switch r % 4 {
			case 0, 1:
				// Zero.
			case 2:
				coeffs[i] = int16(r>>8%5) - 2
			default:
				coeffs[i] = int16(int(r>>8%(2*maxLevel+1)) - maxLevel)
			}
		}
		// Cut the block short at a random position, so that it ends in
		// dct_eob at every position.
		for i := int(next() % 17); i < 16; i++ {
			coeffs[i] = 0
		}
		for typ := range numBlockTypes {
			for first := range 2 {
				for ctx := range numContexts {
					w := tokenWriter{probs: &defaultCoeffProbs}
					wantNZ := w.putBlock(&coeffs, typ, first, ctx)
					got, gotNZ := defaultBlockCosts.cost(&coeffs, typ, first, ctx)
					if got != w.cost || gotNZ != wantNZ {
						t.Fatalf("block %d %v, type %d, first %d, context %d: cost %d, %v, want %d, %v", n, coeffs, typ, first, ctx, got, gotNZ, w.cost, wantNZ)
					}
				}
			}
		}
	}
}

// TestQuantizeBlock checks quantizeBlock on random blocks of every block
// type, start position and context, at several quantizer indices: that
// the rate and non-zero flag it reports are what blockCosts.cost gives
// its levels, that its dequantized values are the levels times the step,
// that every level lies between zero and the one quantizer.quantize gives,
// and that its levels cost no more by rdCost than those of
// quantizer.quantize or any of their truncations.
func TestQuantizeBlock(t *testing.T) {
	seed := uint64(7)
	next := func() uint64 {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return seed
	}
	m := image.NewGray(image.Rect(0, 0, 16, 16))
	for _, qi := range []int{0, 20, 60, 127} {
		e, err := newEncoder(m, params{qIndex: qi})
		if err != nil {
			t.Fatal(err)
		}
		for n := range 500 {
			var in [16]int32
			scale := int32(1) << (next() % 11)
			for i := range in {
				if next()%3 != 0 {
					in[i] = int32(next()%uint64(2*scale+1)) - scale
				}
			}
			for _, tc := range []struct {
				q     *quantizer
				t     int
				first int
				shift uint
			}{
				{&e.qY2, blockTypeY2, 0, whtDistShift},
				{&e.qY, blockTypeYAfterY2, 1, dctDistShift},
				{&e.qY, blockTypeYWithDC, 0, dctDistShift},
				{&e.qUV, blockTypeUV, 0, dctDistShift},
			} {
				for ctx := range numContexts {
					var levels [16]int16
					var deq [16]int32
					rate, nz := e.quantizeBlock(&in, tc.q, tc.t, tc.first, ctx, tc.shift, &levels, &deq)
					name := fmt.Sprintf("index %d, block %d %v, type %d, context %d", qi, n, in, tc.t, ctx)
					wantRate, wantNZ := defaultBlockCosts.cost(&levels, tc.t, tc.first, ctx)
					if rate != wantRate || nz != wantNZ {
						t.Fatalf("%s: levels %v cost %d, %v, want %d, %v", name, levels, rate, nz, wantRate, wantNZ)
					}
					cost := func(l *[16]int16) int64 {
						var dist int64
						for i := tc.first; i < 16; i++ {
							z := zigzag[i]
							d := int64(in[z]) - int64(l[i])*int64(tc.q.step[min(z, 1)])
							dist += d * d << tc.shift
						}
						r, _ := defaultBlockCosts.cost(l, tc.t, tc.first, ctx)
						return dist + e.lambda*int64(r)
					}
					var plain [16]int16
					for i := tc.first; i < 16; i++ {
						z := zigzag[i]
						l, _ := tc.q.quantize(in[z], int(z))
						plain[i] = int16(l)
						if deq[z] != int32(levels[i])*tc.q.step[min(z, 1)] {
							t.Fatalf("%s: dequantized %v from levels %v", name, deq, levels)
						}
						if lv := int32(levels[i]); lv*int32(l) < 0 || max(lv, -lv) > max(l, -l) {
							t.Fatalf("%s: level %d at %d, beyond %d", name, lv, i, l)
						}
					}
					got := cost(&levels)
					for end := 16; end >= tc.first; end-- {
						trunc := plain
						for i := end; i < 16; i++ {
							trunc[i] = 0
						}
						if c := cost(&trunc); c < got {
							t.Fatalf("%s: levels %v cost %d, more than %d of %v", name, levels, got, c, trunc)
						}
					}
				}
			}
		}
	}
}

// TestBoolEncoder checks the boolean encoder against the decoder, and
// that its flush leaves the decoder all the bits it reads.
func TestBoolEncoder(t *testing.T) {
	type sym struct {
		b    bool
		prob uint8
	}
	var syms []sym
	s := uint32(1)
	for range 20000 {
		s = s*1664525 + 1013904223
		prob := uint8(s>>24) | 1
		// Mostly follow the probability, so that long runs of carries and
		// of 0xff bytes occur, as well as unlikely values.
		b := uint8(s>>8) >= prob
		if s>>4&15 == 0 {
			b = !b
		}
		syms = append(syms, sym{b, prob})
	}
	for _, p := range []uint8{1, 255} {
		for range 300 {
			syms = append(syms, sym{p == 1, p})
		}
	}
	e := newBoolEncoder()
	for _, s := range syms {
		e.putBool(s.b, s.prob)
	}
	e.putLiteral(0x5a5, 11)
	e.putSigned(-9, 4)
	d := newBoolDecoder(e.finish())
	for i, s := range syms {
		if got := d.readBool(s.prob); got != s.b {
			t.Fatalf("bool %d: got %v, want %v", i, got, s.b)
		}
	}
	if v := d.readLiteral(11); v != 0x5a5 {
		t.Errorf("literal %#x, want 0x5a5", v)
	}
	if v := d.readSigned(4); v != -9 {
		t.Errorf("signed value %d, want -9", v)
	}
	if d.eof {
		t.Error("the decoder read past the end of the flushed partition")
	}
}

// TestTransforms checks that the forward transforms invert the decoder's
// inverse transforms up to rounding.
func TestTransforms(t *testing.T) {
	s := uint32(7)
	rnd := func(n int32) int32 {
		s = s*1664525 + 1013904223
		return int32(s>>8)%(2*n+1) - n
	}
	for range 2000 {
		var in, coeffs, out [16]int32
		for i := range in {
			in[i] = rnd(255)
		}
		fdct(&in, &coeffs)
		idct(&coeffs, &out)
		for i := range in {
			if d := out[i] - in[i]; d < -1 || d > 1 {
				t.Fatalf("DCT of %v: inverse %v", in, out)
			}
		}

		for i := range in {
			in[i] = rnd(2040)
		}
		fwht(&in, &coeffs)
		iwht(&coeffs, &out)
		for i := range in {
			if d := out[i] - in[i]; d < -1 || d > 1 {
				t.Fatalf("WHT of %v: inverse %v", in, out)
			}
		}
	}
}

func TestLog2Fixed(t *testing.T) {
	for x := uint32(1); x <= 1<<16; x++ {
		want := math.Log2(float64(x)) * 65536
		if got := float64(log2Fixed(x)); got > want+1e-6 || got < want-2 {
			t.Fatalf("log2Fixed(%d) = %v, want %v rounded down", x, got, want)
		}
	}
}

func TestProbFromCounts(t *testing.T) {
	for _, tc := range []struct {
		n0, n1 uint32
		want   uint8
	}{
		{1, 0, 255}, {0, 1, 1}, {1, 1, 128}, {3, 1, 192}, {1, 1000000, 1},
	} {
		if got := probFromCounts(tc.n0, tc.n1); got != tc.want {
			t.Errorf("probFromCounts(%d, %d) = %d, want %d", tc.n0, tc.n1, got, tc.want)
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	for _, c := range imagetest.Corpus()[:2] {
		b.Run(c.Name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Encode(c.Image, 75); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
