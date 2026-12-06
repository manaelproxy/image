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
	"path/filepath"
	"sync/atomic"
	"testing"

	"manael.org/x/image/jpegxl"
)

// TestJPEGXLRecompressJPEGDjxl recompresses the JPEG files of
// recompressInputs with jpegxl.RecompressJPEG, which must return an
// UnsupportedError, without writing anything, for those that cjxl
// --lossless_jpeg=1 rejects, and must recompress the others:
//
//   - jxlinfo must read the file as the Go packages read it, with its
//     'jbrd' box before the first frame.
//   - djxl must write the JPEG file again from it byte for byte.
//   - jpegxl.Decode must decode it to the samples that djxl decodes,
//     oriented as djxl orients them, within the tolerance of the lossy
//     files of TestJPEGXLDecodeCjxl.
//   - jpegxl.DecodeAll must return the ICC profile, the first Exif and the
//     first XMP of the file with metadata.
//
// It logs the sizes of the JPEG files and of the files that
// jpegxl.RecompressJPEG writes, which docs/benchmarks.md records.
func TestJPEGXLRecompressJPEGDjxl(t *testing.T) {
	var jpegSize, jxlSize atomic.Int64
	var files, unsupported atomic.Int32
	t.Run("files", func(t *testing.T) {
		for _, in := range recompressInputs(t) {
			t.Run(in.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeFile(t, dir, "in.jpg", in.data)
				_, cjxlErr := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl")
				var buf bytes.Buffer
				err := jpegxl.RecompressJPEG(&buf, bytes.NewReader(in.data))
				var ue jpegxl.UnsupportedError
				switch {
				case cjxlErr != nil && errors.As(err, &ue):
					if buf.Len() != 0 {
						t.Fatalf("%d bytes written with %v", buf.Len(), err)
					}
					unsupported.Add(1)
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
				p, _, err := checkJXLInfo(t, data)
				if err != nil {
					t.Fatal(err)
				}
				checkJPEGXLDecode(t, data, p.headers, jpegxlLossyTolerance(p.headers.Metadata.BitDepth.BitsPerSample))
				if in.metadata {
					a, err := jpegxl.DecodeAll(bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(a.ICCProfile, in.icc) || !bytes.Equal(a.Exif, in.exif) || !bytes.Equal(a.XMP, in.xmp) {
						t.Errorf("jpegxl.DecodeAll returns an ICC profile of %d bytes, Exif %q and XMP %q, want %d bytes, %q and %q", len(a.ICCProfile), a.Exif, a.XMP, len(in.icc), in.exif, in.xmp)
					}
				}
				files.Add(1)
				jpegSize.Add(int64(len(in.data)))
				jxlSize.Add(int64(len(data)))
			})
		}
	})
	if j, g := jpegSize.Load(), jxlSize.Load(); j > 0 {
		t.Logf("%d JPEG files of %d bytes recompressed to %d (%.1f%%), %d not recompressed", files.Load(), j, g, 100*float64(g)/float64(j), unsupported.Load())
	}
}
