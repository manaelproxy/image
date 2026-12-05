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
)

// maxInt is the largest int, which bounds the payload of a box that the
// Reader can keep in memory on a 32-bit platform.
const maxInt = int(^uint(0) >> 1)

// readChunk is the most the Reader appends to a payload at once, so that a
// box whose header declares more than the stream holds costs no more
// memory than the stream does.
const readChunk = 1 << 20

// MaxBoxes is the most boxes the Reader returns from Boxes. Each costs a
// Box however small its payload, so the limit keeps a file of empty boxes
// from costing more memory than its size. Boxes that the Reader skips, and
// the boxes that hold the codestream, are not counted, since they cost
// nothing to read.
const MaxBoxes = 1 << 12

// boxHeaderSize is the size of a box header with a 32-bit size.
const boxHeaderSize = 8

// state is where a Reader is in the file.
type state uint8

const (
	// beforeCodestream: no codestream box has been read yet.
	beforeCodestream state = iota
	// inCodestream: reading the payload of a codestream box, which is
	// the last one unless it is a 'jxlp' box without the last-box
	// flag.
	inCodestream
	// afterCodestream: the codestream is complete, and only boxes
	// after it are left.
	afterCodestream
	// done: the file has been read to the end.
	done
)

// A Reader reads the codestream of a JPEG XL file, naked or in the
// container format, as one contiguous stream, and the boxes around it.
// It reads the file as Read asks for the codestream, never buffering more
// than the box it is in.
type Reader struct {
	r     io.Reader
	kind  Kind
	keep  bool
	level int
	boxes []Box

	// head holds the bytes of a naked codestream that NewReader read
	// to detect it and that Read has not returned yet.
	head []byte

	state state
	// remain is what is left of the payload of the codestream box
	// being read, unless toEOF, when the box extends to the end of
	// the file.
	remain uint64
	toEOF  bool
	// last is set when the codestream box being read is its last.
	last bool
	// nextIndex is the index that the next 'jxlp' box must have.
	nextIndex uint32
	partial   bool
	// version is the minor version of the 'ftyp' box.
	version   uint32
	seenLevel bool
	seenJBRD  bool
	// read counts the bytes of the codestream that Read has returned,
	// and jbrdOffset is what it was when the 'jbrd' box was read.
	read       uint64
	jbrdOffset uint64
	// stopAtEnd is set when Read ends at the end of the codestream,
	// without reading the boxes after it.
	stopAtEnd bool

	err error
}

// NewReader reads the signature of a JPEG XL file from r and, for a file
// in the container format, its boxes up to the start of the codestream.
// With keep, the Reader keeps the boxes that Boxes returns; without, it
// skips them.
//
// It returns a FormatError for a file that is neither a naked codestream
// nor in the container format, or whose boxes break the rules that the
// package documentation lists; io.ErrUnexpectedEOF for a file that ends
// before its codestream; and an error from r as is.
func NewReader(r io.Reader, keep bool) (*Reader, error) {
	z := &Reader{r: r, keep: keep, level: 5}
	// Read the 2 bytes of the codestream signature, and the rest of
	// the signature box only when they may begin it.
	var sig [12]byte
	n, err := io.ReadFull(r, sig[:len(codestreamSignature)])
	if err == nil {
		if _, err2 := Detect(sig[:n]); err2 == io.ErrUnexpectedEOF {
			var m int
			m, err = io.ReadFull(r, sig[n:])
			n += m
		}
	}
	kind, err2 := Detect(sig[:n])
	if err2 == io.ErrUnexpectedEOF && err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	if err2 != nil {
		return nil, err2
	}
	z.kind = kind
	if z.kind == Naked {
		z.head = append([]byte(nil), sig[:n]...)
		z.state = inCodestream
		z.toEOF = true
		z.last = true
		return z, nil
	}
	if err := z.fileType(); err != nil {
		return nil, err
	}
	if err := z.advance(); err != nil {
		return nil, err
	}
	return z, nil
}

// Kind reports whether the file is a naked codestream or in the container
// format.
func (z *Reader) Kind() Kind { return z.kind }

