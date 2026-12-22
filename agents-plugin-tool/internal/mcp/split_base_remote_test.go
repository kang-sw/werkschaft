package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	osexec "os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Remaining Phase 2 step 6 coverage for 261221: remote-profile forms and
// exec.locked hold under a proven split session. Hermetic by
// construction -- newLockedMCPFixture's real holder/store dispatch runs,
// but the lock controller is a tiny stand-in binary that only records its
// argv (JSON lines to the file named by SPLITBASE_REMOTE_CAPTURE) and
// exits successfully without opening SSH, mirroring
// TestExecProbeHostedWriteLaunch's `true` stand-in. No network, no real
// remote profile target, and no real lock service are contacted.

var (
	splitBaseRemoteBinOnce sync.Once
	splitBaseRemoteBinPath string
	splitBaseRemoteBinErr  error
)

// splitBaseRemoteStandIn builds the argv-recording controller stand-in
// once per test process. A built binary (not a shell script) keeps the
// fixture portable across Unix and Windows.
func splitBaseRemoteStandIn(t *testing.T) string {
	t.Helper()
	splitBaseRemoteBinOnce.Do(func() {
		dir, err := osMkdirTempSplitBaseRemote()
		if err != nil {
			splitBaseRemoteBinErr = err
			return
		}
		src := "package main\n" +
			"import (\"encoding/json\"; \"os\")\n" +
			"func main() {\n" +
			"p := os.Getenv(\"SPLITBASE_REMOTE_CAPTURE\")\n" +
			"if p == \"\" { return }\n" +
			"f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)\n" +
			"if err != nil { return }\n" +
			"defer f.Close()\n" +
			"b, err := json.Marshal(os.Args)\n" +
			"if err == nil { _, _ = f.Write(append(b, '\\n')) }\n" +
			"}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
			splitBaseRemoteBinErr = err
			return
		}
		bin := filepath.Join(dir, "standin")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		cmd := osexec.Command("go", "build", "-o", bin, filepath.Join(dir, "main.go"))
		cmd.Env = append(os.Environ(), "GO111MODULE=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			splitBaseRemoteBinErr = fmt.Errorf("build stand-in: %v\n%s", err, out)
			return
		}
		splitBaseRemoteBinPath = bin
	})
	if splitBaseRemoteBinErr != nil {
		t.Fatal(splitBaseRemoteBinErr)
	}
	return splitBaseRemoteBinPath
}

func osMkdirTempSplitBaseRemote() (string, error) {
	return os.MkdirTemp("", "splitbase-remote-bin-")
}

// splitBaseRemoteFixture builds the probe-test server shape over a locked
// fixture whose controller is the stand-in, plus a split session key
// (root A, cwd A/sub). The returned capture path collects one JSON argv
// line per controller invocation.
func splitBaseRemoteFixture(t *testing.T) (s *Server, fx *hostedExecFixture, splitKey, root, absSub, capture string) {
	t.Helper()
	fx = newLockedMCPFixture(t, splitBaseRemoteStandIn(t))
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	env := execjob.OverlayEnv(os.Environ(), map[string]string{wsagent.EnvPermissionLevel: "workdir-write"})
	s = NewServerWithOptions(ServerOptions{
		Root: fx.root, Version: "test", Env: env, Harness: "codex",
		Conversation: "lead", ExecCutover: "codex",
		Exec: func() *execjob.Hosted { return fx.hosted },
	})
	t.Cleanup(s.Close)
	root = fx.root
	absSub = filepath.Join(root, "sub")
	if err := os.MkdirAll(absSub, 0o755); err != nil {
		t.Fatal(err)
	}
	splitKey = splitBaseMint(t, s, root, absSub)
	capture = filepath.Join(t.TempDir(), "capture.jsonl")
	return s, fx, splitKey, root, absSub, capture
}

