package wscodeindex

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The targeted tests pin the path-targeted refresh contract of
// refreshWithHints: hinted tracked paths are re-read with no git process,
// the previous overlay is carried, checkedAt is kept, and anything that
// cannot be proven tracked falls back to git status.

func (h *snapshotHarness) hinted(r *gitRepo, prev *snapshot, l *gitProbeLog, hints refreshHints) *snapshot {
	h.t.Helper()
	return h.hintedWith(h.opts(r), prev, l, hints)
}

func (h *snapshotHarness) hintedWith(opts Options, prev *snapshot, l *gitProbeLog, hints refreshHints) *snapshot {
	h.t.Helper()
	s, err := refreshWithHints(context.Background(), h.db, h.loader, h.slots, opts, prev, l.probe(), hints)
	if err != nil {
		h.t.Fatalf("hinted refresh %s: %v", opts.Root, err)
	}
	return s
}

func hintPaths(paths ...string) refreshHints { return refreshHints{paths: paths} }

// agedWrite writes p with an mtime far outside racyWindow, so a refresh
// would trust a fingerprint of the same size and mtime.
func agedWrite(t *testing.T, r *gitRepo, p, body string) {
	t.Helper()
	r.write(p, body)
	chtime(t, filepath.Join(r.root, filepath.FromSlash(p)), staleMtime)
}

func goFunc(name string) string { return "package a\n\nfunc " + name + "() {}\n" }

func assertNoGit(t *testing.T, what string, l *gitProbeLog) {
	t.Helper()
	if spawns := l.takeSpawns(); len(spawns) != 0 {
		t.Fatalf("%s started git %q, want none", what, spawns)
	}
}

func assertOneStatus(t *testing.T, what string, l *gitProbeLog) {
	t.Helper()
	if spawns := l.takeSpawns(); countSub(spawns, "status") != 1 {
		t.Fatalf("%s started git %q, want one status", what, spawns)
	}
}

func TestTargetedTrackedEditsKeepOtherDirtyFiles(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go": goFunc("AlphaOld"),
		"b.go": goFunc("BetaOld"),
		"c.go": goFunc("GammaOld"),
	})
	log := &gitProbeLog{}
	s1 := h.hinted(repo, nil, log, refreshHints{})
	log.takeSpawns()

	// B becomes dirty through a git status refresh.
	repo.write("b.go", goFunc("BetaNew"))
	clock.advance(snapshotTTL)
	s2 := h.hinted(repo, s1, log, refreshHints{})
	assertOneStatus(t, "status refresh", log)
	assertStrings(t, "status opens", h.opener.take(repo.root), "b.go")
	bMapping := h.mapping(repo.root)["b.go"]

	// A hinted edit of A re-reads only A, keeps B's dirty content and the
	// previous checkedAt, and starts no git process.
	clock.advance(snapshotTTL / 2)
	repo.write("a.go", goFunc("AlphaOne"))
	s3 := h.hinted(repo, s2, log, hintPaths("a.go"))
	assertNoGit(t, "targeted refresh", log)
	assertStrings(t, "targeted opens", h.opener.take(repo.root), "a.go")
	assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:AlphaOne")
	assertStrings(t, "Beta", h.names(repo.root, "Beta"), "b.go:BetaNew")
	if got := h.mapping(repo.root)["b.go"]; got != bMapping {
		t.Fatalf("b.go mapping %q changed to %q", bMapping, got)
	}
	if !s3.checkedAt.Equal(s2.checkedAt) || warmReused(s2, s3) {
		t.Fatalf("targeted snapshot: checkedAt %v (previous %v), reused %v", s3.checkedAt, s2.checkedAt, warmReused(s2, s3))
	}
	if e := s3.overlay["b.go"]; e != s2.overlay["b.go"] || !s3.overlayComplete || len(s3.overlay) != 2 {
		t.Fatalf("overlay %v did not carry b.go %+v", s3.overlay, s2.overlay["b.go"])
	}

	// Repeated edits of the same size and mtime are read every time: a
	// hinted path's fingerprint is never trusted.
	agedWrite(t, repo, "a.go", goFunc("AlphaTwo"))
	s4 := h.hinted(repo, s3, log, hintPaths("a.go", "a.go"))
	assertStrings(t, "Alpha after second edit", h.names(repo.root, "Alpha"), "a.go:AlphaTwo")
	agedWrite(t, repo, "a.go", goFunc("AlphaSix"))
	s5 := h.hinted(repo, s4, log, hintPaths("a.go"))
	assertNoGit(t, "repeated targeted refreshes", log)
	assertStrings(t, "repeated opens", h.opener.take(repo.root), "a.go", "a.go")
	assertStrings(t, "Alpha after same-size edit", h.names(repo.root, "Alpha"), "a.go:AlphaSix")

	// The same holds after git status: past the TTL without a watcher the
	// hint falls back, and the hinted path is still read.
	agedWrite(t, repo, "a.go", goFunc("AlphaTen"))
	clock.advance(snapshotTTL)
	s6 := h.hinted(repo, s5, log, hintPaths("a.go"))
	assertOneStatus(t, "hinted refresh past the TTL", log)
	assertStrings(t, "Alpha after status", h.names(repo.root, "Alpha"), "a.go:AlphaTen")
	if !s6.checkedAt.Equal(clock.Now()) {
		t.Fatalf("status refresh checkedAt %v, want %v", s6.checkedAt, clock.Now())
	}
	h.opener.take(repo.root)

	// A hinted delete unmaps the path without reading it.
	repo.remove("c.go")
	s7 := h.hinted(repo, s6, log, hintPaths("c.go"))
	assertNoGit(t, "targeted delete", log)
	assertStrings(t, "delete opens", h.opener.take(repo.root))
	assertStrings(t, "Gamma", h.names(repo.root, "Gamma"))
	if _, ok := h.mapping(repo.root)["c.go"]; ok || s7.overlay["c.go"].action != overlayUnmap {
		t.Fatalf("deleted c.go: mapping %v overlay %+v", h.mapping(repo.root), s7.overlay["c.go"])
	}
	assertStrings(t, "Beta after delete", h.names(repo.root, "Beta"), "b.go:BetaNew")
}

