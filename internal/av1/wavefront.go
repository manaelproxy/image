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
	"runtime"
	"sync"
	"sync/atomic"
)

// rdEncoder codes the tiles of a frame with the choices of rdChooser,
// searching in up to workers goroutines, and in no more than a tile has
// rows of superblocks or half as many as it has columns, rounded up.
//
// The search of a superblock reads only part of the state that the
// superblocks before it in the tile leave: the samples of the
// superblocks to its left, above left, above and above right, which its
// intra prediction reads, and the contexts and mode info of those to its
// left and above. It costs the symbols with the default CDFs, which do
// not adapt, rather than with those that the writing has adapted. Each
// row of superblocks of a tile is therefore searched by one goroutine,
// from left to right, which searches a superblock once the row above has
// been searched two superblocks past it, a wavefront, so that every
// search reads the state that searching the tile in order leaves. The
// goroutine that called Encode writes the superblocks in the order of
// the tile, each once it has been searched, with the CDFs that the
// symbol coder adapts. What is chosen, and so the output, is the same
// whatever the number of goroutines.
//
// The searches share CurrFrame and the arrays of mode info, of which each
// writes only those of its own superblock, and the above contexts of the
// tile, of which each writes only the columns of its superblock, which
// the row above has finished with. Each has left contexts of its own,
// cleared at the start of its row. The writing keeps arrays of mode info
// and contexts of its own, which its symbols depend on, and reads nothing
// that the searches write but their choices.
type rdEncoder struct {
	f *frameState
	// written is the state that the writing reads and updates: the
	// arrays of mode info of f, held separately, without CurrFrame,
	// since the search has reconstructed the frame.
	written *frameState
	// choosers holds a chooser for each goroutine that has searched.
	choosers []*rdChooser
	workers  int
	// trace and levels are those of encodeParams.
	trace  *[]int
	levels *[]int32
}

// newRDEncoder returns an rdEncoder of the frame f, which is to code src,
// with the parameters p. It searches in up to p.workers goroutines, or
// GOMAXPROCS if that is 0.
func newRDEncoder(src *source, f *frameState, p encodeParams) *rdEncoder {
	w := *f
	w.cur = [3]plane{}
	n := f.miRows * f.miCols
	w.miSizes, w.yModes = make([]blockSize, n), make([]predMode, n)
	w.skips, w.txTypes = make([]bool, n), make([]txType, n)
	workers := p.workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	return &rdEncoder{
		f: f, written: &w, choosers: []*rdChooser{newRDChooser(src, f)},
		workers: workers, trace: p.trace, levels: p.levels,
	}
}

// searcher searches the superblocks of a tile with a chooser of its own,
// with t.est set.
type searcher struct {
	t *tileCoder
	c *rdChooser
}

// searcher returns the k-th searcher of the tile at tileRow, tileCol,
// which shares the above contexts of first unless first is nil.
func (e *rdEncoder) searcher(k, tileRow, tileCol int, first *searcher) *searcher {
	for len(e.choosers) <= k {
		e.choosers = append(e.choosers, e.choosers[0].fork())
	}
	c := e.choosers[k]
	t := newTileCoderCDFs(e.f, tileRow, tileCol, c.defaults)
	// The search costs the symbols with the default CDFs rather than
	// writing them, so its encoder writes nothing.
	t.enc, t.choose, t.est = new(symbolEncoder), c, true
	if first != nil {
		t.aboveLevel, t.aboveDc = first.t.aboveLevel, first.t.aboveDc
	}
	return &searcher{t: t, c: c}
}

// search chooses how to code the superblock at r, c, leaves the state
// that coding it so leaves, and sets out to the choices.
func (s *searcher) search(r, c int, out *sbChoices) {
	s.c.startSuperblock()
	s.t.superblock(r, c)
	s.c.collect(s.t.f, r, c, out)
}

