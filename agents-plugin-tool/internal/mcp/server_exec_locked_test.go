package mcp

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/pythonresolve"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExecLockedSchemaLiteralParameters(t *testing.T) {
	t.Parallel()

	var tool map[string]any
	for _, candidate := range tools() {
		if candidate["name"] == "exec.locked" {
			tool = candidate
		}
	}
	if tool == nil {
		t.Fatal("exec.locked missing")
	}
	schema := tool["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	for _, field := range []string{"max_bytes", "timeout_sec"} {
		if props[field].(map[string]string)["type"] != "integer" {
			t.Fatalf("%s must be integer", field)
		}
	}
	want := []string{"sync_mode", "mode", "session_key", "cmd", "exe", "args", "cwd", "env", "stdin", "stdin_open", "async", "max_bytes", "profile", "eta", "reason", "sync_dirs", "sync_excludes", "fetch_paths", "fetch_dest", "timeout_sec", "exclusive", "priority", "job_breakaway", "race_group"}
	var got []string
	for name := range props {
		got = append(got, name)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parameters=%v want=%v", got, want)
	}
	reasonProp, ok := props["reason"].(map[string]string)
	if !ok || reasonProp["type"] != "string" || reasonProp["description"] != "Why this lock is needed; always pass." {
		t.Fatalf("reason schema=%#v", props["reason"])
	}
	if required := schemaStringList(schema["required"]); !reflect.DeepEqual(required, []string{"session_key"}) {
		t.Fatal(required)
	}
	if _, err := json.Marshal(tool); err != nil {
		t.Fatal(err)
	}
	meta, ok := ToolCatalogMetadata("exec.locked")
	if !ok || meta.Tier != ToolTierDirect {
		t.Fatal(meta)
	}
}

func TestExecLockedValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"sync mode no profile", map[string]any{"exe": "echo", "sync_mode": "ephemeral"}, "requires a remote profile"},
		{"sync mode null", map[string]any{"exe": "echo", "sync_mode": nil}, "must be incremental or ephemeral"},
		{"sync mode invalid", map[string]any{"exe": "echo", "sync_mode": "invalid"}, "must be incremental or ephemeral"},
		{"neither", map[string]any{}, "exactly one"},
		{"both", map[string]any{"cmd": "echo", "exe": "echo"}, "exactly one"},
		{"empty", map[string]any{"cmd": ""}, "must not be empty"},
		{"shell args", map[string]any{"cmd": "echo", "args": []any{}}, "args requires exe"},
		{"eta", map[string]any{"exe": "echo", "eta": "soon"}, "invalid eta"},
		{"eta hint", map[string]any{"exe": "echo", "eta": "5-15 minutes"}, "expected a Go duration"},
		{"empty eta", map[string]any{"exe": "echo", "eta": ""}, "invalid eta"},
		{"profile", map[string]any{"exe": "echo", "profile": "builder"}, "exec.locked: unknown remote profile"},
		{"sync", map[string]any{"exe": "echo", "sync_dirs": []any{"src"}}, "sync_dirs requires a remote profile"},
		{"fetch", map[string]any{"exe": "echo", "fetch_paths": []any{}}, "fetch_paths requires a remote profile"},
		{"exclusive non-bool", map[string]any{"exe": "echo", "exclusive": "true"}, "exclusive must be a boolean"},
		{"exclusive null", map[string]any{"exe": "echo", "exclusive": nil}, "exclusive must be a boolean"},
		{"priority non-string", map[string]any{"exe": "echo", "priority": 1}, "priority must be a string"},
		{"priority null", map[string]any{"exe": "echo", "priority": nil}, "priority must be a string"},
		{"priority empty", map[string]any{"exe": "echo", "priority": ""}, "invalid priority"},
		{"priority invalid", map[string]any{"exe": "echo", "priority": "high"}, "invalid priority"},
		{"priority upper", map[string]any{"exe": "echo", "priority": "USER"}, "invalid priority"},
		{"breakaway non-bool", map[string]any{"exe": "echo", "job_breakaway": "true"}, "job_breakaway must be a boolean"},
		{"breakaway null", map[string]any{"exe": "echo", "job_breakaway": nil}, "job_breakaway must be a boolean"},
		{"reason non-string", map[string]any{"exe": "echo", "reason": 42}, "reason must be a string"},
		{"reason bool", map[string]any{"exe": "echo", "reason": true}, "reason must be a string"},
		{"reason null", map[string]any{"exe": "echo", "reason": nil}, "reason must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lockedLaunchSpec(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want=%q", err, tc.want)
			}
		})
	}
	for _, profile := range []any{nil, ""} {
		spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "profile": profile})
		if err != nil || spec.Lane != "default" {
			t.Fatalf("local profile: %+v %v", spec, err)
		}
	}
	root := t.TempDir()
	s := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900012, root, nil))
	text, bad := callExecTool(t, s, key, "exec.locked", map[string]any{"exe": "echo"})
	if !bad || !strings.Contains(text, errNoHostedExec.Error()) {
		t.Fatalf("unhosted: %v %s", bad, text)
	}
}

