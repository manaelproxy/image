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
	"errors"
	"strings"
	"testing"

	"manael.org/x/image/internal/ycbcr"
)

// codedFrame is a frame that encode coded, whose tiles a test writes
// again under a header of its own: a key frame or an intra-only frame,
// shown or not, which the tile syntax decodes alike.
type codedFrame struct {
	hdr   *FrameHeader
	tiles [][]byte
	// want is what the frame decodes to, before any film grain.
	want *ycbcr.Planes
}

// codedFrames encodes n distinct 40 × 24 images and returns a sequence
// header for them without reduced_still_picture_header, changed by
// mutate, and the frames.
func codedFrames(t testing.TB, n int, mutate func(*SequenceHeader)) (*SequenceHeader, []codedFrame) {
	t.Helper()
	var seq *SequenceHeader
	frames := make([]codedFrame, n)
	for i := range frames {
		e, err := encode(fuzzImage(40, 24, false, []byte{byte(17 * i), 200, byte(90 + i), 3}), encodeParams{baseQIdx: testBaseQIdx})
		if err != nil {
			t.Fatal(err)
		}
		tu, err := ParseTemporalUnit(e.Data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if seq == nil {
			s := *tu.Sequence
			s.StillPicture, s.ReducedStillPictureHeader = false, false
			mutate(&s)
			seq = &s
		}
		fr := &tu.Frames[0]
		for _, tile := range fr.Tiles {
			frames[i].tiles = append(frames[i].tiles, tile.Data)
		}
		f, err := decodeFrame(seq, fr.Header, fr.Tiles, decodeParams{})
		if err != nil {
			t.Fatal(err)
		}
		frames[i].hdr, frames[i].want = fr.Header, f.planes(40, 24)
	}
	return seq, frames
}

// frameOpts are the header fields of a frame of a reference test that
// differ from frame to frame.
type frameOpts struct {
	typ           FrameType
	show          bool
	showable      bool // Of a frame that is not shown.
	refresh       uint8
	id, orderHint uint32
	refOrderHint  [numRefFrames]uint32
	grain         FilmGrainParams
}

// header returns the header of the frame c that frame writes for seq
// with the header fields o.
func (c codedFrame) header(seq *SequenceHeader, o frameOpts) *FrameHeader {
	h := *c.hdr
	h.FrameType, h.ShowFrame, h.ShowableFrame = o.typ, o.show, o.showable
	if o.show {
		h.ShowableFrame = o.typ != KeyFrame
	}
	h.ErrorResilientMode = o.typ == KeyFrame && o.show
	h.RefreshFrameFlags = o.refresh
	if o.typ == KeyFrame && o.show {
		h.RefreshFrameFlags = 0xff
	}
	h.DisableFrameEndUpdateCDF = true
	h.CurrentFrameID, h.OrderHint = o.id, o.orderHint
	if seq.EnableOrderHint && h.RefreshFrameFlags != 0xff {
		h.ErrorResilientMode = true
		h.RefOrderHintPresent, h.RefOrderHint = true, o.refOrderHint
	}
	if seq.FilmGrainParamsPresent && (h.ShowFrame || h.ShowableFrame) {
		h.FilmGrain = o.grain
	}
	return &h
}

// frame returns a unit builder step that writes the frame c as a frame
// OBU of seq with the header fields o, after a temporal delimiter and
// the sequence header if it starts the temporal unit.
func (c codedFrame) frame(seq *SequenceHeader, o frameOpts) func(*unitBuilder) {
	h := c.header(seq, o)
	return func(b *unitBuilder) {
		if len(b.data) == 0 {
			b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil).seq(seq)
		}
		b.frame(seq, OBUHeader{}, h, c.tiles)
	}
}

// inter returns a unit builder step that writes a shown inter frame of
// seq, of the size and with the tiles of c, as a frame OBU after a
// temporal delimiter if it starts the temporal unit. It predicts from
// slots 0 to 6, with the primary reference frame LAST_FRAME, against the
// reference frames that saving the headers prior leaves, and mutate, if
// not nil, changes its header.
func (c codedFrame) inter(seq *SequenceHeader, mutate func(*FrameHeader), prior ...*FrameHeader) func(*unitBuilder) {
	return func(b *unitBuilder) {
		var refs refState
		for _, p := range prior {
			refs.save(seq, p)
		}
		h := *c.hdr
		h.FrameType, h.ShowFrame, h.ShowableFrame, h.ErrorResilientMode = InterFrame, true, true, false
		h.PrimaryRefFrame, h.RefreshFrameFlags, h.DisableFrameEndUpdateCDF = 0, 0, true
		h.RefFrameIdx = [refsPerFrame]uint8{0, 1, 2, 3, 4, 5, 6}
		h.InterpolationFilter = Switchable
		if mutate != nil {
			mutate(&h)
		}
		if len(b.data) == 0 {
			b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil)
		}
		b.interFrame(seq, &h, c.tiles, &refs)
	}
}

// showExisting returns a unit builder step that writes a frame header
// OBU of seq with show_existing_frame, of the slot idx and with
// display_frame_id id, after a temporal delimiter if it starts the
// temporal unit.
func showExisting(seq *SequenceHeader, idx int, id uint32) func(*unitBuilder) {
	return func(b *unitBuilder) {
		var w bitWriter
		w.flag(true)
		w.f(3, uint32(idx))
		if seq.FrameIDNumbersPresent {
			w.f(seq.AdditionalFrameIDLength+seq.DeltaFrameIDLength, id)
		}
		w.trailingBits()
		if len(b.data) == 0 {
			b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil)
		}
		b.obu(OBUHeader{Type: OBUFrameHeader}, w.buf)
	}
}

// testGrain returns film grain parameters with the grain seed seed,
// which add grain to luma and to chroma, scaled from luma.
func testGrain(seed uint16) FilmGrainParams {
	return FilmGrainParams{
		ApplyGrain: true, UpdateGrain: true, GrainSeed: seed,
		NumYPoints: 2, PointYValue: [maxYPoints]uint8{0, 255}, PointYScaling: [maxYPoints]uint8{90, 120},
		ChromaScalingFromLuma: true, ScalingShift: 8, ARCoeffLag: 1, ARCoeffShift: 7,
		ARCoeffsY: [maxARCoeffsY]int8{3, -5, 7, 9}, OverlapFlag: true,
	}
}

