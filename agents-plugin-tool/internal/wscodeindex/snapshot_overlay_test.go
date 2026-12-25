package wscodeindex

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// writeAged writes n files named by format with one body and an mtime well
// outside racyWindow, so a refresh may trust their fingerprints.
func writeAged(t *testing.T, r *gitRepo, format string, n int, body string) []string {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	paths := make([]string, 0, n)
	for i := 0; i < n; i++ {
		p := fmt.Sprintf(format, i)
		r.write(p, body)
		if err := os.Chtimes(filepath.Join(r.root, filepath.FromSlash(p)), old, old); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

// sentinelRefresh plants a mapping row outside every overlay, refreshes
// after the TTL, and reports whether the refresh was incremental: only a
// full listing drops the row.
func sentinelRefresh(h *snapshotHarness, clock *fakeClock, r *gitRepo, prev *snapshot, oid string) (*snapshot, bool) {
	h.t.Helper()
	if _, err := h.db.Exec(mapFileSQL, prev.worktreeID, "zz_sentinel.go", oid, parserVersion("go"), 0); err != nil {
		h.t.Fatal(err)
	}
	clock.advance(snapshotTTL)
	s := h.refresh(r, prev)
	m := h.mapping(r.root)
	_, incremental := m["zz_sentinel.go"]
	if incremental {
		if _, err := h.db.Exec(unmapFileSQL, s.worktreeID, "zz_sentinel.go"); err != nil {
			h.t.Fatal(err)
		}
	}
	return s, incremental
}

func TestSnapshotOverlaySteadyOverlapStaysIncremental(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	const n = maxOverlayPaths/2 + 64
	dirty := writeAged(t, repo, "gen/f%04d.go", n, "package gen\n\nfunc Gen() {}\n")

	s1 := h.refresh(repo, nil)
	if !s1.overlayComplete || len(s1.overlay) != n {
		t.Fatalf("first overlay: complete=%v len=%d, want complete len %d", s1.overlayComplete, len(s1.overlay), n)
	}
	assertStrings(t, "first opens", h.opener.take(repo.root), dirty...)
	want := h.mapping(repo.root)
	if len(want) != n+1 {
		t.Fatalf("first mapping has %d paths, want %d", len(want), n+1)
	}

	// The same dirty paths on every refresh overlap fully: their union, not
	// their sum, is checked against the bound.
	s2, incremental := sentinelRefresh(h, clock, repo, s1, want["a.go"])
	if !incremental {
		t.Fatal("a steady overlay of overlapping paths fell back to a full listing")
	}
	assertStrings(t, "steady opens", h.opener.take(repo.root))
	if got := h.mapping(repo.root); !reflect.DeepEqual(got, want) {
		t.Fatalf("steady mapping changed: %d paths, want %d", len(got), len(want))
	}
	if !s2.overlayComplete || len(s2.overlay) != n {
		t.Fatalf("steady overlay: complete=%v len=%d", s2.overlayComplete, len(s2.overlay))
	}
}

func TestSnapshotOverlayIgnoresNonIndexablePaths(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go": "package a\n\nfunc A() {}\n",
		"b.go": "package a\n\nfunc B() {}\n",
	})
	writeAged(t, repo, "out/artifact%04d.md", maxOverlayPaths+128, "# build output\n")
	repo.write("a.go", "package a\n\nfunc A2() {}\n")
	repo.write("c.go", "package a\n\nfunc C() {}\n")

	s1 := h.refresh(repo, nil)
	bOID := h.mapping(repo.root)["b.go"]
	if !s1.overlayComplete || len(s1.overlay) != 2 {
		t.Fatalf("overlay: complete=%v keys=%q, want a.go and c.go", s1.overlayComplete, sortedKeys(s1.overlay))
	}
	assertStrings(t, "overlay paths", sortedKeys(s1.overlay), "a.go", "c.go")
	assertStrings(t, "dirty opens", h.opener.take(repo.root), "a.go", "c.go")

	s2, incremental := sentinelRefresh(h, clock, repo, s1, bOID)
	if !incremental {
		t.Fatal("non-indexable status paths forced a full listing")
	}
	assertStrings(t, "A2", h.names(repo.root, "A2"), "a.go:A2")

	// Restoring a.go at the same HEAD maps its committed blob again.
	repo.git("checkout", "--", "a.go")
	s3, incremental := sentinelRefresh(h, clock, repo, s2, bOID)
	if !incremental {
		t.Fatal("restore fell back to a full listing")
	}
	assertStrings(t, "overlay after restore", sortedKeys(s3.overlay), "c.go")
	if got, want := h.mapping(repo.root)["a.go"], repo.git("rev-parse", "HEAD:a.go"); got != want {
		t.Fatalf("restored a.go maps to %q, want %q", got, want)
	}
	assertStrings(t, "A", h.names(repo.root, "A"), "a.go:A")
}

