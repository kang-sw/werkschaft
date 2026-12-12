package wslive

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func kinds(ring []RingEntry) []string {
	out := make([]string, len(ring))
	for i, e := range ring {
		out[i] = e.Kind
	}
	return out
}

func finishedAt(seq int64, start, end int64, calls, failed int, tools ...string) map[string]any {
	b := finished(seq, calls, failed, tools...)
	b["startedAt"], b["endedAt"] = start, end
	return b
}

// TestToolsRowFlushesBeforeTheNextConversationEntry pins immediate intake
// emission: later conversation boundaries never repeat completed tools.
func TestToolsRowFlushesBeforeTheNextConversationEntry(t *testing.T) {
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindTurnStart, At: 1}, 1)
	if res := mustApply(t, st, Event{Kind: KindReply, Final: true, Text: "hello"}, 2); !reflect.DeepEqual(kinds(res.Ring), []string{RingReply}) {
		t.Fatalf("empty drain = %v", kinds(res.Ring))
	}
	got := applyBatches(t, st, finishedAt(1, 100, 200, 2, 0, "Bash"), running(2, 1, 0, "Read", ""))
	want := &ToolSummary{Calls: 2, DurationMs: 100, Tools: []ToolTally{{Name: "Bash", Calls: 2}}, Batches: []ToolBatch{{Names: []string{"Bash"}, Calls: 2, DurationMs: 100}}}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Tools, want) {
		t.Fatalf("immediate summary = %+v", got)
	}
	if res := mustApply(t, st, Event{Kind: KindReply, Final: true, Text: "next"}, 4); !reflect.DeepEqual(kinds(res.Ring), []string{RingReply}) {
		t.Fatalf("reply ring = %v", kinds(res.Ring))
	}
	got = applyBatches(t, st, finishedAt(2, 300, 450, 1, 1, "Read"))
	if len(got) != 1 || got[0].Tools.Failed != 1 {
		t.Fatalf("completion = %+v", got)
	}
	for _, ev := range []Event{{Kind: KindUser, Text: "q"}, {Kind: KindCompact, Phase: CompactEnd}, {Kind: KindCommand, Command: "/test"}, {Kind: KindWake, Cause: "mail", Source: "sender"}} {
		got = applyBatches(t, st, finishedAt(3+int64(st.BatchesEnded()), 500, 600, 1, 0, "Grep"))
		if len(got) != 1 || got[0].Kind != RingTools {
			t.Fatalf("completion = %+v", got)
		}
		res := mustApply(t, st, ev, 700)
		expected := ev.Kind
		if ev.Kind == KindWake {
			expected = RingWake
		}
		if !reflect.DeepEqual(kinds(res.Ring), []string{expected}) {
			t.Fatalf("%s drain ring = %v", ev.Kind, kinds(res.Ring))
		}
	}
	if st.ToolGap() != nil || st.FlushTools() != nil {
		t.Fatal("finished calls remained live or pending")
	}
}

// Completed entries leave on intake; turn end closes only remaining work,
// ordered after the streaming reply and before the unchanged turn footer.
func TestToolsRowOrderAtTurnBoundaries(t *testing.T) {
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindTurnStart, At: 1000}, 1000)
	if got := applyBatches(t, st, finishedAt(1, 1100, 1200, 1, 0, "Bash"), running(2, 2, 1, "Read", "")); len(got) != 1 {
		t.Fatalf("initial = %+v", got)
	}
	mustApply(t, st, Event{Kind: KindReply, Text: "streaming"}, 1400)
	res := mustApply(t, st, Event{Kind: KindTurnEnd, At: 2000}, 2000)
	if !reflect.DeepEqual(kinds(res.Ring), []string{RingReply, RingTools, RingTurn}) {
		t.Fatalf("turn ring = %v", kinds(res.Ring))
	}
	if closed := res.Ring[1].Tools; closed.Calls != 2 || closed.Failed != 1 {
		t.Fatalf("closed = %+v", closed)
	}
	if got := applyBatches(t, st, finishedAt(3, 2100, 2200, 1, 0, "Bash")); len(got) != 1 {
		t.Fatalf("completion = %+v", got)
	}
	mustApply(t, st, Event{Kind: KindReply, Text: "left open"}, 2400)
	res = mustApply(t, st, Event{Kind: KindTurnStart, At: 3000}, 3000)
	if !reflect.DeepEqual(kinds(res.Ring), []string{RingReply}) {
		t.Fatalf("turn start = %v", kinds(res.Ring))
	}
}

