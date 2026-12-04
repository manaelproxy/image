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

import "manael.org/x/image/internal/ycbcr"

// maxFrameSamples is the most luma samples, UpscaledWidth ×
// FrameHeight, of a frame that streamDecoder decodes. The levels of
// Annex A allow at most 35651584, MaxPicSize of levels 6.0 to 6.3, but
// seq_level_idx 31 sets no limit, and the Argon conformance suite codes
// frames of up to 40468480 samples at it. The limit allows them with
// room to spare, and bounds what a frame allocates however large a frame
// the sequence header allows.
const maxFrameSamples = 1 << 26

// refSlot is one reference frame slot as the frame headers read it:
// what the reference frame update process of Section 7.20 saves in it
// from the header of a frame, and RefValid.
type refSlot struct {
	valid   bool   // RefValid
	frameID uint32 // RefFrameId
	// orderHint is RefOrderHint, which a shown key frame resets to 0
	// in every slot.
	orderHint uint32
	// showable is showable_frame of the frame, which show_existing_frame
	// requires (Section 6.8.2). It is cleared once a key frame has been
	// shown with show_existing_frame, which may show it only once.
	showable bool
	// seq is the sequence header the frame was decoded with, whose
	// colour configuration gives RefBitDepth, RefSubsamplingX and
	// RefSubsamplingY.
	seq *SequenceHeader
	// hdr is the header of the frame, which gives RefFrameType, the
	// sizes from RefUpscaledWidth to RefMiRows, SavedOrderHints as its
	// OrderHints, SavedGmParams, and what save_grain_params(),
	// save_loop_filter_params() and save_segmentation_params() save. The
	// slots that one frame refreshes share it, and nothing changes it
	// once saved. It is nil until a frame is saved in the slot, which is
	// valid only once one is.
	hdr *FrameHeader
}

// refState is the state of the reference frames that the frame headers
// of a stream read and update: the eight slots and PrevFrameID. It
// depends on the frame headers alone, so the headers of a stream are
// parsed with it before any tile is decoded.
type refState struct {
	slots [numRefFrames]refSlot
	// started is set once a frame has been saved, from when
	// current_frame_id is checked against PrevFrameID, and frameID is
	// current_frame_id of the last frame read or shown as a key frame,
	// which the next frame header takes as PrevFrameID.
	started bool
	frameID uint32
}

// showExisting checks the frame header f with show_existing_frame
// against the slot it shows, as Section 6.8.2 requires, and sets the
// fields of f that the frame shown gives: frame_type, the
// refresh_frame_flags of a key frame, which the reference frame loading
// process of Section 7.21 loads and the reference frame update process
// saves into every slot, and the film grain parameters that
// load_grain_params() loads.
func (s *refState) showExisting(seq *SequenceHeader, f *FrameHeader) error {
	ref := &s.slots[f.FrameToShowMapIdx]
	switch {
	case !ref.valid:
		return FormatError("show_existing_frame of a slot that holds no valid frame")
	case seq.FrameIDNumbersPresent && f.DisplayFrameID != ref.frameID:
		return FormatError("display_frame_id that differs from RefFrameId")
	case !ref.showable:
		return FormatError("show_existing_frame of a frame that is not showable")
	}
	f.FrameType = ref.hdr.FrameType
	if f.FrameType == KeyFrame {
		f.RefreshFrameFlags = 0xff
	}
	if seq.FilmGrainParamsPresent {
		f.FilmGrain = ref.hdr.FilmGrain
	}
	return nil
}

// markRefFrames checks current_frame_id of the frame f against
// PrevFrameID, as Section 6.8.2 requires of a frame other than a shown
// key frame, and marks the slots too far in the past for the frame id
// mechanism invalid, as mark_ref_frames() does (Section 5.9.4).
func (s *refState) markRefFrames(seq *SequenceHeader, f *FrameHeader) error {
	idLen := seq.AdditionalFrameIDLength + seq.DeltaFrameIDLength
	id := f.CurrentFrameID
	if (f.FrameType != KeyFrame || !f.ShowFrame) && s.started {
		diff := id - s.frameID
		if id <= s.frameID {
			diff += 1 << idLen
		}
		if id == s.frameID || diff >= 1<<(idLen-1) {
			return FormatError("current_frame_id too far from that of the previous frame")
		}
	}
	s.frameID = id
	diffLen := seq.DeltaFrameIDLength
	for i := range s.slots {
		r := &s.slots[i]
		if id > 1<<diffLen {
			if r.frameID > id || r.frameID < id-1<<diffLen {
				r.valid = false
			}
		} else if r.frameID > id && r.frameID < 1<<idLen+id-1<<diffLen {
			r.valid = false
		}
	}
	return nil
}

