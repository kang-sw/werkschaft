package main

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
)

// runnerProxyHost supplies the shared board store used by worker lifecycle
// callbacks. Register it before accepting sessions, so session cleanup removes
// watchers before the board store closes.
func runnerProxyHost(t *testing.T, runner *wsagent.Runner) *proxyHost {
	t.Helper()
	boards := mcp.NewWhiteboardStores(filepath.Join(t.TempDir(), "dashboard"), io.Discard)
	t.Cleanup(func() { _ = boards.Close() })
	return &proxyHost{agents: runner, boards: boards, logw: io.Discard}
}
