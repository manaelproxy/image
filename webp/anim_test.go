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

package webp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"runtime"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

// animChunk returns an 'ANIM' chunk, RFC 9649, Section 2.7.1.1, Figure 8.
func animChunk(background color.NRGBA, loopCount int) chunk {
	b := []byte{background.B, background.G, background.R, background.A}
	return chunk{"ANIM", binary.LittleEndian.AppendUint16(b, uint16(loopCount))}
}

// anmfChunk returns an 'ANMF' chunk for a frame of w × h pixels at (x,
// y), which are even, with the duration, the flags byte that holds B and
// D, and the chunks of its Frame Data, each padded, Figure 9.
func anmfChunk(x, y, w, h, ms int, flags byte, data ...chunk) chunk {
	b := make([]byte, anmfHeaderSize)
	putUint24(b[0:], uint32(x/2))
	putUint24(b[3:], uint32(y/2))
	putUint24(b[6:], uint32(w-1))
	putUint24(b[9:], uint32(h-1))
	putUint24(b[12:], uint32(ms))
	b[15] = flags
	// riffFile pads each chunk; its RIFF header is dropped.
	return chunk{"ANMF", append(b, riffFile(data...)[riffHeaderSize:]...)}
}

// frameChunks encodes m and returns the chunks of its image data: an
// 'ALPH' chunk for a lossy image with alpha, and the bitstream chunk.
func frameChunks(t testing.TB, m image.Image, lossless bool) []chunk {
	t.Helper()
	var o *Options
	if lossless {
		o = &Options{Lossless: true}
	}
	return stillChunks(t, m, o)
}

// stillChunks encodes m with Encode and o and returns the chunks of the
// file other than 'VP8X'.
func stillChunks(t testing.TB, m image.Image, o *Options) []chunk {
	t.Helper()
	var cs []chunk
	for _, c := range chunksOf(t, encode(t, m, o)) {
		if c.id != "VP8X" {
			cs = append(cs, c)
		}
	}
	return cs
}

// sequenceFile returns an animated file of s, with each frame coded by
// Encode as s asks.
func sequenceFile(t testing.TB, s *imagetest.Sequence, background color.NRGBA, loopCount int) []byte {
	t.Helper()
	cs := []chunk{vp8xChunk(vp8xAnimationFlag|vp8xAlphaFlag, s.Width, s.Height), animChunk(background, loopCount)}
	for _, f := range s.Frames {
		b := f.Image.Bounds()
		var flags byte
		if f.Overwrite {
			flags |= anmfBlendBit
		}
		if f.DisposeBackground {
			flags |= anmfDisposeBit
		}
		cs = append(cs, anmfChunk(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), f.DurationMS, flags, frameChunks(t, f.Image, f.Lossless)...))
	}
	return riffFile(cs...)
}

// collectCanvases returns a copy of each canvas that a.Canvases yields.
func collectCanvases(t *testing.T, a *Animation) []*image.NRGBA {
	t.Helper()
	var out []*image.NRGBA
	for i, c := range a.Canvases() {
		if i != len(out) {
			t.Fatalf("Canvases yielded index %d after %d canvases", i, len(out))
		}
		m := image.NewNRGBA(c.Rect)
		copy(m.Pix, c.Pix)
		out = append(out, m)
	}
	return out
}

// checkCanvases compares the canvases of a with those that
// imagetest.Sequence.Canvases assembles from the same frames.
func checkCanvases(t *testing.T, a *Animation) {
	t.Helper()
	ref := imagetest.Sequence{Width: a.Config.Width, Height: a.Config.Height}
	for _, f := range a.Frames {
		ref.Frames = append(ref.Frames, imagetest.SequenceFrame{
			Image:             f.Image,
			Overwrite:         f.Blend == BlendOverwrite,
			DisposeBackground: f.Dispose == DisposalBackground,
		})
	}
	want := ref.Canvases()
	got := collectCanvases(t, a)
	if len(got) != len(want) {
		t.Fatalf("Canvases yielded %d canvases, want %d", len(got), len(want))
	}
	for i := range got {
		if d, err := imagetest.Compare(got[i], want[i], imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
			t.Errorf("canvas %d differs from the reference: %v %v", i, d, err)
		}
	}
}

