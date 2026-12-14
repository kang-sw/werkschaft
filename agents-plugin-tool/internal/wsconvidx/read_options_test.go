package wsconvidx

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestClampReadMaxBytesCeiling(t *testing.T) {
	for _, tc := range []struct{ max, ceiling, want int }{
		{0, 0, DefaultReadMaxBytes},
		{1, 0, 4},
		{MaxReadMaxBytes + 1, 0, MaxReadMaxBytes},
		{0, 4 << 20, DefaultReadMaxBytes},
		{1 << 20, 4 << 20, 1 << 20},
		{8 << 20, 4 << 20, 4 << 20},
	} {
		if got := clampReadMaxBytes(tc.max, tc.ceiling); got != tc.want {
			t.Errorf("clampReadMaxBytes(%d, %d) = %d, want %d", tc.max, tc.ceiling, got, tc.want)
		}
	}
}

// A window of entries stored under the 64 KiB per-entry clip can total more
// than 64 KiB; only a positive MaxBytesCeiling lets one read return it whole.
func TestReadWindowCeilingLiftsAggregateCap(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	text := strings.Repeat("w", 60<<10)
	var recs []wslive.RingRecord
	for _, name := range []string{"0001-a", "0002-b", "0003-c"} {
		recs = append(recs, wslive.RingRecord{Name: name, At: time.UnixMilli(1_000), RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: text}})
	}
	if err := st.ApplyDelta(ctx, "sess", "/ws", recs, nil); err != nil {
		t.Fatal(err)
	}

	whole, err := st.ReadWindowTransformed(ctx, "sess", "0002-b", 1, 1, 4<<20, ReadOptions{MaxBytesCeiling: 4 << 20})
	if err != nil || whole.WindowClipped || len(whole.Entries) != 3 || whole.TotalBytes != 3*len(text) {
		t.Fatalf("ceiling window = clipped %v, %d entries, %d bytes (%v)", whole.WindowClipped, len(whole.Entries), whole.TotalBytes, err)
	}
	direct, err := st.ReadWindow(ctx, "sess", "0002-b", 1, 1, 4<<20)
	if err != nil || !direct.WindowClipped || direct.TotalBytes != MaxReadMaxBytes {
		t.Fatalf("direct window = clipped %v, %d bytes (%v)", direct.WindowClipped, direct.TotalBytes, err)
	}
	// The ceiling also bounds an explicit cap above it.
	small, err := st.ReadWindowTransformed(ctx, "sess", "0002-b", 1, 1, 1<<20, ReadOptions{MaxBytesCeiling: 100 << 10})
	if err != nil || !small.WindowClipped || small.TotalBytes != 100<<10 {
		t.Fatalf("small ceiling window = clipped %v, %d bytes (%v)", small.WindowClipped, small.TotalBytes, err)
	}
}
