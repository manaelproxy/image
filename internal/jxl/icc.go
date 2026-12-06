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
	"encoding/binary"
	"fmt"
	"math"
)

// An embedded ICC profile follows the CustomTransformData as an
// entropy-coded stream of bytes, which are then turned back into the
// profile by undoing a prediction made for ICC profiles (Sneyers et al.
// 2025, Section 4.1.3): of the 128-byte header from a typical header, of
// the tag table from the tags before, and of numeric data from the
// values before. The article describes the scheme without its coding,
// which follows ICCReader and UnpredictICC in libjxl's
// lib/jxl/icc_codec.cc and the tables of lib/jxl/icc_codec_common.h.

const (
	// iccContexts is the number of contexts of the stream: one for the
	// header and 40 for the kinds of the two bytes before.
	iccContexts = 41

	// maxICCSize bounds the stream and the profile, as libjxl's
	// ICCReader::Init and CheckPreamble bound them.
	maxICCSize = 1 << 28

	// iccHeaderSize is the size of the header of an ICC profile.
	iccHeaderSize = 128
)

// ReadICCProfile reads a profile written by EncodeICC. maxProfile is the
// bound readICC takes, at most maxICCSize: a larger profile is an
// UnsupportedError once the stream gives its size.
func ReadICCProfile(b []byte, maxProfile uint64) ([]byte, error) {
	r := newBitReader(b)
	p := readICC(r, maxProfile)
	if r.err != nil {
		return nil, r.err
	}
	r.zeroPadToByte()
	if r.err != nil {
		return nil, r.err
	}
	if r.pos != uint64(len(b))*8 {
		return nil, FormatError("bytes after the ICC profile")
	}
	return p, nil
}

// readICC reads the stream of an embedded ICC profile and returns the
// profile, or nil when it records an error. A profile of more than
// maxProfile bytes, at most maxICCSize, records an UnsupportedError once
// the first bytes of the stream give its size.
//
// Its size, up to 2^28 bytes, is checked before anything is allocated
// from it, and the bytes are kept as they are decoded, so that what is
// allocated is bounded by what was decoded. A stream can decode bytes
// for no bits, so the number of bytes is also bounded, as libjxl's
// ICCReader::Process bounds it, by 256 per byte of the stream, checked
// every 2^16 bytes.
func readICC(r *bitReader, maxProfile uint64) []byte {
	start := r.pos
	size := r.u64()
	if r.err == nil && size > maxICCSize {
		r.invalid("ICC profile stream of %d bytes", size)
	}
	if r.err != nil {
		return nil
	}
	code := readEntropyCode(r, iccContexts, false)
	if code == nil {
		return nil
	}
	d := newSymbolDecoder(r, code, 0)
	enc := make([]byte, 0, min(size, 1<<10))
	for i := range size {
		if i == iccPreambleSize && size > iccPreambleSize && !checkICCPreamble(r, enc, size, maxProfile) {
			return nil
		}
		if i > 0 && i%(1<<16) == 0 && i > (r.pos-start)*32 {
			r.invalid("ICC profile stream of more than 256 bytes per byte read")
			return nil
		}
		var ctx int
		if i > iccHeaderSize {
			ctx = 1 + iccKind1(enc[i-1]) + 8*iccKind2(enc[i-2])
		}
		v := d.readUint(r, ctx)
		if r.err != nil {
			return nil
		}
		// libjxl keeps the low byte of a larger value.
		enc = append(enc, byte(v))
	}
	d.checkFinalState(r)
	if r.err != nil {
		return nil
	}
	profile, err := unpredictICC(enc)
	if err != nil {
		r.fail(err)
		return nil
	}
	// A stream too short to have its sizes checked as they are decoded
	// may still give a profile of more than maxProfile bytes.
	if uint64(len(profile)) > maxProfile {
		r.fail(UnsupportedError(fmt.Sprintf("ICC profile of %d bytes, more than %d", len(profile), maxProfile)))
		return nil
	}
	return profile
}

