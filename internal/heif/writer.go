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

package heif

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
)

// primaryID is the item ID Write gives the primary item. The alpha image
// and the metadata items, those of the File's that it has, take the IDs
// after it in that order.
const primaryID = 1

// item is an item that Write writes: its ID, the fields of its
// ItemInfoEntry after item_type, and its data, the concatenation of
// data, which is written as one extent.
type item struct {
	id   uint16
	typ  string
	info []byte
	data [][]byte
}

// size returns the number of bytes of the item's data.
func (m *item) size() uint64 {
	var n uint64
	for _, d := range m.data {
		n += uint64(len(d))
	}
	return n
}

// items is the layout of the items of a File: the items in the order of
// their data, the primary item's first, and the IDs of the alpha image
// and the metadata items, 0 for those the File does not have.
type items struct {
	list             []item
	alpha, exif, xmp uint16
}

// layout returns the items of f. An image item is named "" (ISO/IEC
// 23008-12, ItemInfoEntry). The metadata items are those of ISO/IEC
// 23008-12, Annex A, which AVIF Section 2.3 refers to: an 'Exif' item
// whose data is an ExifDataBlock, the Exif behind an
// exif_tiff_header_offset of 0, since Metadata.Exif starts at its TIFF
// header, and a 'mime' item of content_type XMPContentType without a
// content_encoding, whose data is the XMP as it is.
func layout(f *File) *items {
	l := &items{list: []item{{id: primaryID, typ: "av01", info: []byte{0}, data: [][]byte{f.Primary.Data}}}}
	add := func(typ string, info []byte, data ...[]byte) uint16 {
		id := uint16(len(l.list) + 1)
		l.list = append(l.list, item{id: id, typ: typ, info: info, data: data})
		return id
	}
	if f.Alpha != nil {
		l.alpha = add("av01", []byte{0}, f.Alpha.Data)
	}
	if md := &f.Metadata; len(md.Exif) != 0 {
		l.exif = add("Exif", []byte{0}, []byte{0, 0, 0, 0}, md.Exif)
	}
	if md := &f.Metadata; len(md.XMP) != 0 {
		l.xmp = add("mime", []byte("\x00"+XMPContentType+"\x00"), md.XMP)
	}
	return l
}

