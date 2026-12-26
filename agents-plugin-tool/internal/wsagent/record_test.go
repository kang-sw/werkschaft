package wsagent

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestHostedObservedLegacySnapshotRewrite runs a typed old-reader rewrite,
// rather than merely deleting an observed JSON field in a modern snapshot.
func TestHostedObservedLegacySnapshotRewrite(t *testing.T) {
	t.Parallel()
	dashboard := t.TempDir()
	dir := wsdashboard.SessionDir(dashboard, "retainedchild")
	now := func() time.Time { return time.UnixMilli(900000) }
	writer := newLiveWriter(dir, "retained-key", "pi", now, io.Discard)
	first := wslive.ModelObservation{ID: "first", Model: "output-one", Source: "pi.assistant", At: 1000, Effort: "low", EffortSource: "message"}
	last := wslive.ModelObservation{ID: "last", Model: "output-two", Source: "pi.assistant", At: 2000}
	for _, o := range []wslive.ModelObservation{first, last} {
		writer.applyQuiet(wslive.Event{Kind: wslive.KindStatus, Observed: &o})
	}
	child := wslive.ModelObservation{ID: "child", Model: "independent-child", Source: "claude.assistant", At: 1500}
	writer.apply(wslive.Event{Kind: wslive.KindAgent, AgentID: "native-child", Status: wslive.StatusDone, Observed: &child})
	writer.writeSnapshot()

	// This is the pre-evidence typed shape for the members needed by this
	// fixture. Old writers reconstruct state, then marshal known fields only.
	var legacy struct {
		SchemaVersion int    `json:"schemaVersion"`
		ReplyID       string `json:"replyId"`
		UpdatedAt     int64  `json:"updatedAt"`
		Lead          struct {
			wslive.Activity
		} `json:"lead"`
		Agents []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"agents"`
	}
	raw, err := os.ReadFile(wslive.SnapshotPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	rewritten, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rewritten, []byte(`"observed"`)) {
		t.Fatalf("legacy typed writer unexpectedly knows evidence: %s", rewritten)
	}
	if err := os.WriteFile(wslive.SnapshotPath(dir), rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := wslive.ReadSnapshot(wslive.SnapshotPath(dir))
	if err != nil || old.Lead.Observed != nil {
		t.Fatalf("rewrite did not discard nested evidence: %+v, %v", old.Lead.Observed, err)
	}
	restored := newLiveWriter(dir, "retained-key", "pi", now, io.Discard)
	// Replayed older blocks do not move the first original observation time.
	first.At = 800000
	restored.applyQuiet(wslive.Event{Kind: wslive.KindStatus, Observed: &first})
	snap := restored.st.Snapshot(900000)
	if own := snap.Lead.Observed; own == nil || own.Current.ID != "last" || own.Current.At != 2000 || own.Current.Effort != "" || len(own.History) != 2 || own.History[0].At != 1000 {
		t.Fatalf("old-writer/replay lost original evidence: %+v", own)
	}
	if len(snap.Agents) != 1 || snap.Agents[0].Observed == nil || snap.Agents[0].Observed.Current.Model != child.Model {
		t.Fatalf("finished child evidence lost: %+v", snap.Agents)
	}
	// A closed daemon conversation also reads the retained own evidence,
	// even before a modern writer has replaced the legacy snapshot.
	r := NewRunner(Options{Dir: dashboard, Now: now})
	st := r.closedState(Record{ReplyID: "retainedchild", ClosedAt: "2026-11-15T00:00:00Z", Model: "requested", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}})
	if st.Observed == nil || st.Observed.ID != "last" || st.Observed.Model != "output-two" || st.Observed.At != 2000 {
		t.Fatalf("closed state lost retained own evidence: %+v", st)
	}
	row := SpawnAgentEvent(st, "child-key")
	if row.Observed == nil || row.Observed.Model != "output-two" || row.Model != "requested" || row.OutputTps != nil {
		t.Fatalf("closed spawn row lost response provenance: %+v", row)
	}
}

func TestRecordUnknownMembersRoundTrip(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		extra string
	}{
		{name: "legacy"},
		{name: "newer", extra: `,
			"future_recovery": {"sequence": 9007199254740993, "items": [true, "saved", null]},
			"future_null": null,
			"future_string": "keep me",
			"unknown": [1, 2, 3]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "recordroundtrip")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			fixture := `{
				"schema_version": 1,
				"reply_id": "recordroundtrip",
				"profile": "chat",
				"backend": "pi",
				"root": "workspace",
				"ws_session_key": "private-key",
				"created_at": "2026-11-13T00:00:00Z",
				"holder_id": "old-holder",
				"MODEL": "old-model"` + tc.extra + `}`
			if err := os.WriteFile(recordPath(dir), []byte(fixture), 0o600); err != nil {
				t.Fatal(err)
			}
			var original map[string]json.RawMessage
			if err := json.Unmarshal([]byte(fixture), &original); err != nil {
				t.Fatal(err)
			}
			for pass := 0; pass < 2; pass++ {
				rec, err := readRecord(dir)
				if err != nil {
					t.Fatal(err)
				}
				if pass == 0 && (rec.HolderID != "old-holder" || rec.Model != "old-model") {
					t.Fatalf("known fields were not decoded: holder %q, model %q", rec.HolderID, rec.Model)
				}
				rec.Label = "updated"
				rec.HolderID, rec.Model = "", ""
				if err := writeRecord(dir, rec); err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(recordPath(dir))
				if err != nil {
					t.Fatal(err)
				}
				var saved map[string]json.RawMessage
				if err := json.Unmarshal(raw, &saved); err != nil {
					t.Fatal(err)
				}
				if string(saved["schema_version"]) != "1" || string(saved["label"]) != `"updated"` {
					t.Fatalf("schema or known-field edit changed: %s", raw)
				}
				for _, key := range []string{"holder_id", "model", "MODEL"} {
					if _, exists := saved[key]; exists {
						t.Fatalf("cleared optional field %q resurrected: %s", key, raw)
					}
				}
				for _, key := range []string{"future_recovery", "future_null", "future_string", "unknown"} {
					want, exists := original[key]
					got, kept := saved[key]
					if exists != kept {
						t.Fatalf("unknown member %q presence = %v, want %v", key, kept, exists)
					}
					if !exists {
						continue
					}
					var compactWant, compactGot bytes.Buffer
					if err := json.Compact(&compactWant, want); err != nil {
						t.Fatal(err)
					}
					if err := json.Compact(&compactGot, got); err != nil {
						t.Fatal(err)
					}
					if compactWant.String() != compactGot.String() {
						t.Fatalf("unknown member %q = %s, want %s", key, got, want)
					}
				}
			}
		})
	}
}

