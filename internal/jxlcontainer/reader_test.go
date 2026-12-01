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
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"testing"
	"testing/iotest"
)

// codestream is a stand-in for a codestream: the reader does not look past
// its signature.
var codestream = []byte{0xff, 0x0a, 1, 2, 3, 4, 5, 6, 7, 8, 9}

// box returns a box with a 32-bit size.
func box(t string, payload ...[]byte) []byte {
	p := bytes.Join(payload, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(p)))
	return append(append(b, t...), p...)
}

// largeBox returns a box with a 64-bit size.
func largeBox(t string, payload ...[]byte) []byte {
	p := bytes.Join(payload, nil)
	b := binary.BigEndian.AppendUint32(nil, 1)
	b = append(b, t...)
	b = binary.BigEndian.AppendUint64(b, uint64(16+len(p)))
	return append(b, p...)
}

// eofBox returns a box whose size of 0 extends it to the end of the file.
func eofBox(t string, payload ...[]byte) []byte {
	return append(append([]byte{0, 0, 0, 0}, t...), bytes.Join(payload, nil)...)
}

func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// head is the signature box and the 'ftyp' box that start every file.
var head = bytes.Join([][]byte{containerSignature, box("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))}, nil)

func file(boxes ...[]byte) []byte {
	return bytes.Join(append([][]byte{head}, boxes...), nil)
}

// version1 is file with an 'ftyp' box of minor version 1, which allows
// 'jxlp' boxes out of order.
func version1(boxes ...[]byte) []byte {
	b := file(boxes...)
	b[len(containerSignature)+15] = 1
	return b
}

// readAll reads a file with a Reader that keeps its boxes.
func readAll(b []byte, r func(io.Reader) io.Reader) (cs []byte, z *Reader, err error) {
	var src io.Reader = bytes.NewReader(b)
	if r != nil {
		src = r(src)
	}
	z, err = NewReader(src, true)
	if err != nil {
		return nil, nil, err
	}
	cs, err = io.ReadAll(z)
	return cs, z, err
}

func TestRead(t *testing.T) {
	exif := box("Exif", be32(0), []byte("II*\x00"))
	xml := box("xml ", []byte("<x:xmpmeta/>"))
	tests := []struct {
		name  string
		file  []byte
		level int
		boxes []Box
	}{
		{name: "naked codestream", file: codestream, level: 5},
		{name: "jxlc", file: file(box("jxlc", codestream)), level: 5},
		{name: "jxlc to the end of the file", file: file(eofBox("jxlc", codestream)), level: 5},
		{name: "jxlc with a 64-bit size", file: file(largeBox("jxlc", codestream)), level: 5},
		{
			name:  "level and metadata before and after",
			file:  file(box("jxll", []byte{10}), exif, box("jxlc", codestream), xml),
			level: 10,
			boxes: []Box{{TypeExif, []byte("\x00\x00\x00\x00II*\x00")}, {TypeXML, []byte("<x:xmpmeta/>")}},
		},
		{
			name: "jxlp parts with metadata between",
			file: file(
				box("jxlp", be32(0), codestream[:3]),
				xml,
				box("jxlp", be32(1), codestream[3:3]),
				largeBox("jxlp", be32(2), codestream[3:8]),
				eofBox("jxlp", be32(3|lastPart), codestream[8:]),
			),
			level: 5,
			boxes: []Box{{TypeXML, []byte("<x:xmpmeta/>")}},
		},
		{
			name:  "unknown, uuid, jbrd and brob boxes",
			file:  file(box("abcd", []byte{1}), box("uuid", make([]byte, 16)), box("jbrd", []byte{2}), box("brob", []byte("Exif\x01")), box("jxlc", codestream), box("brob", []byte("xml "))),
			level: 5,
			boxes: []Box{
				{BoxType{'a', 'b', 'c', 'd'}, []byte{1}},
				{BoxType{'u', 'u', 'i', 'd'}, make([]byte, 16)},
				{TypeJPEGReconstruction, []byte{2}},
				{TypeBrotli, []byte("Exif\x01")},
				{TypeBrotli, []byte("xml ")},
			},
		},
		{
			name:  "ftyp with more brands, version 1",
			file:  bytes.Join([][]byte{containerSignature, box("ftyp", []byte("jxl \x00\x00\x00\x01jxl isom")), box("brob", []byte("JXL ")), box("jxlp", be32(lastPart), codestream)}, nil),
			level: 5,
			boxes: []Box{{TypeBrotli, []byte("JXL ")}},
		},
		{
			name:  "empty metadata box",
			file:  file(box("Exif"), box("jxlc", codestream)),
			level: 5,
			boxes: []Box{{TypeExif, []byte{}}},
		},
	}
	readers := []struct {
		name string
		wrap func(io.Reader) io.Reader
	}{
		{"whole", nil},
		{"one byte at a time", iotest.OneByteReader},
		{"data with EOF", iotest.DataErrReader},
	}
	for _, tt := range tests {
		for _, rd := range readers {
			t.Run(tt.name+"/"+rd.name, func(t *testing.T) {
				cs, z, err := readAll(tt.file, rd.wrap)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(cs, codestream) {
					t.Errorf("codestream = %x, want %x", cs, codestream)
				}
				if z.Level() != tt.level {
					t.Errorf("Level = %d, want %d", z.Level(), tt.level)
				}
				if len(z.Boxes()) != 0 || len(tt.boxes) != 0 {
					if !reflect.DeepEqual(z.Boxes(), tt.boxes) {
						t.Errorf("Boxes = %q, want %q", z.Boxes(), tt.boxes)
					}
				}
				wantKind := Boxed
				if bytes.Equal(tt.file, codestream) {
					wantKind = Naked
				}
				if z.Kind() != wantKind {
					t.Errorf("Kind = %d, want %d", z.Kind(), wantKind)
				}
			})
		}
	}
}

func TestReadSkipsBoxes(t *testing.T) {
	b := file(box("Exif", be32(0)), box("brob", []byte("xml \x00")), box("jxlc", codestream), eofBox("jumb", []byte{1, 2}))
	z, err := NewReader(bytes.NewReader(b), false)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cs, codestream) {
		t.Errorf("codestream = %x, want %x", cs, codestream)
	}
	if z.Boxes() != nil {
		t.Errorf("Boxes = %q, want none", z.Boxes())
	}
}

func TestReadBoxesBeforeCodestream(t *testing.T) {
	b := file(box("Exif", be32(0)), box("jxlc", codestream), box("xml "))
	z, err := NewReader(bytes.NewReader(b), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(z.Boxes()); got != 1 {
		t.Errorf("before Read, %d boxes, want 1", got)
	}
	if _, err := io.ReadAll(z); err != nil {
		t.Fatal(err)
	}
	if got := len(z.Boxes()); got != 2 {
		t.Errorf("after Read, %d boxes, want 2", got)
	}
}

func TestReadMalformed(t *testing.T) {
	jxlc := box("jxlc", codestream)
	tests := []struct {
		name string
		file []byte
		want error
	}{
		{"empty", nil, io.ErrUnexpectedEOF},
		{"not JPEG XL", []byte("\x89PNG\r\n\x1a\n"), FormatError("")},
		{"one byte of the codestream signature", []byte{0xff}, io.ErrUnexpectedEOF},
		{"partial container signature", containerSignature[:7], io.ErrUnexpectedEOF},
		{"wrong container signature", append(append([]byte{}, containerSignature[:11]...), 0), FormatError("")},
		{"signature only", containerSignature, io.ErrUnexpectedEOF},
		{"no ftyp", bytes.Join([][]byte{containerSignature, jxlc}, nil), FormatError("")},
		{"ftyp with another brand", bytes.Join([][]byte{containerSignature, box("ftyp", []byte("avif\x00\x00\x00\x00avif")), jxlc}, nil), FormatError("")},
		{"ftyp too short", bytes.Join([][]byte{containerSignature, box("ftyp", []byte("jxl \x00\x00\x00\x00jxl")), jxlc}, nil), FormatError("")},
		{"ftyp to the end of the file", bytes.Join([][]byte{containerSignature, eofBox("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))}, nil), io.ErrUnexpectedEOF},
		{"ftyp version 2", bytes.Join([][]byte{containerSignature, box("ftyp", []byte("jxl \x00\x00\x00\x02jxl ")), jxlc}, nil), UnsupportedError("")},
		{"no codestream", file(box("Exif", be32(0))), io.ErrUnexpectedEOF},
		{"truncated header", file(jxlc[:5]), io.ErrUnexpectedEOF},
		{"truncated 64-bit size", file(largeBox("jxlc", codestream)[:12]), io.ErrUnexpectedEOF},
		{"truncated jxlc", file(jxlc[:len(jxlc)-1]), io.ErrUnexpectedEOF},
		{"truncated metadata", file(box("Exif", be32(0))[:10]), io.ErrUnexpectedEOF},
		{"size smaller than header", file([]byte{0, 0, 0, 7, 'j', 'x', 'l', 'c'}), FormatError("")},
		{"64-bit size smaller than header", file([]byte{0, 0, 0, 1, 'j', 'x', 'l', 'c', 0, 0, 0, 0, 0, 0, 0, 15}), FormatError("")},
		{"huge 64-bit size", file([]byte{0, 0, 0, 1, 'E', 'x', 'i', 'f', 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, jxlc), io.ErrUnexpectedEOF},
		{"second signature box", file(containerSignature, jxlc), FormatError("")},
		{"second ftyp", file(box("ftyp", []byte("jxl \x00\x00\x00\x00jxl ")), jxlc), FormatError("")},
		{"two jxlc", file(jxlc, jxlc), FormatError("")},
		{"jxlc and jxlp", file(box("jxlp", be32(lastPart), codestream), jxlc), FormatError("")},
		{"jxlp and jxlc", file(box("jxlp", be32(0), codestream), jxlc), FormatError("")},
		{"jxlp after the last", file(box("jxlp", be32(lastPart), codestream), box("jxlp", be32(1))), FormatError("")},
		{"jxlp not starting at 0", file(box("jxlp", be32(1|lastPart), codestream)), FormatError("")},
		{"jxlp index skipped", file(box("jxlp", be32(0), codestream), box("jxlp", be32(2|lastPart))), FormatError("")},
		{"jxlp index repeated", file(box("jxlp", be32(0), codestream), box("jxlp", be32(0|lastPart))), FormatError("")},
		{"jxlp without the last", file(box("jxlp", be32(0), codestream)), io.ErrUnexpectedEOF},
		{"jxlp to the end without the last flag", file(eofBox("jxlp", be32(0), codestream)), FormatError("")},
		{"jxlp ahead in version 1", version1(box("jxlp", be32(1|lastPart), codestream)), UnsupportedError("")},
		{"jxlp repeated in version 1", version1(box("jxlp", be32(0), codestream), box("jxlp", be32(0|lastPart))), FormatError("")},
		{"64-bit size of 0", file([]byte{0, 0, 0, 1, 'j', 'x', 'l', 'c', 0, 0, 0, 0, 0, 0, 0, 0}, codestream), FormatError("")},
		{"jxlp too short", file(box("jxlp", []byte{0, 0, 0}), jxlc), FormatError("")},
		{"truncated jxlp index", file(eofBox("jxlp", []byte{0x80, 0})), io.ErrUnexpectedEOF},
		{"two jxll", file(box("jxll", []byte{5}), box("jxll", []byte{5}), jxlc), FormatError("")},
		{"jxll after the codestream", file(jxlc, box("jxll", []byte{5})), FormatError("")},
		{"jxll too long", file(box("jxll", []byte{5, 0}), jxlc), FormatError("")},
		{"empty jxll", file(box("jxll"), jxlc), FormatError("")},
		{"jxll of level 7", file(box("jxll", []byte{7}), jxlc), UnsupportedError("")},
		{"two jbrd", file(box("jbrd"), box("jbrd"), jxlc), FormatError("")},
		{"jbrd after the codestream", file(jxlc, box("jbrd")), FormatError("")},
		{"brob too short", file(box("brob", []byte("xml")), jxlc), FormatError("")},
		{"brob of brob", file(box("brob", []byte("brob")), jxlc), FormatError("")},
		{"brob of jxlc", file(box("brob", []byte("jxlc")), jxlc), FormatError("")},
		{"brob of jxli", file(box("brob", []byte("jxli")), jxlc), FormatError("")},
		{"brob of jbrd", file(jxlc, box("brob", []byte("jbrd"))), FormatError("")},
		{"brob to the end too short", file(jxlc, eofBox("brob", []byte("xm"))), FormatError("")},
		{"metadata to the end before the codestream", file(eofBox("Exif", be32(0))), io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		for _, keep := range []bool{false, true} {
			name := tt.name + "/skip"
			if keep {
				name = tt.name + "/keep"
			}
			t.Run(name, func(t *testing.T) {
				var err error
				z, err := NewReader(bytes.NewReader(tt.file), keep)
				if err == nil {
					_, err = io.ReadAll(z)
					if err == nil {
						t.Fatal("no error")
					}
					// The error sticks.
					if _, err2 := z.Read(make([]byte, 1)); err2 != err {
						t.Errorf("second Read returned %v, want %v", err2, err)
					}
				}
				switch tt.want.(type) {
				case FormatError:
					if !errors.As(err, new(FormatError)) {
						t.Errorf("error = %v, want a FormatError", err)
					}
				case UnsupportedError:
					if !errors.As(err, new(UnsupportedError)) {
						t.Errorf("error = %v, want an UnsupportedError", err)
					}
				default:
					if err != tt.want {
						t.Errorf("error = %v, want %v", err, tt.want)
					}
				}
			})
		}
	}
}

func TestReadTooManyBoxes(t *testing.T) {
	boxes := make([][]byte, MaxBoxes+1)
	for i := range boxes {
		boxes[i] = box("Exif")
	}
	b := file(append(boxes, box("jxlc", codestream))...)
	if _, err := NewReader(bytes.NewReader(b), true); !errors.As(err, new(UnsupportedError)) {
		t.Errorf("keeping: error = %v, want an UnsupportedError", err)
	}
	if _, _, err := readAllSkipping(b); err != nil {
		t.Errorf("skipping: %v", err)
	}
}

func readAllSkipping(b []byte) ([]byte, *Reader, error) {
	z, err := NewReader(bytes.NewReader(b), false)
	if err != nil {
		return nil, nil, err
	}
	cs, err := io.ReadAll(z)
	return cs, z, err
}

// errReader returns data, then err.
type errReader struct {
	data []byte
	err  error
}

func (r *errReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestReadError(t *testing.T) {
	errTest := errors.New("test")
	b := file(box("Exif", be32(0)), box("jxlc", codestream), box("xml "))
	for n := 0; n < len(b); n++ {
		_, _, err := readAll(nil, func(io.Reader) io.Reader { return &errReader{data: b[:n], err: errTest} })
		if err != errTest {
			t.Errorf("after %d bytes: error = %v, want the reader's", n, err)
		}
	}
}

func TestDetect(t *testing.T) {
	tests := []struct {
		b    []byte
		kind Kind
		err  error
	}{
		{codestream, Naked, nil},
		{head, Boxed, nil},
		{[]byte{0xff}, 0, io.ErrUnexpectedEOF},
		{containerSignature[:11], 0, io.ErrUnexpectedEOF},
		{nil, 0, io.ErrUnexpectedEOF},
		{[]byte{0xff, 0xd8}, 0, FormatError("not a JPEG XL file")},
		{[]byte{0, 0, 0, 0x0c, 'f', 't', 'y', 'p'}, 0, FormatError("not a JPEG XL file")},
	}
	for _, tt := range tests {
		kind, err := Detect(tt.b)
		if kind != tt.kind || err != tt.err {
			t.Errorf("Detect(%x) = %v, %v, want %v, %v", tt.b, kind, err, tt.kind, tt.err)
		}
	}
}

func FuzzReader(f *testing.F) {
	f.Add(codestream)
	f.Add(file(box("jxll", []byte{5}), box("Exif", be32(0)), box("jxlc", codestream)))
	f.Add(file(box("jxlp", be32(0), codestream[:4]), box("xml "), eofBox("jxlp", be32(1|lastPart), codestream[4:])))
	f.Add(file(largeBox("brob", []byte("xml \x00")), eofBox("jxlc", codestream)))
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
		if !bytes.Equal(cs, cs2) || z.Level() != z2.Level() {
			t.Fatalf("keeping and skipping boxes disagree")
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
