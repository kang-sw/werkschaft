// cli_version_cache.go caches bounded --version probes for CLI binaries across
// concurrent launches so backends can gate launch features without re-probing
// on every session start.
package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const maxShardVersions = 64

// cliBinaryIdentity hashes the stat metadata of argv and any resolved wrapper
// target so a replaced binary or shim script invalidates the version cache.
func cliBinaryIdentity(argv []string, selected string) (string, bool) {
	paths := argv
	if filepath.IsAbs(selected) && !slices.Contains(paths, selected) {
		paths = append(slices.Clone(paths), selected)
	}
	h := sha256.New()
	valid := len(paths) > 0
	for _, path := range paths {
		stamp, err := wsstate.StatPath(path)
		if err != nil {
			valid = false
		}
		fmt.Fprintf(h, "%q:%d:%d:%d:%d;", path, stamp.ID.Volume, stamp.ID.Index, stamp.Size, stamp.ModTime.UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), valid
}

// cliProbeWorkDir selects a neutral absolute directory outside workDir for
// pre-launch CLI --version probes.
func cliProbeWorkDir(workDir string) string {
	dir, _ := os.UserHomeDir()
	dir = wscred.StripWindowsExtendedPrefix(dir)
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == filepath.Clean(workDir) {
		dir = wscred.StripWindowsExtendedPrefix(os.TempDir())
	}
	return dir
}

type shardVersionEntry struct {
	ready     chan struct{}
	supported bool
	canceled  bool
}

// One probe per binary across concurrent slots. Only completed entries
// are eligible for FIFO eviction. Neither output nor credentials are cached.
type shardVersionCache struct {
	mu        sync.Mutex
	entries   map[string]*shardVersionEntry
	completed []string
	probe     func(ctx context.Context, argv, env []string, dir string) string
}

// supportsVersion returns whether the CLI identified by cacheKey meets the
// caller's parseSupported predicate, deduplicating concurrent probes per key
// and caching completed results up to maxShardVersions entries. Cancelled
// callers never poison the cache.
func (c *shardVersionCache) supportsVersion(
	ctx context.Context,
	cacheKey string,
	argv, env []string,
	dir string,
	valid bool,
	parseSupported func(string) bool,
	onFallback func(reason string),
) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		c.mu.Lock()
		if e := c.entries[cacheKey]; e != nil {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-e.ready:
				if e.canceled {
					continue
				}
				return e.supported, ctx.Err()
			}
		}
		if len(c.entries) >= maxShardVersions {
			if len(c.completed) == 0 {
				c.mu.Unlock()
				return false, nil
			}
			delete(c.entries, c.completed[0])
			c.completed = c.completed[1:]
		}
		if c.entries == nil {
			c.entries = make(map[string]*shardVersionEntry)
		}
		e := &shardVersionEntry{ready: make(chan struct{})}
		c.entries[cacheKey] = e
		c.mu.Unlock()

		if valid {
			probe := c.probe
			if probe == nil {
				probe = probeCLIVersion
			}
			out := probe(ctx, argv, env, dir)
			if parseSupported != nil {
				e.supported = parseSupported(out)
			}
		}
		err := ctx.Err()
		e.canceled = err != nil
		c.mu.Lock()
		if e.canceled {
			delete(c.entries, cacheKey)
		} else {
			c.completed = append(c.completed, cacheKey)
		}
		close(e.ready)
		c.mu.Unlock()
		if !e.canceled && !e.supported && onFallback != nil {
			onFallback("older or unverifiable version")
		}
		return e.supported, err
	}
}

// probeCLIVersion runs argv with "--version" under a scrubbed environment and
// neutral working directory, returning bounded stdout or "" on any failure.
func probeCLIVersion(ctx context.Context, argv, env []string, dir string) string {
	if env == nil || len(argv) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, argv[0], append(slices.Clone(argv[1:]), "--version")...))
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = nil
	cmd.Stderr = nil
	cmd.WaitDelay = time.Second
	out := &oneShotBuffer{remaining: 4096, onOverflow: cancel}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return ""
	}
	data, overflow := out.snapshot()
	if overflow {
		return ""
	}
	return string(data)
}
