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

package av1

import (
	"bytes"
	"errors"
	"image"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// checkError fails unless err is one of the errors the parsers document.
func checkError(t *testing.T, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) && err != io.ErrUnexpectedEOF {
		t.Fatalf("undocumented error %v", err)
	}
}

// addFixtureItems adds the AV1 image items of the avifenc files of
// internal/heif to the seed corpus.
func addFixtureItems(f *testing.F) {
	paths, _ := filepath.Glob(filepath.Join("..", "heif", "testdata", "*.avif"))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			f.Fatal(err)
		}
		file, err := heif.Read(bytes.NewReader(data), heif.WithData)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(file.Primary.Data)
		if file.Alpha != nil {
			f.Add(file.Alpha.Data)
		}
	}
}

// FuzzParseTemporalUnit checks that ParseTemporalUnit returns only the
// documented errors, and that a temporal unit it parses is written
// again by AppendOBU, AppendSequenceHeader, AppendFrameHeader and
// AppendTileGroup to one that parses to the same frames.
func FuzzParseTemporalUnit(f *testing.F) {
	addFixtureItems(f)
	seq := reducedSequence(1000, 600)
	b := &unitBuilder{t: f}
	b.seq(seq).frame(seq, OBUHeader{}, tiledFrame(seq), testTiles(8))
	f.Add(b.data)
	full := fullSequence()
	g := keyFrame(full, 80)
	g.AllowScreenContentTools = true
	derive(full, g)
	b = &unitBuilder{t: f}
	b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil).seq(full).frameHeader(full, OBUHeader{HasExtension: true}, g).
		tileGroup(OBUHeader{HasExtension: true}, g, 0, testTiles(1))
	f.Add(b.data)
	f.Fuzz(func(t *testing.T, data []byte) {
		tu, err := ParseTemporalUnit(data, nil)
		if err != nil {
			checkError(t, err)
			return
		}
		if len(tu.Frames) == 0 {
			return
		}
		payload, err := AppendSequenceHeader(nil, tu.Sequence)
		if err != nil {
			t.Fatalf("AppendSequenceHeader: %v", err)
		}
		out := AppendOBU(nil, OBUHeader{Type: OBUSequenceHeader}, payload)
		for _, fr := range tu.Frames {
			if fr.Header.ShowExistingFrame {
				continue
			}
			if len(fr.Tiles) != fr.Header.TileInfo.NumTiles() {
				t.Fatalf("%d tiles of %d", len(fr.Tiles), fr.Header.TileInfo.NumTiles())
			}
			tiles := make([][]byte, len(fr.Tiles))
			for i, tile := range fr.Tiles {
				if len(tile.Data) == 0 {
					t.Fatal("empty tile")
				}
				tiles[i] = tile.Data
			}
			h := fr.OBUHeader
			h.Type = OBUFrame
			payload, err := AppendFrameHeader(nil, tu.Sequence, h, fr.Header, false)
			if err != nil {
				t.Fatalf("AppendFrameHeader: %v", err)
			}
			if payload, err = AppendTileGroup(payload, fr.Header, 0, tiles, true); err != nil {
				t.Fatalf("AppendTileGroup: %v", err)
			}
			out = AppendOBU(out, h, payload)
		}
		again, err := ParseTemporalUnit(out, nil)
		if err != nil {
			t.Fatalf("written again: %v", err)
		}
		var want []Frame
		for _, fr := range tu.Frames {
			if !fr.Header.ShowExistingFrame {
				fr.OBUHeader.Type = OBUFrame
				want = append(want, fr)
			}
		}
		if !reflect.DeepEqual(again.Sequence, tu.Sequence) || !reflect.DeepEqual(again.Frames, want) {
			t.Fatal("temporal unit written again parses differently")
		}
	})
}

// fuzzSequences are the sequence headers that FuzzParseFrameHeader
// parses frame headers for, chosen by its first argument.
func fuzzSequences() []*SequenceHeader {
	m := testSequences()
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	seqs := make([]*SequenceHeader, len(names))
	for i, name := range names {
		seqs[i] = m[name]
	}
	return seqs
}

// FuzzParseFrameHeader checks that ParseFrameHeader returns only the
// documented errors, and that AppendFrameHeader writes what it parses
// to bytes that parse to the same header.
func FuzzParseFrameHeader(f *testing.F) {
	seqs := fuzzSequences()
	for i, seq := range seqs {
		for _, c := range frameCases() {
			if reflect.DeepEqual(c.seq, seq) {
				fh := c.f(seq)
				derive(seq, fh)
				var w bitWriter
				fh.write(&w, seq, c.h, nil)
				w.trailingBits()
				f.Add(byte(i), byte(c.h.TemporalID), w.buf)
			}
		}
	}
	f.Fuzz(func(t *testing.T, sel, layer byte, payload []byte) {
		seq := seqs[int(sel)%len(seqs)]
		h := OBUHeader{Type: OBUFrameHeader, HasExtension: true, TemporalID: layer & 7, SpatialID: layer >> 3 & 3}
		fh, err := ParseFrameHeader(seq, h, payload)
		if err != nil {
			checkError(t, err)
			return
		}
		if fh.ShowExistingFrame {
			return
		}
		data, err := AppendFrameHeader(nil, seq, h, fh, true)
		if err != nil {
			t.Fatalf("AppendFrameHeader: %v", err)
		}
		if again, err := ParseFrameHeader(seq, h, data); err != nil || !reflect.DeepEqual(again, fh) {
			t.Fatalf("written again: %v", err)
		}
	})
}

