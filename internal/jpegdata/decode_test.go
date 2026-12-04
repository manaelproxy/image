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
	"fmt"
	"io"
	"runtime"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestDecodeImageJPEG parses the files that image/jpeg writes from the
// corpus images, greyscale and 4:2:0 YCbCr, at several qualities, which
// Decode checks it writes again byte for byte.
func TestDecodeImageJPEG(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, q := range []int{1, 50, 90, 100} {
			t.Run(fmt.Sprintf("%s/q%d", c.Name, q), func(t *testing.T) {
				data := baseline(t, c.Image, q)
				j, err := Decode(data, testMaxBlocks)
				if err != nil {
					t.Fatal(err)
				}
				b := c.Image.Bounds()
				if j.Width != b.Dx() || j.Height != b.Dy() || j.Progressive() || len(j.Scans) != 1 {
					t.Errorf("Decode returned a frame of %dx%d, progressive %v, of %d scans", j.Width, j.Height, j.Progressive(), len(j.Scans))
				}
				if n := len(j.Components); n != 1 && n != 3 || n == 3 && (j.Components[0].H != 2 || j.Components[0].V != 2) {
					t.Errorf("Decode returned components %+v", j.Components)
				}
			})
		}
	}
}

// testFiles returns a sequential and a progressive file with restart
// intervals, which the malformed cases change.
func testFiles(tb testing.TB) (sequential, progressive []byte) {
	j := synthetic(17, 13, [][2]int{{2, 2}, {1, 1}, {1, 1}}, 11)
	j.RestartInterval = 1
	j.Markers = append(j.Markers, markerDRI)
	return encode(tb, withScans(j, sequentialScans(j, false), false)), encode(tb, withScans(j, progressiveScans(j, true), true))
}

// at returns the offset of the parameters of the first segment of
// marker m in data, after its length.
func at(tb testing.TB, data []byte, m byte) int {
	tb.Helper()
	i := bytes.Index(data, []byte{0xff, m})
	if i < 0 {
		tb.Fatalf("no marker 0x%02x", m)
	}
	return i + 4
}

// patched returns a copy of data with b at offset i.
func patched(data []byte, i int, b ...byte) []byte {
	d := append([]byte(nil), data...)
	copy(d[i:], b)
	return d
}

// inserted returns a copy of data with b inserted at offset i.
func inserted(data []byte, i int, b ...byte) []byte {
	d := append([]byte(nil), data[:i]...)
	d = append(d, b...)
	return append(d, data[i:]...)
}

