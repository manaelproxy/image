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

package png

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdpng "image/png"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/pngtest"
)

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

// checkAnimationMetadata checks that a holds the ICC profile, Exif and XMP given,
// and nil for each that is empty.
func checkAnimationMetadata(t *testing.T, a *Animation, icc, exif, xmp []byte) {
	t.Helper()
	for _, item := range []struct {
		name      string
		got, want []byte
	}{{"ICC profile", a.Color.ICCProfile, icc}, {"Exif", a.Exif, exif}, {"XMP", a.XMP, xmp}} {
		if len(item.want) == 0 && item.got == nil || len(item.want) != 0 && bytes.Equal(item.got, item.want) {
			continue
		}
		if len(item.got) > 64 || len(item.want) > 64 {
			t.Fatalf("%s of %d bytes, want %d bytes", item.name, len(item.got), len(item.want))
		}
		t.Fatalf("%s %q, want %q", item.name, item.got, item.want)
	}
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
	fx := pngtest.SequenceAnimation(&s, true, 0)
	fx.Frames = fx.Frames[:2]
	return fx.File()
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

func opaqueCopy(m *image.NRGBA64) *image.NRGBA64 {
	out := image.NewNRGBA64(m.Rect)
	copy(out.Pix, m.Pix)
	for i := 6; i < len(out.Pix); i += 8 {
		out.Pix[i], out.Pix[i+1] = 0xff, 0xff
	}
	return out
}

func TestSpace(t *testing.T) {
	ri := intent(Perceptual)
	tests := []struct {
		name  string
		color Color
		p     Primaries
		t     Transfer
		err   error
	}{
		{"none", Color{}, BT709, TransferSRGB, nil},
		{"BT.2100 PQ", Color{CICP: &CICP{9, 16, 0, true}}, BT2100, TransferPQ, nil},
		{"BT.2100 HLG", Color{CICP: &CICP{9, 18, 0, true}}, BT2100, TransferHLG, nil},
		{"BT.709 PQ", Color{CICP: &CICP{1, 16, 0, true}}, BT709, TransferPQ, nil},
		{"Display P3", Color{CICP: &CICP{12, 13, 0, true}}, DisplayP3, TransferSRGB, nil},
		{"cICP over the rest", Color{CICP: &CICP{9, 16, 0, true}, ICCProfile: testICC, SRGB: ri, Gamma: 45455, Chromaticities: chrm}, BT2100, TransferPQ, nil},
		{"sRGB over gAMA and cHRM", Color{SRGB: ri, Gamma: 100000, Chromaticities: bt2020}, BT709, TransferSRGB, nil},
		{"iCCP", Color{ICCProfile: testICC, SRGB: ri}, 0, 0, UnsupportedError("")},
		{"gAMA", Color{Gamma: 45455}, 0, 0, UnsupportedError("")},
		{"cHRM", Color{Chromaticities: chrm}, 0, 0, UnsupportedError("")},
		{"narrow range", Color{CICP: &CICP{9, 16, 0, false}}, 0, 0, UnsupportedError("")},
		{"BT.709 transfer", Color{CICP: &CICP{1, 1, 0, true}}, 0, 0, UnsupportedError("")},
		{"linear", Color{CICP: &CICP{1, 8, 0, true}}, 0, 0, UnsupportedError("")},
		{"unknown primaries", Color{CICP: &CICP{2, 16, 0, true}}, 0, 0, UnsupportedError("")},
		{"matrix", Color{CICP: &CICP{9, 16, 9, true}}, 0, 0, FormatError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, tf, err := tt.color.Space()
			if p != tt.p || tf != tt.t || reflect.TypeOf(err) != reflect.TypeOf(tt.err) {
				t.Errorf("Space() = %v, %v, %v, want %v, %v, %T", p, tf, err, tt.p, tt.t, tt.err)
			}
		})
	}
}

func TestLinear(t *testing.T) {
	b, _ := testFile(pngtest.Format{ColorType: 6, Depth: 16}, false, hlgChunk)
	m := decodeHDR(t, b)
	checkLinear(t, m)
	l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	// Alpha is dropped: the colour of each pixel is taken as stored.
	want, err := hdrcolor.FromHLG(opaqueCopy(m.Pixels.(*image.NRGBA64)), hdrcolor.BT2100, ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l.Pix, want.Pix) {
		t.Error("Linear of an image with alpha is not that of its colour")
	}
	for _, bad := range [][2]float64{{0, 1000}, {203, 0}, {203, 1e8}} {
		if _, err := m.Linear(bad[0], bad[1]); err == nil {
			t.Errorf("Linear(%g, %g) succeeded", bad[0], bad[1])
		}
	}
	if _, err := (&HDRImage{}).Linear(ReferenceWhite, DefaultHLGPeak); err == nil {
		t.Error("Linear of an HDRImage without pixels succeeded")
	}
	m.Color = Color{ICCProfile: testICC}
	if _, err := m.Linear(ReferenceWhite, DefaultHLGPeak); reflect.TypeOf(err) != reflect.TypeOf(UnsupportedError("")) {
		t.Errorf("Linear with an ICC profile returned %v, want an UnsupportedError", err)
	}
	// An SDR image has the same linear rendition as image/png's pixels in
	// sRGB, whatever its bit depth.
	sdr, _ := testFile(pngtest.Format{ColorType: 3, Depth: 2}, true, srgbChunk)
	checkLinear(t, decodeHDR(t, sdr))
}

// TestLinearPQRamp checks every 16-bit PQ code value against the EOTF of
// ITU-R BT.2100, Table 4, and that high bit depth alone is not HDR.
func TestLinearPQRamp(t *testing.T) {
	g := image.NewGray16(image.Rect(0, 0, 256, 256))
	for i := range 65536 {
		g.SetGray16(i%256, i/256, color.Gray16{uint16(i)})
	}
	var buf bytes.Buffer
	if err := stdpng.Encode(&buf, g); err != nil {
		t.Fatal(err)
	}
	sdr := decodeHDR(t, buf.Bytes())
	if _, tf, _ := sdr.Color.Space(); tf.HDR() {
		t.Errorf("a 16-bit image without colour chunks is %v, want SDR", tf)
	}
	b := pngtest.File(append([]chunk{pngtest.IHDR(256, 256, pngtest.Format{Depth: 16}), pqChunk},
		pngtest.IDAT(pngtest.ImageData(g, pngtest.Format{Depth: 16})), pngtest.IEND())...)
	m := decodeHDR(t, b)
	if _, tf, _ := m.Color.Space(); tf != TransferPQ || !tf.HDR() {
		t.Fatalf("transfer function %v, want PQ", tf)
	}
	l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 65536 {
		want := float32(hdrcolor.PQToLuminance(float64(i)/65535) / ReferenceWhite)
		if r, g, b := l.RGB(i%256, i/256); r != want || g != want || b != want {
			t.Fatalf("code value %d is (%g, %g, %g), want %g", i, r, g, b, want)
		}
	}
	if r, _, _ := l.RGB(255, 255); r != 10000/ReferenceWhite {
		t.Errorf("PQ peak is %g, want %g", r, 10000/ReferenceWhite)
	}
}

// sameErrorType reports whether err is nil when want is, and otherwise
// of the type of want, a FormatError or an UnsupportedError.
func sameErrorType(err, want error) bool {
	var fe FormatError
	var ue UnsupportedError
	switch want.(type) {
	case nil:
		return err == nil
	case FormatError:
		return errors.As(err, &fe)
	case UnsupportedError:
		return errors.As(err, &ue)
	}
	return false
}
