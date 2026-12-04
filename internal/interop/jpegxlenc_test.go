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
	"image"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxlcontainer"
	"manael.org/x/image/jpegxl"
)

// TestJPEGXLEncodeDjxl encodes every corpus image, and 16-bit copies of
// those of at most 128 × 128 pixels, with jpegxl.Encode losslessly and
// at the default quality. jxlinfo must read each file as the Go packages
// read it; djxl must decode the samples that jxl.EncodeImage documents
// from a lossless file, and from both the image that jpegxl.Decode
// returns, within the tolerance of the decoder for a lossy one.
func TestJPEGXLEncodeDjxl(t *testing.T) {
	for _, c := range append(imagetest.Corpus(), jxlDeepImages()...) {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			for _, o := range []*jpegxl.Options{{Lossless: true}, nil} {
				var buf bytes.Buffer
				if err := jpegxl.Encode(&buf, c.Image, o); err != nil {
					t.Fatalf("Encode: %v", err)
				}
				if o != nil {
					want, bits, _ := jxlImageWant(c.Image)
					b := c.Image.Bounds()
					checkJXLEncoded(t, buf.Bytes(), want, b.Dx(), b.Dy(), bits)
					continue
				}
				p, _, err := checkJXLInfo(t, buf.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				checkJPEGXLDecode(t, buf.Bytes(), p.headers, jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample))
			}
		})
	}
}

// TestJPEGXLEncodeMetadata encodes a colour image and a greyscale one
// losslessly with the ICC profiles that djxl writes for Display P3 and
// for greyscale sRGB, Exif and XMP. jxlinfo must list the boxes as the
// Go packages read them, djxl must read the profile given and decode the
// samples encoded, and jpegxl.DecodeAll must return the metadata given.
func TestJPEGXLEncodeMetadata(t *testing.T) {
	profiles := jpegxlProfiles(t)
	exif := []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)
	for name, m := range map[string]image.Image{
		"display-p3": imagetest.Corpus()[1].Image, // photo-rgba
		"gray":       imagetest.Corpus()[3].Image, // photo-gray
	} {
		t.Run(name, func(t *testing.T) {
			o := &jpegxl.Options{Lossless: true, ICCProfile: profiles[name], Exif: exif, XMP: xmp}
			var buf bytes.Buffer
			if err := jpegxl.Encode(&buf, m, o); err != nil {
				t.Fatal(err)
			}
			want, bits, _ := jxlImageWant(m)
			b := m.Bounds()
			// checkJXLEncoded checks with checkJXLInfo that djxl reads the
			// profile embedded in the codestream.
			checkJXLEncoded(t, buf.Bytes(), want, b.Dx(), b.Dy(), bits)
			p, err := parseJXL(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if p.kind != jxlcontainer.Boxed || len(p.boxes) != 2 || p.boxes[0].Type != jxlcontainer.TypeExif || p.boxes[1].Type != jxlcontainer.TypeXML {
				t.Errorf("file of kind %v with boxes %v", p.kind, p.boxes)
			}
			a, err := jpegxl.DecodeAll(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a.ICCProfile, o.ICCProfile) || !bytes.Equal(a.Exif, exif) || !bytes.Equal(a.XMP, xmp) {
				t.Errorf("DecodeAll returned ICC of %d bytes, Exif %q and XMP %q", len(a.ICCProfile), a.Exif, a.XMP)
			}
		})
	}
}
