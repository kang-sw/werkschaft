// Package wsdirwatch provides low-overhead native watchers. Start and
// StartFile are zero-steady-stat watchers for immediate entries (such as
// config files) inside a single directory. WatchSubtree (Windows only; other
// platforms return ErrSubtreeUnsupported) reports changes anywhere below a
// supported local root through one recursive directory handle.
package wsdirwatch

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Start watches dir for immediate entry changes and returns an idempotent stop
// function that shuts down the watcher and waits for its goroutine and OS
// handles to close.
//
// The OS watch is armed before Start returns a nil error, so edits performed
// after Start returns are not missed. Immediate entry creations, writes,
// truncations, attribute changes, renames, and deletions invoke changed(name)
// with the entry basename, or "" when the platform event does not carry an
// entry name (for example, directory-level kqueue notifications); callers that
// filter for specific filenames should treat "" as a full reload signal.
//
// Unrecoverable watcher failures—including event buffer overflow, dropped
// events, read failures, or removal/rename of dir or an ancestor—close the watcher
// handles after invalidating through failed once, and stop delivering further events.
//
// Both changed and failed are invoked synchronously on the watcher goroutine
// without spawning detached goroutines. Callers must keep callbacks prompt and
// non-blocking (typically updating an atomic dirty/failed marker or sending to
// a non-blocking channel) and must not call stop synchronously from inside
// changed or failed because stop joins the watcher goroutine.
func Start(dir string, changed func(name string), failed func()) (stop func(), err error) {
	return platformStartWithNamespace(dir, changed, failed)
}

const maxNamespaceDepth = 64

type namespaceStarter func(string, func()) (func(), error)
type directoryStarter func(string, func(string), func()) (func(), error)

// Arm ancestors from the filesystem root down before admitting the leaf.
// Inode-only leaf watches cannot see a move of a grandparent or higher. Self
// namespace events on every ancestor close that gap without periodic stats.
// Setup depth and handle count are bounded; failure returns to the caller's
// bounded revalidation rather than admitting a partially guarded directory.
func startWithNamespace(dir string, changed func(string), failed func(), namespace namespaceStarter, leaf directoryStarter) (func(), error) {
	if dir == "" {
		return nil, errors.New("wsdirwatch: directory path is empty")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dir = filepath.Clean(dir)
	var ancestors []string
	for current := filepath.Dir(dir); current != dir; {
		ancestors = append(ancestors, current)
		if len(ancestors) > maxNamespaceDepth {
			return nil, fmt.Errorf("wsdirwatch: namespace depth exceeds %d: %w", maxNamespaceDepth, errors.ErrUnsupported)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	slices.Reverse(ancestors)
	var stopping, invalid atomic.Bool
	failures := make(chan struct{}, 1)
	invalidate := func() {
		if stopping.Load() {
			return
		}
		invalid.Store(true)
		select {
		case failures <- struct{}{}:
		default:
		}
	}
	var stops []func()
	cleanup := func() {
		stopping.Store(true)
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	for _, ancestor := range ancestors {
		stop, err := namespace(ancestor, invalidate)
		if err != nil || stop == nil {
			if stop != nil {
				stop()
			}
			cleanup()
			if err == nil {
				err = errors.ErrUnsupported
			}
			return nil, fmt.Errorf("wsdirwatch: namespace %s: %w", ancestor, err)
		}
		stops = append(stops, stop)
	}
	stop, err := leaf(dir, func(name string) {
		if !invalid.Load() && !stopping.Load() && changed != nil {
			changed(name)
		}
	}, invalidate)
	if err != nil || stop == nil {
		if stop != nil {
			stop()
		}
		cleanup()
		if err == nil {
			err = errors.ErrUnsupported
		}
		return nil, err
	}
	stops = append(stops, stop)
	// Symlink introduction during setup must not turn pathname trust into trust
	// of a detached target. Runtime namespace events cover later replacements.
	wsstate.CountFileIO("eval_symlinks")
	canonical, err := filepath.EvalSymlinks(dir)
	same := canonical == dir
	if runtime.GOOS == "windows" {
		same = strings.EqualFold(canonical, dir)
	}
	if err != nil || !same {
		cleanup()
		if err == nil {
			err = errors.ErrUnsupported
		}
		return nil, fmt.Errorf("wsdirwatch: canonical directory changed during admission: %w", err)
	}
	shutdown, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-shutdown:
		case <-failures:
			if failed != nil {
				failed()
			}
		}
		cleanup()
	}()
	var once sync.Once
	return func() { once.Do(func() { close(shutdown); <-done }) }, nil
}

func appendUniqueName(names []string, name string) []string {
	if slices.Contains(names, name) {
		return names
	}
	return append(names, name)
}

func emitChangedNames(changed func(string), names []string) {
	if changed == nil {
		return
	}
	for _, name := range names {
		changed(name)
	}
}
