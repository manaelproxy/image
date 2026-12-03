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
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

// maxInt is the largest int, which bounds the size of the file Read can
// keep in memory on a 32-bit platform.
const maxInt = int(^uint(0) >> 1)

// readChunk is the most Read appends to its buffer at once, so that a
// box whose header declares more than the stream holds costs no more
// memory than the stream does.
const readChunk = 1 << 20

// Read reads an AVIF file from r and returns its primary item and the
// item's alpha image, reading as much of it as d says. WithData reads r to
// the end and returns the item data too, and WithMetadata the metadata of
// the primary item besides; HeadersOnly stops after the 'meta' box, does
// not keep the boxes before it, and returns Images whose Data is nil. With
// HeadersOnly, the extents of the items are checked only against an
// 'idat' box, and a 'moov' box after the 'meta' box is not seen, so Read
// may succeed where it would fail with data. Without WithMetadata, the
// metadata items and the ICC profile are not checked, so Read may succeed
// where it would fail with it.
//
// An error from r is returned as is, and a file that ends inside a box,
// before its 'meta' box or before the data of an item returns
// io.ErrUnexpectedEOF.
func Read(r io.Reader, d Detail) (*File, error) {
	data := d >= WithData
	s := scanner{r: r, keep: data}
	var ftyp, meta []byte
	var metaStart, metaEnd int
	seenMeta := false
	for i := 0; ; i++ {
		typ, size, toEOF, err := s.header()
		if err == io.EOF {
			if i == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			return nil, err
		}
		// AVIF Section 9.1.1: the 'ftyp' box is required to appear
		// first.
		if (i == 0) != (typ == cc("ftyp")) {
			if i == 0 {
				return nil, FormatError("file does not start with an 'ftyp' box")
			}
			return nil, FormatError("more than one 'ftyp' box")
		}
		switch typ {
		case cc("ftyp"):
			if ftyp, err = s.payload(size, toEOF, true); err != nil {
				return nil, err
			}
			if err := checkBrands(ftyp); err != nil {
				return nil, err
			}
		case cc("meta"):
			if seenMeta {
				return nil, FormatError("more than one 'meta' box at the file level")
			}
			seenMeta = true
			metaStart = len(s.buf)
			if meta, err = s.payload(size, toEOF, true); err != nil {
				return nil, err
			}
			metaEnd = len(s.buf)
		case cc("moov"):
			return nil, UnsupportedError("image sequence ('moov' box)")
		default:
			if _, err := s.payload(size, toEOF, false); err != nil {
				return nil, err
			}
		}
		if toEOF || (seenMeta && !data) {
			break
		}
	}
	if !seenMeta {
		// The 'meta' box is required, so a file that ends without
		// one is taken to be truncated.
		return nil, io.ErrUnexpectedEOF
	}
	if data {
		// The buffer may have moved since the 'meta' box was read.
		meta = s.buf[metaStart:metaEnd:metaEnd]
	}
	m, err := parseMeta(meta)
	if err != nil {
		return nil, err
	}
	f, err := m.resolve(s.buf, data)
	if err != nil || d < WithMetadata {
		return f, err
	}
	if f.Metadata, err = m.metadata(s.buf); err != nil {
		return nil, err
	}
	return f, nil
}

// checkBrands checks the payload of the 'ftyp' box (ISO/IEC 14496-12,
// FileTypeBox): a major_brand and minor_version followed by
// compatible_brands to the end of the box. The 'avif' brand identifies a
// file whose primary item is an AV1 image item, and 'avis' one with an AV1
// image sequence (AVIF Sections 6.2 and 6.3).
func checkBrands(b []byte) error {
	if len(b) < 8 || len(b)%4 != 0 {
		return FormatError("'ftyp' box size is not 8 plus a multiple of 4")
	}
	var avif bool
	for i := 0; i < len(b); i += 4 {
		if i == 4 {
			continue // minor_version
		}
		switch fourCC(b[i : i+4]) {
		case cc("avif"):
			avif = true
		case cc("avis"):
			return UnsupportedError("image sequence ('avis' brand)")
		}
	}
	if !avif {
		return UnsupportedError("file without the 'avif' brand")
	}
	return nil
}

// scanner reads the boxes at the file level from a stream, keeping the
// whole file in buf when keep is set.
type scanner struct {
	r    io.Reader
	keep bool
	buf  []byte
}

