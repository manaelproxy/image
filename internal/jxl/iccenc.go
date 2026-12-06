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
	"errors"
	"slices"
)

// The ICC encoder writes an embedded ICC profile as readICC reads it
// (Sneyers et al. 2025, Section 4.1.3): the profile is turned into the
// bytes of the stream by predictICC, the inverse of unpredictICC, and
// they are written as an entropy-coded stream.

// errICCSize is returned for a profile that cannot be embedded.
var errICCSize = errors.New("jxl: ICC profile of no bytes or more than 2^28")

// EncodeICC writes profile as readICC reads an embedded profile, padded
// with zero bits to a byte, as JxlGainMapWriteBundle in libjxl's
// lib/extras/gain_map.cc stores the compressed ICC of a gain map bundle.
func EncodeICC(profile []byte) ([]byte, error) {
	var w bitWriter
	if err := writeICC(&w, profile); err != nil {
		return nil, err
	}
	w.pad()
	return append([]byte(nil), w.b...), nil
}

// writeICC writes profile, of 1 to 2^28 bytes, as the stream of an
// embedded ICC profile: the size of the stream and then the stream,
// whose bytes are coded in the contexts that readICC reads them in.
//
// readICC, as libjxl's decoder, refuses a stream that decodes more than
// 256 bytes for each byte it takes, which a profile of long runs can
// make. The stream is read back, and if it does not give profile, the
// bytes are written with a code of 8 bits each instead.
func writeICC(w *bitWriter, profile []byte) error {
	if len(profile) == 0 || len(profile) > maxICCSize {
		return errICCSize
	}
	enc := predictICC(profile)
	syms := make([]entropySymbol, len(enc))
	for i, b := range enc {
		syms[i].value = uint32(b)
		if i > iccHeaderSize {
			syms[i].ctx = uint32(1 + iccKind1(enc[i-1]) + 8*iccKind2(enc[i-2]))
		}
	}
	var s bitWriter
	s.u64(uint64(len(enc)))
	// The contexts are those of the ICC stream: this cannot fail.
	_ = writeEntropyStream(&s, iccContexts, syms, entropyOptions{lz77: true})
	if got := readICC(newBitReader(s.b), maxICCSize); !bytes.Equal(got, profile) {
		s = bitWriter{}
		s.u64(uint64(len(enc)))
		writeFlatStream(&s, iccContexts, enc)
	}
	w.append(&s)
	return nil
}

// writeFlatStream writes values as a stream of numContexts contexts in a
// single cluster whose prefix code codes each byte in 8 bits.
func writeFlatStream(w *bitWriter, numContexts int, values []byte) {
	w.bool(false) // no LZ77
	if numContexts > 1 {
		w.bool(true) // a simple context map of 0 bits
		w.u(2, 0)
	}
	w.bool(true) // prefix codes
	w.hybridUint(hybridUint{splitExponent: maxSplitExponent}, maxPrefixBits)
	w.u16(maxTokens - 1)
	hist := make([]uint32, maxTokens)
	for i := range hist {
		hist[i] = 1
	}
	code := writePrefixCode(w, hist)
	for _, v := range values {
		w.u(uint(code.lengths[v]), uint64(code.codes[v]))
	}
}

// predictICC returns the bytes of the stream of profile, which
// unpredictICC turns back into it (UnpredictICC in libjxl's
// lib/jxl/icc_codec.cc reads the same commands): the size of the
// profile and of the commands, the commands, and then the data. The
// header is given as its difference from the prediction of a typical
// header, and the tag table and the type signatures at the start of the
// tags by commands, where the profile lets them be. The rest of the
// profile is inserted as it is: the numeric predictions of the scheme
// are not used.
//
// The commands must lie within the first 1024 bytes of the stream, as
// checkICCPreamble requires. If they do not, or the stream does not give
// back profile, the whole profile after the header is inserted with a
// single command instead.
func predictICC(profile []byte) []byte {
	if enc := iccStreamBytes(profile, true); len(enc) > 0 {
		if out, err := unpredictICC(enc); err == nil && bytes.Equal(out, profile) && iccPreambleOK(enc) {
			return enc
		}
	}
	return iccStreamBytes(profile, false)
}

// iccPreambleOK reports whether the commands of enc lie where
// checkICCPreamble requires them to.
func iccPreambleOK(enc []byte) bool {
	if len(enc) <= iccPreambleSize {
		return true
	}
	s := iccStream{b: enc, end: len(enc)}
	s.varint()
	csize, _ := s.varint()
	return uint64(s.pos)+csize <= uint64(min(len(enc), 1<<10))
}

