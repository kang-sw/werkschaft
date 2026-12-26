package wsdashboard

// Relay process side of the macOS launchd relay launch (see
// spawn_relay_darwin.go for the protocol). The relay is the job's only
// process-group member; it starts exactly one setsid dashboard from its own
// executable, waits for the starter to confirm the reported pid, hands the
// daemon the starter attestation, and boots out its own job. A daemon the
// starter never confirms is killed while it is still this relay's unreaped
// child.

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

const (
	// relayDialTimeout bounds connecting to the starter's socket.
	relayDialTimeout = 5 * time.Second
	// relayGrantTimeout bounds peer proof, hello, and the grant.
	relayGrantTimeout = 10 * time.Second
	// relayMaxAckWait caps the starter-sent attestation ack wait so the
	// relay always reaches its self-bootout.
	relayMaxAckWait = 30 * time.Second
)

var relaySumPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// relayFiles are the granted descriptors, in grant order.
type relayFiles struct{ stdin, stdout, stderr, notify *os.File }

func (f relayFiles) close() {
	for _, x := range []*os.File{f.stdin, f.stdout, f.stderr, f.notify} {
		if x != nil {
			_ = x.Close()
		}
	}
}

// DashboardRelayMain runs the private macOS relay subcommand with argv
// [socket, nonce hex, own label, dashboard flags...] (relayJobArgv; the
// flags carry no "dashboard" role). It logs failures to stderr (the job's
// dashboard.stderr.log) and boots out its own job last.
func DashboardRelayMain(args []string) error {
	if len(args) < 3 {
		err := errors.New("dashboard-relay: missing arguments")
		fmt.Fprintln(os.Stderr, "ws-mcp", err)
		return err
	}
	label := args[2]
	sock, nonce, flags, err := parseRelayArgs(args)
	if err == nil {
		err = runRelay(sock, nonce, flags)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ws-mcp dashboard-relay:", err)
	}
	if launchctl, lerr := exec.LookPath("launchctl"); lerr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*launchctlTimeout)
		defer cancel()
		// Booting out the running job ends this process.
		if berr := relaySelfBootout(ctx, launchctl, launchdDomain(), label, os.Getpid()); berr != nil {
			fmt.Fprintln(os.Stderr, "ws-mcp dashboard-relay: self bootout:", berr)
		}
	}
	return err
}

// parseRelayArgs validates the relay job's argv[2:] and returns its socket,
// nonce and the dashboard flags.
func parseRelayArgs(args []string) (sock string, nonce []byte, flags []string, err error) {
	if len(args) < 3 {
		return "", nil, nil, errors.New("dashboard-relay: missing arguments")
	}
	sock, nonceHex, label := args[0], args[1], args[2]
	nonce, nerr := hex.DecodeString(nonceHex)
	switch {
	case nerr != nil || len(nonce) != relayNonceSize:
		return "", nil, nil, errors.New("dashboard-relay: malformed nonce")
	case !relayLabelPattern.MatchString(label) && !relayTestLabelPattern.MatchString(label):
		return "", nil, nil, errors.New("dashboard-relay: malformed label")
	case !filepath.IsAbs(sock) || filepath.Base(sock) != relaySocketName || len(sock) >= relaySunPathMax:
		return "", nil, nil, errors.New("dashboard-relay: malformed socket path")
	}
	return sock, nonce, args[3:], nil
}

func runRelay(sock string, nonce []byte, flags []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), relayDialTimeout+relayGrantTimeout)
	defer cancel()
	d := net.Dialer{Timeout: relayDialTimeout}
	c, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return fmt.Errorf("connect starter: %w", err)
	}
	conn := c.(*net.UnixConn)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(relayGrantTimeout))
	uid, pid, err := unixPeer(conn)
	if err != nil {
		return fmt.Errorf("starter credential: %w", err)
	}
	if int(uid) != os.Geteuid() {
		return fmt.Errorf("starter uid %d is not this user", uid)
	}
	starter, err := wsproctree.ProveRelayStarter(ctx, pid)
	if err != nil {
		return err
	}
	if _, err := conn.Write(append([]byte(relayHelloMagic), nonce...)); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	return relayHandoff(conn, starter.PID, starter.Birth, flags, startRelayDaemon)
}

