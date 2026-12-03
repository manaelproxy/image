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

import "math"

// lambdaScale sets the Lagrange multiplier λ by which the encoder weighs
// bits against squared error: λ = lambdaScale / 256 × s² ≈ 0.078 × s²
// per bit, where s = ac_q / 8 is the luma AC quantizer step in units of
// a sample, since the transforms scale the residual by about 8. The
// squared error that quantizing with step s adds grows with s², so the
// error that a bit is worth grows with it too. It was chosen over the
// benchmark corpus by the size relative to avifenc at equal SSIM: 20
// and 24 gave sizes within 0.1% of each other, and 16 and 32 output
// 1.9% and 1.4% larger; the real photograph favoured the smaller
// values, 16 giving it 0.9% less than 20 and 32 4.2% more.
const lambdaScale = 20

// Bounds of the search. Each caps the work per sample whatever the image
// holds. Each was measured over the benchmark corpus by the size
// relative to avifenc at equal SSIM and by the time to encode, against
// the search with that bound relaxed, one at a time and mostly before
// the others were set, so that the figures are approximate.
const (
	// lumaCandidates is how many of the luma modes whose predictions
	// cost least are coded in full, with DCT_DCT, to choose between them.
	// Three would make the output 0.5% smaller and take 14% longer,
	// together with a second chroma candidate; one makes it 0.6%
	// larger. Coding each candidate with every transform type, rather
	// than only the one chosen, would make the output 1.1% smaller and
	// take 45% longer.
	lumaCandidates = 2
	// chromaCandidates is the same for the chroma modes.
	chromaCandidates = 1
	// angleRefine is how many of the directional modes whose
	// predictions cost least with an angle delta of 0 are tried with the
	// other angle deltas. Two make no difference that the corpus shows;
	// none makes the output 3.7% larger.
	angleRefine = 1
)

// rdChooser is the encoder's choice of partitions, modes, transform
// types and levels: each is the one, among those it tries, with the
// least cost, the squared error of the reconstruction against the
// source plus λ times the bits it takes with the default CDFs of
// Section 9.4, those that each tile starts from. The CDFs that the
// symbol coder adapts are not followed, so that a choice does not
// depend on the choices made before it in the tile other than through
// the contexts and the reconstruction.
//
// The partition of each square block from the superblock down to 16 × 16
// is chosen among PARTITION_NONE, PARTITION_HORZ, PARTITION_VERT and
// PARTITION_SPLIT, and that of an 8 × 8 block among the first three, as
// many as the block allows at the edge of the frame, by coding the block
// with each, the quarters of a split searched in turn in the same way.
// Without PARTITION_HORZ and PARTITION_VERT the output is 4% larger and
// the search two and a half times as fast, and trying them only from
// 16 × 16 up already loses most of that. Splitting 8 × 8 blocks into
// 4 × 4 blocks would make the output 0.4% smaller and take 11% longer,
// and the extended partitions, the 4:1 and the three-way ones, are not
// tried.
//
// The modes of each block are chosen in two steps. Every luma mode, and
// every angle delta of the angleRefine directional modes that cost least
// without one, is costed by the squared error of its prediction and the
// bits of the mode, and the lumaCandidates that cost least are coded in
// full with DCT_DCT, keeping the one that costs least. That one is coded
// again with every transform type of its set, each transform block
// taking the type that costs least, or no coefficients at all if that
// costs less, except in a lossless block; DCT_DCT and no coefficients
// are costed as they were for the candidate, unless a transform block
// before it in the block chose otherwise than then, which changes what
// it is predicted from. The chroma modes, chroma from
// luma left out, are chosen in the same way among chromaCandidates,
// after the luma mode, which their CDF depends on; the chroma transform
// type follows from the mode. Each level is the one whose dequantized
// value is nearest the coefficient. A block whose levels are all zero,
// or that costs less coded as its prediction alone, is skipped.
//
// The choices are made in the coding order, each with the reconstruction
// of the blocks before it, as the decoder will hold it. The search codes
// each candidate with the tile syntax itself, with tileCoder.est set so
// that the symbols are costed rather than written, and restores the
// frame state between candidates. The levels it tries for a transform
// block are counted by coeffCosts from the costs of the symbols with the
// default CDFs, computed once, without coding them, which gives the
// count that coding them would. Once the modes are chosen, the block is
// coded with them to count its bits in the contexts that each transform
// block leaves the next, but, unless it is skipped, not predicted or
// reconstructed again: the candidates chosen, coded last or saved when
// a later one was coded, have left its reconstruction. It leaves the state that the partition
// costing least left, which the search of the block above takes as that
// partition's coding, so that each block is coded once for each
// candidate of the smallest block searched that holds it, not again at
// every level above. Its choices are recorded for each superblock, and
// collect gathers those of the blocks the superblock is coded with, which
// the writing takes, with the reconstruction that the search left, rather
// than reconstructing the blocks again. rdEncoder searches different
// superblocks in different goroutines, each with a chooser of its own.
type rdChooser struct {
	src *source
	// lambda is λ in the units of rdCost.
	lambda int64
	// defaults are the default CDFs, which the search costs symbols
	// with, and costs the costs of the symbols of the coefficients with
	// them.
	defaults *cdfs
	costs    *coeffCosts
	// force, when forcing is set, is the partition that the search is
	// coding the block at forceR, forceC of size forceSize with.
	forcing        bool
	forceR, forceC int
	forceSize      blockSize
	forceP         partition
	// parts and blocks hold the choices of the current superblock, of
	// 64 × 64 samples, which is all the encoder uses, by the position
	// in mode info units inside it: parts the partition of each square
	// block plus one, by Mi_Width_Log2, and blocks the index plus one in
	// decisions of the choices of each block, by its size. The levels
	// of the transform blocks are held in choices and levels.
	parts     [16][16][5]uint8
	blocks    [16 * 16 * int(blockSizes)]int32
	decisions []blockDecision
	choices   []savedChoice
	levels    []int32
	// replay is the choices of the transform blocks of the block being
	// coded, and next the index of the next to be coded.
	replay []savedChoice
	next   int
	// reuse, while the luma candidate that won with DCT_DCT is coded
	// with every transform type, is the list of its choices, whose
	// firstType results its transform blocks take while reuseOK is set,
	// reuseNext being the index of the next.
	reuse     *choiceList
	reuseOK   bool
	reuseNext int
	// sink receives the choices of the candidate being coded; cur, best,
	// curUV and bestUV are the lists of the luma and chroma candidates
	// being coded and the best so far.
	sink          *choiceList
	cur, best     *choiceList
	curUV, bestUV *choiceList
	// allTypes is set while the candidates are coded with every
	// transform type, and otherwise only with the first, DCT_DCT.
	allTypes          bool
	trialRate         uint64
	trialDist         uint64
	snapshots         []*searchState
	residual, coeffs  [64 * 64]int32
	quantBuf          [64 * 64]int32
	recon             [2 * 64 * 64]int32
	fwd               [64 * 64]int64
	bestLevels, zeros [1024]int32
	// bestPix holds the samples of the best candidate so far of the planes
	// that codeCandidates codes with every transform type, while a later
	// candidate is coded.
	bestPix [2][64 * 64]uint16
	// ctxLevels is the scratch space of coeffBits.
	ctxLevels [(32 + ctxPad) * ctxStride]uint8
}

