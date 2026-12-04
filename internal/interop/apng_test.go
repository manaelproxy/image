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
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	stdpng "image/png"
	"io"
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/pngtest"
	"manael.org/x/image/png"
)

// FFmpeg is the reference for APNG: its apng demuxer and decoder read
// every chunk of PNG Third Edition, Section 4.9, and composite each frame
// onto the output buffer with its blending and disposal methods, Section
// 11.3.6.2, and its apng encoder writes partial frames, choosing their
// regions, blending and disposal itself, for every colour type at 8 and
// 16 bits. It departs from the specification in these cases, which the
// tests below work around and which come from its source, libavcodec's
// pngdec.c and libavformat's apngdec.c:
//
//   - It does not decode greyscale of 1 bit per sample, for which its
//     APNG decoder has no pixel format.
//   - It rejects a frame drawn with APNG_BLEND_OP_OVER onto an output
//     buffer of 16-bit samples with alpha, including greyscale and
//     truecolour with tRNS, although its encoder writes such frames.
//   - It treats a frame that covers the output buffer and is drawn with
//     APNG_BLEND_OP_OVER as drawn with APNG_BLEND_OP_SOURCE when the
//     frame's own disposal is APNG_DISPOSE_OP_BACKGROUND, because its
//     demuxer marks such a frame as a key frame, which the decoder draws
//     without the output buffer before it.
//   - It decodes an interlaced frame of fewer than 8 bits per pixel
//     wrongly when the frame's x_offset is not 0: it stores the packed
//     samples of each row at that offset, as if they were pixels of 8
//     bits, and then unpacks them from the start of the row.
//   - Its demuxer requires the first frame to cover the output buffer
//     even when the default image is not part of the animation, which
//     Section 11.3.6.2 asks only of a default image that is the first
//     frame.
//   - It keeps the output buffer of greyscale or truecolour without tRNS
//     in that colour type, without alpha, so that disposal to
//     APNG_DISPOSE_OP_BACKGROUND clears it to opaque black rather than to
//     transparent black.
//   - It computes OVER, Section 13.16, onto a translucent pixel by
//     dividing by the output alpha after rounding it to an integer, and
//     truncates the result, so its colour departs from the formula there,
//     by more where the output alpha is small; see apngBlendTolerance.
//     Where the output alpha is 0, and where the frame's alpha is 0, it
//     keeps the colour under the pixel, which is not seen.

// apngBlendTolerance is the largest difference in colour premultiplied by
// alpha, at 8 bits, between FFmpeg's OVER and the formula of Section
// 13.16 rounded to nearest, as Canvases computes it. Both compute the
// output alpha α as D / 255 rounded, with D = 255·αf + (255 − αf)·αb. The
// formula's colour is N / D, with N = 255·αf·cf + (255 − αf)·αb·cb, and
// FFmpeg's is ⌊N / (255·α)⌋. Premultiplied by α / 255, they differ by
// less than 1 for FFmpeg's truncation, by at most 0.5 for the rounding of
// N / D, and by N / 255² × |255·α − D| / D ≤ 0.5 for the rounding of α,
// since N ≤ 255·D and |255·α − D| ≤ 127.5: by less than 2 in all. A later
// blend onto the same pixel carries that difference on, weighted by
// 1 − αf, and adds its own, which the animations of the tests stay
// within. The tolerance applies from the first frame that blends a
// translucent pixel onto a translucent one; before it FFmpeg's OVER is
// exact.
const apngBlendTolerance = 2

// apngPixFmts are the colour types and bit depths that FFmpeg's APNG
// encoder writes, Section 11.2.1, Table 12, with the name of the pixel
// format in which it reads and writes each.
var apngPixFmts = []struct {
	name string
	f    pngtest.Format
}{
	{"gray", pngtest.Format{ColorType: 0, Depth: 8}},
	{"gray16be", pngtest.Format{ColorType: 0, Depth: 16}},
	{"rgb24", pngtest.Format{ColorType: 2, Depth: 8}},
	{"rgb48be", pngtest.Format{ColorType: 2, Depth: 16}},
	{"pal8", pngtest.Format{ColorType: 3, Depth: 8}},
	{"ya8", pngtest.Format{ColorType: 4, Depth: 8}},
	{"ya16be", pngtest.Format{ColorType: 4, Depth: 16}},
	{"rgba", pngtest.Format{ColorType: 6, Depth: 8}},
	{"rgba64be", pngtest.Format{ColorType: 6, Depth: 16}},
}

// ffmpegDecodeAPNG decodes data with FFmpeg's apng demuxer and decoder and
// returns the output buffer after each frame, as ffmpeg writes it to a PNG
// file in the decoder's pixel format, together with the error with which
// ffmpeg stopped, if it did. Frames are decoded on one thread and passed
// through with the timestamps of the demuxer, so that none is dropped or
// repeated, and ffmpeg stops at the first frame it fails to decode.
func ffmpegDecodeAPNG(tb testing.TB, data []byte) ([]image.Image, error) {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.png", data)
	_, err := ffmpeg.tryRun(tb, dir, "-nostdin", "-hide_banner", "-loglevel", "error", "-xerror",
		"-threads", "1", "-f", "apng", "-i", "in.png",
		"-fps_mode", "passthrough", "-enc_time_base", "demux", "-c:v", "png", "-f", "image2", "out%05d.png")
	files, gerr := filepath.Glob(filepath.Join(dir, "out*.png"))
	if gerr != nil {
		tb.Fatal(gerr)
	}
	// The names are numbered with leading zeros, so Glob's order is the
	// frame order.
	ms := make([]image.Image, len(files))
	for i, p := range files {
		ms[i] = readPNG(tb, p)
	}
	return ms, err
}

