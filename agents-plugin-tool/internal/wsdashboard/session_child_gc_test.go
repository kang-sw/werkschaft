package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func childPageFixture(t *testing.T) *sessionGCFixture {
	t.Helper()
	f := newSessionGCFixture(t)
	f.d.archive = newSessionArchive(f.d)
	f.d.archive.rt = f.runtime
	f.d.archive.now = func() time.Time { return f.now }
	f.d.archive.reconciled.Store(true)
	return f
}

func TestSessionGCChildPageMixed(t *testing.T) {
	f := childPageFixture(t)
	ctx := context.Background()
	var rows []wsmeta.CatalogRow
	for i := 0; i < 130; i++ {
		row := f.row
		row.ReplyID = fmt.Sprintf("gcchild%04d", i)
		row.ExpiryClass = "closed_subagent"
		rows = append(rows, row)
	}
	shadowOK(t, f.d.meta.CatalogPutBatch(ctx, rows, nil))
	calls := 0
	f.d.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
		calls++
		if len(ids) > 64 {
			t.Fatal("unbounded membership batch")
		}
		out := make(map[string]bool)
		for _, id := range ids {
			if id != rows[1].ReplyID {
				out[id] = true
			}
		}
		return out
	}
	for page, want := range []int{63, 64, 2} {
		n, err := f.d.pruneClosedChildren(ctx, f.now)
		shadowOK(t, err)
		if n != want || calls != page+1 {
			t.Fatalf("page=%d removed=%d calls=%d", page, n, calls)
		}
		if page < 2 && f.d.childGC.after == 0 {
			t.Fatal("cursor wrapped early")
		}
		if !f.d.childGC.retryAt.IsZero() {
			t.Fatal("progress cycle backed off")
		}
	}
	if f.d.childGC.after != 0 {
		t.Fatal("cursor did not wrap")
	}
	n, err := f.d.pruneClosedChildren(ctx, f.now)
	shadowOK(t, err)
	if n != 0 || !f.d.childGC.retryAt.Equal(f.now.Add(12*time.Hour)) {
		t.Fatal("missing full-cycle backoff")
	}
	before := calls
	_, err = f.d.pruneClosedChildren(ctx, f.now.Add(time.Hour))
	shadowOK(t, err)
	if calls != before {
		t.Fatal("backoff performed work")
	}
	got, err := f.d.meta.CatalogGet(ctx, []string{rows[1].ReplyID})
	shadowOK(t, err)
	if len(got) != 1 {
		t.Fatal("present key lost its proof")
	}
}

func TestSessionGCChildPageGuards(t *testing.T) {
	for _, mode := range []string{"present-key", "directory", "pending", "read-error", "recent", "recent-runtime", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := childPageFixture(t)
			f.row.ExpiryClass = "closed_subagent"
			f.putRow(t)
			id := f.row.ReplyID
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{id: true} }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "present-key":
				f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			case "directory":
				shadowOK(t, os.MkdirAll(SessionDir(f.d.dir, id), 0700))
			case "pending":
				f.d.index.sessions[id] = &indexEntry{pendingHydration: true}
			case "read-error":
				f.d.index.readErrors[id] = true
			case "recent":
				f.d.archive.admissions.Store(id, f.now)
			case "recent-runtime":
				f.runtime[id] = ArchiveRuntimeFacts{LastActiveAt: f.now}
			case "cancelled":
				cancel()
			}
			n, err := f.d.pruneClosedChildren(ctx, f.now)
			if mode == "cancelled" {
				if err != context.Canceled {
					t.Fatalf("error=%v", err)
				}
			} else {
				shadowOK(t, err)
			}
			if n != 0 {
				t.Fatal("guard allowed removal")
			}
			rows, err := f.d.meta.CatalogGet(context.Background(), []string{id})
			shadowOK(t, err)
			if len(rows) != 1 {
				t.Fatal("guard lost proof")
			}
		})
	}
}

