package wsdashboard

// Starter/relay handoff over in-process socketpairs and pipes. The process
// proof (relayInspect) and the abort signal (relaySignal) are stubbed, the
// relay's daemon start is a fake, and launchctl is never reachable: no
// launchd job, real signal, or child process is created here.

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	relayHandoffRelayPID  = 777
	relayHandoffDaemonPID = 4321
	relayHandoffCanonical = "/staged/ws-mcp"
)

var relayHandoffSum = strings.Repeat("ab", 32)

func relayHandoffPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "relay-handoff")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c.(*net.UnixConn)
	}
	return conn(fds[0]), conn(fds[1])
}

func relayHandoffPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

func relayHandoffLog(t *testing.T) *os.File {
	t.Helper()
	f, err := os.CreateTemp(wstestutil.CanonicalTempDir(t), "stderr-*.log")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// relayHandoffDaemon is the proof a live relay-parented daemon would pass.
func relayHandoffDaemon(ppid int, birth string) wsproctree.ProcInfo {
	return wsproctree.ProcInfo{
		PID: relayHandoffDaemonPID, PPID: ppid, UID: procOwner(), Birth: birth,
		ImagePath: relayHandoffCanonical, CmdlineKnown: true,
		Cmdline: []string{relayHandoffCanonical, "dashboard", RelayFDFlag, "--port", "0"},
	}
}

// relayHandoffStubs replaces the process proof and the abort signal. Any
// signal is recorded and, when onSignal is set, handled by it; none reaches
// a real process.
type relayHandoffStubs struct {
	mu       sync.Mutex
	inspects int
	signals  []int
	proof    func(ctx context.Context, pid int) (wsproctree.ProcInfo, bool, error)
	onSignal func(pid int)
}

func stubRelayHandoff(t *testing.T, proof func(context.Context, int) (wsproctree.ProcInfo, bool, error)) *relayHandoffStubs {
	t.Helper()
	s := &relayHandoffStubs{proof: proof}
	oldInspect, oldSignal := relayInspect, relaySignal
	relayInspect = func(ctx context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
		s.mu.Lock()
		s.inspects++
		s.mu.Unlock()
		return s.proof(ctx, pid)
	}
	relaySignal = func(pid int, sig unix.Signal) error {
		if sig != unix.SIGKILL {
			t.Errorf("abort signal = %v, want SIGKILL", sig)
		}
		s.mu.Lock()
		s.signals = append(s.signals, pid)
		on := s.onSignal
		s.mu.Unlock()
		if on != nil {
			on(pid)
		}
		return nil
	}
	t.Cleanup(func() { relayInspect, relaySignal = oldInspect, oldSignal })
	return s
}

func (s *relayHandoffStubs) counts() (int, []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inspects, append([]int(nil), s.signals...)
}

type relayHandoffGrantResult struct {
	h        *launchHandle
	fallback string
	err      error
}

// startRelayHandoffGrant runs the starter's grantRelay against relayConn's
// peer and returns the result channel.
func startRelayHandoffGrant(t *testing.T, ctx context.Context, starter *net.UnixConn) (<-chan relayHandoffGrantResult, *os.File) {
	t.Helper()
	_, stdout := relayHandoffPipe(t)
	errLog := relayHandoffLog(t)
	done := make(chan relayHandoffGrantResult, 1)
	go func() {
		h, fallback, err := grantRelay(ctx, starter, wsproctree.ProcInfo{PID: relayHandoffRelayPID}, relayHandoffCanonical, relayHandoffSum, nil, stdout, errLog)
		done <- relayHandoffGrantResult{h, fallback, err}
	}()
	return done, errLog
}

func recvRelayHandoff[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", what, ctx.Err())
		var zero T
		return zero
	}
}

func readRelayHandoffFrame(t *testing.T, conn net.Conn) (string, uint64, error) {
	t.Helper()
	b := make([]byte, relayReportSize)
	if _, err := io.ReadFull(conn, b); err != nil {
		return "", 0, err
	}
	return string(b[:4]), binary.BigEndian.Uint64(b[4:]), nil
}

