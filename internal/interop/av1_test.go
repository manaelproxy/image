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
	"image"
	"image/draw"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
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
					f, err := heif.Read(bytes.NewReader(data), heif.WithData)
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

// argonKind is a kind of the sets of the suite that the tests treat
// apart.
type argonKind int

const (
	// argonCoverage is the kind of the sets that cover the decoding
	// process: core, core_special, not_annexb and not_annexb_special
	// (Argon Streams AV1 user manual, Section 6.1.5).
	argonCoverage argonKind = iota
	// argonStress is the kind of the stress sets, profile<N>_stress,
	// which reach the limits of the levels from 5.0 to 6.3 (Section 10).
	argonStress
	// argonError is the kind of the error sets, profile<N>_error, whose
	// streams each break one requirement of bitstream conformance and
	// have no reference MD5 (Section 6.1.4).
	argonError
)

// argonKindOf returns the kind of the set of a stream of the suite, by
// its path.
func argonKindOf(name string) argonKind {
	switch set := strings.SplitN(name, "/", 2)[0]; {
	case strings.HasSuffix(set, "_stress"):
		return argonStress
	case strings.HasSuffix(set, "_error"):
		return argonError
	}
	return argonCoverage
}

// argonProfile is a profile of AV1 (Annex A.2), by the sets of the
// suite whose streams a decoder of that profile decodes and one of a
// lower profile need not: profile0_* for Main, profile1_* for High, and
// profile2_* and profile_switching, whose streams change seq_profile
// from one coded video sequence to the next, for Professional.
type argonProfile int

const (
	argonMain argonProfile = iota
	argonHigh
	argonProfessional
	// argonAll is every profile.
	argonAll
)

// argonProfileOf returns the profile of the set of a stream of the
// suite, by its path.
func argonProfileOf(name string) argonProfile {
	switch set := strings.SplitN(name, "/", 2)[0]; {
	case strings.HasPrefix(set, "profile0_"):
		return argonMain
	case strings.HasPrefix(set, "profile1_"):
		return argonHigh
	}
	return argonProfessional
}

// argonSeqProfile returns the seq_profile that the sequence headers of a
// stream of the suite, by its path, code, or −1 for a set whose streams
// change it.
func argonSeqProfile(name string) int {
	if strings.HasPrefix(name, "profile_switching/") {
		return -1
	}
	return int(argonProfileOf(name))
}

// argonStreams returns the paths of the streams of the sets of kind and
// of the profile p, or of every profile for argonAll, that argonManifest
// lists, relative to the suite's directory, each but those of argonError
// with the md5_ref file that holds its reference MD5.
func argonStreams(tb testing.TB, kind argonKind, p argonProfile) (streams, md5s []string) {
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
		if path.Base(path.Dir(name)) != "streams" || argonKindOf(name) != kind || p != argonAll && argonProfileOf(name) != p {
			continue
		}
		streams = append(streams, name)
		if kind != argonError {
			md5s = append(md5s, path.Join(path.Dir(path.Dir(name)), "md5_ref", strings.TrimSuffix(path.Base(name), ".obu")+".md5"))
		}
	}
	if len(streams) == 0 {
		tb.Fatalf("%s lists no streams of kind %d and profile %d", argonManifest, kind, p)
	}
	return streams, md5s
}

// argonAnnexB reports whether a stream of the suite, by its path, is in
// the length delimited format of Annex B rather than the low overhead
// format of Section 5: the sets whose names say not_annexb are not, and
// the others are (Argon Streams AV1 user manual, Section 6.2), the error
// sets among them, although their reference commands run aomdec without
// --annexb.
func argonAnnexB(name string) bool {
	return !strings.Contains(strings.SplitN(name, "/", 2)[0], "not_annexb")
}

// argonMD5 matches a reference MD5 file of the suite: md5sum's output
// for the decoded YUV file.
var argonMD5 = regexp.MustCompile(`^[0-9a-f]{32}  \S+\n?$`)

// TestAV1HeadersArgon reads every stream of the sets of the Argon
// conformance suite that cover the decoding process, of the AV1 Main
// profile streams that scripts/install-argon-streams.sh installs, and
// checks that it splits into OBUs, in the format of Annex B or of
// Section 5 as its set says, that ParseSequenceHeader reads each of its
// sequence headers as the seq_profile of its set, and that its reference
// MD5 is there. It checks that those sets are installed in full, for the
// tests that decode the streams.
//
// It also parses every frame header of each stream with
// av1.HeaderParser, which reads the headers of inter and switch frames
// against the state of the reference frames that the frames before them
// leave: each must parse, and end where its trailing bits or its tile
// group starts. The headers must reach each part of the syntax of inter
// and switch frames that interHeaderUse counts.
func TestAV1HeadersArgon(t *testing.T) {
	testAV1HeadersArgon(t, argonMain)
}

