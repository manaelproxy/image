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
	"io"
	"math"
	"reflect"
	"runtime"
	"slices"
	"testing"
)

// testTree is a file written by Write, as a tree of boxes that a test
// changes. Writing it again moves the offsets in the 'iloc' box with the
// 'mdat' box, as long as the 'iloc' box keeps the layout Write gives it.
type testTree struct {
	nodes     []*node
	dataStart int
	// relocate, if set, is called with the offset of the payload of
	// the 'mdat' box, to set offsets that Write did not lay out.
	relocate func(dataStart int)
}

func newTree(t testing.TB, f *File) *testTree {
	t.Helper()
	b := mustWrite(t, f)
	return &testTree{nodes: parseTree(t, b), dataStart: mdatStart(t, b)}
}

// mdatStart returns the offset of the payload of the 'mdat' box in b.
func mdatStart(t testing.TB, b []byte) int {
	t.Helper()
	off := 0
	for rest := b; len(rest) > 0; {
		if len(rest) >= 8 && binary.BigEndian.Uint32(rest) == 0 && string(rest[4:8]) == "mdat" {
			return off + 8
		}
		bx, next, err := nextBox(rest)
		if err != nil {
			return -1
		}
		if bx.typ == cc("mdat") {
			return off + len(rest) - len(next) - len(bx.payload)
		}
		off += len(rest) - len(next)
		rest = next
	}
	return -1
}

func (tr *testTree) find(t testing.TB, path ...string) *node {
	t.Helper()
	return find(t, tr.nodes, path...)
}

// bytes writes the tree, moving the item offsets with the 'mdat' box.
func (tr *testTree) bytes(t testing.TB) []byte {
	t.Helper()
	b := treeBytes(tr.nodes)
	if tr.relocate != nil {
		tr.relocate(mdatStart(t, b))
		return treeBytes(tr.nodes)
	}
	delta := mdatStart(t, b) - tr.dataStart
	meta := findOptional(tr.nodes, "meta", "iloc")
	if delta == 0 || meta == nil || meta.raw != nil || len(meta.data) < 8 || meta.data[0] != 0 || meta.data[4] != 0x44 || meta.data[5] != 0 {
		return b
	}
	p := meta.data
	n := int(binary.BigEndian.Uint16(p[6:]))
	if len(p) != 8+14*n {
		return b
	}
	p = append([]byte(nil), p...)
	for i := range n {
		o := p[8+14*i+6:]
		binary.BigEndian.PutUint32(o, uint32(int(binary.BigEndian.Uint32(o))+delta))
	}
	meta.data = p
	tr.dataStart += delta
	return treeBytes(tr.nodes)
}

func findOptional(ns []*node, path ...string) *node {
	for _, n := range ns {
		if n.typ == path[0] {
			if len(path) == 1 {
				return n
			}
			return findOptional(n.kids, path[1:]...)
		}
	}
	return nil
}

// remove removes the first box of type typ from ns.
func remove(t *testing.T, ns *[]*node, typ string) {
	t.Helper()
	for i, n := range *ns {
		if n.typ == typ {
			*ns = append((*ns)[:i], (*ns)[i+1:]...)
			return
		}
	}
	t.Fatalf("no box %q to remove", typ)
}

// leaf returns a box that is not a container.
func leaf(typ string, parts ...[]byte) *node { return &node{typ: typ, data: cat(parts...)} }

// addProperty appends a property to 'ipco' and associates it with the
// item with ID id, marked essential if essential is set.
func (tr *testTree) addProperty(t testing.TB, id uint16, essential bool, prop *node) {
	t.Helper()
	ipco := tr.find(t, "meta", "iprp", "ipco")
	ipco.kids = append(ipco.kids, prop)
	tr.associate(t, id, len(ipco.kids), essential)
}

// associate adds an association to the 'ipma' box Write wrote.
func (tr *testTree) associate(t testing.TB, id uint16, index int, essential bool) {
	t.Helper()
	ipma := tr.find(t, "meta", "iprp", "ipma")
	p := ipma.data
	var out []byte
	out = append(out, p[:8]...)
	c := cursor{b: p[8:]}
	for !c.short && len(c.b) > 0 {
		item := c.u16()
		n := c.u8()
		as := c.take(int(n))
		out = append(out, u16(item)...)
		if item == id {
			x := byte(index)
			if essential {
				x |= 0x80
			}
			out = append(append(append(out, n+1), as...), x)
		} else {
			out = append(append(out, n), as...)
		}
	}
	ipma.data = out
}

// setInfe replaces the 'infe' box of an item.
func (tr *testTree) setInfe(t *testing.T, id uint16, version uint8, flags uint32, protection uint16, typ string) {
	t.Helper()
	for _, n := range tr.find(t, "meta", "iinf").kids {
		if binary.BigEndian.Uint16(n.data[4:]) == id {
			n.data = cat(fullBox(version, flags), u16(id), u16(protection), []byte(typ), []byte{0})
			return
		}
	}
	t.Fatalf("no 'infe' box for item %d", id)
}

// property returns the first property of type typ in 'ipco'.
func (tr *testTree) property(t *testing.T, typ string) *node {
	t.Helper()
	return tr.find(t, "meta", "iprp", "ipco", typ)
}

// iloc returns an 'iloc' box of version 1 that places the items with
// IDs 1 and 2 by construction_method method at the given extents, as
// pairs of offset and length.
func iloc(method uint8, base uint32, extents ...[][2]uint32) *node {
	p := cat(fullBox(1, 0), []byte{0x44, 0x40}, u16(uint16(len(extents))))
	for i, es := range extents {
		p = cat(p, u16(uint16(i+1)), u16(uint16(method)), u16(0), u32(base), u16(uint16(len(es))))
		for _, e := range es {
			p = cat(p, u32(e[0]), u32(e[1]))
		}
	}
	return leaf("iloc", p)
}

