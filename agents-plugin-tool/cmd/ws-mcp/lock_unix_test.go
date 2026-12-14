//go:build darwin || linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The fixture blocks on stdin or Accept, so each scheduling boundary is an
// explicit event. There are no elapsed-time assumptions about a blocked child.
func TestLockPayloadFixture(t *testing.T) {
	mode := os.Getenv("LOCK_TEST_MODE")
	if mode == "" {
		return
	}
	if mode == "grandchild" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(81)
		}
		fmt.Printf("CHILD %d\n", os.Getpid())
		_, _ = listener.Accept()
		os.Exit(82)
	}
	for _, raw := range strings.Fields(os.Getenv("LOCK_TEST_DEAD_PIDS")) {
		pid, _ := strconv.Atoi(raw)
		if lockPIDAlive(pid) {
			fmt.Fprintln(os.Stderr, "prior domain member still alive:", pid)
			os.Exit(83)
		}
	}
	sentinel := os.Getenv("LOCK_TEST_SENTINEL")
	if sentinel != "" {
		f, err := os.OpenFile(sentinel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "OVERLAP", err)
			os.Exit(84)
		}
		_ = f.Close()
	}
	if mode == "tree" {
		child := exec.Command(os.Args[0], "-test.run=^TestLockPayloadFixture$")
		child.Env = append(os.Environ(), "LOCK_TEST_MODE=grandchild")
		child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		output, err := child.StdoutPipe()
		if err != nil {
			os.Exit(85)
		}
		child.Stderr = os.Stderr
		if child.Start() != nil {
			os.Exit(86)
		}
		line, err := bufio.NewReader(output).ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "CHILD ") {
			os.Exit(87)
		}
		fmt.Printf("PIDS %d %d\n", os.Getpid(), child.Process.Pid)
		// Deliberately do not Wait: the controller must reap this backgrounded
		// descendant even after the payload exits normally.
	} else {
		fmt.Printf("ENTER %d\n", os.Getpid())
	}
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		os.Exit(88)
	}
	if sentinel != "" {
		_ = os.Remove(sentinel)
	}
	os.Exit(0)
}

// ps distinguishes a non-executing zombie from a live PID on both test hosts.
func lockPIDAlive(pid int) bool {
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	state := strings.TrimSpace(string(out))
	return err == nil && state != "" && !strings.HasPrefix(state, "Z")
}

type nativeLockProcess struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	lines  chan string
	done   chan struct{}
	stderr bytes.Buffer
	err    error
	domain string
}

func startNativeLock(t *testing.T, bin, root, profile, lane, mode, sentinel string, extraEnv ...string) *nativeLockProcess {
	t.Helper()
	return startNativeLockWithFlags(t, bin, root, profile, lane, mode, sentinel, nil, extraEnv...)
}