// TestAV1HeadersArgonHigh is TestAV1HeadersArgon on the sets of the AV1
// High profile.
func TestAV1HeadersArgonHigh(t *testing.T) {
	testAV1HeadersArgon(t, argonHigh)
}

// TestAV1HeadersArgonProfessional is TestAV1HeadersArgon on the sets of
// the AV1 Professional profile and the streams that change seq_profile.
func TestAV1HeadersArgonProfessional(t *testing.T) {
	testAV1HeadersArgon(t, argonProfessional)
}

// testAV1HeadersArgon reads the streams of the sets of profile p that
// cover the decoding process, as TestAV1HeadersArgon describes.
func testAV1HeadersArgon(t *testing.T, p argonProfile) {
	dir := argonDir(t)
	streams, md5s := argonStreams(t, argonCoverage, p)
	var (
		mu  sync.Mutex
		use interHeaderUse
	)
	t.Run("streams", func(t *testing.T) {
		for i, name := range streams {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				units, err := argonTemporalUnits(name, readArgonStream(t, dir, name, md5s[i]))
				if err != nil {
					t.Fatal(err)
				}
				var u interHeaderUse
				parseAV1Stream(t, units, &u)
				mu.Lock()
				use.addAll(&u)
				mu.Unlock()
			})
		}
	})
	t.Log(use.String())
	checkInterHeaderUse(t, &use, true)
}

// checkInterHeaderUse checks that the headers counted in u reach each
// part of the syntax of inter and switch frames that interHeaderUse
// counts, those that libaom writes or, with all, every one.
func checkInterHeaderUse(t *testing.T, u *interHeaderUse, all bool) {
	t.Helper()
	counts := []struct {
		name string
		n    int
		all  bool
	}{
		{"inter frames", u.inter, false},
		{"show_existing_frame", u.showExisting, false},
		{"ref_order_hint", u.refOrderHint, false},
		{"frame ids", u.frameIDs, false},
		{"a primary reference frame", u.primaryRef, false},
		{"skip mode", u.skipMode, false},
		{"rotation and zoom global motion", u.globalMotion[av1.RotZoom], false},
		{"translational global motion", u.globalMotion[av1.Translation], true},
		{"affine global motion", u.globalMotion[av1.Affine], true},
		{"frame_size_with_refs()", u.sizeWithRefs, true},
		{"a size smaller than the sequence's maximum", u.otherSize, true},
		{"superres", u.superres, true},
		{"switch frames", u.switchFrames, true},
		{"references signalled in short", u.short, true},
		{"segmentation features kept", u.segmentationKept, true},
		{"film grain parameters loaded", u.grainLoaded, true},
		{"use_ref_frame_mvs", u.refFrameMVs, false},
		{"use_ref_frame_mvs and a reference frame after the frame", u.refFrameMVsLater, true},
	}
	for _, c := range counts {
		if c.n == 0 && (all || !c.all) {
			t.Errorf("no frame with %s", c.name)
		}
	}
}

