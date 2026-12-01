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
	"image/png"
	"path/filepath"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
)

// jxlModularOptions are the options of cjxl that make it write a lossless
// Modular frame without transforms, which jxl.DecodeModular decodes:
// no reversible colour transform, no palettes of colours or of the values
// of a channel, and no patches, in groups of 1024 × 1024 so that the
// corpus images take one.
var jxlModularOptions = []string{
	"-d", "0", "-m", "1", "-C", "0", "--modular_palette_colors=0", "-X", "0", "-Y", "0",
	"--patches=0", "-g", "3",
}

// jxlModularCases vary how cjxl codes the channels: each predictor, the
// mixtures of predictors that it chooses between per tree, the
// properties of earlier channels, no MA tree, and its efforts. Efforts 1
// and 2 are left out: libjxl's fast lossless encoder, which they use,
// always writes a colour transform and groups of 256 × 256.
var jxlModularCases = func() []struct {
	name string
	opts []string
} {
	cases := []struct {
		name string
		opts []string
	}{
		{"default", nil},
		{"mixed-gradient-weighted", []string{"-P", "14"}},
		{"mixed-all", []string{"-P", "15"}},
		{"previous-channels", []string{"-E", "3"}},
		{"no-tree", []string{"-I", "0"}},
		{"effort-3", []string{"-e", "3"}},
		{"effort-9", []string{"-e", "9"}},
	}
	for p := range 14 {
		cases = append(cases, struct {
			name string
			opts []string
		}{fmt.Sprintf("predictor-%d", p), []string{"-P", fmt.Sprint(p)}})
	}
	return cases
}()

// jxlModularInput returns the PNG file that cjxl encodes for m: a
// greyscale image as 8-bit greyscale, and any other as writeInputPNG
// writes it, or with 16-bit samples, each 8-bit one scaled and given
// low bits that vary, when deep is set.
func jxlModularInput(tb testing.TB, m image.Image, deep bool) []byte {
	tb.Helper()
	b := m.Bounds()
	var out image.Image
	switch {
	case deep:
		d := image.NewNRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
		for y := range b.Dy() {
			for x := range b.Dx() {
				c := color.NRGBA64Model.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
				low := uint16(x*31 + y*17)
				c.R |= low & 0xff
				c.G ^= low >> 1 & 0xff
				c.B |= low >> 2 & 0x7f
				if c.A != 0xffff {
					c.A ^= low & 0x3f
				}
				d.SetNRGBA64(x, y, c)
			}
		}
		out = d
	default:
		if _, ok := m.(*image.Gray); ok {
			g := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
			for y := range b.Dy() {
				for x := range b.Dx() {
					g.Set(x, y, m.At(b.Min.X+x, b.Min.Y+y))
				}
			}
			out = g
			break
		}
		return inputPNG(tb, m)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// jxlModularWant returns the channels that a lossless frame of the PNG
// file in holds: grey or red, green and blue, and alpha if the headers
// have an alpha channel, as image/png decodes them, unpremultiplied, at
// the bit depth of the file.
func jxlModularWant(tb testing.TB, in []byte, gray, alpha bool) [][]int32 {
	tb.Helper()
	m, err := png.Decode(bytes.NewReader(in))
	if err != nil {
		tb.Fatal(err)
	}
	// The samples are read as image/png stores them, so that the colour
	// of a transparent pixel, which converting it would lose, is kept.
	b := m.Bounds()
	n := 3
	if gray {
		n = 1
	}
	if alpha {
		n++
	}
	want := make([][]int32, n)
	add := func(s ...int32) {
		if gray {
			s = append(s[:1], s[3:]...)
		}
		if !alpha {
			s = s[:len(s)-1]
		}
		for i, v := range s {
			want[i] = append(want[i], v)
		}
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			switch m := m.(type) {
			case *image.Gray:
				v := int32(m.GrayAt(x, y).Y)
				add(v, v, v, 255)
			case *image.RGBA:
				// image/png decodes an opaque RGB file as RGBA.
				c := m.RGBAAt(x, y)
				add(int32(c.R), int32(c.G), int32(c.B), int32(c.A))
			case *image.NRGBA:
				c := m.NRGBAAt(x, y)
				add(int32(c.R), int32(c.G), int32(c.B), int32(c.A))
			case *image.RGBA64:
				c := m.RGBA64At(x, y)
				add(int32(c.R), int32(c.G), int32(c.B), int32(c.A))
			case *image.NRGBA64:
				c := m.NRGBA64At(x, y)
				add(int32(c.R), int32(c.G), int32(c.B), int32(c.A))
			default:
				tb.Fatalf("PNG file decoded as %T", m)
			}
		}
	}
	return want
}

// TestJXLModularCjxl decodes the lossless Modular frames that cjxl writes
// without transforms from the corpus images, in 8 and 16 bits, with
// jxl.DecodeModular: their channels must be the samples given to cjxl.
func TestJXLModularCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx() > 1024 || b.Dy() > 1024 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			_, gray := c.Image.(*image.Gray)
			for _, deep := range []bool{false, true} {
				if deep && gray {
					continue
				}
				in := jxlModularInput(t, c.Image, deep)
				for _, mc := range jxlModularCases {
					name := mc.name
					if deep {
						name += "-16"
					}
					t.Run(name, func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), in, append(append([]string{}, jxlModularOptions...), mc.opts...)...)
						checkJXLModular(t, data, in, gray)
					})
				}
			}
		})
	}
}

