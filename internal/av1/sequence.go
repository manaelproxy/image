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

// SequenceHeader is sequence_header_obu(), Section 5.5. Fields hold the
// syntax elements, with the minus-one and minus-two offsets added back,
// and the values that the syntax infers when it does not read them.
type SequenceHeader struct {
	Profile                   uint8 // seq_profile, 0 to 2.
	StillPicture              bool
	ReducedStillPictureHeader bool

	TimingInfoPresent bool
	TimingInfo        TimingInfo
	// DecoderModelInfoPresent is decoder_model_info_present_flag, which
	// is read only with timing_info.
	DecoderModelInfoPresent    bool
	DecoderModelInfo           DecoderModelInfo
	InitialDisplayDelayPresent bool
	// OperatingPoints has operating_points_cnt_minus_1 + 1 entries, 1 to
	// 32, in the order of preference of Section 6.4.1.
	OperatingPoints []OperatingPoint

	FrameWidthBits  int // frame_width_bits_minus_1 + 1
	FrameHeightBits int // frame_height_bits_minus_1 + 1
	MaxFrameWidth   int // max_frame_width_minus_1 + 1
	MaxFrameHeight  int // max_frame_height_minus_1 + 1

	FrameIDNumbersPresent bool
	DeltaFrameIDLength    int // delta_frame_id_length_minus_2 + 2
	// AdditionalFrameIDLength is additional_frame_id_length_minus_1 + 1.
	AdditionalFrameIDLength int

	Use128x128Superblock     bool
	EnableFilterIntra        bool
	EnableIntraEdgeFilter    bool
	EnableInterintraCompound bool
	EnableMaskedCompound     bool
	EnableWarpedMotion       bool
	EnableDualFilter         bool
	EnableOrderHint          bool
	EnableJntComp            bool
	EnableRefFrameMVs        bool
	// SeqForceScreenContentTools and SeqForceIntegerMV are 0 or 1, or 2
	// for SELECT_SCREEN_CONTENT_TOOLS and SELECT_INTEGER_MV, which the
	// syntax sets when seq_choose_screen_content_tools or
	// seq_choose_integer_mv is 1.
	SeqForceScreenContentTools uint8
	SeqForceIntegerMV          uint8
	OrderHintBits              int // 0, or order_hint_bits_minus_1 + 1.

	EnableSuperres    bool
	EnableCDEF        bool
	EnableRestoration bool
	ColorConfig       ColorConfig

	FilmGrainParamsPresent bool
}

// TimingInfo is timing_info(), Section 5.5.3.
type TimingInfo struct {
	NumUnitsInDisplayTick uint32
	TimeScale             uint32
	EqualPictureInterval  bool
	// NumTicksPerPicture is num_ticks_per_picture_minus_1 + 1, read
	// only with equal_picture_interval, at most 1<<32 - 1.
	NumTicksPerPicture uint64
}

// DecoderModelInfo is decoder_model_info(), Section 5.5.4.
type DecoderModelInfo struct {
	BufferDelayLength           int // buffer_delay_length_minus_1 + 1
	NumUnitsInDecodingTick      uint32
	BufferRemovalTimeLength     int // buffer_removal_time_length_minus_1 + 1
	FramePresentationTimeLength int // frame_presentation_time_length_minus_1 + 1
}

// OperatingPoint holds the fields of one operating point in the sequence
// header, Section 5.5.1.
type OperatingPoint struct {
	IDC         uint16 // operating_point_idc, 12 bits.
	SeqLevelIdx uint8
	SeqTier     uint8
	// DecoderModelPresent is decoder_model_present_for_this_op, and
	// Parameters is operating_parameters_info() (Section 5.5.5), read
	// only when it is set.
	DecoderModelPresent bool
	Parameters          OperatingParameters
	// InitialDisplayDelayPresent is
	// initial_display_delay_present_for_this_op, and InitialDisplayDelay
	// is initial_display_delay_minus_1 + 1, read only when it is set.
	InitialDisplayDelayPresent bool
	InitialDisplayDelay        int
}

// OperatingParameters is operating_parameters_info(), Section 5.5.5.
type OperatingParameters struct {
	DecoderBufferDelay uint32
	EncoderBufferDelay uint32
	LowDelayMode       bool
}