// FuzzParseSequenceHeader checks that ParseSequenceHeader returns only
// the documented errors, and that AppendSequenceHeader writes what it
// parses to bytes that parse to the same header.
func FuzzParseSequenceHeader(f *testing.F) {
	for _, seq := range fuzzSequences() {
		data, err := AppendSequenceHeader(nil, seq)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		seq, err := ParseSequenceHeader(payload)
		if err != nil {
			checkError(t, err)
			return
		}
		data, err := AppendSequenceHeader(nil, seq)
		if err != nil {
			t.Fatalf("AppendSequenceHeader: %v", err)
		}
		if again, err := ParseSequenceHeader(data); err != nil || !reflect.DeepEqual(again, seq) {
			t.Fatalf("written again: %v", err)
		}
	})
}

// fuzzCDFs returns CDFs of 2 to 16 values for the symbol fuzz targets.
func fuzzCDFs() [][]uint16 {
	return [][]uint16{
		{16384, 32768, 0},
		{100, 32768, 0},
		{32000, 32768, 0},
		{4096, 8192, 30000, 32768, 0},
		{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 32768, 0},
		{2048, 4096, 6144, 8192, 10240, 12288, 14336, 16384, 18432, 20480, 22528, 24576, 26624, 28672, 30720, 32768, 0},
	}
}

// FuzzSymbolDecoder decodes arbitrary tile data with adapting CDFs and
// checks that the decoder stays within the invariants of Section 8.2,
// never reads past the data, and that exit_symbol() reports only a
// FormatError.
func FuzzSymbolDecoder(f *testing.F) {
	f.Add([]byte{0x80}, uint64(0))
	f.Add([]byte{0x00, 0x00, 0x00}, uint64(1))
	f.Add(bytes.Repeat([]byte{0xa5}, 100), uint64(12345))
	f.Fuzz(func(t *testing.T, data []byte, choices uint64) {
		if len(data) == 0 {
			return
		}
		cdfs := fuzzCDFs()
		var d symbolDecoder
		d.init(data, choices&1 != 0)
		for i := range 8*len(data) + 32 {
			c := choices >> (i % 61)
			switch c & 3 {
			case 0, 1:
				cdf := cdfs[int(c>>2)%len(cdfs)]
				if s := d.readSymbol(cdf); s < 0 || s >= len(cdf)-1 {
					t.Fatalf("symbol %d of %d", s, len(cdf)-1)
				}
				if cdf[len(cdf)-2] != 1<<15 || !slices.IsSorted(cdf[:len(cdf)-1]) || cdf[0] == 0 {
					t.Fatalf("CDF adapted to %v", cdf)
				}
			case 2:
				d.readLiteral(int(c>>2) % 33)
			case 3:
				n := uint32(c>>2)%1000 + 1
				if v := d.readNS(n); v >= n {
					t.Fatalf("NS(%d) = %d", n, v)
				}
			}
			if d.rng < 1<<15 || d.rng >= 1<<16 || d.val >= d.rng || d.r.overrun {
				t.Fatalf("range %d, value %d, overrun %v", d.rng, d.val, d.r.overrun)
			}
		}
		if err := d.exit(); err != nil {
			checkError(t, err)
		}
	})
}

// FuzzSymbolEncoder encodes symbols, bools, literals and NS(n) values
// chosen by the input and checks that the decoder returns them and
// accepts the padding.
func FuzzSymbolEncoder(f *testing.F) {
	f.Add([]byte{}, false)
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, true)
	f.Add(bytes.Repeat([]byte{0xff, 0x00, 0x7f}, 50), false)
	f.Fuzz(func(t *testing.T, data []byte, disable bool) {
		cdfs := fuzzCDFs()
		ops := make([]symbolOp, 0, len(data)/2)
		for i := 0; i+1 < len(data); i += 2 {
			a, v := data[i], uint32(data[i+1])
			op := symbolOp{kind: int(a & 3)}
			switch op.kind {
			case 0:
				op.cdf = int(a>>2) % len(cdfs)
				op.value = v % uint32(len(cdfs[op.cdf])-1)
			case 1:
				op.value = v & 1
			case 2:
				op.n = uint32(a>>2) % 33
				op.value = (v*0x9e3779b9 + v) & uint32(1<<op.n-1)
			case 3:
				op.n = uint32(a>>2)<<4 + 1
				op.value = v % op.n
			}
			ops = append(ops, op)
		}
		var e symbolEncoder
		e.init(disable)
		out := encodeOps(&e, ops, cloneCDFs(cdfs))
		var d symbolDecoder
		d.init(out, disable)
		if i := decodeOps(&d, ops, cloneCDFs(cdfs)); i >= 0 {
			t.Fatalf("op %d (%+v) decoded wrongly", i, ops[i])
		}
		if err := d.exit(); err != nil {
			t.Fatalf("exit_symbol: %v", err)
		}
	})
}

// fuzzImage builds a w × h image from data, a 4:2:0 one or, with mono,
// a monochrome one, its samples taken from data in turn.
func fuzzImage(w, h int, mono bool, data []byte) image.Image {
	sample := func(i int) uint8 {
		if len(data) == 0 {
			return uint8(i)
		}
		return data[i%len(data)]
	}
	if mono {
		m := image.NewGray(image.Rect(0, 0, w, h))
		for i := range m.Pix {
			m.Pix[i] = sample(i)
		}
		return m
	}
	m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for i := range m.Y {
		m.Y[i] = sample(i)
	}
	for i := range m.Cb {
		m.Cb[i] = sample(3 * i)
		m.Cr[i] = sample(5 * i)
	}
	return m
}

