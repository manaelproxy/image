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
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/apngtest"
	"manael.org/x/image/internal/imagetest"
)

// encode returns m as Encode writes it with o.
func encode(t *testing.T, m *Image, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, m, o); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// chunkTypes returns the types of the chunks of the datastream b, in
// order.
func chunkTypes(b []byte) []string {
	var ts []string
	for b = b[len(signature):]; len(b) >= 12; {
		n := binary.BigEndian.Uint32(b)
		ts = append(ts, string(b[4:8]))
		b = b[12+n:]
	}
	return ts
}

// chunkData returns the data of the chunks of type typ of the datastream
// b, in order.
func chunkData(b []byte, typ string) [][]byte {
	var ds [][]byte
	for b = b[len(signature):]; len(b) >= 12; {
		n := binary.BigEndian.Uint32(b)
		if string(b[4:8]) == typ {
			ds = append(ds, b[8:8+n])
		}
		b = b[12+n:]
	}
	return ds
}

// withoutAdded returns the datastream b without the chunks that Encode
// adds to what png.Encoder writes: the colour chunks, eXIf and iTXt.
func withoutAdded(b []byte) []byte {
	out := []byte(signature)
	for b = b[len(signature):]; len(b) >= 12; {
		n := binary.BigEndian.Uint32(b)
		if t := chunkType(b[4:8]); !slices.Contains(colorChunks[:], t) && string(t[:]) != "eXIf" && string(t[:]) != "iTXt" {
			out = append(out, b[:12+n]...)
		}
		b = b[12+n:]
	}
	return out
}

// checkRoundTrip checks that Encode writes m, with o, as the datastream
// that png.Encoder writes of m.Pixels at the same compression level with
// the colour chunks of m.Color after IHDR, in the order of Encode, then
// the eXIf and iTXt chunks of m.Exif and m.XMP, and that Decode reads it
// back as png.Decode reads that datastream, with the same colour chunks,
// Exif and XMP.
func checkRoundTrip(t *testing.T, m *Image, o *Options) []byte {
	t.Helper()
	b := encode(t, m, o)
	var level png.CompressionLevel
	if o != nil {
		level = o.CompressionLevel
	}
	var want bytes.Buffer
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(&want, m.Pixels); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(withoutAdded(b), want.Bytes()) {
		t.Fatal("Encode wrote other chunks than png.Encoder, the colour chunks and the metadata chunks")
	}
	ts := chunkTypes(b)
	var added []string
	for _, ct := range colorChunks {
		if slices.Contains(ts, ct.String()) {
			added = append(added, ct.String())
		}
	}
	// Section 11.3.4.5 and Section 11.3.3.1, Table 21: the Exif as it is
	// given, and the XMP after the keyword, the compression flag and
	// method, and an empty language tag and translated keyword.
	var wantExif, wantXMP [][]byte
	if len(m.Exif) != 0 {
		added = append(added, "eXIf")
		wantExif = [][]byte{m.Exif}
	}
	if len(m.XMP) != 0 {
		added = append(added, "iTXt")
		wantXMP = [][]byte{append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), m.XMP...)}
	}
	if len(ts) < 1+len(added) || ts[0] != "IHDR" || !slices.Equal(ts[1:1+len(added)], added) {
		t.Errorf("chunks %v, want IHDR then %v", ts, added)
	}
	if got := chunkData(b, "eXIf"); !reflect.DeepEqual(got, wantExif) {
		t.Errorf("eXIf chunks %q, want %q", got, wantExif)
	}
	if got := chunkData(b, "iTXt"); !reflect.DeepEqual(got, wantXMP) {
		t.Errorf("iTXt chunks %q, want %q", got, wantXMP)
	}
	got := decode(t, b)
	checkLikePNG(t, b, got)
	if !reflect.DeepEqual(got.Color, m.Color) {
		t.Errorf("Color %+v, want %+v", got.Color, m.Color)
	}
	checkMetadata(t, got, m.Exif, m.XMP)
	return b
}

// TestEncodeEveryFormat decodes an image of every colour type and bit
// depth with every colour chunk, and writes it again.
func TestEncodeEveryFormat(t *testing.T) {
	colors := map[string][]chunk{
		"PQ with iCCP":  {pqChunk, mdcvChunk, clliChunk, iccpChunk("Caf\xe9 profile", testICC), gamaChunk, chunk{Type: "cHRM", Data: apngtest.BE32(31270, 32900, 70800, 29200, 17000, 79700, 13100, 4600)}},
		"HLG with sRGB": {hlgChunk, mdcvChunk, clliChunk, srgbChunk, gamaChunk, chrmChunk},
	}
	for _, c := range apngtest.FormatCases() {
		for name, cs := range colors {
			t.Run(c.String()+"/"+name, func(t *testing.T) {
				b, _ := testFile(c.Format, c.TRNS, cs...)
				m := decode(t, b)
				checkRoundTrip(t, m, nil)
			})
		}
	}
}

