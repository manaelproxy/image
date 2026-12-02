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

//go:build interop

package interop

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/hdrpng"
	"manael.org/x/image/internal/apngtest"
	"manael.org/x/image/internal/imagetest"
)

// hdrpngImages returns the corpus images that the HDR PNG tests encode:
// an opaque one and one with alpha, both small.
func hdrpngImages(tb testing.TB) []imagetest.Case {
	tb.Helper()
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		if c.Name == "odd-17x13" || c.Name == "alpha-ramp" {
			cs = append(cs, c)
		}
	}
	if len(cs) != 2 {
		tb.Fatalf("found %d of the corpus images", len(cs))
	}
	return cs
}

// straight64 returns the colour of the pixel at (x, y) of m without
// premultiplication, as PNG stores it.
func straight64(m image.Image, x, y int) color.NRGBA64 {
	switch m := m.(type) {
	case *image.NRGBA:
		c := m.NRGBAAt(x, y)
		return color.NRGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
	case *image.NRGBA64:
		return m.NRGBA64At(x, y)
	}
	return color.NRGBA64Model.Convert(m.At(x, y)).(color.NRGBA64)
}

// rawFrame returns the pixels of m in an FFmpeg rawvideo pixel format.
// The grey formats take the red channel, which is the grey of a grey
// image, and the 8-bit formats the high byte of each 16-bit sample.
func rawFrame(m image.Image, pixFmt string) []byte {
	b := m.Bounds()
	var out []byte
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := straight64(m, x, y)
			var s []uint16
			switch strings.TrimSuffix(pixFmt, "be") {
			case "rgb24", "rgb48":
				s = []uint16{c.R, c.G, c.B}
			case "rgba", "rgba64":
				s = []uint16{c.R, c.G, c.B, c.A}
			case "gray", "gray16":
				s = []uint16{c.R}
			case "ya8", "ya16":
				s = []uint16{c.R, c.A}
			default:
				panic("rawFrame: " + pixFmt)
			}
			for _, v := range s {
				if strings.HasSuffix(pixFmt, "be") {
					out = binary.BigEndian.AppendUint16(out, v)
				} else {
					out = append(out, byte(v>>8))
				}
			}
		}
	}
	return out
}

// hdrColor is a colour description that FFmpeg writes into a PNG file,
// with the colour chunks hdrpng.Decode must read from it and the colour
// space Space must return.
type hdrColor struct {
	name string
	args []string
	cicp *hdrpng.CICP
	srgb bool
	p    hdrpng.Primaries
	t    hdrpng.Transfer
}

var hdrColors = []hdrColor{
	{"bt2100-pq", []string{"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-color_range", "pc"}, &hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 16, FullRange: true}, false, hdrpng.BT2100, hdrpng.TransferPQ},
	{"bt2100-hlg", []string{"-color_primaries", "bt2020", "-color_trc", "arib-std-b67", "-color_range", "pc"}, &hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 18, FullRange: true}, false, hdrpng.BT2100, hdrpng.TransferHLG},
	{"bt709-pq", []string{"-color_primaries", "bt709", "-color_trc", "smpte2084", "-color_range", "pc"}, &hdrpng.CICP{ColorPrimaries: 1, TransferFunction: 16, FullRange: true}, false, hdrpng.BT709, hdrpng.TransferPQ},
	{"display-p3", []string{"-color_primaries", "smpte432", "-color_trc", "iec61966-2-1", "-color_range", "pc"}, &hdrpng.CICP{ColorPrimaries: 12, TransferFunction: 13, FullRange: true}, false, hdrpng.DisplayP3, hdrpng.TransferSRGB},
	{"srgb", []string{"-color_primaries", "bt709", "-color_trc", "iec61966-2-1", "-color_range", "pc"}, nil, true, hdrpng.BT709, hdrpng.TransferSRGB},
	// Narrow range is read, and Space reports it as unsupported.
	{"bt2100-pq-narrow", []string{"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-color_range", "tv"}, &hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 16}, false, 0, 0},
}

