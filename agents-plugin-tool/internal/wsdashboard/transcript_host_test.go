package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// transcriptTestHost is the agent host fake: records with parent chains plus
// the side-effect-free ws-key lookup.
type transcriptTestHost struct {
	fakeConvAgentHost
}

func (h *transcriptTestHost) LookupReplyIDByWSKey(key string) (string, bool) {
	for id, rec := range h.records {
		if rec.WSKey != "" && rec.WSKey == key {
			return id, true
		}
	}
	return "", false
}

func openTranscriptIndex(t *testing.T) *wsconvidx.Store {
	t.Helper()
	idx, err := wsconvidx.Open(t.TempDir(), wsconvidx.Options{CheckpointIdle: -1, CheckpointMaxDirtyAge: -1, CheckpointMaxWrites: -1})
	if err != nil {
		t.Fatalf("open conv index: %v", err)
	}
	t.Cleanup(func() { _ = idx.Close() })
	return idx
}

func newTranscriptDaemon(t *testing.T, recs map[string]AgentRecordSnapshot) (*Daemon, *fixtureAudit) {
	t.Helper()
	fa := &fixtureAudit{}
	d := &Daemon{
		dir:                     t.TempDir(),
		convIdx:                 openTranscriptIndex(t),
		auditRead:               fa,
		agents:                  &transcriptTestHost{fakeConvAgentHost{records: recs}},
		convNonHostedReconciled: map[string]bool{},
	}
	return d, fa
}

func appendTranscriptRing(t *testing.T, dir, id string, e wslive.RingEntry) wslive.RingRecord {
	t.Helper()
	ring := wslive.RingDir(SessionDir(dir, id))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{e}); err != nil {
		t.Fatalf("append ring: %v", err)
	}
	recs, err := wslive.ReadRing(ring)
	if err != nil || len(recs) == 0 {
		t.Fatalf("read ring: %v", err)
	}
	return recs[len(recs)-1]
}

// appendTranscriptRingAfter waits in a bounded CI-scaled loop until the wall
// clock is at least 3 ns past prevAt before appending e, then verifies the
// resulting stamp gap so trBetween yields strictly distinct timestamps even on
// coarse Windows clocks.
func appendTranscriptRingAfter(t *testing.T, dir, id string, prevAt time.Time, e wslive.RingEntry) wslive.RingRecord {
	t.Helper()
	deadline := wstestutil.Deadline(t, 0)
	for time.Now().UTC().Sub(prevAt) < 3*time.Nanosecond {
		if !time.Now().Before(deadline) {
			t.Fatalf("wall clock did not advance 3ns past %s before deadline %s", prevAt, deadline)
		}
		runtime.Gosched()
	}
	rec := appendTranscriptRing(t, dir, id, e)
	if d := rec.At.Sub(prevAt); d < 3*time.Nanosecond {
		t.Fatalf("ring stamp gap %s < 3ns (%s -> %s)", d, prevAt, rec.At)
	}
	return rec
}

func trAuditEv(id string, seq uint64, at time.Time, kind wsaudit.Kind, in, out string) wsaudit.Envelope {
	return wsaudit.Envelope{V: wsaudit.SchemaVersion, ID: id, Seq: seq, At: at, Kind: kind, In: in, Out: out, Subkind: "Bash", CallID: "call-" + id, ModelSeen: true}
}

// trBetween is the k/3 point of [a, b], requiring b.Sub(a) >= 3 ns so k in
// {1, 2} produces strictly distinct timestamps inside (a, b).
func trBetween(t *testing.T, a, b time.Time, k int) time.Time {
	t.Helper()
	if d := b.Sub(a); d < 3*time.Nanosecond {
		t.Fatalf("trBetween(%s, %s, %d): interval %s < 3ns", a, b, k, d)
	}
	return a.Add(b.Sub(a) * time.Duration(k) / 3)
}

type hitWant struct {
	id    string
	epoch int
	cut   string
}

func assertHits(t *testing.T, got []TranscriptHit, want []hitWant) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("hits = %d %+v, want %d %+v", len(got), got, len(want), want)
	}
	for i, w := range want {
		h := got[i]
		if h.ID != w.id || h.CompactionEpoch != w.epoch || h.CutID != w.cut {
			t.Fatalf("hit %d = {%s epoch %d cut %q}, want %+v (all %+v)", i, h.ID, h.CompactionEpoch, h.CutID, w, got)
		}
		if h.Timestamp == "" || h.Snippet == "" {
			t.Fatalf("hit %d lacks timestamp/snippet: %+v", i, h)
		}
	}
}

