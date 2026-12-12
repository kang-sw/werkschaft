package wsdirwatch

import (
	"errors"
	"path/filepath"
	"runtime"
)

// StartFile watches the single file at path and returns an idempotent stop
// function that shuts the watcher down and waits for its goroutines and OS
// handles to close. Existing Start callers are unaffected.
//
// The watch follows the pathname, not one inode. It is armed before StartFile
// returns a nil error, so edits made after it returns are not missed. The
// parent directory must exist; the file itself may be absent at start or
// later (a caller that needs to know decides existence with its own Lstat).
//
// changed is invoked, carrying no detail, whenever the file at path is
// written, truncated, has its attributes changed, is created, deleted,
// renamed away, or replaced by a rename into its basename (an atomic
// temp+rename save) or an unlink+recreate. After a replacement the watch
// re-arms on the new file, so its later writes are reported too. Activity on
// sibling entries is filtered out on a best-effort basis: a platform may
// report a spurious changed, never drop a real one. Bursts are not coalesced;
// callers debounce.
//
// failed is invoked once on an unrecoverable failure (removal or rename of
// the parent directory or an ancestor, event overflow, a read error), after
// which no further events are delivered and the handles are closed.
//
// No steady-state polling: the watcher stats only in response to an event.
// On darwin the leaf holds exactly two vnode descriptors (the file's
// O_EVTONLY descriptor while it exists, and its parent's
// O_EVTONLY|O_DIRECTORY descriptor) plus the ancestor namespace guards that
// Start uses, whatever the number of siblings, so a directory with more than
// maxDarwinFileHandles entries is watched without hitting that cap.
//
// Callbacks run synchronously on a watcher goroutine. Keep them prompt and
// non-blocking, and never call stop from inside them (stop joins that
// goroutine).
func StartFile(path string, changed func(), failed func()) (stop func(), err error) {
	if path == "" {
		return nil, errors.New("wsdirwatch: file path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	abs = filepath.Clean(abs)
	dir, base := filepath.Dir(abs), filepath.Base(abs)
	if dir == abs || base == "" || base == "." || base == string(filepath.Separator) {
		return nil, errors.New("wsdirwatch: file path has no basename")
	}
	notify := func(string) {
		if changed != nil {
			changed()
		}
	}
	if runtime.GOOS == "linux" {
		return Start(dir, fileNameFilter(base, sameName, notify), failed)
	}
	return startWithNamespace(dir, notify, failed, platformNamespaceStart, platformFileLeaf(base))
}

// fileNameFilter forwards a directory event to changed when it names base,
// or carries no name (a platform event without an entry name, which may
// concern base).
func fileNameFilter(base string, same func(a, b string) bool, changed func(string)) func(string) {
	return func(name string) {
		if changed != nil && (name == "" || same(name, base)) {
			changed(name)
		}
	}
}

func sameName(a, b string) bool { return a == b }
