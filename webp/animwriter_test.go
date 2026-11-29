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
	"errors"
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

// encodeAll encodes a with EncodeAll and o.
func encodeAll(t testing.TB, a *Animation, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, o); err != nil {
		t.Fatalf("EncodeAll: %v", err)
	}
	return buf.Bytes()
}

// sequenceAnimation returns an Animation of the frames of s as they are
// given, on s's canvas.
func sequenceAnimation(s *imagetest.Sequence, background color.NRGBA, loopCount int) *Animation {
	a := &Animation{
		Config:     image.Config{ColorModel: color.NRGBAModel, Width: s.Width, Height: s.Height},
		Background: background,
		LoopCount:  loopCount,
	}
	for _, f := range s.Frames {
		fr := Frame{Image: f.Image, Duration: time.Duration(f.DurationMS) * time.Millisecond}
		if f.Overwrite {
			fr.Blend = BlendOverwrite
		}
		if f.DisposeBackground {
			fr.Dispose = DisposalBackground
		}
		a.Frames = append(a.Frames, fr)
	}
	return a
}

// opaque reports whether every pixel of m has alpha 255.
func opaque(m image.Image) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// animationFile returns the file that EncodeAll should write for a and o:
// a 'VP8X' chunk with the Animation flag, and the Alpha flag when a frame
// has alpha, an 'ANIM' chunk, and an 'ANMF' chunk per frame holding the
// image data that Encode writes for the frame's image.
func animationFile(t testing.TB, a *Animation, o *Options) []byte {
	t.Helper()
	flags := byte(vp8xAnimationFlag)
	var frames []chunk
	for _, f := range a.Frames {
		if !opaque(f.Image) {
			flags |= vp8xAlphaFlag
		}
		var bits byte
		if f.Blend == BlendOverwrite {
			bits |= anmfBlendBit
		}
		if f.Dispose == DisposalBackground {
			bits |= anmfDisposeBit
		}
		b := f.Image.Bounds()
		ms := int(f.Duration.Round(time.Millisecond) / time.Millisecond)
		frames = append(frames, anmfChunk(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), ms, bits, stillChunks(t, f.Image, o)...))
	}
	cs := []chunk{vp8xChunk(flags, a.Config.Width, a.Config.Height), animChunk(a.Background, a.LoopCount)}
	return riffFile(append(cs, frames...)...)
}

// checkFrames checks the frames that DecodeAll returned against those of
// want, which were encoded with o: their rectangles, durations and
// methods, and their pixels, exactly when lossless, and otherwise as Decode
// returns the frame's image encoded on its own with o.
func checkFrames(t *testing.T, got, want *Animation, o *Options) {
	t.Helper()
	if got.Config.Width != want.Config.Width || got.Config.Height != want.Config.Height {
		t.Errorf("canvas %dx%d, want %dx%d", got.Config.Width, got.Config.Height, want.Config.Width, want.Config.Height)
	}
	if got.Background != want.Background || got.LoopCount != want.LoopCount {
		t.Errorf("Background %v, LoopCount %d, want %v, %d", got.Background, got.LoopCount, want.Background, want.LoopCount)
	}
	if len(got.Frames) != len(want.Frames) {
		t.Fatalf("%d frames, want %d", len(got.Frames), len(want.Frames))
	}
	for i, f := range got.Frames {
		w := want.Frames[i]
		if f.Image.Bounds() != w.Image.Bounds() {
			t.Errorf("frame %d: bounds %v, want %v", i, f.Image.Bounds(), w.Image.Bounds())
		}
		if f.Duration != w.Duration.Round(time.Millisecond) || f.Blend != w.Blend || f.Dispose != w.Dispose {
			t.Errorf("frame %d: %v, blend %d, dispose %d, want %v, %d, %d", i, f.Duration, f.Blend, f.Dispose, w.Duration, w.Blend, w.Dispose)
		}
		ref := w.Image
		if o == nil || !o.Lossless {
			var err error
			if ref, err = Decode(bytes.NewReader(encode(t, w.Image, o))); err != nil {
				t.Fatal(err)
			}
			if typeName(f.Image) != typeName(ref) {
				t.Errorf("frame %d: decoded to %s, as a still image to %s", i, typeName(f.Image), typeName(ref))
			}
		}
		if d, err := imagetest.Compare(f.Image, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
			t.Errorf("frame %d differs: %v %v", i, d, err)
		}
	}
}

