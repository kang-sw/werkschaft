package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDaemonServeEnvironment(t *testing.T) {
	for _, value := range []string{"", "0", "true", "1"} {
		t.Setenv(daemonStartServeEnvironment, value)
		if got := consumeDaemonServeEnvironment(); got != (value == "1") {
			t.Fatalf("value %q = %v", value, got)
		}
		if _, ok := os.LookupEnv(daemonStartServeEnvironment); ok {
			t.Fatal("opt-in leaked")
		}
	}
}

func TestDaemonServeLifetimePredicate(t *testing.T) {
	for _, platform := range []string{"windows", "linux", "darwin"} {
		for _, permission := range []bool{false, true} {
			for _, member := range []bool{false, true} {
				for _, err := range []error{nil, errors.New("query denied")} {
					got := daemonServeLifetimeAllowed(platform, permission, func() (bool, error) { return member, err })
					want := platform != "windows" || permission || (!member && err == nil)
					if got != want {
						t.Fatalf("%s permission=%v member=%v err=%v: %v", platform, permission, member, err, got)
					}
				}
			}
		}
	}
}

// Run in isolation because OS standard handles and cwd belong to the process.
func TestDaemonServeRedirect(t *testing.T) {
	if dir := os.Getenv("WS_TEST_DAEMON_REDIRECT"); dir != "" {
		captured := os.Stderr
		outcome, err := daemonServeRedirect(dir)
		if err != nil {
			panic(err)
		}
		log.SetOutput(os.Stderr)
		fmt.Fprintln(outcome, "outcome")
		outcome.Close()
		fmt.Fprintln(os.Stdout, "discard stdout")
		fmt.Fprintln(os.Stderr, "redirected stderr")
		// POSIX keeps captured fd 2 valid; Windows closes the old pipe handle.
		fmt.Fprintln(captured, "captured stderr")
		log.Print("redirected log")
		os.Exit(0)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonServeRedirect$")
	cmd.Env = append(os.Environ(), "WS_TEST_DAEMON_REDIRECT="+dir)
	reader, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil || line != "outcome\n" {
		t.Fatalf("outcome %q %v", line, err)
	}
	reader.Close()
	stderr.Close()
	if err := waitExit(t, cmd, time.Minute); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log"))
	if err != nil || !strings.Contains(string(raw), "redirected stderr") || !strings.Contains(string(raw), "redirected log") {
		t.Fatalf("log %q: %v", raw, err)
	}
}

type daemonServeResult struct {
	Outcome wsdashboard.Outcome `json:"outcome"`
	Port    int                 `json:"port"`
	PID     int                 `json:"pid"`
	Version string              `json:"version"`
}

func readDaemonServeResult(t *testing.T, reader io.Reader, hash string) daemonServeResult {
	t.Helper()
	type answer struct {
		result daemonServeResult
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		var a answer
		if hash != "" {
			a.err = wsexecidentity.ReadLine(reader, hash)
		}
		if a.err == nil {
			a.err = json.NewDecoder(reader).Decode(&a.result)
		}
		done <- a
	}()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, time.Minute)))
	defer timer.Stop()
	select {
	case a := <-done:
		if a.err != nil {
			t.Fatal(a.err)
		}
		return a.result
	case <-timer.C:
		t.Fatal("daemon outcome not received")
		return daemonServeResult{}
	}
}

func startDaemonServeFixture(t *testing.T, bin string, env []string, args []string, identity bool) (*exec.Cmd, daemonServeResult) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"daemon-start"}, args...)...)
	cmd.Env = env
	var hash string
	if identity {
		var err error
		hash, err = wsexecidentity.Hash(bin)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, wsexecidentity.ExpectedEnvironment+"="+hash)
	}
	daemonServeTestDetach(cmd)
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); output.Close(); stderr.Close() })
	result := readDaemonServeResult(t, output, hash)
	// The caller closes both readers as soon as it gets the outcome.
	output.Close()
	stderr.Close()
	return cmd, result
}