// ColorConfig is color_config(), Section 5.5.2, with the values it
// derives: BitDepth from high_bitdepth and twelve_bit, and the
// subsampling the profile sets when it is not coded.
type ColorConfig struct {
	BitDepth   int // 8, 10 or 12.
	MonoChrome bool

	ColorDescriptionPresent bool
	// The colour code points, CP_UNSPECIFIED, TC_UNSPECIFIED and
	// MC_UNSPECIFIED when no colour description is present.
	ColorPrimaries          uint8
	TransferCharacteristics uint8
	MatrixCoefficients      uint8
	ColorRange              bool // color_range, 1 for the full range.

	SubsamplingX         bool
	SubsamplingY         bool
	ChromaSamplePosition uint8 // CSP_UNKNOWN unless coded.
	SeparateUVDeltaQ     bool
}

// NumPlanes is NumPlanes of Section 5.5.2.
func (c *ColorConfig) NumPlanes() int {
	if c.MonoChrome {
		return 1
	}
	return 3
}

// ParseSequenceHeader parses the payload of a sequence header OBU,
// including its trailing bits (Section 5.3.1).
//
// A reserved seq_profile is unsupported. A payload that ends early, has
// no valid trailing bits, or breaks a requirement of Section 6.4 that
// the header alone can be checked against is malformed.
func ParseSequenceHeader(payload []byte) (*SequenceHeader, error) {
	r := &bitReader{data: payload}
	s := &SequenceHeader{}
	s.Profile = uint8(r.f(3))
	if s.Profile > 2 {
		return nil, UnsupportedError("reserved seq_profile")
	}
	s.StillPicture = r.flag()
	s.ReducedStillPictureHeader = r.flag()
	if s.ReducedStillPictureHeader {
		if !s.StillPicture {
			return nil, FormatError("reduced_still_picture_header without still_picture")
		}
		s.OperatingPoints = []OperatingPoint{{SeqLevelIdx: uint8(r.f(5))}}
	} else {
		s.TimingInfoPresent = r.flag()
		if s.TimingInfoPresent {
			t := &s.TimingInfo
			t.NumUnitsInDisplayTick = r.f(32)
			t.TimeScale = r.f(32)
			t.EqualPictureInterval = r.flag()
			if t.EqualPictureInterval {
				minus1 := r.uvlc()
				if minus1 == 1<<32-1 {
					return nil, FormatError("num_ticks_per_picture_minus_1 out of range")
				}
				t.NumTicksPerPicture = uint64(minus1) + 1
			}
			if !r.overrun && (t.NumUnitsInDisplayTick == 0 || t.TimeScale == 0) {
				return nil, FormatError("zero num_units_in_display_tick or time_scale")
			}
			s.DecoderModelInfoPresent = r.flag()
			if s.DecoderModelInfoPresent {
				d := &s.DecoderModelInfo
				d.BufferDelayLength = int(r.f(5)) + 1
				d.NumUnitsInDecodingTick = r.f(32)
				d.BufferRemovalTimeLength = int(r.f(5)) + 1
				d.FramePresentationTimeLength = int(r.f(5)) + 1
			}
		}
		s.InitialDisplayDelayPresent = r.flag()
		n := int(r.f(5)) + 1
		s.OperatingPoints = make([]OperatingPoint, n)
		for i := range s.OperatingPoints {
			op := &s.OperatingPoints[i]
			op.IDC = uint16(r.f(12))
			op.SeqLevelIdx = uint8(r.f(5))
			if op.SeqLevelIdx > 7 {
				op.SeqTier = uint8(r.f(1))
			}
			if s.DecoderModelInfoPresent {
				op.DecoderModelPresent = r.flag()
				if op.DecoderModelPresent {
					n := s.DecoderModelInfo.BufferDelayLength
					op.Parameters.DecoderBufferDelay = r.f(n)
					op.Parameters.EncoderBufferDelay = r.f(n)
					op.Parameters.LowDelayMode = r.flag()
				}
			}
			if s.InitialDisplayDelayPresent {
				op.InitialDisplayDelayPresent = r.flag()
				if op.InitialDisplayDelayPresent {
					op.InitialDisplayDelay = int(r.f(4)) + 1
				}
			}
			for _, prev := range s.OperatingPoints[:i] {
				if prev.IDC == op.IDC && !r.overrun {
					return nil, FormatError("repeated operating_point_idc")
				}
			}
		}
	}
	s.FrameWidthBits = int(r.f(4)) + 1
	s.FrameHeightBits = int(r.f(4)) + 1
	s.MaxFrameWidth = int(r.f(s.FrameWidthBits)) + 1
	s.MaxFrameHeight = int(r.f(s.FrameHeightBits)) + 1
	if !s.ReducedStillPictureHeader {
		s.FrameIDNumbersPresent = r.flag()
	}
	if s.FrameIDNumbersPresent {
		s.DeltaFrameIDLength = int(r.f(4)) + 2
		s.AdditionalFrameIDLength = int(r.f(3)) + 1
		// Section 6.8.2 requires idLen to be at most 16.
		if s.DeltaFrameIDLength+s.AdditionalFrameIDLength > 16 && !r.overrun {
			return nil, FormatError("frame id length larger than 16 bits")
		}
	}
	s.Use128x128Superblock = r.flag()
	s.EnableFilterIntra = r.flag()
	s.EnableIntraEdgeFilter = r.flag()
	if s.ReducedStillPictureHeader {
		s.SeqForceScreenContentTools = selectScreenContentTools
		s.SeqForceIntegerMV = selectIntegerMV
	} else {
		s.EnableInterintraCompound = r.flag()
		s.EnableMaskedCompound = r.flag()
		s.EnableWarpedMotion = r.flag()
		s.EnableDualFilter = r.flag()
		s.EnableOrderHint = r.flag()
		if s.EnableOrderHint {
			s.EnableJntComp = r.flag()
			s.EnableRefFrameMVs = r.flag()
		}
		if r.flag() { // seq_choose_screen_content_tools
			s.SeqForceScreenContentTools = selectScreenContentTools
		} else {
			s.SeqForceScreenContentTools = uint8(r.f(1))
		}
		s.SeqForceIntegerMV = selectIntegerMV
		if s.SeqForceScreenContentTools > 0 && !r.flag() { // seq_choose_integer_mv
			s.SeqForceIntegerMV = uint8(r.f(1))
		}
		if s.EnableOrderHint {
			s.OrderHintBits = int(r.f(3)) + 1
		}
	}
	s.EnableSuperres = r.flag()
	s.EnableCDEF = r.flag()
	s.EnableRestoration = r.flag()
	if err := s.ColorConfig.parse(r, s.Profile); err != nil && !r.overrun {
		return nil, err
	}
	s.FilmGrainParamsPresent = r.flag()
	if r.overrun {
		return nil, FormatError("sequence header longer than its OBU")
	}
	if !r.trailingBits() {
		return nil, FormatError("invalid trailing bits after sequence header")
	}
	return s, nil
}

