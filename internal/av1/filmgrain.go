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

import "manael.org/x/image/internal/ycbcr"

// The limits of film_grain_params() that the semantics of Section 6.8.20
// set as requirements of bitstream conformance.
const (
	maxYPoints      = 14 // num_y_points
	maxChromaPoints = 10 // num_cb_points and num_cr_points
	// maxARCoeffsY and maxARCoeffsUV are numPosLuma and numPosChroma
	// for the largest ar_coeff_lag, 3.
	maxARCoeffsY  = 24
	maxARCoeffsUV = 25
)

// FilmGrainParams is film_grain_params(), Section 5.9.30. The zero value
// is what reset_grain_params() leaves, for a frame that applies no
// grain. Fields hold the syntax elements with their offsets added back.
type FilmGrainParams struct {
	ApplyGrain bool
	GrainSeed  uint16
	// UpdateGrain is update_grain, which only an inter frame codes and
	// every other frame sets. Without it, RefIdx is
	// film_grain_params_ref_idx, and the parameters after it are those of
	// that reference frame, which load_grain_params() loads from the
	// state of the reference frames.
	UpdateGrain bool
	RefIdx      uint8

	// NumYPoints is num_y_points, and PointYValue and PointYScaling hold
	// point_y_value and point_y_scaling for each point, the values in
	// increasing order.
	NumYPoints    int
	PointYValue   [maxYPoints]uint8
	PointYScaling [maxYPoints]uint8
	// ChromaScalingFromLuma is chroma_scaling_from_luma.
	ChromaScalingFromLuma bool
	NumCbPoints           int
	PointCbValue          [maxChromaPoints]uint8
	PointCbScaling        [maxChromaPoints]uint8
	NumCrPoints           int
	PointCrValue          [maxChromaPoints]uint8
	PointCrScaling        [maxChromaPoints]uint8
	// ScalingShift is grain_scaling_minus_8 + 8.
	ScalingShift int
	ARCoeffLag   int
	// ARCoeffsY, ARCoeffsCb and ARCoeffsCr are ar_coeffs_y_plus_128,
	// ar_coeffs_cb_plus_128 and ar_coeffs_cr_plus_128 minus 128, and
	// zero past numPosLuma and numPosChroma or where they are not coded.
	ARCoeffsY  [maxARCoeffsY]int8
	ARCoeffsCb [maxARCoeffsUV]int8
	ARCoeffsCr [maxARCoeffsUV]int8
	// ARCoeffShift is ar_coeff_shift_minus_6 + 6.
	ARCoeffShift    int
	GrainScaleShift int
	// CbMult, CbLumaMult and CbOffset are cb_mult, cb_luma_mult and
	// cb_offset as coded, and the Cr fields cr_mult, cr_luma_mult and
	// cr_offset; the synthesis subtracts 128 and 256 from them.
	CbMult                uint8
	CbLumaMult            uint8
	CbOffset              uint16
	CrMult                uint8
	CrLumaMult            uint8
	CrOffset              uint16
	OverlapFlag           bool
	ClipToRestrictedRange bool
}

