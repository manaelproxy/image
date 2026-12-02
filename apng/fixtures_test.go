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

package apng

// The tests decode datastreams that internal/apngtest writes from the
// specification itself, sharing no code with the decoder. These short
// names keep the tables of chunks readable.

import (
	"bytes"
	"compress/zlib"

	"manael.org/x/image/internal/apngtest"
)

type (
	chunk     = apngtest.Chunk
	format    = apngtest.Format
	control   = apngtest.Control
	frame     = apngtest.Frame
	animation = apngtest.Animation
)

var (
	pngFile   = apngtest.File
	be32      = apngtest.BE32
	ihdr      = apngtest.IHDR
	actl      = apngtest.ACTL
	fctl      = apngtest.FCTL
	fdat      = apngtest.FDAT
	idat      = apngtest.IDAT
	iend      = apngtest.IEND
	imageData = apngtest.ImageData
	nrgba64At = apngtest.NRGBA64At
	solid     = apngtest.Solid
	gradient  = apngtest.Gradient
	rgba8     = apngtest.RGBA8
)

// deflate returns b as a zlib datastream, Section 10.3, at the best
// compression, so that a long run of one byte is short.
func deflate(b []byte) []byte {
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		panic(err)
	}
	if _, err := zw.Write(b); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// iccpChunk returns an iCCP chunk, Section 11.3.2.3, of the profile name
// and the profile compressed with zlib, compression method 0.
func iccpChunk(name string, profile []byte) chunk {
	return chunk{Type: "iCCP", Data: bytes.Join([][]byte{[]byte(name), {0, 0}, deflate(profile)}, nil)}
}

// exifChunk returns an eXIf chunk, Section 11.3.4.5, of the Exif.
func exifChunk(exif []byte) chunk { return chunk{Type: "eXIf", Data: exif} }

// itxtChunk returns an iTXt chunk, Section 11.3.3.4, of the keyword and
// the text, compressed with zlib when compressed is set, with the
// language tag and translated keyword of extra, two strings, or empty
// ones.
func itxtChunk(keyword string, compressed bool, text []byte, extra ...string) chunk {
	lang, translated := "", ""
	if len(extra) == 2 {
		lang, translated = extra[0], extra[1]
	}
	flag := byte(0)
	if compressed {
		flag, text = 1, deflate(text)
	}
	return chunk{Type: "iTXt", Data: bytes.Join([][]byte{
		[]byte(keyword), {0, flag, 0}, []byte(lang), {0}, []byte(translated), {0}, text,
	}, nil)}
}

// xmpChunk returns the iTXt chunk of XMP that Section 11.3.3.1, Table 21,
// recommends: uncompressed, with an empty language tag and translated
// keyword.
func xmpChunk(xmp []byte) chunk { return itxtChunk("XML:com.adobe.xmp", false, xmp) }
