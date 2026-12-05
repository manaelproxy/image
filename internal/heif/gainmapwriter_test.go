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

// testGainMap is a file with a gain map that gainMapFile writes, in the
// layout that libavif v1.4.2 writes (avifEncoderFinish in src/write.c):
// item 1 is the primary item, item 2 the 'tmap' item, whose 'dimg'
// inputs are items 1 and 3, and item 3 the gain map image, hidden; an
// 'altr' entity group lists the 'tmap' item before the primary item, and
// the 'ftyp' box lists the 'tmap' brand. The primary item and the gain map
// have 'ispe', essential 'av1C' and 'colr' properties, and the 'tmap' item
// 'ispe', 'colr' and 'clli' ones, with the item data in the 'mdat' box. A
// test changes the fields to make the variants that Read must accept or
// reject.
type testGainMap struct {
	// brands are the compatible brands.
	brands string
	// items are the item IDs and types, in the order of the 'iinf' box.
	items []testGainMapItem
	// dimg are the 'dimg' references, each the ID of an item followed
	// by those of its inputs.
	dimg [][]uint16
	// grpl is the payload of the 'grpl' box, nil for none; grpls more
	// writes it that many times more.
	grpl  []byte
	grpls int
	// tmapData is the item data of the 'tmap' item.
	tmapData []byte
	// extra are properties appended to 'ipco', from index 8 on, and props
	// replaces the 'ipma' entries of the items it lists.
	extra [][]byte
	props map[uint16][]byte
	// alias gives the items it lists the extent of the data of another
	// item instead of their own.
	alias map[uint16]uint16
}

// testGainMapItem is an item of a testGainMap.
type testGainMapItem struct {
	id     uint16
	typ    string
	hidden bool
}

// The sizes of the images of a testGainMap: the primary item and the
// 'tmap' item, and the gain map.
const (
	testGainMapWidth, testGainMapHeight = 33, 17
	testMapWidth, testMapHeight         = 11, 6
)

// testGainMapMetadata is the gain map metadata in the 'tmap' item of a
// testGainMap, after its version byte, which internal/gainmap parses.
var testGainMapMetadata = testData(30, 9)

// newTestGainMap returns the testGainMap of a valid file.
func newTestGainMap() testGainMap {
	return testGainMap{
		brands:   "avifmif1miaftmap",
		items:    []testGainMapItem{{1, "av01", false}, {2, "tmap", false}, {3, "av01", true}},
		dimg:     [][]uint16{{2, 1, 3}},
		grpl:     altrGroup(4, 2, 1),
		tmapData: append([]byte{0}, testGainMapMetadata...),
	}
}

// altrGroup returns an 'altr' entity group of the ID id that lists ids.
func altrGroup(id uint32, ids ...uint32) []byte {
	b := cat(fullBox(0, 0), u32(id), u32(uint32(len(ids))))
	for _, e := range ids {
		b = append(b, u32(e)...)
	}
	return testBox("altr", b)
}

// itemData returns the item data of the item of ID id.
func (g *testGainMap) itemData(id uint16) []byte {
	if id == 2 {
		return g.tmapData
	}
	return tileData(id)
}

// file returns the file of g.
func (g *testGainMap) file(t testing.TB) []byte {
	t.Helper()
	// The properties are 1 'ispe' of the primary and 'tmap' items, 2
	// 'av1C' of the primary item, 3 'colr' of the primary item, 4 'ispe'
	// of the gain map, 5 'av1C' of the gain map, 6 'colr' of the 'tmap'
	// item and 7 its 'clli'.
	ipco := cat(append([][]byte{
		testBox("ispe", fullBox(0, 0), u32(testGainMapWidth), u32(testGainMapHeight)),
		testBox("av1C", appendAV1Config(nil, &opaque420)),
		testBox("colr", []byte("nclx"), u16(1), u16(13), u16(6), []byte{0x80}),
		testBox("ispe", fullBox(0, 0), u32(testMapWidth), u32(testMapHeight)),
		testBox("av1C", appendAV1Config(nil, &mono8)),
		testBox("colr", []byte("nclx"), u16(9), u16(16), u16(9), []byte{0x80}),
		testBox("clli", u16(1000), u16(400)),
	}, g.extra...)...)
	defaults := map[uint16][]byte{1: {1, 0x82, 3}, 2: {1, 6, 7}, 3: {4, 0x85}}
	var iinf, ipma []byte
	for _, it := range g.items {
		var flags uint32
		if it.hidden {
			flags = 1
		}
		iinf = append(iinf, testBox("infe", fullBox(2, flags), u16(it.id), u16(0), []byte(it.typ), []byte{0})...)
		props, ok := g.props[it.id]
		if !ok {
			props = defaults[it.id]
		}
		ipma = append(append(append(ipma, u16(it.id)...), byte(len(props))), props...)
	}
	var refs []byte
	for _, r := range g.dimg {
		b := cat(u16(r[0]), u16(uint16(len(r)-1)))
		for _, id := range r[1:] {
			b = append(b, u16(id)...)
		}
		refs = append(refs, testBox("dimg", b)...)
	}
	// The 'meta' box is written twice, the second time with the offsets
	// of the data in the 'mdat' box after it, whose size the offsets do
	// not change.
	build := func(mdatStart int) (meta, mdat []byte) {
		var iloc []byte
		offsets := map[uint16]int{}
		for _, it := range g.items {
			if _, ok := g.alias[it.id]; ok {
				continue
			}
			offsets[it.id] = len(mdat)
			mdat = append(mdat, g.itemData(it.id)...)
		}
		for _, it := range g.items {
			id := it.id
			if a, ok := g.alias[id]; ok {
				id = a
			}
			// Data of no bytes has no extent, since one of length 0
			// would extend to the end of the file.
			if len(g.itemData(id)) == 0 {
				iloc = cat(iloc, u16(it.id), u16(0), u16(0))
				continue
			}
			iloc = cat(iloc, u16(it.id), u16(0), u16(1), u32(uint32(mdatStart+offsets[id])), u32(uint32(len(g.itemData(id)))))
		}
		boxes := cat(
			testBox("hdlr", fullBox(0, 0), u32(0), []byte("pict"), make([]byte, 13)),
			testBox("pitm", fullBox(0, 0), u16(1)),
			testBox("iloc", fullBox(0, 0), []byte{0x44, 0x00}, u16(uint16(len(g.items))), iloc),
			testBox("iinf", fullBox(0, 0), u16(uint16(len(g.items))), iinf),
			testBox("iprp", testBox("ipco", ipco), testBox("ipma", fullBox(0, 0), u32(uint32(len(g.items))), ipma)),
			testBox("iref", fullBox(0, 0), refs),
		)
		if g.grpl != nil {
			for range 1 + g.grpls {
				boxes = append(boxes, testBox("grpl", g.grpl)...)
			}
		}
		return testBox("meta", fullBox(0, 0), boxes), mdat
	}
	ftyp := testBox("ftyp", []byte("avif"), u32(0), []byte(g.brands))
	meta, _ := build(0)
	meta, mdat := build(len(ftyp) + len(meta) + 8)
	return cat(ftyp, meta, testBox("mdat", mdat))
}
