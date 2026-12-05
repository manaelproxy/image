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

package jxl

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// testReconstructed is a JPEG XL file that recompressed a JPEG file:
// the file parsed, the reconstruction data of its 'jbrd' box, and its LF
// and HF.
type testReconstructed struct {
	p   *parsedFile
	rec *jpegReconstruction
	lf  *LF
	hf  *HF
}

// readReconstructed reads the JPEG XL file data that recompressed a JPEG
// file.
func readReconstructed(t *testing.T, data []byte) *testReconstructed {
	t.Helper()
	p, err := parseFile(data)
	if err != nil {
		t.Fatal(err)
	}
	r := &testReconstructed{p: p}
	for _, b := range p.z.Boxes() {
		if b.Type == jxlcontainer.TypeJPEGReconstruction {
			if r.rec, err = readJPEGReconstruction(b.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if r.rec == nil {
		t.Fatal("no 'jbrd' box")
	}
	fr := p.frames[len(p.frames)-1]
	if r.lf, err = decodeLF(p.codestream, p.headers, fr, nil, true, nil); err != nil {
		t.Fatal(err)
	}
	if r.hf, err = DecodeHF(p.codestream, p.headers, fr, r.lf); err != nil {
		t.Fatal(err)
	}
	return r
}

// recompressed returns the file that RecompressJPEG writes of the JPEG
// file of testJPEGs of the given name.
func recompressed(t *testing.T, name string) []byte {
	t.Helper()
	for _, f := range testJPEGs(t, 1<<16) {
		if f.name != name {
			continue
		}
		j, err := jpegdata.Decode(f.data, testMaxJPEGBlocks)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := RecompressJPEG(&buf, j); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	t.Fatalf("no test JPEG file %q", name)
	return nil
}

// TestCheckJPEGFrame checks that checkJPEGFrame returns a FormatError for
// a frame that cannot be that of a JPEG file, and nil for the frame that
// RecompressJPEG writes.
func TestCheckJPEGFrame(t *testing.T) {
	p, err := parseFile(recompressed(t, "444"))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkJPEGFrame(p.headers, p.frames[0]); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(h *Headers, fr *Frame)
		want string
	}{
		{"not last", func(h *Headers, fr *Frame) { fr.Header.IsLast = false }, "several frames"},
		{"LF frame", func(h *Headers, fr *Frame) { fr.Header.Type = LFFrame }, "several frames"},
		{"Modular", func(h *Headers, fr *Frame) { fr.Header.Encoding = Modular }, "Modular frame"},
		{"XYB image", func(h *Headers, fr *Frame) { h.Metadata.XYBEncoded = true }, "XYB frame"},
		{"XYB frame", func(h *Headers, fr *Frame) { fr.Header.ColorTransform = ColorTransformXYB }, "XYB frame"},
		{"upsampled", func(h *Headers, fr *Frame) { fr.Header.Upsampling = 2 }, "upsampled"},
		{"of an LF frame", func(h *Headers, fr *Frame) { fr.Header.Flags |= FlagUseLFFrame }, "of an LF frame"},
		{"offset", func(h *Headers, fr *Frame) { fr.Header.CustomSizeOrOrigin, fr.Header.X0 = true, 8 }, "cropped"},
		{"narrower", func(h *Headers, fr *Frame) { fr.Dimensions.Width-- }, "cropped"},
		{"too wide", func(h *Headers, fr *Frame) {
			fr.Dimensions.Width, h.Size.Width = maxJPEGDimension+1, maxJPEGDimension+1
		}, "frame of 65536×"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, fr := *p.headers, *p.frames[0]
			c.edit(&h, &fr)
			err := checkJPEGFrame(&h, &fr)
			var fe FormatError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("returned %v, want a FormatError of %q", err, c.want)
			}
		})
	}
}

// TestReconstructJPEGFrameMalformed changes what fromFrame takes from the
// frames of files that RecompressJPEG and cjxl wrote, each of which must
// return a FormatError, and checks that a DC coefficient beyond ±2047 is
// clamped.
func TestReconstructJPEGFrameMalformed(t *testing.T) {
	files := map[string][]byte{
		// Cb and Cr share a quantisation table.
		"444":      recompressed(t, "444"),
		"jpeg-cfl": readFixture(t, "jpeg-cfl.jxl"),
	}
	cases := []struct {
		name string
		edit func(r *testReconstructed)
		want string
	}{
		{"default colour correlation", func(r *testReconstructed) { r.lf.cfl.allDefault = true }, "colour correlation"},
		{"colour factor", func(r *testReconstructed) { r.lf.cfl.colorFactor = 85 }, "colour correlation"},
		{"base of X", func(r *testReconstructed) { r.lf.cfl.baseX = 0.5 }, "colour correlation"},
		{"base of B", func(r *testReconstructed) { r.lf.cfl.baseB = 1 }, "colour correlation"},
		{"LF factor of X", func(r *testReconstructed) { r.lf.cfl.yToXLF = 1 }, "colour correlation"},
		{"LF factor of B", func(r *testReconstructed) { r.lf.cfl.yToBLF = -1 }, "colour correlation"},
		{"library table", func(r *testReconstructed) { r.hf.quantTables[0].mode = quantLibrary }, "other than RAW"},
		{"denominator", func(r *testReconstructed) { r.hf.quantTables[0].rawDen *= 1.001 }, "other than RAW"},
		{"weight of 65536", func(r *testReconstructed) {
			q := &r.hf.quantTables[0]
			q.raw = slices.Clone(q.raw)
			q.raw[64+9] = 1 << 16
		}, "quantisation value 65536"},
		{"DCT16", func(r *testReconstructed) { r.hf.Groups[0].Varblocks[0].Type = DCT16 }, "varblocks other than DCT8"},
		{"AC coefficient of 4096", func(r *testReconstructed) { r.hf.Groups[0].Coeffs[1][1] = maxJPEGCoefficient + 1 }, "coefficient 4096"},
		{"AC coefficient of -4096", func(r *testReconstructed) {
			r.hf.Groups[0].Coeffs[1][len(r.hf.Groups[0].Coeffs[1])-1] = -maxJPEGCoefficient - 1
		}, "coefficient -4096"},
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			base := readReconstructed(t, data)
			if err := base.rec.fromFrame(base.p.frames[0], base.lf, base.hf); err != nil {
				t.Fatal(err)
			}
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					r := readReconstructed(t, data)
					c.edit(r)
					err := r.rec.fromFrame(r.p.frames[0], r.lf, r.hf)
					var fe FormatError
					if !errors.As(err, &fe) || !strings.Contains(err.Error(), c.want) {
						t.Errorf("returned %v, want a FormatError of %q", err, c.want)
					}
				})
			}

			t.Run("DC clamped", func(t *testing.T) {
				r := readReconstructed(t, data)
				g := &r.lf.Groups[0]
				g.quantLF[1][0] = 1 << 20
				if err := r.rec.fromFrame(r.p.frames[0], r.lf, r.hf); err != nil {
					t.Fatal(err)
				}
				if dc := r.rec.j.Components[0].Coeffs[0]; dc != maxJPEGDC {
					t.Errorf("DC coefficient %d, want %d", dc, maxJPEGDC)
				}
			})
		})
	}

	t.Run("tables that differ", func(t *testing.T) {
		r := readReconstructed(t, files["444"])
		if r.rec.quantIndex[1] != r.rec.quantIndex[2] {
			t.Fatal("Cb and Cr of different tables")
		}
		q := &r.hf.quantTables[0]
		q.raw = slices.Clone(q.raw)
		q.raw[5]++
		err := r.rec.fromFrame(r.p.frames[0], r.lf, r.hf)
		var fe FormatError
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), "different values") {
			t.Errorf("returned %v, want a FormatError of different values", err)
		}
	})
}

