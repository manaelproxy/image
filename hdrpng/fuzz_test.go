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

package hdrpng

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unicode/utf8"

	"manael.org/x/image/internal/apngtest"
)

// fuzzMaxPixels bounds the images that checkDecode decodes, by the size
// that png.DecodeConfig reads from their IHDR chunk, so that a few bytes
// declaring a large image do not stall the fuzzer or make it run out of
// memory.
const fuzzMaxPixels = 1 << 16

// FuzzDecode checks that Decode and DecodeConfig return a documented
// error for arbitrary bytes, or what they document: the pixels that
// png.Decode returns, the configuration that png.DecodeConfig returns, the
// same colour chunks from both, Exif and XMP as checkDecodedMetadata
// checks them, and a colour space that Linear converts or rejects with an
// error.
func FuzzDecode(f *testing.F) {
	for _, c := range apngtest.FormatCases() {
		b, _ := testFile(c.Format, c.TRNS, pqChunk, mdcvChunk, clliChunk)
		f.Add(b)
	}
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk("a b", testICC), srgbChunk, gamaChunk, chrmChunk)
	f.Add(b)
	b, _ = testFile(apngtest.Format{ColorType: 3, Depth: 4}, true, srgbChunk, gamaChunk)
	f.Add(b)
	b, _ = testFile(rgb16, false, pqChunk, exifChunk(testExif), xmpChunk(testXMP))
	f.Add(b)
	g8 := apngtest.Format{ColorType: 0, Depth: 8}
	f.Add(apngtest.File(apngtest.IHDR(3, 2, g8), exifChunk([]byte("II*\x00\x08\x00\x00\x00")), apngtest.IDAT(apngtest.ImageData(apngtest.Patterned(image.Rect(0, 0, 3, 2), g8, nil, 0), g8)),
		itxtChunk("XML:com.adobe.xmp", true, testXMP, "en", "XMP"), apngtest.IEND()))
	files, _ := filepath.Glob(filepath.Join("testdata", "*.png"))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(checkDecode)
}

// checkError fails unless err is one that Decode documents.
func checkError(t *testing.T, what string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%s: undocumented error %v (%T)", what, err, err)
	}
}

func checkDecode(t *testing.T, data []byte) {
	wc, werr := png.DecodeConfig(bytes.NewReader(data))
	if werr == nil && wc.Width*wc.Height > fuzzMaxPixels {
		return
	}
	c, cerr := DecodeConfig(bytes.NewReader(data))
	m, err := Decode(bytes.NewReader(data))
	if cerr != nil {
		checkError(t, "DecodeConfig", cerr)
		if err == nil {
			t.Fatalf("Decode succeeded, DecodeConfig failed: %v", cerr)
		}
	}
	if err != nil {
		checkError(t, "Decode", err)
		return
	}
	// Decode reads only what png.Decode reads, so it succeeds only where
	// png.Decode does, with the same image; it rejects more, as its
	// documentation says.
	want, perr := png.Decode(bytes.NewReader(data))
	if perr != nil {
		t.Fatalf("Decode succeeded, png.Decode failed: %v", perr)
	}
	if !reflect.DeepEqual(m.Pixels, want) {
		t.Fatalf("Pixels %T %v are not the %T %v that png.Decode returns", m.Pixels, m.Pixels.Bounds(), want, want.Bounds())
	}
	if werr != nil || !reflect.DeepEqual(c.Config, wc) || !reflect.DeepEqual(c.Color, m.Color) {
		t.Fatalf("DecodeConfig returned %+v, %v, want %+v, %v with %+v", c, cerr, wc, werr, m.Color)
	}
	if m.Color.MasteringDisplay != nil && m.Color.CICP == nil {
		t.Fatal("mDCV without cICP")
	}
	checkDecodedMetadata(t, data, m)
	_, tf, serr := m.Color.Space()
	l, lerr := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if serr != nil {
		checkError(t, "Space", serr)
		if lerr == nil || lerr.Error() != serr.Error() {
			t.Fatalf("Linear returned %v where Space returned %v", lerr, serr)
		}
		return
	}
	if lerr != nil {
		t.Fatalf("Linear of %v: %v", tf, lerr)
	}
	if l.Rect != m.Pixels.Bounds() {
		t.Fatalf("Linear returned %v for an image of %v", l.Rect, m.Pixels.Bounds())
	}
}

