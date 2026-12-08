// Package wsdirwatch provides a low-overhead, zero-steady-stat native
// directory watcher for immediate entries (such as config files) inside a
// single directory.
package wsdirwatch

import (
	"errors"
	"path/filepath"
	"slices"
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
// events, read failures, or removal/rename of dir itself—close the watcher
// handles, invoke failed once, and stop delivering further events.
//
// Both changed and failed are invoked synchronously on the watcher goroutine
// without spawning detached goroutines. Callers must keep callbacks prompt and
// non-blocking (typically updating an atomic dirty/failed marker or sending to
// a non-blocking channel) and must not call stop synchronously from inside
// changed or failed because stop joins the watcher goroutine.
func Start(dir string, changed func(name string), failed func()) (stop func(), err error) {
	if dir == "" {
		return nil, errors.New("wsdirwatch: directory path is empty")
	}
	return platformStart(filepath.Clean(dir), changed, failed)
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
