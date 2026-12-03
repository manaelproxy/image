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
	"reflect"
	"slices"
	"testing"
)

// keyFrame returns the syntax elements of a shown key frame of the
// maximum size of seq, with one tile and the given base_q_idx; derive
// completes it.
func keyFrame(seq *SequenceHeader, baseQIdx uint8) *FrameHeader {
	f := &FrameHeader{
		FrameType: KeyFrame, ShowFrame: true, ErrorResilientMode: true, ForceIntegerMV: true,
		PrimaryRefFrame: primaryRefNone, RefreshFrameFlags: 0xff,
		UpscaledWidth: seq.MaxFrameWidth, FrameHeight: seq.MaxFrameHeight, SuperresDenom: superresNum,
		DisableFrameEndUpdateCDF: seq.ReducedStillPictureHeader,
		TileInfo:                 TileInfo{UniformSpacing: true},
		Quantization:             QuantizationParams{BaseQIdx: baseQIdx},
		LoopFilter:               LoopFilterParams{Level: [4]uint8{10, 12, 3, 4}, Sharpness: 2, DeltaEnabled: true, RefDeltas: defaultRefDeltas},
		CDEF:                     CDEFParams{Damping: 4},
		TxMode:                   TxModeSelect,
	}
	f.RenderWidth, f.RenderHeight = f.UpscaledWidth, f.FrameHeight
	return f
}

// derive sets the fields of f that the syntax derives and that write
// needs: the frame size after superres and in mode info units, the tile
// layout of uniform spacing, and the lossless state.
func derive(seq *SequenceHeader, f *FrameHeader) {
	f.FrameWidth = (f.UpscaledWidth*superresNum + f.SuperresDenom/2) / f.SuperresDenom
	f.MiCols = 2 * ((f.FrameWidth + 7) >> 3)
	f.MiRows = 2 * ((f.FrameHeight + 7) >> 3)
	t := &f.TileInfo
	if t.UniformSpacing {
		sbCols, sbRows, sbShift := superblock(seq, f.MiCols, f.MiRows)
		w := (sbCols + 1<<t.TileColsLog2 - 1) >> t.TileColsLog2
		h := (sbRows + 1<<t.TileRowsLog2 - 1) >> t.TileRowsLog2
		t.MiColStarts = uniformStarts(sbCols, w, sbShift, f.MiCols)
		t.MiRowStarts = uniformStarts(sbRows, h, sbShift, f.MiRows)
		t.TileCols, t.TileRows = len(t.MiColStarts)-1, len(t.MiRowStarts)-1
	}
	f.deriveLossless()
}

// build writes f, which holds the syntax elements of an intra frame and
// the fields that derive sets, without checks, and returns the bytes and
// what ParseFrameHeader reads from them.
func build(t *testing.T, seq *SequenceHeader, h OBUHeader, f *FrameHeader) ([]byte, *FrameHeader) {
	t.Helper()
	var w bitWriter
	f.write(&w, seq, h, nil)
	w.trailingBits()
	got, err := ParseFrameHeader(seq, h, w.buf)
	if err != nil {
		t.Fatalf("ParseFrameHeader: %v", err)
	}
	return w.buf, got
}

// withSeq returns a copy of reducedSequence(w, h) changed by mutate.
func withSeq(w, h int, mutate func(*SequenceHeader)) *SequenceHeader {
	s := reducedSequence(w, h)
	mutate(s)
	return s
}

type frameCase struct {
	name string
	seq  *SequenceHeader
	h    OBUHeader
	f    func(seq *SequenceHeader) *FrameHeader
	// check checks the fields that the syntax derives.
	check func(t *testing.T, f *FrameHeader)
	// noncanonical reports syntax elements that the parser changes, so
	// that AppendFrameHeader writes other bytes for what it reads.
	noncanonical bool
}

