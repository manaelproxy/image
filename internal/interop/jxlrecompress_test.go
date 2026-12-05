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
	"image/draw"
	"image/jpeg"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/jpegxl"
)

// recompressInput is a JPEG file that the recompression tests
// recompress.
type recompressInput struct {
	name string
	data []byte
	// icc, exif and xmp are the metadata that jpegxl.DecodeAll must
	// return of the recompressed file, if metadata is set.
	metadata       bool
	icc, exif, xmp []byte
}

// recompressInputs returns the JPEG files that the recompression tests
// recompress, those of the tests of internal/jpegdata: the files that
// image/jpeg writes from the corpus images at quality 90, those that
// djxl writes with libjpeg and with sjpeg at qualities 50 and 95 from
// the lossless files that cjxl writes of them, the images with alpha over
// black, and those that djxl reconstructs from the recompressed JPEG
// files of the conformance suite; and one of them with an ICC profile in
// two chunks, an Exif of orientation 6, an XMP, a second Exif, a COM
// segment, an APP15 segment and bytes after EOI.
func recompressInputs(t *testing.T) []recompressInput {
	t.Helper()
	var in []recompressInput
	for _, c := range imagetest.Corpus() {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, c.Image, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
		in = append(in, recompressInput{name: c.Name + "/image-jpeg", data: buf.Bytes()})
		dir := t.TempDir()
		m := c.Image
		if !imagetest.Opaque(m) {
			b := m.Bounds()
			o := image.NewRGBA(b)
			draw.Draw(o, b, image.Black, image.Point{}, draw.Src)
			draw.Draw(o, b, m, b.Min, draw.Over)
			m = o
		}
		writeFile(t, dir, "in.jxl", cjxlEncode(t, dir, inputPNG(t, m), "-d", "0"))
		for _, q := range []int{50, 95} {
			for _, encoder := range []string{"libjpeg", "sjpeg"} {
				args := []string{"--quiet", "-q", fmt.Sprint(q)}
				if encoder == "sjpeg" {
					args = append(args, "--use_sjpeg")
				}
				djxl.run(t, dir, append(args, "in.jxl", "out.jpg")...)
				in = append(in, recompressInput{name: fmt.Sprintf("%s/%s-%d", c.Name, encoder, q), data: readFile(t, filepath.Join(dir, "out.jpg"))})
			}
		}
	}
	root := jxlConformanceDir(t)
	for _, name := range jxlVarDCTConformance {
		dir := t.TempDir()
		djxl.run(t, dir, "--quiet", "--reconstruct_jpeg", filepath.Join(root, "testcases", name, "input.jxl"), "out.jpg")
		in = append(in, recompressInput{name: "conformance/" + name, data: readFile(t, filepath.Join(dir, "out.jpg"))})
	}

	// A file with metadata, whose ICC profile is the one that djxl writes
	// of an sRGB image.
	c := imagetest.Corpus()[1]
	srgb := djxlICC(t, cjxlEncode(t, t.TempDir(), inputPNG(t, c.Image), "-d", "1"))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, c.Image, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)
	segs := [][]byte{
		segment(0xe1, append([]byte("Exif\x00\x00"), exifOrientation6...)),
		segment(0xe2, slices.Concat([]byte("ICC_PROFILE\x00\x01\x02"), srgb[:len(srgb)/2])),
		segment(0xe2, slices.Concat([]byte("ICC_PROFILE\x00\x02\x02"), srgb[len(srgb)/2:])),
		segment(0xe1, slices.Concat([]byte("http://ns.adobe.com/xap/1.0/\x00"), xmp)),
		segment(0xe1, append([]byte("Exif\x00\x00"), exifOrientation6...)),
		segment(0xfe, []byte("a comment")),
		segment(0xef, []byte("APP15")),
	}
	data := slices.Concat(buf.Bytes()[:2], slices.Concat(segs...), buf.Bytes()[2:], []byte("bytes after EOI"))
	in = append(in, recompressInput{name: c.Name + "/metadata", data: data, metadata: true, icc: srgb, exif: exifOrientation6, xmp: xmp})
	return in
}