// Level returns the level that the file's 'jxll' box declares, or 5 when
// it has none, which is the level assumed of a naked codestream and of a
// file that does not declare one (Sneyers et al. 2025, Section 2.4.6).
func (z *Reader) Level() int { return z.level }

// JPEGReconstructionOffset returns how many bytes of the codestream come
// before the 'jbrd' box, and whether the Reader has read one, kept or
// skipped. A 'jbrd' box before the codestream has the offset 0, and one
// between 'jxlp' boxes the length of the parts before it.
//
// libjxl's decoder attaches the reconstruction data to the first frame
// and does not use a 'jbrd' box that it reads after the start of that
// frame (lib/jxl/decode.cc, HandleBoxes and
// JxlDecoderProcessCodestream). The Reader does not read the codestream,
// so it is for the caller to compare the offset with where the first
// frame starts.
func (z *Reader) JPEGReconstructionOffset() (offset uint64, ok bool) {
	return z.jbrdOffset, z.seenJBRD
}

// Boxes returns the boxes read so far, in the order of the file, if the
// Reader keeps them: before the first Read, those before the codestream,
// and after Read has returned io.EOF, all of them. The boxes that
// structure the file, the signature, 'ftyp', 'jxll', 'jxlc' and 'jxlp',
// are not included.
func (z *Reader) Boxes() []Box { return z.boxes }

// StopAtCodestreamEnd makes Read return io.EOF once the codestream ends,
// without reading, checking or keeping the boxes after it, for a caller
// that reads the codestream ahead of what it needs, such as one that
// parses its headers from what it has read so far, and would otherwise
// read every box after a short codestream.
func (z *Reader) StopAtCodestreamEnd() { z.stopAtEnd = true }

// Read reads the codestream. When the codestream ends, Read reads the
// rest of the file, checks its boxes and keeps them for Boxes, and then
// returns io.EOF, where libjxl's decoder reads the boxes after the
// codestream only when they are asked for; after StopAtCodestreamEnd it
// returns io.EOF at once. A file that ends inside a box or before the
// last part of the codestream returns io.ErrUnexpectedEOF.
func (z *Reader) Read(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if len(z.head) > 0 {
		n := copy(p, z.head)
		z.head = z.head[n:]
		z.read += uint64(n)
		return n, nil
	}
	for z.state == inCodestream && !z.toEOF && z.remain == 0 {
		if z.last {
			z.state = afterCodestream
			break
		}
		if z.err = z.advance(); z.err != nil {
			return 0, z.err
		}
	}
	switch z.state {
	case afterCodestream:
		if z.stopAtEnd {
			z.err = io.EOF
			return 0, z.err
		}
		if z.err = z.advance(); z.err == nil {
			z.err = io.EOF
		}
		return 0, z.err
	case done:
		z.err = io.EOF
		return 0, z.err
	}
	if !z.toEOF && uint64(len(p)) > z.remain {
		p = p[:z.remain]
	}
	n, err := z.r.Read(p)
	z.remain -= uint64(n)
	z.read += uint64(n)
	if err == io.EOF {
		switch {
		case z.toEOF:
			// The box, and the file, end with the codestream.
			z.state = done
			if n > 0 {
				err = nil
			}
		case z.remain > 0:
			err = io.ErrUnexpectedEOF
		default:
			err = nil
		}
	}
	if err != nil {
		z.err = err
	}
	return n, err
}

// fileType reads the 'ftyp' box, which libjxl's decoder requires
// immediately after the signature box, and checks it as that decoder does
// (lib/jxl/decode.cc, HandleBoxes): a payload of at
// least 12 bytes, the major brand 'jxl ' and a minor version of 0 or 1,
// the compatible brands being left unchecked. Version 1 allows 'jxlp'
// boxes out of order (lib/jxl/encode.cc,
// JxlEncoder::ProcessOneEnqueuedInput).
func (z *Reader) fileType() error {
	typ, size, toEOF, err := z.header()
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	if err != nil {
		return err
	}
	if typ != TypeFileType {
		return FormatError("signature box not followed by an 'ftyp' box")
	}
	var b [12]byte
	if !toEOF && size < uint64(len(b)) {
		return FormatError("'ftyp' box too short")
	}
	if err := z.readFull(b[:]); err != nil {
		return err
	}
	if BoxType(b[:4]) != fileTypeBrand {
		return FormatError("'ftyp' box without the 'jxl ' brand")
	}
	z.version = binary.BigEndian.Uint32(b[4:8])
	if z.version > 1 {
		return UnsupportedError("file format version above 1")
	}
	if toEOF {
		return io.ErrUnexpectedEOF
	}
	return z.skip(size-uint64(len(b)), false)
}

