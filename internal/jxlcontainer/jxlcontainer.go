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

package jxlcontainer

import "io"

// FormatError reports that the input is not a valid JPEG XL file, or
// that a box given to Write could not be written to one.
type FormatError string

func (e FormatError) Error() string { return "jxlcontainer: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid file that this
// package cannot handle, such as a box larger than the platform can hold
// in memory.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "jxlcontainer: unsupported feature: " + string(e) }

// BoxType is the four-character type of a box.
type BoxType [4]byte

func (t BoxType) String() string { return "'" + string(t[:]) + "'" }

// The box types that this package interprets. Sneyers et al. 2025,
// Sections 2.1.2 and 2.4, describe their roles; the payload layouts are
// those that libjxl's lib/jxl/decode.cc reads and lib/jxl/encode.cc
// writes.
var (
	TypeSignature          = BoxType{'J', 'X', 'L', ' '}
	TypeFileType           = BoxType{'f', 't', 'y', 'p'}
	TypeLevel              = BoxType{'j', 'x', 'l', 'l'}
	TypeCodestream         = BoxType{'j', 'x', 'l', 'c'}
	TypePartialCodestream  = BoxType{'j', 'x', 'l', 'p'}
	TypeJPEGReconstruction = BoxType{'j', 'b', 'r', 'd'}
	TypeExif               = BoxType{'E', 'x', 'i', 'f'}
	TypeXML                = BoxType{'x', 'm', 'l', ' '}
	TypeJUMBF              = BoxType{'j', 'u', 'm', 'b'}
	TypeBrotli             = BoxType{'b', 'r', 'o', 'b'}
)

// Box is a box other than those that structure the file: metadata such as
// Exif, XMP and JUMBF, JPEG reconstruction data, a Brotli-compressed box,
// or a box of a type this package does not know.
//
// Data is the payload as it is in the file, the bytes after the size and
// type fields of the box header. For a 'brob' box it is the type of the
// box it compresses followed by the Brotli stream, which is not
// decompressed; for a 'uuid' box it begins with the extended type.
type Box struct {
	Type BoxType
	Data []byte
}

// Signatures (Sneyers et al. 2025, Section 2.1.2): a naked codestream
// starts with the codestream's own signature, and a file in the
// container format with a signature box of 12 bytes, whose payload
// libjxl's JxlSignatureCheck in lib/jxl/decode.cc matches.
var (
	codestreamSignature = []byte{0xff, 0x0a}
	containerSignature  = []byte{0, 0, 0, 0x0c, 'J', 'X', 'L', ' ', 0x0d, 0x0a, 0x87, 0x0a}
)

// Kind is how a JPEG XL file holds its codestream.
type Kind int

const (
	// Naked is a codestream on its own, with no boxes around it.
	Naked Kind = iota + 1
	// Boxed is a file in the box-based container format.
	Boxed
)

// Detect reports whether b, the start of a file, is a naked codestream or
// a file in the container format. It returns io.ErrUnexpectedEOF when b
// is a proper prefix of a signature, and a FormatError when it starts
// with neither.
func Detect(b []byte) (Kind, error) {
	if hasSignature(b, codestreamSignature) {
		return Naked, nil
	}
	if hasSignature(b, containerSignature) {
		return Boxed, nil
	}
	if isPrefix(b, codestreamSignature) || isPrefix(b, containerSignature) {
		return 0, io.ErrUnexpectedEOF
	}
	return 0, FormatError("not a JPEG XL file")
}

func hasSignature(b, sig []byte) bool {
	return len(b) >= len(sig) && string(b[:len(sig)]) == string(sig)
}

func isPrefix(b, sig []byte) bool {
	return len(b) < len(sig) && string(sig[:len(b)]) == string(b)
}