// streamCase is a stream of temporal units for streamDecoder, with what
// it outputs and how its last unit fails, if it does.
type streamCase struct {
	name  string
	units []func(*unitBuilder)
	want  []*ycbcr.Planes
	// err is the error of the last unit, or nil.
	err error
}

// data returns the temporal units of the stream c.
func (c *streamCase) data(tb testing.TB) [][]byte {
	units := make([][]byte, len(c.units))
	for i, unit := range c.units {
		u := &unitBuilder{t: tb}
		unit(u)
		units[i] = u.data
	}
	return units
}

// streamCases returns streams of key frames and intra-only frames, shown
// at once or with show_existing_frame, of inter frames, compound and
// inter-intra prediction among them, and of frames that break the
// requirements of Section 6.8.2 on the frames that show_existing_frame
// shows and on the frame ids.
func streamCases(tb testing.TB) []streamCase {
	seq, fr := codedFrames(tb, 3, func(*SequenceHeader) {})
	idSeq := *seq
	idSeq.FrameIDNumbersPresent, idSeq.DeltaFrameIDLength, idSeq.AdditionalFrameIDLength = true, 2, 3
	hintSeq := *seq
	hintSeq.EnableOrderHint, hintSeq.OrderHintBits = true, 3
	grainSeq := *seq
	grainSeq.FilmGrainParamsPresent = true
	a, b, c := fr[0], fr[1], fr[2]
	g, g2 := testGrain(1234), testGrain(777)
	grained := func(g FilmGrainParams, p *ycbcr.Planes) *ycbcr.Planes {
		return synthesizeGrain(&g, &seq.ColorConfig, p)
	}
	if diffPlanes(grained(g, a.want), a.want) == "" {
		tb.Fatal("the film grain parameters leave the frame as it is")
	}
	key, intra := KeyFrame, IntraOnlyFrame
	return []streamCase{
		{"shown key frame", []func(*unitBuilder){a.frame(seq, frameOpts{typ: key, show: true})}, []*ycbcr.Planes{a.want}, nil},
		{"hidden key frame", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, showable: true, refresh: 0x08}),
			showExisting(seq, 3, 0),
		}, []*ycbcr.Planes{a.want}, nil},
		{"intra-only frames", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, show: true}),
			func(u *unitBuilder) {
				b.frame(seq, frameOpts{typ: intra, showable: true, refresh: 0x06})(u)
				c.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x01})(u)
			},
			showExisting(seq, 1, 0),
			showExisting(seq, 2, 0),
			showExisting(seq, 0, 0),
			showExisting(seq, 7, 0),
		}, []*ycbcr.Planes{a.want, c.want, b.want, b.want, c.want}, FormatError("")},
		{"intra-only frame first", []func(*unitBuilder){
			b.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x01}),
			showExisting(seq, 0, 0),
		}, []*ycbcr.Planes{b.want, b.want}, nil},
		{"slot that holds no frame", []func(*unitBuilder){
			b.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x01}),
			showExisting(seq, 1, 0),
		}, []*ycbcr.Planes{b.want}, FormatError("")},
		{"shown key frame shown again", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, show: true}),
			showExisting(seq, 0, 0),
		}, []*ycbcr.Planes{a.want}, FormatError("")},
		{"hidden key frame shown twice", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, showable: true, refresh: 0x01}),
			showExisting(seq, 0, 0),
			showExisting(seq, 0, 0),
		}, []*ycbcr.Planes{a.want}, FormatError("")},
		// Showing a key frame saves it into every slot, so that the slot
		// that held b holds it too, and it is not showable again.
		{"key frame shown into every slot", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, showable: true, refresh: 0x01}),
			b.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x02}),
			showExisting(seq, 0, 0),
			showExisting(seq, 1, 0),
		}, []*ycbcr.Planes{b.want, a.want}, FormatError("")},
		{"display_frame_id", []func(*unitBuilder){
			a.frame(&idSeq, frameOpts{typ: key, showable: true, refresh: 0x01, id: 5}),
			b.frame(&idSeq, frameOpts{typ: intra, show: true, refresh: 0x02, id: 7}),
			showExisting(&idSeq, 0, 5),
		}, []*ycbcr.Planes{b.want, a.want}, nil},
		{"display_frame_id that differs", []func(*unitBuilder){
			a.frame(&idSeq, frameOpts{typ: key, showable: true, refresh: 0x01, id: 5}),
			showExisting(&idSeq, 0, 6),
		}, nil, FormatError("")},
		{"current_frame_id repeated", []func(*unitBuilder){
			a.frame(&idSeq, frameOpts{typ: key, show: true, id: 5}),
			b.frame(&idSeq, frameOpts{typ: intra, show: true, refresh: 0x01, id: 5}),
		}, []*ycbcr.Planes{a.want}, FormatError("")},
		{"current_frame_id too far ahead", []func(*unitBuilder){
			a.frame(&idSeq, frameOpts{typ: key, show: true, id: 5}),
			b.frame(&idSeq, frameOpts{typ: intra, show: true, refresh: 0x01, id: 21}),
		}, []*ycbcr.Planes{a.want}, FormatError("")},
		{"current_frame_id wrapped", []func(*unitBuilder){
			a.frame(&idSeq, frameOpts{typ: key, show: true, id: 30}),
			b.frame(&idSeq, frameOpts{typ: intra, show: true, refresh: 0x01, id: 3}),
		}, []*ycbcr.Planes{a.want, b.want}, nil},
		// mark_ref_frames() marks a frame whose id is more than 1 <<
		// delta_frame_id_length behind invalid.
		{"frame id too far behind", []func(*unitBuilder){
			a.frame(&idSeq, frameOpts{typ: key, showable: true, refresh: 0x01, id: 1}),
			b.frame(&idSeq, frameOpts{typ: intra, show: true, refresh: 0x02, id: 7}),
			showExisting(&idSeq, 0, 1),
		}, []*ycbcr.Planes{b.want}, FormatError("")},
		{"ref_order_hint", []func(*unitBuilder){
			a.frame(&hintSeq, frameOpts{typ: key, showable: true, refresh: 0x01, orderHint: 2}),
			b.frame(&hintSeq, frameOpts{typ: intra, show: true, refresh: 0x02, orderHint: 3, refOrderHint: [numRefFrames]uint32{2}}),
			showExisting(&hintSeq, 0, 0),
		}, []*ycbcr.Planes{b.want, a.want}, nil},
		{"ref_order_hint that differs", []func(*unitBuilder){
			a.frame(&hintSeq, frameOpts{typ: key, showable: true, refresh: 0x01, orderHint: 2}),
			b.frame(&hintSeq, frameOpts{typ: intra, show: true, refresh: 0x02, orderHint: 3, refOrderHint: [numRefFrames]uint32{1}}),
			showExisting(&hintSeq, 0, 0),
		}, []*ycbcr.Planes{b.want}, FormatError("")},
		interFrames(tb),
		scaledInterFrames(tb),
		temporalInterFrames(tb).streamCase,
		compoundInterFrames(tb),
		warpedInterFrames(tb, warpedSeed),
		// The tiles of an intra frame decode to other blocks in an
		// inter frame, which end before the data.
		{"intra tiles in an inter frame", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, show: true}),
			a.inter(seq, nil, a.header(seq, frameOpts{typ: key, show: true})),
		}, []*ycbcr.Planes{a.want}, FormatError("")},
		{"inter frame of a slot that holds no frame", []func(*unitBuilder){
			b.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x01}),
			b.inter(seq, nil, b.header(seq, frameOpts{typ: intra, show: true, refresh: 0x01})),
		}, []*ycbcr.Planes{b.want}, FormatError("")},
		// The frames are saved free of film grain, and shown again with
		// the parameters, grain_seed among them, saved with them.
		{"film grain", []func(*unitBuilder){
			a.frame(&grainSeq, frameOpts{typ: key, showable: true, refresh: 0x01, grain: g}),
			b.frame(&grainSeq, frameOpts{typ: intra, show: true, refresh: 0x02, grain: g2}),
			showExisting(&grainSeq, 1, 0),
			showExisting(&grainSeq, 0, 0),
		}, []*ycbcr.Planes{grained(g2, b.want), grained(g2, b.want), grained(g, a.want)}, nil},
	}
}

