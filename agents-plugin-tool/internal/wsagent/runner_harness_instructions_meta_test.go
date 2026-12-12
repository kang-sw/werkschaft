package wsagent

import (
	"io"
	"reflect"
	"testing"
)

type noopProc struct{ Process }

func TestRunnerSessionMetaHarnessInstructions(t *testing.T) {
	current := HarnessInstructionParts{Harness: "h1", Model: "m1"}
	r := &Runner{
		instance: "daemon-1",
		convs:    map[string]*conv{},
		opts: Options{
			Log: io.Discard,
			HarnessInstructions: func(string, string) (HarnessInstructionParts, error) {
				return current, nil
			},
		},
	}

	rec := Record{
		ReplyID:  "sess-hi-meta",
		Backend:  "extension-fixture",
		Model:    "exact/model-1",
		HolderID: "holder-1",
		Lead:     true,
	}
	r.applyHarnessInstructionsStamp(&rec, current, true, false, false, rec)

	c := &conv{rec: rec, proc: noopProc{}}
	r.convs[rec.ReplyID] = c

	// Live unclosed process -> current.
	meta, ok := r.SessionMeta(rec.ReplyID)
	if !ok || !meta.HasProcess || meta.HarnessInstructions == nil {
		t.Fatalf("expected live HarnessInstructions in SessionMeta: ok=%v meta=%+v", ok, meta)
	}
	if meta.HarnessInstructions.State != HarnessInstructionsCurrent || len(meta.HarnessInstructions.Stale) != 0 {
		t.Fatalf("unexpected current status: %+v", meta.HarnessInstructions)
	}

	// Global harness instruction changes -> pending harness.
	current.Harness = "h2"
	meta, _ = r.SessionMeta(rec.ReplyID)
	if meta.HarnessInstructions == nil || meta.HarnessInstructions.State != HarnessInstructionsPending ||
		!reflect.DeepEqual(meta.HarnessInstructions.Stale, []string{HarnessInstructionsLevelHarness}) {
		t.Fatalf("unexpected pending harness status: %+v", meta.HarnessInstructions)
	}

	// Model switch + model instruction change -> pending both + applied_model.
	current.Model = "m2"
	c.mu.Lock()
	c.rec.Model = "exact/model-2"
	c.mu.Unlock()
	meta, _ = r.SessionMeta(rec.ReplyID)
	if meta.HarnessInstructions == nil ||
		meta.HarnessInstructions.State != HarnessInstructionsPending ||
		!reflect.DeepEqual(meta.HarnessInstructions.Stale, []string{HarnessInstructionsLevelHarness, HarnessInstructionsLevelModel}) ||
		meta.HarnessInstructions.AppliedModel != "exact/model-1" {
		t.Fatalf("unexpected model-switch status: %+v", meta.HarnessInstructions)
	}

	// No trusted stamp -> unknown.
	c.mu.Lock()
	c.rec.HarnessInstructionsApplied = nil
	c.mu.Unlock()
	meta, _ = r.SessionMeta(rec.ReplyID)
	if meta.HarnessInstructions == nil || meta.HarnessInstructions.State != HarnessInstructionsUnknown {
		t.Fatalf("unexpected unknown status: %+v", meta.HarnessInstructions)
	}

	// Stopped/closed process -> nil status.
	c.mu.Lock()
	c.proc = nil
	c.mu.Unlock()
	meta, _ = r.SessionMeta(rec.ReplyID)
	if meta.HarnessInstructions != nil {
		t.Fatalf("expected nil HarnessInstructions when proc is nil: %+v", meta.HarnessInstructions)
	}
}
