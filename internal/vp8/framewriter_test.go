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

package vp8

import "encoding/binary"

// This file holds a writer of arbitrary VP8 key frames for testing the
// decoder: it codes every field of the frame header and every macroblock
// mode and coefficient as given, including the features that the encoder
// does not use, so that tests can reach every path of the decoder and
// compare it with an independent one.

// testSegmentation is update_segmentation() of RFC 6386, Section 19.2.
type testSegmentation struct {
	updateMap, updateData, absolute bool
	quant, filter                   [4]int
	// probs are the segment tree probabilities; a negative one is not
	// sent.
	probs [3]int
}

// testDeltas is mb_lf_adjustments() with mode_ref_lf_delta_update set
// when update is.
type testDeltas struct {
	update    bool
	ref, mode [4]int
}

// testFrame describes a key frame for writeTestFrame.
type testFrame struct {
	width, height        int
	colorSpace, clamping int
	segmentation         *testSegmentation // nil when disabled.
	simple               bool
	level, sharpness     int
	deltas               *testDeltas // nil when loop_filter_adj_enable is 0.
	log2Partitions       int
	q                    int
	qDeltas              [5]int
	// probs are the token probabilities, and updated marks those sent
	// as updates; the others must hold the default.
	probs   tokenProbTable
	updated [numBlockTypes][numBands][numContexts][numTokenProbs]bool
	// skipProb is prob_skip_false, or negative when mb_no_skip_coeff is
	// 0.
	skipProb int
	mbs      []testMB // Raster order, (width+15)/16 × (height+15)/16.
	// tag overrides the frame tag when not 0, except for the size of the
	// first partition.
	tag uint32
}

// testMB is a macroblock of a testFrame. coeffs are quantized levels in
// token order, laid out as macroblock.coeffs; the Y blocks of a
// macroblock that is not B_PRED must have no level at position 0, which
// its Y2 block carries.
type testMB struct {
	segment       int
	skip          bool
	yMode, uvMode uint8
	bModes        [16]uint8
	coeffs        [25][16]int16
}

// writeTestFrame codes f as RFC 6386, Section 19, lays it out.
func writeTestFrame(f *testFrame) []byte {
	mbw := (f.width + 15) / 16
	fp := newBoolEncoder()
	fp.putLiteral(uint32(f.colorSpace), 1)
	fp.putLiteral(uint32(f.clamping), 1)
	if s := f.segmentation; s != nil {
		fp.putLiteral(1, 1)
		fp.putBool(s.updateMap, 128)
		fp.putBool(s.updateData, 128)
		if s.updateData {
			fp.putBool(s.absolute, 128)
			for _, v := range s.quant {
				putOptionalSigned(fp, v, 7)
			}
			for _, v := range s.filter {
				putOptionalSigned(fp, v, 6)
			}
		}
		if s.updateMap {
			for _, p := range s.probs {
				fp.putBool(p >= 0, 128)
				if p >= 0 {
					fp.putLiteral(uint32(p), 8)
				}
			}
		}
	} else {
		fp.putLiteral(0, 1)
	}
	fp.putBool(f.simple, 128)
	fp.putLiteral(uint32(f.level), 6)
	fp.putLiteral(uint32(f.sharpness), 3)
	if dl := f.deltas; dl != nil {
		fp.putLiteral(1, 1)
		fp.putBool(dl.update, 128)
		if dl.update {
			for _, v := range dl.ref {
				putOptionalSigned(fp, v, 6)
			}
			for _, v := range dl.mode {
				putOptionalSigned(fp, v, 6)
			}
		}
	} else {
		fp.putLiteral(0, 1)
	}
	fp.putLiteral(uint32(f.log2Partitions), 2)
	fp.putLiteral(uint32(f.q), 7)
	for _, v := range f.qDeltas {
		putOptionalSigned(fp, v, 4)
	}
	fp.putLiteral(0, 1) // refresh_entropy_probs.
	for t := range numBlockTypes {
		for b := range numBands {
			for c := range numContexts {
				for n := range numTokenProbs {
					u := f.updated[t][b][c][n]
					fp.putBool(u, coeffUpdateProbs[t][b][c][n])
					if u {
						fp.putLiteral(uint32(f.probs[t][b][c][n]), 8)
					}
				}
			}
		}
	}
	fp.putBool(f.skipProb >= 0, 128)
	if f.skipProb >= 0 {
		fp.putLiteral(uint32(f.skipProb), 8)
	}

	// The macroblock headers, Section 19.3.
	above := make([]uint8, 4*mbw)
	var left [4]uint8
	for i := range f.mbs {
		mb := &f.mbs[i]
		if i%mbw == 0 {
			left = [4]uint8{}
		}
		if s := f.segmentation; s != nil && s.updateMap {
			p := func(j int) uint8 {
				if s.probs[j] < 0 {
					return defaultSegmentProb
				}
				return uint8(s.probs[j])
			}
			fp.putBool(mb.segment >= 2, p(0))
			if mb.segment < 2 {
				fp.putBool(mb.segment == 1, p(1))
			} else {
				fp.putBool(mb.segment == 3, p(2))
			}
		}
		if f.skipProb >= 0 {
			fp.putBool(mb.skip, uint8(f.skipProb))
		}
		a := above[4*(i%mbw):][:4]
		if mb.yMode == predB {
			fp.putBool(false, kfYModeProbs[0])
			for b, m := range mb.bModes {
				putBMode(fp, &kfBModeProbs[a[b%4]][left[b/4]], m)
				a[b%4], left[b/4] = m, m
			}
		} else {
			putKFYMode(fp, mb.yMode)
			for j := range 4 {
				a[j], left[j] = impliedBMode[mb.yMode], impliedBMode[mb.yMode]
			}
		}
		putUVMode(fp, mb.uvMode)
	}
	first := fp.finish()

	parts := make([]*boolEncoder, 1<<f.log2Partitions)
	for i := range parts {
		parts[i] = newBoolEncoder()
	}
	f.writeTokens(parts)

	tag := f.tag
	if tag == 0 {
		tag = 1 << 4 // A shown key frame of version 0.
	}
	tag = tag&(1<<5-1) | uint32(len(first))<<5
	out := []byte{byte(tag), byte(tag >> 8), byte(tag >> 16), 0x9d, 0x01, 0x2a}
	out = binary.LittleEndian.AppendUint16(out, uint16(f.width))
	out = binary.LittleEndian.AppendUint16(out, uint16(f.height))
	out = append(out, first...)
	var data [][]byte
	for _, p := range parts {
		data = append(data, p.finish())
	}
	for _, d := range data[:len(data)-1] {
		n := len(d)
		out = append(out, byte(n), byte(n>>8), byte(n>>16))
	}
	for _, d := range data {
		out = append(out, d...)
	}
	return out
}

