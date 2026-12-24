package wslive

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAgentActiveTimeAndSeed(t *testing.T) {
	st := NewState(ownerKey)
	apply := func(status string, at int64) {
		mustApply(t, st, Event{Kind: KindAgent, AgentID: "agent", Status: status}, at)
	}
	apply(StatusRunning, 1000)
	apply(StatusRunning, 1500) // repeated updates do not reset the segment
	apply(StatusDone, 3000)
	apply(StatusDone, 4000) // duplicate ends do not add time
	apply(StatusRunning, 9000)
	a := st.Snapshot(9500).Agents[0]
	if a.ActiveMs != 2000 || a.TurnStartedAt != 9000 {
		t.Fatalf("running: %+v", a)
	}
	apply(StatusFailed, 10000)
	a = st.Snapshot(11000).Agents[0]
	if a.ActiveMs != 3000 || a.TurnStartedAt != 0 {
		t.Fatalf("finished: %+v", a)
	}
	seeded := NewState(ownerKey)
	seeded.SeedFinished(st.Snapshot(11000))
	a = seeded.Snapshot(12000).Agents[0]
	if a.ActiveMs != 3000 || a.TurnStartedAt != 0 {
		t.Fatalf("seeded: %+v", a)
	}
	mustApply(t, seeded, Event{Kind: KindAgent, AgentID: "agent", Status: StatusRunning}, 20000)
	mustApply(t, seeded, Event{Kind: KindAgent, AgentID: "agent", Status: StatusDone}, 21000)
	if a = seeded.Snapshot(22000).Agents[0]; a.ActiveMs != 4000 {
		t.Fatalf("resumed seed: %+v", a)
	}
}

