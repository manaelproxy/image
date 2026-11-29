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

package apng

// This file writes the APNG datastreams that the tests decode. It builds
// every chunk from the specification itself, with compress/zlib for the
// image data, and shares no code with the decoder, so that a fixture does
// not inherit the decoder's reading of the text.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"testing"
)

// chunk is a chunk to be written: its type and data, and, when badCRC is
// set, the CRC crc to write instead of the correct one.
type chunk struct {
	typ    string
	data   []byte
	crc    uint32
	badCRC bool
}

// pngFile returns the PNG signature followed by the chunks, each with its
// Length and CRC, PNG Third Edition, Section 5.3.
func pngFile(chunks ...chunk) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	for _, c := range chunks {
		b = binary.BigEndian.AppendUint32(b, uint32(len(c.data)))
		b = append(b, c.typ...)
		b = append(b, c.data...)
		crc := crc32.ChecksumIEEE(append([]byte(c.typ), c.data...))
		if c.badCRC {
			crc = c.crc
		}
		b = binary.BigEndian.AppendUint32(b, crc)
	}
	return b
}

func be32(vs ...uint32) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return b
}

// format is the colour type, bit depth and interlace method of an IHDR
// chunk, Section 11.2.1.
type format struct {
	colorType, depth, interlace uint8
}

var rgba8 = format{colorType: 6, depth: 8}

func ihdr(w, h uint32, f format) chunk {
	return chunk{typ: "IHDR", data: append(be32(w, h), f.depth, f.colorType, 0, 0, f.interlace)}
}

func actl(frames, plays uint32) chunk {
	return chunk{typ: "acTL", data: be32(frames, plays)}
}

// control holds the fields of an fcTL chunk, Section 11.3.6.2, Table 27.
type control struct {
	w, h, x, y         uint32
	delayNum, delayDen uint16
	dispose, blend     uint8
}

func fctl(seq uint32, c control) chunk {
	b := be32(seq, c.w, c.h, c.x, c.y)
	b = binary.BigEndian.AppendUint16(b, c.delayNum)
	b = binary.BigEndian.AppendUint16(b, c.delayDen)
	return chunk{typ: "fcTL", data: append(b, c.dispose, c.blend)}
}

func fdat(seq uint32, data []byte) chunk {
	return chunk{typ: "fdAT", data: append(be32(seq), data...)}
}

func idat(data []byte) chunk { return chunk{typ: "IDAT", data: data} }

func iend() chunk { return chunk{typ: "IEND"} }

// samples returns the samples of the pixel of m at (x, y) for the colour
// type ct at depth bits per sample, Section 6.1. Greyscale takes the red
// channel, and an indexed-colour image is an *image.Paletted.
func samples(m image.Image, x, y int, ct, depth uint8) []uint16 {
	if ct == 3 {
		return []uint16{uint16(m.(*image.Paletted).ColorIndexAt(x, y))}
	}
	c := nrgba64At(m, x, y)
	sh := 16 - depth
	r, g, b, a := c.R>>sh, c.G>>sh, c.B>>sh, c.A>>sh
	switch ct {
	case 0:
		return []uint16{r}
	case 2:
		return []uint16{r, g, b}
	case 4:
		return []uint16{r, a}
	}
	return []uint16{r, g, b, a}
}

// scanlines appends to dst the scanlines of the pixels of m at (x0+i*dx,
// y0+j*dy), each with filter type 0, Sections 7.2 and 9.2, packing
// samples of fewer than 8 bits most significant first. It appends nothing
// for a pass that holds no pixel, which has no filter type bytes, Section
// 9.1.
func scanlines(dst []byte, m image.Image, f format, x0, y0, dx, dy int) []byte {
	b := m.Bounds()
	for y := b.Min.Y + y0; y < b.Max.Y; y += dy {
		if b.Min.X+x0 >= b.Max.X {
			break
		}
		dst = append(dst, 0)
		var acc, nbits uint
		for x := b.Min.X + x0; x < b.Max.X; x += dx {
			for _, s := range samples(m, x, y, f.colorType, f.depth) {
				switch f.depth {
				case 16:
					dst = append(dst, byte(s>>8), byte(s))
				case 8:
					dst = append(dst, byte(s))
				default:
					acc = acc<<f.depth | uint(s)
					nbits += uint(f.depth)
					if nbits == 8 {
						dst = append(dst, byte(acc))
						acc, nbits = 0, 0
					}
				}
			}
		}
		if nbits > 0 {
			dst = append(dst, byte(acc<<(8-nbits)))
		}
	}
	return dst
}