func TestReadErrors(t *testing.T) {
	type edit func(t *testing.T, tr *testTree)
	meta := func(tr *testTree) *[]*node { return &findOptional(tr.nodes, "meta").kids }
	tests := []struct {
		name string
		edit edit
		kind string
		// head is the kind without data, if it differs.
		head string
	}{
		// File level.
		{"no 'ftyp' first", func(t *testing.T, tr *testTree) { tr.nodes = tr.nodes[1:] }, "format", ""},
		{"two 'ftyp' boxes", func(t *testing.T, tr *testTree) { tr.nodes = append(tr.nodes[:1], tr.nodes...) }, "format", ""},
		{"'ftyp' size", func(t *testing.T, tr *testTree) { tr.nodes[0].data = append(tr.nodes[0].data, 0) }, "format", ""},
		{"'ftyp' too short", func(t *testing.T, tr *testTree) { tr.nodes[0].data = []byte("avif") }, "format", ""},
		{"no 'avif' brand", func(t *testing.T, tr *testTree) { tr.nodes[0].data = []byte("mif1\x00\x00\x00\x00mif1miaf") }, "unsupported", ""},
		{"'avif' only as minor_version", func(t *testing.T, tr *testTree) { tr.nodes[0].data = []byte("mif1avifmif1") }, "unsupported", ""},
		{"'avis' brand", func(t *testing.T, tr *testTree) { tr.nodes[0].data = []byte("avis\x00\x00\x00\x00avifavis") }, "unsupported", ""},
		{"'moov' before 'meta'", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{leaf("moov")}, tr.nodes[1:]...)...)
		}, "unsupported", ""},
		{"'moov' after 'meta'", func(t *testing.T, tr *testTree) { tr.nodes = append(tr.nodes, leaf("moov")) }, "unsupported", "nil"},
		{"no 'meta'", func(t *testing.T, tr *testTree) { remove(t, &tr.nodes, "meta") }, "eof", ""},
		{"two 'meta' boxes", func(t *testing.T, tr *testTree) { tr.nodes = append(tr.nodes, tr.nodes[1]) }, "format", "nil"},
		{"box smaller than its header", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{{raw: cat(u32(7), []byte("free"))}}, tr.nodes[1:]...)...)
		}, "format", ""},
		{"64-bit size smaller than its header", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{{raw: cat(u32(1), []byte("free"), u32(0), u32(15))}}, tr.nodes[1:]...)...)
		}, "format", ""},

		// The 'meta' box and the boxes in it.
		{"'meta' version", func(t *testing.T, tr *testTree) { tr.find(t, "meta").prefix = fullBox(1, 0) }, "unsupported", ""},
		{"'meta' too short", func(t *testing.T, tr *testTree) { tr.nodes[1] = &node{raw: testBox("meta", []byte{0})} }, "format", ""},
		{"box past the end of 'meta'", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), &node{raw: cat(u32(100), []byte("free"))})
		}, "format", ""},
		{"box size 0 in 'meta'", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), &node{raw: cat(u32(0), []byte("free"))})
		}, "format", ""},
		{"truncated box header in 'meta'", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), &node{raw: []byte{0, 0, 0}})
		}, "format", ""},
		{"no 'hdlr'", func(t *testing.T, tr *testTree) { remove(t, meta(tr), "hdlr") }, "format", ""},
		{"no 'pitm'", func(t *testing.T, tr *testTree) { remove(t, meta(tr), "pitm") }, "format", ""},
		{"no 'iloc'", func(t *testing.T, tr *testTree) { remove(t, meta(tr), "iloc") }, "format", ""},
		{"no 'iinf'", func(t *testing.T, tr *testTree) { remove(t, meta(tr), "iinf") }, "format", ""},
		{"no 'iprp'", func(t *testing.T, tr *testTree) { remove(t, meta(tr), "iprp") }, "format", ""},
		{"two 'iloc' boxes", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), tr.find(t, "meta", "iloc"))
		}, "format", ""},
		{"'hdlr' handler", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "hdlr").data = cat(fullBox(0, 0), u32(0), []byte("vide"), make([]byte, 13))
		}, "format", ""},
		{"'hdlr' version", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "hdlr").data = cat(fullBox(1, 0), u32(0), []byte("pict"), make([]byte, 13))
		}, "unsupported", ""},
		{"'hdlr' too short", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "hdlr").data = fullBox(0, 0) }, "format", ""},
		{"'pitm' version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "pitm").data = cat(fullBox(2, 0), u32(1)) }, "unsupported", ""},
		{"'pitm' too short", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "pitm").data = cat(fullBox(1, 0), u16(1)) }, "format", ""},
		{"'pitm' without version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "pitm").data = []byte{0} }, "format", ""},
		{"primary item not in 'iinf'", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "pitm").data = cat(fullBox(0, 0), u16(3)) }, "format", ""},
		{"hidden primary item", func(t *testing.T, tr *testTree) { tr.setInfe(t, 1, 2, 1, 0, "av01") }, "format", ""},
		{"protected primary item", func(t *testing.T, tr *testTree) { tr.setInfe(t, 1, 2, 0, 1, "av01") }, "unsupported", ""},
		{"overlay primary item", func(t *testing.T, tr *testTree) { tr.setInfe(t, 1, 2, 0, 0, "iovl") }, "unsupported", ""},
		{"primary 'infe' version 1", func(t *testing.T, tr *testTree) { tr.setInfe(t, 1, 1, 0, 0, "") }, "unsupported", ""},
		{"primary 'infe' version 4", func(t *testing.T, tr *testTree) { tr.setInfe(t, 1, 4, 0, 0, "av01") }, "unsupported", ""},
		{"'infe' too short", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iinf").kids[0].data = cat(fullBox(2, 0), u16(1), u16(0), []byte("av"))
		}, "format", ""},
		{"two 'infe' boxes for an item", func(t *testing.T, tr *testTree) {
			iinf := tr.find(t, "meta", "iinf")
			iinf.kids[1] = iinf.kids[0]
		}, "format", ""},
		{"'iinf' entry_count", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iinf").prefix = cat(fullBox(0, 0), u16(3)) }, "format", ""},
		{"'iinf' version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iinf").prefix = cat(fullBox(2, 0), u32(2)) }, "unsupported", ""},
		{"'iinf' too short", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iinf").prefix = cat(fullBox(1, 0), u16(2)) }, "format", ""},
		{"box other than 'infe' in 'iinf'", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iinf").kids[1].typ = "abcd"
		}, "format", ""},

		// 'iloc'.
		{"'iloc' version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iloc").data = cat(fullBox(3, 0), u32(0)) }, "unsupported", ""},
		{"'iloc' field size", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iloc").data = cat(fullBox(0, 0), []byte{0x24, 0}, u16(0))
		}, "format", ""},
		{"'iloc' too short", func(t *testing.T, tr *testTree) {
			loc := tr.find(t, "meta", "iloc")
			loc.data = loc.data[:len(loc.data)-1]
		}, "format", ""},
		{"two 'iloc' entries for an item", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), leaf("idat", make([]byte, 8)))
			tr.nodes[1].kids[2] = iloc(1, 0, [][2]uint32{{0, 4}}, [][2]uint32{{4, 4}})
			p := tr.find(t, "meta", "iloc").data
			binary.BigEndian.PutUint16(p[24:], 1)
		}, "format", ""},
		{"primary item without 'iloc' entry", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "pitm").data = cat(fullBox(0, 0), u16(3))
			tr.find(t, "meta", "iinf").kids[1].data = cat(fullBox(2, 0), u16(3), u16(0), []byte("av01\x00"))
			p := tr.find(t, "meta", "iprp", "ipma").data
			binary.BigEndian.PutUint16(p[8:], 3)
		}, "format", ""},
		{"construction_method 2", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = iloc(2, 0, [][2]uint32{{0, 4}}, [][2]uint32{{0, 4}})
		}, "unsupported", ""},
		{"reserved construction_method", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = iloc(3, 0, [][2]uint32{{0, 4}}, [][2]uint32{{0, 4}})
		}, "format", ""},
		{"item data in another file", func(t *testing.T, tr *testTree) {
			p := tr.find(t, "meta", "iloc").data
			p[10] = 1 // data_reference_index of the first item
		}, "unsupported", ""},
		{"item without extents", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = iloc(0, 0, nil, nil)
		}, "format", ""},
		{"extents without lengths", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = leaf("iloc", cat(fullBox(0, 0), []byte{0x40, 0}, u16(1), u16(1), u16(0), u16(1), u32(0)))
		}, "unsupported", ""},
		{"extent of length 0", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = iloc(0, 0, [][2]uint32{{0, 0}})
		}, "unsupported", ""},
		{"extent offset overflow", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = leaf("iloc", cat(fullBox(1, 0), []byte{0x88, 0x80}, u16(1),
				u16(1), u16(0), u16(0), u32(0xffffffff), u32(0xffffffff), u16(1), u32(0xffffffff), u32(0xffffffff), u32(0), u32(1)))
		}, "format", ""},
		{"extent end overflow", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = leaf("iloc", cat(fullBox(1, 0), []byte{0x88, 0}, u16(1),
				u16(1), u16(0), u16(0), u16(1), u32(0x7fffffff), u32(0xffffffff), u32(0x80000000), u32(1)))
		}, "format", ""},
		{"extent past the end of the file", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = iloc(0, 0, [][2]uint32{{0, 1 << 20}}, [][2]uint32{{0, 4}})
		}, "eof", "nil"},
		{"extent in 'idat' without 'idat'", func(t *testing.T, tr *testTree) {
			tr.nodes[1].kids[2] = iloc(1, 0, [][2]uint32{{0, 1}})
		}, "format", ""},
		{"extent past the end of 'idat'", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), leaf("idat", make([]byte, 8)))
			tr.nodes[1].kids[2] = iloc(1, 4, [][2]uint32{{0, 5}})
		}, "format", ""},
		{"extents longer than 'idat'", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), leaf("idat", make([]byte, 8)))
			tr.nodes[1].kids[2] = iloc(1, 0, [][2]uint32{{0, 8}, {0, 8}})
		}, "format", ""},

		// Item data that overlaps, which is checked in the file only
		// with data.
		{"overlapping extents of an item", func(t *testing.T, tr *testTree) {
			tr.relocate = func(start int) {
				s := uint32(start)
				tr.nodes[1].kids[2] = iloc(0, 0, [][2]uint32{{s, 60}, {s + 59, 41}}, [][2]uint32{{s + 100, 40}})
			}
			tr.relocate(0)
		}, "format", "nil"},
		{"alpha image data in the primary item's", func(t *testing.T, tr *testTree) {
			tr.relocate = func(start int) {
				s := uint32(start)
				tr.nodes[1].kids[2] = iloc(0, 0, [][2]uint32{{s, 100}}, [][2]uint32{{s + 60, 40}})
			}
			tr.relocate(0)
		}, "format", "nil"},
		{"alpha image data in 'idat' in the primary item's", func(t *testing.T, tr *testTree) {
			*meta(tr) = append(*meta(tr), leaf("idat", make([]byte, 16)))
			tr.nodes[1].kids[2] = iloc(1, 0, [][2]uint32{{0, 8}}, [][2]uint32{{7, 8}})
		}, "format", ""},

		// 'iref'.
		{"'iref' version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iref").prefix = fullBox(2, 0) }, "unsupported", ""},
		{"'iref' too short", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iref").prefix = []byte{} }, "format", ""},
		{"'auxl' too short", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iref", "auxl").data = cat(u16(2), u16(2), u16(1))
		}, "format", ""},

		// 'iprp'.
		{"no 'ipco'", func(t *testing.T, tr *testTree) { remove(t, &tr.find(t, "meta", "iprp").kids, "ipco") }, "format", ""},
		{"two 'ipco' boxes", func(t *testing.T, tr *testTree) {
			iprp := tr.find(t, "meta", "iprp")
			iprp.kids = append(iprp.kids, iprp.kids[0])
		}, "format", ""},
		{"'ipma' version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iprp", "ipma").data[0] = 2 }, "unsupported", ""},
		{"'ipma' too short", func(t *testing.T, tr *testTree) {
			ipma := tr.find(t, "meta", "iprp", "ipma")
			ipma.data = ipma.data[:len(ipma.data)-1]
		}, "format", ""},
		{"'ipma' without version", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iprp", "ipma").data = []byte{0} }, "format", ""},
		{"two 'ipma' entries for an item", func(t *testing.T, tr *testTree) {
			iprp := tr.find(t, "meta", "iprp")
			iprp.kids = append(iprp.kids, leaf("ipma", fullBox(1, 0), u32(1), u32(1), []byte{1, 1}))
		}, "format", ""},
		{"property index past 'ipco'", func(t *testing.T, tr *testTree) { tr.associate(t, 2, 100, false) }, "format", ""},
		{"box past the end of 'ipco'", func(t *testing.T, tr *testTree) {
			ipco := tr.find(t, "meta", "iprp", "ipco")
			ipco.kids = append(ipco.kids, &node{raw: cat(u32(9), []byte("free"))})
		}, "format", ""},

		// Properties.
		{"no 'ispe'", func(t *testing.T, tr *testTree) { tr.property(t, "ispe").typ = "free" }, "format", ""},
		{"no 'av1C'", func(t *testing.T, tr *testTree) {
			tr.property(t, "av1C").typ = "free"
			p := tr.find(t, "meta", "iprp", "ipma").data
			p[bytes.IndexByte(p, 0x83)] = 0x03
		}, "format", ""},
		{"'ispe' zero width", func(t *testing.T, tr *testTree) { tr.property(t, "ispe").data = cat(fullBox(0, 0), u32(0), u32(17)) }, "format", ""},
		{"'ispe' too short", func(t *testing.T, tr *testTree) { tr.property(t, "ispe").data = cat(fullBox(0, 0), u32(33)) }, "format", ""},
		{"'ispe' without version", func(t *testing.T, tr *testTree) { tr.property(t, "ispe").data = nil }, "format", ""},
		{"'ispe' version", func(t *testing.T, tr *testTree) { tr.property(t, "ispe").data[0] = 1 }, "format", ""},
		{"essential 'ispe' version", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("ispe", fullBox(1, 0), u32(33), u32(17)))
		}, "unsupported", ""},
		{"two 'ispe' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("ispe", fullBox(0, 0), u32(33), u32(17)))
		}, "format", ""},
		{"unknown essential property", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, true, leaf("abcd")) }, "unsupported", ""},
		{"essential 'a1op'", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, true, leaf("a1op", []byte{0})) }, "unsupported", ""},
		{"essential 'lsel'", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, true, leaf("lsel", u16(0))) }, "unsupported", ""},
		{"'pixi' channels", func(t *testing.T, tr *testTree) { tr.property(t, "pixi").data = cat(fullBox(0, 0), []byte{1, 8}) }, "format", ""},
		{"'pixi' bit depth", func(t *testing.T, tr *testTree) {
			tr.property(t, "pixi").data = cat(fullBox(0, 0), []byte{3, 8, 10, 8})
		}, "format", ""},
		{"'pixi' too short", func(t *testing.T, tr *testTree) { tr.property(t, "pixi").data = cat(fullBox(0, 0), []byte{3, 8, 8}) }, "format", ""},
		{"'pixi' without version", func(t *testing.T, tr *testTree) { tr.property(t, "pixi").data = []byte{0, 0} }, "format", ""},
		{"two 'pixi' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("pixi", fullBox(0, 0), []byte{3, 8, 8, 8}))
		}, "format", ""},
		{"'av1C' marker", func(t *testing.T, tr *testTree) { tr.property(t, "av1C").data[0] = 0x01 }, "format", ""},
		{"'av1C' too short", func(t *testing.T, tr *testTree) { tr.property(t, "av1C").data = []byte{0x81, 0, 0} }, "format", ""},
		{"'av1C' fields", func(t *testing.T, tr *testTree) { tr.property(t, "av1C").data[1] = 1<<5 | 4 }, "format", ""},
		{"'av1C' reserved profile", func(t *testing.T, tr *testTree) { tr.property(t, "av1C").data[1] = 3 << 5 }, "unsupported", ""},
		{"essential 'av1C' version", func(t *testing.T, tr *testTree) { tr.property(t, "av1C").data[0] = 0x82 }, "unsupported", ""},
		{"two 'av1C' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("av1C", appendAV1Config(nil, &opaque420)))
		}, "format", ""},
		{"'colr' too short", func(t *testing.T, tr *testTree) { tr.property(t, "colr").data = []byte("nclx\x00\x01") }, "format", ""},
		{"'colr' without type", func(t *testing.T, tr *testTree) { tr.property(t, "colr").data = []byte("ncl") }, "format", ""},
		{"two 'nclx' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("colr", appendNCLX(nil, &NCLX{})))
		}, "format", ""},
		{"two ICC profiles", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("colr", []byte("prof")))
			tr.addProperty(t, 1, false, leaf("colr", []byte("rICC")))
		}, "format", ""},
		{"essential unknown colour type", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("colr", []byte("nclc\x00\x01\x00\x01\x00\x01")))
		}, "unsupported", ""},
		{"'auxC' on the primary item", func(t *testing.T, tr *testTree) {
			tr.associate(t, 1, len(tr.find(t, "meta", "iprp", "ipco").kids), false)
		}, "format", ""},
		{"'auxC' too short", func(t *testing.T, tr *testTree) { tr.property(t, "auxC").data = []byte{0} }, "format", ""},
		{"'auxC' not terminated", func(t *testing.T, tr *testTree) {
			tr.property(t, "auxC").data = cat(fullBox(0, 0), []byte(AlphaAuxType))
		}, "format", ""},
		{"two 'auxC' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 2, false, leaf("auxC", fullBox(0, 0), []byte(AlphaAuxType+"\x00")))
		}, "format", ""},
		{"'pasp' 2:1", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, false, leaf("pasp", u32(2), u32(1))) }, "format", ""},
		{"'pasp' 0:0", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, false, leaf("pasp", u32(0), u32(0))) }, "format", ""},
		{"'pasp' too short", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, false, leaf("pasp", u32(1))) }, "format", ""},
		{"'mdcv' too short", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("mdcv", testMDCVPayload[:mdcvSize-1]))
		}, "format", ""},
		{"'mdcv' too long", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("mdcv", testMDCVPayload, []byte{0}))
		}, "format", ""},
		{"two 'mdcv' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("mdcv", testMDCVPayload))
			tr.addProperty(t, 1, true, leaf("mdcv", make([]byte, mdcvSize)))
		}, "format", ""},
		{"'clli' too short", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, false, leaf("clli", u16(1))) }, "format", ""},
		{"'clli' as a FullBox", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("clli", fullBox(0, 0), u16(1000), u16(400)))
		}, "format", ""},
		{"two 'clli' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("clli", u16(1000), u16(400)))
			tr.addProperty(t, 1, false, leaf("clli", u16(1000), u16(400)))
		}, "format", ""},
		{"'clap' zero denominator", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("clap", u32(1), u32(1), u32(1), u32(0), u32(0), u32(1), u32(0), u32(1)))
		}, "format", ""},
		{"'clap' too short", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, true, leaf("clap", u32(1))) }, "format", ""},
		{"'irot' too short", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, true, leaf("irot")) }, "format", ""},
		{"'imir' too short", func(t *testing.T, tr *testTree) { tr.addProperty(t, 1, true, leaf("imir")) }, "format", ""},
		{"two 'irot' properties", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("irot", []byte{1}))
			tr.addProperty(t, 1, true, leaf("irot", []byte{2}))
		}, "format", ""},

		// The alpha image.
		{"two alpha images", func(t *testing.T, tr *testTree) {
			iinf := tr.find(t, "meta", "iinf")
			iinf.prefix = cat(fullBox(0, 0), u16(3))
			iinf.kids = append(iinf.kids, leaf("infe", fullBox(2, 0), u16(3), u16(0), []byte("av01\x00")))
			iref := tr.find(t, "meta", "iref")
			iref.kids = append(iref.kids, leaf("auxl", u16(3), u16(1), u16(1)))
			ipma := tr.find(t, "meta", "iprp", "ipma")
			ipma.data = cat(ipma.data, u16(3), []byte{1, 7})
			binary.BigEndian.PutUint32(ipma.data[4:], 3)
		}, "format", ""},
		{"alpha image of another type", func(t *testing.T, tr *testTree) { tr.setInfe(t, 2, 2, 0, 0, "iovl") }, "unsupported", ""},
		{"alpha image not in 'iinf'", func(t *testing.T, tr *testTree) {
			iinf := tr.find(t, "meta", "iinf")
			iinf.prefix = cat(fullBox(0, 0), u16(1))
			iinf.kids = iinf.kids[:1]
		}, "format", ""},
		{"alpha image not monochrome", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iprp", "ipco").kids[4].data = cat(fullBox(0, 0), []byte{3, 8, 8, 8})
			tr.find(t, "meta", "iprp", "ipco").kids[5].data = appendAV1Config(nil, &opaque420)
		}, "format", ""},
		{"alpha image bit depth", func(t *testing.T, tr *testTree) {
			c := mono8
			c.HighBitdepth = true
			tr.find(t, "meta", "iprp", "ipco").kids[4].data = cat(fullBox(0, 0), []byte{1, 10})
			tr.find(t, "meta", "iprp", "ipco").kids[5].data = appendAV1Config(nil, &c)
		}, "format", ""},
		{"alpha image size", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 2, false, leaf("ispe", fullBox(0, 0), u32(32), u32(17)))
			p := tr.find(t, "meta", "iprp", "ipma").data
			// Drop the alpha image's association with the shared 'ispe'.
			i := bytes.Index(p, []byte{0, 2, 5})
			p[i+3] = 0
		}, "unsupported", ""},
		{"alpha image with an unknown essential property", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 2, true, leaf("abcd"))
		}, "unsupported", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTree(t, testFile(true))
			tt.edit(t, tr)
			b := tr.bytes(t)
			full, errFull, _, errHead := readBoth(b)
			if got := errorKind(errFull); got != tt.kind {
				t.Errorf("Read returned %v (%s), want %s", errFull, got, tt.kind)
			}
			head := tt.head
			if head == "" {
				head = tt.kind
			}
			if got := errorKind(errHead); got != head {
				t.Errorf("Read without data returned %v (%s), want %s", errHead, got, head)
			}
			if errFull == nil {
				t.Logf("Read returned %+v", full)
			}
		})
	}
}