// relayStarted is the relay's started daemon. Until release it is the
// relay's unreaped child, so its pid cannot be reused and stop may signal it.
type relayStarted struct {
	pid     int
	attest  net.Conn // relay end of the attestation socketpair; nil if unusable
	stop    func() error
	release func() error
}

type relayStartFunc func(files relayFiles, sum string, flags []string) (relayStarted, error)

// relayHandoff runs the relay side after the hello: receive the grant,
// start the daemon, report its pid, await the starter's confirm (bounded by
// relayGrantTimeout), and only then attest. Without the confirm the daemon
// is stopped before its attestation channel closes.
func relayHandoff(conn *net.UnixConn, starterPID int, starterBirth string, flags []string, start relayStartFunc) error {
	_ = conn.SetDeadline(time.Now().Add(relayGrantTimeout))
	files, sum, ackWait, err := recvRelayGrant(conn)
	if err != nil {
		// Every received descriptor is closed: no daemon can exist.
		_ = writeRelayFrame(conn, relayReportFail, 0)
		return err
	}
	d, err := start(files, sum, flags)
	files.close() // the daemon owns its copies
	if err != nil {
		_ = writeRelayFrame(conn, relayReportFail, 0)
		return fmt.Errorf("start dashboard: %w", err)
	}
	if err := relayAwaitConfirm(conn, d.pid); err != nil {
		kerr := d.stop()
		if d.attest != nil {
			_ = d.attest.Close()
		}
		_ = d.release()
		return fmt.Errorf("dashboard pid %d was not confirmed by the starter and was stopped: %w", d.pid, errors.Join(err, kerr))
	}
	_ = d.release() // launchd reaps the daemon after this relay exits
	if d.attest == nil {
		return fmt.Errorf("dashboard pid %d attestation channel unavailable", d.pid)
	}
	defer d.attest.Close()
	if err := SendRelayAttestation(d.attest, starterPID, starterBirth, time.Now().Add(min(ackWait, relayMaxAckWait))); err != nil {
		return fmt.Errorf("dashboard pid %d attestation: %w", d.pid, err)
	}
	return nil
}

// relayAwaitConfirm reports pid and reads the starter's confirm for exactly
// that pid.
func relayAwaitConfirm(conn *net.UnixConn, pid int) error {
	if err := writeRelayFrame(conn, relayReportPID, pid); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	confirm := make([]byte, relayReportSize)
	if _, err := io.ReadFull(conn, confirm); err != nil {
		return fmt.Errorf("confirm: %w", err)
	}
	if string(confirm[:4]) != relayConfirm || binary.BigEndian.Uint64(confirm[4:]) != uint64(pid) {
		return errors.New("malformed confirm")
	}
	return nil
}

