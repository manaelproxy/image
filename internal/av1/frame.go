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
	"reflect"
	"slices"
)

// FrameType is frame_type, Section 6.8.2.
type FrameType uint8

// The frame types of Section 6.8.2.
const (
	KeyFrame       FrameType = 0
	InterFrame     FrameType = 1
	IntraOnlyFrame FrameType = 2
	SwitchFrame    FrameType = 3
)

// InterpolationFilter is interpolation_filter, Section 6.8.9.
type InterpolationFilter uint8

// The values of interpolation_filter.
const (
	EightTap       InterpolationFilter = 0
	EightTapSmooth InterpolationFilter = 1
	EightTapSharp  InterpolationFilter = 2
	Bilinear       InterpolationFilter = 3
	Switchable     InterpolationFilter = 4
)

// GlobalMotionType is GmType, the type of the global motion of a
// reference frame, Section 6.8.17.
type GlobalMotionType uint8

// The values of GmType.
const (
	Identity    GlobalMotionType = 0
	Translation GlobalMotionType = 1
	RotZoom     GlobalMotionType = 2
	Affine      GlobalMotionType = 3
)

// TxMode is TxMode, Section 6.8.21.
type TxMode uint8

// The values of TxMode.
const (
	Only4x4       TxMode = 0
	TxModeLargest TxMode = 1
	TxModeSelect  TxMode = 2
)

// RestorationType is FrameRestorationType, Section 6.10.15, whose
// values are in a different order from those of lr_type.
type RestorationType uint8

// The values of FrameRestorationType.
const (
	RestoreNone       RestorationType = 0
	RestoreWiener     RestorationType = 1
	RestoreSgrproj    RestorationType = 2
	RestoreSwitchable RestorationType = 3
)

// remapLrType is Remap_Lr_Type of Section 5.9.20, from lr_type to
// FrameRestorationType.
var remapLrType = [4]RestorationType{RestoreNone, RestoreSwitchable, RestoreWiener, RestoreSgrproj}

// FrameHeader is frame_header_obu(), Section 5.9, as uncompressed_header()
// reads it. Fields hold the syntax elements with their offsets added
// back, and the variables that the syntax derives from them that later
// stages use.
//
// An inter or a switch frame reads the state of the reference frames,
// which the decoder of a stream keeps from frame to frame: their order
// hints, sizes, frame ids, global motion parameters, loop filter deltas,
// segmentation parameters and film grain parameters. ParseFrameHeader
// and ParseTemporalUnit, which parse a header without that state, return
// an UnsupportedError for those frames, and leave the frame that
// show_existing_frame shows, and the film grain parameters it loads, to
// their caller.
type FrameHeader struct {
	// ShowExistingFrame is show_existing_frame. With it, only
	// FrameToShowMapIdx and the two fields after it are read. Parsed
	// with the state of the reference frames, FrameType is that of the
	// frame shown, RefreshFrameFlags is 0xff for a key frame, which the
	// reference frame loading process loads, and FilmGrain holds what
	// load_grain_params() loads, grain_seed included.
	ShowExistingFrame bool
	FrameToShowMapIdx uint8
	// FramePresentationTime is temporal_point_info() (Section 5.9.31),
	// read when the sequence header has a decoder model without
	// equal_picture_interval.
	FramePresentationTime uint32
	// DisplayFrameID is display_frame_id, read with frame id numbers.
	DisplayFrameID uint32

	FrameType          FrameType
	ShowFrame          bool
	ShowableFrame      bool
	ErrorResilientMode bool
	DisableCDFUpdate   bool
	// AllowScreenContentTools is allow_screen_content_tools, and
	// ForceIntegerMV is force_integer_mv, which an intra frame sets.
	AllowScreenContentTools bool
	ForceIntegerMV          bool
	CurrentFrameID          uint32
	// FrameSizeOverride is frame_size_override_flag, which a switch
	// frame sets.
	FrameSizeOverride bool
	OrderHint         uint32
	// PrimaryRefFrame is primary_ref_frame, PRIMARY_REF_NONE (7) for an
	// intra frame or an error resilient one.
	PrimaryRefFrame uint8
	// BufferRemovalTimePresent is buffer_removal_time_present_flag, and
	// BufferRemovalTime has buffer_removal_time for each operating point
	// for which it is coded, and zero for the others.
	BufferRemovalTimePresent bool
	BufferRemovalTime        [32]uint32
	RefreshFrameFlags        uint8
	// RefOrderHintPresent reports that ref_order_hint[] is coded, as for
	// an error resilient frame that does not refresh every reference
	// frame with order hints enabled.
	RefOrderHintPresent bool
	RefOrderHint        [numRefFrames]uint32

	// UpscaledWidth is the coded frame width, and FrameWidth the width
	// that superres scales it down to (Section 5.9.8).
	UpscaledWidth int
	FrameWidth    int
	FrameHeight   int
	UseSuperres   bool
	SuperresDenom int // SUPERRES_NUM (8) without superres, 9 to 16 with it.
	RenderWidth   int
	RenderHeight  int
	MiCols        int
	MiRows        int
	AllowIntraBC  bool

	// The fields from FrameRefsShortSignaling to RefFrameSignBias are
	// read for an inter or a switch frame only, and are zero for an
	// intra frame. The frame size of such a frame is that of one of its
	// reference frames if frame_size_with_refs() (Section 5.9.7) finds
	// it there, and coded otherwise.
	//
	// RefFrameIdx is ref_frame_idx, the slot of each reference frame
	// from LAST_FRAME to ALTREF_FRAME. With FrameRefsShortSignaling, it
	// is coded as LastFrameIdx and GoldFrameIdx, last_frame_idx and
	// gold_frame_idx, from which the set frame refs process of Section
	// 7.8 computes the rest.
	FrameRefsShortSignaling bool
	LastFrameIdx            uint8
	GoldFrameIdx            uint8
	RefFrameIdx             [refsPerFrame]uint8
	AllowHighPrecisionMV    bool
	InterpolationFilter     InterpolationFilter
	IsMotionModeSwitchable  bool
	UseRefFrameMVs          bool
	// OrderHints and RefFrameSignBias are indexed by reference frame,
	// from INTRA_FRAME, which is unused, to ALTREF_FRAME.
	OrderHints       [totalRefsPerFrame]uint32
	RefFrameSignBias [totalRefsPerFrame]bool

	DisableFrameEndUpdateCDF bool

	TileInfo     TileInfo
	Quantization QuantizationParams
	Segmentation SegmentationParams
	// DeltaQ and DeltaLF are delta_q_params() and delta_lf_params(),
	// Sections 5.9.17 and 5.9.18.
	DeltaQPresent  bool
	DeltaQRes      uint8 // delta_q_res, the base 2 logarithm of the step.
	DeltaLFPresent bool
	DeltaLFRes     uint8
	DeltaLFMulti   bool

	// CodedLossless, AllLossless and LosslessArray are derived after
	// delta_lf_params(), Section 5.9.2; SegQMLevel only with
	// using_qmatrix.
	CodedLossless bool
	AllLossless   bool
	LosslessArray [maxSegments]bool
	SegQMLevel    [3][maxSegments]uint8

	LoopFilter      LoopFilterParams
	CDEF            CDEFParams
	LoopRestoration LoopRestorationParams
	TxMode          TxMode
	// ReferenceSelect is reference_select (Section 5.9.23), and
	// SkipModePresent is skip_mode_present (Section 5.9.22), with the
	// reference frames of skip mode in SkipModeFrame. AllowWarpedMotion
	// is allow_warped_motion.
	ReferenceSelect   bool
	SkipModePresent   bool
	SkipModeFrame     [2]uint8
	AllowWarpedMotion bool
	ReducedTxSet      bool
	// GmType and GmParams are the global motion of each reference
	// frame of an inter or a switch frame, indexed from INTRA_FRAME,
	// which is unused, to ALTREF_FRAME, as global_motion_params() reads
	// them (Section 5.9.24). An intra frame leaves them zero: its global
	// motion is IDENTITY for every reference, with the parameters of an
	// identity, which identityGm holds.
	GmType   [totalRefsPerFrame]GlobalMotionType
	GmParams [totalRefsPerFrame][6]int32
	// FilmGrain is film_grain_params(), Section 5.9.30, the zero value
	// unless the sequence header sets film_grain_params_present and the
	// frame is shown or showable.
	FilmGrain FilmGrainParams
}

// TileInfo is tile_info(), Section 5.9.15.
type TileInfo struct {
	UniformSpacing bool // uniform_tile_spacing_flag
	// TileColsLog2 and TileRowsLog2 are as coded; with uniform spacing a
	// small frame can have fewer tiles than they ask for.
	TileColsLog2 int
	TileRowsLog2 int
	TileCols     int
	TileRows     int
	// MiColStarts and MiRowStarts have TileCols + 1 and TileRows + 1
	// entries, the last being MiCols and MiRows.
	MiColStarts         []int
	MiRowStarts         []int
	ContextUpdateTileID int
	// TileSizeBytes is tile_size_bytes_minus_1 + 1, 1 to 4, and zero
	// for a frame of one tile, which reads no tile size.
	TileSizeBytes int
}

// NumTiles is TileCols * TileRows.
func (t *TileInfo) NumTiles() int { return t.TileCols * t.TileRows }

