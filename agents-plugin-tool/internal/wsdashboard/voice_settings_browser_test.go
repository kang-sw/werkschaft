//go:build browser

package wsdashboard_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestVoiceSettingsBrowser drives Settings → Voice silence chunking in
// Chromium (switch, threshold disable, out-of-range alert, save) and checks
// the real global overrides it wrote. The Voice section mounts only beside
// Account, so this uses the real config backend and credential store.
func TestVoiceSettingsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	options := wsconfig.Options{CacheHome: cache, ConfigHome: config}
	backend, err := mcp.DashboardConfigBackend("ws", options, mcp.NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Config: backend,
		Credentials: wscred.NewStore(filepath.Join(config, wscred.FileName)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	login, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/voice-chunked.browser.cjs", login, "settings").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Settings → Voice: %v", err)
	}

	path, err := wsconfig.GlobalPath(options)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Overrides map[string]any `json:"overrides"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if got := file.Overrides[wsdashboard.VoiceSilenceChunkingKey]; got != true && got != "true" {
		t.Fatalf("%s = %#v, want true after re-enabling\n%s", wsdashboard.VoiceSilenceChunkingKey, got, raw)
	}
	if got := file.Overrides[wsdashboard.VoiceSilenceThresholdMsKey]; got != float64(800) && got != "800" {
		t.Fatalf("%s = %#v, want 800\n%s", wsdashboard.VoiceSilenceThresholdMsKey, got, raw)
	}
}
