package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var fallbackAgedTime = time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)

type registrationFallbackFixture struct {
	dir     string
	project string
	meta    *wsmeta.Store
	index   *Index
	daemon  *Daemon
	archive *sessionArchive
	runtime *archiveRuntimeFake
}

func newRegistrationFallbackFixture(t *testing.T, withIndex bool) *registrationFallbackFixture {
	t.Helper()
	dir := t.TempDir()
	project := filepath.Join(dir, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", project, err)
	}
	meta, snap := openTestMetaStore(t, dir)
	layout := openRailLayoutStoreFromMeta(dir, meta, snap)
	layout.setArchivedProvider(catalogArchivedProvider(meta))

	var idx *Index
	if withIndex {
		idx = NewIndex(IndexOptions{
			Dir:          dir,
			Source:       newFakeSource(),
			Now:          func() time.Time { return testNow },
			LabelLookup:  func(string) string { return "" },
			Log:          io.Discard,
			SessionIndex: meta,
		})
		idx.registrationReread = func(string) {}
		idx.listenRegistrations()
		t.Cleanup(idx.Close)
	}

	rt := &archiveRuntimeFake{}
	d := &Daemon{
		dir:            dir,
		meta:           meta,
		index:          idx,
		layout:         layout,
		log:            io.Discard,
		archiveRuntime: rt,
	}
	a := newSessionArchive(d)
	a.now = func() time.Time { return testNow }
	d.archive = a

	return &registrationFallbackFixture{
		dir:     dir,
		project: project,
		meta:    meta,
		index:   idx,
		daemon:  d,
		archive: a,
		runtime: rt,
	}
}

func (f *registrationFallbackFixture) sessionsRoot() string {
	return filepath.Join(f.dir, sessionsDirName)
}

func (f *registrationFallbackFixture) ageSessionsRoot(t *testing.T) {
	t.Helper()
	root := f.sessionsRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", root, err)
	}
	if err := os.Chtimes(root, fallbackAgedTime, fallbackAgedTime); err != nil {
		t.Fatalf("Chtimes(%s): %v", root, err)
	}
}

func (f *registrationFallbackFixture) freshSessionsRoot(t *testing.T) {
	t.Helper()
	root := f.sessionsRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", root, err)
	}
	// Set mtime slightly ahead of wall clock so scheduler pauses never age it past fileCacheRacyWindow.
	fresh := time.Now().Add(time.Minute)
	if err := os.Chtimes(root, fresh, fresh); err != nil {
		t.Fatalf("Chtimes(%s): %v", root, err)
	}
}

func (f *registrationFallbackFixture) putCatalogRow(t *testing.T, id string, loc wsmeta.ArchiveLocation, project, harness string, agent bool) Registration {
	t.Helper()
	reg := Registration{
		SchemaVersion: registrationSchemaVersion,
		ReplyID:       id,
		Project:       project,
		Harness:       harness,
		Agent:         agent,
		RegisteredAt:  stampFor(testNow),
		HeartbeatAt:   stampFor(testNow),
	}
	raw, err := json.Marshal(Session{
		Registration: reg,
		Hidden:       loc == wsmeta.ArchiveArchived,
		Lifecycle:    SessionArchived,
	})
	if err != nil {
		t.Fatalf("marshal catalog session %s: %v", id, err)
	}
	row := wsmeta.CatalogRow{
		ReplyID:         id,
		Location:        loc,
		BucketDate:      "20261211",
		ArchiveActivity: testNow.UnixMilli(),
		DateSource:      "activity",
		RowJSON:         raw,
	}
	if err := f.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{row}, nil); err != nil {
		t.Fatalf("CatalogPutBatch(%s): %v", id, err)
	}
	if loc == wsmeta.ArchiveArchived {
		cold := ArchivedSessionDir(f.dir, row.BucketDate, id)
		if err := os.MkdirAll(cold, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", cold, err)
		}
		if err := os.WriteFile(filepath.Join(cold, "bytes"), []byte(id+" archived"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", cold, err)
		}
	}
	return reg
}

func (f *registrationFallbackFixture) writeExternalReg(t *testing.T, id, project, harness string, agent bool) Registration {
	t.Helper()
	reg := Registration{
		SchemaVersion: registrationSchemaVersion,
		ReplyID:       id,
		Project:       project,
		Harness:       harness,
		Agent:         agent,
		RegisteredAt:  stampFor(testNow),
		HeartbeatAt:   stampFor(testNow),
	}
	sessionDir := SessionDir(f.dir, id)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", sessionDir, err)
	}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatalf("marshal registration %s: %v", id, err)
	}
	if err := os.WriteFile(RegistrationPath(f.dir, id), raw, 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", id, err)
	}
	return reg
}