// interFrames returns a stream case of a key frame and three inter
// frames, whose tiles interChooser writes, which predict with the
// frame before them as their primary reference frame.
func interFrames(tb testing.TB) streamCase {
	b := newInterStreamBuilder(tb, interSequence(40, 24, 8, false, nil), TileInfo{UniformSpacing: true}, 7)
	for i := range 3 {
		h := b.interHeader()
		h.RefreshFrameFlags = 0x02 << i
		if i > 0 {
			h.PrimaryRefFrame = uint8(i)
		}
		b.inter(h)
	}
	c := streamCase{name: "inter frames", want: b.want}
	for _, data := range b.units {
		c.units = append(c.units, func(u *unitBuilder) { u.data = append(u.data, data...) })
	}
	return c
}

// compoundInterFrames returns a stream case of a key frame and three
// inter frames, whose tiles interChooser writes with compound prediction
// and skip mode: a frame of order hint 1, a frame of order hint 6 that
// is not shown, and a frame of order hint 3 that predicts from both, so
// that its compound blocks predict from reference frames on both sides
// of it, weighted by their distances or blended by a mask among them,
// and skip mode from the nearest of each, with blocks of inter-intra
// prediction, and blocks with OBMC, coded by use_obmc in the first frame
// and by motion_mode in the last, which allows warped motion.
func compoundInterFrames(tb testing.TB) streamCase {
	seq := interSequence(48, 32, 8, false, func(s *SequenceHeader) {
		s.EnableJntComp, s.EnableMaskedCompound, s.EnableRefFrameMVs = true, true, true
		s.EnableInterintraCompound, s.EnableWarpedMotion = true, true
	})
	b := newInterStreamBuilder(tb, seq, TileInfo{UniformSpacing: true}, 20)
	h := b.interHeader()
	h.RefreshFrameFlags, h.ReferenceSelect, h.IsMotionModeSwitchable = 0x02, true, true
	b.inter(h)
	h = b.interHeader()
	h.OrderHint, h.ShowFrame, h.ShowableFrame, h.RefreshFrameFlags = 6, false, false, 0x04
	h.PrimaryRefFrame, h.ReferenceSelect, h.SkipModePresent = 1, true, true
	b.inter(h)
	h = b.interHeader()
	h.OrderHint, h.RefreshFrameFlags, h.PrimaryRefFrame = 3, 0x08, 1
	h.ReferenceSelect, h.SkipModePresent, h.UseRefFrameMVs = true, true, true
	h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
	b.inter(h)
	c := streamCase{name: "compound prediction", want: b.want}
	for _, data := range b.units {
		c.units = append(c.units, func(u *unitBuilder) { u.data = append(u.data, data...) })
	}
	return c
}

// warpedSeed is the seed of warpedInterFrames, chosen so that its
// frames code blocks of LOCALWARP whose LocalValid is 1 and 0, and
// blocks of GLOBALMV and GLOBAL_GLOBALMV warped by global motion, which
// TestWarpedStream checks.
const warpedSeed = 2

