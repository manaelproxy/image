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
	"reflect"
	"testing"
	"time"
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
	{"hlg.avif", "", 0, 0, ""},
	{"pq-alpha-clli.avif", "", 0, 0, ""},
	{"p3-10bit-limited.avif", "*image.NRGBA64", 17, 13, "01a9ee3769329e71696b7b67eb336f780ee58c3b98533a77cb671f58cfc99eb1"},
	{"grid-420.avif", "*image.YCbCr", 256, 192, "f2e48be4aba43a60ec33fb9f561fcfdeb1fe9681a7baee2b2f477e84b6f2f6e5"},
	{"grid-10bit.avif", "*image.NRGBA64", 256, 192, "5a5f76936a7c716402a87024147dba32c286d2d256fd60f31466aa829e385dec"},
	{"grid-alpha.avif", "*image.NYCbCrA", 128, 96, "5644d250e8cea005f449c081ff0414a4f1a8f17452b4a3103060e3d2974fbebc"},
	{"grid-monochrome-odd.avif", "*image.Gray", 387, 67, "05d5b5c6c005d8707af6a67b65f90fe6d95b9ca00e3ec9c0eb5c51f76e693944"},
	{"grid-transforms.avif", "*image.NYCbCrA", 80, 100, "77f8a61250866d81de7f32a9e276fd93d00f22fe80f8fbe81cf8fc93432a3ab0"},
	{"444.avif", "*image.YCbCr", 17, 13, "eba82afe9fec92db4d0a59ba38a3a06997b87a4d58ceaeddef01a914d943bef3"},
	{"alpha-422.avif", "*image.NYCbCrA", 128, 96, "972a25dd7c95568d8f1c183f89fab090bf795b9e3d4104bd467d99857f35a133"},
	{"lossless-444.avif", "*image.NRGBA", 17, 13, "151729b027abd7a76d4b92e3ba9358b41d2332270e06eac1b9e1c3b7ff3356d2"},
	{"alpha-12bit-444.avif", "*image.NRGBA64", 128, 96, "d8297399fc9936f431e8a75dc4beaa6c285d140c130a0610a02147aa87068d16"},
	{"12bit-monochrome.avif", "*image.Gray16", 17, 13, "9608713de174fb42b37520903145c9a908516104b3749c0e5d0992e21d83ebdd"},
	{"film-grain-12bit-422.avif", "*image.NRGBA64", 17, 13, "865f661e39435e234de4d39c19ebce2218cb1a8db881cbad096808e86ab863eb"},
	{"rotate-422.avif", "*image.NYCbCrA", 96, 128, "15c10ea124738af7d43e39a1cae819e4650d7da647c6910ffd8a54d21194862c"},
	{"grid-12bit-444.avif", "*image.NRGBA64", 256, 192, "556b32b7d31051e4677f9a4fc16cfc4c19833a96d4168f685f80a861ef1eb7cc"},
	{"gainmap-420.avif", "*image.YCbCr", 256, 64, "0712b84cd9336ae7e483cbf6948dc10c27a419075d00560e6b6336780ddf97cc"},
	{"gainmap-444.avif", "*image.YCbCr", 256, 64, "0712b84cd9336ae7e483cbf6948dc10c27a419075d00560e6b6336780ddf97cc"},
	{"gainmap-400-downscaled.avif", "*image.YCbCr", 256, 64, "0712b84cd9336ae7e483cbf6948dc10c27a419075d00560e6b6336780ddf97cc"},
	{"gainmap-bt2100-10bit.avif", "*image.YCbCr", 256, 64, "0712b84cd9336ae7e483cbf6948dc10c27a419075d00560e6b6336780ddf97cc"},
	{"gainmap-grid.avif", "*image.YCbCr", 256, 64, "e92c4d0c83f170b1ab975e5bcd73e0bb57225046851237c9ac39ab6f7e47d33d"},
	{"gainmap-no-headroom.avif", "*image.YCbCr", 17, 13, "1cf038bfcdce32f2a75ebb9516fe74fc9632a8c568bc5f8050fb04fdfdde67b6"},
	{"gainmap-ultrahdr.avif", "*image.YCbCr", 17, 13, "772b2aaf99b86787a281e30feaa892c0512b9bfbe4f4eec637a050c41fbc281b"},
}