func startNativeLockWithFlags(t *testing.T, bin, root, profile, lane, mode, sentinel string, extraFlags []string, extraEnv ...string) *nativeLockProcess {
	t.Helper()
	p := &nativeLockProcess{domain: uuid.NewString(), lines: make(chan string, 8), done: make(chan struct{})}
	args := []string{"lock", "--lane", lane, "--eta", "15m", "--domain", p.domain, "--lock-root", root, "--profile-file", profile}
	args = append(args, extraFlags...)
	args = append(args, "--", os.Args[0], "-test.run=^TestLockPayloadFixture$")
	p.cmd = exec.Command(bin, args...)
	p.cmd.Env = append(lockTestEnv(t, os.Environ()), "LOCK_TEST_MODE="+mode, "LOCK_TEST_SENTINEL="+sentinel)
	p.cmd.Env = append(p.cmd.Env, extraEnv...)
	var err error
	p.input, err = p.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.cmd.Stderr = &p.stderr
	if err = p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			p.lines <- scanner.Text()
		}
		close(p.lines)
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		_ = p.input.Close()
		select {
		case <-p.done:
			return
		default:
		}
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			// A failed controller still leaves an identity-verified domain for explicit
			// cleanup; never kill by a process-name pattern.
			l, err := wslock.New(filepath.Join(root, lane), wslock.Options{})
			if err == nil {
				ctx, cancel := context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))
				_ = l.Fence(ctx, p.domain)
				cancel()
				_ = l.Close()
			}
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	})
	return p
}
func (p *nativeLockProcess) line(t *testing.T, prefix string) string {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case line, ok := <-p.lines:
		if !ok {
			wstestutil.WaitSignal(t, "controller exited", p.done)
			t.Fatalf("missing %s: %v stderr=%s", prefix, p.err, p.stderr.String())
		}
		if !strings.HasPrefix(line, prefix) {
			t.Fatalf("want %s, got %q", prefix, line)
		}
		return line
	case <-timer.C:
		t.Fatalf("waiting for %s", prefix)
	}
	return ""
}
func (p *nativeLockProcess) release(t *testing.T) {
	t.Helper()
	if _, err := fmt.Fprintln(p.input, "release"); err != nil {
		t.Fatal(err)
	}
}
func (p *nativeLockProcess) wait(t *testing.T, code int) {
	t.Helper()
	wstestutil.WaitSignal(t, "native lock completion", p.done)
	got := 0
	if p.err != nil {
		exited, ok := p.err.(*exec.ExitError)
		if !ok {
			t.Fatal(p.err)
		}
		got = exited.ExitCode()
	}
	if got != code {
		t.Fatalf("exit=%d want=%d stderr=%s", got, code, p.stderr.String())
	}
}
func lockObserver(t *testing.T, root, lane string) *wslock.Lock {
	t.Helper()
	dir, err := wslock.LaneDir(root, lane)
	if err != nil {
		t.Fatal(err)
	}
	l, err := wslock.New(dir, wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}
func waitLockAttempt(t *testing.T, l *wslock.Lock, id, phase string, position int) wslock.Identity {
	t.Helper()
	var identity wslock.Identity
	wstestutil.Wait(t, "lock attempt "+id+" "+phase, func() (bool, string) {
		snapshot, err := l.Snapshot(context.Background())
		if err != nil {
			return false, err.Error()
		}
		for _, a := range snapshot.Attempts {
			if a.ID == id && a.Phase == phase && (position == 0 || a.Position == position) {
				identity = a.Identity
				return true, fmt.Sprint(a)
			}
		}
		return false, fmt.Sprint(snapshot.Attempts)
	})
	return identity
}
func waitLockAbsent(t *testing.T, l *wslock.Lock, id string) {
	t.Helper()
	wstestutil.Wait(t, "lock entry removed", func() (bool, string) {
		snapshot, err := l.Snapshot(context.Background())
		if err != nil {
			return false, err.Error()
		}
		for _, a := range snapshot.Attempts {
			if a.ID == id {
				return false, fmt.Sprint(a)
			}
		}
		return true, "absent"
	})
}

func TestNativeLockControllers(t *testing.T) {
	bin := buildDashboardTestBin(t, "")
	t.Run("no-daemon-stdio-exit-and-stdin", func(t *testing.T) {
		root := t.TempDir()
		domain := uuid.NewString()
		cmd := exec.Command(bin, "lock", "--domain", domain, "--lock-root", root, "--profile-file", filepath.Join(root, "absent"), "--", "sh", "-c", "cat; printf error >&2; exit 17")
		cmd.Stdin = strings.NewReader("untouched stdin\n")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		exited, ok := err.(*exec.ExitError)
		if !ok || exited.ExitCode() != 17 || stdout.String() != "untouched stdin\n" || stderr.String() != "error"+wslock.FormatResult(domain, wslock.OutcomeFail, 17, nil) {
			t.Fatalf("err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
		}
		for _, args := range [][]string{
			{"--lane", "../escape", "--", "true"},
			{"--eta", "bad", "--", "true"},
			{"--priority", "invalid", "--", "true"},
			{"--domain", "bad", "--", "true"},
			{"--unknown", "--", "true"},
			{"--"},
			{"--lock-root", bin, "--", "true"},
		} {
			cmd := exec.Command(bin, append([]string{"lock"}, args...)...)
			out, err := cmd.CombinedOutput()
			exited, ok := err.(*exec.ExitError)
			if !ok || exited.ExitCode() != 2 || (strings.Count(string(out), "\n") < 1 || strings.Count(string(out), "\n") > 2) {
				t.Fatalf("args=%v err=%v out=%s", args, err, out)
			}
		}
		// A missing separator prints the usage line plus the public flag list.
		helpOut, helpErr := exec.Command(bin, "lock", "true").CombinedOutput()
		if exited, ok := helpErr.(*exec.ExitError); !ok || exited.ExitCode() != 2 || !strings.Contains(string(helpOut), "usage: lock [options] -- PROGRAM [ARGS...]") || !strings.Contains(string(helpOut), "-profile-file") {
			t.Fatalf("missing separator: err=%v out=%s", helpErr, helpOut)
		}
		// Signal exit inside the payload is passed through by the supervisor.
		cmd = exec.Command(bin, "lock", "--lock-root", root, "--profile-file", filepath.Join(root, "absent"), "--", "sh", "-c", "kill -TERM $$")
		if err := cmd.Run(); err == nil || err.(*exec.ExitError).ExitCode() != 143 {
			t.Fatal(err)
		}
	})
	t.Run("exclusive-fifo-despite-profile", func(t *testing.T) {
		root := t.TempDir()
		profile := filepath.Join(root, "profile.json")
		if err := os.WriteFile(profile, []byte(`{"lanes":{"default":{"max_concurrent":2,"max_cores":4}}}`), 0600); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(root, "critical")
		l := lockObserver(t, root, "default")
		first := startNativeLockWithFlags(t, bin, root, profile, "default", "hold", sentinel, []string{"--exclusive"})
		first.line(t, "ENTER ")
		second := startNativeLockWithFlags(t, bin, root, profile, "default", "hold", sentinel, []string{"--exclusive"})
		waitLockAttempt(t, l, second.domain, "waiting", 1)
		third := startNativeLockWithFlags(t, bin, root, profile, "default", "hold", sentinel, []string{"--exclusive"})
		waitLockAttempt(t, l, third.domain, "waiting", 2)
		first.release(t)
		first.wait(t, 0)
		second.line(t, "ENTER ")
		// The sentinel plus both queue positions establish contention and FIFO.
		second.release(t)
		second.wait(t, 0)
		third.line(t, "ENTER ")
		third.release(t)
		third.wait(t, 0)
		for _, p := range []*nativeLockProcess{first, second, third} {
			if !strings.Contains(p.stderr.String(), "ws-mcp lock: notice:") {
				t.Fatal("missing reserved-control notice", p.stderr.String())
			}
		}
	})
	t.Run("different-lanes-rendezvous", func(t *testing.T) {
		root := t.TempDir()
		profile := filepath.Join(root, "profile.json")
		if err := os.WriteFile(profile, []byte(`{"lanes":{"a":{"max_concurrent":2,"max_cores":4},"b":{"max_concurrent":2,"max_cores":4}}}`), 0600); err != nil {
			t.Fatal(err)
		}
		a := startNativeLock(t, bin, root, profile, "a", "hold", "")
		a.line(t, "ENTER ")
		b := startNativeLock(t, bin, root, profile, "b", "hold", "")
		b.line(t, "ENTER ")
		// Both payloads reached their held boundary before either is released.
		a.release(t)
		b.release(t)
		a.wait(t, 0)
		b.wait(t, 0)
		for _, p := range []*nativeLockProcess{a, b} {
			if !strings.Contains(p.stderr.String(), "notice:") {
				t.Fatal("missing reserved-control notice")
			}
		}
	})
	t.Run("stop-queued-withdraws-without-payload", func(t *testing.T) {
		root := t.TempDir()
		profile := filepath.Join(root, "absent")
		l := lockObserver(t, root, "default")
		first := startNativeLock(t, bin, root, profile, "default", "hold", "")
		first.line(t, "ENTER ")
		queued := startNativeLock(t, bin, root, profile, "default", "hold", filepath.Join(root, "never"))
		identity := waitLockAttempt(t, l, queued.domain, "waiting", 1)
		if err := queued.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		queued.wait(t, 143)
		waitLockAbsent(t, l, queued.domain)
		if _, err := os.Stat(filepath.Join(root, "never")); !os.IsNotExist(err) {
			t.Fatal("queued payload ran", err)
		}
		if line, ok := <-queued.lines; ok {
			t.Fatal("queued payload output", line)
		}
		d, err := wslock.OpenDomain(identity)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if empty, err := d.Empty(); err != nil || !empty {
			t.Fatal("queued domain", empty, err)
		}
		waitLockAttempt(t, l, first.domain, "held", 0)
		first.release(t)
		first.wait(t, 0)
	})
	for _, stop := range []bool{true, false} {
		name := "normal-exit-reaps-grandchild"
		if stop {
			name = "stop-running-reaps-payload-and-grandchild"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			profile := filepath.Join(root, "absent")
			l := lockObserver(t, root, "default")
			first := startNativeLock(t, bin, root, profile, "default", "tree", "")
			fields := strings.Fields(first.line(t, "PIDS "))
			pids := strings.Join(fields[1:], " ")
			for _, raw := range fields[1:] {
				pid, _ := strconv.Atoi(raw)
				if !lockPIDAlive(pid) {
					t.Fatal("fixture PID was not alive", pid)
				}
			}
			identity := waitLockAttempt(t, l, first.domain, "held", 0)
			d, err := wslock.OpenDomain(identity)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			next := startNativeLock(t, bin, root, profile, "default", "hold", "", "LOCK_TEST_DEAD_PIDS="+pids)
			waitLockAttempt(t, l, next.domain, "waiting", 1)
			code := 0
			if stop {
				code = 143
				if err := first.cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
			} else {
				first.release(t)
			}
			first.wait(t, code)
			next.line(t, "ENTER ")
			if empty, err := d.Empty(); err != nil || !empty {
				t.Fatal("domain not empty before handoff", empty, err)
			}
			for _, raw := range fields[1:] {
				pid, _ := strconv.Atoi(raw)
				if lockPIDAlive(pid) {
					t.Fatal("PID survived fence", pid)
				}
			}
			waitLockAbsent(t, l, first.domain)
			next.release(t)
			next.wait(t, 0)
		})
	}
	t.Run("sentinel-home-isolation", func(t *testing.T) {
		var mu sync.Mutex
		posts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				mu.Lock()
				posts++
				mu.Unlock()
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()
		_, rawPort, err := net.SplitHostPort(server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		port, err := strconv.Atoi(rawPort)
		if err != nil {
			t.Fatal(err)
		}
		home := t.TempDir()
		dir, err := wsdashboard.Dir(filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(wsdashboard.Endpoint{Port: port, Token: "sentinel-secret"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		root := t.TempDir()
		// Clear the explicit cache override so discovery must use the fixture's
		// isolated HOME rather than the ambient sentinel HOME.
		p := startNativeLock(t, bin, root, filepath.Join(root, "absent"), "default", "hold", "", "WS_CACHE_HOME=")
		p.line(t, "ENTER ")
		p.release(t)
		p.wait(t, 0)
		// Controller completion joins wake delivery before the negative check.
		mu.Lock()
		got := posts
		mu.Unlock()
		if got != 0 {
			t.Fatalf("sentinel HOME received %d wake posts", got)
		}
	})
	t.Run("wake-transitions-and-unreachable", func(t *testing.T) {
		var mu sync.Mutex
		var bodies []wsdashboard.LockWakeBody
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != wsdashboard.LockWakePath || r.Header.Get("Authorization") != "Bearer lock-secret" || r.Header.Get("Origin") != "" {
				t.Errorf("unexpected wake %s %v", r.URL.Path, r.Header)
			}
			var body wsdashboard.LockWakeBody
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			bodies = append(bodies, body)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()
		_, rawPort, _ := net.SplitHostPort(server.Listener.Addr().String())
		port, _ := strconv.Atoi(rawPort)
		cache := t.TempDir()
		dir, err := wsdashboard.Dir(cache)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(wsdashboard.Endpoint{Port: port, Token: "lock-secret"})
		if err = os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		p := startNativeLock(t, bin, root, filepath.Join(root, "absent"), "default", "hold", "", "WS_CACHE_HOME="+cache)
		p.line(t, "ENTER ")
		p.release(t)
		p.wait(t, 0)
		mu.Lock()
		got := append([]wsdashboard.LockWakeBody(nil), bodies...)
		mu.Unlock()
		if len(got) != 3 {
			t.Fatalf("wakes=%+v", got)
		}
		for i, event := range []string{"waiting", "acquired", "released"} {
			if got[i].Event != event || got[i].Domain != p.domain || got[i].Lane != "default" || got[i].ETA != "15m" || got[i].PID <= 0 {
				t.Fatalf("wake %d: %+v", i, got[i])
			}
		}
		server.Close()
		// The retained endpoint now names an unreachable daemon.
		domain := uuid.NewString()
		cmd := exec.Command(bin, "lock", "--domain", domain, "--lock-root", root, "--profile-file", filepath.Join(root, "absent"), "--", "sh", "-c", "exit 19")
		cmd.Env = append(lockTestEnv(t, os.Environ()), "WS_CACHE_HOME="+cache)
		out, err := cmd.CombinedOutput()
		if err == nil || err.(*exec.ExitError).ExitCode() != 19 || string(out) != wslock.FormatResult(domain, wslock.OutcomeFail, 19, nil) {
			t.Fatalf("err=%v out=%s", err, out)
		}
	})
}