// holder_native_auto_id is a T0 additive member bound to holder_id: it
// round-trips, is omitted when empty, is cleared by every holder rebinding,
// and authorizes nothing once holder_id moves on (an older writer preserves
// it as an unknown member while relaunching under a new holder).
func TestRecordHolderNativeAutoIDT0RoundTrip(t *testing.T) {
	t.Parallel()
	const base = `"schema_version":1,"reply_id":"heldauto","profile":"p","backend":"claude","root":"/tmp","ws_session_key":"k","created_at":"2026-12-26T00:00:00Z"`
	decode := func(t *testing.T, raw string) Record {
		t.Helper()
		var rec Record
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	members := func(t *testing.T, rec Record) map[string]json.RawMessage {
		t.Helper()
		out, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	bound := decode(t, `{`+base+`,"holder_id":"holder-1","host_pid":42,"holder_native_auto_id":"holder-1"}`)
	if bound.HolderNativeAutoID != "holder-1" || !bound.heldNativeAuto() {
		t.Fatalf("bound record: id=%q held=%v", bound.HolderNativeAutoID, bound.heldNativeAuto())
	}
	if got := string(members(t, bound)["holder_native_auto_id"]); got != `"holder-1"` {
		t.Fatalf("holder_native_auto_id re-encoded as %s", got)
	}
	// The file store keeps it too.
	dir := filepath.Join(t.TempDir(), "heldauto")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(dir, bound); err != nil {
		t.Fatal(err)
	}
	if back, err := readRecord(dir); err != nil || back.HolderNativeAutoID != "holder-1" || !back.heldNativeAuto() {
		t.Fatalf("file round-trip: %+v, %v", back, err)
	}

	legacy := decode(t, `{`+base+`,"holder_id":"holder-1"}`)
	if legacy.HolderNativeAutoID != "" || legacy.heldNativeAuto() {
		t.Fatal("legacy record claims native auto")
	}
	if _, ok := members(t, legacy)["holder_native_auto_id"]; ok {
		t.Fatal("empty holder_native_auto_id was written")
	}

	reset := bound
	reset.resetHolder("holder-2", 7)
	if reset.HolderID != "holder-2" || reset.HolderNativeAutoID != "" || reset.heldNativeAuto() {
		t.Fatalf("resetHolder kept the binding: %+v", reset)
	}
	if _, ok := members(t, reset)["holder_native_auto_id"]; ok {
		t.Fatal("cleared holder_native_auto_id was written")
	}
	reset.resetHolder("", 0)
	if reset.heldNativeAuto() {
		t.Fatal("unbound record claims native auto")
	}

	// An older daemon rebinds holder_id and preserves the member unchanged.
	stale := decode(t, `{`+base+`,"holder_id":"holder-3","holder_native_auto_id":"holder-1"}`)
	if stale.heldNativeAuto() {
		t.Fatal("stale binding authorized native auto")
	}
	if got := string(members(t, stale)["holder_native_auto_id"]); got != `"holder-1"` {
		t.Fatalf("stale member not preserved: %s", got)
	}
	if cleared := decode(t, `{`+base+`,"holder_native_auto_id":"holder-1"}`); cleared.heldNativeAuto() {
		t.Fatal("binding without a holder authorized native auto")
	}
	if lead := decode(t, `{`+base+`,"lead":true,"holder_id":"holder-1","holder_native_auto_id":"holder-1"}`); !lead.Lead || lead.heldNativeAuto() {
		t.Fatalf("lead record: lead=%v held=%v", lead.Lead, lead.heldNativeAuto())
	}
}

// TestRecordTurnStartBindingT0RoundTrip: the replay boundary's holder binding
// and the Codex prompt marker are optional members an older writer keeps
// unread, so a value it left stale must prove nothing.
func TestRecordTurnStartBindingT0RoundTrip(t *testing.T) {
	t.Parallel()
	seed := Record{ReplyID: "r", Backend: BackendCodex, HolderID: "h1"}
	if raw := string(mustJSON(t, seed)); strings.Contains(raw, "turn_start_holder_id") || strings.Contains(raw, "codex_prompt_seq") {
		t.Fatalf("empty members were written: %s", raw)
	}
	seed.setTurnStartSeq(7)
	seed.markCodexPrompt()
	if seed.TurnStartHolderID != "h1" || !seed.codexStartPending() {
		t.Fatalf("stamped record: bound=%q marker=%d", seed.TurnStartHolderID, seed.CodexPromptSeq)
	}

	olderWrite := func(edit func(*preSidecarRecord)) Record {
		t.Helper()
		var old preSidecarRecord
		if err := json.Unmarshal(mustJSON(t, seed), &old); err != nil {
			t.Fatal(err)
		}
		edit(&old)
		var next Record
		if err := json.Unmarshal(mustJSON(t, old), &next); err != nil {
			t.Fatal(err)
		}
		if next.TurnStartHolderID != "h1" || next.CodexPromptSeq != 7 {
			t.Fatalf("older rewrite dropped members: bound=%q marker=%d", next.TurnStartHolderID, next.CodexPromptSeq)
		}
		return next
	}
	if next := olderWrite(func(old *preSidecarRecord) { old.Label = "edited" }); !next.codexStartPending() {
		t.Fatal("an unrelated older rewrite invalidated the marker")
	}
	if next := olderWrite(func(old *preSidecarRecord) { old.TurnStartSeq = 9 }); next.codexStartPending() {
		t.Fatal("marker of an earlier boundary trusted")
	}
	if next := olderWrite(func(old *preSidecarRecord) { old.HolderID = "h2" }); next.codexStartPending() {
		t.Fatal("marker of an earlier holder trusted")
	}

	// A new sequence, a new holder and the turn's end each clear the marker.
	// TurnStartSeq stays: it is also the task's identity.
	restamped, moved, ended := seed, seed, seed
	restamped.setTurnStartSeq(7)
	moved.resetHolder("h2", 2)
	clearActiveTurn(&ended)
	for name, rec := range map[string]Record{"new stamp": restamped, "new holder": moved, "turn end": ended} {
		if rec.CodexPromptSeq != 0 || rec.codexStartPending() || rec.TurnStartSeq != 7 || rec.TurnStartHolderID != "h1" {
			t.Errorf("%s: marker=%d boundary=%d bound=%q", name, rec.CodexPromptSeq, rec.TurnStartSeq, rec.TurnStartHolderID)
		}
	}
	other := Record{Backend: BackendClaude, HolderID: "h1"}
	other.setTurnStartSeq(7)
	other.markCodexPrompt()
	if other.CodexPromptSeq != 0 {
		t.Fatal("another harness got a Codex marker")
	}
}

// TestRegistrationCarriesTheSpawnerForTheDashboardHead pins the runner's row:
// a spawned conversation's registration names its parent's reply-id (the
// dashboard head reads it from the row it already holds), and any other
// conversation's names none.
func TestRegistrationCarriesTheSpawnerForTheDashboardHead(t *testing.T) {
	t.Parallel()
	now := time.Now()
	kid := registration(Record{ReplyID: "kidsession", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "ownersession"}}, now)
	if kid.ParentReplyID != "ownersession" {
		t.Fatalf("spawned row names parent %q, want ownersession", kid.ParentReplyID)
	}
	if lone := registration(Record{ReplyID: "lonesession"}, now); lone.ParentReplyID != "" {
		t.Fatalf("an unspawned row names parent %q", lone.ParentReplyID)
	}
}