// header reads the header of the next box at the file level (ISO/IEC
// 14496-12, Section 4.2) and returns its type and payload size, or that
// it extends to the end of the file. It returns io.EOF at the end of the
// file before a box.
func (s *scanner) header() (typ fourCC, size uint64, toEOF bool, err error) {
	var h [32]byte
	if err := s.readFull(h[:8], true); err != nil {
		return typ, 0, false, err
	}
	copy(typ[:], h[4:8])
	size = uint64(binary.BigEndian.Uint32(h[:4]))
	header := uint64(boxHeaderSize)
	switch size {
	case 0:
		toEOF = true
	case 1:
		if err := s.readFull(h[8:16], false); err != nil {
			return typ, 0, false, err
		}
		size = binary.BigEndian.Uint64(h[8:16])
		header = 16
	}
	if typ == cc("uuid") {
		if err := s.readFull(h[16:32], false); err != nil {
			return typ, 0, false, err
		}
		header += 16
	}
	if toEOF {
		return typ, 0, true, nil
	}
	if size < header {
		return typ, 0, false, FormatError(typ.String() + " box smaller than its header")
	}
	return typ, size - header, false, nil
}

// readFull fills p from the stream and keeps it. At the end of the stream
// it returns io.EOF if eof allows it and nothing was read, and
// io.ErrUnexpectedEOF otherwise.
func (s *scanner) readFull(p []byte, eof bool) error {
	n, err := io.ReadFull(s.r, p)
	if err == io.EOF && !eof {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return err
	}
	if s.keep {
		if len(s.buf) > maxInt-n {
			return UnsupportedError("file too large for this platform")
		}
		s.buf = append(s.buf, p[:n]...)
	}
	return nil
}

// payload reads a payload of size bytes, or to the end of the file. It
// returns the payload when want is set and otherwise discards it, unless
// the scanner keeps the whole file.
func (s *scanner) payload(size uint64, toEOF, want bool) ([]byte, error) {
	if !s.keep && !want {
		var err error
		if toEOF {
			_, err = io.Copy(io.Discard, s.r)
		} else {
			var n int64
			n, err = io.CopyN(io.Discard, s.r, int64(min(size, math.MaxInt64)))
			if err == io.EOF || (err == nil && uint64(n) < size) {
				err = io.ErrUnexpectedEOF
			}
		}
		return nil, err
	}
	var dst []byte
	if s.keep {
		dst = s.buf
	}
	start := len(dst)
	for toEOF || uint64(len(dst)-start) < size {
		n := readChunk
		if !toEOF {
			n = int(min(uint64(n), size-uint64(len(dst)-start)))
		}
		if len(dst) > maxInt-n {
			return nil, UnsupportedError("file too large for this platform")
		}
		dst = append(dst, make([]byte, n)...)
		m, err := io.ReadFull(s.r, dst[len(dst)-n:])
		dst = dst[:len(dst)-n+m]
		if toEOF && (err == io.EOF || err == io.ErrUnexpectedEOF) {
			break
		}
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return nil, err
		}
	}
	if s.keep {
		s.buf = dst
	}
	return dst[start:len(dst):len(dst)], nil
}

// meta is what the 'meta' box says about the items of the file.
type meta struct {
	primary uint32
	infos   map[uint32]itemInfo
	order   []uint32 // the items of infos in the order of 'iinf'

	locs    map[uint32]location
	props   []box
	assocs  map[uint32][]association
	auxl    []reference
	prem    []reference
	cdsc    []reference
	idat    []byte
	hasIdat bool
}

// itemInfo is an ItemInfoEntry (ISO/IEC 14496-12, Section 8.11.6), with
// the fields after item_type, which depend on it, left unparsed until the
// item is used.
type itemInfo struct {
	typ       fourCC
	version   uint8
	protected bool
	hidden    bool
	rest      []byte
}

// location is an item's entry in the ItemLocationBox, with its extents
// left unparsed until the item is used.
type location struct {
	method                    uint8
	dataRef                   uint16
	base                      uint64
	idxSize, offSize, lenSize int
	count                     int
	extents                   []byte
}

// association is one entry of an ItemPropertyAssociationBox: a 1-based
// index into the ItemPropertyContainerBox, 0 meaning none.
type association struct {
	index     uint16
	essential bool
}

// reference is a SingleItemTypeReferenceBox (ISO/IEC 14496-12, Section
// 8.11.12).
type reference struct {
	from uint32
	to   []uint32
}