// ffmpegEncodeAPNG encodes the canvases with FFmpeg's apng encoder in the
// colour type and bit depth of f, as an animation played without end.
// Each canvas is given as a PNG file of that format, written by
// pngtest.Still with the PLTE and tRNS chunks of before, which ffmpeg
// reads in the pixel format it encodes, so that nothing is converted.
func ffmpegEncodeAPNG(tb testing.TB, canvases []image.Image, pixFmt string, f pngtest.Format, before []pngtest.Chunk) []byte {
	tb.Helper()
	dir := tb.TempDir()
	for i, c := range canvases {
		writeFile(tb, dir, fmt.Sprintf("in%03d.png", i), pngtest.Still(c, f, before))
	}
	ffmpeg.run(tb, dir, "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "image2", "-framerate", "25", "-i", "in%03d.png",
		"-c:v", "apng", "-pix_fmt", pixFmt, "-plays", "0", "-f", "apng", "out.png")
	return readFile(tb, filepath.Join(dir, "out.png"))
}

// apngPalette is the palette in which the canvases are encoded as indexed
// colour: transparent black, a 3 × 3 × 3 cube of alpha 0x80 and a
// 6 × 6 × 6 cube of opaque colours, 244 entries in all.
var apngPalette = func() color.Palette {
	p := color.Palette{color.NRGBA{}}
	for _, l := range []struct {
		levels int
		a      uint8
	}{{3, 0x80}, {6, 0xff}} {
		for r := range l.levels {
			for g := range l.levels {
				for b := range l.levels {
					v := func(i int) uint8 { return uint8(i * 255 / (l.levels - 1)) }
					p = append(p, color.NRGBA{v(r), v(g), v(b), l.a})
				}
			}
		}
	}
	return p
}()

// apngPaletteChunks returns the PLTE and tRNS chunks of p, Sections
// 11.2.3 and 11.3.1.1.
func apngPaletteChunks(p color.Palette) []pngtest.Chunk {
	var plte, trns []byte
	for _, c := range p {
		n := c.(color.NRGBA)
		plte = append(plte, n.R, n.G, n.B)
		trns = append(trns, n.A)
	}
	return []pngtest.Chunk{{Type: "PLTE", Data: plte}, {Type: "tRNS", Data: trns}}
}

// inFormat returns m with the samples that the colour type and bit depth
// of f can hold: an *image.Paletted of apngPalette for indexed colour,
// with the nearest entry once alpha is taken to 0, 0x80 or 0xff, and
// otherwise an *image.NRGBA64. Without alpha
// m is composited onto black, and greyscale takes the luma of
// color.GrayModel. At 16 bits each 8-bit sample v becomes v·256 plus a
// low byte that varies with the position and the channel, so that the
// low bits are coded, except that an alpha of 0 or 255 stays transparent
// or opaque.
func inFormat(m *image.NRGBA, f pngtest.Format) image.Image {
	b := m.Bounds()
	if f.ColorType == 3 {
		out := image.NewPaletted(b, apngPalette)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := m.NRGBAAt(x, y)
				switch {
				case c.A < 0x40:
					c = color.NRGBA{}
				case c.A < 0xc0:
					c.A = 0x80
				default:
					c.A = 0xff
				}
				out.SetColorIndex(x, y, uint8(apngPalette.Index(c)))
			}
		}
		return out
	}
	alpha := f.ColorType == 4 || f.ColorType == 6
	out := image.NewNRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.NRGBAAt(x, y)
			s := [4]uint32{uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)}
			if !alpha {
				for i := range 3 {
					s[i] = (s[i]*s[3] + 127) / 255
				}
				s[3] = 255
			}
			if f.ColorType == 0 || f.ColorType == 4 {
				// color.GrayModel's weights, which sum to 1<<16.
				l := (19595*s[0] + 38470*s[1] + 7471*s[2] + 1<<15) >> 16
				s[0], s[1], s[2] = l, l, l
			}
			var v [4]uint16
			for i, si := range s {
				v[i] = uint16(si * 0x101)
				// Greyscale keeps R, G and B equal.
				ch := i
				if ch < 3 && (f.ColorType == 0 || f.ColorType == 4) {
					ch = 0
				}
				if f.Depth == 16 && (i < 3 || si != 0 && si != 255) {
					v[i] = uint16(si<<8 | uint32(x*29+y*71+ch*113)&0xff)
				}
			}
			out.SetNRGBA64(x, y, color.NRGBA64{v[0], v[1], v[2], v[3]})
		}
	}
	return out
}

// canvasImages collects copies of the canvases of a.
func canvasImages(a *png.Animation) []image.Image {
	var out []image.Image
	for _, c := range a.Canvases() {
		switch c := c.(type) {
		case *image.NRGBA:
			out = append(out, &image.NRGBA{Pix: bytes.Clone(c.Pix), Stride: c.Stride, Rect: c.Rect})
		case *image.NRGBA64:
			out = append(out, &image.NRGBA64{Pix: bytes.Clone(c.Pix), Stride: c.Stride, Rect: c.Rect})
		}
	}
	return out
}

// apngDiff is the difference between two canvases.
type apngDiff struct {
	mismatched int
	first      image.Point
	alpha      int     // the largest difference in alpha
	premul     float64 // the largest difference in colour premultiplied by alpha
}

func (d apngDiff) String() string {
	if d.mismatched == 0 {
		return "identical"
	}
	return fmt.Sprintf("%d pixels differ, first at %v, max delta alpha %d, premultiplied colour %.2f",
		d.mismatched, d.first, d.alpha, d.premul)
}

// is16 reports whether m, as image/png or Canvases returns it, has 16-bit
// samples.
func is16(m image.Image) bool {
	switch m.(type) {
	case *image.Gray16, *image.RGBA64, *image.NRGBA64:
		return true
	}
	return false
}

