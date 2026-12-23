//go:build !linux && !windows

package wsdevassets

// The common watcher supplies background metadata detection on these platforms.
func platformWatchRoot(root *Root, changed func()) (watcherStop, error) { return nil, nil }
