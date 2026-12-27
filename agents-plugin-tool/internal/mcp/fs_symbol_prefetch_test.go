package mcp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fsSymbolBindWrites binds fx's server to direct fs.write/fs.edit at level
// (wsfs.AuthorityFull or wsfs.AuthorityWorkdirWrite), rooted and resolved at
// fx.root, without approval or a mutation record; scratch is the session's
// scratchpad (the zero value for none). Call it before the fixture's first
// tool call.
func fsSymbolBindWrites(t *testing.T, fx *fsFixture, level wsfs.Authority, scratch wsfs.ScratchBinding) {
	t.Helper()
	fx.s.fileWrites = &FileWriteSession{Root: fx.root, Cwd: fx.root, Authority: level, Scratch: scratch}
}

// fsSymbolIndexKey resolves the code index manager's snapshot key for fx's
// worktree as code.symbols does: the canonical worktree root and its clone's
// shared directory.
func fsSymbolIndexKey(t *testing.T, fx *fsFixture) (root, sharedDir string) {
	t.Helper()
	state := fx.s.stateOptions()
	state.Env = fsSymbolGitEnv(fx.s.environ(), "")
	layout, _, worktree, err := wsstate.NewManager(state).Resolve(fx.root)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(worktree.WorktreePath), layout.SharedDir
}

// fsSymbolInjected is the manager fsSymbolInjectManager gave fx.
func fsSymbolInjected(t *testing.T, fx *fsFixture) *wscodeindex.Manager {
	t.Helper()
	m := fx.s.existingCodeIndexManager()
	if m == nil {
		t.Fatal("no code index manager")
	}
	return m
}

// fsSymbolMustCall runs a tool call that must succeed.
func fsSymbolMustCall(t *testing.T, fx *fsFixture, name string, args map[string]any) string {
	t.Helper()
	text, failed := fx.call(name, args)
	if failed {
		t.Fatalf("%s %v failed: %s", name, args, text)
	}
	return text
}

// fsSymbolHelloDefs is the fn definitions matching Hello in the worktree.
func fsSymbolHelloDefs(t *testing.T, fx *fsFixture) []string {
	t.Helper()
	return fsSymbolDefNames(fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn")))
}

// A same-manager fs.edit or fs.write followed at once by code.symbols shows the
// change, under both write authorities, and each write bumps the root's
// hint generation, so the freshness comes from the hint rather than an
// expired snapshot TTL.
func TestFSSymbolWriteAndEditThenGrepSeeChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		level wsfs.Authority
	}{
		{"full", wsfs.AuthorityFull},
		{"workdir-write", wsfs.AuthorityWorkdirWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := fsSymbolGoFixture(t)
			fsSymbolBindWrites(t, fx, tc.level, wsfs.ScratchBinding{})
			mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloOne() {}\n")
			fsSymbolCommit(t, fx.root)
			m := fsSymbolInjected(t, fx)
			root, shared := fsSymbolIndexKey(t, fx)

			if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloOne"}) {
				t.Fatalf("warm defs %q", got)
			}
			gen0, _ := m.WatchGeneration(root, shared)

			fsSymbolMustCall(t, fx, "fs.edit", map[string]any{"path": "a.go", "edits": []any{
				map[string]any{"oldText": "HelloOne", "newText": "HelloTwo"},
			}})
			gen1, _ := m.WatchGeneration(root, shared)
			if gen1 <= gen0 {
				t.Fatalf("fs.edit did not bump the hint generation: %d -> %d", gen0, gen1)
			}
			if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloTwo"}) {
				t.Fatalf("after fs.edit defs %q", got)
			}

			fsSymbolMustCall(t, fx, "fs.write", map[string]any{"path": "a.go", "content": "package a\n\nfunc HelloThree() {}\n"})
			gen2, _ := m.WatchGeneration(root, shared)
			if gen2 <= gen1 {
				t.Fatalf("fs.write did not bump the hint generation: %d -> %d", gen1, gen2)
			}
			if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloThree"}) {
				t.Fatalf("after fs.write defs %q", got)
			}

			fsSymbolMustCall(t, fx, "fs.write", map[string]any{"path": "sub/b.go", "content": "package sub\n\nfunc HelloFour() {}\n"})
			if gen3, _ := m.WatchGeneration(root, shared); gen3 <= gen2 {
				t.Fatalf("new file fs.write did not bump the hint generation: %d -> %d", gen2, gen3)
			}
			if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloFour", "HelloThree"}) {
				t.Fatalf("after new file defs %q", got)
			}
		})
	}
}