// FuzzEncode checks that the encoder's output, with its own choices or
// with random ones, parses, reads back to the symbols and the levels it
// wrote, and decodes to its reconstruction, for images of any small
// size, tiles and any base_q_idx, lossless at 0, from 8-bit images or
// from 10-bit planes, as bit 2 of flags chooses, and with the random
// choices, with or without filter intra and the intra edge filter, with
// or without TX_MODE_SELECT, as the low bit of seed chooses, and an
// 8-bit image at 8 or 10 bits, as the next bit chooses.
func FuzzEncode(f *testing.F) {
	f.Add(uint8(1), uint8(1), uint8(0), uint8(testBaseQIdx), uint64(0), []byte{0})
	f.Add(uint8(17), uint8(13), uint8(1), uint8(0), uint64(1), []byte{1, 2, 3, 200})
	f.Add(uint8(130), uint8(70), uint8(2), uint8(30), uint64(2), []byte{9, 80, 160, 240})
	f.Add(uint8(70), uint8(40), uint8(0x0b), uint8(255), uint64(3), []byte{0, 255, 7})
	f.Add(uint8(45), uint8(33), uint8(0x82), uint8(90), uint64(4), []byte{30, 140, 220})
	f.Add(uint8(66), uint8(35), uint8(0x0c), uint8(testBaseQIdx), uint64(5), []byte{0, 3, 255, 128, 77})
	f.Add(uint8(9), uint8(6), uint8(0x05), uint8(0), uint64(6), []byte{1, 254})
	f.Add(uint8(40), uint8(24), uint8(0x86), uint8(60), uint64(7), []byte{9, 99, 199})
	f.Fuzz(func(t *testing.T, w, h, flags, q uint8, seed uint64, data []byte) {
		if w == 0 || h == 0 {
			return
		}
		mono, random, highBitDepth := flags&1 != 0, flags&2 != 0, flags&4 != 0
		p := encodeParams{baseQIdx: q, tileColsLog2: int(flags >> 3 & 3), tileRowsLog2: int(flags >> 5 & 3)}
		if random {
			p.choose = func(*source) blockChooser { return &randomChooser{r: rand.New(rand.NewPCG(seed, 3))} }
			p.filterIntra, p.edgeFilter = flags&0x80 != 0, flags&0x80 != 0
			p.txModeSelect = seed&1 != 0
			if seed&2 != 0 && !highBitDepth {
				p.bitDepth = 10
			}
		}
		if highBitDepth {
			checkPlanesRoundTrip(t, fuzzPlanes(int(w), int(h), mono, data), p)
			return
		}
		checkRoundTrip(t, fuzzImage(int(w), int(h), mono, data), p)
	})
}

// fuzzPlanes builds w × h 10-bit planes from data, 4:2:0 or, with mono,
// monochrome, each sample taken from two bytes of data in turn, so that
// it spans the 10-bit range.
func fuzzPlanes(w, h int, mono bool, data []byte) *ycbcr.Planes {
	sample := func(i int) uint16 {
		if len(data) == 0 {
			return uint16(i) & 1023
		}
		return (uint16(data[2*i%len(data)])<<8 | uint16(data[(2*i+1)%len(data)])) & 1023
	}
	p := &ycbcr.Planes{Width: w, Height: h, BitDepth: 10, Monochrome: mono, SubsamplingX: true, SubsamplingY: true,
		Y: make([]uint16, w*h), YStride: w}
	for i := range p.Y {
		p.Y[i] = sample(i)
	}
	if !mono {
		cw, ch := (w+1)/2, (h+1)/2
		p.Cb, p.Cr, p.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
		for i := range p.Cb {
			p.Cb[i] = sample(3 * i)
			p.Cr[i] = sample(5 * i)
		}
	}
	return p
}