func frameCases() []frameCase {
	reduced := reducedSequence(1000, 600)
	return []frameCase{
		{name: "minimal", seq: reduced, f: func(s *SequenceHeader) *FrameHeader { return keyFrame(s, 100) },
			check: func(t *testing.T, f *FrameHeader) {
				if f.MiCols != 250 || f.MiRows != 150 || f.TileInfo.NumTiles() != 1 || f.CodedLossless || f.TxMode != TxModeSelect {
					t.Errorf("MiCols %d, MiRows %d, %d tiles, lossless %v, TxMode %d", f.MiCols, f.MiRows, f.TileInfo.NumTiles(), f.CodedLossless, f.TxMode)
				}
			}},
		{name: "uniform tiles", seq: reducedSequence(4096, 2304), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 60)
			f.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 2, TileRowsLog2: 1, ContextUpdateTileID: 5, TileSizeBytes: 2}
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			ti := f.TileInfo
			if ti.TileCols != 4 || ti.TileRows != 2 || !slices.Equal(ti.MiColStarts, []int{0, 256, 512, 768, 1024}) || !slices.Equal(ti.MiRowStarts, []int{0, 288, 576}) {
				t.Errorf("tiles %+v", ti)
			}
		}},
		{name: "uniform tiles of a small frame", seq: reducedSequence(100, 100), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 60)
			// Two superblocks across allow at most TileColsLog2 1.
			f.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 1, TileRowsLog2: 1, ContextUpdateTileID: 3, TileSizeBytes: 4}
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			if ti := f.TileInfo; ti.TileCols != 2 || ti.TileRows != 2 || !slices.Equal(ti.MiColStarts, []int{0, 16, 26}) {
				t.Errorf("tiles %+v", ti)
			}
		}},
		{name: "minimum tiles of a wide frame", seq: reducedSequence(8192, 64), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 60)
			// MAX_TILE_WIDTH needs TileColsLog2 1 at least.
			f.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 1, TileSizeBytes: 1}
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			if ti := f.TileInfo; ti.TileCols != 2 || ti.TileRows != 1 {
				t.Errorf("tiles %+v", ti)
			}
		}},
		{name: "explicit tiles", seq: withSeq(1000, 600, func(s *SequenceHeader) { s.Use128x128Superblock = true }), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 60)
			// Superblocks of 32 mode info units: 8 across, 5 down.
			f.TileInfo = TileInfo{TileCols: 3, TileRows: 2, MiColStarts: []int{0, 96, 128, 250}, MiRowStarts: []int{0, 32, 150},
				ContextUpdateTileID: 4, TileSizeBytes: 3}
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			if ti := f.TileInfo; ti.TileColsLog2 != 2 || ti.TileRowsLog2 != 1 || ti.NumTiles() != 6 {
				t.Errorf("tiles %+v", ti)
			}
		}},
		{name: "superres", seq: withSeq(1000, 600, func(s *SequenceHeader) { s.EnableSuperres = true }),
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 0)
				f.UseSuperres, f.SuperresDenom, f.AllowScreenContentTools = true, 16, true
				return f
			}, check: func(t *testing.T, f *FrameHeader) {
				// Lossless, but not all lossless, and no intra block copy
				// while the frame is scaled.
				if f.FrameWidth != 500 || f.UpscaledWidth != 1000 || f.MiCols != 126 || !f.CodedLossless || f.AllLossless || f.AllowIntraBC {
					t.Errorf("width %d of %d, MiCols %d, lossless %v, all lossless %v, intra block copy %v",
						f.FrameWidth, f.UpscaledWidth, f.MiCols, f.CodedLossless, f.AllLossless, f.AllowIntraBC)
				}
			}},
		{name: "render size", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 30)
			f.RenderWidth, f.RenderHeight = 65536, 1
			return f
		}},
		{name: "intra block copy", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 30)
			f.AllowScreenContentTools, f.AllowIntraBC = true, true
			f.DeltaQPresent, f.DeltaQRes = true, 1
			f.LoopFilter = LoopFilterParams{DeltaEnabled: true, RefDeltas: defaultRefDeltas}
			f.CDEF = CDEFParams{Damping: 3}
			return f
		}},
		{name: "lossless", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 0)
			f.LoopFilter = LoopFilterParams{DeltaEnabled: true, RefDeltas: defaultRefDeltas}
			f.CDEF = CDEFParams{Damping: 3}
			f.TxMode = Only4x4
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			if !f.CodedLossless || !f.AllLossless || f.LosslessArray != [8]bool{true, true, true, true, true, true, true, true} {
				t.Errorf("lossless %v %v %v", f.CodedLossless, f.AllLossless, f.LosslessArray)
			}
		}},
		{name: "chroma delta makes lossy", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 0)
			f.Quantization.DeltaQUDc, f.Quantization.DeltaQVDc = -3, -3
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			if f.CodedLossless {
				t.Error("coded lossless with a chroma delta")
			}
		}},
		{name: "segmentation", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 50)
			sg := &f.Segmentation
			sg.Enabled = true
			sg.FeatureEnabled[1][0], sg.FeatureData[1][0] = true, -256 // Clipped to -255.
			sg.FeatureEnabled[2][1], sg.FeatureData[2][1] = true, -64  // Clipped to -63.
			sg.FeatureEnabled[3][4], sg.FeatureData[3][4] = true, 63
			sg.FeatureEnabled[6][5], sg.FeatureData[6][5] = true, 7
			sg.FeatureEnabled[4][6] = true
			return f
		}, check: func(t *testing.T, f *FrameHeader) {
			sg := f.Segmentation
			if !sg.UpdateMap || sg.TemporalUpdate || !sg.UpdateData || sg.FeatureData[1][0] != -255 || sg.FeatureData[2][1] != -63 ||
				sg.FeatureData[3][4] != 63 || sg.FeatureData[6][5] != 7 || !sg.SegIDPreSkip || sg.LastActiveSegID != 6 {
				t.Errorf("segmentation %+v", sg)
			}
			if !f.LosslessArray[1] || f.LosslessArray[0] || f.CodedLossless {
				t.Errorf("lossless %v, coded lossless %v", f.LosslessArray, f.CodedLossless)
			}
		}, noncanonical: true},
		{name: "delta q and loop filter deltas", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.DeltaQPresent, f.DeltaQRes, f.DeltaLFPresent, f.DeltaLFRes, f.DeltaLFMulti = true, 2, true, 1, true
			f.Quantization.DeltaQYDc, f.Quantization.DeltaQUAc, f.Quantization.DeltaQVAc = 63, -64, -64
			f.LoopFilter.DeltaUpdate = true
			f.LoopFilter.RefDeltas[2], f.LoopFilter.RefDeltas[7], f.LoopFilter.ModeDeltas[1] = 5, -64, -3
			return f
		}},
		{name: "no loop filter deltas", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.LoopFilter.Level, f.LoopFilter.DeltaEnabled = [4]uint8{0, 63, 63, 0}, false
			return f
		}},
		{name: "luma filter off", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			// The chroma levels are not coded.
			f.LoopFilter.Level = [4]uint8{}
			return f
		}},
		{name: "cdef", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.CDEF = CDEFParams{Damping: 6, Bits: 3}
			for i := range 8 {
				f.CDEF.YPriStrength[i], f.CDEF.YSecStrength[i] = uint8(15-i), []uint8{0, 1, 2, 4}[i%4]
				f.CDEF.UVPriStrength[i], f.CDEF.UVSecStrength[i] = uint8(i), []uint8{4, 2, 1, 0}[i%4]
			}
			return f
		}},
		{name: "cdef monochrome", seq: withSeq(64, 64, func(s *SequenceHeader) {
			s.ColorConfig.MonoChrome, s.ColorConfig.ColorRange = true, true
		}), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.LoopFilter.Level[2], f.LoopFilter.Level[3] = 0, 0
			f.CDEF = CDEFParams{Damping: 5, Bits: 1, YPriStrength: [8]uint8{3, 7}, YSecStrength: [8]uint8{4, 1}}
			f.LoopRestoration = LoopRestorationParams{Type: [3]RestorationType{RestoreSgrproj}, UsesLr: true, Size: [3]int{128, 128, 128}}
			return f
		}},
		{name: "loop restoration", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.LoopRestoration = LoopRestorationParams{Type: [3]RestorationType{RestoreWiener, RestoreSgrproj, RestoreSwitchable}, UsesLr: true, Size: [3]int{256, 128, 128}}
			return f
		}},
		{name: "loop restoration of luma", seq: reduced, f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.LoopRestoration = LoopRestorationParams{Type: [3]RestorationType{RestoreWiener}, UsesLr: true, Size: [3]int{64, 64, 64}}
			return f
		}},
		{name: "loop restoration with 128x128 superblocks", seq: withSeq(1000, 600, func(s *SequenceHeader) { s.Use128x128Superblock = true }),
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 120)
				f.LoopRestoration = LoopRestorationParams{Type: [3]RestorationType{RestoreNone, RestoreNone, RestoreWiener}, UsesLr: true, Size: [3]int{128, 64, 64}}
				return f
			}},
		{name: "quantizer matrices", seq: withSeq(1000, 600, func(s *SequenceHeader) { s.ColorConfig.SeparateUVDeltaQ = true }),
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 120)
				f.Quantization = QuantizationParams{BaseQIdx: 120, DeltaQUDc: 4, DeltaQUAc: 5, DeltaQVDc: -6, DeltaQVAc: 7, UsingQMatrix: true, QMY: 3, QMU: 9, QMV: 15}
				return f
			}, check: func(t *testing.T, f *FrameHeader) {
				if f.SegQMLevel[2][7] != 15 || f.SegQMLevel[0][0] != 3 {
					t.Errorf("SegQMLevel %v", f.SegQMLevel)
				}
			}},
		{name: "film grain not applied", seq: withSeq(1000, 600, func(s *SequenceHeader) { s.FilmGrainParamsPresent = true }),
			f: func(s *SequenceHeader) *FrameHeader { return keyFrame(s, 120) }},
		{name: "film grain", seq: fullSequence(), h: OBUHeader{Type: OBUFrameHeader, HasExtension: true},
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 120)
				f.AllowScreenContentTools = true
				f.FilmGrain = testFilmGrain()
				return f
			}},
		{name: "film grain with chroma scaled from luma", seq: fullSequence(), h: OBUHeader{Type: OBUFrameHeader, HasExtension: true},
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 120)
				f.AllowScreenContentTools = true
				f.FilmGrain = FilmGrainParams{
					ApplyGrain: true, GrainSeed: 1, UpdateGrain: true, NumYPoints: 1, PointYValue: [maxYPoints]uint8{128}, PointYScaling: [maxYPoints]uint8{255},
					ChromaScalingFromLuma: true, ScalingShift: 8, ARCoeffsCb: [maxARCoeffsUV]int8{-128}, ARCoeffsCr: [maxARCoeffsUV]int8{127},
					ARCoeffShift: 9, GrainScaleShift: 3,
				}
				return f
			}},
		{name: "film grain without luma points", seq: fullSequence(), h: OBUHeader{Type: OBUFrameHeader, HasExtension: true},
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 120)
				f.AllowScreenContentTools = true
				f.FilmGrain = FilmGrainParams{ApplyGrain: true, GrainSeed: 0xffff, UpdateGrain: true, ScalingShift: 11, ARCoeffLag: 2, ARCoeffShift: 6, ClipToRestrictedRange: true}
				return f
			}},
		{name: "film grain in a hidden showable frame", seq: fullSequence(), h: OBUHeader{Type: OBUFrameHeader, HasExtension: true},
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 120)
				f.ShowFrame, f.ShowableFrame, f.ErrorResilientMode, f.RefreshFrameFlags = false, true, false, 0x0f
				f.AllowScreenContentTools = true
				f.FilmGrain = testFilmGrain()
				return f
			}},
		{name: "film grain in a monochrome frame", seq: withSeq(1000, 600, func(s *SequenceHeader) {
			s.ColorConfig.MonoChrome, s.FilmGrainParamsPresent = true, true
		}), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			g := testFilmGrain()
			g.NumCbPoints, g.PointCbValue, g.PointCbScaling, g.CbMult, g.CbLumaMult, g.CbOffset = 0, [maxChromaPoints]uint8{}, [maxChromaPoints]uint8{}, 0, 0, 0
			g.NumCrPoints, g.PointCrValue, g.PointCrScaling, g.CrMult, g.CrLumaMult, g.CrOffset = 0, [maxChromaPoints]uint8{}, [maxChromaPoints]uint8{}, 0, 0, 0
			g.ARCoeffsCb, g.ARCoeffsCr = [maxARCoeffsUV]int8{}, [maxARCoeffsUV]int8{}
			f.FilmGrain = g
			return f
		}},
		{name: "film grain in 4:4:4 for Cb only", seq: withSeq(1000, 600, func(s *SequenceHeader) {
			s.Profile, s.FilmGrainParamsPresent = 1, true
			s.ColorConfig.SubsamplingX, s.ColorConfig.SubsamplingY = false, false
		}), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 120)
			f.FilmGrain = FilmGrainParams{
				ApplyGrain: true, UpdateGrain: true, NumCbPoints: 2, PointCbValue: [maxChromaPoints]uint8{0, 255}, PointCbScaling: [maxChromaPoints]uint8{9, 99},
				ScalingShift: 9, ARCoeffLag: 1, ARCoeffsCb: [maxARCoeffsUV]int8{1, 2, 3, 4}, ARCoeffShift: 7, CbMult: 1, CbLumaMult: 2, CbOffset: 511,
			}
			return f
		}},
		{name: "full sequence", seq: fullSequence(), h: OBUHeader{Type: OBUFrameHeader, HasExtension: true},
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 200)
				f.DisableCDFUpdate, f.DisableFrameEndUpdateCDF = false, false
				f.CurrentFrameID, f.OrderHint = 0xbeef, 0x55
				f.FrameSizeOverride, f.UpscaledWidth, f.FrameHeight, f.RenderWidth, f.RenderHeight = true, 333, 222, 333, 222
				f.BufferRemovalTimePresent = true
				f.BufferRemovalTime[0], f.BufferRemovalTime[2] = 0xfff, 1
				f.AllowScreenContentTools = true
				return f
			}},
		{name: "full sequence in a higher layer", seq: fullSequence(), h: OBUHeader{Type: OBUFrameHeader, HasExtension: true, TemporalID: 1},
			f: func(s *SequenceHeader) *FrameHeader {
				f := keyFrame(s, 200)
				f.DisableFrameEndUpdateCDF = true
				f.BufferRemovalTimePresent = true
				f.BufferRemovalTime[0] = 7 // The third operating point is spatial layer 0 and 1 but temporal 0 only.
				f.AllowScreenContentTools = true
				return f
			}},
		{name: "decoder model timing", seq: testSequences()["decoder model"], f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 200)
			f.FramePresentationTime = 0x1ff
			return f
		}},
		{name: "hidden key frame", seq: fullSequence(), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 200)
			f.ShowFrame, f.ShowableFrame, f.ErrorResilientMode, f.RefreshFrameFlags = false, true, true, 0x0f
			f.RefOrderHintPresent, f.RefOrderHint = true, [8]uint32{1, 2, 3, 4, 5, 6, 7, 127}
			f.AllowScreenContentTools = true
			return f
		}},
		{name: "intra-only frame", seq: fullSequence(), f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 200)
			f.FrameType, f.ShowFrame, f.ShowableFrame, f.ErrorResilientMode, f.RefreshFrameFlags = IntraOnlyFrame, true, true, false, 0x01
			f.AllowScreenContentTools = true
			return f
		}},
		{name: "screen content without order hints", seq: testSequences()["no timing"], f: func(s *SequenceHeader) *FrameHeader {
			f := keyFrame(s, 200)
			f.ShowFrame, f.ShowableFrame, f.RefreshFrameFlags = false, false, 0x80
			return f
		}},
	}
}