// noAlpha reports whether m, decoded by image/png from a file that ffmpeg
// wrote, is of a colour type without alpha.
func noAlpha(m image.Image) bool {
	switch m.(type) {
	case *image.Gray, *image.Gray16, *image.RGBA, *image.RGBA64:
		return true
	}
	return false
}

// compareAPNG compares got, a canvas, with ref, an output buffer that
// ffmpeg wrote: at 16 bits per sample when both have them, and otherwise
// at 8, both converted with color.NRGBAModel as imagetest converts the
// frames that it assembles. When ref has no alpha, got is composited onto
// opaque black first, since FFmpeg keeps such an output buffer without
// alpha. Colour is compared premultiplied by alpha, so that colour under
// alpha 0 is not compared.
func compareAPNG(got, ref image.Image) (apngDiff, error) {
	gb, rb := got.Bounds(), ref.Bounds()
	if gb.Size() != rb.Size() {
		return apngDiff{}, fmt.Errorf("size %v, ffmpeg %v", gb.Size(), rb.Size())
	}
	wide := is16(got) && is16(ref)
	maxV := 255.0
	if wide {
		maxV = 0xffff
	}
	samples := func(m image.Image, x, y int) [4]float64 {
		if wide {
			c := pngtest.NRGBA64At(m, x, y)
			return [4]float64{float64(c.R), float64(c.G), float64(c.B), float64(c.A)}
		}
		c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
		return [4]float64{float64(c.R), float64(c.G), float64(c.B), float64(c.A)}
	}
	var d apngDiff
	for y := range gb.Dy() {
		for x := range gb.Dx() {
			g := samples(got, gb.Min.X+x, gb.Min.Y+y)
			r := samples(ref, rb.Min.X+x, rb.Min.Y+y)
			if noAlpha(ref) {
				for i := range 3 {
					g[i] = math.Round(g[i] * g[3] / maxV)
				}
				g[3] = maxV
			}
			alpha := int(math.Abs(g[3] - r[3]))
			var premul float64
			for i := range 3 {
				premul = max(premul, math.Abs(g[i]*g[3]-r[i]*r[3])/maxV)
			}
			if alpha == 0 && premul == 0 {
				continue
			}
			if d.mismatched == 0 {
				d.first = image.Pt(x, y)
			}
			d.mismatched++
			d.alpha = max(d.alpha, alpha)
			d.premul = max(d.premul, premul)
		}
	}
	return d, nil
}

// checkAPNGCanvases checks want, the canvases of a or their source,
// against ref, FFmpeg's output buffers: exactly in alpha, and in colour
// premultiplied by alpha exactly until a translucent pixel has been
// blended onto a translucent one, which apngBlendTolerance allows for
// from that frame on.
func checkAPNGCanvases(t *testing.T, a *png.Animation, want, ref []image.Image) {
	t.Helper()
	blended := blendedOnto(a)
	for i, r := range ref {
		d, err := compareAPNG(want[i], r)
		if err != nil {
			t.Fatalf("canvas %d: %v", i, err)
		}
		tolerance := 0.0
		if i >= blended {
			tolerance = apngBlendTolerance
		}
		if d.alpha != 0 || d.premul > tolerance {
			t.Errorf("canvas %d against ffmpeg: %v", i, d)
		}
	}
}

// blendedOnto returns the first frame of a that blends a translucent pixel
// onto a translucent pixel of the output buffer, or len(a.Frames) if none
// does. Such a pixel comes out with an alpha between the frame's and
// opaque, which an output buffer that was transparent or opaque there
// does not give.
func blendedOnto(a *png.Animation) int {
	for i, c := range a.Canvases() {
		f := a.Frames[i]
		if f.Blend != png.BlendOver {
			continue
		}
		r := f.Image.Bounds()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				fa := pngtest.NRGBA64At(f.Image, x, y).A
				ca := pngtest.NRGBA64At(c, x, y).A
				if fa != 0 && fa != 0xffff && ca != fa && ca != 0xffff {
					return i
				}
			}
		}
	}
	return len(a.Frames)
}

// checkAPNGFrames checks each frame against ref, FFmpeg's output buffer
// after it, where the frame shows unchanged: over its whole region when
// it is drawn with BlendSource, and at its opaque pixels when with
// BlendOver. Colour under alpha 0 is not compared.
func checkAPNGFrames(t *testing.T, frames []png.Frame, ref []image.Image) {
	t.Helper()
	for i, r := range ref {
		f := frames[i]
		b := f.Image.Bounds()
	pixels:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := pngtest.NRGBA64At(f.Image, x, y)
				if f.Blend == png.BlendOver && c.A != 0xffff {
					continue
				}
				if want := pngtest.NRGBA64At(r, x, y); c != want && (c.A != 0 || want.A != 0) {
					t.Errorf("frame %d: pixel (%d,%d) is %v, ffmpeg shows %v", i, x, y, c, want)
					break pixels
				}
			}
		}
	}
}

// ffmpegDeparture is a case in which FFmpeg departs from the
// specification, as the comment at the top of this file lists them.
type ffmpegDeparture int

const (
	departNone       ffmpegDeparture = iota
	departGray1                      // stops: greyscale of 1 bit
	departFirstFrame                 // stops: a first frame smaller than the output buffer
	departBlend16                    // stops: OVER at 16 bits with alpha
	departKeyFrame                   // draws a whole frame with OVER and BACKGROUND as SOURCE
	departInterlace                  // misplaces an interlaced frame of under 8 bits per pixel
)

// stops reports whether ffmpeg stops with an error at the frame.
func (d ffmpegDeparture) stops() bool {
	return d == departGray1 || d == departFirstFrame || d == departBlend16
}