// TestDecodeErrors checks the error that Decode returns for files that
// are malformed, end early, or are valid but outside the model.
func TestDecodeErrors(t *testing.T) {
	seq, prog := testFiles(t)
	type errKind int
	const (
		format errKind = iota
		unsupported
		eof
	)
	// Offsets of the parameters of the segments.
	sof := at(t, seq, markerSOF0)  // P, Y, X, Nf, then Ci, HV, Tq of each
	dht := at(t, seq, markerDHT)   // TcTh, Li, Vi,j
	dqt := at(t, seq, markerDQT)   // PqTq, Qk
	sos := at(t, seq, markerSOS)   // Ns, Cs and TdTa of each, Ss, Se, AhAl
	psos := at(t, prog, markerSOS) // the first scan, of DC coefficients
	pac := psos + 8 + bytes.Index(prog[psos+8:], []byte{0xff, markerSOS}) + 4
	for _, c := range []struct {
		name string
		data []byte
		want errKind
	}{
		{"empty", nil, format},
		{"no SOI", seq[2:], format},
		{"SOI only", seq[:2], eof},
		{"cut in a segment", seq[:sof+3], eof},
		{"cut in a scan", seq[:sos+40], eof},
		{"no EOI", seq[:len(seq)-2], eof},
		{"segment length", patched(seq, sof-2, 0, 1), format},

		{"lossless", patched(seq, sof-3, 0xc3), unsupported},
		{"arithmetic", patched(seq, sof-3, 0xc9), unsupported},
		{"hierarchical", patched(seq, sof-3, 0xc5), unsupported},
		{"DAC", inserted(seq, 2, 0xff, 0xcc, 0, 4, 0, 0), unsupported},
		{"DHP", inserted(seq, 2, 0xff, 0xde, 0, 2), unsupported},
		{"JPG", inserted(seq, 2, 0xff, 0xf3, 0, 2), unsupported},
		{"12 bits", patched(seq, sof, 12), unsupported},
		{"DNL", patched(seq, sof+1, 0, 0), unsupported},
		{"second DRI", inserted(seq, 2, 0xff, markerDRI, 0, 4, 0, 1), unsupported},
		{"Al above 10", patched(prog, pac+5, 0x0b), unsupported},

		{"second frame", inserted(seq, sof-4, seq[sof-4:sof+15]...), format},
		{"width 0", patched(seq, sof+3, 0, 0), format},
		{"no components", patched(seq, sof+5, 0), format},
		{"frame length", patched(seq, sof+5, 2), format},
		{"component identifiers", patched(seq, sof+9, seq[sof+6]), format},
		{"sampling 0", patched(seq, sof+7, 0x02), format},
		{"sampling 5", patched(seq, sof+7, 0x52), format},
		{"quantisation destination", patched(seq, sof+8, 4), format},
		{"Huffman class", patched(seq, dht, 0x20), format},
		{"Huffman destination", patched(seq, dht, 0x04), format},
		{"Huffman values", patched(seq, dht+4, 13), format},
		{"Huffman lengths", patched(seq, dht+1, 2), format},
		{"Huffman value twice", patched(seq, dht+18, 0), format},
		{"DC category", patched(seq, dht+17, 12), format},
		{"quantisation precision", patched(seq, dqt, 0x20), format},
		{"quantisation value", patched(seq, dqt+1, 0), format},
		{"empty DQT", inserted(seq, 2, 0xff, markerDQT, 0, 2), format},
		{"DRI length", inserted(seq, 2, 0xff, markerDRI, 0, 3, 0), format},
		{"scan before frame", append([]byte{0xff, markerSOI}, seq[sos-4:]...), format},
		{"scan components", patched(seq, sos, 4), format},
		{"scan component", patched(seq, sos+1, 9), format},
		{"scan component twice", patched(seq, sos+3, seq[sos+1]), format},
		{"scan table", patched(seq, sos+2, 0x22), format},
		{"scan table destination", patched(seq, sos+2, 0x40), format},
		{"spectral selection", patched(seq, sos+7, 64), format},
		{"progressive DC and AC", patched(prog, psos+8, 5), format},
		{"progressive AC of two components", patched(prog, pac-4, prog[psos-4:psos+11]...), format},
		{"refinement first", patched(prog, psos+9, 0x10), format},
		{"refinement Al", patched(prog, pac+5, 0x22), format},
		{"restart marker", bytes.Replace(seq, []byte{0xff, markerRST0}, []byte{0xff, markerRST0 + 1}, 1), format},
		{"no scan", append(append([]byte(nil), seq[:sos-4]...), 0xff, markerEOI), format},
		{"quantisation table undefined", patched(seq, sof+8, 3), format},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Decode(c.data, testMaxBlocks)
			var fe FormatError
			var ue UnsupportedError
			switch {
			case c.want == format && !errors.As(err, &fe),
				c.want == unsupported && !errors.As(err, &ue),
				c.want == eof && err != io.ErrUnexpectedEOF:
				t.Errorf("Decode returned %v", err)
			}
		})
	}
}