// TestEncodeAllSequences encodes every sequence lossily and losslessly
// with EncodeAll, checks the file chunk by chunk, and decodes it with
// DecodeAll, which must return the frames as they were given. The
// canvases of a lossless sequence must be those of the source, and
// encoding the decoded animation again must write the same file.
func TestEncodeAllSequences(t *testing.T) {
	background := color.NRGBA{0x10, 0x20, 0x30, 0x80}
	for i, s := range imagetest.Sequences() {
		for name, o := range map[string]*Options{"default": nil, "q90": {Quality: 90}, "lossless": {Lossless: true}} {
			t.Run(s.Name+"/"+name, func(t *testing.T) {
				src := sequenceAnimation(&s, background, i)
				data := encodeAll(t, src, o)
				if want := animationFile(t, src, o); !bytes.Equal(data, want) {
					t.Errorf("EncodeAll wrote chunks %v, want %v", chunkIDs(t, data), chunkIDs(t, want))
				}
				a, err := DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				checkFrames(t, a, src, o)
				checkCanvases(t, a)
				if o == nil || !o.Lossless {
					return
				}
				want := s.Canvases()
				for j, c := range collectCanvases(t, a) {
					if d, err := imagetest.Compare(c, want[j], imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("canvas %d differs from the source's: %v %v", j, d, err)
					}
				}
				if again := encodeAll(t, a, o); !bytes.Equal(again, data) {
					t.Error("encoding the decoded animation again wrote a different file")
				}
			})
		}
	}
}

// chunkIDs returns the FourCCs and sizes of the chunks of data, for error
// messages.
func chunkIDs(t testing.TB, data []byte) []string {
	t.Helper()
	var ids []string
	for _, c := range chunksOf(t, data) {
		ids = append(ids, fmt.Sprintf("%s(%d)", c.id, len(c.data)))
	}
	return ids
}

// TestEncodeAllFields checks the fields of the 'VP8X', 'ANIM' and 'ANMF'
// chunks that EncodeAll writes, RFC 9649, Sections 2.7 and 2.7.1.1, and
// the rounding of durations to milliseconds.
func TestEncodeAllFields(t *testing.T) {
	sub := func(m *image.NRGBA, x, y int) *image.NRGBA {
		m.Rect = m.Rect.Add(image.Pt(x, y))
		return m
	}
	a := &Animation{
		Config:     image.Config{Width: 64, Height: 40},
		Background: color.NRGBA{0x33, 0x22, 0x11, 0x44},
		LoopCount:  0xffff,
		Frames: []Frame{
			{Image: gradient(64, 40, 0xff), Duration: maxFrameDuration*time.Millisecond + 499*time.Microsecond},
			{Image: sub(gradient(30, 20, 0xff), 34, 20), Duration: 1500 * time.Microsecond, Blend: BlendOverwrite, Dispose: DisposalBackground},
			{Image: sub(gradient(3, 1, 0xff), 0, 38), Duration: 1499 * time.Microsecond, Dispose: DisposalBackground},
			{Image: sub(gradient(1, 1, 0xff), 62, 0), Duration: 400 * time.Microsecond, Blend: BlendOverwrite},
		},
	}
	for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
		t.Run(name, func(t *testing.T) {
			cs := chunksOf(t, encodeAll(t, a, o))
			if len(cs) != 2+len(a.Frames) {
				t.Fatalf("%d chunks, want %d", len(cs), 2+len(a.Frames))
			}
			if want := vp8xChunk(vp8xAnimationFlag, 64, 40); cs[0].id != "VP8X" || !bytes.Equal(cs[0].data, want.data) {
				t.Errorf("first chunk %q % x, want VP8X % x", cs[0].id, cs[0].data, want.data)
			}
			if want := []byte{0x11, 0x22, 0x33, 0x44, 0xff, 0xff}; cs[1].id != "ANIM" || !bytes.Equal(cs[1].data, want) {
				t.Errorf("second chunk %q % x, want ANIM % x", cs[1].id, cs[1].data, want)
			}
			for i, want := range [][]byte{
				{0, 0, 0, 0, 0, 0, 63, 0, 0, 39, 0, 0, 0xff, 0xff, 0xff, 0},
				{17, 0, 0, 10, 0, 0, 29, 0, 0, 19, 0, 0, 2, 0, 0, anmfBlendBit | anmfDisposeBit},
				{0, 0, 0, 19, 0, 0, 2, 0, 0, 0, 0, 0, 1, 0, 0, anmfDisposeBit},
				{31, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, anmfBlendBit},
			} {
				c := cs[2+i]
				if c.id != "ANMF" || !bytes.Equal(c.data[:anmfHeaderSize], want) {
					t.Errorf("frame %d: chunk %q with header % x, want ANMF % x", i, c.id, c.data[:min(len(c.data), anmfHeaderSize)], want)
				}
				if len(c.data)%2 != 0 {
					t.Errorf("frame %d: ANMF payload of odd size %d", i, len(c.data))
				}
			}
		})
	}
}

