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

import "slices"

// paletteMapStride is the stride of the colour index maps ColorMapY and
// ColorMapUV in tileCoder, which palette_tokens() fills for a block of
// at most 64 × 64 samples.
const paletteMapStride = 64

// paletteContext is what get_palette_cache() and the context of
// has_palette_y read of a block before the current one for one of the
// two palettes: PaletteSizes, and PaletteColors, which holds
// palette_colors_y for the luma palette and palette_colors_u for the
// chroma one.
type paletteContext struct {
	n      uint8
	colors [paletteColors]uint16
}

// paletteColorContext is Palette_Color_Context of Section 9.3, the
// context of palette_color_idx_y and palette_color_idx_uv by
// ColorContextHash; the hashes it marks -1 never occur.
var paletteColorContext = [9]int8{-1, -1, 0, -1, -1, 4, 3, 2, 1}

// paletteColorHashMultipliers is Palette_Color_Hash_Multipliers of
// Section 9.3.
var paletteColorHashMultipliers = [paletteNumNeighbors]int{1, 2, 2}

// ceilLog2 is CeilLog2 of Section 4.7.
func ceilLog2(x int) int {
	if x < 2 {
		return 0
	}
	return bitLen(x - 1)
}

// literal codes L(n), an n-bit literal, most significant bit first: it
// reads one, or writes v, or adds the cost of its bits to t.bits while
// the encoder estimates. It returns the literal.
func (t *tileCoder) literal(n, v int) int {
	x := 0
	for i := n - 1; i >= 0; i-- {
		x = x<<1 | b2i(t.bit(v>>i&1 != 0))
	}
	return x
}

// ns codes NS(n) of Section 4.10.10, for v < n, as literal codes L(n).
func (t *tileCoder) ns(n, v int) int {
	w := floorLog2(uint32(n)) + 1
	m := 1<<w - n
	hi := v
	if v >= m {
		hi = (v + m) >> 1
	}
	x := t.literal(w-1, hi)
	if x < m {
		return x
	}
	return x<<1 - m + t.literal(1, (v+m)&1)
}

// paletteAllowed reports whether intra_frame_mode_info() codes
// palette_mode_info() for the current block, as Section 5.11.7 lets it.
func (t *tileCoder) paletteAllowed() bool {
	b := &t.b
	return b.miSize >= block8x8 && blockWidth(b.miSize) <= 64 && blockHeight(b.miSize) <= 64 &&
		t.f.hdr.AllowScreenContentTools
}

// paletteModeInfo codes palette_mode_info(), Section 5.11.46, and sets
// PaletteSizeY and PaletteSizeUV, and the colours of the palettes: when
// writing, to those the chooser gave the block, which must be sorted in
// ascending order of the Y and the U colours, the Y colours distinct,
// with no palette for a mode other than DC_PRED or for chroma that the
// block does not have.
func (t *tileCoder) paletteModeInfo() {
	b := &t.b
	bsizeCtx := int(miWidthLog2[b.miSize]) + int(miHeightLog2[b.miSize]) - 2
	if b.yMode == dcPred {
		// The context of has_palette_y, Section 8.3.2.
		ctx := 0
		if b.availU && t.abovePalette[0][b.miCol].n > 0 {
			ctx++
		}
		if b.availL && t.leftPalette[0][b.miRow].n > 0 {
			ctx++
		}
		if t.symbol(t.cdf.paletteYMode[bsizeCtx][ctx][:], b2i(b.paletteSizeY > 0)) == 1 {
			b.paletteSizeY = t.symbol(t.cdf.paletteYSize[bsizeCtx][:], b.paletteSizeY-2) + 2
			t.paletteColors(0, b.paletteSizeY)
		} else {
			b.paletteSizeY = 0
		}
	} else if b.paletteSizeY > 0 {
		panic("av1: encoder chose a luma palette for a mode other than DC_PRED")
	}
	if b.hasChroma && b.uvMode == dcPred {
		ctx := b2i(b.paletteSizeY > 0)
		if t.symbol(t.cdf.paletteUVMode[ctx][:], b2i(b.paletteSizeUV > 0)) == 1 {
			b.paletteSizeUV = t.symbol(t.cdf.paletteUVSize[bsizeCtx][:], b.paletteSizeUV-2) + 2
			t.paletteColors(1, b.paletteSizeUV)
			t.paletteColorsV(b.paletteSizeUV)
		} else {
			b.paletteSizeUV = 0
		}
	} else if b.paletteSizeUV > 0 {
		panic("av1: encoder chose a chroma palette the block cannot code")
	}
}

