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
	"errors"
	"fmt"
	"image"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// avifDecodeVariants are the avifenc settings that TestAVIFDecodeAvifdec
// encodes the corpus with besides ycbcrDecodeVariants: film grain, which
// the output process adds to the decoded frame, at 8, 10 and 12 bits and
// in 4:2:0, 4:2:2 and 4:4:4, whose chroma grain differs, and four tiles,
// which avif.Decode decodes in as many goroutines, in 4:2:0 and 4:4:4.
var avifDecodeVariants = []struct {
	name string
	args []string
}{
	{"film-grain", []string{"-d", "8", "-y", "420", "-a", "film-grain-test=1"}},
	{"10-bit-film-grain", []string{"-d", "10", "-y", "420", "-a", "film-grain-test=1"}},
	{"tiles", []string{"-d", "8", "-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
	{"12-bit-444-film-grain", []string{"-d", "12", "-y", "444", "-a", "film-grain-test=1"}},
	{"10-bit-422-film-grain", []string{"-d", "10", "-y", "422", "-a", "film-grain-test=1"}},
	{"12-bit-420-film-grain", []string{"-d", "12", "-y", "420", "-a", "film-grain-test=1"}},
	{"8-bit-444-tiles", []string{"-d", "8", "-y", "444", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
}

// TestAVIFDecodeAvifdec encodes the corpus with avifenc in each of
// ycbcrDecodeVariants and avifDecodeVariants, and checks that avif.Decode
// returns exactly the image that ycbcr.ToImage converts the planes that
// avifdec writes to: the AV1 specification defines the decoded samples
// bit for bit, so the image is of the same type with the same pixels.
// DecodeConfig must return its colour model and size.
func TestAVIFDecodeAvifdec(t *testing.T) {
	type variant struct {
		name string
		args []string
	}
	var variants []variant
	for _, v := range ycbcrDecodeVariants {
		variants = append(variants, variant{v.name, v.args})
	}
	for _, v := range avifDecodeVariants {
		variants = append(variants, variant{v.name, v.args})
	}
	for _, c := range imagetest.Corpus() {
		opaque := isOpaque(c.Image)
		for _, v := range variants {
			if opaque && bytes.Contains([]byte(v.name), []byte("premultiplied")) {
				continue
			}
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				data := avifencEncode(t, c.Image, append([]string{"-q", "75", "--qalpha", "75", "-s", "10"}, v.args...)...)
				checkAVIFDecode(t, data)
			})
		}
	}
}

// TestAVIFDecodeFixtures checks that avif.Decode returns for each file
// under avif/testdata, which the tests of the avif package pin by pixel
// hash, the image that ycbcr.ToImage converts avifdec's planes to, or
// the UnsupportedError for a file whose colour ToImage does not convert,
// and checks the files with a gain map as checkAVIFGainMap does.
func TestAVIFDecodeFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "avif", "testdata", "*.avif"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no files under avif/testdata")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(filepath.Base(name), "sequence-") {
				checkAVIFSequence(t, data)
				return
			}
			checkAVIFDecode(t, data)
			checkAVIFDecodeHDR(t, data)
			if strings.HasPrefix(filepath.Base(name), "gainmap-") {
				checkAVIFGainMap(t, data)
			}
		})
	}
}

// avifGridVariants are the avifenc settings that TestAVIFDecodeGrid
// encodes the corpus with as grids: 4:2:0 at 8 and 10 bits, monochrome,
// 4:2:2 at 8 bits and 4:4:4 at 12 bits, with alpha where the image has
// it.
var avifGridVariants = []struct {
	name string
	args []string
}{
	{"8-bit", []string{"-d", "8", "-y", "420"}},
	{"10-bit", []string{"-d", "10", "-y", "420"}},
	{"monochrome", []string{"-d", "8", "-y", "400"}},
	{"8-bit-422", []string{"-d", "8", "-y", "422"}},
	{"12-bit-444", []string{"-d", "12", "-y", "444"}},
}

// TestAVIFDecodeGrid encodes the corpus with avifenc in each of
// avifGridVariants as a grid derived image, split into two columns or
// rows where the image splits into tiles that MIAF allows, at least 64
// pixels of even size, and checks each file as checkAVIFDecode does,
// against the grid that avifdec composes. It checks each file again
// with the output size of the grid cropped by 2 pixels in each
// direction in which it has more than one tile, or with a monochrome
// image by 1, which avifdec crops the last column and row of tiles to.
func TestAVIFDecodeGrid(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		cols, rows := gridSplit(b.Dx()), gridSplit(b.Dy())
		if cols*rows == 1 {
			continue
		}
		for _, v := range avifGridVariants {
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				data := avifencEncode(t, c.Image, append([]string{"-q", "75", "--qalpha", "75", "-s", "10", "--grid", fmt.Sprintf("%dx%d", cols, rows)}, v.args...)...)
				f, err := heif.Read(bytes.NewReader(data), heif.WithData)
				if err != nil {
					t.Fatal(err)
				}
				if g := f.Primary.Grid; g == nil || g.Columns != cols || g.Rows != rows {
					t.Fatalf("grid %+v, want %d × %d tiles", g, cols, rows)
				}
				checkAVIFDecode(t, data)
				crop := 2
				if f.Primary.Config.Monochrome {
					crop = 1
				}
				w, h := b.Dx(), b.Dy()
				if cols > 1 {
					w -= crop
				}
				if rows > 1 {
					h -= crop
				}
				t.Run("cropped", func(t *testing.T) {
					checkAVIFDecode(t, cropAVIFGrid(t, data, f, w, h))
				})
			})
		}
	}
}

