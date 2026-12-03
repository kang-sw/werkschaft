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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func recordFixture(t *testing.T) Record {
	t.Helper()
	b, err := os.ReadFile("testdata/v1-record.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Record
	if err = json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}
func TestFrozenDiscoveryRecordV1(t *testing.T) {
	r := recordFixture(t)
	if err := r.Validate(r.Generation() + ".json"); err != nil {
		t.Fatal(err)
	}
	e, err := r.Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	if e.Address != "127.0.0.1:54321" || e.ID != r.ID || e.Token != r.Token {
		t.Fatal("endpoint mapping lost identity")
	}
	if strings.Contains(fmt.Sprint(r), r.Token) {
		t.Fatal("record diagnostic leaks bearer")
	}
	for _, mutation := range []func(*Record){
		func(r *Record) { r.Schema = 2 }, func(r *Record) { r.ID = "short" }, func(r *Record) { r.Token = strings.ToUpper(r.Token) },
		func(r *Record) { r.BinaryHash = "../record" }, func(r *Record) { r.PID = 0 }, func(r *Record) { r.Port = 65536 },
		func(r *Record) { r.Kind = "future" }, func(r *Record) { r.ProtocolVersion = 2 }, func(r *Record) { r.StartedAt = "2026-12-02T00:00:00+00:00" },
	} {
		changed := r
		mutation(&changed)
		if err := changed.Validate(changed.Generation() + ".json"); err == nil {
			t.Fatal("accepted invalid record")
		}
	}
	if err = r.Validate("other.json"); err == nil {
		t.Fatal("accepted filename disagreement")
	}
}
func TestIdentityConservativeClassification(t *testing.T) {
	r := recordFixture(t)
	started, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
	denied := errors.New("query denied")
	for _, tc := range []struct {
		name, platform   string
		identity         processIdentity
		err              error
		stale, wantError bool
	}{
		{"dead", "darwin", processIdentity{}, os.ErrNotExist, true, false},
		{"denied", "windows", processIdentity{}, denied, false, true},
		{"same", "darwin", processIdentity{started: started}, nil, false, false},
		{"pid-reused", "windows", processIdentity{started: started.Add(time.Second)}, nil, true, false},
		{"ticks-reused", "linux", processIdentity{started: started, ticks: r.StartTicks + 1}, nil, true, false},
		{"wall-clock-shift", "linux", processIdentity{started: started.Add(time.Hour), ticks: r.StartTicks}, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stale, err := classifyIdentity(r, tc.identity, tc.err, tc.platform)
			if stale != tc.stale || (err != nil) != tc.wantError {
				t.Fatalf("stale=%v error=%v", stale, err)
			}
		})
	}
	identity, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	r.PID = os.Getpid()
	r.StartedAt = identity.started.UTC().Format(time.RFC3339Nano)
	r.StartTicks = identity.ticks
	if stale, err := processDeadOrReused(r, nil); stale || err != nil {
		t.Fatalf("self identity stale=%v %v", stale, err)
	}
}
func TestDiscoveryPreservesFutureAndMalformedRecords(t *testing.T) {
	root := t.TempDir()
	dir, err := discoveryDir(root)
	if err != nil {
		t.Fatal(err)
	}
	dir, err = initializeDir(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := recordFixture(t)
	future := r
	future.Schema = 99
	protocol := r
	protocol.ProtocolVersion = 2
	unknownField, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	unknownField = append(unknownField[:len(unknownField)-1], []byte(",\"optional_future\":true}")...)
	files := map[string][]byte{"future.json": mustJSON(t, future), protocol.Generation() + ".json": mustJSON(t, protocol), "malformed.json": []byte("{broken"), r.Generation() + ".json": unknownField}
	for name, b := range files {
		if err = os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := Discover(testContext(t), DiscoveryOptions{CacheDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("index length=%d", len(entries))
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != string(want) {
			t.Fatalf("record mutated: %s %v", name, err)
		}
	}
	for _, entry := range entries {
		if entry.Name == r.Generation()+".json" && !entry.Supported {
			t.Fatal("unknown optional field broke v1 adapter")
		}
		if entry.Name != r.Generation()+".json" && (entry.Supported || entry.Authenticated || entry.Dead) {
			t.Fatal("unsupported record acquired adapter or authentication authority")
		}
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func serveDiscoveryFixture(t *testing.T, root string, hooks Hooks) (Record, <-chan struct{}) {
	t.Helper()
	return serveDiscoveryOptionsFixture(t, ServeOptions{CacheDir: root, Hooks: hooks})
}

func serveDiscoveryOptionsFixture(t *testing.T, options ServeOptions) (Record, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	controlR, controlW := io.Pipe()
	readyR, readyW := io.Pipe()
	exe, _ := os.Executable()
	ended := make(chan struct{})
	var serveErr error
	options.Executable = ExecutableIdentity{Path: exe, Hash: strings.Repeat("1", 64)}
	options.Bootstrap = &Bootstrap{Control: controlR, Ready: readyW}
	go func() {
		serveErr = ServeCoreHolder(ctx, options)
		readyW.Close()
		close(ended)
	}()
	t.Cleanup(func() {
		cancel()
		controlW.Close()
		readyR.Close()
		wstestutil.WaitSignal(t, "discovery fixture service joined", ended)
		if serveErr != nil && !errors.Is(serveErr, context.Canceled) {
			t.Error(serveErr)
		}
	})
	var r Record
	if err := decodeTestBootstrap(t, readyR, &r); err != nil {
		t.Fatal(err)
	}
	return r, ended
}
func TestPublishedServiceCleanupAndAuthenticationPreservation(t *testing.T) {
	root := t.TempDir()
	r, ended := serveDiscoveryFixture(t, root, Hooks{})
	dir, _ := discoveryDir(root)
	before, err := os.ReadFile(filepath.Join(dir, r.Generation()+".json"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Attach(testContext(t), r)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	wrong := r
	wrong.Token = strings.Repeat("0", 64)
	if err = os.WriteFile(filepath.Join(dir, r.Generation()+".json"), mustJSON(t, wrong), 0600); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	_, err = EnsureCoreHolder(testContext(t), EnsureOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: r.BinaryHash}})
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != "authentication" {
		t.Fatalf("auth denial=%v", err)
	}
	after, err := readRecord(filepath.Join(dir, r.Generation()+".json"), nil)
	if err != nil || after.Token != wrong.Token {
		t.Fatal("auth-denied record was pruned")
	}
	if err = os.WriteFile(filepath.Join(dir, r.Generation()+".json"), before, 0600); err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	result, err := c.Shutdown(testContext(t), ShutdownOptions{GraceMS: &zero})
	if err != nil || !result.ShuttingDown {
		t.Fatalf("shutdown=%+v %v", result, err)
	}
	if _, err = os.Stat(filepath.Join(dir, r.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successful shutdown retained record: %v", err)
	}
	wstestutil.WaitSignal(t, "owner released after cleanup", ended)
	for _, suffix := range []string{".owner.lock", ".start.lock"} {
		if _, err = os.Stat(filepath.Join(dir, r.Generation()+suffix)); err != nil {
			t.Fatalf("coordination inode deleted: %v", err)
		}
	}
}
func TestGuardedRetirementPreservesAnotherIncarnation(t *testing.T) {
	dir, err := initializeDir(filepath.Join(t.TempDir(), "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := recordFixture(t)
	if err = publishRecord(dir, r, nil); err != nil {
		t.Fatal(err)
	}
	newer := r
	newer.ID = strings.Repeat("a", 32)
	if err = publishRecord(dir, newer, nil); err != nil {
		t.Fatal(err)
	}
	if err = guardedUnlink(dir, r, nil); err == nil {
		t.Fatal("retired another incarnation")
	}
	got, err := readRecord(filepath.Join(dir, r.Generation()+".json"), nil)
	if err != nil || !reflect.DeepEqual(got, newer) {
		t.Fatal("new record not preserved")
	}
}
func TestOwnerWaitReleasesStartupForRetirement(t *testing.T) {
	root := t.TempDir()
	cleanupEntered, releaseCleanup := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r, ended := serveDiscoveryFixture(t, root, Hooks{Cleanup: func(context.Context, Endpoint) error {
		once.Do(func() { close(cleanupEntered) })
		<-releaseCleanup
		return nil
	}})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCleanup) }) }
	t.Cleanup(release)
	c, err := Attach(testContext(t), r)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	shutdownDone := make(chan struct{})
	go func() { c.Shutdown(testContext(t), ShutdownOptions{}); close(shutdownDone) }()
	wstestutil.WaitSignal(t, "retirement entered before acquiring startup", cleanupEntered)
	exe, _ := os.Executable()
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	ensureDone := make(chan struct{})
	var ensureErr error
	var next *Client
	go func() {
		next, ensureErr = EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: r.BinaryHash}})
		close(ensureDone)
	}()
	t.Cleanup(func() {
		cancel()
		release()
		wstestutil.WaitSignal(t, "ensure waiter joined", ensureDone)
		if next != nil {
			next.Close()
		}
	})
	dir, _ := discoveryDir(root)
	dir, _ = filepath.EvalSymlinks(dir)
	ownerPath := filepath.Join(dir, r.Generation()+".owner.lock")
	wstestutil.Wait(t, "ensure waiting on owner after releasing startup", func() (bool, string) {
		localLocks.Lock()
		defer localLocks.Unlock()
		e := localLocks.entries[ownerPath]
		return e != nil && e.refs >= 2, "owner waiter not registered"
	})
	start, err := acquireLock(testContext(t), filepath.Join(dir, r.Generation()+".start.lock"), false, nil)
	if err != nil {
		t.Fatalf("ensure held startup while waiting owner: %v", err)
	}
	start.Close()
	cancel()
	release()
	wstestutil.WaitSignal(t, "retirement no lock cycle", shutdownDone)
	wstestutil.WaitSignal(t, "retired service joined", ended)
	wstestutil.WaitSignal(t, "cancelled ensure returned", ensureDone)
	if ensureErr == nil {
		t.Fatal("cancelled owner wait succeeded")
	}
}

func TestCleanupFailureRetainsRecordAndRetries(t *testing.T) {
	root := t.TempDir()
	var fail atomic.Bool
	fail.Store(true)
	r, ended := serveDiscoveryFixture(t, root, Hooks{Cleanup: func(context.Context, Endpoint) error {
		if fail.Load() {
			return errors.New("injected retirement failure")
		}
		return nil
	}})
	c, err := Attach(testContext(t), r)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.Shutdown(testContext(t), ShutdownOptions{})
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != "cleanup_failed" {
		t.Fatalf("cleanup=%v", err)
	}
	path := filepath.Join(root, "holders-go", r.Generation()+".json")
	if _, err = os.Stat(path); err != nil {
		t.Fatal("failed retirement removed record")
	}
	fail.Store(false)
	result, err := c.Shutdown(testContext(t), ShutdownOptions{})
	if err != nil || !result.ShuttingDown {
		t.Fatalf("retry=%+v %v", result, err)
	}
	wstestutil.WaitSignal(t, "retry releases owner", ended)
}
func TestBootstrapPublicationWinsEOF(t *testing.T) {
	root := t.TempDir()
	controlR, controlW := io.Pipe()
	readyR, readyW := io.Pipe()
	renaming, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exe, _ := os.Executable()
	ended := make(chan struct{})
	var serveErr error
	go func() {
		defer readyW.Close()
		serveErr = ServeCoreHolder(ctx, ServeOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: strings.Repeat("3", 64)}, Bootstrap: &Bootstrap{Control: controlR, Ready: readyW}, Observe: func(op FileOperation) {
			if op.Operation == "rename" {
				close(renaming)
				<-release
			}
		}})
		close(ended)
	}()
	var c *Client
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		controlW.Close()
		readyR.Close()
		if c != nil {
			c.Shutdown(testContext(t), ShutdownOptions{})
			c.Close()
		}
		cancel()
		wstestutil.WaitSignal(t, "publication/EOF fixture joined", ended)
		if serveErr != nil {
			t.Error(serveErr)
		}
	})
	wstestutil.WaitSignal(t, "publication mutex owns rename boundary", renaming)
	controlW.Close()
	once.Do(func() { close(release) })
	var r Record
	if err := decodeTestBootstrap(t, readyR, &r); err != nil {
		t.Fatal(err)
	}
	var err error
	c, err = Attach(testContext(t), r)
	if err != nil {
		t.Fatalf("bootstrap EOF canceled published service: %v", err)
	}
}

