package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const ladderAuditSecret = "TOPSECRET_TOKEN_999"

// ladderAuditDaemon is a synthetic same-user dashboard running from the
// staged binaries of stateDir, with a bearer token in its argv.
func ladderAuditDaemon(pid int, stateDir string) wsproctree.ProcInfo {
	return wsproctree.ProcInfo{
		PID: pid, PPID: 1, Image: "ws-mcp-dashboard",
		ImagePath: filepath.Join(stateDir, "bin", "ws-mcp-dashboard"),
		UID:       ladderSyntheticUser, Birth: "birth-audit",
		BirthTime:    time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC),
		Cmdline:      []string{"ws-mcp-dashboard", "daemon", "--token=" + ladderAuditSecret},
		CmdlineKnown: true,
	}
}

func TestHolderCutoverLadderForceStopSparesOtherCacheAndAudits(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "target", "dashboard")
	other := filepath.Join(root, "other", "dashboard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestMinorFloor(t, dir, "0.56\n")

	backend := newLadderSyntheticBackend()
	backend.procs[424242] = ladderAuditDaemon(424242, dir)
	backend.procs[515151] = ladderAuditDaemon(515151, other)
	t.Cleanup(wsproctree.InstallCutoverBackend(backend))

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	production := defaultHolderCutoverStartHooks()
	hooks.census, hooks.forceStop = production.census, production.forceStop
	hooks.verifyQuiescent = func(context.Context, string) error { return nil }
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) { return ladderStage("alpha"), nil }

	var logw bytes.Buffer
	if _, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, &logw, nil); err != nil {
		t.Fatalf("ladder: %v", err)
	}
	if killed := backend.killedPIDs(); len(killed) != 1 || killed[0] != 424242 {
		t.Fatalf("kills = %v, want exactly the target survivor 424242", killed)
	}
	if strings.Contains(logw.String(), ladderAuditSecret) {
		t.Fatalf("ladder log leaks an argv token:\n%s", logw.String())
	}

	var killedAudited, otherAudited bool
	for _, line := range strings.Split(logw.String(), "\n") {
		raw, ok := strings.CutPrefix(line, "dashboard: cutover audit ")
		if !ok {
			continue
		}
		var ev wsproctree.CutoverAuditEvent
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		if ev.Action != "cutover" || ev.Scope != "cache-isolated" || ev.Timestamp == "" || ev.Birth != "birth-audit" {
			t.Errorf("incomplete audit record: %+v", ev)
		}
		switch ev.PID {
		case 424242:
			killedAudited = killedAudited || ev.Signal != "none"
		case 515151:
			if ev.Signal != "none" || ev.Outcome != "skipped" || ev.MatchReason != "skipped-other" {
				t.Errorf("other-cache record = %+v, want an unsignalled skip", ev)
			}
			otherAudited = true
		default:
			t.Errorf("audit record for unexpected PID: %+v", ev)
		}
	}
	if !killedAudited || !otherAudited {
		t.Fatalf("audit coverage killed=%v skipped=%v, want both:\n%s", killedAudited, otherAudited, logw.String())
	}
}

func writePristineAuditLogs(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{wsproctree.CutoverAuditLogFileName, wsproctree.CutoverAuditLogRotatedName} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPristineCutoverDirAuditLogs(t *testing.T) {
	names := []string{wsproctree.CutoverAuditLogFileName, wsproctree.CutoverAuditLogRotatedName}
	fill := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		writePristineAuditLogs(t, dir)
		// Every other allowlisted entry, so the read limit is exercised too.
		for _, sub := range []string{stagedBinDir, "launcher", filepath.Join("companion", "scratch")} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{
			lockFileName, "launcher-start.lock", "dashboard.log", "dashboard.stderr.log", "dashboard.crash.log",
			"dashboard.log.1", "dashboard.stderr.log.1", "dashboard.crash.log.1",
		} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	if dir := fill(t); !pristineCutoverDir(dir) {
		t.Fatal("complete allowlist with both audit logs is not pristine")
	}
	for _, name := range []string{endpointFileName, "exec-jobs.db"} {
		t.Run("established "+name, func(t *testing.T) {
			dir := fill(t)
			if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			if pristineCutoverDir(dir) {
				t.Fatalf("directory with %s is pristine", name)
			}
		})
	}
	for _, name := range names {
		t.Run("directory "+name, func(t *testing.T) {
			dir := fill(t)
			path := filepath.Join(dir, name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if pristineCutoverDir(dir) {
				t.Fatalf("directory at %s is pristine", name)
			}
		})
		t.Run("symlink "+name, func(t *testing.T) {
			dir := fill(t)
			path := filepath.Join(dir, name)
			target := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if pristineCutoverDir(dir) {
				t.Fatalf("symlink at %s is pristine", name)
			}
		})
	}
}

// A first start must not be refused because daemon-recover left only its
// audit logs, even when an unattributable proxy is alive. The census uses
// the global scope to stand in for the real default root, where a process
// without a cache-root marker counts as a survivor.
func TestHolderCutoverFirstStartIgnoresAuditLogs(t *testing.T) {
	for _, tc := range []struct {
		name        string
		established bool
	}{
		{"audit logs only", false},
		{"control with established state", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePristineAuditLogs(t, dir)
			if tc.established {
				if err := os.WriteFile(filepath.Join(dir, "exec-jobs.db"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			backend := newLadderSyntheticBackend() // 424242 is an unmarked live ws-mcp proxy
			t.Cleanup(wsproctree.InstallCutoverBackend(backend))
			c := &ladderRegressionCounters{}
			hooks := ladderRegressionHooks(c)
			hooks.preflight = func(context.Context, string) error { return nil }
			hooks.census = func(ctx context.Context, dir string) ([]wsproctree.Survivor, error) {
				c.census++
				return wsproctree.CensusWithOptions(ctx, dir, wsproctree.CutoverOptions{Scope: wsproctree.ScopeGlobalSameUser})
			}
			res, err := runCutoverLadder(context.Background(), dir, "0.57.0", false, false, hooks, io.Discard, nil)
			if tc.established {
				if !errors.Is(err, ErrCutoverHoldersActive) || c.census == 0 {
					t.Fatalf("control: err=%v census=%d, want a census refusal", err, c.census)
				}
			} else if err != nil || !res.crossing || c.census != 0 {
				t.Fatalf("first start: res=%+v err=%v census=%d, want a crossing without census", res, err, c.census)
			}
			if killed := backend.killedPIDs(); len(killed) != 0 {
				t.Fatalf("first start killed %v", killed)
			}
		})
	}
}
