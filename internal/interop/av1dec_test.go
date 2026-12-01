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
	"fmt"
	"image"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// av1DecodableOpts are the libaom settings, passed through avifenc, that
// leave out of a frame what the tile syntax of internal/av1 does not
// decode or apply yet: the loop filter, CDEF, loop restoration, delta q,
// quantizer matrices and the segmentation of adaptive quantization.
// libaom still chooses transform size selection for some images and
// speeds, which the decoder rejects; the tests skip those frames.
var av1DecodableOpts = []string{
	"-a", "loopfilter-control=0", "-a", "enable-cdef=0", "-a", "enable-restoration=0",
	"-a", "deltaq-mode=0", "-a", "enable-qm=0", "-a", "aq-mode=0",
}

// av1IntraToolCases turn filter intra, the intra edge filter and chroma
// from luma on in libaom, each with the other two off, and all three
// together.
var av1IntraToolCases = []struct {
	name                         string
	filterIntra, edgeFilter, cfl bool
}{
	{name: "filter-intra", filterIntra: true},
	{name: "edge-filter", edgeFilter: true},
	{name: "cfl", cfl: true},
	{name: "all", filterIntra: true, edgeFilter: true, cfl: true},
}

// TestAV1DecodeIntraToolsAvifenc decodes with av1.DecodeFrame the corpus
// as avifenc (libaom) encodes it with each case of av1IntraToolCases, as
// 4:2:0 and as monochrome, at three speeds and two qualities, and
// compares the planes with those that avifdec (dav1d) decodes, which
// must match exactly, since the AV1 decoding process defines every
// sample. Each case must decode some frames and use the tools it turns
// on there, and none that it turns off: libaom chooses filter intra only
// at speed 4 or lower, and chroma from luma in few blocks.
func TestAV1DecodeIntraToolsAvifenc(t *testing.T) {
	for _, tc := range av1IntraToolCases {
		t.Run(tc.name, func(t *testing.T) {
			opts := append([]string{}, av1DecodableOpts...)
			for _, o := range []struct {
				name string
				on   bool
			}{{"enable-filter-intra", tc.filterIntra}, {"enable-intra-edge-filter", tc.edgeFilter}, {"enable-cfl-intra", tc.cfl}} {
				opts = append(opts, "-a", fmt.Sprintf("%s=%d", o.name, b2i(o.on)))
			}
			var decoded int
			var uses av1.IntraToolUse
			for _, c := range imagetest.Corpus() {
				if c.Kind == imagetest.Alpha {
					continue
				}
				for _, yuv := range []string{"420", "400"} {
					for _, speed := range []string{"2", "4", "6"} {
						for _, q := range []string{"20", "80"} {
							name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q)
							t.Run(name, func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)...)
								got, u, err := decodeAV1Primary(t, data)
								var ue av1.UnsupportedError
								if errors.As(err, &ue) {
									t.Skipf("libaom chose syntax that the decoder does not read yet: %v", err)
								}
								if err != nil {
									t.Fatalf("DecodeFrame: %v", err)
								}
								decoded++
								uses.FilterIntra += u.FilterIntra
								uses.CFL += u.CFL
								uses.EdgeFilter += u.EdgeFilter
								if d := comparePlanes(got, avifdecDecodeY4M(t, data)); d != "" {
									t.Errorf("av1.DecodeFrame against avifdec: %s", d)
								}
							})
						}
					}
				}
			}
			t.Logf("%d frames decoded, using filter intra in %d blocks, chroma from luma in %d, and the edge filter in %d transform blocks",
				decoded, uses.FilterIntra, uses.CFL, uses.EdgeFilter)
			if decoded == 0 {
				t.Fatal("no frame decoded")
			}
			for _, u := range []struct {
				name string
				n    int
				on   bool
			}{{"filter intra", uses.FilterIntra, tc.filterIntra}, {"chroma from luma", uses.CFL, tc.cfl}, {"the intra edge filter", uses.EdgeFilter, tc.edgeFilter}} {
				if (u.n > 0) != u.on {
					t.Errorf("%s used %d times, want it used: %v", u.name, u.n, u.on)
				}
			}
		})
	}
}

// TestAV1DecodeVariedIntraToolsAvifdec encodes corpus images with
// av1.EncodeVariedIntraTools, whose partitions, modes, filter intra and
// alphas of chroma from luma are random and whose directional
// predictions all use the intra edge filter, and decodes the output with
// avifdec. The decoded planes must equal the encoder's reconstruction
// exactly; this reaches the block and transform sizes, filter types and
// upsampled edges that libaom's choices may not.
func TestAV1DecodeVariedIntraToolsAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420"
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				name, img = c.Name+"/400", toGrayImage(c.Image)
			}
			for _, q := range []uint8{0, 60, 200} {
				for seed := range uint64(2) {
					t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
						e, err := av1.EncodeVariedIntraTools(img, q, seed)
						if err != nil {
							t.Fatalf("EncodeVariedIntraTools: %v", err)
						}
						got := avifdecDecodeY4M(t, av1AVIF(t, e))
						if d := comparePlanes(got, e.Reconstruction); d != "" {
							t.Errorf("avifdec against the encoder's reconstruction: %s", d)
						}
					})
				}
			}
		}
	}
}

