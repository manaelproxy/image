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
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"manael.org/x/image/apng"
	"manael.org/x/image/internal/apngtest"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/pngmeta"
)

// Chunks of the tests, as apngtest writes them.
type chunk = apngtest.Chunk

func cicpChunk(p, t, m, r uint8) chunk { return chunk{Type: "cICP", Data: []byte{p, t, m, r}} }

var (
	pqChunk  = cicpChunk(9, 16, 0, 1)
	hlgChunk = cicpChunk(9, 18, 0, 1)
	// mdcvChunk is Examples 5 to 8 of Section 11.3.2.7.
	mdcvChunk = chunk{Type: "mDCV", Data: append(be16(35400, 14600, 8500, 39850, 6550, 2300, 15635, 16450), apngtest.BE32(40000000, 5)...)}
	mdcv      = &MasteringDisplay{Primaries: [3][2]uint16{{35400, 14600}, {8500, 39850}, {6550, 2300}}, WhitePoint: [2]uint16{15635, 16450}, MaxLuminance: 40000000, MinLuminance: 5}
	// clliChunk is Examples 13 and 14 of Section 11.3.2.8.
	clliChunk = chunk{Type: "cLLI", Data: apngtest.BE32(10000000, 2500000)}
	clli      = &ContentLightLevel{MaxCLL: 10000000, MaxFALL: 2500000}
	srgbChunk = chunk{Type: "sRGB", Data: []byte{1}}
	gamaChunk = chunk{Type: "gAMA", Data: apngtest.BE32(45455)}
	// chrmChunk is the cHRM of sRGB, Section 11.3.2.5, Table 17.
	chrmChunk = chunk{Type: "cHRM", Data: apngtest.BE32(31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000)}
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

// iccpChunk returns an iCCP chunk of the profile name and the profile,
// compressed.
func iccpChunk(name string, profile []byte) chunk {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(profile); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return chunk{Type: "iCCP", Data: append(append([]byte(name), 0, 0), buf.Bytes()...)}
}

// deflate returns b as a zlib datastream, Section 10.3, at the best
// compression, so that a long run of one byte is short.
func deflate(b []byte) []byte {
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		panic(err)
	}
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(b); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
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

// testFile returns a datastream of a 5 × 3 image in format f, with the
// chunks before PLTE and IDAT, and its image.
func testFile(f apngtest.Format, trns bool, before ...chunk) ([]byte, image.Image) {
	cs := append([]chunk{apngtest.IHDR(5, 3, f)}, before...)
	var p color.Palette
	switch {
	case f.ColorType == 3:
		var pc []chunk
		pc, p = apngtest.PaletteChunks(1<<f.Depth, trns)
		cs = append(cs, pc...)
	case trns && f.ColorType == 0:
		cs = append(cs, chunk{Type: "tRNS", Data: be16(1)})
	case trns && f.ColorType == 2:
		cs = append(cs, chunk{Type: "tRNS", Data: be16(1, 2, 3)})
	}
	m := apngtest.Patterned(image.Rect(0, 0, 5, 3), f, p, 1)
	cs = append(cs, apngtest.IDAT(apngtest.ImageData(m, f)), apngtest.IEND())
	return apngtest.File(cs...), m
}

var rgb16 = apngtest.Format{ColorType: 2, Depth: 16}

func decode(t *testing.T, b []byte) *Image {
	t.Helper()
	m, err := Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// checkLikePNG checks that m holds the image that png.Decode returns for
// b, and that DecodeConfig returns what png.DecodeConfig does, with the
// colour chunks of m.
func checkLikePNG(t *testing.T, b []byte, m *Image) {
	t.Helper()
	want, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Pixels, want) {
		t.Errorf("Pixels %T %v are not the %T %v that png.Decode returns", m.Pixels, m.Pixels.Bounds(), want, want.Bounds())
	}
	wc, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	c, err := DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if !reflect.DeepEqual(c.Config, wc) || !reflect.DeepEqual(c.Color, m.Color) {
		t.Errorf("DecodeConfig returned %+v, want %+v with %+v", c, wc, m.Color)
	}
}

// checkMetadata checks that m holds the Exif and XMP given, each nil when
// the one given is empty.
func checkMetadata(t *testing.T, m *Image, exif, xmp []byte) {
	t.Helper()
	if !bytes.Equal(m.Exif, exif) || (m.Exif == nil) != (len(exif) == 0) || !bytes.Equal(m.XMP, xmp) || (m.XMP == nil) != (len(xmp) == 0) {
		t.Errorf("Exif %q and XMP %q, want %q and %q", m.Exif, m.XMP, exif, xmp)
	}
}

func TestDecodeEveryFormat(t *testing.T) {
	for _, c := range apngtest.FormatCases() {
		t.Run(c.String(), func(t *testing.T) {
			b, _ := testFile(c.Format, c.TRNS, pqChunk, mdcvChunk, clliChunk)
			m := decode(t, b)
			checkLikePNG(t, b, m)
			want := Color{CICP: &CICP{9, 16, 0, true}, MasteringDisplay: mdcv, ContentLightLevel: clli}
			if !reflect.DeepEqual(m.Color, want) {
				t.Errorf("Color %+v, want %+v", m.Color, want)
			}
		})
	}
}

func TestDecodeSDR(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, conv := range []struct {
			name string
			m    func(image.Image) image.Image
		}{
			{"as-is", func(m image.Image) image.Image { return m }},
			{"16-bit", func(m image.Image) image.Image {
				out := image.NewNRGBA64(m.Bounds())
				for y := m.Bounds().Min.Y; y < m.Bounds().Max.Y; y++ {
					for x := m.Bounds().Min.X; x < m.Bounds().Max.X; x++ {
						out.Set(x, y, m.At(x, y))
					}
				}
				return out
			}},
		} {
			t.Run(c.Name+"/"+conv.name, func(t *testing.T) {
				var buf bytes.Buffer
				if err := png.Encode(&buf, conv.m(c.Image)); err != nil {
					t.Fatal(err)
				}
				m := decode(t, buf.Bytes())
				checkLikePNG(t, buf.Bytes(), m)
				if !reflect.DeepEqual(m.Color, Color{}) {
					t.Errorf("Color %+v of a file without colour chunks", m.Color)
				}
				p, tf, err := m.Color.Space()
				if p != BT709 || tf != TransferSRGB || err != nil {
					t.Errorf("Space() = %v, %v, %v, want BT.709 and sRGB", p, tf, err)
				}
			})
		}
	}
}