func TestSessionGCChildPageClosedWorker(t *testing.T) {
	f, host, reg := closedGCChild(t)
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
	f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
	n, err := f.d.pruneClosedChildren(context.Background(), f.now)
	shadowOK(t, err)
	if n != 1 {
		t.Fatalf("removed=%d", n)
	}
	if _, err := os.Stat(SessionDir(f.d.dir, reg.ReplyID)); !os.IsNotExist(err) {
		t.Fatalf("directory error=%v", err)
	}
	if _, ok := host.AgentRecord(reg.ReplyID); ok {
		t.Fatal("runner record survived")
	}
	snap, err := f.d.meta.Load(context.Background())
	shadowOK(t, err)
	if _, ok := snap.Records[reg.ReplyID]; ok {
		t.Fatal("metadata record survived")
	}
	rows, err := f.d.meta.CatalogGet(context.Background(), []string{reg.ReplyID})
	shadowOK(t, err)
	if row, ok := rows[reg.ReplyID]; !ok || row.ExpiryClass != "closed_subagent" || row.ExpiryBasisAt < f.old.UnixMilli() {
		t.Fatal("closure proof lost")
	}
}

func TestSessionGCChildPageUnready(t *testing.T) {
	for _, mode := range []string{"absence", "support"} {
		t.Run(mode, func(t *testing.T) {
			f := childPageFixture(t)
			f.row.ExpiryClass = "closed_subagent"
			f.putRow(t)
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return nil }
			if mode == "support" {
				f.d.support = sessionGCUnreadySupport{}
			}
			n, err := f.d.pruneClosedChildren(context.Background(), f.now)
			shadowOK(t, err)
			if n != 0 || f.d.childGC.after != 0 || !f.d.childGC.retryAt.IsZero() {
				t.Fatal("unready page advanced or backed off")
			}
			f.d.support = sessionGCSupport{}
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{f.row.ReplyID: true} }
			n, err = f.d.pruneClosedChildren(context.Background(), f.now)
			shadowOK(t, err)
			if n != 1 {
				t.Fatalf("ready page did not retry: %d", n)
			}
		})
	}
}

type childGCRefuseForget struct{ *fakeAgentForgetChecker }

type childGCPlannerOnly struct{ *fakeAgentForgetChecker }

type childGCNoPlanning struct{ *fakeAgentForgetChecker }

func (childGCNoPlanning) PrepareChildGC(context.Context, string) ChildGCCommit {
	panic("durable child must veto GC before planning")
}

func (childGCPlannerOnly) ForgetClosed(string) bool {
	panic("child GC must finish its plan instead of the legacy forgetter")
}

func (childGCPlannerOnly) CanForgetClosed(string) bool {
	panic("child GC must use its planner instead of the legacy checker")
}

func (childGCRefuseForget) PrepareChildGC(context.Context, string) ChildGCCommit {
	return func(func() bool) func() { return nil }
}

// PrepareChildGC models atomic detach and runner eviction before slow cleanup.
func (f *fakeAgentForgetChecker) PrepareChildGC(ctx context.Context, id string) ChildGCCommit {
	if ctx.Err() != nil || !f.CanForgetClosed(id) {
		return nil
	}
	return func(detach func() bool) func() {
		f.mu.Lock()
		if ctx.Err() != nil || !f.forgetOK.Load() || !detach() {
			f.mu.Unlock()
			return nil
		}
		f.forgetClosedLocked(id)
		delete(f.records, id)
		meta := f.meta
		f.mu.Unlock()
		return func() {
			if meta != nil {
				_ = meta.DeleteSession(ctx, id)
			}
		}
	}
}

