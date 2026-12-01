//go:build interop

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
	"slices"

	"manael.org/x/image/internal/ycbcr"
)

// EncodeBaseQIdx is Encode at the quantizer index baseQIdx rather than
// at the one that a quality setting maps onto, so that internal/interop
// can check and measure the encoder at any index. It is built only with
// the interop build tag.
func EncodeBaseQIdx(img image.Image, baseQIdx uint8) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx})
}

// EncodeVaried is Encode at baseQIdx with the partitions, the modes, the
// angle deltas, the skip flags and the transform types chosen at random
// from seed, rather than by their error, and the residual of each
// transform block quantized as Encode quantizes it. It lets
// internal/interop check against the reference decoder the block and
// transform sizes, the scans and the syntax that Encode's own choices
// do not reach. It is built only with the interop build tag.
func EncodeVaried(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}}
	}})
}

// EncodeVariedIntraTools is EncodeVaried with enable_filter_intra and
// enable_intra_edge_filter set, so that every directional prediction is
// made with the intra edge filter, and with filter intra and chroma from
// luma chosen at random in the blocks that can code them. It is built
// only with the interop build tag.
func EncodeVariedIntraTools(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx, filterIntra: true, edgeFilter: true, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, intraTools: true}
	}})
}

// EncodeVariedScreenContent is EncodeVaried with allow_screen_content_tools
// and allow_intrabc set, and with palettes of random colours and index
// maps, and intra block copy with random motion vectors, chosen at
// random in the blocks that can code them. It is built only with the
// interop build tag.
func EncodeVariedScreenContent(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx, intrabc: true, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, screenContent: true}
	}})
}

// EncodeVariedSegmentation is EncodeVaried with segmentation, whose
// segments change the quantizer index, one of them to 0, so that it is
// lossless, and the loop filter levels, and with delta q and delta lf,
// for every plane with delta_lf_multi if multi is set, where baseQIdx is
// not 0. The segment_id of every block and the deltas of every
// superblock are chosen at random. If preSkip is set, segments that skip
// and that set the reference frame code segment_id before skip. The
// loop filter levels stay 0, so that a decoder applies no loop filter,
// whatever the segments and the deltas add to them. It is built only
// with the interop build tag.
func EncodeVariedSegmentation(img image.Image, baseQIdx uint8, seed uint64, preSkip, multi bool) (*Encoded, error) {
	header := func(h *FrameHeader) {
		s := &h.Segmentation
		s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
		for i, q := range []int16{0, -30, 40, -255, 90, -100} {
			s.FeatureEnabled[i][segLvlAltQ], s.FeatureData[i][segLvlAltQ] = true, q
		}
		s.FeatureEnabled[1][segLvlAltLFYV], s.FeatureData[1][segLvlAltLFYV] = true, 10
		if preSkip {
			s.FeatureEnabled[6][segLvlSkip] = true
			s.FeatureEnabled[7][segLvlRefFrame] = true
		}
		if baseQIdx > 0 {
			h.DeltaQPresent, h.DeltaQRes = true, uint8(seed%4)
			h.DeltaLFPresent, h.DeltaLFRes, h.DeltaLFMulti = true, uint8(seed/4%4), multi
		}
	}
	return encode(img, encodeParams{baseQIdx: baseQIdx, header: header, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, segmentation: true}
	}})
}

// EncodeVariedQMatrix is EncodeVaried with using_qmatrix set, qm_y set
// to qmY and qm_u and qm_v to qmUV, and with segmentation, whose segment
// 1 is lossless and so takes no quantizer matrix, and whose segment_id
// of every block is chosen at random. A level of 15 applies no matrix to
// its planes. It is built only with the interop build tag.
func EncodeVariedQMatrix(img image.Image, baseQIdx uint8, seed uint64, qmY, qmUV uint8) (*Encoded, error) {
	header := func(h *FrameHeader) {
		s := &h.Segmentation
		s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
		s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, -255
		q := &h.Quantization
		q.UsingQMatrix, q.QMY, q.QMU, q.QMV = true, qmY, qmUV, qmUV
	}
	return encode(img, encodeParams{baseQIdx: baseQIdx, header: header, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, segmentation: true}
	}})
}

