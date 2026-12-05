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
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"

	"manael.org/x/image/internal/gainmap"
)

// The default qualities of EncodeAll. DefaultQuality is that of image/jpeg
// for the base image, and DefaultGainMapQuality the lower end of the 85 to
// 90 that Ultra HDR v1.1, "Gain map generation", suggests for the gain map.
const (
	DefaultQuality        = jpeg.DefaultQuality
	DefaultGainMapQuality = 85
)

// Options are the encoding parameters of EncodeAll. Both qualities range
// from 1 to 100, higher is better, as in jpeg.Options; a value outside that
// range is clamped to it, so the zero value means 1.
type Options struct {
	// Quality is the quality of the base image, the SDR rendition.
	Quality int
	// GainMapQuality is the quality of the gain map image. Its error
	// is an error in the log2 gain, which the range of the gain map,
	// GainMapMax - GainMapMin, scales: see the package documentation.
	GainMapQuality int
}

// maxSegment is the most payload an application segment holds: its length
// field counts itself, ITU-T T.81, B.1.1.4.
const maxSegment = 0xffff - 2

// maxMetadata is the largest ICC profile, Exif or XMP that EncodeAll
// writes, the bound of every codec of the module.
const maxMetadata = 16 << 20

// maxExif is the most Exif that its APP1 segment holds after the Exif
// identifier, and maxXMP the largest XMP packet that its APP1 segment
// holds after the XMP namespace.
const (
	maxExif = maxSegment - len(exifSignature)
	maxXMP  = maxSegment - len(xmpNamespace)
)

// The byte-order marks that start TIFF-structured Exif data.
var (
	exifLittleEndian = []byte("II*\x00")
	exifBigEndian    = []byte("MM\x00*")
)

// maxJPEGSide is the widest and tallest image that a JPEG frame header
// holds, ITU-T T.81, B.2.2, and image/jpeg encodes.
const maxJPEGSide = 0xffff

