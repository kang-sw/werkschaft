package wsdashboard_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstracker"
)

// These are operation-count correctness tests, not elapsed-time benchmarks.
// Counters observe real attempted wsstate wrapper operations, including failed
// attempts. They exclude raw os calls, subprocess I/O and SQLite VFS activity.
// The daemon owns its metadata store exclusively; its SQLite activity is not
// observed here. The persistence bucket opens a separate store with an observer.
// Process-global counters require serial tests and a quiescent fixture; no
// startup, teardown, audit seeding or file-list warming belongs in a bucket.
func commandModalMeasure(t *testing.T, f *commandModalFixture, bucket string, action func()) map[string]int64 {
	t.Helper()
	f.settle(t)
	before := wsstate.FileIOCounters()
	action()
	after := wsstate.FileIOCounters()
	delta := map[string]int64{}
	for key, value := range after {
		if n := value - before[key]; n != 0 {
			delta[key] = n
		}
	}
	t.Logf("bucket=%s operations=%v (wrapper coverage only; SQLite VFS/raw os excluded)", bucket, delta)
	return delta
}

// commandModalTracker supplies the two read methods exercised by the modal's
// search route over a resident tracker view. The real parser and hit/excerpt
// engine run; registry/git reload, sync and writes are outside this fixture.
// Other host methods are deliberately absent: an accidental call fails loudly.
type commandModalSearchHost struct {
	wsdashboard.TrackerHost
	view *wstracker.View
}

func commandModalTracker(t *testing.T) wsdashboard.TrackerHost {
	t.Helper()
	const id = "root.pc#1"
	return &commandModalSearchHost{view: &wstracker.View{
		Items:     map[string]wstracker.ItemView{id: {ID: id, Kind: "task", Title: "needle tracker", Body: "needle tracker body"}},
		ItemOrder: []string{id},
	}}
}
func (h *commandModalSearchHost) Stores() ([]wsdashboard.TrackerStore, error) {
	return []wsdashboard.TrackerStore{{ID: "command-modal", Label: "Command modal"}}, nil
}
func (h *commandModalSearchHost) Search(_ context.Context, _, query string) ([]string, error) {
	q, err := wstracker.ParseQuery(query)
	if err != nil {
		return nil, err
	}
	return h.view.Search(q), nil
}
func (h *commandModalSearchHost) SearchHits(_ context.Context, _, query string) ([]wsdashboard.TrackerSearchHit, error) {
	q, err := wstracker.ParseQuery(query)
	if err != nil {
		return nil, err
	}
	out := []wsdashboard.TrackerSearchHit{}
	for _, hit := range h.view.SearchHits(q) {
		out = append(out, wsdashboard.TrackerSearchHit{ID: hit.ID, Title: hit.Title, Kind: hit.Kind, Field: hit.Field, Text: hit.Text})
	}
	return out, nil
}

func seedCommandModalSearch(t *testing.T, f *commandModalFixture) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, "needle.txt"), []byte("needle content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	audit := f.daemon.AuditStore()
	if audit == nil {
		t.Fatal("real audit store unavailable")
	}
	if err := audit.Append(context.Background(), wsaudit.Envelope{V: 1, ID: "modal-audit-1", Seq: 1, Session: f.leadA, At: time.Now(), Harness: "claude", Kind: wsaudit.KindToolResult, Out: "needle audit"}); err != nil {
		t.Fatal(err)
	}
	if err := audit.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	commandModalResponse(t, f, http.MethodGet, "/s/"+f.leadA+"/fs/find?q=needle", "", "needle.txt")
}
func commandModalResponse(t *testing.T, f *commandModalFixture, method, path, body, contains string) {
	t.Helper()
	res := f.request(method, path, body)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), contains) {
		t.Fatalf("%s %s = %d %s; want 200 containing %q", method, path, res.Code, res.Body, contains)
	}
	if !json.Valid(res.Body.Bytes()) {
		t.Fatalf("%s: invalid JSON: %s", path, res.Body)
	}
}

