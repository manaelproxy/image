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

package vp8l

import (
	"fmt"
	"slices"
	"testing"
)

// metaTestImage returns a width × height image in four quadrants of
// different statistics, which a tiling separates: noise in red alone,
// in blue alone, in green alone and a few grays, each with runs that
// become backward references.
func metaTestImage(width, height int) []uint32 {
	r := testRNG(width*31 + height)
	argb := make([]uint32, width*height)
	for y := range height {
		for x := range width {
			v := uint8(r.intn(256))
			if r.intn(3) == 0 && x > 0 {
				argb[y*width+x] = argb[y*width+x-1]
				continue
			}
			var p uint32
			switch {
			case x < width/2 && y < height/2:
				p = argbOf(0xff, v, 0, 0)
			case y < height/2:
				p = argbOf(0xff, 0, 0, v)
			case x < width/2:
				p = argbOf(0xff, 0, v, 0)
			default:
				p = argbOf(0xff, v&0xc0, v&0xc0, v&0xc0)
			}
			argb[y*width+x] = p
		}
	}
	return argb
}

// codedTokens returns the tokens of argb with a color cache of 1 <<
// cacheBits entries, as writeImageData codes them.
func codedTokens(argb []uint32, width, cacheBits int) []token {
	tokens := backwardReferences(argb, width)
	if cacheBits > 0 {
		walkColorCache(tokens, argb, cacheBits, func(i int, k uint32) {
			tokens[i] = token{kind: tokenCacheIndex, value: k}
		})
	}
	return tokens
}

// TestTiling checks the tile of every block, that every tile holds a
// block, and the size of the entropy image. The sizes give entropy images
// with fewer blocks across or down than tiles, with as many, and with
// more, in each case not divisible by the tile counts.
func TestTiling(t *testing.T) {
	for _, tc := range []struct{ w, h int }{{1, 1}, {5, 37}, {37, 5}, {48, 48}, {61, 250}, {300, 7}, {1000, 333}, {16384, 3}} {
		for ty := 1; ty <= maxTiles; ty++ {
			for tx := 1; tx <= maxTiles; tx++ {
				t.Run(fmt.Sprintf("%dx%d-tiles%dx%d", tc.w, tc.h, tx, ty), func(t *testing.T) {
					e := tiling(tc.w, tc.h, tx, ty)
					cols, rows := blockGrid(tc.w, tc.h, e.bits)
					if e.cols != cols || len(e.groups) != cols*rows || e.numGroups != tx*ty {
						t.Fatalf("entropy image %dx%d of %d groups at %d bits, want %dx%d of %d", e.cols, len(e.groups)/e.cols, e.numGroups, e.bits, cols, rows, tx*ty)
					}
					if (cols > maxEntropyBlocks || rows > maxEntropyBlocks) && e.bits != maxSizeBits {
						t.Errorf("entropy image %dx%d at %d bits", cols, rows, e.bits)
					}
					if tx > cols || ty > rows {
						return // Some tiles are necessarily empty.
					}
					used := make([]bool, e.numGroups)
					for by := range rows {
						for bx := range cols {
							want := by*ty/rows*tx + bx*tx/cols
							if g := int(e.groups[by*cols+bx]); g != want {
								t.Fatalf("block (%d, %d) in group %d, want %d", bx, by, g, want)
							}
							used[want] = true
						}
					}
					if slices.Contains(used, false) {
						t.Errorf("a tile holds no block: %v", used)
					}
				})
			}
		}
	}
}

// TestEncodeTilings writes an image with every tiling and decodes it with
// Decode and with golang.org/x/image/vp8l, and checks that the tiling the
// encoder chooses takes no more bits than a single group.
func TestEncodeTilings(t *testing.T) {
	for _, tc := range []struct{ w, h, cacheBits int }{{5, 37, 0}, {48, 48, 4}, {300, 7, 0}, {130, 131, 2}} {
		argb := metaTestImage(tc.w, tc.h)
		tokens := codedTokens(argb, tc.w, tc.cacheBits)
		stream := func(e *entropyImage, codes [][numCodes]*prefixCode) *bitWriter {
			w := &bitWriter{}
			writeTestHeader(w, tc.w, tc.h)
			w.writeBits(0, 1) // No transform.
			writeCodedImage(w, tokens, tc.w, tc.cacheBits, true, e, codes)
			return w
		}
		grid := tiling(tc.w, tc.h, 1, 1)
		// More tiles than blocks would leave the last groups empty, and a
		// decoder counts the groups from the largest in the entropy image.
		for ty := 1; ty <= min(maxTiles, len(grid.groups)/grid.cols); ty++ {
			for tx := 1; tx <= min(maxTiles, grid.cols); tx++ {
				e := tiling(tc.w, tc.h, tx, ty)
				codes, _ := groupCodes(groupHistograms(tokens, e, tc.w, tc.cacheBits))
				t.Run(fmt.Sprintf("%dx%d-tiles%dx%d", tc.w, tc.h, tx, ty), func(t *testing.T) {
					checkDecode(t, stream(e, codes).bytes(), argbImage(argb, tc.w, tc.h), true)
				})
			}
		}
		single, _ := groupCodes(groupHistograms(tokens, nil, tc.w, tc.cacheBits))
		meta, codes := chooseEntropyImage(tokens, tc.w, tc.h, tc.cacheBits)
		if got, limit := stream(meta, codes).bitLen(), stream(nil, single).bitLen(); got > limit {
			t.Errorf("%dx%d: chosen tiling takes %d bits, a single group %d", tc.w, tc.h, got, limit)
		}
	}
}

// TestChooseEntropyImage checks that an image whose quadrants differ is
// given groups, and that a solid image, whose groups would each repeat the
// same codes, and an image too small for any tiling keep a single group.
func TestChooseEntropyImage(t *testing.T) {
	const w, h = 256, 256
	argb := metaTestImage(w, h)
	tokens := codedTokens(argb, w, 0)
	meta, codes := chooseEntropyImage(tokens, w, h, 0)
	if meta == nil || meta.numGroups < 4 || len(codes) != meta.numGroups {
		t.Errorf("quadrants: entropy image %+v with %d groups of codes, want 4 groups or more", meta, len(codes))
	}

	solid := make([]uint32, w*h)
	for i := range solid {
		solid[i] = 0xff123456
	}
	if meta, codes := chooseEntropyImage(codedTokens(solid, w, 0), w, h, 0); meta != nil || len(codes) != 1 {
		t.Errorf("solid: entropy image %+v with %d groups of codes, want none", meta, len(codes))
	}
	if meta, codes := chooseEntropyImage(codedTokens(argb[:4*4], 4, 0), 4, 4, 0); meta != nil || len(codes) != 1 {
		t.Errorf("4x4: entropy image %+v with %d groups of codes, want none", meta, len(codes))
	}
}
