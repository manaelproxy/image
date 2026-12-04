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

package av1

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// toYCbCr420 converts m to 4:2:0 with the JFIF matrix of image/color,
// each chroma sample the mean of the two by two pixels it covers, so
// that the encoder can be tested before the colour conversion of the
// avif package exists.
func toYCbCr420(m image.Image) *image.YCbCr {
	b := m.Bounds()
	out := image.NewYCbCr(image.Rect(0, 0, b.Dx(), b.Dy()), image.YCbCrSubsampleRatio420)
	cb := make([]int, len(out.Cb))
	cr := make([]int, len(out.Cr))
	n := make([]int, len(out.Cb))
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := color.YCbCrModel.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.YCbCr)
			out.Y[out.YOffset(x, y)] = c.Y
			i := out.COffset(x, y)
			cb[i] += int(c.Cb)
			cr[i] += int(c.Cr)
			n[i]++
		}
	}
	for i := range n {
		if n[i] > 0 {
			out.Cb[i] = uint8((cb[i] + n[i]/2) / n[i])
			out.Cr[i] = uint8((cr[i] + n[i]/2) / n[i])
		}
	}
	return out
}

func toGray(m image.Image) *image.Gray {
	b := m.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			out.Set(x, y, m.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// toPlanes10 converts m to 10-bit 4:2:0 planes, or monochrome ones if
// mono is set, by the BT.601 matrix in the full range from the 16-bit
// colour of each pixel, each chroma sample the mean of the two by two
// pixels it covers, so that the samples use all ten bits rather than
// being 8-bit ones shifted.
func toPlanes10(m image.Image, mono bool) *ycbcr.Planes {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	cw, ch := (w+1)/2, (h+1)/2
	p := &ycbcr.Planes{Width: w, Height: h, BitDepth: 10, Monochrome: mono, SubsamplingX: true, SubsamplingY: true,
		Y: make([]uint16, w*h), YStride: w}
	var cb, cr []float64
	var n []int
	if !mono {
		p.Cb, p.Cr, p.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
		cb, cr, n = make([]float64, cw*ch), make([]float64, cw*ch), make([]int, cw*ch)
	}
	for y := range h {
		for x := range w {
			r, g, bl, _ := m.At(b.Min.X+x, b.Min.Y+y).RGBA()
			rf, gf, bf := float64(r)/0xffff, float64(g)/0xffff, float64(bl)/0xffff
			yf := 0.299*rf + 0.587*gf + 0.114*bf
			p.Y[y*w+x] = uint16(math.Round(yf * 1023))
			if !mono {
				i := y/2*cw + x/2
				cb[i] += (bf-yf)/1.772 + 0.5
				cr[i] += (rf-yf)/1.402 + 0.5
				n[i]++
			}
		}
	}
	for i := range n {
		p.Cb[i] = uint16(min(max(math.Round(cb[i]/float64(n[i])*1023), 0), 1023))
		p.Cr[i] = uint16(min(max(math.Round(cr[i]/float64(n[i])*1023), 0), 1023))
	}
	return p
}

// decodeEncoded parses e.Data and decodes its frame with the reading
// direction of the tile syntax, checking that the headers are the ones
// that were written, and filters it as decodeFrame does. A frame of
// several tiles is also decoded in three goroutines, which must give the
// same frame.
func decodeEncoded(t *testing.T, e *Encoded, trace *[]int) *frameState {
	t.Helper()
	f, _ := decodeEncodedLevels(t, e, trace)
	return f
}

// decodeEncodedLevels is decodeEncoded, and also returns the levels of
// every transform block whose coefficients are coded.
func decodeEncodedLevels(t *testing.T, e *Encoded, trace *[]int) (*frameState, []int32) {
	t.Helper()
	tu, err := ParseTemporalUnit(e.Data, nil)
	if err != nil {
		t.Fatalf("ParseTemporalUnit: %v", err)
	}
	if !reflect.DeepEqual(tu.Sequence, e.Sequence) {
		t.Fatalf("sequence header %+v, want %+v", tu.Sequence, e.Sequence)
	}
	if len(tu.Frames) != 1 {
		t.Fatalf("%d frames, want 1", len(tu.Frames))
	}
	fr := tu.Frames[0]
	if fr.OBUHeader.Type != OBUFrame || fr.Header.FrameType != KeyFrame || !fr.Header.ShowFrame {
		t.Fatalf("frame OBU type %d, frame type %d, shown %v; want a shown key frame in a frame OBU",
			fr.OBUHeader.Type, fr.Header.FrameType, fr.Header.ShowFrame)
	}
	var levels []int32
	f, err := decodeTilesLevels(tu.Sequence, fr.Header, fr.Tiles, trace, &levels)
	if err != nil {
		t.Fatalf("decodeTiles: %v", err)
	}
	f.wrapUp()
	// The tiles decoded in several goroutines give the same frame.
	if len(fr.Tiles) > 1 {
		g, err := decodeFrame(tu.Sequence, fr.Header, fr.Tiles, decodeParams{workers: 3})
		if err != nil {
			t.Fatalf("decodeFrame in three goroutines: %v", err)
		}
		if !reflect.DeepEqual(g, f) {
			t.Fatal("three goroutines decode a frame that differs from that of one")
		}
	}
	return f, levels
}

// checkRoundTrip encodes img with p and checks that reading the output
// back reads every symbol written, every level of the coefficients as
// the encoder chose it, and reconstructs the same frame.
func checkRoundTrip(t *testing.T, img image.Image, p encodeParams) *Encoded {
	t.Helper()
	src, err := newSource(img)
	if err != nil {
		t.Fatalf("newSource: %v", err)
	}
	return checkSourceRoundTrip(t, src, p)
}

// checkPlanesRoundTrip is checkRoundTrip for planes that EncodePlanes
// encodes.
func checkPlanesRoundTrip(t *testing.T, planes *ycbcr.Planes, p encodeParams) *Encoded {
	t.Helper()
	src, err := newPlanesSource(planes)
	if err != nil {
		t.Fatalf("newPlanesSource: %v", err)
	}
	return checkSourceRoundTrip(t, src, p)
}

// checkSourceRoundTrip is checkRoundTrip for a source.
func checkSourceRoundTrip(t *testing.T, src *source, p encodeParams) *Encoded {
	t.Helper()
	var wrote, read []int
	var wroteLevels []int32
	p.trace, p.levels = &wrote, &wroteLevels
	width, height := src.width, src.height
	e, err := encodeSource(src, p)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	f, readLevels := decodeEncodedLevels(t, e, &read)
	if !slices.Equal(read, wrote) {
		t.Fatalf("read %d symbols that differ from the %d written", len(read), len(wrote))
	}
	if !slices.Equal(readLevels, wroteLevels) {
		t.Fatalf("read %d levels that differ from the %d written", len(readLevels), len(wroteLevels))
	}
	if f.bitDepth == 8 {
		if e.Samples != nil {
			t.Fatal("8-bit frame with Samples")
		}
		if got := f.image(width, height); !reflect.DeepEqual(got, e.Reconstruction) {
			t.Fatal("decoded frame differs from the encoder's reconstruction")
		}
		return e
	}
	if e.Reconstruction != nil || e.Samples == nil {
		t.Fatalf("%d-bit frame with Reconstruction %T and Samples %v", f.bitDepth, e.Reconstruction, e.Samples != nil)
	}
	if d := diffPlanes(f.planes(width, height), e.Samples); d != "" {
		t.Fatalf("decoded frame differs from the encoder's reconstruction: %s", d)
	}
	return e
}

// diffPlanes describes the first difference between the samples of got
// and want, or returns "".
func diffPlanes(got, want *ycbcr.Planes) string {
	if got.Width != want.Width || got.Height != want.Height || got.BitDepth != want.BitDepth || got.Monochrome != want.Monochrome {
		return fmt.Sprintf("%d × %d samples of %d bits, monochrome %v; want %d × %d of %d bits, monochrome %v",
			got.Width, got.Height, got.BitDepth, got.Monochrome, want.Width, want.Height, want.BitDepth, want.Monochrome)
	}
	type pl struct {
		name       string
		g, w       []uint16
		gs, ws     int
		width, hgt int
	}
	planes := []pl{{"Y", got.Y, want.Y, got.YStride, want.YStride, got.Width, got.Height}}
	if !got.Monochrome {
		cw, ch := (got.Width+1)/2, (got.Height+1)/2
		planes = append(planes, pl{"Cb", got.Cb, want.Cb, got.CStride, want.CStride, cw, ch}, pl{"Cr", got.Cr, want.Cr, got.CStride, want.CStride, cw, ch})
	}
	for _, p := range planes {
		for y := range p.hgt {
			for x := range p.width {
				if g, w := p.g[y*p.gs+x], p.w[y*p.ws+x]; g != w {
					return fmt.Sprintf("%s sample (%d, %d) is %d, want %d", p.name, x, y, g, w)
				}
			}
		}
	}
	return ""
}

// testBaseQIdx is the base_q_idx of the tests that need one, in the
// middle of the range.
const testBaseQIdx = 128

// skipUnderRace skips a test that measures what the encoder produces,
// rather than checking the syntax it writes, under the race detector:
// the tests that check the syntax already run the encoder's goroutines
// under it, so the detector would find nothing more, and its slowdown
// would take the package's tests past their time limit. The runs
// without the detector check the test.
func skipUnderRace(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("measures the encoder's output, which the race detector only slows down")
	}
}

// largeImage is the number of pixels from which an image counts as
// large for encoderCorpus: more than any generated image of the corpus
// has, so that only the photograph of 750 × 562 pixels is large.
const largeImage = 256 * 256

// encoderCorpus returns the corpus that the round trip of the encoder is
// checked over: all of it, or without the large images under the race
// detector, where the photograph alone would take minutes to encode, as
// skipUnderRace explains.
func encoderCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); !raceEnabled || b.Dx()*b.Dy() < largeImage {
			cs = append(cs, c)
		}
	}
	return cs
}

func TestEncodeCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420"
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				name, img = c.Name+"/400", toGray(c.Image)
			}
			t.Run(name, func(t *testing.T) { checkRoundTrip(t, img, encodeParams{baseQIdx: testBaseQIdx}) })
		}
	}
}

// TestEncodePlanesCorpus checks the round trip of the encoder's own
// choices for 10-bit planes, 4:2:0 and monochrome, over the corpus, or
// under the race detector over its images of fewer than 128 × 128
// pixels, which TestEncodeCorpus searches in the same goroutines at 8
// bits.
func TestEncodePlanesCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		if b := c.Image.Bounds(); raceEnabled && b.Dx()*b.Dy() >= 128*128 {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420p10"
			if mono {
				name = c.Name + "/400p10"
			}
			planes := toPlanes10(c.Image, mono)
			t.Run(name, func(t *testing.T) {
				e := checkPlanesRoundTrip(t, planes, encodeParams{baseQIdx: testBaseQIdx})
				if cc := e.Sequence.ColorConfig; e.Sequence.Profile != 0 || cc.BitDepth != 10 || cc.MonoChrome != mono {
					t.Errorf("profile %d, %d bits, monochrome %v; want profile 0, 10 bits, monochrome %v", e.Sequence.Profile, cc.BitDepth, cc.MonoChrome, mono)
				}
			})
		}
	}
}

// TestEncodePlanes8 checks that EncodePlanes encodes 8-bit planes as
// Encode encodes the image of the same samples, on a photograph, a
// gradient and images of odd sizes, or under the race detector, where
// the photograph alone takes most of a minute, on the others.
func TestEncodePlanes8(t *testing.T) {
	names := []string{"gradient-radial", "odd-129x67", "odd-3x5"}
	if !raceEnabled {
		names = append(names, "photo-rgba")
	}
	for _, c := range corpusImages(t, names...) {
		for _, mono := range []bool{false, true} {
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				img = toGray(c.Image)
			}
			planes := samplesOf(img)
			for _, q := range []int{MaxQuality, DefaultQuality, 20} {
				t.Run(fmt.Sprintf("%s/mono=%v/q%d", c.Name, mono, q), func(t *testing.T) {
					want, err := Encode(img, &Options{Quality: q})
					if err != nil {
						t.Fatal(err)
					}
					got, err := EncodePlanes(planes, &Options{Quality: q})
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got.Data, want.Data) || !reflect.DeepEqual(got.Reconstruction, want.Reconstruction) || got.Samples != nil {
						t.Error("EncodePlanes differs from Encode")
					}
				})
			}
		}
	}
}

// corpusImages returns the images of the corpus named names.
func corpusImages(t *testing.T, names ...string) []imagetest.Case {
	t.Helper()
	var cs []imagetest.Case
	for _, n := range names {
		i := slices.IndexFunc(imagetest.Corpus(), func(c imagetest.Case) bool { return c.Name == n })
		if i < 0 {
			t.Fatalf("no corpus image %q", n)
		}
		cs = append(cs, imagetest.Corpus()[i])
	}
	return cs
}

// samplesOf returns the samples of an *image.YCbCr with 4:2:0
// subsampling or an *image.Gray as 8-bit planes.
func samplesOf(m image.Image) *ycbcr.Planes {
	widen := func(pix []uint8, stride, w, h int) []uint16 {
		out := make([]uint16, w*h)
		for y := range h {
			for x := range w {
				out[y*w+x] = uint16(pix[y*stride+x])
			}
		}
		return out
	}
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	p := &ycbcr.Planes{Width: w, Height: h, BitDepth: 8, SubsamplingX: true, SubsamplingY: true, YStride: w}
	switch m := m.(type) {
	case *image.Gray:
		p.Monochrome, p.Y = true, widen(m.Pix, m.Stride, w, h)
	case *image.YCbCr:
		cw, ch := (w+1)/2, (h+1)/2
		p.Y = widen(m.Y, m.YStride, w, h)
		p.Cb, p.Cr, p.CStride = widen(m.Cb, m.CStride, cw, ch), widen(m.Cr, m.CStride, cw, ch), cw
	}
	return p
}

// TestEncodePlanesQuality checks that a 10-bit frame coded losslessly
// reproduces its planes, and that a coarser quantizer never gives a
// higher PSNR.
func TestEncodePlanesQuality(t *testing.T) {
	skipUnderRace(t)
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() >= largeImage || c.Kind == imagetest.Alpha {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420p10"
			if mono {
				name = c.Name + "/400p10"
			}
			planes := toPlanes10(c.Image, mono)
			t.Run(name, func(t *testing.T) {
				e, err := EncodePlanes(planes, &Options{Quality: MaxQuality})
				if err != nil {
					t.Fatal(err)
				}
				if d := diffPlanes(e.Samples, planes); d != "" {
					t.Errorf("lossless frame differs from the planes: %s", d)
				}
				prev := math.Inf(1)
				for _, q := range []uint8{20, 80, 160, 255} {
					src, err := newPlanesSource(planes)
					if err != nil {
						t.Fatal(err)
					}
					e, err := encodeSource(src, encodeParams{baseQIdx: q})
					if err != nil {
						t.Fatal(err)
					}
					psnr := samplesPSNR(planes, e.Samples)
					t.Logf("base_q_idx %d: %d bytes, %.2f dB", q, len(e.Data), psnr)
					if psnr > prev {
						t.Errorf("base_q_idx %d gives %.2f dB, more than the finer quantizer before it", q, psnr)
					}
					prev = psnr
				}
			})
		}
	}
}

