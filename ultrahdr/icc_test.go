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

package ultrahdr

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// testICC returns an ICC profile of a 128-byte header, which the decoder
// does not read, and the given tags, in the order of their signatures.
func testICC(tags map[string][]byte) []byte {
	sigs := make([]string, 0, len(tags))
	for s := range tags {
		sigs = append(sigs, s)
	}
	slices.Sort(sigs)
	b := make([]byte, 128)
	b = binary.BigEndian.AppendUint32(b, uint32(len(sigs)))
	off := len(b) + 12*len(sigs)
	var data []byte
	for _, s := range sigs {
		b = append(b, s...)
		b = binary.BigEndian.AppendUint32(b, uint32(off+len(data)))
		b = binary.BigEndian.AppendUint32(b, uint32(len(tags[s])))
		data = append(data, tags[s]...)
	}
	return append(b, data...)
}

// cicpTag returns a 'cicp' tag with the given colour primaries.
func cicpTag(primaries byte) []byte {
	return []byte{'c', 'i', 'c', 'p', 0, 0, 0, 0, primaries, 13, 0, 1}
}

// xyzTag returns an 'XYZ ' tag of one colorant.
func xyzTag(x, y, z float64) []byte {
	b := []byte{'X', 'Y', 'Z', ' ', 0, 0, 0, 0}
	for _, v := range []float64{x, y, z} {
		b = binary.BigEndian.AppendUint32(b, uint32(int32(math.Round(v*65536))))
	}
	return b
}

// colorantTags returns the 'rXYZ', 'gXYZ' and 'bXYZ' tags of the columns
// of m, each value moved by d.
func colorantTags(m [3][3]float64, d float64) map[string][]byte {
	tags := map[string][]byte{}
	for c, sig := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		tags[sig] = xyzTag(m[0][c]+d, m[1][c]+d, m[2][c]+d)
	}
	return tags
}

func TestICCPrimaries(t *testing.T) {
	for _, k := range iccColorants {
		if got := iccPrimaries(testICC(colorantTags(k.m, 0))); got != k.p {
			t.Errorf("colorants of %v: got %v", k.p, got)
		}
		if got := iccPrimaries(testICC(colorantTags(k.m, 0.0015))); got != 0 {
			t.Errorf("colorants of %v moved by 0.0015: got %v, want 0", k.p, got)
		}
	}
	for code, want := range map[byte]Primaries{1: BT709, 12: DisplayP3, 9: BT2100, 5: 0} {
		if got := iccPrimaries(testICC(map[string][]byte{"cicp": cicpTag(code)})); got != want {
			t.Errorf("cicp %d: got %v, want %v", code, got, want)
		}
	}
	// A 'cicp' tag of unknown primaries falls back to the colorants.
	tags := colorantTags(iccColorants[1].m, 0)
	tags["cicp"] = cicpTag(2)
	if got := iccPrimaries(testICC(tags)); got != DisplayP3 {
		t.Errorf("cicp 2 with Display P3 colorants: got %v", got)
	}
	// Malformed profiles name no primaries, and do not panic.
	good := testICC(colorantTags(iccColorants[2].m, 0))
	for _, b := range imagetest.Truncations(good) {
		if got := iccPrimaries(b); got != 0 && len(b) < len(good) {
			t.Errorf("%d bytes: got %v", len(b), got)
		}
	}
	for _, b := range imagetest.Mutations(good, 1, 500) {
		iccPrimaries(b)
	}
	huge := slices.Clone(good)
	binary.BigEndian.PutUint32(huge[128:], 0xffffffff)
	if got := iccPrimaries(huge); got != 0 {
		t.Errorf("tag count 2^32-1: got %v", got)
	}
}

func TestAssembleICC(t *testing.T) {
	seg := func(seq, n byte, data string) []byte { return append([]byte{seq, n}, data...) }
	for _, tc := range []struct {
		name string
		in   [][]byte
		want []byte
	}{
		{"none", nil, nil},
		{"one", [][]byte{seg(1, 1, "abc")}, []byte("abc")},
		{"out-of-order", [][]byte{seg(2, 3, "b"), seg(3, 3, "c"), seg(1, 3, "a")}, []byte("abc")},
		{"missing", [][]byte{seg(1, 3, "a"), seg(3, 3, "c")}, nil},
		{"duplicate", [][]byte{seg(1, 2, "a"), seg(1, 2, "a")}, nil},
		{"count-mismatch", [][]byte{seg(1, 2, "a"), seg(2, 3, "b")}, nil},
		{"zero", [][]byte{seg(0, 1, "a")}, nil},
		{"short", [][]byte{{1}}, nil},
	} {
		if got := assembleICC(tc.in); !bytes.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestDecodeAllICC checks that DecodeAll keeps the primary image's ICC
// profile and the primaries it names, which HDR gives its result.
func TestDecodeAllICC(t *testing.T) {
	icc := testICC(map[string][]byte{"cicp": cicpTag(12)})
	u := isoFile(t, &testMetadata)
	u.ICC = icc
	m, err := DecodeAll(bytes.NewReader(u.Assemble()))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(m.ICCProfile, icc) || m.Primaries != DisplayP3 {
		t.Fatalf("ICCProfile of %d bytes, Primaries %v", len(m.ICCProfile), m.Primaries)
	}
	hdr, err := m.HDR(8)
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Primaries != DisplayP3 {
		t.Errorf("HDR primaries %v", hdr.Primaries)
	}
	// ISO 21496-1 metadata that applies the gain map in the alternate
	// colour space is used when that is the base image's.
	u.GainMapISO = imagetest.ISO21496(fixture(&testMetadata), false)
	u.GainMapICC = icc
	if m, err = DecodeAll(bytes.NewReader(u.Assemble())); err != nil || m.GainMapError != nil {
		t.Fatalf("alternate colour space of the base: %v, %v", err, m.GainMapError)
	}
	u.ICC = nil
	if m, err = DecodeAll(bytes.NewReader(u.Assemble())); err != nil {
		t.Fatal(err)
	}
	var ue UnsupportedError
	if !errors.As(m.GainMapError, &ue) {
		t.Errorf("alternate colour space Display P3, base BT.709: GainMapError %v", m.GainMapError)
	}
}