// TestReadVariants checks valid files that Write does not produce.
func TestReadVariants(t *testing.T) {
	type edit func(t *testing.T, tr *testTree)
	meta := func(tr *testTree) *[]*node { return &findOptional(tr.nodes, "meta").kids }
	tests := []struct {
		name   string
		edit   edit
		change func(f *File)
	}{
		{"boxes Read skips", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{leaf("free", []byte("x")), {raw: cat(u32(24), []byte("uuid"), make([]byte, 16))}}, tr.nodes[1:]...)...)
			*meta(tr) = append(*meta(tr), leaf("dinf"), leaf("free", []byte("abc")))
			iref := tr.find(t, "meta", "iref")
			iref.kids = append(iref.kids, leaf("thmb", u16(1), u16(1), u16(2)))
			tr.find(t, "meta", "iprp").kids = append(tr.find(t, "meta", "iprp").kids, leaf("free"))
		}, nil},
		{"'ftyp' with other brands", func(t *testing.T, tr *testTree) {
			tr.nodes[0].data = []byte("mif1\x00\x00\x00\x01mif1heicavif")
		}, nil},
		{"'ftyp' without compatible brands", func(t *testing.T, tr *testTree) {
			tr.nodes[0].data = []byte("avif\x00\x00\x00\x00")
		}, nil},
		{"'mdat' with a 64-bit size", func(t *testing.T, tr *testTree) {
			mdat := tr.find(t, "mdat")
			mdat.raw = cat(u32(1), []byte("mdat"), u32(0), u32(uint32(16+len(mdat.data))), mdat.data)
		}, nil},
		{"'mdat' to the end of the file", func(t *testing.T, tr *testTree) {
			mdat := tr.find(t, "mdat")
			mdat.raw = cat(u32(0), []byte("mdat"), mdat.data)
		}, nil},
		{"'meta' to the end of the file", func(t *testing.T, tr *testTree) {
			// Move the item data into 'idat', before the 'meta' box
			// that extends to the end.
			f := testFile(true)
			*meta(tr) = append(*meta(tr), leaf("idat", f.Primary.Data, f.Alpha.Data))
			tr.nodes[1].kids[2] = iloc(1, 0, [][2]uint32{{0, 100}}, [][2]uint32{{100, 40}})
			tr.nodes = tr.nodes[:2]
			m := tr.nodes[1]
			m.raw = testBox("meta", m.bytes()[8:])
			binary.BigEndian.PutUint32(m.raw, 0)
		}, nil},
		{"'pitm' version 1", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "pitm").data = cat(fullBox(1, 0), u32(1)) }, nil},
		{"'iinf' version 1", func(t *testing.T, tr *testTree) { tr.find(t, "meta", "iinf").prefix = cat(fullBox(1, 0), u32(2)) }, nil},
		{"'free' and 'skip' boxes in 'iinf'", func(t *testing.T, tr *testTree) {
			iinf := tr.find(t, "meta", "iinf")
			iinf.kids = []*node{leaf("free"), iinf.kids[0], leaf("skip", []byte("pad")), iinf.kids[1], leaf("free", []byte{0})}
		}, nil},
		{"'infe' version 3", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iinf").kids[0].data = cat(fullBox(3, 0), u32(1), u16(0), []byte("av01Color\x00"))
		}, nil},
		{"'infe' name without terminator", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iinf").kids[0].data = cat(fullBox(2, 0), u16(1), u16(0), []byte("av01"))
		}, nil},
		{"hidden alpha image", func(t *testing.T, tr *testTree) { tr.setInfe(t, 2, 2, 1, 0, "av01") }, nil},
		{"other items", func(t *testing.T, tr *testTree) {
			iinf := tr.find(t, "meta", "iinf")
			iinf.prefix = cat(fullBox(0, 0), u16(4))
			iinf.kids = append(iinf.kids,
				leaf("infe", fullBox(2, 0), u16(3), u16(0), []byte("Exif\x00")),
				leaf("infe", fullBox(1, 0), u16(4), u16(0), []byte("old\x00")))
		}, nil},
		{"'iloc' version 1 with idat", func(t *testing.T, tr *testTree) {
			f := testFile(true)
			*meta(tr) = append(*meta(tr), leaf("idat", []byte("xx"), f.Alpha.Data, f.Primary.Data))
			tr.nodes[1].kids[2] = iloc(1, 2, [][2]uint32{{40, 100}}, [][2]uint32{{0, 40}})
		}, nil},
		{"'iloc' version 2 with several extents", func(t *testing.T, tr *testTree) {
			f := testFile(true)
			*meta(tr) = append(*meta(tr), leaf("idat", f.Primary.Data[60:], f.Alpha.Data, f.Primary.Data[:60]))
			p := cat(fullBox(2, 0), []byte{0x44, 0x44}, u32(2),
				u32(1), u16(1), u16(0), u32(0), u16(2), u32(0), u32(80), u32(60), u32(0), u32(0), u32(40),
				u32(2), u16(1), u16(0), u32(0), u16(1), u32(0), u32(40), u32(40))
			tr.nodes[1].kids[2] = leaf("iloc", p)
		}, nil},
		{"'iloc' with 64-bit fields", func(t *testing.T, tr *testTree) {
			loc := leaf("iloc")
			tr.nodes[1].kids[2] = loc
			tr.relocate = func(start int) {
				// The base offsets hold the data offset, and the
				// extent offsets are 0 and 100.
				loc.data = cat(fullBox(0, 0), []byte{0x88, 0x80}, u16(2),
					u16(1), u16(0), u32(0), u32(uint32(start)), u16(1), u32(0), u32(0), u32(0), u32(100),
					u16(2), u16(0), u32(0), u32(uint32(start)), u16(1), u32(0), u32(100), u32(0), u32(40))
			}
			loc.data = make([]byte, 6+2+2*(2+2+8+2+16))
		}, nil},
		{"'iref' version 1", func(t *testing.T, tr *testTree) {
			iref := tr.find(t, "meta", "iref")
			iref.prefix = fullBox(1, 0)
			iref.kids = []*node{leaf("auxl", u32(2), u16(1), u32(1)), leaf("prem", u32(1), u16(1), u32(2))}
		}, func(f *File) { f.Premultiplied = true }},
		{"two 'auxl' references from the alpha image", func(t *testing.T, tr *testTree) {
			iref := tr.find(t, "meta", "iref")
			iref.kids = append(iref.kids, leaf("auxl", u16(2), u16(2), u16(5), u16(1)))
		}, nil},
		{"'prem' to another item", func(t *testing.T, tr *testTree) {
			iref := tr.find(t, "meta", "iref")
			iref.kids = append(iref.kids, leaf("prem", u16(1), u16(1), u16(7)), leaf("prem", u16(2), u16(1), u16(2)))
		}, nil},
		{"'auxl' to another item", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iref", "auxl").data = cat(u16(2), u16(1), u16(9))
		}, func(f *File) { f.Alpha = nil }},
		{"depth auxiliary image", func(t *testing.T, tr *testTree) {
			tr.property(t, "auxC").data = cat(fullBox(0, 0), []byte("urn:mpeg:mpegB:cicp:systems:auxiliary:depth\x00"))
		}, func(f *File) { f.Alpha = nil }},
		{"'auxC' with a later version", func(t *testing.T, tr *testTree) {
			tr.property(t, "auxC").data[0] = 1
		}, func(f *File) { f.Alpha = nil }},
		{"'ipma' version 1 with 15-bit indices", func(t *testing.T, tr *testTree) {
			tr.find(t, "meta", "iprp", "ipma").data = cat(fullBox(1, 1), u32(2),
				u32(1), []byte{5}, u16(1), u16(2), u16(0x8003), u16(4), u16(0),
				u32(2), []byte{4}, u16(1), u16(5), u16(0x8006), u16(7))
		}, nil},
		{"two 'ipma' boxes", func(t *testing.T, tr *testTree) {
			iprp := tr.find(t, "meta", "iprp")
			iprp.kids = []*node{iprp.kids[0],
				leaf("ipma", fullBox(0, 0), u32(1), u16(1), []byte{4, 1, 2, 0x83, 4}),
				leaf("ipma", fullBox(1, 0), u32(1), u32(2), []byte{4, 1, 5, 0x86, 7})}
		}, nil},
		{"properties Read skips", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("abcd"))
			tr.addProperty(t, 1, true, leaf("cclv", []byte{0}))
			tr.addProperty(t, 1, false, leaf("pasp", u32(1), u32(1)))
			tr.addProperty(t, 1, false, leaf("a1lx", []byte{0, 0, 1, 0, 2, 0, 3}))
			tr.addProperty(t, 1, false, leaf("ispe", fullBox(1, 0)))
			tr.addProperty(t, 1, false, leaf("av1C", []byte{0x82}))
			tr.addProperty(t, 1, false, leaf("colr", []byte("nclc")))
			tr.addProperty(t, 2, false, leaf("colr", []byte("garbage")))
		}, nil},
		{"HDR metadata", func(t *testing.T, tr *testTree) {
			// Read understands 'mdcv' and 'clli' whether essential or
			// not, and ignores those of the alpha image, whatever they
			// hold.
			tr.addProperty(t, 1, true, leaf("mdcv", testMDCVPayload))
			tr.addProperty(t, 1, false, leaf("clli", u16(1000), u16(400)))
			tr.addProperty(t, 2, true, leaf("mdcv", []byte{1}))
			tr.addProperty(t, 2, false, leaf("clli"))
			tr.addProperty(t, 2, false, leaf("clli"))
		}, func(f *File) {
			f.Primary.MasteringDisplay = &testMDCV
			f.Primary.ContentLightLevel = &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400}
		}},
		{"no 'pixi'", func(t *testing.T, tr *testTree) {
			for _, n := range tr.find(t, "meta", "iprp", "ipco").kids {
				if n.typ == "pixi" {
					n.typ = "free"
				}
			}
		}, nil},
		{"ICC profile", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("colr", []byte("prof"), make([]byte, 128)))
		}, nil},
		{"transforms", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, true, leaf("imir", []byte{0xff}))
			tr.addProperty(t, 1, true, leaf("irot", []byte{0xfe}))
			tr.addProperty(t, 1, true, leaf("clap", u32(32), u32(1), u32(16), u32(1), u32(0xffffffff), u32(2), u32(0), u32(1)))
		}, func(f *File) {
			f.Primary.Transforms = []Transform{
				{Kind: MirrorTransform, Axis: 1},
				{Kind: RotationTransform, Angle: 2},
				{Kind: CleanApertureTransform, Aperture: CleanAperture{WidthN: 32, WidthD: 1, HeightN: 16, HeightD: 1, HorizOffN: -1, HorizOffD: 2, VertOffN: 0, VertOffD: 1}},
			}
		}},
		{"property index 0", func(t *testing.T, tr *testTree) { tr.associate(t, 1, 0, true) }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTree(t, testFile(true))
			tt.edit(t, tr)
			b := tr.bytes(t)
			want := testFile(true)
			if tt.change != nil {
				tt.change(want)
			}
			full, errFull, head, errHead := readBoth(b)
			if errFull != nil || errHead != nil {
				t.Fatalf("Read: %v, without data: %v", errFull, errHead)
			}
			if !reflect.DeepEqual(full, want) {
				t.Errorf("Read returned\n%+v\nwant\n%+v", full, want)
			}
			if !reflect.DeepEqual(head, withoutData(want)) {
				t.Errorf("Read without data returned\n%+v\nwant\n%+v", head, withoutData(want))
			}
		})
	}
}

// TestReadTruncated checks every prefix of a file: one that ends before
// the 'meta' box does is truncated, and so, with data, is one that ends
// before the item data.
func TestReadTruncated(t *testing.T) {
	b := mustWrite(t, testFile(true))
	metaEnd := mdatStart(t, b) - 8
	for n := range len(b) {
		full, errFull, head, errHead := readBoth(b[:n:n])
		if errorKind(errFull) != "eof" {
			t.Errorf("%d bytes: Read returned %+v, %v", n, full, errFull)
		}
		if n < metaEnd && errorKind(errHead) != "eof" {
			t.Errorf("%d bytes: Read without data returned %+v, %v", n, head, errHead)
		}
		if n >= metaEnd && errHead != nil {
			t.Errorf("%d bytes: Read without data returned %v", n, errHead)
		}
	}
}

// errReader returns its data and then an error other than io.EOF.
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

// TestReadReaderError checks that an error from the reader is returned as
// is, wherever it happens.
func TestReadReaderError(t *testing.T) {
	b := mustWrite(t, testFile(true))
	for _, n := range []int{0, 3, 8, 30, mdatStart(t, b) - 4, mdatStart(t, b) + 20} {
		if _, err := Read(&errReader{data: b[:n], err: errWrite}, WithData); err != errWrite {
			t.Errorf("error after %d bytes: Read returned %v", n, err)
		}
	}
}

// TestReadDoesNotReadPastMeta checks that Read without data stops after
// the 'meta' box.
func TestReadDoesNotReadPastMeta(t *testing.T) {
	b := mustWrite(t, testFile(true))
	r := bytes.NewReader(b)
	if _, err := Read(r, HeadersOnly); err != nil {
		t.Fatal(err)
	}
	if got, want := len(b)-r.Len(), mdatStart(t, b)-8; got != want {
		t.Errorf("Read read %d bytes, want %d", got, want)
	}
}

// TestReadLargeDeclaredSize checks that a box that declares more bytes
// than the stream holds costs memory in proportion to the stream.
func TestReadLargeDeclaredSize(t *testing.T) {
	b := mustWrite(t, testFile(false))
	tree := parseTree(t, b)
	// A 'meta' box that declares 4 GiB but holds a few hundred bytes.
	meta := tree[1].bytes()
	binary.BigEndian.PutUint32(meta, 0xffffffff)
	in := cat(tree[0].bytes(), meta)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Read(bytes.NewReader(in), HeadersOnly); err != io.ErrUnexpectedEOF {
		t.Errorf("Read returned %v", err)
	}
	runtime.ReadMemStats(&after)
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 4<<20 {
		t.Errorf("Read allocated %d bytes for a %d-byte file", grown, len(in))
	}
}

// iloc64 returns an 'iloc' box of version 1 with 8-byte offsets,
// lengths and base offsets, which places the items with IDs 1 and 2 by
// construction_method method as iloc does.
func iloc64(method uint8, base uint64, extents ...[][2]uint64) *node {
	p := cat(fullBox(1, 0), []byte{0x88, 0x80}, u16(uint16(len(extents))))
	for i, es := range extents {
		p = cat(p, u16(uint16(i+1)), u16(uint16(method)), u16(0), u64(base), u16(uint16(len(es))))
		for _, e := range es {
			p = cat(p, u64(e[0]), u64(e[1]))
		}
	}
	return leaf("iloc", p)
}

