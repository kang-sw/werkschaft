package wsdashboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// beatSnapshot is a hosted session's snapshot with a few subagents, observed
// models, and a streamed reply, stamped at updatedAt.
func beatSnapshot(tb testing.TB, updatedAt int64) wslive.Snapshot {
	tb.Helper()
	st := wslive.NewState("beat-session-key")
	st.SetAdapter("pi")
	apply := func(ev wslive.Event) {
		if _, err := st.Apply(ev, 1_000); err != nil {
			tb.Fatal(err)
		}
	}
	apply(wslive.Event{Kind: wslive.KindTurnStart})
	for i := range 12 {
		status := wslive.StatusRunning
		if i%3 == 0 {
			status = wslive.StatusDone
		}
		apply(wslive.Event{Kind: wslive.KindAgent, AgentID: fmt.Sprintf("pi:c%d", i), AgentKind: wslive.AgentKindPi,
			Label: fmt.Sprintf("child %d", i), Status: status, SessionKey: fmt.Sprintf("child-key-%d", i), Model: "m",
			Observed: &wslive.ModelObservation{ID: fmt.Sprintf("o%d", i), Model: "m", Source: "pi.assistant", At: int64(900 + i)}})
	}
	apply(wslive.Event{Kind: wslive.KindReply, Text: "working on it, session_key: beat-session-key"})
	return st.Snapshot(updatedAt)
}

// TestSetLiveHeartbeatReusesParse pins the idle-heartbeat dedupe: a publish
// whose snapshot differs from the held copy only in updatedAt reports no
// change and keeps the held parse (no reparse), yet serves the new
// updatedAt; a real change parses again and reports it.
func TestSetLiveHeartbeatReusesParse(t *testing.T) {
	var c SnapshotCache
	dir := t.TempDir()
	reply := "r-beat"
	path := wslive.SnapshotPath(SessionDir(dir, reply))
	held := func() parsedSnapshot {
		c.liveMu.Lock()
		defer c.liveMu.Unlock()
		return *c.live[path]
	}
	first := beatSnapshot(t, 10_000)
	if !c.SetLive(dir, reply, first) {
		t.Fatal("first copy must report a change")
	}
	p1 := held()
	beat := beatSnapshot(t, 40_000)
	if c.SetLive(dir, reply, beat) {
		t.Fatal("a heartbeat (only updatedAt moved) must report no change")
	}
	p2 := held()
	if p2.snap.UpdatedAt != 40_000 {
		t.Fatalf("heartbeat updatedAt = %d, want 40000", p2.snap.UpdatedAt)
	}
	if got := c.Snapshot(dir, reply); got == nil || got.UpdatedAt != 40_000 {
		t.Fatalf("served snapshot updatedAt = %v, want 40000", got)
	}
	if &p1.canonical[0] != &p2.canonical[0] {
		t.Fatal("heartbeat reparsed an unchanged snapshot")
	}
	// The reused copy equals a fresh parse of the beat's document.
	raw, _ := json.Marshal(beat)
	fresh, err := parseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fresh.snap, p2.snap) || string(fresh.canonical) != string(p2.canonical) || fresh.docOK != p2.docOK {
		t.Fatalf("reused copy differs from a fresh parse:\n%+v\n%+v", fresh.snap, p2.snap)
	}

	// The in-memory marker alone is a change, as before.
	beat.InProcessLive = true
	if !c.SetLive(dir, reply, beat) {
		t.Fatal("an InProcessLive flip must report a change")
	}
	if !held().snap.InProcessLive {
		t.Fatal("InProcessLive not served")
	}
	beat.InProcessLive = false
	if !c.SetLive(dir, reply, beat) {
		t.Fatal("an InProcessLive flip back must report a change")
	}

	// A real change parses again and is reported.
	changed := beatSnapshot(t, 70_000)
	changed.Adapter = "claude"
	if !c.SetLive(dir, reply, changed) {
		t.Fatal("a content change must report a change")
	}
	p3 := held()
	if p3.snap.Adapter != "claude" || p3.snap.UpdatedAt != 70_000 {
		t.Fatalf("changed copy = %q at %d", p3.snap.Adapter, p3.snap.UpdatedAt)
	}
	if &p3.canonical[0] == &p2.canonical[0] {
		t.Fatal("a content change kept the old parse")
	}

	// The fold marker follows each publish, a reused parse included.
	c.setLive(dir, reply, beatSnapshot(t, 100_000), true)
	c.setLive(dir, reply, beatSnapshot(t, 130_000), true)
	if p := held(); !p.folded || p.snap.UpdatedAt != 130_000 {
		t.Fatalf("folded = %v at %d", p.folded, p.snap.UpdatedAt)
	}
	c.setLive(dir, reply, beatSnapshot(t, 160_000), false)
	if p := held(); p.folded {
		t.Fatal("an unfolded publish kept the fold marker")
	}

	// ClearLive drops the copy: the next publish is a first copy again.
	c.ClearLive(dir, reply)
	if !c.SetLive(dir, reply, beatSnapshot(t, 190_000)) {
		t.Fatal("a copy after ClearLive must report a change")
	}
}

// BenchmarkSetLiveIdleHeartbeat is one hosted heartbeat's publish of an
// unchanged snapshot (only updatedAt moves).
func BenchmarkSetLiveIdleHeartbeat(b *testing.B) {
	var c SnapshotCache
	dir := b.TempDir()
	snap := beatSnapshot(b, 1)
	c.SetLive(dir, "r-beat", snap)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		snap.UpdatedAt = int64(i + 2)
		c.SetLive(dir, "r-beat", snap)
	}
}
