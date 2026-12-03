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
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
)

// jxlVarDCTCases are the options of cjxl for the lossy VarDCT frames
// that the tests decode: distances from 0.5 to 6, efforts from 3 to 9,
// and the HF coefficients in several passes. Patches, which the package
// does not decode yet, are turned off.
var jxlVarDCTCases = []struct {
	name string
	opts []string
}{
	{"d1", []string{"-d", "1"}},
	{"d0.5", []string{"-d", "0.5"}},
	{"d3", []string{"-d", "3"}},
	{"d6", []string{"-d", "6"}},
	{"e3", []string{"-d", "1", "-e", "3"}},
	{"e9", []string{"-d", "1", "-e", "9"}},
	{"progressive-ac", []string{"-d", "1", "--progressive_ac"}},
	{"qprogressive-ac", []string{"-d", "1", "--qprogressive_ac"}},
	{"progressive-ac-d3-e9", []string{"-d", "3", "-e", "9", "--progressive_ac"}},
}

// jxlVarDCTImages returns the corpus images and a photograph of 2,400 ×
// 64 pixels, three copies of the top of the photograph of the corpus
// side by side, so that its frame has two LF groups across.
func jxlVarDCTImages() []imagetest.Case {
	cs := imagetest.Corpus()
	castle := cs[0].Image
	b := castle.Bounds()
	wide := image.NewNRGBA(image.Rect(0, 0, 2400, 64))
	for x := 0; x < 2400; x += b.Dx() {
		draw.Draw(wide, image.Rect(x, 0, x+b.Dx(), 64), castle, b.Min, draw.Src)
	}
	return append(cs, imagetest.Case{Name: "photo-wide", Image: wide})
}

// TestJXLVarDCTLFCjxl decodes the LF of the lossy VarDCT frames that
// cjxl writes from the corpus images with jxl.DecodeLF: the LF image of
// each block must be the mean of the source image over the block,
// converted to XYB, within the tolerances of checkLFImage, and the
// varblocks must cover each block once.
func TestJXLVarDCTLFCjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			// A greyscale image as a greyscale PNG file, which cjxl codes
			// with a greyscale colour encoding.
			in := jxlModularInput(t, c.Image, false)
			src, err := png.Decode(bytes.NewReader(in))
			if err != nil {
				t.Fatal(err)
			}
			want := blockXYB(src)
			for _, vc := range jxlVarDCTCases {
				t.Run(vc.name, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, append([]string{"--patches=0"}, vc.opts...)...)
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					if fr.Header.Encoding != jxl.VarDCT {
						t.Fatalf("cjxl wrote a frame of encoding %d", fr.Header.Encoding)
					}
					lf, err := jxl.DecodeLF(p.codestream, p.headers, fr)
					if err != nil {
						t.Fatal(err)
					}
					if err := checkVarblocks(lf, fr); err != nil {
						t.Error(err)
					}
					checkLFImage(t, lf, want)
				})
			}
		})
	}
}

// blockMeans holds, for each 8×8 block of an image, the mean of its
// pixels in XYB, or NaN for a block with a pixel that is not opaque,
// whose colour the encoder may change.
type blockMeans struct {
	blocksX, blocksY int
	xyb              [3][]float64
}

// blockXYB returns the means of m over each 8×8 block, with its last
// column and row repeated up to a multiple of 8, as libjxl's encoder
// pads an image (PadImageToBlockMultipleInPlace in
// lib/jxl/enc_xyb.cc).
func blockXYB(m image.Image) *blockMeans {
	b := m.Bounds()
	bm := &blockMeans{blocksX: (b.Dx() + 7) / 8, blocksY: (b.Dy() + 7) / 8}
	n := bm.blocksX * bm.blocksY
	for c := range bm.xyb {
		bm.xyb[c] = make([]float64, n)
	}
	for by := range bm.blocksY {
		for bx := range bm.blocksX {
			var sum [3]float64
			opaque := true
			for y := by * 8; y < by*8+8; y++ {
				for x := bx * 8; x < bx*8+8; x++ {
					p := color.NRGBAModel.Convert(m.At(b.Min.X+min(x, b.Dx()-1), b.Min.Y+min(y, b.Dy()-1))).(color.NRGBA)
					if p.A != 0xff {
						opaque = false
					}
					v := toXYB(p)
					for c := range sum {
						sum[c] += v[c]
					}
				}
			}
			for c := range sum {
				bm.xyb[c][by*bm.blocksX+bx] = sum[c] / 64
				if !opaque {
					bm.xyb[c][by*bm.blocksX+bx] = math.NaN()
				}
			}
		}
	}
	return bm
}

