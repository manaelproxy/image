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
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/imagetest"
)

// fuzzMaxPixels bounds the primary images that checkDecodeAll decodes, by
// the size that jpeg.DecodeConfig reads from their frame header, so that a
// few bytes declaring a large image do not stall the fuzzer or make it run
// out of memory: DecodeAll allocates what image/jpeg allocates for them,
// and HDR 36 bytes per pixel more. The gain map is no larger than the
// primary image, or is not decoded.
const fuzzMaxPixels = 1 << 16

// FuzzDecodeAll checks that DecodeAll returns a documented error for
// arbitrary bytes, or an Image that holds what it documents, that HDR
// succeeds on every gain map that DecodeAll returns, and that EncodeAll
// writes the Image again, as checkDecodeAll and checkReencode check.
func FuzzDecodeAll(f *testing.F) {
	small := func(u *imagetest.UltraHDR) []byte {
		u.Base, u.GainMap = testBase(f, 16, 12), testGainMap(f, 4, 3, false)
		return u.Assemble()
	}
	f.Add(small(xmpFile(f, &testMetadata, false)))
	f.Add(small(xmpFile(f, &perChannelMetadata, true)))
	f.Add(small(isoFile(f, &testMetadata)))
	both := xmpFile(f, &testMetadata, true)
	both.PrimaryISO, both.GainMapISO = []byte{0, 0, 0, 0}, imagetest.ISO21496(fixture(&perChannelMetadata), false)
	both.ICC = testICC(colorantTags(iccColorants[1].m, 0))
	f.Add(small(both))
	f.Add(testBase(f, 9, 7))
	exif := appendSegment(nil, markerAPP1, exifSignature, testExif)
	user := xmpFile(f, &testMetadata, true)
	user.PrimaryXMP = userXMP
	f.Add(withPrimarySegments(small(user), exif))
	f.Add(withPrimarySegments(testBase(f, 9, 7), append(exif, appendSegment(nil, markerAPP1, xmpNamespace, []byte(testXMP))...)))
	files, _ := filepath.Glob(filepath.Join("testdata", "*.jpg"))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(checkDecodeAll)
}

// checkError fails unless err is one that DecodeAll documents.
func checkError(t *testing.T, what string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%s: undocumented error %v (%T)", what, err, err)
	}
}

// checkDecodeAll decodes data with DecodeAll and checks what DecodeAll
// documents. The primary image is the one image/jpeg reads: DecodeAll
// reads every file that jpeg.Decode reads, its base image is the one
// jpeg.Decode returns, and jpeg.DecodeConfig, which the package
// documentation has a caller use to bound the work, describes it. A file
// whose primary image is larger than fuzzMaxPixels, by jpeg.DecodeConfig,
// is skipped.
func checkDecodeAll(t *testing.T, data []byte) {
	cfg, cerr := jpeg.DecodeConfig(bytes.NewReader(data))
	if cerr == nil && cfg.Width*cfg.Height > fuzzMaxPixels {
		return
	}
	want, werr := jpeg.Decode(bytes.NewReader(data))
	m, err := DecodeAll(bytes.NewReader(data))
	if err != nil {
		checkError(t, "DecodeAll", err)
		if werr == nil {
			t.Fatalf("jpeg.Decode reads the file, DecodeAll failed: %v", err)
		}
		return
	}
	if werr != nil {
		t.Fatalf("DecodeAll succeeded, jpeg.Decode failed: %v", werr)
	}
	if !reflect.DeepEqual(m.Base, want) {
		t.Fatalf("base image %T %v is not the %T %v that jpeg.Decode returns", m.Base, m.Base.Bounds(), want, want.Bounds())
	}
	if cerr != nil {
		t.Fatalf("DecodeAll succeeded, jpeg.DecodeConfig failed: %v", cerr)
	}
	// image/jpeg decodes a frame header of no lines or no columns as an
	// image without pixels, whatever the other dimension.
	bb := m.Base.Bounds()
	if bb.Size() != image.Pt(cfg.Width, cfg.Height) && (!bb.Empty() || cfg.Width*cfg.Height != 0) ||
		bb.Min != (image.Point{}) || m.Base.ColorModel() != cfg.ColorModel {
		t.Fatalf("base image %T %v, jpeg.DecodeConfig %dx%d %v", m.Base, bb, cfg.Width, cfg.Height, cfg.ColorModel)
	}
	if m.Primaries != iccPrimaries(m.ICCProfile) {
		t.Fatalf("Primaries %v from an ICC profile of %d bytes", m.Primaries, len(m.ICCProfile))
	}
	checkExifXMP(t, data, m)
	checkReencode(t, m)
	if m.GainMap == nil {
		if m.Metadata != nil {
			t.Fatal("Metadata without a gain map")
		}
		if m.GainMapError != nil {
			checkError(t, "GainMapError", m.GainMapError)
		}
		if _, err := m.HDR(2); !errors.Is(err, ErrNoGainMap) {
			t.Fatalf("HDR without a gain map: %v", err)
		}
		return
	}
	if m.GainMapError != nil || m.Metadata == nil {
		t.Fatalf("gain map with GainMapError %v and Metadata %v", m.GainMapError, m.Metadata)
	}
	switch m.GainMap.(type) {
	case *image.Gray, *image.YCbCr:
	default:
		t.Fatalf("gain map of type %T", m.GainMap)
	}
	gb, bb := m.GainMap.Bounds(), m.Base.Bounds()
	if gb.Min != (image.Point{}) || gb.Dx() > bb.Dx() || gb.Dy() > bb.Dy() {
		t.Fatalf("gain map %v for a %v base image", gb, bb)
	}
	md := m.Metadata.internal()
	if err := md.Validate(); err != nil {
		t.Fatalf("Metadata %+v: %v", m.Metadata, err)
	}
	for _, boost := range []float64{1, 3, math.Inf(1)} {
		hdr, err := m.HDR(boost)
		if err != nil {
			// A finite gain whose result float32 cannot hold.
			var ue UnsupportedError
			if !errors.As(err, &ue) {
				t.Fatalf("HDR(%g): %v", boost, err)
			}
			continue
		}
		if hdr.Rect != bb || len(hdr.Pix) != 3*bb.Dx()*bb.Dy() {
			t.Fatalf("HDR(%g) is %v with %d samples for a %v base image", boost, hdr.Rect, len(hdr.Pix), bb)
		}
	}
}

