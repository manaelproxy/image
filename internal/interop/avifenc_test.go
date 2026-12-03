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
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// minAVIFPSNR is the lowest PSNR, over premultiplied RGB, accepted from
// avifdec's decoding of what avif.Encode writes at quality 50 or more.
// It catches gross errors, such as a colour description that avifdec
// reads differently from how the encoder converts, not weak compression:
// the lowest the encoder reaches at quality 50 is about 25 dB, on the
// saturated edges of the illustrations, which 4:2:0 subsampling blurs.
const minAVIFPSNR = 20

// TestAVIFEncodeAvifdec writes every corpus image with avif.Encode at
// several qualities and decodes the files with the pinned avifdec.
// avifdec must read each, and return the image's alpha, rounded to 8
// bits, exactly, as Encode documents; from quality 50 its colour must
// reach minAVIFPSNR against the image. At quality 100 the AV1 frames are
// lossless, so avifdec must return exactly the Y′CbCr planes that
// ycbcr.FromImage converts the image to by the colour description that
// the file carries.
func TestAVIFEncodeAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, q := range []int{1, 50, 75, 100} {
			t.Run(fmt.Sprintf("%s/q%d", c.Name, q), func(t *testing.T) {
				var buf bytes.Buffer
				if err := avif.Encode(&buf, c.Image, &avif.Options{Quality: q}); err != nil {
					t.Fatal(err)
				}
				data := buf.Bytes()
				got := avifdecDecode(t, data)
				b := c.Image.Bounds()
				if got.Bounds().Size() != b.Size() {
					t.Fatalf("avifdec returned %v, want the size of %v", got.Bounds(), b)
				}
				for y := range b.Dy() {
					for x := range b.Dx() {
						_, _, _, a := c.Image.At(b.Min.X+x, b.Min.Y+y).RGBA()
						want := uint8((a*0xff + 0x7fff) / 0xffff)
						if g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA).A; g != want {
							t.Fatalf("alpha at (%d, %d) = %d, want %d", x, y, g, want)
						}
					}
				}
				if q >= 50 {
					psnr, err := imagetest.PSNR(c.Image, got)
					if err != nil {
						t.Fatal(err)
					}
					if psnr < minAVIFPSNR {
						t.Errorf("PSNR %.2f dB, want at least %d dB", psnr, minAVIFPSNR)
					}
				}
				if q == 100 {
					planes, _, err := ycbcr.FromImage(c.Image, ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true})
					if err != nil {
						t.Fatal(err)
					}
					decoded := avifdecDecodeY4M(t, data)
					if _, gray := planes.(*image.Gray); gray != isGray(decoded) {
						t.Fatalf("avifdec planes %T, want those of %T", decoded, planes)
					}
					if d := planeDistance(planes, decoded); d != 0 {
						t.Errorf("avifdec planes: %d from FromImage's, want 0", d)
					}
				}
			})
		}
	}
}

// TestAVIFEncodeMetadata writes an opaque corpus image and one with
// alpha with avif.Encode, with each set of metadata of
// webpMetadataCases. avifdec must report the colour description of the
// file, unspecified colour primaries and transfer characteristics with an
// ICC profile and sRGB without one, and read the ICC profile, Exif and
// XMP byte for byte, as it writes them into the APP segments of a JPEG
// file; libpng checks the header of an ICC profile, which the test
// profile does not have, so the profile is not read from a PNG file. The
// PNG file that avifdec decodes without the profile must be the one it
// decodes from the file written without metadata, since the metadata
// changes only what the colour description declares.
func TestAVIFEncodeMetadata(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Name != "odd-17x13" && c.Name != "alpha-ramp" {
			continue
		}
		var buf bytes.Buffer
		if err := avif.Encode(&buf, c.Image, &avif.Options{Quality: 60}); err != nil {
			t.Fatal(err)
		}
		want := avifdecDecode(t, buf.Bytes())
		for _, mc := range webpMetadataCases {
			t.Run(c.Name+"/"+mc.name, func(t *testing.T) {
				var buf bytes.Buffer
				o := &avif.Options{Quality: 60, ICCProfile: mc.icc, Exif: mc.exif, XMP: mc.xmp}
				if err := avif.Encode(&buf, c.Image, o); err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				writeFile(t, dir, "in.avif", buf.Bytes())
				info := string(avifdec.run(t, dir, "--info", "in.avif"))
				primaries, transfer := "1", "13"
				if mc.icc != nil {
					primaries, transfer = "2", "2"
				}
				for _, line := range []string{
					"Color Primaries: " + primaries, "Transfer Char. : " + transfer, "Matrix Coeffs. : 6", "Range          : Full",
				} {
					if !strings.Contains(info, line) {
						t.Errorf("avifdec --info does not report %q:\n%s", line, info)
					}
				}
				avifdec.run(t, dir, "in.avif", "out.jpg")
				icc, exif, xmp := jpegMetadata(t, readFile(t, filepath.Join(dir, "out.jpg")))
				if !bytes.Equal(icc, mc.icc) || !bytes.Equal(exif, mc.exif) || !bytes.Equal(xmp, mc.xmp) {
					t.Errorf("avifdec read the ICC profile %q, Exif %q and XMP %q, want %q, %q and %q", icc, exif, xmp, mc.icc, mc.exif, mc.xmp)
				}
				avifdec.run(t, dir, "-d", "8", "--ignore-icc", "in.avif", "out.png")
				got := readPNG(t, filepath.Join(dir, "out.png"))
				if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("avifdec decoded the file otherwise than the one without metadata: %v %v", d, err)
				}
			})
		}
	}
}

// jpegMetadata returns the ICC profile, Exif and XMP of the JPEG image of
// file, each nil if it holds none: the ICC profile from the APP2 segments
// of the ICC_PROFILE identifier, joined in the order of their sequence
// numbers, the Exif from the first APP1 segment of the Exif identifier,
// after it, and the XMP as jpegXMP returns it. It reads the marker
// segments before the first scan, as avifdec writes them, without fill
// bytes.
func jpegMetadata(tb testing.TB, file []byte) (icc, exif, xmp []byte) {
	tb.Helper()
	const iccID, exifID = "ICC_PROFILE\x00", "Exif\x00\x00"
	var chunks [][]byte
	for i := 2; i+4 <= len(file) && file[i] == 0xff && file[i+1] != 0xda; {
		n := int(file[i+2])<<8 | int(file[i+3])
		if n < 2 || i+2+n > len(file) {
			tb.Fatalf("JPEG marker segment of length %d at %d", n, i)
		}
		payload := file[i+4 : i+2+n]
		switch {
		case file[i+1] == 0xe2 && bytes.HasPrefix(payload, []byte(iccID)) && len(payload) >= len(iccID)+2:
			seq, count := int(payload[len(iccID)]), int(payload[len(iccID)+1])
			if chunks == nil {
				chunks = make([][]byte, count)
			}
			if seq < 1 || seq > len(chunks) || count != len(chunks) || chunks[seq-1] != nil {
				tb.Fatalf("ICC_PROFILE segment %d of %d", seq, count)
			}
			chunks[seq-1] = payload[len(iccID)+2:]
		case file[i+1] == 0xe1 && bytes.HasPrefix(payload, []byte(exifID)) && exif == nil:
			exif = payload[len(exifID):]
		}
		i += 2 + n
	}
	for _, c := range chunks {
		if c == nil {
			tb.Fatal("ICC_PROFILE segment missing")
		}
		icc = append(icc, c...)
	}
	return icc, exif, jpegXMP(tb, file)
}

func isGray(m image.Image) bool {
	_, ok := m.(*image.Gray)
	return ok
}
