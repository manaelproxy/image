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
	"errors"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// FormatError reports that Encode was given an image that AVIF cannot
// hold.
type FormatError string

func (e FormatError) Error() string { return "avif: invalid format: " + string(e) }

// UnsupportedError reports that Encode was given an image that the
// package does not encode, such as one too large for its memory to be
// counted.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "avif: unsupported feature: " + string(e) }

// convertError returns err as the package's own error type when it is
// one of the internal packages' FormatError or UnsupportedError, and as
// it is otherwise, such as an error from the writer. The size and the
// colour description are checked before the internal packages see
// them, so only the size limits of ycbcr.FromImage and av1.CheckSize
// are expected to reach the caller this way.
func convertError(err error) error {
	var (
		af av1.FormatError
		au av1.UnsupportedError
		hf heif.FormatError
		hu heif.UnsupportedError
		yu ycbcr.UnsupportedError
	)
	switch {
	case errors.As(err, &af):
		return FormatError(af)
	case errors.As(err, &hf):
		return FormatError(hf)
	case errors.As(err, &au):
		return UnsupportedError(au)
	case errors.As(err, &hu):
		return UnsupportedError(hu)
	case errors.As(err, &yu):
		return UnsupportedError(yu)
	}
	return err
}
