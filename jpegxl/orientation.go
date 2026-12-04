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

package jpegxl

// orientSource returns the position, in an image of w × h pixels as its
// codestream codes it, of the pixel at (x, y) of the image that
// orientation o turns it into for display. The orientations are those of
// Exif, 1 to 8, which the image header holds (Sneyers et al. 2025,
// Section 3.1.2): o tells where the first row and the first column of
// the coded image are displayed, as libjxl's decoder turns the image
// unless it is asked to keep its orientation (JxlDecoderSetKeepOrientation
// in lib/jxl/decode.cc).
//
//   - 1: as coded.
//   - 2: mirrored left to right.
//   - 3: turned by half a turn.
//   - 4: mirrored top to bottom.
//   - 5: transposed, the first row displayed as the first column.
//   - 6: turned a quarter clockwise, the first row as the last column.
//   - 7: transposed across the other diagonal, the first row as the last
//     column from the bottom up.
//   - 8: turned a quarter anticlockwise, the first row as the first
//     column from the bottom up.
func orientSource(x, y, w, h int, o uint32) (int, int) {
	switch o {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return y, h - 1 - x
	case 7:
		return w - 1 - y, h - 1 - x
	case 8:
		return w - 1 - y, x
	}
	return x, y
}