// A write never creates a code index manager, and a write under a root the
// manager has not searched registers nothing and opens no store.
func TestFSSymbolHintLeavesColdManagerAndRootCold(t *testing.T) {
	t.Parallel()
	t.Run("no manager", func(t *testing.T) {
		t.Parallel()
		fx := newParallelFSFixture(t, "codex")
		fsSymbolBindWrites(t, fx, wsfs.AuthorityFull, wsfs.ScratchBinding{})
		fsSymbolMustCall(t, fx, "fs.write", map[string]any{"path": "a.go", "content": "package a\n\nfunc HelloOne() {}\n"})
		fsSymbolMustCall(t, fx, "fs.edit", map[string]any{"path": "a.go", "edits": []any{
			map[string]any{"oldText": "HelloOne", "newText": "HelloTwo"},
		}})
		if fsSymbolManagerCreated(fx.s) {
			t.Fatal("a write created the code index manager")
		}
	})
	t.Run("cold root", func(t *testing.T) {
		t.Parallel()
		fx := fsSymbolGoFixture(t)
		fsSymbolBindWrites(t, fx, wsfs.AuthorityWorkdirWrite, wsfs.ScratchBinding{})
		mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloOne() {}\n")
		fsSymbolCommit(t, fx.root)
		fsSymbolMustCall(t, fx, "fs.write", map[string]any{"path": "a.go", "content": "package a\n\nfunc HelloTwo() {}\n"})
		fsSymbolMustCall(t, fx, "fs.edit", map[string]any{"path": "a.go", "edits": []any{
			map[string]any{"oldText": "HelloTwo", "newText": "HelloThree"},
		}})
		root, shared := fsSymbolIndexKey(t, fx)
		if gen, watching := fsSymbolInjected(t, fx).WatchGeneration(root, shared); gen != 0 || watching {
			t.Fatalf("a write registered a cold root: gen %d watching %v", gen, watching)
		}
		if _, err := os.Stat(filepath.Join(shared, "code-index.sqlite")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("a write opened the clone store: %v", err)
		}
		// The first search still indexes the written content.
		if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloThree"}) {
			t.Fatalf("first search defs %q", got)
		}
	})
}

// Scratch occupancy accounting is unchanged by the composed write hint: a
// scratch write still counts, a worktree write does not, and both leave the
// warm index answering the worktree's current content.
func TestFSWriteHintKeepsScratchOccupancy(t *testing.T) {
	t.Parallel()
	const rootReplyID = "hintscratchtest"
	fx := fsSymbolGoFixture(t)
	scratch := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: rootReplyID, ReplyID: "own"}
	wsstate.ForgetScratchOccupancy(rootReplyID)
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy(rootReplyID) })
	fsSymbolBindWrites(t, fx, wsfs.AuthorityWorkdirWrite, scratch)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloOne() {}\n")
	fsSymbolCommit(t, fx.root)
	if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloOne"}) {
		t.Fatalf("warm defs %q", got)
	}

	note := filepath.Join(scratch.SessionDir(), "note.go")
	fsSymbolMustCall(t, fx, "fs.write", map[string]any{"path": note, "content": "package n\n\nfunc HelloScratch() {}\n"})
	want := int64(len("package n\n\nfunc HelloScratch() {}\n"))
	if n, _ := wsstate.ScratchOccupancy(rootReplyID); n != want {
		t.Fatalf("scratch occupancy %d after a scratch write, want %d", n, want)
	}
	fsSymbolMustCall(t, fx, "fs.edit", map[string]any{"path": note, "edits": []any{
		map[string]any{"oldText": "HelloScratch", "newText": "HelloScratchy"},
	}})
	if n, _ := wsstate.ScratchOccupancy(rootReplyID); n != want+1 {
		t.Fatalf("scratch occupancy %d after a scratch edit, want %d", n, want+1)
	}

	fsSymbolMustCall(t, fx, "fs.edit", map[string]any{"path": "a.go", "edits": []any{
		map[string]any{"oldText": "HelloOne", "newText": "HelloTwo"},
	}})
	if n, _ := wsstate.ScratchOccupancy(rootReplyID); n != want+1 {
		t.Fatalf("a worktree edit changed scratch occupancy to %d", n)
	}
	if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloTwo"}) {
		t.Fatalf("after edit defs %q", got)
	}
}