func newLockedMCPFixture(t *testing.T, binary string) *hostedExecFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	python, _, err := pythonresolve.ResolveWithDeadline(runtime.GOOS, os.Getenv, nil, wstestutil.WaitDeadline(t))
	if err != nil {
		t.Fatal(err)
	}
	useLeadProfile(t)
	t.Setenv(wsagent.EnvPermissionLevel, "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	mustWrite(t, root, "README.md", "locked fixture\n")
	initGit(t, root)
	isolateFSProviderEnv(t)
	state := t.TempDir()
	manager := wsholdertest.New(wsholder.Options{Dir: filepath.Join(state, "holders"), Python: python})
	store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	lockRoot := t.TempDir()
	projection, err := wslockview.New(lockRoot)
	if err != nil {
		t.Fatal(err)
	}
	sessions := &execTestSessions{seen: map[string]bool{}}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: manager, Store: store, Sessions: sessions, ExitDir: filepath.Join(state, "exits"), Window: 10 * time.Second, LockBinary: binary, LockRoot: lockRoot, LockProfileFile: filepath.Join(state, "missing-profile.json"), Locks: projection})
	if err != nil {
		t.Fatal(err)
	}
	manager.AddSink(hosted)
	hosted.Start()
	t.Cleanup(func() {
		for _, h := range manager.List().Holders {
			_ = manager.Stop(h.ID)
		}
		_ = hosted.Close()
		manager.Close()
	})
	s := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900010, root, nil))
	s.exec, s.conversation = func() *execjob.Hosted { return hosted }, "lead"
	return &hostedExecFixture{t: t, s: s, root: root, key: key, hosted: hosted, manager: manager, sessions: sessions}
}

var (
	sharedExecLockedBinOnce sync.Once
	sharedExecLockedBinDir  string
	sharedExecLockedBinPath string
	sharedExecLockedBinErr  error
)

func cleanupSharedExecLockedBin() {
	if sharedExecLockedBinDir != "" {
		removeTestTreeAll(sharedExecLockedBinDir)
	}
}

func sharedExecLockedTestBin(t *testing.T) string {
	t.Helper()
	sharedExecLockedBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "ws-mcp-exec-locked-bin-")
		if err != nil {
			sharedExecLockedBinErr = fmt.Errorf("create shared exec.locked test bin dir: %w", err)
			return
		}
		sharedExecLockedBinDir = dir
		bin := filepath.Join(dir, "ws-mcp")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		build := exec.Command("go", "build", "-o", bin, "../../cmd/ws-mcp")
		if out, err := build.CombinedOutput(); err != nil {
			sharedExecLockedBinErr = fmt.Errorf("build: %v\n%s", err, out)
			return
		}
		sharedExecLockedBinPath = bin
	})
	if sharedExecLockedBinErr != nil {
		t.Fatal(sharedExecLockedBinErr)
	}
	return sharedExecLockedBinPath
}

func TestExecLockedReadOnlyPayloadPolicy(t *testing.T) {
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	binary := sharedExecLockedTestBin(t)
	// Build before overriding HOME so the shared Go caches remain available.
	sentinelHome := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CACHE_HOME", "LOCALAPPDATA"} {
		t.Setenv(key, sentinelHome)
	}
	t.Setenv("WS_CACHE_HOME", "")
	sentinelDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(sentinelHome, ".cache", wsstate.DefaultCacheDirName, "dashboard")
	if sentinelDir != wantDir {
		t.Fatalf("sentinel discovery = %q, want %q", sentinelDir, wantDir)
	}
	var wakes atomic.Int64
	sentinel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			wakes.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(sentinel.Close)
	ep := wsdashboard.Endpoint{Port: sentinel.Listener.Addr().(*net.TCPAddr).Port, Token: "sentinel"}
	raw, err := json.Marshal(ep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sentinelDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sentinelDir, "endpoint.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := wsdashboard.ReadEndpoint(sentinelDir); err != nil || got != ep {
		t.Fatalf("sentinel endpoint = %+v, %v", got, err)
	}
	for _, harness := range []string{"codex", "claude"} {
		t.Run(harness, func(t *testing.T) {
			fx := newLockedMCPFixture(t, binary)
			for _, name := range []string{"HOME", "USERPROFILE", "XDG_CACHE_HOME", "LOCALAPPDATA", "WS_CACHE_HOME"} {
				if value := os.Getenv(name); value == "" || value == sentinelHome {
					t.Fatalf("fixture did not isolate %s: %q", name, value)
				}
			}
			env := execjob.OverlayEnv(os.Environ(), map[string]string{wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), "WS_LOCK_HOLD_CONTEXT": "broken"})
			worker := NewServerWithOptions(ServerOptions{Root: fx.root, Version: "test", Env: env, Harness: harness, Conversation: "worker", ExecCutover: harness, Exec: func() *execjob.Hosted { return fx.hosted }})
			key, _ := parseLoginResponse(t, callLogin(t, worker, 900011, fx.root, nil))
			call := func(name string, args map[string]any) (string, bool) { return callExecTool(t, worker, key, name, args) }
			for _, tc := range []struct {
				tool string
				args map[string]any
			}{
				{"exec.run", map[string]any{"exe": "git", "args": []string{"status", "--short"}}},
				{"exec.shell", map[string]any{"cmd": "git status --short"}},
			} {
				tc.args["timeout_sec"] = 604800
				out, bad := call("exec.locked", tc.args)
				if bad || !strings.Contains(out, "lock_state: done") || strings.Contains(out, "lane:") || !strings.Contains(out, "status: exited 0") {
					t.Fatalf("allowed payload = %v %s", bad, out)
				}
				id := lineValue(t, execIDLine, out)
				for name, args := range map[string]map[string]any{
					"exec.tail": {"exec_id": id}, "exec.list": {},
				} {
					text, bad := call(name, args)
					if bad || !strings.Contains(text, "timeout_sec: 604800\n") || !strings.Contains(text, "lock_outcome: pass\n") {
						t.Fatalf("%s metadata = %v %s", name, bad, text)
					}
				}
				if !strings.Contains(out, "timeout_sec: 604800\n") || !strings.Contains(out, "lock_outcome: pass\n") {
					t.Fatalf("launch metadata = %s", out)
				}
			}
			for _, tc := range []struct {
				tool string
				args map[string]any
			}{
				{"exec.run", map[string]any{"exe": "touch", "args": []string{"pwned"}}},
				{"exec.shell", map[string]any{"cmd": "echo x > pwned"}},
			} {
				plain, bad := call(tc.tool, tc.args)
				if !bad {
					t.Fatalf("reference unexpectedly accepted %s", plain)
				}
				locked, bad := call("exec.locked", tc.args)
				if !bad || strings.TrimPrefix(plain, tc.tool+": ") != strings.TrimPrefix(locked, "exec.locked: ") {
					t.Fatalf("policy mismatch:\n%s\n%s", plain, locked)
				}
			}
			if _, err := os.Stat(filepath.Join(fx.root, "pwned")); !os.IsNotExist(err) {
				t.Fatalf("refused payload ran: %v", err)
			}
		})
	}
	// Both synchronous allowed payloads returned exited: the controller has
	// joined its wake sender before exit. Close joins any HTTP handlers too.
	sentinel.Close()
	if got := wakes.Load(); got != 0 {
		t.Fatalf("isolated read-only payloads sent %d wakes to sentinel HOME daemon", got)
	}
}