// parseMeta parses the payload of the file-level 'meta' box (ISO/IEC
// 14496-12, MetaBox), keeping what the items need. AVIF Section 9.1.1
// requires 'hdlr', 'pitm', 'iloc', 'iinf' and 'iprp' in it.
func parseMeta(b []byte) (*meta, error) {
	c := cursor{b: b}
	if v, _ := c.fullBox(); c.short {
		return nil, FormatError("'meta' box too short")
	} else if v != 0 {
		return nil, UnsupportedError("'meta' box version")
	}
	boxes, err := children(c.b)
	if err != nil {
		return nil, err
	}
	m := &meta{
		infos:  make(map[uint32]itemInfo),
		locs:   make(map[uint32]location),
		assocs: make(map[uint32][]association),
	}
	seen := make(map[fourCC]bool)
	for _, bx := range boxes {
		switch bx.typ {
		case cc("hdlr"), cc("pitm"), cc("iloc"), cc("iinf"), cc("iref"), cc("iprp"), cc("idat"):
		default:
			continue
		}
		if seen[bx.typ] {
			return nil, FormatError("more than one " + bx.typ.String() + " box in 'meta'")
		}
		seen[bx.typ] = true
		var err error
		switch bx.typ {
		case cc("hdlr"):
			err = parseHandler(bx.payload)
		case cc("pitm"):
			err = m.parsePrimary(bx.payload)
		case cc("iloc"):
			err = m.parseLocations(bx.payload)
		case cc("iinf"):
			err = m.parseInfos(bx.payload)
		case cc("iref"):
			err = m.parseReferences(bx.payload)
		case cc("iprp"):
			err = m.parseProperties(bx.payload)
		case cc("idat"):
			m.idat, m.hasIdat = bx.payload, true
		}
		if err != nil {
			return nil, err
		}
	}
	for _, t := range []string{"hdlr", "pitm", "iloc", "iinf", "iprp"} {
		if !seen[cc(t)] {
			return nil, FormatError("no '" + t + "' box in 'meta'")
		}
	}
	return m, nil
}

// parseHandler checks a HandlerBox (ISO/IEC 14496-12, Section 8.4.3):
// HEIF identifies the 'meta' box of an image collection by the handler
// type 'pict'.
func parseHandler(b []byte) error {
	c := cursor{b: b}
	v, _ := c.fullBox()
	c.u32() // pre_defined
	typ := c.fourCC()
	if c.short {
		return FormatError("'hdlr' box too short")
	}
	if v != 0 {
		return UnsupportedError("'hdlr' box version")
	}
	if typ != cc("pict") {
		return FormatError("'meta' handler_type is not 'pict'")
	}
	return nil
}

// parsePrimary parses a PrimaryItemBox (ISO/IEC 14496-12, Section
// 8.11.4).
func (m *meta) parsePrimary(b []byte) error {
	c := cursor{b: b}
	switch v, _ := c.fullBox(); v {
	case 0:
		m.primary = uint32(c.u16())
	case 1:
		m.primary = c.u32()
	default:
		if c.short {
			return FormatError("'pitm' box too short")
		}
		return UnsupportedError("'pitm' box version")
	}
	if c.short {
		return FormatError("'pitm' box too short")
	}
	return nil
}

// parseInfos parses an ItemInfoBox and its ItemInfoEntry boxes (ISO/IEC
// 14496-12, Section 8.11.6). Entries of versions 0 and 1, which have no
// item_type, and of versions after 3 are kept as items that cannot be
// used.
func (m *meta) parseInfos(b []byte) error {
	c := cursor{b: b}
	v, _ := c.fullBox()
	var count uint32
	switch v {
	case 0:
		count = uint32(c.u16())
	case 1:
		count = c.u32()
	default:
		if c.short {
			return FormatError("'iinf' box too short")
		}
		return UnsupportedError("'iinf' box version")
	}
	if c.short {
		return FormatError("'iinf' box too short")
	}
	boxes, err := children(c.b)
	if err != nil {
		return err
	}
	// AVIF Section 9.1.2: readers ignore 'free' and 'skip' boxes, at
	// any level, so they are not entries.
	entries := boxes[:0]
	for _, bx := range boxes {
		if bx.typ != cc("free") && bx.typ != cc("skip") {
			entries = append(entries, bx)
		}
	}
	if uint64(len(entries)) != uint64(count) {
		return FormatError("'iinf' entry_count differs from its number of entries")
	}
	for _, bx := range entries {
		if bx.typ != cc("infe") {
			return FormatError("'iinf' holds a " + bx.typ.String() + " box")
		}
		c := cursor{b: bx.payload}
		v, flags := c.fullBox()
		info := itemInfo{version: v, hidden: flags&1 != 0}
		var id uint32
		if v == 3 {
			id = c.u32()
		} else {
			id = uint32(c.u16())
		}
		info.protected = c.u16() != 0
		if v == 2 || v == 3 {
			info.typ = c.fourCC()
			info.rest = c.b
		}
		if c.short {
			return FormatError("'infe' box too short")
		}
		if _, dup := m.infos[id]; dup {
			return FormatError("more than one 'infe' box for an item")
		}
		m.infos[id] = info
		m.order = append(m.order, id)
	}
	return nil
}

// validFieldSize reports whether n is a size an ItemLocationBox allows
// for its offset, length, base offset and index fields.
func validFieldSize(n int) bool { return n == 0 || n == 4 || n == 8 }