// Write writes f to w as a still AVIF file: an 'ftyp' box, a 'meta' box
// with the boxes AVIF Section 9.1.1 requires for each item, and an 'mdat'
// box with the item data, the primary item's first, each in one extent.
// The metadata of f is written as Read returns it: the ICC profile in a
// 'colr' property of colour_type 'prof' of the primary item, beside its
// 'nclx' property, and the Exif and XMP in metadata items that a 'cdsc'
// reference links to the primary item, after the image items. It checks
// f before writing anything, and returns a FormatError or
// UnsupportedError for a File that Read would not return, or whose image
// items have no data. An error from w is returned as is, and no further
// writes are made after it.
func Write(w io.Writer, f *File) error {
	if err := checkFile(f); err != nil {
		return err
	}
	if err := f.Metadata.Check(); err != nil {
		return err
	}
	if len(f.Primary.Data) == 0 || f.Alpha != nil && len(f.Alpha.Data) == 0 {
		return FormatError("item without data")
	}
	l := layout(f)
	var dataSize uint64
	for i := range l.list {
		dataSize += l.list[i].size()
	}

	head := appendFileType(nil, &f.Primary)
	props, assocs := itemProperties(f)
	// The offsets of the item data depend on the size of the 'meta'
	// box, which depends on the size of its offset fields: the box is
	// laid out with 32-bit fields first, and again with 64-bit ones if
	// an offset or length does not fit.
	mdatHeader := uint64(boxHeaderSize)
	if boxHeaderSize+dataSize > math.MaxUint32 {
		mdatHeader = 16
	}
	var meta []byte
	for _, fieldSize := range []int{4, 8} {
		meta = appendMeta(nil, f, l, props, assocs, fieldSize, 0)
		start := uint64(len(head)) + uint64(len(meta)) + mdatHeader
		if fieldSize == 8 || start+dataSize <= math.MaxUint32 {
			meta = appendMeta(nil, f, l, props, assocs, fieldSize, start)
			break
		}
	}
	head = append(head, meta...)
	if mdatHeader == 16 {
		head = binary.BigEndian.AppendUint32(head, 1)
		head = append(head, "mdat"...)
		head = binary.BigEndian.AppendUint64(head, mdatHeader+dataSize)
	} else {
		head = binary.BigEndian.AppendUint32(head, uint32(mdatHeader+dataSize))
		head = append(head, "mdat"...)
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	for i := range l.list {
		for _, d := range l.list[i].data {
			if _, err := w.Write(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// appendBox appends a box of type typ whose payload is the concatenation
// of parts (ISO/IEC 14496-12, Section 4.2), with a 64-bit size if its
// size does not fit in 32 bits.
func appendBox(dst []byte, typ string, parts ...[]byte) []byte {
	n := uint64(boxHeaderSize)
	for _, p := range parts {
		n += uint64(len(p))
	}
	if n > math.MaxUint32 {
		dst = binary.BigEndian.AppendUint32(dst, 1)
		dst = append(dst, typ...)
		dst = binary.BigEndian.AppendUint64(dst, n+8)
	} else {
		dst = binary.BigEndian.AppendUint32(dst, uint32(n))
		dst = append(dst, typ...)
	}
	for _, p := range parts {
		dst = append(dst, p...)
	}
	return dst
}

// fullBox returns the version and flags that start a FullBox payload.
func fullBox(version uint8, flags uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(version)<<24|flags)
}

// appendFileType appends the 'ftyp' box: the 'avif' brand of AVIF
// Section 6.2 as the major brand, and as compatible brands 'avif',
// 'mif1' and 'miaf', which Section 7 requires, and the profile brand of
// Section 8 that the primary item conforms to, if any: 'MA1B' for the
// Main profile at level 5.1 or lower (Section 8.2), and 'MA1A' for the
// High profile at level 6.0 or lower (Section 8.3). A level index is
// 4 × (X − 2) + Y for level X.Y, so 5.1 is 13 and 6.0 is 16. The alpha
// image does not change the brand: Section 8.1 allows an auxiliary image
// that the profile does not.
func appendFileType(dst []byte, primary *Image) []byte {
	brands := []byte("avif\x00\x00\x00\x00avifmif1miaf")
	switch c := &primary.Config; {
	case c.SeqProfile == 0 && c.SeqLevelIdx0 <= 13:
		brands = append(brands, "MA1B"...)
	case c.SeqProfile == 1 && c.SeqLevelIdx0 <= 16:
		brands = append(brands, "MA1A"...)
	}
	return appendBox(dst, "ftyp", brands)
}

// itemAssociation is a property of an item, by its index into props.
type itemAssociation struct {
	index     int
	essential bool
}

// itemProperties returns the properties of the image items of f, each
// distinct property once, and the associations of each image item, the
// primary item's first; the metadata items have none. 'av1C' is marked essential, as AVIF Section 2.2.1 recommends,
// and so are the transformative properties, which a reader must not
// ignore.
func itemProperties(f *File) (props [][]byte, assocs [][]itemAssociation) {
	add := func(as []itemAssociation, p []byte, essential bool) []itemAssociation {
		i := 0
		for i < len(props) && !bytes.Equal(props[i], p) {
			i++
		}
		if i == len(props) {
			props = append(props, p)
		}
		return append(as, itemAssociation{index: i + 1, essential: essential})
	}
	image := func(m *Image, alpha bool) []itemAssociation {
		var as []itemAssociation
		ispe := binary.BigEndian.AppendUint32(fullBox(0, 0), m.Width)
		ispe = binary.BigEndian.AppendUint32(ispe, m.Height)
		as = add(as, appendBox(nil, "ispe", ispe), false)
		pixi := append(fullBox(0, 0), uint8(m.Config.NumPlanes()))
		for range m.Config.NumPlanes() {
			pixi = append(pixi, uint8(m.Config.BitDepth()))
		}
		as = add(as, appendBox(nil, "pixi", pixi), false)
		as = add(as, appendBox(nil, "av1C", appendAV1Config(nil, &m.Config)), true)
		if m.Color != nil {
			as = add(as, appendBox(nil, "colr", appendNCLX(nil, m.Color)), false)
		}
		// The alpha image has no ICC profile: AVIF Section 4.1 says its
		// 'colr' property should be omitted.
		if icc := f.Metadata.ICCProfile; !alpha && len(icc) != 0 {
			as = add(as, appendBox(nil, "colr", []byte("prof"), icc), false)
		}
		if d := m.MasteringDisplay; d != nil {
			as = add(as, appendBox(nil, "mdcv", appendMDCV(nil, d)), false)
		}
		if l := m.ContentLightLevel; l != nil {
			p := binary.BigEndian.AppendUint16(nil, l.MaxCLL)
			as = add(as, appendBox(nil, "clli", binary.BigEndian.AppendUint16(p, l.MaxFALL)), false)
		}
		if alpha {
			auxC := append(fullBox(0, 0), AlphaAuxType+"\x00"...)
			as = add(as, appendBox(nil, "auxC", auxC), false)
		}
		for i := range m.Transforms {
			as = add(as, appendTransform(nil, &m.Transforms[i]), true)
		}
		return as
	}
	assocs = append(assocs, image(&f.Primary, false))
	if f.Alpha != nil {
		assocs = append(assocs, image(f.Alpha, true))
	}
	return props, assocs
}

// appendAV1Config appends an AV1CodecConfigurationRecord (AV1-ISOBMFF,
// Section 2.3.3).
func appendAV1Config(dst []byte, c *AV1Config) []byte {
	bit := func(b bool, shift uint) byte {
		if b {
			return 1 << shift
		}
		return 0
	}
	dst = append(dst,
		0x81, // marker 1, version 1
		c.SeqProfile<<5|c.SeqLevelIdx0,
		bit(c.SeqTier0, 7)|bit(c.HighBitdepth, 6)|bit(c.TwelveBit, 5)|bit(c.Monochrome, 4)|
			bit(c.ChromaSubsamplingX, 3)|bit(c.ChromaSubsamplingY, 2)|c.ChromaSamplePosition,
		bit(c.InitialPresentationDelayPresent, 4)|c.InitialPresentationDelayMinusOne)
	return append(dst, c.ConfigOBUs...)
}

// appendNCLX appends the payload of a 'colr' box of colour_type 'nclx'
// (ISO/IEC 14496-12, ColourInformationBox).
func appendNCLX(dst []byte, n *NCLX) []byte {
	dst = append(dst, "nclx"...)
	dst = binary.BigEndian.AppendUint16(dst, n.ColourPrimaries)
	dst = binary.BigEndian.AppendUint16(dst, n.TransferCharacteristics)
	dst = binary.BigEndian.AppendUint16(dst, n.MatrixCoefficients)
	if n.FullRange {
		return append(dst, 0x80)
	}
	return append(dst, 0)
}

// appendMDCV appends the payload of an 'mdcv' property (ISO/IEC
// 14496-12, MasteringDisplayColourVolumeBox).
func appendMDCV(dst []byte, m *MasteringDisplay) []byte {
	for _, p := range m.Primaries {
		dst = binary.BigEndian.AppendUint16(dst, p[0])
		dst = binary.BigEndian.AppendUint16(dst, p[1])
	}
	dst = binary.BigEndian.AppendUint16(dst, m.WhitePoint[0])
	dst = binary.BigEndian.AppendUint16(dst, m.WhitePoint[1])
	dst = binary.BigEndian.AppendUint32(dst, m.MaxLuminance)
	return binary.BigEndian.AppendUint32(dst, m.MinLuminance)
}

// appendTransform appends a 'clap', 'irot' or 'imir' property.
func appendTransform(dst []byte, t *Transform) []byte {
	switch t.Kind {
	case CleanApertureTransform:
		a := &t.Aperture
		var p []byte
		for _, v := range []uint32{a.WidthN, a.WidthD, a.HeightN, a.HeightD, uint32(a.HorizOffN), a.HorizOffD, uint32(a.VertOffN), a.VertOffD} {
			p = binary.BigEndian.AppendUint32(p, v)
		}
		return appendBox(dst, "clap", p)
	case RotationTransform:
		return appendBox(dst, "irot", []byte{t.Angle})
	default:
		return appendBox(dst, "imir", []byte{t.Axis})
	}
}

// appendMeta appends the 'meta' box of f, whose items l lays out, and
// whose 'iloc' box places the item data from offset start on, with offset
// and length fields of fieldSize bytes.
func appendMeta(dst []byte, f *File, l *items, props [][]byte, assocs [][]itemAssociation, fieldSize int, start uint64) []byte {
	// HandlerBox with handler_type 'pict' and an empty name.
	hdlr := append(fullBox(0, 0), 0, 0, 0, 0, 'p', 'i', 'c', 't')
	hdlr = append(hdlr, make([]byte, 13)...)

	pitm := binary.BigEndian.AppendUint16(fullBox(0, 0), primaryID)

	// ItemLocationBox, version 0, without base offsets.
	iloc := append(fullBox(0, 0), byte(fieldSize<<4|fieldSize), 0)
	iloc = binary.BigEndian.AppendUint16(iloc, uint16(len(l.list)))
	off := start
	for i := range l.list {
		m := &l.list[i]
		iloc = binary.BigEndian.AppendUint16(iloc, m.id)
		iloc = append(iloc, 0, 0, 0, 1) // data_reference_index 0, extent_count 1
		n := m.size()
		if fieldSize == 8 {
			iloc = binary.BigEndian.AppendUint64(iloc, off)
			iloc = binary.BigEndian.AppendUint64(iloc, n)
		} else {
			iloc = binary.BigEndian.AppendUint32(iloc, uint32(off))
			iloc = binary.BigEndian.AppendUint32(iloc, uint32(n))
		}
		off += n
	}

	// ItemInfoBox with an ItemInfoEntry of version 2 for each item.
	iinf := binary.BigEndian.AppendUint16(fullBox(0, 0), uint16(len(l.list)))
	for i := range l.list {
		m := &l.list[i]
		infe := binary.BigEndian.AppendUint16(fullBox(2, 0), m.id)
		infe = append(infe, 0, 0) // item_protection_index
		infe = append(infe, m.typ...)
		infe = append(infe, m.info...)
		iinf = appendBox(iinf, "infe", infe)
	}

	var ipco []byte
	for _, p := range props {
		ipco = append(ipco, p...)
	}
	var flags uint32
	if len(props) > 0x7f {
		flags = 1
	}
	ids := []uint16{primaryID, l.alpha}
	ipma := binary.BigEndian.AppendUint32(fullBox(0, flags), uint32(len(assocs)))
	for i, as := range assocs {
		ipma = binary.BigEndian.AppendUint16(ipma, ids[i])
		ipma = append(ipma, uint8(len(as)))
		for _, a := range as {
			x := uint16(a.index)
			if flags&1 != 0 {
				if a.essential {
					x |= 0x8000
				}
				ipma = binary.BigEndian.AppendUint16(ipma, x)
			} else {
				if a.essential {
					x |= 0x80
				}
				ipma = append(ipma, uint8(x))
			}
		}
	}
	iprp := appendBox(appendBox(nil, "ipco", ipco), "ipma", ipma)

	// SingleItemTypeReferenceBoxes, each from one item to one other.
	var iref []byte
	ref := func(typ string, from, to uint16) {
		iref = appendBox(iref, typ, []byte{byte(from >> 8), byte(from), 0, 1, byte(to >> 8), byte(to)})
	}
	if l.alpha != 0 {
		// The alpha image refers to the primary item it is auxiliary
		// to, and the primary item to the alpha image it has been
		// premultiplied by (AVIF Sections 4.1 and 9.1.2).
		ref("auxl", l.alpha, primaryID)
		if f.Premultiplied {
			ref("prem", primaryID, l.alpha)
		}
	}
	// A metadata item describes the primary item (ISO/IEC 23008-12,
	// Annex A).
	for _, id := range []uint16{l.exif, l.xmp} {
		if id != 0 {
			ref("cdsc", id, primaryID)
		}
	}

	parts := [][]byte{
		fullBox(0, 0),
		appendBox(nil, "hdlr", hdlr),
		appendBox(nil, "pitm", pitm),
		appendBox(nil, "iloc", iloc),
		appendBox(nil, "iinf", iinf),
	}
	if iref != nil {
		parts = append(parts, appendBox(nil, "iref", fullBox(0, 0), iref))
	}
	parts = append(parts, appendBox(nil, "iprp", iprp))
	return appendBox(dst, "meta", parts...)
}
