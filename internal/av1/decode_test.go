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
	"bytes"
	"fmt"
	"image"
	"math/rand/v2"
	"reflect"
	"runtime"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// TestParseImage checks that ParseImage and Image.Decode return the
// headers and the reconstruction of what the encoder writes, at 8 and
// 10 bits, in 4:2:0 and monochrome.
func TestParseImage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mono     bool
		bitDepth int
	}{
		{"8-bit", false, 8},
		{"8-bit monochrome", true, 8},
		{"10-bit", false, 10},
		{"10-bit monochrome", true, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := encode(fuzzImage(37, 21, tc.mono, []byte{9, 80, 160, 240, 33}), encodeParams{baseQIdx: testBaseQIdx, bitDepth: tc.bitDepth})
			if err != nil {
				t.Fatal(err)
			}
			m, err := ParseImage(e.Data)
			if err != nil {
				t.Fatalf("ParseImage: %v", err)
			}
			if !reflect.DeepEqual(m.Sequence, e.Sequence) {
				t.Errorf("sequence header %+v, want %+v", m.Sequence, e.Sequence)
			}
			if m.Header.UpscaledWidth != 37 || m.Header.FrameHeight != 21 {
				t.Errorf("frame of %d × %d, want 37 × 21", m.Header.UpscaledWidth, m.Header.FrameHeight)
			}
			got, err := m.Decode()
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			want := e.Samples
			if want == nil {
				want = decodeEncoded(t, e, nil).output()
			}
			if d := diffPlanes(got, want); d != "" {
				t.Fatalf("decoded frame differs from the encoder's reconstruction: %s", d)
			}
		})
	}
}

// TestParseImageFrames checks that the image of a temporal unit with a
// frame after its key frame is the key frame, and that ParseImage
// rejects data without a sequence header or a frame and data that does
// not start with a shown key frame.
func TestParseImageFrames(t *testing.T) {
	seq, fr := codedFrames(t, 2, func(*SequenceHeader) {})
	a, b := fr[0], fr[1]
	build := func(steps ...func(*unitBuilder)) []byte {
		u := &unitBuilder{t: t}
		for _, s := range steps {
			s(u)
		}
		return u.data
	}
	shown := a.frame(seq, frameOpts{typ: KeyFrame, show: true})
	t.Run("hidden frame after the key frame", func(t *testing.T) {
		m, err := ParseImage(build(shown, b.frame(seq, frameOpts{typ: IntraOnlyFrame, showable: true, refresh: 0x01})))
		if err != nil {
			t.Fatalf("ParseImage: %v", err)
		}
		got, err := m.Decode()
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if d := diffPlanes(got, a.want); d != "" {
			t.Fatalf("image differs from the key frame: %s", d)
		}
	})
	seqOnly := func(u *unitBuilder) { u.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil).seq(seq) }
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, FormatError("")},
		{"sequence header alone", build(seqOnly), FormatError("")},
		{"hidden key frame", build(a.frame(seq, frameOpts{typ: KeyFrame, showable: true, refresh: 0x01})), FormatError("")},
		{"intra-only frame", build(a.frame(seq, frameOpts{typ: IntraOnlyFrame, show: true, refresh: 0x01})), FormatError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ParseImage(tc.data)
			if m != nil {
				t.Error("ParseImage returned an image with an error")
			}
			checkStreamError(t, err, tc.want)
		})
	}
}

// TestParseImageAfterFirstFrame checks that ParseImage reads none of the
// OBUs after the first frame and its tiles: a stream of frame headers of
// three bytes each, which would take more than a kilobyte each to parse,
// allocates nothing more, and an OBU that is malformed, or one that does
// not fit in the data, is not seen.
func TestParseImageAfterFirstFrame(t *testing.T) {
	seq, fr := codedFrames(t, 1, func(*SequenceHeader) {})
	image := &unitBuilder{t: t}
	fr[0].frame(seq, frameOpts{typ: KeyFrame, show: true})(image)
	// A hidden intra-only frame that show_existing_frame may show again
	// and again.
	shown := &unitBuilder{t: t, data: bytes.Clone(image.data)}
	fr[0].frame(seq, frameOpts{typ: IntraOnlyFrame, showable: true, refresh: 0x01})(shown)
	var w bitWriter
	w.flag(true) // show_existing_frame
	w.f(3, 0)    // frame_to_show_map_idx
	w.trailingBits()
	for range 100000 {
		shown.obu(OBUHeader{Type: OBUFrameHeader}, w.buf)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"frame headers", shown.data},
		{"obu_forbidden_bit", append(bytes.Clone(image.data), 0x80)},
		{"obu_size past the end", append(bytes.Clone(image.data), byte(OBUPadding)<<3|0x02, 0x7f)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			m, err := ParseImage(tc.data)
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("ParseImage: %v", err)
			}
			if m.Header.FrameType != KeyFrame {
				t.Errorf("image of frame type %v, want a key frame", m.Header.FrameType)
			}
			if n := after.TotalAlloc - before.TotalAlloc; !raceEnabled && n > 16<<10 {
				t.Errorf("ParseImage allocated %d bytes for %d bytes of data", n, len(tc.data))
			}
		})
	}
}

