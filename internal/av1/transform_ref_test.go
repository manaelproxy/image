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

package av1

// refInverseTransformOf is inverseTransform in its plain form, the one
// that inverse_gen.go unrolls: it applies the butterfly steps of the
// lists below one by one, interpreting each. It computes in the int32
// arithmetic of the specification, or in int64, whose result differs
// only if an int32 overflowed. TestInverseTransformReference and
// TestInverse1DReference check that inverseTransform and inverse1D give
// the same output in both for every input, so that unrolling them
// leaves what the decoder decodes and the encoder writes unchanged.
// The lists are also those that forward_gen.go transposes.

// coefficient is the integer type the reference inverse transforms
// compute in.
type coefficient interface{ ~int32 | ~int64 }

// round2Int64 is Round2 of Section 4.7 in 64 bits.
func round2Int64(x int64, n uint) int64 {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

// brev is brev of Section 7.13.2.1: the reversal of the low numBits
// bits of x.
func brev(numBits, x int) int {
	t := 0
	for i := range numBits {
		bit := (x >> i) & 1
		t += bit << (numBits - 1 - i)
	}
	return t
}

// cos128Lookup is Cos128_Lookup of Section 7.13.2.1.
var cos128Lookup = [65]int64{
	4096, 4095, 4091, 4085, 4076, 4065, 4052, 4036,
	4017, 3996, 3973, 3948, 3920, 3889, 3857, 3822,
	3784, 3745, 3703, 3659, 3612, 3564, 3513, 3461,
	3406, 3349, 3290, 3229, 3166, 3102, 3035, 2967,
	2896, 2824, 2751, 2675, 2598, 2520, 2440, 2359,
	2276, 2191, 2106, 2019, 1931, 1842, 1751, 1660,
	1567, 1474, 1380, 1285, 1189, 1092, 995, 897,
	799, 700, 601, 501, 401, 301, 201, 101, 0,
}

// cos128 is cos128 of Section 7.13.2.1, 4096 cos(angle π / 128) rounded.
func cos128(angle int) int64 {
	a := angle & 255
	switch {
	case a <= 64:
		return cos128Lookup[a]
	case a <= 128:
		return -cos128Lookup[128-a]
	case a <= 192:
		return -cos128Lookup[a-128]
	}
	return cos128Lookup[256-a]
}

// sin128 is sin128 of Section 7.13.2.1.
func sin128(angle int) int64 { return cos128(angle - 64) }

// A txOp is one step of a butterfly network: B(a, b, angle, flip, r) or,
// if hadamard is set, H(a, b, flip, r) of Section 7.13.2.1, with the
// cosine and sine of the angle of B looked up.
type txOp struct {
	a, b     uint8
	hadamard bool
	flip     bool
	cos, sin int16
}

// A txNetwork collects the steps of a 1D transform process in the order
// that Section 7.13.2 invokes them.
type txNetwork []txOp

func (n *txNetwork) b(a, b, angle int, flip bool) {
	*n = append(*n, txOp{a: uint8(a), b: uint8(b), flip: flip, cos: int16(cos128(angle)), sin: int16(sin128(angle))})
}

func (n *txNetwork) h(a, b int, flip bool) {
	*n = append(*n, txOp{a: uint8(a), b: uint8(b), hadamard: true, flip: flip})
}

// dctNetwork returns steps 2 to 31 of the inverse DCT process of Section
// 7.13.2.3 for a length of 1 << n; step 1 is the permutation dctPerm.
func dctNetwork(n int) txNetwork {
	var t txNetwork
	if n == 6 {
		for i := range 16 {
			t.b(32+i, 63-i, 63-4*brev(4, i), false)
		}
	}
	if n >= 5 {
		for i := range 8 {
			t.b(16+i, 31-i, 6+(brev(3, 7-i)<<3), false)
		}
	}
	if n == 6 {
		for i := range 16 {
			t.h(32+i*2, 33+i*2, i&1 != 0)
		}
	}
	if n >= 4 {
		for i := range 4 {
			t.b(8+i, 15-i, 12+(brev(2, 3-i)<<4), false)
		}
	}
	if n >= 5 {
		for i := range 8 {
			t.h(16+2*i, 17+2*i, i&1 != 0)
		}
	}
	if n == 6 {
		for i := range 4 {
			for j := range 2 {
				t.b(62-i*4-j, 33+i*4+j, 60-16*brev(2, i)+64*j, true)
			}
		}
	}
	if n >= 3 {
		for i := range 2 {
			t.b(4+i, 7-i, 56-32*i, false)
		}
	}
	if n >= 4 {
		for i := range 4 {
			t.h(8+2*i, 9+2*i, i&1 != 0)
		}
	}
	if n >= 5 {
		for i := range 2 {
			for j := range 2 {
				t.b(30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), true)
			}
		}
	}
	if n == 6 {
		for i := range 8 {
			for j := range 2 {
				t.h(32+i*4+j, 35+i*4-j, i&1 != 0)
			}
		}
	}
	for i := range 2 {
		t.b(2*i, 2*i+1, 32+16*i, i == 0)
	}
	if n >= 3 {
		for i := range 2 {
			t.h(4+2*i, 5+2*i, i != 0)
		}
	}
	if n >= 4 {
		for i := range 2 {
			t.b(14-i, 9+i, 48+64*i, true)
		}
	}
	if n >= 5 {
		for i := range 4 {
			for j := range 2 {
				t.h(16+4*i+j, 19+4*i-j, i&1 != 0)
			}
		}
	}
	if n == 6 {
		for i := range 2 {
			for j := range 4 {
				t.b(61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, true)
			}
		}
	}
	for i := range 2 {
		t.h(i, 3-i, false)
	}
	if n >= 3 {
		t.b(6, 5, 32, true)
	}
	if n >= 4 {
		for i := range 2 {
			for j := range 2 {
				t.h(8+4*i+j, 11+4*i-j, i != 0)
			}
		}
	}
	if n >= 5 {
		for i := range 4 {
			t.b(29-i, 18+i, 48+(i>>1)*64, true)
		}
	}
	if n == 6 {
		for i := range 4 {
			for j := range 4 {
				t.h(32+8*i+j, 39+8*i-j, i&1 != 0)
			}
		}
	}
	if n >= 3 {
		for i := range 4 {
			t.h(i, 7-i, false)
		}
	}
	if n >= 4 {
		for i := range 2 {
			t.b(13-i, 10+i, 32, true)
		}
	}
	if n >= 5 {
		for i := range 2 {
			for j := range 4 {
				t.h(16+i*8+j, 23+i*8-j, i != 0)
			}
		}
	}
	if n == 6 {
		for i := range 8 {
			angle := 112
			if i < 4 {
				angle = 48
			}
			t.b(59-i, 36+i, angle, true)
		}
	}
	if n >= 4 {
		for i := range 8 {
			t.h(i, 15-i, false)
		}
	}
	if n >= 5 {
		for i := range 4 {
			t.b(27-i, 20+i, 32, true)
		}
	}
	if n == 6 {
		for i := range 8 {
			t.h(32+i, 47-i, false)
			t.h(48+i, 63-i, true)
		}
	}
	if n >= 5 {
		for i := range 16 {
			t.h(i, 31-i, false)
		}
	}
	if n == 6 {
		for i := range 8 {
			t.b(55-i, 40+i, 32, true)
		}
		for i := range 32 {
			t.h(i, 63-i, false)
		}
	}
	return t
}

