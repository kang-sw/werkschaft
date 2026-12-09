package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Snapshot contents and entry names, including directories, without contributing
// to the wrapper counters being measured.
func retiredPiTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			tree[rel] = "dir"
			return nil
		}
		raw, err := os.ReadFile(path)
		tree[rel] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestRetiredPiStartupZeroHistoryIO(t *testing.T) {
	warm := NewRunner(Options{Dir: t.TempDir()})
	warm.Start(nil)
	wait(t, "warm holder scan", warm.rejoined)
	warm.Close()
	var small int64
	for _, n := range []int{5, 60} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			dir := t.TempDir()
			store, _ := openCutoverTestMeta(t, dir)
			holders := newFakeHolders(t)
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("retired%03d", i)
				rec := Record{ReplyID: id, Backend: BackendPi, Lead: true, Root: dir, WSKey: "fixture", ClosedAt: "2026-01-01T00:00:00Z"}
				if i%3 == 0 {
					rec.HolderID = holders.add(holderSession{Kind: holderKindPiWorker, ReplyID: id})
				}
				session := wsdashboard.SessionDir(dir, id)
				if err := writeRecord(session, rec); err != nil {
					t.Fatal(err)
				}
				if err := wsdashboard.WriteRegistration(dir, registration(rec, time.Now())); err != nil {
					t.Fatal(err)
				}
				if err := wslive.AppendRing(wslive.RingDir(session), []wslive.RingEntry{{Kind: "reply", Text: "retained output"}}); err != nil {
					t.Fatal(err)
				}
				pi := filepath.Join(session, "pi", "session.jsonl")
				if err := os.MkdirAll(filepath.Dir(pi), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(pi, []byte("{\"type\":\"session\"}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				archive := filepath.Join(dir, "retired-pi-history", id)
				if err := os.CopyFS(archive, os.DirFS(session)); err != nil {
					t.Fatal(err)
				}
				if i%2 == 0 {
					if err := os.CopyFS(archive+".previous", os.DirFS(session)); err != nil {
						t.Fatal(err)
					}
				}
				raw, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.PutRecord(context.Background(), id, "", raw); err != nil {
					t.Fatal(err)
				}
			}
			snap, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			r := NewRunner(Options{Dir: dir, Holders: holders})
			t.Cleanup(r.Close)
			r.SetMeta(store, snap)
			beforeTree := retiredPiTree(t, filepath.Join(dir, "retired-pi-history"))
			// Prime the unrelated global config lease after slow archive creation.
			r.readKeepAwake()
			before := wsstate.FileIOCounters()["file_io_total"]
			phase := wsstate.BeginStartupPhase()
			r.Start(nil)
			phase = phase.Finish()
			delta := wsstate.FileIOCounters()["file_io_total"] - before
			t.Logf("startup N=%d file_io_total=%d sites=%v", n, delta, phase.SiteDeltas())
			if delta != 0 {
				t.Errorf("startup performed %d file operations for closed retired records", delta)
			}
			if n == 5 {
				small = delta
			} else if delta != small {
				t.Errorf("startup scaled with retired history: small=%d large=%d", small, delta)
			}
			if after := retiredPiTree(t, filepath.Join(dir, "retired-pi-history")); !reflect.DeepEqual(beforeTree, after) {
				t.Error("startup changed inert archives")
			}
			for site := range phase.SiteDeltas() {
				if strings.Contains(site, "pi_history") {
					t.Errorf("startup touched Pi history: %s", site)
				}
			}
			wait(t, "holder scan", r.rejoined)
			if len(r.convs) != 0 {
				t.Fatalf("retired records became resident: %d", len(r.convs))
			}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("retired%03d", i)
				state, err := r.Get(id)
				if err != nil || state.Status != StatusClosed {
					t.Fatalf("Get(%s) = %+v, %v", id, state, err)
				}
			}
		})
	}
}
