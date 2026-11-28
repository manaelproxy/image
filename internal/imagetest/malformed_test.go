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

package imagetest

import (
	"bytes"
	"testing"
)

func TestTruncations(t *testing.T) {
	b := make([]byte, 400)
	for i := range b {
		b[i] = byte(i)
	}
	ps := Truncations(b)
	want := 65 + 4 // 0 to 64, then 100, 200, 300 and 399.
	if len(ps) != want {
		t.Fatalf("got %d prefixes, want %d", len(ps), want)
	}
	prev := -1
	for _, p := range ps {
		if len(p) <= prev || len(p) >= len(b) {
			t.Fatalf("prefix lengths not increasing proper prefixes: %d after %d", len(p), prev)
		}
		prev = len(p)
		if !bytes.Equal(p, b[:len(p)]) {
			t.Fatalf("prefix of length %d differs from b", len(p))
		}
	}
	_ = append(ps[10], 0xee)
	if b[10] != 10 {
		t.Error("appending to a prefix overwrote b")
	}

	if got := len(Truncations(make([]byte, 3))); got != 3 {
		t.Errorf("3-byte input: %d prefixes, want 3", got)
	}
	if got := len(Truncations(nil)); got != 0 {
		t.Errorf("empty input: %d prefixes, want 0", got)
	}
}

func TestMutations(t *testing.T) {
	b := bytes.Repeat([]byte{0x00, 0xff, 0x5a}, 100)
	ms := Mutations(b, 42, 50)
	if len(ms) != 50 {
		t.Fatalf("got %d mutations, want 50", len(ms))
	}
	for i, m := range ms {
		if len(m) != len(b) {
			t.Fatalf("mutation %d has length %d, want %d", i, len(m), len(b))
		}
		changed := 0
		for j := range m {
			if m[j] != b[j] {
				changed++
				if i%2 == 0 && j >= 64 {
					t.Errorf("mutation %d changed byte %d, outside the header range", i, j)
				}
			}
		}
		if changed != 1 {
			t.Errorf("mutation %d changed %d bytes, want 1", i, changed)
		}
	}
	again := Mutations(b, 42, 50)
	for i := range ms {
		if !bytes.Equal(ms[i], again[i]) {
			t.Fatalf("mutation %d is not deterministic", i)
		}
	}
	if Mutations(nil, 1, 5) != nil {
		t.Error("mutations of empty input are not nil")
	}
}