// TestFrameHeader writes each case, checks what ParseFrameHeader reads
// back, and checks that AppendFrameHeader writes it to the same bytes,
// as a frame header OBU and as the start of a frame OBU.
func TestFrameHeader(t *testing.T) {
	for _, c := range frameCases() {
		t.Run(c.name, func(t *testing.T) {
			h := c.h
			if h.Type == 0 {
				h.Type = OBUFrameHeader
			}
			f := c.f(c.seq)
			derive(c.seq, f)
			data, got := build(t, c.seq, h, f)
			if c.check != nil {
				c.check(t, got)
			}
			again, err := AppendFrameHeader([]byte{0xaa}, c.seq, h, got, true)
			if err != nil || again[0] != 0xaa || !c.noncanonical && !bytes.Equal(again[1:], data) {
				t.Fatalf("AppendFrameHeader = % x, %v; want % x", again, err, data)
			}
			inFrame, err := AppendFrameHeader(nil, c.seq, h, got, false)
			if err != nil {
				t.Fatalf("AppendFrameHeader for a frame OBU: %v", err)
			}
			r := &bitReader{data: inFrame}
			if f2, err := parseUncompressedHeader(r, c.seq, h, nil); err != nil || !reflect.DeepEqual(f2, got) || !r.byteAlignment() || r.pos != len(inFrame)*8 {
				t.Fatalf("frame OBU header reads back %v", err)
			}
		})
	}
}

