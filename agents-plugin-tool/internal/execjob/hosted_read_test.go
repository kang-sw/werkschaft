package execjob

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/textreader"
)

func TestHostedReadSliceAndTail(t *testing.T) {
	fx := newHostedFixture(t, 5*time.Second)
	t.Cleanup(func() { _ = fx.h.Close() })
	data := "first compile error\n" + strings.Repeat("0123456789abcdef", 9000) + "last line\n"
	fx.holders.onSpawn = func(id string) {
		go func() {
			fx.holders.out(id, "stdout", data)
			fx.holders.exit(id, 0)
		}()
	}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{})
	if err != nil {
		t.Fatal(err)
	}
	written := int64(len(data))
	for _, tc := range []struct {
		name   string
		offset int64
		bytes  int
		want   int
	}{
		{"zero", 0, 100, 100},
		{"middle", 12345, 100, 100},
		{"at end", written, 100, 0},
		{"past end", written + 100, 100, 0},
		{"max offset", math.MaxInt64, 100, 0},
		{"default", 0, 0, HostedPreviewBytes},
		{"negative bytes", 0, -1, HostedPreviewBytes},
		{"16 KiB", 0, 16384, 16384},
		{"64 KiB", 0, 65536, 65536},
		{"clamped", 0, 65537, textreader.MaxReadLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view, got, err := fx.h.ReadSlice("lead", v.ID, tc.offset, tc.bytes)
			start := min(tc.offset, written)
			end := start + int64(tc.want)
			if err != nil || view.ID != v.ID || got.Stream != StreamCombined || got.Start != start || got.End != end || got.Written != written || got.Evicted != 0 || string(got.Data) != data[start:end] {
				t.Fatalf("ReadSlice: view %s, range [%d, %d), written %d, evicted %d, len %d, err %v; want [%d, %d)", view.ID, got.Start, got.End, got.Written, got.Evicted, len(got.Data), err, start, end)
			}
		})
	}
	for _, tc := range []struct{ bytes, want int }{
		{0, HostedPreviewBytes}, {-1, HostedPreviewBytes}, {100, 100},
		{16384, 16384}, {65536, 65536}, {65537, textreader.MaxReadLimit},
	} {
		t.Run(fmt.Sprintf("tail %d", tc.bytes), func(t *testing.T) {
			_, got, err := fx.h.Tail("lead", v.ID, tc.bytes)
			start := written - int64(tc.want)
			if err != nil || got.Start != start || got.End != written || got.Written != written || got.Evicted != 0 || string(got.Data) != data[start:] {
				t.Fatalf("Tail: range [%d, %d), written %d, evicted %d, len %d, err %v; want [%d, %d)", got.Start, got.End, got.Written, got.Evicted, len(got.Data), err, start, written)
			}
		})
	}
	for _, tc := range []struct{ owner, id string }{{"other", v.ID}, {"", v.ID}, {"lead", "missing"}} {
		if _, _, err := fx.h.ReadSlice(tc.owner, tc.id, 0, 100); !errors.Is(err, ErrExecNotFound) {
			t.Fatalf("ReadSlice(%q, %q): %v; want not found", tc.owner, tc.id, err)
		}
	}

	// Larger explicit reads must never grow the persisted terminal preview.
	row, ok := fx.store.row(v.ID)
	if !ok || len(row.Tails[StreamCombined]) != HostedPreviewBytes || string(row.Tails[StreamCombined]) != data[len(data)-HostedPreviewBytes:] {
		t.Fatalf("persisted preview: found %v, length %d", ok, len(row.Tails[StreamCombined]))
	}
	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	fx.open(5 * time.Second)
	start := written - HostedPreviewBytes
	_, got, err := fx.h.ReadSlice("lead", v.ID, 0, 65536)
	if err != nil || got.Start != start || got.Evicted != start || got.End != written || got.Written != written || string(got.Data) != data[start:] {
		t.Fatalf("restored ReadSlice: range [%d, %d), written %d, evicted %d, len %d, err %v", got.Start, got.End, got.Written, got.Evicted, len(got.Data), err)
	}
	_, tail, err := fx.h.Tail("lead", v.ID, 65536)
	if err != nil || string(tail.Data) != string(got.Data) || tail.Start != got.Start || tail.Evicted != got.Evicted {
		t.Fatalf("restored Tail disagrees with ReadSlice: range [%d, %d), evicted %d, err %v", tail.Start, tail.End, tail.Evicted, err)
	}
}

func TestHostedReadSliceClampsEvictedOffset(t *testing.T) {
	fx := newHostedFixture(t, 5*time.Second)
	t.Cleanup(func() { _ = fx.h.Close() })
	fx.h.rings = NewOutputRings(RingOptions{ChunkBytes: 16, HeadChunks: 1, TailChunks: 2, RAMBytes: -1, IdleTTL: -1})
	data := strings.Repeat("0123456789abcdef", 16) + "end\n"
	fx.holders.onSpawn = func(id string) {
		go func() {
			fx.holders.out(id, "stdout", data)
			fx.holders.exit(id, 0)
		}()
	}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{})
	if err != nil {
		t.Fatal(err)
	}
	written := int64(len(data))
	// The head ends at 16; a cursor there clamps over the omitted middle.
	evicted := int64(240)
	_, got, err := fx.h.ReadSlice("lead", v.ID, 16, 100)
	if err != nil || got.Start != evicted || got.Evicted != evicted || got.End != written || got.Written != written || string(got.Data) != data[evicted:] {
		t.Fatalf("evicted ReadSlice: range [%d, %d), written %d, evicted %d, len %d, err %v", got.Start, got.End, got.Written, got.Evicted, len(got.Data), err)
	}
}
