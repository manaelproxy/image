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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// jxlReconstructConformance are the test cases of the libjxl conformance
// suite whose files hold the reconstruction data of a JPEG file, and give
// the SHA-256 of the JPEG file that a decoder reconstructs.
var jxlReconstructConformance = []string{
	"bench_oriented_brg", "bench_oriented_brg_5", "cafe", "cafe_5", "grayscale_jpeg", "grayscale_jpeg_5",
}

// reconstructJPEG reconstructs the JPEG file that the JPEG XL file data
// recompressed with jxl.ReconstructJPEG, from the codestream and the
// boxes that jxlcontainer.Reader reads of it.
func reconstructJPEG(data []byte) ([]byte, error) {
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
	if err != nil {
		return nil, err
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = jxl.ReconstructJPEG(&buf, cs, z.Level(), z.Boxes())
	return buf.Bytes(), err
}

// TestJXLReconstructJPEGDjxl reconstructs the JPEG files that cjxl
// --lossless_jpeg=1 recompressed, of the JPEG files of recompressInputs:
// those of the tests of internal/jpegdata, which djxl writes with libjpeg
// and with sjpeg among them, and one with metadata. jxl.ReconstructJPEG
// must write, byte for byte, the JPEG file that djxl reconstructs from
// each, which predicts the chroma of a file of 4:4:4 from Y by default,
// and the JPEG file itself from what jxl.RecompressJPEG writes of it. The
// Exif and the XMP of the file with metadata are in 'brob' boxes, as
// cjxl writes them by default.
func TestJXLReconstructJPEGDjxl(t *testing.T) {
	for _, in := range recompressInputs(t) {
		t.Run(in.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, "in.jpg", in.data)
			if _, err := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl"); err != nil {
				t.Skipf("cjxl rejects the file: %v", err)
			}
			data := readFile(t, filepath.Join(dir, "cjxl.jxl"))
			djxl.run(t, dir, "--quiet", "cjxl.jxl", "djxl.jpg")
			want := readFile(t, filepath.Join(dir, "djxl.jpg"))
			got, err := reconstructJPEG(data)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("reconstructed %d bytes from cjxl's file, not the %d that djxl writes", len(got), len(want))
			}

			j, err := jpegdata.Decode(in.data, jpegMaxBlocks)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := jxl.RecompressJPEG(&buf, j); err != nil {
				t.Logf("jxl.RecompressJPEG: %v", err)
				return
			}
			if got, err = reconstructJPEG(buf.Bytes()); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, in.data) {
				t.Fatalf("reconstructed %d bytes from the file of jxl.RecompressJPEG, not the %d of the JPEG file", len(got), len(in.data))
			}
		})
	}
}

// TestJXLReconstructJPEGConformance reconstructs the JPEG files of the
// recompressed JPEG bitstreams of the libjxl conformance suite, which must
// be, byte for byte, those that djxl reconstructs, of the SHA-256 that the
// test case gives.
func TestJXLReconstructJPEGConformance(t *testing.T) {
	root := jxlConformanceDir(t)
	for _, name := range jxlReconstructConformance {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			in := filepath.Join(root, "testcases", name, "input.jxl")
			djxl.run(t, dir, "--quiet", "--reconstruct_jpeg", in, "djxl.jpg")
			want := readFile(t, filepath.Join(dir, "djxl.jpg"))
			var tc struct {
				Sums map[string]string `json:"sha256sums"`
			}
			b, err := os.ReadFile(filepath.Join(root, "testcases", name, "test.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, &tc); err != nil {
				t.Fatal(err)
			}
			got, err := reconstructJPEG(readFile(t, in))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("reconstructed %d bytes, not the %d that djxl writes", len(got), len(want))
			}
			if sum := sha256.Sum256(got); hex.EncodeToString(sum[:]) != tc.Sums["reconstructed.jpg"] {
				t.Errorf("reconstructed a JPEG file of SHA-256 %x, not the %s of the test case", sum, tc.Sums["reconstructed.jpg"])
			}
		})
	}
}