// QuantizationParams is quantization_params(), Section 5.9.12.
type QuantizationParams struct {
	BaseQIdx  uint8
	DeltaQYDc int8
	DeltaQUDc int8
	DeltaQUAc int8
	DeltaQVDc int8
	DeltaQVAc int8
	// UsingQMatrix is using_qmatrix, and QMY, QMU and QMV are qm_y, qm_u
	// and qm_v, read only with it.
	UsingQMatrix bool
	QMY          uint8
	QMU          uint8
	QMV          uint8
}

// SegmentationParams is segmentation_params(), Section 5.9.14. A frame
// without a primary reference frame updates the map and the data
// whenever segmentation is enabled; one with it may keep the features
// of that frame, which load_previous() loads.
type SegmentationParams struct {
	Enabled        bool
	UpdateMap      bool
	TemporalUpdate bool
	UpdateData     bool
	FeatureEnabled [maxSegments][segLvlMax]bool
	// FeatureData holds the values clipped as Section 5.9.14 clips them.
	FeatureData     [maxSegments][segLvlMax]int16
	SegIDPreSkip    bool
	LastActiveSegID int
}

// LoopFilterParams is loop_filter_params(), Section 5.9.11. The deltas
// start from the values that setup_past_independence() sets (Section
// 6.8.2), as they do in every intra frame.
type LoopFilterParams struct {
	Level        [4]uint8
	Sharpness    uint8
	DeltaEnabled bool
	DeltaUpdate  bool
	RefDeltas    [totalRefsPerFrame]int8
	ModeDeltas   [2]int8
}

// defaultRefDeltas are the loop_filter_ref_deltas that
// setup_past_independence() sets, indexed by reference frame from
// INTRA_FRAME to ALTREF_FRAME.
var defaultRefDeltas = [totalRefsPerFrame]int8{1, 0, 0, 0, -1, 0, -1, -1}

// CDEFParams is cdef_params(), Section 5.9.19. The secondary strengths
// hold the values after 3 is mapped to 4.
type CDEFParams struct {
	Damping       int // CdefDamping, 3 to 6.
	Bits          int
	YPriStrength  [8]uint8
	YSecStrength  [8]uint8
	UVPriStrength [8]uint8
	UVSecStrength [8]uint8
}

// LoopRestorationParams is lr_params(), Section 5.9.20.
type LoopRestorationParams struct {
	Type   [3]RestorationType // FrameRestorationType
	UsesLr bool
	// Size is LoopRestorationSize, set only with UsesLr.
	Size [3]int
}

// ParseFrameHeader parses the payload of a frame header OBU with the
// OBU header h, which gives the layer of buffer_removal_time, including
// its trailing bits, for the sequence header seq.
//
// It parses without the state of the reference frames: an inter or
// switch frame is unsupported, and the fields of show_existing_frame
// that the frame shown gives are left zero. A payload that ends early,
// has no valid trailing bits, or breaks a requirement of Section 6.8
// that the header alone can be checked against is malformed.
func ParseFrameHeader(seq *SequenceHeader, h OBUHeader, payload []byte) (*FrameHeader, error) {
	r := &bitReader{data: payload}
	f, err := parseUncompressedHeader(r, seq, h, nil)
	if err != nil {
		return nil, err
	}
	if !r.trailingBits() {
		return nil, FormatError("invalid trailing bits after frame header")
	}
	return f, nil
}

// parseUncompressedHeader reads uncompressed_header(), Section 5.9.2,
// with the state of the reference frames refs, or without it if refs is
// nil. It updates RefValid and PrevFrameID in refs as the syntax does,
// and checks the requirements of Section 6.8 that involve the reference
// frames; saving the frame into refs is left to the caller.
func parseUncompressedHeader(r *bitReader, seq *SequenceHeader, h OBUHeader, refs *refState) (*FrameHeader, error) {
	f := &FrameHeader{}
	if err := f.parse(r, seq, h, refs); err != nil {
		if r.overrun {
			return nil, FormatError("frame header longer than its OBU")
		}
		return nil, err
	}
	if r.overrun {
		return nil, FormatError("frame header longer than its OBU")
	}
	return f, nil
}

// frameIsIntra is FrameIsIntra, Section 5.9.2.
func (f *FrameHeader) frameIsIntra() bool {
	return f.FrameType == KeyFrame || f.FrameType == IntraOnlyFrame
}

// parse reads uncompressed_header() into f, with the state of the
// reference frames refs if it is not nil. An error it returns after the
// reader has overrun is reported as the overrun instead.
func (f *FrameHeader) parse(r *bitReader, seq *SequenceHeader, h OBUHeader, refs *refState) error {
	idLen := 0
	if seq.FrameIDNumbersPresent {
		idLen = seq.AdditionalFrameIDLength + seq.DeltaFrameIDLength
	}
	decoderModelTiming := seq.DecoderModelInfoPresent && !seq.TimingInfo.EqualPictureInterval
	if seq.ReducedStillPictureHeader {
		// The syntax leaves error_resilient_mode unset, and nothing in
		// an intra frame depends on it; it is set as for any other key
		// frame that is shown.
		f.FrameType = KeyFrame
		f.ShowFrame = true
		f.ErrorResilientMode = true
	} else {
		f.ShowExistingFrame = r.flag()
		if f.ShowExistingFrame {
			f.FrameToShowMapIdx = uint8(r.f(3))
			if decoderModelTiming {
				f.FramePresentationTime = r.f(seq.DecoderModelInfo.FramePresentationTimeLength)
			}
			if seq.FrameIDNumbersPresent {
				f.DisplayFrameID = r.f(idLen)
			}
			if refs != nil && !r.overrun {
				return refs.showExisting(seq, f)
			}
			return nil
		}
		f.FrameType = FrameType(r.f(2))
		if !f.frameIsIntra() && refs == nil {
			return UnsupportedError("inter frame without the state of the reference frames")
		}
		f.ShowFrame = r.flag()
		if f.ShowFrame && decoderModelTiming {
			f.FramePresentationTime = r.f(seq.DecoderModelInfo.FramePresentationTimeLength)
		}
		if f.ShowFrame {
			f.ShowableFrame = f.FrameType != KeyFrame
		} else {
			f.ShowableFrame = r.flag()
		}
		if f.FrameType == SwitchFrame || f.FrameType == KeyFrame && f.ShowFrame {
			f.ErrorResilientMode = true
		} else {
			f.ErrorResilientMode = r.flag()
		}
	}
	intra := f.frameIsIntra()
	if refs != nil && f.FrameType == KeyFrame && f.ShowFrame {
		for i := range refs.slots {
			refs.slots[i].valid, refs.slots[i].orderHint = false, 0
		}
	}
	f.DisableCDFUpdate = r.flag()
	if seq.SeqForceScreenContentTools == selectScreenContentTools {
		f.AllowScreenContentTools = r.flag()
	} else {
		f.AllowScreenContentTools = seq.SeqForceScreenContentTools != 0
	}
	if f.AllowScreenContentTools {
		if seq.SeqForceIntegerMV == selectIntegerMV {
			f.ForceIntegerMV = r.flag()
		} else {
			f.ForceIntegerMV = seq.SeqForceIntegerMV != 0
		}
	}
	if intra {
		f.ForceIntegerMV = true
	}
	if seq.FrameIDNumbersPresent {
		f.CurrentFrameID = r.f(idLen)
		if refs != nil {
			if err := refs.markRefFrames(seq, f); err != nil {
				return err
			}
		}
	}
	if f.FrameType == SwitchFrame {
		f.FrameSizeOverride = true
	} else if !seq.ReducedStillPictureHeader {
		f.FrameSizeOverride = r.flag()
	}
	f.OrderHint = r.f(seq.OrderHintBits)
	f.PrimaryRefFrame = primaryRefNone
	if !intra && !f.ErrorResilientMode {
		f.PrimaryRefFrame = uint8(r.f(3))
	}
	if seq.DecoderModelInfoPresent {
		f.BufferRemovalTimePresent = r.flag()
		if f.BufferRemovalTimePresent {
			for i, op := range seq.OperatingPoints[:min(len(seq.OperatingPoints), len(f.BufferRemovalTime))] {
				if op.DecoderModelPresent && (op.IDC == 0 || inLayers(op.IDC, h.TemporalID, h.SpatialID)) {
					f.BufferRemovalTime[i] = r.f(seq.DecoderModelInfo.BufferRemovalTimeLength)
				}
			}
		}
	}
	if f.FrameType == SwitchFrame || f.FrameType == KeyFrame && f.ShowFrame {
		f.RefreshFrameFlags = 0xff
	} else {
		f.RefreshFrameFlags = uint8(r.f(8))
		if f.FrameType == IntraOnlyFrame && f.RefreshFrameFlags == 0xff {
			return FormatError("intra-only frame refreshing every reference frame")
		}
	}
	if (!intra || f.RefreshFrameFlags != 0xff) && f.ErrorResilientMode && seq.EnableOrderHint {
		f.RefOrderHintPresent = true
		for i := range f.RefOrderHint {
			f.RefOrderHint[i] = r.f(seq.OrderHintBits)
			if refs != nil && f.RefOrderHint[i] != refs.slots[i].orderHint {
				refs.slots[i].valid = false
			}
		}
	}
	if intra {
		if err := f.parseFrameSize(r, seq); err != nil {
			return err
		}
		if f.AllowScreenContentTools && f.UpscaledWidth == f.FrameWidth {
			f.AllowIntraBC = r.flag()
		}
	} else if err := f.parseInterFrameRefs(r, seq, refs, idLen); err != nil {
		return err
	}
	if seq.ReducedStillPictureHeader || f.DisableCDFUpdate {
		f.DisableFrameEndUpdateCDF = true
	} else {
		f.DisableFrameEndUpdateCDF = r.flag()
	}
	// prev is the frame of the primary reference frame, from which
	// load_previous() loads the state that setup_past_independence()
	// sets otherwise.
	var prev *FrameHeader
	if f.PrimaryRefFrame != primaryRefNone {
		prev = refs.slots[f.RefFrameIdx[f.PrimaryRefFrame]].hdr
	}
	if err := f.TileInfo.parse(r, seq, f.MiCols, f.MiRows); err != nil {
		return err
	}
	f.Quantization.parse(r, &seq.ColorConfig)
	var prevSeg *SegmentationParams
	var prevLF *LoopFilterParams
	if prev != nil {
		prevSeg, prevLF = &prev.Segmentation, &prev.LoopFilter
	}
	f.Segmentation.parse(r, prevSeg)
	if f.Quantization.BaseQIdx > 0 {
		f.DeltaQPresent = r.flag()
	}
	if f.DeltaQPresent {
		f.DeltaQRes = uint8(r.f(2))
		if !f.AllowIntraBC {
			f.DeltaLFPresent = r.flag()
		}
		if f.DeltaLFPresent {
			f.DeltaLFRes = uint8(r.f(2))
			f.DeltaLFMulti = r.flag()
		}
	}
	f.deriveLossless()
	if f.CodedLossless && f.DeltaQPresent {
		return FormatError("delta_q_present in a coded lossless frame")
	}
	f.LoopFilter.parse(r, f.CodedLossless || f.AllowIntraBC, seq.ColorConfig.NumPlanes(), prevLF)
	f.CDEF.parse(r, f.CodedLossless || f.AllowIntraBC || !seq.EnableCDEF, seq.ColorConfig.NumPlanes())
	f.LoopRestoration.parse(r, f.AllLossless || f.AllowIntraBC || !seq.EnableRestoration, seq)
	switch {
	case f.CodedLossless:
		f.TxMode = Only4x4
	case r.flag(): // tx_mode_select
		f.TxMode = TxModeSelect
	default:
		f.TxMode = TxModeLargest
	}
	// frame_reference_mode(), skip_mode_params() and allow_warped_motion
	// read nothing in an intra frame, and global_motion_params() leaves
	// every reference at IDENTITY.
	if !intra {
		f.ReferenceSelect = r.flag()
		f.parseSkipModeParams(r, seq)
		if !f.ErrorResilientMode && seq.EnableWarpedMotion {
			f.AllowWarpedMotion = r.flag()
		}
	}
	f.ReducedTxSet = r.flag()
	if !intra {
		f.parseGlobalMotionParams(r, prev)
	}
	if seq.FilmGrainParamsPresent && (f.ShowFrame || f.ShowableFrame) {
		g := &f.FilmGrain
		if err := g.parse(r, &seq.ColorConfig, f.FrameType); err != nil {
			return err
		}
		if g.ApplyGrain && !g.UpdateGrain {
			if !slices.Contains(f.RefFrameIdx[:], g.RefIdx) {
				return FormatError("film_grain_params_ref_idx that is none of ref_frame_idx")
			}
			g.load(&refs.slots[g.RefIdx].hdr.FilmGrain)
		}
	}
	return nil
}

