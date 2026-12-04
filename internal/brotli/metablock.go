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

import "fmt"

// The alphabet sizes of RFC 7932, Section 3.3.
const (
	literalAlphabet       = 256
	insertAndCopyAlphabet = 704
)

// metaBlock reads a meta-block, RFC 7932, Section 9.2, and decodes its
// data into d.out, Section 9.3, following the decoding algorithm of
// Section 10. It returns whether the meta-block is the last.
func (d *decoder) metaBlock() (last bool) {
	r := &d.r
	last = r.bool()
	if last && r.bool() { // ISLASTEMPTY
		return true
	}
	mnibbles := r.u(2)
	if mnibbles == 3 {
		d.metadata()
		return last
	}
	nibbles := uint(mnibbles) + 4
	v := r.u(4 * nibbles)
	if r.err != nil {
		return last
	}
	if nibbles > 4 && v>>(4*(nibbles-1)) == 0 {
		r.invalid("meta-block length with a last nibble of zero")
		return last
	}
	mlen := int(v) + 1
	if mlen > d.limit-len(d.out) {
		r.fail(UnsupportedError(fmt.Sprintf("more than %d bytes of uncompressed data", d.limit)))
		return last
	}
	end := len(d.out) + mlen
	if !last && r.bool() { // ISUNCOMPRESSED
		r.alignToByte()
		b := r.bytes(mlen)
		if r.err == nil {
			d.grow(mlen, end)
			d.out = append(d.out, b...)
		}
		return last
	}
	d.compressed(end)
	return last
}

// metadata reads the rest of a meta-block of metadata, whose MNIBBLES is
// 0, RFC 7932, Section 9.2: a reserved 0 bit, MSKIPBYTES in 2 bits,
// MSKIPLEN - 1 in as many bytes, whose last may not be 0 when there are
// more than one, zero bits to the next byte boundary, and the MSKIPLEN
// bytes of metadata, which are skipped.
func (d *decoder) metadata() {
	r := &d.r
	if r.bool() {
		r.invalid("reserved bit of a metadata meta-block set")
		return
	}
	n := uint(r.u(2))
	skip := 0
	if n > 0 {
		v := r.u(8 * n)
		if r.err != nil {
			return
		}
		if n > 1 && v>>(8*(n-1)) == 0 {
			r.invalid("metadata length with a last byte of zero")
			return
		}
		skip = int(v) + 1
	}
	r.alignToByte()
	r.skipBytes(skip)
}

// compressed reads the header of a compressed meta-block after
// ISUNCOMPRESSED, RFC 7932, Section 9.2, and decodes its commands,
// Section 9.3, until d.out reaches end.
func (d *decoder) compressed(end int) {
	r := &d.r
	if d.lengths == nil {
		d.lengths = make([]uint8, insertAndCopyAlphabet)
	}
	lit, ins, dst := &d.categories[0], &d.categories[1], &d.categories[2]
	lit.read(r, d.lengths)
	ins.read(r, d.lengths)
	dst.read(r, d.lengths)
	npostfix := uint(r.u(2))
	ndirect := r.u(4) << npostfix
	for i := range lit.n {
		d.cmode[i] = uint8(r.u(2))
	}
	if r.err != nil {
		return
	}

	// The context maps, all zeros, and so not kept, for one tree.
	ntreesL := readCount(r)
	cmapL := d.cmapL[:0]
	if ntreesL >= 2 {
		cmapL = readContextMap(r, 64*lit.n, ntreesL, d.cmapL, d.lengths)
		d.cmapL = cmapL
	}
	ntreesD := readCount(r)
	cmapD := d.cmapD[:0]
	if ntreesD >= 2 {
		cmapD = readContextMap(r, 4*dst.n, ntreesD, d.cmapD, d.lengths)
		d.cmapD = cmapD
	}
	if r.err != nil {
		return
	}

	distanceAlphabet := 16 + int(ndirect) + 48<<npostfix
	d.literalCodes = readPrefixCodes(r, d.literalCodes, ntreesL, literalAlphabet, d.lengths)
	d.insertCodes = readPrefixCodes(r, d.insertCodes, ins.n, insertAndCopyAlphabet, d.lengths)
	d.distanceCodes = readPrefixCodes(r, d.distanceCodes, ntreesD, distanceAlphabet, d.lengths)
	if r.err != nil {
		return
	}
	d.commands(end, cmapL, cmapD, npostfix, ndirect)
}

