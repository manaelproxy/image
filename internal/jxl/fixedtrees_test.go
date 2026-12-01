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
	"image"
	"math/rand/v2"
	"testing"
)

// TestFixedTrees checks that each fixed tree is one that the decoder
// accepts, and that the stream written with it decodes to the channels,
// for up to two channels more than have leaves of their own, any of them
// marked as index channels, and every bit depth that the encoder writes.
func TestFixedTrees(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for n := 1; n <= fixedTreeChannels+2; n++ {
		for bits := uint32(1); bits <= maxEncodedBits; bits++ {
			sizes := make([]image.Point, n)
			index := make([]bool, n)
			for i := range sizes {
				sizes[i] = image.Pt(1+rng.IntN(40), 1+rng.IntN(20))
				// Most channels are of one size, so that they are each
				// other's references.
				if i > 0 && rng.IntN(3) != 0 {
					sizes[i] = sizes[i-1]
				}
				index[i] = rng.IntN(4) == 0
			}
			chans := rampChannels(rng, bits, sizes...)
			p := &transformed{bits: bits, chans: chans, index: index}
			for k, tree := range fixedTrees(channelRoles(chans, index), bits) {
				t.Run(fmt.Sprintf("%d-channels/%d-bits/tree-%d", n, bits, k), func(t *testing.T) {
					if !validTree(newBitReader(nil), tree) {
						t.Fatal("tree refused")
					}
					w := p.write(tree)
					got := make([]Channel, n)
					for i, c := range chans {
						got[i] = Channel{Width: c.Width, Height: c.Height}
					}
					r := newBitReader(w.b)
					decodeModular(r, newModularImage(got, int(bits)), 0, ungrouped, nil, nil)
					if r.err != nil {
						t.Fatal(r.err)
					}
					checkEncoded(t, got, chans)
				})
			}
		}
	}
}

// TestFixedTreeLeaves checks the number of fixed trees, that each leaf
// has a multiplier of 1 and no offset, which the residuals that the
// encoder computes assume, and that an index channel reaches a leaf by
// the index of the channel alone, which tests no property of the
// samples.
func TestFixedTreeLeaves(t *testing.T) {
	cases := []struct {
		name  string
		roles []channelRole
		trees int
	}{
		{"one", []channelRole{roleFirst}, 3},
		{"index", []channelRole{roleIndex}, 3},
		{"rgb", []channelRole{roleFirst, roleFollow, roleFollow}, 6},
		{"subsampled", []channelRole{roleFirst, roleFirst}, 3},
		{"palette", []channelRole{roleFirst, roleIndex}, 3},
		{"palette-alpha", []channelRole{roleFirst, roleIndex, roleFollow}, 6},
		{"channel-palettes", []channelRole{roleFirst, roleFirst, roleIndex, roleFollow, roleIndex, roleIndex, roleFollow, roleFollow}, 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			trees := fixedTrees(c.roles, 16)
			if len(trees) != c.trees {
				t.Errorf("%d trees, want %d", len(trees), c.trees)
			}
			for _, tree := range trees {
				for _, nd := range tree {
					if nd.property < 0 && (nd.multiplier != 1 || nd.offset != 0) {
						t.Fatalf("leaf %+v", nd)
					}
				}
				for i, r := range c.roles {
					if leaf := channelLeaf(tree, int32(i)); r == roleIndex && leaf.property >= 0 {
						t.Fatalf("index channel %d reaches a decision on property %d", i, leaf.property)
					}
				}
			}
		})
	}
}