func TestExecLockedFormattingPreservesUnlockedBytes(t *testing.T) {
	t.Parallel()

	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "exec_one-two-three", State: execjob.HostedRunning, Argv: []string{"echo", "payload"}, Cwd: "/work"}}
	want := "exec_id: exec_one-two-three\nstatus: running\ncommand: echo payload\ncwd: /work\noutput_bytes: 0 (stdout 0, stderr 0)\nno output yet.\n"
	if got := formatHostedView(v, execjob.Slice{}, ""); got != want {
		t.Fatalf("unlocked changed:\n%q", got)
	}
	if got := formatHostedList([]execjob.HostedView{v}, 0, nil); got != "exec_one-two-three  running  0 bytes  echo payload\n" {
		t.Fatalf("unlocked list=%q", got)
	}
	v.LockDomain, v.LockLane, v.LockProfile, v.LockETA, v.LockNotice = "domain", "build", "remote", "15m", "clamped"
	v.LockState, v.QueuePosition = "queued", 1
	lines := "lock_state: queued\nqueue_position: 1\nprofile: remote\neta: 15m\nlock_notice: clamped\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0, nil)} {
		if !strings.Contains(out, lines) {
			t.Fatalf("missing lock metadata: %s", out)
		}
	}
}

func TestExecLockedTimeoutValidationBeforeCreation(t *testing.T) {
	fx := newHostedExecFixture(t, 10*time.Second)
	for _, value := range []any{-1, 604801, 1.5, "1", nil, true} {
		text, bad := fx.call("exec.locked", map[string]any{"exe": "echo", "timeout_sec": value})
		if !bad || !strings.Contains(text, "invalid arguments; the tool did not run") || !strings.Contains(text, "timeout_sec") || !strings.Contains(text, "inputSchema") {
			t.Fatalf("timeout %v = %v %s", value, bad, text)
		}
		if views, more := fx.hosted.List("lead"); len(views) != 0 || more != 0 {
			t.Fatalf("invalid timeout created jobs: %+v %d", views, more)
		}
		if holders := fx.manager.List().Holders; len(holders) != 0 {
			t.Fatalf("invalid timeout created holders: %+v", holders)
		}
	}
}

func TestExecLockedTimeoutSpec(t *testing.T) {
	t.Parallel()

	for _, value := range []any{-1, 604801, 1.5, "1", nil, true} {
		if _, err := lockedLaunchSpec(map[string]any{"exe": "echo", "timeout_sec": value}); err == nil {
			t.Fatalf("accepted invalid timeout %v", value)
		}
	}
	for _, value := range []int{0, 1, 604800} {
		spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "timeout_sec": float64(value)})
		if err != nil || spec.TimeoutSec != value {
			t.Fatalf("timeout %d: spec=%+v error=%v", value, spec, err)
		}
	}
	spec, err := lockedLaunchSpec(map[string]any{"exe": "echo"})
	if err != nil || spec.TimeoutSec != 0 {
		t.Fatalf("omitted timeout: spec=%+v error=%v", spec, err)
	}
}

