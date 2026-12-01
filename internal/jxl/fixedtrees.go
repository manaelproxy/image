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
// on the number of channels and the bit depth of the image, never on its
// samples, so that no tree is built from the image, as PATENTS.md
// requires. The encoder writes a stream with each and keeps the smallest,
// counted exactly. Each tree gives every channel, up to the fourth, its
// own leaves, and the channels after it those of the fourth, since the
// statistics of channels differ.
//
// The contexts of the leaves are those of the local gradients, quantised
// into a few ranges, which LOCO-I and JPEG-LS (ISO/IEC 14495-1, 1999)
// draw from the differences of the neighbours around a sample, here W −
// NW and NW − N, properties 10 and 11 of Sneyers et al. 2025, Section
// 5.2.1; the largest error of the self-correcting predictor around the
// sample, property 15; and the error of the same sample of the channel
// before, property 19, against the gradient of its own neighbours.

// fixedTreeChannels is the number of channels that have leaves of their
// own in each fixed tree.
const fixedTreeChannels = 4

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

// perChannel returns a tree that gives each of the first numChannels
// channels, up to fixedTreeChannels, the tree that sub makes for it, and
// the channels after them that of the last, deciding on the index of
// the channel, property 0.
func perChannel(numChannels int, sub func(c int) *treeSpec) *treeSpec {
	cuts := make([]int32, min(numChannels, fixedTreeChannels)-1)
	for i := range cuts {
		cuts[i] = int32(i)
	}
	return bucketTree(channelProp, cuts, sub)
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
// stream of numChannels channels whose samples have at most bits bits:
//
//   - the gradient predictor, with a context for each channel, whose tree
//     costs least to code, for the smallest images;
//   - the self-correcting predictor, with contexts by its largest error
//     around the sample;
//   - and, for more than one channel, the first channel predicted as in
//     the tree before or by the gradient predictor with contexts by the
//     local gradients, and the channels after it by the gradient
//     predictor with contexts by the error of the channel before at the
//     same position, in ranges of two widths, so that what is common to
//     the channels, such as an edge, is coded once.
func fixedTrees(numChannels int, bits uint32) [][]maNode {
	grad := scaledCuts(gradientCuts, bits)
	wpErr := scaledCuts(wpErrorCuts, bits)
	gradient := func(int) *treeSpec { return leafSpec(predictorGradient) }
	weighted := func(int) *treeSpec {
		return bucketTree(wpErrorProp, wpErr, func(int) *treeSpec { return leafSpec(predictorWeighted) })
	}
	local := func(int) *treeSpec {
		return bucketTree(wMinusNWProp, grad, func(int) *treeSpec {
			return bucketTree(nwMinusNProp, grad, gradient)
		})
	}
	trees := []*treeSpec{
		perChannel(numChannels, gradient),
		perChannel(numChannels, weighted),
	}
	if numChannels == 1 {
		trees = append(trees, local(0))
	} else {
		for _, first := range []func(int) *treeSpec{weighted, local} {
			for _, cuts := range refErrorCuts {
				refErr := scaledCuts(cuts, bits)
				trees = append(trees, perChannel(numChannels, func(c int) *treeSpec {
					if c == 0 {
						return first(c)
					}
					return bucketTree(refErrorProp, refErr, gradient)
				}))
			}
		}
	}
	out := make([][]maNode, len(trees))
	for i, t := range trees {
		out[i] = layoutTree(t)
	}
	return out
}
