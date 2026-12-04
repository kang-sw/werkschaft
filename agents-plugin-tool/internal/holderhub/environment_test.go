package holderhub

import (
	"github.com/kang-sw/devenv/internal/wsholder"
	"os"
	"strings"
	"testing"
)

func TestSpawnScrubsDaemonLifetime(t *testing.T) {
	t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	t.Setenv("WS_CHILD_ENV_KEEP", "kept")
	h, _, _, g, _, specs := fixture(t, nil)
	for _, env := range []map[string]string{nil, {"WS_MCP_DAEMON_JOB_LIFETIME": "1", "WS_CHILD_ENV_KEEP": "kept"}} {
		id := reserve(t, h, g, "exec")
		if _, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: env}); err != nil {
			t.Fatal(err)
		}
		got := <-specs
		kept := false
		for _, entry := range got.Env {
			if strings.HasPrefix(entry, "WS_MCP_DAEMON_JOB_LIFETIME=") {
				t.Fatal(got.Env)
			}
			kept = kept || entry == "WS_CHILD_ENV_KEEP=kept"
		}
		if !kept {
			t.Fatal("lost unrelated environment")
		}
	}
	if os.Getenv("WS_MCP_DAEMON_JOB_LIFETIME") != "1" {
		t.Fatal("changed daemon environment")
	}
}

func TestNormalizeEnvironmentScrubsWindowsLifetime(t *testing.T) {
	got := normalizeEnvironment([]string{"ws_mcp_daemon_job_lifetime=1", "WS_MCP_DAEMON_JOB_LIFETIME=1", "KEEP=yes"}, true)
	if len(got) != 1 || got[0] != "KEEP=yes" {
		t.Fatalf("environment: %q", got)
	}
	got = normalizeEnvironment([]string{"ws_mcp_daemon_job_lifetime=1"}, false)
	if len(got) != 1 {
		t.Fatal("Unix environment keys must remain case sensitive")
	}
}
