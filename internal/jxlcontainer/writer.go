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

package jxlcontainer

import (
	"encoding/binary"
	"io"
	"math"
)

// WriteOptions are the options of Write.
type WriteOptions struct {
	// Level is written in a 'jxll' box when it is not 0. It must be 5
	// or 10, the levels of Sneyers et al. 2025, Section 2.4.6.
	Level int

	// Boxes are written in order between the 'jxll' box and the
	// codestream, where libjxl's encoder writes the boxes added
	// before the codestream (lib/jxl/encode.cc,
	// JxlEncoder::ProcessOneEnqueuedInput). Their types must
	// not be those that structure the file, at most one may be a
	// 'jbrd' box, and a 'brob' box must hold the type of a box it may
	// compress, as Reader requires.
	Boxes []Box

	// PartSize, when it is not 0, splits the codestream into 'jxlp'
	// boxes of at most PartSize bytes each. When it is 0, the
	// codestream is written in one 'jxlc' box.
	PartSize int
}

// Write writes a file in the container format holding codestream, which
// must begin with the codestream signature, so that a Reader returns the
// same codestream, level and boxes. Everything is checked before anything
// is written, and a FormatError is returned for what a Reader would
// reject. An error from w is returned as is, and no further writes are
// made after it.
func Write(w io.Writer, codestream []byte, o *WriteOptions) error {
	var opts WriteOptions
	if o != nil {
		opts = *o
	}
	if !hasSignature(codestream, codestreamSignature) {
		return FormatError("codestream without its signature")
	}
	switch opts.Level {
	case 0, 5, 10:
	default:
		return FormatError("level other than 5 or 10")
	}
	if opts.PartSize < 0 {
		return FormatError("negative part size")
	}
	if opts.PartSize > 0 {
		if err := checkParts(uint64(len(codestream)), uint64(opts.PartSize)); err != nil {
			return err
		}
	}
	if len(opts.Boxes) > MaxBoxes {
		return FormatError("too many boxes")
	}
	jbrd := false
	for _, b := range opts.Boxes {
		switch b.Type {
		case TypeSignature, TypeFileType, TypeLevel, TypeCodestream, TypePartialCodestream:
			return FormatError(b.Type.String() + " box given as a box to write")
		case TypeJPEGReconstruction:
			if jbrd {
				return FormatError("more than one 'jbrd' box")
			}
			jbrd = true
		case TypeBrotli:
			if len(b.Data) < 4 {
				return FormatError("'brob' box too short for its type")
			}
			if err := checkCompressed(BoxType(b.Data[:4])); err != nil {
				return err
			}
		}
	}

	bw := boxWriter{w: w}
	bw.write(containerSignature)
	bw.box(TypeFileType, fileTypePayload)
	if opts.Level != 0 {
		bw.box(TypeLevel, []byte{byte(opts.Level)})
	}
	for _, b := range opts.Boxes {
		bw.box(b.Type, b.Data)
	}
	if opts.PartSize == 0 {
		bw.box(TypeCodestream, codestream)
		return bw.err
	}
	for i := uint32(0); len(codestream) > 0 && bw.err == nil; i++ {
		part := codestream[:min(len(codestream), opts.PartSize)]
		codestream = codestream[len(part):]
		index := i
		if len(codestream) == 0 {
			index |= lastPart
		}
		bw.header(TypePartialCodestream, 4+uint64(len(part)))
		bw.write(binary.BigEndian.AppendUint32(nil, index))
		bw.write(part)
	}
	return bw.err
}

// checkParts checks that a codestream of n bytes split into parts of
// size bytes needs no more 'jxlp' boxes than their index can count: 31
// bits, the top bit being the last-box flag.
func checkParts(n, size uint64) error {
	if (n+size-1)/size > lastPart {
		return FormatError("too many 'jxlp' boxes")
	}
	return nil
}

// boxWriter writes boxes to w until the first error.
type boxWriter struct {
	w   io.Writer
	err error
}

func (bw *boxWriter) write(p []byte) {
	if bw.err == nil {
		_, bw.err = bw.w.Write(p)
	}
}

// header writes the header of a box with an n-byte payload, with a 64-bit
// size when the 32-bit one cannot hold it.
func (bw *boxWriter) header(t BoxType, n uint64) {
	var h [16]byte
	if n <= math.MaxUint32-boxHeaderSize {
		binary.BigEndian.PutUint32(h[:4], uint32(boxHeaderSize+n))
		copy(h[4:8], t[:])
		bw.write(h[:8])
		return
	}
	binary.BigEndian.PutUint32(h[:4], 1)
	copy(h[4:8], t[:])
	binary.BigEndian.PutUint64(h[8:16], 16+n)
	bw.write(h[:16])
}

func (bw *boxWriter) box(t BoxType, payload []byte) {
	bw.header(t, uint64(len(payload)))
	if len(payload) > 0 {
		bw.write(payload)
	}
}