// A write-hinted refresh honors the writing session's guard: a protected
// dirty file hinted under a warm root never enters the shared index, while
// the same refresh indexes the public edit.
func TestFSSymbolProtectedDirtyFileStaysOutAfterWriteHint(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	blobDir := fsSymbolGrammarBlobDir(t) // before the fixture replaces HOME
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolUseGoGrammar(t, fx, blobDir)
	fsSymbolBindWrites(t, fx, wsfs.AuthorityFull, wsfs.ScratchBinding{})
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloPublic() {}\n")
	fsSymbolCommit(t, fx.root)
	root, shared := fsSymbolIndexKey(t, fx)
	t.Setenv("GH_CONFIG_DIR", filepath.Join(root, "ghconf"))
	if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloPublic"}) {
		t.Fatalf("warm defs %q", got)
	}

	protected := filepath.Join(root, "ghconf", "fresh.go")
	mustWrite(t, filepath.Dir(protected), filepath.Base(protected), "package ghconf\n\nfunc HelloFresh() {}\n")
	if text, failed := fx.call("fs.write", map[string]any{"path": protected, "content": "package ghconf\n"}); !failed {
		t.Fatalf("the write protection admitted a credential path: %s", text)
	}
	fsSymbolMustCall(t, fx, "fs.edit", map[string]any{"path": "a.go", "edits": []any{
		map[string]any{"oldText": "HelloPublic", "newText": "HelloPublicTwo"},
	}})
	// The write hook's own entry point, for the protected path the model
	// write protection refused above (as a host write would hint it).
	fx.s.hintCodeIndexWrite(protected, fx.key)
	if got := fsSymbolHelloDefs(t, fx); !slices.Equal(got, []string{"HelloPublicTwo"}) {
		t.Fatalf("after edit defs %q", got)
	}

	// The shared index itself, read without any Include, holds no row of
	// the protected file.
	opts, ok := fx.s.fsSymbolWritePrefetch(fx.key, root, shared)
	if !ok {
		t.Fatal("no prefetch options for a warm root")
	}
	res, err := fsSymbolInjected(t, fx).Search(context.Background(), opts, wscodeindex.Query{Pattern: "Hello", Kinds: []string{"fn"}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, row := range res.Rows {
		names = append(names, row.QName)
		if strings.Contains(row.Path, "ghconf") {
			t.Fatalf("protected row %s %s entered the shared index", row.Path, row.QName)
		}
	}
	if !slices.Contains(names, "HelloPublicTwo") {
		t.Fatalf("shared index rows %q lack the public edit", names)
	}
}

// Prepared prefetch Options carry the snapshot's exact configuration, a
// fresh guarded opener equivalent to code.symbols', and an owned Env; the
// watcher factory is detached from the request that built it.
func TestFSSymbolPrefetchOptionsAreGuardedAndDetached(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "public.go", "package p\n")
	mustWrite(t, fx.root, "ghconf/hosts.go", "package ghconf\n")
	root, shared := fsSymbolIndexKey(t, fx)
	t.Setenv("GH_CONFIG_DIR", filepath.Join(root, "ghconf"))

	checkOpts := func(label string, opts wscodeindex.Options, cacheRoot string) {
		t.Helper()
		if opts.Root != root || opts.SharedDir != shared || opts.CacheRoot != cacheRoot || opts.Disabled || opts.WatchPrefetch != nil {
			t.Fatalf("%s: options %+v", label, opts)
		}
		ceiling := false
		for _, kv := range opts.Env {
			if strings.HasPrefix(strings.ToUpper(kv), "GIT_") && kv != "GIT_CEILING_DIRECTORIES="+filepath.Dir(root) {
				t.Fatalf("%s: env keeps %s", label, kv)
			}
			ceiling = ceiling || kv == "GIT_CEILING_DIRECTORIES="+filepath.Dir(root)
		}
		if !ceiling {
			t.Fatalf("%s: env lacks the ceiling", label)
		}
		if f, err := opts.OpenDirty(filepath.Join(root, "ghconf", "hosts.go")); f != nil || !errors.Is(err, fs.ErrNotExist) {
			if f != nil {
				f.Close()
			}
			t.Fatalf("%s: protected open = %v, %v; want fs.ErrNotExist", label, f, err)
		}
		f, err := opts.OpenDirty(filepath.Join(root, "public.go"))
		if err != nil {
			t.Fatalf("%s: public open: %v", label, err)
		}
		f.Close()
	}

	cacheRoot, err := wsstate.CacheRoot(fx.s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	opts, ok := fx.s.fsSymbolWritePrefetch(fx.key, root, shared)
	if !ok {
		t.Fatal("write prefetch skipped")
	}
	checkOpts("write", opts, cacheRoot)
	again, _ := fx.s.fsSymbolWritePrefetch(fx.key, root, shared)
	if len(opts.Env) == 0 || &opts.Env[0] == &again.Env[0] {
		t.Fatal("two prepared Options share one Env")
	}

	// The watcher factory, built from a request's scope and Env as code.symbols
	// builds it; a later change to the request's Env never reaches it.
	guard := fx.s.newFSCacheGuard(fx.key)
	sc, err := fx.s.newFSSymbolScope(fx.root, fx.root, true, "", newFSProtection(guard))
	if err != nil {
		t.Fatal(err)
	}
	settings := wsconfig.CodeIndexSettings{Enabled: true}
	reqEnv := fsSymbolGitEnv(fx.s.environ(), sc.root)
	spec := newFSSymbolPrefetchSpec(sc.root, sc.layout.SharedDir, sc.layout.CacheRoot, settings, slices.Clone(reqEnv), sc.protection.guard)
	if spec == nil || spec.guard == guard || spec.guard.lineage != nil || spec.guard.exploreLead != nil || !spec.guard.lineageRead {
		t.Fatalf("spec guard is not detached: %+v", spec)
	}
	for i := range reqEnv {
		reqEnv[i] = "GIT_DIR=/elsewhere"
	}
	factoryOpts, ok := spec.options()
	if !ok {
		t.Fatal("factory skipped")
	}
	checkOpts("factory", factoryOpts, sc.layout.CacheRoot)
	if factory := fsSymbolWatchPrefetchFor(sc, settings, reqEnv); (factory != nil) != (runtime.GOOS == "windows") {
		t.Fatalf("watch prefetch factory present=%v on %s", factory != nil, runtime.GOOS)
	}
	// The bounded search's factory exists on every OS, with the request's
	// settings and none of its callbacks or Env, and builds its detached spec
	// lazily so warm hits do not invoke the session lineage callback.
	full := wsconfig.CodeIndexSettings{Enabled: true, MirrorURL: "https://mirror.invalid/", LocalDir: t.TempDir()}
	env := fsSymbolGitEnv(fx.s.environ(), sc.root)
	lineageCalls := 0
	lazyGuard := fx.s.newFSCacheGuard(fx.key)
	lazyGuard.lineage = func() []string {
		lineageCalls++
		return []string{"parent-id"}
	}
	lazyScope, err := fx.s.newFSSymbolScope(fx.root, fx.root, true, "", newFSProtection(lazyGuard))
	if err != nil {
		t.Fatal(err)
	}
	refresh := fsSymbolRefreshFactoryFor(lazyScope, full, env)
	if refresh == nil {
		t.Fatal("no refresh factory")
	}
	if lineageCalls != 0 {
		t.Fatalf("fsSymbolRefreshFactoryFor resolved lineage eagerly (%d calls)", lineageCalls)
	}
	for i := range env {
		env[i] = "GIT_DIR=/elsewhere"
	}
	refreshOpts, err := refresh()
	if err != nil {
		t.Fatal(err)
	}
	if lineageCalls != 1 {
		t.Fatalf("refresh() called lineage %d times, want 1", lineageCalls)
	}
	checkOpts("refresh", refreshOpts, sc.layout.CacheRoot)
	if refreshOpts.MirrorURL != full.MirrorURL || refreshOpts.LocalDir != full.LocalDir ||
		refreshOpts.RefreshFactory != nil || refreshOpts.RefreshWait != 0 {
		t.Fatalf("refresh options %+v", refreshOpts)
	}
	if fsSymbolRefreshFactoryFor(sc, wsconfig.CodeIndexSettings{}, env) != nil {
		t.Fatal("a disabled index prepared a refresh factory")
	}
	if spec := newFSSymbolPrefetchSpec(sc.root, sc.layout.SharedDir, sc.layout.CacheRoot, wsconfig.CodeIndexSettings{}, nil, guard); spec != nil {
		t.Fatal("a disabled index prepared a refresh")
	}
	if spec := newFSSymbolPrefetchSpec(sc.root, sc.layout.SharedDir, sc.layout.CacheRoot, settings, nil, nil); spec != nil {
		t.Fatal("a refresh without a guard was prepared")
	}
}

// fsSymbolWrapRefresh passes every detached refresh's Options through wrap
// until the test ends. The caller must not be parallel.
func fsSymbolWrapRefresh(t *testing.T, wrap func(*wscodeindex.Options)) {
	t.Helper()
	prev := fsSymbolRefreshFactory
	t.Cleanup(func() { fsSymbolRefreshFactory = prev })
	fsSymbolRefreshFactory = func(sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, env []string) func() (wscodeindex.Options, error) {
		factory := prev(sc, settings, env)
		if factory == nil {
			return nil
		}
		return func() (wscodeindex.Options, error) {
			opts, err := factory()
			if err == nil {
				wrap(&opts)
			}
			return opts, err
		}
	}
}

// fsSymbolHoldRefresh blocks every detached refresh at its first dirty file
// open until release is called.
func fsSymbolHoldRefresh(t *testing.T) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	release = sync.OnceFunc(func() { close(gate) })
	fsSymbolWrapRefresh(t, func(opts *wscodeindex.Options) {
		open := opts.OpenDirty
		opts.OpenDirty = func(path string) (*os.File, error) {
			<-gate
			return open(path)
		}
	})
	// Runs before the manager's Close, which joins the held refresh.
	t.Cleanup(release)
	return release
}