// ramp is the sample of pixel i, in raster order, of the 16 × 8 ramps
// that the fixtures hold, as THIRD_PARTY.md describes.
func ramp(i int) (r, g, b uint16) {
	return uint16(i * 516), uint16(65535 - i*516), uint16(i * 37 % 128 * 516)
}

func TestDecodeFixtures(t *testing.T) {
	type pix = func(x, y int) color.Color
	tests := []struct {
		file  string
		color Color
		typ   image.Image
		// at is the pixel the fixture was made from, or nil for a file
		// whose pixels the tool computed.
		at pix
	}{
		{"pq-rgb48.png", Color{CICP: &CICP{9, 16, 0, true}, Chromaticities: bt2020}, &image.RGBA64{}, func(x, y int) color.Color {
			r, g, b := ramp(y*16 + x)
			return color.RGBA64{r, g, b, 0xffff}
		}},
		{"hlg-rgba64.png", Color{CICP: &CICP{9, 18, 0, true}, Chromaticities: bt2020}, &image.NRGBA64{}, func(x, y int) color.Color {
			r, g, b := ramp(y*16 + x)
			return color.NRGBA64{r, g, b, uint16(x * 4369)}
		}},
		{"p3-rgb24.png", Color{CICP: &CICP{12, 13, 0, true}, Gamma: 45455, Chromaticities: &Chromaticities{
			WhitePoint: [2]uint32{31270, 32900}, Red: [2]uint32{68000, 32000}, Green: [2]uint32{26500, 69000}, Blue: [2]uint32{15000, 6000},
		}}, &image.RGBA{}, func(x, y int) color.Color {
			r, g, b := ramp(y*16 + x)
			return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0xff}
		}},
		{"pq-gray16-clli.png", Color{CICP: &CICP{9, 16, 0, true}, ContentLightLevel: &ContentLightLevel{MaxCLL: 1000 * 10000, MaxFALL: 250 * 10000}, Chromaticities: bt2020}, &image.Gray16{}, func(x, y int) color.Color {
			r, _, _ := ramp(y*16 + x)
			return color.Gray16{r}
		}},
		{"hlg-avifdec.png", Color{CICP: &CICP{9, 18, 0, true}, Chromaticities: bt2020}, &image.NRGBA64{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			m := decode(t, b)
			checkLikePNG(t, b, m)
			if !reflect.DeepEqual(m.Color, tt.color) {
				t.Errorf("Color %+v, want %+v", m.Color, tt.color)
			}
			if reflect.TypeOf(m.Pixels) != reflect.TypeOf(tt.typ) || m.Pixels.Bounds() != image.Rect(0, 0, 16, 8) {
				t.Fatalf("Pixels %T %v, want a 16x8 %T", m.Pixels, m.Pixels.Bounds(), tt.typ)
			}
			if tt.at != nil {
				for y := range 8 {
					for x := range 16 {
						if got, want := m.Pixels.At(x, y), tt.at(x, y); got != want {
							t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, got, want)
						}
					}
				}
			}
			checkLinear(t, m)
		})
	}
}

