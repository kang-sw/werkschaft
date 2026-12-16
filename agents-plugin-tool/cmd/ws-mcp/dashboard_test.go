package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var dashboardTestClient = &http.Client{Timeout: 2 * time.Second}

func TestStartDashboardWithTheKeyOffSpawnsNothing(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	outcome := startDashboard(context.Background(), mcp.DashboardSettings{Enabled: false, Port: 12345}, dir, 0, "", func([]string) error { calls++; return nil }, nil, io.Discard)
	if calls != 0 || outcome != "" {
		t.Fatalf("key off: %d spawns, outcome %q", calls, outcome)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("key off wrote %v", entries)
	}
}

// absenceStartArgs observes the production argv builder through Ensure on
// an empty daemon directory. The caller supplies the expected settings.
func absenceStartArgs(t *testing.T, port int, lan bool, buildTime int64) []string {
	t.Helper()
	refused := errors.New("captured daemon start")
	var args []string
	_, err := wsdashboard.Ensure(context.Background(), wsdashboard.EnsureOptions{
		Dir: t.TempDir(), Version: version, Port: port, LAN: lan, BuildTime: buildTime,
		Spawn: func(argv []string) error {
			args = argv
			return refused
		},
	})
	if !errors.Is(err, refused) {
		t.Fatalf("capture absence start arguments: %v", err)
	}
	return args
}

func TestStartDashboardPassesThePortKeyAsTheDaemonFlag(t *testing.T) {
	var got []string
	var log bytes.Buffer
	outcome := startDashboard(context.Background(), mcp.DashboardSettings{Enabled: true, Port: 12345}, t.TempDir(), 0, "", func(args []string) error {
		got = args
		return errors.New("spawn refused in test")
	}, nil, &log)
	if want := absenceStartArgs(t, 12345, false, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("spawn args = %v, want %v", got, want)
	}
	if outcome != wsdashboard.OutcomeUnavailable || !strings.Contains(log.String(), "dashboard unavailable") {
		t.Fatalf("outcome %q, log %q", outcome, log.String())
	}
}

func TestStartDashboardPassesLANAsTheDaemonFlag(t *testing.T) {
	for _, lan := range []bool{true, false} {
		var got []string
		startDashboard(context.Background(), mcp.DashboardSettings{Enabled: true, Port: 12345, LAN: lan}, t.TempDir(), 0, "", func(args []string) error {
			got = args
			return errors.New("spawn refused in test")
		}, nil, io.Discard)
		if want := absenceStartArgs(t, 12345, lan, 0); !reflect.DeepEqual(got, want) {
			t.Fatalf("lan %v: spawn args = %v, want %v", lan, got, want)
		}
	}
}

func TestStartDashboardPassesTheBuildTimeAsTheDaemonFlag(t *testing.T) {
	var got []string
	startDashboard(context.Background(), mcp.DashboardSettings{Enabled: true, Port: 12345}, t.TempDir(), 1700000000000, "", func(args []string) error {
		got = args
		return errors.New("spawn refused in test")
	}, nil, io.Discard)
	if want := absenceStartArgs(t, 12345, false, 1700000000000); !reflect.DeepEqual(got, want) {
		t.Fatalf("spawn args = %v, want %v", got, want)
	}
}

// buildDashboardTestBin builds ws-mcp, optionally stamping another version.
func buildDashboardTestBin(t *testing.T, stampVersion string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if stampVersion == "" {
		return buildDashboardTestBinLD(t, "")
	}
	return buildDashboardTestBinLD(t, "-X main.version="+stampVersion)
}