// parse reads color_config() for seq_profile profile.
func (c *ColorConfig) parse(r *bitReader, profile uint8) error {
	highBitdepth := r.flag()
	c.BitDepth = 8
	if profile == 2 && highBitdepth {
		c.BitDepth = 10
		if r.flag() { // twelve_bit
			c.BitDepth = 12
		}
	} else if highBitdepth {
		c.BitDepth = 10
	}
	if profile != 1 {
		c.MonoChrome = r.flag()
	}
	c.ColorDescriptionPresent = r.flag()
	if c.ColorDescriptionPresent {
		c.ColorPrimaries = uint8(r.f(8))
		c.TransferCharacteristics = uint8(r.f(8))
		c.MatrixCoefficients = uint8(r.f(8))
	} else {
		c.ColorPrimaries = cpUnspec
		c.TransferCharacteristics = tcUnspec
		c.MatrixCoefficients = mcUnspec
	}
	switch {
	case c.MonoChrome:
		c.ColorRange = r.flag()
		c.SubsamplingX, c.SubsamplingY = true, true
		return nil
	case c.ColorPrimaries == cpBT709 && c.TransferCharacteristics == tcSRGB && c.MatrixCoefficients == mcIdentity:
		c.ColorRange = true
	default:
		c.ColorRange = r.flag()
		switch {
		case profile == 0:
			c.SubsamplingX, c.SubsamplingY = true, true
		case profile == 1:
		case c.BitDepth == 12:
			c.SubsamplingX = r.flag()
			if c.SubsamplingX {
				c.SubsamplingY = r.flag()
			}
		default:
			c.SubsamplingX = true
		}
		if c.SubsamplingX && c.SubsamplingY {
			c.ChromaSamplePosition = uint8(r.f(2))
		}
	}
	c.SeparateUVDeltaQ = r.flag()
	if c.MatrixCoefficients == mcIdentity && (c.SubsamplingX || c.SubsamplingY) {
		return FormatError("MC_IDENTITY with chroma subsampling")
	}
	return nil
}

