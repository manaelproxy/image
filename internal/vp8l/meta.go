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

// entropyImage assigns a prefix code group to each block of the ARGB
// image, RFC 9649, Section 3.7.2.2: the image is divided into blocks of
// 1 << bits × 1 << bits pixels, cols blocks wide, and the pixels of block
// i are coded with group groups[i].
type entropyImage struct {
	bits, cols int
	groups     []uint16
	numGroups  int
}

// group returns the group of the pixel at pos in an image width pixels
// wide.
func (e *entropyImage) group(pos, width int) int {
	x, y := pos%width, pos/width
	return int(e.groups[(y>>e.bits)*e.cols+x>>e.bits])
}

// pixels returns the entropy image as ARGB values: the meta prefix code
// of a block is its red and green, Section 3.7.2.2.2.
func (e *entropyImage) pixels() []uint32 {
	p := make([]uint32, len(e.groups))
	for i, g := range e.groups {
		p[i] = 0xff000000 | uint32(g)<<8
	}
	return p
}

// groupCursor follows the tokens of an image width pixels wide in order
// and gives the group of each from the entropy image e, or group 0 if e is
// nil. A token's group is that of the block holding its first pixel: a
// decoder chooses the group at each pixel where it reads a symbol, and
// reads the length and distance of a backward reference at the pixel
// where the copy starts (Section 3.7.2.3).
type groupCursor struct {
	e          *entropyImage
	width, pos int
}

// next returns the group of t, the token after the previous one.
func (c *groupCursor) next(t token) int {
	g := 0
	if c.e != nil {
		g = c.e.group(c.pos, c.width)
	}
	if t.kind == tokenCopy {
		c.pos += int(t.length)
	} else {
		c.pos++
	}
	return g
}

// groupHistograms counts the symbols of each prefix code that tokens, an
// image width pixels wide, use, group by group of the entropy image e, or
// as a single group if e is nil, with a color cache of 1 << cacheBits
// entries, 0 for none.
func groupHistograms(tokens []token, e *entropyImage, width, cacheBits int) [][numCodes][]uint32 {
	numGroups := 1
	if e != nil {
		numGroups = e.numGroups
	}
	cacheSize := 0
	if cacheBits > 0 {
		cacheSize = 1 << cacheBits
	}
	h := make([][numCodes][]uint32, numGroups)
	for g := range h {
		h[g][codeGreen] = make([]uint32, 256+numLengthCodes+cacheSize)
		h[g][codeRed] = make([]uint32, 256)
		h[g][codeBlue] = make([]uint32, 256)
		h[g][codeAlpha] = make([]uint32, 256)
		h[g][codeDistance] = make([]uint32, numDistanceCodes)
	}
	c := groupCursor{e: e, width: width}
	for _, t := range tokens {
		countToken(&h[c.next(t)], t)
	}
	return h
}

// countToken adds the symbols of t to h.
func countToken(h *[numCodes][]uint32, t token) {
	switch t.kind {
	case tokenLiteral:
		h[codeGreen][green(t.value)]++
		h[codeRed][red(t.value)]++
		h[codeBlue][blue(t.value)]++
		h[codeAlpha][alpha(t.value)]++
	case tokenCacheIndex:
		h[codeGreen][256+numLengthCodes+t.value]++
	case tokenCopy:
		lc, _, _ := prefixEncode(uint32(t.length))
		h[codeGreen][256+lc]++
		dc, _, _ := prefixEncode(t.value)
		h[codeDistance][dc]++
	}
}

// groupCodes builds the prefix codes of each group from its histograms,
// and returns them with the bits that their headers and the symbols they
// code take, not counting extra bits.
func groupCodes(hist [][numCodes][]uint32) ([][numCodes]*prefixCode, int) {
	codes := make([][numCodes]*prefixCode, len(hist))
	var header bitWriter
	n := 0
	for g := range hist {
		for k := range numCodes {
			c := newPrefixCode(hist[g][k])
			c.writeHeader(&header)
			n += c.cost(hist[g][k])
			codes[g][k] = c
		}
	}
	return codes, n + header.bitLen()
}