// parseInterFrameRefs reads the syntax of uncompressed_header() that
// only an inter or a switch frame codes, from frame_refs_short_signaling
// to the OrderHints and RefFrameSignBias that it derives (Section
// 5.9.2), against the reference frames refs. It checks the requirements
// of Section 6.8.2 on ref_frame_idx and expectedFrameId, and those of
// Section 6.8.6 on the size of the frame against that of each reference
// frame.
func (f *FrameHeader) parseInterFrameRefs(r *bitReader, seq *SequenceHeader, refs *refState, idLen int) error {
	if seq.EnableOrderHint {
		f.FrameRefsShortSignaling = r.flag()
	}
	if f.FrameRefsShortSignaling {
		f.LastFrameIdx = uint8(r.f(3))
		f.GoldFrameIdx = uint8(r.f(3))
		if err := f.setFrameRefs(seq, refs); err != nil {
			return err
		}
	}
	var expectedFrameID [refsPerFrame]uint32
	for i := range f.RefFrameIdx {
		if !f.FrameRefsShortSignaling {
			f.RefFrameIdx[i] = uint8(r.f(3))
		}
		if seq.FrameIDNumbersPresent {
			deltaFrameID := r.f(seq.DeltaFrameIDLength) + 1
			expectedFrameID[i] = (f.CurrentFrameID + 1<<idLen - deltaFrameID) % (1 << idLen)
		}
	}
	for i, idx := range f.RefFrameIdx {
		ref := &refs.slots[idx]
		switch {
		case !ref.valid:
			return FormatError("ref_frame_idx of a slot that holds no valid frame")
		case !sameFormat(ref.seq, seq):
			return FormatError("reference frame of another profile, bit depth, subsampling or colour space")
		case seq.FrameIDNumbersPresent && expectedFrameID[i] != ref.frameID:
			return FormatError("expectedFrameId that differs from RefFrameId")
		}
	}
	var err error
	if f.FrameSizeOverride && !f.ErrorResilientMode {
		err = f.parseFrameSizeWithRefs(r, seq, refs)
	} else {
		err = f.parseFrameSize(r, seq)
	}
	if err != nil {
		return err
	}
	for _, idx := range f.RefFrameIdx {
		ref := refs.slots[idx].hdr
		if 2*f.FrameWidth < ref.UpscaledWidth || 2*f.FrameHeight < ref.FrameHeight ||
			f.FrameWidth > 16*ref.UpscaledWidth || f.FrameHeight > 16*ref.FrameHeight {
			return FormatError("reference frame more than twice as large or 16 times as small as the frame")
		}
	}
	f.AllowHighPrecisionMV = !f.ForceIntegerMV && r.flag()
	if r.flag() { // is_filter_switchable
		f.InterpolationFilter = Switchable
	} else {
		f.InterpolationFilter = InterpolationFilter(r.f(2))
	}
	f.IsMotionModeSwitchable = r.flag()
	f.UseRefFrameMVs = !f.ErrorResilientMode && seq.EnableRefFrameMVs && r.flag()
	for i, idx := range f.RefFrameIdx {
		hint := refs.slots[idx].orderHint
		f.OrderHints[lastFrame+i] = hint
		f.RefFrameSignBias[lastFrame+i] = relativeDist(seq, hint, f.OrderHint) > 0
	}
	return nil
}

// sameFormat reports whether a reference frame decoded with the
// sequence header ref matches a frame of seq in profile, bit depth,
// chroma subsampling and colour space, as Section 6.8.2 requires of the
// reference frames of an inter frame. The colour space is taken to be
// the colour description and colour range of color_config().
func sameFormat(ref, seq *SequenceHeader) bool {
	a, b := &ref.ColorConfig, &seq.ColorConfig
	return ref.Profile == seq.Profile && a.BitDepth == b.BitDepth && a.MonoChrome == b.MonoChrome &&
		a.SubsamplingX == b.SubsamplingX && a.SubsamplingY == b.SubsamplingY &&
		a.ColorPrimaries == b.ColorPrimaries && a.TransferCharacteristics == b.TransferCharacteristics &&
		a.MatrixCoefficients == b.MatrixCoefficients && a.ColorRange == b.ColorRange
}

// relativeDist is get_relative_dist() of Section 5.9.3: the distance
// from the order hint b to a, sign extended from OrderHintBits.
func relativeDist(seq *SequenceHeader, a, b uint32) int {
	if !seq.EnableOrderHint {
		return 0
	}
	diff := int(a) - int(b)
	m := 1 << (seq.OrderHintBits - 1)
	return diff&(m-1) - diff&m
}

// setFrameRefs is the set frame refs process of Section 7.8, which
// computes RefFrameIdx from LastFrameIdx and GoldFrameIdx and the order
// hints of the reference frames refs. It checks the requirement that
// LAST_FRAME and GOLDEN_FRAME come before the frame.
func (f *FrameHeader) setFrameRefs(seq *SequenceHeader, refs *refState) error {
	var idx [refsPerFrame]int
	for i := range idx {
		idx[i] = -1
	}
	var used [numRefFrames]bool
	idx[0], used[f.LastFrameIdx] = int(f.LastFrameIdx), true
	idx[goldenFrame-lastFrame], used[f.GoldFrameIdx] = int(f.GoldFrameIdx), true
	curFrameHint := 1 << (seq.OrderHintBits - 1)
	var shiftedOrderHints [numRefFrames]int
	for i := range shiftedOrderHints {
		shiftedOrderHints[i] = curFrameHint + relativeDist(seq, refs.slots[i].orderHint, f.OrderHint)
	}
	if shiftedOrderHints[f.LastFrameIdx] >= curFrameHint || shiftedOrderHints[f.GoldFrameIdx] >= curFrameHint {
		return FormatError("last_frame_idx or gold_frame_idx of a frame that does not come before the frame")
	}
	// find is find_latest_backward(), find_earliest_backward() or
	// find_latest_forward(): the unused slot with the latest or the
	// earliest order hint after the frame, or the latest before it.
	find := func(backward, latest bool) int {
		ref, refHint := -1, 0
		for i, hint := range shiftedOrderHints {
			if used[i] || (hint >= curFrameHint) != backward {
				continue
			}
			if ref < 0 || latest && hint >= refHint || !latest && hint < refHint {
				ref, refHint = i, hint
			}
		}
		return ref
	}
	set := func(refFrame, ref int) {
		if ref >= 0 {
			idx[refFrame-lastFrame], used[ref] = ref, true
		}
	}
	set(altrefFrame, find(true, true))
	set(bwdrefFrame, find(true, false))
	set(altref2Frame, find(true, false))
	for _, refFrame := range [...]int{last2Frame, last3Frame, bwdrefFrame, altref2Frame, altrefFrame} {
		if idx[refFrame-lastFrame] < 0 {
			set(refFrame, find(false, true))
		}
	}
	ref, earliestOrderHint := -1, 0
	for i, hint := range shiftedOrderHints {
		if ref < 0 || hint < earliestOrderHint {
			ref, earliestOrderHint = i, hint
		}
	}
	for i, v := range idx {
		if v < 0 {
			v = ref
		}
		f.RefFrameIdx[i] = uint8(v)
	}
	return nil
}