// warpedInterFrames returns a stream case of a key frame and three
// inter frames, whose tiles interChooser writes with seed, which allow
// warped motion and give their reference frames global motion of
// rotation and zoom and of affine type, so that blocks of LOCALWARP and
// of GLOBALMV and GLOBAL_GLOBALMV are predicted by the block warp
// process.
func warpedInterFrames(tb testing.TB, seed uint64) streamCase {
	const one = 1 << warpedModelPrecBits
	seq := interSequence(64, 48, 8, false, func(s *SequenceHeader) { s.EnableWarpedMotion = true })
	b := newInterStreamBuilder(tb, seq, TileInfo{UniformSpacing: true}, seed)
	for i := range 3 {
		h := b.interHeader()
		h.RefreshFrameFlags = 0x02 << i
		h.ReferenceSelect, h.IsMotionModeSwitchable, h.AllowWarpedMotion = i > 0, true, true
		h.GmType[lastFrame], h.GmParams[lastFrame] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
		h.GmType[goldenFrame], h.GmParams[goldenFrame] = Affine, [6]int32{-9 << 10, 4 << 10, one - 2*30, 2 * 7, 2 * 3, one + 2*11}
		b.inter(h)
	}
	c := streamCase{name: "warped motion", want: b.want}
	for _, data := range b.units {
		c.units = append(c.units, func(u *unitBuilder) { u.data = append(u.data, data...) })
	}
	return c
}

// scaledInterFrames returns a stream case of a key frame of 72 × 56
// samples and three inter frames of other sizes, whose tiles
// interChooser writes: one smaller than the key frame, one of its size
// coded with superres, and one between them coded with superres, so
// that each predicts from reference frames larger or smaller than
// itself, or of UpscaledWidth, which the motion vector scaling process
// scales. The last two code global motion by rotation and zoom, which
// does not warp the prediction from a reference frame that is_scaled().
func scaledInterFrames(tb testing.TB) streamCase {
	const one = 1 << warpedModelPrecBits
	seq := interSequence(72, 56, 8, false, func(s *SequenceHeader) { s.EnableSuperres = true })
	b := newInterStreamBuilder(tb, seq, TileInfo{UniformSpacing: true}, 5)
	for i, size := range []struct{ w, h, denom int }{{56, 40, superresNum}, {72, 56, 12}, {64, 48, 9}} {
		h := b.interHeader()
		h.RefreshFrameFlags = 0x02 << i
		h.FrameSizeOverride = true
		h.UpscaledWidth, h.FrameHeight, h.RenderWidth, h.RenderHeight = size.w, size.h, size.w, size.h
		h.UseSuperres, h.SuperresDenom = size.denom != superresNum, size.denom
		if i > 0 {
			for ref := lastFrame; ref <= altrefFrame; ref++ {
				h.GmType[ref], h.GmParams[ref] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
			}
		}
		derive(seq, h)
		b.inter(h)
	}
	c := streamCase{name: "inter frames of other sizes", want: b.want}
	for _, data := range b.units {
		c.units = append(c.units, func(u *unitBuilder) { u.data = append(u.data, data...) })
	}
	return c
}

// temporalStream is a stream case of inter frames with
// use_ref_frame_mvs, and the builder that wrote it.
type temporalStream struct {
	streamCase
	b *interStreamBuilder
}

// temporalInterFrames returns a stream case of a key frame and frames
// with use_ref_frame_mvs, whose tiles interChooser writes: an inter frame
// that is not shown, of order hint 6, in slot 1; an inter frame of order
// hint 2 in slot 2, which projects the motion vectors of the frame in
// slot 1 as BWDREF_FRAME and ALTREF2_FRAME, after it, but not as
// ALTREF_FRAME, past MFMV_STACK_SIZE; an intra-only frame in slot 3,
// which saves the OrderHints of the frame before it; and an inter frame
// of order hint 4, whose LAST_FRAME is the intra-only frame, whose
// motion vectors are not projected, LAST2_FRAME the frame of order hint
// 2, and BWDREF_FRAME the frame of order hint 6.
func temporalInterFrames(tb testing.TB) temporalStream {
	seq := interSequence(64, 48, 8, false, func(s *SequenceHeader) { s.EnableRefFrameMVs = true })
	b := newInterStreamBuilder(tb, seq, TileInfo{UniformSpacing: true}, 11)
	h := b.interHeader()
	h.OrderHint, h.ShowFrame, h.ShowableFrame, h.RefreshFrameFlags = 6, false, false, 0x02
	h.RefFrameIdx, h.UseRefFrameMVs = [refsPerFrame]uint8{}, true
	b.inter(h)
	h = b.interHeader()
	h.OrderHint, h.RefreshFrameFlags = 2, 0x04
	h.RefFrameIdx, h.UseRefFrameMVs = [refsPerFrame]uint8{0, 0, 0, 0, 1, 1, 1}, true
	b.inter(h)
	h = b.interHeader()
	h.FrameType, h.OrderHint, h.RefreshFrameFlags = IntraOnlyFrame, 3, 0x08
	b.inter(h)
	h = b.interHeader()
	h.OrderHint, h.RefreshFrameFlags, h.PrimaryRefFrame = 4, 0x10, 1
	h.RefFrameIdx, h.UseRefFrameMVs = [refsPerFrame]uint8{3, 2, 0, 2, 1, 0, 2}, true
	b.inter(h)
	c := streamCase{name: "temporal motion vectors", want: b.want}
	for _, data := range b.units {
		c.units = append(c.units, func(u *unitBuilder) { u.data = append(u.data, data...) })
	}
	return temporalStream{c, b}
}