// TestFrameHeaderFixtures writes the frame headers of the avifenc files
// of internal/heif again and checks that AppendFrameHeader reproduces
// the bytes avifenc wrote.
func TestFrameHeaderFixtures(t *testing.T) {
	for _, img := range fixtureImages(t) {
		data := img.Data
		var seq *SequenceHeader
		for len(data) > 0 {
			o, n, err := ReadOBU(data)
			if err != nil {
				t.Fatal(err)
			}
			data = data[n:]
			switch o.Header.Type {
			case OBUSequenceHeader:
				if seq, err = ParseSequenceHeader(o.Payload); err != nil {
					t.Fatal(err)
				}
				again, err := AppendSequenceHeader(nil, seq)
				if err != nil || !bytes.Equal(again, o.Payload) {
					t.Errorf("%s: sequence header written again as % x, %v; avifenc wrote % x", img.name, again, err, o.Payload)
				}
			case OBUFrame:
				r := &bitReader{data: o.Payload}
				f, err := parseUncompressedHeader(r, seq, o.Header, nil)
				if err != nil || !r.byteAlignment() {
					t.Fatalf("%s: %v", img.name, err)
				}
				again, err := AppendFrameHeader(nil, seq, o.Header, f, false)
				if err != nil || !bytes.Equal(again, o.Payload[:r.pos>>3]) {
					t.Errorf("%s: frame header written again as % x, %v; avifenc wrote % x", img.name, again, err, o.Payload[:r.pos>>3])
				}
			}
		}
	}
}

// TestShowExistingFrame checks the header of show_existing_frame, which
// reads three fields only.
func TestShowExistingFrame(t *testing.T) {
	seq := testSequences()["decoder model"]
	var w bitWriter
	w.flag(true)
	w.f(3, 5)
	w.f(seq.DecoderModelInfo.FramePresentationTimeLength, 0x1aa)
	w.f(seq.AdditionalFrameIDLength+seq.DeltaFrameIDLength, 0x1234)
	w.trailingBits()
	f, err := ParseFrameHeader(seq, OBUHeader{Type: OBUFrameHeader}, w.buf)
	if err != nil {
		t.Fatal(err)
	}
	if want := (FrameHeader{ShowExistingFrame: true, FrameToShowMapIdx: 5, FramePresentationTime: 0x1aa, DisplayFrameID: 0x1234}); !reflect.DeepEqual(*f, want) {
		t.Fatalf("got %+v", *f)
	}
	if _, err := AppendFrameHeader(nil, seq, OBUHeader{Type: OBUFrameHeader}, f, true); !sameError(err, FormatError("")) {
		t.Fatalf("AppendFrameHeader wrote show_existing_frame: %v", err)
	}
}

// TestParseFrameHeaderErrors checks that malformed and unsupported frame
// headers are rejected, and that every truncation of a valid one is.
func TestParseFrameHeaderErrors(t *testing.T) {
	full := fullSequence()
	h := OBUHeader{Type: OBUFrameHeader}
	written := func(seq *SequenceHeader, f *FrameHeader) []byte {
		derive(seq, f)
		var w bitWriter
		f.write(&w, seq, h, nil)
		w.trailingBits()
		return w.buf
	}
	frameType := func(ft FrameType) []byte {
		var w bitWriter
		w.flag(false)
		w.f(2, uint32(ft))
		w.f(30, 0x2aaaaaaa)
		return w.buf
	}
	grain := withSeq(64, 64, func(s *SequenceHeader) { s.FilmGrainParamsPresent = true })
	// filmGrain writes a key frame with the parameters of testFilmGrain
	// changed by mutate.
	filmGrain := func(mutate func(g *FilmGrainParams)) func(*SequenceHeader) []byte {
		return func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			f.FilmGrain = testFilmGrain()
			mutate(&f.FilmGrain)
			return written(s, f)
		}
	}
	for _, c := range []struct {
		name string
		seq  *SequenceHeader
		data func(seq *SequenceHeader) []byte
		err  error
	}{
		{"inter frame", full, func(*SequenceHeader) []byte { return frameType(InterFrame) }, UnsupportedError("")},
		{"switch frame", full, func(*SequenceHeader) []byte { return frameType(SwitchFrame) }, UnsupportedError("")},
		{"15 film grain luma points", grain, filmGrain(func(g *FilmGrainParams) { g.NumYPoints = 15 }), FormatError("")},
		{"11 film grain Cb points", grain, filmGrain(func(g *FilmGrainParams) { g.NumCbPoints = 11 }), FormatError("")},
		{"11 film grain Cr points", grain, filmGrain(func(g *FilmGrainParams) { g.NumCrPoints = 11 }), FormatError("")},
		{"film grain luma points in decreasing order", grain, filmGrain(func(g *FilmGrainParams) { g.PointYValue[3] = 0 }), FormatError("")},
		{"two film grain Cb points of one value", grain, filmGrain(func(g *FilmGrainParams) { g.PointCbValue[1] = g.PointCbValue[0] }), FormatError("")},
		{"film grain Cr points in decreasing order", grain, filmGrain(func(g *FilmGrainParams) { g.PointCrValue[9] = 1 }), FormatError("")},
		{"4:2:0 film grain for Cb only", grain, filmGrain(func(g *FilmGrainParams) { g.NumCrPoints = 0 }), FormatError("")},
		{"4:2:0 film grain for Cr only", grain, filmGrain(func(g *FilmGrainParams) { g.NumCbPoints = 0 }), FormatError("")},
		{"intra-only frame refreshing every frame", full, func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			f.FrameType, f.ErrorResilientMode, f.ShowableFrame = IntraOnlyFrame, false, true
			f.AllowScreenContentTools = true
			return written(s, f)
		}, FormatError("")},
		{"frame larger than the maximum", full, func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			f.FrameSizeOverride, f.FrameHeight = true, s.MaxFrameHeight+1
			f.AllowScreenContentTools = true
			return written(s, f)
		}, FormatError("")},
		{"delta_q_present in a lossless frame", reducedSequence(64, 64), func(s *SequenceHeader) []byte {
			f := keyFrame(s, 10)
			f.Segmentation.Enabled = true
			for i := range maxSegments {
				f.Segmentation.FeatureEnabled[i][0], f.Segmentation.FeatureData[i][0] = true, -255
			}
			f.DeltaQPresent = true
			derive(s, f)
			// write leaves out the loop filter of a lossless frame.
			return written(s, f)
		}, FormatError("")},
		{"context_update_tile_id outside the frame", reducedSequence(1000, 600), func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			f.TileInfo = TileInfo{TileCols: 3, TileRows: 1, MiColStarts: []int{0, 16, 32, 250}, MiRowStarts: []int{0, 150}, ContextUpdateTileID: 3, TileSizeBytes: 1}
			return written(s, f)
		}, FormatError("")},
		{"more than 64 tile columns", reducedSequence(65536, 64), func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			starts := make([]int, 66)
			for i := range starts {
				starts[i] = 16 * i
			}
			starts[65] = 16384
			f.TileInfo = TileInfo{TileCols: 65, TileRows: 1, MiColStarts: starts, MiRowStarts: []int{0, 16}, TileSizeBytes: 1}
			return written(s, f)
		}, FormatError("")},
		{"no trailing bits", full, func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			f.AllowScreenContentTools = true
			data := written(s, f)
			return data[:len(data)-1]
		}, FormatError("")},
		{"nonzero padding", full, func(s *SequenceHeader) []byte {
			f := keyFrame(s, 30)
			f.AllowScreenContentTools = true
			return append(written(s, f), 0, 1)
		}, FormatError("")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseFrameHeader(c.seq, h, c.data(c.seq)); !sameError(err, c.err) {
				t.Fatalf("error %v, want %T", err, c.err)
			}
		})
	}
	for _, c := range frameCases() {
		hh := c.h
		f := c.f(c.seq)
		derive(c.seq, f)
		var w bitWriter
		f.write(&w, c.seq, hh, nil)
		w.trailingBits()
		for n := range len(w.buf) {
			if _, err := ParseFrameHeader(c.seq, hh, w.buf[:n]); !sameError(err, FormatError("")) {
				t.Fatalf("%s cut to %d of %d bytes: error %v", c.name, n, len(w.buf), err)
			}
		}
	}
}

