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
	"image/color"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// ycbcrDecodeVariants are the avifenc settings that TestYCbCrDecodeAvifdec
// encodes the corpus with: 8, 10 and 12 bits, 4:2:0, 4:2:2, 4:4:4 and
// monochrome, each matrix that ycbcr.ToImage converts with, including an
// unspecified one and the identity matrix of 4:4:4, both ranges, and
// premultiplied alpha. Each is lossy, so that the
// decoded colours include some outside the RGB cube and, with
// premultiplied alpha, some above alpha.
var ycbcrDecodeVariants = []struct {
	name          string
	args          []string
	depth         int
	premultiplied bool
}{
	{"8-bit-bt601-full", []string{"-d", "8", "-y", "420", "--cicp", "1/13/6", "-r", "full"}, 8, false},
	{"8-bit-unspecified-full", []string{"-d", "8", "-y", "420", "--cicp", "2/2/2", "-r", "full"}, 8, false},
	{"8-bit-bt709-limited", []string{"-d", "8", "-y", "420", "--cicp", "1/13/1", "-r", "limited"}, 8, false},
	{"8-bit-bt2020-full", []string{"-d", "8", "-y", "420", "--cicp", "9/14/9", "-r", "full"}, 8, false},
	{"8-bit-mono-limited", []string{"-d", "8", "-y", "400", "--cicp", "1/13/1", "-r", "limited"}, 8, false},
	{"10-bit-bt709-full", []string{"-d", "10", "-y", "420", "--cicp", "1/13/1", "-r", "full"}, 10, false},
	{"10-bit-bt2020-limited", []string{"-d", "10", "-y", "420", "--cicp", "9/14/9", "-r", "limited"}, 10, false},
	{"10-bit-mono-full", []string{"-d", "10", "-y", "400", "--cicp", "1/13/6", "-r", "full"}, 10, false},
	{"8-bit-premultiplied-bt601-full", []string{"-d", "8", "-y", "420", "--cicp", "1/13/6", "-r", "full", "--premultiply"}, 8, true},
	{"10-bit-premultiplied-bt709-limited", []string{"-d", "10", "-y", "420", "--cicp", "1/13/1", "-r", "limited", "--premultiply"}, 10, true},
	{"8-bit-422-bt601-full", []string{"-d", "8", "-y", "422", "--cicp", "1/13/6", "-r", "full"}, 8, false},
	{"8-bit-444-bt601-full", []string{"-d", "8", "-y", "444", "--cicp", "1/13/6", "-r", "full"}, 8, false},
	{"8-bit-444-bt709-limited", []string{"-d", "8", "-y", "444", "--cicp", "1/13/1", "-r", "limited"}, 8, false},
	{"8-bit-444-identity-full", []string{"-d", "8", "-y", "444", "--cicp", "1/13/0", "-r", "full"}, 8, false},
	{"10-bit-422-bt2020-limited", []string{"-d", "10", "-y", "422", "--cicp", "9/14/9", "-r", "limited"}, 10, false},
	{"10-bit-444-identity-limited", []string{"-d", "10", "-y", "444", "--cicp", "1/13/0", "-r", "limited"}, 10, false},
	{"12-bit-bt709-full", []string{"-d", "12", "-y", "420", "--cicp", "1/13/1", "-r", "full"}, 12, false},
	{"12-bit-422-bt601-limited", []string{"-d", "12", "-y", "422", "--cicp", "1/13/6", "-r", "limited"}, 12, false},
	{"12-bit-444-bt2020-full", []string{"-d", "12", "-y", "444", "--cicp", "9/14/9", "-r", "full"}, 12, false},
	{"12-bit-444-identity-full", []string{"-d", "12", "-y", "444", "--cicp", "1/13/0", "-r", "full"}, 12, false},
	{"12-bit-mono-limited", []string{"-d", "12", "-y", "400", "--cicp", "1/13/1", "-r", "limited"}, 12, false},
	{"8-bit-444-premultiplied-bt601-full", []string{"-d", "8", "-y", "444", "--cicp", "1/13/6", "-r", "full", "--premultiply"}, 8, true},
	{"12-bit-422-premultiplied-bt709-full", []string{"-d", "12", "-y", "422", "--cicp", "1/13/1", "-r", "full", "--premultiply"}, 12, true},
}