func splitBaseRemoteCaptured(t *testing.T, capture string) [][]string {
	t.Helper()
	data, err := os.ReadFile(capture)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var lines [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var argv []string
		if err := json.Unmarshal([]byte(line), &argv); err != nil {
			t.Fatalf("capture line %q: %v", line, err)
		}
		lines = append(lines, argv)
	}
	return lines
}

func splitBaseRemoteWaitLines(t *testing.T, capture string, want int) [][]string {
	t.Helper()
	var lines [][]string
	wstestutil.Wait(t, "controller stand-in captured "+strconv.Itoa(want)+" invocation(s)", func() (bool, string) {
		lines = splitBaseRemoteCaptured(t, capture)
		return len(lines) >= want, "captured=" + strconv.Itoa(len(lines))
	})
	return lines
}

func splitBaseArgValue(argv []string, flag string) (string, bool) {
	for i, arg := range argv {
		if arg == flag && i+1 < len(argv) {
			return argv[i+1], true
		}
	}
	return "", false
}

func splitBaseRemoteCall(t *testing.T, s *Server, fx *hostedExecFixture, key, capture, tool string, args map[string]any) (string, bool) {
	t.Helper()
	cp := make(map[string]any, len(args)+2)
	for name, value := range args {
		cp[name] = value
	}
	cp["session_key"] = key
	cp["env"] = map[string]string{"SPLITBASE_REMOTE_CAPTURE": capture}
	_ = fx
	return callExecTool(t, s, key, tool, cp)
}

func splitBaseSameDirPath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && filepath.Clean(ra) == filepath.Clean(rb)
}

// Remote-profile exec.shell/exec.run (probe) and exec.locked run under a
// split session with a relative cwd: the guard excludes the proven
// remote form, dispatch resolves the relative cwd under the session
// root, and the controller stand-in receives --cwd sub (the synced
// remote cwd relative path) with the root as --worktree.
func TestSplitBaseRemoteProfileRelativeCwdReachesController(t *testing.T) {
	s, fx, splitKey, root, absSub, capture := splitBaseRemoteFixture(t)
	wantProject := filepath.Base(splitBaseCanonDir(t, root))

	calls := []struct {
		name, tool string
		args       map[string]any
		probe      bool
	}{
		{"exec.shell remote relative", "exec.shell", map[string]any{"profile": "builder", "cmd": "target-only-status", "cwd": "sub"}, true},
		{"exec.run remote relative", "exec.run", map[string]any{"profile": "builder", "exe": "target-only-status", "cwd": "sub"}, true},
		{"exec.locked run remote relative", "exec.locked", map[string]any{"profile": "builder", "exe": "target-only-status", "cwd": "sub", "reason": "split-base remote"}, false},
	}
	for i, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			text, bad := splitBaseRemoteCall(t, s, fx, splitKey, capture, tc.tool, tc.args)
			if bad {
				t.Fatalf("%s refused/failed: %s", tc.tool, text)
			}
			if tc.probe && !strings.Contains(text, "profile: builder") {
				t.Fatalf("%s reply = %q, want profile line", tc.tool, text)
			}
			lines := splitBaseRemoteWaitLines(t, capture, i+1)
			argv := lines[i]
			if len(argv) < 2 || argv[1] != "lock" {
				t.Fatalf("controller argv = %q, want lock invocation", argv)
			}
			if tc.probe {
				if len(argv) < 3 || argv[2] != "probe" {
					t.Fatalf("probe argv = %q, want lock probe", argv)
				}
			}
			profile, _ := splitBaseArgValue(argv, "--profile")
			cwd, _ := splitBaseArgValue(argv, "--cwd")
			worktree, _ := splitBaseArgValue(argv, "--worktree")
			project, _ := splitBaseArgValue(argv, "--project")
			if profile != "builder" || cwd != "sub" || !splitBaseSameDirPath(worktree, root) || project != wantProject {
				t.Fatalf("controller argv = %q, want --profile builder --cwd sub --worktree %s --project %s", argv, root, wantProject)
			}
			// The synced remote cwd the real controller derives from
			// these inputs: <remote_root>/<project>/<rel cwd>.
			if got := path.Join("/build", project, cwd); got != "/build/"+wantProject+"/sub" {
				t.Fatalf("synced remote cwd = %q, want %q", got, "/build/"+wantProject+"/sub")
			}
			joined := strings.Join(argv, " ")
			if !strings.Contains(joined, "target-only-status") {
				t.Fatalf("controller argv %q lacks the payload", argv)
			}
		})
	}

	rows, _ := fx.hosted.List("lead")
	if len(rows) != len(calls) {
		t.Fatalf("hosted rows = %+v, want %d remote launches", rows, len(calls))
	}
	for _, row := range rows {
		if !splitBaseSameDirPath(row.Cwd, absSub) {
			t.Fatalf("row %s cwd = %q, want %q (relative cwd resolved under root)", row.Tool, row.Cwd, absSub)
		}
		switch row.Tool {
		case "exec.shell", "exec.run":
			if row.ProbeProfile != "builder" || row.LockProfile != "" {
				t.Fatalf("probe row = %+v", row)
			}
		case "exec.locked":
			if row.LockProfile != "builder" || row.ProbeID != "" {
				t.Fatalf("locked row = %+v", row)
			}
		}
	}
}