func TestExecLockedEndedOutcomeFormatting(t *testing.T) {
	t.Parallel()

	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "exec_test", State: execjob.HostedExited, EndedAt: 1}, LockState: "done",
		FetchStatus: &wslock.FetchStatus{State: wslock.FetchPartial, Fetched: []string{"out/log"}, Missing: []string{"out/bin"}}}
	v.LockDomain, v.LockLane, v.LockTimeoutSec, v.LockOutcome = "domain", "build", 7, wslock.OutcomeTimeout
	want := "timeout_sec: 7\nlock_outcome: timeout\nfetch_status: {\"state\":\"partial\",\"fetched\":[\"out/log\"],\"missing\":[\"out/bin\"]}\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0, nil)} {
		if !strings.Contains(out, want) {
			t.Fatalf("ended metadata missing: %s", out)
		}
	}
	v.EndedAt, v.State, v.LockTimeoutSec = 0, execjob.HostedRunning, 0
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0, nil)} {
		for _, field := range []string{"timeout_sec:", "lock_outcome:", "fetch_status:"} {
			if strings.Contains(out, field) {
				t.Fatalf("running or disabled field %s: %s", field, out)
			}
		}
	}
}

func TestWave2aExecLockedValidationAndFormatting(t *testing.T) {
	spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "exclusive": true, "priority": "user", "job_breakaway": true})
	if err != nil || !spec.Exclusive || spec.Priority != wslock.PriorityUser || !spec.JobBreakaway {
		t.Fatalf("wave2a spec=%+v err=%v", spec, err)
	}
	def, err := lockedLaunchSpec(map[string]any{"exe": "echo"})
	if err != nil || def.Exclusive || def.Priority != wslock.PriorityNormal || def.JobBreakaway {
		t.Fatalf("default spec=%+v err=%v", def, err)
	}

	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{
		ID: "exec_wave2a", State: execjob.HostedRunning, Argv: []string{"echo", "ok"}, Cwd: "/work",
		LockDomain: "domain", LockLane: "build", LockPriority: wslock.PriorityNormal,
	}, LockState: "running"}
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0, nil)} {
		for _, field := range []string{"priority:", "exclusive:", "job_breakaway:"} {
			if strings.Contains(out, field) {
				t.Fatalf("default wave2a field %s emitted: %s", field, out)
			}
		}
	}
	v.LockPriority, v.LockExclusive, v.LockJobBreakaway = wslock.PriorityUser, true, true
	want := "priority: user\nexclusive: true\njob_breakaway: true\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0, nil)} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing wave2a formatting: %s", out)
		}
	}

	fx := newHostedExecFixture(t, 10*time.Second)
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"exclusive_string", map[string]any{"exe": "echo", "exclusive": "yes"}, "exclusive"},
		{"priority_enum", map[string]any{"exe": "echo", "priority": "urgent"}, "priority"},
		{"priority_int", map[string]any{"exe": "echo", "priority": 2}, "priority"},
		{"breakaway_int", map[string]any{"exe": "echo", "job_breakaway": 1}, "job_breakaway"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, bad := fx.call("exec.locked", tc.args)
			if !bad || !strings.Contains(text, "invalid arguments; the tool did not run") || !strings.Contains(text, tc.want) {
				t.Fatalf("got bad=%v text=%s", bad, text)
			}
			if views, more := fx.hosted.List("lead"); len(views) != 0 || more != 0 {
				t.Fatalf("invalid wave2a arg created jobs: %+v %d", views, more)
			}
			if holders := fx.manager.List().Holders; len(holders) != 0 {
				t.Fatalf("invalid wave2a arg created holders: %+v", holders)
			}
		})
	}
}

func TestExecLockedLegacyLaneTolerance(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping ws-mcp binary build in -short mode")
	}
	binary := sharedExecLockedTestBin(t)
	fx := newLockedMCPFixture(t, binary)
	for _, lane := range []any{"parallel", "lite", "../lane", nil, 17} {
		args := map[string]any{"cmd": "echo legacy", "lane": lane}
		spec, err := lockedLaunchSpec(args)
		if err != nil || spec.Lane != "default" {
			t.Fatalf("lane %v: %+v %v", lane, spec, err)
		}
		out, bad := fx.call("exec.locked", args)
		if bad || strings.Contains(out, "lane:") || !strings.Contains(out, "status: exited 0") {
			t.Fatalf("direct lane %v: %v %s", lane, bad, out)
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		resp := runDo(t, fx.s, fx.key, "return ws.exec.locked("+string(raw)+");")
		out = doResponseText(resp)
		if responseIsError(resp) || strings.Contains(out, "lane:") || !strings.Contains(out, "status: exited 0") {
			t.Fatalf("do lane %v: %s", lane, out)
		}
	}
}

func TestExecLockedFetchErrorFormatting(t *testing.T) {
	t.Parallel()

	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{EndedAt: 1, LockDomain: "domain", LockNotice: "stored notice", LockOutcome: wslock.OutcomeFail}, FetchStatus: &wslock.FetchStatus{State: wslock.FetchFailed, Error: "transport broke"}}
	for _, failure := range []string{"transport broke", ""} {
		v.FetchStatus.Error = failure
		for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0, nil)} {
			if !strings.Contains(out, "lock_notice: stored notice\n") || strings.Contains(out, "fetch_error:") != (failure != "") {
				t.Fatalf("metadata: %s", out)
			}
			if failure != "" && !strings.Contains(out, "fetch_error: transport broke\nlock_notice: stored notice\n") {
				t.Fatalf("line order: %s", out)
			}
		}
	}
}

