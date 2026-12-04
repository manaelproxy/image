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
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// heifCases are the avifenc settings TestHEIFAvifenc encodes the corpus
// with, and the configuration each must give.
var heifCases = []struct {
	name   string
	opts   []string
	depth  int
	planes int
	// subX and subY are the chroma subsampling.
	subX, subY bool
	premul     bool
}{
	{"420", []string{"-q", "50", "-y", "420"}, 8, 3, true, true, false},
	{"444", []string{"-q", "50", "-y", "444"}, 8, 3, false, false, false},
	{"400", []string{"-q", "50", "-y", "400"}, 8, 1, true, true, false},
	{"lossless", []string{"-l"}, 8, 3, false, false, false},
	{"10-bit-420-premultiplied", []string{"-q", "50", "-d", "10", "-y", "420", "--premultiply"}, 10, 3, true, true, true},
	{"12-bit-422", []string{"-q", "50", "-d", "12", "-y", "422"}, 12, 3, true, false, false},
}

// TestHEIFAvifenc reads the container of avifenc's output for the corpus,
// checks it against the settings avifenc was given, and writes it again
// with heif.Write, which avifdec must decode to the same pixels.
func TestHEIFAvifenc(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Alpha && c.Kind != imagetest.OddSize && c.Name != "photo-gray" {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			for _, hc := range heifCases {
				t.Run(hc.name, func(t *testing.T) {
					data := avifencEncode(t, c.Image, append([]string{"-s", "8"}, hc.opts...)...)
					f, err := heif.Read(bytes.NewReader(data), heif.WithData)
					if err != nil {
						t.Fatalf("Read: %v", err)
					}
					b := c.Image.Bounds()
					checkHEIFImage(t, "primary item", &f.Primary, b.Dx(), b.Dy(), hc.depth, hc.planes, hc.subX, hc.subY)
					if opaque := imagetest.Opaque(c.Image); opaque != (f.Alpha == nil) {
						t.Fatalf("opaque %v, alpha image %v", opaque, f.Alpha != nil)
					}
					if f.Alpha != nil {
						checkHEIFImage(t, "alpha image", f.Alpha, b.Dx(), b.Dy(), hc.depth, 1, true, true)
						if f.Premultiplied != hc.premul {
							t.Errorf("Premultiplied %v, want %v", f.Premultiplied, hc.premul)
						}
					}

					var buf bytes.Buffer
					if err := heif.Write(&buf, f); err != nil {
						t.Fatalf("Write: %v", err)
					}
					want := avifdecDecode(t, data)
					got := avifdecDecode(t, buf.Bytes())
					if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("avifdec output of heif.Write against that of avifenc: %v %v", d, err)
					}
				})
			}
		})
	}
}