func (d ffmpegDeparture) String() string {
	return [...]string{"none", "1-bit greyscale", "partial first frame", "OVER at 16 bits",
		"whole frame with OVER and BACKGROUND", "interlaced x_offset under 8 bits per pixel"}[d]
}

// ffmpegAPNGDeparture returns the first frame of a, a datastream of
// format f with a tRNS chunk when trns is set, at which FFmpeg departs
// from the specification, and how; for an animation that it decodes as
// specified, len(a.Frames) and departNone.
func ffmpegAPNGDeparture(f pngtest.Format, trns bool, a *png.Animation) (int, ffmpegDeparture) {
	if f.ColorType == 0 && f.Depth == 1 {
		return 0, departGray1
	}
	full := image.Rect(0, 0, a.Config.Width, a.Config.Height)
	if !a.DefaultIsFrame && a.Frames[0].Image.Bounds() != full {
		return 0, departFirstFrame
	}
	alpha16 := f.Depth == 16 && (f.ColorType == 4 || f.ColorType == 6 || trns)
	bitsPerPixel := int(f.Depth) * map[uint8]int{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[f.ColorType]
	for i, fr := range a.Frames {
		if i == 0 {
			continue
		}
		r := fr.Image.Bounds()
		key := r == full && (fr.Blend == png.BlendSource || fr.Dispose == png.DisposalBackground)
		switch {
		case key && fr.Blend == png.BlendOver && !opaque(fr.Image):
			return i, departKeyFrame
		case alpha16 && fr.Blend == png.BlendOver && !key:
			return i, departBlend16
		case f.Interlace == 1 && bitsPerPixel < 8 && r.Min.X != 0:
			return i, departInterlace
		}
	}
	return len(a.Frames), departNone
}

// opaque reports whether every pixel of m is opaque.
func opaque(m image.Image) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if pngtest.NRGBA64At(m, x, y).A != 0xffff {
				return false
			}
		}
	}
	return true
}

// decodeFFmpegAPNG decodes data with ffmpeg and returns the output
// buffers that ffmpegAPNGDeparture says FFmpeg assembles as specified,
// after checking that it stops with an error, or decodes every frame,
// as that says.
func decodeFFmpegAPNG(t *testing.T, data []byte, f pngtest.Format, trns bool, a *png.Animation) []image.Image {
	t.Helper()
	n, dep := ffmpegAPNGDeparture(f, trns, a)
	ref, err := ffmpegDecodeAPNG(t, data)
	switch {
	case dep.stops() && err == nil:
		t.Fatalf("ffmpeg decoded the datastream, which it was expected to stop at frame %d of (%v)", n, dep)
	case !dep.stops() && err != nil:
		t.Fatal(err)
	}
	want := len(a.Frames)
	if dep.stops() {
		want = n
	}
	if len(ref) != want {
		t.Fatalf("ffmpeg wrote %d output buffers, want %d of %d frames (%v); %v", len(ref), want, len(a.Frames), dep, err)
	}
	if n < len(a.Frames) {
		t.Logf("comparing %d of %d frames: FFmpeg departs from the specification at frame %d (%v)", n, len(a.Frames), n, dep)
	}
	return ref[:n]
}

// apngFixture is a datastream of the APNG tests of the png package.
type apngFixture struct {
	name string
	a    *pngtest.Animation
}

func (fx *apngFixture) trns() bool {
	for _, c := range fx.a.Before {
		if c.Type == "tRNS" {
			return true
		}
	}
	return false
}

// apngFixtures returns the fixtures that the png tests decode: an
// animation in every colour type and bit depth, with and without tRNS and
// interlacing, the animations of each disposal method, and the sequences
// of the corpus, each with the default image as the first frame and apart
// from the animation. Where FFmpeg departs from the specification at a
// frame of 16 bits with alpha drawn with OVER, which it rejects, or at an
// interlaced frame of fewer than 8 bits per pixel at an x_offset, which it
// misplaces, a variant follows that it decodes as specified: with every
// frame drawn with SOURCE, or with every frame at an x_offset of 0.
func apngFixtures(tb testing.TB) []apngFixture {
	tb.Helper()
	var fxs []apngFixture
	for _, c := range pngtest.FormatCases() {
		a := c.Animation()
		fxs = append(fxs, apngFixture{c.String(), a})
		d, err := png.DecodeAll(bytes.NewReader(a.File()))
		if err != nil {
			tb.Fatal(err)
		}
		switch _, dep := ffmpegAPNGDeparture(c.Format, c.TRNS, d); dep {
		case departBlend16:
			v := *a
			v.Frames = append([]pngtest.Frame(nil), a.Frames...)
			for i := range v.Frames {
				v.Frames[i].Blend = 0
			}
			fxs = append(fxs, apngFixture{c.String() + "/source", &v})
		case departInterlace:
			v := *a
			v.Frames = append([]pngtest.Frame(nil), a.Frames...)
			for i := range v.Frames {
				v.Frames[i].Image = atLeft(v.Frames[i].Image)
			}
			fxs = append(fxs, apngFixture{c.String() + "/x0", &v})
		}
	}
	for _, c := range pngtest.DisposalCases() {
		fxs = append(fxs, apngFixture{"disposal/" + c.Name, c.Animation})
	}
	for _, s := range imagetest.Sequences() {
		for _, hidden := range []bool{false, true} {
			fxs = append(fxs, apngFixture{fmt.Sprintf("%s/hidden=%v", s.Name, hidden), pngtest.SequenceAnimation(&s, hidden, 0)})
		}
	}
	return fxs
}