// gainMapFixtures are the fixtures with a gain map, which avifgainmaputil
// wrote as THIRD_PARTY.md records, with the type, size and pixel hash of
// the gain map that DecodeGainMap returns for each, its metadata, and
// the colour description of the alternate rendition, or, for a gain map
// that it does not apply, the FormatError it returns in GainMapError.
// The base image of each is that of fixtures. TestAVIFDecodeFixtures in
// internal/interop checks the gain map against avifgainmaputil
// extractgainmap, the metadata against printmetadata, and HDR against
// tonemap.
var gainMapFixtures = []struct {
	name          string
	typ           string
	width, height int
	hash          string
	md            GainMapMetadata
	alt           CICP
}{
	{"gainmap-420.avif", "*image.YCbCr", 256, 64, "976eb8c06281cd820395e23e8414cc6cfbe22a064f104d063c51d6ecc1af278f", GainMapMetadata{
		GainMapMin: [3]float64{-0.022234108299016953, 0.004486145451664925, -0.0692099779844284},
		GainMapMax: [3]float64{1.6241627931594849, 3.518853187561035, 3.7098522186279297},
		Gamma:      [3]float64{1, 1, 1}, OffsetSDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64}, OffsetHDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
		HDRCapacityMin: 0, HDRCapacityMax: 3.62973952293396, UseBaseColorSpace: true,
	}, CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	{"gainmap-444.avif", "*image.YCbCr", 256, 64, "6e50a0c4eb686e7d35ebdf2db767c5b41e4534a49509e9fbd93a32f6577544b0", GainMapMetadata{
		GainMapMin: [3]float64{-0.022234108299016953, 0.004486145451664925, -0.0692099779844284},
		GainMapMax: [3]float64{1.6241627931594849, 3.518853187561035, 3.7098522186279297},
		Gamma:      [3]float64{1, 1, 1}, OffsetSDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64}, OffsetHDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
		HDRCapacityMin: 0, HDRCapacityMax: 3.62973952293396, UseBaseColorSpace: true,
	}, CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	{"gainmap-400-downscaled.avif", "*image.Gray", 64, 16, "8952af2eeb437b34e53f1416223b81d16d96ecdef43c9b30063d96214f1577ad", GainMapMetadata{
		GainMapMin: [3]float64{0.777933657169342, 0.777933657169342, 0.777933657169342},
		GainMapMax: [3]float64{3.53554105758667, 3.53554105758667, 3.53554105758667},
		Gamma:      [3]float64{1, 1, 1}, OffsetSDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64}, OffsetHDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
		HDRCapacityMin: 0, HDRCapacityMax: 3.2637360095977783, UseBaseColorSpace: true,
	}, CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	{"gainmap-bt2100-10bit.avif", "*image.Gray16", 256, 64, "7f12e2363089f80f69133faaf40bef37920d7e4f497066bd71517be646e66b29", GainMapMetadata{
		GainMapMin: [3]float64{0.8350827693939209, 0.8350827693939209, 0.8350827693939209},
		GainMapMax: [3]float64{3.4963183403015137, 3.4963183403015137, 3.4963183403015137},
		Gamma:      [3]float64{1, 1, 1}, OffsetSDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64}, OffsetHDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
		HDRCapacityMin: 0, HDRCapacityMax: 3.196112871170044, UseBaseColorSpace: false,
	}, CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	{"gainmap-grid.avif", "*image.YCbCr", 256, 64, "216dfe34fee45a10f60d217cc04a8fd53346fead7e51c1a4d7ea018b4d49e7b5", GainMapMetadata{
		GainMapMin: [3]float64{-0.022234108299016953, 0.004486145451664925, -0.0692099779844284},
		GainMapMax: [3]float64{1.6241627931594849, 3.518853187561035, 3.7098522186279297},
		Gamma:      [3]float64{1, 1, 1}, OffsetSDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64}, OffsetHDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
		HDRCapacityMin: 0, HDRCapacityMax: 3.62973952293396, UseBaseColorSpace: true,
	}, CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	// avifgainmaputil writes both headrooms as 0 for an HDR rendition
	// nowhere brighter than SDR white.
	{"gainmap-no-headroom.avif", "", 0, 0, "", GainMapMetadata{}, CICP{}},
	{"gainmap-ultrahdr.avif", "*image.Gray", 5, 4, "b8c50f97b4d30900d1f40f3c92d2954ce58483778ecda5f92d26e3e8e16085a8", GainMapMetadata{
		GainMapMin: [3]float64{-0.5, -0.5, -0.5}, GainMapMax: [3]float64{2.5, 2.5, 2.5},
		Gamma: [3]float64{2, 2, 2}, OffsetSDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64}, OffsetHDR: [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
		// libavif stores the HDRCapacityMin of 0.25 of the hdrgm XMP
		// metadata as 16777213/67108864.
		HDRCapacityMin: 16777213.0 / 67108864, HDRCapacityMax: 2.5, UseBaseColorSpace: true,
	}, CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 2, FullRange: true}},
}