// gridSplit returns 2 for a size that splits into two tiles of an even
// size of at least 64 pixels, as MIAF requires of a grid of 4:2:0
// images, and 1 otherwise.
func gridSplit(n int) int {
	if n%4 == 0 && n/2 >= 64 {
		return 2
	}
	return 1
}

// cropAVIFGrid returns a copy of data, a file f with a grid as its
// primary item that avifenc wrote, with the output size of its grids, in
// their ImageGrid and their 'ispe' property, set to w × h: those of the
// colour image and of the alpha image, which avifenc writes as grids of
// the same size, sharing the item data of one ImageGrid
// (ISO/IEC 23008-12, Section 6.6.2.3.2).
func cropAVIFGrid(tb testing.TB, data []byte, f *heif.File, w, h int) []byte {
	tb.Helper()
	g := f.Primary.Grid
	ow, oh := int(f.Primary.Width), int(f.Primary.Height)
	if ow > 0xffff || oh > 0xffff {
		tb.Fatal("an ImageGrid of 32-bit fields")
	}
	grid := []byte{0, 0, byte(g.Rows - 1), byte(g.Columns - 1), byte(ow >> 8), byte(ow), byte(oh >> 8), byte(oh)}
	ispe := []byte{'i', 's', 'p', 'e', 0, 0, 0, 0, 0, 0, byte(ow >> 8), byte(ow), 0, 0, byte(oh >> 8), byte(oh)}
	out := bytes.Clone(data)
	for _, r := range []struct {
		old []byte
		at  int
	}{{grid, 4}, {ispe, 10}} {
		n := bytes.Count(out, r.old)
		if n == 0 || n > 2 {
			tb.Fatalf("%d copies of % x, want 1 or 2", n, r.old)
		}
		for i := 0; ; {
			j := bytes.Index(out[i:], r.old)
			if j < 0 {
				break
			}
			k := i + j + r.at
			out[k], out[k+1] = byte(w>>8), byte(w)
			if r.at == 4 {
				out[k+2], out[k+3] = byte(h>>8), byte(h)
			} else {
				out[k+4], out[k+5] = byte(h>>8), byte(h)
			}
			i += j + len(r.old)
		}
	}
	return out
}

// avifHDRVariants are the avifenc settings that TestAVIFDecodeHDR encodes
// the corpus with: the PQ and HLG transfer characteristics with the
// BT.2100 primaries and the BT.2020 non-constant luminance matrix at 10
// bits, as HDR images are coded, with a content light level, at 8 bits,
// in monochrome and in the limited range, PQ with the BT.709 primaries,
// and the Display P3 primaries with the sRGB transfer function at 10
// bits in the limited range, and PQ at 12 bits in 4:4:4 and 4:2:2.
var avifHDRVariants = []struct {
	name string
	args []string
}{
	{"pq-10-bit-clli", []string{"-d", "10", "-y", "420", "--cicp", "9/16/9", "--clli", "1000,400"}},
	{"hlg-10-bit", []string{"-d", "10", "-y", "420", "--cicp", "9/18/9"}},
	{"pq-8-bit", []string{"-d", "8", "-y", "420", "--cicp", "9/16/9"}},
	{"hlg-10-bit-monochrome", []string{"-d", "10", "-y", "400", "--cicp", "9/18/9"}},
	{"pq-10-bit-limited", []string{"-d", "10", "-y", "420", "--cicp", "9/16/9", "-r", "limited"}},
	{"pq-bt709", []string{"-d", "10", "-y", "420", "--cicp", "1/16/1"}},
	{"pq-12-bit-444", []string{"-d", "12", "-y", "444", "--cicp", "9/16/9"}},
	{"pq-12-bit-422-limited", []string{"-d", "12", "-y", "422", "--cicp", "9/16/9", "-r", "limited"}},
	{"display-p3-limited", []string{"-d", "10", "-y", "420", "--cicp", "12/13/1", "-r", "limited"}},
}

// TestAVIFDecodeHDR encodes the corpus with avifenc in each of
// avifHDRVariants, with alpha where the image has it, and checks each
// file as checkAVIFDecodeHDR does.
func TestAVIFDecodeHDR(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, v := range avifHDRVariants {
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				data := avifencEncode(t, c.Image, append([]string{"-q", "75", "--qalpha", "75", "-s", "10"}, v.args...)...)
				checkAVIFDecodeHDR(t, data)
			})
		}
	}
}

