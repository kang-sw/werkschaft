//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Launch the development Electron executable directly so WaitContext owns the
// main process even when a renderer dies or recovery never completes.
func TestFrontendRecoveryElectronAcceptance(t *testing.T) {
	if cameraElectronEnv["WS_ELECTRON_ACCEPTANCE"] != "1" {
		t.Skip("set WS_ELECTRON_ACCEPTANCE=1 to crash disposable Electron renderers")
	}
	if _, err := generatedAsset(frontendRecoveryModule); err != nil {
		t.Fatal("build the frontend before running native recovery acceptance: ", err)
	}
	desktop, err := filepath.Abs("../../desktop")
	if err != nil {
		t.Fatal(err)
	}
	name := "electron"
	switch runtime.GOOS {
	case "darwin":
		name = "Electron.app/Contents/MacOS/Electron"
	case "windows":
		name = "electron.exe"
	}
	binary := cameraElectronEnv["WS_ELECTRON_BINARY"]
	if binary == "" {
		binary = filepath.Join(desktop, "node_modules", "electron", "dist", name)
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(binary) || !strings.HasSuffix(filepath.ToSlash(binary), "/electron/dist/"+name) {
		t.Fatal("expected a development Electron executable under electron/dist")
	}

	// Isolate both the listener and the child. In particular, never forward the
	// fixture cookie helper's environment, provider credentials or Node options.
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "AppData", "Local", "Werkschaft-Dev")
	env := []string{"WS_ELECTRON_ACCEPTANCE=1"}
	for key, sub := range map[string]string{
		"HOME": "", "USERPROFILE": "", "APPDATA": "roaming", "LOCALAPPDATA": "local",
		"XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "XDG_DATA_HOME": "data",
		"XDG_STATE_HOME": "state", "XDG_RUNTIME_DIR": "run", "WS_CACHE_HOME": "ws-cache",
		"WS_CONFIG_HOME": "ws-config", "CODEX_HOME": ".codex", "CLAUDE_CONFIG_DIR": ".claude",
		"TMPDIR": "tmp", "TMP": "tmp", "TEMP": "tmp",
	} {
		dir := filepath.Join(root, sub)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
		env = append(env, key+"="+dir)
	}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "LANG", "DISPLAY", "WAYLAND_DISPLAY", "CI", "WS_TEST_WAIT_TIMEOUT"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
	})
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	link, err := f.d.LoginLink("/s/livesession")
	if err != nil {
		t.Fatal(err)
	}

	args := []string{"--user-data-dir=" + filepath.Join(root, "bootstrap"), "--use-mock-keychain", "--password-store=basic", "--no-proxy-server"}
	if runtime.GOOS == "linux" && cameraElectronEnv["WS_ELECTRON_NO_SANDBOX"] == "1" {
		args = append(args, "--no-sandbox")
	}
	args = append(args, filepath.Join(desktop, "test", "acceptance", "frontend-recovery.electron.cjs"), f.base)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = root, env, strings.NewReader(link)
	out, err := cmd.CombinedOutput()
	_, code, _ := strings.Cut(link, "?login=")
	t.Log(strings.ReplaceAll(string(out), code, "[redacted]"))
	if err != nil || !strings.Contains(string(out), "FRONTEND RECOVERY ACCEPTANCE PASS") {
		t.Fatalf("native Electron recovery did not complete (process %v, context %v)", err, ctx.Err())
	}
}