// save applies to s what the reference frame update process of Section
// 7.20 saves of the frame f, of the sequence header seq: into the slots
// that refresh_frame_flags selects, or, for show_existing_frame of a key
// frame, the slot shown, loaded by the reference frame loading process
// of Section 7.21, into every slot.
func (s *refState) save(seq *SequenceHeader, f *FrameHeader) {
	if f.ShowExistingFrame {
		if f.FrameType != KeyFrame {
			return
		}
		ref := s.slots[f.FrameToShowMapIdx]
		ref.showable = false
		s.frameID = ref.frameID
		for i := range s.slots {
			s.slots[i] = ref
		}
		return
	}
	s.started = true
	ref := refSlot{valid: true, frameID: f.CurrentFrameID, orderHint: f.OrderHint, showable: f.ShowableFrame, seq: seq, hdr: f}
	for i := range s.slots {
		if f.RefreshFrameFlags>>i&1 != 0 {
			s.slots[i] = ref
		}
	}
}

// refFrame is what streamDecoder keeps of the frame in one slot: what
// the reference frame update process saves of its decoding, and the
// sequence header and the frame header it was decoded with. The slots
// that one frame refreshes share it, and nothing writes to what it
// holds once saved.
type refFrame struct {
	// seq is the sequence header of the frame, whose colour
	// configuration the film grain synthesis takes the matrix
	// coefficients from.
	seq *SequenceHeader
	// hdr is the header of the frame, which gives RefMiCols, RefMiRows
	// and RefFrameType.
	hdr *FrameHeader
	// planes is FrameStore, RefUpscaledWidth × RefFrameHeight luma
	// samples.
	planes *ycbcr.Planes
	// cdf holds the CDFs that save_cdfs() saves.
	cdf *cdfs
	// segmentIDs is SavedSegmentIds, or nil where it is 0 everywhere.
	segmentIDs []uint8
	// mvs is SavedRefFrames and SavedMvs, as savedMotionField returns
	// them, nil for an intra frame.
	mvs []savedMV
	// savedOrderHints is SavedOrderHints, the OrderHints that the frame
	// was decoded with.
	savedOrderHints [totalRefsPerFrame]uint32
}

// streamDecoder is the decoding process of Section 7 over the temporal
// units of a coded video sequence, or of several, for the frames of the
// Main profile whose blocks are intra or predicted by a translation from
// one reference frame, of the frame's size or of another: key frames and
// intra-only frames, inter and switch frames, shown or not, and
// show_existing_frame. It holds the sequence header in force, the state
// of the reference frames that the frame headers read, and the frames
// that the reference frame update process saves and the reference frame
// loading process reads back.
type streamDecoder struct {
	seq    *SequenceHeader
	hdrs   refState
	frames [numRefFrames]refFrame
	// orderHints is OrderHints as the frames before leave it, which an
	// intra frame other than a shown key frame neither sets nor resets,
	// so that it saves those of the frame before it as SavedOrderHints.
	orderHints [totalRefsPerFrame]uint32
	// samples, if not 0, is the most luma samples of a frame that the
	// decoder decodes, rather than maxFrameSamples, so that the fuzz
	// target can bound what a frame allocates more tightly.
	samples uint64
	// uses, if not nil, counts what the frames decoded use of the tools
	// that intraToolUse counts.
	uses *intraToolUse
}

// maxSamples returns the most luma samples of a frame that d decodes.
func (d *streamDecoder) maxSamples() uint64 {
	if d.samples != 0 {
		return d.samples
	}
	return maxFrameSamples
}

// decodeTemporalUnit decodes the temporal unit data, its OBUs in the low
// overhead bitstream format of Section 5.2, and returns the frames that
// the output process of Section 7.18 outputs, in order: each frame with
// show_frame or show_existing_frame, with film grain added if its
// parameters apply it. A frame without film grain shares its samples
// with the reference frames it is saved into, and must not be changed.
//
// A frame that uses a feature that the tile syntax does not decode
// returns an UnsupportedError, and a stream that breaks a requirement of
// the reference frames, such as showing a slot that holds no valid
// frame, a FormatError. Either leaves the decoder in an unspecified
// state.
func (d *streamDecoder) decodeTemporalUnit(data []byte) ([]*ycbcr.Planes, error) {
	return d.decodeUnit(data, false)
}

// decodeUnit is decodeTemporalUnit, which with one returns, once the
// frame headers are parsed and before any tile is decoded, a FormatError
// for a unit that shows no frame and an UnsupportedError for one that
// shows more than one.
func (d *streamDecoder) decodeUnit(data []byte, one bool) ([]*ycbcr.Planes, error) {
	tu, err := parseTemporalUnit(data, d.seq, &d.hdrs, false)
	if err != nil {
		return nil, err
	}
	if one {
		shown := 0
		for i := range tu.Frames {
			if h := tu.Frames[i].Header; h.ShowFrame || h.ShowExistingFrame {
				shown++
			}
		}
		switch {
		case shown == 0:
			return nil, FormatError("temporal unit that shows no frame")
		case shown > 1:
			return nil, UnsupportedError("temporal unit that shows more than one frame")
		}
	}
	d.seq = tu.Sequence
	var out []*ycbcr.Planes
	for i := range tu.Frames {
		fr := &tu.Frames[i]
		var p *ycbcr.Planes
		if fr.Header.ShowExistingFrame {
			p = d.showExisting(fr.Header)
		} else {
			p, err = d.decode(fr)
		}
		if err != nil {
			return nil, err
		}
		if p != nil {
			out = append(out, p)
		}
	}
	return out, nil
}