// parseFrameSize reads frame_size() and render_size(), Sections 5.9.5
// and 5.9.6.
func (f *FrameHeader) parseFrameSize(r *bitReader, seq *SequenceHeader) error {
	if f.FrameSizeOverride {
		f.UpscaledWidth = int(r.f(seq.FrameWidthBits)) + 1
		f.FrameHeight = int(r.f(seq.FrameHeightBits)) + 1
		if f.UpscaledWidth > seq.MaxFrameWidth || f.FrameHeight > seq.MaxFrameHeight {
			return FormatError("frame size larger than the maximum of the sequence header")
		}
	} else {
		f.UpscaledWidth = seq.MaxFrameWidth
		f.FrameHeight = seq.MaxFrameHeight
	}
	if err := f.parseSuperres(r, seq); err != nil {
		return err
	}
	if r.flag() { // render_and_frame_size_different
		f.RenderWidth = int(r.f(16)) + 1
		f.RenderHeight = int(r.f(16)) + 1
	} else {
		f.RenderWidth = f.UpscaledWidth
		f.RenderHeight = f.FrameHeight
	}
	return nil
}

// parseFrameSizeWithRefs reads frame_size_with_refs(), Section 5.9.7,
// which takes the size of the frame from one of the reference frames
// refs, or reads it as parseFrameSize does.
func (f *FrameHeader) parseFrameSizeWithRefs(r *bitReader, seq *SequenceHeader, refs *refState) error {
	for _, idx := range f.RefFrameIdx {
		if r.flag() { // found_ref
			ref := refs.slots[idx].hdr
			f.UpscaledWidth, f.FrameHeight = ref.UpscaledWidth, ref.FrameHeight
			f.RenderWidth, f.RenderHeight = ref.RenderWidth, ref.RenderHeight
			return f.parseSuperres(r, seq)
		}
	}
	return f.parseFrameSize(r, seq)
}

// parseSuperres reads superres_params() and computes the sizes of
// compute_image_size(), Sections 5.9.8 and 5.9.9, from UpscaledWidth
// and FrameHeight, and checks the requirement of bitstream conformance
// of the upscaling process of Section 7.16 that superres widens every
// plane.
//
// FrameWidth is the value that superres_params() gives, even below 16.
// dav1d and libaom keep it at least Min( 16, UpscaledWidth ), as every
// level of Annex A but seq_level_idx 31 requires FrameWidth to be at
// least 16, and so decode a frame that superres narrows below 16, which
// only a sequence at that level can code, at another width.
func (f *FrameHeader) parseSuperres(r *bitReader, seq *SequenceHeader) error {
	f.SuperresDenom = superresNum
	if seq.EnableSuperres {
		f.UseSuperres = r.flag()
	}
	if f.UseSuperres {
		f.SuperresDenom = int(r.f(superresDenomBits)) + superresDenomMin
	}
	f.FrameWidth = (f.UpscaledWidth*superresNum + f.SuperresDenom/2) / f.SuperresDenom
	if !superresWidths(&seq.ColorConfig, f) {
		return FormatError("superres that does not widen every plane")
	}
	f.MiCols = 2 * ((f.FrameWidth + 7) >> 3)
	f.MiRows = 2 * ((f.FrameHeight + 7) >> 3)
	return nil
}

// parseSkipModeParams reads skip_mode_params(), Section 5.9.22, of an
// inter frame, once ReferenceSelect and OrderHints are read.
func (f *FrameHeader) parseSkipModeParams(r *bitReader, seq *SequenceHeader) {
	frames, ok := f.skipModeFrames(seq, f.OrderHints[lastFrame:])
	if ok {
		f.SkipModePresent = r.flag()
	}
	if f.SkipModePresent {
		f.SkipModeFrame = frames
	}
}

// skipModeFrames returns SkipModeFrame and skipModeAllowed of
// skip_mode_params() for an inter frame whose reference frames from
// LAST_FRAME on have the order hints hints: the nearest reference frames
// before and after the frame, or the two nearest before it.
func (f *FrameHeader) skipModeFrames(seq *SequenceHeader, hints []uint32) ([2]uint8, bool) {
	if !f.ReferenceSelect || !seq.EnableOrderHint {
		return [2]uint8{}, false
	}
	forwardIdx, backwardIdx := -1, -1
	var forwardHint, backwardHint uint32
	for i, refHint := range hints {
		if d := relativeDist(seq, refHint, f.OrderHint); d < 0 {
			if forwardIdx < 0 || relativeDist(seq, refHint, forwardHint) > 0 {
				forwardIdx, forwardHint = i, refHint
			}
		} else if d > 0 {
			if backwardIdx < 0 || relativeDist(seq, refHint, backwardHint) < 0 {
				backwardIdx, backwardHint = i, refHint
			}
		}
	}
	if forwardIdx < 0 {
		return [2]uint8{}, false
	}
	second := backwardIdx
	if second < 0 {
		var secondHint uint32
		for i, refHint := range hints {
			if relativeDist(seq, refHint, forwardHint) < 0 {
				if second < 0 || relativeDist(seq, refHint, secondHint) > 0 {
					second, secondHint = i, refHint
				}
			}
		}
		if second < 0 {
			return [2]uint8{}, false
		}
	}
	return [2]uint8{uint8(lastFrame + min(forwardIdx, second)), uint8(lastFrame + max(forwardIdx, second))}, true
}

// identityGm is the parameters of the identity global motion, which
// global_motion_params() and setup_past_independence() set (Sections
// 5.9.24 and 6.8.2).
var identityGm = [6]int32{0, 0, 1 << warpedModelPrecBits, 0, 0, 1 << warpedModelPrecBits}

// prevGmParams returns PrevGmParams[ref], which load_previous() takes
// from prev, the frame of the primary reference frame, or
// setup_past_independence() sets without one.
func prevGmParams(prev *FrameHeader, ref int) [6]int32 {
	if prev == nil || prev.frameIsIntra() {
		return identityGm
	}
	return prev.GmParams[ref]
}

// parseGlobalMotionParams reads global_motion_params(), Section 5.9.24,
// of an inter frame, against the parameters of prev.
func (f *FrameHeader) parseGlobalMotionParams(r *bitReader, prev *FrameHeader) {
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		typ := Identity
		if r.flag() { // is_global
			switch {
			case r.flag(): // is_rot_zoom
				typ = RotZoom
			case r.flag(): // is_translation
				typ = Translation
			default:
				typ = Affine
			}
		}
		f.GmType[ref] = typ
		p, prevParams := &f.GmParams[ref], prevGmParams(prev, ref)
		*p = identityGm
		if typ >= RotZoom {
			p[2] = f.readGlobalParam(r, typ, 2, prevParams[2])
			p[3] = f.readGlobalParam(r, typ, 3, prevParams[3])
			if typ == Affine {
				p[4] = f.readGlobalParam(r, typ, 4, prevParams[4])
				p[5] = f.readGlobalParam(r, typ, 5, prevParams[5])
			} else {
				p[4], p[5] = -p[3], p[2]
			}
		}
		if typ >= Translation {
			p[0] = f.readGlobalParam(r, typ, 0, prevParams[0])
			p[1] = f.readGlobalParam(r, typ, 1, prevParams[1])
		}
	}
}

// globalParamBits returns absBits and precBits of read_global_param()
// (Section 5.9.25) for the parameter idx of a global motion of type typ.
func (f *FrameHeader) globalParamBits(typ GlobalMotionType, idx int) (absBits, precBits int) {
	switch {
	case idx >= 2:
		return gmAbsAlphaBits, gmAlphaPrecBits
	case typ == Translation:
		hp := b2i(!f.AllowHighPrecisionMV)
		return gmAbsTransOnlyBits - hp, gmTransOnlyPrecBits - hp
	default:
		return gmAbsTransBits, gmTransPrecBits
	}
}

// readGlobalParam is read_global_param(), Section 5.9.25, which reads
// the parameter idx of a global motion of type typ against prev, its
// value in PrevGmParams.
func (f *FrameHeader) readGlobalParam(r *bitReader, typ GlobalMotionType, idx int, prev int32) int32 {
	absBits, precBits := f.globalParamBits(typ, idx)
	precDiff := warpedModelPrecBits - precBits
	round, sub := 0, 0
	if idx%3 == 2 {
		round, sub = 1<<warpedModelPrecBits, 1<<precBits
	}
	mx := 1 << absBits
	ref := int(prev>>precDiff) - sub
	return int32(decodeSignedSubexpWithRef(r, -mx, mx+1, ref)<<precDiff + round)
}

// decodeSignedSubexpWithRef is decode_signed_subexp_with_ref(), Section
// 5.9.26, which returns a value from low to high - 1.
func decodeSignedSubexpWithRef(r *bitReader, low, high, ref int) int {
	return decodeUnsignedSubexpWithRef(r, high-low, ref-low) + low
}