// TestDecodeLimit checks that a frame of more blocks than the limit
// returns an UnsupportedError, and one of as many does not.
func TestDecodeLimit(t *testing.T) {
	seq, _ := testFiles(t)
	j, err := Decode(seq, testMaxBlocks)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range j.Components {
		n += c.BlocksX * c.BlocksY
	}
	if _, err := Decode(seq, n); err != nil {
		t.Errorf("Decode with a limit of %d blocks: %v", n, err)
	}
	var ue UnsupportedError
	if _, err := Decode(seq, n-1); !errors.As(err, &ue) {
		t.Errorf("Decode with a limit of %d blocks returned %v", n-1, err)
	}
}

// TestFrameSize checks that FrameSize returns the size of the frame that
// Decode parses, and the size of a frame header of 65535 × 65535 samples
// in three components, which no file follows, without allocating its
// coefficients.
func TestFrameSize(t *testing.T) {
	seq, prog := testFiles(t)
	for name, data := range map[string][]byte{"sequential": seq, "progressive": prog} {
		j, err := Decode(data, testMaxBlocks)
		if err != nil {
			t.Fatal(err)
		}
		if w, h, err := FrameSize(data); err != nil || w != j.Width || h != j.Height {
			t.Errorf("%s: FrameSize = %d, %d, %v, want %d, %d", name, w, h, err, j.Width, j.Height)
		}
	}
	data := []byte{
		0xff, markerSOI,
		0xff, markerSOF0, 0, 17, 8, 0xff, 0xff, 0xff, 0xff, 3, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0,
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	w, h, err := FrameSize(data)
	runtime.ReadMemStats(&after)
	if err != nil || w != 65535 || h != 65535 {
		t.Errorf("FrameSize = %d, %d, %v, want 65535, 65535", w, h, err)
	}
	// The coefficients would take 3 × 8192 × 8192 × 128 bytes.
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
		t.Errorf("FrameSize allocated %d bytes", n)
	}
	var ue UnsupportedError
	if _, err := Decode(data, testMaxBlocks); !errors.As(err, &ue) {
		t.Errorf("Decode returned %v", err)
	}
	for i := range len(data) {
		if _, _, err := FrameSize(data[:i]); err == nil || !documented(err) {
			t.Errorf("FrameSize of %d bytes returned %v", i, err)
		}
	}
}

// TestDecodeCoefficientCount checks that a frame whose coefficients an
// int cannot count returns an UnsupportedError rather than allocating,
// whatever the limit of blocks. Only a 32-bit platform has such frames;
// on a 64-bit one the frame would be allocated, so the test is skipped.
func TestDecodeCoefficientCount(t *testing.T) {
	if strconv.IntSize != 32 {
		t.Skip("an int counts the coefficients of every frame")
	}
	// A frame header of 65535 × 32768 samples of one component, 8192 ×
	// 4096 blocks, whose 2^31 coefficients overflow an int.
	data := []byte{
		0xff, markerSOI,
		0xff, markerSOF0, 0, 11, 8, 0x80, 0x00, 0xff, 0xff, 1, 1, 0x11, 0,
	}
	var ue UnsupportedError
	if _, err := Decode(data, 1<<25); !errors.As(err, &ue) {
		t.Errorf("Decode returned %v", err)
	}
}

// TestDecodeMalformed checks that truncated and corrupted copies of
// sequential and progressive files return a documented error or a file
// that Decode writes again, without panicking.
func TestDecodeMalformed(t *testing.T) {
	seq, prog := testFiles(t)
	for name, data := range map[string][]byte{"sequential": seq, "progressive": prog} {
		cases := imagetest.Truncations(data)
		cases = append(cases, imagetest.Mutations(data, 1, 400)...)
		for i, d := range cases {
			if _, err := Decode(d, testMaxBlocks); err != nil && !documented(err) {
				t.Errorf("%s, case %d: undocumented error %v", name, i, err)
			}
		}
	}
}

// documented reports whether err is an error that Decode documents.
func documented(err error) bool {
	var fe FormatError
	var ue UnsupportedError
	return err == io.ErrUnexpectedEOF || errors.As(err, &fe) || errors.As(err, &ue)
}