// checkAVIFDecodeHDR checks that avif.DecodeHDR returns for data the
// samples that avifdec decodes, and the colour description that avifdec
// --info reports, and that avif.DecodeHDRConfig agrees. The samples are
// those of the image that ycbcr.ToHDRImage converts avifdec's planes to,
// or for a file that avif.Decode reads, which checkAVIFDecode checks
// against avifdec, transformative properties included, the image that
// Decode returns. Decode must return an UnsupportedError for PQ and HLG.
func checkAVIFDecodeHDR(t *testing.T, data []byte) {
	t.Helper()
	got, err := avif.DecodeHDR(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeHDR: %v", err)
	}
	sdr, sdrErr := avif.Decode(bytes.NewReader(data))
	switch tc := got.Color.CICP.TransferCharacteristics; {
	case tc == ycbcr.PQ || tc == ycbcr.HLG:
		var ue avif.UnsupportedError
		if !errors.As(sdrErr, &ue) {
			t.Errorf("Decode of transfer characteristics %d: %v, want an UnsupportedError", tc, sdrErr)
		}
		f, d := readAVIFDescription(t, data)
		if len(f.Primary.Transforms) > 0 {
			t.Fatal("an HDR file with transformative properties, which the test does not place")
		}
		want, err := planesTo(t, ycbcr.ToHDRImage, data, d, f)
		if err != nil {
			t.Fatal(err)
		}
		if err := sameImage(got.Pixels, want); err != nil {
			t.Errorf("against avifdec: %v", err)
		}
	case sdrErr != nil:
		t.Fatalf("Decode: %v", sdrErr)
	default:
		if err := sameImage(got.Pixels, sdr); err != nil {
			t.Errorf("against Decode: %v", err)
		}
	}
	info := avifdecColorInfo(t, data)
	c := got.Color
	if info.cicp != c.CICP || info.clli != fmt.Sprint(c.ContentLightLevel) || info.icc != len(c.ICCProfile) {
		t.Errorf("DecodeHDR returned %+v, content light level %v and an ICC profile of %d bytes; avifdec --info reports %+v, %s and %d",
			c.CICP, c.ContentLightLevel, len(c.ICCProfile), info.cicp, info.clli, info.icc)
	}
	cfg, err := avif.DecodeHDRConfig(bytes.NewReader(data))
	b := got.Pixels.Bounds()
	if err != nil || cfg.Width != b.Dx() || cfg.Height != b.Dy() || cfg.ColorModel != got.Pixels.ColorModel() || !reflect.DeepEqual(cfg.Color, c) {
		t.Errorf("DecodeHDRConfig %+v, %v; want the size, model and colour of the HDRImage", cfg, err)
	}
}

// avifColorInfo is the colour description that avifdec --info reports
// of a still image: its code points and range, its content light level,
// as fmt prints an *avif.ContentLightLevel, and the size of its ICC
// profile, 0 for none.
type avifColorInfo struct {
	cicp avif.CICP
	clli string
	icc  int
}

// avifdecColorInfo runs avifdec --info on the still image data.
func avifdecColorInfo(tb testing.TB, data []byte) avifColorInfo {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	out := string(avifdec.run(tb, dir, "--info", "in.avif"))
	info := avifColorInfo{clli: fmt.Sprint((*avif.ContentLightLevel)(nil))}
	field := func(name string) (string, bool) {
		for _, line := range strings.Split(out, "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && strings.TrimSpace(strings.TrimPrefix(k, "*")) == name {
				return strings.TrimSpace(v), true
			}
		}
		return "", false
	}
	code := func(name string) uint16 {
		v, ok := field(name)
		n, err := strconv.ParseUint(v, 10, 16)
		if !ok || err != nil {
			tb.Fatalf("avifdec --info reports no %s:\n%s", name, out)
		}
		return uint16(n)
	}
	info.cicp = avif.CICP{
		ColorPrimaries:          code("Color Primaries"),
		TransferCharacteristics: code("Transfer Char."),
		MatrixCoefficients:      code("Matrix Coeffs."),
	}
	r, _ := field("Range")
	info.cicp.FullRange = r == "Full"
	if v, ok := field("CLLI"); ok {
		var l avif.ContentLightLevel
		if _, err := fmt.Sscanf(v, "%d, %d", &l.MaxCLL, &l.MaxFALL); err != nil {
			tb.Fatalf("avifdec --info reports the CLLI %q: %v", v, err)
		}
		info.clli = fmt.Sprint(&l)
	}
	if v, _ := field("ICC Profile"); v != "Absent" {
		if _, err := fmt.Sscanf(v, "Present (%d bytes)", &info.icc); err != nil {
			tb.Fatalf("avifdec --info reports the ICC profile %q: %v", v, err)
		}
	}
	return info
}

// avifSequenceVariants are the avifenc settings that
// TestAVIFDecodeAllSequences encodes the sequences of the corpus with: 8
// bits with a key frame every two frames, repeated twice, in a timescale
// of milliseconds; 10 bits premultiplied, repeated without end;
// monochrome, played once; 12 bits in 4:4:4 with a key frame every three
// frames; and 8 bits in 4:2:2 premultiplied.
var avifSequenceVariants = []struct {
	name string
	args []string
	ms   bool // the durations of the frames, in a timescale of 1000
}{
	{"8-bit-keyframes", []string{"-d", "8", "-y", "420", "-k", "2", "--repetition-count", "2", "--timescale", "1000"}, true},
	{"10-bit-premultiplied", []string{"-d", "10", "-y", "420", "--premultiply", "--fps", "25"}, false},
	{"monochrome", []string{"-d", "8", "-y", "400", "--repetition-count", "0"}, false},
	{"12-bit-444", []string{"-d", "12", "-y", "444", "-k", "3"}, false},
	{"8-bit-422-premultiplied", []string{"-d", "8", "-y", "422", "--premultiply"}, false},
}