// decodeUnsignedSubexpWithRef is decode_unsigned_subexp_with_ref(),
// Section 5.9.27, which returns a value from 0 to mx - 1.
func decodeUnsignedSubexpWithRef(r *bitReader, mx, ref int) int {
	v := decodeSubexp(r, mx)
	if ref<<1 <= mx {
		return inverseRecenter(ref, v)
	}
	return mx - 1 - inverseRecenter(mx-1-ref, v)
}

// decodeSubexp is decode_subexp(), Section 5.9.28, for numSyms >= 1. Each
// subexp_more_bits that it reads raises mk, and it reads ns() once mk is
// within 3 × a of numSyms, so it ends however the bits are set.
func decodeSubexp(r *bitReader, numSyms int) int {
	i, mk, k := 0, 0, 3
	for {
		b2 := k
		if i > 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return int(r.ns(uint32(numSyms-mk))) + mk
		}
		if !r.flag() { // subexp_more_bits
			return int(r.f(b2)) + mk
		}
		i++
		mk += a
	}
}

// inverseRecenter is inverse_recenter(), Section 5.9.29.
func inverseRecenter(r, v int) int {
	switch {
	case v > 2*r:
		return v
	case v&1 != 0:
		return r - (v+1)>>1
	default:
		return r + v>>1
	}
}

// superblock returns sbCols, sbRows and sbShift of Section 5.9.15.
func superblock(seq *SequenceHeader, miCols, miRows int) (sbCols, sbRows, sbShift int) {
	if seq.Use128x128Superblock {
		return (miCols + 31) >> 5, (miRows + 31) >> 5, 5
	}
	return (miCols + 15) >> 4, (miRows + 15) >> 4, 4
}

// tileLimits returns the variables of tile_info() that bound the tile
// sizes, Section 5.9.15.
func tileLimits(sbCols, sbRows, sbShift int) (maxTileWidthSb, maxTileAreaSb, minLog2TileCols, maxLog2TileCols, maxLog2TileRows, minLog2Tiles int) {
	sbSize := sbShift + 2
	maxTileWidthSb = maxTileWidth >> sbSize
	maxTileAreaSb = maxTileArea >> (2 * sbSize)
	minLog2TileCols = tileLog2(maxTileWidthSb, sbCols)
	maxLog2TileCols = tileLog2(1, min(sbCols, maxTileCols))
	maxLog2TileRows = tileLog2(1, min(sbRows, maxTileRows))
	minLog2Tiles = max(minLog2TileCols, tileLog2(maxTileAreaSb, sbRows*sbCols))
	return
}

// parse reads tile_info(), Section 5.9.15, checking the requirements of
// Section 6.8.14.
func (t *TileInfo) parse(r *bitReader, seq *SequenceHeader, miCols, miRows int) error {
	sbCols, sbRows, sbShift := superblock(seq, miCols, miRows)
	maxTileWidthSb, maxTileAreaSb, minLog2TileCols, maxLog2TileCols, maxLog2TileRows, minLog2Tiles := tileLimits(sbCols, sbRows, sbShift)
	t.UniformSpacing = r.flag()
	if t.UniformSpacing {
		t.TileColsLog2 = minLog2TileCols
		for t.TileColsLog2 < maxLog2TileCols && r.flag() { // increment_tile_cols_log2
			t.TileColsLog2++
		}
		tileWidthSb := (sbCols + 1<<t.TileColsLog2 - 1) >> t.TileColsLog2
		t.MiColStarts = uniformStarts(sbCols, tileWidthSb, sbShift, miCols)
		t.TileCols = len(t.MiColStarts) - 1
		t.TileRowsLog2 = max(minLog2Tiles-t.TileColsLog2, 0)
		for t.TileRowsLog2 < maxLog2TileRows && r.flag() { // increment_tile_rows_log2
			t.TileRowsLog2++
		}
		tileHeightSb := (sbRows + 1<<t.TileRowsLog2 - 1) >> t.TileRowsLog2
		t.MiRowStarts = uniformStarts(sbRows, tileHeightSb, sbShift, miRows)
		t.TileRows = len(t.MiRowStarts) - 1
		if tileWidthSb*tileHeightSb > maxTileAreaSb {
			return FormatError("tile larger than MAX_TILE_AREA")
		}
	} else {
		widestTileSb := 0
		t.MiColStarts = make([]int, 0, 8)
		for startSb := 0; startSb < sbCols; {
			if len(t.MiColStarts) == maxTileCols || r.overrun {
				return FormatError("more than MAX_TILE_COLS tile columns")
			}
			t.MiColStarts = append(t.MiColStarts, startSb<<sbShift)
			sizeSb := int(r.ns(uint32(min(sbCols-startSb, maxTileWidthSb)))) + 1
			widestTileSb = max(sizeSb, widestTileSb)
			startSb += sizeSb
		}
		t.MiColStarts = append(t.MiColStarts, miCols)
		t.TileCols = len(t.MiColStarts) - 1
		t.TileColsLog2 = tileLog2(1, t.TileCols)
		if minLog2Tiles > 0 {
			maxTileAreaSb = (sbRows * sbCols) >> (minLog2Tiles + 1)
		} else {
			maxTileAreaSb = sbRows * sbCols
		}
		maxTileHeightSb := max(maxTileAreaSb/widestTileSb, 1)
		t.MiRowStarts = make([]int, 0, 8)
		for startSb := 0; startSb < sbRows; {
			if len(t.MiRowStarts) == maxTileRows || r.overrun {
				return FormatError("more than MAX_TILE_ROWS tile rows")
			}
			t.MiRowStarts = append(t.MiRowStarts, startSb<<sbShift)
			startSb += int(r.ns(uint32(min(sbRows-startSb, maxTileHeightSb)))) + 1
		}
		t.MiRowStarts = append(t.MiRowStarts, miRows)
		t.TileRows = len(t.MiRowStarts) - 1
		t.TileRowsLog2 = tileLog2(1, t.TileRows)
	}
	if t.TileColsLog2 > 0 || t.TileRowsLog2 > 0 {
		t.ContextUpdateTileID = int(r.f(t.TileRowsLog2 + t.TileColsLog2))
		t.TileSizeBytes = int(r.f(2)) + 1
		if t.ContextUpdateTileID >= t.NumTiles() {
			return FormatError("context_update_tile_id outside the frame")
		}
	}
	return nil
}

// uniformStarts returns MiColStarts or MiRowStarts for tiles of sizeSb
// superblocks over n superblocks and mi mode info units.
func uniformStarts(n, sizeSb, sbShift, mi int) []int {
	starts := make([]int, 0, (n+sizeSb-1)/sizeSb+1)
	for startSb := 0; startSb < n; startSb += sizeSb {
		starts = append(starts, startSb<<sbShift)
	}
	return append(starts, mi)
}

// parse reads quantization_params(), Section 5.9.12.
func (q *QuantizationParams) parse(r *bitReader, c *ColorConfig) {
	q.BaseQIdx = uint8(r.f(8))
	q.DeltaQYDc = readDeltaQ(r)
	if c.NumPlanes() > 1 {
		diffUVDelta := c.SeparateUVDeltaQ && r.flag()
		q.DeltaQUDc = readDeltaQ(r)
		q.DeltaQUAc = readDeltaQ(r)
		if diffUVDelta {
			q.DeltaQVDc = readDeltaQ(r)
			q.DeltaQVAc = readDeltaQ(r)
		} else {
			q.DeltaQVDc = q.DeltaQUDc
			q.DeltaQVAc = q.DeltaQUAc
		}
	}
	q.UsingQMatrix = r.flag()
	if q.UsingQMatrix {
		q.QMY = uint8(r.f(4))
		q.QMU = uint8(r.f(4))
		if c.SeparateUVDeltaQ {
			q.QMV = uint8(r.f(4))
		} else {
			q.QMV = q.QMU
		}
	}
}

// readDeltaQ reads read_delta_q(), Section 5.9.13.
func readDeltaQ(r *bitReader) int8 {
	if !r.flag() { // delta_coded
		return 0
	}
	return int8(r.su(7))
}

// The constant tables of segmentation_params(), Section 5.9.14.
var (
	segmentationFeatureBits   = [segLvlMax]int{8, 6, 6, 6, 6, 3, 0, 0}
	segmentationFeatureSigned = [segLvlMax]bool{true, true, true, true, true, false, false, false}
	segmentationFeatureMax    = [segLvlMax]int{255, maxLoopFilter, maxLoopFilter, maxLoopFilter, maxLoopFilter, 7, 0, 0}
)

// parse reads segmentation_params(), Section 5.9.14, into the zero
// value s. prev is the segmentation of the frame of primary_ref_frame,
// whose features load_previous() loads, or nil for PRIMARY_REF_NONE.
func (s *SegmentationParams) parse(r *bitReader, prev *SegmentationParams) {
	s.Enabled = r.flag()
	if !s.Enabled {
		return
	}
	if prev == nil {
		s.UpdateMap, s.TemporalUpdate, s.UpdateData = true, false, true
	} else {
		s.UpdateMap = r.flag()
		s.TemporalUpdate = s.UpdateMap && r.flag()
		s.UpdateData = r.flag()
	}
	if !s.UpdateData {
		s.FeatureEnabled, s.FeatureData = prev.FeatureEnabled, prev.FeatureData
		s.derive()
		return
	}
	for i := range maxSegments {
		for j := range segLvlMax {
			s.FeatureEnabled[i][j] = r.flag()
			if !s.FeatureEnabled[i][j] {
				continue
			}
			bits, limit := segmentationFeatureBits[j], segmentationFeatureMax[j]
			var v int
			if segmentationFeatureSigned[j] {
				v = min(max(int(r.su(1+bits)), -limit), limit)
			} else {
				v = min(int(r.f(bits)), limit)
			}
			s.FeatureData[i][j] = int16(v)
		}
	}
	s.derive()
}