// exifOrientation6 is a big-endian Exif whose first IFD gives the
// orientation 6.
var exifOrientation6 = []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 1, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0}

// segment returns a JPEG segment of the given marker code and payload.
func segment(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xff, marker, byte(n >> 8), byte(n)}, payload...)
}

// checkJBRDBeforeFrame checks that the Go packages read data, a
// recompressed JPEG file, as jxlinfo reads it, and that its 'jbrd' box
// comes no later than the first frame.
func checkJBRDBeforeFrame(t *testing.T, name string, data []byte) {
	t.Helper()
	p, _, err := checkJXLInfo(t, data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !p.hasJBRD {
		t.Fatalf("%s has no 'jbrd' box", name)
	}
	if p.jbrdOffset > uint64(p.headers.Len) {
		t.Errorf("%s has its 'jbrd' box after %d bytes of the codestream, past the first frame at %d", name, p.jbrdOffset, p.headers.Len)
	}
}

// TestJXLRecompressJPEGDjxl recompresses the JPEG files of
// recompressInputs with jxl.RecompressJPEG, which must return an
// UnsupportedError for those that cjxl --lossless_jpeg=1 rejects, and
// must recompress the others:
//
//   - jxlinfo must read the file, and the file that cjxl
//     --lossless_jpeg=1 writes by default, as the Go packages read them,
//     and the 'jbrd' box of each must come before the first frame, where
//     libjxl's decoder uses it. cjxl puts it between a first 'jxlp' box,
//     which holds the image headers, and the frame.
//   - djxl must write the JPEG file again from it byte for byte.
//   - djxl must decode the same samples from it as from the file that
//     cjxl --lossless_jpeg=1 --jpeg_reconstruction_cfl=0 writes of the
//     JPEG file, which does not predict the chroma from Y.
//   - jxl.Decode must decode it, oriented as the image headers say, to the
//     samples that djxl decodes, within the tolerance of
//     TestJXLDecodeLossyCjxl, as the recompressed JPEG files of the
//     conformance suite.
//   - jpegxl.DecodeAll must return the ICC profile, the first Exif and the
//     first XMP of the file with metadata, whose Exif orientation is that
//     of the image.
//
// It logs the sizes of the JPEG files, of the files that jxl.RecompressJPEG
// writes and of those that cjxl writes.
func TestJXLRecompressJPEGDjxl(t *testing.T) {
	var jpegSize, goSize, cjxlSize atomic.Int64
	t.Run("files", func(t *testing.T) {
		for _, in := range recompressInputs(t) {
			t.Run(in.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeFile(t, dir, "in.jpg", in.data)
				_, cjxlErr := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl")
				j, err := jpegdata.Decode(in.data, jpegMaxBlocks)
				if err != nil {
					t.Fatal(err)
				}
				var buf bytes.Buffer
				err = jxl.RecompressJPEG(&buf, j)
				var ue jxl.UnsupportedError
				switch {
				case cjxlErr != nil && errors.As(err, &ue):
					t.Logf("unsupported, as cjxl: %v", err)
					return
				case cjxlErr != nil:
					t.Fatalf("recompressed a file that cjxl rejects: %v", cjxlErr)
				case err != nil:
					t.Fatal(err)
				}
				data := buf.Bytes()
				checkJBRDBeforeFrame(t, "the file", data)
				writeFile(t, dir, "out.jxl", data)
				djxl.run(t, dir, "--quiet", "out.jxl", "out.jpg")
				if !bytes.Equal(readFile(t, filepath.Join(dir, "out.jpg")), in.data) {
					t.Fatal("djxl reconstructs another JPEG file")
				}
				ref := readFile(t, filepath.Join(dir, "cjxl.jxl"))
				checkJBRDBeforeFrame(t, "cjxl's file", ref)
				// cjxl predicts the chroma of a file of 4:4:4 from Y by
				// default, which it codes in the integers of the JPEG
				// file but djxl adds in floating point when it decodes
				// the samples: they are compared without it.
				cjxl.run(t, dir, "--quiet", "--lossless_jpeg=1", "--jpeg_reconstruction_cfl=0", "in.jpg", "nocfl.jxl")
				noCFL := readFile(t, filepath.Join(dir, "nocfl.jxl"))
				got, want := djxlNPY(t, data), djxlNPY(t, noCFL)
				if got.width != want.width || got.height != want.height || got.channels != want.channels {
					t.Fatalf("djxl decodes %d×%d×%d, and %d×%d×%d from cjxl's file", got.width, got.height, got.channels, want.width, want.height, want.channels)
				}
				for i := range got.pix {
					if got.pix[i] != want.pix[i] {
						t.Fatalf("djxl decodes sample %d as %g, and as %g from cjxl's file", i, got.pix[i], want.pix[i])
					}
				}
				p, img, err := decodeJXL(t, data)
				if err != nil {
					t.Fatal(err)
				}
				img = orientImage(img, p.headers.Metadata.Orientation)
				checkLossy(t, data, p.headers, img, jxlLossyTolerance)
				if in.metadata {
					a, err := jpegxl.DecodeAll(bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(a.ICCProfile, in.icc) || !bytes.Equal(a.Exif, in.exif) || !bytes.Equal(a.XMP, in.xmp) {
						t.Errorf("jpegxl.DecodeAll returns an ICC profile of %d bytes, Exif %q and XMP %q, want %d bytes, %q and %q", len(a.ICCProfile), a.Exif, a.XMP, len(in.icc), in.exif, in.xmp)
					}
					if o := p.headers.Metadata.Orientation; o != 6 {
						t.Errorf("orientation %d, want that of the Exif, 6", o)
					}
				}
				jpegSize.Add(int64(len(in.data)))
				goSize.Add(int64(len(data)))
				cjxlSize.Add(int64(len(ref)))
				t.Logf("%d bytes of JPEG, %d recompressed, %d by cjxl", len(in.data), len(data), len(ref))
			})
		}
	})
	j, g, c := jpegSize.Load(), goSize.Load(), cjxlSize.Load()
	if j > 0 {
		t.Logf("%d bytes of JPEG recompressed to %d (%.1f%%), by cjxl to %d (%.1f%%)", j, g, 100*float64(g)/float64(j), c, 100*float64(c)/float64(j))
	}
}

// TestJXLRecompressJPEGDefaultCorrelation reconstructs the colour
// channels of the VarDCT frames of YCbCr that
// jxl.RecompressJPEGDefaultCorrelation writes of the JPEG files of 4:2:0
// that image/jpeg writes from the colour corpus images, whose colour
// correlation is the default, so that B is predicted from Y, and
// compares them with the samples that djxl decodes them to, within the
// tolerance of TestJXLVarDCTColorJPEG.
func TestJXLRecompressJPEGDefaultCorrelation(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, c.Image, &jpeg.Options{Quality: 90}); err != nil {
				t.Fatal(err)
			}
			j, err := jpegdata.Decode(buf.Bytes(), jpegMaxBlocks)
			if err != nil {
				t.Fatal(err)
			}
			if len(j.Components) != 3 {
				t.Skipf("JPEG file of %d components", len(j.Components))
			}
			buf.Reset()
			if err := jxl.RecompressJPEGDefaultCorrelation(&buf, j); err != nil {
				t.Fatal(err)
			}
			data := buf.Bytes()
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			h := &fr.Header
			cs := h.ChromaSubsampling
			if h.ColorTransform != jxl.ColorTransformYCbCr || cs.HShift(1) != 0 || cs.VShift(1) != 0 || cs.HShift(0) != 1 || cs.VShift(0) != 1 || cs.HShift(2) != 1 || cs.VShift(2) != 1 {
				t.Fatalf("frame of colour transform %v and chroma subsampling %v", h.ColorTransform, cs)
			}
			got, err := reconstructColor(p, fr)
			if err != nil {
				t.Fatal(err)
			}
			checkColor(t, got, djxlColor(t, data), 2e-5)
		})
	}
}
