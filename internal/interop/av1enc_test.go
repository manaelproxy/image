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
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// TestAV1EncodeAvifdec encodes the corpus with av1.Encode, as 4:2:0 and
// as monochrome, and a frame wide enough for two tile columns, at
// several base_q_idx, and decodes the output with the pinned avifdec,
// whose AV1 decoder is dav1d. The decoded planes must equal the
// encoder's reconstruction exactly, since the AV1 decoding process
// defines every sample: this checks the coefficients, the
// reconstruction, and the prediction from reconstructed samples. The
// lossless frames must reproduce the image, and the others must reach
// floors against it that catch gross errors.
func TestAV1EncodeAvifdec(t *testing.T) {
	type input struct {
		name string
		img  image.Image
	}
	var inputs []input
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		inputs = append(inputs, input{c.Name + "/420", toYCbCr420(c.Image)}, input{c.Name + "/400", toGrayImage(c.Image)})
	}
	wide := image.NewYCbCr(image.Rect(0, 0, 4160, 24), image.YCbCrSubsampleRatio420)
	for i := range wide.Y {
		wide.Y[i] = uint8(i * 7)
	}
	inputs = append(inputs, input{"two-tile-columns/420", wide})
	for _, in := range inputs {
		for _, q := range []uint8{0, 40, 128, 200} {
			t.Run(fmt.Sprintf("%s/q%d", in.name, q), func(t *testing.T) {
				e, err := av1.EncodeBaseQIdx(in.img, q)
				if err != nil {
					t.Fatalf("Encode: %v", err)
				}
				got := avifdecDecodeY4M(t, av1AVIF(t, e))
				if d := comparePlanes(got, e.Reconstruction); d != "" {
					t.Errorf("avifdec against the encoder's reconstruction: %s", d)
				}
				if q == 0 {
					if d := comparePlanes(got, in.img); d != "" {
						t.Errorf("lossless frame against the image: %s", d)
					}
					return
				}
				checkAV1Quality(t, in.img, got)
			})
		}
	}
}

// TestAV1EncodePlanesAvifdec is TestAV1EncodeAvifdec for 10-bit
// frames: it encodes the corpus as 10-bit planes with
// av1.EncodePlanesBaseQIdx, as 4:2:0 and as monochrome, and a frame wide
// enough for two tile columns, and decodes the output with avifdec. The
// decoded planes must equal the encoder's reconstruction exactly, the
// lossless frames the planes, and the others must reach a floor against
// the planes that catches gross errors.
func TestAV1EncodePlanesAvifdec(t *testing.T) {
	type input struct {
		name   string
		planes *ycbcr.Planes
	}
	var inputs []input
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		inputs = append(inputs, input{c.Name + "/420p10", toPlanes10(c.Image, false)}, input{c.Name + "/400p10", toPlanes10(c.Image, true)})
	}
	wide := toPlanes10(image.NewGray(image.Rect(0, 0, 4160, 24)), false)
	for i := range wide.Y {
		wide.Y[i] = uint16(i*7) & 1023
	}
	inputs = append(inputs, input{"two-tile-columns/420p10", wide})
	for _, in := range inputs {
		for _, q := range []uint8{0, 40, 128, 200} {
			t.Run(fmt.Sprintf("%s/q%d", in.name, q), func(t *testing.T) {
				e, err := av1.EncodePlanesBaseQIdx(in.planes, q)
				if err != nil {
					t.Fatalf("EncodePlanes: %v", err)
				}
				got := avifdecPlanes(t, av1AVIF(t, e))
				if d := compareSamples(got, e.Samples); d != "" {
					t.Errorf("avifdec against the encoder's reconstruction: %s", d)
				}
				if q == 0 {
					if d := compareSamples(got, in.planes); d != "" {
						t.Errorf("lossless frame against the planes: %s", d)
					}
					return
				}
				if p := in.planes; p.Width >= 8 && p.Height >= 8 {
					if psnr := samplesPSNR(in.planes, got); psnr < minAV1PSNR {
						t.Errorf("PSNR %.2f dB against the planes, want at least %d dB", psnr, minAV1PSNR)
					}
				}
			})
		}
	}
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

