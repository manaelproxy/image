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

package ultrahdr

import (
	"encoding/binary"
	"math"
)

// assembleICC returns the ICC profile that the APP2 segments of a JPEG
// image carry, each holding a sequence number and the number of segments,
// from 1, before its part of the profile (icc.h in libultrahdr, which
// writes a profile in one segment). The parts are joined in the order of
// their sequence numbers. Segments that do not form one sequence, with
// every number from 1 to the count exactly once, carry no profile that can
// be read, and nil is returned, as for an image without one.
func assembleICC(segments [][]byte) []byte {
	if len(segments) == 0 || len(segments) > 255 {
		return nil
	}
	count := len(segments)
	parts := make([][]byte, count)
	size := 0
	for _, s := range segments {
		if len(s) < 2 || int(s[1]) != count || s[0] == 0 || int(s[0]) > count || parts[s[0]-1] != nil {
			return nil
		}
		parts[s[0]-1] = s[2:]
		size += len(s) - 2
	}
	profile := make([]byte, 0, size)
	for _, p := range parts {
		profile = append(profile, p...)
	}
	return profile
}

// The colorants of the ICC profiles that libultrahdr writes and
// recognises, in the D50 connection space (kSRGB, kDisplayP3 and kRec2020
// in icc.h); each column is that of a primary.
var iccColorants = []struct {
	p Primaries
	m [3][3]float64
}{
	{BT709, [3][3]float64{
		{0x6fa2 / 65536.0, 0x6299 / 65536.0, 0x24a0 / 65536.0},
		{0x38f5 / 65536.0, 0xb785 / 65536.0, 0x0f84 / 65536.0},
		{0x0390 / 65536.0, 0x18da / 65536.0, 0xb6cf / 65536.0},
	}},
	{DisplayP3, [3][3]float64{
		{0.515102, 0.291965, 0.157153},
		{0.241182, 0.692236, 0.0665819},
		{-0.00104941, 0.0418818, 0.784378},
	}},
	{BT2100, [3][3]float64{
		{0.673459, 0.165661, 0.125100},
		{0.279033, 0.675338, 0.0456288},
		{-0.00193139, 0.0299794, 0.797162},
	}},
}

// iccPrimaries returns the primaries of an ICC profile, or 0 when it names
// none that the package knows. It recognises them as libultrahdr does
// (readIccColorGamut in icc.cpp), from the tag table after the 128-byte
// header: the colour primaries of a 'cicp' tag, the code points 1, 12 and
// 9 of ITU-T H.273, Table 2, for BT.709, Display P3 and BT.2020, which
// BT.2100 shares; or else 'rXYZ', 'gXYZ' and 'bXYZ' colorant tags that
// match those of a known profile within 0.001, as libultrahdr's
// tagsEqualToMatrix compares them. Every offset and size is checked
// against the profile before it is read.
func iccPrimaries(icc []byte) Primaries {
	const header = 128
	if len(icc) < header+4 {
		return 0
	}
	count := uint64(binary.BigEndian.Uint32(icc[header:]))
	if count > uint64(len(icc)-header-4)/12 {
		return 0
	}
	// tag returns the data of the first tag with signature sig, if it
	// has the given size and lies within the profile.
	tag := func(sig string, size uint64) []byte {
		for k := range count {
			e := icc[header+4+12*k:]
			if string(e[:4]) != sig {
				continue
			}
			off, n := uint64(binary.BigEndian.Uint32(e[4:])), uint64(binary.BigEndian.Uint32(e[8:]))
			if n != size || off > uint64(len(icc)) || n > uint64(len(icc))-off {
				return nil
			}
			return icc[off : off+n]
		}
		return nil
	}
	if c := tag("cicp", 12); c != nil {
		switch c[8] {
		case 1:
			return BT709
		case 12:
			return DisplayP3
		case 9:
			return BT2100
		}
	}
	var xyz [3][]byte
	for i, sig := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		if xyz[i] = tag(sig, 20); xyz[i] == nil {
			return 0
		}
	}
	for _, k := range iccColorants {
		if colorantsMatch(k.m, xyz) {
			return k.p
		}
	}
	return 0
}

// colorantsMatch reports whether the three XYZ tags, each an XYZType of
// s15Fixed16 numbers after its 8-byte type header, hold the columns of m
// within 0.001.
func colorantsMatch(m [3][3]float64, xyz [3][]byte) bool {
	for c := range 3 {
		for r := range 3 {
			v := float64(int32(binary.BigEndian.Uint32(xyz[c][8+4*r:]))) / 65536
			if math.Abs(v-m[r][c]) > 0.001 {
				return false
			}
		}
	}
	return true
}
