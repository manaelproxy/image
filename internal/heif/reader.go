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
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"math/bits"
	"reflect"
	"slices"
	"strconv"
)

// maxInt is the largest int, which bounds the size of the file Read can
// keep in memory on a 32-bit platform.
const maxInt = int(^uint(0) >> 1)

// readChunk is the most Read appends to its buffer at once, so that a
// box whose header declares more than the stream holds costs no more
// memory than the stream does.
const readChunk = 1 << 20

// maxEntries bounds what Read keeps of the 'meta' box, so that what it
// allocates for it is bounded whatever the size of the box: the items
// that 'iinf' declares, the item references of the kinds that Read reads,
// and the extents of an item it reads. A file with more returns an
// UnsupportedError. Read keeps the first maxEntries properties of 'ipco'
// and returns an UnsupportedError for an 'ipma' entry that points past
// them. Read also skips the 'iloc', 'ipma' and
// 'iref' entries of items that 'iinf' does not declare, which no item
// could use, so that their number does not count either. Files hold a
// few items and properties, one extent for each item, and a handful of
// references.
const maxEntries = 4096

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
// The data of the items that Read returns, and the ICC profile, may not
// overlap, as the extents of one item may not, so that the copies Read
// makes of them add up to no more than the file: the data of an image
// in several extents, which it joins into one, and the metadata, which
// it copies out of the file. Data overlapping returns a FormatError. The
// data of an image in one extent aliases the file, and is not copied, so
// the data of a tile of a grid in one extent, and the ImageGrid of a
// grid, may overlap other data: libavif writes identical tiles, and the
// ImageGrids of a grid and of its alpha grid, once.
//
// What Read allocates besides the file is bounded whatever the size of
// the 'meta' box, as maxEntries describes.
//
// An error from r is returned as is, and a file that ends inside a box,
// before its 'meta' box or before the data of an item returns
// io.ErrUnexpectedEOF.
func Read(r io.Reader, d Detail) (*File, error) {
	data := d >= WithData
	sequences := d >= WithSequence
	s := scanner{r: r, keep: data}
	var ftyp, meta []byte
	var metaStart, metaEnd, moovStart, moovEnd int
	var metaPos uint64 // The file offset of the payload of 'meta'.
	var seenMeta, seenMoov bool
	var brands brandSet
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
			if brands, err = checkBrands(ftyp, sequences); err != nil {
				return nil, err
			}
		case cc("meta"):
			if seenMeta {
				return nil, FormatError("more than one 'meta' box at the file level")
			}
			seenMeta = true
			metaStart = len(s.buf)
			metaPos = s.pos
			if meta, err = s.payload(size, toEOF, true); err != nil {
				return nil, err
			}
			metaEnd = len(s.buf)
		case cc("moov"):
			if !sequences {
				return nil, UnsupportedError("image sequence ('moov' box)")
			}
			if seenMoov {
				return nil, FormatError("more than one 'moov' box")
			}
			seenMoov = true
			// The scanner keeps the whole file, so the payload starts
			// at its offset in the file.
			moovStart = len(s.buf)
			if _, err := s.payload(size, toEOF, true); err != nil {
				return nil, err
			}
			moovEnd = len(s.buf)
		default:
			if _, err := s.payload(size, toEOF, false); err != nil {
				return nil, err
			}
		}
		if toEOF || (seenMeta && !data) {
			break
		}
	}
	if sequences && (seenMoov || brands.avis) {
		// AVIF Section 6.3: a file with the 'avis' brand holds an
		// image sequence, so one that ends without its 'moov' box is
		// taken to be truncated, as one without its 'meta' box is.
		if !seenMoov {
			return nil, io.ErrUnexpectedEOF
		}
		return readSequence(s.buf, moovStart, moovEnd, seenMeta, metaStart, metaEnd, metaPos)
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
	m.metaPos = metaPos
	f, err := m.resolve(s.buf, data)
	if err != nil || d < WithMetadata {
		return f, err
	}
	if f.Metadata, err = m.metadata(s.buf, true); err != nil {
		return nil, err
	}
	if d == WithGainMap && brands.tmap {
		// The gain map takes bytes of the file only if it can be used,
		// so that nothing about it changes what else Read accepts.
		used := m.used
		if f.GainMap, f.GainMapError = m.gainMap(s.buf, &f.Primary); f.GainMapError != nil {
			f.GainMap, m.used = nil, used
		}
	}
	return f, nil
}

// readSequence returns the image sequence of the whole file, from its
// 'moov' box, and its metadata: the ICC profile of the colour track's
// sample entry, and the Exif and XMP of the primary item of its 'meta'
// box, if it has one. AVIF Section 6.3 expects a sequence file to hold an
// image item too, but the sequence does not depend on it, so the items
// are not read beyond the metadata, and the data of the primary item,
// which writers such as libavif share with the first sample, is not
// claimed.
func readSequence(file []byte, moovStart, moovEnd int, seenMeta bool, metaStart, metaEnd int, metaPos uint64) (*File, error) {
	seq, icc, iccPos, err := parseMovie(file, moovStart, moovEnd)
	if err != nil {
		return nil, err
	}
	f := &File{Sequence: seq}
	if seenMeta {
		m, err := parseMeta(file[metaStart:metaEnd:metaEnd])
		if err != nil {
			return nil, err
		}
		m.metaPos = metaPos
		// The profile is copied out of the file as the metadata items
		// are, so that none of them may take its bytes too.
		if len(icc) > 0 {
			m.used = append(m.used, span{uint64(iccPos), uint64(iccPos + len(icc))})
		}
		if f.Metadata, err = m.metadata(file, false); err != nil {
			return nil, err
		}
	}
	if len(icc) > MaxMetadataSize {
		return nil, UnsupportedError(fmt.Sprintf("ICC profile of %d bytes, more than %d", len(icc), MaxMetadataSize))
	}
	if len(icc) > 0 {
		f.Metadata.ICCProfile = bytes.Clone(icc)
	}
	return f, nil
}

// brandSet is what checkBrands reports of the brands of a file.
type brandSet struct {
	// avis is the brand of an image sequence (AVIF Section 6.3).
	avis bool
	// tmap is the brand of a file with a tone map derived image item,
	// without which libavif ignores such an item (avifDecoderReset in
	// src/read.c), as Read does.
	tmap bool
}

// checkBrands checks the payload of the 'ftyp' box (ISO/IEC 14496-12,
// FileTypeBox): a major_brand and minor_version followed by
// compatible_brands to the end of the box, and reports the 'avis' and
// 'tmap' brands. The 'avif' brand identifies a file whose primary item is
// an AV1 image item, and 'avis' one with an AV1 image sequence (AVIF
// Sections 6.2 and 6.3). Unless sequences are read, the 'avis' brand
// returns an UnsupportedError; otherwise a file needs one of the two, as
// AVIF Section 7 requires.
func checkBrands(b []byte, sequences bool) (brandSet, error) {
	if len(b) < 8 || len(b)%4 != 0 {
		return brandSet{}, FormatError("'ftyp' box size is not 8 plus a multiple of 4")
	}
	var avif bool
	var bs brandSet
	for i := 0; i < len(b); i += 4 {
		if i == 4 {
			continue // minor_version
		}
		switch fourCC(b[i : i+4]) {
		case cc("avif"):
			avif = true
		case cc("avis"):
			if !sequences {
				return brandSet{}, UnsupportedError("image sequence ('avis' brand)")
			}
			bs.avis = true
		case cc("tmap"):
			bs.tmap = true
		}
	}
	if !avif && !bs.avis {
		if sequences {
			return brandSet{}, UnsupportedError("file without the 'avif' or 'avis' brand")
		}
		return brandSet{}, UnsupportedError("file without the 'avif' brand")
	}
	return bs, nil
}