// TestAVIFDecodeAllSequences encodes the canvases of each sequence of the
// corpus with avifenc in each of avifSequenceVariants, and checks the
// frames, durations and loop count that avif.DecodeAll returns against
// avifdec, as checkAVIFSequence does. Each canvas that is opaque gets one
// pixel of alpha 254, since avifenc writes every frame of a sequence
// with alpha or none, as its first frame has it, and a frame of a
// duration of 0 a duration of 1, which avifenc rejects.
func TestAVIFDecodeAllSequences(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		canvases := s.Canvases()
		for _, v := range avifSequenceVariants {
			t.Run(s.Name+"/"+v.name, func(t *testing.T) {
				dir := t.TempDir()
				args := append([]string{"-s", "8", "-q", "50", "--creation-time", "1", "--modification-time", "1"}, v.args...)
				for i, c := range canvases {
					if c.Opaque() {
						c.Pix[3] = 254
					}
					if v.ms {
						args = append(args, "--duration", fmt.Sprint(max(s.Frames[i].DurationMS, 1)))
					}
					args = append(args, writeInputPNG(t, dir, fmt.Sprintf("in-%d.png", i), c))
				}
				avifenc.run(t, dir, append(args, "out.avif")...)
				checkAVIFSequence(t, readFile(t, filepath.Join(dir, "out.avif")))
			})
		}
	}
}

// checkAVIFSequence checks that avif.DecodeAll returns for the image
// sequence data, frame by frame, the image that ycbcr.ToImage converts
// the planes that avifdec --index all decodes to, with the alpha planes
// that it decodes from the samples of the alpha track, wrapped in a
// sequence of their own, and the durations and the repeat count that
// avifdec --info reports, and that avif.Decode and avif.DecodeConfig
// return an UnsupportedError for it.
func checkAVIFSequence(t *testing.T, data []byte) {
	t.Helper()
	f, err := heif.Read(bytes.NewReader(data), heif.WithSequence)
	if err != nil || f.Sequence == nil {
		t.Fatalf("heif.Read: %+v, %v; want a sequence", f, err)
	}
	s := f.Sequence
	cc := sequenceHeader(t, s.Color.Samples[0].Data).ColorConfig
	var colr *ycbcr.Description
	if n := s.Color.Color; n != nil {
		colr = &ycbcr.Description{ColourPrimaries: n.ColourPrimaries, TransferCharacteristics: n.TransferCharacteristics, MatrixCoefficients: n.MatrixCoefficients, FullRange: n.FullRange}
	}
	d := ycbcr.Describe(ycbcr.Description{
		ColourPrimaries:         uint16(cc.ColorPrimaries),
		TransferCharacteristics: uint16(cc.TransferCharacteristics),
		MatrixCoefficients:      uint16(cc.MatrixCoefficients),
		FullRange:               cc.ColorRange,
	}, colr)
	color := avifdecFrames(t, data)
	var alpha []*ycbcr.Planes
	if a := s.Alpha; a != nil {
		var units [][]byte
		for _, sm := range a.Samples {
			units = append(units, sm.Data)
		}
		alpha = avifdecFrames(t, av1SequenceAVIF(sequenceHeader(t, a.Samples[0].Data), int(a.Width), int(a.Height), units))
		if len(alpha) != len(color) {
			t.Fatalf("avifdec decoded %d alpha frames and %d colour frames", len(alpha), len(color))
		}
	}

	got, err := avif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	if len(got.Frames) != len(color) {
		t.Fatalf("DecodeAll returned %d frames, avifdec %d", len(got.Frames), len(color))
	}
	info := avifdecInfo(t, data)
	if got.LoopCount != info.loopCount {
		t.Errorf("LoopCount %d, want %d for avifdec's repeat count", got.LoopCount, info.loopCount)
	}
	for i, fr := range got.Frames {
		var ap *ycbcr.Planes
		if alpha != nil {
			ap = alpha[i]
		}
		want, err := ycbcr.ToImage(color[i], d, ap, s.Premultiplied)
		if err != nil {
			t.Fatal(err)
		}
		if err := sameImage(fr.Image, want); err != nil {
			t.Errorf("frame %d against avifdec: %v", i, err)
		}
		if fr.Image.ColorModel() != got.Config.ColorModel || fr.Image.Bounds() != image.Rect(0, 0, got.Config.Width, got.Config.Height) {
			t.Errorf("frame %d of %v with %v, want the Config %+v", i, fr.Image.Bounds(), fr.Image.ColorModel(), got.Config)
		}
		if i < len(info.durations) && fr.Duration != info.durations[i] {
			t.Errorf("frame %d of duration %v, want %v", i, fr.Duration, info.durations[i])
		}
	}
	if len(info.durations) != len(got.Frames) {
		t.Errorf("avifdec --info reported %d durations for %d frames", len(info.durations), len(got.Frames))
	}
	var ue avif.UnsupportedError
	if _, err := avif.Decode(bytes.NewReader(data)); !errors.As(err, &ue) {
		t.Errorf("Decode: %v, want an UnsupportedError", err)
	}
	if _, err := avif.DecodeConfig(bytes.NewReader(data)); !errors.As(err, &ue) {
		t.Errorf("DecodeConfig: %v, want an UnsupportedError", err)
	}
}

