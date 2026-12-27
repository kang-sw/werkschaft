package wsdashboard

// Dashboard-side intake of a relay starter attestation. A relay
// process (argv[1] == wsproctree.DashboardRelayCommand) that
// fork/execs the dashboard daemon passes two inherited descriptors and
// marks them with RelayFDFlag as the first argument after "dashboard":
//
//	fd 3  AF_UNIX SOCK_STREAM socketpair end (daemon side). The relay
//	      writes exactly one wsproctree relay attestation record
//	      (wsproctree.RelayAttestationRecordSize bytes) and waits for
//	      the single wsproctree.RelayAttestationAck byte, which the
//	      daemon sends only after the attestation is committed.
//	fd 4  write end of the starter's exit-notify pipe. The daemon marks
//	      it close-on-exec and keeps it open until process exit, so the
//	      starter sees EOF exactly when the daemon exits.
//
// No PID ever travels in argv or env. Intake runs before the executable
// identity handshake (the relay is still waiting for the ack, so the
// daemon's kernel parent is still the relay) and before dashboard.lock.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

// RelayFDFlag is the private first token after "dashboard" marking the
// relay-passed descriptors (fd 3 attestation socket, fd 4 exit-notify
// pipe writer). AcceptDashboardRelay strips it before flag parsing.
const RelayFDFlag = "--relay-fds"

// Relay descriptor numbers in the daemon (exec.Cmd ExtraFiles[0], [1]).
const (
	relayAttestationFD = 3
	relayNotifyFD      = 4
)

const (
	// relayIntakeProofTimeout bounds the parent/starter proof Inspects.
	relayIntakeProofTimeout = 5 * time.Second
	// relayIntakeReadTimeout bounds the wait for the relay's record.
	relayIntakeReadTimeout = 5 * time.Second
	// relayIntakeAckTimeout bounds the ack write.
	relayIntakeAckTimeout = 2 * time.Second
)

// relayIntakeEnv is the injectable surface of runRelayIntake: the
// process-ancestry proof and commit (wsproctree in production) and the
// descriptor plumbing (fd 3 / fd 4 in production).
type relayIntakeEnv struct {
	stderr   io.Writer
	classify func(context.Context) (wsproctree.RelayParentStatus, wsproctree.ProcInfo, error)
	accept   func(context.Context, []byte) error
	reject   func(reason string) error
	// openAttestation takes ownership of the marked attestation socket
	// and returns it as a connection; the descriptor is closed (or at
	// least close-on-exec) on every return.
	openAttestation func() (net.Conn, error)
	// keepNotify marks the exit-notify writer close-on-exec and keeps
	// it open for the process lifetime.
	keepNotify func() error
	now        func() time.Time
}

// runRelayIntake strips RelayFDFlag from args and performs the intake:
//
//   - unmarked, parent not a proven relay: nothing; descriptors untouched.
//   - unmarked, parent a proven relay: commit the rejected
//     (kills-disabled) ancestry; the descriptors are not touched.
//   - marked, parent a proven relay: read one record, commit the
//     accepted attestation (or the rejection on any proof failure), and
//     ack only after an accepted commit.
//   - marked, parent proven not a relay: ignore and close the socket.
//   - marked, parent exited/reparented/unverifiable: commit the
//     rejected ancestry and close the socket (fail closed).
//
// Every rejection is written to stderr (the daemon's stderr log).
func runRelayIntake(args []string, env relayIntakeEnv) []string {
	marked := len(args) > 0 && args[0] == RelayFDFlag
	if marked {
		args = args[1:]
	}
	if env.now == nil {
		env.now = time.Now
	}
	logf := func(format string, a ...any) {
		if env.stderr != nil {
			fmt.Fprintf(env.stderr, "ws-mcp dashboard: "+format+"\n", a...)
		}
	}
	reject := func(reason string) {
		err := env.reject(reason)
		logRelayRejection(logf, reason, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), relayIntakeProofTimeout)
	defer cancel()
	status, parent, perr := env.classify(ctx)
	if !marked {
		if status == wsproctree.RelayParentRelay {
			reject(fmt.Sprintf("relay parent pid %d passed no %s attestation descriptor", parent.PID, RelayFDFlag))
		}
		return args
	}
	if err := env.keepNotify(); err != nil {
		logf("relay exit-notify descriptor unusable: %v", err)
	}
	switch status {
	case wsproctree.RelayParentRelay:
		acceptRelayRecord(env, parent, logf, reject)
	case wsproctree.RelayParentNotRelay:
		logf("ignoring %s: kernel parent pid %d is not a relay", RelayFDFlag, parent.PID)
		if conn, err := env.openAttestation(); err == nil {
			conn.Close()
		}
	default:
		if perr == nil {
			perr = errors.New("relay parent is unverifiable")
		}
		if conn, err := env.openAttestation(); err == nil {
			conn.Close()
		}
		reject(fmt.Sprintf("marked relay launch without a provable relay parent: %v", perr))
	}
	return args
}