// blockDecision is what the search chose for a block: its modes, its
// skip flag, and the coefficients of its transform blocks, choices[first:
// first+n] in the order the block codes them.
type blockDecision struct {
	yMode, uvMode             predMode
	angleDeltaY, angleDeltaUV int8
	skip                      bool
	first, n                  int32
}

// savedChoice is the transform type and the levels, levels[off:off+n] of
// rdChooser or of a choiceList, chosen for a transform block.
type savedChoice struct {
	typ    txType
	off, n int32
}

// choiceList holds the choices of the transform blocks of one candidate
// of a block and, while the luma candidates are coded with DCT_DCT
// alone, what first records of each.
type choiceList struct {
	ch    []savedChoice
	lv    []int32
	first []firstType
	// firstLv and firstRec hold the levels and the Residual of each
	// firstType.
	firstLv, firstRec []int32
}

// firstType is what quantize found for a luma transform block coded with
// the first of its types alone: the bits and the squared error without
// coefficients, whether it chose none, and, if any level of the type is
// not zero, ok, the bits, the squared error, the levels firstLv[lvOff:]
// and the Residual firstRec[recOff:] with it.
type firstType struct {
	zeroRate, predSSE uint64
	zero, ok          bool
	rate, sse         uint64
	lvOff, recOff     int32
}

func (l *choiceList) reset() {
	l.ch, l.lv = l.ch[:0], l.lv[:0]
	l.first, l.firstLv, l.firstRec = l.first[:0], l.firstLv[:0], l.firstRec[:0]
}

func (l *choiceList) add(typ txType, levels []int32) {
	l.ch = append(l.ch, savedChoice{typ: typ, off: int32(len(l.lv)), n: int32(len(levels))})
	l.lv = append(l.lv, levels...)
}

func newRDChooser(src *source, f *frameState) *rdChooser {
	_, ac := planeQuantizers(&f.hdr.Quantization, int(f.hdr.Quantization.BaseQIdx), f.bitDepth)
	q := int64(ac[0])
	defaults := newDefaultCDFs(f.hdr.Quantization.BaseQIdx)
	c := &rdChooser{src: src, lambda: max(lambdaScale*q*q>>6, 1), defaults: defaults, costs: newCoeffCosts(defaults)}
	return c.fork()
}

