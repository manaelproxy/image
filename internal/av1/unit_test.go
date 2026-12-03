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
	"io"
	"reflect"
	"testing"
)

// unitBuilder assembles a temporal unit OBU by OBU for the tests.
type unitBuilder struct {
	t    testing.TB
	data []byte
}

func (b *unitBuilder) obu(h OBUHeader, payload []byte) *unitBuilder {
	b.data = AppendOBU(b.data, h, payload)
	return b
}

func (b *unitBuilder) seq(s *SequenceHeader) *unitBuilder {
	payload, err := AppendSequenceHeader(nil, s)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.obu(OBUHeader{Type: OBUSequenceHeader}, payload)
}

func (b *unitBuilder) frameHeader(seq *SequenceHeader, h OBUHeader, f *FrameHeader) *unitBuilder {
	h.Type = OBUFrameHeader
	payload, err := AppendFrameHeader(nil, seq, h, f, true)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.obu(h, payload)
}

func (b *unitBuilder) tileGroup(h OBUHeader, f *FrameHeader, start int, tiles [][]byte) *unitBuilder {
	h.Type = OBUTileGroup
	payload, err := AppendTileGroup(nil, f, start, tiles, false)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.obu(h, payload)
}

func (b *unitBuilder) frame(seq *SequenceHeader, h OBUHeader, f *FrameHeader, tiles [][]byte) *unitBuilder {
	h.Type = OBUFrame
	payload, err := AppendFrameHeader(nil, seq, h, f, false)
	if err != nil {
		b.t.Fatal(err)
	}
	if payload, err = AppendTileGroup(payload, f, 0, tiles, true); err != nil {
		b.t.Fatal(err)
	}
	return b.obu(h, payload)
}

// interFrame appends a frame OBU of the inter frame f of seq, written
// against the reference frames refs without checks, with tiles.
func (b *unitBuilder) interFrame(seq *SequenceHeader, f *FrameHeader, tiles [][]byte, refs *refState) *unitBuilder {
	h := OBUHeader{Type: OBUFrame}
	var w bitWriter
	f.write(&w, seq, h, refs)
	w.byteAlignment()
	payload, err := AppendTileGroup(w.buf, f, 0, tiles, true)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.obu(h, payload)
}

// tiledFrame returns a key frame of seq, which is at least 256 × 128,
// with 4 × 2 uniform tiles.
func tiledFrame(seq *SequenceHeader) *FrameHeader {
	f := keyFrame(seq, 80)
	f.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 2, TileRowsLog2: 1, ContextUpdateTileID: 6, TileSizeBytes: 2}
	derive(seq, f)
	return f
}

// testTiles returns n tiles of distinct sizes and contents.
func testTiles(n int) [][]byte {
	tiles := make([][]byte, n)
	for i := range tiles {
		tiles[i] = bytes.Repeat([]byte{byte(0x10 + i)}, 1+i*37)
	}
	return tiles
}

func checkTiles(t *testing.T, fr *Frame, want [][]byte) {
	t.Helper()
	if len(fr.Tiles) != len(want) {
		t.Fatalf("%d tiles, want %d", len(fr.Tiles), len(want))
	}
	cols := fr.Header.TileInfo.TileCols
	for i, tile := range fr.Tiles {
		if tile.Row != i/cols || tile.Col != i%cols || !bytes.Equal(tile.Data, want[i]) {
			t.Fatalf("tile %d at %d, %d with % x, want % x", i, tile.Row, tile.Col, tile.Data, want[i])
		}
	}
}