// checkExifXMP checks the Exif and XMP that DecodeAll returned in m for
// the file data: the Exif of the primary image's first Exif segment, or
// nil for an empty one, and its XMP packet as the file holds it when the
// file signals no gain map, and otherwise nil or a packet that fits a
// segment, which parseRDF reads, of properties in none of the hdrgm,
// Container and Item namespaces.
func checkExifXMP(t *testing.T, data []byte, m *Image) {
	t.Helper()
	primary, err := scanJPEG(data)
	if err != nil {
		t.Fatalf("DecodeAll read a file that scanJPEG rejects: %v", err)
	}
	if !bytes.Equal(m.Exif, primary.exif) || (m.Exif == nil) != (len(primary.exif) == 0) {
		t.Fatalf("Exif %q, from the segment %q", m.Exif, primary.exif)
	}
	_, ok, err := signalled(primary)
	if !ok && err == nil {
		if !bytes.Equal(m.XMP, primary.xmp) || (m.XMP == nil) != (len(primary.xmp) == 0) {
			t.Fatalf("XMP %q of a file without a gain map, from the segment %q", m.XMP, primary.xmp)
		}
		return
	}
	if m.XMP == nil {
		return
	}
	if len(m.XMP) > maxXMP {
		t.Fatalf("XMP of %d bytes, more than a segment holds", len(m.XMP))
	}
	p, err := parseRDF(m.XMP, math.MaxInt)
	if err != nil {
		t.Fatalf("XMP %q that parseRDF rejects: %v", m.XMP, err)
	}
	if len(p.props) == 0 {
		t.Fatalf("XMP %q without properties", m.XMP)
	}
	for _, ns := range p.namespaces() {
		if ns == nsHDRGM || ns == nsContainer || ns == nsItem {
			t.Fatalf("XMP %q in the namespace %s", m.XMP, ns)
		}
	}
}

// fuzzReencodePixels bounds the base images that checkReencode writes
// again, which takes longer than decoding them.
const fuzzReencodePixels = 1 << 12

