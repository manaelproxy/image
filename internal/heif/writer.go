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
	"fmt"
	"io"
	"math"
	"math/bits"
)

// primaryID is the item ID Write gives the primary item. The alpha image,
// the 'tmap' item and the gain map image, and the metadata items, those of
// the File's that it has, take the IDs after it in that order, as libavif
// v1.4.2 numbers them (avifEncoderAddImage in src/write.c).
const primaryID = 1

// The track_IDs that Write gives the colour track and the alpha track of
// a Sequence.
const (
	colorTrackID = 1
	alphaTrackID = 2
)

// item is an item that Write writes: its ID, the fields of its
// ItemInfoEntry after item_type, whether it is hidden, and its data, the
// one extent of size bytes at offset off of the payload of the 'mdat' box.
type item struct {
	id        uint16
	typ       string
	info      []byte
	hidden    bool
	off, size uint64
}

// items is the layout of the 'mdat' box of a File: data, whose
// concatenation is its payload, and size, their size together; the
// items, the primary item's first, and the IDs of the alpha image, of the
// 'tmap' item and the gain map image, and of the metadata items, 0 for
// those the File does not have; and for a Sequence the offsets in the
// payload of the chunk of each track.
type items struct {
	list             []item
	alpha, exif, xmp uint16
	tmap, gainMap    uint16
	data             [][]byte
	size             uint64
	colorChunk       uint64
	alphaChunk       uint64
}

// put appends data to the payload of the 'mdat' box, and returns the
// offset in it of the first.
func (l *items) put(data ...[]byte) uint64 {
	off := l.size
	for _, d := range data {
		l.data = append(l.data, d)
		l.size += uint64(len(d))
	}
	return off
}

// add adds an item of the type typ whose data is size bytes at off,
// and returns its ID.
func (l *items) add(typ string, info []byte, off, size uint64) uint16 {
	id := uint16(len(l.list) + 1)
	l.list = append(l.list, item{id: id, typ: typ, info: info, off: off, size: size})
	return id
}

// layout returns the items of f. An image item is named "" (ISO/IEC
// 23008-12, ItemInfoEntry). The image items of a File without a
// Sequence hold their data, the primary item's first. With a Sequence,
// the samples of the colour track come first and then those of the alpha
// track, each track in one chunk, and the image items take the data of
// the first sample of each, as AVIF Section 6.3 expects of the image
// item of a sequence file. The 'tmap' item and the gain map image follow
// them, the gain map hidden, as AVIF Section 4.2.2 says it should be; the
// data of the 'tmap' item is its 8-bit version, 0, and the gain map
// metadata, as libavif writes it (avifWriteToneMappedImagePayload in
// src/write.c). The metadata items, whose data follows, are
// those of ISO/IEC 23008-12, Annex A, which AVIF Section 2.3 refers to:
// an 'Exif' item whose data is an ExifDataBlock, the Exif behind an
// exif_tiff_header_offset of 0, since Metadata.Exif starts at its TIFF
// header, and a 'mime' item of content_type XMPContentType without a
// content_encoding, whose data is the XMP as it is.
func layout(f *File) *items {
	l := new(items)
	samples := func(tr *Track) uint64 {
		off := l.size
		for _, s := range tr.Samples {
			l.put(s.Data)
		}
		return off
	}
	if s := f.Sequence; s != nil {
		l.colorChunk = samples(&s.Color)
		l.add("av01", []byte{0}, l.colorChunk, uint64(len(f.Primary.Data)))
		if s.Alpha != nil {
			l.alphaChunk = samples(s.Alpha)
			l.alpha = l.add("av01", []byte{0}, l.alphaChunk, uint64(len(f.Alpha.Data)))
		}
	} else {
		l.add("av01", []byte{0}, l.put(f.Primary.Data), uint64(len(f.Primary.Data)))
		if f.Alpha != nil {
			l.alpha = l.add("av01", []byte{0}, l.put(f.Alpha.Data), uint64(len(f.Alpha.Data)))
		}
	}
	if g := f.GainMap; g != nil {
		l.tmap = l.add("tmap", []byte{0}, l.put([]byte{0}, g.Metadata), 1+uint64(len(g.Metadata)))
		l.gainMap = l.add("av01", []byte{0}, l.put(g.Image.Data), uint64(len(g.Image.Data)))
		l.list[len(l.list)-1].hidden = true
	}
	if md := &f.Metadata; len(md.Exif) != 0 {
		l.exif = l.add("Exif", []byte{0}, l.put([]byte{0, 0, 0, 0}, md.Exif), 4+uint64(len(md.Exif)))
	}
	if md := &f.Metadata; len(md.XMP) != 0 {
		l.xmp = l.add("mime", []byte("\x00"+XMPContentType+"\x00"), l.put(md.XMP), uint64(len(md.XMP)))
	}
	return l
}

