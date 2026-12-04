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
	"reflect"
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
	g.Primary.Data = nil
	if f.Alpha != nil {
		a := *f.Alpha
		a.Data = nil
		g.Alpha = &a
	}
	return &g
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