// tile codes the tile at tileRow, tileCol, and returns its data.
func (e *rdEncoder) tile(tileRow, tileCol int) []byte {
	w := newTileCoder(e.written, tileRow, tileCol)
	replay := new(replayChooser)
	w.enc, w.choose, w.reconstructed, w.trace, w.levels = new(symbolEncoder), replay, true, e.trace, e.levels
	w.enc.init(e.f.hdr.DisableCDFUpdate)
	sb4 := e.f.sbSize4
	rows := (w.miRowEnd - w.miRowStart + sb4 - 1) / sb4
	cols := (w.miColEnd - w.miColStart + sb4 - 1) / sb4
	pos := func(i, j int) (int, int) { return w.miRowStart + i*sb4, w.miColStart + j*sb4 }
	write := func(i, j int, sb *sbChoices) {
		if j == 0 {
			w.clearLeftContext()
		}
		replay.start(sb)
		w.superblock(pos(i, j))
	}
	// A row searches each superblock two behind the row above, so no
	// more than half the columns' worth of rows are searched at once, and
	// a goroutine more would only hold scratch space.
	workers := min(e.workers, rows, (cols+1)/2)

	if workers <= 1 {
		s := e.searcher(0, tileRow, tileCol, nil)
		var sb sbChoices
		for i := range rows {
			s.t.clearLeftContext()
			for j := range cols {
				r, c := pos(i, j)
				s.search(r, c, &sb)
				write(i, j, &sb)
			}
		}
		return w.enc.finish()
	}

	var (
		mu    sync.Mutex
		ready = sync.NewCond(&mu)
		// done is how many superblocks of each row have been searched,
		// and searched the choices of each, held until it is written.
		done     = make([]int, rows)
		searched = make([]*sbChoices, rows*cols)
		// free holds the choices of superblocks that have been written,
		// for the search to reuse.
		free    []*sbChoices
		nextRow atomic.Int64
		wg      sync.WaitGroup
	)
	first := e.searcher(0, tileRow, tileCol, nil)
	for k := range workers {
		s := first
		if k > 0 {
			s = e.searcher(k, tileRow, tileCol, first)
		}
		wg.Go(func() {
			for {
				i := int(nextRow.Add(1)) - 1
				if i >= rows {
					return
				}
				s.t.clearLeftContext()
				for j := range cols {
					mu.Lock()
					for i > 0 && done[i-1] < min(j+2, cols) {
						ready.Wait()
					}
					var sb *sbChoices
					if n := len(free); n > 0 {
						sb, free = free[n-1], free[:n-1]
					} else {
						sb = new(sbChoices)
					}
					mu.Unlock()
					r, c := pos(i, j)
					s.search(r, c, sb)
					mu.Lock()
					searched[i*cols+j], done[i] = sb, j+1
					ready.Broadcast()
					mu.Unlock()
				}
			}
		})
	}
	for i := range rows {
		for j := range cols {
			mu.Lock()
			for done[i] <= j {
				ready.Wait()
			}
			sb := searched[i*cols+j]
			searched[i*cols+j] = nil
			mu.Unlock()
			write(i, j, sb)
			mu.Lock()
			free = append(free, sb)
			mu.Unlock()
		}
	}
	wg.Wait()
	return w.enc.finish()
}

// sbChoices is what the search chose for a superblock, in the order in
// which the syntax codes it: the partition of each block for which
// decode_partition() codes or infers one, and the choices of each block,
// whose first indexes choices, whose off in turn indexes levels.
type sbChoices struct {
	parts     []partition
	decisions []blockDecision
	choices   []savedChoice
	levels    []int32
}

// startSuperblock clears the choices recorded for the superblock before.
func (c *rdChooser) startSuperblock() {
	c.parts = [16][16][5]uint8{}
	clear(c.blocks[:])
	c.decisions, c.choices, c.levels = c.decisions[:0], c.choices[:0], c.levels[:0]
}