// TestAV1EncodeVariedAvifdec encodes corpus images with
// av1.EncodeVaried, whose partitions, modes, skip flags and transform
// types are random, at several base_q_idx, and decodes the output with
// avifdec. The decoded planes must equal the encoder's reconstruction
// exactly. Encode splits every block to 8 × 8, so this is what checks
// the larger and rectangular blocks and transforms, their scans and
// contexts, and the prediction of every mode at every size.
func TestAV1EncodeVariedAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420"
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				name, img = c.Name+"/400", toGrayImage(c.Image)
			}
			for _, q := range []uint8{0, 1, 60, 150, 255} {
				for seed := range uint64(2) {
					t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
						e, err := av1.EncodeVaried(img, q, seed)
						if err != nil {
							t.Fatalf("EncodeVaried: %v", err)
						}
						got := avifdecDecodeY4M(t, av1AVIF(t, e))
						if d := comparePlanes(got, e.Reconstruction); d != "" {
							t.Errorf("avifdec against the encoder's reconstruction: %s", d)
						}
					})
				}
			}
		}
	}
}

// The lowest quality accepted from av1.Encode at base_q_idx 200, the
// coarsest the test encodes at, over images of at least 8 × 8 pixels;
// a smaller one is a few samples, whose score one coefficient decides.
// The floors catch gross errors, not weak compression, which is the
// benchmarks' job: the encoder's lowest at base_q_idx 200 is about 26
// dB, on the photo of Nagoya Castle, and an SSIM of about 0.85, on
// odd-offset-bounds, while levels of the wrong sign or a swapped chroma
// plane fall far below.
const (
	minAV1PSNR = 24
	minAV1SSIM = 0.80
)

