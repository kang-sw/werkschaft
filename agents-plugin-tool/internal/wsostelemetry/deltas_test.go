package wsostelemetry

import (
	"testing"
	"time"
)

func TestSlotDeltas(t *testing.T) {
	d := NewSlotDeltas()
	now := time.Unix(100, 0)
	check := func(key string, offset, cpu time.Duration, read, write uint64, c, r, w float64) {
		t.Helper()
		gotC, gotR, gotW := d.Rates(key, now.Add(offset), cpu, read, write)
		near(t, gotC, c)
		near(t, gotR, r)
		near(t, gotW, w)
	}
	check("a", 0, time.Second, 100, 200, 0, 0, 0)
	check("b", 0, time.Second, 100, 200, 0, 0, 0)
	check("a", time.Second, 3*time.Second, 300, 600, 200, 200, 400)
	check("a", time.Second, 4*time.Second, 400, 700, 200, 200, 400)
	check("a", 0, 4*time.Second, 400, 700, 200, 200, 400)
	check("a", 2*time.Second, 4*time.Second, 400, 700, 100, 100, 100)
	// Each counter independently invalidates the whole key's baseline.
	check("a", 3*time.Second, time.Second, 500, 800, 0, 0, 0)
	check("a", 4*time.Second, 2*time.Second, 600, 900, 100, 100, 100)
	check("a", 5*time.Second, 3*time.Second, 1, 1000, 0, 0, 0)
	check("a", 6*time.Second, 4*time.Second, 101, 1, 0, 0, 0)
	check("a", 7*time.Second, 5*time.Second, 201, 101, 100, 100, 100)
	d.Retain(map[string]struct{}{"a": {}})
	if len(d.slots) != 1 {
		t.Fatalf("Retain: %v", d.slots)
	}
	check("b", 8*time.Second, 9*time.Second, 1000, 2000, 0, 0, 0)
	check("a", 8*time.Second, 6*time.Second, 301, 201, 100, 100, 100)
	d.Reset()
	if len(d.slots) != 0 {
		t.Fatal("Reset retained keys")
	}
	check("a", 9*time.Second, 7*time.Second, 401, 301, 0, 0, 0)
	d.Retain(nil)
	if len(d.slots) != 0 {
		t.Fatal("Retain(nil) retained keys")
	}
}