// toXYB converts an sRGB colour to XYB, as libjxl's encoder does for an
// image whose intensity target is 255 nits (LinearRGBRowToXYB and
// OpsinAbsorbance in lib/jxl/enc_xyb.cc, with the constants of
// lib/jxl/cms/opsin_params.h): linear RGB is mixed by the absorbance
// matrix, offset by the bias, and taken to the cube root, less that of
// the bias; X is half the difference of the first two, Y half their
// sum, and B the third.
func toXYB(p color.NRGBA) [3]float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	r, g, b := lin(p.R), lin(p.G), lin(p.B)
	const bias = 0.0037930732552754493
	m := [3][3]float64{
		{0.30, 1 - 0.078 - 0.30, 0.078},
		{0.23, 1 - 0.078 - 0.23, 0.078},
		{0.24342268924547819, 0.20476744424496821, 1 - 0.24342268924547819 - 0.20476744424496821},
	}
	var mixed [3]float64
	for i := range mixed {
		v := m[i][0]*r + m[i][1]*g + m[i][2]*b + bias
		mixed[i] = math.Cbrt(max(v, 0)) - math.Cbrt(bias)
	}
	return [3]float64{(mixed[0] - mixed[1]) / 2, (mixed[0] + mixed[1]) / 2, mixed[2]}
}

// lfTolerance bounds, for each of X, Y and B, the mean and the largest
// absolute difference between the LF image and the means of the source
// image over the opaque blocks. The encoder quantises the LF image, and
// sharpens the image against the Gabor-like filter of the decoder and
// derives the LF of a varblock larger than 8×8 from its lowest
// frequencies, which move the LF of a block from its mean near edges:
// over the cases of TestJXLVarDCTLFCjxl, the means reach 0.0002 for X
// and 0.0075 for Y and B, at distance 6, and the largest 0.0012 and
// 0.07. Y and B range over about 0 to 0.85 and X over ±0.03, so a
// decoder that read a field or a channel wrongly, or applied the colour
// correlation wrongly, is off by far more.
var lfTolerance = [3]struct{ mean, max float64 }{
	{0.0005, 0.005},
	{0.01, 0.1},
	{0.01, 0.1},
}

// checkLFImage compares the LF image of lf with the means of the source
// image want.
func checkLFImage(t *testing.T, lf *jxl.LF, want *blockMeans) {
	t.Helper()
	var sum, worst [3]float64
	n := 0
	for gi := range lf.Groups {
		g := &lf.Groups[gi]
		for y := range g.Height {
			for x := range g.Width {
				bx, by := g.X0+x, g.Y0+y
				if bx >= want.blocksX || by >= want.blocksY {
					continue
				}
				w := by*want.blocksX + bx
				if math.IsNaN(want.xyb[0][w]) {
					continue
				}
				n++
				for c := range 3 {
					d := math.Abs(float64(g.LF[c].Pix[y*g.LF[c].Width+x]) - want.xyb[c][w])
					sum[c] += d
					worst[c] = max(worst[c], d)
				}
			}
		}
	}
	if n == 0 {
		return
	}
	for c := range 3 {
		mean := sum[c] / float64(n)
		t.Logf("channel %d: mean difference %.5f, largest %.5f over %d blocks", c, mean, worst[c], n)
		if mean > lfTolerance[c].mean || worst[c] > lfTolerance[c].max {
			t.Errorf("channel %d: mean difference %.5f, largest %.5f over %d blocks", c, mean, worst[c], n)
		}
	}
}

// checkVarblocks checks that the varblocks of each LF group of lf cover
// each of its blocks once, and that the LF groups cover frame fr.
func checkVarblocks(lf *jxl.LF, fr *jxl.Frame) error {
	d := &fr.Dimensions
	if uint64(len(lf.Groups)) != d.NumLFGroups() {
		return fmt.Errorf("%d LF groups, want %d", len(lf.Groups), d.NumLFGroups())
	}
	blocks := 0
	for i := range lf.Groups {
		g := &lf.Groups[i]
		blocks += g.Width * g.Height
		covered := make([]int, g.Width*g.Height)
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			for y := v.Y - g.Y0; y < v.Y-g.Y0+bh; y++ {
				for x := v.X - g.X0; x < v.X-g.X0+bw; x++ {
					if x < 0 || y < 0 || x >= g.Width || y >= g.Height {
						return fmt.Errorf("LF group %d: varblock %+v outside it", i, v)
					}
					covered[y*g.Width+x]++
				}
			}
		}
		for j, k := range covered {
			if k != 1 {
				return fmt.Errorf("LF group %d: block %d covered %d times", i, j, k)
			}
		}
	}
	if blocks != int(d.BlocksX)*int(d.BlocksY) {
		return fmt.Errorf("LF groups of %d blocks, want %d", blocks, d.BlocksX*d.BlocksY)
	}
	return nil
}

