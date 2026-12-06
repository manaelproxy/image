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

package jxl

import (
	"bytes"
	"cmp"
	"errors"
	"image"
	"image/color"
	"io"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// FuzzParseHeaders checks that ParseHeaders returns an error rather than
// panicking, and that what it accepts is within the level and reads back
// the same after the test encoder writes it again. It starts from the
// test encoder's headers and from the codestreams of the fixtures, which
// cjxl wrote.
func FuzzParseHeaders(f *testing.F) {
	f.Add([]byte{0xff, 0x0a, 0b0001_0011, 0b0000_0111}, false)
	for _, h := range []*Headers{rich(), xyb(), gray()} {
		f.Add(encodeHeaders(h), false)
		f.Add(encodeHeaders(h), true)
	}
	codestreams, high := fixtureCodestreams(f)
	for i, cs := range codestreams {
		f.Add(cs, high[i])
	}
	f.Fuzz(func(t *testing.T, data []byte, high bool) {
		limits, level := level5, 5
		if high {
			limits, level = level10, 10
		}
		h, err := ParseHeaders(data, level)
		if err != nil {
			if h != nil {
				t.Fatal("headers returned with an error")
			}
			return
		}
		if h.Len < 3 || h.Len > len(data) {
			t.Fatalf("Len %d of %d bytes", h.Len, len(data))
		}
		w, ht := uint64(h.Size.Width), uint64(h.Size.Height)
		if w == 0 || ht == 0 || w > limits.maxDimension || ht > limits.maxDimension || w*ht > limits.maxPixels {
			t.Fatalf("size %v outside level %d", h.Size, level)
		}
		if uint32(len(h.Metadata.ExtraChannels)) > limits.maxExtraChannel {
			t.Fatalf("%d extra channels at level %d", len(h.Metadata.ExtraChannels), level)
		}
		again, err := ParseHeaders(encodeHeaders(h), level)
		if err != nil {
			t.Fatalf("written again: %v", err)
		}
		again.Len = h.Len
		if !reflect.DeepEqual(again, h) {
			t.Fatalf("written again:\n%+v\nwant\n%+v", again, h)
		}
	})
}

// FuzzParseFrame checks that ParseFrame returns an error rather than
// panicking on the frames that follow valid headers, and that what it
// accepts is consistent: as many sections as the frame has, one after
// another within the codestream, a frame within the level, and a header
// that reads back the same after the test encoder writes it again.
func FuzzParseFrame(f *testing.F) {
	f.Add(append(append([]byte{}, thumbnail...), 0b0000_0001, 5<<2, 0, 1, 2, 3, 4, 5), false)
	for _, s := range sequences(f) {
		f.Add(s.in, false)
		f.Add(s.in, true)
	}
	codestreams, high := fixtureCodestreams(f)
	for i, cs := range codestreams {
		f.Add(cs, high[i])
	}
	f.Fuzz(func(t *testing.T, data []byte, high bool) {
		limits, level := level5, 5
		if high {
			limits, level = level10, 10
		}
		h, err := ParseHeaders(data, level)
		if err != nil {
			return
		}
		offset := h.Len
		for range 16 {
			fr, err := ParseFrame(data, offset, h, level)
			if err != nil {
				if fr != nil {
					t.Fatal("frame returned with an error")
				}
				return
			}
			d := &fr.Dimensions
			w, ht := uint64(d.UpsampledWidth), uint64(d.UpsampledHeight)
			if w == 0 || ht == 0 || w > limits.maxDimension || ht > limits.maxDimension || w*ht > limits.maxPixels {
				t.Fatalf("frame of %d×%d at level %d", w, ht, level)
			}
			if n := tocEntries(d, fr.Header.Passes.NumPasses); uint64(len(fr.Sections)) != n {
				t.Fatalf("%d sections, want %d", len(fr.Sections), n)
			}
			// The sections follow one another in some order, which a
			// permutation sets. A section can be empty, and so start where
			// the next one does: ordering by End as well puts it first.
			sorted := slices.SortedFunc(slices.Values(fr.Sections), func(a, b Section) int {
				return cmp.Or(a.Start-b.Start, a.End-b.End)
			})
			at := sorted[0].Start
			if at <= offset {
				t.Fatalf("sections start at %d, the frame at %d", at, offset)
			}
			for _, s := range sorted {
				if s.Start != at || s.End < s.Start {
					t.Fatalf("section %v after %d", s, at)
				}
				at = s.End
			}
			if fr.End != at || fr.End > len(data) {
				t.Fatalf("End %d after sections ending at %d, of %d bytes", fr.End, at, len(data))
			}

			image := h.Size
			if fr.Preview {
				image = *h.Metadata.Preview
			}
			var w2 bitWriter
			w2.frameHeader(&fr.Header, &h.Metadata, image)
			r := newBitReader(w2.b)
			again := readFrameHeader(r, &h.Metadata, image, fr.Preview)
			if r.err != nil {
				t.Fatalf("written again: %v", r.err)
			}
			if !reflect.DeepEqual(again, fr.Header) {
				t.Fatalf("written again:\n%+v\nwant\n%+v", again, fr.Header)
			}
			if fr.Header.IsLast {
				return
			}
			offset = fr.End
		}
	})
}

// entropySeeds are streams that the test encoder writes: with ANS and
// with prefix codes, several clusters, and LZ77.
func entropySeeds() [][]byte {
	var seeds [][]byte
	ans := &testCode{
		logAlphaSize: 6,
		contextMap:   []uint8{0, 1, 0, 1},
		configs:      []hybridUint{{4, 2, 0}, {0, 0, 0}},
		counts:       [][]int32{{1000, 2000, 0, 1096}, {4000, 50, 46}},
	}
	lz := flatCode(4)
	lz.lz77 = lz77Params{enabled: true, minSymbol: 224, minLength: 3, length: hybridUint{splitExponent: 4}}
	lz.contextMap = make([]uint8, 5)
	for _, c := range []*testCode{ans, flatCode(1), flatCode(4), lz} {
		var w bitWriter
		w.entropyCode(c)
		var syms []testSymbol
		for i := range 40 {
			syms = append(syms, testSymbol{cluster: c.contextMap[i%len(c.contextMap)], value: uint32(i % 3)})
		}
		if c == ans {
			for i := range syms {
				syms[i].value = []uint32{0, 1, 3}[i%3]
				if syms[i].cluster == 1 {
					syms[i].value = uint32(i % 3)
				}
			}
		}
		if c.lz77.enabled {
			syms = append(syms, testSymbol{token: true, value: 224 + 5}, testSymbol{value: 3})
		}
		w.symbols(c, syms)
		seeds = append(seeds, w.b)
	}
	return seeds
}

// FuzzEntropyDecode checks that readEntropyCode and the symbol decoder
// return an error rather than panicking or allocating without bound, on
// streams of up to 64 contexts with or without special distances,
// decoding up to 2^12 symbols of each.
func FuzzEntropyDecode(f *testing.F) {
	for _, s := range entropySeeds() {
		f.Add(s, uint8(3), uint16(0))
		f.Add(s, uint8(0), uint16(256))
	}
	f.Fuzz(func(t *testing.T, data []byte, contexts uint8, multiplier uint16) {
		n := int(contexts)%64 + 1
		r := newBitReader(data)
		code := readEntropyCode(r, n, false)
		if (code == nil) != (r.err != nil) {
			t.Fatalf("code %v with error %v", code != nil, r.err)
		}
		if code == nil {
			return
		}
		if len(code.configs) == 0 || len(code.configs) > maxClusters {
			t.Fatalf("%d clusters", len(code.configs))
		}
		for _, c := range code.contextMap {
			if int(c) >= len(code.configs) {
				t.Fatalf("context map to cluster %d of %d", c, len(code.configs))
			}
		}
		d := newSymbolDecoder(r, code, uint32(multiplier))
		for i := 0; i < 1<<12 && r.err == nil; i++ {
			d.readUint(r, i%n)
		}
		d.checkFinalState(r)
		if len(d.window) > lz77WindowSize {
			t.Fatalf("window of %d symbols", len(d.window))
		}
	})
}

// FuzzUnpredictICC checks that unpredictICC returns an error rather than
// panicking, and that a profile it returns has the size its stream gives.
func FuzzUnpredictICC(f *testing.F) {
	f.Add(encodeICC(nil))
	f.Add(encodeICC(make([]byte, 50)))
	f.Add(encodeICC(make([]byte, 300)))
	f.Fuzz(func(t *testing.T, enc []byte) {
		out, err := unpredictICC(enc)
		if err != nil {
			if out != nil {
				t.Fatal("profile returned with an error")
			}
			return
		}
		s := iccStream{b: enc, end: len(enc)}
		if size, _ := s.varint(); uint64(len(out)) != size {
			t.Fatalf("profile of %d bytes, %d given", len(out), size)
		}
	})
}

// modularSeeds are Modular streams that the tests write, with the sizes
// of their channels: trees that split on the channel, the position and
// the properties of earlier channels, with each predictor.
func modularSeeds(tb testing.TB) (seeds [][]byte, sizes [][2]uint8) {
	add := func(nodes []testNode, res []residual, w, h uint8) {
		var b bitWriter
		b.modularStream(tb, nil, nodes, res, 0)
		seeds = append(seeds, b.b)
		sizes = append(sizes, [2]uint8{w, h})
	}
	for p := range uint32(numPredictors) {
		add([]testNode{split(3, 2), leaf(p), {property: -1, predictor: predictorWeighted, offset: -3, mulLog: 2}},
			residuals(1, slices.Repeat([]int32{1, -7, 30, 2, 9}, 12)...), 4, 5)
	}
	add([]testNode{split(0, 0), split(17, 3), leaf(predictorGradient), leaf(predictorSelect), leaf(predictorAvgAll)},
		append(residuals(2, 1, 5, 9, 2, 7, 3), residuals(0, 1, 5, 9, 2, 7, 3)...), 3, 2)
	return seeds, sizes
}

// transformSeeds are Modular streams with transforms that the tests
// write, for one channel of 9 × 7 or three of 8 × 6, 4 × 6 and 8 × 6 as
// FuzzDecodeModularStream gives them: squeezes, the default ones and
// one of a meta-channel, and palettes with the implicit colours and
// delta entries predicted by the self-correcting predictor. Each
// decodes.
func transformSeeds(tb testing.TB) (seeds [][]byte, n []uint8) {
	rng := rand.New(rand.NewPCG(9, 10))
	one := randomChannels(rng, 1, 9, 7, -20, 20)
	three := append(randomChannels(rng, 1, 8, 6, 0, 8), randomChannels(rng, 1, 4, 6, 0, 8)...)
	three = append(three, randomChannels(rng, 1, 8, 6, 0, 8)...)
	add := func(ts []transform, coded []Channel, chans uint8) {
		seeds = append(seeds, codedStream(tb, ts, coded))
		n = append(n, chans)
	}
	sq := []squeezeParams{{horizontal: true, inPlace: true, numC: 1}, {inPlace: true, numC: 2}}
	add([]transform{{id: transformSqueeze}}, forwardSqueeze(one, (&modularImage{chans: one}).defaultSqueezes()), 0)
	add([]transform{{id: transformSqueeze, squeezes: sq}}, forwardSqueeze(one, sq), 0)
	idx := make([]int32, 9*7)
	for i := range idx {
		idx[i] = rng.Int32N(300) - 150
	}
	pal := []int32{-3, 4, 50, 60}
	add([]transform{{id: transformPalette, numC: 1, nbColors: 2, nbDeltas: 2, predictor: predictorWeighted}},
		forwardPalette(one, 0, 1, pal, idx), 0)
	p3 := forwardPalette(three, 0, 1, pal, idx[:48])
	add([]transform{
		{id: transformPalette, numC: 1, nbColors: 4},
		{id: transformSqueeze, squeezes: []squeezeParams{{horizontal: true, inPlace: true, numC: 1}}},
	}, forwardSqueeze(p3, []squeezeParams{{horizontal: true, inPlace: true, numC: 1}}), 2)
	return seeds, n
}

// FuzzDecodeModularStream checks that decodeModular returns an error
// rather than panicking on a Modular stream of up to 3 channels of up to
// 32 × 32 samples, with transforms, which it then undoes, and that the
// channels it decodes have their samples.
func FuzzDecodeModularStream(f *testing.F) {
	seeds, sizes := modularSeeds(f)
	for i, s := range seeds {
		f.Add(s, sizes[i][0], sizes[i][1], uint8(1))
		f.Add(s, sizes[i][0], sizes[i][1], uint8(2))
	}
	tseeds, tn := transformSeeds(f)
	for i, s := range tseeds {
		w, h := uint8(9), uint8(7)
		if tn[i] != 0 {
			w, h = 8, 6
		}
		f.Add(s, w, h, tn[i])
	}
	f.Fuzz(func(t *testing.T, data []byte, w, h, n uint8) {
		chans := make([]Channel, int(n)%3+1)
		for i := range chans {
			chans[i].Width, chans[i].Height = int(w)%33, int(h)%33
			if i == 1 {
				chans[i].Width = (chans[i].Width + 1) / 2
			}
		}
		r := newBitReader(data)
		m := newModularImage(chans, 8)
		gh := decodeModular(r, m, 0, 128, nil, nil)
		if r.err != nil {
			return
		}
		if m.undoAll(r, gh.transforms, &gh.wp); r.err != nil {
			return
		}
		for i, c := range m.chans {
			if len(c.Pix) != c.Width*c.Height && c.Pix != nil {
				t.Fatalf("channel %d of %d×%d has %d samples", i, c.Width, c.Height, len(c.Pix))
			}
		}
	})
}

// FuzzDecodeModular checks that DecodeModular returns an error rather
// than panicking on the frames of a codestream, and that the channels it
// returns have the samples of their sizes. It starts from the
// codestreams of the fixtures, which cjxl wrote, the frames of several
// groups that the tests write, the frames in YCbCr of
// ycbcrCodestreams and the splines of splineSeeds, well formed and not.
// maxFuzzSamples bounds the samples of a frame that FuzzDecodeModular
// decodes. A frame within the limits of level 5 can take gigabytes, and
// an entropy code of one symbol codes each sample of every group in no
// bits, so that a few bytes would make the fuzzer allocate them.
const maxFuzzSamples = 1 << 20

func FuzzDecodeModular(f *testing.F) {
	codestreams, _ := fixtureCodestreams(f)
	for _, cs := range codestreams {
		f.Add(cs)
	}
	for _, g := range groupedFrames(f) {
		cs, _, _ := g.encode(f)
		f.Add(cs)
	}
	for _, cs := range ycbcrCodestreams(f) {
		f.Add(cs)
	}
	for _, cs := range splineSeeds(f) {
		f.Add(cs)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		h, err := ParseHeaders(data, 5)
		if err != nil {
			return
		}
		offset := h.Len
		for range 4 {
			fr, err := ParseFrame(data, offset, h, 5)
			if err != nil {
				return
			}
			d := &fr.Dimensions
			if uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight) > maxFuzzSamples {
				return
			}
			chans, err := DecodeModular(data, h, fr)
			if err == nil {
				if len(chans) == 0 {
					t.Fatal("no channels")
				}
				for i, c := range chans {
					if len(c.Pix) != c.Width*c.Height {
						t.Fatalf("channel %d of %d×%d has %d samples", i, c.Width, c.Height, len(c.Pix))
					}
				}
			}
			if fr.Header.IsLast {
				return
			}
			offset = fr.End
		}
	})
}

