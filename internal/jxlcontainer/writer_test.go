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

package jxlcontainer

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"testing"
)

func TestWrite(t *testing.T) {
	exif := Box{TypeExif, []byte("\x00\x00\x00\x00II*\x00")}
	tests := []struct {
		name string
		opts *WriteOptions
		want []byte
	}{
		{
			name: "no options",
			want: file(box("jxlc", codestream)),
		},
		{
			name: "level and boxes",
			opts: &WriteOptions{Level: 10, Boxes: []Box{exif, {TypeBrotli, []byte("xml \x01")}}},
			want: file(box("jxll", []byte{10}), box("Exif", exif.Data), box("brob", []byte("xml \x01")), box("jxlc", codestream)),
		},
		{
			name: "parts",
			opts: &WriteOptions{PartSize: 4},
			want: file(box("jxlp", be32(0), codestream[:4]), box("jxlp", be32(1), codestream[4:8]), box("jxlp", be32(2|lastPart), codestream[8:])),
		},
		{
			name: "one part",
			opts: &WriteOptions{PartSize: len(codestream)},
			want: file(box("jxlp", be32(lastPart), codestream)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Write(&buf, codestream, tt.opts); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), tt.want) {
				t.Fatalf("Write wrote\n%x\nwant\n%x", buf.Bytes(), tt.want)
			}
			cs, z, err := readAll(buf.Bytes(), nil)
			if err != nil {
				t.Fatal(err)
			}
			var opts WriteOptions
			if tt.opts != nil {
				opts = *tt.opts
			}
			wantLevel := opts.Level
			if wantLevel == 0 {
				wantLevel = 5
			}
			if !bytes.Equal(cs, codestream) || z.Level() != wantLevel || !reflect.DeepEqual(z.Boxes(), opts.Boxes) {
				t.Errorf("read back %x, level %d, boxes %q", cs, z.Level(), z.Boxes())
			}
		})
	}
}

