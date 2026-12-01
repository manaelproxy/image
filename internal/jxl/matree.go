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

// MA trees (Sneyers et al. 2025, Section 5.2.2) select, for each sample
// of a Modular channel, the context of its residual, its predictor, and
// the multiplier and offset of the residual, from the properties of the
// sample (Section 5.2.1). Their coding and the checks on them are those
// of DecodeTree and ValidateTree in libjxl's
// lib/jxl/modular/encoding/dec_ma.cc.

// The contexts of the stream that codes an MA tree (MATreeContext in
// lib/jxl/modular/encoding/ma_common.h).
const (
	treeSplitValContext = iota
	treePropertyContext
	treePredictorContext
	treeOffsetContext
	treeMultiplierLogContext
	treeMultiplierBitsContext
	numTreeContexts
)

const (
	// maxTreeSize bounds the nodes of any MA tree (kMaxTreeSize in
	// lib/jxl/modular/encoding/ma_common.h).
	maxTreeSize = 1 << 22
	// maxTreeHeight bounds the depth of an MA tree: libjxl's ValidateTree
	// refuses a tree whose walk needs a stack of 2048 nodes.
	maxTreeHeight = 2048
	// numProperties is the number of properties a tree can test: the
	// property of a node is coded as one more than it, up to 256.
	numProperties = 256
	// numPredictors is the number of predictors of Section 5.2.3.
	numPredictors = 14
	// numStaticProperties are the properties that are the same for every
	// sample of a channel: its index and the index of its stream.
	numStaticProperties = 2
	// numNonRefProperties are the properties of the sample's own channel,
	// before those of earlier channels, propsPerReference for each
	// (kNumNonrefProperties and kExtraPropsPerChannel in
	// lib/jxl/modular/encoding/context_predict.h).
	numNonRefProperties = 16
	propsPerReference   = 4
	// wpProperty is the property that the self-correcting predictor gives
	// (kWPProp).
	wpProperty = 15
)

// The predictors of Section 5.2.3, in the order they are coded (Predictor
// in lib/jxl/modular/options.h).
const (
	predictorZero = iota
	predictorW
	predictorN
	predictorAvgWN
	predictorSelect
	predictorGradient
	predictorWeighted
	predictorNE
	predictorNW
	predictorWW
	predictorAvgWNW
	predictorAvgNNW
	predictorAvgNNE
	predictorAvgAll
)

// maNode is a node of an MA tree. A decision node tests whether property
// is greater than split, and continues to left if so and to right if
// not; a leaf, with property -1, gives a context, a predictor, an offset
// and a multiplier. The children of a node come after every node coded
// before them, so the tree has no cycles.
type maNode struct {
	property    int16
	predictor   uint8
	split       int32
	left, right uint32
	// context is the index of a leaf among the leaves, in the order they
	// are coded, which is that of the contexts of the stream.
	context    uint32
	offset     int32
	multiplier uint32
}

// readTree reads an MA tree of at most limit + 1 nodes, as many as
// libjxl's decoder allows, and the entropy code of the stream that uses
// it, which has a context for each leaf (Section 5.2.2; DecodeTree in
// lib/jxl/modular/encoding/dec_ma.cc and the DecodeHistograms that
// follows it in ModularDecode and ModularFrameDecoder::DecodeGlobalInfo).
// It returns nil when it records an error.
//
// The nodes are coded breadth first: a property, one more than the
// property tested or 0 for a leaf, and then the split value of a
// decision node or the predictor, offset and multiplier of a leaf. A
// tree grows by a node for each property decoded, so what it takes is
// bounded by limit and by the symbols decoded. libjxl refuses at once a
// tree whose properties are coded by a single symbol other than that of
// a leaf, which would grow without reading a bit; this reaches the limit
// instead.
func readTree(r *bitReader, limit uint64) ([]maNode, *entropyCode) {
	code := readEntropyCode(r, numTreeContexts, false)
	if code == nil {
		return nil, nil
	}
	d := newSymbolDecoder(r, code, 0)
	var tree []maNode
	var leaves uint32
	for pending := 1; pending > 0; pending-- {
		if uint64(len(tree)) > limit {
			r.invalid("MA tree of more than %d nodes", limit+1)
			return nil, nil
		}
		property := d.readUint(r, treePropertyContext)
		if r.err == nil && property > numProperties {
			r.invalid("MA tree property %d", int64(property)-1)
		}
		if r.err != nil {
			return nil, nil
		}
		if property == 0 {
			predictor := d.readUint(r, treePredictorContext)
			if r.err == nil && predictor >= numPredictors {
				r.invalid("MA tree predictor %d", predictor)
			}
			offset := unpackSigned(d.readUint(r, treeOffsetContext))
			mulLog := d.readUint(r, treeMultiplierLogContext)
			if r.err == nil && mulLog >= 31 {
				r.invalid("MA tree multiplier shift %d", mulLog)
			}
			// The multiplier (mulBits + 1) << mulLog must be below 2^31.
			mulBits := d.readUint(r, treeMultiplierBitsContext)
			if r.err == nil && mulBits >= 1<<(31-mulLog)-1 {
				r.invalid("MA tree multiplier (%d + 1) << %d", mulBits, mulLog)
			}
			if r.err != nil {
				return nil, nil
			}
			tree = append(tree, maNode{
				property: -1, predictor: uint8(predictor), context: leaves,
				offset: offset, multiplier: (mulBits + 1) << mulLog,
			})
			leaves++
			continue
		}
		split := unpackSigned(d.readUint(r, treeSplitValContext))
		// The children are the two nodes after those still pending.
		next := uint32(len(tree) + pending)
		tree = append(tree, maNode{property: int16(property - 1), split: split, left: next, right: next + 1})
		pending += 2
	}
	d.checkFinalState(r)
	if r.err != nil || !validTree(r, tree) {
		return nil, nil
	}
	code = readEntropyCode(r, int(leaves), false)
	if code == nil {
		return nil, nil
	}
	return tree, code
}