func TestExecLockedNormalizeReason(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"whitespace collapse", "  run\tunit\n\r tests  ", "run unit tests"},
		{"control chars", "build\x00\x07\x1fapp", "build app"},
		{"unicode Cf", "\ufeffzero\u200bwidth\u2060join", "zero width join"},
		{"blank and Cf only", " \t\n\u200b\ufeff\x00 ", ""},
		{"invalid utf8", "bad\xff\xfeutf8", "badutf8"},
		{"512 byte multibyte boundary", strings.Repeat("a", 510) + "한글", strings.Repeat("a", 510)},
		{"512 byte trailing space after rune trim", strings.Repeat("a", 509) + " 한", strings.Repeat("a", 509)},
		{"all multibyte truncation", strings.Repeat("한", 200), strings.Repeat("한", 170)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeLockedReason(tc.in)
			if got != tc.want {
				t.Fatalf("normalizeLockedReason(%q) = %q (len %d), want %q (len %d)", tc.in, got, len(got), tc.want, len(tc.want))
			}
			if len(got) > 512 || !utf8.ValidString(got) {
				t.Fatalf("invalid normalized result: len=%d valid=%v", len(got), utf8.ValidString(got))
			}
		})
	}
}

func TestExecLockedReasonPrecheckAndFormatting(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantErr bool
	}{
		{"with reason", map[string]any{"session_key": "owner", "cmd": "echo ok", "reason": "Run race suite"}, false},
		{"without reason", map[string]any{"session_key": "owner", "cmd": "echo ok"}, false},
		{"non-string reason", map[string]any{"session_key": "owner", "cmd": "echo ok", "reason": 123}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.wantErr {
				if refusal, ok := s.precheckToolArguments("exec.locked", map[string]any{
					"session_key": tc.args["session_key"],
					"cmd":         tc.args["cmd"],
				}); !ok {
					t.Fatalf("precheck rejected base args: %s", refusal)
				}
				directArgs := map[string]any{}
				for k, v := range tc.args {
					directArgs[k] = v
				}
				if refusal, ok := s.precheckToolArguments("exec.locked", directArgs); !ok {
					t.Fatalf("precheckToolArguments rejected valid args: %s", refusal)
				}
				if refusal := strictDoArguments("exec.locked", tc.args, true); refusal != "" {
					t.Fatalf("strictDoArguments rejected valid args: %s", refusal)
				}
				return
			}
			if refusal := strictDoArguments("exec.locked", tc.args, true); !strings.Contains(refusal, "reason") {
				t.Fatalf("strictDoArguments accepted invalid reason: %q", refusal)
			}
		})
	}

	// Launch-only empty-reason hint preserves lock_outcome/lock_notice and never
	// leaks into non-launch views (exec.tail, exec.stop, exec.list) or unlocked jobs.
	lockedEmpty := execjob.HostedView{
		HostedJobRow: execjob.HostedJobRow{
			ID: "exec_locked_empty", State: execjob.HostedExited, EndedAt: 1,
			Argv: []string{"echo", "ok"}, Cwd: "/work",
			LockDomain: "domain", LockLane: "default", LockOutcome: wslock.OutcomePass, LockNotice: "profile notice",
		},
		LockState: "done",
	}
	launchOut := formatHostedLaunchView(lockedEmpty, execjob.Slice{}, "")
	wantOrder := "lock_outcome: pass\nlock_notice: profile notice\n" + lockedEmptyReasonHint
	if !strings.Contains(launchOut, wantOrder) {
		t.Fatalf("launch reply missing hint after lock metadata:\n%s", launchOut)
	}
	for label, nonLaunch := range map[string]string{
		"formatHostedView":           formatHostedView(lockedEmpty, execjob.Slice{}, ""),
		"formatHostedViewWithStatus": formatHostedViewWithStatus(lockedEmpty, execjob.Slice{}, stopPendingHeader, "stopping"),
		"formatHostedSearch":         formatHostedSearch(lockedEmpty, execjob.SearchResult{}, "ok", 0),
		"formatHostedList":           formatHostedList([]execjob.HostedView{lockedEmpty}, 0, nil),
	} {
		if strings.Contains(nonLaunch, "hint: pass reason") {
			t.Fatalf("%s leaked empty-reason hint:\n%s", label, nonLaunch)
		}
	}

	lockedWithReason := lockedEmpty
	lockedWithReason.CallReason = "Run unit tests"
	if got := formatHostedLaunchView(lockedWithReason, execjob.Slice{}, ""); strings.Contains(got, "hint: pass reason") {
		t.Fatalf("populated reason emitted hint:\n%s", got)
	}

	unlockedEmpty := execjob.HostedView{
		HostedJobRow: execjob.HostedJobRow{ID: "exec_unlocked", State: execjob.HostedExited, EndedAt: 1, Argv: []string{"echo", "ok"}, Cwd: "/work"},
	}
	if got := formatHostedLaunchView(unlockedEmpty, execjob.Slice{}, ""); strings.Contains(got, "hint: pass reason") {
		t.Fatalf("unlocked launch emitted hint:\n%s", got)
	}
}

