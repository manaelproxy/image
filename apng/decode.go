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

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
)

// maxIDATLength is the most data decodeImage puts in one IDAT chunk of
// the datastream it builds, below the limit of Section 5.3.
const maxIDATLength = 1 << 30

// appendChunk appends a chunk of type t and data b, with its Length and
// CRC, Section 5.3, to dst.
func appendChunk(dst []byte, t chunkType, b []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(b)))
	dst = append(dst, t[:]...)
	dst = append(dst, b...)
	crc := crc32.Update(crc32.Update(0, crc32.IEEETable, t[:]), crc32.IEEETable, b)
	return binary.BigEndian.AppendUint32(dst, crc)
}

// stream returns a PNG datastream of the image whose zlib datastream is
// data and whose region of the output buffer is r. The datastream holds
// the chunks that image/png reads: an IHDR chunk with r's size and the
// other fields of the original IHDR chunk, the original PLTE and tRNS
// chunks, which every frame inherits, Section 11.3.6.3, IDAT chunks of
// data, and IEND. It reads data in place, without copying it.
func (s *scanner) stream(data []byte, r image.Rectangle) io.Reader {
	head := make([]byte, 0, len(signature)+3*12+ihdrLength+s.plteLen+s.trnsLen)
	head = append(head, signature...)
	ihdr := s.ihdr
	binary.BigEndian.PutUint32(ihdr[0:], uint32(r.Dx()))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(r.Dy()))
	head = appendChunk(head, typeIHDR, ihdr[:])
	if s.plteLen > 0 {
		head = appendChunk(head, typePLTE, s.plte[:s.plteLen])
	}
	if s.trnsLen > 0 {
		head = appendChunk(head, typeTRNS, s.trns[:s.trnsLen])
	}
	parts := []io.Reader{bytes.NewReader(head)}
	for first := true; first || len(data) > 0; first = false {
		b := data[:min(len(data), maxIDATLength)]
		data = data[len(b):]
		// The Length and Chunk Type come before the data, and the CRC
		// after it.
		frame := make([]byte, 0, 12)
		frame = binary.BigEndian.AppendUint32(frame, uint32(len(b)))
		frame = append(frame, typeIDAT[:]...)
		crc := crc32.Update(crc32.Update(0, crc32.IEEETable, typeIDAT[:]), crc32.IEEETable, b)
		frame = binary.BigEndian.AppendUint32(frame, crc)
		parts = append(parts, bytes.NewReader(frame[:8]), bytes.NewReader(b), bytes.NewReader(frame[8:]))
	}
	parts = append(parts, bytes.NewReader(appendChunk(nil, typeIEND, nil)))
	return io.MultiReader(parts...)
}

// decodeImage decodes with image/png the image whose zlib datastream is
// data and whose region of the output buffer is r, and returns it with
// r as its bounds.
func (s *scanner) decodeImage(data []byte, r image.Rectangle) (image.Image, error) {
	m, err := png.Decode(s.stream(data, r))
	if err != nil {
		return nil, err
	}
	if m.Bounds() != image.Rect(0, 0, r.Dx(), r.Dy()) {
		return nil, FormatError(fmt.Sprintf("image/png decoded a %v image for a %dx%d frame", m.Bounds(), r.Dx(), r.Dy()))
	}
	p := r.Min
	switch m := m.(type) {
	case *image.Gray:
		m.Rect = m.Rect.Add(p)
	case *image.Gray16:
		m.Rect = m.Rect.Add(p)
	case *image.NRGBA:
		m.Rect = m.Rect.Add(p)
	case *image.NRGBA64:
		m.Rect = m.Rect.Add(p)
	case *image.RGBA:
		m.Rect = m.Rect.Add(p)
	case *image.RGBA64:
		m.Rect = m.Rect.Add(p)
	case *image.Paletted:
		m.Rect = m.Rect.Add(p)
	default:
		return nil, FormatError(fmt.Sprintf("image/png decoded an image of type %T", m))
	}
	return m, nil
}

// wrapError returns the error that image/png returned for the image name,
// a well-formed datastream built from checked chunks, as an error of the
// package. image/png's FormatError and UnsupportedError keep their kind;
// anything else, such as a zlib error, or image data that ends before the
// image does, is in the image data and is a FormatError.
func wrapError(name string, err error) error {
	switch e := err.(type) {
	case FormatError, UnsupportedError:
		return e
	case png.FormatError:
		return FormatError(name + ": " + string(e))
	case png.UnsupportedError:
		return UnsupportedError(name + ": " + string(e))
	}
	return FormatError(name + ": " + err.Error())
}
