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

package jpegdata

import "io"

// bitReader reads the bits of the entropy-coded data of a scan, most
// significant first, dropping the zero byte stuffed after each 0xff
// (T.81, Section F.1.2.3). It stops at a marker: a bit past the data
// before it is an error.
type bitReader struct {
	data []byte
	pos  int  // the byte after those read
	cur  byte // the byte being read
	n    uint // bits of cur not yet read
	err  error
}

// fill reads the next byte of coded data into cur.
func (br *bitReader) fill() bool {
	if br.err != nil {
		return false
	}
	if br.pos >= len(br.data) {
		br.err = io.ErrUnexpectedEOF
		return false
	}
	b := br.data[br.pos]
	if b == 0xff {
		if br.pos+1 >= len(br.data) {
			br.err = io.ErrUnexpectedEOF
			return false
		}
		if br.data[br.pos+1] != 0 {
			br.err = FormatError("coded data ends before the scan")
			return false
		}
		br.pos++
	}
	br.pos++
	br.cur, br.n = b, 8
	return true
}

// bit returns the next bit, or 0 after an error.
func (br *bitReader) bit() int {
	if br.n == 0 && !br.fill() {
		return 0
	}
	br.n--
	return int(br.cur>>br.n) & 1
}

// bits returns the next n bits, the first the most significant.
func (br *bitReader) bits(n int) int {
	v := 0
	for range n {
		v = v<<1 | br.bit()
	}
	return v
}

// finish ends a run of coded data, at the end of a scan or of a restart
// interval, and returns the bits that fill the last byte read.
func (br *bitReader) finish(padding []byte) []byte {
	for br.n > 0 {
		br.n--
		padding = append(padding, (br.cur>>br.n)&1)
	}
	return padding
}

// decode returns the next value that h codes, by the procedure DECODE of
// T.81, Figure F.16.
func (br *bitReader) decode(h *huffmanCode) int {
	code := int32(br.bit())
	l := 1
	for code > h.maxcode[l] {
		l++
		if l > 16 {
			if br.err == nil {
				br.err = FormatError("invalid Huffman code")
			}
			return 0
		}
		code = code<<1 | int32(br.bit())
	}
	if br.err != nil {
		return 0
	}
	return int(h.values[h.valptr[l]+code-h.mincode[l]])
}

// extend returns the value of the s additional bits v of a difference or
// coefficient of category s (T.81, Figure F.12).
func extend(v, s int) int {
	if s > 0 && v < 1<<(s-1) {
		return v - 1<<s + 1
	}
	return v
}

// scanDecoder decodes the coded data of a scan into the coefficients of
// its components.
type scanDecoder struct {
	j    *JPEG
	s    *Scan
	br   bitReader
	dc   [4]*huffmanCode // the DC table of each component of the scan
	ac   [4]*huffmanCode // and its AC table
	pred [4]int          // the DC prediction of each component of the scan

	progressive bool
	// eobrun is the number of blocks of the current end-of-band run
	// still to come after the block being decoded (Section G.1.2.2), and
	// runEnded tells that the block before ended one.
	eobrun   int
	runEnded bool

	padding []byte
}

