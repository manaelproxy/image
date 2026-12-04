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
	"cmp"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"image"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// av1RestorationOpts are the libaom settings, passed through avifenc,
// that turn loop restoration on, which libaom then writes at speed 4 and
// below. The loop filter and CDEF stay on.
var av1RestorationOpts = []string{"-a", "enable-cdef=1", "-a", "enable-restoration=1"}

// av1CDEFOpts are av1RestorationOpts with loop restoration off, for the
// tests of CDEF, which leave loop restoration to
// TestAV1DecodeRestorationAvifenc.
var av1CDEFOpts = []string{"-a", "enable-cdef=1", "-a", "enable-restoration=0"}

// av1FilteredOpts are av1CDEFOpts with CDEF off too, for the tests of
// the loop filter and the tile syntax, which leave CDEF to
// TestAV1DecodeCDEFAvifenc.
var av1FilteredOpts = []string{"-a", "enable-cdef=0", "-a", "enable-restoration=0"}

// av1UnfilteredOpts are av1FilteredOpts with the loop filter off too,
// for the tests of the tile syntax, which leave the loop filter to
// TestAV1DecodeLoopFilterAvifenc.
var av1UnfilteredOpts = append([]string{"-a", "loopfilter-control=0"}, av1FilteredOpts...)

// av1DecodableOpts are av1UnfilteredOpts with delta q and the
// segmentation of adaptive quantization off too, for the tests of the
// intra prediction tools, which leave those to
// TestAV1DecodeSegmentationAvifenc.
var av1DecodableOpts = append([]string{"-a", "deltaq-mode=0", "-a", "aq-mode=0"}, av1UnfilteredOpts...)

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
				for _, fm := range av1DecodeFormats {
					yuv, depth := fm.yuv, fm.depth
					for _, speed := range []string{"2", "4", "6"} {
						for _, q := range []string{"20", "80"} {
							name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q)
							t.Run(name, func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, opts...)...)
								got, u, err := decodeAV1Primary(t, data)
								if err != nil {
									t.Fatalf("DecodeFrame: %v", err)
								}
								decoded++
								uses.FilterIntra += u.FilterIntra
								uses.CFL += u.CFL
								uses.EdgeFilter += u.EdgeFilter
								if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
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
// both tools. At speeds 7 and 8 libaom codes the illustrations at
// quality 80 with hundreds of blocks with palettes, and a few with intra
// block copy, which the corpus images are too small to use more; at the
// other speeds it chooses transform size selection for every
// illustration, which TestAV1DecodeTxSizeAvifenc decodes.
func TestAV1DecodeScreenContentAvifenc(t *testing.T) {
	opts := append([]string{"-a", "tune-content=screen", "-a", "enable-palette=1", "-a", "enable-intrabc=1"}, av1DecodableOpts...)
	var decoded int
	var uses av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		for _, fm := range av1DecodeFormats {
			yuv, depth := fm.yuv, fm.depth
			for _, speed := range []string{"7", "8"} {
				for _, q := range []string{"20", "80"} {
					name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q)
					t.Run(name, func(t *testing.T) {
						data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, opts...)...)
						got, u, err := decodeAV1Primary(t, data)
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						decoded++
						uses.Palette += u.Palette
						uses.IntraBC += u.IntraBC
						if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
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

// av1DecodeFormats are the formats that the tests of av1.DecodeFrame
// have avifenc write each image in, by the arguments of its -y and -d
// options: 4:2:0 and monochrome, at 8 and 10 bits, the formats of the
// Main profile. The decoder decodes the formats of the High and
// Professional profiles with the same processes, which the Argon streams
// of those profiles check, and the AVIF tests decode files that avifenc
// writes in them.
var av1DecodeFormats = []struct{ name, yuv, depth string }{
	{"420", "420", "8"}, {"400", "400", "8"}, {"420p10", "420", "10"}, {"400p10", "400", "10"},
}

// decodeAV1Primary decodes the primary image of the AVIF file data with
// av1.DecodeFrame.
func decodeAV1Primary(tb testing.TB, data []byte) (*ycbcr.Planes, av1.IntraToolUse, error) {
	tb.Helper()
	m, _, u, err := decodeAV1Frame(tb, av1PrimaryItem(tb, data))
	return m, u, err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestAV1DecodeLoopFilterAvifenc decodes with av1.DecodeFrame, which
// applies the loop filter, the corpus as avifenc (libaom) encodes it
// with its tools left as they are, CDEF and loop restoration aside, in
// each of av1DecodeFormats, at three speeds and three qualities, and
// compares the planes with those that avifdec (dav1d) decodes, which
// must match exactly, since the loop filter process defines every
// filtered sample. libaom chooses loop_filter_sharpness itself for a
// still image, whatever its sharpness option asks, and the frames must
// take one of each shift that Section 7.14.4 derives from it, levels
// for vertical and horizontal edges that differ, and levels for chroma.
func TestAV1DecodeLoopFilterAvifenc(t *testing.T) {
	var decoded, filtered, split, chroma int
	var shifts [3]int
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		for _, fm := range av1DecodeFormats {
			yuv, depth := fm.yuv, fm.depth
			for _, speed := range []string{"2", "6", "9"} {
				for _, q := range []string{"20", "50", "80"} {
					t.Run(fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q), func(t *testing.T) {
						data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, av1FilteredOpts...)...)
						got, h, _, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						decoded++
						if lf := h.LoopFilter; lf.Level[0] != 0 || lf.Level[1] != 0 {
							filtered++
							switch {
							case lf.Sharpness > 4:
								shifts[2]++
							case lf.Sharpness > 0:
								shifts[1]++
							default:
								shifts[0]++
							}
							if lf.Level[0] != lf.Level[1] {
								split++
							}
							if lf.Level[2] != 0 || lf.Level[3] != 0 {
								chroma++
							}
						}
						if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
							t.Errorf("av1.DecodeFrame against avifdec: %s", d)
						}
					})
				}
			}
		}
	}
	t.Logf("%d frames decoded, %d with the loop filter: %v of loop_filter_sharpness 0, 1 to 4 and over 4, %d with levels for vertical and horizontal edges that differ, %d with levels for chroma",
		decoded, filtered, shifts, split, chroma)
	if slices.Contains(shifts[:], 0) || split == 0 || chroma == 0 {
		t.Errorf("%v frames of loop_filter_sharpness 0, 1 to 4 and over 4, %d with levels for vertical and horizontal edges that differ, %d with levels for chroma; want all of them",
			shifts, split, chroma)
	}
}

// TestAV1DecodeVariedLoopFilterAvifdec encodes corpus images with
// av1.EncodeVariedLoopFilter, at 8 and 10 bits, whose loop filter
// levels, sharpness and deltas, segments, deltas of the quantizer index
// and the loop filter, transform sizes and intra prediction tools are
// random, and decodes the output with avifdec. The decoded planes must
// equal the encoder's reconstruction after the loop filter exactly, as
// must those that av1.DecodeFrame decodes; this reaches every
// loop_filter_sharpness, levels up to MAX_LOOP_FILTER, the levels of the
// segments and the deltas, the reference delta of INTRA_FRAME, and the
// edges of every transform size and of lossless blocks that libaom's
// choices may not.
func TestAV1DecodeVariedLoopFilterAvifdec(t *testing.T) {
	var uses av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.Illustration && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			for _, depth := range []int{8, 10} {
				name := fmt.Sprintf("%s/420/%d", c.Name, depth)
				var img image.Image = toYCbCr420(c.Image)
				if mono {
					name, img = fmt.Sprintf("%s/400/%d", c.Name, depth), toGrayImage(c.Image)
				}
				for _, q := range []uint8{60, 200} {
					for seed := range uint64(4) {
						seed := seed*0x55 + uint64(q) + uint64(depth)
						t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
							e, want, err := av1.EncodeVariedLoopFilter(img, q, depth, seed)
							if err != nil {
								t.Fatalf("EncodeVariedLoopFilter: %v", err)
							}
							if want == nil {
								want = imageSamples(e.Reconstruction)
							}
							data := av1AVIF(t, e)
							if d := compareSamples(avifdecPlanes(t, data), want); d != "" {
								t.Errorf("avifdec against the encoder's reconstruction: %s", d)
							}
							got, u, err := decodeAV1Primary(t, data)
							if err != nil {
								t.Fatalf("DecodeFrame: %v", err)
							}
							if d := compareSamples(got, want); d != "" {
								t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
							}
							uses.Segment += u.Segment
							uses.DeltaLF += u.DeltaLF
							uses.TxDepth += u.TxDepth
						})
					}
				}
			}
		}
	}
	t.Logf("%d blocks of a segment other than 0, %d with a delta lf, %d with tx_depth other than 0", uses.Segment, uses.DeltaLF, uses.TxDepth)
	if uses.Segment == 0 || uses.DeltaLF == 0 || uses.TxDepth == 0 {
		t.Errorf("%d blocks of a segment other than 0, %d with a delta lf, %d with tx_depth other than 0; want all three", uses.Segment, uses.DeltaLF, uses.TxDepth)
	}
}

// TestAV1DecodeCDEFAvifenc decodes with av1.DecodeFrame, which applies
// the loop filter and CDEF, the corpus as avifenc (libaom) encodes it
// with its tools left as they are, loop restoration aside, in each of
// av1DecodeFormats, at three speeds and three qualities, and compares
// the planes with those that avifdec (dav1d) decodes, which must match
// exactly, since the CDEF process defines every filtered sample. The
// frames must code CDEF strengths that are not 0, for luma and for
// chroma, cdef_bits that are not 0, and cdef_idx in some blocks.
func TestAV1DecodeCDEFAvifenc(t *testing.T) {
	var decoded, filtered, bits, chroma, blocks int
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		for _, fm := range av1DecodeFormats {
			yuv, depth := fm.yuv, fm.depth
			for _, speed := range []string{"2", "6", "9"} {
				for _, q := range []string{"20", "50", "80"} {
					t.Run(fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q), func(t *testing.T) {
						data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, av1CDEFOpts...)...)
						got, h, u, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						decoded++
						blocks += u.CDEF
						cd := h.CDEF
						for i := range 1 << cd.Bits {
							if cd.YPriStrength[i]|cd.YSecStrength[i]|cd.UVPriStrength[i]|cd.UVSecStrength[i] != 0 {
								filtered++
								break
							}
						}
						if cd.Bits > 0 {
							bits++
						}
						if cd.UVPriStrength != [8]uint8{} || cd.UVSecStrength != [8]uint8{} {
							chroma++
						}
						if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
							t.Errorf("av1.DecodeFrame against avifdec: %s", d)
						}
					})
				}
			}
		}
	}
	t.Logf("%d frames decoded, %d with CDEF strengths that are not 0, %d with cdef_bits other than 0, %d with chroma strengths; cdef_idx coded in %d blocks",
		decoded, filtered, bits, chroma, blocks)
	if filtered == 0 || bits == 0 || chroma == 0 || blocks == 0 {
		t.Errorf("%d frames with CDEF strengths that are not 0, %d with cdef_bits other than 0, %d with chroma strengths, cdef_idx coded in %d blocks; want all of them",
			filtered, bits, chroma, blocks)
	}
}

// TestAV1DecodeVariedCDEFAvifdec encodes corpus images with
// av1.EncodeVariedCDEF, at 8 and 10 bits, whose CDEF damping, cdef_bits,
// strengths and cdef_idx, loop filter, segments, deltas of the quantizer
// index and the loop filter, transform sizes and intra prediction tools
// are random, and decodes the output with avifdec. The decoded planes
// must equal the encoder's reconstruction after the loop filter and CDEF
// exactly, as must those that av1.DecodeFrame decodes; this reaches
// every damping, cdef_bits and strength, CDEF without the loop filter,
// and the blocks of a lossless segment, which CDEF filters too, that
// libaom's choices may not.
func TestAV1DecodeVariedCDEFAvifdec(t *testing.T) {
	var blocks int
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.Illustration && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			for _, depth := range []int{8, 10} {
				name := fmt.Sprintf("%s/420/%d", c.Name, depth)
				var img image.Image = toYCbCr420(c.Image)
				if mono {
					name, img = fmt.Sprintf("%s/400/%d", c.Name, depth), toGrayImage(c.Image)
				}
				for _, q := range []uint8{60, 200} {
					for seed := range uint64(8) {
						seed := seed*0x35 + uint64(q) + uint64(depth)
						t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
							e, want, err := av1.EncodeVariedCDEF(img, q, depth, seed)
							if err != nil {
								t.Fatalf("EncodeVariedCDEF: %v", err)
							}
							if want == nil {
								want = imageSamples(e.Reconstruction)
							}
							data := av1AVIF(t, e)
							if d := compareSamples(avifdecPlanes(t, data), want); d != "" {
								t.Errorf("avifdec against the encoder's reconstruction: %s", d)
							}
							got, u, err := decodeAV1Primary(t, data)
							if err != nil {
								t.Fatalf("DecodeFrame: %v", err)
							}
							if d := compareSamples(got, want); d != "" {
								t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
							}
							blocks += u.CDEF
						})
					}
				}
			}
		}
	}
	t.Logf("cdef_idx coded in %d blocks", blocks)
	if blocks == 0 {
		t.Error("no cdef_idx coded")
	}
}