// buildDashboardTestBinLD returns a fresh t.TempDir() copy of the shared
// plain ws-mcp test binary when ldflags is empty, or builds a fresh binary
// with the requested ldflags otherwise. The copy keeps mode 0755 and gets a
// fresh mtime so callers can os.Remove, os.Rename, write sidecars, or compare
// against back-dated binaries without mutating the shared binary.
func buildDashboardTestBinLD(t *testing.T, ldflags string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := wsMCPTestBin(t)
	if ldflags == "" {
		copyExecutableFile(t, sharedWsMCPTestBin(t), bin)
		return bin
	}
	build := exec.Command("go", "build", "-o", bin, "-ldflags", ldflags, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func copyExecutableFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open shared test binary %s: %v", src, err)
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatalf("create test binary copy %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copy test binary to %s: %v", dst, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("close test binary copy %s: %v", dst, err)
	}
}

// dashboardTestEnv gives a daemon and its children their own home and ws
// state, and stops the daemon when the test ends.
func dashboardTestEnv(t *testing.T) (env []string, dir string) {
	t.Helper()
	overrides := testHomeOverrides(t.TempDir())
	// CI Job Objects may deny breakaway; test daemons may live in the job.
	overrides["WS_MCP_DAEMON_JOB_LIFETIME"] = "1"
	overrides[wssplash.EnvNoSplash] = "1"
	env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		_, replaced := overrides[testEnvKey(entry)]
		return replaced
	})
	for key, value := range overrides {
		if value != "" {
			env = append(env, key+"="+value)
		}
	}
	dir, err := wsdashboard.Dir(overrides["WS_CACHE_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupDashboardTestDaemons(t, dir) })
	return env, dir
}

func TestDashboardTestEnvIsolatesChildHome(t *testing.T) {
	outside := t.TempDir()
	cleared := []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR", "WS_DESKTOP_ELECTRON_BINARY", "XDG_CONFIG_HOME", "XDG_DATA_DIRS", "ZDOTDIR"}
	for _, key := range cleared {
		t.Setenv(key, outside)
	}
	t.Setenv("HOME", outside)
	t.Setenv("PATH", "relative"+string(os.PathListSeparator)+outside)
	for _, key := range []string{"GOCACHE", "GOMODCACHE", "PLAYWRIGHT_BROWSERS_PATH"} {
		t.Setenv(key, filepath.Join(outside, key))
	}

	env, _ := dashboardTestEnv(t)
	home := envValue(t, env, "HOME")
	if home == outside || !filepath.IsAbs(home) {
		t.Fatalf("child HOME = %q, want a new absolute scratch directory", home)
	}
	for key, want := range map[string]string{
		"WS_CACHE_HOME":            filepath.Join(home, "cache"),
		"WS_CONFIG_HOME":           filepath.Join(home, "config"),
		"PATH":                     outside,
		"GOCACHE":                  os.Getenv("GOCACHE"),
		"GOMODCACHE":               os.Getenv("GOMODCACHE"),
		"PLAYWRIGHT_BROWSERS_PATH": os.Getenv("PLAYWRIGHT_BROWSERS_PATH"),
	} {
		if got := envValue(t, env, key); got != want {
			t.Errorf("child %s = %q, want %q", key, got, want)
		}
	}
	for _, entry := range env {
		if key := testEnvKey(entry); slices.Contains(cleared, key) {
			t.Errorf("child inherited %s", key)
		}
	}
}

// waitForEndpoint polls dir until a healthy daemon of the wanted version (any
// version when empty) answers, failing the test when the unified wait budget expires.
func waitForEndpoint(t *testing.T, dir, wantVersion string, _ time.Duration) wsdashboard.Endpoint {
	t.Helper()
	cond := "healthy daemon"
	if wantVersion != "" {
		cond = "healthy daemon of version " + wantVersion
	}
	var found wsdashboard.Endpoint
	wstestutil.Wait(t, cond, func() (bool, string) {
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return false, "ReadEndpoint: " + err.Error()
		}
		info, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep)
		if err != nil {
			return false, "Health: " + err.Error()
		}
		if wantVersion != "" && info.Version != wantVersion {
			return false, "version=" + info.Version + " want=" + wantVersion
		}
		trackDashboardTestDaemon(t, dir, ep)
		found = ep
		return true, ""
	})
	return found
}

func waitExit(t *testing.T, cmd *exec.Cmd, _ time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("%s did not exit before wait deadline", cmd.Path)
		return nil
	}
}

// writeDashboardTestManifest writes a dashboard manifest like the shipped
// ones, but with port 0, so a test never binds the real default port.
func writeDashboardTestManifest(t *testing.T, enabled bool) string {
	t.Helper()
	value := "false"
	if enabled {
		value = "true"
	}
	path := filepath.Join(t.TempDir(), "dashboard-config-manifest.json")
	body := `{"schema_version": 1, "namespace": "dashboard.", "keys": [
  {"key": "dashboard.enabled", "type": "boolean", "default": ` + value + `, "description": "test"},
  {"key": "dashboard.port", "type": "integer", "minimum": 0, "maximum": 65535, "default": 0, "description": "test"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// startServe starts `ws-mcp serve --stdio`, sends initialize and tools/list,
// and returns once tools/list has answered. Closing the returned stdin ends
// the serve.
func startServe(t *testing.T, bin string, env []string, stderr io.Writer) (*exec.Cmd, io.WriteCloser) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	serve := exec.Command(bin, "serve", "--stdio", "--root", t.TempDir())
	serve.Env = env
	serve.Stderr = stderr
	stdin, err := serve.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := serve.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = serve.Process.Kill()
		_ = stdout.Close()
		_ = serve.Wait()
	})
	_, _ = io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`+"\n"+`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`+"\n")
	answered := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 1<<20), 16<<20)
		for scanner.Scan() {
			if line := scanner.Text(); strings.Contains(line, `"id":2`) {
				answered <- line
				break
			}
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case line := <-answered:
		var answer struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      int             `json:"id"`
			Error   json.RawMessage `json:"error"`
			Result  struct {
				Tools []struct {
					Name        string `json:"name"`
					InputSchema struct {
						Type string `json:"type"`
					} `json:"inputSchema"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &answer); err != nil {
			t.Fatalf("decode tools/list: %v: %.300s", err, line)
		}
		if answer.JSONRPC != "2.0" || answer.ID != 2 || len(answer.Error) != 0 || len(answer.Result.Tools) == 0 {
			t.Fatalf("invalid tools/list response: %.300s", line)
		}
		foundDoc := false
		for _, tool := range answer.Result.Tools {
			if tool.Name == "" || tool.InputSchema.Type != "object" {
				t.Fatalf("invalid tools/list entry: %+v", tool)
			}
			foundDoc = foundDoc || tool.Name == "doc"
		}
		if !foundDoc {
			t.Fatalf("tools/list lacks doc: %.300s", line)
		}
	case <-timer.C:
		t.Fatal("serve did not answer tools/list")
	}
	return serve, stdin
}
