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
	"io"
)

// Marker codes, ITU-T T.81, Table B.1.
const (
	markerTEM   = 0x01
	markerSOF0  = 0xc0
	markerSOF2  = 0xc2
	markerRST0  = 0xd0
	markerRST7  = 0xd7
	markerSOI   = 0xd8
	markerEOI   = 0xd9
	markerSOS   = 0xda
	markerAPP0  = 0xe0
	markerAPP1  = 0xe1
	markerAPP2  = 0xe2
	markerAPP14 = 0xee
)

// The identifiers that start the payload of the application segments the
// decoder reads. The XMP and ISO 21496-1 namespaces are those that
// libultrahdr writes and looks for (kXmpNameSpace and kIsoNameSpace in
// jpegr.cpp, and jpeg_extract_marker_payload in jpegdecoderhelper.cpp),
// followed by the NUL that ends them in the segment. The ICC identifier
// and the two bytes after it are described in icc.h, and the MPF
// signature in multipictureformat.h. The Exif identifier is the one that
// JPEG files put before the TIFF-structured Exif data in an APP1 segment.
const (
	exifSignature = "Exif\x00\x00"
	xmpNamespace  = "http://ns.adobe.com/xap/1.0/\x00"
	isoNamespace  = "urn:iso:std:iso:ts:21496:-1\x00"
	iccSignature  = "ICC_PROFILE\x00"
	mpfSignature  = "MPF\x00"
)

// jpegImage is what the decoder reads from the marker segments of one JPEG
// image: where it ends, and the payloads of the application segments that
// Ultra HDR uses, which alias the input.
type jpegImage struct {
	// size is the number of bytes from SOI to the end of EOI.
	size int
	// exif is the payload of the first APP1 segment with the Exif
	// identifier, without the identifier, or nil.
	exif []byte
	// xmp is the XMP packet of the first APP1 segment with the XMP
	// namespace, without the namespace, or nil.
	xmp []byte
	// iso is the payload of the first APP2 segment with the ISO 21496-1
	// namespace, without the namespace, or nil.
	iso []byte
	// icc holds the APP2 segments of the ICC profile, without their
	// signature, in the order they appear; see assembleICC.
	icc [][]byte
	// mpf is the payload of the first MPF APP2 segment from its MP endian
	// field, the origin of the offsets in it, or nil, and mpfPos is the
	// offset of mpf[0] from the start of the image.
	mpf    []byte
	mpfPos int
	// framed reports whether the image has a frame header that image/jpeg
	// decodes, sof is its payload, and progressive reports whether it is
	// SOF2. jfif reports whether the last APP0 segment of at least 5 bytes
	// is a JFIF one, and adobe whether there is an Adobe APP14 segment,
	// adobeTransform being the transform of the last one. See
	// addFrameSegment.
	framed, progressive bool
	sof                 []byte
	jfif, adobe         bool
	adobeTransform      byte
}

// scanJPEG reads the JPEG image at the start of b, ITU-T T.81, Annex B,
// to the end of its EOI marker. It reads the marker segments, B.1.1.4,
// and skips the entropy-coded data after each scan header by its byte
// stuffing, B.1.1.5, without decoding it: a 0xFF byte in it is followed by
// a 0x00 byte, or by an RSTm marker, and any other marker ends it. Fill
// bytes, 0xFF before a marker (B.1.1.2), are skipped. So are bytes other
// than 0xFF where a marker is expected, and a 0xFF followed by 0x00 there,
// which B.1.1.2 does not allow but image/jpeg skips as extraneous data, as
// libjpeg's next_marker does with a warning, so that DecodeAll reads every
// file that image/jpeg reads. Only the application segments before the
// first scan are kept, as libjpeg's jpeg_read_header, which libultrahdr
// uses, keeps them.
//
// A truncated image returns io.ErrUnexpectedEOF and a malformed one a
// FormatError. The work is linear in the size of the image.
func scanJPEG(b []byte) (*jpegImage, error) {
	if len(b) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	if b[0] != 0xff || b[1] != markerSOI {
		return nil, FormatError("missing SOI marker")
	}
	img := &jpegImage{}
	scanned := false
	i := 2
	for {
		// Skip extraneous data up to the 0xFF that starts a marker.
		j := bytes.IndexByte(b[i:], 0xff)
		if j < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		i += j + 1
		if i < len(b) && b[i] == 0x00 {
			// image/jpeg takes this 0x00, unlike one after fill bytes,
			// for extraneous data too.
			i++
			continue
		}
		for i < len(b) && b[i] == 0xff {
			i++
		}
		if i >= len(b) {
			return nil, io.ErrUnexpectedEOF
		}
		m := b[i]
		i++
		switch {
		case m == markerEOI:
			if !scanned {
				return nil, FormatError("EOI marker before any scan")
			}
			img.size = i
			return img, nil
		case m == markerSOI || m == 0x00:
			return nil, FormatError(fmt.Sprintf("unexpected marker 0x%02x at offset %d", m, i-2))
		case m == markerTEM || (m >= markerRST0 && m <= markerRST7):
			// Markers without a segment, Table B.1.
			continue
		}
		if len(b)-i < 2 {
			return nil, io.ErrUnexpectedEOF
		}
		n := int(b[i])<<8 | int(b[i+1])
		if n < 2 {
			return nil, FormatError(fmt.Sprintf("marker 0x%02x has a segment length of %d", m, n))
		}
		if len(b)-i < n {
			return nil, io.ErrUnexpectedEOF
		}
		payload := b[i+2 : i+n : i+n]
		if !scanned {
			img.addSegment(m, payload, i+2)
		}
		img.addFrameSegment(m, payload)
		i += n
		if m == markerSOS {
			scanned = true
			var err error
			if i, err = skipEntropyCoded(b, i); err != nil {
				return nil, err
			}
		}
	}
}

