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
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"slices"

	"manael.org/x/image/internal/gainmap"
)

// DecodeAll reads an Ultra HDR JPEG file from r: the primary image, which
// is the SDR rendition, and, when the file signals one, the gain map and
// its metadata. A JPEG file without a gain map is read too, as an Image
// whose GainMap is nil, so that DecodeAll reads every JPEG file that
// image/jpeg reads.
//
// The primary image signals a gain map with hdrgm:Version in its XMP
// packet, Ultra HDR v1.1, "Signal of the format", or with an ISO 21496-1
// segment, which "ISO 21496-1 Compatibility" places in both images.
// DecodeAll locates the gain map image as "Locate the gain map image"
// describes: by the GainMap item of the GContainer directory in the
// primary image's XMP packet when there is one, and otherwise by the
// images that its MPF segment lists, taking the first whose own metadata
// describes a gain map.
//
// The Exif and XMP of the primary image are returned in Image.Exif and
// Image.XMP, as their documentation describes, and the Exif and XMP of
// the gain map image are not: its XMP packet holds the gain map metadata.
// Extended XMP, which continues a packet in further segments, is not
// read.
//
// The metadata comes from the gain map image. Its ISO 21496-1 metadata is
// preferred when both are present, as "ISO 21496-1 Compatibility" says,
// and the XMP metadata is then not read, so that values on which the two
// disagree are taken from the ISO 21496-1 metadata. When the ISO 21496-1
// metadata is of a version that the package does not read, the XMP
// metadata is used instead, if there is any; when it is invalid, the gain
// map is not used, whatever the XMP metadata holds.
//
// Errors in the primary image are returned as the error: a FormatError for
// a malformed one, an UnsupportedError for an encoding that image/jpeg
// does not decode, such as arithmetic coding, or for an image whose
// buffers would be larger than an int counts in bytes, and
// io.ErrUnexpectedEOF for a truncated one. Errors in the gain map, its
// location or its metadata leave the base image usable, as "Handle invalid
// metadata" says, so they are returned in Image.GainMapError instead, with
// a nil error. Errors from r are returned as they are.
//
// DecodeAll reads r to its end, keeping the whole file in memory, before
// it decodes either image. Besides the file, it allocates what image/jpeg
// needs to decode the two images, and the gain map, whose size it checks
// before decoding it, is no larger than the base image, so that its memory
// use is at most 30 bytes per pixel of the primary image, besides a copy
// of the ICC profile, no larger than the file, copies of the Exif and XMP,
// of at most 64 KiB each, and a few MiB to parse the metadata; see the
// package documentation for what a caller decoding untrusted input checks
// first.
func DecodeAll(r io.Reader) (*Image, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return decode(b)
}

func decode(b []byte) (*Image, error) {
	primary, err := scanJPEG(b)
	if err != nil {
		return nil, err
	}
	if err := checkBuffers(primary, maxBuffer); err != nil {
		return nil, err
	}
	base, err := jpeg.Decode(bytes.NewReader(b[:primary.size]))
	if err != nil {
		return nil, jpegError(err)
	}
	m := &Image{Base: base}
	if icc := assembleICC(primary.icc); icc != nil {
		m.ICCProfile = icc
		m.Primaries = iccPrimaries(icc)
	}
	if len(primary.exif) != 0 {
		m.Exif = bytes.Clone(primary.exif)
	}
	px, ok, err := signalled(primary)
	// A packet that names the hdrgm namespace but cannot be read signals
	// a gain map too, which GainMapError then explains.
	m.XMP = decodedXMP(primary.xmp, ok || err != nil)
	if err != nil {
		m.GainMapError = err
	} else if ok {
		gm, md, err := readGainMap(b, primary, px, m)
		if err != nil {
			m.GainMapError = err
		} else {
			m.GainMap, m.Metadata = gm, publicMetadata(md)
		}
	}
	return m, nil
}

