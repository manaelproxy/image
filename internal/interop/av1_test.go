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

//go:build interop

package interop

import (
	"bytes"
	"errors"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// av1Cases are the avifenc settings that TestAV1HeadersAvifenc encodes
// with, chosen to reach the parts of the sequence and frame headers that
// libaom writes for a still image: each chroma format and bit depth,
// lossless frames, tiles, delta quantizers, quantizer matrices, loop
// filter sharpness, loop restoration with both superblock sizes, screen
// content tools, and film grain, which the parser does not support.
// libaom enables segmentation for none of them; the unit tests of
// internal/av1 cover it.
var av1Cases = []struct {
	name string
	opts []string
	// tiles is the number of tiles of the colour image, or 0 for any.
	tiles int
	// grain reports film grain, which ParseTemporalUnit rejects.
	grain bool
}{
	{name: "420", opts: []string{"-q", "50", "-y", "420"}},
	{name: "444", opts: []string{"-q", "50", "-y", "444"}},
	{name: "400", opts: []string{"-q", "50", "-y", "400"}},
	{name: "lossless", opts: []string{"-l"}},
	{name: "10-bit-420", opts: []string{"-q", "50", "-d", "10", "-y", "420"}},
	{name: "12-bit-422", opts: []string{"-q", "50", "-d", "12", "-y", "422"}},
	{name: "tiles", opts: []string{"-q", "50", "-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "2"}, tiles: 8},
	{name: "slow", opts: []string{"-q", "70", "-y", "420", "-s", "2"}},
	{name: "fast", opts: []string{"-q", "20", "-y", "420", "-s", "10"}},
	{name: "delta-q", opts: []string{"-q", "50", "-y", "420", "-a", "deltaq-mode=1", "-a", "enable-chroma-deltaq=1"}},
	{name: "quantizer-matrices", opts: []string{"-q", "50", "-y", "420", "-a", "enable-qm=1", "-a", "qm-min=2"}},
	{name: "restoration", opts: []string{"-q", "40", "-y", "420", "-s", "4", "-a", "enable-restoration=1"}},
	{name: "restoration-128x128-superblocks", opts: []string{"-q", "40", "-y", "420", "-s", "4", "-a", "enable-restoration=1", "-a", "sb-size=128"}},
	{name: "sharpness", opts: []string{"-q", "50", "-y", "420", "-a", "sharpness=5", "-a", "tune=psnr"}},
	{name: "screen-content", opts: []string{"-q", "50", "-a", "tune-content=screen"}},
	{name: "film-grain", opts: []string{"-q", "50", "-y", "420", "-a", "c:film-grain-test=1"}, grain: true},
}

// TestAV1HeadersAvifenc parses the AV1 image items that avifenc writes
// for the corpus, checks them against the 'av1C' and 'ispe' properties
// of their container, and writes the sequence and frame headers again
// with the av1 writers, which must reproduce libaom's bytes exactly.
func TestAV1HeadersAvifenc(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Name != "photo-nagoya-castle" && c.Kind != imagetest.Alpha && c.Kind != imagetest.OddSize {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			for _, ac := range av1Cases {
				t.Run(ac.name, func(t *testing.T) {
					data := avifencEncode(t, c.Image, append([]string{"-s", "8"}, ac.opts...)...)
					f, err := heif.Read(bytes.NewReader(data), true)
					if err != nil {
						t.Fatalf("heif.Read: %v", err)
					}
					tu, err := av1.ParseTemporalUnit(f.Primary.Data, nil)
					if ac.grain {
						var ue av1.UnsupportedError
						if !errors.As(err, &ue) {
							t.Fatalf("film grain: error %v, want an UnsupportedError", err)
						}
						return
					}
					if err != nil {
						t.Fatalf("colour image: %v", err)
					}
					b := c.Image.Bounds()
					if ac.tiles != 0 && b.Dx() >= 512 && len(tu.Frames[0].Tiles) != ac.tiles {
						t.Errorf("%d tiles, want %d", len(tu.Frames[0].Tiles), ac.tiles)
					}
					checkAV1Item(t, "colour image", &f.Primary, tu)
					if f.Alpha != nil {
						tu, err := av1.ParseTemporalUnit(f.Alpha.Data, nil)
						if err != nil {
							t.Fatalf("alpha image: %v", err)
						}
						checkAV1Item(t, "alpha image", f.Alpha, tu)
					}
				})
			}
		})
	}
}

// checkAV1Item checks the temporal unit tu parsed from img against the
// properties of img, and that the av1 writers reproduce its sequence
// header and frame OBUs.
func checkAV1Item(t *testing.T, what string, img *heif.Image, tu *av1.TemporalUnit) {
	t.Helper()
	s, c := tu.Sequence, img.Config
	cc := &s.ColorConfig
	if s.Profile != c.SeqProfile || s.OperatingPoints[0].SeqLevelIdx != c.SeqLevelIdx0 || (s.OperatingPoints[0].SeqTier == 1) != c.SeqTier0 ||
		cc.BitDepth != c.BitDepth() || cc.MonoChrome != c.Monochrome || cc.SubsamplingX != c.ChromaSubsamplingX ||
		cc.SubsamplingY != c.ChromaSubsamplingY || cc.ChromaSamplePosition != c.ChromaSamplePosition {
		t.Errorf("%s: sequence header %+v does not match 'av1C' %+v", what, s, c)
	}
	if len(tu.Frames) != 1 {
		t.Fatalf("%s: %d frames, want 1", what, len(tu.Frames))
	}
	fr := tu.Frames[0]
	h := fr.Header
	if h.FrameType != av1.KeyFrame || !h.ShowFrame || h.UpscaledWidth != int(img.Width) || h.FrameHeight != int(img.Height) {
		t.Errorf("%s: frame type %d, shown %v, %d × %d; want a shown key frame of %d × %d",
			what, h.FrameType, h.ShowFrame, h.UpscaledWidth, h.FrameHeight, img.Width, img.Height)
	}
	tiles := make([][]byte, len(fr.Tiles))
	for i, tile := range fr.Tiles {
		tiles[i] = tile.Data
	}
	data := img.Data
	for len(data) > 0 {
		o, n, err := av1.ReadOBU(data)
		if err != nil {
			t.Fatal(err)
		}
		data = data[n:]
		var payload []byte
		switch o.Header.Type {
		case av1.OBUSequenceHeader:
			payload, err = av1.AppendSequenceHeader(nil, s)
		case av1.OBUFrame:
			payload, err = av1.AppendFrameHeader(nil, s, o.Header, h, false)
			if err == nil {
				payload, err = av1.AppendTileGroup(payload, h, 0, tiles, true)
			}
		default:
			continue
		}
		if err != nil {
			t.Fatalf("%s: writing OBU type %d: %v", what, o.Header.Type, err)
		}
		if !bytes.Equal(payload, o.Payload) {
			t.Errorf("%s: OBU type %d written again differs from libaom's", what, o.Header.Type)
		}
	}
}