// fileTypeBrand is the major and compatible brand of a JPEG XL file.
var fileTypeBrand = BoxType{'j', 'x', 'l', ' '}

// fileTypePayload is the payload of the 'ftyp' box that Write writes, and
// that libjxl's encoder writes in its MakeContainerHeader
// (lib/jxl/encode_internal.h): major brand 'jxl ', minor version 0 and
// compatible brand 'jxl '.
var fileTypePayload = []byte{'j', 'x', 'l', ' ', 0, 0, 0, 0, 'j', 'x', 'l', ' '}

// advance reads boxes until it reaches the payload of the next codestream
// box, or, after the codestream, the end of the file.
func (z *Reader) advance() error {
	for {
		typ, size, toEOF, err := z.header()
		if err == io.EOF {
			if z.state == afterCodestream {
				z.state = done
				return nil
			}
			return io.ErrUnexpectedEOF
		}
		if err != nil {
			return err
		}
		switch typ {
		case TypeSignature:
			// libjxl's decoder, when asked for the boxes after
			// the codestream, takes a signature box there for the
			// start of another file and stops; the Reader, which
			// reads one file, rejects it.
			return FormatError("more than one signature box")
		case TypeFileType:
			// lib/jxl/decode.cc, HandleBoxes:
			// "the ftyp box must come second".
			return FormatError("more than one 'ftyp' box")
		case TypeLevel:
			if err := z.levelBox(size, toEOF); err != nil {
				return err
			}
		case TypeCodestream, TypePartialCodestream:
			// libjxl's decoder rejects a second 'jxlc' box and a
			// 'jxlp' box after the last (lib/jxl/decode.cc,
			// HandleBoxes).
			if z.state == afterCodestream {
				return FormatError(typ.String() + " box after the end of the codestream")
			}
			if typ == TypeCodestream {
				// libjxl's decoder appends a 'jxlc' box after
				// 'jxlp' boxes without the last-box flag to the
				// codestream; Sneyers et al. 2025, Section 2.1.2,
				// describes a file with one 'jxlc' box, and
				// Section 2.4.5 'jxlp' boxes in its place, so the
				// Reader rejects the mixture.
				if z.partial {
					return FormatError("both 'jxlc' and 'jxlp' boxes")
				}
				z.last = true
			} else {
				if err := z.partialHeader(size, toEOF); err != nil {
					return err
				}
				if toEOF && !z.last {
					// Nothing can follow a box that extends to
					// the end of the file, and libjxl's decoder
					// has a TODO to reject one in
					// HandleBoxes.
					return FormatError("'jxlp' box to the end of the file without the last-box flag")
				}
				if !toEOF {
					size -= 4
				}
			}
			z.state = inCodestream
			z.remain, z.toEOF = size, toEOF
			return nil
		default:
			if err := z.other(typ, size, toEOF); err != nil {
				return err
			}
		}
		if toEOF {
			if z.state == afterCodestream {
				z.state = done
				return nil
			}
			return io.ErrUnexpectedEOF
		}
	}
}

