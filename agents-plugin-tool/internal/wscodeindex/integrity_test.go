package wscodeindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
)

// The integrity tests drive the races between writers that share one clone
// store through the write-stage hook, the sweep, and a second manager, so each
// interleaving is fixed by a causal point instead of timing.

func orphanMappings(t *testing.T, db *sql.DB) int {
	t.Helper()
	return countRows(t, db, `SELECT count(*) FROM worktree_files WHERE worktree_id NOT IN (SELECT id FROM worktrees)`)
}

func mappedPaths(t *testing.T, db *sql.DB, id int64) []string {
	t.Helper()
	rows, err := db.Query(`SELECT path FROM worktree_files WHERE worktree_id = ? ORDER BY path`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// pruneRoot sweeps root out of the store the way GC handles a removed
// worktree, in one-row batches.
func pruneRoot(t *testing.T, db *sql.DB, root string) {
	t.Helper()
	sweepAll(t, db, []string{"/w/live"}, gcLimits{rows: 1, blobs: gcBatchBlobs}, 200)
	if countRows(t, db, `SELECT count(*) FROM worktrees WHERE root = ?`, root) != 0 {
		t.Fatalf("%s survived the sweep", root)
	}
}

// registerReusing registers root with a complete one-path mapping and
// requires that SQLite handed it the freed id.
func registerReusing(t *testing.T, db *sql.DB, root string, freed int64) worktreeRef {
	t.Helper()
	if _, err := db.Exec(registerWorktreeSQL, root, newRevision(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE worktrees SET head_oid = 'other-head' WHERE root = ?`, root); err != nil {
		t.Fatal(err)
	}
	ref := currentRef(t, db, root)
	if ref.id != freed {
		t.Fatalf("precondition: %s got id %d, not the freed id %d", root, ref.id, freed)
	}
	seedBlob(t, db, "keep", "go", sym(kindFn, "Keep", "Keep", "func Keep()", 1, 1, tierConfirmed))
	mapPath(t, db, ref.id, "keep.go", "keep", "go", false)
	return ref
}

func TestIntegrityStaleWriterAfterPruneAndRowidReuse(t *testing.T) {
	for _, tc := range []struct {
		stage string
		reuse bool
	}{
		{writeStageBatch, true},
		{writeStageBatch, false},
		{writeStageFinish, true},
		{writeStageFinish, false},
	} {
		t.Run(fmt.Sprintf("%s/reuse=%v", tc.stage, tc.reuse), func(t *testing.T) {
			useFakeClock(t)
			h := newSnapshotHarness(t, "go")
			repo := newGitRepo(t, map[string]string{
				"a.go": "package a\n\nfunc Alpha() {}\n",
				"b.go": "package a\n\nfunc Beta() {}\n",
			})
			var (
				victim int64
				other  worktreeRef
				fired  []string
			)
			// A cold refresh commits a parse batch, then finish. Between
			// its attach and the hooked write, GC prunes the worktree and,
			// with reuse, another root takes the freed row id.
			ctx := withWriteHook(context.Background(), func(stage string) {
				fired = append(fired, stage)
				if stage != tc.stage {
					return
				}
				if err := h.db.QueryRow(`SELECT id FROM worktrees WHERE root = ?`, repo.root).Scan(&victim); err != nil {
					t.Errorf("victim id: %v", err)
					return
				}
				pruneRoot(t, h.db, repo.root)
				if tc.reuse {
					other = registerReusing(t, h.db, "/w/other", victim)
				}
			})
			_, err := refresh(ctx, h.db, h.loader, h.slots, h.opts(repo), nil)
			if !errors.Is(err, errWorktreeChanged) {
				t.Fatalf("stale refresh after %v: %v", fired, err)
			}
			if fired[len(fired)-1] != tc.stage {
				t.Fatalf("write stages %v did not stop at %s", fired, tc.stage)
			}
			if n := orphanMappings(t, h.db); n != 0 {
				t.Fatalf("%d orphan mappings", n)
			}
			if tc.reuse {
				if got := currentRef(t, h.db, other.root); got != other {
					t.Fatalf("stale writer changed the reusing row: %+v, want %+v", got, other)
				}
				assertStrings(t, "reusing mapping", mappedPaths(t, h.db, other.id), "keep.go")
			} else if n := countRows(t, h.db, `SELECT count(*) FROM worktree_files`); n != 0 {
				t.Fatalf("stale writer left %d mappings", n)
			}

			// The next refresh registers the worktree again and indexes it.
			h.refresh(repo, nil)
			assertStrings(t, "recovered", h.names(repo.root, "Alpha|Beta"), "a.go:Alpha", "b.go:Beta")
			if tc.reuse {
				assertStrings(t, "other", h.names(other.root, "Keep|Alpha"), "keep.go:Keep")
			}
		})
	}
}

func TestIntegrityQueryChecksRevisionIdAndMarker(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "F", "F", "func F()", 1, 1, tierConfirmed))
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	ref := currentRef(t, db, "/w/a")
	if res, err := search(context.Background(), db, ref, Query{Pattern: "F"}); err != nil || res.Confirmed != 1 {
		t.Fatalf("current ref: %+v, %v", res, err)
	}
	stale := func(what string) {
		t.Helper()
		res, err := search(context.Background(), db, ref, Query{Pattern: "F"})
		if !errors.Is(err, errWorktreeChanged) || len(res.Rows) != 0 {
			t.Fatalf("%s: %+v, %v", what, res, err)
		}
	}
	for _, c := range []struct{ name, sql string }{
		{"partial marker", `UPDATE worktrees SET head_oid = NULL`},
		{"other marker", `UPDATE worktrees SET head_oid = 'head1'`},
		{"new revision", `UPDATE worktrees SET revision = 'peer'`},
	} {
		if _, err := db.Exec(c.sql); err != nil {
			t.Fatal(err)
		}
		stale(c.name)
		if _, err := db.Exec(`UPDATE worktrees SET head_oid = ?, revision = ? WHERE id = ?`, ref.marker, ref.revision, ref.id); err != nil {
			t.Fatal(err)
		}
	}
	// A pruned row whose id another root reuses, and the same root
	// registered again, both differ from ref.
	pruneRoot(t, db, "/w/a")
	registerReusing(t, db, "/w/b", ref.id)
	stale("id reused by another root")
	if _, err := db.Exec(registerWorktreeSQL, "/w/a", newRevision(), 1); err != nil {
		t.Fatal(err)
	}
	stale("root registered again")
}

type rowState struct {
	revision string
	head     sql.NullString
}

func worktreeStates(t *testing.T, db *sql.DB) (map[int64]rowState, map[int64]int) {
	t.Helper()
	states, counts := map[int64]rowState{}, map[int64]int{}
	rows, err := db.Query(`SELECT id, revision, head_oid FROM worktrees`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var st rowState
		if err := rows.Scan(&id, &st.revision, &st.head); err != nil {
			t.Fatal(err)
		}
		states[id] = st
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		t.Fatal(err)
	}
	rows, err = db.Query(`SELECT worktree_id, count(*) FROM worktree_files GROUP BY worktree_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		counts[id] = n
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		t.Fatal(err)
	}
	return states, counts
}

func TestIntegritySweepInvalidatesEveryBatch(t *testing.T) {
	db := openTestStore(t)
	dead, live := seedWorktree(t, db, "/w/dead"), seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "F", "F", "", 1, 1, tierConfirmed))
	for i := 0; i < 4; i++ {
		mapPath(t, db, dead, fmt.Sprintf("f%d.go", i), "o1", "go", false)
	}
	stale := "gotreesitter@v0.0.1+extractor-v0+go"
	seedRawBlob(t, db, "o2", stale, sym(kindFn, "Old", "Old", "", 1, 1, tierConfirmed))
	for i := 0; i < 3; i++ {
		if _, err := db.Exec(`INSERT INTO worktree_files VALUES (?, ?, 'o2', ?, 0)`, live, fmt.Sprintf("old%d.go", i), stale); err != nil {
			t.Fatal(err)
		}
	}
	// Every batch that deletes some mappings of a worktree gives it a new
	// revision and clears its marker, so a writer that attached between two
	// batches cannot claim the row and complete a partly pruned mapping.
	partial := 0
	for batch := 1; ; batch++ {
		beforeStates, beforeCounts := worktreeStates(t, db)
		more, err := sweepBatch(context.Background(), db, []string{"/w/a"}, gcLimits{rows: 2, blobs: gcBatchBlobs})
		if err != nil {
			t.Fatal(err)
		}
		afterStates, afterCounts := worktreeStates(t, db)
		for id, n := range beforeCounts {
			st, kept := afterStates[id]
			if afterCounts[id] >= n || !kept {
				continue
			}
			if afterCounts[id] > 0 {
				partial++
			}
			if st.revision == beforeStates[id].revision || st.head.Valid {
				t.Fatalf("batch %d deleted %d mappings of worktree %d but left %+v", batch, n-afterCounts[id], id, st)
			}
		}
		if !more {
			break
		}
		if batch > 50 {
			t.Fatal("sweep did not finish")
		}
	}
	if partial < 2 {
		t.Fatalf("only %d partial batches; the limits no longer split the prune", partial)
	}
	if countRows(t, db, `SELECT count(*) FROM worktree_files`) != 0 || orphanMappings(t, db) != 0 {
		t.Fatal("sweep left mappings")
	}
	if countRows(t, db, `SELECT count(*) FROM worktrees WHERE id = ?`, dead) != 0 {
		t.Fatal("pruned worktree row survived")
	}
}

// peerManager is a second manager over h's clone store with its own handle,
// as another process sharing the clone would have.
func peerManager(t *testing.T) *Manager {
	t.Helper()
	l, _ := newTestLoader(t, "go")
	m := newManager(managerConfig{loader: l, gcInterval: -1})
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func TestIntegrityPeerPartialRefreshInvalidatesWarmSnapshot(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	peer := peerManager(t)
	repo := newGitRepo(t, map[string]string{
		"a.go":    "package a\n\nfunc Alpha() {}\n",
		"gone.go": "package a\n\nfunc Gone() {}\n",
	})
	opts := h.opts(repo)
	assertStrings(t, "initial", rowNames(h.search(opts, "Alpha|Gone|Dirty")), "a.go:Alpha", "gone.go:Gone")
	warm := h.clone(h.shared).snapshot(repo.root)

	// The peer commits its parse batch (new dirty.go) and is stopped
	// before finish unmaps the deleted gone.go: a partial mapping with a
	// NULL marker.
	repo.write("dirty.go", "package a\n\nfunc Dirty() {}\n")
	repo.remove("gone.go")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stages []string
	ctx = withWriteHook(ctx, func(stage string) {
		stages = append(stages, stage)
		if stage == writeStageFinish {
			cancel()
		}
	})
	if _, err := peer.Search(ctx, opts, Query{Pattern: "Alpha"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("peer refresh: %v", err)
	}
	assertStrings(t, "peer stages", stages, writeStageBatch, writeStageFinish)

	// Within the TTL the snapshot is warm, but its revision is gone: the
	// search lists the tree again instead of answering from the partial
	// mapping.
	assertStrings(t, "after peer", rowNames(h.search(opts, "Alpha|Gone|Dirty")), "a.go:Alpha", "dirty.go:Dirty")
	fresh := h.clone(h.shared).snapshot(repo.root)
	if fresh == warm || fresh.invalid {
		t.Fatalf("snapshot not replaced: reused=%v invalid=%v", fresh == warm, fresh.invalid)
	}
	if got := currentRef(t, h.clone(h.shared).db, repo.root); got != fresh.ref() {
		t.Fatalf("store %+v, snapshot %+v", got, fresh.ref())
	}
}

func TestIntegrityPeerRewriteForcesFullRestore(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	peer := peerManager(t)
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	opts := h.opts(repo)
	assertStrings(t, "initial", rowNames(h.search(opts, "Alpha|Dirty")), "a.go:Alpha")

	// Only the peer sees a.go dirty, so this manager's overlay never lists
	// it; after the revert, an incremental refresh would keep the peer's
	// dirty mapping.
	repo.write("a.go", "package a\n\nfunc Dirty() {}\n")
	if _, err := peer.Search(context.Background(), opts, Query{Pattern: "Dirty"}); err != nil {
		t.Fatal(err)
	}
	repo.git("checkout", "--", "a.go")
	clock.advance(snapshotTTL)
	assertStrings(t, "restored", rowNames(h.search(opts, "Alpha|Dirty")), "a.go:Alpha")
	if n := countRows(t, h.clone(h.shared).db, `SELECT count(*) FROM worktree_files WHERE dirty = 1`); n != 0 {
		t.Fatalf("%d dirty mappings left", n)
	}
}

func TestIntegrityRetriesAreBounded(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	// A peer that changes the row before every write of this manager.
	repo.write("dirty.go", "package a\n\nfunc Dirty() {}\n")
	clock.advance(snapshotTTL)
	db := h.clone(h.shared).db
	writes := 0
	ctx := withWriteHook(context.Background(), func(string) {
		writes++
		if _, err := db.Exec(`UPDATE worktrees SET revision = ?`, newRevision()); err != nil {
			t.Errorf("peer write: %v", err)
		}
	})
	res, err := h.m.Search(ctx, opts, Query{Pattern: "Alpha|Dirty"})
	if !errors.Is(err, errWorktreeChanged) || len(res.Rows) != 0 {
		t.Fatalf("contended search: %+v, %v", res, err)
	}
	if writes != maxSearchAttempts {
		t.Fatalf("%d write attempts, want %d", writes, maxSearchAttempts)
	}
	if h.clone(h.shared).snapshot(repo.root) != nil {
		t.Fatal("a failed refresh kept the snapshot")
	}
	assertStrings(t, "uncontended", rowNames(h.search(opts, "Alpha|Dirty")), "a.go:Alpha", "dirty.go:Dirty")
}