func TestSessionGCChildPageRemovalVetoes(t *testing.T) {
	for _, mode := range []string{"checker", "rename", "commit", "missing-planner"} {
		t.Run(mode, func(t *testing.T) {
			f, host, reg := closedGCChild(t)
			f.d.agents = childGCPlannerOnly{host}
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
			rename := f.d.archive.rename
			// Keep the reaper from masking a missing empty-wrapper cleanup.
			f.d.childGC.remove = func(string) error { return errors.New("reaping blocked") }
			switch mode {
			case "checker":
				host.forgetOK.Store(false)
			case "rename":
				f.d.archive.rename = func(string, string) error { return errors.New("rename refused") }
			case "commit":
				f.d.agents = childGCRefuseForget{host}
			case "missing-planner":
				f.d.agents = host.fakeAgentMetaHost
			}
			n, err := f.d.pruneClosedChildren(context.Background(), f.now)
			shadowOK(t, err)
			want := 0
			if n != want {
				t.Fatalf("removed=%d want=%d", n, want)
			}
			if _, ok := host.AgentRecord(reg.ReplyID); !ok {
				t.Fatal("veto lost runner record")
			}
			snap, err := f.d.meta.Load(context.Background())
			shadowOK(t, err)
			if _, ok := snap.Records[reg.ReplyID]; !ok {
				t.Fatal("veto lost metadata")
			}
			if _, err := os.Stat(SessionDir(f.d.dir, reg.ReplyID)); err != nil {
				t.Fatalf("veto lost directory: %v", err)
			}
			rows, err := f.d.meta.CatalogGet(context.Background(), []string{reg.ReplyID})
			shadowOK(t, err)
			if row, ok := rows[reg.ReplyID]; !ok || row.ExpiryClass != "closed_subagent" {
				t.Fatal("veto lost catalog proof")
			}
			wrappers, err := os.ReadDir(filepath.Join(f.d.dir, ".session-reap"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(wrappers) != 0 {
				t.Fatal("veto left an empty detach wrapper")
			}
			host.forgetOK.Store(true)
			f.d.archive.rename = rename
			f.d.agents = childGCPlannerOnly{host}
			f.d.childGC.retryAt = time.Time{}
			n, err = f.d.pruneClosedChildren(context.Background(), f.now)
			shadowOK(t, err)
			if n != 1 {
				t.Fatalf("retry removed=%d", n)
			}
			if _, err := os.Stat(SessionDir(f.d.dir, reg.ReplyID)); !os.IsNotExist(err) {
				t.Fatalf("retry directory: %v", err)
			}
			if _, ok := host.AgentRecord(reg.ReplyID); ok {
				t.Fatal("retry retained runner")
			}
		})
	}
}

func TestSessionGCChildPageWorkerVetoes(t *testing.T) {
	for _, mode := range []string{"probe-unknown", "probe-stale", "raw-change", "durable", "identity", "removed-project", "existing-project", "empty-project"} {
		t.Run(mode, func(t *testing.T) {
			f, host, reg := closedGCChild(t)
			id := reg.ReplyID
			ctx := context.Background()
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			f.d.childGC.probe = func(string) func() bool {
				if !f.d.archive.mu.TryLock() {
					t.Fatal("inspection holds archive lock")
				}
				f.d.archive.mu.Unlock()
				if mode == "raw-change" {
					raw, err := json.Marshal(host.records[id])
					shadowOK(t, err)
					var record map[string]any
					shadowOK(t, json.Unmarshal(raw, &record))
					record["last_active_at"] = "malformed"
					raw, err = json.Marshal(record)
					shadowOK(t, err)
					shadowOK(t, f.d.meta.PutRecord(ctx, id, "", raw))
				}
				if mode == "probe-unknown" {
					return nil
				}
				return func() bool { return mode != "probe-stale" }
			}
			switch mode {
			case "durable":
				f.d.agents = childGCNoPlanning{host}
				shadowOK(t, f.d.meta.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: "codex", JSON: json.RawMessage(`{}`)}))
			case "identity":
				r := f.runtime[id]
				r.Parent = "different-parent"
				f.runtime[id] = r
			case "empty-project":
				reg.Project = ""
				shadowOK(t, WriteRegistration(f.d.dir, reg))
				delete(f.d.index.sessions, id)
			case "removed-project", "existing-project":
				reg.Project = filepath.Join(t.TempDir(), "removed")
				if mode == "existing-project" {
					shadowOK(t, os.MkdirAll(reg.Project, 0700))
				}
				shadowOK(t, WriteRegistration(f.d.dir, reg))
				delete(f.d.index.sessions, id)
			}
			n, err := f.d.pruneClosedChildren(ctx, f.now)
			shadowOK(t, err)
			want := 0
			if mode == "removed-project" {
				want = 1
			}
			if n != want {
				t.Fatalf("removed=%d want=%d", n, want)
			}
			if want == 0 {
				if _, err := os.Stat(SessionDir(f.d.dir, id)); err != nil {
					t.Fatalf("protected directory lost: %v", err)
				}
			}
		})
	}
}

