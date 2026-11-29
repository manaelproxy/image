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

// Package av1 implements the bitstream primitives of the AV1 Bitstream
// & Decoding Process Specification that an AV1 still-image decoder and
// encoder share: the bit-level descriptors, the OBU framing, the
// sequence header, the frame header of an intra frame, the tile groups,
// and the symbol decoder and encoder with the adaptation of their CDFs.
//
// The package is internal: the AVIF decoder and encoder build on it, and
// nothing here is part of the module's public API. It exports the
// headers and the OBU framing, which the container code also needs, and
// keeps the symbol coder, which only the tile syntax uses, unexported.
//
// # Bitstream
//
// The descriptors of Section 4.10 that appear directly in the bitstream
// are read and written most significant bit first (Section 8.1).
// ReadOBU and AppendOBU read and write open_bitstream_unit() (Section
// 5.3), and ParseTemporalUnit splits the OBUs of a temporal unit into
// frames and their tiles, at the first operating point, as an AV1 image
// item holds them (AVIF, Section 2.1).
//
// ParseSequenceHeader reads sequence_header_obu() (Section 5.5), and
// ParseFrameHeader reads frame_header_obu() (Section 5.9) for a key
// frame, an intra-only frame or show_existing_frame. Each checks the
// requirements of bitstream conformance of Section 6 that the header can
// be checked against on its own, and the trailing bits of Section 5.3.4.
// The requirements that involve the reference frames, such as RefValid
// and the frame ids, are left to the decoding process that holds them.
// An inter or switch frame needs that state to be parsed, and returns an
// UnsupportedError, as does a frame that applies film grain; their
// syntax is left to the decoders of those tools.
//
// AppendSequenceHeader and AppendFrameHeader write the same headers, and
// check what they write by reading it back, so that only a header that
// the parser returns can be written; where the syntax allows several
// codings of a header, they write the shortest. AppendTileGroup writes
// tile_group_obu() around the data of the tiles. An encoder needs no
// more: a still image is one shown key frame, which a reduced still
// picture header allows.
//
// # Symbol coding
//
// symbolDecoder is the symbol decoder of Section 8.2: init_symbol(),
// read_symbol() with the CDF adaptation of Section 8.2.6, read_bool(),
// read_literal(), NS(n) and exit_symbol(), over the data of one tile. It
// follows the specification's arithmetic: SymbolValue and SymbolRange,
// with the bits read 15 at the start and then as renormalization needs
// them, and zeros once SymbolMaxBits runs out.
//
// The specification defines no encoder. symbolEncoder is derived from
// the decoding process: it narrows the same intervals, computed with the
// same expression, keeps their lower end with the carries that adding to
// it causes, and ends a tile with the padding that exit_symbol() checks.
// Its output is verified by decoding it.
//
// The default CDFs of Section 9.4 and the syntax that uses them are
// left to the decoder and the encoder, as are the saved CDFs of
// exit_symbol() and frame_end_update_cdf().
//
// # Untrusted input
//
// The parsers take untrusted input. Malformed input returns a
// FormatError, a feature outside the package's scope an UnsupportedError,
// and an OBU that does not fit in its data io.ErrUnexpectedEOF; none may
// panic or loop. Every count the headers code is bounded by the
// specification, at most 32 operating points and 64 tile columns and
// rows, and the tiles alias the input rather than being copied. Inside
// an OBU, whose size is known, a header that needs more bits than the
// OBU holds is malformed rather than truncated.
//
// The symbol decoder never reads past the data it is given, which a tile
// size has bounded, and pads with zeros as the specification does, so a
// tile cut short decodes to something; exit reports it.
package av1
