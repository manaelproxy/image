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

//go:build interop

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

// EncodePlanesBaseQIdx is EncodePlanes at the quantizer index baseQIdx,
// as EncodeBaseQIdx is Encode. It is built only with the interop build
// tag.
func EncodePlanesBaseQIdx(p *ycbcr.Planes, baseQIdx uint8) (*Encoded, error) {
	src, err := newPlanesSource(p)
	if err != nil {
		return nil, err
	}
	return encodeSource(src, encodeParams{baseQIdx: baseQIdx})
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
// intra block copy and split a transform block with txfm_split, the 64
// × 64 blocks of luma samples whose cdef_idx is coded, and the loop
// restoration units coded with the Wiener filter and with the self
// guided filter. Of the frames that Decoder decodes, it counts the inter
// blocks too, those of each YMode from NEARESTMV to NEWMV, those whose
// two interpolation filters differ, the blocks whose seg_id_predicted is
// set, the inter blocks that predict from a reference frame of another
// size, which is_scaled(), and the inter blocks whose motion vector
// prediction finds a motion vector in MotionFieldMvs, which a frame with
// use_ref_frame_mvs projects from its reference frames. Of the inter
// blocks, InterModes counts those that predict from one reference frame
// by YMode from NEARESTMV to NEWMV, and CompoundModes the compound ones
// by YMode from NEAREST_NEARESTMV to NEW_NEWMV, of which Distance
// counts those that predict with COMPOUND_DISTANCE, Unidirectional
// those whose two reference frames are both from LAST_FRAME to
// GOLDEN_FRAME or both from BWDREF_FRAME to ALTREF_FRAME, SkipMode
// those that use skip mode, and Wedge and DiffWtd those that predict
// with COMPOUND_WEDGE and COMPOUND_DIFFWTD; InterIntraModes counts the
// blocks with inter-intra prediction by interintra_mode, and
// WedgeInterIntra those of them that blend with a wedge; OBMC counts the
// blocks of motion_mode OBMC, and MotionModeOBMC those of them that code
// it with motion_mode rather than use_obmc; LocalWarp counts the blocks
// of motion_mode LOCALWARP, LocalValid those of them that the warp
// estimation and setup shear processes find valid, which the block warp
// process predicts, and GlobalWarp the blocks that it predicts from the
// global motion of a reference frame. It counts a block that uses
// intra block copy or a transform size tree of an inter frame under
// IntraBC and TxfmSplit.
type IntraToolUse struct {
	FilterIntra, CFL, EdgeFilter, Palette, IntraBC int
	Segment, DeltaQ, DeltaLF                       int
	QMatrix                                        int
	TxDepth, TxfmSplit                             int
	CDEF                                           int
	Wiener, SelfGuided                             int
	Inter                                          int
	InterModes                                     [4]int
	DualFilter, SegPredicted                       int
	Scaled, Temporal                               int
	CompoundModes                                  [8]int
	Distance, Unidirectional, SkipMode             int
	Wedge, DiffWtd                                 int
	InterIntraModes                                [4]int
	WedgeInterIntra                                int
	OBMC, MotionModeOBMC                           int
	LocalWarp, LocalValid, GlobalWarp              int
}

// exported returns the counts of u as IntraToolUse.
func (u *intraToolUse) exported() IntraToolUse {
	return IntraToolUse{
		FilterIntra: u.filterIntra, CFL: u.cfl, EdgeFilter: u.edgeFilter, Palette: u.palette, IntraBC: u.intrabc,
		Segment: u.segment, DeltaQ: u.deltaQ, DeltaLF: u.deltaLF, QMatrix: u.qmatrix,
		TxDepth: u.txDepth, TxfmSplit: u.txfmSplit, CDEF: u.cdef,
		Wiener: u.wiener, SelfGuided: u.sgrproj,
		Inter: u.inter, InterModes: u.interModes, DualFilter: u.dualFilter, SegPredicted: u.segPredicted, Scaled: u.scaled,
		Temporal: u.temporal, CompoundModes: u.compoundModes, Distance: u.distance, Unidirectional: u.unidirectional,
		SkipMode: u.skipMode, Wedge: u.wedge, DiffWtd: u.diffWtd, InterIntraModes: u.interIntraModes,
		WedgeInterIntra: u.wedgeInterIntra, OBMC: u.obmc, MotionModeOBMC: u.motionModeOBMC,
		LocalWarp: u.localWarp, LocalValid: u.localValid, GlobalWarp: u.globalWarp,
	}
}

// DecodeFrame decodes the tiles of the frame hdr, 8-bit or 10-bit, 4:2:0
// or monochrome, with the tile syntax of this package, applies the loop
// filter and CDEF, upscales a frame that uses superres, applies loop
// restoration, and returns the samples of the frame at its bit depth and
// its upscaled width, with film grain added if the frame applies it. It
// is built only with the interop build tag.
func DecodeFrame(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile) (*ycbcr.Planes, IntraToolUse, error) {
	cc := &seq.ColorConfig
	if cc.BitDepth > 10 || !cc.MonoChrome && (!cc.SubsamplingX || !cc.SubsamplingY) {
		return nil, IntraToolUse{}, UnsupportedError("frame other than 8-bit or 10-bit 4:2:0 or monochrome")
	}
	var u intraToolUse
	f, err := decodeFrame(seq, hdr, tiles, decodeParams{uses: &u})
	if err != nil {
		return nil, IntraToolUse{}, err
	}
	return f.output(), u.exported(), nil
}

// Decoder decodes the temporal units of an AV1 bitstream in order, as
// the decoding process of Section 7 does, for the streams that
// DecodeFrame decodes: key frames and intra-only frames, and inter and
// switch frames whose blocks are intra or predicted by a translation
// from one reference frame, of the frame's size or of another, shown or
// not, of up to 1 << 26 luma samples, and frames shown again with
// show_existing_frame, with the reference frames that the reference
// frame update and loading processes of Sections 7.20 and 7.21 keep
// between them. It is built only with the interop build tag.
type Decoder struct {
	d    streamDecoder
	uses intraToolUse
}

// Decode decodes the next temporal unit, data, whose OBUs are in the low
// overhead bitstream format of Section 5.2, and returns the frames that
// the output process of Section 7.18 outputs for it, in order, with
// film grain added where their parameters apply it. The frames may
// share their samples with the reference frames, and must not be
// changed. A frame of a bit depth, a subsampling or a size that the
// decoder does not decode, or a tile list OBU, returns an
// UnsupportedError that names it; after an error, what the decoder
// decodes is unspecified.
func (d *Decoder) Decode(data []byte) ([]*ycbcr.Planes, error) {
	d.d.uses = &d.uses
	return d.d.decodeTemporalUnit(data)
}

// Use returns what the frames that d has decoded use of the tools that
// IntraToolUse counts.
func (d *Decoder) Use() IntraToolUse {
	return d.uses.exported()
}

// HeaderParser parses the temporal units of an AV1 bitstream in order,
// as Decoder does, with the state of the reference frames that their
// frame headers read and save, but decodes no tile, so that it parses
// the headers of a stream without the work of decoding it, and those of
// the frames that Decoder does not decode too. It is built only with the
// interop build tag.
type HeaderParser struct {
	seq  *SequenceHeader
	refs refState
}

// Parse parses the next temporal unit, data, whose OBUs are in the low
// overhead bitstream format of Section 5.2, as ParseTemporalUnit does,
// with the frames before it in the stream. After an error, what it
// parses is unspecified.
func (p *HeaderParser) Parse(data []byte) (*TemporalUnit, error) {
	tu, err := parseTemporalUnit(data, p.seq, &p.refs, false)
	if err != nil {
		return nil, err
	}
	p.seq = tu.Sequence
	return tu, nil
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
	return e, e.Samples, nil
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
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, variedFilters{})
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
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, variedFilters{cdef: true})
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
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, variedFilters{cdef: true, superres: true})
}

