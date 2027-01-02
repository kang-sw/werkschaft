package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSpawnProjectionStateMatchesMemoryState(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	r := NewRunner(Options{Now: func() time.Time { return now }, Dir: t.TempDir()})
	execCounts := map[string]int{"kid": 1}
	r.exec.live.Store(&execCounts)

	tokens, tps, obsTps := 12_345.0, 42.5, 38.25
	obs := []wslive.ModelObservation{
		{ID: "o1", Model: "m-obs", Source: "pi.assistant", At: 100, Effort: "high", OutputTps: &obsTps},
	}
	latest := obs[0]
	batches := []wslive.BatchView{{
		Epoch:     "ep",
		Seq:       3,
		ToolNames: []string{"fs_read"},
		CallCount: 1,
		StartedAt: 10,
		EndedAt:   20,
		Calls:     []wslive.BatchCall{{Name: "fs_read", StartedAt: 10, EndedAt: 20}},
	}}

	assertProjectedParity := func(t *testing.T, name string, c *conv) {
		t.Helper()
		got := c.spawnProjectionState()
		want := c.memoryState()
		gotEv := SpawnAgentEvents(got, "k")
		wantEv := SpawnAgentEvents(want, "k")
		if !reflect.DeepEqual(gotEv, wantEv) {
			t.Fatalf("%s: SpawnAgentEvents mismatch:\n got=%+v\nwant=%+v", name, gotEv, wantEv)
		}
		if got.ID != want.ID || got.Status != want.Status || got.Tier != want.Tier ||
			got.Compactions != want.Compactions || got.CompactOrigin != want.CompactOrigin ||
			got.CompactionWarnings != want.CompactionWarnings {
			t.Fatalf("%s: core fields differ:\n got=%+v\nwant=%+v", name, got, want)
		}
		if c.compactionWarnings() != want.CompactionWarnings {
			t.Fatalf("%s: compactionWarnings=%d want %d", name, c.compactionWarnings(), want.CompactionWarnings)
		}
	}

	makeChild := func(id string) *conv {
		c := &conv{
			r: r,
			rec: Record{
				ReplyID:           id,
				WSKey:             id + "-wskey",
				Backend:           "pi",
				Model:             "m-base",
				Effort:            "medium",
				Label:             "worker-label",
				Tier:              "small",
				TierBundle:        "bundle-a",
				TierBundleTier:    "tier-a",
				ActiveMs:          500,
				LastTurnStartedAt: 200,
				TurnOpen:          true,
				TurnStartedAt:     300,
				ActivityStartedAt: 150,
				Parent:            &ParentRef{Kind: ParentConversation, ReplyID: "parent"},
				Mail:              []string{"m1"},
				Queued:            []QueuedInput{{}},
				Reports:           []string{"r1"},
				ExtChatAccess:     []string{"ext1"},
			},
			turn:               true,
			holding:            true,
			holdingShell:       true,
			held:               2,
			lastErr:            "boom",
			unrequestedCmdWarn: "cmd-warn",
			contextTokens:      &tokens,
			contextWindow:      200_000,
			contextCompaction:  &wslive.UsageCompaction{Soft: 120_000, Hard: 180_000, Milestones: []int64{100_000, 150_000}, AdvisoryEnabled: true},
			cmpActive:          true,
			cmpCount:           3,
			cmpLast:            wslive.CompactOriginAuto,
			cmpWarn:            2,
			observed:           &latest,
			observations:       obs,
			batches:            batches,
			outputTps:          &tps,
			bgTasks:            4,
		}
		return c
	}

	t.Run("running-full-fields", func(t *testing.T) {
		c := makeChild("kid")
		assertProjectedParity(t, "running", c)
	})

	t.Run("pirpc-selection-override", func(t *testing.T) {
		c := makeChild("kid")
		m := &pirpcMapper{}
		m.selection.Store(&piModelSnapshot{window: 500_000})
		c.proc = &pirpcProcess{streamProcess: &streamProcess{}, m: m}
		assertProjectedParity(t, "pirpc-selection", c)
		st := c.spawnProjectionState()
		if st.ContextWindow != 500_000 || st.ContextCompaction != nil {
			t.Fatalf("selection override not applied: window=%d comp=%+v", st.ContextWindow, st.ContextCompaction)
		}
	})

	t.Run("pending-companion-choice", func(t *testing.T) {
		c := makeChild("kid")
		c.pendingCompanionChoice = &companionChoiceReadback{
			backend: "codex", model: "m-next", effort: "high",
			tier: "large", tierBundle: "bundle-b", tierBundleTier: "tier-b",
		}
		assertProjectedParity(t, "companion-choice", c)
	})

	t.Run("wake-blocked-and-idle", func(t *testing.T) {
		c := makeChild("kid")
		c.turn = false
		c.releasedCheckout = "/released/worktree"
		assertProjectedParity(t, "wake-blocked", c)
		if !c.spawnProjectionState().WakeBlocked {
			t.Fatal("expected WakeBlocked=true")
		}
	})

	t.Run("closed-and-handed-off", func(t *testing.T) {
		c := makeChild("kid")
		c.closed = true
		c.rec.ClosedAt = now.Format(time.RFC3339)
		assertProjectedParity(t, "closed", c)

		c2 := makeChild("kid2")
		c2.closed = true
		c2.rec.ClosedAt = ""
		c2.rec.HandedOffAt = now.Format(time.RFC3339)
		assertProjectedParity(t, "handed-off", c2)
	})

	t.Run("memoryWSKeyOf-parity", func(t *testing.T) {
		res := makeChild("res")
		r.mu.Lock()
		r.convs["res"] = res
		r.closed = map[string]Record{"cls": {ReplyID: "cls", WSKey: "cls-key"}}
		r.closedIndex = map[string]closedSummary{"cold": {wsKey: "cold-key", state: State{ID: "cold"}}}
		r.mu.Unlock()
		for _, id := range []string{"res", "cls", "cold", "missing"} {
			gotKey, gotOK := r.memoryWSKeyOf(id)
			wantRec, wantOK := r.memoryRecordOf(id)
			if gotOK != wantOK || gotKey != wantRec.WSKey {
				t.Fatalf("%s: memoryWSKeyOf=(%q,%v) want (%q,%v)", id, gotKey, gotOK, wantRec.WSKey, wantOK)
			}
		}
	})
}

