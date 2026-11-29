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
	size := len(mustWrite(t, f))
	for _, n := range []int{0, 10, size - len(f.Alpha.Data) - 1, size - 1} {
		w := &failingWriter{n: n}
		if err := Write(w, f); err != errWrite {
			t.Errorf("failing after %d bytes: Write returned %v", n, err)
		}
		if w.after != 0 {
			t.Errorf("failing after %d bytes: Write wrote %d more times", n, w.after)
		}
	}
}

func FuzzWrite(f *testing.F) {
	f.Add(uint32(33), uint32(17), []byte{0x04, 0x0c, 0x00}, []byte{0x04, 0x1c, 0x00}, []byte("data"), []byte("alpha"), uint8(0))
	f.Add(uint32(1), uint32(1), []byte{0x3f, 0x40, 0x1f}, []byte{}, []byte{0}, []byte{}, uint8(0xff))
	f.Fuzz(func(t *testing.T, width, height uint32, primary, alpha, data, alphaData []byte, opts uint8) {
		file := &File{Primary: Image{Width: width, Height: height, Config: fuzzConfig(primary), Data: data}}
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
		got, err := Read(&buf, true)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if !reflect.DeepEqual(got, file) {
			t.Fatalf("Read returned\n%+v\nwant\n%+v", got, file)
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
