package execjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsracegroup"
)

func bashRequest(t *testing.T) HostedLaunch {
	path := bashFile(t)
	return HostedLaunch{Tool: "exec.shell", Shell: path, Command: "fi", Argv: []string{path, "-c", "fi"}, Async: true}
}

func TestBashHostedApproval(t *testing.T) {
	for _, mode := range []string{"denied", "revoked", "modern", "read-only", "legacy", "hold", "composer"} {
		t.Run(mode, func(t *testing.T) {
			token := liveValue("bash")
			fx := newLiveHostedFixture(t, liveLookup(token))
			req := bashRequest(t)
			req.StdinOpen = true
			approved := false
			want := "bash -n failed (exit 2): bad ***\n"
			count := 2
			switch mode {
			case "denied", "revoked":
				count = 0
				want = "denied"
			case "composer":
				req.UserApproved = true
				approved = true
			case "read-only":
				req.ReadOnly = true
				req.Argv = []string{req.Shell, "--noprofile", "--norc", "-c", "rewritten"}
			case "legacy":
				req.Legacy = true
				req.StdinOpen = false
				req.Stdin = []byte("payload")
				want = "exec.shell: " + want
			case "hold":
				fx.h.opts.LockBinary = "controller"
				req.Tool = "exec.locked"
				req.Lock = &LockSpec{Profile: "builder", Mode: "hold", TimeoutSet: true}
			}
			fx.sessions.approve = func(context.Context, string, HostedCall) (bool, error) {
				if mode == "composer" {
					t.Fatal("asked for user command approval")
				}
				if mode == "denied" {
					return false, errors.New("denied")
				}
				approved = true
				return false, nil
			}
			if mode == "revoked" {
				fx.sessions.immediate = func(string) (bool, error) { return false, errors.New("denied") }
			}
			var starts int
			fx.h.bash = fakeBash(func(cmd *exec.Cmd) (int, error) {
				starts++
				if !approved || cmd.Stdin != nil || cmd.Path != req.Shell {
					t.Fatal("unapproved or mismatched process")
				}
				if starts == 1 {
					if !slices.Equal(cmd.Args[1:], []string{"--version"}) {
						t.Fatal(cmd.Args)
					}
					fmt.Fprint(cmd.Stdout, "GNU bash, version 3.2.57")
					return 0, nil
				}
				if !slices.Equal(cmd.Args[1:], []string{"--noprofile", "--norc", "-n", "-c", req.Argv[len(req.Argv)-1]}) {
					t.Fatal(cmd.Args)
				}
				fmt.Fprintln(cmd.Stderr, "bad", token)
				return 2, errors.New("exit status 2")
			})
			view, err := fx.launch(context.Background(), nil, req)
			if err == nil || err.Error() != want || starts != count {
				t.Fatalf("view=%+v err=%v starts=%d", view, err, starts)
			}
			jobs, _ := fx.h.List("lead")
			rows, loadErr := fx.store.Load()
			if mode == "revoked" {
				if loadErr != nil || view.State != HostedFailed || view.ID == "" || len(fx.holders.launched) != 0 || len(rows) != 1 || rows[0].State != HostedFailed {
					t.Fatalf("revoked launch = %+v, rows=%v err=%v", view, rows, loadErr)
				}
				return
			}
			if loadErr != nil || view.ID != "" || len(jobs)+len(rows)+len(fx.holders.launched) != 0 {
				t.Fatalf("failure admitted a job: %v %v %v", jobs, rows, loadErr)
			}
		})
	}
}

func TestBashHostedBypass(t *testing.T) {
	for _, mode := range []string{"missing", "run", "probe", "literal argv"} {
		t.Run(mode, func(t *testing.T) {
			fx, _ := newRaceFixture(t)
			fx.h.bash = fakeBash(func(*exec.Cmd) (int, error) { t.Fatal("unexpected local process"); return 0, nil })
			req := bashRequest(t)
			switch mode {
			case "missing":
				req.Legacy = true
				req.Argv[0] = "bash"
				req.Environ = []string{"PATH="}
			case "run":
				req.Lock = &LockSpec{Profile: "builder", TimeoutSet: true}
			case "probe":
				req.Probe = &ProbeSpec{Profile: "builder"}
			case "literal argv":
				req.Shell = ""
				req.Tool = "exec.run"
			}
			v, err := fx.launch(context.Background(), nil, req)
			if mode == "missing" {
				if err == nil || v.ID == "" || v.State != HostedFailed || !strings.Contains(v.Error, "PATH") {
					t.Fatalf("missing shell = %+v %v", v, err)
				}
			} else if err != nil || v.HolderID == "" {
				t.Fatalf("bypass = %+v %v", v, err)
			}
		})
	}
}