// checkJXLModular decodes the single frame of data and compares its
// channels with the samples of the PNG file in.
func checkJXLModular(t *testing.T, data, in []byte, gray bool) {
	t.Helper()
	compareJXLModular(t, data, in, gray, false)
}

// checkJXLModularClamped compares as checkJXLModular does, with each
// sample clamped to the range of the bit depth, as a decoder writes it
// to a file.
func checkJXLModularClamped(t *testing.T, data, in []byte, gray bool) {
	t.Helper()
	compareJXLModular(t, data, in, gray, true)
}

func compareJXLModular(t *testing.T, data, in []byte, gray, clamp bool) {
	t.Helper()
	p, err := parseJXL(data)
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	if len(p.frames) != 1 {
		t.Fatalf("%d frames", len(p.frames))
	}
	alpha := false
	for _, e := range p.headers.Metadata.ExtraChannels {
		if e.Type != jxl.Alpha {
			t.Fatalf("extra channel of type %v", e.Type)
		}
		alpha = true
	}
	if g := p.headers.Metadata.Color.ColorSpace == jxl.Gray; g != gray {
		t.Fatalf("greyscale %v, want %v", g, gray)
	}
	chans, err := jxl.DecodeModular(p.codestream, p.headers, p.frames[0])
	if err != nil {
		t.Fatalf("DecodeModular: %v", err)
	}
	want := jxlModularWant(t, in, gray, alpha)
	if len(chans) != len(want) {
		t.Fatalf("%d channels, want %d", len(chans), len(want))
	}
	s := p.headers.Size
	for i, ch := range chans {
		if ch.Width != int(s.Width) || ch.Height != int(s.Height) || ch.HShift != 0 || ch.VShift != 0 {
			t.Fatalf("channel %d of %d×%d shifted by %d, %d, want %v", i, ch.Width, ch.Height, ch.HShift, ch.VShift, s)
		}
		top := int32(1)<<p.headers.Metadata.BitDepth.BitsPerSample - 1
		for j, v := range ch.Pix {
			if clamp {
				v = min(max(v, 0), top)
			}
			if v != want[i][j] {
				t.Fatalf("channel %d: sample %d at (%d, %d), want %d", i, v, j%ch.Width, j/ch.Width, want[i][j])
			}
		}
	}
}

// jxlTransformCase is a way for cjxl to write a lossless Modular frame
// with transforms. An RCT applies to colour images only, and is checked
// on the 8-bit images of at most 128 × 128 pixels, to bound the number of
// files that 41 of them take.
type jxlTransformCase struct {
	name string
	opts []string
	rct  bool
}

