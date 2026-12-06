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
	"image"
	"image/color"
	"testing"
)

// TestEncodePatchesLossless checks that repeated rectangles are stored
// once and drawn back, and that Decode returns the samples exactly, for
// colour, grey, alpha and both bit depths.
func TestEncodePatchesLossless(t *testing.T) {
	cases := []struct {
		name string
		m    image.Image
	}{
		{"nrgba", twoNRGBA(48, 32, color.NRGBA{255, 255, 255, 255}, color.NRGBA{200, 10, 20, 255}, 4, 4, 2, 2, 30, 18)},
		{"gray", twoGray(48, 32, 220, 20, 4, 4, 2, 3, 28, 16)},
		{"gray16", twoGray16(48, 32, 0x0100, 0x8040, 4, 4, 2, 2, 30, 10)},
		{"nrgba64", twoNRGBA64(48, 32, color.NRGBA64{0xffff, 0xffff, 0xffff, 0xffff}, color.NRGBA64{0x1234, 0x2345, 0x3456, 0xffff}, 4, 4, 2, 2, 24, 12)},
		{"alpha", twoNRGBA(48, 32, color.NRGBA{240, 240, 240, 255}, color.NRGBA{10, 20, 30, 100}, 5, 3, 3, 4, 20, 14)},
		{"alpha16", twoNRGBA64(40, 28, color.NRGBA64{0x8000, 0x8000, 0x8000, 0xffff}, color.NRGBA64{0x0102, 0x0304, 0x0506, 0x8001}, 3, 3, 2, 2, 18, 8)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, e := encodeStill(t, tc.m, false)
			p := mustParse(t, data)
			if len(p.frames) != 2 {
				t.Fatalf("%d frames", len(p.frames))
			}
			checkStill(t, e, tc.m)
			again, _ := encodeStill(t, tc.m, false)
			if !bytes.Equal(data, again) {
				t.Fatal("encoding twice differed")
			}
		})
	}
}

// TestEncodePatchesReferenceOrder checks that the first patch in the
// reference frame is the uppermost repeated rectangle, at its origin,
// and that a later one is packed beside it.
func TestEncodePatchesReferenceOrder(t *testing.T) {
	m := solidNRGBA(48, 36, color.NRGBA{255, 255, 255, 255})
	fillNRGBA(m, 4, 2, 4, 4, color.NRGBA{200, 0, 0, 255})
	fillNRGBA(m, 30, 2, 4, 4, color.NRGBA{200, 0, 0, 255})
	fillNRGBA(m, 4, 20, 4, 4, color.NRGBA{0, 0, 180, 255})
	fillNRGBA(m, 30, 20, 4, 4, color.NRGBA{0, 0, 180, 255})
	data, e := encodeStill(t, m, false)
	checkStill(t, e, m)
	p := mustParse(t, data)
	ref := &p.frames[0].Header
	if ref.Width != 8 || ref.Height != 4 {
		t.Fatalf("reference %d×%d, want 8×4", ref.Width, ref.Height)
	}
	chans, err := DecodeModular(p.codestream, p.headers, p.frames[0])
	if err != nil {
		t.Fatal(err)
	}
	// Red 200 on white 255, then blue 180 on white, each less the
	// surround, in the order the rows were packed.
	if chans[0].Pix[0] != 200-255 || chans[1].Pix[0] != -255 || chans[2].Pix[0] != -255 {
		t.Fatalf("origin residual %d,%d,%d", chans[0].Pix[0], chans[1].Pix[0], chans[2].Pix[0])
	}
	if chans[0].Pix[4] != -255 || chans[2].Pix[4] != 180-255 {
		t.Fatalf("second patch residual %d,%d,%d", chans[0].Pix[4], chans[1].Pix[4], chans[2].Pix[4])
	}
}

