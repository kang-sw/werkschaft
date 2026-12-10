package wsdostate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func provenanceStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCommitProvenanceMigrationAndLookup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	p := wsprovenance.Commit{Harness: "codex", Model: "first", Provider: "p", Effort: "high", Tier: "small", Playbook: "implementer", WT: "wt", ReplyID: "reply", Branch: "branch", Kind: "commit", CreatedAt: "now"}
	for _, model := range []string{"first", "latest"} {
		p.Model = model
		if err := s.RecordCommitProvenance(ctx, "sha", p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.LookupCommitProvenance(ctx, []string{"sha", "missing", "sha", ""})
	if err != nil || len(got) != 1 || got["sha"] != p {
		t.Fatalf("%+v %v", got, err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM commit_provenance").Scan(&count); err != nil || count != 1 {
		t.Fatalf("count %d: %v", count, err)
	}
	got, err = s.LookupCommitProvenance(ctx, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	s.Close()
	// Reopen a populated v1 database (T0: no schema version boundary).
	s = provenanceStore(t, dir)
	got, err = ReadCommitProvenance(ctx, nil, dir, []string{"sha"})
	if err != nil || got["sha"] != p {
		t.Fatalf("%v %v", got, err)
	}
	if _, err = s.db.Exec("DROP TABLE commit_provenance"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	got, err = ReadCommitProvenance(ctx, nil, dir, []string{"sha"})
	if err != nil || len(got) != 0 {
		t.Fatalf("legacy read: %v %v", got, err)
	}
	s = provenanceStore(t, dir)
	var version string
	if err = s.db.QueryRow("SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version != "1" {
		t.Fatalf("version %s: %v", version, err)
	}
	if err = s.RecordCommitProvenance(ctx, "new", p); err != nil {
		t.Fatal(err)
	}
}

func TestReadCommitProvenanceNoCreationAndReuse(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "absent")
	for _, shas := range [][]string{nil, {"sha"}} {
		got, err := ReadCommitProvenance(ctx, nil, dir, shas)
		if err != nil || len(got) != 0 {
			t.Fatalf("%v %v", got, err)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created directory: %v", err)
	}
	r := NewDoStateStores(Options{})
	defer r.Close()
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordCommitProvenance(ctx, "sha", wsprovenance.Commit{Model: "held"}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCommitProvenance(ctx, r, dir, []string{"sha"})
	if err != nil || got["sha"].Model != "held" {
		t.Fatalf("%v %v", got, err)
	}
}

func holdProvenanceWriter(t *testing.T, path string) func() {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN IMMEDIATE"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Exec returning establishes the lock before the competing operation starts.
	release := func() { db.Exec("ROLLBACK"); db.Close() }
	t.Cleanup(release)
	return release
}

// Completion under a held lock proves one bounded attempt, rather than eventual
// success after release. The helper budget includes a generous CI-scaled margin.
func boundedProvenanceCall(t *testing.T, release func(), fn func() error) error {
	t.Helper()
	defer release() // Release on a failed wait before caller defers close the registry.
	done := make(chan struct{})
	var err error
	go func() { defer close(done); err = fn() }()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "provenance call joined", done) })
	wstestutil.WaitFor(t, CommitProvenanceBusyTimeout+2*time.Second, "bounded provenance completion", func() (bool, string) {
		select {
		case <-done:
			return true, "completed"
		default:
			return false, "lock still held"
		}
	})
	return err
}

func TestCommitProvenanceBoundedContention(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	release := holdProvenanceWriter(t, s.Path())
	err := boundedProvenanceCall(t, release, func() error { return s.RecordCommitProvenance(ctx, "blocked", wsprovenance.Commit{}) })
	if err == nil || !isSQLiteBusyOrLocked(err) {
		t.Fatalf("want busy: %v", err)
	}
	release()
	got, err := s.LookupCommitProvenance(ctx, []string{"blocked"})
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	var timeout int
	if err = s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("timeout %d: %v", timeout, err)
	}
}

func TestCommitProvenanceBoundedOpen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	s.Close()
	release := holdProvenanceWriter(t, filepath.Join(dir, DBName))
	r := NewDoStateStores(Options{})
	defer r.Close()
	err := boundedProvenanceCall(t, release, func() error { _, err := r.GetOrOpenBounded(ctx, dir); return err })
	if err == nil {
		t.Fatal("contended open succeeded")
	}
	if r.Existing(dir) != nil {
		t.Fatal("failed store registered")
	}
	release()
	opened, err := r.GetOrOpenBounded(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.GetOrOpenBounded(ctx, dir)
	if err != nil || opened != again || r.Existing(dir) != opened {
		t.Fatal("registry reuse failed")
	}
	var timeout int
	if err = opened.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatal(fmt.Sprint(timeout, err))
	}
}

func TestCommitProvenanceRejectedWrites(t *testing.T) {
	ctx := context.Background()
	s := provenanceStore(t, t.TempDir())
	if err := s.RecordCommitProvenance(ctx, "", wsprovenance.Commit{}); err == nil {
		t.Fatal("empty SHA accepted")
	}
	ro, err := OpenReadOnly(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err = ro.RecordCommitProvenance(ctx, "sha", wsprovenance.Commit{}); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
	s.Close()
	if err = s.RecordCommitProvenance(ctx, "sha", wsprovenance.Commit{}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