const (
	// maxTiles is the largest number of tiles across or down the image.
	// On the test corpus, a limit of 8 led the search to the same tilings,
	// and trying every tiling up to 4 × 4 made files only 0.01% smaller,
	// by the geometric mean of their sizes, at the cost of 15 candidates
	// for every image.
	maxTiles = 4

	// maxEntropyBlocks bounds the blocks across or down the entropy
	// image, which sets how closely the tiles follow equal fractions of
	// the image.
	maxEntropyBlocks = 64
)

// tiling returns the entropy image that divides a width × height image
// into tx × ty tiles of about equal size, in scan order, each a group of
// its own: block (bx, by) of a grid cols × rows is in tile
// (bx·tx / cols, by·ty / rows). The block size is the smallest that makes
// the entropy image at most maxEntropyBlocks blocks across and down.
func tiling(width, height, tx, ty int) *entropyImage {
	bits := minSizeBits
	for bits < maxSizeBits && max(width, height) > maxEntropyBlocks<<bits {
		bits++
	}
	cols, rows := blockGrid(width, height, bits)
	e := &entropyImage{bits: bits, cols: cols, groups: make([]uint16, cols*rows), numGroups: tx * ty}
	for by := range rows {
		for bx := range cols {
			e.groups[by*cols+bx] = uint16(by*ty/rows*tx + bx*tx/cols)
		}
	}
	return e
}

// chooseEntropyImage returns the entropy image, or nil for none, and the
// prefix code groups with which tokens, the LZ77-coded ARGB image width ×
// height with a color cache of 1 << cacheBits entries, take the fewest
// bits that it finds, RFC 9649, Section 3.7.2.2.
//
// The candidates are a single group for the whole image and divisions of
// the image into tx × ty tiles of about equal size, for tx and ty from 1
// to maxTiles, each tile with a group of its own. Each is measured
// exactly, as the bits of its entropy image, of the prefix codes of its
// groups and of the symbols they code; extra bits are the same for every
// candidate and are left out. The search starts from a single group and
// moves to whichever of one more tile across and one more down is the
// smaller, as long as that is smaller than where it stands, so that an
// image that gains nothing from groups costs two candidates. There are
// never more tiles across or down than blocks, so that every group codes
// a block: a decoder counts the groups from the largest in the entropy
// image (Section 3.7.2.2.2), and would not read the codes of empty groups
// at the end. A tie keeps the candidate tried first: where the search
// stands, then one more tile across.
//
// This design is deliberate; see PATENTS.md. Which group a block takes is
// fixed by its position alone. The statistics of blocks are never compared
// with each other, and blocks are not clustered by them: the only choice
// made from the statistics is which of the fixed tilings the search moves
// to, by the size of the whole coded result.
func chooseEntropyImage(tokens []token, width, height, cacheBits int) (*entropyImage, [][numCodes]*prefixCode) {
	codes, best := groupCodes(groupHistograms(tokens, nil, width, cacheBits))
	var meta *entropyImage
	grid := tiling(width, height, 1, 1)
	maxX, maxY := min(maxTiles, grid.cols), min(maxTiles, len(grid.groups)/grid.cols)
	tx, ty := 1, 1
	for {
		nx, ny := tx, ty
		for _, next := range [2][2]int{{tx + 1, ty}, {tx, ty + 1}} {
			if next[0] > maxX || next[1] > maxY {
				continue
			}
			e := tiling(width, height, next[0], next[1])
			var img bitWriter
			writeImageData(&img, e.pixels(), e.cols, false)
			c, n := groupCodes(groupHistograms(tokens, e, width, cacheBits))
			n += 3 + img.bitLen() // prefix_bits and the entropy image.
			if n < best {
				best, meta, codes = n, e, c
				nx, ny = next[0], next[1]
			}
		}
		if nx == tx && ny == ty {
			return meta, codes
		}
		tx, ty = nx, ny
	}
}