// derive sets SegIDPreSkip and LastActiveSegID from FeatureEnabled, as
// segmentation_params() does.
func (s *SegmentationParams) derive() {
	s.SegIDPreSkip, s.LastActiveSegID = false, 0
	for i := range maxSegments {
		for j := range segLvlMax {
			if s.FeatureEnabled[i][j] {
				s.LastActiveSegID = i
				if j >= segLvlRefFrame {
					s.SegIDPreSkip = true
				}
			}
		}
	}
}

// qindex is get_qindex( 1, segmentId ) of Section 7.12.2.
func (f *FrameHeader) qindex(segmentID int) int {
	q := int(f.Quantization.BaseQIdx)
	if f.Segmentation.Enabled && f.Segmentation.FeatureEnabled[segmentID][0] {
		return min(max(q+int(f.Segmentation.FeatureData[segmentID][0]), 0), 255)
	}
	return q
}

// deriveLossless sets CodedLossless, AllLossless, LosslessArray and
// SegQMLevel, as uncompressed_header() derives them.
func (f *FrameHeader) deriveLossless() {
	q := &f.Quantization
	f.CodedLossless = true
	for i := range maxSegments {
		f.LosslessArray[i] = f.qindex(i) == 0 && q.DeltaQYDc == 0 && q.DeltaQUAc == 0 && q.DeltaQUDc == 0 && q.DeltaQVAc == 0 && q.DeltaQVDc == 0
		if !f.LosslessArray[i] {
			f.CodedLossless = false
		}
		if q.UsingQMatrix {
			if f.LosslessArray[i] {
				f.SegQMLevel[0][i], f.SegQMLevel[1][i], f.SegQMLevel[2][i] = 15, 15, 15
			} else {
				f.SegQMLevel[0][i], f.SegQMLevel[1][i], f.SegQMLevel[2][i] = q.QMY, q.QMU, q.QMV
			}
		}
	}
	f.AllLossless = f.CodedLossless && f.FrameWidth == f.UpscaledWidth
}

// parse reads loop_filter_params(), Section 5.9.11, starting from the
// deltas of prev, the frame of primary_ref_frame, which load_previous()
// loads, or from those that setup_past_independence() sets if prev is
// nil. With skip, as for a coded lossless frame or one that allows intra
// block copy, nothing is read, the levels are zero and the deltas are
// those of setup_past_independence(). The chroma levels are also zero
// when the luma levels are, which leave the frame unfiltered (Section
// 7.4).
func (l *LoopFilterParams) parse(r *bitReader, skip bool, numPlanes int, prev *LoopFilterParams) {
	*l = LoopFilterParams{DeltaEnabled: true, RefDeltas: defaultRefDeltas}
	if skip {
		return
	}
	if prev != nil {
		l.RefDeltas, l.ModeDeltas = prev.RefDeltas, prev.ModeDeltas
	}
	l.Level[0] = uint8(r.f(6))
	l.Level[1] = uint8(r.f(6))
	if numPlanes > 1 && (l.Level[0] != 0 || l.Level[1] != 0) {
		l.Level[2] = uint8(r.f(6))
		l.Level[3] = uint8(r.f(6))
	}
	l.Sharpness = uint8(r.f(3))
	l.DeltaEnabled = r.flag()
	if l.DeltaEnabled {
		l.DeltaUpdate = r.flag()
		if l.DeltaUpdate {
			for i := range l.RefDeltas {
				if r.flag() { // update_ref_delta
					l.RefDeltas[i] = int8(r.su(7))
				}
			}
			for i := range l.ModeDeltas {
				if r.flag() { // update_mode_delta
					l.ModeDeltas[i] = int8(r.su(7))
				}
			}
		}
	}
}

// parse reads cdef_params(), Section 5.9.19.
func (c *CDEFParams) parse(r *bitReader, skip bool, numPlanes int) {
	*c = CDEFParams{Damping: 3}
	if skip {
		return
	}
	c.Damping = int(r.f(2)) + 3
	c.Bits = int(r.f(2))
	sec := func() uint8 {
		s := uint8(r.f(2))
		if s == 3 {
			s++
		}
		return s
	}
	for i := range 1 << c.Bits {
		c.YPriStrength[i] = uint8(r.f(4))
		c.YSecStrength[i] = sec()
		if numPlanes > 1 {
			c.UVPriStrength[i] = uint8(r.f(4))
			c.UVSecStrength[i] = sec()
		}
	}
}

// parse reads lr_params(), Section 5.9.20.
func (l *LoopRestorationParams) parse(r *bitReader, skip bool, seq *SequenceHeader) {
	*l = LoopRestorationParams{}
	if skip {
		return
	}
	usesChromaLr := false
	for i := range seq.ColorConfig.NumPlanes() {
		l.Type[i] = remapLrType[r.f(2)]
		if l.Type[i] != RestoreNone {
			l.UsesLr = true
			if i > 0 {
				usesChromaLr = true
			}
		}
	}
	if !l.UsesLr {
		return
	}
	shift := int(r.f(1))
	if seq.Use128x128Superblock {
		shift++
	} else if shift != 0 {
		shift += int(r.f(1)) // lr_unit_extra_shift
	}
	uvShift := 0
	if seq.ColorConfig.SubsamplingX && seq.ColorConfig.SubsamplingY && usesChromaLr {
		uvShift = int(r.f(1))
	}
	l.setSizes(restorationTileSizeMax>>(2-shift), uvShift)
}

// setSizes sets UsesLr from the FrameRestorationType of l, and
// LoopRestorationSize as lr_params() (Section 5.9.20) sets it: to size
// for luma and to size >> uvShift for chroma, where a plane uses loop
// restoration, and to size for chroma where no chroma plane does, as
// lr_params() codes no lr_uv_shift then. Where no plane uses loop
// restoration, LoopRestorationSize is left 0.
func (l *LoopRestorationParams) setSizes(size, uvShift int) {
	l.UsesLr = l.Type != [3]RestorationType{}
	if !l.UsesLr {
		l.Size = [3]int{}
		return
	}
	if l.Type[1] == RestoreNone && l.Type[2] == RestoreNone {
		uvShift = 0
	}
	l.Size = [3]int{size, size >> uvShift, size >> uvShift}
}

// AppendFrameHeader appends the uncompressed_header() of f, which must
// be a key frame or an intra-only frame, for the sequence header seq and
// a frame header OBU with the header h. With trailing it ends the
// payload of a frame header OBU with its trailing bits; without, it
// ends with the byte_alignment() of a frame OBU, which the tile group
// follows.
//
// It returns a FormatError, and dst unchanged, if f is not a header
// that ParseFrameHeader returns for seq and h, so that ParseFrameHeader
// reads back exactly f. Only the syntax elements are taken from f; the
// derived fields must agree with them.
func AppendFrameHeader(dst []byte, seq *SequenceHeader, h OBUHeader, f *FrameHeader, trailing bool) ([]byte, error) {
	if f.ShowExistingFrame || !f.frameIsIntra() {
		return dst, FormatError("frame header to write: not a key or intra-only frame")
	}
	return appendFrameHeader(dst, seq, h, f, trailing, nil)
}

// appendFrameHeader is AppendFrameHeader for any frame other than one
// with show_existing_frame, which writes and reads back an inter or a
// switch frame against the state of the reference frames refs, which it
// leaves as it is.
func appendFrameHeader(dst []byte, seq *SequenceHeader, h OBUHeader, f *FrameHeader, trailing bool, refs *refState) ([]byte, error) {
	if f.ShowExistingFrame || !f.frameIsIntra() && refs == nil {
		return dst, FormatError("frame header to write: show_existing_frame or an inter frame without reference frames")
	}
	if f.TileInfo.TileCols < 1 || f.TileInfo.TileRows < 1 || len(f.TileInfo.MiColStarts) != f.TileInfo.TileCols+1 ||
		len(f.TileInfo.MiRowStarts) != f.TileInfo.TileRows+1 || f.MiCols < 1 || f.MiRows < 1 {
		return dst, FormatError("frame header to write: tile info")
	}
	n := len(dst)
	w := &bitWriter{buf: dst, nbits: n * 8}
	f.write(w, seq, h, refs)
	if trailing {
		w.trailingBits()
	} else {
		w.byteAlignment()
	}
	var check *refState
	if refs != nil {
		c := *refs
		check = &c
	}
	r := &bitReader{data: w.buf[n:]}
	got, err := parseUncompressedHeader(r, seq, h, check)
	if err == nil && !trailing && !r.byteAlignment() {
		err = FormatError("frame header to write: alignment")
	}
	if err == nil && trailing && !r.trailingBits() {
		err = FormatError("frame header to write: trailing bits")
	}
	if err != nil || !reflect.DeepEqual(got, f) {
		return dst[:n], FormatError("frame header to write: not a header that ParseFrameHeader returns")
	}
	return w.buf, nil
}

