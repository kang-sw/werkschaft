package wsdashboard_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type destructiveArchiveRuntime struct {
	*wsagent.Runner
	mode      string
	detached  bool
	factsRead int
}

func (r *destructiveArchiveRuntime) ArchiveFacts(ids []string) map[string]wsdashboard.ArchiveRuntimeFacts {
	r.factsRead += len(ids)
	// The index contains 1000 unrelated sessions. Each call must stay in the closure.
	for _, id := range ids {
		if id != "a" && id != "b" {
			panic("recheck read unrelated session " + id)
		}
	}
	facts := r.Runner.ArchiveFacts(ids)
	if r.detached && r.mode == "revived" {
		facts["a"] = wsdashboard.ArchiveRuntimeFacts{Known: true, Resident: true, Busy: true}
	}
	if r.detached && r.mode == "live" {
		if f, ok := facts["b"]; ok {
			f.Busy = true
			facts["b"] = f
		}
	}
	return facts
}
func (r *destructiveArchiveRuntime) ArchiveRelatedIDs(ids []string) []string {
	related := r.Runner.ArchiveRelatedIDs(ids)
	if r.detached && r.mode == "new-child" {
		related = append(related, "newchild")
	}
	return related
}
func (r *destructiveArchiveRuntime) ArchiveDetach(id string) error {
	if err := r.Runner.ArchiveDetach(id); err != nil {
		return err
	}
	r.detached = true
	return nil
}
func TestArchiveRealRunnerHostedClosure(t *testing.T) {
	for _, mode := range []string{"success", "live", "new-child", "revived", "static-pins"} {
		t.Run(mode, func(t *testing.T) {
			var rt *destructiveArchiveRuntime
			wsdashboard.RunArchiveHostedClosureTest(t, func(dir string, store *wsmeta.Store) wsdashboard.SessionArchiveRuntime {
				r := wsagent.NewRunner(wsagent.Options{Dir: dir})
				r.SetMeta(store, &wsmeta.Snapshot{})
				t.Cleanup(r.Close)
				for _, id := range []string{"a", "b"} {
					rec := wsagent.Record{SchemaVersion: 1, ReplyID: id, WSKey: "key" + id, Root: dir, Lead: id == "a", CreatedAt: "2026-12-01T00:00:00Z"}
					if id == "a" && mode == "static-pins" {
						rec.ClosedAt = "2026-12-02T00:00:00Z"
						rec.Mail = []string{"retained mail"}
						rec.PendingReports = []wsagent.PendingReport{{ID: "retained-report"}}
					}
					if id == "b" {
						rec.ClosedAt = "2026-12-02T00:00:00Z"
						rec.Parent = &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: "a"}
					}
					raw, _ := json.Marshal(rec)
					if err := store.PutRecord(context.Background(), id, "", raw); err != nil {
						t.Fatal(err)
					}
					if err := r.AdoptArchived(id); err != nil {
						t.Fatal(err)
					}
				}
				rt = &destructiveArchiveRuntime{Runner: r, mode: mode}
				return rt
			}, mode != "success" && mode != "static-pins")
			if rt.factsRead > 30 {
				t.Fatalf("recheck work exceeded closure bound: %d", rt.factsRead)
			}
		})
	}
}