// TestRelayHandoffArgvRestoresSingleDashboardRole follows Cold and Replace
// dashboard args through the relay job argv, the relay's parse, the daemon
// argv shape TestSelfSpawnGuard pins in startRelayDaemon, and the daemon's
// relay intake: the daemon sees exactly one "dashboard" role and its flag
// parser consumes every flag.
func TestRelayHandoffArgvRestoresSingleDashboardRole(t *testing.T) {
	cold := ensureDaemonArgsWithCutoverStopHolders(4242, true, 1700000000, StartIntentUpgrade, true, true)
	replace := append(appendLockWaitIfMissing(ensureDaemonArgs(4243, false, 0, StartIntentReplace, false), SuccessorLockWait.String()), "--desktop-preflight")
	sock := filepath.Join("/tmp", "wsr-0123456789", relaySocketName)
	nonce := strings.Repeat("0f", relayNonceSize)
	label := relayLabelPrefix + strings.Repeat("a1", 16)
	for name, args := range map[string][]string{"cold": cold, "replace": replace, "bare": DaemonArgs(0, false, 0)} {
		t.Run(name, func(t *testing.T) {
			flags, ok := relayJobFlags(args)
			if !ok {
				t.Fatalf("relayJobFlags(%q) refused a dashboard launch", args)
			}
			job := relayJobArgv(sock, nonce, label, flags)
			if job[0] != wsproctree.DashboardRelayCommand {
				t.Fatalf("relay job argv[1] = %q", job[0])
			}
			gotSock, _, gotFlags, err := parseRelayArgs(job[1:])
			if err != nil || gotSock != sock {
				t.Fatalf("parseRelayArgs = %q, %v", gotSock, err)
			}
			daemon := append([]string{"dashboard", RelayFDFlag}, gotFlags...)
			roles := 0
			for _, a := range daemon {
				if a == "dashboard" {
					roles++
				}
			}
			if roles != 1 {
				t.Fatalf("daemon argv %q carries %d dashboard roles, want 1", daemon, roles)
			}
			stripped := runRelayIntake(daemon[1:], relayIntakeEnv{
				stderr: io.Discard,
				classify: func(context.Context) (wsproctree.RelayParentStatus, wsproctree.ProcInfo, error) {
					return wsproctree.RelayParentNotRelay, wsproctree.ProcInfo{PID: relayHandoffRelayPID}, nil
				},
				openAttestation: func() (net.Conn, error) { return nil, errors.New("no descriptor in this test") },
				keepNotify:      func() error { return nil },
			})
			if !reflect.DeepEqual(stripped, args[1:]) {
				t.Fatalf("daemon flags = %q, want %q", stripped, args[1:])
			}
			fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.Int("port", 0, "")
			fs.Bool("lan", false, "")
			fs.Int64("build-time", 0, "")
			fs.String("start-intent", "", "")
			fs.Bool("below-floor", false, "")
			fs.Bool("cutover-stop-holders", false, "")
			fs.String("lock-wait", "", "")
			fs.Bool("desktop-preflight", false, "")
			if err := fs.Parse(stripped); err != nil || fs.NArg() != 0 {
				t.Fatalf("flag parse of %q: err=%v, unparsed=%q", stripped, err, fs.Args())
			}
			for i := 1; i+1 < len(args); i++ {
				if f := fs.Lookup(strings.TrimPrefix(args[i], "--")); f != nil && !strings.HasPrefix(args[i+1], "--") && f.Value.String() != args[i+1] {
					t.Fatalf("flag %s = %q, want %q", args[i], f.Value.String(), args[i+1])
				}
			}
		})
	}
}

// TestRelayHandoffOnlyDashboardLaunchesUseRelay keeps non-dashboard launches
// direct without a diagnostic, while a dashboard launch reaches the relay
// path (here stopping at the missing launchctl, before any socket or job).
func TestRelayHandoffOnlyDashboardLaunchesUseRelay(t *testing.T) {
	if _, ok := relayJobFlags([]string{"-test.run=^TestX$", "dashboard"}); ok {
		t.Fatal("non-dashboard args were accepted for the relay")
	}
	if relayForceDirect.Load() {
		t.Fatal("ForceDirectDashboardLaunch was set by an earlier test in this binary")
	}
	old := relayLabelScopeForTest
	relayLabelScopeForTest = "handoff"
	t.Cleanup(func() { relayLabelScopeForTest = old })
	t.Setenv("PATH", wstestutil.CanonicalTempDir(t))
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	h, fallback, err := relayLaunch(ctx, relayHandoffCanonical, relayHandoffSum, []string{"-test.run=^TestX$"}, dir, nil, nil, nil)
	if h != nil || fallback != "" || err != nil {
		t.Fatalf("non-dashboard relayLaunch = %v, %q, %v; want direct without diagnostic", h, fallback, err)
	}
	h, fallback, err = relayLaunch(ctx, relayHandoffCanonical, relayHandoffSum, DaemonArgs(0, false, 0), dir, nil, nil, nil)
	if h != nil || err != nil || !strings.Contains(fallback, "launchctl unavailable") {
		t.Fatalf("dashboard relayLaunch = %v, %q, %v; want the relay path's launchctl fallback", h, fallback, err)
	}
}

