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

package jxl

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand/v2"
	"testing"
)

// TestICCRoundTrip writes profiles of various sizes in the headers with
// the test encoder, including headers whose platform the prediction
// completes, and reads them back.
func TestICCRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	random := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
		return b
	}
	profiles := [][]byte{{}, random(5), random(41), random(128), random(129), random(3000)}
	for _, platform := range []string{"APPL", "MSFT", "SGI ", "SUNW", "AXXX", "SGXX"} {
		p := random(300)
		copy(p[40:], platform)
		profiles = append(profiles, p)
	}
	for _, p := range profiles {
		h := gray()
		h.Metadata.Color = ColorEncoding{WantICC: true, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative}
		h.ICC = p
		got, err := ParseHeaders(encodeHeaders(h), 5)
		if err != nil {
			t.Fatalf("profile of %d bytes: %v", len(p), err)
		}
		if !bytes.Equal(got.ICC, p) || got.ICC == nil {
			t.Fatalf("profile of %d bytes read back as %d bytes", len(p), len(got.ICC))
		}
	}
}

// iccHeader is a header of 128 bytes and the stream bytes that code it,
// for a profile of size bytes.
func iccHeader(size int) (header, residuals []byte) {
	header = make([]byte, iccHeaderSize)
	for i := range header {
		header[i] = byte(i * 7)
	}
	pred := iccHeaderPrediction
	binary.BigEndian.PutUint32(pred[:], uint32(size))
	for i := range header {
		predictICCHeader(&pred, header[:i])
		residuals = append(residuals, header[i]-pred[i])
	}
	return header, residuals
}