// TestHDRPNGFromFFmpeg checks hdrpng.Decode on the PNG files that FFmpeg
// writes from raw frames, in every colour type and bit depth that its png
// encoder writes, with each colour description of hdrColors: the samples
// must be the raw frame's, as FFmpeg also decodes them, and the colour
// chunks must be those FFmpeg was asked to describe.
func TestHDRPNGFromFFmpeg(t *testing.T) {
	for _, c := range hdrpngImages(t) {
		for _, pixFmt := range []string{"rgb24", "rgba", "rgb48be", "rgba64be", "gray", "gray16be", "ya8", "ya16be"} {
			for _, hc := range hdrColors {
				t.Run(c.Name+"/"+pixFmt+"/"+hc.name, func(t *testing.T) {
					dir := t.TempDir()
					raw := rawFrame(c.Image, pixFmt)
					writeFile(t, dir, "in.raw", raw)
					b := c.Image.Bounds()
					args := []string{"-hide_banner", "-loglevel", "error", "-f", "rawvideo", "-pix_fmt", pixFmt, "-s", strconv.Itoa(b.Dx()) + "x" + strconv.Itoa(b.Dy())}
					args = append(args, hc.args...)
					ffmpeg.run(t, dir, append(args, "-i", "in.raw", "-frames:v", "1", "out.png")...)
					ffmpeg.run(t, dir, "-hide_banner", "-loglevel", "error", "-i", "out.png", "-f", "rawvideo", "-pix_fmt", pixFmt, "dec.raw")
					if !bytes.Equal(readFile(t, filepath.Join(dir, "dec.raw")), raw) {
						t.Fatal("FFmpeg does not decode the file it wrote to its raw frame")
					}
					m, err := hdrpng.Decode(bytes.NewReader(readFile(t, filepath.Join(dir, "out.png"))))
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(rawFrame(m.Pixels, pixFmt), raw) {
						t.Errorf("Decode returned a %T whose samples are not the raw frame", m.Pixels)
					}
					if !reflect.DeepEqual(m.Color.CICP, hc.cicp) || (m.Color.SRGB != nil) != hc.srgb {
						t.Errorf("cICP %+v and sRGB %v, want %+v and %v", m.Color.CICP, m.Color.SRGB, hc.cicp, hc.srgb)
					}
					checkSpace(t, m, hc.p, hc.t)
				})
			}
		}
	}
}