// iccKind1 and iccKind2 classify the byte before and the one before that
// for the context of a byte after the header (ByteKind1, ByteKind2 and
// ICCANSContext in lib/jxl/icc_codec_common.cc).
func iccKind1(b byte) int {
	switch {
	case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z':
		return 0
	case '0' <= b && b <= '9', b == '.', b == ',':
		return 1
	case b == 0:
		return 2
	case b == 1:
		return 3
	case b < 16:
		return 4
	case b == 255:
		return 6
	case b > 240:
		return 5
	}
	return 7
}

func iccKind2(b byte) int {
	switch {
	case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z':
		return 0
	case '0' <= b && b <= '9', b == '.', b == ',':
		return 1
	case b < 16:
		return 2
	case b > 240:
		return 3
	}
	return 4
}

// iccPreambleSize is the number of bytes of the stream that hold the two
// sizes at its start, each in at most 10 bytes.
const iccPreambleSize = 20

// checkICCPreamble checks the sizes at the start of the stream once its
// first 20 bytes are decoded, so that a stream that cannot be a profile
// stops early (CheckPreamble in lib/jxl/icc_codec.cc): the profile is at
// most 2^28 bytes and not more than 2^16 bytes smaller than the stream.
// libjxl checks that the commands lie within the first 1024 bytes of the
// stream at this point, or within the stream if it is shorter, and so
// does this. A profile of more than maxProfile bytes that is otherwise
// valid records an UnsupportedError.
func checkICCPreamble(r *bitReader, enc []byte, size, maxProfile uint64) bool {
	s := iccStream{b: enc, end: len(enc)}
	osize, ok1 := s.varint32()
	csize, ok2 := s.varint32()
	switch {
	case !ok1 || !ok2:
		r.invalid("ICC profile sizes")
	case uint64(s.pos)+csize > min(size, 1<<10):
		r.invalid("ICC profile commands past the stream")
	case osize+1<<16 < size:
		r.invalid("ICC profile of %d bytes from a stream of %d", osize, size)
	case osize > maxICCSize:
		r.invalid("ICC profile of %d bytes", osize)
	case osize > maxProfile:
		r.fail(UnsupportedError(fmt.Sprintf("ICC profile of %d bytes, more than %d", osize, maxProfile)))
	}
	return r.err == nil
}

// iccStream reads the varints of the stream from b[pos:end].
type iccStream struct {
	b        []byte
	pos, end int
}

// varint reads a little-endian base-128 varint of at most 10 bytes that
// fits in 64 bits (DecodeVarInt in lib/jxl/icc_codec.cc).
func (s *iccStream) varint() (uint64, bool) {
	var v uint64
	for i := range 10 {
		if s.pos >= s.end {
			return 0, false
		}
		b := s.b[s.pos]
		s.pos++
		if i == 9 && b > 1 {
			return 0, false
		}
		v |= uint64(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return v, true
		}
	}
	return 0, false
}

// varint32 reads a varint that must fit in 32 bits (CheckIs32Bit in
// lib/jxl/icc_codec_common.cc).
func (s *iccStream) varint32() (uint64, bool) {
	v, ok := s.varint()
	return v, ok && v <= math.MaxUint32
}

// iccHeaderPrediction is the typical header that the first 128 bytes are
// predicted from, before its size is filled in
// (kIccInitialHeaderPrediction in lib/jxl/icc_codec_common.cc): version
// 4, a display profile of RGB data with the XYZ connection space, the
// signature and the D50 illuminant.
var iccHeaderPrediction = func() (h [iccHeaderSize]byte) {
	h[8] = 4
	copy(h[12:], "mntrRGB XYZ ")
	copy(h[36:], "acsp")
	copy(h[70:], []byte{246, 214, 0, 1, 0, 0, 0, 0, 211, 45})
	return h
}()

