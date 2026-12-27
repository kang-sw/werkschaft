//go:build darwin

package wsdashboard

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

// AcceptDashboardRelay runs the relay attestation intake for a
// "dashboard" daemon and returns args with RelayFDFlag stripped. Call
// it once, first thing in the process for the dashboard subcommand,
// before the executable identity handshake and any flag parsing.
// Unmarked starts never touch fd 3 or fd 4.
func AcceptDashboardRelay(args []string) []string {
	return runRelayIntake(args, relayIntakeEnv{
		stderr:          os.Stderr,
		classify:        wsproctree.ClassifyRelayParent,
		accept:          wsproctree.AcceptRelayAttestation,
		reject:          wsproctree.RejectRelayAttestation,
		openAttestation: openRelayAttestationFD,
		keepNotify:      keepRelayNotifyFD,
	})
}

// openRelayAttestationFD validates the marked fd 3 as a stream socket
// and converts it into a net.Conn (a dup with deadlines), closing the
// original descriptor. A non-socket descriptor is only marked
// close-on-exec, never closed or read.
func openRelayAttestationFD() (net.Conn, error) {
	var st unix.Stat_t
	if err := unix.Fstat(relayAttestationFD, &st); err != nil {
		return nil, fmt.Errorf("fd %d: %w", relayAttestationFD, err)
	}
	unix.CloseOnExec(relayAttestationFD)
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return nil, fmt.Errorf("fd %d is not a socket (mode %#o)", relayAttestationFD, st.Mode&unix.S_IFMT)
	}
	f := os.NewFile(uintptr(relayAttestationFD), "relay-attestation")
	defer f.Close()
	typ, err := unix.GetsockoptInt(relayAttestationFD, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return nil, fmt.Errorf("fd %d socket type: %w", relayAttestationFD, err)
	}
	if typ != unix.SOCK_STREAM {
		return nil, fmt.Errorf("fd %d socket type %d is not SOCK_STREAM", relayAttestationFD, typ)
	}
	conn, err := net.FileConn(f)
	if err != nil {
		return nil, fmt.Errorf("fd %d: %w", relayAttestationFD, err)
	}
	if _, ok := conn.(*net.UnixConn); !ok {
		conn.Close()
		return nil, fmt.Errorf("fd %d is not an AF_UNIX socket", relayAttestationFD)
	}
	return conn, nil
}

// keepRelayNotifyFD marks the marked fd 4 close-on-exec so holders and
// agents never inherit the starter's exit-notify writer, and leaves it
// open (never wrapped in an *os.File, so no finalizer can close it)
// until this process exits.
func keepRelayNotifyFD() error {
	var st unix.Stat_t
	if err := unix.Fstat(relayNotifyFD, &st); err != nil {
		return fmt.Errorf("fd %d: %w", relayNotifyFD, err)
	}
	unix.CloseOnExec(relayNotifyFD)
	if st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return fmt.Errorf("fd %d is not a pipe (mode %#o)", relayNotifyFD, st.Mode&unix.S_IFMT)
	}
	return nil
}
