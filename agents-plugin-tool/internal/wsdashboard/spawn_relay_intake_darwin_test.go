//go:build darwin

package wsdashboard

// AcceptDashboardRelay over real inherited descriptors: the test binary
// re-executes itself as a helper with a socketpair end at fd 3 and an
// exit-notify pipe writer at fd 4, exactly as the relay passes them.
// The helper installs a synthetic cutover backend (no real process
// table), so only descriptor plumbing is real.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const relayIntakeHelperEnv = "RELAY_INTAKE_HELPER"

type relayIntakeHelperResult struct {
	Args    []string `json:"args"`
	FD4Open bool     `json:"fd4_open"`
	FD4Exec bool     `json:"fd4_cloexec"`
}

// TestRelayIntakeDarwinHelperProcess is the re-executed helper; it is a
// no-op in the normal test run.
func TestRelayIntakeDarwinHelperProcess(t *testing.T) {
	mode := os.Getenv(relayIntakeHelperEnv)
	if mode == "" {
		return
	}
	b := newLadderSyntheticBackend()
	parentArgv := []string{"ws-mcp", wsproctree.DashboardRelayCommand}
	if mode == "notrelay" {
		parentArgv = []string{"ws-mcp", "daemon-start"}
	}
	self := b.procs[b.selfPID]
	self.PPID = 9050
	b.procs = map[int]wsproctree.ProcInfo{
		1:         b.procs[1],
		b.selfPID: self,
		9050:      {PID: 9050, PPID: 1, Image: "ws-mcp", UID: ladderSyntheticUser, Birth: "birth-9050", BirthTime: self.BirthTime, Cmdline: parentArgv, CmdlineKnown: true},
		9001:      {PID: 9001, PPID: 1, Image: "ws-mcp", UID: ladderSyntheticUser, Birth: "birth-9001", BirthTime: self.BirthTime, Cmdline: []string{"ws-mcp", "daemon-start"}, CmdlineKnown: true},
	}
	_ = wsproctree.InstallCutoverBackend(b)
	args := AcceptDashboardRelay([]string{RelayFDFlag, "--port", "0"})
	flags, err := unix.FcntlInt(uintptr(relayNotifyFD), unix.F_GETFD, 0)
	out, _ := json.Marshal(relayIntakeHelperResult{Args: args, FD4Open: err == nil, FD4Exec: err == nil && flags&unix.FD_CLOEXEC != 0})
	os.Stdout.Write(append([]byte("RELAYHELPER "), append(out, '\n')...))
	os.Exit(0)
}

type relayIntakeHelperRun struct {
	result relayIntakeHelperResult
	stderr string
	notify string
}

// runRelayIntakeHelper starts the helper with fd3/fd4, lets drive talk
// to the relay end of fd 3 (nil when fd 3 is not a socket), and joins.
func runRelayIntakeHelper(t *testing.T, mode string, socketFD3, pipeFD4 bool, drive func(relay net.Conn)) relayIntakeHelperRun {
	t.Helper()
	dir := wstestutil.CanonicalTempDir(t)
	var fd3, fd4 *os.File
	var relay net.Conn
	if socketFD3 {
		sp, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		fd3 = os.NewFile(uintptr(sp[1]), "relay-daemon-end")
		parentEnd := os.NewFile(uintptr(sp[0]), "relay-end")
		relay, err = net.FileConn(parentEnd)
		_ = parentEnd.Close()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = relay.Close() })
	} else {
		f, err := os.Create(filepath.Join(dir, "fd3-plain"))
		if err != nil {
			t.Fatal(err)
		}
		fd3 = f
	}
	var notifyR *os.File
	if pipeFD4 {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		notifyR, fd4 = r, w
		t.Cleanup(func() { _ = notifyR.Close() })
	} else {
		f, err := os.Create(filepath.Join(dir, "fd4-plain"))
		if err != nil {
			t.Fatal(err)
		}
		fd4 = f
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRelayIntakeDarwinHelperProcess$")
	cmd.Env = append(os.Environ(), relayIntakeHelperEnv+"="+mode)
	cmd.ExtraFiles = []*os.File{fd3, fd4}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	startErr := cmd.Start()
	_ = fd3.Close()
	_ = fd4.Close()
	if startErr != nil {
		t.Fatal(startErr)
	}
	if drive != nil {
		drive(relay)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper %s: %v\nstdout:\n%s\nstderr:\n%s", mode, err, stdout.String(), stderr.String())
	}
	run := relayIntakeHelperRun{stderr: stderr.String()}
	found := false
	sc := bufio.NewScanner(&stdout)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "RELAYHELPER "); ok {
			if err := json.Unmarshal([]byte(line), &run.result); err != nil {
				t.Fatal(err)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("helper %s printed no result; stdout:\n%s\nstderr:\n%s", mode, stdout.String(), stderr.String())
	}
	if notifyR != nil {
		// Every writer (parent copy closed above, helper exited) is gone.
		if err := notifyR.SetReadDeadline(wstestutil.WaitDeadline(t)); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(notifyR)
		if err != nil {
			t.Fatalf("exit-notify read: %v", err)
		}
		run.notify = string(b)
	}
	return run
}