// levelBox reads a 'jxll' box, whose payload is the one byte of the
// level, 5 or 10 (lib/include/jxl/decode.h and
// lib/jxl/encode.cc, JxlEncoderSetCodestreamLevel), and which libjxl's
// encoder writes right after the 'ftyp' box (JxlEncoder::
// ProcessOneEnqueuedInput). libjxl's decoder does not read it, so these
// checks are this package's: one box at most, of one byte, before the
// codestream, since a level declared after the start of the codestream,
// or twice, leaves the limits of its headers in doubt.
func (z *Reader) levelBox(size uint64, toEOF bool) error {
	if z.seenLevel {
		return FormatError("more than one 'jxll' box")
	}
	if z.state != beforeCodestream {
		return FormatError("'jxll' box after the codestream")
	}
	if toEOF || size != 1 {
		return FormatError("'jxll' box of the wrong size")
	}
	var b [1]byte
	if err := z.readFull(b[:]); err != nil {
		return err
	}
	if b[0] != 5 && b[0] != 10 {
		return UnsupportedError("level other than 5 or 10")
	}
	z.seenLevel = true
	z.level = int(b[0])
	return nil
}

// partialHeader reads the index of a 'jxlp' box: 4 bytes, big-endian,
// whose top bit marks the last box and whose other bits count the boxes
// from 0 (lib/jxl/decode.cc, HandleBoxes; lib/jxl/
// encode.cc, WriteJxlpBoxCounter). Sneyers et al. 2025, Section 2.4.5,
// describes the parts as one codestream, concatenated in order.
//
// libjxl's decoder rejects an index it has already seen, and an index
// ahead of the next in a file of version 0. In a file of version 1 it
// keeps a box that arrives early until its turn comes; the Reader, which
// does not buffer the codestream, returns an UnsupportedError for one.
func (z *Reader) partialHeader(size uint64, toEOF bool) error {
	if !toEOF && size < 4 {
		return FormatError("'jxlp' box too short for its index")
	}
	var b [4]byte
	if err := z.readFull(b[:]); err != nil {
		return err
	}
	v := binary.BigEndian.Uint32(b[:])
	switch index := v &^ lastPart; {
	case index < z.nextIndex:
		return FormatError("'jxlp' box with an index already seen")
	case index > z.nextIndex && z.version == 0:
		return FormatError("'jxlp' box out of order")
	case index > z.nextIndex:
		return UnsupportedError("'jxlp' boxes out of order")
	}
	z.partial = true
	z.nextIndex++
	z.last = v&lastPart != 0
	return nil
}

// lastPart is the flag in the index of the last 'jxlp' box.
const lastPart = 1 << 31

// other reads a box that does not structure the file, keeping it if the
// Reader keeps boxes.
func (z *Reader) other(typ BoxType, size uint64, toEOF bool) error {
	switch typ {
	case TypeJPEGReconstruction:
		// libjxl's decoder rejects a second 'jbrd' box, and uses
		// one only if it comes before the first frame, which it
		// attaches it to (lib/jxl/decode.cc, HandleBoxes and
		// JxlDecoderProcessCodestream). Its encoder writes it
		// before the codestream, or, with the image headers in a
		// first 'jxlp' box, between that box and the next
		// (lib/jxl/encode.cc, JxlEncoder::ProcessOneEnqueuedInput),
		// as cjxl --lossless_jpeg=1 does by default. The Reader
		// accepts one before the last codestream box and returns
		// its offset from JPEGReconstructionOffset, for the caller
		// to check against the first frame, and rejects one after
		// the codestream, which libjxl ignores.
		if z.seenJBRD {
			return FormatError("more than one 'jbrd' box")
		}
		if z.state == afterCodestream {
			return FormatError("'jbrd' box after the codestream")
		}
		z.jbrdOffset = z.read
		z.seenJBRD = true
	case TypeBrotli:
		if !toEOF && size < 4 {
			return FormatError("'brob' box too short for its type")
		}
	}
	if !z.keep {
		if typ == TypeBrotli {
			var b [4]byte
			if _, err := io.ReadFull(z.r, b[:]); err != nil {
				if toEOF && (err == io.EOF || err == io.ErrUnexpectedEOF) {
					return FormatError("'brob' box too short for its type")
				}
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return err
			}
			if err := checkCompressed(BoxType(b)); err != nil {
				return err
			}
			if !toEOF {
				size -= 4
			}
		}
		return z.skip(size, toEOF)
	}
	if len(z.boxes) >= MaxBoxes {
		return UnsupportedError("too many boxes")
	}
	data, err := z.payload(size, toEOF)
	if err != nil {
		return err
	}
	if typ == TypeBrotli {
		if len(data) < 4 {
			return FormatError("'brob' box too short for its type")
		}
		if err := checkCompressed(BoxType(data[:4])); err != nil {
			return err
		}
	}
	z.boxes = append(z.boxes, Box{Type: typ, Data: data})
	return nil
}

