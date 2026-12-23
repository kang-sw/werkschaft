package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// workflowModeAcceptanceRecord builds one stamped lead record carrying the
// workflow-mode stamp, its binding, a queued apply intent, and a future
// (unknown to this daemon) member, ready for raw-JSON and SQLite trips.
func workflowModeAcceptanceRecord(replyID, backend string) Record {
	rec := Record{
		SchemaVersion: recordSchemaVersion,
		ReplyID:       replyID,
		Profile:       "lead",
		Backend:       backend,
		Root:          "/repo",
		WSKey:         "private-key",
		Lead:          true,
		HolderID:      "holder-1",
		SessionID:     "sess-1",
		SessionFile:   "sess-1.jsonl",
	}
	stampWorkflowMode(&rec, "vanilla", "holder-1", "sess-1", "sess-1.jsonl")
	rec.PendingWorkflowMode = &workflowModeIntent{
		Target:      "vanilla",
		ForceRotate: true,
		TriggerPath: workflowModeApplyTriggerPath,
	}
	return rec
}

// TestWorkflowModeAcceptanceRawJSONUnknownFieldsAndIntent is the T0 raw
// shape: the stamp, binding, and pending intent decode from wire JSON, a
// future unknown member rides a read-modify-write untouched, and clearing
// the known workflow members drops exactly those keys — the unknown member
// (and no phantom workflow stamp) survives.
func TestWorkflowModeAcceptanceRawJSONUnknownFieldsAndIntent(t *testing.T) {
	t.Parallel()
	rec := workflowModeAcceptanceRecord("wmraw", BackendClaude)
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	// A newer writer's member this daemon does not know, injected raw.
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	members["future_workflow_mode"] = json.RawMessage(`{"sequence":9007199254740993,"flags":["x",null,true]}`)
	raw, err = json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}

	var decoded Record
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := appliedWorkflowMode(decoded); got != "vanilla" {
		t.Fatalf("appliedWorkflowMode(raw) = %q, want vanilla (rec=%+v binding=%+v)", got, decoded.WorkflowModeApplied, decoded.WorkflowModeBinding)
	}
	intent := workflowModeIntentOf(decoded)
	if intent == nil || intent.Target != "vanilla" || !intent.ForceRotate || intent.TriggerPath != workflowModeApplyTriggerPath {
		t.Fatalf("reopened intent = %+v, want forced vanilla apply", intent)
	}
	if decoded.WorkflowModeBinding == nil || decoded.WorkflowModeBinding.SessionFile != "sess-1.jsonl" {
		t.Fatalf("binding = %+v, want session file sess-1.jsonl", decoded.WorkflowModeBinding)
	}

	// Read-modify-write: clear the optional workflow members (as a writer
	// that no longer stamps would) and require the unknown member intact
	// byte-for-byte while the known keys stay gone across a second cycle.
	decoded.WorkflowModeApplied = ""
	decoded.WorkflowModeBinding = nil
	decoded.PendingWorkflowMode = nil
	decoded.SessionID = ""
	decoded.SessionFile = ""
	decoded.HolderID = ""
	out, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(out, &saved); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"workflow_mode_applied", "workflow_mode_binding", "pending_workflow_mode"} {
		if _, ok := saved[key]; ok {
			t.Fatalf("cleared member %q resurrected: %s", key, out)
		}
	}
	var compactWant, compactGot bytes.Buffer
	if err := json.Compact(&compactWant, members["future_workflow_mode"]); err != nil {
		t.Fatal(err)
	}
	if err := json.Compact(&compactGot, saved["future_workflow_mode"]); err != nil {
		t.Fatalf("unknown member lost on rewrite: %s", out)
	}
	if compactWant.String() != compactGot.String() {
		t.Fatalf("unknown member = %s, want %s", compactGot.String(), compactWant.String())
	}
	// The cleared record reads as the logical wsflow baseline and the
	// cleared intent stays cleared: no synthesis.
	var again Record
	if err := json.Unmarshal(out, &again); err != nil {
		t.Fatal(err)
	}
	if got := appliedWorkflowMode(again); got != "wsflow" {
		t.Fatalf("cleared applied = %q, want wsflow baseline", got)
	}
	if workflowModeIntentOf(again) != nil {
		t.Fatalf("cleared intent resurrected: %+v", again.PendingWorkflowMode)
	}
}