// showExisting returns the output of Section 7.18 for the frame header
// hdr with show_existing_frame, which the parser has checked and given
// the film grain parameters of the frame shown. A key frame is loaded by
// the reference frame loading process of Section 7.21 and saved into
// every slot by the reference frame update process of Section 7.20, as
// its refresh_frame_flags is allFrames; the loading process loads
// OrderHints from SavedOrderHints.
func (d *streamDecoder) showExisting(hdr *FrameHeader) *ycbcr.Planes {
	ref := d.frames[hdr.FrameToShowMapIdx]
	out := ref.planes
	if d.seq.FilmGrainParamsPresent && hdr.FilmGrain.ApplyGrain {
		out = synthesizeGrain(&hdr.FilmGrain, &ref.seq.ColorConfig, ref.planes)
	}
	if hdr.FrameType == KeyFrame {
		d.orderHints = ref.savedOrderHints
		for i := range d.frames {
			d.frames[i] = ref
		}
	}
	return out
}

// decode decodes the frame fr: it decodes the tiles, against what
// inputs gives of the reference frames, and applies the decode frame
// wrapup process of Section 7.4, saves the frame into the slots that
// refresh_frame_flags selects with the reference frame update process of
// Section 7.20, and returns the output of Section 7.18 if it is shown,
// or nil.
func (d *streamDecoder) decode(fr *Frame) (*ycbcr.Planes, error) {
	seq, hdr := d.seq, fr.Header
	if err := checkDecodable(seq, hdr, d.maxSamples()); err != nil {
		return nil, err
	}
	in, err := d.inputs(hdr)
	if err != nil {
		return nil, err
	}
	// uncompressed_header() sets OrderHints for an inter frame and resets
	// it for a shown key frame (Section 5.9.2).
	if !hdr.frameIsIntra() || hdr.FrameType == KeyFrame && hdr.ShowFrame {
		d.orderHints = hdr.OrderHints
	}
	f, err := decodeFrame(seq, hdr, fr.Tiles, decodeParams{in: in, uses: d.uses})
	if err != nil {
		return nil, err
	}
	ref := refFrame{
		seq: seq, hdr: hdr, planes: f.planes(hdr.UpscaledWidth, hdr.FrameHeight),
		cdf: f.frameCDFs(), segmentIDs: f.savedSegmentIDs(),
		mvs: f.savedMotionField(), savedOrderHints: d.orderHints,
	}
	for i := range d.frames {
		if hdr.RefreshFrameFlags>>i&1 != 0 {
			d.frames[i] = ref
		}
	}
	if !hdr.ShowFrame {
		return nil, nil
	}
	return f.output(), nil
}

// inputs returns what the frame hdr reads of the frames that d holds:
// the CDFs that load_cdfs() loads and the PrevSegmentIds that
// load_previous_segment_ids() loads from the frame of primary_ref_frame
// (Section 6.8.2), the samples of each reference frame of an inter
// frame, and the MotionFieldMvs that the motion field estimation
// process of Section 7.9 projects from them for a frame with
// use_ref_frame_mvs. The parser has checked that each slot they come
// from holds a valid frame of the colour configuration of the frame;
// one that the decoder has not decoded, after an error, is a
// FormatError.
func (d *streamDecoder) inputs(hdr *FrameHeader) (*frameInputs, error) {
	in := new(frameInputs)
	if hdr.frameIsIntra() {
		return in, nil
	}
	cc := &d.seq.ColorConfig
	for i, idx := range hdr.RefFrameIdx {
		p := d.frames[idx].planes
		if p == nil || p.BitDepth != cc.BitDepth || p.Monochrome != cc.MonoChrome {
			return nil, FormatError("reference frame that was not decoded")
		}
		in.refPlanes[i] = p
	}
	if hdr.UseRefFrameMVs {
		var refs [refsPerFrame]*refFrame
		for i, idx := range hdr.RefFrameIdx {
			refs[i] = &d.frames[idx]
		}
		in.motionField = estimateMotionField(d.seq, hdr, &refs)
	}
	if hdr.PrimaryRefFrame != primaryRefNone {
		prev := &d.frames[hdr.RefFrameIdx[hdr.PrimaryRefFrame]]
		in.cdf = loadCDFs(prev.cdf)
		if hdr.Segmentation.Enabled && prev.hdr.MiCols == hdr.MiCols && prev.hdr.MiRows == hdr.MiRows {
			in.prevSegmentIDs = prev.segmentIDs
		}
	}
	return in, nil
}