// TestYCbCrDecodeAvifdec encodes the corpus with avifenc in each of
// ycbcrDecodeVariants, and converts the planes that avifdec writes as
// Y4M with ycbcr.ToImage, with the colour description that
// ycbcr.Describe takes from the file and the alpha image that avifdec
// writes with its RGB. The result must agree with the 16-bit RGB that
// avifdec writes, upsampling chroma by its nearest sample as ToImage
// does, within maxDecodeDistance.
func TestYCbCrDecodeAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		opaque := isOpaque(c.Image)
		for _, v := range ycbcrDecodeVariants {
			if v.premultiplied && opaque {
				continue
			}
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				data := avifencEncode(t, c.Image, append([]string{"-q", "75", "--qalpha", "75", "-s", "10"}, v.args...)...)
				f, d := readAVIFDescription(t, data)
				if f.Premultiplied != v.premultiplied {
					t.Fatalf("premultiplied %t, want %t", f.Premultiplied, v.premultiplied)
				}
				if (f.Alpha != nil) == opaque {
					t.Fatalf("alpha image %t for an image that is opaque %t", f.Alpha != nil, opaque)
				}
				got, want := decodeWithToImage(t, data, d, f)
				if d := rgbDistance(got, want, f.Premultiplied); d > maxDecodeDistance(v.depth) {
					t.Errorf("%T against avifdec: %d/65535 at most, want %d", got, d, maxDecodeDistance(v.depth))
				}
			})
		}
	}
}

// TestYCbCrDescribeAvifdec rewrites the 'colr' box of a file that
// avifenc writes, so that it disagrees with the sequence header or is
// absent, and checks that ycbcr.Describe chooses the colour description
// that avifdec converts with.
func TestYCbCrDescribeAvifdec(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			src = c.Image
		}
	}
	data := avifencEncode(t, src, "-q", "75", "-s", "10", "-d", "8", "-y", "420", "--cicp", "1/13/1", "-r", "limited")
	for _, tc := range []struct {
		name string
		colr *heif.NCLX
	}{
		{"colr-bt601-full", &heif.NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true}},
		{"colr-bt2020-limited", &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 14, MatrixCoefficients: 9}},
		{"no-colr", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := heif.Read(bytes.NewReader(data), heif.WithData)
			if err != nil {
				t.Fatal(err)
			}
			f.Primary.Color = tc.colr
			var buf bytes.Buffer
			if err := heif.Write(&buf, f); err != nil {
				t.Fatal(err)
			}
			rewritten := buf.Bytes()
			f, d := readAVIFDescription(t, rewritten)
			want := ycbcr.Description{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 1}
			if tc.colr != nil {
				want = ycbcr.Description{ColourPrimaries: tc.colr.ColourPrimaries, TransferCharacteristics: tc.colr.TransferCharacteristics, MatrixCoefficients: tc.colr.MatrixCoefficients, FullRange: tc.colr.FullRange}
			}
			if d != want {
				t.Fatalf("description %+v, want %+v", d, want)
			}
			got, ref := decodeWithToImage(t, rewritten, d, f)
			if dist := rgbDistance(got, ref, false); dist > maxDecodeDistance(8) {
				t.Errorf("against avifdec: %d/65535 at most, want %d", dist, maxDecodeDistance(8))
			}
		})
	}
}

// maxDecodeDistance is how far, in units of 1/65535, the colour and
// alpha of ycbcr.ToImage may be from avifdec's for samples of depth
// bits. avifdec writes 16-bit PNG files, for which libavif converts
// 8-bit samples as well with its own arithmetic: at 8 bits it converts
// with libyuv in fixed point, whose BT.709 conversion is up to 10/255
// off in blue, and writes a monochrome image in the limited range
// without converting its samples at all.
//
// With libavif 1.4.2, the 16-bit values agree with the exact ones
// within 2/65535, and the 8-bit values of ToImage are thus within half
// a step, 128.5/65535, of avifdec's. image/color converts the samples
// of an *image.YCbCr or *image.NYCbCrA in fixed point, which adds up to
// 0.2/255, so the colour of those types is within 179/65535. The 10-bit
// values are within 2/65535, as are the premultiplied ones, which the
// comparison multiplies by alpha again after avifdec has divided them.
func maxDecodeDistance(depth int) int {
	if depth > 8 {
		return maxDecodeDistance10
	}
	return maxDecodeDistance8
}