// checkReencode checks that EncodeAll writes again an Image that DecodeAll
// returned, as EncodeAll documents, and that DecodeAll reads back its
// sizes, its ICC profile and its metadata, as the ISO 21496-1 fractions
// round it. EncodeAll returns a FormatError instead for what it documents
// that the format cannot hold and DecodeAll may return: an empty base
// image, which image/jpeg decodes from a frame header of no lines, and
// metadata that those fractions cannot hold, or that their rounding makes
// invalid, since XMP metadata holds any float64. It does so too for Exif
// that does not start with a byte-order mark, which DecodeAll returns as
// the file holds it, and for XMP of a file with a gain map whose packet
// merged with the container's is longer than a segment holds; the image
// is then written again without it.
func checkReencode(t *testing.T, m *Image) {
	bb := m.Base.Bounds()
	if bb.Dx()*bb.Dy() > fuzzReencodePixels {
		return
	}
	if !bb.Empty() {
		exifOK := len(m.Exif) == 0 || bytes.HasPrefix(m.Exif, exifLittleEndian) || bytes.HasPrefix(m.Exif, exifBigEndian)
		xmpOK := true
		if m.GainMap != nil && len(m.XMP) != 0 {
			p, err := parseRDF(m.XMP, math.MaxInt)
			if err != nil {
				t.Fatalf("DecodeAll returned XMP %q that EncodeAll cannot merge: %v", m.XMP, err)
			}
			_, xmpOK = primaryXMP(math.MaxUint32, p, maxXMP)
		}
		if !exifOK || !xmpOK {
			var fe FormatError
			if err := EncodeAll(io.Discard, m, nil); !errors.As(err, &fe) {
				t.Fatalf("EncodeAll of Exif %q and XMP of %d bytes: %v, want a FormatError", m.Exif, len(m.XMP), err)
			}
			c := *m
			if !exifOK {
				c.Exif = nil
			}
			if !xmpOK {
				c.XMP = nil
			}
			m = &c
		}
	}
	var want gainmap.Metadata
	fits := !bb.Empty()
	if fits && m.Metadata != nil {
		md := m.Metadata.internal()
		iso, err := toISO(&md)
		if err == nil {
			want = iso.metadata()
			err = want.Validate()
		}
		fits = err == nil
	}
	var buf bytes.Buffer
	err := EncodeAll(&buf, m, &Options{Quality: 50, GainMapQuality: 50})
	if !fits {
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Fatalf("EncodeAll of a %v base image and metadata %+v: %v, want a FormatError", bb, m.Metadata, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("EncodeAll of the decoded image: %v", err)
	}
	d, err := DecodeAll(&buf)
	if err != nil {
		t.Fatalf("DecodeAll of the image written again: %v", err)
	}
	if d.Base.Bounds() != bb || !bytes.Equal(d.ICCProfile, m.ICCProfile) || d.Primaries != m.Primaries {
		t.Fatalf("written again as a %v base image with %v primaries and an ICC profile of %d bytes, from %v, %v and %d bytes",
			d.Base.Bounds(), d.Primaries, len(d.ICCProfile), bb, m.Primaries, len(m.ICCProfile))
	}
	checkDecodedMetadata(t, d, m)
	if m.GainMap == nil {
		if d.GainMap != nil || d.GainMapError != nil {
			t.Fatalf("gain map %v, %v in a file written without one", d.GainMap, d.GainMapError)
		}
		return
	}
	if d.GainMap == nil || d.GainMap.Bounds() != m.GainMap.Bounds() || d.Metadata.internal() != want {
		t.Fatalf("written again with gain map %v (%v) and metadata %+v, want %v and %+v",
			d.GainMap, d.GainMapError, d.Metadata, m.GainMap.Bounds(), want)
	}
}

// FuzzDecodeAllParts assembles an Ultra HDR file from metadata that the
// fuzzer chooses, and checks it as FuzzDecodeAll does. In FuzzDecodeAll, a
// mutation that changes the length of a segment moves the gain map image
// away from where the GContainer directory and the MPF segment locate it,
// so that the fuzzer reaches what DecodeAll reads after locating it only
// by chance. Here imagetest.UltraHDR.Assemble lays out the container
// around the metadata instead: it writes the length of the gain map image
// where the primary image's XMP packet has "{length}", and an MPF segment
// when flags&1 is set. Bits 1 and 2 of flags choose the gain map image,
// grayscale or in colour, a quarter of the size of the base image or as
// large, or of another aspect ratio; bit 3 makes the base image grayscale;
// and bit 4 moves the ICC profile to the gain map image.
func FuzzDecodeAllParts(f *testing.F) {
	const length = "{length}"
	primary := strings.Replace(imagetest.PrimaryXMP(1234567), "1234567", length, 1)
	ours := strings.Replace(string(mergedXMP(1234567, nil)), "1234567", length, 1)
	xmp := func(md *gainmap.Metadata) string { return imagetest.GainMapXMP(fixture(md)) }
	iso := func(md *gainmap.Metadata, useBase bool) []byte { return imagetest.ISO21496(fixture(md), useBase) }
	p3 := testICC(map[string][]byte{"cicp": cicpTag(12)})
	version := []byte{0, 0, 0, 0}
	f.Add(uint8(0), primary, xmp(&testMetadata), []byte(nil), []byte(nil), []byte(nil))
	f.Add(uint8(1), "", "", version, iso(&perChannelMetadata, true), []byte(nil))
	f.Add(uint8(1|1<<1), ours, string(gainMapXMP(&perChannelMetadata)), version, iso(&testMetadata, false), p3)
	f.Add(uint8(1|2<<1|1<<3|1<<4), primary, xmp(&perChannelMetadata), []byte(nil), []byte(nil), p3)
	f.Add(uint8(3<<1), primary, xmp(&testMetadata), version, []byte{0, 1, 0, 0}, []byte(nil))
	f.Add(uint8(1), "", strings.Replace(xmp(&testMetadata), `"False"`, `"True"`, 1), version, []byte(nil), []byte(nil))
	f.Add(uint8(1), strings.Replace(userXMP(1234567), "1234567", length, 1), xmp(&testMetadata), []byte(nil), []byte(nil), []byte(nil))
	f.Add(uint8(1), testXMP, "", version, iso(&testMetadata, true), []byte(nil))

	bases := [2][]byte{testBase(f, 16, 12), encodeJPEG(f, testGray(16, 12))}
	gainMaps := [4][]byte{
		testGainMap(f, 4, 3, false), testGainMap(f, 4, 3, true),
		testGainMap(f, 16, 12, false), testGainMap(f, 8, 3, false),
	}
	f.Fuzz(func(t *testing.T, flags uint8, primaryXMP, gainMapXMP string, primaryISO, gainMapISO, icc []byte) {
		// Every part goes in one segment, with room for its identifier,
		// and the length of the gain map image in place of "{length}".
		const maxPart = 0xffff - 64
		if len(primaryXMP) > maxPart || len(gainMapXMP) > maxPart || len(primaryISO) > maxPart ||
			len(gainMapISO) > maxPart || len(icc) > maxPart {
			return
		}
		orNil := func(b []byte) []byte {
			if len(b) == 0 {
				return nil
			}
			return b
		}
		u := &imagetest.UltraHDR{
			Base:       bases[flags>>3&1],
			GainMap:    gainMaps[flags>>1&3],
			GainMapXMP: gainMapXMP,
			PrimaryISO: orNil(primaryISO),
			GainMapISO: orNil(gainMapISO),
			MPF:        flags&1 != 0,
		}
		if primaryXMP != "" && strings.Count(primaryXMP, length) <= 1 {
			u.PrimaryXMP = func(n int) string { return strings.Replace(primaryXMP, length, strconv.Itoa(n), 1) }
		}
		if flags&(1<<4) != 0 {
			u.GainMapICC = orNil(icc)
		} else {
			u.ICC = orNil(icc)
		}
		checkDecodeAll(t, u.Assemble())
	})
}

// isDocumented reports whether err is a FormatError or an UnsupportedError,
// or one of internal/gainmap that publicError makes one.
func isDocumented(err error) bool {
	var fe FormatError
	var ue UnsupportedError
	err = publicError(err)
	return errors.As(err, &fe) || errors.As(err, &ue)
}

// FuzzScanJPEG checks that scanJPEG returns io.ErrUnexpectedEOF or a
// FormatError for arbitrary bytes, or the image at their start: one that
// ends with EOI within them, is read the same whatever follows it, holds
// the MPF payload where mpfPos says, and of which every prefix is
// truncated.
func FuzzScanJPEG(f *testing.F) {
	f.Add(testBase(f, 9, 7))
	f.Add(xmpFile(f, &testMetadata, true).Assemble())
	f.Add(isoFile(f, &perChannelMetadata).Assemble())
	// Fill bytes, a restart marker and stuffing in the entropy-coded data.
	f.Add([]byte{0xff, 0xd8, 0xff, 0xff, 0xda, 0, 2, 1, 0xff, 0, 0xff, 0xd0, 2, 0xff, 0xff, 0xd9})
	f.Fuzz(func(t *testing.T, b []byte) {
		img, err := scanJPEG(b)
		if err != nil {
			var fe FormatError
			if !errors.As(err, &fe) && err != io.ErrUnexpectedEOF {
				t.Fatalf("undocumented error %v (%T)", err, err)
			}
			return
		}
		if img.size < 8 || img.size > len(b) || b[img.size-2] != 0xff || b[img.size-1] != markerEOI {
			t.Fatalf("image of %d bytes in %d", img.size, len(b))
		}
		if img.mpf != nil && (img.mpfPos+len(img.mpf) > img.size || !bytes.Equal(b[img.mpfPos:img.mpfPos+len(img.mpf)], img.mpf)) {
			t.Fatalf("MPF payload of %d bytes is not at %d", len(img.mpf), img.mpfPos)
		}
		again, err := scanJPEG(append(b[:img.size:img.size], 0xff, 0x00))
		if err != nil || !reflect.DeepEqual(again, img) {
			t.Fatalf("followed by other bytes, the image is read as %+v (%v), not %+v", again, err, img)
		}
		for _, n := range []int{img.size - 1, img.size / 2, img.size / 7} {
			if _, err := scanJPEG(b[:n]); err != io.ErrUnexpectedEOF {
				t.Fatalf("the first %d of the image's %d bytes: %v, want io.ErrUnexpectedEOF", n, img.size, err)
			}
		}
	})
}

// FuzzParseMPF checks that parseMPF returns a FormatError for arbitrary
// bytes, or entries that it reads back in either byte order, and that
// mpfCandidates returns a FormatError for them, or images that lie after
// the primary image and within the file, where the entries place them,
// and do not overlap.
func FuzzParseMPF(f *testing.F) {
	entries := []mpEntry{{size: 100}, {size: 50, offset: 180}, {size: 100, offset: 230}}
	f.Add(mpfSegment(binary.BigEndian, entries, 3), uint16(20), uint32(200), uint32(800))
	f.Add(mpfSegment(binary.LittleEndian, entries, -1), uint16(20), uint32(200), uint32(800))
	f.Add(appendMPF(nil, 1000, 900, 300), uint16(60), uint32(2000), uint32(2600))
	primary, err := scanJPEG(xmpFile(f, &testMetadata, true).Assemble())
	if err != nil {
		f.Fatal(err)
	}
	f.Add(primary.mpf, uint16(primary.mpfPos), uint32(2*primary.size), uint32(1<<20))
	f.Fuzz(func(t *testing.T, d []byte, mpfPos uint16, primarySize, n uint32) {
		entries, err := parseMPF(d)
		if err != nil {
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("parseMPF: undocumented error %v (%T)", err, err)
			}
			return
		}
		if len(entries) == 0 {
			t.Fatal("parseMPF returned no entries")
		}
		for _, bo := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			if got, err := parseMPF(mpfSegment(bo, entries, len(entries))); err != nil || !slices.Equal(got, entries) {
				t.Fatalf("%v written in %v is read as %v (%v)", entries, bo, got, err)
			}
		}
		// The sizes are halved to fit an int of 32 bits.
		pos, size, total := int(mpfPos), int(primarySize>>1), int(n>>1)
		spans, err := mpfCandidates(entries, pos, size, total)
		if err != nil {
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("mpfCandidates: undocumented error %v (%T)", err, err)
			}
			return
		}
		if len(spans) != len(entries)-1 {
			t.Fatalf("%d images for %d entries", len(spans), len(entries))
		}
		for k, s := range spans {
			e := entries[k+1]
			if uint64(s.off) != uint64(pos)+uint64(e.offset) || uint64(s.size) != uint64(e.size) ||
				s.size == 0 || s.off < size || s.off+s.size > total {
				t.Fatalf("image %v for entry %+v of a %d-byte primary image in a %d-byte file", s, e, size, total)
			}
			for _, o := range spans[:k] {
				if s.off < o.off+o.size && o.off < s.off+s.size {
					t.Fatalf("images %v and %v overlap", o, s)
				}
			}
		}
	})
}