// TestJXLVarDCTLFMalformed decodes the LF of truncated and corrupted
// copies of lossy files that cjxl writes, which must return a documented
// error, or decode with every block covered once, and not panic; a
// truncated copy must return io.ErrUnexpectedEOF.
func TestJXLVarDCTLFMalformed(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			data := cjxlEncode(t, t.TempDir(), inputPNG(t, c.Image), "-d", "1", "--patches=0")
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			check := func(cs []byte, truncated bool) {
				h, err := jxl.ParseHeaders(cs, p.level)
				var fr *jxl.Frame
				if err == nil {
					fr, err = jxl.ParseFrame(cs, h.Len, h, p.level)
				}
				var lf *jxl.LF
				if err == nil && fr.Header.Encoding == jxl.VarDCT {
					lf, err = jxl.DecodeLF(cs, h, fr)
				}
				var fe jxl.FormatError
				var ue jxl.UnsupportedError
				switch {
				case errors.Is(err, io.ErrUnexpectedEOF):
				case truncated:
					t.Errorf("%d bytes: returned %v", len(cs), err)
				case err == nil:
					if lf != nil {
						if err := checkVarblocks(lf, fr); err != nil {
							t.Error(err)
						}
					}
				case errors.As(err, &fe), errors.As(err, &ue):
				default:
					t.Errorf("returned %v", err)
				}
			}
			for _, cs := range imagetest.Truncations(p.codestream) {
				check(cs, true)
			}
			for _, cs := range imagetest.Mutations(p.codestream, 1, 300) {
				check(cs, false)
			}
		})
	}
}

// TestJXLVarDCTHFCjxl decodes the HF coefficients of the lossy VarDCT
// frames that cjxl writes from the corpus images with jxl.DecodeHF, in
// one pass and in several, which checks the final ANS state of each
// group in each pass, and checks that every section of the frame from
// HfGlobal on is read to its end: the same frame with any of these
// sections one byte shorter must end early.
func TestJXLVarDCTHFCjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			in := jxlModularInput(t, c.Image, false)
			for _, vc := range jxlVarDCTCases {
				t.Run(vc.name, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, append([]string{"--patches=0"}, vc.opts...)...)
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					hf, err := decodeHF(p, fr)
					if err != nil {
						t.Fatal(err)
					}
					if err := checkHF(hf, fr, len(p.headers.Metadata.ExtraChannels)); err != nil {
						t.Error(err)
					}
					t.Logf("%d passes, %d sections", fr.Header.Passes.NumPasses, len(fr.Sections))
					checkHFSectionEnds(t, p, fr)
				})
			}
		})
	}
}

// decodeHF decodes the LF and then the HF of frame fr of p.
func decodeHF(p *parsedJXL, fr *jxl.Frame) (*jxl.HF, error) {
	lf, err := jxl.DecodeLF(p.codestream, p.headers, fr)
	if err != nil {
		return nil, err
	}
	return jxl.DecodeHF(p.codestream, p.headers, fr, lf)
}

// checkHFSectionEnds checks that DecodeHF reads HfGlobal and each group
// of each pass of frame fr to the last byte of its section: with the
// section one byte shorter, the frame must end early. A frame of one
// section is cut at the end of the section.
func checkHFSectionEnds(t *testing.T, p *parsedJXL, fr *jxl.Frame) {
	t.Helper()
	first := 1 + int(fr.Dimensions.NumLFGroups())
	if len(fr.Sections) == 1 {
		first = 0
	}
	for i := first; i < len(fr.Sections); i++ {
		if fr.Sections[i].End == fr.Sections[i].Start {
			continue
		}
		cut := *fr
		cut.Sections = append([]jxl.Section(nil), fr.Sections...)
		cut.Sections[i].End--
		if _, err := decodeHF(p, &cut); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("section %d of %d bytes one byte shorter: returned %v", i, fr.Sections[i].End-fr.Sections[i].Start, err)
		}
	}
}

