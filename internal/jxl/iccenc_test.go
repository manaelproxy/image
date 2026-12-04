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

package jxl

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"testing"
)

// taggedProfile returns a profile with a tag table of each kind that
// the commands code: tags of known and unknown signatures, rTRC, gTRC
// and bTRC sharing their data, rXYZ, gXYZ and bXYZ one after another, and
// tag data that starts with known types.
func taggedProfile() []byte {
	type tag struct {
		sig  string
		data []byte
	}
	xyz := func(x, y, z uint32) []byte {
		b := append([]byte("XYZ "), 0, 0, 0, 0)
		for _, v := range []uint32{x, y, z} {
			b = binary.BigEndian.AppendUint32(b, v)
		}
		return b
	}
	curve := append([]byte("curv\x00\x00\x00\x00"), 0, 0, 0, 1, 1, 0xcd, 0, 0)
	desc := append([]byte("mluc\x00\x00\x00\x00"), []byte("\x00\x00\x00\x01\x00\x00\x00\x0cenUS\x00\x00\x00\x0a\x00\x00\x00\x1cs\x00R\x00G\x00B\x00!\x00")...)
	tags := []tag{
		{"desc", desc},
		{"cprt", append([]byte("text\x00\x00\x00\x00"), "No copyright, use freely\x00\x00\x00\x00"...)},
		{"wtpt", xyz(0xf6d6, 0x10000, 0xd32d)},
		{"rXYZ", xyz(0x6fa2, 0x38f5, 0x0390)},
		{"gXYZ", xyz(0x6299, 0xb785, 0x18da)},
		{"bXYZ", xyz(0x24a0, 0x0f84, 0xb6cf)},
		{"rTRC", curve},
		{"zzzz", []byte("some data of a private tag")},
		{"chad", append([]byte("sf32\x00\x00\x00\x00"), make([]byte, 36)...)},
	}
	n := len(tags) + 2 // gTRC and bTRC
	p := make([]byte, iccHeaderSize+4+12*n)
	copy(p[4:], "lcms")
	p[8] = 4
	p[9] = 0x30
	copy(p[12:], "mntrRGB XYZ ")
	copy(p[36:], "acsp")
	copy(p[40:], "APPL")
	binary.BigEndian.PutUint32(p[iccHeaderSize:], uint32(n))
	entry := iccHeaderSize + 4
	put := func(sig string, start, size int) {
		copy(p[entry:], sig)
		binary.BigEndian.PutUint32(p[entry+4:], uint32(start))
		binary.BigEndian.PutUint32(p[entry+8:], uint32(size))
		entry += 12
	}
	for _, t := range tags {
		start := len(p)
		p = append(p, t.data...)
		for len(p)%4 != 0 {
			p = append(p, 0)
		}
		put(t.sig, start, len(t.data))
		if t.sig == "rTRC" {
			put("gTRC", start, len(t.data))
			put("bTRC", start, len(t.data))
		}
	}
	binary.BigEndian.PutUint32(p, uint32(len(p)))
	return p
}

// fixtureICC returns the ICC profile of the fixture icc.jxl.
func fixtureICC(t *testing.T) []byte {
	t.Helper()
	codestreams, _ := fixtureCodestreams(t)
	for _, cs := range codestreams {
		if h, err := ParseHeaders(cs, 10); err == nil && h.ICC != nil {
			return h.ICC
		}
	}
	t.Fatal("no fixture with an ICC profile")
	return nil
}

func TestWriteICC(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	random := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
		return b
	}
	tagged := taggedProfile()
	truncated := slices.Clone(tagged)
	binary.BigEndian.PutUint32(truncated[iccHeaderSize:], 1000)
	shared := slices.Clone(tagged)
	copy(shared[iccHeaderSize+4+12*4+4:], shared[iccHeaderSize+4+12*3+4:iccHeaderSize+4+12*3+12])
	tests := []struct {
		name    string
		profile []byte
		// structured reports whether the tag table is given by commands.
		structured bool
	}{
		{"fixture", fixtureICC(t), true},
		{"tagged", tagged, true},
		{"tag table past the end", truncated, false},
		{"XYZ tags sharing data", shared, true},
		{"1 byte", random(1), false},
		{"header only", random(iccHeaderSize), false},
		{"129 bytes", random(129), false},
		{"random", random(3000), false},
		// An empty tag table, and long runs, which LZ77 codes in fewer
		// bits than the decoder allows.
		{"zeros", make([]byte, 1<<20), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc := predictICC(tt.profile)
			if out, err := unpredictICC(enc); err != nil || !bytes.Equal(out, tt.profile) {
				t.Fatalf("stream bytes read back with error %v", err)
			}
			if got := len(enc) < len(iccStreamBytes(tt.profile, false)); got != tt.structured {
				t.Errorf("tag table as commands: %v, want %v", got, tt.structured)
			}
			var w bitWriter
			if err := writeICC(&w, tt.profile); err != nil {
				t.Fatal(err)
			}
			r := newBitReader(w.b)
			got := readICC(r, maxICCSize)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if !bytes.Equal(got, tt.profile) {
				t.Fatalf("read back %d bytes, want %d", len(got), len(tt.profile))
			}
			t.Logf("%d bytes in %d", len(tt.profile), len(w.b))
		})
	}
	var w bitWriter
	if err := writeICC(&w, nil); err == nil || w.n != 0 {
		t.Errorf("empty profile: error %v, %d bits written", err, w.n)
	}
}
