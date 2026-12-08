package mcp

import (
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
		if _, err := probeLaunchSpec(map[string]any{"profile": "builder", "exe": "status", field: false}); err == nil {
			t.Fatalf("accepted %s", field)
		}
	}
	for field, value := range map[string]any{"args": true, "lane": 42, "cwd": false, "async": "yes", "env": map[string]any{"A": false}} {
		if _, err := probeLaunchSpec(map[string]any{"profile": "builder", "exe": "status", field: value}); err == nil {
			t.Fatalf("accepted %s wrong type", field)
		}
	}
	for _, timeout := range []any{-1, 3601, 1.5} {
		if _, err := probeLaunchSpec(map[string]any{"profile": "builder", "exe": "status", "timeout_sec": timeout}); err == nil {
			t.Fatalf("accepted timeout %v", timeout)
		}
	}
	spec, err := probeLaunchSpec(map[string]any{"profile": "builder", "cmd": "target status"})
	if err != nil || spec.TimeoutSec != 0 {
		t.Fatalf("%+v %v", spec, err)
	}
	root := t.TempDir()
	s := NewServer(root, "test")
	req, err := s.remoteProbeLaunch("lead", "exec.probe", root, "", map[string]any{"cmd": "target status"}, nil, spec, false, execjob.Reach{})
	if err != nil || req.Lock != nil || req.Probe == nil || !req.Probe.Shell || len(req.Argv) != 1 {
		t.Fatalf("%+v %v", req, err)
	}
	_, err = s.remoteProbeLaunch("lead", "exec.probe", root, "", map[string]any{"cmd": "target status"}, nil, spec, true, execjob.Reach{})
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only: %v", err)
	}
}

func TestExecProbeSchemaAndVisibility(t *testing.T) {
	def, ok := generatedToolDefByName("exec.probe")
	if !ok {
		t.Fatal("probe missing")
	}
	schema := def["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	for _, field := range []string{"mode", "sync_dirs", "fetch_paths", "job_breakaway", "priority", "exclusive", "stdin", "stdin_open"} {
		if _, ok := props[field]; ok {
			t.Fatalf("schema permits %s", field)
		}
	}
	meta, ok := ToolCatalogMetadata("exec.probe")
	if !ok || !meta.DevOnly || meta.Tier != 0 {
		t.Fatalf("%+v", meta)
	}
	locked, ok := ToolCatalogMetadata("exec.locked")
	if !ok || !locked.DevOnly {
		t.Fatal("locked must remain dev_only")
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
			text, bad := callExecTool(t, s, key, "exec.probe", map[string]any{"exe": "status"})
			if !bad || !strings.Contains(text, "profile") {
				t.Fatalf("missing profile: %s", text)
			}
			text, bad = callExecTool(t, s, key, "exec.probe", map[string]any{"profile": "builder", "exe": "status"})
			want := "no controller binary configured"
			if authority == "read-only" {
				want = "remote exec.locked launches are disabled in read-only mode"
			}
			if !bad || !strings.Contains(text, want) {
				t.Fatalf("%s: %s", authority, text)
			}
		})
	}
}
func TestExecProbeTerminalReplyTelemetry(t *testing.T) {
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
	text, bad := callExecTool(t, s, key, "exec.probe", map[string]any{"profile": "builder", "exe": "target-only-status"})
	if bad || !strings.Contains(text, "profile: builder") {
		t.Fatalf("launch: %s", text)
	}
	rows, _ := fx.hosted.List("lead")
	if len(rows) != 1 || rows[0].Tool != "exec.probe" || rows[0].ProbeProfile != "builder" || rows[0].LockDomain != "" || rows[0].LockState != "" {
		t.Fatalf("rows: %+v", rows)
	}
}