// hdrFixtures are the fixtures that test DecodeHDR, which avifenc wrote
// as THIRD_PARTY.md records, with the type, size and pixel hash of the
// Pixels that DecodeHDR returns for each, its colour description, and
// the primaries and transfer function that Color.Space returns, 0 for an
// UnsupportedError. TestAVIFDecodeFixtures in internal/interop checks
// the pixels and the colour description against avifdec. DecodeHDR
// returns the image that Decode returns for every other fixture, with
// the colour description that the file codes.
var hdrFixtures = []struct {
	name          string
	typ           string
	width, height int
	hash          string
	color         Color
	primaries     Primaries
	transfer      Transfer
}{
	{"pq.avif", "*image.NRGBA64", 17, 13, "878760f2b2ecbfc8237227df271eeebb2ade66cafe563ff844703b0b1b14c87c",
		Color{CICP: CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}}, BT2100, TransferPQ},
	// avifenc writes the same samples for HLG as for PQ, from the same
	// PNG, whose values it takes as the signal of either.
	{"hlg.avif", "*image.NRGBA64", 17, 13, "878760f2b2ecbfc8237227df271eeebb2ade66cafe563ff844703b0b1b14c87c",
		Color{CICP: CICP{ColorPrimaries: 9, TransferCharacteristics: 18, MatrixCoefficients: 9, FullRange: true}}, BT2100, TransferHLG},
	{"pq-alpha-clli.avif", "*image.NRGBA64", 128, 96, "604d2a523a3fda1b4fb7e01e248f8e0dd2d6fbf80f2cd78b502d38dbe6f6daa4",
		Color{
			CICP:              CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true},
			ContentLightLevel: &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
		}, BT2100, TransferPQ},
	{"p3-10bit-limited.avif", "*image.NRGBA64", 17, 13, "01a9ee3769329e71696b7b67eb336f780ee58c3b98533a77cb671f58cfc99eb1",
		Color{CICP: CICP{ColorPrimaries: 12, TransferCharacteristics: 13, MatrixCoefficients: 1}}, DisplayP3, TransferSRGB},
	{"opaque-420.avif", "*image.YCbCr", 17, 13, "fe6d37dde07085cd4f5adcd22a96f2dc09247b065b70b482d3c49dfa2d35535e",
		Color{CICP: CICP{ColorPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true}}, BT709, TransferSRGB},
	{"bt709-limited.avif", "*image.NRGBA", 17, 13, "723dc651aed449f385c95fc2f12e7de77c4ca32c58f585c7b28b7fa879c04a50",
		Color{CICP: CICP{ColorPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 1}}, BT709, TransferSRGB},
	// avifenc writes unspecified primaries and transfer characteristics
	// with an ICC profile, and Space returns an UnsupportedError for the
	// profile.
	{"metadata.avif", "*image.YCbCr", 17, 13, "fe6d37dde07085cd4f5adcd22a96f2dc09247b065b70b482d3c49dfa2d35535e",
		Color{CICP: CICP{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 6, FullRange: true}, ICCProfile: testMetadata.ICCProfile}, 0, 0},
}