// TestAppendFrameHeaderErrors checks that a header that the parser does
// not return is not written.
func TestAppendFrameHeaderErrors(t *testing.T) {
	seq := reducedSequence(1000, 600)
	h := OBUHeader{Type: OBUFrameHeader}
	valid := func() *FrameHeader {
		f := keyFrame(seq, 100)
		derive(seq, f)
		return f
	}
	for name, mutate := range map[string]func(f *FrameHeader){
		"inter frame":             func(f *FrameHeader) { f.FrameType = InterFrame },
		"show_existing_frame":     func(f *FrameHeader) { f.ShowExistingFrame = true },
		"no tiles":                func(f *FrameHeader) { f.TileInfo.TileCols = 0 },
		"tile starts":             func(f *FrameHeader) { f.TileInfo.MiColStarts = nil },
		"wrong derived lossless":  func(f *FrameHeader) { f.CodedLossless = true },
		"wrong frame width":       func(f *FrameHeader) { f.FrameWidth-- },
		"hidden frame in reduced": func(f *FrameHeader) { f.ShowFrame = false },
		"cdef bits":               func(f *FrameHeader) { f.CDEF.Bits = 9 },
		"secondary strength 3":    func(f *FrameHeader) { f.CDEF.YSecStrength[0] = 3 },
		"zero mode info columns":  func(f *FrameHeader) { f.MiCols = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			f := valid()
			mutate(f)
			dst := []byte{9}
			got, err := AppendFrameHeader(dst, seq, h, f, true)
			if !sameError(err, FormatError("")) || !bytes.Equal(got, dst) {
				t.Fatalf("AppendFrameHeader = % x, %v; want dst and a FormatError", got, err)
			}
		})
	}
}

// interRefs returns the state of eight reference frames of seq for the
// tests of inter frame headers: slot i holds a hidden key frame of 1024
// × 600, with the order hint hints[i] and the frame id 100 + i, which
// mutate, if not nil, may change. The frame id of the last frame is 120.
func interRefs(seq *SequenceHeader, hints [numRefFrames]uint32, mutate func(i int, f *FrameHeader)) *refState {
	s := &refState{started: true, frameID: 120}
	for i := range s.slots {
		f := keyFrame(seq, 60)
		f.ShowFrame, f.ShowableFrame, f.ErrorResilientMode = false, true, false
		f.FrameSizeOverride, f.UpscaledWidth, f.FrameHeight = true, 1024, 600
		f.RenderWidth, f.RenderHeight = 1024, 600
		f.OrderHint, f.CurrentFrameID = hints[i], uint32(100+i)
		if mutate != nil {
			mutate(i, f)
		}
		derive(seq, f)
		s.slots[i] = refSlot{valid: true, frameID: f.CurrentFrameID, orderHint: f.OrderHint, showable: true, seq: seq, hdr: f}
	}
	return s
}

// testHints are order hints of reference frames, some before and some
// after the order hint 10 of interFrame.
var testHints = [numRefFrames]uint32{9, 8, 12, 6, 14, 7, 11, 5}

// interFrame returns the syntax elements of a shown inter frame of seq,
// of 1024 × 600 samples, with the order hint 10 and the frame id 121,
// predicted from slots 0 to 6 with LAST_FRAME as its primary reference
// frame; derive completes it.
func interFrame(seq *SequenceHeader) *FrameHeader {
	f := keyFrame(seq, 80)
	f.FrameType, f.ShowableFrame, f.ErrorResilientMode, f.ForceIntegerMV = InterFrame, true, false, false
	f.FrameSizeOverride, f.UpscaledWidth, f.FrameHeight = true, 1024, 600
	f.RenderWidth, f.RenderHeight = 1024, 600
	f.PrimaryRefFrame, f.RefreshFrameFlags = 0, 0x01
	f.RefFrameIdx = [refsPerFrame]uint8{0, 1, 2, 3, 4, 5, 6}
	f.OrderHint, f.CurrentFrameID = 10, 121
	f.InterpolationFilter = Switchable
	return f
}