// paletteCache is get_palette_cache() of Section 5.11.46 for the luma
// palette, plane 0, or the chroma one, plane 1: it merges the palettes
// of the blocks above, within the same 64 rows, and to the left into
// cache, in ascending order without duplicates, and returns their
// number.
func (t *tileCoder) paletteCache(plane int, cache *[2 * paletteColors]uint16) int {
	b := &t.b
	var above, left []uint16
	if b.miRow*4%64 != 0 {
		a := &t.abovePalette[plane][b.miCol]
		above = a.colors[:a.n]
	}
	if b.availL {
		l := &t.leftPalette[plane][b.miRow]
		left = l.colors[:l.n]
	}
	n := 0
	add := func(c uint16) {
		if n == 0 || c != cache[n-1] {
			cache[n] = c
			n++
		}
	}
	for len(above) > 0 && len(left) > 0 {
		aboveC, leftC := above[0], left[0]
		if leftC < aboveC {
			add(leftC)
			left = left[1:]
			continue
		}
		add(aboveC)
		above = above[1:]
		if leftC == aboveC {
			left = left[1:]
		}
	}
	for _, c := range above {
		add(c)
	}
	for _, c := range left {
		add(c)
	}
	return n
}

// paletteColors codes the n colours of the luma palette, plane 0, or of
// the U palette, plane 1, as palette_mode_info() codes palette_colors_y
// or palette_colors_u: those of the cache it reuses, one as a literal,
// and the rest as increasing deltas. It sets b.paletteColors[plane].
func (t *tileCoder) paletteColors(plane, n int) {
	b := &t.b
	bitDepth := t.f.bitDepth
	want := b.paletteColors[plane]
	// The Y deltas are coded less one, as palette_delta_y++ adds it.
	deltaOff := 0
	if plane == 0 {
		deltaOff = 1
	}
	var cache [2 * paletteColors]uint16
	cacheN := t.paletteCache(plane, &cache)
	// rest holds, when writing, the colours that do not come from the
	// cache, in ascending order.
	var taken [paletteColors]bool
	var colors [paletteColors]uint16
	idx := 0
	for i := 0; i < cacheN && idx < n; i++ {
		use := false
		if t.enc != nil {
			for j, c := range want[:n] {
				if !taken[j] && c == cache[i] {
					taken[j], use = true, true
					break
				}
			}
		}
		// use_palette_color_cache_y or use_palette_color_cache_u.
		if t.bit(use) {
			colors[idx] = cache[i]
			idx++
		}
	}
	var rest []uint16
	if t.enc != nil {
		for j, c := range want[:n] {
			if !taken[j] {
				rest = append(rest, c)
			}
		}
	}
	at := func(k int) int {
		if k < len(rest) {
			return int(rest[k])
		}
		return 0
	}
	if idx < n {
		colors[idx] = uint16(t.literal(bitDepth, at(0)))
		idx++
	}
	if idx < n {
		minBits := bitDepth - 3
		// palette_num_extra_bits_y or palette_num_extra_bits_u: when
		// writing, the fewest bits that hold every delta.
		extra := 0
		for k := 1; k < len(rest); k++ {
			d := at(k) - at(k-1) - deltaOff
			if d < 0 {
				panic("av1: encoder chose palette colours out of order")
			}
			extra = max(extra, bitLen(d)-minBits)
		}
		paletteBits := minBits + t.literal(2, extra)
		maxV := 1<<bitDepth - 1
		for k := 1; idx < n; k++ {
			// palette_delta_y or palette_delta_u.
			delta := t.literal(paletteBits, at(k)-at(k-1)-deltaOff) + deltaOff
			colors[idx] = uint16(min(int(colors[idx-1])+delta, maxV))
			rng := 1<<bitDepth - int(colors[idx]) - deltaOff
			paletteBits = min(paletteBits, ceilLog2(rng))
			idx++
		}
	}
	slices.Sort(colors[:n])
	if t.enc != nil && colors != want {
		panic("av1: encoder chose palette colours the syntax cannot code")
	}
	b.paletteColors[plane] = colors
}