func TestBashRace(t *testing.T) {
	for _, mode := range []string{"probe failure", "syntax failure", "late", "lost during approval"} {
		t.Run(mode, func(t *testing.T) {
			fx, clock := newRaceFixture(t)
			winner := mustRaceLaunch(t, fx, "g")
			win := func() {
				grant := startRaceResolve(fx, winner.ID)
				// A sole requester wins immediately. Only the second case
				// has an admitted sibling waiting for approval.
				if mode == "lost during approval" {
					clock.fire(t, 1)
				}
				if got := recvRace(t, "grant", grant); got.err != nil || !got.d.Win {
					t.Fatalf("grant=%+v", got)
				}
			}
			req := bashRequest(t)
			req.Tool = "exec.locked"
			req.Lock = &LockSpec{RaceGroup: "g"}
			starts := 0
			fx.h.bash = fakeBash(func(cmd *exec.Cmd) (int, error) {
				starts++
				if mode == "syntax failure" && cmd.Args[1] == "--version" {
					fmt.Fprint(cmd.Stdout, "GNU bash, version 3.2.57")
					return 0, nil
				}
				return 2, errors.New("exit status 2")
			})
			if mode == "late" {
				win()
			}
			fx.sessions.approve = func(context.Context, string, HostedCall) (bool, error) {
				if mode == "late" {
					t.Fatal("asked to approve late sibling")
				}
				if mode == "lost during approval" {
					win()
				}
				return true, nil
			}
			v, err := fx.launch(context.Background(), nil, req)
			if mode == "late" || mode == "lost during approval" {
				if err != nil || starts != 0 || v.RaceOutcome != wsracegroup.OutcomeLost || v.HolderID != "" {
					t.Fatalf("late: %+v %v starts=%d", v, err, starts)
				}
				return
			}
			if err == nil || v.ID != "" || !strings.Contains(err.Error(), "exit 2") || starts != map[string]int{"probe failure": 1, "syntax failure": 2}[mode] {
				t.Fatalf("failure: %+v %v starts=%d", v, err, starts)
			}
			fx.h.mu.Lock()
			reserved := len(fx.h.race.reserved)
			fx.h.mu.Unlock()
			if reserved != 0 {
				t.Fatalf("%d ids still reserved", reserved)
			}
			mustRaceLaunch(t, fx, "g") // the failed sibling freed its slot
		})
	}
}

func TestBashStoreCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix extensionless bash launch fixture requires POSIX exec semantics")
	}
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	token := liveValue("stderr")
	st := Store{LiveTokens: liveLookup(token)}
	path := bashFile(t)
	opts := LaunchOptions{Root: root, ShellMode: true, Shell: path, Command: "fi", Stdin: "payload"}
	for _, mode := range []string{"version", "syntax", "signal", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			g := fakeBash(func(cmd *exec.Cmd) (int, error) {
				if cmd.Stdin != nil || cmd.Path != path {
					t.Fatal("unexpected input or path")
				}
				if mode != "version" && cmd.Args[1] == "--version" {
					fmt.Fprint(cmd.Stdout, "GNU bash, version 3.2.57")
					return 0, nil
				}
				if mode == "signal" {
					return -1, errors.New("signal: killed")
				}
				if mode == "timeout" {
					return -1, context.DeadlineExceeded
				}
				fmt.Fprintln(cmd.Stderr, "bad", token)
				return 2, errors.New("exit status 2")
			})
			res, err := st.launch(opts, g)
			want := map[string]string{"version": "--version failed (exit 2): bad ***\n", "syntax": "-n failed (exit 2): bad ***\n", "signal": "-n: signal: killed", "timeout": "-n timed out: context deadline exceeded"}[mode]
			if res.ExecKey != "" || err == nil || err.Error() != "exec.shell: bash "+want {
				t.Fatalf("result=%+v err=%v", res, err)
			}
			dir, err := st.jobDir(root, "exec-12345678")
			if err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(filepath.Dir(dir))
			if err != nil || len(entries) != 0 {
				t.Fatalf("remaining job directories: %v, %v", entries, err)
			}
		})
	}
}