// fork returns a chooser with the parameters of c and scratch space of
// its own, which another goroutine can search with while c does. They
// share the default CDFs and the costs of the coefficients, which
// neither changes.
func (c *rdChooser) fork() *rdChooser {
	return &rdChooser{
		src: c.src, lambda: c.lambda, defaults: c.defaults, costs: c.costs,
		cur: newLumaChoiceList(), best: newLumaChoiceList(),
		curUV: new(choiceList), bestUV: new(choiceList),
	}
}

// newLumaChoiceList returns a choiceList with room for what first
// records of the luma of a block of 64 × 64 samples, the largest the
// encoder codes: one transform block of 64 × 64, or 256 of 4 × 4 in a
// lossless block.
func newLumaChoiceList() *choiceList {
	return &choiceList{
		first:    make([]firstType, 0, 256),
		firstLv:  make([]int32, 0, 64*64),
		firstRec: make([]int32, 0, 64*64),
	}
}

// rdCost returns the cost of squared error dist and rate bits in
// 1/costScale bit: dist + λ × bits, in 1/65536.
func (c *rdChooser) rdCost(dist, rate uint64) int64 {
	return int64(dist)<<16 + c.lambda*int64(rate)
}

// estimate sets t to cost symbols with the default CDFs, and returns
// the function that sets it back as it was, bits included.
func (c *rdChooser) estimate(t *tileCoder) func() {
	cdf, est, bits := t.cdf, t.est, t.bits
	t.cdf, t.est = c.defaults, true
	return func() { t.cdf, t.est, t.bits = cdf, est, bits }
}

func (c *rdChooser) partition(t *tileCoder, r, col int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	if c.forcing && r == c.forceR && col == c.forceC && bSize == c.forceSize {
		c.forcing = false
		return c.forceP, false
	}
	mask := t.f.sbSize4 - 1
	d := &c.parts[r&mask][col&mask][miWidthLog2[bSize]]
	if *d != 0 {
		return partition(*d - 1), false
	}
	p, coded := c.searchPartition(t, r, col, bSize, hasRows, hasCols)
	*d = uint8(p) + 1
	return p, coded
}

// searchState holds the frame state over a block whose partition is
// being searched: before, as the search found it, and best, as the
// candidate that costs least so far left it.
type searchState struct{ before, best snapshot }

// searchPartition returns the partition of the block of size bSize at
// r, c that costs least, and whether it has coded the block with it, as
// blockChooser.partition reports. It codes the block with each partition
// it chooses between, and leaves the state that the one it returns
// leaves, with t.bits counting its bits.
func (c *rdChooser) searchPartition(t *tileCoder, r, col int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	var buf [4]partition
	cands := buf[:0]
	for _, p := range [...]partition{partitionNone, partitionHorz, partitionVert, partitionSplit} {
		if validPartition(p, bSize, hasRows, hasCols) {
			cands = append(cands, p)
		}
	}
	if bSize == block8x8 && len(cands) > 1 {
		// No 4 × 4 blocks, unless the frame leaves no other partition.
		cands = cands[:len(cands)-1]
	}
	if len(cands) == 1 {
		return cands[0], false
	}
	depth := int(miWidthLog2[t.f.sbSize] - miWidthLog2[bSize])
	for len(c.snapshots) <= depth {
		s := new(searchState)
		s.before.alloc(t.f, bSize)
		s.best.alloc(t.f, bSize)
		c.snapshots = append(c.snapshots, s)
	}
	s := c.snapshots[depth]
	s.before.save(t, r, col, bSize)
	bits := t.bits
	best, bestCost, bestRate, bestI := cands[0], int64(math.MaxInt64), uint64(0), 0
	last := len(cands) - 1
	for i, p := range cands {
		if i > 0 {
			s.before.restore(t)
			t.bits = bits
		}
		c.forcing, c.forceR, c.forceC, c.forceSize, c.forceP = true, r, col, bSize, p
		t.partition(r, col, bSize)
		rate := t.bits - bits
		if cost := c.rdCost(c.areaSSE(t, r, col, bSize), rate); cost < bestCost {
			best, bestCost, bestRate, bestI = p, cost, rate, i
			if i < last {
				// The last candidate leaves its state in place.
				s.best.save(t, r, col, bSize)
			}
		}
	}
	if bestI < last {
		s.best.restore(t)
	}
	t.bits = bits + bestRate
	return best, true
}

// areaSSE returns the squared error, inside the image, of the samples
// of every plane of CurrFrame that the block of size bSize at r, c
// covers.
func (c *rdChooser) areaSSE(t *tileCoder, r, col int, bSize blockSize) uint64 {
	f := t.f
	var sum uint64
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		x0, y0 := col*4>>subX, r*4>>subY
		w, h := blockWidth(bSize)>>subX, blockHeight(bSize)>>subY
		sum += c.rectSSE(t, p, x0, y0, w, h)
	}
	return sum
}

