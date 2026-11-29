package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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
		// The runner normalizes a lead root to its enclosing git toplevel: a
		// state dir inside a checkout records that checkout, which must not
		// be handed off forever.
		{"enclosing checkout", state, want, false},
		{"filesystem root", string(filepath.Separator), want, false},
		{"project root", filepath.Join(string(filepath.Separator), "src", "proj"), want, true},
		{"sibling prefix", filepath.Join(state, "companion", "workspace2"), want, true},
		{"inside the workspace", filepath.Join(want, "sub"), want, true},
		{"parent's sibling", filepath.Join(state + "x"), want, true},
	} {
		if got := companionRootStale(tc.have, tc.want); got != tc.stale {
			t.Errorf("%s: companionRootStale(%q, %q) = %v, want %v", tc.name, tc.have, tc.want, got, tc.stale)
		}
	}

	// A directory whose name opens with ".." is a descendant, not a parent.
	if !dirContains(state, filepath.Join(state, "..cache")) {
		t.Fatal(`a "..cache" child must count as contained`)
	}
	if dirContains(state, filepath.Join(state, "..", "other")) {
		t.Fatal("a path that leaves the parent must not count as contained")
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
	// The record names the state dir through a symlink; the target is the
	// resolved path. Same place: not stale.
	if companionRootStale(link, want) {
		t.Fatal("a symlinked spelling of the enclosing dir was treated as stale")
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
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
	if got := rt.workspaceRoot(); got != want {
		t.Fatalf("workspaceRoot = %q, want %q", got, want)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("workspaceRoot must touch no filesystem: %v", err)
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
