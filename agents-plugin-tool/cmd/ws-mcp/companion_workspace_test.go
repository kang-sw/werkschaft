package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionRootStaleGuards(t *testing.T) {
	state := filepath.Join(string(filepath.Separator), "state")
	want := filepath.Join(state, "companion", "workspace")
	for _, tc := range []struct {
		name       string
		have, want string
		stale      bool
	}{
		{"no record root", "", want, false},
		{"no target", want, "", false},
		{"blank record root", "  ", want, false},
		{"already home", want, want, false},
		{"home with trailing separator", want + string(filepath.Separator), want, false},
		{"home with surrounding space", " " + want + " ", want, false},
		// An ancestor outside any checkout (the state dir, $HOME, the
		// filesystem root) is a pre-global root that must migrate.
		{"ancestor state dir", state, want, true},
		{"filesystem root", string(filepath.Separator), want, true},
		{"project root", filepath.Join(string(filepath.Separator), "src", "proj"), want, true},
		{"sibling prefix", filepath.Join(state, "companion", "workspace2"), want, true},
		{"inside the workspace", filepath.Join(want, "sub"), want, true},
		{"parent's sibling", filepath.Join(state + "x"), want, true},
	} {
		if got := companionRootStale(tc.have, tc.want); got != tc.stale {
			t.Errorf("%s: companionRootStale(%q, %q) = %v, want %v", tc.name, tc.have, tc.want, got, tc.stale)
		}
	}
}

