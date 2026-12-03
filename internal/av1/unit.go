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

import "bytes"

// TemporalUnit is the frames that a temporal unit codes (Section 7.5),
// with the sequence header they are coded for.
type TemporalUnit struct {
	Sequence *SequenceHeader
	Frames   []Frame
}

// Frame is a frame header and, unless it shows an existing frame, the
// tiles of the frame, from the tile groups or the frame OBU that follow
// it.
type Frame struct {
	OBUHeader OBUHeader // Of the frame header or frame OBU.
	Header    *FrameHeader
	// Tiles has TileInfo.NumTiles() entries in tile order, and none
	// with ShowExistingFrame.
	Tiles []Tile
}

// Tile is the coded data of one tile, which init_symbol() reads (Section
// 5.11.1).
type Tile struct {
	Row, Col int // tileRow and tileCol.
	Data     []byte
}

// ParseTemporalUnit splits the OBUs of a temporal unit into its frames.
// seq is the sequence header in force from an earlier temporal unit, or
// nil; an AV1 image item carries its own (AVIF, Section 2.1).
//
// It follows the syntax of open_bitstream_unit() at operating point 0,
// the first in order of preference (Section 6.4.1): it drops the OBUs
// outside that operating point, and ignores metadata, padding, reserved
// OBUs and redundant frame headers, which the decoding process does not
// need. A temporal delimiter may only come first. A sequence header
// that differs from the one in force only in operating_parameters_info(),
// as Section 7.5 allows within a coded video sequence, is ignored once a
// frame has started. A frame header before a sequence header, a
// sequence header that changes otherwise once a frame has started, a
// frame whose tile groups are missing or out of order, and the other
// conditions that the syntax and Section 6 make malformed return a
// FormatError; a tile list OBU, for large scale tile decoding, returns
// an UnsupportedError, as do the frames that ParseFrameHeader does not
// support. OBUs that do not fit in data return io.ErrUnexpectedEOF.
//
// The tiles alias data.
func ParseTemporalUnit(data []byte, seq *SequenceHeader) (*TemporalUnit, error) {
	return parseTemporalUnit(data, seq, nil, false)
}

// parseTemporalUnit is ParseTemporalUnit, which parses the frame headers
// with the state of the reference frames refs, if it is not nil, and
// saves each frame into it as the reference frame update process does
// once the frame is decoded, so that the next header reads it. With
// firstOnly, it stops once it has read the first frame and all its
// tiles, and reads none of the OBUs after them.
func parseTemporalUnit(data []byte, seq *SequenceHeader, refs *refState, firstOnly bool) (*TemporalUnit, error) {
	tu := &TemporalUnit{Sequence: seq}
	var (
		seqPayload []byte // Of the sequence header read in data, if any.
		frame      *Frame // The frame whose tile groups are being read.
	)
	for first := true; len(data) > 0; first = false {
		if firstOnly && len(tu.Frames) > 0 && frame == nil {
			break
		}
		o, n, err := ReadOBU(data)
		if err != nil {
			return nil, err
		}
		data = data[n:]
		if tu.Sequence != nil && !inOperatingPoint(o.Header, tu.Sequence.OperatingPoints[0].IDC) {
			continue
		}
		switch o.Header.Type {
		case OBUTemporalDelimiter:
			if !first {
				return nil, FormatError("temporal delimiter inside a temporal unit")
			}
		case OBUSequenceHeader:
			if seqPayload != nil && bytes.Equal(seqPayload, o.Payload) {
				continue
			}
			s, err := ParseSequenceHeader(o.Payload)
			if err != nil {
				return nil, err
			}
			if frame != nil || len(tu.Frames) > 0 {
				if !sameSequence(s, tu.Sequence) {
					return nil, FormatError("sequence header changed within a temporal unit")
				}
				continue
			}
			tu.Sequence, seqPayload = s, o.Payload
		case OBUFrameHeader, OBUFrame:
			if frame != nil {
				return nil, FormatError("frame header before the tiles of the previous frame")
			}
			if tu.Sequence == nil {
				return nil, FormatError("frame header before a sequence header")
			}
			r := &bitReader{data: o.Payload}
			fh, err := parseUncompressedHeader(r, tu.Sequence, o.Header, refs)
			if err != nil {
				return nil, err
			}
			if refs != nil {
				refs.save(tu.Sequence, fh)
			}
			tu.Frames = append(tu.Frames, Frame{OBUHeader: o.Header, Header: fh})
			f := &tu.Frames[len(tu.Frames)-1]
			if o.Header.Type == OBUFrameHeader {
				if !r.trailingBits() {
					return nil, FormatError("invalid trailing bits after frame header")
				}
				if !fh.ShowExistingFrame {
					frame = f
				}
				continue
			}
			if fh.ShowExistingFrame {
				return nil, FormatError("frame OBU with show_existing_frame")
			}
			if !r.byteAlignment() {
				return nil, FormatError("nonzero byte alignment bits after frame header")
			}
			if err := f.readTileGroup(o.Payload[r.pos>>3:], true); err != nil {
				return nil, err
			}
		case OBURedundantFrameHeader:
			if frame == nil {
				return nil, FormatError("redundant frame header without a frame header")
			}
		case OBUTileGroup:
			if frame == nil {
				return nil, FormatError("tile group without a frame header")
			}
			if err := frame.readTileGroup(o.Payload, false); err != nil {
				return nil, err
			}
			if len(frame.Tiles) == frame.Header.TileInfo.NumTiles() {
				frame = nil
			}
		case OBUTileList:
			return nil, UnsupportedError("large scale tile decoding")
		}
	}
	if frame != nil {
		return nil, FormatError("frame without all its tiles")
	}
	return tu, nil
}

