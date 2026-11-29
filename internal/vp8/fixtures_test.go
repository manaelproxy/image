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

package vp8

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

var updateFrames = flag.Bool("update", false, "rewrite the frames under testdata/frames")

// frameFixtures returns the frames under testdata/frames, written by the
// frame writer, which internal/interop decodes with dwebp because cwebp
// writes neither several token partitions nor every combination of
// header fields. A frame named name.libwebp.vp8 is name.vp8 as dwebp
// decodes it where dwebp and the reference decoder disagree; the others
// dwebp decodes as Decode does.
func frameFixtures() map[string][]byte {
	frames := map[string][]byte{}
	sizes := [][2]int{{1, 1}, {13, 9}, {16, 16}, {37, 21}, {48, 33}, {64, 64}, {71, 18}, {90, 50}}
	for i, size := range sizes {
		// Every number of partitions, both filters, and the loop filter
		// on in most of them.
		f := randomFrame(&testRNG{s: uint64(1000 + i)}, size[0], size[1])
		f.log2Partitions = i % 4
		f.simple = i%2 == 1
		if i%4 != 3 {
			f.level = max(f.level, 20)
			// Keep segment levels within 0 to 63, as randomFrame does.
			if s := f.segmentation; s != nil && !s.absolute {
				for j := range s.filter {
					s.filter[j] = min(max(s.filter[j], -f.level), 63-f.level)
				}
			}
		}
		frames[fmt.Sprintf("features-%d.vp8", i)] = writeTestFrame(f)
	}

	f := featureFrame(1)
	f.segmentation = &testSegmentation{updateMap: true, probs: [3]int{100, 50, 200}}
	for i := range f.mbs {
		f.mbs[i].segment = i % 4
	}
	frames["segment-no-data.vp8"] = writeTestFrame(f)
	f.segmentation.updateData, f.segmentation.absolute = true, true
	frames["segment-no-data.libwebp.vp8"] = writeTestFrame(f)

	f = featureFrame(5)
	for i := range f.mbs {
		f.mbs[i].yMode = predTM
	}
	f.level = 60
	f.segmentation = &testSegmentation{updateData: true, filter: [4]int{20, 20, 20, 20}}
	f.deltas = &testDeltas{update: true, ref: [4]int{-15}}
	frames["filter-clamp.vp8"] = writeTestFrame(f)
	f.segmentation, f.deltas, f.level = nil, nil, 63
	frames["filter-clamp.libwebp.vp8"] = writeTestFrame(f)

	f = featureFrame(7)
	for i := range f.mbs {
		f.mbs[i].yMode = predB
	}
	f.level = 60
	f.deltas = &testDeltas{update: true, ref: [4]int{60}, mode: [4]int{22}}
	frames["filter-level-sum.vp8"] = writeTestFrame(f)
	return frames
}

// TestFrameFixtures checks that testdata/frames holds the frames that
// frameFixtures writes, and that each decodes. After a change to the frame
// writer, rewrite them with
//
//	go test ./internal/vp8 -run TestFrameFixtures -update
func TestFrameFixtures(t *testing.T) {
	dir := filepath.Join("testdata", "frames")
	frames := frameFixtures()
	if *updateFrames {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, frame := range frames {
			if err := os.WriteFile(filepath.Join(dir, name), frame, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(frames) {
		t.Errorf("%s holds %d files, want %d", dir, len(entries), len(frames))
	}
	for name, frame := range frames {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
			continue
		}
		if !bytes.Equal(got, frame) {
			t.Errorf("%s differs from the frame writer's output; rewrite it with -update", name)
		}
		if _, err := Decode(frame); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