func TestToolsRowIsTheLeadsAndCountsEachBatchOnce(t *testing.T) {
	st := NewState(ownerKey)
	res := mustApply(t, st, Event{Kind: KindAgent, AgentID: "sub", Status: StatusRunning, Batches: batchesJSON(t, finished(1, 9, 0, "Grep"))}, 10)
	mustApply(t, st, Event{Kind: KindAgent, AgentID: "sub", Status: StatusDone}, 11)
	if len(res.Ring) != 0 || st.ToolGap() != nil {
		t.Fatal("subagent entered lead stream")
	}
	b1 := finishedAt(1, 100, 200, 1, 0, "Bash")
	first := applyBatches(t, st, b1)
	second := applyBatches(t, st, b1, finishedAt(2, 250, 400, 3, 0, "Bash"))
	if len(first) != 1 || first[0].Tools.Calls != 1 || len(second) != 1 || second[0].Tools.Calls != 3 || second[0].Tools.DurationMs != 150 {
		t.Fatalf("entries = %+v / %+v", first, second)
	}
	if st.Snapshot(31).Lead.Done != 4 || st.ToolGap() != nil || st.FlushTools() != nil {
		t.Fatal("completed counts or drain incorrect")
	}
}

// Count-only historical adapters still use distinct-name attribution.
func TestToolsRowCountsCallsPerTool(t *testing.T) {
	st := NewState(ownerKey)
	got := applyBatches(t, st, finishedAt(1, 100, 110, 4, 0, "Bash"), finishedAt(2, 110, 120, 5, 1, "Read", "Bash"), finishedAt(3, 120, 130, 2, 0))
	want := []*ToolSummary{
		{Calls: 4, DurationMs: 10, Tools: []ToolTally{{Name: "Bash", Calls: 4}}, Batches: []ToolBatch{{Names: []string{"Bash"}, Calls: 4, DurationMs: 10}}},
		{Calls: 5, Failed: 1, DurationMs: 10, Tools: []ToolTally{{Name: "Bash", Calls: 1}, {Name: "Read", Calls: 1}}, OtherCalls: 3, Batches: []ToolBatch{{Names: []string{"Read", "Bash"}, Calls: 5, Failed: 1, DurationMs: 10}}},
		{Calls: 2, DurationMs: 10, OtherCalls: 2, Batches: []ToolBatch{{Calls: 2, DurationMs: 10}}},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %d", len(got))
	}
	for i, e := range got {
		if !reflect.DeepEqual(e.Tools, want[i]) {
			t.Fatalf("entry %d = %+v; want %+v", i, e.Tools, want[i])
		}
		total := e.Tools.OtherCalls
		for _, tl := range e.Tools.Tools {
			total += tl.Calls
		}
		if total != e.Tools.Calls {
			t.Fatalf("tallies = %d; calls = %d", total, e.Tools.Calls)
		}
	}
}

// The shared historical-summary builder remains bounded even though State
// now emits one completion at a time.
func TestToolsRowIsBounded(t *testing.T) {
	st := NewState(ownerKey)
	var g toolGap
	for i := 1; i <= ToolSummaryBatches+10; i++ {
		b := finishedAt(int64(i), int64(i)*10, int64(i)*10+5, 1, 0, fmt.Sprintf("tool-%d", i))
		g.add(st.normalizeBatches(batchesJSON(t, b))[0])
	}
	gap := g.summary()
	total := ToolSummaryBatches + 10
	if len(gap.Tools) != ToolSummaryKinds || len(gap.Batches) != ToolSummaryBatches || gap.BatchesOmitted != 10 || gap.Calls != total || gap.OtherCalls != total-ToolSummaryKinds || len(g.counts) > ToolSummaryKinds {
		t.Fatalf("bounded summary = %+v", gap)
	}
}