// FuzzDecodeVarDCT decodes the LF and then the HF of each VarDCT frame
// of a codestream, of up to 4 frames, and reconstructs its colour
// channels. The LF groups must tile the frame
// and their varblocks cover each block once, and the groups must hold
// the coefficients of these varblocks, with the lowest frequencies 0,
// and the extra channels of the image; the colour channels reconstructed
// from them must be of the size of the frame. It skips frames of more
// than maxFuzzSamples samples, as FuzzDecodeModular does.
func FuzzDecodeVarDCT(f *testing.F) {
	codestreams, _ := fixtureCodestreams(f)
	for _, cs := range codestreams {
		f.Add(cs)
	}
	for _, cs := range varDCTSeeds(f) {
		f.Add(cs)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		h, err := ParseHeaders(data, 5)
		if err != nil {
			return
		}
		offset := h.Len
		for range 4 {
			fr, err := ParseFrame(data, offset, h, 5)
			if err != nil {
				return
			}
			d := &fr.Dimensions
			if uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight) > maxFuzzSamples {
				return
			}
			if fr.Header.Encoding == VarDCT {
				lf, err := DecodeLF(data, h, fr)
				switch k := errorKind(err); k {
				case "nil":
					if err := checkLF(lf, fr); err != nil {
						t.Fatal(err)
					}
					hf, err := DecodeHF(data, h, fr, lf)
					switch k := errorKind(err); k {
					case "nil":
						if err := checkHF(hf, h, fr); err != nil {
							t.Fatal(err)
						}
						out, err := ReconstructColor(h, fr, lf, hf)
						switch k := errorKind(err); k {
						case "nil":
							if err := checkColor(out, fr); err != nil {
								t.Fatal(err)
							}
						case "format":
						default:
							t.Fatalf("ReconstructColor returned %v", err)
						}
					case "format", "eof":
					default:
						t.Fatalf("DecodeHF returned %v", err)
					}
				case "format", "unsupported", "eof":
				default:
					t.Fatalf("returned %v", err)
				}
			}
			if fr.Header.IsLast {
				return
			}
			offset = fr.End
		}
	})
}