// checkLinear checks that m.Linear converts the pixels as the function
// of internal/hdrcolor for its colour space does.
func checkLinear(t *testing.T, m *Image) {
	t.Helper()
	p, tf, err := m.Color.Space()
	if err != nil {
		t.Fatalf("Space: %v", err)
	}
	got, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatalf("Linear: %v", err)
	}
	var want *hdrcolor.Image
	switch tf {
	case TransferSRGB:
		want, err = hdrcolor.FromSRGB(m.Pixels, hdrcolor.Primaries(p))
	case TransferPQ:
		want, err = hdrcolor.FromPQ(m.Pixels, hdrcolor.Primaries(p), ReferenceWhite)
	case TransferHLG:
		want, err = hdrcolor.FromHLG(m.Pixels, hdrcolor.Primaries(p), ReferenceWhite, DefaultHLGPeak)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got.Primaries != p || got.Rect != want.Rect || got.Stride != want.Stride || !reflect.DeepEqual(got.Pix, want.Pix) {
		t.Errorf("Linear returned a %v image of %v, not what internal/hdrcolor gives for %v %v", got.Rect, got.Primaries, p, tf)
	}
}

func TestDecodeColorChunks(t *testing.T) {
	name := "Caf\xe9 profile"
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk(name, testICC), srgbChunk, gamaChunk, chrmChunk)
	m := decode(t, b)
	checkLikePNG(t, b, m)
	want := Color{
		CICP: &CICP{9, 18, 0, true}, MasteringDisplay: mdcv, ContentLightLevel: clli,
		ICCProfileName: "Café profile", ICCProfile: testICC,
		SRGB: intent(RelativeColorimetric), Gamma: 45455, Chromaticities: chrm,
	}
	if !reflect.DeepEqual(m.Color, want) {
		t.Errorf("Color %+v, want %+v", m.Color, want)
	}
	// The colour chunks may come in any order before PLTE and IDAT, and
	// after the ancillary chunks that Table 7 does not order.
	b2, _ := testFile(apngtest.Format{ColorType: 3, Depth: 8}, true, chunk{Type: "tEXt", Data: []byte("a\x00b")}, chrmChunk, clliChunk, hlgChunk, mdcvChunk)
	m = decode(t, b2)
	checkLikePNG(t, b2, m)
	if m.Color.CICP == nil || m.Color.ContentLightLevel == nil || m.Color.MasteringDisplay == nil || m.Color.Chromaticities == nil {
		t.Errorf("Color %+v misses a chunk", m.Color)
	}
}

func TestDecodeAPNG(t *testing.T) {
	a := &apng.Animation{
		Config:  image.Config{Width: 4, Height: 3},
		Default: image.NewNRGBA(image.Rect(0, 0, 4, 3)),
		Frames:  []apng.Frame{{Image: apngtest.Gradient(4, 3), DelayNum: 1, DelayDen: 10}, {Image: apngtest.Gradient(2, 2), DelayNum: 1, DelayDen: 10}},
	}
	var buf bytes.Buffer
	if err := apng.EncodeAll(&buf, a, nil); err != nil {
		t.Fatal(err)
	}
	m := decode(t, buf.Bytes())
	checkLikePNG(t, buf.Bytes(), m)
}