// TestToolsEntryRoundTripsThroughTheRing pins the entry's file form.
func TestToolsEntryRoundTripsThroughTheRing(t *testing.T) {
	dir := t.TempDir()
	entry := RingEntry{Kind: RingTools, Tools: &ToolSummary{Calls: 3, Failed: 1, DurationMs: 5, Tools: []ToolTally{{Name: "Bash", Calls: 3}}, Batches: []ToolBatch{{Names: []string{"Bash"}, Calls: 3, Failed: 1}}}}
	if err := AppendRing(dir, []RingEntry{entry}); err != nil {
		t.Fatal(err)
	}
	recs, err := ReadRing(dir)
	if err != nil || len(recs) != 1 || !reflect.DeepEqual(recs[0].RingEntry, entry) {
		t.Fatalf("read %+v err %v", recs, err)
	}
}

func withCalls(b map[string]any, calls ...map[string]any) map[string]any {
	b["calls"] = calls
	return b
}

func call(name string, start, end int64, failed bool) map[string]any {
	return map[string]any{"name": name, "startedAt": start, "endedAt": end, "failed": failed}
}

// TestToolsRowIsExactWithPerCallData pins the exact path: a batch carrying
// its calls credits each call to its own tool (overall and per batch, in
// call order), keeps its duration and failed count, and its request's
// tokens add across its entries. A batch without calls beside it still
// takes the approximate path.
func TestToolsRowIsExactWithPerCallData(t *testing.T) {
	st := NewState(ownerKey)
	b1 := withCalls(finishedAt(1, 100, 1300, 4, 1, "Read", "Bash"), call("Read", 110, 200, false), call("Bash", 110, 1300, true), call("Read", 120, 210, false), call("Read", 130, 220, false))
	b1["usage"] = TokenUsage{Input: 12, Output: 340, CacheRead: 45000, CacheWrite: 1200}
	b2 := withCalls(finishedAt(2, 1400, 1500, 1, 0, "Grep"), call("Grep", 1400, 1500, false))
	b2["usage"] = TokenUsage{Input: 3, Output: 60, CacheRead: 46000}
	entries := applyBatches(t, st, b1, b2, finishedAt(3, 1600, 1700, 3, 0, "Edit", "Bash"))
	if len(entries) != 6 {
		t.Fatalf("entries = %d", len(entries))
	}
	names := []string{"Read", "Read", "Read", "Bash", "Grep"}
	durations := []int64{90, 90, 90, 1190, 100}
	var usage TokenUsage
	for i, e := range entries {
		s := e.Tools
		if i < 5 && (s.Calls != 1 || s.DurationMs != durations[i] || !reflect.DeepEqual(s.Tools, []ToolTally{{Name: names[i], Calls: 1}}) || !reflect.DeepEqual(s.Batches[0].Tools, s.Tools) || s.Batches[0].DurationMs != durations[i]) {
			t.Fatalf("call %d = %+v", i, s)
		}
		if (i == 3 && s.Failed != 1) || (i != 3 && s.Failed != 0) {
			t.Fatalf("failure %d = %+v", i, s)
		}
		if s.Usage != nil {
			usage.add(*s.Usage)
		}
		if (i == 0 || i == 4) != (s.Usage != nil) {
			t.Fatalf("usage placement %d = %+v", i, s.Usage)
		}
	}
	if last := entries[5].Tools; last.Calls != 3 || last.OtherCalls != 1 || last.DurationMs != 100 || !reflect.DeepEqual(last.Batches[0].Names, []string{"Edit", "Bash"}) {
		t.Fatalf("legacy = %+v", last)
	}
	if usage != (TokenUsage{Input: 15, Output: 400, CacheRead: 91000, CacheWrite: 1200}) {
		t.Fatalf("usage = %+v", usage)
	}
	dir := t.TempDir()
	if err := AppendRing(dir, entries); err != nil {
		t.Fatal(err)
	}
	records, err := ReadRing(dir)
	if err != nil || len(records) != len(entries) {
		t.Fatalf("round trip = %d,%v", len(records), err)
	}
	for i, r := range records {
		if !reflect.DeepEqual(r.RingEntry, entries[i]) {
			t.Fatalf("round trip entry %d", i)
		}
	}
	raw, err := json.Marshal(st.Snapshot(2200))
	if err != nil || strings.Contains(string(raw), `"calls"`) || strings.Contains(string(raw), "cacheRead") {
		t.Fatalf("snapshot leaks finished calls/usage: %s", raw)
	}
}