func TestSessionGCChildPageNonmatches(t *testing.T) {
	f := childPageFixture(t)
	ctx := context.Background()
	var rows []wsmeta.CatalogRow
	for i := 0; i < 65; i++ {
		row := f.row
		row.ReplyID = fmt.Sprintf("nonchild%04d", i)
		rows = append(rows, row)
	}
	shadowOK(t, f.d.meta.CatalogPutBatch(ctx, rows, nil))
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { t.Fatal("nonmatches queried keys"); return nil }
	for page := 0; page < 2; page++ {
		n, err := f.d.pruneClosedChildren(ctx, f.now)
		shadowOK(t, err)
		if n != 0 {
			t.Fatal("removed nonmatch")
		}
		if page == 0 && (f.d.childGC.after == 0 || !f.d.childGC.retryAt.IsZero()) {
			t.Fatal("incomplete cycle backed off")
		}
	}
	if f.d.childGC.after != 0 || !f.d.childGC.retryAt.Equal(f.now.Add(12*time.Hour)) {
		t.Fatal("nonmatch cycle did not back off")
	}
}

func TestSessionGCChildPageRegistrationClock(t *testing.T) {
	for _, source := range []string{"fresh", "indexed", "removed-project"} {
		for _, clock := range []string{"recent", "malformed", "eligible"} {
			t.Run(source+"/"+clock, func(t *testing.T) {
				f, _, reg := closedGCChild(t)
				id := reg.ReplyID
				f.d.index.opts.ClosedAt = func(string) string { return f.old.Format(time.RFC3339Nano) }
				f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
				f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
				latest := f.old.Add(24 * time.Hour)
				stamp := latest.Format(time.RFC3339Nano)
				switch clock {
				case "recent":
					stamp = f.now.Format(time.RFC3339Nano)
				case "malformed":
					stamp = "malformed"
				}
				if source == "indexed" {
					indexedReg := reg
					indexedReg.Project = t.TempDir()
					indexedReg.EndedAt = stamp
					if _, ok := f.d.index.applyReadMemory(id, &indexedReg, true, AllLiveStores, nil, 0); !ok {
						t.Fatal("indexed registration not applied")
					}
					entry := f.d.index.sessions[id]
					if entry.raw.EndedAt != stamp || entry.session.EndedAt != f.old.Format(time.RFC3339Nano) {
						t.Fatal("index did not preserve raw and projected clocks")
					}
				} else {
					reg.EndedAt = stamp
					if source == "removed-project" {
						reg.Project = filepath.Join(t.TempDir(), "removed")
						delete(f.d.index.sessions, id)
					}
					shadowOK(t, WriteRegistration(f.d.dir, reg))
				}
				projected := f.d.index.effective(Registration{ReplyID: id, EndedAt: stamp}, f.now)
				if projected.EndedAt != f.old.Format(time.RFC3339Nano) {
					t.Fatal("runner closure override not exercised")
				}
				n, err := f.d.pruneClosedChildren(context.Background(), f.now)
				shadowOK(t, err)
				if clock != "eligible" {
					if n != 0 {
						t.Fatal("raw registration clock lost its veto")
					}
					if _, err := os.Stat(SessionDir(f.d.dir, id)); err != nil {
						t.Fatalf("protected directory lost: %v", err)
					}
					return
				}
				if n != 1 {
					t.Fatalf("removed=%d", n)
				}
				rows, err := f.d.meta.CatalogGet(context.Background(), []string{id})
				shadowOK(t, err)
				if rows[id].ExpiryBasisAt != latest.UnixMilli() {
					t.Fatalf("basis=%d want raw maximum %d", rows[id].ExpiryBasisAt, latest.UnixMilli())
				}
			})
		}
	}
}

func TestSessionGCChildPageFinalProbe(t *testing.T) {
	for _, mode := range []string{"stale", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f, host, reg := closedGCChild(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				shadowOK(t, f.d.meta.Close())
				committed := false
				meta, err := wsmeta.Open(f.d.dir, wsmeta.Options{Observe: func(stage string) {
					if stage == "before-commit" {
						committed = true
						cancel()
					}
				}})
				shadowOK(t, err)
				t.Cleanup(func() { shadowOK(t, meta.Close()) })
				f.d.meta, f.d.archive.meta, host.meta = meta, meta, meta
				defer func() {
					if !committed {
						t.Error("confirmation never reached commit")
					}
				}()
			}
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			checks := 0
			f.d.childGC.probe = func(string) func() bool {
				return func() bool {
					checks++
					if checks == 1 {
						return true
					}
					return false
				}
			}
			n, err := f.d.pruneClosedChildren(ctx, f.now)
			if mode == "cancelled" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error=%v", err)
				}
			} else {
				shadowOK(t, err)
				if checks != 2 {
					t.Fatalf("freshness checks=%d", checks)
				}
			}
			if n != 0 {
				t.Fatal("final veto allowed removal")
			}
			if _, err := os.Stat(SessionDir(f.d.dir, reg.ReplyID)); err != nil {
				t.Fatalf("protected directory lost: %v", err)
			}
		})
	}
}