func TestReadIndexedRegistrationRepeatedArchivedAndAbsentBoundedIO(t *testing.T) {
	t.Run("indexed_archived_and_absent_with_aged_sessions_root", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, true)
		hotReg := register(t, f.dir, "hotindexed01", f.project, testNow)
		f.index.Refresh()

		archivedID := "archivedid01"
		archivedReg := f.putCatalogRow(t, archivedID, wsmeta.ArchiveArchived, filepath.Join(f.dir, "arch-proj"), "codex", true)
		absentID := "absentid0001"
		f.ageSessionsRoot(t)

		// Indexed hot lookup uses RAM only: zero CatalogGet and zero file ops.
		beforeHot := wsstate.FileIOCounters()
		gotHot, err := f.daemon.ReadIndexedRegistration(f.dir, hotReg.ReplyID)
		afterHot := wsstate.FileIOCounters()
		if err != nil || !gotHot.equal(hotReg) {
			t.Fatalf("indexed lookup = (%+v, %v), want %+v", gotHot, err, hotReg)
		}
		if n := registrationIO(beforeHot, afterHot, "", ""); n != 0 {
			t.Fatalf("indexed lookup touched %d files", n)
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 0 {
			t.Fatalf("indexed lookup catalog reads = %d, want 0", got)
		}

		// Initial archived lookup: 1 CatalogGet, 0 registry.go ops, 2 fallback stats, returns os.ErrNotExist.
		beforeArch := wsstate.FileIOCounters()
		_, err = f.daemon.ReadIndexedRegistration(f.dir, archivedID)
		afterArch := wsstate.FileIOCounters()
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("initial archived lookup err = %v, want os.ErrNotExist", err)
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("initial archived catalog reads = %d, want 1", got)
		}
		if n := registrationIO(beforeArch, afterArch, "registry.go", ""); n != 0 {
			t.Fatalf("initial archived lookup touched registry.go: %d", n)
		}
		if n := registrationIO(beforeArch, afterArch, "registration_fallback.go", "stat"); n != 2 {
			t.Fatalf("initial archived fallback stats = %d, want 2", n)
		}

		// Repeated archived lookups stay bounded: 0 CatalogGet, 0 registry.go ops, 1 root-stamp stat each.
		beforeArchRepeat := wsstate.FileIOCounters()
		for i := 0; i < 5; i++ {
			if _, err := f.daemon.ReadIndexedRegistration(f.dir, archivedID); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("repeat archived lookup %d err = %v, want os.ErrNotExist", i, err)
			}
		}
		afterArchRepeat := wsstate.FileIOCounters()
		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("repeat archived catalog reads = %d, want 1", got)
		}
		if n := registrationIO(beforeArchRepeat, afterArchRepeat, "registry.go", ""); n != 0 {
			t.Fatalf("repeat archived lookup touched registry.go: %d", n)
		}
		if n := registrationIO(beforeArchRepeat, afterArchRepeat, "registration_fallback.go", "stat"); n != 5 {
			t.Fatalf("repeat archived fallback stats = %d, want 5 (1 root stat per call)", n)
		}
		if n := registrationIO(beforeArchRepeat, afterArchRepeat, "registration_fallback.go", "read_file"); n != 0 {
			t.Fatalf("repeat archived fallback read_file = %d, want 0", n)
		}

		// Insights reader reuses the same cached archived entry without another CatalogGet or registry.go op.
		beforeInsights := wsstate.FileIOCounters()
		gotInsights, err := f.daemon.registrationFallback(archivedID, true)
		afterInsights := wsstate.FileIOCounters()
		if err != nil || !gotInsights.equal(archivedReg) {
			t.Fatalf("insights archived lookup = (%+v, %v), want %+v", gotInsights, err, archivedReg)
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 1 {
			t.Fatalf("insights archived catalog reads = %d, want 1", got)
		}
		if n := registrationIO(beforeInsights, afterInsights, "registry.go", ""); n != 0 {
			t.Fatalf("insights archived lookup touched registry.go: %d", n)
		}

		// Initial absent lookup: 1 CatalogGet (total 2), 1 registry.go stat, 2 fallback stats.
		beforeAbsent := wsstate.FileIOCounters()
		_, err = f.daemon.ReadIndexedRegistration(f.dir, absentID)
		afterAbsent := wsstate.FileIOCounters()
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("initial absent lookup err = %v, want os.ErrNotExist", err)
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 2 {
			t.Fatalf("initial absent catalog reads = %d, want 2", got)
		}
		if n := registrationIO(beforeAbsent, afterAbsent, "registry.go", "stat"); n != 1 {
			t.Fatalf("initial absent registry.go stats = %d, want 1", n)
		}
		if n := registrationIO(beforeAbsent, afterAbsent, "registration_fallback.go", "stat"); n != 2 {
			t.Fatalf("initial absent fallback stats = %d, want 2", n)
		}

		// Repeated absent lookups: 0 CatalogGet, 0 registry.go ops, 1 root-stamp stat each.
		beforeAbsentRepeat := wsstate.FileIOCounters()
		for i := 0; i < 5; i++ {
			if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("repeat absent lookup %d err = %v, want os.ErrNotExist", i, err)
			}
		}
		afterAbsentRepeat := wsstate.FileIOCounters()
		if got := f.archive.registrationCatalogReads.Load(); got != 2 {
			t.Fatalf("repeat absent catalog reads = %d, want 2", got)
		}
		if n := registrationIO(beforeAbsentRepeat, afterAbsentRepeat, "registry.go", ""); n != 0 {
			t.Fatalf("repeat absent lookup touched registry.go: %d", n)
		}
		if n := registrationIO(beforeAbsentRepeat, afterAbsentRepeat, "registration_fallback.go", "stat"); n != 5 {
			t.Fatalf("repeat absent fallback stats = %d, want 5 (1 root stat per call)", n)
		}
		if n := registrationIO(beforeAbsentRepeat, afterAbsentRepeat, "registration_fallback.go", "read_file"); n != 0 {
			t.Fatalf("repeat absent fallback read_file = %d, want 0", n)
		}
	})

	t.Run("missing_sessions_root_still_bounds_catalog_gets", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		archivedID := "archivednoroot"
		absentID := "absentnoroot1"
		f.putCatalogRow(t, archivedID, wsmeta.ArchiveArchived, filepath.Join(f.dir, "arch-proj"), "claude", false)

		for i := 0; i < 4; i++ {
			if _, err := f.daemon.ReadIndexedRegistration(f.dir, archivedID); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("archived without sessions root %d err = %v", i, err)
			}
			if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("absent without sessions root %d err = %v", i, err)
			}
		}
		if got := f.archive.registrationCatalogReads.Load(); got != 2 {
			t.Fatalf("catalog reads without sessions root = %d, want 2", got)
		}
	})
}

func TestRegistrationFallbackRootStampAndRacyWindow(t *testing.T) {
	f := newRegistrationFallbackFixture(t, false)
	archivedID := "racyarchived1"
	absentID := "racyabsent001"
	f.putCatalogRow(t, archivedID, wsmeta.ArchiveArchived, filepath.Join(f.dir, "arch"), "codex", false)
	f.freshSessionsRoot(t)

	// Inside fileCacheRacyWindow: catalog entries are cached (1 CatalogGet each),
	// but negative stamps must NOT be stored yet.
	for i := 0; i < 3; i++ {
		before := wsstate.FileIOCounters()
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("racy absent %d err = %v", i, err)
		}
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, archivedID); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("racy archived %d err = %v", i, err)
		}
		after := wsstate.FileIOCounters()
		if n := registrationIO(before, after, "registry.go", "stat"); n != 1 {
			t.Fatalf("racy absent %d should probe registry.go stat once, got %d", i, n)
		}
		// 1 stat for absent sessionsRoot + 2 stats for archived (sessionsRoot + SessionDir).
		if n := registrationIO(before, after, "registration_fallback.go", "stat"); n != 3 {
			t.Fatalf("racy pass %d fallback stats = %d, want 3", i, n)
		}
	}
	if got := f.archive.registrationCatalogReads.Load(); got != 2 {
		t.Fatalf("racy catalog reads = %d, want 2", got)
	}

	// Age sessions/ past fileCacheRacyWindow: first pass arms negative stamps, next passes hit root stamp only.
	f.ageSessionsRoot(t)
	if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("arm absent err = %v", err)
	}
	if _, err := f.daemon.ReadIndexedRegistration(f.dir, archivedID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("arm archived err = %v", err)
	}
	beforeWarm := wsstate.FileIOCounters()
	if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("warm absent err = %v", err)
	}
	if _, err := f.daemon.ReadIndexedRegistration(f.dir, archivedID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("warm archived err = %v", err)
	}
	afterWarm := wsstate.FileIOCounters()
	if n := registrationIO(beforeWarm, afterWarm, "registry.go", ""); n != 0 {
		t.Fatalf("warm aged lookups touched registry.go: %d", n)
	}
	if n := registrationIO(beforeWarm, afterWarm, "registration_fallback.go", "stat"); n != 2 {
		t.Fatalf("warm aged lookups fallback stats = %d, want 2", n)
	}
	if got := f.archive.registrationCatalogReads.Load(); got != 2 {
		t.Fatalf("warm aged catalog reads = %d, want 2", got)
	}

	// An external sibling directory change inside sessions/ invalidates the cached root stamp
	// (falling back to racy re-probing until aged again) without triggering new CatalogGet calls.
	if err := os.MkdirAll(SessionDir(f.dir, "unrelated001"), 0o755); err != nil {
		t.Fatalf("MkdirAll unrelated: %v", err)
	}
	f.freshSessionsRoot(t)
	beforeInvalidated := wsstate.FileIOCounters()
	if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("post-root-change absent err = %v", err)
	}
	afterInvalidated := wsstate.FileIOCounters()
	if n := registrationIO(beforeInvalidated, afterInvalidated, "registry.go", "stat"); n != 1 {
		t.Fatalf("post-root-change absent should re-probe registry.go once, got %d", n)
	}
	if got := f.archive.registrationCatalogReads.Load(); got != 2 {
		t.Fatalf("post-root-change catalog reads = %d, want 2", got)
	}

	// A non-directory sessions path must never produce a negative DirStamp.
	fFile := newRegistrationFallbackFixture(t, false)
	if err := os.WriteFile(fFile.sessionsRoot(), []byte("not-a-dir"), 0o600); err != nil {
		t.Fatalf("WriteFile sessions regular file: %v", err)
	}
	if err := os.Chtimes(fFile.sessionsRoot(), fallbackAgedTime, fallbackAgedTime); err != nil {
		t.Fatalf("Chtimes sessions file: %v", err)
	}
	if info, err := os.Stat(fFile.sessionsRoot()); err != nil || stableAgedRootStamp(info).Identity != "" {
		t.Fatalf("non-dir sessions root produced negative stamp: info=%v err=%v", info, err)
	}
}

