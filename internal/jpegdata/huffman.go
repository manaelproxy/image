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

package jpegdata

// huffmanCode is the Huffman code that a table defines (T.81, Annex C),
// with what decoding (Section F.2.2.3) and encoding (Section C.2) need.
type huffmanCode struct {
	// maxcode, mincode and valptr are MAXCODE, MINCODE and VALPTR of
	// Figure F.15 for each code length, maxcode -1 for a length without
	// codes.
	maxcode, mincode, valptr [17]int32
	values                   []uint8

	// size and code are EHUFSI and EHUFCO of Figure C.3: the length and
	// the code of each value, size 0 for a value without a code.
	size [256]uint8
	code [256]uint16
}

// buildHuffman returns the code that t defines. The table must hold at
// most 256 values, distinct, and for the DC class at most 12, the
// difference categories 0 to 11 of 8-bit samples (Table F.1); and its
// codes must fit their lengths (Figure C.2) with the code of all ones of
// the longest length left unused, which libjxl's reader requires
// (ProcessDHT in lib/jxl/jpeg/enc_jpeg_data_reader.cc) and which T.81
// keeps from being a code (Section C, Figure C.2 and Annex K.2).
func buildHuffman(t *HuffmanTable) (*huffmanCode, error) {
	total := 0
	for _, n := range t.Counts {
		total += int(n)
	}
	if total != len(t.Values) || total > 256 {
		return nil, FormatError("Huffman table of a wrong number of values")
	}
	if t.Tc == 0 && total > 12 {
		return nil, FormatError("DC Huffman table of more than 12 values")
	}
	var seen [256]bool
	for _, v := range t.Values {
		if seen[v] {
			return nil, FormatError("Huffman table with a value twice")
		}
		seen[v] = true
		if t.Tc == 0 && v > 11 {
			return nil, FormatError("DC Huffman table with a category above 11")
		}
	}
	h := &huffmanCode{values: t.Values}
	// The space of codes of length 16 that the codes take, with one more
	// for the code of all ones of the longest length.
	space, longest := 0, 0
	code, k := 0, 0
	for l := 1; l <= 16; l++ {
		n := int(t.Counts[l-1])
		h.maxcode[l] = -1
		if n > 0 {
			longest = l
			space += n << (16 - l)
			h.valptr[l] = int32(k)
			h.mincode[l] = int32(code)
			for range n {
				h.size[t.Values[k]] = uint8(l)
				h.code[t.Values[k]] = uint16(code)
				code++
				k++
			}
			h.maxcode[l] = int32(code - 1)
		}
		code <<= 1
	}
	if longest > 0 && space+1<<(16-longest) > 1<<16 {
		return nil, FormatError("Huffman table whose codes do not fit their lengths")
	}
	return h, nil
}