// TestJXLReconstructJPEGMalformed reconstructs truncated and corrupted
// copies of the files that cjxl --lossless_jpeg=1 writes of the small
// JPEG files of recompressInputs, of the file with metadata and of the
// conformance files, and of the 'jbrd' box and the codestream of each
// alone. jxlcontainer.Reader and jxl.ReconstructJPEG must return
// io.ErrUnexpectedEOF, a FormatError or an UnsupportedError, or succeed
// on a corrupted copy, and must not panic. A truncated file, whose
// boxes the container does not cut short, may also leave out a box that
// the reconstruction needs, which is a FormatError.
func TestJXLReconstructJPEGMalformed(t *testing.T) {
	files := map[string][]byte{}
	for _, in := range recompressInputs(t) {
		if len(in.data) > 16<<10 && !in.metadata {
			continue
		}
		dir := t.TempDir()
		writeFile(t, dir, "in.jpg", in.data)
		if _, err := cjxl.tryRun(t, dir, "--quiet", "--lossless_jpeg=1", "in.jpg", "cjxl.jxl"); err == nil {
			files[in.name] = readFile(t, filepath.Join(dir, "cjxl.jxl"))
		}
	}
	root := jxlConformanceDir(t)
	for _, name := range jxlReconstructConformance {
		files["conformance/"+name] = readFile(t, filepath.Join(root, "testcases", name, "input.jxl"))
	}
	documented := func(err error) bool {
		var fe jxl.FormatError
		var ue jxl.UnsupportedError
		var cfe jxlcontainer.FormatError
		var cue jxlcontainer.UnsupportedError
		return err == nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &fe) || errors.As(err, &ue) || errors.As(err, &cfe) || errors.As(err, &cue)
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, err := reconstructJPEG(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range imagetest.Truncations(data) {
				got, err := reconstructJPEG(b)
				if err == nil && !bytes.Equal(got, want) {
					t.Errorf("%d bytes: reconstructed another JPEG file", len(b))
				}
				if !documented(err) {
					t.Errorf("%d bytes: returned %v", len(b), err)
				}
			}
			for _, b := range imagetest.Mutations(data, 2, 200) {
				if _, err := reconstructJPEG(b); !documented(err) {
					t.Errorf("returned %v", err)
				}
			}

			z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
			if err != nil {
				t.Fatal(err)
			}
			cs, err := io.ReadAll(z)
			if err != nil {
				t.Fatal(err)
			}
			boxes := z.Boxes()
			jbrd := -1
			for i, b := range boxes {
				if b.Type == jxlcontainer.TypeJPEGReconstruction {
					jbrd = i
				}
			}
			if jbrd < 0 {
				t.Fatal("no 'jbrd' box")
			}
			reconstruct := func(cs, box []byte) error {
				bs := append([]jxlcontainer.Box{}, boxes...)
				bs[jbrd].Data = box
				return jxl.ReconstructJPEG(io.Discard, cs, z.Level(), bs)
			}
			for _, b := range imagetest.Truncations(boxes[jbrd].Data) {
				var fe jxl.FormatError
				if err := reconstruct(cs, b); !errors.As(err, &fe) {
					t.Errorf("'jbrd' box of %d bytes: returned %v, not a FormatError", len(b), err)
				}
			}
			for _, b := range imagetest.Mutations(boxes[jbrd].Data, 3, 300) {
				if err := reconstruct(cs, b); !documented(err) {
					t.Errorf("'jbrd' box: returned %v", err)
				}
			}
			for _, b := range imagetest.Truncations(cs) {
				if err := reconstruct(b, boxes[jbrd].Data); !documented(err) || err == nil {
					t.Errorf("codestream of %d bytes: returned %v", len(b), err)
				}
			}
			for _, b := range imagetest.Mutations(cs, 4, 200) {
				if err := reconstruct(b, boxes[jbrd].Data); !documented(err) {
					t.Errorf("codestream: returned %v", err)
				}
			}
		})
	}
}
