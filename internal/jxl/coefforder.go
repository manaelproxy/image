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

package jxl

// The HF coefficients of a varblock are coded in a coefficient order,
// which the transform types share in 13 groups, each of one size of
// varblock (Sneyers et al. 2025, Section 6.4.2). The coefficients of a
// varblock of W × H blocks lie in a matrix of 8·min(W, H) rows and
// 8·max(W, H) columns, row by row, so that a varblock taller than wide
// has its coefficients transposed; an order lists the positions in this
// matrix in the order in which they are coded.

// transformOrder is the coefficient order of each transform type
// (kStrategyOrder in libjxl's lib/jxl/coeff_order.h): the 8 × 8
// transforms share the order of DCT8 but for that of DCT8 itself, and
// the DCTs of the same two sizes share one.
var transformOrder = [numTransformTypes]uint8{
	0, 1, 1, 1, 2, 3, 4, 4, 5, 5, 6, 6, 1, 1,
	1, 1, 1, 1, 7, 8, 8, 9, 10, 10, 11, 12, 12,
}

// orderTransform is the first transform type of each coefficient order,
// which gives its size.
var orderTransform = [numOrders]TransformType{
	DCT8, Identity, DCT16, DCT32, DCT16x8, DCT32x8, DCT32x16,
	DCT64, DCT64x32, DCT128, DCT128x64, DCT256, DCT256x128,
}

// orderDist is the distribution of the set of coefficient orders that a
// pass codes (kOrderEnc in libjxl's lib/jxl/frame_header.h): a bit for
// each order, of which the usual sets have codes of their own.
var orderDist = [4]dist{val(0x5f), val(0x13), val(0), bitsOffset(numOrders, 0)}

// naturalOrder returns the natural coefficient order of a varblock of
// type t (Sneyers et al. 2025, Section 6.4.2;
// AcStrategy::ComputeNaturalCoeffOrder in libjxl's
// lib/jxl/ac_strategy.cc). Its first coefficients are the lowest
// frequencies, one for each block of the varblock, in raster order,
// which the LF image codes; the others follow the zig-zag of a square of
// the wider side of the varblock, along each diagonal down to the left
// on an odd diagonal and up to the right on an even one, of which a
// varblock k times as wide as tall keeps every k-th row.
func naturalOrder(t TransformType) []uint32 {
	bw, bh := t.Blocks()
	cx, cy := max(bw, bh), min(bw, bh)
	n, ratio := 8*cx, cx/cy
	order := make([]uint32, 64*cx*cy)
	next := cx * cy
	for s := range 2*n - 1 {
		for i := max(0, s-n+1); i <= min(s, n-1); i++ {
			x, y := i, s-i
			if s%2 == 1 {
				x, y = s-i, i
			}
			if y%ratio != 0 {
				continue
			}
			y /= ratio
			pos := uint32(y*n + x)
			if x < cx && y < cy {
				order[y*cx+x] = pos
			} else {
				order[next] = pos
				next++
			}
		}
	}
	return order
}

// coeffOrders holds the coefficient order of each channel, X, Y and B,
// for each of the 13 orders, nil for an order that no varblock of the
// frame uses.
type coeffOrders [numOrders][3][]uint32

// readCoeffOrders reads the coefficient orders of a pass (Sneyers et al.
// 2025, Section 6.4.2; DecodeCoeffOrders in libjxl's
// lib/jxl/coeff_order.cc), of a frame whose varblocks use the transform
// types of the bits of used: the set of the orders that the pass
// permutes, and, if it is not empty, an entropy code shared by the
// permutations, then a permutation of the natural order of each channel
// of each order in the set, in the order of their indices, as a Lehmer
// code that leaves the lowest frequencies in place, and the final ANS
// state. The others keep their natural order. The permutation of an
// order that no varblock uses is read and checked but not kept, so that
// what is allocated is bounded by the varblocks of the frame.
func readCoeffOrders(r *bitReader, used uint32) *coeffOrders {
	usedOrders := r.u32(orderDist)
	var d *symbolDecoder
	if r.err == nil && usedOrders != 0 {
		code := readEntropyCode(r, permutationContexts, false)
		if code == nil {
			return nil
		}
		d = newSymbolDecoder(r, code, 0)
	}
	var usedOrder [numOrders]bool
	for t := range numTransformTypes {
		if used&(1<<t) != 0 {
			usedOrder[transformOrder[t]] = true
		}
	}
	o := new(coeffOrders)
	for ord, t := range orderTransform {
		if r.err != nil {
			return nil
		}
		if !usedOrder[ord] && usedOrders&(1<<ord) == 0 {
			continue
		}
		bw, bh := t.Blocks()
		llf := uint64(bw * bh)
		var natural []uint32
		if usedOrder[ord] {
			natural = naturalOrder(t)
		}
		for c := range o[ord] {
			if usedOrders&(1<<ord) == 0 {
				o[ord][c] = natural
				continue
			}
			lehmer := readLehmer(r, d, llf, 64*llf, usedOrder[ord])
			if r.err != nil {
				return nil
			}
			if !usedOrder[ord] {
				continue
			}
			perm := decodeLehmer(lehmer)
			for k, p := range perm {
				perm[k] = natural[p]
			}
			o[ord][c] = perm
		}
	}
	if d != nil {
		d.checkFinalState(r)
	}
	if r.err != nil {
		return nil
	}
	return o
}