// readTileGroup reads tile_group_obu() (Section 5.11.1) from data and
// appends its tiles to f. In a frame OBU, the tile group must hold every
// tile.
func (f *Frame) readTileGroup(data []byte, inFrameOBU bool) error {
	t := &f.Header.TileInfo
	numTiles := t.NumTiles()
	r := &bitReader{data: data}
	tgStart, tgEnd := 0, numTiles-1
	if numTiles > 1 && r.flag() { // tile_start_and_end_present_flag
		if inFrameOBU {
			return FormatError("tile_start_and_end_present_flag in a frame OBU")
		}
		tileBits := t.TileColsLog2 + t.TileRowsLog2
		tgStart = int(r.f(tileBits))
		tgEnd = int(r.f(tileBits))
	}
	if !r.byteAlignment() || r.overrun {
		return FormatError("invalid tile group header")
	}
	// Section 6.10.1 requires the tile groups to come in order and to end
	// with the last tile.
	if tgStart != len(f.Tiles) || tgEnd < tgStart || tgEnd >= numTiles {
		return FormatError("tile group out of order")
	}
	data = data[r.pos>>3:]
	for tileNum := tgStart; tileNum <= tgEnd; tileNum++ {
		size := len(data)
		if tileNum != tgEnd {
			n := t.TileSizeBytes
			if len(data) < n {
				return FormatError("tile size past the end of the tile group")
			}
			r := &bitReader{data: data[:n]}
			data = data[n:]
			// Compared before it becomes an int, which on a 32-bit
			// platform cannot hold every tile_size_minus_1 + 1.
			size64 := uint64(r.le(n)) + 1
			if size64 > uint64(len(data)) {
				return FormatError("tile larger than its tile group")
			}
			size = int(size64)
		} else if size == 0 {
			// exit_symbol() requires SymbolMaxBits to stay at least -14,
			// which needs a byte (Section 8.2.4).
			return FormatError("empty tile")
		}
		f.Tiles = append(f.Tiles, Tile{Row: tileNum / t.TileCols, Col: tileNum % t.TileCols, Data: data[:size:size]})
		data = data[size:]
	}
	return nil
}

// AppendTileGroup appends tile_group_obu() (Section 5.11.1) for the
// tiles of the frame f from tgStart on, whose data are tiles, each
// ending with the padding of exit_symbol(). In a frame OBU, where
// tile_start_and_end_present_flag must be 0, the tile group must hold
// every tile; otherwise the flag is set only when it does not.
//
// It returns a FormatError, and dst unchanged, for tiles outside the
// frame, an empty tile, or a tile other than the last that is too large
// for the TileSizeBytes of f.
func AppendTileGroup(dst []byte, f *FrameHeader, tgStart int, tiles [][]byte, inFrameOBU bool) ([]byte, error) {
	t := &f.TileInfo
	numTiles := t.NumTiles()
	tgEnd := tgStart + len(tiles) - 1
	whole := tgStart == 0 && tgEnd == numTiles-1
	if len(tiles) == 0 || tgStart < 0 || tgEnd >= numTiles || inFrameOBU && !whole {
		return dst, FormatError("tile group to write: tiles outside the frame")
	}
	for i, tile := range tiles {
		if len(tile) == 0 || i < len(tiles)-1 && uint64(len(tile)-1) >= 1<<(8*t.TileSizeBytes) {
			return dst, FormatError("tile group to write: tile size")
		}
	}
	w := &bitWriter{buf: dst, nbits: len(dst) * 8}
	if numTiles > 1 {
		w.flag(!whole)
		if !whole {
			tileBits := t.TileColsLog2 + t.TileRowsLog2
			w.f(tileBits, uint32(tgStart))
			w.f(tileBits, uint32(tgEnd))
		}
	}
	w.byteAlignment()
	for i, tile := range tiles {
		if i < len(tiles)-1 {
			w.le(t.TileSizeBytes, uint32(len(tile)-1))
		}
		w.buf = append(w.buf, tile...)
		w.nbits = len(w.buf) * 8
	}
	return w.buf, nil
}
