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

package ultrahdr

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"

	"manael.org/x/image/internal/gainmap"
)

// TestLibultrahdrFiles reads the files under testdata, which ultrahdr_app
// from libultrahdr 2.0.2 assembled, as THIRD_PARTY.md records, so that the
// decoder is checked on files it did not write: ISO 21496-1 metadata
// only, located by MPF, with the sRGB ICC profile that libultrahdr gives
// the primary image. libultrahdr stores each value as a fraction it
// derives from a float32, so the metadata is compared within 1e-6.
func TestLibultrahdrFiles(t *testing.T) {
	for _, tc := range []struct {
		file   string
		sha256 string
		md     gainmap.Metadata
		gray   bool
	}{
		{"single-channel.jpg", "f18bdc76947496f9acef1268c3cf7ac69576382306c9f7a81d68eedbc5b97608", testMetadata, true},
		{"multi-channel.jpg", "11b8095a8ecd16a153e3b375344f9b041dc8b788edf924e0ef8cf5bfa4fae006", perChannelMetadata, false},
	} {
		t.Run(tc.file, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != tc.sha256 {
				t.Fatalf("SHA-256 %x, want %s", sum, tc.sha256)
			}
			m, err := DecodeAll(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if m.GainMapError != nil {
				t.Fatal(m.GainMapError)
			}
			if m.Base.Bounds() != image.Rect(0, 0, 17, 13) || m.GainMap.Bounds() != image.Rect(0, 0, 5, 4) {
				t.Errorf("base %v, gain map %v", m.Base.Bounds(), m.GainMap.Bounds())
			}
			if _, ok := m.GainMap.(*image.Gray); ok != tc.gray {
				t.Errorf("gain map of type %T", m.GainMap)
			}
			if m.Primaries != BT709 || len(m.ICCProfile) == 0 {
				t.Errorf("Primaries %v from an ICC profile of %d bytes, want BT.709", m.Primaries, len(m.ICCProfile))
			}
			got, want := m.Metadata, publicOf(tc.md)
			for c := range 3 {
				for _, v := range [][2]float64{
					{got.GainMapMin[c], want.GainMapMin[c]}, {got.GainMapMax[c], want.GainMapMax[c]},
					{got.Gamma[c], want.Gamma[c]}, {got.OffsetSDR[c], want.OffsetSDR[c]},
					{got.OffsetHDR[c], want.OffsetHDR[c]},
				} {
					if math.Abs(v[0]-v[1]) > 1e-6 {
						t.Errorf("Metadata %+v, want %+v", *got, want)
					}
				}
			}
			if math.Abs(got.HDRCapacityMin-want.HDRCapacityMin) > 1e-6 || math.Abs(got.HDRCapacityMax-want.HDRCapacityMax) > 1e-6 {
				t.Errorf("Metadata %+v, want %+v", *got, want)
			}
			if _, err := m.HDR(math.Inf(1)); err != nil {
				t.Error(err)
			}
		})
	}
}