// TestStreamDecoderOrderHints checks the SavedOrderHints that
// streamDecoder saves with the frames of temporalInterFrames, those of
// the frame itself for an inter frame, and for an intra-only frame those
// of the frame before it, which it neither sets nor resets, and that the
// motion field estimation process projects motion vectors there; and
// that show_existing_frame of a key frame loads OrderHints from its
// SavedOrderHints, which the frames saved into every slot keep.
func TestStreamDecoderOrderHints(t *testing.T) {
	s := temporalInterFrames(t)
	d := &s.b.d
	want := [totalRefsPerFrame]uint32{0, 0, 0, 0, 0, 6, 6, 6}
	for _, slot := range []int{2, 3} {
		if got := d.frames[slot].savedOrderHints; got != want {
			t.Errorf("slot %d saved the order hints %v, want %v", slot, got, want)
		}
	}
	if got, want := d.frames[4].savedOrderHints, [totalRefsPerFrame]uint32{0, 3, 2, 0, 2, 6, 0, 2}; got != want {
		t.Errorf("slot 4 saved the order hints %v, want %v", got, want)
	}
	var u intraToolUse
	var dec streamDecoder
	dec.uses = &u
	for i, data := range s.data(t) {
		if _, err := dec.decodeTemporalUnit(data); err != nil {
			t.Fatalf("unit %d: %v", i, err)
		}
	}
	if u.temporal == 0 {
		t.Error("no block with a motion vector from MotionFieldMvs")
	}

	hints := [totalRefsPerFrame]uint32{0, 5, 4, 3, 2, 9, 8, 7}
	key := refFrame{seq: &SequenceHeader{}, hdr: &FrameHeader{FrameType: KeyFrame}, planes: &ycbcr.Planes{}, savedOrderHints: hints}
	sd := streamDecoder{seq: key.seq}
	sd.frames[5] = key
	sd.showExisting(&FrameHeader{ShowExistingFrame: true, FrameToShowMapIdx: 5, FrameType: KeyFrame})
	if sd.orderHints != hints {
		t.Errorf("OrderHints %v after show_existing_frame of a key frame, want %v", sd.orderHints, hints)
	}
	for i := range sd.frames {
		if sd.frames[i].savedOrderHints != hints {
			t.Errorf("slot %d saved the order hints %v, want %v", i, sd.frames[i].savedOrderHints, hints)
		}
	}
}

// TestStreamDecoder checks streamDecoder on the streams of streamCases
// against what their frames decode to.
func TestStreamDecoder(t *testing.T) {
	for _, tc := range streamCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			var d streamDecoder
			var got []*ycbcr.Planes
			units := tc.data(t)
			for i, data := range units {
				out, err := d.decodeTemporalUnit(data)
				got = append(got, out...)
				if i < len(units)-1 || tc.err == nil {
					if err != nil {
						t.Fatalf("unit %d: %v", i, err)
					}
					continue
				}
				checkStreamError(t, err, tc.err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("%d frames output, want %d", len(got), len(tc.want))
			}
			for i := range got {
				if diff := diffPlanes(got[i], tc.want[i]); diff != "" {
					t.Errorf("frame %d: %s", i, diff)
				}
			}
		})
	}
}

// TestWarpedStream checks that the stream case of warpedInterFrames,
// which seeds FuzzDecodeTemporalUnits, decodes blocks of LOCALWARP whose
// LocalValid is 1 and 0, and blocks of GLOBALMV and GLOBAL_GLOBALMV
// warped by global motion, so that the fuzzer starts from them.
func TestWarpedStream(t *testing.T) {
	c := warpedInterFrames(t, warpedSeed)
	var u intraToolUse
	d := streamDecoder{uses: &u}
	for i, data := range c.data(t) {
		if _, err := d.decodeTemporalUnit(data); err != nil {
			t.Fatalf("unit %d: %v", i, err)
		}
	}
	t.Logf("%d blocks of LOCALWARP, %d of them valid, %d warped by global motion, %d of GLOBALMV and %d of GLOBAL_GLOBALMV",
		u.localWarp, u.localValid, u.globalWarp, u.interModes[2], u.compoundModes[6])
	if u.localValid == 0 || u.localWarp == u.localValid || u.globalWarp == 0 || u.interModes[2] == 0 || u.compoundModes[6] == 0 {
		t.Error("want blocks of LOCALWARP with LocalValid 1 and 0, and blocks of GLOBALMV and GLOBAL_GLOBALMV warped by global motion")
	}
}

// checkStreamError checks that err is of the kind of want, a
// FormatError or an UnsupportedError.
func checkStreamError(t *testing.T, err, want error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	switch {
	case err == nil:
		t.Fatalf("no error, want %T", want)
	case errors.As(want, &fe) && !errors.As(err, &fe), errors.As(want, &ue) && !errors.As(err, &ue):
		t.Fatalf("error %v, want %T", err, want)
	}
}

// TestStreamDecoderUnsupported checks that streamDecoder returns an
// UnsupportedError for a frame of more samples than it decodes and for
// a stream of 12 bits, without decoding it.
func TestStreamDecoderUnsupported(t *testing.T) {
	seq, fr := codedFrames(t, 1, func(*SequenceHeader) {})
	for _, tc := range []struct {
		name    string
		samples uint64
		mutate  func(*SequenceHeader)
	}{
		{"frame larger than the limit", 40*24 - 1, func(*SequenceHeader) {}},
		{"12 bits", 0, func(s *SequenceHeader) { s.Profile, s.ColorConfig.BitDepth = 2, 12 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := *seq
			tc.mutate(&s)
			u := &unitBuilder{t: t}
			fr[0].frame(&s, frameOpts{typ: KeyFrame, show: true})(u)
			d := streamDecoder{samples: tc.samples}
			_, err := d.decodeTemporalUnit(u.data)
			checkStreamError(t, err, UnsupportedError(""))
		})
	}
	u := &unitBuilder{t: t}
	fr[0].frame(seq, frameOpts{typ: KeyFrame, show: true})(u)
	d := streamDecoder{samples: 40 * 24}
	if _, err := d.decodeTemporalUnit(u.data); err != nil {
		t.Errorf("frame of as many samples as the limit: %v", err)
	}
}

