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

// Squeeze (Sneyers et al. 2025, Section 5.1.3) halves channels, a step
// at a time, into a channel of averages, which keeps the first half of
// the samples rounded up, and one of residuals. Undoing a step takes the
// average and the residual of each pair of samples, adds to the residual
// a tendency term estimated from the sample before the pair and the
// averages of this and the next pair, and gives the first sample as the
// average plus half that difference and the second as the first minus
// it. The steps and their arithmetic are those of MetaSqueeze,
// DefaultSqueezeParameters, InvHSqueeze and InvVSqueeze in libjxl's
// lib/jxl/modular/transform/squeeze.cc.
//
// This decoder only undoes squeezes. Cloudinary's US 11,064,219 B2
// claims a method of encoding that both applies and undoes them, as
// PATENTS.md records.

// maxFirstPreviewSize is the size to which the default steps squeeze the
// channels (kMaxFirstPreviewSize).
const maxFirstPreviewSize = 8

// defaultSqueezes returns the steps of a Squeeze without parameters: if
// the second and third channels after the meta-channels have the size
// of the first, they are halved horizontally and then vertically with
// their residuals after every channel; then all the channels are halved,
// with their residuals in place, vertically first on an image that is
// not wider than tall, and in turn horizontally and vertically, until
// the first is at most 8 × 8.
func (m *modularImage) defaultSqueezes() []squeezeParams {
	n := len(m.chans) - m.nbMeta
	w, h := m.chans[m.nbMeta].Width, m.chans[m.nbMeta].Height
	var ps []squeezeParams
	if n > 2 && m.chans[m.nbMeta+1].Width == w && m.chans[m.nbMeta+1].Height == h {
		p := squeezeParams{horizontal: true, beginC: uint32(m.nbMeta + 1), numC: 2}
		ps = append(ps, p)
		p.horizontal = false
		ps = append(ps, p)
	}
	p := squeezeParams{inPlace: true, beginC: uint32(m.nbMeta), numC: uint32(n)}
	if w <= h && h > maxFirstPreviewSize {
		ps = append(ps, p)
		h = (h + 1) / 2
	}
	for w > maxFirstPreviewSize || h > maxFirstPreviewSize {
		if w > maxFirstPreviewSize {
			p.horizontal = true
			ps = append(ps, p)
			w = (w + 1) / 2
		}
		if h > maxFirstPreviewSize {
			p.horizontal = false
			ps = append(ps, p)
			h = (h + 1) / 2
		}
	}
	return ps
}

// squeezeRange returns the channels of step p, and records a FormatError
// if they are not channels of m (CheckMetaSqueezeParams).
func (m *modularImage) squeezeRange(r *bitReader, p squeezeParams) (begin, end int, ok bool) {
	b, e := uint64(p.beginC), uint64(p.beginC)+uint64(p.numC)-1
	if e >= uint64(len(m.chans)) {
		r.invalid("squeeze of channels %d to %d of %d", b, e, len(m.chans))
		return 0, 0, false
	}
	return int(b), int(e), true
}

// metaSqueeze halves the channels of each step of t, and inserts their
// residuals, each the size of the half that its channel lost
// (MetaSqueeze). A Squeeze without steps takes the default ones, which
// it keeps for invSqueeze. A step of meta-channels must keep its
// residuals in place, among the meta-channels; a channel that is empty,
// or shifted by more than 30, cannot be squeezed.
func (m *modularImage) metaSqueeze(r *bitReader, t *transform) bool {
	if len(t.squeezes) == 0 {
		if m.nbMeta >= len(m.chans) {
			r.invalid("squeeze of meta-channels alone")
			return false
		}
		t.squeezes = m.defaultSqueezes()
	}
	for _, p := range t.squeezes {
		begin, end, ok := m.squeezeRange(r, p)
		if !ok {
			return false
		}
		if begin < m.nbMeta {
			switch {
			case end >= m.nbMeta:
				r.invalid("squeeze of meta-channels and channels")
				return false
			case !p.inPlace:
				r.invalid("squeeze of meta-channels with residuals after every channel")
				return false
			}
			m.nbMeta += int(p.numC)
		}
		offset := len(m.chans)
		if p.inPlace {
			offset = end + 1
		}
		// The residuals of the step follow each other, and are inserted
		// together.
		residuals := make([]Channel, 0, p.numC)
		for c := begin; c <= end; c++ {
			ch := m.chans[c]
			switch {
			case ch.HShift > maxShift || ch.VShift > maxShift:
				r.invalid("squeeze of a channel shifted by more than %d", maxShift)
				return false
			case ch.Width == 0 || ch.Height == 0:
				r.invalid("squeeze of an empty channel")
				return false
			}
			old := ch.size()
			res := ch
			if p.horizontal {
				ch.Width = (ch.Width + 1) / 2
				if ch.HShift >= 0 {
					ch.HShift++
				}
				res.Width -= ch.Width
			} else {
				ch.Height = (ch.Height + 1) / 2
				if ch.VShift >= 0 {
					ch.VShift++
				}
				res.Height -= ch.Height
			}
			res.HShift, res.VShift = ch.HShift, ch.VShift
			if !m.grow(r, ch.size()+res.size(), old) {
				return false
			}
			m.chans[c] = ch
			residuals = append(residuals, res)
		}
		if !m.insertChannels(r, offset, residuals...) {
			return false
		}
	}
	return true
}