// samplesPSNR returns the PSNR of got against want, planes of the same
// format, over their samples, relative to the range of their bit depth.
func samplesPSNR(want, got *ycbcr.Planes) float64 {
	var sse, n float64
	add := func(w, g []uint16, ws, gs, width, height int) {
		for y := range height {
			for x := range width {
				d := float64(w[y*ws+x]) - float64(g[y*gs+x])
				sse += d * d
			}
		}
		n += float64(width * height)
	}
	add(want.Y, got.Y, want.YStride, got.YStride, want.Width, want.Height)
	if !want.Monochrome {
		cw, ch := (want.Width+1)/2, (want.Height+1)/2
		add(want.Cb, got.Cb, want.CStride, got.CStride, cw, ch)
		add(want.Cr, got.Cr, want.CStride, got.CStride, cw, ch)
	}
	if sse == 0 {
		return math.Inf(1)
	}
	peak := float64(int(1)<<want.BitDepth - 1)
	return 10 * math.Log10(peak*peak*n/sse)
}

// randomChooser chooses every partition, mode, transform type and level
// at random among those the syntax can code, so that every path of the
// tile syntax is taken.
type randomChooser struct{ r *rand.Rand }

func (c *randomChooser) partition(_ *tileCoder, _, _ int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	var ps []partition
	for p := range numPartitions {
		if validPartition(p, bSize, hasRows, hasCols) {
			ps = append(ps, p)
		}
	}
	// Split large blocks more often, so that small blocks are common.
	if bSize >= block32x32 && c.r.IntN(2) == 0 && validPartition(partitionSplit, bSize, hasRows, hasCols) {
		return partitionSplit, false
	}
	return ps[c.r.IntN(len(ps))], false
}

func (c *randomChooser) modes(t *tileCoder) {
	b := &t.b
	b.skip = c.r.IntN(3) == 0
	// The segment first, since Lossless, which chroma from luma
	// depends on, is that of the segment.
	randomSegment(c.r, t)
	b.yMode = predMode(c.r.IntN(intraModes))
	b.uvMode = predMode(c.r.IntN(intraModes))
	b.angleDeltaY = c.r.IntN(2*maxAngleDelta+1) - maxAngleDelta
	b.angleDeltaUV = c.r.IntN(2*maxAngleDelta+1) - maxAngleDelta
	// Filter intra, which the syntax codes only for DC_PRED in a block of
	// up to 32 × 32 samples with enable_filter_intra, and chroma from
	// luma, with alphas that are not both 0.
	if t.f.seq.EnableFilterIntra && c.r.IntN(3) == 0 {
		b.yMode, b.useFilterIntra = dcPred, true
		b.filterIntraMode = filterIntraMode(c.r.IntN(intraFilterModes))
	}
	if t.cflAllowed() && c.r.IntN(3) == 0 {
		b.uvMode = uvCflPred
		for b.cflAlphaU == 0 && b.cflAlphaV == 0 {
			b.cflAlphaU, b.cflAlphaV = c.r.IntN(2*cflAlphabetSize+1)-cflAlphabetSize, c.r.IntN(2*cflAlphabetSize+1)-cflAlphabetSize
		}
	}
	randomScreenContent(c.r, t)
	randomTxSize(c.r, t)
	if t.f.cdefIdx != nil {
		b.cdefIdx = c.r.IntN(1 << t.f.hdr.CDEF.Bits)
	}
}

// randomTxSize gives the current block, whose other modes are chosen, in
// a frame with TX_MODE_SELECT, a transform size split a random number of
// times, or if it uses intra block copy and codes a transform size tree,
// a random tree, where the block can code them.
func randomTxSize(r *rand.Rand, t *tileCoder) {
	b := &t.b
	if t.f.hdr.TxMode != TxModeSelect || b.lossless || b.miSize == block4x4 {
		return
	}
	if !b.useIntrabc {
		for range r.IntN(min(int(maxTxDepthOf[b.miSize]), maxTxDepth) + 1) {
			b.txSize = splitTxSize[b.txSize]
		}
		return
	}
	if b.skip {
		return
	}
	maxTxSz := maxTxSizeRect[b.miSize]
	txW4, txH4 := int(txWidth[maxTxSz])>>2, int(txHeight[maxTxSz])>>2
	for row := b.miRow; row < b.miRow+int(numH4[b.miSize]); row += txH4 {
		for col := b.miCol; col < b.miCol+int(numW4[b.miSize]); col += txW4 {
			randomVarTx(r, t, row, col, maxTxSz, 0)
		}
	}
}

// randomVarTx sets InterTxSizes over the transform block of size txSz at
// mode info position row, col to a random tree, which read_var_tx_size()
// codes at depth.
func randomVarTx(r *rand.Rand, t *tileCoder, row, col int, txSz txSize, depth int) {
	if row >= t.f.miRows || col >= t.f.miCols {
		return
	}
	w4, h4 := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	if txSz != tx4x4 && depth < maxVarTxDepth && r.IntN(2) == 0 {
		sub := splitTxSize[txSz]
		for i := 0; i < h4; i += int(txHeight[sub]) >> 2 {
			for j := 0; j < w4; j += int(txWidth[sub]) >> 2 {
				randomVarTx(r, t, row+i, col+j, sub, depth+1)
			}
		}
		return
	}
	t.setInterTxSizes(row, col, w4, h4, txSz)
}

// randomScreenContent gives the current block, whose other modes are
// chosen, intra block copy with a motion vector chosen at random among
// those that is_mv_valid() allows, or palettes of random colours, some
// from the palette cache, with random colour index maps, where the frame
// and the block allow them.
func randomScreenContent(r *rand.Rand, t *tileCoder) {
	b := &t.b
	if t.f.hdr.AllowIntraBC && r.IntN(2) == 0 {
		pred := t.predMV()
		for range 64 {
			b.mv[0] = pred
			if r.IntN(4) > 0 {
				// A source block anywhere in the tile up to the current
				// block's bottom row.
				y := t.miRowStart*4 + r.IntN((b.miRow-t.miRowStart)*4+1)
				x := t.miColStart*4 + r.IntN((t.miColEnd-t.miColStart)*4)
				b.mv[0] = motionVector{int32(y-b.miRow*4) * 8, int32(x-b.miCol*4) * 8}
			}
			d0, d1 := b.mv[0][0]-pred[0], b.mv[0][1]-pred[1]
			if t.isMVValid() && max(d0, -d0) <= 1<<14 && max(d1, -d1) <= 1<<14 {
				b.useIntrabc = true
				return
			}
		}
	}
	if !t.paletteAllowed() {
		return
	}
	bw, bh := blockWidth(b.miSize), blockHeight(b.miSize)
	if r.IntN(2) == 0 {
		b.yMode = dcPred
		b.paletteSizeY = 2 + r.IntN(paletteColors-1)
		b.paletteColors[0] = randomPalette(r, t, 0, b.paletteSizeY, true)
		randomColorMap(r, &t.colorMap[0], b.paletteSizeY, bw, bh)
	}
	if b.hasChroma && r.IntN(2) == 0 {
		b.uvMode = dcPred
		b.paletteSizeUV = 2 + r.IntN(paletteColors-1)
		b.paletteColors[1] = randomPalette(r, t, 1, b.paletteSizeUV, false)
		for i := range b.paletteSizeUV {
			b.paletteColors[2][i] = uint16(r.IntN(1 << t.f.bitDepth))
		}
		b.paletteDeltaV = r.IntN(4) > 0
		cw, ch := max(bw>>t.f.subX, 4), max(bh>>t.f.subY, 4)
		randomColorMap(r, &t.colorMap[1], b.paletteSizeUV, cw, ch)
	}
}

// randomPalette returns n colours in ascending order for the
// palette of plane, 0 for luma and 1 for chroma, some from its palette
// cache and the others close together or anywhere; distinct ones if
// distinct is set.
func randomPalette(r *rand.Rand, t *tileCoder, plane, n int, distinct bool) [paletteColors]uint16 {
	var cache [2 * paletteColors]uint16
	cacheN := t.paletteCache(plane, &cache)
	var colors []uint16
	maxV := 1 << t.f.bitDepth
	base, spread := r.IntN(maxV), n+r.IntN(maxV-n)
	for len(colors) < n {
		c := uint16((base + r.IntN(spread)) % maxV)
		if cacheN > 0 && r.IntN(2) == 0 {
			c = cache[r.IntN(cacheN)]
		}
		if !distinct || !slices.Contains(colors, c) {
			colors = append(colors, c)
		}
	}
	slices.Sort(colors)
	var p [paletteColors]uint16
	copy(p[:], colors)
	return p
}