// AppendSequenceHeader appends the payload of a sequence header OBU for s,
// with its trailing bits. It returns a FormatError, and dst unchanged,
// if s is not a header that ParseSequenceHeader returns, so that
// ParseSequenceHeader reads back exactly s; it checks by reading back
// what it writes.
func AppendSequenceHeader(dst []byte, s *SequenceHeader) ([]byte, error) {
	bad := FormatError("sequence header to write: not a header that ParseSequenceHeader returns")
	if len(s.OperatingPoints) < 1 || len(s.OperatingPoints) > 32 {
		return dst, bad
	}
	n := len(dst)
	w := &bitWriter{buf: dst, nbits: n * 8}
	s.write(w)
	w.trailingBits()
	if got, err := ParseSequenceHeader(w.buf[n:]); err != nil || !reflect.DeepEqual(got, s) {
		return dst[:n], bad
	}
	return w.buf, nil
}

// write writes sequence_header_obu() for s, without its trailing bits
// and without checking it. s has at least one operating point.
func (s *SequenceHeader) write(w *bitWriter) {
	w.f(3, uint32(s.Profile))
	w.flag(s.StillPicture)
	w.flag(s.ReducedStillPictureHeader)
	if s.ReducedStillPictureHeader {
		w.f(5, uint32(s.OperatingPoints[0].SeqLevelIdx))
	} else {
		w.flag(s.TimingInfoPresent)
		if s.TimingInfoPresent {
			t := &s.TimingInfo
			w.f(32, t.NumUnitsInDisplayTick)
			w.f(32, t.TimeScale)
			w.flag(t.EqualPictureInterval)
			if t.EqualPictureInterval {
				w.uvlc(uint32(t.NumTicksPerPicture - 1))
			}
			w.flag(s.DecoderModelInfoPresent)
			if s.DecoderModelInfoPresent {
				d := &s.DecoderModelInfo
				w.f(5, uint32(d.BufferDelayLength-1))
				w.f(32, d.NumUnitsInDecodingTick)
				w.f(5, uint32(d.BufferRemovalTimeLength-1))
				w.f(5, uint32(d.FramePresentationTimeLength-1))
			}
		}
		w.flag(s.InitialDisplayDelayPresent)
		w.f(5, uint32(len(s.OperatingPoints)-1))
		for _, op := range s.OperatingPoints {
			w.f(12, uint32(op.IDC))
			w.f(5, uint32(op.SeqLevelIdx))
			if op.SeqLevelIdx > 7 {
				w.f(1, uint32(op.SeqTier))
			}
			if s.DecoderModelInfoPresent {
				w.flag(op.DecoderModelPresent)
				if op.DecoderModelPresent {
					n := s.DecoderModelInfo.BufferDelayLength
					w.f(n, op.Parameters.DecoderBufferDelay)
					w.f(n, op.Parameters.EncoderBufferDelay)
					w.flag(op.Parameters.LowDelayMode)
				}
			}
			if s.InitialDisplayDelayPresent {
				w.flag(op.InitialDisplayDelayPresent)
				if op.InitialDisplayDelayPresent {
					w.f(4, uint32(op.InitialDisplayDelay-1))
				}
			}
		}
	}
	w.f(4, uint32(s.FrameWidthBits-1))
	w.f(4, uint32(s.FrameHeightBits-1))
	w.f(s.FrameWidthBits, uint32(s.MaxFrameWidth-1))
	w.f(s.FrameHeightBits, uint32(s.MaxFrameHeight-1))
	if !s.ReducedStillPictureHeader {
		w.flag(s.FrameIDNumbersPresent)
	}
	if s.FrameIDNumbersPresent {
		w.f(4, uint32(s.DeltaFrameIDLength-2))
		w.f(3, uint32(s.AdditionalFrameIDLength-1))
	}
	w.flag(s.Use128x128Superblock)
	w.flag(s.EnableFilterIntra)
	w.flag(s.EnableIntraEdgeFilter)
	if !s.ReducedStillPictureHeader {
		w.flag(s.EnableInterintraCompound)
		w.flag(s.EnableMaskedCompound)
		w.flag(s.EnableWarpedMotion)
		w.flag(s.EnableDualFilter)
		w.flag(s.EnableOrderHint)
		if s.EnableOrderHint {
			w.flag(s.EnableJntComp)
			w.flag(s.EnableRefFrameMVs)
		}
		w.flag(s.SeqForceScreenContentTools == selectScreenContentTools)
		if s.SeqForceScreenContentTools != selectScreenContentTools {
			w.f(1, uint32(s.SeqForceScreenContentTools))
		}
		if s.SeqForceScreenContentTools > 0 {
			w.flag(s.SeqForceIntegerMV == selectIntegerMV)
			if s.SeqForceIntegerMV != selectIntegerMV {
				w.f(1, uint32(s.SeqForceIntegerMV))
			}
		}
		if s.EnableOrderHint {
			w.f(3, uint32(s.OrderHintBits-1))
		}
	}
	w.flag(s.EnableSuperres)
	w.flag(s.EnableCDEF)
	w.flag(s.EnableRestoration)
	s.ColorConfig.write(w, s.Profile)
	w.flag(s.FilmGrainParamsPresent)
}