// TestEncodeAllAlphaFlag checks that the Alpha flag of the 'VP8X' chunk is
// set exactly when a frame has alpha, in either format.
func TestEncodeAllAlphaFlag(t *testing.T) {
	for _, tc := range []struct {
		name   string
		alphas []uint8
		want   byte
	}{
		{"opaque", []uint8{0xff, 0xff}, vp8xAnimationFlag},
		{"one-translucent", []uint8{0xff, 0x80, 0xff}, vp8xAnimationFlag | vp8xAlphaFlag},
		{"transparent", []uint8{0}, vp8xAnimationFlag | vp8xAlphaFlag},
	} {
		for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				a := &Animation{Config: image.Config{Width: 16, Height: 8}}
				for _, alpha := range tc.alphas {
					a.Frames = append(a.Frames, Frame{Image: gradient(16, 8, alpha)})
				}
				data := encodeAll(t, a, o)
				if got := data[riffHeaderSize+chunkHeaderSize]; got != tc.want {
					t.Errorf("VP8X flags %#02x, want %#02x", got, tc.want)
				}
				if _, err := DecodeAll(bytes.NewReader(data)); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

// TestEncodeAllStill encodes the animation that DecodeAll returns for a
// still file, one frame covering the canvas, and decodes it again.
func TestEncodeAllStill(t *testing.T) {
	m := gradient(30, 20, 0x80)
	a, err := DecodeAll(bytes.NewReader(encode(t, m, &Options{Lossless: true})))
	if err != nil {
		t.Fatal(err)
	}
	o := &Options{Lossless: true}
	got, err := DecodeAll(bytes.NewReader(encodeAll(t, a, o)))
	if err != nil {
		t.Fatal(err)
	}
	checkFrames(t, got, a, o)
}

// TestEncodeAllInvalid checks that EncodeAll returns a FormatError, and
// writes nothing, for an animation that a WebP file cannot hold.
func TestEncodeAllInvalid(t *testing.T) {
	at := func(m *image.NRGBA, x, y int) *image.NRGBA {
		m.Rect = m.Rect.Add(image.Pt(x, y))
		return m
	}
	valid := func() *Animation {
		return &Animation{
			Config: image.Config{Width: 32, Height: 16},
			Frames: []Frame{{Image: gradient(32, 16, 0xff)}, {Image: at(gradient(8, 8, 0x80), 2, 4)}},
		}
	}
	for _, tc := range []struct {
		name   string
		change func(a *Animation) *Animation
	}{
		{"nil", func(*Animation) *Animation { return nil }},
		{"no-frames", func(a *Animation) *Animation { a.Frames = nil; return a }},
		{"empty-canvas", func(a *Animation) *Animation { a.Config.Width = 0; return a }},
		{"negative-canvas", func(a *Animation) *Animation { a.Config.Height = -16; return a }},
		{"canvas-too-wide", func(a *Animation) *Animation { a.Config.Width = maxDimension + 1; return a }},
		{"canvas-too-tall", func(a *Animation) *Animation { a.Config.Height = maxDimension + 1; return a }},
		{"negative-loop-count", func(a *Animation) *Animation { a.LoopCount = -1; return a }},
		{"loop-count-too-large", func(a *Animation) *Animation { a.LoopCount = maxLoopCount + 1; return a }},
		{"nil-image", func(a *Animation) *Animation { a.Frames[1].Image = nil; return a }},
		{"empty-image", func(a *Animation) *Animation { a.Frames[1].Image = image.NewNRGBA(image.Rect(2, 2, 2, 8)); return a }},
		{"frame-negative-offset", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), -2, 0); return a }},
		{"frame-past-right", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 26, 0); return a }},
		{"frame-past-bottom", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 0, 10); return a }},
		{"frame-larger-than-canvas", func(a *Animation) *Animation { a.Frames[0].Image = gradient(34, 16, 0xff); return a }},
		{"frame-larger-than-maximum", func(a *Animation) *Animation {
			a.Config.Width = maxDimension
			a.Frames[0].Image = image.NewNRGBA(image.Rect(0, 0, maxDimension+1, 1))
			return a
		}},
		{"odd-x", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 3, 4); return a }},
		{"odd-y", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 2, 5); return a }},
		{"negative-duration", func(a *Animation) *Animation { a.Frames[1].Duration = -time.Microsecond; return a }},
		{"duration-too-long", func(a *Animation) *Animation {
			a.Frames[1].Duration = maxFrameDuration*time.Millisecond + 500*time.Microsecond
			return a
		}},
		{"undefined-blend", func(a *Animation) *Animation { a.Frames[1].Blend = BlendOverwrite + 1; return a }},
		{"undefined-dispose", func(a *Animation) *Animation { a.Frames[0].Dispose = DisposalBackground + 1; return a }},
	} {
		for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				var buf bytes.Buffer
				err := EncodeAll(&buf, tc.change(valid()), o)
				var fe FormatError
				if !errors.As(err, &fe) {
					t.Errorf("EncodeAll error = %v (%T), want a FormatError", err, err)
				}
				if buf.Len() != 0 {
					t.Errorf("EncodeAll wrote %d bytes before failing", buf.Len())
				}
			})
		}
	}
	if err := EncodeAll(&bytes.Buffer{}, valid(), nil); err != nil {
		t.Errorf("EncodeAll of the valid animation: %v", err)
	}
}

