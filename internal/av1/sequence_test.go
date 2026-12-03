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
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/heif"
)

// reducedSequence returns a reduced still picture header for an 8-bit
// 4:2:0 image of w × h, as the AVIF encoder writes it.
func reducedSequence(w, h int) *SequenceHeader {
	return &SequenceHeader{
		StillPicture:               true,
		ReducedStillPictureHeader:  true,
		OperatingPoints:            []OperatingPoint{{SeqLevelIdx: 8}},
		FrameWidthBits:             16,
		FrameHeightBits:            16,
		MaxFrameWidth:              w,
		MaxFrameHeight:             h,
		EnableFilterIntra:          true,
		EnableIntraEdgeFilter:      true,
		SeqForceScreenContentTools: selectScreenContentTools,
		SeqForceIntegerMV:          selectIntegerMV,
		EnableCDEF:                 true,
		EnableRestoration:          true,
		ColorConfig: ColorConfig{
			BitDepth: 8, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec,
			SubsamplingX: true, SubsamplingY: true,
		},
	}
}

// fullSequence returns a sequence header without
// reduced_still_picture_header that has every optional part: timing
// info, a decoder model, several operating points, frame ids and order
// hints.
func fullSequence() *SequenceHeader {
	return &SequenceHeader{
		Profile:           0,
		TimingInfoPresent: true,
		TimingInfo:        TimingInfo{NumUnitsInDisplayTick: 1001, TimeScale: 60000, EqualPictureInterval: true, NumTicksPerPicture: 3},
		// Decoder models with equal_picture_interval make no
		// temporal_point_info; decoderModelSequence has one without.
		DecoderModelInfoPresent:    true,
		DecoderModelInfo:           DecoderModelInfo{BufferDelayLength: 10, NumUnitsInDecodingTick: 90000, BufferRemovalTimeLength: 12, FramePresentationTimeLength: 9},
		InitialDisplayDelayPresent: true,
		OperatingPoints: []OperatingPoint{
			{IDC: 0x103, SeqLevelIdx: 12, SeqTier: 1, DecoderModelPresent: true,
				Parameters:                 OperatingParameters{DecoderBufferDelay: 1000, EncoderBufferDelay: 23, LowDelayMode: true},
				InitialDisplayDelayPresent: true, InitialDisplayDelay: 16},
			{IDC: 0x101, SeqLevelIdx: 5},
			{IDC: 0x301, SeqLevelIdx: 31, DecoderModelPresent: true, Parameters: OperatingParameters{DecoderBufferDelay: 1023}},
		},
		FrameWidthBits:             12,
		FrameHeightBits:            11,
		MaxFrameWidth:              4096,
		MaxFrameHeight:             2000,
		FrameIDNumbersPresent:      true,
		DeltaFrameIDLength:         9,
		AdditionalFrameIDLength:    7,
		Use128x128Superblock:       true,
		EnableInterintraCompound:   true,
		EnableMaskedCompound:       true,
		EnableWarpedMotion:         true,
		EnableDualFilter:           true,
		EnableOrderHint:            true,
		EnableJntComp:              true,
		EnableRefFrameMVs:          true,
		SeqForceScreenContentTools: 1,
		SeqForceIntegerMV:          0,
		OrderHintBits:              7,
		EnableSuperres:             true,
		EnableCDEF:                 true,
		EnableRestoration:          true,
		ColorConfig: ColorConfig{
			BitDepth: 10, ColorDescriptionPresent: true, ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9,
			ColorRange: true, SubsamplingX: true, SubsamplingY: true, ChromaSamplePosition: 2, SeparateUVDeltaQ: true,
		},
		FilmGrainParamsPresent: true,
	}
}

