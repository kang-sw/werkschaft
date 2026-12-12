package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

type archiveRuntimeFake struct {
	mu                sync.Mutex
	detached, adopted []string
}

func (r *archiveRuntimeFake) ArchiveFacts(ids []string) map[string]ArchiveRuntimeFacts {
	return map[string]ArchiveRuntimeFacts{}
}
func (r *archiveRuntimeFake) ArchiveDetach(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.detached = append(r.detached, id)
	return nil
}
func (r *archiveRuntimeFake) AdoptArchived(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adopted = append(r.adopted, id)
	return nil
}
func archiveFixture(t *testing.T) (*sessionArchive, archiveGroup) {
	t.Helper()
	dir := t.TempDir()
	meta, snap := openTestMetaStore(t, dir)
	layout := openRailLayoutStoreFromMeta(dir, meta, snap)
	layout.setArchivedProvider(catalogArchivedProvider(meta))
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: meta})
	t.Cleanup(idx.Close)
	a := newSessionArchive(&Daemon{dir: dir, meta: meta, index: idx, layout: layout, log: io.Discard, archiveRuntime: &archiveRuntimeFake{}})
	a.now = func() time.Time { return time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC) }
	project := t.TempDir()
	g := archiveGroup{ID: "group"}
	doc := emptyLayout()
	doc.Workspaces[project] = &railLayoutWS{Order: []string{"a", "b", "c"}, Stars: []string{"b"}}
	doc.WorkspaceOrder = []string{project}
	replaceLayoutForTest(t, layout, doc)
	for _, id := range []string{"a", "b", "c"} {
		reg := register(t, dir, id, project, a.now().Add(-time.Hour))
		shadowOK(t, os.WriteFile(filepath.Join(SessionDir(dir, id), "bytes"), []byte(id+" retained"), 0600))
		row := wsmeta.CatalogRow{ReplyID: id, Location: wsmeta.ArchiveHot, BucketDate: "20261211", ArchiveActivity: a.now().Add(-time.Hour).UnixMilli(), DateSource: "activity"}
		shadowOK(t, meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{row}, nil))
		g.Members = append(g.Members, archiveMember{ID: id, Bucket: row.BucketDate, Row: row, Stamp: reg.LastSeen()})
	}
	idx.Refresh()
	return a, g
}
func assertArchiveBytes(t *testing.T, path, id string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(path, "bytes"))
	if err != nil || string(raw) != id+" retained" {
		t.Fatalf("bytes at %s: %q %v", path, raw, err)
	}
}
func TestArchiveGroupAndPromote(t *testing.T) {
	for _, n := range []int{1, 3} {
		t.Run(string(rune('0'+n)), func(t *testing.T) {
			a, g := archiveFixture(t)
			g.Members = g.Members[:n]
			changes := 0
			a.idx.opts.OnChange = func(id string) {
				if !a.evicting(id) {
					t.Error("eviction marker absent")
				}
				changes++
			}
			shadowOK(t, a.archiveGroup(context.Background(), g))
			if changes != n {
				t.Fatalf("changes %d", changes)
			}
			snap, err := a.meta.Load(context.Background())
			shadowOK(t, err)
			for _, m := range g.Members {
				assertArchiveBytes(t, ArchivedSessionDir(a.dir, m.Bucket, m.ID), m.ID)
				if _, ok := a.idx.PeekSession(m.ID); ok {
					t.Fatal("still indexed")
				}
				if _, ok := snap.SessionIndex[m.ID]; ok {
					t.Fatal("still persisted")
				}
				path, loc, ok := a.Resolve(m.ID)
				if !ok || loc != wsmeta.ArchiveArchived {
					t.Fatalf("resolve %s %s %v", path, loc, ok)
				}
			}
			rows, err := a.meta.CatalogGet(context.Background(), []string{"a"})
			shadowOK(t, err)
			if rows["a"].ArchiveSeq == 0 {
				t.Fatal("no sequence")
			}
			a.idx.opts.OnChange = nil
			promoted, err := a.Promote(context.Background(), "a")
			shadowOK(t, err)
			if !promoted {
				t.Fatal("not promoted")
			}
			assertArchiveBytes(t, SessionDir(a.dir, "a"), "a")
			shadows, err := a.meta.ShadowRows(context.Background())
			shadowOK(t, err)
			for _, s := range shadows {
				if s.ReplyID == "a" {
					t.Fatal("shadow remains")
				}
			}
			if len(a.layout.doc.Workspaces) == 0 {
				t.Fatal("layout lost")
			}
		})
	}
}
func TestArchiveRecoveryCrashBoundaries(t *testing.T) {
	for _, op := range []string{"archive", "promote"} {
		for _, moved := range []int{0, 1, 3} {
			t.Run(op+string(rune('0'+moved)), func(t *testing.T) {
				a, g := archiveFixture(t)
				ctx := context.Background()
				if op == "promote" {
					shadowOK(t, a.archiveGroup(ctx, g))
				}
				var intents []wsmeta.ArchiveIntent
				for _, m := range g.Members {
					in := wsmeta.ArchiveIntent{ReplyID: m.ID, GroupID: g.ID, Op: op, Src: "sessions/" + m.ID, Dst: "sessions-archive/" + m.Bucket + "/" + m.ID, BucketDate: m.Bucket}
					intents = append(intents, in)
				}
				if op == "archive" {
					shadowOK(t, a.meta.ArchiveBegin(ctx, intents, a.layout.shadowRowsFor([]string{"a", "b", "c"})))
				} else {
					for _, in := range intents {
						shadowOK(t, a.meta.PromoteBegin(ctx, in))
					}
				}
				for _, m := range g.Members[:moved] {
					hot, cold := SessionDir(a.dir, m.ID), ArchivedSessionDir(a.dir, m.Bucket, m.ID)
					shadowOK(t, os.MkdirAll(filepath.Dir(cold), 0755))
					src, dst := hot, cold
					if op == "promote" {
						src, dst = cold, hot
					}
					shadowOK(t, os.Rename(src, dst))
				}
				// A new owner uses only durable evidence, as a restarted daemon would.
				restarted := newSessionArchive(a.daemon)
				restarted.now = a.now
				shadowOK(t, restarted.start(ctx))
				for _, m := range g.Members {
					assertArchiveBytes(t, SessionDir(a.dir, m.ID), m.ID)
				}
				pending, err := a.meta.IntentsPending(ctx)
				shadowOK(t, err)
				if len(pending) != 0 {
					t.Fatal(pending)
				}
				shadows, err := a.meta.ShadowRows(ctx)
				shadowOK(t, err)
				if len(shadows) != 0 {
					t.Fatal(shadows)
				}
			})
		}
	}
}
func TestArchiveConflictAndMissing(t *testing.T) {
	a, g := archiveFixture(t)
	ctx := context.Background()
	shadowOK(t, a.archiveGroup(ctx, g))
	shadowOK(t, os.MkdirAll(SessionDir(a.dir, "a"), 0755))
	path, loc, ok := a.Resolve("a")
	if !ok || loc != wsmeta.ArchiveConflict || path != SessionDir(a.dir, "a") {
		t.Fatalf("%s %s %v", path, loc, ok)
	}
	copy, ok := a.ResolveCopy("a")
	if !ok {
		t.Fatal("no conflict copy")
	}
	assertArchiveBytes(t, copy, "a")
	shadowOK(t, os.Rename(ArchivedSessionDir(a.dir, "20261211", "b"), filepath.Join(t.TempDir(), "kept")))
	if _, _, ok := a.Resolve("b"); ok {
		t.Fatal("missing resolved")
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"b"})
	shadowOK(t, err)
	if rows["b"].Location != wsmeta.ArchiveMissing {
		t.Fatal(rows)
	}
}
func TestArchiveFreshResumeAbort(t *testing.T) {
	a, g := archiveFixture(t)
	reg, err := ReadRegistration(a.dir, "b")
	shadowOK(t, err)
	reg.HeartbeatAt = stampFor(a.now())
	shadowOK(t, WriteRegistration(a.dir, reg))
	if err := a.archiveGroup(context.Background(), g); !errors.Is(err, ErrArchiveBusy) {
		t.Fatal(err)
	}
	for _, m := range g.Members {
		assertArchiveBytes(t, SessionDir(a.dir, m.ID), m.ID)
	}
	intents, err := a.meta.IntentsPending(context.Background())
	shadowOK(t, err)
	if len(intents) != 0 {
		t.Fatal(intents)
	}
}
func TestArchiveRenameRetries(t *testing.T) {
	ctx := context.Background()
	n := 0
	shadowOK(t, renameRetry(ctx, func(string, string) error {
		n++
		if n < 3 {
			return archiveRenameDenied()
		}
		return nil
	}, "a", "b"))
	if n != 3 {
		t.Fatal(n)
	}
	a, g := archiveFixture(t)
	n = 0
	a.rename = func(string, string) error { n++; return archiveRenameDenied() }
	if err := a.archiveGroup(ctx, g); !isRetryableRename(err) {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatal(n)
	}
	for _, m := range g.Members {
		assertArchiveBytes(t, SessionDir(a.dir, m.ID), m.ID)
	}
	intents, err := a.meta.IntentsPending(ctx)
	shadowOK(t, err)
	if len(intents) != 0 {
		t.Fatal(intents)
	}
	canceled, cancel := context.WithCancel(ctx)
	n = 0
	err = renameRetry(canceled, func(string, string) error { n++; cancel(); return archiveRenameDenied() }, "a", "b")
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
}
func TestArchiveReconcileExpiredOrMissing(t *testing.T) {
	a, _ := archiveFixture(t)
	ctx := context.Background()
	shadowOK(t, a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{
		{ReplyID: "expired", Location: wsmeta.ArchiveHot, ExpiryClass: "ended_cli", ExpiryBasisAt: a.now().Add(-2 * RegistryRetention).UnixMilli()},
		{ReplyID: "missing", Location: wsmeta.ArchiveHot},
	}, nil))
	shadowOK(t, a.reconcile(ctx, []string{"a", "b", "c"}))
	rows, err := a.meta.CatalogGet(ctx, []string{"expired", "missing"})
	shadowOK(t, err)
	if _, ok := rows["expired"]; ok {
		t.Fatal("expired retained")
	}
	if rows["missing"].Location != wsmeta.ArchiveMissing {
		t.Fatal(rows)
	}
}
func TestMetaSessionPromoteRoute(t *testing.T) {
	a, g := archiveFixture(t)
	ctx := context.Background()
	shadowOK(t, a.archiveGroup(ctx, g))
	d := a.daemon
	d.archive = a
	d.endpoint.Token = "test-token"
	req := httptest.NewRequest(http.MethodPost, "http://localhost"+MetaSessionPromotePath, strings.NewReader(`{"reply_id":"a"}`))
	req.RemoteAddr = "127.0.0.1:45678"
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	d.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "promoted") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	assertArchiveBytes(t, SessionDir(a.dir, "a"), "a")
	req = httptest.NewRequest(http.MethodPost, "http://localhost"+MetaSessionPromotePath, strings.NewReader(`{"reply_id":"../bad"}`))
	req.RemoteAddr = "127.0.0.1:45678"
	req.Header.Set("Authorization", "Bearer test-token")
	w = httptest.NewRecorder()
	d.Handler().ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestMetaSessionPromoteOldDaemon(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			writeJSON(w, http.StatusOK, HealthInfo{Service: healthService, PID: os.Getpid()})
			return
		}
		http.NotFound(w, r)
	}))
	defer s.Close()
	ep := Endpoint{PID: os.Getpid(), Token: "old"}
	// endpointURL is loopback-only; reuse the fixture server's assigned port.
	_, err := fmt.Sscanf(s.URL, "http://127.0.0.1:%d", &ep.Port)
	shadowOK(t, err)
	err = RequestSessionPromote(context.Background(), s.Client(), t.TempDir(), "a", func() (Endpoint, bool) { return ep, true })
	if !errors.Is(err, ErrDaemonUnavailable) {
		t.Fatal(err)
	}
}
func TestArchiveFileOnlyDisabled(t *testing.T) {
	dir := t.TempDir()
	d := &Daemon{dir: dir}
	d.archive = newSessionArchive(d)
	if d.archive != nil {
		t.Fatal("file-only archive enabled")
	}
	reg := register(t, dir, "a", t.TempDir(), time.Now())
	path, loc, ok := d.ResolveSessionDir(reg.ReplyID)
	if !ok || loc != wsmeta.ArchiveHot || path != SessionDir(dir, "a") {
		t.Fatalf("%s %s %v", path, loc, ok)
	}
	promoted, err := d.PromoteSession(context.Background(), "a")
	shadowOK(t, err)
	if promoted {
		t.Fatal("promoted")
	}
	if archiveExists(filepath.Join(dir, sessionsArchiveDirName)) {
		t.Fatal("created archive")
	}
}
func TestArchiveConcurrentLaneOperations(t *testing.T) {
	a, g := archiveFixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce sync.Once
	base := a.recheck
	a.recheck = func(ctx context.Context, g archiveGroup, facts map[string]ArchiveRuntimeFacts) error {
		enteredOnce.Do(func() { close(entered) })
		<-release
		return base(ctx, g, facts)
	}
	archived := make(chan error, 1)
	go func() { archived <- a.archiveGroup(ctx, g) }()
	<-entered
	// All operations are launched against a known in-flight move. The group
	// releases its lanes only after commit, so rereads cannot re-add cold rows.
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b", "c"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			a.idx.reread(id)
			_, err := a.Promote(ctx, id)
			if err != nil {
				t.Error(err)
			}
			a.idx.scheduleRegistrationRead(id)
		}(id)
	}
	close(release)
	shadowOK(t, <-archived)
	wg.Wait()
	a.idx.Settle()
	for _, m := range g.Members {
		assertArchiveBytes(t, SessionDir(a.dir, m.ID), m.ID)
	}
	// Purge shares these same lanes; it may run while a reread is queued.
	wg.Add(1)
	go func() { defer wg.Done(); a.idx.reread("a") }()
	shadowOK(t, a.idx.purge("a"))
	wg.Wait()
	a.idx.Settle()
	if _, ok := a.idx.PeekSession("a"); ok {
		t.Fatal("purged row re-added")
	}
}

