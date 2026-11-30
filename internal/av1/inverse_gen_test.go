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
	"fmt"
	"go/format"
	"math"
	"os"
	"strings"
	"testing"
)

// inverseGenFile is the file that TestInverseGenerated writes.
const inverseGenFile = "inverse_gen.go"

// invZero is the id of the value zero in an invUnrolled.
const invZero = -1

// An invRef is a value of an unrolled inverse transform with a sign: the
// input id if id < size, the value the step id - size computes if id >=
// size, and zero if id is invZero.
type invRef struct {
	id  int
	neg bool
}

// An invTerm is a value of an invUnrolled times c.
type invTerm struct {
	id int
	c  int64
}

// An invStep computes a value from the sum of its terms: Round2( sum,
// 12 ) for B if rotate is set, the sum clamped to [lo, hi] for H
// otherwise.
type invStep struct {
	terms  []invTerm
	rotate bool
}

// invUnrolled is a 1D inverse transform as a list of steps on named
// values, which refInverseNetwork and refPermute apply to an array in
// place. Only the first inputs elements of the array are read; the
// others are zero.
type invUnrolled struct {
	size, inputs int
	slot         []invRef // the value each element of the array holds
	steps        []invStep
	clamped      []bool         // whether a value is an H result
	byExpr       map[string]int // the value of each step, so that each is computed once
}

func newInvUnrolled(size, inputs int) *invUnrolled {
	u := &invUnrolled{size: size, inputs: inputs, slot: make([]invRef, size), byExpr: map[string]int{}}
	u.clamped = make([]bool, size)
	for i := range u.slot {
		u.slot[i] = invRef{id: i}
		if i >= inputs {
			u.slot[i] = invRef{id: invZero}
		}
	}
	return u
}

