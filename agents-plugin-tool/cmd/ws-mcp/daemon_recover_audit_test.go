package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	recoverAuditSecret = "TOPSECRET_TOKEN_999"
	recoverAuditUser   = "uid:501"

	recoverPIDTarget      = 700 // daemon staged under the target root
	recoverPIDOtherDaemon = 710 // daemon staged under another root
	recoverPIDOtherHolder = 720 // Go holder naming another root in argv
	recoverPIDUnmarked    = 730 // ws-mcp without any cache-root marker
)

// recoverAuditBackend is an in-memory process table. Terminate removes a
// row; no real process is ever read or signalled.
type recoverAuditBackend struct {
	procs  map[int]wsproctree.ProcInfo
	killed []int
}

func newRecoverAuditBackend(target, other string) *recoverAuditBackend {
	base := time.Date(2026, 12, 27, 1, 2, 3, 0, time.UTC)
	b := &recoverAuditBackend{procs: map[int]wsproctree.ProcInfo{}}
	add := func(pid int, image, path string, argv ...string) {
		b.procs[pid] = wsproctree.ProcInfo{
			PID: pid, PPID: 1, Image: image, ImagePath: path, UID: recoverAuditUser,
			Birth: "birth-synthetic", BirthTime: base.Add(time.Duration(pid) * time.Second),
			Cmdline: argv, CmdlineKnown: true,
		}
	}
	add(1, "init", "")
	add(b.SelfPID(), "recover-test", "")
	token := "--token=" + recoverAuditSecret
	add(recoverPIDTarget, "ws-mcp-dashboard", filepath.Join(target, "bin", "ws-mcp-dashboard"), "ws-mcp-dashboard", "daemon", token)
	add(recoverPIDOtherDaemon, "ws-mcp-dashboard", filepath.Join(other, "bin", "ws-mcp-dashboard"), "ws-mcp-dashboard", "daemon", token)
	add(recoverPIDOtherHolder, "ws-mcp", filepath.Join("synthetic", "ws-mcp"), "ws-mcp", "holder", "serve", "--kind=core", "--cache-dir="+other)
	add(recoverPIDUnmarked, "ws-mcp", filepath.Join("synthetic", "ws-mcp"), "ws-mcp", "serve", token)
	return b
}

func (b *recoverAuditBackend) List(context.Context) ([]wsproctree.ProcInfo, error) {
	out := make([]wsproctree.ProcInfo, 0, len(b.procs))
	for _, p := range b.procs {
		out = append(out, p)
	}
	return out, nil
}

func (b *recoverAuditBackend) Inspect(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
	p, ok := b.procs[pid]
	return p, ok, nil
}

func (b *recoverAuditBackend) CurrentUser(context.Context) (string, error) {
	return recoverAuditUser, nil
}

func (b *recoverAuditBackend) SelfPID() int { return 600 }

func (b *recoverAuditBackend) Terminate(_ context.Context, p wsproctree.ProcInfo, _ bool) error {
	b.killed = append(b.killed, p.PID)
	delete(b.procs, p.PID)
	return nil
}

func (b *recoverAuditBackend) requireKilled(t *testing.T, want ...int) {
	t.Helper()
	got := slices.Clone(b.killed)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("killed = %v, want %v", got, want)
	}
}

// recoverAuditFixture installs a synthetic backend and points the cache
// environment at a temp root. Neither state directory exists yet.
func recoverAuditFixture(t *testing.T) (dir string, backend *recoverAuditBackend) {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(root, "cache"))
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(root, dir); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("state dir %s is not inside the isolated root %s", dir, root)
	}
	backend = newRecoverAuditBackend(dir, filepath.Join(root, "other", "dashboard"))
	t.Cleanup(wsproctree.InstallCutoverBackend(backend))
	return dir, backend
}