// parseLocations parses an ItemLocationBox (ISO/IEC 14496-12, Section
// 8.11.3). The loop over the items is bounded by the box, since each item
// takes at least 6 bytes.
func (m *meta) parseLocations(b []byte) error {
	c := cursor{b: b}
	v, _ := c.fullBox()
	if v > 2 {
		if c.short {
			return FormatError("'iloc' box too short")
		}
		return UnsupportedError("'iloc' box version")
	}
	sizes := c.u16()
	offSize, lenSize, baseSize := int(sizes>>12), int(sizes>>8&15), int(sizes>>4&15)
	idxSize := 0
	if v >= 1 {
		idxSize = int(sizes & 15)
	}
	if !validFieldSize(offSize) || !validFieldSize(lenSize) || !validFieldSize(baseSize) || !validFieldSize(idxSize) {
		return FormatError("'iloc' field size other than 0, 4 or 8")
	}
	var count uint32
	if v < 2 {
		count = uint32(c.u16())
	} else {
		count = c.u32()
	}
	for i := uint32(0); i < count && !c.short; i++ {
		var id uint32
		if v < 2 {
			id = uint32(c.u16())
		} else {
			id = c.u32()
		}
		var loc location
		if v >= 1 {
			loc.method = uint8(c.u16() & 15)
		}
		loc.dataRef = c.u16()
		loc.base = c.uint(baseSize)
		loc.count = int(c.u16())
		loc.idxSize, loc.offSize, loc.lenSize = idxSize, offSize, lenSize
		loc.extents = c.take(loc.count * (idxSize + offSize + lenSize))
		if c.short {
			break
		}
		if _, dup := m.locs[id]; dup {
			return FormatError("more than one 'iloc' entry for an item")
		}
		m.locs[id] = loc
	}
	if c.short {
		return FormatError("'iloc' box too short")
	}
	return nil
}

// parseReferences parses an ItemReferenceBox (ISO/IEC 14496-12, Section
// 8.11.12), keeping the 'auxl', 'prem' and 'cdsc' references.
func (m *meta) parseReferences(b []byte) error {
	c := cursor{b: b}
	v, _ := c.fullBox()
	if c.short {
		return FormatError("'iref' box too short")
	}
	if v > 1 {
		return UnsupportedError("'iref' box version")
	}
	idSize := 2
	if v == 1 {
		idSize = 4
	}
	boxes, err := children(c.b)
	if err != nil {
		return err
	}
	for _, bx := range boxes {
		var list *[]reference
		switch bx.typ {
		case cc("auxl"):
			list = &m.auxl
		case cc("prem"):
			list = &m.prem
		case cc("cdsc"):
			list = &m.cdsc
		default:
			continue
		}
		c := cursor{b: bx.payload}
		r := reference{from: uint32(c.uint(idSize))}
		ids := c.take(int(c.u16()) * idSize)
		if c.short {
			return FormatError(bx.typ.String() + " reference box too short")
		}
		r.to = make([]uint32, 0, len(ids)/idSize)
		for len(ids) > 0 {
			if idSize == 2 {
				r.to = append(r.to, uint32(binary.BigEndian.Uint16(ids)))
			} else {
				r.to = append(r.to, binary.BigEndian.Uint32(ids))
			}
			ids = ids[idSize:]
		}
		*list = append(*list, r)
	}
	return nil
}

// parseProperties parses an ItemPropertiesBox: one
// ItemPropertyContainerBox, whose boxes are the properties, and the
// ItemPropertyAssociationBoxes (ISO/IEC 14496-12, Section 8.11.14).
func (m *meta) parseProperties(b []byte) error {
	boxes, err := children(b)
	if err != nil {
		return err
	}
	hasContainer := false
	for _, bx := range boxes {
		switch bx.typ {
		case cc("ipco"):
			if hasContainer {
				return FormatError("more than one 'ipco' box")
			}
			hasContainer = true
			if m.props, err = children(bx.payload); err != nil {
				return err
			}
		case cc("ipma"):
			if err := m.parseAssociations(bx.payload); err != nil {
				return err
			}
		}
	}
	if !hasContainer {
		return FormatError("no 'ipco' box in 'iprp'")
	}
	for _, as := range m.assocs {
		for _, a := range as {
			if int(a.index) > len(m.props) {
				return FormatError("'ipma' property_index past the end of 'ipco'")
			}
		}
	}
	return nil
}

// parseAssociations parses an ItemPropertyAssociationBox. Each item may
// appear in only one of them. The loop over the entries is bounded by
// the box, since each entry takes at least 3 bytes.
func (m *meta) parseAssociations(b []byte) error {
	c := cursor{b: b}
	v, flags := c.fullBox()
	if c.short {
		return FormatError("'ipma' box too short")
	}
	if v > 1 {
		return UnsupportedError("'ipma' box version")
	}
	count := c.u32()
	for i := uint32(0); i < count && !c.short; i++ {
		var id uint32
		if v < 1 {
			id = uint32(c.u16())
		} else {
			id = c.u32()
		}
		n := int(c.u8())
		var raw []byte
		if flags&1 != 0 {
			raw = c.take(2 * n)
		} else {
			raw = c.take(n)
		}
		if c.short {
			break
		}
		if _, dup := m.assocs[id]; dup {
			return FormatError("more than one 'ipma' entry for an item")
		}
		as := make([]association, n)
		for j := range as {
			if flags&1 != 0 {
				x := binary.BigEndian.Uint16(raw[2*j:])
				as[j] = association{index: x & 0x7fff, essential: x&0x8000 != 0}
			} else {
				as[j] = association{index: uint16(raw[j] & 0x7f), essential: raw[j]&0x80 != 0}
			}
		}
		m.assocs[id] = as
	}
	if c.short {
		return FormatError("'ipma' box too short")
	}
	return nil
}

