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
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
	"manael.org/x/image/png"
)

// jxlConformanceCommit is the pinned commit of the libjxl conformance
// suite, which scripts/install-reference-codecs.sh installs and records in
// the COMMIT file of the suite's directory.
const jxlConformanceCommit = "b1d0f990b03e57bf6d137c365cd5dc8b470b9191"

// parsedJXL is what the Go packages read from a JPEG XL file: its
// container, its headers and the frames that follow them, the preview
// frame first if there is one.
type parsedJXL struct {
	kind  jxlcontainer.Kind
	level int
	// boxes and codestream are set once the codestream has been read to
	// the end of the file; boxes is then not nil.
	boxes      []jxlcontainer.Box
	codestream []byte
	// jbrdOffset is how many bytes of the codestream come before the
	// 'jbrd' box, if hasJBRD.
	jbrdOffset uint64
	hasJBRD    bool
	headers    *jxl.Headers
	frames     []*jxl.Frame
}

// parseJXL reads data with jxlcontainer.Reader, keeping its boxes, and
// parses the codestream with jxl.ParseHeaders and jxl.ParseFrame up to the
// last frame. It returns what was read up to the first error, with the
// error. Each frame must start where the one before ends, and the last
// must end where the codestream does.
func parseJXL(data []byte) (*parsedJXL, error) {
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
	if err != nil {
		return nil, err
	}
	p := &parsedJXL{kind: z.Kind(), level: z.Level()}
	codestream, err := io.ReadAll(z)
	if err != nil {
		return p, err
	}
	p.codestream = codestream
	p.boxes = append([]jxlcontainer.Box{}, z.Boxes()...)
	p.jbrdOffset, p.hasJBRD = z.JPEGReconstructionOffset()
	if p.headers, err = jxl.ParseHeaders(p.codestream, p.level); err != nil {
		return p, err
	}
	offset := p.headers.Len
	for {
		f, err := jxl.ParseFrame(p.codestream, offset, p.headers, p.level)
		if err != nil {
			return p, err
		}
		p.frames = append(p.frames, f)
		if f.Header.IsLast {
			break
		}
		offset = f.End
	}
	if end := p.frames[len(p.frames)-1].End; end != len(p.codestream) {
		return p, fmt.Errorf("the last frame ends at %d of a codestream of %d bytes", end, len(p.codestream))
	}
	return p, nil
}

// jxlInfo is the output of jxlinfo -v for a file, split into the lines
// that describe the codestream and the types of the boxes it lists.
type jxlInfo struct {
	codestream []string
	boxes      []string
}

// boxTypeRE matches the line of a box's type in jxlinfo's output, which an
// extra channel's type, unquoted, does not.
var boxTypeRE = regexp.MustCompile(`^  type: "(.{4})"$`)

// jxlinfoBoxLines are the starts of the lines that jxlinfo prints for a
// box, besides its type, and of the line it ends an animation with, which
// adds up the durations and is not compared.
var jxlinfoBoxLines = []string{
	"Box:", "  size: ", "  contents size: ", "JPEG XL file format container ",
	"Uncompressed ", "Brotli-compressed ", "JPEG bitstream reconstruction data",
	"Frame index box present", "Unknown box:", "Animation length: ",
}

// runJXLInfo runs jxlinfo -v on data, from tools/jxlinfo.cc in libjxl,
// which prints the basic information, the colour encoding and each
// displayed frame that libjxl's decoder reports, and each box, as it
// reads them.
func runJXLInfo(tb testing.TB, data []byte) jxlInfo {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	out := jxlinfo.run(tb, dir, "-v", "in.jxl")
	var info jxlInfo
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		if m := boxTypeRE.FindStringSubmatch(line); m != nil {
			info.boxes = append(info.boxes, m[1])
			continue
		}
		if !slices.ContainsFunc(jxlinfoBoxLines, func(s string) bool { return strings.HasPrefix(line, s) }) {
			info.codestream = append(info.codestream, line)
		}
	}
	return info
}