// TestDecodeMetadata checks that Decode returns the Exif and XMP of
// datastreams with the chunks wherever Section 5.6, Table 7, allows them,
// beside colour chunks and in an APNG datastream, and that it decodes the
// rest as it decodes the datastream without them, as DecodeConfig does.
func TestDecodeMetadata(t *testing.T) {
	f := rgb16
	hdr := apngtest.IHDR(5, 3, f)
	data := apngtest.IDAT(apngtest.ImageData(apngtest.Patterned(image.Rect(0, 0, 5, 3), f, nil, 1), f))
	end := apngtest.IEND()
	indexed := apngtest.Format{ColorType: 3, Depth: 2}
	pal, p := apngtest.PaletteChunks(4, true)
	pix := apngtest.IDAT(apngtest.ImageData(apngtest.Patterned(image.Rect(0, 0, 5, 3), indexed, p, 1), indexed))
	actl := chunk{Type: "acTL", Data: apngtest.BE32(1, 0)}
	fctl := chunk{Type: "fcTL", Data: append(apngtest.BE32(0, 5, 3, 0, 0), 0, 1, 0, 10, 0, 0)}
	exifLE := []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	exif, xmp := exifChunk(testExif), xmpChunk(testXMP)
	other := []byte("<x:xmpmeta>another</x:xmpmeta>")

	tests := []struct {
		name      string
		chunks    []chunk
		exif, xmp []byte
	}{
		{"none", []chunk{hdr, data, end}, nil, nil},
		{"Exif and XMP", []chunk{hdr, exif, xmp, data, end}, testExif, testXMP},
		{"with colour chunks", []chunk{hdr, pqChunk, exif, mdcvChunk, xmp, clliChunk, data, end}, testExif, testXMP},
		{"XMP after IDAT", []chunk{hdr, exif, data, xmp, end}, testExif, testXMP},
		{"little-endian Exif", []chunk{hdr, exifChunk(exifLE), data, end}, exifLE, nil},
		{"indexed, eXIf after PLTE and tRNS", []chunk{apngtest.IHDR(5, 3, indexed), iccpChunk("p", testICC), pal[0], pal[1], exif, pix, xmp, end}, testExif, testXMP},
		{"APNG, metadata between fcTL and IDAT", []chunk{hdr, actl, fctl, exif, xmp, data, end}, testExif, testXMP},
		{"compressed XMP", []chunk{hdr, data, itxtChunk("XML:com.adobe.xmp", true, testXMP), end}, nil, testXMP},
		{"XMP with a language tag and translated keyword", []chunk{hdr, itxtChunk("XML:com.adobe.xmp", false, testXMP, "en", "XMP"), data, end}, nil, testXMP},
		{"XMP after other text chunks", []chunk{hdr,
			itxtChunk("Comment", true, other), itxtChunk("XML:com.adobe.xmpX", false, other), itxtChunk("XML", false, other),
			{Type: "tEXt", Data: append([]byte("XML:com.adobe.xmp\x00"), other...)}, {Type: "zTXt", Data: append([]byte("XML:com.adobe.xmp\x00\x00"), deflate(other)...)},
			data, xmp, end}, nil, testXMP},
		// Only the first iTXt chunk of XMP is read, and those after it
		// are read past like other text chunks, malformed ones included.
		{"second XMP", []chunk{hdr, xmp, data, xmpChunk(other), {Type: "iTXt", Data: []byte("XML:com.adobe.xmp\x00\x05")}, end}, nil, testXMP},
		{"iTXt chunks that are not XMP", []chunk{hdr, {Type: "iTXt"}, {Type: "iTXt", Data: []byte("XML")}, {Type: "iTXt", Data: []byte(" bad keyword\x00\x05")}, data, end}, nil, nil},
		{"empty XMP", []chunk{hdr, xmpChunk(nil), data, end}, nil, nil},
		{"XMP not UTF-8", []chunk{hdr, xmpChunk([]byte("\xff\xfe")), data, end}, nil, []byte("\xff\xfe")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := apngtest.File(tt.chunks...)
			m := decode(t, b)
			checkLikePNG(t, b, m)
			checkMetadata(t, m, tt.exif, tt.xmp)
			var plain []chunk
			for _, c := range tt.chunks {
				switch c.Type {
				case "eXIf", "iTXt", "tEXt", "zTXt":
				default:
					plain = append(plain, c)
				}
			}
			m.Exif, m.XMP = nil, nil
			if want := decode(t, apngtest.File(plain...)); !reflect.DeepEqual(m, want) {
				t.Error("Decode returned a different image from the datastream without metadata")
			}
		})
	}
}

