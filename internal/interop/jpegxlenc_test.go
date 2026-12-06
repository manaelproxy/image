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
	"slices"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
	"manael.org/x/image/jpegxl"
)

// TestJPEGXLEncodeDjxl encodes every corpus image, and 16-bit copies of
// those of at most 128 × 128 pixels, with jpegxl.Encode losslessly and
// at the default quality. jxlinfo must read each file as the Go packages
// read it; djxl must decode the samples that jxl.EncodeImage documents
// from a lossless file, and from both the image that jpegxl.Decode
// returns, within the tolerance of the decoder for a lossy one.
func TestJPEGXLEncodeDjxl(t *testing.T) {
	for _, c := range append(imagetest.Corpus(), jxlDeepImages()...) {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			for _, o := range []*jpegxl.Options{{Lossless: true}, nil} {
				var buf bytes.Buffer
				if err := jpegxl.Encode(&buf, c.Image, o); err != nil {
					t.Fatalf("Encode: %v", err)
				}
				if o != nil {
					want, bits, _ := jxlImageWant(c.Image)
					b := c.Image.Bounds()
					checkJXLEncoded(t, buf.Bytes(), want, b.Dx(), b.Dy(), bits)
					continue
				}
				p, _, err := checkJXLInfo(t, buf.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				checkJPEGXLDecode(t, buf.Bytes(), p.headers, jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample))
			}
		})
	}
}

// TestJPEGXLEncodePatchesDjxl encodes still images of two copies of a
// rectangle, greyscale and with alpha, losslessly and at the default
// quality. Each file holds a reference-only frame, kept in slot 3, and a
// displayed frame with patches. djxl must decode the samples that
// jpegxl.Decode returns, exactly from a lossless file and within the
// tolerance of lossy files otherwise, and from a lossless file the
// samples encoded. jxlinfo must read each file as the Go packages read it.
func TestJPEGXLEncodePatchesDjxl(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	cases := []struct {
		name string
		m    image.Image
	}{
		{"gray", repeatedGray(48, 32, 220, 20, 4, 4, 2, 3, 28, 16)},
		{"nrgba", repeatedNRGBA(48, 32, white, color.NRGBA{200, 10, 20, 255}, 4, 4, 2, 2, 30, 18)},
		{"alpha", repeatedNRGBA(48, 32, color.NRGBA{240, 240, 240, 255}, color.NRGBA{10, 20, 30, 100}, 5, 3, 3, 4, 20, 14)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, lossless := range []bool{true, false} {
				t.Run(fmt.Sprintf("lossless %v", lossless), func(t *testing.T) {
					var buf bytes.Buffer
					o := &jpegxl.Options{Lossless: lossless}
					if !lossless {
						o = nil
					}
					if err := jpegxl.Encode(&buf, tc.m, o); err != nil {
						t.Fatalf("Encode: %v", err)
					}
					data := buf.Bytes()
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					if len(p.frames) != 2 {
						t.Fatalf("%d frames", len(p.frames))
					}
					a, b := &p.frames[0].Header, &p.frames[1].Header
					if a.Type != jxl.ReferenceOnly || !a.SaveBeforeColorTransform || a.SaveAsReference != 3 || a.IsLast ||
						b.Type != jxl.RegularFrame || !b.IsLast || b.Flags&jxl.FlagPatches == 0 {
						t.Fatalf("frames %+v %+v", a, b)
					}
					if lossless {
						want, bits, _ := jxlImageWant(tc.m)
						bb := tc.m.Bounds()
						checkJXLEncoded(t, data, want, bb.Dx(), bb.Dy(), bits)
						checkJPEGXLDecode(t, data, p.headers, 0)
						return
					}
					if a.Encoding != jxl.Modular || a.ColorTransform != jxl.ColorTransformXYB || b.Encoding != jxl.VarDCT {
						t.Fatalf("encodings %d/%d and %d", a.Encoding, a.ColorTransform, b.Encoding)
					}
					if _, _, err := checkJXLInfo(t, data); err != nil {
						t.Fatal(err)
					}
					checkJPEGXLDecode(t, data, p.headers, jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample))
				})
			}
		})
	}
}

// repeatedNRGBA returns an image of two copies of a gw × gh rectangle of
// fg on a background of bg.
func repeatedNRGBA(w, h int, bg, fg color.NRGBA, gw, gh, x0, y0, x1, y1 int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, bg)
		}
	}
	fill := func(x, y int) {
		for yy := y; yy < y+gh; yy++ {
			for xx := x; xx < x+gw; xx++ {
				m.SetNRGBA(xx, yy, fg)
			}
		}
	}
	fill(x0, y0)
	fill(x1, y1)
	return m
}