// avifSequenceInfo is what avifdec --info reports of an image sequence:
// the loop count that its repeat count gives, as avif.Animation counts
// it, and the duration of each frame.
type avifSequenceInfo struct {
	loopCount int
	durations []time.Duration
}

// avifdecInfo runs avifdec --info on the image sequence data. avifdec
// prints the timescale ("N timescales per second"), each frame's
// duration in it ("[duration S (D timescales)]"), and the repeat count,
// the number of times the sequence is played after the first, or
// "Infinite".
func avifdecInfo(tb testing.TB, data []byte) avifSequenceInfo {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	out := string(avifdec.run(tb, dir, "--info", "in.avif"))
	var info avifSequenceInfo
	var timescale uint64
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "* Repeat Count"):
			_, v, _ := strings.Cut(line, ":")
			v = strings.TrimSpace(v)
			if v == "Infinite" {
				info.loopCount = 0
				break
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				tb.Fatalf("avifdec repeat count %q", v)
			}
			info.loopCount = n + 1
		case strings.Contains(line, "timescales per second"):
			if _, err := fmt.Sscanf(line, "* %d timescales per second", &timescale); err != nil {
				tb.Fatalf("avifdec timescale %q: %v", line, err)
			}
		case strings.HasPrefix(line, "* Decoded frame"):
			_, rest, _ := strings.Cut(line, "[duration ")
			_, rest, _ = strings.Cut(rest, "(")
			var d uint64
			if _, err := fmt.Sscanf(rest, "%d timescales", &d); err != nil || timescale == 0 {
				tb.Fatalf("avifdec frame %q: %v", line, err)
			}
			info.durations = append(info.durations, time.Duration((d*uint64(time.Second)+timescale/2)/timescale))
		}
	}
	return info
}