// (a) own history across two compaction cuts: merged ring + audit hits with
// exact epochs and cut IDs, in both orders, and the ring-marker fallback
// when audit is unavailable.
func TestTranscriptSearchAcrossCompactionCuts(t *testing.T) {
	const self = "selflead01"
	ctx := context.Background()
	d, fa := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	r0 := appendTranscriptRing(t, d.dir, self, wslive.RingEntry{Kind: wslive.RingUser, Text: "needle zero from the user"})
	r1 := appendTranscriptRingAfter(t, d.dir, self, r0.At, wslive.RingEntry{Kind: wslive.RingCompact, Reason: "compacted"})
	r2 := appendTranscriptRingAfter(t, d.dir, self, r1.At, wslive.RingEntry{Kind: wslive.RingReply, Text: "needle one reply"})
	r3 := appendTranscriptRing(t, d.dir, self, wslive.RingEntry{Kind: wslive.RingCompact, Reason: "compacted"})
	r4 := appendTranscriptRingAfter(t, d.dir, self, r3.At, wslive.RingEntry{Kind: wslive.RingUser, Text: "needle two"})
	fa.set(self, wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		trAuditEv("a0", 1, trBetween(t, r0.At, r1.At, 1), wsaudit.KindToolCall, `{"q":"needle tool zero"}`, ""),
		trAuditEv("c1", 2, trBetween(t, r1.At, r2.At, 1), wsaudit.KindCompaction, "", "summary one"),
		trAuditEv("a1", 3, trBetween(t, r1.At, r2.At, 2), wsaudit.KindToolResult, "", "needle result one"),
		trAuditEv("c2", 4, trBetween(t, r3.At, r4.At, 1), wsaudit.KindCompaction, "", "summary two"),
		trAuditEv("a2", 5, trBetween(t, r3.At, r4.At, 2), wsaudit.KindToolCall, "needle tool two", ""),
	}})
	newest := []hitWant{{r4.Name, 2, "c2"}, {"a2", 2, "c2"}, {r2.Name, 1, "c1"}, {"a1", 1, "c1"}, {"a0", 0, ""}, {r0.Name, 0, ""}}
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	assertHits(t, resp.Hits, newest)
	if resp.NextCursor != "" || resp.ScanCapped || resp.HistoryEvicted {
		t.Fatalf("unexpected paging state: %+v", resp)
	}
	if h := resp.Hits[1]; h.Source != TranscriptSourceAudit || h.CallID != "call-a2" || h.Tool != "Bash" || h.Kind != string(wsaudit.KindToolCall) {
		t.Fatalf("audit hit fields: %+v", h)
	}
	resp, err = d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle", Order: "oldest"})
	if err != nil {
		t.Fatal(err)
	}
	oldest := make([]hitWant, len(newest))
	for i := range newest {
		oldest[i] = newest[len(newest)-1-i]
	}
	assertHits(t, resp.Hits, oldest)

	// Paging one hit at a time walks the same merged stream.
	var paged []TranscriptHit
	cursor := ""
	for range 10 {
		resp, err = d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, resp.Hits...)
		if cursor = resp.NextCursor; cursor == "" {
			break
		}
	}
	assertHits(t, paged, newest)

	// Audit unavailable: the ring compact markers are the cuts.
	d.auditRead = nil
	resp, err = d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	assertHits(t, resp.Hits, []hitWant{{r4.Name, 2, r3.Name}, {r2.Name, 1, r1.Name}, {r0.Name, 0, ""}})
}