func TestTargetedReadsThroughOpenDirtyGuard(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go":      goFunc("AlphaOld"),
		"secret.go": goFunc("SecretOld"),
	})
	log := &gitProbeLog{}
	var mu sync.Mutex
	var asked []string
	opts := h.opts(repo)
	opts.OpenDirty = func(p string) (*os.File, error) {
		mu.Lock()
		asked = append(asked, filepath.Base(p))
		mu.Unlock()
		if filepath.Base(p) == "secret.go" {
			return nil, fs.ErrNotExist // how the host guard denies a path
		}
		return os.Open(p)
	}
	s1 := h.hintedWith(opts, nil, log, refreshHints{})
	log.takeSpawns()

	repo.write("secret.go", goFunc("SecretLeak"))
	repo.write("a.go", goFunc("AlphaNew"))
	h.hintedWith(opts, s1, log, hintPaths("secret.go", "a.go"))
	assertNoGit(t, "guarded targeted refresh", log)
	mu.Lock()
	got := append([]string(nil), asked...)
	mu.Unlock()
	assertStrings(t, "guard calls", got, "a.go", "secret.go")
	assertStrings(t, "Secret", h.names(repo.root, "Secret"))
	assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:AlphaNew")
}

func TestTargetedFallsBackToGitStatus(t *testing.T) {
	type setup struct {
		h     *snapshotHarness
		repo  *gitRepo
		clock *fakeClock
		log   *gitProbeLog
	}
	cases := []struct {
		name    string
		prepare func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints)
		check   func(t *testing.T, s setup)
	}{
		{"untracked new file", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.write("n.go", goFunc("NewFile"))
			return prev, hintPaths("n.go")
		}, func(t *testing.T, s setup) {
			assertStrings(t, "NewFile", s.h.names(s.repo.root, "NewFile"), "n.go:NewFile")
		}},
		{"untracked overlay entry", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.write("n.go", goFunc("NewFile"))
			next := s.h.hinted(s.repo, prev, s.log, hintPaths("n.go"))
			assertOneStatus(t, "first untracked hint", s.log)
			if e := next.overlay["n.go"]; !e.untracked || !e.mapped {
				t.Fatalf("n.go overlay entry %+v, want mapped untracked", e)
			}
			s.repo.write("n.go", goFunc("NewFileTwo"))
			return next, hintPaths("n.go")
		}, func(t *testing.T, s setup) {
			assertStrings(t, "NewFile", s.h.names(s.repo.root, "NewFile"), "n.go:NewFileTwo")
		}},
		{"non-indexable path", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.write("README.md", "# readme\n")
			return prev, hintPaths("README.md", "a.go")
		}, nil},
		{"gitignore", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.write("sub/.gitignore", "x.go\n")
			return prev, hintPaths("sub/.gitignore")
		}, nil},
		{"gitignore case", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			return prev, hintPaths(".GitIgnore")
		}, nil},
		{"git dir", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.write(".git/info/exclude", "x.go\n")
			return prev, hintPaths(".git/info/exclude")
		}, nil},
		{"git config", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			return prev, hintPaths(".git/config")
		}, nil},
		{"case mismatch", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			return prev, hintPaths("A.go")
		}, nil},
		{"directory", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.remove("d.go")
			if err := os.Mkdir(filepath.Join(s.repo.root, "d.go"), 0o755); err != nil {
				t.Fatal(err)
			}
			return prev, hintPaths("d.go")
		}, func(t *testing.T, s setup) {
			assertStrings(t, "Delta", s.h.names(s.repo.root, "Delta"))
		}},
		{"invalid paths", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			return prev, hintPaths("a.go", "./a.go")
		}, nil},
		{"full", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			return prev, refreshHints{full: true, watching: true, paths: []string{"a.go"}}
		}, nil},
		{"too many hints", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			paths := []string{"a.go"}
			for i := 0; i < maxOverlayPaths; i++ {
				paths = append(paths, fmt.Sprintf("zz/h%04d.go", i))
			}
			return prev, hintPaths(paths...)
		}, nil},
		{"index changed", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.repo.git("add", "a.go")
			return prev, hintPaths("a.go")
		}, nil},
		{"past the TTL unwatched", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			s.clock.advance(snapshotTTL)
			return prev, hintPaths("a.go")
		}, nil},
		{"invalidated", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			return prev.invalidated(), hintPaths("a.go")
		}, nil},
		{"lost mapping", func(t *testing.T, s setup, prev *snapshot) (*snapshot, refreshHints) {
			c := *prev
			c.needsFull = true
			return &c, hintPaths("a.go")
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := useFakeClock(t)
			h := newSnapshotHarness(t, "go")
			repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "d.go": goFunc("DeltaOld")})
			s := setup{h: h, repo: repo, clock: clock, log: &gitProbeLog{}}
			prev := h.hinted(repo, nil, s.log, refreshHints{})
			s.log.takeSpawns()
			repo.write("a.go", goFunc("AlphaNew"))
			prev, hints := tc.prepare(t, s, prev)
			got := h.hinted(repo, prev, s.log, hints)
			assertOneStatus(t, tc.name, s.log)
			if !got.checkedAt.Equal(clock.Now()) {
				t.Fatalf("fallback checkedAt %v, want %v", got.checkedAt, clock.Now())
			}
			assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:AlphaNew")
			if tc.check != nil {
				tc.check(t, s)
			}
		})
	}
}