// Write writes f to w as an AVIF file: an 'ftyp' box, a 'meta' box with
// the boxes AVIF Section 9.1.1 requires for each item, for a Sequence a
// 'moov' box, and an 'mdat' box with the item data and the samples, each
// item in one extent. The metadata of f is written as Read returns it:
// the ICC profile in a 'colr' property of colour_type 'prof' of the
// primary item, beside its 'nclx' property, and the Exif and XMP in
// metadata items that a 'cdsc' reference links to the primary item,
// after the image items. It checks f before writing anything, and
// returns a FormatError or UnsupportedError for a File that Read would
// not return, or whose image items have no data, and an UnsupportedError
// for a grid, which Write does not write. An error from w is
// returned as is, and no further writes are made after it.
//
// A File with a Sequence is written as a sequence file, with a 'moov'
// box that holds a track for each sequence, as movie.appendTrack
// describes, and whose primary item and alpha image are the first frame of
// the sequence, as AVIF Section 6.3 expects: their data is the first
// sample of the colour track and of the alpha track, which Write writes
// once for both, so Primary.Data and Alpha.Data must equal those
// samples, and the File has an alpha image and is premultiplied exactly
// when the Sequence is. The ICC profile is written in the sample entry
// of the colour track too, where Read takes it from.
//
// A File with a GainMap is written as libavif v1.4.2 writes a gain map
// (avifEncoderAddImage, avifWriteAltrGroup and avifRWStreamWriteProperties
// in src/write.c), so that Read returns it WithGainMap: the 'ftyp' box
// lists the 'tmap' brand too; a 'tmap' item, whose 'dimg' inputs are the
// primary item and then the gain map image, carries the 'ispe' property
// of the primary item and the colour properties of GainMap, its Color,
// ICCProfile, MasteringDisplay and ContentLightLevel, and no 'av1C'; the
// gain map image has the properties of an image item, without the ICC
// profile of the primary item; and an 'altr' entity group (AVIF Section
// 5.1) in a 'grpl' box lists the 'tmap' item and then the primary item, so
// that a reader that knows the 'tmap' item prefers it. Write checks the
// GainMap as Read would read it: an AV1 image item, not a grid, with data,
// and Metadata and an ICCProfile of at most MaxMetadataSize bytes each. A
// Sequence with a GainMap returns an UnsupportedError, since Read does not
// read a gain map from a sequence file.
func Write(w io.Writer, f *File) error {
	if f.Primary.Grid != nil || f.Alpha != nil && f.Alpha.Grid != nil || f.GainMap != nil && f.GainMap.Image.Grid != nil {
		return UnsupportedError("grid derived image")
	}
	if err := checkFile(f); err != nil {
		return err
	}
	if err := f.Metadata.Check(); err != nil {
		return err
	}
	if len(f.Primary.Data) == 0 || f.Alpha != nil && len(f.Alpha.Data) == 0 {
		return FormatError("item without data")
	}
	if err := checkGainMap(f); err != nil {
		return err
	}
	var mv *movie
	if f.Sequence != nil {
		var err error
		if mv, err = newMovie(f); err != nil {
			return err
		}
	}
	l := layout(f)

	head := appendFileType(nil, f)
	props, assocs := itemProperties(f, l)
	// The offsets of the item data and of the chunks depend on the
	// sizes of the 'meta' and 'moov' boxes, which depend on the size of
	// their offset fields: the boxes are laid out with 32-bit fields
	// first, and again with 64-bit ones if an offset or length does not
	// fit.
	mdatHeader := uint64(boxHeaderSize)
	if boxHeaderSize+l.size > math.MaxUint32 {
		mdatHeader = 16
	}
	var meta, moov []byte
	for _, fieldSize := range []int{4, 8} {
		meta = appendMeta(nil, f, l, props, assocs, fieldSize, 0)
		moov = mv.append(nil, l, fieldSize, 0)
		start := uint64(len(head)) + uint64(len(meta)) + uint64(len(moov)) + mdatHeader
		if fieldSize == 8 || start+l.size <= math.MaxUint32 {
			meta = appendMeta(nil, f, l, props, assocs, fieldSize, start)
			moov = mv.append(nil, l, fieldSize, start)
			break
		}
	}
	head = append(head, meta...)
	head = append(head, moov...)
	if mdatHeader == 16 {
		head = binary.BigEndian.AppendUint32(head, 1)
		head = append(head, "mdat"...)
		head = binary.BigEndian.AppendUint64(head, mdatHeader+l.size)
	} else {
		head = binary.BigEndian.AppendUint32(head, uint32(mdatHeader+l.size))
		head = append(head, "mdat"...)
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	for _, d := range l.data {
		if _, err := w.Write(d); err != nil {
			return err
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

// appendFileType appends the 'ftyp' box of f. A still file has the
// 'avif' brand of AVIF Section 6.2 as the major brand, and as compatible
// brands 'avif', 'mif1' and 'miaf', which Section 7 requires. A sequence
// file has the 'avis' brand of Section 6.3 as the major brand, and as
// compatible brands 'avif', for its image item, 'avis', 'msf1' and
// 'miaf', as Section 8.2 lists them for a file of a 'pict' track, and
// 'mif1'; and 'avio' too when every sample of the colour track is a sync
// sample, which Section 6.3 says the brand should then be used for,
// since the primary item is then the first of them, which starts with a
// key frame. Either has the profile brand of Section 8 that the primary
// item conforms to: 'MA1B' for the Main profile at level 5.1 or lower
// (Section 8.2), and 'MA1A' for the High profile at level 6.0 or lower
// (Section 8.3). In a sequence file, the colour track must conform to it
// too, in the same profile, and Section 8.3 requires level 5.1 or lower
// of a sequence in the High profile, so both are held to 5.1 there. A
// level index is 4 × (X − 2) + Y for level X.Y,
// so 5.1 is 13 and 6.0 is 16. The alpha image and the alpha track do not
// change the brand: Section 8.1 allows an auxiliary image that the
// profile does not. Nor does a gain map image, since Section 8.1 asks of a
// profile only that it enable decoding of the primary item. A still file
// with a gain map lists the 'tmap' brand last, as libavif v1.4.2 lists it
// (avifEncoderFinish in src/write.c).
func appendFileType(dst []byte, f *File) []byte {
	c := &f.Primary.Config
	var brands []byte
	if s := f.Sequence; s != nil {
		brands = []byte("avis\x00\x00\x00\x00avifavis")
		intra := true
		for _, sm := range s.Color.Samples {
			intra = intra && sm.Sync
		}
		if intra {
			brands = append(brands, "avio"...)
		}
		brands = append(brands, "msf1miafmif1"...)
		sc := &s.Color.Config
		if sc.SeqProfile == c.SeqProfile && max(sc.SeqLevelIdx0, c.SeqLevelIdx0) <= 13 {
			switch c.SeqProfile {
			case 0:
				brands = append(brands, "MA1B"...)
			case 1:
				brands = append(brands, "MA1A"...)
			}
		}
		return appendBox(dst, "ftyp", brands)
	}
	brands = []byte("avif\x00\x00\x00\x00avifmif1miaf")
	switch {
	case c.SeqProfile == 0 && c.SeqLevelIdx0 <= 13:
		brands = append(brands, "MA1B"...)
	case c.SeqProfile == 1 && c.SeqLevelIdx0 <= 16:
		brands = append(brands, "MA1A"...)
	}
	if f.GainMap != nil {
		brands = append(brands, "tmap"...)
	}
	return appendBox(dst, "ftyp", brands)
}

// itemAssociation is a property of an item, by its index into props.
type itemAssociation struct {
	index     int
	essential bool
}

// itemAssociations are the properties of the item of ID id.
type itemAssociations struct {
	id   uint16
	list []itemAssociation
}

// The kinds of image item whose properties itemProperties writes.
const (
	primaryImage = iota
	alphaImage
	gainMapImage
)

// itemProperties returns the properties of the image items of f, whose
// IDs l gives, each distinct property once, and the associations of each
// image item, the primary item's first; the metadata items have none.
// 'av1C' is marked essential, as AVIF Section 2.2.1 recommends, and so are
// the transformative properties, which a reader must not ignore.
func itemProperties(f *File, l *items) (props [][]byte, assocs []itemAssociations) {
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
	ispe := func(as []itemAssociation, m *Image) []itemAssociation {
		p := binary.BigEndian.AppendUint32(fullBox(0, 0), m.Width)
		p = binary.BigEndian.AppendUint32(p, m.Height)
		return add(as, appendBox(nil, "ispe", p), false)
	}
	hdr := func(as []itemAssociation, d *MasteringDisplay, c *ContentLightLevel) []itemAssociation {
		if d != nil {
			as = add(as, appendBox(nil, "mdcv", appendMDCV(nil, d)), false)
		}
		if c != nil {
			p := binary.BigEndian.AppendUint16(nil, c.MaxCLL)
			as = add(as, appendBox(nil, "clli", binary.BigEndian.AppendUint16(p, c.MaxFALL)), false)
		}
		return as
	}
	image := func(m *Image, kind int) []itemAssociation {
		as := ispe(nil, m)
		pixi := append(fullBox(0, 0), uint8(m.Config.NumPlanes()))
		for range m.Config.NumPlanes() {
			pixi = append(pixi, uint8(m.Config.BitDepth()))
		}
		as = add(as, appendBox(nil, "pixi", pixi), false)
		as = add(as, appendBox(nil, "av1C", appendAV1Config(nil, &m.Config)), true)
		if m.Color != nil {
			as = add(as, appendBox(nil, "colr", appendNCLX(nil, m.Color)), false)
		}
		// The ICC profile is the primary item's: the alpha image has
		// none, since AVIF Section 4.1 says its 'colr' property should be
		// omitted, and the gain map image none, since its samples are
		// not colours.
		if icc := f.Metadata.ICCProfile; kind == primaryImage && len(icc) != 0 {
			as = add(as, appendBox(nil, "colr", []byte("prof"), icc), false)
		}
		as = hdr(as, m.MasteringDisplay, m.ContentLightLevel)
		if kind == alphaImage {
			auxC := append(fullBox(0, 0), AlphaAuxType+"\x00"...)
			as = add(as, appendBox(nil, "auxC", auxC), false)
		}
		for i := range m.Transforms {
			as = add(as, appendTransform(nil, &m.Transforms[i]), true)
		}
		return as
	}
	assocs = append(assocs, itemAssociations{primaryID, image(&f.Primary, primaryImage)})
	if f.Alpha != nil {
		assocs = append(assocs, itemAssociations{l.alpha, image(f.Alpha, alphaImage)})
	}
	if g := f.GainMap; g != nil {
		// The 'tmap' item has the size of the primary item, the image it
		// derives, and the colour properties of the alternate rendition,
		// but no 'pixi' property, which libavif writes only when it is
		// given the bit depth and channels of that rendition.
		as := ispe(nil, &f.Primary)
		if g.Color != nil {
			as = add(as, appendBox(nil, "colr", appendNCLX(nil, g.Color)), false)
		}
		if len(g.ICCProfile) != 0 {
			as = add(as, appendBox(nil, "colr", []byte("prof"), g.ICCProfile), false)
		}
		as = hdr(as, g.MasteringDisplay, g.ContentLightLevel)
		assocs = append(assocs, itemAssociations{l.tmap, as}, itemAssociations{l.gainMap, image(&g.Image, gainMapImage)})
	}
	return props, assocs
}

// checkGainMap reports a GainMap of f that Read would not return, or that
// Write does not write, as Write describes.
func checkGainMap(f *File) error {
	g := f.GainMap
	if g == nil {
		return nil
	}
	if f.Sequence != nil {
		return UnsupportedError("gain map of an image sequence")
	}
	if err := checkImage(&g.Image, false); err != nil {
		return err
	}
	if len(g.Image.Data) == 0 {
		return FormatError("gain map image without data")
	}
	if len(g.Metadata) > MaxMetadataSize {
		return UnsupportedError(fmt.Sprintf("gain map metadata of %d bytes, more than %d", len(g.Metadata), MaxMetadataSize))
	}
	if len(g.ICCProfile) > MaxMetadataSize {
		return UnsupportedError(fmt.Sprintf("ICC profile of the alternate rendition of %d bytes, more than %d", len(g.ICCProfile), MaxMetadataSize))
	}
	return nil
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
func appendMeta(dst []byte, f *File, l *items, props [][]byte, assocs []itemAssociations, fieldSize int, start uint64) []byte {
	// HandlerBox with handler_type 'pict' and an empty name.
	hdlr := append(fullBox(0, 0), 0, 0, 0, 0, 'p', 'i', 'c', 't')
	hdlr = append(hdlr, make([]byte, 13)...)

	pitm := binary.BigEndian.AppendUint16(fullBox(0, 0), primaryID)

	// ItemLocationBox, version 0, without base offsets.
	iloc := append(fullBox(0, 0), byte(fieldSize<<4|fieldSize), 0)
	iloc = binary.BigEndian.AppendUint16(iloc, uint16(len(l.list)))
	for i := range l.list {
		m := &l.list[i]
		iloc = binary.BigEndian.AppendUint16(iloc, m.id)
		iloc = append(iloc, 0, 0, 0, 1) // data_reference_index 0, extent_count 1
		iloc = appendUint(iloc, fieldSize, start+m.off)
		iloc = appendUint(iloc, fieldSize, m.size)
	}

	// ItemInfoBox with an ItemInfoEntry of version 2 for each item.
	iinf := binary.BigEndian.AppendUint16(fullBox(0, 0), uint16(len(l.list)))
	for i := range l.list {
		m := &l.list[i]
		var flags uint32
		if m.hidden {
			// A hidden image item (ISO/IEC 23008-12, Section 6.4.2).
			flags = 1
		}
		infe := binary.BigEndian.AppendUint16(fullBox(2, flags), m.id)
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
	ipma := binary.BigEndian.AppendUint32(fullBox(0, flags), uint32(len(assocs)))
	for _, as := range assocs {
		ipma = binary.BigEndian.AppendUint16(ipma, as.id)
		ipma = append(ipma, uint8(len(as.list)))
		for _, a := range as.list {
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

	// SingleItemTypeReferenceBoxes, each from one item to others.
	var iref []byte
	ref := func(typ string, from uint16, to ...uint16) {
		p := binary.BigEndian.AppendUint16(nil, from)
		p = binary.BigEndian.AppendUint16(p, uint16(len(to)))
		for _, id := range to {
			p = binary.BigEndian.AppendUint16(p, id)
		}
		iref = appendBox(iref, typ, p)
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
	if l.tmap != 0 {
		// The inputs of the 'tmap' item, the base image and then the
		// gain map, in one reference (avifEncoderAddImage in
		// src/write.c).
		ref("dimg", l.tmap, primaryID, l.gainMap)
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
	if l.tmap != 0 {
		// A GroupsListBox (ISO/IEC 14496-12, Section 8.18.3) of one
		// 'altr' entity group, which lists the 'tmap' item, the preferred
		// alternative, before the primary item, with a group_id after
		// every item ID, which it may not equal, as libavif writes it
		// (avifWriteAltrGroup in src/write.c).
		altr := binary.BigEndian.AppendUint32(fullBox(0, 0), uint32(len(l.list))+1)
		altr = binary.BigEndian.AppendUint32(altr, 2)
		altr = binary.BigEndian.AppendUint32(altr, uint32(l.tmap))
		altr = binary.BigEndian.AppendUint32(altr, primaryID)
		parts = append(parts, appendBox(nil, "grpl", appendBox(nil, "altr", altr)))
	}
	return appendBox(dst, "meta", parts...)
}

// appendUint appends v as a field of n bytes, 4 or 8.
func appendUint(dst []byte, n int, v uint64) []byte {
	if n == 8 {
		return binary.BigEndian.AppendUint64(dst, v)
	}
	return binary.BigEndian.AppendUint32(dst, uint32(v))
}

// movie is the 'moov' box of a Sequence that Write writes. The movie
// timescale is that of the colour track, so that the durations of its
// track header and edit list are those of its media.
type movie struct {
	seq *Sequence
	icc []byte
	// segment is the duration of the samples of the colour track, in
	// the movie timescale, which the edit list of each track presents,
	// and duration that of each track, segment repeated LoopCount times,
	// unless indefinite.
	segment, duration uint64
	indefinite        bool
}

// newMovie checks the Sequence of f, which Write writes, as Read would
// read it, and returns its 'moov' box. Besides what Read returns, the
// samples must have data, and the image items of f must be the first
// frame of the Sequence. The loop count is written as an edit list that
// Read reads back as it: the track duration that a LoopCount of n
// repeats the edit list for is n times the segment, which a repeated
// segment of no duration cannot give, and which must be less than the
// 2⁶⁴ − 1 that means an indefinite duration in a 'tkhd' box.
func newMovie(f *File) (*movie, error) {
	s := f.Sequence
	switch {
	case (f.Alpha != nil) != (s.Alpha != nil):
		return nil, FormatError("alpha image and alpha sequence not both present")
	case f.Premultiplied != s.Premultiplied:
		return nil, FormatError("image item and sequence premultiplied differently")
	case s.LoopCount < 0:
		return nil, FormatError("negative loop count")
	}
	if err := checkTrack(&s.Color, false); err != nil {
		return nil, err
	}
	if !bytes.Equal(f.Primary.Data, s.Color.Samples[0].Data) {
		return nil, FormatError("primary item data other than the first sample of the colour track")
	}
	if s.Alpha != nil {
		if err := checkTrack(s.Alpha, true); err != nil {
			return nil, err
		}
		if !bytes.Equal(f.Alpha.Data, s.Alpha.Samples[0].Data) {
			return nil, FormatError("alpha image data other than the first sample of the alpha track")
		}
	}
	if err := checkSequence(s); err != nil {
		return nil, err
	}
	m := &movie{seq: s, icc: f.Metadata.ICCProfile}
	// At most MaxSamples durations of 32 bits each, so the sum fits in
	// 64 bits.
	for _, sm := range s.Color.Samples {
		m.segment += uint64(sm.Duration)
	}
	switch n := uint64(s.LoopCount); {
	case n == 0:
		m.indefinite = true
	case n == 1:
		m.duration = m.segment
	case m.segment == 0:
		return nil, FormatError("repeated sequence of no duration")
	default:
		hi, lo := bits.Mul64(m.segment, n)
		if hi != 0 || lo == math.MaxUint64 {
			return nil, FormatError("loop count whose track duration a 'tkhd' box cannot hold")
		}
		m.duration = lo
	}
	return m, nil
}

// checkTrack reports a Track that Read would not return, or that has a
// sample without data. alpha checks it as an alpha track. The sample
// entry codes the size in 16-bit fields, so a track of frames wider or
// higher than 65535 cannot be written.
func checkTrack(tr *Track, alpha bool) error {
	switch {
	case tr.Width == 0 || tr.Height == 0:
		return FormatError("image sequence track with a zero dimension")
	case tr.Width > math.MaxUint16 || tr.Height > math.MaxUint16:
		return FormatError("image sequence track wider or higher than 65535")
	case tr.Timescale == 0:
		return FormatError("image sequence track of timescale 0")
	}
	if err := tr.Config.check(); err != nil {
		return err
	}
	if alpha && !tr.Config.Monochrome {
		return FormatError("alpha sequence is not monochrome")
	}
	if alpha && tr.Color != nil {
		return FormatError("alpha sequence with colour information")
	}
	if err := checkSampleCount(uint32(min(len(tr.Samples), MaxSamples+1))); err != nil {
		return err
	}
	for i := range tr.Samples {
		if n := len(tr.Samples[i].Data); n == 0 {
			return FormatError("sample without data")
		} else if uint64(n) > math.MaxUint32 {
			return FormatError("sample larger than an 'stsz' box can hold")
		}
	}
	return nil
}

// appendTimed appends the payload of a FullBox of flags flags that starts
// with creation_time and modification_time, written as 0, then fields,
// then a duration, as 'mvhd', 'tkhd' and 'mdhd' do (ISO/IEC 14496-12,
// Sections 8.2.2, 8.3.2 and 8.4.2): of version 0, with 32-bit times,
// unless d needs 64 bits, or is 2³² − 1, which version 0 reserves for an
// indefinite duration, which indefinite writes.
func appendTimed(dst []byte, flags uint32, d uint64, indefinite bool, fields ...uint32) []byte {
	wide := !indefinite && d >= math.MaxUint32
	if wide {
		dst = append(dst, fullBox(1, flags)...)
		dst = append(dst, make([]byte, 16)...)
	} else {
		dst = append(dst, fullBox(0, flags)...)
		dst = append(dst, make([]byte, 8)...)
	}
	for _, v := range fields {
		dst = binary.BigEndian.AppendUint32(dst, v)
	}
	switch {
	case wide:
		return binary.BigEndian.AppendUint64(dst, d)
	case indefinite:
		return binary.BigEndian.AppendUint32(dst, math.MaxUint32)
	}
	return binary.BigEndian.AppendUint32(dst, uint32(d))
}

// appendMatrix appends the identity matrix of a 'mvhd' or 'tkhd' box.
func appendMatrix(dst []byte) []byte {
	for _, v := range identityMatrix {
		dst = binary.BigEndian.AppendUint32(dst, v)
	}
	return dst
}

// append appends the 'moov' box (ISO/IEC 14496-12, Section 8.2.1) of the
// sequence, whose samples l lays out from offset start of the file on,
// with chunk offsets of fieldSize bytes, or nothing for a nil movie.
// It holds the 'mvhd' box and the 'trak' box of the colour track, then
// that of the alpha track if the sequence has one.
func (m *movie) append(dst []byte, l *items, fieldSize int, start uint64) []byte {
	if m == nil {
		return dst
	}
	s := m.seq
	// MovieHeaderBox: rate 1.0, volume 1.0, reserved, the matrix,
	// pre_defined and next_track_ID.
	mvhd := appendTimed(nil, 0, m.duration, m.indefinite, s.Color.Timescale)
	mvhd = binary.BigEndian.AppendUint32(mvhd, 0x00010000)
	mvhd = binary.BigEndian.AppendUint16(mvhd, 0x0100)
	mvhd = append(mvhd, make([]byte, 10)...)
	mvhd = appendMatrix(mvhd)
	mvhd = append(mvhd, make([]byte, 24)...)
	next := uint32(colorTrackID + 1)
	if s.Alpha != nil {
		next = alphaTrackID + 1
	}
	mvhd = binary.BigEndian.AppendUint32(mvhd, next)
	p := appendBox(nil, "mvhd", mvhd)
	p = m.appendTrack(p, &s.Color, false, fieldSize, start+l.colorChunk)
	if s.Alpha != nil {
		p = m.appendTrack(p, s.Alpha, true, fieldSize, start+l.alphaChunk)
	}
	return appendBox(dst, "moov", p)
}

// appendTrack appends the 'trak' box (ISO/IEC 14496-12, Section 8.3.1)
// of tr, the alpha track if alpha, whose samples are one chunk at offset
// off of the file, with a chunk offset of fieldSize bytes.
//
// Its 'tkhd' box has the identity matrix and the size of the frames,
// track_enabled and, for the colour track, track_in_movie set: the alpha
// track is presented only with the colour track. The alpha track refers
// to the colour track by an 'auxl' track reference, and the colour track
// to the alpha track by a 'prem' one if it is premultiplied, as AVIF
// Section 4.1 links them, and Read reads them. Each has an edit list of
// one edit of its whole media, from its start at the normal rate,
// repeated for LoopCount 0 or more than 1 by bit 0 of the flags of the
// 'elst' box, over the duration of the track header (ISO/IEC 14496-12,
// Section 8.6.6), which is indefinite for 0. Its media has the handler
// type 'pict' for the colour track, as AVIF Section 3 requires, and
// 'auxv' for the alpha track, and the sample table holds one sample
// entry, as Section 3 requires too.
func (m *movie) appendTrack(dst []byte, tr *Track, alpha bool, fieldSize int, off uint64) []byte {
	s := m.seq
	id, flags, handler := uint32(colorTrackID), uint32(3), "pict"
	if alpha {
		id, flags, handler = alphaTrackID, 1, "auxv"
	}
	tkhd := appendTimed(nil, flags, m.duration, m.indefinite, id, 0)
	// reserved, layer, alternate_group, volume, reserved.
	tkhd = append(tkhd, make([]byte, 16)...)
	tkhd = appendMatrix(tkhd)
	tkhd = binary.BigEndian.AppendUint32(tkhd, tr.Width<<16)
	tkhd = binary.BigEndian.AppendUint32(tkhd, tr.Height<<16)
	p := appendBox(nil, "tkhd", tkhd)

	switch {
	case alpha:
		p = appendBox(p, "tref", appendBox(nil, "auxl", binary.BigEndian.AppendUint32(nil, colorTrackID)))
	case s.Premultiplied:
		p = appendBox(p, "tref", appendBox(nil, "prem", binary.BigEndian.AppendUint32(nil, alphaTrackID)))
	}

	// EditListBox: one entry of segment_duration, media_time 0 and
	// media_rate 1.0.
	var elstFlags uint32
	if s.LoopCount != 1 {
		elstFlags = 1
	}
	var elst []byte
	if m.segment > math.MaxUint32 {
		elst = append(fullBox(1, elstFlags), 0, 0, 0, 1)
		elst = binary.BigEndian.AppendUint64(elst, m.segment)
		elst = binary.BigEndian.AppendUint64(elst, 0)
	} else {
		elst = append(fullBox(0, elstFlags), 0, 0, 0, 1)
		elst = binary.BigEndian.AppendUint32(elst, uint32(m.segment))
		elst = binary.BigEndian.AppendUint32(elst, 0)
	}
	elst = binary.BigEndian.AppendUint32(elst, 0x00010000)
	p = appendBox(p, "edts", appendBox(nil, "elst", elst))

	var media uint64
	for _, sm := range tr.Samples {
		media += uint64(sm.Duration)
	}
	// MediaHeaderBox with the language 'und' of ISO 639-2/T, packed in
	// three 5-bit letters.
	mdhd := appendTimed(nil, 0, media, false, tr.Timescale)
	mdhd = append(mdhd, 0x55, 0xc4, 0, 0)
	// HandlerBox with an empty name.
	hdlr := append(fullBox(0, 0), 0, 0, 0, 0)
	hdlr = append(hdlr, handler...)
	hdlr = append(hdlr, make([]byte, 13)...)
	// VideoMediaHeaderBox: graphicsmode copy and opcolor 0.
	vmhd := append(fullBox(0, 1), make([]byte, 8)...)
	// DataReferenceBox of one 'url ' entry with the flag that says the
	// media data is in this file.
	dref := binary.BigEndian.AppendUint32(fullBox(0, 0), 1)
	dref = appendBox(dref, "url ", fullBox(0, 1))
	minf := appendBox(nil, "vmhd", vmhd)
	minf = appendBox(minf, "dinf", appendBox(nil, "dref", dref))
	minf = appendBox(minf, "stbl", m.sampleTable(tr, alpha, fieldSize, off))
	mdia := appendBox(nil, "mdhd", mdhd)
	mdia = appendBox(mdia, "hdlr", hdlr)
	mdia = appendBox(mdia, "minf", minf)
	p = appendBox(p, "mdia", mdia)
	return appendBox(dst, "trak", p)
}

// compressorName is the compressorname of an AV1 sample entry that
// AV1-ISOBMFF Section 2.2.4 recommends: its length, 10, then "AOM
// Coding", in the 32 bytes of the field.
var compressorName = [32]byte{10, 'A', 'O', 'M', ' ', 'C', 'o', 'd', 'i', 'n', 'g'}

// sampleTable returns the payload of the 'stbl' box (ISO/IEC
// 14496-12, Section 8.5.1) of tr, the alpha track if alpha, whose
// samples are one chunk at offset off of the file: its one sample entry,
// their durations, in runs of equal ones, its sync samples unless every
// sample is one, its one chunk, the size of each sample, and the offset
// of the chunk, in an 'stco' box, or a 'co64' box for a fieldSize of 8.
//
// The sample entry is an AV1SampleEntry (AV1-ISOBMFF, Section 2.2) of the
// size of the frames, with the compressorname that Section 2.2.4
// recommends, the 'av1C' box, and for the colour track its 'nclx' colour
// information and the ICC profile, each in a 'colr' box (ISO/IEC
// 14496-12, ColourInformationBox), which Section 2.3.4 recommends and
// Read reads; the alpha track has an 'auxi' box (ISO/IEC 23008-12,
// AuxiliaryTypeInfoBox) of the alpha aux_track_type of AVIF Section 4.1,
// and no 'colr' box, which that section says should be omitted.
func (m *movie) sampleTable(tr *Track, alpha bool, fieldSize int, off uint64) []byte {
	// VisualSampleEntry: reserved, data_reference_index 1, pre_defined
	// and reserved, width, height, horizresolution and vertresolution
	// of 72 dpi, reserved, frame_count 1, compressorname, depth 24 and
	// pre_defined −1.
	entry := append(make([]byte, 6), 0, 1)
	entry = append(entry, make([]byte, 16)...)
	entry = binary.BigEndian.AppendUint16(entry, uint16(tr.Width))
	entry = binary.BigEndian.AppendUint16(entry, uint16(tr.Height))
	entry = binary.BigEndian.AppendUint32(entry, 0x00480000)
	entry = binary.BigEndian.AppendUint32(entry, 0x00480000)
	entry = append(entry, 0, 0, 0, 0, 0, 1)
	entry = append(entry, compressorName[:]...)
	entry = append(entry, 0, 0x18, 0xff, 0xff)
	entry = appendBox(entry, "av1C", appendAV1Config(nil, &tr.Config))
	if alpha {
		entry = appendBox(entry, "auxi", fullBox(0, 0), []byte(AlphaAuxType+"\x00"))
	} else {
		if tr.Color != nil {
			entry = appendBox(entry, "colr", appendNCLX(nil, tr.Color))
		}
		if len(m.icc) != 0 {
			entry = appendBox(entry, "colr", []byte("prof"), m.icc)
		}
	}
	stsd := binary.BigEndian.AppendUint32(fullBox(0, 0), 1)
	p := appendBox(nil, "stsd", stsd, appendBox(nil, "av01", entry))

	var runs []byte
	var count uint32
	for i, sm := range tr.Samples {
		count++
		if i+1 == len(tr.Samples) || tr.Samples[i+1].Duration != sm.Duration {
			runs = binary.BigEndian.AppendUint32(runs, count)
			runs = binary.BigEndian.AppendUint32(runs, sm.Duration)
			count = 0
		}
	}
	p = appendBox(p, "stts", binary.BigEndian.AppendUint32(fullBox(0, 0), uint32(len(runs)/8)), runs)

	var sync []byte
	for i, sm := range tr.Samples {
		if sm.Sync {
			sync = binary.BigEndian.AppendUint32(sync, uint32(i+1))
		}
	}
	if len(sync)/4 != len(tr.Samples) {
		p = appendBox(p, "stss", binary.BigEndian.AppendUint32(fullBox(0, 0), uint32(len(sync)/4)), sync)
	}

	n := uint32(len(tr.Samples))
	stsc := binary.BigEndian.AppendUint32(fullBox(0, 0), 1)
	stsc = binary.BigEndian.AppendUint32(stsc, 1) // first_chunk
	stsc = binary.BigEndian.AppendUint32(stsc, n) // samples_per_chunk
	stsc = binary.BigEndian.AppendUint32(stsc, 1) // sample_description_index
	p = appendBox(p, "stsc", stsc)

	stsz := binary.BigEndian.AppendUint32(fullBox(0, 0), 0) // sample_size
	stsz = binary.BigEndian.AppendUint32(stsz, n)
	for _, sm := range tr.Samples {
		stsz = binary.BigEndian.AppendUint32(stsz, uint32(len(sm.Data)))
	}
	p = appendBox(p, "stsz", stsz)

	co := binary.BigEndian.AppendUint32(fullBox(0, 0), 1)
	co = appendUint(co, fieldSize, off)
	if fieldSize == 8 {
		return appendBox(p, "co64", co)
	}
	return appendBox(p, "stco", co)
}