// The runner normalizes a lead root to its enclosing git toplevel, so a
// Brain whose workspace sits inside a checkout records that checkout: that
// one ancestor is current. Every other ancestor, $HOME above the cache dir
// included, is stale.
func TestCompanionRootStaleGitToplevel(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	if _, inCheckout := companionGitTop(home); inCheckout {
		t.Skip("the temp dir sits inside a git checkout")
	}
	state := filepath.Join(home, "Library", "Caches", "ws")
	want := filepath.Join(state, "companion", "workspace")
	if err := os.MkdirAll(want, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, have := range []string{home, state, filepath.Join(state, "companion")} {
		if !companionRootStale(have, want) {
			t.Errorf("an ancestor outside any checkout (%q) was treated as current", have)
		}
	}

	if err := os.Mkdir(filepath.Join(state, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if top, ok := companionGitTop(want); !ok || top != state {
		t.Fatalf("companionGitTop = %q, %v; want %q", top, ok, state)
	}
	if companionRootStale(state, want) {
		t.Fatal("the enclosing checkout the runner records was treated as stale")
	}
	for _, have := range []string{home, filepath.Join(state, "companion"), filepath.Join(home, "Library")} {
		if !companionRootStale(have, want) {
			t.Errorf("a non-toplevel ancestor (%q) was treated as current", have)
		}
	}

	// A linked worktree marks its toplevel with a .git file.
	linked := filepath.Join(home, "linked")
	linkedWant := filepath.Join(linked, "cache", "companion", "workspace")
	if err := os.MkdirAll(linkedWant, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if companionRootStale(linked, linkedWant) || !companionRootStale(home, linkedWant) {
		t.Fatal("a linked worktree's toplevel must be current and its parent stale")
	}
}

func TestCompanionRootStaleResolvesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	real := t.TempDir()
	want := filepath.Join(real, "companion", "workspace")
	if err := os.MkdirAll(want, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	// Without a checkout, the state dir is a stale ancestor in any spelling.
	if !companionRootStale(link, want) {
		t.Fatal("a symlinked spelling of a non-checkout ancestor was treated as current")
	}
	// The record names the enclosing checkout through a symlink; the target
	// is the resolved path. Same place: not stale.
	if err := os.Mkdir(filepath.Join(real, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if companionRootStale(link, want) {
		t.Fatal("a symlinked spelling of the enclosing checkout was treated as stale")
	}
	if companionRootStale(filepath.Join(link, "companion", "workspace"), want) {
		t.Fatal("a symlinked spelling of the workspace was treated as stale")
	}
	// A path that cannot be resolved and differs by string is stale.
	if !companionRootStale(filepath.Join(t.TempDir(), "gone"), want) {
		t.Fatal("an unresolvable different root must be stale")
	}
	other := t.TempDir()
	if !companionRootStale(other, want) {
		t.Fatal("an unrelated existing root must be stale")
	}
}

func TestCompanionCanonicalPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	// Only the filesystem root resolves: the rest is cleaned and kept.
	sep := string(filepath.Separator)
	if got, want := companionCanonicalPath(sep+"no-such-ws-root"+sep+"a"+sep+".."+sep+"b"+sep), filepath.Join(sep, "no-such-ws-root", "b"); got != want {
		t.Fatalf("unresolvable path = %q, want the cleaned %q", got, want)
	}
	real := wstestutil.CanonicalTempDir(t)
	link := filepath.Join(t.TempDir(), "cache-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ in, want string }{
		{link, real},
		{link + sep, real},
		// Not yet created: resolves through the deepest existing ancestor.
		{filepath.Join(link, "companion", "workspace"), filepath.Join(real, "companion", "workspace")},
		{filepath.Join(link, "companion", "..", "companion", "scratch"), filepath.Join(real, "companion", "scratch")},
		{real, real},
	} {
		if got := companionCanonicalPath(tc.in); got != tc.want {
			t.Errorf("companionCanonicalPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// The canonical and symlinked spellings of a not-yet-created workspace
	// are the same place.
	if companionRootStale(filepath.Join(link, "companion", "workspace"), filepath.Join(real, "companion", "workspace")) {
		t.Fatal("a symlinked spelling of an uncreated workspace was treated as stale")
	}
}

func TestCompanionWorkspaceRootAndScratchPaths(t *testing.T) {
	dir := t.TempDir()
	var logw bytes.Buffer
	rt := newCompanionRuntime(dir, "", nil, nil, &logw)
	want := filepath.Join(dir, "companion", "workspace")
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.workspaceRoot(); got != filepath.Join(realDir, "companion", "workspace") {
		t.Fatalf("workspaceRoot = %q, want the canonical spelling under %q", got, realDir)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("workspaceRoot must not create the workspace: %v", err)
	}
	// launchRoot is the canonical (symlink-resolved) spelling the runner
	// records; t.TempDir sits under a symlink on macOS (/var -> /private/var).
	got := rt.launchRoot()
	if st, err := os.Stat(want); err != nil || !st.IsDir() || st.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		t.Fatalf("launchRoot must create a private workspace dir: %v %v", st, err)
	}
	if real, err := filepath.EvalSymlinks(want); err != nil || got != real {
		t.Fatalf("launchRoot = %q, want the canonical %q (%v)", got, real, err)
	}
	if companionRootStale(got, rt.workspaceRoot()) || companionRootStale(want, got) {
		t.Fatal("the raw and canonical workspace spellings must compare as the same place")
	}
	// The cached workspaceRoot is the recorded spelling itself, so the stale
	// check's string fast path matches a current Brain without resolving.
	if rt.workspaceRoot() != got {
		t.Fatalf("workspaceRoot %q differs from the recorded launchRoot %q", rt.workspaceRoot(), got)
	}

	// An explicit root (tests) overrides the dedicated workspace and is never
	// created.
	explicit := filepath.Join(t.TempDir(), "explicit")
	pinned := newCompanionRuntime(dir, explicit, nil, nil, nil)
	if pinned.workspaceRoot() != explicit || pinned.launchRoot() != explicit {
		t.Fatalf("explicit root not honored: %q / %q", pinned.workspaceRoot(), pinned.launchRoot())
	}
	if _, err := os.Stat(explicit); !os.IsNotExist(err) {
		t.Fatalf("an explicit root must not be created: %v", err)
	}

	// A state dir that cannot hold the workspace falls back to the state dir.
	blocked := filepath.Join(t.TempDir(), "file-state")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	logw.Reset()
	broken := newCompanionRuntime(blocked, "", nil, nil, &logw)
	if got := broken.launchRoot(); got != blocked {
		t.Fatalf("launchRoot fallback = %q, want the state dir %q", got, blocked)
	}
	if !strings.Contains(logw.String(), "create companion workspace") {
		t.Fatalf("a failed workspace create must be logged: %q", logw.String())
	}

	// The ephemeral pool's scratch parent sits beside the workspace.
	scratch := companionScratchRoot(dir, nil)
	if real, err := filepath.EvalSymlinks(filepath.Join(dir, "companion", "scratch")); err != nil || scratch != real {
		t.Fatalf("scratch root = %q, want the canonical %q (%v)", scratch, real, err)
	}
	if st, err := os.Stat(scratch); err != nil || !st.IsDir() {
		t.Fatalf("scratch root not created: %v", err)
	}
	if again := companionScratchRoot(dir, nil); again != scratch {
		t.Fatalf("scratch root is not stable: %q", again)
	}
	logw.Reset()
	if got := companionScratchRoot(blocked, &logw); got != "" || !strings.Contains(logw.String(), "companion scratch root") {
		t.Fatalf("an uncreatable scratch root = %q (log %q), want \"\" and a log line", got, logw.String())
	}
	if got := companionScratchRoot(blocked, nil); got != "" {
		t.Fatalf("an uncreatable scratch root without a log = %q", got)
	}
}

func TestCompanionBrainLiveContextWithoutDaemon(t *testing.T) {
	rt := newCompanionRuntime(t.TempDir(), "", nil, nil, nil)
	if snap, ok := rt.BrainLiveContext(); ok || len(snap.Roster) != 0 || snap.Focus.View != "" {
		t.Fatalf("no daemon func: BrainLiveContext = %+v, %v; want empty and unavailable", snap, ok)
	}
	stopped := newCompanionRuntime(t.TempDir(), "", nil, func() *wsdashboard.Daemon { return nil }, nil)
	if _, ok := stopped.BrainLiveContext(); ok {
		t.Fatal("a stopped daemon must report the live context unavailable")
	}
	// Without a runner the live hook is not installed (and does not panic).
	stopped.installLiveHook(nil)
}

func TestCompanionMisplacedSettlesAtStateDirFallback(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(state, "companion", "workspace")
	other := t.TempDir()

	// The workspace was never created (launchRoot fell back to the state
	// dir): a Brain rooted at the state dir is settled, not handed off again.
	if companionMisplaced(state, state, want) {
		t.Fatal("a Brain at the state-dir fallback must settle while the workspace cannot be created")
	}
	// Any other root still migrates.
	if !companionMisplaced(other, state, want) {
		t.Fatal("a foreign root must still be misplaced")
	}
	// Once the workspace exists, the fallback Brain migrates into it.
	if err := os.MkdirAll(want, 0o700); err != nil {
		t.Fatal(err)
	}
	if !companionMisplaced(state, state, want) {
		t.Fatal("a state-dir Brain must migrate once the workspace is creatable")
	}
	if companionMisplaced(want, state, want) {
		t.Fatal("a Brain in the workspace is current")
	}
	// A blocked state dir (a file) never yields a workspace: fallback settles.
	blocked := filepath.Join(t.TempDir(), "file-state")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if companionMisplaced(blocked, blocked, companionWorkspacePath(blocked)) {
		t.Fatal("a blocked state dir must settle at the fallback")
	}
}

func TestCompanionRootMisplacedExplicitRootDoesNotSettle(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	explicitRoot := filepath.Join(t.TempDir(), "explicit-missing-root")
	explicitRt := newCompanionRuntime(state, explicitRoot, nil, nil, nil)

	// Even when explicitRoot does not exist on disk yet, an explicit test root
	// never falls back to the state dir, so a Brain at state is misplaced.
	if !explicitRt.rootMisplaced(state) {
		t.Fatal("explicit r.root != \"\" must treat state dir as misplaced even when target dir does not exist")
	}
	if explicitRt.rootMisplaced(explicitRoot) {
		t.Fatal("Brain already at explicit root must not be misplaced")
	}

	// Contrast with the dedicated workspace (r.root == ""): settles at state dir
	// until the workspace directory exists.
	fallbackRt := newCompanionRuntime(state, "", nil, nil, nil)
	if fallbackRt.rootMisplaced(state) {
		t.Fatal("dedicated workspace with missing dir must settle at state-dir fallback")
	}
	if err := os.MkdirAll(fallbackRt.workspaceRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if !fallbackRt.rootMisplaced(state) {
		t.Fatal("dedicated workspace must migrate out of state dir once workspace exists")
	}
}
