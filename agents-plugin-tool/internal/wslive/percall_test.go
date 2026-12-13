package wslive

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func identifiedCall(name, id string, start, end int64, failed bool, in, out int) map[string]any {
	c := call(name, start, end, failed)
	c["id"], c["inBytes"], c["outBytes"] = id, in, out
	return c
}

func applyBatches(t *testing.T, st *State, list ...map[string]any) []RingEntry {
	t.Helper()
	return mustApply(t, st, Event{Kind: KindAgent, Batches: batchesJSON(t, list...)}, 4000).Ring
}

func singleSummary(t *testing.T, entries []RingEntry, id string) *ToolSummary {
	t.Helper()
	if len(entries) != 1 || entries[0].Kind != RingTools || entries[0].Tools == nil {
		t.Fatalf("entries = %+v; want one tools entry", entries)
	}
	s := entries[0].Tools
	if s.Calls != 1 || len(s.Batches) != 1 || s.Batches[0].Calls != 1 || len(s.Batches[0].CallArgs) != 1 || s.Batches[0].CallArgs[0].ID != id {
		t.Fatalf("summary = %+v; want one call %q", s, id)
	}
	return s
}

func TestPerCallParallelBatch(t *testing.T) {
	st := NewState(ownerKey)
	a := identifiedCall("Read", "A", 100, 150, false, 12, 21)
	b := identifiedCall("Bash", "B", 110, 0, false, 34, 0)
	live := withCalls(running(1, 2, 1, "Bash", "pwd"), a, b)
	live["usage"] = TokenUsage{Input: 10, Output: 20, CacheRead: 30, CacheWrite: 40}
	s := singleSummary(t, applyBatches(t, st, live), "A")
	if s.DurationMs != 50 || s.InBytes != 12 || s.OutBytes != 21 || s.Batches[0].InBytes != 12 || s.Batches[0].OutBytes != 21 || s.Usage == nil || *s.Usage != (TokenUsage{Input: 10, Output: 20, CacheRead: 30, CacheWrite: 40}) || !reflect.DeepEqual(s.Usage, s.Batches[0].Usage) {
		t.Fatalf("first completion = %+v", s)
	}
	g := st.Snapshot(160).Lead.ToolGap
	if g == nil || g.Calls != 1 || len(g.Batches) != 1 || len(g.Batches[0].CallArgs) != 1 || g.Batches[0].CallArgs[0].ID != "B" || g.Batches[0].CallArgs[0].Failed || g.Usage != nil {
		t.Fatalf("in-flight = %+v", g)
	}
	g.Batches[0].CallArgs[0].ID = "mutated"
	if st.ToolGap().Batches[0].CallArgs[0].ID != "B" {
		t.Fatal("snapshot aliases state")
	}
	if n := len(applyBatches(t, st, live)); n != 0 {
		t.Fatalf("running resend emitted %d", n)
	}
	b["endedAt"], b["outBytes"] = int64(250), 43
	end := withCalls(finishedAt(1, 100, 250, 2, 0, "Read", "Bash"), a, b)
	end["usage"] = live["usage"]
	s = singleSummary(t, applyBatches(t, st, end), "B")
	if s.DurationMs != 140 || s.Usage != nil || s.Batches[0].Usage != nil || s.InBytes != 34 || s.OutBytes != 43 || s.Batches[0].InBytes != 34 || s.Batches[0].OutBytes != 43 {
		t.Fatalf("second completion = %+v", s)
	}
	if st.ToolGap() != nil || len(applyBatches(t, st, end)) != 0 || len(st.FlushTools()) != 0 {
		t.Fatal("completed calls survived or re-emitted")
	}
	if st.BatchesEnded() != 1 || st.Snapshot(300).Lead.Done != 2 {
		t.Fatal("batch accounting changed")
	}
}

