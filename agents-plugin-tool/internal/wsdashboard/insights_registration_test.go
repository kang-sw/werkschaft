package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type insightsTestSessionSource struct{}

func (insightsTestSessionSource) ReadSession(Registration) (SessionData, bool, error) {
	return SessionData{}, true, nil
}

type insightsRegistrationFixture struct {
	dir     string
	meta    *wsmeta.Store
	daemon  *Daemon
	host    *insightsHost
	archive *sessionArchive
	logBuf  *bytes.Buffer
	now     time.Time
}

func newInsightsRegistrationFixture(t *testing.T, withIndex bool) *insightsRegistrationFixture {
	t.Helper()
	dir := t.TempDir()
	meta, _ := openTestMetaStore(t, dir)

	var logBuf bytes.Buffer
	d := &Daemon{
		dir:  dir,
		meta: meta,
		log:  &logBuf,
	}
	if withIndex {
		idx := NewIndex(IndexOptions{Dir: dir, Source: insightsTestSessionSource{}})
		t.Cleanup(idx.Close)
		d.index = idx
	}
	a := newSessionArchive(d)
	d.archive = a

	now := time.Now()
	projects := newInsightsProjects()
	h := &insightsHost{
		aggregate:        wsinsights.New(wsinsights.State{}),
		projects:         projects,
		resolveWorkspace: projects.resolve,
		stop:             make(chan struct{}),
		backfilled:       map[string]bool{},
		known:            map[string]bool{},
		registrations:    map[string]Registration{},
		watermarks:       map[string]wsinsights.RingWatermark{},
		evidenceHydrated: map[string]bool{},
		evidenceEpoch:    map[string]uint64{},
		readRingRecords: func(string) ([]wslive.RingRecord, error) {
			return []wslive.RingRecord{{
				RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "prompt"},
				Name:      "000001.json",
				At:        now,
			}}, nil
		},
	}

	return &insightsRegistrationFixture{
		dir:     dir,
		meta:    meta,
		daemon:  d,
		host:    h,
		archive: a,
		logBuf:  &logBuf,
		now:     now,
	}
}

func ageInsightsSessionsRoot(t *testing.T, dir string) {
	t.Helper()
	root := filepath.Join(dir, sessionsDirName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("MkdirAll(%s): %v", root, err)
	}
	aged := time.Now().Add(-time.Hour)
	if err := os.Chtimes(root, aged, aged); err != nil {
		t.Fatalf("Chtimes(%s): %v", root, err)
	}
}

func insightsSiteIO(before, after map[string]int64, file, op string) int64 {
	var total int64
	prefix := "file_io_site:wsdashboard/" + file + ":"
	suffix := ":" + op
	for site, n := range after {
		if strings.HasPrefix(site, prefix) && strings.HasSuffix(site, suffix) {
			total += n - before[site]
		}
	}
	return total
}

func putCatalogRow(t *testing.T, meta *wsmeta.Store, row wsmeta.CatalogRow) {
	t.Helper()
	if err := meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{row}, nil); err != nil {
		t.Fatalf("CatalogPutBatch(%s): %v", row.ReplyID, err)
	}
}

