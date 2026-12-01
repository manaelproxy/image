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

// Palette (Sneyers et al. 2025, Section 5.1.2) replaces numC channels of
// the same size by a channel of indices into a meta-channel of
// nbColors + nbDeltas columns and a row for each channel. An index past
// the colours refers to the implicit palette, a 4 × 4 × 4 cube and then
// a 5 × 5 × 5 cube of the first three channels, scaled to the bit depth.
// The first nbDeltas colours, and the 143 implicit delta entries that
// negative indices refer to, are differences added to the prediction of
// the sample by the transform's predictor, from the samples decoded
// before it in the same channel. The arithmetic is that of InvPalette
// and palette_internal::GetPaletteValue in libjxl's
// lib/jxl/modular/transform/palette.cc and palette.h.

const (
	// The implicit palette: a cube of smallCube steps a side, whose index
	// gives each channel in smallCubeBits bits, and then one of
	// largeCube steps (kSmallCube, kSmallCubeBits and kLargeCube).
	smallCube     = 4
	smallCubeBits = 2
	largeCube     = 5
	// largeCubeOffset is the index of the larger cube past the colours.
	largeCubeOffset = smallCube * smallCube * smallCube
	// numDeltaEntries is the number of implicit delta entries: the first
	// of deltaPalette, and each other one negated and as it is.
	numDeltaEntries = 2*len(deltaPalette) - 1
)

// deltaPalette holds the implicit delta entries of the first three
// channels for a bit depth of 8, which larger bit depths scale
// (kDeltaPalette in lib/jxl/modular/transform/palette.h).
var deltaPalette = [72][3]int32{
	{0, 0, 0}, {4, 4, 4}, {11, 0, 0}, {0, 0, -13}, {0, -12, 0}, {-10, -10, -10},
	{-18, -18, -18}, {-27, -27, -27}, {-18, -18, 0}, {0, 0, -32}, {-32, 0, 0}, {-37, -37, -37},
	{0, -32, -32}, {24, 24, 45}, {50, 50, 50}, {-45, -24, -24}, {-24, -45, -45}, {0, -24, -24},
	{-34, -34, 0}, {-24, 0, -24}, {-45, -45, -24}, {64, 64, 64}, {-32, 0, -32}, {0, -32, 0},
	{-32, 0, 32}, {-24, -45, -24}, {45, 24, 45}, {24, -24, -45}, {-45, -24, 24}, {80, 80, 80},
	{64, 0, 0}, {0, 0, -64}, {0, -64, -64}, {-24, -24, 45}, {96, 96, 96}, {64, 64, 0},
	{45, -24, -24}, {34, -34, 0}, {112, 112, 112}, {24, -45, -45}, {45, 45, -24}, {0, -32, 32},
	{24, -24, 45}, {0, 96, 96}, {45, -24, 24}, {24, -45, -24}, {-24, -45, 24}, {0, -64, 0},
	{96, 0, 0}, {128, 128, 128}, {64, 0, 64}, {144, 144, 144}, {96, 96, 0}, {-36, -36, 36},
	{45, -24, -45}, {45, -45, -24}, {0, 0, -96}, {0, 128, 128}, {0, 96, 0}, {45, 24, -45},
	{-128, 0, 0}, {24, -45, 24}, {-45, 24, -45}, {64, 0, -64}, {64, -64, -64}, {96, 0, 96},
	{45, -45, 24}, {24, 45, -45}, {64, 64, -64}, {128, 128, 0}, {0, 0, -128}, {-24, 45, -45},
}

// metaPalette replaces the channels of t by its index channel and adds
// its meta-channel first (MetaPalette).
func (m *modularImage) metaPalette(r *bitReader, t *transform) bool {
	begin, end := uint64(t.beginC), uint64(t.beginC)+uint64(t.numC)-1
	if !m.checkChannels(r, begin, end) {
		return false
	}
	nb := int(t.numC)
	if int(begin) >= m.nbMeta {
		m.nbMeta++
	} else {
		// A palette of meta-channels replaces nb of them by two.
		m.nbMeta += 2 - nb
	}
	pal := Channel{Width: int(t.nbColors + t.nbDeltas), Height: nb, HShift: -1, VShift: -1}
	if !m.grow(r, pal.size(), uint64(nb-1)*m.chans[begin].size()) {
		return false
	}
	m.chans = append(m.chans[:begin+1], m.chans[end+1:]...)
	return m.insertChannels(r, 0, pal)
}

