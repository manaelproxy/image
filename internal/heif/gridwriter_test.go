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

import "testing"

// testGrid is a file whose primary item is a grid that gridFile writes, in
// the layout that avifenc writes: the colour grid is item 1 and its tiles
// the items after it, row by row, and with alpha the alpha grid follows,
// with its tiles after it and an 'auxl' reference to the colour grid. The
// grid items have 'ispe', 'colr' or 'auxC', and 'pixi' properties, and
// the tiles those and an essential 'av1C'; the ImageGrid of each grid and
// the data of each tile are in the 'mdat' box, unless idat moves the
// ImageGrids to an 'idat' box. A test changes the fields, or the boxes
// they are written as, to make the variants that Read must accept or
// reject.
type testGrid struct {
	rows, cols    int
	width, height uint32 // the output size, and the 'ispe' of each grid
	tileW, tileH  uint32
	wide          bool // 32-bit output_width and output_height
	alpha         bool
	idat          bool
	// shared gives the tiles of each grid the data of its first tile,
	// and writes the same data once, as libavif writes identical tiles,
	// and the ImageGrid of the alpha grid once with the colour grid's.
	shared bool
	// extra are properties appended to 'ipco', from index 9 on, and
	// props replaces the 'ipma' entries of the items it lists.
	extra [][]byte
	props map[uint16][]byte
}

// tiles returns the number of tiles of each grid.
func (g *testGrid) tiles() int { return g.rows * g.cols }

// alphaID returns the item ID of the alpha grid.
func (g *testGrid) alphaID() uint16 { return uint16(g.tiles() + 2) }

// imageGrid returns the ImageGrid of g.
func (g *testGrid) imageGrid() []byte {
	if g.wide {
		return cat([]byte{0, 1, byte(g.rows - 1), byte(g.cols - 1)}, u32(g.width), u32(g.height))
	}
	return cat([]byte{0, 0, byte(g.rows - 1), byte(g.cols - 1)}, u16(uint16(g.width)), u16(uint16(g.height)))
}

// imageGridOffset returns the offset in the 'mdat' box of the ImageGrid
// of the grid of item ID id, without an 'idat' box.
func (g *testGrid) imageGridOffset(id uint16) int {
	off := 0
	for i := uint16(1); i < id; i++ {
		if i == 1 || i == g.alphaID() {
			off += len(g.imageGrid())
		} else {
			off += len(tileData(i))
		}
	}
	return off
}

// tileData returns the data of the tile of item ID id.
func tileData(id uint16) []byte { return testData(20+int(id), byte(id)) }

// tileOf returns the data of the tile of item ID id of the grid of item
// ID grid.
func (g *testGrid) tileOf(grid, id uint16) []byte {
	if g.shared {
		return tileData(grid + 1)
	}
	return tileData(id)
}