// The probe barrier is before archive locking. A real hot promotion must finish
// while inspection is paused, and a changed inbox must invalidate its proof.
func TestSessionGCChildPageConcurrentPromotion(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprint(stale), func(t *testing.T) {
			f, _, reg := closedGCChild(t)
			ctx, cancel := context.WithCancel(context.Background())
			entered, release, done, promoted := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			inbox := wsinbox.Dir(SessionDir(f.d.dir, reg.ReplyID))
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			f.d.childGC.probe = func(id string) func() bool {
				if id != reg.ReplyID {
					return nil
				}
				proof := wsinbox.ProbeHeldEmpty(wsinbox.Dir(SessionDir(f.d.dir, id)))
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
				return proof
			}
			hot := f.row
			hot.ReplyID = "gchotother"
			hot.ExpiryClass = ""
			shadowOK(t, f.d.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{hot}, nil))
			var n int
			var gcErr, promoteErr error
			var didPromote bool
			// Register release/cancel/join before the first fallible wait.
			t.Cleanup(func() {
				unblock()
				cancel()
				wstestutil.WaitSignal(t, "child GC joined", done)
				wstestutil.WaitSignal(t, "promotion joined", promoted)
			})
			go func() { defer close(done); n, gcErr = f.d.pruneClosedChildren(ctx, f.now) }()
			go func() {
				defer close(promoted)
				select {
				case <-entered:
				case <-ctx.Done():
					return
				}
				didPromote, promoteErr = f.d.archive.Promote(ctx, hot.ReplyID)
			}()
			wstestutil.WaitSignal(t, "inspection entered", entered)
			wstestutil.WaitSignal(t, "unrelated hot promotion during inspection", promoted)
			shadowOK(t, promoteErr)
			if didPromote {
				t.Fatal("already hot ID unexpectedly moved")
			}
			if _, ok := f.d.archive.admissions.Load(hot.ReplyID); !ok {
				t.Fatal("promotion did not admit hot ID")
			}
			if stale {
				shadowOK(t, os.MkdirAll(inbox, 0700))
				shadowOK(t, os.WriteFile(filepath.Join(inbox, "20261215T000000.000000000Z-12345678.json"), []byte("{}"), 0600))
			}
			unblock()
			wstestutil.WaitSignal(t, "inspection finished", done)
			shadowOK(t, gcErr)
			want := 1
			if stale {
				want = 0
			}
			if n != want {
				t.Fatalf("removed=%d want=%d", n, want)
			}
			_, err := os.Stat(SessionDir(f.d.dir, reg.ReplyID))
			if stale && err != nil {
				t.Fatalf("stale evidence lost child: %v", err)
			}
			if !stale && !os.IsNotExist(err) {
				t.Fatalf("fresh evidence failed removal: %v", err)
			}
		})
	}
}

