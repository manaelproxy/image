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
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// jxlEncodeFile returns the file of the codestream that jxl.EncodeModular
// writes for the channels chans of an image of headers h with the
// options opts: the bare codestream at level 5, and a container with a
// 'jxll' box otherwise, as cjxl writes a file of level 10.
func jxlEncodeFile(t *testing.T, h *jxl.Headers, chans []jxl.Channel, opts *jxl.ModularOptions) []byte {
	t.Helper()
	codestream, level, err := jxl.EncodeModular(h, chans, opts)
	if err != nil {
		t.Fatalf("EncodeModular: %v", err)
	}
	if level == 5 {
		return codestream
	}
	var buf bytes.Buffer
	if err := jxlcontainer.Write(&buf, codestream, &jxlcontainer.WriteOptions{Level: level}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jxlEncodeHeaders returns the headers of an sRGB or greyscale image of
// the given size and bit depth, with an alpha channel if alpha is set,
// and then the extra channels extra, for jxl.EncodeModular.
func jxlEncodeHeaders(width, height int, bits uint32, gray, alpha bool, extra ...jxl.ExtraChannelInfo) *jxl.Headers {
	h := &jxl.Headers{Size: jxl.Dimensions{Width: uint32(width), Height: uint32(height)}}
	m := &h.Metadata
	m.Orientation = 1
	m.BitDepth.BitsPerSample = bits
	m.Color = jxl.ColorEncoding{ColorSpace: jxl.RGB, WhitePoint: jxl.D65, Primaries: jxl.SRGBPrimaries, TransferFunction: jxl.SRGB, RenderingIntent: jxl.Relative}
	m.ToneMapping = jxl.ToneMapping{IntensityTarget: 255}
	if gray {
		m.Color.ColorSpace = jxl.Gray
	}
	if alpha {
		m.ExtraChannels = []jxl.ExtraChannelInfo{{
			Type:       jxl.Alpha,
			BitDepth:   jxl.BitDepth{BitsPerSample: bits},
			CFAChannel: 1,
		}}
	}
	m.ExtraChannels = append(m.ExtraChannels, extra...)
	return h
}

// checkJXLEncoded checks the file data that jxl.EncodeModular wrote for
// the colour channels and alpha want, of samples of the given bits, of an
// image of the given size: jxlinfo must read it as the Go packages read
// it, and djxl must decode the samples encoded.
func checkJXLEncoded(t *testing.T, data []byte, want [][]int32, width, height int, bits uint32) {
	t.Helper()
	if _, _, err := checkJXLInfo(t, data); err != nil {
		t.Fatal(err)
	}
	npy := djxlNPY(t, data)
	if npy.width != width || npy.height != height {
		t.Fatalf("djxl decodes %d×%d", npy.width, npy.height)
	}
	// djxl writes greyscale as one channel, and RGB as three, and then
	// alpha.
	if npy.channels != len(want) {
		t.Fatalf("djxl decodes %d channels, want %d", npy.channels, len(want))
	}
	for i, pix := range want {
		for j, v := range pix {
			if got := jxlToInt(npy.pix[j*npy.channels+i], bits); got != v {
				t.Fatalf("channel %d: djxl decodes %d at (%d, %d), want %d", i, got, j%width, j/width, v)
			}
		}
	}
}

// TestJXLModularEncodeDjxl encodes the corpus images with
// jxl.EncodeModular, in 8 bits and, from the smaller images, in 16 bits,
// as the PNG files that the decoder's tests give cjxl hold them, and
// checks the files with checkJXLEncoded.
func TestJXLModularEncodeDjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		_, gray := c.Image.(*image.Gray)
		alpha := !gray && !imagetest.Opaque(c.Image)
		for _, deep := range []bool{false, true} {
			if deep && (gray || b.Dx()*b.Dy() > 256*256) {
				continue
			}
			bits := uint32(8)
			if deep {
				bits = 16
			}
			t.Run(fmt.Sprintf("%s/%d", c.Name, bits), func(t *testing.T) {
				want := jxlModularWant(t, jxlModularInput(t, c.Image, deep), gray, alpha)
				h := jxlEncodeHeaders(b.Dx(), b.Dy(), bits, gray, alpha)
				chans := make([]jxl.Channel, len(want))
				for i, pix := range want {
					chans[i] = jxl.Channel{Width: b.Dx(), Height: b.Dy(), Pix: pix}
				}
				checkJXLEncoded(t, jxlEncodeFile(t, h, chans, nil), want, b.Dx(), b.Dy(), bits)
			})
		}
	}
}

