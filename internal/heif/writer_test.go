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
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
)

// checkRoundTrip writes f, reads it back with and without data, and
// checks that both return f.
func checkRoundTrip(t *testing.T, f *File) []byte {
	t.Helper()
	b := mustWrite(t, f)
	full, errFull, head, errHead := readBoth(b)
	if errFull != nil || errHead != nil {
		t.Fatalf("Read: %v, without data: %v", errFull, errHead)
	}
	if !reflect.DeepEqual(full, f) {
		t.Errorf("Read returned\n%+v\nwant\n%+v", full, f)
	}
	if !reflect.DeepEqual(head, withoutData(f)) {
		t.Errorf("Read without data returned\n%+v\nwant\n%+v", head, withoutData(f))
	}
	return b
}

// withoutData returns a copy of f with no item data.
func withoutData(f *File) *File {
	g := *f
	g.Primary = imageWithoutData(f.Primary)
	if f.Alpha != nil {
		a := imageWithoutData(*f.Alpha)
		g.Alpha = &a
	}
	return &g
}

// imageWithoutData returns m without its data, or the data of the tiles
// of a grid.
func imageWithoutData(m Image) Image {
	m.Data = nil
	if m.Grid != nil {
		g := *m.Grid
		g.Tiles = make([]Image, len(m.Grid.Tiles))
		for i, t := range m.Grid.Tiles {
			g.Tiles[i] = imageWithoutData(t)
		}
		m.Grid = &g
	}
	return m
}

func TestWriteRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		f    func() *File
	}{
		{"opaque", func() *File { return testFile(false) }},
		{"no colour information", func() *File {
			f := testFile(false)
			f.Primary.Color = nil
			return f
		}},
		{"alpha", func() *File { return testFile(true) }},
		{"premultiplied alpha", func() *File {
			f := testFile(true)
			f.Premultiplied = true
			return f
		}},
		{"10-bit", func() *File {
			f := testFile(true)
			f.Primary.Config.HighBitdepth = true
			f.Alpha.Config.HighBitdepth = true
			return f
		}},
		{"12-bit 4:2:2", func() *File {
			f := testFile(false)
			f.Primary.Config = AV1Config{SeqProfile: 2, SeqLevelIdx0: 8, SeqTier0: true, HighBitdepth: true, TwelveBit: true, ChromaSubsamplingX: true}
			return f
		}},
		{"monochrome", func() *File {
			f := testFile(false)
			f.Primary.Config = mono8
			return f
		}},
		{"4:4:4 with presentation delay and config OBUs", func() *File {
			f := testFile(false)
			f.Primary.Config = AV1Config{SeqProfile: 1, SeqLevelIdx0: 31, InitialPresentationDelayPresent: true, InitialPresentationDelayMinusOne: 9, ConfigOBUs: []byte{0x0a, 0x01, 0x00}}
			return f
		}},
		{"transforms", func() *File {
			f := testFile(true)
			f.Primary.Transforms = []Transform{
				{Kind: CleanApertureTransform, Aperture: CleanAperture{WidthN: 31, WidthD: 1, HeightN: 15, HeightD: 1, HorizOffN: -1, HorizOffD: 2, VertOffN: 1, VertOffD: 2}},
				{Kind: RotationTransform, Angle: 3},
				{Kind: MirrorTransform, Axis: 1},
			}
			f.Alpha.Transforms = []Transform{{Kind: MirrorTransform, Axis: 0}, {Kind: RotationTransform, Angle: 1}}
			return f
		}},
		{"HDR metadata", func() *File {
			f := testFile(true)
			f.Primary.MasteringDisplay = &testMDCV
			f.Primary.ContentLightLevel = &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400}
			return f
		}},
		{"largest HDR metadata", func() *File {
			f := testFile(false)
			f.Primary.MasteringDisplay = &MasteringDisplay{
				Primaries:    [3][2]uint16{{0xffff, 0xffff}, {0xffff, 0xffff}, {0xffff, 0xffff}},
				WhitePoint:   [2]uint16{0xffff, 0xffff},
				MaxLuminance: 0xffffffff, MinLuminance: 0xffffffff,
			}
			f.Primary.ContentLightLevel = &ContentLightLevel{MaxCLL: 0xffff, MaxFALL: 0xffff}
			return f
		}},
		{"largest size", func() *File {
			f := testFile(true)
			f.Primary.Width, f.Primary.Height = 1<<32-1, 1<<32-1
			f.Alpha.Width, f.Alpha.Height = 1<<32-1, 1<<32-1
			return f
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkRoundTrip(t, tt.f())
		})
	}
}

// testMetadata is an ICC profile, Exif and XMP, which Write does not
// parse.
var testMetadata = Metadata{
	ICCProfile: []byte("an ICC profile"),
	Exif:       []byte("MM\x00*\x00\x00\x00\x08exif"),
	XMP:        []byte("<x:xmpmeta/>"),
}