// checkDecodedMetadata checks the Exif and XMP that Decode returned in m
// for data: each is nil or not empty and at most 16 MiB, the Exif is
// bytes of data that start with a byte-order mark, and Encode writes them
// so that Decode returns them again, or rejects XMP that is not UTF-8 or
// holds a null byte, which Decode returns as it is.
func checkDecodedMetadata(t *testing.T, data []byte, m *Image) {
	for _, item := range [][]byte{m.Exif, m.XMP} {
		if item != nil && len(item) == 0 || len(item) > 1<<24 {
			t.Fatalf("Decode returned an item of metadata of %d bytes, nil %v", len(item), item == nil)
		}
	}
	if m.Exif != nil && (!bytes.Contains(data, m.Exif) ||
		!bytes.HasPrefix(m.Exif, []byte("II*\x00")) && !bytes.HasPrefix(m.Exif, []byte("MM\x00*"))) {
		t.Fatalf("Decode returned Exif %q, not bytes of the datastream from a byte-order mark", m.Exif)
	}
	var buf bytes.Buffer
	err := Encode(&buf, &Image{Pixels: image.NewGray(image.Rect(0, 0, 1, 1)), Exif: m.Exif, XMP: m.XMP}, nil)
	if !utf8.Valid(m.XMP) || bytes.IndexByte(m.XMP, 0) >= 0 {
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Fatalf("Encode of XMP %q: error %v, want a FormatError", m.XMP, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Encode of the metadata that Decode returned: %v", err)
	}
	checkMetadata(t, decode(t, buf.Bytes()), m.Exif, m.XMP)
}

// FuzzEncode checks that Encode either returns a documented error before
// writing anything, or writes a datastream that Decode reads back with
// the same colour chunks, Exif and XMP, and the samples that png.Decode
// returns for what png.Encode writes, with the Exif and XMP in eXIf and
// iTXt chunks. The image is the one that data decodes to, with its
// colour chunks, or a gradient with colour chunks made from the other
// arguments: flags says which chunks it has, and whether they replace
// those of the decoded image. Exif and XMP are given as exif and xmp,
// which Encode rejects unless the Exif starts with a byte-order mark and
// the XMP is UTF-8 without a null byte.
func FuzzEncode(f *testing.F) {
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk("a b", testICC), gamaChunk, chrmChunk)
	f.Add(b, uint16(0), uint32(0), "", []byte(nil), uint32(0), uint32(0), uint8(0), []byte(nil), []byte(nil))
	b, _ = testFile(apngtest.Format{ColorType: 3, Depth: 4}, true, srgbChunk, gamaChunk, chrmChunk)
	f.Add(b, uint16(0), uint32(0), "", []byte(nil), uint32(0), uint32(0), uint8(0), testExif, testXMP)
	f.Add([]byte(nil), uint16(0xff), uint32(0x09100001), "Café", testICC, uint32(45455), uint32(10000000), uint8(1), testExif, []byte(nil))
	f.Add([]byte(nil), uint16(0x1ef), uint32(0x0c0d0001), "a", testICC, uint32(45455), uint32(10000000), uint8(0), []byte(nil), testXMP)
	f.Add([]byte(nil), uint16(0x1e1), uint32(0), "", []byte(nil), uint32(45455), uint32(0), uint8(3), []byte("Exif\x00\x00MM\x00*"), []byte("\xff"))
	f.Fuzz(checkEncode)
}