// TestAV1DecodeVariedSuperresAvifdec encodes corpus images with
// av1.EncodeVariedSuperres, at 8 and 10 bits, in 4:2:0 and monochrome,
// whose frames are coded with superres, at a SuperresDenom and with tile
// columns chosen at random, after the loop filter and CDEF of
// EncodeVariedCDEF, and decodes the output with avifdec. The decoded
// planes must equal the encoder's reconstruction after the upscaling
// process exactly, as must those that av1.DecodeFrame decodes, since the
// process defines every upscaled sample; every SuperresDenom from 9 to
// 16 must be coded, and some frames in two tile columns. libaom, as avifenc links it, codes no frame with
// superres for a still image: its superres-mode is a setting of
// aom_codec_enc_cfg, which avifenc's -a option does not reach. An image
// narrower than 32 samples is left out: superres narrows it to a
// FrameWidth below 16 at some SuperresDenom, which dav1d, unlike the
// specification, raises to Min( 16, UpscaledWidth ) (see
// parseFrameSize in internal/av1), so that it decodes the frame at
// another width.
func TestAV1DecodeVariedSuperresAvifdec(t *testing.T) {
	denoms, tiled := map[int]int{}, 0
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.Illustration && c.Kind != imagetest.OddSize || c.Image.Bounds().Dx() < 32 {
			continue
		}
		for _, mono := range []bool{false, true} {
			for _, depth := range []int{8, 10} {
				name := fmt.Sprintf("%s/420/%d", c.Name, depth)
				var img image.Image = toYCbCr420(c.Image)
				if mono {
					name, img = fmt.Sprintf("%s/400/%d", c.Name, depth), toGrayImage(c.Image)
				}
				for _, q := range []uint8{60, 200} {
					for seed := range uint64(8) {
						seed := seed*0x35 + uint64(q) + uint64(depth)
						t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
							e, want, err := av1.EncodeVariedSuperres(img, q, depth, seed)
							if err != nil {
								t.Fatalf("EncodeVariedSuperres: %v", err)
							}
							if want == nil {
								want = imageSamples(e.Reconstruction)
							}
							data := av1AVIF(t, e)
							if d := compareSamples(avifdecPlanes(t, data), want); d != "" {
								t.Errorf("avifdec against the encoder's reconstruction: %s", d)
							}
							got, h, _, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
							if err != nil {
								t.Fatalf("DecodeFrame: %v", err)
							}
							if !h.UseSuperres || h.FrameWidth >= h.UpscaledWidth {
								t.Fatalf("use_superres %v, FrameWidth %d, UpscaledWidth %d; want a frame upscaled by superres", h.UseSuperres, h.FrameWidth, h.UpscaledWidth)
							}
							denoms[h.SuperresDenom]++
							if h.TileInfo.TileCols > 1 {
								tiled++
							}
							if d := compareSamples(got, want); d != "" {
								t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
							}
						})
					}
				}
			}
		}
	}
	t.Logf("frames by SuperresDenom: %v; %d in two tile columns", denoms, tiled)
	for d := 9; d <= 16; d++ {
		if denoms[d] == 0 {
			t.Errorf("no frame with SuperresDenom %d", d)
		}
	}
	if tiled == 0 {
		t.Error("no frame in two tile columns")
	}
}

// TestAV1DecodeRestorationAvifenc decodes with av1.DecodeFrame, which
// applies loop restoration, the corpus as avifenc (libaom) encodes it
// with loop restoration on and its other tools left as they are, in each
// of av1DecodeFormats, at speeds 2 and 4, below which libaom writes it,
// and three qualities, as a still image and as the key frame of an image
// sequence, which avifenc encodes with libaom's good quality usage. It
// compares the planes with those that avifdec (dav1d) decodes, which
// must match exactly, since the loop restoration process defines every
// filtered sample. The frames must code each FrameRestorationType, in
// luma and in chroma, units of both filters, and 128 × 128 superblocks,
// which libaom chooses only in an image sequence.
func TestAV1DecodeRestorationAvifenc(t *testing.T) {
	var decoded, restored, sb128 int
	var types [2][4]int
	var units av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		for _, fm := range av1DecodeFormats {
			yuv, depth := fm.yuv, fm.depth
			for _, sequence := range []bool{false, true} {
				for _, speed := range []string{"2", "4"} {
					for _, q := range []string{"20", "50", "80"} {
						name := fmt.Sprintf("%s/%s/still/s%s/q%s", c.Name, fm.name, speed, q)
						if sequence {
							name = fmt.Sprintf("%s/%s/sequence/s%s/q%s", c.Name, fm.name, speed, q)
						}
						t.Run(name, func(t *testing.T) {
							args := append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, av1RestorationOpts...)
							var data, frame []byte
							if sequence {
								data = avifencEncodeSequence(t, c.Image, 2, args...)
								frame = av1FirstSample(t, data)
							} else {
								data = avifencEncode(t, c.Image, args...)
								frame = av1PrimaryItem(t, data)
							}
							got, h, u, err := decodeAV1Frame(t, frame)
							if err != nil {
								t.Fatalf("DecodeFrame: %v", err)
							}
							decoded++
							if l := h.LoopRestoration; l.UsesLr {
								restored++
								types[0][l.Type[0]]++
								types[1][l.Type[1]]++
								types[1][l.Type[2]]++
								tu, err := av1.ParseTemporalUnit(frame, nil)
								if err != nil {
									t.Fatal(err)
								}
								if tu.Sequence.Use128x128Superblock {
									sb128++
								}
							}
							units.Wiener += u.Wiener
							units.SelfGuided += u.SelfGuided
							if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
								t.Errorf("av1.DecodeFrame against avifdec: %s", d)
							}
						})
					}
				}
			}
		}
	}
	t.Logf("%d frames decoded, %d with loop restoration, %d of them with 128 × 128 superblocks; FrameRestorationType of luma %v and of chroma %v; %d Wiener and %d self guided units",
		decoded, restored, sb128, types[0], types[1], units.Wiener, units.SelfGuided)
	for p, name := range []string{"luma", "chroma"} {
		for typ := 1; typ < 4; typ++ {
			if types[p][typ] == 0 {
				t.Errorf("no frame with FrameRestorationType %d for %s", typ, name)
			}
		}
	}
	if sb128 == 0 || units.Wiener == 0 || units.SelfGuided == 0 {
		t.Errorf("%d frames with loop restoration and 128 × 128 superblocks, %d Wiener and %d self guided units; want all of them", sb128, units.Wiener, units.SelfGuided)
	}
}

// av1FilmGrainCases are the libaom settings, passed through avifenc,
// that make it write film grain parameters: each of the 16 test vectors
// of film-grain-test, and the parameters that libaom estimates from the
// noise that it removes with denoise-noise-level. libaom 3.14.1 writes
// the latter wrongly for a monochrome frame: it codes
// ar_coeffs_cb_plus_128 and ar_coeffs_cr_plus_128, which
// film_grain_params() reads only with chroma (Section 5.9.30), so that
// the rest of the frame is read from the wrong bits. dav1d decodes such
// a frame to noise, and av1.DecodeFrame rejects it, so the tests leave
// that case out.
func av1FilmGrainCases() []struct {
	name string
	opts []string
} {
	var cases []struct {
		name string
		opts []string
	}
	for i := 1; i <= 16; i++ {
		cases = append(cases, struct {
			name string
			opts []string
		}{fmt.Sprintf("test-vector-%d", i), []string{"-a", fmt.Sprintf("film-grain-test=%d", i)}})
	}
	return append(cases, struct {
		name string
		opts []string
	}{"denoised", []string{"-a", "denoise-noise-level=20"}})
}

// TestAV1DecodeFilmGrainAvifenc decodes with av1.DecodeFrame, which adds
// film grain to the frames that apply it, the corpus as avifenc (libaom)
// encodes it with each case of av1FilmGrainCases, in each of
// av1DecodeFormats, and compares the planes with those that avifdec
// (dav1d) decodes, which must match exactly, since the film grain
// synthesis process of the specification defines every sample and
// dav1d implements it exactly. The frames must apply grain, with and
// without overlap, with chroma scaled from luma and by points of its
// own, and with ar_coeff_lag 2 and 3, the only two that libaom writes.
// TestAV1DecodeVariedFilmGrainAvifdec reaches the rest.
func TestAV1DecodeFilmGrainAvifenc(t *testing.T) {
	var decoded, grain, overlap, fromLuma, chromaPoints int
	var lags [4]int
	for _, c := range imagetest.Corpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		for _, fm := range av1DecodeFormats {
			yuv, depth := fm.yuv, fm.depth
			for _, gc := range av1FilmGrainCases() {
				if gc.name == "denoised" && yuv == "400" {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/%s", c.Name, fm.name, gc.name), func(t *testing.T) {
					data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", "8", "-q", "50"}, gc.opts...)...)
					got, h, _, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
					if err != nil {
						t.Fatalf("DecodeFrame: %v", err)
					}
					decoded++
					if g := h.FilmGrain; g.ApplyGrain {
						grain++
						lags[g.ARCoeffLag]++
						if g.OverlapFlag {
							overlap++
						}
						if g.ChromaScalingFromLuma {
							fromLuma++
						}
						if g.NumCbPoints != 0 {
							chromaPoints++
						}
					}
					if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
						t.Errorf("av1.DecodeFrame against avifdec: %s", d)
					}
				})
			}
		}
	}
	t.Logf("%d frames decoded, %d applying film grain: %d with overlap, %d with chroma scaled from luma, %d with chroma points, ar_coeff_lag 0 to 3 in %v",
		decoded, grain, overlap, fromLuma, chromaPoints, lags)
	if grain == 0 || overlap == 0 || overlap == grain || fromLuma == 0 || chromaPoints == 0 || lags[2] == 0 || lags[3] == 0 {
		t.Error("the frames do not apply film grain in every way listed above")
	}
}

// TestAV1DecodeVariedFilmGrainAvifdec encodes corpus images with
// av1.EncodeVariedFilmGrain, at 8 and 10 bits, in 4:2:0 and monochrome,
// with film grain parameters chosen at random, and decodes the output
// with avifdec. The decoded planes must equal exactly the samples that
// the encoder computes the decoding process to output, with film grain,
// as must those that av1.DecodeFrame decodes; this reaches every
// ar_coeff_lag, clipping to the restricted range, and the parameters
// over their whole ranges, which libaom's test vectors do not.
func TestAV1DecodeVariedFilmGrainAvifdec(t *testing.T) {
	var frames, restricted, overlap, fromLuma, chromaPoints int
	var lags [4]int
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			for _, depth := range []int{8, 10} {
				name := fmt.Sprintf("%s/420/%d", c.Name, depth)
				var img image.Image = toYCbCr420(c.Image)
				if mono {
					name, img = fmt.Sprintf("%s/400/%d", c.Name, depth), toGrayImage(c.Image)
				}
				for seed := range uint64(8) {
					seed := seed*0x3b + uint64(depth)
					t.Run(fmt.Sprintf("%s/seed%d", name, seed), func(t *testing.T) {
						e, want, err := av1.EncodeVariedFilmGrain(img, 120, depth, seed)
						if err != nil {
							t.Fatalf("EncodeVariedFilmGrain: %v", err)
						}
						data := av1AVIF(t, e)
						if d := compareSamples(avifdecPlanes(t, data), want); d != "" {
							t.Errorf("avifdec against the encoder's output: %s", d)
						}
						got, h, _, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						if d := compareSamples(got, want); d != "" {
							t.Errorf("av1.DecodeFrame against the encoder's output: %s", d)
						}
						g := h.FilmGrain
						frames++
						lags[g.ARCoeffLag]++
						if g.ClipToRestrictedRange {
							restricted++
						}
						if g.OverlapFlag {
							overlap++
						}
						if g.ChromaScalingFromLuma {
							fromLuma++
						}
						if g.NumCbPoints != 0 {
							chromaPoints++
						}
					})
				}
			}
		}
	}
	t.Logf("%d frames: %d clipped to the restricted range, %d with overlap, %d with chroma scaled from luma, %d with chroma points, ar_coeff_lag 0 to 3 in %v",
		frames, restricted, overlap, fromLuma, chromaPoints, lags)
	if restricted == 0 || overlap == 0 || fromLuma == 0 || chromaPoints == 0 || slices.Contains(lags[:], 0) {
		t.Error("the frames do not apply film grain in every way listed above")
	}
}

