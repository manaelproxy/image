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
	"io"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/webp"
)

// img2webpEncode encodes the canvases of s with img2webp, each frame
// losslessly or lossily at quality 75 as s asks. img2webp is given whole
// canvases and chooses the frame rectangles, blending and disposal
// itself. It rejects a duration of 0, which is given as 1 ms instead.
func img2webpEncode(tb testing.TB, s *imagetest.Sequence) []byte {
	tb.Helper()
	return img2webpCommand(tb, s, func(f imagetest.SequenceFrame) []string {
		if f.Lossless {
			return []string{"-lossless", "-exact"}
		}
		return []string{"-lossy", "-q", "75", "-noexact"}
	})()
}

// img2webpCommand writes the canvases of s to PNG files and returns a
// function that encodes them with img2webp, with the options that
// frameArgs returns for each frame, and returns the file. A duration of 0,
// which img2webp rejects, is given as 1 ms.
func img2webpCommand(tb testing.TB, s *imagetest.Sequence, frameArgs func(imagetest.SequenceFrame) []string) func() []byte {
	tb.Helper()
	dir := tb.TempDir()
	var args []string
	for i, c := range s.Canvases() {
		f := s.Frames[i]
		name := fmt.Sprintf("in%03d.png", i)
		writeInputPNG(tb, dir, name, c)
		args = append(args, "-d", strconv.Itoa(max(f.DurationMS, 1)))
		args = append(args, frameArgs(f)...)
		args = append(args, name)
	}
	args = append(args, "-o", "out.webp")
	return func() []byte {
		img2webp.run(tb, dir, args...)
		return readFile(tb, filepath.Join(dir, "out.webp"))
	}
}

// webpmuxAssemble encodes each frame of s with webp.Encode and assembles
// them with webpmux into an animation with the rectangles, durations,
// blending and disposal that s gives. webpmux makes the canvas the
// bounding box of the frames, which is s's canvas, since the first frame of
// every sequence covers it.
func webpmuxAssemble(tb testing.TB, s *imagetest.Sequence) []byte {
	tb.Helper()
	dir := tb.TempDir()
	var args []string
	for i, f := range s.Frames {
		o := &webp.Options{Quality: 75}
		if f.Lossless {
			o = &webp.Options{Lossless: true}
		}
		name := fmt.Sprintf("f%03d.webp", i)
		writeFile(tb, dir, name, encodeWebP(tb, f.Image, o))
		b := f.Image.Bounds()
		dispose, blend := 0, "+b"
		if f.DisposeBackground {
			dispose = 1
		}
		if f.Overwrite {
			blend = "-b"
		}
		args = append(args, "-frame", name, fmt.Sprintf("+%d+%d+%d+%d%s", f.DurationMS, b.Min.X, b.Min.Y, dispose, blend))
	}
	webpmux.run(tb, dir, append(args, "-o", "out.webp")...)
	return readFile(tb, filepath.Join(dir, "out.webp"))
}

// webpmuxGetFrame returns frame n, counted from 1, of an animated file as
// a still file, as webpmux extracts it.
func webpmuxGetFrame(tb testing.TB, data []byte, n int) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.webp", data)
	webpmux.run(tb, dir, "-get", "frame", strconv.Itoa(n), "in.webp", "-o", "out.webp")
	return readFile(tb, filepath.Join(dir, "out.webp"))
}

// animDumpDecode returns the canvas after each frame of an animated file,
// as anim_dump assembles it with libwebp's WebPAnimDecoder.
func animDumpDecode(tb testing.TB, data []byte) []image.Image {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.webp", data)
	animDump.run(tb, dir, "-folder", ".", "-prefix", "dump_", "in.webp")
	files, err := filepath.Glob(filepath.Join(dir, "dump_*.png"))
	if err != nil {
		tb.Fatal(err)
	}
	// The names are numbered with leading zeros, so Glob's order is the
	// frame order.
	ms := make([]image.Image, len(files))
	for i, p := range files {
		ms[i] = readPNG(tb, p)
	}
	return ms
}