// fsSymbolShortWait shortens one refresh wait until restore or the test ends.
func fsSymbolShortWait(t *testing.T, wait *time.Duration) (restore func()) {
	t.Helper()
	prev := *wait
	restore = func() { *wait = prev }
	t.Cleanup(restore)
	*wait = 50 * time.Millisecond
	return restore
}

// fsSymbolBoundedFixture holds one committed and one untracked Go file; the
// untracked one makes a refresh open a file.
func fsSymbolBoundedFixture(t *testing.T) *fsFixture {
	t.Helper()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloKept() {}\n")
	fsSymbolCommit(t, fx.root)
	mustWrite(t, fx.root, "fresh.go", "package a\n\nfunc HelloFresh() {}\n")
	return fx
}

func TestFSSymbolBoundedPatternWaitExpiry(t *testing.T) {
	// Not parallel: replaces the package's refresh wait and factory.
	fx := fsSymbolBoundedFixture(t)
	release := fsSymbolHoldRefresh(t)
	restore := fsSymbolShortWait(t, &fsSymbolPatternRefreshWait)

	out := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))
	if out.IndexStatus != "partial" || out.Counts.Confirmed != 0 || !fsSymbolHasNote(out, wscodeindex.RefreshPartialNote) ||
		!slices.Equal(fsSymbolTextFiles(out), []string{"a.go", "fresh.go"}) || fsSymbolHasNote(out, fsSymbolNoteOutlineRefreshing) {
		t.Fatalf("expired pattern search: %+v", out)
	}
	fsSymbolWantComplete(t, "expired", out, "")

	// The next search joins the released refresh or finds its snapshot.
	restore()
	release()
	warm := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))
	if warm.IndexStatus != "" || warm.Counts.Confirmed != 2 {
		t.Fatalf("after the refresh: %+v", warm)
	}
	fsSymbolWantComplete(t, "after the refresh", warm, fsSymbolNoteCompleteDefs)
}