// adstNetwork returns the steps between the permutations of the inverse
// ADST8 process of Section 7.13.2.7 (n = 3) or the inverse ADST16
// process of Section 7.13.2.8 (n = 4).
func adstNetwork(n int) txNetwork {
	var t txNetwork
	if n == 3 {
		for i := range 4 {
			t.b(2*i, 2*i+1, 60-16*i, true)
		}
		for i := range 4 {
			t.h(i, 4+i, false)
		}
		for i := range 2 {
			t.b(4+3*i, 5+i, 48-32*i, true)
		}
		for i := range 2 {
			for j := range 2 {
				t.h(4*j+i, 2+4*j+i, false)
			}
		}
		for i := range 2 {
			t.b(2+4*i, 3+4*i, 32, true)
		}
		return t
	}
	for i := range 8 {
		t.b(2*i, 2*i+1, 62-8*i, true)
	}
	for i := range 8 {
		t.h(i, 8+i, false)
	}
	for i := range 2 {
		t.b(8+2*i, 9+2*i, 56-32*i, true)
		t.b(13+2*i, 12+2*i, 8+32*i, true)
	}
	for i := range 4 {
		for j := range 2 {
			t.h(8*j+i, 4+8*j+i, false)
		}
	}
	for i := range 2 {
		for j := range 2 {
			t.b(4+8*j+3*i, 5+8*j+i, 48-32*i, true)
		}
	}
	for i := range 2 {
		for j := range 4 {
			t.h(4*j+i, 2+4*j+i, false)
		}
	}
	for i := range 4 {
		t.b(2+4*i, 3+4*i, 32, true)
	}
	return t
}