// FuzzParseXMP checks that parseXMP returns a FormatError for arbitrary
// bytes, or a packet of which gainMapSpan returns a FormatError or an
// UnsupportedError, or a gain map image within the file after the primary
// image, and metadata returns such an error or valid metadata, which
// gainMapXMP writes as the packet that is read as the same.
func FuzzParseXMP(f *testing.F) {
	f.Add([]byte(imagetest.PrimaryXMP(300)), uint32(2000), uint32(2600))
	f.Add(mergedXMP(300, nil), uint32(2000), uint32(2600))
	f.Add([]byte(imagetest.GainMapXMP(fixture(&perChannelMetadata))), uint32(0), uint32(0))
	f.Add(gainMapXMP(&testMetadata), uint32(0), uint32(0))
	f.Add([]byte(strings.Replace(imagetest.PrimaryXMP(300), `Item:Mime="image/jpeg"/>`,
		`Item:Mime="image/jpeg" Item:Padding="10"/>`, 1)), uint32(2000), uint32(2620))
	f.Fuzz(func(t *testing.T, b []byte, primarySize, n uint32) {
		p, err := parseXMP(b)
		if err != nil {
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("parseXMP: undocumented error %v (%T)", err, err)
			}
			return
		}
		p.version()
		// The sizes are halved to fit an int of 32 bits.
		size, total := int(primarySize>>1), int(n>>1)
		s, found, err := p.gainMapSpan(size, total)
		switch {
		case err != nil:
			if !isDocumented(err) {
				t.Fatalf("gainMapSpan: undocumented error %v (%T)", err, err)
			}
		case found && !p.hasDirectory:
			t.Fatal("a gain map image without a Container:Directory")
		case found && (s.size == 0 || s.off < size || s.off+s.size > total):
			t.Fatalf("gain map image %v of a %d-byte primary image in a %d-byte file", s, size, total)
		}
		md, err := p.metadata()
		if err != nil {
			if !isDocumented(err) {
				t.Fatalf("metadata: undocumented error %v (%T)", err, err)
			}
			return
		}
		if err := md.Validate(); err != nil {
			t.Fatalf("metadata %+v: %v", md, err)
		}
		q, err := parseXMP(gainMapXMP(&md))
		if err != nil {
			t.Fatalf("gainMapXMP(%+v): %v", md, err)
		}
		if got, err := q.metadata(); err != nil || got != md {
			t.Fatalf("metadata %+v written by gainMapXMP is read as %+v (%v)", md, got, err)
		}
	})
}