// TestCallArgsReachTheRingEntry pins the argument preview's path: each
// call's argsPreview travels from the intake's calls entry to its summary
// batch and the ring entry, in call order and with every carried call
// listed, scrubbed of session keys and capped at ArgsPreviewCap like the
// running call's preview; a batch whose calls carry none (an adapter that
// sends no args) gets no CallArgs, so it renders as before.
func TestCallArgsReachTheRingEntry(t *testing.T) {
	st := NewState(ownerKey)
	c1 := call("Read", 100, 150, false)
	c1["argsPreview"] = "file_path: /a.go"
	c2 := call("Read", 100, 160, false)
	c3 := call("Bash", 100, 200, false)
	c3["argsPreview"] = "command: echo " + ownerKey + " \n  " + strings.Repeat("y", ArgsPreviewCap)
	entries := applyBatches(t, st, withCalls(finishedAt(1, 100, 200, 3, 0, "Read", "Bash"), c1, c2, c3), withCalls(finishedAt(2, 300, 400, 1, 0, "Grep"), call("Grep", 300, 400, false)))
	if len(entries) != 4 {
		t.Fatalf("entries = %d", len(entries))
	}
	if args := entries[0].Tools.Batches[0].CallArgs; !reflect.DeepEqual(args, []ToolCallArgs{{Name: "Read", ArgsPreview: "file_path: /a.go"}}) {
		t.Fatalf("args = %+v", args)
	}
	if entries[1].Tools.Batches[0].CallArgs != nil || entries[3].Tools.Batches[0].CallArgs != nil {
		t.Fatal("calls without metadata gained CallArgs")
	}
	args := entries[2].Tools.Batches[0].CallArgs
	if len(args) != 1 || args[0].Name != "Bash" {
		t.Fatalf("bash args = %+v", args)
	}
	bash := args[0].ArgsPreview
	if strings.Contains(bash, ownerKey) || strings.Contains(bash, "\n") || strings.Contains(bash, "  ") || len([]rune(bash)) != ArgsPreviewCap || !strings.HasPrefix(bash, "command: echo ") {
		t.Fatalf("preview = %q", bash)
	}
	for _, e := range entries {
		if e.Tools.Calls != 1 || e.Tools.Tools[0].Calls != 1 {
			t.Fatalf("call counts = %+v", e.Tools)
		}
	}
	assertToolEntriesRoundTrip(t, entries)
}

func assertToolEntriesRoundTrip(t *testing.T, entries []RingEntry) {
	t.Helper()
	dir := t.TempDir()
	if err := AppendRing(dir, entries); err != nil {
		t.Fatal(err)
	}
	records, err := ReadRing(dir)
	if err != nil || len(records) != len(entries) {
		t.Fatalf("read = %d,%v", len(records), err)
	}
	for i, r := range records {
		if !reflect.DeepEqual(r.RingEntry, entries[i]) {
			t.Fatalf("round trip entry %d = %+v", i, r.RingEntry)
		}
	}
}

// TestCallIDsReachTheRingEntry pins the ring call ID (ticket
// 261119-feat-ws-audit-capture-harness-adapters, (601)): each call's
// already normalized id travels unchanged to the summary batch and the ring
// entry; a batch whose calls carry IDs but no preview still writes CallArgs;
// an ID no normalization yields is dropped; and a ring entry written before
// IDs existed still reads, its calls without one.
func TestCallIDsReachTheRingEntry(t *testing.T) {
	st := NewState(ownerKey)
	withID := func(c map[string]any, id string) map[string]any {
		c["id"] = id
		return c
	}
	digest := "sha256:" + strings.Repeat("ab", 32)
	b1 := withCalls(finishedAt(1, 100, 200, 3, 0, "Read", "Bash"),
		withID(call("Read", 100, 150, false), "toolu_01"),
		withID(call("Bash", 100, 200, false), digest),
		withID(call("Read", 100, 160, false), strings.Repeat("z", CallIDMaxBytes+1)))
	res := applyBatches(t, st, b1)
	if len(res) != 3 || res[1].Tools.Batches[0].CallArgs != nil {
		t.Fatalf("invalid-ID call = %+v", res)
	}
	args := append(append([]ToolCallArgs(nil), res[0].Tools.Batches[0].CallArgs...), res[2].Tools.Batches[0].CallArgs...)
	want := []ToolCallArgs{{Name: "Read", ID: "toolu_01"}, {Name: "Bash", ID: digest}}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("call args = %+v, want %+v", args, want)
	}
	assertToolEntriesRoundTrip(t, res)

	// An entry an older daemon wrote: CallArgs without ids.
	var old RingEntry
	raw := `{"kind":"tools","tools":{"calls":1,"batches":[{"names":["Read"],"calls":1,"callArgs":[{"name":"Read","argsPreview":"file_path: /a.go"}]}]}}`
	if err := json.Unmarshal([]byte(raw), &old); err != nil {
		t.Fatalf("an entry without call ids does not read: %v", err)
	}
	if got := old.Tools.Batches[0].CallArgs; len(got) != 1 || got[0] != (ToolCallArgs{Name: "Read", ArgsPreview: "file_path: /a.go"}) {
		t.Fatalf("old entry call args = %+v", got)
	}
	if enc, _ := json.Marshal(old.Tools.Batches[0].CallArgs[0]); strings.Contains(string(enc), `"id"`) {
		t.Fatalf("a call without an id writes one: %s", enc)
	}
}