// varDCTSeeds returns the codestreams of VarDCT frames that the tests
// write, of DCT8 varblocks, of several HF histograms, and of HF
// coefficients in two passes, as seeds of FuzzDecodeVarDCT and
// FuzzDecode.
func varDCTSeeds(f *testing.F) [][]byte {
	h, fh := varDCTHeaders(64, 64)
	frames := []*testVarDCT{
		{h: h, f: fh, quant: quantizer{globalScale: 1000, quantLF: 16}, groups: []testLFGroup{dct8Group(8, 8)}},
		histogramFrame(nil, nil),
		hfTestFrame(Passes{NumPasses: 2, Shift: []uint32{1, 0}}, &testHF{numHistograms: 1, passes: []testHFPass{
			{groups: []testHFGroup{{values: []uint32{2, p(5), 0, p(-2), 0, 1, p(1), 1, p(-3), 0, 0, 0, 1, 0, p(4), 0}}}},
			{orders: lehmerOrders(1, []uint32{0}, []uint32{2, 1, 0}, []uint32{0}), groups: []testHFGroup{{values: make([]uint32, 9)}}},
		}}),
	}
	var seeds [][]byte
	for _, v := range frames {
		cs, _, _ := v.encode(f)
		seeds = append(seeds, cs)
	}
	return seeds
}