// resolve returns the primary item and its alpha image. file is the
// whole file when data is set.
func (m *meta) resolve(file []byte, data bool) (*File, error) {
	if err := m.checkItem(m.primary, "primary item"); err != nil {
		return nil, err
	}
	if m.infos[m.primary].hidden {
		return nil, FormatError("primary item is hidden")
	}
	f := new(File)
	var err error
	if f.Primary, err = m.image(m.primary, false, file, data); err != nil {
		return nil, err
	}
	for _, t := range f.Primary.Transforms {
		if t.Kind == CleanApertureTransform {
			f.Uncropped = m.uncropped(&f.Primary)
		}
	}

	// AVIF Section 4.1: an alpha image is an auxiliary image, linked to
	// its master by an 'auxl' reference from the auxiliary image, with
	// the aux_type of alpha. Each item is inspected once however often
	// it refers to the primary item, and each 'auxC' property is read
	// once however many items share it, so that the work is linear in
	// the size of the 'meta' box.
	var alpha uint32
	found := false
	inspected := make(map[uint32]bool)
	auxTypes := make(map[uint16]string)
	for _, r := range m.auxl {
		if inspected[r.from] || !contains(r.to, m.primary) {
			continue
		}
		inspected[r.from] = true
		t, err := m.auxType(r.from, auxTypes)
		if err != nil {
			return nil, err
		}
		if t != AlphaAuxType {
			continue
		}
		if found {
			return nil, FormatError("more than one alpha image for the primary item")
		}
		alpha, found = r.from, true
	}
	if !found {
		return f, nil
	}
	if err := m.checkItem(alpha, "alpha image"); err != nil {
		return nil, err
	}
	a, err := m.image(alpha, true, file, data)
	if err != nil {
		return nil, err
	}
	f.Alpha = &a
	f.Premultiplied = m.premultiplied(alpha)
	if err := checkFile(f); err != nil {
		return nil, err
	}
	return f, nil
}

// uncropped reports an item other than the primary item that is not
// hidden, has no 'auxC' property and has an 'ispe' property of the size
// of p, which HEIF requires of every image item, so that the item is an
// image of the size of the primary item, coded or derived, and not an
// auxiliary image such as the alpha image. It reads each association
// once, so the work is linear in the size of the 'meta' box.
func (m *meta) uncropped(p *Image) bool {
	for id, info := range m.infos {
		if id == m.primary || info.hidden {
			continue
		}
		var size, aux bool
		for _, a := range m.assocs[id] {
			if a.index == 0 {
				continue
			}
			switch bx := m.props[a.index-1]; bx.typ {
			case cc("auxC"):
				aux = true
			case cc("ispe"):
				c := cursor{b: bx.payload}
				v, _ := c.fullBox()
				w, h := c.u32(), c.u32()
				size = !c.short && v == 0 && w == p.Width && h == p.Height
			}
		}
		if size && !aux {
			return true
		}
	}
	return false
}

// premultiplied reports a 'prem' reference from the primary item to the
// alpha image, which says that the colour values have been multiplied by
// alpha (AVIF Section 9.1.2).
func (m *meta) premultiplied(alpha uint32) bool {
	for _, r := range m.prem {
		if r.from == m.primary && contains(r.to, alpha) {
			return true
		}
	}
	return false
}

func contains(ids []uint32, id uint32) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// checkItem reports an item that Read cannot use as what: one that is
// not an AV1 image item, or is protected.
func (m *meta) checkItem(id uint32, what string) error {
	info, ok := m.infos[id]
	switch {
	case !ok:
		return FormatError(what + " has no 'infe' box")
	case info.version < 2 || info.version > 3:
		return UnsupportedError(what + " with an 'infe' box version other than 2 or 3")
	case info.typ != cc("av01"):
		return UnsupportedError(what + " of type " + info.typ.String())
	case info.protected:
		return UnsupportedError("protected " + what)
	}
	return nil
}

// auxType returns the aux_type of the 'auxC' property of an item, or ""
// if it has none. cache holds the aux_type of the properties read so
// far, by their index.
func (m *meta) auxType(id uint32, cache map[uint16]string) (string, error) {
	for _, a := range m.assocs[id] {
		if a.index == 0 || m.props[a.index-1].typ != cc("auxC") {
			continue
		}
		if t, ok := cache[a.index]; ok {
			return t, nil
		}
		c := cursor{b: m.props[a.index-1].payload}
		if v, _ := c.fullBox(); c.short {
			return "", FormatError("'auxC' box too short")
		} else if v != 0 {
			continue
		}
		t, ok := c.cString()
		if !ok {
			return "", FormatError("'auxC' aux_type is not terminated")
		}
		cache[a.index] = t
		return t, nil
	}
	return "", nil
}

