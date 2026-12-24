package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardReplacementLifetimeWiring(t *testing.T) {
	for _, entry := range []string{"daemon-start older", "serve upgrade", "LAN swap"} {
		t.Run(entry, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("WS_CACHE_HOME", filepath.Join(root, "cache"))
			t.Setenv("WS_CONFIG_HOME", filepath.Join(root, "config"))
			t.Setenv("WS_MCP_CONFIG_MANIFESTS", writeProxyTestManifest(t, true))
			t.Setenv("WS_MCP_NO_DASHBOARD", "")
			// Derive fixtures from the binary version so minor bumps do not
			// trip the prior-minor cutover check (ErrCutoverHoldersActive).
			verParts := strings.SplitN(version, ".", 3)
			if len(verParts) < 3 {
				t.Fatalf("unexpected version %q", version)
			}
			currentMinor := verParts[0] + "." + verParts[1]
			dir, err := wsdashboard.Dir("")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, wsdashboard.MinorFloorFile), []byte(currentMinor+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var shutdowns atomic.Int32
			oldVersion := currentMinor + ".0-alpha"
			if entry == "LAN swap" {
				oldVersion = version
			}
			info := wsdashboard.HealthInfo{Service: "ws-dashboard", PID: os.Getpid(), Version: oldVersion, StartedAt: "predecessor"}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/health" {
					_ = json.NewEncoder(w).Encode(info)
					return
				}
				if r.URL.Path == "/shutdown" {
					shutdowns.Add(1)
					w.WriteHeader(http.StatusAccepted)
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()
			ep := wsdashboard.Endpoint{Port: srv.Listener.Addr().(*net.TCPAddr).Port, PID: info.PID, Version: info.Version, Token: "predecessor"}
			raw, err := json.Marshal(ep)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}

			denial := errors.New("breakaway denied; set WS_MCP_DAEMON_JOB_LIFETIME=1 to opt in")
			original := prepareDashboardSuccessor
			t.Cleanup(func() { prepareDashboardSuccessor = original })
			var strictModes []bool
			var intents []string
			prepareDashboardSuccessor = func(_ context.Context, exe string, args []string, gotDir string, strict bool) (func(bool) error, error) {
				strictModes = append(strictModes, strict)
				if exe == "" || filepath.Clean(gotDir) != filepath.Clean(dir) && !sameTestDirectory(gotDir, dir) {
					return nil, errors.New("wrong successor executable or directory")
				}
				if at := slices.Index(args, "--start-intent"); at >= 0 && at+1 < len(args) {
					intents = append(intents, args[at+1])
				}
				return nil, denial
			}
			var log bytes.Buffer
			switch entry {
			case "daemon-start older":
				daemonStartWithEnsure(nil, func(ctx context.Context, opts wsdashboard.EnsureOptions) (wsdashboard.Outcome, error) {
					if opts.Replace {
						t.Fatal("plain daemon-start unexpectedly set --replace")
					}
					outcome, err := wsdashboard.Ensure(ctx, opts)
					if outcome != wsdashboard.OutcomeUnavailable || !errors.Is(err, denial) {
						t.Fatalf("Ensure = %s, %v", outcome, err)
					}
					// Intercept the CLI exit after exercising the real Ensure.
					return wsdashboard.OutcomeRunning, nil
				})
			case "serve upgrade":
				spawn, prepare, _ := dashboardStarters(context.Background(), dir, func() (string, error) { return "candidate", nil }, false, nil)
				outcome := startDashboard(context.Background(), mcp.DashboardSettings{Enabled: true}, dir, 0, "", spawn, prepare, &log)
				if outcome != wsdashboard.OutcomeUnavailable || !strings.Contains(log.String(), "ws-mcp: dashboard unavailable") || !strings.Contains(log.String(), denial.Error()) {
					t.Fatalf("outcome %s, log %q", outcome, log.String())
				}
			case "LAN swap":
				configDir := os.Getenv("WS_CONFIG_HOME")
				if err := os.MkdirAll(configDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(configDir, "config.json"), []byte(`{"schema_version":1,"overrides":{"dashboard.lan_enabled":"true"}}`), 0o600); err != nil {
					t.Fatal(err)
				}
				server := mcp.NewServer(root, version, sourceCommit)
				configPath, err := server.GlobalConfigPath()
				if err != nil {
					t.Fatal(err)
				}
				if !server.DashboardApplies() || !server.DashboardSettings().LAN {
					t.Fatal("LAN fixture settings did not apply")
				}
				h := &proxyHost{dir: dir, port: ep.Port, configPath: filepath.Clean(configPath), logw: &log}
				// Joining the existing background group proves the attempt reached
				// its result and synchronizes log/guard reads without a sleep.
				join := func() {
					done := make(chan struct{})
					go func() { h.background.Wait(); close(done) }()
					wstestutil.WaitSignal(t, "LAN replacement completion", done)
				}
				h.applyLANChange(server)
				join()
				if h.replacing.Load() || !strings.Contains(log.String(), "LAN mode change did not take") || !strings.Contains(log.String(), denial.Error()) {
					t.Fatalf("replacing=%v, log=%q", h.replacing.Load(), log.String())
				}
				h.applyLANChange(server)
				join()
			}
			wantCalls, wantIntent := 1, string(wsdashboard.StartIntentUpgrade)
			if entry == "LAN swap" {
				wantCalls, wantIntent = 2, string(wsdashboard.StartIntentReplace)
			}
			if len(strictModes) != wantCalls || len(intents) != wantCalls {
				t.Fatalf("preparations=%v intents=%v", strictModes, intents)
			}
			for i, strict := range strictModes {
				if strict || intents[i] != wantIntent {
					t.Fatalf("preparations=%v intents=%v", strictModes, intents)
				}
			}
			if shutdowns.Load() != 0 {
				t.Fatal("denied replacement drained predecessor")
			}
			if _, err := wsdashboard.Health(context.Background(), srv.Client(), ep); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func sameTestDirectory(a, b string) bool {
	x, e := filepath.EvalSymlinks(a)
	y, f := filepath.EvalSymlinks(b)
	return e == nil && f == nil && x == y
}
