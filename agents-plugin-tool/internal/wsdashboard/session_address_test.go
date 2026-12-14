package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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

func TestSessionAddressContextLiveWorktreeHEAD(t *testing.T) {
	tmp := t.TempDir()
	repoRoot := filepath.Join(tmp, "repo")
	commonDir := filepath.Join(repoRoot, ".git")
	adminDir := filepath.Join(commonDir, "worktrees", "wt-1")
	wtDir := filepath.Join(tmp, "wt-1")
	for _, dir := range []string{adminDir, wtDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(adminDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+adminDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	headPath := filepath.Join(adminDir, "HEAD")
	if err := os.WriteFile(headPath, []byte("ref: refs/heads/feat/new-lease\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	d := &Daemon{dir: t.TempDir(), snapshots: &SnapshotCache{}}
	d.index = &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}
	d.rail = &railLister{repos: map[string]railRepo{
		filepath.Clean(repoRoot): {
			Read: true,
			Entries: []railWorktreeEntry{
				{Path: filepath.Clean(wtDir), Branch: "feat/stale-lease"},
			},
		},
	}}
	reg := Registration{
		ReplyID:      "worker",
		Project:      filepath.Clean(wtDir),
		GitCommonDir: filepath.Clean(commonDir),
		Branch:       "feat/stale-lease",
		Hosted:       true,
	}
	d.index.sessions["worker"] = &indexEntry{raw: reg, session: Session{Registration: reg}}
	d.index.publishRowsForTest()

	t.Run("symbolic branch overrides stale rail", func(t *testing.T) {
		repo, branch, _ := d.SessionAddressContext("worker", wtDir, "")
		if repo != admissionPathKey(repoRoot) || branch != "feat/new-lease" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(repoRoot), "feat/new-lease")
		}
	})

	t.Run("detached HEAD overrides stale rail to empty", func(t *testing.T) {
		if err := os.WriteFile(headPath, []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		repo, branch, _ := d.SessionAddressContext("worker", wtDir, "")
		if repo != admissionPathKey(repoRoot) || branch != "" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(repoRoot), "")
		}
	})

	t.Run("unreadable HEAD falls back to rail", func(t *testing.T) {
		if err := os.Remove(headPath); err != nil {
			t.Fatal(err)
		}
		repo, branch, _ := d.SessionAddressContext("worker", wtDir, "")
		if repo != admissionPathKey(repoRoot) || branch != "feat/stale-lease" {
			t.Fatalf("got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(repoRoot), "feat/stale-lease")
		}
	})

	t.Run("synthetic missing path falls back to rail and reg.Branch", func(t *testing.T) {
		synthRoot := filepath.Clean("/synthetic/repo")
		synthWT := filepath.Clean("/synthetic/wt")
		d.rail.mu.Lock()
		d.rail.repos[synthRoot] = railRepo{
			Read:    true,
			Entries: []railWorktreeEntry{{Path: synthWT, Branch: "rail-branch"}},
		}
		d.rail.mu.Unlock()
		synthRailReg := Registration{
			ReplyID:      "synth-rail",
			Project:      synthWT,
			GitCommonDir: filepath.Join(synthRoot, ".git"),
			Branch:       "reg-branch",
			Hosted:       true,
		}
		synthRegOnly := Registration{
			ReplyID:      "synth-reg",
			Project:      filepath.Clean("/synthetic/unlisted"),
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
		repo, branch, _ = d.SessionAddressContext("synth-reg", "/synthetic/unlisted", "")
		if repo != admissionPathKey(synthRoot) || branch != "reg-only-branch" {
			t.Fatalf("synth-reg got repo=%q branch=%q, want repo=%q branch=%q", repo, branch, admissionPathKey(synthRoot), "reg-only-branch")
		}
	})
}