// randomColorMap fills the w × h colour index map m with indices of a
// palette of n colours, each the one to its left or above at random, or
// any.
func randomColorMap(r *rand.Rand, m *[paletteMapStride * 64]uint8, n, w, h int) {
	for i := range h {
		for j := range w {
			v := uint8(r.IntN(n))
			switch k := r.IntN(4); {
			case k == 0 && j > 0:
				v = m[i*paletteMapStride+j-1]
			case k == 1 && i > 0:
				v = m[(i-1)*paletteMapStride+j]
			}
			m[i*paletteMapStride+j] = v
		}
	}
}

// quantize gives the transform block a random type and random levels,
// up to a random end in its scan: most of them small, some needing the
// longest Exp-Golomb codes, and some blocks with none.
func (c *randomChooser) quantize(_ *tileCoder, _, _, _ int, txSz txSize, types []txType, quant []int32) txType {
	typ := types[c.r.IntN(len(types))]
	n := min(int(txWidth[txSz]), 32) * min(int(txHeight[txSz]), 32)
	clear(quant[:n])
	if c.r.IntN(4) == 0 {
		return typ
	}
	scan := getScan(txSz, typ)
	end := 1 + c.r.IntN(n)
	if c.r.IntN(2) == 0 {
		end = 1 + c.r.IntN(min(n, 8))
	}
	for _, pos := range scan[:end] {
		var v int32
		switch k := c.r.IntN(16); {
		case k < 6:
		case k < 12:
			v = 1 + c.r.Int32N(3)
		case k < 15:
			v = 1 + c.r.Int32N(40)
		default:
			v = 1 + c.r.Int32N(maxLevel)>>c.r.IntN(20)
		}
		if c.r.IntN(2) == 0 {
			v = -v
		}
		quant[pos] = v
	}
	return typ
}

