package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstracker"
	"github.com/kang-sw/devenv/internal/wstrackerhost"
)

// workerExecSecret marks every synthetic credential, so a check can look for
// one anywhere without printing an environment.
const workerExecSecret = "synthetic-live-"

const workerExecSession = "synthetic-session"

func workerExecIssued() []string {
	return []string{
		wsharnessenv.WorkerToken + "=" + workerExecSecret + "token",
		wsharnessenv.WorkerEndpoint + "=http://127.0.0.1:1/" + workerExecSecret + "endpoint",
		wsharnessenv.WorkerSessionKey + "=" + workerExecSession,
		wsharnessenv.WorkerMarker + "=1",
	}
}

func workerExecSources() map[string][]string {
	issued := workerExecIssued()
	return map[string][]string{"issued": issued, "session key only": issued[2:3], "marker only": issued[3:]}
}

func workerExecMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		out[name] = value
	}
	return out
}

// checkWorkerExecEnv checks a worker's exec environment. Failures name
// variables, never values. The last check is the v0.56.2 runner grant
// (hosted_cli.go, proxy.go): any ws-mcp without a token got the lead's runner.
func checkWorkerExecEnv(t *testing.T, consumer string, env map[string]string) {
	t.Helper()
	for name, want := range map[string]string{wsharnessenv.WorkerToken: wsharnessenv.WorkerTokenSentinel, wsharnessenv.WorkerEndpoint: "", wsharnessenv.WorkerMarker: "1"} {
		if got, set := env[name]; !set || got != want {
			t.Errorf("%s: %s: set=%v, not the scrubbed value", consumer, name, set)
		}
	}
	for name, value := range env {
		if strings.Contains(value, workerExecSecret) {
			t.Errorf("%s: %s holds a credential", consumer, name)
		}
	}
	if strings.TrimSpace(env[wsharnessenv.WorkerToken]) == "" {
		t.Errorf("%s: a v0.56.2 daemon would grant the lead runner", consumer)
	}
}

// TestWorkerExecServerEnvironment covers every environment the server hands
// out, method values included, and the raw reads that stay as they were.
func TestWorkerExecServerEnvironment(t *testing.T) {
	consumers := func(t *testing.T, s *Server) map[string][]string {
		rationale, ok := s.rationaleGitRunner().(wsgit.ExecRunner)
		if !ok {
			t.Fatal("rationale runner is not the exec runner")
		}
		return map[string][]string{
			"Environ": s.Environ(), "git": s.gitRunner().Environ(), "git client": s.gitClient().Runner.(wsgit.ExecRunner).Environ(),
			"rationale": rationale.Environ(), "config": s.configOptions().Env, "state": s.stateOptions().Env,
			"legacy exec store": s.execStore().State.Env, "mailbox": s.mailboxPaths().State.Env,
		}
	}
	for source, identity := range workerExecSources() {
		t.Run(source, func(t *testing.T) {
			raw := parallelTestEnv(t, identity...)
			s := &Server{env: newProcEnv(raw)}
			for consumer, env := range consumers(t, s) {
				checkWorkerExecEnv(t, consumer, workerExecMap(env))
			}
			for _, kv := range identity {
				if name, value, _ := strings.Cut(kv, "="); s.getenv(name) != value || s.Getenv(name) != value {
					t.Errorf("getenv(%s) is not the raw value", name)
				}
			}
			if !slices.Equal(s.env.list, raw) {
				t.Error("the connection's snapshot changed")
			}
		})
	}
	t.Run("process environment", func(t *testing.T) {
		for _, kv := range workerExecIssued() {
			name, value, _ := strings.Cut(kv, "=")
			t.Setenv(name, value)
		}
		s := &Server{}
		checkWorkerExecEnv(t, "Environ", workerExecMap(s.Environ()))
		if s.getenv(wsharnessenv.WorkerToken) != workerExecSecret+"token" {
			t.Error("getenv is not the raw value")
		}
	})
	t.Run("lead", func(t *testing.T) {
		raw := parallelTestEnv(t, "PATH=/usr/bin:/bin", "KEEP=1")
		for consumer, env := range consumers(t, &Server{env: newProcEnv(raw)}) {
			got := workerExecMap(env)
			delete(got, "PATH") // Darwin may extend it.
			want := workerExecMap(raw)
			delete(want, "PATH")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: a lead's environment changed", consumer)
			}
		}
	})
}

