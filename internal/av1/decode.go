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

// Image is the AV1 image item data of an AVIF image (AVIF, Section 2.1)
// as ParseImage parses it: its sequence header and the header of the
// frame that is the item's image.
type Image struct {
	Sequence *SequenceHeader
	Header   *FrameHeader
	frame    Frame
}

// ParseImage parses the AV1 image item data, data, which AVIF Section
// 2.1 requires to be identical to an AV1 sample marked as 'sync': a
// temporal unit with a sequence header before the first frame header,
// whose first frame is a key frame with show_frame set (AV1-ISOBMFF,
// Section 2.4). That frame is the item's image. A sync sample may hold
// more frames after it, which never change a frame decoded before them,
// so ParseImage reads none of the OBUs after the first frame and its
// tiles: a frame header of a few bytes, such as one with
// show_existing_frame, would otherwise take more than a kilobyte to
// parse and keep, whatever the size of the frame.
//
// It splits data as ParseTemporalUnit does, up to the end of the first
// frame, and returns a FormatError for data without a sequence header
// or a frame, or whose first frame is not a shown key frame. It also returns the UnsupportedError that
// Image.Decode would return for a frame other than 8-bit or 10-bit
// 4:2:0 or monochrome, or of more than maxFrameSamples luma samples, so
// that a caller learns of it before anything is allocated for the
// frame. The tiles alias data.
func ParseImage(data []byte) (*Image, error) {
	var refs refState
	tu, err := parseTemporalUnit(data, nil, &refs, true)
	if err != nil {
		return nil, err
	}
	if tu.Sequence == nil {
		return nil, FormatError("AV1 image item data without a sequence header")
	}
	if len(tu.Frames) == 0 {
		return nil, FormatError("AV1 image item data without a frame")
	}
	fr := tu.Frames[0]
	if h := fr.Header; h.ShowExistingFrame || h.FrameType != KeyFrame || !h.ShowFrame {
		return nil, FormatError("AV1 image item data that does not start with a shown key frame")
	}
	if err := checkDecodable(tu.Sequence, fr.Header, maxFrameSamples); err != nil {
		return nil, err
	}
	return &Image{Sequence: tu.Sequence, Header: fr.Header, frame: fr}, nil
}

// Decode decodes the frame of m with the decoding process of Section 7,
// and returns its samples at the bit depth of the frame, of
// UpscaledWidth × FrameHeight luma samples, as the output process of
// Section 7.18 outputs them, with film grain added if the frame applies
// it. The tiles are decoded in up to GOMAXPROCS goroutines, and the
// samples are the same whatever their number.
//
// Decode allocates at most 24 bytes for each luma sample of the frame
// with its sides rounded up to multiples of 128, the largest
// superblock, and 512 KiB more, for tables and the buffers of a row or a
// column of superblocks, whatever coding tools the frame uses, besides
// the scratch space of each goroutine more than one that decodes tiles.
func (m *Image) Decode() (*ycbcr.Planes, error) {
	d := streamDecoder{seq: m.Sequence}
	return d.decode(&m.frame)
}

// Stream decodes the temporal units of an AV1 bitstream in order, as
// the decoding process of Section 7 does, such as the samples of an AV1
// track (AV1-ISOBMFF, Section 2.4): frames of the Main profile that Decode
// decodes, intra or inter, shown or not, and frames shown again with
// show_existing_frame, with the reference frames that the reference frame
// update and loading processes of Sections 7.20 and 7.21 keep between
// them. Its zero value decodes a stream from its start, which must be a
// temporal unit with a sequence header and a key frame.
//
// It keeps up to eight reference frames, each of the samples of its
// frame, two bytes for each, and what Section 7.20 saves with them, at
// most 4 bytes for each luma sample of the frame with its sides rounded
// up to multiples of 128 and 32 KiB more, and decodes each frame as
// Decode does, allocating at most what Decode allocates for it.
type Stream struct {
	d streamDecoder
}

// Decode decodes the next temporal unit, data, whose OBUs are in the low
// overhead bitstream format of Section 5.2, and returns the frames that
// the output process of Section 7.18 outputs for it, in order, with film
// grain added where their parameters apply it. The frames may share
// their samples with the reference frames, and with frames that Decode
// returned before, and must not be changed. A frame of a bit depth, a
// subsampling or a size that Decode does not decode, or a tile list OBU,
// returns an UnsupportedError that names it, and a stream that breaks a
// requirement of the reference frames a FormatError; after an error,
// what s decodes is unspecified.
func (s *Stream) Decode(data []byte) ([]*ycbcr.Planes, error) {
	return s.d.decodeTemporalUnit(data)
}

// DecodeSample decodes the next temporal unit, data, as Decode does, and
// returns the one frame that it outputs, as AV1-ISOBMFF Section 2.4
// requires of a sample of an AV1 track, a temporal unit of which one
// frame is presented. A unit whose frame headers show no frame returns a
// FormatError, and one whose headers show more than one an
// UnsupportedError, once its headers are parsed and before any of its
// tiles is decoded, so that decoding a unit outputs, and holds, no more
// than one frame however many frame headers it repeats.
func (s *Stream) DecodeSample(data []byte) (*ycbcr.Planes, error) {
	out, err := s.d.decodeUnit(data, true)
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// Sequence returns the sequence header in force, that of the last
// temporal unit that had one, or nil before the first.
func (s *Stream) Sequence() *SequenceHeader {
	return s.d.seq
}

// checkDecodable returns the UnsupportedError of a frame hdr of the
// sequence seq that streamDecoder does not decode: one other than 8-bit
// or 10-bit 4:2:0 or monochrome, or of more than samples luma samples.
func checkDecodable(seq *SequenceHeader, hdr *FrameHeader, samples uint64) error {
	cc := &seq.ColorConfig
	if cc.BitDepth > 10 || !cc.MonoChrome && (!cc.SubsamplingX || !cc.SubsamplingY) {
		return UnsupportedError("frame other than 8-bit or 10-bit 4:2:0 or monochrome")
	}
	if uint64(hdr.UpscaledWidth)*uint64(hdr.FrameHeight) > samples {
		return UnsupportedError("frame of more luma samples than the decoder decodes")
	}
	return nil
}
