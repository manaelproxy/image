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

package vp8

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"runtime"
	"testing"

	xvp8 "golang.org/x/image/vp8"

	"manael.org/x/image/internal/imagetest"
)

// controlDecode decodes a frame with golang.org/x/image/vp8, a decoder
// independent of this package.
func controlDecode(frame []byte) (*image.YCbCr, error) {
	d := xvp8.NewDecoder()
	d.Init(bytes.NewReader(frame), len(frame))
	if _, err := d.DecodeFrameHeader(); err != nil {
		return nil, err
	}
	return d.DecodeFrame()
}

// checkDecode decodes frame and requires it to equal the control
// decoder's output exactly.
func checkDecode(t *testing.T, frame []byte) *image.YCbCr {
	t.Helper()
	got, err := Decode(frame)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	want, err := controlDecode(frame)
	if err != nil {
		t.Fatalf("golang.org/x/image/vp8: %v", err)
	}
	if err := imagetest.CompareYCbCr(got, want); err != nil {
		t.Fatalf("Decode against golang.org/x/image/vp8: %v", err)
	}
	return got
}

// TestDecodeCorpus encodes every corpus image over a range of qualities,
// with the loop filter the encoder chooses, and requires Decode to match
// golang.org/x/image/vp8 exactly. With the loop filter off, the frame must
// also decode to the encoder's own reconstruction.
func TestDecodeCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, quality := range []int{1, 30, 75, 100} {
			t.Run(fmt.Sprintf("%s/quality%d", c.Name, quality), func(t *testing.T) {
				frame, err := Encode(c.Image, quality)
				if err != nil {
					t.Fatal(err)
				}
				checkDecode(t, frame)
			})
		}
		t.Run(c.Name+"/unfiltered", func(t *testing.T) {
			frame, e := encodeWith(t, c.Image, params{qIndex: 20})
			got, err := Decode(frame)
			if err != nil {
				t.Fatal(err)
			}
			if err := imagetest.CompareYCbCr(got, e.reconstruction()); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestDecodeConfig checks that DecodeConfig reports the frame size of
// odd-sized frames, and agrees with Decode.
func TestDecodeConfig(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {1, 31}, {17, 3}, {MaxDimension, 2}} {
		frame, err := Encode(image.NewGray(image.Rect(0, 0, size[0], size[1])), 50)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := DecodeConfig(frame)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Decode(frame)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Width != size[0] || cfg.Height != size[1] || m.Bounds() != image.Rect(0, 0, size[0], size[1]) {
			t.Errorf("%dx%d: DecodeConfig %dx%d, Decode %v", size[0], size[1], cfg.Width, cfg.Height, m.Bounds())
		}
		if m.SubsampleRatio != image.YCbCrSubsampleRatio420 {
			t.Errorf("%dx%d: subsampling %v", size[0], size[1], m.SubsampleRatio)
		}
	}
}

type testRNG struct{ s uint64 }

func (r *testRNG) intn(n int) int {
	r.s ^= r.s << 13
	r.s ^= r.s >> 7
	r.s ^= r.s << 17
	return int((r.s >> 1) % uint64(n))
}

// signed returns a value from -n to n.
func (r *testRNG) signed(n int) int { return r.intn(2*n+1) - n }

// maxDequantized bounds the dequantized coefficients of random frames.
// Within it, no transform stage leaves 16 bits, where decoders may differ:
// the reference decoder wraps intermediate values, golang.org/x/image/vp8
// does not always.
const maxDequantized = 2000

// randomFrame returns a key frame of the given size with every field of
// the frame header and every macroblock mode and coefficient drawn from
// r. It keeps to what the reference decoder, dwebp and
// golang.org/x/image/vp8 all decode alike: segment filter levels stay
// within 0 to 63, segmentation always sends its feature data (see
// TestDecodeHeaderDefaults), and the loop filter deltas stay within ±32,
// since golang.org/x/image/vp8 adds them in 8 bits (see
// TestDecodeFilterLevelClamp).
func randomFrame(r *testRNG, w, h int) *testFrame {
	f := &testFrame{width: w, height: h, skipProb: -1}
	f.clamping = r.intn(2)
	f.simple = r.intn(3) == 0
	f.level = r.intn(64)
	if r.intn(4) == 0 {
		f.level = 0
	}
	f.sharpness = r.intn(8)
	if r.intn(2) == 0 {
		s := &testSegmentation{updateMap: r.intn(4) != 0, updateData: true, absolute: r.intn(2) == 0}
		for i := range 4 {
			if s.absolute {
				s.quant[i], s.filter[i] = r.intn(128), r.intn(64)
			} else {
				s.quant[i], s.filter[i] = r.signed(127), r.intn(64)-f.level
			}
			if r.intn(4) == 0 {
				s.quant[i], s.filter[i] = 0, 0
			}
		}
		for i := range s.probs {
			s.probs[i] = r.intn(257) - 1
		}
		f.segmentation = s
	}
	if r.intn(2) == 0 {
		dl := &testDeltas{update: r.intn(4) != 0}
		for i := range 4 {
			dl.ref[i], dl.mode[i] = r.signed(32), r.signed(32)
		}
		f.deltas = dl
	}
	f.log2Partitions = r.intn(4)
	f.q = r.intn(128)
	for i := range f.qDeltas {
		if r.intn(2) == 0 {
			f.qDeltas[i] = r.signed(15)
		}
	}
	f.probs = defaultCoeffProbs
	for t := range numBlockTypes {
		for b := range numBands {
			for c := range numContexts {
				for n := range numTokenProbs {
					if r.intn(16) == 0 {
						f.updated[t][b][c][n] = true
						f.probs[t][b][c][n] = uint8(r.intn(256))
					}
				}
			}
		}
	}
	if r.intn(3) != 0 {
		f.skipProb = r.intn(256)
	}

	var dq [4]dequant
	for i := range dq {
		q := f.q
		if s := f.segmentation; s != nil {
			if s.absolute {
				q = s.quant[i]
			} else {
				q += s.quant[i]
			}
		}
		dq[i] = dequantFor(q, f.qDeltas)
	}
	f.mbs = make([]testMB, ((w+15)/16)*((h+15)/16))
	for i := range f.mbs {
		mb := &f.mbs[i]
		if s := f.segmentation; s != nil && s.updateMap {
			mb.segment = r.intn(4)
		}
		mb.yMode = uint8(r.intn(numPredModes + 1))
		for j := range mb.bModes {
			mb.bModes[j] = uint8(r.intn(numBModes))
		}
		mb.uvMode = uint8(r.intn(numPredModes))
		if f.skipProb >= 0 && r.intn(3) == 0 {
			mb.skip = true
			continue
		}
		d := &dq[mb.segment]
		first := 0
		if mb.yMode != predB {
			randomBlock(r, &mb.coeffs[blockY2], 0, &d.y2)
			first = 1
		}
		for b := range 16 {
			randomBlock(r, &mb.coeffs[blockY+b], first, &d.y)
		}
		for b := range 8 {
			randomBlock(r, &mb.coeffs[blockU+b], 0, &d.uv)
		}
	}
	return f
}

// randomBlock fills a block from position first with levels of every
// token, each within maxDequantized once dequantized by dq.
func randomBlock(r *testRNG, c *[16]int16, first int, dq *[2]int32) {
	switch r.intn(4) {
	case 0: // No coefficients.
		return
	case 1: // A single coefficient, as large as allowed.
		i := first + r.intn(16-first)
		lim := maxDequantized / int(dq[min(i, 1)])
		c[i] = int16(max(lim, 1) * (2*r.intn(2) - 1))
		return
	}
	n := 1 + r.intn(16-first)
	for range n {
		i := first + r.intn(16-first)
		lim := maxDequantized / int(dq[min(i, 1)])
		var v int
		switch k := r.intn(20); {
		case k < 12:
			v = 1
		case k < 16:
			v = 2 + r.intn(3)
		case k < 19:
			v = 5 + r.intn(62)
		default:
			v = 67 + r.intn(2048)
		}
		v = max(min(v, lim), 1)
		if r.intn(2) == 0 {
			v = -v
		}
		c[i] = int16(v)
	}
}

// TestDecodeRandomFrames decodes random frames that use every feature of
// a key frame, over sizes from a single pixel to several macroblocks in
// each direction, and requires Decode to match golang.org/x/image/vp8
// exactly. It also checks that every prediction mode has been used along
// the top and left edges of the frame, inside it, and along its right
// edge, where the pixels above and to the right are replaced.
func TestDecodeRandomFrames(t *testing.T) {
	sizes := [][2]int{{1, 1}, {3, 5}, {16, 16}, {17, 33}, {31, 2}, {48, 48}, {50, 37}, {65, 18}}
	const seeds = 40
	var yModes, uvModes [3][numPredModes + 1]int
	var bModes [3][numBModes]int
	for _, size := range sizes {
		for seed := range seeds {
			r := &testRNG{s: uint64(seed+1)*0x9e3779b97f4a7c15 + uint64(size[0]*1000+size[1])}
			f := randomFrame(r, size[0], size[1])
			mbw := (f.width + 15) / 16
			for i, mb := range f.mbs {
				mbx, mby := i%mbw, i/mbw
				where := 1
				switch {
				case mbx == 0 || mby == 0:
					where = 0
				case mbx == mbw-1:
					where = 2
				}
				yModes[where][mb.yMode]++
				uvModes[where][mb.uvMode]++
				if mb.yMode == predB {
					for _, m := range mb.bModes {
						bModes[where][m]++
					}
				}
			}
			t.Run(fmt.Sprintf("%dx%d/%d", size[0], size[1], seed), func(t *testing.T) {
				checkDecode(t, writeTestFrame(f))
			})
		}
	}
	for where, name := range []string{"edge", "inside", "right"} {
		for m := range numPredModes + 1 {
			if yModes[where][m] == 0 {
				t.Errorf("luma mode %d not used at the %s", m, name)
			}
			if m < numPredModes && uvModes[where][m] == 0 {
				t.Errorf("chroma mode %d not used at the %s", m, name)
			}
		}
		for m := range numBModes {
			if bModes[where][m] == 0 {
				t.Errorf("subblock mode %d not used at the %s", m, name)
			}
		}
	}
}

// TestDecodeCoefficients checks the macroblock headers and the
// dequantized coefficients that the decoder reads from random frames
// against those the frames were written with, which tests the parsing of
// the partitions apart from the reconstruction, and the frame writer that
// the other tests rely on.
func TestDecodeCoefficients(t *testing.T) {
	for seed := range uint64(30) {
		f := randomFrame(&testRNG{s: seed + 500}, 70, 40)
		frame := writeTestFrame(f)
		w, h, firstPartSize, err := readHeader(frame)
		if err != nil {
			t.Fatal(err)
		}
		d := &decoder{width: w, height: h, mbw: (w + 15) / 16, mbh: (h + 15) / 16}
		data := frame[headerSize:]
		d.fp.init(data[:firstPartSize])
		if err := d.readFrameHeader(data[firstPartSize:]); err != nil {
			t.Fatal(err)
		}
		d.mbs = make([]mbInfo, d.mbw*d.mbh)
		d.readModes()
		above := make([]tokenContexts, d.mbw)
		var left tokenContexts
		for i := range d.mbs {
			mb, want := &d.mbs[i], &f.mbs[i]
			if i%d.mbw == 0 {
				left = tokenContexts{}
			}
			if mb.yMode != want.yMode || mb.uvMode != want.uvMode || int(mb.segment) != want.segment ||
				mb.skip != (want.skip && f.skipProb >= 0) || (mb.yMode == predB && mb.bModes != want.bModes) {
				t.Fatalf("seed %d, macroblock %d: header %+v, want %+v", seed, i, *mb, *want)
			}
			if mb.skip {
				above[i%d.mbw] = tokenContexts{y2: above[i%d.mbw].y2 && mb.yMode == predB}
				left = tokenContexts{y2: left.y2 && mb.yMode == predB}
				continue
			}
			var c [25][16]int32
			d.readResidual(&d.parts[(i/d.mbw)%d.nParts], mb, &above[i%d.mbw], &left, &c)
			dq := &d.dequant[mb.segment]
			for b := range c {
				factors := dq.y
				switch {
				case b == blockY2:
					factors = dq.y2
				case b >= blockU:
					factors = dq.uv
				}
				for k, z := range zigzag {
					if v := int32(want.coeffs[b][k]) * factors[min(k, 1)]; c[b][z] != v {
						t.Fatalf("seed %d, macroblock %d, block %d, position %d: %d, want %d", seed, i, b, k, c[b][z], v)
					}
				}
			}
		}
		for i := range d.nParts {
			if d.parts[i].eof {
				t.Errorf("seed %d: partition %d read past its end", seed, i)
			}
		}
	}
}

// decodeEqual requires frames a and b to decode to the same image.
func decodeEqual(t *testing.T, a, b []byte) {
	t.Helper()
	ma, err := Decode(a)
	if err != nil {
		t.Fatal(err)
	}
	mb, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := imagetest.CompareYCbCr(ma, mb); err != nil {
		t.Fatal(err)
	}
}

// featureFrame returns a random frame of several macroblocks with the
// normal loop filter at a level where it changes the image.
func featureFrame(seed uint64) *testFrame {
	f := randomFrame(&testRNG{s: seed}, 50, 40)
	f.segmentation, f.deltas = nil, nil
	f.simple, f.level, f.sharpness = false, 30, 0
	return f
}

// TestDecodeHeaderDefaults checks header fields whose absence or value
// leaves decoding as it would be without them.
func TestDecodeHeaderDefaults(t *testing.T) {
	// Feature data that a key frame does not send is 0, as deltas, RFC
	// 6386, Section 9.3 and the reference decoder's
	// decode_segmentation_header: every segment then uses the frame's
	// quantizer and filter level, whatever the segment map says. dwebp
	// and golang.org/x/image/vp8 take the data as absolute instead.
	t.Run("segmentation without feature data", func(t *testing.T) {
		f := featureFrame(1)
		plain := writeTestFrame(f)
		f.segmentation = &testSegmentation{updateMap: true, probs: [3]int{100, 50, 200}}
		for i := range f.mbs {
			f.mbs[i].segment = i % 4
		}
		decodeEqual(t, writeTestFrame(f), plain)
	})
	// Section 9.4: deltas that are not updated are 0 in a key frame.
	t.Run("loop filter adjustments without deltas", func(t *testing.T) {
		f := featureFrame(2)
		plain := writeTestFrame(f)
		f.deltas = &testDeltas{}
		decodeEqual(t, writeTestFrame(f), plain)
	})
	// Section 9.2: colour space 1 is reserved and decoded as 0, and a
	// frame that needs no clamping decodes the same with it.
	t.Run("colour space and clamping", func(t *testing.T) {
		f := featureFrame(3)
		plain := writeTestFrame(f)
		f.colorSpace, f.clamping = 1, 1
		decodeEqual(t, writeTestFrame(f), plain)
	})
	// Section 9.1: the version does not affect the decoding of a key
	// frame, nor do the upscaling bits of the dimensions.
	t.Run("version and scaling", func(t *testing.T) {
		f := featureFrame(4)
		plain := writeTestFrame(f)
		for v := uint32(1); v <= 3; v++ {
			f.tag = v<<1 | 1<<4
			frame := writeTestFrame(f)
			frame[7] |= 0x40
			frame[9] |= 0xc0
			decodeEqual(t, frame, plain)
		}
	})
}

// TestDecodeFilterLevelClamp checks that a segment's filter level is
// clamped to 0 to 63 before the deltas of loop_filter_adj_enable are
// added, as in calculate_filter_parameters of the reference decoder, and
// once more after them. dwebp clamps only after the deltas, so it
// filters the first case at level 63. golang.org/x/image/vp8 adds the
// deltas in 8 bits, so that the last case wraps to a negative level and
// leaves the frame unfiltered.
func TestDecodeFilterLevelClamp(t *testing.T) {
	for _, c := range []struct {
		base, segment, ref, mode int
		bPred                    bool
		want                     int
	}{
		{base: 60, segment: 20, ref: -15, want: 48},
		{base: 10, segment: -30, ref: 20, want: 20},
		{base: 50, segment: 30, mode: -20, want: 63},
		{base: 50, segment: 30, mode: -20, bPred: true, want: 43},
		{base: 60, ref: 60, mode: 22, bPred: true, want: 63},
	} {
		f := featureFrame(5)
		mode := uint8(predTM)
		if c.bPred {
			mode = predB
		}
		for i := range f.mbs {
			f.mbs[i].yMode = mode
		}
		f.level = c.base
		f.segmentation = &testSegmentation{updateData: true, filter: [4]int{c.segment, c.segment, c.segment, c.segment}}
		f.deltas = &testDeltas{update: true, ref: [4]int{c.ref}, mode: [4]int{c.mode}}
		got := writeTestFrame(f)
		f.segmentation, f.deltas, f.level = nil, nil, c.want
		decodeEqual(t, got, writeTestFrame(f))
	}
}

// TestDecodeSkippedTokenPartitions checks that a frame whose
// macroblocks are all skipped decodes without its token partitions.
func TestDecodeSkippedTokenPartitions(t *testing.T) {
	f := featureFrame(6)
	f.skipProb, f.log2Partitions = 10, 2
	for i := range f.mbs {
		f.mbs[i].skip = true
		f.mbs[i].coeffs = [25][16]int16{}
	}
	frame := checkDecode(t, writeTestFrame(f))
	// Keep the first partition and empty sizes for the 4 partitions.
	whole := writeTestFrame(f)
	tag := uint32(whole[0]) | uint32(whole[1])<<8 | uint32(whole[2])<<16
	n := headerSize + int(tag>>5)
	short := append(whole[:n:n], make([]byte, 9)...)
	got, err := Decode(short)
	if err != nil {
		t.Fatal(err)
	}
	if err := imagetest.CompareYCbCr(got, frame); err != nil {
		t.Error(err)
	}
}

// TestDecodeHeaderErrors checks the frames that are not shown key frames
// of a defined version, or are otherwise malformed in their uncompressed
// header.
func TestDecodeHeaderErrors(t *testing.T) {
	good, err := Encode(image.NewGray(image.Rect(0, 0, 20, 20)), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		mutate func(b []byte)
	}{
		{"inter frame", func(b []byte) { b[0] |= 1 }},
		{"version 4", func(b []byte) { b[0] = b[0]&^0x0e | 4<<1 }},
		{"version 7", func(b []byte) { b[0] |= 7 << 1 }},
		{"not shown", func(b []byte) { b[0] &^= 1 << 4 }},
		{"start code", func(b []byte) { b[4] = 0 }},
		{"zero width", func(b []byte) { b[6], b[7] = 0, b[7]&0xc0 }},
		{"zero height", func(b []byte) { b[8], b[9] = 0, 0x40 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := append([]byte(nil), good...)
			c.mutate(b)
			var fe FormatError
			if _, err := DecodeConfig(b); !errors.As(err, &fe) {
				t.Errorf("DecodeConfig: %v, want a FormatError", err)
			}
			if _, err := Decode(b); !errors.As(err, &fe) {
				t.Errorf("Decode: %v, want a FormatError", err)
			}
		})
	}
}

// TestDecodeTruncated checks that a frame cut short returns
// io.ErrUnexpectedEOF. Only the bytes an encoder flushes after the last
// decision of the last partition may be missing without an error, and the
// frame must then decode as a whole.
func TestDecodeTruncated(t *testing.T) {
	frames := map[string][]byte{}
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-ycbcr420" || c.Name == "illustration" || c.Name == "gradient-gray" {
			frame, err := Encode(c.Image, 80)
			if err != nil {
				t.Fatal(err)
			}
			frames[c.Name] = frame
		}
	}
	for seed := range uint64(4) {
		f := randomFrame(&testRNG{s: seed + 100}, 40, 20)
		f.log2Partitions = int(seed)
		frames[fmt.Sprintf("random-%d", seed)] = writeTestFrame(f)
	}
	for name, frame := range frames {
		t.Run(name, func(t *testing.T) {
			whole, err := Decode(frame)
			if err != nil {
				t.Fatal(err)
			}
			prefixes := imagetest.Truncations(frame)
			if len(frame) <= 3000 {
				prefixes = nil
				for n := range len(frame) {
					prefixes = append(prefixes, frame[:n:n])
				}
			}
			for _, p := range prefixes {
				m, err := Decode(p)
				switch {
				case err == io.ErrUnexpectedEOF:
				case err != nil:
					t.Fatalf("Decode of %d of %d bytes: %v, want io.ErrUnexpectedEOF", len(p), len(frame), err)
				case len(frame)-len(p) > 4:
					t.Fatalf("Decode of %d of %d bytes succeeded", len(p), len(frame))
				default:
					if err := imagetest.CompareYCbCr(m, whole); err != nil {
						t.Fatalf("Decode of %d of %d bytes: %v", len(p), len(frame), err)
					}
				}
			}
		})
	}
}