// FuzzParseISO checks that parseISO returns a FormatError or an
// UnsupportedError for arbitrary bytes, or valid metadata, which toISO
// holds exactly, since the nearest fraction to each value is the one it
// was read from, and which appendISO and gainMapXMP write as ISO 21496-1
// and XMP metadata that are read as the same, so that an Image that
// DecodeAll reads from ISO 21496-1 metadata is written again with the
// metadata it had, in both kinds.
func FuzzParseISO(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0})
	f.Add(imagetest.ISO21496(fixture(&testMetadata), true))
	f.Add(imagetest.ISO21496(fixture(&perChannelMetadata), false))
	fr, err := toISO(&perChannelMetadata)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(appendISO(nil, &fr))
	// A common denominator of 4, and the backward direction.
	common := []byte{0, 0, 0, 0, isoCommonDenominator, 0, 0, 0, 4, 0, 0, 0, 1, 0, 0, 0, 12, 0xff, 0xff, 0xff, 0xfe, 0, 0, 0, 10, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 1}
	f.Add(common)
	f.Add(append(common[:4:4], append([]byte{common[4] | isoBackwardDirection}, common[5:]...)...))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := parseISO(b)
		if err != nil {
			if !isDocumented(err) {
				t.Fatalf("undocumented error %v (%T)", err, err)
			}
			return
		}
		if err := m.md.Validate(); err != nil {
			t.Fatalf("metadata %+v: %v", m.md, err)
		}
		fr, err := toISO(&m.md)
		if err != nil {
			t.Fatalf("toISO(%+v): %v", m.md, err)
		}
		if got := fr.metadata(); got != m.md {
			t.Fatalf("metadata %+v rounded to fractions as %+v", m.md, got)
		}
		again, err := parseISO(appendISO(nil, &fr))
		if err != nil || again.md != m.md || !again.useBaseColorSpace {
			t.Fatalf("metadata %+v written by appendISO is read as %+v (%v)", m.md, again, err)
		}
		p, err := parseXMP(gainMapXMP(&m.md))
		if err != nil {
			t.Fatalf("gainMapXMP(%+v): %v", m.md, err)
		}
		if got, err := p.metadata(); err != nil || got != m.md {
			t.Fatalf("metadata %+v written by gainMapXMP is read as %+v (%v)", m.md, got, err)
		}
	})
}