// EncodeAll writes m to w as an Ultra HDR JPEG file, Ultra HDR v1.1,
// "Encode": the base image as the primary image, which every JPEG decoder
// displays, followed by the gain map image with its metadata. A nil o uses
// DefaultQuality and DefaultGainMapQuality. EncodeAll writes what DecodeAll
// reads, so an Image that DecodeAll returns is written again, with both
// images encoded anew.
//
// Both images are encoded by image/jpeg, as baseline JPEG: a gain map that
// is an *image.Gray as a grayscale JPEG, and any other image, the base
// image too, in colour with 4:2:0 chroma subsampling, the only kind that
// image/jpeg writes. Alpha is ignored: a pixel of an image that is not
// opaque is written in its colour unassociated with alpha, as
// GenerateGainMap reads it, not premultiplied by alpha, as image/jpeg
// alone would write it. EncodeAll then writes the marker segments of
// Ultra HDR around the coded data that image/jpeg writes:
//
//   - In the primary image, after SOI: an APP1 segment with m.Exif after
//     the identifier "Exif\x00\x00", unless it is empty; an APP1 segment
//     with the XMP packet, which holds hdrgm:Version and the GContainer
//     directory that locates the gain map image ("Container element"),
//     and the properties of m.XMP, as below; an APP2 segment
//     with the ISO 21496-1 version, which the primary image carries for
//     "ISO 21496-1 Compatibility"; the APP2 segments of m.ICCProfile; and
//     an APP2 MPF segment that lists both images ("MPF storage of the gain
//     map").
//   - In the gain map image, after SOI: an APP1 segment with the hdrgm
//     metadata in XMP and an APP2 segment with the ISO 21496-1 metadata,
//     both kinds, as "ISO 21496-1 Compatibility" says an encoder should
//     write, and the latter immediately after the former, as its figure
//     places it.
//
// The ISO 21496-1 metadata holds each value as a fraction of 32-bit
// integers, the nearest to it, and the XMP metadata the value of that
// fraction, so that both kinds say the same and DecodeAll returns it
// whichever it reads. That is within 2^-33 of a value of m.Metadata of
// magnitude at most 1, and within 2^-31 of a larger one, relatively.
//
// The primary image of a file with a gain map has one XMP packet, in one
// APP1 segment, so the properties of m.XMP are written into the packet
// that holds the directory: EncodeAll parses m.XMP as RDF/XML with encoding/xml and
// writes its properties in the packet's rdf:Description element, after
// hdrgm:Version and the directory, with the same names, values and
// languages, but not its bytes: the prefixes of its namespaces, its white
// space between properties, its comments and its xpacket wrapper are not
// kept. Extended XMP, which would continue a packet in further segments,
// is not written.
//
// An Image whose GainMap is nil is written as a JPEG file with its Exif,
// its XMP as it is given, in an APP1 segment of its own, and its ICC
// profile, and no gain map, which DecodeAll reads as such; its Metadata
// must be nil too. GainMapError is ignored.
//
// EncodeAll checks m before writing anything, and returns a FormatError
// for what the format cannot hold: no base image, an empty one or one
// larger than 65535 × 65535, an empty gain map or one of another aspect
// ratio than the base image, metadata that breaks the constraints of "HDR
// Gain map metadata" or that ISO 21496-1 fractions cannot hold, a gain map
// without metadata or metadata without one, an ICC profile too large for
// 255 segments or that names other primaries than m.Primaries, Exif that
// does not start with a byte-order mark, "II*\x00" or "MM\x00*", or that
// is larger than the 65527 bytes that its segment holds after the
// identifier, XMP that its segment does not hold, and a file of 4 GiB or
// more, which MPF cannot locate. XMP without a gain map fits its segment
// when it is at most 65504 bytes long. For an image with a gain map, the
// XMP must also be RDF/XML of the form that XMP uses, and use neither the
// hdrgm namespace nor the Container and Item ones, whose properties
// EncodeAll writes itself, and the merged packet must fit, counting ten
// digits for the length of the gain map image, so that whether it fits
// does not depend on how image/jpeg compresses that image. Nor may the
// XMP have a start or end tag longer than 65504 bytes, which encoding/xml
// would read whole, with its attributes.
//
// EncodeAll returns an UnsupportedError for an ICC profile, Exif or XMP
// of more than 16 MiB, the bound of every codec of the module, and for
// what DecodeAll would not read back: a gain map larger than the base
// image, Primaries other than BT709 without an ICC profile, since the
// package generates none and a JPEG file without one is read as sRGB,
// and, where an int is 32 bits, a file of 2 GiB or more, which a byte
// slice cannot hold for it to keep in memory. Errors from image/jpeg and
// from w are returned as they are.
//
// EncodeAll keeps the whole file in memory before writing it, since the
// primary image records the size of the gain map image and its own size:
// the two JPEG images and their segments, besides what image/jpeg
// allocates. To merge the XMP of an image with a gain map, it takes up to
// as much again as the XMP and a few MiB, however much longer than its
// segment holds the merged packet would be: it stops reading the XMP, and
// writing the merged packet, once they show that the packet does not fit,
// so that XMP of up to 16 MiB that DecodeAll of another format read from
// an untrusted file can be given to it.
func EncodeAll(w io.Writer, m *Image, o *Options) error {
	b, err := encode(m, o)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// clampQuality clamps q to [1, 100], as jpeg.Encode does.
func clampQuality(q int) int { return min(max(q, 1), 100) }

func encode(m *Image, o *Options) ([]byte, error) {
	opts := Options{Quality: DefaultQuality, GainMapQuality: DefaultGainMapQuality}
	if o != nil {
		opts = Options{Quality: clampQuality(o.Quality), GainMapQuality: clampQuality(o.GainMapQuality)}
	}
	if m == nil || m.Base == nil {
		return nil, FormatError("no base image")
	}
	bb := m.Base.Bounds()
	if bb.Empty() || bb.Dx() > maxJPEGSide || bb.Dy() > maxJPEGSide {
		return nil, FormatError(fmt.Sprintf("base image of %dx%d is not from 1x1 to %dx%d", bb.Dx(), bb.Dy(), maxJPEGSide, maxJPEGSide))
	}
	extra, err := checkMetadata(m)
	if err != nil {
		return nil, err
	}
	if err := checkColour(m); err != nil {
		return nil, err
	}
	var iso gainmap.ISOFractions
	if m.GainMap == nil {
		if m.Metadata != nil {
			return nil, FormatError("metadata without a gain map")
		}
	} else {
		if m.Metadata == nil {
			return nil, FormatError("gain map without metadata")
		}
		gb := m.GainMap.Bounds()
		if gb.Empty() {
			return nil, FormatError("empty gain map")
		}
		if err := gainmap.CheckDimensions(bb.Dx(), bb.Dy(), gb.Dx(), gb.Dy()); err != nil {
			return nil, publicError(err)
		}
		md := m.Metadata.internal()
		if err := md.Validate(); err != nil {
			return nil, publicError(err)
		}
		if iso, err = gainmap.ToISO(&md); err != nil {
			return nil, publicError(err)
		}
		// The rounding to fractions must not make the metadata invalid,
		// for example by making HDRCapacityMax equal HDRCapacityMin.
		rounded := iso.Metadata()
		if err := rounded.Validate(); err != nil {
			return nil, publicError(err)
		}
	}

	base, err := jpegEncode(m.Base, opts.Quality)
	if err != nil {
		return nil, err
	}
	if m.GainMap == nil {
		p := appendExif(append([]byte(nil), base[:2]...), m.Exif)
		if len(m.XMP) != 0 {
			p = appendSegment(p, markerAPP1, xmpNamespace, m.XMP)
		}
		p = appendICC(p, m.ICCProfile)
		n, err := fileSize(maxBuffer, false, len(p), len(base)-2)
		if err != nil {
			return nil, err
		}
		out := make([]byte, 0, n)
		out = append(out, p...)
		out = append(out, base[2:]...)
		return out, nil
	}

	gm, err := jpegEncode(m.GainMap, opts.GainMapQuality)
	if err != nil {
		return nil, err
	}
	md := iso.Metadata()
	var gainMap []byte
	gainMap = append(gainMap, gm[:2]...)
	gainMap = appendSegment(gainMap, markerAPP1, xmpNamespace, gainMapXMP(&md))
	gainMap = appendSegment(gainMap, markerAPP2, isoNamespace, gainmap.AppendISO(nil, &iso, true))
	gainMap = append(gainMap, gm[2:]...)

	var p []byte
	p = append(p, base[:2]...)
	p = appendExif(p, m.Exif)
	// checkMetadata has checked that the packet fits its segment with the
	// longest Item:Length.
	xmp, _ := primaryXMP(int64(len(gainMap)), extra, math.MaxInt)
	p = appendSegment(p, markerAPP1, xmpNamespace, xmp)
	p = appendSegment(p, markerAPP2, isoNamespace, []byte{0, 0, 0, 0})
	p = appendICC(p, m.ICCProfile)
	// The MP endian field follows the marker, the length and "MPF\0".
	mpfPos := len(p) + 4 + len(mpfSignature)
	n, err := fileSize(maxBuffer, true, mpfPos, mpfSize, len(base)-2, len(gainMap))
	if err != nil {
		return nil, err
	}
	// fileSize has checked that the sizes, and so these sums, fit in an
	// int and in 32 bits.
	primarySize := mpfPos + mpfSize + len(base) - 2
	p = appendSegment(p, markerAPP2, mpfSignature,
		appendMPF(nil, uint32(primarySize), uint32(primarySize-mpfPos), uint32(len(gainMap))))
	out := make([]byte, 0, n)
	out = append(out, p...)
	out = append(out, base[2:]...)
	out = append(out, gainMap...)
	return out, nil
}

// fileSize returns the size of a file that encode joins from parts of the
// given sizes, which it adds in uint64 so that the sum does not overflow
// an int. A file with an MPF segment, mpf, must be smaller than 4 GiB,
// since the segment locates the gain map image by 32-bit offsets and
// sizes, or fileSize returns a FormatError. A file of more than limit
// bytes, maxBuffer in encode, is one that a []byte cannot hold, and
// fileSize returns an UnsupportedError for it. Where an int is 64 bits no
// file that holds both images in memory is that large; where it is 32 bits
// the parts can each be in memory and their sum not fit in an int.
func fileSize(limit uint64, mpf bool, sizes ...int) (uint64, error) {
	var total uint64
	for _, n := range sizes {
		total += uint64(n)
	}
	if mpf && total > math.MaxUint32 {
		return 0, FormatError(fmt.Sprintf("a file of %d bytes, which MPF cannot locate the gain map in", total))
	}
	if total > limit {
		return 0, UnsupportedError(fmt.Sprintf("a file of %d bytes, more than the %d that a byte slice holds", total, limit))
	}
	return total, nil
}

// checkMetadata checks the ICC profile, the Exif and the XMP of m against
// the bounds of the module and the segments that hold them, and returns
// the properties of the XMP for an image with a gain map, whose packet
// primaryXMP merges them into. Exif is written as the APP1 segment that
// JPEG files hold it in, after an Exif identifier, and so must start with
// the byte-order mark of TIFF-structured data, without that identifier.
// The XMP of an image with a gain map is parsed by parseRDF, and must
// hold no property in the namespaces whose properties primaryXMP writes
// itself, hdrgm, Container and Item. Its merged packet is measured with
// an Item:Length of ten digits, the most that a file smaller than 4 GiB
// takes, since the gain map image is not encoded yet. parseRDF and
// primaryXMP stop once the properties or the packet are longer than the
// segment holds, so that what XMP of up to 16 MiB takes to merge does not
// depend on how much longer than that it would be written.
func checkMetadata(m *Image) (*rdfPacket, error) {
	for _, item := range []struct {
		name string
		data []byte
	}{{"ICC profile", m.ICCProfile}, {"Exif", m.Exif}, {"XMP", m.XMP}} {
		if len(item.data) > maxMetadata {
			return nil, UnsupportedError(fmt.Sprintf("%s of %d bytes, more than %d", item.name, len(item.data), maxMetadata))
		}
	}
	if len(m.Exif) != 0 {
		if !bytes.HasPrefix(m.Exif, exifLittleEndian) && !bytes.HasPrefix(m.Exif, exifBigEndian) {
			return nil, FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")
		}
		if len(m.Exif) > maxExif {
			return nil, FormatError(fmt.Sprintf("Exif of %d bytes, more than the %d that an APP1 segment holds", len(m.Exif), maxExif))
		}
	}
	if len(m.XMP) == 0 {
		return nil, nil
	}
	if m.GainMap == nil {
		if len(m.XMP) > maxXMP {
			return nil, FormatError(fmt.Sprintf("XMP packet of %d bytes, more than the %d that an APP1 segment holds", len(m.XMP), maxXMP))
		}
		return nil, nil
	}
	extra, err := parseRDF(m.XMP, maxXMP)
	if err != nil {
		return nil, err
	}
	for _, ns := range extra.namespaces() {
		if ns == nsHDRGM || ns == nsContainer || ns == nsItem {
			return nil, FormatError(fmt.Sprintf("XMP uses the namespace %s, whose properties EncodeAll writes itself", ns))
		}
	}
	if _, ok := primaryXMP(math.MaxUint32, extra, maxXMP); !ok {
		return nil, FormatError(fmt.Sprintf("XMP packet longer, once merged with the container's, than the %d bytes that an APP1 segment holds", maxXMP))
	}
	return extra, nil
}

// appendExif appends the APP1 segment of exif, if it is not empty.
func appendExif(b, exif []byte) []byte {
	if len(exif) == 0 {
		return b
	}
	return appendSegment(b, markerAPP1, exifSignature, exif)
}

// checkColour checks the ICC profile and the primaries of m against each
// other. Ultra HDR v1.1, "Color profile", indicates the colour profile of
// the primary image by an ICC profile, which also defines the colour space
// of the HDR rendition ("Gain map generation"). The package writes the
// profile it is given, and generates none, so primaries other than those
// of sRGB, which a JPEG file without a profile is taken to have, need one.
func checkColour(m *Image) error {
	if m.Primaries != 0 && !m.Primaries.valid() {
		return FormatError(fmt.Sprintf("unknown primaries %d", m.Primaries))
	}
	if len(m.ICCProfile) == 0 {
		if m.Primaries != 0 && m.Primaries != BT709 {
			return UnsupportedError(fmt.Sprintf("%v primaries without an ICC profile, which the package does not generate", m.Primaries))
		}
		return nil
	}
	if n := (len(m.ICCProfile) + maxICCChunk - 1) / maxICCChunk; n > 255 {
		return FormatError(fmt.Sprintf("ICC profile of %d bytes takes more than 255 segments", len(m.ICCProfile)))
	}
	if p := iccPrimaries(m.ICCProfile); p != 0 && m.Primaries != 0 && p != m.Primaries {
		return FormatError(fmt.Sprintf("ICC profile names %v primaries, not the %v of the image", p, m.Primaries))
	}
	return nil
}

// jpegEncode encodes img with image/jpeg at quality q, and checks that the
// result starts with SOI, as image/jpeg writes it, followed by a marker.
// An image that is not opaque is made opaque first, by opaque.
func jpegEncode(img image.Image, q int) ([]byte, error) {
	img = opaque(img)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) < 4 || b[0] != 0xff || b[1] != markerSOI || b[2] != 0xff {
		return nil, fmt.Errorf("ultrahdr: image/jpeg wrote no SOI marker")
	}
	return b, nil
}

