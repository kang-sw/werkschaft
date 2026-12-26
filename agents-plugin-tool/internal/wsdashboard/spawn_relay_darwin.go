package wsdashboard

// Starter side of the macOS launchd relay launch. The starter listens on a
// private Unix socket, submits a per-launch gui/<uid> job that runs the
// published canonical image as DashboardRelayCommand, authenticates the
// connecting relay (kernel peer credential, launchd parentage, exact image,
// argv role, one-shot nonce), and then grants it the daemon's stdin, stdout,
// stderr and exit-notify writer over SCM_RIGHTS. Sending that grant is the
// handoff boundary: before it every failure falls back to one direct start;
// after it the starter never starts another child unless the relay
// explicitly reports a failed start and the exit-notify pipe proves no
// process holds the writer.
//
// The starter confirms a reported pid only after proving it while the relay
// still parents it (the relay waits for the confirm before it attests, so it
// cannot exit and reparent the daemon first). Without the confirm the relay
// kills its still-unreaped child, so its pid cannot have been reused, and
// closes the attestation socketpair: no unconfirmed daemon outlives the relay.
//
// Wire format (all sizes fixed):
//
//	relay -> starter  hello   "WSRH" + 32-byte nonce
//	starter -> relay  grant   "WSRG" + ack wait ms (uint32 BE) + 64 hex sha256,
//	                          with exactly 4 descriptors (stdin, stdout,
//	                          stderr, exit-notify writer)
//	relay -> starter  report  "WSRP" + daemon pid (uint64 BE), or
//	                          "WSRF" + 0 when no daemon was started
//	starter -> relay  confirm "WSRC" + the reported pid (uint64 BE), sent
//	                          only for a proven "WSRP" report
//
// The relay job's argv carries the dashboard flags without the "dashboard"
// role; the relay's startRelayDaemon restores exactly one role.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

// relayConnectBudget bounds bootstrap-to-authenticated-hello; it is far
// shorter than DefaultStartWait so a fallback keeps most of the start budget
// and the publisher lock is not held for long. It is a variable only so
// in-package tests can expire it deterministically.
var relayConnectBudget = 5 * time.Second

const (
	// relayReportTimeout bounds grant delivery plus the relay's pid report.
	relayReportTimeout = 10 * time.Second
	// relayProofTimeout bounds each targeted process Inspect.
	relayProofTimeout = 2 * time.Second
	// relayAbortWait bounds proving a relay-launched daemon's exit.
	relayAbortWait = 5 * time.Second
	// relaySunPathMax is the macOS sun_path size, including its NUL.
	relaySunPathMax = 104

	relayNonceSize  = 32
	relayHelloSize  = 4 + relayNonceSize
	relayGrantSize  = 4 + 4 + 64
	relayReportSize = 4 + 8
	relayGrantFDs   = 4

	relayHelloMagic  = "WSRH"
	relayGrantMagic  = "WSRG"
	relayReportPID   = "WSRP"
	relayReportFail  = "WSRF"
	relayConfirm     = "WSRC"
	relayDaemonRole  = "dashboard"
	relaySocketName  = "relay.sock"
	relayDaemonFlags = 2 // argv[1:3] of a relay-launched daemon
)

// relayLabelScopeForTest is a linker-injected, test-only switch
// (-X github.com/kang-sw/devenv/internal/wsdashboard.relayLabelScopeForTest=<scope>):
// empty in production. A valid scope ([a-z0-9]{1,16}) enables the relay even
// in go test binaries, names jobs dev.ws.dashboard-test.<scope>.<hex>, and
// disables the stale-label sweep. In-package tests may assign it directly.
var relayLabelScopeForTest string

var relayScopePattern = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// relayInspect is the targeted process proof (replaceable by in-package tests).
var relayInspect = wsproctree.InspectRelayProcess

// relaySignal delivers the abort signal (replaceable by in-package tests).
var relaySignal = unix.Kill

var (
	relayForceDirect atomic.Bool
	relaySweepOnce   sync.Once
)