// exec.locked hold executes locally, so it stays guarded: a relative cwd
// is refused pre-handler with no controller invocation and no job row,
// while an absolute local cwd reaches the controller with --hold and the
// same root-relative --cwd mapping.
func TestSplitBaseRemoteHoldAbsoluteReachesControllerAndRelativeRefused(t *testing.T) {
	s, fx, splitKey, root, absSub, capture := splitBaseRemoteFixture(t)

	resp := splitBaseCallTool(t, s, "exec.locked", map[string]any{
		"session_key": splitKey, "exe": "target-only-status",
		"profile": "builder", "mode": "hold", "cwd": "sub",
		"reason": "split-base remote hold",
	})
	assertSplitBaseExactRefusal(t, s, splitKey, resp, "exec.locked", "cwd")
	if got := splitBaseRemoteCaptured(t, capture); len(got) != 0 {
		t.Fatalf("relative hold reached the controller: %q", got)
	}
	if rows, _ := fx.hosted.List("lead"); len(rows) != 0 {
		t.Fatalf("relative hold launched rows: %+v", rows)
	}

	text, bad := splitBaseRemoteCall(t, s, fx, splitKey, capture, "exec.locked", map[string]any{
		// Hold executes locally, so bare names go through local PATH
		// validation; an absolute (slash-bearing) stand-in path bypasses
		// lookup and the fake controller never executes the payload.
		"exe": splitBaseRemoteStandIn(t), "profile": "builder", "mode": "hold",
		"cwd": absSub, "reason": "split-base remote hold",
	})
	if bad {
		t.Fatalf("absolute hold failed: %s", text)
	}
	lines := splitBaseRemoteWaitLines(t, capture, 1)
	argv := lines[0]
	joined := strings.Join(argv, " ")
	cwd, _ := splitBaseArgValue(argv, "--cwd")
	worktree, _ := splitBaseArgValue(argv, "--worktree")
	profile, _ := splitBaseArgValue(argv, "--profile")
	if !strings.Contains(joined, "--hold") || profile != "builder" || cwd != "sub" || !splitBaseSameDirPath(worktree, root) {
		t.Fatalf("hold controller argv = %q, want --hold --profile builder --cwd sub --worktree %s", argv, root)
	}
	rows, _ := fx.hosted.List("lead")
	if len(rows) != 1 || rows[0].LockProfile != "builder" || rows[0].LockMode != "hold" || !splitBaseSameDirPath(rows[0].Cwd, absSub) {
		t.Fatalf("hold rows = %+v, want one builder hold row in %s", rows, absSub)
	}
}