// properties collects the properties of an item as image reads them.
type properties struct {
	ispe, av1C, pixi, nclx, icc, auxC bool
	bits                              []byte
}

// image returns the Image of an AV1 image item, from its properties
// and, with data, its item data.
func (m *meta) image(id uint32, alpha bool, file []byte, data bool) (Image, error) {
	var img Image
	var p properties
	for _, a := range m.assocs[id] {
		if a.index == 0 {
			continue
		}
		bx := m.props[a.index-1]
		ok, err := img.property(&p, bx, alpha)
		if err != nil {
			return Image{}, err
		}
		if !ok && a.essential {
			return Image{}, UnsupportedError("essential property " + bx.typ.String())
		}
	}
	// AVIF Section 9.1.1 requires 'ispe' and 'av1C', and Section 2.2.1
	// that 'pixi', which earlier writers omitted, match 'av1C'.
	switch {
	case !p.ispe:
		return Image{}, FormatError("image item without an 'ispe' property")
	case !p.av1C:
		return Image{}, FormatError("AV1 image item without an 'av1C' property")
	case p.auxC && !alpha:
		return Image{}, FormatError("primary item is an auxiliary image")
	}
	if p.pixi {
		if len(p.bits) != img.Config.NumPlanes() {
			return Image{}, FormatError("'pixi' number of channels differs from 'av1C'")
		}
		for _, b := range p.bits {
			if int(b) != img.Config.BitDepth() {
				return Image{}, FormatError("'pixi' bit depth differs from 'av1C'")
			}
		}
	}
	if err := checkImage(&img, alpha); err != nil {
		return Image{}, err
	}
	var err error
	img.Data, err = m.itemData(id, file, data, math.MaxUint64)
	return img, err
}

// property applies one property box to img, and reports whether it was
// understood. A property of a kind that has already been seen is an
// error, since HEIF allows each kind only once per item.
func (img *Image) property(p *properties, bx box, alpha bool) (bool, error) {
	c := cursor{b: bx.payload}
	short := func() (bool, error) { return false, FormatError(bx.typ.String() + " property too short") }
	once := func(seen *bool) error {
		if *seen {
			return FormatError("more than one " + bx.typ.String() + " property for an item")
		}
		*seen = true
		return nil
	}
	switch bx.typ {
	case cc("ispe"):
		// ISO/IEC 23008-12, ImageSpatialExtentsProperty; AVIF Section
		// 2.2.2.
		if v, _ := c.fullBox(); c.short {
			return short()
		} else if v != 0 {
			return false, nil
		}
		w, h := c.u32(), c.u32()
		if c.short {
			return short()
		}
		if err := once(&p.ispe); err != nil {
			return false, err
		}
		img.Width, img.Height = w, h
	case cc("pixi"):
		// ISO/IEC 23008-12, PixelInformationProperty.
		if v, _ := c.fullBox(); c.short {
			return short()
		} else if v != 0 {
			return false, nil
		}
		bits := c.take(int(c.u8()))
		if c.short {
			return short()
		}
		if err := once(&p.pixi); err != nil {
			return false, err
		}
		p.bits = bits
	case cc("av1C"):
		cfg, ok, err := parseAV1Config(bx.payload)
		if err != nil || !ok {
			return false, err
		}
		if err := once(&p.av1C); err != nil {
			return false, err
		}
		img.Config = cfg
	case cc("colr"):
		// ISO/IEC 14496-12, ColourInformationBox. AVIF Section 4.1:
		// readers ignore the colour information of an alpha image.
		if alpha {
			return true, nil
		}
		switch t := c.fourCC(); t {
		case cc("nclx"):
			var n NCLX
			n.ColourPrimaries, n.TransferCharacteristics, n.MatrixCoefficients = c.u16(), c.u16(), c.u16()
			n.FullRange = c.u8()&0x80 != 0
			if c.short {
				return short()
			}
			if err := once(&p.nclx); err != nil {
				return false, err
			}
			img.Color = &n
		case cc("rICC"), cc("prof"):
			if err := once(&p.icc); err != nil {
				return false, err
			}
		default:
			if c.short {
				return short()
			}
			return false, nil
		}
	case cc("auxC"):
		// ISO/IEC 23008-12, AuxiliaryTypeProperty, which auxType reads.
		if v, _ := c.fullBox(); c.short {
			return short()
		} else if v != 0 {
			return false, nil
		}
		if err := once(&p.auxC); err != nil {
			return false, err
		}
	case cc("clap"):
		var a CleanAperture
		a.WidthN, a.WidthD = c.u32(), c.u32()
		a.HeightN, a.HeightD = c.u32(), c.u32()
		a.HorizOffN, a.HorizOffD = int32(c.u32()), c.u32()
		a.VertOffN, a.VertOffD = int32(c.u32()), c.u32()
		if c.short {
			return short()
		}
		img.Transforms = append(img.Transforms, Transform{Kind: CleanApertureTransform, Aperture: a})
	case cc("irot"):
		// The upper 6 bits are reserved.
		angle := c.u8() & 3
		if c.short {
			return short()
		}
		img.Transforms = append(img.Transforms, Transform{Kind: RotationTransform, Angle: angle})
	case cc("imir"):
		// The upper 7 bits are reserved.
		axis := c.u8() & 1
		if c.short {
			return short()
		}
		img.Transforms = append(img.Transforms, Transform{Kind: MirrorTransform, Axis: axis})
	case cc("pasp"):
		// AVIF Section 9.1.2: a 'pasp' property shall indicate a pixel
		// aspect ratio of 1:1.
		h, v := c.u32(), c.u32()
		if c.short {
			return short()
		}
		if h != v || h == 0 {
			return false, FormatError("'pasp' pixel aspect ratio other than 1:1")
		}
	case cc("clli"), cc("cclv"), cc("mdcv"), cc("amve"), cc("reve"), cc("ndwt"), cc("cmin"), cc("cmex"), cc("a1lx"):
		// Descriptive properties that AVIF Section 9.1.2 lists and
		// that do not change the decoded pixels.
	default:
		return false, nil
	}
	return true, nil
}