func TestInsightsBackfillArchiveRowJSONAttributionAndBoundedLookups(t *testing.T) {
	f := newInsightsRegistrationFixture(t, true)
	f.daemon.index.Refresh()

	repoRoot := filepath.Join(f.dir, "repo-main")
	worktree := filepath.Join(repoRoot, "wt-archived")
	gitCommonDir := filepath.Join(repoRoot, ".git")
	workerProj := filepath.Join(f.dir, "worker-proj")

	leadID := "archlead00001"
	workerID := "archwork00001"

	leadRaw, err := json.Marshal(Session{
		Registration: Registration{
			ReplyID:      leadID,
			Project:      worktree,
			GitCommonDir: gitCommonDir,
			Harness:      "claude",
			Agent:        false,
		},
		Hidden:    true,
		Lifecycle: SessionArchived,
	})
	if err != nil {
		t.Fatalf("marshal lead session: %v", err)
	}
	workerRaw, err := json.Marshal(Session{
		Registration: Registration{
			ReplyID: workerID,
			Project: workerProj,
			Harness: "codex",
			Agent:   true,
		},
		Hidden:    true,
		Lifecycle: SessionArchived,
	})
	if err != nil {
		t.Fatalf("marshal worker session: %v", err)
	}

	putCatalogRow(t, f.meta, wsmeta.CatalogRow{
		ReplyID:    leadID,
		Location:   wsmeta.ArchiveArchived,
		BucketDate: "20261211",
		RowJSON:    leadRaw,
	})
	putCatalogRow(t, f.meta, wsmeta.CatalogRow{
		ReplyID:    workerID,
		Location:   wsmeta.ArchiveArchived,
		BucketDate: "20261211",
		RowJSON:    workerRaw,
	})
	ageInsightsSessionsRoot(t, f.dir)

	before := wsstate.FileIOCounters()
	f.daemon.insightsBackfill(f.host, leadID)
	f.daemon.insightsBackfill(f.host, workerID)
	after := wsstate.FileIOCounters()

	if f.logBuf.Len() != 0 {
		t.Fatalf("unexpected log output: %s", f.logBuf.String())
	}
	if !f.host.backfilled[leadID] || !f.host.known[leadID] || !f.host.backfilled[workerID] || !f.host.known[workerID] {
		t.Fatalf("missing backfilled/known state: backfilled=%v known=%v", f.host.backfilled, f.host.known)
	}
	if got := f.host.projects.aliases[filepath.Clean(worktree)]; got != filepath.Clean(repoRoot) {
		t.Fatalf("worktree alias = %q, want %q", got, filepath.Clean(repoRoot))
	}
	if got := insightsSiteIO(before, after, "registry.go", "stat") + insightsSiteIO(before, after, "registry.go", "read_file"); got != 0 {
		t.Fatalf("archived backfill touched registry.go: %d ops", got)
	}
	if got := f.archive.registrationCatalogReads.Load(); got != 2 {
		t.Fatalf("catalog reads = %d, want 2", got)
	}

	buckets := f.host.aggregate.Buckets(wsinsights.Filter{})
	if len(buckets) != 2 {
		t.Fatalf("buckets len = %d, want 2: %+v", len(buckets), buckets)
	}
	byRole := map[string]wsinsights.Bucket{}
	for _, b := range buckets {
		byRole[b.Role] = b
	}
	leadB, ok := byRole["lead"]
	if !ok || leadB.Workspace != filepath.Clean(repoRoot) || leadB.Harness != "claude" || leadB.Counters.Sessions != 1 || leadB.Counters.Inputs != 1 {
		t.Fatalf("lead bucket = %+v (ok=%v)", leadB, ok)
	}
	workerB, ok := byRole["worker"]
	if !ok || workerB.Workspace != filepath.Clean(workerProj) || workerB.Harness != "codex" || workerB.Counters.Sessions != 1 || workerB.Counters.Inputs != 1 {
		t.Fatalf("worker bucket = %+v (ok=%v)", workerB, ok)
	}

	// Repeated lookups for both archived IDs must stay bounded to cached root-stamp hits.
	beforeRepeat := wsstate.FileIOCounters()
	for i := 0; i < 3; i++ {
		for _, id := range []string{leadID, workerID} {
			delete(f.host.backfilled, id)
			delete(f.host.registrations, id)
			f.daemon.insightsBackfill(f.host, id)
		}
	}
	afterRepeat := wsstate.FileIOCounters()

	if got := f.archive.registrationCatalogReads.Load(); got != 2 {
		t.Fatalf("repeated lookups increased catalog reads to %d, want 2", got)
	}
	if got := insightsSiteIO(beforeRepeat, afterRepeat, "registry.go", "stat") + insightsSiteIO(beforeRepeat, afterRepeat, "registry.go", "read_file"); got != 0 {
		t.Fatalf("repeated lookups touched registry.go: %d ops", got)
	}
	if got := insightsSiteIO(beforeRepeat, afterRepeat, "registration_fallback.go", "stat"); got != 6 {
		t.Fatalf("repeated fallback stats = %d, want 6 (root stamp only)", got)
	}
}