// TestAV1DecodeScreenContentAvifenc decodes with av1.DecodeFrame the
// corpus as avifenc (libaom) encodes it tuned for screen content, with
// palettes and intra block copy enabled, as 4:2:0 and as monochrome, at
// two speeds and two qualities, and compares the planes with those that
// avifdec (dav1d) decodes, which must match exactly. The frames must use
// both tools. At speed 6 and below, and at 9 and above, libaom chooses
// transform size selection for every illustration, which the decoder
// rejects, and avifenc cannot turn its transform size search off; at
// speeds 7 and 8 it codes the illustrations at quality 80 with
// TX_MODE_LARGEST, hundreds of blocks with palettes, and a few with intra
// block copy, which the corpus images are too small to use more.
func TestAV1DecodeScreenContentAvifenc(t *testing.T) {
	opts := append([]string{"-a", "tune-content=screen", "-a", "enable-palette=1", "-a", "enable-intrabc=1"}, av1DecodableOpts...)
	var decoded int
	var uses av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		for _, yuv := range []string{"420", "400"} {
			for _, speed := range []string{"7", "8"} {
				for _, q := range []string{"20", "80"} {
					name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q)
					t.Run(name, func(t *testing.T) {
						data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)...)
						got, u, err := decodeAV1Primary(t, data)
						var ue av1.UnsupportedError
						if errors.As(err, &ue) {
							t.Skipf("libaom chose syntax that the decoder does not read yet: %v", err)
						}
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						decoded++
						uses.Palette += u.Palette
						uses.IntraBC += u.IntraBC
						if d := comparePlanes(got, avifdecDecodeY4M(t, data)); d != "" {
							t.Errorf("av1.DecodeFrame against avifdec: %s", d)
						}
					})
				}
			}
		}
	}
	t.Logf("%d frames decoded, with a palette in %d blocks and intra block copy in %d", decoded, uses.Palette, uses.IntraBC)
	if decoded == 0 || uses.Palette == 0 || uses.IntraBC == 0 {
		t.Errorf("%d frames decoded, with a palette in %d blocks and intra block copy in %d; want all three", decoded, uses.Palette, uses.IntraBC)
	}
}

// TestAV1DecodeVariedScreenContentAvifdec encodes corpus images with
// av1.EncodeVariedScreenContent, whose palettes, colour index maps and
// intra block copy motion vectors are random, and decodes the output
// with avifdec. The decoded planes must equal the encoder's
// reconstruction exactly; this reaches the palette sizes, colour caches,
// transform types and motion vectors that libaom's choices may not. The
// frames must use both tools, as av1.DecodeFrame counts them.
func TestAV1DecodeVariedScreenContentAvifdec(t *testing.T) {
	var uses av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.Illustration && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420"
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				name, img = c.Name+"/400", toGrayImage(c.Image)
			}
			for _, q := range []uint8{0, 60, 200} {
				for seed := range uint64(2) {
					t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
						e, err := av1.EncodeVariedScreenContent(img, q, seed)
						if err != nil {
							t.Fatalf("EncodeVariedScreenContent: %v", err)
						}
						data := av1AVIF(t, e)
						if d := comparePlanes(avifdecDecodeY4M(t, data), e.Reconstruction); d != "" {
							t.Errorf("avifdec against the encoder's reconstruction: %s", d)
						}
						_, u, err := decodeAV1Primary(t, data)
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						uses.Palette += u.Palette
						uses.IntraBC += u.IntraBC
					})
				}
			}
		}
	}
	t.Logf("a palette in %d blocks and intra block copy in %d", uses.Palette, uses.IntraBC)
	if uses.Palette == 0 || uses.IntraBC == 0 {
		t.Errorf("a palette in %d blocks and intra block copy in %d; want both", uses.Palette, uses.IntraBC)
	}
}

// decodeAV1Primary decodes the primary image of the AVIF file data with
// av1.DecodeFrame.
func decodeAV1Primary(tb testing.TB, data []byte) (image.Image, av1.IntraToolUse, error) {
	tb.Helper()
	f, err := heif.Read(bytes.NewReader(data), true)
	if err != nil {
		tb.Fatalf("heif.Read: %v", err)
	}
	tu, err := av1.ParseTemporalUnit(f.Primary.Data, nil)
	if err != nil {
		tb.Fatalf("ParseTemporalUnit: %v", err)
	}
	if len(tu.Frames) != 1 {
		tb.Fatalf("%d frames, want 1", len(tu.Frames))
	}
	fr := tu.Frames[0]
	return av1.DecodeFrame(tu.Sequence, fr.Header, fr.Tiles)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