// testSequences returns sequence headers that exercise each branch of
// sequence_header_obu() and color_config().
func testSequences() map[string]*SequenceHeader {
	seqs := map[string]*SequenceHeader{
		"reduced":   reducedSequence(640, 480),
		"full":      fullSequence(),
		"1x1":       reducedSequence(1, 1),
		"65536":     reducedSequence(65536, 65536),
		"no timing": {},
	}
	s := seqs["no timing"]
	*s = *fullSequence()
	s.TimingInfoPresent, s.TimingInfo, s.DecoderModelInfoPresent, s.DecoderModelInfo = false, TimingInfo{}, false, DecoderModelInfo{}
	s.InitialDisplayDelayPresent = false
	s.OperatingPoints = []OperatingPoint{{IDC: 0, SeqLevelIdx: 3}}
	s.FrameIDNumbersPresent, s.DeltaFrameIDLength, s.AdditionalFrameIDLength = false, 0, 0
	s.EnableOrderHint, s.EnableJntComp, s.EnableRefFrameMVs, s.OrderHintBits = false, false, false, 0
	s.SeqForceScreenContentTools, s.SeqForceIntegerMV = 0, selectIntegerMV

	s = fullSequence()
	s.TimingInfo = TimingInfo{NumUnitsInDisplayTick: 1, TimeScale: 1}
	s.SeqForceScreenContentTools, s.SeqForceIntegerMV = selectScreenContentTools, selectIntegerMV
	seqs["decoder model"] = s

	for name, c := range map[string]struct {
		profile uint8
		cc      ColorConfig
	}{
		"monochrome":        {0, ColorConfig{BitDepth: 8, MonoChrome: true, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, ColorRange: true, SubsamplingX: true, SubsamplingY: true}},
		"10-bit monochrome": {0, ColorConfig{BitDepth: 10, MonoChrome: true, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, SubsamplingX: true, SubsamplingY: true}},
		"sRGB identity":     {0, ColorConfig{BitDepth: 8, ColorDescriptionPresent: true, ColorPrimaries: cpBT709, TransferCharacteristics: tcSRGB, MatrixCoefficients: mcIdentity, ColorRange: true}},
		"4:4:4":             {1, ColorConfig{BitDepth: 10, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec}},
		"4:4:4 identity":    {1, ColorConfig{BitDepth: 8, ColorDescriptionPresent: true, ColorPrimaries: 1, TransferCharacteristics: 1, MatrixCoefficients: mcIdentity}},
		"4:2:2":             {2, ColorConfig{BitDepth: 10, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, SubsamplingX: true}},
		"12-bit 4:2:0":      {2, ColorConfig{BitDepth: 12, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, SubsamplingX: true, SubsamplingY: true, ChromaSamplePosition: 1}},
		"12-bit 4:2:2":      {2, ColorConfig{BitDepth: 12, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, SubsamplingX: true}},
		"12-bit 4:4:4":      {2, ColorConfig{BitDepth: 12, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec}},
		"12-bit monochrome": {2, ColorConfig{BitDepth: 12, MonoChrome: true, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, SubsamplingX: true, SubsamplingY: true}},
		"8-bit profile 2":   {2, ColorConfig{BitDepth: 8, ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec, SubsamplingX: true}},
	} {
		s := reducedSequence(33, 17)
		s.Profile, s.ColorConfig = c.profile, c.cc
		seqs[name] = s
	}
	return seqs
}

// TestSequenceHeaderRoundTrip writes each test sequence header and
// checks that it parses back to the same header and is written again
// to the same bytes.
func TestSequenceHeaderRoundTrip(t *testing.T) {
	for name, s := range testSequences() {
		t.Run(name, func(t *testing.T) {
			data, err := AppendSequenceHeader([]byte{0xaa}, s)
			if err != nil {
				t.Fatalf("AppendSequenceHeader: %v", err)
			}
			if data[0] != 0xaa {
				t.Fatal("AppendSequenceHeader overwrote dst")
			}
			got, err := ParseSequenceHeader(data[1:])
			if err != nil {
				t.Fatalf("ParseSequenceHeader: %v", err)
			}
			if !reflect.DeepEqual(got, s) {
				t.Fatalf("parsed\n%+v\nwant\n%+v", got, s)
			}
			again, err := AppendSequenceHeader(nil, got)
			if err != nil || !bytes.Equal(again, data[1:]) {
				t.Fatalf("written again as % x, %v; first % x", again, err, data[1:])
			}
		})
	}
}

