package wsagent

import (
	"os"
	"strings"
	"testing"
)

func TestPrepareEventTimeAndActiveNotesWorkerLaunchMode(t *testing.T) {
	for _, mode := range []string{"off", "shadow", "warn", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			backend := &fakeBackend{}
			h, _, child, _, _ := rootFoldHarness(t, backend)
			h.runner.opts.WorkerToolProjection = func(string, string, string, []string, PermissionLevel, bool, WorkerToolExposure) (WorkerToolProjection, error) {
				return WorkerToolProjection{DirectTools: []string{"do", "prepare"}, PrepareMode: mode, Narrowed: mode == "enforce"}, nil
			}
			var gotRoot, gotMode string
			h.runner.opts.WorkerNotes = func(root, effective string) (string, error) {
				gotRoot, gotMode = root, effective
				return "fixture-machine-notes", nil
			}
			def := Profile{Backend: BackendClaude, WSTools: []string{"do", "prepare", "mailbox.send"}}
			if err := h.runner.writePermissionSelection(child.id, child.dir, PermissionWorkdirWrite); err != nil {
				t.Fatal(err)
			}
			var err error
			child.do(func() { child.stopProcess(""); err = child.startWorker(child.record(), def, false) })
			if err != nil {
				t.Fatal(err)
			}
			spec := backend.start(0)
			raw, err := os.ReadFile(spec.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			if gotRoot != child.record().Root || gotMode != spec.prepareMode || gotMode != mode {
				t.Fatalf("notes=(%q,%q) spec mode=%q", gotRoot, gotMode, spec.prepareMode)
			}
			if !strings.Contains(string(raw), "fixture-machine-notes") {
				t.Fatal("worker notes were not composed")
			}
		})
	}
}
