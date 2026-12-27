package wsdirwatch

import (
	"errors"
	"fmt"
)

// ErrSubtreeUnsupported reports that WatchSubtree cannot vouch for root: the
// platform has no recursive watcher (every non-Windows OS) or root is a UNC,
// device, network, mapped remote, WSL, OneDrive, cloud-placeholder, or
// reparse-point path. Callers keep their polling or TTL fallback.
var ErrSubtreeUnsupported = fmt.Errorf("wsdirwatch: subtree watch unsupported: %w", errors.ErrUnsupported)

// ErrSubtreeOverflow reports that notifications were lost: the kernel buffer
// overflowed (a zero-byte or ERROR_NOTIFY_ENUM_DIR completion) or a completed
// buffer was malformed. Every change since the last batch must be rescanned.
var ErrSubtreeOverflow = errors.New("wsdirwatch: subtree notifications overflowed")

// Subtree is a live recursive watch returned by WatchSubtree.
type Subtree interface {
	// Drain synchronously dispatches every notification batch whose OS
	// completion already happened before Drain was called, and waits for any
	// changed or failed callback in flight. It never waits for future I/O and
	// is a no-op once the watcher closed. It is the delivery barrier: once the
	// OS completed a notification, the next Drain returns only after changed
	// (or failed) has seen it.
	Drain()
	// Close cancels the OS read, waits for its completion, releases the
	// handle and buffer, and joins every callback. It is idempotent and safe
	// to call concurrently; no callback runs after any Close call returns.
	Close()
}

// WatchSubtree watches root and every descendant through exactly one OS
// directory handle (Windows ReadDirectoryChangesW with subtree=true; no
// parent or ancestor handle). The read is armed before WatchSubtree returns,
// so edits after a nil error are reported. Unsupported roots fail closed here
// with ErrSubtreeUnsupported instead of arming a watch that could miss edits.
//
// changed receives one batch per OS completion: unique root-relative,
// slash-separated names of created, written, resized, deleted, and renamed
// files and directories (both the old and the new rename names). Names are not
// filtered (".git/" included), keep the case and short (8.3) form the OS
// reported, and a directory rename reports only the directory, not its
// descendants. The slice is owned by the callee.
//
// failed is called at most once, with an error wrapping ErrSubtreeOverflow for
// lost notifications or the OS error for a read failure; the handle is
// already released and no later changed call follows. Renaming or replacing
// root itself or an ancestor is not observed.
//
// Both callbacks run serially on the watcher's owner thread. They must be
// prompt and bounded, and must not call Drain or Close (both join that thread).
func WatchSubtree(root string, changed func(names []string), failed func(err error)) (Subtree, error) {
	if root == "" {
		return nil, errors.New("wsdirwatch: subtree root is empty")
	}
	return platformWatchSubtree(root, changed, failed)
}