// workerExecShim puts a git first on PATH that logs one line per run, naming
// what is wrong with its environment, and then runs the real git.
func workerExecShim(t *testing.T) (path string, runs func() []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the git shim is a POSIX shell script")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir, log := t.TempDir(), filepath.Join(t.TempDir(), "runs")
	script := fmt.Sprintf(`#!/bin/sh
bad=
[ "$%s" = %s ] || bad="$bad token"
[ -z "$%s" ] || bad="$bad endpoint"
[ "$%s" = 1 ] || bad="$bad marker"
case "$(env)" in *%s*) bad="$bad credential";; esac
echo "run$bad" >>'%s'
[ "$1" = worker-exec-probe ] && exit 0
exec '%s' "$@"
`, wsharnessenv.WorkerToken, wsharnessenv.WorkerTokenSentinel, wsharnessenv.WorkerEndpoint, wsharnessenv.WorkerMarker, workerExecSecret, log, realGit)
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir + string(os.PathListSeparator) + os.Getenv("PATH"), func() []string {
		t.Helper()
		body, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		_ = os.Remove(log)
		return strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	}
}

// TestWorkerExecSubprocesses runs the consumers' real subprocesses for a
// worker holding issued credentials.
func TestWorkerExecSubprocesses(t *testing.T) {
	path, runs := workerExecShim(t)
	setupMailboxTestEnv(t)
	root := profileWorktreeFixture(t)
	hooks := map[string]any{}
	for _, point := range []string{worktreeHookPostProvision, worktreeHookPostAcquire, worktreeHookPreRelease} {
		hooks[point] = []map[string]any{hook([]string{"git", "worker-exec-probe"})}
	}
	config, err := json.Marshal(map[string]any{"structured_overrides": map[string]any{"worktree.profile.probe": map[string]any{"hooks": hooks}}})
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, root, ".ws-workflow/config.json", string(config))
	global, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if config, err = json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{wsconfig.ItemAgentGitSearchRoots: root}}); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(global), filepath.Base(global), string(config))
	env := append(workerExecIssued(), "PATH="+path)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", WorktreeChildren: &fakeWorktreeChildren{}, Env: parallelTestEnv(t, env...)})
	defer s.Close()
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	branch := headBranch(t, root)
	check := func(consumer string, atLeast int) {
		t.Helper()
		got := runs()
		if len(got) < atLeast || got[0] == "" {
			t.Errorf("%s: started no git", consumer)
		}
		for _, run := range got {
			if run != "run" && run != "" {
				t.Errorf("%s: wrong environment:%s", consumer, strings.TrimPrefix(run, "run"))
				break
			}
		}
	}
	// code.symbols needs a hosted conversation.
	s.conversation, s.execCutover = "synthetic", "codex"
	_ = runs()
	ctx := context.Background()
	if _, err := s.openTicketIndex(ctx, root); err != nil {
		t.Fatalf("ticket index: %v", err)
	}
	check("ticket index", 1)
	host, err := s.trackerHost()
	if err != nil {
		t.Fatalf("tracker host: %v", err)
	}
	if _, err := host.Register(ctx, wstrackerhost.RegisterRequest{ID: "team", Member: "ada", Profile: &wstracker.Profile{Given: "Ada"}}); err != nil {
		t.Fatalf("tracker store: %v", err)
	}
	check("tracker", 1)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"git.status", nil},
		{"git.log", nil},
		{"git.merge_plan", map[string]any{"branches": []string{branch}, "target": branch}},
		{"rationale.query", map[string]any{"query": "app"}},
		{"code.symbols", map[string]any{"pattern": "app"}},
	} {
		if text, bad := callExecTool(t, s, key, tc.tool, tc.args); bad {
			t.Errorf("%s: %s", tc.tool, text)
		}
		check(tc.tool, 1)
	}
	// Only an explicit allowlist offers git.search.
	search := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: parallelTestEnv(t, append(env, envAllowedTools+"="+gitSearchTool)...)})
	defer search.Close()
	searchKey, err := search.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if text, bad := callExecTool(t, search, searchKey, gitSearchTool, map[string]any{"repo": root, "command": "log"}); bad {
		t.Errorf("git.search: %s", text)
	}
	check(gitSearchTool, 1)
	out := keyedCall(t, s, 2, key, "worktree.acquire", map[string]any{"base": branch, "profile": "probe", "target_branch": "impl/worker-exec-env", "format": "json"})
	if toolIsError(t, out) || strings.Count(toolText(t, out), "worker-exec-probe") != 2 {
		t.Fatalf("acquire: %s", toolText(t, out))
	}
	check("worktree.acquire with hooks", 3)
	var acquired worktreeAcquireResult
	if err := json.Unmarshal([]byte(toolText(t, out)), &acquired); err != nil {
		t.Fatal(err)
	}
	if out = keyedCall(t, s, 3, key, "worktree.release", map[string]any{"path": acquired.Path}); toolIsError(t, out) || !strings.Contains(toolText(t, out), "worker-exec-probe") {
		t.Fatalf("release: %s", toolText(t, out))
	}
	check("worktree.release with hooks", 2)

	// The file-backed store, used without a daemon.
	for _, args := range []map[string]any{
		{"cmd": "git", "args": []string{"worker-exec-probe"}},
		{"command": "git worker-exec-probe"},
	} {
		tool := "exec.spawn"
		if args["command"] != nil {
			tool = "exec.shell"
		}
		args["env"] = map[string]any{wsharnessenv.WorkerToken: "", wsharnessenv.WorkerEndpoint: "", wsharnessenv.WorkerMarker: ""}
		text, bad := callExecTool(t, s, key, tool, args)
		if bad {
			t.Fatalf("%s: %s", tool, text)
		}
		text, bad = callExecTool(t, s, key, "exec.result", map[string]any{"exec_key": lineValue(t, execKeyLine, text), "timeout_seconds": 60})
		if bad {
			t.Fatalf("%s result: %s", tool, text)
		}
		check("file-backed "+tool, 1)
	}
}

