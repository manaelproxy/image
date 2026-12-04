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

package avif

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"sync"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// TestConcurrentUse runs Encode, Decode, DecodeConfig and
// DecodeFrameConfig from several goroutines at once on the same images
// and files, and checks that each call gives the result that a call on
// its own gives. The files include those under testdata with tiles,
// alpha, film grain and transformative properties, so that the
// goroutines in which Decode decodes tiles run alongside those of other
// calls. The package keeps no mutable state between calls, which `go
// test -race` checks here.
func TestConcurrentUse(t *testing.T) {
	var jobs []useJob
	corpus := imagetest.Corpus()
	for _, m := range []image.Image{corpus[3].Image, corpus[11].Image, corpus[len(corpus)-1].Image} {
		for _, o := range []*Options{nil, {Quality: 100}} {
			jobs = append(jobs, useJob{src: m, o: o, data: encodeBytes(t, m, o)})
		}
	}
	for _, name := range []string{"tiles.avif", "alpha-10bit-premultiplied.avif", "film-grain.avif", "alpha-transforms.avif"} {
		jobs = append(jobs, useJob{data: readFixture(t, name)})
	}
	for i := range jobs {
		j := &jobs[i]
		var err error
		if j.decoded, err = Decode(bytes.NewReader(j.data)); err != nil {
			t.Fatal(err)
		}
		if j.config, err = DecodeConfig(bytes.NewReader(j.data)); err != nil {
			t.Fatal(err)
		}
		if j.frame, err = DecodeFrameConfig(bytes.NewReader(j.data)); err != nil {
			t.Fatal(err)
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

// useJob is a file that TestConcurrentUse reads, with what a call on
// its own gives for it, and the image and options it was encoded from,
// which are nil for a file under testdata.
type useJob struct {
	src           image.Image
	o             *Options
	data          []byte
	decoded       image.Image
	config, frame image.Config
}

// check runs Encode on src, unless it is nil, and Decode, DecodeConfig
// and DecodeFrameConfig on data, and reports the first call whose
// result differs from the one recorded.
func (j *useJob) check() error {
	if j.src != nil {
		var buf bytes.Buffer
		if err := Encode(&buf, j.src, j.o); err != nil {
			return err
		}
		if !bytes.Equal(buf.Bytes(), j.data) {
			return errors.New("concurrent Encode wrote a different file")
		}
	}
	m, err := Decode(bytes.NewReader(j.data))
	if err != nil {
		return err
	}
	if err := sameImage(m, j.decoded); err != nil {
		return fmt.Errorf("concurrent Decode: %v", err)
	}
	c, err := DecodeConfig(bytes.NewReader(j.data))
	if err != nil {
		return err
	}
	if c != j.config {
		return fmt.Errorf("concurrent DecodeConfig returned %+v, want %+v", c, j.config)
	}
	if c, err = DecodeFrameConfig(bytes.NewReader(j.data)); err != nil {
		return err
	}
	if c != j.frame {
		return fmt.Errorf("concurrent DecodeFrameConfig returned %+v, want %+v", c, j.frame)
	}
	return nil
}

// TestConvertError checks that the internal packages' errors are
// returned as the package's own types, and other errors as they are.
func TestConvertError(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct{ in, want error }{
		{av1.FormatError("a"), FormatError("a")},
		{heif.FormatError("b"), FormatError("b")},
		{av1.UnsupportedError("c"), UnsupportedError("c")},
		{heif.UnsupportedError("d"), UnsupportedError("d")},
		{ycbcr.UnsupportedError("e"), UnsupportedError("e")},
		{other, other},
		{nil, nil},
	} {
		if got := convertError(tc.in); got != tc.want {
			t.Errorf("convertError(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestSpace checks the colour spaces that Color.Space recognises, and
// that it returns an UnsupportedError for an ICC profile and for every
// other code point rather than take it for sRGB, whatever the matrix
// coefficients and range, which it does not read.
func TestSpace(t *testing.T) {
	tests := []struct {
		name  string
		color Color
		p     Primaries
		t     Transfer
	}{
		{"BT.2100 PQ", Color{CICP: CICP{9, 16, 9, true}}, BT2100, TransferPQ},
		{"BT.2100 HLG", Color{CICP: CICP{9, 18, 9, false}}, BT2100, TransferHLG},
		{"BT.709 PQ", Color{CICP: CICP{1, 16, 1, true}}, BT709, TransferPQ},
		{"Display P3 HLG", Color{CICP: CICP{12, 18, 6, true}}, DisplayP3, TransferHLG},
		{"Display P3", Color{CICP: CICP{12, 13, 1, false}}, DisplayP3, TransferSRGB},
		{"sRGB", Color{CICP: CICP{1, 13, 6, true}}, BT709, TransferSRGB},
		{"sRGB with HDR metadata", Color{CICP: CICP{1, 13, 6, true}, MasteringDisplay: &MasteringDisplay{}, ContentLightLevel: &ContentLightLevel{}}, BT709, TransferSRGB},
		{"sRGB with an empty ICC profile", Color{CICP: CICP{1, 13, 6, true}, ICCProfile: []byte{}}, BT709, TransferSRGB},
		{"ICC profile", Color{CICP: CICP{9, 16, 9, true}, ICCProfile: []byte("icc")}, 0, 0},
		{"unspecified", Color{CICP: CICP{2, 2, 2, true}}, 0, 0},
		{"unspecified primaries", Color{CICP: CICP{2, 16, 9, true}}, 0, 0},
		{"unspecified transfer", Color{CICP: CICP{9, 2, 9, true}}, 0, 0},
		{"BT.709 transfer", Color{CICP: CICP{1, 1, 1, true}}, 0, 0},
		{"BT.2020 10-bit transfer", Color{CICP: CICP{9, 14, 9, true}}, 0, 0},
		{"linear", Color{CICP: CICP{1, 8, 1, true}}, 0, 0},
		{"BT.470 primaries", Color{CICP: CICP{5, 13, 6, true}}, 0, 0},
		{"code points above 8 bits", Color{CICP: CICP{0x109, 0x110, 9, true}}, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, tf, err := tt.color.Space()
			var ue UnsupportedError
			if p != tt.p || tf != tt.t || (tt.p == 0) != errors.As(err, &ue) || tt.p != 0 && err != nil {
				t.Errorf("Space() = %v, %v, %v, want %v, %v", p, tf, err, tt.p, tt.t)
			}
		})
	}
}

// TestTransfer checks the names of the transfer functions and
// primaries, and which transfer functions are HDR.
func TestTransfer(t *testing.T) {
	for tf, want := range map[Transfer]string{TransferSRGB: "sRGB", TransferPQ: "PQ", TransferHLG: "HLG", 0: "unknown", 4: "unknown"} {
		if got := tf.String(); got != want {
			t.Errorf("Transfer(%d).String() = %q, want %q", tf, got, want)
		}
		if got := tf.HDR(); got != (tf == TransferPQ || tf == TransferHLG) {
			t.Errorf("Transfer(%d).HDR() = %t", tf, got)
		}
	}
	for p, want := range map[Primaries]string{BT709: "BT.709", DisplayP3: "Display P3", BT2100: "BT.2100", 0: "unknown"} {
		if got := p.String(); got != want {
			t.Errorf("Primaries(%d).String() = %q, want %q", p, got, want)
		}
	}
}