// TestUnpredictICC builds streams with each kind of command from the
// coding that UnpredictICC in libjxl's lib/jxl/icc_codec.cc reads, and
// checks the profiles they make.
func TestUnpredictICC(t *testing.T) {
	be32 := func(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

	// The tag table: three TRC tags sharing 14 bytes from the offset
	// predicted for the first tag, which takes 12 bytes for each tag after
	// the header and leaves out the 4 of their count, three XYZ tags of 20
	// bytes each from an offset given, and a tag from the data with the
	// offset and the size of the tag before.
	const tableEnd = iccHeaderSize + 7*12
	table := cat(be32(7),
		[]byte("rTRC"), be32(tableEnd), be32(14), []byte("gTRC"), be32(tableEnd), be32(14), []byte("bTRC"), be32(tableEnd), be32(14),
		[]byte("rXYZ"), be32(300), be32(20), []byte("gXYZ"), be32(320), be32(20), []byte("bXYZ"), be32(340), be32(20),
		[]byte("abcd"), be32(320), be32(20))
	// The rest: a curv type, an XYZ type with its 12 bytes, bytes
	// interleaved in pairs, bytes inserted as they are and a prediction of two 16-bit values,
	// linear from the two before: 0x0300 from 0x0100 and 0x0200, and then
	// 0x0400 from 0x0200 and 0x0300, to which the data adds 1.
	rest := cat([]byte("curv\x00\x00\x00\x00"), []byte("XYZ \x00\x00\x00\x00"), []byte("0123456789ab"),
		[]byte("AaBbCcDd"), []byte{1, 0, 2, 0}, []byte{3, 0, 4, 1})
	size := iccHeaderSize + len(table) + len(rest)
	header, residuals := iccHeader(size)
	want := cat(header, table, rest)

	cmds := cat([]byte{8, iccTagTRC | iccFlagSize, 14, iccTagXYZ | iccFlagOffset}, binary.AppendUvarint(nil, 300),
		[]byte{iccTagUnknown | iccFlagOffset, 0xc0, 2, 0},
		[]byte{iccTypeFirst + 5, iccXYZ, iccShuffle2, 8, iccInsert, 4, iccPredict, 1 | 1<<2, 4})
	data := cat(residuals, []byte("abcd"), []byte("0123456789ab"), []byte("ABCDabcd"), []byte{1, 0, 2, 0}, []byte{0, 0, 0, 1})
	enc := cat(binary.AppendUvarint(nil, uint64(size)), binary.AppendUvarint(nil, uint64(len(cmds))), cmds, data)
	got, err := unpredictICC(enc)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %q, %v\nwant %q", got, err, want)
	}

	// A profile of at most 128 bytes is all header, and has no commands.
	short, residuals := iccHeader(50)
	got, err = unpredictICC(cat([]byte{50, 0}, residuals[:50]))
	if err != nil || !bytes.Equal(got, short[:50]) {
		t.Errorf("profile of 50 bytes: %q, %v", got, err)
	}

	full, residuals := iccHeader(140)
	for _, c := range []struct {
		name string
		enc  []byte
	}{
		{"data left", cat([]byte{50, 0}, residuals[:51])},
		{"commands left", cat([]byte{50, 1, 0}, residuals[:50])},
		{"header past the stream", cat([]byte{140, 1}, []byte{0}, residuals[:100])},
		{"without commands", cat([]byte{140, 0}, residuals)},
		{"commands past the stream", []byte{140, 100, 0}},
		{"size of 11 bytes", []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0, 0}},
		{"size of 33 bits", []byte{0x80, 0x80, 0x80, 0x80, 0x20, 0}},
		{"unknown command", cat([]byte{140, 2, 0, 9}, residuals)},
		{"unknown tag", cat([]byte{140, 2, 1, 4 + 17}, residuals)},
		{"tag past the stream", cat([]byte{140, 2, 2, iccTagUnknown}, residuals)},
		{"insertion past the stream", cat([]byte{140, 3, 0, iccInsert, 13}, residuals, make([]byte, 12))},
		{"larger than its size", cat([]byte{140, 3, 0, iccInsert, 13}, residuals, make([]byte, 13))},
		{"smaller than its size", cat([]byte{140, 3, 0, iccInsert, 11}, residuals, make([]byte, 11))},
		{"prediction of width 3", cat([]byte{140, 4, 0, iccPredict, 2, 12}, residuals, make([]byte, 12))},
		{"prediction of order 3", cat([]byte{140, 4, 0, iccPredict, 3 << 2, 12}, residuals, make([]byte, 12))},
		{"prediction stride below its width", cat([]byte{140, 5, 0, iccPredict, 3 | 16, 2, 12}, residuals, make([]byte, 12))},
		{"prediction stride of a quarter of the profile", cat([]byte{140, 5, 0, iccPredict, 16, 32, 12}, residuals, make([]byte, 12))},
		{"prediction command past the commands", cat([]byte{140, 2, 0, iccPredict}, residuals)},
		{"XYZ past the stream", cat([]byte{140, 2, 0, iccXYZ}, residuals)},
	} {
		if _, err := unpredictICC(c.enc); !isFormatError(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	_ = full
}

// TestReadICCBounds checks the bounds on the stream of a profile: its
// size, the sizes in its first 20 bytes, and the bytes it decodes for
// the bits it reads.
func TestReadICCBounds(t *testing.T) {
	read := func(w *bitWriter) error {
		r := newBitReader(w.b)
		readICC(r, maxICCSize)
		return r.err
	}
	var w bitWriter
	w.u64(maxICCSize + 1)
	if err := read(&w); !isFormatError(err) {
		t.Errorf("stream of 2^28 + 1 bytes: %v", err)
	}

	// A stream with LZ77 whose first 20 bytes are given and the rest
	// copied in one go.
	lz := func(size uint64, preamble []byte) *bitWriter {
		c := flatCode(iccContexts)
		c.lz77 = lz77Params{enabled: true, minSymbol: 224, minLength: 3, length: hybridUint{splitExponent: 4}}
		c.contextMap = make([]uint8, iccContexts+1)
		var w bitWriter
		w.u64(size)
		w.entropyCode(c)
		var syms []testSymbol
		for _, b := range preamble {
			syms = append(syms, testSymbol{value: uint32(b)})
		}
		token, n, raw := c.lz77.length.encode(uint32(size) - uint32(len(preamble)) - 3)
		syms = append(syms, testSymbol{token: true, value: 224 + token, n: n, raw: raw}, testSymbol{value: 0})
		w.symbols(c, syms)
		return &w
	}
	preamble := func(osize, csize uint64) []byte {
		b := binary.AppendUvarint(nil, osize)
		b = binary.AppendUvarint(b, csize)
		return append(b, make([]byte, 20-len(b))...)
	}
	for _, c := range []struct {
		name     string
		size     uint64
		preamble []byte
	}{
		{"profile 2^16 bytes smaller than the stream", 70000, preamble(4000, 0)},
		{"profile of more than 2^28 bytes", 70000, preamble(1<<28+1, 0)},
		{"commands past the first 1024 bytes", 70000, preamble(70000, 1100)},
		{"stream of more than 256 bytes per byte read", 70000, preamble(70000, 0)},
		{"sizes of more than 10 bytes", 70000, bytes.Repeat([]byte{0x80}, 20)},
	} {
		if err := read(lz(c.size, c.preamble)); !isFormatError(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	// The same stream, shorter, is read in full, and fails only as a
	// profile.
	if err := read(lz(1000, preamble(1000, 0))); !isFormatError(err) {
		t.Errorf("stream of 1000 bytes: %v", err)
	}
	w = *lz(1000, preamble(1000, 0))
	w.b = w.b[:len(w.b)-1]
	if err := read(&w); err != io.ErrUnexpectedEOF {
		t.Errorf("stream cut short: %v", err)
	}
}