func TestExecLockedReasonEndToEndPrecedenceAndLaunchOnlyHint(t *testing.T) {
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	binary := sharedExecLockedTestBin(t)
	fx := newLockedMCPFixture(t, binary)

	findJob := func(execID string) execjob.HostedView {
		t.Helper()
		views, _ := fx.hosted.List("lead")
		for _, v := range views {
			if v.ID == execID {
				return v
			}
		}
		t.Fatalf("job %s not found in hosted list", execID)
		return execjob.HostedView{}
	}

	// 1. Empty reason + empty toolSummary: hint on launch only, never on tail/stop/list.
	out, bad := fx.call("exec.locked", map[string]any{"cmd": "echo empty-reason"})
	if bad || !strings.Contains(out, "lock_outcome: pass\n") || !strings.Contains(out, lockedEmptyReasonHint) {
		t.Fatalf("empty-reason launch = %v\n%s", bad, out)
	}
	emptyID := lineValue(t, execIDLine, out)
	if got := findJob(emptyID).CallReason; got != "" {
		t.Fatalf("empty-reason job CallReason = %q, want empty", got)
	}
	for name, args := range map[string]map[string]any{
		"exec.tail":        {"exec_id": emptyID},
		"exec.tail search": {"exec_id": emptyID, "pattern": "empty-reason"},
		"exec.stop":        {"exec_id": emptyID},
		"exec.list":        {},
	} {
		toolName := name
		if toolName == "exec.tail search" {
			toolName = "exec.tail"
		}
		reply, isErr := fx.call(toolName, args)
		if isErr {
			t.Fatalf("%s failed: %s", name, reply)
		}
		if strings.Contains(reply, "hint: pass reason") {
			t.Fatalf("%s leaked empty-reason hint:\n%s", name, reply)
		}
	}

	// Verify exec.stop on an active empty-reason locked job also omits the hint.
	asyncOut, asyncBad := fx.call("exec.locked", map[string]any{"cmd": "read _", "async": true, "stdin_open": true})
	if asyncBad || !strings.Contains(asyncOut, lockedEmptyReasonHint) {
		t.Fatalf("async empty-reason launch = %v\n%s", asyncBad, asyncOut)
	}
	asyncID := lineValue(t, execIDLine, asyncOut)
	stopOut, stopBad := fx.call("exec.stop", map[string]any{"exec_id": asyncID})
	if stopBad || strings.Contains(stopOut, "hint: pass reason") {
		t.Fatalf("exec.stop on running empty-reason job = %v\n%s", stopBad, stopOut)
	}

	// 2. Explicit reason beats toolSummary and suppresses the hint.
	out, bad = fx.call("exec.locked", map[string]any{
		"cmd":         "echo explicit",
		"reason":      "  explicit\treason\u200bwin  ",
		"toolSummary": "fallback summary",
	})
	if bad || strings.Contains(out, "hint: pass reason") {
		t.Fatalf("explicit reason launch = %v\n%s", bad, out)
	}
	if got := findJob(lineValue(t, execIDLine, out)).CallReason; got != "explicit reason win" {
		t.Fatalf("explicit reason CallReason = %q, want %q", got, "explicit reason win")
	}

	// 3. Blank/control-only reason falls back to normalized toolSummary.
	out, bad = fx.call("exec.locked", map[string]any{
		"cmd":         "echo blank-fallback",
		"reason":      " \t\n\u200b ",
		"toolSummary": "  summary\x00fallback\u200btext  ",
	})
	if bad || strings.Contains(out, "hint: pass reason") {
		t.Fatalf("blank-reason fallback launch = %v\n%s", bad, out)
	}
	if got := findJob(lineValue(t, execIDLine, out)).CallReason; got != "summary fallback text" {
		t.Fatalf("blank-reason fallback CallReason = %q, want %q", got, "summary fallback text")
	}

	// 4. Omitted reason falls back to normalized toolSummary.
	out, bad = fx.call("exec.locked", map[string]any{
		"cmd":         "echo omitted-fallback",
		"toolSummary": "  omitted\tfallback  ",
	})
	if bad || strings.Contains(out, "hint: pass reason") {
		t.Fatalf("omitted-reason fallback launch = %v\n%s", bad, out)
	}
	if got := findJob(lineValue(t, execIDLine, out)).CallReason; got != "omitted fallback" {
		t.Fatalf("omitted-reason fallback CallReason = %q, want %q", got, "omitted fallback")
	}

	// 5. ws/do accepts explicit reason and omits hint; omitting reason still succeeds with hint.
	doWithReason := runDo(t, fx.s, fx.key, `return ws.exec.locked({cmd: "echo via-do", reason: "Run via ws/do"});`)
	var doText string
	if err := json.Unmarshal([]byte(doResponseText(doWithReason)), &doText); err != nil {
		t.Fatalf("decode ws/do with reason output: %v (%s)", err, doResponseText(doWithReason))
	}
	if responseIsError(doWithReason) || strings.Contains(doText, "hint: pass reason") || !strings.Contains(doText, "status: exited 0") {
		t.Fatalf("ws/do with reason = %s", doText)
	}
	if got := findJob(lineValue(t, execIDLine, doText)).CallReason; got != "Run via ws/do" {
		t.Fatalf("ws/do CallReason = %q, want %q", got, "Run via ws/do")
	}

	doNoReason := runDo(t, fx.s, fx.key, `return ws.exec.locked({cmd: "echo via-do-empty"});`)
	var doEmptyText string
	if err := json.Unmarshal([]byte(doResponseText(doNoReason)), &doEmptyText); err != nil {
		t.Fatalf("decode ws/do without reason output: %v (%s)", err, doResponseText(doNoReason))
	}
	if responseIsError(doNoReason) || !strings.Contains(doEmptyText, lockedEmptyReasonHint) || !strings.Contains(doEmptyText, "status: exited 0") {
		t.Fatalf("ws/do without reason = %s", doEmptyText)
	}

	// 6. Unlocked exec.shell with empty summary never emits the locked hint.
	shellOut, shellBad := fx.call("exec.shell", map[string]any{"cmd": "echo unlocked"})
	if shellBad || strings.Contains(shellOut, "hint: pass reason") {
		t.Fatalf("unlocked exec.shell = %v\n%s", shellBad, shellOut)
	}
}