// TestWebPDecodeAllReference decodes animations of every sequence made by
// img2webp, and assembled by webpmux from frames coded by webp.Encode, and
// compares them with libwebp. Each frame is compared with dwebp's decoding
// of the frame that webpmux extracts: exactly when lossless, and as Y, U
// and V planes and alpha when lossy, as for still images.
//
// The canvases are compared with anim_dump's: exactly when every frame is
// lossless, and in alpha alone otherwise, since anim_dump converts lossy
// frames to RGB with its own chroma upsampling. Colour under alpha 0 is
// not compared, because WebPAnimDecoder leaves the colour of a pixel that
// is transparent in both the frame and the canvas as it was, where the
// formula of RFC 9649, Section 2.7.1.1, makes it 0. WebPAnimDecoder also
// computes that formula in an integer approximation, which can differ by
// 1 in R, G and B from the result rounded to nearest once a translucent
// pixel has been alpha-blended; the frames that img2webp blends hold only
// opaque and fully transparent pixels, so its files are compared exactly.
func TestWebPDecodeAllReference(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, mk := range []struct {
			name string
			make func(testing.TB, *imagetest.Sequence) []byte
		}{
			{"img2webp", img2webpEncode},
			{"webpmux", webpmuxAssemble},
		} {
			t.Run(s.Name+"/"+mk.name, func(t *testing.T) {
				data := mk.make(t, &s)
				a, err := webp.DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				ref := animDumpDecode(t, data)
				if len(a.Frames) != len(ref) {
					t.Fatalf("%d frames, anim_dump %d", len(a.Frames), len(ref))
				}
				lossless := true
				// blended is the frame from which on a translucent
				// pixel has been alpha-blended onto the canvas.
				blended := len(a.Frames)
				for i, f := range a.Frames {
					if f.Blend == webp.BlendAlpha && translucent(f.Image) {
						blended = min(blended, i)
					}
					still := webpmuxGetFrame(t, data, i+1)
					refRGBA := dwebpDecode(t, still)
					if _, ok := f.Image.(*image.NRGBA); ok {
						if d, err := imagetest.Compare(f.Image, refRGBA, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
							t.Errorf("frame %d against dwebp: %v %v", i, d, err)
						}
						continue
					}
					lossless = false
					b := f.Image.Bounds()
					checkLossyPlanes(t, fmt.Sprintf("frame %d", i), f.Image, dwebpDecodeYUV(t, still, b.Dx(), b.Dy()), refRGBA)
				}
				if mk.name == "img2webp" && blended < len(a.Frames) {
					t.Errorf("img2webp alpha-blends translucent frame %d", blended)
				}
				for i, c := range a.Canvases() {
					d, err := imagetest.Compare(c, ref[i], imagetest.CompareOptions{IgnoreHiddenColor: true})
					if err != nil {
						t.Fatal(err)
					}
					tolerance := 0
					if i >= blended {
						tolerance = 1
					}
					if d.MaxDelta[3] != 0 || lossless && max(d.MaxDelta[0], d.MaxDelta[1], d.MaxDelta[2]) > tolerance {
						t.Errorf("canvas %d against anim_dump: %v", i, d)
					}
				}
			})
		}
	}
}

// sequenceAnimation returns a webp.Animation of the frames of s as they
// are given, with the durations, blending and disposal that s gives them.
func sequenceAnimation(s *imagetest.Sequence) *webp.Animation {
	a := &webp.Animation{Config: image.Config{Width: s.Width, Height: s.Height}}
	for _, f := range s.Frames {
		fr := webp.Frame{Image: f.Image, Duration: time.Duration(f.DurationMS) * time.Millisecond}
		if f.Overwrite {
			fr.Blend = webp.BlendOverwrite
		}
		if f.DisposeBackground {
			fr.Dispose = webp.DisposalBackground
		}
		a.Frames = append(a.Frames, fr)
	}
	return a
}

// encodeAllWebP encodes the frames of s with webp.EncodeAll and o.
func encodeAllWebP(tb testing.TB, s *imagetest.Sequence, o *webp.Options) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := webp.EncodeAll(&buf, sequenceAnimation(s), o); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// webpAnimEncoders are the options with which the files of
// webp.EncodeAll are checked against libwebp.
var webpAnimEncoders = []struct {
	name string
	o    *webp.Options
}{
	{"webp-lossless", &webp.Options{Lossless: true}},
	{"webp-q75", &webp.Options{Quality: 75}},
}

