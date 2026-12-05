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
	"errors"
	"reflect"
)

// ReplaceICC returns a copy of codestream, of the given level, whose
// embedded ICC profile is replaced by profile, of 1 to 2^28 bytes, as the
// package's entropy encoder writes it. The rest of the codestream is
// copied bit for bit: the headers before the profile, and the frames,
// which start at a byte boundary after it. It returns an error for a
// codestream that ParseHeaders rejects or that has no embedded profile,
// and for a profile that cannot be embedded.
func ReplaceICC(codestream []byte, level int, profile []byte) ([]byte, error) {
	h, iccPos, err := parseHeaders(codestream, level, maxICCSize)
	if err != nil {
		return nil, err
	}
	if !h.Metadata.Color.WantICC {
		return nil, errors.New("jxl: codestream without an ICC profile")
	}
	var w bitWriter
	w.appendBits(codestream[len(signature):], iccPos)
	if err := writeICC(&w, profile); err != nil {
		return nil, err
	}
	w.pad()
	out := append([]byte{signature[0], signature[1]}, w.b...)
	return append(out, codestream[h.Len:]...), nil
}

// PermuteSections returns a copy of codestream whose frame at offset,
// which ParseFrame reads with h and level, stores its sections in
// another order: section i of Frame.Sections at position perm[i], with a
// table of contents that the package's entropy encoder writes the
// permutation in, or in the order of Frame.Sections without a
// permutation when perm is nil. The frame header, the sections and the
// rest of the codestream are copied as they are. It returns an error for
// a frame that ParseFrame rejects, and for a perm that is not a
// permutation of the sections.
func PermuteSections(codestream []byte, offset int, h *Headers, level int, perm []uint32) ([]byte, error) {
	fr, tocPos, err := parseFrame(codestream, offset, h, level)
	if err != nil {
		return nil, err
	}
	sizes := make([]uint32, len(fr.Sections))
	for i, s := range fr.Sections {
		sizes[i] = uint32(s.End - s.Start)
	}
	var w bitWriter
	w.appendBits(codestream[offset:], tocPos)
	if err := writeTOC(&w, sizes, perm); err != nil {
		return nil, err
	}
	out := append(append([]byte{}, codestream[:offset]...), w.b...)
	order := make([]int, len(fr.Sections))
	for i := range order {
		order[i] = i
	}
	for i, p := range perm {
		order[p] = i
	}
	for _, i := range order {
		out = append(out, codestream[fr.Sections[i].Start:fr.Sections[i].End]...)
	}
	return append(out, codestream[fr.End:]...), nil
}

// RewriteHeaders returns a copy of codestream, of the given level, whose
// headers are those that ParseHeaders reads from it, changed by edit,
// written again by the package's header writer, followed by its frames
// as they are. The frames are not coded again: a decoder reads what they
// code with the headers that edit gives, so that a test can, for
// instance, have the integers that a channel codes taken as the bits of
// floating-point samples, which no encoder of the package writes. It
// returns an error for a codestream that ParseHeaders rejects, for an
// ICC profile that cannot be embedded and for headers that ParseHeaders
// does not read back as edit gave them, such as a field that the headers
// do not code. A field outside its coding is a mistake of the caller, for
// which it panics, as the writer does.
func RewriteHeaders(codestream []byte, level int, edit func(*Headers)) ([]byte, error) {
	h, _, err := parseHeaders(codestream, level, maxICCSize)
	if err != nil {
		return nil, err
	}
	edit(h)
	var w bitWriter
	w.size(h.Size)
	w.metadata(h.Metadata)
	w.transform(h.Transform, h.Metadata.XYBEncoded)
	if h.Metadata.Color.WantICC {
		if err := writeICC(&w, h.ICC); err != nil {
			return nil, err
		}
	}
	w.pad()
	out := append([]byte{signature[0], signature[1]}, w.b...)
	back, err := ParseHeaders(out, level)
	if err != nil {
		return nil, err
	}
	back.Len = h.Len
	if !reflect.DeepEqual(back, h) {
		return nil, errors.New("jxl: headers that do not survive coding")
	}
	return append(out, codestream[h.Len:]...), nil
}
