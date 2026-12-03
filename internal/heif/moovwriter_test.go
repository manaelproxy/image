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

// testTrack is an image sequence track that sequenceFile writes, in the
// layout that avifenc writes: one chunk of all the samples, unless
// perChunk splits them, in an 'mdat' box after the 'moov' box. A test
// changes its fields, or the boxes they are written as, to make the
// variants that Read must accept or reject.
type testTrack struct {
	id      uint32
	handler string
	// entry is the sample entry, and tref the payload of the 'tref'
	// box, which is left out when nil.
	entry []byte
	tref  []byte
	// edts is the payload of the 'edts' box, which is left out when nil.
	edts []byte
	// tkhdVersion selects the layout of 'tkhd', duration its duration,
	// and matrix its matrix, the identity when nil.
	tkhdVersion uint8
	duration    uint64
	matrix      []uint32
	timescale   uint32
	samples     [][]byte
	// stts is the payload of the 'stts' box, one run of durations of 1
	// when nil, and stss that of the 'stss' box, which is left out when
	// nil.
	stts []byte
	stss []byte
	// perChunk, if not 0, is the number of samples of each chunk.
	perChunk int
	// extraStbl is appended to the 'stbl' box, and stbl, if set,
	// replaces the 'stbl' box that the fields would write.
	extraStbl []byte
	stbl      func(chunkOffsets []byte) []byte
	// dref is the payload of the 'dref' box, an entry for the file
	// itself when nil.
	dref []byte
}

// visualEntry returns a VisualSampleEntry of type typ, of w × h, with the
// data_reference_index 1 and the boxes kids.
func visualEntry(typ string, w, h uint16, kids ...[]byte) []byte {
	p := cat(make([]byte, 6), u16(1), make([]byte, 16), u16(w), u16(h),
		u32(0x00480000), u32(0x00480000), u32(0), u16(1), make([]byte, 32), u16(0x18), u16(0xffff))
	for _, k := range kids {
		p = append(p, k...)
	}
	return testBox(typ, p)
}

// av1CBox returns the 'av1C' box of c.
func av1CBox(c AV1Config) []byte { return testBox("av1C", appendAV1Config(nil, &c)) }

// colorTrack returns a colour track of n samples of 33 × 17, of the
// configuration opaque420, with a 'colr' box of the colour information
// of testFile.
func colorTrack(n int) *testTrack {
	t := &testTrack{
		id: 1, handler: "pict", timescale: 30, duration: uint64(n),
		entry: visualEntry("av01", 33, 17, av1CBox(opaque420),
			testBox("colr", []byte("nclx"), u16(1), u16(13), u16(6), []byte{0})),
	}
	for i := range n {
		t.samples = append(t.samples, testData(20+i, byte(i)))
	}
	return t
}

// alphaTrack returns the alpha track of a colour track of n samples.
func alphaTrack(n int) *testTrack {
	t := &testTrack{
		id: 2, handler: "auxv", timescale: 30, duration: uint64(n),
		entry: visualEntry("av01", 33, 17, av1CBox(mono8),
			testBox("auxi", fullBox(0, 0), []byte(AlphaAuxType), []byte{0})),
		tref: testBox("auxl", u32(1)),
	}
	for i := range n {
		t.samples = append(t.samples, testData(10+i, byte(100+i)))
	}
	return t
}

// repeatEdit returns the payload of an 'edts' box whose edit list
// repeats segment units of the movie timescale, as avifenc writes it.
func repeatEdit(segment uint64) []byte {
	return testBox("elst", fullBox(1, 1), u32(1), u64(segment), u64(0), u16(1), u16(0))
}

