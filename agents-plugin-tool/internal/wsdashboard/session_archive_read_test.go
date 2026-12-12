package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func coldReadFixture(t *testing.T) (*sessionArchive, archiveGroup) {
	t.Helper()
	a, g := archiveFixture(t)
	for i := range g.Members {
		s, ok := a.idx.Session(g.Members[i].ID)
		if !ok {
			t.Fatal("fixture missing session")
		}
		g.Members[i].Row.RowJSON, _ = json.Marshal(s)
		shadowOK(t, wslive.AppendRing(wslive.RingDir(SessionDir(a.dir, s.ReplyID)), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "cold retained text"}}))
	}
	shadowOK(t, a.archiveGroup(context.Background(), g))
	return a, g
}

func TestArchivedReaderReadOnlyAndConflict(t *testing.T) {
	a, _ := coldReadFixture(t)
	rt := a.rt.(*archiveRuntimeFake)
	r := pageReader{dir: a.dir, index: a.idx, archive: a, source: a.idx.opts.Source, entries: newEntryFiles(), snapshots: &SnapshotCache{}}
	view, _, _, ok, err := r.readSessionWith("a", nil, true, true)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if view.Adapter || view.Hosted || view.Live || view.CanEditSettings || !view.SavedConversation {
		t.Fatalf("not read only: %+v", view)
	}
	cold := ArchivedSessionDir(a.dir, "20261211", "a")
	if !archiveExists(cold) || archiveExists(SessionDir(a.dir, "a")) || wslive.RingPinned(wslive.RingDir(cold)) {
		t.Fatal("read relocated or pinned history")
	}
	if len(rt.adopted) != 0 {
		t.Fatal("read adopted runner", rt.adopted)
	}
	hot := register(t, a.dir, "a", t.TempDir(), time.Now())
	shadowOK(t, wslive.AppendRing(wslive.RingDir(SessionDir(a.dir, "a")), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "hot new text"}}))
	a.idx.reread("a")
	shadowOK(t, a.reconcile(context.Background(), []string{"a"}))
	live, _, ok, err := r.servedWithError("a")
	if err != nil || !ok || live.Project != hot.Project {
		t.Fatal("default did not choose hot", live, ok, err)
	}
	r.archiveCopy = true
	copy, _, _, ok, err := r.readSessionWith("a", nil, true, true)
	if err != nil || !ok || copy.Project == hot.Project || copy.Adapter || copy.Hosted {
		t.Fatal("archive selector did not choose read only copy", copy.Project, ok, err)
	}
	rows, err := a.meta.CatalogGet(context.Background(), []string{"a"})
	shadowOK(t, err)
	if rows["a"].Location != wsmeta.ArchiveConflict {
		t.Fatal(rows)
	}
	assertArchiveBytes(t, cold, "a")
}

func TestArchivedWorktreePurgeBothCopies(t *testing.T) {
	a, g := coldReadFixture(t)
	d := a.daemon
	d.archive = a
	var frozen Session
	shadowOK(t, json.Unmarshal(g.Members[0].Row.RowJSON, &frozen))
	// Keep c outside the target, then recreate a as an old writer would.
	rows, err := a.meta.CatalogGet(context.Background(), []string{"c"})
	shadowOK(t, err)
	other := rows["c"]
	var s Session
	shadowOK(t, json.Unmarshal(other.RowJSON, &s))
	s.Project = t.TempDir()
	other.RowJSON, _ = json.Marshal(s)
	shadowOK(t, a.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{other}, nil))
	register(t, a.dir, "a", frozen.Project, a.now().Add(-time.Hour))
	a.idx.reread("a")
	shadowOK(t, a.reconcile(context.Background(), []string{"a"}))
	candidates := d.worktreeSessionCandidates()
	before := worktreeEndedSessions(frozen.Project, frozen.Project, candidates, a.now())
	if !before["a"] || !before["b"] || before["c"] {
		t.Fatal(before)
	}
	// Callbacks may use the locator, which must not be locked by purge.
	a.idx.opts.OnChange = func(id string) { a.Resolve(id) }
	d.purgeWorktreeSessions(frozen.Project, frozen.Project, before, a.now())
	for _, id := range []string{"a", "b"} {
		if archiveExists(SessionDir(a.dir, id)) || archiveExists(ArchivedSessionDir(a.dir, "20261211", id)) {
			t.Fatal("purge left copy", id)
		}
	}
	rows, err = a.meta.CatalogGet(context.Background(), []string{"a", "b", "c"})
	shadowOK(t, err)
	if len(rows) != 1 || rows["c"].ReplyID != "c" {
		t.Fatal(rows)
	}
	shadow, err := a.meta.ShadowRows(context.Background())
	shadowOK(t, err)
	for _, r := range shadow {
		if r.ReplyID == "a" || r.ReplyID == "b" {
			t.Fatal("purge left shadow", r)
		}
	}
	assertArchiveBytes(t, ArchivedSessionDir(a.dir, "20261211", "c"), "c")
}

