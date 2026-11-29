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

package imagetest

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// GainMapMetadata is gain map metadata with the fields and units of
// ultrahdr.Metadata, which converts to it. The package does not import
// internal/gainmap, whose tests import it.
type GainMapMetadata struct {
	GainMapMin, GainMapMax         [3]float64
	Gamma                          [3]float64
	OffsetSDR, OffsetHDR           [3]float64
	HDRCapacityMin, HDRCapacityMax float64
}

// UltraHDR describes an Ultra HDR JPEG file for UltraHDR.Assemble to
// build, so that the decoder is tested on files whose every part a test
// chooses, including the ones libultrahdr does not write: XMP metadata,
// both kinds of metadata at once, multi-channel XMP metadata and malformed
// containers.
type UltraHDR struct {
	// Base and GainMap are JPEG images, as image/jpeg writes them.
	Base, GainMap []byte
	// PrimaryXMP returns the XMP packet of the primary image, given the
	// length of the gain map image, or nil for none; see PrimaryXMP.
	PrimaryXMP func(gainMapLength int) string
	// GainMapXMP is the XMP packet of the gain map image, or "".
	GainMapXMP string
	// PrimaryISO and GainMapISO are the payloads of the ISO 21496-1
	// segments of the two images, after the namespace, or nil.
	PrimaryISO, GainMapISO []byte
	// ICC and GainMapICC are the ICC profiles of the two images, each
	// written in one segment, or nil.
	ICC, GainMapICC []byte
	// MPF adds an MPF segment to the primary image that lists both
	// images, laid out as libultrahdr writes it, in big-endian order.
	MPF bool
}

// Assemble returns the file: the primary image with its application
// segments after SOI in the order libultrahdr writes them (XMP, ICC,
// ISO 21496-1, MPF), followed by the gain map image with its XMP, ISO
// 21496-1 and ICC segments after its SOI.
func (u *UltraHDR) Assemble() []byte {
	var gm []byte
	gm = append(gm, u.GainMap[:2]...)
	if u.GainMapXMP != "" {
		gm = appendSegment(gm, 0xe1, "http://ns.adobe.com/xap/1.0/\x00", []byte(u.GainMapXMP))
	}
	if u.GainMapISO != nil {
		gm = appendSegment(gm, 0xe2, "urn:iso:std:iso:ts:21496:-1\x00", u.GainMapISO)
	}
	if u.GainMapICC != nil {
		gm = appendSegment(gm, 0xe2, "ICC_PROFILE\x00\x01\x01", u.GainMapICC)
	}
	gm = append(gm, u.GainMap[2:]...)

	var p []byte
	p = append(p, u.Base[:2]...)
	if u.PrimaryXMP != nil {
		p = appendSegment(p, 0xe1, "http://ns.adobe.com/xap/1.0/\x00", []byte(u.PrimaryXMP(len(gm))))
	}
	if u.ICC != nil {
		p = appendSegment(p, 0xe2, "ICC_PROFILE\x00\x01\x01", u.ICC)
	}
	if u.PrimaryISO != nil {
		p = appendSegment(p, 0xe2, "urn:iso:std:iso:ts:21496:-1\x00", u.PrimaryISO)
	}
	mpfAt := -1
	if u.MPF {
		mpfAt = len(p) + 8 // the MP endian field, after the marker, length and "MPF\0"
		p = appendSegment(p, 0xe2, "MPF\x00", make([]byte, 82))
	}
	p = append(p, u.Base[2:]...)
	if mpfAt >= 0 {
		writeMPF(p[mpfAt:mpfAt+82], len(p), len(p)-mpfAt, len(gm))
	}
	return append(p, gm...)
}

// appendSegment appends an application segment with marker m whose
// payload is id followed by data.
func appendSegment(b []byte, m byte, id string, data []byte) []byte {
	n := 2 + len(id) + len(data)
	if n > 0xffff {
		panic(fmt.Sprintf("imagetest: segment of %d bytes", n))
	}
	b = append(b, 0xff, m, byte(n>>8), byte(n))
	b = append(b, id...)
	return append(b, data...)
}

// writeMPF writes an MPF segment's payload after "MPF\0", 82 bytes, for a
// primary image of primarySize bytes and a gain map image of gainMapSize
// bytes that starts gainMapOffset bytes after the MP endian field, as
// generateMpf in libultrahdr's multipictureformat.cpp lays it out.
func writeMPF(d []byte, primarySize, gainMapOffset, gainMapSize int) {
	be := binary.BigEndian
	copy(d, "MM\x00*")
	be.PutUint32(d[4:], 8) // MP Index IFD
	be.PutUint16(d[8:], 3) // entries
	e := d[10:]
	be.PutUint16(e, 0xb000) // MP Format Version
	be.PutUint16(e[2:], 7)
	be.PutUint32(e[4:], 4)
	copy(e[8:], "0100")
	be.PutUint16(e[12:], 0xb001) // number of images
	be.PutUint16(e[14:], 4)
	be.PutUint32(e[16:], 1)
	be.PutUint32(e[20:], 2)
	be.PutUint16(e[24:], 0xb002) // MP Entry
	be.PutUint16(e[26:], 7)
	be.PutUint32(e[28:], 32)
	be.PutUint32(e[32:], 50)
	be.PutUint32(d[46:], 0) // next IFD
	entries := d[50:]
	be.PutUint32(entries, 0x030000) // primary
	be.PutUint32(entries[4:], uint32(primarySize))
	be.PutUint32(entries[8:], 0)
	be.PutUint32(entries[16:], 0)
	be.PutUint32(entries[20:], uint32(gainMapSize))
	be.PutUint32(entries[24:], uint32(gainMapOffset))
}

