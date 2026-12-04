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
	"cmp"
	"errors"
	"math"
	"math/bits"
	"slices"
)

// maxHFCoefficient bounds the magnitude of a quantised HF coefficient, so
// that the decoder's sum of the coefficient over the passes, of 32 bits,
// holds it.
const maxHFCoefficient = math.MaxInt32

// hfZeroThreshold is the dead zone of quantizeHF, a fixed fraction of
// the step: an HF coefficient of magnitude below it, in steps, is
// quantised to 0, and every other is rounded to the nearest integer. A
// coefficient just over half a step would cost a non-zero token whose
// bits are worth more than the error it removes, so a dead zone wider
// than rounding's makes the files smaller at the same quality, as the
// quantisers of MPEG-2 Test Model 5 and of the H.264 reference software
// widen theirs, and as PIK zeroes the coefficients below a fraction of
// their step. It is one constant, chosen on the benchmark corpus with
// BenchmarkJXLSize, the same for every coefficient, channel, image and
// quality: nothing is tried, measured or adapted, as PATENTS.md records.
const hfZeroThreshold = 0.7

// errHFRange is returned for an HF coefficient that the quantiser takes
// beyond maxHFCoefficient, or that is not finite.
var errHFRange = errors.New("jxl: HF coefficient beyond the range of the quantiser")

// A quantizedFrame is what the encoder quantises of an XYB VarDCT frame:
// its groups, with their varblocks and the quantised HF coefficients of
// each, as DecodeHF returns them; its LF image, before it is quantised,
// one sample for each block of each of X, Y and B; and the transform
// type of each block, row by row, that of the varblock whose first block
// it is, or noVarblock for a block that a varblock before it covers.
type quantizedFrame struct {
	groups []HFGroup
	lf     [3]Plane
	types  []TransformType
	tiles  colorTiles
}

// noVarblock marks, in quantizedFrame.types, a block that is not the
// first of its varblock.
const noVarblock = numTransformTypes

// quantizeHF returns what the encoder quantises of an XYB VarDCT frame of
// layout d, whose X, Y and B are xyb, of d.Width × d.Height samples each,
// and whose varblocks all have quantisation quant: in each group, the
// varblocks of each area of 4 × 4 blocks that an hfEncoder chooses with
// the steps of dq and the steps lfSteps of the LF image, quantised as it quantises them, the LF samples of
// their blocks, and the factors of the colour correlation of each tile
// that fitTile fits. It returns errHFRange for a coefficient beyond
// maxHFCoefficient or that is not finite.
//
// The areas are chosen a tile of 2 × 2 areas at a time, and fitTile
// then fits the colour correlation of the tile to its varblocks and
// quantises their X and B again. The tiles are taken a row of a group at
// a time, whose varblocks are then put in the raster order of their
// first blocks. The encoder holds the candidates of one area at a time,
// and the varblocks chosen in one row of tiles.
func quantizeHF(xyb *[3]Plane, d *FrameDimensions, dq *dequantizer, lfSteps [3]float32, quant int32) (*quantizedFrame, error) {
	e, err := newHFEncoder(xyb, d, dq, lfSteps, quant)
	if err != nil {
		return nil, err
	}
	bx, by := int(d.BlocksX), int(d.BlocksY)
	qf := &quantizedFrame{groups: make([]HFGroup, d.NumGroups()), types: make([]TransformType, bx*by), tiles: e.tiles}
	for c := range qf.lf {
		qf.lf[c] = Plane{Width: bx, Height: by, Pix: make([]float32, bx*by)}
	}
	for i := range qf.types {
		qf.types[i] = noVarblock
	}
	gb := int(d.GroupDim) / 8
	var row []codedVarblock
	for i := range qf.groups {
		g := &qf.groups[i]
		g.X0, g.Y0 = i%int(d.GroupsX)*gb, i/int(d.GroupsX)*gb
		g.Width = min(gb, bx-g.X0)
		g.Height = min(gb, by-g.Y0)
		for c := range g.Coeffs {
			g.Coeffs[c] = make([]int32, 0, 64*g.Width*g.Height)
		}
		for ty := g.Y0; ty < g.Y0+g.Height; ty += colorTileBlocks {
			e.resetKept()
			row = row[:0]
			for tx := g.X0; tx < g.X0+g.Width; tx += colorTileBlocks {
				n := len(row)
				for y0 := ty; y0 < min(ty+colorTileBlocks, g.Y0+g.Height); y0 += areaBlocks {
					for x0 := tx; x0 < min(tx+colorTileBlocks, g.X0+g.Width); x0 += areaBlocks {
						e.reset()
						a := len(row)
						if row, err = e.chooseArea(x0, y0, row); err != nil {
							return nil, err
						}
						for j := a; j < len(row); j++ {
							row[j] = e.keep(row[j])
						}
					}
				}
				if err := e.fitTile(tx, ty, row[n:]); err != nil {
					return nil, err
				}
			}
			slices.SortFunc(row, func(a, b codedVarblock) int {
				return cmp.Or(cmp.Compare(a.v.Y, b.v.Y), cmp.Compare(a.v.X, b.v.X))
			})
			for _, cv := range row {
				v := cv.v
				g.Varblocks = append(g.Varblocks, v)
				qf.types[v.Y*bx+v.X] = v.Type
				w, h := v.Type.Blocks()
				for c := range g.Coeffs {
					g.Coeffs[c] = append(g.Coeffs[c], cv.q[c]...)
					for j := range h {
						copy(qf.lf[c].Pix[(v.Y+j)*bx+v.X:], cv.lf[c][j*w:(j+1)*w])
					}
				}
			}
		}
	}
	return qf, nil
}

