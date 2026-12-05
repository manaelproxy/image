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

package jxl

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// varDCTFixtures are the fixtures whose last frame is a VarDCT frame, and
// the error that DecodeLF returns for it, if any.
var varDCTFixtures = []struct {
	name, kind string
}{
	{"lossy.jxl", "nil"},
	{"metadata.jxl", "nil"},
	{"pq.jxl", "nil"},
	{"hlg.jxl", "nil"},
	{"upsampled.jxl", "nil"},
	{"progressive.jxl", "unsupported"},
}

// checkLF checks that the LF groups of lf tile frame fr and that their
// varblocks cover each of their blocks once, as DecodeLF must leave them.
func checkLF(lf *LF, fr *Frame) error {
	d := &fr.Dimensions
	if uint64(len(lf.Groups)) != d.NumLFGroups() {
		return fmt.Errorf("%d LF groups, want %d", len(lf.Groups), d.NumLFGroups())
	}
	cs := fr.Header.ChromaSubsampling
	blocks := 0
	for i := range lf.Groups {
		g := &lf.Groups[i]
		blocks += g.Width * g.Height
		for c, p := range g.LF {
			if w, h := g.Width>>cs.HShift(c), g.Height>>cs.VShift(c); p.Width != w || p.Height != h || len(p.Pix) != w*h {
				return fmt.Errorf("LF group %d: LF channel %d of %d × %d, want %d × %d", i, c, p.Width, p.Height, w, h)
			}
		}
		if len(g.Sharpness) != g.Width*g.Height {
			return fmt.Errorf("LF group %d: %d sharpnesses", i, len(g.Sharpness))
		}
		covered := make([]int, g.Width*g.Height)
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			if v.Quant < 1 || v.Quant > 256 {
				return fmt.Errorf("LF group %d: quantisation %d", i, v.Quant)
			}
			for y := v.Y - g.Y0; y < v.Y-g.Y0+bh; y++ {
				for x := v.X - g.X0; x < v.X-g.X0+bw; x++ {
					if x < 0 || y < 0 || x >= g.Width || y >= g.Height {
						return fmt.Errorf("LF group %d: varblock %+v outside it", i, v)
					}
					covered[y*g.Width+x]++
				}
			}
		}
		for j, n := range covered {
			if n != 1 {
				return fmt.Errorf("LF group %d: block %d covered %d times", i, j, n)
			}
		}
	}
	if blocks != int(d.BlocksX)*int(d.BlocksY) {
		return fmt.Errorf("LF groups of %d blocks, want %d", blocks, d.BlocksX*d.BlocksY)
	}
	return nil
}

// TestDecodeLFFixtures decodes the LF of the VarDCT frames of the
// fixtures, which cjxl wrote, and checks that their varblocks cover
// every block once.
func TestDecodeLFFixtures(t *testing.T) {
	for _, fx := range varDCTFixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			lf, err := DecodeLF(p.codestream, p.headers, fr)
			if errorKind(err) != fx.kind {
				t.Fatalf("returned %v, want %s", err, fx.kind)
			}
			if err != nil {
				return
			}
			if err := checkLF(lf, fr); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestDecodeLFFixturesMalformed decodes the LF of the VarDCT frames of
// the fixtures with their section cut short, which must return
// io.ErrUnexpectedEOF, and corrupted, which must return a documented
// error or decode, and not panic.
func TestDecodeLFFixturesMalformed(t *testing.T) {
	for _, fx := range varDCTFixtures {
		if fx.kind != "nil" {
			continue
		}
		t.Run(fx.name, func(t *testing.T) {
			b := readFixture(t, fx.name)
			p, err := parseFile(b)
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			if len(fr.Sections) != 1 {
				t.Fatalf("%d sections", len(fr.Sections))
			}
			// The LF group ends before the section, whose HF groups
			// DecodeLF does not read: a section cut short before it ends
			// must end early.
			sec := fr.Sections[0]
			lf, err := DecodeLF(p.codestream, p.headers, fr)
			if err != nil {
				t.Fatal(err)
			}
			end := sec.Start + int((lf.modular.global.pos+7)/8)
			for n := sec.Start; n < end; n++ {
				cut := *fr
				cut.Sections = []Section{{sec.Start, n}}
				if _, err := DecodeLF(p.codestream, p.headers, &cut); !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("section of %d of %d bytes: returned %v", n-sec.Start, end-sec.Start, err)
				}
			}
			for i, m := range imagetest.Mutations(b, 2, 300) {
				p, err := parseFile(m)
				if err != nil {
					continue
				}
				fr := p.frames[len(p.frames)-1]
				lf, err := DecodeLF(p.codestream, p.headers, fr)
				switch k := errorKind(err); k {
				case "nil":
					if err := checkLF(lf, fr); err != nil {
						t.Errorf("mutation %d: %v", i, err)
					}
				case "format", "unsupported", "eof":
				default:
					t.Errorf("mutation %d: returned %v", i, err)
				}
			}
		})
	}
}