func TestSessionGCChildStartupPages(t *testing.T) {
	f := childPageFixture(t)
	ctx := context.Background()
	const count = 417
	rows := make([]wsmeta.CatalogRow, count)
	ids := make([]string, count)
	for i := range rows {
		rows[i] = f.row
		rows[i].ReplyID = fmt.Sprintf("gcstartup%04d", i)
		rows[i].ExpiryClass = "closed_subagent"
		ids[i] = rows[i].ReplyID
	}
	shadowOK(t, f.d.meta.CatalogPutBatch(ctx, rows, nil))
	f.d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error { return nil }
	calls, unknown := 0, true
	f.d.childGC.absent = func(_ context.Context, batch []string) map[string]bool {
		calls++
		if len(batch) == 0 || len(batch) > 64 {
			t.Fatalf("membership batch=%d", len(batch))
		}
		if unknown {
			return nil
		}
		absent := make(map[string]bool)
		for _, id := range batch {
			// Sparse true means proven absence; omitted IDs still have keys.
			if id != ids[1] && id != ids[count-1] {
				absent[id] = true
			}
		}
		return absent
	}
	for boot := 0; boot < 2; boot++ {
		shadowOK(t, f.d.archive.reconcile(ctx, nil))
		if calls != 0 {
			t.Fatal("startup queried key membership")
		}
		got, err := f.d.meta.CatalogGet(ctx, ids)
		shadowOK(t, err)
		if len(got) != count {
			t.Fatalf("startup retained=%d", len(got))
		}
	}
	shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
	if calls != 1 || f.d.childGC.after != 0 {
		t.Fatal("unknown store advanced cursor")
	}
	got, err := f.d.meta.CatalogGet(ctx, ids)
	shadowOK(t, err)
	if len(got) != count {
		t.Fatal("unknown store released proof")
	}
	unknown = false
	for page := 0; page < 7; page++ {
		before := calls
		shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
		if calls != before+1 {
			t.Fatalf("page %d membership calls=%d", page, calls-before)
		}
		got, err = f.d.meta.CatalogGet(ctx, ids)
		shadowOK(t, err)
		want := count - min((page+1)*64, count) + 1
		if page == 6 {
			want = 2
		}
		if len(got) != want {
			t.Fatalf("page %d retained=%d want=%d", page, len(got), want)
		}
	}
	if f.d.childGC.after != 0 {
		t.Fatal("background cursor failed to wrap")
	}
	if _, ok := got[ids[1]]; !ok {
		t.Fatal("present key lost proof")
	}
	if _, ok := got[ids[count-1]]; !ok {
		t.Fatal("suffix present key lost proof")
	}
	before := calls
	shadowOK(t, f.d.archive.reconcile(ctx, nil))
	if calls != before {
		t.Fatal("repeat startup queried key membership")
	}
}

// Early returns must still drain detached work without blocking key GC.
func TestSessionGCChildPageReapEarlyReturn(t *testing.T) {
	for _, mode := range []string{"startup", "backoff", "cancelled", "no-log"} {
		t.Run(mode, func(t *testing.T) {
			f := childPageFixture(t)
			dest, err := prepareChildDetach(f.d.dir)
			shadowOK(t, err)
			shadowOK(t, os.WriteFile(dest, []byte("detached"), 0600))
			var log strings.Builder
			f.d.log = &log
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "startup":
				f.d.archive.reconciled.Store(false)
			case "backoff":
				f.d.childGC.retryAt = f.now.Add(time.Hour)
			case "cancelled":
				cancel()
			case "no-log":
				f.d.log = nil
			}
			calls := 0
			f.d.childGC.remove = func(path string) error {
				calls++
				if !f.d.archive.mu.TryLock() {
					t.Fatal("reaper holds archive lock")
				}
				f.d.archive.mu.Unlock()
				return errors.New("cleanup denied")
			}
			n, err := f.d.pruneClosedChildren(ctx, f.now)
			if mode == "cancelled" {
				if err != context.Canceled {
					t.Fatalf("error=%v", err)
				}
				if calls != 0 {
					t.Fatal("cancelled reap touched files")
				}
			} else {
				shadowOK(t, err)
				if calls != 1 {
					t.Fatalf("reap calls=%d", calls)
				}
			}
			if n != 0 {
				t.Fatalf("removed=%d", n)
			}
			wantLog := mode == "startup" || mode == "backoff"
			if strings.Contains(log.String(), "cleanup denied") != wantLog {
				t.Fatalf("log=%q", log.String())
			}
		})
	}
}

func TestSessionGCChildPageReapFailurePreservesProgress(t *testing.T) {
	f, host, reg := closedGCChild(t)
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
	f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
	calls := 0
	f.d.childGC.remove = func(string) error {
		calls++
		return errors.New("cleanup denied")
	}
	n, err := f.d.pruneClosedChildren(context.Background(), f.now)
	shadowOK(t, err)
	if n != 1 || calls == 0 {
		t.Fatalf("removed=%d reap calls=%d", n, calls)
	}
	if _, ok := host.AgentRecord(reg.ReplyID); ok {
		t.Fatal("reap failure retained runner")
	}
	snap, err := f.d.meta.Load(context.Background())
	shadowOK(t, err)
	if _, ok := snap.Records[reg.ReplyID]; ok {
		t.Fatal("reap failure retained metadata")
	}
}
