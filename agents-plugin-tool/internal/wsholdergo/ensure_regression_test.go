package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func publishTestCore(t *testing.T, dir string, out *Record) func(context.Context, Endpoint) error {
	t.Helper()
	process, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, e Endpoint) error {
		_, port, _ := net.SplitHostPort(e.Address)
		n, _ := strconv.Atoi(port)
		*out = Record{Schema: 1, ID: e.ID, PID: os.Getpid(), Port: n, Token: e.Token, Kind: e.Kind,
			ProtocolVersion: e.ProtocolVersion, BinaryHash: e.BinaryHash,
			StartedAt: process.started.UTC().Format(time.RFC3339Nano), StartTicks: process.ticks}
		return publishRecord(dir, *out, nil)
	}
}

func TestEnsureConnectionCapacityReturnsAttachError(t *testing.T) {
	root := t.TempDir()
	dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	identity := ExecutableIdentity{Path: exe, Hash: endpoint().BinaryHash}
	owner, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".owner.lock"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	var record Record
	s := testService(t, Options{Limits: Limits{Connections: 1}, Hooks: Hooks{Ready: publishTestCore(t, dir, &record)}})
	client := testClient(t, s) // Exhaust capacity while the authenticated owner lives.
	c, waitOwner, err := ensureLocked(testContext(t), dir, EnsureOptions{CacheDir: root, Executable: identity})
	if c != nil {
		c.Close()
	}
	if c != nil || waitOwner || err == nil {
		t.Fatalf("transient attach lost: client=%v waitOwner=%v err=%v", c != nil, waitOwner, err)
	}
	if _, err := client.List(testContext(t), ListOptions{}); err != nil {
		t.Fatalf("capacity failure changed live owner: %v", err)
	}
}

func TestManagerEmptyDrainingRelaunches(t *testing.T) {
	identity := holderBinary(t)
	for _, redial := range []bool{false, true} {
		t.Run(fmt.Sprintf("redial=%t", redial), func(t *testing.T) {
			root := t.TempDir()
			t.Cleanup(func() { cleanupCore(t, root) })
			dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
			if err != nil {
				t.Fatal(err)
			}
			ownerPath := filepath.Join(dir, identity.Generation()+".owner.lock")
			owner, err := acquireLock(testContext(t), ownerPath, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			var record Record
			release := make(chan struct{})
			var unblock sync.Once
			e := endpoint()
			e.BinaryHash = identity.Hash
			s := testService(t, Options{Endpoint: e, Hooks: Hooks{
				Ready: publishTestCore(t, dir, &record),
				Cleanup: func(context.Context, Endpoint) error {
					<-release
					return guardedUnlink(dir, record, nil)
				},
			}})
			ownerReleased := make(chan struct{})
			go func() { <-s.Done(); owner.Close(); close(ownerReleased) }()
			t.Cleanup(func() {
				unblock.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "original owner released", ownerReleased)
			})
			m, err := NewManager(EnsureOptions{CacheDir: root, Executable: identity})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			cached := testClient(t, s)
			m.client = cached
			s.mu.Lock()
			s.state = "draining"
			s.maybeCloseLocked()
			s.mu.Unlock()
			if redial {
				cached.Close()
			}
			ctx, cancel := context.WithCancel(integrationContext(t))
			defer cancel()
			ended := make(chan struct{})
			var next *Client
			var ensureErr error
			go func() { next, ensureErr = m.Ensure(ctx); close(ended) }()
			t.Cleanup(func() {
				cancel()
				unblock.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "manager ensure joined", ended)
			})
			wstestutil.Wait(t, "manager waits for empty retirement", func() (bool, string) {
				select {
				case <-ended:
					return true, "manager returned"
				default:
				}
				localLocks.Lock()
				defer localLocks.Unlock()
				e := localLocks.entries[ownerPath]
				return e != nil && e.refs == 2, "owner waiter not registered"
			})
			select {
			case <-ended:
				t.Fatalf("cached empty retirement did not wait: %v", ensureErr)
			default:
			}
			start, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".start.lock"), false, nil)
			if err != nil {
				t.Fatal("retirement wait retained startup lock")
			}
			start.Close()
			unblock.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "manager launched next incarnation", ended)
			if ensureErr != nil || next == nil || next.Endpoint().ID == cached.Endpoint().ID {
				t.Fatalf("relaunch client=%v err=%v", next != nil, ensureErr)
			}
		})
	}
}