// checkSpace checks that m's colour space is p and tf, or unsupported when
// p is 0, and that Linear converts it or returns the same error.
func checkSpace(t *testing.T, m *hdrpng.Image, p hdrpng.Primaries, tf hdrpng.Transfer) {
	t.Helper()
	gp, gt, err := m.Color.Space()
	l, lerr := m.Linear(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
	if p == 0 {
		var ue hdrpng.UnsupportedError
		if !errors.As(err, &ue) || lerr == nil {
			t.Errorf("Space() = %v, %v, %v and Linear %v, want an UnsupportedError", gp, gt, err, lerr)
		}
		return
	}
	if gp != p || gt != tf || err != nil {
		t.Errorf("Space() = %v, %v, %v, want %v and %v", gp, gt, err, p, tf)
	}
	if lerr != nil || l.Rect != m.Pixels.Bounds() || l.Primaries != p {
		t.Errorf("Linear returned %v, %v", l, lerr)
	}
}

// pngWithChunks returns a PNG file of m, 8-bit RGB, with the chunks
// before its image data.
func pngWithChunks(m image.Image, cs ...apngtest.Chunk) []byte {
	f := apngtest.Format{ColorType: 2, Depth: 8}
	b := m.Bounds()
	cs = append([]apngtest.Chunk{apngtest.IHDR(uint32(b.Dx()), uint32(b.Dy()), f)}, cs...)
	return apngtest.File(append(cs, apngtest.IDAT(apngtest.ImageData(m, f)), apngtest.IEND())...)
}

func iccpChunk(name string, profile []byte) apngtest.Chunk {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(profile); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return apngtest.Chunk{Type: "iCCP", Data: append(append([]byte(name), 0, 0), buf.Bytes()...)}
}

// TestHDRPNGPrecedence checks the precedence of the colour chunks,
// Section 4.3, Table 1, against FFmpeg, whose png decoder takes the
// colour space from the same chunk and whose encoder writes that one
// alone, or cICP for what it derives from cHRM and gAMA. The colour space
// that Space returns for each file must be the one it returns for the
// file FFmpeg writes from it.
func TestHDRPNGPrecedence(t *testing.T) {
	m := hdrpngImages(t)[0].Image
	cicp := func(p, tf uint8) apngtest.Chunk { return apngtest.Chunk{Type: "cICP", Data: []byte{p, tf, 0, 1}} }
	srgb := apngtest.Chunk{Type: "sRGB", Data: []byte{0}}
	gama := apngtest.Chunk{Type: "gAMA", Data: apngtest.BE32(45455)}
	chrmSRGB := apngtest.Chunk{Type: "cHRM", Data: apngtest.BE32(31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000)}
	chrm2020 := apngtest.Chunk{Type: "cHRM", Data: apngtest.BE32(31270, 32900, 70800, 29200, 17000, 79700, 13100, 4600)}
	iccp := iccpChunk("profile", []byte("an ICC profile that neither decoder reads"))
	tests := []struct {
		name string
		cs   []apngtest.Chunk
	}{
		{"none", nil},
		{"cICP over all", []apngtest.Chunk{iccp, srgb, gama, chrmSRGB, cicp(9, 16)}},
		{"cICP over sRGB", []apngtest.Chunk{srgb, cicp(12, 13)}},
		{"iCCP over sRGB", []apngtest.Chunk{srgb, gama, chrmSRGB, iccp}},
		{"sRGB over cHRM", []apngtest.Chunk{chrm2020, gama, srgb}},
		{"cHRM and gAMA", []apngtest.Chunk{chrmSRGB, gama}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			in := pngWithChunks(m, tt.cs...)
			writeFile(t, dir, "in.png", in)
			ffmpeg.run(t, dir, "-hide_banner", "-loglevel", "error", "-i", "in.png", "-frames:v", "1", "out.png")
			a, err := hdrpng.Decode(bytes.NewReader(in))
			if err != nil {
				t.Fatal(err)
			}
			b, err := hdrpng.Decode(bytes.NewReader(readFile(t, filepath.Join(dir, "out.png"))))
			if err != nil {
				t.Fatal(err)
			}
			ap, at, aerr := a.Color.Space()
			bp, bt, berr := b.Color.Space()
			if ap != bp || at != bt || reflect.TypeOf(aerr) != reflect.TypeOf(berr) {
				t.Errorf("Space() of the file is %v, %v, %v; of FFmpeg's, with %+v, %v, %v, %v", ap, at, aerr, b.Color, bp, bt, berr)
			}
		})
	}
}

// TestHDRPNGContentLightLevel checks that hdrpng.Decode reads the cLLI
// chunk that FFmpeg writes from the one it reads. FFmpeg holds the light
// levels in whole cd/m², so the test uses whole values.
//
// The mDCV chunk is not checked against FFmpeg: its png encoder in
// release 9.1 writes the chromaticities of the primaries at offsets 2i
// and 2i + 2 rather than 4i and 4i + 2 (png_write_chunk of mDCV in
// libavcodec/pngenc.c), so that the chunk it writes does not hold what it
// read.
func TestHDRPNGContentLightLevel(t *testing.T) {
	dir := t.TempDir()
	in := pngWithChunks(hdrpngImages(t)[0].Image,
		apngtest.Chunk{Type: "cICP", Data: []byte{9, 16, 0, 1}},
		apngtest.Chunk{Type: "cLLI", Data: apngtest.BE32(1000*10000, 400*10000)})
	writeFile(t, dir, "in.png", in)
	ffmpeg.run(t, dir, "-hide_banner", "-loglevel", "error", "-i", "in.png", "-frames:v", "1", "out.png")
	m, err := hdrpng.Decode(bytes.NewReader(readFile(t, filepath.Join(dir, "out.png"))))
	if err != nil {
		t.Fatal(err)
	}
	want := &hdrpng.ContentLightLevel{MaxCLL: 1000 * 10000, MaxFALL: 400 * 10000}
	if !reflect.DeepEqual(m.Color.ContentLightLevel, want) {
		t.Errorf("cLLI %+v, want %+v", m.Color.ContentLightLevel, want)
	}
}

