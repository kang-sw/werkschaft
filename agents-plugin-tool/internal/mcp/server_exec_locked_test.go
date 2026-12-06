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

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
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
	want := []string{"session_key", "cmd", "exe", "args", "cwd", "env", "stdin", "stdin_open", "async", "max_bytes", "lane", "profile", "eta", "sync_dirs", "fetch_paths"}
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
		{"neither", map[string]any{}, "exactly one"},
		{"both", map[string]any{"cmd": "echo", "exe": "echo"}, "exactly one"},
		{"empty", map[string]any{"cmd": ""}, "must not be empty"},
		{"shell args", map[string]any{"cmd": "echo", "args": []any{}}, "args requires exe"},
		{"lane", map[string]any{"exe": "echo", "lane": "../lane"}, "invalid lane"},
		{"eta", map[string]any{"exe": "echo", "eta": "soon"}, "invalid eta"},
		{"empty eta", map[string]any{"exe": "echo", "eta": ""}, "invalid eta"},
		{"profile", map[string]any{"exe": "echo", "profile": "builder"}, "exec.locked: remote profiles are not enabled in this build (profile=builder)"},
		{"sync", map[string]any{"exe": "echo", "sync_dirs": []any{"src"}}, "sync_dirs requires a remote profile"},
		{"fetch", map[string]any{"exe": "echo", "fetch_paths": []any{}}, "fetch_paths requires a remote profile"},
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
	python, err := exec.LookPath("python3")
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
			env := execjob.OverlayEnv(os.Environ(), map[string]string{wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly)})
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
				out, bad := call("exec.locked", tc.args)
				if bad || !strings.Contains(out, "lock_state: done") || !strings.Contains(out, "lane: default") || !strings.Contains(out, "status: exited 0") {
					t.Fatalf("allowed payload = %v %s", bad, out)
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
	lines := "lock_state: queued\nqueue_position: 1\nlane: build\nprofile: remote\neta: 15m\nlock_notice: clamped\n"
	for _, out := range []string{formatHostedView(v, execjob.Slice{}, ""), formatHostedList([]execjob.HostedView{v}, 0)} {
		if !strings.Contains(out, lines) {
			t.Fatalf("missing lock metadata: %s", out)
		}
	}
}