// atLeft returns m, an image of a fixture, moved to an x_offset of 0.
func atLeft(m image.Image) image.Image {
	d := image.Pt(m.Bounds().Min.X, 0)
	switch m := m.(type) {
	case *image.Paletted:
		c := *m
		c.Rect = m.Rect.Sub(d)
		return &c
	case *image.NRGBA64:
		c := *m
		c.Rect = m.Rect.Sub(d)
		return &c
	}
	panic(fmt.Sprintf("atLeft: %T", m))
}

// TestAPNGDecodeAllFixturesFFmpeg decodes the fixtures of the png tests
// with DecodeAll and with ffmpeg, and checks the canvases that Canvases
// assembles against FFmpeg's output buffers, and the frames where they
// show unchanged, as checkAPNGCanvases and checkAPNGFrames do, up to the
// frame at which FFmpeg departs from the specification. The fixtures
// cover what FFmpeg's encoder does not write: a default image outside the
// animation, APNG_DISPOSE_OP_PREVIOUS, APNG_BLEND_OP_OVER onto a
// translucent output buffer, bit depths under 8, tRNS and Adam7
// interlacing.
func TestAPNGDecodeAllFixturesFFmpeg(t *testing.T) {
	for _, fx := range apngFixtures(t) {
		t.Run(fx.name, func(t *testing.T) {
			data := fx.a.File()
			a, err := png.DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			ref := decodeFFmpegAPNG(t, data, fx.a.Format, fx.trns(), a)
			checkAPNGCanvases(t, a, canvasImages(a), ref)
			checkAPNGFrames(t, a.Frames, ref)
		})
	}
}

// sourceCanvases returns the canvases of s in format f, as inFormat
// converts them.
func sourceCanvases(s *imagetest.Sequence, f pngtest.Format) []image.Image {
	var cs []image.Image
	for _, c := range s.Canvases() {
		cs = append(cs, inFormat(c, f))
	}
	return cs
}

// TestAPNGDecodeAllFFmpeg encodes the canvases of every sequence with
// FFmpeg's apng encoder, in every colour type and bit depth it writes,
// and decodes the files with DecodeAll. The encoder chooses the frames'
// regions, blending and disposal itself, and writes the canvases without
// loss, so the canvases that Canvases assembles must be the source
// canvases exactly. They and the frames are also checked against FFmpeg's
// decoding of the same file, as in TestAPNGDecodeAllFixturesFFmpeg; at 16
// bits with alpha FFmpeg's encoder writes frames drawn with OVER, which
// its decoder rejects, so FFmpeg's output buffers are compared up to the
// first of them.
func TestAPNGDecodeAllFFmpeg(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, pf := range apngPixFmts {
			t.Run(s.Name+"/"+pf.name, func(t *testing.T) {
				src := sourceCanvases(&s, pf.f)
				var before []pngtest.Chunk
				if pf.f.ColorType == 3 {
					before = apngPaletteChunks(apngPalette)
				}
				data := ffmpegEncodeAPNG(t, src, pf.name, pf.f, before)
				a, err := png.DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if a.Config.Width != s.Width || a.Config.Height != s.Height || a.LoopCount != 0 || !a.DefaultIsFrame || len(a.Frames) != len(src) {
					t.Fatalf("Config %+v, LoopCount %d, DefaultIsFrame %v, %d frames", a.Config, a.LoopCount, a.DefaultIsFrame, len(a.Frames))
				}
				got := canvasImages(a)
				for i := range src {
					if err := sameNRGBA64(got[i], src[i]); err != nil {
						t.Errorf("canvas %d against the source: %v", i, err)
					}
				}
				ref := decodeFFmpegAPNG(t, data, pf.f, false, a)
				checkAPNGCanvases(t, a, got, ref)
				checkAPNGFrames(t, a.Frames, ref)
			})
		}
	}
}

// sameNRGBA64 reports an error unless a and b have the same size and the
// same non-premultiplied 16-bit colour at every pixel, but for the colour
// of pixels of alpha 0, which OVER does not keep.
func sameNRGBA64(a, b image.Image) error {
	ab, bb := a.Bounds(), b.Bounds()
	if ab.Size() != bb.Size() {
		return fmt.Errorf("size %v, want %v", ab.Size(), bb.Size())
	}
	for y := range ab.Dy() {
		for x := range ab.Dx() {
			ca := pngtest.NRGBA64At(a, ab.Min.X+x, ab.Min.Y+y)
			cb := pngtest.NRGBA64At(b, bb.Min.X+x, bb.Min.Y+y)
			if ca != cb && (ca.A != 0 || cb.A != 0) {
				return fmt.Errorf("pixel (%d,%d) is %v, want %v", x, y, ca, cb)
			}
		}
	}
	return nil
}

// apngEncodeKind is a type of image in which the frames of a sequence are
// given to EncodeAll, with the colour type and bit depth that EncodeAll
// chooses for it.
type apngEncodeKind struct {
	name string
	f    pngtest.Format
	// convert returns a frame as an image of the kind.
	convert func(*image.NRGBA) image.Image
}