// parseAV1Config parses an AV1CodecConfigurationRecord (AV1-ISOBMFF,
// Section 2.3.3), and reports whether its version is one it understands.
func parseAV1Config(b []byte) (AV1Config, bool, error) {
	// Section 2.3.4: marker is 1 and version 1.
	switch {
	case len(b) < 1:
		return AV1Config{}, false, FormatError("'av1C' property too short")
	case b[0]>>7 != 1:
		return AV1Config{}, false, FormatError("'av1C' marker is not 1")
	case b[0]&0x7f != 1:
		return AV1Config{}, false, nil
	case len(b) < 4:
		return AV1Config{}, false, FormatError("'av1C' property too short")
	}
	c := AV1Config{
		SeqProfile:                      b[1] >> 5,
		SeqLevelIdx0:                    b[1] & 31,
		SeqTier0:                        b[2]&0x80 != 0,
		HighBitdepth:                    b[2]&0x40 != 0,
		TwelveBit:                       b[2]&0x20 != 0,
		Monochrome:                      b[2]&0x10 != 0,
		ChromaSubsamplingX:              b[2]&0x08 != 0,
		ChromaSubsamplingY:              b[2]&0x04 != 0,
		ChromaSamplePosition:            b[2] & 3,
		InitialPresentationDelayPresent: b[3]&0x10 != 0,
	}
	if c.InitialPresentationDelayPresent {
		c.InitialPresentationDelayMinusOne = b[3] & 15
	}
	if len(b) > 4 {
		c.ConfigOBUs = b[4:len(b):len(b)]
	}
	if err := c.check(); err != nil {
		return AV1Config{}, false, err
	}
	return c, true, nil
}

// errItemTooLarge is the error of itemData for an item whose extents add
// up to more than its limit.
var errItemTooLarge = errors.New("heif: item data larger than its limit")

// itemData returns the data of an item from its extents (ISO/IEC
// 14496-12, Section 8.11.3), or, without data, only checks them. Offsets
// are file offsets for construction_method 0 and offsets into the 'idat'
// box for 1. Extents that add up to more than limit bytes return
// errItemTooLarge before anything is allocated for them.
func (m *meta) itemData(id uint32, file []byte, data bool, limit uint64) ([]byte, error) {
	loc, ok := m.locs[id]
	if !ok {
		return nil, FormatError("item without an 'iloc' entry")
	}
	var src []byte
	check := true
	switch loc.method {
	case 0:
		src, check = file, data
	case 1:
		if !m.hasIdat {
			return nil, FormatError("item data in 'idat' without an 'idat' box")
		}
		src = m.idat
	case 2:
		return nil, UnsupportedError("item data at an item offset (construction_method 2)")
	default:
		return nil, FormatError("reserved construction_method")
	}
	if loc.dataRef != 0 {
		return nil, UnsupportedError("item data in another file")
	}
	if loc.count == 0 {
		return nil, FormatError("item without extents")
	}
	if loc.lenSize == 0 {
		return nil, UnsupportedError("extent of length 0, which extends to the end of the data")
	}
	type span struct{ start, end uint64 }
	spans := make([]span, 0, loc.count)
	var total uint64
	c := cursor{b: loc.extents}
	for range loc.count {
		c.uint(loc.idxSize) // item_reference_index, for construction_method 2
		off, n := c.uint(loc.offSize), c.uint(loc.lenSize)
		if n == 0 {
			return nil, UnsupportedError("extent of length 0, which extends to the end of the data")
		}
		start := loc.base + off
		end := start + n
		if start < loc.base || end < start {
			return nil, FormatError("extent offset overflows")
		}
		total += n
		if total < n {
			return nil, FormatError("extent lengths overflow")
		}
		if total > limit {
			return nil, errItemTooLarge
		}
		if check {
			if end > uint64(len(src)) {
				if loc.method == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return nil, FormatError("extent past the end of 'idat'")
			}
			if total > uint64(len(src)) {
				return nil, UnsupportedError("item extents longer than the data they address")
			}
		}
		spans = append(spans, span{start, end})
	}
	if !data {
		return nil, nil
	}
	if len(spans) == 1 {
		s := spans[0]
		return src[s.start:s.end:s.end], nil
	}
	out := make([]byte, 0, total)
	for _, s := range spans {
		out = append(out, src[s.start:s.end]...)
	}
	return out, nil
}

