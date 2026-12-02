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
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// av1Cases are the avifenc settings that TestAV1HeadersAvifenc encodes
// with, chosen to reach the parts of the sequence and frame headers that
// libaom writes for a still image: each chroma format and bit depth,
// lossless frames, tiles, delta quantizers, quantizer matrices, loop
// filter sharpness, loop restoration with both superblock sizes, screen
// content tools, and film grain.
// libaom enables segmentation for none of them; the unit tests of
// internal/av1 cover it.
var av1Cases = []struct {
	name string
	opts []string
	// tiles is the number of tiles of the colour image, or 0 for any.
	tiles int
}{
	{name: "420", opts: []string{"-q", "50", "-y", "420"}},
	{name: "444", opts: []string{"-q", "50", "-y", "444"}},
	{name: "400", opts: []string{"-q", "50", "-y", "400"}},
	{name: "lossless", opts: []string{"-l"}},
	{name: "10-bit-420", opts: []string{"-q", "50", "-d", "10", "-y", "420"}},
	{name: "12-bit-422", opts: []string{"-q", "50", "-d", "12", "-y", "422"}},
	{name: "tiles", opts: []string{"-q", "50", "-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "2"}, tiles: 8},
	{name: "slow", opts: []string{"-q", "70", "-y", "420", "-s", "2"}},
	{name: "fast", opts: []string{"-q", "20", "-y", "420", "-s", "10"}},
	{name: "delta-q", opts: []string{"-q", "50", "-y", "420", "-a", "deltaq-mode=1", "-a", "enable-chroma-deltaq=1"}},
	{name: "quantizer-matrices", opts: []string{"-q", "50", "-y", "420", "-a", "enable-qm=1", "-a", "qm-min=2"}},
	{name: "restoration", opts: []string{"-q", "40", "-y", "420", "-s", "4", "-a", "enable-restoration=1"}},
	{name: "restoration-128x128-superblocks", opts: []string{"-q", "40", "-y", "420", "-s", "4", "-a", "enable-restoration=1", "-a", "sb-size=128"}},
	{name: "sharpness", opts: []string{"-q", "50", "-y", "420", "-a", "sharpness=5", "-a", "tune=psnr"}},
	{name: "screen-content", opts: []string{"-q", "50", "-a", "tune-content=screen"}},
	{name: "film-grain", opts: []string{"-q", "50", "-y", "420", "-a", "c:film-grain-test=1"}},
	{name: "film-grain-400", opts: []string{"-q", "50", "-y", "400", "-a", "c:film-grain-test=2"}},
}

// TestAV1HeadersAvifenc parses the AV1 image items that avifenc writes
// for the corpus, checks them against the 'av1C' and 'ispe' properties
// of their container, and writes the sequence and frame headers again
// with the av1 writers, which must reproduce libaom's bytes exactly.
func TestAV1HeadersAvifenc(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Name != "photo-nagoya-castle" && c.Kind != imagetest.Alpha && c.Kind != imagetest.OddSize {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			for _, ac := range av1Cases {
				t.Run(ac.name, func(t *testing.T) {
					data := avifencEncode(t, c.Image, append([]string{"-s", "8"}, ac.opts...)...)
					f, err := heif.Read(bytes.NewReader(data), true)
					if err != nil {
						t.Fatalf("heif.Read: %v", err)
					}
					tu, err := av1.ParseTemporalUnit(f.Primary.Data, nil)
					if err != nil {
						t.Fatalf("colour image: %v", err)
					}
					b := c.Image.Bounds()
					if ac.tiles != 0 && b.Dx() >= 512 && len(tu.Frames[0].Tiles) != ac.tiles {
						t.Errorf("%d tiles, want %d", len(tu.Frames[0].Tiles), ac.tiles)
					}
					checkAV1Item(t, "colour image", &f.Primary, tu)
					if f.Alpha != nil {
						tu, err := av1.ParseTemporalUnit(f.Alpha.Data, nil)
						if err != nil {
							t.Fatalf("alpha image: %v", err)
						}
						checkAV1Item(t, "alpha image", f.Alpha, tu)
					}
				})
			}
		})
	}
}