// rectSSE returns the squared error of the w × h samples of plane p of
// CurrFrame at x0, y0 against the source, inside the image.
func (c *rdChooser) rectSSE(t *tileCoder, p, x0, y0, w, h int) uint64 {
	sp, cp := &c.src.planes[p], &t.f.cur[p]
	x1, y1 := min(x0+w, sp.width), min(y0+h, sp.height)
	// A block may start right of the image, where it has no samples.
	if x1 <= x0 {
		return 0
	}
	var sum uint64
	for y := y0; y < y1; y++ {
		// Slicing each row to the rectangle once lets the loop run
		// without a bounds check per sample.
		d := cp.pix[y*cp.stride+x0:][:x1-x0]
		if sp.pix16 != nil {
			sum += rowSSE(sp.pix16[y*sp.stride+x0:y*sp.stride+x1], d)
		} else {
			sum += rowSSE(sp.pix[y*sp.stride+x0:y*sp.stride+x1], d)
		}
	}
	return sum
}

// rowSSE returns the squared error of the samples d against s, of the
// same length.
func rowSSE[T uint8 | uint16](s []T, d []uint16) uint64 {
	d = d[:len(s)]
	var sum uint64
	for x, v := range s {
		e := int64(d[x]) - int64(v)
		sum += uint64(e * e)
	}
	return sum
}

// rowResidual sets res to the samples s less the prediction pred, all of
// the same length, and returns its squared sum.
func rowResidual[T uint8 | uint16](res []int32, s []T, pred []uint16) uint64 {
	res, pred = res[:len(s)], pred[:len(s)]
	var sum uint64
	for j, v := range s {
		d := int32(v) - int32(pred[j])
		res[j] = d
		sum += uint64(d * d)
	}
	return sum
}

// planeSSE returns the squared error of plane p of the current block in
// CurrFrame against the source, inside the image.
func (c *rdChooser) planeSSE(t *tileCoder, p int) uint64 {
	b := &t.b
	subX, subY := t.f.planeSubsampling(p)
	planeSz := subsampledSize[b.miSize][subX][subY]
	return c.rectSSE(t, p, b.miCol>>subX*4, b.miRow>>subY*4, blockWidth(planeSz), blockHeight(planeSz))
}

// modeCand is a mode and angle delta of a block with the cost of its
// prediction, and the squared error of the prediction.
type modeCand struct {
	mode  predMode
	delta int
	cost  int64
	sse   uint64
}

func (c *rdChooser) modes(t *tileCoder) {
	b := &t.b
	mask := t.f.sbSize4 - 1
	key := ((b.miRow&mask)*16+(b.miCol&mask))*int(blockSizes) + int(b.miSize)
	if i := c.blocks[key]; i > 0 {
		c.apply(t, &c.decisions[i-1])
		return
	}
	restore := c.estimate(t)
	d := c.searchModes(t)
	restore()
	c.decisions = append(c.decisions, d)
	c.blocks[key] = int32(len(c.decisions))
	c.apply(t, &c.decisions[len(c.decisions)-1])
	// The search has left the reconstruction of the modes and levels it
	// chose, unless the block is skipped, whose reconstruction is its
	// prediction alone, which the trials overwrote.
	b.reconstructed = !d.skip
}

// apply gives the current block the choices of d.
func (c *rdChooser) apply(t *tileCoder, d *blockDecision) {
	d.setModes(&t.b)
	c.replay, c.next = c.choices[d.first:d.first+d.n], 0
}

// setModes gives b the modes, the angle deltas and the skip flag of d.
func (d *blockDecision) setModes(b *block) {
	b.yMode, b.angleDeltaY, b.uvMode, b.angleDeltaUV = d.yMode, int(d.angleDeltaY), d.uvMode, int(d.angleDeltaUV)
	b.skip = d.skip
}