// paletteColorsV codes the n colours of the V palette, palette_colors_v
// of palette_mode_info(): as literals, or as deltas from each previous
// one, which wrap around the range of the samples. When writing, it codes
// them with deltas if b.paletteDeltaV is set and their range allows it.
func (t *tileCoder) paletteColorsV(n int) {
	b := &t.b
	bitDepth := t.f.bitDepth
	want := b.paletteColors[2]
	minBits := bitDepth - 4
	maxVal := 1 << bitDepth
	// The deltas the writer codes, the shortest that wrap to each colour.
	var deltas [paletteColors]int
	extra := 0
	if t.enc != nil {
		for idx := 1; idx < n; idx++ {
			d := int(want[idx]) - int(want[idx-1])
			if d > maxVal/2 {
				d -= maxVal
			} else if d < -maxVal/2 {
				d += maxVal
			}
			deltas[idx] = d
			extra = max(extra, bitLen(max(d, -d))-minBits)
		}
	}
	var colors [paletteColors]uint16
	// delta_encode_palette_colors_v.
	if t.bit(b.paletteDeltaV && extra <= 3) {
		paletteBits := minBits + t.literal(2, extra)
		colors[0] = uint16(t.literal(bitDepth, int(want[0])))
		for idx := 1; idx < n; idx++ {
			d := deltas[idx]
			delta := t.literal(paletteBits, max(d, -d))
			// palette_delta_sign_bit_v.
			if delta != 0 && t.bit(d < 0) {
				delta = -delta
			}
			val := int(colors[idx-1]) + delta
			if val < 0 {
				val += maxVal
			}
			if val >= maxVal {
				val -= maxVal
			}
			colors[idx] = uint16(min(val, maxVal-1))
		}
	} else {
		for idx := range n {
			colors[idx] = uint16(t.literal(bitDepth, int(want[idx])))
		}
	}
	if t.enc != nil && colors != want {
		panic("av1: encoder chose V palette colours the syntax cannot code")
	}
	b.paletteColors[2] = colors
}

// paletteTokens codes palette_tokens(), Section 5.11.49: the colour
// index maps of the palettes of the current block, ColorMapY and
// ColorMapUV, which the chooser sets in t.colorMap when writing. The part
// of a map past the edge of the frame is coded as copies of the last
// column and row inside it.
func (t *tileCoder) paletteTokens() {
	f, b := t.f, &t.b
	bw, bh := blockWidth(b.miSize), blockHeight(b.miSize)
	onW, onH := min(bw, (f.miCols-b.miCol)*4), min(bh, (f.miRows-b.miRow)*4)
	if b.paletteSizeY > 0 {
		t.colorIndexMap(0, b.paletteSizeY, bw, bh, onW, onH)
	}
	if b.paletteSizeUV > 0 {
		bw, bh = bw>>f.subX, bh>>f.subY
		onW, onH = onW>>f.subX, onH>>f.subY
		if bw < 4 {
			bw += 2
			onW += 2
		}
		if bh < 4 {
			bh += 2
			onH += 2
		}
		t.colorIndexMap(1, b.paletteSizeUV, bw, bh, onW, onH)
	}
}

// colorIndexMap codes the colour index map t.colorMap[plane] of a
// palette of n colours, ColorMapY for plane 0 and ColorMapUV for plane 1,
// for a block of bw × bh samples of which onW × onH are in the frame, in
// the wavefront order of palette_tokens().
func (t *tileCoder) colorIndexMap(plane, n, bw, bh, onW, onH int) {
	m := &t.colorMap[plane]
	const s = paletteMapStride
	// color_index_map_y or color_index_map_uv.
	m[0] = uint8(t.ns(n, int(m[0])))
	for i := 1; i < onH+onW-1; i++ {
		for j := min(i, onW-1); j >= max(0, i-onH+1); j-- {
			order, ctx := paletteColorOrder(m, i-j, j, n)
			v := 0
			if t.enc != nil {
				for int(order[v]) != int(m[(i-j)*s+j]) {
					v++
				}
			}
			// palette_color_idx_y or palette_color_idx_uv.
			m[(i-j)*s+j] = order[t.symbol(t.paletteColorCDF(plane, n, ctx), v)]
		}
	}
	for i := range onH {
		row := m[i*s : i*s+bw]
		fill(row[onW:], row[onW-1])
	}
	last := m[(onH-1)*s : (onH-1)*s+bw]
	for i := onH; i < bh; i++ {
		copy(m[i*s:i*s+bw], last)
	}
}

