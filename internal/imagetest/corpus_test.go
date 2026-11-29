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

package imagetest

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"testing"
)

// pixelHash hashes m's type, bounds and 16-bit colour values, so that it
// changes when a generator does.
func pixelHash(m image.Image) string {
	h := sha256.New()
	b := m.Bounds()
	h.Write(fmt.Appendf(nil, "%T %v\n", m, b))
	var buf [8]byte
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := storedColor(m.At(x, y))
			binary.BigEndian.PutUint16(buf[0:], uint16(r))
			binary.BigEndian.PutUint16(buf[2:], uint16(g))
			binary.BigEndian.PutUint16(buf[4:], uint16(bl))
			binary.BigEndian.PutUint16(buf[6:], uint16(a))
			h.Write(buf[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// storedColor returns c's colour as stored, in 16 bits per channel. RGBA
// premultiplies, which maps every pixel with alpha 0 to zero; colour hidden
// under alpha 0 still changes how an image compresses losslessly, so a
// non-premultiplied colour is returned unmultiplied.
func storedColor(c color.Color) (r, g, b, a uint32) {
	switch c := c.(type) {
	case color.NRGBA:
		return uint32(c.R) * 0x101, uint32(c.G) * 0x101, uint32(c.B) * 0x101, uint32(c.A) * 0x101
	case color.NRGBA64:
		return uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	}
	return c.RGBA()
}

func TestPixelHashHiddenColor(t *testing.T) {
	a := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	b := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	b.Pix[0] = 1 // Red under alpha 0.
	if pixelHash(a) == pixelHash(b) {
		t.Error("pixelHash ignores colour under alpha 0")
	}
}

// TestCorpusStable pins every generated image, so that results recorded
// against the corpus, such as benchmark figures, stay comparable. CI runs it
// on amd64 and arm64 and on two Go releases. A deliberate change to a
// generator updates the hash here.
func TestCorpusStable(t *testing.T) {
	want := map[string]string{
		"photo-nagoya-castle":    "47c7a33e1586d7a89c06b8bf8c28de4df506e35449db45cc85a5214ee8c3ade3",
		"photo-rgba":             "48e399050788c311a332a3ea8a34d135a615bb9da2c0eae0170e47d6f7848b71",
		"photo-ycbcr420":         "af0f4b6b075b47abad84a5e21d28bf820fb6dac9e7cb128f0b0003d1cd287cc3",
		"photo-gray":             "cffc1448fc8e4450a76252abf203941abb4108a62d9a0a3ecab3cf4a44e88a4e",
		"illustration-nrgba":     "6d79f15c61beaf1ebecab39e99b82360b61d37df7f8adbf5b3ed05108c1aafa2",
		"illustration-paletted":  "cc392f9bd88d83c4d0c1b245946315410c6b15b098ef51d49e8e7ca504641a72",
		"gradient-horizontal":    "e66393d7b6e2e9eb264ceff634a3a7a36e16005a616f5a3d6a487ee776e59422",
		"gradient-gray-vertical": "e7a5625576ee437fe2aff3e89e65f721e22a492b424e3aa1b4ed966550f4b935",
		"gradient-radial":        "49823ea9db561679e5ea5f8628823a28a1888bfc45f30b8ebbec7555c46aa484",
		"gradient-dark":          "3d76cb4b64c197fc5a207149777c3a65a3ceb3147ab7539d0ef1076b5356c43d",
		"alpha-opaque-nrgba":     "0f87dbd39d0f781db7da333712a36da2e033be68fa9b8274cf61728f803cfb72",
		"alpha-binary":           "61c117c5a2a56c5a3af2565745b6fd2a3cda8a088f741efa4f56ece4e645300e",
		"alpha-ramp":             "1fe3d51cd9f3ce4da483a89ae3fcc3754dd462e9c98514fb884e58c9bdd37af6",
		"alpha-transparent":      "32e1eead181398ee750c03920187b3420266321fe8dda75205c40a5766abe6d9",
		"alpha-premultiplied":    "5fd3fbf771c24f68ff2e8e1cd2083b3bf2e9efca7b593f68a19ae95b53841be8",
		"alpha-columns":          "e8f13945c05e22b6476a90187ecf89a4e2a8db355893ff547578d12690403a2b",
		"alpha-columns-rows":     "3056fad07ed47a16b1123eb2303a3f387587c33de4fd5283c205c6fa05d13072",
		"odd-1x1":                "9daca6b3a94202fdf96aaec3491cf10727a7a29fcd3ce929ec494147789a25ce",
		"odd-1x37":               "777becb8668f34ec37dc94af89631a2a83221bf6a6e8073ab40cc5c654d5e4ce",
		"odd-37x1":               "c3d8256a38e5843ca42f7c907efa96b7723901406de492ec5d873088833273ab",
		"odd-3x5":                "b62b9bb2a530dc65fa6f50ea1b7017db2660f6de82f938772c5ab3fd6a728cff",
		"odd-17x13":              "31285a49ff3cabe543ee0853df77540974074c9664983ce5f89ff8f107029d4a",
		"odd-129x67":             "5cb62ab44b56f8fa62cee4156c3007b087f4536bca3c8bf856bbd256d3624974",
		"odd-ycbcr420-15x9":      "2e934709a2abf231337fb25fd7aa40eaf5eda2e7dd9b59e8a9ed7a2fa0aa9ecf",
		"odd-offset-bounds":      "809488d620a3978ad1f61390513130747b99c977ba197d50bc1476ced6fc030f",
	}
	got := map[string]string{}
	for _, c := range Corpus() {
		got[c.Name] = pixelHash(c.Image)
	}
	for name, h := range got {
		w, ok := want[name]
		if !ok {
			t.Errorf("%s: no pinned hash; add %q: %q,", name, name, h)
			continue
		}
		if h != w {
			t.Errorf("%s: pixel hash %s, want %s", name, h, w)
		}
	}
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: pinned but not in the corpus", name)
		}
	}
}

// TestCorpusFiles pins the external files by the SHA-256 that
// THIRD_PARTY.md records for them.
func TestCorpusFiles(t *testing.T) {
	const want = "634052ef11c293f59a8c64f52f90f594680a8fad7d897863c82bc3b9b3a90b75"
	sum := sha256.Sum256(nagoyaCastlePNG)
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("testdata/nagoya-castle.png SHA-256 = %s, want %s as in THIRD_PARTY.md", got, want)
	}
}