// checkAVIFDecode checks that avif.Decode and avif.DecodeConfig return
// for data the image that ycbcr.ToImage converts avifdec's planes to,
// transformed as checkAVIFTransforms checks if the file has
// transformative properties, and its colour model and size, or both the
// UnsupportedError for a file that ToImage does not convert, and that
// avif.DecodeFrameConfig returns the size of avifdec's planes. It also checks that a frame whose
// sequence header asks for film grain applies it, and that the file
// avifenc wrote with tiles has them, so that the variants test what
// they are named for.
func checkAVIFDecode(t *testing.T, data []byte) {
	t.Helper()
	f, d := readAVIFDescription(t, data)
	want, wantErr := planesToImage(t, data, d, f)
	got, err := decodeSafely(avifDecoders[0], data)
	cfg, cfgErr := avif.DecodeConfig(bytes.NewReader(data))
	if wantErr != nil {
		var ue, cue avif.UnsupportedError
		if !errors.As(err, &ue) || !errors.As(cfgErr, &cue) {
			t.Fatalf("Decode: %v, DecodeConfig: %v; want the UnsupportedError for %v", err, cfgErr, wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if cfgErr != nil {
		t.Fatalf("DecodeConfig: %v", cfgErr)
	}
	if len(f.Primary.Transforms) > 0 {
		checkAVIFTransforms(t, data, f, got, want)
	} else if err := sameImage(got, want); err != nil {
		t.Errorf("against avifdec: %v", err)
	}
	if b := got.Bounds(); cfg.Width != b.Dx() || cfg.Height != b.Dy() || cfg.ColorModel != got.ColorModel() {
		t.Errorf("DecodeConfig %d × %d with %v, want %d × %d with the colour model of %T", cfg.Width, cfg.Height, cfg.ColorModel, b.Dx(), b.Dy(), got)
	}
	// The frame of a grid is its tiles together, before they are cropped
	// to its output size.
	fw, fh := want.Bounds().Dx(), want.Bounds().Dy()
	if g := f.Primary.Grid; g != nil {
		fw, fh = g.Columns*int(g.Tiles[0].Width), g.Rows*int(g.Tiles[0].Height)
	}
	if fc, err := avif.DecodeFrameConfig(bytes.NewReader(data)); err != nil || fc.Width != fw || fc.Height != fh || fc.ColorModel != cfg.ColorModel {
		t.Errorf("DecodeFrameConfig %d × %d with %v, %v; want %d × %d with %v", fc.Width, fc.Height, fc.ColorModel, err, fw, fh, cfg.ColorModel)
	}
	m, err := av1.ParseImage(itemData(&f.Primary))
	if err != nil {
		t.Fatal(err)
	}
	if m.Sequence.FilmGrainParamsPresent != m.Header.FilmGrain.ApplyGrain {
		t.Errorf("film_grain_params_present %t, but apply_grain %t", m.Sequence.FilmGrainParamsPresent, m.Header.FilmGrain.ApplyGrain)
	}
	if b := got.Bounds(); b.Dx() > 64 && b.Dy() > 64 && bytes.Contains([]byte(t.Name()), []byte("tiles")) && m.Header.TileInfo.NumTiles() < 2 {
		t.Errorf("%d tiles, want several", m.Header.TileInfo.NumTiles())
	}
}

// avifdecToImage returns the image that ycbcr.ToImage converts the
// planes that avifdec writes for data to, with the colour description
// that ycbcr.Describe chooses for the file.
func avifdecToImage(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	f, d := readAVIFDescription(tb, data)
	m, err := planesToImage(tb, data, d, f)
	if err != nil {
		tb.Fatal(err)
	}
	return m
}

// sameImage reports how got differs from want in type, bounds or the
// 16-bit RGBA of any pixel.
func sameImage(got, want image.Image) error {
	if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", want) {
		return fmt.Errorf("%T, want %T", got, want)
	}
	b := got.Bounds()
	if b != want.Bounds() {
		return fmt.Errorf("bounds %v, want %v", b, want.Bounds())
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := got.At(x, y).RGBA()
			wr, wg, wb, wa := want.At(x, y).RGBA()
			if r != wr || g != wg || bl != wb || a != wa {
				return fmt.Errorf("pixel (%d, %d) is %v, want %v", x, y, got.At(x, y), want.At(x, y))
			}
		}
	}
	return nil
}

// avifTransformVariants are the transformative properties that
// TestAVIFDecodeTransforms has avifenc write, as its options for an
// image of w × h pixels: crops anchored at the top left, which AVIF
// Section 2.2.3 requires, each rotation and mirror, and all three. A
// variant has no options for an image that its crop would leave whole:
// avifdec takes a 'clap' of the whole image to be invalid and then
// applies none of the properties, though HEIF makes it a crop that
// changes nothing.
var avifTransformVariants = []struct {
	name string
	args func(w, h int) []string
}{
	{"crop", func(w, h int) []string { return avifCrop(w, h, max(w-3, 1), h/2+1) }},
	{"irot-1", func(int, int) []string { return []string{"--irot", "1"} }},
	{"irot-2", func(int, int) []string { return []string{"--irot", "2"} }},
	{"irot-3", func(int, int) []string { return []string{"--irot", "3"} }},
	{"imir-0", func(int, int) []string { return []string{"--imir", "0"} }},
	{"imir-1", func(int, int) []string { return []string{"--imir", "1"} }},
	{"crop-irot-imir", func(w, h int) []string {
		c := avifCrop(w, h, max(w-1, 1), max(h-1, 1))
		if c == nil {
			return nil
		}
		return append(c, "--irot", "3", "--imir", "1")
	}},
}

// avifCrop returns the avifenc options of a crop of an image of w × h
// pixels to its top left cw × ch pixels, or nil when that is the whole
// image.
func avifCrop(w, h, cw, ch int) []string {
	if cw == w && ch == h {
		return nil
	}
	return []string{"--crop", fmt.Sprintf("0,0,%d,%d", cw, ch)}
}

// TestAVIFDecodeTransforms has avifenc write the corpus in 8-bit 4:2:0
// with each of avifTransformVariants, and in 10-bit 4:2:0 and 8-bit
// monochrome with some of them, and checks each file as
// checkAVIFDecode does: avif.Decode must apply the properties as
// avifdec does when it writes a PNG file. A crop that avifenc writes at
// another origin, without the un-cropped image as another item, must
// return a FormatError from Decode and DecodeConfig.
func TestAVIFDecodeTransforms(t *testing.T) {
	formats := []struct {
		name string
		args []string
		all  bool
	}{
		{"8-bit-420", []string{"-d", "8", "-y", "420"}, true},
		{"8-bit-422", []string{"-d", "8", "-y", "422"}, true},
		{"8-bit-444", []string{"-d", "8", "-y", "444"}, false},
		{"10-bit-420", []string{"-d", "10", "-y", "420"}, false},
		{"12-bit-422", []string{"-d", "12", "-y", "422"}, false},
		{"8-bit-mono", []string{"-d", "8", "-y", "400"}, false},
	}
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		w, h := b.Dx(), b.Dy()
		for _, fm := range formats {
			for _, v := range avifTransformVariants {
				if !fm.all && v.name != "irot-1" && v.name != "crop-irot-imir" {
					continue
				}
				t.Run(c.Name+"/"+fm.name+"/"+v.name, func(t *testing.T) {
					opts := v.args(w, h)
					if opts == nil {
						t.Skip("the crop leaves the image whole")
					}
					args := append([]string{"-q", "75", "--qalpha", "75", "-s", "10"}, fm.args...)
					checkAVIFDecode(t, avifencEncode(t, c.Image, append(args, opts...)...))
				})
			}
		}
		if w < 2 || h < 2 {
			continue
		}
		t.Run(c.Name+"/crop-not-anchored", func(t *testing.T) {
			data := avifencEncode(t, c.Image, "-q", "75", "-s", "10", "-y", "420", "--crop", fmt.Sprintf("1,1,%d,%d", w-1, h-1))
			var fe, cfe avif.FormatError
			_, err := avif.Decode(bytes.NewReader(data))
			_, cfgErr := avif.DecodeConfig(bytes.NewReader(data))
			if !errors.As(err, &fe) || !errors.As(cfgErr, &cfe) {
				t.Errorf("Decode: %v, DecodeConfig: %v; want a FormatError", err, cfgErr)
			}
		})
	}
}

