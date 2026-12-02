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

// Package pngmeta writes and reads the chunks of a PNG datastream that
// hold an image's ICC profile, Exif and XMP metadata, PNG Specification
// (Third Edition): the iCCP chunk, Section 11.3.2.3, the eXIf chunk,
// Section 11.3.4.5, and an iTXt chunk, Section 11.3.3.4, with the keyword
// XML:com.adobe.xmp that Section 11.3.3.1, Table 21, predefines for XMP.
// The apng and hdrpng packages share it, so that both write and read the
// metadata alike.
//
// The metadata is passed through: the functions return and take each item
// as it is coded, and neither parse nor apply an ICC profile, Exif or
// XMP. They work on the data of one chunk, without its length, type and
// CRC, which the caller reads and writes with the rest of its datastream.
//
// # Writing
//
// Check checks an ICC profile, Exif and XMP against the forms and bounds
// that the packages accept, and ICCP and XMP return the data of the
// chunks that hold them; the data of an eXIf chunk is the Exif itself.
// ProfileName checks a profile name that a caller gives.
//
// # Reading
//
// ParseICCP, ParseEXIf and ParseXMP take the data of a chunk, which is
// untrusted input. A malformed chunk returns a FormatError, and an item
// larger than MaxSize an UnsupportedError; ParseICCP decompresses no more
// than MaxSize bytes and one more of a profile. The caller bounds how
// much of the datastream it reads into a chunk's data.
package pngmeta
