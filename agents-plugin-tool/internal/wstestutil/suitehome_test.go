package wstestutil

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const sweepTestPrefix = "ws-mcp-test-cache-"

// reapedPID runs and reaps a short child so its PID is positively gone.
func reapedPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run reaped child: %v\n%s", err, out)
	}
	pid := cmd.ProcessState.Pid()
	if processAlive(pid) {
		t.Skipf("reaped child PID %d was reused before the liveness probe", pid)
	}
	return pid
}

// selfOnlyAlive is a deterministic liveness seam: only this process is alive.
func selfOnlyAlive(pid int) bool { return pid == os.Getpid() }

func mkdirs(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func backdate(t *testing.T, root string, age time.Duration, names ...string) {
	t.Helper()
	old := time.Now().Add(-age)
	for _, name := range names {
		if err := os.Chtimes(filepath.Join(root, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func remainingNames(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

func TestProcessAliveReportsSelfAliveAndReapedChildDead(t *testing.T) {
	t.Parallel()
	if !processAlive(os.Getpid()) {
		t.Fatalf("processAlive(own pid %d) = false", os.Getpid())
	}
	pid := reapedPID(t)
	if processAlive(pid) {
		t.Fatalf("processAlive(reaped pid %d) = true", pid)
	}
}

func TestSuiteHomeSweepRemovesReapedOwnerHomeWithRealLiveness(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dead := sweepTestPrefix + strconv.Itoa(reapedPID(t)) + "-1"
	live := sweepTestPrefix + strconv.Itoa(os.Getpid()) + "-2"
	mkdirs(t, root, dead, live)
	var warn bytes.Buffer
	if got := defaultSuiteHomeSweeper().sweep(root, sweepTestPrefix, &warn); got != 1 {
		t.Errorf("sweep removed %d entries, want 1", got)
	}
	if warn.Len() != 0 {
		t.Errorf("sweep warnings: %s", warn.String())
	}
	if got := remainingNames(t, root); !slices.Equal(got, []string{live}) {
		t.Errorf("remaining entries = %q, want only the live-owner home", got)
	}
}

func TestSuiteHomeSweepClassifiesByPIDAndAge(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const dead = "2147483646"
	self := strconv.Itoa(os.Getpid())
	removedNames := []string{
		sweepTestPrefix + dead + "-111",   // dead owner PID, fresh
		sweepTestPrefix + "123456789",     // legacy, backdated
		sweepTestPrefix + self + "-222",   // live owner, backdated
		sweepTestPrefix + "notapid-333",   // non-PID shape, backdated
		sweepTestPrefix + "99999999999-4", // PID overflow: age only, backdated
	}
	keptNames := []string{
		sweepTestPrefix + self + "-444",     // live owner, fresh
		sweepTestPrefix + dead,              // fresh legacy digits: never PID-classified
		sweepTestPrefix + "-555",            // empty PID field, fresh
		sweepTestPrefix + "99999999999-6",   // PID overflow: age only, fresh
		"ws-gotmp-" + dead + "-666",         // foreign prefix, dead PID shape
		"ws-notes-locks",                    // foreign name
		"ws-mcp-test-config-" + dead + "-7", // sibling suite prefix
	}
	mkdirs(t, root, removedNames...)
	mkdirs(t, root, keptNames...)
	backdate(t, root, suiteHomeStaleAge+time.Hour, removedNames[1:]...)
	backdate(t, root, 2*suiteHomeStaleAge, keptNames[4:]...)
	file := sweepTestPrefix + dead + "-file"
	if err := os.WriteFile(filepath.Join(root, file), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	keptNames = append(keptNames, file)

	sweeper := defaultSuiteHomeSweeper()
	sweeper.alive = selfOnlyAlive
	var warn bytes.Buffer
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != len(removedNames) {
		t.Errorf("sweep removed %d entries, want %d", got, len(removedNames))
	}
	if warn.Len() != 0 {
		t.Errorf("sweep warnings: %s", warn.String())
	}
	slices.Sort(keptNames)
	if got := remainingNames(t, root); !slices.Equal(got, keptNames) {
		t.Errorf("remaining entries = %q, want %q", got, keptNames)
	}
}

func TestSuiteHomeSweepTreatsConcurrentRemovalAsSuccess(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	name := sweepTestPrefix + "42-abc"
	mkdirs(t, root, name)
	sweeper := defaultSuiteHomeSweeper()
	sweeper.alive = selfOnlyAlive
	sweeper.removeAll = func(path string) error {
		// A concurrent sweeper wins the race; the platform reports ENOENT.
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		return &fs.PathError{Op: "unlinkat", Path: path, Err: fs.ErrNotExist}
	}
	var warn bytes.Buffer
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 1 {
		t.Errorf("sweep removed %d entries, want 1", got)
	}
	if warn.Len() != 0 {
		t.Errorf("already-gone entry reported a warning: %s", warn.String())
	}
}

func TestSuiteHomeSweepSkipsEntryVanishedBeforeStat(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	name := sweepTestPrefix + "123456789"
	mkdirs(t, root, name)
	backdate(t, root, 2*suiteHomeStaleAge, name)
	sweeper := defaultSuiteHomeSweeper()
	sweeper.lstat = func(path string) (fs.FileInfo, error) {
		// A concurrent sweeper removes the legacy home after the listing.
		if err := os.RemoveAll(path); err != nil {
			return nil, err
		}
		return os.Lstat(path)
	}
	sweeper.removeAll = func(path string) error {
		t.Errorf("removeAll(%s) called for an entry that vanished before stat", path)
		return nil
	}
	var warn bytes.Buffer
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 0 {
		t.Errorf("sweep removed %d entries, want 0", got)
	}
	if warn.Len() != 0 {
		t.Errorf("vanished entry reported a warning: %s", warn.String())
	}
}

func TestSuiteHomeSweepHonorsPerPrefixCap(t *testing.T) {
	t.Parallel()
	if got := defaultSuiteHomeSweeper().limit; got != 256 {
		t.Fatalf("default sweep cap = %d, want 256", got)
	}
	root := t.TempDir()
	for i := 1; i <= 5; i++ {
		mkdirs(t, root, sweepTestPrefix+strconv.Itoa(i)+"-x")
	}
	sweeper := defaultSuiteHomeSweeper()
	sweeper.alive = func(int) bool { return false }
	sweeper.limit = 3
	var warn bytes.Buffer
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 3 {
		t.Errorf("sweep removed %d entries, want 3", got)
	}
	if got := remainingNames(t, root); len(got) != 2 {
		t.Errorf("remaining entries = %q, want 2", got)
	}
	// The remainder drains on the next sweep.
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 2 {
		t.Errorf("second sweep removed %d entries, want 2", got)
	}
}

func TestSuiteHomeSweepCapsFailuresSeparately(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := 1; i <= 6; i++ {
		mkdirs(t, root, sweepTestPrefix+strconv.Itoa(i)+"-x")
	}
	undeletable := map[string]bool{
		sweepTestPrefix + "1-x": true,
		sweepTestPrefix + "2-x": true,
	}
	sweeper := defaultSuiteHomeSweeper()
	sweeper.alive = func(int) bool { return false }
	sweeper.limit = 3
	sweeper.removeAll = func(path string) error {
		if undeletable[filepath.Base(path)] {
			return &fs.PathError{Op: "unlinkat", Path: path, Err: fs.ErrPermission}
		}
		return os.RemoveAll(path)
	}
	var warn bytes.Buffer
	// Two failures stay under the failure cap, so removals still reach the
	// removal cap regardless of listing order.
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 3 {
		t.Errorf("sweep removed %d entries, want 3", got)
	}
	if got := strings.Count(warn.String(), "remove stale suite home"); got > 2 {
		t.Errorf("removal warnings = %d, want at most 2\n%s", got, warn.String())
	}

	sweeper.removeAll = func(path string) error {
		return &fs.PathError{Op: "unlinkat", Path: path, Err: fs.ErrPermission}
	}
	warn.Reset()
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 0 {
		t.Errorf("all-failing sweep removed %d entries, want 0", got)
	}
	if got := strings.Count(warn.String(), "remove stale suite home"); got != 3 {
		t.Errorf("all-failing sweep attempted %d removals, want failure cap 3\n%s", got, warn.String())
	}
}

func TestNewSuiteHomeCreatesPIDTaggedHomeAfterSweep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	stale := sweepTestPrefix + "999"
	mkdirs(t, root, stale)
	backdate(t, root, suiteHomeStaleAge, stale)
	var warn bytes.Buffer
	home, err := newSuiteHomeIn(root, sweepTestPrefix, true, defaultSuiteHomeSweeper(), &warn)
	if err != nil {
		t.Fatal(err)
	}
	if warn.Len() != 0 {
		t.Errorf("sweep warnings: %s", warn.String())
	}
	name := filepath.Base(home)
	if filepath.Dir(home) != root || !strings.HasPrefix(name, sweepTestPrefix+strconv.Itoa(os.Getpid())+"-") {
		t.Fatalf("home = %q, want %s<pid>-<rand> under %s", home, sweepTestPrefix, root)
	}
	if pid, ok := suiteHomeOwnerPID(strings.TrimPrefix(name, sweepTestPrefix)); !ok || pid != os.Getpid() {
		t.Errorf("suiteHomeOwnerPID(%q) = %d, %v; want own pid", name, pid, ok)
	}
	if got := remainingNames(t, root); !slices.Equal(got, []string{name}) {
		t.Errorf("remaining entries = %q, want only the new home", got)
	}
}

func TestNewSuiteHomeSkipsSweepWhenDisallowed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	stale := sweepTestPrefix + "999"
	mkdirs(t, root, stale)
	backdate(t, root, 2*suiteHomeStaleAge, stale)
	home, err := newSuiteHomeIn(root, sweepTestPrefix, false, defaultSuiteHomeSweeper(), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Base(home), stale}
	slices.Sort(want)
	if got := remainingNames(t, root); !slices.Equal(got, want) {
		t.Errorf("remaining entries = %q, want %q (no sweep)", got, want)
	}
}

func TestSweepAllowedOnlyForTopLevelOrSameProcess(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		sweptBy, self string
		want          bool
	}{
		{"", "100", true},     // top-level test binary
		{"100", "100", true},  // later prefix in the same TestMain
		{"100", "200", false}, // re-exec'd helper child of process 100
	} {
		if got := sweepAllowed(tc.sweptBy, tc.self); got != tc.want {
			t.Errorf("sweepAllowed(%q, %q) = %v, want %v", tc.sweptBy, tc.self, got, tc.want)
		}
	}
}

func TestNewSuiteHomeRejectsUnsafePrefixesBeforeSweeping(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	victim := "anything-123"
	mkdirs(t, root, victim)
	backdate(t, root, 2*suiteHomeStaleAge, victim)
	sweeper := defaultSuiteHomeSweeper()
	sweeper.alive = func(int) bool { return false }
	for _, prefix := range []string{"", "a/b-", `a\b-`, "ws-*-"} {
		if _, err := newSuiteHomeIn(root, prefix, true, sweeper, &bytes.Buffer{}); err == nil {
			t.Errorf("newSuiteHomeIn(prefix %q) succeeded, want error", prefix)
		}
	}
	if got := remainingNames(t, root); !slices.Equal(got, []string{victim}) {
		t.Errorf("remaining entries = %q, want the unrelated dir untouched", got)
	}
}