// fixtureMetadata is the metadata that avifenc wrote in the fixtures that
// hold any, as THIRD_PARTY.md records it: the Exif with the "Exif\x00\x00"
// that avifenc keeps before the TIFF header, which DecodeAll leaves out.
var fixtureMetadata = map[string]Animation{
	"metadata.avif": testMetadata,
	// The ICC profile of a sequence is that of the sample entry of its
	// colour track, and the Exif and XMP those of its primary item.
	"sequence-monochrome.avif": testMetadata,
	// avifgainmaputil convert copies the XMP of the primary image of the
	// Ultra HDR file, which ultrahdr.EncodeAll wrote.
	"gainmap-ultrahdr.avif": {XMP: []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" xmlns:Container="http://ns.google.com/photos/1.0/container/" xmlns:Item="http://ns.google.com/photos/1.0/container/item/" hdrgm:Version="1.0">
   <Container:Directory>
    <rdf:Seq>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="Primary" Item:Mime="image/jpeg"/>
     </rdf:li>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="GainMap" Item:Mime="image/jpeg" Item:Length="1012"/>
     </rdf:li>
    </rdf:Seq>
   </Container:Directory>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`)},
}

// testMetadata is the metadata of metadata.avif and
// sequence-monochrome.avif.
var testMetadata = Animation{
	ICCProfile: []byte("an ICC profile, which is not parsed"),
	Exif:       []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00"),
	XMP:        []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`),
}

// sequenceFixtures are the image sequences under testdata, which avifenc
// wrote as THIRD_PARTY.md records, with the type and size of the frames
// that DecodeAll returns for each, its loop count, and the duration and
// the hash of the pixels of each frame, which TestAVIFDecodeFixtures in
// internal/interop checks against avifdec.
var sequenceFixtures = []struct {
	name          string
	typ           string
	width, height int
	loopCount     int
	durations     []time.Duration
	hashes        []string
}{
	{"sequence-alpha.avif", "*image.NYCbCrA", 96, 64, 3,
		[]time.Duration{time.Millisecond, 60 * time.Millisecond, time.Millisecond, 40 * time.Millisecond},
		[]string{
			"d6c65d9d0abf02991713991c3942b89b60494e518fa68bcb854255f36651bb92",
			"08e4cf45bfe83eab6ce4bfa72de1f3705693db27e573ae40ab93636ac04b4ab8",
			"18849e6975c6a4775074cc945a8b15afeebfcea44e243084c43d19ff593f509a",
			"73c4783388c74703fafabdce799fecb1392745f30bb6569757c0d15691aadaad",
		}},
	{"sequence-10bit-premultiplied.avif", "*image.RGBA64", 128, 96, 0,
		[]time.Duration{40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond},
		[]string{
			"f6515bc02f5de60a7010ed2f015c61a05b984f672113f9176cf1944ba15f0534",
			"5283d7b53a53229a8dc1e917963f1a551eba8f9ecaec5d93a2b477c2323b62e0",
			"c4a1a578464e14b648d49657f071af82ab5c190f589593559772060ccf306f21",
			"c399c89e499cf8f272e2c5e0851ebe738cfbaaf9833391865a4dff3a26a3e298",
		}},
	{"sequence-monochrome.avif", "*image.NRGBA", 80, 60, 1,
		[]time.Duration{33333333, 33333333, 33333333},
		[]string{
			"43fa7223d6484b77911653fc9d4e19643546ec1207a908be2c36990607d8a77c",
			"bb9e489fcd523c260a5a86ccd3ccd00386df41d986821f68635d95beaa0aa25c",
			"9c84b5b564f93aed0f4aed96da89874f0f188e431435d3731baf1bde5e23b9f3",
		}},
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
			var ratio image.YCbCrSubsampleRatio
			switch m := m.(type) {
			case *image.YCbCr:
				ratio = m.SubsampleRatio
			case *image.NYCbCrA:
				ratio = m.SubsampleRatio
			default:
				return
			}
			want, ok := fixtureRatios[fx.name]
			if !ok {
				want = image.YCbCrSubsampleRatio420
			}
			if ratio != want {
				t.Errorf("subsample ratio %v, want %v", ratio, want)
			}
		})
	}
}