// apngEncodeKinds returns a kind for every colour type and bit depth that
// EncodeAll chooses: greyscale and truecolour with and without alpha at 8
// and 16 bits, and indexed colour of 1, 2, 4 and 8 bits from palettes of
// 2, 4, 16 and 244 colours.
func apngEncodeKinds() []apngEncodeKind {
	gray := func(depth uint8) func(*image.NRGBA) image.Image {
		return func(m *image.NRGBA) image.Image {
			c := inFormat(m, pngtest.Format{ColorType: 0, Depth: depth})
			b := c.Bounds()
			if depth == 8 {
				g := image.NewGray(b)
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						g.SetGray(x, y, color.Gray{uint8(pngtest.NRGBA64At(c, x, y).R >> 8)})
					}
				}
				return g
			}
			g := image.NewGray16(b)
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					g.SetGray16(x, y, color.Gray16{pngtest.NRGBA64At(c, x, y).R})
				}
			}
			return g
		}
	}
	nrgba := func(ct uint8) func(*image.NRGBA) image.Image {
		return func(m *image.NRGBA) image.Image {
			c := inFormat(m, pngtest.Format{ColorType: ct, Depth: 8})
			b := c.Bounds()
			out := image.NewNRGBA(b)
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					v := pngtest.NRGBA64At(c, x, y)
					out.SetNRGBA(x, y, color.NRGBA{uint8(v.R >> 8), uint8(v.G >> 8), uint8(v.B >> 8), uint8(v.A >> 8)})
				}
			}
			return out
		}
	}
	format := func(f pngtest.Format) func(*image.NRGBA) image.Image {
		return func(m *image.NRGBA) image.Image { return inFormat(m, f) }
	}
	paletted := func(p color.Palette) func(*image.NRGBA) image.Image {
		return func(m *image.NRGBA) image.Image {
			b := m.Bounds()
			out := image.NewPaletted(b, p)
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					out.SetColorIndex(x, y, uint8(p.Index(m.NRGBAAt(x, y))))
				}
			}
			return out
		}
	}
	return []apngEncodeKind{
		{"gray", pngtest.Format{ColorType: 0, Depth: 8}, gray(8)},
		{"gray16", pngtest.Format{ColorType: 0, Depth: 16}, gray(16)},
		{"rgb", pngtest.Format{ColorType: 2, Depth: 8}, nrgba(2)},
		{"rgba", pngtest.Format{ColorType: 6, Depth: 8}, nrgba(6)},
		{"rgb16", pngtest.Format{ColorType: 2, Depth: 16}, format(pngtest.Format{ColorType: 2, Depth: 16})},
		{"rgba16", pngtest.Format{ColorType: 6, Depth: 16}, format(pngtest.Format{ColorType: 6, Depth: 16})},
		{"paletted1", pngtest.Format{ColorType: 3, Depth: 1}, paletted(smallPalette(2))},
		{"paletted2", pngtest.Format{ColorType: 3, Depth: 2}, paletted(smallPalette(4))},
		{"paletted4", pngtest.Format{ColorType: 3, Depth: 4}, paletted(smallPalette(16))},
		{"paletted8", pngtest.Format{ColorType: 3, Depth: 8}, paletted(apngPalette)},
	}
}

// smallPalette returns a palette of n colours: transparent black, and
// then colours alternately opaque and of alpha 0x80.
func smallPalette(n int) color.Palette {
	p := color.Palette{color.NRGBA{}}
	for i := 1; i < n; i++ {
		a := uint8(0xff)
		if i%2 == 0 {
			a = 0x80
		}
		p = append(p, color.NRGBA{uint8(i * 53), uint8(255 - i*31), uint8(i * 97), a})
	}
	return p
}

// kindSequence returns s with its frames, and when hidden is set a
// default image, as images of kind k, and as an Animation for EncodeAll.
// At 16 bits with alpha every frame is drawn with BlendSource, since
// FFmpeg rejects OVER there.
func kindSequence(s imagetest.Sequence, k apngEncodeKind, hidden bool) (imagetest.Sequence, *png.Animation) {
	alpha16 := k.f.Depth == 16 && k.f.ColorType == 6
	a := &png.Animation{Config: image.Config{Width: s.Width, Height: s.Height}, DefaultIsFrame: !hidden}
	if hidden {
		a.Default = k.convert(pngtest.Gradient(s.Width, s.Height))
	}
	s.Frames = append([]imagetest.SequenceFrame(nil), s.Frames...)
	for i := range s.Frames {
		f := &s.Frames[i]
		f.Image = k.convert(f.Image.(*image.NRGBA))
		if alpha16 {
			f.Overwrite = true
		}
		fr := png.Frame{Image: f.Image, DelayNum: uint16(f.DurationMS), DelayDen: 1000, Blend: png.BlendOver}
		if f.Overwrite {
			fr.Blend = png.BlendSource
		}
		if f.DisposeBackground {
			fr.Dispose = png.DisposalBackground
		}
		a.Frames = append(a.Frames, fr)
	}
	return s, a
}

// TestAPNGEncodeAllFFmpeg encodes every sequence with EncodeAll, with its
// frames as images of every kind of apngEncodeKinds, the default image as
// the first frame and apart from the animation, and with and without
// Options.ReduceFrames, and decodes the files with ffmpeg. Its output
// buffers must be the reference assembly of imagetest,
// imagetest.Sequence.Canvases, of the frames given, and show each frame
// unchanged where it is drawn without blending, as checkAPNGCanvases and
// checkAPNGFrames check, with the tolerance of FFmpeg's OVER. At 16 bits
// they are also compared with the canvases that Canvases assembles,
// exactly, which the reference assembly does only at 8 bits.
func TestAPNGEncodeAllFFmpeg(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, k := range apngEncodeKinds() {
			for _, hidden := range []bool{false, true} {
				for _, reduce := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/hidden=%v/reduce=%v", s.Name, k.name, hidden, reduce), func(t *testing.T) {
						ks, src := kindSequence(s, k, hidden)
						var buf bytes.Buffer
						if err := png.EncodeAll(&buf, src, &png.Options{ReduceFrames: reduce}); err != nil {
							t.Fatal(err)
						}
						data := buf.Bytes()
						a, err := png.DecodeAll(bytes.NewReader(data))
						if err != nil {
							t.Fatal(err)
						}
						ref := decodeFFmpegAPNG(t, data, k.f, false, a)
						var want []image.Image
						for _, c := range ks.Canvases() {
							want = append(want, c)
						}
						checkAPNGCanvases(t, a, want, ref)
						checkAPNGFrames(t, src.Frames, ref)
						if k.f.Depth == 16 {
							checkAPNGCanvases(t, a, canvasImages(a), ref)
						}
					})
				}
			}
		}
	}
}

