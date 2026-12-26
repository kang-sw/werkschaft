package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	// workerExecSecret marks every synthetic credential, so a check can look
	// for one anywhere without printing an environment.
	workerExecSecret  = "synthetic-live-"
	workerExecSession = "synthetic-session"
	workerExecJobTemp = "/synthetic/job-tmp"
)

// This process may be a lock controller's payload or sync command: it reports
// checks on its environment, never values, and stops.
func init() {
	if len(os.Args) != 3 || os.Args[1] != "worker-exec-env-fixture" {
		return
	}
	token, tokenSet := os.LookupEnv(wsharnessenv.WorkerToken)
	marker, markerSet := os.LookupEnv(wsharnessenv.WorkerMarker)
	body, _ := json.Marshal(map[string]bool{
		"scrubbed":       token == wsharnessenv.WorkerTokenSentinel && marker == "1" && os.Getenv(wsharnessenv.WorkerEndpoint) == "",
		"no identity":    !tokenSet && !markerSet,
		"session key":    os.Getenv(wsharnessenv.WorkerSessionKey) == workerExecSession,
		"job temp":       os.Getenv("GOTMPDIR") == workerExecJobTemp,
		"credential":     strings.Contains(strings.Join(os.Environ(), "\n"), workerExecSecret),
		"v0.56.2 grants": strings.TrimSpace(token) == "", // hosted_cli.go, proxy.go
	})
	if os.Args[2] == "-" {
		fmt.Println(string(body))
	} else if err := os.WriteFile(os.Args[2], body, 0o600); err != nil {
		os.Exit(90)
	}
	os.Exit(0)
}

func workerExecIssued() []string {
	return []string{
		wsharnessenv.WorkerToken + "=" + workerExecSecret + "token",
		wsharnessenv.WorkerEndpoint + "=http://127.0.0.1:1/" + workerExecSecret + "endpoint",
		wsharnessenv.WorkerSessionKey + "=" + workerExecSession,
		wsharnessenv.WorkerMarker + "=1",
	}
}

func checkWorkerExecReport(t *testing.T, body []byte, want map[string]bool) {
	t.Helper()
	var got map[string]bool
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("no environment report: %v", err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("environment report = %v, want %v", got, want)
	}
}

// TestWorkerExecRemoteHoldEnvironment: a held lock's local command runs under
// the controller's environment with the caller's overrides on top, which may
// not blank a worker's identity.
func TestWorkerExecRemoteHoldEnvironment(t *testing.T) {
	issued := workerExecIssued()
	blanks := fmt.Sprintf(`{"WS_MCP_PI_TOKEN":"","WS_MCP_PI_ENDPOINT":"","WS_MCP_WORKER":"","ws_mcp_worker":"","GOTMPDIR":%q}`, workerExecJobTemp)
	plain := fmt.Sprintf(`{"GOTMPDIR":%q}`, workerExecJobTemp)
	for _, tc := range []struct {
		name            string
		identity        []string
		overlay         string
		worker, session bool
	}{
		{"scrubbed", wsharnessenv.WorkerExec(issued), plain, true, true},
		{"scrubbed with blanks", wsharnessenv.WorkerExec(issued), blanks, true, true},
		{"issued with blanks", issued, blanks, true, true},
		{"session key only with blanks", issued[2:3], blanks, true, true},
		{"marker only with blanks", issued[3:], blanks, true, false},
		{"lead", nil, plain, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Hold = true
			opts.Remote.EnvJSON = tc.overlay
			opts.Payload = []string{f.self, "worker-exec-env-fixture", "-"}
			opts.Env = append(opts.Env, tc.identity...)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			checkWorkerExecReport(t, []byte(a.out.String()), map[string]bool{
				"scrubbed": tc.worker, "no identity": !tc.worker, "session key": tc.session,
				"job temp": true, "credential": false, "v0.56.2 grants": !tc.worker,
			})
		})
	}
}

// TestWorkerExecRemoteRunEnvironment: the target gets the caller's explicit
// overrides alone, and the local sync command the controller's environment.
func TestWorkerExecRemoteRunEnvironment(t *testing.T) {
	f := newControllerFixture(t)
	dir := wstestutil.CanonicalTempDir(t)
	start, synced := filepath.Join(dir, "start.json"), filepath.Join(dir, "sync.json")
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self,
		SyncDriver: wslockremote.SyncDriverExternal, SyncExternalCmd: fmt.Sprintf(`"%s" worker-exec-env-fixture "%s"`, f.self, synced)}})
	controllerPut(t, filepath.Join(f.work, "tree", "source"), "x")
	opts := f.opts
	opts.Remote.Sync = []string{"tree"}
	opts.Remote.EnvJSON = `{"FOO":"bar"}`
	opts.Env = wsharnessenv.WorkerExec(append(append(opts.Env, workerExecIssued()...), "GOTMPDIR="+workerExecJobTemp,
		"LOCK_CONTROLLER_PROTOCOL=transfer-tune", "LOCK_CONTROLLER_START="+start))
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 0)

	body, err := os.ReadFile(start)
	if err != nil {
		t.Fatal(err)
	}
	var control wslockremote.Control
	if err := json.Unmarshal(body, &control); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(control.Env, map[string]string{"FOO": "bar"}) {
		t.Error("the target's environment is not exactly the explicit overrides")
	}
	for _, kept := range []string{workerExecSecret, workerExecSession, wsharnessenv.WorkerTokenSentinel} {
		if strings.Contains(string(body), kept) {
			t.Error("the start message holds a worker's identity")
		}
	}
	if body, err = os.ReadFile(synced); err != nil {
		t.Fatal(err)
	}
	checkWorkerExecReport(t, body, map[string]bool{"scrubbed": true, "no identity": false, "session key": true, "job temp": true, "credential": false, "v0.56.2 grants": false})
}
