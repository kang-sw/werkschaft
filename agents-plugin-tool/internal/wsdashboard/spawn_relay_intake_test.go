package wsdashboard

// runRelayIntake over a synthetic environment: the attestation
// descriptor is one end of a net.Pipe, the ancestry proof/commit is
// injected, and the relay side is driven with SendRelayAttestation.
// No real descriptor, process table, or launchd job is touched.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const relayIntakeKillsDisabled = "cutover kills disabled"

type relayIntakeFake struct {
	mu        sync.Mutex
	status    wsproctree.RelayParentStatus
	classErr  error
	acceptErr error // returned by accept after it records the record
	notifyErr error
	openErr   error
	now       func() time.Time

	daemonConn net.Conn
	relayConn  net.Conn

	records   [][]byte
	rejects   []string
	opened    int
	notified  int
	committed chan struct{} // closed when accept commits successfully
	stderr    bytes.Buffer
}

func newRelayIntakeFake(t *testing.T, status wsproctree.RelayParentStatus) *relayIntakeFake {
	t.Helper()
	daemon, relay := net.Pipe()
	t.Cleanup(func() {
		_ = daemon.Close()
		_ = relay.Close()
	})
	if err := relay.SetReadDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	return &relayIntakeFake{status: status, daemonConn: daemon, relayConn: relay, committed: make(chan struct{})}
}

func (f *relayIntakeFake) env() relayIntakeEnv {
	return relayIntakeEnv{
		stderr: &f.stderr,
		classify: func(context.Context) (wsproctree.RelayParentStatus, wsproctree.ProcInfo, error) {
			return f.status, wsproctree.ProcInfo{PID: 250}, f.classErr
		},
		accept: func(_ context.Context, rec []byte) error {
			f.mu.Lock()
			f.records = append(f.records, append([]byte(nil), rec...))
			f.mu.Unlock()
			if f.acceptErr != nil {
				return f.acceptErr
			}
			if _, _, err := wsproctree.DecodeRelayAttestation(rec); err != nil {
				return fmt.Errorf("%w: %v", wsproctree.ErrRelayAttestationRejected, err)
			}
			close(f.committed)
			return nil
		},
		reject: func(reason string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.rejects = append(f.rejects, reason)
			return fmt.Errorf("%w: %s", wsproctree.ErrRelayAttestationRejected, reason)
		},
		openAttestation: func() (net.Conn, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.opened++
			if f.openErr != nil {
				return nil, f.openErr
			}
			return f.daemonConn, nil
		},
		keepNotify: func() error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.notified++
			return f.notifyErr
		},
		now: f.now,
	}
}

// run starts the intake in the background and returns a join that
// yields the stripped args.
func (f *relayIntakeFake) run(t *testing.T, args []string) func() []string {
	t.Helper()
	done := make(chan struct{})
	var out []string
	env := f.env()
	go func() {
		defer close(done)
		out = runRelayIntake(args, env)
	}()
	return func() []string {
		t.Helper()
		wstestutil.WaitSignal(t, "relay intake returned", done)
		return out
	}
}

