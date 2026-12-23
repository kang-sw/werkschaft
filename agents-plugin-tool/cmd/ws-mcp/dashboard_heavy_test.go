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
	firstChild := trackStartedChild(t, first)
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
	if err := firstChild.waitExit(t); err != nil {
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
	daemonChild := trackStartedChild(t, daemon)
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
	if err := daemonChild.waitExit(t); err != nil {
		t.Fatalf("daemon exit: %v", err)
	}
	if host.PollerRunning() {
		t.Fatal("the daemon's exit must release the tracker poll lock")
	}
}

// TestDaemonStartReplacesAnOlderDaemonThatThenOutlivesStarter: the handoff end
// to end with real processes. An older daemon runs; a newer ws-mcp daemon-start
// asks the older daemon to stop, starts a detached daemon that writes its
// endpoint file, reports the replacement outcome, and keeps serving after the
// starter exits.
func TestDaemonStartReplacesAnOlderDaemonThatThenOutlivesStarter(t *testing.T) {
	if runtime.GOOS == "windows" {
		// This isolated fixture accepts the CI job lifetime when breakaway is denied.
		t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	}
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	// Exercise an ordinary patch replacement without crossing a minor.
	const oldVersion, newVersion = "0.56.0", "0.56.2-dev"
	oldBin := buildDashboardTestBin(t, oldVersion)
	newBin := buildDashboardTestBin(t, newVersion)
	env, dir := dashboardTestEnv(t)

	old := exec.Command(oldBin, "dashboard", "--port", "0")
	old.Env = env
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	oldChild := trackStartedChild(t, old)
	oldEp := waitForEndpoint(t, dir, oldVersion, 0)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	startEnv := append(env, "WS_MCP_CONFIG_MANIFESTS="+writeDashboardTestManifest(t, true))
	var stdout, diagnostics bytes.Buffer
	starter := exec.CommandContext(ctx, newBin, "daemon-start")
	starter.Env = startEnv
	starter.Stdout = &stdout
	starter.Stderr = &diagnostics
	if err := starter.Run(); err != nil {
		t.Fatalf("daemon-start failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), diagnostics.String())
	}
	var outcome struct {
		Outcome wsdashboard.Outcome `json:"outcome"`
		Port    int                 `json:"port"`
		PID     int                 `json:"pid"`
		Version string              `json:"version"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &outcome); err != nil {
		t.Fatalf("decode daemon-start output %q: %v", stdout.String(), err)
	}
	if outcome.Outcome != wsdashboard.OutcomeReplaced || outcome.Version != newVersion {
		t.Fatalf("daemon-start outcome = %+v, want outcome %q version %q", outcome, wsdashboard.OutcomeReplaced, newVersion)
	}

	newEp := waitForEndpoint(t, dir, newVersion, 0)
	if newEp.Token == oldEp.Token || newEp.PID == oldEp.PID {
		t.Fatalf("endpoint not replaced: %+v", newEp)
	}
	if err := oldChild.waitExit(t); err != nil {
		t.Fatalf("older daemon exit: %v", err)
	}
	if !strings.Contains(diagnostics.String(), "preflight admitted; requesting shutdown of daemon "+oldVersion) {
		t.Fatal("daemon-start did not report successor readiness before requesting drain")
	}
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, newEp); err != nil || info.Version != newVersion {
		t.Fatalf("daemon after daemon-start exited: %+v, %v", info, err)
	}
}

// TestDaemonStartReplacesOlderSameVersionBuildWithoutPingPong: ordinary
// daemon-start replaces an equal-version daemon whose positive build time is
// strictly older, and an older or equal-mtime binary with a different hash
// keeps the newer build running without ping-pong.
func TestDaemonStartReplacesOlderSameVersionBuildWithoutPingPong(t *testing.T) {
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
	oldChild := trackStartedChild(t, old)
	oldEp := waitForEndpoint(t, dir, version, 0)
	oldInfo, err := wsdashboard.Health(context.Background(), dashboardTestClient, oldEp)
	if err != nil || oldInfo.BuildTime != hourAgo.UnixMilli() {
		t.Fatalf("old daemon health = %+v, %v; want build time %d from its executable", oldInfo, err, hourAgo.UnixMilli())
	}
	newBuildTime := wsdashboard.ExecutableBuildTime(newBin)
	if newBuildTime <= oldInfo.BuildTime || wsdashboard.ExecutableContentHash(newBin) == oldInfo.ContentHash {
		t.Fatal("precondition: daemon-start must use a newer build of different content")
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	startEnv := append(env, "WS_MCP_CONFIG_MANIFESTS="+writeDashboardTestManifest(t, true))
	var newStdout, newStderr bytes.Buffer
	starter := exec.CommandContext(ctx, newBin, "daemon-start")
	starter.Env = startEnv
	starter.Stdout = &newStdout
	starter.Stderr = &newStderr
	if err := starter.Run(); err != nil {
		t.Fatalf("daemon-start newer build failed: %v\nstdout=%s\nstderr=%s", err, newStdout.String(), newStderr.String())
	}
	var newResult struct {
		Outcome wsdashboard.Outcome `json:"outcome"`
		PID     int                 `json:"pid"`
	}
	if err := json.Unmarshal(newStdout.Bytes(), &newResult); err != nil {
		t.Fatalf("decode daemon-start output %q: %v", newStdout.String(), err)
	}
	if newResult.Outcome != wsdashboard.OutcomeReplaced {
		t.Fatalf("newer build outcome = %+v, want %q", newResult, wsdashboard.OutcomeReplaced)
	}

	var newEp wsdashboard.Endpoint
	wstestutil.Wait(t, "replacement endpoint with new PID and token", func() (bool, string) {
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return false, err.Error()
		}
		if ep.PID == oldEp.PID || ep.Token == oldEp.Token {
			return false, "endpoint still belongs to old daemon"
		}
		newEp = ep
		return true, ""
	})
	if err := oldChild.waitExit(t); err != nil {
		t.Fatalf("older same-version daemon exit: %v", err)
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
	var oldStdout, oldStderr bytes.Buffer
	oldStarter := exec.CommandContext(ctx, oldBin, "daemon-start")
	oldStarter.Env = startEnv
	oldStarter.Stdout = &oldStdout
	oldStarter.Stderr = &oldStderr
	if err := oldStarter.Run(); err != nil {
		t.Fatalf("old daemon-start failed: %v\nstdout=%s\nstderr=%s", err, oldStdout.String(), oldStderr.String())
	}
	var oldResult struct {
		Outcome wsdashboard.Outcome `json:"outcome"`
		PID     int                 `json:"pid"`
	}
	if err := json.Unmarshal(oldStdout.Bytes(), &oldResult); err != nil {
		t.Fatalf("decode old daemon-start output %q: %v", oldStdout.String(), err)
	}
	if oldResult.Outcome != wsdashboard.OutcomeRunning || oldResult.PID != newEp.PID {
		t.Fatalf("older same-version binary outcome = %+v, want running pid %d", oldResult, newEp.PID)
	}
	if ep, err := wsdashboard.ReadEndpoint(dir); err != nil || ep.PID != newEp.PID || ep.Token != newEp.Token {
		t.Fatalf("older same-version binary replaced newer daemon (ping-pong): %+v, %v", ep, err)
	}
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, newEp, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
}

// TestServeRejectsWithoutADaemon: raw serve --stdio rejects immediately without
// a daemon when the dashboard is off, its manifest is missing, or the daemon
// cannot start, and daemon-start also fails when the daemon cannot start.
func TestServeRejectsWithoutADaemon(t *testing.T) {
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
		name            string
		manifests       string
		cache           string // overrides the isolated cache home
		daemonStartFail bool
	}{
		{"key off", writeDashboardTestManifest(t, false), "", false},
		{"manifest missing", claudeManifest + ";" + filepath.Join(t.TempDir(), "absent.json"), "", false},
		{"daemon cannot start", writeDashboardTestManifest(t, true), notADir, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			env = append(env, "WS_MCP_CONFIG_MANIFESTS="+tc.manifests)
			if tc.cache != "" {
				env = append(env, "WS_CACHE_HOME="+tc.cache)
			}

			pr, pw, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer pw.Close()

			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()

			serve := exec.CommandContext(ctx, bin, "serve", "--stdio", "--root", t.TempDir())
			serve.Env = env
			var stdout, stderr bytes.Buffer
			serve.Stdin = pr
			serve.Stdout = &stdout
			serve.Stderr = &stderr
			if err := serve.Start(); err != nil {
				_ = pr.Close()
				t.Fatal(err)
			}
			serveChild := trackStartedChild(t, serve)
			_ = pr.Close()

			waitErr := serveChild.wait()
			if waitErr == nil {
				t.Fatalf("serve --stdio unexpectedly succeeded; stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
			var exitErr *exec.ExitError
			if !errors.As(waitErr, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("serve --stdio err = %v, want exit code 1 (stderr=%q)", waitErr, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("serve --stdio wrote to stdout on refusal: %q", stdout.String())
			}
			diag := stderr.String()
			for _, want := range []string{
				"ws-mcp serve:",
				"direct execution without the dashboard daemon is no longer supported",
			} {
				if !strings.Contains(diag, want) {
					t.Fatalf("serve --stdio stderr = %q, want %q", diag, want)
				}
			}
			if tc.cache == "" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("dashboard directory exists after serve refusal: %v", err)
				}
			}
			if tc.daemonStartFail {
				start := exec.CommandContext(ctx, bin, "daemon-start")
				start.Env = env
				out, startErr := start.CombinedOutput()
				if startErr == nil {
					t.Fatalf("daemon-start unexpectedly succeeded with file cache home:\n%s", out)
				}
			}
		})
	}
}

// TestDaemonStartKeepsASameContentDaemonOfAnOlderBuild: a daemon running the
// same bytes as the daemon-start executable is kept whatever its build time.
// Claude, Codex, and Pi each install their own copy of one release, and the
// copies' mtimes differ; replacing on mtime alone drained every session each
// time another harness started.
func TestDaemonStartKeepsASameContentDaemonOfAnOlderBuild(t *testing.T) {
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
	oldChild := trackStartedChild(t, old)
	oldEp := waitForEndpoint(t, dir, version, 0)
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, oldEp); err != nil || info.ContentHash != wsdashboard.ExecutableContentHash(newBin) {
		t.Fatalf("old daemon health = %+v, %v; want the content hash of %s", info, err, newBin)
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	startEnv := append(env, "WS_MCP_CONFIG_MANIFESTS="+writeDashboardTestManifest(t, true))
	var stdout, stderr bytes.Buffer
	starter := exec.CommandContext(ctx, newBin, "daemon-start")
	starter.Env = startEnv
	starter.Stdout = &stdout
	starter.Stderr = &stderr
	if err := starter.Run(); err != nil {
		t.Fatalf("daemon-start failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	var result struct {
		Outcome wsdashboard.Outcome `json:"outcome"`
		PID     int                 `json:"pid"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode daemon-start output %q: %v", stdout.String(), err)
	}
	if result.Outcome != wsdashboard.OutcomeRunning || result.PID != oldEp.PID {
		t.Fatalf("daemon-start outcome = %+v, want running pid %d", result, oldEp.PID)
	}
	if ep, err := wsdashboard.ReadEndpoint(dir); err != nil || ep.PID != oldEp.PID || ep.Token != oldEp.Token {
		t.Fatalf("the same-content daemon was replaced: %+v, %v", ep, err)
	}
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, oldEp); err != nil || info.PID != oldEp.PID || info.BuildTime != hourAgo.UnixMilli() {
		t.Fatalf("old daemon after daemon-start = %+v, %v", info, err)
	}
	_ = wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, oldEp, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual})
	_ = oldChild.waitExit(t)
}