func TestPerCallLateUsage(t *testing.T) {
	for _, onlyUsage := range []bool{false, true} {
		t.Run(fmt.Sprintf("usageOnly=%v", onlyUsage), func(t *testing.T) {
			st := NewState(ownerKey)
			a := identifiedCall("Read", "A", 10, 20, false, 0, 0)
			b := identifiedCall("Read", "B", 10, 0, false, 0, 0)
			live := withCalls(running(1, 2, 1, "Read", ""), a, b)
			live["usage"] = TokenUsage{Input: 10, CacheRead: 20}
			entries := applyBatches(t, st, live)
			if !onlyUsage {
				live["usage"] = TokenUsage{Input: 12, Output: 2, CacheRead: 20}
				if got := applyBatches(t, st, live); len(got) != 0 {
					t.Fatal("usage emitted before a call or batch end")
				}
			}
			b["endedAt"] = int64(30)
			entries = append(entries, applyBatches(t, st, live)...)
			end := withCalls(finishedAt(1, 10, 40, 2, 0, "Read"), a, b)
			end["usage"] = TokenUsage{Input: 15, Output: 8, CacheRead: 20, CacheWrite: 3}
			last := applyBatches(t, st, end)
			if len(last) != 1 || last[0].Tools.Calls != 0 || len(last[0].Tools.Batches) != 1 || last[0].Tools.Batches[0].Calls != 0 || len(last[0].Tools.Tools) != 0 || len(last[0].Tools.Batches[0].CallArgs) != 0 {
				t.Fatalf("late usage entry = %+v", last)
			}
			entries = append(entries, last...)
			var total TokenUsage
			for _, e := range entries {
				if u := e.Tools.Usage; u != nil {
					if !reflect.DeepEqual(u, e.Tools.Batches[0].Usage) {
						t.Fatal("summary/batch usage differ")
					}
					total.add(*u)
				}
			}
			if total != end["usage"].(TokenUsage) {
				t.Fatalf("usage = %+v", total)
			}
			if onlyUsage {
				if entries[1].Tools.Usage != nil {
					t.Fatal("unchanged usage repeated")
				}
			} else if u := entries[1].Tools.Usage; u == nil || *u != (TokenUsage{Input: 2, Output: 2}) {
				t.Fatalf("next-call delta = %+v", u)
			}
			if len(applyBatches(t, st, end)) != 0 {
				t.Fatal("late usage repeated")
			}
		})
	}
}

func TestPerCallUsageArrivesAfterFirstCall(t *testing.T) {
	st := NewState(ownerKey)
	a := identifiedCall("Read", "A", 10, 20, false, 0, 0)
	b := identifiedCall("Read", "B", 10, 0, false, 0, 0)
	live := withCalls(running(1, 2, 1, "Read", ""), a, b)
	if singleSummary(t, applyBatches(t, st, live), "A").Usage != nil {
		t.Fatal("unexpected usage")
	}
	b["endedAt"] = int64(30)
	end := withCalls(finishedAt(1, 10, 30, 2, 0, "Read"), a, b)
	end["usage"] = TokenUsage{Input: 7, Output: 8}
	if s := singleSummary(t, applyBatches(t, st, end), "B"); s.Usage == nil || *s.Usage != end["usage"].(TokenUsage) {
		t.Fatalf("late usage = %+v", s)
	}
	if len(applyBatches(t, st, end)) != 0 {
		t.Fatal("re-emitted usage")
	}
}

func TestPerCallOlderAdapter(t *testing.T) {
	st := NewState(ownerKey)
	live := running(1, 3, 1, "Read", "file")
	if len(applyBatches(t, st, live)) != 0 {
		t.Fatal("older adapter emitted before end")
	}
	if g := st.ToolGap(); g == nil || g.Calls != 1 || g.Batches[0].CallArgs[0].ArgsPreview != "file" {
		t.Fatalf("legacy in-flight = %+v", g)
	}
	end := finishedAt(1, 100, 200, 3, 1, "Read", "Bash")
	end["usage"] = TokenUsage{Input: 10}
	var historical toolGap
	for _, b := range st.normalizeBatches(batchesJSON(t, end)) {
		historical.add(b)
	}
	got := applyBatches(t, st, end)
	if len(got) != 1 || !reflect.DeepEqual(got[0], *historical.flush()) {
		t.Fatalf("older shape = %+v", got)
	}
	if len(applyBatches(t, st, end)) != 0 {
		t.Fatal("older batch repeated")
	}
}