// parse reads film_grain_params() (Section 5.9.30) into g, for a frame of
// type frameType that is shown or showable, of a sequence whose
// sequence header sets film_grain_params_present and has the colour
// configuration c. It checks the requirements of bitstream conformance
// of Section 6.8.20 on the number and the order of the points, so that
// the scaling lookup initialization process of Section 7.18.3.4 can
// rely on them.
func (g *FilmGrainParams) parse(r *bitReader, c *ColorConfig, frameType FrameType) error {
	*g = FilmGrainParams{}
	if !r.flag() { // apply_grain
		return nil
	}
	g.ApplyGrain = true
	g.GrainSeed = uint16(r.f(16))
	g.UpdateGrain = frameType != InterFrame || r.flag()
	if !g.UpdateGrain {
		g.RefIdx = uint8(r.f(3))
		return nil
	}
	g.NumYPoints = int(r.f(4))
	if g.NumYPoints > maxYPoints {
		return FormatError("film grain: more than 14 luma points")
	}
	for i := range g.NumYPoints {
		g.PointYValue[i] = uint8(r.f(8))
		g.PointYScaling[i] = uint8(r.f(8))
	}
	if !c.MonoChrome {
		g.ChromaScalingFromLuma = r.flag()
	}
	if !c.MonoChrome && !g.ChromaScalingFromLuma && (!c.SubsamplingX || !c.SubsamplingY || g.NumYPoints != 0) {
		g.NumCbPoints = int(r.f(4))
		if g.NumCbPoints > maxChromaPoints {
			return FormatError("film grain: more than 10 Cb points")
		}
		for i := range g.NumCbPoints {
			g.PointCbValue[i] = uint8(r.f(8))
			g.PointCbScaling[i] = uint8(r.f(8))
		}
		g.NumCrPoints = int(r.f(4))
		if g.NumCrPoints > maxChromaPoints {
			return FormatError("film grain: more than 10 Cr points")
		}
		for i := range g.NumCrPoints {
			g.PointCrValue[i] = uint8(r.f(8))
			g.PointCrScaling[i] = uint8(r.f(8))
		}
	}
	if !increasing(g.PointYValue[:g.NumYPoints]) || !increasing(g.PointCbValue[:g.NumCbPoints]) || !increasing(g.PointCrValue[:g.NumCrPoints]) {
		return FormatError("film grain: point values not in increasing order")
	}
	if c.SubsamplingX && c.SubsamplingY && (g.NumCbPoints == 0) != (g.NumCrPoints == 0) {
		return FormatError("film grain: 4:2:0 grain for one chroma plane only")
	}
	g.ScalingShift = int(r.f(2)) + 8
	g.ARCoeffLag = int(r.f(2))
	numPosLuma, numPosChroma := g.numPos()
	if g.NumYPoints != 0 {
		for i := range numPosLuma {
			g.ARCoeffsY[i] = int8(r.f(8) - 128)
		}
	}
	if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
		for i := range numPosChroma {
			g.ARCoeffsCb[i] = int8(r.f(8) - 128)
		}
	}
	if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
		for i := range numPosChroma {
			g.ARCoeffsCr[i] = int8(r.f(8) - 128)
		}
	}
	g.ARCoeffShift = int(r.f(2)) + 6
	g.GrainScaleShift = int(r.f(2))
	if g.NumCbPoints != 0 {
		g.CbMult, g.CbLumaMult, g.CbOffset = uint8(r.f(8)), uint8(r.f(8)), uint16(r.f(9))
	}
	if g.NumCrPoints != 0 {
		g.CrMult, g.CrLumaMult, g.CrOffset = uint8(r.f(8)), uint8(r.f(8)), uint16(r.f(9))
	}
	g.OverlapFlag = r.flag()
	g.ClipToRestrictedRange = r.flag()
	return nil
}

// numPos returns numPosLuma and numPosChroma of film_grain_params(), the
// numbers of auto-regressive coefficients of luma and of each chroma
// plane.
func (g *FilmGrainParams) numPos() (luma, chroma int) {
	luma = 2 * g.ARCoeffLag * (g.ARCoeffLag + 1)
	chroma = luma
	if g.NumYPoints != 0 {
		chroma++
	}
	return luma, chroma
}

// increasing reports whether the values v are in strictly increasing
// order.
func increasing(v []uint8) bool {
	for i := 1; i < len(v); i++ {
		if v[i] <= v[i-1] {
			return false
		}
	}
	return true
}