// TestDecodeMetadataAllocs checks that the Length of a metadata chunk
// does not set an allocation: a chunk that claims 16 MiB or 2^31-1 bytes
// and holds a few returns io.ErrUnexpectedEOF having allocated little,
// from Decode and DecodeConfig.
func TestDecodeMetadataAllocs(t *testing.T) {
	hdr := apngtest.File(apngtest.IHDR(1, 1, rgb16))
	for _, tc := range []struct {
		typ    string
		length uint32
		data   []byte
	}{
		{"eXIf", 1 << 24, testExif},
		{"iTXt", maxUint31, xmpChunk(testXMP).Data},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			data := bytes.Join([][]byte{hdr, apngtest.BE32(tc.length), []byte(tc.typ), tc.data}, nil)
			for name, decode := range map[string]func(io.Reader) error{
				"Decode":       func(r io.Reader) error { _, err := Decode(r); return err },
				"DecodeConfig": func(r io.Reader) error { _, err := DecodeConfig(r); return err },
			} {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				err := decode(bytes.NewReader(data))
				runtime.ReadMemStats(&after)
				if err != io.ErrUnexpectedEOF {
					t.Errorf("%s error = %v, want io.ErrUnexpectedEOF", name, err)
				}
				if n := after.TotalAlloc - before.TotalAlloc; n > 256<<10 {
					t.Errorf("%s of a %s chunk of %d bytes cut short allocated %d bytes", name, tc.typ, tc.length, n)
				}
			}
		})
	}
}

