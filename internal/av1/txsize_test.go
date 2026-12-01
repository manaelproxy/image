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

import (
	"image"
	"math/rand/v2"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestTxSizeTables checks Split_Tx_Size and Max_Tx_Depth against what
// Sections 5.11.15 and 5.11.36 say of them: a transform size splits into
// four of half its width and height if it is square, and otherwise into
// two of half its larger dimension, as transform_tree() splits a block,
// and Max_Tx_Depth is the number of times the largest transform size of
// a block size splits down to TX_4X4.
func TestTxSizeTables(t *testing.T) {
	for s := range txSizes {
		w, h := int(txWidth[s]), int(txHeight[s])
		if s == tx4x4 {
			continue
		}
		switch {
		case w > h:
			w /= 2
		case w < h:
			h /= 2
		default:
			w, h = w/2, h/2
		}
		if got := splitTxSize[s]; got != findTxSize(w, h) {
			t.Errorf("Split_Tx_Size of %d × %d is %d × %d, want %d × %d", txWidth[s], txHeight[s], txWidth[got], txHeight[got], w, h)
		}
	}
	for bs := range blockSizes {
		n := 0
		for s := maxTxSizeRect[bs]; s != tx4x4; s = splitTxSize[s] {
			n++
		}
		if int(maxTxDepthOf[bs]) != n {
			t.Errorf("Max_Tx_Depth of block size %d is %d, want %d", bs, maxTxDepthOf[bs], n)
		}
	}
}

// TestTxSizeSelect checks that the decoder reads back the transform
// sizes that randomChooser chose in a frame with TX_MODE_SELECT, both
// those that tx_depth codes and the transform size trees of blocks that
// use intra block copy, as InterTxSizes records them over each block,
// and that the frames code both, with and without a lossless segment,
// whose blocks code none.
func TestTxSizeSelect(t *testing.T) {
	src := toYCbCr420(imagetest.Corpus()[1].Image).SubImage(image.Rect(0, 0, 320, 320))
	for _, tc := range []struct {
		name   string
		params encodeParams
	}{
		{"intra", encodeParams{baseQIdx: testBaseQIdx, filterIntra: true, edgeFilter: true, screenContent: true}},
		{"intrabc", encodeParams{baseQIdx: testBaseQIdx, intrabc: true}},
		{"intrabc-lossless-segment", encodeParams{baseQIdx: testBaseQIdx, intrabc: true, header: segmentHeader(segmentsLossless, false, 0, false, 0, false)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want []txSizeChoice
			p := tc.params
			p.txModeSelect = true
			p.choose = func(*source) blockChooser {
				return &recordTxSizes{randomChooser{r: rand.New(rand.NewPCG(2, 1))}, &want}
			}
			e := checkRoundTrip(t, src, p)
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				t.Fatal(err)
			}
			fr := tu.Frames[0]
			if fr.Header.TxMode != TxModeSelect {
				t.Fatalf("TxMode %d, want TX_MODE_SELECT", fr.Header.TxMode)
			}
			var u intraToolUse
			f, err := decodeTilesWith(tu.Sequence, fr.Header, fr.Tiles, func(t *tileCoder) { t.uses = &u })
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d blocks with tx_depth other than 0, %d that split with txfm_split", u.txDepth, u.txfmSplit)
			if u.txDepth == 0 || (u.txfmSplit > 0) != tc.params.intrabc {
				t.Errorf("%d blocks with tx_depth other than 0, %d that split with txfm_split", u.txDepth, u.txfmSplit)
			}
			for _, c := range want {
				if got := f.interTxSizes[c.mi]; got != c.txSz {
					t.Fatalf("InterTxSizes at %d, %d is %d, want %d", c.mi/f.miCols, c.mi%f.miCols, got, c.txSz)
				}
			}
		})
	}
}

// txSizeChoice is the transform size chosen for the mode info unit at
// index mi of the frame.
type txSizeChoice struct {
	mi   int
	txSz txSize
}

// recordTxSizes is randomChooser, which records in choices the
// transform size it chose for each mode info unit of each block inside
// the frame: TxSize, or for a block that codes a transform size tree,
// what it set InterTxSizes to.
type recordTxSizes struct {
	randomChooser
	choices *[]txSizeChoice
}

func (c *recordTxSizes) modes(t *tileCoder) {
	c.randomChooser.modes(t)
	b, f := &t.b, t.f
	tree := b.useIntrabc && !b.skip && !b.lossless && b.miSize > block4x4
	for r := b.miRow; r < min(b.miRow+int(numH4[b.miSize]), f.miRows); r++ {
		for col := b.miCol; col < min(b.miCol+int(numW4[b.miSize]), f.miCols); col++ {
			s := b.txSize
			if tree {
				s = f.interTxSizes[t.mi(r, col)]
			}
			*c.choices = append(*c.choices, txSizeChoice{t.mi(r, col), s})
		}
	}
}