func TestRegistrationFallbackNotifyAndExternalWrites(t *testing.T) {
	t.Run("notifyRegistration_invalidates_negative_and_archived_cache", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		f.ageSessionsRoot(t)
		id := "notifywrite01"

		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("initial absent err = %v, want os.ErrNotExist", err)
		}

		want := Registration{
			SchemaVersion: registrationSchemaVersion,
			ReplyID:       id,
			Project:       f.project,
			Harness:       "claude",
			RegisteredAt:  stampFor(testNow),
			HeartbeatAt:   stampFor(testNow),
		}
		if err := WriteRegistration(f.dir, want); err != nil {
			t.Fatalf("WriteRegistration: %v", err)
		}
		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(want) {
			t.Fatalf("after WriteRegistration = (%+v, %v), want %+v", got, err, want)
		}

		if err := RemoveRegistration(f.dir, id); err != nil {
			t.Fatalf("RemoveRegistration: %v", err)
		}
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("after RemoveRegistration err = %v, want os.ErrNotExist", err)
		}
	})

	t.Run("external_write_without_notify_invalidates_via_root_stamp", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		f.ageSessionsRoot(t)
		id := "extwrite00001"

		// Warm negative miss cache.
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("initial absent err = %v, want os.ErrNotExist", err)
		}
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cached absent err = %v, want os.ErrNotExist", err)
		}

		// External writer bypasses WriteRegistration / notifyRegistration.
		want := f.writeExternalReg(t, id, f.project, "codex", true)
		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(want) {
			t.Fatalf("after external write = (%+v, %v), want %+v", got, err, want)
		}
	})
}

func TestRegistrationFallbackExistingDirWithoutRegistration(t *testing.T) {
	for _, archived := range []bool{false, true} {
		name := "absent_catalog"
		if archived {
			name = "archived_catalog"
		}
		t.Run(name, func(t *testing.T) {
			f := newRegistrationFallbackFixture(t, false)
			id := "existingdir01"
			if archived {
				f.putCatalogRow(t, id, wsmeta.ArchiveArchived, filepath.Join(f.dir, "old-proj"), "claude", false)
			}
			// Create sessions/<id>/ with an auxiliary file (no registration.json) BEFORE aging sessions/.
			sessionDir := SessionDir(f.dir, id)
			if err := os.MkdirAll(filepath.Join(sessionDir, "ring"), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(filepath.Join(sessionDir, "lock"), []byte("1"), 0o600); err != nil {
				t.Fatalf("WriteFile lock: %v", err)
			}
			f.ageSessionsRoot(t)

			rootInfoBefore, err := os.Stat(f.sessionsRoot())
			if err != nil {
				t.Fatalf("Stat sessionsRoot: %v", err)
			}

			// Lookup fails with os.ErrNotExist, and must NOT store a root-stamped negative miss
			// because sessions/<id>/ already exists.
			if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("initial lookup err = %v, want os.ErrNotExist", err)
			}
			key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
			if entry, _, ok := registrationFallbacks.get(key, f.archive); ok && entry.negative.Identity != "" {
				t.Fatalf("existing dir without registration.json cached negative stamp: %+v", entry.negative)
			}

			// External writer creates registration.json inside existing sessions/<id>/;
			// sessions/ root DirStamp does NOT change.
			want := f.writeExternalReg(t, id, f.project, "codex", false)
			rootInfoAfter, err := os.Stat(f.sessionsRoot())
			if err != nil {
				t.Fatalf("Stat sessionsRoot after: %v", err)
			}
			if !wsstate.MatchDirStamp(wsstate.DirStampOf(rootInfoBefore), rootInfoAfter) {
				t.Fatalf("test setup expected unchanged sessions/ root DirStamp")
			}

			got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
			if err != nil || !got.equal(want) {
				t.Fatalf("after external registration.json in existing dir = (%+v, %v), want %+v", got, err, want)
			}
			if gotReads := f.archive.registrationCatalogReads.Load(); gotReads != 1 {
				t.Fatalf("catalog reads = %d, want 1", gotReads)
			}
		})
	}
}

func TestRegistrationFallbackExternalHotCopyOverridesArchivedStatus(t *testing.T) {
	t.Run("external_hot_copy_created_after_cached_archive_miss", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		id := "exthotarch001"
		archivedProj := filepath.Join(f.dir, "archived-proj")
		hotProj := filepath.Join(f.dir, "external-hot-proj")
		archivedReg := f.putCatalogRow(t, id, wsmeta.ArchiveArchived, archivedProj, "claude", false)
		f.ageSessionsRoot(t)

		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("archived lookup before hot copy err = %v, want os.ErrNotExist", err)
		}
		if got, err := f.daemon.registrationFallback(id, true); err != nil || !got.equal(archivedReg) {
			t.Fatalf("insights archived lookup = (%+v, %v), want %+v", got, err, archivedReg)
		}

		// External process restores/creates hot copy without notifyRegistration.
		hotReg := f.writeExternalReg(t, id, hotProj, "codex", true)

		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(hotReg) {
			t.Fatalf("ReadIndexedRegistration with external hot copy = (%+v, %v), want %+v", got, err, hotReg)
		}
		gotInsights, err := f.daemon.registrationFallback(id, true)
		if err != nil || !gotInsights.equal(hotReg) {
			t.Fatalf("insights fallback with external hot copy = (%+v, %v), want %+v", gotInsights, err, hotReg)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 1 {
			t.Fatalf("catalog reads = %d, want 1", reads)
		}
	})

	t.Run("preexisting_external_hot_copy_overrides_archived_status", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		id := "exthotpre0001"
		f.putCatalogRow(t, id, wsmeta.ArchiveArchived, filepath.Join(f.dir, "archived-proj"), "claude", false)
		hotReg := f.writeExternalReg(t, id, filepath.Join(f.dir, "hot-proj"), "codex", true)

		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(hotReg) {
			t.Fatalf("ReadIndexedRegistration = (%+v, %v), want %+v", got, err, hotReg)
		}
		gotInsights, err := f.daemon.registrationFallback(id, true)
		if err != nil || !gotInsights.equal(hotReg) {
			t.Fatalf("insights fallback = (%+v, %v), want %+v", gotInsights, err, hotReg)
		}
	})
}