// fsSymbolWantRefreshingOutline requires both formats of an outline with no
// refreshed index to say so instead of "no matches.".
func fsSymbolWantRefreshingOutline(t *testing.T, fx *fsFixture, status string) {
	t.Helper()
	text := fsSymbolMustCall(t, fx, "code.symbols", map[string]any{"path": "."})
	if !strings.Contains(text, "index_status: "+status+"\n") || strings.Contains(text, "no matches.") ||
		!strings.Contains(text, "\n"+fsSymbolNoteOutlineRefreshing+"\n") {
		t.Fatalf("%s outline text:\n%s", status, text)
	}
	out := fsSymbolCall(t, fx, map[string]any{"path": "."})
	if out.IndexStatus != status || len(out.Rows) != 0 || !fsSymbolHasNote(out, fsSymbolNoteOutlineRefreshing) {
		t.Fatalf("%s outline: %+v", status, out)
	}
	fsSymbolWantComplete(t, status+" outline", out, "")
}

func TestFSSymbolBoundedOutlineWaitExpiry(t *testing.T) {
	// Not parallel: replaces the package's refresh wait and factory.
	fx := fsSymbolBoundedFixture(t)
	release := fsSymbolHoldRefresh(t)
	restore := fsSymbolShortWait(t, &fsSymbolOutlineRefreshWait)
	fsSymbolWantRefreshingOutline(t, fx, "partial")

	restore()
	release()
	out := fsSymbolCall(t, fx, map[string]any{"path": "."})
	if out.IndexStatus != "" || len(out.Rows) != 2 || fsSymbolHasNote(out, fsSymbolNoteOutlineRefreshing) {
		t.Fatalf("after the refresh: %+v", out)
	}
}