// predictICCHeader updates the prediction of the header from the bytes
// of the header before the next (ICCPredictHeader in
// lib/jxl/icc_codec_common.cc): the version from the bytes after the
// size, and the rest of the signature of the platform from its first
// bytes.
func predictICCHeader(header *[iccHeaderSize]byte, out []byte) {
	switch i := len(out); {
	case i == 8:
		copy(header[80:84], out[4:8])
	case i == 41 && out[40] == 'A':
		copy(header[41:44], "PPL")
	case i == 41 && out[40] == 'M':
		copy(header[41:44], "SFT")
	case i == 42 && string(out[40:42]) == "SG":
		copy(header[42:44], "I ")
	case i == 42 && string(out[40:42]) == "SU":
		copy(header[42:44], "NW")
	}
}

// iccTags are the tag signatures that a command of the tag table selects
// from 4 on, and iccTypes the type signatures that a command of the data
// selects from 16 on (kTagStrings and kTypeStrings in
// lib/jxl/icc_codec_common.h).
var (
	iccTags = [...]string{
		"cprt", "wtpt", "bkpt", "rXYZ", "gXYZ", "bXYZ", "kXYZ", "rTRC", "gTRC",
		"bTRC", "kTRC", "chad", "desc", "chrm", "dmnd", "dmdd", "lumi",
	}
	iccTypes = [...]string{"XYZ ", "desc", "text", "mluc", "para", "curv", "sf32", "gbd "}
)

// Commands of the tag table and of the data (lib/jxl/icc_codec_common.h).
const (
	iccTagUnknown = 1 // a tag signature from the data
	iccTagTRC     = 2 // rTRC, gTRC and bTRC sharing their data
	iccTagXYZ     = 3 // rXYZ, gXYZ and bXYZ one after another
	iccTagFirst   = 4 // iccTags
	iccFlagOffset = 64
	iccFlagSize   = 128

	iccInsert    = 1  // bytes of the data
	iccShuffle2  = 2  // bytes of the data, interleaved in pairs
	iccShuffle4  = 3  // bytes of the data, interleaved in fours
	iccPredict   = 4  // bytes of the data predicted from the values before
	iccXYZ       = 10 // an XYZ type of 12 bytes of the data
	iccTypeFirst = 16 // iccTypes, with 4 zero bytes
)

