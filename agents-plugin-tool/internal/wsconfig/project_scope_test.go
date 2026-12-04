package wsconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func projectOptions(t *testing.T) Options {
	t.Helper()
	return Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), ProjectRoot: t.TempDir()}
}

func projectGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func projectRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	projectGit(t, root, "init", "-q")
	projectGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "initial")
	return root
}

func seedLegacy(t *testing.T, opts Options, raw string) string {
	t.Helper()
	path, err := LegacyPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProjectCloneIsolationAndWorktreeSharing(t *testing.T) {
	opts := projectOptions(t)
	opts.ProjectRoot = ""
	opts.RepoRoot = projectRepo(t)
	other := opts
	other.RepoRoot = projectRepo(t)
	linked := opts
	linked.RepoRoot = filepath.Join(t.TempDir(), "linked")
	projectGit(t, opts.RepoRoot, "worktree", "add", "--detach", linked.RepoRoot, "HEAD")
	r := NewResolver(opts, nil, nil, nil)
	rOther := NewResolver(other, nil, nil, nil)
	rLinked := NewResolver(linked, nil, nil, nil)
	if err := r.Set("clone.test", "one", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	if value, err := rOther.Get("", "clone.test"); err != nil || value.Scope != ScopeBuiltin {
		t.Fatalf("other clone = %+v, %v", value, err)
	}
	if value, err := rLinked.Get("", "clone.test"); err != nil || value.Value != "one" || value.Scope != ScopeProject {
		t.Fatalf("linked = %+v, %v", value, err)
	}
	if err := rOther.Set("clone.test", "two", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	if err := rLinked.Set("clone.test", "linked", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		resolver Resolver
		want     string
	}{{r, "linked"}, {rOther, "two"}} {
		got, err := row.resolver.Get("", "clone.test")
		if err != nil || got.Value != row.want {
			t.Fatalf("clone value = %+v, %v; want %s", got, err, row.want)
		}
	}
	// A dashboard project selection must not change the committed repo layer.
	selected := opts
	selected.ProjectRoot = other.RepoRoot
	path, err := Path(selected)
	otherPath, _ := Path(other)
	if err != nil || path != otherPath {
		t.Fatalf("ProjectRoot precedence: %s, %v", path, err)
	}
	repoPath, _ := RepoPath(selected)
	if repoPath != filepath.Join(opts.RepoRoot, ".ws-workflow", "config.json") {
		t.Fatal(repoPath)
	}
}

func TestProjectNoAnchorReadsAbsentAndWritesRefused(t *testing.T) {
	opts := projectOptions(t)
	opts.ProjectRoot = ""
	seedLegacy(t, opts, `{"overrides":{"clone.test":"leak"},"structured_overrides":{"worktree.profile.test":{"x":1}}}`)
	r := NewResolver(opts, map[string]string{"clone.test": "builtin"}, nil, nil)
	got, err := r.Get("", "clone.test")
	if err != nil || got.Value != "builtin" || got.Scope != ScopeBuiltin {
		t.Fatalf("unanchored = %+v, %v", got, err)
	}
	for _, show := range []func(Options) (View, error){Show, ShowResolved, func(opts Options) (View, error) { return ScopedShow(&r, opts, "") }} {
		view, err := show(opts)
		if err != nil || view.Path != "" {
			t.Fatalf("unanchored view = %+v, %v", view, err)
		}
	}
	layers, err := r.structuredLayers()
	if err != nil {
		t.Fatal(err)
	}
	for _, layer := range layers {
		if layer.scope == ScopeProject {
			t.Fatal("unanchored project layer")
		}
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeProject)
	if err != nil || len(cfg.Overrides) != 0 {
		t.Fatalf("stored = %+v, %v", cfg, err)
	}
	if marker, err := ProjectLegacyCopy(opts); err != nil || marker != nil {
		t.Fatalf("marker = %+v, %v", marker, err)
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for _, write := range []func() error{
		func() error { _, err := Path(opts); return err },
		func() error { return r.Set("clone.test", "x", SetOptions{ExplicitScope: ScopeProject}) },
		func() error { return r.Unset("clone.test", SetOptions{ExplicitScope: ScopeProject}) },
		func() error { _, err := SetAgentsTier(opts, "small", "claude", "claude-test"); return err },
		func() error { _, _, err := UnsetAgentsTierForHarness(opts, "small", ""); return err },
		func() error { return r.SetStructured("worktree.profile.test", json.RawMessage(`{}`), ScopeProject) },
		func() error { return r.UnsetStructured("worktree.profile.test", ScopeProject) },
		func() error {
			_, err := UpdateStoredConfigIf(opts, ScopeProject, "revision", func(*Config) error { return nil })
			return err
		},
		func() error { return ClearProjectOverrides(opts) },
		func() error { return KeepProjectLegacyCopy(opts) },
	} {
		if err := write(); !errors.Is(err, ErrNoProjectAnchor) {
			t.Fatalf("write = %v; want ErrNoProjectAnchor", err)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("anchorless writers attempted %d file ops", delta)
	}
}

func TestProjectLegacyCopyOncePerCloneAndCacheRoot(t *testing.T) {
	opts := projectOptions(t)
	original := "{\"overrides\":{\"clone.test\":\"legacy\"},\"future\":{\"v\":1}}\n"
	legacy := seedLegacy(t, opts, original)
	path, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("pure Path created file: %v", err)
	}
	cfg, err := loadProjectConfig(opts)
	if err != nil || cfg.Overrides["clone.test"] != "legacy" {
		t.Fatalf("migrated = %+v, %v", cfg, err)
	}
	marker, err := ProjectLegacyCopy(opts)
	if err != nil || marker == nil || marker.Source != legacy {
		t.Fatalf("marker = %+v, %v", marker, err)
	}
	if _, err := time.Parse(time.RFC3339, marker.CopiedAt); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(legacy)
	if err != nil || string(raw) != original {
		t.Fatalf("legacy changed: %s, %v", raw, err)
	}
	r := NewResolver(opts, nil, nil, nil)
	if err := r.Unset("clone.test", SetOptions{ExplicitScope: ScopeProject}); err != nil {
		t.Fatal(err)
	}
	seedLegacy(t, opts, `{"overrides":{"clone.test":"later"}}`)
	cfg, err = loadProjectConfig(opts)
	if err != nil || len(cfg.Overrides) != 0 || cfg.LegacyCopy == nil {
		t.Fatalf("reset re-copied or lost marker: %+v, %v", cfg, err)
	}
	other := opts
	other.ProjectRoot = t.TempDir()
	cfg, err = loadProjectConfig(other)
	if err != nil || cfg.Overrides["clone.test"] != "later" {
		t.Fatalf("second clone = %+v, %v", cfg, err)
	}
	secondCache := opts
	secondCache.CacheHome = t.TempDir()
	secondLegacy := seedLegacy(t, secondCache, `{"overrides":{"clone.test":"second-cache"}}`)
	cfg, err = loadProjectConfig(secondCache)
	if err != nil || cfg.Overrides["clone.test"] != "second-cache" || cfg.LegacyCopy.Source != secondLegacy {
		t.Fatalf("second cache = %+v, %v", cfg, err)
	}
	// Even clearing the in-process memo simulates a new process: an existing
	// clone file, including an empty one, still prevents a second copy.
	projectMigrations.Delete(path)
	cfg, err = loadProjectConfig(opts)
	if err != nil || len(cfg.Overrides) != 0 {
		t.Fatalf("existing clone re-copied: %+v, %v", cfg, err)
	}
}

func TestProjectConcurrentFirstAccessCopiesOnce(t *testing.T) {
	opts := projectOptions(t)
	seedLegacy(t, opts, `{"overrides":{"clone.test":"legacy"}}`)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	before := wsstate.FileIOCounters()["file_io_atomic_replace"]
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			cfg, err := loadProjectConfig(opts)
			if err == nil && (cfg.LegacyCopy == nil || cfg.Overrides["clone.test"] != "legacy") {
				err = errors.New("missing migrated values")
			}
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := wsstate.FileIOCounters()["file_io_atomic_replace"] - before; n != 1 {
		t.Fatalf("migration published %d times", n)
	}
}

func TestProjectMigrationErrorNamesBothPaths(t *testing.T) {
	opts := projectOptions(t)
	legacy := seedLegacy(t, opts, `{"overrides":`)
	path, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Load(opts)
	if err == nil || !strings.Contains(err.Error(), legacy) || !strings.Contains(err.Error(), path) {
		t.Fatalf("load error = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed copy published: %v", err)
	}
	seedLegacy(t, opts, `{"overrides":{"clone.test":"fixed"}}`)
	cfg, err := loadProjectConfig(opts)
	if err != nil || cfg.Overrides["clone.test"] != "fixed" {
		t.Fatalf("retry = %+v, %v", cfg, err)
	}
}

func TestProjectConcurrentIndependentMemosPreserveWinner(t *testing.T) {
	opts := projectOptions(t)
	seedLegacy(t, opts, `{"overrides":{"clone.test":"legacy"}}`)
	path, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := acquireConfigLock(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	results := make(chan error, 2)
	before := wsstate.FileIOCounters()["file_io_config_lock"]
	writes := wsstate.FileIOCounters()["file_io_atomic_replace"]
	for i := 0; i < 2; i++ {
		// Independent memo entries model separate CLI/daemon address spaces.
		projectMigrations.Delete(path)
		wg.Add(1)
		go func() { defer wg.Done(); results <- ensureProjectMigrated(opts, path) }()
		want := before + int64(i) + 1
		wstestutil.Wait(t, "migration reached file lock", func() (bool, string) {
			n := wsstate.FileIOCounters()["file_io_config_lock"]
			return n >= want, fmt.Sprintf("lock attempts %d, want %d", n, want)
		})
	}
	// Both contenders passed the initial absence check before this clone edit.
	winner := []byte(`{"overrides":{"clone.test":"winner-edit"}}`)
	if err := os.WriteFile(path, winner, 0600); err != nil {
		t.Fatal(err)
	}
	unlock()
	unlock = nil
	wg.Wait()
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != string(winner) {
		t.Fatalf("winner overwritten: %s, %v", raw, err)
	}
	if n := wsstate.FileIOCounters()["file_io_atomic_replace"] - writes; n != 0 {
		t.Fatalf("losers published %d times", n)
	}
}