func TestCorpusProperties(t *testing.T) {
	kinds := map[Kind]int{}
	names := map[string]bool{}
	for _, c := range Corpus() {
		if names[c.Name] {
			t.Errorf("%s: duplicate name", c.Name)
		}
		names[c.Name] = true
		kinds[c.Kind]++
		if c.Source == "" {
			t.Errorf("%s: no provenance", c.Name)
		}
		if c.Image.Bounds().Empty() {
			t.Errorf("%s: empty image", c.Name)
		}
	}
	for _, k := range []Kind{Photo, Illustration, Gradient, Alpha, OddSize} {
		if kinds[k] == 0 {
			t.Errorf("no %v image", k)
		}
	}
}

func TestCorpusAlpha(t *testing.T) {
	opaque := map[string]bool{
		"alpha-opaque-nrgba":  true,
		"alpha-binary":        false,
		"alpha-ramp":          false,
		"alpha-transparent":   false,
		"alpha-premultiplied": false,
		"alpha-columns":       false,
		"alpha-columns-rows":  false,
	}
	for _, c := range Corpus() {
		if c.Kind != Alpha {
			continue
		}
		want, ok := opaque[c.Name]
		if !ok {
			t.Errorf("%s: not listed in this test", c.Name)
			continue
		}
		if got := Opaque(c.Image); got != want {
			t.Errorf("Opaque(%s) = %v, want %v", c.Name, got, want)
		}
	}
}

func TestCorpusOffsetBounds(t *testing.T) {
	for _, c := range Corpus() {
		if c.Name == "odd-offset-bounds" {
			if got, want := c.Image.Bounds(), image.Rect(5, 3, 68, 44); got != want {
				t.Errorf("bounds = %v, want %v", got, want)
			}
			return
		}
	}
	t.Error("odd-offset-bounds is missing")
}

func TestIsqrt(t *testing.T) {
	for n := 0; n < 100000; n++ {
		r := isqrt(n)
		if r*r > n || (r+1)*(r+1) <= n {
			t.Fatalf("isqrt(%d) = %d", n, r)
		}
	}
}