// file returns the file of g.
func (g *testGrid) file(t testing.TB) []byte {
	t.Helper()
	type item struct {
		id     uint16
		typ    string
		hidden bool
		props  []byte // 'ipma' entries
		data   []byte
		inIdat bool
	}
	var items []item
	tileIDs := func(grid uint16) []byte {
		var b []byte
		for i := range g.tiles() {
			b = append(b, u16(grid+1+uint16(i))...)
		}
		return b
	}
	addGrid := func(id uint16, gridProps, tileProps []byte) {
		items = append(items, item{id: id, typ: "grid", props: gridProps, data: g.imageGrid(), inIdat: g.idat})
		for i := range g.tiles() {
			tid := id + 1 + uint16(i)
			items = append(items, item{id: tid, typ: "av01", hidden: true, props: tileProps, data: g.tileOf(id, tid)})
		}
	}
	// The properties are 1 'ispe' of the grid, 2 'ispe' of the tiles, 3
	// 'av1C' of the colour tiles, 4 'colr', 5 'pixi' of the colour, 6
	// 'auxC', 7 'av1C' of the alpha tiles and 8 'pixi' of the alpha.
	addGrid(1, []byte{1, 4, 5}, []byte{2, 0x83, 4, 5})
	refs := testBox("dimg", u16(1), u16(uint16(g.tiles())), tileIDs(1))
	if g.alpha {
		a := g.alphaID()
		addGrid(a, []byte{1, 6, 8}, []byte{2, 6, 0x87, 8})
		refs = cat(refs,
			testBox("dimg", u16(a), u16(uint16(g.tiles())), tileIDs(a)),
			testBox("auxl", u16(a), u16(1), u16(1)))
	}
	ipco := cat(append([][]byte{
		testBox("ispe", fullBox(0, 0), u32(g.width), u32(g.height)),
		testBox("ispe", fullBox(0, 0), u32(g.tileW), u32(g.tileH)),
		testBox("av1C", appendAV1Config(nil, &opaque420)),
		testBox("colr", []byte("nclx"), u16(1), u16(13), u16(6), []byte{0x80}),
		testBox("pixi", fullBox(0, 0), []byte{3, 8, 8, 8}),
		testBox("auxC", fullBox(0, 0), []byte(AlphaAuxType+"\x00")),
		testBox("av1C", appendAV1Config(nil, &mono8)),
		testBox("pixi", fullBox(0, 0), []byte{1, 8}),
	}, g.extra...)...)
	var iinf, ipma []byte
	for _, it := range items {
		var flags uint32
		if it.hidden {
			flags = 1
		}
		iinf = append(iinf, testBox("infe", fullBox(2, flags), u16(it.id), u16(0), []byte(it.typ), []byte{0})...)
		if p, ok := g.props[it.id]; ok {
			it.props = p
		}
		ipma = append(append(append(ipma, u16(it.id)...), byte(len(it.props))), it.props...)
	}
	// The 'meta' box is written twice, the second time with the offsets
	// of the data in the 'mdat' box after it, whose size the offsets do
	// not change.
	var idat []byte
	build := func(mdatStart int) (meta, mdat []byte) {
		var iloc []byte
		idat = nil
		written := map[string]int{} // offsets in mdat, with shared
		for _, it := range items {
			if it.inIdat {
				iloc = cat(iloc, u16(it.id), u16(1), u16(0), u16(1), u32(uint32(len(idat))), u32(uint32(len(it.data))))
				idat = append(idat, it.data...)
				continue
			}
			if g.idat {
				iloc = cat(iloc, u16(it.id), u16(0))
			} else {
				iloc = cat(iloc, u16(it.id))
			}
			off, ok := written[string(it.data)]
			if !ok || !g.shared {
				off = len(mdat)
				written[string(it.data)] = off
				mdat = append(mdat, it.data...)
			}
			iloc = cat(iloc, u16(0), u16(1), u32(uint32(mdatStart+off)), u32(uint32(len(it.data))))
		}
		// Without an 'idat' box, 'iloc' is of version 0, whose offsets
		// testTree.bytes moves with the 'mdat' box.
		version := uint8(0)
		if g.idat {
			version = 1
		}
		boxes := cat(
			testBox("hdlr", fullBox(0, 0), u32(0), []byte("pict"), make([]byte, 13)),
			testBox("pitm", fullBox(0, 0), u16(1)),
			testBox("iloc", fullBox(version, 0), []byte{0x44, 0x00}, u16(uint16(len(items))), iloc),
			testBox("iinf", fullBox(0, 0), u16(uint16(len(items))), iinf),
			testBox("iprp", testBox("ipco", ipco), testBox("ipma", fullBox(0, 0), u32(uint32(len(items))), ipma)),
			testBox("iref", fullBox(0, 0), refs),
		)
		if g.idat {
			boxes = cat(boxes, testBox("idat", idat))
		}
		return testBox("meta", fullBox(0, 0), boxes), mdat
	}
	ftyp := testBox("ftyp", []byte("avif"), u32(0), []byte("avifmif1miaf"))
	meta, _ := build(0)
	meta, mdat := build(len(ftyp) + len(meta) + 8)
	return cat(ftyp, meta, testBox("mdat", mdat))
}

// tree returns the file of g as a tree for a test to change, which
// testTree.bytes writes with the offsets of the data moved with the
// 'mdat' box when g has no 'idat' box.
func (g *testGrid) tree(t testing.TB) *testTree {
	t.Helper()
	b := g.file(t)
	return &testTree{nodes: parseTree(t, b), dataStart: mdatStart(t, b)}
}
