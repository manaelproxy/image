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

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/webp"
)

// img2webpEncode encodes the canvases of s with img2webp, each frame
// losslessly or lossily at quality 75 as s asks. img2webp is given whole
// canvases and chooses the frame rectangles, blending and disposal
// itself. It rejects a duration of 0, which is given as 1 ms instead.
func img2webpEncode(tb testing.TB, s *imagetest.Sequence) []byte {
	tb.Helper()
	dir := tb.TempDir()
	var args []string
	for i, c := range s.Canvases() {
		f := s.Frames[i]
		name := fmt.Sprintf("in%03d.png", i)
		writeInputPNG(tb, dir, name, c)
		args = append(args, "-d", strconv.Itoa(max(f.DurationMS, 1)))
		if f.Lossless {
			args = append(args, "-lossless", "-exact")
		} else {
			args = append(args, "-lossy", "-q", "75", "-noexact")
		}
		args = append(args, name)
	}
	img2webp.run(tb, dir, append(args, "-o", "out.webp")...)
	return readFile(tb, filepath.Join(dir, "out.webp"))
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
