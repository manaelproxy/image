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

import "slices"

// The MA trees that the Modular encoder chooses between are fixed: their
// properties, split values and predictors are given here, and depend only
// on the bit depth of the image and on the channels of the stream, their
// sizes and which are the indices of palettes, never on the samples, so
// that no tree is built from the image, as PATENTS.md requires. The
// encoder counts the exact size of a stream with each and keeps the
// smallest.
//
// The contexts of the leaves are those of the local gradients, quantised
// into a few ranges or into their signs alone, which LOCO-I and JPEG-LS
// (ISO/IEC 14495-1, 1999) draw from the differences of the neighbours
// around a sample, here W − NW and NW − N, properties 10 and 11 of
// Sneyers et al. 2025, Section 5.2.1; the largest error of the
// self-correcting predictor around the sample, property 15; and the error
// of the same sample of the channel before, property 19, against the
// gradient of its own neighbours.

// fixedTreeChannels is the number of channels that have leaves of their
// own in each fixed tree.
const fixedTreeChannels = 4

// channelRole is what a channel of a stream is to the fixed trees.
type channelRole uint8

const (
	// roleFirst is a channel with no channel of its size before it, whose
	// properties it could test.
	roleFirst channelRole = iota
	// roleFollow is a channel after one of its size.
	roleFollow
	// roleIndex is the index channel of a palette, whose leaf tests no
	// property of the samples, so that the context in which an index is
	// coded is never chosen by the indices around it, as PATENTS.md
	// requires.
	roleIndex
)

// channelRoles returns the role of each of chans, of which those that
// index marks are index channels of palettes.
func channelRoles(chans []Channel, index []bool) []channelRole {
	roles := make([]channelRole, len(chans))
	for i := range chans {
		switch {
		case index[i]:
			roles[i] = roleIndex
		case slices.ContainsFunc(chans[:i], func(o Channel) bool { return sameSize(&o, &chans[i]) }):
			roles[i] = roleFollow
		}
	}
	return roles
}

// treeSpec is a node of an MA tree before it is laid out: a decision on
// property, which continues to left when the property is greater than
// split and to right otherwise, or with property -1 a leaf of predictor,
// with no offset and a multiplier of 1.
type treeSpec struct {
	property    int16
	split       int32
	predictor   uint8
	left, right *treeSpec
}

// leafSpec returns a leaf with predictor p.
func leafSpec(p uint8) *treeSpec { return &treeSpec{property: -1, predictor: p} }

// bucketTree returns a balanced tree of decisions on property at the
// cuts, which are in increasing order, with a leaf that leaf makes for
// each range between them: range 0 for values up to cuts[0], range k for
// those above cuts[k-1] and up to cuts[k], and range len(cuts) for those
// above the last.
func bucketTree(property int16, cuts []int32, leaf func(k int) *treeSpec) *treeSpec {
	return bucketRange(property, cuts, 0, leaf)
}

// bucketRange returns the tree of bucketTree for the ranges from first
// on, of which cuts are the upper bounds but for the last.
func bucketRange(property int16, cuts []int32, first int, leaf func(k int) *treeSpec) *treeSpec {
	if len(cuts) == 0 {
		return leaf(first)
	}
	mid := len(cuts) / 2
	return &treeSpec{
		property: property,
		split:    cuts[mid],
		left:     bucketRange(property, cuts[mid+1:], first+mid+1, leaf),
		right:    bucketRange(property, cuts[:mid], first, leaf),
	}
}

// perChannel returns a tree that decides on the index of the channel,
// property 0, and gives each channel the tree that sub makes for its
// role. The first fixedTreeChannels channels have trees of their own,
// and a channel after them that of the channel before it if they have
// the same role, since the statistics of channels differ.
func perChannel(roles []channelRole, sub func(r channelRole) *treeSpec) *treeSpec {
	var subs []*treeSpec
	var cuts []int32
	for c, r := range roles {
		if c >= fixedTreeChannels && r == roles[c-1] {
			continue
		}
		if c > 0 {
			cuts = append(cuts, int32(c-1))
		}
		subs = append(subs, sub(r))
	}
	return bucketTree(channelProp, cuts, func(k int) *treeSpec { return subs[k] })
}

// layoutTree returns the nodes of the tree root in the order that
// readTree reads them, breadth first, with the children of each decision
// and the context of each leaf, in that order, set.
func layoutTree(root *treeSpec) []maNode {
	var nodes []maNode
	var leaves uint32
	queue := []*treeSpec{root}
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		if t.property < 0 {
			nodes = append(nodes, maNode{property: -1, predictor: t.predictor, context: leaves, multiplier: 1})
			leaves++
			continue
		}
		next := uint32(len(nodes) + len(queue) + 1)
		nodes = append(nodes, maNode{property: t.property, split: t.split, left: next, right: next + 1})
		queue = append(queue, t.left, t.right)
	}
	return nodes
}

