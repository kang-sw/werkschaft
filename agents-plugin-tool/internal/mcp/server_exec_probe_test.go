package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestExecProbeArguments(t *testing.T) {
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	for _, field := range []string{"mode", "sync_dirs", "fetch_paths", "job_breakaway", "eta", "exclusive", "priority", "stdin", "stdin_open"} {
		if _, err := probeLaunchSpec("exec.run", map[string]any{"profile": "builder", "exe": "status", field: false}); err == nil {
			t.Fatalf("accepted %s", field)
		}
	}
	for field, value := range map[string]any{"args": true, "lane": 42, "cwd": false, "async": "yes", "env": map[string]any{"A": false}} {
		if _, err := probeLaunchSpec("exec.run", map[string]any{"profile": "builder", "exe": "status", field: value}); err == nil {
			t.Fatalf("accepted %s wrong type", field)
		}
	}
	for _, timeout := range []any{-1, 9223372037, 1e30, 1.5} {
		if _, err := probeLaunchSpec("exec.run", map[string]any{"profile": "builder", "exe": "status", "timeout_sec": timeout}); err == nil {
			t.Fatalf("accepted timeout %v", timeout)
		}
	}
	spec, err := probeLaunchSpec("exec.shell", map[string]any{"profile": "builder", "cmd": "target status"})
	if err != nil || spec.TimeoutSec != 0 {
		t.Fatalf("%+v %v", spec, err)
	}
	root := t.TempDir()
	s := NewServer(root, "test")
	req, err := s.remoteProbeLaunch("lead", "exec.shell", root, "", map[string]any{"cmd": "target status"}, nil, spec, false, execjob.Reach{})
	if err != nil || req.Lock != nil || req.Probe == nil || !req.Probe.Shell || len(req.Argv) != 1 {
		t.Fatalf("%+v %v", req, err)
	}
	_, err = s.remoteProbeLaunch("lead", "exec.shell", root, "", map[string]any{"cmd": "target status"}, nil, spec, true, execjob.Reach{})
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only: %v", err)
	}
}

func TestExecProbeSchemaAndVisibility(t *testing.T) {
	t.Parallel()

	retired := "exec." + "probe"
	if _, ok := generatedToolDefByName(retired); ok {
		t.Fatal("retired tool remains")
	}
	if _, ok := ToolCatalogMetadata(retired); ok {
		t.Fatal("retired catalog entry remains")
	}
	for _, name := range []string{"exec.shell", "exec.run"} {
		def, ok := generatedToolDefByName(name)
		if !ok {
			t.Fatal(name)
		}
		props := def["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for _, field := range []string{"profile", "lane", "timeout_sec"} {
			if _, ok := props[field]; !ok {
				t.Fatalf("%s missing %s", name, field)
			}
		}
	}
	locked, ok := ToolCatalogMetadata("exec.locked")
	if !ok || locked.DevOnly {
		t.Fatal("locked must be graduated")
	}

}

func TestExecProbeHostedAuthorityBeforeSSH(t *testing.T) {
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	root := t.TempDir()
	for _, authority := range []string{"read-only", "workdir-write"} {
		t.Run(authority, func(t *testing.T) {
			env := execjob.OverlayEnv(os.Environ(), map[string]string{wsagent.EnvPermissionLevel: authority})
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, Harness: "codex", Conversation: "worker", ExecCutover: "codex", Exec: func() *execjob.Hosted { return new(execjob.Hosted) }})
			key, _ := parseLoginResponse(t, callLogin(t, s, 900070, root, nil))
			text, bad := callExecTool(t, s, key, "exec.run", map[string]any{"profile": "", "exe": "status"})
			if !bad || !strings.Contains(text, "profile") && !strings.Contains(text, "read-only") {
				t.Fatalf("missing profile: %s", text)
			}
			text, bad = callExecTool(t, s, key, "exec.run", map[string]any{"profile": "builder", "exe": "status"})
			want := "no controller binary configured"
			if authority == "read-only" {
				want = "read-only"
			}
			if !bad || !strings.Contains(text, want) {
				t.Fatalf("%s: %s", authority, text)
			}
		})
	}
}
func TestExecProbeTerminalReplyTelemetry(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	formatHostedProbe(&b, execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ProbeID: "probe", ProbeProfile: "builder", ProbeResult: `{"outcome":"fail","circuit_breaker":"cpu_budget_exceeded","cpu_percent":175,"window_sec":10,"elapsed_ms":11000}`}})
	for _, want := range []string{"profile: builder", "probe_result:", "cpu_budget_exceeded", "cpu_percent", "window_sec", "elapsed_ms"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %s: %s", want, b.String())
		}
	}
}

