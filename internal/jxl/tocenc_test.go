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
	"reflect"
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
			got := readICC(r)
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

func TestWritePermutation(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	identity := func(n int) []uint32 {
		p := make([]uint32, n)
		for i := range p {
			p[i] = uint32(i)
		}
		return p
	}
	reversed := identity(300)
	slices.Reverse(reversed)
	perms := [][]uint32{{}, {0}, {1, 0}, identity(100), reversed}
	for _, n := range []int{2, 10, 1000, 5000} {
		p := identity(n)
		rng.Shuffle(n, func(i, j int) { p[i], p[j] = p[j], p[i] })
		perms = append(perms, p)
	}
	// Centre-first, as libjxl orders groups.
	centre := identity(64)
	slices.SortStableFunc(centre, func(a, b uint32) int {
		d := func(v uint32) int { return max(int(v%8)-4, 3-int(v%8)) + max(int(v/8)-4, 3-int(v/8)) }
		return d(a) - d(b)
	})
	perms = append(perms, centre)
	for _, p := range perms {
		var w bitWriter
		if err := writePermutation(&w, p); err != nil {
			t.Fatal(err)
		}
		r := newBitReader(w.b)
		got := readPermutation(r, uint64(len(p)))
		if r.err != nil {
			t.Fatalf("permutation of %d: %v", len(p), r.err)
		}
		if !slices.Equal(got, p) {
			t.Fatalf("permutation of %d read back as %v", len(p), got)
		}
	}
	for _, p := range [][]uint32{{0, 0}, {1}, {0, 2}, {2, 0, 1, 1}} {
		var w bitWriter
		if err := writePermutation(&w, p); err == nil || w.n != 0 {
			t.Errorf("%v: error %v, %d bits written", p, err, w.n)
		}
	}
}

func TestWriteTOCErrors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		sizes []uint32
		perm  []uint32
	}{
		{"section too large", []uint32{1, maxSectionSize + 1}, nil},
		{"permutation of another length", []uint32{1, 2, 3}, []uint32{1, 0}},
		{"not a permutation", []uint32{1, 2}, []uint32{1, 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var w bitWriter
			if err := writeTOC(&w, tt.sizes, tt.perm); err == nil || w.n != 0 {
				t.Errorf("error %v, %d bits written", err, w.n)
			}
		})
	}
}

// frames returns the frames of codestream.
func frames(t *testing.T, codestream []byte, h *Headers, level int) []*Frame {
	t.Helper()
	var out []*Frame
	for offset := h.Len; ; {
		fr, err := ParseFrame(codestream, offset, h, level)
		if err != nil {
			t.Fatalf("frame at %d: %v", offset, err)
		}
		out = append(out, fr)
		if fr.Header.IsLast {
			return out
		}
		offset = fr.End
	}
}

// sameImage checks that b has the headers and the frames of a, with the
// same bytes in each section.
func sameImage(t *testing.T, a, b []byte, level int) {
	t.Helper()
	ha, err := ParseHeaders(a, level)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := ParseHeaders(b, level)
	if err != nil {
		t.Fatal(err)
	}
	if !headersEqual(ha, hb) {
		t.Fatalf("headers %+v, want %+v", hb, ha)
	}
	fa, fb := frames(t, a, ha, level), frames(t, b, hb, level)
	if len(fa) != len(fb) {
		t.Fatalf("%d frames, want %d", len(fb), len(fa))
	}
	for i := range fa {
		if len(fa[i].Sections) != len(fb[i].Sections) {
			t.Fatalf("frame %d: %d sections, want %d", i, len(fb[i].Sections), len(fa[i].Sections))
		}
		for k, s := range fa[i].Sections {
			sb := fb[i].Sections[k]
			if !bytes.Equal(a[s.Start:s.End], b[sb.Start:sb.End]) {
				t.Fatalf("frame %d: section %d differs", i, k)
			}
		}
	}
}

