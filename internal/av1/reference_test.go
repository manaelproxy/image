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

// frame returns a unit builder step that writes the frame c as a frame
// OBU of seq with the header fields o, after a temporal delimiter and
// the sequence header if it starts the temporal unit.
func (c codedFrame) frame(seq *SequenceHeader, o frameOpts) func(*unitBuilder) {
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
	return func(b *unitBuilder) {
		if len(b.data) == 0 {
			b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil).seq(seq)
		}
		b.frame(seq, OBUHeader{}, &h, c.tiles)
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
// at once or with show_existing_frame, and of frames that break the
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