// searchModes chooses the modes, the transform types and levels, and the
// skip flag of the current block, and records them. It leaves
// blockDecoded as it found it, and CurrFrame holding the reconstruction
// of the block with the modes, transform types and levels it chose, as
// if the block were not skipped.
func (c *rdChooser) searchModes(t *tileCoder) blockDecision {
	b := &t.b

	// Luma.
	var candsBuf [8]modeCand
	cands := candsBuf[:lumaCandidates]
	n := c.preselect(t, 0, cands)
	bestY := c.codeCandidates(t, 0, cands[:n], &c.cur, &c.best, false)
	win := cands[bestY.i]
	c.reuse, c.reuseOK, c.reuseNext = c.best, true, 0
	bestY = c.codeCandidates(t, 0, []modeCand{win}, &c.cur, &c.best, true)
	c.reuse = nil
	b.yMode, b.angleDeltaY = win.mode, win.delta
	predDist := win.sse
	dist, rate := bestY.dist, bestY.rate
	nonzero := bestY.nonzero

	// Chroma.
	c.bestUV.reset()
	if b.hasChroma {
		var uvBuf [8]modeCand
		uv := uvBuf[:chromaCandidates]
		n := c.preselect(t, 1, uv)
		bestUV := c.codeCandidates(t, 1, uv[:n], &c.curUV, &c.bestUV, true)
		b.uvMode, b.angleDeltaUV = uv[bestUV.i].mode, uv[bestUV.i].delta
		predDist += uv[bestUV.i].sse
		dist, rate = dist+bestUV.dist, rate+bestUV.rate
		nonzero = nonzero || bestUV.nonzero
	}

	// skip, unless the block is lossless and has levels to code.
	skipCDF := t.skipCDF()
	skip := !nonzero
	if !skip && !b.lossless {
		skip = c.rdCost(predDist, uint64(symbolCost(skipCDF, 1))) <=
			c.rdCost(dist, rate+uint64(symbolCost(skipCDF, 0)))
	}

	d := blockDecision{
		yMode: b.yMode, uvMode: b.uvMode, angleDeltaY: int8(b.angleDeltaY), angleDeltaUV: int8(b.angleDeltaUV),
		skip: skip, first: int32(len(c.choices)),
	}
	if !skip {
		for _, l := range [...]*choiceList{c.best, c.bestUV} {
			for _, ch := range l.ch {
				c.choices = append(c.choices, savedChoice{typ: ch.typ, off: int32(len(c.levels)), n: ch.n})
				c.levels = append(c.levels, l.lv[ch.off:ch.off+ch.n]...)
			}
		}
	}
	d.n = int32(len(c.choices)) - d.first
	return d
}

// preselect fills cands with the modes and angle deltas of the luma
// (plane 0) or the chroma (plane 1) of the current block whose
// prediction costs least, cheapest first, counting the squared error of
// the prediction and the bits of the mode, and returns how many it
// filled. Every mode is tried with an angle delta of 0, chroma from luma
// left out, and the angleRefine directional modes that cost least with
// it are tried with every other angle delta that the block codes. It
// leaves CurrFrame holding one of the predictions.
func (c *rdChooser) preselect(t *tileCoder, plane int, cands []modeCand) int {
	b := &t.b
	first, end := 0, 1
	var cdf []uint16
	if plane == 0 {
		cdf = t.yModeCDF()
	} else {
		first, end = 1, 3
		cdf = t.uvModeCDF()
	}
	b.skip = true
	try := func(m predMode, d int) modeCand {
		if plane == 0 {
			b.yMode, b.angleDeltaY = m, d
		} else {
			b.uvMode, b.angleDeltaUV = m, d
		}
		t.residual(first, end)
		t.clearDecoded(first, end)
		var sse uint64
		for p := first; p < end; p++ {
			sse += c.planeSSE(t, p)
		}
		return modeCand{mode: m, delta: d, sse: sse, cost: c.rdCost(sse, uint64(symbolCost(cdf, int(m))+t.angleDeltaCost(m, d)))}
	}
	n := 0
	insert := func(cand modeCand) {
		// In order of cost; of equal costs, the first tried.
		i := min(n, len(cands)-1)
		if n == len(cands) && cand.cost >= cands[i].cost {
			return
		}
		for i > 0 && cands[i-1].cost > cand.cost {
			cands[i] = cands[i-1]
			i--
		}
		cands[i] = cand
		n = min(n+1, len(cands))
	}
	// The directional modes, cheapest first.
	var dir [paethPred - vPred]modeCand
	nDir := 0
	for m := dcPred; m <= paethPred; m++ {
		cand := try(m, 0)
		insert(cand)
		if isDirectional(m) {
			i := nDir
			for i > 0 && dir[i-1].cost > cand.cost {
				dir[i] = dir[i-1]
				i--
			}
			dir[i] = cand
			nDir++
		}
	}
	if b.miSize >= block8x8 {
		for _, d := range dir[:min(angleRefine, nDir)] {
			for delta := -maxAngleDelta; delta <= maxAngleDelta; delta++ {
				if delta != 0 {
					insert(try(d.mode, delta))
				}
			}
		}
	}
	return n
}

// coded is the result of coding a candidate of codeCandidates: its index,
// the squared error of its reconstruction, the bits of its mode and its
// transform blocks, and whether any level is not zero.
type coded struct {
	i          int
	dist, rate uint64
	nonzero    bool
}