// TestEncodePatchesShape checks the fixed bounds of a component: 32 pixels
// on a side is kept, 33 is background, a one-pixel gap keeps two copies
// apart, diagonally touching colours are one component, and a rectangle
// that would overlap one already kept is not a second patch.
func TestEncodePatchesShape(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	red := color.NRGBA{180, 0, 0, 255}
	blue := color.NRGBA{0, 0, 160, 255}

	t.Run("32", func(t *testing.T) {
		m := solidNRGBA(90, 50, white)
		fillNRGBA(m, 1, 1, 32, 32, red)
		fillNRGBA(m, 40, 1, 32, 32, red)
		data, e := encodeStill(t, m, false)
		checkStill(t, e, m)
		p := mustParse(t, data)
		if len(p.frames) != 2 || p.frames[0].Header.Width != 32 || p.frames[0].Header.Height != 32 {
			t.Fatalf("%d frames, reference %d×%d", len(p.frames), p.frames[0].Header.Width, p.frames[0].Header.Height)
		}
	})
	t.Run("33", func(t *testing.T) {
		m := solidNRGBA(90, 50, white)
		fillNRGBA(m, 1, 1, 33, 33, red)
		fillNRGBA(m, 40, 1, 33, 33, red)
		data, e := encodeStill(t, m, false)
		checkStill(t, e, m)
		if len(mustParse(t, data).frames) != 1 {
			t.Fatal("a 33-pixel run was coded as a patch")
		}
	})
	t.Run("gap", func(t *testing.T) {
		// Facing pixels are two apart, so the copies are not one component.
		m := solidNRGBA(40, 16, white)
		fillNRGBA(m, 2, 2, 4, 4, red)
		fillNRGBA(m, 7, 2, 4, 4, red)
		data, _ := encodeStill(t, m, false)
		ref := mustParse(t, data).frames[0].Header
		if ref.Width != 4 || ref.Height != 4 {
			t.Fatalf("reference %d×%d, want one 4×4", ref.Width, ref.Height)
		}
	})
	t.Run("diagonal", func(t *testing.T) {
		m := solidNRGBA(40, 16, white)
		for _, o := range []image.Point{{2, 2}, {20, 2}} {
			m.SetNRGBA(o.X, o.Y, red)
			m.SetNRGBA(o.X+1, o.Y, red)
			m.SetNRGBA(o.X+2, o.Y+1, blue)
			m.SetNRGBA(o.X+3, o.Y+1, blue)
		}
		data, e := encodeStill(t, m, false)
		checkStill(t, e, m)
		ref := mustParse(t, data).frames[0].Header
		if ref.Width != 4 || ref.Height != 2 {
			t.Fatalf("reference %d×%d, want the merged 4×2", ref.Width, ref.Height)
		}
	})
	t.Run("overlap", func(t *testing.T) {
		// Taller than maxPatchDim, so the surround is one large run and
		// not part of the component. A smaller image would join it.
		m := solidNRGBA(48, 40, white)
		for _, o := range []image.Point{{1, 1}, {12, 1}} {
			for x := range 5 {
				m.SetNRGBA(o.X+x, o.Y, red)
			}
			for y := range 5 {
				m.SetNRGBA(o.X, o.Y+y, red)
			}
			fillNRGBA(m, o.X+3, o.Y+3, 2, 2, blue)
		}
		data, e := encodeStill(t, m, false)
		checkStill(t, e, m)
		ref := mustParse(t, data).frames[0].Header
		if ref.Width != 5 || ref.Height != 5 {
			t.Fatalf("reference %d×%d, want only the 5×5", ref.Width, ref.Height)
		}
	})
}

// TestEncodePatchesGroups checks a displayed frame of more than one group.
func TestEncodePatchesGroups(t *testing.T) {
	m := twoNRGBA(320, 40, color.NRGBA{255, 255, 255, 255}, color.NRGBA{20, 30, 40, 255}, 4, 4, 2, 8, 280, 8)
	data, e := encodeStill(t, m, false)
	checkStill(t, e, m)
	p := mustParse(t, data)
	if len(p.frames) != 2 || p.frames[1].Dimensions.NumGroups() < 2 {
		t.Fatalf("%d frames, %d groups", len(p.frames), p.frames[1].Dimensions.NumGroups())
	}
}