// trakBox returns the 'trak' box of t, whose samples start at the
// offset base of the file.
func (t *testTrack) trakBox(base uint64) []byte {
	var tkhd []byte
	if t.tkhdVersion == 1 {
		tkhd = cat(fullBox(1, 1), u64(0), u64(0), u32(t.id), u32(0), u64(t.duration))
	} else {
		tkhd = cat(fullBox(t.tkhdVersion, 1), u32(0), u32(0), u32(t.id), u32(0), u32(uint32(t.duration)))
	}
	tkhd = cat(tkhd, make([]byte, 16))
	matrix := t.matrix
	if matrix == nil {
		matrix = identityMatrix[:]
	}
	for _, m := range matrix {
		tkhd = append(tkhd, u32(m)...)
	}
	tkhd = cat(tkhd, u32(33<<16), u32(17<<16))

	stts := t.stts
	if stts == nil {
		stts = cat(u32(1), u32(uint32(len(t.samples))), u32(1))
	}
	perChunk := t.perChunk
	if perChunk == 0 {
		perChunk = max(len(t.samples), 1)
	}
	var sizes, offsets []byte
	off := base
	for i, s := range t.samples {
		if i%perChunk == 0 {
			offsets = append(offsets, u32(uint32(off))...)
		}
		sizes = append(sizes, u32(uint32(len(s)))...)
		off += uint64(len(s))
	}
	chunkOffsets := cat(u32(uint32(len(offsets)/4)), offsets)
	// One run of full chunks, and one for a last chunk of fewer.
	stsc := cat(u32(1), u32(1), u32(uint32(perChunk)), u32(1))
	if n := len(t.samples); n > perChunk && n%perChunk != 0 {
		stsc = cat(u32(2), u32(1), u32(uint32(perChunk)), u32(1), u32(uint32(n/perChunk+1)), u32(uint32(n%perChunk)), u32(1))
	}
	var stbl []byte
	if t.stbl != nil {
		stbl = t.stbl(chunkOffsets)
	} else {
		stbl = cat(
			testBox("stsd", fullBox(0, 0), u32(1), t.entry),
			testBox("stts", fullBox(0, 0), stts),
			testBox("stsc", fullBox(0, 0), stsc),
			testBox("stsz", fullBox(0, 0), u32(0), u32(uint32(len(t.samples))), sizes),
			testBox("stco", fullBox(0, 0), chunkOffsets),
		)
		if t.stss != nil {
			stbl = cat(stbl, testBox("stss", fullBox(0, 0), t.stss))
		}
		stbl = cat(stbl, t.extraStbl)
	}
	dref := t.dref
	if dref == nil {
		dref = cat(fullBox(0, 0), u32(1), testBox("url ", fullBox(0, 1)))
	}
	minf := testBox("minf",
		testBox("vmhd", fullBox(0, 1), make([]byte, 8)),
		testBox("dinf", testBox("dref", dref)),
		testBox("stbl", stbl),
	)
	mdia := testBox("mdia",
		testBox("mdhd", fullBox(0, 0), u32(0), u32(0), u32(t.timescale), u32(uint32(t.duration)), u16(0x55c4), u16(0)),
		testBox("hdlr", fullBox(0, 0), u32(0), []byte(t.handler), make([]byte, 12), []byte{0}),
		minf,
	)
	p := testBox("tkhd", tkhd)
	if t.tref != nil {
		p = cat(p, testBox("tref", t.tref))
	}
	if t.edts != nil {
		p = cat(p, testBox("edts", t.edts))
	}
	return testBox("trak", p, mdia)
}

// sequenceFile writes an image sequence file of the tracks, with the
// brands brands, after 'avif' if nil, and before the 'moov' box the
// boxes before, such as a 'meta' box.
func sequenceFile(brands []string, before []byte, tracks ...*testTrack) []byte {
	if brands == nil {
		brands = []string{"avis", "avif", "msf1", "miaf"}
	}
	ftyp := cat([]byte(brands[0]), u32(0))
	for _, b := range brands {
		ftyp = append(ftyp, b...)
	}
	ftypBox := testBox("ftyp", ftyp)
	moov := func(base uint64) []byte {
		p := testBox("mvhd", fullBox(0, 0), u32(0), u32(0), u32(1000), u32(0), make([]byte, 80))
		for _, t := range tracks {
			p = append(p, t.trakBox(base)...)
			for _, s := range t.samples {
				base += uint64(len(s))
			}
		}
		return testBox("moov", p)
	}
	// The offsets are 32-bit fields, so the size of the 'moov' box does
	// not change with them.
	base := uint64(len(ftypBox) + len(before) + len(moov(0)) + 8)
	var data []byte
	for _, t := range tracks {
		for _, s := range t.samples {
			data = append(data, s...)
		}
	}
	return cat(ftypBox, before, moov(base), testBox("mdat", data))
}
