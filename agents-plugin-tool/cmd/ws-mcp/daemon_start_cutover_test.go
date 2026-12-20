package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDaemonStartCutoverStopHoldersFlagWiring(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(root, "config"))
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"absent by default", nil, false},
		{"explicit false", []string{"--cutover-stop-holders=false"}, false},
		{"explicit true", []string{"--cutover-stop-holders"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			daemonStartWithEnsure(tc.args, func(_ context.Context, opts wsdashboard.EnsureOptions) (wsdashboard.Outcome, error) {
				called = true
				if opts.CutoverStopHolders != tc.want {
					t.Fatalf("EnsureOptions.CutoverStopHolders = %v, want %v", opts.CutoverStopHolders, tc.want)
				}
				return wsdashboard.OutcomeRunning, nil
			})
			if !called {
				t.Fatal("Ensure not called")
			}
		})
	}
}

func recvDaemonStartCutoverPipe(t *testing.T, condition string, ch <-chan string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case got := <-ch:
		return got
	case <-ctx.Done():
		t.Fatalf("%s did not complete: %v", condition, ctx.Err())
		return ""
	}
}

// runDaemonStartCutoverBinary runs the built ws-mcp daemon-start in the
// non-serving (detached successor) mode and captures stdout and stderr
// separately until both reach EOF at starter exit.
func runDaemonStartCutoverBinary(t *testing.T, bin string, env []string, args []string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"daemon-start"}, args...)...)
	hash, err := wsexecidentity.Hash(bin)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(append([]string(nil), env...), wsexecidentity.ExpectedEnvironment+"="+hash)
	daemonServeTestDetach(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := trackStartedChild(t, cmd, stdout, stderr)
	stdoutCh := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(stdout)
		stdoutCh <- string(raw)
	}()
	stderrCh := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(stderr)
		stderrCh <- string(raw)
	}()
	out := recvDaemonStartCutoverPipe(t, "daemon-start stdout", stdoutCh)
	errText := recvDaemonStartCutoverPipe(t, "daemon-start stderr", stderrCh)
	return out, errText, child.waitExit(t)
}

func TestDaemonCutoverNonServingRefusalJSON(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.56.0-dev")
	for _, tc := range []struct {
		name       string
		optIn      bool
		successor  string
		notWant    []string
		stderrWant string
		errorWants []string
	}{
		{
			name:       "without opt-in detached successor is classified from census",
			optIn:      false,
			successor:  "holder cutover recheck under dashboard.lock failed before minor floor advancement",
			stderrWant: "successor did not become ready",
			errorWants: []string{"successor did not become ready", "legacy holder descriptor remains"},
			notWant:    []string{"--cutover-stop-holders"},
		},
		{
			name:       "with opt-in successor receives the stop flag",
			optIn:      true,
			successor:  "after --cutover-stop-holders was requested",
			stderrWant: "after --cutover-stop-holders was requested",
			errorWants: []string{"after --cutover-stop-holders was requested", "legacy holder descriptor remains"},
			notWant:    []string{"or re-run with --cutover-stop-holders"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
			env = filterDaemonServeEnvironment(env)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, wsdashboard.MinorFloorFile), []byte("0.55\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dir, "holders"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "holders", "legacy.json"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			staleEndpoint := []byte(`{"schema_version":1,"port":54399,"pid":424242,"version":"0.55.9-dev","token":"stale-token","started_at":"2026-01-01T00:00:00Z"}` + "\n")
			if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), staleEndpoint, 0o600); err != nil {
				t.Fatal(err)
			}

			args := []string{"--start-wait", "1ms"}
			if tc.optIn {
				args = append(args, "--cutover-stop-holders")
			}
			stdout, stderr, exitErr := runDaemonStartCutoverBinary(t, bin, env, args)

			var exitStatus *exec.ExitError
			if !errors.As(exitErr, &exitStatus) || exitStatus.ExitCode() != 1 {
				t.Fatalf("non-serving exit = %v, want exit status 1 (stdout=%q stderr=%q)", exitErr, stdout, stderr)
			}
			// Stdout carries the executable-identity handshake line first
			// (the caller requested it via the identity environment), then
			// exactly one JSON result line.
			var jsonLines []string
			for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
				if strings.HasPrefix(line, "{") {
					jsonLines = append(jsonLines, line)
				}
			}
			if len(jsonLines) != 1 {
				t.Fatalf("non-serving stdout = %q, want identity line plus exactly one JSON result", stdout)
			}
			trimmed := jsonLines[0]
			var result map[string]any
			if err := json.Unmarshal([]byte(trimmed), &result); err != nil {
				t.Fatalf("non-serving stdout = %q, want one JSON result: %v", stdout, err)
			}
			if result["outcome"] != "unavailable" || result["port"] != float64(0) || result["pid"] != float64(0) ||
				result["version"] != "0.56.0-dev" || result["reason"] != "cutover_records_unresolved" {
				t.Fatalf("non-serving result = %v, want unavailable with zero identity, candidate version, records reason", result)
			}
			errorText, _ := result["error"].(string)
			for _, want := range tc.errorWants {
				if !strings.Contains(errorText, want) {
					t.Fatalf("non-serving error = %q, want %q", errorText, want)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(errorText, notWant) {
					t.Fatalf("non-serving error = %q, must not contain %q", errorText, notWant)
				}
			}
			if !strings.Contains(stderr, "ws-mcp daemon-start:") || !strings.Contains(stderr, tc.stderrWant) {
				t.Fatalf("non-serving stderr = %q, want starter failure containing %q", stderr, tc.stderrWant)
			}
			if strings.Contains(stderr, `"reason"`) {
				t.Fatalf("non-serving stderr = %q, JSON reason belongs on stdout only", stderr)
			}

			// The detached successor proves argv plumbing through its
			// redirected diagnostic log; wait for that causal record.
			wstestutil.Wait(t, "detached successor diagnostic", func() (bool, string) {
				raw, readErr := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log"))
				return readErr == nil && strings.Contains(string(raw), tc.successor),
					fmt.Sprintf("%q (%v)", raw, readErr)
			})

			if raw, readErr := os.ReadFile(filepath.Join(dir, wsdashboard.MinorFloorFile)); readErr != nil || string(raw) != "0.55\n" {
				t.Fatalf("floor after non-serving refusal = %q (%v), want 0.55\\n", raw, readErr)
			}
			if raw, readErr := os.ReadFile(filepath.Join(dir, "endpoint.json")); readErr != nil || string(raw) != string(staleEndpoint) {
				t.Fatalf("stale endpoint after non-serving refusal = %q (%v), want pre-seeded bytes untouched", raw, readErr)
			}
			if raw, readErr := os.ReadFile(filepath.Join(dir, "holders", "legacy.json")); readErr != nil || string(raw) != "{}\n" {
				t.Fatalf("legacy record after refusal = %q (%v), want untouched", raw, readErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(statErr) {
				t.Fatalf("metadata store created by refusal: %v", statErr)
			}
		})
	}
}

func filterDaemonServeEnvironment(env []string) []string {
	prefix := daemonStartServeEnvironment + "="
	out := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return out
}