// relayExpectNoAck asserts the daemon closed the socket without an ack.
func relayExpectNoAck(t *testing.T, relay net.Conn) {
	t.Helper()
	var b [1]byte
	if n, err := relay.Read(b[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("relay read = %d %x %v; want EOF without ack", n, b[:n], err)
	}
}

func TestRelayIntakeAcceptAcksOnlyAfterCommit(t *testing.T) {
	for _, notifyErr := range []error{nil, errors.New("fd 4 is not a pipe")} {
		t.Run(fmt.Sprintf("notify err %v", notifyErr), func(t *testing.T) {
			f := newRelayIntakeFake(t, wsproctree.RelayParentRelay)
			f.notifyErr = notifyErr
			join := f.run(t, []string{RelayFDFlag, "--port", "0"})
			if err := SendRelayAttestation(f.relayConn, 299, "1766000000.123456", wstestutil.WaitDeadline(t)); err != nil {
				t.Fatalf("SendRelayAttestation: %v", err)
			}
			// The ack happened-after accept's commit (synchronous pipe).
			select {
			case <-f.committed:
			default:
				t.Fatal("ack arrived before the attestation was committed")
			}
			if got := join(); !reflect.DeepEqual(got, []string{"--port", "0"}) {
				t.Fatalf("args = %q, want relay marker stripped", got)
			}
			if len(f.records) != 1 || len(f.rejects) != 0 || f.notified != 1 || f.opened != 1 {
				t.Fatalf("records=%d rejects=%q notified=%d opened=%d", len(f.records), f.rejects, f.notified, f.opened)
			}
			if pid, birth, err := wsproctree.DecodeRelayAttestation(f.records[0]); err != nil || pid != 299 || birth != "1766000000.123456" {
				t.Fatalf("accepted record = %d %q %v", pid, birth, err)
			}
			if logged := f.stderr.String(); (notifyErr != nil) != (logged != "") || strings.Contains(logged, relayIntakeKillsDisabled) {
				t.Fatalf("stderr = %q (notify err %v)", logged, notifyErr)
			}
		})
	}
}

func TestRelayIntakeRejectionClosesWithoutAckAndLogs(t *testing.T) {
	past := func() time.Time { return time.Unix(0, 0) } // read deadline already expired
	cases := []struct {
		name       string
		setup      func(f *relayIntakeFake)
		relay      func(t *testing.T, relay net.Conn)
		wantAccept int
		wantReject int  // direct reject calls (accept commits its own)
		noNewBlock bool // an earlier commit stands; no kills-disabled diagnostic
	}{
		{"proof rejected", func(f *relayIntakeFake) {
			f.acceptErr = fmt.Errorf("%w: stale birth", wsproctree.ErrRelayAttestationRejected)
		}, func(t *testing.T, relay net.Conn) {
			if err := SendRelayAttestation(relay, 299, "b", wstestutil.WaitDeadline(t)); err == nil {
				t.Fatal("SendRelayAttestation succeeded over a rejected attestation")
			}
		}, 1, 0, false},
		{"malformed record", nil, func(t *testing.T, relay net.Conn) {
			rec := make([]byte, wsproctree.RelayAttestationRecordSize)
			copy(rec, "XXXX")
			if _, err := relay.Write(rec); err != nil {
				t.Fatal(err)
			}
			relayExpectNoAck(t, relay)
		}, 1, 0, false},
		{"truncated record", nil, func(t *testing.T, relay net.Conn) {
			if _, err := relay.Write([]byte("WSRA")); err != nil {
				t.Fatal(err)
			}
			_ = relay.Close()
		}, 0, 1, false},
		{"record read deadline", func(f *relayIntakeFake) { f.now = past }, func(t *testing.T, relay net.Conn) {
			relayExpectNoAck(t, relay)
		}, 0, 1, false},
		{"descriptor missing", func(f *relayIntakeFake) { f.openErr = errors.New("fd 3: bad file descriptor") }, nil, 0, 1, false},
		{"already committed", func(f *relayIntakeFake) { f.acceptErr = wsproctree.ErrRelayAncestryCommitted }, func(t *testing.T, relay net.Conn) {
			if err := SendRelayAttestation(relay, 299, "b", wstestutil.WaitDeadline(t)); err == nil {
				t.Fatal("SendRelayAttestation succeeded without a fresh commit")
			}
		}, 1, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelayIntakeFake(t, wsproctree.RelayParentRelay)
			if tc.setup != nil {
				tc.setup(f)
			}
			join := f.run(t, []string{RelayFDFlag})
			if tc.relay != nil {
				tc.relay(t, f.relayConn)
			}
			if got := join(); len(got) != 0 {
				t.Fatalf("args = %q, want empty", got)
			}
			select {
			case <-f.committed:
				t.Fatal("rejected intake committed an attestation")
			default:
			}
			if len(f.records) != tc.wantAccept || len(f.rejects) != tc.wantReject {
				t.Fatalf("accept calls=%d reject calls=%q; want %d/%d", len(f.records), f.rejects, tc.wantAccept, tc.wantReject)
			}
			if logged := f.stderr.String(); logged == "" {
				t.Fatal("rejection was not logged to stderr")
			} else if strings.Contains(logged, relayIntakeKillsDisabled) == tc.noNewBlock {
				t.Fatalf("rejection log %q: kills-disabled diagnostic expected=%v", logged, !tc.noNewBlock)
			}
		})
	}
	t.Run("ack write fails after commit", func(t *testing.T) {
		f := newRelayIntakeFake(t, wsproctree.RelayParentRelay)
		join := f.run(t, []string{RelayFDFlag})
		rec, err := wsproctree.EncodeRelayAttestation(299, "b")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.relayConn.Write(rec); err != nil {
			t.Fatal(err)
		}
		_ = f.relayConn.Close() // relay gone before reading the ack
		join()
		wstestutil.WaitSignal(t, "attestation committed", f.committed)
		if len(f.rejects) != 0 || f.stderr.Len() == 0 || strings.Contains(f.stderr.String(), relayIntakeKillsDisabled) {
			t.Fatalf("rejects=%q stderr=%q; want logged ack failure without rejection", f.rejects, f.stderr.String())
		}
	})
}