// skipEntropyCoded returns the offset of the marker that ends the
// entropy-coded data starting at b[i], ITU-T T.81, B.1.1.5.
func skipEntropyCoded(b []byte, i int) (int, error) {
	for {
		j := bytes.IndexByte(b[i:], 0xff)
		if j < 0 {
			return 0, io.ErrUnexpectedEOF
		}
		i += j
		// Skip fill bytes, so that b[i] is the last 0xFF before a code.
		for i+1 < len(b) && b[i+1] == 0xff {
			i++
		}
		if i+1 >= len(b) {
			return 0, io.ErrUnexpectedEOF
		}
		if c := b[i+1]; c == 0x00 || (c >= markerRST0 && c <= markerRST7) {
			i += 2
			continue
		}
		return i, nil
	}
}

// addSegment keeps the payload of an application segment that Ultra HDR
// uses, or that holds the Exif of the image; pos is the offset of
// payload[0] in the image.
func (img *jpegImage) addSegment(m byte, payload []byte, pos int) {
	switch m {
	case markerAPP1:
		switch {
		case img.exif == nil && bytes.HasPrefix(payload, []byte(exifSignature)):
			img.exif = payload[len(exifSignature):]
		case img.xmp == nil && bytes.HasPrefix(payload, []byte(xmpNamespace)):
			img.xmp = payload[len(xmpNamespace):]
		}
	case markerAPP2:
		switch {
		case bytes.HasPrefix(payload, []byte(iccSignature)):
			img.icc = append(img.icc, payload[len(iccSignature):])
		case img.iso == nil && bytes.HasPrefix(payload, []byte(isoNamespace)):
			img.iso = payload[len(isoNamespace):]
		case img.mpf == nil && bytes.HasPrefix(payload, []byte(mpfSignature)):
			img.mpf = payload[len(mpfSignature):]
			img.mpfPos = pos + len(mpfSignature)
		}
	}
}

// addFrameSegment keeps from a marker segment what image/jpeg reads to
// size the buffers it decodes the image into: the first frame header of
// the frames that it decodes, SOF0 to SOF2, since it rejects a second
// one, and its APP0 and APP14 segments, which decide whether an image of
// three components is RGB. image/jpeg reads those segments wherever they
// are, after a scan too, and an APP0 segment shorter than 5 bytes or an
// APP14 one shorter than 12 does not change what it read from earlier
// ones (processApp0Marker and processApp14Marker in image/jpeg).
func (img *jpegImage) addFrameSegment(m byte, payload []byte) {
	switch {
	case m >= markerSOF0 && m <= markerSOF2:
		if !img.framed {
			img.framed, img.sof, img.progressive = true, payload, m == markerSOF2
		}
	case m == markerAPP0 && len(payload) >= 5:
		img.jfif = string(payload[:5]) == "JFIF\x00"
	case m == markerAPP14 && len(payload) >= 12 && string(payload[:5]) == "Adobe":
		img.adobe, img.adobeTransform = true, payload[11]
	}
}
