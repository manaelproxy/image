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

package heif

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// node is a box of a test file, parsed into a tree so that a test can
// change one box and write the file again with every size updated. The
// payload of a container is prefix followed by its children.
type node struct {
	typ    string
	prefix []byte
	data   []byte
	kids   []*node
	raw    []byte // if set, the whole box as written, header included
}

// containers are the boxes whose payloads parseTree splits, and the
// size of the fields before their children: the FullBox header, and for
// 'iinf' its entry_count.
var containers = map[string]func(p []byte) int{
	"meta": func([]byte) int { return 4 },
	"iref": func([]byte) int { return 4 },
	"iprp": func([]byte) int { return 0 },
	"grpl": func([]byte) int { return 0 },
	"ipco": func([]byte) int { return 0 },
	"iinf": func(p []byte) int {
		if len(p) > 0 && p[0] == 0 {
			return 6
		}
		return 8
	},
}

func parseTree(t testing.TB, b []byte) []*node {
	t.Helper()
	var ns []*node
	for len(b) > 0 {
		bx, rest, err := nextBox(b)
		if err != nil {
			t.Fatalf("parseTree: %v", err)
		}
		n := &node{typ: string(bx.typ[:])}
		if split, ok := containers[n.typ]; ok {
			k := split(bx.payload)
			n.prefix = bx.payload[:k]
			n.kids = parseTree(t, bx.payload[k:])
		} else {
			n.data = bx.payload
		}
		ns = append(ns, n)
		b = rest
	}
	return ns
}

func (n *node) bytes() []byte {
	if n.raw != nil {
		return n.raw
	}
	if n.kids == nil && n.prefix == nil {
		return appendBox(nil, n.typ, n.data)
	}
	p := append([]byte(nil), n.prefix...)
	for _, k := range n.kids {
		p = append(p, k.bytes()...)
	}
	return appendBox(nil, n.typ, p)
}

func treeBytes(ns []*node) []byte {
	var b []byte
	for _, n := range ns {
		b = append(b, n.bytes()...)
	}
	return b
}

// find returns the first box with the path of types under ns.
func find(t testing.TB, ns []*node, path ...string) *node {
	t.Helper()
	for _, n := range ns {
		if n.typ != path[0] {
			continue
		}
		if len(path) == 1 {
			return n
		}
		return find(t, n.kids, path[1:]...)
	}
	t.Fatalf("no box %q", path)
	return nil
}

// box builds a box for a test.
func testBox(typ string, parts ...[]byte) []byte { return appendBox(nil, typ, parts...) }

func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// testData returns n bytes of item data that differ from item to item.
func testData(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i*7)
	}
	return b
}

// opaque420 is the configuration of an 8-bit 4:2:0 Main profile image at
// level 3.0.
var opaque420 = AV1Config{SeqLevelIdx0: 4, ChromaSubsamplingX: true, ChromaSubsamplingY: true}

// mono8 is the configuration of its alpha image.
var mono8 = AV1Config{SeqLevelIdx0: 4, Monochrome: true, ChromaSubsamplingX: true, ChromaSubsamplingY: true}

// testMDCV is the mastering display of BT.2020 primaries, coded in the
// order green, blue, red that ITU-T H.265 recommends, with the D65 white
// point and a luminance from 0.005 to 1000 cd/m², and testMDCVPayload
// the payload of its 'mdcv' property.
var (
	testMDCV = MasteringDisplay{
		Primaries:    [3][2]uint16{{8500, 39850}, {6550, 2300}, {35400, 14600}},
		WhitePoint:   [2]uint16{15635, 16450},
		MaxLuminance: 10000000,
		MinLuminance: 50,
	}
	testMDCVPayload = cat(u16(8500), u16(39850), u16(6550), u16(2300), u16(35400), u16(14600),
		u16(15635), u16(16450), u32(10000000), u32(50))
)

// testFile returns a File with a primary item and, if alpha is set, an
// alpha image.
func testFile(alpha bool) *File {
	f := &File{Primary: Image{
		Width: 33, Height: 17, Config: opaque420,
		Color: &NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: false},
		Data:  testData(100, 1),
	}}
	if alpha {
		f.Alpha = &Image{Width: 33, Height: 17, Config: mono8, Data: testData(40, 2)}
	}
	return f
}

func mustWrite(t testing.TB, f *File) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, f); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return buf.Bytes()
}

// readBoth reads b with and without the item data. Without data the
// Images must be the same but for their data.
func readBoth(b []byte) (*File, error, *File, error) {
	full, errFull := Read(bytes.NewReader(b), WithData)
	head, errHead := Read(bytes.NewReader(b), HeadersOnly)
	return full, errFull, head, errHead
}

// errorKind classifies an error as Read documents its errors.
func errorKind(err error) string {
	var fe FormatError
	var ue UnsupportedError
	switch {
	case err == nil:
		return "nil"
	case errors.As(err, &fe):
		return "format"
	case errors.As(err, &ue):
		return "unsupported"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "eof"
	}
	return "other: " + err.Error()
}
