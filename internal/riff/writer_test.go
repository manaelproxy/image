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

package riff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"

	xriff "golang.org/x/image/riff"
)

var formTest = FourCC{'T', 'E', 'S', 'T'}

func TestWriteFormFixtures(t *testing.T) {
	large := bytes.Repeat([]byte{0x5a}, bufferThreshold+1)
	tests := []struct {
		name   string
		chunks []Chunk
		want   []byte
	}{
		{
			name: "no chunks",
			want: cat([]byte("RIFF"), le32(4), []byte("TEST")),
		},
		{
			name:   "even payload",
			chunks: []Chunk{{ID: FourCC{'A', 'B', 'C', 'D'}, Data: [][]byte{{1, 2}}}},
			want: cat(
				[]byte("RIFF"), le32(4+10), []byte("TEST"),
				[]byte("ABCD"), le32(2), []byte{1, 2},
			),
		},
		{
			name:   "odd payload is padded",
			chunks: []Chunk{{ID: FourCC{'A', 'B', 'C', 'D'}, Data: [][]byte{{1, 2, 3}}}},
			want: cat(
				[]byte("RIFF"), le32(4+12), []byte("TEST"),
				[]byte("ABCD"), le32(3), []byte{1, 2, 3, 0},
			),
		},
		{
			name:   "empty payload",
			chunks: []Chunk{{ID: FourCC{'N', 'O', 'N', 'E'}}},
			want: cat(
				[]byte("RIFF"), le32(4+8), []byte("TEST"),
				[]byte("NONE"), le32(0),
			),
		},
		{
			name: "payload in several parts",
			chunks: []Chunk{
				// 1 + 65 + 2 bytes: even, so not padded.
				{ID: FourCC{'P', 'A', 'R', 'T'}, Data: [][]byte{{0xff}, nil, large, {7, 8}}},
				{ID: FourCC{'N', 'E', 'X', 'T'}, Data: [][]byte{{9}}},
			},
			want: cat(
				[]byte("RIFF"), le32(uint32(4+8+len(large)+3+10)), []byte("TEST"),
				[]byte("PART"), le32(uint32(len(large)+3)), []byte{0xff}, large, []byte{7, 8},
				[]byte("NEXT"), le32(1), []byte{9, 0},
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := WriteForm(&buf, formTest, tt.chunks); err != nil {
				t.Fatalf("WriteForm: %v", err)
			}
			if got := buf.Bytes(); !bytes.Equal(got, tt.want) {
				t.Errorf("WriteForm wrote\n% x\nwant\n% x", got, tt.want)
			}
			if got, want := FormSize(tt.chunks), uint64(len(tt.want)-8); got != want {
				t.Errorf("FormSize = %d, want %d", got, want)
			}
		})
	}
}

func TestNest(t *testing.T) {
	large := bytes.Repeat([]byte{0x5a}, bufferThreshold+1)
	tests := []struct {
		name   string
		header []byte
		chunks []Chunk
		want   []byte
	}{
		{
			name:   "header only",
			header: []byte{1, 2, 3},
			want:   []byte{1, 2, 3},
		},
		{
			name:   "no header",
			chunks: []Chunk{{ID: FourCC{'A', 'B', 'C', 'D'}, Data: [][]byte{{1, 2}}}},
			want:   cat([]byte("ABCD"), le32(2), []byte{1, 2}),
		},
		{
			name:   "odd chunks are padded",
			header: []byte{9, 9},
			chunks: []Chunk{
				{ID: FourCC{'O', 'D', 'D', '1'}, Data: [][]byte{{1}, large[:2]}},
				{ID: FourCC{'B', 'I', 'G', ' '}, Data: [][]byte{large}},
				{ID: FourCC{'N', 'O', 'N', 'E'}},
			},
			want: cat(
				[]byte{9, 9},
				[]byte("ODD1"), le32(3), []byte{1}, large[:2], []byte{0},
				[]byte("BIG "), le32(uint32(len(large))), large, []byte{0},
				[]byte("NONE"), le32(0),
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Nest(FourCC{'N', 'E', 'S', 'T'}, tt.header, tt.chunks)
			if c.ID != (FourCC{'N', 'E', 'S', 'T'}) {
				t.Errorf("ID = %q, want NEST", c.ID[:])
			}
			if got := bytes.Join(c.Data, nil); !bytes.Equal(got, tt.want) {
				t.Errorf("payload\n% x\nwant\n% x", got, tt.want)
			}
			// The nested chunk is written as any other.
			var buf bytes.Buffer
			if err := WriteForm(&buf, formTest, []Chunk{c}); err != nil {
				t.Fatalf("WriteForm: %v", err)
			}
			want := cat([]byte("RIFF"), le32(uint32(4+8+len(tt.want)+len(tt.want)%2)), []byte("TEST"), []byte("NEST"), le32(uint32(len(tt.want))), tt.want)
			if len(tt.want)%2 != 0 {
				want = append(want, 0)
			}
			if !bytes.Equal(buf.Bytes(), want) {
				t.Errorf("WriteForm wrote\n% x\nwant\n% x", buf.Bytes(), want)
			}
		})
	}
}