func TestRegistrationFallbackEvictingAndArchiveLifecycleInvalidation(t *testing.T) {
	t.Run("evicting_bypasses_and_skips_cache_population", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		id := "evictingid001"
		hotReg := f.writeExternalReg(t, id, f.project, "claude", false)
		f.archive.evictions.Store(id, struct{}{})

		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(hotReg) {
			t.Fatalf("while evicting = (%+v, %v), want %+v", got, err, hotReg)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 0 {
			t.Fatalf("while evicting catalog reads = %d, want 0", reads)
		}
		key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
		if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
			t.Fatal("evicting lookup populated registrationFallbacks")
		}

		// Transition to archived and release eviction marker: next lookup must query CatalogGet.
		if err := os.RemoveAll(SessionDir(f.dir, id)); err != nil {
			t.Fatalf("RemoveAll: %v", err)
		}
		forgetRegistration(RegistrationPath(f.dir, id))
		f.putCatalogRow(t, id, wsmeta.ArchiveArchived, f.project, "claude", false)
		f.ageSessionsRoot(t)
		f.archive.evictions.Delete(id)

		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("post-eviction archived lookup err = %v, want os.ErrNotExist", err)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 1 {
			t.Fatalf("post-eviction catalog reads = %d, want 1", reads)
		}

		// Even with a previously cached ArchiveArchived negative entry, active evicting(id) bypasses cache.
		hotReg2 := f.writeExternalReg(t, id, filepath.Join(f.dir, "hot2"), "codex", true)
		// Restore stale aged stamp on sessionsRoot to ensure only evicting() causes the bypass.
		f.ageSessionsRoot(t)
		f.archive.evictions.Store(id, struct{}{})
		defer f.archive.evictions.Delete(id)
		got2, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got2.equal(hotReg2) {
			t.Fatalf("evicting with cached entry = (%+v, %v), want %+v", got2, err, hotReg2)
		}
	})

	t.Run("archiveGroup_commit_and_Promote_invalidate", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, true)
		id := "archpromo0001"
		hotReg := register(t, f.dir, id, f.project, testNow.Add(-time.Hour))
		row := wsmeta.CatalogRow{
			ReplyID:         id,
			Location:        wsmeta.ArchiveHot,
			BucketDate:      "20261211",
			ArchiveActivity: testNow.Add(-time.Hour).UnixMilli(),
			DateSource:      "activity",
		}
		rawSession, err := json.Marshal(Session{Registration: hotReg})
		if err != nil {
			t.Fatalf("marshal session: %v", err)
		}
		row.RowJSON = rawSession
		if err := f.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{row}, nil); err != nil {
			t.Fatalf("CatalogPutBatch: %v", err)
		}
		f.index.Refresh()

		// Seed a stale fallback cache entry before archiveGroup commit.
		key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
		_, epoch0, _ := registrationFallbacks.get(key, f.archive)
		registrationFallbacks.store(key, f.archive, epoch0, registrationFallbackEntry{location: wsmeta.ArchiveHot})
		if entry, _, ok := registrationFallbacks.get(key, f.archive); !ok || entry.location != wsmeta.ArchiveHot {
			t.Fatalf("failed to seed stale fallback cache: ok=%v entry=%+v", ok, entry)
		}

		g := archiveGroup{
			ID: "grp-commit",
			Members: []archiveMember{{
				ID:     id,
				Bucket: row.BucketDate,
				Row:    row,
				Stamp:  hotReg.LastSeen(),
			}},
		}
		if err := f.archive.archiveGroup(context.Background(), g); err != nil {
			t.Fatalf("archiveGroup: %v", err)
		}
		if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
			t.Fatal("archiveGroup commit left stale fallback cache entry")
		}
		f.ageSessionsRoot(t)

		// After commit: ReadIndexedRegistration sees ArchiveArchived -> os.ErrNotExist, warms fallback cache.
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("archived ReadIndexedRegistration err = %v, want os.ErrNotExist", err)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 1 {
			t.Fatalf("archived catalog reads = %d, want 1", reads)
		}
		if entry, _, ok := registrationFallbacks.get(key, f.archive); !ok || entry.location != wsmeta.ArchiveArchived || entry.negative.Identity == "" {
			t.Fatalf("archived fallback cache not warmed: ok=%v entry=%+v", ok, entry)
		}

		// Promote moves session back to hot and invalidates registrationFallbacks.
		promoted, err := f.archive.Promote(context.Background(), id)
		if err != nil || !promoted {
			t.Fatalf("Promote = (%v, %v), want (true, nil)", promoted, err)
		}
		if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
			t.Fatal("Promote left stale fallback cache entry")
		}
		// Keep index.registrationReread parked so ReadIndexedRegistration exercises registrationFallback directly.
		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(hotReg) {
			t.Fatalf("post-Promote ReadIndexedRegistration = (%+v, %v), want %+v", got, err, hotReg)
		}
	})

	t.Run("archiveGroup_rollback_and_recoverIntent_invalidate", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, true)
		id := "rollbackid001"
		hotReg := register(t, f.dir, id, f.project, testNow.Add(-time.Hour))
		row := wsmeta.CatalogRow{
			ReplyID:         id,
			Location:        wsmeta.ArchiveHot,
			BucketDate:      "20261211",
			ArchiveActivity: testNow.Add(-time.Hour).UnixMilli(),
			DateSource:      "activity",
		}
		if err := f.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{row}, nil); err != nil {
			t.Fatalf("CatalogPutBatch: %v", err)
		}
		f.index.Refresh()

		// Seed a stale fallback cache entry, then run archiveGroup that fails rename and rolls back.
		key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
		staleEntry := registrationFallbackEntry{location: wsmeta.ArchiveArchived}
		_, epoch0, _ := registrationFallbacks.get(key, f.archive)
		registrationFallbacks.store(key, f.archive, epoch0, staleEntry)

		injectedErr := errors.New("injected rename failure")
		f.archive.rename = func(string, string) error { return injectedErr }
		err := f.archive.archiveGroup(context.Background(), archiveGroup{
			ID: "grp-rollback",
			Members: []archiveMember{{
				ID:     id,
				Bucket: row.BucketDate,
				Row:    row,
				Stamp:  hotReg.LastSeen(),
			}},
		})
		if !errors.Is(err, injectedErr) {
			t.Fatalf("archiveGroup err = %v, want %v", err, injectedErr)
		}
		if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
			t.Fatal("archiveGroup rollback left stale fallback cache entry")
		}
		if got, err := f.daemon.registrationFallback(id, false); err != nil || !got.equal(hotReg) {
			t.Fatalf("post-rollback registrationFallback = (%+v, %v), want %+v", got, err, hotReg)
		}
		if got, err := f.daemon.ReadIndexedRegistration(f.dir, id); err != nil || !got.equal(hotReg) {
			t.Fatalf("post-rollback ReadIndexedRegistration = (%+v, %v), want %+v", got, err, hotReg)
		}

		// Non-promote recoverIntent (Op == "archive") must also invalidate fallback cache.
		f.archive.rename = os.Rename
		staleEntry2 := registrationFallbackEntry{location: wsmeta.ArchiveArchived}
		_, epoch1, _ := registrationFallbacks.get(key, f.archive)
		registrationFallbacks.store(key, f.archive, epoch1, staleEntry2)

		in := wsmeta.ArchiveIntent{
			ReplyID:    id,
			GroupID:    "grp-recover",
			Op:         "archive",
			Src:        filepath.ToSlash(filepath.Join(sessionsDirName, id)),
			Dst:        filepath.ToSlash(filepath.Join(sessionsArchiveDirName, "20261211", id)),
			BucketDate: "20261211",
			CreatedAt:  testNow.UnixMilli(),
		}
		if err := f.meta.ArchiveBegin(context.Background(), []wsmeta.ArchiveIntent{in}, nil); err != nil {
			t.Fatalf("ArchiveBegin: %v", err)
		}
		if err := f.archive.recoverIntent(context.Background(), in); err != nil {
			t.Fatalf("recoverIntent: %v", err)
		}
		if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
			t.Fatal("non-promote recoverIntent left stale fallback cache entry")
		}
		if got2, err := f.daemon.registrationFallback(id, false); err != nil || !got2.equal(hotReg) {
			t.Fatalf("post-recoverIntent registrationFallback = (%+v, %v), want %+v", got2, err, hotReg)
		}
		if got2, err := f.daemon.ReadIndexedRegistration(f.dir, id); err != nil || !got2.equal(hotReg) {
			t.Fatalf("post-recoverIntent ReadIndexedRegistration = (%+v, %v), want %+v", got2, err, hotReg)
		}
	})

	t.Run("InvalidateSessionArchiveLocation_clears_fallback_cache", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		id := "invalidateloc"
		f.ageSessionsRoot(t)

		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("initial absent err = %v", err)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 1 {
			t.Fatalf("initial catalog reads = %d, want 1", reads)
		}

		f.daemon.InvalidateSessionArchiveLocation(id)

		if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("post-invalidate err = %v", err)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 2 {
			t.Fatalf("post-invalidate catalog reads = %d, want 2", reads)
		}
	})
}