func TestDecodeErrors(t *testing.T) {
	f := apngtest.Format{ColorType: 2, Depth: 8}
	ihdr := apngtest.IHDR(5, 3, f)
	data := apngtest.IDAT(apngtest.ImageData(apngtest.Patterned(image.Rect(0, 0, 5, 3), f, nil, 1), f))
	end := apngtest.IEND()
	file := func(cs ...chunk) []byte { return apngtest.File(cs...) }
	good := file(ihdr, data, end)
	plte, _ := apngtest.PaletteChunks(4, false)
	long := make([]byte, 0)
	for range 80 {
		long = append(long, 'a')
	}
	half := len(data.Data) / 2
	raw := func(b ...[]byte) []byte { return bytes.Join(b, nil) }
	bad := func(c chunk) chunk { c.BadCRC = true; return c }
	exif := exifChunk(testExif)
	// XMP of 16 MiB and one more byte, which zlib codes in some 16 KiB.
	big := deflate(make([]byte, pngmeta.MaxSize+1))
	// xmpWith returns an iTXt chunk of the keyword of XMP and the bytes
	// of b after it.
	xmpWith := func(b ...[]byte) chunk {
		return chunk{Type: "iTXt", Data: raw(append([][]byte{[]byte("XML:com.adobe.xmp\x00")}, b...)...)}
	}
	tests := []struct {
		name string
		b    []byte
		err  error
	}{
		{"signature", append([]byte("\x89PNG\r\n\x1a\x0a"[:7]+"x"), good[8:]...), FormatError("")},
		{"IHDR not first", file(pqChunk, ihdr, data, end), FormatError("")},
		{"two IHDR", file(ihdr, ihdr, data, end), FormatError("")},
		{"IHDR length", file(chunk{Type: "IHDR", Data: ihdr.Data[:12]}, data, end), FormatError("")},
		{"bit depth", file(apngtest.IHDR(5, 3, apngtest.Format{ColorType: 2, Depth: 4}), data, end), FormatError("")},
		{"zero width", file(apngtest.IHDR(0, 3, f), data, end), FormatError("")},
		{"too many pixels", file(apngtest.IHDR(1<<15, 1<<14, f), data, end), UnsupportedError("")},
		{"CRC", file(ihdr, chunk{Type: "cICP", Data: pqChunk.Data, BadCRC: true}, data, end), FormatError("")},
		{"ancillary CRC", file(ihdr, chunk{Type: "tEXt", Data: []byte("a\x00b"), BadCRC: true}, data, end), FormatError("")},
		{"chunk type", file(ihdr, chunk{Type: "cI1P", Data: pqChunk.Data}, data, end), FormatError("")},
		{"unknown critical chunk", file(ihdr, chunk{Type: "CICP", Data: pqChunk.Data}, data, end), UnsupportedError("")},
		{"no IDAT", file(ihdr, end), FormatError("")},
		{"IDAT not consecutive", file(ihdr, chunk{Type: "IDAT", Data: data.Data[:half]}, chunk{Type: "tEXt", Data: []byte("a\x00b")}, chunk{Type: "IDAT", Data: data.Data[half:]}, end), FormatError("")},
		{"trailing IDAT", file(ihdr, data, chunk{Type: "tEXt", Data: []byte("a\x00b")}, chunk{Type: "IDAT"}, end), FormatError("")},
		{"image data", file(ihdr, chunk{Type: "IDAT", Data: data.Data[:half]}, end), FormatError("")},
		{"indexed without PLTE", file(apngtest.IHDR(5, 3, apngtest.Format{ColorType: 3, Depth: 8}), data, end), FormatError("")},
		{"two PLTE", file(ihdr, plte[0], plte[0], data, end), FormatError("")},
		{"cICP after PLTE", file(ihdr, plte[0], pqChunk, data, end), FormatError("")},
		{"cICP after IDAT", file(ihdr, data, pqChunk, end), FormatError("")},
		{"two cICP", file(ihdr, pqChunk, hlgChunk, data, end), FormatError("")},
		{"two mDCV", file(ihdr, pqChunk, mdcvChunk, mdcvChunk, data, end), FormatError("")},
		{"cICP length", file(ihdr, chunk{Type: "cICP", Data: []byte{9, 16, 0}}, data, end), FormatError("")},
		{"cICP matrix", file(ihdr, cicpChunk(9, 16, 1, 1), data, end), FormatError("")},
		{"cICP range", file(ihdr, cicpChunk(9, 16, 0, 2), data, end), FormatError("")},
		{"mDCV without cICP", file(ihdr, mdcvChunk, data, end), FormatError("")},
		{"mDCV length", file(ihdr, pqChunk, chunk{Type: "mDCV", Data: mdcvChunk.Data[:20]}, data, end), FormatError("")},
		{"mDCV luminance", file(ihdr, pqChunk, chunk{Type: "mDCV", Data: append(slicesClone(mdcvChunk.Data[:16]), apngtest.BE32(1<<31, 5)...)}, data, end), FormatError("")},
		{"cLLI length", file(ihdr, chunk{Type: "cLLI", Data: clliChunk.Data[:4]}, data, end), FormatError("")},
		{"cLLI value", file(ihdr, chunk{Type: "cLLI", Data: apngtest.BE32(1, 1<<31)}, data, end), FormatError("")},
		{"sRGB intent", file(ihdr, chunk{Type: "sRGB", Data: []byte{4}}, data, end), FormatError("")},
		{"sRGB length", file(ihdr, chunk{Type: "sRGB"}, data, end), FormatError("")},
		{"gAMA zero", file(ihdr, chunk{Type: "gAMA", Data: apngtest.BE32(0)}, data, end), FormatError("")},
		{"gAMA value", file(ihdr, chunk{Type: "gAMA", Data: apngtest.BE32(1 << 31)}, data, end), FormatError("")},
		{"cHRM length", file(ihdr, chunk{Type: "cHRM", Data: chrmChunk.Data[:28]}, data, end), FormatError("")},
		{"cHRM value", file(ihdr, chunk{Type: "cHRM", Data: append(slicesClone(chrmChunk.Data[:28]), apngtest.BE32(1<<31)...)}, data, end), FormatError("")},
		{"iCCP empty name", file(ihdr, iccpChunk("", testICC), data, end), FormatError("")},
		{"iCCP leading space", file(ihdr, iccpChunk(" a", testICC), data, end), FormatError("")},
		{"iCCP trailing space", file(ihdr, iccpChunk("a ", testICC), data, end), FormatError("")},
		{"iCCP consecutive spaces", file(ihdr, iccpChunk("a  b", testICC), data, end), FormatError("")},
		{"iCCP control character", file(ihdr, iccpChunk("a\nb", testICC), data, end), FormatError("")},
		{"iCCP name of 80 bytes", file(ihdr, iccpChunk(string(long), testICC), data, end), FormatError("")},
		{"iCCP without separator", file(ihdr, chunk{Type: "iCCP", Data: []byte("abc")}, data, end), FormatError("")},
		{"iCCP without method", file(ihdr, chunk{Type: "iCCP", Data: []byte("abc\x00")}, data, end), FormatError("")},
		{"iCCP method", file(ihdr, chunk{Type: "iCCP", Data: append([]byte("a\x00\x01"), iccpChunk("a", testICC).Data[3:]...)}, data, end), FormatError("")},
		{"iCCP zlib", file(ihdr, chunk{Type: "iCCP", Data: []byte("a\x00\x00garbage")}, data, end), FormatError("")},
		{"iCCP truncated zlib", file(ihdr, chunk{Type: "iCCP", Data: iccpChunk("a", testICC).Data[:12]}, data, end), FormatError("")},
		{"iCCP trailing data", file(ihdr, chunk{Type: "iCCP", Data: append(iccpChunk("a", testICC).Data, 0)}, data, end), FormatError("")},
		{"iCCP empty profile", file(ihdr, iccpChunk("a", nil), data, end), FormatError("")},
		{"iCCP profile too large", file(ihdr, iccpChunk("a", make([]byte, pngmeta.MaxSize+1)), data, end), UnsupportedError("")},
		{"second eXIf", file(ihdr, exif, exif, data, end), FormatError("")},
		{"eXIf after IDAT", file(ihdr, data, exif, end), FormatError("")},
		{"eXIf CRC", file(ihdr, bad(exif), data, end), FormatError("")},
		{"eXIf CRC without a byte-order mark", file(ihdr, bad(exifChunk([]byte("Exif\x00\x00"))), data, end), FormatError("")},
		{"eXIf without a byte-order mark", file(ihdr, exifChunk([]byte("II\x00*\x00\x00\x00\x08")), data, end), FormatError("")},
		{"eXIf of JPEG's APP1 segment", file(ihdr, exifChunk(raw([]byte("Exif\x00\x00"), testExif)), data, end), FormatError("")},
		{"eXIf shorter than a byte-order mark", file(ihdr, exifChunk([]byte("MM\x00")), data, end), FormatError("")},
		{"empty eXIf", file(ihdr, exifChunk(nil), data, end), FormatError("")},
		// Exif of more than 16 MiB is rejected before its data is read.
		{"eXIf over 16 MiB", raw(file(ihdr), apngtest.BE32(pngmeta.MaxSize+1), []byte("eXIf"), testExif), UnsupportedError("")},
		{"eXIf of 16 MiB cut short", raw(file(ihdr), apngtest.BE32(pngmeta.MaxSize), []byte("eXIf"), testExif), io.ErrUnexpectedEOF},
		{"iTXt of XMP of 2^31-1 bytes", raw(file(ihdr, data), apngtest.BE32(maxUint31), []byte("iTXt"), xmpChunk(testXMP).Data), io.ErrUnexpectedEOF},
		{"iTXt of XMP CRC", file(ihdr, bad(xmpChunk(testXMP)), data, end), FormatError("")},
		{"iTXt of XMP without a compression flag", file(ihdr, xmpWith([]byte{0}), data, end), FormatError("")},
		{"iTXt of XMP compression flag", file(ihdr, data, xmpWith([]byte{2, 0, 0, 0}, testXMP), end), FormatError("")},
		{"iTXt of XMP compression method", file(ihdr, data, xmpWith([]byte{1, 1, 0, 0}, deflate(testXMP)), end), FormatError("")},
		{"iTXt of XMP language tag not terminated", file(ihdr, xmpWith([]byte{0, 0}, []byte("en")), data, end), FormatError("")},
		{"iTXt of XMP translated keyword not terminated", file(ihdr, data, xmpWith([]byte{0, 0, 0}, []byte("XMP")), end), FormatError("")},
		{"iTXt of XMP corrupt text", file(ihdr, data, xmpWith([]byte{1, 0, 0, 0, 0x78, 0x9c, 0xff}, deflate(testXMP)[3:]), end), FormatError("")},
		{"iTXt of XMP data after the text", file(ihdr, data, xmpWith([]byte{1, 0, 0, 0}, deflate(testXMP), []byte{0}), end), FormatError("")},
		{"iTXt of compressed XMP over 16 MiB", file(ihdr, xmpWith([]byte{1, 0, 0, 0}, big), data, end), UnsupportedError("")},
		{"iTXt of XMP over 16 MiB", file(ihdr, data, xmpWith([]byte{0, 0, 0, 0}, make([]byte, pngmeta.MaxSize+1)), end), UnsupportedError("")},
		// The iTXt chunk of XMP is parsed once every chunk has been
		// checked, so a later chunk error is returned first.
		{"iTXt of XMP before a CRC error", file(ihdr, xmpWith([]byte{2}), data, bad(end)), FormatError("CRC")},
		{"truncated", good[:len(good)-1], io.ErrUnexpectedEOF},
		{"empty", nil, io.ErrUnexpectedEOF},
	}
	// configOK holds the cases whose error is after the header of the
	// first IDAT chunk, which DecodeConfig does not read.
	// DecodeConfig does not parse the iTXt chunk of XMP either, wherever
	// it is.
	configOK := map[string]bool{"IDAT not consecutive": true, "trailing IDAT": true, "image data": true, "cICP after IDAT": true, "truncated": true,
		"eXIf after IDAT": true}
	for _, tt := range tests {
		if strings.HasPrefix(tt.name, "iTXt of ") && !strings.HasSuffix(tt.name, " CRC") {
			configOK[tt.name] = true
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(bytes.NewReader(tt.b))
			checkErr(t, "Decode", err, tt.err)
			// DecodeConfig reads only to the first IDAT chunk, and finds
			// what is wrong before it.
			_, cerr := DecodeConfig(bytes.NewReader(tt.b))
			if configOK[tt.name] {
				if cerr != nil {
					t.Errorf("DecodeConfig: %v", cerr)
				}
				return
			}
			checkErr(t, "DecodeConfig", cerr, tt.err)
		})
	}
	if _, err := Decode(bytes.NewReader(good)); err != nil {
		t.Errorf("Decode of the file the errors are made from: %v", err)
	}
}

