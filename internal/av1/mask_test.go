package av1

import "testing"

// TestWedgeMask checks the wedge mask process against WedgeMasks as
// refWedgeMasks writes initialise_wedge_mask_table() of Section
// 7.11.3.11, for every block size that Wedge_Bits gives wedges, wedge
// sign and wedge index, and that the two signs of a wedge weight each
// sample by 64 between them.
func TestWedgeMask(t *testing.T) {
	ref := refWedgeMasks()
	for bSize := range blockSizes {
		if wedgeBits[bSize] == 0 {
			if _, ok := ref[bSize]; ok {
				t.Errorf("block size %d has wedges", bSize)
			}
			continue
		}
		w, h := blockWidth(bSize), blockHeight(bSize)
		for wedge := range wedgeTypes {
			for sign := range 2 {
				got := wedgeMask(bSize, sign, wedge)
				if len(got) != w*h {
					t.Fatalf("block size %d, sign %d, wedge %d: %d samples, want %d", bSize, sign, wedge, len(got), w*h)
				}
				other := wedgeMask(bSize, 1-sign, wedge)
				for i := range h {
					for j := range w {
						if v := int(got[i*w+j]); v != ref[bSize][sign][wedge][i][j] {
							t.Fatalf("block size %d, sign %d, wedge %d: Mask[ %d ][ %d ] = %d, want %d", bSize, sign, wedge, i, j, v, ref[bSize][sign][wedge][i][j])
						}
						if got[i*w+j]+other[i*w+j] != 64 {
							t.Fatalf("block size %d, wedge %d: the signs weight %d, %d by %d and %d", bSize, wedge, j, i, got[i*w+j], other[i*w+j])
						}
					}
				}
			}
		}
	}
}