// FuzzEncodeAll checks that EncodeAll returns a documented error for an
// Image built from arbitrary values, or a file that DecodeAll reads back
// with the images' sizes and the metadata, within the rounding to ISO
// 21496-1 fractions, that both kinds of metadata in it agree on, and that
// libultrahdr's and the decoder's way of locating the gain map agree on.
// The Exif and XMP are arbitrary too: EncodeAll must return a FormatError
// for what checkMetadata rejects, and write the rest, as
// checkEncodedMetadata checks.
func FuzzEncodeAll(f *testing.F) {
	f.Add(uint8(64), uint8(48), uint8(16), uint8(12), uint8(0), 75, 85, int16(-32), int16(160), int16(128), int16(1), int16(1), int16(0), int16(160), 0.0, []byte(nil), []byte(nil))
	f.Add(uint8(9), uint8(7), uint8(3), uint8(3), uint8(0x0f), 0, 101, int16(0), int16(0), int16(64), int16(0), int16(0), int16(0), int16(1), 1.0/3, testExif, []byte(testXMP))
	f.Add(uint8(5), uint8(5), uint8(6), uint8(6), uint8(0x02), 50, 50, int16(10), int16(5), int16(64), int16(1), int16(1), int16(0), int16(64), math.Pi, []byte("II*\x00"), []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`))
	f.Add(uint8(8), uint8(8), uint8(2), uint8(2), uint8(0x80), 50, 50, int16(0), int16(64), int16(64), int16(1), int16(1), int16(0), int16(64), 0.0, testExif, []byte("not XML"))
	f.Fuzz(func(t *testing.T, w, h, mw, mh, flags uint8, q, gq int, lo, hi, gamma, osdr, ohdr, cmin, cmax int16, extra float64, exif, xmp []byte) {
		base := testRGBA(image.Rect(0, 0, int(w), int(h)))
		var gm image.Image
		if flags&1 != 0 {
			gm = testRGBA(image.Rect(0, 0, int(mw), int(mh)))
		} else {
			gm = testGray(int(mw), int(mh))
		}
		md := gainmap.Uniform(float64(hi) / 64)
		for c := range 3 {
			md.GainMapMin[c] = float64(lo) / 64
			md.Gamma[c] = float64(gamma) / 64
			md.OffsetSDR[c], md.OffsetHDR[c] = float64(osdr)/64, float64(ohdr)/64
		}
		md.HDRCapacityMin, md.HDRCapacityMax = float64(cmin)/64, float64(cmax)/64
		// One field of one channel takes an arbitrary value.
		switch flags >> 4 & 7 {
		case 1:
			md.GainMapMax[1] = extra
		case 2:
			md.Gamma[2] = extra
		case 3:
			md.OffsetHDR[0] = extra
		case 4:
			md.HDRCapacityMax = extra
		}
		m := &Image{Base: base, GainMap: gm, Metadata: publicMetadata(&md)}
		if flags&2 != 0 {
			m.ICCProfile = testICC(map[string][]byte{"cicp": cicpTag(12)})
			m.Primaries = Primaries(flags >> 2 & 3)
		}
		if flags&0x80 != 0 {
			m.GainMap, m.Metadata = nil, nil
		}
		m.Exif, m.XMP = exif, xmp
		var buf bytes.Buffer
		if err := EncodeAll(&buf, m, &Options{Quality: q, GainMapQuality: gq}); err != nil {
			var fe FormatError
			var ue UnsupportedError
			if !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Fatalf("EncodeAll: undocumented error %v (%T)", err, err)
			}
			if buf.Len() != 0 {
				t.Fatal("EncodeAll wrote before returning an error")
			}
			return
		}
		file := buf.Bytes()
		d, err := DecodeAll(bytes.NewReader(file))
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		if d.Base.Bounds().Size() != base.Bounds().Size() || !bytes.Equal(d.ICCProfile, m.ICCProfile) {
			t.Fatalf("base image %v and ICC profile of %d bytes", d.Base.Bounds(), len(d.ICCProfile))
		}
		checkEncodedMetadata(t, file, m)
		if m.GainMap == nil {
			if d.GainMap != nil || d.GainMapError != nil {
				t.Fatalf("gain map %v, %v in a file written without one", d.GainMap, d.GainMapError)
			}
			return
		}
		if d.GainMapError != nil || d.GainMap.Bounds().Size() != gm.Bounds().Size() {
			t.Fatalf("gain map %v: %v", d.GainMap, d.GainMapError)
		}
		got, want := d.Metadata.internal(), md
		near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-9*max(1, math.Abs(b)) }
		ok := near(got.HDRCapacityMin, want.HDRCapacityMin) && near(got.HDRCapacityMax, want.HDRCapacityMax)
		for c := range 3 {
			ok = ok && near(got.GainMapMin[c], want.GainMapMin[c]) && near(got.GainMapMax[c], want.GainMapMax[c]) &&
				near(got.Gamma[c], want.Gamma[c]) && near(got.OffsetSDR[c], want.OffsetSDR[c]) && near(got.OffsetHDR[c], want.OffsetHDR[c])
		}
		if !ok {
			t.Fatalf("Metadata %+v, want %+v", got, want)
		}
		primary, err := scanJPEG(file)
		if err != nil {
			t.Fatal(err)
		}
		img, err := scanJPEG(file[primary.size:])
		if err != nil {
			t.Fatal(err)
		}
		px, err := parseXMP(img.xmp)
		if err != nil {
			t.Fatal(err)
		}
		fromXMP, err := px.metadata()
		if err != nil || fromXMP != got {
			t.Fatalf("XMP metadata %+v (%v), ISO 21496-1 metadata %+v", fromXMP, err, got)
		}
		entries, err := parseMPF(primary.mpf)
		if err != nil {
			t.Fatal(err)
		}
		if spans, err := mpfCandidates(entries, primary.mpfPos, primary.size, len(file)); err != nil ||
			len(spans) != 1 || spans[0] != (span{primary.size, len(file) - primary.size}) {
			t.Fatalf("MPF lists %v: %v", spans, err)
		}
	})
}

// checkEncodedMetadata checks the Exif and XMP of m in the file that
// EncodeAll wrote: the Exif in an APP1 segment of the primary image after
// SOI, of which there is none for no Exif, and the XMP in the first APP1
// segment of the XMP namespace, as given for an image without a gain map
// and with the properties of m.XMP otherwise.
func checkEncodedMetadata(t *testing.T, file []byte, m *Image) {
	t.Helper()
	segs := headerSegments(t, file)
	gotExif := segs[0].marker == markerAPP1 && bytes.HasPrefix(segs[0].payload, []byte(exifSignature))
	if gotExif != (len(m.Exif) != 0) || gotExif && !bytes.Equal(segs[0].payload[len(exifSignature):], m.Exif) {
		t.Fatalf("first segment 0x%02x %q, for Exif %q", segs[0].marker, segs[0].payload, m.Exif)
	}
	primary, err := scanJPEG(file)
	if err != nil {
		t.Fatal(err)
	}
	if m.GainMap == nil {
		if !bytes.Equal(primary.xmp, m.XMP) {
			t.Fatalf("XMP %q, want %q", primary.xmp, m.XMP)
		}
		return
	}
	if len(m.XMP) == 0 {
		if !bytes.Equal(primary.xmp, mergedXMP(int64(len(file)-primary.size), nil)) {
			t.Fatalf("XMP %q without XMP to merge", primary.xmp)
		}
		return
	}
	p, err := parseRDF(m.XMP, math.MaxInt)
	if err != nil {
		t.Fatalf("EncodeAll wrote XMP that parseRDF rejects: %v", err)
	}
	q, err := parseRDF(primary.xmp, math.MaxInt)
	if err != nil {
		t.Fatalf("parseRDF of the merged packet: %v", err)
	}
	if got, want := canonicalRDF(q, nsHDRGM, nsContainer), canonicalRDF(p); !slices.Equal(got, want) || q.about != p.about {
		t.Fatalf("merged XMP about %q holds %q, want about %q %q", q.about, got, p.about, want)
	}
}

// FuzzPrimaryXMP checks that parseRDF returns a FormatError for arbitrary
// bytes, or properties that primaryXMP merges into a packet that is read
// as the container's and that parseRDF reads the same properties from,
// unless they use the container's namespaces, which EncodeAll rejects.
func FuzzPrimaryXMP(f *testing.F) {
	f.Add([]byte(testXMP))
	f.Add([]byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`))
	f.Add([]byte(`<rdf:RDF xmlns:rdf="` + nsRDF + `" xml:lang="de"><rdf:Description rdf:about="u:a" xmlns:a="u:a" a:b="c" rdf:type="u:t"><a:d><a:e a:f="g"/></a:d></rdf:Description></rdf:RDF>`))
	f.Add([]byte(imagetest.PrimaryXMP(300)))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := parseRDF(b, math.MaxInt)
		if err != nil {
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("parseRDF: undocumented error %v (%T)", err, err)
			}
			return
		}
		// parseRDF counts no more bytes for the properties than appendRDF
		// writes them in, and no tag is longer than the packet.
		attrs, elems, _ := p.appendRDF(newRDFPrefixes(map[string]string{"x": nsX, "rdf": nsRDF}), "", math.MaxInt)
		if n := len(attrs) + len(elems); n >= len(b) {
			if _, err := parseRDF(b, n); err != nil {
				t.Fatalf("parseRDF with a limit of the %d bytes that the properties are written in: %v", n, err)
			}
		}
		for _, ns := range p.namespaces() {
			if ns == nsHDRGM || ns == nsContainer || ns == nsItem {
				return
			}
		}
		checkMerged(t, p, 1234)
	})
}