func TestDiscoveryDeadClassificationPreservesRecords(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprint("live=", live), func(t *testing.T) {
			root := t.TempDir()
			dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
			if err != nil {
				t.Fatal(err)
			}
			r := recordFixture(t)
			r.PID = 2147483647
			r.Port = 1
			if live {
				identity, err := queryProcessIdentity(os.Getpid())
				if err != nil {
					t.Fatal(err)
				}
				r.PID, r.StartTicks = os.Getpid(), identity.ticks
				r.StartedAt = identity.started.UTC().Format(time.RFC3339Nano)
			} else if dead, err := processDeadOrReused(r, nil); err != nil || !dead {
				t.Fatalf("dead fixture: %v %v", dead, err)
			}
			if err := publishRecord(dir, r, nil); err != nil {
				t.Fatal(err)
			}
			entries, err := Discover(testContext(t), DiscoveryOptions{CacheDir: root})
			if err != nil || len(entries) != 1 {
				t.Fatalf("discover: %+v %v", entries, err)
			}
			if entries[0].Authenticated || entries[0].Dead == live {
				t.Fatalf("classification: %+v", entries[0])
			}
			if _, err := os.Stat(filepath.Join(dir, r.Generation()+".json")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestManagerReclaimsOnlyDeadIncarnation(t *testing.T) {
	root := t.TempDir()
	dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := recordFixture(t)
	r.PID, r.Port = 2147483647, 1
	if dead, err := processDeadOrReused(r, nil); err != nil || !dead {
		t.Fatalf("fixture: %v %v", dead, err)
	}
	if err := publishRecord(dir, r, nil); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(EnsureOptions{CacheDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	start, err := acquireLock(testContext(t), filepath.Join(dir, r.Generation()+".start.lock"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.reclaimDead(testContext(t), r)
	start.Close()
	if _, err := os.Stat(filepath.Join(dir, r.Generation()+".json")); err != nil {
		t.Fatal("busy startup record lost", err)
	}
	owner, err := acquireLock(testContext(t), filepath.Join(dir, r.Generation()+".owner.lock"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.reclaimDead(testContext(t), r)
	owner.Close()
	if _, err := os.Stat(filepath.Join(dir, r.Generation()+".json")); err != nil {
		t.Fatal("busy owner record lost", err)
	}
	for _, invalid := range [][]byte{[]byte("{broken"), []byte(`{"schema":99}`)} {
		if err := os.WriteFile(filepath.Join(dir, r.Generation()+".json"), invalid, 0600); err != nil {
			t.Fatal(err)
		}
		m.reclaimDead(testContext(t), r)
		got, err := os.ReadFile(filepath.Join(dir, r.Generation()+".json"))
		if err != nil || string(got) != string(invalid) {
			t.Fatalf("invalid replacement lost: %s %v", got, err)
		}
	}
	newer := r
	newer.ID = strings.Repeat("a", 32)
	if err := publishRecord(dir, newer, nil); err != nil {
		t.Fatal(err)
	}
	m.reclaimDead(testContext(t), r)
	if _, err := os.Stat(filepath.Join(dir, r.Generation()+".json")); err != nil {
		t.Fatal("replacement record lost", err)
	}
	entries, err := m.Discover(testContext(t))
	if err != nil || len(entries) != 1 || !entries[0].Dead {
		t.Fatalf("discover: %+v %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(dir, r.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dead record retained: %v", err)
	}
}