// writeTokens codes the residual of every macroblock, row r into
// partition r modulo their number, Section 13.
func (f *testFrame) writeTokens(parts []*boolEncoder) {
	mbw := (f.width + 15) / 16
	above := make([]tokenContexts, mbw)
	var left tokenContexts
	for i := range f.mbs {
		mb := &f.mbs[i]
		mbx := i % mbw
		if mbx == 0 {
			left = tokenContexts{}
		}
		a := &above[mbx]
		hasY2 := mb.yMode != predB
		if f.skipProb >= 0 && mb.skip {
			*a = tokenContexts{y2: a.y2 && !hasY2}
			left = tokenContexts{y2: left.y2 && !hasY2}
			continue
		}
		w := &tokenWriter{enc: parts[(i/mbw)%len(parts)], probs: &f.probs}
		yType, first := blockTypeYWithDC, 0
		if hasY2 {
			nz := w.putBlock(&mb.coeffs[blockY2], blockTypeY2, 0, ctxOf(a.y2, left.y2))
			a.y2, left.y2 = nz, nz
			yType, first = blockTypeYAfterY2, 1
		}
		for b := range 16 {
			c, r := b%4, b/4
			nz := w.putBlock(&mb.coeffs[blockY+b], yType, first, ctxOf(a.y[c], left.y[r]))
			a.y[c], left.y[r] = nz, nz
		}
		for b := range 4 {
			c, r := b%2, b/2
			nz := w.putBlock(&mb.coeffs[blockU+b], blockTypeUV, 0, ctxOf(a.u[c], left.u[r]))
			a.u[c], left.u[r] = nz, nz
		}
		for b := range 4 {
			c, r := b%2, b/2
			nz := w.putBlock(&mb.coeffs[blockV+b], blockTypeUV, 0, ctxOf(a.v[c], left.v[r]))
			a.v[c], left.v[r] = nz, nz
		}
	}
}

func putOptionalSigned(e *boolEncoder, v int, n uint) {
	e.putBool(v != 0, 128)
	if v != 0 {
		e.putSigned(v, n)
	}
}

// putBMode writes a subblock mode with bmode_tree, RFC 6386, Section 11.2.
func putBMode(e *boolEncoder, p *[numBModes - 1]uint8, m uint8) {
	e.putBool(m != bDC, p[0])
	if m == bDC {
		return
	}
	e.putBool(m != bTM, p[1])
	if m == bTM {
		return
	}
	e.putBool(m != bVE, p[2])
	if m == bVE {
		return
	}
	right := m == bLD || m == bVL || m == bHD || m == bHU
	e.putBool(right, p[3])
	if !right {
		e.putBool(m != bHE, p[4])
		if m != bHE {
			e.putBool(m == bVR, p[5])
		}
		return
	}
	e.putBool(m != bLD, p[6])
	if m == bLD {
		return
	}
	e.putBool(m != bVL, p[7])
	if m == bVL {
		return
	}
	e.putBool(m == bHU, p[8])
}