// ForceDirectDashboardLaunch makes every later launch in this process use
// the direct start. Test-built binaries call it alongside their synthetic
// cutover backend so fixtures never submit launchd jobs.
func ForceDirectDashboardLaunch() { relayForceDirect.Store(true) }

type relayPolicy struct {
	prefix string
	sweep  bool
}

// currentRelayPolicy reports whether launches use the relay, under which
// label prefix, and whether the stale sweep may run. Go test binaries
// launch directly unless a test scope is set.
func currentRelayPolicy() (relayPolicy, bool) {
	if relayForceDirect.Load() {
		return relayPolicy{}, false
	}
	if scope := relayLabelScopeForTest; scope != "" {
		if !relayScopePattern.MatchString(scope) {
			return relayPolicy{}, false
		}
		return relayPolicy{prefix: relayTestLabelPrefix + scope + "."}, true
	}
	if relayGoTestBinary() {
		return relayPolicy{}, false
	}
	return relayPolicy{prefix: relayLabelPrefix, sweep: true}, true
}

// relayGoTestBinary mirrors wsproctree's go test detection; production code
// never imports testing to ask.
func relayGoTestBinary() bool {
	if len(os.Args) == 0 {
		return false
	}
	if strings.HasSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".test") {
		return true
	}
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.") {
			return true
		}
	}
	return false
}

// procOwner is wsproctree's Darwin owner token for this process's euid.
func procOwner() string { return fmt.Sprintf("uid:%d", os.Geteuid()) }

// unixPeer reads the kernel peer credential of a connected Unix socket.
func unixPeer(conn *net.UnixConn) (uid uint32, pid int, err error) {
	rc, err := conn.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var opErr error
	if err := rc.Control(func(fd uintptr) {
		var cred *unix.Xucred
		if cred, opErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED); opErr != nil {
			return
		}
		uid = cred.Uid
		pid, opErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return 0, 0, err
	}
	if opErr != nil {
		return 0, 0, opErr
	}
	if pid <= 1 {
		return 0, 0, fmt.Errorf("peer pid %d is not a process", pid)
	}
	return uid, pid, nil
}

// launchHandle is a started dashboard: a direct child (cmd) or a
// relay-launched daemon known through its exit-notify pipe.
type launchHandle struct {
	cmd    *exec.Cmd
	child  relayChild
	exited chan struct{} // closed once exit is proven
	done   chan error    // cap 1, exactly one value, never closed
}

// relayChild identifies a relay-launched daemon. pid is 0 when the reported
// pid could not be proven; such a daemon is never signalled.
type relayChild struct {
	pid               int
	birth, uid, image string
	notify            *os.File
}

var errRelayDaemonExited = errors.New("dashboard daemon exited")

func newDirectLaunch(cmd *exec.Cmd) *launchHandle {
	h := &launchHandle{cmd: cmd, exited: make(chan struct{}), done: make(chan error, 1)}
	go func() {
		err := cmd.Wait()
		close(h.exited)
		h.done <- err
	}()
	return h
}

func newRelayLaunch(c relayChild) *launchHandle {
	h := &launchHandle{child: c, exited: make(chan struct{}), done: make(chan error, 1)}
	go func() {
		_, _ = io.Copy(io.Discard, c.notify)
		close(h.exited)
		_ = c.notify.Close()
		h.done <- errRelayDaemonExited
	}()
	return h
}

func launchDone(h *launchHandle) <-chan error { return h.done }

// abortLaunch stops a launched dashboard and proves its exit. A direct child
// is killed and reaped (ctx is unused). A relay-launched daemon is signalled
// only after a synchronous exit-pipe check and a fresh birth/owner/image
// proof, then its exit-notify EOF is awaited for at most relayAbortWait
// within the remaining start ctx; an error means its exit is not proven.
func abortLaunch(ctx context.Context, h *launchHandle) error {
	if h.cmd != nil {
		_ = h.cmd.Process.Kill()
		<-h.exited
		return nil
	}
	kerr := h.killRelayChild(ctx)
	if h.relayExited() {
		return nil
	}
	wctx, cancel := context.WithTimeout(ctx, relayAbortWait)
	defer cancel()
	select {
	case <-h.exited:
		return nil
	case <-wctx.Done():
		if h.relayExited() {
			return nil
		}
		return fmt.Errorf("relay-launched dashboard exit not proven: %w", errors.Join(kerr, wctx.Err()))
	}
}

