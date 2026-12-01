package wsholdergo

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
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