// establishRecoverState gives dir the marker of a previously run daemon.
func establishRecoverState(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "holders-go"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// recoverAuditDeps fakes only admission and the launcher lock; every
// process seam and the established-state probe stay production.
func recoverAuditDeps(w io.Writer) daemonRecoverDeps {
	fake := daemonRecoverFakeDeps(&daemonRecoverRecorder{})
	return daemonRecoverDeps{
		candidateVersion: fake.candidateVersion,
		inspect:          fake.inspect,
		readFloorState:   fake.readFloorState,
		readEndpoint:     fake.readEndpoint,
		withLock:         fake.withLock,
		auditWriter:      w,
	}
}

func parseRecoverAudit(t *testing.T, text string) []wsproctree.CutoverAuditEvent {
	t.Helper()
	if strings.Contains(text, recoverAuditSecret) || strings.Contains(text, "--cache-dir") || strings.Contains(text, "--token") {
		t.Fatalf("audit output leaks argv or a token:\n%s", text)
	}
	var events []wsproctree.CutoverAuditEvent
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" {
			continue
		}
		var ev wsproctree.CutoverAuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		events = append(events, ev)
	}
	return events
}

func requireRecoverAudit(t *testing.T, events []wsproctree.CutoverAuditEvent, pid int, signalled bool) {
	t.Helper()
	for _, ev := range events {
		if ev.PID == pid && (ev.Signal != "none") == signalled {
			return
		}
	}
	t.Fatalf("no audit record for PID %d with signalled=%v in %+v", pid, signalled, events)
}

func readRecoverAuditLog(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, wsproctree.CutoverAuditLogFileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDaemonRecoverScopeRouting(t *testing.T) {
	for action, want := range map[string]wsproctree.CutoverScope{
		daemonRecoverActionCutover:       wsproctree.ScopeCacheIsolated,
		daemonRecoverActionFullQuit:      wsproctree.ScopeCacheIsolated,
		daemonRecoverActionUninstall:     wsproctree.ScopeGlobalSameUser,
		daemonRecoverActionLockedInstall: wsproctree.ScopeGlobalSameUser,
	} {
		t.Run(action, func(t *testing.T) {
			rec := daemonRecoverStalledRecorder()
			deps := daemonRecoverFakeDeps(rec)
			deps.auditWriter = io.Discard
			if action == daemonRecoverActionCutover {
				// The stalled path reaches all three process seams.
				deps.withLock = sequencedLock(rec, errDaemonRecoverLockBusy, errDaemonRecoverLockBusy, nil)
			}
			if res, code := runDaemonRecover(context.Background(), action, t.TempDir(), deps); code != 0 || !res.OK {
				t.Fatalf("%s = %+v code %d, want ok", action, res, code)
			}
			got := slices.Concat(rec.captureOpts, rec.terminateOpts, rec.forceOpts)
			wantCalls := 1
			if action == daemonRecoverActionCutover {
				wantCalls = 3
			}
			if len(got) != wantCalls || len(rec.forceOpts) != 1 {
				t.Fatalf("process seam calls = %d (force %d), want %d (force 1)", len(got), len(rec.forceOpts), wantCalls)
			}
			for _, opts := range got {
				if opts.Scope != want || opts.Action != action || opts.Audit == nil {
					t.Errorf("options = scope %v action %q audit %v, want scope %v action %q with audit", opts.Scope, opts.Action, opts.Audit != nil, want, action)
				}
			}
		})
	}
}

// Desktop discards this helper's stderr, so the durable file must hold
// the whole trail on its own.
func TestDaemonRecoverScopeEndToEndWithDurableAudit(t *testing.T) {
	all := []int{recoverPIDTarget, recoverPIDOtherDaemon, recoverPIDOtherHolder, recoverPIDUnmarked}
	for action, killed := range map[string][]int{
		daemonRecoverActionCutover:       {recoverPIDTarget},
		daemonRecoverActionFullQuit:      {recoverPIDTarget},
		daemonRecoverActionUninstall:     all,
		daemonRecoverActionLockedInstall: all,
	} {
		t.Run(action, func(t *testing.T) {
			dir, backend := recoverAuditFixture(t)
			establishRecoverState(t, dir)
			if res, code := runDaemonRecover(context.Background(), action, dir, recoverAuditDeps(io.Discard)); code != 0 || !res.OK {
				t.Fatalf("%s = %+v code %d, want ok", action, res, code)
			}
			backend.requireKilled(t, killed...)
			events := parseRecoverAudit(t, readRecoverAuditLog(t, dir))
			for _, pid := range all {
				requireRecoverAudit(t, events, pid, slices.Contains(killed, pid))
			}
			for _, ev := range events {
				if ev.Action != action || ev.Scope != daemonRecoverScope(action).String() || ev.Birth == "" || ev.CacheEvidence == "" {
					t.Errorf("incomplete audit record: %+v", ev)
				}
			}
			info, err := os.Stat(filepath.Join(dir, wsproctree.CutoverAuditLogFileName))
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Errorf("audit log mode = %v, want 0600", info.Mode().Perm())
			}
		})
	}
}