// TestAV1DecodeVariedRestorationAvifdec encodes corpus images with
// av1.EncodeVariedRestoration, at 8 and 10 bits, in 4:2:0 and
// monochrome, whose lr_params() and restoration units are chosen at
// random after the loop filter and CDEF of EncodeVariedCDEF, with
// superres in the odd seeds, 128 × 128 superblocks and one or two tile
// columns as the seed chooses, and decodes the output with avifdec. The
// decoded planes must equal the encoder's reconstruction after loop
// restoration exactly, as must those that av1.DecodeFrame decodes, since
// the process defines every restored sample; this reaches every
// LoopRestorationSize, Wiener coefficients and self guided filter sets
// and projections over their whole ranges, and units with superres,
// that libaom's choices may not. Every FrameRestorationType must be
// coded, each LoopRestorationSize of luma, chroma units of half its
// size, and frames with superres, with 128 × 128 superblocks and in two
// tile columns. As in TestAV1DecodeVariedSuperresAvifdec, images
// narrower than 32 samples are coded without superres.
func TestAV1DecodeVariedRestorationAvifdec(t *testing.T) {
	var types [4]int
	sizes := map[int]int{}
	var halfChroma, superres, sb128, tiled int
	var units av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.Illustration && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			for _, depth := range []int{8, 10} {
				name := fmt.Sprintf("%s/420/%d", c.Name, depth)
				var img image.Image = toYCbCr420(c.Image)
				if mono {
					name, img = fmt.Sprintf("%s/400/%d", c.Name, depth), toGrayImage(c.Image)
				}
				for _, q := range []uint8{60, 200} {
					for seed := range uint64(8) {
						seed := seed*0x35 + uint64(q) + uint64(depth)
						t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
							e, want, err := av1.EncodeVariedRestoration(img, q, depth, seed, seed%2 == 1 && img.Bounds().Dx() >= 32)
							if err != nil {
								t.Fatalf("EncodeVariedRestoration: %v", err)
							}
							if want == nil {
								want = imageSamples(e.Reconstruction)
							}
							data := av1AVIF(t, e)
							if d := compareSamples(avifdecPlanes(t, data), want); d != "" {
								t.Errorf("avifdec against the encoder's reconstruction: %s", d)
							}
							got, h, u, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
							if err != nil {
								t.Fatalf("DecodeFrame: %v", err)
							}
							if d := compareSamples(got, want); d != "" {
								t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
							}
							l := h.LoopRestoration
							if !l.UsesLr {
								t.Fatal("frame without loop restoration")
							}
							for _, typ := range l.Type {
								types[typ]++
							}
							sizes[l.Size[0]]++
							if l.Type[1] != av1.RestoreNone && l.Size[1] < l.Size[0] {
								halfChroma++
							}
							if h.UseSuperres {
								superres++
							}
							if e.Sequence.Use128x128Superblock {
								sb128++
							}
							if h.TileInfo.TileCols > 1 {
								tiled++
							}
							units.Wiener += u.Wiener
							units.SelfGuided += u.SelfGuided
						})
					}
				}
			}
		}
	}
	t.Logf("FrameRestorationType of the planes %v, LoopRestorationSize of luma %v, %d frames with chroma units of half the size, %d with superres, %d with 128 × 128 superblocks, %d in two tile columns; %d Wiener and %d self guided units",
		types, sizes, halfChroma, superres, sb128, tiled, units.Wiener, units.SelfGuided)
	for typ, n := range types {
		if n == 0 {
			t.Errorf("no plane with FrameRestorationType %d", typ)
		}
	}
	for _, size := range []int{64, 128, 256} {
		if sizes[size] == 0 {
			t.Errorf("no frame with a LoopRestorationSize of %d for luma", size)
		}
	}
	if halfChroma == 0 || superres == 0 || sb128 == 0 || tiled == 0 || units.Wiener == 0 || units.SelfGuided == 0 {
		t.Error("want frames with chroma units of half the size, with superres, with 128 × 128 superblocks and in two tile columns, and units of both filters")
	}
}

// av1SegmentationCases are the libaom settings, passed through avifenc,
// that code segmentation, delta q or delta lf. libaom writes delta q for
// a still image, which avifenc encodes with libaom's all intra usage, in
// its perceptual modes, and delta lf with it on request. It writes the
// segmentation of variance adaptive quantization only with its good
// quality usage, which avifenc takes for an image sequence, so that the
// case with it encodes two frames and decodes the key frame, and only at
// speed 6 and below; that usage writes delta q too, in its objective
// delta q mode, which the case turns off. The other modes of adaptive
// quantization write no segmentation in a key frame, and the objective
// delta q mode no delta q in a still image. Each case must decode frames
// that code what it turns on, and the decoded blocks must take segments
// other than 0 or deltas that are not 0, and none that it does not turn
// on.
var av1SegmentationCases = []struct {
	name                     string
	opts                     []string
	speeds                   []string
	sequence                 bool
	segment, deltaQ, deltaLF bool
}{
	{name: "deltaq-perceptual", opts: []string{"-a", "deltaq-mode=2"}, speeds: []string{"2", "6", "8"}, deltaQ: true},
	{name: "deltaq-perceptual-ai", opts: []string{"-a", "deltaq-mode=3"}, speeds: []string{"2", "6", "8"}, deltaQ: true},
	{name: "deltaq-lf", opts: []string{"-a", "deltaq-mode=3", "-a", "delta-lf-mode=1"}, speeds: []string{"2", "6", "8"}, deltaQ: true, deltaLF: true},
	{name: "aq-variance", opts: []string{"-a", "aq-mode=1", "-a", "deltaq-mode=0"}, speeds: []string{"2", "4", "6"}, sequence: true, segment: true},
}

// TestAV1DecodeSegmentationAvifenc decodes with av1.DecodeFrame the
// corpus as avifenc (libaom) encodes it with each case of
// av1SegmentationCases, as 4:2:0 and as monochrome, at its speeds and
// three qualities, and compares the planes with those that avifdec
// (dav1d) decodes, which must match exactly. The loop filter is on, so
// that the levels that delta lf and the segments adjust are applied.
func TestAV1DecodeSegmentationAvifenc(t *testing.T) {
	for _, tc := range av1SegmentationCases {
		t.Run(tc.name, func(t *testing.T) {
			opts := append(append([]string{}, av1FilteredOpts...), tc.opts...)
			var decoded, coded int
			var uses av1.IntraToolUse
			for _, c := range imagetest.Corpus() {
				if c.Kind == imagetest.Alpha {
					continue
				}
				for _, fm := range av1DecodeFormats {
					yuv, depth := fm.yuv, fm.depth
					for _, speed := range tc.speeds {
						for _, q := range []string{"20", "60", "80"} {
							name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q)
							t.Run(name, func(t *testing.T) {
								args := append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, opts...)
								var data, frame []byte
								if tc.sequence {
									data = avifencEncodeSequence(t, c.Image, 2, args...)
									frame = av1FirstSample(t, data)
								} else {
									data = avifencEncode(t, c.Image, args...)
									frame = av1PrimaryItem(t, data)
								}
								got, h, u, err := decodeAV1Frame(t, frame)
								if err != nil {
									t.Fatalf("DecodeFrame: %v", err)
								}
								decoded++
								if tc.segment && h.Segmentation.Enabled || tc.deltaQ && h.DeltaQPresent || tc.deltaLF && h.DeltaLFPresent {
									coded++
								}
								uses.Segment += u.Segment
								uses.DeltaQ += u.DeltaQ
								uses.DeltaLF += u.DeltaLF
								if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
									t.Errorf("av1.DecodeFrame against avifdec: %s", d)
								}
							})
						}
					}
				}
			}
			t.Logf("%d frames decoded, %d of them with what the case turns on; %d blocks of a segment other than 0, %d with a delta q, %d with a delta lf",
				decoded, coded, uses.Segment, uses.DeltaQ, uses.DeltaLF)
			if coded == 0 {
				t.Fatalf("%d frames decoded, none with what the case turns on", decoded)
			}
			for _, u := range []struct {
				name string
				n    int
				on   bool
			}{{"a segment other than 0", uses.Segment, tc.segment}, {"a delta q", uses.DeltaQ, tc.deltaQ}, {"a delta lf", uses.DeltaLF, tc.deltaLF}} {
				if (u.n > 0) != u.on {
					t.Errorf("%d blocks with %s, want some: %v", u.n, u.name, u.on)
				}
			}
		})
	}
}

// avifencEncodeSequence encodes n copies of m as an image sequence with
// avifenc and opts.
func avifencEncodeSequence(tb testing.TB, m image.Image, n int, opts ...string) []byte {
	tb.Helper()
	frames := make([]image.Image, n)
	for i := range frames {
		frames[i] = m
	}
	return avifencEncodeFrames(tb, frames, opts...)
}

// avifencEncodeFrames encodes frames as an image sequence with avifenc
// and opts.
func avifencEncodeFrames(tb testing.TB, frames []image.Image, opts ...string) []byte {
	tb.Helper()
	dir := tb.TempDir()
	args := append([]string{}, opts...)
	for i, m := range frames {
		name := fmt.Sprintf("in%d.png", i)
		writeInputPNG(tb, dir, name, m)
		args = append(args, name)
	}
	avifenc.run(tb, dir, append(args, "out.avif")...)
	return readFile(tb, filepath.Join(dir, "out.avif"))
}

// av1PrimaryItem returns the AV1 data of the primary image of the AVIF
// file data.
func av1PrimaryItem(tb testing.TB, data []byte) []byte {
	tb.Helper()
	f, err := heif.Read(bytes.NewReader(data), heif.WithData)
	if err != nil {
		tb.Fatalf("heif.Read: %v", err)
	}
	return f.Primary.Data
}

// av1FirstSample returns the first sample of the one track of the AVIF
// image sequence data, as avifenc writes it.
func av1FirstSample(tb testing.TB, data []byte) []byte {
	tb.Helper()
	return av1Samples(tb, data)[0]
}

// av1Samples returns the samples of the one track of the AVIF image
// sequence data, as avifenc writes it, each a temporal unit: the sample
// sizes of 'stsz', the samples of each chunk of 'stsc' and the chunk
// offsets of 'stco', which internal/heif does not read.
func av1Samples(tb testing.TB, data []byte) [][]byte {
	tb.Helper()
	var sizes, perChunk, firstChunks []uint32
	var offsets []uint64
	var walk func(b []byte)
	walk = func(b []byte) {
		for len(b) >= 8 {
			n := binary.BigEndian.Uint32(b)
			if n < 8 || uint64(n) > uint64(len(b)) {
				tb.Fatalf("box of %d bytes in %d", n, len(b))
			}
			body := b[8:n]
			// entries returns the count of entries of size bytes after
			// the version, flags and header bytes of body.
			entries := func(header, size int) int {
				if len(body) < 4+header {
					tb.Fatalf("short '%s'", b[4:8])
				}
				count := int(binary.BigEndian.Uint32(body[header:]))
				if count > (len(body)-4-header)/size {
					tb.Fatalf("'%s' of %d entries in %d bytes", b[4:8], count, len(body))
				}
				return count
			}
			switch string(b[4:8]) {
			case "moov", "trak", "mdia", "minf", "stbl":
				walk(body)
			case "stsz":
				// version and flags, sample_size, sample_count, and
				// entry_size unless sample_size is set.
				if len(body) < 12 {
					tb.Fatal("short 'stsz'")
				}
				if size := binary.BigEndian.Uint32(body[4:]); size != 0 {
					count := binary.BigEndian.Uint32(body[8:])
					if uint64(count) > uint64(len(data)) {
						tb.Fatalf("'stsz' of %d samples in %d bytes", count, len(data))
					}
					for range count {
						sizes = append(sizes, size)
					}
				} else {
					for i := range entries(8, 4) {
						sizes = append(sizes, binary.BigEndian.Uint32(body[12+4*i:]))
					}
				}
			case "stsc":
				// version and flags, entry_count, and first_chunk,
				// samples_per_chunk and sample_description_index.
				for i := range entries(4, 12) {
					firstChunks = append(firstChunks, binary.BigEndian.Uint32(body[8+12*i:]))
					perChunk = append(perChunk, binary.BigEndian.Uint32(body[12+12*i:]))
				}
			case "stco":
				// version and flags, entry_count, chunk_offset.
				for i := range entries(4, 4) {
					offsets = append(offsets, uint64(binary.BigEndian.Uint32(body[8+4*i:])))
				}
			}
			b = b[n:]
		}
	}
	walk(data)
	var samples [][]byte
	for chunk, off := range offsets {
		n := uint32(0)
		for i, first := range firstChunks {
			if uint64(first) <= uint64(chunk)+1 {
				n = perChunk[i]
			}
		}
		for range n {
			if len(samples) == len(sizes) {
				tb.Fatalf("more samples in the chunks than the %d of 'stsz'", len(sizes))
			}
			size := uint64(sizes[len(samples)])
			if size == 0 || off+size > uint64(len(data)) {
				tb.Fatalf("sample %d of %d bytes at %d in %d", len(samples), size, off, len(data))
			}
			samples = append(samples, data[off:off+size])
			off += size
		}
	}
	if len(samples) == 0 || len(samples) != len(sizes) {
		tb.Fatalf("%d samples in the chunks, %d in 'stsz'", len(samples), len(sizes))
	}
	return samples
}

// decodeAV1Frame decodes the one frame of the temporal unit data with
// av1.DecodeFrame, and returns its header too.
func decodeAV1Frame(tb testing.TB, data []byte) (*ycbcr.Planes, *av1.FrameHeader, av1.IntraToolUse, error) {
	tb.Helper()
	tu, err := av1.ParseTemporalUnit(data, nil)
	if err != nil {
		tb.Fatalf("ParseTemporalUnit: %v", err)
	}
	if len(tu.Frames) != 1 {
		tb.Fatalf("%d frames, want 1", len(tu.Frames))
	}
	fr := tu.Frames[0]
	m, u, err := av1.DecodeFrame(tu.Sequence, fr.Header, fr.Tiles)
	return m, fr.Header, u, err
}