// killRelayChild signals the relay-launched daemon only while its
// exit-notify pipe is open and a fresh proof matches the launched
// incarnation. The proof has its own budget, so an expired start ctx still
// stops a proven daemon; only the exit wait is bound to the start ctx.
func (h *launchHandle) killRelayChild(ctx context.Context) error {
	c := h.child
	if h.relayExited() {
		return nil
	}
	if c.pid <= 1 {
		return errors.New("relay-reported pid was never proven")
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), relayProofTimeout)
	p, found, err := relayInspect(pctx, c.pid)
	cancel()
	if err != nil {
		return err
	}
	if !found || p.Zombie {
		return nil // gone; the exit-notify EOF follows
	}
	if p.Birth != c.birth || p.UID != c.uid || p.ImagePath != c.image {
		return fmt.Errorf("pid %d is no longer the launched dashboard", c.pid)
	}
	if h.relayExited() {
		return nil
	}
	return relaySignal(c.pid, unix.SIGKILL)
}

// relayExited synchronously checks the exit-notify pipe for EOF, without
// relying on the watcher goroutine having run.
func (h *launchHandle) relayExited() bool {
	select {
	case <-h.exited:
		return true
	default:
	}
	rc, err := h.child.notify.SyscallConn()
	if err != nil {
		return true // only the watcher closes it, after EOF
	}
	eof := false
	if err := rc.Control(func(fd uintptr) {
		var b [1]byte
		n, rerr := unix.Read(int(fd), b[:])
		eof = n == 0 && rerr == nil
	}); err != nil {
		return true
	}
	return eof
}

// relayLaunch launches through the relay. It returns a handle on success;
// (nil, reason, nil) when the relay is unusable before the handoff and the
// caller must start directly (reason empty when the relay is disabled); or
// an error after the handoff, when no fallback is allowed.
func relayLaunch(ctx context.Context, path, sum string, args []string, dir string, stdin, stdout, identity *os.File) (*launchHandle, string, error) {
	policy, ok := currentRelayPolicy()
	if !ok {
		return nil, "", nil
	}
	flags, ok := relayJobFlags(args)
	if !ok {
		return nil, "", nil // only dashboard daemons use the relay
	}
	launchctl, err := exec.LookPath("launchctl")
	if err != nil {
		return nil, fmt.Sprintf("launchctl unavailable: %v", err), nil
	}
	s, err := openRelaySession(policy.prefix)
	if err != nil {
		return nil, err.Error(), nil
	}
	defer s.closeListener()
	errLog, err := OpenDiagnosticLog(dir, "dashboard.stderr.log")
	if err != nil {
		return nil, fmt.Sprintf("open dashboard.stderr.log: %v", err), nil
	}
	defer errLog.Close()
	plist := filepath.Join(s.dir, "job.plist")
	argv := relayJobArgv(s.sock, hex.EncodeToString(s.nonce), s.label, flags)
	if err := os.WriteFile(plist, relayPlist(s.label, path, argv, dir, os.Environ()), 0o600); err != nil {
		return nil, fmt.Sprintf("write relay job: %v", err), nil
	}
	domain := launchdDomain()
	bootout := func() {
		bctx, cancel := context.WithTimeout(context.Background(), launchctlTimeout)
		defer cancel()
		_, _ = launchctlRun(bctx, launchctl, "bootout", domain+"/"+s.label)
	}
	if _, err := launchctlRun(ctx, launchctl, "bootstrap", domain, plist); err != nil {
		bootout()
		return nil, err.Error(), nil
	}
	conn, relay, err := acceptRelay(ctx, s, path)
	s.closeListener() // a late relay can never connect
	if err != nil {
		bootout()
		return nil, fmt.Sprintf("relay handshake: %v", err), nil
	}
	defer conn.Close()
	h, fallback, err := grantRelay(ctx, conn, relay, path, sum, stdin, stdout, errLog)
	if h == nil {
		if err != nil {
			// A daemon may exist; it dies on its identity write.
			_ = identity.Close()
		}
		bootout()
		return nil, fallback, err
	}
	if policy.sweep {
		relaySweepOnce.Do(func() {
			go func() {
				sctx, cancel := context.WithTimeout(context.Background(), relayStaleSweepBudget)
				defer cancel()
				sweepStaleRelayLabels(sctx, launchctl, domain)
			}()
		})
	}
	return h, "", nil
}

