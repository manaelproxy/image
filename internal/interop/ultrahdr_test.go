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
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/ultrahdr"
)

// ultrahdrProbe returns the gain map metadata that ultrahdr_app reports
// for an Ultra HDR file in probe mode, which it prints with six
// significant digits, as linear boosts, and with one value for a field
// that is the same in every channel.
func ultrahdrProbe(tb testing.TB, file []byte) gainmap.Metadata {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jpg", file)
	out := ultrahdrApp.run(tb, dir, "-m", "1", "-j", "in.jpg", "-P")
	var md gainmap.Metadata
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || !strings.HasPrefix(f[0], "--") {
			continue
		}
		var v []float64
		for _, s := range f[1:] {
			x, err := strconv.ParseFloat(s, 64)
			if err != nil {
				tb.Fatalf("ultrahdr_app -P: %q", sc.Text())
			}
			v = append(v, x)
		}
		name := f[0][2:]
		seen[name] = true
		triple := func(dst *[3]float64, log bool) {
			// One value stands for every channel.
			if len(v) != 1 && len(v) != 3 {
				tb.Fatalf("ultrahdr_app -P: %q", sc.Text())
			}
			for c := range 3 {
				dst[c] = v[min(c, len(v)-1)]
				if log {
					dst[c] = math.Log2(dst[c])
				}
			}
		}
		switch name {
		case "maxContentBoost":
			triple(&md.GainMapMax, true)
		case "minContentBoost":
			triple(&md.GainMapMin, true)
		case "gamma":
			triple(&md.Gamma, false)
		case "offsetSdr":
			triple(&md.OffsetSDR, false)
		case "offsetHdr":
			triple(&md.OffsetHDR, false)
		case "hdrCapacityMin":
			md.HDRCapacityMin = math.Log2(v[0])
		case "hdrCapacityMax":
			md.HDRCapacityMax = math.Log2(v[0])
		}
	}
	if !seen["maxContentBoost"] || !seen["hdrCapacityMax"] {
		tb.Fatalf("ultrahdr_app -P reported no metadata:\n%s", out)
	}
	return md
}

// probeTol is how far a value that ultrahdr_app prints with six
// significant digits may be from the exact one, as a log2 boost or a
// linear value: 5e-6 relative, plus libultrahdr's float32 rounding.
const probeTol = 2e-5

// checkMetadata fails unless got and want agree within tol.
func checkMetadata(t *testing.T, got *ultrahdr.Metadata, want *gainmap.Metadata, tol float64) {
	t.Helper()
	near := func(a, b float64) bool { return math.Abs(a-b) <= tol*max(1, math.Abs(b)) }
	ok := near(got.HDRCapacityMin, want.HDRCapacityMin) && near(got.HDRCapacityMax, want.HDRCapacityMax)
	for c := range 3 {
		ok = ok && near(got.GainMapMin[c], want.GainMapMin[c]) && near(got.GainMapMax[c], want.GainMapMax[c]) &&
			near(got.Gamma[c], want.Gamma[c]) && near(got.OffsetSDR[c], want.OffsetSDR[c]) &&
			near(got.OffsetHDR[c], want.OffsetHDR[c])
	}
	if !ok {
		t.Errorf("Metadata %+v, want %+v", *got, *want)
	}
}

// fixtureOf returns md in the form imagetest takes.
func fixtureOf(md *gainmap.Metadata) imagetest.GainMapMetadata {
	return imagetest.GainMapMetadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
	}
}

// checkSame fails unless got is exactly what image/jpeg decodes from file.
func checkSame(t *testing.T, what string, got image.Image, file []byte) {
	t.Helper()
	want, err := jpeg.Decode(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Errorf("%s differs from the JPEG given to ultrahdr_app: %v %v", what, d, err)
	}
}