func acceptRelayRecord(env relayIntakeEnv, parent wsproctree.ProcInfo, logf func(string, ...any), reject func(string)) {
	conn, err := env.openAttestation()
	if err != nil {
		reject(fmt.Sprintf("relay pid %d attestation descriptor unusable: %v", parent.PID, err))
		return
	}
	defer conn.Close()
	rec := make([]byte, wsproctree.RelayAttestationRecordSize)
	if err := conn.SetReadDeadline(env.now().Add(relayIntakeReadTimeout)); err != nil {
		reject(fmt.Sprintf("relay pid %d attestation read deadline: %v", parent.PID, err))
		return
	}
	if _, err := io.ReadFull(conn, rec); err != nil {
		reject(fmt.Sprintf("relay pid %d attestation record unreadable: %v", parent.PID, err))
		return
	}
	// A fresh proof budget: the record wait must not consume it.
	ctx, cancel := context.WithTimeout(context.Background(), relayIntakeProofTimeout)
	defer cancel()
	if err := env.accept(ctx, rec); err != nil {
		// accept commits the rejection itself on a proof failure.
		logRelayRejection(logf, fmt.Sprintf("relay pid %d attestation", parent.PID), err)
		return
	}
	// The attestation is committed; an ack failure only leaves the
	// relay without confirmation, never widens the exclusion set.
	if err := conn.SetWriteDeadline(env.now().Add(relayIntakeAckTimeout)); err != nil {
		logf("relay pid %d attestation accepted but ack deadline failed: %v", parent.PID, err)
		return
	}
	if _, err := conn.Write([]byte{wsproctree.RelayAttestationAck}); err != nil {
		logf("relay pid %d attestation accepted but ack failed: %v", parent.PID, err)
	}
}

func logRelayRejection(logf func(string, ...any), reason string, err error) {
	switch {
	case errors.Is(err, wsproctree.ErrRelayAncestryCommitted):
		logf("relay attestation outcome ignored (%s): ancestry already committed", reason)
	case err != nil && errors.Is(err, wsproctree.ErrRelayAttestationRejected):
		logf("%v; cutover kills disabled until no older starter remains", err)
	default:
		logf("relay attestation rejected: %s (%v); cutover kills disabled until no older starter remains", reason, err)
	}
}

// SendRelayAttestation is the relay-side half of the handshake: it
// writes one record for the proven starter incarnation (see
// wsproctree.ProveRelayStarter) to conn and waits for the daemon's
// single ack byte, all bounded by deadline. A nil return means the
// daemon committed the attestation.
func SendRelayAttestation(conn net.Conn, starterPID int, starterBirth string, deadline time.Time) error {
	rec, err := wsproctree.EncodeRelayAttestation(starterPID, starterBirth)
	if err != nil {
		return err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("relay attestation deadline: %w", err)
	}
	if _, err := conn.Write(rec); err != nil {
		return fmt.Errorf("write relay attestation: %w", err)
	}
	var ack [1]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil {
		return fmt.Errorf("await relay attestation ack: %w", err)
	}
	if ack[0] != wsproctree.RelayAttestationAck {
		return fmt.Errorf("unexpected relay attestation ack byte %#x", ack[0])
	}
	return nil
}
