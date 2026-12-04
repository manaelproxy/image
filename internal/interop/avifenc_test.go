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
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/heif"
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

// TestAVIFEncode10BitAvifdec writes the 16-bit version of every corpus
// image, as imagetest.Deep makes it, with avif.Encode at several
// qualities, which codes it at 10 bits, and decodes the files with the
// pinned avifdec. avifdec must write 10-bit planes, and those of the
// colour image and the alpha image, converted by ycbcr.ToImage with the
// colour description of the file, must be exactly the image that
// avif.Decode returns, of the same type: an *image.Gray16 or an
// *image.NRGBA64, since the AV1 specification defines the decoded
// samples bit for bit. At quality 100 the frames are lossless, so the
// planes must be those that ycbcr.ToPlanes converts the image to at 10
// bits.
func TestAVIFEncode10BitAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		src := imagetest.Deep(c.Image)
		for _, q := range []int{1, 50, 75, 100} {
			t.Run(fmt.Sprintf("%s/q%d", c.Name, q), func(t *testing.T) {
				var buf bytes.Buffer
				if err := avif.Encode(&buf, src, &avif.Options{Quality: q}); err != nil {
					t.Fatal(err)
				}
				data := buf.Bytes()
				f, d := readAVIFDescription(t, data)
				if depth := f.Primary.Config.BitDepth(); depth != 10 {
					t.Fatalf("%d-bit colour image, want 10 bits", depth)
				}
				want, err := planesToImage(t, data, d, f)
				if err != nil {
					t.Fatal(err)
				}
				got, err := avif.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if err := sameImage(got, want); err != nil {
					t.Fatalf("avif.Decode against the planes of avifdec: %v", err)
				}
				if q < 100 {
					return
				}
				planes, alpha, err := ycbcr.ToPlanes(src, ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true}, 10)
				if err != nil {
					t.Fatal(err)
				}
				if !samePlanes(avifdecPlanes(t, data), planes) {
					t.Error("avifdec planes differ from those of ycbcr.ToPlanes")
				}
				if (alpha != nil) != (f.Alpha != nil) {
					t.Fatalf("alpha image %t, want %t", f.Alpha != nil, alpha != nil)
				}
				if alpha != nil {
					var a bytes.Buffer
					if err := heif.Write(&a, &heif.File{Primary: *f.Alpha}); err != nil {
						t.Fatal(err)
					}
					if !samePlanes(avifdecPlanes(t, a.Bytes()), alpha) {
						t.Error("avifdec alpha planes differ from those of ycbcr.ToPlanes")
					}
				}
			})
		}
	}
}

// avifEncodeHDRColors are the colour descriptions that TestAVIFEncodeHDR
// writes images in, each with the matrix coefficients and range that
// avif.EncodeHDR codes the samples by: BT.2100 PQ with a mastering
// display and a content light level, BT.2100 HLG, PQ with the BT.709
// primaries, and Display P3 with the sRGB transfer characteristics.
var avifEncodeHDRColors = []struct {
	name  string
	color avif.Color
}{
	{"bt2100-pq-mdcv-clli", avif.Color{
		CICP: avif.CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true},
		MasteringDisplay: &avif.MasteringDisplay{
			Primaries:  [3][2]uint16{{8500, 39850}, {6550, 2300}, {35400, 14600}},
			WhitePoint: [2]uint16{15635, 16450}, MaxLuminance: 10000000, MinLuminance: 50,
		},
		ContentLightLevel: &avif.ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
	}},
	{"bt2100-hlg", avif.Color{CICP: avif.CICP{ColorPrimaries: 9, TransferCharacteristics: 18, MatrixCoefficients: 9, FullRange: true}}},
	{"bt709-pq", avif.Color{CICP: avif.CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}}},
	{"display-p3", avif.Color{CICP: avif.CICP{ColorPrimaries: 12, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true}}},
}