// TestAV1DecodeVariedSegmentationAvifdec encodes corpus images with
// av1.EncodeVariedSegmentation, whose segment_id of every block and
// deltas of the quantizer index and the loop filter of every superblock
// are random, and decodes the output with avifdec. The decoded planes
// must equal the encoder's reconstruction exactly; this reaches the
// segments, lossless among them, the segment_id before skip, and the
// deltas up to the largest that the syntax codes, at every delta_q_res
// and delta_lf_res, that libaom's choices may not. The frames must use
// segments and both deltas, as av1.DecodeFrame counts them.
func TestAV1DecodeVariedSegmentationAvifdec(t *testing.T) {
	var uses av1.IntraToolUse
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
				for seed := range uint64(4) {
					preSkip, multi := seed&1 != 0, seed&2 != 0
					t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
						e, err := av1.EncodeVariedSegmentation(img, q, seed, preSkip, multi)
						if err != nil {
							t.Fatalf("EncodeVariedSegmentation: %v", err)
						}
						data := av1AVIF(t, e)
						if d := comparePlanes(avifdecDecodeY4M(t, data), e.Reconstruction); d != "" {
							t.Errorf("avifdec against the encoder's reconstruction: %s", d)
						}
						_, u, err := decodeAV1Primary(t, data)
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						uses.Segment += u.Segment
						uses.DeltaQ += u.DeltaQ
						uses.DeltaLF += u.DeltaLF
					})
				}
			}
		}
	}
	t.Logf("%d blocks of a segment other than 0, %d with a delta q, %d with a delta lf", uses.Segment, uses.DeltaQ, uses.DeltaLF)
	if uses.Segment == 0 || uses.DeltaQ == 0 || uses.DeltaLF == 0 {
		t.Errorf("%d blocks of a segment other than 0, %d with a delta q, %d with a delta lf; want all three", uses.Segment, uses.DeltaQ, uses.DeltaLF)
	}
}

// av1QMatrixCases are the libaom settings, passed through avifenc, that
// code quantizer matrices: libaom's own levels, which it chooses from
// the quantizer index, and the whole range of levels, which spreads
// them over the qualities.
var av1QMatrixCases = []struct {
	name string
	opts []string
}{
	{name: "default", opts: []string{"-a", "enable-qm=1"}},
	{name: "all-levels", opts: []string{"-a", "tune=psnr", "-a", "enable-qm=1", "-a", "qm-min=0", "-a", "qm-max=15"}},
}

// TestAV1DecodeQMatrixAvifenc decodes with av1.DecodeFrame the corpus as
// avifenc (libaom) encodes it with each case of av1QMatrixCases, as
// 4:2:0 and as monochrome, at three speeds and four qualities, and
// compares the planes with those that avifdec (dav1d) decodes, which
// must match exactly. Each case must decode frames whose transform
// blocks are dequantized with a matrix.
func TestAV1DecodeQMatrixAvifenc(t *testing.T) {
	for _, tc := range av1QMatrixCases {
		t.Run(tc.name, func(t *testing.T) {
			opts := append(append([]string{}, av1DecodableOpts...), tc.opts...)
			var decoded, qmatrix int
			levels := map[[2]uint8]bool{}
			for _, c := range imagetest.Corpus() {
				if c.Kind == imagetest.Alpha {
					continue
				}
				for _, fm := range av1DecodeFormats {
					yuv, depth := fm.yuv, fm.depth
					for _, speed := range []string{"2", "6", "8"} {
						for _, q := range []string{"10", "40", "70", "90"} {
							t.Run(fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q), func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, opts...)...)
								got, h, u, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
								if err != nil {
									t.Fatalf("DecodeFrame: %v", err)
								}
								decoded++
								qmatrix += u.QMatrix
								if qp := h.Quantization; qp.UsingQMatrix {
									levels[[2]uint8{qp.QMY, qp.QMU}] = true
								}
								if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
									t.Errorf("av1.DecodeFrame against avifdec: %s", d)
								}
							})
						}
					}
				}
			}
			t.Logf("%d frames decoded, %d transform blocks dequantized with a matrix; qm_y and qm_u %v", decoded, qmatrix, slices.SortedFunc(maps.Keys(levels), func(a, b [2]uint8) int {
				return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
			}))
			if qmatrix == 0 {
				t.Fatalf("%d frames decoded, no transform block dequantized with a matrix", decoded)
			}
		})
	}
}

// TestAV1DecodeVariedQMatrixAvifdec encodes corpus images with
// av1.EncodeVariedQMatrix, at each level of the quantizer matrices for
// luma, with another for chroma, and decodes the output with avifdec.
// The decoded planes must equal the encoder's reconstruction exactly;
// this reaches every level and plane type of Quantizer_Matrix at every
// transform size and type, and a lossless segment, which takes no
// matrix, that libaom's choices do not. av1.DecodeFrame must decode them
// to the same planes, with transform blocks dequantized with a matrix.
func TestAV1DecodeVariedQMatrixAvifdec(t *testing.T) {
	var qmatrix, lossless int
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
			for _, q := range []uint8{60, 200} {
				for level := range uint8(16) {
					t.Run(fmt.Sprintf("%s/q%d/level%d", name, q, level), func(t *testing.T) {
						e, err := av1.EncodeVariedQMatrix(img, q, uint64(level), level, (level+7)%16)
						if err != nil {
							t.Fatalf("EncodeVariedQMatrix: %v", err)
						}
						data := av1AVIF(t, e)
						if d := comparePlanes(avifdecDecodeY4M(t, data), e.Reconstruction); d != "" {
							t.Errorf("avifdec against the encoder's reconstruction: %s", d)
						}
						got, u, err := decodeAV1Primary(t, data)
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						if d := compareSamples(got, imageSamples(e.Reconstruction)); d != "" {
							t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
						}
						qmatrix += u.QMatrix
						lossless += u.Segment
					})
				}
			}
		}
	}
	t.Logf("%d transform blocks dequantized with a matrix, %d blocks of the lossless segment", qmatrix, lossless)
	if qmatrix == 0 || lossless == 0 {
		t.Errorf("%d transform blocks dequantized with a matrix, %d blocks of the lossless segment; want both", qmatrix, lossless)
	}
}

// av1TxSizeCases are the libaom settings, passed through avifenc, under
// which it chooses transform size selection, which its transform size
// search, always on through avifenc, makes for many frames: as they
// are, for intra blocks, and with the screen content tools, for the
// transform size trees of blocks that use intra block copy too. Each
// case must decode frames with TX_MODE_SELECT, with blocks whose
// tx_depth is not 0, and with intraBC, blocks that split a transform
// block with txfm_split; libaom finds screen content in some
// illustrations of its own, and may code trees for them in the other
// case too.
var av1TxSizeCases = []struct {
	name    string
	opts    []string
	speeds  []string
	intraBC bool
}{
	{name: "intra", speeds: []string{"2", "4", "6", "8"}},
	{name: "screen", opts: []string{"-a", "tune-content=screen", "-a", "enable-palette=1", "-a", "enable-intrabc=1"}, speeds: []string{"2", "4", "6", "9"}, intraBC: true},
}

// TestAV1DecodeTxSizeAvifenc decodes with av1.DecodeFrame the corpus as
// avifenc (libaom) encodes it with each case of av1TxSizeCases, as 4:2:0
// and as monochrome, at its speeds and two qualities, and compares the
// planes with those that avifdec (dav1d) decodes, which must match
// exactly.
func TestAV1DecodeTxSizeAvifenc(t *testing.T) {
	for _, tc := range av1TxSizeCases {
		t.Run(tc.name, func(t *testing.T) {
			opts := append(append([]string{}, av1DecodableOpts...), tc.opts...)
			var decoded, selected int
			var uses av1.IntraToolUse
			for _, c := range imagetest.Corpus() {
				if c.Kind == imagetest.Alpha {
					continue
				}
				for _, fm := range av1DecodeFormats {
					yuv, depth := fm.yuv, fm.depth
					for _, speed := range tc.speeds {
						for _, q := range []string{"20", "80"} {
							t.Run(fmt.Sprintf("%s/%s/s%s/q%s", c.Name, fm.name, speed, q), func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-d", depth, "-s", speed, "-q", q}, opts...)...)
								got, h, u, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
								if err != nil {
									t.Fatalf("DecodeFrame: %v", err)
								}
								decoded++
								if h.TxMode == av1.TxModeSelect {
									selected++
								}
								uses.TxDepth += u.TxDepth
								uses.TxfmSplit += u.TxfmSplit
								uses.IntraBC += u.IntraBC
								if d := compareSamples(got, avifdecPlanes(t, data)); d != "" {
									t.Errorf("av1.DecodeFrame against avifdec: %s", d)
								}
							})
						}
					}
				}
			}
			t.Logf("%d frames decoded, %d with TX_MODE_SELECT; %d blocks with tx_depth other than 0, %d that split with txfm_split, %d with intra block copy",
				decoded, selected, uses.TxDepth, uses.TxfmSplit, uses.IntraBC)
			if selected == 0 || uses.TxDepth == 0 || tc.intraBC && uses.TxfmSplit == 0 {
				t.Errorf("%d frames with TX_MODE_SELECT, %d blocks with tx_depth other than 0, %d that split with txfm_split; want transform size trees: %v",
					selected, uses.TxDepth, uses.TxfmSplit, tc.intraBC)
			}
		})
	}
}

// TestAV1DecodeVariedTxSizeAvifdec encodes corpus images with
// av1.EncodeVariedTxSize, whose transform sizes and transform size trees
// are random, without and with the intra prediction tools, palettes and
// intra block copy, which predict by transform blocks, and decodes the
// output with avifdec. The decoded planes must equal the encoder's
// reconstruction exactly; this reaches the depths, the trees and their
// contexts that libaom's choices may not. av1.DecodeFrame must decode
// them to the same planes, with blocks of both.
func TestAV1DecodeVariedTxSizeAvifdec(t *testing.T) {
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
			for _, tools := range []bool{false, true} {
				for _, q := range []uint8{60, 200} {
					for seed := range uint64(2) {
						t.Run(fmt.Sprintf("%s/tools-%v/q%d/seed%d", name, tools, q, seed), func(t *testing.T) {
							e, err := av1.EncodeVariedTxSize(img, q, seed, tools)
							if err != nil {
								t.Fatalf("EncodeVariedTxSize: %v", err)
							}
							data := av1AVIF(t, e)
							if d := comparePlanes(avifdecDecodeY4M(t, data), e.Reconstruction); d != "" {
								t.Errorf("avifdec against the encoder's reconstruction: %s", d)
							}
							got, u, err := decodeAV1Primary(t, data)
							if err != nil {
								t.Fatalf("DecodeFrame: %v", err)
							}
							if d := compareSamples(got, imageSamples(e.Reconstruction)); d != "" {
								t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
							}
							uses.TxDepth += u.TxDepth
							uses.TxfmSplit += u.TxfmSplit
						})
					}
				}
			}
		}
	}
	t.Logf("%d blocks with tx_depth other than 0, %d that split with txfm_split", uses.TxDepth, uses.TxfmSplit)
	if uses.TxDepth == 0 || uses.TxfmSplit == 0 {
		t.Errorf("%d blocks with tx_depth other than 0, %d that split with txfm_split; want both", uses.TxDepth, uses.TxfmSplit)
	}
}

// TestAV1DecodeVariedHighBitDepthAvifdec encodes corpus images with
// av1.EncodeVariedHighBitDepth, as 10-bit frames whose partitions,
// modes, intra prediction tools, palettes, intra block copy motion
// vectors, segments, deltas, quantizer matrices and transform sizes are
// random, and decodes the output with avifdec. The decoded planes must
// equal the encoder's reconstruction exactly, as must those that
// av1.DecodeFrame decodes; this reaches, at 10 bits, the palette
// colours, the quantizer indices, lossless among them, and the matrix
// levels that libaom's choices may not. Each tool must be used.
func TestAV1DecodeVariedHighBitDepthAvifdec(t *testing.T) {
	var uses av1.IntraToolUse
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.Illustration && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			name := c.Name + "/420p10"
			var img image.Image = toYCbCr420(c.Image)
			if mono {
				name, img = c.Name+"/400p10", toGrayImage(c.Image)
			}
			for _, q := range []uint8{0, 60, 200} {
				for seed := range uint64(3) {
					seed := seed*0x55 + uint64(q)
					t.Run(fmt.Sprintf("%s/q%d/seed%d", name, q, seed), func(t *testing.T) {
						e, want, err := av1.EncodeVariedHighBitDepth(img, q, seed)
						if err != nil {
							t.Fatalf("EncodeVariedHighBitDepth: %v", err)
						}
						data := av1AVIF(t, e)
						if d := compareSamples(avifdecPlanes(t, data), want); d != "" {
							t.Errorf("avifdec against the encoder's reconstruction: %s", d)
						}
						got, u, err := decodeAV1Primary(t, data)
						if err != nil {
							t.Fatalf("DecodeFrame: %v", err)
						}
						if d := compareSamples(got, want); d != "" {
							t.Errorf("av1.DecodeFrame against the encoder's reconstruction: %s", d)
						}
						uses.FilterIntra += u.FilterIntra
						uses.CFL += u.CFL
						uses.EdgeFilter += u.EdgeFilter
						uses.Palette += u.Palette
						uses.IntraBC += u.IntraBC
						uses.Segment += u.Segment
						uses.DeltaQ += u.DeltaQ
						uses.QMatrix += u.QMatrix
						uses.TxDepth += u.TxDepth
						uses.TxfmSplit += u.TxfmSplit
					})
				}
			}
		}
	}
	t.Logf("%+v", uses)
	for _, u := range []struct {
		name string
		n    int
	}{
		{"filter intra", uses.FilterIntra}, {"chroma from luma", uses.CFL}, {"the intra edge filter", uses.EdgeFilter},
		{"a palette", uses.Palette}, {"intra block copy", uses.IntraBC}, {"a segment other than 0", uses.Segment},
		{"a delta q", uses.DeltaQ}, {"a quantizer matrix", uses.QMatrix}, {"tx_depth", uses.TxDepth}, {"txfm_split", uses.TxfmSplit},
	} {
		if u.n == 0 {
			t.Errorf("no block used %s", u.name)
		}
	}
}

