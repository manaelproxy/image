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
			name: "jbrd between jxlp parts",
			file: file(
				box("jxlp", be32(0), codestream[:4]),
				box("jbrd", []byte{2}),
				box("jxlp", be32(1|lastPart), codestream[4:]),
			),
			level: 5,
			boxes: []Box{{TypeJPEGReconstruction, []byte{2}}},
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

func TestReadJPEGReconstructionOffset(t *testing.T) {
	jbrd := box("jbrd", []byte{2})
	tests := []struct {
		name   string
		file   []byte
		offset uint64
		ok     bool
	}{
		{name: "naked codestream", file: codestream},
		{name: "no jbrd", file: file(box("jxlc", codestream))},
		{name: "before jxlc", file: file(jbrd, box("jxlc", codestream)), ok: true},
		{name: "before jxlp", file: file(jbrd, box("jxlp", be32(lastPart), codestream)), ok: true},
		{
			name:   "between jxlp parts",
			file:   file(box("jxlp", be32(0), codestream[:4]), jbrd, box("jxlp", be32(1|lastPart), codestream[4:])),
			offset: 4,
			ok:     true,
		},
		{
			name: "after empty and other parts",
			file: file(
				box("jxlp", be32(0), codestream[:3]),
				box("jxlp", be32(1)),
				largeBox("jxlp", be32(2), codestream[3:7]),
				box("Exif", be32(0)),
				jbrd,
				eofBox("jxlp", be32(3|lastPart), codestream[7:]),
			),
			offset: 7,
			ok:     true,
		},
	}
	for _, tt := range tests {
		for _, keep := range []bool{false, true} {
			name := tt.name + "/skip"
			if keep {
				name = tt.name + "/keep"
			}
			t.Run(name, func(t *testing.T) {
				z, err := NewReader(iotest.OneByteReader(bytes.NewReader(tt.file)), keep)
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
				offset, ok := z.JPEGReconstructionOffset()
				if offset != tt.offset || ok != tt.ok {
					t.Errorf("JPEGReconstructionOffset = %d, %t, want %d, %t", offset, ok, tt.offset, tt.ok)
				}
			})
		}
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
		{"jbrd after the last jxlp", file(box("jxlp", be32(0), codestream[:4]), box("jxlp", be32(1|lastPart), codestream[4:]), box("jbrd")), FormatError("")},
		{"jbrd before and between jxlp", file(box("jbrd"), box("jxlp", be32(0), codestream[:4]), box("jbrd"), box("jxlp", be32(1|lastPart), codestream[4:])), FormatError("")},
		{"two jbrd between jxlp", file(box("jxlp", be32(0), codestream[:4]), box("jbrd"), box("jbrd"), box("jxlp", be32(1|lastPart), codestream[4:])), FormatError("")},
		{"jxll between jxlp", file(box("jxlp", be32(0), codestream[:4]), box("jxll", []byte{5}), box("jxlp", be32(1|lastPart), codestream[4:])), FormatError("")},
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

// TestReadSizesPast32Bits checks 64-bit box sizes that are a valid one
// plus 2^31, which an int of 32 bits turns negative, or plus 2^32 or
// 2^32 + 2^31, which a size truncated to 32 bits turns back into the
// valid one or a negative one, in each box of a file: metadata before
// and after the codestream, a 'brob' box, 'jxlp' parts and a 'jxlc' box.
// Each makes the box end past the end of the file, so the file ends
// early whether the Reader keeps or skips the box. The valid sizes are
// read, so the files differ from a valid one only in the size.
func TestReadSizesPast32Bits(t *testing.T) {
	// sized returns a box with a 64-bit size of extra more than its own.
	sized := func(typ string, extra uint64, payload ...[]byte) []byte {
		b := largeBox(typ, payload...)
		binary.BigEndian.PutUint64(b[8:16], uint64(len(b))+extra)
		return b
	}
	xml := []byte("<x:xmpmeta/>")
	for _, tt := range []struct {
		name string
		file func(extra uint64) []byte
	}{
		{"Exif before the codestream", func(extra uint64) []byte {
			return file(sized("Exif", extra, be32(0), []byte("II*\x00")), box("jxlc", codestream))
		}},
		{"xml after the codestream", func(extra uint64) []byte {
			return file(box("jxlc", codestream), sized("xml ", extra, xml))
		}},
		{"brob", func(extra uint64) []byte {
			return file(sized("brob", extra, []byte("xml "), xml), box("jxlc", codestream))
		}},
		{"first jxlp", func(extra uint64) []byte {
			return file(sized("jxlp", extra, be32(0), codestream[:4]), box("jxlp", be32(1|lastPart), codestream[4:]))
		}},
		{"last jxlp", func(extra uint64) []byte {
			return file(box("jxlp", be32(0), codestream[:4]), sized("jxlp", extra, be32(1|lastPart), codestream[4:]))
		}},
		{"jxlc", func(extra uint64) []byte {
			return file(sized("jxlc", extra, codestream))
		}},
	} {
		for _, extra := range []uint64{0, 1 << 31, 1 << 32, 1<<32 + 1<<31} {
			for _, keep := range []bool{false, true} {
				var cs []byte
				z, err := NewReader(bytes.NewReader(tt.file(extra)), keep)
				if err == nil {
					cs, err = io.ReadAll(z)
				}
				switch {
				case extra == 0 && err != nil:
					t.Errorf("%s, keep %v: %v", tt.name, keep, err)
				case extra == 0 && !bytes.Equal(cs, codestream):
					t.Errorf("%s, keep %v: codestream %x, want %x", tt.name, keep, cs, codestream)
				case extra != 0 && err != io.ErrUnexpectedEOF:
					t.Errorf("%s, keep %v, %d bytes too many: %v, want %v", tt.name, keep, extra, err, io.ErrUnexpectedEOF)
				}
			}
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

// TestReadStopAtCodestreamEnd checks that after StopAtCodestreamEnd, Read
// returns the codestream, of one box or of several 'jxlp' boxes, and
// then io.EOF without reading what follows it: a reader that returns an
// error after the codestream, as a truncated or malformed box would make
// Read return one otherwise, and a naked codestream, which ends the file.
func TestReadStopAtCodestreamEnd(t *testing.T) {
	errTest := errors.New("read past the codestream")
	for _, c := range []struct {
		name string
		file []byte
	}{
		{"jxlc", file(box("Exif", be32(0)), box("jxlc", codestream))},
		{"jxlp", file(box("jxlp", be32(0), codestream[:4]), box("xml "), box("jxlp", be32(1|1<<31), codestream[4:]))},
		{"naked", codestream},
	} {
		t.Run(c.name, func(t *testing.T) {
			z, err := NewReader(&errReader{data: c.file, err: errTest}, false)
			if err != nil {
				t.Fatal(err)
			}
			z.StopAtCodestreamEnd()
			cs, err := io.ReadAll(z)
			if c.name == "naked" {
				// A naked codestream ends where the file does, so its
				// end is the reader's error.
				if err != errTest {
					t.Errorf("ReadAll: %v, want %v", err, errTest)
				}
				return
			}
			if err != nil || !bytes.Equal(cs, codestream) {
				t.Errorf("ReadAll = %x, %v, want %x", cs, err, codestream)
			}
		})
	}
	// Without it, Read reads the box after the codestream, and returns
	// the error of the reader.
	z, err := NewReader(&errReader{data: file(box("jxlc", codestream)), err: errTest}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(z); err != errTest {
		t.Errorf("ReadAll without StopAtCodestreamEnd: %v, want %v", err, errTest)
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