// relayJobFlags strips exactly one leading "dashboard" role: the relay
// restores it (startRelayDaemon), so the daemon's flag parser sees every
// flag. Any other launch is not a dashboard daemon and stays direct.
func relayJobFlags(args []string) ([]string, bool) {
	if len(args) == 0 || args[0] != relayDaemonRole {
		return nil, false
	}
	return append([]string(nil), args[1:]...), true
}

// relayJobArgv is the relay job's ProgramArguments: the relay role, its
// session, and the dashboard flags (without the role).
func relayJobArgv(sock, nonceHex, label string, flags []string) []string {
	return append([]string{wsproctree.DashboardRelayCommand, sock, nonceHex, label}, flags...)
}

// relayDeadliner is a connection, listener or pipe with deadlines.
type relayDeadliner interface{ SetDeadline(time.Time) error }

// relayBindDeadline sets c's deadline to the earlier of d and ctx's
// deadline and expires it once ctx ends. The deadline is set before the
// cancellation hook registers (and is already expired for a done ctx), so
// it can never overwrite a cancellation. Callers must not set c's deadline
// again before calling stop.
func relayBindDeadline(ctx context.Context, c relayDeadliner, d time.Time) (stop func() bool) {
	if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
		d = cd
	}
	if ctx.Err() != nil {
		d = time.Unix(1, 0)
	}
	_ = c.SetDeadline(d)
	return context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Unix(1, 0)) })
}

// relaySession is one launch's private socket and job identity.
type relaySession struct {
	dir, sock, label string
	nonce            []byte
	ln               *net.UnixListener
	once             sync.Once
}

func openRelaySession(prefix string) (*relaySession, error) {
	var id [16]byte
	nonce := make([]byte, relayNonceSize)
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	dir, err := relaySocketDir()
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, relaySocketName)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("relay socket: %w", err)
	}
	return &relaySession{dir: dir, sock: sock, label: prefix + hex.EncodeToString(id[:]), nonce: nonce, ln: ln}, nil
}

// relaySocketDir creates a fresh 0700 directory whose socket path fits
// sun_path, preferring TMPDIR and then the short /tmp root.
func relaySocketDir() (string, error) {
	for _, root := range []string{os.TempDir(), "/tmp"} {
		if len(filepath.Join(root, "wsr-0000000000", relaySocketName)) >= relaySunPathMax {
			continue
		}
		dir, err := os.MkdirTemp(root, "wsr-")
		if err != nil {
			continue
		}
		if len(filepath.Join(dir, relaySocketName)) >= relaySunPathMax {
			_ = os.Remove(dir)
			continue
		}
		return dir, nil
	}
	return "", errors.New("no relay socket path fits the sun_path limit")
}

// closeListener closes and unlinks the socket and removes its directory.
func (s *relaySession) closeListener() {
	s.once.Do(func() {
		_ = s.ln.Close()
		_ = os.RemoveAll(s.dir)
	})
}