// IntraToolUse counts what a frame that DecodeFrame decodes uses of the
// intra prediction tools: the blocks that use filter intra, those whose
// chroma uses chroma from luma, the transform blocks predicted with a
// directional mode while the intra edge filter is enabled, the blocks
// with a palette, and those that use intra block copy. It also counts
// the blocks of a segment other than 0, those that code a delta q or a
// delta lf that is not 0, the transform blocks dequantized with a
// quantizer matrix, the blocks whose tx_depth is not 0, those that use
// intra block copy and split a transform block with txfm_split, and the
// 64 × 64 blocks of luma samples whose cdef_idx is coded.
type IntraToolUse struct {
	FilterIntra, CFL, EdgeFilter, Palette, IntraBC int
	Segment, DeltaQ, DeltaLF                       int
	QMatrix                                        int
	TxDepth, TxfmSplit                             int
	CDEF                                           int
}

// DecodeFrame decodes the tiles of the frame hdr, 8-bit or 10-bit, 4:2:0
// or monochrome, with the tile syntax of this package, applies the loop
// filter and CDEF, upscales a frame that uses superres, and returns the
// samples of the frame at its bit depth and its upscaled width. It
// returns an UnsupportedError for a frame that uses loop restoration,
// which this package does not apply yet. It is built only with the
// interop build tag.
func DecodeFrame(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile) (*ycbcr.Planes, IntraToolUse, error) {
	cc := &seq.ColorConfig
	if cc.BitDepth > 10 || !cc.MonoChrome && (!cc.SubsamplingX || !cc.SubsamplingY) {
		return nil, IntraToolUse{}, UnsupportedError("frame other than 8-bit or 10-bit 4:2:0 or monochrome")
	}
	var u intraToolUse
	f, err := decodeFrame(seq, hdr, tiles, func(t *tileCoder) { t.uses = &u })
	if err != nil {
		return nil, IntraToolUse{}, err
	}
	return f.planes(hdr.UpscaledWidth, hdr.FrameHeight), IntraToolUse{
		FilterIntra: u.filterIntra, CFL: u.cfl, EdgeFilter: u.edgeFilter, Palette: u.palette, IntraBC: u.intrabc,
		Segment: u.segment, DeltaQ: u.deltaQ, DeltaLF: u.deltaLF, QMatrix: u.qmatrix,
		TxDepth: u.txDepth, TxfmSplit: u.txfmSplit, CDEF: u.cdef,
	}, nil
}

// EncodeVariedTxSize is EncodeVaried with TX_MODE_SELECT, where baseQIdx
// is not 0, and with the transform size of each block split a random
// number of times, and a random transform size tree for each block that
// uses intra block copy and is not skipped. With tools set, it chooses
// the tools of EncodeVariedIntraTools and EncodeVariedScreenContent at
// random too, whose prediction is made by transform blocks. It is built
// only with the interop build tag.
func EncodeVariedTxSize(img image.Image, baseQIdx uint8, seed uint64, tools bool) (*Encoded, error) {
	return encode(img, encodeParams{
		baseQIdx: baseQIdx, txModeSelect: true, filterIntra: tools, edgeFilter: tools, intrabc: tools,
		choose: func(src *source) blockChooser {
			return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, intraTools: tools, screenContent: tools, txSizes: true}
		},
	})
}