// TestAPNGDecodeAllMalformed feeds truncated and corrupted animations from
// FFmpeg's encoder, in 8-bit truecolour with alpha, indexed colour and
// 16-bit greyscale with alpha, to DecodeAll, which must return, with or
// without an error, and not panic or hang; Canvases must assemble whatever
// it returns. The corrupted animations are given both as they are, when
// most fail their CRC, and with every CRC recomputed, so that the
// corruption reaches the chunks' fields and the image data.
func TestAPNGDecodeAllMalformed(t *testing.T) {
	dec := decoder{name: "apng-decode-all", decode: func(r io.Reader) (image.Image, error) {
		a, err := png.DecodeAll(r)
		if err != nil {
			return nil, err
		}
		// A corrupted output buffer can be large while the frames stay
		// small.
		if a.Config.Width*a.Config.Height > 1<<20 {
			return nil, nil
		}
		var last image.Image
		for _, c := range a.Canvases() {
			last = c
		}
		return last, nil
	}}
	for _, s := range imagetest.Sequences() {
		for _, pf := range apngPixFmts {
			if pf.name != "rgba" && pf.name != "pal8" && pf.name != "ya16be" {
				continue
			}
			t.Run(s.Name+"/"+pf.name, func(t *testing.T) {
				var before []pngtest.Chunk
				if pf.f.ColorType == 3 {
					before = apngPaletteChunks(apngPalette)
				}
				data := ffmpegEncodeAPNG(t, sourceCanvases(&s, pf.f), pf.name, pf.f, before)
				variants := imagetest.Truncations(data)
				for _, m := range imagetest.Mutations(data, 5, 300) {
					variants = append(variants, m, pngtest.WithCRCs(m))
				}
				for i, v := range variants {
					if _, err := decodeSafely(dec, v); isFault(err) {
						t.Errorf("variant %d (%d bytes): %v", i, len(v), err)
					}
				}
			})
		}
	}
}

// pngChunkData returns the data of the first chunk of type typ in the PNG
// datastream data, and whether there is one, reading the chunks without
// the packages of the module.
func pngChunkData(tb testing.TB, data []byte, typ string) ([]byte, bool) {
	tb.Helper()
	const signature = "\x89PNG\r\n\x1a\n"
	if !bytes.HasPrefix(data, []byte(signature)) {
		tb.Fatalf("no PNG signature")
	}
	for p := data[len(signature):]; len(p) >= 12; {
		n := int(binary.BigEndian.Uint32(p))
		if len(p) < 12+n {
			tb.Fatalf("%q chunk of %d bytes in %d", p[4:8], n, len(p)-12)
		}
		if string(p[4:8]) == typ {
			return p[8 : 8+n], true
		}
		p = p[12+n:]
	}
	return nil, false
}

// ffmpegICCProfile returns the ICC profile that FFmpeg reads from the
// file data with the demuxer format, apng for an APNG file and image2
// for a PNG file, as its png encoder writes it in the iCCP chunk of the
// first frame, or nil when it reads none.
func ffmpegICCProfile(tb testing.TB, data []byte, format string) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.png", data)
	ffmpeg.run(tb, dir, "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", format, "-i", "in.png", "-frames:v", "1", "-c:v", "png", "-f", "image2", "-update", "1", "out.png")
	b, ok := pngChunkData(tb, readFile(tb, filepath.Join(dir, "out.png")), "iCCP")
	if !ok {
		return nil
	}
	i := bytes.IndexByte(b, 0)
	if i < 0 || i+2 > len(b) {
		tb.Fatalf("FFmpeg wrote an iCCP chunk %q without a profile name and compression method", b)
	}
	zr, err := zlib.NewReader(bytes.NewReader(b[i+2:]))
	if err != nil {
		tb.Fatalf("FFmpeg's iCCP chunk: %v", err)
	}
	profile, err := io.ReadAll(zr)
	if err != nil {
		tb.Fatalf("FFmpeg's iCCP chunk: %v", err)
	}
	return profile
}

// TestAPNGEncodeAllMetadata encodes the first sequence with EncodeAll,
// with its frames as greyscale, truecolour with alpha and indexed colour,
// with the default image as the first frame and apart from the
// animation, and with each set of metadata of webpMetadataCases. FFmpeg
// must read the ICC profile byte for byte, and cwebp, which reads the
// default image with libpng, the Exif and XMP, as webpmux extracts them
// from the WebP file that it writes; libpng checks the header of an ICC
// profile, which the test profile does not have, so cwebp is not given
// it. FFmpeg must decode the file to the output buffers that it decodes
// from the file without metadata.
func TestAPNGEncodeAllMetadata(t *testing.T) {
	s := imagetest.Sequences()[0]
	for _, k := range apngEncodeKinds() {
		if k.name != "gray" && k.name != "rgba" && k.name != "paletted8" {
			continue
		}
		for _, hidden := range []bool{false, true} {
			_, a := kindSequence(s, k, hidden)
			var buf bytes.Buffer
			if err := png.EncodeAll(&buf, a, nil); err != nil {
				t.Fatal(err)
			}
			want, err := ffmpegDecodeAPNG(t, buf.Bytes())
			if err != nil {
				t.Fatalf("FFmpeg, the file without metadata: %v", err)
			}
			for _, mc := range webpMetadataCases {
				t.Run(fmt.Sprintf("%s/%s/hidden=%v/%s", s.Name, k.name, hidden, mc.name), func(t *testing.T) {
					a := *a
					a.Exif, a.XMP = mc.exif, mc.xmp
					if len(mc.icc) != 0 {
						a.Color = png.Color{ICCProfileName: "ICC profile", ICCProfile: mc.icc}
					}
					var buf bytes.Buffer
					if err := png.EncodeAll(&buf, &a, nil); err != nil {
						t.Fatal(err)
					}
					data := buf.Bytes()
					if got := ffmpegICCProfile(t, data, "apng"); !bytes.Equal(got, mc.icc) {
						t.Errorf("FFmpeg read the ICC profile %q, want %q", got, mc.icc)
					}
					dir := t.TempDir()
					writeFile(t, dir, "in.png", data)
					cwebp.run(t, dir, "-quiet", "-lossless", "-metadata", "exif,xmp", "-o", "out.webp", "--", "in.png")
					checkWebPMuxMetadata(t, readFile(t, filepath.Join(dir, "out.webp")), nil, mc.exif, mc.xmp)
					got, err := ffmpegDecodeAPNG(t, data)
					if err != nil {
						t.Fatalf("FFmpeg: %v", err)
					}
					if len(got) != len(want) {
						t.Fatalf("FFmpeg decoded %d output buffers, want %d", len(got), len(want))
					}
					for i := range want {
						if d, err := imagetest.Compare(got[i], want[i], imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
							t.Errorf("output buffer %d differs from the one without metadata: %v %v", i, d, err)
						}
					}
				})
			}
		}
	}
}