// TestEncodePatchesLossy checks the reference frame of a lossy image and
// that the flat glyphs survive at the default quality, with alpha exact.
func TestEncodePatchesLossy(t *testing.T) {
	cases := []struct {
		name string
		m    image.Image
	}{
		{"nrgba", twoNRGBA(48, 32, color.NRGBA{255, 255, 255, 255}, color.NRGBA{200, 10, 20, 255}, 4, 4, 2, 2, 30, 18)},
		{"gray", twoGray(48, 32, 220, 20, 4, 4, 2, 3, 28, 16)},
		{"alpha", twoNRGBA(48, 32, color.NRGBA{240, 240, 240, 255}, color.NRGBA{10, 20, 30, 100}, 5, 3, 3, 4, 20, 14)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, e := encodeStill(t, tc.m, true)
			p := mustParse(t, data)
			if len(p.frames) != 2 {
				t.Fatalf("%d frames", len(p.frames))
			}
			a, b := &p.frames[0].Header, &p.frames[1].Header
			if a.Encoding != Modular || a.ColorTransform != ColorTransformXYB || !a.SaveBeforeColorTransform || a.SaveAsReference != patchReferenceSlot {
				t.Fatalf("reference %+v", a)
			}
			if b.Encoding != VarDCT || b.Flags&FlagPatches == 0 || !b.IsLast {
				t.Fatalf("displayed encoding %d flags %#x last %v", b.Encoding, b.Flags, b.IsLast)
			}
			psnr := checkLossyStill(t, e, tc.m)
			if psnr < 40 {
				t.Errorf("PSNR %.2f dB, want at least 40", psnr)
			}
			again, _ := encodeStill(t, tc.m, true)
			if !bytes.Equal(data, again) {
				t.Fatal("encoding twice differed")
			}
		})
	}
}

// TestEncodePatchesUnchanged checks that an image with nothing repeated
// is the codestream the encoder wrote before patches.
func TestEncodePatchesUnchanged(t *testing.T) {
	solid := image.NewGray(image.Rect(0, 0, 64, 40))
	for i := range solid.Pix {
		solid.Pix[i] = 40
	}
	grad := image.NewGray(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			grad.Pix[y*grad.Stride+x] = uint8(x)
		}
	}
	for name, m := range map[string]image.Image{"solid": solid, "gradient": grad} {
		t.Run(name, func(t *testing.T) {
			h, chans, err := fromImage(m, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := EncodeImageCodestream(m, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := EncodeModular(h, chans, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("lossless codestream %d bytes, modular %d", len(got), len(want))
			}
			got, _, err = EncodeLossyImageCodestream(m, nil)
			if err != nil {
				t.Fatal(err)
			}
			h, chans, err = fromImage(m, nil)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err = encodeXYBFrames(h, []uint32{0}, wholeFrame(chans, h.Size), DefaultQuality)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("lossy codestream %d bytes, xyb %d", len(got), len(want))
			}
		})
	}
}

// TestEncodeAnimationSkipsPatches checks that an animation of repeated
// frames is coded without a reference frame and without patches.
func TestEncodeAnimationSkipsPatches(t *testing.T) {
	m := twoNRGBA(48, 32, color.NRGBA{255, 255, 255, 255}, color.NRGBA{200, 10, 20, 255}, 4, 4, 2, 2, 30, 18)
	for _, lossless := range []bool{true, false} {
		cs, _, err := EncodeAnimationCodestream([]image.Image{m, m}, []uint32{40, 40}, &AnimationOptions{Lossless: lossless, Quality: DefaultQuality})
		if err != nil {
			t.Fatal(err)
		}
		p := mustParse(t, cs)
		for i, f := range p.frames {
			if f.Header.Type == ReferenceOnly || f.Header.Flags&FlagPatches != 0 {
				t.Errorf("frame %d type %d flags %#x, lossless %v", i, f.Header.Type, f.Header.Flags, lossless)
			}
		}
	}
}