func TestRelayIntakeParentStatusRouting(t *testing.T) {
	cases := []struct {
		name       string
		status     wsproctree.RelayParentStatus
		args       []string
		wantArgs   []string
		wantOpen   int
		wantNotify int
		wantReject int
		wantEOF    bool
	}{
		{"unmarked non-relay is untouched", wsproctree.RelayParentNotRelay, []string{"--port", "0"}, []string{"--port", "0"}, 0, 0, 0, false},
		{"unmarked unverifiable is untouched", wsproctree.RelayParentUnverifiable, nil, nil, 0, 0, 0, false},
		{"marker only as first token", wsproctree.RelayParentNotRelay, []string{"--port", RelayFDFlag}, []string{"--port", RelayFDFlag}, 0, 0, 0, false},
		{"unmarked under relay rejects without fds", wsproctree.RelayParentRelay, []string{"--port", "0"}, []string{"--port", "0"}, 0, 0, 1, false},
		{"marked non-relay closes socket", wsproctree.RelayParentNotRelay, []string{RelayFDFlag, "--port", "0"}, []string{"--port", "0"}, 1, 1, 0, true},
		{"marked unverifiable closes and rejects", wsproctree.RelayParentUnverifiable, []string{RelayFDFlag}, []string{}, 1, 1, 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelayIntakeFake(t, tc.status)
			if tc.status == wsproctree.RelayParentUnverifiable {
				f.classErr = errors.New("kernel parent exited")
			}
			join := f.run(t, tc.args)
			if tc.wantEOF {
				relayExpectNoAck(t, f.relayConn)
			}
			got := join()
			if len(got) != len(tc.wantArgs) || (len(got) > 0 && !reflect.DeepEqual(got, tc.wantArgs)) {
				t.Fatalf("args = %q, want %q", got, tc.wantArgs)
			}
			if f.opened != tc.wantOpen || f.notified != tc.wantNotify || len(f.rejects) != tc.wantReject || len(f.records) != 0 {
				t.Fatalf("opened=%d notified=%d rejects=%q accepts=%d; want %d/%d/%d/0",
					f.opened, f.notified, f.rejects, len(f.records), tc.wantOpen, tc.wantNotify, tc.wantReject)
			}
			if logged := f.stderr.String(); (tc.wantReject > 0) != strings.Contains(logged, relayIntakeKillsDisabled) {
				t.Fatalf("stderr = %q; kills-disabled diagnostic expected=%v", logged, tc.wantReject > 0)
			}
		})
	}
}