// TestRelayHandoffStarterConfirmsOnlyAfterProof proves the reported pid
// while the relay still waits (so its parent is still the relay) before the
// confirm, and the confirmed handle carries the proven incarnation.
func TestRelayHandoffStarterConfirmsOnlyAfterProof(t *testing.T) {
	var proved atomic.Bool
	stubs := stubRelayHandoff(t, func(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
		if pid != relayHandoffDaemonPID {
			t.Errorf("inspected pid %d", pid)
		}
		proved.Store(true)
		return relayHandoffDaemon(relayHandoffRelayPID, "birth-a"), true, nil
	})
	starter, relay := relayHandoffPair(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done, _ := startRelayHandoffGrant(t, ctx, starter)
	files, sum, _, err := recvRelayGrant(relay)
	if err != nil || sum != relayHandoffSum {
		t.Fatalf("grant: sum=%q err=%v", sum, err)
	}
	defer files.close()
	if err := writeRelayFrame(relay, relayReportPID, relayHandoffDaemonPID); err != nil {
		t.Fatal(err)
	}
	kind, pid, err := readRelayHandoffFrame(t, relay)
	if err != nil || kind != relayConfirm || pid != relayHandoffDaemonPID {
		t.Fatalf("confirm = %q %d, %v", kind, pid, err)
	}
	if !proved.Load() {
		t.Fatal("starter confirmed before proving the reported pid")
	}
	r := recvRelayHandoff(t, "grantRelay result", done)
	if r.err != nil || r.fallback != "" || r.h == nil {
		t.Fatalf("grantRelay = %v, %q, %v", r.h, r.fallback, r.err)
	}
	if c := r.h.child; c.pid != relayHandoffDaemonPID || c.birth != "birth-a" || c.image != relayHandoffCanonical || c.uid != procOwner() {
		t.Fatalf("handle child = %+v", c)
	}
	files.close() // the daemon exits
	if err := recvRelayHandoff(t, "relay launch exit", launchDone(r.h)); !errors.Is(err, errRelayDaemonExited) {
		t.Fatalf("done = %v, want errRelayDaemonExited", err)
	}
	if _, signals := stubs.counts(); len(signals) != 0 {
		t.Fatalf("signals = %v", signals)
	}
}

// TestRelayHandoffStarterDeclinesWithoutConfirm withholds the confirm for an
// unproven pid (e.g. the relay already exited and the daemon was reparented)
// or a malformed report, never signals, waits for the relay to stop its
// child, and grants no second launch.
func TestRelayHandoffStarterDeclinesWithoutConfirm(t *testing.T) {
	for _, tc := range []struct {
		name, kind, want string
		ppid             int
	}{
		{"reparented", relayReportPID, "unproven", 1},
		{"foreign-parent", relayReportPID, "unproven", 999},
		{"malformed", "WSRX", "malformed dashboard relay report", relayHandoffRelayPID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubs := stubRelayHandoff(t, func(context.Context, int) (wsproctree.ProcInfo, bool, error) {
				return relayHandoffDaemon(tc.ppid, "birth-a"), true, nil
			})
			starter, relay := relayHandoffPair(t)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			done, errLog := startRelayHandoffGrant(t, ctx, starter)
			files, _, _, err := recvRelayGrant(relay)
			if err != nil {
				t.Fatal(err)
			}
			defer files.close()
			if err := writeRelayFrame(relay, tc.kind, relayHandoffDaemonPID); err != nil {
				t.Fatal(err)
			}
			if kind, pid, err := readRelayHandoffFrame(t, relay); err == nil {
				t.Fatalf("starter confirmed %q %d without proof", kind, pid)
			}
			files.close() // the relay stopped its unconfirmed child
			r := recvRelayHandoff(t, "grantRelay result", done)
			if r.h != nil || r.fallback != "" || r.err == nil || !strings.Contains(r.err.Error(), tc.want) {
				t.Fatalf("grantRelay = %v, %q, %v; want a final %q error", r.h, r.fallback, r.err, tc.want)
			}
			if strings.Contains(r.err.Error(), "not proven") {
				t.Fatalf("exit-notify EOF was not observed: %v", r.err)
			}
			if _, signals := stubs.counts(); len(signals) != 0 {
				t.Fatalf("starter signalled %v", signals)
			}
			if tc.kind == relayReportPID {
				raw, _ := os.ReadFile(errLog.Name())
				if !strings.Contains(string(raw), "launch declined") {
					t.Fatalf("stderr log = %q", raw)
				}
			}
		})
	}
}