// write writes uncompressed_header() for the frame f, other than one
// with show_existing_frame, without checking it. An inter or a switch
// frame is written against the reference frames refs; where the syntax
// codes a value relative to them, write codes the difference.
func (f *FrameHeader) write(w *bitWriter, seq *SequenceHeader, h OBUHeader, refs *refState) {
	intra := f.frameIsIntra()
	idLen := seq.AdditionalFrameIDLength + seq.DeltaFrameIDLength
	decoderModelTiming := seq.DecoderModelInfoPresent && !seq.TimingInfo.EqualPictureInterval
	allFrames := f.FrameType == SwitchFrame || f.FrameType == KeyFrame && f.ShowFrame
	if !seq.ReducedStillPictureHeader {
		w.flag(false) // show_existing_frame
		w.f(2, uint32(f.FrameType))
		w.flag(f.ShowFrame)
		if f.ShowFrame && decoderModelTiming {
			w.f(seq.DecoderModelInfo.FramePresentationTimeLength, f.FramePresentationTime)
		}
		if !f.ShowFrame {
			w.flag(f.ShowableFrame)
		}
		if !allFrames {
			w.flag(f.ErrorResilientMode)
		}
	}
	w.flag(f.DisableCDFUpdate)
	if seq.SeqForceScreenContentTools == selectScreenContentTools {
		w.flag(f.AllowScreenContentTools)
	}
	if f.AllowScreenContentTools && seq.SeqForceIntegerMV == selectIntegerMV {
		// force_integer_mv, which an intra frame sets to 1 whatever is
		// coded.
		w.flag(!intra && f.ForceIntegerMV)
	}
	if seq.FrameIDNumbersPresent {
		w.f(idLen, f.CurrentFrameID)
	}
	if f.FrameType != SwitchFrame && !seq.ReducedStillPictureHeader {
		w.flag(f.FrameSizeOverride)
	}
	w.f(seq.OrderHintBits, f.OrderHint)
	if !intra && !f.ErrorResilientMode {
		w.f(3, uint32(f.PrimaryRefFrame))
	}
	if seq.DecoderModelInfoPresent {
		w.flag(f.BufferRemovalTimePresent)
		if f.BufferRemovalTimePresent {
			for i, op := range seq.OperatingPoints[:min(len(seq.OperatingPoints), len(f.BufferRemovalTime))] {
				if op.DecoderModelPresent && (op.IDC == 0 || inLayers(op.IDC, h.TemporalID, h.SpatialID)) {
					w.f(seq.DecoderModelInfo.BufferRemovalTimeLength, f.BufferRemovalTime[i])
				}
			}
		}
	}
	if !allFrames {
		w.f(8, uint32(f.RefreshFrameFlags))
	}
	if (!intra || f.RefreshFrameFlags != 0xff) && f.ErrorResilientMode && seq.EnableOrderHint {
		for _, hint := range f.RefOrderHint {
			w.f(seq.OrderHintBits, hint)
		}
	}
	if intra {
		f.writeFrameSize(w, seq)
		if f.AllowScreenContentTools && f.UpscaledWidth == f.FrameWidth {
			w.flag(f.AllowIntraBC)
		}
	} else {
		f.writeInterFrameRefs(w, seq, refs, idLen)
	}
	if !seq.ReducedStillPictureHeader && !f.DisableCDFUpdate {
		w.flag(f.DisableFrameEndUpdateCDF)
	}
	var prev *FrameHeader
	if f.PrimaryRefFrame != primaryRefNone && refs != nil {
		prev = refs.slots[f.RefFrameIdx[f.PrimaryRefFrame]].hdr
	}
	var prevSeg *SegmentationParams
	var prevLF *LoopFilterParams
	if prev != nil {
		prevSeg, prevLF = &prev.Segmentation, &prev.LoopFilter
	}
	f.TileInfo.write(w, seq, f.MiCols, f.MiRows)
	f.Quantization.write(w, &seq.ColorConfig)
	f.Segmentation.write(w, prevSeg)
	if f.Quantization.BaseQIdx > 0 {
		w.flag(f.DeltaQPresent)
	}
	if f.DeltaQPresent {
		w.f(2, uint32(f.DeltaQRes))
		if !f.AllowIntraBC {
			w.flag(f.DeltaLFPresent)
		}
		if f.DeltaLFPresent {
			w.f(2, uint32(f.DeltaLFRes))
			w.flag(f.DeltaLFMulti)
		}
	}
	if !f.CodedLossless && !f.AllowIntraBC {
		f.LoopFilter.write(w, seq.ColorConfig.NumPlanes(), prevLF)
	}
	if !f.CodedLossless && !f.AllowIntraBC && seq.EnableCDEF {
		f.CDEF.write(w, seq.ColorConfig.NumPlanes())
	}
	if !f.AllLossless && !f.AllowIntraBC && seq.EnableRestoration {
		f.LoopRestoration.write(w, seq)
	}
	if !f.CodedLossless {
		w.flag(f.TxMode == TxModeSelect)
	}
	if !intra {
		w.flag(f.ReferenceSelect)
		var hints [refsPerFrame]uint32
		for i, idx := range f.RefFrameIdx {
			hints[i] = refs.slots[idx].orderHint
		}
		if _, ok := f.skipModeFrames(seq, hints[:]); ok {
			w.flag(f.SkipModePresent)
		}
		if !f.ErrorResilientMode && seq.EnableWarpedMotion {
			w.flag(f.AllowWarpedMotion)
		}
	}
	w.flag(f.ReducedTxSet)
	if !intra {
		f.writeGlobalMotionParams(w, prev)
	}
	if seq.FilmGrainParamsPresent && (f.ShowFrame || f.ShowableFrame) {
		f.FilmGrain.write(w, &seq.ColorConfig, f.FrameType)
	}
}

// writeFrameSize writes frame_size() and render_size().
func (f *FrameHeader) writeFrameSize(w *bitWriter, seq *SequenceHeader) {
	if f.FrameSizeOverride {
		w.f(seq.FrameWidthBits, uint32(f.UpscaledWidth-1))
		w.f(seq.FrameHeightBits, uint32(f.FrameHeight-1))
	}
	f.writeSuperres(w, seq)
	different := f.RenderWidth != f.UpscaledWidth || f.RenderHeight != f.FrameHeight
	w.flag(different)
	if different {
		w.f(16, uint32(f.RenderWidth-1))
		w.f(16, uint32(f.RenderHeight-1))
	}
}

// writeSuperres writes superres_params().
func (f *FrameHeader) writeSuperres(w *bitWriter, seq *SequenceHeader) {
	if seq.EnableSuperres {
		w.flag(f.UseSuperres)
	}
	if f.UseSuperres {
		w.f(superresDenomBits, uint32(f.SuperresDenom-superresDenomMin))
	}
}

// writeInterFrameRefs writes what parseInterFrameRefs reads. With
// FrameRefsShortSignaling, RefFrameIdx must be what the set frame refs
// process gives. frame_size_with_refs() takes the size of the first
// reference frame of the same size and render size, if any.
func (f *FrameHeader) writeInterFrameRefs(w *bitWriter, seq *SequenceHeader, refs *refState, idLen int) {
	if seq.EnableOrderHint {
		w.flag(f.FrameRefsShortSignaling)
	}
	if f.FrameRefsShortSignaling {
		w.f(3, uint32(f.LastFrameIdx))
		w.f(3, uint32(f.GoldFrameIdx))
	}
	for _, idx := range f.RefFrameIdx {
		if !f.FrameRefsShortSignaling {
			w.f(3, uint32(idx))
		}
		if seq.FrameIDNumbersPresent {
			deltaFrameID := (f.CurrentFrameID + 1<<idLen - refs.slots[idx].frameID) % (1 << idLen)
			w.f(seq.DeltaFrameIDLength, deltaFrameID-1)
		}
	}
	if f.FrameSizeOverride && !f.ErrorResilientMode {
		found := false
		for _, idx := range f.RefFrameIdx {
			ref := refs.slots[idx].hdr
			found = ref != nil && ref.UpscaledWidth == f.UpscaledWidth && ref.FrameHeight == f.FrameHeight &&
				ref.RenderWidth == f.RenderWidth && ref.RenderHeight == f.RenderHeight
			w.flag(found)
			if found {
				break
			}
		}
		if found {
			f.writeSuperres(w, seq)
		} else {
			f.writeFrameSize(w, seq)
		}
	} else {
		f.writeFrameSize(w, seq)
	}
	// force_integer_mv as uncompressed_header() sets it, which write
	// codes only where the syntax reads it.
	forceIntegerMV := f.AllowScreenContentTools && seq.SeqForceIntegerMV != 0
	if f.AllowScreenContentTools && seq.SeqForceIntegerMV == selectIntegerMV {
		forceIntegerMV = f.ForceIntegerMV
	}
	if !forceIntegerMV {
		w.flag(f.AllowHighPrecisionMV)
	}
	w.flag(f.InterpolationFilter == Switchable)
	if f.InterpolationFilter != Switchable {
		w.f(2, uint32(f.InterpolationFilter))
	}
	w.flag(f.IsMotionModeSwitchable)
	if !f.ErrorResilientMode && seq.EnableRefFrameMVs {
		w.flag(f.UseRefFrameMVs)
	}
}

