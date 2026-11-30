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

package ultrahdr

import (
	"bytes"
	"image"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

// TestConcurrentUse runs DecodeAll, Image.HDR, EncodeAll, GenerateGainMap,
// FromPQ and FromHLG from several goroutines at once, and checks that each
// call gives the result of a call on its own, so that the race detector
// job has concurrent use to check, as the package documentation allows
// it. Image.HDR and EncodeAll run both on an Image that the goroutine
// decoded and on one that every goroutine shares, and GenerateGainMap,
// FromPQ and FromHLG on images that every goroutine shares. The files
// include the two kinds of metadata, a JPEG file without a gain map, and
// the files that libultrahdr wrote.
func TestConcurrentUse(t *testing.T) {
	files := [][]byte{
		xmpFile(t, &testMetadata, false).Assemble(),
		isoFile(t, &perChannelMetadata).Assemble(),
		testBase(t, 33, 17),
	}
	for _, name := range []string{"single-channel.jpg", "multi-channel.jpg"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, b)
	}
	type job struct {
		data    []byte
		decoded *Image
		hdr     *LinearImage // nil without a gain map
		encoded []byte
	}
	var jobs []job
	for _, b := range files {
		m, err := DecodeAll(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		j := job{data: b, decoded: m, encoded: encodeAll(t, m, nil)}
		if m.GainMap != nil {
			if j.hdr, err = m.HDR(math.Inf(1)); err != nil {
				t.Fatal(err)
			}
		}
		jobs = append(jobs, j)
	}

	// An SDR and an HDR rendition in other primaries, which GenerateGainMap
	// converts, with the gain maps of both kinds that it generates from
	// them.
	sdr := testRGBA(image.Rect(0, 0, 40, 24))
	lin, err := hdrcolor.FromSRGB(sdr, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	hdr := &LinearImage{Pix: lin.Pix, Stride: lin.Stride, Rect: lin.Rect, Primaries: BT709}
	for i := range hdr.Pix {
		hdr.Pix[i] *= 1 + float32(i%7)/2
	}
	if err := hdr.ConvertPrimaries(BT2100); err != nil {
		t.Fatal(err)
	}
	options := []*GainMapOptions{nil, {Scale: 1, MultiChannel: true, Gamma: 1, OffsetSDR: 1.0 / 64, OffsetHDR: 1.0 / 64}}
	var generated []*Image
	for _, o := range options {
		m, err := GenerateGainMap(sdr, hdr, o)
		if err != nil {
			t.Fatal(err)
		}
		generated = append(generated, m)
	}
	pq, err := FromPQ(sdr, BT2100, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	hlg, err := FromHLG(sdr, BT2100, ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 4
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for _, j := range jobs {
				m, err := DecodeAll(bytes.NewReader(j.data))
				if err != nil {
					t.Error(err)
					continue
				}
				if !reflect.DeepEqual(m, j.decoded) {
					t.Error("concurrent DecodeAll decoded a different image")
				}
				// The image decoded here, and the one that every goroutine
				// shares.
				for _, m := range []*Image{m, j.decoded} {
					var buf bytes.Buffer
					if err := EncodeAll(&buf, m, nil); err != nil {
						t.Error(err)
					} else if !bytes.Equal(buf.Bytes(), j.encoded) {
						t.Error("concurrent EncodeAll wrote a different file")
					}
					if j.hdr == nil {
						continue
					}
					if h, err := m.HDR(math.Inf(1)); err != nil {
						t.Error(err)
					} else if !reflect.DeepEqual(h, j.hdr) {
						t.Error("concurrent HDR gave a different HDR rendition")
					}
				}
			}
			for k, o := range options {
				if m, err := GenerateGainMap(sdr, hdr, o); err != nil {
					t.Error(err)
				} else if !reflect.DeepEqual(m, generated[k]) {
					t.Errorf("concurrent GenerateGainMap with options %+v gave a different gain map", o)
				}
			}
			if m, err := FromPQ(sdr, BT2100, ReferenceWhite); err != nil {
				t.Error(err)
			} else if !reflect.DeepEqual(m, pq) {
				t.Error("concurrent FromPQ gave a different linear image")
			}
			if m, err := FromHLG(sdr, BT2100, ReferenceWhite, 1000); err != nil {
				t.Error(err)
			} else if !reflect.DeepEqual(m, hlg) {
				t.Error("concurrent FromHLG gave a different linear image")
			}
		})
	}
	wg.Wait()
}