// checkHF checks that the groups of hf tile frame fr, that each holds
// room for the coefficients of the varblocks that each channel codes,
// of which the lowest frequencies are 0, and that hf has the extra
// channels of the image.
func checkHF(hf *jxl.HF, fr *jxl.Frame, extra int) error {
	d := &fr.Dimensions
	if uint64(len(hf.Groups)) != d.NumGroups() {
		return fmt.Errorf("%d groups, want %d", len(hf.Groups), d.NumGroups())
	}
	if len(hf.Channels) != extra {
		return fmt.Errorf("%d Modular channels, want %d", len(hf.Channels), extra)
	}
	cs := fr.Header.ChromaSubsampling
	blocks := 0
	for i := range hf.Groups {
		g := &hf.Groups[i]
		covered := 0
		var n [3]int
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			covered += bw * bh
			if v.X < g.X0 || v.Y < g.Y0 || v.X+bw > g.X0+g.Width || v.Y+bh > g.Y0+g.Height {
				return fmt.Errorf("group %d: varblock %+v outside it", i, v)
			}
			cx, cy := max(bw, bh), min(bw, bh)
			for c := range 3 {
				if v.X%(1<<cs.HShift(c)) != 0 || v.Y%(1<<cs.VShift(c)) != 0 {
					continue
				}
				if n[c]+64*bw*bh > len(g.Coeffs[c]) {
					return fmt.Errorf("group %d: %d coefficients of channel %d", i, len(g.Coeffs[c]), c)
				}
				for y := range cy {
					for x := range cx {
						if k := g.Coeffs[c][n[c]+y*8*cx+x]; k != 0 {
							return fmt.Errorf("group %d: lowest frequency %d, %d of varblock %+v of channel %d is %d", i, x, y, v, c, k)
						}
					}
				}
				n[c] += 64 * bw * bh
			}
		}
		for c := range 3 {
			if n[c] != len(g.Coeffs[c]) {
				return fmt.Errorf("group %d: %d coefficients of channel %d, want %d", i, len(g.Coeffs[c]), c, n[c])
			}
		}
		if covered != g.Width*g.Height {
			return fmt.Errorf("group %d: varblocks of %d blocks, want %d", i, covered, g.Width*g.Height)
		}
		blocks += covered
	}
	if blocks != int(d.BlocksX)*int(d.BlocksY) {
		return fmt.Errorf("groups of %d blocks, want %d", blocks, d.BlocksX*d.BlocksY)
	}
	return nil
}

// TestJXLVarDCTHFMalformed decodes the HF of truncated and corrupted
// copies of lossy files that cjxl writes, in one pass and in several,
// which must return a documented error, or decode to coefficients that
// checkHF accepts and reconstruct to colour channels of the size of the
// frame, and not panic; a truncated copy must return
// io.ErrUnexpectedEOF.
func TestJXLVarDCTHFMalformed(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		for _, opts := range [][]string{{"-d", "1"}, {"-d", "1", "--progressive_ac"}} {
			t.Run(c.Name+"/"+strings.Join(opts, ""), func(t *testing.T) {
				data := cjxlEncode(t, t.TempDir(), inputPNG(t, c.Image), append(opts, "--patches=0")...)
				p, err := parseJXL(data)
				if err != nil {
					t.Fatal(err)
				}
				check := func(cs []byte, truncated bool) {
					h, err := jxl.ParseHeaders(cs, p.level)
					var fr *jxl.Frame
					if err == nil {
						fr, err = jxl.ParseFrame(cs, h.Len, h, p.level)
					}
					var hf *jxl.HF
					if err == nil && fr.Header.Encoding == jxl.VarDCT {
						hf, err = decodeHF(&parsedJXL{codestream: cs, headers: h}, fr)
					}
					var fe jxl.FormatError
					var ue jxl.UnsupportedError
					switch {
					case errors.Is(err, io.ErrUnexpectedEOF):
					case truncated:
						t.Errorf("%d bytes: returned %v", len(cs), err)
					case err == nil:
						if hf != nil {
							if err := checkHF(hf, fr, len(h.Metadata.ExtraChannels)); err != nil {
								t.Error(err)
							}
							out, err := reconstructColor(&parsedJXL{codestream: cs, headers: h}, fr)
							switch {
							case err == nil:
								if w, ht := int(fr.Dimensions.Width), int(fr.Dimensions.Height); out[0].Width != w || out[0].Height != ht {
									t.Errorf("colour channels of %d × %d for a frame of %d × %d", out[0].Width, out[0].Height, w, ht)
								}
							case errors.As(err, &fe):
							default:
								t.Errorf("ReconstructColor returned %v", err)
							}
						}
					case errors.As(err, &fe), errors.As(err, &ue):
					default:
						t.Errorf("returned %v", err)
					}
				}
				for _, cs := range imagetest.Truncations(p.codestream) {
					check(cs, true)
				}
				for _, cs := range imagetest.Mutations(p.codestream, 1, 300) {
					check(cs, false)
				}
			})
		}
	}
}