// interStream returns a stream of seq whose headers carry state from
// one frame to the next: a shown key frame; a hidden inter frame, which
// saves its loop filter deltas, segmentation features and global motion
// into slot 2; show_existing_frame of slot 2; and an inter frame whose
// primary reference frame is slot 2, which keeps them. It also returns
// the hidden frame's global motion parameters of LAST_FRAME.
func interStream(tb testing.TB) (seq *SequenceHeader, units [][]byte, gm [6]int32) {
	seq, fr := codedFrames(tb, 1, func(*SequenceHeader) {})
	a := fr[0]
	key := a.header(seq, frameOpts{typ: KeyFrame, show: true})
	const one = 1 << warpedModelPrecBits
	gm = [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
	hidden := func(h *FrameHeader) {
		h.ShowFrame, h.ShowableFrame, h.RefreshFrameFlags = false, true, 0x04
		h.LoopFilter.DeltaUpdate = true
		h.LoopFilter.RefDeltas[goldenFrame], h.LoopFilter.ModeDeltas[1] = 9, -4
		h.Segmentation = SegmentationParams{Enabled: true, UpdateMap: true, UpdateData: true}
		h.Segmentation.FeatureEnabled[2][segLvlSkip] = true
		h.GmType[lastFrame], h.GmParams[lastFrame] = RotZoom, gm
	}
	// The parser's state, which the last frame is written against.
	var refs refState
	var hiddenHdr *FrameHeader
	for i, unit := range []func(*unitBuilder){
		a.frame(seq, frameOpts{typ: KeyFrame, show: true}),
		a.inter(seq, hidden, key),
		showExisting(seq, 2, 0),
		func(b *unitBuilder) {
			saved := refs
			b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil)
			h := *hiddenHdr
			h.ShowFrame, h.RefreshFrameFlags = true, 0
			h.RefFrameIdx = [refsPerFrame]uint8{2, 0, 0, 0, 0, 0, 0}
			h.Segmentation = SegmentationParams{Enabled: true}
			h.LoopFilter.DeltaUpdate = false
			b.interFrame(seq, &h, a.tiles, &saved)
		},
	} {
		u := &unitBuilder{t: tb}
		unit(u)
		tu, err := parseTemporalUnit(u.data, seq, &refs, false)
		if err != nil {
			tb.Fatalf("unit %d: %v", i, err)
		}
		if i == 1 {
			hiddenHdr = tu.Frames[0].Header
		}
		units = append(units, u.data)
	}
	return seq, units, gm
}

// TestRefStateSave parses the temporal units of interStream with one
// refState, as streamDecoder does, and checks what the headers of later
// frames read of the frames that earlier ones save: the hidden inter
// frame is saved into slot 2 alone, show_existing_frame shows it as an
// inter frame without saving it again, and the inter frame whose primary
// reference frame it is loads its loop filter deltas, segmentation
// features and global motion.
func TestRefStateSave(t *testing.T) {
	seq, units, gm := interStream(t)
	var refs refState
	var headers []*FrameHeader
	for i, data := range units {
		tu, err := parseTemporalUnit(data, seq, &refs, false)
		if err != nil {
			t.Fatalf("unit %d: %v", i, err)
		}
		headers = append(headers, tu.Frames[0].Header)
	}
	if refs.slots[2].hdr != headers[1] || refs.slots[0].hdr != headers[0] || refs.slots[3].hdr != headers[0] {
		t.Error("the hidden inter frame is not in slot 2 alone")
	}
	if h := headers[2]; h.FrameType != InterFrame || h.RefreshFrameFlags != 0 {
		t.Errorf("show_existing_frame of an inter frame read as frame_type %d refreshing %#x", h.FrameType, h.RefreshFrameFlags)
	}
	got, saved := headers[3], headers[1]
	if got.Segmentation.UpdateData || got.Segmentation.FeatureEnabled != saved.Segmentation.FeatureEnabled || !got.Segmentation.SegIDPreSkip {
		t.Errorf("segmentation %+v, want the features of %+v", got.Segmentation, saved.Segmentation)
	}
	if got.LoopFilter.DeltaUpdate || got.LoopFilter.RefDeltas != saved.LoopFilter.RefDeltas || got.LoopFilter.ModeDeltas != saved.LoopFilter.ModeDeltas {
		t.Errorf("loop filter deltas %v and %v, want %v and %v", got.LoopFilter.RefDeltas, got.LoopFilter.ModeDeltas, saved.LoopFilter.RefDeltas, saved.LoopFilter.ModeDeltas)
	}
	if got.GmType[lastFrame] != RotZoom || got.GmParams[lastFrame] != gm {
		t.Errorf("global motion %d %v, want %v", got.GmType[lastFrame], got.GmParams[lastFrame], gm)
	}
}