// TestWorkflowModeAcceptanceRecordSQLiteRoundTripReopen drives the real
// wsmeta SQLite store: the stamp/intent/unknown trip through a PutRecord,
// a delta PatchRecord (the runner's persistSQLiteRecord second write),
// a durable PutDurableAgentRecord (the Werk row), close, reopen, and the
// reopened intent still validates with its session-file provenance.
func TestWorkflowModeAcceptanceRecordSQLiteRoundTripReopen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "meta")
	open := func() *wsmeta.Store {
		t.Helper()
		s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Common (external-backend) row through the runner's own persist
	// seam, which Puts first and delta-Patches on the second write.
	store := open()
	if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	runner := &Runner{meta: store}
	recDir := filepath.Join(t.TempDir(), "wmcommon")
	if err := os.MkdirAll(recDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := workflowModeAcceptanceRecord("wmcommon", BackendClaude)
	// Inject the unknown member through the raw codec so the marshaled
	// bytes the store receives carry it.
	raw0, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw0, &members); err != nil {
		t.Fatal(err)
	}
	members["future_workflow_mode"] = json.RawMessage(`"keep-through-sqlite"`)
	raw0, err = json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw0, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Label = "first"
	if err := runner.persistSQLiteRecord(recDir, rec); err != nil {
		t.Fatal(err)
	}
	// Second write takes the delta path: retarget the intent and drop
	// the holder, leaving session/file provenance to carry the stamp.
	rec.Label = "second"
	rec.HolderID = ""
	rec.PendingWorkflowMode = &workflowModeIntent{
		Target:      "vanilla",
		ForceRotate: true,
		TriggerPath: workflowModeApplyTriggerPath,
	}
	if err := runner.persistSQLiteRecord(recDir, rec); err != nil {
		t.Fatal(err)
	}

	// Durable (Werk) row through its private table.
	wrec := workflowModeAcceptanceRecord("wmdurable", BackendWerk)
	wraw, err := json.Marshal(wrec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{
		ReplyID: wrec.ReplyID, Backend: wrec.Backend, JSON: wraw,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = open()
	defer func() {
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	row, found, err := store.Record(ctx, "wmcommon")
	if err != nil || !found {
		t.Fatalf("common record found=%v err=%v", found, err)
	}
	reopened, err := decodeRecord("wmcommon", "wmcommon", row.JSON)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Label != "second" {
		t.Fatalf("delta patch lost: label = %q", reopened.Label)
	}
	if got := appliedWorkflowMode(reopened); got != "vanilla" {
		t.Fatalf("reopened applied = %q, want vanilla via session/file (binding=%+v)", got, reopened.WorkflowModeBinding)
	}
	if intent := workflowModeIntentOf(reopened); intent == nil || intent.Target != "vanilla" || !intent.ForceRotate {
		t.Fatalf("reopened common intent = %+v", reopened.PendingWorkflowMode)
	}
	var rowMembers map[string]json.RawMessage
	if err := json.Unmarshal(row.JSON, &rowMembers); err != nil {
		t.Fatal(err)
	}
	if string(rowMembers["future_workflow_mode"]) != `"keep-through-sqlite"` {
		t.Fatalf("unknown member through SQLite = %s", rowMembers["future_workflow_mode"])
	}

	drows, err := store.DurableAgentRecords(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var drec Record
	var seen bool
	for _, d := range drows {
		if d.ReplyID != "wmdurable" {
			continue
		}
		seen = true
		drec, err = decodeRecord("wmdurable", "wmdurable", d.JSON)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !seen {
		t.Fatal("durable record missing after reopen")
	}
	if got := appliedWorkflowMode(drec); got != "vanilla" {
		t.Fatalf("reopened durable applied = %q, want vanilla", got)
	}
	if intent := workflowModeIntentOf(drec); intent == nil || intent.TriggerPath != workflowModeApplyTriggerPath {
		t.Fatalf("reopened durable intent = %+v", drec.PendingWorkflowMode)
	}
}
