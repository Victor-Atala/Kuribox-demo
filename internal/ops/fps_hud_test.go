package ops

import (
	"math"
	"testing"
)

func TestParseGears3LogFPS(t *testing.T) {
	sample := `
[2026-12-28 00:40:03.592] [info] [gpu] [t7068] D3D12STATS seconds=5.000 frames=150 draws=43793
[2026-12-28 00:40:08.607] [info] [gpu] [t7068] D3D12STATS seconds=5.014 frames=144 draws=26539
`
	fps, ok := ParseGears3LogFPS(sample)
	if !ok {
		t.Fatal("expected ok=true")
	}
	want := 144.0 / 5.014
	if math.Abs(fps-want) > 0.01 {
		t.Fatalf("fps = %.4f, want %.4f", fps, want)
	}
	if _, ok := ParseGears3LogFPS("no stats here"); ok {
		t.Fatal("expected ok=false for empty sample")
	}

	cogSample := `[2026-12-28 01:34:42.908] [info] [core] [t18928] gow3_max_fps: pace, local players 1: engine frames 29.8/s, frames shown 29.3/s, limit asked 0`
	fps2, ok2 := ParseGears3LogFPS(cogSample)
	if !ok2 || math.Abs(fps2-29.8) > 0.01 {
		t.Fatalf("cogbox fps = (%.2f, %v), want (29.8, true)", fps2, ok2)
	}

	frameLogSample := `[2026-12-28 01:46:35.667] [info] [core] [t3764] gow2_frame_log: frames 3601-4200: frame time mean 33.36 ms (30.0 fps), p50 33.33, p95 33.96`
	fps3, ok3 := ParseGears3LogFPS(frameLogSample)
	if !ok3 || math.Abs(fps3-30.0) > 0.01 {
		t.Fatalf("frame_log fps = (%.2f, %v), want (30.0, true)", fps3, ok3)
	}
}