// TestWriteMetadata checks that Read returns the metadata that Write
// writes, with and without an alpha image, and the File without its
// metadata unless it is told to read it.
func TestWriteMetadata(t *testing.T) {
	for _, alpha := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			md   Metadata
		}{
			{"all", testMetadata},
			{"ICC profile", Metadata{ICCProfile: testMetadata.ICCProfile}},
			{"Exif", Metadata{Exif: testMetadata.Exif}},
			{"XMP", Metadata{XMP: testMetadata.XMP}},
			{"Exif and XMP", Metadata{Exif: testMetadata.Exif, XMP: testMetadata.XMP}},
			{"Exif of any bytes", Metadata{Exif: []byte("not TIFF")}},
		} {
			t.Run(fmt.Sprintf("alpha=%v/%s", alpha, tc.name), func(t *testing.T) {
				f := testFile(alpha)
				f.Premultiplied = alpha
				f.Metadata = tc.md
				b := mustWrite(t, f)
				got, err := Read(bytes.NewReader(b), WithMetadata)
				if err != nil {
					t.Fatalf("Read: %v", err)
				}
				if !reflect.DeepEqual(got, f) {
					t.Errorf("Read returned\n%+v\nwant\n%+v", got, f)
				}
				want := *f
				want.Metadata = Metadata{}
				full, errFull, head, errHead := readBoth(b)
				if errFull != nil || errHead != nil {
					t.Fatalf("Read: %v, without data: %v", errFull, errHead)
				}
				if !reflect.DeepEqual(full, &want) || !reflect.DeepEqual(head, withoutData(&want)) {
					t.Errorf("Read without metadata returned\n%+v\nand without data\n%+v", full, head)
				}
			})
		}
	}
}

// TestWriteMetadataLayout checks the items and properties that hold the
// metadata: a 'colr' property of colour_type 'prof' of the primary item
// alone, an 'Exif' item and a 'mime' item of XMP after the image items,
// each with a 'cdsc' reference to the primary item, and their data after
// the image data, the Exif behind an exif_tiff_header_offset of 0.
func TestWriteMetadataLayout(t *testing.T) {
	f := testFile(true)
	f.Metadata = testMetadata
	tree := parseTree(t, mustWrite(t, f))

	var props []string
	for _, n := range find(t, tree, "meta", "iprp", "ipco").kids {
		props = append(props, n.typ+":"+string(n.data[:min(4, len(n.data))]))
	}
	want := []string{"ispe:\x00\x00\x00\x00", "pixi:\x00\x00\x00\x00", "av1C:\x81\x04\x0c\x00", "colr:nclx", "colr:prof", "pixi:\x00\x00\x00\x00", "av1C:\x81\x04\x1c\x00", "auxC:\x00\x00\x00\x00"}
	if !reflect.DeepEqual(props, want) {
		t.Errorf("properties %q, want %q", props, want)
	}
	prof := find(t, tree, "meta", "iprp", "ipco").kids[4]
	if !bytes.Equal(prof.data, cat([]byte("prof"), testMetadata.ICCProfile)) {
		t.Errorf("'colr' property %q, want the profile", prof.data)
	}
	// ipma: entry_count 2, the primary item with five properties, the
	// fifth the profile, and the alpha image with four, none of them the
	// profile.
	ipma := find(t, tree, "meta", "iprp", "ipma").data
	if wantIpma := cat(u32(0), u32(2), u16(1), []byte{5, 1, 2, 0x83, 4, 5}, u16(2), []byte{4, 1, 6, 0x87, 8}); !bytes.Equal(ipma, wantIpma) {
		t.Errorf("'ipma' % x, want % x", ipma, wantIpma)
	}

	var infes [][]byte
	for _, n := range find(t, tree, "meta", "iinf").kids {
		infes = append(infes, n.data)
	}
	wantInfes := [][]byte{
		cat(u32(2<<24), u16(1), u16(0), []byte("av01\x00")),
		cat(u32(2<<24), u16(2), u16(0), []byte("av01\x00")),
		cat(u32(2<<24), u16(3), u16(0), []byte("Exif\x00")),
		cat(u32(2<<24), u16(4), u16(0), []byte("mime\x00application/rdf+xml\x00")),
	}
	if !reflect.DeepEqual(infes, wantInfes) {
		t.Errorf("'infe' boxes %q, want %q", infes, wantInfes)
	}
	var refs []string
	for _, n := range find(t, tree, "meta", "iref").kids {
		refs = append(refs, fmt.Sprintf("%s % x", n.typ, n.data))
	}
	if wantRefs := []string{"auxl 00 02 00 01 00 01", "cdsc 00 03 00 01 00 01", "cdsc 00 04 00 01 00 01"}; !reflect.DeepEqual(refs, wantRefs) {
		t.Errorf("references %q, want %q", refs, wantRefs)
	}
	data := cat(f.Primary.Data, f.Alpha.Data, u32(0), testMetadata.Exif, testMetadata.XMP)
	if !bytes.Equal(find(t, tree, "mdat").data, data) {
		t.Error("'mdat' does not hold the item data in order")
	}
}

