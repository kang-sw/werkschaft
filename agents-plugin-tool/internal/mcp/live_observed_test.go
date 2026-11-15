package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestObservedIntakePersistsAcrossReconnectAndLegacySnapshotRewrite(t *testing.T) {
	f := newLiveFixture(t, true)
	fastLive(t, time.Hour) // no timer/git/heartbeat races: inspect the intake state
	t.Cleanup(f.server.live.close)
	evidence := func(id, model string, at int64) map[string]any {
		return map[string]any{"kind": "status", "context": map[string]any{"tokens": 1234, "window": 200000}, "observed": map[string]any{"id": id, "model": model, "source": "pi.assistant", "at": at, "outputTps": 42}}
	}
	out := intake(t, f.server, f.keyA, map[string]any{"kind": "reset"}, map[string]any{"kind": "turn_start", "at": 50}, evidence("a", "old", 100), evidence("b", "new", 200), map[string]any{"kind": "turn_end", "at": 300})
	if !strings.Contains(out, "ok: 5 of 5 events applied") {
		t.Fatal(out)
	}
	dir := f.sessionDir(f.replyA)
	records, err := wslive.ReadObserved(dir)
	if err != nil || len(records) != 2 {
		t.Fatalf("persisted records: %+v %v", records, err)
	}
	snap := f.server.live.existing(f.keyA).state.Snapshot(400)
	if snap.Lead.LastTurnOutput == nil || snap.Lead.LastTurnOutput.At != 200 || snap.Usage.Context == nil || *snap.Usage.Context.Tokens != 1234 {
		t.Fatalf("intake evidence/usage: %+v", snap)
	}
	// Model/effort legacy lead telemetry remains refused, while unknown optional
	// evidence fields remain tolerated and don't alter BatchView JSON.
	out = intake(t, f.server, f.keyA, map[string]any{"kind": "agent", "model": "request-alias"})
	if !strings.Contains(out, "the lead takes only batches and caption") {
		t.Fatal(out)
	}
	f.server.live.close()
	legacy := wslive.Snapshot{SchemaVersion: 1, ReplyID: f.replyA, Adapter: "pi", Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(wslive.SnapshotPath(dir), raw, 0600); err != nil {
		t.Fatal(err)
	}
	// A reconstructed typed writer discarded optional snapshot evidence; this
	// new intake writer recovers from the separate immutable metadata store.
	replay := evidence("b", "new", 999)
	replay["futureOptional"] = map[string]any{"ignored": true}
	intake(t, f.server, f.keyA, map[string]any{"kind": "reset"}, replay)
	got := f.server.live.existing(f.keyA).state.Snapshot(1000).Lead.Observed
	if got == nil || got.Current.At != 200 || len(got.History) != 2 {
		t.Fatalf("reconnect fabricated a change: %+v", got)
	}
	// Another registered session stays independent.
	intake(t, f.server, f.keyB, map[string]any{"kind": "reset"})
	if f.server.live.existing(f.keyB).state.Snapshot(1000).Lead.Observed != nil {
		t.Fatal("borrowed another session's evidence")
	}
}
