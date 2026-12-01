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

package hdrcolor

import (
	"math"
	"testing"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestSRGBTransfer(t *testing.T) {
	tests := []struct{ v, l float64 }{
		{0, 0},
		{0.04045, 0.04045 / 12.92},
		{0.5, 0.21404114048223255},
		{1, 1},
		{-0.5, -0.21404114048223255},
	}
	for _, tt := range tests {
		if got := SRGBToLinear(tt.v); !near(got, tt.l, 1e-15) {
			t.Errorf("SRGBToLinear(%g) = %.17g, want %.17g", tt.v, got, tt.l)
		}
		// The pieces of LinearToSRGB meet 5e-8 away from those of
		// SRGBToLinear, so the inverse is checked to 1e-7.
		if got := LinearToSRGB(tt.l); !near(got, tt.v, 1e-7) {
			t.Errorf("LinearToSRGB(%g) = %.17g, want %.17g", tt.l, got, tt.v)
		}
	}
	// The two pieces nearly meet at the breakpoint.
	if lo, hi := 0.04045/12.92, math.Pow((0.04045+0.055)/1.055, 2.4); !near(lo, hi, 1e-7) {
		t.Errorf("the pieces differ by %g at the breakpoint", lo-hi)
	}
	for i := range 1001 {
		v := float64(i)/500 - 0.5 // [-0.5, 1.5]
		if got := LinearToSRGB(SRGBToLinear(v)); !near(got, v, 1e-12) {
			t.Fatalf("round trip of %g = %.17g", v, got)
		}
	}
}

func TestPQ(t *testing.T) {
	if got := PQToLuminance(0); got != 0 {
		t.Errorf("PQToLuminance(0) = %g", got)
	}
	if got := PQToLuminance(1); !near(got, 10000, 1e-9) {
		t.Errorf("PQToLuminance(1) = %g", got)
	}
	// ITU-R BT.2408 places HDR Reference White, 203 cd/m², at a PQ
	// signal of 58%.
	if got := LuminanceToPQ(203); !near(got, 0.58, 0.005) {
		t.Errorf("LuminanceToPQ(203) = %g, want about 0.58", got)
	}
	for _, fd := range []float64{0.001, 0.1, 1, 100, 203, 1000, 4000, 10000} {
		if got := PQToLuminance(LuminanceToPQ(fd)); !near(got, fd, fd*1e-9) {
			t.Errorf("round trip of %g cd/m² = %.17g", fd, got)
		}
	}
	if got := LuminanceToPQ(20000); got != 1 {
		t.Errorf("LuminanceToPQ(20000) = %g, want 1", got)
	}
	// A luminance of 0 is a signal of c1^m2, about 7.3e-7, not 0.
	if got, want := LuminanceToPQ(-1), math.Pow(pqC1, pqM2); got != want {
		t.Errorf("LuminanceToPQ(-1) = %g, want %g", got, want)
	}
}

func TestHLG(t *testing.T) {
	if got := HLGOETF(1.0 / 12); !near(got, 0.5, 1e-15) {
		t.Errorf("HLGOETF(1/12) = %g", got)
	}
	if got := HLGOETF(1); !near(got, 1, 1e-6) {
		t.Errorf("HLGOETF(1) = %g", got)
	}
	// The logarithmic piece meets the square root at 1/12, in value.
	if lo, hi := math.Sqrt(3.0/12), hlgA*math.Log(12.0/12-hlgB)+hlgC; !near(lo, hi, 1e-8) {
		t.Errorf("the pieces differ by %g at 1/12", lo-hi)
	}
	for i := range 1001 {
		e := float64(i) / 1000
		if got := HLGInverseOETF(HLGOETF(e)); !near(got, e, 1e-12) {
			t.Fatalf("round trip of %g = %.17g", e, got)
		}
	}
	lum := BT2100.Luminance()
	if g := hlgGamma(1000); g != 1.2 {
		t.Errorf("hlgGamma(1000) = %g", g)
	}
	// ITU-R BT.2408 places HDR Reference White at an HLG signal of 75%,
	// which a 1000 cd/m² display shows at 203 cd/m².
	e := HLGInverseOETF(0.75)
	fd := hlgOOTF([3]float64{e, e, e}, lum, 1000)
	if !near(fd[0], 203, 1) {
		t.Errorf("75%% HLG shows at %g cd/m², want about 203", fd[0])
	}
	for _, c := range [][3]float64{{0.1, 0.5, 0.9}, {1, 0, 0}, {0.26, 0.26, 0.26}, {0, 0, 0.001}} {
		for _, peak := range []float64{400, 1000, 2000} {
			got := hlgInverseOOTF(hlgOOTF(c, lum, peak), lum, peak)
			for i := range 3 {
				if !near(got[i], c[i], 1e-12) {
					t.Fatalf("OOTF round trip of %v at %g cd/m² = %v", c, peak, got)
				}
			}
		}
	}
}

// TestPQReference checks the PQ transfer function against values of the
// formula of ITU-R BT.2100, Table 4, computed independently to 50 digits
// with Python's decimal module. They agree with the PQ signals that
// Report ITU-R BT.2408 quotes, 58% for 203 cd/m² and 75% for 1000 cd/m².
func TestPQReference(t *testing.T) {
	for _, tt := range []struct{ fd, e float64 }{
		{0.1, 0.062336865662695881810824956058780321799412655216146},
		{1, 0.14994573210017977456667179988937139096797778880427},
		{100, 0.50807842151739485506512812884152771112624439721184},
		{203, 0.58068888104160783796468311638913260825925117993805},
		{1000, 0.75182709624704177314306023051117206578756674286127},
		{4000, 0.90257239331094049310893611994957474143355618804852},
		{10000, 1},
	} {
		if got := LuminanceToPQ(tt.fd); !near(got, tt.e, 1e-14) {
			t.Errorf("LuminanceToPQ(%g) = %.17g, want %.17g", tt.fd, got, tt.e)
		}
		if got := PQToLuminance(tt.e); !near(got, tt.fd, tt.fd*1e-12) {
			t.Errorf("PQToLuminance(%.17g) = %.17g, want %g", tt.e, got, tt.fd)
		}
	}
}

// TestHLGReference checks the HLG OETF against values of the formula of
// ITU-R BT.2100, Table 5, computed independently to 50 digits.
func TestHLGReference(t *testing.T) {
	for _, tt := range []struct{ e, v float64 }{
		{0, 0},
		{1.0 / 12, 0.5},
		{0.25, 0.73854926759538937095067929682348636044242892654928},
		{0.5, 0.87164347087417718295709534226935415719092923776951},
		{1, 0.99999999506613058251361104468789043487776499439345},
	} {
		if got := HLGOETF(tt.e); !near(got, tt.v, 1e-14) {
			t.Errorf("HLGOETF(%g) = %.17g, want %.17g", tt.e, got, tt.v)
		}
		if got := HLGInverseOETF(tt.v); !near(got, tt.e, 1e-13) {
			t.Errorf("HLGInverseOETF(%.17g) = %.17g, want %g", tt.v, got, tt.e)
		}
	}
}
