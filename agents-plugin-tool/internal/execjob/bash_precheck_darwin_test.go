package execjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBashDarwinIntegration(t *testing.T) {
	const bin = "/bin/bash"
	env := []string{"PATH=/bin:/usr/bin", "LC_ALL=C"}
	direct := func(args ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}
	code, version := direct("--version")
	major, err := bashMajor(version)
	if code != 0 || err != nil {
		t.Fatalf("version=%q code=%d err=%v", version, code, err)
	}
	if major >= 4 {
		t.Skip("system Bash no longer requires the guard")
	}
	t.Log(firstLine(version))
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	for _, line := range bashBrokenLines {
		script := bashTrap + line
		raw, rawText := direct("-c", script)
		check, diagnostic := direct("--noprofile", "--norc", "-n", "-c", script)
		if raw != 0 || rawText == "" || check != 2 || diagnostic == "" {
			t.Fatalf("%q: -c=%d %q, -n=%d %q", line, raw, rawText, check, diagnostic)
		}
		req, err := ShellLaunch("lead", "exec.shell", fx.exitDir, "", script, env, nil)
		if err != nil || req.Shell != bin {
			t.Fatalf("selected %q: %v", req.Shell, err)
		}
		req.Async = true
		v, err := fx.launch(context.Background(), nil, req)
		if v.ID != "" || err == nil || err.Error() != "bash -n failed (exit 2): "+diagnostic {
			t.Fatalf("%q: id=%q err=%v want diagnostic %q", line, v.ID, err, diagnostic)
		}
		t.Logf("%q direct=%d precheck=%d stderr identical, no job", line, raw, check)
	}
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	for script, want := range map[string]string{
		"echo start\ncat <<'END'\n$literal\nEND\n": "start\n$literal\n",
		"shopt -s extglob\necho @(a|b)\n":          "@(a|b)\n",
	} {
		res, err := Launch(LaunchOptions{Root: root, ShellMode: true, Shell: "bash", Command: script, Environ: env})
		if err != nil {
			t.Fatal(err)
		}
		res = waitLaunchTerminal(t, root, res)
		if res.Status != stateSucceeded || res.Stdout != want {
			t.Fatalf("valid script %q: %+v", script, res)
		}
	}
	broken := filepath.Join(root, "broken")
	if err := os.WriteFile(broken, []byte("fi\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := localBash.check(context.Background(), []string{bin, "-c", "echo hi"}, root, append(env, "BASH_ENV="+broken), nil); err != nil {
		t.Fatal(err)
	}
	t.Log("valid heredoc and extglob executed, broken BASH_ENV isolated")
}

func TestBashDarwinCancellation(t *testing.T) {
	for _, mode := range []string{"timeout", "signal", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			path := bashFile(t)
			body := "exec /bin/sleep 30"
			if mode == "signal" {
				body = "kill -TERM $$"
			}
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			g := &bashGuard{goos: "darwin", start: startBashCheck}
			if mode == "cancel" {
				g.start = func(cmd *exec.Cmd) (bashWait, error) {
					wait, err := startBashCheck(cmd)
					cancel()
					return wait, err
				}
			}
			script := "true"
			if mode == "timeout" {
				// Exercise the production 500 ms version deadline.
				_, err := g.run(ctx, nil, path, t.TempDir(), []string{}, nil)
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "--version timed out") {
					t.Fatalf("probe timeout: %v", err)
				}
				return
			}
			_, err := g.run(ctx, nil, path, t.TempDir(), []string{}, &script)
			if mode == "cancel" && !errors.Is(err, context.Canceled) || mode == "signal" && (err == nil || !strings.Contains(err.Error(), "signal: terminated")) {
				t.Fatalf("%s: %v", mode, err)
			}
		})
	}
}

func TestBashDarwinWrapperExit(t *testing.T) {
	// The wrapper exits before its child closes the diagnostic pipe.
	// Cmd.Wait stops the context watcher as soon as it reaps the wrapper.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "/bin/sleep 300 & exit 0")
	cmd.Env = []string{}
	cmd.Stderr = &bashOutput{}
	wait, err := startBashCheck(cmd)
	if err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	defer func() {
		if t.Failed() {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
	}()
	if _, err := wait(); !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("wrapper wait: %v", err)
	}
	wstestutil.Wait(t, "wrapper process group gone", func() (bool, string) {
		err := syscall.Kill(-pgid, 0)
		return err == syscall.ESRCH, fmt.Sprintf("pgid=%d probe=%v", pgid, err)
	})
}

func TestBashDarwinStorePath(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "bash")
	script := "#!/bin/sh\necho selected\n"
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	opts := LaunchOptions{Root: root, ShellMode: true, Shell: "bash", Command: "fi", Env: map[string]string{"PATH": dir}}
	// Assert the probe and actual launch select the same PATH override.
	// Keep the new wrapper's first OS launch outside the 500 ms deadline.
	probes := 0
	guard := fakeBash(func(cmd *exec.Cmd) (int, error) {
		probes++
		if cmd.Path != path || len(cmd.Args) != 2 || cmd.Args[1] != "--version" {
			t.Fatalf("wrong probe: %q", cmd.Args)
		}
		fmt.Fprintln(cmd.Stdout, "GNU bash, version 5.2.37")
		return 0, nil
	})
	res, err := (Store{}).launch(opts, guard)
	if err != nil {
		t.Fatal(err)
	}
	if got := waitLaunchTerminal(t, root, res); probes != 1 || got.Status != stateSucceeded || got.Stdout != "selected\n" {
		t.Fatalf("wrong shell: %+v", got)
	}
	opts.Env["PATH"] = t.TempDir()
	res, err = (Store{}).launch(opts, guard)
	if probes != 1 || err != nil || res.Status != stateFailed || res.ExecKey == "" {
		t.Fatalf("missing bash record: %+v, %v", res, err)
	}
}
