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

package png

// The tests decode datastreams that internal/pngtest writes from the
// specification itself, sharing no code with the decoder. These short
// names keep the tables of chunks readable.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"

	"manael.org/x/image/internal/pngtest"
)

type (
	chunk     = pngtest.Chunk
	format    = pngtest.Format
	control   = pngtest.Control
	frame     = pngtest.Frame
	animation = pngtest.Animation
)

var (
	pngFile   = pngtest.File
	be32      = pngtest.BE32
	ihdr      = pngtest.IHDR
	actl      = pngtest.ACTL
	fctl      = pngtest.FCTL
	fdat      = pngtest.FDAT
	idat      = pngtest.IDAT
	iend      = pngtest.IEND
	imageData = pngtest.ImageData
	nrgba64At = pngtest.NRGBA64At
	solid     = pngtest.Solid
	gradient  = pngtest.Gradient
	rgba8     = pngtest.RGBA8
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

func cicpChunk(p, t, m, r uint8) chunk { return chunk{Type: "cICP", Data: []byte{p, t, m, r}} }

var (
	pqChunk  = cicpChunk(9, 16, 0, 1)
	hlgChunk = cicpChunk(9, 18, 0, 1)
	// mdcvChunk is Examples 5 to 8 of Section 11.3.2.7.
	mdcvChunk = chunk{Type: "mDCV", Data: append(be16(35400, 14600, 8500, 39850, 6550, 2300, 15635, 16450), pngtest.BE32(40000000, 5)...)}
	mdcv      = &MasteringDisplay{Primaries: [3][2]uint16{{35400, 14600}, {8500, 39850}, {6550, 2300}}, WhitePoint: [2]uint16{15635, 16450}, MaxLuminance: 40000000, MinLuminance: 5}
	// clliChunk is Examples 13 and 14 of Section 11.3.2.8.
	clliChunk = chunk{Type: "cLLI", Data: pngtest.BE32(10000000, 2500000)}
	clli      = &ContentLightLevel{MaxCLL: 10000000, MaxFALL: 2500000}
	srgbChunk = chunk{Type: "sRGB", Data: []byte{1}}
	gamaChunk = chunk{Type: "gAMA", Data: pngtest.BE32(45455)}
	// chrmChunk is the cHRM of sRGB, Section 11.3.2.5, Table 17.
	chrmChunk = chunk{Type: "cHRM", Data: pngtest.BE32(31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000)}
	chrm      = &Chromaticities{WhitePoint: [2]uint32{31270, 32900}, Red: [2]uint32{64000, 33000}, Green: [2]uint32{30000, 60000}, Blue: [2]uint32{15000, 6000}}
	bt2020    = &Chromaticities{WhitePoint: [2]uint32{31270, 32900}, Red: [2]uint32{70800, 29200}, Green: [2]uint32{17000, 79700}, Blue: [2]uint32{13100, 4600}}
	testICC   = []byte("not an ICC profile, which the package does not read")
)

func be16(vs ...uint16) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b
}

func intent(r RenderingIntent) *RenderingIntent { return &r }

// testFile returns a datastream of a 5 × 3 image in format f, with the
// chunks before PLTE and IDAT, and its image.
func testFile(f pngtest.Format, trns bool, before ...chunk) ([]byte, image.Image) {
	cs := append([]chunk{pngtest.IHDR(5, 3, f)}, before...)
	var p color.Palette
	switch {
	case f.ColorType == 3:
		var pc []chunk
		pc, p = pngtest.PaletteChunks(1<<f.Depth, trns)
		cs = append(cs, pc...)
	case trns && f.ColorType == 0:
		cs = append(cs, chunk{Type: "tRNS", Data: be16(1)})
	case trns && f.ColorType == 2:
		cs = append(cs, chunk{Type: "tRNS", Data: be16(1, 2, 3)})
	}
	m := pngtest.Patterned(image.Rect(0, 0, 5, 3), f, p, 1)
	cs = append(cs, pngtest.IDAT(pngtest.ImageData(m, f)), pngtest.IEND())
	return pngtest.File(cs...), m
}

var rgb16 = pngtest.Format{ColorType: 2, Depth: 16}

// cat returns its arguments joined.
func cat(bs ...[]byte) []byte { return bytes.Join(bs, nil) }

// must returns b, or panics on an error that a test does not expect.
func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