// checkCompressed checks the type of the box that a 'brob' box
// compresses, which is the first 4 bytes of its payload (Sneyers et al.
// 2025, Section 2.4.2). libjxl's encoder refuses to compress a box whose
// type begins with "jxl", a 'jbrd' box or a 'brob' box (lib/jxl/
// encode.cc, JxlEncoderAddBox), so that the boxes a decoder needs are
// never hidden; its decoder does not check, and the Reader rejects what
// that encoder refuses to write.
func checkCompressed(t BoxType) error {
	if string(t[:3]) == "jxl" || t == TypeJPEGReconstruction || t == TypeBrotli {
		return FormatError("'brob' box compressing a " + t.String() + " box")
	}
	return nil
}

// header reads the header of the next box: a 32-bit big-endian size and a
// type, the size being 1 when a 64-bit size follows the type and 0 when
// the box extends to the end of the file (lib/jxl/decode.cc,
// ParseBoxHeader). It returns the size of the payload, and io.EOF at the
// end of the file before a box. A size smaller than the header is
// rejected, as libjxl's decoder rejects it, and so is a 64-bit size of 0,
// which that decoder takes to extend the box to the end of the file
// although the 32-bit size has that meaning only when it is 0.
func (z *Reader) header() (typ BoxType, size uint64, toEOF bool, err error) {
	var h [16]byte
	n, err := io.ReadFull(z.r, h[:boxHeaderSize])
	if err == io.EOF && n == 0 {
		return typ, 0, false, io.EOF
	}
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return typ, 0, false, err
	}
	copy(typ[:], h[4:8])
	size = uint64(binary.BigEndian.Uint32(h[:4]))
	header := uint64(boxHeaderSize)
	switch size {
	case 0:
		return typ, 0, true, nil
	case 1:
		if err := z.readFull(h[8:16]); err != nil {
			return typ, 0, false, err
		}
		size = binary.BigEndian.Uint64(h[8:16])
		header = 16
	}
	if size < header {
		return typ, 0, false, FormatError(typ.String() + " box smaller than its header")
	}
	return typ, size - header, false, nil
}

// readFull fills p from the file, returning io.ErrUnexpectedEOF if it ends
// first.
func (z *Reader) readFull(p []byte) error {
	_, err := io.ReadFull(z.r, p)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// skip discards a payload of size bytes, or to the end of the file.
func (z *Reader) skip(size uint64, toEOF bool) error {
	if toEOF {
		_, err := io.Copy(io.Discard, z.r)
		return err
	}
	for size > 0 {
		n := int64(min(size, 1<<62))
		m, err := io.CopyN(io.Discard, z.r, n)
		size -= uint64(m)
		if err == io.EOF {
			return io.ErrUnexpectedEOF
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// payload reads a payload of size bytes, or to the end of the file, a
// chunk at a time, so that what it allocates is at most what the file
// holds.
func (z *Reader) payload(size uint64, toEOF bool) ([]byte, error) {
	var dst []byte
	for toEOF || uint64(len(dst)) < size {
		n := readChunk
		if !toEOF {
			n = int(min(uint64(n), size-uint64(len(dst))))
		}
		if len(dst) > maxInt-n {
			return nil, UnsupportedError("box too large for this platform")
		}
		dst = append(dst, make([]byte, n)...)
		m, err := io.ReadFull(z.r, dst[len(dst)-n:])
		dst = dst[:len(dst)-n+m]
		if toEOF && (err == io.EOF || err == io.ErrUnexpectedEOF) {
			break
		}
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return nil, err
		}
	}
	if dst == nil {
		// An empty payload is kept as an empty, not a nil, slice.
		return []byte{}, nil
	}
	return dst[:len(dst):len(dst)], nil
}
