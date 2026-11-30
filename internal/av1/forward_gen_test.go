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

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"os"
	"testing"
)

var updateGenerated = flag.Bool("update", false, "rewrite forward_gen.go and inverse_gen.go")

// forwardGenFile is the file that TestForwardGenerated writes.
const forwardGenFile = "forward_gen.go"

// A fwdRef is a value of the unrolled transform with a sign: the input
// id if id < size, the value the step id - size computes otherwise.
type fwdRef struct {
	id  int
	neg bool
}

func (r fwdRef) negate() fwdRef { return fwdRef{r.id, !r.neg} }

// A fwdStep computes a value from two others: their sum, or the
// rounded sum of their products with ca and cb if rotate is set. The
// signs of the operands are folded into the operation.
type fwdStep struct {
	x, y   fwdRef
	rotate bool
	ca, cb int64
}

// fwdUnrolled is a 1D forward transform as a list of steps on named
// values, which refForwardNetwork, refPermuteTranspose and refForward1D
// apply to an array in place.
type fwdUnrolled struct {
	size  int
	slot  []fwdRef // the value each element of the array holds
	steps []fwdStep
}

func newFwdUnrolled(size int) *fwdUnrolled {
	u := &fwdUnrolled{size: size, slot: make([]fwdRef, size)}
	for i := range u.slot {
		u.slot[i] = fwdRef{id: i}
	}
	return u
}

func (u *fwdUnrolled) add(s fwdStep) fwdRef {
	u.steps = append(u.steps, s)
	return fwdRef{id: u.size + len(u.steps) - 1}
}

// sum returns the value of x + y, or of x - y if sub is set.
func (u *fwdUnrolled) sum(x, y fwdRef, sub bool) fwdRef {
	if sub {
		y = y.negate()
	}
	// Keep the first operand positive, so that a negated sum is the
	// negation of a value rather than a value of its own.
	if x.neg {
		return u.add(fwdStep{x: x.negate(), y: y.negate()}).negate()
	}
	return u.add(fwdStep{x: x, y: y})
}

// rotate returns the value of Round2Signed(x ca + y cb, 12).
func (u *fwdUnrolled) rotate(x, y fwdRef, ca, cb int64) fwdRef {
	if x.neg {
		x, ca = x.negate(), -ca
	}
	if y.neg {
		y, cb = y.negate(), -cb
	}
	return u.add(fwdStep{x: x, y: y, rotate: true, ca: ca, cb: cb})
}

// network applies the transpose of net, as refForwardNetwork does.
func (u *fwdUnrolled) network(net txNetwork) {
	t := u.slot
	for k := len(net) - 1; k >= 0; k-- {
		op := net[k]
		a, b := int(op.a), int(op.b)
		if op.hadamard {
			if op.flip {
				a, b = b, a
			}
			x, y := t[a], t[b]
			t[a], t[b] = u.sum(x, y, false), u.sum(x, y, true)
			continue
		}
		if op.flip {
			t[a], t[b] = t[b], t[a]
		}
		ta, tb := t[a], t[b]
		c, s := int64(op.cos), int64(op.sin)
		t[a] = u.rotate(ta, tb, c, s)
		t[b] = u.rotate(tb, ta, c, -s)
	}
}

// permute does what refPermuteTranspose does.
func (u *fwdUnrolled) permute(perm []uint8, negateOdd bool) {
	c := append([]fwdRef(nil), u.slot...)
	for i, p := range perm {
		v := c[i]
		if negateOdd && i&1 != 0 {
			v = v.negate()
		}
		u.slot[p] = v
	}
}