// FuzzDecodeTiles checks that the reading direction of the tile syntax
// returns only the documented errors for arbitrary tile data, and never
// panics or loops, with or without filter intra and the intra edge
// filter, and with or without the screen content tools and intra block
// copy, with or without segmentation, delta q, delta lf and quantizer
// matrices, as fuzzSegmentation chooses them, with or without
// TX_MODE_SELECT, and at 8 or 10 bits, as highBitdepth chooses, on
// which the palettes, the dequantization, the inverse transforms, the
// prediction and the reconstruction depend; a frame it decodes must
// hold only samples below 1 << BitDepth. The seeds with them are coded
// with random choices, so that they use filter intra, chroma from luma, palettes, intra block
// copy, segments, deltas, matrices and transform sizes smaller than the
// largest; those with segments, deltas and matrices are small, so that a
// tile fits in the 255 bytes its length byte allows. Those with intra
// block copy are large enough to have INTRABC_DELAY_SB64 superblocks
// before some blocks, which skipSeedChooser keeps few and skipped, and
// varTxSeedChooser few and with no levels, so that a tile fits in the
// 255 bytes its length byte allows. The frame is then filtered as
// decodeFrame filters it, with the loop filter that fuzzLoopFilter
// chooses from lf, which leaves the tile syntax as it is, so that each
// seed takes a different one, and with CDEF, which fuzzCDEF chooses from
// cdef; read_cdef() reads cdef_idx in the tiles, so that the seeds that
// take it are coded with it. A frame that does not allow intra block
// copy, which a frame with superres cannot, is coded with superres if
// superres is not 0, with SuperresDenom 9 + superres % 8, so that the
// tiles cover FrameWidth and the upscaling process widens the frame to
// w; the seeds without intra block copy whose index is 1 modulo 4 are
// coded with it. A frame with enable_restoration, where lr is not 0, is
// coded with the lr_params() that fuzzRestoration chooses from lr, so
// that read_lr() reads restoration units in the tiles and the loop
// restoration process filters the frame with them; two in three of the
// seeds with CDEF are coded with it, with units chosen at random. The
// tiles are decoded in one goroutine and in three, which must return the
// same frame or the same error.
func FuzzDecodeTiles(f *testing.F) {
	type seed struct {
		flags, seg uint8
		w, h       int
	}
	seeds := []seed{{0, 0, 40, 24}, {1, 0, 40, 24}, {6, 0, 40, 24}, {0x08, 0, 40, 24}, {0x40, 0, 40, 24}, {0x80, 0, 40, 24}, {0xc0, 0, 40, 24}, {0xc1, 0, 40, 24},
		{0x08, 0, 255, 136}, {0x09, 0, 255, 72}, {0xc8, 0, 255, 136},
		{0, 0x01, 24, 16}, {1, 0x02, 24, 16}, {0, 0x03, 24, 16}, {0, 0x24, 24, 16}, {0, 0x1c, 16, 16}, {1, 0x6d, 24, 16},
		{2, 0x3e, 24, 16}, {0xc8, 0x05, 24, 16}, {0, 0x80, 24, 16}, {0, 0x82, 24, 16},
		{0x20, 0, 24, 16}, {0x21, 0, 40, 24}, {0xe0, 0x02, 24, 16}, {0x28, 0, 255, 136}}
	// The seeds at 10 bits, after those at 8.
	eightBit := len(seeds)
	seeds = append(seeds, seed{0, 0, 40, 24}, seed{1, 0, 40, 24}, seed{0xc0, 0, 24, 16}, seed{0xc1, 0, 24, 16}, seed{0x08, 0, 24, 16},
		seed{0, 0x81, 24, 16}, seed{1, 0x06, 24, 16}, seed{0x20, 0, 24, 16}, seed{0x09, 0, 255, 72})
	for i, s := range seeds {
		high := i >= eightBit
		flags, seg := s.flags, s.seg
		p := encodeParams{
			baseQIdx: testBaseQIdx, tileColsLog2: int(flags >> 1 & 3), filterIntra: flags&0x40 != 0, edgeFilter: flags&0x80 != 0,
			intrabc: flags&0x08 != 0, header: fuzzSegmentation(seg, flags&0x08 != 0), txModeSelect: flags&0x20 != 0,
		}
		if high {
			p.bitDepth = 10
		}
		switch {
		case s.w > 40 && p.txModeSelect:
			p.choose = func(*source) blockChooser {
				return &varTxSeedChooser{skipSeedChooser{randomChooser{r: rand.New(rand.NewPCG(uint64(flags), 6))}}}
			}
		case s.w > 40:
			p.choose = func(*source) blockChooser {
				return &skipSeedChooser{randomChooser{r: rand.New(rand.NewPCG(uint64(flags), 6))}}
			}
		case p.filterIntra || p.edgeFilter || p.intrabc || p.txModeSelect || seg != 0 || high:
			p.choose = func(*source) blockChooser {
				return &randomChooser{r: rand.New(rand.NewPCG(uint64(flags)<<8|uint64(seg), 6))}
			}
		}
		// CDEF in two of every three seeds coded with random choices,
		// which choose cdef_idx, among those without intra block copy or
		// segments.
		var cdef uint8
		if p.choose != nil && flags&0x08 == 0 && seg == 0 && i%3 != 2 {
			cdef = uint8(i*0x2b + 0x07)
			numPlanes := 3 - 2*int(flags&1)
			p.cdef, p.header = true, headers(p.header, func(h *FrameHeader) { fuzzCDEF(h, numPlanes, cdef) })
		}
		var lr uint8
		if cdef != 0 && i%3 != 1 {
			lr = uint8(i*0x5d + 0x13)
			numPlanes := 3 - 2*int(flags&1)
			p.header = headers(p.header, func(h *FrameHeader) { fuzzRestoration(h, numPlanes, lr) })
			p.restoration = randomUnits(uint64(i))
		}
		var superres uint8
		if flags&0x08 == 0 && i%4 == 1 {
			superres = uint8(i)
			p.superresDenom = fuzzSuperresDenom(superres)
		}
		e, err := encode(fuzzImage(s.w, s.h, flags&1 != 0, []byte{3, 50, 200}), p)
		if err != nil {
			f.Fatal(err)
		}
		tu, err := ParseTemporalUnit(e.Data, nil)
		if err != nil {
			f.Fatal(err)
		}
		var tiles []byte
		for _, tile := range tu.Frames[0].Tiles {
			tiles = append(tiles, byte(len(tile.Data)))
			tiles = append(tiles, tile.Data...)
		}
		f.Add(uint8(s.w), uint8(s.h), flags, seg, uint8(testBaseQIdx), high, uint8(i*0x35+0x11), cdef, superres, lr, tiles)
	}
	f.Fuzz(func(t *testing.T, w, h, flags, seg, q uint8, highBitdepth bool, lf, cdef, superres, lr uint8, data []byte) {
		if w == 0 || h == 0 {
			return
		}
		src := &source{width: int(w), height: int(h), numPlanes: 3}
		if flags&1 != 0 {
			src.numPlanes = 1
		}
		seq := encoderSequence(src)
		if highBitdepth {
			seq.ColorConfig.BitDepth = 10
		}
		seq.EnableFilterIntra, seq.EnableIntraEdgeFilter = flags&0x40 != 0, flags&0x80 != 0
		seq.EnableCDEF = cdef != 0
		seq.EnableRestoration = lr != 0
		denom := superresNum
		if superres != 0 && flags&0x08 == 0 {
			seq.EnableSuperres, denom = true, fuzzSuperresDenom(superres)
		}
		hdr := encoderFrameHeader(seq, q, int(flags>>1&3), int(flags>>4&1), denom)
		hdr.AllowScreenContentTools, hdr.AllowIntraBC = flags&0x08 != 0, flags&0x08 != 0
		fuzzSegmentation(seg, hdr.AllowIntraBC)(hdr)
		hdr.Segmentation.derive()
		hdr.deriveLossless()
		switch {
		case hdr.CodedLossless:
			hdr.TxMode = Only4x4
		case flags&0x20 != 0:
			hdr.TxMode = TxModeSelect
		}
		fuzzLoopFilter(hdr, src.numPlanes, lf)
		fuzzCDEF(hdr, src.numPlanes, cdef)
		fuzzRestoration(hdr, src.numPlanes, lr)
		// Each tile is a length byte and that many bytes of data.
		var tiles []Tile
		for i := range hdr.TileInfo.NumTiles() {
			n := 0
			if len(data) > 0 {
				n, data = int(data[0]), data[1:]
			}
			n = min(n, len(data))
			tiles = append(tiles, Tile{Row: i / hdr.TileInfo.TileCols, Col: i % hdr.TileInfo.TileCols, Data: data[:n]})
			data = data[n:]
		}
		fs, err := decodeFrame(seq, hdr, tiles, decodeParams{workers: 1})
		// The tiles decoded in several goroutines give the same frame, or
		// the same error.
		par, parErr := decodeFrame(seq, hdr, tiles, decodeParams{workers: 3})
		if !reflect.DeepEqual(parErr, err) {
			t.Fatalf("three goroutines return %v, one %v", parErr, err)
		}
		if err == nil && !reflect.DeepEqual(par, fs) {
			t.Fatal("three goroutines decode a frame that differs from that of one")
		}
		if err != nil {
			checkError(t, err)
			return
		}
		p := fs.planes(hdr.UpscaledWidth, hdr.FrameHeight)
		type samples struct {
			pix          []uint16
			stride, w, h int
		}
		planes := []samples{{p.Y, p.YStride, p.Width, p.Height}}
		if !p.Monochrome {
			cw, ch := (p.Width+1)/2, (p.Height+1)/2
			planes = append(planes, samples{p.Cb, p.CStride, cw, ch}, samples{p.Cr, p.CStride, cw, ch})
		}
		for _, pl := range planes {
			for y := range pl.h {
				for _, v := range pl.pix[y*pl.stride:][:pl.w] {
					if int(v) >= 1<<p.BitDepth {
						t.Fatalf("sample %d at %d bits", v, p.BitDepth)
					}
				}
			}
		}
	})
}

