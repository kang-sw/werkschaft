package wsmailbox

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestAdaptiveRotationThresholdAndLoadedSnapshot(t *testing.T) {
	prev, prevMax := segmentBytes, maxSegmentBytes
	segmentBytes, maxSegmentBytes = 4096, 1<<20
	t.Cleanup(func() { segmentBytes, maxSegmentBytes = prev, prevMax })
	for _, tc := range []struct{ snapshot, want int64 }{
		{0, 4096}, {4096, 4096}, {256 << 10, 256 << 10}, {2 << 20, 1 << 20},
	} {
		r := ring{lastSnapshotBytes: tc.snapshot}
		if got := r.rotationThreshold(); got != tc.want {
			t.Fatalf("snapshot %d: threshold %d, want %d", tc.snapshot, got, tc.want)
		}
	}
	segmentBytes = 2 << 20
	if got := (&ring{lastSnapshotBytes: 3 << 20}).rotationThreshold(); got != segmentBytes {
		t.Fatalf("overridden floor: %d", got)
	}
	segmentBytes = 4096
	f := newMemFixture(t)
	warnings := captureRingWarnings(t)
	p := f.open()
	f.send("quiet", strings.Repeat("x", 256<<10))
	in := p.in
	in.mu.Lock()
	if err := in.ring.rotate(&in.st); err != nil {
		t.Fatal(err)
	}
	snapshot := in.ring.lastSnapshotBytes
	if err := in.ring.append(&record{Kind: recordTx, Op: "churn"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.ring, segmentName(in.ring.seq))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opening, _, _ := bytes.Cut(raw, []byte{'\n'})
	in.mu.Unlock()
	f.kill(p)
	p = f.open()
	if p.in.ring.lastSnapshotBytes != int64(len(opening)+1) || p.in.ring.lastSnapshotBytes != snapshot {
		t.Fatalf("loaded snapshot bytes %d, want %d", p.in.ring.lastSnapshotBytes, snapshot)
	}
	if len(warnings()) != 0 {
		t.Fatalf("adaptive growth warned: %v", warnings())
	}
	maxSegmentBytes = 4096
	if err := p.in.ring.rotate(&p.in.st); err != nil {
		t.Fatal(err)
	}
	if len(warnings()) != 1 {
		t.Fatalf("oversize warnings: %v", warnings())
	}
}

func TestAdaptiveRotationWriteAmplification(t *testing.T) {
	prev, prevMax := segmentBytes, maxSegmentBytes
	segmentBytes, maxSegmentBytes = 4096, 1<<20
	t.Cleanup(func() { segmentBytes, maxSegmentBytes = prev, prevMax })
	f := newMemFixture(t)
	p := f.open()
	f.send("quiet", strings.Repeat("x", 255<<10))
	in := p.in
	in.mu.Lock()
	defer in.mu.Unlock()
	if err := in.ring.rotate(&in.st); err != nil {
		t.Fatal(err)
	}
	diskBytes := func() int64 {
		var total int64
		for _, path := range f.segments() {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			total += info.Size()
		}
		return total
	}
	before := diskBytes()
	counters := wsstate.FileIOCounters()
	var deltas int64
	for deltas < 256<<10 {
		old := in.ring.size
		if err := in.ring.append(&record{Kind: recordTx, Op: strings.Repeat("c", 1024)}); err != nil {
			t.Fatal(err)
		}
		deltas += in.ring.size - old
		in.maybeRotate()
	}
	after := wsstate.FileIOCounters()
	rotations := after["file_io_atomic_replace"] - counters["file_io_atomic_replace"]
	writes := diskBytes() - before
	ratio := float64(writes) / float64(deltas)
	t.Logf("delta_bytes=%d written_bytes=%d rotations=%d amplification=%.3fx", deltas, writes, rotations, ratio)
	if rotations < 1 || rotations > 2 || ratio > 2.2 {
		t.Fatalf("rotation amplification exceeded: %d, %.3fx", rotations, ratio)
	}
	if after["file_io_create_temp"]-counters["file_io_create_temp"] != rotations {
		t.Fatal("temp/rename counters differ")
	}
}