// buildInter writes the inter frame f, which derive has completed,
// against refs without checks, and returns the bytes and what the parser
// reads from them against a copy of refs.
func buildInter(t *testing.T, seq *SequenceHeader, f *FrameHeader, refs *refState) ([]byte, *FrameHeader) {
	t.Helper()
	h := OBUHeader{Type: OBUFrameHeader}
	var w bitWriter
	f.write(&w, seq, h, refs)
	w.trailingBits()
	c := *refs
	r := &bitReader{data: w.buf}
	got, err := parseUncompressedHeader(r, seq, h, &c)
	if err != nil {
		t.Fatalf("parseUncompressedHeader: %v", err)
	}
	if !r.trailingBits() {
		t.Fatal("no trailing bits after the header")
	}
	return w.buf, got
}

type interCase struct {
	name string
	// seq, if not nil, changes the sequence header, fullSequence.
	seq func(*SequenceHeader)
	// hints are the order hints of the reference frames, or testHints
	// if all are 0, and mutate changes their headers.
	hints  [numRefFrames]uint32
	mutate func(i int, f *FrameHeader)
	// f changes interFrame.
	f func(f *FrameHeader)
	// check checks what the parser reads.
	check func(t *testing.T, got *FrameHeader)
}

// testGm are global motion parameters of each type that
// read_global_param() can code, indexed by reference frame: TRANSLATION
// with high precision motion vectors for LAST2_FRAME, ROTZOOM for
// LAST3_FRAME and AFFINE for GOLDEN_FRAME, at the limits of their ranges
// for some, and the identity for the rest.
func testGm() (types [totalRefsPerFrame]GlobalMotionType, params [totalRefsPerFrame][6]int32) {
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		params[ref] = identityGm
	}
	const one = 1 << warpedModelPrecBits
	types[2], params[2] = Translation, [6]int32{37 << 13, -200 << 13, one, 0, 0, one}
	types[3], params[3] = RotZoom, [6]int32{1000 << 10, -5 << 10, one + 2*300, -2 * 123, 2 * 123, one + 2*300}
	types[4], params[4] = Affine, [6]int32{-4096 << 10, 4096 << 10, one - 2*50, 2 * 77, -2 * 3, one + 2*4096}
	return types, params
}

