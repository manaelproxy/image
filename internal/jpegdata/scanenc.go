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

import "math/bits"

// scanEncoder writes the coded data of a scan, the Huffman coding of
// T.81, Annex F.1.2 for a sequential scan and Annex G.1.2 for a
// progressive one, with the choices that the model records and, for
// the others, those of libjxl's writer.
type scanEncoder struct {
	e    *encoder
	s    *Scan
	dc   [4]*huffmanCode
	ac   [4]*huffmanCode
	pred [4]int

	acc uint64 // bits not yet written, the last n of acc
	n   uint

	// eobrun is the length of the end-of-band run held back, coded with
	// the table runTable, and corr the correction bits of its blocks
	// (Section G.1.2.3).
	eobrun   int
	runTable *huffmanCode
	corr     []byte

	err error
}

// maxEOBRun is the longest end-of-band run, which libjxl's writer, as
// T.81's procedures, ends there (Table G.1, EOB14).
const maxEOBRun = 0x7fff

// encodeScan writes the coded data of scan s with the Huffman tables of
// each of its components and the restart interval ri.
func (e *encoder) encodeScan(s *Scan, dc, ac [4]*huffmanCode, ri int) error {
	j := e.j
	se := &scanEncoder{e: e, s: s, dc: dc, ac: ac}
	mx, my := j.scanSize(s)
	nblocks := 0
	for _, sc := range s.Components {
		c := &j.Components[sc.Component]
		if len(s.Components) == 1 {
			nblocks += mx * my
		} else {
			nblocks += mx * my * c.H * c.V
		}
	}
	if !sorted(s.ResetPoints, nil, nblocks) || !sorted(nil, s.ExtraZeroRuns, nblocks) {
		return FormatError("reset points or extra zero runs out of order or past the scan")
	}
	reset, zrl := s.ResetPoints, s.ExtraZeroRuns
	block := 0
	rst := 0
	for m := range mx * my {
		if ri > 0 && m > 0 && m%ri == 0 {
			se.flushRun()
			se.pad()
			se.e.buf = append(se.e.buf, 0xff, markerRST0+byte(rst))
			rst = (rst + 1) % 8
			se.pred = [4]int{}
		}
		if len(e.buf) >= flushSize {
			if err := e.flush(); err != nil {
				return err
			}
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
					if len(reset) > 0 && reset[0] == block {
						se.flushRun()
						reset = reset[1:]
					}
					extra := 0
					if len(zrl) > 0 && zrl[0].Block == block {
						extra = zrl[0].Count
						zrl = zrl[1:]
					}
					se.block(i, coeffs, extra)
					if se.err != nil {
						return se.err
					}
					block++
				}
			}
		}
	}
	se.flushRun()
	se.pad()
	return se.err
}

// sorted reports whether the blocks of points or runs are in increasing
// order and below n, and each run has a count of at least 1.
func sorted(points []int, runs []ZeroRuns, n int) bool {
	last := -1
	for _, b := range points {
		if b <= last || b >= n {
			return false
		}
		last = b
	}
	for _, r := range runs {
		if r.Block <= last || r.Block >= n || r.Count < 1 || r.Count > 4 {
			return false
		}
		last = r.Block
	}
	return true
}

// emitByte writes a byte of coded data, with a zero byte stuffed after
// 0xff (Section F.1.2.3).
func (se *scanEncoder) emitByte(b byte) {
	se.e.buf = append(se.e.buf, b)
	if b == 0xff {
		se.e.buf = append(se.e.buf, 0)
	}
}

// bits writes the n low bits of v, the most significant first.
func (se *scanEncoder) bits(v, n int) {
	se.acc = se.acc<<uint(n) | uint64(v)&(1<<uint(n)-1)
	se.n += uint(n)
	for se.n >= 8 {
		se.n -= 8
		se.emitByte(byte(se.acc >> se.n))
	}
}

// symbol writes the code of value v of table h.
func (se *scanEncoder) symbol(h *huffmanCode, v int) {
	if v > 255 || h.size[v] == 0 {
		if se.err == nil {
			se.err = FormatError("coefficient that the Huffman table does not code")
		}
		return
	}
	se.bits(int(h.code[v]), int(h.size[v]))
}

// pad fills the last byte with the padding bits of the file, or with
// ones (Section F.1.2.3).
func (se *scanEncoder) pad() {
	if se.n == 0 {
		return
	}
	n := 8 - int(se.n)
	if se.e.padding == nil {
		se.bits(1<<n-1, n)
		return
	}
	if len(se.e.padding) < n {
		if se.err == nil {
			se.err = FormatError("fewer padding bits than the file has")
		}
		se.bits(1<<n-1, n)
		return
	}
	for _, b := range se.e.padding[:n] {
		se.bits(int(b), 1)
	}
	se.e.padding = se.e.padding[n:]
}

// category returns the magnitude category of v (Tables F.1 and F.2) and
// its additional bits (Section F.1.2.1.1): the low bits of v, or of v - 1
// if v is negative.
func category(v int) (s, extra int) {
	a := v
	if v < 0 {
		a = -v
		v--
	}
	s = bits.Len(uint(a))
	return s, v
}

// dcDiff writes the difference of a DC coefficient (Section F.1.2.1).
func (se *scanEncoder) dcDiff(i, v int) {
	diff := v - se.pred[i]
	se.pred[i] = v
	s, extra := category(diff)
	se.symbol(se.dc[i], s)
	se.bits(extra, s)
}

