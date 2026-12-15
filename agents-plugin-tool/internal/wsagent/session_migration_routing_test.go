package wsagent

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSessionMetaRedirectProjectionSkipsColdRows(t *testing.T) {
	t.Parallel()
	h := startRedirectCacheRunner(t, 0)
	r := h.runner
	putMoveTombstone(t, r.meta, "row0", "target")
	for pass := 0; pass < 2; pass++ {
		for i := 0; i < 2*sessionRedirectCacheCap; i++ {
			id := fmt.Sprintf("row%d", i)
			if _, ok := r.SessionMeta(id); ok {
				t.Fatalf("unexpected resident metadata for %s", id)
			}
			if _, ok := r.MailRedirect(id); ok {
				t.Fatalf("unexpected resident redirect for %s", id)
			}
		}
	}
	if n := r.sessionRedirectColdReads.Load(); n != 0 {
		t.Fatalf("projection issued %d cold lookups", n)
	}
	assertRedirect(t, r, "row0", "target")
	if meta, ok := r.SessionMeta("row0"); !ok || meta.RedirectTo != "target" || r.sessionRedirectColdReads.Load() != 1 {
		t.Fatal("delivery did not warm the bounded projection with one read")
	}
}

func TestSessionRedirectSingleKeyReadFailureRetries(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	store, _ := openCutoverTestMeta(t, h.dir)
	const src, dst = "coldsrc", "colddst"
	putMoveTombstone(t, store, src, dst)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(h.dir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE session_redirects SET retired_at = 'broken' WHERE source_reply_id = ?", src); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	if _, _, err := r.LookupMailRedirect(src); err == nil {
		t.Fatal("read failure admitted delivery")
	}
	if !r.RetiredByMove(src) || !isConflict(r.retiredByMoveError(src, nil)) {
		t.Fatal("read failure admitted revival")
	}
	if _, cached := r.sessionRedirectCache.get(src); cached {
		t.Fatal("cached failed read")
	}
	putMoveTombstone(t, r.meta, src, dst)
	assertRedirect(t, r, src, dst)
	assertMoveRetiredConflict(t, "recovered", r.retiredByMoveError(src, nil), dst)
}

func TestSessionMigrationRoutingFailedRollbackWakesAndRefusesBoth(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{})
	r.fenceMigrationDestination("dst")
	r.fenceMigrationSource("src")
	_, done, err := r.LookupMailRedirect("src")
	if err != nil || done == nil {
		t.Fatalf("pending lookup = %v, %v", done, err)
	}
	r.deferMigrationRecovery("src", "dst")
	r.finishMigrationRouting("src", "dst", false)
	wstestutil.WaitSignal(t, "failed reversal settled", done)
	for _, id := range []string{"src", "dst"} {
		if _, wait, err := r.LookupMailRedirect(id); err == nil || wait != nil {
			t.Fatalf("unresolved %s = wait %v, err %v", id, wait, err)
		}
	}
}