func TestEncodeRandomChoices(t *testing.T) {
	src := imagetest.Corpus()[1].Image // photo-rgba
	sub := func(w, h int) image.Image {
		return src.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(image.Rect(0, 0, w, h))
	}
	q := uint8(testBaseQIdx)
	for _, tc := range []struct {
		name   string
		w, h   int
		params encodeParams
	}{
		{name: "1x1", w: 1, h: 1, params: encodeParams{baseQIdx: q}},
		{name: "3x5", w: 3, h: 5, params: encodeParams{baseQIdx: q}},
		{name: "17x13", w: 17, h: 13, params: encodeParams{baseQIdx: q}},
		{name: "70x130", w: 70, h: 130, params: encodeParams{baseQIdx: q}},
		{name: "256x192", w: 256, h: 192, params: encodeParams{baseQIdx: q}},
		{name: "tiles", w: 256, h: 192, params: encodeParams{baseQIdx: q, tileColsLog2: 2, tileRowsLog2: 1}},
		// Each range of base_q_idx has its own default coefficient CDFs.
		{name: "q1", w: 100, h: 60, params: encodeParams{baseQIdx: 1}},
		{name: "q40", w: 100, h: 60, params: encodeParams{baseQIdx: 40}},
		{name: "q100", w: 100, h: 60, params: encodeParams{baseQIdx: 100}},
		{name: "q255", w: 100, h: 60, params: encodeParams{baseQIdx: 255}},
		{name: "lossless", w: 100, h: 60},
		{name: "lossless-tiles", w: 200, h: 140, params: encodeParams{tileColsLog2: 1, tileRowsLog2: 1}},
		// Filter intra and the intra edge filter, each on its own and
		// together; chroma from luma needs no flag, so every case codes
		// it.
		{name: "filter-intra", w: 70, h: 130, params: encodeParams{baseQIdx: q, filterIntra: true}},
		{name: "edge-filter", w: 70, h: 130, params: encodeParams{baseQIdx: q, edgeFilter: true}},
		{name: "intra-tools", w: 256, h: 192, params: encodeParams{baseQIdx: q, filterIntra: true, edgeFilter: true}},
		{name: "intra-tools-tiles", w: 256, h: 192, params: encodeParams{baseQIdx: q, filterIntra: true, edgeFilter: true, tileColsLog2: 2, tileRowsLog2: 1}},
		{name: "lossless-intra-tools", w: 100, h: 60, params: encodeParams{filterIntra: true, edgeFilter: true}},
		// Palettes, with and without the other intra tools, and intra
		// block copy, which needs INTRABC_DELAY_SB64 superblocks before
		// the block it predicts.
		{name: "palette", w: 70, h: 130, params: encodeParams{baseQIdx: q, screenContent: true}},
		{name: "palette-intra-tools", w: 100, h: 60, params: encodeParams{baseQIdx: q, screenContent: true, filterIntra: true, edgeFilter: true}},
		{name: "lossless-palette", w: 100, h: 60, params: encodeParams{screenContent: true}},
		{name: "intrabc", w: 320, h: 320, params: encodeParams{baseQIdx: q, intrabc: true}},
		{name: "intrabc-tiles", w: 640, h: 330, params: encodeParams{baseQIdx: q, intrabc: true, tileColsLog2: 1, tileRowsLog2: 1}},
		{name: "lossless-intrabc", w: 330, h: 270, params: encodeParams{intrabc: true}},
		// Segmentation, with a lossless segment, with few segments, and
		// with segment_id before skip; delta q and delta lf at each
		// delta_q_res and delta_lf_res, with and without delta_lf_multi;
		// and all of them with tiles and with the other tools. A frame
		// that allows intra block copy codes no delta lf.
		{name: "segmentation", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: segmentHeader(segmentsAll, false, 0, false, 0, false)}},
		{name: "segmentation-lossless", w: 100, h: 60, params: encodeParams{baseQIdx: q, header: segmentHeader(segmentsLossless, false, 0, false, 0, false)}},
		{name: "segmentation-few", w: 100, h: 60, params: encodeParams{baseQIdx: q, header: segmentHeader(segmentsFew, false, 0, false, 0, false)}},
		{name: "segmentation-preskip", w: 100, h: 60, params: encodeParams{baseQIdx: q, header: segmentHeader(segmentsPreSkip, false, 0, false, 0, false)}},
		{name: "lossless-segments", w: 100, h: 60, params: encodeParams{header: segmentHeader(segmentsLossless, false, 0, false, 0, false)}},
		{name: "delta-q", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: segmentHeader(nil, true, 0, false, 0, false)}},
		{name: "delta-q-res3", w: 256, h: 192, params: encodeParams{baseQIdx: 20, header: segmentHeader(nil, true, 3, false, 0, false)}},
		{name: "delta-lf", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: segmentHeader(nil, true, 1, true, 3, false)}},
		{name: "delta-lf-multi", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: segmentHeader(nil, true, 2, true, 1, true)}},
		{name: "segmentation-delta-tiles", w: 256, h: 192, params: encodeParams{baseQIdx: q, tileColsLog2: 2, tileRowsLog2: 1, header: segmentHeader(segmentsAll, true, 1, true, 0, true)}},
		{name: "segmentation-delta-lossless", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: segmentHeader(segmentsLossless, true, 0, true, 0, false)}},
		{name: "segmentation-delta-tools", w: 256, h: 192, params: encodeParams{baseQIdx: q, filterIntra: true, edgeFilter: true, screenContent: true, header: segmentHeader(segmentsPreSkip, true, 1, true, 1, true)}},
		{name: "segmentation-delta-intrabc", w: 320, h: 320, params: encodeParams{baseQIdx: q, intrabc: true, header: segmentHeader(segmentsAll, true, 1, false, 0, false)}},
		// TX_MODE_SELECT, with the other tools, with intra block copy,
		// whose blocks code transform size trees, with a lossless
		// segment, whose blocks code no transform size, and with tiles.
		{name: "tx-select", w: 256, h: 192, params: encodeParams{baseQIdx: q, txModeSelect: true}},
		{name: "tx-select-q1", w: 100, h: 60, params: encodeParams{baseQIdx: 1, txModeSelect: true}},
		{name: "tx-select-tools", w: 256, h: 192, params: encodeParams{baseQIdx: q, txModeSelect: true, filterIntra: true, edgeFilter: true, screenContent: true}},
		{name: "tx-select-intrabc", w: 320, h: 320, params: encodeParams{baseQIdx: q, txModeSelect: true, intrabc: true}},
		{name: "tx-select-segmentation", w: 256, h: 192, params: encodeParams{baseQIdx: q, txModeSelect: true, header: segmentHeader(segmentsLossless, true, 1, true, 0, false)}},
		{name: "tx-select-intrabc-segmentation", w: 320, h: 320, params: encodeParams{baseQIdx: q, txModeSelect: true, intrabc: true, header: segmentHeader(segmentsAll, true, 1, false, 0, false)}},
		{name: "tx-select-tiles", w: 640, h: 330, params: encodeParams{baseQIdx: q, txModeSelect: true, intrabc: true, tileColsLog2: 1, tileRowsLog2: 1}},
		// 10 bits, whose quantizers, palettes, prediction and
		// reconstruction depend on BitDepth: at each range of base_q_idx,
		// lossless, with every tool, and with segments and deltas.
		{name: "10-bit", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: q}},
		{name: "10-bit-q1", w: 100, h: 60, params: encodeParams{bitDepth: 10, baseQIdx: 1}},
		{name: "10-bit-q40", w: 100, h: 60, params: encodeParams{bitDepth: 10, baseQIdx: 40}},
		{name: "10-bit-q255", w: 100, h: 60, params: encodeParams{bitDepth: 10, baseQIdx: 255}},
		{name: "10-bit-lossless", w: 100, h: 60, params: encodeParams{bitDepth: 10}},
		{name: "10-bit-tools", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: q, txModeSelect: true, filterIntra: true, edgeFilter: true, screenContent: true}},
		{name: "10-bit-lossless-tools", w: 100, h: 60, params: encodeParams{bitDepth: 10, filterIntra: true, edgeFilter: true, screenContent: true}},
		{name: "10-bit-intrabc", w: 320, h: 320, params: encodeParams{bitDepth: 10, baseQIdx: q, txModeSelect: true, intrabc: true}},
		{name: "10-bit-segmentation", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: q, header: segmentHeader(segmentsLossless, true, 1, true, 0, true)}},
		{name: "10-bit-qmatrix", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: 0x93, header: fuzzSegmentation(0x85, false)}},
		// CDEF at each cdef_bits, after the loop filter, with a lossless
		// segment, whose blocks it filters too, with tiles and at 10
		// bits; and in a frame coded lossless or that allows intra block
		// copy, where read_cdef() codes nothing.
		{name: "cdef", w: 256, h: 192, params: encodeParams{baseQIdx: q, cdef: true, header: cdefHeader(3, 1)}},
		{name: "cdef-bits0", w: 100, h: 60, params: encodeParams{baseQIdx: q, cdef: true, header: cdefHeader(0, 2)}},
		{name: "cdef-bits1", w: 100, h: 60, params: encodeParams{baseQIdx: q, cdef: true, header: cdefHeader(1, 3)}},
		{name: "cdef-loop-filter", w: 256, h: 192, params: encodeParams{baseQIdx: q, cdef: true, header: headers(cdefHeader(2, 4), fuzzLoopHeader(0x93))}},
		{name: "cdef-segmentation", w: 256, h: 192, params: encodeParams{baseQIdx: q, cdef: true, header: headers(cdefHeader(3, 5), segmentHeader(segmentsLossless, true, 1, true, 0, false))}},
		{name: "cdef-tiles", w: 640, h: 330, params: encodeParams{baseQIdx: q, cdef: true, tileColsLog2: 1, tileRowsLog2: 1, header: cdefHeader(3, 6)}},
		{name: "cdef-lossless", w: 100, h: 60, params: encodeParams{cdef: true, header: cdefHeader(3, 7)}},
		{name: "cdef-intrabc", w: 320, h: 320, params: encodeParams{baseQIdx: q, cdef: true, intrabc: true, header: cdefHeader(3, 8)}},
		{name: "10-bit-cdef", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: q, cdef: true, txModeSelect: true, header: headers(cdefHeader(3, 9), fuzzLoopHeader(0x5c))}},
		// Superres at the smallest and the largest denominators, after
		// the loop filter and CDEF, with tiles, in a frame coded
		// lossless, which superres keeps from being all lossless, and at
		// 10 bits.
		{name: "superres-9", w: 100, h: 60, params: encodeParams{baseQIdx: q, superresDenom: 9}},
		{name: "superres-16", w: 256, h: 192, params: encodeParams{baseQIdx: q, superresDenom: 16}},
		{name: "superres-3x5", w: 3, h: 5, params: encodeParams{baseQIdx: q, superresDenom: 16}},
		{name: "superres-filters", w: 256, h: 192, params: encodeParams{baseQIdx: q, superresDenom: 13, cdef: true, header: headers(cdefHeader(3, 10), fuzzLoopHeader(0x93))}},
		{name: "superres-tiles", w: 640, h: 330, params: encodeParams{baseQIdx: q, superresDenom: 11, tileColsLog2: 1, tileRowsLog2: 1}},
		{name: "superres-lossless", w: 100, h: 60, params: encodeParams{superresDenom: 12}},
		{name: "10-bit-superres", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: q, superresDenom: 14, cdef: true, header: headers(cdefHeader(3, 11), fuzzLoopHeader(0x5c))}},
		// Loop restoration of each FrameRestorationType, at each
		// LoopRestorationSize, with chroma units of half the size of luma
		// ones, after the loop filter and CDEF, with superres, whose units
		// read_lr() counts in the upscaled frame, with tiles, with 128 ×
		// 128 superblocks, in a frame coded lossless that superres keeps
		// from being all lossless, and at 10 bits; and in a frame that
		// allows intra block copy, where neither lr_params() nor read_lr()
		// codes anything.
		{name: "restoration-wiener", w: 100, h: 60, params: encodeParams{baseQIdx: q, header: restorationHeader([3]RestorationType{RestoreWiener, RestoreWiener, RestoreWiener}, 0, 0), restoration: randomUnits(1)}},
		{name: "restoration-sgrproj", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: restorationHeader([3]RestorationType{RestoreSgrproj, RestoreSgrproj, RestoreSgrproj}, 1, 1), restoration: randomUnits(2)}},
		{name: "restoration-switchable", w: 256, h: 192, params: encodeParams{baseQIdx: q, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreWiener, RestoreSgrproj}, 2, 1), restoration: randomUnits(3)}},
		{name: "restoration-chroma", w: 100, h: 60, params: encodeParams{baseQIdx: q, header: restorationHeader([3]RestorationType{RestoreNone, RestoreSwitchable, RestoreNone}, 0, 1), restoration: randomUnits(4)}},
		{name: "restoration-filters", w: 256, h: 192, params: encodeParams{baseQIdx: q, cdef: true, header: headers(cdefHeader(3, 12), fuzzLoopHeader(0x93), restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 0, 1)), restoration: randomUnits(5)}},
		{name: "restoration-superres", w: 256, h: 192, params: encodeParams{baseQIdx: q, superresDenom: 13, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 0, 1), restoration: randomUnits(6)}},
		{name: "restoration-tiles", w: 640, h: 330, params: encodeParams{baseQIdx: q, tileColsLog2: 1, tileRowsLog2: 1, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 0, 0), restoration: randomUnits(7)}},
		{name: "restoration-sb128", w: 640, h: 330, params: encodeParams{baseQIdx: q, sb128: true, tileColsLog2: 1, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 1, 1), restoration: randomUnits(8)}},
		{name: "restoration-superres-sb128", w: 640, h: 330, params: encodeParams{baseQIdx: q, sb128: true, superresDenom: 16, tileColsLog2: 1, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 1, 1), restoration: randomUnits(9)}},
		{name: "restoration-lossless-superres", w: 100, h: 60, params: encodeParams{superresDenom: 12, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 0, 1), restoration: randomUnits(10)}},
		{name: "restoration-intrabc", w: 320, h: 320, params: encodeParams{baseQIdx: q, intrabc: true, header: restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 0, 0), restoration: randomUnits(11)}},
		{name: "10-bit-restoration", w: 256, h: 192, params: encodeParams{bitDepth: 10, baseQIdx: q, superresDenom: 10, cdef: true, header: headers(cdefHeader(3, 13), fuzzLoopHeader(0x5c), restorationHeader([3]RestorationType{RestoreSwitchable, RestoreSwitchable, RestoreSwitchable}, 1, 1)), restoration: randomUnits(12)}},
	} {
		for _, mono := range []bool{false, true} {
			name := tc.name + "/420"
			img := image.Image(toYCbCr420(sub(tc.w, tc.h)))
			if mono {
				name, img = tc.name+"/400", toGray(sub(tc.w, tc.h))
			}
			t.Run(name, func(t *testing.T) {
				for seed := range uint64(8) {
					p := tc.params
					if mono && p.header != nil {
						p.header = headers(p.header, monochromeHeader)
					}
					p.choose = func(*source) blockChooser { return &randomChooser{r: rand.New(rand.NewPCG(seed, 1))} }
					checkRoundTrip(t, img, p)
				}
			})
		}
	}
}

