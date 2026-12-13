package wsdashboard

import (
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Compare the existing promotion write with and without the delivery hook.
// The hook reads the same RAM-only projection that hosted admission consumes.
func TestSquadAmbientProjectionOperationCounts(t *testing.T) {
	d, now := squadFixture(t)
	d.dir = t.TempDir()
	d.layout = openRailLayoutStore(d.dir)
	root := filepath.Clean("/plain")
	for _, id := range []string{"a", "b"} {
		s := squadSession(id, root, "/bare", *now)
		s.GitCommonDir = filepath.Clean("/bare")
		squadPut(d, s)
	}
	facts := railFactsOf(RailView{Workspaces: []RailWorkspace{{Path: root, Sessions: []RailRow{{ReplyID: "a", Live: true}, {ReplyID: "b", Live: true}}}}})
	squadWant(t, d, "a", "a")
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 100 {
		squadWant(t, d, "a", "a")
	}
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("hot reads: %d", n)
	}
	promote := func(id, beforeID string) int64 {
		t.Helper()
		start := wsstate.FileIOCounters()["file_io_total"]
		answer, err := d.layout.apply(railLayoutRequest{Op: "move", RID: id, Before: beforeID}, facts, true)
		if err != nil || !answer.Changed {
			t.Fatalf("promotion: %+v %v", answer, err)
		}
		d.squadDirty()
		squadWant(t, d, id, id)
		return wsstate.FileIOCounters()["file_io_total"] - start
	}
	baseline := promote("b", "a")
	notifications := 0
	d.SetSquadChanged(func() { notifications++; squadWant(t, d, "a", "a") })
	after := promote("a", "b")
	if baseline != after || notifications != 1 {
		t.Fatalf("before=%d after=%d notifications=%d", baseline, after, notifications)
	}
	t.Logf("promotion file operations: before hook=%d after hook=%d; hot projection reads=0; notification extra=0", baseline, after)
}