// FuzzDecode decodes a codestream to its image, which must have a channel
// of samples of the size of the image for each channel it has, held as
// their bit depth says, and which DecodeFloat must decode to the same
// samples before Decode rounds them, as checkFloatImage checks, and, given the payloads of a 'jbrd', an 'Exif'
// and an 'xml ' box, reconstructs the JPEG file that it recompressed,
// which must return nil or a documented error. DecodeFrames must return
// the error of Decode, but for the UnsupportedError of an animation,
// which it decodes, and otherwise each frame that a FrameScan counts,
// each an image of the size of the image, the one frame of an image that
// Decode decodes being its image. It starts from the
// fixtures, lossless and lossy, the Modular and VarDCT frames that the
// tests write, the codestreams of several frames of layerSeeds and
// animationSeeds, the spot colour channels of spotSeeds, the patches of
// patchSeeds, the splines of splineSeeds, the frames in YCbCr of ycbcrCodestreams, and the files that RecompressJPEG writes
// of the JPEG files of the tests and that cjxl recompressed jpeg-cfl.jpg
// to. It skips images and frames of
// more than maxFuzzSamples samples, as FuzzDecodeModular does, and
// codestreams whose frames count more pixels than that in FramePixels.
func FuzzDecode(f *testing.F) {
	codestreams, _ := fixtureCodestreams(f)
	for _, cs := range codestreams {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, g := range groupedFrames(f) {
		cs, _, _ := g.encode(f)
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range varDCTSeeds(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range layerSeeds(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range animationSeeds(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range spotSeeds(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range patchSeeds(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range splineSeeds(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	for _, cs := range ycbcrCodestreams(f) {
		f.Add(cs, []byte(nil), []byte(nil), []byte(nil))
	}
	recompressed := [][]byte{readFixture(f, "jpeg-cfl.jxl")}
	for _, j := range testJPEGs(f, 64*64) {
		parsed, err := jpegdata.Decode(j.data, testMaxJPEGBlocks)
		if err != nil {
			f.Fatal(err)
		}
		var buf bytes.Buffer
		if err := RecompressJPEG(&buf, parsed); err == nil {
			recompressed = append(recompressed, buf.Bytes())
		}
	}
	for _, b := range recompressed {
		z, err := jxlcontainer.NewReader(bytes.NewReader(b), true)
		if err != nil {
			f.Fatal(err)
		}
		cs, err := io.ReadAll(z)
		if err != nil {
			f.Fatal(err)
		}
		var payloads [3][]byte
		for _, box := range z.Boxes() {
			switch box.Type {
			case jxlcontainer.TypeJPEGReconstruction:
				payloads[0] = box.Data
			case jxlcontainer.TypeExif:
				payloads[1] = box.Data
			case jxlcontainer.TypeXML:
				payloads[2] = box.Data
			}
		}
		f.Add(cs, payloads[0], payloads[1], payloads[2])
	}
	f.Fuzz(func(t *testing.T, data, jbrd, exif, xmp []byte) {
		h, err := ParseHeaders(data, 5)
		if err != nil || uint64(h.Size.Width)*uint64(h.Size.Height) > maxFuzzSamples {
			return
		}
		// Every frame is decoded, each at the larger of its size and the
		// image's, which FramePixels counts.
		s := NewFrameScan(h)
		for offset := h.Len; ; {
			fr, err := ParseFrame(data, offset, h, 5)
			if err != nil {
				break
			}
			d := &fr.Dimensions
			if uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight) > maxFuzzSamples {
				return
			}
			done, err := s.Next(fr)
			if err != nil || done {
				break
			}
			if s.FramePixels() > maxFuzzSamples {
				return
			}
			offset = fr.End
		}
		if s.FramePixels() > maxFuzzSamples {
			return
		}
		if jbrd != nil {
			boxes := []jxlcontainer.Box{
				{Type: jxlcontainer.TypeJPEGReconstruction, Data: jbrd},
				{Type: jxlcontainer.TypeExif, Data: exif},
				{Type: jxlcontainer.TypeXML, Data: xmp},
			}
			if err := ReconstructJPEG(io.Discard, data, 5, boxes); err != nil {
				if k := errorKind(err); k != "format" && k != "unsupported" && k != "eof" {
					t.Fatalf("ReconstructJPEG returned %v", err)
				}
			}
		}
		img, err := Decode(data, h, 5)
		fimg, ferr := DecodeFloat(data, h, 5)
		if ferr != err {
			t.Fatalf("DecodeFloat returned %v, Decode %v", ferr, err)
		}
		var frames []*Image
		aerr := DecodeFrames(data, h, 5, func(m *Image, _ uint32) error {
			checkImage(t, m, h)
			frames = append(frames, m)
			return nil
		})
		switch {
		case err == UnsupportedError("animation of more than one frame"):
			if aerr == nil && len(frames) != s.Frames() {
				t.Fatalf("DecodeFrames returned %d frames, FrameScan counts %d", len(frames), s.Frames())
			}
		case aerr != err:
			t.Fatalf("DecodeFrames returned %v, Decode %v", aerr, err)
		case err == nil && (len(frames) != 1 || !reflect.DeepEqual(frames[0], img)):
			t.Fatalf("DecodeFrames returned %d frames, unlike the image of Decode", len(frames))
		}
		if err != nil {
			if k := errorKind(err); k != "format" && k != "unsupported" && k != "eof" {
				t.Fatalf("returned %v", err)
			}
			return
		}
		checkImage(t, img, h)
		checkFloatImage(t, img, fimg, h)
	})
}

func FuzzEncodeModular(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(0), uint8(0), uint8(7), uint8(0), uint8(0), uint8(0))
	f.Add([]byte{0, 255, 3, 7, 128, 64}, uint8(16), uint8(12), uint8(1), uint8(7), uint8(0), uint8(3), uint8(0))
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}, uint8(39), uint8(2), uint8(0b11111), uint8(15), uint8(5), uint8(14), uint8(0))
	f.Add([]byte{9, 9, 9, 0, 0, 0, 255}, uint8(5), uint8(30), uint8(0b01010), uint8(0), uint8(2), uint8(7), uint8(0))
	f.Add([]byte{3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5}, uint8(30), uint8(20), uint8(0b00010), uint8(7), uint8(9), uint8(2), uint8(0))
	f.Add([]byte{7, 0, 200, 13, 99, 42, 1}, uint8(3), uint8(17), uint8(0b11110), uint8(7), uint8(0), uint8(5), uint8(3))
	f.Add([]byte{5, 4, 3, 2, 1, 0}, uint8(9), uint8(2), uint8(0b00100), uint8(11), uint8(4), uint8(0), uint8(6))
	f.Fuzz(func(t *testing.T, data []byte, w, h, layout, bits, colors, rct, groups uint8) {
		width, height := uint32(w)%40+1, uint32(h)%40+1
		opts := encodeOptions{groupShift: -1}
		if groups&3 != 0 {
			if raceEnabled && groups&3 == 3 {
				// Under the race detector, an image of several groups
				// across and down, which takes several times as long
				// as one of several groups either way, spans them only
				// across.
				groups &^= 2
			}
			width += 128 * uint32(groups&1)
			height += 128 * uint32(groups>>1&1)
			opts = encodeOptions{groupShift: 0, preferGlobal: groups&4 != 0}
		}
		depth := uint32(bits)%maxEncodedBits + 1
		color := srgb
		numColor := 3
		if layout&1 != 0 {
			color, numColor = graySRGB, 1
		}
		var extra []ExtraChannelInfo
		for range layout >> 1 & 3 {
			e := defaultExtraChannelInfo
			e.BitDepth.BitsPerSample = depth
			e.DimShift = uint32(layout>>3) & 3
			extra = append(extra, e)
		}
		hd := encodeHeadersOf(width, height, color, depth, extra...)
		top := int32(1)<<depth - 1
		chans := make([]Channel, numColor+len(extra))
		k := 0
		for i := range chans {
			shift := uint32(0)
			if i >= numColor {
				shift = extra[i-numColor].DimShift
			}
			c := Channel{Width: int(divCeil(uint64(width), 1<<shift)), Height: int(divCeil(uint64(height), 1<<shift))}
			c.Pix = make([]int32, c.Width*c.Height)
			for j := range c.Pix {
				if len(data) != 0 {
					// Two bytes for each sample, so that a 16-bit
					// sample can take any value.
					v := (int32(data[k%len(data)]) | int32(data[(k+1)%len(data)])<<8) & top
					if colors != 0 {
						// One of colors values spread over the range.
						v = v % int32(colors) * (top / int32(colors))
					}
					c.Pix[j] = v
					k += 2
				}
			}
			chans[i] = c
		}
		out, level, err := encodeModular(hd, chans, opts)
		if err != nil {
			t.Fatal(err)
		}
		_, got := decodeEncoded(t, out, level)
		checkEncoded(t, got, chans)

		shapes, err := frameChannels(hd, hd.Size, chans)
		if err != nil {
			t.Fatal(err)
		}
		base := &transformed{bits: depth, chans: shapes, index: make([]bool, len(shapes))}
		tried := []*transformed{base.withColorPalette()}
		p := base
		if numColor == 3 {
			p = base.withRCT(rctTypes[int(rct)%len(rctTypes)])
			tried = append(tried, p)
		}
		for j := range shapes {
			if next := p.withChannelPalette(j + p.nbMeta); next != nil {
				p = next
				tried = append(tried, p)
			}
		}
		for _, p := range tried {
			if p == nil {
				continue
			}
			tree := fixedTrees(channelRoles(p.chans, p.index), p.bits)[int(rct)%2]
			got, err := decodeTransformed(p.write(tree).b, shapes, int(depth), ungrouped)
			if err != nil {
				t.Fatalf("transforms %+v: %v", p.ts, err)
			}
			checkEncoded(t, got, chans)
		}
	})
}

// FuzzEncodeImage checks that EncodeImage encodes any image of up to 40 ×
// 40 pixels of one of the types of the image package that kind selects,
// with bounds that start at x0, y0 and samples from data, and that Decode
// decodes the file it writes to the samples that it documents: greyscale
// exactly when every pixel is grey, alpha exactly when a pixel is not
// opaque, associated with the colour exactly when the type multiplies the
// colour by it, and 16 bits exactly when a sample needs them. With bit 3
// of kind set, the image is 128 pixels wider and is encoded in groups of
// 128 × 128, so that it spans several.
func FuzzEncodeImage(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(0), uint8(0), int8(0), int8(0))
	f.Add([]byte{0, 255, 3, 7, 128, 64}, uint8(1), uint8(16), uint8(12), int8(-3), int8(5))
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}, uint8(2), uint8(39), uint8(2), int8(0), int8(-1))
	f.Add([]byte{9, 9, 9, 0, 0, 0, 255}, uint8(3), uint8(5), uint8(30), int8(7), int8(7))
	f.Add([]byte{3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5}, uint8(4), uint8(30), uint8(20), int8(1), int8(2))
	f.Add([]byte{7, 0, 200, 13, 99, 42, 1}, uint8(5), uint8(3), uint8(17), int8(-128), int8(127))
	f.Add([]byte{5, 4, 3, 2, 1, 0}, uint8(6), uint8(9), uint8(2), int8(0), int8(0))
	f.Add([]byte{255, 255, 0, 0}, uint8(7), uint8(20), uint8(20), int8(3), int8(0))
	f.Add([]byte{1, 1, 1, 255, 2, 2, 2, 255}, uint8(8), uint8(7), uint8(1), int8(0), int8(1))
	f.Add([]byte{17, 34, 51, 68}, uint8(10), uint8(4), uint8(4), int8(-9), int8(4))
	f.Fuzz(func(t *testing.T, data []byte, kind, w, h uint8, x0, y0 int8) {
		width, height := int(w)%40+1, int(h)%40+1
		var opts *ModularOptions
		if kind&8 != 0 {
			width += 128
			opts = &ModularOptions{GroupDim: 128}
		}
		m := fuzzImage(data, kind, image.Rect(int(x0), int(y0), int(x0)+width, int(y0)+height))
		straight := straightAlpha(m.ColorModel())
		want := wantImage(m, straight)
		gray, alpha, deep := true, false, false
		for i := range want[0] {
			gray = gray && want[0][i] == want[1][i] && want[1][i] == want[2][i]
			alpha = alpha || want[3][i] != 0xffff
			for _, s := range want {
				deep = deep || s[i]%257 != 0
			}
		}
		bits, level := uint32(8), 5
		if deep {
			bits, level = 16, 10
		}
		e := encodeImage(t, m, opts)
		e.check(t, want, width, height, gray, alpha, alpha && !straight, bits, level)
	})
}

// fuzzImage returns an image of bounds r whose type kind & 7 chooses:
// *image.Gray, *image.Gray16, *image.NRGBA, *image.RGBA, *image.NRGBA64,
// *image.RGBA64, *image.Paletted of a palette of colours of each kind,
// from the end of data, or *image.NYCbCrA, which is moved to a
// non-negative origin; its samples repeat data.
func fuzzImage(data []byte, kind uint8, r image.Rectangle) image.Image {
	var m image.Image
	var pix []byte
	var planes [][]byte
	switch kind & 7 {
	case 0:
		g := image.NewGray(r)
		m, pix = g, g.Pix
	case 1:
		g := image.NewGray16(r)
		m, pix = g, g.Pix
	case 2:
		n := image.NewNRGBA(r)
		m, pix = n, n.Pix
	case 3:
		n := image.NewRGBA(r)
		m, pix = n, n.Pix
	case 4:
		n := image.NewNRGBA64(r)
		m, pix = n, n.Pix
	case 5:
		n := image.NewRGBA64(r)
		m, pix = n, n.Pix
	case 6:
		// A palette of colours of each kind, from the end of data.
		pal := make(color.Palette, 6)
		p := image.NewPaletted(r, pal)
		var k [24]byte
		for i := range k {
			if len(data) != 0 {
				k[i] = data[len(data)-1-i%len(data)]
			}
		}
		pal[0] = color.NRGBA{k[0], k[1], k[2], k[3]}
		pal[1] = color.RGBA{min(k[4], k[7]), min(k[5], k[7]), min(k[6], k[7]), k[7]}
		pal[2] = color.NRGBA64{uint16(k[8])<<8 | uint16(k[9]), uint16(k[10]), uint16(k[11]) << 8, uint16(k[12]) * 257}
		pal[3] = color.Gray{k[13]}
		pal[4] = color.NYCbCrA{YCbCr: color.YCbCr{Y: k[14], Cb: k[15], Cr: k[16]}, A: k[17]}
		pal[5] = color.Alpha16{uint16(k[18])<<8 | uint16(k[19])}
		m, pix = p, p.Pix
	case 7:
		// image.NewNYCbCrA halves coordinates by truncating division,
		// which makes the chroma planes too small for an odd negative
		// origin, and At then panics, so the image is moved to a
		// non-negative one.
		r = r.Sub(image.Pt(min(r.Min.X, 0), min(r.Min.Y, 0)))
		n := image.NewNYCbCrA(r, image.YCbCrSubsampleRatio420)
		m, planes = n, [][]byte{n.Y, n.Cb, n.Cr, n.A}
	}
	if pix != nil {
		planes = [][]byte{pix}
	}
	if len(data) != 0 {
		k := 0
		for _, p := range planes {
			for i := range p {
				p[i] = data[k%len(data)]
				k++
			}
		}
	}
	if p, ok := m.(*image.Paletted); ok {
		for i := range p.Pix {
			p.Pix[i] %= uint8(len(p.Palette))
		}
	}
	return m
}

// FuzzEncodeLossyImage checks that EncodeLossyImage encodes an image of
// any type that fuzzImage makes, of any samples, quality and bounds, and
// of several groups when kind asks for it, as a file that Decode decodes
// to an image of the size, colour space, bit depth and level that it
// documents, whose alpha is that of the image exactly.
func FuzzEncodeLossyImage(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(0), uint8(0), int8(0), int8(0), uint8(75))
	f.Add([]byte{0, 255, 3, 7, 128, 64}, uint8(1), uint8(16), uint8(12), int8(-3), int8(5), uint8(1))
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}, uint8(2), uint8(39), uint8(2), int8(0), int8(-1), uint8(100))
	f.Add([]byte{9, 9, 9, 0, 0, 0, 255}, uint8(3), uint8(5), uint8(30), int8(7), int8(7), uint8(50))
	f.Add([]byte{3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5}, uint8(4), uint8(30), uint8(20), int8(1), int8(2), uint8(200))
	f.Add([]byte{7, 0, 200, 13, 99, 42, 1}, uint8(5), uint8(3), uint8(17), int8(-128), int8(127), uint8(90))
	f.Add([]byte{5, 4, 3, 2, 1, 0}, uint8(6), uint8(9), uint8(2), int8(0), int8(0), uint8(10))
	f.Add([]byte{255, 255, 0, 0}, uint8(7), uint8(20), uint8(20), int8(3), int8(0), uint8(30))
	f.Add([]byte{1, 1, 1, 255, 2, 2, 2, 255}, uint8(10), uint8(7), uint8(1), int8(0), int8(1), uint8(95))
	f.Fuzz(func(t *testing.T, data []byte, kind, w, h uint8, x0, y0 int8, quality uint8) {
		width, height := int(w)%40+1, int(h)%40+1
		if kind&8 != 0 {
			width += 256
		}
		m := fuzzImage(data, kind, image.Rect(int(x0), int(y0), int(x0)+width, int(y0)+height))
		straight := straightAlpha(m.ColorModel())
		want := wantImage(m, straight)
		gray, alpha, deep := true, false, false
		for i := range want[0] {
			gray = gray && want[0][i] == want[1][i] && want[1][i] == want[2][i]
			alpha = alpha || want[3][i] != 0xffff
			for _, s := range want {
				deep = deep || s[i]%257 != 0
			}
		}
		bits, level := uint32(8), 5
		if deep {
			bits = 16
			if alpha {
				level = 10
			}
		}
		e := encodeLossy(t, m, &LossyOptions{Quality: int(quality) - 20})
		e.checkLossy(t, want, width, height, gray, alpha, alpha && !straight, bits, level)
	})
}

