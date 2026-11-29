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

package apng_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"

	"manael.org/x/image/apng"
)

var examplePalette = color.Palette{
	color.NRGBA{},
	color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
	color.NRGBA{R: 0xff, A: 0x80},
}

// fill returns an image of r in examplePalette whose pixels are all the
// palette's entry i.
func fill(r image.Rectangle, i uint8) *image.Paletted {
	m := image.NewPaletted(r, examplePalette)
	for j := range m.Pix {
		m.Pix[j] = i
	}
	return m
}

// appendChunk appends a PNG chunk of type t and data b to dst.
func appendChunk(dst []byte, t string, b []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(b)))
	dst = append(dst, t...)
	dst = append(dst, b...)
	return binary.BigEndian.AppendUint32(dst, crc32.ChecksumIEEE(append([]byte(t), b...)))
}

// animation returns an APNG datastream whose default image is the first
// frame, with every frame displayed for a tenth of a second and blended
// with APNG_BLEND_OP_OVER, played without end. Each frame is encoded by
// image/png, which writes the same palette and bit depth for every frame,
// and its image data is moved into fdAT chunks.
func animation(frames ...*image.Paletted) []byte {
	var out []byte
	var seq uint32
	for i, m := range frames {
		var buf bytes.Buffer
		if err := png.Encode(&buf, m); err != nil {
			log.Fatal(err)
		}
		b := buf.Bytes()
		if i == 0 {
			out = append(out, b[:8]...)
		}
		var data []byte
		for p := b[8:]; len(p) > 0; {
			n := binary.BigEndian.Uint32(p)
			t, body := string(p[4:8]), p[8:8+n]
			p = p[12+n:]
			switch {
			case t == "IDAT":
				data = append(data, body...)
			case i == 0 && t != "IEND":
				out = appendChunk(out, t, body)
				if t == "IHDR" {
					out = appendChunk(out, "acTL", binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(len(frames))), 0))
				}
			}
		}
		r := m.Bounds()
		fctl := binary.BigEndian.AppendUint32(nil, seq)
		for _, v := range []int{r.Dx(), r.Dy(), r.Min.X, r.Min.Y} {
			fctl = binary.BigEndian.AppendUint32(fctl, uint32(v))
		}
		fctl = append(fctl, 0, 1, 0, 10, 0, 1) // 1/10 s, NONE, OVER
		out = appendChunk(out, "fcTL", fctl)
		seq++
		if i == 0 {
			out = appendChunk(out, "IDAT", data)
			continue
		}
		out = appendChunk(out, "fdAT", append(binary.BigEndian.AppendUint32(nil, seq), data...))
		seq++
	}
	return appendChunk(out, "IEND", nil)
}

// DecodeAll returns the frames as they are coded, each with its region of
// the output buffer, and Canvases assembles them. Here a translucent red
// square is composited onto an opaque white default image at three places
// in turn.
func ExampleDecodeAll() {
	data := animation(
		fill(image.Rect(0, 0, 12, 4), 1),
		fill(image.Rect(0, 0, 4, 3), 2),
		fill(image.Rect(4, 0, 8, 3), 2),
		fill(image.Rect(8, 0, 12, 3), 2),
	)
	a, err := apng.DecodeAll(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(a.Config.Width, a.Config.Height, a.LoopCount, a.DefaultIsFrame)
	for i, c := range a.Canvases() {
		f := a.Frames[i]
		fmt.Printf("%v for %v: (5,1) is %v\n", f.Image.Bounds(), f.Duration(), c.(*image.NRGBA).NRGBAAt(5, 1))
	}
	// Output:
	// 12 4 0 true
	// (0,0)-(12,4) for 100ms: (5,1) is {255 255 255 255}
	// (0,0)-(4,3) for 100ms: (5,1) is {255 255 255 255}
	// (4,0)-(8,3) for 100ms: (5,1) is {255 127 127 255}
	// (8,0)-(12,3) for 100ms: (5,1) is {255 127 127 255}
}

// A program that decodes untrusted animations checks what DecodeAllConfig
// reports against its budget before DecodeAll decodes the images: the
// number of frames, their pixels, and the output buffer that Canvases
// assembles them into. DecodeAllConfig reads a datastream to its end, so
// the bytes it reads are kept and read again by DecodeAll rather than read
// twice from the input, which is then held at most twice, here and in
// DecodeAll, each time within maxBytes. A PNG file without animation is
// reported as one frame, so the same check serves every PNG file.
func Example_untrustedAnimation() {
	const (
		maxBytes  = 8 << 20     // 8 MiB of compressed data
		maxFrames = 1000        // frames, however small
		maxPixels = 4096 * 4096 // 64 MiB at 4 bytes per pixel, images and canvas together
	)
	// upload stands for a request body or a file.
	upload := bytes.NewReader(animation(fill(image.Rect(0, 0, 8, 6), 1), fill(image.Rect(2, 2, 6, 5), 2)))

	r := io.LimitReader(upload, maxBytes)
	var head bytes.Buffer
	c, err := apng.DecodeAllConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	if c.Frames > maxFrames || c.FramePixels+c.Config.Width*c.Config.Height > maxPixels {
		log.Fatalf("animation of %d frames of %d pixels on a %dx%d canvas is over the limit",
			c.Frames, c.FramePixels, c.Config.Width, c.Config.Height)
	}
	// A datastream larger than maxBytes is cut short by the LimitReader,
	// and DecodeAll returns io.ErrUnexpectedEOF for it.
	a, err := apng.DecodeAll(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Frames, c.FramePixels, len(a.Frames), a.Config.Width, a.Config.Height)
	// Output: 2 60 2 8 6
}

// The package registers no format, so image.Decode reads an APNG file
// with image/png, as its default image.
func Example_imageDecode() {
	data := animation(fill(image.Rect(0, 0, 4, 3), 1), fill(image.Rect(1, 1, 3, 2), 2))
	m, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	a, err := apng.DecodeAll(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(format, m.Bounds(), len(a.Frames))
	// Output: png (0,0)-(4,3) 2
}
