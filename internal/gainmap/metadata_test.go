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

package gainmap

import (
	"errors"
	"math"
	"testing"
)

// specExample is the metadata of Ultra HDR v1.1, "Example gain map XMP".
func specExample() Metadata {
	md := Uniform(4.7090998)
	for c := range 3 {
		md.GainMapMin[c] = -0.57609993
	}
	return md
}

func TestValidate(t *testing.T) {
	valid := map[string]Metadata{
		"spec example":          specExample(),
		"uniform":               Uniform(2),
		"min equal to max":      func() Metadata { md := Uniform(1); md.GainMapMin = md.GainMapMax; return md }(),
		"zero offsets":          func() Metadata { md := Uniform(1); md.OffsetSDR, md.OffsetHDR = [3]float64{}, [3]float64{}; return md }(),
		"per-channel":           func() Metadata { md := Uniform(3); md.GainMapMax[1], md.Gamma[2] = 2, 0.5; return md }(),
		"base rendition HDR":    func() Metadata { md := Uniform(3); md.BaseRenditionIsHDR = true; return md }(),
		"capacity above zero":   func() Metadata { md := Uniform(3); md.HDRCapacityMin = 1; return md }(),
		"capacity beyond boost": func() Metadata { md := Uniform(3); md.HDRCapacityMax = 10; return md }(),
	}
	for name, md := range valid {
		t.Run(name, func(t *testing.T) {
			if err := md.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
		})
	}

	nan, inf := math.NaN(), math.Inf(1)
	invalid := map[string]func(*Metadata){
		"NaN GainMapMin":          func(md *Metadata) { md.GainMapMin[0] = nan },
		"infinite GainMapMax":     func(md *Metadata) { md.GainMapMax[2] = inf },
		"NaN Gamma":               func(md *Metadata) { md.Gamma[1] = nan },
		"infinite OffsetSDR":      func(md *Metadata) { md.OffsetSDR[0] = inf },
		"NaN OffsetHDR":           func(md *Metadata) { md.OffsetHDR[0] = nan },
		"NaN HDRCapacityMin":      func(md *Metadata) { md.HDRCapacityMin = nan },
		"infinite HDRCapacityMax": func(md *Metadata) { md.HDRCapacityMax = inf },
		"min greater than max":    func(md *Metadata) { md.GainMapMin[1] = md.GainMapMax[1] + 0.5 },
		"zero gamma":              func(md *Metadata) { md.Gamma[0] = 0 },
		"negative gamma":          func(md *Metadata) { md.Gamma[2] = -1 },
		"negative OffsetSDR":      func(md *Metadata) { md.OffsetSDR[1] = -1.0 / 64 },
		"negative OffsetHDR":      func(md *Metadata) { md.OffsetHDR[2] = -1.0 / 64 },
		"negative HDRCapacityMin": func(md *Metadata) { md.HDRCapacityMin = -0.5 },
		"capacity max equal min":  func(md *Metadata) { md.HDRCapacityMin, md.HDRCapacityMax = 1, 1 },
		"capacity max below min":  func(md *Metadata) { md.HDRCapacityMin, md.HDRCapacityMax = 2, 1 },
		"capacity max zero":       func(md *Metadata) { md.HDRCapacityMax = 0 },
	}
	for name, mutate := range invalid {
		t.Run(name, func(t *testing.T) {
			md := Uniform(2)
			mutate(&md)
			err := md.Validate()
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("Validate = %v, want a FormatError", err)
			}
			if _, werr := md.Weight(2); !errors.As(werr, &fe) {
				t.Fatalf("Weight = %v, want a FormatError", werr)
			}
		})
	}
}

func TestUniformDefaults(t *testing.T) {
	md := Uniform(3)
	for c := range 3 {
		if md.GainMapMin[c] != 0 || md.GainMapMax[c] != 3 || md.Gamma[c] != 1 ||
			md.OffsetSDR[c] != 1.0/64 || md.OffsetHDR[c] != 1.0/64 {
			t.Fatalf("channel %d: %+v", c, md)
		}
	}
	if md.HDRCapacityMin != 0 || md.HDRCapacityMax != 3 || md.BaseRenditionIsHDR {
		t.Fatalf("%+v", md)
	}
	if !md.uniform() {
		t.Fatal("uniform() = false")
	}
	md.Gamma[2] = 2
	if md.uniform() {
		t.Fatal("uniform() = true after changing one channel")
	}
}

// TestWeight checks the weight factor against the formula of "Use the
// gain map to create the adapted HDR rendition".
func TestWeight(t *testing.T) {
	md := Uniform(4) // HDRCapacityMin 0, HDRCapacityMax 4
	md.HDRCapacityMin = 1
	tests := []struct {
		boost float64
		want  float64
	}{
		{1, 0},           // log2 1 = 0, below HDRCapacityMin
		{2, 0},           // at HDRCapacityMin
		{4, 1.0 / 3},     // (2 - 1) / (4 - 1)
		{8, 2.0 / 3},     // (3 - 1) / (4 - 1)
		{16, 1},          // at HDRCapacityMax
		{1000, 1},        // beyond it
		{math.Inf(1), 1}, // no limit
		{math.Sqrt2, 0},  // 0.5, below HDRCapacityMin
		{math.Exp2(2.5), 0.5},
	}
	for _, tt := range tests {
		got, err := md.Weight(tt.boost)
		if err != nil {
			t.Fatalf("Weight(%g): %v", tt.boost, err)
		}
		if math.Abs(got-tt.want) > 1e-15 {
			t.Errorf("Weight(%g) = %.17g, want %.17g", tt.boost, got, tt.want)
		}
		hdr := md
		hdr.BaseRenditionIsHDR = true
		got, err = hdr.Weight(tt.boost)
		if err != nil {
			t.Fatalf("Weight(%g) with an HDR base: %v", tt.boost, err)
		}
		if math.Abs(got-(1-tt.want)) > 1e-15 {
			t.Errorf("Weight(%g) with an HDR base = %.17g, want %.17g", tt.boost, got, 1-tt.want)
		}
	}
	for _, boost := range []float64{0.999, 0, -1, math.NaN(), math.Inf(-1)} {
		if _, err := md.Weight(boost); err == nil {
			t.Errorf("Weight(%g) succeeded, want an error", boost)
		}
	}
}

// TestCheckBuffer checks that checkBuffer, with which Apply and Generate
// check the sizes of their recovery values and accumulators, returns the
// error of hdrcolor.CheckBuffer as an UnsupportedError of this package,
// and nil for a buffer that fits.
func TestCheckBuffer(t *testing.T) {
	if err := checkBuffer(-1, 1, 1, math.MaxInt64); !errors.As(err, new(UnsupportedError)) {
		t.Errorf("checkBuffer(-1, 1, 1) = %v, want an UnsupportedError", err)
	}
	if err := checkBuffer(1, 1, 1, math.MaxInt64); err != nil {
		t.Errorf("checkBuffer(1, 1, 1) = %v, want nil", err)
	}
}