func TestExecLockedPIDOutputSplitAndHints(t *testing.T) {
	for _, tc := range []struct {
		name, domain, state string
		holder, payload     int
		want                string
	}{
		{"admitted", "domain", "running", 111, 222, "holder_pid: 111\npayload_pid: 222\n"},
		{"queued", "domain", "queued", 111, 0, "holder_pid: 111\n"},
		{"both_zero", "domain", "queued", 0, 0, ""},
		{"holder_zero", "domain", "running", 0, 222, "payload_pid: 222\n"},
		{"shell", "", "", 333, 444, "pid: 333\n"},
		{"run", "", "", 333, 0, "pid: 333\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{
				ID: "exec_pid", State: execjob.HostedRunning, Argv: []string{"echo", "ok"},
				Cwd: "/work", PID: tc.holder, PayloadPID: tc.payload, LockDomain: tc.domain, LockNotice: "notice",
			}, LockState: tc.state}
			for _, reason := range []string{"", "test lock"} {
				v.CallReason = reason
				for label, out := range map[string]string{
					"launch": formatHostedLaunchView(v, execjob.Slice{Below: true}, ""),
					"tail":   formatHostedView(v, execjob.Slice{Below: true}, ""),
					"search": formatHostedSearch(v, execjob.SearchResult{}, "ok", 0),
					"stop":   formatHostedViewWithStatus(v, execjob.Slice{Below: true}, stopPendingHeader, "stopping"),
					"list":   formatHostedList([]execjob.HostedView{v}, 0, nil),
				} {
					want := tc.want
					if label == "list" && tc.domain == "" {
						want = ""
					}
					var pids strings.Builder
					for _, line := range strings.Split(out, "\n") {
						if strings.HasPrefix(line, "pid:") || strings.HasPrefix(line, "holder_pid:") || strings.HasPrefix(line, "payload_pid:") {
							pids.WriteString(line + "\n")
						}
					}
					if pids.String() != want {
						t.Fatalf("%s PID lines = %q, want %q\n%s", label, pids.String(), want, out)
					}
					lockMeta := "lock_state: " + tc.state + "\n"
					if tc.state == "queued" {
						lockMeta += "queue_position: 0\n"
					}
					if tc.domain != "" && !strings.Contains(out, lockMeta+"lock_notice: notice\n") {
						t.Fatalf("%s lock metadata:\n%s", label, out)
					}
					wantReason := label == "launch" && tc.domain != "" && reason == ""
					if strings.Contains(out, lockedEmptyReasonHint) != wantReason {
						t.Fatalf("%s reason hint:\n%s", label, out)
					}
					if wantReason && !strings.Contains(out, "lock_notice: notice\n"+lockedEmptyReasonHint) {
						t.Fatalf("launch hint ordering:\n%s", out)
					}
					if label == "launch" || label == "tail" || label == "stop" {
						if !strings.Contains(out, "Read retained output (head: exec.tail {exec_id: \"exec_pid\", from_byte: 0, bytes: 65536}).\n") {
							t.Fatalf("%s retained output hint:\n%s", label, out)
						}
					}
				}
			}
		})
	}
}

func TestExecLockedPayloadPIDLocalLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	fx := newLockedMCPFixture(t, sharedExecLockedTestBin(t))
	launch, bad := fx.call("exec.locked", map[string]any{"cmd": "echo payload-split-ready; read _", "async": true, "stdin_open": true})
	if bad {
		t.Fatal(launch)
	}
	id := lineValue(t, execIDLine, launch)
	t.Cleanup(func() { fx.call("exec.stop", map[string]any{"exec_id": id}) })
	plainPID := regexp.MustCompile("(?m)^pid:")
	if strings.Contains(launch, "payload_pid:") || plainPID.MatchString(launch) {
		t.Fatalf("native launch PID fields:\n%s", launch)
	}
	var live execjob.HostedView
	wstestutil.Wait(t, "locked payload output proves admission", func() (bool, string) {
		out, bad := fx.call("exec.tail", map[string]any{"exec_id": id})
		if bad || !strings.Contains(out, "\npayload-split-ready\n") {
			return false, out
		}
		views, _ := fx.hosted.List("lead")
		for _, v := range views {
			if v.ID == id {
				live = v
				return !v.Terminal() && v.PID > 0 && v.HolderID != "", out
			}
		}
		return false, out
	})
	// The native fixture lacks PayloadPIDNotifier; inject only while its read is live.
	fx.hosted.HolderEvent(live.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: 42424})
	for _, tool := range []string{"exec.tail", "exec.list", "exec.stop"} {
		args := map[string]any{}
		if tool != "exec.list" {
			args["exec_id"] = id
		}
		out, bad := fx.call(tool, args)
		if bad || !strings.Contains(out, fmt.Sprintf("holder_pid: %d\npayload_pid: 42424\n", live.PID)) || plainPID.MatchString(out) {
			t.Fatalf("%s PID fields (error=%v):\n%s", tool, bad, out)
		}
	}
}