// TestStreamDecoderInter checks streamDecoder on streams of inter frames
// whose tiles interChooser writes, each against what the decoder holds
// of the frames before it, so that every frame must decode to what
// writing it reconstructed. The frames load the CDFs, the segment ids
// and the segmentation features of their primary reference frame, and
// save their own after the frame end update or without it; they code
// the interpolation filters each way the frame header allows them, with
// dual filters, motion vectors of each precision, global motion by a
// translation and, warping blocks of GLOBALMV and GLOBAL_GLOBALMV, by
// rotation and zoom and of affine type, the deltas of the loop filter by
// reference frame and
// mode, segments that set the reference frame, skip and global motion,
// lossless segments, segment ids predicted from the previous frame,
// several tiles, motion vector candidates projected from the motion
// vectors of the reference frames with use_ref_frame_mvs, at each
// precision, compound blocks of each compound_type and skip mode, from
// reference frames before the frame and from one after it, which a frame
// not shown holds, blocks with inter-intra prediction of each
// interintra_mode, with a wedge and without, blocks with OBMC, coded by
// use_obmc and, in frames that allow warped motion, by motion_mode, and
// blocks of LOCALWARP, whose LocalValid is 1 and 0.
func TestStreamDecoderInter(t *testing.T) {
	one := int32(1 << warpedModelPrecBits)
	tiles := TileInfo{UniformSpacing: true, TileColsLog2: 1, TileRowsLog2: 1, ContextUpdateTileID: 2, TileSizeBytes: 4}
	refFeatures := func(h *FrameHeader) {
		s := &h.Segmentation
		*s = SegmentationParams{Enabled: true, UpdateMap: true, UpdateData: true}
		s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, -255
		s.FeatureEnabled[2][segLvlRefFrame], s.FeatureData[2][segLvlRefFrame] = true, goldenFrame
		s.FeatureEnabled[3][segLvlSkip] = true
		s.FeatureEnabled[4][segLvlGlobalMV] = true
		s.FeatureEnabled[5][segLvlRefFrame], s.FeatureData[5][segLvlRefFrame] = true, intraFrame
		s.FeatureEnabled[6][segLvlAltLFYV], s.FeatureData[6][segLvlAltLFYV] = true, -9
	}
	qFeatures := func(h *FrameHeader) {
		s := &h.Segmentation
		*s = SegmentationParams{Enabled: true, UpdateMap: true, UpdateData: true}
		s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, 40
		s.FeatureEnabled[2][segLvlAltLFYV+1], s.FeatureData[2][segLvlAltLFYV+1] = true, 20
		s.FeatureEnabled[3][segLvlAltQ], s.FeatureData[3][segLvlAltQ] = true, -255
	}
	// Each frame after the first predicts with its primary reference
	// frame, the frame before it, in slot 1 or 2.
	predicted := []func(*FrameHeader){
		func(h *FrameHeader) {
			h.Segmentation = SegmentationParams{Enabled: true, UpdateMap: true, TemporalUpdate: true}
		},
		func(h *FrameHeader) { h.Segmentation = SegmentationParams{Enabled: true} },
	}
	chain := func(first func(*FrameHeader), next ...func(*FrameHeader)) []func(*FrameHeader) {
		frames := []func(*FrameHeader){func(h *FrameHeader) {
			h.RefreshFrameFlags = 0x02
			first(h)
		}}
		for i, m := range next {
			frames = append(frames, func(h *FrameHeader) {
				h.PrimaryRefFrame, h.RefreshFrameFlags = uint8(1+i%2), uint8(0x02<<((i+1)%2))
				m(h)
			})
		}
		return frames
	}
	// The compound frames: frames of order hints 1 and 6, the second not
	// shown, then frames of order hints 3 to 5 that predict from both,
	// with skip mode between the nearest frames before and after them,
	// and the last with the frame of order hint 6 as BWDREF_FRAME.
	compound := func(s *SequenceHeader) {
		s.EnableJntComp, s.EnableMaskedCompound, s.EnableRefFrameMVs = true, true, true
		s.EnableInterintraCompound, s.EnableWarpedMotion = true, true
	}
	compoundFrames := []func(*FrameHeader){
		func(h *FrameHeader) { h.RefreshFrameFlags, h.ReferenceSelect = 0x02, true },
		func(h *FrameHeader) {
			h.OrderHint, h.ShowFrame, h.ShowableFrame, h.RefreshFrameFlags = 6, false, false, 0x04
			h.PrimaryRefFrame, h.ReferenceSelect, h.SkipModePresent = 1, true, true
		},
		func(h *FrameHeader) {
			h.RefreshFrameFlags, h.PrimaryRefFrame = 0x08, 1
			h.ReferenceSelect, h.SkipModePresent, h.UseRefFrameMVs = true, true, true
			h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
		},
		func(h *FrameHeader) {
			h.RefreshFrameFlags, h.PrimaryRefFrame = 0x10, 3
			h.ReferenceSelect, h.SkipModePresent, h.AllowHighPrecisionMV = true, true, true
			h.GmType[lastFrame], h.GmParams[lastFrame] = Translation, [6]int32{3 << 13, -5 << 13, one, 0, 0, one}
			h.GmType[last3Frame], h.GmParams[last3Frame] = Translation, [6]int32{-2 << 13, 1 << 13, one, 0, 0, one}
			h.GmType[bwdrefFrame], h.GmParams[bwdrefFrame] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
		},
		func(h *FrameHeader) {
			h.RefreshFrameFlags, h.RefFrameIdx = 0x20, [refsPerFrame]uint8{4, 3, 1, 0, 2, 5, 6}
			h.ReferenceSelect, h.SkipModePresent, h.UseRefFrameMVs = true, true, true
			h.InterpolationFilter, h.AllowScreenContentTools, h.ForceIntegerMV = EightTapSmooth, true, true
			h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
			h.GmType[lastFrame], h.GmParams[lastFrame] = RotZoom, [6]int32{-1 << 10, 2 << 10, one + 2*9, -2 * 4, 2 * 4, one + 2*9}
			h.GmType[bwdrefFrame], h.GmParams[bwdrefFrame] = Translation, [6]int32{2 << 13, 3 << 13, one, 0, 0, one}
		},
	}
	// total sums what the streams use, for the blocks with inter-intra
	// prediction and OBMC.
	var total intraToolUse
	for _, tc := range []struct {
		name   string
		seq    *SequenceHeader
		tiles  TileInfo
		frames []func(*FrameHeader)
	}{
		{"modes", interSequence(72, 56, 8, false, func(s *SequenceHeader) { s.EnableInterintraCompound, s.EnableWarpedMotion = true, true }), TileInfo{UniformSpacing: true}, chain(
			func(h *FrameHeader) {
				h.AllowHighPrecisionMV = true
				h.LoopFilter.DeltaUpdate = true
				h.LoopFilter.RefDeltas[lastFrame], h.LoopFilter.RefDeltas[goldenFrame], h.LoopFilter.ModeDeltas = 3, -2, [2]int8{2, -3}
			},
			func(h *FrameHeader) {
				h.InterpolationFilter, h.TxMode = EightTapSharp, TxModeLargest
				h.GmType[lastFrame], h.GmParams[lastFrame] = Translation, [6]int32{3 << 13, -5 << 13, one, 0, 0, one}
			},
			func(h *FrameHeader) {
				h.InterpolationFilter, h.DisableFrameEndUpdateCDF = Bilinear, true
				h.AllowScreenContentTools, h.ForceIntegerMV = true, true
			},
			func(h *FrameHeader) {
				h.InterpolationFilter, h.ReferenceSelect, h.IsMotionModeSwitchable = EightTapSmooth, true, true
				h.GmType[last2Frame], h.GmParams[last2Frame] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
				h.GmType[altrefFrame], h.GmParams[altrefFrame] = Affine, [6]int32{-9 << 10, 4 << 10, one - 2*30, 2 * 7, 2 * 3, one + 2*11}
			},
			func(h *FrameHeader) {
				h.AllowHighPrecisionMV, h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true, true
				h.GmType[goldenFrame], h.GmParams[goldenFrame] = RotZoom, [6]int32{-1 << 10, 2 << 10, one + 2*9, -2 * 4, 2 * 4, one + 2*9}
			},
			func(h *FrameHeader) {
				h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
				h.GmType[lastFrame], h.GmParams[lastFrame] = Affine, [6]int32{-9 << 10, 4 << 10, one - 2*30, 2 * 7, 2 * 3, one + 2*11}
			},
			func(h *FrameHeader) {
				h.InterpolationFilter, h.IsMotionModeSwitchable, h.AllowWarpedMotion = EightTapSharp, true, true
			},
		)},
		{"one filter", interSequence(40, 32, 8, false, func(s *SequenceHeader) { s.EnableDualFilter = false }), TileInfo{UniformSpacing: true}, chain(
			func(*FrameHeader) {},
			func(h *FrameHeader) { h.AllowHighPrecisionMV = true },
		)},
		{"segments", interSequence(64, 48, 8, false, nil), TileInfo{UniformSpacing: true}, chain(refFeatures, predicted...)},
		{"segments after skip", interSequence(64, 48, 8, false, nil), TileInfo{UniformSpacing: true}, chain(qFeatures, predicted...)},
		{"tiles", interSequence(136, 72, 8, false, nil), tiles, chain(
			func(*FrameHeader) {},
			func(*FrameHeader) {},
			func(h *FrameHeader) {
				h.FrameType, h.ErrorResilientMode, h.PrimaryRefFrame, h.RefreshFrameFlags = SwitchFrame, true, primaryRefNone, 0xff
			},
		)},
		{"10 bits", interSequence(48, 40, 10, false, nil), TileInfo{UniformSpacing: true}, chain(refFeatures, predicted[0])},
		{"monochrome", interSequence(48, 40, 8, true, nil), TileInfo{UniformSpacing: true}, chain(qFeatures, predicted[0])},
		{"monochrome 10 bits", interSequence(48, 40, 10, true, nil), TileInfo{UniformSpacing: true}, chain(func(*FrameHeader) {}, func(*FrameHeader) {})},
		{"temporal motion vectors", interSequence(64, 48, 8, false, func(s *SequenceHeader) { s.EnableRefFrameMVs = true }), TileInfo{UniformSpacing: true}, chain(
			func(h *FrameHeader) { h.UseRefFrameMVs = true },
			func(h *FrameHeader) { h.UseRefFrameMVs, h.AllowHighPrecisionMV = true, true },
			func(h *FrameHeader) { h.UseRefFrameMVs, h.AllowScreenContentTools, h.ForceIntegerMV = true, true, true },
			func(h *FrameHeader) { h.UseRefFrameMVs = true },
		)},
		{"compound", interSequence(72, 56, 8, false, compound), TileInfo{UniformSpacing: true}, compoundFrames},
		{"compound 10 bits", interSequence(64, 48, 10, false, compound), TileInfo{UniformSpacing: true}, compoundFrames},
		{"compound monochrome", interSequence(64, 48, 8, true, compound), TileInfo{UniformSpacing: true}, compoundFrames},
		{"compound tiles", interSequence(136, 72, 8, false, compound), tiles, compoundFrames},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var u intraToolUse
			for seed := range uint64(4) {
				b := newInterStreamBuilder(t, tc.seq, tc.tiles, seed)
				b.d.uses = &u
				for _, m := range tc.frames {
					h := b.interHeader()
					m(h)
					b.inter(h)
				}
				if len(b.decoded) != len(b.want) {
					t.Fatalf("seed %d: %d frames output, want %d", seed, len(b.decoded), len(b.want))
				}
				for i := range b.want {
					if diff := diffPlanes(b.decoded[i], b.want[i]); diff != "" {
						t.Fatalf("seed %d, frame %d: %s", seed, i, diff)
					}
				}
			}
			if strings.HasPrefix(tc.name, "compound") {
				t.Logf("compound blocks by mode %v, %d with distance weights, %d with a wedge, %d by difference, %d unidirectional, %d with skip mode",
					u.compoundModes, u.distance, u.wedge, u.diffWtd, u.unidirectional, u.skipMode)
				for i, n := range u.compoundModes {
					if n == 0 {
						t.Errorf("no compound block of YMode %d", nearestNearestMV+predMode(i))
					}
				}
				if u.distance == 0 || u.wedge == 0 || u.diffWtd == 0 || u.unidirectional == 0 || u.skipMode == 0 {
					t.Error("no compound block with distance weights, a wedge, weights by difference, unidirectional or with skip mode")
				}
			}
			if tc.seq.EnableInterintraCompound {
				t.Logf("inter-intra blocks by interintra_mode %v, %d with a wedge", u.interIntraModes, u.wedgeInterIntra)
			}
			if u.obmc > 0 {
				t.Logf("%d blocks with OBMC, %d of them coded by motion_mode", u.obmc, u.motionModeOBMC)
			}
			if u.localWarp+u.globalWarp > 0 {
				t.Logf("%d blocks of LOCALWARP, %d of them valid, and %d warped by global motion", u.localWarp, u.localValid, u.globalWarp)
			}
			total.add(&u)
		})
	}
	if total.obmc == total.motionModeOBMC || total.motionModeOBMC == 0 {
		t.Errorf("%d blocks with OBMC, %d of them coded by motion_mode: want some coded each way", total.obmc, total.motionModeOBMC)
	}
	if total.localValid == 0 || total.localWarp == total.localValid || total.globalWarp == 0 {
		t.Errorf("%d blocks of LOCALWARP, %d of them valid, and %d warped by global motion: want LOCALWARP with LocalValid 1 and 0, and global warps",
			total.localWarp, total.localValid, total.globalWarp)
	}
	for i, n := range total.interIntraModes {
		if n == 0 {
			t.Errorf("no inter-intra block of interintra_mode %d", i)
		}
	}
	if total.wedgeInterIntra == 0 {
		t.Error("no inter-intra block with a wedge")
	}
}