// (a) an archived session's ring is read from its archived dir via coldReader.
func TestTranscriptArchivedSessionDir(t *testing.T) {
	ctx := context.Background()
	a, _ := coldReadFixture(t)
	d := &Daemon{dir: a.dir, index: a.idx, archive: a, convIdx: openTranscriptIndex(t),
		agents:                  &transcriptTestHost{fakeConvAgentHost{records: map[string]AgentRecordSnapshot{"a": {ReplyID: "a", Lead: true}}}},
		convNonHostedReconciled: map[string]bool{}}
	if _, err := os.Stat(SessionDir(a.dir, "a")); !os.IsNotExist(err) {
		t.Fatalf("fixture session still hot: %v", err)
	}
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "a", Query: "retained"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) != 1 || resp.Hits[0].Source != TranscriptSourceRing || !strings.Contains(resp.Hits[0].Snippet, "cold retained text") {
		t.Fatalf("archived hits: %+v", resp)
	}
	read, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: "a", Source: TranscriptSourceRing, ID: resp.Hits[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Records) != 1 || !read.Records[0].Match || !strings.Contains(read.Records[0].Text, "cold retained text") || read.HistoryEvicted {
		t.Fatalf("archived read: %+v", read)
	}
	if _, err := os.Stat(SessionDir(a.dir, "a")); !os.IsNotExist(err) {
		t.Fatalf("read relocated archived history: %v", err)
	}
}

func transcriptLineage() map[string]AgentRecordSnapshot {
	return map[string]AgentRecordSnapshot{
		"leadone":   {ReplyID: "leadone", Lead: true, WSKey: "lead-key-0001"},
		"childone":  {ReplyID: "childone", WSKey: "child-key-0001", Parent: &AgentRecordParent{Kind: "agent", ReplyID: "leadone"}},
		"grandone":  {ReplyID: "grandone", WSKey: "grand-key-0001", Parent: &AgentRecordParent{Kind: "agent", ReplyID: "childone"}},
		"closedone": {ReplyID: "closedone", WSKey: "closed-key-0001", ClosedAt: "2026-12-01T00:00:00Z", Parent: &AgentRecordParent{Kind: "agent", ReplyID: "leadone"}},
		"sibone":    {ReplyID: "sibone", WSKey: "sib-key-0001", Parent: &AgentRecordParent{Kind: "agent", ReplyID: "leadtwo"}},
		"leadtwo":   {ReplyID: "leadtwo", Lead: true, WSKey: "lead-key-0002"},
	}
}

// (b) ownership: self and owned descendants (live, grandchild, closed) by id
// or ws key resolve; parent, sibling, unrelated and unknown refuse alike.
func TestTranscriptResolveTarget(t *testing.T) {
	ctx := context.Background()
	d, _ := newTranscriptDaemon(t, transcriptLineage())
	for _, c := range []struct{ caller, target, want string }{
		{"leadone", "", "leadone"},
		{"leadone", "leadone", "leadone"},
		{"leadone", "id:leadone", "leadone"},
		{"leadone", "lead-key-0001", "leadone"},
		{"leadone", "id:childone", "childone"},
		{"leadone", "child-key-0001", "childone"},
		{"leadone", "id:grandone", "grandone"},
		{"leadone", "grand-key-0001", "grandone"},
		{"childone", "id:grandone", "grandone"},
		{"leadone", "id:closedone", "closedone"},
		{"leadone", "closed-key-0001", "closedone"},
	} {
		got, err := d.TranscriptResolveTarget(ctx, c.caller, c.target)
		if err != nil || got != c.want {
			t.Fatalf("resolve(%s, %s) = %q, %v; want %q", c.caller, c.target, got, err, c.want)
		}
	}
	var msgs []string
	for _, c := range []struct{ caller, target string }{
		{"childone", "id:leadone"},     // parent (upward)
		{"grandone", "child-key-0001"}, // parent by key
		{"leadone", "id:sibone"},       // sibling subtree
		{"childone", "id:closedone"},   // sibling
		{"leadone", "id:leadtwo"},      // unrelated
		{"leadone", "lead-key-0002"},   // unrelated by key
		{"leadone", "id:nosuchsess"},   // unknown id
		{"leadone", "no-such-key-01"},  // unknown key
		{"leadone", "id:Bad/ID"},       // malformed
	} {
		got, err := d.TranscriptResolveTarget(ctx, c.caller, c.target)
		if !errors.Is(err, ErrTranscriptNotOwned) || got != "" {
			t.Fatalf("resolve(%s, %s) = %q, %v; want ErrTranscriptNotOwned", c.caller, c.target, got, err)
		}
		msgs = append(msgs, err.Error())
	}
	for _, m := range msgs {
		if m != msgs[0] {
			t.Fatalf("refusals differ: %q vs %q", m, msgs[0])
		}
	}
	// The host re-checks ownership: a forged TargetReplyID is refused too.
	if _, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "childone", TargetReplyID: "leadone", Query: "x"}); !errors.Is(err, ErrTranscriptNotOwned) {
		t.Fatalf("forged search target: %v", err)
	}
	if _, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: "childone", TargetReplyID: "sibone", Source: "ring"}); !errors.Is(err, ErrTranscriptNotOwned) {
		t.Fatalf("forged read target: %v", err)
	}
}

