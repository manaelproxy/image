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
	"math"
	"math/bits"
)

// splines is the draw cache of the splines of a frame (Sneyers et al.
// 2025, Section 7.1.1; Splines in libjxl's lib/jxl/splines.h). The
// curves are drawn onto the three colour channels, before the channels
// are upsampled, where the render pipeline draws them
// (PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc).
type splines struct {
	adjust int32
	quant  []quantizedSpline
	start  []splinePoint

	seg   []splineSeg
	rowAt []int
	which []int
}

// A quantizedSpline is one curve as LfGlobal codes it: the double
// deltas of its control points after the starting point, and the
// quantised DCT-32 coefficients of its colour, X, Y and B, and of its
// thickness (QuantizedSpline::Decode in libjxl's lib/jxl/splines.cc).
type quantizedSpline struct {
	deltas [][2]int32
	color  [3][32]int32
	sigma  [32]int32
}

// A splinePoint is a point in pixels of the frame, at the size at which
// the colour channels are coded.
type splinePoint struct{ x, y float32 }

// A splineSeg is one disk of a curve (SplineSegment in libjxl's
// lib/jxl/splines.h): its centre, the colour it adds, the reciprocal of
// its thickness and a quarter of that thickness times the sample's
// weight along the curve, and the rows it covers, y0 inclusive and y1
// exclusive.
type splineSeg struct {
	cx, cy   float32
	color    [3]float32
	invSigma float32
	scale    float32
	maxDist  float32
	y0, y1   int
}

// The contexts of the stream of splines (SplineEntropyContexts in
// libjxl's lib/jxl/splines.h).
const (
	splineQuantContext = iota
	splineStartContext
	splineCountContext
	splinePointsContext
	splineDeltaContext
	splineDCTContext
	numSplineContexts
)

const (
	// splinePosLimit bounds a coordinate and a running delta, on either
	// side (ValidateSplinePointPos in lib/jxl/splines.cc).
	splinePosLimit = int64(1) << 23
	// splineDeltaLimit bounds one double delta (QuantizedSpline::Decode
	// in lib/jxl/splines.cc).
	splineDeltaLimit = int64(1) << 30
	// maxSplineControlPoints is the most control points a frame may
	// hold, and at most half its pixels besides (kMaxNumControlPoints
	// in lib/jxl/splines.cc). The starting point of each curve counts.
	maxSplineControlPoints = 1 << 20
	// splineSamples is the number of points drawn between two control
	// points, and splineSpacing the step along that polyline, in pixels
	// (kNumPoints and kDesiredRenderingDistance in lib/jxl/splines.cc).
	splineSamples = 16
	splineSpacing = float32(1)
	// splineDistanceExp is the exponent of the cutoff of a drawn disk.
	// DrawSegment uses 5 when libjxl is built with JXL_HIGH_PRECISION
	// and 3 otherwise; the pinned djxl is the release build.
	splineDistanceExp = 3
)

const (
	splineSqrt2    = float32(1.41421356237)
	splineSqrtHalf = float32(0.70710678118)
)

// splineWeight is the weight of a quantised coefficient of X, Y, B and
// the thickness (kChannelWeight in lib/jxl/splines.cc).
var splineWeight = [4]float32{0.0042, 0.075, 0.07, 0.3333}

// splineDCTStep is kPi/32 times the index of a DCT coefficient, as the
// multipliers of ContinuousIDCT in lib/jxl/splines.cc are stored.
var splineDCTStep [32]float32

func init() {
	for i := range splineDCTStep {
		splineDCTStep[i] = float32(math.Pi / 32 * float64(i))
	}
}

func splinePosOK(v int64) bool { return v > -splinePosLimit && v < splinePosLimit }

// splineHardLimit is the most pixels the estimate of the curves of a
// frame may cover (QuantizedSpline::Dequantize in lib/jxl/splines.cc).
func splineHardLimit(pixels uint64) uint64 {
	const add = uint64(1) << 32
	const cap = uint64(1) << 42
	if pixels > (cap-add)/1024 {
		return cap
	}
	if v := 1024*pixels + add; v < cap {
		return v
	}
	return cap
}

