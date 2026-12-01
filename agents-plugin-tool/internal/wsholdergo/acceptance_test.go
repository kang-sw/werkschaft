package wsholdergo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The observer does bounded in-memory bookkeeping only: no channel send,
// consumer callback, filesystem access or process probe on the observed path.
type operationCounts struct {
	mu     sync.Mutex
	counts map[string]int
}

func (c *operationCounts) observe(op FileOperation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	c.counts[op.Category+"/"+op.Operation]++
}
func (c *operationCounts) snapshot() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := map[string]int{}
	for k, v := range c.counts {
		r[k] = v
	}
	return r
}
func operationDelta(before, after map[string]int) map[string]int {
	d := map[string]int{}
	for k, v := range after {
		if n := v - before[k]; n != 0 {
			d[k] = n
		}
	}
	return d
}
func wantOperations(t *testing.T, got, want map[string]int) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scoped wrapper counts=%v, want %v", got, want)
	}
}

// Exercise the actual publication/retirement wrapper with private readiness,
// independent from the CLI launcher's observer (which cannot see another
// process). The fixture supplies bootstrap readiness, not a second listener.
func observedCore(t *testing.T, root string, identity ExecutableIdentity, counts *operationCounts, clock Clock, hooks Hooks) (Record, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	controlR, controlW := io.Pipe()
	readyR, readyW := io.Pipe()
	ended := make(chan struct{})
	var serveErr error
	t.Cleanup(func() {
		cancel()
		controlW.Close()
		readyR.Close()
		wstestutil.WaitSignal(t, "observed service joined", ended)
		if serveErr != nil && !errors.Is(serveErr, context.Canceled) {
			t.Error(serveErr)
		}
	})
	go func() {
		defer close(ended)
		serveErr = ServeCoreHolder(ctx, ServeOptions{CacheDir: root, Executable: identity, Observe: counts.observe, Clock: clock, Hooks: hooks, Bootstrap: &Bootstrap{Control: controlR, Ready: readyW}})
		readyW.Close()
	}()
	var r Record
	// Decode is joined through the fixture cleanup even if startup fails.
	if err := json.NewDecoder(readyR).Decode(&r); err != nil {
		t.Fatal(err)
	}
	controlW.Close()
	readyR.Close()
	return r, ended
}

func fixtureManager(t *testing.T, root string, identity ExecutableIdentity, counts *operationCounts) *Manager {
	t.Helper()
	m, err := NewManager(EnsureOptions{CacheDir: root, Executable: identity, Observe: counts.observe})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}
func fixtureEnsure(t *testing.T, m *Manager) *Client {
	t.Helper()
	c, err := m.Ensure(integrationContext(t))
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func namespaceFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != root {
			rel, _ := filepath.Rel(root, path)
			if d.IsDir() {
				rel += "/"
			}
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func waitCoreExit(t *testing.T, c *Client, id string) Status {
	t.Helper()
	var s Status
	wstestutil.Wait(t, "Core child reaped with terminal status", func() (bool, string) {
		var err error
		s, err = c.Status(integrationContext(t), id)
		return err == nil && s.State == "exited", fmt.Sprintf("state=%s err=%v", s.State, err)
	})
	return s
}
func fixtureSpawn(t *testing.T, c *Client, kind, mode string) Status {
	t.Helper()
	id, err := c.Reserve(integrationContext(t))
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Spawn(integrationContext(t), nativeSpec(t, id, kind, mode))
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func fixtureShutdown(t *testing.T, c *Client) {
	t.Helper()
	zero := int64(0)
	r, err := c.Shutdown(integrationContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || !r.ShuttingDown || len(r.Remaining) != 0 {
		t.Fatalf("shutdown=%+v err=%v", r, err)
	}
}

// Owner release follows Serve joining readers, waiters and sockets. An
// external launcher cannot join the service's internal goroutines directly.
func waitCoreOwner(t *testing.T, root, generation string) {
	t.Helper()
	lock, err := acquireLock(integrationContext(t), filepath.Join(root, "holders-go", generation+".owner.lock"), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}

func TestAcceptanceIdleRetiresRecordBeforeOwnerHandoff(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	t.Cleanup(func() { cleanupCore(t, root) })
	clock := newClock()
	counts := new(operationCounts)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	// Register release before either the callback or any wait can block cleanup.
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	old, ended := observedCore(t, root, identity, counts, clock, Hooks{Cleanup: func(context.Context, Endpoint) error {
		close(entered)
		<-release
		return nil
	}})
	// observedCore registers a join cleanup; release must run before that join.
	defer once.Do(func() { close(release) })
	c, err := Attach(integrationContext(t), old)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	clock.Advance(DefaultIdleGrace)
	wstestutil.WaitSignal(t, "idle reached actual wrapper retirement", entered)
	path := filepath.Join(root, "holders-go", old.Generation()+".json")
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("record retired before cleanup: %v", err)
	}
	_, err = c.Reserve(integrationContext(t))
	code(t, err, "draining")
	result := make(chan *Client, 1)
	errs := make(chan error, 1)
	read := make(chan struct{}, 1)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(integrationContext(t))
	defer cancel()
	t.Cleanup(func() {
		cancel()
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "handoff ensure joined", done)
	})
	go func() {
		defer close(done)
		next, e := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: identity, Observe: func(op FileOperation) {
			if op.Category == "state" && op.Operation == "read_record" {
				select {
				case read <- struct{}{}:
				default:
				}
			}
		}})
		if next != nil {
			result <- next
		}
		errs <- e
	}()
	wstestutil.WaitSignal(t, "new Ensure inspected retiring generation", read)
	// An owner is still held while cleanup is blocked; no timer window needed.
	lock, err := acquireLock(integrationContext(t), filepath.Join(root, "holders-go", old.Generation()+".owner.lock"), false, nil)
	if lock != nil {
		lock.Close()
		t.Fatal("owner released before record retirement")
	}
	if !errors.Is(err, errLockBusy) {
		t.Fatal(err)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "old Serve returned and released owner", ended)
	wstestutil.WaitSignal(t, "new Ensure completed", done)
	if err = <-errs; err != nil {
		t.Fatal(err)
	}
	next := <-result
	defer next.Close()
	if next.Endpoint().ID == old.ID {
		t.Fatal("idle incarnation reused")
	}
	got, err := readRecord(path, nil)
	if err != nil || got.ID != next.Endpoint().ID {
		t.Fatalf("new record missing after handoff: %v", err)
	}
	if counts.snapshot()["state/unlink"] != 1 {
		t.Fatalf("retirement=%v", counts.snapshot())
	}
	for _, suffix := range []string{".start.lock", ".owner.lock"} {
		if _, err = os.Stat(filepath.Join(root, "holders-go", old.Generation()+suffix)); err != nil {
			t.Fatal("coordination inode removed", err)
		}
	}
	fixtureShutdown(t, next)
	waitCoreOwner(t, root, identity.Generation())
}
