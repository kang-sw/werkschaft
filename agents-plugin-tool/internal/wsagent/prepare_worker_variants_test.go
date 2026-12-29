package wsagent

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestPrepareWorkerTriggerLaunchAuthorityAndModes(t *testing.T) {
	for _, variant := range []struct{ name, effective string }{
		{"off", "off"}, {"shadow", "shadow"}, {"warn", "warn"}, {"enforce", "enforce"}, {"degraded-enforce", "off"},
	} {
		for _, level := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite, PermissionFull} {
			t.Run(variant.name+"/"+string(level), func(t *testing.T) {
				backend := &fakeBackend{}
				h, parent, child, _, _ := rootFoldHarness(t, backend)
				if err := h.runner.writePermissionSelection(parent.id, parent.dir, PermissionFull); err != nil {
					t.Fatal(err)
				}
				var projected PermissionLevel
				h.runner.opts.WorkerToolProjection = func(_, _, _ string, _ []string, authority PermissionLevel, _ bool, _ WorkerToolExposure) (WorkerToolProjection, error) {
					projected = authority
					return WorkerToolProjection{DirectTools: []string{"do", "prepare"}, PrepareMode: variant.effective, Narrowed: variant.effective == "enforce", PrepareReporting: true}, nil
				}
				var notesMode string
				h.runner.opts.WorkerNotes = func(_, effective string) (string, error) {
					notesMode = effective
					return "fixture-worker-notes", nil
				}
				def := Profile{Backend: BackendClaude, WSTools: []string{"do", "prepare", "mailbox.send", "exec.locked"}}
				if err := h.runner.writePermissionSelection(child.id, child.dir, level); err != nil {
					t.Fatal(err)
				}
				const intact = "fixture-intact-playbook-body"
				var err error
				child.do(func() {
					child.stopProcess("")
					child.systemPrompt = intact
					err = child.startWorker(child.record(), def, false)
				})
				if err != nil {
					t.Fatal(err)
				}
				spec := backend.start(0)
				raw, err := os.ReadFile(spec.Instructions)
				if err != nil {
					t.Fatal(err)
				}
				body := string(raw)
				if spec.PermissionLevel != level || projected != level || !reflect.DeepEqual(spec.Profile.WSTools, def.WSTools) {
					t.Fatal("instruction projection changed launch authority or tool eligibility")
				}
				if notesMode != variant.effective || spec.prepareMode != variant.effective || !strings.Contains(body, "fixture-worker-notes") || strings.Count(body, intact) != 1 {
					t.Fatal("launch lost the effective notes mode or intact worker body")
				}
				contract := RenderWorkerPrepare(WorkerPrepareContext{Authority: level, Reporting: true})
				if active := variant.effective == "enforce"; active {
					if strings.Count(body, contract) != 1 {
						t.Fatal("actual launch did not inject exactly one authority-specific contract")
					}
				} else if strings.Contains(body, "## Worker Contract & ") {
					t.Fatal("nonactive launch received a worker contract")
				}
				wantExec := spec.ExecCutover && (level != PermissionReadOnly || variant.effective != "enforce")
				if strings.Contains(body, hostedExecLockedGuidance) != wantExec {
					t.Fatal("actual launch selected the wrong checked-exec guidance variant")
				}
			})
		}
	}
}