// acValue writes a coefficient that is not zero after a run of r zeros, as
// the composite value RRRRSSSS and its additional bits (Section
// F.1.2.2.1).
func (se *scanEncoder) acValue(h *huffmanCode, r, v int) {
	s, extra := category(v)
	if s > 15 {
		if se.err == nil {
			se.err = FormatError("AC coefficient out of range")
		}
		return
	}
	se.symbol(h, r<<4|s)
	se.bits(extra, s)
}

// block writes block coeffs of component i of the scan, with extra ZRL
// symbols after its last non-zero coefficient.
func (se *scanEncoder) block(i int, coeffs []int16, extra int) {
	s := se.s
	if !se.e.j.Progressive() {
		se.sequential(i, coeffs, extra)
		return
	}
	if s.Ah == 0 {
		if s.Ss == 0 {
			se.dcDiff(i, int(coeffs[0])>>s.Al)
			return
		}
		se.firstAC(i, coeffs, extra)
		return
	}
	if s.Ss == 0 {
		se.bits(int(coeffs[0])>>s.Al&1, 1)
		return
	}
	se.refineAC(i, coeffs)
}

// sequential writes a block of a sequential scan (Section F.1.2), with
// ZRL symbols for runs of 16 zeros before a coefficient and EOB after the
// last, as encode_one_block of T.81's procedures and libjxl's writer
// (EncodeDCTBlockSequential) do.
func (se *scanEncoder) sequential(i int, coeffs []int16, extra int) {
	se.dcDiff(i, int(coeffs[0]))
	ac := se.ac[i]
	r := 0
	for k := 1; k < 64; k++ {
		v := int(coeffs[zigzag[k]])
		if v == 0 {
			r++
			continue
		}
		for ; r > 15; r -= 16 {
			se.symbol(ac, 0xf0)
		}
		se.acValue(ac, r, v)
		r = 0
	}
	for range extra {
		se.symbol(ac, 0xf0)
		r -= 16
	}
	if r > 0 {
		se.symbol(ac, 0x00)
	}
}

// endOfBand adds a block to the end-of-band run held back, with its
// correction bits, and ends the run at its longest.
func (se *scanEncoder) endOfBand(ac *huffmanCode, corr []byte) {
	if se.eobrun == 0 {
		se.runTable = ac
	}
	se.eobrun++
	se.corr = append(se.corr, corr...)
	if se.eobrun == maxEOBRun {
		se.flushRun()
	}
}

// flushRun writes the end-of-band run held back, as the symbol EOBn and
// the low n bits of its length (Table G.1), and the correction bits of
// its blocks.
func (se *scanEncoder) flushRun() {
	if se.eobrun > 0 {
		n := bits.Len(uint(se.eobrun)) - 1
		se.symbol(se.runTable, n<<4)
		se.bits(se.eobrun, n)
		se.eobrun = 0
	}
	for _, b := range se.corr {
		se.bits(int(b), 1)
	}
	se.corr = se.corr[:0]
}

// firstAC writes the AC coefficients of the spectral band of a block in
// the first scan that codes them, divided by the point transform
// (Section G.1.2.2), as libjxl's writer does (EncodeDCTBlockProgressive).
func (se *scanEncoder) firstAC(i int, coeffs []int16, extra int) {
	s := se.s
	ac := se.ac[i]
	r := 0
	for k := s.Ss; k <= s.Se; k++ {
		v := int(coeffs[zigzag[k]])
		a := v
		if v < 0 {
			a = -v
		}
		a >>= s.Al
		if a == 0 {
			r++
			continue
		}
		if v < 0 {
			a = -a
		}
		se.flushRun()
		for ; r > 15; r -= 16 {
			se.symbol(ac, 0xf0)
		}
		se.acValue(ac, r, a)
		r = 0
	}
	if extra > 0 {
		se.flushRun()
		for range extra {
			se.symbol(ac, 0xf0)
			r -= 16
		}
	}
	if r > 0 {
		se.endOfBand(ac, nil)
	}
}

// refineAC writes the next bit of the AC coefficients of the spectral
// band of a block (Section G.1.2.3), as libjxl's writer does
// (EncodeRefinementBits): a coefficient that becomes non-zero with its
// sign and the run of zeros before it, ZRL symbols only before such a
// coefficient, and the correction bits of the coefficients already
// non-zero after the symbol that follows them, or with the end-of-band
// run.
func (se *scanEncoder) refineAC(i int, coeffs []int16) {
	s := se.s
	ac := se.ac[i]
	var abs [64]int
	last := 0 // the last coefficient that becomes non-zero
	for k := s.Ss; k <= s.Se; k++ {
		v := int(coeffs[zigzag[k]])
		if v < 0 {
			v = -v
		}
		abs[k] = v >> s.Al
		if abs[k] == 1 {
			last = k
		}
	}
	var corr [64]byte
	nc := 0
	r := 0
	for k := s.Ss; k <= s.Se; k++ {
		if abs[k] == 0 {
			r++
			continue
		}
		for r > 15 && k <= last {
			se.flushRun()
			se.symbol(ac, 0xf0)
			r -= 16
			for _, b := range corr[:nc] {
				se.bits(int(b), 1)
			}
			nc = 0
		}
		if abs[k] > 1 {
			corr[nc] = byte(abs[k] & 1)
			nc++
			continue
		}
		se.flushRun()
		se.symbol(ac, r<<4|1)
		sign := 1
		if coeffs[zigzag[k]] < 0 {
			sign = 0
		}
		se.bits(sign, 1)
		for _, b := range corr[:nc] {
			se.bits(int(b), 1)
		}
		nc = 0
		r = 0
	}
	if r > 0 || nc > 0 {
		se.endOfBand(ac, corr[:nc])
	}
}