// TestDecodeFixturesCorrupted checks that Decode, on each file under
// testdata cut short at every sixteenth of its length or with a byte
// inverted there, which in most of them falls in the AV1 data, returns
// an image or one of the errors that it documents, without a panic. It
// complements FuzzDecode, which the fixtures seed, with corruptions that
// every run of the tests checks, in the 4:2:2, 4:4:4 and 12-bit files of
// the High and Professional profiles as in the others.
func TestDecodeFixturesCorrupted(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			for i := range 16 {
				at := len(data) * i / 16
				_, err := Decode(bytes.NewReader(data[:at]))
				if err == nil {
					t.Errorf("Decode of the first %d bytes: no error", at)
				}
				checkDecodeError(t, fmt.Sprintf("Decode of the first %d bytes", at), err)
				corrupted := bytes.Clone(data)
				corrupted[at] ^= 0xff
				_, err = Decode(bytes.NewReader(corrupted))
				checkDecodeError(t, fmt.Sprintf("Decode with byte %d inverted", at), err)
			}
		})
	}
}

// fixtureRatios are the subsampling ratios of the fixtures that Decode
// returns as an *image.YCbCr or *image.NYCbCrA but for 4:2:0. The 4:2:2
// chroma of rotate-422.avif, rotated by 90 degrees, is subsampled
// vertically.
var fixtureRatios = map[string]image.YCbCrSubsampleRatio{
	"444.avif":        image.YCbCrSubsampleRatio444,
	"alpha-422.avif":  image.YCbCrSubsampleRatio422,
	"rotate-422.avif": image.YCbCrSubsampleRatio440,
}