func archiveRenameDenied() error {
	if runtime.GOOS == "windows" {
		return syscall.Errno(32)
	}
	return syscall.EACCES
}
func TestArchiveRecoveryRestoresPrunedPendingLayout(t *testing.T) {
	a, g := archiveFixture(t)
	ctx := context.Background()
	m := g.Members[0]
	shadowOK(t, a.meta.ArchiveBegin(ctx, []wsmeta.ArchiveIntent{{ReplyID: m.ID, GroupID: g.ID, Op: "archive", Src: "sessions/a", Dst: "sessions-archive/20261211/a", BucketDate: m.Bucket}}, a.layout.shadowRowsFor([]string{m.ID})))
	shadowOK(t, os.MkdirAll(filepath.Dir(ArchivedSessionDir(a.dir, m.Bucket, m.ID)), 0755))
	shadowOK(t, os.Rename(SessionDir(a.dir, m.ID), ArchivedSessionDir(a.dir, m.Bucket, m.ID)))
	// Model an old binary pruning the entire missing workspace scope.
	replaceLayoutForTest(t, a.layout, emptyLayout())
	shadowOK(t, restoreArchiveLayout(ctx, a.layout, a.meta))
	shadowOK(t, a.start(ctx))
	found := false
	for _, w := range a.layout.doc.Workspaces {
		for _, id := range w.Order {
			found = found || id == m.ID
		}
	}
	if !found {
		t.Fatal("pending archive shadow was lost before recovery")
	}
}