// compareSamples compares the samples of two frames of the same format
// plane by plane, and describes the first difference, or returns "".
func compareSamples(got, want *ycbcr.Planes) string {
	if got.Width != want.Width || got.Height != want.Height || got.BitDepth != want.BitDepth || got.Monochrome != want.Monochrome {
		return fmt.Sprintf("%d × %d samples of %d bits, monochrome %v; want %d × %d of %d bits, monochrome %v",
			got.Width, got.Height, got.BitDepth, got.Monochrome, want.Width, want.Height, want.BitDepth, want.Monochrome)
	}
	type plane struct {
		name             string
		g, w             []uint16
		gStride, wStride int
		width, height    int
	}
	planes := []plane{{"Y", got.Y, want.Y, got.YStride, want.YStride, got.Width, got.Height}}
	if !got.Monochrome {
		cw, ch := (got.Width+1)/2, (got.Height+1)/2
		planes = append(planes,
			plane{"Cb", got.Cb, want.Cb, got.CStride, want.CStride, cw, ch},
			plane{"Cr", got.Cr, want.Cr, got.CStride, want.CStride, cw, ch})
	}
	for _, p := range planes {
		for y := range p.height {
			for x := range p.width {
				if g, w := p.g[y*p.gStride+x], p.w[y*p.wStride+x]; g != w {
					return fmt.Sprintf("%s sample (%d, %d) is %d, want %d", p.name, x, y, g, w)
				}
			}
		}
	}
	return ""
}

// imageSamples returns the samples of m, an *image.YCbCr with 4:2:0
// subsampling or an *image.Gray with bounds at the origin, as the
// output of av1.Encode holds its reconstruction, as 8-bit planes.
func imageSamples(m image.Image) *ycbcr.Planes {
	b := m.Bounds()
	p := &ycbcr.Planes{Width: b.Dx(), Height: b.Dy(), BitDepth: 8, SubsamplingX: true, SubsamplingY: true}
	widen := func(s []uint8) []uint16 {
		d := make([]uint16, len(s))
		for i, v := range s {
			d[i] = uint16(v)
		}
		return d
	}
	switch m := m.(type) {
	case *image.Gray:
		p.Monochrome, p.Y, p.YStride = true, widen(m.Pix), m.Stride
	case *image.YCbCr:
		p.Y, p.Cb, p.Cr, p.YStride, p.CStride = widen(m.Y), widen(m.Cb), widen(m.Cr), m.YStride, m.CStride
	default:
		panic(fmt.Sprintf("imageSamples of %T", m))
	}
	return p
}

// TestAV1DecodeArgon decodes every stream of the sets of the Argon
// conformance suite that cover the decoding process, of the AV1 Main
// profile streams that scripts/install-argon-streams.sh installs, with
// av1.Decoder, and checks the MD5 of what it outputs, written as the
// suite's reference decoder writes it, against the stream's reference
// MD5: every stream must match. It logs how many of them use the inter
// prediction tools that argonUse counts.
func TestAV1DecodeArgon(t *testing.T) {
	testAV1DecodeArgon(t, argonMain)
}

// TestAV1DecodeArgonHigh is TestAV1DecodeArgon on the sets of the AV1
// High profile, of 8-bit and 10-bit 4:4:4 streams.
func TestAV1DecodeArgonHigh(t *testing.T) {
	testAV1DecodeArgon(t, argonHigh)
}

// TestAV1DecodeArgonProfessional is TestAV1DecodeArgon on the sets of
// the AV1 Professional profile, of 12-bit streams and 4:2:2 streams, and
// on the streams that change seq_profile.
func TestAV1DecodeArgonProfessional(t *testing.T) {
	testAV1DecodeArgon(t, argonProfessional)
}

// testAV1DecodeArgon decodes the streams of the sets of profile p that
// cover the decoding process, as TestAV1DecodeArgon describes.
func testAV1DecodeArgon(t *testing.T, p argonProfile) {
	dir := argonDir(t)
	streams, md5s := argonStreams(t, argonCoverage, p)
	var use argonUse
	t.Cleanup(func() { t.Log(use.String()) })
	for i, name := range streams {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			decodeArgonMD5(t, dir, name, md5s[i], &use)
		})
	}
}

// TestAV1DecodeArgonStress is TestAV1DecodeArgon on the streams of the
// stress set of the Main profile, which reach the limits of the levels
// from 5.0 to 6.3 with frames of up to 8192 × 4352 samples. The decoder
// of such a stream holds up to about 1.4 GB while it decodes a 4:2:0
// stream and 2.6 GB a 4:4:4 one, so no more than argonStressStreams of
// them decode at once, which leaves room on a CI runner of 16 GB.
//
// The streams take hours of processor time, so ARGON_STRESS_SHARD, set
// to i/n, decodes only the i-th of every n of them, counting from 1, for
// n jobs to share them; unset, it decodes all of them.
func TestAV1DecodeArgonStress(t *testing.T) {
	testAV1DecodeArgonStress(t, argonMain)
}

// TestAV1DecodeArgonStressHigh is TestAV1DecodeArgonStress on the stress
// set of the High profile.
func TestAV1DecodeArgonStressHigh(t *testing.T) {
	testAV1DecodeArgonStress(t, argonHigh)
}

// TestAV1DecodeArgonStressProfessional is TestAV1DecodeArgonStress on the
// stress set of the Professional profile.
func TestAV1DecodeArgonStressProfessional(t *testing.T) {
	testAV1DecodeArgonStress(t, argonProfessional)
}

// testAV1DecodeArgonStress decodes the streams of the stress set of
// profile p that ARGON_STRESS_SHARD selects, as TestAV1DecodeArgonStress
// describes.
func testAV1DecodeArgonStress(t *testing.T, p argonProfile) {
	dir := argonDir(t)
	streams, md5s := argonStreams(t, argonStress, p)
	shard, shards := 1, 1
	if v := os.Getenv("ARGON_STRESS_SHARD"); v != "" {
		if _, err := fmt.Sscanf(v, "%d/%d", &shard, &shards); err != nil || shards < 1 || shard < 1 || shard > shards {
			t.Fatalf("ARGON_STRESS_SHARD=%q is not i/n with 1 ≤ i ≤ n", v)
		}
	}
	sem := make(chan struct{}, argonStressStreams)
	var use argonUse
	t.Cleanup(func() { t.Log(use.String()) })
	for i, name := range streams {
		if i%shards != shard-1 {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			decodeArgonMD5(t, dir, name, md5s[i], &use)
		})
	}
}

// argonStressStreams is how many streams TestAV1DecodeArgonStress and
// its variants for the other profiles decode at once.
const argonStressStreams = 4

// decodeArgonMD5 decodes the stream name of the suite in dir, temporal
// unit by temporal unit, and checks the MD5 of the frames it outputs
// against the reference MD5 in the file md5Name, adding what it uses to
// use if it matches.
func decodeArgonMD5(t *testing.T, dir, name, md5Name string, use *argonUse) {
	t.Helper()
	ref, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(md5Name)))
	if err != nil {
		t.Fatal(err)
	}
	if !argonMD5.Match(ref) {
		t.Fatalf("%s: %q is not an MD5 as md5sum prints it", md5Name, ref)
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	units, err := argonTemporalUnits(name, data)
	if err != nil {
		t.Fatal(err)
	}
	var d av1.Decoder
	h := md5.New()
	frames := 0
	for n, tu := range units {
		out, err := d.Decode(tu)
		if err != nil {
			t.Fatalf("temporal unit %d of %d: %v", n, len(units), err)
		}
		for _, p := range out {
			hashRawVideo(h, p)
		}
		frames += len(out)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != string(ref[:32]) {
		t.Errorf("MD5 of the %d frames output %s, want %s", frames, got, ref[:32])
		return
	}
	use.add(d.Use())
}

// argonDecodeBytes returns the most that av1.Image.Decode allocates in
// one goroutine for each luma sample of a frame of the colour
// configuration cc whose sides are rounded up to multiples of 128, as its
// documentation states: 24 bytes for a monochrome or 4:2:0 frame, 32 for
// a 4:2:2 frame and 48 for a 4:4:4 frame. TestDecodeMemory in
// internal/av1 checks the first on frames that its encoder writes with
// every tool that keeps a copy of the frame, and TestAV1DecodeArgonMemory
// all three on the Argon streams.
func argonDecodeBytes(cc *av1.ColorConfig) uint64 {
	switch {
	case cc.MonoChrome || cc.SubsamplingX && cc.SubsamplingY:
		return 24
	case cc.SubsamplingX:
		return 32
	}
	return 48
}

// argonDecodeFixed is what av1.Image.Decode allocates besides, for
// tables and the buffers of a row or a column of superblocks.
const argonDecodeFixed = 512 << 10

// TestAV1DecodeArgonMemory checks argonDecodeBytes and argonDecodeFixed
// on the first temporal unit of each stream of the sets of the Argon
// conformance suite that cover the decoding process and that starts with
// a shown key frame, which av1.ParseImage parses as it parses the AV1
// data of an AVIF image item, of every profile: frames of 8, 10 and 12
// bits, of each subsampling, of up to 16640 samples across, and of the
// tools that keep a copy of the frame, superres, loop restoration, CDEF
// and film grain. The allocations of one decode are measured while
// nothing else runs, so the frames are decoded in turn, in one goroutine,
// as the bound counts them.
func TestAV1DecodeArgonMemory(t *testing.T) {
	dir := argonDir(t)
	streams, _ := argonStreams(t, argonCoverage, argonAll)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	formats := map[string]int{}
	for _, name := range streams {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		units, err := argonTemporalUnits(name, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m, err := av1.ParseImage(units[0])
		if err != nil {
			// The stream does not start with a shown key frame.
			continue
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = m.Decode()
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		cc := &m.Sequence.ColorConfig
		perSample := argonDecodeBytes(cc)
		formats[fmt.Sprintf("%d bytes", perSample)]++
		samples := uint64((m.Header.UpscaledWidth+127)&^127) * uint64((m.Header.FrameHeight+127)&^127)
		if n := after.TotalAlloc - before.TotalAlloc; n > perSample*samples+argonDecodeFixed {
			t.Errorf("%s: Decode allocated %d bytes for %d samples of the frame rounded up to superblocks, want at most %d per sample and %d more", name, n, samples, perSample, argonDecodeFixed)
		}
	}
	t.Logf("first frames by bound: %v", formats)
	if len(formats) != 3 {
		t.Errorf("first frames of %d bounds, want 3", len(formats))
	}
}

// argonUse counts the streams that match their MD5 and how many of them
// use compound prediction, COMPOUND_DISTANCE, skip mode, masked compound
// prediction, inter-intra prediction, OBMC, LOCALWARP, with LocalValid
// and without, and global motion that warps.
type argonUse struct {
	mu                                sync.Mutex
	matched                           int
	compound, distance, skipMode      int
	masked, interIntra, obmc          int
	localWarp, localInvalid, globalWp int
}

// add counts a stream that matches its MD5 and whose decoder used u.
func (a *argonUse) add(u av1.IntraToolUse) {
	compound, interIntra := 0, 0
	for _, c := range u.CompoundModes {
		compound += c
	}
	for _, c := range u.InterIntraModes {
		interIntra += c
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.matched++
	a.compound += b2i(compound > 0)
	a.distance += b2i(u.Distance > 0)
	a.skipMode += b2i(u.SkipMode > 0)
	a.masked += b2i(u.Wedge+u.DiffWtd > 0)
	a.interIntra += b2i(interIntra > 0)
	a.obmc += b2i(u.OBMC > 0)
	a.localWarp += b2i(u.LocalWarp > 0)
	a.localInvalid += b2i(u.LocalWarp > u.LocalValid)
	a.globalWp += b2i(u.GlobalWarp > 0)
}

func (a *argonUse) String() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return fmt.Sprintf("%d streams match their MD5, %d of them with compound prediction, %d with COMPOUND_DISTANCE, %d with skip mode, %d with masked compound prediction, %d with inter-intra prediction, %d with OBMC, %d with LOCALWARP, %d with LOCALWARP whose LocalValid is 0, and %d with global motion that warps",
		a.matched, a.compound, a.distance, a.skipMode, a.masked, a.interIntra, a.obmc, a.localWarp, a.localInvalid, a.globalWp)
}

// TestAV1DecodeArgonError decodes every stream of the error sets of the
// Argon conformance suite that scripts/install-argon-streams.sh
// installs, each crafted to break one requirement of bitstream
// conformance (Argon Streams AV1 user manual, Section 6.1.4), with
// av1.Decoder, temporal unit by temporal unit until one returns an
// error. The specification defines no output for such a stream, so no
// MD5 is checked: the decoder must return from each temporal unit
// without a panic, and an error it returns must be a FormatError or an
// UnsupportedError. It logs how many of the streams it rejects.
func TestAV1DecodeArgonError(t *testing.T) {
	dir := argonDir(t)
	streams, _ := argonStreams(t, argonError, argonAll)
	var (
		mu       sync.Mutex
		rejected int
	)
	t.Cleanup(func() {
		t.Logf("%d of the %d error streams rejected", rejected, len(streams))
	})
	for _, name := range streams {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				t.Fatal(err)
			}
			err = decodeArgonError(name, data)
			if err == nil {
				return
			}
			t.Log(err)
			var fe av1.FormatError
			var ue av1.UnsupportedError
			if !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Errorf("%v is neither a FormatError nor an UnsupportedError", err)
			}
			mu.Lock()
			rejected++
			mu.Unlock()
		})
	}
}