// TestJXLVarDCTHFJPEG decodes the HF coefficients of the VarDCT frames
// that cjxl writes when it recompresses the JPEG files that image/jpeg
// writes from the corpus images, losslessly: 4:2:0 YCbCr for a colour
// image and greyscale for a grey one, with the quantisation tables of
// the JPEG file coded as RAW quantisation tables. Each coefficient but
// the lowest of each block must be the quantised coefficient of the
// JPEG file, which jpegCoefficients reads, transposed, as libjxl's
// decoder reconstructs the JPEG file (DecodeGroupImpl in
// lib/jxl/dec_group.cc). Y, Cb and Cr are channels 1, 0 and 2.
func TestJXLVarDCTHFJPEG(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, c.Image, &jpeg.Options{Quality: 90}); err != nil {
				t.Fatal(err)
			}
			want, err := jpegCoefficients(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeFile(t, dir, "in.jpg", buf.Bytes())
			cjxl.run(t, dir, "--quiet", "--lossless_jpeg=1", "--allow_jpeg_reconstruction=0", "in.jpg", "out.jxl")
			p, err := parseJXL(readFile(t, filepath.Join(dir, "out.jxl")))
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			if fr.Header.ColorTransform != jxl.ColorTransformYCbCr {
				t.Fatalf("cjxl wrote a frame of colour transform %d", fr.Header.ColorTransform)
			}
			hf, err := decodeHF(p, fr)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkHF(hf, fr, 0); err != nil {
				t.Error(err)
			}
			cs := fr.Header.ChromaSubsampling
			components := [3]int{1, 0, 2}
			checked := 0
			for gi := range hf.Groups {
				g := &hf.Groups[gi]
				var n [3]int
				for _, v := range g.Varblocks {
					if v.Type != jxl.DCT8 {
						t.Fatalf("varblock %+v of a recompressed JPEG file", v)
					}
					for ch := range 3 {
						hs, vs := cs.HShift(ch), cs.VShift(ch)
						if v.X%(1<<hs) != 0 || v.Y%(1<<vs) != 0 {
							continue
						}
						got := g.Coeffs[ch][n[ch] : n[ch]+64]
						n[ch] += 64
						comp := components[ch]
						if len(want) == 1 {
							comp = 0
							if ch != 1 {
								continue
							}
						}
						wc := &want[comp]
						bx, by := v.X>>hs, v.Y>>vs
						if bx >= wc.blocksX || by >= wc.blocksY {
							t.Fatalf("block %d, %d of channel %d outside the JPEG component of %d × %d blocks", bx, by, ch, wc.blocksX, wc.blocksY)
						}
						block := wc.coeffs[(by*wc.blocksX+bx)*64:][:64]
						for k := 1; k < 64; k++ {
							u, w := k%8, k/8
							if got[u*8+w] != int32(block[k]) {
								t.Fatalf("channel %d, block %d, %d: coefficient %d, %d is %d, want %d", ch, bx, by, u, w, got[u*8+w], block[k])
							}
						}
						checked++
					}
				}
			}
			t.Logf("%d blocks, %d components, chroma subsampling %v", checked, len(want), cs)
		})
	}
}

// A jpegComponent holds the quantised DCT coefficients of a component of
// a JPEG file, 64 for each block in natural order, row by row, of
// blocksX × blocksY blocks.
type jpegComponent struct {
	blocksX, blocksY int
	coeffs           []int16
}

// jpegZigzag is the position in natural order of each coefficient in
// zig-zag order (ITU-T T.81, Figure A.6).
var jpegZigzag = [64]int{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// jpegHuffman is a Huffman table of a JPEG file, as its code lengths and
// values give it (ITU-T T.81, Annex C): the value of each code of each
// length.
type jpegHuffman map[[2]int]uint8

// jpegCoefficients reads the quantised DCT coefficients of each
// component of a baseline JPEG file with one scan of every component
// and no restart intervals, as image/jpeg writes it (ITU-T T.81, Annex B
// for the syntax and Section F.2.2 for the decoding of the coefficients).
func jpegCoefficients(data []byte) ([]jpegComponent, error) {
	type frameComponent struct{ id, h, v, tq int }
	var comps []frameComponent
	var width, height int
	tables := map[int]jpegHuffman{}
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xff {
			return nil, fmt.Errorf("no marker at %d", pos)
		}
		marker := data[pos+1]
		length := int(data[pos+2])<<8 | int(data[pos+3])
		seg := data[pos+4 : pos+2+length]
		pos += 2 + length
		switch marker {
		case 0xc0: // SOF0
			height, width = int(seg[1])<<8|int(seg[2]), int(seg[3])<<8|int(seg[4])
			for i := range int(seg[5]) {
				b := seg[6+3*i:]
				comps = append(comps, frameComponent{int(b[0]), int(b[1] >> 4), int(b[1] & 15), int(b[2])})
			}
		case 0xc4: // DHT
			for len(seg) > 0 {
				class, id := int(seg[0]>>4), int(seg[0]&15)
				counts := seg[1:17]
				values := seg[17:]
				t := jpegHuffman{}
				code, n := 0, 0
				for l := 1; l <= 16; l++ {
					for range counts[l-1] {
						t[[2]int{l, code}] = values[n]
						code++
						n++
					}
					code <<= 1
				}
				tables[class<<4|id] = t
				seg = values[n:]
			}
		case 0xda: // SOS
			if int(seg[0]) != len(comps) {
				return nil, fmt.Errorf("scan of %d of %d components", seg[0], len(comps))
			}
			var dc, ac [4]jpegHuffman
			for i := range comps {
				dc[i], ac[i] = tables[int(seg[2+2*i]>>4)], tables[1<<4|int(seg[2+2*i]&15)]
			}
			return decodeJPEGScan(data[pos:], width, height, func(i int) (int, int) { return comps[i].h, comps[i].v }, len(comps), dc, ac)
		}
	}
	return nil, errors.New("no scan")
}