// collect sets out to the choices of the blocks that the superblock at
// r, col is coded with, out of those that its search recorded for every
// candidate it coded.
func (c *rdChooser) collect(f *frameState, r, col int, out *sbChoices) {
	out.parts, out.decisions = out.parts[:0], out.decisions[:0]
	out.choices, out.levels = out.choices[:0], out.levels[:0]
	c.collectPartition(f, r, col, f.sbSize, out)
}

// collectPartition follows decode_partition(), Section 5.11.4, for the
// block of size bSize at r, col, through the partitions that the search
// chose, which are those that rdChooser.partition tries.
func (c *rdChooser) collectPartition(f *frameState, r, col int, bSize blockSize, out *sbChoices) {
	if r >= f.miRows || col >= f.miCols {
		return
	}
	p := partitionNone
	if bSize >= block8x8 {
		mask := f.sbSize4 - 1
		p = partition(c.parts[r&mask][col&mask][miWidthLog2[bSize]] - 1)
		out.parts = append(out.parts, p)
	}
	half := int(numW4[bSize]) >> 1
	subSize := partitionSubsize[p][bSize]
	switch p {
	case partitionNone:
		c.collectBlock(f, r, col, subSize, out)
	case partitionHorz:
		c.collectBlock(f, r, col, subSize, out)
		if r+half < f.miRows {
			c.collectBlock(f, r+half, col, subSize, out)
		}
	case partitionVert:
		c.collectBlock(f, r, col, subSize, out)
		if col+half < f.miCols {
			c.collectBlock(f, r, col+half, subSize, out)
		}
	case partitionSplit:
		c.collectPartition(f, r, col, subSize, out)
		c.collectPartition(f, r, col+half, subSize, out)
		c.collectPartition(f, r+half, col, subSize, out)
		c.collectPartition(f, r+half, col+half, subSize, out)
	default:
		panic("av1: the search chose a partition that it does not try")
	}
}

// collectBlock appends to out the choices of the block of size bSize at
// r, col.
func (c *rdChooser) collectBlock(f *frameState, r, col int, bSize blockSize, out *sbChoices) {
	mask := f.sbSize4 - 1
	d := c.decisions[c.blocks[((r&mask)*16+(col&mask))*int(blockSizes)+int(bSize)]-1]
	first := len(out.choices)
	for _, ch := range c.choices[d.first : d.first+d.n] {
		out.choices = append(out.choices, savedChoice{typ: ch.typ, off: int32(len(out.levels)), n: ch.n})
		out.levels = append(out.levels, c.levels[ch.off:ch.off+ch.n]...)
	}
	d.first = int32(first)
	out.decisions = append(out.decisions, d)
}

// replayChooser gives the writing of a superblock the choices that the
// search made for it, in the order in which the syntax asks for them.
type replayChooser struct {
	sb          *sbChoices
	part, block int
	// replay is the choices of the transform blocks of the block being
	// written, and next the index of the next.
	replay []savedChoice
	next   int
}

// start gives the superblock about to be written the choices sb.
func (c *replayChooser) start(sb *sbChoices) {
	c.sb, c.part, c.block = sb, 0, 0
}

func (c *replayChooser) partition(*tileCoder, int, int, blockSize, bool, bool) (partition, bool) {
	p := c.sb.parts[c.part]
	c.part++
	return p, false
}

func (c *replayChooser) modes(t *tileCoder) {
	d := &c.sb.decisions[c.block]
	c.block++
	d.setModes(&t.b)
	c.replay, c.next = c.sb.choices[d.first:d.first+d.n], 0
}

func (c *replayChooser) quantize(_ *tileCoder, _, _, _ int, _ txSize, _ []txType, quant []int32) txType {
	ch := c.replay[c.next]
	c.next++
	copy(quant, c.sb.levels[ch.off:ch.off+ch.n])
	return ch.typ
}
