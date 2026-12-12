package wsgit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// diagnoseIndexLock adds recovery guidance only after a failed index mutation.
// The lock remains Git-owned; age alone never proves staleness.
func diagnoseIndexLock(ctx context.Context, runner Runner, root string, cause error) error {
	if !strings.Contains(cause.Error(), "index.lock") {
		return cause
	}
	out, err := runner.RunGit(ctx, root, "rev-parse", "--git-path", "index.lock")
	if err != nil {
		return cause
	}
	path := strings.TrimSpace(string(out))
	if path == "" {
		return cause
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return cause
	}
	info, err := os.Stat(path)
	if err != nil {
		return cause
	}
	age := time.Since(info.ModTime())
	if age < 0 {
		age = 0
	}
	return fmt.Errorf("%w; Git index lock %q exists (age=%s). Verify no live Git process is modifying this index, then remove this lock file only if stale and retry; it was not removed automatically", cause, path, age.Round(time.Second))
}
