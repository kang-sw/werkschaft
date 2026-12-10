package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func createRetiredPiArchives(t *testing.T, session, archive string) {
	t.Helper()
	for _, suffix := range []string{"", stagedPiHistorySuffix, previousPiHistorySuffix} {
		if err := os.CopyFS(archive+suffix, os.DirFS(session)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetiredPiPurgePersistsBeforeRemovingArchivePaths(t *testing.T) {
	t.Parallel()
	for _, suffixes := range [][]string{{"", stagedPiHistorySuffix, previousPiHistorySuffix}, {stagedPiHistorySuffix}, {previousPiHistorySuffix}} {
		t.Run("paths="+suffixes[0], func(t *testing.T) {
			dir, checkout := t.TempDir(), t.TempDir()
			const id = "purgepaths"
			archive := filepath.Join(dir, retiredPiHistoryDir, id)
			for _, suffix := range suffixes {
				if err := os.MkdirAll(archive+suffix, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var r *Runner
			removals := 0
			r = NewRunner(Options{Dir: dir, removeRetiredPiArchive: func(path string) error {
				pending, err := r.piPurgeStore.RetiredPiPurges(context.Background())
				if err != nil || pending[id] != checkout {
					t.Fatalf("delete before durable intent: %v, %v", pending, err)
				}
				removals++
				return os.RemoveAll(path)
			}})
			t.Cleanup(r.Close)
			r.Start(nil)
			if r.piPurges != nil {
				t.Fatal("startup loaded purge intents")
			}
			r.CompleteWorktreeHistoryPurge(checkout)
			if r.piPurges != nil {
				t.Fatal("completion loaded unused purge intents")
			}
			// A previous load error is retried on the next purge.
			r.piPurgeLoadErr = errors.New("previous load failed")
			if err := r.PrepareWorktreeHistoryPurge(checkout, map[string]bool{id: true, "noarchive": true}); err != nil {
				t.Fatal(err)
			}
			if removals != 3 {
				t.Fatalf("removed %d paths, want 3", removals)
			}
			pending, err := r.piPurgeStore.RetiredPiPurges(context.Background())
			if err != nil || len(pending) != 1 || pending[id] != checkout {
				t.Fatalf("pending=%v, %v", pending, err)
			}
			for _, suffix := range []string{"", stagedPiHistorySuffix, previousPiHistorySuffix} {
				assertNotExist(t, archive+suffix)
			}
			r.CompleteWorktreeHistoryPurge(t.TempDir())
			if len(r.piPurges) != 1 {
				t.Fatal("another checkout completed the intent")
			}
			r.CompleteWorktreeHistoryPurge(checkout)
			pending, err = r.piPurgeStore.RetiredPiPurges(context.Background())
			if err != nil || len(pending) != 0 {
				t.Fatalf("finished purges=%v, %v", pending, err)
			}
		})
	}
}

func TestRetiredPiPurgeInspectionFailureDeletesNothing(t *testing.T) {
	t.Parallel()
	dir, checkout := t.TempDir(), t.TempDir()
	archive := filepath.Join(dir, retiredPiHistoryDir, "existing")
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	removed := false
	r := NewRunner(Options{Dir: dir, removeRetiredPiArchive: func(string) error { removed = true; return nil }})
	t.Cleanup(r.Close)
	r.Start(nil)
	// An invalid path forces a non-absence Lstat error on every platform.
	if err := r.PrepareWorktreeHistoryPurge(checkout, map[string]bool{"existing": true, "invalid\x00": true}); err == nil {
		t.Fatal("inspection error was ignored")
	}
	if removed {
		t.Fatal("purge deleted archives after an inspection error")
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatal(err)
	}
}

func TestRetiredPiPurgeNoArchiveRecordsNoIntent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	session := wsdashboard.SessionDir(dir, "withoutarchive")
	if err := writeRecord(session, Record{ReplyID: "withoutarchive", Backend: BackendPi, Lead: true, ClosedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir})
	t.Cleanup(r.Close)
	r.Start(nil)
	if err := r.PrepareWorktreeHistoryPurge(t.TempDir(), map[string]bool{"withoutarchive": true}); err != nil {
		t.Fatal(err)
	}
	pending, err := r.piPurgeStore.RetiredPiPurges(context.Background())
	if err != nil || len(pending) != 0 {
		t.Fatalf("no archive purges=%v, %v", pending, err)
	}
}