// encodeStill encodes m and decodes the file.
func encodeStill(t *testing.T, m image.Image, lossy bool) ([]byte, *encodedImage) {
	t.Helper()
	var buf bytes.Buffer
	var err error
	if lossy {
		err = EncodeLossyImage(&buf, m, nil)
	} else {
		err = EncodeImage(&buf, m, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Clone(buf.Bytes()), decodeFile(t, buf.Bytes())
}

// mustParse parses a file the encoder wrote.
func mustParse(t *testing.T, data []byte) *parsedFile {
	t.Helper()
	p, err := parseFile(data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// checkStill checks that e decodes to the samples EncodeImage documents
// for m.
func checkStill(t *testing.T, e *encodedImage, m image.Image) {
	t.Helper()
	b := m.Bounds()
	straight := straightAlpha(m.ColorModel())
	want := wantImage(m, straight)
	gray, alpha, deep := true, false, false
	for i := range want[0] {
		gray = gray && want[0][i] == want[1][i] && want[1][i] == want[2][i]
		alpha = alpha || want[3][i] != 0xffff
		for _, s := range want {
			deep = deep || s[i]%257 != 0
		}
	}
	bits, level := uint32(8), 5
	if deep {
		bits, level = 16, 10
	}
	e.check(t, want, b.Dx(), b.Dy(), gray, alpha, alpha && !straight, bits, level)
}

// checkLossyStill checks the lossy image e against m and returns the PSNR
// of its colour.
func checkLossyStill(t *testing.T, e *encodedImage, m image.Image) float64 {
	t.Helper()
	b := m.Bounds()
	straight := straightAlpha(m.ColorModel())
	want := wantImage(m, straight)
	gray, alpha, deep := true, false, false
	for i := range want[0] {
		gray = gray && want[0][i] == want[1][i] && want[1][i] == want[2][i]
		alpha = alpha || want[3][i] != 0xffff
		for _, s := range want {
			deep = deep || s[i]%257 != 0
		}
	}
	bits, level := uint32(8), 5
	if deep {
		bits = 16
		if alpha {
			level = 10
		}
	}
	return e.checkLossy(t, want, b.Dx(), b.Dy(), gray, alpha, alpha && !straight, bits, level)
}

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	fillNRGBA(m, 0, 0, w, h, c)
	return m
}

func fillNRGBA(m *image.NRGBA, x, y, w, h int, c color.NRGBA) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			m.SetNRGBA(xx, yy, c)
		}
	}
}

func twoNRGBA(w, h int, bg, fg color.NRGBA, gw, gh, x0, y0, x1, y1 int) *image.NRGBA {
	m := solidNRGBA(w, h, bg)
	fillNRGBA(m, x0, y0, gw, gh, fg)
	fillNRGBA(m, x1, y1, gw, gh, fg)
	return m
}

func twoGray(w, h int, bg, fg uint8, gw, gh, x0, y0, x1, y1 int) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = bg
	}
	fill := func(x, y int) {
		for yy := y; yy < y+gh; yy++ {
			for xx := x; xx < x+gw; xx++ {
				m.SetGray(xx, yy, color.Gray{fg})
			}
		}
	}
	fill(x0, y0)
	fill(x1, y1)
	return m
}

func twoGray16(w, h int, bg, fg uint16, gw, gh, x0, y0, x1, y1 int) *image.Gray16 {
	m := image.NewGray16(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 2 {
		m.Pix[i] = uint8(bg >> 8)
		m.Pix[i+1] = uint8(bg)
	}
	fill := func(x, y int) {
		for yy := y; yy < y+gh; yy++ {
			for xx := x; xx < x+gw; xx++ {
				m.SetGray16(xx, yy, color.Gray16{fg})
			}
		}
	}
	fill(x0, y0)
	fill(x1, y1)
	return m
}

func twoNRGBA64(w, h int, bg, fg color.NRGBA64, gw, gh, x0, y0, x1, y1 int) *image.NRGBA64 {
	m := image.NewNRGBA64(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA64(x, y, bg)
		}
	}
	fill := func(x, y int) {
		for yy := y; yy < y+gh; yy++ {
			for xx := x; xx < x+gw; xx++ {
				m.SetNRGBA64(xx, yy, fg)
			}
		}
	}
	fill(x0, y0)
	fill(x1, y1)
	return m
}