func TestParseTemporalUnit(t *testing.T) {
	seq := reducedSequence(1000, 600)
	full := fullSequence()
	f := tiledFrame(seq)
	tiles := testTiles(8)

	t.Run("tile groups", func(t *testing.T) {
		b := &unitBuilder{t: t}
		b.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil).seq(seq).
			obu(OBUHeader{Type: OBUMetadata}, []byte{0x01, 0x02, 0x80}).
			frameHeader(seq, OBUHeader{}, f).
			obu(OBUHeader{Type: OBURedundantFrameHeader}, []byte{0xff}).
			tileGroup(OBUHeader{}, f, 0, tiles[:3]).
			obu(OBUHeader{Type: OBUPadding}, []byte{0xaa, 0x80}).
			obu(OBUHeader{Type: 12}, []byte{0x80}).
			tileGroup(OBUHeader{}, f, 3, tiles[3:4]).
			tileGroup(OBUHeader{}, f, 4, tiles[4:])
		tu, err := ParseTemporalUnit(b.data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(tu.Frames) != 1 || tu.Sequence.MaxFrameWidth != 1000 {
			t.Fatalf("%d frames", len(tu.Frames))
		}
		checkTiles(t, &tu.Frames[0], tiles)
	})

	t.Run("frame OBU", func(t *testing.T) {
		b := &unitBuilder{t: t}
		b.seq(seq).frame(seq, OBUHeader{}, f, tiles)
		tu, err := ParseTemporalUnit(b.data, nil)
		if err != nil {
			t.Fatal(err)
		}
		checkTiles(t, &tu.Frames[0], tiles)
	})

	t.Run("one tile", func(t *testing.T) {
		g := keyFrame(seq, 80)
		derive(seq, g)
		b := &unitBuilder{t: t}
		b.seq(seq).seq(seq).frame(seq, OBUHeader{}, g, tiles[7:])
		tu, err := ParseTemporalUnit(b.data, nil)
		if err != nil {
			t.Fatal(err)
		}
		checkTiles(t, &tu.Frames[0], tiles[7:])
	})

	t.Run("sequence header of an earlier temporal unit", func(t *testing.T) {
		b := &unitBuilder{t: t}
		b.frame(seq, OBUHeader{}, f, tiles)
		tu, err := ParseTemporalUnit(b.data, seq)
		if err != nil {
			t.Fatal(err)
		}
		if tu.Sequence != seq {
			t.Fatal("sequence header not kept")
		}
		checkTiles(t, &tu.Frames[0], tiles)
	})

	// Section 7.5 lets operating_parameters_info() change between the
	// copies of the sequence header in a coded video sequence.
	t.Run("sequence header with other operating parameters", func(t *testing.T) {
		g := keyFrame(full, 80)
		g.AllowScreenContentTools = true
		derive(full, g)
		changed := fullSequence()
		changed.OperatingPoints[0].Parameters.DecoderBufferDelay++
		b := &unitBuilder{t: t}
		b.seq(full).frame(full, OBUHeader{}, g, tiles[:1]).seq(changed)
		tu, err := ParseTemporalUnit(b.data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(tu.Frames) != 1 || !reflect.DeepEqual(tu.Sequence, full) {
			t.Fatalf("sequence header %+v, frames %+v", tu.Sequence, tu.Frames)
		}
	})

	t.Run("hidden key frame shown", func(t *testing.T) {
		g := keyFrame(full, 80)
		g.ShowFrame, g.ShowableFrame, g.RefreshFrameFlags, g.AllowScreenContentTools = false, true, 0x04, true
		g.RefOrderHintPresent = true
		derive(full, g)
		var w bitWriter
		w.flag(true) // show_existing_frame
		w.f(3, 2)
		w.f(16, 0) // display_frame_id
		w.trailingBits()
		h := OBUHeader{HasExtension: true}
		b := &unitBuilder{t: t}
		b.seq(full).frame(full, h, g, tiles[:1]).obu(OBUHeader{Type: OBUFrameHeader, HasExtension: true}, w.buf)
		tu, err := ParseTemporalUnit(b.data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(tu.Frames) != 2 || tu.Frames[0].Header.ShowFrame || !tu.Frames[1].Header.ShowExistingFrame ||
			tu.Frames[1].Header.FrameToShowMapIdx != 2 || tu.Frames[1].Tiles != nil {
			t.Fatalf("frames %+v", tu.Frames)
		}
	})

	t.Run("layers outside the operating point", func(t *testing.T) {
		// The first operating point of fullSequence decodes temporal
		// layers 0 and 1 of spatial layer 0.
		g := keyFrame(full, 80)
		g.AllowScreenContentTools = true
		derive(full, g)
		b := &unitBuilder{t: t}
		b.seq(full).
			obu(OBUHeader{Type: OBUFrame, HasExtension: true, TemporalID: 2}, []byte{0xff, 0xff}).
			obu(OBUHeader{Type: OBUFrame, HasExtension: true, SpatialID: 1}, []byte{0xff}).
			frame(full, OBUHeader{HasExtension: true, TemporalID: 1}, g, tiles[:1])
		tu, err := ParseTemporalUnit(b.data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(tu.Frames) != 1 || tu.Frames[0].OBUHeader.TemporalID != 1 {
			t.Fatalf("frames %+v", tu.Frames)
		}
	})

	t.Run("empty", func(t *testing.T) {
		tu, err := ParseTemporalUnit(nil, nil)
		if err != nil || len(tu.Frames) != 0 || tu.Sequence != nil {
			t.Fatalf("%+v, %v", tu, err)
		}
	})
}

func TestParseTemporalUnitErrors(t *testing.T) {
	seq := reducedSequence(1000, 600)
	other := reducedSequence(1000, 601)
	f := tiledFrame(seq)
	tiles := testTiles(8)
	frameOBU := func(b *unitBuilder) *unitBuilder { return b.frame(seq, OBUHeader{}, f, tiles) }
	// tileGroupOBU writes a tile group header by hand.
	tileGroupOBU := func(b *unitBuilder, present bool, start, end uint32, rest []byte) *unitBuilder {
		var w bitWriter
		w.flag(present)
		if present {
			w.f(3, start)
			w.f(3, end)
		}
		w.byteAlignment()
		return b.obu(OBUHeader{Type: OBUTileGroup}, append(w.buf, rest...))
	}
	for _, c := range []struct {
		name  string
		build func(b *unitBuilder)
		err   error
	}{
		{"temporal delimiter inside", func(b *unitBuilder) {
			b.seq(seq).obu(OBUHeader{Type: OBUTemporalDelimiter}, nil)
		}, FormatError("")},
		{"frame before the sequence header", func(b *unitBuilder) { frameOBU(b) }, FormatError("")},
		{"sequence header changed", func(b *unitBuilder) { frameOBU(b.seq(seq)).seq(other) }, FormatError("")},
		{"sequence header with other operating points", func(b *unitBuilder) {
			s := reducedSequence(1000, 600)
			s.OperatingPoints[0].SeqLevelIdx++
			frameOBU(b.seq(seq)).seq(s)
		}, FormatError("")},
		{"sequence header changed before the tiles", func(b *unitBuilder) {
			b.seq(seq).frameHeader(seq, OBUHeader{}, f).seq(other)
		}, FormatError("")},
		{"invalid sequence header", func(b *unitBuilder) { b.obu(OBUHeader{Type: OBUSequenceHeader}, []byte{0xe0}) }, UnsupportedError("")},
		{"tile group without a frame header", func(b *unitBuilder) {
			b.seq(seq).tileGroup(OBUHeader{}, f, 0, tiles)
		}, FormatError("")},
		{"redundant frame header without a frame header", func(b *unitBuilder) {
			b.seq(seq).obu(OBUHeader{Type: OBURedundantFrameHeader}, nil)
		}, FormatError("")},
		{"frame header before the tiles of the last", func(b *unitBuilder) {
			b.seq(seq).frameHeader(seq, OBUHeader{}, f).frameHeader(seq, OBUHeader{}, f)
		}, FormatError("")},
		{"missing tiles", func(b *unitBuilder) {
			b.seq(seq).frameHeader(seq, OBUHeader{}, f).tileGroup(OBUHeader{}, f, 0, tiles[:7])
		}, FormatError("")},
		{"tile groups out of order", func(b *unitBuilder) {
			b.seq(seq).frameHeader(seq, OBUHeader{}, f).tileGroup(OBUHeader{}, f, 4, tiles[4:])
		}, FormatError("")},
		{"tile group ending before it starts", func(b *unitBuilder) {
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, f), true, 0, 0, []byte{0x80})
			tileGroupOBU(b, true, 1, 0, []byte{0x80})
		}, FormatError("")},
		{"tile group past the last tile", func(b *unitBuilder) {
			// Six tiles, whose indices take three bits.
			g := keyFrame(seq, 80)
			g.TileInfo = TileInfo{TileColsLog2: 2, TileRowsLog2: 1, TileCols: 3, TileRows: 2,
				MiColStarts: []int{0, 16, 32, 250}, MiRowStarts: []int{0, 16, 150}, TileSizeBytes: 1}
			derive(seq, g)
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, g), true, 0, 6, []byte{0x80})
		}, FormatError("")},
		{"tile size past the tile group", func(b *unitBuilder) {
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, f), false, 0, 0, []byte{0x10, 0x00, 0x01})
		}, FormatError("")},
		{"tile size of 2^31", func(b *unitBuilder) {
			// tile_size_minus_1 of 0x80000000, which an int of 32 bits
			// cannot hold once one is added.
			g := keyFrame(seq, 80)
			g.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 1, TileSizeBytes: 4}
			derive(seq, g)
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, g), false, 0, 0, []byte{0x00, 0x00, 0x00, 0x80, 0x80})
		}, FormatError("")},
		{"tile size of 2^32", func(b *unitBuilder) {
			g := keyFrame(seq, 80)
			g.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 1, TileSizeBytes: 4}
			derive(seq, g)
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, g), false, 0, 0, []byte{0xff, 0xff, 0xff, 0xff, 0x80})
		}, FormatError("")},
		{"tile size cut short", func(b *unitBuilder) {
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, f), false, 0, 0, []byte{0x10})
		}, FormatError("")},
		{"empty last tile", func(b *unitBuilder) {
			tileGroupOBU(b.seq(seq).frameHeader(seq, OBUHeader{}, f), true, 0, 1, []byte{0x00, 0x00, 0x80})
		}, FormatError("")},
		{"tile start in a frame OBU", func(b *unitBuilder) {
			payload, err := AppendFrameHeader(nil, seq, OBUHeader{Type: OBUFrame}, f, false)
			if err != nil {
				b.t.Fatal(err)
			}
			b.seq(seq).obu(OBUHeader{Type: OBUFrame}, append(payload, 0x80, 0x80))
		}, FormatError("")},
		{"frame OBU with show_existing_frame", func(b *unitBuilder) {
			full := fullSequence()
			b.seq(full).obu(OBUHeader{Type: OBUFrame}, []byte{0x80, 0x00, 0x00, 0x80})
		}, FormatError("")},
		{"alignment bits in a frame OBU", func(b *unitBuilder) {
			g := keyFrame(seq, 80)
			derive(seq, g)
			var w bitWriter
			g.write(&w, seq, OBUHeader{Type: OBUFrame}, nil)
			if w.nbits%8 == 0 {
				b.t.Fatal("the test needs a header that does not end on a byte boundary")
			}
			w.trailingBits()
			b.seq(seq).obu(OBUHeader{Type: OBUFrame}, append(w.buf, 0x80))
		}, FormatError("")},
		{"frame header without trailing bits", func(b *unitBuilder) {
			payload, err := AppendFrameHeader(nil, seq, OBUHeader{Type: OBUFrameHeader}, f, false)
			if err != nil {
				b.t.Fatal(err)
			}
			b.seq(seq).obu(OBUHeader{Type: OBUFrameHeader}, payload)
		}, FormatError("")},
		{"inter frame", func(b *unitBuilder) {
			b.seq(fullSequence()).obu(OBUHeader{Type: OBUFrameHeader}, []byte{0x20, 0, 0, 0, 0, 0, 0x80})
		}, UnsupportedError("")},
		{"tile list", func(b *unitBuilder) { b.seq(seq).obu(OBUHeader{Type: OBUTileList}, nil) }, UnsupportedError("")},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := &unitBuilder{t: t}
			c.build(b)
			if _, err := ParseTemporalUnit(b.data, nil); !sameError(err, c.err) {
				t.Fatalf("error %v, want %T", err, c.err)
			}
		})
	}

	b := &unitBuilder{t: t}
	b.seq(seq)
	seqEnd := len(b.data)
	frameOBU(b)
	for n := 1; n < len(b.data); n++ {
		if n == seqEnd {
			continue // A sequence header alone is a temporal unit.
		}
		if _, err := ParseTemporalUnit(b.data[:n], nil); err == nil {
			t.Fatalf("temporal unit cut to %d of %d bytes parsed", n, len(b.data))
		} else if err != io.ErrUnexpectedEOF && !sameError(err, FormatError("")) {
			t.Fatalf("temporal unit cut to %d bytes: %v", n, err)
		}
	}
}