const (
	maxDecodeDistance8  = 192 // 0.75/255
	maxDecodeDistance10 = 3
)

// readAVIFDescription reads the file data and returns it with the colour
// description that ycbcr.Describe chooses from its 'colr' box and the
// sequence header of its primary item. It checks that the alpha image,
// if there is one, has the full range that AVIF Section 4.1 requires.
func readAVIFDescription(tb testing.TB, data []byte) (*heif.File, ycbcr.Description) {
	tb.Helper()
	f, err := heif.Read(bytes.NewReader(data), heif.WithData)
	if err != nil {
		tb.Fatal(err)
	}
	seq := sequenceHeader(tb, itemData(&f.Primary))
	cc := seq.ColorConfig
	var colr *ycbcr.Description
	if n := f.Primary.Color; n != nil {
		colr = &ycbcr.Description{ColourPrimaries: n.ColourPrimaries, TransferCharacteristics: n.TransferCharacteristics, MatrixCoefficients: n.MatrixCoefficients, FullRange: n.FullRange}
	}
	d := ycbcr.Describe(ycbcr.Description{
		ColourPrimaries:         uint16(cc.ColorPrimaries),
		TransferCharacteristics: uint16(cc.TransferCharacteristics),
		MatrixCoefficients:      uint16(cc.MatrixCoefficients),
		FullRange:               cc.ColorRange,
	}, colr)
	if f.Alpha != nil && !sequenceHeader(tb, itemData(f.Alpha)).ColorConfig.ColorRange {
		tb.Fatal("alpha image in the limited range")
	}
	return f, d
}

// itemData returns the AV1 data of the image item m, or of the first
// tile of a grid, whose sequence header every tile shares the colour
// configuration of.
func itemData(m *heif.Image) []byte {
	if m.Grid != nil {
		return m.Grid.Tiles[0].Data
	}
	return m.Data
}

// sequenceHeader returns the sequence header in the OBUs of an AV1
// image item.
func sequenceHeader(tb testing.TB, data []byte) *av1.SequenceHeader {
	tb.Helper()
	for len(data) > 0 {
		o, n, err := av1.ReadOBU(data)
		if err != nil {
			tb.Fatal(err)
		}
		data = data[n:]
		if o.Header.Type == av1.OBUSequenceHeader {
			s, err := av1.ParseSequenceHeader(o.Payload)
			if err != nil {
				tb.Fatal(err)
			}
			return s
		}
	}
	tb.Fatal("no sequence header")
	return nil
}

// decodeWithToImage converts the planes that avifdec writes for data as
// Y4M by ycbcr.ToImage with the description d, and returns the result
// with the 16-bit PNG that avifdec writes, upsampling chroma by the
// nearest sample. The samples of the alpha image are those that avifdec
// writes as Y4M for a file whose primary item is the alpha image, so
// that they do not come from the RGB they are compared with.
func decodeWithToImage(tb testing.TB, data []byte, d ycbcr.Description, f *heif.File) (got, want image.Image) {
	tb.Helper()
	got, err := planesToImage(tb, data, d, f)
	if err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	avifdec.run(tb, dir, "-d", "16", "-u", "nearest", "in.avif", "out.png")
	return got, readPNG(tb, filepath.Join(dir, "out.png"))
}

// planesToImage converts the planes that avifdec writes for data as Y4M
// by ycbcr.ToImage with the description d, with the samples of the
// alpha image of f that avifdec writes as Y4M for a file whose primary
// item is the alpha image, and returns the error of ToImage.
func planesToImage(tb testing.TB, data []byte, d ycbcr.Description, f *heif.File) (image.Image, error) {
	tb.Helper()
	return planesTo(tb, ycbcr.ToImage, data, d, f)
}

// planesTo converts the planes that avifdec writes for data, with those
// of the alpha image of f, as planesToImage does, by toImage, which is
// ycbcr.ToImage or ycbcr.ToHDRImage.
func planesTo(tb testing.TB, toImage func(*ycbcr.Planes, ycbcr.Description, *ycbcr.Planes, bool) (image.Image, error), data []byte, d ycbcr.Description, f *heif.File) (image.Image, error) {
	tb.Helper()
	depth := f.Primary.Config.BitDepth()
	p := avifdecPlanes(tb, data)
	if p.BitDepth != depth {
		tb.Fatalf("Y4M of %d bits, want %d", p.BitDepth, depth)
	}
	var alpha *ycbcr.Planes
	if f.Alpha != nil {
		alpha = avifdecItemPlanes(tb, f.Alpha)
	}
	return toImage(p, d, alpha, f.Premultiplied)
}