// splineWarnLimit is the estimate past which libjxl's release decoder
// warns and still draws (Splines::InitializeDrawCache in
// lib/jxl/splines.cc). An estimate past it is rejected before the disks
// are stored: the hard limit above counts a fixed 2^32 pixels, so a
// small frame would otherwise ask for a draw cache of that size.
func splineWarnLimit(pixels uint64) uint64 {
	const add = uint64(1) << 25
	const cap = uint64(1) << 30
	if pixels > (cap-add)/8 {
		return cap
	}
	return 8*pixels + add
}

// readSplines reads the splines of a frame, which LfGlobal codes after
// the patch dictionary (Sneyers et al. 2025, Sections 7.1.1 and 8.2;
// Splines::Decode in libjxl's lib/jxl/splines.cc), for a frame of
// width × height pixels at the size at which it is coded. The number of
// curves and of control points is bounded by that size before anything
// is kept of them. It returns the error it records.
func readSplines(r *bitReader, width, height uint32) (*splines, error) {
	code := readEntropyCode(r, numSplineContexts, false)
	if code == nil {
		return nil, r.err
	}
	sd := newSymbolDecoder(r, code, 0)
	coded := uint64(sd.readUint(r, splineCountContext))
	if r.err != nil {
		return nil, r.err
	}
	maxPoints := min(uint64(maxSplineControlPoints), uint64(width)*uint64(height)/2)
	if coded > maxPoints || coded+1 > maxPoints {
		r.invalid("too many splines: %d", coded)
		return nil, r.err
	}
	n := int(coded + 1)

	s := &splines{quant: make([]quantizedSpline, n), start: make([]splinePoint, n)}
	var lastX, lastY int64
	for i := range n {
		dx := sd.readUint(r, splineStartContext)
		dy := sd.readUint(r, splineStartContext)
		if r.err != nil {
			return nil, r.err
		}
		var x, y int64
		if i == 0 {
			x, y = int64(dx), int64(dy)
		} else {
			x = int64(unpackSigned(dx)) + lastX
			y = int64(unpackSigned(dy)) + lastY
		}
		if !splinePosOK(x) || !splinePosOK(y) {
			r.invalid("spline coordinates out of bounds")
			return nil, r.err
		}
		s.start[i] = splinePoint{float32(x), float32(y)}
		lastX, lastY = x, y
	}

	s.adjust = unpackSigned(sd.readUint(r, splineQuantContext))
	if r.err != nil {
		return nil, r.err
	}
	total := uint64(n)
	for i := range s.quant {
		k := uint64(sd.readUint(r, splinePointsContext))
		if r.err != nil {
			return nil, r.err
		}
		if k > maxPoints || total > maxPoints-k {
			r.invalid("too many control points: %d", k)
			return nil, r.err
		}
		total += k
		q := &s.quant[i]
		if err := readSpline(r, sd, q, k); err != nil {
			return nil, err
		}
	}
	sd.checkFinalState(r)
	if r.err != nil {
		return nil, r.err
	}
	return s, nil
}

// readSpline reads one curve into q, which has k control points after
// its starting point.
func readSpline(r *bitReader, sd *symbolDecoder, q *quantizedSpline, k uint64) error {
	q.deltas = make([][2]int32, k)
	for j := range q.deltas {
		dx := unpackSigned(sd.readUint(r, splineDeltaContext))
		dy := unpackSigned(sd.readUint(r, splineDeltaContext))
		if r.err != nil {
			return r.err
		}
		if int64(dx) >= splineDeltaLimit || int64(dx) <= -splineDeltaLimit || int64(dy) >= splineDeltaLimit || int64(dy) <= -splineDeltaLimit {
			r.invalid("spline delta-delta out of bounds")
			return r.err
		}
		q.deltas[j] = [2]int32{dx, dy}
	}
	for c := range q.color {
		for i := range q.color[c] {
			v, err := readSplineDCT(r, sd)
			if err != nil {
				return err
			}
			q.color[c][i] = v
		}
	}
	for i := range q.sigma {
		v, err := readSplineDCT(r, sd)
		if err != nil {
			return err
		}
		q.sigma[i] = v
	}
	return nil
}