func TestReadIndexedRegistrationWrongDirAndNilDaemon(t *testing.T) {
	f := newRegistrationFallbackFixture(t, true)
	otherDir := t.TempDir()
	otherProj := filepath.Join(otherDir, "proj")
	if err := os.MkdirAll(otherProj, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	sharedID := "sharedwrong01"
	daemonHot := register(t, f.dir, sharedID, f.project, testNow)
	archivedID := "archivedwrong"
	f.putCatalogRow(t, archivedID, wsmeta.ArchiveArchived, f.project, "claude", false)
	onlyDaemonID := "onlydaemon001"
	register(t, f.dir, onlyDaemonID, f.project, testNow)
	f.index.Refresh()

	otherHot := register(t, otherDir, sharedID, otherProj, testNow)
	otherArchivedHot := register(t, otherDir, archivedID, otherProj, testNow)

	// Nil daemon falls back to ReadRegistration for the requested dir without panicking.
	var nilDaemon *Daemon
	if got, err := nilDaemon.ReadIndexedRegistration(otherDir, sharedID); err != nil || !got.equal(otherHot) {
		t.Fatalf("nil daemon ReadIndexedRegistration = (%+v, %v), want %+v", got, err, otherHot)
	}
	if _, err := nilDaemon.ReadIndexedRegistration(otherDir, onlyDaemonID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil daemon absent err = %v, want os.ErrNotExist", err)
	}
	if _, err := nilDaemon.registrationFallback(sharedID, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil daemon registrationFallback(false) err = %v, want os.ErrNotExist", err)
	}
	if _, err := nilDaemon.registrationFallback(sharedID, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil daemon registrationFallback(true) err = %v, want os.ErrNotExist", err)
	}

	// Wrong dir bypasses daemon index, archive, and fallback cache completely.
	if got, err := f.daemon.ReadIndexedRegistration(otherDir, sharedID); err != nil || !got.equal(otherHot) {
		t.Fatalf("wrong dir sharedID = (%+v, %v), want %+v", got, err, otherHot)
	}
	if got, err := f.daemon.ReadIndexedRegistration(otherDir, archivedID); err != nil || !got.equal(otherArchivedHot) {
		t.Fatalf("wrong dir archivedID = (%+v, %v), want %+v", got, err, otherArchivedHot)
	}
	if _, err := f.daemon.ReadIndexedRegistration(otherDir, onlyDaemonID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrong dir onlyDaemonID err = %v, want os.ErrNotExist", err)
	}
	if reads := f.archive.registrationCatalogReads.Load(); reads != 0 {
		t.Fatalf("wrong dir lookups hit daemon catalog: %d", reads)
	}

	// Equivalent clean path uses daemon index and archive normally.
	if got, err := f.daemon.ReadIndexedRegistration(filepath.Join(f.dir, "."), sharedID); err != nil || !got.equal(daemonHot) {
		t.Fatalf("clean-equal dir sharedID = (%+v, %v), want %+v", got, err, daemonHot)
	}
	if _, err := f.daemon.ReadIndexedRegistration(filepath.Join(f.dir, "."), archivedID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clean-equal dir archivedID err = %v, want os.ErrNotExist", err)
	}

	// Invalid reply ID returns validation error.
	if _, err := f.daemon.ReadIndexedRegistration(f.dir, "../escape"); err == nil {
		t.Fatal("expected error for invalid reply ID")
	}

	// Daemon with nil archive works and negative-caches safely; a later archive instance
	// with a distinct registrationIdentity invalidates the nil-archive cache entry.
	noArchiveDir := t.TempDir()
	noArchiveRoot := filepath.Join(noArchiveDir, sessionsDirName)
	if err := os.MkdirAll(noArchiveRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.Chtimes(noArchiveRoot, fallbackAgedTime, fallbackAgedTime); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	dNilArch := &Daemon{dir: noArchiveDir}
	absentNoArch := "nilarchabsent"
	if _, err := dNilArch.ReadIndexedRegistration(noArchiveDir, absentNoArch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil-archive initial absent err = %v", err)
	}
	beforeNilRepeat := wsstate.FileIOCounters()
	if _, err := dNilArch.ReadIndexedRegistration(noArchiveDir, absentNoArch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil-archive repeat absent err = %v", err)
	}
	afterNilRepeat := wsstate.FileIOCounters()
	if n := registrationIO(beforeNilRepeat, afterNilRepeat, "registry.go", ""); n != 0 {
		t.Fatalf("nil-archive repeat touched registry.go: %d", n)
	}

	meta2, _ := openTestMetaStore(t, noArchiveDir)
	dWithArch := &Daemon{dir: noArchiveDir, meta: meta2}
	a2 := newSessionArchive(dWithArch)
	dWithArch.archive = a2
	if _, err := dWithArch.ReadIndexedRegistration(noArchiveDir, absentNoArch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reopened archive absent err = %v", err)
	}
	if reads := a2.registrationCatalogReads.Load(); reads != 1 {
		t.Fatalf("reopened archive did not re-query catalog after identity change: %d", reads)
	}
}

func TestRegistrationFallbackConflictAndErrors(t *testing.T) {
	t.Run("conflict_hot_wins_missing_or_corrupt_hot_isolated_between_callers", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		conflictHotID := "conflicthot02"
		conflictMissID := "conflictmiss2"
		conflictBadID := "conflictbad02"
		archProj := filepath.Join(f.dir, "archived-proj")
		hotProj := filepath.Join(f.dir, "hot-proj")

		// Conflict with hot copy present: hot wins for both callers, CatalogGet bounded to 1.
		f.putCatalogRow(t, conflictHotID, wsmeta.ArchiveConflict, archProj, "codex", true)
		hotReg := f.writeExternalReg(t, conflictHotID, hotProj, "claude", false)
		for i := 0; i < 3; i++ {
			got, err := f.daemon.ReadIndexedRegistration(f.dir, conflictHotID)
			if err != nil || !got.equal(hotReg) {
				t.Fatalf("conflict hot %d = (%+v, %v), want %+v", i, got, err, hotReg)
			}
			gotIns, err := f.daemon.registrationFallback(conflictHotID, true)
			if err != nil || !gotIns.equal(hotReg) {
				t.Fatalf("conflict hot insights %d = (%+v, %v), want %+v", i, gotIns, err, hotReg)
			}
		}

		// Conflict with missing hot registration.json: indexed returns os.ErrNotExist,
		// insights falls back to RowJSON, and never negative-caches so external hot write appears immediately.
		archMissReg := f.putCatalogRow(t, conflictMissID, wsmeta.ArchiveConflict, archProj, "codex", true)
		f.ageSessionsRoot(t)
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, conflictMissID); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("conflict missing hot indexed err = %v, want os.ErrNotExist", err)
		}
		if got, err := f.daemon.registrationFallback(conflictMissID, true); err != nil || !got.equal(archMissReg) {
			t.Fatalf("conflict missing hot insights = (%+v, %v), want %+v", got, err, archMissReg)
		}
		keyMiss := registrationFallbackKey{dir: filepath.Clean(f.dir), id: conflictMissID}
		if entry, _, ok := registrationFallbacks.get(keyMiss, f.archive); !ok || entry.negative.Identity != "" {
			t.Fatalf("conflict cached unexpected negative stamp: ok=%v entry=%+v", ok, entry)
		}
		recoveredHot := f.writeExternalReg(t, conflictMissID, hotProj, "claude", false)
		if got, err := f.daemon.ReadIndexedRegistration(f.dir, conflictMissID); err != nil || !got.equal(recoveredHot) {
			t.Fatalf("conflict after external hot write = (%+v, %v), want %+v", got, err, recoveredHot)
		}

		// Conflict with corrupt hot registration.json: indexed returns parse error, insights recovers RowJSON.
		archBadReg := f.putCatalogRow(t, conflictBadID, wsmeta.ArchiveConflict, archProj, "codex", true)
		if err := os.MkdirAll(SessionDir(f.dir, conflictBadID), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(RegistrationPath(f.dir, conflictBadID), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile corrupt: %v", err)
		}
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, conflictBadID); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("conflict corrupt hot indexed err = %v, want non-NotExist parse error", err)
		}
		if got, err := f.daemon.registrationFallback(conflictBadID, true); err != nil || !got.equal(archBadReg) {
			t.Fatalf("conflict corrupt hot insights = (%+v, %v), want %+v", got, err, archBadReg)
		}
		if reads := f.archive.registrationCatalogReads.Load(); reads != 3 {
			t.Fatalf("conflict catalog reads = %d, want 3", reads)
		}
	})

	t.Run("corrupt_hot_registration_errors_and_recovers", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		f.ageSessionsRoot(t)
		for _, archived := range []bool{false, true} {
			id := fmt.Sprintf("corrupt%v001", archived)
			if archived {
				f.putCatalogRow(t, id, wsmeta.ArchiveArchived, f.project, "claude", false)
			}
			if err := os.MkdirAll(SessionDir(f.dir, id), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(RegistrationPath(f.dir, id), []byte("{"), 0o600); err != nil {
				t.Fatalf("WriteFile corrupt: %v", err)
			}
			if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("corrupt hot (archived=%v) err = %v, want parse error", archived, err)
			}
			key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
			if entry, _, ok := registrationFallbacks.get(key, f.archive); ok && entry.negative.Identity != "" {
				t.Fatalf("corrupt hot (archived=%v) cached negative stamp", archived)
			}
			// Fixing the file on disk recovers immediately.
			want := f.writeExternalReg(t, id, f.project, "claude", false)
			if got, err := f.daemon.ReadIndexedRegistration(f.dir, id); err != nil || !got.equal(want) {
				t.Fatalf("repaired hot (archived=%v) = (%+v, %v), want %+v", archived, got, err, want)
			}
		}
	})

	t.Run("catalog_error_falls_back_to_ReadRegistration", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		hotID := "metaerrhot001"
		absentID := "metaerrabsent"
		want := register(t, f.dir, hotID, f.project, testNow)
		if err := f.meta.Close(); err != nil {
			t.Fatalf("meta.Close: %v", err)
		}

		got, err := f.daemon.ReadIndexedRegistration(f.dir, hotID)
		if err != nil || !got.equal(want) {
			t.Fatalf("catalog error hot fallback = (%+v, %v), want %+v", got, err, want)
		}
		if _, err := f.daemon.ReadIndexedRegistration(f.dir, absentID); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("catalog error absent fallback err = %v, want os.ErrNotExist", err)
		}
	})
}

