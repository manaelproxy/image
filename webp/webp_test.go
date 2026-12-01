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
	"image"
	"image/color"
	"sync"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// gradient returns a w × h image with distinct colours and the alpha
// alpha.
func gradient(w, h int, alpha uint8) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(7 * x), uint8(11 * y), uint8(x * y), alpha})
		}
	}
	return m
}

// TestConcurrentUse runs Encode, Decode, DecodeConfig, DecodeAll and
// EncodeAll from several goroutines at once on the same source images and
// files, and checks that each call gives the result that a call on its own
// gives. The package keeps no mutable state between calls, which `go test
// -race` checks here.
func TestConcurrentUse(t *testing.T) {
	type job struct {
		src  image.Image
		o    *Options
		want []byte
	}
	var jobs []job
	for _, c := range imagetest.Corpus()[:4] {
		for _, o := range []*Options{nil, {Lossless: true}} {
			jobs = append(jobs, job{c.Image, o, encode(t, c.Image, o)})
		}
	}
	seq := imagetest.Sequences()[2]
	anim := sequenceFile(t, &seq, color.NRGBA{}, 0)
	a, err := DecodeAll(bytes.NewReader(anim))
	if err != nil {
		t.Fatal(err)
	}
	canvases := collectCanvases(t, a)
	lossless := &Options{Lossless: true}
	encoded := encodeAll(t, a, lossless)

	const workers = 4
	errs := make(chan error, workers*(len(jobs)+len(canvases)+1))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for _, j := range jobs {
				var buf bytes.Buffer
				if err := Encode(&buf, j.src, j.o); err != nil {
					errs <- err
					continue
				}
				if !bytes.Equal(buf.Bytes(), j.want) {
					errs <- errors.New("concurrent Encode wrote a different file")
				}
				if _, err := DecodeConfig(bytes.NewReader(j.want)); err != nil {
					errs <- err
				}
				if _, err := Decode(bytes.NewReader(j.want)); err != nil {
					errs <- err
				}
			}
			a, err := DecodeAll(bytes.NewReader(anim))
			if err != nil {
				errs <- err
				return
			}
			for i, c := range a.Canvases() {
				if !bytes.Equal(c.Pix, canvases[i].Pix) {
					errs <- errors.New("concurrent DecodeAll and Canvases gave a different canvas")
				}
			}
			var buf bytes.Buffer
			if err := EncodeAll(&buf, a, lossless); err != nil {
				errs <- err
			} else if !bytes.Equal(buf.Bytes(), encoded) {
				errs <- errors.New("concurrent EncodeAll wrote a different file")
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