// scaledCuts returns cuts, given for samples of 8 bits, for samples of
// the given bits: multiplied or
// divided by a power of two, rounding down, without the duplicates that
// dividing makes.
func scaledCuts(cuts []int32, bits uint32) []int32 {
	out := make([]int32, len(cuts))
	for i, c := range cuts {
		if bits >= 8 {
			out[i] = c << (bits - 8)
		} else {
			out[i] = c >> (8 - bits)
		}
	}
	return slices.Compact(out)
}

// The cuts of the fixed trees, for samples of 8 bits. Those of property
// 15 are in eighths of a sample, the unit of the self-correcting
// predictor.
var (
	gradientCuts = []int32{-16, -4, 3, 15}
	wpErrorCuts  = []int32{-512, -256, -128, -64, -32, -16, -8, 7, 15, 31, 63, 127, 255, 511}
	refErrorCuts = [][]int32{
		{-64, -32, -16, -8, -4, -2, -1, 0, 1, 3, 7, 15, 31, 63},
		{-96, -64, -44, -32, -22, -16, -11, -8, -6, -4, -3, -2, -1, 0, 1, 2, 3, 5, 7, 10, 15, 21, 31, 43, 63, 95},
	}
)

// signCuts split a difference into its sign, negative, zero or positive,
// at every bit depth: it is zero across a flat area whatever the depth.
var signCuts = []int32{-1, 0}

// The properties that the fixed trees decide on (Section 5.2.1).
const (
	channelProp  = 0
	wMinusNWProp = 10
	nwMinusNProp = 11
	wpErrorProp  = wpProperty
	// refErrorProp is the error of the sample at the same position in
	// the nearest channel before of the same size, against the clamped
	// gradient of its neighbours.
	refErrorProp = numNonRefProperties + 3
)

// fixedTrees returns the trees that the encoder chooses between for a
// stream of channels of the given roles whose samples have at most bits
// bits:
//
//   - the gradient predictor, with a context for each channel, whose tree
//     costs least to code, for the smallest images;
//   - the self-correcting predictor, with contexts by its largest error
//     around the sample;
//   - and, if a channel follows one of its size, the first channels
//     predicted as in the tree before or by the gradient predictor with
//     contexts by the local gradients, and the channels that follow by
//     the gradient predictor with contexts by the error of the channel
//     before at the same position, in ranges of two widths, so that what
//     is common to the channels, such as an edge, is coded once; if none
//     does, the first channels by the gradient predictor with contexts by
//     the local gradients;
//   - the left and top predictors of Section 5.2.3, W and N, each with a
//     context for each channel, which code a channel, or the indices of
//     a palette, whose values follow its rows or its columns, as those
//     of a gradient do, in fewer bits than the gradient predictor, with
//     a tree that costs no more than the first;
//   - and the gradient predictor with contexts by the signs of the local
//     gradients alone, which separate the samples of flat areas from
//     those at an edge in one direction or the other, for every channel
//     but an index channel.
//
// An index channel has a single leaf in each, of the predictor of the
// first channels.
func fixedTrees(roles []channelRole, bits uint32) [][]maNode {
	grad := scaledCuts(gradientCuts, bits)
	wpErr := scaledCuts(wpErrorCuts, bits)
	gradient := func(channelRole) *treeSpec { return leafSpec(predictorGradient) }
	weighted := func(r channelRole) *treeSpec {
		if r == roleIndex {
			return leafSpec(predictorWeighted)
		}
		return bucketTree(wpErrorProp, wpErr, func(int) *treeSpec { return leafSpec(predictorWeighted) })
	}
	local := func(r channelRole) *treeSpec {
		if r == roleIndex {
			return leafSpec(predictorGradient)
		}
		return bucketTree(wMinusNWProp, grad, func(int) *treeSpec {
			return bucketTree(nwMinusNProp, grad, func(int) *treeSpec { return leafSpec(predictorGradient) })
		})
	}
	trees := []*treeSpec{
		perChannel(roles, gradient),
		perChannel(roles, weighted),
	}
	if !slices.Contains(roles, roleFollow) {
		trees = append(trees, perChannel(roles, local))
	} else {
		for _, first := range []func(channelRole) *treeSpec{weighted, local} {
			for _, cuts := range refErrorCuts {
				refErr := scaledCuts(cuts, bits)
				trees = append(trees, perChannel(roles, func(r channelRole) *treeSpec {
					if r == roleFollow {
						return bucketTree(refErrorProp, refErr, func(int) *treeSpec { return leafSpec(predictorGradient) })
					}
					return first(r)
				}))
			}
		}
	}
	for _, p := range []uint8{predictorW, predictorN} {
		trees = append(trees, perChannel(roles, func(channelRole) *treeSpec { return leafSpec(p) }))
	}
	trees = append(trees, perChannel(roles, func(r channelRole) *treeSpec {
		if r == roleIndex {
			return leafSpec(predictorGradient)
		}
		return bucketTree(wMinusNWProp, signCuts, func(int) *treeSpec {
			return bucketTree(nwMinusNProp, signCuts, func(int) *treeSpec { return leafSpec(predictorGradient) })
		})
	}))
	out := make([][]maNode, len(trees))
	for i, t := range trees {
		out[i] = layoutTree(t)
	}
	return out
}