// TestCheckDecodable checks the limit on the luma samples of a frame
// that ParseImage and streamDecoder share, at maxFrameSamples, and that
// a monochrome frame is decodable.
func TestCheckDecodable(t *testing.T) {
	seq := &SequenceHeader{ColorConfig: ColorConfig{BitDepth: 10, SubsamplingX: true, SubsamplingY: true}}
	h := &FrameHeader{UpscaledWidth: 1 << 13, FrameHeight: 1 << 13}
	if err := checkDecodable(seq, h, maxFrameSamples); err != nil {
		t.Errorf("frame of maxFrameSamples luma samples: %v", err)
	}
	h.FrameHeight++
	checkStreamError(t, checkDecodable(seq, h, maxFrameSamples), UnsupportedError(""))
	mono := &SequenceHeader{ColorConfig: ColorConfig{BitDepth: 8, MonoChrome: true, SubsamplingX: true, SubsamplingY: true}}
	if err := checkDecodable(mono, &FrameHeader{UpscaledWidth: 1, FrameHeight: 1}, maxFrameSamples); err != nil {
		t.Errorf("monochrome frame: %v", err)
	}
}

// maxDecodeBytes is the most that Image.Decode allocates in one
// goroutine for each luma sample of a monochrome or 4:2:0 frame whose
// sides are rounded up to multiples of 128, and maxDecodeFixed what it
// allocates besides, for tables and buffers of a row or a column of
// superblocks that small frames do not amortise, as its documentation
// states. The encoder writes neither 4:2:2 nor 4:4:4 frames, whose
// bounds TestAV1DecodeArgonMemory in internal/interop checks on the
// Argon conformance streams.
const (
	maxDecodeBytes = 24
	maxDecodeFixed = 512 << 10
)

