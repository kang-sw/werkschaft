//go:build heavy

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstrackerhost"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardSubcommandHoldsTheLockUntilAnAuthenticatedShutdown(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildDashboardTestBin(t, "")
	env, dir := dashboardTestEnv(t)

	first := exec.Command(bin, "dashboard", "--port", "0")
	first.Env = env
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	ep := waitForEndpoint(t, dir, version, 10*time.Second)
	if ep.PID != first.Process.Pid {
		t.Fatalf("endpoint pid %d, daemon pid %d", ep.PID, first.Process.Pid)
	}

	second := exec.Command(bin, "dashboard", "--port", "0", "--lock-wait", "200ms")
	second.Env = env
	out, err := second.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 || !strings.Contains(string(out), "another dashboard daemon is running") {
		t.Fatalf("second daemon: err %v, output %q; want exit 3 refused by the lock", err, out)
	}
	if again, _ := wsdashboard.ReadEndpoint(dir); again != ep {
		t.Fatalf("refused daemon touched the endpoint file: %+v", again)
	}

	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
	if err := waitExit(t, first, 10*time.Second); err != nil {
		t.Fatalf("daemon exit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "endpoint.json")); !os.IsNotExist(err) {
		t.Fatalf("endpoint file after shutdown: %v", err)
	}
}