func TestRegistrationFallbackReadRegistrationFreshBypass(t *testing.T) {
	t.Run("bypasses_matching_negative_cache_for_absent_and_archived", func(t *testing.T) {
		for _, archived := range []bool{false, true} {
			name := "absent"
			if archived {
				name = "archived"
			}
			t.Run(name, func(t *testing.T) {
				f := newRegistrationFallbackFixture(t, false)
				id := fmt.Sprintf("fresh%s001", name)
				if archived {
					f.putCatalogRow(t, id, wsmeta.ArchiveArchived, filepath.Join(f.dir, "arch-proj"), "codex", false)
				}
				f.ageSessionsRoot(t)

				if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("warm lookup err = %v, want os.ErrNotExist", err)
				}

				// Write hot registration externally, then pin a matching aged rootStamp in
				// registrationFallbacks (modelling coarse-mtime stamp collision) so
				// ReadIndexedRegistration still hits the negative cache while ReadRegistrationFresh bypasses it.
				want := f.writeExternalReg(t, id, f.project, "claude", false)
				f.ageSessionsRoot(t)
				rootInfo, err := os.Stat(f.sessionsRoot())
				if err != nil {
					t.Fatalf("Stat sessionsRoot: %v", err)
				}
				key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
				entry, epoch, _ := registrationFallbacks.get(key, f.archive)
				entry.negative = wsstate.DirStampOf(rootInfo)
				registrationFallbacks.store(key, f.archive, epoch, entry)

				if _, err := f.daemon.ReadIndexedRegistration(f.dir, id); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected ReadIndexedRegistration to still hit negative cache, got %v", err)
				}
				got, err := ReadRegistrationFresh(f.dir, id)
				if err != nil || !got.equal(want) {
					t.Fatalf("ReadRegistrationFresh = (%+v, %v), want %+v", got, err, want)
				}
			})
		}
	})

	t.Run("bypasses_ReadRegistration_lease_after_external_removal", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		id := "freshlease001"
		want := f.writeExternalReg(t, id, f.project, "claude", false)

		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(want) {
			t.Fatalf("initial ReadIndexedRegistration = (%+v, %v), want %+v", got, err, want)
		}
		if err := os.Remove(RegistrationPath(f.dir, id)); err != nil {
			t.Fatalf("Remove registration: %v", err)
		}
		if _, err := ReadRegistrationFresh(f.dir, id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ReadRegistrationFresh after external removal = %v, want os.ErrNotExist", err)
		}
	})
}