// decodedXMP returns the XMP packet b of the primary image as Image.XMP
// holds it, or nil for an empty one. The packet of a file that signals no
// gain map is returned as it is. That of a file that signals one also
// holds hdrgm:Version, Ultra HDR v1.1, "Signal of the format", and the
// GContainer directory, "Container element" and "Item element", which
// describe the file rather than the image, so its properties are read
// with parseRDF and those in the hdrgm, Container and Item namespaces, or
// that use them, are left out. The rest are written as a packet of their
// own, the form that EncodeAll merges into the packet it writes, or nil
// is returned when none remains, when parseRDF rejects the packet, whose
// properties then cannot be told from the container's, or when the
// packet written would be longer than an APP1 segment holds.
func decodedXMP(b []byte, gainMap bool) []byte {
	if len(b) == 0 {
		return nil
	}
	if !gainMap {
		return bytes.Clone(b)
	}
	// The packet is no longer than its segment, and parseRDF would count
	// the properties that are left out, so it is given no limit.
	p, err := parseRDF(b, math.MaxInt)
	if err != nil {
		return nil
	}
	p.props = slices.DeleteFunc(p.props, func(pr rdfProperty) bool {
		return pr.uses(nsHDRGM, nsContainer, nsItem)
	})
	if len(p.props) == 0 {
		return nil
	}
	out, ok := p.packet(maxXMP)
	if !ok {
		return nil
	}
	return out
}

// jpegError returns an error of image/jpeg as one of the package.
func jpegError(err error) error {
	var fe jpeg.FormatError
	var ue jpeg.UnsupportedError
	switch {
	case errors.As(err, &fe):
		return FormatError("JPEG: " + string(fe))
	case errors.As(err, &ue):
		return UnsupportedError("JPEG: " + string(ue))
	case errors.Is(err, io.EOF):
		return io.ErrUnexpectedEOF
	}
	return err
}

// signalled reports whether the primary image signals a gain map, and
// returns its XMP packet, if it has one that names the hdrgm namespace.
// An XMP packet that does not name it is not read, so that a malformed
// packet in a JPEG file that is not an Ultra HDR file is no error.
func signalled(primary *jpegImage) (*xmpPacket, bool, error) {
	var p *xmpPacket
	ok := primary.iso != nil
	if primary.xmp != nil && bytes.Contains(primary.xmp, []byte(nsHDRGM)) {
		var err error
		if p, err = parseXMP(primary.xmp); err != nil {
			return nil, false, err
		}
		if v, has := p.version(); has {
			if v != "1.0" && primary.iso == nil {
				return nil, false, UnsupportedError(fmt.Sprintf("hdrgm:Version %q", v))
			}
			ok = true
		}
	}
	return p, ok, nil
}