// TestWriteLayout checks the boxes Write emits against AVIF Section 9.1.1
// and the brands against Sections 6.2, 7 and 8.
func TestWriteLayout(t *testing.T) {
	tests := []struct {
		name   string
		f      func() *File
		brands string
	}{
		{"Main profile", func() *File { return testFile(true) }, "avif\x00\x00\x00\x00avifmif1miafMA1B"},
		{"Main profile level 5.1", func() *File {
			f := testFile(false)
			f.Primary.Config.SeqLevelIdx0 = 13
			return f
		}, "avif\x00\x00\x00\x00avifmif1miafMA1B"},
		{"Main profile level 5.2", func() *File {
			f := testFile(false)
			f.Primary.Config.SeqLevelIdx0 = 14
			return f
		}, "avif\x00\x00\x00\x00avifmif1miaf"},
		{"monochrome", func() *File {
			f := testFile(false)
			f.Primary.Config = mono8
			return f
		}, "avif\x00\x00\x00\x00avifmif1miafMA1B"},
		{"High profile with Main profile alpha", func() *File {
			f := testFile(true)
			f.Primary.Config = AV1Config{SeqProfile: 1, SeqLevelIdx0: 16}
			return f
		}, "avif\x00\x00\x00\x00avifmif1miafMA1A"},
		{"High profile level 6.1", func() *File {
			f := testFile(false)
			f.Primary.Config = AV1Config{SeqProfile: 1, SeqLevelIdx0: 17}
			return f
		}, "avif\x00\x00\x00\x00avifmif1miaf"},
		{"Professional profile", func() *File {
			f := testFile(false)
			f.Primary.Config = AV1Config{SeqProfile: 2, SeqLevelIdx0: 4, ChromaSubsamplingX: true}
			return f
		}, "avif\x00\x00\x00\x00avifmif1miaf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.f()
			tree := parseTree(t, mustWrite(t, f))
			var top []string
			for _, n := range tree {
				top = append(top, n.typ)
			}
			if want := []string{"ftyp", "meta", "mdat"}; !reflect.DeepEqual(top, want) {
				t.Errorf("boxes %q, want %q", top, want)
			}
			if got := string(tree[0].data); got != tt.brands {
				t.Errorf("'ftyp' %q, want %q", got, tt.brands)
			}
			var inMeta []string
			for _, n := range find(t, tree, "meta").kids {
				inMeta = append(inMeta, n.typ)
			}
			want := []string{"hdlr", "pitm", "iloc", "iinf", "iprp"}
			if f.Alpha != nil {
				want = []string{"hdlr", "pitm", "iloc", "iinf", "iref", "iprp"}
			}
			if !reflect.DeepEqual(inMeta, want) {
				t.Errorf("boxes in 'meta' %q, want %q", inMeta, want)
			}
			data := f.Primary.Data
			if f.Alpha != nil {
				data = cat(data, f.Alpha.Data)
			}
			if !bytes.Equal(tree[2].data, data) {
				t.Error("'mdat' does not hold the item data in order")
			}
		})
	}
}

// TestWriteSharesProperties checks that an alpha image of the primary
// item's size refers to the same 'ispe' property rather than a copy.
func TestWriteSharesProperties(t *testing.T) {
	tree := parseTree(t, mustWrite(t, testFile(true)))
	var types []string
	for _, n := range find(t, tree, "meta", "iprp", "ipco").kids {
		types = append(types, n.typ)
	}
	if want := []string{"ispe", "pixi", "av1C", "colr", "pixi", "av1C", "auxC"}; !reflect.DeepEqual(types, want) {
		t.Errorf("properties %q, want %q", types, want)
	}
}

func TestWriteErrors(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *File)
		kind   string
	}{
		{"zero width", func(f *File) { f.Primary.Width = 0 }, "format"},
		{"zero height", func(f *File) { f.Primary.Height = 0 }, "format"},
		{"no data", func(f *File) { f.Primary.Data = nil }, "format"},
		{"no alpha data", func(f *File) { f.Alpha.Data = []byte{} }, "format"},
		{"reserved profile", func(f *File) { f.Primary.Config.SeqProfile = 3 }, "unsupported"},
		{"level out of range", func(f *File) { f.Primary.Config.SeqLevelIdx0 = 32 }, "format"},
		{"sample position out of range", func(f *File) { f.Primary.Config.ChromaSamplePosition = 4 }, "format"},
		{"delay out of range", func(f *File) {
			f.Primary.Config.InitialPresentationDelayPresent = true
			f.Primary.Config.InitialPresentationDelayMinusOne = 16
		}, "format"},
		{"delay without its flag", func(f *File) { f.Primary.Config.InitialPresentationDelayMinusOne = 1 }, "format"},
		{"twelve_bit in Main profile", func(f *File) {
			f.Primary.Config.HighBitdepth = true
			f.Primary.Config.TwelveBit = true
		}, "format"},
		{"twelve_bit without high_bitdepth", func(f *File) {
			f.Primary.Config = AV1Config{SeqProfile: 2, TwelveBit: true, ChromaSubsamplingX: true}
		}, "format"},
		{"monochrome in High profile", func(f *File) {
			f.Primary.Config = AV1Config{SeqProfile: 1, Monochrome: true, ChromaSubsamplingX: true, ChromaSubsamplingY: true}
		}, "format"},
		{"monochrome without subsampling", func(f *File) { f.Primary.Config = AV1Config{Monochrome: true} }, "format"},
		{"monochrome with sample position", func(f *File) {
			f.Primary.Config = mono8
			f.Primary.Config.ChromaSamplePosition = 1
		}, "format"},
		{"4:2:2 in Main profile", func(f *File) { f.Primary.Config.ChromaSubsamplingY = false }, "format"},
		{"4:2:0 in High profile", func(f *File) { f.Primary.Config.SeqProfile = 1 }, "format"},
		{"4:2:0 at 10 bits in Professional profile", func(f *File) {
			f.Primary.Config = AV1Config{SeqProfile: 2, HighBitdepth: true, ChromaSubsamplingX: true, ChromaSubsamplingY: true}
		}, "format"},
		{"vertical-only subsampling", func(f *File) {
			f.Primary.Config = AV1Config{SeqProfile: 2, HighBitdepth: true, TwelveBit: true, ChromaSubsamplingY: true}
		}, "format"},
		{"sample position without 4:2:0", func(f *File) {
			f.Primary.Config = AV1Config{SeqProfile: 1, ChromaSamplePosition: 2}
		}, "format"},
		{"alpha not monochrome", func(f *File) { f.Alpha.Config = opaque420 }, "format"},
		{"alpha with colour information", func(f *File) { f.Alpha.Color = &NCLX{} }, "format"},
		{"alpha with a mastering display", func(f *File) { f.Alpha.MasteringDisplay = &testMDCV }, "format"},
		{"alpha with a content light level", func(f *File) { f.Alpha.ContentLightLevel = &ContentLightLevel{} }, "format"},
		{"alpha bit depth", func(f *File) { f.Alpha.Config.HighBitdepth = true }, "format"},
		{"alpha size", func(f *File) { f.Alpha.Width++ }, "unsupported"},
		{"premultiplied without alpha", func(f *File) {
			f.Alpha = nil
			f.Premultiplied = true
		}, "format"},
		{"clap zero denominator", func(f *File) {
			f.Primary.Transforms = []Transform{{Kind: CleanApertureTransform, Aperture: CleanAperture{WidthN: 1, HeightN: 1, HeightD: 1, HorizOffD: 1, VertOffD: 1}}}
		}, "format"},
		{"clap empty", func(f *File) {
			f.Primary.Transforms = []Transform{{Kind: CleanApertureTransform, Aperture: CleanAperture{WidthD: 1, HeightN: 1, HeightD: 1, HorizOffD: 1, VertOffD: 1}}}
		}, "format"},
		{"irot angle", func(f *File) { f.Primary.Transforms = []Transform{{Kind: RotationTransform, Angle: 4}} }, "format"},
		{"imir axis", func(f *File) { f.Primary.Transforms = []Transform{{Kind: MirrorTransform, Axis: 2}} }, "format"},
		{"unknown transform", func(f *File) { f.Primary.Transforms = []Transform{{}} }, "format"},
		{"two rotations", func(f *File) {
			f.Primary.Transforms = []Transform{{Kind: RotationTransform, Angle: 1}, {Kind: RotationTransform, Angle: 1}}
		}, "format"},
		{"ICC profile too large", func(f *File) { f.Metadata.ICCProfile = make([]byte, MaxMetadataSize+1) }, "unsupported"},
		{"Exif too large", func(f *File) { f.Metadata.Exif = make([]byte, MaxMetadataSize+1) }, "unsupported"},
		{"XMP too large", func(f *File) { f.Metadata.XMP = make([]byte, MaxMetadataSize+1) }, "unsupported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testFile(true)
			tt.change(f)
			var buf bytes.Buffer
			err := Write(&buf, f)
			if got := errorKind(err); got != tt.kind {
				t.Fatalf("Write returned %v (%s), want %s", err, got, tt.kind)
			}
			if buf.Len() != 0 {
				t.Errorf("Write wrote %d bytes before failing", buf.Len())
			}
		})
	}
}