func TestPerCallRemainderAndRawIndex(t *testing.T) {
	t.Run("cap", func(t *testing.T) {
		st := NewState(ownerKey)
		var calls []map[string]any
		for i := 0; i < BatchCallCap+5; i++ {
			calls = append(calls, call("Read", 10, int64(20+i), i == 0))
		}
		end := withCalls(finishedAt(1, 10, 100, BatchCallCap+5, 3, "Read"), calls...)
		entries := applyBatches(t, st, end)
		if len(entries) != BatchCallCap+1 {
			t.Fatalf("entries = %d", len(entries))
		}
		rest := entries[len(entries)-1].Tools
		if rest.Calls != 5 || rest.Failed != 2 || len(rest.Batches[0].CallArgs) != 0 {
			t.Fatalf("remainder = %+v", rest)
		}
		if len(applyBatches(t, st, end)) != 0 {
			t.Fatal("remainder repeated")
		}
	})
	t.Run("raw-index", func(t *testing.T) {
		st := NewState(ownerKey)
		a := call("Read", 10, 20, false)
		live := running(1, 3, 1, "Read", "")
		live["calls"] = []any{"malformed", a, call("Bash", 10, 0, false)}
		if entries := applyBatches(t, st, live); len(entries) != 1 || entries[0].Tools.Tools[0].Name != "Read" {
			t.Fatalf("initial = %+v", entries)
		}
		// Repairing the earlier raw item must not give the later ID-less call
		// a different dedup key after normalization.
		end := finishedAt(1, 10, 40, 3, 1, "Read", "Bash", "Grep")
		end["calls"] = []any{call("Grep", 10, 25, true), a, call("Bash", 10, 30, false)}
		entries := applyBatches(t, st, end)
		if len(entries) != 2 || entries[0].Tools.Tools[0].Name != "Grep" || entries[1].Tools.Tools[0].Name != "Bash" {
			t.Fatalf("repair shifted dedup = %+v", entries)
		}
		if len(st.callBatches) != 1 {
			t.Fatal("missing batch ledger")
		}
		applyBatches(t, st, finishedAt(2, 50, 60, 1, 0, "Read"))
		if len(st.callBatches) != 1 || st.callBatches["ep1/1"] != nil {
			t.Fatal("batch ledger not pruned with full list")
		}
	})
	t.Run("malformed-remainder", func(t *testing.T) {
		st := NewState(ownerKey)
		end := finishedAt(1, 10, 40, 3, 2, "Read")
		end["calls"] = []any{nil, call("Read", 10, 20, true), "bad"}
		entries := applyBatches(t, st, end)
		if len(entries) != 2 || entries[0].Tools.Calls != 1 || entries[1].Tools.Calls != 2 || entries[1].Tools.Failed != 1 {
			t.Fatalf("malformed remainder = %+v", entries)
		}
	})
}

func TestPerCallTurnEndClosesOnlyInflight(t *testing.T) {
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindTurnStart, At: 10}, 10)
	live := withCalls(running(1, 2, 1, "Bash", ""), identifiedCall("Read", "A", 10, 20, false, 4, 8), identifiedCall("Bash", "B", 15, 0, false, 6, 0))
	singleSummary(t, applyBatches(t, st, live), "A")
	mustApply(t, st, Event{Kind: KindReply, Text: "reply"}, 30)
	res := mustApply(t, st, Event{Kind: KindTurnEnd, At: 40}, 40)
	if !reflect.DeepEqual(kinds(res.Ring), []string{RingReply, RingTools, RingTurn}) {
		t.Fatalf("order = %v", kinds(res.Ring))
	}
	s := singleSummary(t, res.Ring[1:2], "B")
	if s.Failed != 1 || s.DurationMs != 25 || !s.Batches[0].CallArgs[0].Failed || s.InBytes != 6 {
		t.Fatalf("closed = %+v", s)
	}
	if turn := res.Ring[2]; turn.Done != 1 || turn.Failed != 1 || turn.DurationMs != 30 || st.BatchesEnded() != 1 {
		t.Fatalf("turn = %+v", turn)
	}
	if st.ToolGap() != nil {
		t.Fatal("turn left in-flight calls")
	}
}

func TestPerCallDedupResetAndSeed(t *testing.T) {
	st := NewState(ownerKey)
	end := withCalls(finishedAt(1, 10, 20, 1, 0, "Read"), identifiedCall("Read", "A", 10, 20, false, 0, 0))
	end["usage"] = TokenUsage{Input: 20}
	entries := applyBatches(t, st, end)
	singleSummary(t, entries, "A")
	if len(applyBatches(t, st, end)) != 0 {
		t.Fatal("batch resend emitted")
	}
	mustApply(t, st, Event{Kind: KindReset}, 30)
	if len(applyBatches(t, st, end)) != 0 {
		t.Fatal("reset re-emitted retained ID or usage")
	}
	seed := NewState(ownerKey)
	seed.SeedCallIDs([]RingRecord{{RingEntry: entries[0]}, {RingEntry: RingEntry{Kind: RingTools, Tools: &ToolSummary{Batches: []ToolBatch{{CallArgs: []ToolCallArgs{{ID: "do-12-3"}, {ID: "do-provider"}}}}}}}, {RingEntry: RingEntry{Kind: RingReply}}})
	if len(applyBatches(t, seed, end)) != 0 {
		t.Fatal("seeded ID emitted")
	}
	if _, ok := seed.callIDs["do-12-3"]; ok {
		t.Fatal("synthetic do ID seeded")
	}
	if _, ok := seed.callIDs["do-provider"]; !ok {
		t.Fatal("non-synthetic do prefix skipped")
	}
	do := withCalls(finishedAt(2, 30, 40, 1, 0, "doc"), identifiedCall("doc", "do-12-3", 30, 40, false, 0, 0))
	singleSummary(t, applyBatches(t, seed, do), "do-12-3")
}