// hfSymbols returns the symbols of the HF coefficients of group g, whose
// varblocks are of the types that the encoder writes, in the contexts of
// the one set of histograms of a frame of the block context map bc and
// the chroma subsampling cs whose LF samples give every block the LF
// context 0, as decodeGroup reads them (Sneyers et al. 2025, Section
// 6.4.4): for each varblock in raster order, Y, X and B in turn, each
// that codes the varblock, the number of its non-zero coefficients in a
// context of its order and of its prediction from the blocks to the left
// and above, at the subsampling of the channel, and then each of its
// coefficients in the coefficient order of its type and channel in
// orders, after its lowest frequencies, up to the last non-zero one, in
// a context of its position, of the non-zero coefficients left and of
// whether the coefficient before was 0, both counted for one block of
// the varblock.
func hfSymbols(g *HFGroup, bc *blockContextMap, orders *coeffOrders, cs ChromaSubsampling) []entropySymbol {
	numCtx := bc.numContexts
	var counts [3][]int32
	var strides [3]int
	for c := range counts {
		strides[c] = (g.Width + 1<<cs.HShift(c) - 1) >> cs.HShift(c)
		counts[c] = make([]int32, strides[c]*((g.Height+1<<cs.VShift(c)-1)>>cs.VShift(c)))
	}
	var syms []entropySymbol
	var offsets [3]int
	for _, v := range g.Varblocks {
		bw, bh := v.Type.Blocks()
		covered := bw * bh
		logCovered := uint(bits.TrailingZeros(uint(covered)))
		size := 64 * covered
		for _, c := range hfChannels {
			if !codes(cs, c, v) {
				continue
			}
			order := orders[transformOrder[v.Type]][c]
			coeffs := g.Coeffs[c][offsets[c] : offsets[c]+size]
			offsets[c] += size
			nonZeros := 0
			for _, at := range order[covered:] {
				if coeffs[at] != 0 {
					nonZeros++
				}
			}
			nz := blockNonZeros{
				counts: counts[c], stride: strides[c],
				x: (v.X - g.X0) >> cs.HShift(c), y: (v.Y - g.Y0) >> cs.VShift(c), w: bw, h: bh,
			}
			blockCtx := bc.context(c, int(transformOrder[v.Type]), v.Quant, 0)
			syms = append(syms, entropySymbol{
				ctx:   uint32(nonZeroContext(nz.predict())*numCtx + blockCtx),
				value: uint32(nonZeros),
			})
			nz.set(int32((nonZeros + covered - 1) >> logCovered))

			histo := numCtx*numNonZeroContexts + numCoeffContexts*blockCtx
			prev := 1
			if nonZeros > size/16 {
				prev = 0
			}
			for k := covered; k < size && nonZeros > 0; k++ {
				q := coeffs[order[k]]
				syms = append(syms, entropySymbol{
					ctx:   uint32(histo + coeffContext(nonZeros, k, covered, logCovered, prev)),
					value: packSigned(q),
				})
				prev = 0
				if q != 0 {
					prev = 1
					nonZeros--
				}
			}
		}
	}
	return syms
}