// TestReadSizesPast32Bits checks that the 64-bit sizes of boxes and the
// 8-byte offsets, lengths and base offsets of 'iloc' are compared as
// 64-bit values. Each size or offset is a valid one plus 2^31, which an
// int of 32 bits turns negative, or plus 2^32 or more, which it
// truncates to the valid one and so reads the file as valid. The 386
// job in CI runs it with an int of 32 bits.
func TestReadSizesPast32Bits(t *testing.T) {
	// items replaces the 'iloc' box with one of 8-byte fields that
	// places the primary item, which Write puts first in 'mdat', shift
	// bytes later and grow bytes longer than its data, from base.
	// mdatHeader is the size of the header of the 'mdat' box, which
	// follows the 'meta' box.
	items := func(tr *testTree, base, shift, grow uint64, mdatHeader int) {
		tr.relocate = func(int) {
			s := uint64(len(tr.nodes[0].bytes()) + len(tr.nodes[1].bytes()) + mdatHeader)
			tr.nodes[1].kids[2] = iloc64(0, base, [][2]uint64{{s + shift, 100 + grow}}, [][2]uint64{{s + 100, 40}})
		}
		// The box is of the same size whatever its fields, so the
		// offsets are right once relocate is called again.
		tr.relocate(0)
	}
	// largeBox returns a box of type typ with a 64-bit size of extra
	// bytes more than its payload.
	largeBox := func(typ string, extra uint64, payload []byte) *node {
		return &node{raw: cat(u32(1), []byte(typ), u64(16+uint64(len(payload))+extra), payload)}
	}
	tests := []struct {
		name string
		edit func(t *testing.T, tr *testTree)
		kind string
		// head is the kind without data, if it differs.
		head string
	}{
		// The offsets are right, so that the cases below differ from
		// a valid file only in what they add.
		{"8-byte 'iloc' fields", func(t *testing.T, tr *testTree) { items(tr, 0, 0, 0, 8) }, "nil", ""},
		{"'mdat' with a 64-bit size", func(t *testing.T, tr *testTree) {
			items(tr, 0, 0, 0, 16)
			mdat := tr.find(t, "mdat")
			mdat.raw = largeBox("mdat", 0, mdat.data).raw
		}, "nil", ""},

		// Box sizes at the file level.
		{"'free' box 2^31 bytes larger", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{largeBox("free", 1<<31, nil)}, tr.nodes[1:]...)...)
		}, "eof", ""},
		{"'free' box 2^32 bytes larger", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{largeBox("free", 1<<32, nil)}, tr.nodes[1:]...)...)
		}, "eof", ""},
		{"'free' box of the largest size", func(t *testing.T, tr *testTree) {
			tr.nodes = append(tr.nodes[:1], append([]*node{{raw: cat(u32(1), []byte("free"), u64(math.MaxUint64))}}, tr.nodes[1:]...)...)
		}, "eof", ""},
		{"'meta' box 2^32 bytes larger", func(t *testing.T, tr *testTree) {
			tr.nodes[1] = largeBox("meta", 1<<32, tr.nodes[1].bytes()[8:])
		}, "eof", ""},
		{"'mdat' box 2^32 bytes larger", func(t *testing.T, tr *testTree) {
			items(tr, 0, 0, 0, 16)
			mdat := tr.find(t, "mdat")
			mdat.raw = largeBox("mdat", 1<<32, mdat.data).raw
		}, "eof", "nil"},

		// Box sizes inside another box.
		{"box in 'meta' 2^32 bytes larger", func(t *testing.T, tr *testTree) {
			m := tr.find(t, "meta")
			m.kids = append(m.kids, largeBox("free", 1<<32, nil))
		}, "format", ""},
		{"box in 'meta' of the largest size", func(t *testing.T, tr *testTree) {
			m := tr.find(t, "meta")
			m.kids = append(m.kids, &node{raw: cat(u32(1), []byte("free"), u64(math.MaxUint64))})
		}, "format", ""},

		// 'iloc' fields, which are checked against the file only with
		// data.
		{"extent offset 2^31 later", func(t *testing.T, tr *testTree) { items(tr, 0, 1<<31, 0, 8) }, "eof", "nil"},
		{"extent offset 2^32 later", func(t *testing.T, tr *testTree) { items(tr, 0, 1<<32, 0, 8) }, "eof", "nil"},
		{"base_offset of 2^32", func(t *testing.T, tr *testTree) { items(tr, 1<<32, 0, 0, 8) }, "eof", "nil"},
		{"extent length 2^31 longer", func(t *testing.T, tr *testTree) { items(tr, 0, 0, 1<<31, 8) }, "eof", "nil"},
		{"extent length 2^32 longer", func(t *testing.T, tr *testTree) { items(tr, 0, 0, 1<<32, 8) }, "eof", "nil"},
		{"extent offset 2^32 into 'idat'", func(t *testing.T, tr *testTree) {
			f := testFile(true)
			m := tr.find(t, "meta")
			m.kids = append(m.kids, leaf("idat", f.Primary.Data, f.Alpha.Data))
			m.kids[2] = iloc64(1, 0, [][2]uint64{{1 << 32, 100}}, [][2]uint64{{100, 40}})
		}, "format", ""},
		{"extent length 2^32 longer in 'idat'", func(t *testing.T, tr *testTree) {
			f := testFile(true)
			m := tr.find(t, "meta")
			m.kids = append(m.kids, leaf("idat", f.Primary.Data, f.Alpha.Data))
			m.kids[2] = iloc64(1, 0, [][2]uint64{{0, 1<<32 + 100}}, [][2]uint64{{100, 40}})
		}, "format", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTree(t, testFile(true))
			tt.edit(t, tr)
			_, errFull, _, errHead := readBoth(tr.bytes(t))
			if got := errorKind(errFull); got != tt.kind {
				t.Errorf("Read returned %v (%s), want %s", errFull, got, tt.kind)
			}
			head := tt.head
			if head == "" {
				head = tt.kind
			}
			if got := errorKind(errHead); got != head {
				t.Errorf("Read without data returned %v (%s), want %s", errHead, got, head)
			}
		})
	}
}

// TestReadManyAuxiliaryReferences checks that the aux_type of auxiliary
// images is read once per property, however many 'auxl' references and
// items lead to it, so that a long aux_type does not make the work grow
// with their product.
func TestReadManyAuxiliaryReferences(t *testing.T) {
	const items, repeats = 1000, 1000
	tr := newTree(t, testFile(true))
	ipco := tr.find(t, "meta", "iprp", "ipco")
	ipco.kids = append(ipco.kids, leaf("auxC", fullBox(0, 0), bytes.Repeat([]byte("x"), 64<<10), []byte{0}))
	index := byte(len(ipco.kids))
	ipma := tr.find(t, "meta", "iprp", "ipma")
	iref := tr.find(t, "meta", "iref")
	iinf := tr.find(t, "meta", "iinf")
	for id := uint16(3); id < 3+items; id++ {
		iinf.kids = append(iinf.kids, leaf("infe", fullBox(2, 0), u16(id), u16(0), []byte("av01"), []byte{0}))
		ipma.data = cat(ipma.data, u16(id), []byte{1, index})
		iref.kids = append(iref.kids, leaf("auxl", u16(id), u16(1), u16(1)))
	}
	iinf.prefix = cat(fullBox(0, 0), u16(2+items))
	binary.BigEndian.PutUint32(ipma.data[4:], 2+items)
	for range repeats {
		iref.kids = append(iref.kids, leaf("auxl", u16(3), u16(1), u16(1)))
	}
	b := tr.bytes(t)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f, err := Read(bytes.NewReader(b), HeadersOnly)
	runtime.ReadMemStats(&after)
	if err != nil || f.Alpha == nil {
		t.Fatalf("Read returned %+v, %v", f, err)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 32*uint64(len(b)) {
		t.Errorf("Read allocated %d bytes for a %d-byte file", grown, len(b))
	}
}

// maxMetaAlloc is the most that Read allocates for the 'meta' box besides
// the file, which the avif package documents.
const maxMetaAlloc = 4 << 20

// largestMeta returns a tree of a file whose 'meta' box holds as much as
// Read keeps of one: maxEntries items, the primary item and the alpha
// image in maxEntries extents each, an 'ipma' entry of 255 associations
// for every other item, maxEntries properties and as many more that no
// entry can point at, and maxEntries 'cdsc' references.
func largestMeta(t *testing.T) *testTree {
	f := testFile(true)
	f.Primary.Data, f.Alpha.Data = testData(maxEntries, 1), testData(maxEntries, 2)
	tr := newTree(t, f)
	tr.relocate = func(start int) {
		var p, a [][2]uint32
		for i := range maxEntries {
			p = append(p, [2]uint32{uint32(start + i), 1})
			a = append(a, [2]uint32{uint32(start + maxEntries + i), 1})
		}
		tr.nodes[1].kids[2] = iloc(0, 0, p, a)
	}
	tr.relocate(0)
	iinf := tr.find(t, "meta", "iinf")
	ipma := tr.find(t, "meta", "iprp", "ipma")
	ipco := tr.find(t, "meta", "iprp", "ipco")
	iref := tr.find(t, "meta", "iref")
	assoc := bytes.Repeat([]byte{1}, 255)
	for id := uint16(3); id <= maxEntries; id++ {
		iinf.kids = append(iinf.kids, leaf("infe", fullBox(2, 0), u16(id), u16(0), []byte("av01"), []byte{0}))
		ipma.data = append(append(binary.BigEndian.AppendUint16(ipma.data, id), 255), assoc...)
	}
	iinf.prefix = cat(fullBox(0, 0), u16(maxEntries))
	binary.BigEndian.PutUint32(ipma.data[4:], maxEntries)
	for len(ipco.kids) < 2*maxEntries {
		ipco.kids = append(ipco.kids, leaf("abcd"))
	}
	for id := uint16(3); len(iref.kids) < maxEntries; id++ {
		iref.kids = append(iref.kids, leaf("cdsc", u16(id), u16(1), u16(1)))
	}
	return tr
}

// TestReadLargestMeta checks that Read allocates at most maxMetaAlloc
// besides the file for the largest 'meta' box that it reads, with or
// without the data and the metadata.
func TestReadLargestMeta(t *testing.T) {
	if raceEnabled {
		t.Skip("measures allocations, which the race detector adds to")
	}
	b := largestMeta(t).bytes(t)
	for _, d := range []Detail{HeadersOnly, WithData, WithMetadata} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f, err := Read(bytes.NewReader(b), d)
		runtime.ReadMemStats(&after)
		if err != nil || f.Alpha == nil {
			t.Fatalf("Read(%d) returned %+v, %v", d, f, err)
		}
		// The file is read into a buffer that grows, which allocates up
		// to twice its size.
		if grown := after.TotalAlloc - before.TotalAlloc; grown > 2*uint64(len(b))+maxMetaAlloc {
			t.Errorf("Read(%d) allocated %d bytes for a %d-byte file, want at most twice the file and %d", d, grown, len(b), maxMetaAlloc)
		}
	}
}