// FuzzEncodeAnimationCodestream checks that EncodeAnimationCodestream
// encodes an animation of one to three frames of up to 24 × 24 pixels,
// each of the type of the image package that a byte of kinds selects, as
// fuzzImage makes it from data rotated by the index of the frame, and of
// bounds moved by it, losslessly or lossily, and that DecodeFrames
// decodes the codestream it returns to one frame of each, of its
// duration, in the colour form that it documents: greyscale exactly when
// every pixel of every frame is grey, alpha exactly when a pixel of a
// frame is not opaque, associated with the colour exactly when no frame
// has straight colour, and 16 bits exactly when a sample of a frame
// needs them. Each frame codes the region that wantRegion gives, the
// whole image for the first, which it replaces on the canvas that the
// frame before leaves. The samples of a lossless frame decode exactly,
// and of a lossy one the alpha, and the samples outside its region as
// those of the frame before.
func FuzzEncodeAnimationCodestream(f *testing.F) {
	f.Add([]byte{}, []byte{}, uint8(0), uint8(0), false)
	f.Add([]byte{0, 255, 3, 7, 128, 64}, []byte{0, 2}, uint8(16), uint8(12), true)
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}, []byte{3, 2, 3}, uint8(23), uint8(2), false)
	f.Add([]byte{9, 9, 9, 0, 0, 0, 255}, []byte{3, 3}, uint8(5), uint8(20), true)
	f.Add([]byte{3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5}, []byte{4, 1, 6}, uint8(20), uint8(20), true)
	f.Add([]byte{7, 0, 200, 13, 99, 42, 1}, []byte{5, 7}, uint8(3), uint8(17), false)
	// Frames of a single repeated byte, which change nothing.
	f.Add([]byte{77}, []byte{2, 2, 2}, uint8(9), uint8(6), false)
	f.Add([]byte{77}, []byte{3, 3}, uint8(9), uint8(6), true)
	f.Fuzz(func(t *testing.T, data, kinds []byte, w, h uint8, lossless bool) {
		width, height := int(w)%24+1, int(h)%24+1
		n := min(max(len(kinds), 1), 3)
		frames := make([]image.Image, n)
		durations := make([]uint32, n)
		straight := false
		for i := range frames {
			var kind uint8
			if i < len(kinds) {
				kind = kinds[i]
			}
			d := data
			if len(d) != 0 {
				d = append(slices.Clone(d[i%len(d):]), d[:i%len(d)]...)
			}
			frames[i] = fuzzImage(d, kind, image.Rect(i, -i, i+width, height-i))
			durations[i] = uint32(i*7 + 1)
			straight = straight || straightAlpha(frames[i].ColorModel())
		}
		wants := make([][4][]uint16, n)
		gray, alpha, deep := true, false, false
		for i, m := range frames {
			wants[i] = wantImage(m, straight)
			want := &wants[i]
			for j := range want[0] {
				gray = gray && want[0][j] == want[1][j] && want[1][j] == want[2][j]
				alpha = alpha || want[3][j] != 0xffff
				for _, s := range want {
					deep = deep || s[j]%257 != 0
				}
			}
		}
		codestream, level, err := EncodeAnimationCodestream(frames, durations, &AnimationOptions{Lossless: lossless, Quality: int(w)})
		if err != nil {
			t.Fatal(err)
		}
		hd, err := ParseHeaders(codestream, level)
		if err != nil {
			t.Fatal(err)
		}
		md := &hd.Metadata
		bits := uint32(8)
		if deep {
			bits = 16
		}
		if md.Color.ColorSpace == Gray != gray || len(md.ExtraChannels) == 1 != alpha || md.BitDepth.BitsPerSample != bits ||
			alpha && md.ExtraChannels[0].AlphaAssociated == straight {
			t.Fatalf("metadata %+v for greyscale %v, alpha %v, straight %v and %d bits", md, gray, alpha, straight, bits)
		}
		regions := make([]image.Rectangle, n)
		offset := hd.Len
		for i := range n {
			regions[i] = image.Rect(0, 0, width, height)
			if i > 0 {
				regions[i] = wantRegion(wants[i-1], wants[i], width)
			}
			fr, err := ParseFrame(codestream, offset, hd, level)
			if err != nil {
				t.Fatalf("frame %d: %v", i, err)
			}
			checkRegionHeader(t, i, &fr.Header, image.Pt(width, height), regions[i])
			offset = fr.End
		}
		scale := uint16(1)
		if bits == 8 {
			scale = 257
		}
		var prev *Image
		i := 0
		err = DecodeFrames(codestream, hd, level, func(img *Image, d uint32) error {
			if d != durations[i] {
				t.Errorf("frame %d of duration %d, want %d", i, d, durations[i])
			}
			if !lossless && prev != nil {
				for c, ch := range img.Channels {
					for j, v := range ch.Int {
						if x, y := j%width, j/width; !image.Pt(x, y).In(regions[i]) && v != prev.Channels[c].Int[j] {
							t.Fatalf("frame %d: channel %d: sample %d at (%d, %d) outside %v, want %d of the frame before", i, c, v, x, y, regions[i], prev.Channels[c].Int[j])
						}
					}
				}
			}
			prev = img
			want := wants[i]
			chans := want[:3]
			if gray {
				chans = want[:1]
			}
			if alpha {
				chans = append(chans, want[3])
			}
			if !lossless {
				chans = chans[len(chans)-1:]
				if !alpha {
					chans = nil
				}
			}
			for k, w := range chans {
				got := img.Channels[len(img.Channels)-len(chans)+k].Int
				for j, v := range w {
					if got[j]*scale != v {
						t.Fatalf("frame %d: channel %d: sample %d at (%d, %d), want %d", i, k, got[j], j%width, j/width, v/scale)
					}
				}
			}
			i++
			return nil
		})
		if err != nil || i != n {
			t.Fatalf("DecodeFrames returned %d frames, %v", i, err)
		}
	})
}