// checkAllConfig checks that DecodeAllConfig of data reports the canvas,
// the number of frames and their pixels of a, which DecodeAll returned
// for data.
func checkAllConfig(t *testing.T, data []byte, a *Animation) {
	t.Helper()
	c, err := DecodeAllConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll succeeded, DecodeAllConfig failed: %v", err)
	}
	if want := allConfigOf(a); c != want {
		t.Errorf("DecodeAllConfig = %+v, want %+v", c, want)
	}
}

// allConfigOf returns the AnimationConfig that describes a.
func allConfigOf(a *Animation) AnimationConfig {
	c := AnimationConfig{Config: a.Config, Frames: len(a.Frames)}
	for _, f := range a.Frames {
		b := f.Image.Bounds()
		c.FramePixels += b.Dx() * b.Dy()
	}
	return c
}

// TestDecodeAllSequences decodes an animated file of each sequence and
// checks the animation's parameters, each frame against its source or,
// when lossy, against Decode of the same frame as a still image, and the
// canvases against the reference assembly. Decode and DecodeConfig reject
// the file.
func TestDecodeAllSequences(t *testing.T) {
	background := color.NRGBA{0x10, 0x20, 0x30, 0x80}
	for i, s := range imagetest.Sequences() {
		t.Run(s.Name, func(t *testing.T) {
			data := sequenceFile(t, &s, background, i)
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if c := a.Config; c.Width != s.Width || c.Height != s.Height || c.ColorModel != color.NRGBAModel {
				t.Errorf("Config = %dx%d %v, want %dx%d color.NRGBAModel", c.Width, c.Height, c.ColorModel, s.Width, s.Height)
			}
			if a.Background != background || a.LoopCount != i {
				t.Errorf("Background %v, LoopCount %d, want %v, %d", a.Background, a.LoopCount, background, i)
			}
			if len(a.Frames) != len(s.Frames) {
				t.Fatalf("%d frames, want %d", len(a.Frames), len(s.Frames))
			}
			for j, f := range a.Frames {
				src := s.Frames[j]
				if f.Image.Bounds() != src.Image.Bounds() {
					t.Errorf("frame %d: bounds %v, want %v", j, f.Image.Bounds(), src.Image.Bounds())
				}
				wantBlend, wantDispose := BlendAlpha, DisposalNone
				if src.Overwrite {
					wantBlend = BlendOverwrite
				}
				if src.DisposeBackground {
					wantDispose = DisposalBackground
				}
				if f.Duration != time.Duration(src.DurationMS)*time.Millisecond || f.Blend != wantBlend || f.Dispose != wantDispose {
					t.Errorf("frame %d: %v, blend %d, dispose %d, want %d ms, %d, %d", j, f.Duration, f.Blend, f.Dispose, src.DurationMS, wantBlend, wantDispose)
				}
				if src.Lossless {
					if _, ok := f.Image.(*image.NRGBA); !ok {
						t.Errorf("frame %d: lossless frame decoded to %T", j, f.Image)
					}
					if d, err := imagetest.Compare(f.Image, src.Image, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("frame %d differs from the source: %v %v", j, d, err)
					}
					continue
				}
				still, err := Decode(bytes.NewReader(encode(t, src.Image, nil)))
				if err != nil {
					t.Fatal(err)
				}
				if typeName(f.Image) != typeName(still) {
					t.Errorf("frame %d: decoded to %s, as a still image to %s", j, typeName(f.Image), typeName(still))
				}
				if d, err := imagetest.Compare(f.Image, still, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("frame %d differs from the frame decoded as a still image: %v %v", j, d, err)
				}
			}
			checkCanvases(t, a)
			checkAllConfig(t, data, a)

			var unsupported UnsupportedError
			if _, err := Decode(bytes.NewReader(data)); !errors.As(err, &unsupported) {
				t.Errorf("Decode error = %v, want an UnsupportedError", err)
			}
			if _, err := DecodeConfig(bytes.NewReader(data)); !errors.As(err, &unsupported) {
				t.Errorf("DecodeConfig error = %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestDecodeAllStill checks that a still file decodes to one frame that
// covers the canvas and that Canvases reproduces exactly.
func TestDecodeAllStill(t *testing.T) {
	for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
		for _, alpha := range []uint8{0xff, 0x80} {
			m := gradient(30, 20, alpha)
			data := encode(t, m, o)
			still := decodeBoth(t, data)
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s, alpha %d: %v", name, alpha, err)
			}
			if a.Config.Width != 30 || a.Config.Height != 20 || len(a.Frames) != 1 || a.LoopCount != 1 || a.Background != (color.NRGBA{}) {
				t.Fatalf("%s, alpha %d: %+v", name, alpha, a)
			}
			f := a.Frames[0]
			if f.Blend != BlendOverwrite || f.Dispose != DisposalNone || f.Duration != 0 || f.Image.Bounds() != image.Rect(0, 0, 30, 20) {
				t.Errorf("%s, alpha %d: frame %+v", name, alpha, f)
			}
			if typeName(f.Image) != typeName(still) {
				t.Errorf("%s, alpha %d: decoded to %s, Decode to %s", name, alpha, typeName(f.Image), typeName(still))
			}
			checkAllConfig(t, data, a)
			if o != nil {
				if d, err := imagetest.Compare(collectCanvases(t, a)[0], m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("%s, alpha %d: canvas differs from the source: %v %v", name, alpha, d, err)
				}
			}
		}
	}
}

// anmfWithoutPadding returns an 'ANMF' chunk for a 30 × 20 frame whose
// Frame Data ends with an odd-sized chunk and whose Chunk Size does not
// count that chunk's padding byte, which riffFile then writes as the
// padding byte of the 'ANMF' chunk.
func anmfWithoutPadding(t *testing.T, bitstream chunk) chunk {
	t.Helper()
	c := anmfChunk(0, 0, 30, 20, 0, 0, bitstream, chunk{"ABCD", []byte{1}})
	if len(c.data)%2 != 0 {
		t.Fatal("ANMF payload is odd before its padding is dropped")
	}
	c.data = c.data[:len(c.data)-1]
	return c
}

// TestDecodeAllContainer decodes animated files in layouts that RFC 9649
// allows, with chunks that the decoder skips or ignores, and checks the
// fields it reads.
func TestDecodeAllContainer(t *testing.T) {
	bs := newTestBitstreams(t)
	const anim = vp8xAnimationFlag
	vp8x := vp8xChunk(anim, 64, 40)
	animc := animChunk(color.NRGBA{}, 0)
	frame := anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l)
	odd := chunk{"ABCD", []byte{1, 2, 3}}
	for _, tc := range []struct {
		name  string
		data  []byte
		check func(t *testing.T, a *Animation)
	}{
		{"chunks-skipped", riffFile(
			vp8x, chunk{"ICCP", []byte("icc")}, odd, animc,
			frame, odd, anmfChunk(2, 4, 30, 20, 0, 0, odd, bs.alph, odd, bs.vp8, odd),
			chunk{"EXIF", []byte("exif")}, chunk{"XMP ", []byte("xmp")}, odd,
		), func(t *testing.T, a *Animation) {
			if len(a.Frames) != 2 {
				t.Fatalf("%d frames, want 2", len(a.Frames))
			}
			if _, ok := a.Frames[1].Image.(*image.NYCbCrA); !ok {
				t.Errorf("lossy frame with ALPH decoded to %T", a.Frames[1].Image)
			}
		}},
		{"alph-with-vp8l", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.alph, bs.vp8l)), func(t *testing.T, a *Animation) {
			if _, ok := a.Frames[0].Image.(*image.NRGBA); !ok {
				t.Errorf("VP8L frame with ALPH decoded to %T", a.Frames[0].Image)
			}
		}},
		{"fields", riffFile(
			vp8xChunk(anim, 64, 40),
			chunk{"ANIM", []byte{0x11, 0x22, 0x33, 0x44, 0x34, 0x12, 0xee, 0xff}},
			anmfChunk(34, 20, 30, 20, 0xffffff, 0xfc|anmfBlendBit|anmfDisposeBit, bs.vp8),
			anmfChunk(0, 0, 30, 20, 1, 0xfc, bs.vp8),
		), func(t *testing.T, a *Animation) {
			if want := (color.NRGBA{0x33, 0x22, 0x11, 0x44}); a.Background != want || a.LoopCount != 0x1234 {
				t.Errorf("Background %v, LoopCount %#x, want %v, 0x1234", a.Background, a.LoopCount, want)
			}
			f := a.Frames[0]
			if f.Image.Bounds() != image.Rect(34, 20, 64, 40) || f.Duration != 0xffffff*time.Millisecond ||
				f.Blend != BlendOverwrite || f.Dispose != DisposalBackground {
				t.Errorf("frame 0: bounds %v, %v, blend %d, dispose %d", f.Image.Bounds(), f.Duration, f.Blend, f.Dispose)
			}
			f = a.Frames[1]
			if f.Duration != time.Millisecond || f.Blend != BlendAlpha || f.Dispose != DisposalNone {
				t.Errorf("frame 1: %v, blend %d, dispose %d", f.Duration, f.Blend, f.Dispose)
			}
		}},
		{"trailing-data", append(riffFile(vp8x, animc, frame), "trailing"...), nil},
		{"anmf-size-without-padding", riffFile(vp8x, animc, anmfWithoutPadding(t, bs.vp8l), frame), func(t *testing.T, a *Animation) {
			if len(a.Frames) != 2 {
				t.Fatalf("%d frames, want 2", len(a.Frames))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := DecodeAll(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			if a.Config.Width != 64 || a.Config.Height != 40 {
				t.Errorf("canvas %dx%d, want 64x40", a.Config.Width, a.Config.Height)
			}
			if tc.check != nil {
				tc.check(t, a)
			}
			checkCanvases(t, a)
			checkAllConfig(t, tc.data, a)
		})
	}
}

// TestDecodeAllInvalid checks the error that DecodeAll returns for
// animated files that break RFC 9649 or exceed the package's limits, and
// that DecodeAllConfig returns the same error for those that the headers
// settle.
func TestDecodeAllInvalid(t *testing.T) {
	bs := newTestBitstreams(t)
	const anim = vp8xAnimationFlag
	vp8x := vp8xChunk(anim, 64, 40)
	animc := animChunk(color.NRGBA{}, 0)
	frame := anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l)
	tiny := chunk{"VP8L", solidVP8L(2, 2, color.NRGBA{A: 0xff})}
	huge := chunk{"VP8L", solidVP8L(maxDimension, maxDimension, color.NRGBA{A: 0xff})}
	manyFrames := []chunk{vp8xChunk(anim, 2, 2), animc}
	for range maxFrames + 1 {
		manyFrames = append(manyFrames, anmfChunk(0, 0, 2, 2, 0, 0, tiny))
	}
	withSize := func(c chunk, n int) []byte {
		// A file whose last chunk is c with its Chunk Size set to n.
		data := riffFile(vp8x, animc, c)
		binary.LittleEndian.PutUint32(data[len(data)-len(c.data)-len(c.data)%2-4:], uint32(n))
		return data
	}

	withRIFFSize := func(data []byte, delta int) []byte {
		// The file with its RIFF File Size changed by delta.
		binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8+delta))
		return data
	}

	// Only decoding a frame finds the error in these, so DecodeAllConfig
	// does not report it.
	inBitstream := map[string]bool{"frame-bitstream": true}

	var formatError FormatError
	var unsupported UnsupportedError
	for _, tc := range []struct {
		name string
		data []byte
		want any
	}{
		{"no-anim", riffFile(vp8x, frame), &formatError},
		{"anim-after-frame", riffFile(vp8x, frame, animc), &formatError},
		{"no-chunks-after-vp8x", riffFile(vp8x), &formatError},
		{"no-frames", riffFile(vp8x, animc), &formatError},
		{"no-frames-only-metadata", riffFile(vp8x, animc, chunk{"EXIF", []byte("exif")}), &formatError},
		{"two-anim", riffFile(vp8x, animc, animc, frame), &formatError},
		{"anim-too-short", riffFile(vp8x, chunk{"ANIM", make([]byte, 5)}, frame), &formatError},
		{"top-level-vp8l", riffFile(vp8x, animc, frame, bs.vp8l), &formatError},
		{"top-level-alph", riffFile(vp8x, animc, bs.alph, frame), &formatError},
		{"anmf-too-short", riffFile(vp8x, animc, chunk{"ANMF", make([]byte, 15)}), &formatError},
		{"frame-outside-x", riffFile(vp8x, animc, anmfChunk(36, 0, 30, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-outside-y", riffFile(vp8x, animc, anmfChunk(0, 22, 30, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-outside-far", riffFile(vp8x, animc, anmfChunk(1<<25-2, 0, 30, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-larger-than-canvas", riffFile(vp8xChunk(anim, 30, 20), animc, anmfChunk(0, 0, 30, 21, 0, 0, bs.vp8l)), &formatError},
		{"frame-without-bitstream", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0)), &formatError},
		{"frame-only-alph", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.alph)), &formatError},
		{"frame-two-alph", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.alph, bs.alph, bs.vp8)), &formatError},
		{"frame-alph-after-bitstream", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8, bs.alph)), &formatError},
		{"frame-two-bitstreams", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8, bs.vp8l)), &formatError},
		{"frame-vp8-size-mismatch", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 22, 0, 0, bs.vp8)), &formatError},
		{"frame-vp8l-size-mismatch", riffFile(vp8x, animc, anmfChunk(0, 0, 32, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-raw-alph-too-short", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, chunk{"ALPH", make([]byte, 600)}, bs.vp8)), &formatError},
		{"frame-bitstream", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, chunk{"VP8L", append(bytes.Clone(bs.vp8l.data[:vp8lHeaderSize]), bytes.Repeat([]byte{0xff}, 64)...)})), &formatError},
		{"subchunk-beyond-anmf", withSize(anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l), anmfHeaderSize+20), &formatError},
		{"subchunk-header-beyond-anmf", withSize(anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l), anmfHeaderSize+4), &formatError},
		{"anmf-odd-size-cuts-subchunk", withSize(anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l, chunk{"ABCD", nil}), len(frame.data)+5), &formatError},
		{"anmf-padding-beyond-riff", withRIFFSize(riffFile(vp8x, animc, anmfWithoutPadding(t, bs.vp8l)), -1), &formatError},
		{"canvas-too-wide", riffFile(vp8xChunk(anim, maxDimension+1, 40), animc, frame), &unsupported},
		{"too-many-frames", riffFile(manyFrames...), &unsupported},
		{"too-many-pixels", riffFile(vp8xChunk(anim, maxDimension, maxDimension), animc,
			anmfChunk(0, 0, maxDimension, maxDimension, 0, 0, huge), anmfChunk(0, 0, 2, 2, 0, 0, tiny)), &unsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeAll(bytes.NewReader(tc.data))
			if !errors.As(err, tc.want) {
				t.Errorf("DecodeAll error = %v (%T), want %T", err, err, tc.want)
			}
			_, cerr := DecodeAllConfig(bytes.NewReader(tc.data))
			if inBitstream[tc.name] {
				if cerr != nil {
					t.Errorf("DecodeAllConfig error = %v, want nil", cerr)
				}
			} else if cerr != err {
				t.Errorf("DecodeAllConfig error = %v, want %v as from DecodeAll", cerr, err)
			}
			if _, err := Decode(bytes.NewReader(tc.data)); !errors.As(err, &unsupported) {
				t.Errorf("Decode error = %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestDecodeAllTruncated checks that every proper prefix of an animated
// file returns io.ErrUnexpectedEOF from DecodeAll and DecodeAllConfig,
// and that an error from the reader is returned as is.
func TestDecodeAllTruncated(t *testing.T) {
	errRead := errors.New("read failed")
	s := imagetest.Sequences()[0]
	data := sequenceFile(t, &s, color.NRGBA{}, 0)
	for n := range len(data) {
		if _, err := DecodeAll(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAll of %d of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, len(data), err)
		}
		if _, err := DecodeAll(&errorReader{data[:n], errRead}); err != errRead {
			t.Errorf("DecodeAll failing after %d bytes: error = %v, want %v", n, err, errRead)
		}
		if _, err := DecodeAllConfig(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAllConfig of %d of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, len(data), err)
		}
		if _, err := DecodeAllConfig(&errorReader{data[:n], errRead}); err != errRead {
			t.Errorf("DecodeAllConfig failing after %d bytes: error = %v, want %v", n, err, errRead)
		}
	}
}

// TestDecodeAllMalformed feeds truncated and corrupted animated files to
// DecodeAll, which must return without panicking and, on failure, with
// one of the documented errors. Canvases must assemble whatever it
// returns.
func TestDecodeAllMalformed(t *testing.T) {
	for i, s := range imagetest.Sequences() {
		t.Run(s.Name, func(t *testing.T) {
			data := sequenceFile(t, &s, color.NRGBA{1, 2, 3, 4}, 0)
			variants := append(imagetest.Truncations(data), imagetest.Mutations(data, uint64(11+i), 300)...)
			for _, v := range variants {
				a, err := DecodeAll(bytes.NewReader(v))
				if err != nil {
					checkDecodeError(t, err)
					continue
				}
				// A corrupted canvas size can be large while the
				// frames stay small.
				if a.Config.Width*a.Config.Height <= fuzzMaxPixels {
					for range a.Canvases() {
					}
				}
			}
		})
	}
}

// TestDecodeAllAllocation checks that DecodeAll allocates in proportion
// to the input and the frames, not to sizes in the headers: an 'ANMF'
// chunk that claims 4 GB, frames that claim more pixels than the limit,
// and many tiny frames on the largest canvas.
func TestDecodeAllAllocation(t *testing.T) {
	const side = maxDimension
	vp8x := vp8xChunk(vp8xAnimationFlag, side, side)
	animc := animChunk(color.NRGBA{}, 0)
	huge := chunk{"VP8L", solidVP8L(side, side, color.NRGBA{A: 0xff})}
	tiny := chunk{"VP8L", solidVP8L(2, 2, color.NRGBA{R: 0xff, A: 0xff})}
	claim := riffFile(vp8x, animc)
	binary.LittleEndian.PutUint32(claim[4:], maxRIFFSize)
	claim = cat(claim, []byte("ANMF"), le32(maxRIFFSize-64), make([]byte, 64))
	tinyFrames := []chunk{vp8x, animc}
	for i := range 1000 {
		tinyFrames = append(tinyFrames, anmfChunk(2*i, 2*i, 2, 2, 0, 0, tiny))
	}

	for _, tc := range []struct {
		name string
		data []byte
		want error // nil for success
	}{
		{"anmf-claims-4gb", claim, io.ErrUnexpectedEOF},
		{"pixels-over-limit", riffFile(vp8x, animc, anmfChunk(0, 0, side, side, 0, 0, huge), anmfChunk(0, 0, side, side, 0, 0, huge)), UnsupportedError("")},
		{"tiny-frames-on-large-canvas", riffFile(tinyFrames...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			a, err := DecodeAll(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			switch tc.want.(type) {
			case nil:
				if err != nil {
					t.Fatal(err)
				}
				if len(a.Frames) != 1000 {
					t.Errorf("%d frames, want 1000", len(a.Frames))
				}
			case UnsupportedError:
				var unsupported UnsupportedError
				if !errors.As(err, &unsupported) {
					t.Errorf("DecodeAll error = %v, want an UnsupportedError", err)
				}
			default:
				if err != tc.want {
					t.Errorf("DecodeAll error = %v, want %v", err, tc.want)
				}
			}
			// Decoding a frame allocates a few kilobytes beside its
			// pixels, but nothing in proportion to the canvas, which
			// would take a gigabyte.
			budget := uint64(1 << 20)
			if a != nil {
				budget += uint64(len(a.Frames)) * 16 << 10
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > budget {
				t.Errorf("DecodeAll allocated %d bytes for a %d-byte file, want at most %d", n, len(tc.data), budget)
			}
		})
	}
}

// TestDecodeAllConfigAllocation checks that DecodeAllConfig allocates a
// fixed amount whatever the headers declare: an 'ANMF' chunk that claims
// 4 GB, frames that claim more pixels than the limit, many tiny frames on
// the largest canvas, and a few hundred bytes that declare frames as
// large as the limit, which DecodeAll would take a gigabyte to hold.
func TestDecodeAllConfigAllocation(t *testing.T) {
	const side = maxDimension
	vp8x := vp8xChunk(vp8xAnimationFlag, side, side)
	animc := animChunk(color.NRGBA{}, 0)
	huge := chunk{"VP8L", solidVP8L(side, side, color.NRGBA{A: 0xff})}
	half := chunk{"VP8L", solidVP8L(side, side/2, color.NRGBA{A: 0xff})}
	tiny := chunk{"VP8L", solidVP8L(2, 2, color.NRGBA{R: 0xff, A: 0xff})}
	claim := riffFile(vp8x, animc)
	binary.LittleEndian.PutUint32(claim[4:], maxRIFFSize)
	claim = cat(claim, []byte("ANMF"), le32(maxRIFFSize-64), make([]byte, 64))
	tinyFrames := []chunk{vp8x, animc}
	for i := range 1000 {
		tinyFrames = append(tinyFrames, anmfChunk(2*i, 2*i, 2, 2, 0, 0, tiny))
	}

	for _, tc := range []struct {
		name string
		data []byte
		want AnimationConfig // with err nil
		err  error
	}{
		{"anmf-claims-4gb", claim, AnimationConfig{}, io.ErrUnexpectedEOF},
		{"pixels-over-limit", riffFile(vp8x, animc, anmfChunk(0, 0, side, side, 0, 0, huge), anmfChunk(0, 0, side, side, 0, 0, huge)), AnimationConfig{}, UnsupportedError("")},
		{"tiny-frames-on-large-canvas", riffFile(tinyFrames...), AnimationConfig{Frames: 1000, FramePixels: 4000}, nil},
		{"frames-at-the-limit", riffFile(vp8x, animc, anmfChunk(0, 0, side, side/2, 0, 0, half), anmfChunk(0, 0, side, side/2, 0, 0, half), anmfChunk(0, 0, side, 1, 0, 0, chunk{"VP8L", solidVP8L(side, 1, color.NRGBA{A: 0xff})})),
			AnimationConfig{Frames: 3, FramePixels: side * side}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := DecodeAllConfig(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			switch tc.err.(type) {
			case nil:
				if err != nil {
					t.Fatal(err)
				}
				tc.want.Config = image.Config{ColorModel: color.NRGBAModel, Width: side, Height: side}
				if c != tc.want {
					t.Errorf("DecodeAllConfig = %+v, want %+v", c, tc.want)
				}
			case UnsupportedError:
				var unsupported UnsupportedError
				if !errors.As(err, &unsupported) {
					t.Errorf("DecodeAllConfig error = %v, want an UnsupportedError", err)
				}
			default:
				if err != tc.err {
					t.Errorf("DecodeAllConfig error = %v, want %v", err, tc.err)
				}
			}
			if raceEnabled {
				// Skipping a chunk then allocates whenever the race
				// detector drops io.Discard's pooled buffer.
				return
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
				t.Errorf("DecodeAllConfig allocated %d bytes for a %d-byte file", n, len(tc.data))
			}
			// Nor does the number of allocations grow with the number
			// of frames or chunks.
			if n := testing.AllocsPerRun(1, func() { _, _ = DecodeAllConfig(bytes.NewReader(tc.data)) }); n > 16 {
				t.Errorf("DecodeAllConfig made %v allocations for a %d-byte file", n, len(tc.data))
			}
		})
	}
}

// TestCanvases checks Canvases on animations built in memory: every pair
// of source and canvas alpha blended, frames partly outside the canvas or
// without an image, a frame type that DecodeAll does not return, and an
// iteration stopped early.
func TestCanvases(t *testing.T) {
	// The first frame sets the canvas alpha to y and the second, blended
	// onto it, has alpha x, with colours that vary across both.
	dst := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	src := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			dst.SetNRGBA(x, y, color.NRGBA{uint8(x * 7), uint8(y * 3), uint8(x ^ y), uint8(y)})
			src.SetNRGBA(x, y, color.NRGBA{uint8(y * 5), uint8(x * 11), uint8(x + y), uint8(x)})
		}
	}
	a := &Animation{Config: image.Config{ColorModel: color.NRGBAModel, Width: 256, Height: 256}, Frames: []Frame{
		{Image: dst, Blend: BlendOverwrite},
		{Image: src},
	}}
	checkCanvases(t, a)

	gray := image.NewGray(image.Rect(-4, -4, 8, 8))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 9)
	}
	a = &Animation{Config: image.Config{Width: 6, Height: 5}, Frames: []Frame{
		{Image: gray, Dispose: DisposalBackground},
		{},
		{Image: gradient(10, 10, 0x80), Blend: BlendOverwrite},
	}}
	checkCanvases(t, a)

	// A canvas size that image.Rect canonicalizes.
	for range (&Animation{Config: image.Config{Width: -3, Height: 2}, Frames: []Frame{{Image: gray}}}).Canvases() {
	}

	n := 0
	for i := range a.Canvases() {
		n++
		if i == 1 {
			break
		}
	}
	if n != 2 {
		t.Errorf("Canvases yielded %d canvases after a break at the second", n)
	}
}