// A missing record can mean retirement. A retained record with a refused
// listener gets bounded socket retries and then yields to owner-lock waiting
// while preserving the dial error (snazzy-safely-chapter).
func TestEnsureBusyOwnerRetriesRetiringEndpoint(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing-record=%t", missing), func(t *testing.T) {
			root := t.TempDir()
			dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
			if err != nil {
				t.Fatal(err)
			}
			exe, _ := os.Executable()
			identity := ExecutableIdentity{Path: exe, Hash: endpoint().BinaryHash}
			owner, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".owner.lock"), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			if !missing {
				var record Record
				s := testService(t, Options{Hooks: Hooks{Ready: publishTestCore(t, dir, &record)}})
				client := testClient(t, s)
				// Closing the listener triggers retirement while the external
				// owner lock remains held, matching the retiring-holder window.
				s.mu.Lock()
				ln := s.listener
				s.mu.Unlock()
				ln.Close()
				client.Close()
				wstestutil.WaitSignal(t, "retiring service closed", s.Done())
			}
			c, wait, err := ensureLocked(testContext(t), dir, EnsureOptions{CacheDir: root, Executable: identity})
			if c != nil {
				c.Close()
			}
			if c != nil || (missing && (!wait || err != nil)) || (!missing && (!wait || !connectionRefused(err))) {
				t.Fatalf("retirement outcome: client=%v wait=%t err=%v", c != nil, wait, err)
			}
		})
	}
}

// Regression for snazzy-safely-chapter: in a listener-closed / abnormal-exit
// window where the retiring owner holds owner.lock and needs start.lock to
// finish Cleanup before exiting, EnsureHolder must release start.lock, wait on
// owner.lock, and launch the replacement rather than surfacing ECONNREFUSED.
func TestEnsureBusyOwnerWaitsForRetiringOwnerAndRelaunches(t *testing.T) {
	identity := holderBinary(t)
	t.Run("recovers-after-owner-release", func(t *testing.T) {
		root := t.TempDir()
		t.Cleanup(func() { cleanupCore(t, root) })
		dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
		if err != nil {
			t.Fatal(err)
		}
		ownerPath := filepath.Join(dir, identity.Generation()+".owner.lock")
		owner, err := acquireLock(testContext(t), ownerPath, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		var record Record
		e := endpoint()
		e.BinaryHash = identity.Hash
		s := testService(t, Options{Endpoint: e, Hooks: Hooks{
			Ready: publishTestCore(t, dir, &record),
		}})
		client := testClient(t, s)
		s.mu.Lock()
		ln := s.listener
		s.mu.Unlock()
		ln.Close()
		client.Close()
		wstestutil.WaitSignal(t, "retiring service closed", s.Done())

		done := make(chan struct{})
		var next *Client
		var ensureErr error
		go func() {
			defer close(done)
			next, ensureErr = EnsureHolder(integrationContext(t), EnsureOptions{CacheDir: root, Executable: identity})
		}()
		t.Cleanup(func() {
			owner.Close()
			wstestutil.WaitSignal(t, "EnsureHolder joined", done)
			if next != nil {
				next.Close()
			}
		})
		// Wait until EnsureHolder finishes its bounded socket retries, releases
		// start.lock, and registers as a waiter on owner.lock.
		wstestutil.Wait(t, "EnsureHolder waiting on owner.lock", func() (bool, string) {
			select {
			case <-done:
				return true, fmt.Sprintf("returned early: err=%v", ensureErr)
			default:
			}
			localLocks.Lock()
			defer localLocks.Unlock()
			entry := localLocks.entries[ownerPath]
			return entry != nil && entry.refs == 2, "owner waiter not registered"
		})
		select {
		case <-done:
			t.Fatalf("EnsureHolder failed instead of waiting on owner.lock: %v", ensureErr)
		default:
		}
		// Simulate the retiring owner completing Cleanup (which needs start.lock)
		// and releasing owner.lock.
		start, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".start.lock"), false, nil)
		if err != nil {
			t.Fatalf("EnsureHolder held start.lock while waiting on owner.lock: %v", err)
		}
		if err := guardedUnlink(dir, record, nil); err != nil {
			start.Close()
			t.Fatal(err)
		}
		start.Close()
		owner.Close()

		wstestutil.WaitSignal(t, "EnsureHolder relaunched replacement", done)
		if ensureErr != nil || next == nil || next.Endpoint().ID == record.ID {
			t.Fatalf("replacement failed: client=%v err=%v", next != nil, ensureErr)
		}
	})

	t.Run("timeout-preserves-dial-error", func(t *testing.T) {
		root := t.TempDir()
		dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
		if err != nil {
			t.Fatal(err)
		}
		owner, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".owner.lock"), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer owner.Close()
		var record Record
		e := endpoint()
		e.BinaryHash = identity.Hash
		s := testService(t, Options{Endpoint: e, Hooks: Hooks{Ready: publishTestCore(t, dir, &record)}})
		client := testClient(t, s)
		s.mu.Lock()
		ln := s.listener
		s.mu.Unlock()
		ln.Close()
		client.Close()
		wstestutil.WaitSignal(t, "retiring service closed", s.Done())

		c, err := EnsureHolder(testContext(t), EnsureOptions{
			CacheDir:       root,
			Executable:     identity,
			StartupTimeout: 500 * time.Millisecond,
		})
		if c != nil {
			c.Close()
		}
		if !connectionRefused(err) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout lost dial error or deadline: %v", err)
		}
	})
}