func interCases() []interCase {
	gmTypes, gmParams := testGm()
	return []interCase{
		{name: "explicit references", f: func(f *FrameHeader) {
			f.RefFrameIdx = [refsPerFrame]uint8{3, 1, 4, 1, 5, 2, 6}
			f.PrimaryRefFrame = 2
			f.AllowHighPrecisionMV, f.InterpolationFilter, f.IsMotionModeSwitchable = true, EightTapSharp, true
			f.UseRefFrameMVs, f.ReferenceSelect, f.SkipModePresent, f.AllowWarpedMotion = true, true, true, true
		}, check: func(t *testing.T, got *FrameHeader) {
			wantHints := [totalRefsPerFrame]uint32{0, 6, 8, 14, 8, 7, 12, 11}
			wantBias := [totalRefsPerFrame]bool{false, false, false, true, false, false, true, true}
			if got.OrderHints != wantHints || got.RefFrameSignBias != wantBias {
				t.Errorf("OrderHints %v and RefFrameSignBias %v, want %v and %v", got.OrderHints, got.RefFrameSignBias, wantHints, wantBias)
			}
			// The latest frame before 10 is LAST2_FRAME, of order hint
			// 8, and the earliest after it ALTREF_FRAME, of 11.
			if !got.SkipModePresent || got.SkipModeFrame != [2]uint8{2, 7} {
				t.Errorf("skip mode %v with %v, want LAST2_FRAME and ALTREF_FRAME", got.SkipModePresent, got.SkipModeFrame)
			}
			if !got.AllowHighPrecisionMV || got.InterpolationFilter != EightTapSharp || !got.IsMotionModeSwitchable ||
				!got.UseRefFrameMVs || !got.ReferenceSelect || !got.AllowWarpedMotion {
				t.Errorf("got %+v", got)
			}
		}},
		// The set frame refs process takes ALTREF_FRAME, BWDREF_FRAME
		// and ALTREF2_FRAME after the frame, latest, earliest and next
		// earliest, and the rest before it, latest first.
		{name: "references signalled in short", f: func(f *FrameHeader) {
			f.FrameRefsShortSignaling, f.LastFrameIdx, f.GoldFrameIdx = true, 0, 3
			f.RefFrameIdx = [refsPerFrame]uint8{0, 1, 5, 3, 6, 2, 4}
		}, check: func(t *testing.T, got *FrameHeader) {
			if want := [refsPerFrame]uint8{0, 1, 5, 3, 6, 2, 4}; got.RefFrameIdx != want {
				t.Errorf("RefFrameIdx %v, want %v", got.RefFrameIdx, want)
			}
		}},
		// With no frame left before the frame, LAST2_FRAME and LAST3_FRAME
		// take the earliest frame of all.
		{name: "references signalled in short, all but two after the frame", hints: [numRefFrames]uint32{9, 10, 11, 6, 12, 13, 14, 15}, f: func(f *FrameHeader) {
			f.FrameRefsShortSignaling, f.LastFrameIdx, f.GoldFrameIdx = true, 0, 3
			f.RefFrameIdx = [refsPerFrame]uint8{0, 3, 3, 3, 1, 2, 7}
		}, check: func(t *testing.T, got *FrameHeader) {
			if want := [refsPerFrame]uint8{0, 3, 3, 3, 1, 2, 7}; got.RefFrameIdx != want {
				t.Errorf("RefFrameIdx %v, want %v", got.RefFrameIdx, want)
			}
		}},
		{name: "size of a reference frame, with superres", mutate: func(i int, f *FrameHeader) {
			if i == 2 {
				f.UpscaledWidth, f.FrameHeight, f.RenderWidth, f.RenderHeight = 1280, 720, 1000, 700
			}
		}, f: func(f *FrameHeader) {
			f.UpscaledWidth, f.FrameHeight, f.RenderWidth, f.RenderHeight = 1280, 720, 1000, 700
			f.UseSuperres, f.SuperresDenom = true, 12
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.UpscaledWidth != 1280 || got.FrameWidth != 853 || got.FrameHeight != 720 || got.RenderWidth != 1000 || got.RenderHeight != 700 || got.MiCols != 214 {
				t.Errorf("frame of %d (%d) × %d, rendered at %d × %d, %d mode info columns", got.UpscaledWidth, got.FrameWidth, got.FrameHeight, got.RenderWidth, got.RenderHeight, got.MiCols)
			}
		}},
		{name: "size coded", f: func(f *FrameHeader) {
			f.UpscaledWidth, f.FrameHeight, f.RenderWidth, f.RenderHeight = 1100, 650, 1100, 650
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.UpscaledWidth != 1100 || got.FrameHeight != 650 {
				t.Errorf("frame of %d × %d", got.UpscaledWidth, got.FrameHeight)
			}
		}},
		{name: "switch frame", f: func(f *FrameHeader) {
			f.FrameType, f.ErrorResilientMode, f.PrimaryRefFrame, f.RefreshFrameFlags = SwitchFrame, true, primaryRefNone, 0xff
			f.RefOrderHintPresent, f.RefOrderHint = true, testHints
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.FrameType != SwitchFrame || !got.FrameSizeOverride || got.RefreshFrameFlags != 0xff || !got.RefOrderHintPresent {
				t.Errorf("got %+v", got)
			}
		}},
		{name: "error resilient", f: func(f *FrameHeader) {
			f.ErrorResilientMode, f.PrimaryRefFrame = true, primaryRefNone
			f.RefOrderHintPresent, f.RefOrderHint = true, testHints
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.PrimaryRefFrame != primaryRefNone || !got.RefOrderHintPresent || got.UseRefFrameMVs {
				t.Errorf("got %+v", got)
			}
		}},
		{name: "integer motion vectors", seq: func(s *SequenceHeader) { s.SeqForceIntegerMV = selectIntegerMV }, f: func(f *FrameHeader) {
			f.AllowScreenContentTools, f.ForceIntegerMV = true, true
		}, check: func(t *testing.T, got *FrameHeader) {
			if !got.ForceIntegerMV || got.AllowHighPrecisionMV {
				t.Errorf("force_integer_mv %v, allow_high_precision_mv %v", got.ForceIntegerMV, got.AllowHighPrecisionMV)
			}
		}},
		{name: "no order hints", seq: func(s *SequenceHeader) { s.EnableOrderHint, s.OrderHintBits = false, 0 }, hints: [numRefFrames]uint32{1, 1, 1, 1, 1, 1, 1, 1}, mutate: func(_ int, f *FrameHeader) {
			f.OrderHint = 0
		}, f: func(f *FrameHeader) {
			f.OrderHint, f.ReferenceSelect = 0, true
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.OrderHints != [totalRefsPerFrame]uint32{} || got.RefFrameSignBias != [totalRefsPerFrame]bool{} || got.SkipModePresent {
				t.Errorf("OrderHints %v, RefFrameSignBias %v, skip mode %v", got.OrderHints, got.RefFrameSignBias, got.SkipModePresent)
			}
		}},
		{name: "skip mode with two references before the frame", hints: [numRefFrames]uint32{9, 8, 7, 6, 5, 4, 3, 2}, f: func(f *FrameHeader) {
			f.ReferenceSelect, f.SkipModePresent = true, true
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.SkipModeFrame != [2]uint8{1, 2} {
				t.Errorf("SkipModeFrame %v, want LAST_FRAME and LAST2_FRAME", got.SkipModeFrame)
			}
		}},
		{name: "global motion", mutate: func(i int, f *FrameHeader) {
			if i == 0 {
				// The parameters that the frame codes its own against.
				f.FrameType = InterFrame
				for ref := lastFrame; ref <= altrefFrame; ref++ {
					f.GmParams[ref] = identityGm
				}
				f.GmParams[3] = [6]int32{-1 << 10, 4096 << 10, 1<<warpedModelPrecBits + 2*4096, -2 * 4096, 2 * 4096, 0}
				f.GmParams[4] = [6]int32{511 << 10, 3 << 10, 1<<warpedModelPrecBits - 2*4096, 2 * 99, 0, 1 << warpedModelPrecBits}
			}
		}, f: func(f *FrameHeader) {
			f.AllowHighPrecisionMV, f.GmType, f.GmParams = true, gmTypes, gmParams
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.GmType != gmTypes || got.GmParams != gmParams {
				t.Errorf("GmType %v and GmParams %v, want %v and %v", got.GmType, got.GmParams, gmTypes, gmParams)
			}
		}},
		{name: "translation without high precision motion vectors", f: func(f *FrameHeader) {
			f.GmType[lastFrame], f.GmParams[lastFrame] = Translation, [6]int32{-256 << 14, 255 << 14, 1 << warpedModelPrecBits, 0, 0, 1 << warpedModelPrecBits}
		}, check: func(t *testing.T, got *FrameHeader) {
			if got.GmType[lastFrame] != Translation || got.GmParams[lastFrame][0] != -256<<14 || got.GmParams[lastFrame][1] != 255<<14 {
				t.Errorf("GmType %v, GmParams %v", got.GmType[lastFrame], got.GmParams[lastFrame])
			}
		}},
		{name: "segmentation features kept", mutate: func(i int, f *FrameHeader) {
			if i == 0 {
				s := &f.Segmentation
				s.Enabled = true
				s.FeatureEnabled[1][segLvlAltQ], s.FeatureData[1][segLvlAltQ] = true, -20
				s.FeatureEnabled[3][segLvlRefFrame], s.FeatureData[3][segLvlRefFrame] = true, 2
				s.derive()
			}
		}, f: func(f *FrameHeader) {
			f.Segmentation = SegmentationParams{Enabled: true, UpdateMap: true, TemporalUpdate: true}
		}, check: func(t *testing.T, got *FrameHeader) {
			s := got.Segmentation
			if !s.UpdateMap || !s.TemporalUpdate || s.UpdateData || !s.FeatureEnabled[1][segLvlAltQ] || s.FeatureData[1][segLvlAltQ] != -20 ||
				s.FeatureData[3][segLvlRefFrame] != 2 || !s.SegIDPreSkip || s.LastActiveSegID != 3 {
				t.Errorf("segmentation %+v", s)
			}
		}},
		{name: "segmentation features updated", mutate: func(i int, f *FrameHeader) {
			if i == 0 {
				f.Segmentation.Enabled = true
				f.Segmentation.FeatureEnabled[5][segLvlSkip] = true
			}
		}, f: func(f *FrameHeader) {
			f.Segmentation = SegmentationParams{Enabled: true, UpdateData: true}
			f.Segmentation.FeatureEnabled[2][segLvlAltLFYV], f.Segmentation.FeatureData[2][segLvlAltLFYV] = true, 9
		}, check: func(t *testing.T, got *FrameHeader) {
			s := got.Segmentation
			if s.UpdateMap || s.FeatureEnabled[5][segLvlSkip] || s.FeatureData[2][segLvlAltLFYV] != 9 || s.SegIDPreSkip || s.LastActiveSegID != 2 {
				t.Errorf("segmentation %+v", s)
			}
		}},
		{name: "loop filter deltas of the primary reference frame", mutate: func(i int, f *FrameHeader) {
			if i == 4 {
				f.LoopFilter.RefDeltas = [totalRefsPerFrame]int8{2, 1, 0, -3, 4, 5, -6, 7}
				f.LoopFilter.ModeDeltas = [2]int8{5, -2}
			}
		}, f: func(f *FrameHeader) {
			f.PrimaryRefFrame = 4
			f.LoopFilter.DeltaUpdate = true
			f.LoopFilter.RefDeltas = [totalRefsPerFrame]int8{2, 1, 0, -3, -63, 5, -6, 7}
			f.LoopFilter.ModeDeltas = [2]int8{5, 0}
		}, check: func(t *testing.T, got *FrameHeader) {
			l := got.LoopFilter
			if l.RefDeltas != [totalRefsPerFrame]int8{2, 1, 0, -3, -63, 5, -6, 7} || l.ModeDeltas != [2]int8{5, 0} {
				t.Errorf("loop filter deltas %v and %v", l.RefDeltas, l.ModeDeltas)
			}
		}},
		{name: "film grain loaded", mutate: func(i int, f *FrameHeader) {
			if i == 4 {
				f.FilmGrain = testFilmGrain()
			}
		}, f: func(f *FrameHeader) {
			f.FilmGrain = FilmGrainParams{ApplyGrain: true, GrainSeed: 0x4321, RefIdx: 4}
		}, check: func(t *testing.T, got *FrameHeader) {
			want := testFilmGrain()
			want.GrainSeed, want.UpdateGrain, want.RefIdx = 0x4321, false, 4
			if got.FilmGrain != want {
				t.Errorf("film grain %+v, want %+v", got.FilmGrain, want)
			}
		}},
	}
}