func TestRegistrationFallbackCacheBoundsAndEpochFencing(t *testing.T) {
	t.Run("entry_count_bound_and_lru_eviction", func(t *testing.T) {
		var c registrationFallbackCache
		a := &sessionArchive{}
		dir := "/cache/bounds-entries"

		for i := 0; i < registrationFallbackMaxEntries; i++ {
			key := registrationFallbackKey{dir: dir, id: fmt.Sprintf("sess-%04d", i)}
			_, epoch, ok := c.get(key, a)
			if ok {
				t.Fatalf("unexpected hit on %s", key.id)
			}
			c.store(key, a, epoch, registrationFallbackEntry{location: wsmeta.ArchiveArchived})
		}
		if len(c.entries) != registrationFallbackMaxEntries {
			t.Fatalf("entries len = %d, want %d", len(c.entries), registrationFallbackMaxEntries)
		}

		// Touch sess-0000 so sess-0001 becomes the LRU victim.
		hotKey := registrationFallbackKey{dir: dir, id: "sess-0000"}
		if _, _, ok := c.get(hotKey, a); !ok {
			t.Fatal("expected sess-0000 to be cached before overflow")
		}

		for i := 0; i < 2; i++ {
			extraKey := registrationFallbackKey{dir: dir, id: fmt.Sprintf("extra-%d", i)}
			_, epoch, _ := c.get(extraKey, a)
			c.store(extraKey, a, epoch, registrationFallbackEntry{location: wsmeta.ArchiveArchived})
		}
		if len(c.entries) != registrationFallbackMaxEntries {
			t.Fatalf("post-overflow entries len = %d, want %d", len(c.entries), registrationFallbackMaxEntries)
		}
		if _, _, ok := c.get(hotKey, a); !ok {
			t.Fatal("recently-used sess-0000 was evicted instead of LRU tail")
		}
		for _, victim := range []string{"sess-0001", "sess-0002"} {
			if _, _, ok := c.get(registrationFallbackKey{dir: dir, id: victim}, a); ok {
				t.Fatalf("expected LRU victim %s to be evicted", victim)
			}
		}
	})

	t.Run("byte_budget_bound_and_oversized_entry_rejection", func(t *testing.T) {
		var c registrationFallbackCache
		a := &sessionArchive{}
		dir := "/cache/bounds-bytes"
		chunk := make([]byte, 1<<20) // 1 MiB cap per entry

		for i := 0; i < 10; i++ {
			key := registrationFallbackKey{dir: dir, id: fmt.Sprintf("big-%02d", i)}
			_, epoch, _ := c.get(key, a)
			c.store(key, a, epoch, registrationFallbackEntry{
				location: wsmeta.ArchiveArchived,
				rowJSON:  chunk,
			})
		}
		if c.bytes > registrationFallbackMaxBytes {
			t.Fatalf("cache bytes = %d, exceeds max %d", c.bytes, registrationFallbackMaxBytes)
		}
		if len(c.entries) >= 10 {
			t.Fatalf("expected byte eviction to cap entries below 10, got %d", len(c.entries))
		}
		if _, _, ok := c.get(registrationFallbackKey{dir: dir, id: "big-00"}, a); ok {
			t.Fatal("oldest 1 MiB entry big-00 should have been evicted")
		}
		newestKey := registrationFallbackKey{dir: dir, id: "big-09"}
		if _, _, ok := c.get(newestKey, a); !ok {
			t.Fatal("newest 1 MiB entry big-09 should remain cached")
		}

		// Updating an existing entry adjusts c.bytes accurately.
		prevBytes := c.bytes
		_, epoch, ok := c.get(newestKey, a)
		if !ok {
			t.Fatal("missing big-09")
		}
		c.store(newestKey, a, epoch, registrationFallbackEntry{location: wsmeta.ArchiveArchived})
		if c.bytes >= prevBytes {
			t.Fatalf("shrinking entry did not reduce c.bytes: before=%d after=%d", prevBytes, c.bytes)
		}

		// Oversized entry deletes existing key and is not retained.
		oversized := make([]byte, registrationFallbackMaxBytes+1)
		_, epoch, _ = c.get(newestKey, a)
		c.store(newestKey, a, epoch, registrationFallbackEntry{
			location: wsmeta.ArchiveArchived,
			rowJSON:  oversized,
		})
		if _, _, ok := c.get(newestKey, a); ok {
			t.Fatal("oversized entry was cached")
		}
		if c.bytes > registrationFallbackMaxBytes {
			t.Fatalf("cache bytes exceeded after oversized store: %d", c.bytes)
		}
	})

	t.Run("epoch_fencing_rejects_stale_stores_across_invalidations", func(t *testing.T) {
		var c registrationFallbackCache
		a := &sessionArchive{}
		dir := "/cache/epoch"
		key := registrationFallbackKey{dir: dir, id: "target000001"}

		// Same-key invalidation bumps epoch and fences pre-invalidation store.
		_, epoch0, ok := c.get(key, a)
		if ok {
			t.Fatal("unexpected initial hit")
		}
		c.invalidate(dir, key.id)
		c.store(key, a, epoch0, registrationFallbackEntry{location: wsmeta.ArchiveArchived})
		if _, _, ok := c.get(key, a); ok {
			t.Fatal("stale store survived same-key invalidation epoch fence")
		}

		// Cross-key invalidation also bumps epoch and fences pre-invalidation store.
		_, epoch1, ok := c.get(key, a)
		if ok {
			t.Fatal("unexpected hit after fence")
		}
		c.invalidate(dir, "other0000001")
		c.store(key, a, epoch1, registrationFallbackEntry{location: wsmeta.ArchiveArchived})
		if _, _, ok := c.get(key, a); ok {
			t.Fatal("stale store survived cross-key invalidation epoch fence")
		}

		// Current epoch store succeeds.
		_, epoch2, _ := c.get(key, a)
		c.store(key, a, epoch2, registrationFallbackEntry{location: wsmeta.ArchiveArchived})
		if got, _, ok := c.get(key, a); !ok || got.location != wsmeta.ArchiveArchived {
			t.Fatalf("fresh epoch store = (%+v, %v), want ArchiveArchived hit", got, ok)
		}

		// Distinct archive identity fences stale archive instances on the same cache/dir.
		aOther := &sessionArchive{}
		if _, _, ok := c.get(key, aOther); ok {
			t.Fatal("different archive instance hit previous instance's entry")
		}
	})

	t.Run("global_epoch_fencing_with_notifyRegistration", func(t *testing.T) {
		f := newRegistrationFallbackFixture(t, false)
		f.ageSessionsRoot(t)
		id := "globalepoch01"
		key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}

		// Capture pre-notification epoch as an in-flight reader would before CatalogGet.
		_, staleEpoch, _ := registrationFallbacks.get(key, f.archive)
		want := register(t, f.dir, id, f.project, testNow) // calls notifyRegistration -> bumps epoch

		// In-flight reader finishes and tries to store stale ArchiveArchived entry with staleEpoch.
		registrationFallbacks.store(key, f.archive, staleEpoch, registrationFallbackEntry{
			location: wsmeta.ArchiveArchived,
		})
		if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
			t.Fatal("global stale store bypassed notifyRegistration epoch fence")
		}
		got, err := f.daemon.ReadIndexedRegistration(f.dir, id)
		if err != nil || !got.equal(want) {
			t.Fatalf("after fenced store = (%+v, %v), want %+v", got, err, want)
		}
	})
}