// failingWriter fails the write that would take it past n bytes, and
// counts the writes after that.
type failingWriter struct {
	n     int
	after int
	err   bool
}

var errWrite = errors.New("write failed")

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.err {
		w.after++
		return 0, errWrite
	}
	if len(p) > w.n {
		w.err = true
		return w.n, errWrite
	}
	w.n -= len(p)
	return len(p), nil
}

// TestWriteWriterError checks that an error from the writer is returned as
// is and that nothing is written after it.
func TestWriteWriterError(t *testing.T) {
	f := testFile(true)
	f.Metadata = testMetadata
	size := len(mustWrite(t, f))
	md := len(testMetadata.Exif) + 4 + len(testMetadata.XMP)
	for _, n := range []int{0, 10, size - md - len(f.Alpha.Data) - 1, size - md - 1, size - len(testMetadata.XMP) - 1, size - 1} {
		w := &failingWriter{n: n}
		if err := Write(w, f); err != errWrite {
			t.Errorf("failing after %d bytes: Write returned %v", n, err)
		}
		if w.after != 0 {
			t.Errorf("failing after %d bytes: Write wrote %d more times", n, w.after)
		}
	}
}

// maxUint64 is a variable, so that the loop counts made from it compile
// where an int is 32 bits, where the tests that use them do not run.
var maxUint64 uint64 = math.MaxUint64

// testSequenceFile returns a File of a Sequence of n samples of
// durations 40, 50, 60 and so on in a timescale of 1000, every one a sync
// sample, with an alpha track if alpha, whose image items are its first
// frame.
func testSequenceFile(n int, alpha bool) *File {
	f := testFile(alpha)
	s := &Sequence{
		Color:     Track{Width: 33, Height: 17, Config: opaque420, Color: f.Primary.Color, Timescale: 1000},
		LoopCount: 1,
	}
	for i := range n {
		s.Color.Samples = append(s.Color.Samples, Sample{Data: testData(60+i, byte(i)), Duration: uint32(40 + 10*i), Sync: true})
	}
	f.Primary.Data = s.Color.Samples[0].Data
	if alpha {
		s.Alpha = &Track{Width: 33, Height: 17, Config: mono8, Timescale: 1000}
		for i := range n {
			s.Alpha.Samples = append(s.Alpha.Samples, Sample{Data: testData(20+i, byte(100+i)), Duration: uint32(40 + 10*i), Sync: true})
		}
		f.Alpha.Data = s.Alpha.Samples[0].Data
	}
	f.Sequence = s
	return f
}

// itemsOf returns what Read returns for the items of the sequence file
// b, WithMetadata, which it reads once the 'avis' brand and the 'moov'
// box are hidden from it.
func itemsOf(t *testing.T, b []byte) *File {
	t.Helper()
	tree := parseTree(t, b)
	tree[0].data = bytes.ReplaceAll(tree[0].data, []byte("avis"), []byte("avif"))
	find(t, tree, "moov").typ = "free"
	f, err := Read(bytes.NewReader(treeBytes(tree)), WithMetadata)
	if err != nil {
		t.Fatalf("Read of the items: %v", err)
	}
	return f
}