// TestReadEntryLimits checks that a file with one entry more than
// maxEntries of a kind that Read keeps returns an UnsupportedError.
func TestReadEntryLimits(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(t *testing.T, tr *testTree)
	}{
		{"items", func(t *testing.T, tr *testTree) {
			iinf := tr.find(t, "meta", "iinf")
			iinf.kids = append(iinf.kids, leaf("infe", fullBox(2, 0), u16(maxEntries+1), u16(0), []byte("av01"), []byte{0}))
			iinf.prefix = cat(fullBox(0, 0), u16(maxEntries+1))
		}},
		{"item references", func(t *testing.T, tr *testTree) {
			iref := tr.find(t, "meta", "iref")
			iref.kids = append(iref.kids, leaf("cdsc", u16(3), u16(1), u16(1)))
		}},
		{"extents", func(t *testing.T, tr *testTree) {
			tr.relocate = func(start int) {
				var p [][2]uint32
				for i := range maxEntries + 1 {
					p = append(p, [2]uint32{uint32(start + i), 1})
				}
				tr.nodes[1].kids[2] = iloc(0, 0, p, [][2]uint32{{uint32(start + 2*maxEntries), 1}})
			}
			tr.relocate(0)
		}},
		{"property_index", func(t *testing.T, tr *testTree) {
			ipma := tr.find(t, "meta", "iprp", "ipma")
			ipma.data = cat(fullBox(0, 1), u32(1), u16(1), []byte{1}, u16(maxEntries+1))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := largestMeta(t)
			tc.edit(t, tr)
			if _, err := Read(bytes.NewReader(tr.bytes(t)), WithData); errorKind(err) != "unsupported" {
				t.Errorf("Read returned %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestReadUndeclaredItems checks that Read reads past the 'iloc', 'ipma'
// and 'iref' entries of items that 'iinf' does not declare, duplicates
// included, without keeping them, so that what it allocates does not
// grow with their number, and that an 'auxl' reference to the primary
// item from such an item is malformed.
func TestReadUndeclaredItems(t *testing.T) {
	const entries = 60000
	tr := newTree(t, testFile(true))
	iloc := tr.find(t, "meta", "iloc")
	ipma := tr.find(t, "meta", "iprp", "ipma")
	iref := tr.find(t, "meta", "iref")
	locs := append([]byte(nil), iloc.data...)
	for i := range entries {
		id := uint16(3 + i%2)
		locs = append(binary.BigEndian.AppendUint16(locs, id), 0, 0, 0, 0)
		ipma.data = append(binary.BigEndian.AppendUint16(ipma.data, id), 0)
		iref.kids = append(iref.kids, leaf("abcd", u16(id), u16(1), u16(1)))
	}
	binary.BigEndian.PutUint16(locs[6:], 2+entries)
	binary.BigEndian.PutUint32(ipma.data[4:], 2+entries)
	iloc.data = locs
	b := tr.bytes(t)
	if !raceEnabled {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Read(bytes.NewReader(b), WithData)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if grown := after.TotalAlloc - before.TotalAlloc; grown > 2*uint64(len(b))+64<<10 {
			t.Errorf("Read allocated %d bytes for a %d-byte file", grown, len(b))
		}
	}

	iref.kids = append(iref.kids, leaf("auxl", u16(3), u16(1), u16(1)))
	if _, err := Read(bytes.NewReader(tr.bytes(t)), WithData); errorKind(err) != "format" {
		t.Errorf("Read of an 'auxl' reference from an undeclared item returned %v, want a FormatError", err)
	}
}

// TestReadUncropped checks that Read reports an un-cropped image of the
// primary item, as AVIF Section 2.2.3 has a file include one for a
// clean aperture that is not anchored at the top left: another image
// item that is not hidden, not an auxiliary image and of the primary
// item's size, and only when the primary item has a 'clap' property.
func TestReadUncropped(t *testing.T) {
	// index returns the 1-based index in 'ipco' of the first property
	// of type typ.
	index := func(t *testing.T, tr *testTree, typ string) int {
		t.Helper()
		for i, n := range tr.find(t, "meta", "iprp", "ipco").kids {
			if n.typ == typ {
				return i + 1
			}
		}
		t.Fatalf("no %q property", typ)
		return 0
	}
	ispe := func(t *testing.T, tr *testTree) []int { return []int{index(t, tr, "ispe")} }
	for _, tc := range []struct {
		name  string
		clap  bool
		flags uint32
		props func(t *testing.T, tr *testTree) []int
		want  bool
	}{
		{"image item of the primary item's size", true, 0, ispe, true},
		{"hidden image item", true, 1, ispe, false},
		{"without a 'clap' property", false, 0, ispe, false},
		{"auxiliary image", true, 0, func(t *testing.T, tr *testTree) []int {
			return []int{index(t, tr, "ispe"), index(t, tr, "auxC")}
		}, false},
		{"image item of another size", true, 0, func(t *testing.T, tr *testTree) []int {
			ipco := tr.find(t, "meta", "iprp", "ipco")
			ipco.kids = append(ipco.kids, leaf("ispe", fullBox(0, 0), u32(33), u32(16)))
			return []int{len(ipco.kids)}
		}, false},
		{"'ispe' of a later version", true, 0, func(t *testing.T, tr *testTree) []int {
			ipco := tr.find(t, "meta", "iprp", "ipco")
			ipco.kids = append(ipco.kids, leaf("ispe", fullBox(1, 0), u32(33), u32(17)))
			return []int{len(ipco.kids)}
		}, false},
		{"item without properties", true, 0, func(*testing.T, *testTree) []int { return nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testFile(true)
			if tc.clap {
				f.Primary.Transforms = []Transform{{Kind: CleanApertureTransform, Aperture: CleanAperture{
					WidthN: 16, WidthD: 1, HeightN: 8, HeightD: 1, HorizOffN: 3, HorizOffD: 2, VertOffN: 2, VertOffD: 1,
				}}}
			}
			tr := newTree(t, f)
			iinf := tr.find(t, "meta", "iinf")
			iinf.prefix = cat(fullBox(0, 0), u16(3))
			iinf.kids = append(iinf.kids, leaf("infe", fullBox(2, tc.flags), u16(3), u16(0), []byte("av01\x00")))
			props := tc.props(t, tr)
			ipma := tr.find(t, "meta", "iprp", "ipma")
			ipma.data = cat(ipma.data[:4], u32(3), ipma.data[8:], u16(3), []byte{byte(len(props))})
			for _, p := range props {
				ipma.data = append(ipma.data, byte(p))
			}
			full, errFull, head, errHead := readBoth(tr.bytes(t))
			if errFull != nil || errHead != nil {
				t.Fatalf("Read: %v, without data: %v", errFull, errHead)
			}
			if full.Uncropped != tc.want || head.Uncropped != tc.want {
				t.Errorf("Uncropped %t, and %t without data; want %t", full.Uncropped, head.Uncropped, tc.want)
			}
		})
	}
}

// addMetadataItem adds to tr an item with ID id, of the 'infe' fields
// after item_type given in rest, whose data is appended to the 'mdat'
// box, and a 'cdsc' reference from it to each item of describes.
func (tr *testTree) addMetadataItem(t testing.TB, id uint16, typ string, rest []byte, data []byte, describes ...uint16) {
	t.Helper()
	iinf := tr.find(t, "meta", "iinf")
	iinf.kids = append(iinf.kids, leaf("infe", fullBox(2, 0), u16(id), u16(0), []byte(typ), rest))
	iinf.prefix = cat(fullBox(0, 0), u16(uint16(len(iinf.kids))))
	mdat := tr.find(t, "mdat")
	iloc := tr.find(t, "meta", "iloc")
	n := binary.BigEndian.Uint16(iloc.data[6:])
	iloc.data = cat(iloc.data[:6], u16(n+1), iloc.data[8:], u16(id), u16(0), u16(1), u32(uint32(tr.dataStart+len(mdat.data))), u32(uint32(len(data))))
	mdat.data = cat(mdat.data, data)
	if len(describes) == 0 {
		return
	}
	iref := findOptional(tr.nodes, "meta", "iref")
	if iref == nil {
		iref = &node{typ: "iref", prefix: fullBox(0, 0)}
		m := tr.find(t, "meta")
		m.kids = append(m.kids, iref)
	}
	ref := cat(u16(id), u16(uint16(len(describes))))
	for _, d := range describes {
		ref = cat(ref, u16(d))
	}
	iref.kids = append(iref.kids, leaf("cdsc", ref))
}

// xmpInfe is the 'infe' fields after item_type of a 'mime' item of XMP.
var xmpInfe = []byte("XMP\x00application/rdf+xml\x00")

// exifItem returns the data of an 'Exif' item holding exif after prefix.
func exifItem(prefix, exif string) []byte {
	return cat(u32(uint32(len(prefix))), []byte(prefix), []byte(exif))
}

func TestReadMetadata(t *testing.T) {
	const exif, xmp = "II*\x00\x08\x00\x00\x00exif", "<x:xmpmeta/>"
	icc := func(colourType string, profile []byte) func(t *testing.T, tr *testTree) {
		return func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("colr", []byte(colourType), profile))
		}
	}
	for _, tc := range []struct {
		name string
		edit func(t *testing.T, tr *testTree)
		want Metadata
	}{
		{"none", func(*testing.T, *testTree) {}, Metadata{}},
		{"'prof' ICC profile", icc("prof", []byte("profile")), Metadata{ICCProfile: []byte("profile")}},
		{"'rICC' ICC profile", icc("rICC", []byte("restricted")), Metadata{ICCProfile: []byte("restricted")}},
		{"empty ICC profile", icc("prof", nil), Metadata{}},
		{"Exif and XMP", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", exif), 1)
			tr.addMetadataItem(t, 4, "mime", xmpInfe, []byte(xmp), 1)
		}, Metadata{Exif: []byte(exif), XMP: []byte(xmp)}},
		{"Exif after exif_tiff_header_offset", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("Exif\x00\x00", exif), 1)
		}, Metadata{Exif: []byte(exif)}},
		{"Exif without a byte-order mark", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "not TIFF"), 1)
		}, Metadata{Exif: []byte("not TIFF")}},
		{"empty Exif", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("ab", ""), 1)
		}, Metadata{}},
		{"XMP with an empty content_encoding", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 4, "mime", cat(xmpInfe, []byte{0}), []byte(xmp), 1)
		}, Metadata{XMP: []byte(xmp)}},
		{"first items in 'iinf' order", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 6, "Exif", []byte{0}, exifItem("", "first"), 1)
			tr.addMetadataItem(t, 5, "mime", xmpInfe, []byte("first"), 1)
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "second"), 1)
			tr.addMetadataItem(t, 4, "mime", xmpInfe, []byte("second"), 1)
		}, Metadata{Exif: []byte("first"), XMP: []byte("first")}},
		{"items that do not describe the primary item", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", exif))
			tr.addMetadataItem(t, 4, "mime", xmpInfe, []byte(xmp), 2)
		}, Metadata{}},
		{"items that describe several items", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", exif), 2, 1)
		}, Metadata{Exif: []byte(exif)}},
		{"'mime' item of another content type", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "mime", []byte("\x00text/plain\x00"), []byte("text"), 1)
			tr.addMetadataItem(t, 4, "mime", xmpInfe, []byte(xmp), 1)
		}, Metadata{XMP: []byte(xmp)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTree(t, testFile(true))
			tc.edit(t, tr)
			b := tr.bytes(t)
			f, err := Read(bytes.NewReader(b), WithMetadata)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if !reflect.DeepEqual(f.Metadata, tc.want) {
				t.Errorf("Metadata %+q, want %+q", f.Metadata, tc.want)
			}
			full, err := Read(bytes.NewReader(b), WithData)
			if err != nil || !reflect.DeepEqual(full.Metadata, Metadata{}) {
				t.Errorf("Read WithData returned %+v, %v; want no Metadata", full, err)
			}
			want := *full
			want.Metadata = f.Metadata
			if !reflect.DeepEqual(f, &want) {
				t.Errorf("Read WithMetadata returned %+v, WithData %+v", f, full)
			}
		})
	}
}

// TestReadMetadataErrors checks the errors of Read WithMetadata, and that
// Read WithData, which does not read the metadata, returns none for them.
func TestReadMetadataErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(t *testing.T, tr *testTree)
		kind string
	}{
		{"Exif item without exif_tiff_header_offset", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, []byte{0, 0, 0}, 1)
		}, "format"},
		{"exif_tiff_header_offset past the end", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, cat(u32(5), []byte("abcd")), 1)
		}, "format"},
		{"exif_tiff_header_offset of 2^32-1", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, cat(u32(math.MaxUint32), []byte("abcd")), 1)
		}, "format"},
		{"XMP with a content_encoding", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "mime", cat(xmpInfe, []byte("deflate\x00")), []byte("x"), 1)
		}, "unsupported"},
		{"content_encoding not terminated", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "mime", cat(xmpInfe, []byte("deflate")), []byte("x"), 1)
		}, "format"},
		{"content_type not terminated", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "mime", []byte("XMP\x00application/rdf+xml"), []byte("x"), 1)
		}, "format"},
		{"protected Exif item", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "x"), 1)
			tr.setInfe(t, 3, 2, 0, 1, "Exif")
		}, "unsupported"},
		{"Exif item without an 'iloc' entry", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "x"), 1)
			iloc := tr.find(t, "meta", "iloc")
			iloc.data = cat(iloc.data[:6], u16(binary.BigEndian.Uint16(iloc.data[6:])-1), iloc.data[8:len(iloc.data)-14])
		}, "format"},
		{"Exif item past the end of the file", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "x"), 1)
			iloc := tr.find(t, "meta", "iloc")
			binary.BigEndian.PutUint32(iloc.data[len(iloc.data)-4:], 100)
		}, "eof"},
		{"XMP item in the primary item's data", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "mime", xmpInfe, []byte("x"), 1)
			iloc := tr.find(t, "meta", "iloc")
			binary.BigEndian.PutUint32(iloc.data[len(iloc.data)-8:], uint32(tr.dataStart+99))
		}, "format"},
		{"XMP item in the ICC profile", func(t *testing.T, tr *testTree) {
			profile := []byte("an ICC profile")
			tr.addProperty(t, 1, false, leaf("colr", []byte("prof"), profile))
			tr.addMetadataItem(t, 3, "mime", xmpInfe, []byte("x"), 1)
			i := bytes.Index(tr.bytes(t), profile)
			iloc := tr.find(t, "meta", "iloc")
			binary.BigEndian.PutUint32(iloc.data[len(iloc.data)-8:], uint32(i+len(profile)-1))
		}, "format"},
		{"XMP item in the Exif item's data", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "abcd"), 1)
			tr.addMetadataItem(t, 4, "mime", xmpInfe, []byte("x"), 1)
			iloc := tr.find(t, "meta", "iloc")
			p := iloc.data
			binary.BigEndian.PutUint32(p[len(p)-8:], binary.BigEndian.Uint32(p[len(p)-22:])+7)
		}, "format"},
		{"Exif item larger than 16 MiB", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "Exif", []byte{0}, exifItem("", "x"), 1)
			iloc := tr.find(t, "meta", "iloc")
			binary.BigEndian.PutUint32(iloc.data[len(iloc.data)-4:], MaxMetadataSize+5)
		}, "unsupported"},
		{"XMP item larger than 16 MiB", func(t *testing.T, tr *testTree) {
			tr.addMetadataItem(t, 3, "mime", xmpInfe, []byte("x"), 1)
			iloc := tr.find(t, "meta", "iloc")
			binary.BigEndian.PutUint32(iloc.data[len(iloc.data)-4:], MaxMetadataSize+1)
		}, "unsupported"},
		{"ICC profile larger than 16 MiB", func(t *testing.T, tr *testTree) {
			tr.addProperty(t, 1, false, leaf("colr", []byte("prof"), make([]byte, MaxMetadataSize+1)))
		}, "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTree(t, testFile(false))
			tc.edit(t, tr)
			b := tr.bytes(t)
			if _, err := Read(bytes.NewReader(b), WithMetadata); errorKind(err) != tc.kind {
				t.Errorf("Read returned %v, want an error of kind %s", err, tc.kind)
			}
			if _, err := Read(bytes.NewReader(b), WithData); err != nil {
				t.Errorf("Read WithData returned %v", err)
			}
		})
	}
}

// TestReadMetadataLimits checks that metadata of exactly MaxMetadataSize
// bytes is returned, which for Exif is the item data after its
// exif_tiff_header_offset field.
func TestReadMetadataLimits(t *testing.T) {
	big := testData(MaxMetadataSize, 3)
	tr := newTree(t, testFile(false))
	tr.addProperty(t, 1, false, leaf("colr", []byte("prof"), big))
	tr.addMetadataItem(t, 3, "Exif", []byte{0}, cat(u32(0), big), 1)
	tr.addMetadataItem(t, 4, "mime", xmpInfe, big, 1)
	f, err := Read(bytes.NewReader(tr.bytes(t)), WithMetadata)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	for _, b := range [][]byte{f.Metadata.ICCProfile, f.Metadata.Exif, f.Metadata.XMP} {
		if !bytes.Equal(b, big) {
			t.Errorf("metadata of %d bytes, want the %d bytes of the file", len(b), len(big))
		}
	}
}

// mustReadSequence reads b as an image sequence and returns its
// Sequence.
func mustReadSequence(t *testing.T, b []byte) *Sequence {
	t.Helper()
	f, err := Read(bytes.NewReader(b), WithSequence)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if f.Sequence == nil {
		t.Fatal("Read returned no Sequence")
	}
	return f.Sequence
}

func TestReadSequence(t *testing.T) {
	c, a := colorTrack(3), alphaTrack(3)
	c.tref = testBox("prem", u32(2))
	b := sequenceFile(nil, nil, c, a)
	s := mustReadSequence(t, b)
	want := &Sequence{
		Color: Track{
			Width: 33, Height: 17, Config: opaque420,
			Color:     &NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6},
			Timescale: 30,
		},
		Alpha:         &Track{Width: 33, Height: 17, Config: mono8, Timescale: 30},
		Premultiplied: true,
		LoopCount:     1,
	}
	for i := range 3 {
		want.Color.Samples = append(want.Color.Samples, Sample{Data: c.samples[i], Duration: 1, Sync: true})
		want.Alpha.Samples = append(want.Alpha.Samples, Sample{Data: a.samples[i], Duration: 1, Sync: true})
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("Read = %+v, want %+v", s, want)
	}
	// The other levels reject the sequence, as Decode does.
	for _, d := range []Detail{HeadersOnly, WithData, WithMetadata} {
		if _, err := Read(bytes.NewReader(b), d); errorKind(err) != "unsupported" {
			t.Errorf("Read(%d) = %v, want an UnsupportedError", d, err)
		}
	}
	// A still file reads as it does WithMetadata.
	still := mustWrite(t, testFile(true))
	f, err := Read(bytes.NewReader(still), WithSequence)
	g, _ := Read(bytes.NewReader(still), WithMetadata)
	if err != nil || f.Sequence != nil || !reflect.DeepEqual(f, g) {
		t.Errorf("Read(WithSequence) of a still file = %+v, %v, want %+v", f, err, g)
	}
}