// TestJXLModularEncodeGroupsDjxl encodes images of odd dimensions that
// span several groups, with jxl.EncodeModular in groups of each size:
// jxlLargeImage, of several LF groups in groups of 128 and 256, with
// alpha and a depth channel subsampled by 8, which the LF groups code,
// and a part of it in 16 bits. jxlinfo must read each file as the Go
// packages read it, jxl.Decode must decode the colour and alpha samples
// encoded, and djxl every channel as jxl.Decode does, the depth channel
// upsampled.
func TestJXLModularEncodeGroupsDjxl(t *testing.T) {
	large := jxlLargeImage(t).(*image.NRGBA)
	b := large.Rect
	for y := range b.Dy() {
		for x := range b.Dx() {
			large.Pix[large.PixOffset(x, y)+3] = uint8(255 - (x*3+y*5)%97)
		}
	}
	part := large.SubImage(image.Rect(1, 2, 1+515, 2+1031))
	depth := jxl.ExtraChannelInfo{Type: jxl.Depth, DimShift: 3, CFAChannel: 1}
	cases := []struct {
		name  string
		m     image.Image
		deep  bool
		extra []jxl.ExtraChannelInfo
	}{
		{"large-2049x1187", large, false, []jxl.ExtraChannelInfo{depth}},
		{"part-515x1031", part, true, nil},
	}
	for _, c := range cases {
		b := c.m.Bounds()
		for _, dim := range []int{128, 256, 512, 1024} {
			t.Run(fmt.Sprintf("%s/%d", c.name, dim), func(t *testing.T) {
				t.Parallel()
				bits := uint32(8)
				if c.deep {
					bits = 16
				}
				want := jxlModularWant(t, jxlModularInput(t, c.m, c.deep), false, true)
				var extra []jxl.ExtraChannelInfo
				chans := make([]jxl.Channel, len(want))
				for i, pix := range want {
					chans[i] = jxl.Channel{Width: b.Dx(), Height: b.Dy(), Pix: pix}
				}
				for _, e := range c.extra {
					e.BitDepth.BitsPerSample = bits
					extra = append(extra, e)
					s := 1 << e.DimShift
					d := jxl.Channel{Width: (b.Dx() + s - 1) / s, Height: (b.Dy() + s - 1) / s}
					d.Pix = make([]int32, d.Width*d.Height)
					for j := range d.Pix {
						d.Pix[j] = int32((j%d.Width)*7+(j/d.Width)*3) & (1<<bits - 1)
					}
					chans = append(chans, d)
				}
				h := jxlEncodeHeaders(b.Dx(), b.Dy(), bits, false, true, extra...)
				data := jxlEncodeFile(t, h, chans, &jxl.ModularOptions{GroupDim: dim})
				p, err := parseJXL(data)
				if err != nil {
					t.Fatal(err)
				}
				if got := p.frames[0].Dimensions.GroupDim; got != uint32(dim) {
					t.Fatalf("groups of %d", got)
				}
				if _, _, err := checkJXLInfo(t, data); err != nil {
					t.Fatal(err)
				}
				p, img, err := decodeJXL(t, data)
				if err != nil {
					t.Fatal(err)
				}
				checkSamples(t, &jxl.Image{Channels: img.Channels[:len(want)]}, want)
				checkAgainstDjxl(t, data, p.headers, img, 0)
			})
		}
	}
}