// PrimaryXMP returns the XMP packet of an Ultra HDR primary image: its
// hdrgm:Version and a GContainer directory with the Primary item and a
// GainMap item of the given length, as libultrahdr writes it
// (generateXmpForPrimaryImage in jpegrutils.cpp).
func PrimaryXMP(gainMapLength int) string {
	return fmt.Sprintf(`<x:xmpmeta xmlns:x="adobe:ns:meta/" x:xmptk="Adobe XMP Core 5.1.2">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description xmlns:Container="http://ns.google.com/photos/1.0/container/" xmlns:Item="http://ns.google.com/photos/1.0/container/item/" xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0">
   <Container:Directory>
    <rdf:Seq>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="Primary" Item:Mime="image/jpeg"/>
     </rdf:li>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="GainMap" Item:Mime="image/jpeg" Item:Length="%d"/>
     </rdf:li>
    </rdf:Seq>
   </Container:Directory>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`, gainMapLength)
}

// GainMapXMP returns the XMP packet of a gain map image with the hdrgm
// metadata md, in a packet wrapper. A field with the same value in every
// channel is written as an attribute, and one that differs as an element
// holding an rdf:Seq of three values, the two forms that Ultra HDR v1.1,
// "HDR Gain map metadata", allows.
func GainMapXMP(md GainMapMetadata) string {
	var attrs, elems strings.Builder
	f := func(v float64) string { return fmt.Sprintf("%.17g", v) }
	for _, p := range []struct {
		name string
		v    [3]float64
	}{
		{"GainMapMin", md.GainMapMin},
		{"GainMapMax", md.GainMapMax},
		{"Gamma", md.Gamma},
		{"OffsetSDR", md.OffsetSDR},
		{"OffsetHDR", md.OffsetHDR},
	} {
		if p.v[0] == p.v[1] && p.v[0] == p.v[2] {
			fmt.Fprintf(&attrs, " hdrgm:%s=\"%s\"", p.name, f(p.v[0]))
			continue
		}
		fmt.Fprintf(&elems, "   <hdrgm:%s><rdf:Seq><rdf:li>%s</rdf:li><rdf:li>%s</rdf:li><rdf:li>%s</rdf:li></rdf:Seq></hdrgm:%s>\n",
			p.name, f(p.v[0]), f(p.v[1]), f(p.v[2]), p.name)
	}
	fmt.Fprintf(&attrs, " hdrgm:HDRCapacityMin=\"%s\" hdrgm:HDRCapacityMax=\"%s\"", f(md.HDRCapacityMin), f(md.HDRCapacityMax))
	return fmt.Sprintf(`<?xpacket begin="`+"\ufeff"+`" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0"%s hdrgm:BaseRenditionIsHDR="False">
%s  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`, attrs.String(), elems.String())
}

// ISO21496 returns ISO 21496-1 metadata for a gain map image, in the
// layout that libultrahdr writes (encodeGainmapMetadata in
// gainmapmetadata.cpp), with versions 0, the use base colour space flag
// as given, three channels when md differs between them, and every value
// as a fraction over 2^20 with no common denominator. The values must be
// exact over 2^20, which the tests' binary fractions are.
func ISO21496(md GainMapMetadata, useBaseColorSpace bool) []byte {
	const den = 1 << 20
	b := []byte{0, 0, 0, 0, 0}
	multi := md.GainMapMin[0] != md.GainMapMin[1] || md.GainMapMin[0] != md.GainMapMin[2] ||
		md.GainMapMax[0] != md.GainMapMax[1] || md.GainMapMax[0] != md.GainMapMax[2] ||
		md.Gamma[0] != md.Gamma[1] || md.Gamma[0] != md.Gamma[2] ||
		md.OffsetSDR[0] != md.OffsetSDR[1] || md.OffsetSDR[0] != md.OffsetSDR[2] ||
		md.OffsetHDR[0] != md.OffsetHDR[1] || md.OffsetHDR[0] != md.OffsetHDR[2]
	if multi {
		b[4] |= 1 << 7
	}
	if useBaseColorSpace {
		b[4] |= 1 << 6
	}
	frac := func(v float64) {
		n := v * den
		if n != float64(int32(n)) {
			panic(fmt.Sprintf("imagetest: %g is not a multiple of 2^-20", v))
		}
		b = binary.BigEndian.AppendUint32(b, uint32(int32(n)))
		b = binary.BigEndian.AppendUint32(b, den)
	}
	frac(md.HDRCapacityMin)
	frac(md.HDRCapacityMax)
	channels := 1
	if multi {
		channels = 3
	}
	for c := range channels {
		frac(md.GainMapMin[c])
		frac(md.GainMapMax[c])
		frac(md.Gamma[c])
		frac(md.OffsetSDR[c])
		frac(md.OffsetHDR[c])
	}
	return b
}