// EncodeVariedHighBitDepth is EncodeVariedTxSize, with the intra
// prediction tools, palettes and intra block copy, of a 10-bit frame
// whose samples are those of img multiplied by 4, with segmentation, one
// of whose segments is lossless, with delta q, and with quantizer
// matrices of levels chosen from seed. It returns the reconstruction as
// the samples of the frame, and the output's Reconstruction is nil. It
// is built only with the interop build tag.
func EncodeVariedHighBitDepth(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, *ycbcr.Planes, error) {
	header := func(h *FrameHeader) {
		s := &h.Segmentation
		s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
		for i, q := range []int16{0, -255, 40, -60} {
			s.FeatureEnabled[i][segLvlAltQ], s.FeatureData[i][segLvlAltQ] = true, q
		}
		if baseQIdx > 0 {
			h.DeltaQPresent, h.DeltaQRes = true, uint8(seed%4)
		}
		q := &h.Quantization
		q.UsingQMatrix, q.QMY, q.QMU = true, uint8(seed%16), uint8(seed/16%16)
		q.QMV = q.QMU
	}
	e, err := encode(img, encodeParams{
		bitDepth: 10, baseQIdx: baseQIdx, header: header, txModeSelect: true, filterIntra: true, edgeFilter: true, intrabc: true,
		choose: func(src *source) blockChooser {
			return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, intraTools: true, screenContent: true, segmentation: true, txSizes: true}
		},
	})
	if err != nil {
		return nil, nil, err
	}
	return e, e.samples, nil
}

// EncodeVariedLoopFilter is EncodeVariedTxSize, with the intra
// prediction tools, of a frame of bitDepth 8 or 10, whose samples are
// those of img multiplied by 1 << (bitDepth - 8), with the loop filter
// on. Its levels, at least 1 for vertical luma edges and any for the
// others, loop_filter_sharpness, loop_filter_delta_enabled and the
// loop_filter_ref_deltas of INTRA_FRAME are chosen from seed. It has
// segmentation, one of whose segments is lossless and whose segments
// add levels chosen from seed to those of the frame, and, where baseQIdx
// is not 0, delta q and delta lf, for every plane with delta_lf_multi
// as seed chooses. It returns the samples of the frame after the loop
// filter, at 10 bits, and nil at 8 bits, where the output's
// Reconstruction holds them. It is built only with the interop build
// tag.
func EncodeVariedLoopFilter(img image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*Encoded, *ycbcr.Planes, error) {
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, false, false)
}

// EncodeVariedCDEF is EncodeVariedLoopFilter with enable_cdef set, with
// the loop filter off where seed % 4 is 3, so that CDEF filters the
// samples of the tiles themselves, and with CDEF, whose cdef_bits is
// (seed / 4) % 4 and whose damping and strengths are chosen from seed,
// and whose cdef_idx is chosen at random in each 64 × 64 block of luma
// samples that codes one. It returns the samples of the frame after the
// loop filter and CDEF, at 10 bits, and nil at 8 bits, where the
// output's Reconstruction holds them. It is built only with the interop
// build tag.
func EncodeVariedCDEF(img image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*Encoded, *ycbcr.Planes, error) {
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, true, false)
}

// EncodeVariedSuperres is EncodeVariedCDEF with enable_superres set, of
// a frame coded with use_superres, whose SuperresDenom, from 9 to 16,
// and whose tile columns, one or two where the frame is wide enough,
// are chosen from seed. Only the first FrameWidth columns of img are
// coded, and the upscaling process of Section 7.16 widens them back to
// the width of img. It returns the samples of the frame after the loop
// filter, CDEF and the upscaling, at 10 bits, and nil at 8 bits, where
// the output's Reconstruction holds them. It is built only with the
// interop build tag.
func EncodeVariedSuperres(img image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*Encoded, *ycbcr.Planes, error) {
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, true, true)
}