func TestExclusiveWaitLaunchFormatting(t *testing.T) {
	t.Parallel()
	v := execjob.HostedView{
		HostedJobRow: execjob.HostedJobRow{ID: "exec_wait", State: execjob.HostedRunning, LockDomain: "domain", LockExclusive: true, LockPriority: wslock.PriorityNormal},
		Outcome:      execjob.OutcomeAsync, LockState: "queued",
	}
	out := formatHostedLaunchView(v, execjob.Slice{}, launchHeader(v))
	if !strings.Contains(out, "exclusive_wait: non-exclusive active=unknown, non-exclusive queued=unknown, exclusive ahead=unknown.") || !strings.Contains(out, lockedEmptyReasonHint) {
		t.Fatalf("early launch without observations or reason:\n%s", out)
	}
	active, queued := 0, 3
	v.LockQueue = execjob.LockQueueCounts{NonExclusiveActive: &active, NonExclusiveQueued: &queued}
	v.CallReason = "test workload"
	out = formatHostedLaunchView(v, execjob.Slice{}, launchHeader(v))
	if !strings.Contains(out, "exclusive_wait: non-exclusive active=0, non-exclusive queued=3, exclusive ahead=unknown.") || strings.Contains(out, lockedEmptyReasonHint) {
		t.Fatalf("missing relative order:\n%s", out)
	}
	for label, text := range map[string]string{
		"list":   formatHostedList([]execjob.HostedView{v}, 0, nil),
		"tail":   formatHostedView(v, execjob.Slice{}, ""),
		"search": formatHostedSearch(v, execjob.SearchResult{}, "ok", 0),
		"stop":   formatHostedViewWithStatus(v, execjob.Slice{}, stopPendingHeader, "stopping"),
	} {
		if !strings.Contains(text, "lock_state: queued") || strings.Contains(text, "exclusive_wait:") || strings.Contains(text, "ws/exec.stop") {
			t.Errorf("%s reply:\n%s", label, text)
		}
	}
	for name, change := range map[string]func(*execjob.HostedView){
		"ordinary":                  func(v *execjob.HostedView) { v.LockExclusive = false },
		"user":                      func(v *execjob.HostedView) { v.LockPriority = wslock.PriorityUser },
		"unlocked":                  func(v *execjob.HostedView) { v.LockDomain = "" },
		"payload":                   func(v *execjob.HostedView) { v.PayloadPID = 42 },
		"syncing":                   func(v *execjob.HostedView) { v.LockState = "syncing" },
		"running":                   func(v *execjob.HostedView) { v.LockState = "running" },
		"fetching":                  func(v *execjob.HostedView) { v.LockState = "fetching" },
		"done":                      func(v *execjob.HostedView) { v.LockState = "done" },
		"stopped":                   func(v *execjob.HostedView) { v.LockState = "stopped" },
		"terminal with stale queue": func(v *execjob.HostedView) { v.State = execjob.HostedExited; v.EndedAt = 1 },
	} {
		other := v
		change(&other)
		if text := formatHostedLaunchView(other, execjob.Slice{}, launchHeader(other)); strings.Contains(text, "exclusive_wait:") || strings.Contains(text, "ws/exec.stop") {
			t.Errorf("%s received wait advice:\n%s", name, text)
		}
	}
}

func TestExecLockHostsFormatting(t *testing.T) {
	hosts := []execjob.LockHost{
		{Profile: "local", Fresh: true, Running: 1, Waiting: 2},
		{Profile: "alpha", Fresh: true},
		{Profile: "beta", Age: 42 * time.Second},
		{Profile: "gamma"},
	}
	const line = "lock_hosts: local 1 running / 2 waiting, alpha 0 running / 0 waiting, beta unknown (age=42s), gamma unknown\n"
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{LockDomain: "job", State: execjob.HostedRunning}, LockState: "queued", QueuePosition: 2}
	lock := func(launch bool) string {
		var b strings.Builder
		formatHostedLock(&b, v, launch)
		return b.String()
	}
	const base = "lock_state: queued\nqueue_position: 2\n"
	if got := lock(true); got != base {
		t.Fatalf("local-only launch %q", got)
	}
	if got := formatHostedList(nil, 0, nil); got != "no exec jobs.\n" {
		t.Fatalf("local-only empty list %q", got)
	}
	v.LockHosts = hosts
	if got := lock(true); got != base+line {
		t.Fatalf("launch %q", got)
	}
	if got := lock(false); got != base {
		t.Fatalf("non-launch %q", got)
	}
	v.LockPriority = wslock.PriorityUser
	v.LockExclusive = true
	if got := lock(true); !strings.HasSuffix(got, line) {
		t.Fatal(got)
	}
	if got := formatHostedList(nil, 0, hosts); got != "no exec jobs.\n"+line {
		t.Fatal(got)
	}
	if got := formatHostedList([]execjob.HostedView{v, v}, 2, hosts); !strings.HasSuffix(got, "(2 older jobs not shown)\n"+line) || strings.Count(got, "lock_hosts:") != 1 {
		t.Fatal(got)
	}
	v.LockState = "running"
	if got := lock(true); strings.Contains(got, "lock_hosts:") {
		t.Fatal(got)
	}
}
