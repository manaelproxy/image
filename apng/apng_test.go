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

package apng

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"sync"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

// sequenceAnimation returns the fixture of s, in 8-bit RGBA, played plays
// times. When hidden is set, the default image is a separate image, not
// part of the animation; otherwise it is the first frame, which covers the
// canvas in every sequence. Durations are coded in milliseconds.
func sequenceAnimation(t testing.TB, s *imagetest.Sequence, hidden bool, plays uint32) *animation {
	t.Helper()
	a := &animation{f: rgba8, width: uint32(s.Width), height: uint32(s.Height), plays: plays, split: 2}
	for _, f := range s.Frames {
		fr := frame{m: f.Image, delayNum: uint16(f.DurationMS), delayDen: 1000}
		if f.Overwrite {
			fr.blend = 0
		} else {
			fr.blend = 1
		}
		if f.DisposeBackground {
			fr.dispose = 1
		}
		a.frames = append(a.frames, fr)
	}
	if hidden {
		a.hidden = gradient(s.Width, s.Height)
	} else if a.frames[0].m.Bounds() != image.Rect(0, 0, s.Width, s.Height) {
		t.Fatalf("%s: frame 0 does not cover the canvas", s.Name)
	}
	return a
}

// gradient returns a w × h translucent gradient.
func gradient(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 0x80, uint8(0x40 + x%0x80)})
		}
	}
	return m
}

// samePixels reports an error unless a and b have the same bounds and
// the same non-premultiplied 16-bit colour at every pixel.
func samePixels(a, b image.Image) error {
	if a.Bounds() != b.Bounds() {
		return fmt.Errorf("bounds %v, want %v", a.Bounds(), b.Bounds())
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ca, cb := nrgba64At(a, x, y), nrgba64At(b, x, y)
			if ca != cb {
				return fmt.Errorf("pixel (%d,%d) is %v, want %v", x, y, ca, cb)
			}
		}
	}
	return nil
}

// configOf returns what DecodeAllConfig should report for a.
func configOf(a *Animation) AnimationConfig {
	c := AnimationConfig{Config: a.Config, Frames: len(a.Frames)}
	b := a.Default.Bounds()
	c.FramePixels = b.Dx() * b.Dy()
	for i, f := range a.Frames {
		if i == 0 && a.DefaultIsFrame {
			continue
		}
		b := f.Image.Bounds()
		c.FramePixels += b.Dx() * b.Dy()
	}
	return c
}

// decode decodes data with DecodeAll and checks that DecodeAllConfig
// describes the result.
func decode(t *testing.T, data []byte) *Animation {
	t.Helper()
	a, err := DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	c, err := DecodeAllConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAllConfig: %v", err)
	}
	if want := configOf(a); c != want {
		t.Fatalf("DecodeAllConfig = %+v, DecodeAll returned %+v", c, want)
	}
	return a
}

// canvases collects copies of the canvases of a.
func canvases(a *Animation) []image.Image {
	var out []image.Image
	for _, c := range a.Canvases() {
		switch c := c.(type) {
		case *image.NRGBA:
			out = append(out, &image.NRGBA{Pix: bytes.Clone(c.Pix), Stride: c.Stride, Rect: c.Rect})
		case *image.NRGBA64:
			out = append(out, &image.NRGBA64{Pix: bytes.Clone(c.Pix), Stride: c.Stride, Rect: c.Rect})
		}
	}
	return out
}

// solid returns an image of r whose pixels are all c.
func solid(r image.Rectangle, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// paletteChunks returns a PLTE chunk of n entries, and a tRNS chunk of
// the first n/2 alphas when trns is set.
func paletteChunks(n int, trns bool) ([]chunk, color.Palette) {
	var plte, alpha []byte
	var p color.Palette
	for i := range n {
		c := color.NRGBA{uint8(i * 37), uint8(255 - i*11), uint8(i * 5), 0xff}
		if trns && i < n/2 {
			c.A = uint8(i * 255 / n)
			alpha = append(alpha, c.A)
		}
		plte = append(plte, c.R, c.G, c.B)
		p = append(p, c)
	}
	cs := []chunk{{typ: "PLTE", data: plte}}
	if trns {
		cs = append(cs, chunk{typ: "tRNS", data: alpha})
	}
	return cs, p
}

// patterned returns an image of r in format f: an *image.Paletted of p
// for indexed colour, and otherwise a pattern that varies every sample,
// grey for the greyscale types.
func patterned(r image.Rectangle, f format, p color.Palette, seed int) image.Image {
	if f.colorType == 3 {
		m := image.NewPaletted(r, p)
		for i := range m.Pix {
			m.Pix[i] = uint8((i*7 + seed) % len(p))
		}
		return m
	}
	m := image.NewNRGBA64(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			v := uint16((x*0x1357 + y*0x2468 + seed*0x0f0f) & 0xffff)
			c := color.NRGBA64{v, v ^ 0x5555, ^v, 0xffff - v/3}
			if f.colorType == 0 || f.colorType == 4 {
				c.G, c.B = c.R, c.R
			}
			if f.colorType == 0 || f.colorType == 2 {
				c.A = 0xffff
			}
			m.SetNRGBA64(x, y, c)
		}
	}
	return m
}