// TestHDRPNGFromAvifdec checks hdrpng.Decode on the 16-bit PNG files that
// avifdec writes from AVIF files that avifenc encodes with each colour
// description: the cICP chunk must hold it, in full range and with the
// matrix coefficients of RGB, and the samples must be the ones that
// FFmpeg decodes from the same file.
func TestHDRPNGFromAvifdec(t *testing.T) {
	tests := []struct {
		cicp string
		want hdrpng.CICP
		p    hdrpng.Primaries
		t    hdrpng.Transfer
	}{
		{"9/16/9", hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 16, FullRange: true}, hdrpng.BT2100, hdrpng.TransferPQ},
		{"9/18/9", hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 18, FullRange: true}, hdrpng.BT2100, hdrpng.TransferHLG},
		{"12/13/1", hdrpng.CICP{ColorPrimaries: 12, TransferFunction: 13, FullRange: true}, hdrpng.DisplayP3, hdrpng.TransferSRGB},
		{"1/13/1", hdrpng.CICP{ColorPrimaries: 1, TransferFunction: 13, FullRange: true}, hdrpng.BT709, hdrpng.TransferSRGB},
	}
	for _, c := range hdrpngImages(t) {
		for _, tt := range tests {
			t.Run(c.Name+"/"+strings.ReplaceAll(tt.cicp, "/", "-"), func(t *testing.T) {
				dir := t.TempDir()
				writeFile(t, dir, "in.avif", avifencEncode(t, c.Image, "-s", "9", "-q", "90", "-d", "10", "--cicp", tt.cicp, "-r", "full", "--ignore-icc"))
				avifdec.run(t, dir, "-d", "16", "in.avif", "out.png")
				m, err := hdrpng.Decode(bytes.NewReader(readFile(t, filepath.Join(dir, "out.png"))))
				if err != nil {
					t.Fatal(err)
				}
				if m.Color.CICP == nil || *m.Color.CICP != tt.want {
					t.Errorf("cICP %+v, want %+v", m.Color.CICP, tt.want)
				}
				// The FFmpeg of the tests has no scale filter, so it
				// decodes to the format of the file: 16-bit RGB, or RGBA
				// for an image with alpha.
				pixFmt := "rgb48be"
				if _, ok := m.Pixels.(*image.NRGBA64); ok {
					pixFmt = "rgba64be"
				}
				ffmpeg.run(t, dir, "-hide_banner", "-loglevel", "error", "-i", "out.png", "-f", "rawvideo", "-pix_fmt", pixFmt, "dec.raw")
				if !bytes.Equal(rawFrame(m.Pixels, pixFmt), readFile(t, filepath.Join(dir, "dec.raw"))) {
					t.Errorf("Decode returned a %T whose samples are not those FFmpeg decodes", m.Pixels)
				}
				checkSpace(t, m, tt.p, tt.t)
			})
		}
	}
}