// TestEncodeSDR checks that an image without colour chunks is written
// byte for byte as png.Encoder writes it, at each compression level.
func TestEncodeSDR(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for level, name := range map[png.CompressionLevel]string{png.DefaultCompression: "default", png.NoCompression: "none", png.BestSpeed: "speed", png.BestCompression: "best"} {
			t.Run(c.Name+"/"+name, func(t *testing.T) {
				o := &Options{CompressionLevel: level}
				b := checkRoundTrip(t, &Image{Pixels: c.Image}, o)
				var want bytes.Buffer
				enc := png.Encoder{CompressionLevel: level}
				if err := enc.Encode(&want, c.Image); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(b, want.Bytes()) {
					t.Error("Encode of an image without colour chunks is not what png.Encoder writes")
				}
			})
		}
	}
	// A nil o is the default compression level.
	m := imagetest.Corpus()[0].Image
	var want bytes.Buffer
	if err := png.Encode(&want, m); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encode(t, &Image{Pixels: m}, nil), want.Bytes()) {
		t.Error("Encode with nil Options is not what png.Encode writes")
	}
}

// TestEncodeFixtures writes the decoded fixtures again.
func TestEncodeFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.png"))
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			m := decode(t, b)
			checkRoundTrip(t, m, nil)
		})
	}
}

// TestEncodeICCProfile checks the compression of the profile and the
// Latin-1 characters of its name.
func TestEncodeICCProfile(t *testing.T) {
	profile := bytes.Repeat([]byte("profile "), 1000)
	m := &Image{Pixels: apngtest.Gradient(5, 3), Color: Color{ICCProfileName: "Café ~ÿ", ICCProfile: profile}}
	small := checkRoundTrip(t, m, &Options{CompressionLevel: png.BestCompression})
	large := checkRoundTrip(t, m, &Options{CompressionLevel: png.NoCompression})
	if len(large) < len(small)+len(profile)/2 {
		t.Errorf("%d bytes without compression and %d with the best, want the profile stored", len(large), len(small))
	}
	if i := bytes.Index(small, []byte("iCCPCaf\xe9 ~\xff\x00\x00")); i < 0 {
		t.Error("the profile name is not written in Latin-1")
	}
}

// Metadata that the metadata tests write: big-endian Exif of a TIFF
// header and an empty IFD, and an XMP packet with a character outside
// ASCII.
var (
	testExif = []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")
	testXMP  = []byte(`<?xpacket begin="\ufeff" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`)
)

// TestEncodeMetadata encodes images of every colour type and bit depth,
// without colour chunks, with PQ and with an ICC profile, with the Exif
// and XMP each alone and together, and checks the chunks as
// checkRoundTrip does. Empty fields write the datastream without metadata
// byte for byte.
func TestEncodeMetadata(t *testing.T) {
	colors := map[string][]chunk{
		"none": nil,
		"PQ":   {pqChunk, mdcvChunk, clliChunk},
		"iCCP": {iccpChunk("ICC profile", testICC)},
	}
	cases := []struct {
		name      string
		exif, xmp []byte
	}{
		{"exif", testExif, nil},
		{"xmp", nil, testXMP},
		{"all", testExif, testXMP},
	}
	for _, c := range apngtest.FormatCases() {
		for cname, cs := range colors {
			b, _ := testFile(c.Format, c.TRNS, cs...)
			m := decode(t, b)
			plain := encode(t, m, nil)
			t.Run(c.String()+"/"+cname+"/empty", func(t *testing.T) {
				m := *m
				m.Exif, m.XMP = []byte{}, []byte{}
				if got := encode(t, &m, nil); !bytes.Equal(got, plain) {
					t.Error("empty metadata changed the datastream")
				}
			})
			for _, mc := range cases {
				t.Run(c.String()+"/"+cname+"/"+mc.name, func(t *testing.T) {
					m := *m
					m.Exif, m.XMP = mc.exif, mc.xmp
					checkRoundTrip(t, &m, nil)
				})
			}
		}
	}
}