func TestFSSymbolBoundedOutlineRecordedFailureIsOffline(t *testing.T) {
	// Not parallel: replaces the package's refresh factory.
	fx := fsSymbolBoundedFixture(t)
	// Git refuses a malformed global config, so every detached refresh fails.
	home := t.TempDir()
	mustWrite(t, home, ".gitconfig", "[broken\n")
	fsSymbolWrapRefresh(t, func(opts *wscodeindex.Options) {
		opts.Env = append(opts.Env, "HOME="+home, "XDG_CONFIG_HOME="+home)
	})
	fsSymbolWantRefreshingOutline(t, fx, "offline")
}

// A credential link that appears after the search's own check is refused by
// the detached refresh's factory, and the call fails rather than degrade.
func TestFSSymbolBoundedRefreshCredentialRefusalFailsTheCall(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment,
	// and the package's refresh factory is replaced.
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	mustWrite(t, fx.root, "public.txt", "public-hit\n")
	fsSymbolCommit(t, fx.root)
	credential, err := wscred.DefaultPath(os.Getenv("WS_CACHE_HOME"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(credential), filepath.Base(credential), "private-hit")
	alias := filepath.Join(fx.root, "alias.txt")

	prev := fsSymbolRefreshFactory
	t.Cleanup(func() { fsSymbolRefreshFactory = prev })
	fsSymbolRefreshFactory = func(sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, env []string) func() (wscodeindex.Options, error) {
		factory := prev(sc, settings, env)
		return func() (wscodeindex.Options, error) {
			if err := os.Link(credential, alias); err != nil {
				t.Errorf("link: %v", err)
			}
			return factory()
		}
	}
	for label, args := range map[string]map[string]any{
		"pattern": {"path": ".", "pattern": "hit", "kind": "fn"},
		"outline": {"path": "."},
		"mixed":   {"path": ".", "pattern": "hit", "kind": []any{"fn", "comment"}},
	} {
		text, failed := fx.call("code.symbols", args)
		if !failed || !strings.Contains(text, "extra hard link") || strings.Contains(text, "private-hit") {
			t.Fatalf("%s: %v %s", label, failed, text)
		}
		if err := os.Remove(alias); err != nil {
			t.Fatalf("%s: the factory did not run: %v", label, err)
		}
	}
}