// encodeVariedFilters is EncodeVariedSuperres if superres is set, and
// otherwise EncodeVariedCDEF if cdef is set, and EncodeVariedLoopFilter
// if not.
func encodeVariedFilters(img image.Image, baseQIdx uint8, bitDepth int, seed uint64, cdef, superres bool) (*Encoded, *ycbcr.Planes, error) {
	r := rand.New(rand.NewPCG(seed, 1))
	_, mono := img.(*image.Gray)
	header := func(h *FrameHeader) {
		if !cdef || seed%4 != 3 {
			l := &h.LoopFilter
			l.Level[0], l.Level[1] = uint8(1+r.IntN(maxLoopFilter)), uint8(r.IntN(maxLoopFilter+1))
			if !mono {
				l.Level[2], l.Level[3] = uint8(r.IntN(maxLoopFilter+1)), uint8(r.IntN(maxLoopFilter+1))
			}
			l.Sharpness = uint8(r.IntN(8))
			l.DeltaEnabled = r.IntN(4) != 0
			if l.DeltaEnabled && r.IntN(2) == 0 {
				l.DeltaUpdate, l.RefDeltas[intraFrame] = true, int8(r.IntN(128)-64)
			}
		}
		if cdef {
			variedCDEF(h, mono, seed)
		}
		s := &h.Segmentation
		s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
		for i, q := range []int16{0, -255, 40, -60} {
			s.FeatureEnabled[i][segLvlAltQ], s.FeatureData[i][segLvlAltQ] = true, q
			for j := range frameLFCount {
				if r.IntN(2) == 0 {
					s.FeatureEnabled[i][segLvlAltLFYV+j] = true
					s.FeatureData[i][segLvlAltLFYV+j] = int16(r.IntN(2*maxLoopFilter+1) - maxLoopFilter)
				}
			}
		}
		if baseQIdx > 0 {
			h.DeltaQPresent, h.DeltaQRes = true, uint8(r.IntN(4))
			h.DeltaLFPresent, h.DeltaLFRes, h.DeltaLFMulti = true, uint8(r.IntN(4)), r.IntN(2) == 0
		}
	}
	p := encodeParams{
		bitDepth: bitDepth, baseQIdx: baseQIdx, header: header, txModeSelect: true, filterIntra: true, edgeFilter: true, cdef: cdef,
		choose: func(src *source) blockChooser {
			return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, intraTools: true, segmentation: true, txSizes: true}
		},
	}
	if superres {
		r := rand.New(rand.NewPCG(seed, 3))
		p.superresDenom, p.tileColsLog2 = superresDenomMin+r.IntN(2*superresNum-superresDenomMin+1), r.IntN(2)
	}
	e, err := encode(img, p)
	if err != nil {
		return nil, nil, err
	}
	return e, e.samples, nil
}

// variedCDEF sets in the frame header h, of a monochrome frame if mono
// is set, the CDEF parameters of EncodeVariedCDEF for seed, unless the
// frame is coded lossless, where cdef_params() codes none.
func variedCDEF(h *FrameHeader, mono bool, seed uint64) {
	if h.CodedLossless {
		return
	}
	r := rand.New(rand.NewPCG(seed, 2))
	sec := [4]uint8{0, 1, 2, 4}
	c := &h.CDEF
	c.Damping, c.Bits = 3+r.IntN(4), int(seed/4%4)
	for i := range 1 << c.Bits {
		c.YPriStrength[i], c.YSecStrength[i] = uint8(r.IntN(16)), sec[r.IntN(4)]
		if !mono {
			c.UVPriStrength[i], c.UVSecStrength[i] = uint8(r.IntN(16)), sec[r.IntN(4)]
		}
	}
}

// variedChooser makes the choices of EncodeVaried,
// EncodeVariedIntraTools, EncodeVariedScreenContent,
// EncodeVariedSegmentation, EncodeVariedTxSize,
// EncodeVariedHighBitDepth, EncodeVariedLoopFilter, EncodeVariedCDEF
// and EncodeVariedSuperres, cdef_idx among them where the frame codes
// it.
type variedChooser struct {
	r     *rand.Rand
	quant *predChooser
	// intraTools chooses filter intra and chroma from luma too, in the
	// blocks without palettes or intra block copy, screenContent
	// palettes and intra block copy, segmentation the segment_id and the
	// deltas, and txSizes the transform sizes.
	intraTools, screenContent, segmentation, txSizes bool
}

func (c *variedChooser) partition(_ *tileCoder, _, _ int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	var ps []partition
	for p := range numPartitions {
		if validPartition(p, bSize, hasRows, hasCols) {
			ps = append(ps, p)
		}
	}
	return ps[c.r.IntN(len(ps))], false
}

