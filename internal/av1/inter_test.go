package av1

import (
	"errors"
	"math/rand/v2"
	"testing"
)

// TestInterWarpRandomTiles checks that frames whose headers allow
// local warped motion, or give the reference frames global motion other
// than a translation, decode tiles of random data, whose blocks use
// LOCALWARP and global warps for some of the seeds,
// without an UnsupportedError: the decoder decodes every inter tool.
func TestInterWarpRandomTiles(t *testing.T) {
	one := int32(1 << warpedModelPrecBits)
	for _, tc := range []struct {
		name  string
		seq   func(*SequenceHeader)
		frame func(*FrameHeader)
		// reached reports whether u counts the blocks of the tool.
		reached func(u *intraToolUse) bool
	}{
		{"local warped motion", func(s *SequenceHeader) { s.EnableWarpedMotion = true }, func(h *FrameHeader) {
			h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
		}, func(u *intraToolUse) bool { return u.localWarp > 0 }},
		{"global warped motion", nil, func(h *FrameHeader) {
			for ref := lastFrame; ref <= altrefFrame; ref++ {
				h.GmType[ref], h.GmParams[ref] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
			}
		}, func(u *intraToolUse) bool { return u.globalWarp > 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seq := interSequence(72, 56, 8, false, tc.seq)
			var u intraToolUse
			for seed := range uint64(64) {
				b := newInterStreamBuilder(t, seq, TileInfo{UniformSpacing: true}, seed)
				h := b.interHeader()
				tc.frame(h)
				if h.FrameSizeOverride {
					derive(seq, h)
				}
				hdr := b.header(h)
				r := rand.New(rand.NewPCG(seed, 1))
				tile := make([]byte, 256)
				for i := range tile {
					tile[i] = byte(r.Uint32())
				}
				d := b.d
				d.uses = &u
				_, err := d.decodeTemporalUnit(b.unit(hdr, [][]byte{tile}))
				var ue UnsupportedError
				if errors.As(err, &ue) {
					t.Fatalf("seed %d: %v", seed, err)
				}
			}
			t.Logf("%d blocks of LOCALWARP, %d of them valid, and %d warped by global motion", u.localWarp, u.localValid, u.globalWarp)
			if !tc.reached(&u) {
				t.Error("no seed reached the tool")
			}
		})
	}
}