// decodeArgonError decodes the stream name of an error set of the suite,
// held in data, temporal unit by temporal unit, and returns the first
// error, of splitting it into temporal units or of decoding one.
func decodeArgonError(name string, data []byte) error {
	units, err := argonTemporalUnits(name, data)
	if err != nil {
		return err
	}
	var d av1.Decoder
	for n, tu := range units {
		if _, err := d.Decode(tu); err != nil {
			return fmt.Errorf("temporal unit %d of %d: %w", n, len(units), err)
		}
	}
	return nil
}

// argonTemporalUnits splits a stream of the suite, by its path, into its
// temporal units, each as OBUs in the low overhead bitstream format of
// Section 5.2 that av1.Decoder takes: before each temporal delimiter,
// and each OBU of a stream in the format of Annex B written again with
// obu_size. Annex B delimits temporal units by temporal_unit_size
// rather than by temporal delimiters, and some of the suite's streams
// hold more than one temporal delimiter in one of its temporal units,
// although Section B.3 allows only one, at the start; since
// temporal_delimiter_obu() does no more than set SeenFrameHeader to 0
// (Section 5.6),
// a temporal unit is split before each, as the low overhead format
// would split it.
func argonTemporalUnits(name string, data []byte) ([][]byte, error) {
	var units [][]byte
	if !argonAnnexB(name) {
		start := 0
		for off := 0; off < len(data); {
			o, n, err := av1.ReadOBU(data[off:])
			if err != nil {
				return nil, fmt.Errorf("OBU at %d: %w", off, err)
			}
			if o.Header.Type == av1.OBUTemporalDelimiter && off > start {
				units = append(units, data[start:off])
				start = off
			}
			off += n
		}
		return append(units, data[start:]), nil
	}
	for off := 0; off < len(data); {
		tu, n, err := annexBUnit(data[off:])
		if err != nil {
			return nil, fmt.Errorf("temporal unit at %d: %w", off, err)
		}
		off += n
		var unit []byte
		for len(tu) > 0 {
			fu, n, err := annexBUnit(tu)
			if err != nil {
				return nil, fmt.Errorf("frame unit in the temporal unit before %d: %w", off, err)
			}
			tu = tu[n:]
			for len(fu) > 0 {
				obu, n, err := annexBUnit(fu)
				if err != nil {
					return nil, fmt.Errorf("OBU in the temporal unit before %d: %w", off, err)
				}
				fu = fu[n:]
				o, _, err := av1.ReadOBU(obu)
				if err != nil {
					return nil, fmt.Errorf("OBU in the temporal unit before %d: %w", off, err)
				}
				if o.Header.Type == av1.OBUTemporalDelimiter && len(unit) > 0 {
					units = append(units, unit)
					unit = nil
				}
				unit = av1.AppendOBU(unit, o.Header, o.Payload)
			}
		}
		units = append(units, unit)
	}
	return units, nil
}

// hashRawVideo hashes the frame p as the suite's reference MD5s hash
// it, those of the frames that aomdec --all-layers --rawvideo writes: Y
// and, unless the frame is monochrome, Cb and Cr, each row by row, with
// a byte to a sample at 8 bits and two, least significant first, at 10.
func hashRawVideo(w hash.Hash, p *ycbcr.Planes) {
	plane := func(pix []uint16, stride, width, height int) {
		buf := make([]byte, 0, 2*width)
		for y := range height {
			buf = buf[:0]
			for _, v := range pix[y*stride:][:width] {
				if p.BitDepth == 8 {
					buf = append(buf, byte(v))
				} else {
					buf = binary.LittleEndian.AppendUint16(buf, v)
				}
			}
			w.Write(buf)
		}
	}
	plane(p.Y, p.YStride, p.Width, p.Height)
	if p.Monochrome {
		return
	}
	cw, ch := p.Width, p.Height
	if p.SubsamplingX {
		cw = (cw + 1) >> 1
	}
	if p.SubsamplingY {
		ch = (ch + 1) >> 1
	}
	plane(p.Cb, p.CStride, cw, ch)
	plane(p.Cr, p.CStride, cw, ch)
}

// av1InterOptions are the options of libaom, which avifenc passes it,
// that leave out of an image sequence compound prediction, which
// av1CompoundOptions keeps, with the frames that lag-in-frames lets
// libaom code before those it shows, which predict from later frames,
// and one-sided compound prediction, inter-intra prediction, which
// av1MaskedOptions keeps, OBMC, which av1OBMCOptions keeps, and warped
// and global motion, which av1WarpOptions keeps. They enable temporal
// motion vectors.
var av1InterOptions = []string{
	"-a", "auto-alt-ref=0", "-a", "enable-onesided-comp=0", "-a", "enable-ref-frame-mvs=1",
	"-a", "enable-obmc=0", "-a", "enable-warped-motion=0", "-a", "enable-global-motion=0",
	"-a", "enable-interintra-comp=0",
}

// avifdecFrames returns the planes that avifdec --index all writes as
// Y4M for each frame of the image sequence data.
func avifdecFrames(tb testing.TB, data []byte) []*ycbcr.Planes {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	avifdec.run(tb, dir, "--index", "all", "in.avif", "out.y4m")
	var frames []*ycbcr.Planes
	for i := 0; ; i++ {
		name := filepath.Join(dir, fmt.Sprintf("out-%010d.y4m", i))
		if _, err := os.Stat(name); err != nil {
			break
		}
		frames = append(frames, readY4MPlanes(tb, readFile(tb, name)))
	}
	return frames
}

// decodeAV1Sequence decodes the temporal units of an image sequence with
// av1.Decoder, and returns the frames it outputs and what they use of
// the tools that av1.IntraToolUse counts.
func decodeAV1Sequence(tb testing.TB, units [][]byte) ([]*ycbcr.Planes, av1.IntraToolUse) {
	tb.Helper()
	var d av1.Decoder
	var frames []*ycbcr.Planes
	for n, unit := range units {
		out, err := d.Decode(unit)
		if err != nil {
			tb.Fatalf("temporal unit %d of %d: %v", n, len(units), err)
		}
		frames = append(frames, out...)
	}
	return frames, d.Use()
}