// TestDecodeMemory checks maxDecodeBytes and maxDecodeFixed on the
// frames that allocate
// the most: frames of 128 × 128 superblocks, at 10 bits, with the loop
// filter, CDEF, loop restoration in every plane and film grain, each of
// which keeps a copy of the frame, and with superres at the smallest
// denominator, which codes the widest frame to upscale, or without it.
// Large frames of whole superblocks show the cost per sample; frames of
// one to four superblocks, where the tables and the buffers of a row or a
// column of superblocks weigh the most, show the fixed cost; and frames
// of one superblock and a sample more, of 64 × 64 and of 16 × 16 samples
// show the rounding. Every frame is one tile, which decodes in the
// calling goroutine. The race detector moves more of the decoder's
// values to the heap, so the test runs without it.
func TestDecodeMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("measures allocations, which the race detector adds to")
	}
	var photo image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-nagoya-castle" {
			photo = c.Image
		}
	}
	if photo == nil {
		t.Fatal("no photograph in the corpus")
	}
	sizes := []image.Point{{640, 512}, {750, 562}, {128, 128}, {256, 128}, {128, 256}, {256, 256}, {129, 129}, {64, 64}, {16, 16}}
	types := [3]RestorationType{RestoreSwitchable, RestoreWiener, RestoreSgrproj}
	for _, size := range sizes {
		sub := photo.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(image.Rectangle{Max: size})
		for _, c := range []struct{ mono, superres bool }{{false, true}, {false, false}, {true, true}, {true, false}} {
			mono := c.mono
			name := fmt.Sprintf("%d × %d", size.X, size.Y)
			var img image.Image = toYCbCr420(sub)
			g := testFilmGrain()
			if mono {
				// A monochrome frame codes the luma fields of
				// film_grain_params() only.
				name += " monochrome"
				img = toGray(sub)
				g = FilmGrainParams{
					ApplyGrain: g.ApplyGrain, GrainSeed: g.GrainSeed, UpdateGrain: g.UpdateGrain,
					NumYPoints: g.NumYPoints, PointYValue: g.PointYValue, PointYScaling: g.PointYScaling,
					ScalingShift: g.ScalingShift, ARCoeffLag: g.ARCoeffLag, ARCoeffsY: g.ARCoeffsY,
					ARCoeffShift: g.ARCoeffShift, GrainScaleShift: g.GrainScaleShift,
					OverlapFlag: g.OverlapFlag, ClipToRestrictedRange: g.ClipToRestrictedRange,
				}
			}
			denom := 0
			if c.superres {
				name += " superres"
				denom = 9
			}
			t.Run(name, func(t *testing.T) {
				e, err := encode(img, encodeParams{
					baseQIdx: testBaseQIdx, bitDepth: 10, sb128: true, superresDenom: denom, cdef: true, filmGrain: &g,
					header: func(h *FrameHeader) {
						h.LoopFilter.Level = [4]uint8{20, 20, 10, 10}
						c := &h.CDEF
						c.Damping, c.YPriStrength[0], c.YSecStrength[0], c.UVPriStrength[0], c.UVSecStrength[0] = 4, 7, 2, 5, 1
						restorationHeader(types, 1, 1)(h)
						if mono {
							monochromeHeader(h)
						}
					},
					restoration: randomUnits(7),
					choose:      func(*source) blockChooser { return &randomChooser{r: rand.New(rand.NewPCG(1, 1))} },
				})
				if err != nil {
					t.Fatal(err)
				}
				m, err := ParseImage(e.Data)
				if err != nil {
					t.Fatal(err)
				}
				if h := m.Header; !h.LoopRestoration.UsesLr || h.TileInfo.NumTiles() != 1 {
					t.Fatalf("frame with UsesLr %v and %d tiles", h.LoopRestoration.UsesLr, h.TileInfo.NumTiles())
				}
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, err = m.Decode()
				runtime.ReadMemStats(&after)
				if err != nil {
					t.Fatal(err)
				}
				samples := uint64((size.X+127)&^127) * uint64((size.Y+127)&^127)
				n := after.TotalAlloc - before.TotalAlloc
				if n > maxDecodeBytes*samples+maxDecodeFixed {
					t.Errorf("Decode allocated %d bytes for %d samples of the frame rounded up to superblocks, want at most %d per sample and %d more", n, samples, maxDecodeBytes, maxDecodeFixed)
				}
			})
		}
	}
}

// maxRefBytes is the most that each reference frame that Stream keeps
// holds for each luma sample of its frame whose sides are rounded up to
// multiples of 128, and maxRefFixed what it holds besides, as the
// documentation of Stream states for a 4:2:0 or monochrome frame: two
// bytes for each sample of the frame, three for each luma sample at
// 4:2:0, the motion vectors that Section 7.20 saves of each 8 × 8 block
// and the segment ids of each 4 × 4 block, and the CDFs and the frame
// header. A 4:2:2 or 4:4:4 frame adds to the samples the 1 or 3 bytes
// for each luma sample of its larger chroma planes, and nothing to the
// rest, which does not depend on the subsampling, so the 5 and 7 bytes
// that Stream states for them follow from this bound.
const (
	maxRefBytes = 4
	maxRefFixed = 32 << 10
)