// genericImage has only the methods of image.Image, so that neither
// EncodeAll nor image/jpeg recognises the type of the image it holds, nor
// an Opaque method, and both see only its colour model and colours.
type genericImage struct{ m image.Image }

func (g genericImage) ColorModel() color.Model { return g.m.ColorModel() }
func (g genericImage) Bounds() image.Rectangle { return g.m.Bounds() }
func (g genericImage) At(x, y int) color.Color { return g.m.At(x, y) }

// fuzzKinds is the number of kinds of image that fuzzImage makes.
const fuzzKinds = 13

// fuzzRatios are the subsample ratios of the *image.YCbCr and
// *image.NYCbCrA images of fuzzImage.
var fuzzRatios = []image.YCbCrSubsampleRatio{
	image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420,
	image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410,
}

// fuzzImage returns an image of bounds r whose samples repeat data.
// k%fuzzKinds selects one of the types of the image package, or a
// genericImage of one of them, and the rest of k the size of a palette,
// a subsample ratio or the type that a genericImage holds. opaque makes an
// image with alpha opaque; a premultiplied image is made valid, with no
// colour sample above its alpha.
func fuzzImage(k uint8, opaque bool, r image.Rectangle, data []byte) image.Image {
	return fuzzKind(int(k%fuzzKinds), int(k/fuzzKinds), opaque, r, data)
}

func fuzzKind(kind, variant int, opaque bool, r image.Rectangle, data []byte) image.Image {
	px := func(i, size int) []byte {
		b := make([]byte, size)
		if len(data) > 0 {
			for j := range b {
				b[j] = data[(i*size+j)%len(data)]
			}
		}
		return b
	}
	alpha := func(a byte) byte {
		if opaque {
			return 0xff
		}
		return a
	}
	switch kind {
	case 0:
		p := make(color.Palette, variant%16+1)
		for i := range p {
			c := px(i, 4)
			p[i] = color.NRGBA{c[0], c[1], c[2], alpha(c[3])}
		}
		m := image.NewPaletted(r, p)
		for i := range m.Pix {
			m.Pix[i] = px(i, 1)[0] % uint8(len(p))
		}
		return m
	case 1:
		m := image.NewGray(r)
		for i := range m.Pix {
			m.Pix[i] = px(i, 1)[0]
		}
		return m
	case 2:
		m := image.NewGray16(r)
		for i := 0; i < len(m.Pix); i += 2 {
			copy(m.Pix[i:], px(i/2, 2))
		}
		return m
	case 3:
		m := image.NewNRGBA(r)
		for i := 0; i < len(m.Pix); i += 4 {
			copy(m.Pix[i:], px(i/4, 4))
			m.Pix[i+3] = alpha(m.Pix[i+3])
		}
		return m
	case 4:
		m := image.NewNRGBA64(r)
		for i := 0; i < len(m.Pix); i += 8 {
			copy(m.Pix[i:], px(i/8, 8))
			m.Pix[i+6], m.Pix[i+7] = alpha(m.Pix[i+6]), alpha(m.Pix[i+7])
		}
		return m
	case 5:
		m := image.NewRGBA(r)
		for i := 0; i < len(m.Pix); i += 4 {
			b := px(i/4, 4)
			a := alpha(b[3])
			m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = min(b[0], a), min(b[1], a), min(b[2], a), a
		}
		return m
	case 6:
		m := image.NewRGBA64(r)
		for i := 0; i < len(m.Pix); i += 8 {
			b := px(i/8, 8)
			a := uint16(alpha(b[6]))<<8 | uint16(alpha(b[7]))
			for j := range 3 {
				v := min(uint16(b[2*j])<<8|uint16(b[2*j+1]), a)
				m.Pix[i+2*j], m.Pix[i+2*j+1] = uint8(v>>8), uint8(v)
			}
			m.Pix[i+6], m.Pix[i+7] = uint8(a>>8), uint8(a)
		}
		return m
	case 7:
		m := image.NewAlpha(r)
		for i := range m.Pix {
			m.Pix[i] = alpha(px(i, 1)[0])
		}
		return m
	case 8:
		m := image.NewAlpha16(r)
		for i := 0; i < len(m.Pix); i += 2 {
			b := px(i/2, 2)
			m.Pix[i], m.Pix[i+1] = alpha(b[0]), alpha(b[1])
		}
		return m
	case 9:
		m := image.NewCMYK(r)
		for i := 0; i < len(m.Pix); i += 4 {
			copy(m.Pix[i:], px(i/4, 4))
		}
		return m
	case 10, 11:
		// image.NewYCbCr halves coordinates by truncating division, which
		// makes the chroma planes too small for a negative origin, and At
		// then panics, so the image is moved to a non-negative one.
		r = r.Sub(image.Pt(min(r.Min.X, 0), min(r.Min.Y, 0)))
		ratio := fuzzRatios[variant%len(fuzzRatios)]
		var y *image.YCbCr
		var m image.Image
		if kind == 10 {
			y = image.NewYCbCr(r, ratio)
			m = y
		} else {
			c := image.NewNYCbCrA(r, ratio)
			for i := range c.A {
				c.A[i] = alpha(px(i, 1)[0] ^ 0x5a)
			}
			y, m = &c.YCbCr, c
		}
		for i := range y.Y {
			y.Y[i] = px(i, 1)[0]
		}
		for i := range y.Cb {
			b := px(i, 2)
			y.Cb[i], y.Cr[i] = b[0], b[1]
		}
		return m
	default:
		return genericImage{fuzzKind(variant%(fuzzKinds-1), variant, opaque, r, data)}
	}
}

// opaqueView shows the colours of an image unassociated with alpha, as
// GenerateGainMap reads them, each made opaque: the samples of an
// *image.NRGBA as they are, and the colours of any other image as
// color.NRGBA64Model converts them.
type opaqueView struct{ m image.Image }