func TestRegistrationFallbackArchiveRepairInvalidatesAndFences(t *testing.T) {
	f := newRegistrationFallbackFixture(t, false)
	f.ageSessionsRoot(t)
	ctx := context.Background()

	id := "orphanrepair1"
	wantReg := Registration{
		SchemaVersion: registrationSchemaVersion,
		ReplyID:       id,
		Project:       filepath.Join(f.dir, "orphan-proj"),
		Harness:       "codex",
		Agent:         true,
		RegisteredAt:  stampFor(testNow),
		HeartbeatAt:   stampFor(testNow),
	}
	coldDir := ArchivedSessionDir(f.dir, "20261211", id)
	if err := os.MkdirAll(coldDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", coldDir, err)
	}
	raw, err := json.Marshal(wantReg)
	if err != nil {
		t.Fatalf("marshal registration: %v", err)
	}
	if err := os.WriteFile(filepath.Join(coldDir, registrationFileName), raw, 0o600); err != nil {
		t.Fatalf("WriteFile(registration): %v", err)
	}

	// Warm the missing-ID fallback cache (both catalog miss and aged negative DirStamp).
	if _, err := f.daemon.registrationFallback(id, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-repair insights lookup err = %v, want os.ErrNotExist", err)
	}
	if _, err := f.daemon.registrationFallback(id, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("warm missing insights lookup err = %v, want os.ErrNotExist", err)
	}
	if got := f.archive.registrationCatalogReads.Load(); got != 1 {
		t.Fatalf("warm missing catalog reads = %d, want 1", got)
	}

	key := registrationFallbackKey{dir: filepath.Clean(f.dir), id: id}
	preEntry, preRepairEpoch, cached := registrationFallbacks.get(key, f.archive)
	if !cached || preEntry.location != "" || preEntry.negative.Identity == "" {
		t.Fatalf("pre-repair cache = (%+v, cached=%v), want catalog miss with negative stamp", preEntry, cached)
	}

	if err := f.meta.RequestArchiveRepair(ctx); err != nil {
		t.Fatalf("RequestArchiveRepair: %v", err)
	}

	var hookCalls atomic.Int32
	hook := func() {
		hookCalls.Add(1)
		if _, err := f.daemon.registrationFallback(id, true); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("in-flight repair insights lookup err = %v, want os.ErrNotExist", err)
		}
		if entry, _, ok := registrationFallbacks.get(key, f.archive); !ok || entry.location != "" || entry.negative.Identity == "" {
			t.Errorf("in-flight repair cache = (%+v, cached=%v), want negative cache entry before PutArchiveRepair", entry, ok)
		}
	}
	prevHook := archiveRepairBeforePutHook.Swap(&hook)
	t.Cleanup(func() {
		archiveRepairBeforePutHook.Store(prevHook)
	})

	if err := f.archive.repairStep(ctx); err != nil {
		t.Fatalf("repairStep: %v", err)
	}
	if got := hookCalls.Load(); got != 1 {
		t.Fatalf("archiveRepairBeforePutHook calls = %d, want 1", got)
	}
	if entry, _, ok := registrationFallbacks.get(key, f.archive); ok {
		t.Fatalf("stale negative entry survived archive repair: %+v", entry)
	}

	// Pre-repair epoch must be fenced and unable to repopulate the cache.
	registrationFallbacks.store(key, f.archive, preRepairEpoch, preEntry)
	if _, _, ok := registrationFallbacks.get(key, f.archive); ok {
		t.Fatal("pre-repair epoch store bypassed archive repair invalidation")
	}

	// Insights lookup now hydrates from the repaired catalog row.
	gotReg, err := f.daemon.registrationFallback(id, true)
	if err != nil || !gotReg.equal(wantReg) {
		t.Fatalf("post-repair insights lookup = (%+v, %v), want %+v", gotReg, err, wantReg)
	}
	if got := f.archive.registrationCatalogReads.Load(); got != 2 {
		t.Fatalf("post-repair catalog reads = %d, want 2", got)
	}
}