func TestSeedSpawnRowsPreSkipParityAndFailClosed(t *testing.T) {
	t.Run("wskey-change-invalidates", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "kid", "parent", "a")
		seedNow(parent)
		if !parent.live.seedPrevFromSpawn {
			t.Fatal("seedSpawnRows did not mark seedPrevFromSpawn")
		}
		rev := parent.live.stateRev
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("unchanged pass re-applied")
		}
		child.mu.Lock()
		child.rec.WSKey = "kid-key-rotated"
		child.mu.Unlock()
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("WSKey change was skipped by pre-skip")
		}
		if got := parent.live.seedPrevEvidence[0].sessionKey; got != "kid-key-rotated" {
			t.Fatalf("updated sessionKey = %q, want kid-key-rotated", got)
		}
	})

	t.Run("pirpc-selection-override-invalidates", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "kid", "parent", "a")
		m := &pirpcMapper{}
		m.selection.Store(&piModelSnapshot{window: 100_000})
		child.proc = &pirpcProcess{streamProcess: &streamProcess{}, m: m}
		child.contextWindow = 100_000
		child.contextCompaction = &wslive.UsageCompaction{Soft: 50_000, Hard: 80_000}

		seedNow(parent)
		rev := parent.live.stateRev
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("unchanged pirpc pass re-applied")
		}

		// Window override clears ContextCompaction and changes ContextWindow.
		m.selection.Store(&piModelSnapshot{window: 250_000})
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("pi.m.selection window change was skipped")
		}
		row, ok := seedRow(parent, "pi:kid")
		if !ok || row.ContextWindow != 250_000 || row.ContextCompaction != nil {
			t.Fatalf("row after selection change = %+v ok=%v", row, ok)
		}
	})

	t.Run("parked-nonresident-liveexec-invalidates", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		rec := Record{
			ReplyID: "parkedkid", WSKey: "parkedkid-key", Backend: "pi", Root: r.opts.Dir,
			CreatedAt: "a", ClosedAt: "",
			Parent: &ParentRef{Kind: ParentConversation, ReplyID: "parent"},
		}
		st := closedState(rec)
		st.Status = StatusIdle
		r.mu.Lock()
		r.storeHydratedClosedLocked(rec, st)
		if r.parked == nil {
			r.parked = map[string]bool{}
		}
		r.parked["parkedkid"] = true
		r.indexChildLocked(rec)
		r.mu.Unlock()

		seedNow(parent)
		rev := parent.live.stateRev
		row, ok := seedRow(parent, "pi:parkedkid")
		if !ok || row.Alive {
			t.Fatalf("initial parked row = %+v ok=%v", row, ok)
		}
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("unchanged parked pass re-applied")
		}

		// Live exec appears on parked nonresident child -> Alive turns true.
		counts := map[string]int{"parkedkid": 1}
		r.exec.live.Store(&counts)
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("parked observedExecLive change was skipped")
		}
		row, ok = seedRow(parent, "pi:parkedkid")
		if !ok || !row.Alive {
			t.Fatalf("parked row with live exec = %+v ok=%v", row, ok)
		}
	})

	t.Run("compaction-floors-and-warnings-seeded-before-preskip", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "kid", "parent", "a")
		child.cmpCount, child.cmpLast, child.cmpWarn = 3, wslive.CompactOriginAuto, 2

		seedNow(parent)
		rev := parent.live.stateRev

		// Rewind child counters (simulating restarted runner); pre-skip must
		// still run compaction floor seeding before returning unchanged.
		child.mu.Lock()
		child.cmpCount, child.cmpLast, child.cmpWarn = 0, "", 0
		child.mu.Unlock()

		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatalf("identical projection after floor seeding re-applied: rev %d -> %d", rev, parent.live.stateRev)
		}
		if n, origin := child.compactionCount(); n != 3 || origin != wslive.CompactOriginAuto {
			t.Fatalf("compaction floor not seeded: %d %q", n, origin)
		}
		if got := child.compactionWarnings(); got != 2 {
			t.Fatalf("compactionWarnings floor not seeded: %d", got)
		}
	})

	t.Run("evict-restore-and-restore-miss", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		for i := range wslive.FinishedAgentCap + 2 {
			addSeedChild(r, fmt.Sprintf("kid-%02d", i), "parent", fmt.Sprintf("2026-01-01T00:%02d:00Z", i))
		}
		seedNow(parent)
		rev := parent.live.stateRev
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("unchanged bounded selection re-applied")
		}
		if _, ok := seedRow(parent, "pi:kid-02"); !ok {
			t.Fatal("expected kid-02 in initial newest-5 idle window")
		}

		// Adding a newer idle child pushes kid-02 out of FinishedAgentCap, so
		// omitted includes pi:kid-02 and EvictSpawnRows evicts and fences it.
		addSeedChild(r, "kid-07", "parent", "2026-01-01T00:07:00Z")
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("evict pass was skipped")
		}
		if _, ok := seedRow(parent, "pi:kid-02"); ok {
			t.Fatal("omitted older idle child pi:kid-02 was not evicted")
		}
		if _, ok := seedRow(parent, "pi:kid-07"); !ok {
			t.Fatal("newer idle child pi:kid-07 was not added")
		}
		// Prove pi:kid-02 is genuinely fenced in wslive.State.evicted: a direct
		// non-running event must be dropped while the eviction fence is active.
		fencedRes, err := parent.live.st.Apply(SpawnAgentEvent(r.convs["kid-02"].spawnProjectionState(), "kid-02-key"), 1_000_000)
		if err != nil {
			t.Fatalf("Apply(fenced idle row): %v", err)
		}
		if fencedRes.Changed {
			t.Fatal("expected evicted fence to drop non-running event for pi:kid-02")
		}
		if _, ok := seedRow(parent, "pi:kid-02"); ok {
			t.Fatal("fenced pi:kid-02 re-entered AgentRows without RestoreSpawnRows")
		}

		// Attach a running grandchild under idle kid-02: kid-02 itself stays
		// non-running (StatusDone) but becomes a protected ancestor, so
		// seedSpawnRows must set restoreMiss=true and call RestoreSpawnRows to
		// clear pi:kid-02's eviction fence before applying its idle event.
		rev = parent.live.stateRev
		gc := addSeedChild(r, "gc-02", "kid-02", "2026-01-01T00:08:00Z")
		gc.turn = true
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("restore pass for fenced idle ancestor was skipped")
		}
		if _, ok := seedRow(parent, "pi:kid-02"); !ok {
			t.Fatal("fenced idle ancestor pi:kid-02 was not restored via RestoreSpawnRows")
		}
		if _, ok := seedRow(parent, "pi:gc-02"); !ok {
			t.Fatal("running grandchild pi:gc-02 was not materialized")
		}

		// Steady pass after restoration pre-skips cleanly.
		rev = parent.live.stateRev
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("steady pass after restoration re-applied")
		}
	})

	t.Run("closed-hydration-preserves-side-effect-before-preskip", func(t *testing.T) {
		entered := make(chan struct{}, 2)
		var reads atomic.Int64
		r, parent := seedTestTree(t, Options{Dir: t.TempDir(), closedSnapshotRead: func(string) {
			reads.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
		}})
		rec := Record{
			ReplyID: "closedkid", WSKey: "closedkid-key", Backend: "pi", Root: r.opts.Dir,
			CreatedAt: "a", ClosedAt: "2026-01-01T00:00:00Z",
			Parent: &ParentRef{Kind: ParentConversation, ReplyID: "parent"},
		}
		r.mu.Lock()
		r.storeClosedLocked(rec, closedState(rec))
		r.indexChildLocked(rec)
		r.mu.Unlock()
		parent.live.applyQuietBatch(SpawnAgentEvents(closedState(rec), rec.WSKey))

		seedNow(parent)
		wstestutil.WaitSignal(t, "first hydration", entered)
		wstestutil.Wait(t, "first hydration finishes", func() (bool, string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return !r.closedHydrationRunning, "still running"
		})
		rev := parent.live.stateRev

		r.mu.Lock()
		s := r.closedIndex["closedkid"]
		s.hydrated = false
		r.closedIndex["closedkid"] = s
		r.mu.Unlock()

		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("identical closed pass re-applied")
		}
		wstestutil.WaitSignal(t, "second hydration on preskip", entered)
		wstestutil.Wait(t, "second hydration finishes", func() (bool, string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return !r.closedHydrationRunning, "still running"
		})
		if reads.Load() != 2 {
			t.Fatalf("reads = %d, want 2", reads.Load())
		}
	})

	t.Run("stateRev-agentRowsMatch-and-generic-storeSeedProjection-fail-closed", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		addSeedChild(r, "kid", "parent", "a")
		seedNow(parent)

		rows := map[string]wslive.AgentRow{}
		for _, row := range parent.live.st.AgentRows() {
			rows[row.ID] = row
		}
		cands := []spawnRowCandidate{{
			st:      r.convs["kid"].spawnProjectionState(),
			wsKey:   "kid-key",
			agentID: "pi:kid",
		}}
		if !parent.live.seedCandidatesUnchanged(cands, false, rows, false) {
			t.Fatal("expected pre-skip hit on identical candidate")
		}

		// evicted=true and restoreMiss=true must fail closed even when candidates,
		// stateRev, and rows otherwise match.
		if parent.live.seedCandidatesUnchanged(cands, true, rows, false) {
			t.Fatal("evicted=true did not fail closed")
		}
		if parent.live.seedCandidatesUnchanged(cands, false, rows, true) {
			t.Fatal("restoreMiss=true did not fail closed")
		}

		// stateRev drift fails closed.
		parent.live.stateRev++
		if parent.live.seedCandidatesUnchanged(cands, false, rows, false) {
			t.Fatal("stateRev drift did not fail closed")
		}
		parent.live.stateRev--

		// AgentRows divergence fails closed.
		badRows := map[string]wslive.AgentRow{"pi:kid": {ID: "pi:kid", Compactions: 99}}
		if parent.live.seedCandidatesUnchanged(cands, false, badRows, false) {
			t.Fatal("AgentRows mismatch did not fail closed")
		}

		// Generic storeSeedProjection (not storeSpawnSeedProjection) clears
		// seedPrevFromSpawn so pre-skip fails closed.
		parent.live.storeSeedProjection(SpawnAgentEvents(cands[0].st, cands[0].wsKey))
		if parent.live.seedPrevFromSpawn {
			t.Fatal("generic storeSeedProjection set seedPrevFromSpawn")
		}
		if parent.live.seedCandidatesUnchanged(cands, false, rows, false) {
			t.Fatal("pre-skip hit without seedPrevFromSpawn")
		}
	})

	t.Run("batches-nested-fields-invalidate-cache-and-preskip", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "kid", "parent", "a")
		child.turn = true
		child.batches = []wslive.BatchView{{
			Epoch:      "ep",
			Seq:        1,
			ToolNames:  []string{"fs_read"},
			CallCount:  1,
			StartedAt:  10,
			Generating: &wslive.GeneratingView{Kind: wslive.PhaseTool, ToolName: "fs_read", PhaseStartedAt: 10, Chars: 5},
			Calls:      []wslive.BatchCall{{Name: "fs_read", StartedAt: 10}},
		}}
		seedNow(parent)
		rev := parent.live.stateRev
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("unchanged batch pass re-applied")
		}

		// 1. Nested BatchCall mutation invalidates seedBatchCache (lookup misses).
		mutCalls := cloneBatchViews(child.batches)
		mutCalls[0].Calls[0].Name = "fs_grep"
		if _, ok := parent.live.seedBatchCache.lookup("pi:kid", mutCalls); ok {
			t.Fatal("BatchCall change hit seedBatchCache")
		}

		// 2. ToolNames change invalidates cache & triggers real apply.
		child.batches = cloneBatchViews(child.batches)
		child.batches[0].ToolNames = []string{"fs_grep"}
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("ToolNames change was skipped")
		}
		row, ok := seedRow(parent, "pi:kid")
		if !ok || len(row.Batches) != 1 || !reflect.DeepEqual(row.Batches[0].ToolNames, []string{"fs_grep"}) {
			t.Fatalf("row batches after ToolNames change = %+v ok=%v", row.Batches, ok)
		}

		// 3. Generating field change invalidates cache & triggers real apply.
		rev = parent.live.stateRev
		child.batches = cloneBatchViews(child.batches)
		child.batches[0].Generating.Chars = 99
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("Generating change was skipped")
		}
		row, _ = seedRow(parent, "pi:kid")
		if row.Batches[0].Generating == nil || row.Batches[0].Generating.Chars != 99 {
			t.Fatalf("row batches after Generating change = %+v", row.Batches)
		}

		// 4. Running view change invalidates cache & triggers real apply.
		rev = parent.live.stateRev
		child.batches = cloneBatchViews(child.batches)
		child.batches[0].Generating = nil
		child.batches[0].Running = &wslive.RunningView{ToolName: "fs_grep", ArgsPreview: "pattern", StartedAt: 12, Done: 1}
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("Running change was skipped")
		}
		row, _ = seedRow(parent, "pi:kid")
		if row.Batches[0].Running == nil || row.Batches[0].Running.ToolName != "fs_grep" || row.Batches[0].Running.ArgsPreview != "pattern" || row.Batches[0].Running.Done != 1 {
			t.Fatalf("row batches after Running change = %+v", row.Batches)
		}
	})

	t.Run("observations-changes-invalidate-preskip", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "kid", "parent", "a")
		tps1, tps2 := 10.0, 20.0
		child.observations = []wslive.ModelObservation{
			{ID: "o1", Model: "m1", Source: "pi.assistant", At: 1, OutputTps: &tps1},
			{ID: "o2", Model: "m1", Source: "pi.assistant", At: 2, OutputTps: &tps1},
		}
		seedNow(parent)
		rev := parent.live.stateRev
		seedNow(parent)
		if parent.live.stateRev != rev {
			t.Fatal("unchanged observations pass re-applied")
		}

		// OutputTps change.
		child.observations = []wslive.ModelObservation{
			{ID: "o1", Model: "m1", Source: "pi.assistant", At: 1, OutputTps: &tps1},
			{ID: "o2", Model: "m1", Source: "pi.assistant", At: 2, OutputTps: &tps2},
		}
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("observation OutputTps change was skipped")
		}

		// Model change.
		rev = parent.live.stateRev
		child.observations = []wslive.ModelObservation{
			{ID: "o1", Model: "m1", Source: "pi.assistant", At: 1, OutputTps: &tps1},
			{ID: "o2", Model: "m2", Source: "pi.assistant", At: 2, OutputTps: &tps2},
		}
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("observation Model change was skipped")
		}

		// Order change (swapping o1 and o2).
		rev = parent.live.stateRev
		child.observations = []wslive.ModelObservation{
			{ID: "o2", Model: "m2", Source: "pi.assistant", At: 2, OutputTps: &tps2},
			{ID: "o1", Model: "m1", Source: "pi.assistant", At: 1, OutputTps: &tps1},
		}
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("observation order change was skipped")
		}

		// Count change.
		rev = parent.live.stateRev
		child.observations = child.observations[:1]
		seedNow(parent)
		if parent.live.stateRev == rev {
			t.Fatal("observation count change was skipped")
		}
	})
}