func (c *variedChooser) modes(t *tileCoder) {
	b := &t.b
	b.skip = c.r.IntN(5) == 0
	if c.segmentation {
		c.segmentModes(t)
	}
	b.yMode = predMode(c.r.IntN(intraModes))
	b.uvMode = predMode(c.r.IntN(intraModes))
	b.angleDeltaY = c.r.IntN(2*maxAngleDelta+1) - maxAngleDelta
	b.angleDeltaUV = c.r.IntN(2*maxAngleDelta+1) - maxAngleDelta
	if c.screenContent {
		c.screenContentModes(t)
	}
	if c.intraTools && !b.useIntrabc {
		c.intraToolModes(t)
	}
	if c.txSizes {
		c.txSizeModes(t)
	}
	if t.f.cdefIdx != nil {
		b.cdefIdx = c.r.IntN(1 << t.f.hdr.CDEF.Bits)
	}
}

// intraToolModes gives the current block filter intra and chroma from
// luma at random, where it can code them and has no palette for the
// plane.
func (c *variedChooser) intraToolModes(t *tileCoder) {
	b := &t.b
	// filter_intra_mode_info() codes filter intra only for DC_PRED, and
	// only in a block of up to 32 × 32 samples, which it checks.
	if t.f.seq.EnableFilterIntra && b.paletteSizeY == 0 && c.r.IntN(3) == 0 {
		b.yMode, b.useFilterIntra = dcPred, true
		b.filterIntraMode = filterIntraMode(c.r.IntN(intraFilterModes))
	}
	if t.cflAllowed() && b.paletteSizeUV == 0 && c.r.IntN(3) == 0 {
		b.uvMode = uvCflPred
		for b.cflAlphaU == 0 && b.cflAlphaV == 0 {
			b.cflAlphaU, b.cflAlphaV = c.r.IntN(2*cflAlphabetSize+1)-cflAlphabetSize, c.r.IntN(2*cflAlphabetSize+1)-cflAlphabetSize
		}
	}
}

// txSizeModes gives the current block, whose other modes are chosen, in
// a frame with TX_MODE_SELECT, its transform size split a random number
// of times, or if it uses intra block copy and codes a transform size
// tree, a random tree, where the block can code them.
func (c *variedChooser) txSizeModes(t *tileCoder) {
	b := &t.b
	if t.f.hdr.TxMode != TxModeSelect || b.lossless || b.miSize == block4x4 {
		return
	}
	if !b.useIntrabc {
		for range c.r.IntN(min(int(maxTxDepthOf[b.miSize]), maxTxDepth) + 1) {
			b.txSize = splitTxSize[b.txSize]
		}
		return
	}
	if b.skip {
		return
	}
	maxTxSz := maxTxSizeRect[b.miSize]
	txW4, txH4 := int(txWidth[maxTxSz])>>2, int(txHeight[maxTxSz])>>2
	for row := b.miRow; row < b.miRow+int(numH4[b.miSize]); row += txH4 {
		for col := b.miCol; col < b.miCol+int(numW4[b.miSize]); col += txW4 {
			c.varTx(t, row, col, maxTxSz, 0)
		}
	}
}

// varTx sets InterTxSizes over the transform block of size txSz at mode
// info position row, col to a random tree, which read_var_tx_size()
// codes at depth.
func (c *variedChooser) varTx(t *tileCoder, row, col int, txSz txSize, depth int) {
	if row >= t.f.miRows || col >= t.f.miCols {
		return
	}
	w4, h4 := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	if txSz != tx4x4 && depth < maxVarTxDepth && c.r.IntN(2) == 0 {
		sub := splitTxSize[txSz]
		for i := 0; i < h4; i += int(txHeight[sub]) >> 2 {
			for j := 0; j < w4; j += int(txWidth[sub]) >> 2 {
				c.varTx(t, row+i, col+j, sub, depth+1)
			}
		}
		return
	}
	t.setInterTxSizes(row, col, w4, h4, txSz)
}

func (c *variedChooser) quantize(t *tileCoder, p, x, y int, txSz txSize, types []txType, quant []int32) txType {
	typ := types[c.r.IntN(len(types))]
	return c.quant.quantize(t, p, x, y, txSz, []txType{typ}, quant)
}

