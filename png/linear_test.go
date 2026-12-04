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
	"image"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func diff(a, b uint16) int { return max(int(a)-int(b), int(b)-int(a)) }

// TestLinearSDRRendition checks the explicit path from an HDR image to
// SDR: ToneMap, ConvertPrimaries and SRGB, which clips only what is left
// outside the range of SDR and counts it.
func TestLinearSDRRendition(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "pq-rgb48.png"))
	if err != nil {
		t.Fatal(err)
	}
	m := decodeHDR(t, b)
	l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	if _, n, err := l.SRGB(); err != nil || n == 0 {
		t.Errorf("SRGB of a PQ ramp clipped %d samples, %v; want some clipped", n, err)
	}
	// The green of the first pixel is the peak of PQ, which the linear
	// rendition may hold a rounding above it.
	pq, n, err := l.PQ(ReferenceWhite)
	if err != nil || n > 1 {
		t.Fatalf("PQ: %d clipped, %v", n, err)
	}
	// PQ of the linear rendition gives back the samples within rounding.
	for i := range 128 {
		c := pq.RGBA64At(i%16, i/16)
		r, g, bb := ramp(i)
		if d := max(diff(c.R, r), diff(c.G, g), diff(c.B, bb)); d > 1 {
			t.Fatalf("pixel %d is %v after PQ, want (%d, %d, %d)", i, c, r, g, bb)
		}
	}
	if err := l.ToneMap(10000 / ReferenceWhite); err != nil {
		t.Fatal(err)
	}
	if err := l.ConvertPrimaries(BT709); err != nil {
		t.Fatal(err)
	}
	if l.Primaries != BT709 {
		t.Errorf("Primaries %v after ConvertPrimaries", l.Primaries)
	}
	if _, _, err := l.SRGB(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.HLG(ReferenceWhite, DefaultHLGPeak); err != nil {
		t.Fatal(err)
	}
	if err := l.ToneMap(0.5); err == nil {
		t.Error("ToneMap(0.5) succeeded")
	}
}

func TestPQImageAndHLGImage(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "pq-rgb48.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Primaries{BT2100, DisplayP3, BT709} {
		l, err := decodeHDR(t, b).Linear(ReferenceWhite, DefaultHLGPeak)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.ConvertPrimaries(p); err != nil {
			t.Fatal(err)
		}
		for _, tf := range []Transfer{TransferPQ, TransferHLG} {
			t.Run(p.String()+"/"+tf.String(), func(t *testing.T) {
				var m *HDRImage
				var want *image.RGBA64
				var n, wantN int
				var err error
				if tf == TransferPQ {
					m, n, err = l.PQImage(ReferenceWhite)
					want, wantN, _ = l.PQ(ReferenceWhite)
				} else {
					m, n, err = l.HLGImage(ReferenceWhite, DefaultHLGPeak)
					want, wantN, _ = l.HLG(ReferenceWhite, DefaultHLGPeak)
				}
				if err != nil {
					t.Fatal(err)
				}
				if n != wantN || !reflect.DeepEqual(m.Pixels, want) {
					t.Errorf("clipped %d samples of an image unlike the %d of the encoding alone", n, wantN)
				}
				got := decodeHDR(t, checkHDRRoundTrip(t, m, nil))
				if gp, gt, err := got.Color.Space(); gp != p || gt != tf || err != nil {
					t.Errorf("Space() = %v, %v, %v, want %v and %v", gp, gt, err, p, tf)
				}
				if _, ok := got.Pixels.(*image.RGBA64); !ok {
					t.Errorf("decoded %T, want 16-bit truecolour", got.Pixels)
				}
			})
		}
	}
	// The SDR peak of a BT.2100 image above PQ's range is clipped and
	// counted.
	l := &LinearImage{Pix: []float32{100, 0, 0}, Stride: 3, Rect: image.Rect(0, 0, 1, 1), Primaries: BT2100}
	if _, n, err := l.PQImage(ReferenceWhite); n != 1 || err != nil {
		t.Errorf("PQImage of a sample above 10000 cd/m² clipped %d, %v", n, err)
	}
	l.Primaries = 0
	if m, _, err := l.PQImage(ReferenceWhite); m != nil || err == nil {
		t.Error("PQImage of unknown primaries succeeded")
	}
	if m, _, err := l.HLGImage(ReferenceWhite, DefaultHLGPeak); m != nil || err == nil {
		t.Error("HLGImage of unknown primaries succeeded")
	}
}