// readArgonStream checks that the Argon stream name splits into OBUs
// with sequence headers of the seq_profile of its set, or for
// profile_switching of more than one seq_profile, and that its
// reference MD5, in the file md5Name, is there, and returns the stream.
func readArgonStream(t *testing.T, dir, name, md5Name string) []byte {
	t.Helper()
	md5, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(md5Name)))
	if err != nil {
		t.Fatal(err)
	}
	if !argonMD5.Match(md5) {
		t.Errorf("%s: %q is not an MD5 as md5sum prints it", md5Name, md5)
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
	want := argonSeqProfile(name)
	profiles := map[uint8]bool{}
	for _, o := range obus {
		if o.Header.Type != av1.OBUSequenceHeader {
			continue
		}
		seqs++
		seq, err := av1.ParseSequenceHeader(o.Payload)
		if err != nil {
			t.Fatalf("sequence header %d: %v", seqs, err)
		}
		if want >= 0 && int(seq.Profile) != want {
			t.Fatalf("sequence header %d: seq_profile %d, want %d", seqs, seq.Profile, want)
		}
		profiles[seq.Profile] = true
	}
	if seqs == 0 {
		t.Error("no sequence header")
	}
	if want < 0 && len(profiles) < 2 {
		t.Errorf("sequence headers of seq_profile %v alone, want more than one", profiles)
	}
	return data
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

// interHeaderUse counts the frames whose headers use the syntax of
// inter and switch frames that the tests of the headers check is
// reached: the frames by type, show_existing_frame, the reference
// frames signalled in short, frame_size_with_refs(), a frame size other
// than the sequence's maximum, superres, ref_order_hint,
// frame ids, a primary reference frame, the inherited segmentation
// features, skip mode, each type of global motion, and film grain
// parameters loaded from a reference frame.
type interHeaderUse struct {
	inter, switchFrames, showExisting                      int
	short, sizeWithRefs, otherSize, superres, refOrderHint int
	frameIDs, primaryRef, segmentationKept, skipMode       int
	globalMotion                                           [4]int
	grainLoaded                                            int
	// refFrameMVs counts the frames with use_ref_frame_mvs, and
	// refFrameMVsLater those of them with a reference frame from
	// BWDREF_FRAME to ALTREF_FRAME that comes after the frame, whose
	// motion vectors the motion field estimation process projects.
	refFrameMVs, refFrameMVsLater int
}

// add counts the header h of a frame of the sequence seq.
func (u *interHeaderUse) add(seq *av1.SequenceHeader, h *av1.FrameHeader) {
	if h.ShowExistingFrame {
		u.showExisting++
		return
	}
	if h.FrameType != av1.InterFrame && h.FrameType != av1.SwitchFrame {
		return
	}
	u.inter++
	u.switchFrames += b2i(h.FrameType == av1.SwitchFrame)
	u.short += b2i(h.FrameRefsShortSignaling)
	u.sizeWithRefs += b2i(h.FrameSizeOverride && !h.ErrorResilientMode)
	u.otherSize += b2i(h.UpscaledWidth != seq.MaxFrameWidth || h.FrameHeight != seq.MaxFrameHeight)
	u.superres += b2i(h.UseSuperres)
	u.refOrderHint += b2i(h.RefOrderHintPresent)
	u.frameIDs += b2i(seq.FrameIDNumbersPresent)
	u.primaryRef += b2i(h.PrimaryRefFrame != 7)
	u.segmentationKept += b2i(h.Segmentation.Enabled && !h.Segmentation.UpdateData)
	u.skipMode += b2i(h.SkipModePresent)
	for _, typ := range h.GmType[1:] {
		u.globalMotion[typ]++
	}
	u.grainLoaded += b2i(h.FilmGrain.ApplyGrain && !h.FilmGrain.UpdateGrain)
	if h.UseRefFrameMVs {
		u.refFrameMVs++
		u.refFrameMVsLater += b2i(slices.Contains(h.RefFrameSignBias[5:], true))
	}
}

// addAll adds the counts of o to u.
func (u *interHeaderUse) addAll(o *interHeaderUse) {
	u.inter += o.inter
	u.switchFrames += o.switchFrames
	u.showExisting += o.showExisting
	u.short += o.short
	u.sizeWithRefs += o.sizeWithRefs
	u.otherSize += o.otherSize
	u.superres += o.superres
	u.refOrderHint += o.refOrderHint
	u.frameIDs += o.frameIDs
	u.primaryRef += o.primaryRef
	u.segmentationKept += o.segmentationKept
	u.skipMode += o.skipMode
	for i := range u.globalMotion {
		u.globalMotion[i] += o.globalMotion[i]
	}
	u.grainLoaded += o.grainLoaded
	u.refFrameMVs += o.refFrameMVs
	u.refFrameMVsLater += o.refFrameMVsLater
}

// String lists the counts of u.
func (u *interHeaderUse) String() string {
	return fmt.Sprintf("%d inter frames, %d switch frames, %d with show_existing_frame; "+
		"%d with the references signalled in short, %d with frame_size_with_refs(), %d smaller than the sequence's maximum, %d with superres, "+
		"%d with ref_order_hint, %d with frame ids, %d with a primary reference frame, %d keeping the segmentation features, "+
		"%d with skip mode, global motion of each type %v, %d loading film grain parameters, "+
		"%d with use_ref_frame_mvs, %d of them with a reference frame after them from BWDREF_FRAME to ALTREF_FRAME",
		u.inter, u.switchFrames, u.showExisting, u.short, u.sizeWithRefs, u.otherSize, u.superres,
		u.refOrderHint, u.frameIDs, u.primaryRef, u.segmentationKept, u.skipMode, u.globalMotion, u.grainLoaded,
		u.refFrameMVs, u.refFrameMVsLater)
}

// parseAV1Stream parses the frame headers of the temporal units of a
// stream with av1.HeaderParser, which reads those of inter and switch
// frames, and counts them in u. It also decodes the units with
// av1.Decoder, and fails at any error.
func parseAV1Stream(t *testing.T, units [][]byte, u *interHeaderUse) {
	t.Helper()
	var p av1.HeaderParser
	var d av1.Decoder
	for n, unit := range units {
		tu, err := p.Parse(unit)
		if err != nil {
			t.Fatalf("temporal unit %d of %d: %v", n, len(units), err)
		}
		for _, f := range tu.Frames {
			u.add(tu.Sequence, f.Header)
		}
		if _, err := d.Decode(unit); err != nil {
			t.Fatalf("av1.Decoder, temporal unit %d of %d: %v", n, len(units), err)
		}
	}
}

// av1SequenceCases are the avifenc settings that
// TestAV1InterHeadersAvifenc encodes image sequences with, chosen to
// reach the syntax of the inter frames that libaom writes: its good
// quality usage, with hidden frames shown again, compound references
// and skip mode, at 8 and 10 bits and in monochrome; error resilient
// frames, which code ref_order_hint and frame ids; frames without order
// hints; and film grain. avifenc passes libaom only the options that
// aom_codec_set_option() takes, which leave out its resize, superres and
// switch frame modes, so the Argon streams alone code the frame sizes,
// superres and switch frames of inter frames.
var av1SequenceCases = []struct {
	name string
	opts []string
}{
	{name: "420", opts: []string{"-q", "50", "-y", "420", "-s", "6"}},
	{name: "420-10-bit", opts: []string{"-q", "50", "-y", "420", "-d", "10", "-s", "6"}},
	{name: "400", opts: []string{"-q", "50", "-y", "400", "-s", "6"}},
	{name: "slow", opts: []string{"-q", "60", "-y", "420", "-s", "3"}},
	{name: "error-resilient", opts: []string{"-q", "50", "-y", "420", "-a", "error-resilient=1"}},
	{name: "no-order-hint", opts: []string{"-q", "50", "-y", "420", "-a", "enable-order-hint=0"}},
	{name: "film-grain", opts: []string{"-q", "50", "-y", "420", "-a", "c:film-grain-test=3"}},
}

// panFrames returns n frames of m panned by (dx, dy) samples from one
// to the next, each of the part of m that the last frame leaves inside
// it.
func panFrames(m image.Image, n, dx, dy int) []image.Image {
	b := m.Bounds()
	r := image.Rect(0, 0, b.Dx()-(n-1)*dx, b.Dy()-(n-1)*dy)
	frames := make([]image.Image, n)
	for i := range frames {
		f := image.NewNRGBA(r)
		draw.Draw(f, r, m, b.Min.Add(image.Pt(i*dx, i*dy)), draw.Src)
		frames[i] = f
	}
	return frames
}

// TestAV1InterHeadersAvifenc parses with av1.HeaderParser every frame
// header of the image sequences that avifenc (libaom) writes with each
// of av1SequenceCases, of eight frames panned across a photograph of
// the corpus, and decodes them with av1.Decoder, as parseAV1Stream
// does. The
// headers must reach each part of the syntax of inter frames that
// libaom writes, as interHeaderUse counts them.
func TestAV1InterHeadersAvifenc(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			src = c.Image
		}
	}
	if src == nil {
		t.Fatal("no photo-rgba in the corpus")
	}
	frames := panFrames(src, 8, 3, 2)
	var use interHeaderUse
	for _, c := range av1SequenceCases {
		t.Run(c.name, func(t *testing.T) {
			var u interHeaderUse
			parseAV1Stream(t, av1Samples(t, avifencEncodeFrames(t, frames, c.opts...)), &u)
			t.Log(u.String())
			if u.inter == 0 {
				t.Error("no inter frame")
			}
			use.addAll(&u)
		})
	}
	t.Log(use.String())
	checkInterHeaderUse(t, &use, false)
}