func TestRelayIntakeDarwinInheritedDescriptors(t *testing.T) {
	wantArgs := []string{"--port", "0"}
	t.Run("accepted attestation acks over fd 3", func(t *testing.T) {
		var sendErr error
		run := runRelayIntakeHelper(t, "accept", true, true, func(relay net.Conn) {
			sendErr = SendRelayAttestation(relay, 9001, "birth-9001", wstestutil.WaitDeadline(t))
		})
		if sendErr != nil {
			t.Fatalf("SendRelayAttestation: %v (helper stderr %q)", sendErr, run.stderr)
		}
		if !reflect.DeepEqual(run.result.Args, wantArgs) || !run.result.FD4Open || !run.result.FD4Exec || run.notify != "" {
			t.Fatalf("helper result = %+v notify=%q; want stripped args and fd 4 open close-on-exec", run.result, run.notify)
		}
		if strings.Contains(run.stderr, relayIntakeKillsDisabled) {
			t.Fatalf("accepted intake logged a rejection: %q", run.stderr)
		}
	})
	t.Run("stale attestation closes fd 3 without ack", func(t *testing.T) {
		var sendErr error
		run := runRelayIntakeHelper(t, "accept", true, true, func(relay net.Conn) {
			sendErr = SendRelayAttestation(relay, 9001, "birth-stale", wstestutil.WaitDeadline(t))
		})
		if sendErr == nil || !strings.Contains(run.stderr, relayIntakeKillsDisabled) {
			t.Fatalf("send err = %v stderr = %q; want no ack and a kills-disabled diagnostic", sendErr, run.stderr)
		}
	})
	t.Run("non-relay parent ignores and closes fd 3", func(t *testing.T) {
		var readErr error
		run := runRelayIntakeHelper(t, "notrelay", true, true, func(relay net.Conn) {
			if err := relay.SetReadDeadline(wstestutil.WaitDeadline(t)); err != nil {
				t.Error(err)
				return
			}
			var b [1]byte
			_, readErr = relay.Read(b[:])
		})
		if !errors.Is(readErr, io.EOF) {
			t.Fatalf("relay read err = %v, want EOF (socket closed unread)", readErr)
		}
		if !reflect.DeepEqual(run.result.Args, wantArgs) || !run.result.FD4Exec || strings.Contains(run.stderr, relayIntakeKillsDisabled) {
			t.Fatalf("helper result = %+v stderr = %q", run.result, run.stderr)
		}
	})
	t.Run("non-socket fd 3 and non-pipe fd 4 reject", func(t *testing.T) {
		run := runRelayIntakeHelper(t, "accept", false, false, nil)
		if !reflect.DeepEqual(run.result.Args, wantArgs) || !strings.Contains(run.stderr, relayIntakeKillsDisabled) {
			t.Fatalf("helper result = %+v stderr = %q; want stripped args and kills-disabled diagnostic", run.result, run.stderr)
		}
		if !run.result.FD4Exec {
			t.Fatalf("fd 4 not marked close-on-exec: %+v", run.result)
		}
	})
}