// validTree records a FormatError and returns false for a tree deeper
// than maxTreeHeight or with a decision of which a side cannot be
// reached, because a node above it tests the same property (ValidateTree
// in lib/jxl/modular/encoding/dec_ma.cc). The walk keeps the range of
// values each property can still take, and restores it on the way back
// up.
func validTree(r *bitReader, tree []maNode) bool {
	type item struct {
		node   uint32
		state  uint8 // 0: test and go left, 1: go right, 2: return
		lo, hi int32 // the range of the node's property above it
	}
	var lo, hi [numProperties]int32
	for i := range lo {
		lo[i], hi[i] = -1<<31, 1<<31-1
	}
	stack := []item{{}}
	for len(stack) > 0 {
		if len(stack) >= maxTreeHeight {
			r.invalid("MA tree deeper than %d", maxTreeHeight)
			return false
		}
		it := &stack[len(stack)-1]
		n := &tree[it.node]
		if n.property < 0 {
			stack = stack[:len(stack)-1]
			continue
		}
		p := n.property
		switch it.state {
		case 0:
			if lo[p] > n.split || hi[p] <= n.split {
				r.invalid("MA tree splits property %d at %d outside [%d, %d]", p, n.split, lo[p], hi[p])
				return false
			}
			it.lo, it.hi, it.state = lo[p], hi[p], 1
			lo[p] = n.split + 1
			stack = append(stack, item{node: n.left})
		case 1:
			lo[p], hi[p] = it.lo, n.split
			it.state = 2
			stack = append(stack, item{node: n.right})
		default:
			hi[p] = it.hi
			stack = stack[:len(stack)-1]
		}
	}
	return true
}

// channelTree is the MA tree of one channel of one stream, in which the
// decisions on the static properties, the index of the channel and of
// the stream, are taken once, as FilterTree in
// lib/jxl/modular/encoding/encoding.cc takes them.
type channelTree struct {
	nodes []maNode
	// numRefs is the number of earlier channels whose properties the
	// tree tests, and usesWP whether it needs the self-correcting
	// predictor, for its property or as a predictor.
	numRefs int
	usesWP  bool
}

// filterTree returns the tree of the channel whose static properties are
// static. Its nodes are those that the channel can reach, breadth first,
// so that children follow their parent.
func filterTree(tree []maNode, static [numStaticProperties]int32) channelTree {
	var t channelTree
	skip := func(i uint32) uint32 {
		for n := &tree[i]; n.property >= 0 && n.property < numStaticProperties; n = &tree[i] {
			if static[n.property] > n.split {
				i = n.left
			} else {
				i = n.right
			}
		}
		return i
	}
	numProps := 0
	queue := []uint32{skip(0)}
	for len(queue) > 0 {
		n := tree[queue[0]]
		queue = queue[1:]
		if n.property < 0 {
			t.usesWP = t.usesWP || n.predictor == predictorWeighted
			t.nodes = append(t.nodes, n)
			continue
		}
		numProps = max(numProps, int(n.property)+1)
		t.usesWP = t.usesWP || n.property == wpProperty
		next := uint32(len(t.nodes) + len(queue) + 1)
		queue = append(queue, skip(n.left), skip(n.right))
		n.left, n.right = next, next+1
		t.nodes = append(t.nodes, n)
	}
	if numProps > numNonRefProperties {
		t.numRefs = (numProps - numNonRefProperties + propsPerReference - 1) / propsPerReference
	}
	return t
}

// lookup returns the leaf of the tree for the properties props.
func (t *channelTree) lookup(props *[numProperties]int32) *maNode {
	n := &t.nodes[0]
	for n.property >= 0 {
		if props[n.property] > n.split {
			n = &t.nodes[n.left]
		} else {
			n = &t.nodes[n.right]
		}
	}
	return n
}