// codeCandidates codes the luma (plane 0) or the chroma (plane 1) of the
// current block with each of cands, choosing the transform types and
// levels of its transform blocks, and returns the one that costs least,
// whose choices it leaves in *best; *cur is scratch. The bits of the
// mode are those preselect counted. With allTypes, which codes the
// planes for the last time, it leaves CurrFrame holding the
// reconstruction of the candidate it returns, which it saves while a
// later candidate overwrites it.
func (c *rdChooser) codeCandidates(t *tileCoder, plane int, cands []modeCand, cur, best **choiceList, allTypes bool) coded {
	c.allTypes = allTypes
	b := &t.b
	first, end := 0, 1
	var cdf []uint16
	if plane == 0 {
		cdf = t.yModeCDF()
	} else {
		first, end = 1, 3
		cdf = t.uvModeCDF()
	}
	var out coded
	bestCost := int64(math.MaxInt64)
	last := len(cands) - 1
	for i, m := range cands {
		if plane == 0 {
			b.yMode, b.angleDeltaY = m.mode, m.delta
		} else {
			b.uvMode, b.angleDeltaUV = m.mode, m.delta
		}
		(*cur).reset()
		c.sink, c.trialRate, c.trialDist = *cur, 0, 0
		b.skip = false
		t.trial, t.trialNonzero = true, false
		t.residual(first, end)
		t.trial = false
		t.clearDecoded(first, end)
		modeRate := uint64(symbolCost(cdf, int(m.mode)) + t.angleDeltaCost(m.mode, m.delta))
		if cost := c.rdCost(c.trialDist, c.trialRate+modeRate); cost < bestCost {
			bestCost = cost
			out = coded{i: i, dist: c.trialDist, rate: c.trialRate, nonzero: t.trialNonzero}
			*cur, *best = *best, *cur
			if allTypes && i < last {
				c.copyBlock(t, first, end, true)
			}
		}
	}
	if allTypes && out.i < last {
		c.copyBlock(t, first, end, false)
	}
	return out
}

// copyBlock copies the samples of the current block in the planes from
// first to before end, at most two, from CurrFrame to bestPix if save is
// set, and back otherwise.
func (c *rdChooser) copyBlock(t *tileCoder, first, end int, save bool) {
	f, b := t.f, &t.b
	for p := first; p < end; p++ {
		subX, subY := f.planeSubsampling(p)
		planeSz := subsampledSize[b.miSize][subX][subY]
		w, h := blockWidth(planeSz), blockHeight(planeSz)
		cp := &f.cur[p]
		pix := cp.pix[b.miRow>>subY*4*cp.stride+b.miCol>>subX*4:]
		buf := c.bestPix[p-first][:w*h]
		for y := range h {
			if save {
				copy(buf[y*w:][:w], pix[y*cp.stride:][:w])
			} else {
				copy(pix[y*cp.stride:][:w], buf[y*w:][:w])
			}
		}
	}
}

