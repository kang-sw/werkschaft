package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

func daemonCutoverSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if filepath.ToSlash(rel) == "dashboard.lock" {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDaemonCutoverTenantHistoryUnresolvedRefusesBeforeMutation(t *testing.T) {
	for _, baseline := range tenantHistoryBaselines {
		t.Run(baseline.name, func(t *testing.T) {
			// The crossing census inside StartDaemon must run on the
			// synthetic backend in this .test binary: without an
			// installed backend wsproctree refuses (safe, but the
			// classification would hinge on the guard), and the real
			// backend must never enumerate host processes under test.
			restore := wsproctree.InstallCutoverBackend(emptyCutoverBackend{})
			defer restore()
			fixture := readTenantHistoryFixture(t, baseline)
			root := extractTenantHistory(t, baseline, fixture)
			floorPath := filepath.Join(root, wsdashboard.MinorFloorFile)
			if err := os.WriteFile(floorPath, []byte("0.55\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := daemonCutoverSnapshot(t, root)
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: root, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			})
			if d != nil {
				d.Close()
			}
			if err == nil {
				t.Fatal("StartDaemon admitted baseline with unresolved history")
			}
			unresolved := baseline.replyIDs[5]
			for _, want := range []string{
				"holder cutover recheck under dashboard.lock",
				"restart the original owner",
				"holder association " + unresolved + " has unresolved turn state",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("StartDaemon refusal %v, want %q", err, want)
				}
			}
			if raw, readErr := os.ReadFile(floorPath); readErr != nil || string(raw) != "0.55\n" {
				t.Fatalf("floor after refusal = %q (%v), want 0.55\\n", raw, readErr)
			}
			if after := daemonCutoverSnapshot(t, root); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("refusal changed frozen history:\nbefore %v\nafter  %v", before, after)
			}
			if _, statErr := os.Stat(filepath.Join(root, "endpoint.json")); !os.IsNotExist(statErr) {
				t.Fatalf("refusal published endpoint: %v", statErr)
			}
		})
	}
}

type daemonCutoverServeResult struct {
	Outcome wsdashboard.Outcome `json:"outcome"`
	Port    int                 `json:"port"`
	PID     int                 `json:"pid"`
	Version string              `json:"version"`
	Error   string              `json:"error"`
	Reason  string              `json:"reason"`
}

func TestDaemonCutoverInProcessFailureOutcome(t *testing.T) {
	// Normal-binary fixture at a crossing floor: the linker-injected
	// synthetic empty backend (see daemon_recover.go) keeps the
	// in-process successor's locked cutover census off the real host
	// process table — a .test guard cannot fire in this binary.
	bin := buildDashboardTestBinLD(t, "-X main.version=0.56.0-dev -X main.cutoverBackendStubForTest=empty")
	env, dir := dashboardTestEnv(t)
	env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true), daemonStartServeEnvironment+"=1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, wsdashboard.MinorFloorFile), []byte("0.55\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "holders"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "holders", "legacy.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	staleEndpoint := writeStaleCutoverEndpoint(t, dir)
	image := daemonServeTestImage(t, bin, dir)
	hash, err := wsexecidentity.Hash(image)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(image, "daemon-start")
	cmd.Env = append(env, wsexecidentity.ExpectedEnvironment+"="+hash)
	daemonServeTestDetach(cmd)
	output, err := cmd.StdoutPipe()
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
	child := trackStartedChild(t, cmd, output, stderr)
	var result daemonCutoverServeResult
	if err := wsexecidentity.ReadLine(output, hash); err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(output).Decode(&result); err != nil {
		t.Fatal(err)
	}
	_ = output.Close()
	_ = stderr.Close()
	if result.Outcome != wsdashboard.OutcomeUnavailable {
		t.Fatalf("in-process failure outcome = %+v, want unavailable", result)
	}
	if result.Reason != "cutover_records_unresolved" || result.Port != 0 || result.PID != 0 || result.Version != "0.56.0-dev" {
		t.Fatalf("in-process failure identity = %+v, want zero port/PID, candidate version, records reason (never stale endpoint identity)", result)
	}
	for _, want := range []string{
		"holder cutover recheck under dashboard.lock failed before minor floor advancement",
		"minor floor and original data are unchanged",
		"restart the original owner to complete normal durable consumption, then retry the upgrade",
		"holder cutover preflight: legacy holders",
		"legacy holder descriptor remains",
	} {
		if !strings.Contains(result.Error, want) {
			t.Fatalf("in-process failure error = %q, want %q", result.Error, want)
		}
	}
	for _, timeoutOnly := range []string{"successor did not become ready", "no automatic old-version start"} {
		if strings.Contains(result.Error, timeoutOnly) {
			t.Fatalf("in-process failure error = %q, must not be start-wait timeout %q", result.Error, timeoutOnly)
		}
	}
	if raw, readErr := os.ReadFile(filepath.Join(dir, wsdashboard.MinorFloorFile)); readErr != nil || string(raw) != "0.55\n" {
		t.Fatalf("floor after in-process failure = %q (%v), want 0.55\\n", raw, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(statErr) {
		t.Fatalf("in-process failure created metadata store: %v", statErr)
	}
	if got, readErr := os.ReadFile(filepath.Join(dir, "endpoint.json")); readErr != nil || string(got) != string(staleEndpoint) {
		t.Fatalf("serving refusal replaced the pre-seeded stale endpoint: %q (%v)", got, readErr)
	}
	var exitErr *exec.ExitError
	if err := child.waitExit(t); !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("in-process failure exit = %v, want exit status 1", err)
	}
	// The serving successor's own diagnostics land in the redirected
	// stderr log, never as a second JSON line on the outcome pipe.
	stderrLog, readErr := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log"))
	if readErr != nil {
		t.Fatalf("serving stderr log unreadable: %v", readErr)
	}
	for _, want := range []string{
		"ws-mcp dashboard:",
		"holder cutover recheck under dashboard.lock failed before minor floor advancement",
		"legacy holder descriptor remains",
	} {
		if !strings.Contains(string(stderrLog), want) {
			t.Fatalf("serving stderr log = %q, want %q", stderrLog, want)
		}
	}
}