func TestTargetedValidHintPath(t *testing.T) {
	for p, want := range map[string]bool{
		"a.go": true, "x/y.go": true, ".hidden/a.go": true,
		"": false, ".": false, "./a.go": false, "a//b.go": false, "a/": false, "/a.go": false,
		"../a.go": false, "..": false, "a/../b.go": false, "a\x00.go": false,
	} {
		if got := validHintPath(p); got != want {
			t.Errorf("validHintPath(%q) = %v, want %v", p, got, want)
		}
	}
	for p, want := range map[string]bool{
		".gitignore": true, "x/.GITIGNORE": true, ".git/info/exclude": true, "sub/.Git/config": true,
		"a.go": false, "gitignore.go": false, ".github/a.go": false,
	} {
		if got := ignoreSource(p); got != want {
			t.Errorf("ignoreSource(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestTargetedOverlayUnionBound(t *testing.T) {
	for _, tc := range []struct {
		name     string
		carried  int
		targeted bool
	}{
		{"at the bound", maxOverlayPaths - 1, true},
		{"past the bound", maxOverlayPaths, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useFakeClock(t)
			h := newSnapshotHarness(t, "go")
			repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
			log := &gitProbeLog{}
			s1 := h.hinted(repo, nil, log, refreshHints{})
			log.takeSpawns()
			// Unmapped entries of files that do not exist stand in for a
			// large dirty overlay; a targeted refresh carries them untouched.
			prev := *s1
			prev.overlay = make(map[string]overlayEntry, tc.carried)
			for i := 0; i < tc.carried; i++ {
				prev.overlay[fmt.Sprintf("zz/f%04d.go", i)] = overlayEntry{action: overlayRead}
			}
			repo.write("a.go", goFunc("AlphaNew"))
			got := h.hinted(repo, &prev, log, hintPaths("a.go"))
			spawns := log.takeSpawns()
			if tc.targeted != (len(spawns) == 0) {
				t.Fatalf("git %q, want targeted %v", spawns, tc.targeted)
			}
			if tc.targeted && (len(got.overlay) != maxOverlayPaths || !got.overlayComplete) {
				t.Fatalf("targeted overlay len %d complete %v", len(got.overlay), got.overlayComplete)
			}
			assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:AlphaNew")
		})
	}
}

func TestTargetedWatcherVouchesPastTTL(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	log := &gitProbeLog{}
	s1 := h.hinted(repo, nil, log, refreshHints{})
	log.takeSpawns()
	watching := refreshHints{watching: true}

	clock.advance(10 * snapshotTTL)
	s2 := h.hinted(repo, s1, log, watching)
	assertNoGit(t, "watched warm query past the TTL", log)
	if !warmReused(s1, s2) {
		t.Fatal("a watched snapshot past the TTL was not reused")
	}

	repo.write("a.go", goFunc("AlphaNew"))
	s3 := h.hinted(repo, s2, log, refreshHints{watching: true, paths: []string{"a.go"}})
	assertNoGit(t, "watched targeted refresh", log)
	if !s3.checkedAt.Equal(s1.checkedAt) {
		t.Fatalf("targeted checkedAt %v, want %v", s3.checkedAt, s1.checkedAt)
	}
	assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:AlphaNew")

	// What no file event reports keeps the TTL even while watched.
	for _, tc := range []struct {
		name string
		edit func(s *snapshot)
	}{
		{"lost mapping", func(s *snapshot) { s.needsFull = true }},
		{"pending grammar", func(s *snapshot) { s.pending = map[string]int{"python": 1} }},
		{"dirty retry", func(s *snapshot) { s.retry = true }},
		{"invalidated", func(s *snapshot) { s.invalid = true }},
	} {
		c := *s3
		tc.edit(&c)
		if got := h.hinted(repo, &c, log, watching); warmReused(&c, got) {
			t.Fatalf("%s: a watched snapshot past the TTL was reused", tc.name)
		}
		assertOneStatus(t, tc.name, log)
	}
	s4 := h.hinted(repo, s3, log, refreshHints{})
	if warmReused(s3, s4) {
		t.Fatal("an unwatched snapshot past the TTL was reused")
	}
	assertOneStatus(t, "unwatched", log)
	clock.advance(-snapshotTTL / 2)
	if got := h.hinted(repo, s4, log, watching); warmReused(s4, got) {
		t.Fatal("a clock that moved backwards reused a watched snapshot")
	}
	assertOneStatus(t, "backwards clock", log)
}

func TestTargetedCarriesDirtyDegradation(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	log := &gitProbeLog{}
	s1 := h.hinted(repo, nil, log, refreshHints{})
	log.takeSpawns()

	// A dirty Python file waits for its grammar; a targeted refresh of a.go
	// keeps it unmapped without reading it, and keeps reporting it.
	repo.write("p.py", "def later():\n    pass\n")
	clock.advance(snapshotTTL)
	s2 := h.hinted(repo, s1, log, refreshHints{})
	assertOneStatus(t, "status refresh", log)
	if !s2.retry || s2.overlay["p.py"].pending != "python" || s2.status == "" {
		t.Fatalf("pending dirty file: retry %v entry %+v status %q", s2.retry, s2.overlay["p.py"], s2.status)
	}
	h.opener.take(repo.root)
	repo.write("a.go", goFunc("AlphaNew"))
	s3 := h.hinted(repo, s2, log, hintPaths("a.go"))
	assertNoGit(t, "targeted refresh", log)
	assertStrings(t, "targeted opens", h.opener.take(repo.root), "a.go")
	if !s3.retry || s3.overlay["p.py"] != s2.overlay["p.py"] || s3.status == "" || !strings.Contains(strings.Join(s3.notes, "\n"), "python") {
		t.Fatalf("carried pending file: retry %v entry %+v status %q notes %q", s3.retry, s3.overlay["p.py"], s3.status, s3.notes)
	}
}

func TestTargetedIgnoreRules(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "gen.go": goFunc("GenOld")})
	repo.write(".gitignore", "gen.go\nz_ign.go\n")
	repo.git("add", ".gitignore")
	repo.git("commit", "-q", "-m", "ignore")
	log := &gitProbeLog{}
	s := h.hinted(repo, nil, log, refreshHints{})
	log.takeSpawns()

	// A tracked file matching an ignore pattern is still tracked: a hinted
	// edit is taken without git status.
	repo.write("gen.go", goFunc("GenNew"))
	s = h.hinted(repo, s, log, hintPaths("gen.go"))
	assertNoGit(t, "tracked ignored edit", log)
	assertStrings(t, "Gen", h.names(repo.root, "Gen"), "gen.go:GenNew")

	// A new ignored file goes to git status, which leaves it out.
	repo.write("z_ign.go", goFunc("ZedIgnored"))
	s = h.hinted(repo, s, log, hintPaths("z_ign.go"))
	assertOneStatus(t, "new ignored file", log)
	assertStrings(t, "Zed", h.names(repo.root, "Zed"))

	// In-root ignore sources force git status, which applies them.
	repo.write("x.go", goFunc("ExtraX"))
	repo.write("y.go", goFunc("ExtraY"))
	s = h.hinted(repo, s, log, hintPaths("x.go", "y.go"))
	assertOneStatus(t, "new files", log)
	assertStrings(t, "Extra", h.names(repo.root, "Extra"), "x.go:ExtraX", "y.go:ExtraY")
	repo.write(".gitignore", "gen.go\nz_ign.go\nx.go\n")
	s = h.hinted(repo, s, log, hintPaths(".gitignore"))
	assertOneStatus(t, ".gitignore change", log)
	assertStrings(t, "Extra", h.names(repo.root, "Extra"), "y.go:ExtraY")
	repo.write(".git/info/exclude", "y.go\n")
	h.hinted(repo, s, log, hintPaths(".git/info/exclude"))
	assertOneStatus(t, "info/exclude change", log)
	assertStrings(t, "Extra", h.names(repo.root, "Extra"))
	assertStrings(t, "Gen", h.names(repo.root, "Gen"), "gen.go:GenNew")
}