// TestWriteSequenceRoundTrip checks that Read returns the Sequence that
// Write writes, with the metadata of the File, and the image items that
// it writes beside it.
func TestWriteSequenceRoundTrip(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *File)
	}{
		{"one sample", func(f *File) {
			f.Sequence.Color.Samples = f.Sequence.Color.Samples[:1]
			f.Sequence.Alpha.Samples = f.Sequence.Alpha.Samples[:1]
		}},
		{"opaque", func(f *File) { f.Alpha, f.Sequence.Alpha = nil, nil }},
		{"alpha", func(*File) {}},
		{"premultiplied", func(f *File) { f.Premultiplied, f.Sequence.Premultiplied = true, true }},
		{"monochrome", func(f *File) {
			f.Primary.Config, f.Sequence.Color.Config = mono8, mono8
			f.Alpha, f.Sequence.Alpha = nil, nil
		}},
		{"no colour information", func(f *File) { f.Primary.Color, f.Sequence.Color.Color = nil, nil }},
		{"equal durations", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				for i := range tr.Samples {
					tr.Samples[i].Duration = 33
				}
			}
		}},
		{"durations of 0", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				for i := range tr.Samples {
					tr.Samples[i].Duration = 0
				}
			}
		}},
		{"infinite loop", func(f *File) { f.Sequence.LoopCount = 0 }},
		{"infinite loop of no duration", func(f *File) {
			f.Sequence.LoopCount = 0
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				for i := range tr.Samples {
					tr.Samples[i].Duration = 0
				}
			}
		}},
		{"loop count 5", func(f *File) { f.Sequence.LoopCount = 5 }},
		{"not every sample a sync sample", func(f *File) {
			f.Sequence.Color.Samples[1].Sync = false
			f.Sequence.Alpha.Samples[2].Sync = false
		}},
		{"alpha in another timescale", func(f *File) {
			a := f.Sequence.Alpha
			a.Timescale = 3000
			for i := range a.Samples {
				a.Samples[i].Duration *= 3
			}
		}},
		{"10-bit", func(f *File) {
			for _, c := range []*AV1Config{&f.Primary.Config, &f.Alpha.Config, &f.Sequence.Color.Config, &f.Sequence.Alpha.Config} {
				c.HighBitdepth = true
			}
		}},
		{"largest size", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				tr.Width, tr.Height = 65535, 65535
			}
		}},
		{"metadata", func(f *File) { f.Metadata = testMetadata }},
		{"ICC profile alone", func(f *File) { f.Metadata = Metadata{ICCProfile: testMetadata.ICCProfile} }},
		{"64-bit durations", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				for i := range tr.Samples {
					tr.Samples[i].Duration = math.MaxUint32
				}
			}
			f.Sequence.LoopCount = 7
		}},
		{"track duration of 2³² − 1", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				tr.Samples = tr.Samples[:1]
				tr.Samples[0].Duration = math.MaxUint32
			}
		}},
		{"largest loop count", func(f *File) {
			// 3 × 5 × 17 × 257 × 65537 = 2⁶⁴ − 1, which means an
			// indefinite duration, and one less is the largest.
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				tr.Samples = tr.Samples[:1]
				tr.Samples[0].Duration = 3
			}
			f.Sequence.LoopCount = int(maxUint64/3 - 1)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if strings.Contains(tt.name, "loop count") && math.MaxInt == math.MaxInt32 {
				t.Skip("loop count larger than an int holds")
			}
			f := testSequenceFile(3, true)
			tt.change(f)
			b := mustWrite(t, f)
			got, err := Read(bytes.NewReader(b), WithSequence)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if want := (&File{Sequence: f.Sequence, Metadata: f.Metadata}); !reflect.DeepEqual(got, want) {
				t.Errorf("Read returned\n%+v\nwant\n%+v", got, want)
			}
			items := itemsOf(t, b)
			want := *f
			want.Sequence = nil
			if !reflect.DeepEqual(items, &want) {
				t.Errorf("Read of the items returned\n%+v\nwant\n%+v", items, &want)
			}
		})
	}
}

// TestWriteSequenceLayout checks the boxes and the brands of a sequence
// file, and the 'mdat' box, which holds the samples of the colour track,
// then those of the alpha track, then the data of the metadata items.
func TestWriteSequenceLayout(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *File)
		brands string
	}{
		{"Main profile", func(*File) {}, "avis\x00\x00\x00\x00avifavisaviomsf1miafmif1MA1B"},
		{"level 5.2", func(f *File) { f.Primary.Config.SeqLevelIdx0, f.Sequence.Color.Config.SeqLevelIdx0 = 14, 14 }, "avis\x00\x00\x00\x00avifavisaviomsf1miafmif1"},
		{"High profile", func(f *File) {
			c := AV1Config{SeqProfile: 1, SeqLevelIdx0: 13}
			f.Primary.Config, f.Sequence.Color.Config = c, c
		}, "avis\x00\x00\x00\x00avifavisaviomsf1miafmif1MA1A"},
		{"High profile level 6.0", func(f *File) {
			c := AV1Config{SeqProfile: 1, SeqLevelIdx0: 16}
			f.Primary.Config, f.Sequence.Color.Config = c, c
		}, "avis\x00\x00\x00\x00avifavisaviomsf1miafmif1"},
		{"not every sample a sync sample", func(f *File) { f.Sequence.Color.Samples[2].Sync = false }, "avis\x00\x00\x00\x00avifavismsf1miafmif1MA1B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testSequenceFile(3, true)
			f.Metadata = testMetadata
			tt.change(f)
			tree := parseTree(t, mustWrite(t, f))
			var top []string
			for _, n := range tree {
				top = append(top, n.typ)
			}
			if want := []string{"ftyp", "meta", "moov", "mdat"}; !reflect.DeepEqual(top, want) {
				t.Errorf("boxes %q, want %q", top, want)
			}
			if got := string(tree[0].data); got != tt.brands {
				t.Errorf("'ftyp' %q, want %q", got, tt.brands)
			}
			var data []byte
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				for _, s := range tr.Samples {
					data = append(data, s.Data...)
				}
			}
			data = cat(data, u32(0), testMetadata.Exif, testMetadata.XMP)
			if !bytes.Equal(tree[3].data, data) {
				t.Error("'mdat' does not hold the samples and the metadata in order")
			}
			moov := parseTree(t, tree[2].data)
			var types []string
			for _, n := range moov {
				types = append(types, n.typ)
			}
			if want := []string{"mvhd", "trak", "trak"}; !reflect.DeepEqual(types, want) {
				t.Errorf("boxes in 'moov' %q, want %q", types, want)
			}
			for i, want := range [][]string{{"tkhd", "edts", "mdia"}, {"tkhd", "tref", "edts", "mdia"}} {
				types = nil
				for _, n := range parseTree(t, moov[1+i].data) {
					types = append(types, n.typ)
				}
				if !reflect.DeepEqual(types, want) {
					t.Errorf("boxes in 'trak' %d %q, want %q", i, types, want)
				}
			}
		})
	}
}