func (v opaqueView) ColorModel() color.Model { return color.NRGBA64Model }
func (v opaqueView) Bounds() image.Rectangle { return v.m.Bounds() }
func (v opaqueView) At(x, y int) color.Color {
	var c color.NRGBA64
	if n, ok := v.m.(*image.NRGBA); ok {
		s := n.NRGBAAt(x, y)
		c = color.NRGBA64{uint16(s.R) * 0x101, uint16(s.G) * 0x101, uint16(s.B) * 0x101, 0}
	} else {
		c = color.NRGBA64Model.Convert(v.m.At(x, y)).(color.NRGBA64)
	}
	c.A = 0xffff
	return c
}

// checkCoded fails unless got is what image/jpeg decodes from img encoded
// at quality q, which is the precision that EncodeAll documents: it
// encodes both images with image/jpeg, an *image.Gray as it is, which
// image/jpeg writes in grayscale, and an *image.YCbCr as it is, whose
// samples image/jpeg takes as they are, and any other image with its
// alpha dropped, as opaqueView shows it, which for an opaque image are
// the colours image/jpeg takes from it.
func checkCoded(t *testing.T, what string, got, img image.Image, q int) {
	t.Helper()
	src := img
	switch img.(type) {
	case *image.Gray, *image.YCbCr:
	default:
		src = opaqueView{img}
	}
	want, err := jpeg.Decode(bytes.NewReader(jpegOf(t, src, q)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s of %T %v is decoded as %T %v, not image/jpeg's encoding at quality %d", what, img, img.Bounds(), got, got.Bounds(), q)
	}
}

// FuzzEncodeAllImages encodes base images and gain maps of every type
// that fuzzImage makes, with their bounds at any origin, with nil Options
// and with qualities outside [1, 100] as well as inside, with an ICC
// profile and primaries or without, and checks the properties that
// EncodeAll documents for an image that the format can hold: it succeeds,
// and DecodeAll returns each image as image/jpeg encodes it at the
// quality that EncodeAll clamps or defaults to, as checkCoded checks, at
// the origin, with the ICC profile and the metadata as they were given,
// and the file passes the checks of FuzzDecodeAll.
//
// The gain map is the size of the base image divided by 1 to 4, rounded
// up, which has its aspect ratio. Bit 0 of flags selects nil Options, bit
// 1 no gain map, bit 2 metadata that differs between the channels, bit 3
// an ICC profile of Display P3, given with Primaries 0 or, with bit 4,
// DisplayP3; bits 5 and 6 make the base image and the gain map opaque.
func FuzzEncodeAllImages(f *testing.F) {
	gradient := make([]byte, 256)
	for i := range gradient {
		gradient[i] = uint8(i * 37)
	}
	for k := range uint8(2 * fuzzKinds) {
		f.Add(k, (k+5)%(2*fuzzKinds), uint8(17), uint8(9), k%4, int8(k)-8, int8(0), int8(-1), int8(k), 75, 85, k*13, gradient)
	}
	f.Add(uint8(1), uint8(1), uint8(0), uint8(0), uint8(0), int8(0), int8(0), int8(0), int8(0), -5, 1000, uint8(0x60), []byte{0x80})
	f.Add(uint8(10+fuzzKinds*2), uint8(3), uint8(39), uint8(39), uint8(3), int8(-3), int8(-7), int8(5), int8(-2), 1, 100, uint8(0x1d), gradient)
	f.Fuzz(func(t *testing.T, kind, gmKind, w, h, scale uint8, x0, y0, gx0, gy0 int8, q, gq int, flags uint8, pix []byte) {
		bw, bh, s := int(w)%40+1, int(h)%40+1, int(scale)%4+1
		base := fuzzImage(kind, flags&0x20 != 0, image.Rect(int(x0), int(y0), int(x0)+bw, int(y0)+bh), pix)
		md := testMetadata
		if flags&4 != 0 {
			md = perChannelMetadata
		}
		m := &Image{Base: base}
		var gm image.Image
		if flags&2 == 0 {
			mw, mh := (bw+s-1)/s, (bh+s-1)/s
			gm = fuzzImage(gmKind, flags&0x40 != 0, image.Rect(int(gx0), int(gy0), int(gx0)+mw, int(gy0)+mh), pix[min(len(pix), 3):])
			m.GainMap, m.Metadata = gm, publicMetadata(&md)
		}
		if flags&8 != 0 {
			m.ICCProfile = testICC(map[string][]byte{"cicp": cicpTag(12)})
			if flags&0x10 != 0 {
				m.Primaries = DisplayP3
			}
		}
		o := &Options{Quality: q, GainMapQuality: gq}
		quality, gainMapQuality := min(max(q, 1), 100), min(max(gq, 1), 100)
		if flags&1 != 0 {
			o, quality, gainMapQuality = nil, DefaultQuality, DefaultGainMapQuality
		}
		var buf bytes.Buffer
		if err := EncodeAll(&buf, m, o); err != nil {
			t.Fatalf("EncodeAll of a %T %v base image and a %T gain map: %v", base, base.Bounds(), gm, err)
		}
		file := buf.Bytes()
		d, err := DecodeAll(bytes.NewReader(file))
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		checkCoded(t, "base image", d.Base, base, quality)
		if !bytes.Equal(d.ICCProfile, m.ICCProfile) || d.Primaries != iccPrimaries(m.ICCProfile) {
			t.Fatalf("ICC profile of %d bytes and %v primaries, written with %d bytes", len(d.ICCProfile), d.Primaries, len(m.ICCProfile))
		}
		if gm == nil {
			if d.GainMap != nil || d.GainMapError != nil {
				t.Fatalf("gain map %v, %v in a file written without one", d.GainMap, d.GainMapError)
			}
		} else {
			if d.GainMap == nil {
				t.Fatalf("no gain map: %v", d.GainMapError)
			}
			checkCoded(t, "gain map", d.GainMap, gm, gainMapQuality)
			if *d.Metadata != *m.Metadata {
				t.Fatalf("Metadata %+v, want %+v", *d.Metadata, *m.Metadata)
			}
		}
		checkDecodeAll(t, file)
	})
}