func TestFormSizeLimit(t *testing.T) {
	// Payloads of 4 GiB cannot be allocated in a test, so the limit is
	// checked through the size computation WriteForm uses.
	const overhead = 4 + chunkHeaderSize
	if got := 4 + paddedSize(math.MaxUint32-overhead-1); got != math.MaxUint32-1 {
		t.Errorf("largest even form size = %d, want %d", got, uint64(math.MaxUint32-1))
	}
	if got := 4 + paddedSize(math.MaxUint32-overhead); got <= math.MaxUint32 {
		t.Errorf("odd payload at the limit gives form size %d, want more than %d", got, uint64(math.MaxUint32))
	}
}

// errWriter fails after accepting limit bytes.
type errWriter struct {
	limit int
	n     int
}

var errWrite = errors.New("write failed")

func (w *errWriter) Write(p []byte) (int, error) {
	if w.n+len(p) > w.limit {
		k := w.limit - w.n
		w.n = w.limit
		return k, errWrite
	}
	w.n += len(p)
	return len(p), nil
}

func TestWriteFormWriterError(t *testing.T) {
	chunks := []Chunk{
		{ID: FourCC{'A', 'A', 'A', 'A'}, Data: [][]byte{{1}, make([]byte, 300)}},
		{ID: FourCC{'B', 'B', 'B', 'B'}, Data: [][]byte{make([]byte, 1001)}},
	}
	var full bytes.Buffer
	if err := WriteForm(&full, formTest, chunks); err != nil {
		t.Fatalf("WriteForm: %v", err)
	}
	for _, limit := range []int{0, 1, 12, 50, 400, full.Len() - 1} {
		w := &errWriter{limit: limit}
		if err := WriteForm(w, formTest, chunks); err != errWrite {
			t.Errorf("limit %d: WriteForm error = %v, want %v", limit, err, errWrite)
		}
	}
}

// TestWriteFormIndependentParser checks the output with the RIFF parser of
// golang.org/x/image, which was written independently of this package.
func TestWriteFormIndependentParser(t *testing.T) {
	chunks := []Chunk{
		{ID: FourCC{'O', 'D', 'D', ' '}, Data: [][]byte{{1, 2, 3}}},
		{ID: FourCC{'B', 'I', 'G', '!'}, Data: [][]byte{{4}, bytes.Repeat([]byte{5}, 999)}},
		{ID: FourCC{'E', 'V', 'E', 'N'}, Data: [][]byte{{6, 7}}},
	}
	var buf bytes.Buffer
	if err := WriteForm(&buf, formTest, chunks); err != nil {
		t.Fatalf("WriteForm: %v", err)
	}

	formType, r, err := xriff.NewReader(&buf)
	if err != nil {
		t.Fatalf("riff.NewReader: %v", err)
	}
	if formType != xriff.FourCC(formTest) {
		t.Fatalf("form type = %q, want %q", formType[:], formTest[:])
	}
	for i := 0; ; i++ {
		id, n, data, err := r.Next()
		if err == io.EOF {
			if i != len(chunks) {
				t.Fatalf("got %d chunks, want %d", i, len(chunks))
			}
			break
		}
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		if i >= len(chunks) {
			t.Fatalf("unexpected chunk %q", id[:])
		}
		got, err := io.ReadAll(data)
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		want := bytes.Join(chunks[i].Data, nil)
		if id != xriff.FourCC(chunks[i].ID) || int(n) != len(want) || !bytes.Equal(got, want) {
			t.Errorf("chunk %d = %q (%d bytes), want %q (%d bytes)", i, id[:], n, chunks[i].ID[:], len(want))
		}
	}
	if buf.Len() != 0 {
		t.Errorf("%d bytes left after the last chunk", buf.Len())
	}
}

func cat(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}

func le32(v uint32) []byte {
	return binary.LittleEndian.AppendUint32(nil, v)
}
