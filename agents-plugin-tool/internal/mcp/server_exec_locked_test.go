package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExecLockedSchemaLiteralParameters(t *testing.T) {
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
	want := []string{"sync_mode", "mode", "session_key", "cmd", "exe", "args", "cwd", "env", "stdin", "stdin_open", "async", "max_bytes", "profile", "eta", "reason", "sync_dirs", "sync_excludes", "fetch_paths", "fetch_dest", "timeout_sec", "exclusive", "priority", "job_breakaway"}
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
	python, _, err := wsext.ResolvePython(runtime.GOOS, os.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	useLeadProfile(t)
	t.Setenv(wsagent.EnvPermissionLevel, "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	mustWrite(t, root, "README.md", "locked fixture\n")
	initGit(t, root)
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
	for _, harness := range []string{"codex", "claude"} {
		t.Run(harness, func(t *testing.T) {
			fx := newLockedMCPFixture(t, binary)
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
}

func TestExecLockedFormattingPreservesUnlockedBytes(t *testing.T) {
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "exec_one-two-three", State: execjob.HostedRunning, Argv: []string{"echo", "payload"}, Cwd: "/work"}}
	want := "exec_id: exec_one-two-three\nstatus: running\ncommand: echo payload\ncwd: /work\noutput_bytes: 0 (stdout 0, stderr 0)\nno output yet.\n"
	if got := formatHostedView(v, execjob.Slice{}, ""); got != want {
		t.Fatalf("unlocked changed:\n%q", got)
	}
	if got := formatHostedList([]execjob.HostedView{v}, 0); got != "exec_one-two-three  running  0 bytes  echo payload\n" {
		t.Fatalf("unlocked list=%q", got)
	}
	v.LockDomain, v.LockLane, v.LockProfile, v.LockETA, v.LockNotice = "domain", "build", "remote", "15m", "clamped"
	v.LockState, v.QueuePosition = "queued", 1
	lines := "lock_state: queued\nqueue_position: 1\nprofile: remote\neta: 15m\nlock_notice: clamped\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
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
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "exec_test", State: execjob.HostedExited, EndedAt: 1}, LockState: "done",
		FetchStatus: &wslock.FetchStatus{State: wslock.FetchPartial, Fetched: []string{"out/log"}, Missing: []string{"out/bin"}}}
	v.LockDomain, v.LockLane, v.LockTimeoutSec, v.LockOutcome = "domain", "build", 7, wslock.OutcomeTimeout
	want := "timeout_sec: 7\nlock_outcome: timeout\nfetch_status: {\"state\":\"partial\",\"fetched\":[\"out/log\"],\"missing\":[\"out/bin\"]}\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
		if !strings.Contains(out, want) {
			t.Fatalf("ended metadata missing: %s", out)
		}
	}
	v.EndedAt, v.State, v.LockTimeoutSec = 0, execjob.HostedRunning, 0
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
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
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
		for _, field := range []string{"priority:", "exclusive:", "job_breakaway:"} {
			if strings.Contains(out, field) {
				t.Fatalf("default wave2a field %s emitted: %s", field, out)
			}
		}
	}
	v.LockPriority, v.LockExclusive, v.LockJobBreakaway = wslock.PriorityUser, true, true
	want := "priority: user\nexclusive: true\njob_breakaway: true\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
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
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{EndedAt: 1, LockDomain: "domain", LockNotice: "stored notice", LockOutcome: wslock.OutcomeFail}, FetchStatus: &wslock.FetchStatus{State: wslock.FetchFailed, Error: "transport broke"}}
	for _, failure := range []string{"transport broke", ""} {
		v.FetchStatus.Error = failure
		for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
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
		"formatHostedList":           formatHostedList([]execjob.HostedView{lockedEmpty}, 0),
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
	baseLocked := execjob.HostedView{
		HostedJobRow: execjob.HostedJobRow{
			ID:         "exec_locked_pid",
			State:      execjob.HostedRunning,
			Argv:       []string{"echo", "ok"},
			Cwd:        "/work",
			PID:        111,
			PayloadPID: 222,
			LockDomain: "domain",
			LockLane:   "default",
			LockNotice: "notice",
		},
		LockState: "running",
	}

	searchRes := execjob.SearchResult{
		MatchesTotal: 1,
		MatchesShown: 1,
		Start:        0,
		End:          3,
		Written:      3,
		Lines:        []execjob.SearchLine{{Line: 1, Text: "ok", Match: true}},
	}

	// Exact formatting across launch, tail, search, stop, and list for a locked job
	// with both holder_pid and payload_pid non-zero, preserving empty-reason and
	// retained-output hints.
	wantLaunch := "exec_id: exec_locked_pid\nstatus: running\nlock_state: running\nlock_notice: notice\n" +
		lockedEmptyReasonHint +
		"command: echo ok\ncwd: /work\nholder_pid: 111\npayload_pid: 222\noutput_bytes: 0 (stdout 0, stderr 0)\n" +
		"Read retained output (head: exec.tail {exec_id: \"exec_locked_pid\", from_byte: 0, bytes: 65536}).\nno output yet.\n"
	if got := formatHostedLaunchView(baseLocked, execjob.Slice{Below: true}, ""); got != wantLaunch {
		t.Fatalf("launch split mismatch:\ngot:\n%s\nwant:\n%s", got, wantLaunch)
	}

	wantTail := "exec_id: exec_locked_pid\nstatus: running\nlock_state: running\nlock_notice: notice\n" +
		"command: echo ok\ncwd: /work\nholder_pid: 111\npayload_pid: 222\noutput_bytes: 0 (stdout 0, stderr 0)\nno output yet.\n"
	if got := formatHostedView(baseLocked, execjob.Slice{}, ""); got != wantTail {
		t.Fatalf("tail split mismatch:\ngot:\n%s\nwant:\n%s", got, wantTail)
	}

	wantSearch := "exec_id: exec_locked_pid\nstatus: running\nlock_state: running\nlock_notice: notice\n" +
		"command: echo ok\ncwd: /work\nholder_pid: 111\npayload_pid: 222\noutput_bytes: 0 (stdout 0, stderr 0)\n" +
		"filter_pattern: ok\nmatches: 1 of 1\n" +
		"continue: exec.tail {exec_id: \"exec_locked_pid\", from_byte: 0, pattern: \"ok\"}\n" +
		"========== matches [0, 3) ==========\n1: ok\n"
	if got := formatHostedSearch(baseLocked, searchRes, "ok", 0); got != wantSearch {
		t.Fatalf("search split mismatch:\ngot:\n%s\nwant:\n%s", got, wantSearch)
	}

	wantStop := stopPendingHeader + "\nexec_id: exec_locked_pid\nstatus: stopping\nlock_state: running\nlock_notice: notice\n" +
		"command: echo ok\ncwd: /work\nholder_pid: 111\npayload_pid: 222\noutput_bytes: 0 (stdout 0, stderr 0)\nno output yet.\n"
	if got := formatHostedViewWithStatus(baseLocked, execjob.Slice{}, stopPendingHeader, "stopping"); got != wantStop {
		t.Fatalf("stop split mismatch:\ngot:\n%s\nwant:\n%s", got, wantStop)
	}

	wantList := "exec_locked_pid  running  0 bytes  echo ok\nlock_state: running\nlock_notice: notice\nholder_pid: 111\npayload_pid: 222\n"
	if got := formatHostedList([]execjob.HostedView{baseLocked}, 0); got != wantList {
		t.Fatalf("list split mismatch:\ngot:\n%s\nwant:\n%s", got, wantList)
	}

	// Zero-omission variants: queued/pre-admission (PayloadPID=0), both zero, and PID=0/PayloadPID!=0.
	for _, tc := range []struct {
		name       string
		pid        int
		payloadPID int
		wantPIDs   string
	}{
		{name: "payload_zero_omitted", pid: 111, payloadPID: 0, wantPIDs: "holder_pid: 111\n"},
		{name: "both_zero_omitted", pid: 0, payloadPID: 0, wantPIDs: ""},
		{name: "holder_zero_omitted", pid: 0, payloadPID: 222, wantPIDs: "payload_pid: 222\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := baseLocked
			v.PID = tc.pid
			v.PayloadPID = tc.payloadPID
			v.CallReason = "keep hint off"
			wantMeta := "cwd: /work\n" + tc.wantPIDs + "output_bytes: 0 (stdout 0, stderr 0)\n"
			for label, out := range map[string]string{
				"launch": formatHostedLaunchView(v, execjob.Slice{}, ""),
				"tail":   formatHostedView(v, execjob.Slice{}, ""),
				"search": formatHostedSearch(v, searchRes, "ok", 0),
				"stop":   formatHostedViewWithStatus(v, execjob.Slice{}, stopPendingHeader, "stopping"),
			} {
				if !strings.Contains(out, wantMeta) {
					t.Fatalf("%s missing expected PID block %q:\n%s", label, wantMeta, out)
				}
				if strings.Contains(out, "\npid: ") {
					t.Fatalf("%s leaked plain pid:\n%s", label, out)
				}
			}
			wantListOut := "exec_locked_pid  running  0 bytes  echo ok\nlock_state: running\nlock_notice: notice\n" + tc.wantPIDs
			if got := formatHostedList([]execjob.HostedView{v}, 0); got != wantListOut {
				t.Fatalf("list mismatch:\ngot:\n%s\nwant:\n%s", got, wantListOut)
			}
		})
	}

	// Non-locked jobs keep plain pid: in meta views and emit no PID lines in exec.list.
	unlocked := execjob.HostedView{
		HostedJobRow: execjob.HostedJobRow{
			ID:         "exec_unlocked_pid",
			State:      execjob.HostedRunning,
			Argv:       []string{"echo", "ok"},
			Cwd:        "/work",
			PID:        333,
			PayloadPID: 444,
		},
	}
	for label, out := range map[string]string{
		"launch": formatHostedLaunchView(unlocked, execjob.Slice{}, ""),
		"tail":   formatHostedView(unlocked, execjob.Slice{}, ""),
		"search": formatHostedSearch(unlocked, searchRes, "ok", 0),
		"stop":   formatHostedViewWithStatus(unlocked, execjob.Slice{}, stopPendingHeader, "stopping"),
	} {
		if !strings.Contains(out, "cwd: /work\npid: 333\noutput_bytes: ") {
			t.Fatalf("unlocked %s missing plain pid:\n%s", label, out)
		}
		if strings.Contains(out, "holder_pid:") || strings.Contains(out, "payload_pid:") {
			t.Fatalf("unlocked %s leaked locked PID fields:\n%s", label, out)
		}
	}
	if got := formatHostedList([]execjob.HostedView{unlocked}, 0); got != "exec_unlocked_pid  running  0 bytes  echo ok\n" {
		t.Fatalf("unlocked list changed: %q", got)
	}
}

func TestExecLockedPayloadPIDLocalLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	binary := sharedExecLockedTestBin(t)
	fx := newLockedMCPFixture(t, binary)

	holderPIDLine := regexp.MustCompile(`(?m)^holder_pid: ([0-9]+)$`)
	payloadPIDLine := regexp.MustCompile(`(?m)^payload_pid: ([0-9]+)$`)
	plainPIDLine := regexp.MustCompile(`(?m)^pid: ([0-9]+)$`)

	parsePositiveInt := func(name string, raw string) int {
		t.Helper()
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			t.Fatalf("%s = %q (err=%v), want positive int", name, raw, err)
		}
		return n
	}

	findJob := func(execID string) (execjob.HostedView, bool) {
		views, _ := fx.hosted.List("lead")
		for _, v := range views {
			if v.ID == execID {
				return v, true
			}
		}
		return execjob.HostedView{}, false
	}

	// 1. Admitted local exec.locked job: wsholdertest spawns ws-mcp lock as a native child
	//    without PayloadPIDNotifier, so launch shows holder_pid with payload_pid omitted and
	//    preserves the empty-reason hint; delivering the holder's payload_pid admission event
	//    surfaces both holder_pid and payload_pid across tail, search, stop, and list.
	launchOut, bad := fx.call("exec.locked", map[string]any{"cmd": "echo payload-split-ok"})
	if bad || !strings.Contains(launchOut, "lock_outcome: pass\n") || !strings.Contains(launchOut, lockedEmptyReasonHint) {
		t.Fatalf("admitted launch = %v\n%s", bad, launchOut)
	}
	admittedID := lineValue(t, execIDLine, launchOut)
	holderPID := parsePositiveInt("holder_pid", lineValue(t, holderPIDLine, launchOut))
	if payloadPIDLine.MatchString(launchOut) || plainPIDLine.MatchString(launchOut) {
		t.Fatalf("native-child locked launch emitted payload_pid or plain pid:\n%s", launchOut)
	}
	admittedJob, ok := findJob(admittedID)
	if !ok || admittedJob.HolderID == "" {
		t.Fatalf("admitted job %s missing holder id: %+v", admittedID, admittedJob)
	}
	const wantPayloadPID = 42424
	fx.hosted.HolderEvent(admittedJob.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: wantPayloadPID})

	for name, args := range map[string]map[string]any{
		"exec.tail":        {"exec_id": admittedID},
		"exec.tail search": {"exec_id": admittedID, "pattern": "payload-split-ok"},
		"exec.stop":        {"exec_id": admittedID},
		"exec.list":        {},
	} {
		toolName := name
		if toolName == "exec.tail search" {
			toolName = "exec.tail"
		}
		out, isErr := fx.call(toolName, args)
		if isErr {
			t.Fatalf("%s failed: %s", name, out)
		}
		if plainPIDLine.MatchString(out) {
			t.Fatalf("%s leaked plain pid:\n%s", name, out)
		}
		if gotHolder := parsePositiveInt(name+" holder_pid", lineValue(t, holderPIDLine, out)); gotHolder != holderPID {
			t.Fatalf("%s holder_pid = %d, want %d\n%s", name, gotHolder, holderPID, out)
		}
		if gotPayload := parsePositiveInt(name+" payload_pid", lineValue(t, payloadPIDLine, out)); gotPayload != wantPayloadPID {
			t.Fatalf("%s payload_pid = %d, want %d\n%s", name, gotPayload, wantPayloadPID, out)
		}
	}

	// 2. Queued -> admitted lifecycle: queued job has holder_pid and omits payload_pid until admitted.
	holdOut, holdBad := fx.call("exec.locked", map[string]any{
		"cmd":        "read _",
		"async":      true,
		"stdin_open": true,
		"reason":     "hold lock for queue split test",
	})
	if holdBad {
		t.Fatalf("hold launch failed: %s", holdOut)
	}
	holdID := lineValue(t, execIDLine, holdOut)
	var holdJob execjob.HostedView
	wstestutil.Wait(t, "hold locked job running", func() (bool, string) {
		v, ok := findJob(holdID)
		if !ok {
			return false, "missing job"
		}
		holdJob = v
		return v.LockState == "running" && v.PID > 0, fmt.Sprintf("lock_state=%s pid=%d", v.LockState, v.PID)
	})
	const holdPayloadPID = 43434
	fx.hosted.HolderEvent(holdJob.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: holdPayloadPID})

	queuedLaunchOut, queuedBad := fx.call("exec.locked", map[string]any{
		"cmd":    "echo queued-after-hold",
		"async":  true,
		"reason": "queued payload_pid omission test",
	})
	if queuedBad {
		t.Fatalf("queued launch failed: %s", queuedLaunchOut)
	}
	queuedID := lineValue(t, execIDLine, queuedLaunchOut)
	if !strings.Contains(queuedLaunchOut, "lock_state: queued\n") {
		t.Fatalf("expected queued launch state:\n%s", queuedLaunchOut)
	}
	_ = parsePositiveInt("queued launch holder_pid", lineValue(t, holderPIDLine, queuedLaunchOut))
	if payloadPIDLine.MatchString(queuedLaunchOut) || plainPIDLine.MatchString(queuedLaunchOut) {
		t.Fatalf("queued launch emitted payload_pid or plain pid:\n%s", queuedLaunchOut)
	}

	queuedTailOut, tailErr := fx.call("exec.tail", map[string]any{"exec_id": queuedID})
	if tailErr {
		t.Fatalf("queued exec.tail failed: %s", queuedTailOut)
	}
	_ = parsePositiveInt("queued tail holder_pid", lineValue(t, holderPIDLine, queuedTailOut))
	if payloadPIDLine.MatchString(queuedTailOut) || plainPIDLine.MatchString(queuedTailOut) {
		t.Fatalf("queued exec.tail emitted payload_pid or plain pid:\n%s", queuedTailOut)
	}

	// Stop holder and verify exec.stop carries both PIDs, then wait for queued job completion.
	stopHoldOut, stopHoldErr := fx.call("exec.stop", map[string]any{"exec_id": holdID})
	if stopHoldErr {
		t.Fatalf("exec.stop hold job failed: %s", stopHoldOut)
	}
	_ = parsePositiveInt("stop hold holder_pid", lineValue(t, holderPIDLine, stopHoldOut))
	if got := parsePositiveInt("stop hold payload_pid", lineValue(t, payloadPIDLine, stopHoldOut)); got != holdPayloadPID {
		t.Fatalf("stop hold payload_pid = %d, want %d\n%s", got, holdPayloadPID, stopHoldOut)
	}
	if plainPIDLine.MatchString(stopHoldOut) {
		t.Fatalf("exec.stop leaked plain pid:\n%s", stopHoldOut)
	}

	var queuedJob execjob.HostedView
	wstestutil.Wait(t, "queued job admitted and exited", func() (bool, string) {
		v, ok := findJob(queuedID)
		if !ok {
			return false, "missing queued job"
		}
		queuedJob = v
		return v.Terminal(), fmt.Sprintf("state=%s lock_state=%s", v.State, v.LockState)
	})
	const queuedPayloadPID = 44444
	fx.hosted.HolderEvent(queuedJob.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: queuedPayloadPID})
	queuedAdmittedOut, queuedAdmittedErr := fx.call("exec.tail", map[string]any{"exec_id": queuedID})
	if queuedAdmittedErr {
		t.Fatalf("admitted queued exec.tail failed: %s", queuedAdmittedOut)
	}
	_ = parsePositiveInt("admitted queued holder_pid", lineValue(t, holderPIDLine, queuedAdmittedOut))
	if got := parsePositiveInt("admitted queued payload_pid", lineValue(t, payloadPIDLine, queuedAdmittedOut)); got != queuedPayloadPID {
		t.Fatalf("admitted queued payload_pid = %d, want %d\n%s", got, queuedPayloadPID, queuedAdmittedOut)
	}

	// 3. Plain exec.shell and exec.run keep pid: in launch/tail and emit no PID lines in exec.list.
	shellOut, shellErr := fx.call("exec.shell", map[string]any{"cmd": "echo plain-shell-pid"})
	if shellErr {
		t.Fatalf("exec.shell failed: %s", shellOut)
	}
	shellID := lineValue(t, execIDLine, shellOut)
	shellPID := parsePositiveInt("exec.shell pid", lineValue(t, plainPIDLine, shellOut))
	if holderPIDLine.MatchString(shellOut) || payloadPIDLine.MatchString(shellOut) {
		t.Fatalf("exec.shell leaked locked PID fields:\n%s", shellOut)
	}

	shellTailOut, shellTailErr := fx.call("exec.tail", map[string]any{"exec_id": shellID})
	if shellTailErr {
		t.Fatalf("exec.shell tail failed: %s", shellTailOut)
	}
	if got := parsePositiveInt("exec.shell tail pid", lineValue(t, plainPIDLine, shellTailOut)); got != shellPID {
		t.Fatalf("exec.shell tail pid = %d, want %d\n%s", got, shellPID, shellTailOut)
	}
	if holderPIDLine.MatchString(shellTailOut) || payloadPIDLine.MatchString(shellTailOut) {
		t.Fatalf("exec.shell tail leaked locked PID fields:\n%s", shellTailOut)
	}

	runOut, runErr := fx.call("exec.run", map[string]any{"exe": "git", "args": []string{"--version"}})
	if runErr {
		t.Fatalf("exec.run failed: %s", runOut)
	}
	runID := lineValue(t, execIDLine, runOut)
	_ = parsePositiveInt("exec.run pid", lineValue(t, plainPIDLine, runOut))
	if holderPIDLine.MatchString(runOut) || payloadPIDLine.MatchString(runOut) {
		t.Fatalf("exec.run leaked locked PID fields:\n%s", runOut)
	}

	listOut, listErr := fx.call("exec.list", map[string]any{})
	if listErr {
		t.Fatalf("exec.list failed: %s", listOut)
	}
	for _, unlockedID := range []string{shellID, runID} {
		idx := strings.Index(listOut, unlockedID)
		if idx < 0 {
			t.Fatalf("exec.list missing %s:\n%s", unlockedID, listOut)
		}
		rest := listOut[idx:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			nextLine := rest[nl+1:]
			if strings.HasPrefix(nextLine, "pid:") || strings.HasPrefix(nextLine, "holder_pid:") || strings.HasPrefix(nextLine, "payload_pid:") {
				t.Fatalf("unlocked %s in exec.list emitted PID line:\n%s", unlockedID, listOut)
			}
		}
	}
}