// checkAV1Item checks the temporal unit tu parsed from img against the
// properties of img, and that the av1 writers reproduce its sequence
// header and frame OBUs.
func checkAV1Item(t *testing.T, what string, img *heif.Image, tu *av1.TemporalUnit) {
	t.Helper()
	s, c := tu.Sequence, img.Config
	cc := &s.ColorConfig
	if s.Profile != c.SeqProfile || s.OperatingPoints[0].SeqLevelIdx != c.SeqLevelIdx0 || (s.OperatingPoints[0].SeqTier == 1) != c.SeqTier0 ||
		cc.BitDepth != c.BitDepth() || cc.MonoChrome != c.Monochrome || cc.SubsamplingX != c.ChromaSubsamplingX ||
		cc.SubsamplingY != c.ChromaSubsamplingY || cc.ChromaSamplePosition != c.ChromaSamplePosition {
		t.Errorf("%s: sequence header %+v does not match 'av1C' %+v", what, s, c)
	}
	if len(tu.Frames) != 1 {
		t.Fatalf("%s: %d frames, want 1", what, len(tu.Frames))
	}
	fr := tu.Frames[0]
	h := fr.Header
	if h.FrameType != av1.KeyFrame || !h.ShowFrame || h.UpscaledWidth != int(img.Width) || h.FrameHeight != int(img.Height) {
		t.Errorf("%s: frame type %d, shown %v, %d × %d; want a shown key frame of %d × %d",
			what, h.FrameType, h.ShowFrame, h.UpscaledWidth, h.FrameHeight, img.Width, img.Height)
	}
	tiles := make([][]byte, len(fr.Tiles))
	for i, tile := range fr.Tiles {
		tiles[i] = tile.Data
	}
	data := img.Data
	for len(data) > 0 {
		o, n, err := av1.ReadOBU(data)
		if err != nil {
			t.Fatal(err)
		}
		data = data[n:]
		var payload []byte
		switch o.Header.Type {
		case av1.OBUSequenceHeader:
			payload, err = av1.AppendSequenceHeader(nil, s)
		case av1.OBUFrame:
			payload, err = av1.AppendFrameHeader(nil, s, o.Header, h, false)
			if err == nil {
				payload, err = av1.AppendTileGroup(payload, h, 0, tiles, true)
			}
		default:
			continue
		}
		if err != nil {
			t.Fatalf("%s: writing OBU type %d: %v", what, o.Header.Type, err)
		}
		if !bytes.Equal(payload, o.Payload) {
			t.Errorf("%s: OBU type %d written again differs from libaom's", what, o.Header.Type)
		}
	}
}

// argonVersion is the pinned version of the Argon conformance suite,
// which scripts/install-argon-streams.sh installs.
const argonVersion = "2.1.1"

// argonManifest is the list of the files of the suite that the script
// installs, relative to this package: on each line, a file's SHA-256,
// where it is in the archive, and its path.
const argonManifest = "../../scripts/argon-streams.txt"

// argonDir returns the directory of the Argon conformance suite: ARGON,
// or share/argon next to the bin directory that avifdec is in, where
// scripts/install-reference-codecs.sh installs both. Unless
// INTEROP_UNPINNED=1 is set, it must be the pinned version.
func argonDir(tb testing.TB) string {
	tb.Helper()
	dir := os.Getenv("ARGON")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(filepath.Dir(avifdec.resolve(tb))), "share", "argon")
	}
	version, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		tb.Fatalf("the Argon conformance suite: %v; run scripts/install-reference-codecs.sh, or set ARGON", err)
	}
	if got := strings.TrimSpace(string(version)); got != argonVersion && os.Getenv("INTEROP_UNPINNED") != "1" {
		tb.Fatalf("the Argon conformance suite in %s is version %s, want the pinned %s (set INTEROP_UNPINNED=1 to allow it)", dir, got, argonVersion)
	}
	return dir
}

