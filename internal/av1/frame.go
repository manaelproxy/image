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

import "reflect"

// FrameType is frame_type, Section 6.8.2.
type FrameType uint8

// The frame types of Section 6.8.2.
const (
	KeyFrame       FrameType = 0
	InterFrame     FrameType = 1
	IntraOnlyFrame FrameType = 2
	SwitchFrame    FrameType = 3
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
// reads it for a frame with show_existing_frame, or for a key frame or
// an intra-only frame. Fields hold the syntax elements with their
// offsets added back, and the variables that the syntax derives from
// them that later stages use.
//
// Inter and switch frames, which need the state of the reference frames
// to parse, are not read: ParseFrameHeader returns an UnsupportedError
// for them. Neither is the state that uncompressed_header() updates
// outside the frame, such as RefValid, which the decoding process keeps,
// nor the film grain parameters that load_grain_params() loads from a
// reference frame.
type FrameHeader struct {
	// ShowExistingFrame is show_existing_frame. With it, only
	// FrameToShowMapIdx and the two fields after it are read: the frame
	// to show is a reference frame, whose header and film grain
	// parameters, which load_grain_params() loads with grain_seed, the
	// decoding process holds.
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
	FrameSizeOverride       bool // frame_size_override_flag
	OrderHint               uint32
	// PrimaryRefFrame is primary_ref_frame, PRIMARY_REF_NONE (7) for an
	// intra frame.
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
	ReducedTxSet    bool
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

// SegmentationParams is segmentation_params(), Section 5.9.14, for a
// frame without a primary reference frame, which updates the map and the
// data whenever segmentation is enabled.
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
// An inter or switch frame is unsupported. A payload that ends early,
// has no valid trailing bits, or breaks a requirement of Section 6.8
// that the header alone can be checked against is malformed.
func ParseFrameHeader(seq *SequenceHeader, h OBUHeader, payload []byte) (*FrameHeader, error) {
	r := &bitReader{data: payload}
	f, err := parseUncompressedHeader(r, seq, h)
	if err != nil {
		return nil, err
	}
	if !r.trailingBits() {
		return nil, FormatError("invalid trailing bits after frame header")
	}
	return f, nil
}

// parseUncompressedHeader reads uncompressed_header(), Section 5.9.2.
func parseUncompressedHeader(r *bitReader, seq *SequenceHeader, h OBUHeader) (*FrameHeader, error) {
	f := &FrameHeader{}
	if err := f.parse(r, seq, h); err != nil {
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

// parse reads uncompressed_header() into f. An error it returns after
// the reader has overrun is reported as the overrun instead.
func (f *FrameHeader) parse(r *bitReader, seq *SequenceHeader, h OBUHeader) error {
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
			return nil
		}
		f.FrameType = FrameType(r.f(2))
		if f.FrameType == InterFrame || f.FrameType == SwitchFrame {
			return UnsupportedError("inter frames")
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
		if f.FrameType == KeyFrame && f.ShowFrame {
			f.ErrorResilientMode = true
		} else {
			f.ErrorResilientMode = r.flag()
		}
	}
	f.DisableCDFUpdate = r.flag()
	if seq.SeqForceScreenContentTools == selectScreenContentTools {
		f.AllowScreenContentTools = r.flag()
	} else {
		f.AllowScreenContentTools = seq.SeqForceScreenContentTools != 0
	}
	if f.AllowScreenContentTools && seq.SeqForceIntegerMV == selectIntegerMV {
		r.f(1) // force_integer_mv, which an intra frame sets to 1.
	}
	f.ForceIntegerMV = true
	if seq.FrameIDNumbersPresent {
		f.CurrentFrameID = r.f(idLen)
	}
	if !seq.ReducedStillPictureHeader {
		f.FrameSizeOverride = r.flag()
	}
	f.OrderHint = r.f(seq.OrderHintBits)
	f.PrimaryRefFrame = primaryRefNone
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
	if f.FrameType == KeyFrame && f.ShowFrame {
		f.RefreshFrameFlags = 0xff
	} else {
		f.RefreshFrameFlags = uint8(r.f(8))
		if f.FrameType == IntraOnlyFrame && f.RefreshFrameFlags == 0xff {
			return FormatError("intra-only frame refreshing every reference frame")
		}
	}
	if f.RefreshFrameFlags != 0xff && f.ErrorResilientMode && seq.EnableOrderHint {
		f.RefOrderHintPresent = true
		for i := range f.RefOrderHint {
			f.RefOrderHint[i] = r.f(seq.OrderHintBits)
		}
	}
	if err := f.parseFrameSize(r, seq); err != nil {
		return err
	}
	if f.AllowScreenContentTools && f.UpscaledWidth == f.FrameWidth {
		f.AllowIntraBC = r.flag()
	}
	if seq.ReducedStillPictureHeader || f.DisableCDFUpdate {
		f.DisableFrameEndUpdateCDF = true
	} else {
		f.DisableFrameEndUpdateCDF = r.flag()
	}
	if err := f.TileInfo.parse(r, seq, f.MiCols, f.MiRows); err != nil {
		return err
	}
	f.Quantization.parse(r, &seq.ColorConfig)
	f.Segmentation.parse(r)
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
	f.LoopFilter.parse(r, f.CodedLossless || f.AllowIntraBC, seq.ColorConfig.NumPlanes())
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
	f.ReducedTxSet = r.flag()
	if seq.FilmGrainParamsPresent && (f.ShowFrame || f.ShowableFrame) {
		return f.FilmGrain.parse(r, &seq.ColorConfig, f.FrameType)
	}
	return nil
}

// parseFrameSize reads frame_size(), superres_params() and render_size(),
// Sections 5.9.5, 5.9.8 and 5.9.6, and checks the requirement of
// bitstream conformance of the upscaling process of Section 7.16 that
// superres widens every plane.
//
// FrameWidth is the value that superres_params() gives, even below 16.
// dav1d and libaom keep it at least Min( 16, UpscaledWidth ), as every
// level of Annex A but seq_level_idx 31 requires FrameWidth to be at
// least 16, and so decode a frame that superres narrows below 16, which
// only a sequence at that level can code, at another width.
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
	if r.flag() { // render_and_frame_size_different
		f.RenderWidth = int(r.f(16)) + 1
		f.RenderHeight = int(r.f(16)) + 1
	} else {
		f.RenderWidth = f.UpscaledWidth
		f.RenderHeight = f.FrameHeight
	}
	return nil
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

// parse reads segmentation_params(), Section 5.9.14, for a frame whose
// primary_ref_frame is PRIMARY_REF_NONE.
func (s *SegmentationParams) parse(r *bitReader) {
	s.Enabled = r.flag()
	if s.Enabled {
		s.UpdateMap, s.TemporalUpdate, s.UpdateData = true, false, true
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
// values that setup_past_independence() sets. With skip, as for a coded
// lossless frame or one that allows intra block copy, nothing is read
// and the levels are zero. The chroma levels are also zero when the
// luma levels are, which leave the frame unfiltered (Section 7.4).
func (l *LoopFilterParams) parse(r *bitReader, skip bool, numPlanes int) {
	*l = LoopFilterParams{DeltaEnabled: true, RefDeltas: defaultRefDeltas}
	if skip {
		return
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
	if f.ShowExistingFrame || f.FrameType != KeyFrame && f.FrameType != IntraOnlyFrame {
		return dst, FormatError("frame header to write: not a key or intra-only frame")
	}
	if f.TileInfo.TileCols < 1 || f.TileInfo.TileRows < 1 || len(f.TileInfo.MiColStarts) != f.TileInfo.TileCols+1 ||
		len(f.TileInfo.MiRowStarts) != f.TileInfo.TileRows+1 || f.MiCols < 1 || f.MiRows < 1 {
		return dst, FormatError("frame header to write: tile info")
	}
	n := len(dst)
	w := &bitWriter{buf: dst, nbits: n * 8}
	f.write(w, seq, h)
	if trailing {
		w.trailingBits()
	} else {
		w.byteAlignment()
	}
	r := &bitReader{data: w.buf[n:]}
	got, err := parseUncompressedHeader(r, seq, h)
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

// write writes uncompressed_header() for an intra frame f, without
// checking it.
func (f *FrameHeader) write(w *bitWriter, seq *SequenceHeader, h OBUHeader) {
	idLen := seq.AdditionalFrameIDLength + seq.DeltaFrameIDLength
	decoderModelTiming := seq.DecoderModelInfoPresent && !seq.TimingInfo.EqualPictureInterval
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
		if f.FrameType != KeyFrame || !f.ShowFrame {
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
		w.flag(false)
	}
	if seq.FrameIDNumbersPresent {
		w.f(idLen, f.CurrentFrameID)
	}
	if !seq.ReducedStillPictureHeader {
		w.flag(f.FrameSizeOverride)
	}
	w.f(seq.OrderHintBits, f.OrderHint)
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
	if f.FrameType != KeyFrame || !f.ShowFrame {
		w.f(8, uint32(f.RefreshFrameFlags))
	}
	if f.RefreshFrameFlags != 0xff && f.ErrorResilientMode && seq.EnableOrderHint {
		for _, hint := range f.RefOrderHint {
			w.f(seq.OrderHintBits, hint)
		}
	}
	if f.FrameSizeOverride {
		w.f(seq.FrameWidthBits, uint32(f.UpscaledWidth-1))
		w.f(seq.FrameHeightBits, uint32(f.FrameHeight-1))
	}
	if seq.EnableSuperres {
		w.flag(f.UseSuperres)
	}
	if f.UseSuperres {
		w.f(superresDenomBits, uint32(f.SuperresDenom-superresDenomMin))
	}
	different := f.RenderWidth != f.UpscaledWidth || f.RenderHeight != f.FrameHeight
	w.flag(different)
	if different {
		w.f(16, uint32(f.RenderWidth-1))
		w.f(16, uint32(f.RenderHeight-1))
	}
	if f.AllowScreenContentTools && f.UpscaledWidth == f.FrameWidth {
		w.flag(f.AllowIntraBC)
	}
	if !seq.ReducedStillPictureHeader && !f.DisableCDFUpdate {
		w.flag(f.DisableFrameEndUpdateCDF)
	}
	f.TileInfo.write(w, seq, f.MiCols, f.MiRows)
	f.Quantization.write(w, &seq.ColorConfig)
	f.Segmentation.write(w)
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
		f.LoopFilter.write(w, seq.ColorConfig.NumPlanes())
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
	w.flag(f.ReducedTxSet)
	if seq.FilmGrainParamsPresent && (f.ShowFrame || f.ShowableFrame) {
		f.FilmGrain.write(w, &seq.ColorConfig, f.FrameType)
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

func (s *SegmentationParams) write(w *bitWriter) {
	w.flag(s.Enabled)
	if !s.Enabled {
		return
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

func (l *LoopFilterParams) write(w *bitWriter, numPlanes int) {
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
		w.flag(d != defaultRefDeltas[i])
		if d != defaultRefDeltas[i] {
			w.su(7, int32(d))
		}
	}
	for _, d := range l.ModeDeltas {
		w.flag(d != 0)
		if d != 0 {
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