func TestWriteInvalid(t *testing.T) {
	tests := []struct {
		name       string
		codestream []byte
		opts       *WriteOptions
	}{
		{"no codestream signature", []byte{0xff, 0xd8}, nil},
		{"empty codestream", nil, nil},
		{"level 7", codestream, &WriteOptions{Level: 7}},
		{"negative part size", codestream, &WriteOptions{PartSize: -1}},
		{"jxlc box", codestream, &WriteOptions{Boxes: []Box{{TypeCodestream, codestream}}}},
		{"jxlp box", codestream, &WriteOptions{Boxes: []Box{{TypePartialCodestream, codestream}}}},
		{"ftyp box", codestream, &WriteOptions{Boxes: []Box{{TypeFileType, fileTypePayload}}}},
		{"jxll box", codestream, &WriteOptions{Boxes: []Box{{TypeLevel, []byte{5}}}}},
		{"signature box", codestream, &WriteOptions{Boxes: []Box{{TypeSignature, containerSignature[8:]}}}},
		{"two jbrd boxes", codestream, &WriteOptions{Boxes: []Box{{TypeJPEGReconstruction, nil}, {TypeJPEGReconstruction, nil}}}},
		{"short brob box", codestream, &WriteOptions{Boxes: []Box{{TypeBrotli, []byte("xml")}}}},
		{"brob of jxlp", codestream, &WriteOptions{Boxes: []Box{{TypeBrotli, []byte("jxlp")}}}},
		{"too many boxes", codestream, &WriteOptions{Boxes: make([]Box, MaxBoxes+1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := Write(&buf, tt.codestream, tt.opts)
			if !errors.As(err, new(FormatError)) {
				t.Errorf("error = %v, want a FormatError", err)
			}
			if buf.Len() != 0 {
				t.Errorf("wrote %d bytes before failing", buf.Len())
			}
		})
	}
}

// failWriter accepts n bytes, then fails, and counts the writes made
// after it failed.
type failWriter struct {
	n      int
	failed bool
	after  int
}

var errWrite = errors.New("write failed")

func (w *failWriter) Write(p []byte) (int, error) {
	if w.failed {
		w.after++
		return 0, errWrite
	}
	if len(p) > w.n {
		w.failed = true
		return w.n, errWrite
	}
	w.n -= len(p)
	return len(p), nil
}

func TestWriteError(t *testing.T) {
	var buf bytes.Buffer
	opts := &WriteOptions{Level: 10, Boxes: []Box{{TypeExif, make([]byte, 8)}}, PartSize: 3}
	if err := Write(&buf, codestream, opts); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < buf.Len(); n++ {
		w := &failWriter{n: n}
		if err := Write(w, codestream, opts); err != errWrite {
			t.Fatalf("after %d bytes: error = %v, want the writer's", n, err)
		}
		if w.after != 0 {
			t.Fatalf("after %d bytes: %d writes after the error", n, w.after)
		}
	}
}

func TestCheckParts(t *testing.T) {
	tests := []struct {
		n, size uint64
		ok      bool
	}{
		{11, 1, true},
		{1 << 31, 1, true},
		{1<<31 + 1, 1, false},
		{1 << 32, 2, true},
		{1<<32 + 1, 2, false},
		{1 << 40, 1 << 9, true},
	}
	for _, tt := range tests {
		if err := checkParts(tt.n, tt.size); (err == nil) != tt.ok {
			t.Errorf("checkParts(%d, %d) = %v", tt.n, tt.size, err)
		}
	}
}

func TestWriteHeader(t *testing.T) {
	tests := []struct {
		n    uint64
		want []byte
	}{
		{0, []byte{0, 0, 0, 8, 'j', 'x', 'l', 'c'}},
		{math.MaxUint32 - 8, []byte{0xff, 0xff, 0xff, 0xff, 'j', 'x', 'l', 'c'}},
		{math.MaxUint32 - 7, []byte{0, 0, 0, 1, 'j', 'x', 'l', 'c', 0, 0, 0, 1, 0, 0, 0, 8}},
		{1 << 40, []byte{0, 0, 0, 1, 'j', 'x', 'l', 'c', 0, 0, 1, 0, 0, 0, 0, 16}},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		bw := boxWriter{w: &buf}
		bw.header(TypeCodestream, tt.n)
		if !bytes.Equal(buf.Bytes(), tt.want) {
			t.Errorf("header for %d bytes = %x, want %x", tt.n, buf.Bytes(), tt.want)
		}
		// The Reader reads the size back.
		z := &Reader{r: bytes.NewReader(buf.Bytes())}
		if _, size, toEOF, err := z.header(); err != nil || toEOF || size != tt.n {
			t.Errorf("header for %d bytes read back as %d, %v, %v", tt.n, size, toEOF, err)
		}
	}
}

func FuzzWrite(f *testing.F) {
	f.Add(codestream, uint8(10), 0, []byte("Exif"), []byte{1, 2})
	f.Add(codestream, uint8(0), 3, []byte("brob"), []byte("xml "))
	f.Fuzz(func(t *testing.T, cs []byte, level uint8, partSize int, typ, data []byte) {
		opts := &WriteOptions{Level: int(level), PartSize: partSize}
		if len(typ) >= 4 {
			opts.Boxes = []Box{{BoxType(typ[:4]), data}}
		}
		var buf bytes.Buffer
		if err := Write(&buf, cs, opts); err != nil {
			if !errors.As(err, new(FormatError)) {
				t.Fatalf("Write returned %v", err)
			}
			if buf.Len() != 0 {
				t.Fatalf("Write wrote %d bytes before failing", buf.Len())
			}
			return
		}
		got, z, err := readAll(buf.Bytes(), nil)
		if err != nil {
			t.Fatalf("reading what Write wrote: %v", err)
		}
		wantLevel := int(level)
		if wantLevel == 0 {
			wantLevel = 5
		}
		wantBoxes := opts.Boxes
		if wantBoxes != nil && wantBoxes[0].Data == nil {
			wantBoxes = []Box{{wantBoxes[0].Type, []byte{}}}
		}
		if !bytes.Equal(got, cs) || z.Level() != wantLevel || !reflect.DeepEqual(z.Boxes(), wantBoxes) {
			t.Fatalf("read back %x, level %d, boxes %q", got, z.Level(), z.Boxes())
		}
	})
}