// repeatedGray returns an image of two copies of a gw × gh rectangle of
// fg on a background of bg.
func repeatedGray(w, h int, bg, fg uint8, gw, gh, x0, y0, x1, y1 int) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = bg
	}
	for _, o := range []image.Point{{x0, y0}, {x1, y1}} {
		for y := o.Y; y < o.Y+gh; y++ {
			for x := o.X; x < o.X+gw; x++ {
				m.SetGray(x, y, color.Gray{fg})
			}
		}
	}
	return m
}

// TestJPEGXLEncodeMetadata encodes a colour image and a greyscale one
// losslessly with the ICC profiles that djxl writes for Display P3 and
// for greyscale sRGB, Exif and XMP. jxlinfo must list the boxes as the
// Go packages read them, djxl must read the profile given and decode the
// samples encoded, and jpegxl.DecodeAll must return the metadata given.
func TestJPEGXLEncodeMetadata(t *testing.T) {
	profiles := jpegxlProfiles(t)
	exif := []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)
	for name, m := range map[string]image.Image{
		"display-p3": imagetest.Corpus()[1].Image, // photo-rgba
		"gray":       imagetest.Corpus()[3].Image, // photo-gray
	} {
		t.Run(name, func(t *testing.T) {
			o := &jpegxl.Options{Lossless: true, ICCProfile: profiles[name], Exif: exif, XMP: xmp}
			var buf bytes.Buffer
			if err := jpegxl.Encode(&buf, m, o); err != nil {
				t.Fatal(err)
			}
			want, bits, _ := jxlImageWant(m)
			b := m.Bounds()
			// checkJXLEncoded checks with checkJXLInfo that djxl reads the
			// profile embedded in the codestream.
			checkJXLEncoded(t, buf.Bytes(), want, b.Dx(), b.Dy(), bits)
			p, err := parseJXL(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if p.kind != jxlcontainer.Boxed || len(p.boxes) != 2 || p.boxes[0].Type != jxlcontainer.TypeExif || p.boxes[1].Type != jxlcontainer.TypeXML {
				t.Errorf("file of kind %v with boxes %v", p.kind, p.boxes)
			}
			a, err := jpegxl.DecodeAll(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a.ICCProfile, o.ICCProfile) || !bytes.Equal(a.Exif, exif) || !bytes.Equal(a.XMP, xmp) {
				t.Errorf("DecodeAll returned ICC of %d bytes, Exif %q and XMP %q", len(a.ICCProfile), a.Exif, a.XMP)
			}
		})
	}
}

// TestJPEGXLEncodeAllDjxl writes the canvases of each sequence of
// imagetest.Sequences with jpegxl.EncodeAll, as they are, as their 16-bit
// versions and as greyscale frames, losslessly and at the default
// quality, played without end and three times, with a frame of a
// duration of 0 a duration of 1 ms, which EncodeAll rejects. djxl must
// decode every frame of each file, composited to whole frames as it
// does by default, to the frame that jpegxl.DecodeAll returns, exactly
// for a lossless file and within the tolerance of jpegxlLossyTolerance
// with the alpha exactly for a lossy one, and the frames of a lossless
// file must be the canvases. jxlinfo must report the durations and the
// loop count given.
func TestJPEGXLEncodeAllDjxl(t *testing.T) {
	variants := []struct {
		name  string
		frame func(m *image.NRGBA) image.Image
	}{
		{"8-bit", func(m *image.NRGBA) image.Image { return m }},
		{"16-bit", func(m *image.NRGBA) image.Image { return imagetest.Deep(m) }},
		{"gray", func(m *image.NRGBA) image.Image { return toGrayImage(m) }},
	}
	for _, s := range imagetest.Sequences() {
		canvases := s.Canvases()
		for _, v := range variants {
			for _, c := range []struct {
				name  string
				o     *jpegxl.Options
				loops int
			}{
				{"lossless/loop-3", &jpegxl.Options{Lossless: true}, 3},
				{"lossless/loop-forever", &jpegxl.Options{Lossless: true}, 0},
				{"lossy/loop-3", nil, 3},
				{"lossy/loop-forever", nil, 0},
			} {
				t.Run(s.Name+"/"+v.name+"/"+c.name, func(t *testing.T) {
					t.Parallel()
					a := &jpegxl.Animation{LoopCount: c.loops}
					var durations []string
					for i, m := range canvases {
						ms := max(s.Frames[i].DurationMS, 1)
						a.Frames = append(a.Frames, jpegxl.Frame{Image: v.frame(m), Duration: time.Duration(ms) * time.Millisecond})
						durations = append(durations, fmt.Sprintf("%.1f", float64(ms)))
					}
					var buf bytes.Buffer
					if err := jpegxl.EncodeAll(&buf, a, c.o); err != nil {
						t.Fatal(err)
					}
					data := buf.Bytes()
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					got, err := jpegxl.DecodeAll(bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					ref := djxlNPY(t, data)
					if len(got.Frames) != len(a.Frames) || ref.frames != len(a.Frames) {
						t.Fatalf("DecodeAll returned %d frames and djxl %d, want %d", len(got.Frames), ref.frames, len(a.Frames))
					}
					gotDurations, loops := jxlinfoFrames(t, runJXLInfo(t, data))
					if loops != c.loops || got.LoopCount != c.loops {
						t.Errorf("loop count %d, jxlinfo %d, want %d", got.LoopCount, loops, c.loops)
					}
					if !slices.Equal(gotDurations, durations) {
						t.Errorf("jxlinfo durations %q ms, want %q", gotDurations, durations)
					}
					tolerance := int32(0)
					if c.o == nil {
						tolerance = jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample)
					}
					for i, f := range got.Frames {
						t.Run(fmt.Sprintf("frame-%d", i), func(t *testing.T) {
							if f.Duration != a.Frames[i].Duration {
								t.Errorf("duration %v, want %v", f.Duration, a.Frames[i].Duration)
							}
							compareJPEGXL(t, f.Image, p.headers, ref.frame(i), tolerance)
							if c.o == nil {
								return
							}
							want := a.Frames[i].Image
							b := want.Bounds()
							for y := b.Min.Y; y < b.Max.Y; y++ {
								for x := b.Min.X; x < b.Max.X; x++ {
									if w, g := nrgbaOf(want.At(x, y)), nrgbaOf(f.Image.At(x, y)); w != g {
										t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, g, w)
									}
								}
							}
						})
					}
				})
			}
		}
	}
}