func TestArchivedPromoteResponseFailuresAndMissing(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "failure", true: "missing"}[missing], func(t *testing.T) {
			a, _ := coldReadFixture(t)
			d := a.daemon
			d.archive = a
			d.endpoint.Token = "test"
			if missing {
				shadowOK(t, os.RemoveAll(ArchivedSessionDir(a.dir, "20261211", "a")))
			} else {
				a.rename = func(string, string) error { return errors.New("injected IO failure") }
			}
			req := httptest.NewRequest(http.MethodPost, "http://localhost"+MetaSessionPromotePath, strings.NewReader(`{"reply_id":"a"}`))
			req.RemoteAddr = "127.0.0.1:1234"
			req.Header.Set("Authorization", "Bearer test")
			w := httptest.NewRecorder()
			d.Handler().ServeHTTP(w, req)
			want := 500
			if missing {
				want = 200
			}
			if w.Code != want {
				t.Fatal(w.Code, w.Body.String())
			}
			if missing && !strings.Contains(w.Body.String(), "missing") {
				t.Fatal(w.Body.String())
			}
			if _, err := os.Stat(filepath.Join(SessionDir(a.dir, "a"), registrationFileName)); !os.IsNotExist(err) {
				t.Fatal("failure created registration", err)
			}
		})
	}
}

// The stdio helper's unavailable fallback writes hot; new-daemon reconcile
// retains both branches rather than merging or deleting either transcript.
func TestArchivedOldDaemonFallbackConflict(t *testing.T) {
	a, _ := coldReadFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			writeJSON(w, 200, HealthInfo{Service: healthService, PID: os.Getpid()})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	ep := Endpoint{PID: os.Getpid(), Token: "old"}
	_, err := fmt.Sscanf(server.URL, "http://127.0.0.1:%d", &ep.Port)
	shadowOK(t, err)
	err = RequestSessionPromote(context.Background(), server.Client(), a.dir, "a", func() (Endpoint, bool) { return ep, true })
	if !errors.Is(err, ErrDaemonUnavailable) {
		t.Fatal(err)
	}
	register(t, a.dir, "a", t.TempDir(), time.Now())
	shadowOK(t, os.WriteFile(filepath.Join(SessionDir(a.dir, "a"), "bytes"), []byte("new hot"), 0600))
	shadowOK(t, a.reconcile(context.Background(), []string{"a"}))
	rows, err := a.meta.CatalogGet(context.Background(), []string{"a"})
	shadowOK(t, err)
	if rows["a"].Location != wsmeta.ArchiveConflict {
		t.Fatal(rows)
	}
	assertArchiveBytes(t, ArchivedSessionDir(a.dir, "20261211", "a"), "a")
	raw, err := os.ReadFile(filepath.Join(SessionDir(a.dir, "a"), "bytes"))
	shadowOK(t, err)
	if string(raw) != "new hot" {
		t.Fatal(string(raw))
	}
}