// decodeJPEGScan decodes the entropy-coded data of a scan of n
// components of an image of width × height pixels, whose sampling
// factors are those of sampling, with the DC and AC Huffman tables of
// each component.
func decodeJPEGScan(data []byte, width, height int, sampling func(int) (int, int), n int, dc, ac [4]jpegHuffman) ([]jpegComponent, error) {
	hmax, vmax := 1, 1
	for i := range n {
		h, v := sampling(i)
		hmax, vmax = max(hmax, h), max(vmax, v)
	}
	mcusX, mcusY := (width+8*hmax-1)/(8*hmax), (height+8*vmax-1)/(8*vmax)
	if n == 1 {
		// A scan of one component codes its blocks one by one.
		hmax, vmax = 1, 1
		mcusX, mcusY = (width+7)/8, (height+7)/8
	}
	out := make([]jpegComponent, n)
	for i := range out {
		h, v := sampling(i)
		if n == 1 {
			h, v = 1, 1
		}
		out[i].blocksX, out[i].blocksY = mcusX*h, mcusY*v
		out[i].coeffs = make([]int16, out[i].blocksX*out[i].blocksY*64)
	}

	// The bits of the data, without the zero byte stuffed after each
	// 0xff (Section F.1.2.3).
	var bitPos int
	var bitsData []byte
	for i := 0; i < len(data); i++ {
		if data[i] == 0xff {
			if i+1 < len(data) && data[i+1] == 0 {
				bitsData = append(bitsData, 0xff)
				i++
				continue
			}
			break
		}
		bitsData = append(bitsData, data[i])
	}
	bit := func() int {
		if bitPos >= 8*len(bitsData) {
			return 1
		}
		b := int(bitsData[bitPos/8]>>(7-bitPos%8)) & 1
		bitPos++
		return b
	}
	receive := func(s int) int {
		v := 0
		for range s {
			v = v<<1 | bit()
		}
		// EXTEND (Figure F.12).
		if s > 0 && v < 1<<(s-1) {
			v += -1<<s + 1
		}
		return v
	}
	decode := func(t jpegHuffman) (int, error) {
		code := 0
		for l := 1; l <= 16; l++ {
			code = code<<1 | bit()
			if v, ok := t[[2]int{l, code}]; ok {
				return int(v), nil
			}
		}
		return 0, errors.New("invalid Huffman code")
	}
	var pred [4]int
	for my := range mcusY {
		for mx := range mcusX {
			for i := range n {
				h, v := sampling(i)
				if n == 1 {
					h, v = 1, 1
				}
				for by := range v {
					for bx := range h {
						c := &out[i]
						block := c.coeffs[((my*v+by)*c.blocksX+mx*h+bx)*64:][:64]
						s, err := decode(dc[i])
						if err != nil {
							return nil, err
						}
						pred[i] += receive(s)
						block[0] = int16(pred[i])
						for k := 1; k < 64; {
							rs, err := decode(ac[i])
							if err != nil {
								return nil, err
							}
							r, s := rs>>4, rs&15
							if s == 0 {
								if r != 15 {
									break
								}
								k += 16
								continue
							}
							k += r
							if k > 63 {
								return nil, errors.New("AC coefficient past the block")
							}
							block[jpegZigzag[k]] = int16(receive(s))
							k++
						}
					}
				}
			}
		}
	}
	return out, nil
}

// reconstructColor decodes the LF and the HF of frame fr of p and
// reconstructs its colour channels.
func reconstructColor(p *parsedJXL, fr *jxl.Frame) ([3]jxl.Plane, error) {
	lf, err := jxl.DecodeLF(p.codestream, p.headers, fr)
	if err != nil {
		return [3]jxl.Plane{}, err
	}
	hf, err := jxl.DecodeHF(p.codestream, p.headers, fr, lf)
	if err != nil {
		return [3]jxl.Plane{}, err
	}
	return jxl.ReconstructColor(p.headers, fr, lf, hf)
}

// djxlColor returns the samples that djxl decodes data to, in the colour
// space given by the arguments args.
func djxlColor(t *testing.T, data []byte, args ...string) *npyImage {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "in.jxl", data)
	djxl.run(t, dir, append(append([]string{"--quiet"}, args...), "in.jxl", "out.npy")...)
	return readNPY(t, readFile(t, filepath.Join(dir, "out.npy")))
}