// write writes film_grain_params() for g, as parse reads it.
func (g *FilmGrainParams) write(w *bitWriter, c *ColorConfig, frameType FrameType) {
	w.flag(g.ApplyGrain)
	if !g.ApplyGrain {
		return
	}
	w.f(16, uint32(g.GrainSeed))
	if frameType == InterFrame {
		w.flag(g.UpdateGrain)
	}
	if !g.UpdateGrain {
		w.f(3, uint32(g.RefIdx))
		return
	}
	w.f(4, uint32(g.NumYPoints))
	for i := range min(g.NumYPoints, maxYPoints) {
		w.f(8, uint32(g.PointYValue[i]))
		w.f(8, uint32(g.PointYScaling[i]))
	}
	if !c.MonoChrome {
		w.flag(g.ChromaScalingFromLuma)
	}
	if !c.MonoChrome && !g.ChromaScalingFromLuma && (!c.SubsamplingX || !c.SubsamplingY || g.NumYPoints != 0) {
		w.f(4, uint32(g.NumCbPoints))
		for i := range min(g.NumCbPoints, maxChromaPoints) {
			w.f(8, uint32(g.PointCbValue[i]))
			w.f(8, uint32(g.PointCbScaling[i]))
		}
		w.f(4, uint32(g.NumCrPoints))
		for i := range min(g.NumCrPoints, maxChromaPoints) {
			w.f(8, uint32(g.PointCrValue[i]))
			w.f(8, uint32(g.PointCrScaling[i]))
		}
	}
	w.f(2, uint32(g.ScalingShift-8))
	w.f(2, uint32(g.ARCoeffLag))
	numPosLuma, numPosChroma := g.numPos()
	if g.NumYPoints != 0 {
		for _, a := range g.ARCoeffsY[:min(numPosLuma, maxARCoeffsY)] {
			w.f(8, uint32(int32(a)+128))
		}
	}
	if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
		for _, a := range g.ARCoeffsCb[:min(numPosChroma, maxARCoeffsUV)] {
			w.f(8, uint32(int32(a)+128))
		}
	}
	if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
		for _, a := range g.ARCoeffsCr[:min(numPosChroma, maxARCoeffsUV)] {
			w.f(8, uint32(int32(a)+128))
		}
	}
	w.f(2, uint32(g.ARCoeffShift-6))
	w.f(2, uint32(g.GrainScaleShift))
	if g.NumCbPoints != 0 {
		w.f(8, uint32(g.CbMult))
		w.f(8, uint32(g.CbLumaMult))
		w.f(9, uint32(g.CbOffset))
	}
	if g.NumCrPoints != 0 {
		w.f(8, uint32(g.CrMult))
		w.f(8, uint32(g.CrLumaMult))
		w.f(9, uint32(g.CrOffset))
	}
	w.flag(g.OverlapFlag)
	w.flag(g.ClipToRestrictedRange)
}

// load is load_grain_params() as film_grain_params() invokes it for a
// frame that does not update the grain (Section 5.9.30): it sets every
// syntax element of g to those saved with the reference frame, saved,
// by save_grain_params() of the reference frame update process (Section
// 7.20), except grain_seed, which g keeps. g also keeps update_grain and
// film_grain_params_ref_idx as coded, which only say where the rest
// came from, so that the header records how it was coded. The parser
// calls it once it has checked that RefIdx is one of ref_frame_idx, as
// Section 6.8.20 requires.
func (g *FilmGrainParams) load(saved *FilmGrainParams) {
	seed, update, idx := g.GrainSeed, g.UpdateGrain, g.RefIdx
	*g = *saved
	g.GrainSeed, g.UpdateGrain, g.RefIdx = seed, update, idx
}

// output is the output process of Section 7.18 for the frame f, which
// wrapUp has filtered: the intermediate output preparation process of
// Section 7.18.2 takes its samples at UpscaledWidth × FrameHeight, and
// the film grain synthesis process adds film grain to a copy of them if
// the frame applies grain, so that CurrFrame, which the reference frame
// update process of Section 7.20 saves, stays free of it.
func (f *frameState) output() *ycbcr.Planes {
	p := f.planes(f.hdr.UpscaledWidth, f.hdr.FrameHeight)
	if f.seq.FilmGrainParamsPresent && f.hdr.FilmGrain.ApplyGrain {
		p = synthesizeGrain(&f.hdr.FilmGrain, &f.seq.ColorConfig, p)
	}
	return p
}

// Sizes of the grain templates of the generate grain process of Section
// 7.18.3.3: luma, and chroma without and with subsampling.
const (
	grainW, grainH       = 82, 73
	grainSubW, grainSubH = 44, 38
)

// grainSynthesis holds the state of the film grain synthesis process of
// Section 7.18.3 for one frame.
type grainSynthesis struct {
	g          *FilmGrainParams
	bitDepth   int
	subX, subY int
	numPlanes  int
	// random is RandomRegister.
	random             uint16
	grainMin, grainMax int32
	// grain holds LumaGrain, CbGrain and CrGrain, rows of grainW samples
	// whatever the width of the chroma templates.
	grain [3][grainH][grainW]int32
	// scaling is ScalingLut.
	scaling [3][256]int32
}

