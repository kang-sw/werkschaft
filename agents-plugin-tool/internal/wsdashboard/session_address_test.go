package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestCachedSessionLabelNilAndLegacy(t *testing.T) {
	var nilDaemon *Daemon
	if got := nilDaemon.CachedSessionLabel("any"); got != "" {
		t.Fatalf("nil daemon CachedSessionLabel = %q, want empty", got)
	}

	dir := t.TempDir()
	legacy := &Daemon{dir: dir}
	if err := os.MkdirAll(SessionDir(dir, "legacy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeSessionLabel(SessionDir(dir, "legacy"), "legacy label"); err != nil {
		t.Fatal(err)
	}
	if got := legacy.sessionLabel("legacy"); got != "legacy label" {
		t.Fatalf("legacy sessionLabel = %q, want legacy label", got)
	}
	if got := legacy.CachedSessionLabel("legacy"); got != "" {
		t.Fatalf("CachedSessionLabel read the legacy label file: %q", got)
	}
	legacy.labelMu.Lock()
	legacy.labels = map[string]string{"cached": "cached label"}
	legacy.labelMu.Unlock()
	if got := legacy.CachedSessionLabel("cached"); got != "cached label" {
		t.Fatalf("CachedSessionLabel = %q, want cached label", got)
	}
	if got := legacy.CachedSessionLabel("missing"); got != "" {
		t.Fatalf("CachedSessionLabel missing = %q, want empty", got)
	}
}

func TestSessionAddressContextLiveMetadata(t *testing.T) {
	d := sessionPeersFixture(t)
	d.index.sessions["caller"].raw = d.index.sessions["caller"].session.Registration
	d.index.publishRowsForTest()
	d.labels = map[string]string{"caller": "first"}
	check := func(branch, label string) {
		t.Helper()
		repo, b, l := d.SessionAddressContext("caller", "/repo", "fallback")
		if repo != filepath.Clean("/repo") || b != branch || l != label {
			t.Fatalf("got %q %q %q", repo, b, l)
		}
	}
	check("develop", "first")
	d.labelMu.Lock()
	d.labels["caller"] = "renamed"
	d.labelMu.Unlock()
	check("develop", "renamed")
	d.rail.mu.Lock()
	repo := d.rail.repos[filepath.Clean("/repo")]
	repo.Entries[0].Branch = "topic"
	d.rail.repos[filepath.Clean("/repo")] = repo
	d.rail.mu.Unlock()
	check("topic", "renamed")
	d.rail.mu.Lock()
	repo.Entries[0].Detached = true
	d.rail.mu.Unlock()
	check("", "renamed")
	if err := d.setSessionLabel("caller", ""); err != nil {
		t.Fatal(err)
	}
	check("", "")
}
func TestSessionLabelRejectsQuotes(t *testing.T) {
	for _, raw := range []string{`a"b`, `"`, ` spaced " quote `} {
		if _, err := NewSessionLabel(raw); err == nil || !strings.Contains(err.Error(), "double quotes") {
			t.Fatalf("label %q: %v", raw, err)
		}
	}
	if got, err := NewSessionLabel("a & <b>"); err != nil || got != "a & <b>" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestSessionLabelLegacyQuotedReload(t *testing.T) {
	const label = `Lead "A" & <B>`
	t.Run("file", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeSessionLabel(dir, label); err != nil {
			t.Fatal(err)
		}
		if got := readSessionLabel(dir); got != label {
			t.Fatalf("legacy display label lost: %q", got)
		}
	})
	t.Run("sqlite", func(t *testing.T) {
		store, _ := openTestMetaStore(t, t.TempDir())
		if err := store.SetLabel(context.Background(), "legacy", label); err != nil {
			t.Fatal(err)
		}
		snap, err := store.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		d := &Daemon{meta: store}
		d.loadLabelsFromMeta(snap)
		if got := d.sessionLabel("legacy"); got != label {
			t.Fatalf("legacy display label lost: %q", got)
		}
		_, _, got := d.SessionAddressContext("legacy", "/plain", "")
		if got != label {
			t.Fatalf("legacy serializer input lost: %q", got)
		}
	})
}

type sessionAddressWorktreeConfig struct {
	mainWorktree    bool
	relativeGitdir  bool
	headContent     string
	writeHEAD       bool
	unreadableHEAD  bool
	omitGit         bool
	railBranch      string
	omitRail        bool
	regBranch       string
	emptyRegProject bool
	omitIndexReg    bool
}

type sessionAddressWorktreeFixture struct {
	d        *Daemon
	repoRoot string
	common   string
	adminDir string
	wtDir    string
	headPath string
}

func newSessionAddressWorktreeFixture(t *testing.T, cfg sessionAddressWorktreeConfig) sessionAddressWorktreeFixture {
	t.Helper()
	tmp := t.TempDir()
	repoRoot := filepath.Join(tmp, "repo")
	commonDir := filepath.Join(repoRoot, ".git")
	wtDir := filepath.Join(tmp, "wt-1")
	adminDir := filepath.Join(commonDir, "worktrees", "wt-1")
	if cfg.mainWorktree {
		wtDir = repoRoot
		adminDir = commonDir
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	headPath := filepath.Join(adminDir, "HEAD")
	if !cfg.omitGit {
		if err := os.MkdirAll(adminDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if !cfg.mainWorktree {
			gitdir := adminDir
			if cfg.relativeGitdir {
				rel, err := filepath.Rel(wtDir, adminDir)
				if err != nil {
					t.Fatal(err)
				}
				gitdir = rel
			}
			if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if cfg.unreadableHEAD {
			// A directory at HEAD fails ReadFile portably across Unix, root, and Windows.
			if err := os.MkdirAll(headPath, 0o755); err != nil {
				t.Fatal(err)
			}
		} else if cfg.writeHEAD || cfg.headContent != "" {
			if err := os.WriteFile(headPath, []byte(cfg.headContent), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	now := time.Now()
	d := &Daemon{dir: t.TempDir(), snapshots: &SnapshotCache{}}
	d.index = &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}
	if !cfg.omitRail {
		d.rail = &railLister{repos: map[string]railRepo{
			filepath.Clean(repoRoot): {
				Read: true,
				Entries: []railWorktreeEntry{
					{Path: filepath.Clean(wtDir), Branch: cfg.railBranch},
				},
			},
		}}
	}
	if !cfg.omitIndexReg {
		project := filepath.Clean(wtDir)
		if cfg.emptyRegProject {
			project = ""
		}
		reg := Registration{
			ReplyID:      "worker",
			Project:      project,
			GitCommonDir: filepath.Clean(commonDir),
			Branch:       cfg.regBranch,
			Hosted:       true,
		}
		d.index.sessions["worker"] = &indexEntry{raw: reg, session: Session{Registration: reg}}
		d.index.publishRowsForTest()
	}

	return sessionAddressWorktreeFixture{
		d:        d,
		repoRoot: repoRoot,
		common:   commonDir,
		adminDir: adminDir,
		wtDir:    wtDir,
		headPath: headPath,
	}
}

func TestSessionAddressContextLiveWorktreeHEAD(t *testing.T) {
	t.Run("linked worktree symbolic branch overrides stale rail", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent: "ref: refs/heads/feat/new-lease\n",
			railBranch:  "feat/stale-lease",
			regBranch:   "feat/stale-lease",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/new-lease" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/new-lease")
		}
	})

	t.Run("linked worktree relative gitdir resolves live branch", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			relativeGitdir: true,
			headContent:    "ref: refs/heads/feat/rel-gitdir\n",
			railBranch:     "feat/stale-rel",
			regBranch:      "feat/stale-rel",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/rel-gitdir" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/rel-gitdir")
		}
	})

	t.Run("main worktree git directory overrides stale rail", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			mainWorktree: true,
			headContent:  "ref: refs/heads/main-live\n",
			railBranch:   "main-stale",
			regBranch:    "main-stale",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "main-live" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "main-live")
		}
	})

	t.Run("detached HEAD overrides stale rail to empty", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent: "0123456789abcdef0123456789abcdef01234567\n",
			railBranch:  "feat/stale-lease",
			regBranch:   "feat/stale-lease",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "")
		}
	})

	t.Run("missing HEAD falls back to rail", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			railBranch: "feat/stale-lease",
			regBranch:  "feat/reg-fallback",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/stale-lease" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/stale-lease")
		}
	})

	t.Run("unreadable HEAD falls back to rail", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			unreadableHEAD: true,
			railBranch:     "feat/stale-lease",
			regBranch:      "feat/reg-fallback",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/stale-lease" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/stale-lease")
		}
	})

	t.Run("reftable invalid HEAD falls back to rail and reg.Branch", func(t *testing.T) {
		withRail := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent: "ref: refs/heads/.invalid\n",
			railBranch:  "feat/rail-reftable",
			regBranch:   "feat/reg-reftable",
		})
		repo, branch, _ := withRail.d.SessionAddressContext("worker", withRail.wtDir, "")
		if repo != admissionPathKey(withRail.repoRoot) || branch != "feat/rail-reftable" {
			t.Fatalf("with rail got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(withRail.repoRoot), "feat/rail-reftable")
		}

		regOnly := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent: "ref: refs/heads/.invalid\n",
			omitRail:    true,
			regBranch:   "feat/reg-reftable",
		})
		repo, branch, _ = regOnly.d.SessionAddressContext("worker", regOnly.wtDir, "")
		if repo != admissionPathKey(regOnly.repoRoot) || branch != "feat/reg-reftable" {
			t.Fatalf("reg only got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(regOnly.repoRoot), "feat/reg-reftable")
		}
	})

	t.Run("empty and whitespace HEAD falls back to rail", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent: "  \r\n\t ",
			writeHEAD:   true,
			railBranch:  "feat/rail-empty",
			regBranch:   "feat/reg-empty",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/rail-empty" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/rail-empty")
		}
	})

	t.Run("synthetic missing path falls back to rail and reg.Branch", func(t *testing.T) {
		base := t.TempDir()
		synthRoot := filepath.Join(base, "synthetic", "repo")
		synthWT := filepath.Join(base, "synthetic", "wt")
		synthUnlisted := filepath.Join(base, "synthetic", "unlisted")
		now := time.Now()
		d := &Daemon{dir: t.TempDir(), snapshots: &SnapshotCache{}}
		d.index = &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}
		d.rail = &railLister{repos: map[string]railRepo{
			synthRoot: {
				Read:    true,
				Entries: []railWorktreeEntry{{Path: synthWT, Branch: "rail-branch"}},
			},
		}}
		synthRailReg := Registration{
			ReplyID:      "synth-rail",
			Project:      synthWT,
			GitCommonDir: filepath.Join(synthRoot, ".git"),
			Branch:       "reg-branch",
			Hosted:       true,
		}
		synthRegOnly := Registration{
			ReplyID:      "synth-reg",
			Project:      synthUnlisted,
			GitCommonDir: filepath.Join(synthRoot, ".git"),
			Branch:       "reg-only-branch",
			Hosted:       true,
		}
		d.index.sessions["synth-rail"] = &indexEntry{raw: synthRailReg, session: Session{Registration: synthRailReg}}
		d.index.sessions["synth-reg"] = &indexEntry{raw: synthRegOnly, session: Session{Registration: synthRegOnly}}
		d.index.publishRowsForTest()

		repo, branch, _ := d.SessionAddressContext("synth-rail", synthWT, "")
		if repo != admissionPathKey(synthRoot) || branch != "rail-branch" {
			t.Fatalf("synth-rail got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(synthRoot), "rail-branch")
		}
		repo, branch, _ = d.SessionAddressContext("synth-reg", synthUnlisted, "")
		if repo != admissionPathKey(synthRoot) || branch != "reg-only-branch" {
			t.Fatalf("synth-reg got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(synthRoot), "reg-only-branch")
		}
	})

	t.Run("empty reg.Project uses root argument for live HEAD lookup", func(t *testing.T) {
		live := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent:     "ref: refs/heads/feat/from-root-arg\n",
			railBranch:      "feat/rail-ignored",
			regBranch:       "feat/reg-fallback",
			emptyRegProject: true,
		})
		repo, branch, _ := live.d.SessionAddressContext("worker", live.wtDir, "")
		if repo != admissionPathKey(live.repoRoot) || branch != "feat/from-root-arg" {
			t.Fatalf("live got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(live.repoRoot), "feat/from-root-arg")
		}

		fallback := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent:     "ref: refs/heads/.invalid\n",
			railBranch:      "feat/rail-ignored",
			regBranch:       "feat/reg-fallback",
			emptyRegProject: true,
		})
		repo, branch, _ = fallback.d.SessionAddressContext("worker", fallback.wtDir, "")
		if repo != admissionPathKey(fallback.repoRoot) || branch != "feat/reg-fallback" {
			t.Fatalf("fallback got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(fallback.repoRoot), "feat/reg-fallback")
		}
	})

	t.Run("no index registration uses root argument and rail fallback", func(t *testing.T) {
		live := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent:  "ref: refs/heads/feat/live-unregistered\n",
			railBranch:   "feat/stale-rail",
			omitIndexReg: true,
		})
		repo, branch, label := live.d.SessionAddressContext("unknown-session", live.wtDir, "caller-label")
		if repo != admissionPathKey(live.repoRoot) || branch != "feat/live-unregistered" || label != "caller-label" {
			t.Fatalf("live got repo=%q branch=%q label=%q, want repo=%q branch=%q label=%q", repo, branch, label, admissionPathKey(live.repoRoot), "feat/live-unregistered", "caller-label")
		}

		detached := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent:  "0123456789abcdef0123456789abcdef01234567\n",
			railBranch:   "feat/stale-rail",
			omitIndexReg: true,
		})
		repo, branch, _ = detached.d.SessionAddressContext("unknown-session", detached.wtDir, "")
		if repo != admissionPathKey(detached.repoRoot) || branch != "" {
			t.Fatalf("detached got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(detached.repoRoot), "")
		}

		fallback := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent:  "ref: refs/heads/.invalid\n",
			railBranch:   "feat/rail-fallback",
			omitIndexReg: true,
		})
		repo, branch, _ = fallback.d.SessionAddressContext("unknown-session", fallback.wtDir, "")
		if repo != admissionPathKey(fallback.repoRoot) || branch != "feat/rail-fallback" {
			t.Fatalf("fallback got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(fallback.repoRoot), "feat/rail-fallback")
		}
	})

	t.Run("cached headPath invalidates and re-resolves when old admin dir disappears", func(t *testing.T) {
		f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
			headContent: "ref: refs/heads/feat/before-move\n",
			railBranch:  "feat/stale-rail",
			regBranch:   "feat/stale-rail",
		})
		repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/before-move" {
			t.Fatalf("initial got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/before-move")
		}

		// Simulate `git worktree remove` + re-attach to a new admin directory.
		if err := os.RemoveAll(f.adminDir); err != nil {
			t.Fatal(err)
		}
		newAdminDir := filepath.Join(f.common, "worktrees", "wt-2")
		if err := os.MkdirAll(newAdminDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(newAdminDir, "HEAD"), []byte("ref: refs/heads/feat/after-move\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.wtDir, ".git"), []byte("gitdir: "+newAdminDir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		repo, branch, _ = f.d.SessionAddressContext("worker", f.wtDir, "")
		if repo != admissionPathKey(f.repoRoot) || branch != "feat/after-move" {
			t.Fatalf("after move got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(f.repoRoot), "feat/after-move")
		}
		if got := f.d.worktreeHeads.size(); got != 1 {
			t.Fatalf("cache size = %d, want 1", got)
		}
	})
}