// appendSegment appends a marker segment with marker m whose payload is id
// followed by data, ITU-T T.81, B.1.1.4. The callers keep the payload
// within maxSegment.
func appendSegment(b []byte, m byte, id string, data []byte) []byte {
	n := 2 + len(id) + len(data)
	b = append(b, 0xff, m, byte(n>>8), byte(n))
	b = append(b, id...)
	return append(b, data...)
}

// maxICCChunk is the most of an ICC profile that one APP2 segment holds,
// after its signature and the sequence number and count that assembleICC
// reads.
const maxICCChunk = maxSegment - len(iccSignature) - 2

// appendICC appends the APP2 segments that carry profile, as many as it
// takes, each with its sequence number from 1 and the count, which
// assembleICC reads back.
func appendICC(b []byte, profile []byte) []byte {
	n := (len(profile) + maxICCChunk - 1) / maxICCChunk
	for k := range n {
		chunk := profile[k*maxICCChunk : min((k+1)*maxICCChunk, len(profile))]
		b = appendSegment(b, markerAPP2, iccSignature, append([]byte{byte(k + 1), byte(n)}, chunk...))
	}
	return b
}

// opaque returns img with its alpha dropped: each pixel keeps its colour
// unassociated with alpha, as FromSRGB and GenerateGainMap read it, and
// becomes opaque. image/jpeg would instead write the colour premultiplied
// by alpha, which RGBA returns, so that a translucent base image would
// not be the one its gain map was computed from. An image that reports
// itself opaque, or whose type has no alpha, is returned as it is.
func opaque(img image.Image) image.Image {
	switch m := img.(type) {
	case *image.Gray, *image.Gray16, *image.YCbCr, *image.CMYK:
		return img
	case *image.NRGBA:
		if m.Opaque() {
			return img
		}
		b := m.Rect
		out := image.NewNRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			copy(out.Pix[out.PixOffset(b.Min.X, y):], m.Pix[m.PixOffset(b.Min.X, y):m.PixOffset(b.Max.X, y)])
		}
		for i := 3; i < len(out.Pix); i += 4 {
			out.Pix[i] = 0xff
		}
		return out
	}
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img
	}
	b := img.Bounds()
	out := image.NewNRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBA64Model.Convert(img.At(x, y)).(color.NRGBA64)
			c.A = 0xffff
			out.SetNRGBA64(x, y, c)
		}
	}
	return out
}