// TestReconstructJPEGMetadata fills the APPn segments of the ICC profile,
// the Exif and the XMP from the profile and the boxes, compressed or not,
// and checks the errors of segments and boxes that do not match.
func TestReconstructJPEGMetadata(t *testing.T) {
	icc := bytes.Repeat([]byte("icc"), 10)
	exif := []byte("\x00\x00\x00\x00II*\x00exif")
	xmp := []byte("<x:xmpmeta/>")
	brob := func(typ jxlcontainer.BoxType, payload []byte) jxlcontainer.Box {
		w := &bitWriter{}
		writeUncompressedBrotli(w, [][]byte{payload})
		return jxlcontainer.Box{Type: jxlcontainer.TypeBrotli, Data: slices.Concat(typ[:], w.b)}
	}
	exifBox := jxlcontainer.Box{Type: jxlcontainer.TypeExif, Data: exif}
	xmpBox := jxlcontainer.Box{Type: jxlcontainer.TypeXML, Data: xmp}
	// The sizes of the segments, with their marker code and length.
	iccSize := func(n int) int { return 3 + len(iccProfileTag) + 2 + n }
	exifSize := 3 + len(exifTag) + len(exif) - 4
	xmpSize := 3 + len(xmpTag) + len(xmp)
	rec := func(types []appMarkerType, sizes ...int) *jpegReconstruction {
		return &jpegReconstruction{j: &jpegdata.JPEG{Apps: make([][]byte, len(types))}, types: types, appSizes: sizes}
	}
	want := [][]byte{
		slices.Concat(iccProfileTag, []byte{1, 2}, icc[:10]),
		slices.Concat(exifTag, exif[4:]),
		slices.Concat(iccProfileTag, []byte{2, 2}, icc[10:]),
		slices.Concat(xmpTag, xmp),
	}
	types := []appMarkerType{appICC, appExif, appICC, appXMP}
	for _, c := range []struct {
		name  string
		boxes []jxlcontainer.Box
	}{
		{"boxes", []jxlcontainer.Box{exifBox, xmpBox}},
		{"brob", []jxlcontainer.Box{brob(jxlcontainer.TypeXML, xmp), brob(jxlcontainer.TypeExif, exif)}},
		{"first box", []jxlcontainer.Box{exifBox, xmpBox, {Type: jxlcontainer.TypeExif}, {Type: jxlcontainer.TypeXML}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rec(types, iccSize(10), exifSize, iccSize(len(icc)-10), xmpSize)
			if err := r.readMetadata(icc, c.boxes); err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(r.j.Apps, want, bytes.Equal) {
				t.Errorf("APPn segments %q, want %q", r.j.Apps, want)
			}
		})
	}
	t.Run("empty ICC", func(t *testing.T) {
		r := rec([]appMarkerType{appICC}, iccSize(0))
		if err := r.readMetadata(nil, nil); err != nil {
			t.Fatal(err)
		}
		if got := slices.Concat(iccProfileTag, []byte{1, 1}); !bytes.Equal(r.j.Apps[0], got) {
			t.Errorf("APPn segment %q, want %q", r.j.Apps[0], got)
		}
	})

	cases := []struct {
		name  string
		rec   *jpegReconstruction
		icc   []byte
		boxes []jxlcontainer.Box
		// want is the text of the FormatError, or of an UnsupportedError
		// if unsupported.
		want        string
		unsupported bool
	}{
		{"ICC too short", rec([]appMarkerType{appICC}, iccSize(0)-1), icc, nil, "too short", false},
		{"Exif too short", rec([]appMarkerType{appExif}, 3+len(exifTag)-1), nil, []jxlcontainer.Box{exifBox}, "too short", false},
		{"XMP too short", rec([]appMarkerType{appXMP}, 3+len(xmpTag)-1), nil, []jxlcontainer.Box{xmpBox}, "too short", false},
		{"ICC of fewer bytes", rec([]appMarkerType{appICC}, iccSize(len(icc)-1)), icc, nil, "of 29 bytes of an ICC profile of 30", false},
		{"ICC of more bytes", rec([]appMarkerType{appICC}, iccSize(len(icc)+1)), icc, nil, "of 31 bytes of an ICC profile of 30", false},
		{"ICC of none", rec([]appMarkerType{appICC}, iccSize(1)), nil, nil, "ICC profile for an image of none", true},
		{"two Exif", rec([]appMarkerType{appExif, appExif}, exifSize, exifSize), nil, []jxlcontainer.Box{exifBox}, "more than one", false},
		{"two XMP", rec([]appMarkerType{appXMP, appXMP}, xmpSize, xmpSize), nil, []jxlcontainer.Box{xmpBox}, "more than one", false},
		{"no Exif box", rec([]appMarkerType{appExif}, exifSize), nil, []jxlcontainer.Box{xmpBox}, "Exif without its box", false},
		{"no XMP box", rec([]appMarkerType{appXMP}, xmpSize), nil, []jxlcontainer.Box{brob(jxlcontainer.TypeExif, xmp)}, "XMP without its box", false},
		{"Exif box of fewer bytes", rec([]appMarkerType{appExif}, exifSize+1), nil, []jxlcontainer.Box{exifBox}, "Exif box of 12 bytes", false},
		{"XMP box of more bytes", rec([]appMarkerType{appXMP}, xmpSize-1), nil, []jxlcontainer.Box{xmpBox}, "XMP box of 12 bytes", false},
		{"brob of more bytes", rec([]appMarkerType{appXMP}, xmpSize-1), nil, []jxlcontainer.Box{brob(jxlcontainer.TypeXML, xmp)}, "of more than 11 bytes", false},
		{"brob of fewer bytes", rec([]appMarkerType{appXMP}, xmpSize+1), nil, []jxlcontainer.Box{brob(jxlcontainer.TypeXML, xmp)}, "XMP box of 12 bytes", false},
		{"brob malformed", rec([]appMarkerType{appXMP}, xmpSize), nil, []jxlcontainer.Box{{Type: jxlcontainer.TypeBrotli, Data: slices.Concat(jxlcontainer.TypeXML[:], []byte{0xff, 0xff})}}, "Brotli stream of the XMP", false},
		{"brob cut short", rec([]appMarkerType{appXMP}, xmpSize), nil, []jxlcontainer.Box{func() jxlcontainer.Box {
			b := brob(jxlcontainer.TypeXML, xmp)
			b.Data = b.Data[:len(b.Data)-2]
			return b
		}()}, "cut short", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.rec.readMetadata(c.icc, c.boxes)
			var fe FormatError
			var ue UnsupportedError
			ok := errors.As(err, &fe)
			if c.unsupported {
				ok = errors.As(err, &ue)
			}
			if !ok || !strings.Contains(err.Error(), c.want) {
				t.Errorf("returned %v, want an error of %q", err, c.want)
			}
		})
	}
}