// readGainMap returns the gain map image of the file b, whose primary
// image signals one, and its metadata. px is the XMP packet that signalled
// returned for the primary image, and m holds the base image already
// decoded.
func readGainMap(b []byte, primary *jpegImage, px *xmpPacket, m *Image) (image.Image, *gainmap.Metadata, error) {
	// Locate the gain map image: Ultra HDR v1.1, "Locate the gain map
	// image".
	var spans []span
	byContainer := false
	if px != nil {
		s, found, err := px.gainMapSpan(primary.size, len(b))
		if err != nil {
			return nil, nil, err
		}
		if found {
			spans, byContainer = []span{s}, true
		}
	}
	if spans == nil && primary.mpf != nil {
		entries, err := parseMPF(primary.mpf)
		if err != nil {
			return nil, nil, err
		}
		if spans, err = mpfCandidates(entries, primary.mpfPos, primary.size, len(b)); err != nil {
			return nil, nil, err
		}
	}
	if len(spans) == 0 {
		return nil, nil, FormatError("the primary image signals a gain map, but neither a GContainer directory nor an MPF segment locates one")
	}
	var gm *jpegImage
	var data []byte
	for _, s := range spans {
		img, err := scanJPEG(b[s.off : s.off+s.size])
		if errors.Is(err, io.ErrUnexpectedEOF) && s.off+s.size < len(b) {
			err = FormatError(fmt.Sprintf("the image at offset %d does not end within its %d bytes", s.off, s.size))
		}
		if err != nil {
			return nil, nil, err
		}
		if byContainer || describesGainMap(img) {
			gm, data = img, b[s.off:s.off+img.size]
			break
		}
	}
	if gm == nil {
		return nil, nil, FormatError("no image that the MPF segment lists has gain map metadata")
	}
	md, useBase, err := gainMapMetadata(gm)
	if err != nil {
		return nil, nil, err
	}
	basePrimaries := m.Primaries
	if basePrimaries == 0 {
		basePrimaries = BT709
	}
	if !useBase {
		// The gain map is applied in the colour space of the alternate
		// rendition, which libultrahdr takes from the gain map image's
		// ICC profile, or from the base image when it has none that
		// libultrahdr recognises (applyGainMap in jpegr.cpp).
		if alt := iccPrimaries(assembleICC(gm.icc)); alt != 0 && alt != basePrimaries {
			return nil, nil, UnsupportedError(fmt.Sprintf(
				"ISO 21496-1 metadata that applies the gain map in the %v colour space of the alternate rendition, not the %v of the base image",
				alt, basePrimaries))
		}
	}
	switch m.Base.(type) {
	case *image.YCbCr, *image.Gray:
	default:
		return nil, nil, UnsupportedError(fmt.Sprintf("base image of type %T", m.Base))
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, nil, jpegError(err)
	}
	if cfg.ColorModel != color.GrayModel && cfg.ColorModel != color.YCbCrModel {
		return nil, nil, UnsupportedError("gain map image that is neither grayscale nor YCbCr")
	}
	bb := m.Base.Bounds()
	if err := gainmap.CheckDimensions(bb.Dx(), bb.Dy(), cfg.Width, cfg.Height); err != nil {
		return nil, nil, publicError(err)
	}
	// The gain map is no larger than the primary image, but may be
	// progressive where the primary image is not.
	if err := checkBuffers(gm, maxBuffer); err != nil {
		return nil, nil, err
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, jpegError(err)
	}
	return img, &md, nil
}

// describesGainMap reports whether a JPEG image that an MPF segment lists
// carries gain map metadata, which Ultra HDR v1.1, "Locate the gain map
// image", has a decoder look for in "scanning images' XMP": an ISO 21496-1
// segment longer than the version that the primary image holds, or an XMP
// packet with hdrgm:Version.
func describesGainMap(img *jpegImage) bool {
	if len(img.iso) > 4 {
		return true
	}
	if img.xmp == nil || !bytes.Contains(img.xmp, []byte(nsHDRGM)) {
		return false
	}
	p, err := parseXMP(img.xmp)
	if err != nil {
		return true // the metadata is there, and invalid
	}
	_, ok := p.version()
	return ok
}

// gainMapMetadata reads the metadata of the gain map image, preferring
// its ISO 21496-1 metadata unless it is of a minimum version other than 0,
// and reports whether the gain map is applied
// in the colour space of the base image, which XMP metadata always has.
func gainMapMetadata(img *jpegImage) (gainmap.Metadata, bool, error) {
	var isoErr error
	if img.iso != nil {
		m, _, err := gainmap.ParseISO(img.iso)
		if err == nil {
			return m.Metadata, m.UseBaseColorSpace, nil
		}
		// Only a minimum version that the package does not read falls
		// back to XMP: that metadata is of a form the package cannot
		// interpret, whereas any other error, such as the backward
		// direction, is what the preferred metadata says of this gain
		// map, which the XMP metadata then must not override.
		if minVersion, _, _ := gainmap.ISOVersion(img.iso); minVersion == 0 || img.xmp == nil {
			return m.Metadata, false, publicError(err)
		}
		isoErr = publicError(err)
	}
	if img.xmp == nil {
		return gainmap.Metadata{}, false, FormatError("the gain map image has no gain map metadata")
	}
	p, err := parseXMP(img.xmp)
	if err == nil {
		var md gainmap.Metadata
		if md, err = p.metadata(); err == nil {
			return md, true, nil
		}
	}
	if isoErr != nil {
		// The XMP packet holds no usable metadata either; the ISO 21496-1
		// metadata was the gain map's.
		return gainmap.Metadata{}, false, isoErr
	}
	return gainmap.Metadata{}, false, publicError(err)
}
