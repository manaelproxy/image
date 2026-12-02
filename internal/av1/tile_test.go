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

package av1

import (
	"image"
	"math/rand/v2"
	"reflect"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestDecodeWorkersErrors checks that decoding the tiles of a frame in
// several goroutines returns the error that decoding them in order
// returns, that of the first malformed tile, when tiles of a frame of
// eight are truncated or have a byte changed at random, and the same
// frame when none of them is malformed. The other tests that decode a
// frame of several tiles check the frame of a valid stream; see
// decodeEncoded.
func TestDecodeWorkersErrors(t *testing.T) {
	img := toYCbCr420(imagetest.Corpus()[1].Image.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(image.Rect(0, 0, 256, 192)))
	e, err := encode(img, encodeParams{baseQIdx: testBaseQIdx, tileColsLog2: 2, tileRowsLog2: 1})
	if err != nil {
		t.Fatal(err)
	}
	tu, err := ParseTemporalUnit(e.Data, nil)
	if err != nil {
		t.Fatal(err)
	}
	fr := tu.Frames[0]
	if n := len(fr.Tiles); n != 8 {
		t.Fatalf("%d tiles, want 8", n)
	}
	errs := map[string]int{}
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 9))
		tiles := make([]Tile, len(fr.Tiles))
		for i, tile := range fr.Tiles {
			data := append([]byte(nil), tile.Data...)
			switch r.IntN(4) {
			case 0:
				data = data[:r.IntN(len(data))+1]
			case 1:
				data[r.IntN(len(data))] ^= byte(1 + r.IntN(255))
			}
			tiles[i] = Tile{Row: tile.Row, Col: tile.Col, Data: data}
		}
		want, wantErr := decodeFrame(tu.Sequence, fr.Header, tiles, decodeParams{workers: 1})
		for _, workers := range []int{3, 8} {
			got, err := decodeFrame(tu.Sequence, fr.Header, tiles, decodeParams{workers: workers})
			if !reflect.DeepEqual(err, wantErr) {
				t.Fatalf("seed %d: %d goroutines return %v, one %v", seed, workers, err, wantErr)
			}
			if err == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d: %d goroutines decode a frame that differs from that of one", seed, workers)
			}
		}
		if wantErr != nil {
			errs[wantErr.Error()]++
		}
	}
	if len(errs) < 2 {
		t.Fatalf("the changes give errors %v, want two kinds at least", errs)
	}

	// For each tile, a change that makes it fail with each kind of error,
	// found by changing it alone.
	kinds := map[string][][]byte{}
	for i := range fr.Tiles {
		r := rand.New(rand.NewPCG(uint64(i), 10))
		found := map[string]bool{}
		for range 200 {
			data := append([]byte(nil), fr.Tiles[i].Data...)
			if r.IntN(2) == 0 {
				data = data[:r.IntN(len(data))+1]
			} else {
				data[r.IntN(len(data))] ^= byte(1 + r.IntN(255))
			}
			tiles := append([]Tile(nil), fr.Tiles...)
			tiles[i].Data = data
			_, err := decodeFrame(tu.Sequence, fr.Header, tiles, decodeParams{workers: 1})
			if err == nil || found[err.Error()] {
				continue
			}
			found[err.Error()] = true
			if len(kinds[err.Error()]) == i {
				kinds[err.Error()] = append(kinds[err.Error()], data)
			}
		}
	}
	var both []string
	for k, d := range kinds {
		if len(d) == len(fr.Tiles) {
			both = append(both, k)
		}
	}
	if len(both) < 2 {
		t.Fatalf("errors %v found for every tile, want two at least", both)
	}
	// With a tile changed to fail with one error and a later tile with
	// another, every number of goroutines returns the first.
	for i := range fr.Tiles {
		for j := i + 1; j < len(fr.Tiles); j++ {
			for _, a := range both {
				for _, b := range both {
					if a == b {
						continue
					}
					tiles := append([]Tile(nil), fr.Tiles...)
					tiles[i].Data, tiles[j].Data = kinds[a][i], kinds[b][j]
					for _, workers := range []int{1, 3, 8} {
						_, err := decodeFrame(tu.Sequence, fr.Header, tiles, decodeParams{workers: workers})
						if err == nil || err.Error() != a {
							t.Errorf("tiles %d and %d changed: %d goroutines return %v, want %q", i, j, workers, err, a)
						}
					}
				}
			}
		}
	}
}

// TestDecodeWorkersIntrabc checks that a frame of four tiles that use
// intra block copy decodes in three goroutines as in one, in 4:2:0 and
// in monochrome, with motion vectors chosen at random, which point next
// to the edges of the tile among other places. The prediction of intra
// block copy is the one in the tile syntax that reads samples that the
// block does not cover, which must all be in the tile. The frames of
// TestEncodeRandomChoices are too small for intra block copy in a tile
// of their own.
func TestDecodeWorkersIntrabc(t *testing.T) {
	src := imagetest.Corpus()[0].Image.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(image.Rect(0, 0, 640, 330))
	for _, mono := range []bool{false, true} {
		img := image.Image(toYCbCr420(src))
		if mono {
			img = toGray(src)
		}
		for seed := range uint64(4) {
			p := encodeParams{baseQIdx: testBaseQIdx, intrabc: true, tileColsLog2: 1, tileRowsLog2: 1}
			p.choose = func(*source) blockChooser { return &randomChooser{r: rand.New(rand.NewPCG(seed, 11))} }
			// checkRoundTrip decodes the frame in three goroutines too.
			e := checkRoundTrip(t, img, p)
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				t.Fatal(err)
			}
			fr := tu.Frames[0]
			if n := len(fr.Tiles); n != 4 {
				t.Fatalf("%d tiles, want 4", n)
			}
			var u intraToolUse
			if _, err := decodeTilesWith(tu.Sequence, fr.Header, fr.Tiles, decodeParams{workers: 3, uses: &u}); err != nil {
				t.Fatal(err)
			}
			if u.intrabc == 0 {
				t.Fatalf("mono %v, seed %d: no block uses intra block copy", mono, seed)
			}
		}
	}
}

// BenchmarkDecodeTilesParallel measures decoding the tiles of a frame of
// several, in up to GOMAXPROCS goroutines: the images of
// BenchmarkDecodeTiles, at quality 75 too, coded with four times as many
// tile columns and twice as many tile rows as uniform tile spacing needs
// at least, as many of them as the superblocks allow.
func BenchmarkDecodeTilesParallel(b *testing.B) {
	for _, c := range imagetest.Corpus() {
		if r := c.Image.Bounds(); r.Dx()*r.Dy() < 128*96 {
			continue
		}
		b.Run(c.Name, func(b *testing.B) {
			e, err := encode(toYCbCr420(c.Image), encodeParams{baseQIdx: baseQIdxForQuality(75), tileColsLog2: 2, tileRowsLog2: 1})
			if err != nil {
				b.Fatal(err)
			}
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				b.Fatal(err)
			}
			fr := tu.Frames[0]
			b.ReportAllocs()
			for b.Loop() {
				if _, err := decodeTiles(tu.Sequence, fr.Header, fr.Tiles, nil); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(fr.Tiles)), "tiles")
		})
	}
}
