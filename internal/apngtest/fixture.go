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

// Package apngtest writes the APNG datastreams that the tests of package
// apng decode, and that the interoperability tests give a reference
// decoder too. It builds every chunk from the PNG Specification, Third
// Edition, itself, with compress/zlib for the image data, and shares no
// code with the decoder or the encoder, so that a fixture does not
// inherit their reading of the text. It is imported only from tests.
package apngtest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
)

// Chunk is a chunk to be written: its type and data, and, when BadCRC is
// set, the CRC to write instead of the correct one.
type Chunk struct {
	Type   string
	Data   []byte
	CRC    uint32
	BadCRC bool
}

// File returns the PNG signature followed by the chunks, each with its
// Length and CRC, PNG Third Edition, Section 5.3.
func File(chunks ...Chunk) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	for _, c := range chunks {
		b = binary.BigEndian.AppendUint32(b, uint32(len(c.Data)))
		b = append(b, c.Type...)
		b = append(b, c.Data...)
		crc := crc32.ChecksumIEEE(append([]byte(c.Type), c.Data...))
		if c.BadCRC {
			crc = c.CRC
		}
		b = binary.BigEndian.AppendUint32(b, crc)
	}
	return b
}

// BE32 returns the values as big-endian 32-bit integers, Section 7.1.
func BE32(vs ...uint32) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return b
}

// Format is the colour type, bit depth and interlace method of an IHDR
// chunk, Section 11.2.1.
type Format struct {
	ColorType, Depth, Interlace uint8
}

// RGBA8 is 8-bit truecolour with alpha, without interlacing.
var RGBA8 = Format{ColorType: 6, Depth: 8}

// IHDR returns the IHDR chunk of a w × h image in format f.
func IHDR(w, h uint32, f Format) Chunk {
	return Chunk{Type: "IHDR", Data: append(BE32(w, h), f.Depth, f.ColorType, 0, 0, f.Interlace)}
}

// ACTL returns the acTL chunk of Section 11.3.6.1.
func ACTL(frames, plays uint32) Chunk {
	return Chunk{Type: "acTL", Data: BE32(frames, plays)}
}

// Control holds the fields of an fcTL chunk after its sequence number,
// Section 11.3.6.2, Table 27.
type Control struct {
	W, H, X, Y         uint32
	DelayNum, DelayDen uint16
	Dispose, Blend     uint8
}

// FCTL returns the fcTL chunk of sequence number seq.
func FCTL(seq uint32, c Control) Chunk {
	b := BE32(seq, c.W, c.H, c.X, c.Y)
	b = binary.BigEndian.AppendUint16(b, c.DelayNum)
	b = binary.BigEndian.AppendUint16(b, c.DelayDen)
	return Chunk{Type: "fcTL", Data: append(b, c.Dispose, c.Blend)}
}

// FDAT returns the fdAT chunk of sequence number seq, Section 11.3.6.3.
func FDAT(seq uint32, data []byte) Chunk {
	return Chunk{Type: "fdAT", Data: append(BE32(seq), data...)}
}

// IDAT returns an IDAT chunk, Section 11.2.4.
func IDAT(data []byte) Chunk { return Chunk{Type: "IDAT", Data: data} }

// IEND returns the IEND chunk, Section 11.2.5.
func IEND() Chunk { return Chunk{Type: "IEND"} }