// TestRelayHandoffStarterExitWaitsFollowStartContext bounds the post-grant
// exit-notify waits (failed-start proof and decline) by the start context
// rather than a detached relayAbortWait.
func TestRelayHandoffStarterExitWaitsFollowStartContext(t *testing.T) {
	for _, kind := range []string{relayReportFail, ""} {
		name := map[string]string{relayReportFail: "failed-start", "": "no-report"}[kind]
		t.Run(name, func(t *testing.T) {
			stubRelayHandoff(t, func(context.Context, int) (wsproctree.ProcInfo, bool, error) {
				t.Error("no pid should be inspected")
				return wsproctree.ProcInfo{}, false, nil
			})
			starter, relay := relayHandoffPair(t)
			base, cancelBase := wstestutil.WaitContext(t)
			defer cancelBase()
			ctx, cancel := context.WithCancel(base)
			defer cancel()
			done, _ := startRelayHandoffGrant(t, ctx, starter)
			files, _, _, err := recvRelayGrant(relay)
			if err != nil {
				t.Fatal(err)
			}
			defer files.close() // the exit-notify writer stays open throughout
			cancel()
			if kind != "" {
				_ = writeRelayFrame(relay, kind, 0)
			}
			r := recvRelayHandoff(t, "grantRelay result", done)
			if r.h != nil || r.fallback != "" || !errors.Is(r.err, context.Canceled) {
				t.Fatalf("grantRelay = %v, %q, %v; want a final error bound to the cancelled start", r.h, r.fallback, r.err)
			}
		})
	}
}

// TestRelayHandoffStarterCancelledBeforeGrantSendsNothing keeps a cancelled
// start before the handoff: no descriptor reaches the relay.
func TestRelayHandoffStarterCancelledBeforeGrantSendsNothing(t *testing.T) {
	stubRelayHandoff(t, func(context.Context, int) (wsproctree.ProcInfo, bool, error) {
		return wsproctree.ProcInfo{}, false, nil
	})
	starter, relay := relayHandoffPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done, _ := startRelayHandoffGrant(t, ctx, starter)
	r := recvRelayHandoff(t, "grantRelay result", done)
	if r.h != nil || r.err != nil || r.fallback == "" {
		t.Fatalf("grantRelay = %v, %q, %v; want a pre-handoff fallback", r.h, r.fallback, r.err)
	}
	_ = starter.Close()
	if files, _, _, err := recvRelayGrant(relay); err == nil {
		files.close()
		t.Fatal("a cancelled start delivered a grant")
	}
}

// TestRelayHandoffBindDeadlineKeepsCancellation never lets the bound
// deadline overwrite a cancellation, whether ctx ended before or after.
func TestRelayHandoffBindDeadlineKeepsCancellation(t *testing.T) {
	for _, early := range []bool{true, false} {
		name := map[bool]string{true: "cancelled-before", false: "cancelled-after"}[early]
		t.Run(name, func(t *testing.T) {
			a, _ := relayHandoffPair(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if early {
				cancel()
			}
			stop := relayBindDeadline(ctx, a, time.Time{})
			defer stop()
			read := make(chan error, 1)
			go func() {
				var b [1]byte
				_, err := a.Read(b[:])
				read <- err
			}()
			cancel()
			if err := recvRelayHandoff(t, "cancelled read", read); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("read = %v, want a deadline error", err)
			}
		})
	}
}

