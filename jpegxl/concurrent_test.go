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

package jpegxl

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"slices"
	"sync"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestConcurrentUse runs Encode, Decode, DecodeConfig, DecodeAll,
// RecompressJPEG and ReconstructJPEG from several goroutines at once on
// the same images and files, and checks that each call gives the result
// that a call on its own gives. The files are those that Encode writes of
// a greyscale image losslessly, of an RGB one lossily and losslessly, and
// of a translucent one of 16 bits lossily with Exif and XMP, which the
// container holds at level 10, so that both the bare codestream and the
// container are read, and VarDCT and Modular frames are decoded; and the
// JPEG file that image/jpeg writes of the RGB image is recompressed and
// reconstructed. The images are small because the encoders are slow
// under the race detector. The package keeps no mutable state between
// calls, which `go test -race` checks here.
func TestConcurrentUse(t *testing.T) {
	rgb := corpusImage(t, "odd-17x13")
	jobs := []useJob{
		{src: corpusImage(t, "gradient-gray-vertical"), o: &Options{Lossless: true}},
		{src: rgb, jpeg: testJPEG(t, rgb)},
		{src: rgb, o: &Options{Lossless: true}},
		{src: translucentImage(rgb), o: &Options{Exif: append(slices.Clip(exifLittleEndian), 0, 0, 0, 0), XMP: []byte("<x:xmpmeta/>")}},
	}
	for i := range jobs {
		j := &jobs[i]
		var buf bytes.Buffer
		if err := Encode(&buf, j.src, j.o); err != nil {
			t.Fatal(err)
		}
		j.data = buf.Bytes()
		var err error
		if j.decoded, err = Decode(bytes.NewReader(j.data)); err != nil {
			t.Fatal(err)
		}
		if j.config, err = DecodeConfig(bytes.NewReader(j.data)); err != nil {
			t.Fatal(err)
		}
		if j.all, err = DecodeAll(bytes.NewReader(j.data)); err != nil {
			t.Fatal(err)
		}
		if j.jpeg != nil {
			var out bytes.Buffer
			if err := RecompressJPEG(&out, bytes.NewReader(j.jpeg)); err != nil {
				t.Fatal(err)
			}
			j.recompressed = out.Bytes()
		}
	}

	const workers = 4
	errs := make(chan error, workers*len(jobs))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for _, j := range jobs {
				if err := j.check(); err != nil {
					errs <- err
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

// corpusImage returns the image of the corpus with the given name.
func corpusImage(tb testing.TB, name string) image.Image {
	tb.Helper()
	for _, c := range imagetest.Corpus() {
		if c.Name == name {
			return c.Image
		}
	}
	tb.Fatalf("no corpus image %q", name)
	return nil
}

// translucentImage returns m as an *image.NRGBA64 whose alpha varies
// and whose samples are not 8-bit ones multiplied by 257, so that Encode
// codes it in 16 bits with an alpha channel.
func translucentImage(m image.Image) *image.NRGBA64 {
	b := m.Bounds()
	d := image.NewNRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBA64Model.Convert(m.At(x, y)).(color.NRGBA64)
			c.R ^= uint16(x)
			c.G ^= uint16(y)
			c.A = uint16(0x8000 + 0x701*x + y)
			d.SetNRGBA64(x, y, c)
		}
	}
	return d
}

// useJob is an image that TestConcurrentUse encodes with options o, the
// file data that Encode writes of it, and what a call on its own gives
// for that file; and a JPEG file, if not nil, and the file that
// RecompressJPEG writes of it.
type useJob struct {
	src     image.Image
	o       *Options
	data    []byte
	decoded image.Image
	config  image.Config
	all     *Animation

	jpeg, recompressed []byte
}

// check runs Encode on src, Decode, DecodeConfig, DecodeAll and
// DecodeGainMap on data, RecompressJPEG on jpeg and ReconstructJPEG on
// recompressed, and reports the first call whose result differs from the
// one recorded or, for ReconstructJPEG, from jpeg. The files have no gain
// map, so DecodeGainMap returns the base image and HDR returns
// ErrNoGainMap.
func (j *useJob) check() error {
	var buf bytes.Buffer
	if err := Encode(&buf, j.src, j.o); err != nil {
		return err
	}
	if !bytes.Equal(buf.Bytes(), j.data) {
		return errors.New("concurrent Encode wrote a different file")
	}
	m, err := Decode(bytes.NewReader(j.data))
	if err != nil {
		return err
	}
	if !sameSamples(m, j.decoded) {
		return errors.New("concurrent Decode returned different samples")
	}
	c, err := DecodeConfig(bytes.NewReader(j.data))
	if err != nil {
		return err
	}
	if c != j.config {
		return fmt.Errorf("concurrent DecodeConfig returned %+v, want %+v", c, j.config)
	}
	a, err := DecodeAll(bytes.NewReader(j.data))
	if err != nil {
		return err
	}
	if err := sameAnimation(a, j.all); err != nil {
		return fmt.Errorf("concurrent DecodeAll: %v", err)
	}
	g, err := DecodeGainMap(bytes.NewReader(j.data))
	if err != nil {
		return err
	}
	if g.GainMap != nil || g.GainMapError != nil || !sameSamples(g.Base, j.decoded) {
		return errors.New("concurrent DecodeGainMap differed")
	}
	if _, err := g.HDR(1); err != ErrNoGainMap {
		return fmt.Errorf("concurrent HDR: %v", err)
	}
	if j.jpeg != nil {
		buf.Reset()
		if err := RecompressJPEG(&buf, bytes.NewReader(j.jpeg)); err != nil {
			return err
		}
		if !bytes.Equal(buf.Bytes(), j.recompressed) {
			return errors.New("concurrent RecompressJPEG wrote a different file")
		}
		buf.Reset()
		if err := ReconstructJPEG(&buf, bytes.NewReader(j.recompressed)); err != nil {
			return err
		}
		if !bytes.Equal(buf.Bytes(), j.jpeg) {
			return errors.New("concurrent ReconstructJPEG wrote another JPEG file")
		}
	}
	return nil
}

// sameAnimation returns an error describing the first difference between
// a and b.
func sameAnimation(a, b *Animation) error {
	switch {
	case a.Config != b.Config:
		return fmt.Errorf("config %+v, want %+v", a.Config, b.Config)
	case a.LoopCount != b.LoopCount:
		return fmt.Errorf("loop count %d, want %d", a.LoopCount, b.LoopCount)
	case !bytes.Equal(a.ICCProfile, b.ICCProfile) || !bytes.Equal(a.Exif, b.Exif) || !bytes.Equal(a.XMP, b.XMP):
		return errors.New("different metadata")
	case len(a.Frames) != len(b.Frames):
		return fmt.Errorf("%d frames, want %d", len(a.Frames), len(b.Frames))
	}
	for i, f := range a.Frames {
		if f.Duration != b.Frames[i].Duration || !sameSamples(f.Image, b.Frames[i].Image) {
			return fmt.Errorf("frame %d differs", i)
		}
	}
	return nil
}