// checkAVIFTransforms checks that got, which avif.Decode returned for
// data, a file f with transformative properties, is want, the image
// that ycbcr.ToImage converts avifdec's planes of the frame to,
// transformed as avifTransformRef places it: of the type of want, with
// its pixels, and for Y′CbCr, still subsampled exactly where each
// block of pixels that one chroma sample covers comes from one chroma
// sample of the frame, as avifTransform.checkRatio checks, and 4:4:4
// otherwise. It first checks the model against avifdec, which applies
// the properties when it writes a PNG file but not a Y4M file: the PNG
// file avifdec writes for data must be the one it writes for f without
// its properties, placed as the model places it. That check is left out
// for a grid, which heif.Write does not write, and whose properties the
// model places as those of any other image item.
func checkAVIFTransforms(t *testing.T, data []byte, f *heif.File, got, want image.Image) {
	t.Helper()
	ref := avifTransformRef(t, f)
	if f.Primary.Grid == nil {
		checkAVIFTransformRef(t, data, f, ref)
	}
	if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", want) {
		t.Errorf("%T, want %T", got, want)
	}
	if err := sameImage(rgba64(got), ref.apply(want)); err != nil {
		t.Errorf("against avifdec: %v", err)
	}
	var in, out image.YCbCrSubsampleRatio
	switch m := got.(type) {
	case *image.YCbCr:
		in, out = want.(*image.YCbCr).SubsampleRatio, m.SubsampleRatio
	case *image.NYCbCrA:
		in, out = want.(*image.NYCbCrA).SubsampleRatio, m.SubsampleRatio
	default:
		return
	}
	if err := ref.checkRatio(in, out); err != nil {
		t.Errorf("%T: %v", got, err)
	}
}

// checkAVIFTransformRef checks ref, the model of the transformative
// properties of f, against avifdec: the PNG file avifdec writes for data
// must be the one it writes for f without its properties, placed as ref
// places it.
func checkAVIFTransformRef(t *testing.T, data []byte, f *heif.File, ref avifTransform) {
	t.Helper()
	plain := *f
	plain.Primary.Transforms = nil
	if plain.Alpha != nil {
		a := *plain.Alpha
		a.Transforms = nil
		plain.Alpha = &a
	}
	var buf bytes.Buffer
	if err := heif.Write(&buf, &plain); err != nil {
		t.Fatal(err)
	}
	if err := sameImage(rgba64(avifdecDecode(t, data)), ref.apply(avifdecDecode(t, buf.Bytes()))); err != nil {
		t.Fatalf("model against avifdec: %v", err)
	}
}

// avifTransform is a plain model of the transformative properties of an
// image: the size of the image they output, and for each of its pixels
// the pixel of the frame it comes from, found by applying each property
// in turn as its definition reads.
type avifTransform struct {
	w, h int
	at   func(x, y int) (int, int)
}

// avifTransformRef returns the model of the transformative properties of
// the primary item of f, in their order of association: a 'clap' crops
// to its clean aperture, whose centre is the centre of the image moved
// by its offsets (ISO/IEC 14496-12, CleanApertureBox); an 'irot' turns
// the image anticlockwise by its angle; and an 'imir' exchanges the top
// and bottom of the image for axis 0 and its left and right for axis 1
// (ISO/IEC 23008-12:2022, Section 6.5.12).
func avifTransformRef(tb testing.TB, f *heif.File) avifTransform {
	tb.Helper()
	r := avifTransform{int(f.Primary.Width), int(f.Primary.Height), func(x, y int) (int, int) { return x, y }}
	for _, t := range f.Primary.Transforms {
		prev := r
		switch t.Kind {
		case heif.CleanApertureTransform:
			a := t.Aperture
			cw := big.NewRat(int64(a.WidthN), int64(a.WidthD))
			ch := big.NewRat(int64(a.HeightN), int64(a.HeightD))
			edge := func(n int32, d uint32, size int, clean *big.Rat) int {
				e := new(big.Rat).Sub(big.NewRat(int64(size), 1), clean)
				e.Quo(e, big.NewRat(2, 1)).Add(e, big.NewRat(int64(n), int64(d)))
				if !e.IsInt() || !cw.IsInt() || !ch.IsInt() {
					tb.Fatalf("'clap' %+v is not of whole pixels", a)
				}
				return int(e.Num().Int64())
			}
			x0, y0 := edge(a.HorizOffN, a.HorizOffD, prev.w, cw), edge(a.VertOffN, a.VertOffD, prev.h, ch)
			r = avifTransform{int(cw.Num().Int64()), int(ch.Num().Int64()), func(x, y int) (int, int) { return prev.at(x0+x, y0+y) }}
		case heif.RotationTransform:
			for range t.Angle {
				p := r
				r = avifTransform{p.h, p.w, func(x, y int) (int, int) { return p.at(p.w-1-y, x) }}
			}
		case heif.MirrorTransform:
			if t.Axis == 0 {
				r.at = func(x, y int) (int, int) { return prev.at(x, prev.h-1-y) }
			} else {
				r.at = func(x, y int) (int, int) { return prev.at(prev.w-1-x, y) }
			}
		}
	}
	return r
}

// apply returns src placed as the model places it, as an *image.RGBA64
// of its 16-bit RGBA.
func (r avifTransform) apply(src image.Image) *image.RGBA64 {
	out := image.NewRGBA64(image.Rect(0, 0, r.w, r.h))
	for y := range r.h {
		for x := range r.w {
			out.Set(x, y, src.At(r.at(x, y)))
		}
	}
	return out
}

