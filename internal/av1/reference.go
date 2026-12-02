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

// refFrame is one reference frame slot: what the reference frame update
// process of Section 7.20 saves in it and the decoding of an intra frame
// or of show_existing_frame reads back. An intra frame reads none of the
// CDFs, the motion vectors, the segmentation or the loop filter deltas
// that the process also saves, since its primary_ref_frame is
// PRIMARY_REF_NONE (Section 5.9.2), so they are not kept.
type refFrame struct {
	valid     bool      // RefValid
	frameID   uint32    // RefFrameId
	frameType FrameType // RefFrameType
	orderHint uint32    // RefOrderHint
	// showable is showable_frame of the frame, which show_existing_frame
	// requires (Section 6.8.2). It is cleared once a key frame has been
	// shown with show_existing_frame, which may show it only once.
	showable bool
	// seq is the sequence header the frame was decoded with, whose
	// colour configuration gives RefBitDepth, RefSubsamplingX and
	// RefSubsamplingY, and the film grain synthesis its matrix
	// coefficients.
	seq *SequenceHeader
	// grain is what save_grain_params() saves.
	grain FilmGrainParams
	// planes is FrameStore, RefUpscaledWidth × RefFrameHeight luma
	// samples. The slots that one frame refreshes share them, and
	// nothing writes to them once saved.
	planes *ycbcr.Planes
}

// streamDecoder is the decoding process of Section 7 over the temporal
// units of a coded video sequence, or of several, for the intra frames
// of the Main profile: key frames and intra-only frames, shown or not,
// and show_existing_frame. It holds the sequence header in force and the
// reference frames that the reference frame update process saves and
// the reference frame loading process reads back.
type streamDecoder struct {
	seq  *SequenceHeader
	refs [numRefFrames]refFrame
	// started is set once a frame has been decoded, from when
	// current_frame_id is checked against PrevFrameID, and frameID is
	// current_frame_id of the last frame decoded or shown as a key
	// frame, which the next frame header takes as PrevFrameID.
	started bool
	frameID uint32
	// samples, if not 0, is the most luma samples of a frame that the
	// decoder decodes, rather than maxFrameSamples, so that the fuzz
	// target can bound what a frame allocates more tightly.
	samples uint64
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
// A frame that uses a feature that the tile syntax does not decode, an
// inter frame among them, returns an UnsupportedError, and a stream
// that breaks a requirement of the reference frames, such as showing a
// slot that holds no valid frame, a FormatError. Either leaves the
// decoder in an unspecified state.
func (d *streamDecoder) decodeTemporalUnit(data []byte) ([]*ycbcr.Planes, error) {
	tu, err := ParseTemporalUnit(data, d.seq)
	if err != nil {
		return nil, err
	}
	d.seq = tu.Sequence
	var out []*ycbcr.Planes
	for i := range tu.Frames {
		fr := &tu.Frames[i]
		var p *ycbcr.Planes
		if fr.Header.ShowExistingFrame {
			p, err = d.showExisting(fr.Header)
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

// showExisting decodes the frame header hdr with show_existing_frame
// (Section 5.9.2): it checks the requirements of Section 6.8.2 on the
// frame to show, loads its film grain parameters with
// load_grain_params(), and returns the output of Section 7.18 for it. A
// key frame is loaded by the reference frame loading process of Section
// 7.21 and saved into every slot by the reference frame update process
// of Section 7.20, as its refresh_frame_flags is allFrames.
func (d *streamDecoder) showExisting(hdr *FrameHeader) (*ycbcr.Planes, error) {
	ref := d.refs[hdr.FrameToShowMapIdx]
	if !ref.valid {
		return nil, FormatError("show_existing_frame of a slot that holds no valid frame")
	}
	if d.seq.FrameIDNumbersPresent && hdr.DisplayFrameID != ref.frameID {
		return nil, FormatError("display_frame_id that differs from RefFrameId")
	}
	if !ref.showable {
		return nil, FormatError("show_existing_frame of a frame that is not showable")
	}
	out := ref.planes
	if d.seq.FilmGrainParamsPresent && ref.grain.ApplyGrain {
		out = synthesizeGrain(&ref.grain, &ref.seq.ColorConfig, ref.planes)
	}
	if ref.frameType == KeyFrame {
		ref.showable = false
		d.frameID = ref.frameID
		for i := range d.refs {
			d.refs[i] = ref
		}
	}
	return out, nil
}

// decode decodes the frame fr, a key frame or an intra-only frame: it
// updates RefValid as uncompressed_header() does (Section 5.9.2),
// decodes the tiles and applies the decode frame wrapup process of
// Section 7.4, saves the frame into the slots that refresh_frame_flags
// selects with the reference frame update process of Section 7.20, and
// returns the output of Section 7.18 if it is shown, or nil.
func (d *streamDecoder) decode(fr *Frame) (*ycbcr.Planes, error) {
	seq, hdr := d.seq, fr.Header
	cc := &seq.ColorConfig
	if cc.BitDepth > 10 || !cc.MonoChrome && (!cc.SubsamplingX || !cc.SubsamplingY) {
		return nil, UnsupportedError("frame other than 8-bit or 10-bit 4:2:0 or monochrome")
	}
	if uint64(hdr.UpscaledWidth)*uint64(hdr.FrameHeight) > d.maxSamples() {
		return nil, UnsupportedError("frame of more luma samples than the decoder decodes")
	}
	keyShown := hdr.FrameType == KeyFrame && hdr.ShowFrame
	if keyShown {
		for i := range d.refs {
			d.refs[i].valid, d.refs[i].orderHint = false, 0
		}
	}
	if seq.FrameIDNumbersPresent {
		if err := d.markRefFrames(hdr, keyShown); err != nil {
			return nil, err
		}
	}
	if hdr.RefOrderHintPresent {
		for i, hint := range hdr.RefOrderHint {
			if hint != d.refs[i].orderHint {
				d.refs[i].valid = false
			}
		}
	}
	f, err := decodeFrame(seq, hdr, fr.Tiles, decodeParams{})
	if err != nil {
		return nil, err
	}
	d.started = true
	ref := refFrame{
		valid: true, frameID: hdr.CurrentFrameID, frameType: hdr.FrameType, orderHint: hdr.OrderHint,
		showable: hdr.ShowableFrame, seq: seq, planes: f.planes(hdr.UpscaledWidth, hdr.FrameHeight),
	}
	if seq.FilmGrainParamsPresent {
		ref.grain = hdr.FilmGrain
	}
	for i := range d.refs {
		if hdr.RefreshFrameFlags>>i&1 != 0 {
			d.refs[i] = ref
		}
	}
	if !hdr.ShowFrame {
		return nil, nil
	}
	return f.output(), nil
}

// markRefFrames checks current_frame_id of the frame hdr against
// PrevFrameID, as Section 6.8.2 requires of a frame other than a shown
// key frame, and marks the slots too far in the past for the frame id
// mechanism invalid, as mark_ref_frames() does (Section 5.9.4).
func (d *streamDecoder) markRefFrames(hdr *FrameHeader, keyShown bool) error {
	idLen := d.seq.AdditionalFrameIDLength + d.seq.DeltaFrameIDLength
	id := hdr.CurrentFrameID
	if !keyShown && d.started {
		diff := id - d.frameID
		if id <= d.frameID {
			diff += 1 << idLen
		}
		if id == d.frameID || diff >= 1<<(idLen-1) {
			return FormatError("current_frame_id too far from that of the previous frame")
		}
	}
	d.frameID = id
	diffLen := d.seq.DeltaFrameIDLength
	for i := range d.refs {
		r := &d.refs[i]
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