func TestOwnerAttachRetryClassification(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		retry bool
	}{
		{"refused", &net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}, true},
		{"missing", fmt.Errorf("dial: %w", os.ErrNotExist), true},
		{"dial-timeout", &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, true},
		{"permission", &net.OpError{Op: "dial", Err: os.ErrPermission}, false},
		{"auth", refusal("authentication", "token mismatch"), false},
		{"malformed", errors.New("invalid holder record"), false},
		{"capacity-eof", io.EOF, false},
		{"hello-timeout", &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryOwnerAttach(tc.err); got != tc.retry {
				t.Fatalf("retry=%t want %t: %v", got, tc.retry, tc.err)
			}
		})
	}
}

func TestEnsureBusyOwnerRejectsAuthenticationAndMalformedRecord(t *testing.T) {
	for _, malformed := range []bool{false, true} {
		t.Run(fmt.Sprintf("malformed=%t", malformed), func(t *testing.T) {
			root := t.TempDir()
			dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
			if err != nil {
				t.Fatal(err)
			}
			exe, _ := os.Executable()
			identity := ExecutableIdentity{Path: exe, Hash: endpoint().BinaryHash}
			owner, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".owner.lock"), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			var record Record
			s := testService(t, Options{Hooks: Hooks{Ready: publishTestCore(t, dir, &record)}})
			_ = testClient(t, s)
			if malformed {
				if err := os.WriteFile(filepath.Join(dir, identity.Generation()+".json"), []byte("{malformed"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				record.Token = fmt.Sprintf("%064x", 99)
				if err := publishRecord(dir, record, nil); err != nil {
					t.Fatal(err)
				}
			}
			c, wait, err := ensureLocked(testContext(t), dir, EnsureOptions{CacheDir: root, Executable: identity})
			if c != nil {
				c.Close()
			}
			if c != nil || wait || err == nil {
				t.Fatalf("permanent failure must return: client=%v wait=%t err=%v", c != nil, wait, err)
			}
		})
	}
}