// TestBatchCallsAndUsageAreBounded pins normalization of the new fields: at
// most BatchCallCap calls (never more than callCount), a malformed call or
// usage is dropped without the batch, names are scrubbed of session keys and
// capped, and negative token counts read 0.
func TestBatchCallsAndUsageAreBounded(t *testing.T) {
	st := NewState(ownerKey)
	var many []map[string]any
	for i := 0; i < BatchCallCap+8; i++ {
		many = append(many, call("Read", 1, 2, false))
	}
	big := withCalls(finishedAt(1, 0, 10, BatchCallCap+8, 0, "Read"), many...)
	short := withCalls(finishedAt(2, 10, 20, 1, 0, "Bash"), call("Bash", 10, 20, false), call("Bash", 10, 20, false))
	odd := finishedAt(3, 20, 30, 3, 0, "Bash")
	odd["calls"] = []any{"not a call", map[string]any{"name": "  "}, map[string]any{"name": "run " + ownerKey + " " + strings.Repeat("x", 200), "startedAt": 25, "endedAt": 21}}
	odd["usage"] = map[string]any{"input": -5, "output": 7}
	bad := withCalls(finishedAt(4, 30, 40, 1, 0, "Grep"), call("Grep", 30, 40, false))
	bad["usage"] = "lots"
	entries := applyBatches(t, st, big, short, odd, bad)

	batches := st.lead.batches
	if len(batches) != 4 {
		t.Fatalf("kept %d batches, want all 4 (a malformed new field drops only itself)", len(batches))
	}
	if n := len(batches[0].Calls); n != BatchCallCap {
		t.Fatalf("calls kept %d, want %d", n, BatchCallCap)
	}
	if n := len(batches[1].Calls); n != 1 {
		t.Fatalf("calls past callCount kept: %d", n)
	}
	c := batches[2].Calls
	if len(c) != 1 || strings.Contains(c[0].Name, ownerKey) || len([]rune(c[0].Name)) > ToolNameRunes || c[0].StartedAt != 25 || c[0].EndedAt != 0 {
		t.Fatalf("odd calls = %+v", c)
	}
	if u := batches[2].Usage; u == nil || *u != (TokenUsage{Output: 7}) {
		t.Fatalf("odd usage = %+v", u)
	}
	if batches[3].Usage != nil || len(batches[3].Calls) != 1 {
		t.Fatalf("malformed usage kept or calls lost: %+v", batches[3])
	}
	total, remainder := 0, 0
	for _, e := range entries {
		total += e.Tools.Calls
		if e.Tools.Calls > 1 {
			remainder += e.Tools.Calls
			if e.Tools.Batches[0].CallArgs != nil {
				t.Fatal("remainder carries calls")
			}
		}
	}
	if total != BatchCallCap+8+1+3+1 || remainder != 8+2 {
		t.Fatalf("calls = %d remainder = %d", total, remainder)
	}

}

