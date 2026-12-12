//go:build browser

package wsdashboard

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These are Node VM regressions, independent of Playwright or a running daemon.
// Keep separate entry points so every script (and only the HUD idle case) runs
// in isolation with an exact Go -run selector.
func TestExecHUDModelFilterNode(t *testing.T) {
	runExecHUDModelNode(t, "exec-hud-filter.test.js", "")
}

func TestExecHUDModelReuseNode(t *testing.T) {
	runExecHUDModelNode(t, "exec-hud-reuse.test.js", "")
}

func TestExecHUDModelAdaptersNode(t *testing.T) {
	runExecHUDModelNode(t, "exec-hud-adapters.test.js", "")
}

func TestExecHUDModelStripNode(t *testing.T) {
	runExecHUDModelNode(t, "exec-hud-strip.test.js", "")
}

func TestExecHUDModelIdleNode(t *testing.T) {
	runExecHUDModelNode(t, "frontend-idle.test.js", "exec HUD")
}

func runExecHUDModelNode(t *testing.T, script, pattern string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	// The VM scripts load their model from the checkout, not Go's embed.
	// Missing assets are optional locally but are a failure in the built lane.
	model := filepath.Join("assets", "generated", execHudModelModule)
	if _, err := os.Stat(model); err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
			t.Skip("frontend build has not run; node frontend/build.mjs emits " + execHudModelModule)
		}
		t.Fatalf("build the frontend before the exec HUD Node tests: %v", err)
	}
	args := []string{"--test", "--test-reporter=tap"}
	if pattern != "" {
		args = append(args, "--test-name-pattern="+pattern)
	}
	args = append(args, script)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.WaitDelay = 5 * time.Second
	scratch := t.TempDir()
	cmd.Env = append(os.Environ(),
		"HOME="+scratch, "XDG_CONFIG_HOME="+scratch, "XDG_CACHE_HOME="+scratch,
		"XDG_DATA_HOME="+scratch, "TMPDIR="+scratch, "TEMP="+scratch, "TMP="+scratch,
		"NODE_OPTIONS=", "NODE_PATH=")
	out, err := cmd.CombinedOutput()
	t.Logf("node %s\n%s", strings.Join(args, " "), out)
	if err != nil {
		t.Fatalf("exec HUD Node regression %s: %v", script, err)
	}
	// A misspelled name pattern can exit successfully after running no tests.
	// Assert the reporter's executed pass count instead of trusting exit alone.
	match := regexp.MustCompile("(?m)^# pass ([0-9]+)\\r?$").FindSubmatch(out)
	if len(match) != 2 {
		t.Fatalf("%s did not report an executed test count", script)
	}
	passed, err := strconv.Atoi(string(match[1]))
	if err != nil || passed < 1 {
		t.Fatalf("%s selected no passing tests: %q", script, match[1])
	}
	if pattern != "" && (passed != 1 || !strings.Contains(string(out), "exec HUD 1-second tick skips layout when elapsed digit length is unchanged")) {
		t.Fatalf("idle selector must run exactly the exec HUD timer case; passed=%d", passed)
	}
	t.Logf("selected %d passing Node tests from %s", passed, script)
}