// TestEncodeAllWriterError checks that an error from the writer is
// returned as is, wherever in the file it happens.
func TestEncodeAllWriterError(t *testing.T) {
	errWrite := errors.New("write failed")
	s := imagetest.Sequences()[2]
	a := sequenceAnimation(&s, color.NRGBA{}, 0)
	for _, o := range []*Options{nil, {Lossless: true}} {
		size := len(encodeAll(t, a, o))
		for _, n := range []int{0, 1, 12, 30, 50, size / 2, size - 1} {
			if err := EncodeAll(&failingWriter{n: n, err: errWrite}, a, o); err != errWrite {
				t.Errorf("EncodeAll(%+v) failing after %d bytes: error = %v, want %v", o, n, err, errWrite)
			}
		}
	}
}

// fuzzAnimation returns an animation on a canvas of cw × ch pixels with up
// to four frames read from data. Each frame takes a header of six bytes:
// the image kind and width; the frame offset, X and then Y, signed, so
// that a frame may lie outside the canvas or at odd coordinates; a byte
// that is the duration in milliseconds and holds the blending method in
// its top bit and the disposal method in the next; and n, after which come
// 4 × (n + 1) bytes of pixels for fuzzImage, or as many as are left.
func fuzzAnimation(cw, ch uint8, loopCount uint16, data []byte) *Animation {
	a := &Animation{
		Config:     image.Config{Width: int(cw)%64 + 1, Height: int(ch)%64 + 1},
		Background: color.NRGBA{cw, ch, uint8(loopCount), uint8(loopCount >> 8)},
		LoopCount:  int(loopCount),
	}
	for len(a.Frames) < 4 && len(data) >= 6 {
		h := data[:6]
		n := min(4*int(h[5])+4, len(data)-6)
		pix := data[6:][:n]
		data = data[6+n:]
		m := fuzzImage(h[0], int(h[1])%64+1, int(int8(h[2])), int(int8(h[3])), pix)
		if m == nil {
			continue
		}
		a.Frames = append(a.Frames, Frame{
			Image:    m,
			Duration: time.Duration(h[4]) * time.Millisecond,
			Blend:    BlendMethod(h[4] >> 7),
			Dispose:  DisposalMethod(h[4] >> 6 & 1),
		})
	}
	return a
}