// invSqueeze undoes the steps of t in reverse order, each channel with
// the residuals that metaSqueeze inserted for it (InvSqueeze), and
// records a FormatError if the channels are not those it left.
func (m *modularImage) invSqueeze(r *bitReader, t *transform) bool {
	for i := len(t.squeezes) - 1; i >= 0; i-- {
		p := t.squeezes[i]
		begin, end, ok := m.squeezeRange(r, p)
		if !ok {
			return false
		}
		offset := len(m.chans) + begin - end - 1
		if p.inPlace {
			offset = end + 1
		}
		if begin < m.nbMeta {
			if m.nbMeta <= int(p.numC) {
				r.invalid("squeeze of meta-channels")
				return false
			}
			m.nbMeta -= int(p.numC)
		}
		if offset+int(p.numC) > len(m.chans) {
			r.invalid("squeeze residuals past the channels")
			return false
		}
		for c := begin; c <= end; c++ {
			if !m.unsqueeze(r, c, offset+c-begin, p.horizontal) {
				return false
			}
		}
		m.chans = append(m.chans[:offset], m.chans[offset+int(p.numC):]...)
	}
	return true
}

// unsqueeze undoes a step on channel c with the residuals of channel rc
// (InvHSqueeze and InvVSqueeze). Channel c must hold the first half of
// the samples, rounded up, and rc the rest, in the same number of rows
// for a horizontal step and of columns for a vertical one; the shift of
// the step must not be 0.
func (m *modularImage) unsqueeze(r *bitReader, c, rc int, horizontal bool) bool {
	in, res := m.chans[c], m.chans[rc]
	out := in
	shift := &out.VShift
	if horizontal {
		shift = &out.HShift
		out.Width += res.Width
	} else {
		out.Height += res.Height
	}
	fits := in.Height == (out.Height+1)/2 && in.Width == res.Width
	if horizontal {
		fits = in.Width == (out.Width+1)/2 && in.Height == res.Height
	}
	switch {
	case !fits:
		r.invalid("squeeze residuals of %d×%d for a channel of %d×%d", res.Width, res.Height, in.Width, in.Height)
		return false
	case *shift == 0:
		r.invalid("squeeze of a channel that is not shifted")
		return false
	case *shift > 0:
		*shift--
	}
	if res.Width == 0 || res.Height == 0 {
		// The samples are those of the averages, or there are none.
		if out.Width == 0 || out.Height == 0 {
			out.Pix = nil
		}
		m.chans[c] = out
		return true
	}
	out.Pix = make([]int32, out.Width*out.Height)
	if horizontal {
		unsqueezeRows(&out, &in, &res)
	} else {
		unsqueezeColumns(&out, &in, &res)
	}
	m.chans[c] = out
	return true
}

// unsqueezeRows undoes a horizontal step into out from the averages in
// and the residuals res. The differences and samples are taken in 64
// bits and the samples kept in 32, as in libjxl.
func unsqueezeRows(out, in, res *Channel) {
	for y := range in.Height {
		avg := in.Pix[y*in.Width : (y+1)*in.Width]
		rr := res.Pix[y*res.Width : (y+1)*res.Width]
		o := out.Pix[y*out.Width : (y+1)*out.Width]
		for x, d := range rr {
			a := int64(avg[x])
			next, left := a, a
			if x+1 < in.Width {
				next = int64(avg[x+1])
			}
			if x > 0 {
				left = int64(o[2*x-1])
			}
			diff := int64(d) + smoothTendency(left, a, next)
			first := a + diff/2
			o[2*x], o[2*x+1] = int32(first), int32(first-diff)
		}
		if out.Width&1 != 0 {
			o[out.Width-1] = avg[in.Width-1]
		}
	}
}

// unsqueezeColumns undoes a vertical step, as unsqueezeRows a horizontal
// one.
func unsqueezeColumns(out, in, res *Channel) {
	w := in.Width
	row := func(c *Channel, y int) []int32 { return c.Pix[y*w : (y+1)*w] }
	for y := range res.Height {
		avg, next, top := row(in, y), row(in, min(y+1, in.Height-1)), row(in, y)
		if y > 0 {
			top = row(out, 2*y-1)
		}
		o, on := row(out, 2*y), row(out, 2*y+1)
		for x, d := range row(res, y) {
			a := int64(avg[x])
			diff := int64(d) + smoothTendency(int64(top[x]), a, int64(next[x]))
			first := a + diff/2
			o[x], on[x] = int32(first), int32(first-diff)
		}
	}
	if out.Height&1 != 0 {
		copy(row(out, out.Height-1), row(in, in.Height-1))
	}
}

// smoothTendency returns the tendency term of a pair of samples whose
// average is a, after the sample b and before the pair whose average is
// n (SmoothTendency in lib/jxl/modular/transform/squeeze.h): where b, a
// and n are monotonic, (4b - 3n - a) / 12 rounded to the nearest, with
// halves away from zero, limited so that the samples it gives stay between b and n, and 0
// otherwise.
func smoothTendency(b, a, n int64) int64 {
	var diff int64
	switch {
	case b >= a && a >= n:
		diff = (4*b - 3*n - a + 6) / 12
		if diff-(diff&1) > 2*(b-a) {
			diff = 2*(b-a) + 1
		}
		if diff+(diff&1) > 2*(a-n) {
			diff = 2 * (a - n)
		}
	case b <= a && a <= n:
		diff = (4*b - 3*n - a - 6) / 12
		if diff+(diff&1) < 2*(b-a) {
			diff = 2*(b-a) - 1
		}
		if diff-(diff&1) < 2*(a-n) {
			diff = 2 * (a - n)
		}
	}
	return diff
}
