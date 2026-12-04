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

package jpegdata

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fuzzMaxBlocks bounds the frames that the Fuzz targets decode, so that
// they spend their time on the coded data rather than on allocating
// large frames.
const fuzzMaxBlocks = 1 << 14

// fuzzSeeds returns the files that seed the Fuzz targets: those that
// image/jpeg writes from the small corpus images, and synthetic frames
// in sequential and progressive scans with restart intervals and the
// coding choices that the model records.
func fuzzSeeds(f *testing.F) [][]byte {
	var seeds [][]byte
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() <= 64*64 {
			seeds = append(seeds, baseline(f, c.Image, 75))
		}
	}
	seq, prog := testFiles(f)
	seeds = append(seeds, seq, prog)
	j := synthetic(17, 13, [][2]int{{1, 1}, {1, 1}, {1, 1}}, 2)
	k := withScans(j, progressiveScans(j, true), true)
	for si := range k.Scans {
		s := &k.Scans[si]
		s.ExtraZeroRuns, s.ResetPoints = extraZeroRuns(k, s), resetPoints(k, s)
	}
	return append(seeds, encode(f, k))
}

// FuzzDecode checks that Decode returns a documented error or a JPEG
// that Encode writes as the file it parsed, and that FrameSize returns a
// documented error or the size of the frame of the JPEG.
func FuzzDecode(f *testing.F) {
	for _, s := range fuzzSeeds(f) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		w, h, ferr := FrameSize(data)
		if ferr != nil && !documented(ferr) {
			t.Fatalf("FrameSize: undocumented error %v", ferr)
		}
		j, err := Decode(data, fuzzMaxBlocks)
		if err != nil {
			if !documented(err) {
				t.Fatalf("Decode: undocumented error %v", err)
			}
			return
		}
		if ferr != nil || w != j.Width || h != j.Height {
			t.Fatalf("FrameSize = %d, %d, %v, for a frame of %d × %d", w, h, ferr, j.Width, j.Height)
		}
		var buf bytes.Buffer
		if err := Encode(&buf, j); err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if !bytes.Equal(buf.Bytes(), data) {
			t.Fatal("Encode wrote another file")
		}
	})
}

// FuzzEncode changes the fields of a JPEG that Decode returns, as the
// bytes of ops say, and checks that Encode returns nil or a
// FormatError, without panicking, whatever they hold.
func FuzzEncode(f *testing.F) {
	for i, s := range fuzzSeeds(f) {
		f.Add(s, []byte{byte(i), 1, 2, byte(3 * i), 4, 5})
	}
	f.Fuzz(func(t *testing.T, data, ops []byte) {
		j, err := Decode(data, fuzzMaxBlocks)
		if err != nil {
			return
		}
		for len(ops) >= 3 {
			mutate(j, ops[0], int(ops[1]), int(ops[2]))
			ops = ops[3:]
		}
		err = Encode(&bytes.Buffer{}, j)
		var fe FormatError
		if err != nil && !errors.As(err, &fe) {
			t.Fatalf("Encode: undocumented error %v", err)
		}
	})
}

// mutate changes the field of j that op selects with a and b.
func mutate(j *JPEG, op byte, a, b int) {
	ab := a<<8 | b
	if len(j.Components) == 0 {
		return
	}
	c := &j.Components[a%len(j.Components)]
	s := &j.Scans[a%len(j.Scans)]
	switch op % 20 {
	case 0:
		j.Width = ab
	case 1:
		j.Height = ab
	case 2:
		c.H, c.V = b%6, a%6
		if a%7 == 0 {
			c.H = math.MaxInt>>(b%4) + 1
		}
	case 3:
		c.BlocksX += int(int8(b))
	case 4:
		if len(c.Coeffs) > 0 {
			c.Coeffs[ab%len(c.Coeffs)] = int16(ab - 1<<15)
		}
	case 5:
		s.Ss, s.Se = a%70-1, b%70-1
	case 6:
		s.Ah, s.Al = a%18-1, b%18-1
	case 7:
		sc := &s.Components[b%len(s.Components)]
		sc.Component, sc.Td, sc.Ta = a%6-1, b%5, a%5
	case 8:
		s.ResetPoints = append(s.ResetPoints, ab-1)
	case 9:
		s.ExtraZeroRuns = append(s.ExtraZeroRuns, ZeroRuns{Block: a, Count: b%6 - 1})
	case 10:
		if len(j.Markers) > 0 {
			j.Markers[a%len(j.Markers)] = byte(b)
		}
	case 11:
		j.Markers = j.Markers[:a%(len(j.Markers)+1)]
	case 12:
		j.PaddingBits = make([]byte, b%32)
		for i := range j.PaddingBits {
			j.PaddingBits[i] = byte((a + i) % 3)
		}
	case 13:
		j.RestartInterval = ab - 1
	case 14:
		if len(j.HuffmanTables) > 0 && len(j.HuffmanTables[0]) > 0 {
			t := &j.HuffmanTables[0][a%len(j.HuffmanTables[0])]
			t.Counts[a%16] = uint8(b)
		}
	case 15:
		if len(j.HuffmanTables) > 0 && len(j.HuffmanTables[0]) > 0 {
			t := &j.HuffmanTables[0][a%len(j.HuffmanTables[0])]
			t.Tc, t.Th = a%3, b%5
		}
	case 16:
		if len(j.QuantTables) > 0 {
			q := &j.QuantTables[0][0]
			q.Values[a%64], q.Pq, q.Tq = uint16(ab), b%3, a%5
		}
	case 17:
		c.ID, c.Tq = ab%300, b%5
	case 18:
		j.Apps = append(j.Apps, make([]byte, ab))
	case 19:
		j.Components = j.Components[:a%(len(j.Components)+1)]
	}
}