func TestPerCallIDSetFIFO(t *testing.T) {
	st := NewState(ownerKey)
	var calls []ToolCallArgs
	for i := 0; i < callIDCap; i++ {
		calls = append(calls, ToolCallArgs{ID: fmt.Sprintf("id-%d", i)})
	}
	st.SeedCallIDs([]RingRecord{{RingEntry: RingEntry{Kind: RingTools, Tools: &ToolSummary{Batches: []ToolBatch{{CallArgs: calls}}}}}})
	st.SeedCallIDs([]RingRecord{{RingEntry: RingEntry{Kind: RingTools, Tools: &ToolSummary{Batches: []ToolBatch{{CallArgs: []ToolCallArgs{{ID: "id-0"}, {ID: "overflow"}}}}}}}})
	if len(st.callIDs) != callIDCap || len(st.callIDOrder) != callIDCap {
		t.Fatalf("ID set = %d/%d", len(st.callIDs), len(st.callIDOrder))
	}
	if _, ok := st.callIDs["id-0"]; ok {
		t.Fatal("repeat refreshed FIFO position")
	}
	if _, ok := st.callIDs["id-1"]; !ok {
		t.Fatal("wrong FIFO eviction")
	}
	mustApply(t, st, Event{Kind: KindReset}, 10)
	if len(st.callIDs) != callIDCap {
		t.Fatal("reset lost ID set")
	}
}

func TestPerCallRecordDoSubCallDrains(t *testing.T) {
	st := NewState(ownerKey)
	for _, failed := range []bool{false, true} {
		st.RecordDoSubCall("do-1-1", "parent", "doc", "summary", 10, 20, failed)
		s := singleSummary(t, st.FlushTools(), "do-1-1")
		if s.Batches[0].CallArgs[0].ParentID != "parent" || (s.Failed == 1) != failed {
			t.Fatalf("do call = %+v", s)
		}
		if st.FlushTools() != nil {
			t.Fatal("drain not empty")
		}
	}
	snap := st.Snapshot(30)
	if st.BatchesEnded() != 2 || snap.Lead.Done != 1 || snap.Lead.Failed != 1 || snap.Lead.ToolGap != nil {
		t.Fatalf("do counters = %+v", snap.Lead)
	}
}

func TestPerCallCompletionOrder(t *testing.T) {
	st := NewState(ownerKey)
	b1 := withCalls(finishedAt(1, 10, 80, 3, 0, "Read"), identifiedCall("Read", "later", 10, 80, false, 0, 0), identifiedCall("Read", "tie-1", 10, 50, false, 0, 0), identifiedCall("Read", "tie-2", 10, 50, false, 0, 0))
	b2 := withCalls(running(2, 2, 1, "Read", ""), identifiedCall("Read", "first", 10, 20, false, 0, 0), identifiedCall("Read", "live", 10, 0, false, 0, 0))
	got := applyBatches(t, st, b1, b2)
	if len(got) != 4 {
		t.Fatalf("entries = %d", len(got))
	}
	for i, id := range []string{"first", "tie-1", "tie-2", "later"} {
		singleSummary(t, got[i:i+1], id)
	}
}

func TestPerCallRawEndedSignal(t *testing.T) {
	st := NewState(ownerKey)
	b := withCalls(running(1, 1, 1, "Read", ""), identifiedCall("Read", "clock", 100, 50, false, 0, 0))
	s := singleSummary(t, applyBatches(t, st, b), "clock")
	if s.DurationMs != 0 || s.Failed != 0 || st.ToolGap() != nil {
		t.Fatalf("inconsistent clocks = %+v", s)
	}
}

