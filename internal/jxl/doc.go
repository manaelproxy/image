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

// Package jxl reads the codestream of JPEG XL. It reads the headers at the
// start of a codestream: the image dimensions, the image metadata, with
// the colour encoding, the extra channels, tone mapping and the preview
// and animation headers, the custom transform data and an embedded ICC
// profile. It then reads the header and the table of contents of each
// frame, and returns the byte range of each section of the frame, for the
// decoders of its groups. It decodes the entropy-coded streams that the
// ICC profile and a permuted table of contents are, with the entropy
// decoder that the decoders of the sections will share, and writes them
// with the entropy encoder that the image encoders will share. It decodes
// the channels of a Modular frame, from all of its sections, and undoes
// its transforms. It decodes the LF image, the metadata of the blocks and
// the quantised HF coefficients of a VarDCT frame, and reconstructs its
// colour channels from them. It decodes a still image of a single frame,
// Modular or VarDCT, with the LF frames that code its LF image, to its
// samples, with the restoration filters that the frame asks for and the
// colour of an XYB image converted to its colour encoding. It encodes
// the channels of an image of any size that level 5 allows as a lossless
// Modular frame, in groups, with the RCT and palettes that make each
// smallest, and writes an image.Image as such a frame in a file. It
// encodes an image.Image lossily as an XYB VarDCT frame, at a quality from
// 1 to 100, with its alpha coded losslessly in Modular. It recompresses a
// JPEG file losslessly, as a VarDCT frame of its coefficients and the
// data from which a decoder writes the file again, and writes such a JPEG
// file again from a JPEG XL file.
//
// ISO/IEC 18181-1, which specifies the codestream, is not used, for the
// reason CONTRIBUTING.md gives. The package follows the article by Sneyers
// et al., "The JPEG XL Image Coding System" (arXiv 2506.05987, 2025),
// cited by section, for what the headers are and the field types they are
// built from, and libjxl for the coding of each field, its default and the
// checks that its decoder makes, cited by file and function. Where the
// package departs from libjxl's decoder, the comment on the check says so.
//
// # Headers
//
// A codestream starts with the signature 0xff 0x0a and then, as fields of
// a bit stream read least significant bit first (Sneyers et al. 2025,
// Section 3.1), the SizeHeader, the ImageMetadata, the
// CustomTransformData, an entropy-coded ICC profile if the colour
// encoding wants one, and zero bits up to a byte boundary, where the first frame starts.
// Fields are fixed-width integers, Bool, U32, U64, F16 and Enum, grouped
// into bundles, most of which begin with an all_default bit that stands
// for every field taking its default. ImageMetadata ends with extensions,
// of which none are defined: they are skipped by the lengths that precede
// them.
//
// ParseHeaders takes untrusted input. A header that is malformed returns
// a FormatError, one that ends early io.ErrUnexpectedEOF, and a valid one
// outside the scope of the package an UnsupportedError:
//
//   - Enum values outside those defined, an F16 that is an infinity or a
//     NaN, extension lengths whose sum overflows, and non-zero padding
//     are malformed.
//   - Bit depths are those that Section 4.1.4 allows: an integer of at
//     most 31 bits, or a floating-point number of 2 to 8 exponent bits
//     and 2 to 23 mantissa bits. An extra channel is subsampled by at most
//     8. Tone mapping has a positive intensity target, min_nits between 0
//     and it, and a non-negative linear_below, at most 1 when relative.
//   - A colour encoding without an ICC profile has a known colour space
//     and transfer function, a gamma from 1/8192 to 1, and a rendering
//     intent of perceptual for XYB; a custom white point does not have y
//     = 0, and for RGB lies in [0, 1]², and custom primaries are not on a
//     line, since libjxl's decoder cannot make a profile otherwise.
//   - The image dimensions and the number of extra channels are within
//     the limits of the level of the codestream (Section 2.4.6): 2^18 on
//     each side, 2^28 pixels and 4 extra channels for level 5, and 2^30,
//     2^40 and 256 for level 10. They are checked as soon as they are
//     read, in 64 bits, before anything is allocated from them. The other
//     limits of level 5 concern the coded data of frames and are not
//     checked here.
//   - An embedded ICC profile is at most 2^28 bytes, as is the stream that
//     codes it, which must decode to a profile of the size it gives, use
//     every byte of its commands and data, and not decode more than 256
//     bytes for each byte it takes; its first bytes must give sizes that
//     libjxl's decoder accepts. A NonOptional extra channel, whose meaning
//     only its name gives, is unsupported.
//
// Nothing is allocated from a size read from the stream that has not
// been checked: the extra channels are bounded by the level, a name by
// its coding to 1071 bytes, which are checked to be present before they
// are allocated, and the upsampling weights are of fixed numbers. An ICC
// profile grows with what is decoded of it. The bit reader never reads
// past the data, and an extension is skipped only when its bits are
// present.
//
// # Frames
//
// The first frame starts at the end of the headers, and each frame at
// the end of the one before (Sneyers et al. 2025, Section 9.1). A frame
// starts with a FrameHeader (Section 3.2): its type, its mode, its flags,
// its colour transform and chroma subsampling, its upsampling, its passes,
// its crop, how it is blended, its duration, whether it is the last, the
// reference slot it is kept in, its name, the parameters of the
// restoration filters (Section 7.2) and extensions, which are skipped.
// The dimensions of the frame then give its groups and LF groups
// (Sections 2.3.3 and 9.1), and so the number of its sections: LfGlobal,
// each LF group, HfGlobal and each group in each pass, or one section for
// a frame of one group and one pass. The table of contents that follows
// gives the size of each section in bytes (Section 9.1.2), and the
// sections follow it, in the order of the table or in that of an
// entropy-coded permutation before the sizes (Section 9.1.3). The coding
// of each field, its default and the checks on it are those of libjxl's
// FrameHeader, LoopFilter and ReadToc.
//
// ParseFrame takes untrusted input, and returns errors as ParseHeaders
// does:
//
//   - Values outside those defined, a blending alpha channel that does
//     not exist, extra channels upsampled less than the colour channels
//     or by more than 8, downsampling factors that do not decrease or
//     last passes that do not increase, a crop of zero width or height, a
//     preview frame that is not a RegularFrame replacing the whole canvas,
//     a ReferenceOnly frame kept after its colour transform that does not
//     cover the canvas, a Gabor-like kernel that sums to about 0, a
//     non-positive sigma for a Modular frame, chroma subsampling in a
//     VarDCT frame that smooths its LF image, and non-zero padding are
//     malformed.
//   - A frame larger than the level allows the image to be is
//     unsupported, so that it bounds what is allocated for the frame as
//     the image is.
//   - A permutation is a Lehmer code, of which each number must be less
//     than the number of sections not yet placed.
//   - The number of sections follows from the checked dimensions, and the
//     permutation and the sizes are allocated only once the 12 bits that
//     each size takes at least are known to be present. The sections are
//     checked to lie within the codestream as their sizes are added, so
//     that the sum cannot overflow.
//
// ParseFrameHeader reads the frame header and the table of contents as
// ParseFrame does, with the same errors, without the sections, and
// returns the bytes they take and those of the sections, so that a reader
// of a stream can skip each frame without holding it. A FrameScan checks
// the frames that either reads one after another as Decode checks them
// before it decodes any, with the same errors, and counts the pixels that
// decoding them takes, so that such a reader reports them, and the errors
// of the frame headers, without decoding a section. It follows what each
// frame leaves in the reference slots, so that it returns the FormatError
// of a frame blended onto a slot that libjxl's decoder refuses to blend
// onto, and returns an UnsupportedError past 65536 frames. Its Frames
// counts the frames that DecodeFrames returns.
//
// # Entropy coding
//
// An entropy-coded stream (Section 8) starts with its entropy code: LZ77
// parameters, a context map from the contexts of the stream to clusters,
// and for each cluster a configuration of hybrid integer coding and a
// prefix code, signalled as in Brotli (RFC 7932, Sections 3.4 and 3.5),
// or an ANS distribution of 12-bit precision, decoded with an alias
// table. The symbols follow, each a token and raw bits, with LZ77 copies
// from a window of the last 2^20 symbols. Where the article gives no
// detail, the coding follows libjxl's DecodeHistograms, ReadHistogram,
// InitAliasTable, HuffmanDecodingData and ANSSymbolReader.
//
// The entropy decoder takes untrusted input, and records a FormatError
// for a malformed stream:
//
//   - A context map that leaves a cluster without a context or maps to a
//     cluster above 255, LZ77 in the stream of a context map of two
//     contexts or fewer, which ends the recursion of context maps, an
//     invalid hybrid integer configuration, a prefix code or a code length
//     code that does not fill its code space exactly, a repetition of code
//     lengths past the alphabet, a symbol of a simple prefix code outside
//     its alphabet or given twice, an ANS distribution whose counts do not
//     sum to 2^12 or with more tokens than its alphabet, an integer of
//     more than 32 bits, an LZ77 length that overflows 32 bits and a final
//     ANS state other than the initial one are malformed.
//   - A copy reaches back at most as far as the symbols decoded and the
//     window, as in libjxl; a copy from before the first symbol copies
//     zeros.
//   - The clusters are at most 256 and each alphabet is of at most 2^15
//     tokens for prefix codes and 2^8 for ANS, so the tables are bounded
//     by constants of the format, as in libjxl. The window grows with the
//     symbols decoded, up to 2^20 of them, and copies are made a symbol at
//     a time, as the user of the stream asks for symbols.
//
// # Entropy encoding
//
// The encoder writes the streams that the decoder reads, from every
// symbol of a stream and its context at once, and makes the choices that
// the format leaves to it, by the exact size of what it would write
// where it can, counted without writing it, and otherwise by the entropy
// of the tokens: LZ77 copies, found by a
// single greedy pass, if they make the stream smaller; the clusters,
// ranges of the contexts fixed by their indices, as many as make the
// stream smallest; how the context map is written; a hybrid integer
// configuration for each cluster; and prefix codes, of at most 15 bits,
// or ANS distributions, coded from the last token to the first. How
// these choices keep clear of patents is recorded in PATENTS.md and in
// the comments on findCopies, groupContexts and writeANSTokens. It writes
// with them an embedded ICC profile, its tag table and type signatures as
// the commands of the ICC scheme and the rest inserted, and the
// permutation of a table of contents. ReplaceICC and PermuteSections
// write these into a codestream that cjxl wrote, so that libjxl checks
// the encoder before an image encoder exists.
//
// The writers check their arguments and return an error, writing
// nothing, for a stream of no contexts or a symbol outside them, an ICC
// profile of no bytes or of more than 2^28, a permutation that is not one
// of its indices and a section larger than a table of contents codes.
// The streams they write are always ones the decoder reads: an ICC
// profile is read back, and written with a code of 8 bits a byte if the
// decoder would refuse it for decoding more than 256 bytes for each byte
// read.
//
// # Modular
//
// DecodeModular decodes the channels of a Modular frame (Section 5): the
// colour channels, one for a greyscale image that is not XYB encoded and
// three otherwise, and each extra channel. They are coded in the
// Modular stream that LfGlobal ends with, after the LF dequantisation
// factors, together with a global MA tree if the frame has one: a
// header with the parameters of the self-correcting predictor and the
// transforms of the stream, an MA tree of the stream's own if it does
// not use the global one, and the residuals of each channel in turn, row
// by row. For each sample the
// properties of Section 5.2.1 are computed from the samples decoded
// around it, from the errors of the self-correcting predictor and from
// the same position in earlier channels of its size; the tree takes
// them to a leaf, which gives the context of the residual, a predictor
// of Section 5.2.3 and a multiplier and offset of the residual. The
// arithmetic, including where 64-bit values are kept in 32 bits and
// where the self-correcting predictor divides by a table, is that of
// libjxl's DecodeModularChannelMAANS, detail::Predict and
// weighted::State, which a decoder must follow to decode the samples
// that libjxl's encoder coded.
//
// The stream's header lists its transforms (Section 5.1): RCT, which
// decorrelates three channels by one of 42 reversible colour transforms;
// Palette, which replaces channels by an index channel into a
// meta-channel of colours, with the implicit colours and delta entries
// that negative indices and those past the colours refer to, and delta
// entries added to a prediction; and Squeeze, which halves channels into
// averages and residuals, by the steps it gives or by default ones. Each
// changes the list of channels before they are decoded, a palette adding
// its meta-channel first and a squeeze its residuals, and once they are
// decoded the transforms are undone in reverse order, with the integer
// arithmetic of libjxl's InvRCT, InvPalette and InvSqueeze, including
// where 32-bit sums wrap and 64-bit ones are kept in 32 bits. Cloudinary's
// US 11,064,219 B2 claims squeeze, as PATENTS.md records.
//
// A frame of several groups codes its channels in several sections
// (Section 9.1.1), each a Modular stream with an index of its own, which
// property 1 tests, and transforms of its own. LfGlobal codes the
// meta-channels and the channels up to the first that is larger than a
// group; each LF group codes, of that channel and those after it, the
// part of its region of the frame, at their own scale, of those shifted
// by 3 or more both ways; and each group, in each pass (Section 9.2.1),
// the part of its region of those whose smaller shift the pass codes, as
// Passes::GetDownsamplingBracket in libjxl's lib/jxl/frame_header.h
// selects them. A region is clipped to the channel at the right and
// bottom edges. Each section undoes its transforms, and must give back
// the channels of its region, which are then copied into the channels of
// the frame; once every section is decoded, the transforms of LfGlobal
// are undone.
//
// DecodeModular returns an UnsupportedError for a VarDCT frame and one
// with patches, splines or noise: Decode draws the patches, from the
// frames kept before, and the splines, which DecodeModular does not
// render. The decoder takes untrusted input, and
// returns a FormatError for a malformed stream:
//
//   - An MA tree with a property above 255, a predictor above 13, a
//     multiplier of 2^31 or more, a decision that a node above it on the
//     same property leaves one side of unreachable, more than 2047 levels,
//     or more nodes than the limit of libjxl's decoder, one more than
//     1024 plus a sixteenth of the samples of the frame for a global
//     tree and than 1024 plus the samples of the stream for a local one,
//     and at most 2^22 and 2^20, is malformed. So is a stream that asks
//     for a global tree the frame does not have, an LF dequantisation
//     factor below 10^-8 and a final ANS state other than the initial
//     one.
//   - A transform of ID 3, an RCT type above 41 and a palette predictor
//     above 13 are malformed, as are the transforms that libjxl's decoder
//     refuses: one of channels that are not there, that mix
//     meta-channels and channels, or, for RCT and Palette, that differ in
//     size or shift; a squeeze of an empty channel, of one shifted by more
//     than 30, or of meta-channels with residuals after every channel; a
//     shift that leaves a group no column or row of a channel that the
//     groups code; and residuals or a palette that do not fit the
//     channels when the transforms are undone, or channels that are not
//     those of the frame, or of the region of a section, once they are.
//   - A tree grows a node at a time with the symbols decoded, as do the
//     context map of its leaves and its entropy code. The samples of a
//     channel of a stream are allocated when its decoding starts, and are
//     bounded by the group, at most 1024 × 1024, and the channels by the
//     extra channels that the level allows. A section that codes no
//     channel is not read. The channels of the frame that the sections
//     code are allocated once every section has decoded its part of
//     them, so that what is allocated grows with the sections decoded,
//     and is bounded by the size of the frame, which ParseFrame checks
//     against the level. The transforms may add at most the
//     samples of the largest palette that the format codes, 137,727
//     colours, for each channel of the frame, and leave at most 64
//     channels for each channel of the frame and one for each transform,
//     where libjxl's decoder has no bound; the default steps of Squeeze
//     leave at most 57 for each. A residual, a multiplier and an offset
//     can make a sample overflow 32 bits, which then wraps, as in libjxl.
//
// # VarDCT
//
// A VarDCT frame codes its colour channels as the coefficients of
// transforms of variable size (Sneyers et al. 2025, Section 6), and its
// extra channels as Modular channels, in the sections that a Modular
// frame codes them in. DecodeLF decodes what LfGlobal and the LF groups
// code of it. LfGlobal codes, after the LF dequantisation factors, the
// quantiser: a global scale, in units of 2^-16, and the quantisation of
// the LF image; the block context map, which maps the channel, the
// coefficient order, the range of the quantisation and those of the
// quantised LF samples of a block to a context of its HF coefficients
// (Section 6.2); and the colour correlation of the LF image, the ratios
// by which X and B are predicted from Y (Section 6.3); and then the
// global tree and the global Modular stream, which codes the extra
// channels alone (ProcessDCGlobal and DecodeGlobalDCInfo in libjxl's
// lib/jxl/dec_frame.cc).
//
// Each LF group codes its region of up to 256 × 256 blocks of 8 × 8
// pixels in three parts (ModularFrameDecoder::DecodeVarDCTDC and
// DecodeAcMetadata in lib/jxl/dec_modular.cc). The LF image comes first:
// one sample of each of X, Y and B for each block, at their chroma
// subsampling, as a Modular stream that codes Y first, each quantised
// with a step that the LF dequantisation factor of the channel, the
// global scale, the quantisation of the LF image and up to 3 bits of
// extra precision give, to which X and B add Y times their ratio when no
// channel is subsampled (DequantDC in lib/jxl/compressed_dc.cc). The
// Modular channels of the frame that the LF group codes follow, and
// then the metadata of its blocks: the number of varblocks, and a
// Modular stream of the factors of the colour correlation of X and of B
// for each tile of 8 × 8 blocks, the transform type and quantisation of
// each varblock, and the sharpness of the edge-preserving filter for
// each block. A varblock starts at the first block, in raster order,
// that no varblock before it covers. Each stream may use the global tree,
// and has an index of its own, which property 1 tests.
//
// DecodeLF returns an UnsupportedError for a frame with patches, splines
// or noise, as DecodeModular does, and for one whose LF image an LF
// frame codes, which Decode decodes with the LF frame. It takes untrusted
// input, and returns a FormatError for a malformed frame:
//
//   - A block context map with more than 64 combinations of the ranges
//     of the quantisation and of the LF samples, or that maps them to
//     more than 16 contexts, and a colour correlation with a base ratio
//     greater than 4 in magnitude, are malformed, as libjxl's decoder
//     rejects them.
//   - A transform type outside the 27 defined, a varblock of several
//     blocks in a frame that subsamples chroma, one that extends past its
//     LF group or a group of 256 × 256 pixels, or onto a block that
//     another covers, more varblocks than the number coded, and a
//     sharpness outside 0 to 7 are malformed. The factors of the colour
//     correlation are clamped to −128 to 127 and the quantisation of a
//     varblock to 1 to 256, as libjxl clamps them.
//
// What DecodeLF allocates is bounded by the number of blocks of the
// frame, which the level bounds, and nothing is allocated for an LF group
// before its section is decoded: the samples of its streams, 4 bytes
// each, while they are decoded, and then its LF image, the metadata of
// its blocks and its varblocks, at most 43 bytes for each block of 64
// pixels.
//
// DecodeHF decodes what HfGlobal and the groups of each pass code of the
// frame (ProcessACGlobal and ProcessACGroup in lib/jxl/dec_frame.cc).
// HfGlobal codes, first, the quantisation tables, which give a weight to
// each coefficient of each of X, Y and B for each of 17 kinds of
// transform (Sneyers et al. 2025, Section 6.4.1;
// DequantMatrices::Decode in lib/jxl/quant_weights.cc): an all_default
// bit, or for each table the library's, parameters from which the
// weights are computed, or the weights themselves, a denominator and a
// Modular stream of integers that divide it, with an index of its own
// after those of the LF groups. The parameters are distance bands, the
// weights at equal steps of the distance of a coefficient from the
// lowest frequency, between which the weights are interpolated
// geometrically, and, for the tables of 8 × 8 transforms other than the
// DCT, the weights or multipliers of their lowest frequencies. HfGlobal
// then codes the number of sets of histograms, of which each group
// selects one, and, for each pass, the coefficient orders and the entropy
// code of the coefficients, of the contexts of every set.
//
// A coefficient order lists the positions of the coefficients of a
// varblock in the order in which they are coded (Section 6.4.2;
// DecodeCoeffOrders in lib/jxl/coeff_order.cc). The 27 transform types
// share 13 orders, one for each size of varblock, whose coefficients lie
// in a matrix as wide as the wider side of the varblock, in which a
// varblock taller than wide is transposed. The natural order lists the
// lowest frequencies first, one for each block, which the LF image
// gives, and then follows the zig-zag of a square of the wider side,
// keeping its rows at the ratio of the sides. A pass may permute the
// natural order of each channel of any of the 13, as a Lehmer code that
// leaves the lowest frequencies in place, in one stream for the pass.
//
// Each group codes, in each pass, a set of histograms, and then each
// varblock whose first block it holds, in raster order of that block,
// in each channel that codes it, Y, then X, then B (DecodeGroup and
// DecodeACVarBlock in lib/jxl/dec_group.cc). A channel that is
// subsampled codes the varblocks of the blocks at multiples of its
// subsampling. A varblock codes the number of its non-zero coefficients
// and then its coefficients in its coefficient order, from the first
// after the lowest frequencies to the last that is not 0 (Sections 6.4.3
// and 6.4.4). The number is coded in a context of the block context of
// the varblock and of its prediction, the mean of the numbers of the
// blocks to the left and above, each block of a varblock taking its
// share of the number rounded up; each coefficient in a context of the
// block context, of its position and of the non-zero coefficients left,
// each per block, and of whether the coefficient before was 0. The
// coefficients of each pass are shifted left by the shift of the pass
// and added to those of the passes before (Section 9.2.1). The symbols
// of the group end with the final ANS state, and the Modular channels
// of the frame that the group codes in the pass follow them. Once every
// group is decoded, the Modular channels of the frame are complete.
//
// DecodeHF takes untrusted input, and returns a FormatError for a
// malformed frame:
//
//   - A quantisation table of a mode that its kind of transform does not
//     allow, a weight or multiplier of the lowest frequencies smaller
//     than 10^-8 in magnitude, a first distance band or a RAW
//     denominator less than 10^-8, and a RAW weight that is not positive
//     are malformed, as libjxl's decoder rejects them. So is a distance band that falls
//     below 10^-8, and a weight that a table of a transform type of the
//     frame gives that is not between 10^-8 and 10^8, where libjxl's
//     decoder takes a weight that is not a number, which bands that
//     overflow a float32 give.
//   - A Lehmer code of more numbers than the order has after its lowest
//     frequencies, and a number of it not less than the elements left,
//     are malformed. libjxl's decoder adds the lowest frequencies to the
//     count of the numbers in 32 bits, so that a count that comes within
//     them of 2^32 wraps to a short code.
//   - A set of histograms beyond those coded, a number of non-zero
//     coefficients greater than the coefficients of the varblock after
//     the lowest frequencies, or than the coefficients left as they are
//     decoded, and a final ANS state other than the initial one are
//     malformed. So is a coefficient whose sum over the passes does not
//     fit in 32 bits, which libjxl's decoder wraps.
//
// What DecodeHF allocates is bounded by the blocks and the groups of the
// frame, which the level bounds: the coefficient orders of the transform
// types of the frame, and a context map of up to 7,920 bytes for each set
// of histograms, of which there are at most twice the groups, for each
// pass; and the coefficients of a group, 768 bytes for each block of 64
// pixels in a frame that does not subsample chroma, as its section of
// the first pass is decoded. The weights of a RAW quantisation table,
// at most 196,608 of them, are allocated as its stream is decoded.
//
// ReconstructColor turns what DecodeLF and DecodeHF decoded into the
// colour channels of the frame (Sneyers et al. 2025, Section 6;
// FinalizeDC in lib/jxl/dec_frame.cc and DecodeGroupImpl in
// lib/jxl/dec_group.cc). Unless the frame header skips it, it smooths the
// LF image of a frame that does not subsample chroma: each sample moves
// towards the weighted mean of the 3 × 3 samples around it, by a factor
// that falls to 0 as the largest difference of the three channels from
// their means, in steps of their quantisation, grows from half a step to
// three quarters (Section 6.2; AdaptiveDCSmoothing in
// lib/jxl/compressed_dc.cc). It then dequantises the coefficients of
// each varblock: each, moved towards 0 by the quant biases, is
// multiplied by the reciprocal of the weight that the quantisation table
// of its transform type gives it, by the global scale divided by the
// quantisation of the varblock and, for X and B, by the scale of the
// frame header, and X and B add Y times the ratios of the colour
// correlation of their tile (Sections 6.3 and 6.4.1; DequantBlock in
// lib/jxl/dec_group.cc). The lowest frequencies of a varblock of several
// blocks are the DCT of its samples of the LF image, scaled so that the
// mean of each block is its sample (LowestFrequenciesFromDC in
// lib/jxl/dct-inl.h).
//
// The inverse transforms follow libjxl's TransformToPixels in
// lib/jxl/dec_transforms-inl.h, which the article describes in Section
// 6.1. The DCTs of 8 to 256 pixels on a side, square or of sides in the
// ratio 2 or 4, are computed as products of one-dimensional inverse DCTs,
// each by Lee's recursion, with the coefficients of a varblock wider than
// tall transposed. The 8 × 8 transforms other than the DCT split the
// block: DCT2 into three levels of Haar transforms; DCT4 and Identity
// into four parts of 4 × 4, of which DCT4 codes a DCT and Identity the
// difference of each pixel from the mean of its part; DCT4x8 and DCT8x4
// into two halves; and AFV into a 4 × 4 corner coded in a basis of 16 functions
// that libjxl tabulates, the 4 × 4 beside it and the 4 × 8 half across
// from it. The lowest frequencies of the parts of a split block are
// differences of its 2 × 2 lowest coefficients.
//
// ReconstructColor converts the channels to RGB as the colour transform
// of the frame header says (Section 4.2): XYB to linear RGB by the
// inverse of the opsin transform, the default one or that of the custom
// transform data, scaled so that 1 is the white of the intensity target;
// and YCbCr to RGB as JFIF converts it, with the channels that it
// subsamples upsampled first by three quarters of the nearer sample and
// a quarter of the farther (Section 4.2.3). Before it converts them, it
// applies the restoration filters that the frame header asks for, as
// the next section describes. It does not upsample a frame. It returns
// an error for a Modular frame, and a FormatError for a quantisation
// table whose weights are not valid, which DecodeHF rejects first. What
// it allocates is bounded by the blocks of the frame: about 24 bytes for
// each pixel of the frame rounded up to whole blocks, 12 more while the
// restoration filters apply, the LF image twice, 4 bytes for each block
// for the sigma of the edge-preserving filter, and at most about 3 MB
// that do not depend on its size, for the dequantisation matrices of
// the transform types it uses and the coefficients of its largest
// varblock.
//
// # Restoration filters
//
// The restoration filters of a frame (Sneyers et al. 2025, Section 7.2)
// apply to its three colour channels at the size at which the frame codes
// them, after the chroma is upsampled and before the colour transform,
// in the order of the render pipeline of libjxl's decoder: the Gabor-like
// transform, and then one to three iterations of the edge-preserving
// filter. Each stage reads the output of the one before, mirrored at the
// edges of the frame with the edge sample repeated, so the filters cross
// the boundaries of groups.
//
// The Gabor-like transform (Section 7.2.1; GaborishStage in
// lib/jxl/render_pipeline/stage_gaborish.cc) convolves each channel with
// a 3 × 3 kernel of 1 at the centre, the first weight of the frame header
// for the channel beside it and the second at the corners, divided by
// its sum.
//
// The edge-preserving filter (Section 7.2.2; the stages of
// lib/jxl/render_pipeline/stage_epf.cc) replaces each sample by the mean
// of itself and of the samples around it, each weighed by
// max(0, 1 − d · s / sigma), where d is its distance from the sample and
// s a scale. One iteration weighs the four samples beside it by the sum
// of the absolute differences between the plus sign of five samples
// around each and that around the sample; a second then weighs them by
// their own difference; and a third, first of all, weighs the twelve
// samples within a Manhattan distance of 2 by the differences of their
// plus signs. The differences of the three channels are summed, each
// times the channel scale of the frame header, and the same weights
// average the three channels. s is 1.65 times the sigma scale of the
// iteration, times the border multiplier in the first and last row and
// column of an 8 × 8 block. Sigma is that of each 8 × 8 block: in a
// VarDCT frame, the quantisation multiplier of the frame header divided
// by the global scale and the quantisation of the varblock, times the
// factor of the sharpness of the block (ComputeSigma in lib/jxl/epf.cc),
// and in a Modular frame the sigma of the frame header. A block whose
// sigma is less than 0.3 is not filtered. libjxl's decoder ignores the
// zero-flush fields of the frame header, and so does the package.
//
// The filters compute in float32 with the fused multiply-adds of
// libjxl's stages, adding some terms in another order, and so differ
// from libjxl's results by the rounding of float32.
//
// # Patches
//
// A frame with patches (Sneyers et al. 2025, Section 7.1.2) codes a
// dictionary of them first in LfGlobal, which readPatches reads as
// PatchDictionary::Decode in libjxl's lib/jxl/dec_patch_dictionary.cc
// reads it: an entropy-coded stream of 10 contexts, of the number of
// rectangles, and for each its reference slot, its corner, its size, the
// number of patches drawn from it and their positions, the first coded
// as it is and the others as signed offsets from the one before, and
// for each patch a blending of the colour channels and of each extra
// channel: one of 8 modes, the alpha channel that the modes that weigh by
// alpha use, coded only when the image has more than one extra channel,
// and whether they clamp that alpha, or the factor of a multiplication,
// to [0, 1].
//
// The slot must hold a frame kept before its colour transform, and the
// rectangle must lie within that frame and each patch within the frame
// being decoded, at the size at which it codes its channels, rounded up
// to whole blocks for a VarDCT frame; a malformed dictionary is a
// FormatError, as libjxl's decoder rejects it. The rectangles and the
// patches are bounded as libjxl bounds them, by 1024 and a quarter of the
// pixels of the frame, and 4 times that. libjxl bounds their blendings
// by 4 times the patches by a count that doubles once for each rectangle
// and may fall behind them, so that a rectangle of many patches stores
// more; the package returns an UnsupportedError for more blendings than
// that bound. The pixels that the patches draw, clipped to the frame, may be at most 16
// times those of the frame, beyond which readPatches returns an
// UnsupportedError: libjxl draws as many as the bounds of the patches
// allow, each up to the size of the frame, which makes the work of a
// small file grow with the square of the size of the frame, while the
// patches that cjxl writes do not overlap and draw fewer pixels than the
// frame has.
//
// Patches are drawn where the render pipeline of libjxl's decoder draws
// them (PatchDictionaryStage in lib/jxl/render_pipeline/stage_patches.cc,
// added by PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc):
// onto the colour channels once the restoration filters have applied,
// and onto the extra channels once they are upsampled to the size of the
// colour channels, at the size at which the frame codes its colour
// channels, before it upsamples them and before its colour transform. A
// frame whose colour channels are upsampled must upsample every extra
// channel by as much, as libjxl's decoder requires. Each patch is drawn
// in the order of the dictionary, blended as libjxl's PerformBlending in
// lib/jxl/blending.cc blends a pixel, with the modes of blending frames
// and, for each mode that weighs by alpha, one that swaps the patch and
// the frame. The samples of the patch are those of the frame of the slot
// before its colour transform: in XYB, or in YCbCr, as it decoded them.
//
// # Pixels
//
// Decode decodes a still image, whose codestream holds one frame or
// several composited into it, besides a preview frame, which it skips,
// and the LF frames that code the LF images of the frames, to the samples
// of each channel on the canvas of the image, as the render pipeline of
// libjxl's decoder produces them with coalescing, its default
// (PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc). It does
// not apply the orientation of the image metadata, and returns the
// samples in the colour space of the image, with spot colours rendered
// into the colour channels, as that pipeline renders them by default, and
// premultiplied colour left premultiplied. DecodeFrames decodes an
// animation in the same way, and returns each frame that the render
// pipeline shows with coalescing as an image of its own, with its
// duration in ticks: each displayed frame that has a duration or is the
// last, once it and the frames of duration 0 before it, its layers, are
// composited (JxlDecoderProcessCodestream in lib/jxl/decode.cc). Decode
// returns an UnsupportedError for a codestream that shows more than one
// frame.
//
//   - The samples of a channel of integers of at most 16 bits of a
//     lossless Modular frame are those that DecodeModular decodes,
//     clamped to the range of the bit depth (Sneyers et al. 2025, Section
//     4.1.4). libjxl's decoder converts them to floating point, dividing
//     by 2^bits − 1, and back when it writes them, which gives back each
//     integer in the range. Integers of more bits are its floating-point
//     samples, divided in float32 or, when the colour channels have 23
//     bits or more, in float64, and a floating-point sample, which the
//     channel codes as the bits of a number of 2 to 8 bits of exponent
//     and 2 to 23 of mantissa, is converted to binary32 as libjxl's
//     int_to_float converts it.
//   - The colour channels of a VarDCT frame are those that
//     ReconstructColor reconstructs, filtered by the restoration filters.
//     Those of an XYB Modular frame, which codes Y, X and B − Y as
//     integers, are multiplied by the LF dequantisation factors of the
//     frame and filtered (ModularFrameDecoder::ModularImageToDecodedRect
//     in lib/jxl/dec_modular.cc). The extra channels of either are the
//     Modular channels of the frame.
//   - The colour channels of a YCbCr Modular frame, Cb, Y and Cr, are
//     converted to floating point as those of a lossless Modular frame
//     are, Cb and Cr at the chroma subsampling of the frame header, which
//     are upsampled by 2 across, down or both, as ReconstructColor
//     upsamples those of a VarDCT frame, and then filtered and converted
//     to RGB as those of a VarDCT frame are.
//   - A frame whose LF image an LF frame codes (Sneyers et al. 2025,
//     Section 9.1) takes it from the last LF frame of the level above
//     its own, which Decode decodes first, as a Modular or VarDCT frame,
//     to its colour channels at its size, filtered, upsampled and before
//     its colour transform, as libjxl's decoder keeps them; their extra
//     channels are dropped. The LF image is not smoothed, and the blocks
//     take the LF context 0, as libjxl's decoder gives them
//     (InitializePassesSharedState in lib/jxl/passes_state.cc and
//     FinalizeDC in lib/jxl/dec_frame.cc).
//     A frame that uses an LF frame that no frame before it coded is
//     malformed, and one whose LF frame is not of its size in blocks, or
//     that subsamples chroma, is unsupported.
//   - The colour of an XYB image is converted to the colour encoding of
//     its headers, as libjxl's decoder converts it when no colour
//     management system is given (OutputEncodingInfo::SetColorEncoding in
//     lib/jxl/dec_xyb.cc): by the inverse XYB transform to linear sRGB,
//     scaled by 255 over the intensity target; to the primaries and white
//     point of the image by the matrices of their chromaticities and the
//     Bradford adaptation (PrimariesToXYZ and AdaptToXYZD50 in
//     lib/jxl/cms/jxl_cms_internal.h), or, for greyscale, to the
//     luminance of linear sRGB; and then by the transfer function of the
//     image, sRGB, BT.709, DCI, a gamma, linear, PQ or HLG, with the
//     handling of values near and below 0 and above 1 of libjxl's
//     FromLinearStage in lib/jxl/render_pipeline/stage_from_linear.cc.
//     For PQ, linear 1 is the intensity target, scaled to the 10000 cd/m²
//     of a PQ signal of 1 and encoded by the inverse of the PQ EOTF of
//     ITU-R BT.2100, Table 4; for HLG, display light is taken to scene
//     light by the inverse of the HLG OOTF of BT.2100, Table 5, for a
//     display whose nominal peak luminance is the intensity target, with
//     the system gamma of the extended formula of its note 5f, and
//     encoded by the HLG OETF. A pixel whose luminance is at most 0, for
//     which the inverse OOTF is undefined, is taken to black; libjxl
//     takes it close to black at a system gamma above 1, of an intensity
//     target above about 300 cd/m², and multiplies it by a meaningless
//     ratio below, which the package does not reproduce. libjxl
//     approximates the powers and logarithms of sRGB, PQ and HLG by
//     rational polynomials, which the package computes exactly; its PQ
//     polynomials differ from the function by up to 4 × 10^-4 in the
//     signal below an intensity target of 10000 cd/m². A YCbCr image is converted to
//     RGB as JFIF converts it. A greyscale image takes the first of the
//     three channels.
//   - An extra channel coded at a lower resolution is upsampled by 2, 4 or
//     8 with the non-separable filter of Section 7.3, of the weights of
//     the custom transform data or the default ones, which Figure 39 of
//     the article gives rounded and libjxl's lib/jxl/image_metadata.cc
//     exactly. Each output sample is a weighted sum of the 5 × 5 samples
//     around the one it comes from, mirrored at the edges, clamped to the
//     smallest and largest of them, and summed in the order and with the
//     fused multiply-adds of libjxl's UpsamplingStage.
//   - The colour channels of a frame that codes them at a lower
//     resolution, as cjxl --resampling writes them, are upsampled by 2, 4
//     or 8 with the same filter, at the point of decoding where libjxl's
//     render pipeline upsamples them (PassesDecoderState::PreparePipeline
//     in lib/jxl/dec_cache.cc): after the restoration filters, which apply
//     at the resolution at which the channels are coded, and before the
//     colour transform, in Modular and VarDCT frames and in LF frames
//     alike. The channels of a lossless Modular frame are then converted
//     to floating point first, as those of a frame with restoration
//     filters are. An extra channel upsampled by as much as the colour
//     channels is upsampled with them in libjxl, and one upsampled by more
//     before them, which the package does not distinguish, since nothing
//     that it decodes comes between the two.
//   - A frame that is cropped (Section 3.2.4), or that blends a channel
//     by another mode than replacing, is blended onto what the reference
//     slot that it names for the channel holds (Section 9.3.2), or onto
//     zeros where the slot is empty: replacing, adding, alpha blending,
//     premultiplied or not, adding weighted by alpha and multiplying, with
//     the arithmetic of libjxl's PerformBlending, extra channels first,
//     with the alpha before blending. The canvas that the frame does not
//     cover takes the samples of the slot, and the part of the frame off
//     the canvas, which may be larger than the image and start at
//     negative offsets, is dropped. A frame that is not displayed, a
//     ReferenceOnly frame or one of zero duration that is not the last,
//     is only kept.
//   - Each spot colour channel (Section 4.3.6) is rendered into the
//     colour channels of each image returned, in the order of the image
//     metadata, as the alpha of a layer of its colour over the image,
//     times its solidity: a colour sample v becomes m · c + (1 − m) · v,
//     where c is the component of the colour of the extra channel info
//     for the channel, the first, red, for greyscale, and m the spot
//     sample in floating point times the solidity, neither clamped,
//     computed in float32 as libjxl's SpotColorStage in
//     lib/jxl/render_pipeline/stage_spot.cc computes it. The render
//     pipeline mixes them after the frame is blended and kept, into the
//     samples of the colour space of the image, so that the reference
//     slots keep the colour before them; but for an XYB frame that is
//     not blended and not kept after its colour transform, it mixes them
//     into the linear light that the inverse XYB transform gives, before
//     the transfer function, and so does the package. The spot colour
//     channels are returned too, as they are decoded.
//   - A frame that can be referenced, one that is not an LF frame or the
//     last and that has a duration of zero or a slot other than 0, is
//     kept in the slot that it names, of the four, as libjxl's
//     FinalizeFrame keeps it: before its colour transform, at its own
//     size, if its header says so, and otherwise after it, as it is
//     blended onto the canvas, or at its own size if it is not blended.
//     A frame blended onto the colour channels of a frame kept before its
//     colour transform, or onto a slot that holds a frame smaller than
//     the image, is malformed, as libjxl's BlendingStage refuses it. A
//     frame is kept only if a later frame blends onto what it leaves in
//     its slot.
//   - The colour channels of a lossless Modular frame with restoration
//     filters are converted to floating point and filtered as the section
//     above describes, with the sigma of the frame header for every block
//     of the edge-preserving filter. The channel of a greyscale image is
//     filtered as three equal ones, as libjxl's decoder copies it into
//     R, G and B (ModularFrameDecoder::ModularImageToDecodedRect in
//     lib/jxl/dec_modular.cc).
//   - Where libjxl computes in floating point, to reconstruct, filter,
//     convert, upsample, blend or render spot colours, the samples are
//     its results, within the rounding of float32 and of its
//     approximations of powers, and integers of at most 16 bits are
//     rounded from them to the nearest, half to even, as libjxl rounds
//     them into a buffer of 16-bit samples; into one of 8 bits libjxl
//     dithers them, which the package does not. The interop tests find
//     the samples of lossy images within 10^-4 of those of djxl's 16-bit
//     and floating-point output, as a fraction of the range.
//
// The package returns an UnsupportedError for what it cannot decode yet:
// more than 65536 frames, more than one LF frame of a level before the
// frame that uses it, noise, splines whose estimated area exceeds the
// point at which libjxl's decoder warns, and patches that draw more than
// 16 times the pixels of their frame or that hold more blendings than
// libjxl's bound. It returns one too
// for an XYB image whose colour libjxl's decoder converts only with a
// colour management system, which the package does not have: one of an
// ICC profile, of greyscale of another white point than D65, or of
// primaries that do not convert from sRGB.
//
// Decode and DecodeFrames take untrusted input, and return the errors of
// ParseFrame, FrameScan, DecodeModular, DecodeLF and DecodeHF. What they
// allocate and the work they do are bounded by the size of the image, which ParseHeaders checks
// against the level of the codestream, the number of extra channels, and
// the size of each frame, which ParseFrame checks against the level as
// it checks the image, and which may be larger than the image. What each
// frame takes is bounded by the larger of its size and that of the image,
// which FrameScan counts in FramePixels, so that a codestream of a few
// bytes for each frame, or with an image header of a single pixel, can
// take as much as frames of the largest size that the level allows, as
// it does in libjxl's decoder; a caller bounds FramePixels. Decode
// decodes at most one LF frame of each level before each frame, the
// image scaled down by 8 or more on each side, and at most 65536 frames.
// Besides the channels that DecodeModular allocates, 4 bytes for
// each sample of the frame, or what DecodeLF, DecodeHF and
// ReconstructColor allocate for a VarDCT frame, it allocates the samples
// of the image, 2 bytes each for integers of at most 16 bits and 4 for the
// others, and DecodeFrames as many for each frame that it returns. A
// channel that it upsamples or blends takes, in addition, 4
// bytes for each of its samples at the resolution at which it is coded and
// for each sample of the frame on the canvas, and a blended frame 4 bytes
// for each sample of the canvas while it is converted. Each of the four
// reference slots that a later frame blends onto holds 4 bytes for each
// sample of each channel of the frame it keeps, at the size of the image
// or of that frame, until another frame replaces it, and 12 bytes more
// for each pixel of a frame kept before its colour transform that a later
// frame may draw patches from, for its colour channels before that
// transform. The extra channels of a frame with patches take 4 bytes for
// each sample at the size at which the colour channels are coded while
// patches are drawn onto them, and the patch dictionary 12 bytes for each
// of its blendings, at most 16 times 1024 and a quarter of the pixels of
// the frame. The colour channels
// of a frame with restoration filters, of a VarDCT frame and of an XYB
// Modular one take 12 bytes for each pixel of the frame, rounded up to
// whole blocks, and 12 more while they are filtered, and 4 bytes for each
// 8 × 8 block. Those of a frame that upsamples them take these at the
// resolution at which they are coded, and then 4 bytes for each pixel of
// the frame for each channel, which replaces the channel at that
// resolution once it is upsampled. Those of each LF frame are kept, 12
// bytes for each of its pixels, which is a 64th of the pixels of the
// frame below it; the extra
// channels of an LF frame are released once it is decoded, and the
// channels of the frame as each is converted. The work is a fixed amount
// for each sample of the frames and of the canvas, of at most 25
// multiply-adds to upsample one, about 200 additions for each iteration of
// the edge-preserving filter, and the inverse transforms of
// ReconstructColor, and to draw patches, a blending of each sample for
// each of at most 16 times the pixels of the frame. An image of more samples than an int can count on the
// platform, which only a 32-bit platform reaches within a level, is
// unsupported.
//
// # Modular encoding
//
// EncodeModular writes a codestream of the headers it is given and a
// single lossless Modular frame of the channels it is given, which
// DecodeModular returns as they were. It writes the headers with the
// writers that read them back field by field, and refuses headers that
// ParseHeaders does not read back as given. The frame has no colour
// transform, filter or other feature. An image that a group of 128 × 128
// holds is a frame of that single group, whose section, LfGlobal, holds
// the default LF dequantisation factors and the Modular stream that codes
// every channel (Sneyers et al. 2025, Sections 5 and 9.1.1): a group
// header with the transforms applied and the default parameters of the
// self-correcting predictor, an MA tree of the stream's own and the
// residual of each sample, its value less the prediction of the leaf
// that its properties reach, coded with the entropy encoder. The decoder
// and the encoder walk a channel with the same code, predictChannel, so
// that they compute the same properties and predictions.
//
// A larger image is a frame of groups of 256 × 256, or of the size that
// ModularOptions gives, coded in sections as DecodeModular reads them:
// LfGlobal, with the global tree if the frame has one and a stream that
// codes no channel; each LF group, which codes the extra channels
// subsampled by 8; an empty HfGlobal; and each group, which codes the
// rest of its region of the frame, the partial groups at the right and
// bottom edges included. Each is a Modular stream as above, with
// transforms of its own. The encoder counts, for each fixed tree, the
// residuals of the groups whose channels keep the roles that the tree is
// made for, and takes the tree whose code and residuals are estimated to
// be smallest as the global tree, with an entropy code that those groups
// share. They all use it, or none does, whichever makes the sections
// smaller in all, counted exactly, so that no group is given the shared
// code by the statistics of its residuals, for the reason PATENTS.md
// gives. Groups of 256 compress better than a single group of an image
// of several hundred pixels across, because each stream adapts its
// transforms and code to its region.
//
// The transforms of each stream are chosen in transformenc.go by the
// exact size of the stream they give (Section 5.1): for channels in
// colour, one of a fixed set of RCTs or none, compared with the first of
// the fixed trees; for channels of few colours, a palette of their
// colours instead; and then, for each channel whose values leave a
// quarter of its range unused, a palette of those values. A palette lists only the colours or values
// present, in increasing order, with no delta entries, predictor or
// implicit colours. The encoder applies no Squeeze, for the reason
// PATENTS.md gives.
//
// The tree is one of a few fixed in fixedtrees.go, whose decisions and
// predictors depend on the bit depth and on the channels of the stream,
// their sizes and which are the index channels of palettes, and not on
// the samples: the gradient predictor, the self-correcting predictor with
// contexts by its largest error around the sample, and, for channels that
// follow one of their size, the gradient predictor with contexts by the
// error of the channel before at the same position. An index channel has
// a single leaf in each tree, which tests no property, so that the
// context of an index is never chosen by the indices around it, for the
// reason PATENTS.md gives. The encoder counts the exact size of the
// stream with each tree, without writing it, and writes the smallest. It builds no tree from the
// samples, for the reason PATENTS.md gives, and compresses less than
// libjxl's encoder, which does.
//
// The residuals of a channel depend only on its samples, on the part of
// the tree that it reaches and on the channels before it whose
// properties that part tests (Section 5.2.1), so the encoder predicts
// them once while it chooses the transforms and the tree of a stream:
// once for all the fixed trees that give the channel the same part, and
// once for all the transforms tried that leave the channel and those
// channels the same, such as RCTs that give the same channel, or a
// palette of the values of another channel.
//
// The encoder writes integer samples of up to 16 bits, and declares that
// 16-bit buffers are enough for the Modular data when every channel has
// 12 bits or fewer, which a codestream of level 5 must declare
// (VerifyLevelSettings in libjxl's lib/jxl/encode.cc); it returns level
// 10 for a codestream that does not, or that exceeds the other limits of
// level 5 on the headers, which then needs a container with a 'jxll'
// box. It returns an UnsupportedError for an image beyond the size that
// level 5 allows, and for XYB, floating-point samples, previews,
// animations and extensions. The encoder writes a section at a time:
// besides the streams written, which it keeps until the frame is
// complete, it allocates the samples of the channels of one section,
// the channels that each transform tried gives, the residuals of each
// channel so given with each part of the fixed trees that it reaches, 8
// bytes each, which it keeps until it has chosen the stream of the
// section, and the stream of each tree, and for a frame of
// several groups the counts of the residuals of each context of each
// fixed tree. Its work is a fixed amount for each sample, transform
// tried and tree besides that of the entropy encoder: at most 15 RCTs, a
// palette of at most 4,096 colours, and a palette of the values of each
// channel, and in a frame of several groups the residuals of each fixed
// tree, and of the global tree once more, for each group.
//
// # VarDCT encoding
//
// The VarDCT encoder writes XYB VarDCT frames with a deliberately
// restricted set of coding tools, for the reasons PATENTS.md gives:
// every varblock is a DCT8, DCT16, DCT32, DCT16x8, DCT8x16, DCT32x16 or
// DCT16x32 with the one quantisation of the frame, the quantisation
// tables are the defaults, the coefficient orders are sorted by the
// counts of non-zero coefficients of the frame, the colour correlation
// of each tile is fitted by robust least squares, and the frame header
// turns off the Gabor-like transform and the edge-preserving filter,
// leaving the adaptive smoothing of the LF image on. It leaves out the
// other transforms, AFV, those smaller than 8 × 8, the DCT32x8 and
// DCT8x32 and those larger than 32 × 32, an adaptive quantisation field,
// quantisation tables estimated from the image, both filters, noise,
// LF frames and progressive passes: any of them is added only
// after the claims that PATENTS.md lists for it are read again. Splines
// are not encoded, as PATENTS.md records. Without the tools left out,
// most of its files are larger than those of cjxl at its default
// effort at the same SSIM.
//
// EncodeImage and EncodeLossyImage also store repeated content once, in
// a reference-only Modular frame, and draw it back onto the displayed
// frame, as patchenc.go describes, for the reason PATENTS.md gives.
// EncodeModular and the frames of an animation write no patches.
//
// linearToXYB converts linear RGB to XYB as the inverse of xybToLinear
// with the default inverse XYB transform (Sneyers et al. 2025, Section
// 4.2.1).
//
// quantizeHF chooses the varblocks of each area of 32 × 32 pixels, 4 × 4
// blocks, among fixed partitions of it into those types: each quadrant
// as one DCT16, two DCT16x8, two DCT8x16 or four DCT8, or the area as
// one DCT32, two DCT32x16 or two DCT16x32, the one of least squared
// error plus a constant multiple of the bits of its tokens, counted in
// a fixed model, as varblockenc.go describes. forwardDCT takes the DCT of
// each varblock tried, of X, Y and B, the inverse of the decoder's
// (Section 6.1), and lowestFrequenciesToLF the LF samples of its blocks
// from its lowest frequencies, the inverse of the way the decoder
// derives them from the LF image (Section 6.2): for a DCT8, the mean of
// the block. It divides each other coefficient by its step, from the
// default quantisation table of the type, the global scale divided by
// the quantisation and the X and B scales of the frame header, and
// rounds it to the nearest integer, or to 0 if it is less than 0.7 of a
// step, a dead zone that saves the bits of tokens worth less than their
// error, B less the dequantised Y that the default colour correlation
// adds back. Once the varblocks of a tile of 64 × 64 pixels are chosen,
// fitTile fits the ratios of X and of B to the dequantised Y of their HF
// coefficients by least squares, each error counted in steps, the large
// ones weighed down by Huber's loss and the ratios pulled towards the
// defaults by a fixed weight, rounds them to the factors of a byte that
// the HF metadata codes (Section 6.3), and
// quantises X and B again, less the dequantised Y times those ratios,
// which the decoder adds back. It allocates the quantised coefficients
// of the frame, 12 bytes for each pixel rounded up to whole blocks, the
// LF image, 12 bytes for each block, the varblocks tried in an area, 84
// KB, and the coefficients and LF samples of those chosen in a row of
// tiles of a group, 12 bytes for each pixel of the row, at most 0.2 MB.
//
// encodeLF writes LfGlobal, with the default LF dequantisation factors,
// block context map and colour correlation and the quantiser it is
// given, and the section of each LF group: the LF samples, quantised to
// the nearest step, B less the dequantised Y that the default colour
// correlation adds back, as a Modular stream of Y, X and B with the
// fixed tree that makes it smallest and no transforms, and the HF
// metadata, the factors of the colour correlation of each tile, the
// type of each varblock in the raster order of its first block and the
// one quantisation. It allocates the quantised LF image, 12 bytes for
// each block, and the streams of one LF group at a time with each fixed
// tree.
//
// encodeHF writes HfGlobal and the section of each group. HfGlobal holds
// the default quantisation tables, the coefficient orders, one set of
// histograms and one entropy code that every group shares, whose
// contexts the entropy encoder clusters in fixed ranges of their
// indices. Each group codes each varblock, Y, X and B in turn, as the
// number of its non-zero coefficients and then its coefficients in the
// coefficient order of its type and channel up to the last non-zero one,
// in the contexts that the format defines (Section 6.4.4). It allocates
// the symbols of one group at a time.
//
// The coefficient orders are counted from the quantised coefficients of
// the frame, once every varblock is chosen (Section 6.4.2): for each
// channel of each order that a varblock uses, the positions after the
// lowest frequencies are sorted by the number of varblocks in which the
// coefficient at that position is not 0, most often first, and those of
// the same number keep the natural order. A permutation is kept only if
// the zero coefficients that it saves before the last non-zero one of
// each varblock, at the bits that the model of the varblocks counts for
// each, come to more than twice an estimate of the bits of its Lehmer
// code; otherwise the channel keeps the natural order. HfGlobal codes the
// permutations kept, in one stream of Lehmer codes. Varblocks are chosen
// with a model of the bits of the natural order, before the orders are
// known.
//
// writeVarDCTFrame writes the frame header, the table of contents and
// the sections of encodeLF and encodeHF, a complete XYB VarDCT frame,
// with its extra channels, each of the size of the frame, coded
// losslessly by the Modular encoder, as it codes them in a Modular frame
// of the same groups, of 256 × 256: in the global stream at the end of
// LfGlobal for a frame of one group, and otherwise in a stream of each
// group after its HF coefficients, with or without the global tree of the
// frame, which LfGlobal codes (Sneyers et al. 2025, Section 9.1.1).
//
// # Image encoding
//
// EncodeImage converts an image.Image to the headers and channels that
// EncodeModular takes, and writes the codestream as a file: bare at level
// 5, and in a container with a 'jxll' box at level 10, which an image of
// 16 bits needs, since its Modular buffers do not fit 16 bits. The
// headers describe sRGB, which image/color assumes, and the bounds of the
// image are moved to the origin. The encoder reads the pixels once, into
// four channels of 16 bits, and then chooses from them: greyscale when
// every pixel is grey, an alpha channel when a pixel is not opaque, and 8
// bits when every sample is an 8-bit one multiplied by 257, so that a
// decoder returns the samples of the pixels as they were. Colour that the
// image does not multiply by alpha, as an *image.NRGBA does, is coded with
// alpha that is not associated with it, the colour of fully transparent
// pixels included; colour that it does, as an *image.RGBA does, is coded
// as it is, with associated alpha (Sneyers et al. 2025, Section 4.3.1),
// rather than divided by alpha, which would round it or need 16 bits.
// The conversion allocates 16 bytes for each pixel, the channels that
// EncodeModular is given, and returns an UnsupportedError for an image
// beyond the size that level 5 allows or of more bytes than an int
// counts. EncodeImageCodestream returns the codestream and its level
// without the container, and embeds an ICC profile that it is given as
// the colour encoding of the headers in place of sRGB; the image is then
// coded in greyscale exactly when its colour model is color.GrayModel or
// color.Gray16Model, so that the profile matches the colour space coded.
// EncodeLossyImageCodestream does the same for EncodeLossyImage, without
// a profile.
//
// # Lossy image encoding
//
// EncodeLossyImage reads an image.Image as EncodeImage reads it, and
// codes its colour lossily as an XYB VarDCT frame, at a quality from 1 to
// 100, 75 by default, clamped as image/jpeg clamps it. The headers
// describe sRGB, or greyscale sRGB, with the bit depth, 8 or 16, that
// EncodeImage would choose, which a decoder takes for its output, the
// default intensity target and inverse XYB transform, and the image as
// XYB encoded. The colour of each pixel, read in 16 bits, is converted to
// linear RGB through the inverse of the transfer function of sRGB, and
// then to XYB; the colour of a fully transparent pixel is coded as the
// image holds it, and colour multiplied by an associated alpha as it is.
// An alpha channel, when a pixel is not opaque, is coded losslessly as
// writeVarDCTFrame codes extra channels, so that it decodes exactly. The
// file is bare at level 5, and in a container at level 10 only for a
// 16-bit alpha channel, whose Modular buffers do not fit 16 bits; the LF
// image fits them at every quality.
//
// qualityQuantizer maps the quality to a distance as libjxl maps that of
// cjxl -q, and the distance to the global scale, the LF quantisation and
// the one quantisation of the varblocks: the steps of the HF
// coefficients scale with the distance, and those of the LF image with
// a power of it below 1, since an error of the LF image spreads over a
// whole block. As the quality falls, no step falls, so that the file
// does not grow; its error grows too, but for the rounding of a
// coefficient that a coarser step may bring nearer by chance.
//
// The encoder allocates 16 bytes for each pixel for the channels that
// EncodeImage converts, 12 for the linear RGB, which it converts to XYB
// in place, and 12 for the quantised HF coefficients, besides what the
// sections written take.
//
// # JPEG recompression
//
// RecompressJPEG writes a JPEG file that jpegdata.Decode parsed as a JPEG
// XL file from which a decoder writes the JPEG file again byte for byte
// (Sneyers et al. 2025, Sections 1.1.13 and 2.4.3). The codestream holds
// one VarDCT frame of the quantised DCT coefficients of the JPEG file,
// laid out as libjxl's encoder lays it out, since its decoder writes the
// JPEG file from it: YCbCr, or RGB for a file that libjxl's encoder takes
// as RGB, without XYB, in 8 bits, with the chroma subsampling of the
// file (Sections 4.2.2 and 4.2.3); a greyscale file codes its one
// component as Y, and 0 in X and B. Every varblock is a DCT8 of
// quantisation 1 (Sections 6.3.2 and 6.3.3), the global scale is that of
// the denominator and the LF quantisation 1, so that each step is that
// of the quantisation tables of the file, which HfGlobal codes as a RAW
// table of DCT8 with the denominator 1/2040 (Section 6.4.1), each
// transposed, as JPEG XL transposes the DCT. The DC coefficients are the
// LF image, offset by 1024 divided by their step in an RGB frame, and the
// AC coefficients the HF coefficients, transposed. LfGlobal codes the
// steps of the DC coefficients as LF dequantisation factors, in binary16
// with the bits beyond its precision dropped as libjxl's encoder drops
// them, and a colour correlation of 0 written out, since libjxl's
// decoder takes the default to predict B from Y in any frame, which its
// decoder of a JPEG file rejects. The frame smooths the LF image of a
// file of 4:4:4 only, and has no restoration filter.
//
// The encoder chooses nothing that would change the coefficients, and
// codes them as the VarDCT encoder does, with a fixed block context map
// of one context for each channel that codes a component, and one for a
// greyscale file, rather than the default, which shares one between X
// and B. It leaves out what cjxl chooses from the statistics of the file:
// thresholds of the LF image in the block context map, and the
// prediction of the chroma from Y in each tile of a file of 4:4:4, which
// libjxl's decoder adds in floating point when it decodes the samples,
// so that they differ from those of the JPEG file. The LF image is coded
// with the fixed tree that makes it smallest.
//
// The reconstruction data of the 'jbrd' box are the fields of libjxl's
// JPEGData, in the order and the codings of JPEGData::VisitFields in
// lib/jxl/jpeg/jpeg_data.cc: the markers, how each APPn segment is
// marked and the sizes of the APPn and COM segments, the quantisation and
// Huffman tables, the components and the scans, what writes the coded
// data of each scan again as the file has it, and the sizes of the bytes
// between segments and after EOI. A Brotli stream of the bytes that
// neither the fields nor the codestream hold follows, the APPn segments
// of no known kind, the COM segments, the bytes between segments and
// those after EOI, in uncompressed meta-blocks (RFC 7932, Section 9.2),
// which a Brotli decoder reads without the encoder needing a compressor.
// The APPn segments of the ICC profile, chunks 1 to n of n in order, are
// marked so that a decoder writes them from the ICC profile of the
// codestream, which is that of the image; the first Exif and the first
// XMP that hold more than their tag go in 'Exif' and 'xml ' boxes,
// uncompressed, from which a decoder writes their segments, and the
// orientation of the Exif is that of the image, as libjxl's encoder
// reads it.
//
// RecompressJPEG returns an UnsupportedError for a file that it cannot
// recompress, or that cjxl --lossless_jpeg=1 rejects or recompresses to a
// file that libjxl's decoder does not write again: one of other than 1
// or 3 components, of sampling factors that no chroma subsampling gives,
// an RGB file of sampling factors other than 1×1, quantisation tables
// of which no component uses one that is not the copy of the one before
// it, or whose ratio of Y to another channel at a position is 256 or
// more, a DC coefficient beyond ±2047, an ICC profile in chunks out of
// order, of a colour space other than RGB or grey, or empty, and a file
// beyond the limits of the fields of the reconstruction data. A file that image/jpeg
// writes of a greyscale image is one of these, as it holds the table of
// chroma, which no component uses.
//
// On the 127 JPEG files that the interop tests recompress, those that
// image/jpeg and djxl with libjpeg and with sjpeg write of the corpus
// images and those of the recompressed JPEG files of the conformance
// suite, the files that RecompressJPEG writes are 86.2% of the size of
// the JPEG files in all, and those of cjxl --lossless_jpeg=1 at its
// default effort 84.0%: they are 2.7% larger than cjxl's.
//
// The encoder allocates the HF coefficients of the frame, 4 bytes for
// each coefficient of each channel, the X and B of a greyscale file
// included, the LF image, 12 bytes for each block, the reconstruction
// data, as large as the segments, the bytes between them and after EOI
// that it holds, and the codestream, besides the symbols of one group at
// a time that the VarDCT encoder allocates.
//
// # JPEG reconstruction
//
// ReconstructJPEG writes the JPEG file that a JPEG XL file of a 'jbrd'
// box recompressed, byte for byte as libjxl's decoder writes it, whether
// RecompressJPEG or cjxl --lossless_jpeg=1 wrote the file. It reads the
// fields of the reconstruction data with the checks that libjxl's reader
// makes (JPEGData::VisitFields in lib/jxl/jpeg/jpeg_data.cc), and
// decompresses their Brotli stream with internal/brotli to exactly the
// bytes that the fields declare (DecodeJPEGData in
// lib/jxl/jpeg/dec_jpeg_data.cc). It decodes the LF and HF of the one
// VarDCT frame of the codestream, without dequantising them, and takes
// each component from the channel that codes it, as the decoder of
// libjxl does when it decodes to a JPEG file (FrameDecoder in
// lib/jxl/dec_frame.cc and DecodeGroupImpl in lib/jxl/dec_group.cc): the
// DC coefficients from the quantised LF image, less 1024 divided by
// their step in an RGB frame and clamped to ±2047, the AC coefficients
// from the HF coefficients, transposed, and in a frame of 4:4:4 those of
// X and B with Y times the factor of their tile added, in the fixed
// point of 11 fractional bits that libjxl's decoder uses, which is how
// cjxl predicts the chroma from luma. The values of each quantisation
// table are those of the RAW table of DCT8 of the channel of a component
// that uses it, transposed. It writes the APPn segments of the ICC
// profile from the profile of the codestream, and those of the Exif and
// the XMP from the first 'Exif' and 'xml ' boxes, decompressed from a
// 'brob' box, and the file with jpegdata.Encode.
//
// It returns an UnsupportedError for a file without a 'jbrd' box, and
// for reconstruction data of an ICC profile in an image that has none,
// from which libjxl's decoder writes the profile that it makes of the
// colour encoding. It returns a FormatError for reconstruction data that
// libjxl's reader rejects, or that describe a file that jpegdata.Encode
// cannot write, and for a file whose codestream cannot be the one that
// they describe: a codestream of other than one frame, besides a
// preview; a frame that is not VarDCT, that is XYB, upsampled, cropped
// or of an LF frame, or larger than 65535 pixels in either direction; a
// colour correlation other than the factors of the tiles, written out; a
// quantisation table of DCT8 that is not RAW of the denominator 1/2040
// and of weights below 65536; a varblock other than DCT8; two channels
// that give one quantisation table different values; and a DCT
// coefficient beyond ±4095. libjxl's decoder takes a frame that is
// cropped, upsampled or of an LF frame as a JPEG file of the size of the
// frame, which no file of cjxl has. Missing 'Exif' or 'xml ' boxes,
// boxes or segments of sizes that differ, and more than one Exif or XMP
// return a FormatError too. A FormatError that jpegdata.Encode finds may
// follow part of the file written.
//
// Beyond what ParseHeaders, ParseFrame, DecodeLF and DecodeHF allocate,
// ReconstructJPEG allocates for the fields of the reconstruction data as
// they are read, for the bytes of their Brotli stream at most as many as
// the fields declare, at most 64 KiB for each of at most 16,384 segments
// and runs of bytes between segments and 4,260,096 bytes after EOI, for
// a decompressed 'brob' box at most the size of its segment, 128 bytes
// for each block of each component, and 12 for each block of the
// quantised LF image, which it keeps.
package jxl
