package wsledger

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// ToolCache caches successful discovery for one host lifetime. Share it only
// between stores using the same runner; environment changes get separate entries.
// Failures are retried so cancellation or installing a missing tool can recover.
type ToolCache struct {
	mu    sync.Mutex
	ready map[string]string
}

func (c *ToolCache) check(ctx context.Context, runner wsgit.Runner, dir string, env []string, look func(string) (string, error)) (string, error) {
	if c == nil {
		path := ""
		err := checkTools(ctx, runner, dir, func(name string) (string, error) { var err error; path, err = look(name); return path, err })
		return path, err
	}
	if env == nil {
		env = os.Environ()
	}
	// The complete environment includes PATH/PATHEXT and caller Git overrides.
	key := runtime.GOOS + "\x00" + strings.Join(env, "\x00")
	c.mu.Lock()
	defer c.mu.Unlock()
	if path, ok := c.ready[key]; ok {
		return path, nil
	}
	path := ""
	err := checkTools(ctx, runner, dir, func(name string) (string, error) { var err error; path, err = look(name); return path, err })
	if err != nil {
		return "", err
	}
	if c.ready == nil {
		c.ready = map[string]string{}
	}
	c.ready[key] = path
	return path, nil
}
