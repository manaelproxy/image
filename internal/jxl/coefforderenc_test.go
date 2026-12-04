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

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestPermuteOrders checks the permutations of a group of varblocks
// whose non-zero coefficients are placed by hand: the positions by their
// counts, most often first, ties and the lowest frequencies in the
// natural order; no permutation for a channel whose counts leave it in
// the natural order; and none for one whose permutation saves too few
// zero coefficients for its Lehmer code.
func TestPermuteOrders(t *testing.T) {
	natural8, natural16 := encoderOrder(DCT8), encoderOrder(DCT16x8)
	g := HFGroup{Width: 10, Height: 1}
	for x := range 8 {
		g.Varblocks = append(g.Varblocks, Varblock{X: x, Type: DCT8})
	}
	g.Varblocks = append(g.Varblocks, Varblock{X: 8, Type: DCT16x8})
	for c := range g.Coeffs {
		g.Coeffs[c] = make([]int32, 8*64+128)
	}
	set := func(c, offset int, natural []uint32, k int, v int32) {
		g.Coeffs[c][offset+int(natural[k])] = v
	}
	for i := range 8 {
		offset := 64 * i
		// Y: position 10 in every varblock, 5 in half of them, and the
		// lowest frequency, which stays in place, in every one. The
		// permutation saves 9 zeros in each, and 4 more in half.
		set(1, offset, natural8, 0, 7)
		set(1, offset, natural8, 10, -1)
		if i%2 == 0 {
			set(1, offset, natural8, 5, 3)
		}
		// B: position 1, already first.
		set(2, offset, natural8, 1, 1)
	}
	// X: position 10 in one varblock, which saves too few zeros.
	set(0, 0, natural8, 10, 1)
	// X of the DCT16x8: the last position, which comes after its 2
	// lowest frequencies.
	set(0, 8*64, natural16, 127, 2)

	p := permuteOrders([]HFGroup{g}, ChromaSubsampling{})
	want := make([]uint32, 64)
	want[0], want[1], want[2] = 0, 10, 5
	k := 3
	for i := range uint32(64) {
		if i != 0 && i != 10 && i != 5 {
			want[k] = i
			k++
		}
	}
	if got := p[transformOrder[DCT8]][1]; !slices.Equal(got, want) {
		t.Errorf("Y of DCT8: %v, want %v", got, want)
	}
	if got := p[transformOrder[DCT8]][0]; got != nil {
		t.Errorf("X of DCT8: %v, want the natural order", got)
	}
	if got := p[transformOrder[DCT8]][2]; got != nil {
		t.Errorf("B of DCT8: %v, want the natural order", got)
	}
	want = make([]uint32, 128)
	want[0], want[1], want[2] = 0, 1, 127
	for i := 3; i < 128; i++ {
		want[i] = uint32(i - 1)
	}
	if got := p[transformOrder[DCT16x8]][0]; !slices.Equal(got, want) {
		t.Errorf("X of DCT16x8: %v, want %v", got, want)
	}
	for ord := range p {
		if ord != int(transformOrder[DCT8]) && ord != int(transformOrder[DCT16x8]) && permutes(p, ord) {
			t.Errorf("order %d permuted, which no varblock uses", ord)
		}
	}

	o := p.orders()
	for k, i := range p[transformOrder[DCT8]][1] {
		if o[transformOrder[DCT8]][1][k] != natural8[i] {
			t.Fatalf("Y of DCT8: position %d is %d, want %d", k, o[transformOrder[DCT8]][1][k], natural8[i])
		}
	}
	if !slices.Equal(o[transformOrder[DCT8]][0], natural8) || !slices.Equal(o[transformOrder[DCT16]][1], encoderOrder(DCT16)) {
		t.Error("the natural orders are not kept")
	}
}

// TestWriteCoeffOrders writes random permutations of the orders of the
// types that the encoder writes, the lowest frequencies left in place,
// and of some channels only, and checks that readCoeffOrders reads the
// orders back.
func TestWriteCoeffOrders(t *testing.T) {
	var used uint32
	for _, tt := range encoderTypes {
		used |= 1 << tt
	}
	rng := rand.New(rand.NewPCG(35, 9))
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			p := new(orderPermutations)
			for _, tt := range encoderTypes {
				ord := transformOrder[tt]
				bw, bh := tt.Blocks()
				covered := bw * bh
				for c := range p[ord] {
					// The first case permutes nothing, the second
					// everything, and the others some channels.
					if i == 0 || i > 1 && rng.IntN(2) == 0 {
						continue
					}
					perm := make([]uint32, 64*covered)
					for k := range perm {
						perm[k] = uint32(k)
					}
					tail := perm[covered:]
					switch rng.IntN(3) {
					case 0:
						rng.Shuffle(len(tail), func(a, b int) { tail[a], tail[b] = tail[b], tail[a] })
					case 1:
						slices.Reverse(tail)
					default:
						tail[0], tail[len(tail)-1] = tail[len(tail)-1], tail[0]
					}
					p[ord][c] = perm
				}
			}
			var w bitWriter
			writeCoeffOrders(&w, p)
			r := newBitReader(w.b)
			got := readCoeffOrders(r, used)
			if r.err != nil {
				t.Fatal(r.err)
			}
			want := p.orders()
			for _, tt := range encoderTypes {
				ord := transformOrder[tt]
				for c := range want[ord] {
					if !slices.Equal(got[ord][c], want[ord][c]) {
						t.Fatalf("order %d, channel %d: %v, want %v", ord, c, got[ord][c], want[ord][c])
					}
				}
			}
		})
	}
}

// TestEncodeHFPermutesOrders checks that the encoder permutes an order
// of a corpus illustration with the fine quantiser, so that the round
// trips of TestEncodeHFCorpus check permuted orders.
func TestEncodeHFPermutesOrders(t *testing.T) {
	var xyb [3]Plane
	for _, c := range imagetest.Corpus() {
		if c.Name == "illustration-nrgba" {
			xyb = linearCorpusImage(c.Image)
		}
	}
	linearToXYB(&xyb, 255)
	qc := hfQuantizers[0]
	_, _, fr, err := encodeVarDCTFrame(t, &xyb, qc.q, qc.quant)
	if err != nil {
		t.Fatal(err)
	}
	var tables [numQuantTables]quantEncoding
	qf, err := quantizeHF(&xyb, &fr.Dimensions, frameDequantizer(&fr.Header, qc.q, &tables), qc.q.lfSteps(&defaultLFFactors), qc.quant)
	if err != nil {
		t.Fatal(err)
	}
	p := permuteOrders(qf.groups, ChromaSubsampling{})
	for ord := range p {
		if permutes(p, ord) {
			return
		}
	}
	t.Fatal("no order permuted")
}

// permutes reports whether p permutes a channel of order ord.
func permutes(p *orderPermutations, ord int) bool {
	for _, perm := range p[ord] {
		if perm != nil {
			return true
		}
	}
	return false
}