func TestAppendTileGroupErrors(t *testing.T) {
	seq := reducedSequence(1000, 600)
	f := tiledFrame(seq)
	small := keyFrame(seq, 80)
	small.TileInfo = TileInfo{UniformSpacing: true, TileColsLog2: 1, TileSizeBytes: 1}
	derive(seq, small)
	for _, c := range []struct {
		name    string
		f       *FrameHeader
		start   int
		tiles   [][]byte
		inFrame bool
	}{
		{"no tiles", f, 0, nil, false},
		{"past the last tile", f, 4, testTiles(5), false},
		{"negative start", f, -1, testTiles(2), false},
		{"part of the frame in a frame OBU", f, 0, testTiles(7), true},
		{"empty tile", f, 0, [][]byte{{1}, {}}, false},
		{"tile too large for its size field", small, 0, [][]byte{make([]byte, 257), {1}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dst := []byte{7}
			got, err := AppendTileGroup(dst, c.f, c.start, c.tiles, c.inFrame)
			if !sameError(err, FormatError("")) || !bytes.Equal(got, dst) {
				t.Fatalf("AppendTileGroup = % x, %v", got, err)
			}
		})
	}
	if _, err := AppendTileGroup(nil, small, 0, [][]byte{make([]byte, 256), make([]byte, 1000)}, true); err != nil {
		t.Fatalf("largest tile for one size byte: %v", err)
	}
}