// xyzTags are the tags of a single XYZ value, whose size the tag table
// defaults to 20 bytes.
var xyzTags = []string{"rXYZ", "gXYZ", "bXYZ", "kXYZ", "wtpt", "bkpt", "lumi"}

// iccStreamBytes returns the bytes of the stream of profile, with the
// tag table and the type signatures as commands if tags is set, or with
// the rest of the profile after the header inserted as it is otherwise.
// It returns nil if the profile has no tag table that the commands can
// give.
func iccStreamBytes(profile []byte, tags bool) []byte {
	var cmds, data []byte
	header := iccHeaderPrediction
	binary.BigEndian.PutUint32(header[:], uint32(len(profile)))
	for i := range min(len(profile), iccHeaderSize) {
		predictICCHeader(&header, profile[:i])
		data = append(data, profile[i]-header[i])
	}
	pos := min(len(profile), iccHeaderSize)
	var starts []uint64
	if tags && len(profile) >= iccHeaderSize+4 {
		numTags := uint64(binary.BigEndian.Uint32(profile[iccHeaderSize:]))
		end := iccHeaderSize + 4 + 12*numTags
		if end > uint64(len(profile)) {
			return nil
		}
		entry := func(i uint64) (string, uint64, uint64) {
			e := profile[iccHeaderSize+4+12*i:]
			return string(e[:4]), uint64(binary.BigEndian.Uint32(e[4:])), uint64(binary.BigEndian.Uint32(e[8:]))
		}
		cmds = binary.AppendUvarint(cmds, numTags+1)
		prevStart, prevSize := uint64(iccHeaderSize)+12*numTags, uint64(0)
		for i := uint64(0); i < numTags; {
			tag, start, size := entry(i)
			starts = append(starts, start)
			code, n := byte(0), uint64(1)
			if i+2 < numTags {
				t1, s1, z1 := entry(i + 1)
				t2, s2, z2 := entry(i + 2)
				switch {
				case tag == "rTRC" && t1 == "gTRC" && t2 == "bTRC" && s1 == start && s2 == start && z1 == size && z2 == size:
					code, n = iccTagTRC, 3
				case tag == "rXYZ" && t1 == "gXYZ" && t2 == "bXYZ" && s1 == start+size && s2 == start+2*size && z1 == size && z2 == size:
					code, n = iccTagXYZ, 3
					starts = append(starts, s1, s2)
				}
			}
			if code == 0 {
				if k := slices.Index(iccTags[:], tag); k >= 0 {
					code = iccTagFirst + byte(k)
				} else {
					code = iccTagUnknown
					data = append(data, tag...)
				}
			}
			defaultSize := prevSize
			if slices.Contains(xyzTags, tag) {
				defaultSize = 20
			}
			var args []byte
			if start != prevStart+prevSize {
				code |= iccFlagOffset
				args = binary.AppendUvarint(args, start)
			}
			if size != defaultSize {
				code |= iccFlagSize
				args = binary.AppendUvarint(args, size)
			}
			cmds = append(append(cmds, code), args...)
			prevStart, prevSize = start, size
			i += n
		}
		pos = int(end)
		if pos < len(profile) {
			cmds = append(cmds, 0)
		}
	} else if len(profile) > iccHeaderSize {
		cmds = append(cmds, 0) // no tag table
	}

	// The rest of the profile: the type signature at the start of a tag
	// as a command, with an XYZ value, and the bytes between inserted.
	slices.Sort(starts)
	insert := pos
	flush := func(to int) {
		if to > insert {
			cmds = append(cmds, iccInsert)
			cmds = binary.AppendUvarint(cmds, uint64(to-insert))
			data = append(data, profile[insert:to]...)
		}
	}
	for _, start := range slices.Compact(starts) {
		p := int(min(start, uint64(len(profile))))
		if p < insert || p+8 > len(profile) || binary.BigEndian.Uint32(profile[p+4:]) != 0 {
			continue
		}
		sig := string(profile[p : p+4])
		if sig == "XYZ " && p+20 <= len(profile) {
			flush(p)
			cmds = append(cmds, iccXYZ)
			data = append(data, profile[p+8:p+20]...)
			insert = p + 20
		} else if k := slices.Index(iccTypes[:], sig); k >= 0 {
			flush(p)
			cmds = append(cmds, iccTypeFirst+byte(k))
			insert = p + 8
		}
	}
	flush(len(profile))

	enc := binary.AppendUvarint(nil, uint64(len(profile)))
	enc = binary.AppendUvarint(enc, uint64(len(cmds)))
	return append(append(enc, cmds...), data...)
}
