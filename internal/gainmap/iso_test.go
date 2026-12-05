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
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

// isoTestMetadata is metadata with a value for each channel, which
// AppendISO writes for three channels.
var isoTestMetadata = func() Metadata {
	md := Uniform(3)
	md.GainMapMin = [3]float64{-0.5, 0, -0.25}
	md.GainMapMax = [3]float64{2, 3, 2.5}
	md.Gamma = [3]float64{1, 2, 0.5}
	md.OffsetSDR = [3]float64{0, 1.0 / 64, 1.0 / 32}
	md.OffsetHDR = [3]float64{1.0 / 64, 0, 1.0 / 16}
	md.HDRCapacityMin = 0.25
	return md
}()

// commonDenominatorISO is single-channel ISO 21496-1 metadata with a
// common denominator of 4, as libultrahdr writes it when every
// denominator is the same: headrooms 1/4 and 3, gain map min -1/2 and max
// 5/2, gamma 1, and offsets 0 and 1/4.
var commonDenominatorISO = []byte{
	0, 0, 0, 0, ISOCommonDenominator,
	0, 0, 0, 4,
	0, 0, 0, 1, 0, 0, 0, 12,
	0xff, 0xff, 0xff, 0xfe, 0, 0, 0, 10, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 1,
}

func TestParseISO(t *testing.T) {
	want := Uniform(2.5)
	want.GainMapMin = [3]float64{-0.5, -0.5, -0.5}
	want.OffsetSDR = [3]float64{}
	want.OffsetHDR = [3]float64{0.25, 0.25, 0.25}
	want.HDRCapacityMin = 0.25
	want.HDRCapacityMax = 3
	m, n, err := ParseISO(append(commonDenominatorISO, 0xaa, 0xbb))
	switch {
	case err != nil:
		t.Fatal(err)
	case n != len(commonDenominatorISO):
		t.Errorf("read %d bytes, want %d, leaving those after the values", n, len(commonDenominatorISO))
	case m.Metadata != want || m.UseBaseColorSpace:
		t.Errorf("ParseISO = %+v, want %+v without the use base colour space flag", m, want)
	}

	f, err := ToISO(&isoTestMetadata)
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range []bool{true, false} {
		b := AppendISO(nil, &f, base)
		if len(b) != 5+2*8+3*5*8 {
			t.Errorf("AppendISO wrote %d bytes for three channels, want %d", len(b), 5+2*8+3*5*8)
		}
		m, n, err = ParseISO(b)
		if err != nil || n != len(b) || m.Metadata != isoTestMetadata || m.UseBaseColorSpace != base {
			t.Errorf("ParseISO(AppendISO(%+v, %t)) = %+v, %d, %v; want the metadata and the flag, %d bytes", isoTestMetadata, base, m, n, err, len(b))
		}
	}

	for _, tc := range []struct {
		name        string
		b           []byte
		unsupported bool
	}{
		{"empty", nil, false},
		{"versions only", []byte{0, 0, 0, 0}, false},
		{"truncated", commonDenominatorISO[:len(commonDenominatorISO)-1], false},
		{"minimum version 1", append([]byte{0, 1}, commonDenominatorISO[2:]...), true},
		{"backward direction", append(append([]byte{}, commonDenominatorISO[:4]...), append([]byte{ISOCommonDenominator | ISOBackwardDirection}, commonDenominatorISO[5:]...)...), true},
		{"denominator 0", append(append([]byte{}, commonDenominatorISO[:5]...), append([]byte{0, 0, 0, 0}, commonDenominatorISO[9:]...)...), false},
		{"min above max", func() []byte {
			b := append([]byte{}, commonDenominatorISO...)
			binary.BigEndian.PutUint32(b[17:], 11)
			return b
		}(), false},
	} {
		_, _, err := ParseISO(tc.b)
		var fe FormatError
		var ue UnsupportedError
		if tc.unsupported && !errors.As(err, &ue) || !tc.unsupported && !errors.As(err, &fe) {
			t.Errorf("%s: ParseISO returned %v (%T)", tc.name, err, err)
		}
	}
}

func TestToFraction(t *testing.T) {
	for _, tc := range []struct {
		v      float64
		signed bool
		want   fraction
	}{
		{0, true, fraction{0, 1}},
		{0.5, false, fraction{1, 2}},
		{-0.25, true, fraction{-1, 4}},
		{1.0 / 64, true, fraction{1, 64}},
		{3, false, fraction{3, 1}},
		{1.0 / 3, false, fraction{1, 3}},
		{math.MaxInt32, true, fraction{math.MaxInt32, 1}},
		{-math.MaxInt32, true, fraction{-math.MaxInt32, 1}},
		{math.MinInt32, true, fraction{math.MinInt32, 1}},
		{math.MinInt32 + 0.75, true, fraction{math.MinInt32 + 1, 1}},
		{math.MaxUint32, false, fraction{math.MaxUint32, 1}},
		{1e-12, false, fraction{0, 1}},
		{3e-10, false, fraction{1, 3333333333}},
	} {
		got, ok := toFraction(tc.v, tc.signed)
		if !ok || got != tc.want {
			t.Errorf("toFraction(%g, %v) = %v, %v; want %v", tc.v, tc.signed, got, ok, tc.want)
		}
	}
	for _, tc := range []struct {
		v      float64
		signed bool
	}{
		{-1, false}, {math.MaxInt32 + 1, true}, {math.MinInt32 - 1, true}, {math.MaxUint32 + 1, false},
		{math.NaN(), true}, {math.Inf(1), false},
	} {
		if got, ok := toFraction(tc.v, tc.signed); ok {
			t.Errorf("toFraction(%g, %v) = %v, want no fraction", tc.v, tc.signed, got)
		}
	}
	// Any value is held within the spacing of fractions of the field:
	// 1/(2·(2^32-1)) below 1, and a relative 2^-31 above it.
	for _, v := range []float64{math.Pi, -math.E, 1e-7 / 203, 0.1, 12345.678, -1234567.891, 2.5e9} {
		f, ok := toFraction(v, v < 0 || math.Abs(v) < math.MaxInt32)
		if !ok {
			t.Fatalf("toFraction(%g) failed", v)
		}
		if e := math.Abs(f.float() - v); e > 0.5/math.MaxUint32*max(1, math.Abs(v)*2) {
			t.Errorf("toFraction(%g) = %d/%d, off by %g", v, f.n, f.d, e)
		}
	}
}