// writeGlobalMotionParams writes global_motion_params() of an inter
// frame against the parameters of prev.
func (f *FrameHeader) writeGlobalMotionParams(w *bitWriter, prev *FrameHeader) {
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		typ := f.GmType[ref]
		w.flag(typ != Identity)
		if typ != Identity {
			w.flag(typ == RotZoom)
			if typ != RotZoom {
				w.flag(typ == Translation)
			}
		}
		p, prevParams := &f.GmParams[ref], prevGmParams(prev, ref)
		if typ >= RotZoom {
			f.writeGlobalParam(w, typ, 2, p[2], prevParams[2])
			f.writeGlobalParam(w, typ, 3, p[3], prevParams[3])
			if typ == Affine {
				f.writeGlobalParam(w, typ, 4, p[4], prevParams[4])
				f.writeGlobalParam(w, typ, 5, p[5], prevParams[5])
			}
		}
		if typ >= Translation {
			f.writeGlobalParam(w, typ, 0, p[0], prevParams[0])
			f.writeGlobalParam(w, typ, 1, p[1], prevParams[1])
		}
	}
}

// writeGlobalParam writes the parameter idx, v, of a global motion of
// type typ as readGlobalParam reads it against prev. v must be a value
// that it reads.
func (f *FrameHeader) writeGlobalParam(w *bitWriter, typ GlobalMotionType, idx int, v, prev int32) {
	absBits, precBits := f.globalParamBits(typ, idx)
	precDiff := warpedModelPrecBits - precBits
	round, sub := 0, 0
	if idx%3 == 2 {
		round, sub = 1<<warpedModelPrecBits, 1<<precBits
	}
	mx := 1 << absBits
	ref := int(prev>>precDiff) - sub
	low := -mx
	x := (int(v)-round)>>precDiff - low
	numSyms := 2*mx + 1
	r := ref - low
	if r<<1 <= numSyms {
		x = recenter(r, x)
	} else {
		x = recenter(numSyms-1-r, numSyms-1-x)
	}
	encodeSubexp(w, numSyms, x)
}

// recenter returns the v for which inverseRecenter( r, v ) is x, for
// x and r of at least 0.
func recenter(r, x int) int {
	switch {
	case x > 2*r:
		return x
	case x >= r:
		return (x - r) << 1
	}
	return (r-x)<<1 - 1
}

// encodeSubexp writes v, from 0 to numSyms - 1, as decodeSubexp reads it.
func encodeSubexp(w *bitWriter, numSyms, v int) {
	i, mk, k := 0, 0, 3
	for {
		b2 := k
		if i > 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			w.ns(uint32(numSyms-mk), uint32(v-mk))
			return
		}
		more := v >= mk+a
		w.flag(more)
		if !more {
			w.f(b2, uint32(v-mk))
			return
		}
		i++
		mk += a
	}
}

func (t *TileInfo) write(w *bitWriter, seq *SequenceHeader, miCols, miRows int) {
	sbCols, sbRows, sbShift := superblock(seq, miCols, miRows)
	maxTileWidthSb, _, minLog2TileCols, maxLog2TileCols, maxLog2TileRows, minLog2Tiles := tileLimits(sbCols, sbRows, sbShift)
	w.flag(t.UniformSpacing)
	colsLog2, rowsLog2 := t.TileColsLog2, t.TileRowsLog2
	if t.UniformSpacing {
		for i := minLog2TileCols; i < maxLog2TileCols; i++ {
			w.flag(i < t.TileColsLog2)
			if i >= t.TileColsLog2 {
				break
			}
		}
		for i := max(minLog2Tiles-t.TileColsLog2, 0); i < maxLog2TileRows; i++ {
			w.flag(i < t.TileRowsLog2)
			if i >= t.TileRowsLog2 {
				break
			}
		}
	} else {
		widestTileSb := 0
		for i := range t.TileCols {
			startSb := t.MiColStarts[i] >> sbShift
			sizeSb := (t.MiColStarts[i+1]+1<<sbShift-1)>>sbShift - startSb
			w.ns(uint32(min(sbCols-startSb, maxTileWidthSb)), uint32(sizeSb-1))
			widestTileSb = max(sizeSb, widestTileSb)
		}
		maxTileAreaSb := sbRows * sbCols
		if minLog2Tiles > 0 {
			maxTileAreaSb >>= minLog2Tiles + 1
		}
		maxTileHeightSb := max(maxTileAreaSb/max(widestTileSb, 1), 1)
		for i := range t.TileRows {
			startSb := t.MiRowStarts[i] >> sbShift
			sizeSb := (t.MiRowStarts[i+1]+1<<sbShift-1)>>sbShift - startSb
			w.ns(uint32(min(sbRows-startSb, maxTileHeightSb)), uint32(sizeSb-1))
		}
		colsLog2, rowsLog2 = tileLog2(1, t.TileCols), tileLog2(1, t.TileRows)
	}
	if colsLog2 > 0 || rowsLog2 > 0 {
		w.f(rowsLog2+colsLog2, uint32(t.ContextUpdateTileID))
		w.f(2, uint32(t.TileSizeBytes-1))
	}
}

func (q *QuantizationParams) write(w *bitWriter, c *ColorConfig) {
	w.f(8, uint32(q.BaseQIdx))
	writeDeltaQ(w, q.DeltaQYDc)
	if c.NumPlanes() > 1 {
		diffUVDelta := q.DeltaQVDc != q.DeltaQUDc || q.DeltaQVAc != q.DeltaQUAc
		if c.SeparateUVDeltaQ {
			w.flag(diffUVDelta)
		}
		writeDeltaQ(w, q.DeltaQUDc)
		writeDeltaQ(w, q.DeltaQUAc)
		if diffUVDelta && c.SeparateUVDeltaQ {
			writeDeltaQ(w, q.DeltaQVDc)
			writeDeltaQ(w, q.DeltaQVAc)
		}
	}
	w.flag(q.UsingQMatrix)
	if q.UsingQMatrix {
		w.f(4, uint32(q.QMY))
		w.f(4, uint32(q.QMU))
		if c.SeparateUVDeltaQ {
			w.f(4, uint32(q.QMV))
		}
	}
}

func writeDeltaQ(w *bitWriter, d int8) {
	w.flag(d != 0)
	if d != 0 {
		w.su(7, int32(d))
	}
}

func (s *SegmentationParams) write(w *bitWriter, prev *SegmentationParams) {
	w.flag(s.Enabled)
	if !s.Enabled {
		return
	}
	if prev != nil {
		w.flag(s.UpdateMap)
		if s.UpdateMap {
			w.flag(s.TemporalUpdate)
		}
		w.flag(s.UpdateData)
		if !s.UpdateData {
			return
		}
	}
	for i := range maxSegments {
		for j := range segLvlMax {
			w.flag(s.FeatureEnabled[i][j])
			if !s.FeatureEnabled[i][j] {
				continue
			}
			if segmentationFeatureSigned[j] {
				w.su(1+segmentationFeatureBits[j], int32(s.FeatureData[i][j]))
			} else {
				w.f(segmentationFeatureBits[j], uint32(s.FeatureData[i][j]))
			}
		}
	}
}

func (l *LoopFilterParams) write(w *bitWriter, numPlanes int, prev *LoopFilterParams) {
	refDeltas, modeDeltas := defaultRefDeltas, [2]int8{}
	if prev != nil {
		refDeltas, modeDeltas = prev.RefDeltas, prev.ModeDeltas
	}
	w.f(6, uint32(l.Level[0]))
	w.f(6, uint32(l.Level[1]))
	if numPlanes > 1 && (l.Level[0] != 0 || l.Level[1] != 0) {
		w.f(6, uint32(l.Level[2]))
		w.f(6, uint32(l.Level[3]))
	}
	w.f(3, uint32(l.Sharpness))
	w.flag(l.DeltaEnabled)
	if !l.DeltaEnabled {
		return
	}
	w.flag(l.DeltaUpdate)
	if !l.DeltaUpdate {
		return
	}
	for i, d := range l.RefDeltas {
		w.flag(d != refDeltas[i])
		if d != refDeltas[i] {
			w.su(7, int32(d))
		}
	}
	for i, d := range l.ModeDeltas {
		w.flag(d != modeDeltas[i])
		if d != modeDeltas[i] {
			w.su(7, int32(d))
		}
	}
}

func (c *CDEFParams) write(w *bitWriter, numPlanes int) {
	w.f(2, uint32(c.Damping-3))
	w.f(2, uint32(c.Bits))
	sec := func(s uint8) {
		if s == 4 {
			s = 3
		}
		w.f(2, uint32(s))
	}
	for i := range 1 << (c.Bits & 3) {
		w.f(4, uint32(c.YPriStrength[i]))
		sec(c.YSecStrength[i])
		if numPlanes > 1 {
			w.f(4, uint32(c.UVPriStrength[i]))
			sec(c.UVSecStrength[i])
		}
	}
}

func (l *LoopRestorationParams) write(w *bitWriter, seq *SequenceHeader) {
	usesChromaLr := false
	for i := range seq.ColorConfig.NumPlanes() {
		var lrType uint32
		for lrType = 0; lrType < 3 && remapLrType[lrType] != l.Type[i]; lrType++ {
		}
		w.f(2, lrType)
		if i > 0 && l.Type[i] != RestoreNone {
			usesChromaLr = true
		}
	}
	if !l.UsesLr {
		return
	}
	shift := 0
	for shift < 2 && restorationTileSizeMax>>(2-shift) < l.Size[0] {
		shift++
	}
	if seq.Use128x128Superblock {
		w.f(1, uint32(shift-1))
	} else {
		w.flag(shift > 0)
		if shift > 0 {
			w.f(1, uint32(shift-1))
		}
	}
	if seq.ColorConfig.SubsamplingX && seq.ColorConfig.SubsamplingY && usesChromaLr {
		w.flag(l.Size[1] < l.Size[0])
	}
}