// fuzzSuperresDenom returns the SuperresDenom that superres, which is not
// 0, chooses for FuzzDecodeTiles: 9 + superres % 8.
func fuzzSuperresDenom(superres uint8) int {
	return superresDenomMin + int(superres%8)
}

// fuzzLoopFilter sets in the frame header h, of a frame with numPlanes
// planes, the loop filter that lf chooses, where loop_filter_params()
// codes one: none if lf is 0, and otherwise the levels lf & 63 and 63 -
// (lf & 63) for luma and lf >> 2 and (lf * 5) & 63 for chroma, and the
// loop_filter_sharpness lf >> 5.
func fuzzLoopFilter(h *FrameHeader, numPlanes int, lf uint8) {
	if lf == 0 || h.CodedLossless || h.AllowIntraBC {
		return
	}
	l := &h.LoopFilter
	l.Level[0], l.Level[1] = lf&63, 63-lf&63
	if numPlanes > 1 {
		l.Level[2], l.Level[3] = lf>>2, lf*5&63
	}
	l.Sharpness = lf >> 5
}

// fuzzCDEF sets in the frame header h, of a frame with numPlanes planes
// in a sequence with enable_cdef where cdef is not 0, the CDEF
// parameters that cdef chooses, where cdef_params() codes them: the
// damping 3 + (cdef & 3), cdef_bits (cdef >> 2) & 3, and for each index
// i the strengths ((cdef >> 4) + 5i) & 15 and Sec[ ((cdef >> 6) + i) & 3
// ] for luma and (cdef + 3i) & 15 and Sec[ ((cdef >> 5) + i) & 3 ] for
// chroma, Sec being the secondary strengths 0, 1, 2 and 4.
func fuzzCDEF(h *FrameHeader, numPlanes int, cdef uint8) {
	if cdef == 0 || h.CodedLossless || h.AllowIntraBC {
		return
	}
	sec := [4]uint8{0, 1, 2, 4}
	c := &h.CDEF
	c.Damping, c.Bits = 3+int(cdef&3), int(cdef>>2&3)
	for i := range uint8(1) << c.Bits {
		c.YPriStrength[i], c.YSecStrength[i] = (cdef>>4+5*i)&15, sec[(cdef>>6+i)&3]
		if numPlanes > 1 {
			c.UVPriStrength[i], c.UVSecStrength[i] = (cdef+3*i)&15, sec[(cdef>>5+i)&3]
		}
	}
}