func TestInsightsBackfillArchiveMalformedAndEmptyRowJSONNonfatal(t *testing.T) {
	mismatchedRaw, err := json.Marshal(Session{
		Registration: Registration{
			ReplyID: "other00000001",
			Project: "/wrong/project",
			Harness: "codex",
			Agent:   true,
		},
		Lifecycle: SessionArchived,
	})
	if err != nil {
		t.Fatalf("marshal mismatched session: %v", err)
	}

	cases := []struct {
		name    string
		rowJSON []byte
	}{
		{name: "empty_rowjson", rowJSON: nil},
		{name: "malformed_rowjson", rowJSON: []byte("{not-json")},
		{name: "mismatched_reply_id", rowJSON: mismatchedRaw},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newInsightsRegistrationFixture(t, false)
			id := "archbad000001"
			putCatalogRow(t, f.meta, wsmeta.CatalogRow{
				ReplyID:    id,
				Location:   wsmeta.ArchiveArchived,
				BucketDate: "20261211",
				RowJSON:    tc.rowJSON,
			})
			ageInsightsSessionsRoot(t, f.dir)

			before := wsstate.FileIOCounters()
			f.daemon.insightsBackfill(f.host, id)
			after := wsstate.FileIOCounters()

			if f.logBuf.Len() != 0 {
				t.Fatalf("expected nonfatal behavior, got log: %s", f.logBuf.String())
			}
			if !f.host.backfilled[id] || !f.host.known[id] {
				t.Fatalf("session not marked backfilled/known: backfilled=%v known=%v", f.host.backfilled[id], f.host.known[id])
			}
			if _, ok := f.host.registrations[id]; ok {
				t.Fatalf("unexpected registration populated: %+v", f.host.registrations[id])
			}
			if got := insightsSiteIO(before, after, "registry.go", "stat") + insightsSiteIO(before, after, "registry.go", "read_file"); got != 0 {
				t.Fatalf("archived fallback touched registry.go: %d ops", got)
			}

			buckets := f.host.aggregate.Buckets(wsinsights.Filter{})
			if len(buckets) != 1 {
				t.Fatalf("buckets len = %d, want 1: %+v", len(buckets), buckets)
			}
			b := buckets[0]
			if b.Workspace != "" || b.Harness != "" || b.Role != "lead" || b.Counters.Sessions != 1 || b.Counters.Inputs != 1 {
				t.Fatalf("unexpected fallback bucket: %+v", b)
			}

			beforeRepeat := wsstate.FileIOCounters()
			for i := 0; i < 3; i++ {
				delete(f.host.backfilled, id)
				delete(f.host.registrations, id)
				f.daemon.insightsBackfill(f.host, id)
			}
			afterRepeat := wsstate.FileIOCounters()

			if f.logBuf.Len() != 0 {
				t.Fatalf("repeated lookup logged error: %s", f.logBuf.String())
			}
			if got := f.archive.registrationCatalogReads.Load(); got != 1 {
				t.Fatalf("repeated lookup catalog reads = %d, want 1", got)
			}
			if got := insightsSiteIO(beforeRepeat, afterRepeat, "registry.go", "stat") + insightsSiteIO(beforeRepeat, afterRepeat, "registry.go", "read_file"); got != 0 {
				t.Fatalf("repeated lookup touched registry.go: %d ops", got)
			}
			if got := insightsSiteIO(beforeRepeat, afterRepeat, "registration_fallback.go", "stat"); got != 3 {
				t.Fatalf("repeated fallback stats = %d, want 3 (root stamp only)", got)
			}
		})
	}
}