// samples returns the samples of the pixel of m at (x, y) for the colour
// type ct at depth bits per sample, Section 6.1. Greyscale takes the red
// channel, and an indexed-colour image is an *image.Paletted.
func samples(m image.Image, x, y int, ct, depth uint8) []uint16 {
	if ct == 3 {
		return []uint16{uint16(m.(*image.Paletted).ColorIndexAt(x, y))}
	}
	c := NRGBA64At(m, x, y)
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
func scanlines(dst []byte, m image.Image, f Format, x0, y0, dx, dy int) []byte {
	b := m.Bounds()
	for y := b.Min.Y + y0; y < b.Max.Y; y += dy {
		if b.Min.X+x0 >= b.Max.X {
			break
		}
		dst = append(dst, 0)
		var acc, nbits uint
		for x := b.Min.X + x0; x < b.Max.X; x += dx {
			for _, s := range samples(m, x, y, f.ColorType, f.Depth) {
				switch f.Depth {
				case 16:
					dst = append(dst, byte(s>>8), byte(s))
				case 8:
					dst = append(dst, byte(s))
				default:
					acc = acc<<f.Depth | uint(s)
					nbits += uint(f.Depth)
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

// ImageData returns the zlib datastream of m's pixels in format f,
// Section 10.
func ImageData(m image.Image, f Format) []byte {
	var raw []byte
	if f.Interlace == 1 {
		for _, p := range adam7 {
			raw = scanlines(raw, m, f, p[0], p[1], p[2], p[3])
		}
	} else {
		raw = scanlines(raw, m, f, 0, 0, 1, 1)
	}
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(raw); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// Frame is a frame of a fixture: its image, whose bounds are its region,
// and the rest of its fcTL chunk.
type Frame struct {
	Image              image.Image
	DelayNum, DelayDen uint16
	Dispose, Blend     uint8
}

// Animation describes a fixture: the format and size of the output
// buffer, the extra chunks before IDAT, such as PLTE and tRNS, the default
// image when it is not the first frame, and the frames.
type Animation struct {
	Format        Format
	Width, Height uint32
	Plays         uint32
	Before        []Chunk
	// Hidden is the default image when it is not part of the animation;
	// when it is nil, the default image is the first frame.
	Hidden image.Image
	Frames []Frame
	// Split cuts each frame's image data into this many fdAT or IDAT
	// chunks.
	Split int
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

// File returns the APNG datastream of a: the layout of Table 3 when the
// default image is the first frame, and of Table 4 otherwise.
func (a *Animation) File() []byte {
	cs := []Chunk{IHDR(a.Width, a.Height, a.Format), ACTL(uint32(len(a.Frames)), a.Plays)}
	cs = append(cs, a.Before...)
	var seq uint32
	ctl := func(f Frame) Chunk {
		r := f.Image.Bounds()
		c := FCTL(seq, Control{
			W: uint32(r.Dx()), H: uint32(r.Dy()), X: uint32(r.Min.X), Y: uint32(r.Min.Y),
			DelayNum: f.DelayNum, DelayDen: f.DelayDen, Dispose: f.Dispose, Blend: f.Blend,
		})
		seq++
		return c
	}
	frames := a.Frames
	def := a.Hidden
	if def == nil {
		def = frames[0].Image
		cs = append(cs, ctl(frames[0]))
		frames = frames[1:]
	}
	for _, p := range split(ImageData(def, a.Format), a.Split) {
		cs = append(cs, IDAT(p))
	}
	for _, f := range frames {
		cs = append(cs, ctl(f))
		for _, p := range split(ImageData(f.Image, a.Format), a.Split) {
			cs = append(cs, FDAT(seq, p))
			seq++
		}
	}
	return File(append(cs, IEND())...)
}

// Still returns a PNG datastream of m alone in format f, with the chunks
// of before, such as PLTE and tRNS.
func Still(m image.Image, f Format, before []Chunk) []byte {
	b := m.Bounds()
	cs := []Chunk{IHDR(uint32(b.Dx()), uint32(b.Dy()), f)}
	cs = append(cs, before...)
	return File(append(cs, IDAT(ImageData(m, f)), IEND())...)
}

// WithCRCs returns a copy of data in which the CRC of every chunk that
// data holds whole, from the first after the signature until one whose
// Length runs past the end, is the CRC of its type and data, Section 5.5,
// so that a corrupted datastream reaches the checks beyond the CRCs.
func WithCRCs(data []byte) []byte {
	out := bytes.Clone(data)
	for p := 8; p+12 <= len(out); {
		end := uint64(p) + 8 + uint64(binary.BigEndian.Uint32(out[p:]))
		if end+4 > uint64(len(out)) {
			break
		}
		binary.BigEndian.PutUint32(out[end:], crc32.ChecksumIEEE(out[p+4:end]))
		p = int(end) + 4
	}
	return out
}

// NRGBA64At returns the non-premultiplied colour of m at (x, y), exactly
// for the non-premultiplied types, which color.NRGBA64Model would round
// through premultiplied values.
func NRGBA64At(m image.Image, x, y int) color.NRGBA64 {
	c := m.At(x, y)
	switch c := c.(type) {
	case color.NRGBA:
		return color.NRGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
	case color.NRGBA64:
		return c
	}
	return color.NRGBA64Model.Convert(c).(color.NRGBA64)
}