func TestReadSequenceVariants(t *testing.T) {
	elst := func(v uint8, flags uint32, n uint32, entries ...[]byte) func(c *testTrack) {
		return func(c *testTrack) { c.edts = testBox("elst", fullBox(v, flags), u32(n), cat(entries...)) }
	}
	for _, tc := range []struct {
		name  string
		build func() []byte
		check func(t *testing.T, s *Sequence)
	}{{
		name: "infinite repetition, version 1",
		build: func() []byte {
			c := colorTrack(2)
			c.tkhdVersion, c.duration, c.edts = 1, math.MaxUint64, repeatEdit(2)
			return sequenceFile(nil, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			if s.LoopCount != 0 || s.Alpha != nil {
				t.Errorf("LoopCount = %d, Alpha = %v, want 0 and none", s.LoopCount, s.Alpha)
			}
		},
	}, {
		name: "infinite repetition, version 0",
		build: func() []byte {
			c := colorTrack(2)
			c.duration, c.edts = math.MaxUint32, repeatEdit(2)
			return sequenceFile(nil, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			if s.LoopCount != 0 {
				t.Errorf("LoopCount = %d, want 0", s.LoopCount)
			}
		},
	}, {
		name: "alpha tracks repeated as the colour track or without an edit list",
		build: func() []byte {
			c, a := colorTrack(2), alphaTrack(2)
			c.edts, c.duration = repeatEdit(2), 6
			a.edts, a.duration = repeatEdit(2), 6
			b := sequenceFile(nil, nil, c, a)
			if _, err := Read(bytes.NewReader(b), WithSequence); err != nil {
				t.Fatalf("alpha track repeated as the colour track: %v", err)
			}
			a.edts = nil
			return sequenceFile(nil, nil, c, a)
		},
		check: func(t *testing.T, s *Sequence) {
			if s.LoopCount != 3 || s.Alpha == nil {
				t.Errorf("LoopCount = %d, Alpha = %v, want 3 and an alpha track", s.LoopCount, s.Alpha)
			}
		},
	}, {
		name: "edit of the media rounded to the movie timescale",
		build: func() []byte {
			// 2 samples of 1/7 s are 8.57 units of the movie timescale
			// 30: an edit of 8 or 9 units is the whole media.
			for _, segment := range []uint32{7, 8, 9, 10} {
				c := colorTrack(2)
				c.timescale = 7
				elst(0, 0, 1, u32(segment), u32(0), u32(0x10000))(c)
				_, err := Read(bytes.NewReader(sequenceFile(nil, nil, c)), WithSequence)
				if got, want := errorKind(err), map[bool]string{true: "nil", false: "unsupported"}[segment == 8 || segment == 9]; got != want {
					t.Errorf("edit of %d units: %v (%s), want %s", segment, err, got, want)
				}
			}
			c := colorTrack(2)
			c.timescale = 7
			return sequenceFile(nil, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			if s.LoopCount != 1 {
				t.Errorf("LoopCount = %d, want 1", s.LoopCount)
			}
		},
	}, {
		name: "finite repetition rounded up",
		build: func() []byte {
			c := colorTrack(2)
			c.duration, c.edts = 7, repeatEdit(2)
			return sequenceFile(nil, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			if s.LoopCount != 4 {
				t.Errorf("LoopCount = %d, want 4", s.LoopCount)
			}
		},
	}, {
		name: "edit without repetition",
		build: func() []byte {
			c := colorTrack(2)
			c.edts = testBox("elst", fullBox(0, 0), u32(1), u32(2), u32(0), u16(1), u16(0))
			return sequenceFile(nil, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			if s.LoopCount != 1 {
				t.Errorf("LoopCount = %d, want 1", s.LoopCount)
			}
		},
	}, {
		name: "durations, sync samples and chunks",
		build: func() []byte {
			c := colorTrack(5)
			c.stts = cat(u32(2), u32(2), u32(3), u32(3), u32(7))
			c.stss = cat(u32(2), u32(1), u32(4))
			c.perChunk = 2
			return sequenceFile([]string{"avis", "msf1"}, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			for i, want := range []Sample{{Duration: 3, Sync: true}, {Duration: 3}, {Duration: 7}, {Duration: 7, Sync: true}, {Duration: 7}} {
				got := s.Color.Samples[i]
				if got.Duration != want.Duration || got.Sync != want.Sync || len(got.Data) != 20+i {
					t.Errorf("sample %d = %d bytes, %+v, want %d bytes, %+v", i, len(got.Data), got, 20+i, want)
				}
			}
		},
	}, {
		name: "stz2 and co64",
		build: func() []byte {
			c := colorTrack(3)
			c.samples = [][]byte{testData(1, 1), testData(15, 2), testData(3, 3)}
			c.stbl = func(chunkOffsets []byte) []byte {
				off := binary.BigEndian.Uint32(chunkOffsets[4:])
				return cat(
					testBox("stsd", fullBox(0, 0), u32(1), c.entry),
					testBox("stts", fullBox(0, 0), u32(1), u32(3), u32(1)),
					testBox("stsc", fullBox(0, 0), u32(1), u32(1), u32(3), u32(1)),
					testBox("stz2", fullBox(0, 0), []byte{0, 0, 0, 4}, u32(3), []byte{0x1f, 0x30}),
					testBox("co64", fullBox(0, 0), u32(1), u64(uint64(off))),
				)
			}
			return sequenceFile(nil, nil, c)
		},
		check: func(t *testing.T, s *Sequence) {
			for i, n := range []int{1, 15, 3} {
				if len(s.Color.Samples[i].Data) != n || s.Color.Samples[i].Data[0] != testData(1, byte(i+1))[0] {
					t.Errorf("sample %d = %x", i, s.Color.Samples[i].Data)
				}
			}
		},
	}, {
		name: "other tracks first",
		build: func() []byte {
			v := colorTrack(1)
			v.id, v.handler = 3, "vide"
			p := colorTrack(1)
			p.id, p.entry = 4, visualEntry("hvc1", 33, 17)
			other := alphaTrack(1)
			other.id, other.tref = 5, testBox("auxl", u32(9))
			return sequenceFile(nil, nil, v, p, other, colorTrack(1), alphaTrack(1))
		},
		check: func(t *testing.T, s *Sequence) {
			if len(s.Color.Samples) != 1 || s.Alpha == nil || s.Alpha.Samples[0].Data[0] != 100 {
				t.Errorf("Read chose other tracks: %+v", s)
			}
		},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.build()
			tc.check(t, mustReadSequence(t, b))
		})
	}
}

func TestReadSequenceMetadata(t *testing.T) {
	c := colorTrack(1)
	c.entry = visualEntry("av01", 33, 17, av1CBox(opaque420), testBox("colr", []byte("prof"), []byte("icc")))
	f := testFile(false)
	f.Metadata = Metadata{ICCProfile: []byte("item icc"), Exif: []byte("MM\x00*exif"), XMP: []byte("<x/>")}
	nodes := parseTree(t, mustWrite(t, f))
	// The 'meta' box of a still file and its 'mdat' box stand for the
	// image item of the sequence file, behind an 'ftyp' box of the same
	// size, so that the offsets of its 'iloc' box stay right.
	brands := []string{"avis", "avif"}
	for len(brands) < (len(find(t, nodes, "ftyp").data)-8)/4 {
		brands = append(brands, "mif1")
	}
	meta, mdat := find(t, nodes, "meta"), find(t, nodes, "mdat")
	b := sequenceFile(brands, cat(meta.bytes(), mdat.bytes()), c)
	got, err := Read(bytes.NewReader(b), WithSequence)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if string(got.Metadata.ICCProfile) != "icc" {
		t.Errorf("ICC profile = %q, want that of the sample entry", got.Metadata.ICCProfile)
	}
	if string(got.Metadata.Exif) != "MM\x00*exif" || string(got.Metadata.XMP) != "<x/>" {
		t.Errorf("Exif, XMP = %q, %q", got.Metadata.Exif, got.Metadata.XMP)
	}
}

func TestReadSequenceErrors(t *testing.T) {
	// entry returns the colour sample entry with the boxes kids after
	// its 'av1C' box.
	entry := func(kids ...[]byte) []byte {
		return visualEntry("av01", 33, 17, append([][]byte{av1CBox(opaque420)}, kids...)...)
	}
	// tables returns an 'stbl' box of the colour track of one sample
	// with the boxes given, which replace those of their types.
	tables := func(c *testTrack, boxes map[string][]byte) func([]byte) []byte {
		return func(chunkOffsets []byte) []byte {
			def := map[string][]byte{
				"stsd": cat(fullBox(0, 0), u32(1), c.entry),
				"stts": cat(fullBox(0, 0), u32(1), u32(1), u32(1)),
				"stsc": cat(fullBox(0, 0), u32(1), u32(1), u32(1), u32(1)),
				"stsz": cat(fullBox(0, 0), u32(0), u32(1), u32(uint32(len(c.samples[0])))),
				"stco": cat(fullBox(0, 0), chunkOffsets),
			}
			var b []byte
			for _, typ := range []string{"stsd", "stts", "stsc", "stsz", "stz2", "stco", "co64", "stss", "ctts"} {
				p, ok := boxes[typ]
				if !ok {
					p, ok = def[typ]
				}
				if ok && p != nil {
					b = append(b, testBox(typ, p)...)
				}
			}
			return b
		}
	}
	type build func() []byte
	one := func(edit func(c *testTrack)) build {
		return func() []byte {
			c := colorTrack(1)
			edit(c)
			return sequenceFile(nil, nil, c)
		}
	}
	withAlpha := func(edit func(c, a *testTrack)) build {
		return func() []byte {
			c, a := colorTrack(2), alphaTrack(2)
			edit(c, a)
			return sequenceFile(nil, nil, c, a)
		}
	}
	elst := func(v uint8, flags uint32, n uint32, entries ...[]byte) func(c *testTrack) {
		return func(c *testTrack) { c.edts = testBox("elst", fullBox(v, flags), u32(n), cat(entries...)) }
	}
	for _, tc := range []struct {
		name  string
		build build
		want  string
	}{
		{"avis brand without 'moov'", func() []byte {
			return testBox("ftyp", []byte("avis"), u32(0), []byte("avisavif"))
		}, "eof"},
		{"no avif or avis brand", func() []byte {
			return sequenceFile([]string{"mif1", "msf1"}, nil, colorTrack(1))
		}, "unsupported"},
		{"two 'moov' boxes", func() []byte {
			b := sequenceFile(nil, nil, colorTrack(1))
			return append(b, testBox("moov", testBox("mvhd", fullBox(0, 0), make([]byte, 96)))...)
		}, "format"},
		{"no 'mvhd'", func() []byte {
			b := sequenceFile(nil, nil, colorTrack(1))
			nodes := parseTree(t, b)
			moov := find(t, nodes, "moov")
			moov.data = moov.data[len(testBox("mvhd", fullBox(0, 0), make([]byte, 96))):]
			return treeBytes(nodes)
		}, "format"},
		{"movie fragments", func() []byte {
			nodes := parseTree(t, sequenceFile(nil, nil, colorTrack(1)))
			moov := find(t, nodes, "moov")
			moov.data = cat(moov.data, testBox("mvex", testBox("mehd", fullBox(0, 0), u32(1))))
			return treeBytes(nodes)
		}, "unsupported"},
		{"no 'pict' track", one(func(c *testTrack) { c.handler = "vide" }), "unsupported"},
		{"no 'av01' sample entry", one(func(c *testTrack) { c.entry = visualEntry("av02", 33, 17, av1CBox(opaque420)) }), "unsupported"},
		{"duplicate track_ID", withAlpha(func(c, a *testTrack) { a.id = 1 }), "format"},
		{"track_ID 0", one(func(c *testTrack) { c.id = 0 }), "format"},
		{"'tkhd' version 2", one(func(c *testTrack) { c.tkhdVersion = 2 }), "unsupported"},
		{"matrix", one(func(c *testTrack) {
			c.matrix = []uint32{0, 0x10000, 0, 0xffff0000, 0, 0, 0, 0, 0x40000000}
		}), "unsupported"},
		{"timescale 0", one(func(c *testTrack) { c.timescale = 0 }), "format"},
		{"two sample entries", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsd": cat(fullBox(0, 0), u32(2), c.entry, c.entry)})
		}), "format"},
		{"no sample entries", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsd": cat(fullBox(0, 0), u32(0))})
		}), "format"},
		{"no 'av1C'", one(func(c *testTrack) { c.entry = visualEntry("av01", 33, 17) }), "format"},
		{"two 'av1C'", one(func(c *testTrack) { c.entry = entry(av1CBox(opaque420)) }), "format"},
		{"'irot'", one(func(c *testTrack) { c.entry = entry(testBox("irot", []byte{1})) }), "unsupported"},
		{"'imir'", one(func(c *testTrack) { c.entry = entry(testBox("imir", []byte{1})) }), "unsupported"},
		{"'clap'", one(func(c *testTrack) {
			c.entry = entry(testBox("clap", u32(33), u32(1), u32(17), u32(1), u32(0), u32(1), u32(0), u32(1)))
		}), "unsupported"},
		{"'pasp' 2:1", one(func(c *testTrack) { c.entry = entry(testBox("pasp", u32(2), u32(1))) }), "unsupported"},
		{"zero width", one(func(c *testTrack) { c.entry = visualEntry("av01", 0, 17, av1CBox(opaque420)) }), "format"},
		{"sample entry too short", one(func(c *testTrack) { c.entry = testBox("av01", make([]byte, 70)) }), "format"},
		{"data in another file", one(func(c *testTrack) {
			c.dref = cat(fullBox(0, 0), u32(1), testBox("url ", fullBox(0, 0), []byte("x\x00")))
		}), "unsupported"},
		{"data_reference_index past 'dref'", one(func(c *testTrack) {
			c.dref = cat(fullBox(0, 0), u32(0))
		}), "format"},
		{"'ctts'", one(func(c *testTrack) {
			c.extraStbl = testBox("ctts", fullBox(0, 0), u32(1), u32(1), u32(0))
		}), "format"},
		{"no 'stts'", one(func(c *testTrack) { c.stbl = tables(c, map[string][]byte{"stts": nil}) }), "format"},
		{"'stsz' and 'stz2'", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stz2": cat(fullBox(0, 0), u32(8), u32(1), []byte{20})})
		}), "format"},
		{"no chunk offsets", one(func(c *testTrack) { c.stbl = tables(c, map[string][]byte{"stco": nil}) }), "format"},
		{"no samples", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsz": cat(fullBox(0, 0), u32(0), u32(0)), "stts": cat(fullBox(0, 0), u32(0))})
		}), "format"},
		{"more samples than MaxSamples", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsz": cat(fullBox(0, 0), u32(1), u32(MaxSamples+1))})
		}), "unsupported"},
		{"'stsz' too short", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsz": cat(fullBox(0, 0), u32(0), u32(2), u32(20))})
		}), "format"},
		{"'stz2' field_size", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsz": nil, "stz2": cat(fullBox(0, 0), u32(12), u32(1), u16(20))})
		}), "format"},
		{"'stsc' of another sample entry", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsc": cat(fullBox(0, 0), u32(1), u32(1), u32(1), u32(2))})
		}), "format"},
		{"'stsc' from chunk 2", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsc": cat(fullBox(0, 0), u32(1), u32(2), u32(1), u32(1))})
		}), "format"},
		{"'stsc' too short", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsc": cat(fullBox(0, 0), u32(2), u32(1), u32(1), u32(1))})
		}), "format"},
		{"more samples in the chunks", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsc": cat(fullBox(0, 0), u32(1), u32(1), u32(2), u32(1))})
		}), "format"},
		{"fewer samples in the chunks", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stsc": cat(fullBox(0, 0), u32(1), u32(1), u32(0), u32(1))})
		}), "format"},
		{"chunk past the end of the file", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stco": cat(fullBox(0, 0), u32(1), u32(1<<30))})
		}), "eof"},
		{"sample offset overflows", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stco": nil, "co64": cat(fullBox(0, 0), u32(1), u64(math.MaxUint64-4))})
		}), "format"},
		{"'stco' too short", one(func(c *testTrack) {
			c.stbl = tables(c, map[string][]byte{"stco": cat(fullBox(0, 0), u32(2), u32(0))})
		}), "format"},
		{"more samples in 'stts'", one(func(c *testTrack) { c.stts = cat(u32(1), u32(2), u32(1)) }), "format"},
		{"fewer samples in 'stts'", one(func(c *testTrack) { c.stts = cat(u32(1), u32(0), u32(1)) }), "format"},
		{"'stts' too short", one(func(c *testTrack) { c.stts = cat(u32(2), u32(1), u32(1)) }), "format"},
		{"'stss' of sample 0", one(func(c *testTrack) { c.stss = cat(u32(1), u32(0)) }), "format"},
		{"'stss' past the samples", one(func(c *testTrack) { c.stss = cat(u32(1), u32(2)) }), "format"},
		{"'stss' out of order", withAlpha(func(c, a *testTrack) { c.stss = cat(u32(2), u32(2), u32(1)) }), "format"},
		{"two edits", one(elst(0, 1, 2, u32(1), u32(0), u32(0x10000), u32(1), u32(0), u32(0x10000))), "unsupported"},
		{"no edits", one(elst(0, 1, 0)), "unsupported"},
		{"edit of a later media time", one(elst(0, 1, 1, u32(1), u32(1), u32(0x10000))), "unsupported"},
		{"empty edit", one(elst(0, 1, 1, u32(1), u32(math.MaxUint32), u32(0x10000))), "unsupported"},
		{"edit at another rate", one(elst(0, 1, 1, u32(1), u32(0), u32(0x20000))), "unsupported"},
		{"repeated edit of no duration", one(elst(1, 1, 1, u64(0), u64(0), u32(0x10000))), "unsupported"},
		{"'elst' version 2", one(elst(2, 1, 1, u64(0), u64(0), u32(0x10000))), "unsupported"},
		{"'elst' too short", one(elst(1, 1, 1, u64(0))), "format"},
		// colorTrack(2) holds 2 samples of duration 1 in the media
		// timescale 30, the movie timescale of sequenceFile.
		{"edit of part of the media", withAlpha(func(c, a *testTrack) { elst(0, 0, 1, u32(1), u32(0), u32(0x10000))(c) }), "unsupported"},
		{"repeated edit of part of the media", withAlpha(func(c, a *testTrack) {
			elst(0, 1, 1, u32(1), u32(0), u32(0x10000))(c)
			c.duration = 6
		}), "unsupported"},
		{"edit longer than the media", withAlpha(func(c, a *testTrack) { elst(0, 0, 1, u32(3), u32(0), u32(0x10000))(c) }), "unsupported"},
		{"edit in a movie timescale of 0", func() []byte {
			c := colorTrack(2)
			elst(0, 0, 1, u32(0), u32(0), u32(0x10000))(c)
			nodes := parseTree(t, sequenceFile(nil, nil, c))
			moov := find(t, nodes, "moov")
			mvhd := testBox("mvhd", fullBox(0, 0), make([]byte, 96))
			moov.data = cat(mvhd, moov.data[len(mvhd):])
			return treeBytes(nodes)
		}, "unsupported"},
		{"alpha edit of a later media time", withAlpha(func(c, a *testTrack) {
			elst(0, 0, 1, u32(2), u32(1), u32(0x10000))(a)
		}), "unsupported"},
		{"alpha edit of part of the media", withAlpha(func(c, a *testTrack) {
			elst(0, 0, 1, u32(1), u32(0), u32(0x10000))(a)
		}), "unsupported"},
		{"alpha repeated another number of times", withAlpha(func(c, a *testTrack) {
			c.edts, c.duration = repeatEdit(2), 6
			a.edts, a.duration = repeatEdit(2), 4
		}), "unsupported"},
		{"alpha not repeated", withAlpha(func(c, a *testTrack) {
			c.edts, c.duration = repeatEdit(2), 6
			elst(0, 0, 1, u32(2), u32(0), u32(0x10000))(a)
		}), "unsupported"},
		{"two alpha tracks", func() []byte {
			b := alphaTrack(2)
			b.id = 3
			for i := range b.samples {
				b.samples[i] = testData(5, byte(200+i))
			}
			return sequenceFile(nil, nil, colorTrack(2), alphaTrack(2), b)
		}, "format"},
		{"alpha track of other samples", withAlpha(func(c, a *testTrack) {
			a.entry = visualEntry("hvc1", 33, 17, testBox("auxi", fullBox(0, 0), []byte(AlphaAuxType), []byte{0}))
		}), "unsupported"},
		{"alpha track in colour", withAlpha(func(c, a *testTrack) {
			a.entry = visualEntry("av01", 33, 17, av1CBox(opaque420), testBox("auxi", fullBox(0, 0), []byte(AlphaAuxType), []byte{0}))
		}), "format"},
		{"alpha track of another bit depth", withAlpha(func(c, a *testTrack) {
			cfg := mono8
			cfg.HighBitdepth = true
			a.entry = visualEntry("av01", 33, 17, av1CBox(cfg), testBox("auxi", fullBox(0, 0), []byte(AlphaAuxType), []byte{0}))
		}), "format"},
		{"alpha track of another size", withAlpha(func(c, a *testTrack) {
			a.entry = visualEntry("av01", 32, 17, av1CBox(mono8), testBox("auxi", fullBox(0, 0), []byte(AlphaAuxType), []byte{0}))
		}), "unsupported"},
		{"alpha track of fewer samples", withAlpha(func(c, a *testTrack) { a.samples = a.samples[:1] }), "unsupported"},
		{"alpha track of other durations", withAlpha(func(c, a *testTrack) { a.timescale = 60 }), "unsupported"},
		{"'auxi' not terminated", withAlpha(func(c, a *testTrack) {
			a.entry = visualEntry("av01", 33, 17, av1CBox(mono8), testBox("auxi", fullBox(0, 0), []byte(AlphaAuxType)))
		}), "format"},
		{"overlapping samples", withAlpha(func(c, a *testTrack) {
			a.stbl = func(chunkOffsets []byte) []byte {
				// The alpha samples are given the colour samples'
				// offset.
				return cat(
					testBox("stsd", fullBox(0, 0), u32(1), a.entry),
					testBox("stts", fullBox(0, 0), u32(1), u32(2), u32(1)),
					testBox("stsc", fullBox(0, 0), u32(1), u32(1), u32(2), u32(1)),
					testBox("stsz", fullBox(0, 0), u32(10), u32(2)),
					testBox("stco", fullBox(0, 0), u32(1), u32(binary.BigEndian.Uint32(chunkOffsets[4:])-41)),
				)
			}
		}), "format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Read(bytes.NewReader(tc.build()), WithSequence)
			if got := errorKind(err); got != tc.want {
				t.Errorf("Read = %v (%s), want %s", err, got, tc.want)
			}
		})
	}
}