// paletteColorOrder is get_palette_color_context() of Section 5.11.50
// for the colour index map m of a palette of n colours at row r and
// column c: it returns ColorOrder, the colours in order of how often the
// neighbours above and to the left use them, and the context of
// palette_color_idx_y or palette_color_idx_uv that Section 8.3.2 derives
// from ColorContextHash.
func paletteColorOrder(m *[paletteMapStride * 64]uint8, r, c, n int) (order [paletteColors]uint8, ctx int) {
	const s = paletteMapStride
	var scores [paletteColors]int
	for i := range order {
		order[i] = uint8(i)
	}
	if c > 0 {
		scores[m[r*s+c-1]] += 2
	}
	if r > 0 && c > 0 {
		scores[m[(r-1)*s+c-1]]++
	}
	if r > 0 {
		scores[m[(r-1)*s+c]] += 2
	}
	for i := range paletteNumNeighbors {
		maxScore, maxIdx := scores[i], i
		for j := i + 1; j < n; j++ {
			if scores[j] > maxScore {
				maxScore, maxIdx = scores[j], j
			}
		}
		if maxIdx != i {
			maxOrder := order[maxIdx]
			for k := maxIdx; k > i; k-- {
				scores[k], order[k] = scores[k-1], order[k-1]
			}
			scores[i], order[i] = maxScore, maxOrder
		}
	}
	hash := 0
	for i := range paletteNumNeighbors {
		hash += scores[i] * paletteColorHashMultipliers[i]
	}
	return order, int(paletteColorContext[hash])
}

// paletteColorCDF returns the CDF of palette_color_idx_y, for plane 0,
// or of palette_color_idx_uv, for a palette of n colours with the
// context ctx, as Section 8.3.2 selects it.
func (t *tileCoder) paletteColorCDF(plane, n, ctx int) []uint16 {
	c := t.cdf
	if plane == 0 {
		switch n {
		case 2:
			return c.paletteSize2Y[ctx][:]
		case 3:
			return c.paletteSize3Y[ctx][:]
		case 4:
			return c.paletteSize4Y[ctx][:]
		case 5:
			return c.paletteSize5Y[ctx][:]
		case 6:
			return c.paletteSize6Y[ctx][:]
		case 7:
			return c.paletteSize7Y[ctx][:]
		}
		return c.paletteSize8Y[ctx][:]
	}
	switch n {
	case 2:
		return c.paletteSize2UV[ctx][:]
	case 3:
		return c.paletteSize3UV[ctx][:]
	case 4:
		return c.paletteSize4UV[ctx][:]
	case 5:
		return c.paletteSize5UV[ctx][:]
	case 6:
		return c.paletteSize6UV[ctx][:]
	case 7:
		return c.paletteSize7UV[ctx][:]
	}
	return c.paletteSize8UV[ctx][:]
}

// predictPalette is the palette prediction process of Section 7.11.4
// for the transform block of plane at startX, startY of size txSz, at x,
// y in units of 4 samples from the top left of the current block: it
// sets the samples to the colours of the palette that the colour index
// map gives them.
func (t *tileCoder) predictPalette(plane, startX, startY, x, y int, txSz txSize) {
	palette := &t.b.paletteColors[plane]
	m := &t.colorMap[min(plane, 1)]
	cp := &t.f.cur[plane]
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	for i := range h {
		row := cp.pix[(startY+i)*cp.stride+startX:][:w]
		idx := m[(y*4+i)*paletteMapStride+x*4:][:w]
		for j := range row {
			row[j] = palette[idx[j]]
		}
	}
}

// setPaletteContext records the palettes of the current block, which
// cover rows rows and cols columns of mode info units from its top left,
// for the blocks below and to the right of it, as decode_block() stores
// PaletteSizes and PaletteColors.
func (t *tileCoder) setPaletteContext(rows, cols int) {
	b := &t.b
	ctx := [2]paletteContext{
		{n: uint8(b.paletteSizeY), colors: b.paletteColors[0]},
		{n: uint8(b.paletteSizeUV), colors: b.paletteColors[1]},
	}
	for p := range ctx {
		fill(t.abovePalette[p][b.miCol:b.miCol+cols], ctx[p])
		fill(t.leftPalette[p][b.miRow:b.miRow+rows], ctx[p])
	}
}