func TestDaemonServeLifecycle(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.55.6")
	for _, optin := range []bool{false, true} {
		t.Run(fmt.Sprint("optin=", optin), func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
			if optin {
				env = append(env, daemonStartServeEnvironment+"=1")
			}
			image := bin
			if optin {
				image = daemonServeTestImage(t, bin, dir)
			}
			cmd, result := startDaemonServeFixture(t, image, env, nil, true)
			if result.Outcome != wsdashboard.OutcomeStarted {
				t.Fatalf("cold result %+v", result)
			}
			if (cmd.Process.Pid == result.PID) != optin {
				t.Fatalf("starter %d, daemon %+v", cmd.Process.Pid, result)
			}
			if !optin {
				if err := waitExit(t, cmd, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			ep, err := wsdashboard.ReadEndpoint(dir)
			if err != nil {
				t.Fatal(err)
			}
			trackDashboardTestDaemon(t, dir, ep)
			if _, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep); err != nil {
				t.Fatal(err)
			}
			lock := flock.New(filepath.Join(dir, "launcher-start.lock"))
			ok, err := lock.TryLock()
			if err != nil || !ok {
				t.Fatalf("serving daemon retained starter lock: %v %v", ok, err)
			}
			lock.Close()
			attached, again := startDaemonServeFixture(t, image, env, nil, true)
			if again.Outcome != wsdashboard.OutcomeRunning || again.PID != result.PID || again.Port != result.Port || again.Version != result.Version {
				t.Fatalf("attach %+v, cold %+v", again, result)
			}
			if err := waitExit(t, attached, time.Minute); err != nil {
				t.Fatal(err)
			}
			replacement, next := startDaemonServeFixture(t, image, env, []string{"--replace"}, true)
			if next.Outcome != wsdashboard.OutcomeReplaced || next.PID == result.PID || ((next.PID == replacement.Process.Pid) != optin) {
				t.Fatalf("replacement %+v, starter %d", next, replacement.Process.Pid)
			}
			if optin {
				if err := waitExit(t, cmd, time.Minute); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := waitExit(t, replacement, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			ep, err = wsdashboard.ReadEndpoint(dir)
			if err != nil {
				t.Fatal(err)
			}
			trackDashboardTestDaemon(t, dir, ep)
			if _, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep); err != nil {
				t.Fatalf("closed caller pipes killed successor: %v", err)
			}
			ok, err = lock.TryLock()
			if err != nil || !ok {
				t.Fatalf("successor retained starter lock: %v %v", ok, err)
			}
			lock.Close()
			if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
				t.Fatal(err)
			}
			if optin {
				if err := waitExit(t, replacement, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			waitDaemonServeEndpointRemoval(t, dir)
		})
	}
}

func TestDaemonServeAdmissionDenied(t *testing.T) {
	if os.Getenv("WS_TEST_DAEMON_ADMISSION") == "1" {
		dir, err := wsdashboard.Dir("")
		if err != nil {
			panic(err)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			panic(err)
		}
		s := &daemonStartServe{ctx: context.Background(), dir: dir}
		admit, err := s.prepare(wsdashboard.DaemonArgs(0, false, 123))
		if err != nil {
			panic(err)
		}
		// Readiness is before lock/endpoint ownership; denial must never publish.
		if _, err := wsdashboard.ReadEndpoint(dir); !os.IsNotExist(err) {
			panic("preflight published endpoint")
		}
		if err := admit(false); err != nil {
			panic(err)
		}
		if code := <-s.done; code != 0 {
			panic(fmt.Sprint(code))
		}
		if _, err := wsdashboard.ReadEndpoint(dir); !os.IsNotExist(err) {
			panic("denied successor published endpoint")
		}
		s.output.Close()
		os.Exit(0)
	}
	env, _ := dashboardTestEnv(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonServeAdmissionDenied$")
	cmd.Env = append(env, "WS_TEST_DAEMON_ADMISSION=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("denied preflight: %v %s", err, out)
	}
}

func TestDaemonServeInheritedStarterLock(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.55.6")
	env, dir := dashboardTestEnv(t)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	inherited := flock.New(filepath.Join(dir, "launcher-start.lock"))
	ok, err := inherited.TryLock()
	if err != nil || !ok {
		t.Fatalf("caller lock: %v %v", ok, err)
	}
	defer inherited.Close()
	env = append(env, daemonStartServeEnvironment+"=1", "WS_MCP_LAUNCHER_START_LOCK_HELD=1", "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
	image := daemonServeTestImage(t, bin, dir)
	cmd, result := startDaemonServeFixture(t, image, env, nil, true)
	if result.PID != cmd.Process.Pid {
		t.Fatalf("starter %d, daemon %+v", cmd.Process.Pid, result)
	}
	// Release caller ownership only after the handoff outcome, as L5b must.
	if err := inherited.Close(); err != nil {
		t.Fatal(err)
	}
	probe := flock.New(filepath.Join(dir, "launcher-start.lock"))
	defer probe.Close()
	ok, err = probe.TryLock()
	if err != nil || !ok {
		t.Fatalf("serving daemon kept starter ownership: %v %v", ok, err)
	}
	probe.Close()
	ep, err := wsdashboard.ReadEndpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	trackDashboardTestDaemon(t, dir, ep)
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
		t.Fatal(err)
	}
	if err := waitExit(t, cmd, time.Minute); err != nil {
		t.Fatal(err)
	}
}

// Shutdown stops HTTP before teardown removes the endpoint. Join that final
// publication event so dashboardTestEnv cleanup cannot send a second shutdown
// to a process whose HTTP server has already stopped.
func waitDaemonServeEndpointRemoval(t *testing.T, dir string) {
	t.Helper()
	wstestutil.Wait(t, "daemon endpoint removed after shutdown", func() (bool, string) {
		_, err := wsdashboard.ReadEndpoint(dir)
		return os.IsNotExist(err), fmt.Sprint(err)
	})
}

// Fixtures prepare the real launch image before starting the opt-in caller;
// production selection itself must never copy or publish to make it eligible.
func daemonServeTestImage(t *testing.T, source, dir string) string {
	t.Helper()
	target := source
	switch runtime.GOOS {
	case "windows":
		target = filepath.Join(dir, "bin", "ws-mcp-dashboard.exe")
	case "darwin":
		target = filepath.Join(dir, "bin", "ws-mcp-dashboard")
	default:
		return source
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, raw, 0700); err != nil {
		t.Fatal(err)
	}
	return target
}

func TestDaemonServeImagePredicate(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			dir := t.TempDir()
			other := filepath.Join(dir, "runtime.exe")
			if err := os.WriteFile(other, []byte("identical bytes"), 0700); err != nil {
				t.Fatal(err)
			}
			target := other
			if platform == "windows" {
				target = filepath.Join(dir, "bin", "ws-mcp-dashboard.exe")
			}
			if platform == "darwin" {
				target = filepath.Join(dir, "bin", "ws-mcp-dashboard")
			}
			if platform != "linux" {
				// Missing target must fall back without creating it.
				if daemonServeImageAllowed(platform, other, dir) {
					t.Fatal("missing launch path allowed")
				}
				if _, err := os.Stat(filepath.Dir(target)); !os.IsNotExist(err) {
					t.Fatalf("selection created launch directory: %v", err)
				}
				if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("identical bytes"), 0700); err != nil {
					t.Fatal(err)
				}
				if daemonServeImageAllowed(platform, other, dir) {
					t.Fatal("different file with same bytes allowed")
				}
			}
			if !daemonServeImageAllowed(platform, target, dir) {
				t.Fatal("own launch image refused")
			}
		})
	}
}

func TestDaemonServeImageFallback(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("Linux launch path is always own executable")
	}
	bin := buildDashboardTestBin(t, "0.55.6")
	env, dir := dashboardTestEnv(t)
	env = append(env, daemonStartServeEnvironment+"=1", "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
	cmd, result := startDaemonServeFixture(t, bin, env, nil, true)
	if result.PID == cmd.Process.Pid || result.Outcome != wsdashboard.OutcomeStarted {
		t.Fatalf("runtime image did not use legacy canonical launch: %+v", result)
	}
	if err := waitExit(t, cmd, time.Minute); err != nil {
		t.Fatal(err)
	}
	ep, err := wsdashboard.ReadEndpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	trackDashboardTestDaemon(t, dir, ep)
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
		t.Fatal(err)
	}
	waitDaemonServeEndpointRemoval(t, dir)
}
