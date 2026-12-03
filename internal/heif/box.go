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

package heif

import "encoding/binary"

// cursor reads the big-endian fields of a box payload that is wholly in
// memory. A read past the end returns zeros and sets short, so a parser
// checks once, after its last field, that the box was long enough.
type cursor struct {
	b     []byte
	short bool
}

// take returns the next n bytes, or nil if fewer are left.
func (c *cursor) take(n int) []byte {
	if n < 0 || len(c.b) < n {
		c.short = true
		c.b = nil
		return nil
	}
	p := c.b[:n:n]
	c.b = c.b[n:]
	return p
}

// entries returns the next n entries of size bytes each, n having been
// read from the box, and reports whether the box holds them, as it
// must before anything is sized from n.
func (c *cursor) entries(n uint32, size int) ([]byte, bool) {
	if c.short || uint64(n)*uint64(size) > uint64(len(c.b)) {
		c.short = true
		return nil, false
	}
	return c.take(int(n) * size), true
}

func (c *cursor) u8() uint8 {
	if p := c.take(1); p != nil {
		return p[0]
	}
	return 0
}

func (c *cursor) u16() uint16 {
	if p := c.take(2); p != nil {
		return binary.BigEndian.Uint16(p)
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if p := c.take(4); p != nil {
		return binary.BigEndian.Uint32(p)
	}
	return 0
}

// uint returns an n-byte unsigned field, n being 0, 2, 4 or 8. A field
// of size 0 is absent and reads as 0, as the size fields of
// ItemLocationBox specify.
func (c *cursor) uint(n int) uint64 {
	switch n {
	case 0:
		return 0
	case 2:
		return uint64(c.u16())
	case 4:
		return uint64(c.u32())
	}
	if p := c.take(8); p != nil {
		return binary.BigEndian.Uint64(p)
	}
	return 0
}

func (c *cursor) fourCC() (t fourCC) {
	copy(t[:], c.take(4))
	return t
}

// fullBox reads the version and flags of a FullBox (ISO/IEC 14496-12,
// Section 4.2).
func (c *cursor) fullBox() (version uint8, flags uint32) {
	v := c.u32()
	return uint8(v >> 24), v & 0xffffff
}

// cString reads a null-terminated UTF-8 string, and reports whether it
// was terminated.
func (c *cursor) cString() (string, bool) {
	for i, b := range c.b {
		if b == 0 {
			s := string(c.b[:i])
			c.b = c.b[i+1:]
			return s, true
		}
	}
	return "", false
}

// box is a box whose payload is in memory, and the offset of its payload
// in the payload of the 'meta' box, which eachBox counts.
type box struct {
	typ     fourCC
	payload []byte
	off     int
}

// boxHeaderSize is the size of a box header with a 32-bit size and no
// extended type.
const boxHeaderSize = 8

// nextBox splits the first box from b, the payload of its parent, which
// it must fit in (ISO/IEC 14496-12, Section 4.2). A size of 0, which
// extends a box to the end of the file, is allowed only at the top level,
// which Read reads from a stream instead.
func nextBox(b []byte) (box, []byte, error) {
	if len(b) < boxHeaderSize {
		return box{}, nil, FormatError("box header extends past its parent")
	}
	size := uint64(binary.BigEndian.Uint32(b))
	var bx box
	copy(bx.typ[:], b[4:8])
	header := uint64(boxHeaderSize)
	switch size {
	case 0:
		return box{}, nil, FormatError(bx.typ.String() + " box extends to the end of the file inside another box")
	case 1:
		if len(b) < 16 {
			return box{}, nil, FormatError("box header extends past its parent")
		}
		size = binary.BigEndian.Uint64(b[8:])
		header = 16
	}
	if bx.typ == cc("uuid") {
		header += 16
	}
	if size < header || size > uint64(len(b)) {
		return box{}, nil, FormatError(bx.typ.String() + " box size outside its parent")
	}
	bx.payload = b[header:size:size]
	return bx, b[size:], nil
}

// eachBox calls f with each box that makes up b, in order, and stops at
// the first error that f or the boxes return. off is the offset of b in
// the payload of the 'meta' box, from which the off of each box counts.
// It keeps none of the boxes, so that what it allocates does not grow
// with their number.
func eachBox(b []byte, off int, f func(box) error) error {
	for len(b) > 0 {
		bx, rest, err := nextBox(b)
		if err != nil {
			return err
		}
		size := len(b) - len(rest)
		bx.off = off + size - len(bx.payload)
		if err := f(bx); err != nil {
			return err
		}
		off += size
		b = rest
	}
	return nil
}