// The networks and permutations of the DCT and the ADST, indexed by the
// base 2 logarithm of the length.
var (
	dctNetworks  = buildNetworks(2, 6, dctNetwork)
	adstNetworks = buildNetworks(3, 4, adstNetwork)
	// dctPerm is the inverse DCT array permutation process of Section
	// 7.13.2.2: T[i] = copyT[dctPerm[n][i]].
	dctPerm = buildPerms(2, 6, func(n, i int) int { return brev(n, i) })
	// adstInPerm is the inverse ADST input array permutation process of
	// Section 7.13.2.4: T[i] = copyT[adstInPerm[n][i]].
	adstInPerm = buildPerms(3, 4, func(n, i int) int {
		if i&1 != 0 {
			return i - 1
		}
		return 1<<n - i - 1
	})
	// adstOutPerm is the inverse ADST output array permutation process
	// of Section 7.13.2.5: T[i] = copyT[adstOutPerm[n][i]], negated for
	// odd i.
	adstOutPerm = buildPerms(3, 4, func(n, i int) int {
		a := (i >> 3) & 1
		b := ((i >> 2) & 1) ^ ((i >> 3) & 1)
		c := ((i >> 1) & 1) ^ ((i >> 2) & 1)
		d := (i & 1) ^ ((i >> 1) & 1)
		return (d<<3 | c<<2 | b<<1 | a) >> (4 - n)
	})
)

func buildNetworks(lo, hi int, build func(n int) txNetwork) (nets [7]txNetwork) {
	for n := lo; n <= hi; n++ {
		nets[n] = build(n)
	}
	return nets
}

func buildPerms(lo, hi int, idx func(n, i int) int) (perms [7][]uint8) {
	for n := lo; n <= hi; n++ {
		perms[n] = make([]uint8, 1<<n)
		for i := range perms[n] {
			perms[n][i] = uint8(idx(n, i))
		}
	}
	return perms
}

// refInverseNetwork applies the steps of a network to t, B and H as
// Section 7.13.2.1 specifies them, with the intermediate clamping range
// r.
//
// The products are computed in 64 bits. Section 7.13.2.1 requires a
// conformant stream to keep what B stores within r bits, which this
// does not check: a stream that breaks it decodes to what the
// arithmetic gives.
func refInverseNetwork[E coefficient](net txNetwork, t []E, r uint) {
	lo, hi := -int64(1)<<(r-1), int64(1)<<(r-1)-1
	for _, op := range net {
		a, b := int(op.a), int(op.b)
		if op.hadamard {
			if op.flip {
				a, b = b, a
			}
			x, y := int64(t[a]), int64(t[b])
			t[a] = E(clip3(lo, hi, x+y))
			t[b] = E(clip3(lo, hi, x-y))
			continue
		}
		ta, tb := int64(t[a]), int64(t[b])
		c, s := int64(op.cos), int64(op.sin)
		x := round2Int64(ta*c-tb*s, 12)
		y := round2Int64(ta*s+tb*c, 12)
		if op.flip {
			x, y = y, x
		}
		t[a], t[b] = E(x), E(y)
	}
}

// refPermute sets t[i] to t[perm[i]], negated for odd i if negateOdd is
// set.
func refPermute[E coefficient](t []E, perm []uint8, negateOdd bool) {
	var c [64]E
	copy(c[:], t)
	for i, p := range perm {
		v := c[p]
		if negateOdd && i&1 != 0 {
			v = -v
		}
		t[i] = v
	}
}

// refInverseDCT is the inverse DCT process of Section 7.13.2.3 for a length
// of 1 << n.
func refInverseDCT[E coefficient](t []E, n int, r uint) {
	refPermute(t, dctPerm[n], false)
	refInverseNetwork(dctNetworks[n], t, r)
}

// refInverseADST4 is the inverse ADST4 process of Section 7.13.2.6.
func refInverseADST4[E coefficient](t []E) {
	t0, t1, t2, t3 := int64(t[0]), int64(t[1]), int64(t[2]), int64(t[3])
	var s [7]int64
	s[0] = sinpi19 * t0
	s[1] = sinpi29 * t0
	s[2] = sinpi39 * t1
	s[3] = sinpi49 * t2
	s[4] = sinpi19 * t2
	s[5] = sinpi29 * t3
	s[6] = sinpi49 * t3
	a7 := t0 - t2
	b7 := a7 + t3

	s[0] = s[0] + s[3]
	s[1] = s[1] - s[4]
	s[3] = s[2]
	s[2] = sinpi39 * b7

	s[0] = s[0] + s[5]
	s[1] = s[1] - s[6]

	x0 := s[0] + s[3]
	x1 := s[1] + s[3]
	x2 := s[2]
	x3 := s[0] + s[1]

	x3 = x3 - s[3]

	t[0] = E(round2Int64(x0, 12))
	t[1] = E(round2Int64(x1, 12))
	t[2] = E(round2Int64(x2, 12))
	t[3] = E(round2Int64(x3, 12))
}