// TestHEIFAvifencSequence reads the image sequences that avifenc writes
// from the canvases of the first sequence of the corpus, in each of
// avifSequenceVariants, which have frames that are not key frames, and
// writes each again with heif.Write, with its first frame as the image
// items, which heif.Read must read back as it read avifenc's, and which
// avifdec must decode to the same frames, durations and repeat count.
func TestHEIFAvifencSequence(t *testing.T) {
	s := imagetest.Sequences()[0]
	canvases := s.Canvases()
	for _, v := range avifSequenceVariants {
		t.Run(v.name, func(t *testing.T) {
			dir := t.TempDir()
			args := append([]string{"-s", "8", "-q", "50"}, v.args...)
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
			data := readFile(t, filepath.Join(dir, "out.avif"))
			f, err := heif.Read(bytes.NewReader(data), heif.WithSequence)
			if err != nil || f.Sequence == nil {
				t.Fatalf("Read: %+v, %v; want a sequence", f, err)
			}
			sq := f.Sequence
			file := &heif.File{
				Primary: heif.Image{
					Width: sq.Color.Width, Height: sq.Color.Height, Config: sq.Color.Config, Color: sq.Color.Color,
					Data: sq.Color.Samples[0].Data,
				},
				Premultiplied: sq.Premultiplied,
				Metadata:      f.Metadata,
				Sequence:      sq,
			}
			if a := sq.Alpha; a != nil {
				file.Alpha = &heif.Image{Width: a.Width, Height: a.Height, Config: a.Config, Data: a.Samples[0].Data}
			}
			var buf bytes.Buffer
			if err := heif.Write(&buf, file); err != nil {
				t.Fatalf("Write: %v", err)
			}
			again, err := heif.Read(bytes.NewReader(buf.Bytes()), heif.WithSequence)
			if err != nil || !reflect.DeepEqual(again, f) {
				t.Fatalf("Read of Write's output: %+v, %v; want %+v", again, err, f)
			}
			want, got := avifdecFrames(t, data), avifdecFrames(t, buf.Bytes())
			if len(got) != len(want) {
				t.Fatalf("avifdec decoded %d frames of heif.Write's output, %d of avifenc's", len(got), len(want))
			}
			for i := range got {
				if !samePlanes(got[i], want[i]) {
					t.Errorf("frame %d: avifdec output of heif.Write against that of avifenc differs", i)
				}
			}
			if gi, wi := avifdecInfo(t, buf.Bytes()), avifdecInfo(t, data); !reflect.DeepEqual(gi, wi) {
				t.Errorf("avifdec --info of heif.Write's output %+v, of avifenc's %+v", gi, wi)
			}
		})
	}
}

func checkHEIFImage(t *testing.T, what string, m *heif.Image, w, h, depth, planes int, subX, subY bool) {
	t.Helper()
	if int(m.Width) != w || int(m.Height) != h {
		t.Errorf("%s: %dx%d, want %dx%d", what, m.Width, m.Height, w, h)
	}
	c := &m.Config
	if c.BitDepth() != depth || c.NumPlanes() != planes || c.ChromaSubsamplingX != subX || c.ChromaSubsamplingY != subY {
		t.Errorf("%s: %d bits, %d planes, subsampling %v %v; want %d, %d, %v %v",
			what, c.BitDepth(), c.NumPlanes(), c.ChromaSubsamplingX, c.ChromaSubsamplingY, depth, planes, subX, subY)
	}
	// AV1 image item data starts with a temporal delimiter or sequence
	// header OBU (AV1 specification, Section 5.3.1).
	if len(m.Data) == 0 || (m.Data[0]>>3&15 != 1 && m.Data[0]>>3&15 != 2) {
		t.Errorf("%s: item data does not start with a temporal delimiter or sequence header", what)
	}
}

// TestHEIFAvifencUnsupported checks that what avifenc writes outside the
// still-image scope is rejected rather than read as a still image.
func TestHEIFAvifencUnsupported(t *testing.T) {
	m := imagetest.Corpus()[1].Image // photo-rgba, 256x192
	t.Run("grid", func(t *testing.T) {
		data := avifencEncode(t, m, "-s", "8", "--grid", "2x2")
		checkUnsupported(t, data)
	})
	t.Run("sequence", func(t *testing.T) {
		dir := t.TempDir()
		writeInputPNG(t, dir, "a.png", m)
		writeInputPNG(t, dir, "b.png", imagetest.Corpus()[2].Image)
		avifenc.run(t, dir, "-s", "8", "a.png", "b.png", "out.avif")
		checkUnsupported(t, readFile(t, filepath.Join(dir, "out.avif")))
	})
}

func checkUnsupported(t *testing.T, data []byte) {
	t.Helper()
	for _, d := range []heif.Detail{heif.HeadersOnly, heif.WithData, heif.WithMetadata} {
		_, err := heif.Read(bytes.NewReader(data), d)
		var ue heif.UnsupportedError
		if !errors.As(err, &ue) {
			t.Errorf("Read(detail %d) returned %v, want an UnsupportedError", d, err)
		}
	}
}