// jxlTransformCases have cjxl write lossless Modular frames with
// transforms, in groups of 1024 × 1024 so that the corpus images take
// one: each of the 41 RCTs with no palette; a palette of every channel,
// or of every channel but alpha, and palettes of single channels, with
// no RCT; the transforms that cjxl chooses itself at efforts 3, 7 and 9;
// and squeeze. libjxl's encoder applies palettes of a group, as -Y
// asks, only to frames of several groups.
var jxlTransformCases = func() []jxlTransformCase {
	noPalette := []string{"--modular_palette_colors=0", "-X", "0", "-Y", "0"}
	cases := []jxlTransformCase{
		{"palette", []string{"-C", "0", "--modular_palette_colors=70000", "-X", "0"}, false},
		{"channel-palettes", []string{"-C", "0", "--modular_palette_colors=0", "-X", "100"}, false},
		{"default", nil, false},
		{"effort-3", []string{"-e", "3"}, false},
		{"effort-9", []string{"-e", "9"}, false},
		{"squeeze", []string{"-R", "1"}, false},
		{"squeeze-no-rct", append([]string{"-R", "1", "-C", "0"}, noPalette...), false},
	}
	for k := 1; k < 42; k++ {
		cases = append(cases, jxlTransformCase{fmt.Sprintf("rct-%d", k), append([]string{"-C", fmt.Sprint(k)}, noPalette...), true})
	}
	return cases
}()

// TestJXLModularTransformsCjxl decodes the lossless Modular frames with
// transforms that cjxl writes from the corpus images, in 8 and 16 bits,
// with jxl.DecodeModular: their channels must be the samples given to
// cjxl.
func TestJXLModularTransformsCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx() > 1024 || b.Dy() > 1024 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			_, gray := c.Image.(*image.Gray)
			for _, deep := range []bool{false, true} {
				if deep && gray {
					continue
				}
				in := jxlModularInput(t, c.Image, deep)
				for _, tc := range jxlTransformCases {
					if tc.rct && (gray || deep || b.Dx()*b.Dy() > 128*128) {
						continue
					}
					name := tc.name
					if deep {
						name += "-16"
					}
					t.Run(name, func(t *testing.T) {
						opts := append([]string{"-d", "0", "-m", "1", "--patches=0", "-g", "3"}, tc.opts...)
						data := cjxlEncode(t, t.TempDir(), in, opts...)
						checkJXLModular(t, data, in, gray)
					})
				}
			}
		})
	}
}

// TestJXLModularLossyPaletteCjxl decodes the frames that cjxl writes with
// a lossy palette, of delta entries added to a prediction, from the
// corpus images, in 8 and 16 bits: the channels of jxl.DecodeModular,
// clamped to the range of the bit depth, must be the samples that djxl
// decodes.
func TestJXLModularLossyPaletteCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx() > 1024 || b.Dy() > 1024 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			_, gray := c.Image.(*image.Gray)
			for _, deep := range []bool{false, true} {
				if deep && gray {
					continue
				}
				in := jxlModularInput(t, c.Image, deep)
				for _, colors := range []string{"0", "1024"} {
					name := "colors-" + colors
					if deep {
						name += "-16"
					}
					t.Run(name, func(t *testing.T) {
						data := cjxlEncode(t, t.TempDir(), in, "-d", "0", "-m", "1", "--patches=0", "-g", "3",
							"--modular_lossy_palette", "--modular_palette_colors="+colors)
						checkJXLModularClamped(t, data, djxlDecodePNG(t, data), gray)
					})
				}
			}
		})
	}
}

// djxlDecodePNG decodes data with djxl to a PNG file of the bit depth of
// the image.
func djxlDecodePNG(tb testing.TB, data []byte) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	djxl.run(tb, dir, "--quiet", "in.jxl", "out.png")
	return readFile(tb, filepath.Join(dir, "out.png"))
}