// scanner reads the boxes at the file level from a stream, keeping the
// whole file in buf when keep is set. pos is the number of bytes read.
type scanner struct {
	r    io.Reader
	keep bool
	buf  []byte
	pos  uint64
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
	s.pos += uint64(n)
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
			var n int64
			n, err = io.Copy(io.Discard, s.r)
			s.pos += uint64(n)
		} else {
			var n int64
			n, err = io.CopyN(io.Discard, s.r, int64(min(size, math.MaxInt64)))
			s.pos += uint64(n)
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
		s.pos += uint64(m)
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

// meta is what the 'meta' box says about the items of the file, and the
// item data that Read has taken from the file so far.
type meta struct {
	primary uint32
	infos   map[uint32]itemInfo
	order   []uint32 // the items of infos in the order of 'iinf'

	locs map[uint32]location
	// props are the first maxEntries properties of 'ipco', which holds
	// numProps.
	props    []box
	numProps int
	assocs   map[uint32]associations
	auxl     []reference
	prem     []reference
	cdsc     []reference
	dimg     []reference
	nrefs    int
	idat     []byte
	hasIdat  bool
	idatOff  int    // The offset of the payload of 'idat' in that of 'meta'.
	metaPos  uint64 // The offset of the payload of 'meta' in the file.

	// grpl is the payload of the 'grpl' box, which only the gain map
	// reads, and grpls the number of 'grpl' boxes, which only it checks,
	// so that an entity group changes nothing else that Read accepts.
	grpl  []byte
	grpls int

	// tiles are the tiles of the grids read so far, by the item ID of
	// their grid.
	tiles map[uint32][]uint32

	// used is the bytes of the file that the items read so far take,
	// which no other item read may take, so that the copies Read makes
	// of them add up to no more than the file.
	used []span
}

// span is the bytes from start to end of the file.
type span struct{ start, end uint64 }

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

// associations are the associations of one item, as the
// ItemPropertyAssociationBox codes them, in 2 bytes each if wide is set
// and in 1 otherwise, which all yields in order.
type associations struct {
	raw  []byte
	wide bool
}

func (as associations) all() iter.Seq[association] {
	return func(yield func(association) bool) {
		for b := as.raw; len(b) > 0; {
			var a association
			if as.wide {
				x := binary.BigEndian.Uint16(b)
				a, b = association{index: x & 0x7fff, essential: x&0x8000 != 0}, b[2:]
			} else {
				a, b = association{index: uint16(b[0] & 0x7f), essential: b[0]&0x80 != 0}, b[1:]
			}
			if !yield(a) {
				return
			}
		}
	}
}

// reference is a SingleItemTypeReferenceBox (ISO/IEC 14496-12, Section
// 8.11.12), with its to_item_IDs as the box codes them, in 4 bytes each
// if wide is set and in 2 otherwise.
type reference struct {
	from uint32
	to   []byte
	wide bool
}

// refersToAny reports whether r refers to any item of ids.
func (r *reference) refersToAny(ids map[uint32]bool) bool {
	for b := r.to; len(b) > 0; {
		var x uint32
		if r.wide {
			x, b = binary.BigEndian.Uint32(b), b[4:]
		} else {
			x, b = uint32(binary.BigEndian.Uint16(b)), b[2:]
		}
		if ids[x] {
			return true
		}
	}
	return false
}

// refersTo reports whether r refers to the item id.
func (r *reference) refersTo(id uint32) bool {
	for b := r.to; len(b) > 0; {
		var x uint32
		if r.wide {
			x, b = binary.BigEndian.Uint32(b), b[4:]
		} else {
			x, b = uint32(binary.BigEndian.Uint16(b)), b[2:]
		}
		if x == id {
			return true
		}
	}
	return false
}

// metaBoxes are the boxes of 'meta' that parseMeta reads, of which AVIF
// Section 9.1.1 requires the first five, in the order it parses them:
// 'iinf' before the boxes that refer to the items it declares.
var metaBoxes = [...]fourCC{cc("hdlr"), cc("pitm"), cc("iinf"), cc("iloc"), cc("iprp"), cc("iref"), cc("idat")}

// parseMeta parses the payload of the file-level 'meta' box (ISO/IEC
// 14496-12, MetaBox), keeping what the items need.
func parseMeta(b []byte) (*meta, error) {
	c := cursor{b: b}
	if v, _ := c.fullBox(); c.short {
		return nil, FormatError("'meta' box too short")
	} else if v != 0 {
		return nil, UnsupportedError("'meta' box version")
	}
	var (
		found [len(metaBoxes)]box
		seen  [len(metaBoxes)]bool
	)
	var grpl []byte
	grpls := 0
	err := eachBox(c.b, len(b)-len(c.b), func(bx box) error {
		if bx.typ == cc("grpl") {
			grpl, grpls = bx.payload, grpls+1
			return nil
		}
		i := slices.Index(metaBoxes[:], bx.typ)
		if i < 0 {
			return nil
		}
		if seen[i] {
			return FormatError("more than one " + bx.typ.String() + " box in 'meta'")
		}
		found[i], seen[i] = bx, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, t := range metaBoxes[:5] {
		if !seen[i] {
			return nil, FormatError("no " + t.String() + " box in 'meta'")
		}
	}
	m := &meta{
		infos:  make(map[uint32]itemInfo),
		locs:   make(map[uint32]location),
		assocs: make(map[uint32]associations),
		tiles:  make(map[uint32][]uint32),
		grpl:   grpl,
		grpls:  grpls,
	}
	for i := range found {
		bx := &found[i]
		if !seen[i] {
			continue
		}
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
			err = m.parseProperties(bx.payload, bx.off)
		case cc("idat"):
			m.idat, m.hasIdat, m.idatOff = bx.payload, true, bx.off
		}
		if err != nil {
			return nil, err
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
	// AVIF Section 9.1.2: readers ignore 'free' and 'skip' boxes, at
	// any level, so they are not entries.
	n := uint32(0)
	err := eachBox(c.b, 0, func(bx box) error {
		if bx.typ == cc("free") || bx.typ == cc("skip") {
			return nil
		}
		if n++; n > count {
			return FormatError("'iinf' entry_count differs from its number of entries")
		} else if n > maxEntries {
			return UnsupportedError(fmt.Sprintf("more than %d items", maxEntries))
		}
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
		return nil
	})
	if err != nil {
		return err
	}
	if n != count {
		return FormatError("'iinf' entry_count differs from its number of entries")
	}
	return nil
}

// validFieldSize reports whether n is a size an ItemLocationBox allows
// for its offset, length, base offset and index fields.
func validFieldSize(n int) bool { return n == 0 || n == 4 || n == 8 }

// parseLocations parses an ItemLocationBox (ISO/IEC 14496-12, Section
// 8.11.3), keeping the entries of the items that 'iinf' declares. The
// loop over the items is bounded by the box, since each item takes at
// least 6 bytes.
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
		if _, ok := m.infos[id]; !ok {
			continue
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
// 8.11.12), keeping the 'auxl', 'prem', 'cdsc' and 'dimg' references.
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
	return eachBox(c.b, 0, func(bx box) error {
		var list *[]reference
		switch bx.typ {
		case cc("auxl"):
			list = &m.auxl
		case cc("prem"):
			list = &m.prem
		case cc("cdsc"):
			list = &m.cdsc
		case cc("dimg"):
			list = &m.dimg
		default:
			return nil
		}
		c := cursor{b: bx.payload}
		r := reference{from: uint32(c.uint(idSize)), wide: idSize == 4}
		r.to = c.take(int(c.u16()) * idSize)
		if c.short {
			return FormatError(bx.typ.String() + " reference box too short")
		}
		if m.nrefs++; m.nrefs > maxEntries {
			return UnsupportedError(fmt.Sprintf("more than %d item references", maxEntries))
		}
		*list = append(*list, r)
		return nil
	})
}

// parseProperties parses an ItemPropertiesBox: one
// ItemPropertyContainerBox, whose boxes are the properties, and the
// ItemPropertyAssociationBoxes (ISO/IEC 14496-12, Section 8.11.14). off
// is the offset of b in the payload of 'meta'.
func (m *meta) parseProperties(b []byte, off int) error {
	hasContainer := false
	err := eachBox(b, off, func(bx box) error {
		switch bx.typ {
		case cc("ipco"):
			if hasContainer {
				return FormatError("more than one 'ipco' box")
			}
			hasContainer = true
			return eachBox(bx.payload, bx.off, func(p box) error {
				if m.numProps++; len(m.props) < maxEntries {
					m.props = append(m.props, p)
				}
				return nil
			})
		case cc("ipma"):
			return m.parseAssociations(bx.payload)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !hasContainer {
		return FormatError("no 'ipco' box in 'iprp'")
	}
	for _, as := range m.assocs {
		for a := range as.all() {
			switch {
			case int(a.index) > m.numProps:
				return FormatError("'ipma' property_index past the end of 'ipco'")
			case int(a.index) > len(m.props):
				return UnsupportedError(fmt.Sprintf("'ipma' property_index past %d", maxEntries))
			}
		}
	}
	return nil
}

// parseAssociations parses an ItemPropertyAssociationBox, keeping the
// entries of the items that 'iinf' declares. Each item may appear in only
// one of them. The loop over the entries is bounded by the box, since
// each entry takes at least 3 bytes.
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
		if _, ok := m.infos[id]; !ok {
			continue
		}
		if _, dup := m.assocs[id]; dup {
			return FormatError("more than one 'ipma' entry for an item")
		}
		m.assocs[id] = associations{raw: raw, wide: flags&1 != 0}
	}
	if c.short {
		return FormatError("'ipma' box too short")
	}
	return nil
}

// resolve returns the primary item and its alpha image. file is the
// whole file when data is set.
func (m *meta) resolve(file []byte, data bool) (*File, error) {
	if err := m.checkItem(m.primary, "primary item", true); err != nil {
		return nil, err
	}
	if m.infos[m.primary].hidden {
		return nil, FormatError("primary item is hidden")
	}
	f := new(File)
	var err error
	if f.Primary, err = m.imageItem(m.primary, false, file, data); err != nil {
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
		if inspected[r.from] || !r.refersTo(m.primary) {
			continue
		}
		inspected[r.from] = true
		// The associations of an item that 'iinf' does not declare are
		// not kept, so its aux_type is not known.
		if _, ok := m.infos[r.from]; !ok {
			return nil, FormatError("auxiliary image of the primary item has no 'infe' box")
		}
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
		if f.Primary.Grid != nil {
			if err := m.tileAlpha(m.tiles[m.primary], auxTypes); err != nil {
				return nil, err
			}
		}
		return f, nil
	}
	if err := m.checkItem(alpha, "alpha image", true); err != nil {
		return nil, err
	}
	a, err := m.imageItem(alpha, true, file, data)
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
		for a := range m.assocs[id].all() {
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
		if r.from == m.primary && r.refersTo(alpha) {
			return true
		}
	}
	return false
}

// checkItem reports an item that Read cannot use as what: one that is
// not an AV1 image item, or with grid a grid, or is protected.
func (m *meta) checkItem(id uint32, what string, grid bool) error {
	info, ok := m.infos[id]
	switch {
	case !ok:
		return FormatError(what + " has no 'infe' box")
	case info.version < 2 || info.version > 3:
		return UnsupportedError(what + " with an 'infe' box version other than 2 or 3")
	case info.typ != cc("av01") && (!grid || info.typ != cc("grid")):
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
	for a := range m.assocs[id].all() {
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

// imageItem returns the Image of an image item that checkItem has
// accepted: an AV1 image item, or a grid of them.
func (m *meta) imageItem(id uint32, alpha bool, file []byte, data bool) (Image, error) {
	if m.infos[id].typ == cc("grid") {
		return m.grid(id, alpha, file, data)
	}
	return m.image(id, alpha, false, file, data)
}

// imageGridSize is the size of an ImageGrid with 32-bit output_width and
// output_height, the larger of its two sizes.
const imageGridSize = 12

// grid returns the Image of a 'grid' derived image item (ISO/IEC
// 23008-12, Section 6.6.2.3), from its properties, its ImageGrid and the
// AV1 image items that its 'dimg' reference lists, which it reads as
// image reads an AV1 image item, with their data if data is set. alpha
// reads it as an alpha image, of alpha tiles.
//
// The ImageGrid is the item data of the grid, which grid reads whatever
// data says when it is in the 'idat' box. Without data, the ImageGrid of
// a grid in the rest of the file is not read, and the Grid is returned
// with Rows and Columns 0, its tiles unchecked against them.
func (m *meta) grid(id uint32, alpha bool, file []byte, data bool) (Image, error) {
	var img Image
	var p properties
	for a := range m.assocs[id].all() {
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
	// HEIF requires an 'ispe' property of every image item, and AVIF
	// Section 9.1.1 lists it without exception; a grid has no 'av1C' of
	// its own, but writers may copy that of its tiles.
	switch {
	case !p.ispe:
		return Image{}, FormatError("image item without an 'ispe' property")
	case p.auxC && !alpha:
		return Image{}, FormatError("colour image is an auxiliary image")
	case img.Width > MaxGridSize || img.Height > MaxGridSize:
		return Image{}, UnsupportedError(fmt.Sprintf("grid larger than %dx%d", MaxGridSize, MaxGridSize))
	}
	gridConfig := img.Config

	g := new(Grid)
	readGrid := data || m.locs[id].method == 1
	b, err := m.itemData(id, file, readGrid, imageGridSize, false, true)
	if err == errItemTooLarge {
		return Image{}, FormatError(fmt.Sprintf("ImageGrid of more than %d bytes", imageGridSize))
	}
	if err != nil {
		return Image{}, err
	}
	if readGrid {
		var w, h uint32
		if g.Rows, g.Columns, w, h, err = parseImageGrid(b); err != nil {
			return Image{}, err
		}
		if w != img.Width || h != img.Height {
			return Image{}, FormatError("'ispe' of a grid other than its output size")
		}
	}

	ids, err := m.inputs(id)
	if err != nil {
		return Image{}, err
	}
	// Section 6.6.2.3.1: the reference_count of the 'dimg' reference is
	// rows × columns.
	if readGrid && len(ids) != g.Rows*g.Columns {
		return Image{}, FormatError("'dimg' reference of a grid to other than rows × columns items")
	}
	g.Tiles = make([]Image, len(ids))
	for i, tile := range ids {
		if err := m.checkItem(tile, "grid tile", false); err != nil {
			return Image{}, err
		}
		t, err := m.image(tile, alpha, true, file, data)
		if err != nil {
			return Image{}, err
		}
		// AVIF Section 7 forbids transformative properties on the inputs
		// of a grid, which apply to the grid item alone, but libavif
		// writes those of the grid on its tiles too. Such copies are
		// ignored; others would place the tiles differently.
		if len(t.Transforms) > 0 {
			if !slices.Equal(t.Transforms, img.Transforms) {
				return Image{}, UnsupportedError("grid tile with transformative properties other than the grid's")
			}
			t.Transforms = nil
		}
		// Section 6.6.2.3.1 requires the input images to be of one size,
		// and so that they line up, the tiles share a configuration:
		// their AV1 data differs in its frames alone.
		if first := &g.Tiles[0]; i > 0 {
			if t.Width != first.Width || t.Height != first.Height {
				return Image{}, FormatError("grid tiles of different sizes")
			}
			if !sameConfig(&t.Config, &first.Config) {
				return Image{}, FormatError("grid tiles of different 'av1C' properties")
			}
		}
		g.Tiles[i] = t
	}
	tw, th := uint64(g.Tiles[0].Width), uint64(g.Tiles[0].Height)
	if p.av1C && !sameConfig(&gridConfig, &g.Tiles[0].Config) {
		return Image{}, FormatError("'av1C' of a grid other than that of its tiles")
	}
	img.Config = g.Tiles[0].Config
	if err := p.checkPixi(&img.Config); err != nil {
		return Image{}, err
	}
	// Section 6.6.2.3.1: the tiles cover the output of the grid, which is
	// the image they make up cropped on the right and at the bottom, so
	// that the last column and row of tiles overlap it.
	if readGrid {
		cols, rows := uint64(g.Columns), uint64(g.Rows)
		w, h := uint64(img.Width), uint64(img.Height)
		if tw*cols < w || th*rows < h {
			return Image{}, FormatError("grid tiles that do not cover its output")
		}
		if tw*(cols-1) >= w || th*(rows-1) >= h {
			return Image{}, FormatError("grid tiles past its output")
		}
	}
	if err := checkImage(&img, alpha); err != nil {
		return Image{}, err
	}
	img.Grid = g
	m.tiles[id] = ids
	return img, nil
}

// sameConfig reports whether a and b are the same configuration but for
// their ConfigOBUs.
func sameConfig(a, b *AV1Config) bool {
	x, y := *a, *b
	x.ConfigOBUs, y.ConfigOBUs = nil, nil
	return reflect.DeepEqual(x, y)
}

// parseImageGrid parses an ImageGrid (ISO/IEC 23008-12, Section
// 6.6.2.3.2): a version, flags whose lowest bit gives the size of the
// output fields, 32 bits rather than 16, the number of rows and of
// columns less one, and output_width and output_height, which may not be
// 0.
func parseImageGrid(b []byte) (rows, cols int, w, h uint32, err error) {
	if len(b) < 4 {
		return 0, 0, 0, 0, FormatError("ImageGrid too short")
	}
	if b[0] != 0 {
		return 0, 0, 0, 0, UnsupportedError("ImageGrid version")
	}
	c := cursor{b: b[4:]}
	if b[1]&1 != 0 {
		w, h = c.u32(), c.u32()
	} else {
		w, h = uint32(c.u16()), uint32(c.u16())
	}
	switch {
	case c.short:
		return 0, 0, 0, 0, FormatError("ImageGrid too short")
	case len(c.b) > 0:
		return 0, 0, 0, 0, FormatError("ImageGrid with bytes after output_height")
	case w == 0 || h == 0:
		return 0, 0, 0, 0, FormatError("ImageGrid with a zero output_width or output_height")
	}
	return int(b[2]) + 1, int(b[3]) + 1, w, h, nil
}

// inputs returns the items that the 'dimg' reference of a derived image
// item lists, in its order. ISO/IEC 14496-12, Section 8.11.12.1, allows
// an item at most one reference box of a type and lists an item at most
// once in it, and HEIF requires a derived image to have one.
func (m *meta) inputs(id uint32) ([]uint32, error) {
	var r *reference
	for i := range m.dimg {
		if m.dimg[i].from != id {
			continue
		}
		if r != nil {
			return nil, FormatError("more than one 'dimg' reference box for an item")
		}
		r = &m.dimg[i]
	}
	if r == nil || len(r.to) == 0 {
		return nil, FormatError("derived image without a 'dimg' reference")
	}
	// The box holds the references, so their number is bounded by its
	// size.
	ids := make([]uint32, 0, len(r.to)/2)
	seen := make(map[uint32]bool)
	for b := r.to; len(b) > 0; {
		var x uint32
		if r.wide {
			x, b = binary.BigEndian.Uint32(b), b[4:]
		} else {
			x, b = uint32(binary.BigEndian.Uint16(b)), b[2:]
		}
		if seen[x] {
			return nil, FormatError("'dimg' reference that lists an item more than once")
		}
		seen[x] = true
		ids = append(ids, x)
	}
	return ids, nil
}

// tileAlpha returns an UnsupportedError if an alpha image refers to a
// tile of a grid that has none of its own: alpha images of the tiles,
// which Read does not compose, rather than the alpha of the grid. cache
// is that of auxType.
func (m *meta) tileAlpha(tiles []uint32, cache map[uint16]string) error {
	set := make(map[uint32]bool, len(tiles))
	for _, id := range tiles {
		set[id] = true
	}
	for _, r := range m.auxl {
		if _, ok := m.infos[r.from]; !ok || !r.refersToAny(set) {
			continue
		}
		t, err := m.auxType(r.from, cache)
		if err != nil {
			return err
		}
		if t == AlphaAuxType {
			return UnsupportedError("alpha images of the tiles of a grid without one of the grid")
		}
	}
	return nil
}

// properties collects the properties of an item as image reads them.
type properties struct {
	ispe, av1C, pixi, nclx, icc, auxC, mdcv, clli bool
	bits                                          []byte
}

// image returns the Image of an AV1 image item, from its properties
// and, with data, its item data. A tile of a grid may share its data, as
// itemData describes.
func (m *meta) image(id uint32, alpha, tile bool, file []byte, data bool) (Image, error) {
	var img Image
	var p properties
	for a := range m.assocs[id].all() {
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
		return Image{}, FormatError("colour image is an auxiliary image")
	}
	if err := p.checkPixi(&img.Config); err != nil {
		return Image{}, err
	}
	if err := checkImage(&img, alpha); err != nil {
		return Image{}, err
	}
	var err error
	img.Data, err = m.itemData(id, file, data, math.MaxUint64, false, tile)
	return img, err
}

// checkPixi checks a 'pixi' property, if the item has one, against the
// configuration of its AV1 data.
func (p *properties) checkPixi(c *AV1Config) error {
	if !p.pixi {
		return nil
	}
	if len(p.bits) != c.NumPlanes() {
		return FormatError("'pixi' number of channels differs from 'av1C'")
	}
	for _, b := range p.bits {
		if int(b) != c.BitDepth() {
			return FormatError("'pixi' bit depth differs from 'av1C'")
		}
	}
	return nil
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
	case cc("mdcv"), cc("clli"):
		// ISO/IEC 14496-12, MasteringDisplayColourVolumeBox and
		// ContentLightLevelBox, which AVIF Section 9.1.2 lists without a
		// version: plain boxes of a fixed size, whose payloads are those
		// of the SEI messages of ITU-T H.265, Annex D. Those of an alpha
		// image are ignored, as its 'colr' is (Section 4.1), since they
		// describe a colour that it does not have.
		if alpha {
			return true, nil
		}
		if bx.typ == cc("mdcv") {
			if len(bx.payload) != mdcvSize {
				return false, FormatError(fmt.Sprintf("'mdcv' property of %d bytes, not %d", len(bx.payload), mdcvSize))
			}
			var m MasteringDisplay
			for i := range m.Primaries {
				m.Primaries[i] = [2]uint16{c.u16(), c.u16()}
			}
			m.WhitePoint = [2]uint16{c.u16(), c.u16()}
			m.MaxLuminance, m.MinLuminance = c.u32(), c.u32()
			if err := once(&p.mdcv); err != nil {
				return false, err
			}
			img.MasteringDisplay = &m
			break
		}
		if len(bx.payload) != clliSize {
			return false, FormatError(fmt.Sprintf("'clli' property of %d bytes, not %d", len(bx.payload), clliSize))
		}
		l := ContentLightLevel{MaxCLL: c.u16(), MaxFALL: c.u16()}
		if err := once(&p.clli); err != nil {
			return false, err
		}
		img.ContentLightLevel = &l
	case cc("cclv"), cc("amve"), cc("reve"), cc("ndwt"), cc("cmin"), cc("cmex"), cc("a1lx"):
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
// errItemTooLarge before anything is allocated for them. The data of an
// item in one extent aliases file unless fresh is set; that of an item in
// several is a copy.
//
// The extents may not overlap each other, or the bytes of an item read
// before, which itemData claims for the item, so that the copies that
// Read makes of the items it reads add up to no more than the file.
// Without data, extents in the file are not checked, against it or each
// other. With shared, the data of an item in one extent that is not
// fresh, which itemData returns without copying it, is not claimed, so
// that it may be shared: libavif writes the identical tiles of a grid,
// and the ImageGrids of a grid and of its alpha grid, once.
func (m *meta) itemData(id uint32, file []byte, data bool, limit uint64, fresh, shared bool) ([]byte, error) {
	loc, ok := m.locs[id]
	if !ok {
		return nil, FormatError("item without an 'iloc' entry")
	}
	var src []byte
	check := true
	pos := uint64(0) // The offset of src in the file.
	switch loc.method {
	case 0:
		src, check = file, data
	case 1:
		if !m.hasIdat {
			return nil, FormatError("item data in 'idat' without an 'idat' box")
		}
		src, pos = m.idat, m.metaPos+uint64(m.idatOff)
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
	if loc.count > maxEntries {
		return nil, UnsupportedError(fmt.Sprintf("item of more than %d extents", maxEntries))
	}
	if loc.lenSize == 0 {
		return nil, UnsupportedError("extent of length 0, which extends to the end of the data")
	}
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
		if check && end > uint64(len(src)) {
			if loc.method == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, FormatError("extent past the end of 'idat'")
		}
		spans = append(spans, span{start, end})
	}
	if check && (!shared || fresh || len(spans) > 1) {
		// An extent within src, which lies within the file, cannot
		// overflow once moved to file offsets.
		inFile := make([]span, len(spans))
		for i, s := range spans {
			inFile[i] = span{pos + s.start, pos + s.end}
		}
		if err := m.claim(inFile); err != nil {
			return nil, err
		}
	}
	if !data {
		return nil, nil
	}
	if len(spans) == 1 && !fresh {
		s := spans[0]
		return src[s.start:s.end:s.end], nil
	}
	out := make([]byte, 0, total)
	for _, s := range spans {
		out = append(out, src[s.start:s.end]...)
	}
	return out, nil
}

// claim takes the bytes spans of the file for an item, and returns a
// FormatError if they overlap each other or bytes taken before.
func (m *meta) claim(spans []span) error {
	used := slices.Concat(m.used, spans)
	if overlapping(used) {
		return FormatError("item data that overlaps other item data")
	}
	m.used = used
	return nil
}

// overlapping sorts spans by their start and reports whether any two
// overlap.
func overlapping(spans []span) bool {
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return true
		}
	}
	return false
}

// metadata returns the metadata of the primary item, from the whole file:
// its ICC profile and the Exif and XMP metadata items of ISO/IEC 23008-12,
// Annex A. The metadata items are the items that a 'cdsc' reference
// links to the primary item, and of each kind the first in the order of
// the 'iinf' box is read; the others are not. Each item is checked against
// MaxMetadataSize before anything is allocated for it, and returned as a
// copy, so that the caller need not keep the file. Without icc, the ICC
// profile of the primary item is not read, as for an image sequence,
// whose profile is that of its sample entry.
func (m *meta) metadata(file []byte, icc bool) (Metadata, error) {
	var md Metadata
	if icc {
		p, err := m.iccProfile(m.primary)
		if err != nil {
			return Metadata{}, err
		}
		if len(p) > MaxMetadataSize {
			return Metadata{}, UnsupportedError(fmt.Sprintf("ICC profile of %d bytes, more than %d", len(p), MaxMetadataSize))
		}
		if len(p) > 0 {
			md.ICCProfile = bytes.Clone(p)
		}
	}
	describes := make(map[uint32]bool)
	for _, r := range m.cdsc {
		if r.refersTo(m.primary) {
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
		b, err := m.itemData(id, file, true, limit, true, false)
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
// or nil if it has none, and claims its bytes as itemData claims those
// of an item. image has checked that it has at most one.
func (m *meta) iccProfile(id uint32) ([]byte, error) {
	for a := range m.assocs[id].all() {
		if a.index == 0 || m.props[a.index-1].typ != cc("colr") {
			continue
		}
		bx := m.props[a.index-1]
		c := cursor{b: bx.payload}
		switch c.fourCC() {
		case cc("prof"), cc("rICC"):
			if len(c.b) == 0 {
				return nil, nil
			}
			// The profile is taken from the file as an item's data is,
			// so that no item read takes its bytes too.
			start := m.metaPos + uint64(bx.off) + 4
			if err := m.claim([]span{{start, start + uint64(len(c.b))}}); err != nil {
				return nil, err
			}
			return c.b, nil
		}
	}
	return nil, nil
}

// gainMap returns the gain map of the primary item p, in a file with the
// 'tmap' brand, or nil when the file signals none, as GainMap describes.
// Its errors are those of the gain map alone, which Read returns in
// GainMapError. The 'tmap' item may carry no transformative property, as
// libavif requires, which puts them on its inputs instead.
func (m *meta) gainMap(file []byte, p *Image) (*GainMap, error) {
	tmap, ok := m.toneMapItem()
	if !ok {
		return nil, nil
	}
	if ok, err := m.preferred(tmap); err != nil || !ok {
		return nil, err
	}
	if m.infos[tmap].protected {
		return nil, UnsupportedError("protected 'tmap' item")
	}
	ids, err := m.inputs(tmap)
	if err != nil {
		return nil, err
	}
	// libavif: avifDecoderDataFindToneMappedImageItem in src/read.c.
	if len(ids) != 2 {
		return nil, FormatError(fmt.Sprintf("'tmap' item with %d inputs rather than 2", len(ids)))
	}
	var alt Image
	var props properties
	for a := range m.assocs[tmap].all() {
		if a.index == 0 {
			continue
		}
		bx := m.props[a.index-1]
		ok, err := alt.property(&props, bx, false)
		if err != nil {
			return nil, err
		}
		if !ok && a.essential {
			return nil, UnsupportedError("essential property " + bx.typ.String() + " of a 'tmap' item")
		}
	}
	switch {
	case !props.ispe:
		return nil, FormatError("'tmap' item without an 'ispe' property")
	case alt.Width != p.Width || alt.Height != p.Height:
		return nil, FormatError("'ispe' of a 'tmap' item other than that of the primary item")
	case len(alt.Transforms) > 0:
		return nil, UnsupportedError("'tmap' item with transformative properties")
	}
	g := &GainMap{Color: alt.Color, MasteringDisplay: alt.MasteringDisplay, ContentLightLevel: alt.ContentLightLevel}

	// The item data is an 8-bit version, which libavif reads only at 0,
	// and the gain map metadata after it (avifParseToneMappedImageBox
	// in src/read.c). The copy that itemData makes is the Metadata.
	b, err := m.itemData(tmap, file, true, MaxMetadataSize+1, true, false)
	if err == errItemTooLarge {
		return nil, UnsupportedError(fmt.Sprintf("'tmap' item of more than %d bytes", MaxMetadataSize+1))
	}
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, FormatError("empty 'tmap' item")
	}
	if b[0] != 0 {
		return nil, UnsupportedError(fmt.Sprintf("'tmap' item of version %d", b[0]))
	}
	g.Metadata = b[1:]
	icc, err := m.iccProfile(tmap)
	if err != nil {
		return nil, err
	}
	if len(icc) > MaxMetadataSize {
		return nil, UnsupportedError(fmt.Sprintf("ICC profile of a 'tmap' item of %d bytes, more than %d", len(icc), MaxMetadataSize))
	}
	if len(icc) > 0 {
		g.ICCProfile = bytes.Clone(icc)
	}

	gm := ids[1]
	if err := m.checkItem(gm, "gain map image", true); err != nil {
		return nil, err
	}
	if g.Image, err = m.imageItem(gm, false, file, true); err != nil {
		return nil, err
	}
	return g, nil
}

// toneMapItem returns the first 'tmap' item, in the order of the 'iinf'
// box, whose first 'dimg' input is the primary item, as libavif finds it
// (avifDecoderDataFindToneMappedImageItem in src/read.c). It reads the
// first 'dimg' reference box of each item once, so that the work is
// linear in the size of the 'meta' box.
func (m *meta) toneMapItem() (uint32, bool) {
	first := make(map[uint32]uint32, len(m.dimg))
	for i := range m.dimg {
		r := &m.dimg[i]
		if _, seen := first[r.from]; seen || len(r.to) == 0 {
			continue
		}
		if r.wide {
			first[r.from] = binary.BigEndian.Uint32(r.to)
		} else {
			first[r.from] = uint32(binary.BigEndian.Uint16(r.to))
		}
	}
	for _, id := range m.order {
		if m.infos[id].typ != cc("tmap") {
			continue
		}
		if in, ok := first[id]; ok && in == m.primary {
			return id, true
		}
	}
	return 0, false
}

// preferred reports whether the 'grpl' box (ISO/IEC 14496-12,
// GroupsListBox) groups tmap with the primary item as alternatives that
// prefer tmap: whether the first 'altr' entity group (EntityToGroupBox,
// AVIF Section 5.1) that lists the primary item lists tmap before it, as
// libavif reads it (avifIsPreferredAlternativeTo in src/read.c). It
// reads each group once.
func (m *meta) preferred(tmap uint32) (bool, error) {
	if m.grpls > 1 {
		return false, FormatError("more than one 'grpl' box in 'meta'")
	}
	decided, prefers := false, false
	err := eachBox(m.grpl, 0, func(bx box) error {
		if decided || bx.typ != cc("altr") {
			return nil
		}
		c := cursor{b: bx.payload}
		c.fullBox()
		c.u32() // group_id
		ids, ok := c.entries(c.u32(), 4)
		if !ok {
			return FormatError("'altr' box too short")
		}
		seen := false
		for i := 0; i < len(ids); i += 4 {
			switch binary.BigEndian.Uint32(ids[i:]) {
			case tmap:
				seen = true
			case m.primary:
				decided, prefers = true, seen
				return nil
			}
		}
		return nil
	})
	return prefers, err
}

// trak is what parseMovie keeps of a 'trak' box (ISO/IEC 14496-12,
// Section 8.3.1) until it has chosen the tracks it reads.
type trak struct {
	id uint32
	// identity reports a 'tkhd' matrix that is the identity, which
	// leaves the frames as they are decoded.
	identity bool
	// duration is the duration of the track in the timescale of the
	// movie, and indefinite reports that 'tkhd' gives it as all ones
	// bits, which ISO/IEC 14496-12 makes an indefinite duration.
	duration   uint64
	indefinite bool
	handler    fourCC
	timescale  uint32
	// auxl and prem are the track_IDs of the 'tref' boxes of those
	// types, 4 bytes each.
	auxl, prem []byte
	edts       []byte
	hasEdts    bool
	dinf, stbl box
	hasMinf    bool
	hasDinf    bool
	hasStbl    bool
}

// refersTo reports whether the track_IDs ids, 4 bytes each, hold id.
func refersTo(ids []byte, id uint32) bool {
	for b := ids; len(b) >= 4; b = b[4:] {
		if binary.BigEndian.Uint32(b) == id {
			return true
		}
	}
	return false
}

// once returns a FormatError for a box of a kind that has been seen
// before in its parent, and marks it seen.
func once(seen *bool, typ fourCC, parent string) error {
	if *seen {
		return FormatError("more than one " + typ.String() + " box in '" + parent + "'")
	}
	*seen = true
	return nil
}

// parseMovie parses the 'moov' box (ISO/IEC 14496-12, MovieBox) at
// file[start:end] and returns the image sequence it holds, with the ICC
// profile of the colour track's sample entry and its offset in the file.
// The colour track is the first track of the handler type 'pict' (AVIF
// Section 3) whose sample entry is 'av01'; its alpha track is the track
// of the handler type 'auxv' that an 'auxl' track reference links to it
// and whose 'auxi' box gives the aux_track_type of alpha (AVIF Section
// 4.1). Other tracks are not read beyond their headers.
func parseMovie(file []byte, start, end int) (*Sequence, []byte, int, error) {
	var traks []trak
	var mvhd bool
	// movieTimescale is the timescale of the 'tkhd' and 'elst'
	// durations.
	var movieTimescale uint32
	ids := make(map[uint32]bool)
	err := eachBox(file[start:end:end], start, func(bx box) error {
		switch bx.typ {
		case cc("mvhd"):
			// ISO/IEC 14496-12, Section 8.2.2. The movie timescale is
			// that of the 'tkhd' and 'elst' durations.
			if err := once(&mvhd, bx.typ, "moov"); err != nil {
				return err
			}
			c := cursor{b: bx.payload}
			v, _ := c.fullBox()
			switch v {
			case 0:
				c.take(8) // creation_time and modification_time
			case 1:
				c.take(16)
			default:
				if c.short {
					return FormatError("'mvhd' box too short")
				}
				return UnsupportedError("'mvhd' box version")
			}
			if movieTimescale = c.u32(); c.short {
				return FormatError("'mvhd' box too short")
			}
		case cc("trak"):
			if len(traks) == maxEntries {
				return UnsupportedError(fmt.Sprintf("more than %d tracks", maxEntries))
			}
			t, err := parseTrak(bx)
			if err != nil {
				return err
			}
			if ids[t.id] {
				return FormatError("more than one track of a track_ID")
			}
			ids[t.id] = true
			traks = append(traks, t)
		case cc("mvex"):
			return UnsupportedError("movie fragments ('mvex' box)")
		}
		return nil
	})
	if err != nil {
		return nil, nil, 0, err
	}
	if !mvhd {
		return nil, nil, 0, FormatError("no 'mvhd' box in 'moov'")
	}

	var color *trak
	var colorEntry box
	for i := range traks {
		t := &traks[i]
		if t.handler != cc("pict") {
			continue
		}
		e, err := t.sampleEntry()
		if err != nil {
			return nil, nil, 0, err
		}
		if e.typ == cc("av01") {
			color, colorEntry = t, e
			break
		}
	}
	if color == nil {
		return nil, nil, 0, UnsupportedError("image sequence without a 'pict' track of 'av01' samples")
	}
	seq := new(Sequence)
	// spans are the bytes of the file that the samples take.
	var spans []span
	icc, iccPos, err := color.read(&seq.Color, colorEntry, file, false, &spans)
	if err != nil {
		return nil, nil, 0, err
	}
	if seq.LoopCount, err = color.loopCount(movieTimescale, &seq.Color); err != nil {
		return nil, nil, 0, err
	}

	var alpha *trak
	var alphaEntry box
	for i := range traks {
		t := &traks[i]
		if t.handler != cc("auxv") || !refersTo(t.auxl, color.id) {
			continue
		}
		e, err := t.sampleEntry()
		if err != nil {
			return nil, nil, 0, err
		}
		aux, err := auxTrackType(e)
		if err != nil {
			return nil, nil, 0, err
		}
		if aux != AlphaAuxType {
			continue
		}
		if e.typ != cc("av01") {
			return nil, nil, 0, UnsupportedError("alpha track of " + e.typ.String() + " samples")
		}
		if alpha != nil {
			return nil, nil, 0, FormatError("more than one alpha track for the colour track")
		}
		alpha, alphaEntry = t, e
	}
	if alpha != nil {
		seq.Alpha = new(Track)
		if _, _, err := alpha.read(seq.Alpha, alphaEntry, file, true, &spans); err != nil {
			return nil, nil, 0, err
		}
		seq.Premultiplied = refersTo(color.prem, alpha.id)
		// The samples of the alpha track are paired with those of the
		// colour track by their index, which holds only if its edit
		// list, which places them in time, is that of the colour track
		// or none.
		if alpha.hasEdts {
			n, err := alpha.loopCount(movieTimescale, seq.Alpha)
			if err != nil {
				return nil, nil, 0, err
			}
			if n != seq.LoopCount {
				return nil, nil, 0, UnsupportedError("alpha track repeated another number of times than the colour track")
			}
		}
	}
	if err := checkSequence(seq); err != nil {
		return nil, nil, 0, err
	}
	// Samples that overlap would let a small file make the decoder read
	// the same bytes many times over, and no writer shares them.
	if overlapping(spans) {
		return nil, nil, 0, FormatError("samples that overlap")
	}
	return seq, icc, iccPos, nil
}

// parseTrak parses a 'trak' box: its 'tkhd' and 'tref' boxes, its
// 'edts' box, which loopCount parses, and its 'mdia' box.
func parseTrak(bx box) (trak, error) {
	var t trak
	var tkhd, tref, edts, mdia bool
	err := eachBox(bx.payload, bx.off, func(b box) error {
		switch b.typ {
		case cc("tkhd"):
			if err := once(&tkhd, b.typ, "trak"); err != nil {
				return err
			}
			return t.parseHeader(b.payload)
		case cc("tref"):
			// ISO/IEC 14496-12, Section 8.3.3: TrackReferenceTypeBoxes
			// of track_IDs.
			if err := once(&tref, b.typ, "trak"); err != nil {
				return err
			}
			return eachBox(b.payload, b.off, func(r box) error {
				if len(r.payload)%4 != 0 {
					return FormatError("track reference of a partial track_ID")
				}
				switch r.typ {
				case cc("auxl"):
					t.auxl = append(t.auxl, r.payload...)
				case cc("prem"):
					t.prem = append(t.prem, r.payload...)
				}
				return nil
			})
		case cc("edts"):
			if err := once(&edts, b.typ, "trak"); err != nil {
				return err
			}
			t.edts, t.hasEdts = b.payload, true
		case cc("mdia"):
			if err := once(&mdia, b.typ, "trak"); err != nil {
				return err
			}
			return t.parseMedia(b)
		}
		return nil
	})
	switch {
	case err != nil:
		return trak{}, err
	case !tkhd:
		return trak{}, FormatError("no 'tkhd' box in 'trak'")
	case !mdia:
		return trak{}, FormatError("no 'mdia' box in 'trak'")
	}
	return t, nil
}

// identityMatrix is the matrix of a 'tkhd' box that leaves the frames as
// they are, in the fixed-point formats of ISO/IEC 14496-12, Section
// 6.2.2: 16.16 for a, b, c, d, x and y, and 2.30 for u, v and w.
var identityMatrix = [9]uint32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000}

// parseHeader parses a TrackHeaderBox (ISO/IEC 14496-12, Section
// 8.3.2).
func (t *trak) parseHeader(b []byte) error {
	c := cursor{b: b}
	switch v, _ := c.fullBox(); v {
	case 0:
		c.u32() // creation_time
		c.u32() // modification_time
		t.id = c.u32()
		c.u32() // reserved
		d := c.u32()
		t.duration, t.indefinite = uint64(d), d == math.MaxUint32
	case 1:
		c.uint(8)
		c.uint(8)
		t.id = c.u32()
		c.u32()
		t.duration = c.uint(8)
		t.indefinite = t.duration == math.MaxUint64
	default:
		if c.short {
			return FormatError("'tkhd' box too short")
		}
		return UnsupportedError("'tkhd' box version")
	}
	// reserved, layer, alternate_group, volume and reserved.
	c.take(16)
	t.identity = true
	for _, want := range identityMatrix {
		if c.u32() != want {
			t.identity = false
		}
	}
	c.u32() // width
	c.u32() // height
	if c.short {
		return FormatError("'tkhd' box too short")
	}
	if t.id == 0 {
		return FormatError("track_ID of 0")
	}
	return nil
}

// parseMedia parses a 'mdia' box (ISO/IEC 14496-12, Section 8.4.1): the
// timescale of its 'mdhd' box, the handler type of its 'hdlr' box, and
// the 'dinf' and 'stbl' boxes of its 'minf' box, which read parses.
func (t *trak) parseMedia(bx box) error {
	var mdhd, hdlr, minf bool
	err := eachBox(bx.payload, bx.off, func(b box) error {
		c := cursor{b: b.payload}
		switch b.typ {
		case cc("mdhd"):
			// ISO/IEC 14496-12, Section 8.4.2.
			if err := once(&mdhd, b.typ, "mdia"); err != nil {
				return err
			}
			switch v, _ := c.fullBox(); v {
			case 0:
				c.take(8)
			case 1:
				c.take(16)
			default:
				if c.short {
					return FormatError("'mdhd' box too short")
				}
				return UnsupportedError("'mdhd' box version")
			}
			t.timescale = c.u32()
			if c.short {
				return FormatError("'mdhd' box too short")
			}
		case cc("hdlr"):
			// ISO/IEC 14496-12, Section 8.4.3.
			if err := once(&hdlr, b.typ, "mdia"); err != nil {
				return err
			}
			c.fullBox()
			c.u32() // pre_defined
			t.handler = c.fourCC()
			if c.short {
				return FormatError("'hdlr' box too short")
			}
		case cc("minf"):
			// ISO/IEC 14496-12, Section 8.4.4.
			if err := once(&minf, b.typ, "mdia"); err != nil {
				return err
			}
			t.hasMinf = true
			return eachBox(b.payload, b.off, func(m box) error {
				switch m.typ {
				case cc("dinf"):
					if err := once(&t.hasDinf, m.typ, "minf"); err != nil {
						return err
					}
					t.dinf = m
				case cc("stbl"):
					if err := once(&t.hasStbl, m.typ, "minf"); err != nil {
						return err
					}
					t.stbl = m
				}
				return nil
			})
		}
		return nil
	})
	switch {
	case err != nil:
		return err
	case !mdhd:
		return FormatError("no 'mdhd' box in 'mdia'")
	case !hdlr:
		return FormatError("no 'hdlr' box in 'mdia'")
	}
	return nil
}

// sampleEntry returns the sample entry of the track's 'stsd' box
// (ISO/IEC 14496-12, Section 8.5.2), of which AVIF Section 3 allows only
// one.
func (t *trak) sampleEntry() (box, error) {
	if !t.hasMinf || !t.hasStbl {
		return box{}, FormatError("track without a 'minf' box with an 'stbl' box")
	}
	var stsd box
	var seen bool
	err := eachBox(t.stbl.payload, t.stbl.off, func(b box) error {
		if b.typ != cc("stsd") {
			return nil
		}
		if err := once(&seen, b.typ, "stbl"); err != nil {
			return err
		}
		stsd = b
		return nil
	})
	if err != nil {
		return box{}, err
	}
	if !seen {
		return box{}, FormatError("no 'stsd' box in 'stbl'")
	}
	c := cursor{b: stsd.payload}
	v, _ := c.fullBox()
	n := c.u32()
	switch {
	case c.short:
		return box{}, FormatError("'stsd' box too short")
	case v != 0:
		return box{}, UnsupportedError("'stsd' box version")
	case n != 1:
		return box{}, FormatError("image sequence track without exactly one sample entry")
	}
	e, rest, err := nextBox(c.b)
	if err != nil {
		return box{}, err
	}
	if len(rest) != 0 {
		return box{}, FormatError("'stsd' box with more than its one sample entry")
	}
	// The entry ends the payload of 'stsd'.
	e.off = stsd.off + len(stsd.payload) - len(e.payload)
	return e, nil
}

// visualSampleEntrySize is the size of the fields of a VisualSampleEntry
// (ISO/IEC 14496-12, Section 12.1.3) before the boxes it holds.
const visualSampleEntrySize = 78

// auxTrackType returns the aux_track_type of the 'auxi' box
// (ISO/IEC 23008-12, AuxiliaryTypeInfoBox) of the visual sample entry e,
// or "" if it has none.
func auxTrackType(e box) (string, error) {
	if len(e.payload) < visualSampleEntrySize {
		return "", FormatError(e.typ.String() + " sample entry too short")
	}
	var t string
	var seen bool
	err := eachBox(e.payload[visualSampleEntrySize:], e.off+visualSampleEntrySize, func(b box) error {
		if b.typ != cc("auxi") {
			return nil
		}
		if err := once(&seen, b.typ, "sample entry"); err != nil {
			return err
		}
		c := cursor{b: b.payload}
		if v, _ := c.fullBox(); c.short {
			return FormatError("'auxi' box too short")
		} else if v != 0 {
			return UnsupportedError("'auxi' box version")
		}
		var ok bool
		if t, ok = c.cString(); !ok {
			return FormatError("'auxi' aux_track_type is not terminated")
		}
		return nil
	})
	return t, err
}

// read reads the track t, whose sample entry is e, into tr, and returns
// the ICC profile of the sample entry and its offset in file, the whole
// file. alpha reads it as an alpha track. The bytes of the file that the
// samples take are appended to spans.
func (t *trak) read(tr *Track, e box, file []byte, alpha bool, spans *[]span) ([]byte, int, error) {
	if !t.identity {
		return nil, 0, UnsupportedError("image sequence track with a transformation matrix")
	}
	if t.timescale == 0 {
		return nil, 0, FormatError("'mdhd' timescale of 0")
	}
	tr.Timescale = t.timescale
	ref, icc, iccPos, err := tr.parseSampleEntry(e, alpha)
	if err != nil {
		return nil, 0, err
	}
	if !t.hasDinf {
		return nil, 0, FormatError("no 'dinf' box in 'minf'")
	}
	if err := checkDataReference(t.dinf, ref); err != nil {
		return nil, 0, err
	}
	if err := tr.parseSamples(t.stbl, file, spans); err != nil {
		return nil, 0, err
	}
	return icc, iccPos, nil
}

// parseSampleEntry parses an 'av01' sample entry, an AV1SampleEntry
// (AV1-ISOBMFF, Section 2.2.3), into tr: its size, its 'av1C' box and
// the 'nclx' colour information of its 'colr' box. It returns its
// data_reference_index, and the ICC profile of a 'colr' box of
// colour_type 'prof' or 'rICC' with its offset in the file.
func (tr *Track) parseSampleEntry(e box, alpha bool) (uint16, []byte, int, error) {
	c := cursor{b: e.payload}
	c.take(6) // reserved
	ref := c.u16()
	c.take(16) // pre_defined and reserved
	w, h := c.u16(), c.u16()
	c.take(visualSampleEntrySize - 28)
	if c.short {
		return 0, nil, 0, FormatError("'av01' sample entry too short")
	}
	tr.Width, tr.Height = uint32(w), uint32(h)
	var av1C, nclx, prof bool
	var icc []byte
	var iccPos int
	err := eachBox(c.b, e.off+visualSampleEntrySize, func(b box) error {
		c := cursor{b: b.payload}
		switch b.typ {
		case cc("av1C"):
			cfg, ok, err := parseAV1Config(b.payload)
			if err != nil {
				return err
			}
			if !ok {
				return UnsupportedError("'av1C' version")
			}
			if err := once(&av1C, b.typ, "av01"); err != nil {
				return err
			}
			tr.Config = cfg
		case cc("colr"):
			// ISO/IEC 14496-12, ColourInformationBox. AVIF Section 4.1:
			// readers ignore the colour information of an alpha
			// sequence.
			if alpha {
				return nil
			}
			switch c.fourCC() {
			case cc("nclx"):
				var n NCLX
				n.ColourPrimaries, n.TransferCharacteristics, n.MatrixCoefficients = c.u16(), c.u16(), c.u16()
				n.FullRange = c.u8()&0x80 != 0
				if c.short {
					return FormatError("'colr' box too short")
				}
				if err := once(&nclx, b.typ, "av01"); err != nil {
					return err
				}
				tr.Color = &n
			case cc("rICC"), cc("prof"):
				if err := once(&prof, b.typ, "av01"); err != nil {
					return err
				}
				if len(c.b) > 0 {
					icc, iccPos = c.b, b.off+4
				}
			}
		case cc("pasp"):
			// ISO/IEC 14496-12, PixelAspectRatioBox.
			hs, vs := c.u32(), c.u32()
			if c.short {
				return FormatError("'pasp' box too short")
			}
			if hs != vs || hs == 0 {
				return UnsupportedError("'pasp' pixel aspect ratio other than 1:1")
			}
		case cc("clap"), cc("irot"), cc("imir"):
			return UnsupportedError("transformative " + b.typ.String() + " box in an image sequence track")
		}
		return nil
	})
	switch {
	case err != nil:
		return 0, nil, 0, err
	case !av1C:
		return 0, nil, 0, FormatError("'av01' sample entry without an 'av1C' box")
	case tr.Width == 0 || tr.Height == 0:
		return 0, nil, 0, FormatError("'av01' sample entry with a zero dimension")
	case alpha && !tr.Config.Monochrome:
		return 0, nil, 0, FormatError("alpha sequence is not monochrome")
	}
	return ref, icc, iccPos, nil
}

// checkDataReference checks that the data reference ref of a sample
// entry, an index into the 'dref' box of dinf (ISO/IEC 14496-12, Section
// 8.7.2), is the file itself: a 'url ' or 'urn ' entry with the flag
// that says the media data is in the same file.
func checkDataReference(dinf box, ref uint16) error {
	var dref box
	var seen bool
	err := eachBox(dinf.payload, dinf.off, func(b box) error {
		if b.typ != cc("dref") {
			return nil
		}
		dref = b
		return once(&seen, b.typ, "dinf")
	})
	if err != nil {
		return err
	}
	if !seen {
		return FormatError("no 'dref' box in 'dinf'")
	}
	c := cursor{b: dref.payload}
	c.fullBox()
	n := c.u32()
	if c.short {
		return FormatError("'dref' box too short")
	}
	if ref == 0 || uint32(ref) > n {
		return FormatError("data_reference_index outside the 'dref' box")
	}
	var i int
	var self bool
	err = eachBox(c.b, 0, func(b box) error {
		i++
		if i != int(ref) {
			return nil
		}
		ec := cursor{b: b.payload}
		_, flags := ec.fullBox()
		if ec.short {
			return FormatError(b.typ.String() + " data entry too short")
		}
		self = (b.typ == cc("url ") || b.typ == cc("urn ")) && flags&1 != 0
		return nil
	})
	if err != nil {
		return err
	}
	if i < int(ref) {
		return FormatError("data_reference_index outside the 'dref' box")
	}
	if !self {
		return UnsupportedError("sample data in another file")
	}
	return nil
}

// sampleTables are the boxes of an 'stbl' box that parseSamples reads.
type sampleTables struct {
	stts, stss, stsc, stsz, stz2, stco, co64 []byte
	seen                                     map[fourCC]bool
}

// parseSamples reads the samples of the track from its sample table,
// stbl (ISO/IEC 14496-12, Section 8.5.1), and their data from file, the
// whole file: their sizes from 'stsz' or 'stz2', their chunks from
// 'stsc' and the offsets of the chunks from 'stco' or 'co64', their
// durations from 'stts' and the sync samples from 'stss'. The tables
// are checked against each other and against the bytes of their boxes
// before anything is sized from them, and no more than MaxSamples
// samples are kept. A 'ctts' box returns a FormatError, as AV1-ISOBMFF
// Section 2.4 forbids composition offsets. The bytes of the file that
// the samples take are appended to spans.
func (tr *Track) parseSamples(stbl box, file []byte, spans *[]span) error {
	t := sampleTables{seen: make(map[fourCC]bool)}
	err := eachBox(stbl.payload, stbl.off, func(b box) error {
		var dst *[]byte
		switch b.typ {
		case cc("stts"):
			dst = &t.stts
		case cc("stss"):
			dst = &t.stss
		case cc("stsc"):
			dst = &t.stsc
		case cc("stsz"):
			dst = &t.stsz
		case cc("stz2"):
			dst = &t.stz2
		case cc("stco"):
			dst = &t.stco
		case cc("co64"):
			dst = &t.co64
		case cc("ctts"):
			return FormatError("'ctts' box in an AV1 track")
		default:
			return nil
		}
		if t.seen[b.typ] {
			return FormatError("more than one " + b.typ.String() + " box in 'stbl'")
		}
		t.seen[b.typ] = true
		// Every table is a FullBox of version 0.
		c := cursor{b: b.payload}
		if v, _ := c.fullBox(); c.short {
			return FormatError(b.typ.String() + " box too short")
		} else if v != 0 {
			return UnsupportedError(b.typ.String() + " box version")
		}
		*dst = c.b
		return nil
	})
	if err != nil {
		return err
	}
	switch {
	case !t.seen[cc("stts")] || !t.seen[cc("stsc")]:
		return FormatError("'stbl' box without an 'stts' and an 'stsc' box")
	case t.seen[cc("stsz")] == t.seen[cc("stz2")]:
		return FormatError("'stbl' box without exactly one 'stsz' or 'stz2' box")
	case t.seen[cc("stco")] == t.seen[cc("co64")]:
		return FormatError("'stbl' box without exactly one 'stco' or 'co64' box")
	}
	sizes, n, err := t.sizes()
	if err != nil {
		return err
	}
	tr.Samples = make([]Sample, n)
	if err := t.place(tr.Samples, sizes, file, spans); err != nil {
		return err
	}
	if err := t.durations(tr.Samples); err != nil {
		return err
	}
	return t.syncSamples(tr.Samples)
}

// sizes returns the function that gives the size of each sample, from
// 'stsz' or 'stz2' (ISO/IEC 14496-12, Section 8.7.3), and the number of
// samples, which is at least 1 and at most MaxSamples.
func (t *sampleTables) sizes() (func(i int) uint64, int, error) {
	if t.seen[cc("stsz")] {
		c := cursor{b: t.stsz}
		size, count := c.u32(), c.u32()
		if c.short {
			return nil, 0, FormatError("'stsz' box too short")
		}
		if err := checkSampleCount(count); err != nil {
			return nil, 0, err
		}
		if size != 0 {
			return func(int) uint64 { return uint64(size) }, int(count), nil
		}
		entries := c.take(4 * int(count))
		if c.short {
			return nil, 0, FormatError("'stsz' box too short for its sample_count")
		}
		return func(i int) uint64 { return uint64(binary.BigEndian.Uint32(entries[4*i:])) }, int(count), nil
	}
	c := cursor{b: t.stz2}
	c.take(3) // reserved
	field := c.u8()
	count := c.u32()
	if c.short {
		return nil, 0, FormatError("'stz2' box too short")
	}
	if err := checkSampleCount(count); err != nil {
		return nil, 0, err
	}
	var size func(i int) uint64
	var entries []byte
	switch field {
	case 4:
		entries = c.take((int(count) + 1) / 2)
		size = func(i int) uint64 { return uint64(entries[i/2] >> (4 - 4*(i%2)) & 15) }
	case 8:
		entries = c.take(int(count))
		size = func(i int) uint64 { return uint64(entries[i]) }
	case 16:
		entries = c.take(2 * int(count))
		size = func(i int) uint64 { return uint64(binary.BigEndian.Uint16(entries[2*i:])) }
	default:
		return nil, 0, FormatError("'stz2' field_size other than 4, 8 or 16")
	}
	if c.short {
		return nil, 0, FormatError("'stz2' box too short for its sample_count")
	}
	return size, int(count), nil
}

// checkSampleCount checks the number of samples of a track.
func checkSampleCount(n uint32) error {
	if n == 0 {
		return FormatError("image sequence track without samples")
	}
	if n > MaxSamples {
		return UnsupportedError(fmt.Sprintf("image sequence of more than %d samples", MaxSamples))
	}
	return nil
}

// place sets the data of each sample from the chunks that 'stsc'
// (ISO/IEC 14496-12, Section 8.7.4) assigns it to, at the chunk offsets
// of 'stco' or 'co64' (Section 8.7.5): the samples of a chunk follow
// each other from its offset. Each chunk is visited once, as the runs of
// 'stsc' start at increasing chunks, so the work is bounded by the sizes
// of the boxes and by MaxSamples. A sample past the end of the file
// returns io.ErrUnexpectedEOF. The bytes of each sample are appended to
// spans.
func (t *sampleTables) place(samples []Sample, size func(int) uint64, file []byte, spans *[]span) error {
	wide := t.seen[cc("co64")]
	chunks := t.stco
	if wide {
		chunks = t.co64
	}
	c := cursor{b: chunks}
	numChunks := c.u32()
	w := 4
	if wide {
		w = 8
	}
	offsets, ok := c.entries(numChunks, w)
	if !ok {
		return FormatError("chunk offset box too short for its entry_count")
	}
	chunkOffset := func(i uint32) uint64 {
		if wide {
			return binary.BigEndian.Uint64(offsets[8*i:])
		}
		return uint64(binary.BigEndian.Uint32(offsets[4*i:]))
	}
	sc := cursor{b: t.stsc}
	runs := sc.u32()
	entries, ok := sc.entries(runs, 12)
	if !ok {
		return FormatError("'stsc' box too short for its entry_count")
	}
	next := 0
	for r := range int(runs) {
		e := entries[12*r:]
		first := binary.BigEndian.Uint32(e)
		perChunk := binary.BigEndian.Uint32(e[4:])
		if binary.BigEndian.Uint32(e[8:]) != 1 {
			return FormatError("'stsc' sample_description_index other than that of the one sample entry")
		}
		last := numChunks
		if r+1 < int(runs) {
			last = binary.BigEndian.Uint32(entries[12*(r+1):]) - 1
		}
		// The runs start at chunk 1 and at increasing chunks after it,
		// each up to the chunk before the next run.
		if r == 0 && first != 1 || first == 0 || first > last || last > numChunks {
			return FormatError("'stsc' runs that do not cover the chunks in order")
		}
		for ch := first; ch <= last; ch++ {
			off := chunkOffset(ch - 1)
			for range perChunk {
				if next == len(samples) {
					return FormatError("more samples in the chunks than in the sample size box")
				}
				end := off + size(next)
				if end < off {
					return FormatError("sample offset overflows")
				}
				if end > uint64(len(file)) {
					return io.ErrUnexpectedEOF
				}
				samples[next].Data = file[off:end:end]
				*spans = append(*spans, span{off, end})
				next++
				off = end
			}
		}
	}
	if next != len(samples) {
		return FormatError("fewer samples in the chunks than in the sample size box")
	}
	return nil
}

// durations sets the duration of each sample from 'stts' (ISO/IEC
// 14496-12, Section 8.6.1.2), whose runs must count every sample.
func (t *sampleTables) durations(samples []Sample) error {
	c := cursor{b: t.stts}
	runs := c.u32()
	entries, ok := c.entries(runs, 8)
	if !ok {
		return FormatError("'stts' box too short for its entry_count")
	}
	next := 0
	for r := range int(runs) {
		n := binary.BigEndian.Uint32(entries[8*r:])
		d := binary.BigEndian.Uint32(entries[8*r+4:])
		if uint64(n) > uint64(len(samples)-next) {
			return FormatError("more samples in 'stts' than in the track")
		}
		for i := range int(n) {
			samples[next+i].Duration = d
		}
		next += int(n)
	}
	if next != len(samples) {
		return FormatError("fewer samples in 'stts' than in the track")
	}
	return nil
}

// syncSamples marks the sync samples, those that 'stss' (ISO/IEC
// 14496-12, Section 8.6.2) lists in increasing order, or every sample
// when the track has no 'stss' box.
func (t *sampleTables) syncSamples(samples []Sample) error {
	if !t.seen[cc("stss")] {
		for i := range samples {
			samples[i].Sync = true
		}
		return nil
	}
	c := cursor{b: t.stss}
	n := c.u32()
	entries, ok := c.entries(n, 4)
	if !ok {
		return FormatError("'stss' box too short for its entry_count")
	}
	prev := uint32(0)
	for i := range int(n) {
		s := binary.BigEndian.Uint32(entries[4*i:])
		if s <= prev || uint64(s) > uint64(len(samples)) {
			return FormatError("'stss' sample_number out of order or outside the track")
		}
		samples[s-1].Sync = true
		prev = s
	}
	return nil
}

// loopCount returns the number of times the track is played, from the
// edit list of its 'edts' box (ISO/IEC 14496-12, Section 8.6.6), as
// Sequence.LoopCount describes it, for the track tr that it has read and
// the movie timescale movieTimescale. An edit list other than one edit
// of the whole media from its start at the normal rate returns an
// UnsupportedError: an edit that presents part of the media, or the
// media from another time, would not present the samples that Read
// returns.
func (t *trak) loopCount(movieTimescale uint32, tr *Track) (int, error) {
	if !t.hasEdts {
		return 1, nil
	}
	var elst []byte
	var seen bool
	err := eachBox(t.edts, 0, func(b box) error {
		if b.typ != cc("elst") {
			return nil
		}
		elst = b.payload
		return once(&seen, b.typ, "edts")
	})
	if err != nil || !seen {
		return 1, err
	}
	c := cursor{b: elst}
	v, flags := c.fullBox()
	n := c.u32()
	var segment uint64
	var mediaTime int64
	switch v {
	case 0:
		segment, mediaTime = uint64(c.u32()), int64(int32(c.u32()))
	case 1:
		segment, mediaTime = c.uint(8), int64(c.uint(8))
	default:
		if c.short {
			return 0, FormatError("'elst' box too short")
		}
		return 0, UnsupportedError("'elst' box version")
	}
	rate := c.u32() // media_rate_integer and media_rate_fraction
	if c.short && n != 0 {
		return 0, FormatError("'elst' box too short")
	}
	if n != 1 || mediaTime != 0 || rate != 0x10000 || !wholeMedia(segment, movieTimescale, tr) {
		return 0, UnsupportedError("edit list other than one edit of the whole media at the normal rate")
	}
	// ISO/IEC 14496-12, Section 8.6.6.3: with bit 0 of the flags set,
	// the edit list is repeated for the duration of the track.
	if flags&1 == 0 {
		return 1, nil
	}
	if t.indefinite {
		return 0, nil
	}
	if segment == 0 {
		return 0, UnsupportedError("repeated edit of segment_duration 0")
	}
	count := t.duration / segment
	if t.duration%segment != 0 {
		count++
	}
	if count > uint64(maxInt) {
		return 0, UnsupportedError("loop count too large for this platform")
	}
	return max(int(count), 1), nil
}

// wholeMedia reports whether segment units of the movie timescale
// movieTimescale are the duration of the samples of tr, in the timescale
// of its media, rounded down or up to whole units, as a writer converts
// it when the timescales differ.
func wholeMedia(segment uint64, movieTimescale uint32, tr *Track) bool {
	// At most MaxSamples durations of 32 bits each, so the sum fits in
	// 64 bits, and its product with the movie timescale in 128.
	var d uint64
	for _, s := range tr.Samples {
		d += uint64(s.Duration)
	}
	if movieTimescale == 0 {
		// Without a movie timescale, segment_duration has no length.
		return false
	}
	hi, lo := bits.Mul64(d, uint64(movieTimescale))
	ts := uint64(tr.Timescale)
	if hi >= ts {
		// The duration is 2⁶⁴ units of the movie or more, which no
		// segment_duration holds.
		return false
	}
	q, r := bits.Div64(hi, lo, ts)
	return segment == q || (r != 0 && q != math.MaxUint64 && segment == q+1)
}

// checkSequence reports a Sequence that Read would not return: an alpha
// track whose bit depth differs from the colour track's, which AVIF
// Section 4.1 forbids, or whose size or samples, in number or in
// duration, differ from the colour track's, which the specifications do
// not pair.
func checkSequence(s *Sequence) error {
	a := s.Alpha
	if a == nil {
		return nil
	}
	c := &s.Color
	switch {
	case a.Config.BitDepth() != c.Config.BitDepth():
		return FormatError("alpha sequence bit depth differs from the colour sequence's")
	case a.Width != c.Width || a.Height != c.Height:
		return UnsupportedError("alpha sequence size differs from the colour sequence's")
	case len(a.Samples) != len(c.Samples):
		return UnsupportedError("alpha sequence of another number of samples than the colour sequence")
	}
	for i := range c.Samples {
		// The durations are compared in seconds, as their timescales
		// may differ: d_c / t_c = d_a / t_a, whose products of 32-bit
		// fields a uint64 holds.
		if uint64(c.Samples[i].Duration)*uint64(a.Timescale) != uint64(a.Samples[i].Duration)*uint64(c.Timescale) {
			return UnsupportedError("alpha sequence of other sample durations than the colour sequence")
		}
	}
	return nil
}
