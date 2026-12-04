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

package brotli

// Decode decompresses the Brotli stream data, RFC 7932, and returns the
// uncompressed bytes, of which there may be at most limit. A stream that
// decompresses to more returns an UnsupportedError before more than limit
// bytes are allocated for them.
//
// data must hold the stream and nothing after it: bytes after the end of
// the last meta-block return a FormatError, as do the other violations of
// RFC 7932 that a decoder can detect. A stream that ends early returns
// io.ErrUnexpectedEOF.
func Decode(data []byte, limit int) ([]byte, error) {
	d := decoder{
		r:     bitReader{data: data},
		limit: limit,
		// The last distances are initialised at the start of the
		// stream, RFC 7932, Section 4.
		dist: [4]int{4, 11, 15, 16},
	}
	r := &d.r
	d.window = 1<<d.readWindowBits() - 16
	for r.err == nil {
		if d.metaBlock() {
			break
		}
	}
	// The bits after the last meta-block, up to the end of its byte, must
	// be zero (Sections 9.2 and 9.3).
	r.alignToByte()
	if r.err != nil {
		return nil, r.err
	}
	if r.unread() != 0 {
		return nil, FormatError("data after the end of the stream")
	}
	if d.out == nil {
		d.out = []byte{}
	}
	return d.out, nil
}

// decoder is the state of decoding a stream that lasts across its
// meta-blocks.
type decoder struct {
	r     bitReader
	limit int
	// window is the size of the sliding window, the largest distance
	// that refers to the uncompressed data and not to the static
	// dictionary.
	window int
	// out is the uncompressed data.
	out []byte
	// dist is the ring buffer of the last four distances, the last
	// first, RFC 7932, Section 4.
	dist [4]int
	// The buffers that each meta-block reuses: the context maps, the
	// prefix codes, the code lengths of a prefix code being read, and a
	// transformed word of the static dictionary.
	cmapL, cmapD  []uint8
	literalCodes  []prefixCode
	insertCodes   []prefixCode
	distanceCodes []prefixCode
	lengths       []uint8
	word          []byte
	cmode         [256]uint8
	categories    [3]category
}

// readWindowBits reads WBITS, the stream header of RFC 7932, Section 9.1:
// a 0 bit for 16; a 1 bit and 3 bits n for 17 + n when n is not 0; and a
// 1 bit, three 0 bits and 3 bits m for 17 when m is 0 and 8 + m when m is
// 2 to 7, m = 1 being invalid.
func (d *decoder) readWindowBits() uint {
	r := &d.r
	if !r.bool() {
		return 16
	}
	if n := r.u(3); n != 0 {
		return 17 + uint(n)
	}
	switch m := r.u(3); m {
	case 0:
		return 17
	case 1:
		r.invalid("window size bit pattern 0010001")
		return 16
	default:
		return 8 + uint(m)
	}
}

// grow makes room in d.out for n more bytes, which the caller has checked
// to fit in the meta-block that ends at end, growing it at most to end.
func (d *decoder) grow(n, end int) {
	if cap(d.out)-len(d.out) >= n {
		return
	}
	c := min(max(2*cap(d.out), len(d.out)+n, 1024), end)
	out := make([]byte, len(d.out), c)
	copy(out, d.out)
	d.out = out
}