// fuzzRestoration sets in the frame header h, of a frame with numPlanes
// planes in a sequence with enable_restoration where lr is not 0, the
// lr_params() that lr chooses, where the syntax codes them: the
// FrameRestorationType lr & 3 for luma, and (lr >> 2) & 3 and (lr >> 4)
// & 3 for chroma, and a LoopRestorationSize of RESTORATION_TILESIZE_MAX
// >> (2 - (lr >> 6) % 3) for luma and of that >> (lr >> 7) for chroma,
// where the frame has chroma planes that use loop restoration.
func fuzzRestoration(h *FrameHeader, numPlanes int, lr uint8) {
	if lr == 0 || h.AllLossless || h.AllowIntraBC {
		return
	}
	l := &h.LoopRestoration
	for p := range numPlanes {
		l.Type[p] = RestorationType(lr >> (2 * p) & 3)
	}
	l.setSizes(restorationTileSizeMax>>(2-int(lr>>6)%3), int(lr>>7))
}

// fuzzSegmentation returns a function that sets in a frame header,
// which may allow intra block copy, the segmentation and the delta q and
// delta lf parameters that the bits of seg choose: the features of
// segmentation, none or those of segmentsAll, segmentsPreSkip or
// segmentsFew, in bits 0 and 1; delta_q_present, in a frame whose
// base_q_idx is not 0, in bit 2; delta_lf_present with it, in a frame
// that does not allow intra block copy, in bit 3; delta_lf_multi in bit
// 4; delta_q_res and delta_lf_res, the same, in bits 5 and 6; and
// using_qmatrix in bit 7, with qm_y the low four bits of base_q_idx and
// qm_u and qm_v the high four.
func fuzzSegmentation(seg uint8, intrabc bool) func(*FrameHeader) {
	features := [][][3]int{nil, segmentsAll, segmentsPreSkip, segmentsFew}[seg&3]
	res := int(seg >> 5 & 3)
	return func(h *FrameHeader) {
		deltaQ := seg&4 != 0 && h.Quantization.BaseQIdx > 0
		deltaLF := deltaQ && seg&8 != 0 && !intrabc
		segmentHeader(features, deltaQ, res, deltaLF, res, deltaLF && seg&0x10 != 0)(h)
		if q := &h.Quantization; seg&0x80 != 0 {
			q.UsingQMatrix, q.QMY, q.QMU = true, q.BaseQIdx&15, q.BaseQIdx>>4
			q.QMV = q.QMU
		}
	}
}

// skipSeedChooser is randomChooser with every block skipped, without
// palettes, and split no further than 32 × 32 samples where it can be
// coded whole, so that a frame with many blocks that use intra block
// copy takes few bytes.
type skipSeedChooser struct{ randomChooser }

func (c *skipSeedChooser) partition(t *tileCoder, r, col int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	switch {
	case bSize > block32x32 && validPartition(partitionSplit, bSize, hasRows, hasCols):
		return partitionSplit, false
	case validPartition(partitionNone, bSize, hasRows, hasCols):
		return partitionNone, false
	}
	return c.randomChooser.partition(t, r, col, bSize, hasRows, hasCols)
}

func (c *skipSeedChooser) modes(t *tileCoder) {
	c.randomChooser.modes(t)
	t.b.skip = true
	t.b.paletteSizeY, t.b.paletteSizeUV = 0, 0
}

// varTxSeedChooser is skipSeedChooser with the blocks that use intra
// block copy not skipped, so that they code transform size trees, and
// with every level zero.
type varTxSeedChooser struct{ skipSeedChooser }

func (c *varTxSeedChooser) modes(t *tileCoder) {
	c.skipSeedChooser.modes(t)
	if t.b.useIntrabc {
		t.b.skip = false
		randomTxSize(c.r, t)
	}
}

func (c *varTxSeedChooser) quantize(_ *tileCoder, _, _, _ int, txSz txSize, types []txType, quant []int32) txType {
	clear(quant[:min(int(txWidth[txSz]), 32)*min(int(txHeight[txSz]), 32)])
	return types[0]
}

