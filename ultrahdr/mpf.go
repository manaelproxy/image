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
	"fmt"
	"slices"
)

// mpEntry is an image that an MP Index IFD lists: its size in bytes, and
// its offset from the MP endian field of the MPF segment, 0 for the first
// image, which is the one that holds the segment.
type mpEntry struct {
	size, offset uint32
}

// The tags of the MP Index IFD that the decoder reads, as libultrahdr
// writes them (kNumberOfImagesTag and kMPEntryTag in
// multipictureformat.h).
const (
	tagNumberOfImages = 0xb001
	tagMPEntry        = 0xb002
	mpEntrySize       = 16
)

// parseMPF reads the image entries of an MPF segment, from its MP endian
// field. Ultra HDR v1.1, "MPF storage of the gain map", stores the gain
// map as an additional image of the CIPA Multi-Picture Format, which is
// not among the sources this package is written from; the layout here is
// the one that libultrahdr writes (generateMpf in multipictureformat.cpp)
// and that this function reads in either byte order:
//
//   - the MP endian field, "II*\0" for little-endian or "MM\0*" for
//     big-endian, followed by the 32-bit offset of the MP Index IFD;
//   - the IFD: a 16-bit count of 12-byte entries, each a 16-bit tag, a
//     16-bit type, a 32-bit count and a 32-bit value, which for data
//     longer than 4 bytes is its offset;
//   - the MP Entry data that tag 0xB002 points to, 16 bytes for each
//     image: a 32-bit attribute, its 32-bit size, its 32-bit offset and
//     two 16-bit dependent image entries.
//
// Every offset is from the MP endian field, and every field is checked
// against the segment before it is read. Tag 0xB001, the number of images,
// must agree with the MP Entry data when it is present. The attributes are
// not read: which image is the gain map is found from its metadata.
func parseMPF(d []byte) ([]mpEntry, error) {
	if len(d) < 8 {
		return nil, FormatError("MPF segment too short")
	}
	var bo binary.ByteOrder
	switch string(d[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return nil, FormatError(fmt.Sprintf("MPF segment has an unknown byte order % x", d[:4]))
	}
	ifd := uint64(bo.Uint32(d[4:]))
	if ifd < 8 || ifd+2 > uint64(len(d)) {
		return nil, FormatError(fmt.Sprintf("MP Index IFD offset %d is outside the %d-byte MPF segment", ifd, len(d)))
	}
	n := uint64(bo.Uint16(d[ifd:]))
	if ifd+2+12*n > uint64(len(d)) {
		return nil, FormatError(fmt.Sprintf("MP Index IFD of %d entries does not fit in the MPF segment", n))
	}
	numberOfImages := int64(-1)
	var data []byte
	for k := range n {
		e := d[ifd+2+12*k : ifd+2+12*(k+1)]
		count, value := uint64(bo.Uint32(e[4:])), bo.Uint32(e[8:])
		switch bo.Uint16(e) {
		case tagNumberOfImages:
			numberOfImages = int64(value)
			if count != 1 {
				return nil, FormatError(fmt.Sprintf("MPF number of images has a count of %d", count))
			}
		case tagMPEntry:
			if data != nil {
				return nil, FormatError("MPF segment has two MP Entry tags")
			}
			if count == 0 || count%mpEntrySize != 0 {
				return nil, FormatError(fmt.Sprintf("MP Entry data of %d bytes is not a whole number of entries", count))
			}
			if off := uint64(value); off < 8 || off+count > uint64(len(d)) {
				return nil, FormatError(fmt.Sprintf("MP Entry data at %d is outside the %d-byte MPF segment", off, len(d)))
			}
			data = d[value : uint64(value)+count]
		}
	}
	if data == nil {
		return nil, FormatError("MPF segment has no MP Entry tag")
	}
	entries := make([]mpEntry, len(data)/mpEntrySize)
	if numberOfImages >= 0 && numberOfImages != int64(len(entries)) {
		return nil, FormatError(fmt.Sprintf("MPF number of images %d does not match its %d entries", numberOfImages, len(entries)))
	}
	for k := range entries {
		e := data[k*mpEntrySize:]
		entries[k] = mpEntry{size: bo.Uint32(e[4:]), offset: bo.Uint32(e[8:])}
	}
	return entries, nil
}

// span is a range of bytes in the file, [off, off+size).
type span struct {
	off, size int
}

// mpfCandidates returns where the images after the first that an MPF
// segment lists are in a file of n bytes, the primary image taking the
// first primarySize bytes and its MP endian field being at mpfPos. Each
// must lie after the primary image and within the file, and no two may
// overlap, so that reading every one of them reads each byte of the file
// at most once.
func mpfCandidates(entries []mpEntry, mpfPos, primarySize, n int) ([]span, error) {
	var spans []span
	for k, e := range entries[1:] {
		off := uint64(mpfPos) + uint64(e.offset)
		if e.offset == 0 || e.size == 0 || off < uint64(primarySize) || off+uint64(e.size) > uint64(n) {
			return nil, FormatError(fmt.Sprintf("MPF image %d of %d bytes at offset %d is not within the file after the primary image",
				k+2, e.size, off))
		}
		spans = append(spans, span{off: int(off), size: int(e.size)})
	}
	sorted := slices.Clone(spans)
	slices.SortFunc(sorted, func(a, b span) int { return a.off - b.off })
	for k := 1; k < len(sorted); k++ {
		if sorted[k].off < sorted[k-1].off+sorted[k-1].size {
			return nil, FormatError("MPF images overlap")
		}
	}
	return spans, nil
}

// mpfSize is the size of the MPF segment's payload that appendMPF writes,
// after its signature: the MP endian field and IFD offset, an IFD of three
// entries and the offset of the next IFD, and two MP entries.
const mpfSize = 8 + 2 + 3*12 + 4 + 2*mpEntrySize

// The MP Format Version, and the attribute of the primary image's MP
// entry, as libultrahdr writes them (kVersionTag, kVersionExpected and
// kMPEntryAttributeTypePrimary in multipictureformat.h); the gain map's
// entry has an attribute of 0.
const (
	tagMPFVersion      = 0xb000
	mpfVersion         = "0100"
	mpAttributePrimary = 0x030000
	mpTypeLong         = 4
	mpTypeUndefined    = 7
)

// appendMPF appends the payload of an MPF segment after its signature, in
// the big-endian layout that parseMPF reads and libultrahdr writes
// (generateMpf in multipictureformat.cpp): an MP Index IFD with the MP
// Format Version, the number of images, 2, and the MP Entry data, whose
// two entries are the primary image, of primarySize bytes at offset 0, and
// the gain map image, of gainMapSize bytes at gainMapOffset from the MP
// endian field. Ultra HDR v1.1, "MPF storage of the gain map", stores the
// gain map as such an additional image.
func appendMPF(b []byte, primarySize, gainMapOffset, gainMapSize uint32) []byte {
	be := binary.BigEndian
	b = append(b, "MM\x00*"...)
	b = be.AppendUint32(b, 8) // the MP Index IFD follows
	b = be.AppendUint16(b, 3)
	entry := func(tag, typ uint16, count uint32, value []byte) {
		b = be.AppendUint16(b, tag)
		b = be.AppendUint16(b, typ)
		b = be.AppendUint32(b, count)
		b = append(b, value...)
	}
	entry(tagMPFVersion, mpTypeUndefined, 4, []byte(mpfVersion))
	entry(tagNumberOfImages, mpTypeLong, 1, be.AppendUint32(nil, 2))
	// The MP Entry data follows the IFD and its next IFD offset.
	entry(tagMPEntry, mpTypeUndefined, 2*mpEntrySize, be.AppendUint32(nil, 8+2+3*12+4))
	b = be.AppendUint32(b, 0) // no next IFD
	for _, e := range [2][3]uint32{
		{mpAttributePrimary, primarySize, 0},
		{0, gainMapSize, gainMapOffset},
	} {
		b = be.AppendUint32(b, e[0])
		b = be.AppendUint32(b, e[1])
		b = be.AppendUint32(b, e[2])
		b = be.AppendUint32(b, 0) // no dependent images
	}
	return b
}
