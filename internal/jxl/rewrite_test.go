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
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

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

// TestRewriteHeaders rewrites the headers of the fixtures as they are, and
// with the bit depth of an extra channel changed, and reads them back: the
// frames must be those of the fixture, and the headers those that the
// edit gave. A field that the headers do not code, and a codestream that
// ParseHeaders rejects, are errors.
func TestRewriteHeaders(t *testing.T) {
	codestreams, high := fixtureCodestreams(t)
	for i, cs := range codestreams {
		level := 5
		if high[i] {
			level = 10
		}
		out, err := RewriteHeaders(cs, level, func(*Headers) {})
		if err != nil {
			t.Fatalf("%s: %v", fixtures[i].name, err)
		}
		sameImage(t, cs, out, level)
	}

	var cs []byte
	for i, fx := range fixtures {
		if fx.name == "lossless-alpha.jxl" {
			cs = codestreams[i]
		}
	}
	half := BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
	out, err := RewriteHeaders(cs, 5, func(h *Headers) {
		h.Metadata.ExtraChannels[0].BitDepth = half
		h.Metadata.Modular16BitBuffers = false
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := ParseHeaders(out, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.Metadata.ExtraChannels[0].BitDepth; got != half || h.Metadata.Modular16BitBuffers {
		t.Errorf("rewritten alpha of %+v, 16-bit buffers %t", got, h.Metadata.Modular16BitBuffers)
	}
	orig, err := ParseHeaders(cs, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(frames(t, cs, orig, 5), frames(t, out, h, 5), func(a, b *Frame) bool {
		return bytes.Equal(cs[a.Sections[0].Start:a.End], out[b.Sections[0].Start:b.End])
	}) {
		t.Error("rewritten frames differ")
	}

	// An alpha channel codes no spot colour.
	if _, err := RewriteHeaders(cs, 5, func(h *Headers) { h.Metadata.ExtraChannels[0].SpotColor[0] = 1 }); err == nil {
		t.Error("spot colour of an alpha channel: no error")
	}
	if _, err := RewriteHeaders(cs[:3], 5, func(*Headers) {}); err == nil {
		t.Error("truncated codestream: no error")
	}
}