// TestEncodeMetadataErrors checks that metadata that Encode cannot write
// returns a FormatError, and metadata of more than 16 MiB an
// UnsupportedError, before anything is written, and that 16 MiB is
// written.
func TestEncodeMetadataErrors(t *testing.T) {
	const maxSize = 1 << 24
	exif := func(n int) []byte { return append([]byte("II*\x00"), make([]byte, n-4)...) }
	xmp := func(n int) []byte { return bytes.Repeat([]byte{'x'}, n) }
	tests := []struct {
		name   string
		modify func(m *Image)
		err    error
	}{
		{"Exif of JPEG's APP1 segment", func(m *Image) { m.Exif = append([]byte("Exif\x00\x00"), testExif...) }, FormatError("")},
		{"Exif without a byte-order mark", func(m *Image) { m.Exif = []byte("II\x00*\x00\x00\x00\x08") }, FormatError("")},
		{"Exif shorter than a byte-order mark", func(m *Image) { m.Exif = []byte("MM\x00") }, FormatError("")},
		{"XMP not UTF-8", func(m *Image) { m.XMP = []byte("<x:xmpmeta>\xff</x:xmpmeta>") }, FormatError("")},
		{"XMP with a null byte", func(m *Image) { m.XMP = []byte("<x:xmpmeta>\x00</x:xmpmeta>") }, FormatError("")},
		{"ICC profile beyond 16 MiB", func(m *Image) { m.Color.ICCProfileName, m.Color.ICCProfile = "a", make([]byte, maxSize+1) }, UnsupportedError("")},
		{"Exif beyond 16 MiB", func(m *Image) { m.Exif = exif(maxSize + 1) }, UnsupportedError("")},
		{"XMP beyond 16 MiB", func(m *Image) { m.XMP = xmp(maxSize + 1) }, UnsupportedError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Image{Pixels: apngtest.Gradient(2, 2)}
			tt.modify(m)
			var buf bytes.Buffer
			err := Encode(&buf, m, nil)
			checkErr(t, "Encode", err, tt.err)
			if buf.Len() != 0 {
				t.Errorf("Encode wrote %d bytes before it returned %v", buf.Len(), err)
			}
		})
	}
	t.Run("16 MiB", func(t *testing.T) {
		m := &Image{Pixels: apngtest.Gradient(2, 2), Color: Color{ICCProfileName: "a", ICCProfile: make([]byte, maxSize)}, Exif: exif(maxSize), XMP: xmp(maxSize)}
		checkRoundTrip(t, m, &Options{CompressionLevel: png.BestSpeed})
	})
}