// unpredictICC turns the bytes of the stream back into the profile
// (UnpredictICC in lib/jxl/icc_codec.cc). The stream holds the size of
// the profile and of a list of commands, then the commands and then the
// data that they consume. The header comes first from the data, as the
// difference from its prediction, then the tag table from the commands
// and the rest of the profile from both. Every command and every byte
// of the data must be used, and the profile must have the size given.
func unpredictICC(enc []byte) ([]byte, error) {
	bad := func(what string) ([]byte, error) { return nil, FormatError("ICC profile " + what) }
	s := iccStream{b: enc, end: len(enc)}
	osize, ok1 := s.varint32()
	csize, ok2 := s.varint32()
	if !ok1 || !ok2 {
		return bad("sizes")
	}
	if csize > uint64(len(enc)-s.pos) {
		return bad("commands past the stream")
	}
	cmd := iccStream{b: enc, pos: s.pos, end: s.pos + int(csize)}
	pos := cmd.end // in the data
	data := func(n uint64) ([]byte, bool) {
		if n > uint64(len(enc)-pos) {
			return nil, false
		}
		b := enc[pos : pos+int(n)]
		pos += int(n)
		return b, true
	}

	// The header, each byte the sum of a byte of the data and of the
	// prediction.
	out := []byte{}
	header := iccHeaderPrediction
	binary.BigEndian.PutUint32(header[:], uint32(osize))
	for i := range iccHeaderSize + 1 {
		if uint64(len(out)) == osize {
			if cmd.pos != cmd.end {
				return bad("with commands left")
			}
			if pos != len(enc) {
				return bad("with data left")
			}
			return out, nil
		}
		if i == iccHeaderSize {
			break
		}
		predictICCHeader(&header, out)
		b, ok := data(1)
		if !ok {
			return bad("header past the stream")
		}
		out = append(out, b[0]+header[i])
	}
	if cmd.pos >= cmd.end {
		return bad("without commands")
	}

	// The tag table: its number of tags plus 1, or 0 for none, then a
	// command for each tag up to a zero command or the end of the
	// commands. A command selects the signature, and has flags for an
	// offset and a size given; otherwise the offset follows the data of
	// the tag before, and the size is that of the tag before, or 20 for
	// the tags of an XYZ value.
	numTags, ok := cmd.varint()
	if !ok {
		return bad("tag count")
	}
	if numTags != 0 {
		numTags--
		if numTags > math.MaxUint32 {
			return bad("tag count")
		}
		out = binary.BigEndian.AppendUint32(out, uint32(numTags))
		prevStart, prevSize := uint64(iccHeaderSize)+numTags*12, uint64(0)
		for uint64(len(out)) <= osize && cmd.pos < cmd.end {
			c := enc[cmd.pos]
			cmd.pos++
			var tag string
			switch code := c & 63; {
			case code == 0:
			case code == iccTagUnknown:
				b, ok := data(4)
				if !ok {
					return bad("tag past the stream")
				}
				tag = string(b)
			case code == iccTagTRC:
				tag = "rTRC"
			case code == iccTagXYZ:
				tag = "rXYZ"
			case int(code-iccTagFirst) < len(iccTags):
				tag = iccTags[code-iccTagFirst]
			default:
				return bad("tag command")
			}
			if tag == "" {
				break
			}
			out = append(out, tag...)
			size := prevSize
			switch tag {
			case "rXYZ", "gXYZ", "bXYZ", "kXYZ", "wtpt", "bkpt", "lumi":
				size = 20
			}
			var start uint64
			if c&iccFlagOffset != 0 {
				if start, ok = cmd.varint(); !ok {
					return bad("tag offset")
				}
			} else {
				if prevStart > math.MaxUint32 {
					return bad("tag offset")
				}
				start = prevStart + prevSize
			}
			if c&iccFlagSize != 0 {
				if size, ok = cmd.varint(); !ok {
					return bad("tag size")
				}
			}
			if start > math.MaxUint32 || size > math.MaxUint32 {
				return bad("tag offset or size")
			}
			out = binary.BigEndian.AppendUint32(out, uint32(start))
			out = binary.BigEndian.AppendUint32(out, uint32(size))
			prevStart, prevSize = start, size
			switch c & 63 {
			case iccTagTRC:
				for _, t := range []string{"gTRC", "bTRC"} {
					out = append(out, t...)
					out = binary.BigEndian.AppendUint32(out, uint32(start))
					out = binary.BigEndian.AppendUint32(out, uint32(size))
				}
			case iccTagXYZ:
				if start+2*size > math.MaxUint32 {
					return bad("tag offset")
				}
				for i, t := range []string{"gXYZ", "bXYZ"} {
					out = append(out, t...)
					out = binary.BigEndian.AppendUint32(out, uint32(start+uint64(i+1)*size))
					out = binary.BigEndian.AppendUint32(out, uint32(size))
				}
			}
		}
		if uint64(len(out)) > osize {
			return bad("larger than its size")
		}
	}

	// The rest of the profile, a command at a time.
	for cmd.pos < cmd.end {
		if uint64(len(out)) > osize {
			return bad("larger than its size")
		}
		c := enc[cmd.pos]
		cmd.pos++
		switch {
		case c == iccInsert || c == iccShuffle2 || c == iccShuffle4:
			n, ok := cmd.varint()
			if !ok {
				return bad("insertion size")
			}
			b, ok := data(n)
			if !ok {
				return bad("insertion past the stream")
			}
			switch c {
			case iccShuffle2:
				b = iccShuffle(b, 2)
			case iccShuffle4:
				b = iccShuffle(b, 4)
			}
			out = append(out, b...)
		case c == iccPredict:
			if cmd.end-cmd.pos < 2 {
				return bad("prediction command past the commands")
			}
			flags := enc[cmd.pos]
			cmd.pos++
			width := uint64(flags&3) + 1
			order := flags >> 2 & 3
			if width == 3 || order == 3 {
				return bad("prediction width or order")
			}
			stride := width
			if flags&16 != 0 {
				if stride, ok = cmd.varint(); !ok || stride < width {
					return bad("prediction stride")
				}
			}
			// The values predicted from must lie in the profile: libjxl
			// asks for more than 4 strides of it.
			if len(out) == 0 || uint64(len(out)-1)>>2 < stride {
				return bad("prediction stride")
			}
			n, ok := cmd.varint()
			if !ok {
				return bad("prediction size")
			}
			b, ok := data(n)
			if !ok {
				return bad("prediction past the stream")
			}
			if width > 1 {
				b = iccShuffle(b, int(width))
			}
			start := len(out)
			for i, v := range b {
				out = append(out, v+iccPredictValue(out, start, i, int(stride), int(width), order))
			}
		case c == iccXYZ:
			out = append(out, "XYZ \x00\x00\x00\x00"...)
			b, ok := data(12)
			if !ok {
				return bad("XYZ past the stream")
			}
			out = append(out, b...)
		case c >= iccTypeFirst && int(c-iccTypeFirst) < len(iccTypes):
			out = append(out, iccTypes[c-iccTypeFirst]...)
			out = append(out, 0, 0, 0, 0)
		default:
			return bad("command")
		}
	}
	if pos != len(enc) {
		return bad("with data left")
	}
	if uint64(len(out)) != osize {
		return bad("of another size than given")
	}
	return out, nil
}