// metadata returns the metadata of the primary item, from the whole file:
// its ICC profile and the Exif and XMP metadata items of ISO/IEC 23008-12,
// Annex A. The metadata items are the items that a 'cdsc' reference
// links to the primary item, and of each kind the first in the order of
// the 'iinf' box is read; the others are not. Each item is checked against
// MaxMetadataSize before anything is allocated for it.
func (m *meta) metadata(file []byte) (Metadata, error) {
	var md Metadata
	icc := m.iccProfile(m.primary)
	if len(icc) > MaxMetadataSize {
		return Metadata{}, UnsupportedError(fmt.Sprintf("ICC profile of %d bytes, more than %d", len(icc), MaxMetadataSize))
	}
	if len(icc) > 0 {
		md.ICCProfile = icc
	}
	describes := make(map[uint32]bool)
	for _, r := range m.cdsc {
		if contains(r.to, m.primary) {
			describes[r.from] = true
		}
	}
	var exif, xmp bool
	for _, id := range m.order {
		if exif && xmp {
			break
		}
		if !describes[id] || id == m.primary {
			continue
		}
		info := m.infos[id]
		var what string
		switch info.typ {
		case cc("Exif"):
			if exif {
				continue
			}
			exif, what = true, "Exif"
		case cc("mime"):
			if xmp {
				continue
			}
			c := cursor{b: info.rest}
			_, okName := c.cString() // item_name
			typ, okType := c.cString()
			if !okName || !okType {
				return Metadata{}, FormatError("'infe' box of a 'mime' item without a terminated item_name and content_type")
			}
			if typ != XMPContentType {
				continue
			}
			xmp, what = true, "XMP"
			// content_encoding is optional, and empty when the data is
			// not encoded.
			if len(c.b) > 0 {
				enc, ok := c.cString()
				if !ok {
					return Metadata{}, FormatError("'infe' content_encoding is not terminated")
				}
				if enc != "" {
					return Metadata{}, UnsupportedError("XMP item of content_encoding " + strconv.Quote(enc))
				}
			}
		default:
			continue
		}
		if info.protected {
			return Metadata{}, UnsupportedError("protected " + what + " item")
		}
		// An Exif item holds a 4-byte exif_tiff_header_offset before
		// the data that MaxMetadataSize bounds.
		limit := uint64(MaxMetadataSize)
		if what == "Exif" {
			limit += 4
		}
		b, err := m.itemData(id, file, true, limit)
		if err == errItemTooLarge {
			return Metadata{}, UnsupportedError(fmt.Sprintf("%s item of more than %d bytes", what, MaxMetadataSize))
		}
		if err != nil {
			return Metadata{}, err
		}
		if what == "XMP" {
			if len(b) > 0 {
				md.XMP = b
			}
			continue
		}
		// ExifDataBlock: exif_tiff_header_offset is the number of bytes
		// from the start of the Exif data to its TIFF header.
		if len(b) < 4 {
			return Metadata{}, FormatError("Exif item without an exif_tiff_header_offset")
		}
		off := binary.BigEndian.Uint32(b)
		if uint64(off) > uint64(len(b)-4) {
			return Metadata{}, FormatError("exif_tiff_header_offset past the end of the Exif item")
		}
		if b = b[4+off:]; len(b) > 0 {
			md.Exif = b
		}
	}
	return md, nil
}

// iccProfile returns the ICC profile of the 'colr' property of colour_type
// 'prof' or 'rICC' of an item (ISO/IEC 14496-12, ColourInformationBox),
// or nil if it has none. image has checked that it has at most one.
func (m *meta) iccProfile(id uint32) []byte {
	for _, a := range m.assocs[id] {
		if a.index == 0 || m.props[a.index-1].typ != cc("colr") {
			continue
		}
		c := cursor{b: m.props[a.index-1].payload}
		switch c.fourCC() {
		case cc("prof"), cc("rICC"):
			return c.b
		}
	}
	return nil
}