func TestCommandModalFileOpBudget(t *testing.T) {
	f := newCommandModalFixture(t)
	seedCommandModalSearch(t, f)
	ctx := context.Background()
	t.Run("interactive-state", func(t *testing.T) {
		// Keystroke/open/close browser dispatch is covered by the Chromium test.
		// State uses the real manager directly, excluding HTTP auth's common stat.
		delta := commandModalMeasure(t, f, "interactive-state", func() {
			for range 100 {
				st, err := f.manager.State(ctx, f.leadA)
				if err != nil || st.MiniReplyID != f.miniA {
					t.Fatalf("state=%+v err=%v", st, err)
				}
				if err := f.manager.VerifyMiniOwnership(f.leadA, f.miniA); err != nil {
					t.Fatal(err)
				}
			}
		})
		if delta["file_io_total"] != 0 {
			t.Fatalf("resident mini reads touched storage: %v", delta)
		}
	})
	t.Run("interactive-http-state", func(t *testing.T) {
		// Authenticated HTTP retains the common localhost-secret stat on every
		// request. Report its full count instead of subtracting it or calling
		// the whole HTTP path file-free. The manager-only assertion above is
		// the zero-I/O contract; this bucket covers the actual route adapter.
		delta := commandModalMeasure(t, f, "interactive-http-state", func() {
			commandModalResponse(t, f, http.MethodGet, "/s/"+f.leadA+"/mini-chat", "", f.miniA)
		})
		t.Logf("HTTP mini state: auth stat attempts=%d total wrapper attempts=%d", delta["file_io_stat"], delta["file_io_total"])
	})
	t.Run("dispatch", func(t *testing.T) {
		for _, tc := range []struct{ name, path, contains string }{
			{"#", "/api/conv/search?q=needle", "hits"},
			{"file-paths", "/s/" + f.leadA + "/fs/find?q=needle", "needle.txt"},
			{"file-content", "/s/" + f.leadA + "/fs/search?q=needle", "needle"},
			{"audit", "/s/" + f.leadA + "/audit/search?q=needle", "modal-audit-1"},
			{"tracker", "/tracker/stores/command-modal/search?q=needle&excerpts=1", "root.pc#1"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				commandModalMeasure(t, f, "dispatch/"+tc.name, func() { commandModalResponse(t, f, http.MethodGet, tc.path, "", tc.contains) })
			})
		}
	})
	t.Run("explicit-send", func(t *testing.T) {
		commandModalMeasure(t, f, "explicit-send/admission", func() {
			commandModalResponse(t, f, http.MethodPost, "/s/"+f.leadA+"/mini-chat/send", `{"prompt":"measurement lookup"}`, f.miniA)
		})
		// Stop joins the controlled process; include cleanup work separately from
		// admission and complete it before measuring persistence/harness changes.
		commandModalMeasure(t, f, "explicit-send/stop", func() {
			if err := f.manager.Stop(ctx, f.leadA); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("persistence", func(t *testing.T) {
		// An independently owned store avoids reopening the daemon's exclusive
		// connection. Its observer counts transaction attempts, not SQLite VFS
		// operations; it says nothing about the manager's own store traffic.
		var writes atomic.Int64
		store, err := wsmeta.Open(t.TempDir(), wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
			if stage == "before-commit" {
				writes.Add(1)
			}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		})
		if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
			t.Fatal(err)
		}
		rec := wsmeta.MiniAssistantRecord{LeadReplyID: f.leadB, MiniReplyID: f.miniB, ExplicitHarness: "claude", UpdatedAt: 1}
		before := writes.Load()
		commandModalMeasure(t, f, "persistence/PutMiniAssistant", func() {
			if err := store.PutMiniAssistant(ctx, rec); err != nil {
				t.Fatal(err)
			}
		})
		if n := writes.Load() - before; n != 1 {
			t.Fatalf("one successful row update: before-commit attempts=%d", n)
		}
		t.Log("independent PutMiniAssistant: 1 before-commit attempt, returned success")
		before = writes.Load()
		commandModalMeasure(t, f, "persistence/Snapshot.Load", func() {
			snap, err := store.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if snap.MiniAssistants[f.leadB] != rec {
				t.Fatalf("mapping did not round trip: %+v", snap.MiniAssistants[f.leadB])
			}
		})
		if n := writes.Load() - before; n != 0 {
			t.Fatalf("snapshot read: before-commit attempts=%d", n)
		}
		t.Log("independent Snapshot.Load: 0 before-commit attempts")
	})
	t.Run("harness-change", func(t *testing.T) {
		commandModalMeasure(t, f, "harness-change", func() {
			st, err := f.manager.SetHarness(ctx, f.leadA, "codex", "", "", "")
			if err != nil || st.MiniReplyID != f.miniA || st.ExplicitHarness != "codex" {
				t.Fatalf("harness=%+v err=%v", st, err)
			}
		})
	})
	t.Log("No Windows antivirus latency or complete syscall count is claimed; raw workspace reads and SQLite need an external file-activity tracer.")
}
