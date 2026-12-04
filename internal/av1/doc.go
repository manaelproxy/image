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

// Package av1 implements the bitstream primitives of the AV1 Bitstream
// & Decoding Process Specification that an AV1 still-image decoder and
// encoder share: the bit-level descriptors, the OBU framing, the
// sequence header, the frame header, the tile groups,
// the symbol decoder and encoder with the adaptation of their CDFs, and
// the inverse transforms with forward transforms that match them. On
// them it builds the tile syntax of intra frames and of inter frames
// whose blocks are intra or predicted by a translation from one
// reference frame, the intra and inter prediction processes, the
// dequantization and reconstruction, the loop filter, CDEF, the
// upscaling of superres and loop restoration, the film grain synthesis
// of the output process, the reference frames that a stream keeps
// between its frames, and a still-image encoder.
//
// The package is internal: the AVIF decoder and encoder build on it, and
// nothing here is part of the module's public API. It exports the
// headers and the OBU framing, which the container code also needs, and
// keeps the symbol coder and the transforms, which only the tile syntax
// and the reconstruction use, unexported.
//
// # Bitstream
//
// The descriptors of Section 4.10 that appear directly in the bitstream
// are read and written most significant bit first (Section 8.1).
// ReadOBU and AppendOBU read and write open_bitstream_unit() (Section
// 5.3), and ParseTemporalUnit splits the OBUs of a temporal unit into
// frames and their tiles, at the first operating point, as an AV1 image
// item holds them (AVIF, Section 2.1).
//
// ParseSequenceHeader reads sequence_header_obu() (Section 5.5), and
// ParseFrameHeader reads frame_header_obu() (Section 5.9) for a key
// frame, an intra-only frame or show_existing_frame. Each checks the
// requirements of bitstream conformance of Section 6 that the header can
// be checked against on its own, and the trailing bits of Section 5.3.4.
//
// An inter or a switch frame reads the state of the reference frames, so
// ParseFrameHeader and ParseTemporalUnit, which parse a header on its
// own, return an UnsupportedError for it. refState is that state, which
// depends on the frame headers alone: what the reference frame update
// process of Section 7.20 saves of each frame's header, RefValid, and
// PrevFrameID. The parser reads the headers of a stream against it, in
// order, and saves each frame into it, so that the headers of a temporal
// unit are parsed before any of its tiles is decoded. With it, the
// parser reads the syntax that only an inter or a switch frame codes:
// ref_frame_idx, as coded or as the set frame refs process of Section
// 7.8 computes it, frame_size_with_refs() (Section 5.9.7), the
// interpolation filter, the order hints of the reference frames,
// frame_reference_mode(), skip_mode_params(), allow_warped_motion and
// global_motion_params() (Sections 5.9.22 to 5.9.29), and loads from the
// frame of primary_ref_frame what load_previous() loads: the global
// motion parameters that it codes its own against, and the loop filter
// deltas and segmentation features that it keeps unless it codes them.
// It loads the film grain parameters of load_grain_params() too, of the
// frame that show_existing_frame shows and of film_grain_params_ref_idx
// for a frame without update_grain. It checks the requirements of
// Section 6.8 that involve the reference frames: RefValid, the frame ids
// of mark_ref_frames() and expectedFrameId, the frames that
// show_existing_frame may show, the order of LAST_FRAME and GOLDEN_FRAME
// that the set frame refs process requires, the format and the size of
// each reference frame of an inter frame, and film_grain_params_ref_idx.
//
// AppendSequenceHeader and AppendFrameHeader write the same headers, and
// check what they write by reading it back, so that only a header that
// the parser returns can be written; where the syntax allows several
// codings of a header, they write the shortest. AppendFrameHeader writes
// key frames and intra-only frames; the tests write inter and switch
// frames against a refState with the same writer, which codes their
// syntax relative to the reference frames as the parser reads it.
// AppendTileGroup writes tile_group_obu() around the data of the tiles.
// An encoder needs no more: a still image is one shown key frame, which
// a reduced still picture header allows.
//
// # Symbol coding
//
// symbolDecoder is the symbol decoder of Section 8.2: init_symbol(),
// read_symbol() with the CDF adaptation of Section 8.2.6, read_bool(),
// read_literal(), NS(n) and exit_symbol(), over the data of one tile. It
// follows the specification's arithmetic: SymbolValue and SymbolRange,
// with the bits read 15 at the start and then as renormalization needs
// them, and zeros once SymbolMaxBits runs out.
//
// The specification defines no encoder. symbolEncoder is derived from
// the decoding process: it narrows the same intervals, computed with the
// same expression, keeps their lower end with the carries that adding to
// it causes, and ends a tile with the padding that exit_symbol() checks.
// Its output is verified by decoding it.
//
// The saved CDFs of exit_symbol() and frame_end_update_cdf() are left
// to the decoder, since the encoder's frames disable the frame end
// update.
//
// # Tile syntax and prediction
//
// tileCoder codes decode_tile() and the syntax below it (Section 5.11)
// in either direction, with one implementation: it reads each symbol,
// or writes the value that the encoder chooses, with the default CDFs of
// Section 9.4 and the contexts of Section 8.3.2. Both directions
// reconstruct the frame as the decoding process does, so that the
// encoder predicts from the samples the decoder will hold, and the
// decoder (#10) can extend the reading direction rather than repeat the
// syntax. The encoder's search runs it in a third way, which takes the
// values as writing does but adds the cost of each symbol to a count
// of bits rather than writing it. It codes partitions, segment_id,
// skip, the deltas of the quantizer index and the loop filter levels,
// the luma and chroma modes and their angle deltas, the alphas of
// chroma from luma, filter intra, palettes and intra block copy, and
// the transform sizes of read_block_tx_size() (Section 5.11.16), with
// which it splits each block into its transform blocks, those of a
// block that uses intra block copy in the order of transform_tree()
// (Section 5.11.36); it predicts each transform block with the intra
// prediction process of Section 7.11.2, with the intra edge filter when
// the sequence header enables it, and the predict chroma from luma
// process of Section 7.11.5, and codes its coefficients, coeffs() and transform_type() of
// Sections 5.11.39 and 5.11.47 with the scans of Section 9.2, before the
// reconstruct process of Section 7.12.3 dequantizes them with dc_q() and
// ac_q() of Section 7.12.2, at the quantizer index that the segment and
// the delta q of the block give, and with the quantizer matrix of
// Section 9.5.3 that using_qmatrix and the level of the plane and the
// segment select, and adds their inverse transform to the prediction.
// Encode chooses neither chroma from luma nor filter intra, and enables
// no edge filter, palette, intra block copy, segmentation, delta q,
// quantizer matrices, TX_MODE_SELECT, loop filter, CDEF, superres or
// loop restoration. The tile syntax codes the cdef_idx of read_cdef()
// (Section 5.11.56), and the restoration units of read_lr() and
// read_lr_unit() (Sections 5.11.57 and 5.11.58) at the start of each
// superblock, against the references that each tile starts at
// Wiener_Taps_Mid and Sgrproj_Xqd_Mid.
//
// The tile syntax decodes frames of 8, 10 and 12 bits, in 4:2:0, 4:2:2,
// 4:4:4 and monochrome, those of the Main, High and Professional
// profiles (Annex A.2), by the same processes, which the specification
// defines for every bit depth and subsampling. The bit depth selects
// the column of Dc_Qlookup and Ac_Qlookup (Section 7.12.2), and bounds
// the palette colours, the dequantized coefficients, the intermediate
// ranges of the inverse transforms and the samples that the prediction
// and the reconstruction clip to; at 12 bits it also sets the rounding
// variables InterRound0 and InterRound1 of Section 7.11.3.2, which the
// inter prediction and the Wiener filter use. The subsampling sets the
// size of each chroma block by Subsampled_Size (Section 5.11.38), the
// chroma transform size, the chroma edges of the loop filter, the
// chroma direction of CDEF by Cdef_Uv_Dir for 4:2:2 (Section 7.15.1),
// the restoration units of the chroma planes, and the chroma grain of
// film grain synthesis. The decoder returns the samples as
// ycbcr.Planes at the bit depth and subsampling of the frame, which
// internal/ycbcr converts to the image types of the AVIF decoder, so
// that a 10-bit or 12-bit frame keeps its precision. Encode writes
// 8-bit frames and EncodePlanes 8-bit or 10-bit ones, with the same
// search; the tests also code 10-bit frames with choices of their own,
// to check the decoder against the reference decoder.
//
// The tiles of a frame are decoded in up to GOMAXPROCS goroutines, each
// taking the next tile in order, since they do not depend on each other:
// tile_group_obu() and decode_tile() start the symbol decoder, the CDFs
// and the contexts of each afresh (Sections 5.11.1 and 5.11.2), and
// is_inside() (Section 5.11.51) and is_mv_valid() (Section
// 6.10.25) keep what its contexts, its prediction and its intra block
// copy read inside it. The prediction of intra block copy reads only the
// samples under the taps of its bilinear filter that are not 0, so that
// it reads none of another tile; an inter block of an inter frame reads
// only its reference frame, which nothing writes once it is saved. Each goroutine reuses its coder from
// one tile to the next, and decodes no tile after one found malformed,
// whose error, that of the first in the order of the stream, is returned
// whatever the number of goroutines. The decode frame wrapup process
// filters the frame once every tile is decoded, in the calling
// goroutine. The tiles are decoded in parallel rather than the
// superblocks of a tile, because a superblock reads the CDFs that those
// before it adapt.
//
// The tables of Sections 9.2, 9.3 and 9.5.3 and the default CDFs, those
// of the coefficients for each range of base_q_idx that
// init_coeff_cdfs() selects them by, are copied from the specification,
// and the comment on each gives its name there.
//
// # Filters
//
// Once the last tile of a frame is decoded, the decode frame wrapup
// process of Section 7.4 filters it in a fixed order: the loop filter,
// CDEF, the upscaling of superres and loop restoration. decodeFrame
// runs the tiles and then wrapUp, which applies them: the loop filter
// process of Section 7.14, the CDEF process of Section 7.15, the
// upscaling process of Section 7.16 and the loop restoration process of
// Section 7.17. The tile syntax records LoopfilterTxSizes for the first
// as transform_block() does, in a frame whose loop filter levels are not
// all 0, cdef_idx for the second, and the restoration units for the
// last. The loop filter takes the level of each edge from the segment,
// the delta lf, and the reference frame and the mode of its block,
// filters the edges of transform blocks, but inside a skipped inter
// block only those of its prediction, and filters every vertical edge
// of a plane before any horizontal one, as the process requires. CDEF filters each 8 × 8 block of luma samples that
// is not wholly skipped, and the chroma at the same place, with the
// strengths that the cdef_idx of its 64 × 64 block selects, reading the
// samples that the loop filter leaves and writing a new frame, so that
// no block reads a sample that another has filtered. A frame that uses
// superres is coded FrameWidth samples wide, and the upscaling widens
// each row of the frame that CDEF leaves to UpscaledWidth with the
// 8-tap filters of Upscale_Filter, at the positions that SuperresDenom
// gives, into a new frame; for loop restoration it upscales the frame
// before CDEF too. Loop restoration filters each restoration unit of a
// plane with the Wiener filter of Section 7.17.4 or the self guided
// filter of Section 7.17.2, or leaves it as it is, as its LrType says,
// into a new frame that the decoder returns. It reads the samples that
// CDEF leaves inside the stripe of 64 luma rows that holds each sample,
// and those that the loop filter leaves in the two rows above and below
// it, and works on each part of a plane that lies in one stripe and
// one unit at once, which gives what the process gives block by block.
//
// # Film grain
//
// The output process of Section 7.18 adds film grain to a frame whose
// film_grain_params() sets apply_grain, once the decode frame wrapup
// process has filtered it: frameState.output takes the samples of the
// frame, as the intermediate output preparation process of Section
// 7.18.2 does, and synthesizeGrain applies the film grain synthesis
// process of Section 7.18.3 to a copy of them, so that the frame that
// the reference frame update process saves stays free of grain. The
// specification makes the synthesis part of a conformant decoder's
// output, which is defined to the sample: the random number process,
// the generate grain process with its auto-regressive filter, the
// scaling lookup initialization process and the add noise synthesis
// process of Sections 7.18.3.2 to 7.18.3.5 are written as they are
// specified, with Gaussian_Sequence copied from Section 9.3, for 8 to 12
// bits and every subsampling. The add noise process is specified over
// whole arrays of noise, noiseStripe and noiseImage; synthesizeGrain
// makes the noise of one stripe of 32 luma rows at a time, keeping the
// stripe above for the rows that overlap it, as the note to the process
// allows, and a test checks it against the process as written.
//
// # Reference frames
//
// streamDecoder is the decoding process of Section 7 over the temporal
// units of a stream: key frames and intra-only frames, inter and switch
// frames, shown or not, and frames shown again with
// show_existing_frame. It parses the headers of every frame against its
// refState, and keeps besides what the reference frame update process
// of Section 7.20 saves of the decoding of each of the eight reference
// frames: the samples, with the colour configuration they were decoded
// with, the CDFs that save_cdfs() saves, SavedSegmentIds,
// SavedOrderHints, and SavedRefFrames and SavedMvs, which the motion
// field motion vector storage process of Section 7.19 prepares, kept only
// at the odd rows and columns of mode info units that the projection
// process of Section 7.9.2 reads. OrderHints carries over from frame to
// frame as the specification's variable does: uncompressed_header() sets
// it for an inter frame and resets it for a shown key frame, the
// reference frame loading process loads it, and an intra-only frame, or
// a key frame that is not shown, saves that of the frame before it.
//
// A frame without a primary reference frame starts with the default
// CDFs, and one with it with those that load_cdfs() loads from it, with
// their counts set to 0 (Section 6.8.2). Each tile adapts a copy of
// them; the tile of context_update_tile_id saves those it ends with,
// which frame_end_update_cdf() makes those of the frame (Sections 8.2.4
// and 7.7), unless disable_frame_end_update_cdf is set, and the frame
// saves them in turn. An inter frame also loads PrevSegmentIds, which
// predict its segment ids, from the frame of primary_ref_frame, if it
// is of the same size in mode info units.
//
// A frame is saved into every slot that its refresh_frame_flags
// selects, which share its header and its samples, and free of film
// grain, which the output process of Section 7.18 adds to a copy each
// time the frame is shown, with the parameters saved with it.
// show_existing_frame of a key frame loads it with the reference frame
// loading process of Section 7.21 and saves it into every slot, as its
// refresh_frame_flags is allFrames. RefValid is cleared as
// uncompressed_header() and mark_ref_frames() clear it (Sections 5.9.2
// and 5.9.4), so that a frame marked invalid is neither shown again nor
// predicted from.
//
// The streams that the Argon conformance suite codes start with a key
// frame that is not shown and a temporal unit that shows it, which the
// constraint of Section 7.5 that the first frame header be a shown key
// frame would forbid, so streamDecoder takes any intra frame first: an
// intra frame reads no reference frame, and a slot shows a frame only
// once one has been saved into it. Decoder, built only with the interop
// build tag, is how internal/interop drives it, and HeaderParser parses
// the headers of a stream as it does without decoding any tile.
//
// ParseImage and Image.Decode are what the AVIF decoder drives it with:
// the AV1 image item data of an AVIF image is a sync sample (AVIF,
// Section 2.1), a temporal unit that starts with a shown key frame
// (AV1-ISOBMFF, Section 2.4), and the item's image is that frame, which
// Image.Decode decodes with a streamDecoder of its own. ParseImage
// parses the headers first, so that the caller can check the frame's
// size against the container before any of it is decoded.
//
// # Inter frames
//
// The tile syntax decodes the blocks of an inter frame that are intra,
// as in an intra frame but for the CDF of y_mode, or predicted by a
// translation or a warp from one reference frame, perhaps blended with
// an intra prediction or with predictions from the motion vectors of
// its neighbours, or, with compound prediction, from two: it reads
// inter_frame_mode_info() and the syntax below it (Sections 5.11.18 to
// 5.11.32), with the segment ids that inter_segment_id() predicts from
// the previous frame, the segmentation features that set the reference
// frame, skip and global motion, the motion vector prediction of the
// find MV stack process of Section 7.10.2 from the spatial neighbours,
// the modes from NEARESTMV to NEWMV with drl_mode, the motion vectors
// of read_mv() at each precision, and the interpolation filters, dual
// ones among them. It reads the transform sizes of an inter block with
// read_var_tx_size() (Section 5.11.17) and its transform types from the
// inter transform sets, and predicts it whole with the inter
// prediction process of Section 7.11.3: the motion vector scaling
// process and the block inter prediction process with the filters of
// Subpel_Filters, and in 4:2:0 the chroma of a block narrower or shorter
// than 8 luma samples in parts, with the motion vectors of the blocks
// whose luma it covers, as compute_prediction() does (Section 5.11.33).
// The processes of intra block copy are the same, with the values that
// an intra frame gives them.
//
// A compound block predicts from the two reference frames that
// read_ref_frames() codes, both from LAST_FRAME to GOLDEN_FRAME, both
// from BWDREF_FRAME to ALTREF_FRAME, or one from each, with a compound
// mode from NEAREST_NEARESTMV to NEW_NEWMV, which takes the motion
// vector of each list from a stack of pairs that the find MV stack
// process builds, and adds a difference to those of NEWMV. Skip mode
// predicts so, with NEAREST_NEARESTMV and without a residual, from the
// two reference frames that skip_mode_params() chooses. The inter
// prediction process keeps the two predictions at more precision, with
// the rounding variables of a compound block, and blends them by
// COMPOUND_AVERAGE, or by COMPOUND_DISTANCE with the weights that the
// distance weights process of Section 7.11.3.15 gives from the order
// hints of the reference frames.
//
// A compound block with comp_group_idx blends its two predictions by a
// mask instead, which read_compound_type() (Section 5.11.29) selects:
// COMPOUND_WEDGE, a wedge of the wedge mask process of Section
// 7.11.3.11, whose table of masks for every block size that Wedge_Bits
// gives wedges, sign and wedge_index is built the first time a block
// needs it, or COMPOUND_DIFFWTD, the weights that the difference weight
// mask process of Section 7.11.3.12 derives from how far the two
// predictions differ at each sample. A block that predicts from one
// reference frame may instead blend its prediction with an intra
// prediction of the block, read_interintra_mode() (Section 5.11.28):
// compute_prediction() predicts the block whole with the intra mode of
// interintra_mode first, and the inter prediction blends with it by a
// wedge, or by the weights of the intra mode variant mask process of
// Section 7.11.3.13, which fall away from the edges that the mode
// predicts from. Each blends by the mask blend process of Section
// 7.11.3.14, the chroma of a wedge or a difference weight mask by the
// mask of the luma, subsampled.
//
// A block that predicts from one reference frame without inter-intra
// prediction may use overlapped block motion compensation, which
// read_motion_mode() (Section 5.11.27) codes with use_obmc, or with
// motion_mode where the frame allows local warped motion from the
// reference frame and the find warp samples process of Section 7.10.4
// finds blocks around it that predict from the same reference frame
// alone; neither is read without an inter block above or to the left,
// which the has overlappable candidates process of Section 7.10.3 looks
// for. Such a block of motion_mode OBMC is predicted whole first, and
// the overlapped motion compensation process of Section 7.11.3.9 then
// predicts the top half of it from the motion vector, reference frame
// and filters of each of up to four inter blocks above it, and its left
// half from those of up to four to its left, and blends each prediction
// in by the overlap blending process of Section 7.11.3.10, with weights
// that give the neighbour's prediction less the further a sample is
// from the edge.
//
// A block of motion_mode LOCALWARP, which read_motion_mode() codes with
// motion_mode where the frame allows local warped motion, is predicted
// by an affine
// model fitted to its surroundings: the warp estimation process of
// Section 7.11.3.8 fits LocalWarpParams by least squares to the samples
// that the find warp samples process found, the centres of the blocks
// around it and where their motion vectors move them, with the
// approximate division of the resolve divisor process of Section
// 7.11.3.7, and the setup shear process of Section 7.11.3.6 splits the
// model into a horizontal and a vertical shear, which must be small
// enough for LocalValid to be 1. The block warp process of Section
// 7.11.3.5 then predicts each plane of 8 × 8 samples or more in parts of
// 8 × 8 samples: it projects the centre of each part by the model, and
// filters the reference frame around it with the filters of
// Warped_Filters, across the rows by one shear and down the columns by
// the other. A block of GLOBALMV or GLOBAL_GLOBALMV whose reference
// frame has global motion of ROTZOOM or AFFINE is predicted from that
// reference frame by the block warp process in the same way, with
// gm_params as the model, where the setup shear process finds it valid.
// Global motion warps no block with force_integer_mv, nor from a
// reference frame that is_scaled(), and neither warps a region narrower
// or shorter than 8 samples, which the chroma of a block of 8 luma
// samples is in 4:2:0: such a region, and a block of LOCALWARP whose
// LocalValid is 0, is predicted by the translation of its motion
// vector, which for GLOBALMV is the one that the setup global MV
// process gives.
//
// A reference frame may be of another size than the frame, as
// frame_size_with_refs() and superres let a stream code it (Section
// 5.9.7): the reference frames are saved at UpscaledWidth, and a frame
// that uses superres is predicted at FrameWidth. The motion vector
// scaling process then steps through the reference frame by more or
// less than a sample for each sample predicted, from xScale and yScale,
// which the frame header parser has checked are within the ratios that
// Section 7.11.3.3 allows, and the block inter prediction process clamps
// each position it reads to the reference frame. is_scaled() of Section
// 5.11.27 compares those scales rather than the sizes, and a block that
// predicts from a reference frame that it finds scaled reads use_obmc
// rather than motion_mode and is not predicted by global warped motion.
//
// A frame with use_ref_frame_mvs takes candidates for its motion
// vectors from those of its reference frames too. Before its tiles, the
// motion field estimation process of Section 7.9 projects the motion
// vectors saved with LAST_FRAME, with BWDREF_FRAME, ALTREF2_FRAME and
// ALTREF_FRAME where they come after the frame, and with LAST2_FRAME,
// onto its 8 × 8 grid, and the temporal scan of Section 7.10.2.5 adds
// the projections at and around each block to its motion vector stack
// and sets ZeroMvContext. Each projection writes MotionFieldMvs for
// every reference frame from one saved motion vector and the number of
// frames it covers, so the decoder keeps that motion vector and number
// at each position, and scales it to the reference frame of the block
// when the temporal sample process of Section 7.10.2.6 reads it.
//
// The writing direction codes inter frames too, with every tool that
// the decoder reads, though only the tests write them.
//
// # Encoding
//
// Encode writes an 8-bit 4:2:0 or monochrome image as a still picture:
// a sequence header and one frame OBU, as an AV1 image item holds them,
// with the frame's reconstruction. EncodePlanes writes 8-bit or 10-bit
// 4:2:0 or monochrome planes in the same way, in profile 0 at either
// depth. The quality setting, from 1 to 100, maps onto base_q_idx
// through a fixed table, fitted once so that a setting gives about the
// SSIM that libavif's avifenc gives at the same setting; at 100 the
// frame is lossless and reproduces the image. The table serves both
// depths, as avifenc maps its setting onto the same index at either.
//
// The encoder chooses the partitions, the luma and chroma modes and
// their angle deltas, the transform types and the skip flags by a
// rate-distortion search: each choice is the one, among those tried,
// whose reconstruction has the least squared error against the source
// plus λ times the bits it takes with the default CDFs, λ being
// proportional to the square of the quantizer step. The search codes
// each candidate with the tile syntax itself in a mode that costs the
// symbols rather than writing them, as the decoder would reconstruct
// it, and restores the frame state between candidates, keeping the one
// that the candidate chosen leaves; the writing that follows takes the
// choices it recorded and the reconstruction it left. The levels it
// tries for a transform block are counted from the costs of the
// symbols, computed once, rather than coded, which gives the same count.
// Its bounds are fixed counts of
// candidates, so that the work per sample does not depend on the image,
// and rdChooser documents each with what it trades. Every transform is
// the largest the block allows, and each level is the one whose
// dequantized value is nearest the coefficient. A frame wider than
// MAX_TILE_WIDTH, or larger than MAX_TILE_AREA, is split into the fewest
// uniformly spaced tiles that the limits allow.
//
// The search runs in up to GOMAXPROCS goroutines, or fewer if
// Options.MaxGoroutines says so, and the output is the same whatever
// their number. As rdEncoder describes, each row of superblocks of a
// tile is searched by one goroutine, a superblock once the row above
// has been searched past the superblock above right of it, and the
// calling goroutine writes the superblocks in order as they are
// searched. A superblock's search reads only the reconstruction and
// the contexts of its neighbours, which are then final, and costs the
// symbols with the default CDFs rather than with those that the writing
// adapts, so it chooses as it would in one goroutine. The search is what
// runs in parallel because it takes nearly all the time, and the
// superblocks because they give work to as many goroutines as a tile has
// rows of them, or half as many as it has columns, whichever is fewer.
// The candidates of one block do not depend on each other either, but
// there are two to four of them at each point of the search, and each
// would need a copy of the state it codes over. Coding
// the tiles in parallel would change the output instead: a frame is one
// tile wherever the limits allow, and splitting it into more resets the
// contexts and the CDFs at each boundary, which costs compression.
//
// # Transforms
//
// inverseTransform is the 2D inverse transform process of Section
// 7.13.3, for every transform size and type and a bit depth of 8 to 12,
// with the flips that the reconstruct process of Section 7.12.3 applies
// to a FLIPADST. Its 1D transforms are those of Section 7.13.2: the DCT
// of 4 to 64 points, the ADST of 4, 8 and 16 points, the identity of 4
// to 32 points, and the Walsh-Hadamard transform of a lossless block.
// The butterfly steps of the DCT, the ADST8 and the ADST16 are written
// once, in a test, as lists of the steps B and H in the order the
// specification invokes them. The lists are unrolled into a function
// for each 1D transform and length in inverse_gen.go, which a test
// writes from them. The functions compute in int64; the test bounds
// every value they compute, for the inputs that inverseTransform clips
// to, well within an int32, so they give what the int32 arithmetic of
// the specification gives. Other tests check inverseTransform against
// applying the lists step by step, in int32 and in int64.
//
// The specification defines no forward transform. forwardTransform runs
// each list in reverse with each step transposed, which is close to
// N / 2 times the inverse of a 1D transform of N points; it corrects
// the gain of each basis function, which the rounding of the constants
// leaves up to 7e-4 from that, and scales the result so that
// inverseTransform returns the residual up to rounding. Its
// Walsh-Hadamard transform undoes the inverse's steps, so that a
// lossless block returns exactly. The reversed lists are unrolled in
// the same way, into forward_gen.go, which tests check against applying
// them step by step.
//
// # Untrusted input
//
// The parsers take untrusted input. Malformed input returns a
// FormatError, a feature outside the package's scope an UnsupportedError,
// and an OBU that does not fit in its data io.ErrUnexpectedEOF; none may
// panic or loop. Every count the headers code is bounded by the
// specification, at most 32 operating points and 64 tile columns and
// rows, and the tiles alias the input rather than being copied. Inside
// an OBU, whose size is known, a header that needs more bits than the
// OBU holds is malformed rather than truncated.
//
// The symbol decoder never reads past the data it is given, which a tile
// size has bounded, and pads with zeros as the specification does, so a
// tile cut short decodes to something; exit reports it. The reading
// direction of the tile syntax walks the blocks that the frame size
// determines, whatever the symbols, so it always ends; it allocates the
// frame from the frame size, which its caller bounds. Every count the
// coefficient syntax reads is bounded by the size of the transform
// block, and the Exp-Golomb code of a level by the 20 bits that Section
// 6.10.34 allows, beyond which it returns a FormatError. The loop filter
// walks the edges that the frame size determines, and reads no sample
// outside CurrFrame: the filter size of an edge is at most the size of
// the transform blocks on either side of it, which the frame holds. CDEF
// walks the 8 × 8 blocks that the frame size determines, keeps cdef_idx
// in an array of the 64 × 64 blocks of the frame, and takes as available
// only the samples of the MiRows × MiCols mode info units of the frame,
// which CurrFrame holds. The upscaling allocates a frame of
// UpscaledWidth, which the caller bounds with the frame size, and reads
// only the columns of CurrFrame up to MiCols, to which it clamps every
// tap; ParseFrameHeader rejects a frame whose superres would not widen
// every plane, as Section 7.16 requires. ParseFrameHeader rejects film
// grain parameters with more points than Section 6.8.20 allows, points
// whose values do not increase, which would divide by zero in the
// scaling lookup initialization process, or 4:2:0 grain for one chroma
// plane only; the synthesis then reads only inside its grain templates
// and lookup tables, whatever the other parameters.
//
// streamDecoder decodes no frame of more than maxFrameSamples luma
// samples, more than any level of Annex A but seq_level_idx 31 allows,
// so that what a frame allocates is bounded however large a frame the
// sequence header allows, and holds at most eight frames besides the
// one it decodes. show_existing_frame of a slot that holds no valid
// frame, of a frame that is not showable or of a key frame shown with it
// before, or with a display_frame_id other than the frame's, a
// current_frame_id that Section 6.8.2 forbids, and an inter frame that
// breaks a requirement on its reference frames return a FormatError.
// The syntax of an inter frame reads no count: decode_subexp() reads
// one more bit for each step that raises mk towards numSyms, and every
// index it reads, of 3 bits, names one of the eight slots.
//
// The tiles of an inter frame read no count either: the motion vector
// stack holds at most MAX_REF_MV_STACK_SIZE entries, or pairs of them,
// and a motion
// vector that is_mv_valid() rejects, of 1 << 14 or more in magnitude,
// is a FormatError, so that the mode info keeps each in 16 bits. The
// block inter prediction clamps every sample it reads to the reference
// frame, whose size it takes from the samples saved, and a reference
// frame whose decoding failed, which the parser may still take as
// valid, or of another bit depth or format than the frame, is a
// FormatError.
package av1