// TestWriteSequenceSampleEntry checks the sample entries of the tracks
// that Write writes: the compressorname that AV1-ISOBMFF recommends, and
// the boxes after the fields, the colour information and the ICC profile
// of the colour track and the 'auxi' box of the alpha track.
func TestWriteSequenceSampleEntry(t *testing.T) {
	f := testSequenceFile(2, true)
	f.Metadata = testMetadata
	moov := parseTree(t, find(t, parseTree(t, mustWrite(t, f)), "moov").data)
	for i, want := range [][]string{{"av1C", "colr", "colr"}, {"av1C", "auxi"}} {
		trak := parseTree(t, moov[1+i].data)
		mdia := parseTree(t, find(t, trak, "mdia").data)
		minf := parseTree(t, find(t, mdia, "minf").data)
		stbl := parseTree(t, find(t, minf, "stbl").data)
		stsd := find(t, stbl, "stsd").data
		entry := parseTree(t, stsd[8:])
		if len(entry) != 1 || entry[0].typ != "av01" {
			t.Fatalf("track %d: sample entries %+v", i, entry)
		}
		e := entry[0].data
		if name := e[42 : 42+32]; !bytes.Equal(name, compressorName[:]) {
			t.Errorf("track %d: compressorname %q", i, name)
		}
		var types []string
		for _, n := range parseTree(t, e[visualSampleEntrySize:]) {
			types = append(types, n.typ)
		}
		if !reflect.DeepEqual(types, want) {
			t.Errorf("track %d: boxes in the sample entry %q, want %q", i, types, want)
		}
	}
}

func TestWriteSequenceErrors(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *File)
		kind   string
	}{
		{"alpha image without alpha track", func(f *File) { f.Sequence.Alpha = nil }, "format"},
		{"alpha track without alpha image", func(f *File) { f.Alpha = nil }, "format"},
		{"premultiplied image item", func(f *File) { f.Premultiplied = true }, "format"},
		{"premultiplied sequence", func(f *File) { f.Sequence.Premultiplied = true }, "format"},
		{"negative loop count", func(f *File) { f.Sequence.LoopCount = -1 }, "format"},
		{"primary item data", func(f *File) { f.Primary.Data = testData(60, 9) }, "format"},
		{"alpha image data", func(f *File) { f.Alpha.Data = testData(20, 9) }, "format"},
		{"zero width", func(f *File) { f.Sequence.Color.Width = 0 }, "format"},
		{"width of 65536", func(f *File) { f.Sequence.Color.Width, f.Sequence.Alpha.Width = 65536, 65536 }, "format"},
		{"height of 65536", func(f *File) { f.Sequence.Color.Height, f.Sequence.Alpha.Height = 65536, 65536 }, "format"},
		{"timescale of 0", func(f *File) { f.Sequence.Color.Timescale = 0 }, "format"},
		{"reserved profile", func(f *File) { f.Sequence.Color.Config.SeqProfile = 3 }, "unsupported"},
		{"no samples", func(f *File) { f.Sequence.Color.Samples = nil }, "format"},
		{"too many samples", func(f *File) {
			s := f.Sequence.Color.Samples[0]
			f.Sequence.Color.Samples = make([]Sample, MaxSamples+1)
			for i := range f.Sequence.Color.Samples {
				f.Sequence.Color.Samples[i] = s
			}
		}, "unsupported"},
		{"sample without data", func(f *File) { f.Sequence.Color.Samples[1].Data = nil }, "format"},
		{"alpha sample without data", func(f *File) { f.Sequence.Alpha.Samples[2].Data = nil }, "format"},
		{"alpha not monochrome", func(f *File) { f.Sequence.Alpha.Config = opaque420 }, "format"},
		{"alpha with colour information", func(f *File) { f.Sequence.Alpha.Color = &NCLX{} }, "format"},
		{"alpha bit depth", func(f *File) { f.Sequence.Alpha.Config.HighBitdepth = true }, "format"},
		{"alpha size", func(f *File) { f.Sequence.Alpha.Width++ }, "unsupported"},
		{"alpha samples", func(f *File) { f.Sequence.Alpha.Samples = f.Sequence.Alpha.Samples[:2] }, "unsupported"},
		{"alpha durations", func(f *File) { f.Sequence.Alpha.Samples[1].Duration++ }, "unsupported"},
		{"repeated sequence of no duration", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				for i := range tr.Samples {
					tr.Samples[i].Duration = 0
				}
			}
			f.Sequence.LoopCount = 2
		}, "format"},
		{"loop count past 64 bits", func(f *File) {
			if math.MaxInt == math.MaxInt32 {
				f.Sequence.LoopCount = -1
				return
			}
			f.Sequence.LoopCount = int(maxUint64/120 + 1)
		}, "format"},
		{"loop count of an indefinite duration", func(f *File) {
			for _, tr := range []*Track{&f.Sequence.Color, f.Sequence.Alpha} {
				tr.Samples = tr.Samples[:1]
				tr.Samples[0].Duration = 3
			}
			if math.MaxInt == math.MaxInt32 {
				f.Sequence.LoopCount = -1
				return
			}
			f.Sequence.LoopCount = int(maxUint64 / 3)
		}, "format"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testSequenceFile(3, true)
			tt.change(f)
			var buf bytes.Buffer
			err := Write(&buf, f)
			if got := errorKind(err); got != tt.kind {
				t.Fatalf("Write returned %v (%s), want %s", err, got, tt.kind)
			}
			if buf.Len() != 0 {
				t.Errorf("Write wrote %d bytes before failing", buf.Len())
			}
		})
	}
}