// invPalette undoes a palette (InvPalette). The palette is channel 0,
// whose height gives the channels to restore, and its index channel is
// the channel t.beginC + 1.
func (m *modularImage) invPalette(r *bitReader, t *transform, wp *wpHeader) bool {
	if m.nbMeta < 1 {
		r.invalid("palette transform without a palette")
		return false
	}
	pal := &m.chans[0]
	nb := pal.Height
	c0 := int(t.beginC) + 1
	switch {
	case c0 >= len(m.chans):
		r.invalid("palette index channel %d of %d", c0, len(m.chans))
		return false
	case nb < 1:
		r.invalid("palette of no channels")
		return false
	}
	idx := m.chans[c0]
	w, h := idx.Width, idx.Height
	if !m.grow(r, uint64(nb-1)*idx.size(), pal.size()) {
		return false
	}
	// The index channel becomes the first channel of the palette, in
	// place unless the samples are predicted from those before them.
	delta := t.nbDeltas != 0 || t.predictor != predictorZero
	out := make([]Channel, nb)
	for c := range out {
		out[c] = Channel{Width: w, Height: h, HShift: idx.HShift, VShift: idx.VShift}
		if c > 0 || (delta && w != 0) {
			out[c].Pix = make([]int32, w*h)
		}
	}
	if out[0].Pix == nil {
		out[0].Pix = idx.Pix
	}
	bitDepth := min(m.bitDepth, 24)
	palW := int64(pal.Width)
	switch {
	case w == 0:
		// Nothing to do, even for channels of rows but no columns.
	case !delta:
		for i, index := range idx.Pix {
			if nb == 1 {
				// The indices of a single channel are clamped to the
				// colours: a negative one to 0 first, and then any to the
				// last colour, which is -1 for a palette of none.
				if index < 0 {
					index = 0
				} else if int64(index) > palW-1 {
					index = int32(palW - 1)
				}
			}
			for c := range out {
				out[c].Pix[i] = paletteValue(pal, index, c, bitDepth)
			}
		}
	default:
		for c := range out {
			deltaChannel(&out[c], idx.Pix, pal, c, bitDepth, t, wp)
		}
	}
	m.chans = append(append(m.chans[:c0:c0], out...), m.chans[c0+1:]...)
	if c0 >= m.nbMeta {
		m.nbMeta--
	} else {
		if m.nbMeta < 2-nb || int(t.beginC)+nb-1 >= m.nbMeta-(2-nb) {
			r.invalid("palette of meta-channels")
			return false
		}
		m.nbMeta -= 2 - nb
	}
	m.chans = m.chans[1:]
	return true
}

// deltaChannel sets the samples of channel c of a palette with delta
// entries or a predictor, ch, from the indices idx: an index below
// t.nbDeltas, negative ones included, adds its entry to the prediction
// of the sample, and any other is the colour it refers to. The
// prediction and the sum are taken in 64 bits and the sum kept in 32.
func deltaChannel(ch *Channel, idx []int32, pal *Channel, c, bitDepth int, t *transform, wp *wpHeader) {
	w := ch.Width
	var s *wpState
	if t.predictor == predictorWeighted {
		s = newWPState(wp, w)
	}
	for y := range ch.Height {
		row := ch.Pix[y*w : (y+1)*w]
		var above, above2 []int32
		if y > 0 {
			above = ch.Pix[(y-1)*w : y*w]
		}
		if y > 1 {
			above2 = ch.Pix[(y-2)*w : (y-1)*w]
		}
		for x := range w {
			index := idx[y*w+x]
			v := int64(paletteValue(pal, index, c, bitDepth))
			n := neighbours(row, above, above2, x, y, w)
			var wpPred int64
			if s != nil {
				wpPred, _ = s.predict(x, y, n.n, n.w, n.ne, n.nw, n.nn)
			}
			if int64(index) < int64(t.nbDeltas) {
				v += n.predict(t.predictor, wpPred)
			}
			row[x] = int32(v)
			if s != nil {
				s.update(row[x], x, y)
			}
		}
	}
}

// paletteValue returns the value in channel c of the palette entry
// index: an implicit delta entry for a negative index, the colour of
// pal below its width, and past it a colour of the implicit palette. A
// channel after the first three is 0 in the implicit entries.
func paletteValue(pal *Channel, index int32, c, bitDepth int) int32 {
	palW := int64(pal.Width)
	i := int64(index)
	switch {
	case i < 0:
		if c >= 3 {
			return 0
		}
		// The entries are those of deltaPalette, from the second on each
		// negated and then as it is.
		i = (-(i + 1)) % int64(numDeltaEntries)
		v := deltaPalette[(i+1)>>1][c]
		if i&1 == 0 {
			v = -v
		}
		if bitDepth > 8 {
			v *= 1 << (bitDepth - 8)
		}
		return v
	case i >= palW+largeCubeOffset:
		if c >= 3 {
			return 0
		}
		i -= palW + largeCubeOffset
		for range c {
			i /= largeCube
		}
		return scaleQuarter(i%largeCube, bitDepth)
	case i >= palW:
		if c >= 3 {
			return 0
		}
		i = (i - palW) >> (c * smallCubeBits)
		return scaleQuarter(i%smallCube, bitDepth) + 1<<max(0, bitDepth-3)
	}
	return pal.Pix[int64(c)*palW+i]
}

// scaleQuarter returns v quarters of the largest sample of bitDepth bits,
// rounded down (palette_internal::Scale).
func scaleQuarter(v int64, bitDepth int) int32 {
	return int32(uint64(v) * (1<<bitDepth - 1) >> 2)
}