// workerExecHolders records what each launch would start and starts nothing.
type workerExecHolders struct {
	mu    sync.Mutex
	specs []wsholder.SpawnSpec
}

var errWorkerExecSpawn = errors.New("synthetic spawn refusal")

func (h *workerExecHolders) LaunchWith(wsholder.LaunchSpec) (string, error) { return "synthetic", nil }

func (h *workerExecHolders) Spawn(_ string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.specs = append(h.specs, spec)
	return wsholder.ChildStatus{}, errWorkerExecSpawn
}
func (h *workerExecHolders) Input(string, []byte, bool) error { return nil }
func (h *workerExecHolders) Stop(string) error                { return nil }
func (h *workerExecHolders) Scan()                            {}
func (h *workerExecHolders) List() wsholder.Listing           { return wsholder.Listing{} }
func (h *workerExecHolders) Replay(string) error              { return nil }

func (h *workerExecHolders) take() []wsholder.SpawnSpec {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.specs
	h.specs = nil
	return out
}

// TestWorkerExecHostedTools drives every hosted launch form through its tool
// and checks what the holder would start.
func TestWorkerExecHostedTools(t *testing.T) {
	setupMailboxTestEnv(t)
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	root := t.TempDir()
	mustWrite(t, root, "README.md", "x\n")
	initGit(t, root)
	state := t.TempDir()
	store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	holders := &workerExecHolders{}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: holders, Store: store, Sessions: &execTestSessions{seen: map[string]bool{}},
		ExitDir: filepath.Join(state, "exits"), Window: time.Hour, LockBinary: "/native/ws-mcp", LockRoot: t.TempDir(), LockProfileFile: filepath.Join(state, "absent.json")})
	if err != nil {
		t.Fatal(err)
	}
	hosted.Start()
	defer hosted.Close()

	const jobTemp = "/synthetic/job-tmp"
	blanks := map[string]any{wsharnessenv.WorkerToken: "", wsharnessenv.WorkerEndpoint: "", wsharnessenv.WorkerMarker: "", "GOTMPDIR": jobTemp}
	sources := workerExecSources()
	sources["lead"] = nil
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		readOnly   bool
	}{
		{"run", "exec.run", map[string]any{"exe": "git", "args": []string{"status"}}, true},
		{"shell", "exec.shell", map[string]any{"cmd": "git status"}, true},
		{"locked exe", "exec.locked", map[string]any{"exe": "git", "args": []string{"status"}, "reason": "test"}, true},
		{"locked cmd", "exec.locked", map[string]any{"cmd": "git status", "reason": "test"}, true},
		{"remote locked", "exec.locked", map[string]any{"exe": "status", "profile": "builder", "reason": "test"}, false},
		{"remote hold", "exec.locked", map[string]any{"exe": "git", "profile": "builder", "mode": "hold", "reason": "test"}, false},
		{"run probe", "exec.run", map[string]any{"exe": "status", "profile": "builder"}, false},
		{"shell probe", "exec.shell", map[string]any{"cmd": "status", "profile": "builder"}, false},
		{"legacy spawn", "exec.spawn", map[string]any{"cmd": "git"}, false},
		{"legacy shell", "exec.shell", map[string]any{"command": "git status"}, false},
	} {
		for source, identity := range sources {
			for _, level := range []wsagent.PermissionLevel{wsagent.PermissionWorkdirWrite, wsagent.PermissionReadOnly} {
				readOnly := level == wsagent.PermissionReadOnly
				if readOnly && !tc.readOnly {
					continue // Refused before a launch.
				}
				t.Run(fmt.Sprintf("%s/%s/%s", tc.name, source, level), func(t *testing.T) {
					s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: "codex", Conversation: "synthetic", ExecCutover: "codex",
						Exec: func() *execjob.Hosted { return hosted }, Env: parallelTestEnv(t, append(slices.Clone(identity), wsagent.EnvPermissionLevel+"="+string(level))...)})
					defer s.Close()
					key, err := s.sessions.mint(root, roleLead, "")
					if err != nil {
						t.Fatal(err)
					}
					args := map[string]any{}
					for name, value := range tc.args {
						args[name] = value
					}
					if !readOnly { // A read-only launch takes no overrides.
						args["env"] = map[string]any{"GOTMPDIR": jobTemp}
						if identity != nil {
							args["env"] = blanks
						}
					}
					text, _ := callExecTool(t, s, key, tc.tool, args)
					specs := holders.take()
					if len(specs) != 1 {
						t.Fatalf("%d spawns, want 1: %s", len(specs), text)
					}
					env := specs[0].Env
					if !readOnly && env["GOTMPDIR"] != jobTemp {
						t.Error("the job's GOTMPDIR was lost")
					}
					if strings.Contains(strings.Join(specs[0].Argv, "\n"), workerExecSecret) || strings.Contains(text, workerExecSecret) {
						t.Error("the arguments or the reply hold a credential")
					}
					if identity != nil {
						checkWorkerExecEnv(t, tc.name, env)
						return
					}
					for _, name := range []string{wsharnessenv.WorkerToken, wsharnessenv.WorkerEndpoint, wsharnessenv.WorkerMarker} {
						if _, set := env[name]; set {
							t.Errorf("a lead's job holds %s", name)
						}
					}
				})
			}
		}
	}
}