// synthesizeGrain is the film grain synthesis process of Section 7.18.3
// for the parameters g, which apply grain, of a frame of the colour
// configuration c: it returns the planes in with film grain added. The
// planes it returns are new, so that in, whose samples the decoding
// process keeps as a reference frame, stays free of grain.
func synthesizeGrain(g *FilmGrainParams, c *ColorConfig, in *ycbcr.Planes) *ycbcr.Planes {
	return newGrainSynthesis(g, c, in.BitDepth).addNoise(in, c.MatrixCoefficients == mcIdentity)
}

// newGrainSynthesis starts the film grain synthesis process of Section
// 7.18.3 for the parameters g of a frame of the colour configuration c
// and bitDepth: it sets RandomRegister, GrainCenter, GrainMin and
// GrainMax, and runs the generate grain process and the scaling lookup
// initialization process, leaving the add noise synthesis process.
func newGrainSynthesis(g *FilmGrainParams, c *ColorConfig, bitDepth int) *grainSynthesis {
	s := &grainSynthesis{g: g, bitDepth: bitDepth, numPlanes: c.NumPlanes()}
	if c.SubsamplingX {
		s.subX = 1
	}
	if c.SubsamplingY {
		s.subY = 1
	}
	center := int32(128) << (bitDepth - 8)
	s.grainMin, s.grainMax = -center, int32(256)<<(bitDepth-8)-1-center
	s.random = g.GrainSeed
	s.generateGrain()
	s.initScaling()
	return s
}

// getRandomNumber is the random number process of Section 7.18.3.2.
func (s *grainSynthesis) getRandomNumber(bits int) int {
	r := s.random
	bit := (r ^ r>>1 ^ r>>3 ^ r>>12) & 1
	r = r>>1 | bit<<15
	s.random = r
	return int(r>>(16-bits)) & (1<<bits - 1)
}

