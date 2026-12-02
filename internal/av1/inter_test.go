package av1

import (
	"errors"
	"math/rand/v2"
	"testing"
)

// TestInterUnsupported checks that a frame whose header allows one of
// the inter prediction tools that the decoder does not decode returns
// the UnsupportedError that names it for tiles of random data, whose
// first blocks use the tool for some of the seeds, and no other
// UnsupportedError but that of compound prediction, which skip mode
// requires the frame to allow. A frame with use_ref_frame_mvs returns
// its error whatever its tiles.
func TestInterUnsupported(t *testing.T) {
	one := int32(1 << warpedModelPrecBits)
	for _, tc := range []struct {
		// name is that of the case if want does not name it alone.
		name string
		want UnsupportedError
		seq  func(*SequenceHeader)
		// prior, if set, writes an inter frame of order hint 1 into slot
		// 1 before the frame.
		prior bool
		// also is another UnsupportedError that the frame may return.
		also  UnsupportedError
		frame func(*FrameHeader)
	}{
		{want: "compound prediction", frame: func(h *FrameHeader) { h.ReferenceSelect = true }},
		{want: "skip mode", prior: true, also: "compound prediction", frame: func(h *FrameHeader) {
			h.ReferenceSelect, h.SkipModePresent = true, true
			h.RefFrameIdx[1] = 1
		}},
		{want: "inter-intra prediction", seq: func(s *SequenceHeader) { s.EnableInterintraCompound = true }},
		{want: "overlapped block motion compensation", frame: func(h *FrameHeader) { h.IsMotionModeSwitchable = true }},
		{name: "local warped motion", want: "warped motion", seq: func(s *SequenceHeader) { s.EnableWarpedMotion = true }, frame: func(h *FrameHeader) {
			h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
		}},
		{name: "global warped motion", want: "warped motion", frame: func(h *FrameHeader) {
			for ref := lastFrame; ref <= altrefFrame; ref++ {
				h.GmType[ref], h.GmParams[ref] = RotZoom, [6]int32{3 << 10, -7 << 10, one + 2*20, 2 * 5, -2 * 5, one + 2*20}
			}
		}},
		{
			// Every reference frame is of another size, which is_scaled(),
			// so that the syntax reads use_obmc rather than motion_mode
			// and never reaches warped motion.
			name: "overlapped block motion compensation from references of another size", want: "overlapped block motion compensation",
			seq: func(s *SequenceHeader) { s.EnableWarpedMotion = true },
			frame: func(h *FrameHeader) {
				h.IsMotionModeSwitchable, h.AllowWarpedMotion = true, true
				h.FrameSizeOverride = true
				h.UpscaledWidth, h.FrameHeight, h.RenderWidth, h.RenderHeight = 56, 40, 56, 40
				h.TileInfo = TileInfo{UniformSpacing: true}
			},
		},
		{want: "temporal motion vectors", seq: func(s *SequenceHeader) { s.EnableRefFrameMVs = true }, frame: func(h *FrameHeader) {
			h.UseRefFrameMVs = true
		}},
	} {
		name := tc.name
		if name == "" {
			name = string(tc.want)
		}
		t.Run(name, func(t *testing.T) {
			seq := interSequence(72, 56, 8, false, tc.seq)
			found := false
			for seed := uint64(0); seed < 64 && !found; seed++ {
				b := newInterStreamBuilder(t, seq, TileInfo{UniformSpacing: true}, seed)
				if tc.prior {
					h := b.interHeader()
					h.RefreshFrameFlags = 0x02
					b.inter(h)
				}
				h := b.interHeader()
				if tc.frame != nil {
					tc.frame(h)
				}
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
				_, err := d.decodeTemporalUnit(b.unit(hdr, [][]byte{tile}))
				var ue UnsupportedError
				switch {
				case errors.Is(err, tc.want):
					found = true
				case errors.As(err, &ue) && ue != tc.also:
					t.Fatalf("seed %d: %v, want %v", seed, err, tc.want)
				}
			}
			if !found {
				t.Errorf("no seed returned %v", tc.want)
			}
		})
	}
}