// The controller stand-in exits successfully without opening SSH. The real
// holder still exercises MCP dispatch, admission, wrapping and durable rows.
func TestExecProbeHostedWriteLaunch(t *testing.T) {
	binary, err := exec.LookPath("true")
	if err != nil {
		t.Fatal("true controller stand-in unavailable: ", err)
	}
	fx := newLockedMCPFixture(t, binary)
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	env := execjob.OverlayEnv(os.Environ(), map[string]string{wsagent.EnvPermissionLevel: "workdir-write"})
	s := NewServerWithOptions(ServerOptions{Root: fx.root, Version: "test", Env: env, Harness: "codex", Conversation: "lead", ExecCutover: "codex", Exec: func() *execjob.Hosted { return fx.hosted }})
	key, _ := parseLoginResponse(t, callLogin(t, s, 900071, fx.root, nil))

	for _, name := range []string{"exec.run", "exec.shell"} {
		args := map[string]any{"profile": "builder", "timeout_sec": 604801}
		if name == "exec.run" {
			args["exe"] = "target-only-status"
		} else {
			args["cmd"] = "target-only-status"
		}
		text, bad := callExecTool(t, s, key, name, args)
		if bad || !strings.Contains(text, "profile: builder") {
			t.Fatalf("%s launch: %s", name, text)
		}
	}
	text, bad := callExecTool(t, s, key, "exec.run", map[string]any{"exe": binary})
	if bad {
		t.Fatalf("local: %s", text)
	}
	rows, _ := fx.hosted.List("lead")
	if len(rows) != 3 {
		t.Fatalf("rows: %+v", rows)
	}
	remote := map[string]bool{}
	for _, row := range rows {
		if row.ProbeID == "" {
			if row.ProbeProfile != "" {
				t.Fatal("local has probe")
			}
			continue
		}
		remote[row.Tool] = true
		if row.ProbeProfile != "builder" || row.LockDomain != "" || row.LockState != "" || row.DeadlineAt != 0 || row.Timeout() != 0 {
			t.Fatalf("row: %+v", row)
		}
	}
	if !remote["exec.run"] || !remote["exec.shell"] {
		t.Fatalf("remote identities: %v", remote)
	}
}

func TestExecProbeRemoteForms(t *testing.T) {
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build","default_timeout_sec":45}}`)
	for _, name := range []string{"exec.shell", "exec.run"} {
		t.Run(name, func(t *testing.T) {
			payload := map[string]any{"profile": "builder", "lane": "parallel", "timeout_sec": 604801}
			if name == "exec.shell" {
				payload["cmd"] = "status"
			} else {
				payload["exe"] = "status"
				payload["args"] = []string{"--short"}
			}
			spec, err := probeLaunchSpec(name, payload)
			if err != nil || spec.Lane != "parallel" || spec.TimeoutSec != 604801 {
				t.Fatalf("%+v %v", spec, err)
			}
			delete(payload, "timeout_sec")
			spec, err = probeLaunchSpec(name, payload)
			if err != nil || spec.TimeoutSec != 0 {
				t.Fatalf("inherited timeout: %+v %v", spec, err)
			}
			for _, field := range []string{"stdin", "stdin_open"} {
				payload[field] = false
				if _, err := probeLaunchSpec(name, payload); err == nil {
					t.Fatalf("accepted %s", field)
				}
				delete(payload, field)
			}
			for _, profile := range []any{"", 42, "unknown"} {
				payload["profile"] = profile
				if _, err := probeLaunchSpec(name, payload); err == nil {
					t.Fatalf("accepted profile %v", profile)
				}
			}
		})
	}
}

func TestExecProbeRequiresProfileAndRejectsMixedForm(t *testing.T) {
	t.Parallel()

	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "lead", Exec: func() *execjob.Hosted { return new(execjob.Hosted) }})
	for _, name := range []string{"exec.shell", "exec.run"} {
		for _, field := range []string{"lane"} {
			args := map[string]any{field: 0}
			reply := s.callHostedExec(context.Background(), json.RawMessage(`1`), name, args, nil)
			raw, _ := json.Marshal(reply)
			if !strings.Contains(string(raw), field+" requires profile") {
				t.Fatalf("%s: %s", name, raw)
			}
		}
	}
	if _, err := execShellFamily(map[string]any{"command": "status", "profile": "builder"}); err == "" {
		t.Fatal("accepted mixed remote legacy form")
	}
}