// write emits a function named name, documented by doc, that applies u
// to t and scales each of its first outputs by its gain of
// forwardGains[kindName][n]: the first 32 for a 64-point transform, all
// of them otherwise. It leaves out each value that no output depends
// on.
func (u *fwdUnrolled) write(buf *bytes.Buffer, name, doc, kindName string, n int) {
	outputs := min(u.size, 32)
	live := make([]bool, u.size+len(u.steps))
	for _, r := range u.slot[:outputs] {
		live[r.id] = true
	}
	for i := len(u.steps) - 1; i >= 0; i-- {
		if live[u.size+i] {
			live[u.steps[i].x.id] = true
			live[u.steps[i].y.id] = true
		}
	}
	valueName := func(id int) string {
		if id < u.size {
			return fmt.Sprintf("x%d", id)
		}
		return fmt.Sprintf("v%d", id-u.size)
	}
	term := func(r fwdRef, c int64, first bool) string {
		switch {
		case first && c < 0:
			return fmt.Sprintf("-%s*%d", valueName(r.id), -c)
		case first:
			return fmt.Sprintf("%s*%d", valueName(r.id), c)
		case c < 0:
			return fmt.Sprintf(" - %s*%d", valueName(r.id), -c)
		}
		return fmt.Sprintf(" + %s*%d", valueName(r.id), c)
	}

	fmt.Fprintf(buf, "\n%sfunc %s(t *[64]int64) {\n", doc, name)
	fmt.Fprintf(buf, "g := forwardGains[%s][%d][:%d]\n", kindName, n, outputs)
	for i := range u.size {
		if live[i] {
			fmt.Fprintf(buf, "x%d := t[%d]\n", i, i)
		}
	}
	for i, s := range u.steps {
		if !live[u.size+i] {
			continue
		}
		v := valueName(u.size + i)
		switch {
		case s.rotate && s.ca < 0 && s.cb > 0:
			// The sum is the same in either order; this one reads
			// better.
			fmt.Fprintf(buf, "%s := round2Signed(%s%s, 12)\n", v, term(s.y, s.cb, true), term(s.x, s.ca, false))
		case s.rotate:
			fmt.Fprintf(buf, "%s := round2Signed(%s%s, 12)\n", v, term(s.x, s.ca, true), term(s.y, s.cb, false))
		case s.y.neg:
			fmt.Fprintf(buf, "%s := %s - %s\n", v, valueName(s.x.id), valueName(s.y.id))
		default:
			fmt.Fprintf(buf, "%s := %s + %s\n", v, valueName(s.x.id), valueName(s.y.id))
		}
	}
	for k, r := range u.slot[:outputs] {
		e := fmt.Sprintf("round2Signed(%s*g[%d], forwardGainBits)", valueName(r.id), k)
		if r.neg {
			e = "-" + e
		}
		fmt.Fprintf(buf, "t[%d] = %s\n", k, e)
	}
	buf.WriteString("}\n")
}

// generateForward returns the source of forward_gen.go: forward1D for
// the DCT and for the ADST8 and ADST16, unrolled into one function for
// each length.
func generateForward() []byte {
	src, err := os.ReadFile("forward.go")
	if err != nil {
		panic(err)
	}
	header := string(src[:bytes.Index(src, []byte("package av1"))])

	var buf bytes.Buffer
	buf.WriteString(header)
	buf.WriteString("// Code generated by TestForwardGenerated in forward_gen_test.go; DO NOT EDIT.\n\npackage av1\n")
	for n := 2; n <= 6; n++ {
		u := newFwdUnrolled(1 << n)
		u.network(dctNetworks[n])
		u.permute(dctPerm[n], false)
		doc := fmt.Sprintf("// forwardDCT%d is forward1D for the DCT of %d points, the transpose of\n// the inverse DCT process of Section 7.13.2.3.\n", 1<<n, 1<<n)
		if n == 6 {
			doc += "// It computes only the 32 lowest frequencies, which are all that a\n// 64-point transform codes.\n"
		}
		u.write(&buf, fmt.Sprintf("forwardDCT%d", 1<<n), doc, "tx1DCT", n)
	}
	for n := 3; n <= 4; n++ {
		u := newFwdUnrolled(1 << n)
		u.permute(adstOutPerm[n], true)
		u.network(adstNetworks[n])
		u.permute(adstInPerm[n], false)
		section := map[int]string{3: "7.13.2.7", 4: "7.13.2.8"}[n]
		doc := fmt.Sprintf("// forwardADST%d is forward1D for the ADST of %d points, the transpose of\n// the inverse ADST%d process of Section %s.\n", 1<<n, 1<<n, 1<<n, section)
		u.write(&buf, fmt.Sprintf("forwardADST%d", 1<<n), doc, "tx1ADST", n)
	}
	out, err := format.Source(buf.Bytes())
	if err != nil {
		panic(fmt.Sprintf("%v\n%s", err, buf.Bytes()))
	}
	return out
}

// TestForwardGenerated checks that forward_gen.go is what
// generateForward writes from the networks of the inverse transforms,
// and rewrites it with -update:
//
//	go test ./internal/av1 -run TestForwardGenerated -update
func TestForwardGenerated(t *testing.T) {
	want := generateForward()
	if *updateGenerated {
		if err := os.WriteFile(forwardGenFile, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(forwardGenFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; run go test -run TestForwardGenerated -update", forwardGenFile)
	}
}