// add returns the value that s computes, with the terms on zero and the
// zero terms left out, and the value itself where s gives it unchanged.
func (u *invUnrolled) add(s invStep) invRef {
	var terms []invTerm
	for _, t := range s.terms {
		if t.id != invZero && t.c != 0 {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		// Round2( 0, 12 ) and the clamp of 0 are 0.
		return invRef{id: invZero}
	}
	if !s.rotate && len(terms) == 1 && terms[0].c == 1 && u.clamped[terms[0].id] {
		// Clamping a clamped value leaves it as it is.
		return invRef{id: terms[0].id}
	}
	s.terms = terms
	key := fmt.Sprint(s)
	if id, ok := u.byExpr[key]; ok {
		return invRef{id: id}
	}
	id := u.size + len(u.steps)
	u.steps = append(u.steps, s)
	u.clamped = append(u.clamped, !s.rotate)
	u.byExpr[key] = id
	return invRef{id: id}
}

// network applies the steps of net, as refInverseNetwork does. The
// values it reads carry no sign, since only the output permutation of
// the ADST negates.
func (u *invUnrolled) network(net txNetwork) {
	t := u.slot
	for _, op := range net {
		a, b := int(op.a), int(op.b)
		if t[a].neg || t[b].neg {
			panic("av1: negated value inside a network")
		}
		if op.hadamard {
			if op.flip {
				a, b = b, a
			}
			x, y := t[a].id, t[b].id
			t[a] = u.add(invStep{terms: []invTerm{{x, 1}, {y, 1}}})
			t[b] = u.add(invStep{terms: []invTerm{{x, 1}, {y, -1}}})
			continue
		}
		ta, tb := t[a].id, t[b].id
		c, s := int64(op.cos), int64(op.sin)
		x := u.add(invStep{terms: []invTerm{{ta, c}, {tb, -s}}, rotate: true})
		y := u.add(invStep{terms: []invTerm{{ta, s}, {tb, c}}, rotate: true})
		if op.flip {
			x, y = y, x
		}
		t[a], t[b] = x, y
	}
}

// permute does what refPermute does.
func (u *invUnrolled) permute(perm []uint8, negateOdd bool) {
	c := append([]invRef(nil), u.slot...)
	for i, p := range perm {
		v := c[p]
		if negateOdd && i&1 != 0 && v.id != invZero {
			v.neg = !v.neg
		}
		u.slot[i] = v
	}
}

// bounds returns a bound on the magnitude of each value of u for inputs
// of magnitude at most 1 << (r - 1), with H clamping to r bits.
func (u *invUnrolled) bounds(r uint) []int64 {
	b := make([]int64, u.size+len(u.steps))
	for i := range u.size {
		b[i] = 1 << (r - 1)
	}
	for i, s := range u.steps {
		var sum int64
		for _, t := range s.terms {
			sum += b[t.id] * max(t.c, -t.c)
		}
		if s.rotate {
			// |Round2( x, 12 )| <= ceil(|x| / 4096) for any x.
			b[u.size+i] = (sum + 4095) >> 12
		} else {
			b[u.size+i] = min(sum, 1<<(r-1))
		}
	}
	return b
}

func (u *invUnrolled) valueName(id int) string {
	if id < u.size {
		return fmt.Sprintf("x%d", id)
	}
	return fmt.Sprintf("v%d", id-u.size)
}

// expr returns the sum of the terms of s, positive terms first, so
// that it begins without a minus sign where it can.
func (u *invUnrolled) expr(s invStep) string {
	var pos, neg []string
	for _, t := range s.terms {
		v := u.valueName(t.id)
		c := max(t.c, -t.c)
		if c != 1 {
			v = fmt.Sprintf("%s*%d", v, c)
		}
		if t.c < 0 {
			neg = append(neg, v)
		} else {
			pos = append(pos, v)
		}
	}
	e := strings.Join(pos, " + ")
	for _, v := range neg {
		if e == "" {
			e = "-" + v
		} else {
			e += " - " + v
		}
	}
	return e
}

// write emits a function named name, documented by doc, that applies u
// to t with H clamping to [lo, hi]. It leaves out each value that no
// output depends on.
func (u *invUnrolled) write(buf *bytes.Buffer, name, doc string) {
	live := make([]bool, u.size+len(u.steps))
	for _, r := range u.slot {
		if r.id != invZero {
			live[r.id] = true
		}
	}
	for i := len(u.steps) - 1; i >= 0; i-- {
		if live[u.size+i] {
			for _, t := range u.steps[i].terms {
				live[t.id] = true
			}
		}
	}

	fmt.Fprintf(buf, "\n%sfunc %s(t *[64]int64, lo, hi int64) {\n", doc, name)
	for i := range u.size {
		if live[i] {
			fmt.Fprintf(buf, "x%d := t[%d]\n", i, i)
		}
	}
	for i, s := range u.steps {
		if !live[u.size+i] {
			continue
		}
		v := u.valueName(u.size + i)
		if s.rotate {
			fmt.Fprintf(buf, "%s := (%s + 2048) >> 12\n", v, u.expr(s))
		} else {
			fmt.Fprintf(buf, "%s := min(max(%s, lo), hi)\n", v, u.expr(s))
		}
	}
	for k, r := range u.slot {
		switch {
		case r.id == invZero:
			fmt.Fprintf(buf, "t[%d] = 0\n", k)
		case r.neg:
			fmt.Fprintf(buf, "t[%d] = -%s\n", k, u.valueName(r.id))
		default:
			fmt.Fprintf(buf, "t[%d] = %s\n", k, u.valueName(r.id))
		}
	}
	buf.WriteString("}\n")
}

// An invGenerated is one function of inverse_gen.go.
type invGenerated struct {
	name, doc string
	u         *invUnrolled
}

// inverseGenerated returns the functions of inverse_gen.go: the inverse
// DCT and the inverse ADST8 and ADST16, unrolled for each length.
func inverseGenerated() []invGenerated {
	var fns []invGenerated
	for n := 2; n <= 6; n++ {
		size := 1 << n
		u := newInvUnrolled(size, min(size, 32))
		u.permute(dctPerm[n], false)
		u.network(dctNetworks[n])
		doc := fmt.Sprintf("// inverseDCT%d is inverse1D for the DCT of %d points, the inverse DCT\n// process of Section 7.13.2.3.\n", size, size)
		if n == 6 {
			doc += "// It reads only t[:32], the coefficients that a 64-point transform\n// codes, and takes the others as zero.\n"
		}
		fns = append(fns, invGenerated{fmt.Sprintf("inverseDCT%d", size), doc, u})
	}
	for n := 3; n <= 4; n++ {
		size := 1 << n
		u := newInvUnrolled(size, size)
		u.permute(adstInPerm[n], false)
		u.network(adstNetworks[n])
		u.permute(adstOutPerm[n], true)
		section := map[int]string{3: "7.13.2.7", 4: "7.13.2.8"}[n]
		doc := fmt.Sprintf("// inverseADST%d is inverse1D for the ADST of %d points, the inverse\n// ADST%d process of Section %s between the permutations of Sections\n// 7.13.2.4 and 7.13.2.5.\n", size, size, size, section)
		fns = append(fns, invGenerated{fmt.Sprintf("inverseADST%d", size), doc, u})
	}
	return fns
}

// generateInverse returns the source of inverse_gen.go.
func generateInverse() []byte {
	src, err := os.ReadFile("transform.go")
	if err != nil {
		panic(err)
	}
	header := string(src[:bytes.Index(src, []byte("package av1"))])

	var buf bytes.Buffer
	buf.WriteString(header)
	buf.WriteString("// Code generated by TestInverseGenerated in inverse_gen_test.go; DO NOT EDIT.\n\npackage av1\n")
	for _, f := range inverseGenerated() {
		f.u.write(&buf, f.name, f.doc)
	}
	out, err := format.Source(buf.Bytes())
	if err != nil {
		panic(fmt.Sprintf("%v\n%s", err, buf.Bytes()))
	}
	return out
}

// TestInverseGenerated checks that inverse_gen.go is what
// generateInverse writes from the networks of the inverse transforms,
// and rewrites it with -update:
//
//	go test ./internal/av1 -run TestInverseGenerated -update
func TestInverseGenerated(t *testing.T) {
	want := generateInverse()
	if *updateGenerated {
		if err := os.WriteFile(inverseGenFile, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(inverseGenFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; run go test -run TestInverseGenerated -update", inverseGenFile)
	}
}

// TestInverseGeneratedBounds checks that no value the generated
// functions compute exceeds an int32 for inputs of r bits and H
// clamping to r bits, for the largest r that inverseTransform uses: the
// rows' bitDepth + 8 at a bitDepth of 12, more than the columns'
// Max(bitDepth + 6, 16). inverseTransform clips its inputs to r bits,
// so the functions, which compute in int64, give what the int32
// arithmetic of the specification gives, which the reference
// refInverseTransformOf[int32] truncates each B to.
func TestInverseGeneratedBounds(t *testing.T) {
	const r = 12 + 8
	for _, f := range inverseGenerated() {
		var worst int64
		for _, b := range f.u.bounds(r) {
			worst = max(worst, b)
		}
		if worst > math.MaxInt32 {
			t.Errorf("%s: a value may reach %d", f.name, worst)
		}
		t.Logf("%s: values below %d, 2^%.1f", f.name, worst, math.Log2(float64(worst)))
	}
}