// checkAV1Quality checks decoded, a lossy encoding of src, against the
// floors above.
func checkAV1Quality(t *testing.T, src, decoded image.Image) {
	t.Helper()
	if b := src.Bounds(); b.Dx() < 8 || b.Dy() < 8 {
		return
	}
	psnr, err := imagetest.PSNR(src, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if psnr < minAV1PSNR {
		t.Errorf("PSNR %.2f dB, want at least %d dB", psnr, minAV1PSNR)
	}
	ssim, err := imagetest.SSIM(src, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if ssim < minAV1SSIM {
		t.Errorf("SSIM %.4f, want at least %.2f", ssim, minAV1SSIM)
	}
}

// av1AVIF wraps the output of av1.Encode in an AVIF file with
// heif.Write.
func av1AVIF(tb testing.TB, e *av1.Encoded) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := heif.Write(&buf, &heif.File{Primary: av1Item(tb, e)}); err != nil {
		tb.Fatalf("heif.Write: %v", err)
	}
	return buf.Bytes()
}

// av1Item returns the AV1 image item of the output of av1.Encode.
func av1Item(tb testing.TB, e *av1.Encoded) heif.Image {
	tb.Helper()
	seqOBU, n, err := av1.ReadOBU(e.Data)
	if err != nil || seqOBU.Header.Type != av1.OBUSequenceHeader {
		tb.Fatalf("first OBU: type %d, %v; want a sequence header", seqOBU.Header.Type, err)
	}
	s, cc := e.Sequence, &e.Sequence.ColorConfig
	return heif.Image{
		Width: uint32(s.MaxFrameWidth), Height: uint32(s.MaxFrameHeight),
		Config: heif.AV1Config{
			SeqProfile: s.Profile, SeqLevelIdx0: s.OperatingPoints[0].SeqLevelIdx, SeqTier0: s.OperatingPoints[0].SeqTier == 1,
			HighBitdepth: cc.BitDepth > 8, TwelveBit: cc.BitDepth == 12, Monochrome: cc.MonoChrome,
			ChromaSubsamplingX: cc.SubsamplingX, ChromaSubsamplingY: cc.SubsamplingY, ChromaSamplePosition: cc.ChromaSamplePosition,
			ConfigOBUs: e.Data[:n],
		},
		Data: e.Data,
	}
}

// avifdecDecodeY4M decodes data with avifdec to its decoded planes, as a
// Y4M file holds them: an *image.YCbCr for 4:2:0, or an *image.Gray for
// monochrome.
func avifdecDecodeY4M(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	avifdec.run(tb, dir, "in.avif", "out.y4m")
	raw := readFile(tb, filepath.Join(dir, "out.y4m"))
	header, rest, ok := bytes.Cut(raw, []byte("\n"))
	frame, pix, ok2 := bytes.Cut(rest, []byte("\n"))
	if !ok || !ok2 || !bytes.HasPrefix(header, []byte("YUV4MPEG2 ")) || !bytes.HasPrefix(frame, []byte("FRAME")) {
		tb.Fatalf("avifdec wrote no Y4M frame: %q", raw[:min(len(raw), 80)])
	}
	var w, h int
	mono := false
	for _, f := range strings.Fields(string(header))[1:] {
		var err error
		switch {
		case f[0] == 'W':
			w, err = strconv.Atoi(f[1:])
		case f[0] == 'H':
			h, err = strconv.Atoi(f[1:])
		case f == "Cmono":
			mono = true
		case f[0] == 'C' && !strings.HasPrefix(f, "C420"):
			tb.Fatalf("Y4M colour space %s, want 4:2:0 or monochrome", f)
		}
		if err != nil {
			tb.Fatalf("Y4M header %q: %v", header, err)
		}
	}
	if mono {
		m := image.NewGray(image.Rect(0, 0, w, h))
		if len(pix) != w*h {
			tb.Fatalf("Y4M frame of %d bytes, want %d", len(pix), w*h)
		}
		copy(m.Pix, pix)
		return m
	}
	m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	cw, ch := (w+1)/2, (h+1)/2
	if len(pix) != w*h+2*cw*ch {
		tb.Fatalf("Y4M frame of %d bytes, want %d", len(pix), w*h+2*cw*ch)
	}
	copy(m.Y, pix[:w*h])
	copy(m.Cb, pix[w*h:w*h+cw*ch])
	copy(m.Cr, pix[w*h+cw*ch:])
	return m
}

// comparePlanes compares two images of the same type, *image.YCbCr with
// 4:2:0 subsampling or *image.Gray, plane by plane, and describes the
// first difference, or returns "".
func comparePlanes(got, want image.Image) string {
	if got.Bounds() != want.Bounds() {
		return fmt.Sprintf("bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	type pl struct {
		name          string
		pix, wpix     []uint8
		stride        int
		wstride, w, h int
	}
	b := got.Bounds()
	var planes []pl
	switch g := got.(type) {
	case *image.Gray:
		w, ok := want.(*image.Gray)
		if !ok {
			return fmt.Sprintf("%T, want %T", got, want)
		}
		planes = []pl{{name: "Y", pix: g.Pix, stride: g.Stride, w: b.Dx(), h: b.Dy(), wpix: w.Pix, wstride: w.Stride}}
	case *image.YCbCr:
		w, ok := want.(*image.YCbCr)
		if !ok {
			return fmt.Sprintf("%T, want %T", got, want)
		}
		cw, ch := (b.Dx()+1)/2, (b.Dy()+1)/2
		planes = []pl{
			{name: "Y", pix: g.Y, stride: g.YStride, w: b.Dx(), h: b.Dy(), wpix: w.Y, wstride: w.YStride},
			{name: "Cb", pix: g.Cb, stride: g.CStride, w: cw, h: ch, wpix: w.Cb, wstride: w.CStride},
			{name: "Cr", pix: g.Cr, stride: g.CStride, w: cw, h: ch, wpix: w.Cr, wstride: w.CStride},
		}
	default:
		return fmt.Sprintf("unexpected %T", got)
	}
	for _, p := range planes {
		for y := range p.h {
			for x := range p.w {
				if g, w := p.pix[y*p.stride+x], p.wpix[y*p.wstride+x]; g != w {
					return fmt.Sprintf("%s sample (%d, %d) is %d, want %d", p.name, x, y, g, w)
				}
			}
		}
	}
	return ""
}

// toYCbCr420 converts m to 4:2:0 with the JFIF matrix of image/color,
// each chroma sample the mean of the two by two pixels it covers.
func toYCbCr420(m image.Image) *image.YCbCr {
	if y, ok := m.(*image.YCbCr); ok && y.SubsampleRatio == image.YCbCrSubsampleRatio420 {
		return y
	}
	b := m.Bounds()
	out := image.NewYCbCr(image.Rect(0, 0, b.Dx(), b.Dy()), image.YCbCrSubsampleRatio420)
	sum := make([][3]int, len(out.Cb))
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := color.YCbCrModel.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.YCbCr)
			out.Y[out.YOffset(x, y)] = c.Y
			s := &sum[out.COffset(x, y)]
			s[0] += int(c.Cb)
			s[1] += int(c.Cr)
			s[2]++
		}
	}
	for i, s := range sum {
		if s[2] > 0 {
			out.Cb[i] = uint8((s[0] + s[2]/2) / s[2])
			out.Cr[i] = uint8((s[1] + s[2]/2) / s[2])
		}
	}
	return out
}

func toGrayImage(m image.Image) *image.Gray {
	if g, ok := m.(*image.Gray); ok {
		return g
	}
	b := m.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			out.Set(x, y, m.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}