// TestAV1DecodeInterAvifenc encodes image sequences of eight frames
// panned across a photograph of the corpus with avifenc (libaom), in
// 4:2:0 and monochrome at 8 and 10 bits, with av1InterOptions, decodes
// them with av1.Decoder and with avifdec (dav1d), and checks that every
// frame is the same. The frames must code inter blocks of NEARESTMV,
// NEARMV and NEWMV, and blocks whose motion vector candidates include
// one projected from the motion vectors of the reference frames.
func TestAV1DecodeInterAvifenc(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			src = c.Image
		}
	}
	if src == nil {
		t.Fatal("no photo-rgba in the corpus")
	}
	frames := panFrames(src, 8, 3, 2)
	var modes [4]int
	temporal := 0
	stillFrames := slices.Repeat(frames[:1], len(frames))
	for _, c := range []struct {
		name  string
		opts  []string
		still bool
	}{
		{"420", []string{"-y", "420"}, false},
		{"420-10-bit", []string{"-y", "420", "-d", "10"}, false},
		{"400", []string{"-y", "400"}, false},
		{"400-10-bit", []string{"-y", "400", "-d", "10"}, false},
		{"slow", []string{"-y", "420", "-s", "2", "-q", "70"}, false},
		{"tiles", []string{"-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}, false},
		{"aq1", []string{"-y", "420", "-a", "aq-mode=1"}, false},
		{"aq2", []string{"-y", "420", "-a", "aq-mode=2"}, false},
		{"aq3", []string{"-y", "420", "-a", "aq-mode=3"}, false},
		{"deltaq", []string{"-y", "420", "-a", "deltaq-mode=1", "-a", "aq-mode=1"}, false},
		{"error-resilient", []string{"-y", "420", "-a", "error-resilient=1"}, false},
		{"cdf-update", []string{"-y", "420", "-a", "cdf-update-mode=2"}, false},
		{"q20", []string{"-y", "420", "-q", "20"}, false},
		{"q90", []string{"-y", "420", "-q", "90"}, false},
		{"s0", []string{"-y", "420", "-s", "0"}, false},
		{"s1-10-bit", []string{"-y", "420", "-d", "10", "-s", "1"}, false},
		{"still", []string{"-y", "420"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := append(append([]string{"-q", "50", "-s", "6"}, c.opts...), av1InterOptions...)
			in := frames
			if c.still {
				in = stillFrames
			}
			data := avifencEncodeFrames(t, in, opts...)
			got, u := decodeAV1Sequence(t, av1Samples(t, data))
			want := avifdecFrames(t, data)
			if len(got) != len(want) {
				t.Fatalf("%d frames output, avifdec wrote %d", len(got), len(want))
			}
			for i := range got {
				if diff := compareSamples(got[i], want[i]); diff != "" {
					t.Errorf("frame %d: %s", i, diff)
				}
			}
			t.Logf("%d inter blocks, by mode %v, %d with dual filters, %d with temporal motion vectors", u.Inter, u.InterModes, u.DualFilter, u.Temporal)
			for i, n := range u.InterModes {
				modes[i] += n
			}
			temporal += u.Temporal
		})
	}
	// libaom codes no GLOBALMV without global motion, which
	// TestAV1DecodeVariedInterAvifdec reaches.
	for i, n := range modes {
		if n == 0 && 13+i != 15 {
			t.Errorf("no inter block of YMode %d", 13+i)
		}
	}
	if temporal == 0 {
		t.Error("no inter block with a motion vector from MotionFieldMvs")
	}
}

// av1CompoundOptions are the options of libaom, which avifenc passes it,
// that leave out of an image sequence inter-intra prediction and masked
// compound prediction, which av1MaskedOptions keeps, OBMC, which
// av1OBMCOptions keeps, and warped and global motion, which
// av1WarpOptions keeps, but keep the frames that lag-in-frames lets
// libaom code before those it shows, which predict from later frames,
// compound prediction from reference frames on both sides of a frame and
// on one side, its distance weights, and temporal motion vectors.
var av1CompoundOptions = []string{
	"-a", "enable-onesided-comp=1", "-a", "enable-dist-wtd-comp=1", "-a", "enable-masked-comp=0",
	"-a", "enable-ref-frame-mvs=1", "-a", "enable-obmc=0", "-a", "enable-warped-motion=0",
	"-a", "enable-global-motion=0", "-a", "enable-interintra-comp=0",
}

// TestAV1DecodeCompoundAvifenc decodes image sequences of frames panned
// across the photograph of the corpus, as avifenc (libaom) encodes them
// with av1CompoundOptions, in 4:2:0 and monochrome at 8 and 10 bits, at
// several speeds and qualities and in tiles, with av1.Decoder, and
// checks that every frame equals what avifdec --index all (dav1d)
// decodes. Across the sequences, compound blocks of every YMode but
// GLOBAL_GLOBALMV, which libaom codes only with global motion, blocks
// predicted with COMPOUND_DISTANCE, blocks whose two reference frames are
// on the same side of the frame, and blocks of skip mode must appear.
func TestAV1DecodeCompoundAvifenc(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			src = c.Image
		}
	}
	if src == nil {
		t.Fatal("no photo-rgba in the corpus")
	}
	frames := panFrames(src, 12, 3, 2)
	var (
		modes                              [8]int
		distance, unidirectional, skipMode int
	)
	for _, c := range []struct {
		name string
		opts []string
	}{
		{"420", []string{"-y", "420"}},
		{"420-10-bit", []string{"-y", "420", "-d", "10"}},
		{"400", []string{"-y", "400"}},
		{"400-10-bit", []string{"-y", "400", "-d", "10"}},
		{"slow", []string{"-y", "420", "-s", "2", "-q", "70"}},
		{"tiles", []string{"-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
		{"q20", []string{"-y", "420", "-q", "20"}},
		{"q90", []string{"-y", "420", "-q", "90"}},
		{"s0", []string{"-y", "420", "-s", "0"}},
		{"s1-10-bit", []string{"-y", "420", "-d", "10", "-s", "1"}},
		{"s0-400-10-bit", []string{"-y", "400", "-d", "10", "-s", "0", "-q", "70"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := append(append([]string{"-q", "50", "-s", "6"}, c.opts...), av1CompoundOptions...)
			data := avifencEncodeFrames(t, frames, opts...)
			got, u := decodeAV1Sequence(t, av1Samples(t, data))
			want := avifdecFrames(t, data)
			if len(got) != len(want) {
				t.Fatalf("%d frames output, avifdec wrote %d", len(got), len(want))
			}
			for i := range got {
				if diff := compareSamples(got[i], want[i]); diff != "" {
					t.Errorf("frame %d: %s", i, diff)
				}
			}
			t.Logf("%d inter blocks, compound by mode %v, %d with COMPOUND_DISTANCE, %d on one side, %d with skip mode",
				u.Inter, u.CompoundModes, u.Distance, u.Unidirectional, u.SkipMode)
			for i, n := range u.CompoundModes {
				modes[i] += n
			}
			distance += u.Distance
			unidirectional += u.Unidirectional
			skipMode += u.SkipMode
		})
	}
	for i, n := range modes {
		if n == 0 && 17+i != 23 {
			t.Errorf("no compound block of YMode %d", 17+i)
		}
	}
	for _, u := range []struct {
		name string
		n    int
	}{{"COMPOUND_DISTANCE", distance}, {"two reference frames on the same side", unidirectional}, {"skip mode", skipMode}} {
		if u.n == 0 {
			t.Errorf("no block used %s", u.name)
		}
	}
}

// av1MaskedOptions are av1CompoundOptions with masked compound
// prediction, with a wedge and by the difference of the two
// predictions, and inter-intra prediction, smooth and with a wedge.
var av1MaskedOptions = []string{
	"-a", "enable-onesided-comp=1", "-a", "enable-dist-wtd-comp=1", "-a", "enable-masked-comp=1",
	"-a", "enable-diff-wtd-comp=1", "-a", "enable-interinter-wedge=1",
	"-a", "enable-interintra-comp=1", "-a", "enable-smooth-interintra=1", "-a", "enable-interintra-wedge=1",
	"-a", "enable-ref-frame-mvs=1", "-a", "enable-obmc=0", "-a", "enable-warped-motion=0",
	"-a", "enable-global-motion=0",
}

// TestAV1DecodeMaskedCompoundAvifenc is TestAV1DecodeCompoundAvifenc with
// av1MaskedOptions: every frame of the image sequences that avifenc
// (libaom) encodes with masked compound prediction and inter-intra
// prediction must equal what avifdec --index all (dav1d) decodes, and
// across the sequences compound blocks of COMPOUND_WEDGE and
// COMPOUND_DIFFWTD, and blocks with inter-intra prediction of each
// interintra_mode, with a wedge among them, must appear.
func TestAV1DecodeMaskedCompoundAvifenc(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			src = c.Image
		}
	}
	if src == nil {
		t.Fatal("no photo-rgba in the corpus")
	}
	frames := panFrames(src, 12, 3, 2)
	var (
		wedge, diffWtd, wedgeInterIntra int
		interIntraModes                 [4]int
	)
	for _, c := range []struct {
		name string
		opts []string
	}{
		{"420", []string{"-y", "420"}},
		{"420-10-bit", []string{"-y", "420", "-d", "10"}},
		{"400", []string{"-y", "400"}},
		{"400-10-bit", []string{"-y", "400", "-d", "10"}},
		{"slow", []string{"-y", "420", "-s", "2", "-q", "70"}},
		{"tiles", []string{"-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
		{"q20", []string{"-y", "420", "-q", "20"}},
		{"q90", []string{"-y", "420", "-q", "90"}},
		{"s0", []string{"-y", "420", "-s", "0"}},
		{"s1-10-bit", []string{"-y", "420", "-d", "10", "-s", "1"}},
		{"s0-400-10-bit", []string{"-y", "400", "-d", "10", "-s", "0", "-q", "70"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := append(append([]string{"-q", "50", "-s", "6"}, c.opts...), av1MaskedOptions...)
			data := avifencEncodeFrames(t, frames, opts...)
			got, u := decodeAV1Sequence(t, av1Samples(t, data))
			want := avifdecFrames(t, data)
			if len(got) != len(want) {
				t.Fatalf("%d frames output, avifdec wrote %d", len(got), len(want))
			}
			for i := range got {
				if diff := compareSamples(got[i], want[i]); diff != "" {
					t.Errorf("frame %d: %s", i, diff)
				}
			}
			t.Logf("%d inter blocks, compound by mode %v, %d with COMPOUND_WEDGE, %d with COMPOUND_DIFFWTD, inter-intra by mode %v, %d with a wedge",
				u.Inter, u.CompoundModes, u.Wedge, u.DiffWtd, u.InterIntraModes, u.WedgeInterIntra)
			wedge += u.Wedge
			diffWtd += u.DiffWtd
			for i, n := range u.InterIntraModes {
				interIntraModes[i] += n
			}
			wedgeInterIntra += u.WedgeInterIntra
		})
	}
	for _, u := range []struct {
		name string
		n    int
	}{{"COMPOUND_WEDGE", wedge}, {"COMPOUND_DIFFWTD", diffWtd}, {"inter-intra prediction with a wedge", wedgeInterIntra}} {
		if u.n == 0 {
			t.Errorf("no block used %s", u.name)
		}
	}
	for i, n := range interIntraModes {
		if n == 0 {
			t.Errorf("no block with inter-intra prediction of interintra_mode %d", i)
		}
	}
}

// av1OBMCOptions are av1MaskedOptions with OBMC, which libaom chooses
// for blocks that predict from one reference frame at speed 3 and
// slower.
var av1OBMCOptions = []string{
	"-a", "enable-onesided-comp=1", "-a", "enable-dist-wtd-comp=1", "-a", "enable-masked-comp=1",
	"-a", "enable-diff-wtd-comp=1", "-a", "enable-interinter-wedge=1",
	"-a", "enable-interintra-comp=1", "-a", "enable-smooth-interintra=1", "-a", "enable-interintra-wedge=1",
	"-a", "enable-ref-frame-mvs=1", "-a", "enable-obmc=1", "-a", "enable-warped-motion=0",
	"-a", "enable-global-motion=0",
}

// TestAV1DecodeOBMCAvifenc is TestAV1DecodeMaskedCompoundAvifenc with
// av1OBMCOptions, at speed 3 rather than 6, since libaom tries OBMC only
// at speed 3 and slower: every frame of the image sequences that avifenc
// (libaom) encodes with OBMC must equal what avifdec --index all (dav1d)
// decodes, and blocks of motion_mode OBMC must appear in every sequence.
func TestAV1DecodeOBMCAvifenc(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			src = c.Image
		}
	}
	if src == nil {
		t.Fatal("no photo-rgba in the corpus")
	}
	frames := panFrames(src, 12, 3, 2)
	for _, c := range []struct {
		name string
		opts []string
	}{
		{"420", []string{"-y", "420"}},
		{"420-10-bit", []string{"-y", "420", "-d", "10"}},
		{"400", []string{"-y", "400"}},
		{"400-10-bit", []string{"-y", "400", "-d", "10"}},
		{"slow", []string{"-y", "420", "-s", "2", "-q", "70"}},
		{"tiles", []string{"-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
		{"q20", []string{"-y", "420", "-q", "20"}},
		{"q90", []string{"-y", "420", "-q", "90"}},
		{"s0", []string{"-y", "420", "-s", "0"}},
		{"s1-10-bit", []string{"-y", "420", "-d", "10", "-s", "1"}},
		{"s0-400-10-bit", []string{"-y", "400", "-d", "10", "-s", "0", "-q", "70"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := append(append([]string{"-q", "50", "-s", "3"}, c.opts...), av1OBMCOptions...)
			data := avifencEncodeFrames(t, frames, opts...)
			got, u := decodeAV1Sequence(t, av1Samples(t, data))
			want := avifdecFrames(t, data)
			if len(got) != len(want) {
				t.Fatalf("%d frames output, avifdec wrote %d", len(got), len(want))
			}
			for i := range got {
				if diff := compareSamples(got[i], want[i]); diff != "" {
					t.Errorf("frame %d: %s", i, diff)
				}
			}
			t.Logf("%d inter blocks, %d with OBMC", u.Inter, u.OBMC)
			if u.OBMC == 0 {
				t.Error("no block with OBMC")
			}
		})
	}
}

// av1WarpOptions are av1OBMCOptions with local warped motion and global
// motion: every inter prediction tool of libaom.
var av1WarpOptions = []string{
	"-a", "enable-onesided-comp=1", "-a", "enable-dist-wtd-comp=1", "-a", "enable-masked-comp=1",
	"-a", "enable-diff-wtd-comp=1", "-a", "enable-interinter-wedge=1",
	"-a", "enable-interintra-comp=1", "-a", "enable-smooth-interintra=1", "-a", "enable-interintra-wedge=1",
	"-a", "enable-ref-frame-mvs=1", "-a", "enable-obmc=1", "-a", "enable-warped-motion=1",
	"-a", "enable-global-motion=1",
}

// TestAV1DecodeWarpedMotionAvifenc is TestAV1DecodeOBMCAvifenc with
// av1WarpOptions, on frames panned across the photograph of the corpus
// and on frames that zoom into the larger photograph and turn, from
// which libaom finds global motion of rotation and zoom where it finds
// none in the smaller frames: every frame of the image sequences that
// avifenc (libaom) encodes with local warped motion and global motion
// must equal what avifdec --index all (dav1d) decodes, and across the
// sequences blocks of motion_mode LOCALWARP, blocks of GLOBALMV and
// GLOBAL_GLOBALMV, and blocks warped by global motion must appear.
func TestAV1DecodeWarpedMotionAvifenc(t *testing.T) {
	var photo, castle image.Image
	for _, c := range imagetest.Corpus() {
		switch c.Name {
		case "photo-rgba":
			photo = c.Image
		case "photo-nagoya-castle":
			castle = c.Image
		}
	}
	if photo == nil || castle == nil {
		t.Fatal("no photo-rgba or photo-nagoya-castle in the corpus")
	}
	var mu sync.Mutex
	var use av1.IntraToolUse
	t.Cleanup(func() {
		t.Logf("%d blocks of LOCALWARP, %d of them valid, %d of GLOBALMV, %d of GLOBAL_GLOBALMV, and %d warped by global motion",
			use.LocalWarp, use.LocalValid, use.InterModes[2], use.CompoundModes[6], use.GlobalWarp)
		if use.LocalValid == 0 || use.InterModes[2] == 0 || use.CompoundModes[6] == 0 || use.GlobalWarp == 0 {
			t.Error("want blocks of LOCALWARP that warp, of GLOBALMV and GLOBAL_GLOBALMV, and warped by global motion")
		}
	})
	pan, zoom := panFrames(photo, 12, 3, 2), zoomFrames(castle, 8)
	for _, c := range []struct {
		name   string
		frames []image.Image
		opts   []string
	}{
		{"420", pan, []string{"-y", "420"}},
		{"420-10-bit", pan, []string{"-y", "420", "-d", "10"}},
		{"400", pan, []string{"-y", "400"}},
		{"400-10-bit", pan, []string{"-y", "400", "-d", "10"}},
		{"tiles", pan, []string{"-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
		{"q20", pan, []string{"-y", "420", "-q", "20"}},
		{"q90", pan, []string{"-y", "420", "-q", "90"}},
		{"s0", pan, []string{"-y", "420", "-s", "0"}},
		{"zoom", zoom, []string{"-y", "420"}},
		{"zoom-10-bit", zoom, []string{"-y", "420", "-d", "10"}},
		{"zoom-400", zoom, []string{"-y", "400"}},
		{"zoom-400-10-bit", zoom, []string{"-y", "400", "-d", "10"}},
		{"zoom-s6", zoom, []string{"-y", "420", "-s", "6"}},
		{"zoom-q20", zoom, []string{"-y", "420", "-q", "20"}},
		{"zoom-tiles", zoom, []string{"-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			opts := append(append([]string{"-q", "50", "-s", "3"}, c.opts...), av1WarpOptions...)
			data := avifencEncodeFrames(t, c.frames, opts...)
			got, u := decodeAV1Sequence(t, av1Samples(t, data))
			want := avifdecFrames(t, data)
			if len(got) != len(want) {
				t.Fatalf("%d frames output, avifdec wrote %d", len(got), len(want))
			}
			for i := range got {
				if diff := compareSamples(got[i], want[i]); diff != "" {
					t.Errorf("frame %d: %s", i, diff)
				}
			}
			t.Logf("%d inter blocks, %d of LOCALWARP, %d of them valid, %d warped by global motion", u.Inter, u.LocalWarp, u.LocalValid, u.GlobalWarp)
			mu.Lock()
			use.LocalWarp += u.LocalWarp
			use.LocalValid += u.LocalValid
			use.InterModes[2] += u.InterModes[2]
			use.CompoundModes[6] += u.CompoundModes[6]
			use.GlobalWarp += u.GlobalWarp
			mu.Unlock()
		})
	}
}

// zoomFrames returns n frames of the middle of m, each zoomed in by 2%
// and turned by half a degree from the one before, scaled bilinearly to
// three quarters of the size of m in each direction, so that the motion
// from one frame to the next is a rotation and zoom rather than a
// translation.
func zoomFrames(m image.Image, n int) []image.Image {
	b := m.Bounds()
	w, h := b.Dx()*3/4, b.Dy()*3/4
	cx, cy := float64(b.Min.X)+float64(b.Dx())/2, float64(b.Min.Y)+float64(b.Dy())/2
	frames := make([]image.Image, n)
	for i := range frames {
		scale := math.Pow(1.02, float64(-i))
		angle := float64(i) * math.Pi / 360
		cos, sin := math.Cos(angle)*scale, math.Sin(angle)*scale
		// The transform from a sample of the frame to one of m, whose
		// inverse Transform takes.
		d2s := f64.Aff3{
			cos, -sin, cx - cos*float64(w)/2 + sin*float64(h)/2,
			sin, cos, cy - sin*float64(w)/2 - cos*float64(h)/2,
		}
		f := image.NewNRGBA(image.Rect(0, 0, w, h))
		xdraw.BiLinear.Transform(f, invertAff3(d2s), m, b, xdraw.Src, nil)
		frames[i] = f
	}
	return frames
}

// invertAff3 returns the inverse of the affine transform a.
func invertAff3(a f64.Aff3) f64.Aff3 {
	det := a[0]*a[4] - a[1]*a[3]
	return f64.Aff3{
		a[4] / det, -a[1] / det, (a[1]*a[5] - a[4]*a[2]) / det,
		-a[3] / det, a[0] / det, (a[3]*a[2] - a[0]*a[5]) / det,
	}
}

// av1SequenceAVIF returns an AVIF image sequence of one track, as
// avifdec reads one, whose samples are the temporal units units of a
// stream of the sequence header seq, of frames of width × height
// samples: 'ftyp', and 'moov' with the track's sample table, all its
// samples in one chunk of 'mdat', and an 'av01' sample entry with the
// 'av1C' of seq.
func av1SequenceAVIF(seq *av1.SequenceHeader, width, height int, units [][]byte) []byte {
	box := func(typ string, parts ...[]byte) []byte {
		n := 8
		for _, p := range parts {
			n += len(p)
		}
		b := binary.BigEndian.AppendUint32(nil, uint32(n))
		b = append(b, typ...)
		for _, p := range parts {
			b = append(b, p...)
		}
		return b
	}
	u32 := func(vs ...uint32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.BigEndian.AppendUint32(b, v)
		}
		return b
	}
	u16 := func(vs ...uint16) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.BigEndian.AppendUint16(b, v)
		}
		return b
	}
	// full is the version and flags of a full box.
	full := func(flags uint32) []byte { return u32(flags) }
	flag := func(v bool, bit uint) byte { return byte(b2i(v)) << bit }
	n := uint32(len(units))
	matrix := u32(0x00010000, 0, 0, 0, 0x00010000, 0, 0, 0, 0x40000000)
	cc := &seq.ColorConfig
	op := seq.OperatingPoints[0]
	av1C := box("av1C", []byte{
		0x81, seq.Profile<<5 | op.SeqLevelIdx,
		op.SeqTier<<7 | flag(cc.BitDepth > 8, 6) | flag(cc.BitDepth == 12, 5) | flag(cc.MonoChrome, 4) |
			flag(cc.SubsamplingX, 3) | flag(cc.SubsamplingY, 2) | cc.ChromaSamplePosition,
		0,
	})
	// VisualSampleEntry: reserved, data_reference_index, pre_defined and
	// reserved, width, height, resolutions, reserved, frame_count,
	// compressorname, depth and pre_defined.
	entry := slices.Concat(make([]byte, 6), u16(1, 0, 0), u32(0, 0, 0), u16(uint16(width), uint16(height)),
		u32(0x00480000, 0x00480000, 0), u16(1), make([]byte, 32), u16(0x0018, 0xffff))
	sizes := u32(0, n)
	for _, u := range units {
		sizes = append(sizes, u32(uint32(len(u)))...)
	}
	moov := func(offset uint32) []byte {
		stbl := box("stbl",
			box("stsd", full(0), u32(1), box("av01", entry, av1C)),
			box("stts", full(0), u32(1, n, 1)),
			box("stsc", full(0), u32(1, 1, n, 1)),
			box("stsz", full(0), sizes),
			box("stco", full(0), u32(1, offset)))
		dinf := box("dinf", box("dref", full(0), u32(1), box("url ", full(1))))
		minf := box("minf", box("vmhd", full(1), u16(0, 0, 0, 0)), dinf, stbl)
		mdia := box("mdia",
			box("mdhd", full(0), u32(0, 0, 1, n), u16(0x55c4, 0)),
			box("hdlr", full(0), u32(0), []byte("pict"), u32(0, 0, 0), []byte{0}), minf)
		tkhd := box("tkhd", full(3), u32(0, 0, 1, 0, n, 0, 0), u16(0, 0, 0, 0), matrix, u32(uint32(width)<<16, uint32(height)<<16))
		mvhd := box("mvhd", full(0), u32(0, 0, 1, n, 0x00010000), u16(0x0100, 0), u32(0, 0), matrix, make([]byte, 24), u32(2))
		return box("moov", mvhd, box("trak", tkhd, mdia))
	}
	ftyp := box("ftyp", []byte("avis"), u32(0), []byte("avismsf1iso8mif1miaf"))
	offset := uint32(len(ftyp) + len(moov(0)) + 8)
	return slices.Concat(ftyp, moov(offset), box("mdat", slices.Concat(units...)))
}

