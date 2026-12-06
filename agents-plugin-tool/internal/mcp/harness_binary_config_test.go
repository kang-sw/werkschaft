package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestHarnessBinaryTuneValidatesGlobalAndInvalidatesDiscovery(t *testing.T) {
	server, _, sessionKey := manifestServer(t, dashboardPackages[0].dashboard)
	dir := t.TempDir()
	name := "fixture"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	traits := wsagent.BuiltinDashboardHarnesses()
	for harness, trait := range traits {
		if trait.Binary == nil {
			continue
		}
		key := trait.Binary.ConfigKey
		// Prime the resolver/global value caches before the MCP writer changes them.
		_ = trait.Binary.Status()
		for _, value := range []string{"relative", filepath.Join(dir, "missing")} {
			resp := keyedCall(t, server, 101, sessionKey, "config.tune", map[string]any{"key": key, "value": value})
			if !toolIsError(t, resp) {
				t.Fatalf("%s saved invalid executable %q: %s", harness, value, resp)
			}
		}
		for _, scope := range []string{"repo", "project", "session"} {
			resp := keyedCall(t, server, 102, sessionKey, "config.tune", map[string]any{"key": key, "value": path, "scope": scope})
			if !toolIsError(t, resp) {
				t.Fatalf("%s saved executable at %s: %s", harness, scope, resp)
			}
		}
		resp := keyedCall(t, server, 103, sessionKey, "config.tune", map[string]any{"key": key, "value": path})
		if toolIsError(t, resp) {
			t.Fatalf("%s valid tune: %s", harness, resp)
		}
		status := trait.Binary.Status()
		if status.ConfiguredOverride != path || status.BinaryPath != path || status.BinarySource != "explicit" {
			t.Fatalf("MCP tune left stale discovery: %+v", status)
		}
		if value, ok := wsconfig.GlobalOverride(wsconfig.Options{}, key); !ok || value != path {
			t.Fatalf("global override=%q %v", value, ok)
		}
		resp = keyedCall(t, server, 104, sessionKey, "config.tune", map[string]any{"key": key, "reset": true})
		if toolIsError(t, resp) {
			t.Fatalf("reset: %s", resp)
		}
		if status := trait.Binary.Status(); status.ConfiguredOverride != "" {
			t.Fatalf("reset left stale override: %+v", status)
		}
	}
}