func TestReadSequenceTruncated(t *testing.T) {
	b := sequenceFile(nil, nil, colorTrack(2), alphaTrack(2))
	for n := range len(b) {
		_, err := Read(bytes.NewReader(b[:n]), WithSequence)
		if err == nil {
			t.Fatalf("Read of %d bytes of %d succeeded", n, len(b))
		}
		if errorKind(err) != "eof" {
			t.Errorf("Read of %d bytes = %v", n, err)
		}
	}
}

// smallGrid is a grid of 2 rows of 3 tiles of 16x8 whose output, 45x15,
// crops the last column and row.
func smallGrid() testGrid {
	return testGrid{rows: 2, cols: 3, width: 45, height: 15, tileW: 16, tileH: 8}
}

// checkGrid checks that m is the grid g writes at item ID id, with the
// tiles' data if data is set.
func checkGrid(t *testing.T, what string, m *Image, g *testGrid, id uint16, cfg AV1Config, data, layout bool) {
	t.Helper()
	if m.Grid == nil {
		t.Fatalf("%s is not a grid", what)
	}
	if m.Width != g.width || m.Height != g.height || m.Data != nil {
		t.Errorf("%s: %dx%d with %d bytes of data, want %dx%d without", what, m.Width, m.Height, len(m.Data), g.width, g.height)
	}
	if !sameConfig(&m.Config, &cfg) {
		t.Errorf("%s: Config %+v, want %+v", what, m.Config, cfg)
	}
	rows, cols := g.rows, g.cols
	if !layout {
		rows, cols = 0, 0
	}
	if m.Grid.Rows != rows || m.Grid.Columns != cols || len(m.Grid.Tiles) != g.tiles() {
		t.Fatalf("%s: %d rows and %d columns of %d tiles, want %d, %d and %d", what, m.Grid.Rows, m.Grid.Columns, len(m.Grid.Tiles), rows, cols, g.tiles())
	}
	for i := range m.Grid.Tiles {
		tile := &m.Grid.Tiles[i]
		tid := id + 1 + uint16(i)
		var want []byte
		if data {
			want = g.tileOf(id, tid)
		}
		if tile.Width != g.tileW || tile.Height != g.tileH || !bytes.Equal(tile.Data, want) || tile.Grid != nil || tile.Transforms != nil {
			t.Errorf("%s: tile %d is %dx%d with data %x, a grid %v and transforms %v, want %dx%d with %x", what, i, tile.Width, tile.Height, tile.Data, tile.Grid != nil, tile.Transforms, g.tileW, g.tileH, want)
		}
	}
}

func TestReadGrid(t *testing.T) {
	irot := testBox("irot", []byte{1})
	for _, tc := range []struct {
		name string
		g    testGrid
	}{
		{"cropped", smallGrid()},
		{"exact", testGrid{rows: 2, cols: 2, width: 32, height: 16, tileW: 16, tileH: 8}},
		{"one tile", testGrid{rows: 1, cols: 1, width: 3, height: 5, tileW: 16, tileH: 8}},
		{"alpha", func() testGrid { g := smallGrid(); g.alpha = true; return g }()},
		{"32-bit fields", func() testGrid { g := smallGrid(); g.wide = true; return g }()},
		{"in 'idat'", func() testGrid { g := smallGrid(); g.idat, g.alpha = true, true; return g }()},
		{"shared data", func() testGrid { g := smallGrid(); g.shared, g.alpha = true, true; return g }()},
		{"256 columns", testGrid{rows: 1, cols: 256, width: 256*2 - 1, height: 2, tileW: 2, tileH: 2}},
		{"'av1C' on the grid", func() testGrid {
			g := smallGrid()
			g.props = map[uint16][]byte{1: {1, 3, 4, 5}}
			return g
		}()},
		{"tiles with the grid's transforms", func() testGrid {
			g := smallGrid()
			g.extra = [][]byte{irot}
			g.props = map[uint16][]byte{1: {1, 4, 5, 0x89}}
			for i := range g.tiles() {
				g.props[uint16(2+i)] = []byte{2, 0x83, 4, 5, 0x89}
			}
			return g
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.g.file(t)
			full, errFull, head, errHead := readBoth(b)
			if errFull != nil || errHead != nil {
				t.Fatalf("Read: %v, without data: %v", errFull, errHead)
			}
			checkGrid(t, "primary item", &full.Primary, &tc.g, 1, opaque420, true, true)
			checkGrid(t, "primary item without data", &head.Primary, &tc.g, 1, opaque420, false, tc.g.idat)
			if c := full.Primary.Color; c == nil || *c != (NCLX{1, 13, 6, true}) {
				t.Errorf("colour %+v, want the grid's", c)
			}
			if tc.g.alpha != (full.Alpha != nil) {
				t.Fatalf("alpha image %v, want %v", full.Alpha != nil, tc.g.alpha)
			}
			if tc.g.alpha {
				checkGrid(t, "alpha image", full.Alpha, &tc.g, tc.g.alphaID(), mono8, true, true)
				checkGrid(t, "alpha image without data", head.Alpha, &tc.g, tc.g.alphaID(), mono8, false, tc.g.idat)
			}
			if tc.g.extra != nil && !slices.Equal(full.Primary.Transforms, []Transform{{Kind: RotationTransform, Angle: 1}}) {
				t.Errorf("transforms %v, want the grid's rotation", full.Primary.Transforms)
			}
		})
	}
}

func TestReadGridSingleAlpha(t *testing.T) {
	// A colour grid whose alpha image is an AV1 image item of the grid's
	// size: the alpha grid of the test file made an 'av01' item with an
	// 'av1C' property, whose data is that of the ImageGrid.
	g := smallGrid()
	g.alpha = true
	g.props = map[uint16][]byte{g.alphaID(): {1, 6, 0x87, 8}}
	tr := g.tree(t)
	tr.setInfe(t, g.alphaID(), 2, 0, 0, "av01")
	f, err := Read(bytes.NewReader(tr.bytes(t)), WithData)
	if err != nil {
		t.Fatal(err)
	}
	if f.Alpha == nil || f.Alpha.Grid != nil || f.Alpha.Width != g.width || !bytes.Equal(f.Alpha.Data, g.imageGrid()) {
		t.Fatalf("alpha image %+v, want an AV1 image item of the grid's size", f.Alpha)
	}
}