// decodeScan decodes the coded data that starts at data[pos] for scan s
// of a frame coded by the progressive process if progressive is set,
// with the Huffman tables given for each of its components and the
// restart interval ri, and returns the position of the byte after it.
// It records the reset points and the extra zero runs of the scan, and
// appends the padding bits to padding.
func decodeScan(j *JPEG, s *Scan, progressive bool, data []byte, pos int, dc, ac [4]*huffmanCode, ri int, padding []byte) (int, []byte, error) {
	d := &scanDecoder{j: j, s: s, dc: dc, ac: ac, progressive: progressive, padding: padding}
	d.br = bitReader{data: data, pos: pos}
	mx, my := j.scanSize(s)
	block := 0
	nextRST := 0
	for m := range mx * my {
		if ri > 0 && m > 0 && m%ri == 0 {
			// Section F.1.2.3 and Figure E.11: a restart interval ends
			// at a byte boundary with the next RSTn marker, and the
			// coding starts again.
			if d.eobrun > 0 {
				return 0, d.padding, FormatError("end-of-band run past a restart marker")
			}
			d.padding = d.br.finish(d.padding)
			p := d.br.pos
			if p+1 >= len(data) {
				return 0, d.padding, io.ErrUnexpectedEOF
			}
			if data[p] != 0xff || data[p+1] != markerRST0+byte(nextRST) {
				return 0, d.padding, FormatError("missing restart marker")
			}
			nextRST = (nextRST + 1) % 8
			d.br = bitReader{data: data, pos: p + 2}
			d.pred = [4]int{}
			d.runEnded = false
		}
		mcuX, mcuY := m%mx, m/mx
		for i, sc := range s.Components {
			c := &j.Components[sc.Component]
			h, v := c.H, c.V
			if len(s.Components) == 1 {
				h, v = 1, 1
			}
			for by := range v {
				for bx := range h {
					x, y := mcuX*h+bx, mcuY*v+by
					coeffs := c.Coeffs[(y*c.BlocksX+x)*64:][:64]
					err := d.block(i, block, coeffs)
					if d.br.err != nil {
						// A block that ran out of bits decodes to
						// nonsense, which may be what err reports.
						return 0, d.padding, d.br.err
					}
					if err != nil {
						return 0, d.padding, err
					}
					block++
				}
			}
		}
	}
	if d.eobrun > 0 {
		return 0, d.padding, FormatError("end-of-band run past the end of the scan")
	}
	d.padding = d.br.finish(d.padding)
	return d.br.pos, d.padding, nil
}

// block decodes block b of the scan, of its component i, into coeffs.
func (d *scanDecoder) block(i, b int, coeffs []int16) error {
	s := d.s
	if !d.progressive {
		return d.sequential(i, b, coeffs)
	}
	if s.Ah == 0 {
		if s.Ss == 0 {
			return d.firstDC(i, coeffs)
		}
		return d.firstAC(i, b, coeffs)
	}
	if s.Ss == 0 {
		// Section G.1.2.1: the next bit of the DC coefficient.
		coeffs[0] |= int16(d.br.bit() << s.Al)
		return nil
	}
	return d.refineAC(i, b, coeffs)
}

// dcDiff decodes the difference of a DC coefficient (Section F.2.2.1)
// and returns the coefficient that it predicts with the coefficient
// before.
func (d *scanDecoder) dcDiff(i int) int {
	t := d.br.decode(d.dc[i])
	d.pred[i] += extend(d.br.bits(t), t)
	return d.pred[i]
}

// sequential decodes a block of a sequential scan (Sections F.2.2.1 and
// F.2.2.2).
func (d *scanDecoder) sequential(i, b int, coeffs []int16) error {
	dc := d.dcDiff(i)
	if dc != int(int16(dc)) {
		return FormatError("DC coefficient out of range")
	}
	coeffs[0] = int16(dc)
	zrl := 0
	for k := 1; k < 64; {
		rs := d.br.decode(d.ac[i])
		r, s := rs>>4, rs&15
		if s == 0 {
			if r == 15 {
				// A run of 16 zeros (ZRL). libjxl's reader lets it pass
				// the end of the block, as its writer writes it again.
				k += 16
				zrl++
				continue
			}
			if r != 0 {
				return FormatError("end-of-band run in a sequential scan")
			}
			break // EOB
		}
		k += r
		if k > 63 {
			return FormatError("coefficient past the end of the block")
		}
		if s > 11 {
			return FormatError("AC coefficient of a category above 11")
		}
		coeffs[zigzag[k]] = int16(extend(d.br.bits(s), s))
		k++
		zrl = 0
	}
	d.extraZeroRuns(b, zrl)
	return nil
}

// extraZeroRuns records n ZRL symbols after the last non-zero
// coefficient of block b.
func (d *scanDecoder) extraZeroRuns(b, n int) {
	if n > 0 {
		d.s.ExtraZeroRuns = append(d.s.ExtraZeroRuns, ZeroRuns{Block: b, Count: n})
	}
}

// firstDC decodes the DC coefficient of a block in the first scan of a
// progressive frame that codes it, scaled by the point transform
// (Section G.1.2.1).
func (d *scanDecoder) firstDC(i int, coeffs []int16) error {
	dc := d.dcDiff(i) * (1 << d.s.Al)
	if dc != int(int16(dc)) {
		return FormatError("DC coefficient out of range")
	}
	coeffs[0] = int16(dc)
	return nil
}

