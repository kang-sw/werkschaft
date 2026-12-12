package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSnapshotLastKnownPathAllocations(t *testing.T) {
	dir, id := t.TempDir(), "pointer-session"
	path := wslive.SnapshotPath(SessionDir(dir, id))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"adapter":"claude","updatedAt":1000}`), 0600); err != nil {
		t.Fatal(err)
	}
	var key string
	baseline := testing.AllocsPerRun(1000, func() { key = wslive.SnapshotPath(SessionDir(dir, id)) })
	if key != path {
		t.Fatal("incorrect path baseline")
	}
	for _, live := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "live"}[live], func(t *testing.T) {
			var c SnapshotCache
			if live {
				c.SetLive(dir, id, wslive.Snapshot{Adapter: "claude", UpdatedAt: 1000})
			} else if c.snapshotWithoutObserved(dir, id) == nil {
				t.Fatal("cold load failed")
			}
			previous := c.lastKnown(dir, id)
			var got *wslive.Snapshot
			allocs := testing.AllocsPerRun(1000, func() { got = c.lastKnown(dir, id) })
			if got == nil || got != previous {
				t.Fatal("cached reads must share immutable value")
			}
			t.Logf("lastKnown allocations=%g path baseline=%g", allocs, baseline)
			if allocs > baseline {
				t.Fatalf("cached allocations %g exceed path baseline %g", allocs, baseline)
			}
			if railSnapshotChanged(got, pageReader{snapshots: &c, dir: dir}, id, time.UnixMilli(1000)) {
				t.Fatal("same cached pointer changed rail stamp")
			}
		})
	}
}

func TestSetLiveImmutableHeartbeat(t *testing.T) {
	dir, id := t.TempDir(), "cow-session"
	calls := 0
	c := SnapshotCache{parse: func(raw []byte) (parsedSnapshot, error) { calls++; return parseSnapshot(raw) }}
	first := beatSnapshot(t, 1000)
	first.InProcessLive = true
	if !c.setLive(dir, id, first, true) || calls != 1 {
		t.Fatalf("first publish parse count=%d", calls)
	}
	previous := c.lastKnown(dir, id)
	raw, _ := json.Marshal(previous)
	unchanged := func() bool {
		now, err := json.Marshal(previous)
		return err == nil && bytes.Equal(raw, now) && previous.InProcessLive
	}
	oldParsed, _ := c.foldedCopy(wslive.SnapshotPath(SessionDir(dir, id)))
	first.UpdatedAt = 2000
	if c.setLive(dir, id, first, false) || calls != 1 {
		t.Fatalf("heartbeat parsed: calls=%d", calls)
	}
	fresh := c.lastKnown(dir, id)
	if fresh == previous || fresh.UpdatedAt != 2000 || previous.UpdatedAt != 1000 {
		t.Fatal("heartbeat did not replace immutable wrapper")
	}
	if !unchanged() || !oldParsed.folded {
		t.Fatal("heartbeat mutated retained snapshot or fold marker")
	}
	if _, folded := c.foldedCopy(wslive.SnapshotPath(SessionDir(dir, id))); folded {
		t.Fatal("new wrapper retained old fold marker")
	}
	if railSnapshotChanged(previous, pageReader{snapshots: &c, dir: dir}, id, time.UnixMilli(2000)) {
		t.Fatal("owned heartbeat changed rail presence stamp")
	}
	first.Adapter = "claude"
	first.UpdatedAt = 3000
	if !c.setLive(dir, id, first, false) || calls != 2 {
		t.Fatalf("content change parse count=%d", calls)
	}
	if got := c.lastKnown(dir, id); got.Adapter != "claude" || got.UpdatedAt != 3000 {
		t.Fatal("content change missing")
	}
	if !unchanged() {
		t.Fatal("content change mutated retained snapshot")
	}
	// Caller-owned slices remain independent of the cache's decoded data.
	first.Agents[0].Label = "caller mutation"
	if c.lastKnown(dir, id).Agents[0].Label == "caller mutation" {
		t.Fatal("caller slice aliases cached snapshot")
	}
}