// TestDecodeGainMapFixtures decodes each file of gainMapFixtures with
// DecodeGainMap and checks that the base image is the image of Decode,
// with the colour description of DecodeHDR and the Exif and XMP of
// DecodeAll, and the type, size and pixels of the gain map, its metadata
// and the colour description of the alternate rendition, or the
// FormatError of a gain map that it does not apply.
func TestDecodeGainMapFixtures(t *testing.T) {
	for _, fx := range gainMapFixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			g, err := DecodeGainMap(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeGainMap: %v", err)
			}
			if err := sameImage(g.Base, checkDecode(t, data)); err != nil {
				t.Errorf("base image: %v", err)
			}
			hdr, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(g.Color, hdr.Color) || !bytes.Equal(g.Exif, hdr.Exif) || !bytes.Equal(g.XMP, hdr.XMP) {
				t.Errorf("Color %s, Exif %q and XMP %q; want those of DecodeHDR, %s, %q and %q",
					describeColor(g.Color), g.Exif, g.XMP, describeColor(hdr.Color), hdr.Exif, hdr.XMP)
			}
			if fx.typ == "" {
				var fe FormatError
				if !errors.As(g.GainMapError, &fe) || g.GainMap != nil || g.Metadata != nil {
					t.Errorf("gain map %T, metadata %v and GainMapError %v; want a FormatError alone", g.GainMap, g.Metadata, g.GainMapError)
				}
				return
			}
			if g.GainMapError != nil {
				t.Fatalf("GainMapError: %v", g.GainMapError)
			}
			if got := fmt.Sprintf("%T", g.GainMap); got != fx.typ {
				t.Errorf("gain map type %s, want %s", got, fx.typ)
			}
			if b := g.GainMap.Bounds(); b != image.Rect(0, 0, fx.width, fx.height) {
				t.Errorf("gain map bounds %v, want %d × %d at the origin", b, fx.width, fx.height)
			}
			if got := pixelHash(g.GainMap); got != fx.hash {
				t.Errorf("gain map pixel hash %s, want %s", got, fx.hash)
			}
			if *g.Metadata != fx.md {
				t.Errorf("Metadata %+v, want %+v", *g.Metadata, fx.md)
			}
			if want := (Color{CICP: fx.alt}); !reflect.DeepEqual(g.Alternate, want) {
				t.Errorf("Alternate %s, want %s", describeColor(g.Alternate), describeColor(want))
			}
		})
	}
}

// TestDecodeHDRFixtures decodes each file of hdrFixtures with DecodeHDR
// and checks the type, size and pixels of the image, its colour
// description, the colour space that Color.Space returns for it, and
// that DecodeHDRConfig agrees, and that DecodeHDR returns the image that
// Decode returns for every fixture that Decode reads, and the Exif and
// XMP that DecodeAll returns.
func TestDecodeHDRFixtures(t *testing.T) {
	for _, fx := range hdrFixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			m, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeHDR: %v", err)
			}
			if got := fmt.Sprintf("%T", m.Pixels); got != fx.typ {
				t.Errorf("type %s, want %s", got, fx.typ)
			}
			if b := m.Pixels.Bounds(); b != image.Rect(0, 0, fx.width, fx.height) {
				t.Errorf("bounds %v, want %d × %d at the origin", b, fx.width, fx.height)
			}
			if got := pixelHash(m.Pixels); got != fx.hash {
				t.Errorf("pixel hash %s, want %s", got, fx.hash)
			}
			if !reflect.DeepEqual(m.Color, fx.color) {
				t.Errorf("Color %s, want %s", describeColor(m.Color), describeColor(fx.color))
			}
			c, err := DecodeHDRConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeHDRConfig: %v", err)
			}
			if c.Config != (image.Config{ColorModel: m.Pixels.ColorModel(), Width: fx.width, Height: fx.height}) ||
				c.FrameWidth != fx.width || c.FrameHeight != fx.height || !reflect.DeepEqual(c.Color, fx.color) {
				t.Errorf("DecodeHDRConfig returned %+v, frame %d × %d and %s", c.Config, c.FrameWidth, c.FrameHeight, describeColor(c.Color))
			}
			p, tf, err := m.Color.Space()
			if fx.primaries == 0 {
				var ue UnsupportedError
				if !errors.As(err, &ue) {
					t.Errorf("Space: %v, %v, %v; want an UnsupportedError", p, tf, err)
				}
				return
			}
			if err != nil || p != fx.primaries || tf != fx.transfer {
				t.Errorf("Space: %v, %v, %v; want %v, %v", p, tf, err, fx.primaries, fx.transfer)
			}
		})
	}
	for _, fx := range fixtures {
		if fx.typ == "" {
			continue
		}
		t.Run(fx.name+" as Decode", func(t *testing.T) {
			data := readFixture(t, fx.name)
			m, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeHDR: %v", err)
			}
			if got := fmt.Sprintf("%T", m.Pixels); got != fx.typ || pixelHash(m.Pixels) != fx.hash {
				t.Errorf("DecodeHDR returned a %s that is not the %s of Decode", got, fx.typ)
			}
			want := fixtureMetadata[fx.name]
			if !bytes.Equal(m.Color.ICCProfile, want.ICCProfile) || !bytes.Equal(m.Exif, want.Exif) || !bytes.Equal(m.XMP, want.XMP) {
				t.Errorf("DecodeHDR returned the ICC profile %q, Exif %q and XMP %q, want %q, %q and %q",
					m.Color.ICCProfile, m.Exif, m.XMP, want.ICCProfile, want.Exif, want.XMP)
			}
		})
	}
}

