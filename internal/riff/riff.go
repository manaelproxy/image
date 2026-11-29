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

// Package riff writes the Resource Interchange File Format chunks that
// container formats such as WebP are built from.
//
// A RIFF file is a single 'RIFF' chunk whose payload is a four-character
// form type followed by a sequence of chunks. Each chunk is a FourCC, a
// 32-bit little-endian payload size, the payload, and a zero padding byte
// when the size is odd (RFC 9649, Section 2.3).
package riff

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// FourCC is a four-character code identifying a chunk or a form type.
type FourCC [4]byte

// chunkHeaderSize is the size of a FourCC and a Chunk Size field.
const chunkHeaderSize = 8

// bufferThreshold is the payload part size up to which WriteForm copies a
// part into its header buffer instead of writing it on its own.
const bufferThreshold = 64

// ErrTooLarge is returned by WriteForm when a size does not fit in the
// 32-bit Chunk Size field.
var ErrTooLarge = errors.New("riff: chunk too large")

// Chunk is a chunk to be written. Its payload is the concatenation of
// Data, so a small header and a large bitstream can form one payload
// without being copied together.
type Chunk struct {
	ID   FourCC
	Data [][]byte
}

// size returns the length of c's payload, padding excluded.
func (c *Chunk) size() uint64 {
	var n uint64
	for _, p := range c.Data {
		n += uint64(len(p))
	}
	return n
}

// paddedSize returns the bytes a chunk with an n-byte payload occupies,
// header and padding included.
func paddedSize(n uint64) uint64 {
	return chunkHeaderSize + n + n&1
}

// padding is the byte that pads a chunk of odd size.
var padding = []byte{0}

// Nest returns a chunk whose payload is header followed by chunks, each
// with its own header and padding, as a chunk that contains chunks is laid
// out (RFC 9649, Section 2.7.1.1, Figure 9). The payloads of chunks are
// not copied. A chunk whose payload does not fit in 32 bits gets a
// truncated Chunk Size field here, but the form that holds it is then too
// large too, which WriteForm reports.
func Nest(id FourCC, header []byte, chunks []Chunk) Chunk {
	data := make([][]byte, 0, 1+3*len(chunks))
	data = append(data, header)
	for i := range chunks {
		c := &chunks[i]
		n := c.size()
		data = append(data, binary.LittleEndian.AppendUint32(append([]byte(nil), c.ID[:]...), uint32(n)))
		data = append(data, c.Data...)
		if n&1 != 0 {
			data = append(data, padding)
		}
	}
	return Chunk{ID: id, Data: data}
}

// FormSize returns the value of the Chunk Size field of a 'RIFF' chunk
// holding the form type and chunks: 4 bytes for the form type plus every
// chunk with its header and padding. It is computed in uint64, so it does
// not overflow on 32-bit platforms; a value above math.MaxUint32 cannot be
// written.
func FormSize(chunks []Chunk) uint64 {
	n := uint64(len(FourCC{}))
	for i := range chunks {
		n += paddedSize(chunks[i].size())
	}
	return n
}

// WriteForm writes a 'RIFF' chunk with the form type and chunks to w. Sizes
// are checked before anything is written, and ErrTooLarge is returned when
// one does not fit in 32 bits. An error from w is returned as is, and no
// further writes are made after it.
//
// Headers and small payload parts are collected in a buffer, and larger
// parts are written straight from the caller's slices.
func WriteForm(w io.Writer, formType FourCC, chunks []Chunk) error {
	formSize := FormSize(chunks)
	if formSize > math.MaxUint32 {
		return ErrTooLarge
	}

	bw := bufWriter{w: w}
	bw.buf = append(bw.buf, "RIFF"...)
	bw.buf = binary.LittleEndian.AppendUint32(bw.buf, uint32(formSize))
	bw.buf = append(bw.buf, formType[:]...)
	for i := range chunks {
		c := &chunks[i]
		n := c.size()
		bw.buf = append(bw.buf, c.ID[:]...)
		bw.buf = binary.LittleEndian.AppendUint32(bw.buf, uint32(n))
		for _, p := range c.Data {
			if len(p) <= bufferThreshold {
				bw.buf = append(bw.buf, p...)
				continue
			}
			bw.flushBuf()
			bw.write(p)
		}
		if n&1 != 0 {
			bw.buf = append(bw.buf, 0)
		}
	}
	bw.flushBuf()
	return bw.err
}

// bufWriter writes to w and remembers the first error, after which every
// write is skipped.
type bufWriter struct {
	w   io.Writer
	buf []byte
	err error
}

func (bw *bufWriter) write(p []byte) {
	if bw.err != nil {
		return
	}
	_, bw.err = bw.w.Write(p)
}

func (bw *bufWriter) flushBuf() {
	if len(bw.buf) > 0 {
		bw.write(bw.buf)
		bw.buf = bw.buf[:0]
	}
}
