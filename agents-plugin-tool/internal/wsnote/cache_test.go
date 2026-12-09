package wsnote

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestReadPathsDoesNotEnsureStores(t *testing.T) {
	root, linked := twoWorktreesFixture(t)
	cache, config := filepath.Join(t.TempDir(), "absent-cache"), filepath.Join(t.TempDir(), "absent-config")
	opts := wsstate.Options{CacheHome: cache}
	paths, err := ReadPaths(root, wsconfig.Options{ConfigHome: config}, opts)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ReadPaths(linked, wsconfig.Options{ConfigHome: config}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if paths[LayerClone] != other[LayerClone] || paths[LayerWorktree] == other[LayerWorktree] || paths[LayerClone] == paths[LayerWorktree] {
		t.Fatalf("layer identities: %v %v", paths, other)
	}
	c := NewCache()
	for layer, path := range paths {
		if _, err := c.Read(path, layer == LayerRepo, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{cache, config, RepoDir(root)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("read created %s: %v", path, err)
		}
	}
	layout, _, _, err := wsstate.NewManager(opts).Ensure(root)
	if err != nil {
		t.Fatal(err)
	}
	if paths[LayerWorktree] != filepath.Join(layout.WorktreeDir, "notes.json") || paths[LayerClone] != filepath.Join(layout.SharedDir, "notes.json") {
		t.Fatalf("read paths differ from writer paths: %v %+v", paths, layout)
	}
}

func TestCachePublishesMutationsWithoutRereads(t *testing.T) {
	for _, repo := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "repo"}[repo], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "notes")
			reads := 0
			c := NewCache()
			c.loadFile = func(path string) (map[string]Record, error) { reads++; return Load(path) }
			c.loadRepo = func(path string) (map[string]Record, error) { reads++; return RepoLoad(path) }
			read := func(force bool) []Record {
				t.Helper()
				rows, err := c.Read(path, repo, force)
				if err != nil {
					t.Fatal(err)
				}
				return rows
			}
			write := func(records []Record, cached bool) {
				t.Helper()
				var cache *Cache
				if cached {
					cache = c
				}
				var err error
				if repo {
					_, err = RepoWrite(path, records, cache)
				} else {
					_, err = Write(path, records, cache)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			visible := func(value bool) {
				t.Helper()
				var err error
				if repo {
					err = RepoSetVisible(path, []string{"a"}, value, c)
				} else {
					err = SetVisible(path, []string{"a"}, value, c)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			read(false)
			write([]Record{{Key: "a", Value: "first", Priority: 2, WrittenAt: "2026-11-17T00:00:00Z"}}, true)
			visible(false)
			write([]Record{{Key: "a", Value: "updated", Priority: 3, WrittenAt: "2026-11-17T01:00:00Z"}, {Key: "b", Value: "second", Priority: 0}}, true)
			rows := read(false)
			if len(rows) != 2 || rows[0].Key != "a" || rows[0].Visible || rows[0].Value != "updated" || reads != 1 {
				t.Fatalf("published write/mute = %+v, reads=%d", rows, reads)
			}
			visible(true)
			var err error
			if repo {
				err = RepoErase(path, []string{"b", "absent"}, c)
			} else {
				err = Erase(path, []string{"b", "absent"}, c)
			}
			if err != nil {
				t.Fatal(err)
			}
			rows = read(false)
			if len(rows) != 1 || !rows[0].Visible || reads != 1 {
				t.Fatalf("published unmute/erase = %+v reads=%d", rows, reads)
			}
			// Standalone writers deliberately do not publish to this daemon.
			write([]Record{{Key: "external", Value: "outside daemon", Priority: 9}}, false)
			rows = read(false)
			wantReads, wantLen := 1, 1
			if repo {
				wantReads, wantLen = 2, 2
			}
			if reads != wantReads || len(rows) != wantLen {
				t.Fatalf("external open = %+v reads=%d", rows, reads)
			}
			rows = read(true)
			if reads != wantReads+1 || len(rows) != 2 || rows[0].Key != "external" {
				t.Fatalf("explicit refresh = %+v reads=%d", rows, reads)
			}
			copy := append([]Record(nil), rows...)
			rows[0].Value = "browser copy"
			if !reflect.DeepEqual(read(false), copy) {
				t.Fatal("caller mutated retained cache")
			}
		})
	}
}

func TestCacheRepoFingerprintSeesInPlaceEdits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo-notes")
	if _, err := RepoWrite(dir, []Record{{Key: "a", Value: "original"}}); err != nil {
		t.Fatal(err)
	}
	c := NewCache()
	if _, err := c.Read(dir, true, false); err != nil {
		t.Fatal(err)
	}
	// Directory names do not change. Size detects this regardless of clock granularity.
	if err := os.WriteFile(filepath.Join(dir, repoKeyFilename("a")), []byte(`{"key":"a","value":"in-place changed contents"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := c.Read(dir, true, false)
	if err != nil || len(rows) != 1 || rows[0].Value != "in-place changed contents" {
		t.Fatalf("in-place = %+v %v", rows, err)
	}
	if err := os.Remove(filepath.Join(dir, repoKeyFilename("a"))); err != nil {
		t.Fatal(err)
	}
	if rows, err := c.Read(dir, true, false); err != nil || len(rows) != 0 {
		t.Fatalf("deletion = %+v %v", rows, err)
	}
}

func TestExposeToWorkersRoundTripsAllLayersAndSetVisiblePreserves(t *testing.T) {
	opts := isolatedNoteEnv(t)
	root := initGitFixture(t)
	machinePath, err := MachinePath(opts)
	if err != nil {
		t.Fatalf("MachinePath: %v", err)
	}
	clonePath, err := ClonePath(root)
	if err != nil {
		t.Fatalf("ClonePath: %v", err)
	}
	worktreePath, err := WorktreePath(root)
	if err != nil {
		t.Fatalf("WorktreePath: %v", err)
	}
	repoDir := RepoDir(root)

	c := NewCache()
	for _, tc := range []struct {
		name string
		path string
		repo bool
	}{
		{"machine", machinePath, false},
		{"clone", clonePath, false},
		{"worktree", worktreePath, false},
		{"repo", repoDir, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := Record{Key: "rule", Value: "v1", Priority: 1, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true}
			if tc.repo {
				if _, err := RepoWrite(tc.path, []Record{rec}, c); err != nil {
					t.Fatalf("RepoWrite: %v", err)
				}
				if err := RepoSetVisible(tc.path, []string{"rule"}, false, c); err != nil {
					t.Fatalf("RepoSetVisible(false): %v", err)
				}
				if err := RepoSetVisible(tc.path, []string{"rule"}, true, c); err != nil {
					t.Fatalf("RepoSetVisible(true): %v", err)
				}
			} else {
				if _, err := Write(tc.path, []Record{rec}, c); err != nil {
					t.Fatalf("Write: %v", err)
				}
				if err := SetVisible(tc.path, []string{"rule"}, false, c); err != nil {
					t.Fatalf("SetVisible(false): %v", err)
				}
				if err := SetVisible(tc.path, []string{"rule"}, true, c); err != nil {
					t.Fatalf("SetVisible(true): %v", err)
				}
			}
			// Check disk round-trip and cache publication both preserve ExposeToWorkers across SetVisible.
			rows, err := c.Read(tc.path, tc.repo, false)
			if err != nil || len(rows) != 1 || !rows[0].ExposeToWorkers || !rows[0].Visible {
				t.Fatalf("after SetVisible cache rows = %+v, err=%v", rows, err)
			}
			var disk map[string]Record
			if tc.repo {
				disk, err = RepoLoad(tc.path)
			} else {
				disk, err = Load(tc.path)
			}
			if err != nil || !disk["rule"].ExposeToWorkers {
				t.Fatalf("after SetVisible disk = %+v, err=%v", disk, err)
			}

			// Overwriting with ExposeToWorkers: false clears it.
			clearRec := Record{Key: "rule", Value: "v2", Priority: 1, WrittenAt: "2026-12-01T01:00:00Z", ExposeToWorkers: false}
			if tc.repo {
				if _, err := RepoWrite(tc.path, []Record{clearRec}, c); err != nil {
					t.Fatalf("RepoWrite clear: %v", err)
				}
			} else {
				if _, err := Write(tc.path, []Record{clearRec}, c); err != nil {
					t.Fatalf("Write clear: %v", err)
				}
			}
			rows, err = c.Read(tc.path, tc.repo, false)
			if err != nil || len(rows) != 1 || rows[0].ExposeToWorkers || rows[0].Value != "v2" {
				t.Fatalf("after overwrite clear cache rows = %+v, err=%v", rows, err)
			}
		})
	}
}

func TestWorkerNotesBlockOrderingFilteringWarmCacheAndDegradation(t *testing.T) {
	configHome := t.TempDir()
	cacheHome := t.TempDir()
	cfg := wsconfig.Options{ConfigHome: configHome}
	state := wsstate.Options{CacheHome: cacheHome}
	root := initGitFixture(t)

	c := NewCache()
	// Empty returns "" and nil error.
	got, err := WorkerNotesBlock(c, root, cfg, state)
	if err != nil || got != "" {
		t.Fatalf("empty WorkerNotesBlock = (%q, %v), want (\"\", nil)", got, err)
	}

	paths, err := ReadPaths(root, cfg, state)
	if err != nil {
		t.Fatalf("ReadPaths: %v", err)
	}
	if _, err := Write(paths[LayerMachine], []Record{
		{Key: "m.low", Value: "m-low-val", Priority: -5, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
		{Key: "m.high", Value: "m-high-val", Priority: 0, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
		{Key: "m.private", Value: "lead-only", Priority: 99, WrittenAt: "2026-12-01T00:00:00Z"},
		{Key: "m.muted", Value: "muted-rule", Priority: 50, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
	}, c); err != nil {
		t.Fatalf("Write machine: %v", err)
	}
	if err := SetVisible(paths[LayerMachine], []string{"m.muted"}, false, c); err != nil {
		t.Fatalf("SetVisible machine: %v", err)
	}
	if _, err := Write(paths[LayerClone], []Record{
		{Key: "c.rule", Value: "clone-val", Priority: 10, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
		{Key: "c.private", Value: "clone-lead", Priority: 20, WrittenAt: "2026-12-01T00:00:00Z"},
	}, c); err != nil {
		t.Fatalf("Write clone: %v", err)
	}
	if _, err := Write(paths[LayerWorktree], []Record{
		{Key: "w.rule", Value: "wt-val", Priority: 5, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
	}, c); err != nil {
		t.Fatalf("Write worktree: %v", err)
	}
	if _, err := RepoWrite(paths[LayerRepo], []Record{
		{Key: "r.rule", Value: "repo-val", Priority: 7, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
	}, c); err != nil {
		t.Fatalf("RepoWrite: %v", err)
	}

	fileReads := 0
	repoReads := 0
	c.SetLoaders(
		func(p string) (map[string]Record, error) { fileReads++; return Load(p) },
		func(p string) (map[string]Record, error) { repoReads++; return RepoLoad(p) },
	)

	got, err = WorkerNotesBlock(c, root, cfg, state)
	if err != nil {
		t.Fatalf("WorkerNotesBlock: %v", err)
	}
	want := strings.Join([]string{
		"# Worker Notes",
		"Binding operating rules exposed to spawned workers. An agent you spawn receives this block too.",
		"- [machine] m.high: m-high-val",
		"- [machine] m.low: m-low-val",
		"- [clone] c.rule: clone-val",
		"- [repo] r.rule: repo-val",
		"- [worktree] w.rule: wt-val",
	}, "\n")
	if got != want {
		t.Fatalf("WorkerNotesBlock =\n%s\nwant:\n%s", got, want)
	}
	// Local layers were published by Write/SetVisible; warm read performs zero file reads.
	if fileReads != 0 {
		t.Fatalf("warm WorkerNotesBlock fileReads = %d, want 0", fileReads)
	}
	// A second warm call performs zero file or repo reads.
	beforeRepo := repoReads
	if got2, err := WorkerNotesBlock(c, root, cfg, state); err != nil || got2 != want {
		t.Fatalf("second WorkerNotesBlock = (%q, %v)", got2, err)
	}
	if fileReads != 0 || repoReads != beforeRepo {
		t.Fatalf("second warm call read disk: fileReads=%d repoReads=%d->%d", fileReads, beforeRepo, repoReads)
	}

	// Empty root resolves machine notes only with no error.
	gotEmptyRoot, err := WorkerNotesBlock(c, "", cfg, state)
	if err != nil {
		t.Fatalf("WorkerNotesBlock empty root err = %v, want nil", err)
	}
	wantEmptyRoot := strings.Join([]string{
		"# Worker Notes",
		"Binding operating rules exposed to spawned workers. An agent you spawn receives this block too.",
		"- [machine] m.high: m-high-val",
		"- [machine] m.low: m-low-val",
	}, "\n")
	if gotEmptyRoot != wantEmptyRoot {
		t.Fatalf("WorkerNotesBlock empty root =\n%s\nwant:\n%s", gotEmptyRoot, wantEmptyRoot)
	}

	// Partial error degrades to surviving layers and returns joined error.
	brokenCache := NewCache()
	brokenCache.SetLoaders(
		func(p string) (map[string]Record, error) {
			if p == paths[LayerClone] {
				return nil, errors.New("boom")
			}
			return Load(p)
		},
		nil,
	)
	partial, err := WorkerNotesBlock(brokenCache, root, cfg, state)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("partial error = %v, want boom", err)
	}
	if !strings.Contains(partial, "- [machine] m.high: m-high-val") || strings.Contains(partial, "c.rule") {
		t.Fatalf("partial degraded block unexpected:\n%s", partial)
	}
}

func TestPathsForDistinctOptionsOnSameRootDoNotEvict(t *testing.T) {
	root := initGitFixture(t)
	c := NewCache()
	cfgA := wsconfig.Options{ConfigHome: t.TempDir()}
	cfgB := wsconfig.Options{ConfigHome: t.TempDir()}
	stateA := wsstate.Options{CacheHome: t.TempDir()}
	stateB := wsstate.Options{CacheHome: t.TempDir()}

	pathsA, err := c.PathsFor(root, cfgA, stateA, false)
	if err != nil {
		t.Fatalf("PathsFor A: %v", err)
	}
	pathsB, err := c.PathsFor(root, cfgB, stateB, false)
	if err != nil {
		t.Fatalf("PathsFor B: %v", err)
	}
	if pathsA[LayerMachine] == pathsB[LayerMachine] || pathsA[LayerClone] == pathsB[LayerClone] {
		t.Fatalf("distinct options collided: A=%v B=%v", pathsA, pathsB)
	}
	if len(c.paths) != 2 {
		t.Fatalf("cached path entries = %d, want 2 (no eviction)", len(c.paths))
	}
}