// TestParseSequenceHeaderFixtures parses the sequence headers of the
// avifenc files of internal/heif and checks them against the 'av1C'
// properties and image sizes that those files declare, which AVIF
// Section 2.2.1 requires to match.
func TestParseSequenceHeaderFixtures(t *testing.T) {
	for _, img := range fixtureImages(t) {
		tu, err := ParseTemporalUnit(img.Data, nil)
		if err != nil {
			t.Fatalf("%s: %v", img.name, err)
		}
		s, c := tu.Sequence, img.Config
		cc := &s.ColorConfig
		if s.Profile != c.SeqProfile || s.OperatingPoints[0].SeqLevelIdx != c.SeqLevelIdx0 || (s.OperatingPoints[0].SeqTier == 1) != c.SeqTier0 ||
			cc.BitDepth != c.BitDepth() || cc.MonoChrome != c.Monochrome || cc.SubsamplingX != c.ChromaSubsamplingX ||
			cc.SubsamplingY != c.ChromaSubsamplingY || cc.ChromaSamplePosition != c.ChromaSamplePosition {
			t.Errorf("%s: sequence header %+v does not match 'av1C' %+v", img.name, s, c)
		}
		if !s.StillPicture || len(tu.Frames) != 1 {
			t.Errorf("%s: still_picture %v with %d frames", img.name, s.StillPicture, len(tu.Frames))
		}
		f := tu.Frames[0].Header
		if f.UpscaledWidth != int(img.Width) || f.FrameHeight != int(img.Height) || f.FrameType != KeyFrame || !f.ShowFrame {
			t.Errorf("%s: frame %d × %d, type %d, shown %v; want a shown key frame of %d × %d",
				img.name, f.UpscaledWidth, f.FrameHeight, f.FrameType, f.ShowFrame, img.Width, img.Height)
		}
	}
}

type fixtureImage struct {
	name string
	*heif.Image
}

// fixtureImages returns the AV1 image items, colour and alpha, of the
// avifenc files of internal/heif, which THIRD_PARTY.md records.
func fixtureImages(t *testing.T) []fixtureImage {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "heif", "testdata", "*.avif"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	var imgs []fixtureImage
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := heif.Read(bytes.NewReader(data), heif.WithData)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		name := filepath.Base(p)
		imgs = append(imgs, fixtureImage{name, &f.Primary})
		if f.Alpha != nil {
			imgs = append(imgs, fixtureImage{name + " alpha", f.Alpha})
		}
	}
	return imgs
}

