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
	"io"
	"path/filepath"
	"runtime"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/jpegxl"
)

// TestJPEGXLReconstructJPEGDjxl reconstructs the JPEG files of
// recompressInputs with jpegxl.ReconstructJPEG from the files that cjxl
// --lossless_jpeg=1 writes of them by default, with the 'jbrd' box
// between two 'jxlp' boxes and the Exif and the XMP of the file with
// metadata in 'brob' boxes, and from those that jpegxl.RecompressJPEG
// writes of them. It must write, byte for byte, the JPEG file that djxl
// reconstructs from the file of cjxl, and the JPEG file itself from that
// of jpegxl.RecompressJPEG. The files that cjxl rejects are skipped.
func TestJPEGXLReconstructJPEGDjxl(t *testing.T) {
	for _, in := range recompressInputs(t) {
		t.Run(in.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, "in.jpg", in.data)
			if _, err := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl"); err != nil {
				t.Skipf("cjxl rejects the file: %v", err)
			}
			djxl.run(t, dir, "--quiet", "--reconstruct_jpeg", "cjxl.jxl", "djxl.jpg")
			want := readFile(t, filepath.Join(dir, "djxl.jpg"))
			var got bytes.Buffer
			if err := jpegxl.ReconstructJPEG(&got, bytes.NewReader(readFile(t, filepath.Join(dir, "cjxl.jxl")))); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("reconstructed %d bytes from cjxl's file, not the %d that djxl writes", got.Len(), len(want))
			}

			var recompressed bytes.Buffer
			if err := jpegxl.RecompressJPEG(&recompressed, bytes.NewReader(in.data)); err != nil {
				t.Fatal(err)
			}
			got.Reset()
			if err := jpegxl.ReconstructJPEG(&got, &recompressed); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), in.data) {
				t.Fatalf("reconstructed %d bytes from the file of jpegxl.RecompressJPEG, not the %d of the JPEG file", got.Len(), len(in.data))
			}
		})
	}
}

// TestJPEGXLReconstructJPEGConformance reconstructs the JPEG files of the
// recompressed JPEG bitstreams of the libjxl conformance suite with
// jpegxl.ReconstructJPEG, which must be, byte for byte, those that djxl
// reconstructs.
func TestJPEGXLReconstructJPEGConformance(t *testing.T) {
	root := jxlConformanceDir(t)
	for _, name := range jxlReconstructConformance {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			in := filepath.Join(root, "testcases", name, "input.jxl")
			djxl.run(t, dir, "--quiet", "--reconstruct_jpeg", in, "djxl.jpg")
			var got bytes.Buffer
			if err := jpegxl.ReconstructJPEG(&got, bytes.NewReader(readFile(t, in))); err != nil {
				t.Fatal(err)
			}
			if want := readFile(t, filepath.Join(dir, "djxl.jpg")); !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("reconstructed %d bytes, not the %d that djxl writes", got.Len(), len(want))
			}
		})
	}
}

// TestJPEGXLReconstructJPEGMalformed reconstructs truncated and corrupted
// copies of the files that cjxl --lossless_jpeg=1 writes of the small
// JPEG files of recompressInputs and of the file with metadata.
// jpegxl.ReconstructJPEG must return io.ErrUnexpectedEOF, a FormatError
// or an UnsupportedError without writing anything, or, for a truncated
// copy, write the JPEG file of the whole file, and must not panic.
func TestJPEGXLReconstructJPEGMalformed(t *testing.T) {
	for _, in := range recompressInputs(t) {
		if len(in.data) > 16<<10 && !in.metadata {
			continue
		}
		t.Run(in.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, "in.jpg", in.data)
			if _, err := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl"); err != nil {
				t.Skipf("cjxl rejects the file: %v", err)
			}
			data := readFile(t, filepath.Join(dir, "cjxl.jxl"))
			// check reconstructs b, reports an error that is not
			// documented or with which anything was written, and returns
			// false only for another JPEG file than in.data written.
			check := func(b []byte) bool {
				var buf bytes.Buffer
				err := jpegxl.ReconstructJPEG(&buf, bytes.NewReader(b))
				var fe jpegxl.FormatError
				var ue jpegxl.UnsupportedError
				switch {
				case err == nil:
					return bytes.Equal(buf.Bytes(), in.data)
				case !errors.Is(err, io.ErrUnexpectedEOF) && !errors.As(err, &fe) && !errors.As(err, &ue):
					t.Errorf("returned %v", err)
				case buf.Len() != 0:
					t.Errorf("wrote %d bytes with %v", buf.Len(), err)
				}
				return true
			}
			for _, b := range imagetest.Truncations(data) {
				if !check(b) {
					t.Errorf("%d bytes: reconstructed another JPEG file", len(b))
				}
			}
			for _, b := range imagetest.Mutations(data, 5, 300) {
				_ = check(b)
			}
		})
	}
}

// TestJPEGXLReconstructJPEGAllocations checks the budget that the package
// documentation gives for jpegxl.ReconstructJPEG, 32 bytes per pixel and
// 1 MiB besides twice the file, on the files that cjxl --lossless_jpeg=1
// and jpegxl.RecompressJPEG write of the JPEG files of recompressInputs,
// and logs the files that take more than half of it.
func TestJPEGXLReconstructJPEGAllocations(t *testing.T) {
	for _, in := range recompressInputs(t) {
		dir := t.TempDir()
		writeFile(t, dir, "in.jpg", in.data)
		if _, err := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl"); err != nil {
			continue
		}
		var recompressed bytes.Buffer
		if err := jpegxl.RecompressJPEG(&recompressed, bytes.NewReader(in.data)); err != nil {
			t.Fatal(err)
		}
		for i, data := range [][]byte{readFile(t, filepath.Join(dir, "cjxl.jxl")), recompressed.Bytes()} {
			c, err := jpegxl.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s, file %d: %v", in.name, i, err)
			}
			pixels := uint64(c.Width) * uint64(c.Height)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err = jpegxl.ReconstructJPEG(io.Discard, bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("%s, file %d: %v", in.name, i, err)
			}
			n := after.TotalAlloc - before.TotalAlloc
			if limit := 32*pixels + 1<<20 + 2*uint64(len(data)); n > limit {
				t.Errorf("%s, file %d: jpegxl.ReconstructJPEG allocated %d bytes, more than %d", in.name, i, n, limit)
			}
			if 2*n > 32*pixels+1<<20 {
				t.Logf("%s, file %d: %.1f bytes per pixel", in.name, i, float64(n)/float64(pixels))
			}
		}
	}
}