// quantize chooses the transform type and the levels of a transform
// block while the block's candidates are coded, and records them; while
// the block is coded, it returns what was recorded for the candidates
// chosen.
func (c *rdChooser) quantize(t *tileCoder, p, x, y int, txSz txSize, types []txType, quant []int32) txType {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	n := min(w, 32) * min(h, 32)
	if !t.trial {
		ch := c.replay[c.next]
		c.next++
		copy(quant[:n], c.levels[ch.off:ch.off+ch.n])
		return ch.typ
	}
	f := t.f
	sp, cp := &c.src.planes[p], &f.cur[p]
	pw, ph := min(w, max(sp.width-x, 0)), min(h, max(sp.height-y, 0))
	res := c.residual[:w*h]
	clear(res)
	var predSSE uint64
	if pw == 0 {
		// The block lies right of the image, where the source has no
		// samples.
		ph = 0
	}
	for i := range ph {
		row, pred := res[i*w:][:pw], cp.pix[(y+i)*cp.stride+x:][:pw]
		if sp.pix16 != nil {
			predSSE += rowResidual(row, sp.pix16[(y+i)*sp.stride+x:][:pw], pred)
		} else {
			predSSE += rowResidual(row, sp.pix[(y+i)*sp.stride+x:][:pw], pred)
		}
	}
	// A transform block of the luma candidate that won with the first
	// type alone, predicted as it was then, takes what was found for that
	// type.
	var reused *firstType
	if c.reuse != nil && c.reuseOK && p == 0 && c.reuseNext < len(c.reuse.first) {
		reused = &c.reuse.first[c.reuseNext]
		c.reuseNext++
	}
	first := types[0]
	if !c.allTypes {
		types = types[:1]
	}
	// Without coefficients, unless a lossless block would lose samples.
	var zeroRate uint64
	if reused != nil {
		zeroRate = reused.zeroRate
	} else {
		zeroRate = c.coeffBits(t, p, x, y, txSz, first, c.zeros[:n])
	}
	best, bestSSE, bestRate, bestZero := first, predSSE, zeroRate, true
	bestCost := c.rdCost(predSSE, zeroRate)
	if t.b.lossless && predSSE > 0 {
		bestCost = math.MaxInt64
	}
	maxV := int32(1)<<f.bitDepth - 1
	// The residual of the best type so far is kept in one half of recon,
	// and the next type's computed in the other, cand.
	var bestRec []int32
	cand := 0
	if reused != nil {
		if reused.ok {
			if cost := c.rdCost(reused.sse, reused.rate); cost < bestCost {
				best, bestSSE, bestRate, bestZero, bestCost = first, reused.sse, reused.rate, false, cost
				copy(c.bestLevels[:n], c.reuse.firstLv[reused.lvOff:][:n])
				bestRec = c.recon[:w*h]
				copy(bestRec, c.reuse.firstRec[reused.recOff:][:w*h])
				cand = 1
			}
		}
		types = types[1:]
	}
	// What the first type gives, while the candidates are coded with it
	// alone.
	var firstLevels []int32
	var firstRate, firstSSE uint64
	for _, typ := range types {
		forwardTransformScratch(&c.fwd, c.coeffs[:], res, txSz, typ, t.b.lossless)
		if !quantize(c.quantBuf[:], c.coeffs[:], txSz, t.dcQ[p], t.acQ[p], nil, f.bitDepth) {
			continue
		}
		rec := c.recon[cand*64*64:][:w*h]
		t.inverseResidual(rec, c.quantBuf[:], p, txSz, typ)
		var sse uint64
		for i := range ph {
			for j := range pw {
				pred := int32(cp.pix[(y+i)*cp.stride+x+j])
				d := min(max(pred+rec[i*w+j], 0), maxV) - pred - res[i*w+j]
				sse += uint64(int64(d) * int64(d))
			}
		}
		rate := c.coeffBits(t, p, x, y, txSz, typ, c.quantBuf[:n])
		if !c.allTypes && p == 0 {
			firstLevels, firstRate, firstSSE = c.quantBuf[:n], rate, sse
			c.sink.firstRec = append(c.sink.firstRec, rec...)
		}
		if cost := c.rdCost(sse, rate); cost < bestCost {
			best, bestSSE, bestRate, bestZero, bestCost = typ, sse, rate, false, cost
			copy(c.bestLevels[:n], c.quantBuf[:n])
			bestRec, cand = rec, 1-cand
		}
	}
	levels := c.bestLevels[:n]
	if bestZero {
		levels = c.zeros[:n]
	}
	switch {
	case !c.allTypes && p == 0:
		ft := firstType{zeroRate: zeroRate, predSSE: predSSE, zero: bestZero}
		if firstLevels != nil {
			ft.ok, ft.rate, ft.sse = true, firstRate, firstSSE
			ft.lvOff, ft.recOff = int32(len(c.sink.firstLv)), int32(len(c.sink.firstRec)-w*h)
			c.sink.firstLv = append(c.sink.firstLv, firstLevels...)
		}
		c.sink.first = append(c.sink.first, ft)
	case reused != nil && (bestZero != reused.zero || best != first):
		// The transform blocks after this one are predicted from another
		// reconstruction than the candidate's were.
		c.reuseOK = false
	}
	c.sink.add(best, levels)
	t.trialResidual = bestRec
	c.trialRate += bestRate
	c.trialDist += bestSSE
	copy(quant[:n], levels)
	return best
}

// coeffBits returns the bits, in 1/costScale bit, that coeffs() takes to
// code levels with the transform type typ for the transform block of
// plane at x, y of size txSz, with the default CDFs, in the contexts the
// blocks coded before it leave, which it does not change.
func (c *rdChooser) coeffBits(t *tileCoder, p, x, y int, txSz txSize, typ txType, levels []int32) uint64 {
	return c.costs.coeffBits(t, &c.ctxLevels, p, x, y, txSz, typ, levels)
}

// snapshot holds the frame state that coding a block can change, over
// the block, so that the search can code it again from the same state.
type snapshot struct {
	r, c    int
	bSize   blockSize
	pix     [3][]uint16
	miSizes []blockSize
	yModes  []predMode
	skips   []bool
	txTypes []txType
	ctx     [3][4][]uint8
	// decoded holds the entries of BlockDecoded of each plane that the
	// block covers, row by row, and the only ones coding it changes, as
	// tileCoder.decodedArea describes: at most 32 × 32, in a superblock
	// of 128 × 128 samples.
	decoded        [3][32 * 32]bool
	rows, cols     int
	planeW, planeH [3]int
}