// EncodeVariedRestoration is EncodeVariedCDEF with enable_restoration
// set, and with EncodeVariedSuperres's superres too if superres is set,
// in superblocks of 128 × 128 samples where (seed / 2) % 2 is 1, and in
// one or two tile columns as seed chooses. lr_params() is chosen from
// seed: the FrameRestorationType of luma is not RESTORE_NONE, that of
// each chroma plane is any, and LoopRestorationSize is any that the
// superblock size allows, for chroma half that of luma or not. Every
// restoration unit is of a type chosen at random among those that
// FrameRestorationType allows, RESTORE_NONE in one unit in four where it
// allows one other, with coefficients and a self guided filter set
// chosen at random in the ranges that read_lr_unit() codes. It returns
// the samples of the frame after the loop filter, CDEF, the upscaling
// and loop restoration, at 10 bits, and nil at 8 bits, where the
// output's Reconstruction holds them. It is built only with the interop
// build tag.
func EncodeVariedRestoration(img image.Image, baseQIdx uint8, bitDepth int, seed uint64, superres bool) (*Encoded, *ycbcr.Planes, error) {
	return encodeVariedFilters(img, baseQIdx, bitDepth, seed, variedFilters{cdef: true, superres: superres, restoration: true})
}

// EncodeVariedFilmGrain is EncodeVaried at bitDepth, 8 or 10, with
// film_grain_params_present set and film_grain_params() chosen at random
// from seed by variedFilmGrain. It returns the samples that the decoding
// process outputs, with film grain, and the output's Reconstruction is
// nil. It is built only with the interop build tag.
func EncodeVariedFilmGrain(img image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*Encoded, *ycbcr.Planes, error) {
	_, mono := img.(*image.Gray)
	g := variedFilmGrain(rand.New(rand.NewPCG(seed, 6)), mono)
	e, err := encode(img, encodeParams{
		bitDepth: bitDepth, baseQIdx: baseQIdx, filmGrain: g,
		choose: func(src *source) blockChooser {
			return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}}
		},
	})
	if err != nil {
		return nil, nil, err
	}
	return e, e.Samples, nil
}

// variedFilmGrain returns film_grain_params() chosen by r for a frame
// with 4:2:0 subsampling, or a monochrome one if mono is set, among those
// that Section 6.8.20 allows: up to 14 points for luma and 10 for each
// chroma plane, with values in increasing order and scalings of any
// value, chroma scaled from luma in one frame in four, the same number of
// points for both chroma planes or none, and any value of the other
// syntax elements, the auto-regressive coefficients of half the frames
// between -32 and 31 so that the filter does not always saturate.
func variedFilmGrain(r *rand.Rand, mono bool) *FilmGrainParams {
	g := &FilmGrainParams{ApplyGrain: true, UpdateGrain: true, GrainSeed: uint16(r.Uint32())}
	points := func(n int, values, scalings []uint8) {
		v := r.Perm(256)[:n]
		slices.Sort(v)
		for i := range n {
			values[i], scalings[i] = uint8(v[i]), uint8(r.IntN(256))
		}
	}
	g.NumYPoints = r.IntN(maxYPoints + 1)
	points(g.NumYPoints, g.PointYValue[:], g.PointYScaling[:])
	if !mono {
		g.ChromaScalingFromLuma = r.IntN(4) == 0
		if !g.ChromaScalingFromLuma && g.NumYPoints != 0 {
			if n := r.IntN(maxChromaPoints + 1); n != 0 {
				g.NumCbPoints, g.NumCrPoints = n, 1+r.IntN(maxChromaPoints)
			}
			points(g.NumCbPoints, g.PointCbValue[:], g.PointCbScaling[:])
			points(g.NumCrPoints, g.PointCrValue[:], g.PointCrScaling[:])
		}
	}
	g.ScalingShift, g.ARCoeffLag = 8+r.IntN(4), r.IntN(4)
	coeff := func() int8 { return int8(r.IntN(256) - 128) }
	if r.IntN(2) == 0 {
		coeff = func() int8 { return int8(r.IntN(64) - 32) }
	}
	numPosLuma, numPosChroma := g.numPos()
	if g.NumYPoints != 0 {
		for i := range numPosLuma {
			g.ARCoeffsY[i] = coeff()
		}
	}
	for i := range numPosChroma {
		if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
			g.ARCoeffsCb[i] = coeff()
		}
		if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
			g.ARCoeffsCr[i] = coeff()
		}
	}
	g.ARCoeffShift, g.GrainScaleShift = 6+r.IntN(4), r.IntN(4)
	if g.NumCbPoints != 0 {
		g.CbMult, g.CbLumaMult, g.CbOffset = uint8(r.IntN(256)), uint8(r.IntN(256)), uint16(r.IntN(512))
	}
	if g.NumCrPoints != 0 {
		g.CrMult, g.CrLumaMult, g.CrOffset = uint8(r.IntN(256)), uint8(r.IntN(256)), uint16(r.IntN(512))
	}
	g.OverlapFlag, g.ClipToRestrictedRange = r.IntN(2) == 0, r.IntN(2) == 0
	return g
}