// FuzzEncodeVarDCT checks that writeVarDCTFrame encodes any XYB frame of
// linear RGB samples, with any quantiser whose fields can be coded, as
// DecodeLF and DecodeHF decode it back: the LF image as checkEncodedLF
// checks it, and the quantised HF coefficients exactly, which
// ReconstructColor then reconstructs. It may return errLFRange or
// errHFRange for a quantiser too fine for the samples. A frame spans two
// LF groups across or down when layout asks for it.
func FuzzEncodeVarDCT(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(0), uint16(0), uint8(0), uint8(0), uint8(0))
	f.Add([]byte{0, 255, 3, 7, 128, 64}, uint8(16), uint8(12), uint16(5000), uint8(20), uint8(6), uint8(0))
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}, uint8(39), uint8(2), uint16(65535), uint8(255), uint8(255), uint8(1))
	f.Add([]byte{9, 9, 9, 0, 0, 0, 255}, uint8(5), uint8(30), uint16(1), uint8(0), uint8(100), uint8(2))
	f.Fuzz(func(t *testing.T, data []byte, w, h uint8, globalScale uint16, quantLF, quant, layout uint8) {
		width, height := int(w)%40+1, int(h)%40+1
		switch layout % 3 {
		case 1:
			width += 2048
		case 2:
			height += 2048
		}
		var p [3]Plane
		for c := range p {
			p[c] = Plane{Width: width, Height: height, Pix: make([]float32, width*height)}
			for i := range p[c].Pix {
				if len(data) != 0 {
					p[c].Pix[i] = float32(data[(c*len(p[c].Pix)+i)%len(data)]) / 255
				}
			}
		}
		linearToXYB(&p, 255)
		q := quantizer{globalScale: uint32(globalScale) + 1, quantLF: uint32(quantLF) + 1}
		cs, hd, fr, err := encodeVarDCTFrame(t, &p, q, int32(quant)+1)
		if errors.Is(err, errLFRange) || errors.Is(err, errHFRange) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		checkEncodedLF(t, cs, hd, fr, &p, q, int32(quant)+1)
		checkEncodedHF(t, cs, hd, fr, &p, q, int32(quant)+1)
	})
}