// TestStreamMemory checks maxRefBytes and maxRefFixed on streams of a key
// frame and eight inter frames, each saved into a slot of its own, so
// that the eight slots hold eight frames: frames with segmentation, whose
// segment ids are saved, and motion vectors, at 8 and 10 bits, of 4:2:0
// samples and monochrome, large enough to show the cost per sample and
// small enough to show the fixed cost. What the Stream holds once the
// stream is decoded is measured after a collection, so that only the
// reference frames count, and what decoding each temporal unit allocates
// is checked against maxDecodeBytes and maxDecodeFixed, which bound
// Image.Decode. The race detector moves more of the decoder's
// values to the heap, so the test runs without it.
func TestStreamMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("measures allocations, which the race detector adds to")
	}
	for _, c := range []struct {
		name          string
		width, height int
		bitDepth      int
		mono, sb128   bool
	}{
		{"8-bit 4:2:0 264 × 136", 264, 136, 8, false, false},
		{"10-bit 4:2:0 264 × 136 in 128 × 128 superblocks", 264, 136, 10, false, true},
		{"8-bit monochrome 264 × 136", 264, 136, 8, true, false},
		{"8-bit 4:2:0 16 × 16", 16, 16, 8, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			seq := interSequence(c.width, c.height, c.bitDepth, c.mono, func(s *SequenceHeader) { s.Use128x128Superblock = c.sb128 })
			b := newInterStreamBuilder(t, seq, TileInfo{UniformSpacing: true}, 5)
			for i := range numRefFrames {
				h := b.interHeader()
				h.RefreshFrameFlags = 1 << i
				s := &h.Segmentation
				*s = SegmentationParams{Enabled: true, UpdateMap: true, UpdateData: true}
				s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, 40
				b.inter(h)
			}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			var s Stream
			samples := uint64((c.width+127)&^127) * uint64((c.height+127)&^127)
			for i, data := range b.units {
				var b0, b1 runtime.MemStats
				runtime.ReadMemStats(&b0)
				if _, err := s.Decode(data); err != nil {
					t.Fatalf("unit %d: %v", i, err)
				}
				runtime.ReadMemStats(&b1)
				if n := b1.TotalAlloc - b0.TotalAlloc; n > maxDecodeBytes*samples+maxDecodeFixed {
					t.Errorf("unit %d: Decode allocated %d bytes for %d samples of the frame rounded up to superblocks, want at most %d per sample and %d more", i, n, samples, maxDecodeBytes, maxDecodeFixed)
				}
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			frames := map[*uint16]bool{}
			for _, f := range s.d.frames {
				if f.mvs == nil || f.segmentIDs == nil {
					t.Fatal("a slot holds a frame without motion vectors or segment ids")
				}
				frames[&f.planes.Y[0]] = true
			}
			runtime.KeepAlive(b)
			if len(frames) != numRefFrames {
				t.Fatalf("the slots hold %d frames, want %d", len(frames), numRefFrames)
			}
			n := int64(after.HeapAlloc) - int64(before.HeapAlloc)
			if n > int64(numRefFrames*(maxRefBytes*samples+maxRefFixed)) {
				t.Errorf("Stream holds %d bytes in %d reference frames of %d samples rounded up to superblocks, want at most %d per sample and %d more for each", n, numRefFrames, samples, maxRefBytes, maxRefFixed)
			}
		})
	}
}

// TestStreamDecodeSample checks that Stream.DecodeSample returns the one
// frame that a temporal unit shows, after a frame that is not shown, and
// rejects a unit that shows no frame or two before it decodes any of
// them, so that the slots of the stream hold no decoded frame.
func TestStreamDecodeSample(t *testing.T) {
	seq, fr := codedFrames(t, 2, func(*SequenceHeader) {})
	a, b := fr[0], fr[1]
	key, intra := KeyFrame, IntraOnlyFrame
	for _, tc := range []struct {
		name  string
		steps []func(*unitBuilder)
		want  *ycbcr.Planes
		err   error
	}{
		{"shown key frame", []func(*unitBuilder){a.frame(seq, frameOpts{typ: key, show: true})}, a.want, nil},
		{"frame shown after a hidden frame", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, showable: true, refresh: 0x01}),
			b.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x02}),
		}, b.want, nil},
		{"no frame shown", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, showable: true, refresh: 0x01}),
		}, nil, FormatError("")},
		{"two frames shown", []func(*unitBuilder){
			a.frame(seq, frameOpts{typ: key, show: true}),
			b.frame(seq, frameOpts{typ: intra, show: true, refresh: 0x01}),
		}, nil, UnsupportedError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &unitBuilder{t: t}
			for _, step := range tc.steps {
				step(u)
			}
			var s Stream
			got, err := s.DecodeSample(u.data)
			if tc.err != nil {
				checkStreamError(t, err, tc.err)
				for i, f := range s.d.frames {
					if f.planes != nil {
						t.Errorf("slot %d holds a decoded frame", i)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if d := diffPlanes(got, tc.want); d != "" {
				t.Error(d)
			}
		})
	}
}
