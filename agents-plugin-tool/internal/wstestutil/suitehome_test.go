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

func TestSuiteHomeSweepClassifiesByPIDAndAge(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dead := strconv.Itoa(reapedPID(t))
	self := strconv.Itoa(os.Getpid())
	removedNames := []string{
		sweepTestPrefix + dead + "-111", // dead owner PID, fresh
		sweepTestPrefix + "123456789",   // legacy, backdated
		sweepTestPrefix + self + "-222", // live owner, backdated
		sweepTestPrefix + "notapid-333", // non-PID shape, backdated
	}
	keptNames := []string{
		sweepTestPrefix + self + "-444",     // live owner, fresh
		sweepTestPrefix + dead,              // fresh legacy digits: never PID-classified
		sweepTestPrefix + "-555",            // empty PID field, fresh
		"ws-gotmp-" + dead + "-666",         // foreign prefix, dead PID shape
		"ws-notes-locks",                    // foreign name
		"ws-mcp-test-config-" + dead + "-7", // sibling suite prefix
	}
	mkdirs(t, root, removedNames...)
	mkdirs(t, root, keptNames...)
	backdate(t, root, SuiteHomeStaleAge+time.Hour, removedNames[1:]...)
	backdate(t, root, 2*SuiteHomeStaleAge, keptNames[3:]...)
	file := sweepTestPrefix + dead + "-file"
	if err := os.WriteFile(filepath.Join(root, file), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	keptNames = append(keptNames, file)

	var warn bytes.Buffer
	if got := defaultSuiteHomeSweeper().sweep(root, sweepTestPrefix, &warn); got != len(removedNames) {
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
	sweeper.alive = func(int) bool { return false }
	sweeper.removeAll = func(path string) error {
		// A concurrent sweeper wins the race before this removal runs.
		if err := os.RemoveAll(path); err != nil {
			return err
		}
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

func TestSuiteHomeSweepHonorsPerPrefixCap(t *testing.T) {
	t.Parallel()
	if got := defaultSuiteHomeSweeper().limit; got != 256 {
		t.Fatalf("default sweep cap = %d, want 256", got)
	}
	root := t.TempDir()
	var names []string
	for i := 1; i <= 5; i++ {
		names = append(names, sweepTestPrefix+strconv.Itoa(i)+"-x")
	}
	mkdirs(t, root, names...)
	sweeper := defaultSuiteHomeSweeper()
	sweeper.alive = func(int) bool { return false }
	sweeper.limit = 3
	var warn bytes.Buffer
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 3 {
		t.Errorf("sweep removed %d entries, want 3", got)
	}
	if got := remainingNames(t, root); !slices.Equal(got, names[3:]) {
		t.Errorf("remaining entries = %q, want %q", got, names[3:])
	}
	// The remainder drains on the next sweep.
	if got := sweeper.sweep(root, sweepTestPrefix, &warn); got != 2 {
		t.Errorf("second sweep removed %d entries, want 2", got)
	}
}

func TestNewSuiteHomeCreatesPIDTaggedHomeAfterSweep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	stale := sweepTestPrefix + "999"
	mkdirs(t, root, stale)
	backdate(t, root, SuiteHomeStaleAge, stale)
	var warn bytes.Buffer
	home, err := newSuiteHomeIn(root, sweepTestPrefix, defaultSuiteHomeSweeper(), &warn)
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

func TestNewSuiteHomeRejectsUnsafePrefixes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, prefix := range []string{"", "a/b-", `a\b-`, "ws-*-"} {
		if _, err := newSuiteHomeIn(root, prefix, defaultSuiteHomeSweeper(), &bytes.Buffer{}); err == nil {
			t.Errorf("newSuiteHomeIn(prefix %q) succeeded, want error", prefix)
		}
	}
}