// (b) returned snippets and texts carry neither the target's nor the
// caller's ws key.
func TestTranscriptScrubsTargetAndCallerKeys(t *testing.T) {
	ctx := context.Background()
	d, fa := newTranscriptDaemon(t, transcriptLineage())
	secretText := "needle child-key-0001 and lead-key-0001 leaked"
	r := appendTranscriptRing(t, d.dir, "childone", wslive.RingEntry{Kind: wslive.RingReply, Text: secretText})
	fa.set("childone", wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		trAuditEv("s1", 1, r.At.Add(time.Millisecond), wsaudit.KindToolCall, secretText, ""),
		trAuditEv("s2", 2, r.At.Add(2*time.Millisecond), wsaudit.KindToolResult, "", secretText),
	}})
	target, err := d.TranscriptResolveTarget(ctx, "leadone", "child-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	clean := func(where, s string) {
		t.Helper()
		if strings.Contains(s, "child-key-0001") || strings.Contains(s, "lead-key-0001") {
			t.Fatalf("%s leaks a ws key: %q", where, s)
		}
	}
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", CallerWSKey: "lead-key-0001", TargetReplyID: target, Query: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) != 3 {
		t.Fatalf("hits: %+v", resp.Hits)
	}
	for _, h := range resp.Hits {
		clean("snippet", h.Snippet)
		if !strings.Contains(h.Snippet, "needle") {
			t.Fatalf("snippet lost its match: %q", h.Snippet)
		}
	}
	for _, src := range []string{TranscriptSourceRing, TranscriptSourceAudit} {
		read, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: "leadone", CallerWSKey: "lead-key-0001", TargetReplyID: target, Source: src})
		if err != nil {
			t.Fatal(err)
		}
		if len(read.Records) == 0 {
			t.Fatalf("%s read empty", src)
		}
		for _, rec := range read.Records {
			clean(src+" text", rec.Text)
		}
	}
}

// (c) limit default and max clamp.
func TestTranscriptSearchLimitClamp(t *testing.T) {
	ctx := context.Background()
	const self = "selflead02"
	d, _ := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	d.auditRead = nil
	entries := make([]wslive.RingEntry, 60)
	for i := range entries {
		entries[i] = wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("needle %d", i)}
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(d.dir, self)), entries); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ limit, want int }{{0, TranscriptSearchLimitDefault}, {1000, TranscriptSearchLimitMax}, {7, 7}} {
		resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle", Limit: c.limit, MaxBytes: TranscriptSearchBytesMax})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Hits) != c.want || resp.NextCursor == "" {
			t.Fatalf("limit %d: %d hits, cursor %q", c.limit, len(resp.Hits), resp.NextCursor)
		}
	}
	// A tight byte budget stops early but always returns one hit.
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle", MaxBytes: 1})
	if err != nil || len(resp.Hits) != 1 || resp.NextCursor == "" {
		t.Fatalf("byte budget: %+v %v", resp, err)
	}
}