func TestSnapshotOverlayOverflowKeepsFingerprints(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go":      "package a\n\nfunc A() {}\n",
		"a_gone.go": "package a\n\nfunc Gone() {}\n",
	})
	const extra = 4
	dirty := writeAged(t, repo, "gen/f%04d.go", maxOverlayPaths+extra, "package gen\n\nfunc Gen() {}\n")
	repo.remove("a_gone.go")

	s1 := h.refresh(repo, nil)
	assertStrings(t, "first opens", h.opener.take(repo.root), dirty...)
	want := h.mapping(repo.root)
	if len(want) != len(dirty)+1 || want["a_gone.go"] != "" {
		t.Fatalf("overflow mapping has %d paths (a_gone.go=%q), want %d", len(want), want["a_gone.go"], len(dirty)+1)
	}
	// The overlay is bounded and partial; mapped entries displaced the
	// earlier deletion, and the first paths in order were kept.
	if s1.overlayComplete || len(s1.overlay) != maxOverlayPaths {
		t.Fatalf("overflow overlay: complete=%v len=%d", s1.overlayComplete, len(s1.overlay))
	}
	assertStrings(t, "kept overlay", sortedKeys(s1.overlay), dirty[:maxOverlayPaths]...)
	for p, e := range s1.overlay {
		if !e.mapped {
			t.Fatalf("overflow overlay kept unmapped %s", p)
		}
	}

	// A partial overlay never allows an incremental refresh, but its
	// fingerprints spare every kept file a read.
	s2, incremental := sentinelRefresh(h, clock, repo, s1, want["a.go"])
	if incremental {
		t.Fatal("a partial overlay allowed an incremental refresh")
	}
	assertStrings(t, "overflow opens", h.opener.take(repo.root), dirty[maxOverlayPaths:]...)
	if got := h.mapping(repo.root); !reflect.DeepEqual(got, want) {
		t.Fatalf("overflow refresh changed the mapping: %d paths, want %d", len(got), len(want))
	}
	if s2.overlayComplete || !reflect.DeepEqual(sortedKeys(s2.overlay), sortedKeys(s1.overlay)) {
		t.Fatalf("second overflow overlay: complete=%v len=%d", s2.overlayComplete, len(s2.overlay))
	}

	// Back under the bound, the first refresh still lists the whole tree,
	// since the partial previous overlay cannot name every path to restore.
	for _, p := range dirty[len(dirty)-2*extra:] {
		repo.remove(p)
		delete(want, p)
	}
	s3, incremental := sentinelRefresh(h, clock, repo, s2, want["a.go"])
	if incremental {
		t.Fatal("the refresh after a partial overlay was incremental")
	}
	assertStrings(t, "shrink opens", h.opener.take(repo.root))
	if got := h.mapping(repo.root); !reflect.DeepEqual(got, want) {
		t.Fatalf("shrunk mapping: %d paths, want %d", len(got), len(want))
	}
	// The overlay now holds every status path, the deletion included.
	if !s3.overlayComplete || len(s3.overlay) != len(dirty)-2*extra+1 || s3.overlay["a_gone.go"].action != overlayUnmap {
		t.Fatalf("shrunk overlay: complete=%v len=%d", s3.overlayComplete, len(s3.overlay))
	}
	if _, incremental := sentinelRefresh(h, clock, repo, s3, want["a.go"]); !incremental {
		t.Fatal("a complete overlay under the bound did not refresh incrementally")
	}
	assertStrings(t, "steady opens", h.opener.take(repo.root))
}