// TestJPEGXLEncodeAllRegionsDjxl writes with jpegxl.EncodeAll,
// losslessly and at the default quality, an animation of frames made
// from the first canvas of the first sequence of imagetest.Sequences
// that change nothing, one pixel, only the alpha of a block, and two
// opposite corners, which EncodeAll codes over the pixel at the top
// left, that pixel, that block and the whole image. djxl must decode
// every frame to the frame that jpegxl.DecodeAll returns, exactly for
// the lossless file and within the tolerance of jpegxlLossyTolerance for
// the lossy one.
func TestJPEGXLEncodeAllRegionsDjxl(t *testing.T) {
	base := imagetest.Sequences()[0].Canvases()[0]
	w, h := base.Rect.Dx(), base.Rect.Dy()
	edits := []func(m *image.NRGBA){
		nil,
		nil,
		func(m *image.NRGBA) { m.Pix[m.PixOffset(w/2, h/3)] ^= 0x80 },
		func(m *image.NRGBA) {
			for y := h / 2; y < h/2+3; y++ {
				for x := 1; x < w/4+1; x++ {
					m.Pix[m.PixOffset(x, y)+3] ^= 0x40
				}
			}
		},
		func(m *image.NRGBA) {
			m.Pix[m.PixOffset(0, 0)+1] ^= 1
			m.Pix[m.PixOffset(w-1, h-1)+2] ^= 1
		},
	}
	a := &jpegxl.Animation{}
	for _, edit := range edits {
		m := image.NewNRGBA(base.Rect)
		copy(m.Pix, base.Pix)
		if edit != nil {
			edit(m)
		}
		base = m
		a.Frames = append(a.Frames, jpegxl.Frame{Image: m, Duration: 50 * time.Millisecond})
	}
	for _, o := range []*jpegxl.Options{{Lossless: true}, nil} {
		t.Run(map[bool]string{true: "lossless", false: "lossy"}[o != nil], func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := jpegxl.EncodeAll(&buf, a, o); err != nil {
				t.Fatal(err)
			}
			data := buf.Bytes()
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := jpegxl.DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			ref := djxlNPY(t, data)
			if len(got.Frames) != len(a.Frames) || ref.frames != len(a.Frames) {
				t.Fatalf("DecodeAll returned %d frames and djxl %d, want %d", len(got.Frames), ref.frames, len(a.Frames))
			}
			tolerance := int32(0)
			if o == nil {
				tolerance = jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample)
			}
			for i, f := range got.Frames {
				t.Run(fmt.Sprintf("frame-%d", i), func(t *testing.T) {
					compareJPEGXL(t, f.Image, p.headers, ref.frame(i), tolerance)
				})
			}
		})
	}
}

// nrgbaOf returns c in 16 bits with its colour not multiplied by alpha:
// as it is held for a color.NRGBA or color.NRGBA64, the colour of
// transparent pixels included, and as color.NRGBA64Model converts it
// otherwise.
func nrgbaOf(c color.Color) color.NRGBA64 {
	switch c := c.(type) {
	case color.NRGBA:
		return color.NRGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
	case color.NRGBA64:
		return c
	}
	return color.NRGBA64Model.Convert(c).(color.NRGBA64)
}