// TestHDRPNGDecodeMetadata checks that hdrpng.Decode reads, byte for
// byte, the Exif and XMP that independent tools write. avifdec writes,
// with libpng, a 16-bit PNG file from an AVIF file that avifenc made from
// each image with the PQ code points and with the Exif and XMP, which it
// stores in an eXIf and an iTXt chunk as given; Decode must return them,
// the cICP chunk, and the samples that image/png decodes. FFmpeg's png
// encoder writes, from a file of each sample format with a PQ cICP chunk,
// the Exif and the XMP, an eXIf chunk of its own making, which is compared
// with the data of that chunk, and no XMP; Decode must return the rest as
// it returns the file that FFmpeg writes without metadata.
func TestHDRPNGDecodeMetadata(t *testing.T) {
	pq := &hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 16, FullRange: true}
	for _, c := range hdrpngImages(t) {
		t.Run("avifdec/"+c.Name, func(t *testing.T) {
			dir := t.TempDir()
			writeInputPNG(t, dir, "in.png", c.Image)
			writeFile(t, dir, "exif.bin", webpTestExif)
			writeFile(t, dir, "xmp.xml", webpTestXMP)
			avifenc.run(t, dir, "-s", "9", "-d", "10", "--cicp", "9/16/9", "-r", "full", "--ignore-icc", "--exif", "exif.bin", "--xmp", "xmp.xml", "in.png", "out.avif")
			avifdec.run(t, dir, "-d", "16", "out.avif", "out.png")
			data := readFile(t, filepath.Join(dir, "out.png"))
			m, err := hdrpng.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(m.Exif, webpTestExif) || !bytes.Equal(m.XMP, webpTestXMP) {
				t.Errorf("Decode returned Exif %q and XMP %q, want %q and %q", m.Exif, m.XMP, webpTestExif, webpTestXMP)
			}
			if m.Color.CICP == nil || *m.Color.CICP != *pq {
				t.Errorf("cICP %+v, want %+v", m.Color.CICP, pq)
			}
			want, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("image/png: %v", err)
			}
			if !reflect.DeepEqual(m.Pixels, want) {
				t.Errorf("Decode returned a %T other than the %T that image/png decodes", m.Pixels, want)
			}
		})
		b := c.Image.Bounds()
		for name, dst := range map[string]draw.Image{
			"gray": image.NewGray(b), "gray16": image.NewGray16(b),
			"nrgba": image.NewNRGBA(b), "nrgba64": image.NewNRGBA64(b),
		} {
			draw.Draw(dst, b, c.Image, b.Min, draw.Src)
			t.Run("FFmpeg/"+c.Name+"/"+name, func(t *testing.T) {
				reencode := func(m *hdrpng.Image) []byte {
					var buf bytes.Buffer
					if err := hdrpng.Encode(&buf, m, nil); err != nil {
						t.Fatal(err)
					}
					dir := t.TempDir()
					writeFile(t, dir, "in.png", buf.Bytes())
					ffmpeg.run(t, dir, "-nostdin", "-hide_banner", "-loglevel", "error", "-i", "in.png", "-c:v", "png", "-f", "image2", "out.png")
					return readFile(t, filepath.Join(dir, "out.png"))
				}
				data := reencode(&hdrpng.Image{Pixels: dst, Color: hdrpng.Color{CICP: pq}, Exif: webpTestExif, XMP: webpTestXMP})
				exif, ok := pngChunkData(t, data, "eXIf")
				if !ok {
					t.Fatal("FFmpeg wrote no eXIf chunk")
				}
				m, err := hdrpng.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(m.Exif, exif) || m.XMP != nil {
					t.Errorf("Decode returned Exif %q and XMP %q, want %q and none", m.Exif, m.XMP, exif)
				}
				want, err := hdrpng.Decode(bytes.NewReader(reencode(&hdrpng.Image{Pixels: dst, Color: hdrpng.Color{CICP: pq}})))
				if err != nil {
					t.Fatalf("the file without metadata: %v", err)
				}
				m.Exif = nil
				if !reflect.DeepEqual(m, want) {
					t.Error("Decode returned a different image from the file without metadata")
				}
			})
		}
	}
}