func TestWriteGrid(t *testing.T) {
	f, err := Read(bytes.NewReader(func() []byte { g := smallGrid(); return g.file(t) }()), WithData)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(io.Discard, f); errorKind(err) != "unsupported" {
		t.Errorf("Write returned %v, want an UnsupportedError", err)
	}
}

// testGainMapFile returns the File of testFile with a gain map: a
// monochrome gain map image of a third of the size of the primary item,
// and an alternate rendition in BT.2100 PQ with a content light level.
func testGainMapFile(alpha bool) *File {
	f := testFile(alpha)
	f.GainMap = &GainMap{
		Image: Image{
			Width: testMapWidth, Height: testMapHeight, Config: mono8,
			Color: &NCLX{ColourPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 6, FullRange: true},
			Data:  testData(30, 3),
		},
		Metadata:          testGainMapMetadata,
		Color:             &NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true},
		ContentLightLevel: &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
	}
	return f
}

// TestWriteGainMap checks that Read returns the gain map that Write
// writes WithGainMap, and the File without it at the other levels.
func TestWriteGainMap(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *File)
	}{
		{"monochrome", func(*File) {}},
		{"alpha", func(f *File) {
			f.Alpha = testFile(true).Alpha
			f.Premultiplied = true
		}},
		{"4:2:0 with the primary item's transforms", func(f *File) {
			tr := []Transform{{Kind: RotationTransform, Angle: 1}, {Kind: MirrorTransform, Axis: 0}}
			f.Primary.Transforms = tr
			f.GainMap.Image.Config = opaque420
			f.GainMap.Image.Transforms = tr
		}},
		{"10-bit gain map of the primary item's size", func(f *File) {
			f.GainMap.Image.Width, f.GainMap.Image.Height = f.Primary.Width, f.Primary.Height
			f.GainMap.Image.Config.HighBitdepth = true
		}},
		{"alternate ICC profile and mastering display", func(f *File) {
			g := f.GainMap
			g.Color, g.ContentLightLevel = nil, nil
			g.ICCProfile, g.MasteringDisplay = []byte("an alternate profile"), &testMDCV
		}},
		{"no alternate colour", func(f *File) {
			g := f.GainMap
			g.Color, g.ContentLightLevel = nil, nil
			g.Image.Color = nil
		}},
		{"empty metadata", func(f *File) { f.GainMap.Metadata = []byte{} }},
		{"metadata of the primary item", func(f *File) { f.Metadata = testMetadata }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testGainMapFile(false)
			tt.change(f)
			b := mustWrite(t, f)
			got, err := Read(bytes.NewReader(b), WithGainMap)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if !reflect.DeepEqual(got, f) {
				t.Errorf("Read WithGainMap returned\n%+v\nwant\n%+v", got, f)
			}
			want := *f
			want.GainMap = nil
			if md, err := Read(bytes.NewReader(b), WithMetadata); err != nil || !reflect.DeepEqual(md, &want) {
				t.Errorf("Read WithMetadata returned %+v, %v; want %+v", md, err, &want)
			}
			want.Metadata = Metadata{}
			full, errFull, head, errHead := readBoth(b)
			if errFull != nil || errHead != nil {
				t.Fatalf("Read: %v, without data: %v", errFull, errHead)
			}
			if !reflect.DeepEqual(full, &want) || !reflect.DeepEqual(head, withoutData(&want)) {
				t.Errorf("Read without the gain map returned\n%+v\nand without data\n%+v", full, head)
			}
		})
	}
}