// TestEncodeTiles checks a frame wider than MAX_TILE_WIDTH, which needs
// two tile columns.
func TestEncodeTiles(t *testing.T) {
	img := image.NewYCbCr(image.Rect(0, 0, 4160, 24), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = uint8(i * 7)
	}
	e := checkRoundTrip(t, img, encodeParams{baseQIdx: testBaseQIdx})
	tu, err := ParseTemporalUnit(e.Data, nil)
	if err != nil {
		t.Fatal(err)
	}
	ti := tu.Frames[0].Header.TileInfo
	if ti.TileCols != 2 || ti.TileRows != 1 {
		t.Errorf("%d × %d tiles, want 2 × 1", ti.TileCols, ti.TileRows)
	}
}

// TestEncodeBounds checks that an image whose bounds do not start at the
// origin is encoded as the image at the origin with the same pixels.
func TestEncodeBounds(t *testing.T) {
	base := toYCbCr420(imagetest.Corpus()[1].Image)
	for _, min := range []image.Point{{0, 0}, {6, 4}, {5, 3}} {
		t.Run(fmt.Sprint(min), func(t *testing.T) {
			r := image.Rect(min.X, min.Y, min.X+41, min.Y+27)
			sub := base.SubImage(r).(*image.YCbCr)
			want := image.NewYCbCr(image.Rect(0, 0, 41, 27), image.YCbCrSubsampleRatio420)
			for y := range 27 {
				copy(want.Y[y*want.YStride:], sub.Y[sub.YOffset(min.X, min.Y+y):][:41])
			}
			for y := range 14 {
				// The chroma sample at the luma sample of even offset.
				copy(want.Cb[y*want.CStride:], sub.Cb[sub.COffset(min.X, min.Y+2*y):][:21])
				copy(want.Cr[y*want.CStride:], sub.Cr[sub.COffset(min.X, min.Y+2*y):][:21])
			}
			e1, err := Encode(sub, nil)
			if err != nil {
				t.Fatal(err)
			}
			e2, err := Encode(want, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(e1.Data, e2.Data) {
				t.Error("encoding differs from that of the same pixels at the origin")
			}
		})
	}
}

func TestEncodeErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		img  image.Image
	}{
		{"nil", nil},
		{"rgba", image.NewRGBA(image.Rect(0, 0, 8, 8))},
		{"444", image.NewYCbCr(image.Rect(0, 0, 8, 8), image.YCbCrSubsampleRatio444)},
		{"empty", image.NewGray(image.Rect(0, 0, 0, 8))},
		{"too wide", &image.Gray{Rect: image.Rect(0, 0, maxEncodeSize+1, 1)}},
		{"too high", &image.Gray{Rect: image.Rect(0, 0, 1, maxEncodeSize+1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Encode(tc.img, nil)
			var ue UnsupportedError
			if !errors.As(err, &ue) {
				t.Errorf("error %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestEncodePlanesErrors checks the errors of EncodePlanes for planes
// it does not encode.
func TestEncodePlanesErrors(t *testing.T) {
	img := corpusImages(t, "odd-17x13")[0].Image
	valid := func() *ycbcr.Planes { return toPlanes10(img, false) }
	for _, tc := range []struct {
		name        string
		change      func(p *ycbcr.Planes)
		unsupported bool
	}{
		{"12 bits", func(p *ycbcr.Planes) { p.BitDepth = 12 }, true},
		{"9 bits", func(p *ycbcr.Planes) { p.BitDepth = 9 }, false},
		{"444", func(p *ycbcr.Planes) { p.SubsamplingX, p.SubsamplingY = false, false }, true},
		{"422", func(p *ycbcr.Planes) { p.SubsamplingY = false }, true},
		{"monochrome without subsampling", func(p *ycbcr.Planes) { p.Monochrome, p.SubsamplingX = true, false }, false},
		{"empty", func(p *ycbcr.Planes) { p.Width = 0 }, true},
		{"too wide", func(p *ycbcr.Planes) { p.Width = maxEncodeSize + 1 }, true},
		{"luma sample of 1024", func(p *ycbcr.Planes) { p.Y[len(p.Y)-1] = 1024 }, false},
		{"chroma sample of 1024", func(p *ycbcr.Planes) { p.Cr[0] = 1024 }, false},
		{"8-bit sample of 256", func(p *ycbcr.Planes) { p.BitDepth = 8 }, false},
		{"short luma plane", func(p *ycbcr.Planes) { p.Y = p.Y[:len(p.Y)-1] }, false},
		{"short chroma plane", func(p *ycbcr.Planes) { p.Cb = p.Cb[:len(p.Cb)-1] }, false},
		{"stride narrower than the plane", func(p *ycbcr.Planes) { p.YStride-- }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := valid()
			tc.change(p)
			_, err := EncodePlanes(p, nil)
			var ue UnsupportedError
			var fe FormatError
			if tc.unsupported && !errors.As(err, &ue) || !tc.unsupported && !errors.As(err, &fe) {
				t.Errorf("error %v, want unsupported %v", err, tc.unsupported)
			}
		})
	}
}

// TestCheckSize checks the sizes that CheckSize accepts: every one from
// 1 to 65536 where an int is 64 bits, and where it is 32 bits those whose
// frame of whole 128 × 128 superblocks has fewer than 2³⁰ samples.
func TestCheckSize(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		ok   bool
	}{
		{1, 1, true},
		{maxEncodeSize, 1, true},
		{1, maxEncodeSize, true},
		{maxEncodeSize, maxEncodeSize, math.MaxInt > math.MaxInt32},
		{32768, 32768, math.MaxInt > math.MaxInt32},
		{32768, 32640, true},
		{32768 - 127, 32768, math.MaxInt > math.MaxInt32},
		{0, 1, false},
		{1, 0, false},
		{-1, 5, false},
		{maxEncodeSize + 1, 1, false},
		{1, maxEncodeSize + 1, false},
	} {
		err := CheckSize(tc.w, tc.h)
		var ue UnsupportedError
		if tc.ok && err != nil || !tc.ok && !errors.As(err, &ue) {
			t.Errorf("CheckSize(%d, %d) = %v, want ok %v", tc.w, tc.h, err, tc.ok)
		}
	}
}

// TestEncodeHeaders checks the headers of the encoder's output against
// what Encode documents.
func TestEncodeHeaders(t *testing.T) {
	e, err := Encode(image.NewGray(image.Rect(0, 0, 300, 2)), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := e.Sequence
	if s.Profile != 0 || !s.StillPicture || !s.ReducedStillPictureHeader || s.OperatingPoints[0].SeqLevelIdx != 31 ||
		s.FrameWidthBits != 9 || s.FrameHeightBits != 1 || !s.ColorConfig.MonoChrome || s.ColorConfig.BitDepth != 8 ||
		s.EnableFilterIntra || s.EnableIntraEdgeFilter || s.EnableCDEF || s.EnableRestoration || s.EnableSuperres {
		t.Errorf("sequence header %+v", s)
	}
	tu, err := ParseTemporalUnit(e.Data, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := tu.Frames[0].Header
	if h.UpscaledWidth != 300 || h.FrameHeight != 2 || h.LoopFilter.Level != [4]uint8{} || h.TxMode != TxModeLargest ||
		h.AllowScreenContentTools || h.CodedLossless || h.TileInfo.NumTiles() != 1 {
		t.Errorf("frame header %+v", h)
	}
}

// TestEncodeImageSequence checks that Options.ImageSequence writes the
// full sequence header and frame header of a key frame of a sequence,
// which the decoder reads back, around the same coded frame as a still
// picture, at both bit depths.
func TestEncodeImageSequence(t *testing.T) {
	img := toYCbCr420(corpusImages(t, "odd-129x67")[0].Image)
	planes10 := samplesOf(img)
	planes10.BitDepth = 10
	for i, v := range planes10.Y {
		planes10.Y[i] = v << 2
	}
	encoders := map[string]func(o *Options) (*Encoded, error){
		"8-bit":  func(o *Options) (*Encoded, error) { return Encode(img, o) },
		"10-bit": func(o *Options) (*Encoded, error) { return EncodePlanes(planes10, o) },
	}
	for name, encode := range encoders {
		t.Run(name, func(t *testing.T) {
			still, err := encode(&Options{Quality: 60})
			if err != nil {
				t.Fatal(err)
			}
			seq, err := encode(&Options{Quality: 60, ImageSequence: true})
			if err != nil {
				t.Fatal(err)
			}
			s := seq.Sequence
			if s.StillPicture || s.ReducedStillPictureHeader {
				t.Errorf("still_picture %v, reduced_still_picture_header %v, want both false", s.StillPicture, s.ReducedStillPictureHeader)
			}
			want := *still.Sequence
			want.StillPicture, want.ReducedStillPictureHeader = false, false
			if !reflect.DeepEqual(s, &want) {
				t.Errorf("sequence header %+v, want %+v", s, &want)
			}
			if !reflect.DeepEqual(seq.Reconstruction, still.Reconstruction) || !reflect.DeepEqual(seq.Samples, still.Samples) {
				t.Error("the frame differs from the still picture")
			}
			decodeEncoded(t, seq, nil)
		})
	}
}

// TestEncodeColor checks that Options.Color reaches the sequence header
// as it is read back from the output, and that a description the header
// cannot carry is rejected.
func TestEncodeColor(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 9, 7), image.YCbCrSubsampleRatio420)
	gray := image.NewGray(image.Rect(0, 0, 9, 7))
	for _, tc := range []struct {
		name        string
		img         image.Image
		color       *Color
		want        ColorConfig
		wantPresent bool
	}{
		{"nil", ycc, nil, ColorConfig{ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, ColorRange: true}, false},
		{"unspecified limited", ycc, &Color{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2}, ColorConfig{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2}, false},
		{"sRGB BT.601 full", ycc, &Color{1, 13, 6, true}, ColorConfig{ColorPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, ColorRange: true}, true},
		{"BT.709 limited", ycc, &Color{1, 1, 1, false}, ColorConfig{ColorPrimaries: 1, TransferCharacteristics: 1, MatrixCoefficients: 1}, true},
		{"monochrome BT.2020 limited", gray, &Color{9, 14, 9, false}, ColorConfig{ColorPrimaries: 9, TransferCharacteristics: 14, MatrixCoefficients: 9}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := Encode(tc.img, &Options{Quality: 50, Color: tc.color})
			if err != nil {
				t.Fatal(err)
			}
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []ColorConfig{e.Sequence.ColorConfig, tu.Sequence.ColorConfig} {
				got := [5]any{c.ColorPrimaries, c.TransferCharacteristics, c.MatrixCoefficients, c.ColorRange, c.ColorDescriptionPresent}
				want := [5]any{tc.want.ColorPrimaries, tc.want.TransferCharacteristics, tc.want.MatrixCoefficients, tc.want.ColorRange, tc.wantPresent}
				if got != want {
					t.Errorf("colour description %v, want %v", got, want)
				}
			}
		})
	}
	for _, img := range []image.Image{ycc, gray} {
		_, err := Encode(img, &Options{Color: &Color{1, 13, 0, true}})
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Errorf("MC_IDENTITY for %T: error %v, want a FormatError", img, err)
		}
	}
}

// forcedModes codes every block with the given modes, over the partition
// of predChooser.
type forcedModes struct {
	predChooser
	yMode, uvMode             predMode
	angleDeltaY, angleDeltaUV int
}

func (c *forcedModes) modes(t *tileCoder) {
	b := &t.b
	b.skip = true
	b.yMode, b.angleDeltaY, b.uvMode, b.angleDeltaUV = c.yMode, c.angleDeltaY, c.uvMode, c.angleDeltaUV
}

// predictionOnly makes the choices of predChooser but skips every
// block, so that the reconstruction is the prediction of its modes.
type predictionOnly struct{ predChooser }

func (c *predictionOnly) modes(t *tileCoder) {
	c.predChooser.modes(t)
	t.b.skip = true
}

// planeSSE returns the squared error of plane p of got against want,
// both *image.YCbCr with 4:2:0 subsampling.
func planeSSE(want, got *image.YCbCr, p int) int {
	pix := func(m *image.YCbCr) ([]uint8, int) {
		switch p {
		case 0:
			return m.Y, m.YStride
		case 1:
			return m.Cb, m.CStride
		}
		return m.Cr, m.CStride
	}
	wp, ws := pix(want)
	gp, gs := pix(got)
	w, h := want.Rect.Dx(), want.Rect.Dy()
	if p > 0 {
		w, h = (w+1)/2, (h+1)/2
	}
	sse := 0
	for y := range h {
		for x := range w {
			d := int(wp[y*ws+x]) - int(gp[y*gs+x])
			sse += d * d
		}
	}
	return sse
}

// TestEncodeMaxGoroutines checks that Options.MaxGoroutines reaches the
// search capped at GOMAXPROCS, zero or a negative value leaving it at
// GOMAXPROCS, and that Encode writes the same bytes with 1 and 3 as
// without it. The image has three rows of four superblocks, which up to
// two goroutines search; TestEncodeWorkers checks the search in more
// goroutines than GOMAXPROCS allows here.
func TestEncodeMaxGoroutines(t *testing.T) {
	procs := runtime.GOMAXPROCS(0)
	for _, tc := range []struct{ max, workers int }{
		{0, 0},
		{-1, 0},
		{math.MinInt, 0},
		{1, 1},
		{3, min(3, procs)},
		{procs, procs},
		{procs + 1, procs},
		{math.MaxInt, procs},
	} {
		p, err := (&Options{MaxGoroutines: tc.max}).params()
		if err != nil {
			t.Fatal(err)
		}
		if p.workers != tc.workers {
			t.Errorf("MaxGoroutines %d with GOMAXPROCS %d searches in up to %d goroutines, want %d", tc.max, procs, p.workers, tc.workers)
		}
	}

	img := toYCbCr420(imagetest.Corpus()[1].Image)
	want, err := Encode(img, &Options{Quality: DefaultQuality})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 3} {
		got, err := Encode(img, &Options{Quality: DefaultQuality, MaxGoroutines: n})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Data, want.Data) {
			t.Errorf("MaxGoroutines %d writes %d bytes that differ from the %d without it", n, len(got.Data), len(want.Data))
		}
	}
}