func TestEncodeErrors(t *testing.T) {
	pix := apngtest.Gradient(5, 3)
	ri := intent(Perceptual)
	pal := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	badIndex := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	badIndex.Pix[3] = 2
	big := make(color.Palette, 257)
	for i := range big {
		big[i] = color.Gray{uint8(i)}
	}
	bt2020 := *bt2020
	tests := []struct {
		name string
		m    *Image
		err  error
	}{
		{"nil", nil, FormatError("")},
		{"nil pixels", &Image{}, FormatError("")},
		{"empty", &Image{Pixels: image.NewRGBA(image.Rect(0, 0, 0, 3))}, FormatError("")},
		{"too wide", &Image{Pixels: boundsOnly{image.Rect(-1, 0, maxUint31, 1)}}, FormatError("")},
		{"too tall", &Image{Pixels: boundsOnly{image.Rect(0, -maxUint31, 1, 1)}}, FormatError("")},
		{"empty palette", &Image{Pixels: image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{})}, FormatError("")},
		{"nil palette", &Image{Pixels: image.NewPaletted(image.Rect(0, 0, 2, 2), nil)}, FormatError("")},
		{"257 colours", &Image{Pixels: image.NewPaletted(image.Rect(0, 0, 2, 2), big)}, FormatError("")},
		{"index beyond palette", &Image{Pixels: badIndex}, FormatError("")},
		{"cICP matrix", &Image{Pixels: pix, Color: Color{CICP: &CICP{9, 16, 1, true}}}, FormatError("")},
		{"mDCV without cICP", &Image{Pixels: pix, Color: Color{MasteringDisplay: mdcv}}, FormatError("")},
		{"mDCV luminance", &Image{Pixels: pix, Color: Color{CICP: &CICP{9, 16, 0, true}, MasteringDisplay: &MasteringDisplay{MaxLuminance: 1 << 31}}}, FormatError("")},
		{"cLLI value", &Image{Pixels: pix, Color: Color{ContentLightLevel: &ContentLightLevel{MaxFALL: 1 << 31}}}, FormatError("")},
		{"iCCP name without profile", &Image{Pixels: pix, Color: Color{ICCProfileName: "a"}}, FormatError("")},
		{"iCCP empty profile", &Image{Pixels: pix, Color: Color{ICCProfileName: "a", ICCProfile: []byte{}}}, FormatError("")},
		{"iCCP empty name", &Image{Pixels: pix, Color: Color{ICCProfile: testICC}}, FormatError("")},
		{"iCCP leading space", &Image{Pixels: pix, Color: Color{ICCProfileName: " a", ICCProfile: testICC}}, FormatError("")},
		{"iCCP trailing space", &Image{Pixels: pix, Color: Color{ICCProfileName: "a ", ICCProfile: testICC}}, FormatError("")},
		{"iCCP consecutive spaces", &Image{Pixels: pix, Color: Color{ICCProfileName: "a  b", ICCProfile: testICC}}, FormatError("")},
		{"iCCP control character", &Image{Pixels: pix, Color: Color{ICCProfileName: "a\nb", ICCProfile: testICC}}, FormatError("")},
		{"iCCP no-break space", &Image{Pixels: pix, Color: Color{ICCProfileName: "a b", ICCProfile: testICC}}, FormatError("")},
		{"iCCP beyond Latin-1", &Image{Pixels: pix, Color: Color{ICCProfileName: "€", ICCProfile: testICC}}, FormatError("")},
		{"iCCP invalid UTF-8", &Image{Pixels: pix, Color: Color{ICCProfileName: "\xe9", ICCProfile: testICC}}, FormatError("")},
		{"iCCP name of 80 characters", &Image{Pixels: pix, Color: Color{ICCProfileName: strings.Repeat("é", 80), ICCProfile: testICC}}, FormatError("")},
		{"iCCP with sRGB", &Image{Pixels: pix, Color: Color{ICCProfileName: "a", ICCProfile: testICC, SRGB: ri}}, FormatError("")},
		{"sRGB intent", &Image{Pixels: pix, Color: Color{SRGB: intent(AbsoluteColorimetric + 1)}}, FormatError("")},
		{"sRGB with another gAMA", &Image{Pixels: pix, Color: Color{SRGB: ri, Gamma: 45454}}, FormatError("")},
		{"sRGB with another cHRM", &Image{Pixels: pix, Color: Color{SRGB: ri, Chromaticities: &bt2020}}, FormatError("")},
		{"gAMA value", &Image{Pixels: pix, Color: Color{Gamma: 1 << 31}}, FormatError("")},
		{"cHRM value", &Image{Pixels: pix, Color: Color{Chromaticities: &Chromaticities{Blue: [2]uint32{0, 1 << 31}}}}, FormatError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := Encode(&buf, tt.m, nil)
			checkErr(t, "Encode", err, tt.err)
			if buf.Len() != 0 {
				t.Errorf("Encode wrote %d bytes before it returned %v", buf.Len(), err)
			}
		})
	}
	// The values next to those rejected are written.
	for _, m := range []*Image{
		{Pixels: pal},
		{Pixels: image.NewPaletted(image.Rect(0, 0, 2, 2), big[:256])},
		{Pixels: pix, Color: Color{ICCProfileName: strings.Repeat("é", 79), ICCProfile: testICC}},
		{Pixels: pix, Color: Color{ICCProfileName: "a b ~ ¡ÿ", ICCProfile: testICC, Gamma: 1, Chromaticities: &bt2020}},
		{Pixels: pix, Color: Color{SRGB: intent(AbsoluteColorimetric), Gamma: 45455, Chromaticities: chrm}},
		{Pixels: pix, Color: Color{CICP: &CICP{9, 16, 0, false}, MasteringDisplay: &MasteringDisplay{MaxLuminance: 1<<31 - 1}, ContentLightLevel: &ContentLightLevel{MaxCLL: 1<<31 - 1}}},
		{Pixels: pix, Color: Color{Gamma: 1<<31 - 1, Chromaticities: &Chromaticities{Blue: [2]uint32{0, 1<<31 - 1}}}},
	} {
		checkRoundTrip(t, m, nil)
	}
}

// boundsOnly is an image of which Encode reads only the bounds.
type boundsOnly struct{ r image.Rectangle }

func (m boundsOnly) Bounds() image.Rectangle { return m.r }
func (boundsOnly) ColorModel() color.Model   { return color.RGBAModel }
func (boundsOnly) At(int, int) color.Color   { panic("At of boundsOnly") }

// errWriter fails after n bytes.
type errWriter struct{ n int }

var errWrite = errors.New("write failed")

func (w *errWriter) Write(p []byte) (int, error) {
	if len(p) > w.n {
		k := w.n
		w.n = 0
		return k, errWrite
	}
	w.n -= len(p)
	return len(p), nil
}

// TestEncodeWriteError checks that an error of the writer, wherever it
// occurs, is returned as is.
func TestEncodeWriteError(t *testing.T) {
	m := &Image{Pixels: apngtest.Gradient(5, 3), Color: Color{CICP: &CICP{9, 16, 0, true}, ContentLightLevel: clli}}
	b := encode(t, m, nil)
	for n := range len(b) {
		if err := Encode(&errWriter{n}, m, nil); err != errWrite {
			t.Fatalf("Encode to a writer failing after %d of %d bytes returned %v", n, len(b), err)
		}
	}
	if err := Encode(&errWriter{len(b)}, m, nil); err != nil {
		t.Errorf("Encode to a writer of %d bytes: %v", len(b), err)
	}
}
