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
	"encoding/binary"
	"fmt"
	"image"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// av1UnfilteredOpts are the libaom settings, passed through avifenc,
// that leave out of a frame what the tile syntax of internal/av1 does
// not decode or apply yet: the loop filter, CDEF and loop restoration.
var av1UnfilteredOpts = []string{
	"-a", "loopfilter-control=0", "-a", "enable-cdef=0", "-a", "enable-restoration=0",
}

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
				for _, yuv := range []string{"420", "400"} {
					for _, speed := range []string{"2", "4", "6"} {
						for _, q := range []string{"20", "80"} {
							name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q)
							t.Run(name, func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)...)
								got, u, err := decodeAV1Primary(t, data)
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
		for _, yuv := range []string{"420", "400"} {
			for _, speed := range []string{"7", "8"} {
				for _, q := range []string{"20", "80"} {
					name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q)
					t.Run(name, func(t *testing.T) {
						data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)...)
						got, u, err := decodeAV1Primary(t, data)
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
	m, _, u, err := decodeAV1Frame(tb, av1PrimaryItem(tb, data))
	return m, u, err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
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
// (dav1d) decodes, which must match exactly. The loop filter that delta
// lf and the segments adjust is off, and is not applied yet; the deltas
// are read all the same.
func TestAV1DecodeSegmentationAvifenc(t *testing.T) {
	for _, tc := range av1SegmentationCases {
		t.Run(tc.name, func(t *testing.T) {
			opts := append(append([]string{}, av1UnfilteredOpts...), tc.opts...)
			var decoded, coded int
			var uses av1.IntraToolUse
			for _, c := range imagetest.Corpus() {
				if c.Kind == imagetest.Alpha {
					continue
				}
				for _, yuv := range []string{"420", "400"} {
					for _, speed := range tc.speeds {
						for _, q := range []string{"20", "60", "80"} {
							name := fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q)
							t.Run(name, func(t *testing.T) {
								args := append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)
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
								if d := comparePlanes(got, avifdecDecodeY4M(t, data)); d != "" {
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
	dir := tb.TempDir()
	writeInputPNG(tb, dir, "in.png", m)
	args := append([]string{}, opts...)
	for range n {
		args = append(args, "in.png")
	}
	avifenc.run(tb, dir, append(args, "out.avif")...)
	return readFile(tb, filepath.Join(dir, "out.avif"))
}

// av1PrimaryItem returns the AV1 data of the primary image of the AVIF
// file data.
func av1PrimaryItem(tb testing.TB, data []byte) []byte {
	tb.Helper()
	f, err := heif.Read(bytes.NewReader(data), true)
	if err != nil {
		tb.Fatalf("heif.Read: %v", err)
	}
	return f.Primary.Data
}

// av1FirstSample returns the first sample of the one track of the AVIF
// image sequence data, as avifenc writes it: the sample size of 'stsz'
// and the chunk offset of 'stco', which internal/heif does not read.
func av1FirstSample(tb testing.TB, data []byte) []byte {
	tb.Helper()
	var size, off uint32
	var walk func(b []byte)
	walk = func(b []byte) {
		for len(b) >= 8 {
			n := binary.BigEndian.Uint32(b)
			if n < 8 || uint64(n) > uint64(len(b)) {
				tb.Fatalf("box of %d bytes in %d", n, len(b))
			}
			body := b[8:n]
			switch string(b[4:8]) {
			case "moov", "trak", "mdia", "minf", "stbl":
				walk(body)
			case "stsz":
				// version and flags, sample_size, sample_count, entry_size.
				if len(body) < 16 {
					tb.Fatal("short 'stsz'")
				}
				if size = binary.BigEndian.Uint32(body[4:]); size == 0 {
					size = binary.BigEndian.Uint32(body[12:])
				}
			case "stco":
				// version and flags, entry_count, chunk_offset.
				if len(body) < 12 {
					tb.Fatal("short 'stco'")
				}
				off = binary.BigEndian.Uint32(body[8:])
			}
			b = b[n:]
		}
	}
	walk(data)
	if size == 0 || uint64(off)+uint64(size) > uint64(len(data)) {
		tb.Fatalf("first sample of %d bytes at %d in %d", size, off, len(data))
	}
	return data[off : off+size]
}

// decodeAV1Frame decodes the one frame of the temporal unit data with
// av1.DecodeFrame, and returns its header too.
func decodeAV1Frame(tb testing.TB, data []byte) (image.Image, *av1.FrameHeader, av1.IntraToolUse, error) {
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
				for _, yuv := range []string{"420", "400"} {
					for _, speed := range []string{"2", "6", "8"} {
						for _, q := range []string{"10", "40", "70", "90"} {
							t.Run(fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q), func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)...)
								got, h, u, err := decodeAV1Frame(t, av1PrimaryItem(t, data))
								if err != nil {
									t.Fatalf("DecodeFrame: %v", err)
								}
								decoded++
								qmatrix += u.QMatrix
								if qp := h.Quantization; qp.UsingQMatrix {
									levels[[2]uint8{qp.QMY, qp.QMU}] = true
								}
								if d := comparePlanes(got, avifdecDecodeY4M(t, data)); d != "" {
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
						if d := comparePlanes(got, e.Reconstruction); d != "" {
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
				for _, yuv := range []string{"420", "400"} {
					for _, speed := range tc.speeds {
						for _, q := range []string{"20", "80"} {
							t.Run(fmt.Sprintf("%s/%s/s%s/q%s", c.Name, yuv, speed, q), func(t *testing.T) {
								data := avifencEncode(t, c.Image, append([]string{"-y", yuv, "-s", speed, "-q", q}, opts...)...)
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
								if d := comparePlanes(got, avifdecDecodeY4M(t, data)); d != "" {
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
							if d := comparePlanes(got, e.Reconstruction); d != "" {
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