// checkColor checks the colour channels got against the samples that
// djxl decodes, of which a grey image has one channel, the same for R, G
// and B: no sample may differ by more than tolerance.
func checkColor(t *testing.T, got [3]jxl.Plane, want *npyImage, tolerance float64) {
	t.Helper()
	if got[0].Width != want.width || got[0].Height != want.height {
		t.Fatalf("%d × %d, djxl decodes %d × %d", got[0].Width, got[0].Height, want.width, want.height)
	}
	var largest, sum float64
	for i := range want.width * want.height {
		for c := range got {
			d := math.Abs(float64(got[c].Pix[i] - want.pix[i*want.channels+min(c, want.channels-1)]))
			if d > tolerance {
				t.Fatalf("channel %d, pixel %d, %d: %g, djxl decodes %g", c, i%want.width, i/want.width, got[c].Pix[i], want.pix[i*want.channels+min(c, want.channels-1)])
			}
			largest = max(largest, d)
			sum += d
		}
	}
	t.Logf("largest difference %.3g, mean %.3g", largest, sum/float64(3*want.width*want.height))
}

// TestJXLVarDCTColorCjxl reconstructs the colour channels of the lossy
// VarDCT frames that cjxl writes from the corpus images, with the
// restoration filters turned off, so that the reconstruction is checked
// apart from them, and compares them with the linear sRGB that djxl
// decodes the files to. A sample may differ by 10^-4, a hundredth of the step of
// an 8-bit sample near black: libjxl computes in float32 in another
// order, approximates the division of the quant biases, and the cube of
// the inverse XYB transform makes small differences larger in bright
// pixels; the largest difference found is about 2 × 10^-5.
func TestJXLVarDCTColorCjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			in := jxlModularInput(t, c.Image, false)
			for _, vc := range jxlVarDCTCases {
				t.Run(vc.name, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, append([]string{"--patches=0", "--gaborish=0", "--epf=0"}, vc.opts...)...)
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					got, err := reconstructColor(p, fr)
					if err != nil {
						t.Fatal(err)
					}
					checkColor(t, got, djxlColor(t, data, "--color_space=RGB_D65_SRG_Rel_Lin"), 1e-4)
				})
			}
		})
	}
}

// jxlRestorationCases are the options of cjxl for the lossy VarDCT frames
// with restoration filters that the tests decode: the Gabor-like
// transform alone, each number of iterations of the edge-preserving
// filter alone, both, and the filters that cjxl chooses, at distances
// from 0.5 to 6.
var jxlRestorationCases = []struct {
	name string
	opts []string
}{
	{"gaborish-d1", []string{"-d", "1", "--gaborish=1", "--epf=0"}},
	{"gaborish-d3", []string{"-d", "3", "--gaborish=1", "--epf=0"}},
	{"epf1-d1", []string{"-d", "1", "--gaborish=0", "--epf=1"}},
	{"epf2-d1", []string{"-d", "1", "--gaborish=0", "--epf=2"}},
	{"epf3-d1", []string{"-d", "1", "--gaborish=0", "--epf=3"}},
	{"epf3-d6", []string{"-d", "6", "--gaborish=0", "--epf=3"}},
	{"both-d0.5", []string{"-d", "0.5", "--gaborish=1", "--epf=3"}},
	{"both-d3", []string{"-d", "3", "--gaborish=1", "--epf=2"}},
	{"both-d6", []string{"-d", "6", "--gaborish=1", "--epf=3"}},
	{"default-d1", []string{"-d", "1"}},
	{"default-d3", []string{"-d", "3"}},
}

// TestJXLVarDCTRestorationCjxl reconstructs the colour channels of the
// lossy VarDCT frames that cjxl writes from the corpus images with the
// restoration filters of jxlRestorationCases, which jxl.ReconstructColor
// applies, and compares them with the linear sRGB that djxl decodes the
// files to, within the tolerance of TestJXLVarDCTColorCjxl: the filters
// add no more than the rounding of float32 in another order.
func TestJXLVarDCTRestorationCjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			in := jxlModularInput(t, c.Image, false)
			for _, rc := range jxlRestorationCases {
				t.Run(rc.name, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, append([]string{"--patches=0"}, rc.opts...)...)
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					f := &fr.Header.Filter
					if fr.Header.Encoding != jxl.VarDCT {
						t.Fatalf("cjxl wrote a frame of encoding %d", fr.Header.Encoding)
					}
					t.Logf("Gaborish %v, %d EPF iterations", f.Gaborish, f.EPFIterations)
					got, err := reconstructColor(p, fr)
					if err != nil {
						t.Fatal(err)
					}
					checkColor(t, got, djxlColor(t, data, "--color_space=RGB_D65_SRG_Rel_Lin"), 1e-4)
				})
			}
		})
	}
}

// jxlRestorationConformance are the bitstreams of the libjxl conformance
// suite whose single VarDCT frame, of the size of the image, uses
// restoration filters: XYB in colour with alpha, in grey, and with a
// custom inverse XYB transform.
var jxlRestorationConformance = []string{"alpha_premultiplied", "grayscale", "opsin_inverse"}