// TestFinishedBatchesPastTheWindowCountOnce pins the batch-loss fix: an
// adapter lists every finished batch no delivered call carried yet, beyond
// the newest BatchCap, and each is counted exactly once whether it arrives
// in one list, again in a resent list, or after it left the list.
func TestFinishedBatchesPastTheWindowCountOnce(t *testing.T) {
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindTurnStart, At: 1}, 1)
	var list []map[string]any
	for i := int64(1); i <= 8; i++ {
		list = append(list, withCalls(finishedAt(i, i*10, i*10+5, 1, 0, "Bash"), call("Bash", i*10, i*10+5, false)))
	}
	entries := applyBatches(t, st, list...)
	snap := st.Snapshot(101)
	if len(snap.Lead.Batches) != BatchCap || snap.Lead.Batches[0].Seq != 4 {
		t.Fatalf("kept batches %+v, want the newest %d", snap.Lead.Batches, BatchCap)
	}
	if len(entries) != 8 || snap.Lead.Done != 8 {
		t.Fatalf("entries = %d done = %d", len(entries), snap.Lead.Done)
	}
	// A call that was delivered but whose answer was lost: the same list again.
	if got := applyBatches(t, st, list...); len(got) != 0 {
		t.Fatalf("resent window emitted %d", len(got))
	}
	// The adapter learned of delivery: only the window, plus a new batch.
	next := append(append([]map[string]any(nil), list[4:]...), withCalls(finishedAt(9, 90, 95, 2, 0, "Read"), call("Read", 90, 95, false), call("Read", 90, 95, false)))
	entries = applyBatches(t, st, next...)
	snap = st.Snapshot(121)
	if len(entries) != 2 || snap.Lead.Done != 10 {
		t.Fatalf("after resend: entries=%d done=%d", len(entries), snap.Lead.Done)
	}
	// The wire cap keeps the newest BatchWireCap of an oversized list.
	var huge []map[string]any
	for i := int64(100); i < 100+BatchWireCap+5; i++ {
		huge = append(huge, finishedAt(i, i, i+1, 1, 0, "Grep"))
	}
	entries = applyBatches(t, st, huge...)
	if len(entries) != BatchWireCap || st.Snapshot(131).Lead.Done != 10+BatchWireCap {
		t.Fatalf("oversized list entries = %d", len(entries))
	}

}

// A batch whose start is unknown (zero) has no measurable duration: it must
// not become an epoch-to-end span, in the batch or the gap, and the ring keeps
// what the snapshot showed.
func TestToolsRowTreatsAZeroStartAsUnknown(t *testing.T) {
	st := NewState(ownerKey)
	unknown := finishedAt(1, 0, 5000000, 1, 0, "Bash")
	entries := applyBatches(t, st, unknown)
	if len(entries) != 1 || entries[0].Tools.DurationMs != 0 || entries[0].Tools.Batches[0].DurationMs != 0 {
		t.Fatalf("unknown start = %+v", entries)
	}
	entries = applyBatches(t, st, unknown, finishedAt(2, 1000, 1400, 1, 0, "Bash"))
	if len(entries) != 1 || entries[0].Tools.DurationMs != 400 || entries[0].Tools.Batches[0].DurationMs != 400 {
		t.Fatalf("known start = %+v", entries)
	}
	assertToolEntriesRoundTrip(t, entries)
}

// TestEveryArgsPreviewIsMasked pins the one choke point: a permission
// wait's, a running call's, and a finished call's argument preview all
// leave the state with their credentials masked (wsredact.Secrets), from a
// flattened argument object as from a preview string an adapter built, and
// a credential past the scan bound never reaches the capped preview.
func TestEveryArgsPreviewIsMasked(t *testing.T) {
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindTurnStart, At: 1}, 1)
	mustApply(t, st, Event{Kind: KindPermission, Tool: "Bash", Args: map[string]any{"command": "curl -H 'Authorization: Bearer abc' x", "env": "TOKEN=" + secret}}, 2)
	if p := st.Snapshot(3).Lead.Permission; p == nil || strings.Contains(p.ArgsPreview, secret) || strings.Contains(p.ArgsPreview, "Bearer abc") || !strings.Contains(p.ArgsPreview, "Bearer ***") {
		t.Fatalf("permission preview = %+v", p)
	}
	mustApply(t, st, Event{Kind: KindPermission, Clear: true}, 4)
	mustApply(t, st, Event{Kind: KindAgent, Batches: batchesJSON(t, running(1, 1, 0, "Bash", "command: git push https://u:"+secret+"@host/r"))}, 5)
	if r := st.Snapshot(6).Lead.Batches[0].Running; r == nil || r.ArgsPreview != "command: git push https://***@host/r" {
		t.Fatalf("running preview = %+v", r)
	}
	head := strings.Repeat("a ", 3000)
	done := withCalls(finishedAt(1, 10, 20, 2, 0, "Bash"),
		map[string]any{"name": "Bash", "startedAt": 10, "endedAt": 20, "argsPreview": "password=hunter2 ./deploy"},
		map[string]any{"name": "Bash", "startedAt": 10, "endedAt": 20, "argsPreview": head + secret})
	entries := applyBatches(t, st, done)
	if len(entries) != 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	args := append(entries[0].Tools.Batches[0].CallArgs, entries[1].Tools.Batches[0].CallArgs...)
	if len(args) != 2 || args[0].ArgsPreview != "password=*** ./deploy" || strings.Contains(args[1].ArgsPreview, "ghp_") {
		t.Fatalf("finished call args = %+v", args)
	}
}