// FuzzInverseTransform checks that inverseTransform takes any
// coefficients at any size and type without panicking, and that it
// gives what the reference refInverseTransformOf gives in int32 and in
// int64, so that nothing overflows. Each coefficient is three bytes of
// data, a signed 24-bit value that may lie beyond the range Section
// 7.12.3 clips to; the coefficients past the end of data are zero.
func FuzzInverseTransform(f *testing.F) {
	f.Add(uint16(0), []byte{0x7f, 0xff, 0xff})
	f.Add(uint16(4), bytes.Repeat([]byte{0x40, 0x00, 0x00, 0xc0, 0x00, 0x00}, 512))
	f.Add(uint16(19*3+5), bytes.Repeat([]byte{0x01, 0x23, 0x45, 0xfe, 0xdc, 0xba}, 40))
	f.Add(uint16(19*16*2), bytes.Repeat([]byte{0x00, 0x80, 0x00}, 16))
	f.Add(uint16(19*16*3), []byte{0x00, 0x10, 0x00, 0xff, 0xf0, 0x00})
	f.Fuzz(func(t *testing.T, params uint16, data []byte) {
		txSz := txSize(params % uint16(txSizes))
		typ := txType(params / uint16(txSizes) % uint16(txTypes))
		rest := params / uint16(txSizes) / uint16(txTypes)
		bitDepth := [3]int{8, 10, 12}[rest%3]
		lossless := rest/3&1 != 0 && txSz == tx4x4
		if !validTransform(txSz, typ) {
			typ = dctDCT
		}
		_, _, n := transformDims(txSz)
		dequant := make([]int32, n)
		for i := range dequant {
			if 3*i+2 >= len(data) {
				break
			}
			v := int32(data[3*i])<<16 | int32(data[3*i+1])<<8 | int32(data[3*i+2])
			dequant[i] = v << 8 >> 8
		}
		checkNoOverflow(t, dequant, txSz, typ, bitDepth, lossless)
	})
}

// fuzzFormats are the colour configurations that FuzzFilmGrain and
// TestSynthesizeGrain synthesize grain for: 4:2:0 and monochrome, those
// of the Main profile, and 4:4:4 and 4:2:2, the last two with
// MC_IDENTITY, whose chroma the restricted range clips as luma.
var fuzzFormats = []ColorConfig{
	{SubsamplingX: true, SubsamplingY: true},
	{MonoChrome: true, SubsamplingX: true, SubsamplingY: true},
	{},
	{SubsamplingX: true},
	{MatrixCoefficients: mcIdentity},
	{SubsamplingX: true, MatrixCoefficients: mcIdentity},
}

// fuzzFilmGrain returns film_grain_params() that apply grain to a frame
// of the colour configuration c, taken from data, whose bytes past its
// end are zero: up to 14 points for luma and 10 for each chroma plane, in
// increasing order, chroma scaled from luma, the same number of points
// for both chroma planes or none in 4:2:0, and any value of the other
// syntax elements, as film_grain_params() reads them.
func fuzzFilmGrain(data []byte, c *ColorConfig) *FilmGrainParams {
	next := func() int {
		if len(data) == 0 {
			return 0
		}
		b := data[0]
		data = data[1:]
		return int(b)
	}
	// points sets up to n points, the distinct values of n bytes.
	points := func(n int, values, scalings []uint8) int {
		var set [256]bool
		for range n {
			set[next()] = true
		}
		k := 0
		for v, ok := range set {
			if ok {
				values[k], scalings[k] = uint8(v), uint8(next())
				k++
			}
		}
		return k
	}
	g := &FilmGrainParams{ApplyGrain: true, UpdateGrain: true, GrainSeed: uint16(next()<<8 | next())}
	g.NumYPoints = points(next()%(maxYPoints+1), g.PointYValue[:], g.PointYScaling[:])
	if !c.MonoChrome {
		g.ChromaScalingFromLuma = next()&1 != 0
		if !g.ChromaScalingFromLuma && (!c.SubsamplingX || !c.SubsamplingY || g.NumYPoints != 0) {
			cb, cr := next()%(maxChromaPoints+1), next()%(maxChromaPoints+1)
			if c.SubsamplingX && c.SubsamplingY && (cb == 0) != (cr == 0) {
				cb, cr = max(cb, cr), max(cb, cr)
			}
			g.NumCbPoints = points(cb, g.PointCbValue[:], g.PointCbScaling[:])
			g.NumCrPoints = points(cr, g.PointCrValue[:], g.PointCrScaling[:])
		}
	}
	g.ScalingShift, g.ARCoeffLag = 8+next()%4, next()%4
	numPosLuma, numPosChroma := g.numPos()
	if g.NumYPoints != 0 {
		for i := range numPosLuma {
			g.ARCoeffsY[i] = int8(next())
		}
	}
	for i := range numPosChroma {
		if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
			g.ARCoeffsCb[i] = int8(next())
		}
		if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
			g.ARCoeffsCr[i] = int8(next())
		}
	}
	g.ARCoeffShift, g.GrainScaleShift = 6+next()%4, next()%4
	if g.NumCbPoints != 0 {
		g.CbMult, g.CbLumaMult, g.CbOffset = uint8(next()), uint8(next()), uint16(next()<<1|next()&1)
	}
	if g.NumCrPoints != 0 {
		g.CrMult, g.CrLumaMult, g.CrOffset = uint8(next()), uint8(next()), uint16(next()<<1|next()&1)
	}
	g.OverlapFlag, g.ClipToRestrictedRange = next()&1 != 0, next()&1 != 0
	return g
}

// fuzzGrainPlanes returns planes of w × h samples in the format c, at
// bitDepth, with samples chosen at random from seed, the chroma planes
// at a stride longer than their width.
func fuzzGrainPlanes(c *ColorConfig, w, h, bitDepth int, seed uint64) *ycbcr.Planes {
	r := rand.New(rand.NewPCG(seed, 7))
	sample := func() uint16 { return uint16(r.IntN(1 << bitDepth)) }
	p := &ycbcr.Planes{
		Width: w, Height: h, BitDepth: bitDepth, Monochrome: c.MonoChrome,
		SubsamplingX: c.SubsamplingX, SubsamplingY: c.SubsamplingY,
		Y: make([]uint16, w*h), YStride: w,
	}
	for i := range p.Y {
		p.Y[i] = sample()
	}
	if !c.MonoChrome {
		cw, ch := w, h
		if c.SubsamplingX {
			cw = (w + 1) >> 1
		}
		if c.SubsamplingY {
			ch = (h + 1) >> 1
		}
		p.CStride = cw + 3
		p.Cb, p.Cr = make([]uint16, p.CStride*ch), make([]uint16, p.CStride*ch)
		for i := range p.Cb {
			p.Cb[i], p.Cr[i] = sample(), sample()
		}
	}
	return p
}

