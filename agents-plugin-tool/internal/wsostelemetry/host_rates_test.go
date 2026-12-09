package wsostelemetry

import (
	"math"
	"testing"
	"time"
)

func near(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.000001 {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestCPUCounterDeltas(t *testing.T) {
	d := cpuDelta{}
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		name        string
		offset      time.Duration
		total, busy uint64
		want        float64
	}{
		{"first", 0, 1000, 400, 0},
		{"first fast tick", 100 * time.Millisecond, 1100, 410, 0},
		{"ratio", time.Second, 1200, 450, 25},
		{"reuse", 1200 * time.Millisecond, 1300, 550, 25},
		{"not rebaselined", 2 * time.Second, 1400, 550, 50},
		{"decrease", 3 * time.Second, 100, 20, 50},
		{"after decrease", 4 * time.Second, 200, 30, 10},
		{"backward clock", 2 * time.Second, 250, 40, 10},
		{"total unchanged", 5 * time.Second, 200, 30, 10},
		{"clamped", 6 * time.Second, 201, 100, 100},
	} {
		t.Run(tc.name, func(t *testing.T) { near(t, d.update(now.Add(tc.offset), tc.total, tc.busy), tc.want) })
	}
}

func TestCPUFixtureDeltas(t *testing.T) {
	var d cpuDelta
	now := time.Unix(100, 0)
	total, busy, err := parseProcCPU("cpu 100 20 30 400 50 10 10 0 5 5\ncpu0 1 2 3 4")
	if err != nil {
		t.Fatal(err)
	}
	near(t, d.update(now, total, busy), 0)
	total, busy, err = parseProcCPU("cpu 150 20 60 460 70 30 20 10 5 5")
	if err != nil {
		t.Fatal(err)
	}
	near(t, d.update(now.Add(time.Second), total, busy), 60)
}

func TestDiskCounterDeltas(t *testing.T) {
	var d diskDelta
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		name        string
		offset      time.Duration
		read, write uint64
		r, w        float64
		reason      string
	}{
		{"first", 0, 100, 200, 0, 0, DiskWarmingUp},
		{"warm reuse", 100 * time.Millisecond, 200, 300, 0, 0, DiskWarmingUp},
		{"rates", time.Second, 612, 1224, 512, 1024, ""},
		{"reuse", 1400 * time.Millisecond, 900, 1500, 512, 1024, ""},
		{"boundary", 1500 * time.Millisecond, 1124, 1480, 1024, 512, ""},
		{"decrease", 2 * time.Second, 1, 1, 1024, 512, ""},
		{"new baseline", 3 * time.Second, 101, 201, 100, 200, ""},
		{"backward clock", time.Second, 201, 401, 100, 200, ""},
		{"after clock", 4 * time.Second, 201, 401, 100, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, reason := d.update(now.Add(tc.offset), tc.read, tc.write)
			near(t, r, tc.r)
			near(t, w, tc.w)
			if reason != tc.reason {
				t.Fatalf("reason %q want %q", reason, tc.reason)
			}
		})
	}
}