func TestAppendRingNCommittedCounts(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		t.Run(fmt.Sprintf("pinned=%v", pinned), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "ring")
			if pinned {
				unpin := PinRing(dir)
				t.Cleanup(func() {
					if err := unpin(); err != nil {
						t.Error(err)
					}
				})
			}
			adds := observeAdds(t, dir)
			entries := []RingEntry{{Kind: RingReply, Text: "one"}, {Kind: RingReply, Text: "two"}}
			if n, err := AppendRingN(dir, entries); n != 2 || err != nil {
				t.Fatalf("append = %d, %v", n, err)
			}
			if adds() != 2 || len(ringNamesOf(t, dir)) != 2 {
				t.Fatalf("committed/notified = %d/%d", len(ringNamesOf(t, dir)), adds())
			}
			if n, err := AppendRingN(dir, nil); n != 0 || err != nil || adds() != 2 {
				t.Fatalf("empty = %d, %v", n, err)
			}
		})
	}
}

func TestAppendRingNPinnedPartialFailure(t *testing.T) {
	orig := ringSegmentEntries
	ringSegmentEntries = 2
	t.Cleanup(func() { ringSegmentEntries = orig })
	dir := filepath.Join(t.TempDir(), "ring")
	unpin := PinRing(dir)
	t.Cleanup(func() {
		if err := unpin(); err != nil {
			t.Error(err)
		}
	})
	adds := observeAdds(t, dir)
	blocker := filepath.Join(dir, ringSegmentName(2))
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	entries := []RingEntry{{Kind: RingReply, Text: "one"}, {Kind: RingReply, Text: "two"}, {Kind: RingReply, Text: "three"}}
	n, err := AppendRingN(dir, entries)
	if n != 2 || err == nil || adds() != 2 || len(ringNamesOf(t, dir)) != 2 {
		t.Fatalf("partial = %d, %v; notified=%d", n, err, adds())
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if n, err := AppendRingN(dir, entries[n:]); n != 1 || err != nil || adds() != 3 {
		t.Fatalf("retry = %d,%v; notified=%d", n, err, adds())
	}
}

func TestAppendRingNUnpinnedFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(dir, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	adds := observeAdds(t, dir)
	if n, err := AppendRingN(dir, []RingEntry{{Kind: RingReply}}); n != 0 || err == nil || adds() != 0 {
		t.Fatalf("failure = %d,%v; notified=%d", n, err, adds())
	}
}

// The first 32 details stay in the normalized window even after they finish.
// A later call must remain live through that window and be counted at its end.
func TestPerCallLiveBeyondDetailCap(t *testing.T) {
	st := NewState(ownerKey)
	var calls []map[string]any
	for i := 0; i < BatchCallCap+1; i++ {
		calls = append(calls, identifiedCall("Read", fmt.Sprintf("call-%d", i), 100, 0, false, 0, 0))
	}
	live := withCalls(running(1, len(calls), 0, "Read", "overflow"), calls...)
	if got := applyBatches(t, st, live); len(got) != 0 {
		t.Fatalf("premature completions = %+v", got)
	}
	if g := st.ToolGap(); g == nil || g.Calls != len(calls) || len(g.Batches[0].CallArgs) != BatchCallCap {
		t.Fatalf("initial in-flight = %+v", g)
	}
	for i := 0; i < BatchCallCap; i++ {
		calls[i]["endedAt"] = int64(200 + i)
	}
	live = withCalls(running(1, len(calls), BatchCallCap, "Read", "overflow"), calls...)
	entries := applyBatches(t, st, live)
	if len(entries) != BatchCallCap {
		t.Fatalf("first completions = %d", len(entries))
	}
	g := st.Snapshot(250).Lead.ToolGap
	if g == nil || g.Calls != 1 || len(g.Batches) != 1 || len(g.Batches[0].CallArgs) != 1 || g.Batches[0].CallArgs[0].ArgsPreview != "overflow" {
		t.Fatalf("overflow in-flight = %+v", g)
	}
	if got := applyBatches(t, st, live); len(got) != 0 {
		t.Fatalf("running resend = %+v", got)
	}
	calls[BatchCallCap]["endedAt"] = int64(300)
	end := withCalls(finishedAt(1, 100, 300, len(calls), 0, "Read"), calls...)
	last := applyBatches(t, st, end)
	if len(last) != 1 || last[0].Tools.Calls != 1 {
		t.Fatalf("overflow completion = %+v", last)
	}
	entries = append(entries, last...)
	total := 0
	for _, e := range entries {
		total += e.Tools.Calls
	}
	if total != len(calls) || st.ToolGap() != nil || st.Snapshot(300).Lead.Done != len(calls) || len(applyBatches(t, st, end)) != 0 {
		t.Fatalf("completed count = %d, snapshot = %+v", total, st.Snapshot(300).Lead)
	}
}

// Recovery must subtract what was persisted, not what the new snapshot reports.
func TestPerCallRetainedUsageDelta(t *testing.T) {
	for _, recovery := range []string{"seed", "reset", "prune"} {
		for _, initialUsage := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/initialUsage=%v", recovery, initialUsage), func(t *testing.T) {
				st := NewState(ownerKey)
				a := identifiedCall("Read", "A", 10, 20, false, 0, 0)
				b := identifiedCall("Read", "B", 10, 0, false, 0, 0)
				live := withCalls(running(1, 2, 1, "Read", ""), a, b)
				if initialUsage {
					live["usage"] = TokenUsage{Input: 10, Output: 4, CacheRead: 6, CacheWrite: 8}
				}
				entries := applyBatches(t, st, live)
				singleSummary(t, entries, "A")
				switch recovery {
				case "seed":
					st = NewState(ownerKey)
					st.SeedCallIDs([]RingRecord{{RingEntry: entries[0]}})
				case "reset":
					mustApply(t, st, Event{Kind: KindReset}, 25)
				case "prune":
					applyBatches(t, st)
				}
				b["endedAt"] = int64(30)
				end := withCalls(finishedAt(1, 10, 30, 2, 0, "Read"), a, b)
				end["usage"] = TokenUsage{Input: 12, Output: 5, CacheRead: 7, CacheWrite: 9}
				got := singleSummary(t, applyBatches(t, st, end), "B")
				want := end["usage"].(TokenUsage)
				if initialUsage {
					want = TokenUsage{Input: 2, Output: 1, CacheRead: 1, CacheWrite: 1}
				}
				if got.Usage == nil || *got.Usage != want {
					t.Fatalf("usage = %+v; want %+v", got.Usage, want)
				}
				if len(applyBatches(t, st, end)) != 0 {
					t.Fatal("replayed usage")
				}
				// A later usage-only delta must still reach the ring exactly once.
				end["usage"] = TokenUsage{Input: 15, Output: 5, CacheRead: 7, CacheWrite: 9}
				late := applyBatches(t, st, end)
				if len(late) != 1 || late[0].Tools.Calls != 0 || late[0].Tools.Usage == nil || *late[0].Tools.Usage != (TokenUsage{Input: 3}) {
					t.Fatalf("late usage = %+v", late)
				}
				mustApply(t, st, Event{Kind: KindReset}, 40)
				if len(applyBatches(t, st, end)) != 0 {
					t.Fatal("reset repeated late usage")
				}
			})
		}
	}
}

