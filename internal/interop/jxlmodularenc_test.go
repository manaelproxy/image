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
// writes for the channels chans of an image of headers h: the bare
// codestream at level 5, and a container with a 'jxll' box otherwise, as
// cjxl writes a file of level 10.
func jxlEncodeFile(t *testing.T, h *jxl.Headers, chans []jxl.Channel) []byte {
	t.Helper()
	codestream, level, err := jxl.EncodeModular(h, chans)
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

// TestJXLModularEncodeDjxl encodes the corpus images, of at most one
// group, with jxl.EncodeModular, in 8 bits and, from the smaller images,
// in 16 bits, as the PNG files that the decoder's tests give cjxl hold
// them: jxlinfo must read each file as the Go packages read it, and djxl
// must decode the samples encoded.
func TestJXLModularEncodeDjxl(t *testing.T) {
	srgb := jxl.ColorEncoding{ColorSpace: jxl.RGB, WhitePoint: jxl.D65, Primaries: jxl.SRGBPrimaries, TransferFunction: jxl.SRGB, RenderingIntent: jxl.Relative}
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx() > 1024 || b.Dy() > 1024 {
			continue
		}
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
				h := &jxl.Headers{Size: jxl.Dimensions{Width: uint32(b.Dx()), Height: uint32(b.Dy())}}
				m := &h.Metadata
				m.Orientation = 1
				m.BitDepth.BitsPerSample = bits
				m.Color = srgb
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
				chans := make([]jxl.Channel, len(want))
				for i, pix := range want {
					chans[i] = jxl.Channel{Width: b.Dx(), Height: b.Dy(), Pix: pix}
				}
				data := jxlEncodeFile(t, h, chans)
				if _, _, err := checkJXLInfo(t, data); err != nil {
					t.Fatal(err)
				}
				npy := djxlNPY(t, data)
				if npy.width != b.Dx() || npy.height != b.Dy() {
					t.Fatalf("djxl decodes %d×%d", npy.width, npy.height)
				}
				// djxl writes greyscale as one channel, and RGB as three.
				if npy.channels != len(want) {
					t.Fatalf("djxl decodes %d channels, want %d", npy.channels, len(want))
				}
				for i, pix := range want {
					for j, v := range pix {
						if got := jxlToInt(npy.pix[j*npy.channels+i], bits); got != v {
							t.Fatalf("channel %d: djxl decodes %d at (%d, %d), want %d", i, got, j%b.Dx(), j/b.Dx(), v)
						}
					}
				}
			})
		}
	}
}