// TestRelayHandoffAbortSignalsOnlyProvenDaemon covers abortLaunch on a
// relay launch: an unproven or mismatched pid is never signalled and its
// exit wait ends with the start context; an exited daemon is not inspected;
// a proven daemon is signalled even after the start context expired.
func TestRelayHandoffAbortSignalsOnlyProvenDaemon(t *testing.T) {
	type tc struct {
		name       string
		pid        int
		proof      wsproctree.ProcInfo
		found      bool
		exited     bool
		wantSignal bool
	}
	matching := relayHandoffDaemon(1, "birth-a")
	mismatch := relayHandoffDaemon(1, "birth-b")
	for _, c := range []tc{
		{name: "unproven-pid", pid: 0, proof: matching, found: true},
		{name: "birth-mismatch", pid: relayHandoffDaemonPID, proof: mismatch, found: true},
		{name: "gone", pid: relayHandoffDaemonPID, proof: matching, found: false},
		{name: "already-exited", pid: relayHandoffDaemonPID, proof: matching, found: true, exited: true},
		{name: "proven", pid: relayHandoffDaemonPID, proof: matching, found: true, wantSignal: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, w := relayHandoffPipe(t)
			var once sync.Once
			exit := func() { once.Do(func() { _ = w.Close() }) }
			stubs := stubRelayHandoff(t, func(ctx context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
				if err := ctx.Err(); err != nil {
					t.Errorf("signal proof ran on an expired context: %v", err)
				}
				return c.proof, c.found, nil
			})
			stubs.onSignal = func(int) { exit() }
			h := newRelayLaunch(relayChild{pid: c.pid, birth: "birth-a", uid: procOwner(), image: relayHandoffCanonical, notify: r})
			if c.exited {
				exit()
				wstestutil.WaitSignal(t, "exit-notify EOF", h.exited)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // the start context already expired
			err := abortLaunch(ctx, h)
			inspects, signals := stubs.counts()
			switch {
			case c.wantSignal:
				if err != nil || !reflect.DeepEqual(signals, []int{relayHandoffDaemonPID}) {
					t.Fatalf("abort = %v, signals %v; want one signal and proven exit", err, signals)
				}
			case c.exited:
				if err != nil || inspects != 0 || len(signals) != 0 {
					t.Fatalf("abort = %v, inspects %d, signals %v; want nil without proof", err, inspects, signals)
				}
			default:
				if len(signals) != 0 {
					t.Fatalf("signalled %v", signals)
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("abort = %v, want an unproven exit bound to the start context", err)
				}
			}
			exit()
		})
	}
}

// relayHandoffRelaySide drives relayHandoff (the relay process side) with a
// fake daemon start whose attestation peer is returned.
type relayHandoffRelaySide struct {
	starter     *net.UnixConn
	daemon      net.Conn
	done        chan error
	started     atomic.Int32
	stopped     atomic.Int32
	released    atomic.Int32
	stoppedOpen atomic.Bool // the attestation channel was still open at stop
	flags       chan []string
}

func startRelayHandoffRelaySide(t *testing.T) *relayHandoffRelaySide {
	t.Helper()
	starter, relay := relayHandoffPair(t)
	attestRelay, attestDaemon := relayHandoffPair(t)
	s := &relayHandoffRelaySide{starter: starter, daemon: attestDaemon, done: make(chan error, 1), flags: make(chan []string, 1)}
	var closed atomic.Bool
	start := func(files relayFiles, sum string, flags []string) (relayStarted, error) {
		s.started.Add(1)
		if sum != relayHandoffSum {
			t.Errorf("relay start sum = %q", sum)
		}
		s.flags <- flags
		return relayStarted{
			pid:    relayHandoffDaemonPID,
			attest: closeNotifier{attestRelay, &closed},
			stop: func() error {
				s.stoppedOpen.Store(!closed.Load())
				s.stopped.Add(1)
				return nil
			},
			release: func() error { s.released.Add(1); return nil },
		}, nil
	}
	go func() {
		s.done <- relayHandoff(relay, relayHandoffRelayPID, "starter-birth", []string{"--port", "0"}, start)
	}()
	return s
}

type closeNotifier struct {
	*net.UnixConn
	closed *atomic.Bool
}

func (c closeNotifier) Close() error {
	c.closed.Store(true)
	return c.UnixConn.Close()
}

// sendRelayHandoffGrant sends a grant like grantRelay's with fds descriptors.
func sendRelayHandoffGrant(t *testing.T, conn *net.UnixConn, magic string, fds int) {
	t.Helper()
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	_, out := relayHandoffPipe(t)
	_, notify := relayHandoffPipe(t)
	all := []int{int(null.Fd()), int(out.Fd()), int(relayHandoffLog(t).Fd()), int(notify.Fd())}
	grant := append([]byte(magic), 0, 0, 0x13, 0x88) // 5000 ms ack wait
	grant = append(grant, relayHandoffSum...)
	if _, _, err := conn.WriteMsgUnix(grant, unix.UnixRights(all[:fds]...), nil); err != nil {
		t.Fatal(err)
	}
}