// endOfBand starts an end-of-band run of the length that the symbol of
// run r gives, with the block that reads it, and records a reset point
// if the run before ended with the block before, which an encoder would
// have extended (Section G.1.2.2; reset_points in libjxl's JPEGData).
func (d *scanDecoder) endOfBand(b, r int, first bool) {
	d.eobrun = 1<<r + d.br.bits(r)
	if first && d.runEnded {
		d.s.ResetPoints = append(d.s.ResetPoints, b)
	}
}

// inRun reports whether block b is in an end-of-band run that a block
// before started, and counts it.
func (d *scanDecoder) inRun() bool {
	if d.eobrun > 0 {
		d.eobrun--
		d.runEnded = d.eobrun == 0
		return true
	}
	return false
}

// startRun counts the block that started an end-of-band run.
func (d *scanDecoder) startRun() {
	d.eobrun--
	d.runEnded = d.eobrun == 0
}

// firstAC decodes the AC coefficients of the spectral band of a block in
// the first scan that codes them, scaled by the point transform (Section
// G.1.2.2).
func (d *scanDecoder) firstAC(i, b int, coeffs []int16) error {
	s := d.s
	if d.eobrun > 0 {
		d.inRun()
		return nil
	}
	zrl := 0
	for k := s.Ss; k <= s.Se; {
		rs := d.br.decode(d.ac[i])
		r, n := rs>>4, rs&15
		if n == 0 {
			if r == 15 {
				k += 16
				zrl++
				continue
			}
			d.endOfBand(b, r, k == s.Ss)
			d.extraZeroRuns(b, zrl)
			d.startRun()
			return nil
		}
		k += r
		if k > s.Se {
			return FormatError("coefficient past the end of the spectral band")
		}
		if n+s.Al > 11 {
			return FormatError("AC coefficient out of range")
		}
		coeffs[zigzag[k]] = int16(extend(d.br.bits(n), n) * (1 << s.Al))
		k++
		zrl = 0
	}
	d.extraZeroRuns(b, zrl)
	d.runEnded = false
	return nil
}

// refineAC decodes the next bit of the AC coefficients of the spectral
// band of a block (Section G.1.2.3): a coefficient that becomes non-zero,
// coded with the run of zeros before it, and a correction bit for each
// that was already.
func (d *scanDecoder) refineAC(i, b int, coeffs []int16) error {
	s := d.s
	p := 1 << s.Al
	k := s.Ss
	if d.eobrun == 0 {
		zeroRun := false
		for k <= s.Se {
			rs := d.br.decode(d.ac[i])
			r, n := rs>>4, rs&15
			v := 0
			if n != 0 {
				if n != 1 {
					return FormatError("refined coefficient of a category other than 1")
				}
				v = p
				if d.br.bit() == 0 {
					v = -p
				}
				zeroRun = false
			} else if r != 15 {
				if zeroRun {
					// libjxl's reader rejects a ZRL before the end of
					// band, as its writer would not write it.
					return UnsupportedError("ZRL before the end of band of a refinement scan")
				}
				d.endOfBand(b, r, k == s.Ss)
				break
			} else {
				zeroRun = true
			}
			// Skip r coefficients that are zero, correcting those
			// that are not, and stop at the next zero.
			for ; k <= s.Se; k++ {
				z := zigzag[k]
				if coeffs[z] != 0 {
					d.correct(&coeffs[z], p)
				} else {
					if r == 0 {
						break
					}
					r--
				}
			}
			if v != 0 {
				if k > s.Se {
					return FormatError("coefficient past the end of the spectral band")
				}
				coeffs[zigzag[k]] = int16(v)
			}
			k++
		}
		if zeroRun {
			return UnsupportedError("ZRL at the end of the spectral band of a refinement scan")
		}
		if d.eobrun == 0 {
			d.runEnded = false
			return nil
		}
	}
	// The rest of the band is in an end-of-band run: only the correction
	// bits of the coefficients already non-zero are coded.
	for ; k <= s.Se; k++ {
		z := zigzag[k]
		if coeffs[z] != 0 {
			d.correct(&coeffs[z], p)
		}
	}
	d.startRun()
	return nil
}

// correct applies the next correction bit to a coefficient that is not
// zero, adding p to its magnitude (Section G.1.2.3).
func (d *scanDecoder) correct(c *int16, p int) {
	if d.br.bit() == 1 && int(*c)&p == 0 {
		if *c >= 0 {
			*c += int16(p)
		} else {
			*c -= int16(p)
		}
	}
}