// avifdecItemPlanes returns the planes that avifdec writes as Y4M for a
// file whose primary item is the image item m. For a grid, which
// heif.Write does not write, they are those of each tile, laid out row by
// row and cropped to the output size of the grid (ISO/IEC 23008-12,
// Section 6.6.2.3); TestAVIFDecodeGrid checks that layout, which
// avif.Decode shares between the colour and the alpha image, against
// avifdec's own for the colour image.
func avifdecItemPlanes(tb testing.TB, m *heif.Image) *ycbcr.Planes {
	tb.Helper()
	if m.Grid == nil {
		var buf bytes.Buffer
		if err := heif.Write(&buf, &heif.File{Primary: *m}); err != nil {
			tb.Fatal(err)
		}
		return avifdecPlanes(tb, buf.Bytes())
	}
	var out *ycbcr.Planes
	for i := range m.Grid.Tiles {
		p := avifdecItemPlanes(tb, &m.Grid.Tiles[i])
		if out == nil {
			if !p.Monochrome {
				tb.Fatal("a grid alpha image that is not monochrome")
			}
			w, h := int(m.Width), int(m.Height)
			out = &ycbcr.Planes{
				Width: w, Height: h, BitDepth: p.BitDepth, Monochrome: true, SubsamplingX: true, SubsamplingY: true,
				Y: make([]uint16, w*h), YStride: w,
			}
		}
		x0, y0 := i%m.Grid.Columns*p.Width, i/m.Grid.Columns*p.Height
		for y := y0; y < min(y0+p.Height, out.Height); y++ {
			for x := x0; x < min(x0+p.Width, out.Width); x++ {
				out.Y[y*out.YStride+x] = p.Y[(y-y0)*p.YStride+x-x0]
			}
		}
	}
	return out
}

// avifdecPlanes returns the planes that avifdec writes for data as Y4M.
func avifdecPlanes(tb testing.TB, data []byte) *ycbcr.Planes {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	avifdec.run(tb, dir, "in.avif", "out.y4m")
	return readY4MPlanes(tb, readFile(tb, filepath.Join(dir, "out.y4m")))
}

// y4mColorSpaces are the values of the C parameter of a Y4M header
// that avifdec writes, by the format of the planes they describe. For
// 8-bit 4:4:4 with alpha it writes "444alpha", with the alpha plane
// after the chroma planes.
var y4mColorSpaces = map[string]struct {
	depth                 int
	mono, ssX, ssY, alpha bool
}{
	"444alpha": {8, false, false, false, true},
	"mono":     {8, true, true, true, false}, "mono10": {10, true, true, true, false}, "mono12": {12, true, true, true, false},
	"420jpeg": {8, false, true, true, false}, "420": {8, false, true, true, false}, "420p10": {10, false, true, true, false}, "420p12": {12, false, true, true, false},
	"422": {8, false, true, false, false}, "422p10": {10, false, true, false, false}, "422p12": {12, false, true, false, false},
	"444": {8, false, false, false, false}, "444p10": {10, false, false, false, false}, "444p12": {12, false, false, false, false},
}