// TestJXLVarDCTRestorationConformance reconstructs the colour channels
// of the frames of jxlRestorationConformance, which jxl.ReconstructColor
// filters, and compares them with the linear sRGB that djxl decodes,
// oriented as the image headers say, within the tolerance of
// TestJXLVarDCTRestorationCjxl.
func TestJXLVarDCTRestorationConformance(t *testing.T) {
	dir := jxlConformanceDir(t)
	for _, name := range jxlRestorationConformance {
		t.Run(name, func(t *testing.T) {
			data := readFile(t, filepath.Join(dir, "testcases", name, "input.jxl"))
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			f := &fr.Header.Filter
			if fr.Header.Encoding != jxl.VarDCT || !f.Gaborish && f.EPFIterations == 0 {
				t.Fatalf("frame of encoding %v, Gaborish %v and %d EPF iterations", fr.Header.Encoding, f.Gaborish, f.EPFIterations)
			}
			t.Logf("Gaborish %v, %d EPF iterations", f.Gaborish, f.EPFIterations)
			got, err := reconstructColor(p, fr)
			if err != nil {
				t.Fatal(err)
			}
			for c := range got {
				got[c] = orient(got[c], p.headers.Metadata.Orientation)
			}
			checkColor(t, got, djxlColor(t, data, "--color_space=RGB_D65_SRG_Rel_Lin"), 1e-4)
		})
	}
}

// jxlVarDCTConformance are the bitstreams of the libjxl conformance suite
// whose VarDCT frame is a JPEG file recompressed by cjxl, of YCbCr in
// colour and of one channel in grey, with no restoration filter.
var jxlVarDCTConformance = []string{"bench_oriented_brg", "cafe", "grayscale_jpeg"}

// orient returns p as orientation o of the image headers turns it, as
// djxl does (Sneyers et al. 2025, Section 3.1.2; the Exif values of
// orientation).
func orient(p jxl.Plane, o uint32) jxl.Plane {
	w, h := p.Width, p.Height
	at := func(x, y int) float32 { return p.Pix[y*w+x] }
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := jxl.Plane{Width: ow, Height: oh, Pix: make([]float32, ow*oh)}
	for y := range oh {
		for x := range ow {
			out.Pix[y*ow+x] = at(orientSource(x, y, w, h, o))
		}
	}
	return out
}

// orientSource returns the position in an image of w × h pixels of the
// pixel at x, y of the image that orientation o of the image headers
// turns it into.
func orientSource(x, y, w, h int, o uint32) (int, int) {
	switch o {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return y, h - 1 - x
	case 7:
		return w - 1 - y, h - 1 - x
	case 8:
		return w - 1 - y, x
	}
	return x, y
}

// TestJXLVarDCTColorJPEG reconstructs the colour channels of the VarDCT
// frames that cjxl writes when it recompresses the JPEG files that
// image/jpeg writes from the corpus images, 4:2:0 YCbCr in colour and
// one channel in grey, and of the recompressed JPEG files of the
// conformance suite, and compares them with the samples that djxl
// decodes them to, oriented as the image headers say. These frames skip
// the smoothing of the LF image and use no restoration filter. A sample
// may differ by 2 × 10^-5: the YCbCr is converted without a cube, so the
// largest difference found is about 5 × 10^-6.
func TestJXLVarDCTColorJPEG(t *testing.T) {
	check := func(t *testing.T, data []byte) {
		p, err := parseJXL(data)
		if err != nil {
			t.Fatal(err)
		}
		fr := p.frames[len(p.frames)-1]
		if fr.Header.Encoding != jxl.VarDCT || fr.Header.Filter.Gaborish || fr.Header.Filter.EPFIterations != 0 {
			t.Fatalf("frame of encoding %v, Gaborish %v and %d EPF iterations", fr.Header.Encoding, fr.Header.Filter.Gaborish, fr.Header.Filter.EPFIterations)
		}
		got, err := reconstructColor(p, fr)
		if err != nil {
			t.Fatal(err)
		}
		for c := range got {
			got[c] = orient(got[c], p.headers.Metadata.Orientation)
		}
		checkColor(t, got, djxlColor(t, data), 2e-5)
	}
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, c.Image, &jpeg.Options{Quality: 90}); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeFile(t, dir, "in.jpg", buf.Bytes())
			cjxl.run(t, dir, "--quiet", "--lossless_jpeg=1", "--allow_jpeg_reconstruction=0", "in.jpg", "out.jxl")
			check(t, readFile(t, filepath.Join(dir, "out.jxl")))
		})
	}
	dir := jxlConformanceDir(t)
	for _, name := range jxlVarDCTConformance {
		t.Run(name, func(t *testing.T) {
			check(t, readFile(t, filepath.Join(dir, "testcases", name, "input.jxl")))
		})
	}
}
