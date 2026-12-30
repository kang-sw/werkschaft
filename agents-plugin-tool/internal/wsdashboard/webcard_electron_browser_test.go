//go:build browser

package wsdashboard

import (
	"encoding/json"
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

// TestMain scrubs runtime controls; capture only this fixture's extra opt-in.
// cameraElectronEnv already captures the shared acceptance/binary controls.
var webcardElectronNativePicker = os.Getenv("WS_ELECTRON_WEBCARD_NATIVE_PICKER")

// Windows, from agents-plugin-tool with prepared frontend assets and desktop
// dependencies (this test never installs/builds or discovers a live daemon):
//
//	env -u GOTMPDIR WS_ELECTRON_ACCEPTANCE=1 WS_REQUIRE_FRONTEND_BUILD=1 \
//	  go test -tags browser -count=1 -v -timeout 6m -run '^TestWebCardElectronAcceptance$' ./internal/wsdashboard
//
// WS_ELECTRON_BINARY may select an absolute development electron/dist/electron.exe.
// WS_ELECTRON_WEBCARD_NATIVE_PICKER=1 opens the real directory dialog: select the
// preselected temporary directory; WS_TEST_WAIT_TIMEOUT=4m allows operator time.
// Default mode stubs only showOpenDialog, after
// real activated preload/IPC dispatch. No native chooser automation is claimed.
func TestWebCardElectronAcceptance(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("real webcard Electron acceptance is Windows-only")
	}
	if cameraElectronEnv["WS_ELECTRON_ACCEPTANCE"] != "1" {
		t.Skip("set WS_ELECTRON_ACCEPTANCE=1 for isolated real Electron webcards")
	}
	if testing.Short() {
		t.Skip("real Electron acceptance requires an interactive Windows session")
	}
	if _, err := generatedAsset(frontendRecoveryModule); err != nil {
		t.Fatal("prepare frontend assets before native webcard acceptance: ", err)
	}
	desktop, err := filepath.Abs("../../desktop")
	if err != nil {
		t.Fatal(err)
	}
	binary := cameraElectronEnv["WS_ELECTRON_BINARY"]
	if binary == "" {
		binary = filepath.Join(desktop, "node_modules", "electron", "dist", "electron.exe")
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(binary) || !strings.HasSuffix(strings.ToLower(filepath.ToSlash(binary)), "/electron/dist/electron.exe") {
		t.Fatal("expected a development electron/dist/electron.exe")
	}

	root := filepath.Join(wstestutil.CanonicalTempDir(t), "AppData", "Local", "Werkschaft-Dev")
	env := []string{"WS_ELECTRON_ACCEPTANCE=1"}
	// Isolate the Go fixture's HOME and child profile; do not XDG-isolate the
	// dashboard test process. The child receives only this explicit allowlist.
	for key, sub := range map[string]string{
		"HOME": "", "USERPROFILE": "", "APPDATA": "roaming", "LOCALAPPDATA": "local",
		"TMPDIR": "tmp", "TMP": "tmp", "TEMP": "tmp",
	} {
		dir := filepath.Join(root, sub)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
		env = append(env, key+"="+dir)
	}
	for key, sub := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "XDG_DATA_HOME": "data",
		"XDG_STATE_HOME": "state", "XDG_RUNTIME_DIR": "run", "WS_CACHE_HOME": "ws-cache",
		"WS_CONFIG_HOME": "ws-config", "CODEX_HOME": ".codex", "CLAUDE_CONFIG_DIR": ".claude",
	} {
		dir := filepath.Join(root, sub)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		env = append(env, key+"="+dir)
	}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "LANG", "CI", "WS_TEST_WAIT_TIMEOUT"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	if webcardElectronNativePicker == "1" {
		env = append(env, "WS_ELECTRON_WEBCARD_NATIVE_PICKER=1")
	}

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
	})
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	outside := filepath.Join(root, "outside-site")
	for _, dir := range []string{filepath.Join(f.project, "site"), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		html := `<!doctype html><html><body><h1 id="fixture-marker">fixture webcard</h1>
<script>document.body.dataset.sentinel = String(document.cookie.includes('ws_webcard_sentinel=fixture'));
document.body.dataset.loaded = 'yes';</script></body></html>`
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(html), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Production Daemon.verifiedToken reads only this exact, private fixture
	// endpoint and rechecks /health. Never discover the machine's cache root.
	cache := filepath.Join(root, "fixture-connection")
	if err := os.MkdirAll(filepath.Join(cache, "dashboard"), 0o700); err != nil {
		t.Fatal(err)
	}
	ep := f.d.Endpoint()
	if err := writeEndpoint(filepath.Join(cache, "dashboard"), ep); err != nil {
		t.Fatal(err)
	}
	link, err := f.d.LoginLink("/s/livesession")
	if err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(map[string]any{
		"login": link, "endpoint": ep, "cache": cache, "outside": outside,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary,
		"--user-data-dir="+filepath.Join(root, "bootstrap"),
		"--no-proxy-server", "--use-mock-keychain", "--password-store=basic",
		filepath.Join(desktop, "test", "acceptance", "webcard.electron.cjs"), f.base)
	cmd.Dir, cmd.Env, cmd.Stdin = root, env, strings.NewReader(string(input))
	output := &webcardElectronOutput{t: t, secrets: []string{ep.Token}}
	_, code, _ := strings.Cut(link, "?login=")
	output.secrets = append(output.secrets, code)
	// Forward complete redacted lines immediately, so -v exposes the fresh PID
	// before an operator or scoped helper confirms the optional native dialog.
	cmd.Stdout, cmd.Stderr = output, output
	err = cmd.Run()
	output.flush()
	if err != nil || !strings.Contains(output.all.String(), "WEBCARD ELECTRON ACCEPTANCE PASS") {
		t.Fatalf("native webcard acceptance did not complete (process %v, context %v)", err, ctx.Err())
	}
}

// os/exec shares one copy goroutine for equal Stdout/Stderr writers and joins it
// before Run returns. Line buffering prevents credentials split across writes
// from escaping redaction; no logging goroutine outlives the test.
type webcardElectronOutput struct {
	t       *testing.T
	secrets []string
	pending string
	all     strings.Builder
}

func (o *webcardElectronOutput) Write(p []byte) (int, error) {
	o.pending += string(p)
	for {
		line, rest, ok := strings.Cut(o.pending, "\n")
		if !ok {
			break
		}
		o.pending = rest
		o.line(line)
	}
	return len(p), nil
}

func (o *webcardElectronOutput) line(line string) {
	for _, secret := range o.secrets {
		if secret != "" {
			line = strings.ReplaceAll(line, secret, "[fixture credential]")
		}
	}
	o.all.WriteString(line + "\n")
	o.t.Log(line)
}

func (o *webcardElectronOutput) flush() {
	if o.pending != "" {
		o.line(o.pending)
		o.pending = ""
	}
}
