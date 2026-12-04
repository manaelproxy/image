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

package avif

import (
	"math"
	"reflect"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// imageItem is what parseImage makes of an image item: the parsed AV1 data
// of its one frame, or of the tiles of a grid row by row, and the size of
// its image, the frame's or the output size of the grid.
type imageItem struct {
	frames []*av1.Image
	// columns is the number of columns of tiles of a grid, and 0 for an
	// AV1 image item.
	columns       int
	width, height int
}

// first returns the frame of an AV1 image item, or the first tile of a
// grid, whose sequence header every tile shares the colour configuration
// of.
func (it *imageItem) first() *av1.Image { return it.frames[0] }

// frameSize returns the size of what decode decodes: the frame of an AV1
// image item, or the tiles of a grid together, before decode crops them
// to its output size.
func (it *imageItem) frameSize() (int, int) {
	h := it.first().Header
	if it.columns == 0 {
		return h.UpscaledWidth, h.FrameHeight
	}
	return it.columns * h.UpscaledWidth, len(it.frames) / it.columns * h.FrameHeight
}

// format returns planes of the size, bit depth and layout of the image of
// it, without samples, as ycbcr.ColorModel reads them, or nil for a nil
// it.
func (it *imageItem) format() *ycbcr.Planes {
	if it == nil {
		return nil
	}
	p := format(it.first())
	p.Width, p.Height = it.width, it.height
	return p
}

// parseImage parses the AV1 data of the image item m, which heif.Read
// has read: its frame, or the tiles of a grid, each checked against its
// properties as parseItem checks a frame.
//
// heif.Read has checked that the tiles of a grid are of one size and
// 'av1C', and that they cover its output. The tiles are composed as the
// decoding process outputs their samples, so they must share the colour
// configuration of their sequence headers, by which their samples are
// converted together, and with subsampled chroma an even size in each
// direction in which a tile follows another, so that each chroma sample
// of the composed image covers the luma samples of one tile.
func parseImage(m *heif.Image) (*imageItem, error) {
	if m.Grid == nil {
		img, err := parseItem(m)
		if err != nil {
			return nil, err
		}
		return &imageItem{frames: []*av1.Image{img}, width: img.Header.UpscaledWidth, height: img.Header.FrameHeight}, nil
	}
	g := m.Grid
	it := &imageItem{frames: make([]*av1.Image, len(g.Tiles)), columns: g.Columns, width: int(m.Width), height: int(m.Height)}
	for i := range g.Tiles {
		img, err := parseItem(&g.Tiles[i])
		if err != nil {
			return nil, err
		}
		if i > 0 && !reflect.DeepEqual(img.Sequence.ColorConfig, it.frames[0].Sequence.ColorConfig) {
			return nil, UnsupportedError("grid tiles of different colour configurations")
		}
		it.frames[i] = img
	}
	cc := &it.first().Sequence.ColorConfig
	tw, th := it.first().Header.UpscaledWidth, it.first().Header.FrameHeight
	if !cc.MonoChrome && (cc.SubsamplingX && g.Columns > 1 && tw%2 != 0 || cc.SubsamplingY && g.Rows > 1 && th%2 != 0) {
		return nil, UnsupportedError("grid of tiles of an odd size in a direction of subsampled chroma")
	}
	// The tiles together are at most 256 times the largest frame in each
	// direction, so their pixels overflow an int only where it is 32
	// bits, where they could not be decoded.
	if w, h := it.frameSize(); uint64(w)*uint64(h) > math.MaxInt/8 {
		return nil, UnsupportedError("grid of more pixels than an int counts")
	}
	return it, nil
}

// decode decodes the image of it: the frame of an AV1 image item, or for
// a grid each tile in turn, whose samples it copies into planes of the
// output size of the grid, so that what it holds besides those planes is
// what decoding one tile allocates.
//
// The tiles are laid out row by row from the top left, without gap or
// overlap, and those of the last column and row are cropped to the output
// (ISO/IEC 23008-12, Section 6.6.2.3).
func (it *imageItem) decode() (*ycbcr.Planes, error) {
	if it.columns == 0 {
		return it.first().Decode()
	}
	cc := &it.first().Sequence.ColorConfig
	out := &ycbcr.Planes{
		Width: it.width, Height: it.height, BitDepth: cc.BitDepth,
		Monochrome: cc.MonoChrome, SubsamplingX: cc.SubsamplingX, SubsamplingY: cc.SubsamplingY,
		Y: make([]uint16, it.width*it.height), YStride: it.width,
	}
	var sx, sy, cw, ch int
	if !cc.MonoChrome {
		if cc.SubsamplingX {
			sx = 1
		}
		if cc.SubsamplingY {
			sy = 1
		}
		cw, ch = (it.width+sx)>>sx, (it.height+sy)>>sy
		out.Cb, out.Cr, out.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
	}
	tw, th := it.first().Header.UpscaledWidth, it.first().Header.FrameHeight
	for i, fr := range it.frames {
		p, err := fr.Decode()
		if err != nil {
			return nil, err
		}
		if p.Width != tw || p.Height != th {
			return nil, FormatError("grid tile whose frame is of another size than its 'ispe' property")
		}
		x0, y0 := i%it.columns*tw, i/it.columns*th
		copyPlane(out.Y, out.YStride, p.Y, p.YStride, x0, y0, min(tw, it.width-x0), min(th, it.height-y0))
		if !cc.MonoChrome {
			cx, cy := x0>>sx, y0>>sy
			n, m := min((tw+sx)>>sx, cw-cx), min((th+sy)>>sy, ch-cy)
			copyPlane(out.Cb, out.CStride, p.Cb, p.CStride, cx, cy, n, m)
			copyPlane(out.Cr, out.CStride, p.Cr, p.CStride, cx, cy, n, m)
		}
	}
	return out, nil
}

// copyPlane copies w × h samples from the top left of src, of stride
// srcStride, to dst, of stride dstStride, at (x0, y0).
func copyPlane(dst []uint16, dstStride int, src []uint16, srcStride, x0, y0, w, h int) {
	for y := range h {
		copy(dst[(y0+y)*dstStride+x0:][:w], src[y*srcStride:][:w])
	}
}