// grainRound2 is Round2 of Section 4.7, which a shift of 0 leaves as it
// is.
func grainRound2(x int32, n int) int32 {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

func clip3i32(lo, hi, x int32) int32 {
	return max(lo, min(hi, x))
}

// whiteNoise fills the h × w top left samples of a grain template with
// white noise, as the generate grain process does, or with zeros if
// draw is not set, which leaves RandomRegister as it is.
func (s *grainSynthesis) whiteNoise(grain *[grainH][grainW]int32, w, h int, draw bool) {
	shift := 12 - s.bitDepth + s.g.GrainScaleShift
	for y := range h {
		for x := range w {
			var g int32
			if draw {
				g = int32(gaussianSequence[s.getRandomNumber(11)])
			}
			grain[y][x] = grainRound2(g, shift)
		}
	}
}

// generateGrain is the generate grain process of Section 7.18.3.3, which
// makes LumaGrain and, with chroma, CbGrain and CrGrain.
func (s *grainSynthesis) generateGrain() {
	g := s.g
	lag := g.ARCoeffLag
	shift := g.ARCoeffShift
	luma := &s.grain[0]
	s.whiteNoise(luma, grainW, grainH, g.NumYPoints > 0)
	for y := 3; y < grainH; y++ {
		for x := 3; x < grainW-3; x++ {
			var sum int32
			pos := 0
		lumaTaps:
			for dy := -lag; dy <= 0; dy++ {
				for dx := -lag; dx <= lag; dx++ {
					if dy == 0 && dx == 0 {
						break lumaTaps
					}
					sum += luma[y+dy][x+dx] * int32(g.ARCoeffsY[pos])
					pos++
				}
			}
			luma[y][x] = clip3i32(s.grainMin, s.grainMax, luma[y][x]+grainRound2(sum, shift))
		}
	}
	if s.numPlanes == 1 {
		return
	}
	chromaW, chromaH := grainW, grainH
	if s.subX == 1 {
		chromaW = grainSubW
	}
	if s.subY == 1 {
		chromaH = grainSubH
	}
	cb, cr := &s.grain[1], &s.grain[2]
	s.random = g.GrainSeed ^ 0xb524
	s.whiteNoise(cb, chromaW, chromaH, g.NumCbPoints > 0 || g.ChromaScalingFromLuma)
	s.random = g.GrainSeed ^ 0x49d8
	s.whiteNoise(cr, chromaW, chromaH, g.NumCrPoints > 0 || g.ChromaScalingFromLuma)
	for y := 3; y < chromaH; y++ {
		for x := 3; x < chromaW-3; x++ {
			var s0, s1 int32
			pos := 0
		chromaTaps:
			for dy := -lag; dy <= 0; dy++ {
				for dx := -lag; dx <= lag; dx++ {
					c0, c1 := int32(g.ARCoeffsCb[pos]), int32(g.ARCoeffsCr[pos])
					if dy == 0 && dx == 0 {
						if g.NumYPoints > 0 {
							var l int32
							lumaX := (x-3)<<s.subX + 3
							lumaY := (y-3)<<s.subY + 3
							for i := 0; i <= s.subY; i++ {
								for j := 0; j <= s.subX; j++ {
									l += luma[lumaY+i][lumaX+j]
								}
							}
							l = grainRound2(l, s.subX+s.subY)
							s0 += l * c0
							s1 += l * c1
						}
						break chromaTaps
					}
					s0 += cb[y+dy][x+dx] * c0
					s1 += cr[y+dy][x+dx] * c1
					pos++
				}
			}
			cb[y][x] = clip3i32(s.grainMin, s.grainMax, cb[y][x]+grainRound2(s0, shift))
			cr[y][x] = clip3i32(s.grainMin, s.grainMax, cr[y][x]+grainRound2(s1, shift))
		}
	}
}

// points returns the points of the piecewise linear scaling function
// of plane, as get_x() and get_y() of Section 7.18.3.4 give them.
func (g *FilmGrainParams) points(plane int) (x, y []uint8) {
	switch {
	case plane == 0 || g.ChromaScalingFromLuma:
		return g.PointYValue[:g.NumYPoints], g.PointYScaling[:g.NumYPoints]
	case plane == 1:
		return g.PointCbValue[:g.NumCbPoints], g.PointCbScaling[:g.NumCbPoints]
	default:
		return g.PointCrValue[:g.NumCrPoints], g.PointCrScaling[:g.NumCrPoints]
	}
}

// initScaling is the scaling lookup initialization process of Section
// 7.18.3.4, which makes ScalingLut. parse has checked that the points
// are in increasing order, so that deltaX is never 0.
func (s *grainSynthesis) initScaling() {
	for plane := range s.numPlanes {
		lut := &s.scaling[plane]
		px, py := s.g.points(plane)
		n := len(px)
		if n == 0 {
			continue
		}
		for x := range int(px[0]) {
			lut[x] = int32(py[0])
		}
		for i := range n - 1 {
			deltaY := int32(py[i+1]) - int32(py[i])
			deltaX := int32(px[i+1]) - int32(px[i])
			delta := deltaY * ((65536 + deltaX>>1) / deltaX)
			for x := range deltaX {
				lut[int32(px[i])+x] = int32(py[i]) + (x*delta+32768)>>16
			}
		}
		for x := int(px[n-1]); x < 256; x++ {
			lut[x] = int32(py[n-1])
		}
	}
}

// scaleLUT is scale_lut() of Section 7.18.3.5.
func (s *grainSynthesis) scaleLUT(plane int, index int32) int32 {
	shift := s.bitDepth - 8
	x := index >> shift
	lut := &s.scaling[plane]
	if shift == 0 || x == 255 {
		return lut[x]
	}
	rem := index - x<<shift
	start, end := lut[x], lut[x+1]
	return start + grainRound2((end-start)*rem, shift)
}

// noiseStripe is the noise of one stripe of 32 luma samples for each
// plane, noiseStripe[ lumaNum ] of the add noise synthesis process: 34
// rows of each plane, or 17 of a subsampled one.
type noiseStripe [3][34][]int32

// addNoise is the add noise synthesis process of Section 7.18.3.5, which
// returns the planes in with the noise blended into them. It makes the
// noise of one stripe at a time, keeping the stripe before it for the
// overlap of their rows, as the note to the process allows, and blends
// each stripe's rows of noiseImage into the samples as it makes them.
// identity reports MC_IDENTITY, which clips chroma as luma.
func (s *grainSynthesis) addNoise(in *ycbcr.Planes, identity bool) *ycbcr.Planes {
	g := s.g
	w, h := in.Width, in.Height
	out := &ycbcr.Planes{
		Width: w, Height: h, BitDepth: in.BitDepth, Monochrome: in.Monochrome,
		SubsamplingX: in.SubsamplingX, SubsamplingY: in.SubsamplingY,
		Y: make([]uint16, w*h), YStride: w,
	}
	for y := range h {
		copy(out.Y[y*w:][:w], in.Y[y*in.YStride:][:w])
	}
	cw, ch := (w+s.subX)>>s.subX, (h+s.subY)>>s.subY
	if s.numPlanes > 1 {
		out.Cb, out.Cr, out.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
		for y := range ch {
			copy(out.Cb[y*cw:][:cw], in.Cb[y*in.CStride:][:cw])
			copy(out.Cr[y*cw:][:cw], in.Cr[y*in.CStride:][:cw])
		}
	}

	depth := s.bitDepth - 8
	minValue, maxLuma := int32(0), int32(256)<<depth-1
	maxChroma := maxLuma
	if g.ClipToRestrictedRange {
		minValue, maxLuma = 16<<depth, 235<<depth
		maxChroma = 240 << depth
		if identity {
			maxChroma = maxLuma
		}
	}
	pixMax := int32(1)<<s.bitDepth - 1

	// A stripe writes the 34 columns of its last block from the column
	// of that block, which may lie past the width.
	stripeW := ((w+1)/2+15)/16*32 + 34
	var stripes [2]noiseStripe
	for i := range stripes {
		for plane := range s.numPlanes {
			for row := range 34 >> s.planeSubY(plane) {
				stripes[i][plane][row] = make([]int32, stripeW)
			}
		}
	}
	numStripes := ((h+1)/2 + 15) / 16
	blended := make([]int32, w)
	for lumaNum := range numStripes {
		cur, prev := &stripes[lumaNum&1], &stripes[(lumaNum+1)&1]
		s.makeStripe(cur, lumaNum, w)
		for plane := range s.numPlanes {
			if !s.noisy(plane) {
				continue
			}
			subX, subY := s.planeSubX(plane), s.planeSubY(plane)
			rows := 32 >> subY
			planeW, planeH := (w+subX)>>subX, (h+subY)>>subY
			for i := range rows {
				y := lumaNum*rows + i
				if y >= planeH {
					break
				}
				noise := cur[plane][i]
				if lumaNum > 0 && g.OverlapFlag && (subY == 0 && i < 2 || subY == 1 && i < 1) {
					old := prev[plane][i+rows]
					for x := range planeW {
						var v int32
						switch {
						case subY == 1:
							v = old[x]*23 + noise[x]*22
						case i == 0:
							v = old[x]*27 + noise[x]*17
						default:
							v = old[x]*17 + noise[x]*27
						}
						blended[x] = clip3i32(s.grainMin, s.grainMax, grainRound2(v, 5))
					}
					noise = blended
				}
				if plane == 0 {
					s.blendLuma(out.Y[y*w:][:w], in.Y[y*in.YStride:][:w], noise, minValue, maxLuma)
					continue
				}
				dst, src := out.Cb, in.Cb
				if plane == 2 {
					dst, src = out.Cr, in.Cr
				}
				lumaRow := in.Y[(y<<subY)*in.YStride:][:w]
				s.blendChroma(plane, dst[y*cw:][:cw], src[y*in.CStride:][:cw], lumaRow, noise, minValue, maxChroma, pixMax)
			}
		}
	}
	return out
}

// noisy reports whether the add noise synthesis process changes the
// samples of plane: luma with num_y_points, and each chroma plane with
// points of its own or chroma_scaling_from_luma.
func (s *grainSynthesis) noisy(plane int) bool {
	g := s.g
	switch plane {
	case 0:
		return g.NumYPoints > 0
	case 1:
		return g.NumCbPoints > 0 || g.ChromaScalingFromLuma
	default:
		return g.NumCrPoints > 0 || g.ChromaScalingFromLuma
	}
}

// planeSubX and planeSubY are planeSubX and planeSubY of the add noise
// synthesis process, the subsampling of plane.
func (s *grainSynthesis) planeSubX(plane int) int {
	if plane > 0 {
		return s.subX
	}
	return 0
}

func (s *grainSynthesis) planeSubY(plane int) int {
	if plane > 0 {
		return s.subY
	}
	return 0
}

// makeStripe makes noiseStripe[ lumaNum ] in ns, for a frame w luma
// samples wide, as the first loop of the add noise synthesis process
// does: a block of 34 × 34 luma samples of grain at a random offset in
// the templates for every 32 luma samples across, blended with the
// block to its left over two columns, or one of subsampled chroma, if
// overlap_flag is set.
func (s *grainSynthesis) makeStripe(ns *noiseStripe, lumaNum, w int) {
	g := s.g
	s.random = g.GrainSeed
	s.random ^= uint16((lumaNum*37+178)&255) << 8
	s.random ^= uint16((lumaNum*173 + 105) & 255)
	for x := 0; x < (w+1)/2; x += 16 {
		rnd := s.getRandomNumber(8)
		offsetX, offsetY := rnd>>4, rnd&15
		for plane := range s.numPlanes {
			subX, subY := s.planeSubX(plane), s.planeSubY(plane)
			planeOffsetX, planeOffsetY := 9+offsetX*2, 9+offsetY*2
			if subX == 1 {
				planeOffsetX = 6 + offsetX
			}
			if subY == 1 {
				planeOffsetY = 6 + offsetY
			}
			grain := &s.grain[plane]
			for i := range 34 >> subY {
				row := ns[plane][i]
				src := grain[planeOffsetY+i][planeOffsetX:]
				if subX == 0 {
					base := x * 2
					for j := range 34 {
						v := src[j]
						if j < 2 && g.OverlapFlag && x > 0 {
							old := row[base+j]
							if j == 0 {
								v = old*27 + v*17
							} else {
								v = old*17 + v*27
							}
							v = clip3i32(s.grainMin, s.grainMax, grainRound2(v, 5))
						}
						row[base+j] = v
					}
				} else {
					for j := range 17 {
						v := src[j]
						if j == 0 && g.OverlapFlag && x > 0 {
							v = clip3i32(s.grainMin, s.grainMax, grainRound2(row[x]*23+v*22, 5))
						}
						row[x+j] = v
					}
				}
			}
		}
	}
}

// blendLuma blends a row of luma noise into the row src, writing dst,
// as the last loop of the add noise synthesis process does.
func (s *grainSynthesis) blendLuma(dst, src []uint16, noise []int32, minValue, maxLuma int32) {
	for x, v := range src {
		orig := int32(v)
		n := grainRound2(s.scaleLUT(0, orig)*noise[x], s.g.ScalingShift)
		dst[x] = uint16(clip3i32(minValue, maxLuma, orig+n))
	}
}

// blendChroma blends a row of the noise of chroma plane 1 or 2 into the
// row src, writing dst, as the loop over chroma of the add noise
// synthesis process does; luma is the row of luma samples at the same
// place before any noise is added.
func (s *grainSynthesis) blendChroma(plane int, dst, src, luma []uint16, noise []int32, minValue, maxChroma, pixMax int32) {
	g := s.g
	mult, lumaMult, offset := int32(g.CbMult), int32(g.CbLumaMult), int32(g.CbOffset)
	if plane == 2 {
		mult, lumaMult, offset = int32(g.CrMult), int32(g.CrLumaMult), int32(g.CrOffset)
	}
	w := len(luma)
	depth := s.bitDepth - 8
	for x, v := range src {
		lumaX := x << s.subX
		averageLuma := int32(luma[lumaX])
		if s.subX == 1 {
			averageLuma = grainRound2(averageLuma+int32(luma[min(lumaX+1, w-1)]), 1)
		}
		orig := int32(v)
		merged := averageLuma
		if !g.ChromaScalingFromLuma {
			combined := averageLuma*(lumaMult-128) + orig*(mult-128)
			merged = clip3i32(0, pixMax, combined>>6+(offset-256)<<depth)
		}
		n := grainRound2(s.scaleLUT(plane, merged)*noise[x], g.ScalingShift)
		dst[x] = uint16(clip3i32(minValue, maxChroma, orig+n))
	}
}
