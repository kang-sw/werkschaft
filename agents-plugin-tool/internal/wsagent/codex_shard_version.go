package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	codexShardMinimum = "0.177.1"
	maxShardVersions  = 64
)

// The resolver can unwrap a Windows npm shim to either an executable
// or an interpreter plus script. Include the original shim in the stamp
// but run only the resolved argv, exactly as the holder will.
func codexShardIdentity(argv []string, selected string) (string, bool) {
	paths := argv
	if filepath.IsAbs(selected) && !slices.Contains(paths, selected) {
		paths = append(slices.Clone(paths), selected)
	}
	h := sha256.New()
	valid := true
	for _, path := range paths {
		stamp, err := wsstate.StatPath(path)
		if err != nil {
			valid = false
		}
		fmt.Fprintf(h, "%q:%d:%d:%d:%d;", path, stamp.ID.Volume, stamp.ID.Index, stamp.Size, stamp.ModTime.UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), valid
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

func codexVersionCacheFor(spec StartSpec) *shardVersionCache {
	if spec.Holder != nil && spec.Holder.shardVersions != nil {
		return spec.Holder.shardVersions
	}
	if spec.shardVersions != nil {
		return spec.shardVersions
	}
	return &directCodexVersions
}

func codexVersionLogFor(spec StartSpec) io.Writer {
	if spec.Holder != nil && spec.Holder.shardLog != nil {
		return spec.Holder.shardLog
	}
	return spec.shardLog
}

func logCodexStaticHeaderFallback(log io.Writer, argv []string, reason string) {
	if log == nil {
		return
	}
	// Probe output is untrusted and may contain secrets.
	fmt.Fprintf(log, "codex static http_headers/multiplexer: %q needs codex-cli >= %s (%s), falling back to dedicated env bearer\n", argv, codexShardMinimum, reason)
}

func (c *shardVersionCache) supportsCodexShard(ctx context.Context, argv, env []string, dir, identity string, valid bool, log io.Writer) (bool, error) {
	return c.supportsCodexStaticHeaders(ctx, argv, env, dir, identity, valid, log)
}

func (c *shardVersionCache) supportsCodexStaticHeaders(ctx context.Context, argv, env []string, dir, identity string, valid bool, log io.Writer) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		c.mu.Lock()
		if e := c.entries[identity]; e != nil {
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
		c.entries[identity] = e
		c.mu.Unlock()

		if valid {
			probe := c.probe
			if probe == nil {
				probe = probeCodexShardVersion
			}
			out := probe(ctx, argv, env, dir)
			e.supported = codexShardVersionOK(out)
		}
		err := ctx.Err()
		e.canceled = err != nil
		c.mu.Lock()
		if e.canceled {
			delete(c.entries, identity)
		} else {
			c.completed = append(c.completed, identity)
		}
		close(e.ready)
		c.mu.Unlock()
		if !e.canceled && !e.supported {
			logCodexStaticHeaderFallback(log, argv, "older or unverifiable version")
		}
		return e.supported, err
	}
}

func codexShardVersionOK(out string) bool {
	fields := strings.Fields(out)
	if len(fields) == 2 && (fields[0] == "codex-cli" || fields[0] == "codex") {
		fields = fields[1:]
	}
	return len(fields) == 1 && wsdashboard.CompareVersions(fields[0], codexShardMinimum) >= 0
}

func probeCodexShardVersion(ctx context.Context, argv, env []string, dir string) string {
	if env == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, argv[0], append(slices.Clone(argv[1:]), "--version")...))
	cmd.Dir = dir
	cmd.Env = env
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
