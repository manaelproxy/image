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
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"testing"
)

// mpfSegment returns the payload of an MPF segment from its MP endian
// field, in byte order bo, with the given entries and, if n >= 0, a number
// of images n.
func mpfSegment(bo binary.AppendByteOrder, entries []mpEntry, n int) []byte {
	var d []byte
	if bo == binary.LittleEndian {
		d = []byte("II*\x00")
	} else {
		d = []byte("MM\x00*")
	}
	d = bo.AppendUint32(d, 8)
	tags := 1
	if n >= 0 {
		tags++
	}
	d = bo.AppendUint16(d, uint16(tags))
	if n >= 0 {
		d = bo.AppendUint16(d, tagNumberOfImages)
		d = bo.AppendUint16(d, 4)
		d = bo.AppendUint32(d, 1)
		d = bo.AppendUint32(d, uint32(n))
	}
	dataAt := len(d) + 12 + 4
	d = bo.AppendUint16(d, tagMPEntry)
	d = bo.AppendUint16(d, 7)
	d = bo.AppendUint32(d, uint32(mpEntrySize*len(entries)))
	d = bo.AppendUint32(d, uint32(dataAt))
	d = bo.AppendUint32(d, 0)
	for _, e := range entries {
		d = bo.AppendUint32(d, 0)
		d = bo.AppendUint32(d, e.size)
		d = bo.AppendUint32(d, e.offset)
		d = bo.AppendUint32(d, 0)
	}
	return d
}

func TestParseMPF(t *testing.T) {
	entries := []mpEntry{{size: 100, offset: 0}, {size: 50, offset: 200}, {size: 10, offset: 300}}
	for _, bo := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		got, err := parseMPF(mpfSegment(bo, entries, 3))
		if err != nil || len(got) != 3 || got[1] != entries[1] || got[2] != entries[2] {
			t.Errorf("%v: %v, %v", bo, got, err)
		}
		if _, err := parseMPF(mpfSegment(bo, entries, -1)); err != nil {
			t.Errorf("%v without a number of images: %v", bo, err)
		}
	}
	var fe FormatError
	for name, d := range map[string][]byte{
		"short":          []byte("MM\x00*"),
		"byte-order":     append([]byte("XX\x00*"), make([]byte, 40)...),
		"count-mismatch": mpfSegment(binary.BigEndian, entries, 2),
		"ifd-outside": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint32(d[4:], 1<<31)
			return d
		}(),
		"entries-outside": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			return d[:len(d)-1]
		}(),
		"no-entries": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint16(d[8+2+12:], 0x1234) // the MP Entry tag
			return d
		}(),
		// Offsets and counts whose sums wrap around in 32 bits, to within
		// the segment, and a number of images that is negative as an
		// int32, which parseMPF must not take for an absent one.
		"ifd-wraps": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint32(d[4:], 0xffffffff)
			return d
		}(),
		"ifd-count-max": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint16(d[8:], 0xffff)
			return d
		}(),
		"entries-offset-wraps": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint32(d[8+2+12+8:], 0xfffffff0) // the MP Entry offset
			return d
		}(),
		"entries-count-wraps": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint32(d[8+2+12+4:], 0xfffffff0) // the MP Entry count
			return d
		}(),
		"count-max": func() []byte {
			d := mpfSegment(binary.BigEndian, entries, 3)
			binary.BigEndian.PutUint32(d[8+2+8:], 0xffffffff) // the number of images
			return d
		}(),
	} {
		if _, err := parseMPF(d); !errors.As(err, &fe) {
			t.Errorf("%s: %v, want a FormatError", name, err)
		}
	}
}

func TestMPFCandidates(t *testing.T) {
	// A primary image of 100 bytes in a file of 400, with its MP endian
	// field at 20.
	ok := []mpEntry{{size: 100}, {size: 50, offset: 180}, {size: 100, offset: 230}}
	got, err := mpfCandidates(ok, 20, 100, 400)
	if err != nil || len(got) != 2 || got[0] != (span{200, 50}) || got[1] != (span{250, 100}) {
		t.Errorf("got %v, %v", got, err)
	}
	var fe FormatError
	for name, es := range map[string][]mpEntry{
		"in-primary":   {{size: 100}, {size: 50, offset: 50}},
		"past-end":     {{size: 100}, {size: 300, offset: 180}},
		"zero-offset":  {{size: 100}, {size: 50, offset: 0}},
		"zero-size":    {{size: 100}, {size: 0, offset: 180}},
		"overlap":      {{size: 100}, {size: 60, offset: 180}, {size: 10, offset: 230}},
		"same":         {{size: 100}, {size: 60, offset: 180}, {size: 60, offset: 180}},
		"offset-large": {{size: 100}, {size: 10, offset: 0xffffffff}},
		"size-large":   {{size: 100}, {size: 0xffffffff, offset: 180}},
		// An offset and size whose sum wraps around in 32 bits.
		"wraps": {{size: 100}, {size: 0x80000000, offset: 0x80000000}},
	} {
		if _, err := mpfCandidates(es, 20, 100, 400); !errors.As(err, &fe) {
			t.Errorf("%s: %v, want a FormatError", name, err)
		}
	}
}

// TestMPFCandidatesIntLimits checks where mpfCandidates locates the gain
// map image in a file of the largest size that an int of 32 bits holds,
// with offsets and lengths whose sums, in an int of 32 bits, would wrap
// around to within the file. The sizes fit in an int of 32 bits, so the
// 386 job in CI checks them where they are at its limit.
func TestMPFCandidatesIntLimits(t *testing.T) {
	const n = math.MaxInt32
	const mpfPos, primarySize = 1 << 30, 1<<30 + 100
	ok := []mpEntry{{size: 100}, {size: 1 << 20, offset: 200}, {size: 1, offset: n - mpfPos - 1}}
	got, err := mpfCandidates(ok, mpfPos, primarySize, n)
	if want := []span{{1<<30 + 200, 1 << 20}, {n - 1, 1}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("mpfCandidates = %v, %v, want %v", got, err, want)
	}
	var fe FormatError
	for name, es := range map[string][]mpEntry{
		"past-end":       {{size: 100}, {size: 2, offset: n - mpfPos - 1}},
		"offset-past":    {{size: 100}, {size: 1, offset: n - mpfPos + 10}},
		"offset-max":     {{size: 100}, {size: 1, offset: 0xffffffff}},
		"size-max":       {{size: 100}, {size: 0xffffffff, offset: 200}},
		"wraps":          {{size: 100}, {size: 0x80000000, offset: 0x80000000}},
		"overlap-at-end": {{size: 100}, {size: 10, offset: n - mpfPos - 10}, {size: 5, offset: n - mpfPos - 5}},
	} {
		if s, err := mpfCandidates(es, mpfPos, primarySize, n); !errors.As(err, &fe) {
			t.Errorf("mpfCandidates %s: %v, %v, want a FormatError", name, s, err)
		}
	}
}