// refInverseADST is the inverse ADST process of Section 7.13.2.9 for a
// length of 1 << n.
func refInverseADST[E coefficient](t []E, n int, r uint) {
	if n == 2 {
		refInverseADST4(t)
		return
	}
	refPermute(t, adstInPerm[n], false)
	refInverseNetwork(adstNetworks[n], t, r)
	refPermute(t, adstOutPerm[n], true)
}

// refInverseIdentity is the inverse identity transform process of Section
// 7.13.2.15 for a length of 1 << n, with the processes of Sections
// 7.13.2.11 to 7.13.2.14.
func refInverseIdentity[E coefficient](t []E, n int) {
	for i, v := range t {
		x := int64(v)
		switch n {
		case 2:
			x = round2Int64(x*5793, 12)
		case 3:
			x *= 2
		case 4:
			x = round2Int64(x*11586, 12)
		default:
			x *= 4
		}
		t[i] = E(x)
	}
}

// refInverseWHT is the inverse Walsh-Hadamard transform process of Section
// 7.13.2.10.
func refInverseWHT[E coefficient](t []E, shift uint) {
	a := t[0] >> shift
	c := t[1] >> shift
	d := t[2] >> shift
	b := t[3] >> shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	t[0], t[1], t[2], t[3] = a, b, c, d
}

// refInverse1D applies the inverse 1D transform kind to t, of length 1 << n,
// with the intermediate clamping range r.
func refInverse1D[E coefficient](t []E, kind tx1D, n int, r uint) {
	switch kind {
	case tx1DCT:
		refInverseDCT(t, n, r)
	case tx1ADST, tx1FlipADST:
		refInverseADST(t, n, r)
	default:
		refInverseIdentity(t, n)
	}
}

// refInverseTransformOf is inverseTransform computed in E, its steps
// applied one by one.
func refInverseTransformOf[E coefficient](residual []E, dequant []int32, txSz txSize, typ txType, bitDepth int, lossless bool) {
	if !validTransform(txSz, typ) || lossless && txSz != tx4x4 {
		panic("av1: invalid transform")
	}
	log2W, log2H := int(txWidthLog2[txSz]), int(txHeightLog2[txSz])
	w, h := 1<<log2W, 1<<log2H
	tw, th := min(w, 32), min(h, 32)
	residual = residual[:w*h]
	dequant = dequant[:tw*th]
	rowShift, colShift := transformRowShift[txSz], uint(4)
	if lossless {
		rowShift, colShift = 0, 0
	}
	rowClampRange := uint(bitDepth + 8)
	colClampRange := uint(max(bitDepth+6, 16))
	colLo, colHi := -int64(1)<<(colClampRange-1), int64(1)<<(colClampRange-1)-1
	maxCoeff := int64(1) << (7 + bitDepth)
	kinds := txTypeKinds[typ]
	var t [64]E

	for i := range h {
		out := residual[i*w : (i+1)*w]
		if i >= th {
			// Every 1D transform maps zeros to zeros.
			clear(out)
			continue
		}
		row := t[:w]
		for j := range tw {
			row[j] = E(clip3(-maxCoeff, maxCoeff-1, int64(dequant[i*tw+j])))
		}
		clear(row[tw:])
		if log2W-log2H == 1 || log2H-log2W == 1 {
			for j, v := range row {
				row[j] = E(round2Int64(int64(v)*2896, 12))
			}
		}
		if lossless {
			refInverseWHT(row, 2)
		} else {
			refInverse1D(row, kinds[1], log2W, rowClampRange)
		}
		for j, v := range row {
			out[j] = E(clip3(colLo, colHi, round2Int64(int64(v), rowShift)))
		}
	}

	for j := range w {
		col := t[:h]
		for i := range col {
			col[i] = residual[i*w+j]
		}
		if lossless {
			refInverseWHT(col, 0)
		} else {
			refInverse1D(col, kinds[0], log2H, colClampRange)
		}
		for i, v := range col {
			residual[i*w+j] = E(round2Int64(int64(v), colShift))
		}
	}

	flipUD, flipLR := txFlips(typ)
	if flipUD {
		for i := range h / 2 {
			a, b := residual[i*w:(i+1)*w], residual[(h-1-i)*w:(h-i)*w]
			for j := range w {
				a[j], b[j] = b[j], a[j]
			}
		}
	}
	if flipLR {
		for i := range h {
			row := residual[i*w : (i+1)*w]
			for j := range w / 2 {
				row[j], row[w-1-j] = row[w-1-j], row[j]
			}
		}
	}
}