// readPrefixCodes reads n prefix codes over an alphabet of size symbols
// into codes, whose elements it reuses.
func readPrefixCodes(r *bitReader, codes []prefixCode, n, size int, lengths []uint8) []prefixCode {
	if cap(codes) < n {
		codes = append(codes[:cap(codes)], make([]prefixCode, n-cap(codes))...)
	}
	codes = codes[:n]
	for i := range codes {
		if r.err != nil {
			break
		}
		codes[i].read(r, size, lengths)
	}
	return codes
}

// commands decodes the commands of a compressed meta-block, RFC 7932,
// Section 9.3, until d.out reaches end: an insert-and-copy length, as
// many literals as the insert length, and, unless the meta-block is then
// complete, a distance, implicit for insert-and-copy length codes below
// 128, and a copy from the uncompressed data or from the static
// dictionary. Each element is preceded by a block switch of its category
// when its block is exhausted.
//
// Erratum 6977 of RFC 7932, reported and not verified, corrects Section
// 9.3 to read a distance block switch only before a distance code that
// is present, as Section 10 does, and as the distance block count counts
// only those distance codes.
func (d *decoder) commands(end int, cmapL, cmapD []uint8, npostfix uint, ndirect uint32) {
	r := &d.r
	lit, ins, dst := &d.categories[0], &d.categories[1], &d.categories[2]
	for len(d.out) < end {
		code := d.insertCodes[ins.next(r)].decode(r)
		ic, cc := insertAndCopy(code)
		insertLength := insertLengthCodes[ic].read(r)
		copyLength := copyLengthCodes[cc].read(r)
		if r.err != nil {
			return
		}
		if insertLength > end-len(d.out) {
			r.invalid("insert length past the end of the meta-block")
			return
		}
		d.grow(insertLength, end)
		for range insertLength {
			t := lit.next(r)
			var p1, p2 byte
			if n := len(d.out); n >= 2 {
				p1, p2 = d.out[n-1], d.out[n-2]
			} else if n == 1 {
				p1 = d.out[0]
			}
			tree := 0
			if len(cmapL) != 0 {
				tree = int(cmapL[64*t+int(literalContext(d.cmode[t], p1, p2))])
			}
			d.out = append(d.out, byte(d.literalCodes[tree].decode(r)))
		}
		if r.err != nil || len(d.out) == end {
			return
		}

		distance, push := d.dist[0], false
		if code >= 128 {
			t := dst.next(r)
			tree := 0
			if len(cmapD) != 0 {
				tree = int(cmapD[4*t+distanceContext(copyLength)])
			}
			dcode := d.distanceCodes[tree].decode(r)
			distance, push = d.distanceCode(dcode, npostfix, ndirect)
			if r.err != nil {
				return
			}
			if distance <= 0 {
				r.invalid("distance code %d resolves to a distance of zero or less", dcode)
				return
			}
		}

		// A distance beyond the uncompressed data or the window refers
		// to the static dictionary, Section 8, and is not pushed to the
		// last distances.
		maxDistance := min(d.window, len(d.out))
		if distance > maxDistance {
			word, ok := dictionaryWord(d.word[:0], copyLength, distance-maxDistance-1)
			d.word = word
			if !ok {
				r.invalid("static dictionary reference of length %d and word %d", copyLength, distance-maxDistance-1)
				return
			}
			if len(word) > end-len(d.out) {
				r.invalid("static dictionary word past the end of the meta-block")
				return
			}
			d.grow(len(word), end)
			d.out = append(d.out, word...)
			continue
		}
		if push {
			d.pushDistance(distance)
		}
		if copyLength > end-len(d.out) {
			r.invalid("copy length past the end of the meta-block")
			return
		}
		// The copy may overlap the bytes it produces, Section 10: each
		// round appends the bytes from start that exist, which doubles
		// them until the copy is complete.
		d.grow(copyLength, end)
		start := len(d.out) - distance
		for n := copyLength; n > 0; {
			k := min(n, len(d.out)-start)
			d.out = append(d.out, d.out[start:start+k]...)
			n -= k
		}
	}
}