func TestInsightsBackfillConflictHotFirstAndRowJSONFallback(t *testing.T) {
	marshalConflictRow := func(t *testing.T, id, proj string) []byte {
		t.Helper()
		raw, err := json.Marshal(Session{
			Registration: Registration{
				ReplyID: id,
				Project: proj,
				Harness: "codex",
				Agent:   true,
			},
			Lifecycle: SessionArchived,
		})
		if err != nil {
			t.Fatalf("marshal conflict row: %v", err)
		}
		return raw
	}

	t.Run("hot_first", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, false)
		id := "conflicthot01"
		archivedProj := filepath.Join(f.dir, "archived-proj")
		hotProj := filepath.Join(f.dir, "hot-proj")

		putCatalogRow(t, f.meta, wsmeta.CatalogRow{
			ReplyID:    id,
			Location:   wsmeta.ArchiveConflict,
			BucketDate: "20261211",
			RowJSON:    marshalConflictRow(t, id, archivedProj),
		})
		if err := WriteRegistration(f.dir, Registration{
			ReplyID: id,
			Project: hotProj,
			Harness: "claude",
			Agent:   false,
		}); err != nil {
			t.Fatalf("WriteRegistration: %v", err)
		}

		f.daemon.insightsBackfill(f.host, id)

		if f.logBuf.Len() != 0 {
			t.Fatalf("unexpected log: %s", f.logBuf.String())
		}
		if !f.host.backfilled[id] {
			t.Fatal("expected hot-first conflict session to backfill")
		}
		buckets := f.host.aggregate.Buckets(wsinsights.Filter{})
		if len(buckets) != 1 {
			t.Fatalf("buckets len = %d, want 1: %+v", len(buckets), buckets)
		}
		b := buckets[0]
		if b.Workspace != filepath.Clean(hotProj) || b.Harness != "claude" || b.Role != "lead" || b.Counters.Sessions != 1 || b.Counters.Inputs != 1 {
			t.Fatalf("hot-first attribution = %+v", b)
		}

		for i := 0; i < 3; i++ {
			delete(f.host.backfilled, id)
			delete(f.host.registrations, id)
			f.daemon.insightsBackfill(f.host, id)
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("repeated conflict catalog reads = %d, want 1", got)
		}
	})

	t.Run("rowjson_on_corrupt_hot_registration", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, false)
		id := "conflictbad01"
		archivedProj := filepath.Join(f.dir, "archived-proj")

		putCatalogRow(t, f.meta, wsmeta.CatalogRow{
			ReplyID:    id,
			Location:   wsmeta.ArchiveConflict,
			BucketDate: "20261211",
			RowJSON:    marshalConflictRow(t, id, archivedProj),
		})
		if err := os.MkdirAll(SessionDir(f.dir, id), 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(RegistrationPath(f.dir, id), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		f.daemon.insightsBackfill(f.host, id)

		if f.logBuf.Len() != 0 {
			t.Fatalf("expected RowJSON recovery without log error, got: %s", f.logBuf.String())
		}
		if !f.host.backfilled[id] || !f.host.known[id] {
			t.Fatalf("conflict fallback not marked backfilled/known")
		}
		buckets := f.host.aggregate.Buckets(wsinsights.Filter{})
		if len(buckets) != 1 {
			t.Fatalf("buckets len = %d, want 1: %+v", len(buckets), buckets)
		}
		b := buckets[0]
		if b.Workspace != filepath.Clean(archivedProj) || b.Harness != "codex" || b.Role != "worker" || b.Counters.Sessions != 1 || b.Counters.Inputs != 1 {
			t.Fatalf("RowJSON fallback attribution = %+v", b)
		}

		for i := 0; i < 3; i++ {
			delete(f.host.backfilled, id)
			delete(f.host.registrations, id)
			f.daemon.insightsBackfill(f.host, id)
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("repeated conflict fallback catalog reads = %d, want 1", got)
		}
	})

	t.Run("rowjson_on_missing_hot_registration", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, false)
		id := "conflictmiss1"
		archivedProj := filepath.Join(f.dir, "archived-proj")

		putCatalogRow(t, f.meta, wsmeta.CatalogRow{
			ReplyID:    id,
			Location:   wsmeta.ArchiveConflict,
			BucketDate: "20261211",
			RowJSON:    marshalConflictRow(t, id, archivedProj),
		})
		if err := os.MkdirAll(SessionDir(f.dir, id), 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}

		f.daemon.insightsBackfill(f.host, id)

		if f.logBuf.Len() != 0 {
			t.Fatalf("unexpected log: %s", f.logBuf.String())
		}
		if !f.host.backfilled[id] {
			t.Fatal("expected RowJSON fallback when hot registration.json is missing")
		}
		buckets := f.host.aggregate.Buckets(wsinsights.Filter{})
		if len(buckets) != 1 {
			t.Fatalf("buckets len = %d, want 1: %+v", len(buckets), buckets)
		}
		b := buckets[0]
		if b.Workspace != filepath.Clean(archivedProj) || b.Harness != "codex" || b.Role != "worker" {
			t.Fatalf("missing hot registration fallback attribution = %+v", b)
		}
	})

	t.Run("corrupt_hot_and_malformed_rowjson_aborts", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, false)
		id := "conflicterr01"

		putCatalogRow(t, f.meta, wsmeta.CatalogRow{
			ReplyID:    id,
			Location:   wsmeta.ArchiveConflict,
			BucketDate: "20261211",
			RowJSON:    []byte("{"),
		})
		if err := os.MkdirAll(SessionDir(f.dir, id), 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(RegistrationPath(f.dir, id), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		f.daemon.insightsBackfill(f.host, id)

		if !strings.Contains(f.logBuf.String(), "registration "+id+":") {
			t.Fatalf("expected registration error log, got: %q", f.logBuf.String())
		}
		if f.host.backfilled[id] || f.host.ringReads != 0 {
			t.Fatalf("expected abort before ring read: backfilled=%v ringReads=%d", f.host.backfilled[id], f.host.ringReads)
		}
	})
}