// TestInterFrameHeader writes each case of interCases against the
// reference frames of interRefs, checks what the parser reads back, and
// that appendFrameHeader writes it to the same bytes, and leaves the
// reference frames as they are. It also checks that every truncation of
// each is malformed.
func TestInterFrameHeader(t *testing.T) {
	for _, c := range interCases() {
		t.Run(c.name, func(t *testing.T) {
			seq := fullSequence()
			if c.seq != nil {
				c.seq(seq)
			}
			hints := c.hints
			if hints == ([numRefFrames]uint32{}) {
				hints = testHints
			}
			refs := interRefs(seq, hints, c.mutate)
			f := interFrame(seq)
			c.f(f)
			derive(seq, f)
			data, got := buildInter(t, seq, f, refs)
			c.check(t, got)
			h := OBUHeader{Type: OBUFrameHeader}
			before := *refs
			again, err := appendFrameHeader([]byte{0xaa}, seq, h, got, true, refs)
			if err != nil || again[0] != 0xaa || !bytes.Equal(again[1:], data) {
				t.Fatalf("appendFrameHeader = % x, %v; want % x", again, err, data)
			}
			if *refs != before {
				t.Error("appendFrameHeader changed the reference frames")
			}
			if _, err := AppendFrameHeader(nil, seq, h, got, true); !sameError(err, FormatError("")) {
				t.Errorf("AppendFrameHeader wrote an inter frame: %v", err)
			}
			if _, err := ParseFrameHeader(seq, h, data); !sameError(err, UnsupportedError("")) {
				t.Errorf("ParseFrameHeader without the reference frames: %v", err)
			}
			for n := range len(data) {
				c := *refs
				r := &bitReader{data: data[:n]}
				if _, err := parseUncompressedHeader(r, seq, h, &c); err == nil && r.trailingBits() || err != nil && !sameError(err, FormatError("")) {
					t.Fatalf("cut to %d of %d bytes: error %v", n, len(data), err)
				}
			}
		})
	}
}

// TestInterFrameHeaderErrors checks that the parser rejects inter frame
// headers that break the requirements of Section 6.8 on the reference
// frames.
func TestInterFrameHeaderErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		f    func(f *FrameHeader)
		// refs changes the reference frames that the frame is read
		// against, after it is written.
		refs func(s *refState)
	}{
		{"slot that holds no valid frame", nil, func(s *refState) { s.slots[5].valid = false }},
		{"ref_order_hint that differs", func(f *FrameHeader) {
			f.ErrorResilientMode, f.PrimaryRefFrame = true, primaryRefNone
			f.RefOrderHintPresent, f.RefOrderHint = true, testHints
			f.RefOrderHint[3]++
		}, nil},
		{"expectedFrameId that differs", nil, func(s *refState) { s.slots[1].frameID = 99 }},
		{"current_frame_id of the previous frame", nil, func(s *refState) { s.frameID = 121 }},
		{"reference frame of another bit depth", nil, func(s *refState) {
			seq := *s.slots[6].seq
			seq.ColorConfig.BitDepth = 8
			s.slots[6].seq = &seq
		}},
		{"reference frame of another colour space", nil, func(s *refState) {
			seq := *s.slots[0].seq
			seq.ColorConfig.MatrixCoefficients = 1
			s.slots[0].seq = &seq
		}},
		{"reference frame more than twice as wide", func(f *FrameHeader) {
			f.UpscaledWidth, f.RenderWidth = 500, 500
		}, nil},
		{"reference frame more than 16 times as small", func(f *FrameHeader) {
			f.FrameHeight, f.RenderHeight = 1600, 1600
		}, func(s *refState) {
			for i := range s.slots {
				h := *s.slots[i].hdr
				h.FrameHeight = 99
				s.slots[i].hdr = &h
			}
		}},
		{"LAST_FRAME after the frame", func(f *FrameHeader) {
			f.FrameRefsShortSignaling, f.LastFrameIdx, f.GoldFrameIdx = true, 2, 3
			f.RefFrameIdx = [refsPerFrame]uint8{2, 1, 5, 3, 6, 0, 4}
		}, nil},
		{"GOLDEN_FRAME after the frame", func(f *FrameHeader) {
			f.FrameRefsShortSignaling, f.LastFrameIdx, f.GoldFrameIdx = true, 0, 4
			f.RefFrameIdx = [refsPerFrame]uint8{0, 1, 5, 4, 6, 2, 3}
		}, nil},
		{"film_grain_params_ref_idx that is none of ref_frame_idx", func(f *FrameHeader) {
			f.FilmGrain = FilmGrainParams{ApplyGrain: true, GrainSeed: 1, RefIdx: 7}
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			seq := fullSequence()
			refs := interRefs(seq, testHints, nil)
			f := interFrame(seq)
			if c.f != nil {
				c.f(f)
			}
			derive(seq, f)
			h := OBUHeader{Type: OBUFrameHeader}
			var w bitWriter
			f.write(&w, seq, h, refs)
			w.trailingBits()
			if c.refs != nil {
				c.refs(refs)
			}
			if _, err := parseUncompressedHeader(&bitReader{data: w.buf}, seq, h, refs); !sameError(err, FormatError("")) {
				t.Fatalf("error %v, want a FormatError", err)
			}
		})
	}
}