func TestDaemonRecoverMainStdoutIsOneJSONLine(t *testing.T) {
	dir, backend := recoverAuditFixture(t)
	establishRecoverState(t, dir)
	stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	realStderr := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = realStderr }()

	var stdout bytes.Buffer
	if code := daemonRecoverMain([]string{"--action=uninstall"}, &stdout); code != 0 {
		t.Fatalf("exit code = %d, stdout %q", code, stdout.String())
	}
	if len(backend.killed) != 4 {
		t.Fatalf("killed = %v, want all four synthetic processes", backend.killed)
	}
	out := stdout.String()
	var res daemonRecoverResult
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("stdout = %q, want exactly one line", out)
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || !res.OK {
		t.Fatalf("stdout = %q (err %v), want one ok result", out, err)
	}
	raw, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	if events := parseRecoverAudit(t, string(raw)); len(events) < 4 {
		t.Fatalf("stderr audit events = %+v, want one per killed process", events)
	}
	if string(raw) != readRecoverAuditLog(t, dir) {
		t.Fatal("stderr and the durable audit log differ")
	}
}

func TestDaemonRecoverUnwritableAuditLogIsNonFatal(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]func(path string) error{
		"directory": func(path string) error { return os.Mkdir(path, 0o700) },
		"symlink":   func(path string) error { return os.Symlink(outside, path) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, backend := recoverAuditFixture(t)
			establishRecoverState(t, dir)
			if err := block(filepath.Join(dir, wsproctree.CutoverAuditLogFileName)); err != nil {
				if name == "symlink" {
					t.Skipf("symlinks unavailable: %v", err)
				}
				t.Fatal(err)
			}
			var audit bytes.Buffer
			res, code := runDaemonRecover(context.Background(), daemonRecoverActionFullQuit, dir, recoverAuditDeps(&audit))
			if code != 0 || !res.OK {
				t.Fatalf("full-quit = %+v code %d, want ok despite the audit file", res, code)
			}
			backend.requireKilled(t, recoverPIDTarget)
			requireRecoverAudit(t, parseRecoverAudit(t, audit.String()), recoverPIDTarget, true)
			if raw, err := os.ReadFile(outside); err != nil || string(raw) != "untouched" {
				t.Fatalf("symlink target = %q, %v; want untouched", raw, err)
			}
		})
	}
}

// An audit file in a cache that never ran a daemon would make an older
// binary treat the next first start as a cutover.
func TestDaemonRecoverLeavesUnestablishedCacheUntouched(t *testing.T) {
	for _, action := range []string{daemonRecoverActionFullQuit, daemonRecoverActionUninstall, daemonRecoverActionLockedInstall} {
		t.Run(action+" absent", func(t *testing.T) {
			dir, _ := recoverAuditFixture(t)
			var audit bytes.Buffer
			if res, code := runDaemonRecover(context.Background(), action, dir, recoverAuditDeps(&audit)); code != 0 || !res.OK {
				t.Fatalf("%s = %+v code %d, want ok", action, res, code)
			}
			if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				t.Fatalf("state dir was created (err %v)", err)
			}
			requireRecoverAudit(t, parseRecoverAudit(t, audit.String()), recoverPIDTarget, true)
		})
	}
	for _, action := range []string{daemonRecoverActionCutover, daemonRecoverActionFullQuit, daemonRecoverActionUninstall, daemonRecoverActionLockedInstall} {
		t.Run(action+" pristine", func(t *testing.T) {
			dir, _ := recoverAuditFixture(t)
			if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			var audit bytes.Buffer
			if res, code := runDaemonRecover(context.Background(), action, dir, recoverAuditDeps(&audit)); code != 0 || !res.OK {
				t.Fatalf("%s = %+v code %d, want ok", action, res, code)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "bin" {
				t.Fatalf("pristine state dir = %v, %v; want only bin", entries, err)
			}
			requireRecoverAudit(t, parseRecoverAudit(t, audit.String()), recoverPIDTarget, true)
		})
	}
}