// acceptRelay accepts exactly one connection and authenticates it as the
// relay this session launched: same euid by kernel credential, a launchd
// child running exactly the canonical image as DashboardRelayCommand on
// this socket, and the session nonce.
func acceptRelay(ctx context.Context, s *relaySession, canonical string) (*net.UnixConn, wsproctree.ProcInfo, error) {
	deadline := time.Now().Add(relayConnectBudget)
	stop := relayBindDeadline(ctx, s.ln, deadline)
	conn, err := s.ln.AcceptUnix()
	stop()
	if err != nil {
		return nil, wsproctree.ProcInfo{}, err
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	stopConn := relayBindDeadline(ctx, conn, deadline)
	defer stopConn()
	uid, pid, err := unixPeer(conn)
	if err != nil {
		return nil, wsproctree.ProcInfo{}, err
	}
	if int(uid) != os.Geteuid() {
		return nil, wsproctree.ProcInfo{}, fmt.Errorf("peer uid %d is not this user", uid)
	}
	pctx, cancel := context.WithTimeout(ctx, relayProofTimeout)
	p, found, err := relayInspect(pctx, pid)
	cancel()
	switch {
	case err != nil:
		return nil, p, fmt.Errorf("inspect relay pid %d: %w", pid, err)
	case !found || p.Zombie || p.PID != pid:
		return nil, p, fmt.Errorf("relay pid %d is not alive", pid)
	case p.UID != procOwner() || p.Birth == "" || p.PPID != 1:
		return nil, p, fmt.Errorf("relay pid %d is not a same-user launchd job", pid)
	case p.ImagePath == "" || p.ImagePath != canonical:
		return nil, p, fmt.Errorf("relay pid %d does not run the published image", pid)
	case !p.CmdlineKnown || len(p.Cmdline) < 3 || p.Cmdline[1] != wsproctree.DashboardRelayCommand || p.Cmdline[2] != s.sock:
		return nil, p, fmt.Errorf("relay pid %d does not carry this launch's relay role", pid)
	}
	hello := make([]byte, relayHelloSize)
	if _, err := io.ReadFull(conn, hello); err != nil {
		return nil, p, fmt.Errorf("relay hello: %w", err)
	}
	if string(hello[:4]) != relayHelloMagic || subtle.ConstantTimeCompare(hello[4:], s.nonce) != 1 {
		return nil, p, errors.New("relay hello does not match this launch")
	}
	ok = true
	return conn, p, nil
}

// grantRelay sends the descriptor grant, reads the relay's report, proves a
// reported pid while the relay still parents it, and only then confirms it.
// Every post-grant failure withholds the confirm, so the relay stops its
// child, and returns an error: no second launch is granted. See relayLaunch
// for the result convention.
func grantRelay(ctx context.Context, conn *net.UnixConn, relay wsproctree.ProcInfo, canonical, sum string, stdin, stdout, errLog *os.File) (*launchHandle, string, error) {
	notifyR, notifyW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Sprintf("exit-notify pipe: %v", err), nil
	}
	keep := false
	defer func() {
		if !keep {
			_ = notifyR.Close()
		}
	}()
	if stdin == nil {
		null, err := os.Open(os.DevNull)
		if err != nil {
			_ = notifyW.Close()
			return nil, fmt.Sprintf("open %s: %v", os.DevNull, err), nil
		}
		defer null.Close()
		stdin = null
	}
	if err := ctx.Err(); err != nil {
		_ = notifyW.Close()
		return nil, fmt.Sprintf("start ended before the relay grant: %v", err), nil
	}
	stop := relayBindDeadline(ctx, conn, time.Now().Add(relayReportTimeout))
	defer stop()
	ackWait := uint32(math.MaxUint32)
	if d, ok := ctx.Deadline(); ok {
		ackWait = uint32(min(max(time.Until(d).Milliseconds(), 0), math.MaxUint32))
	}
	grant := make([]byte, 0, relayGrantSize)
	grant = append(grant, relayGrantMagic...)
	grant = binary.BigEndian.AppendUint32(grant, ackWait)
	grant = append(grant, sum...)
	if len(grant) != relayGrantSize {
		_ = notifyW.Close()
		return nil, "", fmt.Errorf("malformed image hash")
	}
	rights := unix.UnixRights(int(stdin.Fd()), int(stdout.Fd()), int(errLog.Fd()), int(notifyW.Fd()))
	n, _, err := conn.WriteMsgUnix(grant, rights, nil)
	_ = notifyW.Close() // the daemon owns the only writer from here
	if err != nil && n == 0 {
		return nil, fmt.Sprintf("relay grant not delivered: %v", err), nil
	}
	// Handoff: the relay may start a daemon from here on.
	decline := func(cause error) (*launchHandle, string, error) {
		// Without a confirm the relay stops its unreaped child; the
		// starter never signals an unconfirmed pid itself.
		_ = conn.Close()
		if eerr := relayNotifyEOF(ctx, notifyR, relayAbortWait); eerr != nil {
			return nil, "", fmt.Errorf("%w; relay-launched dashboard exit not proven: %w", cause, eerr)
		}
		return nil, "", cause
	}
	if err == nil && n < len(grant) {
		_, err = conn.Write(grant[n:])
	}
	if err != nil {
		return decline(fmt.Errorf("dashboard relay grant: %w", err))
	}
	report := make([]byte, relayReportSize)
	if _, err := io.ReadFull(conn, report); err != nil {
		return decline(fmt.Errorf("dashboard relay report: %w", err))
	}
	pid := binary.BigEndian.Uint64(report[4:])
	switch {
	case string(report[:4]) == relayReportFail && pid == 0:
		if eerr := relayNotifyEOF(ctx, notifyR, relayAbortWait); eerr != nil {
			return nil, "", fmt.Errorf("dashboard relay reported a failed start but the exit-notify writer stayed open: %w", eerr)
		}
		return nil, "relay could not start the dashboard", nil
	case string(report[:4]) != relayReportPID || pid <= 1 || pid > math.MaxInt32:
		return decline(errors.New("malformed dashboard relay report"))
	}
	p, err := proveRelayDaemon(ctx, int(pid), relay.PID, canonical)
	if err != nil {
		fmt.Fprintf(errLog, "ws-mcp: relay-reported dashboard pid %d is unproven; launch declined: %v\n", pid, err)
		return decline(fmt.Errorf("relay-reported dashboard pid %d is unproven: %w", pid, err))
	}
	if err := writeRelayFrame(conn, relayConfirm, int(pid)); err != nil {
		return decline(fmt.Errorf("confirm dashboard pid %d to the relay: %w", pid, err))
	}
	keep = true
	return newRelayLaunch(relayChild{pid: p.PID, birth: p.Birth, uid: p.UID, image: p.ImagePath, notify: notifyR}), "", nil
}