// TestTargetedExternalExcludesSelfHeal pins the documented residual of the
// ignore rule: a change to an excludes file outside the root goes unseen
// while snapshots stay warm, and the next untracked-path event's git status
// applies it to ignored, non-ignored, and tracked paths alike.
func TestTargetedExternalExcludesSelfHeal(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "t.go": goFunc("TrackedOld")})
	excludes := filepath.Join(t.TempDir(), "excludes")
	if err := os.WriteFile(excludes, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	global := ""
	for _, kv := range repo.env {
		if v, ok := strings.CutPrefix(kv, "GIT_CONFIG_GLOBAL="); ok {
			global = v
		}
	}
	if global == "" {
		t.Fatal("test environment has no GIT_CONFIG_GLOBAL")
	}
	if err := os.WriteFile(global, []byte("[core]\n\texcludesFile = "+filepath.ToSlash(excludes)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := &gitProbeLog{}
	s := h.hinted(repo, nil, log, refreshHints{})
	log.takeSpawns()
	repo.write("n.go", goFunc("NowIgnored"))
	s = h.hinted(repo, s, log, refreshHints{watching: true, paths: []string{"n.go"}})
	assertOneStatus(t, "untracked n.go", log)
	assertStrings(t, "NowIgnored", h.names(repo.root, "NowIgnored"), "n.go:NowIgnored")

	// The external change produces no in-root event: watched warm queries
	// keep the stale view.
	if err := os.WriteFile(excludes, []byte("n.go\nt.go\nu_ign.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * snapshotTTL)
	if got := h.hinted(repo, s, log, refreshHints{watching: true}); !warmReused(s, got) {
		t.Fatal("a watched snapshot was not reused")
	}
	assertNoGit(t, "watched warm query", log)
	assertStrings(t, "NowIgnored before heal", h.names(repo.root, "NowIgnored"), "n.go:NowIgnored")

	// An untracked-path event runs git status, which applies the excludes.
	repo.write("u.go", goFunc("UntrackedKept"))
	repo.write("u_ign.go", goFunc("UntrackedIgnored"))
	repo.write("t.go", goFunc("TrackedNew"))
	s = h.hinted(repo, s, log, refreshHints{watching: true, paths: []string{"u_ign.go"}})
	assertOneStatus(t, "untracked-path event", log)
	assertStrings(t, "NowIgnored after heal", h.names(repo.root, "NowIgnored"))
	assertStrings(t, "Untracked", h.names(repo.root, "Untracked"), "u.go:UntrackedKept")
	assertStrings(t, "Tracked", h.names(repo.root, "Tracked"), "t.go:TrackedNew")

	// The tracked file matching the excludes stays targeted.
	repo.write("t.go", goFunc("TrackedTwo"))
	h.hinted(repo, s, log, refreshHints{watching: true, paths: []string{"t.go"}})
	assertNoGit(t, "tracked excluded edit", log)
	assertStrings(t, "Tracked", h.names(repo.root, "Tracked"), "t.go:TrackedTwo")
}
