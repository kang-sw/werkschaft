// Package wsfspipe runs a restricted, read-only text pipeline in process.
// It has no default host filesystem policy. Every invocation supplies a Guard.
package wsfspipe

import (
	"context"
	"io"
	"io/fs"
	"os"
	"time"
)

const (
	DefaultTimeout = 5 * time.Second
	MaxTimeout     = 30 * time.Second
	MaxInput       = 16 << 20
	MaxOutput      = 64 << 10
	MaxOpen        = 64
	MaxHeapGrowth  = 128 << 20
)

// Guard belongs to one invocation. The engine serializes these callbacks and
// Options.Report, including when multiple stages are running. Paths are absolute
// and preserve link/.. for the policy check before any filesystem operation.
type Guard interface {
	CheckPath(path string) error
	// CheckOpened verifies the actual handle before use and returns its
	// verified spelling for checking directory entries, if available.
	CheckOpened(file *os.File, info fs.FileInfo) (string, error)
	// HideEntry silently hides protected names and records skipped escapes.
	HideEntry(dir, openedDir string, entry fs.DirEntry) bool
}

// VFS is scoped to a command's working directory. Open returns a metered
// reader. ReadDir returns filtered names and types without host Info methods.
type VFS interface {
	Dir() string
	Open(path string) (io.ReadCloser, error)
	Stat(path string) (fs.FileInfo, error)
	ReadDir(path string) ([]Entry, error)
}

type Entry struct {
	Name string
	Type fs.FileMode
}

// Budget is shared by all stages. Fail reports a stable, non-sensitive limit
// code and cancels the pipeline. A later successful stage cannot erase it.
type Budget interface {
	Fail(reason string)
}

// ExtensionBuiltin receives argv including the command name and a private
// sanitized KEY=VALUE environment. Return the command status and an optional
// error to print on stderr. All I/O goes through the supplied services.
type ExtensionBuiltin func(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error)

// Options applies to a single synchronous Run. Dir is an absolute admission
// candidate, zero Timeout selects DefaultTimeout. Extensions registers trusted
// implementations for this run only. They cannot override core commands.
type Options struct {
	Script     string
	Dir        string
	Timeout    time.Duration
	Guard      Guard
	Extensions map[string]ExtensionBuiltin
	// Report receives runtime limit and cancellation codes. Guard records
	// its own path-specific diagnostics through the same caller's collector.
	Report func(reason string)
}

// Result is identical on the direct and Code Mode surfaces. Only admission
// errors are returned as Go errors. Started pipelines report failures here.
type Result struct {
	Stdout    string   `json:"stdout"`
	Stderr    string   `json:"stderr"`
	ExitCode  int      `json:"exit_code"`
	Truncated bool     `json:"truncated,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
}