// TestParseSequenceHeaderErrors checks that malformed and unsupported
// sequence headers are rejected, and that every truncation of a valid
// one is.
func TestParseSequenceHeaderErrors(t *testing.T) {
	// write writes s without the check of AppendSequenceHeader, so that
	// it can break a requirement.
	write := func(s *SequenceHeader) []byte {
		var w bitWriter
		s.write(&w)
		w.trailingBits()
		return w.buf
	}
	for _, c := range []struct {
		name string
		data func() []byte
		err  error
	}{
		{"reserved profile", func() []byte { s := reducedSequence(16, 16); s.Profile = 3; return write(s) }, UnsupportedError("")},
		{"reduced without still_picture", func() []byte { s := reducedSequence(16, 16); s.StillPicture = false; return write(s) }, FormatError("")},
		{"repeated operating_point_idc", func() []byte {
			s := fullSequence()
			s.OperatingPoints[1].IDC = s.OperatingPoints[0].IDC
			return write(s)
		}, FormatError("")},
		{"zero time_scale", func() []byte { s := fullSequence(); s.TimingInfo.TimeScale = 0; return write(s) }, FormatError("")},
		{"zero num_units_in_display_tick", func() []byte { s := fullSequence(); s.TimingInfo.NumUnitsInDisplayTick = 0; return write(s) }, FormatError("")},
		{"num_ticks_per_picture_minus_1 of 2^32 - 1", func() []byte {
			s := fullSequence()
			s.TimingInfo.NumTicksPerPicture = 1 << 32
			return write(s)
		}, FormatError("")},
		{"frame ids longer than 16 bits", func() []byte {
			s := fullSequence()
			s.DeltaFrameIDLength, s.AdditionalFrameIDLength = 10, 7
			return write(s)
		}, FormatError("")},
		{"MC_IDENTITY with 4:2:0", func() []byte {
			s := reducedSequence(16, 16)
			s.ColorConfig.ColorDescriptionPresent, s.ColorConfig.ColorPrimaries, s.ColorConfig.MatrixCoefficients = true, 1, mcIdentity
			return write(s)
		}, FormatError("")},
		{"no trailing bits", func() []byte {
			data := write(reducedSequence(16, 16))
			return data[:len(data)-1]
		}, FormatError("")},
		{"nonzero padding", func() []byte { return append(write(reducedSequence(16, 16)), 0x01) }, FormatError("")},
		{"zero byte for trailing bits", func() []byte {
			data := write(reducedSequence(16, 16))
			data[len(data)-1] = 0
			return data
		}, FormatError("")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseSequenceHeader(c.data()); !sameError(err, c.err) {
				t.Fatalf("error %v, want %T", err, c.err)
			}
		})
	}
	for name, s := range testSequences() {
		data, err := AppendSequenceHeader(nil, s)
		if err != nil {
			t.Fatal(err)
		}
		for n := range len(data) {
			if _, err := ParseSequenceHeader(data[:n]); !sameError(err, FormatError("")) {
				t.Fatalf("%s cut to %d of %d bytes: error %v", name, n, len(data), err)
			}
		}
	}
}

// TestAppendSequenceHeaderErrors checks that a header that the parser
// does not return is not written.
func TestAppendSequenceHeaderErrors(t *testing.T) {
	for name, mutate := range map[string]func(s *SequenceHeader){
		"reserved profile":           func(s *SequenceHeader) { s.Profile = 3 },
		"no operating points":        func(s *SequenceHeader) { s.OperatingPoints = nil },
		"33 operating points":        func(s *SequenceHeader) { s.OperatingPoints = make([]OperatingPoint, 33) },
		"timing in reduced header":   func(s *SequenceHeader) { s.TimingInfoPresent = true },
		"order hint in reduced":      func(s *SequenceHeader) { s.EnableOrderHint, s.OrderHintBits = true, 3 },
		"12-bit profile 0":           func(s *SequenceHeader) { s.ColorConfig.BitDepth = 12 },
		"4:4:4 in profile 0":         func(s *SequenceHeader) { s.ColorConfig.SubsamplingX, s.ColorConfig.SubsamplingY = false, false },
		"colour without description": func(s *SequenceHeader) { s.ColorConfig.ColorPrimaries = 1 },
		"frame wider than its bits":  func(s *SequenceHeader) { s.FrameWidthBits = 4 },
		"tier at a low level":        func(s *SequenceHeader) { s.OperatingPoints[0].SeqTier = 1; s.OperatingPoints[0].SeqLevelIdx = 2 },
		"inferred field":             func(s *SequenceHeader) { s.SeqForceIntegerMV = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			s := reducedSequence(640, 480)
			mutate(s)
			dst := []byte{1, 2, 3}
			got, err := AppendSequenceHeader(dst, s)
			if !sameError(err, FormatError("")) || !bytes.Equal(got, dst) {
				t.Fatalf("AppendSequenceHeader = % x, %v; want dst and a FormatError", got, err)
			}
		})
	}
}