func TestInsightsBackfillPreservesPeekSessionAndErrorHandling(t *testing.T) {
	t.Run("peek_session_skips_fallback", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, true)
		id := "peekhot000001"
		hotProj := filepath.Join(f.dir, "peek-proj")
		if err := os.MkdirAll(hotProj, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := WriteRegistration(f.dir, Registration{
			ReplyID: id,
			Project: hotProj,
			Harness: "claude",
			Agent:   false,
		}); err != nil {
			t.Fatalf("WriteRegistration: %v", err)
		}
		f.daemon.index.Refresh()

		var regReadOps atomic.Int64
		hook := func(op string) {
			if op == "registration-read" {
				regReadOps.Add(1)
			}
		}
		insightsFileHook.Store(&hook)
		defer insightsFileHook.Store(nil)

		f.daemon.insightsBackfill(f.host, id)

		if regReadOps.Load() != 0 {
			t.Fatalf("registration-read hook ops = %d, want 0", regReadOps.Load())
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 0 {
			t.Fatalf("catalog reads = %d, want 0", got)
		}
		buckets := f.host.aggregate.Buckets(wsinsights.Filter{})
		if len(buckets) != 1 || buckets[0].Workspace != filepath.Clean(hotProj) || buckets[0].Harness != "claude" {
			t.Fatalf("peek attribution = %+v", buckets)
		}
	})

	t.Run("non_not_exist_error_logs_and_aborts", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, true)
		f.daemon.index.Refresh()
		id := "corrupthot001"
		if err := os.MkdirAll(SessionDir(f.dir, id), 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(RegistrationPath(f.dir, id), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		f.daemon.insightsBackfill(f.host, id)

		if !strings.Contains(f.logBuf.String(), "registration "+id+":") {
			t.Fatalf("expected registration error log, got: %q", f.logBuf.String())
		}
		if f.host.backfilled[id] || f.host.ringReads != 0 {
			t.Fatalf("corrupt hot registration did not abort: backfilled=%v ringReads=%d", f.host.backfilled[id], f.host.ringReads)
		}
		if got := len(f.host.aggregate.Buckets(wsinsights.Filter{})); got != 0 {
			t.Fatalf("unexpected buckets after abort: %d", got)
		}
	})

	t.Run("absent_session_repeated_lookups_bounded", func(t *testing.T) {
		f := newInsightsRegistrationFixture(t, false)
		id := "absentrow0001"
		ageInsightsSessionsRoot(t, f.dir)

		f.daemon.insightsBackfill(f.host, id)

		if f.logBuf.Len() != 0 {
			t.Fatalf("unexpected log: %s", f.logBuf.String())
		}
		if !f.host.backfilled[id] {
			t.Fatal("absent session should still complete nonfatal backfill")
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("initial absent catalog reads = %d, want 1", got)
		}

		beforeRepeat := wsstate.FileIOCounters()
		for i := 0; i < 3; i++ {
			delete(f.host.backfilled, id)
			delete(f.host.registrations, id)
			f.daemon.insightsBackfill(f.host, id)
		}
		afterRepeat := wsstate.FileIOCounters()

		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("repeated absent catalog reads = %d, want 1", got)
		}
		if got := insightsSiteIO(beforeRepeat, afterRepeat, "registry.go", "stat") + insightsSiteIO(beforeRepeat, afterRepeat, "registry.go", "read_file"); got != 0 {
			t.Fatalf("repeated absent lookup touched registry.go: %d ops", got)
		}
		if got := insightsSiteIO(beforeRepeat, afterRepeat, "registration_fallback.go", "stat"); got != 3 {
			t.Fatalf("repeated absent fallback stats = %d, want 3 (root stamp only)", got)
		}
	})
}