// describeColor returns c with the values of its pointers, for an error
// message.
func describeColor(c Color) string {
	s := fmt.Sprintf("{CICP:%+v", c.CICP)
	if c.MasteringDisplay != nil {
		s += fmt.Sprintf(" MasteringDisplay:%+v", *c.MasteringDisplay)
	}
	if c.ContentLightLevel != nil {
		s += fmt.Sprintf(" ContentLightLevel:%+v", *c.ContentLightLevel)
	}
	return s + fmt.Sprintf(" ICCProfile:%q}", c.ICCProfile)
}

// TestDecodeAllSequences decodes each image sequence under testdata and
// checks the type, size, duration and pixels of each frame, the loop
// count and the metadata, and that Decode, DecodeConfig and
// DecodeFrameConfig return an UnsupportedError for it, as they do for
// every image sequence.
func TestDecodeAllSequences(t *testing.T) {
	for _, fx := range sequenceFixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeAll: %v", err)
			}
			if a.Config.Width != fx.width || a.Config.Height != fx.height || a.LoopCount != fx.loopCount || len(a.Frames) != len(fx.hashes) {
				t.Fatalf("DecodeAll returned %d × %d, loop count %d and %d frames, want %d × %d, %d and %d",
					a.Config.Width, a.Config.Height, a.LoopCount, len(a.Frames), fx.width, fx.height, fx.loopCount, len(fx.hashes))
			}
			for i, f := range a.Frames {
				if got := fmt.Sprintf("%T", f.Image); got != fx.typ || f.Image.ColorModel() != a.Config.ColorModel {
					t.Errorf("frame %d of type %s with %v, want %s with %v", i, got, f.Image.ColorModel(), fx.typ, a.Config.ColorModel)
				}
				if b := f.Image.Bounds(); b != image.Rect(0, 0, fx.width, fx.height) {
					t.Errorf("frame %d of bounds %v", i, b)
				}
				if f.Duration != fx.durations[i] {
					t.Errorf("frame %d of duration %v, want %v", i, f.Duration, fx.durations[i])
				}
				if got := pixelHash(f.Image); got != fx.hashes[i] {
					t.Errorf("frame %d of pixel hash %s, want %s", i, got, fx.hashes[i])
				}
			}
			want := fixtureMetadata[fx.name]
			if !bytes.Equal(a.ICCProfile, want.ICCProfile) || !bytes.Equal(a.Exif, want.Exif) || !bytes.Equal(a.XMP, want.XMP) {
				t.Errorf("DecodeAll returned the ICC profile %q, Exif %q and XMP %q, want %q, %q and %q",
					a.ICCProfile, a.Exif, a.XMP, want.ICCProfile, want.Exif, want.XMP)
			}
			var ue UnsupportedError
			for _, d := range []struct {
				name string
				err  error
			}{
				{"Decode", second(Decode(bytes.NewReader(data)))},
				{"DecodeConfig", second(DecodeConfig(bytes.NewReader(data)))},
				{"DecodeFrameConfig", second(DecodeFrameConfig(bytes.NewReader(data)))},
			} {
				if !errors.As(d.err, &ue) {
					t.Errorf("%s: %v, want an UnsupportedError", d.name, d.err)
				}
			}
		})
	}
}

// second returns the error of a call that returns a value and an error.
func second[T any](_ T, err error) error { return err }