// TestDashboardDaemonRunsTheTrackerPoll: the daemon holds the tracker poll
// lock under its config home while it runs, with no tracker knob set and no
// tracker root yet (a first run), so a ws-mcp's pre-read check leaves the
// network to it; shutdown releases it.
func TestDashboardDaemonRunsTheTrackerPoll(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildDashboardTestBin(t, "")
	env, dir := dashboardTestEnv(t)
	var configHome string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "WS_CONFIG_HOME="); ok {
			configHome = v
		}
	}
	root := filepath.Join(configHome, "tracker")
	host, err := wstrackerhost.New(wstrackerhost.Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if host.PollerRunning() {
		t.Fatal("precondition: nothing polls")
	}

	daemon := exec.Command(bin, "dashboard", "--port", "0")
	daemon.Env = env
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	ep := waitForEndpoint(t, dir, version, 10*time.Second)
	wstestutil.Wait(t, "daemon takes tracker poll lock", func() (bool, string) {
		return host.PollerRunning(), "tracker poll lock not yet held"
	})
	// Browser-only routes use the real credential from the native bearer exchange.
	cookieReq, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/auth/cookie", ep.Port), nil)
	if err != nil {
		t.Fatal(err)
	}
	cookieReq.Header.Set("Authorization", "Bearer "+ep.Token)
	cookieResp, err := dashboardTestClient.Do(cookieReq)
	if err != nil {
		t.Fatal(err)
	}
	var credential struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	decodeErr := json.NewDecoder(cookieResp.Body).Decode(&credential)
	cookieResp.Body.Close()
	if cookieResp.StatusCode != http.StatusOK || decodeErr != nil || credential.Name == "" || credential.Value == "" {
		t.Fatalf("POST /auth/cookie = %d, decode: %v", cookieResp.StatusCode, decodeErr)
	}
	// The same daemon serves the tracker routes over its one host.
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/tracker/stores", ep.Port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: credential.Name, Value: credential.Value})
	resp, err := dashboardTestClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var stores struct {
		Rev    *int              `json:"rev"`
		Stores []json.RawMessage `json:"stores"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &stores) != nil || stores.Rev == nil || stores.Stores == nil || len(stores.Stores) != 0 {
		t.Fatalf("GET /tracker/stores = %d %s", resp.StatusCode, body)
	}
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
	if err := waitExit(t, daemon, 10*time.Second); err != nil {
		t.Fatalf("daemon exit: %v", err)
	}
	if host.PollerRunning() {
		t.Fatal("the daemon's exit must release the tracker poll lock")
	}
}

// TestServeReplacesAnOlderDaemonThatThenOutlivesServe: the handoff end to end
// with real processes. An older daemon runs; a newer ws-mcp serve answers its
// tools at once, asks the older daemon to stop, and starts a detached daemon
// that writes its endpoint file and keeps serving after the serve exits.
func TestServeReplacesAnOlderDaemonThatThenOutlivesServe(t *testing.T) {
	if runtime.GOOS == "windows" {
		// This isolated fixture accepts the CI job lifetime when breakaway is denied.
		t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	}
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	oldBin := buildDashboardTestBin(t, "0.0.1")
	newBin := buildDashboardTestBin(t, "")
	env, dir := dashboardTestEnv(t)

	old := exec.Command(oldBin, "dashboard", "--port", "0")
	old.Env = env
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	oldEp := waitForEndpoint(t, dir, "0.0.1", 10*time.Second)

	serveEnv := append(env, "WS_MCP_CONFIG_MANIFESTS="+writeDashboardTestManifest(t, true))
	var diagnostics bytes.Buffer
	serve, stdin := startServe(t, newBin, serveEnv, &diagnostics)
	newEp := waitForEndpoint(t, dir, version, 20*time.Second)
	if newEp.Token == oldEp.Token || newEp.PID == oldEp.PID {
		t.Fatalf("endpoint not replaced: %+v", newEp)
	}
	if err := waitExit(t, old, 10*time.Second); err != nil {
		t.Fatalf("older daemon exit: %v", err)
	}

	_ = stdin.Close()
	if err := waitExit(t, serve, 10*time.Second); err != nil {
		t.Fatalf("serve exit: %v", err)
	}
	if !strings.Contains(diagnostics.String(), "preflight admitted; requesting shutdown of daemon 0.0.1") {
		t.Fatal("direct serve did not report successor readiness before requesting drain")
	}
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, newEp); err != nil || info.Version != version {
		t.Fatalf("daemon after serve exited: %+v, %v", info, err)
	}
}

// TestServeReplacesOlderSameVersionBuildWithoutPingPong: ordinary serve
// replaces an equal-version daemon whose positive build time is strictly older,
// and an older or equal-mtime binary with a different hash keeps the newer
// build running without ping-pong.
func TestServeReplacesOlderSameVersionBuildWithoutPingPong(t *testing.T) {
	if runtime.GOOS == "windows" {
		// This isolated fixture accepts the CI job lifetime when breakaway is denied.
		t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	}
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	oldBin := buildDashboardTestBinLD(t, "-X main.sourceCommit=older-build")
	newBin := buildDashboardTestBin(t, "")
	hourAgo := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldBin, hourAgo, hourAgo); err != nil {
		t.Fatal(err)
	}
	env, dir := dashboardTestEnv(t)

	old := exec.Command(oldBin, "dashboard", "--port", "0")
	old.Env = env
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	oldEp := waitForEndpoint(t, dir, version, 10*time.Second)
	oldInfo, err := wsdashboard.Health(context.Background(), dashboardTestClient, oldEp)
	if err != nil || oldInfo.BuildTime != hourAgo.UnixMilli() {
		t.Fatalf("old daemon health = %+v, %v; want build time %d from its executable", oldInfo, err, hourAgo.UnixMilli())
	}
	newBuildTime := wsdashboard.ExecutableBuildTime(newBin)
	if newBuildTime <= oldInfo.BuildTime || wsdashboard.ExecutableContentHash(newBin) == oldInfo.ContentHash {
		t.Fatal("precondition: serve must use a newer build of different content")
	}

	serveEnv := append(env, "WS_MCP_CONFIG_MANIFESTS="+writeDashboardTestManifest(t, true))
	serve, stdin := startServe(t, newBin, serveEnv, nil)
	var newEp wsdashboard.Endpoint
	wstestutil.Wait(t, "strictly newer same-version build replaces older daemon", func() (bool, string) {
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return false, fmt.Sprintf("ReadEndpoint err=%v (old %+v)", err, oldEp)
		}
		if ep.PID != oldEp.PID && ep.Token != oldEp.Token {
			newEp = ep
			return true, ""
		}
		return false, fmt.Sprintf("still old endpoint %+v", ep)
	})
	if err := waitExit(t, old, 10*time.Second); err != nil {
		t.Fatalf("older same-version daemon exit: %v", err)
	}
	_ = stdin.Close()
	if err := waitExit(t, serve, 10*time.Second); err != nil {
		t.Fatalf("serve exit: %v", err)
	}
	info, err := wsdashboard.Health(context.Background(), dashboardTestClient, newEp)
	if err != nil || info.BuildTime != newBuildTime {
		t.Fatalf("new daemon health = %+v, %v; want build_time %d", info, err, newBuildTime)
	}
	// This replacement-specific poll did not use waitForEndpoint. Register the
	// authenticated successor identity before a stale endpoint can reach cleanup.
	trackDashboardTestDaemon(t, dir, newEp)

	// Running the older binary (different content hash, older mtime) must NOT
	// replace the newer daemon back (no ping-pong).
	oldServe, oldStdin := startServe(t, oldBin, serveEnv, nil)
	_ = oldStdin.Close()
	if err := waitExit(t, oldServe, 10*time.Second); err != nil {
		t.Fatalf("old serve exit: %v", err)
	}
	if ep, err := wsdashboard.ReadEndpoint(dir); err != nil || ep.PID != newEp.PID || ep.Token != newEp.Token {
		t.Fatalf("older same-version binary replaced newer daemon (ping-pong): %+v, %v", ep, err)
	}
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, newEp, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
}

// TestServeAnswersToolsWithoutADaemon: serve's MCP tools answer normally when
// the dashboard is off, its manifest is missing, or the daemon cannot start.
func TestServeAnswersToolsWithoutADaemon(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildDashboardTestBin(t, "")
	claudeManifest, err := filepath.Abs(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "config-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	notADir := filepath.Join(t.TempDir(), "cache-is-a-file")
	if err := os.WriteFile(notADir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		manifests string
		cache     string // overrides the isolated cache home
	}{
		{"key off", writeDashboardTestManifest(t, false), ""},
		{"manifest missing", claudeManifest + ";" + filepath.Join(t.TempDir(), "absent.json"), ""},
		{"daemon cannot start", writeDashboardTestManifest(t, true), notADir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			env = append(env, "WS_MCP_CONFIG_MANIFESTS="+tc.manifests)
			if tc.cache != "" {
				env = append(env, "WS_CACHE_HOME="+tc.cache)
			}
			serve, stdin := startServe(t, bin, env, nil)
			_ = stdin.Close()
			if err := waitExit(t, serve, 10*time.Second); err != nil {
				t.Fatalf("serve exit: %v", err)
			}
			if tc.cache == "" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("dashboard directory exists with the dashboard off: %v", err)
				}
			}
		})
	}
}

// TestServeKeepsASameContentDaemonOfAnOlderBuild: a daemon running the same
// bytes as the serve's executable is kept whatever its build time. Claude,
// Codex, and Pi each install their own copy of one release, and the copies'
// mtimes differ; replacing on mtime alone drained every session each time
// another harness started.
func TestServeKeepsASameContentDaemonOfAnOlderBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	newBin := buildDashboardTestBin(t, "")
	oldBin := filepath.Join(t.TempDir(), filepath.Base(newBin))
	data, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldBin, data, 0o755); err != nil {
		t.Fatal(err)
	}
	hourAgo := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldBin, hourAgo, hourAgo); err != nil {
		t.Fatal(err)
	}
	env, dir := dashboardTestEnv(t)

	old := exec.Command(oldBin, "dashboard", "--port", "0")
	old.Env = env
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	oldEp := waitForEndpoint(t, dir, version, 10*time.Second)
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, oldEp); err != nil || info.ContentHash != wsdashboard.ExecutableContentHash(newBin) {
		t.Fatalf("old daemon health = %+v, %v; want the content hash of %s", info, err, newBin)
	}

	serveEnv := append(env, "WS_MCP_CONFIG_MANIFESTS="+writeDashboardTestManifest(t, true))
	serve, stdin := startServe(t, newBin, serveEnv, nil)
	// startServe returned once the serve answered tools/list, after its
	// Ensure ran; the daemon it found is the one it keeps.
	for i := 0; i < 20; i++ {
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil || ep.PID != oldEp.PID || ep.Token != oldEp.Token {
			t.Fatalf("the same-content daemon was replaced: %+v, %v", ep, err)
		}
		// testwait:allow-negative negative survival window confirming same-content daemon is not replaced asynchronously
		time.Sleep(100 * time.Millisecond)
	}
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, oldEp); err != nil || info.PID != oldEp.PID || info.BuildTime != hourAgo.UnixMilli() {
		t.Fatalf("old daemon after serve = %+v, %v", info, err)
	}
	_ = stdin.Close()
	if err := waitExit(t, serve, 10*time.Second); err != nil {
		t.Fatalf("serve exit: %v", err)
	}
	_ = wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, oldEp, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual})
	_ = waitExit(t, old, 10*time.Second)
}