func checkEncode(t *testing.T, data []byte, flags uint16, cicp uint32, name string, profile []byte, gamma, lum uint32, ri uint8, exif, xmp []byte) {
	m := &Image{Pixels: apngtest.Gradient(5, 3)}
	decoded := false
	if wc, err := png.DecodeConfig(bytes.NewReader(data)); err == nil && wc.Width*wc.Height <= fuzzMaxPixels {
		if d, err := Decode(bytes.NewReader(data)); err == nil {
			m, decoded = d, true
		}
	}
	if !decoded || flags&1 != 0 {
		decoded = false
		m.Color = fuzzColor(flags, cicp, name, profile, gamma, lum, ri)
	}
	m.Exif, m.XMP = exif, xmp
	// Section 11.3.4.5.2: Exif starts with a byte-order mark; Section
	// 11.3.3.4: the text of an iTXt chunk is UTF-8 without a null byte.
	badMeta := len(exif) != 0 && !bytes.HasPrefix(exif, []byte("II*\x00")) && !bytes.HasPrefix(exif, []byte("MM\x00*")) ||
		!utf8.Valid(xmp) || bytes.IndexByte(xmp, 0) >= 0
	var buf bytes.Buffer
	err := Encode(&buf, m, nil)
	if err != nil {
		checkError(t, "Encode", err)
		if buf.Len() != 0 {
			t.Fatalf("Encode wrote %d bytes before it returned %v", buf.Len(), err)
		}
		if badMeta {
			return
		}
		// Decode reads what Encode rejects only for the rules that PNG
		// Third Edition sets for encoders: no iCCP with sRGB, and only
		// the gAMA and cHRM values of sRGB with it.
		c := &m.Color
		encoderOnly := c.SRGB != nil && (c.ICCProfile != nil || c.Gamma != 0 && c.Gamma != srgbGamma ||
			c.Chromaticities != nil && *c.Chromaticities != srgbChromaticities)
		if decoded && !encoderOnly {
			t.Fatalf("Encode of a decoded image returned %v", err)
		}
		return
	}
	if badMeta {
		t.Fatalf("Encode accepted Exif %q and XMP %q", exif, xmp)
	}
	got, err := Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Decode of what Encode wrote: %v", err)
	}
	if !reflect.DeepEqual(got.Color, m.Color) {
		t.Fatalf("Color %+v, want %+v", got.Color, m.Color)
	}
	checkMetadata(t, got, exif, xmp)
	var want bytes.Buffer
	if err := png.Encode(&want, m.Pixels); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(withoutAdded(buf.Bytes()), want.Bytes()) {
		t.Fatal("Encode wrote other chunks than png.Encode, the colour chunks and the metadata chunks")
	}
	var wantExif, wantXMP [][]byte
	if len(exif) != 0 {
		wantExif = [][]byte{exif}
	}
	if len(xmp) != 0 {
		wantXMP = [][]byte{append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), xmp...)}
	}
	if got := chunkData(buf.Bytes(), "eXIf"); !reflect.DeepEqual(got, wantExif) {
		t.Fatalf("eXIf chunks %q, want %q", got, wantExif)
	}
	if got := chunkData(buf.Bytes(), "iTXt"); !reflect.DeepEqual(got, wantXMP) {
		t.Fatalf("iTXt chunks %q, want %q", got, wantXMP)
	}
}

// fuzzColor returns the colour chunks that FuzzEncode makes from its
// arguments.
func fuzzColor(flags uint16, cicp uint32, name string, profile []byte, gamma, lum uint32, ri uint8) Color {
	var c Color
	if flags&2 != 0 {
		c.CICP = &CICP{ColorPrimaries: uint8(cicp >> 24), TransferFunction: uint8(cicp >> 16), MatrixCoefficients: uint8(cicp >> 8), FullRange: cicp&1 != 0}
	}
	if flags&4 != 0 {
		c.MasteringDisplay = &MasteringDisplay{Primaries: [3][2]uint16{{uint16(lum), uint16(gamma)}}, WhitePoint: [2]uint16{uint16(lum >> 16), uint16(gamma >> 16)}, MaxLuminance: lum, MinLuminance: gamma}
	}
	if flags&8 != 0 {
		c.ContentLightLevel = &ContentLightLevel{MaxCLL: lum, MaxFALL: gamma}
	}
	if flags&16 != 0 || name != "" {
		c.ICCProfileName, c.ICCProfile = name, profile
	}
	if flags&32 != 0 {
		c.SRGB = intent(RenderingIntent(ri))
	}
	if flags&64 != 0 {
		c.Gamma = gamma
	}
	if flags&128 != 0 {
		ch := srgbChromaticities
		if flags&256 == 0 {
			ch.Red, ch.Blue = [2]uint32{lum, gamma}, [2]uint32{gamma, lum}
		}
		c.Chromaticities = &ch
	}
	return c
}