// variedFilters are the filters that encodeVariedFilters turns on: CDEF,
// superres and loop restoration, and with none of them the loop filter
// alone.
type variedFilters struct{ cdef, superres, restoration bool }

// encodeVariedFilters is EncodeVariedRestoration if filters.restoration
// is set, and otherwise EncodeVariedSuperres if filters.superres is set,
// EncodeVariedCDEF if filters.cdef is set, and EncodeVariedLoopFilter if
// none of them is.
func encodeVariedFilters(img image.Image, baseQIdx uint8, bitDepth int, seed uint64, filters variedFilters) (*Encoded, *ycbcr.Planes, error) {
	r := rand.New(rand.NewPCG(seed, 1))
	_, mono := img.(*image.Gray)
	cdef := filters.cdef
	sb128 := filters.restoration && seed/2%2 == 1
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
		if filters.restoration {
			variedRestoration(h, mono, sb128, seed)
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
	if filters.superres {
		r := rand.New(rand.NewPCG(seed, 3))
		p.superresDenom, p.tileColsLog2 = superresDenomMin+r.IntN(2*superresNum-superresDenomMin+1), r.IntN(2)
	}
	if filters.restoration {
		p.sb128 = sb128
		p.tileColsLog2 = int(seed / 4 % 2)
		p.restoration = func(f *frameState) { variedUnits(f, rand.New(rand.NewPCG(seed, 5))) }
	}
	e, err := encode(img, p)
	if err != nil {
		return nil, nil, err
	}
	return e, e.Samples, nil
}

// variedRestoration sets in the frame header h, of a monochrome frame if
// mono is set and with 128 × 128 superblocks if sb128 is set, the
// lr_params() of EncodeVariedRestoration for seed.
func variedRestoration(h *FrameHeader, mono, sb128 bool, seed uint64) {
	r := rand.New(rand.NewPCG(seed, 4))
	l := &h.LoopRestoration
	l.Type[0] = RestorationType(1 + r.IntN(3))
	if !mono {
		l.Type[1], l.Type[2] = RestorationType(r.IntN(4)), RestorationType(r.IntN(4))
	}
	shift := r.IntN(3)
	if sb128 {
		shift = 1 + r.IntN(2)
	}
	l.setSizes(restorationTileSizeMax>>(2-shift), r.IntN(2))
}

// variedUnits sets each restoration unit of the frame f to one chosen
// with r, as EncodeVariedRestoration chooses them. The coefficients that
// read_lr_unit() derives rather than codes are left for it to set.
func variedUnits(f *frameState, r *rand.Rand) {
	for p := range f.numPlanes {
		frameType := f.hdr.LoopRestoration.Type[p]
		for i := range f.lr[p].units {
			u := &f.lr[p].units[i]
			switch frameType {
			case RestoreWiener, RestoreSgrproj:
				if r.IntN(4) != 0 {
					u.typ = frameType
				}
			default:
				u.typ = RestorationType(r.IntN(3))
			}
			for pass := range u.wiener {
				for j := range u.wiener[pass] {
					u.wiener[pass][j] = int8(wienerTapsMin[j] + r.IntN(wienerTapsMax[j]-wienerTapsMin[j]+1))
				}
			}
			u.sgrSet = uint8(r.IntN(1 << sgrprojParamsBits))
			for k := range u.sgrXqd {
				u.sgrXqd[k] = int8(sgrprojXqdMin[k] + r.IntN(sgrprojXqdMax[k]-sgrprojXqdMin[k]+1))
			}
		}
	}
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
// EncodeVariedHighBitDepth, EncodeVariedLoopFilter, EncodeVariedCDEF,
// EncodeVariedSuperres and EncodeVariedRestoration, cdef_idx among them
// where the frame codes it.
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
	if s := &h.Segmentation; s.Enabled {
		id := c.r.IntN(s.LastActiveSegID + 1)
		if !s.SegIDPreSkip && b.skip {
			id, _ = t.segmentPred()
		}
		t.setSegment(id)
		if s.SegIDPreSkip && h.segFeatureActive(id, segLvlSkip) {
			b.skip = true
		}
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
// frame and the block can code them.
func (c *variedChooser) screenContentModes(t *tileCoder) {
	b := &t.b
	r := c.r
	if t.f.hdr.AllowIntraBC && r.IntN(3) == 0 {
		pred := t.predMV()
		for range 64 {
			y := t.miRowStart*4 + r.IntN((b.miRow-t.miRowStart)*4+1)
			x := t.miColStart*4 + r.IntN((t.miColEnd-t.miColStart)*4)
			b.mv[0] = motionVector{int32(y-b.miRow*4) * 8, int32(x-b.miCol*4) * 8}
			d0, d1 := b.mv[0][0]-pred[0], b.mv[0][1]-pred[1]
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

// EncodeVariedInter encodes frames, of one size, *image.YCbCr with 4:2:0
// subsampling or *image.Gray, as a stream of a shown key frame and shown
// inter frames at bitDepth, 8 or 10, and baseQIdx, with the partitions,
// modes, intra tools, segments and transform sizes of EncodeVaried
// chosen with seed, and in the inter frames blocks that are intra or
// predicted from a random reference frame with a random mode, entry of
// the motion vector stack, motion vector, up to 1024 units from the one
// predicted, and interpolation filters, dual ones among them, whose
// residuals approach the frame. The inter frames
// take their headers in turn from a fixed list, each predicting with the
// frame before it as its primary reference frame: switchable and fixed
// interpolation filters, motion vectors of each precision, palettes,
// global motion by a translation and of other types, by which the block
// warp process predicts blocks of GLOBALMV and GLOBAL_GLOBALMV without
// force_integer_mv, with and without it, the deltas of the
// loop filter by reference frame and mode, segments that set the
// reference frame, skip and global motion, lossless segments, and
// segment ids predicted from the frame before, among them from one that
// kept those of the frame before it. Three frames in four take
// candidates for their motion vectors from the motion vectors of their
// reference frames, with use_ref_frame_mvs, and three in four allow
// compound prediction, two in three of them with skip mode where
// skip_mode_params() allows it: a compound block takes a random pair of
// reference frames that the syntax can code, mode, entry of the stack
// and motion vectors, and averages its two predictions, weights them by
// their distances, or blends them with a random wedge or by their
// difference, and a block of skip mode those of skip mode. One block in
// three from 8 × 8 to 32 × 32 samples that predicts from one reference
// frame blends its prediction with an intra prediction of a random
// interintra_mode, by a random wedge or by the mode. Three frames in four
// set is_motion_mode_switchable, and half of them allow_warped_motion,
// under which read_motion_mode() codes motion_mode rather than use_obmc
// where the find warp samples process finds samples; one block in two
// that predicts from one reference frame and for which the syntax codes
// either uses OBMC or, half the time where it codes motion_mode,
// LOCALWARP. The frames are split
// into 2 × 2 tiles where they have the superblocks for them. It returns
// the sequence header, the temporal units, and what the frames decode
// to, the reconstruction that writing them leaves. It is built only with
// the interop build tag.
func EncodeVariedInter(frames []image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*SequenceHeader, [][]byte, []*ycbcr.Planes, error) {
	return encodeVariedInter(frames, baseQIdx, bitDepth, seed, variedPlain)
}

// EncodeVariedScaledInter is EncodeVariedInter with frames of other
// sizes among the reference frames: each frame after the key frame is
// coded twice, in one temporal unit, first as a frame that is not shown,
// at a size of its own of at least half the sequence's maximum in each
// direction, so that every reference frame is within the scale that
// Section 7.11.3.3 allows, and then shown at the sequence's maximum
// size. Both are signalled with frame_size_override_flag, by
// frame_size_with_refs() from a reference frame of that size where
// there is one, and one time in three coded with superres and a
// SuperresDenom from 9 to 16, so that a frame predicts from reference
// frames larger and smaller than it and from those of UpscaledWidth.
// Every frame output is of the sequence's maximum size, so that a
// decoder that scales its output to the size of the track, as avifdec
// does, outputs the frames as they are decoded. Blocks of GLOBALMV with
// global motion other than a translation predict from a reference frame
// that is_scaled() by a translation. It is built only with the interop
// build tag.
func EncodeVariedScaledInter(frames []image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*SequenceHeader, [][]byte, []*ycbcr.Planes, error) {
	return encodeVariedInter(frames, baseQIdx, bitDepth, seed, variedScaled)
}

// EncodeVariedLaterInter is EncodeVariedInter with reference frames that
// come after the frame in order: each frame after the key frame is
// coded twice, in one temporal unit, first as a frame that is not shown,
// with an order hint 6 later than its own, and then shown. Each frame
// takes its seven reference frames from the seven slots last refreshed
// in a random order, so that the three frames not shown with order
// hints after that of a frame shown are among its reference frames, as
// any of them, and use_ref_frame_mvs projects the motion vectors of
// BWDREF_FRAME, ALTREF2_FRAME and ALTREF_FRAME where they come after it,
// up to the limit of MFMV_STACK_SIZE, as well as those of LAST_FRAME and
// LAST2_FRAME. It is built only with
// the interop build tag.
func EncodeVariedLaterInter(frames []image.Image, baseQIdx uint8, bitDepth int, seed uint64) (*SequenceHeader, [][]byte, []*ycbcr.Planes, error) {
	return encodeVariedInter(frames, baseQIdx, bitDepth, seed, variedLater)
}

// variedInterMode selects among the streams that encodeVariedInter
// writes.
type variedInterMode int

const (
	variedPlain  variedInterMode = iota // EncodeVariedInter
	variedScaled                        // EncodeVariedScaledInter
	variedLater                         // EncodeVariedLaterInter
)

// encodeVariedInter is EncodeVariedInter, EncodeVariedScaledInter or
// EncodeVariedLaterInter, as mode selects.
func encodeVariedInter(frames []image.Image, baseQIdx uint8, bitDepth int, seed uint64, mode variedInterMode) (*SequenceHeader, [][]byte, []*ycbcr.Planes, error) {
	if len(frames) == 0 {
		return nil, nil, nil, UnsupportedError("no frames")
	}
	srcs := make([]*source, len(frames))
	for i, m := range frames {
		s, err := newSource(m)
		if err != nil {
			return nil, nil, nil, err
		}
		if i > 0 && (s.width != srcs[0].width || s.height != srcs[0].height || s.numPlanes != srcs[0].numPlanes) {
			return nil, nil, nil, UnsupportedError("frames of different sizes or formats")
		}
		srcs[i] = s
	}
	r := rand.New(rand.NewPCG(seed, 2))
	mono := srcs[0].numPlanes == 1
	seq := encoderSequence(srcs[0])
	seq.StillPicture, seq.ReducedStillPictureHeader = false, false
	seq.ColorConfig.BitDepth = bitDepth
	seq.EnableOrderHint, seq.OrderHintBits = true, 7
	seq.EnableDualFilter, seq.EnableCDEF, seq.EnableInterintraCompound = true, true, true
	seq.EnableFilterIntra, seq.EnableIntraEdgeFilter = true, true
	seq.EnableRefFrameMVs = true
	seq.EnableJntComp, seq.EnableMaskedCompound = true, true
	seq.EnableWarpedMotion = true
	seq.EnableSuperres = mode == variedScaled
	key := encoderFrameHeader(seq, baseQIdx, 1, 1, superresNum)
	key.DisableFrameEndUpdateCDF = false
	if !key.CodedLossless {
		// A lossless frame codes neither the loop filter nor CDEF.
		key.TxMode = TxModeSelect
		key.LoopFilter.Level = [4]uint8{uint8(1 + r.IntN(maxLoopFilter)), uint8(r.IntN(maxLoopFilter + 1))}
		if !mono {
			key.LoopFilter.Level[2], key.LoopFilter.Level[3] = uint8(r.IntN(maxLoopFilter+1)), uint8(r.IntN(maxLoopFilter+1))
		}
		key.LoopFilter.Sharpness = uint8(r.IntN(8))
		variedCDEF(key, mono, seed)
	}
	if key.TileInfo.NumTiles() > 1 {
		key.TileInfo.TileSizeBytes = 4
	}
	choose := func(i int) blockChooser {
		return &variedInterChooser{variedChooser{
			r: r, quant: &predChooser{src: srcs[i]}, intraTools: true, screenContent: true, segmentation: true, txSizes: true,
		}}
	}
	var (
		refs  refState
		d     streamDecoder
		units [][]byte
		out   []*ycbcr.Planes
	)
	// apply decodes the OBUs data, which the next frame is written
	// against.
	apply := func(data []byte) (*TemporalUnit, error) {
		tu, err := parseTemporalUnit(data, seq, &refs, false)
		if err != nil {
			return nil, err
		}
		if _, err := d.decodeTemporalUnit(data); err != nil {
			return nil, err
		}
		return tu, nil
	}
	tiles, f := writeTiles(seq, key, &frameInputs{}, choose(0))
	payload, err := AppendFrameHeader(nil, seq, OBUHeader{Type: OBUFrame}, key, false)
	if err != nil {
		return nil, nil, nil, err
	}
	if payload, err = AppendTileGroup(payload, key, 0, tiles, true); err != nil {
		return nil, nil, nil, err
	}
	seqPayload, err := AppendSequenceHeader(nil, seq)
	if err != nil {
		return nil, nil, nil, err
	}
	data := AppendOBU(nil, OBUHeader{Type: OBUTemporalDelimiter}, nil)
	data = AppendOBU(data, OBUHeader{Type: OBUSequenceHeader}, seqPayload)
	data = AppendOBU(data, OBUHeader{Type: OBUFrame}, payload)
	tu, err := apply(data)
	if err != nil {
		return nil, nil, nil, err
	}
	units, out = append(units, data), append(out, f.output())
	parsedKey := tu.Frames[0].Header
	one := int32(1 << warpedModelPrecBits)
	// Frame k after the key frame codes frames[ k ], or with
	// variedScaled or variedLater frames[ ( k + 1 ) / 2 ] in two frames,
	// the first not shown, whose OBU hidden holds until the shown one ends
	// their temporal unit. With variedLater the first has the order hint
	// k + 6, so that frame k + 1, shown, has the frames k, k - 2 and k - 4
	// after it among the seven before it.
	n := len(frames) - 1
	if mode != variedPlain {
		n *= 2
	}
	var hidden []byte
	for k := 1; k <= n; k++ {
		i, show := k, true
		if mode != variedPlain {
			i, show = (k+1)/2, k%2 == 0
		}
		h := *parsedKey
		h.OrderHint = uint32(k)
		if mode == variedLater && !show {
			h.OrderHint += 6
		}
		h.FrameType, h.ShowFrame, h.ShowableFrame, h.ErrorResilientMode = InterFrame, show, show, false
		h.ForceIntegerMV, h.AllowScreenContentTools = false, false
		h.PrimaryRefFrame, h.RefreshFrameFlags = primaryRefNone, uint8(1<<(k%7))
		// The frame before is in slot (k - 1) % 7, which ref_frame_idx
		// names first, or with variedLater in a random place, and is the
		// primary reference frame.
		order := [refsPerFrame]int{0, 1, 2, 3, 4, 5, 6}
		if mode == variedLater {
			r.Shuffle(len(order), func(a, b int) { order[a], order[b] = order[b], order[a] })
		}
		for j := range h.RefFrameIdx {
			h.RefFrameIdx[j] = uint8((k - 1 + order[j]) % 7)
			if k > 1 && order[j] == 0 {
				h.PrimaryRefFrame = uint8(j)
			}
		}
		h.UseRefFrameMVs = r.IntN(4) > 0
		h.ReferenceSelect = r.IntN(4) > 0
		h.SkipModePresent = h.ReferenceSelect && r.IntN(3) > 0
		h.InterpolationFilter, h.TxMode = Switchable, TxModeSelect
		h.IsMotionModeSwitchable = r.IntN(4) > 0
		h.AllowWarpedMotion = h.IsMotionModeSwitchable && r.IntN(2) == 0
		h.Segmentation = SegmentationParams{}
		switch (k - 1) % 7 {
		case 0:
			h.AllowHighPrecisionMV = true
			h.LoopFilter.DeltaUpdate = true
			for j := range h.LoopFilter.RefDeltas {
				h.LoopFilter.RefDeltas[j] = int8(r.IntN(21) - 10)
			}
			h.LoopFilter.ModeDeltas = [2]int8{int8(r.IntN(21) - 10), int8(r.IntN(21) - 10)}
		case 1:
			h.InterpolationFilter = InterpolationFilter(r.IntN(4))
			h.GmType[lastFrame], h.GmParams[lastFrame] = Translation, [6]int32{int32(r.IntN(33)-16) << 13, int32(r.IntN(33)-16) << 13, one, 0, 0, one}
			h.GmType[goldenFrame], h.GmParams[goldenFrame] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
			h.GmType[altrefFrame], h.GmParams[altrefFrame] = Affine, [6]int32{-9 << 10, 4 << 10, one - 2*30, 2 * 7, 2 * 3, one + 2*11}
		case 2:
			s := &h.Segmentation
			s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
			s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, -255
			s.FeatureEnabled[2][segLvlRefFrame], s.FeatureData[2][segLvlRefFrame] = true, int16(lastFrame+r.IntN(refsPerFrame))
			s.FeatureEnabled[3][segLvlSkip] = true
			s.FeatureEnabled[4][segLvlGlobalMV] = true
			s.FeatureEnabled[5][segLvlRefFrame] = true
			s.FeatureEnabled[6][segLvlAltLFYV], s.FeatureData[6][segLvlAltLFYV] = true, int16(r.IntN(2*maxLoopFilter+1)-maxLoopFilter)
		case 3:
			h.Segmentation = SegmentationParams{Enabled: true, UpdateMap: true, TemporalUpdate: true}
			h.IsMotionModeSwitchable = true
		case 4:
			h.Segmentation = SegmentationParams{Enabled: true}
			h.AllowScreenContentTools, h.ForceIntegerMV = true, true
			// Global motion that force_integer_mv keeps from warping, so
			// that blocks of GLOBALMV and GLOBAL_GLOBALMV take the motion
			// vectors it gives the centre of the block.
			h.GmType[last2Frame], h.GmParams[last2Frame] = RotZoom, [6]int32{5 << 10, -3 << 10, one - 2*15, 2 * 6, -2 * 6, one - 2*15}
			h.GmType[bwdrefFrame], h.GmParams[bwdrefFrame] = Translation, [6]int32{int32(r.IntN(33)-16) << 13, int32(r.IntN(33)-16) << 13, one, 0, 0, one}
			h.GmType[altrefFrame], h.GmParams[altrefFrame] = Affine, [6]int32{-9 << 10, 4 << 10, one - 2*30, 2 * 7, 2 * 3, one + 2*11}
		case 5:
			// The segment ids that the frame before kept from its own.
			h.Segmentation = SegmentationParams{Enabled: true, UpdateMap: true, TemporalUpdate: true}
			h.InterpolationFilter = InterpolationFilter(r.IntN(4))
		case 6:
			h.AllowScreenContentTools, h.AllowHighPrecisionMV = true, r.IntN(2) == 0
			s := &h.Segmentation
			s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
			s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, 60
			s.FeatureEnabled[2][segLvlAltLFYV+1], s.FeatureData[2][segLvlAltLFYV+1] = true, 20
		}
		if mode == variedScaled {
			variedFrameSize(seq, &h, &refs, r, show)
		}
		// The writer takes what the segments derive as it stands.
		h.Segmentation.derive()
		h.deriveLossless()
		var w bitWriter
		check := refs
		h.write(&w, seq, OBUHeader{Type: OBUFrame}, &check)
		check = refs
		hdr, err := parseUncompressedHeader(&bitReader{data: w.buf}, seq, OBUHeader{Type: OBUFrame}, &check)
		if err != nil {
			return nil, nil, nil, err
		}
		in, err := d.inputs(hdr)
		if err != nil {
			return nil, nil, nil, err
		}
		tiles, f := writeTiles(seq, hdr, in, choose(i))
		w = bitWriter{}
		check = refs
		hdr.write(&w, seq, OBUHeader{Type: OBUFrame}, &check)
		w.byteAlignment()
		payload, err := AppendTileGroup(w.buf, hdr, 0, tiles, true)
		if err != nil {
			return nil, nil, nil, err
		}
		obu := AppendOBU(nil, OBUHeader{Type: OBUFrame}, payload)
		data := AppendOBU(nil, OBUHeader{Type: OBUTemporalDelimiter}, nil)
		if _, err := apply(slices.Concat(data, obu)); err != nil {
			return nil, nil, nil, err
		}
		if !show {
			hidden = obu
			continue
		}
		units, out = append(units, slices.Concat(data, hidden, obu)), append(out, f.output())
		hidden = nil
	}
	return seq, units, out, nil
}

// variedFrameSize sets the size of the inter frame h, whose reference
// frames refs holds, at random as EncodeVariedScaledInter describes it,
// the sequence's maximum if show is set, with frame_size_override_flag,
// and its tiles for that size as the key frame of encodeVariedInter has
// them. A size of which a reference frame would be more than twice as
// large as FrameWidth or FrameHeight is drawn again, and so is superres
// that narrows the frame to a FrameWidth below 16, which dav1d, unlike
// the specification, raises to Min( 16, UpscaledWidth ) (see
// parseSuperres).
func variedFrameSize(seq *SequenceHeader, h *FrameHeader, refs *refState, r *rand.Rand, show bool) {
	maxW, maxH := seq.MaxFrameWidth, seq.MaxFrameHeight
	for {
		h.UpscaledWidth, h.FrameHeight = maxW, maxH
		if !show {
			h.UpscaledWidth, h.FrameHeight = maxW-r.IntN(maxW/2+1), maxH-r.IntN(maxH/2+1)
		}
		h.SuperresDenom = superresNum
		if r.IntN(3) == 0 {
			h.SuperresDenom = superresDenomMin + r.IntN(2*superresNum-superresDenomMin+1)
		}
		h.UseSuperres = h.SuperresDenom != superresNum
		h.FrameWidth = (h.UpscaledWidth*superresNum + h.SuperresDenom/2) / h.SuperresDenom
		ok := superresWidths(&seq.ColorConfig, h) && (!h.UseSuperres || h.FrameWidth >= 16)
		for _, idx := range h.RefFrameIdx {
			ref := refs.slots[idx].hdr
			ok = ok && 2*h.FrameWidth >= ref.UpscaledWidth && 2*h.FrameHeight >= ref.FrameHeight
		}
		if ok {
			break
		}
	}
	h.FrameSizeOverride = true
	h.RenderWidth, h.RenderHeight = h.UpscaledWidth, h.FrameHeight
	h.MiCols, h.MiRows = 2*((h.FrameWidth+7)>>3), 2*((h.FrameHeight+7)>>3)
	h.uniformTiles(seq, 1, 1)
	h.TileInfo.TileSizeBytes = 0
	if h.TileInfo.NumTiles() > 1 {
		h.TileInfo.TileSizeBytes = 4
	}
}

// writeTiles writes the tiles of the frame hdr of seq with the tile
// syntax in the writing direction, the choices made by choose, against
// what in gives of the frames before it, and returns them with the
// state of the frame once the decode frame wrapup process has filtered
// it.
func writeTiles(seq *SequenceHeader, hdr *FrameHeader, in *frameInputs, choose blockChooser) ([][]byte, *frameState) {
	f := newFrameState(seq, hdr)
	f.frameInputs = *in
	ti := &hdr.TileInfo
	var tiles [][]byte
	for row := range ti.TileRows {
		for col := range ti.TileCols {
			cdf := newDefaultCDFs(hdr.Quantization.BaseQIdx)
			if in.cdf != nil {
				*cdf = *in.cdf
			}
			t := newTileCoderCDFs(f, row, col, cdf)
			t.enc, t.choose = &symbolEncoder{}, choose
			t.enc.init(hdr.DisableCDFUpdate)
			t.tile()
			tiles = append(tiles, t.enc.finish())
		}
	}
	f.wrapUp()
	return tiles, f
}

// variedInterChooser is variedChooser extended to the blocks of inter
// frames, as EncodeVariedInter describes them.
type variedInterChooser struct{ variedChooser }

func (c *variedInterChooser) modes(t *tileCoder) {
	h, b, r := t.f.hdr, &t.b, c.r
	c.variedChooser.modes(t)
	if h.frameIsIntra() {
		return
	}
	if s := &h.Segmentation; s.Enabled {
		id := b.segmentID
		b.segIDPredicted = false
		switch {
		case !s.UpdateMap:
			id = t.predictedSegmentID()
		case !s.SegIDPreSkip && b.skip:
			id, _ = t.segmentPred()
		case s.TemporalUpdate && r.IntN(2) == 0:
			b.segIDPredicted, id = true, t.predictedSegmentID()
		}
		t.setSegment(id)
		if s.SegIDPreSkip && h.segFeatureActive(id, segLvlSkip) {
			b.skip = true
		}
	}
	seg := b.segmentID
	switch {
	case h.segFeatureActive(seg, segLvlRefFrame):
		b.isInter = h.Segmentation.FeatureData[seg][segLvlRefFrame] != intraFrame
	case h.segFeatureActive(seg, segLvlGlobalMV):
		b.isInter = true
	default:
		b.isInter = r.IntN(4) > 0
	}
	if !b.isInter {
		if b.uvMode == uvCflPred && !t.cflAllowed() {
			b.uvMode = dcPred
		}
		t.setSegment(seg)
		c.txSizeModes(t)
		return
	}
	b.paletteSizeY, b.paletteSizeUV, b.useFilterIntra = 0, 0, false
	switch {
	case r.IntN(4) == 0 && variedSkipMode(t):
		c.interTxSize(t)
		return
	case r.IntN(2) == 0 && c.compound(t):
		for dir := range b.interpFilter {
			b.interpFilter[dir] = InterpolationFilter(r.IntN(interpFilters))
		}
		c.interTxSize(t)
		return
	}
	forced := h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlGlobalMV)
	switch {
	case h.segFeatureActive(seg, segLvlRefFrame):
		b.refFrame[0] = int8(h.Segmentation.FeatureData[seg][segLvlRefFrame])
	case forced:
		b.refFrame[0] = lastFrame
	default:
		b.refFrame[0] = int8(lastFrame + r.IntN(refsPerFrame))
	}
	t.findMVStack()
	s := &t.stack
	b.yMode = nearestMV + predMode(r.IntN(4))
	if forced {
		b.yMode = globalMV
	}
	b.refMvIdx = 0
	switch b.yMode {
	case newMV:
		b.refMvIdx = r.IntN(min(2, max(0, s.n-1)) + 1)
	case nearMV:
		b.refMvIdx = 1 + r.IntN(min(3, max(1, s.n-1)))
	}
	b.mv[0] = t.interPredMV(0)
	if b.yMode == newMV {
		b.mv[0] = c.mvDiff(t, b.mv[0])
	}
	variedInterIntra(r, t)
	variedMotionMode(r, t)
	for dir := range b.interpFilter {
		b.interpFilter[dir] = InterpolationFilter(r.IntN(interpFilters))
	}
	c.interTxSize(t)
}

// mvDiff returns pred plus a random difference in units of the motion
// vector precision of the frame, one component of it perhaps zero, that
// keeps the motion vector inside the range that is_mv_valid() allows.
// One difference in four is of up to 1024 units, so that the motion
// vectors that a frame saves move the positions that the projection
// process projects them to, and some are too large to be saved, and the
// others of up to 64.
func (c *variedInterChooser) mvDiff(t *tileCoder, pred motionVector) motionVector {
	h, r := t.f.hdr, c.r
	unit := int32(1)
	switch {
	case h.ForceIntegerMV:
		unit = 8
	case !h.AllowHighPrecisionMV:
		unit = 2
	}
	span := int32(64)
	if r.IntN(4) == 0 {
		span = 1024
	}
	for {
		mv := pred
		for i := range mv {
			if r.IntN(3) > 0 {
				mv[i] += unit * (r.Int32N(2*span+1) - span)
			}
		}
		if max(mv[0], -mv[0]) < 1<<14 && max(mv[1], -mv[1]) < 1<<14 {
			return mv
		}
	}
}

// variedCompoundPairs are the pairs of reference frames that
// read_ref_frames() can code for a compound block: the four of
// comp_ref_type UNIDIR_COMP_REFERENCE, then each of LAST_FRAME to
// GOLDEN_FRAME with each of BWDREF_FRAME to ALTREF_FRAME.
var variedCompoundPairs = func() [][2]int8 {
	pairs := [][2]int8{{lastFrame, last2Frame}, {lastFrame, last3Frame}, {lastFrame, goldenFrame}, {bwdrefFrame, altrefFrame}}
	for ref0 := int8(lastFrame); ref0 <= goldenFrame; ref0++ {
		for ref1 := int8(bwdrefFrame); ref1 <= altrefFrame; ref1++ {
			pairs = append(pairs, [2]int8{ref0, ref1})
		}
	}
	return pairs
}()

// variedSkipMode gives the current block, an inter block whose segment
// is chosen, skip mode if the frame and the segment that read_skip_mode()
// reads allow it, and reports whether it did: the block is skipped, of
// the segment that read_segment_id() predicts if its segment follows
// skip, and takes the reference frames of SkipModeFrame, the mode
// NEAREST_NEARESTMV and its motion vectors, and COMPOUND_AVERAGE.
func variedSkipMode(t *tileCoder) bool {
	h, b := t.f.hdr, &t.b
	s := &h.Segmentation
	preSeg := 0
	if s.Enabled && (!s.UpdateMap || s.SegIDPreSkip) {
		preSeg = b.segmentID
	}
	if !h.SkipModePresent || blockWidth(b.miSize) < 8 || blockHeight(b.miSize) < 8 ||
		h.segFeatureActive(preSeg, segLvlSkip) || h.segFeatureActive(preSeg, segLvlRefFrame) || h.segFeatureActive(preSeg, segLvlGlobalMV) {
		return false
	}
	b.skipMode, b.skip, b.isInter = true, true, true
	if s.Enabled && s.UpdateMap && !s.SegIDPreSkip {
		id, _ := t.segmentPred()
		b.segIDPredicted = false
		t.setSegment(id)
	}
	if !t.deltasCoded() {
		b.deltaQ, b.deltaLF = 0, [frameLFCount]int{}
	}
	b.refFrame = [2]int8{int8(h.SkipModeFrame[0]), int8(h.SkipModeFrame[1])}
	t.findMVStack()
	b.yMode, b.refMvIdx, b.compoundType = nearestNearestMV, 0, compoundAverage
	b.mv = [2]motionVector{t.interPredMV(0), t.interPredMV(1)}
	return true
}

// compound gives the current block, an inter block, compound prediction
// if the frame and its segment allow it, and reports whether it did: a
// random pair of reference frames, mode, entry of the motion vector
// stack and differences for the lists of NEWMV, and a compound_type of
// variedCompoundType.
func (c *variedInterChooser) compound(t *tileCoder) bool {
	h, b, r := t.f.hdr, &t.b, c.r
	seg := b.segmentID
	if !h.ReferenceSelect || min(numW4[b.miSize], numH4[b.miSize]) < 2 ||
		h.segFeatureActive(seg, segLvlRefFrame) || h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlGlobalMV) {
		return false
	}
	b.refFrame = variedCompoundPairs[r.IntN(len(variedCompoundPairs))]
	t.findMVStack()
	s := &t.stack
	b.yMode = nearestNearestMV + predMode(r.IntN(compoundModes))
	b.refMvIdx = 0
	switch {
	case b.yMode == newNewMV:
		b.refMvIdx = r.IntN(min(2, max(0, s.n-1)) + 1)
	case hasNearMV(b.yMode):
		b.refMvIdx = 1 + r.IntN(min(3, max(1, s.n-1)))
	}
	for list := range b.mv {
		b.mv[list] = t.interPredMV(list)
		if listMode(b.yMode, list) == newMV {
			b.mv[list] = c.mvDiff(t, b.mv[list])
		}
	}
	variedCompoundType(r, t)
	return true
}

// variedCompoundType gives the current block, a compound block, a
// random compound_type among those that the sequence enables:
// COMPOUND_AVERAGE, COMPOUND_DISTANCE with enable_jnt_comp, and with
// enable_masked_compound COMPOUND_DIFFWTD with a random mask_type and,
// for a size that Wedge_Bits gives wedges, COMPOUND_WEDGE with a random
// wedge_index and wedge_sign.
func variedCompoundType(r *rand.Rand, t *tileCoder) {
	seq, b := t.f.seq, &t.b
	types := []compoundType{compoundAverage}
	if seq.EnableJntComp {
		types = append(types, compoundDistance)
	}
	if seq.EnableMaskedCompound {
		types = append(types, compoundDiffWtd)
		if wedgeBits[b.miSize] > 0 {
			types = append(types, compoundWedge)
		}
	}
	b.compoundType = types[r.IntN(len(types))]
	b.wedgeIndex, b.wedgeSign, b.maskType = r.IntN(wedgeTypes), r.IntN(2), r.IntN(2)
}

// variedInterIntra gives the current block, an inter block that
// predicts from one reference frame without skip mode, inter-intra
// prediction one time in three where the sequence enables it and the
// block is from 8 × 8 to 32 × 32 samples, with a random interintra_mode,
// and a random wedge_index for wedge_interintra one time in two.
func variedInterIntra(r *rand.Rand, t *tileCoder) {
	b := &t.b
	if !t.f.seq.EnableInterintraCompound || b.miSize < block8x8 || b.miSize > block32x32 || r.IntN(3) > 0 {
		return
	}
	b.interintra, b.interintraMode = true, interIntraMode(r.IntN(interIntraModes))
	b.wedgeInterintra, b.wedgeIndex = r.IntN(2) == 0, r.IntN(wedgeTypes)
}

// variedMotionMode gives the current block, an inter block that
// predicts from one reference frame without skip mode, whose mode,
// motion vector and inter-intra prediction are chosen, a motion_mode
// other than SIMPLE one time in two where read_motion_mode() codes it:
// OBMC, or LOCALWARP half the time where it codes motion_mode.
func variedMotionMode(r *rand.Rand, t *tileCoder) {
	b := &t.b
	if r.IntN(2) > 0 {
		return
	}
	// The RefFrame[ 1 ] that read_ref_frames() and
	// read_interintra_mode() set.
	b.refFrame[1] = noneFrame
	if b.interintra {
		b.refFrame[1] = intraFrame
	}
	if !t.readsMotionMode() {
		return
	}
	b.motionMode = motionOBMC
	t.findWarpSamples()
	if t.allowsLocalWarp() && r.IntN(2) == 0 {
		b.motionMode = motionLocalWarp
	}
}

// interTxSize gives the current block, an inter block, the transform
// sizes that read_block_tx_size() codes for it: a random tree where the
// frame has TX_MODE_SELECT and the block is larger than 4 × 4, neither
// skipped nor lossless, and otherwise the largest size it allows.
func (c *variedInterChooser) interTxSize(t *tileCoder) {
	h, b := t.f.hdr, &t.b
	b.txSize = maxTxSizeRect[b.miSize]
	if b.lossless {
		b.txSize = tx4x4
	}
	if h.TxMode != TxModeSelect || b.lossless || b.miSize == block4x4 || b.skip {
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