// FuzzFilmGrain checks that the film grain synthesis process adds to
// planes of w × h samples, in one of fuzzFormats and of 8, 10 or 12
// bits as format selects, what refSynthesizeGrain adds, as the
// specification writes the process, for the film grain parameters that
// fuzzFilmGrain takes from data, and leaves the planes it is given as
// they are.
func FuzzFilmGrain(f *testing.F) {
	f.Add(uint8(40), uint8(24), uint8(0), uint64(1), []byte{0x12, 0x34, 4, 0, 255, 128, 40})
	f.Add(uint8(255), uint8(70), uint8(6), uint64(2), bytes.Repeat([]byte{0x5a, 0x3c, 0x81, 0xff, 0x07}, 40))
	f.Add(uint8(33), uint8(65), uint8(13), uint64(3), bytes.Repeat([]byte{0x9e, 0x01, 0x40, 0xc3}, 30))
	f.Add(uint8(1), uint8(1), uint8(1), uint64(4), bytes.Repeat([]byte{0xff}, 100))
	f.Add(uint8(97), uint8(33), uint8(16), uint64(5), bytes.Repeat([]byte{14, 10, 10, 3, 0x20, 0xe0, 1}, 30))
	f.Fuzz(func(t *testing.T, w, h, format uint8, seed uint64, data []byte) {
		if w == 0 || h == 0 {
			return
		}
		c := fuzzFormats[int(format)%len(fuzzFormats)]
		bitDepth := []int{8, 10, 12}[int(format)/len(fuzzFormats)%3]
		g := fuzzFilmGrain(data, &c)
		checkGrain(t, g, &c, fuzzGrainPlanes(&c, int(w), int(h), bitDepth, seed))
	})
}

// checkGrain checks that synthesizeGrain adds to in what
// refSynthesizeGrain adds, for the parameters g of a frame of the colour
// configuration c, and leaves in as it is.
func checkGrain(t *testing.T, g *FilmGrainParams, c *ColorConfig, in *ycbcr.Planes) {
	t.Helper()
	before := *in
	before.Y, before.Cb, before.Cr = slices.Clone(in.Y), slices.Clone(in.Cb), slices.Clone(in.Cr)
	got := synthesizeGrain(g, c, in)
	if !reflect.DeepEqual(in, &before) {
		t.Fatal("the planes given changed")
	}
	want := refSynthesizeGrain(g, c, in)
	if !reflect.DeepEqual(got, want) {
		for y := range in.Height {
			for x := range in.Width {
				if a, b := got.Y[y*got.YStride+x], want.Y[y*want.YStride+x]; a != b {
					t.Fatalf("luma sample (%d, %d) is %d, want %d", x, y, a, b)
				}
			}
		}
		t.Fatalf("chroma differs from the specification's process")
	}
}

// FuzzDecodeTemporalUnits checks that streamDecoder returns only the
// documented errors for any temporal units, split before each temporal
// delimiter, and that every frame it outputs has the planes for its
// size, which is no larger than the limit it decodes up to, set low so
// that no frame allocates much. The seeds are the streams of
// streamCases and interStream.
func FuzzDecodeTemporalUnits(f *testing.F) {
	for _, c := range streamCases(f) {
		f.Add(bytes.Join(c.data(f), nil))
	}
	_, units, _ := interStream(f)
	f.Add(bytes.Join(units, nil))
	const samples = 1 << 16
	f.Fuzz(func(t *testing.T, data []byte) {
		d := streamDecoder{samples: samples}
		for len(data) > 0 {
			// The unit ends before the next temporal delimiter, or with
			// the data where an OBU does not fit in it.
			n := 0
			for n < len(data) {
				o, m, err := ReadOBU(data[n:])
				if err != nil {
					n = len(data)
				} else if n > 0 && o.Header.Type == OBUTemporalDelimiter {
					break
				} else {
					n += m
				}
			}
			out, err := d.decodeTemporalUnit(data[:n])
			if err != nil {
				checkError(t, err)
				return
			}
			data = data[n:]
			for _, p := range out {
				if p.Width < 1 || p.Height < 1 || p.Width*p.Height > samples || !planeHolds(p.Y, p.YStride, p.Width, p.Height) ||
					!p.Monochrome && (!planeHolds(p.Cb, p.CStride, (p.Width+1)>>1, (p.Height+1)>>1) || !planeHolds(p.Cr, p.CStride, (p.Width+1)>>1, (p.Height+1)>>1)) {
					t.Fatalf("frame of %d × %d samples output in planes of %d, %d and %d", p.Width, p.Height, len(p.Y), len(p.Cb), len(p.Cr))
				}
			}
		}
	})
}

// planeHolds reports whether a plane of pix with rows of stride holds
// width × height samples.
func planeHolds(pix []uint16, stride, width, height int) bool {
	return stride >= width && len(pix) >= (height-1)*stride+width
}