// TestAPNGDecodeAllMetadata checks that DecodeAll reads, byte for byte,
// the metadata that independent tools write. FFmpeg's apng encoder
// writes, in an animation of the first sequence as greyscale, truecolour
// with alpha and indexed colour, the ICC profile of the iCCP chunk of the
// stills it encodes as it reads it, and their Exif in an eXIf chunk of
// its own making, which is compared with the data of that chunk. avifdec
// writes, with libpng, in a PNG file without an acTL chunk, the Exif and
// XMP that avifenc stored in an AVIF file from a corpus image, each in
// its chunk as given. DecodeAll must return the frames of FFmpeg's file
// as it returns those of the file FFmpeg writes without metadata, and the
// default image of avifdec's file as image/png decodes it.
func TestAPNGDecodeAllMetadata(t *testing.T) {
	s := imagetest.Sequences()[0]
	for _, pf := range apngPixFmts {
		if pf.name != "gray" && pf.name != "rgba" && pf.name != "pal8" {
			continue
		}
		t.Run("FFmpeg/"+s.Name+"/"+pf.name, func(t *testing.T) {
			src := sourceCanvases(&s, pf.f)
			var palette []pngtest.Chunk
			if pf.f.ColorType == 3 {
				palette = apngPaletteChunks(apngPalette)
			}
			// PNG Third Edition, Section 5.6, Table 7: iCCP before PLTE,
			// and eXIf before IDAT.
			var iccp bytes.Buffer
			iccp.WriteString("ICC profile\x00\x00")
			zw := zlib.NewWriter(&iccp)
			if _, err := zw.Write(webpTestICCProfile); err != nil {
				t.Fatal(err)
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			before := append([]pngtest.Chunk{{Type: "iCCP", Data: iccp.Bytes()}}, palette...)
			before = append(before, pngtest.Chunk{Type: "eXIf", Data: webpTestExif})
			data := ffmpegEncodeAPNG(t, src, pf.name, pf.f, before)
			a, err := png.DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			exif, ok := pngChunkData(t, data, "eXIf")
			if !ok {
				t.Fatal("FFmpeg wrote no eXIf chunk")
			}
			if a.Color.ICCProfileName != "ICC profile" || !bytes.Equal(a.Color.ICCProfile, webpTestICCProfile) || !bytes.Equal(a.Exif, exif) || a.XMP != nil {
				t.Errorf("DecodeAll returned the ICC profile %q named %q, Exif %q and XMP %q, want %q, %q and none",
					a.Color.ICCProfile, a.Color.ICCProfileName, a.Exif, a.XMP, webpTestICCProfile, exif)
			}
			want, err := png.DecodeAll(bytes.NewReader(ffmpegEncodeAPNG(t, src, pf.name, pf.f, palette)))
			if err != nil {
				t.Fatalf("the file without metadata: %v", err)
			}
			a.Color.ICCProfileName, a.Color.ICCProfile, a.Exif = "", nil, nil
			if !reflect.DeepEqual(a, want) {
				t.Errorf("DecodeAll returned a different animation from the file without metadata")
			}
		})
	}
	c := imagetest.Corpus()[0]
	t.Run("avifdec/"+c.Name, func(t *testing.T) {
		dir := t.TempDir()
		writeInputPNG(t, dir, "in.png", c.Image)
		writeFile(t, dir, "exif.bin", webpTestExif)
		writeFile(t, dir, "xmp.xml", webpTestXMP)
		avifenc.run(t, dir, "-s", "8", "--exif", "exif.bin", "--xmp", "xmp.xml", "in.png", "out.avif")
		avifdec.run(t, dir, "out.avif", "out.png")
		data := readFile(t, filepath.Join(dir, "out.png"))
		a, err := png.DecodeAll(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if a.Color.ICCProfile != nil || !bytes.Equal(a.Exif, webpTestExif) || !bytes.Equal(a.XMP, webpTestXMP) {
			t.Errorf("DecodeAll returned the ICC profile %q, Exif %q and XMP %q, want none, %q and %q",
				a.Color.ICCProfile, a.Exif, a.XMP, webpTestExif, webpTestXMP)
		}
		m, err := stdpng.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("image/png: %v", err)
		}
		if !a.DefaultIsFrame || len(a.Frames) != 1 || !reflect.DeepEqual(a.Default, m) {
			t.Errorf("DecodeAll returned DefaultIsFrame %v, %d frames, and a default image other than image/png's", a.DefaultIsFrame, len(a.Frames))
		}
	})
}