// TestRelayHandoffRelayAttestsOnlyAfterConfirm: the relay reports the pid,
// attests only after the starter's confirm for that pid, and otherwise
// stops its still-unreaped child before closing the attestation channel, so
// no record ever reaches an unconfirmed daemon.
func TestRelayHandoffRelayAttestsOnlyAfterConfirm(t *testing.T) {
	for _, mode := range []string{"confirm", "closed", "wrong-pid", "wrong-magic"} {
		t.Run(mode, func(t *testing.T) {
			s := startRelayHandoffRelaySide(t)
			sendRelayHandoffGrant(t, s.starter, relayGrantMagic, relayGrantFDs)
			kind, pid, err := readRelayHandoffFrame(t, s.starter)
			if err != nil || kind != relayReportPID || pid != relayHandoffDaemonPID {
				t.Fatalf("report = %q %d, %v", kind, pid, err)
			}
			if got := recvRelayHandoff(t, "start flags", s.flags); !reflect.DeepEqual(got, []string{"--port", "0"}) {
				t.Fatalf("start flags = %q", got)
			}
			switch mode {
			case "confirm":
				_ = writeRelayFrame(s.starter, relayConfirm, relayHandoffDaemonPID)
			case "closed":
				_ = s.starter.Close()
			case "wrong-pid":
				_ = writeRelayFrame(s.starter, relayConfirm, relayHandoffDaemonPID+1)
			case "wrong-magic":
				_ = writeRelayFrame(s.starter, relayReportPID, relayHandoffDaemonPID)
			}
			if mode != "confirm" {
				rec, err := io.ReadAll(s.daemon)
				if err != nil || len(rec) != 0 {
					t.Fatalf("unconfirmed daemon received %d attestation bytes (err %v)", len(rec), err)
				}
				err = recvRelayHandoff(t, "relayHandoff result", s.done)
				if err == nil || !strings.Contains(err.Error(), "not confirmed") {
					t.Fatalf("relayHandoff = %v", err)
				}
				if s.stopped.Load() != 1 || !s.stoppedOpen.Load() || s.released.Load() != 1 {
					t.Fatalf("stopped=%d (attestation open at stop: %t) released=%d; want stop before close, then release",
						s.stopped.Load(), s.stoppedOpen.Load(), s.released.Load())
				}
				return
			}
			rec := make([]byte, wsproctree.RelayAttestationRecordSize)
			if _, err := io.ReadFull(s.daemon, rec); err != nil {
				t.Fatal(err)
			}
			starterPID, birth, err := wsproctree.DecodeRelayAttestation(rec)
			if err != nil || starterPID != relayHandoffRelayPID || birth != "starter-birth" {
				t.Fatalf("attestation = %d %q, %v", starterPID, birth, err)
			}
			if _, err := s.daemon.Write([]byte{wsproctree.RelayAttestationAck}); err != nil {
				t.Fatal(err)
			}
			if err := recvRelayHandoff(t, "relayHandoff result", s.done); err != nil {
				t.Fatal(err)
			}
			if s.stopped.Load() != 0 || s.released.Load() != 1 {
				t.Fatalf("stopped=%d released=%d", s.stopped.Load(), s.released.Load())
			}
		})
	}
}

// TestRelayHandoffRelayMalformedGrantStartsNothing reports a failed start
// for a malformed grant without starting a daemon.
func TestRelayHandoffRelayMalformedGrantStartsNothing(t *testing.T) {
	for _, tc := range []struct {
		name, magic string
		fds         int
	}{
		{"bad-magic", "WSRX", relayGrantFDs},
		{"missing-descriptor", relayGrantMagic, relayGrantFDs - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startRelayHandoffRelaySide(t)
			sendRelayHandoffGrant(t, s.starter, tc.magic, tc.fds)
			kind, pid, err := readRelayHandoffFrame(t, s.starter)
			if err != nil || kind != relayReportFail || pid != 0 {
				t.Fatalf("report = %q %d, %v", kind, pid, err)
			}
			if err := recvRelayHandoff(t, "relayHandoff result", s.done); err == nil {
				t.Fatal("malformed grant accepted")
			}
			if s.started.Load() != 0 {
				t.Fatal("a daemon was started for a malformed grant")
			}
		})
	}
}
