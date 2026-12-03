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
	"testing"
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
			want := e.samples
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
		{"12 bits", build(func(u *unitBuilder) {
			s := *seq
			s.Profile, s.ColorConfig.BitDepth = 2, 12
			a.frame(&s, frameOpts{typ: KeyFrame, show: true})(u)
		}), UnsupportedError("")},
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
