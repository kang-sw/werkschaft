package wslockremote

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

const workerExecSecret = "synthetic-live-"

// TestWorkerExecSyncHelper is the external sync command. It reports what kind
// of value each name holds, never the value.
func TestWorkerExecSyncHelper(t *testing.T) {
	if os.Getenv("WS_WORKER_EXEC_SYNC_HELPER") != "1" {
		return
	}
	report := map[string]bool{
		"sentinel":       os.Getenv(wsharnessenv.WorkerToken) == wsharnessenv.WorkerTokenSentinel,
		"blank endpoint": os.Getenv(wsharnessenv.WorkerEndpoint) == "",
		"marker":         os.Getenv(wsharnessenv.WorkerMarker) == "1",
		"kept":           os.Getenv("KEEP") == "1",
		"no credential":  !strings.Contains(strings.Join(os.Environ(), "\n"), workerExecSecret),
	}
	body, _ := json.Marshal(report)
	if err := os.WriteFile("worker-exec-env.json", body, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestWorkerExecExternalSync: the user's sync command runs under the plan's
// environment, or under the lock controller's own when the plan has none.
func TestWorkerExecExternalSync(t *testing.T) {
	scrubbed := wsharnessenv.WorkerExec(append(os.Environ(), "KEEP=1", "WS_WORKER_EXEC_SYNC_HELPER=1",
		wsharnessenv.WorkerToken+"="+workerExecSecret+"token", wsharnessenv.WorkerEndpoint+"="+workerExecSecret+"endpoint"))
	for _, tc := range []struct {
		name string
		env  []string
	}{{"plan environment", scrubbed}, {"process environment", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			// The plan's environment must win over the process's own.
			t.Setenv(wsharnessenv.WorkerToken, workerExecSecret+"process")
			if tc.env == nil {
				for _, name := range []string{"KEEP", "WS_WORKER_EXEC_SYNC_HELPER", wsharnessenv.WorkerMarker} {
					t.Setenv(name, "1")
				}
				t.Setenv(wsharnessenv.WorkerToken, wsharnessenv.WorkerTokenSentinel)
				t.Setenv(wsharnessenv.WorkerEndpoint, "")
			}
			root := t.TempDir()
			mustSync(t, externalSyncDriver{}.Push(context.Background(), SyncPlan{LocalRoot: root, Dirs: []string{"."}, Env: tc.env,
				Profile: Profile{Host: "host", RemoteRoot: "/remote", SyncExternalCmd: fmt.Sprintf("\"%s\" -test.run=^TestWorkerExecSyncHelper$", os.Args[0])}}))
			body, err := os.ReadFile(filepath.Join(root, "worker-exec-env.json"))
			mustSync(t, err)
			var report map[string]bool
			mustSync(t, json.Unmarshal(body, &report))
			if len(report) != 5 {
				t.Fatalf("report has %d checks", len(report))
			}
			for check, ok := range report {
				if !ok {
					t.Errorf("sync command environment: %s failed", check)
				}
			}
		})
	}
}