func TestAgentLastTurnStartedAtProjectionAndSeedFinished(t *testing.T) {
	st := NewState(ownerKey)
	if _, err := st.Apply(Event{Kind: KindAgent, LastTurnStartedAt: 1000}, 1000); err == nil {
		t.Fatal("lead event with LastTurnStartedAt must be rejected")
	}

	ev := Event{
		Kind:              KindAgent,
		AgentID:           "pi:child",
		AgentKind:         AgentKindPi,
		Status:            StatusRunning,
		ActivityStartedAt: 1000,
		TurnStartedAt:     1000,
		LastTurnStartedAt: 1000,
	}
	mustApply(t, st, ev, 1000)
	if a := st.Snapshot(1500).Agents[0]; a.LastTurnStartedAt != 1000 || a.TurnStartedAt != 1000 {
		t.Fatalf("running: %+v", a)
	}

	// Settled idle/holding row clears open-turn timing while keeping LastTurnStartedAt.
	ev.Status, ev.TurnStartedAt, ev.ActivityStartedAt, ev.ActiveMs, ev.Holding = StatusDone, 0, 0, 2000, true
	mustApply(t, st, ev, 3000)
	if a := st.Snapshot(3500).Agents[0]; a.LastTurnStartedAt != 1000 || a.TurnStartedAt != 0 || a.ActivityStartedAt != 0 {
		t.Fatalf("holding settled: %+v", a)
	}

	// Follow-up wakeup overwrites LastTurnStartedAt; subsequent failure preserves it.
	ev.Status, ev.TurnStartedAt, ev.ActivityStartedAt, ev.LastTurnStartedAt, ev.Holding = StatusRunning, 9000, 9000, 9000, false
	mustApply(t, st, ev, 9000)
	ev.Status, ev.TurnStartedAt, ev.ActivityStartedAt, ev.ActiveMs = StatusFailed, 0, 0, 3000
	mustApply(t, st, ev, 10000)

	snap := st.Snapshot(11000)
	raw, err := json.Marshal(snap.ForDisk())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"lastTurnStartedAt":9000`) {
		t.Fatalf("ForDisk JSON omitted lastTurnStartedAt: %s", raw)
	}
	var disk Snapshot
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	// SeedFinished carries LastTurnStartedAt on settled rows without restoring open-turn timing.
	disk.Agents[0].TurnStartedAt = 9999
	disk.Agents[0].ActivityStartedAt = 9999
	seeded := NewState(ownerKey)
	seeded.SeedFinished(disk)
	a := seeded.Snapshot(12000).Agents[0]
	if a.LastTurnStartedAt != 9000 || a.TurnStartedAt != 0 || a.ActivityStartedAt != 0 {
		t.Fatalf("seeded failed row = %+v", a)
	}

	// Zero LastTurnStartedAt is omitted from JSON (T0).
	evZero := Event{Kind: KindAgent, AgentID: "pi:legacy", AgentKind: AgentKindPi, Status: StatusDone, LastTurnStartedAt: -5}
	mustApply(t, seeded, evZero, 13000)
	for _, row := range seeded.Snapshot(13000).Agents {
		if row.ID == "pi:legacy" {
			b, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			if row.LastTurnStartedAt != 0 || strings.Contains(string(b), "lastTurnStartedAt") {
				t.Fatalf("legacy/negative row JSON = %s", b)
			}
		}
	}
}

func TestPiAgentAuthoritativeActiveTime(t *testing.T) {
	st := NewState(ownerKey)
	ev := Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning, TurnStartedAt: 1000}
	mustApply(t, st, ev, 1000)
	ev.ActiveMs, ev.TurnStartedAt = 2000, 0 // held, but idle
	mustApply(t, st, ev, 3000)
	if a := st.Snapshot(8000).Agents[0]; a.ActiveMs != 2000 || a.TurnStartedAt != 0 {
		t.Fatalf("held idle: %+v", a)
	}
	ev.TurnStartedAt = 9000
	mustApply(t, st, ev, 9000)
	ev.Status, ev.ActiveMs, ev.TurnStartedAt = StatusDone, 3000, 0
	mustApply(t, st, ev, 10000)
	if a := st.Snapshot(11000).Agents[0]; a.ActiveMs != 3000 || a.TurnStartedAt != 0 {
		t.Fatalf("finished: %+v", a)
	}
	b, err := json.Marshal(st.Snapshot(11000).Agents[0])
	if err != nil || !strings.Contains(string(b), `"activeMs":3000`) || strings.Contains(string(b), `"turnStartedAt"`) {
		t.Fatalf("JSON: %s, %v", b, err)
	}
}

// A hosted (Pi) row's timing is authoritative from the runner's events:
// an open union segment rides a held, turn-less wait, and the settled
// event that drains it overwrites the segment back to zero. Duplicate
// settled replays change nothing.
func TestAgentActivityUnionPiAuthoritativeProjection(t *testing.T) {
	st := NewState(ownerKey)
	ev := Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning,
		ActivityStartedAt: 1000, TurnStartedAt: 1000}
	mustApply(t, st, ev, 1000)

	// Own turn closed, background wait open: TurnStartedAt clears while
	// the union segment stays.
	ev.TurnStartedAt = 0
	ev.BackgroundTasks = 2
	ev.Holding = true
	mustApply(t, st, ev, 3000)
	if a := st.Snapshot(3000).Agents[0]; a.ActivityStartedAt != 1000 || a.TurnStartedAt != 0 || a.ActiveMs != 0 || a.BackgroundTasks != 2 {
		t.Fatalf("held wait: %+v", a)
	}

	// The drained settle carries the whole union (1000 -> 6000) once.
	ev.Status, ev.ActivityStartedAt, ev.ActiveMs, ev.BackgroundTasks, ev.Holding = StatusDone, 0, 5000, 0, false
	mustApply(t, st, ev, 6000)
	if a := st.Snapshot(6000).Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 5000 || a.TurnStartedAt != 0 {
		t.Fatalf("settled: %+v", a)
	}
	mustApply(t, st, ev, 7000)
	if a := st.Snapshot(7000).Agents[0]; a.ActiveMs != 5000 {
		t.Fatalf("duplicate settle replay: %+v", a)
	}

	// A later segment overwrites too, and an authoritative zero clears a
	// stale start instead of resurrecting it.
	ev.Status, ev.ActivityStartedAt, ev.ActiveMs = StatusRunning, 8000, 5000
	mustApply(t, st, ev, 8000)
	if a := st.Snapshot(8000).Agents[0]; a.ActivityStartedAt != 8000 || a.ActiveMs != 5000 {
		t.Fatalf("reopened segment: %+v", a)
	}
	ev.ActivityStartedAt, ev.ActiveMs = 0, 5500
	mustApply(t, st, ev, 9000)
	if a := st.Snapshot(9000).Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 5500 {
		t.Fatalf("authoritative zero overwrite: %+v", a)
	}
}

// Native (non-hosted) rows keep their existing running-span accumulation:
// authoritative Pi timing fields on their events are ignored.
func TestAgentActivityUnionNativeParity(t *testing.T) {
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindAgent, AgentID: "native1", Status: StatusRunning,
		ActiveMs: 7777, ActivityStartedAt: 1111, TurnStartedAt: 2222}, 1000)
	if a := st.Snapshot(1000).Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 0 || a.TurnStartedAt != 1000 {
		t.Fatalf("native running: %+v", a)
	}
	mustApply(t, st, Event{Kind: KindAgent, AgentID: "native1", Status: StatusDone,
		ActiveMs: 9999, ActivityStartedAt: 5555, TurnStartedAt: 4444}, 3000)
	if a := st.Snapshot(3000).Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 2000 || a.TurnStartedAt != 0 {
		t.Fatalf("native done: %+v", a)
	}
}

// The snapshot carries the open segment as an omitempty field: present
// while open, absent once drained, and round-tripped through a persisted
// snapshot file in an isolated directory.
func TestAgentActivityUnionSnapshotRoundTrip(t *testing.T) {
	st := NewState(ownerKey)
	ev := Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning,
		ActivityStartedAt: 1000, ActiveMs: 500, Holding: true}
	mustApply(t, st, ev, 2000)

	dir := t.TempDir()
	path := SnapshotPath(dir)
	write := func(snap Snapshot) []byte {
		t.Helper()
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return raw
	}

	raw := write(st.Snapshot(2000))
	if !strings.Contains(string(raw), `"activity_started_at":1000`) {
		t.Fatalf("open segment must persist in snapshot JSON: %s", raw)
	}
	read, err := ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if a := read.Agents[0]; a.ActivityStartedAt != 1000 || a.ActiveMs != 500 || a.TurnStartedAt != 0 {
		t.Fatalf("reopened open segment: %+v", a)
	}

	// Drained: the field disappears (omitempty) and settled time remains.
	ev.Status, ev.ActivityStartedAt, ev.ActiveMs, ev.Holding = StatusDone, 0, 2000, false
	mustApply(t, st, ev, 3000)
	raw = write(st.Snapshot(3000))
	if strings.Contains(string(raw), "activity_started_at") {
		t.Fatalf("drained snapshot must omit the segment field: %s", raw)
	}
	read, err = ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if a := read.Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 2000 {
		t.Fatalf("reopened drained snapshot: %+v", a)
	}

	// A finished row seeded from the drained snapshot keeps its settled
	// time and no segment.
	seeded := NewState(ownerKey)
	seeded.SeedFinished(read)
	if a := seeded.Snapshot(4000).Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 2000 {
		t.Fatalf("seeded drained row: %+v", a)
	}
}

// legacySnapshotAgentRewrite simulates a pre-change snapshot writer at the
// JSON level: it rewrites the known agent fields it understands
// (activeMs/status) and leaves every other member of the agent object —
// including the unknown activity_started_at — untouched. When dropSegment
// is set it instead models a fixed-struct writer that cannot retain the
// unknown member at all.
func legacySnapshotAgentRewrite(t *testing.T, snap Snapshot, activeMs int64, dropSegment bool) []byte {
	t.Helper()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	agents, ok := doc["agents"].([]any)
	if !ok || len(agents) != 1 {
		t.Fatalf("snapshot agents shape: %s", raw)
	}
	agent, ok := agents[0].(map[string]any)
	if !ok {
		t.Fatalf("agent shape: %s", raw)
	}
	agent["activeMs"] = float64(activeMs)
	if dropSegment {
		delete(agent, "activity_started_at")
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeRawSnapshot(t *testing.T, raw []byte) Snapshot {
	t.Helper()
	path := SnapshotPath(t.TempDir())
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// Snapshot-level downgrade matrix under the ticket's (6319) limits: a
// drained union downgrades exactly, an overlapping open segment is only
// retained (or, for a dropping writer, recovered by the authoritative
// reprojection event) with no exact-total promise.
func TestAgentActivityUnionLegacySnapshotDowngrade(t *testing.T) {
	t.Run("supported drained downgrade preserves exact totals", func(t *testing.T) {
		st := NewState(ownerKey)
		ev := Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusDone, ActiveMs: 2000}
		mustApply(t, st, ev, 3000)
		snap := st.Snapshot(3000)

		// The old writer adds its own-turn time (2000 -> 2500) to the
		// known activeMs field; there is no segment to lose.
		rewritten := legacySnapshotAgentRewrite(t, snap, 2500, false)
		if strings.Contains(string(rewritten), "activity_started_at") {
			t.Fatalf("drained rewrite must carry no segment: %s", rewritten)
		}
		read := writeRawSnapshot(t, rewritten)
		if a := read.Agents[0]; a.ActivityStartedAt != 0 || a.ActiveMs != 2500 {
			t.Fatalf("reopened drained snapshot: %+v", a)
		}

		// Seeding plus the authoritative reprojection keep the exact
		// settled total.
		seeded := NewState(ownerKey)
		seeded.SeedFinished(read)
		if a := seeded.Snapshot(4000).Agents[0]; a.ActiveMs != 2500 || a.ActivityStartedAt != 0 {
			t.Fatalf("seeded after downgrade: %+v", a)
		}
		mustApply(t, seeded, Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusDone, ActiveMs: 2500}, 5000)
		if a := seeded.Snapshot(5000).Agents[0]; a.ActiveMs != 2500 || a.ActivityStartedAt != 0 {
			t.Fatalf("reprojected after downgrade: %+v", a)
		}
	})

	t.Run("unsupported overlapping segment retained by overlay writer", func(t *testing.T) {
		st := NewState(ownerKey)
		ev := Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning,
			ActivityStartedAt: 1000, ActiveMs: 500, Holding: true}
		mustApply(t, st, ev, 2000)
		snap := st.Snapshot(2000)

		// The retaining legacy writer rewrites known activeMs (its own
		// overlapping add) and leaves the unknown segment member intact.
		rewritten := legacySnapshotAgentRewrite(t, snap, 1500, false)
		if !strings.Contains(string(rewritten), `"activity_started_at":1000`) {
			t.Fatalf("overlay writer must retain the segment member: %s", rewritten)
		}
		read := writeRawSnapshot(t, rewritten)
		if a := read.Agents[0]; a.ActivityStartedAt != 1000 {
			t.Fatalf("segment must reopen retained: %+v", a)
		}

		// SeedFinished skips the running row: the segment returns only
		// with the authoritative reprojection event, never from the
		// seeded snapshot alone. No exact total is asserted across the
		// old writer's overlap; the projection passes its values through.
		seeded := NewState(ownerKey)
		seeded.SeedFinished(read)
		if n := len(seeded.Snapshot(3000).Agents); n != 0 {
			t.Fatalf("running row must not seed, got %d agents", n)
		}
		mustApply(t, seeded, Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning,
			ActivityStartedAt: 1000, ActiveMs: 1500, Holding: true}, 3000)
		if a := seeded.Snapshot(3000).Agents[0]; a.ActivityStartedAt != 1000 || a.TurnStartedAt != 0 {
			t.Fatalf("reprojected segment: %+v", a)
		}
	})

	t.Run("unsupported overlapping segment dropped by fixed-struct writer", func(t *testing.T) {
		st := NewState(ownerKey)
		ev := Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning,
			ActivityStartedAt: 1000, ActiveMs: 500, Holding: true}
		mustApply(t, st, ev, 2000)
		snap := st.Snapshot(2000)

		rewritten := legacySnapshotAgentRewrite(t, snap, 1500, true)
		read := writeRawSnapshot(t, rewritten)
		if a := read.Agents[0]; a.ActivityStartedAt != 0 {
			t.Fatalf("fixed-struct writer must drop the segment: %+v", a)
		}

		// Snapshot timing is projected from hosted events, so the
		// authoritative reprojection restores the segment from the
		// runner's record even though the snapshot lost it.
		fresh := NewState(ownerKey)
		mustApply(t, fresh, Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Status: StatusRunning,
			ActivityStartedAt: 1000, ActiveMs: 1500, Holding: true}, 3000)
		if a := fresh.Snapshot(3000).Agents[0]; a.ActivityStartedAt != 1000 || a.TurnStartedAt != 0 {
			t.Fatalf("reprojection recovered segment: %+v", a)
		}
	})
}