// readSplineDCT reads one quantised coefficient. The most negative
// int32 is rejected, as QuantizedSpline::Decode rejects it.
func readSplineDCT(r *bitReader, sd *symbolDecoder) (int32, error) {
	v := unpackSigned(sd.readUint(r, splineDCTContext))
	if r.err != nil {
		return 0, r.err
	}
	if v == math.MinInt32 {
		r.invalid("weird number in spline DCT")
		return 0, r.err
	}
	return v, nil
}

// prepare builds the draw cache of s for a frame of upW × upH pixels
// after upsampling. yToX and yToB are the ratios of X and of B to Y of
// the frame (ColorCorrelation::YtoXRatio(0) and YtoBRatio(0) in libjxl's
// lib/jxl/chroma_from_luma.h): 0 and 1 unless the frame is VarDCT.
//
// An estimate past splineHardLimit is malformed, as libjxl's decoder
// rejects it. One past splineWarnLimit, which that decoder only warns
// about, is unsupported, and so is a draw that would store more sample
// points or row spans than that, before the cache is allocated.
func (s *splines) prepare(upW, upH uint32, yToX, yToB float32) error {
	if uint64(upH) > uint64(math.MaxInt)-1 || uint64(upW) > uint64(math.MaxInt) {
		return UnsupportedError("frame of more samples than an int counts")
	}
	pixels := uint64(upW) * uint64(upH)
	hard, warn := splineHardLimit(pixels), splineWarnLimit(pixels)
	var reached uint64
	curves := make([]dequantizedSpline, len(s.quant))
	for i := range s.quant {
		d, area, err := s.quant[i].dequantize(s.start[i], s.adjust, yToX, yToB, hard)
		if err != nil {
			return err
		}
		if reached > hard-area && area > 0 || area > hard {
			return FormatError("spline area exceeds the limit for the frame")
		}
		reached += area
		for j := 1; j < len(d.points); j++ {
			if d.points[j] == d.points[j-1] {
				return FormatError("identical successive control points in a spline")
			}
		}
		curves[i] = d
	}
	s.quant, s.start = nil, nil
	if reached > warn {
		return UnsupportedError("splines whose estimated area exceeds the point at which libjxl's decoder warns")
	}
	if err := s.trace(curves, int(upH), warn); err != nil {
		return err
	}
	return s.index(int(upH), warn)
}

// A dequantizedSpline is one curve in the units it is drawn in
// (Spline in libjxl's lib/jxl/splines.h).
type dequantizedSpline struct {
	points []splinePoint
	color  [3][32]float32
	sigma  [32]float32
}