// proveRelayDaemon proves the relay-reported pid is the relay's live
// same-user child running the canonical image as a relay-marked dashboard.
func proveRelayDaemon(ctx context.Context, pid, relayPID int, canonical string) (wsproctree.ProcInfo, error) {
	pctx, cancel := context.WithTimeout(ctx, relayProofTimeout)
	defer cancel()
	p, found, err := relayInspect(pctx, pid)
	switch {
	case err != nil:
		return p, err
	case !found || p.Zombie || p.PID != pid:
		return p, errors.New("not alive")
	case p.UID != procOwner() || p.Birth == "" || p.PPID != relayPID:
		return p, errors.New("not a same-user child of the relay")
	case p.ImagePath == "" || p.ImagePath != canonical:
		return p, errors.New("not the published image")
	case !p.CmdlineKnown || len(p.Cmdline) < 1+relayDaemonFlags || p.Cmdline[1] != "dashboard" || p.Cmdline[2] != RelayFDFlag:
		return p, errors.New("not a relay-launched dashboard")
	}
	return p, nil
}

// relayNotifyEOF waits for r to reach EOF for at most wait within ctx; nil
// proves no process holds the exit-notify writer any more.
func relayNotifyEOF(ctx context.Context, r *os.File, wait time.Duration) error {
	stop := relayBindDeadline(ctx, r, time.Now().Add(wait))
	defer stop()
	if _, err := io.Copy(io.Discard, r); err != nil {
		return errors.Join(err, ctx.Err())
	}
	return nil
}

// writeRelayFrame writes one fixed-size report or confirm frame.
func writeRelayFrame(conn net.Conn, kind string, pid int) error {
	_, err := conn.Write(binary.BigEndian.AppendUint64([]byte(kind), uint64(pid)))
	return err
}
