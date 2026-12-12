package mcp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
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
	want := []string{"reason", "sync_mode", "mode", "session_key", "cmd", "exe", "args", "cwd", "env", "stdin", "stdin_open", "async", "max_bytes", "profile", "eta", "sync_dirs", "sync_excludes", "fetch_paths", "fetch_dest", "timeout_sec", "exclusive", "priority", "job_breakaway"}
	var got []string
	for name := range props {
		got = append(got, name)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parameters=%v want=%v", got, want)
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

func TestExecLockedReadOnlyPayloadPolicy(t *testing.T) {
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	binary := filepath.Join(t.TempDir(), "ws-mcp")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, "../../cmd/ws-mcp")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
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
	binary := filepath.Join(t.TempDir(), "ws-mcp")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/ws-mcp").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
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

func TestExecLockedReasonNormalization(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"single line", "  Run full tests  ", "Run full tests"},
		{"controls", "  Heavy\n\tbuild\x00needs\r\nserialization\u200bnow ", "Heavy build needs serialization now"},
		{"unicode", "  리소스\u00a0경합  ", "리소스 경합"},
		{"blank", " \n\t\x00\u200b", ""},
		{"bounded ASCII", strings.Repeat("a", 513), strings.Repeat("a", 512)},
		{"bounded UTF8", strings.Repeat("가", 180), strings.Repeat("가", 170)},
		{"invalid UTF8", "test\xff run", "test run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "reason": tc.input})
			if err != nil || spec.CallReason != tc.want || !utf8.ValidString(spec.CallReason) || len(spec.CallReason) > 512 {
				t.Fatalf("spec=%+v err=%v want=%q", spec, err, tc.want)
			}
		})
	}
}

func TestExecLockedCallReason(t *testing.T) {
	if testing.Short() {
		t.Skip("real controller and holder")
	}
	binary := filepath.Join(t.TempDir(), "ws-mcp")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, "../../cmd/ws-mcp")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, tc := range []struct {
		name, reason, want string
		omitted            bool
	}{
		{name: "supplied", reason: "  Serialize\nheavy\tverification\x00run  ", want: "Serialize heavy verification run"},
		{name: "blank", reason: " \t\n\x00"},
		{name: "omitted", omitted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newLockedMCPFixture(t, binary)
			args := map[string]any{"exe": "echo", "args": []string{"ok"}}
			if !tc.omitted {
				args["reason"] = tc.reason
			}
			out, bad := fx.call("exec.locked", args)
			if bad || !strings.Contains(out, "status: exited 0") || !strings.Contains(out, "lock_outcome: pass") {
				t.Fatalf("launch=%v %s", bad, out)
			}
			id := lineValue(t, execIDLine, out)
			v, err := fx.hosted.Get("lead", id)
			if err != nil || v.CallReason != tc.want {
				t.Fatalf("hosted intent=%+v err=%v want=%q", v, err, tc.want)
			}
			if strings.Contains(out, "hint: pass reason ") != (tc.want == "") {
				t.Fatalf("soft-required hint=%s", out)
			}
		})
	}
}

func TestExecLockedReasonHintPreservesOutcomeNotice(t *testing.T) {
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{
		LockDomain: "domain", LockOutcome: wslock.OutcomeFail,
		LockNotice: "resource notice", EndedAt: 1,
	}, LockState: "done"}
	var b strings.Builder
	formatHostedLock(&b, v)
	want := "lock_state: done\nlock_outcome: fail\nlock_notice: resource notice\nhint: pass reason with a brief explanation of why this job needs the lock.\n"
	if b.String() != want {
		t.Fatalf("reply=%q want=%q", b.String(), want)
	}
	v.CallReason = "Serialize heavy verification"
	b.Reset()
	formatHostedLock(&b, v)
	if b.String() != strings.Split(want, "hint:")[0] {
		t.Fatalf("supplied intent changed outcome/notice=%q", b.String())
	}
}