func slicesClone(b []byte) []byte { return append([]byte(nil), b...) }

// checkErr checks that err is want: of the same type for a FormatError or
// an UnsupportedError, with a message that holds the text of want, which
// is usually empty, and errors.Is otherwise.
func checkErr(t *testing.T, what string, err, want error) {
	t.Helper()
	switch w := want.(type) {
	case FormatError, UnsupportedError:
		if reflect.TypeOf(err) != reflect.TypeOf(want) {
			t.Errorf("%s returned %v (%T), want a %T", what, err, err, want)
		} else if s := reflect.ValueOf(w).String(); !strings.Contains(err.Error(), s) {
			t.Errorf("%s returned %v, want an error about %q", what, err, s)
		}
	default:
		if !errors.Is(err, want) {
			t.Errorf("%s returned %v, want %v", what, err, want)
		}
	}
}

// TestDecodeConfigReadsToIDAT checks that DecodeConfig reads no further
// than the header of the first IDAT chunk.
func TestDecodeConfigReadsToIDAT(t *testing.T) {
	b, _ := testFile(rgb16, false, pqChunk, clliChunk)
	i := bytes.Index(b, []byte("IDAT")) + 4
	r := bytes.NewReader(b[:i])
	c, err := DecodeConfig(r)
	if err != nil {
		t.Fatal(err)
	}
	if c.Width != 5 || c.Height != 3 || c.ColorModel != color.RGBA64Model || c.Color.CICP == nil || c.Color.ContentLightLevel == nil {
		t.Errorf("DecodeConfig returned %+v", c)
	}
	if _, err := Decode(bytes.NewReader(b[:i])); err != io.ErrUnexpectedEOF {
		t.Errorf("Decode of the same bytes returned %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestDecodeTruncations(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "pq-gray16-clli.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range imagetest.Truncations(b) {
		if _, err := Decode(bytes.NewReader(tb)); err != io.ErrUnexpectedEOF {
			t.Errorf("Decode of %d of %d bytes returned %v, want io.ErrUnexpectedEOF", len(tb), len(b), err)
		}
	}
}