// TestWebPEncodeAllReference encodes every sequence with webp.EncodeAll,
// with the frames, offsets, durations, blending and disposal that the
// sequence gives, losslessly and lossily at quality 75, and decodes the
// files with libwebp. Each frame, as webpmux extracts it and dwebp decodes
// it, must be the source frame exactly when lossless, and, when lossy,
// keep its alpha exactly and reach the PSNR and SSIM floors of still
// images, or come close to cwebp where cwebp does not reach them either,
// as checkLossyFrameQuality describes. The canvases that anim_dump assembles must be those of the
// source, imagetest.Sequence.Canvases, in alpha always and in colour too
// when lossless.
//
// As in TestWebPDecodeAllReference, colour under alpha 0 is not compared
// on the canvases, and R, G and B may differ by 1 once a translucent
// pixel has been alpha-blended, because WebPAnimDecoder computes the
// blending formula in an integer approximation.
func TestWebPEncodeAllReference(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, enc := range webpAnimEncoders {
			t.Run(s.Name+"/"+enc.name, func(t *testing.T) {
				data := encodeAllWebP(t, &s, enc.o)
				ref := animDumpDecode(t, data)
				if len(ref) != len(s.Frames) {
					t.Fatalf("anim_dump assembled %d canvases, want %d", len(ref), len(s.Frames))
				}
				blended := len(s.Frames)
				for i, f := range s.Frames {
					if !f.Overwrite && translucent(f.Image) {
						blended = min(blended, i)
					}
					got := dwebpDecode(t, webpmuxGetFrame(t, data, i+1))
					d, err := imagetest.Compare(got, f.Image, imagetest.CompareOptions{IgnoreHiddenColor: !enc.o.Lossless})
					if err != nil {
						t.Fatalf("frame %d: %v", i, err)
					}
					if enc.o.Lossless {
						if d.Mismatched != 0 {
							t.Errorf("frame %d from dwebp against the source: %v", i, d)
						}
						continue
					}
					if d.MaxDelta[3] != 0 {
						t.Errorf("frame %d: alpha differs from the source by up to %d", i, d.MaxDelta[3])
					}
					checkLossyFrameQuality(t, i, f.Image, got)
				}
				for i, want := range s.Canvases() {
					d, err := imagetest.Compare(ref[i], want, imagetest.CompareOptions{IgnoreHiddenColor: true})
					if err != nil {
						t.Fatal(err)
					}
					tolerance := 0
					if i >= blended {
						tolerance = 1
					}
					if d.MaxDelta[3] != 0 || enc.o.Lossless && max(d.MaxDelta[0], d.MaxDelta[1], d.MaxDelta[2]) > tolerance {
						t.Errorf("canvas %d from anim_dump against the source: %v", i, d)
					}
				}
			})
		}
	}
}

// The margins by which a lossy frame may fall short of cwebp's PSNR and
// SSIM on the same frame, where cwebp is itself below the floors.
const (
	lossyFramePSNRMargin = 1
	lossyFrameSSIMMargin = 0.02
)

// checkLossyFrameQuality checks decoded, a lossy encoding of frame i, src,
// at quality 75, against the floors of still images, minLossyPSNR and
// minLossySSIM. Those were set on the still corpus, where cwebp reaches
// them on every image, but some frames of the sequences are small
// illustrations and images of binary alpha on which cwebp at quality 75
// stays below 22 dB too, down to about 16 dB. On such a frame decoded must
// come within the margins above of what cwebp reaches on it, so that
// cwebp stays the control that shows a floor is reachable.
func checkLossyFrameQuality(t *testing.T, i int, src, decoded image.Image) {
	t.Helper()
	psnr, err := imagetest.PSNR(src, decoded)
	if err != nil {
		t.Fatal(err)
	}
	ssim, err := imagetest.SSIM(src, decoded)
	if err != nil {
		t.Fatal(err)
	}
	minPSNR, minSSIM := float64(minLossyPSNR), minLossySSIM
	if psnr < minPSNR || ssim < minSSIM {
		control := dwebpDecode(t, cwebpEncode(t, src, "-q", "75"))
		refPSNR, err := imagetest.PSNR(src, control)
		if err != nil {
			t.Fatal(err)
		}
		refSSIM, err := imagetest.SSIM(src, control)
		if err != nil {
			t.Fatal(err)
		}
		minPSNR = min(minPSNR, refPSNR-lossyFramePSNRMargin)
		minSSIM = min(minSSIM, refSSIM-lossyFrameSSIMMargin)
	}
	if psnr < minPSNR {
		t.Errorf("frame %d: PSNR %.2f dB, want at least %.2f dB", i, psnr, minPSNR)
	}
	if ssim < minSSIM {
		t.Errorf("frame %d: SSIM %.4f, want at least %.4f", i, ssim, minSSIM)
	}
}

// translucent reports whether m has a pixel whose alpha is neither 0 nor
// 255.
func translucent(m image.Image) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0 && a != 0xffff {
				return true
			}
		}
	}
	return false
}

// TestWebPDecodeAllMalformed feeds truncated and corrupted animations from
// img2webp to DecodeAll, which must return, with or without an error, and
// not panic or hang; Canvases must assemble whatever it returns.
func TestWebPDecodeAllMalformed(t *testing.T) {
	dec := decoder{name: "webp-decode-all", decode: func(r io.Reader) (image.Image, error) {
		a, err := webp.DecodeAll(r)
		if err != nil {
			return nil, err
		}
		// A corrupted canvas size can be large while the frames stay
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
		t.Run(s.Name, func(t *testing.T) {
			data := img2webpEncode(t, &s)
			variants := append(imagetest.Truncations(data), imagetest.Mutations(data, 3, 300)...)
			for i, v := range variants {
				if _, err := decodeSafely(dec, v); isFault(err) {
					t.Errorf("variant %d (%d bytes): %v", i, len(v), err)
				}
			}
		})
	}
}
