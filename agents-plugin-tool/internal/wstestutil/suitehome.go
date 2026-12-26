package wstestutil

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SuiteHomeStaleAge is the age at which any suite home under a sweep prefix
// is reclaimed regardless of its owner PID. It far exceeds the longest
// sanctioned suite timeout (40m for ./internal/mcp), so no live run is swept.
const SuiteHomeStaleAge = 24 * time.Hour

// suiteHomeSweepCap bounds removals per prefix per sweep so suite startup stays
// bounded while a legacy $TMPDIR backlog drains across runs.
const suiteHomeSweepCap = 256

// suiteHomeSweeper carries the sweep's injectable seams; production callers use
// defaultSuiteHomeSweeper.
type suiteHomeSweeper struct {
	now       func() time.Time
	alive     func(pid int) bool
	removeAll func(path string) error
	limit     int
}

func defaultSuiteHomeSweeper() suiteHomeSweeper {
	return suiteHomeSweeper{now: time.Now, alive: processAlive, removeAll: os.RemoveAll, limit: suiteHomeSweepCap}
}

// NewSuiteHome creates a fresh TestMain suite home named
// <prefix><pid>-<random> under os.TempDir(), after sweeping stale siblings
// that share prefix. A sibling is stale when its name has the exact
// <prefix><pid>-<random> shape and the OS positively reports that PID gone,
// or when its mtime is at least SuiteHomeStaleAge old; any other name under
// the prefix (legacy os.MkdirTemp homes) goes by age only. Killed or
// timed-out suites bypass deferred cleanup, so the next run reclaims their
// homes here.
//
// The sweep is best-effort: it removes at most 256 entries, reports failures
// to stderr, and never fails the caller. Only home creation returns an error.
// Callers keep their own exit-time os.RemoveAll. Pass one prefix per home;
// prefix must be the suite's own, never a shared name such as ws-gotmp-.
func NewSuiteHome(prefix string) (string, error) {
	return newSuiteHomeIn(os.TempDir(), prefix, defaultSuiteHomeSweeper(), os.Stderr)
}

func newSuiteHomeIn(root, prefix string, sweeper suiteHomeSweeper, warn io.Writer) (string, error) {
	if err := validateSuiteHomePrefix(prefix); err != nil {
		return "", err
	}
	sweeper.sweep(root, prefix, warn)
	return os.MkdirTemp(root, prefix+strconv.Itoa(os.Getpid())+"-")
}

func validateSuiteHomePrefix(prefix string) error {
	if prefix == "" || strings.ContainsAny(prefix, `/\`) || strings.Contains(prefix, "*") {
		return fmt.Errorf("wstestutil: invalid suite home prefix %q", prefix)
	}
	return nil
}

// sweep removes stale top-level directories under root whose names start with
// prefix and returns how many it removed. An entry that disappears first (a
// concurrent sweeper) counts as removed.
func (s suiteHomeSweeper) sweep(root, prefix string, warn io.Writer) int {
	entries, err := os.ReadDir(root)
	if err != nil {
		fmt.Fprintf(warn, "wstestutil: sweep suite homes %s*: %v\n", filepath.Join(root, prefix), err)
		return 0
	}
	now := s.now()
	attempts, removed := 0, 0
	for _, entry := range entries {
		if attempts >= s.limit {
			break
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, name)
		if !s.stale(path, name[len(prefix):], now, warn) {
			continue
		}
		attempts++
		if err := s.removeAll(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(warn, "wstestutil: remove stale suite home %s: %v\n", path, err)
			continue
		}
		removed++
	}
	return removed
}

// stale classifies one prefixed directory; suffix is its name after prefix.
func (s suiteHomeSweeper) stale(path, suffix string, now time.Time, warn io.Writer) bool {
	if pid, ok := suiteHomeOwnerPID(suffix); ok && !s.alive(pid) {
		return true
	}
	info, err := os.Lstat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(warn, "wstestutil: stat suite home %s: %v\n", path, err)
		}
		return false
	}
	return now.Sub(info.ModTime()) >= SuiteHomeStaleAge
}

// suiteHomeOwnerPID parses the <pid>-<random> suffix written by NewSuiteHome.
// Legacy os.MkdirTemp suffixes (bare random digits, no '-') report ok=false so
// they are never classified by PID.
func suiteHomeOwnerPID(suffix string) (int, bool) {
	digits, _, found := strings.Cut(suffix, "-")
	if !found || digits == "" {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	pid, err := strconv.Atoi(digits)
	if err != nil || pid <= 0 || pid > math.MaxInt32 {
		return 0, false
	}
	return pid, true
}
