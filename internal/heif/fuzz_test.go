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

package heif

import (
	"bytes"
	"reflect"
	"testing"
)

// FuzzRead checks that Read returns a documented error or a File, and
// that a File it returns is returned again, without data too, and can be
// written and read back unchanged, with the metadata and the gain map
// that Read returns with it, but for Uncropped, which Write ignores.
// WithSequence, it checks that Read returns a Sequence within its limits,
// which Write writes, with its first frame as the image items, and Read
// returns again, or for a still file what it returns WithMetadata.
func FuzzRead(f *testing.F) {
	for _, alpha := range []bool{false, true} {
		file := testFile(alpha)
		file.Primary.Transforms = []Transform{{Kind: RotationTransform, Angle: 1}}
		var buf bytes.Buffer
		if err := Write(&buf, file); err != nil {
			f.Fatal(err)
		}
		f.Add(buf.Bytes())
	}
	// A file with each kind of metadata.
	tr := newTree(f, testFile(true))
	tr.addProperty(f, 1, false, leaf("colr", []byte("prof"), []byte("profile")))
	tr.addMetadataItem(f, 3, "Exif", []byte{0}, exifItem("Exif\x00\x00", "MM\x00*exif"), 1)
	tr.addMetadataItem(f, 4, "mime", xmpInfe, []byte("<x:xmpmeta/>"), 1)
	f.Add(tr.bytes(f))
	// Grids, with an alpha grid and with the ImageGrid in 'idat'.
	for _, g := range []testGrid{smallGrid(), {rows: 2, cols: 2, width: 32, height: 16, tileW: 16, tileH: 8, alpha: true, idat: true}} {
		f.Add(g.file(f))
	}
	// A file with a gain map.
	gm := newTestGainMap()
	f.Add(gm.file(f))
	for _, fx := range fixtures {
		b, err := readFixture(fx.name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	// Image sequences, with an alpha track and with repetition.
	c, a := colorTrack(2), alphaTrack(2)
	c.tref, c.edts, c.duration = testBox("prem", u32(2)), repeatEdit(2), 6
	f.Add(sequenceFile(nil, nil, c, a))
	c = colorTrack(3)
	c.stss, c.perChunk = cat(u32(1), u32(1)), 2
	f.Add(sequenceFile(nil, nil, c))
	f.Fuzz(func(t *testing.T, b []byte) {
		seq, errSeq := Read(bytes.NewReader(b), WithSequence)
		if k := errorKind(errSeq); k != "nil" && k != "format" && k != "unsupported" && k != "eof" {
			t.Fatalf("Read WithSequence returned %v", errSeq)
		}
		if errSeq == nil && seq.Sequence != nil {
			checkFuzzedSequence(t, seq.Sequence)
			rewriteSequence(t, seq)
			return
		}
		full, errFull, head, errHead := readBoth(b)
		for _, err := range []error{errFull, errHead} {
			if k := errorKind(err); k != "nil" && k != "format" && k != "unsupported" && k != "eof" {
				t.Fatalf("Read returned %v", err)
			}
		}
		if errFull != nil {
			return
		}
		if errHead == nil {
			gridLayout(head, full)
		}
		if errHead != nil || !reflect.DeepEqual(head, withoutData(full)) {
			t.Fatalf("Read without data returned %+v, %v; with data %+v", head, errHead, full)
		}
		// WithMetadata returns what WithData returns, and the metadata
		// besides, or an error for the metadata alone, which is
		// io.ErrUnexpectedEOF for a metadata item that extends past the
		// end of the file.
		md, errMeta := Read(bytes.NewReader(b), WithMetadata)
		if k := errorKind(errMeta); k != "nil" && k != "format" && k != "unsupported" && k != "eof" {
			t.Fatalf("Read WithMetadata returned %v", errMeta)
		}
		if errMeta == nil {
			want := *full
			want.Metadata = md.Metadata
			if !reflect.DeepEqual(md, &want) {
				t.Fatalf("Read WithMetadata returned %+v; WithData %+v", md, full)
			}
			if errSeq != nil || !reflect.DeepEqual(seq, md) {
				t.Fatalf("Read WithSequence returned %+v, %v; WithMetadata %+v", seq, errSeq, md)
			}
			for _, m := range [][]byte{md.Metadata.ICCProfile, md.Metadata.Exif, md.Metadata.XMP} {
				if m != nil && (len(m) == 0 || len(m) > MaxMetadataSize) {
					t.Fatalf("metadata of %d bytes", len(m))
				}
			}
		}
		// WithGainMap returns what WithMetadata returns, and the gain
		// map or the error that keeps it out besides.
		gm, errGM := Read(bytes.NewReader(b), WithGainMap)
		if (errGM == nil) != (errMeta == nil) || errGM != nil && errGM.Error() != errMeta.Error() {
			t.Fatalf("Read WithGainMap returned %v; WithMetadata %v", errGM, errMeta)
		}
		if errGM == nil {
			want := *md
			want.GainMap, want.GainMapError = gm.GainMap, gm.GainMapError
			if !reflect.DeepEqual(gm, &want) {
				t.Fatalf("Read WithGainMap returned %+v; WithMetadata %+v", gm, md)
			}
			if k := errorKind(gm.GainMapError); k != "nil" && k != "format" && k != "unsupported" && k != "eof" {
				t.Fatalf("Read WithGainMap returned the GainMapError %v", gm.GainMapError)
			}
			if g := gm.GainMap; g != nil && (gm.GainMapError != nil || len(g.Metadata) > MaxMetadataSize || len(g.ICCProfile) > MaxMetadataSize) {
				t.Fatalf("gain map with %d bytes of metadata, an ICC profile of %d and GainMapError %v", len(g.Metadata), len(g.ICCProfile), gm.GainMapError)
			}
		}
		src := full
		if errMeta == nil {
			src = md
		}
		if src.Primary.Grid != nil || src.Alpha != nil && src.Alpha.Grid != nil {
			// Write does not write grids.
			return
		}
		var buf bytes.Buffer
		if err := Write(&buf, src); err != nil {
			t.Fatalf("Write: %v", err)
		}
		again, err := Read(&buf, WithMetadata)
		if err != nil {
			t.Fatalf("Read of Write's output: %v", err)
		}
		// Write writes the primary item, its alpha image and its
		// metadata alone, so the file it writes holds no un-cropped
		// image.
		want := *src
		want.Uncropped = false
		if !reflect.DeepEqual(again, &want) {
			t.Fatalf("Read of Write's output returned\n%+v\nwant\n%+v", again, &want)
		}
		if errGM == nil && gm.GainMap != nil && gm.GainMap.Image.Grid == nil {
			rewriteGainMap(t, gm)
		}
	})
}

// rewriteGainMap checks that Write writes the gain map of f, which Read
// returned WithGainMap, as a file that Read returns again with it. Write
// writes no un-cropped image, but Read takes the 'tmap' item, an image
// item of the size of the primary item that is not hidden, for one when
// the primary item has a clean aperture.
func rewriteGainMap(t *testing.T, f *File) {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, f); err != nil {
		t.Fatalf("Write of a gain map: %v", err)
	}
	again, err := Read(&buf, WithGainMap)
	if err != nil {
		t.Fatalf("Read of Write's output with a gain map: %v", err)
	}
	want := *f
	want.Uncropped = false
	for _, tr := range f.Primary.Transforms {
		want.Uncropped = want.Uncropped || tr.Kind == CleanApertureTransform
	}
	if !reflect.DeepEqual(again, &want) {
		t.Fatalf("Read of Write's output with a gain map returned\n%+v\nwant\n%+v", again, &want)
	}
}

// gridLayout sets the Rows and Columns of the grids of head, which Read
// returned with HeadersOnly, to those of full, which it returned with
// data, where head has none because the ImageGrid is outside the 'idat'
// box.
func gridLayout(head, full *File) {
	for _, p := range [][2]*Image{{&head.Primary, &full.Primary}, {head.Alpha, full.Alpha}} {
		h, f := p[0], p[1]
		if h == nil || f == nil || h.Grid == nil || f.Grid == nil || h.Grid.Rows != 0 || h.Grid.Columns != 0 {
			continue
		}
		h.Grid.Rows, h.Grid.Columns = f.Grid.Rows, f.Grid.Columns
	}
}

// checkFuzzedSequence checks a Sequence that Read returned against the
// limits that Read documents.
func checkFuzzedSequence(t *testing.T, s *Sequence) {
	t.Helper()
	if s.LoopCount < 0 {
		t.Fatalf("LoopCount %d", s.LoopCount)
	}
	for _, tr := range []*Track{&s.Color, s.Alpha} {
		if tr == nil {
			continue
		}
		if n := len(tr.Samples); n == 0 || n > MaxSamples {
			t.Fatalf("%d samples", n)
		}
		if tr.Width == 0 || tr.Height == 0 || tr.Timescale == 0 {
			t.Fatalf("track of %dx%d, timescale %d", tr.Width, tr.Height, tr.Timescale)
		}
	}
	if a := s.Alpha; a != nil {
		if len(a.Samples) != len(s.Color.Samples) || !a.Config.Monochrome || a.Color != nil {
			t.Fatalf("alpha track %+v", a)
		}
	} else if s.Premultiplied {
		t.Fatal("premultiplied without an alpha track")
	}
}

// rewriteSequence writes the Sequence of f, which Read returned, with
// its first frame as the image items, and checks that Read returns it
// again, or that Write rejects it before writing anything: Write rejects
// a sample without data, which Read returns, and a loop count whose
// track duration Read rounds up to more than a 'tkhd' box holds.
func rewriteSequence(t *testing.T, f *File) {
	t.Helper()
	s := f.Sequence
	file := &File{
		Primary:       Image{Width: s.Color.Width, Height: s.Color.Height, Config: s.Color.Config, Color: s.Color.Color, Data: s.Color.Samples[0].Data},
		Premultiplied: s.Premultiplied,
		Metadata:      f.Metadata,
		Sequence:      s,
	}
	if a := s.Alpha; a != nil {
		file.Alpha = &Image{Width: a.Width, Height: a.Height, Config: a.Config, Data: a.Samples[0].Data}
	}
	var buf bytes.Buffer
	if err := Write(&buf, file); err != nil {
		if k := errorKind(err); k != "format" && k != "unsupported" {
			t.Fatalf("Write returned %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("Write wrote %d bytes before failing", buf.Len())
		}
		return
	}
	again, err := Read(&buf, WithSequence)
	if err != nil {
		t.Fatalf("Read of Write's output: %v", err)
	}
	if !reflect.DeepEqual(again, f) {
		t.Fatalf("Read of Write's output returned\n%+v\nwant\n%+v", again, f)
	}
}

// FuzzWrite checks that Write writes a File of any fields and metadata
// that Read returns again WithMetadata, or returns a FormatError or an
// UnsupportedError before writing anything. With bit 5 of opts, the File
// holds a Sequence of two samples of the image too, the second a sync
// sample unless bit 6 is set, repeated as many times as bits 6 and 7
// say, which Read returns again WithSequence.
func FuzzWrite(f *testing.F) {
	f.Add(uint32(33), uint32(17), []byte{0x04, 0x0c, 0x00}, []byte{0x04, 0x1c, 0x00}, []byte("data"), []byte("alpha"), uint8(0), []byte{}, []byte{}, []byte{})
	f.Add(uint32(1), uint32(1), []byte{0x3f, 0x40, 0x1f}, []byte{}, []byte{0}, []byte{}, uint8(0xff), []byte("icc"), []byte("MM\x00*exif"), []byte("<x:xmpmeta/>"))
	f.Add(uint32(8), uint32(8), []byte{0x04, 0x0c, 0x00}, []byte{0x04, 0x1c, 0x00}, []byte("data"), []byte("alpha"), uint8(17), []byte{}, []byte("II*\x00"), []byte{})
	f.Add(uint32(30), uint32(4), []byte{0x04, 0x0c, 0x00}, []byte{0x04, 0x1c, 0x00}, []byte("data"), []byte("alpha"), uint8(0x71), []byte("icc"), []byte("II*\x00"), []byte("xmp"))
	f.Fuzz(func(t *testing.T, width, height uint32, primary, alpha, data, alphaData []byte, opts uint8, icc, exif, xmp []byte) {
		file := &File{Primary: Image{Width: width, Height: height, Config: fuzzConfig(primary), Data: data}}
		// Read returns nil for metadata that the file does not hold or
		// holds empty.
		for _, md := range []struct {
			dst *[]byte
			src []byte
		}{{&file.Metadata.ICCProfile, icc}, {&file.Metadata.Exif, exif}, {&file.Metadata.XMP, xmp}} {
			if len(md.src) != 0 {
				*md.dst = md.src
			}
		}
		if opts&1 != 0 {
			file.Primary.Color = &NCLX{ColourPrimaries: uint16(opts), TransferCharacteristics: uint16(opts) << 3, MatrixCoefficients: 9, FullRange: opts&2 != 0}
		}
		if opts&4 != 0 {
			file.Primary.Transforms = append(file.Primary.Transforms, Transform{Kind: RotationTransform, Angle: opts >> 6})
		}
		if opts&8 != 0 {
			file.Primary.Transforms = append(file.Primary.Transforms, Transform{Kind: MirrorTransform, Axis: opts >> 7})
		}
		if len(alpha) > 0 {
			file.Alpha = &Image{Width: width, Height: height, Config: fuzzConfig(alpha), Data: alphaData}
			file.Premultiplied = opts&16 != 0
		}
		want := file
		if opts&32 != 0 {
			s := &Sequence{
				Color: Track{
					Width: width, Height: height, Config: file.Primary.Config, Color: file.Primary.Color, Timescale: width,
					Samples: []Sample{{Data: data, Duration: height, Sync: true}, {Data: data, Duration: height + 1, Sync: opts&64 == 0}},
				},
				Premultiplied: file.Premultiplied,
				LoopCount:     int(opts >> 6),
			}
			if file.Alpha != nil {
				a := file.Alpha
				s.Alpha = &Track{Width: width, Height: height, Config: a.Config, Timescale: width,
					Samples: []Sample{{Data: alphaData, Duration: height, Sync: true}, {Data: alphaData, Duration: height + 1, Sync: true}}}
			}
			file.Sequence = s
			want = &File{Sequence: s, Metadata: file.Metadata}
		}
		var buf bytes.Buffer
		err := Write(&buf, file)
		if err != nil {
			if k := errorKind(err); k != "format" && k != "unsupported" {
				t.Fatalf("Write returned %v", err)
			}
			if buf.Len() != 0 {
				t.Fatalf("Write wrote %d bytes before failing", buf.Len())
			}
			return
		}
		d := WithMetadata
		if file.Sequence != nil {
			d = WithSequence
		}
		got, err := Read(&buf, d)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Read returned\n%+v\nwant\n%+v", got, want)
		}
	})
}

// fuzzConfig builds an AV1Config from 3 bytes laid out as in an 'av1C'
// box after its first byte, and ConfigOBUs from the rest.
func fuzzConfig(b []byte) AV1Config {
	var obus []byte
	if len(b) > 3 {
		obus = b[3:]
	}
	b = append(b[:min(len(b), 3):min(len(b), 3)], 0, 0, 0)
	c, _, err := parseAV1Config(cat([]byte{0x81}, b[:3]))
	if err != nil {
		// Keep the invalid fields, so that Write sees them.
		c = AV1Config{SeqProfile: b[0] >> 5, SeqLevelIdx0: b[0] & 31, Monochrome: b[1]&0x10 != 0, TwelveBit: b[1]&0x20 != 0, ChromaSubsamplingX: b[1]&8 != 0}
	}
	c.ConfigOBUs = obus
	return c
}
