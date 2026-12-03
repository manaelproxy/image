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
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fixtures are files that avifenc wrote, recorded in THIRD_PARTY.md, with
// what Read should return for them, the data aside, and the lengths of
// their item data.
var fixtures = []struct {
	name    string
	want    File
	dataLen [2]int
}{
	{
		name: "opaque-420.avif",
		want: File{Primary: Image{
			Width: 17, Height: 13,
			Config: AV1Config{ChromaSubsamplingX: true, ChromaSubsamplingY: true},
			Color:  &NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true},
		}},
		dataLen: [2]int{68},
	},
	{
		name: "monochrome.avif",
		want: File{Primary: Image{
			Width: 17, Height: 13,
			Config: AV1Config{Monochrome: true, ChromaSubsamplingX: true, ChromaSubsamplingY: true},
			Color:  &NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true},
		}},
		dataLen: [2]int{51},
	},
	{
		name: "lossless-444.avif",
		want: File{Primary: Image{
			Width: 17, Height: 13,
			Config: AV1Config{SeqProfile: 1},
			Color:  &NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 0, FullRange: true},
		}},
		dataLen: [2]int{471},
	},
	{
		name: "alpha-10bit-premultiplied.avif",
		want: File{
			Primary: Image{
				Width: 128, Height: 96,
				Config: AV1Config{HighBitdepth: true, ChromaSubsamplingX: true, ChromaSubsamplingY: true},
				Color:  &NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true},
			},
			Alpha: &Image{
				Width: 128, Height: 96,
				Config: AV1Config{HighBitdepth: true, Monochrome: true, ChromaSubsamplingX: true, ChromaSubsamplingY: true},
			},
			Premultiplied: true,
		},
		dataLen: [2]int{357, 83},
	},
}

func readFixture(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join("testdata", name))
}

// checkOBUStart checks that item data starts with the header of a
// temporal delimiter or sequence header OBU (AV1 specification, Section
// 5.3.1), as AV1 image item data does (AVIF Section 2.1), which shows
// that its extent was found.
func checkOBUStart(t *testing.T, what string, data []byte) {
	t.Helper()
	if len(data) == 0 {
		t.Errorf("%s: no data", what)
		return
	}
	if typ := data[0] >> 3 & 15; typ != 1 && typ != 2 {
		t.Errorf("%s: data starts with OBU type %d", what, typ)
	}
}

// TestReadFixtures reads files written by an independent encoder.
func TestReadFixtures(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			b, err := readFixture(fx.name)
			if err != nil {
				t.Fatal(err)
			}
			full, errFull, head, errHead := readBoth(b)
			if errFull != nil || errHead != nil {
				t.Fatalf("Read: %v, without data: %v", errFull, errHead)
			}
			if !reflect.DeepEqual(head, &fx.want) {
				t.Errorf("Read without data returned\n%+v\nwant\n%+v", head, &fx.want)
			}
			if !reflect.DeepEqual(withoutData(full), &fx.want) {
				t.Errorf("Read returned\n%+v\nwant\n%+v", withoutData(full), &fx.want)
			}
			if len(full.Primary.Data) != fx.dataLen[0] {
				t.Errorf("primary item data is %d bytes, want %d", len(full.Primary.Data), fx.dataLen[0])
			}
			checkOBUStart(t, "primary item", full.Primary.Data)
			if full.Alpha != nil {
				if len(full.Alpha.Data) != fx.dataLen[1] {
					t.Errorf("alpha image data is %d bytes, want %d", len(full.Alpha.Data), fx.dataLen[1])
				}
				checkOBUStart(t, "alpha image", full.Alpha.Data)
			}

			// Written again, the file reads back the same, and is
			// laid out as avifenc laid it out, item data aside.
			var buf bytes.Buffer
			if err := Write(&buf, full); err != nil {
				t.Fatal(err)
			}
			again, err := Read(bytes.NewReader(buf.Bytes()), WithData)
			if err != nil || !reflect.DeepEqual(again, full) {
				t.Errorf("Read of Write's output returned %+v, %v", again, err)
			}
		})
	}
}

// TestReadFixturesMalformed reads truncated and corrupted copies of the
// fixtures, which must return a documented error or a File, and not
// panic.
func TestReadFixturesMalformed(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			b, err := readFixture(fx.name)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range imagetest.Truncations(b) {
				if _, err := Read(bytes.NewReader(p), WithData); errorKind(err) != "eof" {
					t.Errorf("%d bytes: Read returned %v", len(p), err)
				}
			}
			for i, m := range imagetest.Mutations(b, 1, 500) {
				_, errFull, _, errHead := readBoth(m)
				for _, err := range []error{errFull, errHead} {
					if k := errorKind(err); k != "nil" && k != "format" && k != "unsupported" && k != "eof" {
						t.Errorf("mutation %d: Read returned %v", i, err)
					}
				}
			}
		})
	}
}