// iccShuffle transposes b, read as width rows of ceil(len(b)/width)
// bytes, the last row short, into columns, so that "ABCDabcd" of width 2
// becomes "AaBbCcDd" (Shuffle in lib/jxl/icc_codec.cc).
func iccShuffle(b []byte, width int) []byte {
	out := make([]byte, len(b))
	height := (len(b) + width - 1) / width
	j, col := 0, 0
	for i := range out {
		out[i] = b[j]
		j += height
		if j >= len(b) {
			col++
			j = col
		}
	}
	return out
}

// iccPredictValue predicts byte i of values of width bytes, big-endian,
// that start at out[start], from the values 1, 2 and 3 strides before:
// the value before for order 0, linearly from two for order 1 and
// quadratically from three for order 2 (Sneyers et al. 2025, Section
// 4.1.3; LinearPredictICCValue in lib/jxl/icc_codec_common.cc). A value
// of 4 bytes that is not yet complete counts as 0.
func iccPredictValue(out []byte, start, i, stride, width int, order byte) byte {
	predict := func(p1, p2, p3 uint32) uint32 {
		switch order {
		case 0:
			return p1
		case 1:
			return 2*p1 - p2
		}
		return 3*p1 - 3*p2 + p3
	}
	pos := start + i
	switch width {
	case 1:
		return byte(predict(uint32(out[pos-stride]), uint32(out[pos-2*stride]), uint32(out[pos-3*stride])))
	case 2:
		p := start + i&^1
		v := func(k int) uint32 { return uint32(binary.BigEndian.Uint16(out[p-k*stride:])) }
		pred := predict(v(1), v(2), v(3))
		if i&1 != 0 {
			return byte(pred)
		}
		return byte(pred >> 8)
	}
	p := start + i&^3
	v := func(k int) uint32 {
		if q := p - k*stride; q+4 <= pos {
			return binary.BigEndian.Uint32(out[q:])
		}
		return 0
	}
	return byte(predict(v(1), v(2), v(3)) >> (8 * (3 - i&3)))
}