func TestPerCallSeedUsageSharedAndSeparateEntries(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%v", shared), func(t *testing.T) {
			retained := []ToolBatch{{Calls: 1, Usage: &TokenUsage{Input: 10}, CallArgs: []ToolCallArgs{{ID: "A"}}}, {Calls: 1, Usage: &TokenUsage{Input: 2}, CallArgs: []ToolCallArgs{{ID: "B"}}}}
			if shared {
				retained = []ToolBatch{{Calls: 2, Usage: &TokenUsage{Input: 12}, CallArgs: []ToolCallArgs{{ID: "A"}, {ID: "B"}}}}
			}
			st := NewState(ownerKey)
			st.SeedCallIDs([]RingRecord{{RingEntry: RingEntry{Kind: RingTools, Tools: &ToolSummary{Batches: retained}}}})
			end := withCalls(finishedAt(1, 10, 40, 3, 0, "Read"), identifiedCall("Read", "A", 10, 20, false, 0, 0), identifiedCall("Read", "B", 10, 30, false, 0, 0), identifiedCall("Read", "C", 10, 40, false, 0, 0))
			end["usage"] = TokenUsage{Input: 15}
			got := singleSummary(t, applyBatches(t, st, end), "C")
			if got.Usage == nil || *got.Usage != (TokenUsage{Input: 3}) {
				t.Fatalf("usage = %+v", got.Usage)
			}
			if len(applyBatches(t, st, end)) != 0 {
				t.Fatal("usage repeated")
			}
		})
	}
}