// FuzzRecompressJPEG checks that RecompressJPEG recompresses any JPEG file
// that jpegdata.Decode parses, or returns an UnsupportedError without
// writing anything, and that what it writes holds the file as
// checkRecompressed checks. It starts from the JPEG files of the tests of
// the recompression of at most 64 × 64 pixels.
func FuzzRecompressJPEG(f *testing.F) {
	for _, j := range testJPEGs(f, 64*64) {
		f.Add(j.data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		j, err := jpegdata.Decode(data, fuzzMaxJPEGBlocks)
		if err != nil {
			return
		}
		var buf bytes.Buffer
		err = RecompressJPEG(&buf, j)
		var ue UnsupportedError
		if errors.As(err, &ue) {
			if buf.Len() != 0 {
				t.Fatalf("%d bytes written with %v", buf.Len(), err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		checkRecompressed(t, j, buf.Bytes())
	})
}

// fuzzMaxJPEGBlocks bounds the JPEG files that FuzzRecompressJPEG
// recompresses, so that it spends its time on their structure rather
// than on large frames.
const fuzzMaxJPEGBlocks = 1 << 14

// FuzzEntropyEncode checks that writeEntropyStream writes any stream of
// symbols, in up to 64 contexts, with or without LZ77 and special
// distances, as one the decoder reads back.
func FuzzEntropyEncode(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(1))
	f.Add([]byte("abracadabra abracadabra abracadabra"), uint8(3), uint8(1))
	f.Add(bytes.Repeat([]byte{0, 1, 2, 3, 255}, 100), uint8(7), uint8(9))
	f.Add([]byte{31, 255, 31, 255, 0, 0, 17, 3}, uint8(1), uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, contexts, flags uint8) {
		n := int(contexts)%64 + 1
		// Each symbol takes two bytes: the first gives its context and the
		// shift of the second, which is its value.
		syms := make([]entropySymbol, len(data)/2)
		for i := range syms {
			a, b := data[2*i], data[2*i+1]
			syms[i] = entropySymbol{ctx: uint32(a) % uint32(n), value: uint32(b) << (a >> 3)}
		}
		roundTrip(t, n, syms, entropyOptions{lz77: flags&1 != 0, distanceMultiplier: uint32(flags >> 1)})
	})
}

// FuzzWriteICC checks that writeICC writes any profile as a stream that
// readICC reads back.
func FuzzWriteICC(f *testing.F) {
	f.Add(taggedProfile())
	f.Add([]byte{1})
	f.Add(make([]byte, 1000))
	f.Fuzz(func(t *testing.T, profile []byte) {
		var w bitWriter
		if err := writeICC(&w, profile); err != nil {
			if len(profile) != 0 {
				t.Fatal(err)
			}
			return
		}
		r := newBitReader(w.b)
		if got := readICC(r, maxICCSize); r.err != nil || !bytes.Equal(got, profile) {
			t.Fatalf("read back with error %v", r.err)
		}
	})
}