// FuzzEncodeAll encodes animations of frames of each image type, size and
// offset with EncodeAll, in both formats, and checks the properties that
// EncodeAll documents: it succeeds exactly when every frame is inside the
// canvas at even coordinates, and then DecodeAll returns the frames as they
// were given, exactly when lossless and with alpha exact when lossy.
func FuzzEncodeAll(f *testing.F) {
	seed := func(kind, w, x, y, bits uint8, m *image.NRGBA) []byte {
		return append([]byte{kind, w - 1, x, y, bits, uint8(len(m.Pix)/4 - 1)}, m.Pix...)
	}
	f.Add(uint8(15), uint8(7), uint16(0), false, uint8(75), append(seed(0, 16, 0, 0, 100, gradient(16, 8, 0xff)), seed(0, 8, 4, 2, 0xc5, gradient(8, 4, 0x80))...))
	f.Add(uint8(31), uint8(31), uint16(3), true, uint8(50), append(seed(1, 8, 2, 2, 0x40, gradient(8, 8, 0x40)), seed(4, 9, 10, 20, 0x80, gradient(9, 4, 0x80))...))
	f.Add(uint8(9), uint8(9), uint16(1), false, uint8(90), seed(2, 10, 1, 0, 0, gradient(10, 2, 0xff)))
	f.Fuzz(func(t *testing.T, cw, ch uint8, loopCount uint16, lossless bool, quality uint8, data []byte) {
		a := fuzzAnimation(cw, ch, loopCount, data)
		valid := len(a.Frames) > 0
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		for _, f := range a.Frames {
			b := f.Image.Bounds()
			valid = valid && b.In(canvas) && b.Min.X%2 == 0 && b.Min.Y%2 == 0
		}
		o := &Options{Quality: int(quality), Lossless: lossless}
		var buf bytes.Buffer
		err := EncodeAll(&buf, a, o)
		if !valid {
			var fe FormatError
			if !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("EncodeAll of an invalid animation: error %v, %d bytes written", err, buf.Len())
			}
			return
		}
		if err != nil {
			t.Fatalf("EncodeAll: %v", err)
		}
		got, err := DecodeAll(&buf)
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		if got.Config.Width != a.Config.Width || got.Config.Height != a.Config.Height || got.Background != a.Background ||
			got.LoopCount != a.LoopCount || len(got.Frames) != len(a.Frames) {
			t.Fatalf("DecodeAll returned %+v, want %+v", got, a)
		}
		for i, f := range got.Frames {
			src := a.Frames[i]
			if f.Image.Bounds() != src.Image.Bounds() || f.Duration != src.Duration || f.Blend != src.Blend || f.Dispose != src.Dispose {
				t.Fatalf("frame %d: %v %v %d %d, want %v %v %d %d", i,
					f.Image.Bounds(), f.Duration, f.Blend, f.Dispose, src.Image.Bounds(), src.Duration, src.Blend, src.Dispose)
			}
			d, err := imagetest.Compare(f.Image, src.Image, imagetest.CompareOptions{IgnoreHiddenColor: !lossless})
			if err != nil {
				t.Fatal(err)
			}
			if lossless && d.Mismatched != 0 || d.MaxDelta[3] != 0 {
				t.Fatalf("frame %d, %T, lossless %v: decoded frame differs from the source: %v", i, src.Image, lossless, d)
			}
		}
	})
}