func TestSessionAddressContextFileIOBudget(t *testing.T) {
	// Never mark t.Parallel: wsstate.FileIOCounters is process-wide.
	const (
		worktreeHeadSitePrefix = "file_io_site:wsdashboard/worktree_head.go:"
		gitMetadataSitePrefix  = "file_io_site:wsdashboard/git_metadata.go:"
		wsdashboardSitePrefix  = "file_io_site:wsdashboard/"
	)

	siteDelta := func(before, after map[string]int64, prefix string) (int64, map[string]int64) {
		var total int64
		bySite := map[string]int64{}
		for site, n := range after {
			if !strings.HasPrefix(site, prefix) {
				continue
			}
			if d := n - before[site]; d != 0 {
				total += d
				bySite[site] = d
			}
		}
		return total, bySite
	}

	assertNoMetadataOrWalkOps := func(t *testing.T, label string, before, after map[string]int64) {
		t.Helper()
		if metaTotal, metaSites := siteDelta(before, after, gitMetadataSitePrefix); metaTotal != 0 {
			t.Fatalf("%s touched git_metadata.go sites: %v", label, metaSites)
		}
		_, wsSites := siteDelta(before, after, wsdashboardSitePrefix)
		for site, n := range wsSites {
			if strings.HasSuffix(site, ":read_dir") || strings.HasSuffix(site, ":lstat") || strings.HasSuffix(site, ":eval_symlinks") {
				t.Fatalf("%s performed walk/dir op %s=%d", label, site, n)
			}
		}
	}

	f := newSessionAddressWorktreeFixture(t, sessionAddressWorktreeConfig{
		headContent: "ref: refs/heads/feat/budget-linked\n",
		railBranch:  "feat/stale",
		regBranch:   "feat/stale",
	})

	// Cold miss on linked worktree: <= 3 ops (Stat(.git) + ReadFile(.git) + ReadFile(HEAD)).
	beforeCold := wsstate.FileIOCounters()
	repo, branch, _ := f.d.SessionAddressContext("worker", f.wtDir, "")
	afterCold := wsstate.FileIOCounters()
	if repo != admissionPathKey(f.repoRoot) || branch != "feat/budget-linked" {
		t.Fatalf("cold got repo=%q branch=%q", repo, branch)
	}
	coldTotal, coldSites := siteDelta(beforeCold, afterCold, worktreeHeadSitePrefix)
	if coldTotal == 0 || coldTotal > 3 {
		t.Fatalf("cold linked SessionAddressContext worktree_head ops = %d (%v), want 1..3", coldTotal, coldSites)
	}
	assertNoMetadataOrWalkOps(t, "cold", beforeCold, afterCold)

	// Warm hit on linked worktree: <= 1 op (exactly one read_file of cached headPath).
	beforeWarm := wsstate.FileIOCounters()
	repo, branch, _ = f.d.SessionAddressContext("worker", f.wtDir, "")
	afterWarm := wsstate.FileIOCounters()
	if repo != admissionPathKey(f.repoRoot) || branch != "feat/budget-linked" {
		t.Fatalf("warm got repo=%q branch=%q", repo, branch)
	}
	warmTotal, warmSites := siteDelta(beforeWarm, afterWarm, worktreeHeadSitePrefix)
	if warmTotal != 1 {
		t.Fatalf("warm linked SessionAddressContext worktree_head ops = %d (%v), want 1", warmTotal, warmSites)
	}
	for site, n := range warmSites {
		if !strings.HasSuffix(site, ":read_file") || n != 1 {
			t.Fatalf("warm linked SessionAddressContext unexpected site %s=%d (all=%v)", site, n, warmSites)
		}
	}
	assertNoMetadataOrWalkOps(t, "warm", beforeWarm, afterWarm)
}