// segmentModes gives the current block, whose skip flag is chosen, a
// segment_id and deltas of the quantizer index and the loop filter
// chosen at random among those the syntax can code, the deltas mostly
// small and sometimes as large as it codes.
func (c *variedChooser) segmentModes(t *tileCoder) {
	b := &t.b
	h := t.f.hdr
	s := &h.Segmentation
	id := c.r.IntN(s.LastActiveSegID + 1)
	if !s.SegIDPreSkip && b.skip {
		id, _ = t.segmentPred()
	}
	t.setSegment(id)
	if s.SegIDPreSkip && h.segFeatureActive(id, segLvlSkip) {
		b.skip = true
	}
	if !t.deltasCoded() {
		return
	}
	delta := func() int {
		if c.r.IntN(4) == 0 {
			return c.r.IntN(2*maxDelta+1) - maxDelta
		}
		return c.r.IntN(2*deltaQSmall+3) - deltaQSmall - 1
	}
	b.deltaQ = delta()
	if h.DeltaLFPresent {
		n := 1
		if h.DeltaLFMulti {
			n = frameLFCount - 2*b2i(t.f.numPlanes == 1)
		}
		for i := range n {
			b.deltaLF[i] = delta()
		}
	}
}

// screenContentModes gives the current block intra block copy, with a
// motion vector chosen at random among those that is_mv_valid() allows,
// or palettes of random colours with random colour index maps, where the
// block can code them.
func (c *variedChooser) screenContentModes(t *tileCoder) {
	b := &t.b
	r := c.r
	if r.IntN(3) == 0 {
		pred := t.predMV()
		for range 64 {
			y := t.miRowStart*4 + r.IntN((b.miRow-t.miRowStart)*4+1)
			x := t.miColStart*4 + r.IntN((t.miColEnd-t.miColStart)*4)
			b.mv = motionVector{int32(y-b.miRow*4) * 8, int32(x-b.miCol*4) * 8}
			d0, d1 := b.mv[0]-pred[0], b.mv[1]-pred[1]
			if t.isMVValid() && max(d0, -d0) <= 1<<14 && max(d1, -d1) <= 1<<14 {
				b.useIntrabc = true
				return
			}
		}
	}
	if !t.paletteAllowed() {
		return
	}
	bw, bh := blockWidth(b.miSize), blockHeight(b.miSize)
	colorMap := func(m *[paletteMapStride * 64]uint8, n, w, h int) {
		for i := range h {
			for j := range w {
				v := uint8(r.IntN(n))
				if j > 0 && r.IntN(2) == 0 {
					v = m[i*paletteMapStride+j-1]
				}
				m[i*paletteMapStride+j] = v
			}
		}
	}
	palette := func(n int, distinct bool) (p [paletteColors]uint16) {
		var colors []uint16
		for len(colors) < n {
			if c := uint16(r.IntN(1 << t.f.bitDepth)); !distinct || !slices.Contains(colors, c) {
				colors = append(colors, c)
			}
		}
		slices.Sort(colors)
		copy(p[:], colors)
		return p
	}
	if r.IntN(3) == 0 {
		b.yMode = dcPred
		b.paletteSizeY = 2 + r.IntN(paletteColors-1)
		b.paletteColors[0] = palette(b.paletteSizeY, true)
		colorMap(&t.colorMap[0], b.paletteSizeY, bw, bh)
	}
	if b.hasChroma && r.IntN(3) == 0 {
		b.uvMode = dcPred
		b.paletteSizeUV = 2 + r.IntN(paletteColors-1)
		b.paletteColors[1] = palette(b.paletteSizeUV, false)
		b.paletteColors[2] = palette(b.paletteSizeUV, false)
		b.paletteDeltaV = r.IntN(2) == 0
		colorMap(&t.colorMap[1], b.paletteSizeUV, max(bw>>t.f.subX, 4), max(bh>>t.f.subY, 4))
	}
}