// TestCallBytesAndFailedReachToolSummaryAndRing verifies T0 additive byte
// counts and per-call failed flags across normalizeCalls, ToolBatch,
// ToolSummary (including omitted batches), and ring persistence.
func TestCallBytesAndFailedReachToolSummaryAndRing(t *testing.T) {
	st := NewState(ownerKey)
	b1 := withCalls(finishedAt(1, 100, 300, 2, 1, "Read", "Bash"), identifiedCall("Read", "c1", 100, 180, false, 200, 1800), identifiedCall("Bash", "c2", 120, 300, true, -50, 600))
	entries := applyBatches(t, st, b1)
	var batches []map[string]any
	for i := 2; i <= ToolSummaryBatches+1; i++ {
		batches = append(batches, withCalls(finishedAt(int64(i), int64(i*100), int64(i*100+50), 1, 0, "Grep"), identifiedCall("Grep", "", int64(i*100), int64(i*100+50), false, 100, 300)))
	}
	entries = append(entries, applyBatches(t, st, batches...)...)
	if len(entries) != ToolSummaryBatches+2 {
		t.Fatalf("entries = %d", len(entries))
	}
	in, out := 0, 0
	for _, e := range entries {
		ts := e.Tools
		if ts.Calls != 1 || len(ts.Batches) != 1 || ts.InBytes != ts.Batches[0].InBytes || ts.OutBytes != ts.Batches[0].OutBytes || ts.BatchesOmitted != 0 {
			t.Fatalf("per-call bytes = %+v", ts)
		}
		in += ts.InBytes
		out += ts.OutBytes
	}
	if in != 200+ToolSummaryBatches*100 || out != 2400+ToolSummaryBatches*300 {
		t.Fatalf("total bytes = %d/%d", in, out)
	}
	wantArgs := []ToolCallArgs{{Name: "Read", ID: "c1", InBytes: 200, OutBytes: 1800}, {Name: "Bash", ID: "c2", Failed: true, OutBytes: 600}}
	for i, want := range wantArgs {
		if got := entries[i].Tools.Batches[0].CallArgs; !reflect.DeepEqual(got, []ToolCallArgs{want}) {
			t.Fatalf("call %d = %+v", i, got)
		}
	}
	assertToolEntriesRoundTrip(t, entries)
	// Historical builder coverage: omitted batches still contribute bytes.
	var g toolGap
	for _, raw := range batchesJSON(t, append([]map[string]any{b1}, batches...)...) {
		b, ok := st.normalizeBatch(raw)
		if !ok {
			t.Fatal("invalid historical batch fixture")
		}
		g.add(b)
	}
	summary := g.summary()
	if summary.InBytes != in || summary.OutBytes != out || summary.BatchesOmitted != 1 {
		t.Fatalf("historical omitted bytes = %+v", summary)
	}
	var legacy ToolSummary
	if err := json.Unmarshal([]byte(`{"calls":1,"batches":[{"names":["Read"],"calls":1,"callArgs":[{"name":"Read","id":"old1"}]}]}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.InBytes != 0 || legacy.OutBytes != 0 || legacy.Batches[0].CallArgs[0].Failed {
		t.Fatalf("legacy defaults = %+v", legacy)
	}
}