// argonStreams returns the paths of the streams that argonManifest
// lists, relative to the suite's directory, each with the md5_ref file
// that holds its reference MD5.
func argonStreams(tb testing.TB) (streams, md5s []string) {
	tb.Helper()
	data, err := os.ReadFile(argonManifest)
	if err != nil {
		tb.Fatal(err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 4 {
			tb.Fatalf("%s: %q is not a SHA-256, an offset, a length and a path", argonManifest, sc.Text())
		}
		name := fields[3]
		if path.Base(path.Dir(name)) == "streams" {
			streams = append(streams, name)
			md5s = append(md5s, path.Join(path.Dir(path.Dir(name)), "md5_ref", strings.TrimSuffix(path.Base(name), ".obu")+".md5"))
		}
	}
	if len(streams) == 0 {
		tb.Fatalf("%s lists no streams", argonManifest)
	}
	return streams, md5s
}

// argonAnnexB reports whether a stream of the suite, by its path, is in
// the length delimited format of Annex B rather than the low overhead
// format of Section 5: the sets whose names say not_annexb are not, and
// the others are (Argon Streams AV1 user manual, Section 6.2).
func argonAnnexB(name string) bool {
	return !strings.Contains(strings.SplitN(name, "/", 2)[0], "not_annexb")
}

// argonMD5 matches a reference MD5 file of the suite: md5sum's output
// for the decoded YUV file.
var argonMD5 = regexp.MustCompile(`^[0-9a-f]{32}  \S+\n?$`)

// TestAV1HeadersArgon reads every stream of the Argon conformance suite
// that scripts/install-argon-streams.sh installs, the AV1 Main profile streams, and checks
// that it splits into OBUs, in the format of Annex B or of Section 5 as
// its set says, that ParseSequenceHeader reads each of its sequence
// headers as seq_profile 0, and that its reference MD5 is there. It
// checks that the suite is installed in full, for the tests that decode
// the streams.
func TestAV1HeadersArgon(t *testing.T) {
	dir := argonDir(t)
	streams, md5s := argonStreams(t)
	for i, name := range streams {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			md5, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(md5s[i])))
			if err != nil {
				t.Fatal(err)
			}
			if !argonMD5.Match(md5) {
				t.Errorf("%s: %q is not an MD5 as md5sum prints it", md5s[i], md5)
			}
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				t.Fatal(err)
			}
			var obus []av1.OBU
			if argonAnnexB(name) {
				obus, err = splitAnnexB(data)
			} else {
				obus, err = splitOBUs(data)
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(obus) == 0 || obus[0].Header.Type != av1.OBUTemporalDelimiter {
				t.Fatal("the stream does not start with a temporal delimiter")
			}
			seqs := 0
			for _, o := range obus {
				if o.Header.Type != av1.OBUSequenceHeader {
					continue
				}
				seqs++
				seq, err := av1.ParseSequenceHeader(o.Payload)
				if err != nil {
					t.Fatalf("sequence header %d: %v", seqs, err)
				}
				if seq.Profile != 0 {
					t.Fatalf("sequence header %d: seq_profile %d, want 0", seqs, seq.Profile)
				}
			}
			if seqs == 0 {
				t.Error("no sequence header")
			}
		})
	}
}

// splitOBUs reads data as OBUs in the low overhead bitstream format of
// Section 5.2, each with obu_size.
func splitOBUs(data []byte) ([]av1.OBU, error) {
	var obus []av1.OBU
	for off := 0; off < len(data); {
		if data[off]&0x02 == 0 {
			return nil, fmt.Errorf("OBU at %d: no obu_size, which Section 5.2 requires", off)
		}
		o, n, err := av1.ReadOBU(data[off:])
		if err != nil {
			return nil, fmt.Errorf("OBU at %d: %w", off, err)
		}
		obus = append(obus, o)
		off += n
	}
	return obus, nil
}

// splitAnnexB reads data as the length delimited bitstream format of
// Annex B: temporal units, each of frame units, each of OBUs, each with
// its size before it as leb128() (Section B.2). An OBU with obu_size
// must fill its obu_length.
func splitAnnexB(data []byte) ([]av1.OBU, error) {
	var obus []av1.OBU
	for off := 0; off < len(data); {
		tu, n, err := annexBUnit(data[off:])
		if err != nil {
			return nil, fmt.Errorf("temporal unit at %d: %w", off, err)
		}
		off += n
		for len(tu) > 0 {
			fu, n, err := annexBUnit(tu)
			if err != nil {
				return nil, fmt.Errorf("frame unit in the temporal unit before %d: %w", off, err)
			}
			tu = tu[n:]
			for len(fu) > 0 {
				obu, n, err := annexBUnit(fu)
				if err != nil {
					return nil, fmt.Errorf("OBU in the temporal unit before %d: %w", off, err)
				}
				fu = fu[n:]
				o, m, err := av1.ReadOBU(obu)
				if err == nil && m != len(obu) {
					err = fmt.Errorf("obu_size of %d bytes in an obu_length of %d", m, len(obu))
				}
				if err != nil {
					return nil, fmt.Errorf("OBU in the temporal unit before %d: %w", off, err)
				}
				obus = append(obus, o)
			}
		}
	}
	return obus, nil
}

// annexBUnit reads a size as leb128() (Section 4.10.5) and returns the
// unit of that many bytes after it, and the number of bytes the size and
// the unit take.
func annexBUnit(data []byte) ([]byte, int, error) {
	var size uint64
	for i := 0; i < 8; i++ {
		if i == len(data) {
			return nil, 0, errors.New("truncated leb128")
		}
		size |= uint64(data[i]&0x7f) << (7 * i)
		if data[i]&0x80 == 0 {
			if size > uint64(len(data)-i-1) {
				return nil, 0, fmt.Errorf("a size of %d bytes with %d left", size, len(data)-i-1)
			}
			return data[i+1 : i+1+int(size)], i + 1 + int(size), nil
		}
	}
	return nil, 0, errors.New("leb128 longer than 8 bytes")
}