// TestWriteGainMapLayout checks the boxes of a file with a gain map
// against the layout that libavif v1.4.2 writes (avifEncoderAddImage,
// avifWriteAltrGroup and avifRWStreamWriteProperties in src/write.c): the
// 'tmap' brand last; the 'tmap' item after the alpha image and the hidden
// gain map image after it, before the metadata items; a 'dimg' reference
// from the 'tmap' item to the primary item and the gain map; the 'ispe'
// of the primary item and the colour properties of the alternate
// rendition on the 'tmap' item, without 'av1C' or 'pixi'; an 'altr'
// group of an ID after the items' that lists the 'tmap' item before the
// primary item; and the item data of the 'tmap' item, its version 0 and
// the metadata, in the 'mdat' box with the data of the other items.
func TestWriteGainMapLayout(t *testing.T) {
	f := testGainMapFile(true)
	f.Metadata = Metadata{Exif: testMetadata.Exif}
	g := f.GainMap
	tree := parseTree(t, mustWrite(t, f))

	if got, want := string(tree[0].data), "avif\x00\x00\x00\x00avifmif1miafMA1Btmap"; got != want {
		t.Errorf("'ftyp' %q, want %q", got, want)
	}
	var inMeta []string
	for _, n := range find(t, tree, "meta").kids {
		inMeta = append(inMeta, n.typ)
	}
	if want := []string{"hdlr", "pitm", "iloc", "iinf", "iref", "iprp", "grpl"}; !reflect.DeepEqual(inMeta, want) {
		t.Errorf("boxes in 'meta' %q, want %q", inMeta, want)
	}
	var infes [][]byte
	for _, n := range find(t, tree, "meta", "iinf").kids {
		infes = append(infes, n.data)
	}
	wantInfes := [][]byte{
		cat(u32(2<<24), u16(1), u16(0), []byte("av01\x00")),
		cat(u32(2<<24), u16(2), u16(0), []byte("av01\x00")),
		cat(u32(2<<24), u16(3), u16(0), []byte("tmap\x00")),
		cat(u32(2<<24|1), u16(4), u16(0), []byte("av01\x00")),
		cat(u32(2<<24), u16(5), u16(0), []byte("Exif\x00")),
	}
	if !reflect.DeepEqual(infes, wantInfes) {
		t.Errorf("'infe' boxes %q, want %q", infes, wantInfes)
	}
	var refs []string
	for _, n := range find(t, tree, "meta", "iref").kids {
		refs = append(refs, fmt.Sprintf("%s % x", n.typ, n.data))
	}
	if want := []string{"auxl 00 02 00 01 00 01", "cdsc 00 05 00 01 00 01", "dimg 00 03 00 02 00 01 00 04"}; !reflect.DeepEqual(refs, want) {
		t.Errorf("references %q, want %q", refs, want)
	}

	var props [][]byte
	for _, n := range find(t, tree, "meta", "iprp", "ipco").kids {
		props = append(props, n.bytes())
	}
	wantProps := [][]byte{
		testBox("ispe", u32(0), u32(33), u32(17)),
		testBox("pixi", u32(0), []byte{3, 8, 8, 8}),
		testBox("av1C", appendAV1Config(nil, &opaque420)),
		testBox("colr", []byte("nclx"), u16(1), u16(13), u16(6), []byte{0}),
		testBox("pixi", u32(0), []byte{1, 8}),
		testBox("av1C", appendAV1Config(nil, &mono8)),
		testBox("auxC", u32(0), []byte(AlphaAuxType+"\x00")),
		testBox("colr", []byte("nclx"), u16(9), u16(16), u16(9), []byte{0x80}),
		testBox("clli", u16(1000), u16(400)),
		testBox("ispe", u32(0), u32(testMapWidth), u32(testMapHeight)),
		testBox("colr", []byte("nclx"), u16(2), u16(2), u16(6), []byte{0x80}),
	}
	if !reflect.DeepEqual(props, wantProps) {
		t.Errorf("properties\n%q\nwant\n%q", props, wantProps)
	}
	// ipma: the primary item, the alpha image, the 'tmap' item with the
	// primary item's 'ispe' and no essential property, and the gain map
	// with the alpha image's 'pixi' and 'av1C'.
	ipma := find(t, tree, "meta", "iprp", "ipma").data
	wantIpma := cat(u32(0), u32(4),
		u16(1), []byte{4, 1, 2, 0x83, 4},
		u16(2), []byte{4, 1, 5, 0x86, 7},
		u16(3), []byte{3, 1, 8, 9},
		u16(4), []byte{4, 10, 5, 0x86, 11})
	if !bytes.Equal(ipma, wantIpma) {
		t.Errorf("'ipma' % x, want % x", ipma, wantIpma)
	}
	if got, want := find(t, tree, "meta", "grpl").kids, testBox("altr", u32(0), u32(6), u32(2), u32(3), u32(1)); len(got) != 1 || !bytes.Equal(got[0].bytes(), want) {
		t.Errorf("'grpl' holds %d boxes, want the 'altr' box % x", len(got), want)
	}
	data := cat(f.Primary.Data, f.Alpha.Data, []byte{0}, g.Metadata, g.Image.Data, u32(0), f.Metadata.Exif)
	if !bytes.Equal(find(t, tree, "mdat").data, data) {
		t.Error("'mdat' does not hold the item data in order")
	}
}

func TestWriteGainMapErrors(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *File)
		kind   string
	}{
		{"zero width", func(f *File) { f.GainMap.Image.Width = 0 }, "format"},
		{"invalid configuration", func(f *File) { f.GainMap.Image.Config.SeqProfile = 1 }, "format"},
		{"two rotations", func(f *File) {
			f.GainMap.Image.Transforms = []Transform{{Kind: RotationTransform, Angle: 1}, {Kind: RotationTransform, Angle: 1}}
		}, "format"},
		{"no data", func(f *File) { f.GainMap.Image.Data = nil }, "format"},
		{"grid", func(f *File) {
			f.GainMap.Image.Data = nil
			f.GainMap.Image.Grid = &Grid{Rows: 1, Columns: 1, Tiles: []Image{testGainMapFile(false).GainMap.Image}}
		}, "unsupported"},
		{"metadata too large", func(f *File) { f.GainMap.Metadata = make([]byte, MaxMetadataSize+1) }, "unsupported"},
		{"ICC profile too large", func(f *File) { f.GainMap.ICCProfile = make([]byte, MaxMetadataSize+1) }, "unsupported"},
		{"image sequence", func(f *File) {
			s := testSequenceFile(1, false)
			f.Primary, f.Sequence = s.Primary, s.Sequence
		}, "unsupported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testGainMapFile(false)
			tt.change(f)
			var buf bytes.Buffer
			err := Write(&buf, f)
			if got := errorKind(err); got != tt.kind {
				t.Fatalf("Write returned %v (%s), want %s", err, got, tt.kind)
			}
			if buf.Len() != 0 {
				t.Errorf("Write wrote %d bytes before failing", buf.Len())
			}
		})
	}
}