// TestUltraHDRDecodeUltrahdrApp checks ultrahdr.DecodeAll on the files that
// ultrahdr_app assembles from a base JPEG, a gain map JPEG and metadata,
// for the corpus images and metadata of TestGainMapUltrahdrApp. libultrahdr
// writes ISO 21496-1 metadata only, and an MPF segment, so this is the
// path by MPF and ISO 21496-1 metadata; it also gives the primary image an
// sRGB ICC profile. Each file must decode to the base and gain map images
// as image/jpeg decodes the JPEGs given to ultrahdr_app, which keeps their
// coded data, with the metadata given to it and that it reports itself.
// The gain map is then applied to libultrahdr's own linear base and
// compared with ultrahdr_app's decoding as TestGainMapUltrahdrApp does, so
// that what DecodeAll returns reconstructs the HDR rendition libultrahdr
// does; Image.HDR is gainmap.Apply on the base that hdrcolor.FromSRGB
// converts, which the ultrahdr tests check.
func TestUltraHDRDecodeUltrahdrApp(t *testing.T) {
	ultrahdrApp.resolve(t)
	for _, cs := range imagetest.Corpus() {
		b := cs.Image.Bounds()
		if !imagetest.Opaque(cs.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 256*192 {
			continue
		}
		w, h := b.Dx(), b.Dy()
		opaque := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(opaque, opaque.Rect, cs.Image, b.Min, draw.Src)
		baseJPEG := encodeJPEG(t, opaque)
		var base *hdrcolor.Image
		for _, gc := range gainMapCases {
			for _, scale := range []int{1, 4} {
				mw, mh := (w+scale-1)/scale, (h+scale-1)/scale
				t.Run(fmt.Sprintf("%s/%s/1:%d", cs.Name, gc.name, scale), func(t *testing.T) {
					src := shrink(opaque, mw, mh, true)
					if gc.channels == 3 {
						src = colourMap(opaque, mw, mh)
					}
					mapJPEG := encodeJPEG(t, src)
					md := gc.md
					dir := t.TempDir()
					writeFile(t, dir, "base.jpg", baseJPEG)
					writeFile(t, dir, "map.jpg", mapJPEG)
					writeFile(t, dir, "meta.cfg", ultrahdrConfig(&md))
					ultrahdrApp.run(t, dir, "-m", "0", "-i", "base.jpg", "-g", "map.jpg", "-f", "meta.cfg", "-z", "uhdr.jpg")
					file := readFile(t, dir+"/uhdr.jpg")

					m, err := ultrahdr.DecodeAll(bytes.NewReader(file))
					if err != nil {
						t.Fatal(err)
					}
					if m.GainMapError != nil || m.GainMap == nil {
						t.Fatalf("no gain map: %v", m.GainMapError)
					}
					checkSame(t, "base image", m.Base, baseJPEG)
					checkSame(t, "gain map", m.GainMap, mapJPEG)
					if m.Primaries != ultrahdr.BT709 {
						t.Errorf("Primaries %v, want BT.709 from libultrahdr's sRGB profile", m.Primaries)
					}
					// libultrahdr stores each value as a fraction of a float32.
					checkMetadata(t, m.Metadata, &md, 1e-6)
					probed := ultrahdrProbe(t, file)
					checkMetadata(t, m.Metadata, &probed, probeTol)

					if base == nil {
						base = ultrahdrBase(t, baseJPEG, w, h)
					}
					got, err := m.HDR(math.Inf(1))
					if err != nil {
						t.Fatal(err)
					}
					if got.Rect != base.Rect {
						t.Fatalf("HDR bounds %v", got.Rect)
					}
					decoded := gainmap.Metadata{
						GainMapMin: m.Metadata.GainMapMin, GainMapMax: m.Metadata.GainMapMax, Gamma: m.Metadata.Gamma,
						OffsetSDR: m.Metadata.OffsetSDR, OffsetHDR: m.Metadata.OffsetHDR,
						HDRCapacityMin: m.Metadata.HDRCapacityMin, HDRCapacityMax: m.Metadata.HDRCapacityMax,
					}
					applied, err := gainmap.Apply(base, m.GainMap, &decoded, math.Inf(1))
					if err != nil {
						t.Fatal(err)
					}
					want := ultrahdrApply(t, baseJPEG, mapJPEG, &md, w, h)
					checkAgainstUltrahdr(t, base, applied, m.GainMap, &decoded, want, scale == 1)
				})
			}
		}
	}
}

// TestUltraHDRXMPUltrahdrApp checks that libultrahdr reads the files that
// imagetest.UltraHDR assembles, with XMP metadata located by a GContainer
// directory and with both kinds of metadata, as ultrahdr.DecodeAll reads
// them: ultrahdr_app must report the metadata that DecodeAll returns.
// libultrahdr reads one value for each hdrgm field, so the XMP cases have
// the same metadata in every channel.
func TestUltraHDRXMPUltrahdrApp(t *testing.T) {
	ultrahdrApp.resolve(t)
	src := imagetest.Corpus()[0].Image
	b := src.Bounds()
	opaque := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(opaque, opaque.Rect, src, b.Min, draw.Src)
	baseJPEG := encodeJPEG(t, opaque)
	mapJPEG := encodeJPEG(t, shrink(opaque, b.Dx()/4, b.Dy()/4, true))
	for _, gc := range gainMapCases {
		uniform := gc.md.GainMapMin[0] == gc.md.GainMapMin[1] && gc.md.Gamma[0] == gc.md.Gamma[2]
		for _, tc := range []struct {
			name string
			u    imagetest.UltraHDR
			want gainmap.Metadata
		}{
			{"xmp", imagetest.UltraHDR{
				PrimaryXMP: imagetest.PrimaryXMP, GainMapXMP: imagetest.GainMapXMP(fixtureOf(&gc.md)), MPF: true,
			}, gc.md},
			{"xmp-and-iso", imagetest.UltraHDR{
				PrimaryXMP: imagetest.PrimaryXMP, GainMapXMP: imagetest.GainMapXMP(fixtureOf(&gainMapCases[0].md)),
				PrimaryISO: []byte{0, 0, 0, 0}, GainMapISO: imagetest.ISO21496(fixtureOf(&gc.md), true), MPF: true,
			}, gc.md},
		} {
			if tc.name == "xmp" && !uniform {
				continue
			}
			t.Run(gc.name+"/"+tc.name, func(t *testing.T) {
				tc.u.Base, tc.u.GainMap = baseJPEG, mapJPEG
				file := tc.u.Assemble()
				m, err := ultrahdr.DecodeAll(bytes.NewReader(file))
				if err != nil {
					t.Fatal(err)
				}
				if m.GainMapError != nil || m.GainMap == nil {
					t.Fatalf("no gain map: %v", m.GainMapError)
				}
				checkMetadata(t, m.Metadata, &tc.want, 0)
				probed := ultrahdrProbe(t, file)
				checkMetadata(t, m.Metadata, &probed, probeTol)
			})
		}
	}
}

// TestUltraHDRDecodeExif checks that ultrahdr.DecodeAll returns, byte for
// byte, the Exif that ultrahdr_app writes into the primary image of the
// file it encodes from an SDR and an HDR rendition, which it takes with
// the "Exif\0\0" identifier and writes as it is given into an APP1
// segment. It writes the Exif only when it encodes the primary image
// itself, not when it assembles the file from JPEGs. libultrahdr writes
// no XMP packet, so DecodeAll returns none.
func TestUltraHDRDecodeExif(t *testing.T) {
	ultrahdrApp.resolve(t)
	var c imagetest.Case
	for _, cs := range imagetest.Corpus() {
		b := cs.Image.Bounds()
		if imagetest.Opaque(cs.Image) && b.Dx() >= 8 && b.Dy() >= 8 && b.Dx()*b.Dy() <= 256*192 {
			c = cs
			break
		}
	}
	b := c.Image.Bounds()
	w, h := b.Dx(), b.Dy()
	opaque := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(opaque, opaque.Rect, c.Image, b.Min, draw.Src)
	sdrRaw, _, hdrRaw, _ := generatePair(opaque, false)
	for _, ec := range []struct {
		name string
		exif []byte
	}{
		{"big-endian", webpTestExif},
		// A little-endian TIFF header and an IFD with an Orientation
		// entry of 6, rotated 90° clockwise.
		{"little-endian", []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")},
	} {
		t.Run(c.Name+"/"+ec.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "sdr.raw", sdrRaw)
			writeFile(t, dir, "hdr.raw", hdrRaw)
			writeFile(t, dir, "exif.bin", append([]byte("Exif\x00\x00"), ec.exif...))
			ultrahdrApp.run(t, dir, "-m", "0", "-y", "sdr.raw", "-b", "3", "-c", "0",
				"-p", "hdr.raw", "-a", "4", "-t", "0", "-C", "0",
				"-w", strconv.Itoa(w), "-h", strconv.Itoa(h), "-x", "exif.bin", "-z", "uhdr.jpg")
			file := readFile(t, filepath.Join(dir, "uhdr.jpg"))

			m, err := ultrahdr.DecodeAll(bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			if m.GainMap == nil {
				t.Fatalf("no gain map: %v", m.GainMapError)
			}
			if !bytes.Equal(m.Exif, ec.exif) {
				t.Errorf("Exif %q, want the %q given to ultrahdr_app", m.Exif, ec.exif)
			}
			if m.XMP != nil {
				t.Errorf("XMP %q from a file without an XMP packet", m.XMP)
			}
		})
	}
}