// alloc gives s room for the state over a block of size bSize, so that
// save does not grow it piece by piece.
func (s *snapshot) alloc(f *frameState, bSize blockSize) {
	bw4, bh4 := int(numW4[bSize]), int(numH4[bSize])
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		s.pix[p] = make([]uint16, 0, blockWidth(bSize)>>subX*(blockHeight(bSize)>>subY))
		for k := range s.ctx[p] {
			n := bw4 >> subX
			if k >= 2 {
				n = bh4 >> subY
			}
			s.ctx[p][k] = make([]uint8, 0, n)
		}
	}
	s.miSizes = make([]blockSize, 0, bw4*bh4)
	s.yModes = make([]predMode, 0, bw4*bh4)
	s.skips = make([]bool, 0, bw4*bh4)
	s.txTypes = make([]txType, 0, bw4*bh4)
}

// save records the state over the block of size bSize at r, c.
func (s *snapshot) save(t *tileCoder, r, c int, bSize blockSize) {
	f := t.f
	s.r, s.c, s.bSize = r, c, bSize
	bw4, bh4 := int(numW4[bSize]), int(numH4[bSize])
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		w, h := blockWidth(bSize)>>subX, blockHeight(bSize)>>subY
		s.planeW[p], s.planeH[p] = w, h
		cp := &f.cur[p]
		x0, y0 := c*4>>subX, r*4>>subY
		s.pix[p] = s.pix[p][:0]
		for y := range h {
			s.pix[p] = append(s.pix[p], cp.pix[(y0+y)*cp.stride+x0:][:w]...)
		}
		x4, y4 := c>>subX, r>>subY
		w4, h4 := bw4>>subX, bh4>>subY
		s.ctx[p][0] = append(s.ctx[p][0][:0], t.aboveLevel[p][x4:x4+w4]...)
		s.ctx[p][1] = append(s.ctx[p][1][:0], t.aboveDc[p][x4:x4+w4]...)
		s.ctx[p][2] = append(s.ctx[p][2][:0], t.leftLevel[p][y4:y4+h4]...)
		s.ctx[p][3] = append(s.ctx[p][3][:0], t.leftDc[p][y4:y4+h4]...)
		dy, dx, dh, dw := t.decodedArea(p, r, c, bSize)
		for y := range dh {
			copy(s.decoded[p][y*dw:], t.blockDecoded[p][dy+y][dx:dx+dw])
		}
	}
	s.rows, s.cols = min(bh4, f.miRows-r), min(bw4, f.miCols-c)
	s.miSizes, s.yModes, s.skips, s.txTypes = s.miSizes[:0], s.yModes[:0], s.skips[:0], s.txTypes[:0]
	for y := range s.rows {
		i := t.mi(r+y, c)
		s.miSizes = append(s.miSizes, f.miSizes[i:i+s.cols]...)
		s.yModes = append(s.yModes, f.yModes[i:i+s.cols]...)
		s.skips = append(s.skips, f.skips[i:i+s.cols]...)
		s.txTypes = append(s.txTypes, f.txTypes[i:i+s.cols]...)
	}
}

// restore sets the state back to what save recorded.
func (s *snapshot) restore(t *tileCoder) {
	s.restorePixels(t)
	s.restoreState(t)
}

// restorePixels sets CurrFrame back to what save recorded.
func (s *snapshot) restorePixels(t *tileCoder) {
	f := t.f
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		w, h := s.planeW[p], s.planeH[p]
		cp := &f.cur[p]
		x0, y0 := s.c*4>>subX, s.r*4>>subY
		for y := range h {
			copy(cp.pix[(y0+y)*cp.stride+x0:][:w], s.pix[p][y*w:])
		}
	}
}

// restoreState sets the state but CurrFrame back to what save recorded.
func (s *snapshot) restoreState(t *tileCoder) {
	f := t.f
	r, c := s.r, s.c
	bw4, bh4 := int(numW4[s.bSize]), int(numH4[s.bSize])
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		x4, y4 := c>>subX, r>>subY
		w4, h4 := bw4>>subX, bh4>>subY
		copy(t.aboveLevel[p][x4:x4+w4], s.ctx[p][0])
		copy(t.aboveDc[p][x4:x4+w4], s.ctx[p][1])
		copy(t.leftLevel[p][y4:y4+h4], s.ctx[p][2])
		copy(t.leftDc[p][y4:y4+h4], s.ctx[p][3])
		dy, dx, dh, dw := t.decodedArea(p, r, c, s.bSize)
		for y := range dh {
			copy(t.blockDecoded[p][dy+y][dx:dx+dw], s.decoded[p][y*dw:])
		}
	}
	for y := range s.rows {
		i := t.mi(r+y, c)
		copy(f.miSizes[i:i+s.cols], s.miSizes[y*s.cols:])
		copy(f.yModes[i:i+s.cols], s.yModes[y*s.cols:])
		copy(f.skips[i:i+s.cols], s.skips[y*s.cols:])
		copy(f.txTypes[i:i+s.cols], s.txTypes[y*s.cols:])
	}
}