// FuzzDecodeAll checks that DecodeAll and DecodeAllConfig neither panic
// nor return undocumented errors, that DecodeAllConfig returns the error
// that DecodeAll returns for the headers and otherwise describes what
// DecodeAll returns, that the frames are of the types that Decode returns
// and inside the canvas, and that Canvases assembles them. As in
// FuzzDecode, only files within a pixel budget are decoded, which
// DecodeAllConfig reports, as a server would check it.
func FuzzDecodeAll(f *testing.F) {
	for _, s := range imagetest.Sequences() {
		f.Add(sequenceFile(f, &s, color.NRGBA{1, 2, 3, 4}, 2))
	}
	for _, seed := range stillSeeds(f) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, cerr := DecodeAllConfig(bytes.NewReader(data))
		if cerr == nil && c.FramePixels > fuzzMaxPixels {
			return
		}
		a, err := DecodeAll(bytes.NewReader(data))
		if cerr != nil {
			checkDecodeError(t, cerr)
			if err != cerr {
				t.Fatalf("DecodeAllConfig error = %v, DecodeAll error = %v", cerr, err)
			}
			return
		}
		if err != nil {
			checkDecodeError(t, err)
			return
		}
		if want := allConfigOf(a); c != want {
			t.Fatalf("DecodeAllConfig = %+v, DecodeAll returned %+v", c, want)
		}
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		if len(a.Frames) == 0 {
			t.Fatal("DecodeAll returned no frames")
		}
		for i, f := range a.Frames {
			if b := f.Image.Bounds(); b.Empty() || !b.In(canvas) || b.Min.X%2 != 0 || b.Min.Y%2 != 0 {
				t.Fatalf("frame %d has bounds %v on the %v canvas", i, b, canvas)
			}
			switch f.Image.(type) {
			case *image.YCbCr, *image.NYCbCrA, *image.NRGBA:
			default:
				t.Fatalf("frame %d decoded to %T", i, f.Image)
			}
		}
		if canvas.Dx()*canvas.Dy() <= fuzzMaxPixels {
			n := 0
			for range a.Canvases() {
				n++
			}
			if n != len(a.Frames) {
				t.Fatalf("Canvases yielded %d canvases for %d frames", n, len(a.Frames))
			}
		}
	})
}