// TestPredChooserBest checks that the encoder's modes for a frame of one
// 8 × 8 block are those whose prediction has the least squared error,
// among every mode and angle delta that the block can be coded with, so
// that the candidates are predicted as the block is coded.
func TestPredChooserBest(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 5))
	for range 20 {
		img := image.NewYCbCr(image.Rect(0, 0, 8, 8), image.YCbCrSubsampleRatio420)
		for _, s := range [][]uint8{img.Y, img.Cb, img.Cr} {
			for i := range s {
				// Near grey, where the predictions differ.
				s[i] = uint8(120 + r.IntN(17))
			}
		}
		e, err := encode(img, encodeParams{baseQIdx: testBaseQIdx, choose: func(src *source) blockChooser {
			return &predictionOnly{predChooser{src: src, target: block8x8}}
		}})
		if err != nil {
			t.Fatal(err)
		}
		got := e.Reconstruction.(*image.YCbCr)
		bestY, bestUV := -1, -1
		for m := dcPred; m <= paethPred; m++ {
			deltas := 0
			if isDirectional(m) {
				deltas = maxAngleDelta
			}
			for d := -deltas; d <= deltas; d++ {
				f, err := encode(img, encodeParams{baseQIdx: testBaseQIdx, choose: func(src *source) blockChooser {
					return &forcedModes{predChooser: predChooser{src: src, target: block8x8}, yMode: m, uvMode: m, angleDeltaY: d, angleDeltaUV: d}
				}})
				if err != nil {
					t.Fatal(err)
				}
				rec := f.Reconstruction.(*image.YCbCr)
				if sse := planeSSE(img, rec, 0); bestY < 0 || sse < bestY {
					bestY = sse
				}
				if sse := planeSSE(img, rec, 1) + planeSSE(img, rec, 2); bestUV < 0 || sse < bestUV {
					bestUV = sse
				}
			}
		}
		if y, uv := planeSSE(img, got, 0), planeSSE(img, got, 1)+planeSSE(img, got, 2); y != bestY || uv != bestUV {
			t.Errorf("squared error %d luma, %d chroma; the best modes give %d and %d", y, uv, bestY, bestUV)
		}
	}
}