// translated returns an image whose pixel at p+q is m's at q.
func translated(m image.Image, p image.Point) image.Image {
	out := image.NewNRGBA64(m.Bounds().Add(p))
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.SetNRGBA64(x+p.X, y+p.Y, nrgba64At(m, x, y))
		}
	}
	return out
}

// TestDuration checks the delay fraction of Section 11.3.6.2.
func TestDuration(t *testing.T) {
	tests := []struct {
		num, den uint16
		want     time.Duration
	}{
		{0, 0, 0},
		{0, 1000, 0},
		{7, 0, 70 * time.Millisecond},
		{7, 100, 70 * time.Millisecond},
		{1, 3, 333333333 * time.Nanosecond},
		{2, 3, 666666667 * time.Nanosecond},
		{65535, 1, 65535 * time.Second},
		{1, 65535, 15259 * time.Nanosecond},
	}
	for _, tt := range tests {
		f := Frame{DelayNum: tt.num, DelayDen: tt.den}
		if got := f.Duration(); got != tt.want {
			t.Errorf("Duration of %d/%d = %v, want %v", tt.num, tt.den, got, tt.want)
		}
	}
}

// valid returns a small APNG datastream whose default image is hidden,
// with two frames, the second in two fdAT chunks.
func valid(t testing.TB) []byte {
	t.Helper()
	s := imagetest.Sequences()[0]
	fx := sequenceAnimation(t, &s, true, 0)
	fx.frames = fx.frames[:2]
	return fx.file(t)
}

// checkDecodeError reports an error unless err is one that DecodeAll and
// DecodeAllConfig document for malformed input.
func checkDecodeError(t *testing.T, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
		t.Errorf("error %v (%T) is not io.ErrUnexpectedEOF, a FormatError or an UnsupportedError", err, err)
	}
}

type iotestErrReader struct{ err error }

func (r iotestErrReader) Read([]byte) (int, error) { return 0, r.err }

// pix returns the pixels of a canvas that Canvases yields.
func pix(m image.Image) []byte {
	switch m := m.(type) {
	case *image.NRGBA:
		return m.Pix
	case *image.NRGBA64:
		return m.Pix
	}
	return nil
}

// TestConcurrentUse runs EncodeAll, DecodeAll and DecodeAllConfig from
// several goroutines at once on the same animations and datastreams, and
// Canvases on the same decoded animations, and checks that each call gives
// the result that a call on its own gives. The package keeps no mutable
// state between calls, which `go test -race` checks here.
func TestConcurrentUse(t *testing.T) {
	type job struct {
		src      *Animation
		data     []byte
		config   AnimationConfig
		decoded  *Animation
		canvases []image.Image
	}
	var srcs []*Animation
	for _, s := range imagetest.Sequences() {
		srcs = append(srcs, fromSequence(&s, false, 0), fromSequence(&s, true, 1))
	}
	// A 16-bit datastream, which Canvases assembles in an *image.NRGBA64,
	// with frames that EncodeAll converts.
	full, part := images(image.Rect(0, 0, 8, 6)), images(image.Rect(2, 1, 7, 5))
	srcs = append(srcs, &Animation{Config: image.Config{Width: 8, Height: 6}, DefaultIsFrame: true, Frames: []Frame{
		{Image: full["nrgba64-translucent"]},
		{Image: part["gray16"], Blend: BlendOver, Dispose: DisposalPrevious},
		{Image: part["paletted200"], Blend: BlendOver},
	}})
	var jobs []job
	for _, a := range srcs {
		data := encode(t, a, nil)
		d := decode(t, data)
		jobs = append(jobs, job{a, data, configOf(d), d, canvases(d)})
	}

	const workers = 4
	errs := make(chan error, workers*len(jobs)*4)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for _, j := range jobs {
				var buf bytes.Buffer
				if err := EncodeAll(&buf, j.src, nil); err != nil {
					errs <- err
				} else if !bytes.Equal(buf.Bytes(), j.data) {
					errs <- errors.New("concurrent EncodeAll wrote a different datastream")
				}
				if c, err := DecodeAllConfig(bytes.NewReader(j.data)); err != nil {
					errs <- err
				} else if c != j.config {
					errs <- fmt.Errorf("concurrent DecodeAllConfig = %+v, want %+v", c, j.config)
				}
				a, err := DecodeAll(bytes.NewReader(j.data))
				if err != nil {
					errs <- err
					continue
				}
				// The canvases of the animation decoded here, and of the one
				// that every goroutine shares.
				for _, a := range []*Animation{a, j.decoded} {
					for i, c := range a.Canvases() {
						if !bytes.Equal(pix(c), pix(j.canvases[i])) {
							errs <- fmt.Errorf("concurrent Canvases gave a different canvas %d", i)
							break
						}
					}
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