func (c *ColorConfig) write(w *bitWriter, profile uint8) {
	w.flag(c.BitDepth > 8)
	if profile == 2 && c.BitDepth > 8 {
		w.flag(c.BitDepth == 12)
	}
	if profile != 1 {
		w.flag(c.MonoChrome)
	}
	w.flag(c.ColorDescriptionPresent)
	if c.ColorDescriptionPresent {
		w.f(8, uint32(c.ColorPrimaries))
		w.f(8, uint32(c.TransferCharacteristics))
		w.f(8, uint32(c.MatrixCoefficients))
	}
	switch {
	case c.MonoChrome:
		w.flag(c.ColorRange)
		return
	case c.srgbIdentity():
	default:
		w.flag(c.ColorRange)
		if profile == 2 && c.BitDepth == 12 {
			w.flag(c.SubsamplingX)
			if c.SubsamplingX {
				w.flag(c.SubsamplingY)
			}
		}
		if c.SubsamplingX && c.SubsamplingY {
			w.f(2, uint32(c.ChromaSamplePosition))
		}
	}
	w.flag(c.SeparateUVDeltaQ)
}

// srgbIdentity reports the code points for which color_config codes
// neither color_range nor the subsampling.
func (c *ColorConfig) srgbIdentity() bool {
	return c.ColorPrimaries == cpBT709 && c.TransferCharacteristics == tcSRGB && c.MatrixCoefficients == mcIdentity
}

// sameSequence reports whether the sequence headers a and b are the same
// but for operating_parameters_info() (Section 5.5.5), which Section 7.5
// lets change between the copies of the sequence header in a coded video
// sequence.
func sameSequence(a, b *SequenceHeader) bool {
	if len(a.OperatingPoints) != len(b.OperatingPoints) {
		return false
	}
	a2, b2 := *a, *b
	a2.OperatingPoints, b2.OperatingPoints = slices.Clone(a.OperatingPoints), slices.Clone(b.OperatingPoints)
	for i := range a2.OperatingPoints {
		a2.OperatingPoints[i].Parameters, b2.OperatingPoints[i].Parameters = OperatingParameters{}, OperatingParameters{}
	}
	return reflect.DeepEqual(&a2, &b2)
}