// Transcript reads retain the original scrubbed JSON even for records
// excluded from compaction. Byte offsets in continuation cursors depend on it.
func TestTranscriptReadPreservesHiddenAuditRecords(t *testing.T) {
	const self = "selflead03"
	const secret = "private-session-key"
	d, fa := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	fa.set(self, wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		{ID: "h", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindHook, Subkind: "started", Raw: "hook", Meta: map[string]any{"detail": secret}},
		{ID: "s", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindSystem, Subkind: "status", Raw: "wire"},
		{ID: "do/c", Seq: 3, At: time.Unix(3, 0), Kind: wsaudit.KindToolCall, Subkind: "read", In: "args", Meta: map[string]any{"parent_tool": "do"}},
		{ID: "do/r", Seq: 4, At: time.Unix(4, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: "preview", Meta: map[string]any{"parent_tool": "do"}},
	}})
	want := []string{
		`{"type":"hook","id":"h","seq":1,"at":"1970-01-01T00:00:01Z","subkind":"started","raw":"hook","redacted":true,"meta":{"detail":"***"}}`,
		`{"type":"system","id":"s","seq":2,"at":"1970-01-01T00:00:02Z","subkind":"status","raw":"wire"}`,
		`{"type":"tool_call","id":"do/c","seq":3,"at":"1970-01-01T00:00:03Z","parent_tool":"do","tool":"read","args":"args"}`,
		`{"type":"tool_result","id":"do/r","seq":4,"at":"1970-01-01T00:00:04Z","parent_tool":"do","tool":"read","status":"ok","body":"preview","body_bytes":7}`,
	}
	resp, err := d.TranscriptRead(context.Background(), TranscriptReadRequest{CallerReplyID: self, CallerWSKey: secret, Source: TranscriptSourceAudit})
	if err != nil || len(resp.Records) != len(want) {
		t.Fatalf("audit records = %+v, error = %v", resp, err)
	}
	for i, rec := range resp.Records {
		if rec.Text != want[i] || rec.Bytes != len(want[i]) {
			t.Errorf("record %d = %q (%d bytes), want %q", i, rec.Text, rec.Bytes, want[i])
		}
	}
}

// (c) max_bytes budget with in-record continuation through next_cursor.
func TestTranscriptReadByteBudgetContinuation(t *testing.T) {
	ctx := context.Background()
	const self = "selflead03"
	d, fa := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	big := strings.Repeat("0123456789abcdé", 400) // multi-byte runes straddle slice edges
	fa.set(self, wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		trAuditEv("b0", 1, base, wsaudit.KindToolResult, "", "small before"),
		trAuditEv("b1", 2, base.Add(time.Second), wsaudit.KindToolResult, "", big),
		trAuditEv("b2", 3, base.Add(2*time.Second), wsaudit.KindToolResult, "", "small after"),
	}})
	full, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: TranscriptSourceAudit, ID: "b1", Before: 1, After: 1, MaxBytes: TranscriptReadBytesMax})
	if err != nil || len(full.Records) != 3 || !full.Records[1].Match || full.NextCursor != "" {
		t.Fatalf("full window: %+v %v", full, err)
	}
	want := map[string]string{}
	for _, r := range full.Records {
		want[r.ID] = r.Text
		if r.Bytes != len(r.Text) || r.Truncated {
			t.Fatalf("full record %s: %+v", r.ID, r)
		}
	}
	got := map[string]string{}
	cursor := ""
	pages := 0
	for {
		resp, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: TranscriptSourceAudit, ID: "b1", Before: 1, After: 1, MaxBytes: 1000, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		size := 0
		for _, r := range resp.Records {
			if r.Offset != len(got[r.ID]) || r.Bytes != len(want[r.ID]) {
				t.Fatalf("slice %s offset %d bytes %d, have %d of %d", r.ID, r.Offset, r.Bytes, len(got[r.ID]), len(want[r.ID]))
			}
			got[r.ID] += r.Text
			size += len(r.Text)
		}
		if size > 1000 {
			t.Fatalf("page exceeded budget: %d", size)
		}
		if cursor = resp.NextCursor; cursor == "" {
			break
		}
		if pages > 100 {
			t.Fatal("continuation does not converge")
		}
	}
	if pages < 3 {
		t.Fatalf("expected several pages, got %d", pages)
	}
	for id, text := range want {
		if got[id] != text {
			t.Fatalf("record %s reassembled %d bytes, want %d", id, len(got[id]), len(text))
		}
	}
	// Forward paging from the oldest retained record.
	resp, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: TranscriptSourceAudit, Limit: 2, MaxBytes: TranscriptReadBytesMax})
	if err != nil || len(resp.Records) != 2 || resp.Records[0].ID != "b0" || resp.Records[1].ID != "b1" || resp.NextCursor == "" {
		t.Fatalf("paging: %+v %v", resp, err)
	}
	resp, err = d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: TranscriptSourceAudit, Limit: 2, Cursor: resp.NextCursor})
	if err != nil || len(resp.Records) != 1 || resp.Records[0].ID != "b2" || resp.NextCursor != "" {
		t.Fatalf("paging page 2: %+v %v", resp, err)
	}
}