// TestAV1DecodeVariedInterAvifdec encodes eight frames panned across
// corpus images, by fewer samples across the smallest, with
// av1.EncodeVariedInter, in 4:2:0 and monochrome at
// 8 and 10 bits, whose inter frames choose their blocks, references,
// modes, motion vectors and interpolation filters at random through the
// headers that it lists, and decodes them with av1.Decoder and with
// avifdec (dav1d) from an AVIF image sequence. Every frame must equal
// the reconstruction that writing it leaves; this reaches GLOBALMV, dual
// interpolation filters, the frame's interpolation filters, every entry
// of the motion vector stack, the segmentation features of inter
// frames, segment ids predicted from the frame before, and lossless
// inter blocks, which libaom does not code, blocks with motion vector
// candidates projected from the motion vectors of the reference frames,
// compound blocks of every mode, pair of reference frames and
// compound_type, and of skip mode, blocks with inter-intra prediction of
// every interintra_mode, with a wedge and without, and blocks of OBMC,
// of LOCALWARP and warped by global motion of rotation and zoom and of
// affine type, which the sequences of other tests reach too.
func TestAV1DecodeVariedInterAvifdec(t *testing.T) {
	use, hdrs := decodeVariedInter(t, av1.EncodeVariedInter)
	t.Logf("%+v; %s", use, hdrs.String())
	checkVariedInterUse(t, &use)
	if use.Temporal == 0 {
		t.Error("no block with a motion vector from MotionFieldMvs")
	}
}

// TestAV1DecodeVariedLaterInterAvifdec is
// TestAV1DecodeVariedInterAvifdec with the frames of
// av1.EncodeVariedLaterInter, which codes a frame that is not shown, with
// an order hint after those of the next two frames shown, before each
// frame shown, so that the frames shown predict from reference frames that
// come after them, as any of their seven reference frames. Every frame
// must equal the reconstruction that writing it leaves; this reaches
// frames with use_ref_frame_mvs that project the motion vectors of a
// reference frame after them, from BWDREF_FRAME to ALTREF_FRAME, which
// libaom codes only with the compound prediction of its alternate
// reference frames.
func TestAV1DecodeVariedLaterInterAvifdec(t *testing.T) {
	use, hdrs := decodeVariedInter(t, av1.EncodeVariedLaterInter)
	t.Logf("%+v; %s", use, hdrs.String())
	checkVariedInterUse(t, &use)
	if use.Temporal == 0 {
		t.Error("no block with a motion vector from MotionFieldMvs")
	}
	if hdrs.refFrameMVsLater == 0 {
		t.Error("no frame with use_ref_frame_mvs and a reference frame after it from BWDREF_FRAME to ALTREF_FRAME")
	}
}

// TestAV1DecodeVariedScaledInterAvifdec is
// TestAV1DecodeVariedInterAvifdec with the frames of
// av1.EncodeVariedScaledInter, which codes a frame that is not shown, of
// a size of its own, before each frame shown, coded with superres among
// them, so that the frames predict from reference frames of other
// sizes. The frames shown are of the sequence's size, since libavif
// scales a frame of another size to the size of its track. Every frame
// must equal the reconstruction that writing it leaves; this reaches
// blocks that predict from a reference frame that is_scaled(),
// frame_size_with_refs(), frames smaller than the sequence's maximum,
// and inter frames that use superres, which avifenc cannot make libaom
// write: its resize-mode and superres-mode are settings of
// aom_codec_enc_cfg, which avifenc's -a option does not reach.
func TestAV1DecodeVariedScaledInterAvifdec(t *testing.T) {
	use, hdrs := decodeVariedInter(t, av1.EncodeVariedScaledInter)
	t.Logf("%+v; %s", use, hdrs.String())
	checkVariedInterUse(t, &use)
	for _, u := range []struct {
		name string
		n    int
	}{
		{"blocks predicted from a reference frame of another size", use.Scaled},
		{"frame_size_with_refs()", hdrs.sizeWithRefs},
		{"frames smaller than the sequence's maximum", hdrs.otherSize},
		{"inter frames coded with superres", hdrs.superres},
	} {
		if u.n == 0 {
			t.Errorf("no %s", u.name)
		}
	}
}

// decodeVariedInter is TestAV1DecodeVariedInterAvifdec with the frames
// that encode writes, av1.EncodeVariedInter or
// av1.EncodeVariedScaledInter: it returns what the frames that
// av1.Decoder decodes use of the tools of av1.IntraToolUse, and of the
// syntax of the frame headers that interHeaderUse counts.
func decodeVariedInter(t *testing.T, encode func([]image.Image, uint8, int, uint64) (*av1.SequenceHeader, [][]byte, []*ycbcr.Planes, error)) (av1.IntraToolUse, interHeaderUse) {
	var (
		use  av1.IntraToolUse
		hdrs interHeaderUse
	)
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo && c.Kind != imagetest.OddSize {
			continue
		}
		for _, mono := range []bool{false, true} {
			for _, bitDepth := range []int{8, 10} {
				for _, q := range []uint8{0, 60, 200} {
					seed := uint64(q) + uint64(bitDepth)
					name := fmt.Sprintf("%s/mono%v/%d-bit/q%d", c.Name, mono, bitDepth, q)
					t.Run(name, func(t *testing.T) {
						// Panned by 3 and 2 samples a frame, or less in an
						// image too small to keep a sample.
						b := c.Image.Bounds()
						pan := panFrames(c.Image, 8, min(3, (b.Dx()-1)/7), min(2, (b.Dy()-1)/7))
						frames := make([]image.Image, len(pan))
						for i, m := range pan {
							if mono {
								frames[i] = toGrayImage(m)
							} else {
								frames[i] = toYCbCr420(m)
							}
						}
						seq, units, want, err := encode(frames, q, bitDepth, seed)
						if err != nil {
							t.Fatalf("encode: %v", err)
						}
						got, u := decodeAV1Sequence(t, units)
						b = frames[0].Bounds()
						ref := avifdecFrames(t, av1SequenceAVIF(seq, b.Dx(), b.Dy(), units))
						if len(got) != len(want) || len(ref) != len(want) {
							t.Fatalf("av1.Decoder output %d frames and avifdec %d, want %d", len(got), len(ref), len(want))
						}
						for i := range want {
							if d := compareSamples(ref[i], want[i]); d != "" {
								t.Errorf("frame %d: avifdec against the reconstruction: %s", i, d)
							}
							if d := compareSamples(got[i], want[i]); d != "" {
								t.Errorf("frame %d: av1.Decoder against the reconstruction: %s", i, d)
							}
						}
						var p av1.HeaderParser
						for n, unit := range units {
							tu, err := p.Parse(unit)
							if err != nil {
								t.Fatalf("temporal unit %d of %d: %v", n, len(units), err)
							}
							for _, f := range tu.Frames {
								hdrs.add(tu.Sequence, f.Header)
							}
						}
						use.Inter += u.Inter
						for i, n := range u.InterModes {
							use.InterModes[i] += n
						}
						use.DualFilter += u.DualFilter
						use.SegPredicted += u.SegPredicted
						use.Scaled += u.Scaled
						use.Temporal += u.Temporal
						use.Palette += u.Palette
						use.CFL += u.CFL
						use.FilterIntra += u.FilterIntra
						use.TxfmSplit += u.TxfmSplit
						for i, n := range u.CompoundModes {
							use.CompoundModes[i] += n
						}
						use.Distance += u.Distance
						use.Unidirectional += u.Unidirectional
						use.SkipMode += u.SkipMode
						use.Wedge += u.Wedge
						use.DiffWtd += u.DiffWtd
						for i, n := range u.InterIntraModes {
							use.InterIntraModes[i] += n
						}
						use.WedgeInterIntra += u.WedgeInterIntra
						use.OBMC += u.OBMC
						use.MotionModeOBMC += u.MotionModeOBMC
						use.LocalWarp += u.LocalWarp
						use.LocalValid += u.LocalValid
						use.GlobalWarp += u.GlobalWarp
					})
				}
			}
		}
	}
	return use, hdrs
}

// checkVariedInterUse checks that the inter frames that
// decodeVariedInter decodes, whose use of the tools use sums, reach each
// of the tools that TestAV1DecodeVariedInterAvifdec lists.
func checkVariedInterUse(t *testing.T, use *av1.IntraToolUse) {
	t.Helper()
	for _, u := range []struct {
		name string
		n    int
	}{
		{"NEARESTMV", use.InterModes[0]}, {"NEARMV", use.InterModes[1]}, {"GLOBALMV", use.InterModes[2]}, {"NEWMV", use.InterModes[3]},
		{"dual filters", use.DualFilter}, {"seg_id_predicted", use.SegPredicted}, {"a palette", use.Palette},
		{"chroma from luma", use.CFL}, {"filter intra", use.FilterIntra}, {"txfm_split", use.TxfmSplit},
		{"COMPOUND_DISTANCE", use.Distance}, {"two reference frames on the same side", use.Unidirectional}, {"skip mode", use.SkipMode},
		{"COMPOUND_WEDGE", use.Wedge}, {"COMPOUND_DIFFWTD", use.DiffWtd}, {"inter-intra prediction with a wedge", use.WedgeInterIntra},
		{"OBMC", use.OBMC}, {"OBMC coded by motion_mode", use.MotionModeOBMC},
		{"LOCALWARP that warps", use.LocalValid}, {"a warp of global motion", use.GlobalWarp},
	} {
		if u.n == 0 {
			t.Errorf("no block used %s", u.name)
		}
	}
	for i, n := range use.CompoundModes {
		if n == 0 {
			t.Errorf("no compound block of YMode %d", 17+i)
		}
	}
	for i, n := range use.InterIntraModes {
		if n == 0 {
			t.Errorf("no block with inter-intra prediction of interintra_mode %d", i)
		}
	}
}
