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
	"io"
	"reflect"
	"testing"
)

func FuzzReader(f *testing.F) {
	f.Add(codestream)
	f.Add(file(box("jxll", []byte{5}), box("Exif", be32(0)), box("jxlc", codestream)))
	f.Add(file(box("jxlp", be32(0), codestream[:4]), box("xml "), eofBox("jxlp", be32(1|lastPart), codestream[4:])))
	f.Add(file(largeBox("brob", []byte("xml \x00")), eofBox("jxlc", codestream)))
	f.Add(file(box("jxlp", be32(0), codestream[:4]), box("jbrd", []byte{1}), box("jxlp", be32(1|lastPart), codestream[4:])))
	f.Fuzz(func(t *testing.T, b []byte) {
		cs, z, err := readAll(b, nil)
		cs2, z2, err2 := readAllSkipping(b)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Fatalf("unexpected error %v", err)
			}
			if ue == "" && (err2 == nil) != (err == nil) {
				t.Fatalf("keeping boxes returned %v, skipping %v", err, err2)
			}
			return
		}
		if err2 != nil {
			t.Fatalf("keeping boxes succeeded, skipping returned %v", err2)
		}
		offset, ok := z.JPEGReconstructionOffset()
		offset2, ok2 := z2.JPEGReconstructionOffset()
		if !bytes.Equal(cs, cs2) || z.Level() != z2.Level() || offset != offset2 || ok != ok2 {
			t.Fatalf("keeping and skipping boxes disagree")
		}
		if offset > uint64(len(cs)) {
			t.Fatalf("'jbrd' box at %d of a codestream of %d bytes", offset, len(cs))
		}
		if z.Kind() == Naked {
			if !bytes.Equal(cs, b) {
				t.Fatalf("naked codestream changed")
			}
			return
		}
		// Write the file again from what was read, in one 'jxlc' box and in
		// 'jxlp' boxes, and check that it reads the same.
		level := z.Level()
		if level == 5 {
			level = 0
		}
		for _, part := range []int{0, 1, 7} {
			if !hasSignature(cs, codestreamSignature) {
				break
			}
			var buf bytes.Buffer
			if err := Write(&buf, cs, &WriteOptions{Level: level, Boxes: z.Boxes(), PartSize: part}); err != nil {
				if level == 5 || level == 10 || level == 0 {
					t.Fatalf("Write: %v", err)
				}
				return
			}
			cs3, z3, err := readAll(buf.Bytes(), nil)
			if err != nil {
				t.Fatalf("reading what Write wrote: %v", err)
			}
			if !bytes.Equal(cs3, cs) || z3.Level() != z.Level() || !reflect.DeepEqual(z3.Boxes(), z.Boxes()) {
				t.Fatalf("Write did not round-trip")
			}
		}
	})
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