// (c) the audit scan budget caps a request; the cursor resumes the scan.
func TestTranscriptSearchScanCapResumes(t *testing.T) {
	ctx := context.Background()
	const self = "selflead04"
	d, fa := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	orig := auditSearchBudget
	auditSearchBudget = 150
	t.Cleanup(func() { auditSearchBudget = orig })
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var evs []wsaudit.Envelope
	for i := range 10 {
		body := strings.Repeat("x", 100)
		if i == 0 {
			body = "needle " + body
		}
		evs = append(evs, trAuditEv(fmt.Sprintf("e%d", i), uint64(i+1), base.Add(time.Duration(i)*time.Second), wsaudit.KindToolResult, "", body))
	}
	fa.set(self, wsauditstore.View{InventoryRevision: 1, Events: evs})
	cursor := ""
	var hits []TranscriptHit
	capped := 0
	for range 20 {
		resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle", Sources: []string{"audit"}, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if resp.ScanCapped {
			capped++
			if resp.NextCursor == "" {
				t.Fatal("capped scan without cursor")
			}
		}
		hits = append(hits, resp.Hits...)
		if cursor = resp.NextCursor; cursor == "" {
			break
		}
	}
	if capped == 0 || len(hits) != 1 || hits[0].ID != "e0" {
		t.Fatalf("capped=%d hits=%+v", capped, hits)
	}
}

// (c) tampered, foreign and cross-kind cursors are refused.
func TestTranscriptBadCursor(t *testing.T) {
	ctx := context.Background()
	d, _ := newTranscriptDaemon(t, transcriptLineage())
	d.auditRead = nil
	entries := make([]wslive.RingEntry, 5)
	for i := range entries {
		entries[i] = wslive.RingEntry{Kind: wslive.RingUser, Text: "needle"}
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(d.dir, "leadone")), entries); err != nil {
		t.Fatal(err)
	}
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", Query: "needle", Limit: 2})
	if err != nil || resp.NextCursor == "" {
		t.Fatalf("first page: %+v %v", resp, err)
	}
	c := resp.NextCursor
	tampered := c[:len(c)-3] + "AAA"
	if tampered == c {
		tampered = c[:len(c)-3] + "BBB"
	}
	for name, call := range map[string]func() error{
		"tampered": func() error {
			_, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", Query: "needle", Limit: 2, Cursor: tampered})
			return err
		},
		"garbage": func() error {
			_, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", Query: "needle", Cursor: "not-a-cursor"})
			return err
		},
		"other query": func() error {
			_, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", Query: "other", Limit: 2, Cursor: c})
			return err
		},
		"other target": func() error {
			_, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", TargetReplyID: "childone", Query: "needle", Limit: 2, Cursor: c})
			return err
		},
		"read with search cursor": func() error {
			_, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: "leadone", Source: "ring", Cursor: c})
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrTranscriptBadCursor) {
			t.Fatalf("%s: %v, want ErrTranscriptBadCursor", name, err)
		}
	}
	if _, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "leadone", Query: "needle", Limit: 2, Cursor: c}); err != nil {
		t.Fatalf("genuine cursor refused: %v", err)
	}
}

// (c) history_evicted: evicted audit span, unknown ids, expired history.
func TestTranscriptHistoryEvicted(t *testing.T) {
	ctx := context.Background()
	d, fa := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{
		"selflead05": {ReplyID: "selflead05", Lead: true},
		"goneone":    {ReplyID: "goneone", Parent: &AgentRecordParent{Kind: "agent", ReplyID: "selflead05"}},
	})
	r := appendTranscriptRing(t, d.dir, "selflead05", wslive.RingEntry{Kind: wslive.RingUser, Text: "kept"})
	fa.set("selflead05", wsauditstore.View{InventoryRevision: 1, Cut: true, Events: []wsaudit.Envelope{
		trAuditEv("k1", 7, r.At.Add(time.Second), wsaudit.KindToolResult, "", "needle survivor"),
	}})
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "selflead05", Query: "needle"})
	if err != nil || !resp.HistoryEvicted || len(resp.Hits) != 1 {
		t.Fatalf("evicted span: %+v %v", resp, err)
	}
	for _, c := range []TranscriptReadRequest{
		{CallerReplyID: "selflead05", Source: TranscriptSourceAudit, ID: "evicted-audit-id"},
		{CallerReplyID: "selflead05", Source: TranscriptSourceRing, ID: "20200101T000000.000000000Z-1.json"},
	} {
		read, err := d.TranscriptRead(ctx, c)
		if err != nil || !read.HistoryEvicted || len(read.Records) != 0 {
			t.Fatalf("unknown id %s: %+v %v", c.ID, read, err)
		}
	}
	// An owned descendant whose whole history expired: evicted, not an error.
	sresp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: "selflead05", TargetReplyID: "goneone", Query: "needle"})
	if err != nil || !sresp.HistoryEvicted || len(sresp.Hits) != 0 {
		t.Fatalf("expired search: %+v %v", sresp, err)
	}
	read, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: "selflead05", TargetReplyID: "goneone", Source: TranscriptSourceRing})
	if err != nil || !read.HistoryEvicted || len(read.Records) != 0 {
		t.Fatalf("expired read: %+v %v", read, err)
	}
}