// TestEncodeQuality checks that a lossless frame reproduces the image
// exactly, and that a finer quantizer gives a reconstruction closer to
// the image, over the corpus. The images with alpha are left out of the
// second check: the colour of some is uniform, which a coarse quantizer
// can happen to reproduce more closely than a finer one. The large
// photograph is left out of both, whose five encodings would take more
// time than the rest of the package's tests; TestEncodeCorpus checks its
// round trip, and internal/interop its lossless and lossy encodings
// against the reference decoder.
func TestEncodeQuality(t *testing.T) {
	skipUnderRace(t)
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() >= largeImage {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420"
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				name, img = c.Name+"/400", toGray(c.Image)
			}
			t.Run(name, func(t *testing.T) {
				e, err := encode(img, encodeParams{baseQIdx: 0})
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(e.Reconstruction, img) {
					t.Error("lossless reconstruction differs from the image")
				}
				prev := math.Inf(1)
				for _, q := range []uint8{20, 80, 160, 255} {
					e, err := encode(img, encodeParams{baseQIdx: q})
					if err != nil {
						t.Fatal(err)
					}
					psnr := planesPSNR(img, e.Reconstruction)
					t.Logf("base_q_idx %d: %d bytes, %.2f dB", q, len(e.Data), psnr)
					if psnr > prev && c.Kind != imagetest.Alpha {
						t.Errorf("base_q_idx %d gives %.2f dB, more than the finer quantizer before it", q, psnr)
					}
					prev = psnr
				}
			})
		}
	}
}

// planesPSNR returns the PSNR of got against want, both *image.YCbCr
// with 4:2:0 subsampling or both *image.Gray, over their samples.
func planesPSNR(want, got image.Image) float64 {
	var sse, n int
	switch w := want.(type) {
	case *image.Gray:
		g := got.(*image.Gray)
		for i := range w.Pix {
			d := int(w.Pix[i]) - int(g.Pix[i])
			sse += d * d
		}
		n = len(w.Pix)
	case *image.YCbCr:
		g := got.(*image.YCbCr)
		for p := range 3 {
			sse += planeSSE(w, g, p)
		}
		b := w.Rect
		n = b.Dx()*b.Dy() + 2*((b.Dx()+1)/2)*((b.Dy()+1)/2)
	}
	if sse == 0 {
		return math.Inf(1)
	}
	return 10 * math.Log10(255*255*float64(n)/float64(sse))
}

// BenchmarkDecodeTiles measures the tile decoding of the output of Encode
// at quality 75, for the images of the corpus of at least 128 × 96
// pixels, those of the benchmarks in internal/interop, converted to
// 4:2:0. It is the decoding that BenchmarkAVIFDecode measures through
// avif.Decode, without the container and the conversion to RGB.
func BenchmarkDecodeTiles(b *testing.B) {
	for _, c := range imagetest.Corpus() {
		if r := c.Image.Bounds(); r.Dx()*r.Dy() < 128*96 {
			continue
		}
		b.Run(c.Name, func(b *testing.B) {
			e, err := Encode(toYCbCr420(c.Image), &Options{Quality: 75})
			if err != nil {
				b.Fatal(err)
			}
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				b.Fatal(err)
			}
			fr := tu.Frames[0]
			b.ReportAllocs()
			for b.Loop() {
				if _, err := decodeTiles(tu.Sequence, fr.Header, fr.Tiles, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestBaseQIdxForQuality checks the quantizer index at the ends of the
// range of quality, out of it, and at every knot, and that it never
// grows with quality.
func TestBaseQIdxForQuality(t *testing.T) {
	for _, tc := range []struct {
		quality  int
		baseQIdx uint8
	}{{-5, 255}, {0, 255}, {1, 255}, {100, 0}, {101, 0}} {
		if got := baseQIdxForQuality(tc.quality); got != tc.baseQIdx {
			t.Errorf("quality %d: base_q_idx %d, want %d", tc.quality, got, tc.baseQIdx)
		}
	}
	for _, k := range qualityKnots {
		if got := baseQIdxForQuality(k.quality); int(got) != k.baseQIdx {
			t.Errorf("quality %d: base_q_idx %d, want the knot's %d", k.quality, got, k.baseQIdx)
		}
	}
	for q := MinQuality + 1; q <= MaxQuality; q++ {
		if a, b := baseQIdxForQuality(q-1), baseQIdxForQuality(q); b > a {
			t.Errorf("quality %d: base_q_idx %d, above %d at quality %d", q, b, a, q-1)
		}
	}
}

// TestEncodeQualitySetting checks that Encode at a higher quality gives
// a larger frame closer to the image, and at MaxQuality reproduces it.
func TestEncodeQualitySetting(t *testing.T) {
	skipUnderRace(t)
	var img *image.YCbCr
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			img = toYCbCr420(c.Image)
		}
	}
	prevSize, prevPSNR := 0, 0.0
	for _, q := range []int{1, 25, 50, DefaultQuality, 90} {
		e, err := Encode(img, &Options{Quality: q})
		if err != nil {
			t.Fatal(err)
		}
		psnr := planesPSNR(img, e.Reconstruction)
		t.Logf("quality %d: %d bytes, %.2f dB", q, len(e.Data), psnr)
		if len(e.Data) <= prevSize || psnr <= prevPSNR {
			t.Errorf("quality %d: %d bytes and %.2f dB, not above %d bytes and %.2f dB of the lower quality", q, len(e.Data), psnr, prevSize, prevPSNR)
		}
		prevSize, prevPSNR = len(e.Data), psnr
	}
	e, err := Encode(img, &Options{Quality: MaxQuality})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.Reconstruction, img) {
		t.Error("reconstruction at MaxQuality differs from the image")
	}
	def, err := Encode(img, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := Encode(img, &Options{Quality: DefaultQuality}); string(def.Data) != string(want.Data) {
		t.Error("nil Options do not encode at DefaultQuality")
	}
}