// subsampled reports whether the pixels of the image that one chroma
// sample of the ratio out covers, from the top left, all take their
// chroma from one chroma sample of a frame of the ratio in, by trying
// every pixel.
func (r avifTransform) subsampled(in, out image.YCbCrSubsampleRatio) bool {
	ix, iy := ratioShifts(in)
	ox, oy := ratioShifts(out)
	blocks := make(map[image.Point]image.Point)
	for y := range r.h {
		for x := range r.w {
			sx, sy := r.at(x, y)
			b, s := image.Pt(x>>ox, y>>oy), image.Pt(sx>>ix, sy>>iy)
			if c, ok := blocks[b]; ok && c != s {
				return false
			}
			blocks[b] = s
		}
	}
	return true
}

// ratioShifts returns the shifts from a luma position to the chroma
// sample that covers it, for the subsampling ratio r.
func ratioShifts(r image.YCbCrSubsampleRatio) (x, y int) {
	switch r {
	case image.YCbCrSubsampleRatio420:
		return 1, 1
	case image.YCbCrSubsampleRatio422:
		return 1, 0
	case image.YCbCrSubsampleRatio440:
		return 0, 1
	}
	return 0, 0
}

// checkRatio reports how out, the subsampling ratio of the image that
// ref places from a frame of the ratio in, is not the one that keeps
// the chroma as it is: out must keep the chroma aligned, subsample as
// many axes as in does, and be 4:4:4 only when no ratio that does is
// aligned, leaving out a ratio that subsamples an axis one pixel long,
// which holds no fewer chroma samples than 4:4:4.
func (r avifTransform) checkRatio(in, out image.YCbCrSubsampleRatio) error {
	axes := func(r image.YCbCrSubsampleRatio) int { x, y := ratioShifts(r); return x + y }
	if !r.subsampled(in, out) {
		return fmt.Errorf("%v chroma is not aligned with the %v chroma of the frame", out, in)
	}
	if axes(out) == axes(in) {
		return nil
	}
	if out != image.YCbCrSubsampleRatio444 {
		return fmt.Errorf("%v from %v", out, in)
	}
	for _, c := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio440} {
		x, y := ratioShifts(c)
		if x == 1 && r.w == 1 || y == 1 && r.h == 1 {
			continue
		}
		if axes(c) == axes(in) && r.subsampled(in, c) {
			return fmt.Errorf("4:4:4 where %v chroma stays aligned", c)
		}
	}
	return nil
}

// rgba64 returns the 16-bit RGBA of the pixels of m as an
// *image.RGBA64.
func rgba64(m image.Image) *image.RGBA64 {
	b := m.Bounds()
	out := image.NewRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.Set(x, y, m.At(x, y))
		}
	}
	return out
}

// TestAVIFDecodeAllMetadata checks that avif.DecodeAll reads, byte for
// byte, the ICC profile, Exif and XMP that avifenc stores in the files it
// writes from an opaque image and from one with alpha: the ICC profile in
// a 'colr' property of type 'prof', and the Exif and XMP in items that
// describe the primary item. avifenc keeps the "Exif\x00\x00" identifier
// that a JPEG APP1 segment puts before the TIFF header, and points past it
// with exif_tiff_header_offset, so DecodeAll must return the Exif without
// it. DecodeAll must return the image that avif.Decode returns as its one
// frame, and no metadata for a file that avifenc wrote without any.
func TestAVIFDecodeAllMetadata(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Name != "odd-17x13" && c.Name != "alpha-ramp" {
			continue
		}
		for _, tc := range []struct {
			name           string
			icc, exif, xmp []byte
			exifFile       []byte
		}{
			{"all", webpTestICCProfile, webpTestExif, webpTestXMP, webpTestExif},
			{"Exif identifier", nil, webpTestExif, nil, append([]byte("Exif\x00\x00"), webpTestExif...)},
			{"none", nil, nil, nil, nil},
		} {
			t.Run(c.Name+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				writeInputPNG(t, dir, "in.png", c.Image)
				args := []string{"-s", "8", "-q", "60", "-y", "420"}
				for _, md := range []struct {
					flag, name string
					data       []byte
				}{{"--icc", "icc.bin", tc.icc}, {"--exif", "exif.bin", tc.exifFile}, {"--xmp", "xmp.xml", tc.xmp}} {
					if md.data != nil {
						writeFile(t, dir, md.name, md.data)
						args = append(args, md.flag, md.name)
					}
				}
				avifenc.run(t, dir, append(args, "in.png", "out.avif")...)
				data := readFile(t, filepath.Join(dir, "out.avif"))
				a, err := avif.DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(a.ICCProfile, tc.icc) || !bytes.Equal(a.Exif, tc.exif) || !bytes.Equal(a.XMP, tc.xmp) {
					t.Errorf("DecodeAll returned the ICC profile %q, Exif %q and XMP %q, want %q, %q and %q",
						a.ICCProfile, a.Exif, a.XMP, tc.icc, tc.exif, tc.xmp)
				}
				m, err := avif.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if len(a.Frames) != 1 {
					t.Fatalf("DecodeAll returned %d frames, want 1", len(a.Frames))
				}
				if err := sameImage(a.Frames[0].Image, m); err != nil {
					t.Errorf("DecodeAll against Decode: %v", err)
				}
			})
		}
	}
}