// recvRelayGrant reads exactly one grant with exactly relayGrantFDs
// descriptors. Any surplus, truncation, or malformed payload closes every
// received descriptor.
func recvRelayGrant(conn *net.UnixConn) (relayFiles, string, time.Duration, error) {
	buf := make([]byte, relayGrantSize)
	oob := make([]byte, unix.CmsgSpace(4*(relayGrantFDs+4)))
	n, oobn, flags, _, err := conn.ReadMsgUnix(buf, oob)
	var fds []int
	if oobn > 0 {
		msgs, perr := unix.ParseSocketControlMessage(oob[:oobn])
		for i := range msgs {
			got, rerr := unix.ParseUnixRights(&msgs[i])
			if rerr == nil {
				fds = append(fds, got...)
			}
		}
		if err == nil && perr != nil {
			err = perr
		}
	}
	for _, fd := range fds {
		unix.CloseOnExec(fd)
	}
	fail := func(e error) (relayFiles, string, time.Duration, error) {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return relayFiles{}, "", 0, e
	}
	switch {
	case err != nil:
		return fail(fmt.Errorf("grant: %w", err))
	case flags&unix.MSG_CTRUNC != 0 || len(fds) != relayGrantFDs:
		return fail(fmt.Errorf("grant carried %d descriptors (truncated=%t)", len(fds), flags&unix.MSG_CTRUNC != 0))
	}
	if n < len(buf) {
		if _, err := io.ReadFull(conn, buf[n:]); err != nil {
			return fail(fmt.Errorf("grant: %w", err))
		}
	}
	sum := string(buf[8:])
	if string(buf[:4]) != relayGrantMagic || !relaySumPattern.MatchString(sum) {
		return fail(errors.New("malformed grant"))
	}
	want := []uint16{unix.S_IFIFO | unix.S_IFCHR, unix.S_IFIFO, unix.S_IFREG | unix.S_IFCHR, unix.S_IFIFO}
	for i, fd := range fds {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return fail(fmt.Errorf("granted descriptor %d: %w", i, err))
		}
		if !relayModeAllowed(st.Mode&unix.S_IFMT, want[i]) {
			return fail(fmt.Errorf("granted descriptor %d has unexpected type %#o", i, st.Mode&unix.S_IFMT))
		}
	}
	files := relayFiles{
		stdin:  os.NewFile(uintptr(fds[0]), "stdin"),
		stdout: os.NewFile(uintptr(fds[1]), "stdout"),
		stderr: os.NewFile(uintptr(fds[2]), "stderr"),
		notify: os.NewFile(uintptr(fds[3]), "exit-notify"),
	}
	return files, sum, time.Duration(binary.BigEndian.Uint32(buf[4:8])) * time.Millisecond, nil
}

// relayModeAllowed matches one S_IFMT value against a set built by OR-ing
// distinct file types (S_IFIFO|S_IFCHR means either).
func relayModeAllowed(mode, set uint16) bool {
	for _, t := range []uint16{unix.S_IFIFO, unix.S_IFCHR, unix.S_IFREG} {
		if set&t == t && mode == t {
			return true
		}
	}
	return false
}

// startRelayDaemon starts the relay's only permitted child: this same
// executable as a relay-marked dashboard in its own session, with the
// granted stdio, the attestation socketpair end at fd 3, and the starter's
// exit-notify writer at fd 4. args are the job's dashboard flags; this adds
// the only "dashboard" role (TestSelfSpawnGuard pins the argv shape).
func startRelayDaemon(files relayFiles, sum string, args []string) (relayStarted, error) {
	self, err := os.Executable()
	if err != nil {
		return relayStarted{}, err
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return relayStarted{}, fmt.Errorf("attestation socketpair: %w", err)
	}
	unix.CloseOnExec(pair[0])
	unix.CloseOnExec(pair[1])
	relayEnd := os.NewFile(uintptr(pair[0]), "relay-attestation")
	daemonEnd := os.NewFile(uintptr(pair[1]), "daemon-attestation")
	defer daemonEnd.Close()
	defer relayEnd.Close()
	cmd := exec.Command(self, "dashboard", RelayFDFlag)
	cmd.Args = append(cmd.Args, args...)
	cmd.Dir, _ = os.Getwd()
	cmd.Env = append(cmd.Environ(), wsexecidentity.ExpectedEnvironment+"="+sum)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = files.stdin, files.stdout, files.stderr
	cmd.ExtraFiles = []*os.File{daemonEnd, files.notify}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return relayStarted{}, err
	}
	d := relayStarted{pid: cmd.Process.Pid, stop: cmd.Process.Kill, release: cmd.Process.Release}
	if attest, err := net.FileConn(relayEnd); err == nil {
		d.attest = attest
	} // else the daemon's intake sees EOF and records the rejection
	return d, nil
}