// TestDecodeMutations checks that corrupted frames return an error or an
// image of the size in their header, without panicking.
func TestDecodeMutations(t *testing.T) {
	for seed := range uint64(8) {
		f := randomFrame(&testRNG{s: seed + 200}, 70, 35)
		for _, m := range imagetest.Mutations(writeTestFrame(f), seed, 200) {
			cfg, cerr := DecodeConfig(m)
			img, err := Decode(m)
			if err != nil {
				var fe FormatError
				if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) {
					t.Fatalf("Decode: undocumented error %v", err)
				}
				continue
			}
			if cerr != nil || img.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) {
				t.Fatalf("Decode returned %v, DecodeConfig %v %v", img.Bounds(), cfg, cerr)
			}
		}
	}
}

// TestDecodeAllocation checks that a frame header declaring the largest
// frame, followed by too little data for its macroblock headers, is
// rejected before the frame is allocated.
func TestDecodeAllocation(t *testing.T) {
	f := &testFrame{width: MaxDimension, height: MaxDimension, skipProb: 255, probs: defaultCoeffProbs}
	f.mbs = make([]testMB, 1)
	frame := writeTestFrame(f)
	for _, data := range [][]byte{frame, append(frame, make([]byte, 100000)...)} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Decode(data)
		runtime.ReadMemStats(&after)
		if err != io.ErrUnexpectedEOF {
			t.Errorf("Decode of %d bytes: %v, want io.ErrUnexpectedEOF", len(data), err)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
			t.Errorf("Decode of %d bytes allocated %d bytes", len(data), n)
		}
	}
}

// fuzzMaxPixels bounds the frames FuzzDecode decodes, so that it spends
// its time on the bitstream rather than on allocating large frames.
const fuzzMaxPixels = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		frame, err := Encode(c.Image, 60)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(frame)
	}
	for seed := range uint64(6) {
		f.Add(writeTestFrame(randomFrame(&testRNG{s: seed + 300}, 33, 20)))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := DecodeConfig(data)
		if err != nil {
			if _, err2 := Decode(data); err2 == nil {
				t.Fatalf("Decode succeeded where DecodeConfig failed: %v", err)
			}
			return
		}
		if cfg.Width*cfg.Height > fuzzMaxPixels {
			return
		}
		m, err := Decode(data)
		if err != nil {
			var fe FormatError
			if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) {
				t.Fatalf("Decode: undocumented error %v", err)
			}
			return
		}
		if m.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) {
			t.Fatalf("Decode returned %v, DecodeConfig %dx%d", m.Bounds(), cfg.Width, cfg.Height)
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	for _, c := range imagetest.Corpus() {
		frame, err := Encode(c.Image, 75)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(c.Name, func(b *testing.B) {
			b.SetBytes(int64(len(frame)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Decode(frame); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