func TestReadGridErrors(t *testing.T) {
	type edit func(t *testing.T, g *testGrid, tr *testTree)
	mdat := func(t *testing.T, tr *testTree) []byte {
		n := tr.find(t, "mdat")
		n.data = bytes.Clone(n.data)
		return n.data
	}
	dimg := func(t *testing.T, tr *testTree) *node { return tr.find(t, "meta", "iref", "dimg") }
	for _, tc := range []struct {
		name string
		g    testGrid
		edit edit
		want string
	}{
		{"ImageGrid version", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) { mdat(t, tr)[0] = 1 }, "unsupported"},
		{"ImageGrid of an AV1 image item's data", testGrid{}, nil, "format"},
		{"output size other than 'ispe'", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) { mdat(t, tr)[5]++ }, "format"},
		{"zero output width", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) {
			tr.find(t, "meta", "iprp", "ipco", "ispe").data = cat(fullBox(0, 0), u32(0), u32(15))
			mdat(t, tr)[5] = 0
		}, "format"},
		{"more rows than tiles", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) { mdat(t, tr)[2] = 2 }, "format"},
		{"fewer columns than tiles", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) { mdat(t, tr)[3] = 1 }, "format"},
		{"tiles narrower than the output", testGrid{rows: 1, cols: 2, width: 33, height: 8, tileW: 16, tileH: 8}, nil, "format"},
		{"tiles lower than the output", testGrid{rows: 2, cols: 1, width: 16, height: 17, tileW: 16, tileH: 8}, nil, "format"},
		{"column past the output", testGrid{rows: 1, cols: 3, width: 32, height: 8, tileW: 16, tileH: 8}, nil, "format"},
		{"row past the output", testGrid{rows: 3, cols: 1, width: 16, height: 16, tileW: 16, tileH: 8}, nil, "format"},
		{"larger than MaxGridSize", testGrid{rows: 1, cols: 2, width: MaxGridSize + 1, height: 8, tileW: MaxGridSize/2 + 1, tileH: 8, wide: true}, nil, "unsupported"},
		{"no 'dimg' reference", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) {
			iref := tr.find(t, "meta", "iref")
			iref.kids = iref.kids[1:]
			iref.kids = append(iref.kids, leaf("cdsc", u16(1), u16(1), u16(2)))
		}, "format"},
		{"two 'dimg' references", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) {
			iref := tr.find(t, "meta", "iref")
			iref.kids = append(iref.kids, iref.kids[0])
		}, "format"},
		{"tile listed twice", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) {
			d := dimg(t, tr)
			d.data = bytes.Clone(d.data)
			copy(d.data[6:], d.data[4:6])
		}, "format"},
		{"undeclared tile", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) {
			d := dimg(t, tr)
			d.data = bytes.Clone(d.data)
			copy(d.data[4:], u16(99))
		}, "format"},
		{"grid of grids", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) { tr.setInfe(t, 2, 2, 1, 0, "grid") }, "unsupported"},
		{"protected tile", smallGrid(), func(t *testing.T, g *testGrid, tr *testTree) { tr.setInfe(t, 3, 2, 1, 1, "av01") }, "unsupported"},
		{"grid without 'ispe'", func() testGrid { g := smallGrid(); g.props = map[uint16][]byte{1: {4, 5}}; return g }(), nil, "format"},
		{"tile without 'av1C'", func() testGrid { g := smallGrid(); g.props = map[uint16][]byte{4: {2, 4, 5}}; return g }(), nil, "format"},
		{"tiles of different sizes", func() testGrid {
			g := smallGrid()
			g.extra = [][]byte{testBox("ispe", fullBox(0, 0), u32(16), u32(9))}
			g.props = map[uint16][]byte{7: {9, 0x83, 4, 5}}
			return g
		}(), nil, "format"},
		{"tiles of different 'av1C'", func() testGrid {
			g := smallGrid()
			cfg := opaque420
			cfg.SeqLevelIdx0++
			g.extra = [][]byte{testBox("av1C", appendAV1Config(nil, &cfg))}
			g.props = map[uint16][]byte{7: {2, 0x89, 4, 5}}
			return g
		}(), nil, "format"},
		{"grid 'av1C' other than its tiles'", func() testGrid {
			g := smallGrid()
			g.props = map[uint16][]byte{1: {1, 7, 4}}
			return g
		}(), nil, "format"},
		{"grid 'pixi' other than its tiles'", func() testGrid {
			g := smallGrid()
			g.props = map[uint16][]byte{1: {1, 4, 8}}
			return g
		}(), nil, "format"},
		{"tile with transforms of its own", func() testGrid {
			g := smallGrid()
			g.extra = [][]byte{testBox("irot", []byte{1})}
			g.props = map[uint16][]byte{3: {2, 0x83, 4, 5, 0x89}}
			return g
		}(), nil, "unsupported"},
		{"colour tile that is an auxiliary image", func() testGrid {
			g := smallGrid()
			g.props = map[uint16][]byte{3: {2, 0x83, 6}}
			return g
		}(), nil, "format"},
		{"essential property of a tile", func() testGrid {
			g := smallGrid()
			g.extra = [][]byte{testBox("a1op", []byte{0})}
			g.props = map[uint16][]byte{3: {2, 0x83, 4, 5, 0x89}}
			return g
		}(), nil, "unsupported"},
		{"alpha images of the tiles", func() testGrid { g := smallGrid(); g.alpha = true; return g }(), func(t *testing.T, g *testGrid, tr *testTree) {
			auxl := tr.find(t, "meta", "iref", "auxl")
			auxl.data = cat(u16(g.alphaID()), u16(1), u16(2))
		}, "unsupported"},
		{"alpha grid of another size", func() testGrid {
			g := smallGrid()
			g.alpha = true
			g.extra = [][]byte{testBox("ispe", fullBox(0, 0), u32(44), u32(15))}
			g.props = map[uint16][]byte{g.alphaID(): {9, 6, 8}}
			return g
		}(), func(t *testing.T, g *testGrid, tr *testTree) { mdat(t, tr)[g.imageGridOffset(g.alphaID())+5]-- }, "unsupported"},
		{"colour tile of the alpha grid", func() testGrid { g := smallGrid(); g.alpha = true; return g }(), func(t *testing.T, g *testGrid, tr *testTree) {
			d := tr.find(t, "meta", "iref").kids[1]
			d.data = bytes.Clone(d.data)
			copy(d.data[4:], u16(2))
		}, "format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b []byte
			if tc.g.rows == 0 {
				tr := newTree(t, testFile(false))
				tr.setInfe(t, 1, 2, 0, 0, "grid")
				b = tr.bytes(t)
			} else {
				tr := tc.g.tree(t)
				if tc.edit != nil {
					tc.edit(t, &tc.g, tr)
				}
				b = tr.bytes(t)
			}
			_, err := Read(bytes.NewReader(b), WithData)
			if got := errorKind(err); got != tc.want {
				t.Errorf("Read returned %v (%s), want %s", err, got, tc.want)
			}
		})
	}
}

func TestParseImageGrid(t *testing.T) {
	for _, tc := range []struct {
		name       string
		b          []byte
		rows, cols int
		w, h       uint32
		want       string
	}{
		{"16-bit", []byte{0, 0, 1, 2, 0, 45, 0, 15}, 2, 3, 45, 15, "nil"},
		{"32-bit", []byte{0, 1, 255, 0, 0, 1, 0, 0, 0, 0, 0, 7}, 256, 1, 65536, 7, "nil"},
		{"other flags", []byte{0, 0xfe, 0, 0, 0, 1, 0, 1}, 1, 1, 1, 1, "nil"},
		{"version", []byte{1, 0, 0, 0, 0, 1, 0, 1}, 0, 0, 0, 0, "unsupported"},
		{"short header", []byte{0, 0, 0}, 0, 0, 0, 0, "format"},
		{"short fields", []byte{0, 1, 0, 0, 0, 0, 0, 1}, 0, 0, 0, 0, "format"},
		{"trailing bytes", []byte{0, 0, 0, 0, 0, 1, 0, 1, 0}, 0, 0, 0, 0, "format"},
		{"zero width", []byte{0, 0, 0, 0, 0, 0, 0, 1}, 0, 0, 0, 0, "format"},
		{"zero height", []byte{0, 0, 0, 0, 0, 1, 0, 0}, 0, 0, 0, 0, "format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, cols, w, h, err := parseImageGrid(tc.b)
			if got := errorKind(err); got != tc.want {
				t.Fatalf("parseImageGrid returned %v (%s), want %s", err, got, tc.want)
			}
			if rows != tc.rows || cols != tc.cols || w != tc.w || h != tc.h {
				t.Errorf("parseImageGrid returned %d rows, %d columns, %dx%d, want %d, %d, %dx%d", rows, cols, w, h, tc.rows, tc.cols, tc.w, tc.h)
			}
		})
	}
}

// TestReadGainMap checks that Read with WithGainMap returns the gain map
// of a file that testGainMap writes: the gain map image with its data,
// the metadata after the version byte of the 'tmap' item, and the colour
// properties of the 'tmap' item; and that no other mode reads it.
func TestReadGainMap(t *testing.T) {
	g := newTestGainMap()
	b := g.file(t)
	f, err := Read(bytes.NewReader(b), WithGainMap)
	if err != nil {
		t.Fatal(err)
	}
	if f.GainMapError != nil {
		t.Fatalf("GainMapError: %v", f.GainMapError)
	}
	if !bytes.Equal(f.Primary.Data, tileData(1)) || f.Primary.Width != testGainMapWidth {
		t.Errorf("primary item %d × %d with %d bytes, want the item 1", f.Primary.Width, f.Primary.Height, len(f.Primary.Data))
	}
	gm := f.GainMap
	if gm == nil {
		t.Fatal("no gain map")
	}
	want := GainMap{
		Image:             Image{Width: testMapWidth, Height: testMapHeight, Config: mono8, Data: tileData(3)},
		Metadata:          testGainMapMetadata,
		Color:             &NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true},
		ContentLightLevel: &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
	}
	if !reflect.DeepEqual(*gm, want) {
		t.Errorf("gain map %+v, want %+v", *gm, want)
	}
	for _, d := range []Detail{HeadersOnly, WithData, WithMetadata} {
		f, err := Read(bytes.NewReader(b), d)
		if err != nil || f.GainMap != nil || f.GainMapError != nil {
			t.Errorf("Read with %v: gain map %v, %v and error %v; want none", d, f.GainMap, f.GainMapError, err)
		}
	}
}

// TestReadGainMapVariants checks what Read with WithGainMap returns for
// variants of the file that testGainMap writes: the gain map, none for a
// file that does not signal one as libavif v1.4.2 finds it, or the error
// in GainMapError, while Read still returns the primary item.
func TestReadGainMapVariants(t *testing.T) {
	irot := testBox("irot", []byte{1})
	prof := testBox("colr", []byte("prof"), []byte("an ICC profile"))
	for _, tc := range []struct {
		name   string
		change func(g *testGainMap)
		want   string // "gain map", "none", or the kind of GainMapError
	}{
		{"without the 'tmap' brand", func(g *testGainMap) { g.brands = "avifmif1miaf" }, "none"},
		{"without a 'grpl' box", func(g *testGainMap) { g.grpl = nil }, "none"},
		{"primary item first in the 'altr' group", func(g *testGainMap) { g.grpl = altrGroup(4, 1, 2) }, "none"},
		{"first 'altr' group with the primary item decides", func(g *testGainMap) {
			g.grpl = cat(altrGroup(4, 1, 2), altrGroup(5, 2, 1))
		}, "none"},
		{"'altr' group without the primary item skipped", func(g *testGainMap) {
			g.grpl = cat(altrGroup(4, 2, 3), testBox("ster", fullBox(0, 0), u32(6), u32(0)), altrGroup(5, 2, 1))
		}, "gain map"},
		{"two 'grpl' boxes", func(g *testGainMap) { g.grpls = 1 }, "format"},
		{"'altr' box too short", func(g *testGainMap) {
			g.grpl = testBox("altr", fullBox(0, 0), u32(4), u32(3), u32(2), u32(1))
		}, "format"},
		{"one input", func(g *testGainMap) { g.dimg = [][]uint16{{2, 1}} }, "format"},
		{"three inputs", func(g *testGainMap) { g.dimg = [][]uint16{{2, 1, 3, 3}} }, "format"},
		{"first input not the primary item", func(g *testGainMap) { g.dimg = [][]uint16{{2, 3, 1}} }, "none"},
		{"missing gain map image", func(g *testGainMap) { g.dimg = [][]uint16{{2, 1, 9}} }, "format"},
		{"gain map image of another type", func(g *testGainMap) { g.items[2].typ = "mime" }, "unsupported"},
		{"gain map image without 'av1C'", func(g *testGainMap) { g.props = map[uint16][]byte{3: {4}} }, "format"},
		{"first 'tmap' item used", func(g *testGainMap) {
			g.items = append(g.items, testGainMapItem{4, "tmap", false})
			g.dimg = [][]uint16{{2, 1}, {4, 1, 3}}
			g.props = map[uint16][]byte{4: {1}}
		}, "format"},
		{"'tmap' item of another primary item skipped", func(g *testGainMap) {
			g.items = append([]testGainMapItem{{4, "tmap", false}}, g.items...)
			g.dimg = [][]uint16{{4, 3, 1}, {2, 1, 3}}
		}, "gain map"},
		{"'tmap' item without 'ispe'", func(g *testGainMap) { g.props = map[uint16][]byte{2: {6, 7}} }, "format"},
		{"'tmap' item of the size of the gain map", func(g *testGainMap) { g.props = map[uint16][]byte{2: {4, 6, 7}} }, "format"},
		{"'tmap' item with 'irot'", func(g *testGainMap) {
			g.extra = [][]byte{irot}
			g.props = map[uint16][]byte{2: {1, 6, 7, 0x88}}
		}, "unsupported"},
		{"'tmap' item with an essential unknown property", func(g *testGainMap) {
			g.extra = [][]byte{testBox("abcd")}
			g.props = map[uint16][]byte{2: {1, 6, 7, 0x88}}
		}, "unsupported"},
		{"'tmap' item with a non-essential unknown property", func(g *testGainMap) {
			g.extra = [][]byte{testBox("abcd")}
			g.props = map[uint16][]byte{2: {1, 6, 7, 8}}
		}, "gain map"},
		{"'tmap' item of version 1", func(g *testGainMap) { g.tmapData[0] = 1 }, "unsupported"},
		{"empty 'tmap' item", func(g *testGainMap) { g.tmapData = nil }, "format"},
		{"gain map data shared with the primary item", func(g *testGainMap) { g.alias = map[uint16]uint16{3: 1} }, "format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newTestGainMap()
			tc.change(&g)
			f, err := Read(bytes.NewReader(g.file(t)), WithGainMap)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if !bytes.Equal(f.Primary.Data, tileData(1)) {
				t.Errorf("primary item with %d bytes, want the item 1", len(f.Primary.Data))
			}
			got := errorKind(f.GainMapError)
			switch {
			case f.GainMap != nil:
				got = "gain map"
				if f.GainMapError != nil {
					t.Errorf("gain map with GainMapError %v", f.GainMapError)
				}
			case f.GainMapError == nil:
				got = "none"
			}
			if got != tc.want {
				t.Errorf("%s (%v), want %s", got, f.GainMapError, tc.want)
			}
		})
	}
	t.Run("ICC profile of the 'tmap' item", func(t *testing.T) {
		g := newTestGainMap()
		g.extra = [][]byte{prof}
		g.props = map[uint16][]byte{2: {1, 6, 8, 7}}
		f, err := Read(bytes.NewReader(g.file(t)), WithGainMap)
		if err != nil || f.GainMap == nil {
			t.Fatalf("Read: %v, %v", err, f.GainMapError)
		}
		if string(f.GainMap.ICCProfile) != "an ICC profile" || f.GainMap.Color == nil {
			t.Errorf("ICC profile %q with %v, want both 'colr' properties", f.GainMap.ICCProfile, f.GainMap.Color)
		}
	})
}