// dequantize reconstructs q and returns the estimate of the area it
// draws, which Dequantize adds to the running total. An estimate that
// does not fit in hard, or a coordinate outside splinePosLimit, is
// malformed.
func (q *quantizedSpline) dequantize(start splinePoint, adjust int32, yToX, yToB float32, hard uint64) (dequantizedSpline, uint64, error) {
	var d dequantizedSpline
	px := int64(math.Round(float64(start.x)))
	py := int64(math.Round(float64(start.y)))
	if !splinePosOK(px) || !splinePosOK(py) {
		return d, 0, FormatError("spline coordinates out of bounds")
	}
	d.points = make([]splinePoint, 1, len(q.deltas)+1)
	d.points[0] = splinePoint{float32(px), float32(py)}
	var manhattan uint64
	var runX, runY int64
	for _, delta := range q.deltas {
		runX += int64(delta[0])
		runY += int64(delta[1])
		if !splinePosOK(runX) || !splinePosOK(runY) {
			return d, 0, FormatError("spline coordinates out of bounds")
		}
		step := uint64(abs64(runX) + abs64(runY))
		if manhattan > hard || step > hard-manhattan {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		manhattan += step
		px += runX
		py += runY
		if !splinePosOK(px) || !splinePosOK(py) {
			return d, 0, FormatError("spline coordinates out of bounds")
		}
		d.points = append(d.points, splinePoint{float32(px), float32(py)})
	}

	inv := invAdjustedQuant(adjust)
	if !finite32(inv) {
		return d, 0, FormatError("spline quantisation adjustment is not finite")
	}
	for c := range d.color {
		for i := range d.color[c] {
			scale := float32(1)
			if i == 0 {
				scale = splineSqrtHalf
			}
			v := float32(q.color[c][i]) * scale
			v *= splineWeight[c]
			d.color[c][i] = v * inv
		}
	}
	for i := range d.color[0] {
		d.color[0][i] += yToX * d.color[1][i]
		d.color[2][i] += yToB * d.color[1][i]
	}

	var color [3]uint64
	for c := range color {
		for i := range q.color[c] {
			add, ok := ceilToUint(inv * float32(splineAbsInt(q.color[c][i])))
			if !ok || color[c] > math.MaxUint64-add {
				return d, 0, FormatError("spline area exceeds the limit for the frame")
			}
			color[c] += add
		}
	}
	for _, extra := range []struct {
		ratio float32
		dst   int
	}{{yToX, 0}, {yToB, 2}} {
		factor, ok := ceilToUint(abs32(extra.ratio))
		if !ok {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		add, ok := mulUint(factor, color[1])
		if !ok || color[extra.dst] > math.MaxUint64-add {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		color[extra.dst] += add
	}
	maxColor := max(color[0], color[1], color[2])
	if maxColor == math.MaxUint64 {
		return d, 0, FormatError("spline area exceeds the limit for the frame")
	}
	logColor := uint64(1)
	if c := ceilLog2Nonzero(maxColor + 1); c > 1 {
		logColor = c
	}

	span := manhattan
	if span < 1 {
		span = 1
	}
	inner := (float32(hard) / float32(logColor)) / float32(span)
	if !(inner >= 0) || math.IsInf(float64(inner), 0) {
		return d, 0, FormatError("spline area exceeds the limit for the frame")
	}
	weightLimit := float32(math.Ceil(math.Sqrt(float64(inner))))

	var widthEst uint64
	for i := range d.sigma {
		scale := float32(1)
		if i == 0 {
			scale = splineSqrtHalf
		}
		v := float32(q.sigma[i]) * scale
		v *= splineWeight[3]
		d.sigma[i] = v * inv
		weight, ok := ceilToUint(inv * float32(splineAbsInt(q.sigma[i])))
		if !ok {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		w := float32(weight)
		if w < 1 {
			w = 1
		}
		if !math.IsInf(float64(weightLimit), 1) && w > weightLimit {
			w = weightLimit
		}
		if !(w >= 0) || math.IsInf(float64(w), 0) || w >= 0x1p64 {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		wu := uint64(w)
		sq, ok := mulUint(wu, wu)
		if !ok {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		term, ok := mulUint(sq, logColor)
		if !ok || widthEst > math.MaxUint64-term {
			return d, 0, FormatError("spline area exceeds the limit for the frame")
		}
		widthEst += term
	}
	area, ok := mulUint(widthEst, manhattan)
	if !ok || area > hard {
		return d, 0, FormatError("spline area exceeds the limit for the frame")
	}
	return d, area, nil
}

func splineAbsInt(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// mulUint returns a·b and whether it fits in a uint64.
func mulUint(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	return lo, hi == 0
}

func finite32(v float32) bool { return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) }

// ceilToUint returns the ceiling of v, which must be finite and not
// negative, as an integer that fits in a uint64.
func ceilToUint(v float32) (uint64, bool) {
	if !(v >= 0) || math.IsInf(float64(v), 0) {
		return 0, false
	}
	c := math.Ceil(float64(v))
	if c >= 0x1p64 {
		return 0, false
	}
	return uint64(c), true
}

// ceilLog2Nonzero is the ceiling of the base-2 logarithm of v, which is
// not zero (CeilLog2Nonzero in libjxl's lib/jxl/base/bits.h).
func ceilLog2Nonzero(v uint64) uint64 { return uint64(bits.Len64(v - 1)) }

// invAdjustedQuant is the reciprocal of the quantisation scale of
// adjustment (InvAdjustedQuant in lib/jxl/splines.cc).
func invAdjustedQuant(adjustment int32) float32 {
	if adjustment >= 0 {
		return 1 / (1 + 0.125*float32(adjustment))
	}
	return 1 - 0.125*float32(adjustment)
}

// trace walks each curve and stores the disks that meet the frame.
// More sample points than warn are unsupported.
func (s *splines) trace(curves []dequantizedSpline, height int, warn uint64) error {
	if warn > uint64(math.MaxInt) {
		warn = uint64(math.MaxInt)
	}
	for i := range curves {
		points, err := catmullRom(curves[i].points)
		if err != nil {
			return err
		}
		drawn, err := spaceSpline(points, int(warn))
		if err != nil {
			return err
		}
		if len(drawn) < 2 {
			continue
		}
		arc := float32(len(drawn)-2)*splineSpacing + drawn[len(drawn)-1].spacing
		if !(arc > 0) {
			continue
		}
		invArc := 1 / arc
		for k, pt := range drawn {
			progress := (float32(k) * splineSpacing) * invArc
			if progress > 1 {
				progress = 1
			}
			var color [3]float32
			for c := range color {
				color[c] = continuousIDCT(&curves[i].color[c], 31*progress)
			}
			sigma := continuousIDCT(&curves[i].sigma, 31*progress)
			if err := s.addSegment(pt.p, pt.spacing, color, sigma, height); err != nil {
				return err
			}
			if uint64(len(s.seg)) > warn {
				return UnsupportedError("splines whose estimated area exceeds the point at which libjxl's decoder warns")
			}
		}
	}
	return nil
}

// A spacedPoint is a sample of a curve and the distance from the sample
// before it.
type spacedPoint struct {
	p       splinePoint
	spacing float32
}

// catmullRom samples the centripetal Catmull–Rom spline through points,
// with a phantom point beyond each end (DrawCentripetalCatmullRomSpline
// in lib/jxl/splines.cc). One point is returned as it is. A zero
// spacing between the points of a segment, which successive control
// points that differ do not produce, is malformed.
func catmullRom(points []splinePoint) ([]splinePoint, error) {
	if len(points) <= 1 {
		return append([]splinePoint(nil), points...), nil
	}
	ext := make([]splinePoint, 0, len(points)+2)
	dx, dy := points[0].x-points[1].x, points[0].y-points[1].y
	ext = append(ext, splinePoint{points[0].x + dx, points[0].y + dy})
	ext = append(ext, points...)
	n := len(ext)
	dx, dy = ext[n-1].x-ext[n-2].x, ext[n-1].y-ext[n-2].y
	ext = append(ext, splinePoint{ext[n-1].x + dx, ext[n-1].y + dy})

	out := make([]splinePoint, 0, (len(points)-1)*splineSamples+1)
	for start := 0; start+3 < len(ext); start++ {
		p := ext[start : start+4]
		out = append(out, p[1])
		var d, t [4]float32
		for k := range 3 {
			d[k] = float32(math.Sqrt(float64(hypotf(p[k+1].x-p[k].x, p[k+1].y-p[k].y))))
			if !(d[k] > 0) {
				return nil, FormatError("spline control points leave the curve undefined")
			}
			t[k+1] = t[k] + d[k]
		}
		for i := 1; i < splineSamples; i++ {
			tt := d[0] + (float32(i)/splineSamples)*d[1]
			var a [3]splinePoint
			for k := range 3 {
				a[k] = splineLerp(p[k], p[k+1], (tt-t[k])/d[k])
			}
			var b [2]splinePoint
			for k := range 2 {
				b[k] = splineLerp(a[k], a[k+1], (tt-t[k])/(d[k]+d[k+1]))
			}
			out = append(out, splineLerp(b[0], b[1], (tt-t[1])/d[1]))
		}
	}
	out = append(out, ext[len(ext)-2])
	return out, nil
}

func hypotf(x, y float32) float32 { return float32(math.Hypot(float64(x), float64(y))) }

func splineLerp(p, q splinePoint, u float32) splinePoint {
	return splinePoint{p.x + u*(q.x-p.x), p.y + u*(q.y-p.y)}
}

// spaceSpline walks points a pixel at a time and returns each sample
// with the distance from the one before it (ForEachEquallySpacedPoint
// in lib/jxl/splines.cc). More than limit samples are unsupported.
func spaceSpline(points []splinePoint, limit int) ([]spacedPoint, error) {
	if len(points) == 0 {
		return nil, nil
	}
	out := make([]spacedPoint, 0, min(len(points), limit))
	add := func(p splinePoint, spacing float32) error {
		if len(out) >= limit {
			return UnsupportedError("splines whose estimated area exceeds the point at which libjxl's decoder warns")
		}
		out = append(out, spacedPoint{p, spacing})
		return nil
	}
	cur := points[0]
	if err := add(cur, splineSpacing); err != nil {
		return nil, err
	}
	next := 0
	for next < len(points) {
		prev := cur
		var from float32
		for {
			if next == len(points) {
				if err := add(prev, from); err != nil {
					return nil, err
				}
				return out, nil
			}
			nx := points[next]
			dx, dy := nx.x-prev.x, nx.y-prev.y
			dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
			if !finite32(dist) {
				return nil, FormatError("spline point is not finite")
			}
			if from+dist >= splineSpacing && dist > 0 {
				u := (splineSpacing - from) / dist
				cur = splinePoint{prev.x + u*dx, prev.y + u*dy}
				if err := add(cur, splineSpacing); err != nil {
					return nil, err
				}
				break
			}
			from += dist
			prev = nx
			next++
		}
	}
	return out, nil
}

// addSegment stores the disk that DrawSegment would draw for the sample
// at center, of weight along the curve, when it meets a frame of the
// given height. A sample that draws nothing is skipped.
func (s *splines) addSegment(center splinePoint, weight float32, color [3]float32, sigma float32, height int) error {
	if !(sigma != 0 && finite32(sigma) && finite32(1/sigma) && finite32(weight) && finite32(center.x) && finite32(center.y)) {
		return nil
	}
	maxColor := float32(0.01)
	for c := range color {
		if a := abs32(color[c] * weight); a > maxColor {
			maxColor = a
		}
	}
	logTerm := float32(math.Log(float64(float32(0.1))))*splineDistanceExp - float32(math.Log(float64(maxColor)))
	arg := ((-2 * sigma) * sigma) * logTerm
	if !(arg >= 0) || !finite32(arg) {
		return nil
	}
	maxDist := float32(math.Sqrt(float64(arg)))
	if !finite32(maxDist) {
		return nil
	}
	y0 := llround32(center.y - maxDist)
	if y0 < 0 {
		y0 = 0
	}
	y1 := llround32(center.y+maxDist) + 1
	if y1 > height {
		y1 = height
	}
	if y1 <= y0 {
		return nil
	}
	s.seg = append(s.seg, splineSeg{
		cx: center.x, cy: center.y,
		color:    color,
		invSigma: 1 / sigma,
		scale:    (0.25 * sigma) * weight,
		maxDist:  maxDist,
		y0:       y0, y1: y1,
	})
	return nil
}

func llround32(v float32) int {
	r := math.Round(float64(v))
	if math.IsNaN(r) || r < math.MinInt32 {
		return math.MinInt32
	}
	if r > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(r)
}

// index builds the list of disks that meet each row. More row spans
// than warn are unsupported.
func (s *splines) index(height int, warn uint64) error {
	if len(s.seg) == 0 {
		return nil
	}
	diff := make([]int, height+1)
	for i := range s.seg {
		g := &s.seg[i]
		if g.y0 < 0 || g.y1 > height || g.y1 < g.y0 {
			return FormatError("spline rows outside the frame")
		}
		diff[g.y0]++
		diff[g.y1]--
	}
	s.rowAt = make([]int, height+1)
	total, cov := 0, 0
	for y := range height {
		cov += diff[y]
		if cov < 0 || total > math.MaxInt-cov {
			return UnsupportedError("splines whose estimated area exceeds the point at which libjxl's decoder warns")
		}
		s.rowAt[y] = total
		total += cov
		if uint64(total) > warn {
			return UnsupportedError("splines whose estimated area exceeds the point at which libjxl's decoder warns")
		}
	}
	s.rowAt[height] = total
	s.which = make([]int, total)
	cursor := append([]int(nil), s.rowAt[:height]...)
	for i := range s.seg {
		g := &s.seg[i]
		for y := g.y0; y < g.y1; y++ {
			s.which[cursor[y]] = i
			cursor[y]++
		}
	}
	return nil
}

// draw adds the curves to the colour channels, which are the size at
// which they are coded (Splines::AddTo in lib/jxl/splines.cc).
func (s *splines) draw(color *[3]Plane) {
	if s == nil || len(s.seg) == 0 || len(s.rowAt) < 2 {
		return
	}
	w, h := color[0].Width, color[0].Height
	for c := range color {
		if color[c].Width != w || color[c].Height != h || len(color[c].Pix) != w*h {
			return
		}
	}
	if h > len(s.rowAt)-1 {
		h = len(s.rowAt) - 1
	}
	for y := range h {
		a, b := s.rowAt[y], s.rowAt[y+1]
		if a == b {
			continue
		}
		var rows [3][]float32
		for c := range rows {
			rows[c] = color[c].Pix[y*w : (y+1)*w]
		}
		for _, id := range s.which[a:b] {
			paintSpline(rows[:], y, w, &s.seg[id])
		}
	}
}

// paintSpline adds one disk to the rows of one row of the frame
// (DrawSegment in lib/jxl/splines.cc). The horizontal span is the pixels
// whose centre is within the disk's cutoff, clipped to the row.
func paintSpline(rows [][]float32, y, width int, g *splineSeg) {
	x0 := llround32(g.cx - g.maxDist)
	x1 := llround32(g.cx + g.maxDist)
	if x1 < 0 || x0 >= width {
		return
	}
	if x0 < 0 {
		x0 = 0
	}
	if x1 >= width {
		x1 = width - 1
	}
	dy := float32(y) - g.cy
	dy2 := dy * dy
	const half = float32(0.5)
	const shoulder = float32(0.353553391)
	for x := x0; x <= x1; x++ {
		dx := float32(x) - g.cx
		dist := float32(math.Sqrt(float64(fma32(dx, dx, dy2))))
		e0 := fastErf((fma32(dist, half, shoulder)) * g.invSigma)
		e1 := fastErf((fma32(dist, half, -shoulder)) * g.invSigma)
		factor := e0 - e1
		intensity := g.scale * (factor * factor)
		for c := range 3 {
			rows[c][x] = fma32(g.color[c], intensity, rows[c][x])
		}
	}
}

// fastCos is the cosine of x in the approximation DrawSegment uses
// (FastCosf in libjxl's lib/jxl/base/fast_math-inl.h).
func fastCos(x float32) float32 {
	const (
		pi2    = float32(math.Pi * 2)
		pi2Inv = float32(0.5 / math.Pi)
		pi     = float32(math.Pi)
		halfPi = float32(math.Pi / 2)
	)
	n := float32(math.Floor(float64(x * pi2Inv)))
	xmod := x - n*pi2
	xPi := xmod
	if alt := pi2 - xmod; alt < xPi {
		xPi = alt
	}
	above := xPi >= halfPi
	xh := xPi
	if above {
		xh = pi - xPi
	}
	xs := xh * 0.25
	x2 := xs * xs
	x4 := x2 * x2
	prescale := fma32(x4, 0.06960438, fma32(x2, -0.84087373, 1.68179268))
	scale := fma32(prescale, prescale, -1.414213562)
	scale = fma32(scale, scale, -1)
	if above {
		return math.Float32frombits(math.Float32bits(scale) ^ 0x80000000)
	}
	return scale
}

// fastErf is the error function of x in the approximation DrawSegment
// uses (FastErff in libjxl's lib/jxl/base/fast_math-inl.h).
func fastErf(x float32) float32 {
	absx := x
	if absx < 0 {
		absx = -absx
	}
	d := fma32(absx, 7.77394369e-02, 2.05260015e-04)
	d = fma32(d, absx, 2.32120216e-01)
	d = fma32(d, absx, 2.77820801e-01)
	d = fma32(d, absx, 1)
	d *= d
	inv := 1 / d
	result := fma32(-inv, inv, 1)
	if x <= 0 {
		return math.Float32frombits(math.Float32bits(result) ^ 0x80000000)
	}
	return result
}

// continuousIDCT evaluates the cosine interpolation of dct at t
// (ContinuousIDCT in lib/jxl/splines.cc). The sum is that of the
// eight-wide partial sums of the release build, which targets AVX2.
func continuousIDCT(dct *[32]float32, t float32) float32 {
	half := t + 0.5
	var lane [8]float32
	for base := 0; base < 32; base += 8 {
		for k := range lane {
			local := dct[base+k] * fastCos(splineDCTStep[base+k]*half)
			lane[k] = fma32(splineSqrt2, local, lane[k])
		}
	}
	s0 := lane[0] + lane[4]
	s1 := lane[1] + lane[5]
	s2 := lane[2] + lane[6]
	s3 := lane[3] + lane[7]
	return (s0 + s2) + (s1 + s3)
}