// headersEqual reports whether a and b are the same headers, of any
// length.
func headersEqual(a, b *Headers) bool {
	ca, cb := *a, *b
	cb.Len = ca.Len
	return reflect.DeepEqual(ca, cb)
}

// TestRewrite rewrites the codestreams of the fixtures with their ICC
// profiles written again, and with the sections of each frame in a
// random order, in order and reversed, and reads them back.
func TestRewrite(t *testing.T) {
	rng := rand.New(rand.NewPCG(15, 16))
	codestreams, high := fixtureCodestreams(t)
	for i, cs := range codestreams {
		level := 5
		if high[i] {
			level = 10
		}
		h, err := ParseHeaders(cs, level)
		if err != nil {
			t.Fatal(err)
		}
		if h.ICC != nil {
			out, err := ReplaceICC(cs, level, h.ICC)
			if err != nil {
				t.Fatal(err)
			}
			sameImage(t, cs, out, level)
			other := taggedProfile()
			out, err = ReplaceICC(cs, level, other)
			if err != nil {
				t.Fatal(err)
			}
			if h2, err := ParseHeaders(out, level); err != nil || !bytes.Equal(h2.ICC, other) {
				t.Fatalf("another profile: %v", err)
			}
		} else if _, err := ReplaceICC(cs, level, taggedProfile()); err == nil {
			t.Error("codestream without a profile: no error")
		}

		offset := h.Len
		for _, fr := range frames(t, cs, h, level) {
			n := len(fr.Sections)
			random := make([]uint32, n)
			for k := range random {
				random[k] = uint32(k)
			}
			rng.Shuffle(n, func(a, b int) { random[a], random[b] = random[b], random[a] })
			reversed := slices.Clone(random)
			slices.Sort(reversed)
			slices.Reverse(reversed)
			for _, perm := range [][]uint32{random, nil, reversed} {
				out, err := PermuteSections(cs, offset, h, level, perm)
				if err != nil {
					t.Fatal(err)
				}
				sameImage(t, cs, out, level)
			}
			if _, err := PermuteSections(cs, offset, h, level, make([]uint32, n+1)); err == nil {
				t.Error("permutation of another length: no error")
			}
			offset = fr.End
		}
	}
}

// FuzzEntropyEncode checks that writeEntropyStream writes any stream of
// symbols, in up to 64 contexts, with or without LZ77 and special
// distances, as one the decoder reads back.
func FuzzEntropyEncode(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(1))
	f.Add([]byte("abracadabra abracadabra abracadabra"), uint8(3), uint8(1))
	f.Add(bytes.Repeat([]byte{0, 1, 2, 3, 255}, 100), uint8(7), uint8(9))
	f.Add([]byte{31, 255, 31, 255, 0, 0, 17, 3}, uint8(1), uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, contexts, flags uint8) {
		n := int(contexts)%64 + 1
		// Each symbol takes two bytes: the first gives its context and the
		// shift of the second, which is its value.
		syms := make([]entropySymbol, len(data)/2)
		for i := range syms {
			a, b := data[2*i], data[2*i+1]
			syms[i] = entropySymbol{ctx: uint32(a) % uint32(n), value: uint32(b) << (a >> 3)}
		}
		roundTrip(t, n, syms, entropyOptions{lz77: flags&1 != 0, distanceMultiplier: uint32(flags >> 1)})
	})
}

// FuzzWriteICC checks that writeICC writes any profile as a stream that
// readICC reads back.
func FuzzWriteICC(f *testing.F) {
	f.Add(taggedProfile())
	f.Add([]byte{1})
	f.Add(make([]byte, 1000))
	f.Fuzz(func(t *testing.T, profile []byte) {
		var w bitWriter
		if err := writeICC(&w, profile); err != nil {
			if len(profile) != 0 {
				t.Fatal(err)
			}
			return
		}
		r := newBitReader(w.b)
		if got := readICC(r); r.err != nil || !bytes.Equal(got, profile) {
			t.Fatalf("read back with error %v", r.err)
		}
	})
}