func TestSeedBatchCacheCapsEvictionAndSingleChildReuse(t *testing.T) {
	t.Run("entry-cap-and-byte-cap", func(t *testing.T) {
		var cache seedBatchCache
		cache.beginPass()
		for i := range seedBatchCacheMaxEntries + 20 {
			id := fmt.Sprintf("pi:a-%04d", i)
			views := []wslive.BatchView{{Epoch: id, Seq: int64(i + 1), ToolNames: []string{"do"}, CallCount: 1}}
			raw := cache.getOrMarshal(id, views)
			if len(raw) != 1 || cap(raw) != 1 {
				t.Fatalf("raw not clipped: len=%d cap=%d", len(raw), cap(raw))
			}
			if len(cache.entries) > seedBatchCacheMaxEntries {
				t.Fatalf("entries %d exceeded cap %d", len(cache.entries), seedBatchCacheMaxEntries)
			}
			if cache.bytes > seedBatchCacheMaxBytes {
				t.Fatalf("bytes %d exceeded cap %d", cache.bytes, seedBatchCacheMaxBytes)
			}
		}
		if len(cache.entries) != seedBatchCacheMaxEntries {
			t.Fatalf("entries = %d, want %d", len(cache.entries), seedBatchCacheMaxEntries)
		}
		// Oldest evicted entry misses lookup (fails closed).
		if _, ok := cache.lookup("pi:a-0000", []wslive.BatchView{{Epoch: "pi:a-0000", Seq: 1, ToolNames: []string{"do"}, CallCount: 1}}); ok {
			t.Fatal("evicted entry still hit cache")
		}

		// Byte cap enforcement with large entries (~200 KiB each).
		cache.clear()
		cache.beginPass()
		bigEpoch := strings.Repeat("x", 200<<10)
		for i := range 10 {
			id := fmt.Sprintf("pi:big-%d", i)
			views := []wslive.BatchView{{Epoch: bigEpoch, Seq: int64(i)}}
			cache.getOrMarshal(id, views)
			if cache.bytes > seedBatchCacheMaxBytes {
				t.Fatalf("cache bytes %d exceeded %d", cache.bytes, seedBatchCacheMaxBytes)
			}
		}
		if len(cache.entries) == 0 || len(cache.entries) >= 10 {
			t.Fatalf("expected byte-cap eviction, entries=%d bytes=%d", len(cache.entries), cache.bytes)
		}

		// Single entry exceeding 1 MiB is never cached.
		oversized := []wslive.BatchView{{Epoch: strings.Repeat("y", seedBatchCacheMaxBytes+1024)}}
		cache.getOrMarshal("pi:huge", oversized)
		if _, ok := cache.lookup("pi:huge", oversized); ok {
			t.Fatal("single over-budget entry was cached")
		}
	})

	t.Run("single-child-change-reuses-unchanged-batch-json-and-matches-uncached", func(t *testing.T) {
		now := func() time.Time { return time.UnixMilli(2_000_000) }
		r, parent := seedTestTree(t, Options{Now: now})
		c1 := addSeedChild(r, "kid1", "parent", "a")
		c2 := addSeedChild(r, "kid2", "parent", "b")
		c1.turn, c2.turn = true, true
		c1.batches = []wslive.BatchView{{Epoch: "e1", Seq: 1, ToolNames: []string{"fs_read"}, CallCount: 1, StartedAt: 1, EndedAt: 2}}
		c2.batches = []wslive.BatchView{{Epoch: "e2", Seq: 2, ToolNames: []string{"fs_grep"}, CallCount: 1, StartedAt: 3, EndedAt: 4}}
		c1.observations = []wslive.ModelObservation{{ID: "o1", Model: "m1", Source: "pi.assistant", At: 5}}
		c2.observations = []wslive.ModelObservation{{ID: "o2", Model: "m2", Source: "pi.assistant", At: 6}}

		ref := newLiveWriter(t.TempDir(), "parent-key", "pi", now, io.Discard)
		applyUncachedRef := func() {
			var wantEvents []wslive.Event
			wantEvents = append(wantEvents, SpawnAgentEvents(c1.memoryState(), c1.wsKey())...)
			wantEvents = append(wantEvents, SpawnAgentEvents(c2.memoryState(), c2.wsKey())...)
			release := ref.st.HoldRetention()
			ref.applyQuietBatch(wantEvents)
			release()
		}

		seedNow(parent)
		applyUncachedRef()
		c1RawBefore := parent.live.seedBatchCache.entries["pi:kid1"].raw
		if len(c1RawBefore) != 1 {
			t.Fatal("kid1 batch not cached")
		}
		c1PtrBefore := &c1RawBefore[0][0]

		// Mutate only kid2; kid1's marshaled batch bytes must be reused in place.
		c2.rec.Label = "kid2-updated"
		c2.batches = []wslive.BatchView{{Epoch: "e2-new", Seq: 3, ToolNames: []string{"fs_write"}, CallCount: 2, StartedAt: 5, EndedAt: 6}}
		seedNow(parent)
		applyUncachedRef()

		c1RawAfter := parent.live.seedBatchCache.entries["pi:kid1"].raw
		if len(c1RawAfter) != 1 || &c1RawAfter[0][0] != c1PtrBefore {
			t.Fatal("unchanged child batch JSON was re-marshaled instead of reused")
		}

		gotSnap, err := json.Marshal(parent.live.st.Snapshot(now().UnixMilli()))
		if err != nil {
			t.Fatal(err)
		}
		wantSnap, err := json.Marshal(ref.st.Snapshot(now().UnixMilli()))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotSnap, wantSnap) {
			t.Fatalf("snapshot mismatch vs fresh SpawnAgentEvents:\n got=%s\nwant=%s", gotSnap, wantSnap)
		}

		// Pruning: remove kid2 from tree -> seedBatchCache drops pi:kid2 on next materialized pass.
		r.mu.Lock()
		delete(r.convs, "kid2")
		r.unindexChildLocked(c2.rec)
		r.mu.Unlock()
		c1.rec.Label = "kid1-updated"
		seedNow(parent)
		if _, exists := parent.live.seedBatchCache.entries["pi:kid2"]; exists {
			t.Fatal("stale child entry was not pruned from seedBatchCache")
		}

		// Concurrent read safety of retained snapshot while subsequent passes mutate.
		snap := parent.live.st.Snapshot(now().UnixMilli())
		wantBytes, _ := json.Marshal(snap)
		var wg sync.WaitGroup
		wg.Add(1)
		errCh := make(chan error, 1)
		go func() {
			defer wg.Done()
			for range 50 {
				b, err := json.Marshal(snap)
				if err != nil || !bytes.Equal(b, wantBytes) {
					errCh <- fmt.Errorf("retained snapshot mutated")
					return
				}
			}
		}()
		for i := range 10 {
			c1.rec.Label = fmt.Sprintf("iter-%d", i)
			seedNow(parent)
		}
		wg.Wait()
		select {
		case err := <-errCh:
			t.Fatal(err)
		default:
		}
	})
}