// adam7 holds the origin and spacing of the seven passes of Adam7, in the
// pattern of Section 8.1.
var adam7 = [7][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}

// imageData returns the zlib datastream of m's pixels in format f,
// Section 10.
func imageData(t testing.TB, m image.Image, f format) []byte {
	t.Helper()
	var raw []byte
	if f.interlace == 1 {
		for _, p := range adam7 {
			raw = scanlines(raw, m, f, p[0], p[1], p[2], p[3])
		}
	} else {
		raw = scanlines(raw, m, f, 0, 0, 1, 1)
	}
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// frame is a frame of a fixture: its image, whose bounds are its region,
// and the rest of its fcTL chunk.
type frame struct {
	m                  image.Image
	delayNum, delayDen uint16
	dispose, blend     uint8
}

// animation describes a fixture: the format and size of the output buffer,
// the extra chunks before IDAT, such as PLTE and tRNS, the default image
// when it is not the first frame, and the frames.
type animation struct {
	f             format
	width, height uint32
	plays         uint32
	before        []chunk
	hidden        image.Image
	frames        []frame
	// split cuts each frame's image data into this many fdAT or IDAT
	// chunks.
	split int
}

// split cuts b into n pieces, the last ones possibly empty.
func split(b []byte, n int) [][]byte {
	n = max(n, 1)
	ps := make([][]byte, n)
	step := (len(b) + n - 1) / n
	for i := range ps {
		lo, hi := min(i*step, len(b)), min((i+1)*step, len(b))
		ps[i] = b[lo:hi]
	}
	return ps
}

// file returns the APNG datastream of a: the layout of Table 3 when the
// default image is the first frame, and of Table 4 otherwise.
func (a *animation) file(t testing.TB) []byte {
	t.Helper()
	cs := []chunk{ihdr(a.width, a.height, a.f), actl(uint32(len(a.frames)), a.plays)}
	cs = append(cs, a.before...)
	var seq uint32
	ctl := func(f frame) chunk {
		r := f.m.Bounds()
		c := fctl(seq, control{
			w: uint32(r.Dx()), h: uint32(r.Dy()), x: uint32(r.Min.X), y: uint32(r.Min.Y),
			delayNum: f.delayNum, delayDen: f.delayDen, dispose: f.dispose, blend: f.blend,
		})
		seq++
		return c
	}
	frames := a.frames
	def := a.hidden
	if def == nil {
		def = frames[0].m
		cs = append(cs, ctl(frames[0]))
		frames = frames[1:]
	}
	for _, p := range split(imageData(t, def, a.f), a.split) {
		cs = append(cs, idat(p))
	}
	for _, f := range frames {
		cs = append(cs, ctl(f))
		for _, p := range split(imageData(t, f.m, a.f), a.split) {
			cs = append(cs, fdat(seq, p))
			seq++
		}
	}
	return pngFile(append(cs, iend())...)
}

// still returns a PNG datastream of m alone in format f, with the chunks
// of before, for image/png to decode as the reference for a frame.
func still(t testing.TB, m image.Image, f format, before []chunk) []byte {
	t.Helper()
	b := m.Bounds()
	cs := []chunk{ihdr(uint32(b.Dx()), uint32(b.Dy()), f)}
	cs = append(cs, before...)
	return pngFile(append(cs, idat(imageData(t, m, f)), iend())...)
}

// nrgba64At returns the non-premultiplied colour of m at (x, y), exactly
// for the non-premultiplied types, which color.NRGBA64Model would round
// through premultiplied values.
func nrgba64At(m image.Image, x, y int) color.NRGBA64 {
	c := m.At(x, y)
	switch c := c.(type) {
	case color.NRGBA:
		return color.NRGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
	case color.NRGBA64:
		return c
	}
	return color.NRGBA64Model.Convert(c).(color.NRGBA64)
}