// (d) OmittedRange endpoints from a real FlattenSpan render resolve.
func TestTranscriptReadResolvesOmittedRange(t *testing.T) {
	ctx := context.Background()
	const self = "selflead06"
	d, fa := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	u1 := appendTranscriptRing(t, d.dir, self, wslive.RingEntry{Kind: wslive.RingUser, Text: "first user ask"})
	u2 := appendTranscriptRing(t, d.dir, self, wslive.RingEntry{Kind: wslive.RingReply, Text: "second reply"})
	big := appendTranscriptRing(t, d.dir, self, wslive.RingEntry{Kind: wslive.RingReply, Text: strings.Repeat("newest bulk ", 300)})
	audit := []wsaudit.Envelope{
		trAuditEv("t1", 1, u1.At.Add(-2*time.Second), wsaudit.KindToolCall, `{"cmd":"ls"}`, ""),
		trAuditEv("t2", 2, u1.At.Add(-time.Second), wsaudit.KindToolResult, "", "listing"),
	}
	fa.set(self, wsauditstore.View{InventoryRevision: 1, Events: audit})
	ring, err := wslive.ReadRing(wslive.RingDir(SessionDir(d.dir, self)))
	if err != nil {
		t.Fatal(err)
	}
	_, omitted := wscompact.FlattenSpan(wscompact.FlattenInput{Audit: audit, AuditOK: true, Ring: ring}).Render(2)
	if omitted == nil || omitted.FirstSource != wscompact.FlatSourceAudit || omitted.LastSource != wscompact.FlatSourceRing {
		t.Fatalf("omitted range: %+v", omitted)
	}
	if omitted.FirstID != "t1" || omitted.LastID != u2.Name || big.Name == "" {
		t.Fatalf("omitted endpoints: %+v", omitted)
	}
	for _, end := range []struct{ src, id string }{{omitted.FirstSource, omitted.FirstID}, {omitted.LastSource, omitted.LastID}} {
		read, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: end.src, ID: end.id, After: 1})
		if err != nil || read.HistoryEvicted || len(read.Records) == 0 || !read.Records[0].Match || read.Records[0].ID != end.id {
			t.Fatalf("resolve %s %s: %+v %v", end.src, end.id, read, err)
		}
	}
}

