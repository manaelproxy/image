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

package avif

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// fixtures are the files under testdata, which avifenc wrote as
// THIRD_PARTY.md records, with the type and size of the image that
// Decode returns for each and the hash of its pixels, which
// TestAVIFDecodeFixtures in internal/interop checks against avifdec. A
// fixture with no type is one that Decode returns an UnsupportedError
// for.
var fixtures = []struct {
	name          string
	typ           string
	width, height int
	hash          string
}{
	{"opaque-420.avif", "*image.YCbCr", 17, 13, "fe6d37dde07085cd4f5adcd22a96f2dc09247b065b70b482d3c49dfa2d35535e"},
	{"bt709-limited.avif", "*image.NRGBA", 17, 13, "723dc651aed449f385c95fc2f12e7de77c4ca32c58f585c7b28b7fa879c04a50"},
	{"monochrome-limited.avif", "*image.Gray", 17, 13, "d557357d0abab6703c587e7087eb63673cc9ade426ea723ba1f595e1de8ac0d7"},
	{"alpha-420.avif", "*image.NYCbCrA", 128, 96, "e10acde76b0519dbcf027c228c814b49a5077b1103cb16c4356dd199e5f2705a"},
	{"alpha-10bit-premultiplied.avif", "*image.RGBA64", 128, 96, "3a88a85a2deaeb8c0ea86d4dd89184f47d9bf4dd2d70449bc4a7bc9605c4d2b1"},
	{"10bit-monochrome.avif", "*image.Gray16", 17, 13, "c8b5d06c3656b446e742269dcfb3844d8c15b65d4d9bae0d0eb034978976fdce"},
	{"film-grain.avif", "*image.YCbCr", 17, 13, "5e2f755a5d01626992c8e783febc1f200d2a6633dffe595943adb9c7a63dfd96"},
	{"tiles.avif", "*image.YCbCr", 129, 67, "0cf647ab2dc72f90fc81e4ed0505658a6d800aa438cd669f597b59fff4ff6eeb"},
	{"crop-420.avif", "*image.YCbCr", 12, 9, "030643ecf6c18ae611ca070a7647882fac036c4ee67c79a07576cbc7a8a33fa4"},
	{"rotate-mirror-420.avif", "*image.YCbCr", 13, 17, "0b876d6bb1684128e9c0023b52a34edbdd2e204dbd1cbef5d369bdf5fb2f017d"},
	{"alpha-transforms.avif", "*image.NYCbCrA", 80, 100, "6b0dbd5a6630ef7ffd45df508e006b3c44cc238ae811d76ad90c7999aeeccd65"},
	{"pq.avif", "", 0, 0, ""},
	{"metadata.avif", "*image.YCbCr", 17, 13, "fe6d37dde07085cd4f5adcd22a96f2dc09247b065b70b482d3c49dfa2d35535e"},
}

// fixtureMetadata is the metadata that avifenc wrote in the fixtures that
// hold any, as THIRD_PARTY.md records it: the Exif with the "Exif\x00\x00"
// that avifenc keeps before the TIFF header, which DecodeAll leaves out.
var fixtureMetadata = map[string]Animation{
	"metadata.avif": {
		ICCProfile: []byte("an ICC profile, which is not parsed"),
		Exif:       []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00"),
		XMP:        []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`),
	},
}

// pixelHash returns the SHA-256 of the 16-bit RGBA of the pixels of m,
// in rows, each channel big-endian.
func pixelHash(m image.Image) string {
	h := sha256.New()
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := m.At(x, y).RGBA()
			h.Write([]byte{byte(r >> 8), byte(r), byte(g >> 8), byte(g), byte(bl >> 8), byte(bl), byte(a >> 8), byte(a)})
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestDecodeFixtures decodes each file under testdata and checks the
// type, size and pixels of the image, and that DecodeConfig agrees.
func TestDecodeFixtures(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			if fx.typ == "" {
				var ue UnsupportedError
				if _, err := Decode(bytes.NewReader(data)); !errors.As(err, &ue) {
					t.Errorf("Decode: %v, want an UnsupportedError", err)
				}
				if _, err := DecodeConfig(bytes.NewReader(data)); !errors.As(err, &ue) {
					t.Errorf("DecodeConfig: %v, want an UnsupportedError", err)
				}
				return
			}
			m := checkDecode(t, data)
			if got := fmt.Sprintf("%T", m); got != fx.typ {
				t.Errorf("type %s, want %s", got, fx.typ)
			}
			if b := m.Bounds(); b.Dx() != fx.width || b.Dy() != fx.height {
				t.Errorf("size %d × %d, want %d × %d", b.Dx(), b.Dy(), fx.width, fx.height)
			}
			if got := pixelHash(m); got != fx.hash {
				t.Errorf("pixel hash %s, want %s", got, fx.hash)
			}
		})
	}
}