// readY4MPlanes parses the single frame of a Y4M file that avifdec
// writes, 4:2:0, 4:2:2, 4:4:4 or monochrome, of 8, 10 or 12 bits.
func readY4MPlanes(tb testing.TB, raw []byte) *ycbcr.Planes {
	tb.Helper()
	header, rest, ok := bytes.Cut(raw, []byte("\n"))
	frame, pix, ok2 := bytes.Cut(rest, []byte("\n"))
	if !ok || !ok2 || !bytes.HasPrefix(header, []byte("YUV4MPEG2 ")) || !bytes.HasPrefix(frame, []byte("FRAME")) {
		tb.Fatalf("avifdec wrote no Y4M frame: %q", raw[:min(len(raw), 80)])
	}
	p := &ycbcr.Planes{BitDepth: 8, SubsamplingX: true, SubsamplingY: true}
	// The alpha plane of "444alpha", which is left out: the alpha image
	// is read from the alpha item.
	alphaPlane := false
	for _, f := range strings.Fields(string(header))[1:] {
		var err error
		switch f[0] {
		case 'W':
			p.Width, err = strconv.Atoi(f[1:])
		case 'H':
			p.Height, err = strconv.Atoi(f[1:])
		case 'C':
			c, ok := y4mColorSpaces[f[1:]]
			if !ok {
				tb.Fatalf("Y4M colour space %s, want 4:2:0, 4:2:2, 4:4:4 or monochrome of 8, 10 or 12 bits", f)
			}
			p.BitDepth, p.Monochrome, p.SubsamplingX, p.SubsamplingY = c.depth, c.mono, c.ssX, c.ssY
			alphaPlane = c.alpha
		}
		if err != nil {
			tb.Fatalf("Y4M header %q: %v", header, err)
		}
	}
	w, h := p.Width, p.Height
	cw, ch := w, h
	if p.SubsamplingX {
		cw = (w + 1) / 2
	}
	if p.SubsamplingY {
		ch = (h + 1) / 2
	}
	n := w * h
	if !p.Monochrome {
		n += 2 * cw * ch
	}
	bps := 1
	if p.BitDepth > 8 {
		bps = 2
	}
	if alphaPlane {
		if len(pix) != (n+w*h)*bps {
			tb.Fatalf("Y4M frame of %d bytes, want %d", len(pix), (n+w*h)*bps)
		}
		pix = pix[:n*bps]
	}
	if len(pix) != n*bps {
		tb.Fatalf("Y4M frame of %d bytes, want %d", len(pix), n*bps)
	}
	s := make([]uint16, n)
	for i := range s {
		if bps == 2 {
			s[i] = uint16(pix[2*i]) | uint16(pix[2*i+1])<<8
		} else {
			s[i] = uint16(pix[i])
		}
	}
	p.Y, p.YStride = s[:w*h], w
	if !p.Monochrome {
		p.Cb, p.Cr, p.CStride = s[w*h:w*h+cw*ch], s[w*h+cw*ch:], cw
	}
	return p
}

// rgbDistance returns the largest difference, in units of 1/65535, between
// the colour and alpha of got and want, two images of the same size.
// Straight colour is compared where alpha is not 0, and premultiplied
// colour everywhere, since avifdec divides premultiplied colour by alpha
// to write it, which magnifies its rounding where alpha is small.
func rgbDistance(got, want image.Image, premultiplied bool) int {
	gb, wb := got.Bounds(), want.Bounds()
	if gb.Size() != wb.Size() {
		return 0x10000
	}
	d := 0
	for y := range gb.Dy() {
		for x := range gb.Dx() {
			gc, wc := got.At(gb.Min.X+x, gb.Min.Y+y), want.At(wb.Min.X+x, wb.Min.Y+y)
			var g, w [4]int
			if premultiplied {
				r, gg, b, a := gc.RGBA()
				g = [4]int{int(r), int(gg), int(b), int(a)}
				r, gg, b, a = wc.RGBA()
				w = [4]int{int(r), int(gg), int(b), int(a)}
			} else {
				g, w = straight16(gc), straight16(wc)
			}
			if !premultiplied && g[3] == 0 && w[3] == 0 {
				continue
			}
			for i := range g {
				d = max(d, absDiffInt(g[i], w[i]))
			}
		}
	}
	return d
}

// straight16 returns the straight colour and alpha of c, each from 0 to
// 0xffff, reading those of the non-premultiplied types as they are.
func straight16(c color.Color) [4]int {
	switch c := c.(type) {
	case color.NRGBA:
		return [4]int{int(c.R) * 0x101, int(c.G) * 0x101, int(c.B) * 0x101, int(c.A) * 0x101}
	case color.NRGBA64:
		return [4]int{int(c.R), int(c.G), int(c.B), int(c.A)}
	case color.NYCbCrA:
		r, g, b, _ := c.YCbCr.RGBA()
		return [4]int{int(r), int(g), int(b), int(c.A) * 0x101}
	}
	r, g, b, a := c.RGBA()
	switch a {
	case 0:
		return [4]int{}
	case 0xffff:
		return [4]int{int(r), int(g), int(b), 0xffff}
	}
	return [4]int{int(r * 0xffff / a), int(g * 0xffff / a), int(b * 0xffff / a), int(a)}
}

// isOpaque reports whether every pixel of m is opaque.
func isOpaque(m image.Image) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}
