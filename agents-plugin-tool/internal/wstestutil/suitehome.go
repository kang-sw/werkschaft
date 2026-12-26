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

// suiteHomeStaleAge is the age at which any suite home under a sweep prefix
// is reclaimed regardless of its owner PID. It far exceeds the longest
// sanctioned suite timeout (40m for ./internal/mcp), so no live run is swept.
const suiteHomeStaleAge = 24 * time.Hour

// suiteHomeSweepCap bounds removals per prefix per sweep so suite startup stays
// bounded while a legacy $TMPDIR backlog drains across runs. Failed removals
// have their own equal cap so undeletable entries cannot starve the drain.
const suiteHomeSweepCap = 256

// suiteHomeSweptEnv carries the PID of the process that already swept $TMPDIR.
// Test binaries re-exec themselves as helpers and re-enter TestMain; a child
// that inherits another PID here skips the full $TMPDIR listing its parent
// just did. It is not WS_-prefixed, so the TestMain WS_* scrubbers keep it.
const suiteHomeSweptEnv = "WSTESTUTIL_SUITE_HOME_SWEPT_BY"

// suiteHomeReadBatch is the Readdirnames batch size; the listing is unsorted
// and streamed because only prefix matches need any further work.
const suiteHomeReadBatch = 1024

// suiteHomeSweeper carries the sweep's injectable seams; production callers use
// defaultSuiteHomeSweeper.
type suiteHomeSweeper struct {
	now       func() time.Time
	alive     func(pid int) bool
	lstat     func(path string) (fs.FileInfo, error)
	removeAll func(path string) error
	limit     int
}

func defaultSuiteHomeSweeper() suiteHomeSweeper {
	return suiteHomeSweeper{now: time.Now, alive: processAlive, lstat: os.Lstat, removeAll: os.RemoveAll, limit: suiteHomeSweepCap}
}

// NewSuiteHome creates a fresh TestMain suite home named
// <prefix><pid>-<random> under os.TempDir(), after sweeping stale siblings
// that share prefix. A sibling is stale when its name has the exact
// <prefix><pid>-<random> shape and the OS positively reports that PID gone,
// or when its mtime is at least 24h old; any other name under the prefix
// (legacy os.MkdirTemp homes) goes by age only. Killed or timed-out suites
// bypass deferred cleanup, so the next run reclaims their homes here.
//
// The sweep is best-effort: it removes at most 256 entries, reports failures
// to stderr, and never fails the caller. Only home creation returns an error.
// A test binary re-executed as a helper child skips the sweep because its
// parent already swept. Callers keep their own exit-time os.RemoveAll. Pass
// one prefix per home; prefix must be the suite's own, never a shared name
// such as ws-gotmp-. PID liveness assumes every suite sharing this $TMPDIR
// runs in the sweeper's PID namespace; a container bind-mounting the same
// $TMPDIR would see its live homes as dead-PID homes.
func NewSuiteHome(prefix string) (string, error) {
	self := strconv.Itoa(os.Getpid())
	sweep := sweepAllowed(os.Getenv(suiteHomeSweptEnv), self)
	home, err := newSuiteHomeIn(os.TempDir(), prefix, sweep, defaultSuiteHomeSweeper(), os.Stderr)
	if err == nil && sweep {
		_ = os.Setenv(suiteHomeSweptEnv, self)
	}
	return home, err
}

// sweepAllowed reports whether a process may sweep given the inherited
// suiteHomeSweptEnv value: unset (top-level run) or its own PID (a later
// prefix in the same TestMain), never a parent's PID (re-exec'd helper).
func sweepAllowed(sweptBy, self string) bool {
	return sweptBy == "" || sweptBy == self
}

func newSuiteHomeIn(root, prefix string, sweep bool, sweeper suiteHomeSweeper, warn io.Writer) (string, error) {
	if err := validateSuiteHomePrefix(prefix); err != nil {
		return "", err
	}
	if sweep {
		sweeper.sweep(root, prefix, warn)
	}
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
// concurrent sweeper) counts as removed. It stops after limit removals or
// limit failures, whichever comes first.
func (s suiteHomeSweeper) sweep(root, prefix string, warn io.Writer) int {
	dir, err := os.Open(root)
	if err != nil {
		fmt.Fprintf(warn, "wstestutil: sweep suite homes %s*: %v\n", filepath.Join(root, prefix), err)
		return 0
	}
	defer dir.Close()
	now := s.now()
	removed, failed := 0, 0
	for removed < s.limit && failed < s.limit {
		names, err := dir.Readdirnames(suiteHomeReadBatch)
		for _, name := range names {
			if removed >= s.limit || failed >= s.limit {
				break
			}
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			path := filepath.Join(root, name)
			if !s.stale(path, name[len(prefix):], now, warn) {
				continue
			}
			if err := s.removeAll(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(warn, "wstestutil: remove stale suite home %s: %v\n", path, err)
				failed++
				continue
			}
			removed++
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				fmt.Fprintf(warn, "wstestutil: list suite homes %s*: %v\n", filepath.Join(root, prefix), err)
			}
			break
		}
	}
	return removed
}

// stale classifies one prefixed entry; suffix is its name after prefix. Only
// real directories qualify (symlinks and files are left alone), and an entry
// that vanished since the listing is not stale.
func (s suiteHomeSweeper) stale(path, suffix string, now time.Time, warn io.Writer) bool {
	info, err := s.lstat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(warn, "wstestutil: stat suite home %s: %v\n", path, err)
		}
		return false
	}
	if !info.IsDir() {
		return false
	}
	if pid, ok := suiteHomeOwnerPID(suffix); ok && !s.alive(pid) {
		return true
	}
	return now.Sub(info.ModTime()) >= suiteHomeStaleAge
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