// count returns the number of codestream lines that start with prefix.
func (info jxlInfo) count(prefix string) int {
	n := 0
	for _, s := range info.codestream {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// The names that jxlinfo gives the enumerations of the headers, indexed by
// their values (tools/jxlinfo.cc in libjxl). A nil entry is a value with no
// name, which jxlinfo prints as ERROR.
var (
	jxlinfoColorSpaces = []string{"RGB", "Grayscale", "XYB", "Unknown"}
	jxlinfoWhitePoints = []string{1: "D65", 2: "Custom", 10: "E", 11: "P3"}
	jxlinfoPrimaries   = []string{1: "sRGB", 2: "Custom", 9: "Rec.2100", 11: "P3"}
	jxlinfoTransfers   = []string{1: "709", 2: "Unknown", 8: "Linear", 13: "sRGB", 16: "PQ", 17: "DCI", 18: "HLG"}
	jxlinfoIntents     = []string{"Perceptual", "Relative", "Saturation", "Absolute"}
	jxlinfoChannels    = []string{
		"Alpha", "Depth", "Spotcolor", "Selection", "Black", "CFA", "Thermal",
		"Reserved0", "Reserved1", "Reserved2", "Reserved3", "Reserved4", "Reserved5",
		"Reserved6", "Reserved7", "Unknown", "Optional",
	}
	jxlinfoOrientations = []string{
		"Normal", "Flipped horizontally", "Upside down", "Flipped vertically",
		"Transposed", "90 degrees clockwise", "Anti-Transposed", "90 degrees counter-clockwise",
	}
)

func jxlinfoName[T ~uint32](names []string, v T) string {
	if int(v) < len(names) && names[v] != "" {
		return names[v]
	}
	return "ERROR"
}

// describeJXL returns what jxlinfo -v prints for the codestream of p, as
// tools/jxlinfo.cc in libjxl prints it from what libjxl's decoder reports
// with the orientation kept and frames not coalesced. The colour encoding
// is described only when it is not an ICC profile, and the frames only
// when p has them all.
func describeJXL(p *parsedJXL, withFrames bool) []string {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	h := p.headers
	m := &h.Metadata

	kind := "image"
	if m.Animation != nil {
		kind = "animation"
	}
	// libjxl reports an image coded in XYB as not using its original
	// colour profile.
	lossless := "(possibly) lossless"
	if m.XYBEncoded {
		lossless = "lossy"
	}
	first := fmt.Sprintf("JPEG XL %s, %dx%d, %s, %d-bit ", kind, h.Size.Width, h.Size.Height, lossless, m.BitDepth.BitsPerSample)
	if m.BitDepth.ExponentBits != 0 {
		first += fmt.Sprintf("float (%d exponent bits) ", m.BitDepth.ExponentBits)
	}
	colorChannels := 3
	switch {
	case m.Color.ColorSpace == jxl.Gray:
		colorChannels = 1
		first += "Grayscale"
	case slices.ContainsFunc(m.ExtraChannels, func(e jxl.ExtraChannelInfo) bool { return e.Type == jxl.Black }):
		first += "CMY"
	default:
		first += "RGB"
	}
	for _, e := range m.ExtraChannels {
		first += "+" + jxlinfoName(jxlinfoChannels, e.Type)
	}
	lines = append(lines, first)

	add("Number of color channels: %d", colorChannels)
	add("Number of extra channels: %d", len(m.ExtraChannels))
	for i, e := range m.ExtraChannels {
		add("Extra channel %d:", i)
		add("  type: %s", jxlinfoName(jxlinfoChannels, e.Type))
		add("  bits per sample: %d", e.BitDepth.BitsPerSample)
		if e.BitDepth.ExponentBits > 0 {
			add("  float, with exponent_bits_per_sample: %d", e.BitDepth.ExponentBits)
		}
		if e.DimShift > 0 {
			add("  upsampled %dx", 1<<e.DimShift)
		}
		if e.Name != "" {
			add("  name: %s", e.Name)
		}
		switch e.Type {
		case jxl.Alpha:
			premultiplied := map[bool]string{false: "0 (Non-premultiplied)", true: "1 (Premultiplied)"}
			add("  alpha premultiplied: %s", premultiplied[e.AlphaAssociated])
		case jxl.SpotColor:
			c := e.SpotColor
			add("  spot color: (%f, %f, %f) with opacity %f", c[0], c[1], c[2], c[3])
		case jxl.CFA:
			add("  cfa_channel: %d", e.CFAChannel)
		}
	}
	if t := m.ToneMapping; t.IntensityTarget != 255 || t.MinNits != 0 || t.RelativeToMaxDisplay {
		add("Intensity target: %f nits", t.IntensityTarget)
		add("Min nits: %f", t.MinNits)
		add("Relative to max display: %d", b2i(t.RelativeToMaxDisplay))
		add("Linear below: %f", t.LinearBelow)
	}
	add("Have preview: %d", b2i(m.Preview != nil))
	if m.Preview != nil {
		add("Preview image: %dx%d", m.Preview.Width, m.Preview.Height)
	}
	add("Have animation: %d", b2i(m.Animation != nil))
	if a := m.Animation; a != nil {
		add("Ticks per second (numerator / denominator): %d / %d", a.TicksPerSecondNumerator, a.TicksPerSecondDenominator)
		add("Num loops: %d", a.NumLoops)
		add("Have timecodes: %d", b2i(a.HaveTimecodes))
	}
	intrinsic := h.Size
	if m.IntrinsicSize != nil {
		intrinsic = *m.IntrinsicSize
	}
	add("Intrinsic dimensions: %dx%d", intrinsic.Width, intrinsic.Height)
	add("Orientation: %d (%s)", m.Orientation, jxlinfoOrientations[m.Orientation-1])

	if c := m.Color; c.WantICC {
		// jxlinfo prints the CMM type, the colour space and the
		// rendering intent of a profile from fixed places in its header,
		// as tools/jxlinfo.cc reads them.
		icc := h.ICC
		if len(icc) >= 132 {
			add("%d-byte ICC profile, CMM type: \"%s\", Color space: \"%s\", Rendering intent: %d", len(icc), cString(icc[4:8]), cString(icc[16:20]), icc[67])
		}
	} else {
		add("Color space: %s", jxlinfoName(jxlinfoColorSpaces, c.ColorSpace))
		wp := "White point: " + jxlinfoName(jxlinfoWhitePoints, c.WhitePoint)
		if c.WhitePoint == jxl.CustomWhitePoint {
			wp += " " + jxlinfoXY(c.White)
		}
		lines = append(lines, wp)
		if c.ColorSpace == jxl.RGB || c.ColorSpace == jxl.UnknownColorSpace {
			pr := "Primaries: " + jxlinfoName(jxlinfoPrimaries, c.Primaries)
			if c.Primaries == jxl.CustomPrimaries {
				pr += " - red" + jxlinfoXY(c.Red) + ", green" + jxlinfoXY(c.Green) + ", blue" + jxlinfoXY(c.Blue)
			}
			lines = append(lines, pr)
		}
		if c.HaveGamma {
			add("Transfer function: gamma(%f)", float64(c.Gamma)/1e7)
		} else {
			add("Transfer function: %s", jxlinfoName(jxlinfoTransfers, c.TransferFunction))
		}
		add("Rendering intent: %s", jxlinfoName(jxlinfoIntents, c.RenderingIntent))
	}

	if !withFrames {
		return lines
	}
	// Without coalescing, libjxl's decoder reports each regular frame, and
	// any other frame that is the last or has a duration, but not the
	// preview frame (lib/jxl/decode.cc, JxlDecoderProcessCodestream).
	// jxlinfo leaves out a lone last frame with no duration and no name.
	reported := 0
	for _, f := range p.frames {
		fh := &f.Header
		if f.Preview || (fh.Type != jxl.RegularFrame && !fh.IsLast && fh.Duration == 0) {
			continue
		}
		if fh.Duration == 0 && fh.IsLast && reported == 0 && fh.Name == "" {
			continue
		}
		reported++
		line := "Frame: "
		if fh.Duration == 0 {
			line = "Layer: "
		}
		if fh.CustomSizeOrOrigin {
			line += fmt.Sprintf("%dx%d at position (%d,%d)", f.Dimensions.UpsampledWidth, f.Dimensions.UpsampledHeight, fh.X0, fh.Y0)
		} else {
			line += "Full image size"
		}
		if a := m.Animation; a != nil {
			// jxlinfo computes the duration in single precision.
			ms := float32(fh.Duration) * 1000 * float32(a.TicksPerSecondDenominator) / float32(a.TicksPerSecondNumerator)
			line += fmt.Sprintf(", duration: %.1f ms", ms)
			if a.HaveTimecodes {
				line += fmt.Sprintf(", time code: %X", fh.Timecode)
			}
		}
		if fh.Name != "" {
			line += fmt.Sprintf(", name: %q", fh.Name)
		}
		lines = append(lines, line)
	}
	return lines
}

// jxlinfoXY formats a chromaticity, which is in millionths, as jxlinfo
// prints the coordinates that libjxl's API gives as numbers of units.
// cString returns b up to its first zero byte, as printf prints it with
// %.4s.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

func jxlinfoXY(c jxl.Chromaticity) string {
	return fmt.Sprintf("(x=%f,y=%f)", float64(c.X)/1e6, float64(c.Y)/1e6)
}

// structuralBoxes are the boxes that jxlcontainer.Reader interprets
// rather than returning them from Boxes.
var structuralBoxes = []string{"JXL ", "ftyp", "jxll", "jxlc", "jxlp"}

// checkJXLContainer checks what the Go packages read of the container
// against jxlinfo: whether it is one, its other boxes in order, and the
// level that its 'jxll' box declares.
func checkJXLContainer(t *testing.T, p *parsedJXL, info jxlInfo) {
	t.Helper()
	boxed := len(info.boxes) > 0
	if (p.kind == jxlcontainer.Boxed) != boxed {
		t.Errorf("Kind %v, jxlinfo lists %d boxes", p.kind, len(info.boxes))
	}
	var want, got []string
	for _, b := range info.boxes {
		if !slices.Contains(structuralBoxes, b) {
			want = append(want, b)
		}
	}
	for _, b := range p.boxes {
		got = append(got, string(b.Type[:]))
	}
	if !slices.Equal(got, want) {
		t.Errorf("boxes %q, jxlinfo lists %q", got, want)
	}
	if p.level != 5 && !slices.Contains(info.boxes, "jxll") {
		t.Errorf("level %d without a 'jxll' box", p.level)
	}
}

// Reasons for which the Go packages return an UnsupportedError for a
// valid file, as their documentation lists them.
const (
	unsupportedAnimation = "animation of more than one frame"
	unsupportedJXLPOrder = "'jxlp' boxes out of order"
)

// isUnsupported reports whether err is an UnsupportedError of the jxl or
// jxlcontainer package for the given reason.
func isUnsupported(err error, reason string) bool {
	var ue jxl.UnsupportedError
	var ce jxlcontainer.UnsupportedError
	switch {
	case errors.As(err, &ue):
		return string(ue) == reason
	case errors.As(err, &ce):
		return string(ce) == reason
	}
	return false
}

// checkJXLInfo parses data with the Go packages and checks what they read
// against what jxlinfo reads: the container, the headers and the frames.
//
// An animation of more than one frame must give an UnsupportedError, and
// so may a file for any of the reasons in allowed. What was parsed before
// the error is still checked, and the error is returned with what was
// parsed and what jxlinfo printed; any other error fails the test. An
// embedded ICC profile must be the one that djxl reads.
func checkJXLInfo(t *testing.T, data []byte, allowed ...string) (*parsedJXL, jxlInfo, error) {
	t.Helper()
	info := runJXLInfo(t, data)
	p, err := parseJXL(data)
	if p == nil {
		t.Fatalf("NewReader: %v", err)
	}
	var want string
	if info.count("Frame: ") > 1 {
		want = unsupportedAnimation
	}
	switch {
	case err == nil && want != "":
		t.Fatalf("parsed a file the Go packages cannot parse yet (%s)", want)
	case err == nil:
	case isUnsupported(err, want):
	case slices.ContainsFunc(allowed, func(r string) bool { return isUnsupported(err, r) }):
		t.Logf("unsupported, as allowed: %v", err)
	default:
		t.Fatalf("parsing a file that jxlinfo reads: %v", err)
	}

	if p.headers != nil && p.headers.Metadata.Color.WantICC {
		if icc := djxlICC(t, data); !bytes.Equal(p.headers.ICC, icc) {
			t.Errorf("ICC profile of %d bytes, djxl reads %d bytes", len(p.headers.ICC), len(icc))
		}
	}

	// The boxes are known once the codestream has been read.
	if p.boxes != nil || p.headers != nil {
		checkJXLContainer(t, p, info)
	}
	switch {
	case p.headers == nil:
	case err != nil:
		// The headers are described without the frames.
		got := describeJXL(p, false)
		compareLines(t, got, info.codestream[:min(len(got), len(info.codestream))])
	default:
		compareLines(t, describeJXL(p, true), info.codestream)
	}
	return p, info, err
}

func compareLines(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("the Go packages read\n\t%s\njxlinfo prints\n\t%s", strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
	}
}

// jxlMetadata writes the metadata files that the cjxl cases embed: Exif
// data, which cjxl takes from the TIFF header on, XMP and a JUMBF box.
func jxlMetadata(tb testing.TB, dir string) []string {
	tb.Helper()
	writeFile(tb, dir, "exif.bin", []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00"))
	writeFile(tb, dir, "xmp.xml", []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`))
	writeFile(tb, dir, "jumbf.bin", []byte("\x00\x00\x00\x0cjumbtest"))
	return []string{"-x", "exif=exif.bin", "-x", "xmp=xmp.xml", "-x", "jumbf=jumbf.bin"}
}

// cjxlCases are the cjxl settings that TestJXLCjxl encodes the corpus
// with: lossless and lossy, VarDCT and Modular, as a naked codestream and
// in a container, with metadata boxes, compressed and not, around a
// codestream that cjxl then splits across 'jxlp' boxes, in a file of
// version 1, at level 10, with a tone mapping, progressive, with its
// groups in centre-first order, with an LF frame, and upsampled.
var cjxlCases = []struct {
	name     string
	opts     []string
	metadata bool
	boxed    bool
	level    int
	// unsupported is the reason, if any, for which the Go packages may
	// not parse what cjxl writes yet.
	unsupported string
}{
	{name: "lossless", opts: []string{"-d", "0"}},
	{name: "lossy", opts: []string{"-d", "1"}},
	{name: "lossy-modular", opts: []string{"-d", "1", "-m", "1"}},
	{name: "lossless-effort-1", opts: []string{"-d", "0", "-e", "1"}},
	{name: "boxed", opts: []string{"-d", "1", "--container=1"}, boxed: true},
	{name: "metadata", opts: []string{"-d", "1"}, metadata: true, boxed: true},
	{name: "metadata-uncompressed", opts: []string{"-d", "0", "--compress_boxes=0"}, metadata: true, boxed: true},
	// cjxl writes the 'jxlp' boxes of a file of version 1 out of order
	// when the codestream is larger than its output buffer.
	{name: "version-1", opts: []string{"-d", "1", "--output_mode=2"}, boxed: true, unsupported: unsupportedJXLPOrder},
	{name: "level-10", opts: []string{"-d", "1", "--codestream_level=10"}, boxed: true, level: 10},
	{name: "intensity-target", opts: []string{"-d", "1", "--intensity_target=1000"}},
	// cjxl permutes the table of contents of a progressive file, as it
	// does that of a file whose groups it orders centre-first.
	{name: "progressive", opts: []string{"-d", "1", "-p"}},
	{name: "centre-first", opts: []string{"-d", "1", "--group_order=1", "--center_x=0"}},
	{name: "centre-first-modular", opts: []string{"-d", "0", "-g", "0", "--group_order=1", "--center_x=0"}},
	{name: "progressive-dc", opts: []string{"-d", "1", "--progressive_dc=1"}},
	{name: "upsampling", opts: []string{"-d", "1", "--resampling=2"}},
}

// cjxlEncode encodes the PNG file in with cjxl and the given options, in
// dir, which holds any metadata files the options name.
func cjxlEncode(tb testing.TB, dir string, in []byte, opts ...string) []byte {
	tb.Helper()
	writeFile(tb, dir, "in.png", in)
	cjxl.run(tb, dir, append(append([]string{"--quiet"}, opts...), "in.png", "out.jxl")...)
	return readFile(tb, filepath.Join(dir, "out.jxl"))
}

// inputPNG returns m as writeInputPNG writes it.
func inputPNG(tb testing.TB, m image.Image) []byte {
	tb.Helper()
	return readFile(tb, writeInputPNG(tb, tb.TempDir(), "in.png", m))
}

// TestJXLCjxl encodes the corpus with cjxl and checks that the container,
// the headers and the frames that the Go packages read are those that
// jxlinfo reports.
func TestJXLCjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			in := inputPNG(t, c.Image)
			for _, cc := range cjxlCases {
				t.Run(cc.name, func(t *testing.T) {
					dir := t.TempDir()
					opts := cc.opts
					if cc.metadata {
						opts = append(slices.Clone(opts), jxlMetadata(t, dir)...)
					}
					data := cjxlEncode(t, dir, in, opts...)
					p, info, err := checkJXLInfo(t, data, cc.unsupported)
					if err != nil {
						return
					}
					if boxed := p.kind == jxlcontainer.Boxed; boxed != cc.boxed {
						t.Errorf("boxed %v, want %v", boxed, cc.boxed)
					}
					if want := max(cc.level, 5); p.level != want {
						t.Errorf("level %d, want %d", p.level, want)
					}
					if cc.metadata && (len(p.boxes) != 3 || !slices.Contains(info.boxes, "jxlp")) {
						t.Errorf("jxlinfo lists %q, want three metadata boxes and 'jxlp' boxes", info.boxes)
					}
					b := c.Image.Bounds()
					if s := p.headers.Size; int(s.Width) != b.Dx() || int(s.Height) != b.Dy() {
						t.Errorf("size %dx%d, want %dx%d", s.Width, s.Height, b.Dx(), b.Dy())
					}
				})
			}
		})
	}
}

// jxlColorCases are PNG files with colour chunks that cjxl turns into an
// enumerated colour encoding: the cICP chunks of BT.2100 PQ and HLG,
// Display P3 and linear BT.709, and a gAMA and cHRM chunk of a pure gamma,
// the D50 white point and the primaries of Adobe RGB (1998), which have
// no enumerated value, each in 8 and 16 bits.
var jxlColorCases = []struct {
	name  string
	color png.Color
}{
	{"pq", png.Color{CICP: &png.CICP{ColorPrimaries: 9, TransferFunction: 16, FullRange: true}}},
	{"hlg", png.Color{CICP: &png.CICP{ColorPrimaries: 9, TransferFunction: 18, FullRange: true}}},
	{"display-p3", png.Color{CICP: &png.CICP{ColorPrimaries: 12, TransferFunction: 13, FullRange: true}}},
	{"linear", png.Color{CICP: &png.CICP{ColorPrimaries: 1, TransferFunction: 8, FullRange: true}}},
	{"gamma-chromaticities", png.Color{
		Gamma: 55556,
		Chromaticities: &png.Chromaticities{
			WhitePoint: [2]uint32{34567, 35851},
			Red:        [2]uint32{64000, 33000},
			Green:      [2]uint32{21000, 71000},
			Blue:       [2]uint32{15000, 6000},
		},
	}},
}

// TestJXLCjxlColor encodes PNG files with colour chunks with cjxl, which
// keeps their colour space in the colour encoding of the headers, and
// checks the headers that the Go packages read against jxlinfo.
func TestJXLCjxlColor(t *testing.T) {
	src := imagetest.Corpus()[1].Image // photo-rgba
	b := src.Bounds()
	for _, cc := range jxlColorCases {
		for _, depth := range []int{8, 16} {
			t.Run(fmt.Sprintf("%s-%d", cc.name, depth), func(t *testing.T) {
				var px draw.Image = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				if depth == 16 {
					px = image.NewNRGBA64(px.Bounds())
				}
				draw.Draw(px, px.Bounds(), src, b.Min, draw.Src)
				var buf bytes.Buffer
				if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: px, Color: cc.color}, nil); err != nil {
					t.Fatal(err)
				}
				for _, opts := range [][]string{{"-d", "0"}, {"-d", "1"}} {
					data := cjxlEncode(t, t.TempDir(), buf.Bytes(), opts...)
					p, _, err := checkJXLInfo(t, data)
					if err != nil {
						t.Fatalf("%v: %v", opts, err)
					}
					if c := p.headers.Metadata.Color; c.WantICC || (c.Primaries == jxl.SRGBPrimaries && c.TransferFunction == jxl.SRGB && !c.HaveGamma) {
						t.Errorf("%v: colour encoding %+v, not that of the colour chunk", opts, c)
					}
				}
			})
		}
	}
}

// TestJXLCjxlICC encodes a corpus image with ICC profiles, which cjxl
// keeps in the codestream of a lossless file: the profiles that djxl
// writes for the colour encodings of jxlColorCases, given to cjxl with a
// PPM file, as it takes a profile only for a format without one. The Go
// packages must read the profile given, which checkJXLInfo checks against
// djxl too.
func TestJXLCjxlICC(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "odd-129x67" {
			src = c.Image
		}
	}
	b := src.Bounds()
	ppm := fmt.Appendf(nil, "P6\n%d %d\n255\n", b.Dx(), b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			ppm = append(ppm, c.R, c.G, c.B)
		}
	}
	for _, cc := range jxlColorCases {
		t.Run(cc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: src, Color: cc.color}, nil); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeFile(t, dir, "enum.jxl", cjxlEncode(t, dir, buf.Bytes(), "-d", "1"))
			djxl.run(t, dir, "--quiet", "--icc_out=profile.icc", "enum.jxl", "out.png")
			profile := readFile(t, filepath.Join(dir, "profile.icc"))

			writeFile(t, dir, "in.ppm", ppm)
			cjxl.run(t, dir, "--quiet", "-d", "0", "-x", "icc_pathname=profile.icc", "in.ppm", "out.jxl")
			p, _, err := checkJXLInfo(t, readFile(t, filepath.Join(dir, "out.jxl")))
			if err != nil {
				t.Fatal(err)
			}
			if !p.headers.Metadata.Color.WantICC || !bytes.Equal(p.headers.ICC, profile) {
				t.Errorf("ICC profile of %d bytes, want the %d bytes given to cjxl", len(p.headers.ICC), len(profile))
			}
		})
	}
}

// TestJXLWriteDjxl writes the codestreams that cjxl writes for the corpus
// in the container format with jxlcontainer.Write, with a level, metadata
// boxes, and the codestream whole and split into 'jxlp' boxes. jxlinfo
// must list the boxes as written and read the same codestream, and djxl
// must decode the same pixels from the file as from the codestream.
func TestJXLWriteDjxl(t *testing.T) {
	boxes := []jxlcontainer.Box{
		{Type: jxlcontainer.TypeExif, Data: []byte("\x00\x00\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")},
		{Type: jxlcontainer.TypeXML, Data: []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)},
		{Type: jxlcontainer.TypeJUMBF, Data: []byte("\x00\x00\x00\x0cjumbtest")},
	}
	writes := []struct {
		name string
		opts jxlcontainer.WriteOptions
	}{
		{"jxlc", jxlcontainer.WriteOptions{}},
		{"jxlc-boxes", jxlcontainer.WriteOptions{Level: 5, Boxes: boxes}},
		{"jxlp", jxlcontainer.WriteOptions{Level: 10, Boxes: boxes, PartSize: 100}},
		{"jxlp-one-byte", jxlcontainer.WriteOptions{PartSize: 1}},
	}
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Alpha && c.Kind != imagetest.OddSize {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			in := inputPNG(t, c.Image)
			for _, opts := range [][]string{{"-d", "0"}, {"-d", "1"}} {
				codestream := cjxlEncode(t, t.TempDir(), in, opts...)
				want := djxlDecode(t, codestream)
				wantInfo := runJXLInfo(t, codestream)
				for _, w := range writes {
					if w.opts.PartSize == 1 && len(codestream) > 2000 {
						continue
					}
					t.Run(fmt.Sprintf("%s/%s", strings.Join(opts, ""), w.name), func(t *testing.T) {
						var buf bytes.Buffer
						if err := jxlcontainer.Write(&buf, codestream, &w.opts); err != nil {
							t.Fatal(err)
						}
						data := buf.Bytes()
						info := runJXLInfo(t, data)
						compareLines(t, info.codestream, wantInfo.codestream)
						if !slices.Contains(info.boxes, "JXL ") || !slices.Contains(info.boxes, "ftyp") {
							t.Errorf("jxlinfo lists %q", info.boxes)
						}
						hasLevel := slices.Contains(info.boxes, "jxll")
						if hasLevel != (w.opts.Level != 0) {
							t.Errorf("jxlinfo lists %q, written with level %d", info.boxes, w.opts.Level)
						}
						p, err := parseJXL(data)
						if err != nil {
							t.Fatal(err)
						}
						checkJXLContainer(t, p, info)
						if !bytes.Equal(p.codestream, codestream) {
							t.Error("the codestream read back differs")
						}
						got := djxlDecode(t, data)
						if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
							t.Errorf("djxl decodes the file to other pixels than the codestream: %v %v", d, err)
						}
					})
				}
			}
		})
	}
}

// djxlICC returns the ICC profile that djxl reads from data, which it
// writes as the profile of the original image.
func djxlICC(tb testing.TB, data []byte) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	djxl.run(tb, dir, "--quiet", "--orig_icc_out=orig.icc", "in.jxl", "out.npy")
	return readFile(tb, filepath.Join(dir, "orig.icc"))
}

// djxlDecode decodes data with djxl to a 16-bit PNG.
func djxlDecode(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jxl", data)
	djxl.run(tb, dir, "--quiet", "--bits_per_sample=16", "in.jxl", "out.png")
	return readPNG(tb, filepath.Join(dir, "out.png"))
}

// jxlConformanceDir returns the directory of the libjxl conformance suite:
// JXL_CONFORMANCE, or share/jxl-conformance next to the bin directory that
// jxlinfo is in, where scripts/install-reference-codecs.sh installs both.
// Unless INTEROP_UNPINNED=1 is set, it must be the pinned commit.
func jxlConformanceDir(tb testing.TB) string {
	tb.Helper()
	dir := os.Getenv("JXL_CONFORMANCE")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(filepath.Dir(jxlinfo.resolve(tb))), "share", "jxl-conformance")
	}
	commit, err := os.ReadFile(filepath.Join(dir, "COMMIT"))
	if err != nil {
		tb.Fatalf("the libjxl conformance suite: %v; run scripts/install-reference-codecs.sh, or set JXL_CONFORMANCE", err)
	}
	if got := strings.TrimSpace(string(commit)); got != jxlConformanceCommit && os.Getenv("INTEROP_UNPINNED") != "1" {
		tb.Fatalf("the libjxl conformance suite in %s is at %s, want the pinned %s (set INTEROP_UNPINNED=1 to allow it)", dir, got, jxlConformanceCommit)
	}
	return dir
}

// conformanceTest holds the reference values of a test case of the
// conformance suite, from its test.json, that the headers determine.
type conformanceTest struct {
	Frames []struct {
		Name     string   `json:"name"`
		Duration *float64 `json:"duration"`
	} `json:"frames"`
	IntensityTarget      float32  `json:"intensity_target"`
	MinNits              float32  `json:"min_nits"`
	RelativeToMaxDisplay int      `json:"relative_to_max_display"`
	LinearBelow          float32  `json:"linear_below"`
	ExtraChannelType     []string `json:"extra_channel_type"`
	BitsPerSample        []uint32 `json:"bits_per_sample"`
	ExpBitsPerSample     []uint32 `json:"exp_bits_per_sample"`
	// SHA256Sums holds that of the ICC profile of the decoded image,
	// reference.icc, which is the embedded profile of an image that is
	// not XYB encoded; that of an XYB image is the profile it is decoded
	// to.
	SHA256Sums map[string]string `json:"sha256sums"`
}

// conformanceChannelNames are the names that the reference values give
// the types of extra channels, those of JxlExtraChannelType in libjxl.
var conformanceChannelNames = map[jxl.ExtraChannelType]string{
	jxl.Alpha: "Alpha", jxl.Depth: "Depth", jxl.SpotColor: "SpotColor",
	jxl.SelectionMask: "SelectionMask", jxl.Black: "Black", jxl.CFA: "CFA",
	jxl.Thermal: "Thermal", jxl.NonOptional: "Unknown", jxl.Optional: "Optional",
}

// TestJXLConformance parses the bitstreams of the libjxl conformance
// suite, checks what the Go packages read against jxlinfo as
// TestJXLCjxl does, and the headers against the reference values of each
// test case: the tone mapping, the types and bit depths of the channels,
// and the frames that a decoder that coalesces them returns.
func TestJXLConformance(t *testing.T) {
	dir := jxlConformanceDir(t)
	tests, err := filepath.Glob(filepath.Join(dir, "testcases", "*", "test.json"))
	if err != nil || len(tests) == 0 {
		t.Fatalf("no test cases in %s: %v", dir, err)
	}
	for _, path := range tests {
		name := filepath.Base(filepath.Dir(path))
		t.Run(name, func(t *testing.T) {
			var ref conformanceTest
			if err := json.Unmarshal(readFile(t, path), &ref); err != nil {
				t.Fatal(err)
			}
			data := readFile(t, filepath.Join(filepath.Dir(path), "input.jxl"))
			p, _, err := checkJXLInfo(t, data)
			if p.headers == nil {
				t.Skipf("the headers are not parsed yet: %v", err)
			}
			checkConformanceHeaders(t, p.headers, &ref)
			if err != nil {
				t.Skipf("the frames are not parsed yet: %v", err)
			}
			checkConformanceFrames(t, p, &ref)
		})
	}
}

func checkConformanceHeaders(t *testing.T, h *jxl.Headers, ref *conformanceTest) {
	t.Helper()
	m := &h.Metadata
	tm := m.ToneMapping
	if tm.IntensityTarget != ref.IntensityTarget || tm.MinNits != ref.MinNits ||
		b2i(tm.RelativeToMaxDisplay) != ref.RelativeToMaxDisplay || tm.LinearBelow != ref.LinearBelow {
		t.Errorf("tone mapping %+v, want %+v", tm, ref)
	}
	types := []string{}
	bits := []uint32{m.BitDepth.BitsPerSample}
	exp := []uint32{m.BitDepth.ExponentBits}
	for _, e := range m.ExtraChannels {
		types = append(types, conformanceChannelNames[e.Type])
		bits = append(bits, e.BitDepth.BitsPerSample)
		exp = append(exp, e.BitDepth.ExponentBits)
	}
	if !slices.Equal(types, ref.ExtraChannelType) {
		t.Errorf("extra channels %q, want %q", types, ref.ExtraChannelType)
	}
	if !slices.Equal(bits, ref.BitsPerSample) || !slices.Equal(exp, ref.ExpBitsPerSample) {
		t.Errorf("bits per sample %v, exponent bits %v; want %v, %v", bits, exp, ref.BitsPerSample, ref.ExpBitsPerSample)
	}
	if m.Color.WantICC && !m.XYBEncoded {
		if got, want := fmt.Sprintf("%x", sha256.Sum256(h.ICC)), ref.SHA256Sums["reference.icc"]; got != want {
			t.Errorf("ICC profile of SHA-256 %s, want %s", got, want)
		}
	}
}

// checkConformanceFrames checks the frames against those of the reference
// values, which a decoder that coalesces frames returns: one for each
// frame that has a duration or is the last, with its name and duration.
func checkConformanceFrames(t *testing.T, p *parsedJXL, ref *conformanceTest) {
	t.Helper()
	var names []string
	var durations []float64
	a := p.headers.Metadata.Animation
	for _, f := range p.frames {
		if f.Preview || (f.Header.Duration == 0 && !f.Header.IsLast) {
			continue
		}
		names = append(names, f.Header.Name)
		if a != nil {
			durations = append(durations, float64(f.Header.Duration)*float64(a.TicksPerSecondDenominator)/float64(a.TicksPerSecondNumerator))
		}
	}
	var wantNames []string
	var wantDurations []float64
	for _, f := range ref.Frames {
		wantNames = append(wantNames, f.Name)
		if f.Duration != nil {
			wantDurations = append(wantDurations, *f.Duration)
		}
	}
	if !slices.Equal(names, wantNames) || !slices.Equal(durations, wantDurations) {
		t.Errorf("frames %q of durations %v, want %q of %v", names, durations, wantNames, wantDurations)
	}
}

// TestJXLEntropyEncodeDjxl rewrites codestreams that cjxl writes with the
// entropy encoder of internal/jxl: their ICC profiles, written again by
// jxl.ReplaceICC, and the tables of contents of their frames, written
// again by jxl.PermuteSections with the sections in a random order,
// reversed and in order. jxlinfo must read each as the Go packages read
// it, and djxl must decode the profile given and the pixels it decodes
// from cjxl's codestream.
func TestJXLEntropyEncodeDjxl(t *testing.T) {
	check := func(t *testing.T, out []byte, want image.Image) {
		t.Helper()
		if _, _, err := checkJXLInfo(t, out); err != nil {
			t.Fatal(err)
		}
		got := djxlDecode(t, out)
		if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
			t.Errorf("djxl decodes other pixels than from cjxl's codestream: %v %v", d, err)
		}
	}

	t.Run("icc", func(t *testing.T) {
		var src image.Image
		for _, c := range imagetest.Corpus() {
			if c.Name == "odd-129x67" {
				src = c.Image
			}
		}
		b := src.Bounds()
		ppm := fmt.Appendf(nil, "P6\n%d %d\n255\n", b.Dx(), b.Dy())
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
				ppm = append(ppm, c.R, c.G, c.B)
			}
		}
		for _, cc := range jxlColorCases {
			t.Run(cc.name, func(t *testing.T) {
				var buf bytes.Buffer
				if err := png.EncodeHDR(&buf, &png.HDRImage{Pixels: src, Color: cc.color}, nil); err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				writeFile(t, dir, "enum.jxl", cjxlEncode(t, dir, buf.Bytes(), "-d", "1"))
				djxl.run(t, dir, "--quiet", "--icc_out=profile.icc", "enum.jxl", "out.png")
				profile := readFile(t, filepath.Join(dir, "profile.icc"))
				writeFile(t, dir, "in.ppm", ppm)
				cjxl.run(t, dir, "--quiet", "-d", "0", "-x", "icc_pathname=profile.icc", "in.ppm", "out.jxl")
				p, err := parseJXL(readFile(t, filepath.Join(dir, "out.jxl")))
				if err != nil {
					t.Fatal(err)
				}
				out, err := jxl.ReplaceICC(p.codestream, p.level, profile)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("%d-byte profile in %d bytes of headers, cjxl's in %d", len(profile), len(out)-len(p.codestream)+p.headers.Len, p.headers.Len)
				check(t, out, djxlDecode(t, p.codestream))
			})
		}
	})

	cases := []struct {
		name string
		opts []string
	}{
		{"progressive", []string{"-d", "1", "-p"}},
		{"modular", []string{"-d", "0", "-g", "0"}},
		{"centre-first-modular", []string{"-d", "0", "-g", "0", "--group_order=1", "--center_x=0"}},
	}
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			in := inputPNG(t, c.Image)
			for _, cc := range cases {
				p, err := parseJXL(cjxlEncode(t, t.TempDir(), in, cc.opts...))
				if err != nil {
					t.Fatal(err)
				}
				want := djxlDecode(t, p.codestream)
				offset := p.headers.Len
				for k, fr := range p.frames {
					n := len(fr.Sections)
					if n == 1 {
						offset = fr.End
						continue
					}
					random := make([]uint32, n)
					for i := range random {
						random[i] = uint32(i)
					}
					rng := rand.New(rand.NewPCG(uint64(n), uint64(k)))
					rng.Shuffle(n, func(i, j int) { random[i], random[j] = random[j], random[i] })
					reversed := make([]uint32, n)
					for i := range reversed {
						reversed[i] = uint32(n - 1 - i)
					}
					for _, perm := range [][]uint32{random, reversed, nil} {
						t.Run(fmt.Sprintf("%s/frame%d-%d", cc.name, k, len(perm)), func(t *testing.T) {
							out, err := jxl.PermuteSections(p.codestream, offset, p.headers, p.level, perm)
							if err != nil {
								t.Fatal(err)
							}
							check(t, out, want)
						})
					}
					offset = fr.End
				}
			}
		})
	}
}