// TestAVIFEncodeHDR writes the 16-bit version of every corpus image, as
// imagetest.Deep makes it, with avif.EncodeHDR in each of
// avifEncodeHDRColors, and decodes the files with the pinned avifdec,
// as checkAVIFDecodeHDR does: avifdec must report the colour description
// and content light level of the file, and avif.DecodeHDR return the
// planes that avifdec writes, converted by ycbcr.ToHDRImage. DecodeHDR
// must return the colour description given, with the mastering display,
// which avifdec does not report. At quality 100 the frames are lossless,
// so avifdec's planes must be those that ycbcr.ToPlanes converts the
// image to at 10 bits by the matrix coefficients of the colour.
func TestAVIFEncodeHDR(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		src := imagetest.Deep(c.Image)
		for _, hc := range avifEncodeHDRColors {
			for _, q := range []int{75, 100} {
				t.Run(fmt.Sprintf("%s/%s/q%d", c.Name, hc.name, q), func(t *testing.T) {
					var buf bytes.Buffer
					if err := avif.EncodeHDR(&buf, &avif.HDRImage{Pixels: src, Color: hc.color}, &avif.Options{Quality: q}); err != nil {
						t.Fatal(err)
					}
					data := buf.Bytes()
					checkAVIFDecodeHDR(t, data)
					got, err := avif.DecodeHDR(bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got.Color, hc.color) {
						t.Errorf("DecodeHDR returned the colour %+v, want %+v", got.Color, hc.color)
					}
					f, d := readAVIFDescription(t, data)
					want, err := planesTo(t, ycbcr.ToHDRImage, data, d, f)
					if err != nil {
						t.Fatal(err)
					}
					if err := sameImage(got.Pixels, want); err != nil {
						t.Errorf("DecodeHDR against the planes of avifdec: %v", err)
					}
					if q < 100 {
						return
					}
					planes, _, err := ycbcr.ToPlanes(src, ycbcr.Format{MatrixCoefficients: uint8(hc.color.CICP.MatrixCoefficients), FullRange: true}, 10)
					if err != nil {
						t.Fatal(err)
					}
					if !samePlanes(avifdecPlanes(t, data), planes) {
						t.Error("avifdec planes differ from those of ycbcr.ToPlanes")
					}
				})
			}
		}
	}
}

// samePlanes reports whether a and b, whose strides may differ, hold the
// same samples of the same bit depth.
func samePlanes(a, b *ycbcr.Planes) bool {
	if a.Width != b.Width || a.Height != b.Height || a.BitDepth != b.BitDepth || a.Monochrome != b.Monochrome {
		return false
	}
	same := func(p, q []uint16, ps, qs, w, h int) bool {
		for y := range h {
			if !slices.Equal(p[y*ps:y*ps+w], q[y*qs:y*qs+w]) {
				return false
			}
		}
		return true
	}
	cw, ch := (a.Width+1)/2, (a.Height+1)/2
	return same(a.Y, b.Y, a.YStride, b.YStride, a.Width, a.Height) &&
		(a.Monochrome || same(a.Cb, b.Cb, a.CStride, b.CStride, cw, ch) && same(a.Cr, b.Cr, a.CStride, b.CStride, cw, ch))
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

// TestAVIFEncodeAllAvifdec writes the canvases of each sequence of the
// corpus with avif.EncodeAll, as they are, as their 16-bit versions,
// which it codes at 10 bits, and as greyscale frames, which it codes as
// monochrome frames, with a loop count of 1, 0 and 3, and a frame of a
// duration of 0 a duration of 1 ms, which EncodeAll rejects, and checks
// the file as checkAVIFSequence does: avif.DecodeAll must return, frame
// by frame, the image that ycbcr.ToImage converts the planes that
// avifdec --index all decodes to, and the durations and loop count that
// avifdec --info reports, which must be those given.
func TestAVIFEncodeAllAvifdec(t *testing.T) {
	variants := []struct {
		name      string
		frame     func(m *image.NRGBA) image.Image
		loopCount int
	}{
		{"8-bit", func(m *image.NRGBA) image.Image { return m }, 1},
		{"10-bit", func(m *image.NRGBA) image.Image { return imagetest.Deep(m) }, 0},
		{"monochrome", func(m *image.NRGBA) image.Image { return toGrayImage(m) }, 3},
	}
	for _, s := range imagetest.Sequences() {
		canvases := s.Canvases()
		for _, v := range variants {
			t.Run(s.Name+"/"+v.name, func(t *testing.T) {
				a := &avif.Animation{LoopCount: v.loopCount}
				for i, c := range canvases {
					d := time.Duration(max(s.Frames[i].DurationMS, 1)) * time.Millisecond
					a.Frames = append(a.Frames, avif.Frame{Image: v.frame(c), Duration: d})
				}
				var buf bytes.Buffer
				if err := avif.EncodeAll(&buf, a, &avif.Options{Quality: 60}); err != nil {
					t.Fatal(err)
				}
				data := buf.Bytes()
				checkAVIFSequence(t, data)
				got, err := avif.DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if got.LoopCount != a.LoopCount {
					t.Errorf("LoopCount %d, want %d", got.LoopCount, a.LoopCount)
				}
				for i, fr := range got.Frames {
					if fr.Duration != a.Frames[i].Duration {
						t.Errorf("frame %d of duration %v, want %v", i, fr.Duration, a.Frames[i].Duration)
					}
				}
			})
		}
	}
}