// Regression: keys straddling the match-centred excerpt start or end boundary
// (>1024 B body) must be scrubbed before excerpting/clipping, for both ring and audit.
func TestTranscriptScrubsStraddlingKeys(t *testing.T) {
	ctx := context.Background()
	const (
		callerKey = "lead-ws-key-00000001" // 20 B
		targetKey = "child-ws-key-0000001" // 20 B
	)
	recs := map[string]AgentRecordSnapshot{
		"leadone":  {ReplyID: "leadone", Lead: true, WSKey: callerKey},
		"childone": {ReplyID: "childone", WSKey: targetKey, Parent: &AgentRecordParent{Kind: "agent", ReplyID: "leadone"}},
	}
	d, fa := newTranscriptDaemon(t, recs)
	// Place startKey at [300, 320) and "needle" at [566, 572), so excerpt's
	// from = 566 - 256 = 310 cuts startKey in half (10 B prefix, 10 B suffix).
	// Place endKey at [1324, 1344), so from + 1024 = 1334 cuts endKey in half.
	makeBody := func(startKey, endKey string) string {
		return strings.Repeat("a", 300) + startKey + strings.Repeat("b", 245) + " needle " +
			strings.Repeat("c", 751) + endKey + strings.Repeat("d", 200)
	}
	bodyRing := makeBody(targetKey, callerKey)
	bodyAuditIn := makeBody(callerKey, targetKey)
	bodyAuditOut := makeBody(targetKey, callerKey)

	r := appendTranscriptRing(t, d.dir, "childone", wslive.RingEntry{Kind: wslive.RingReply, Text: bodyRing})
	fa.set("childone", wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
		trAuditEv("strad1", 1, r.At.Add(time.Millisecond), wsaudit.KindToolCall, bodyAuditIn, ""),
		trAuditEv("strad2", 2, r.At.Add(2*time.Millisecond), wsaudit.KindToolResult, "", bodyAuditOut),
	}})
	target, err := d.TranscriptResolveTarget(ctx, "leadone", targetKey)
	if err != nil {
		t.Fatal(err)
	}
	assertNoKeyFragment := func(where, snippet string) {
		t.Helper()
		for _, key := range []string{callerKey, targetKey} {
			for i := 0; i+8 <= len(key); i++ {
				frag := key[i : i+8]
				if strings.Contains(snippet, frag) {
					t.Fatalf("%s leaked >=8B key fragment %q in %q", where, frag, snippet)
				}
			}
		}
	}
	resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{
		CallerReplyID: "leadone",
		CallerWSKey:   callerKey,
		TargetReplyID: target,
		Query:         "needle",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) != 3 {
		t.Fatalf("hits = %d, want 3: %+v", len(resp.Hits), resp.Hits)
	}
	for _, h := range resp.Hits {
		assertNoKeyFragment(h.Source+" "+h.ID, h.Snippet)
		if !strings.Contains(h.Snippet, "needle") {
			t.Fatalf("%s snippet lost match: %q", h.Source, h.Snippet)
		}
	}
	// Also check head-clipping (no query) when a key straddles TranscriptSnippetMax (1024 B).
	headBody := strings.Repeat("x", TranscriptSnippetMax-10) + targetKey + strings.Repeat("y", 100)
	fa.set("childone", wsauditstore.View{InventoryRevision: 2, Events: []wsaudit.Envelope{
		trAuditEv("head1", 3, r.At.Add(3*time.Millisecond), wsaudit.KindToolResult, "", headBody),
	}})
	hresp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{
		CallerReplyID: "leadone",
		CallerWSKey:   callerKey,
		TargetReplyID: target,
		Sources:       []string{TranscriptSourceAudit},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hresp.Hits) != 1 {
		t.Fatalf("head hits = %d, want 1", len(hresp.Hits))
	}
	assertNoKeyFragment("audit head clip", hresp.Hits[0].Snippet)
}

// Ring windowed read skips unreadable entries without drifting Left past the requested window.
func TestTranscriptReadRingWindowSkipsUnreadableWithoutDrift(t *testing.T) {
	ctx := context.Background()
	const self = "selfring01"
	d, _ := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	var recs []wslive.RingRecord
	for i := range 5 {
		recs = append(recs, appendTranscriptRing(t, d.dir, self, wslive.RingEntry{
			Kind: wslive.RingUser,
			Text: fmt.Sprintf("rec-%d-%s", i, strings.Repeat("z", 500)),
		}))
	}
	// Corrupt rec 1 on disk so ReadRingEntry returns !ok.
	corruptPath := filepath.Join(wslive.RingDir(SessionDir(d.dir, self)), recs[1].Name)
	if err := os.WriteFile(corruptPath, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Window is [rec0, rec1(unreadable), rec2] (After: 2 from rec0). rec3 and rec4 are outside.
	var gotIDs []string
	seen := map[string]bool{}
	cursor := ""
	for range 10 {
		resp, err := d.TranscriptRead(ctx, TranscriptReadRequest{
			CallerReplyID: self,
			Source:        TranscriptSourceRing,
			ID:            recs[0].Name,
			After:         2,
			MaxBytes:      700,
			Cursor:        cursor,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range resp.Records {
			if !seen[r.ID] {
				seen[r.ID] = true
				gotIDs = append(gotIDs, r.ID)
			}
		}
		if cursor = resp.NextCursor; cursor == "" {
			break
		}
	}
	if len(gotIDs) != 2 || gotIDs[0] != recs[0].Name || gotIDs[1] != recs[2].Name {
		t.Fatalf("windowed ring read returned %v, want [%s %s]", gotIDs, recs[0].Name, recs[2].Name)
	}
}
