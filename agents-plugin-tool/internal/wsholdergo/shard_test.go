package wsholdergo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeShardProcess struct {
	*fakeProcess
	hostPID int
	exitMu  sync.Mutex
	exit    ExitStatus
}

func newShardProcess(hostPID int) *fakeShardProcess {
	return &fakeShardProcess{
		fakeProcess: newProcess(),
		hostPID:     hostPID,
	}
}

func (p *fakeShardProcess) PID() int { return p.hostPID }

func (p *fakeShardProcess) Wait() ExitStatus {
	p.waits.Add(1)
	close(p.waitEntered)
	<-p.wait
	p.exitMu.Lock()
	exit := p.exit
	p.exitMu.Unlock()
	return exit
}

func (p *fakeShardProcess) finishWith(exit ExitStatus) {
	p.exitMu.Lock()
	p.exit = exit
	p.exitMu.Unlock()
	p.finish()
}

type fakeShardStarter struct {
	mu           sync.Mutex
	hostPID      int
	drain        func()
	procs        []*fakeShardProcess
	specs        []SpawnSpec
	closeHostErr error
	closeCalls   atomic.Int32
}

func newFakeShardStarter(hostPID int) *fakeShardStarter {
	return &fakeShardStarter{hostPID: hostPID}
}

func (s *fakeShardStarter) SetDrain(fn func()) {
	s.mu.Lock()
	s.drain = fn
	s.mu.Unlock()
}

func (s *fakeShardStarter) Start(_ context.Context, spec SpawnSpec) (Process, error) {
	p := newShardProcess(s.hostPID)
	s.mu.Lock()
	s.procs = append(s.procs, p)
	s.specs = append(s.specs, spec)
	s.mu.Unlock()
	return p, nil
}

func (s *fakeShardStarter) CloseHost() error {
	s.closeCalls.Add(1)
	s.mu.Lock()
	err := s.closeHostErr
	s.mu.Unlock()
	return err
}

func (s *fakeShardStarter) setCloseHostErr(err error) {
	s.mu.Lock()
	s.closeHostErr = err
	s.mu.Unlock()
}

func (s *fakeShardStarter) triggerDrain() {
	s.mu.Lock()
	drain := s.drain
	s.mu.Unlock()
	if drain != nil {
		drain()
	}
}

func (s *fakeShardStarter) processAt(i int) *fakeShardProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs[i]
}

func (s *fakeShardStarter) finishAll(exit ExitStatus) {
	s.mu.Lock()
	procs := append([]*fakeShardProcess(nil), s.procs...)
	s.mu.Unlock()
	for _, p := range procs {
		p.finishWith(exit)
	}
}

func serveShardFixture(t *testing.T, opts ServeOptions) (Record, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	controlR, controlW := io.Pipe()
	readyR, readyW := io.Pipe()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if opts.Executable.Hash == "" {
		opts.Executable = ExecutableIdentity{Path: exe, Hash: strings.Repeat("a", 64)}
	} else if opts.Executable.Path == "" {
		opts.Executable.Path = exe
	}
	opts.Kind = string(holderShard)
	opts.Bootstrap = &Bootstrap{Control: controlR, Ready: readyW}
	ended := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = ServeHolder(ctx, opts)
		readyW.Close()
		close(ended)
	}()
	t.Cleanup(func() {
		cancel()
		controlW.Close()
		readyR.Close()
		wstestutil.WaitSignal(t, "shard fixture service joined", ended)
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

func shardSpec(t *testing.T, id string) SpawnSpec {
	t.Helper()
	return SpawnSpec{
		ChildID: id,
		Kind:    "worker",
		Cwd:     t.TempDir(),
		Argv:    []string{"agy", "acp"},
		Env:     []string{"WS_SHARD_VIRTUAL=1"},
	}
}

func assertWireErrorCode(t *testing.T, err error, wantCode string, wantPreAdmission bool) {
	t.Helper()
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("err=%v (%T), want *Error code=%q", err, err, wantCode)
	}
	if typed.Code != wantCode || typed.PreAdmission != wantPreAdmission {
		t.Fatalf("err=%#v, want code=%q pre_admission=%v", typed, wantCode, wantPreAdmission)
	}
}

func TestShardT0DiscoveryAndConcurrentInstances(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("b", 64)
	id1 := strings.Repeat("1", 32)
	id2 := strings.Repeat("2", 32)

	starter1 := newFakeShardStarter(4101)
	starter2 := newFakeShardStarter(4102)
	r1, ended1 := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: id1,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Starter:    starter1,
	})
	r2, ended2 := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: id2,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Starter:    starter2,
	})
	if r1.ID != id1 || r2.ID != id2 || r1.Port == r2.Port {
		t.Fatalf("concurrent shard identities collided: r1=%+v r2=%+v", r1, r2)
	}
	if r1.Kind != "shard" || r2.Kind != "shard" {
		t.Fatalf("unexpected shard kinds: %q %q", r1.Kind, r2.Kind)
	}

	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	coreDir, err := discoveryDirForKind(root, holderCore)
	if err != nil {
		t.Fatal(err)
	}
	if shardsDir != filepath.Join(coreDir, "shards") {
		t.Fatalf("shardsDir=%q, want %q", shardsDir, filepath.Join(coreDir, "shards"))
	}

	// EnsureHolder for each instance acquires separate .start.lock files and
	// attaches to the matching running shard without colliding on the shared hash.
	ec1, err := EnsureHolder(ctx, EnsureOptions{
		Kind:       "shard",
		CacheDir:   root,
		InstanceID: id1,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
	})
	if err != nil {
		t.Fatal(err)
	}
	ec1.Close()
	ec2, err := EnsureHolder(ctx, EnsureOptions{
		Kind:       "shard",
		CacheDir:   root,
		InstanceID: id2,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
	})
	if err != nil {
		t.Fatal(err)
	}
	ec2.Close()

	// Verify per-instance records and locks under holders-go/shards/ while
	// holders-go/ root holds only subdirectories (T0 isolation).
	coreEntries, err := os.ReadDir(coreDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(coreEntries) != 1 || !coreEntries[0].IsDir() || coreEntries[0].Name() != "shards" {
		t.Fatalf("holders-go root polluted by shards: %v", coreEntries)
	}
	shardEntries, err := os.ReadDir(shardsDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range shardEntries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	wantNames := []string{
		r1.Generation() + ".json",
		r1.Generation() + ".owner.lock",
		r1.Generation() + ".start.lock",
		r2.Generation() + ".json",
		r2.Generation() + ".owner.lock",
		r2.Generation() + ".start.lock",
	}
	sort.Strings(wantNames)
	if fmt.Sprint(names) != fmt.Sprint(wantNames) {
		t.Fatalf("shard dir files=%v, want %v", names, wantNames)
	}

	// Older core/PTY Discover must ignore holders-go/shards/ completely.
	coreDiscovered, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
	if err != nil || len(coreDiscovered) != 0 {
		t.Fatalf("core discover saw shard entries: entries=%+v err=%v", coreDiscovered, err)
	}
	ptyDiscovered, err := Discover(ctx, DiscoveryOptions{Kind: "pty", CacheDir: root})
	if err != nil || len(ptyDiscovered) != 0 {
		t.Fatalf("pty discover saw shard entries: entries=%+v err=%v", ptyDiscovered, err)
	}

	// Shard Discover returns both authenticated concurrent instances.
	discovered, err := Discover(ctx, DiscoveryOptions{Kind: "shard", CacheDir: root})
	if err != nil || len(discovered) != 2 {
		t.Fatalf("shard discover=%+v err=%v", discovered, err)
	}
	foundIDs := map[string]bool{}
	for _, d := range discovered {
		if !d.Supported || !d.Authenticated || d.Dead || d.Err != nil {
			t.Fatalf("unexpected shard discovery entry: %+v", d)
		}
		foundIDs[d.Record.ID] = true
	}
	if !foundIDs[id1] || !foundIDs[id2] {
		t.Fatalf("missing shard IDs in discovery: %v", foundIDs)
	}

	// Manager.ShardManager("") is discovery-only and indexes both instances.
	coreMgr, err := NewManager(EnsureOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: hash}})
	if err != nil {
		t.Fatal(err)
	}
	defer coreMgr.Close()
	shardMgr, err := coreMgr.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	defer shardMgr.Close()
	mgrEntries, err := shardMgr.Discover(ctx)
	if err != nil || len(mgrEntries) != 2 {
		t.Fatalf("shard manager discover=%+v err=%v", mgrEntries, err)
	}

	// Foreign kind record inside holders-go/shards/ is preserved as unsupported.
	foreign := recordFixture(t)
	foreign.Kind = "core"
	foreignPath := filepath.Join(shardsDir, foreign.Generation()+".json")
	if err := os.WriteFile(foreignPath, mustJSON(t, foreign), 0600); err != nil {
		t.Fatal(err)
	}
	discoveredWithForeign, err := Discover(ctx, DiscoveryOptions{Kind: "shard", CacheDir: root})
	if err != nil || len(discoveredWithForeign) != 3 {
		t.Fatalf("discover with foreign=%+v err=%v", discoveredWithForeign, err)
	}
	for _, d := range discoveredWithForeign {
		if d.Name == foreign.Generation()+".json" {
			if d.Supported || d.Authenticated {
				t.Fatalf("foreign record inside shards accepted: %+v", d)
			}
			assertWireErrorCode(t, d.Err, "unsupported_record", true)
		}
	}

	// Both concurrent instances can spawn independent virtual children.
	c1, err := Attach(ctx, r1)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := Attach(ctx, r2)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()

	child1, err := c1.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child2, err := c2.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st1, err := c1.Spawn(ctx, shardSpec(t, child1))
	if err != nil {
		t.Fatal(err)
	}
	st2, err := c2.Spawn(ctx, shardSpec(t, child2))
	if err != nil {
		t.Fatal(err)
	}
	if st1.PID != 4101 || st2.PID != 4102 {
		t.Fatalf("unexpected virtual PIDs: %d %d", st1.PID, st2.PID)
	}

	// Retiring shard 1 removes only shard 1's record while shard 2 stays live.
	zero := int64(0)
	res1, err := c1.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
	if err != nil || !res1.ShuttingDown {
		t.Fatalf("shutdown shard1=%+v err=%v", res1, err)
	}
	wstestutil.WaitSignal(t, "shard 1 joined after shutdown", ended1)
	if _, err := os.Stat(filepath.Join(shardsDir, r1.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shard 1 record retained: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shardsDir, r2.Generation()+".json")); err != nil {
		t.Fatalf("shard 2 record removed by shard 1 shutdown: %v", err)
	}

	res2, err := c2.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
	if err != nil || !res2.ShuttingDown {
		t.Fatalf("shutdown shard2=%+v err=%v", res2, err)
	}
	wstestutil.WaitSignal(t, "shard 2 joined after shutdown", ended2)
	if _, err := os.Stat(filepath.Join(shardsDir, r2.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shard 2 record retained: %v", err)
	}
}

func TestShardInvalidInstanceAndContractRejection(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity := ExecutableIdentity{Path: exe, Hash: strings.Repeat("c", 64)}
	validID := strings.Repeat("d", 32)
	starter := newFakeShardStarter(4200)

	// Invalid or missing shard InstanceID rejected across ServeHolder, EnsureHolder, NewManager.
	for _, badID := range []string{"", "short", strings.Repeat("A", 32), strings.Repeat("g", 32)} {
		err := ServeHolder(ctx, ServeOptions{
			Kind:       "shard",
			CacheDir:   root,
			InstanceID: badID,
			Executable: identity,
			Starter:    starter,
		})
		assertWireErrorCode(t, err, "validation", true)

		_, err = EnsureHolder(ctx, EnsureOptions{
			Kind:       "shard",
			CacheDir:   root,
			InstanceID: badID,
			Executable: identity,
		})
		assertWireErrorCode(t, err, "validation", true)

		_, err = NewManager(EnsureOptions{
			Kind:       "shard",
			CacheDir:   root,
			InstanceID: badID,
			Executable: identity,
		})
		if badID != "" {
			assertWireErrorCode(t, err, "validation", true)
		} else if err != nil {
			t.Fatalf("NewManager discovery-only shard failed: %v", err)
		}
	}

	// Non-shard kinds reject InstanceID.
	for _, kind := range []string{"core", "pty"} {
		err := ServeHolder(ctx, ServeOptions{
			Kind:       kind,
			CacheDir:   root,
			InstanceID: validID,
			Executable: identity,
			Starter:    starter,
		})
		assertWireErrorCode(t, err, "validation", true)
	}

	// Shard requires explicit Starter in NewService and ServeHolder.
	_, err = NewService(Options{
		Endpoint: Endpoint{
			ID:              validID,
			Kind:            "shard",
			ProtocolVersion: ProtocolVersion,
			BinaryHash:      identity.Hash,
			Token:           strings.Repeat("e", 64),
		},
	})
	assertWireErrorCode(t, err, "validation", true)

	err = ServeHolder(ctx, ServeOptions{
		Kind:       "shard",
		CacheDir:   root,
		InstanceID: validID,
		Executable: identity,
		Starter:    nil,
	})
	assertWireErrorCode(t, err, "validation", true)

	// Discovery-only ShardManager cannot call Ensure without an instance ID.
	coreMgr, err := NewManager(EnsureOptions{CacheDir: root, Executable: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer coreMgr.Close()
	discoveryMgr, err := coreMgr.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	defer discoveryMgr.Close()
	_, err = discoveryMgr.Ensure(ctx)
	assertWireErrorCode(t, err, "validation", true)

	// Core holder rejects Drain RPC locally with unsupported_feature.
	coreSvc := testService(t, Options{})
	coreClient := testClient(t, coreSvc)
	assertWireErrorCode(t, coreClient.Drain(ctx), "unsupported_feature", true)

	// Shard holder rejects exec kind and HTTP2Capture specs.
	r, _ := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: validID,
		Executable: identity,
		Starter:    starter,
	})
	shardClient, err := Attach(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer shardClient.Close()
	id, err := shardClient.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = shardClient.Spawn(ctx, SpawnSpec{
		ChildID: id,
		Kind:    "exec",
		Cwd:     t.TempDir(),
		Argv:    []string{"echo"},
		Env:     []string{},
	})
	assertWireErrorCode(t, err, "validation", true)
	_, err = shardClient.Spawn(ctx, SpawnSpec{
		ChildID:      id,
		Kind:         "worker",
		Cwd:          t.TempDir(),
		Argv:         []string{"agy", "acp"},
		Env:          []string{},
		HTTP2Capture: &HTTP2Capture{Path: filepath.Join(t.TempDir(), "trace.log")},
	})
	assertWireErrorCode(t, err, "validation", true)
}

func TestShardCapacityPreAdmissionAndLifetimeDrain(t *testing.T) {
	ctx := testContext(t)
	clock := newClock()
	starter := newFakeShardStarter(4300)
	t.Cleanup(func() {
		starter.setCloseHostErr(nil)
		starter.finishAll(ExitStatus{Code: 0})
	})

	// Default shard limits select 8 live / 64 lifetime entries.
	defSvc, err := NewService(Options{
		Endpoint: Endpoint{
			ID:              strings.Repeat("3", 32),
			Kind:            "shard",
			ProtocolVersion: ProtocolVersion,
			BinaryHash:      strings.Repeat("a", 64),
			Token:           strings.Repeat("b", 64),
		},
		Starter: starter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if defSvc.opts.Limits.LiveEntries != DefaultShardLiveEntries || defSvc.opts.Limits.LifetimeEntries != DefaultShardLifetime {
		t.Fatalf("default shard limits=%+v, want live=%d lifetime=%d", defSvc.opts.Limits, DefaultShardLiveEntries, DefaultShardLifetime)
	}

	root := t.TempDir()
	r, ended := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: strings.Repeat("4", 32),
		Clock:      clock,
		Starter:    starter,
		Limits: Limits{
			LiveEntries:     2,
			LifetimeEntries: 3,
		},
	})
	client, err := Attach(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	log := collect(t, client)

	// Reserve up to LiveEntries (2); 3rd reserve fails pre-admission without burning lifetime.
	c1, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Reserve(ctx)
	assertWireErrorCode(t, err, "capacity", true)

	if _, err := client.Spawn(ctx, shardSpec(t, c1)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Spawn(ctx, shardSpec(t, c2)); err != nil {
		t.Fatal(err)
	}

	// Finish c1 so live drops to 1; 3rd lifetime reservation now succeeds.
	starter.processAt(0).finishWith(ExitStatus{Code: 0})
	log.waitExit(t, c1)

	c3, err := client.Reserve(ctx)
	if err != nil {
		t.Fatalf("reserve after live slot freed failed: %v", err)
	}
	// While c3 is still reserved, the shard stays accepting so Spawn(c3) succeeds.
	inv, err := client.List(ctx, ListOptions{})
	if err != nil || inv.State != "accepting" {
		t.Fatalf("state while lifetime reservation pending=%+v err=%v", inv, err)
	}
	if _, err := client.Spawn(ctx, shardSpec(t, c3)); err != nil {
		t.Fatal(err)
	}

	// Spawning the final lifetime entry transitions the shard to draining immediately.
	inv, err = client.List(ctx, ListOptions{})
	if err != nil || inv.State != "draining" {
		t.Fatalf("state after lifetime exhaustion=%+v err=%v", inv, err)
	}
	_, err = client.Reserve(ctx)
	assertWireErrorCode(t, err, "draining", true)

	// Active virtual children c2 and c3 remain healthy during lifetime drain.
	p2 := starter.processAt(1)
	p3 := starter.processAt(2)
	if _, err := p2.outWriter.Write([]byte("c2-alive\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := p3.outWriter.Write([]byte("c3-alive\n")); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, log, c2, "c2-alive\n")
	waitOutputContains(t, log, c3, "c3-alive\n")

	if starter.closeCalls.Load() != 0 {
		t.Fatalf("CloseHost called while virtual sessions still active: %d", starter.closeCalls.Load())
	}

	// Exiting the remaining active children retires the shard immediately without advancing clock.
	p2.finishWith(ExitStatus{Code: 0})
	p3.finishWith(ExitStatus{Code: 0})
	log.waitExit(t, c2)
	log.waitExit(t, c3)

	wstestutil.WaitSignal(t, "lifetime-drained shard retired without IdleGrace", ended)
	if starter.closeCalls.Load() != 1 {
		t.Fatalf("CloseHost calls=%d, want 1", starter.closeCalls.Load())
	}
}

func TestShardGracefulDrainPreservesActiveAndReattachFromSeq(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	clock := newClock()
	starter := newFakeShardStarter(4400)
	t.Cleanup(func() {
		starter.setCloseHostErr(nil)
		starter.finishAll(ExitStatus{Code: 0})
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("5", 64)
	instanceID := strings.Repeat("6", 32)
	r, ended := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: instanceID,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Clock:      clock,
		Starter:    starter,
	})

	client1, err := Attach(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	log1 := collect(t, client1)

	childID, err := client1.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := client1.Spawn(ctx, shardSpec(t, childID))
	if err != nil {
		t.Fatal(err)
	}
	p := starter.processAt(0)

	if _, err := p.outWriter.Write([]byte("before-drain\n")); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, log1, childID, "before-drain\n")

	// Graceful Drain RPC moves state to draining without disturbing active child.
	if err := client1.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	inv, err := client1.List(ctx, ListOptions{})
	if err != nil || inv.State != "draining" {
		t.Fatalf("list after drain=%+v err=%v", inv, err)
	}
	_, err = client1.Reserve(ctx)
	assertWireErrorCode(t, err, "draining", true)

	// EnsureHolder against a draining shard reports ErrHolderDraining with active child ID.
	_, err = EnsureHolder(ctx, EnsureOptions{
		Kind:       "shard",
		CacheDir:   root,
		InstanceID: instanceID,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
	})
	var draining *ErrHolderDraining
	if !errors.As(err, &draining) || draining.HolderID != instanceID || len(draining.RemainingChildIDs) != 1 || draining.RemainingChildIDs[0] != childID {
		t.Fatalf("EnsureHolder while draining=%#v, want ErrHolderDraining for %s", err, childID)
	}

	// Active virtual session keeps exchanging stdin and stdout while draining.
	if _, err := client1.Stdin(ctx, childID, st.AttachmentEpoch, []byte("ping-drain\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "stdin delivered during drain", func() (bool, string) {
		p.in.mu.Lock()
		defer p.in.mu.Unlock()
		return bytes.Contains(p.in.data, []byte("ping-drain\n")), string(p.in.data)
	})
	if _, err := p.outWriter.Write([]byte("during-drain\n")); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, log1, childID, "during-drain\n")

	var lastSeq uint64
	for _, ev := range log1.snapshot(childID) {
		if ev.Op == "output" && ev.Seq > lastSeq {
			lastSeq = ev.Seq
		}
	}
	if lastSeq == 0 {
		t.Fatal("expected positive sequence number before detach")
	}

	// Disconnect client1 without stopping the virtual session, emit while orphaned,
	// then reattach from lastSeq+1 on a new client.
	client1.Close()

	if _, err := p.outWriter.Write([]byte("while-detached\n")); err != nil {
		t.Fatal(err)
	}

	client2, err := Attach(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer client2.Close()
	log2 := collect(t, client2)

	var fence Fence
	wstestutil.Wait(t, "client2 attaches orphaned virtual session", func() (bool, string) {
		var attachErr error
		fence, attachErr = client2.AttachOrphan(ctx, childID, lastSeq+1)
		if attachErr == nil {
			return true, "attached"
		}
		var typed *Error
		if errors.As(attachErr, &typed) && typed.Code == "detached" {
			return false, "waiting for previous client disconnect"
		}
		t.Fatalf("AttachOrphan unexpected error: %v", attachErr)
		return false, ""
	})
	if fence.Status.State != "running" {
		t.Fatalf("reattached status=%+v, want running", fence.Status)
	}

	waitChildEvent(t, log2, childID, "replay_done delivered", func(e Event) bool { return e.Op == "replay_done" })
	waitOutputContains(t, log2, childID, "while-detached\n")

	if _, err := client2.Stdin(ctx, childID, fence.AttachmentEpoch, []byte("after-reattach\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "stdin delivered after reattach", func() (bool, string) {
		p.in.mu.Lock()
		defer p.in.mu.Unlock()
		return bytes.Contains(p.in.data, []byte("after-reattach\n")), string(p.in.data)
	})
	if _, err := p.outWriter.Write([]byte("live-after-reattach\n")); err != nil {
		t.Fatal(err)
	}
	waitOutputContains(t, log2, childID, "live-after-reattach\n")

	// Verify FromSeq omitted prior output before lastSeq+1.
	var replayed bytes.Buffer
	for _, ev := range log2.snapshot(childID) {
		if ev.Op == "output" {
			if ev.Seq <= lastSeq {
				t.Fatalf("replayed seq=%d <= lastSeq=%d (%q)", ev.Seq, lastSeq, ev.Data)
			}
			replayed.Write(ev.Data)
		}
	}
	if bytes.Contains(replayed.Bytes(), []byte("before-drain")) || bytes.Contains(replayed.Bytes(), []byte("during-drain")) {
		t.Fatalf("FromSeq replay leaked pre-cursor output: %q", replayed.String())
	}

	// Finish the active virtual child; writer flush guard must deliver exit before transport close.
	p.finishWith(ExitStatus{Code: 0})
	exitEvents := log2.waitExit(t, childID)
	var sawExit bool
	for _, ev := range exitEvents {
		if ev.Op == "exit" && ev.Exit != nil && ev.Exit.Code == 0 {
			sawExit = true
		}
	}
	if !sawExit {
		t.Fatalf("missing clean exit event on reattached client: %+v", exitEvents)
	}

	wstestutil.WaitSignal(t, "drained shard retired after last virtual child exited", ended)
	if starter.closeCalls.Load() != 1 {
		t.Fatalf("CloseHost calls=%d, want 1", starter.closeCalls.Load())
	}
	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(shardsDir, r.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired drained shard record still present: %v", err)
	}
}

func TestShardCrashEnterDrainRetirementExitDeliveryAndCloseHost(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	clock := newClock()
	starter := newFakeShardStarter(4500)
	starter.setCloseHostErr(errors.New("transient host close failure"))
	t.Cleanup(func() {
		starter.setCloseHostErr(nil)
		starter.finishAll(ExitStatus{Code: 137, Reason: "host_crashed"})
	})

	instanceID := strings.Repeat("7", 32)
	r, ended := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: instanceID,
		Clock:      clock,
		Starter:    starter,
		// Keep default 10m IdleGrace and 24h UnconsumedGrace to prove crash
		// retirement ignores both timers once active == 0.
	})

	client, err := Attach(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	log := collect(t, client)

	c1, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Spawn(ctx, shardSpec(t, c1)); err != nil {
		t.Fatal(err)
	}
	c2, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Spawn(ctx, shardSpec(t, c2)); err != nil {
		t.Fatal(err)
	}
	// Unspawned reservation c3 must be invalidated immediately by EnterDrain.
	c3, err := client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate shared host crash: adapter calls EnterDrain before publishing exits.
	starter.triggerDrain()
	inv, err := client.List(ctx, ListOptions{})
	if err != nil || inv.State != "draining" {
		t.Fatalf("state after EnterDrain=%+v err=%v", inv, err)
	}
	_, err = client.Reserve(ctx)
	assertWireErrorCode(t, err, "draining", true)
	_, err = client.Status(ctx, c3)
	assertWireErrorCode(t, err, "result_expired", false)

	// Finish first crashed virtual session: CloseHost must wait until second finishes too.
	crashExit := ExitStatus{Code: 137, Reason: "host_crashed"}
	starter.processAt(0).finishWith(crashExit)
	ev1 := log.waitExit(t, c1)
	var gotExit1 *ExitStatus
	for _, ev := range ev1 {
		if ev.Op == "exit" {
			gotExit1 = ev.Exit
		}
	}
	if gotExit1 == nil || gotExit1.Code != 137 || gotExit1.Reason != "host_crashed" {
		t.Fatalf("c1 crash exit=%+v, want code=137 reason=host_crashed", gotExit1)
	}
	if starter.closeCalls.Load() != 0 {
		t.Fatalf("CloseHost called before all virtual children exited: %d", starter.closeCalls.Load())
	}

	// Finish second crashed virtual session: exit event delivered, CloseHost attempted.
	starter.processAt(1).finishWith(crashExit)
	ev2 := log.waitExit(t, c2)
	var gotExit2 *ExitStatus
	for _, ev := range ev2 {
		if ev.Op == "exit" {
			gotExit2 = ev.Exit
		}
	}
	if gotExit2 == nil || gotExit2.Code != 137 || gotExit2.Reason != "host_crashed" {
		t.Fatalf("c2 crash exit=%+v, want code=137 reason=host_crashed", gotExit2)
	}

	// CloseHost fails on first call; retry is armed on fakeClock without advancing IdleGrace.
	wstestutil.Wait(t, "first CloseHost attempt and retry timer armed", func() (bool, string) {
		return starter.closeCalls.Load() == 1 && clock.count() == 1,
			fmt.Sprintf("closeCalls=%d timers=%d", starter.closeCalls.Load(), clock.count())
	})
	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(shardsDir, r.Generation()+".json")); err != nil {
		t.Fatalf("record unlinked despite CloseHost failure: %v", err)
	}

	// Clear injected CloseHost error and advance only the 1s cleanup retry (not IdleGrace).
	starter.setCloseHostErr(nil)
	clock.Advance(time.Second)

	wstestutil.WaitSignal(t, "crashed shard retired after CloseHost retry", ended)
	if starter.closeCalls.Load() != 2 {
		t.Fatalf("CloseHost calls=%d, want 2", starter.closeCalls.Load())
	}
	if _, err := os.Stat(filepath.Join(shardsDir, r.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired crashed shard record still present: %v", err)
	}
}

func newSiblingGuardListener(t *testing.T) (int, *atomic.Bool) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var dialed atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			dialed.Store(true)
			conn.Close()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		wstestutil.WaitSignal(t, "sibling guard listener closed", done)
	})
	return ln.Addr().(*net.TCPAddr).Port, &dialed
}

func TestShardManagerEnsureTargetedIndexAndNoCrossSlotReads(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 64)
	id1 := strings.Repeat("1", 32)
	id2 := strings.Repeat("2", 32)
	idSibling := strings.Repeat("3", 32)
	idDead := strings.Repeat("4", 32)

	r1, ended1 := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: id1,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Starter:    newFakeShardStarter(4601),
	})
	_, ended2 := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: id2,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Starter:    newFakeShardStarter(4602),
	})

	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	siblingPort, siblingDialed := newSiblingGuardListener(t)
	rSibling := r1
	rSibling.ID = idSibling
	rSibling.Port = siblingPort
	if err := publishRecord(shardsDir, rSibling, nil); err != nil {
		t.Fatal(err)
	}
	rDead := r1
	rDead.ID = idDead
	rDead.PID = 2147483647
	rDead.Port = 1
	if dead, err := processDeadOrReused(rDead, nil); err != nil || !dead {
		t.Fatalf("dead sibling fixture: dead=%v err=%v", dead, err)
	}
	if err := publishRecord(shardsDir, rDead, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shardsDir, "broken.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}

	obs := new(operationCounts)
	coreMgr, err := NewManager(EnsureOptions{
		CacheDir:   root,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Observe:    obs.observe,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer coreMgr.Close()

	mgr1, err := coreMgr.ShardManager(id1)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr1.Close()

	before := obs.snapshot()
	c1, err := mgr1.Ensure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c1.Endpoint().ID != id1 {
		t.Fatalf("ensured id=%q, want %q", c1.Endpoint().ID, id1)
	}
	coldDelta := operationDelta(before, obs.snapshot())
	wantOperations(t, stateOperations(coldDelta), map[string]int{
		"state/mkdir":        1,
		"state/canonicalize": 1,
		"state/open_lock":    1,
		"state/read_record":  2,
	})
	if coldDelta["identity/query_process"] != 0 {
		t.Fatalf("cold shard Ensure queried processes: %v", coldDelta)
	}
	if siblingDialed.Load() {
		t.Fatal("cold shard Ensure dialed sibling shard")
	}

	idx := mgr1.Index()
	if len(idx) != 1 {
		t.Fatalf("index len=%d, want 1 (%+v)", len(idx), idx)
	}
	if idx[0].Name != r1.Generation()+".json" || !idx[0].Supported || !idx[0].Authenticated || idx[0].Dead || idx[0].Err != nil {
		t.Fatalf("unexpected indexed entry: %+v", idx[0])
	}
	if idx[0].Record.PID != r1.PID || idx[0].Record.PID <= 0 || !sameRecordIdentity(idx[0].Record, r1) {
		t.Fatalf("indexed record=%+v, want actual PID=%d and %+v", idx[0].Record, r1.PID, r1)
	}

	// Warm Ensure and cached redial perform zero file operations and keep Index intact.
	warmBefore := obs.snapshot()
	reused, err := mgr1.Ensure(ctx)
	if err != nil || reused != c1 {
		t.Fatalf("warm Ensure=%v err=%v", reused, err)
	}
	c1.Close()
	redialed, err := mgr1.Ensure(ctx)
	if err != nil || redialed.Endpoint().ID != id1 {
		t.Fatalf("redial Ensure=%v err=%v", redialed, err)
	}
	wantOperations(t, operationDelta(warmBefore, obs.snapshot()), map[string]int{})
	if len(mgr1.Index()) != 1 || mgr1.Index()[0].Record.PID != r1.PID {
		t.Fatalf("warm/redial altered index: %+v", mgr1.Index())
	}

	// Mismatched on-disk endpoint must never overwrite Index.
	mismatched := r1
	mismatched.Port = siblingPort
	if err := publishRecord(shardsDir, mismatched, nil); err != nil {
		t.Fatal(err)
	}
	mgrMismatch, err := coreMgr.ShardManager(id1)
	if err != nil {
		t.Fatal(err)
	}
	defer mgrMismatch.Close()
	mgrMismatch.mu.Lock()
	mgrMismatch.client = redialed
	mgrMismatch.mu.Unlock()
	mgrMismatch.indexShardRecord(ctx, redialed)
	if len(mgrMismatch.Index()) != 0 {
		t.Fatalf("mismatched on-disk record indexed: %+v", mgrMismatch.Index())
	}
	// Restore r1 before explicit Discover and cleanup.
	if err := publishRecord(shardsDir, r1, nil); err != nil {
		t.Fatal(err)
	}

	// Explicit Discover on discovery-only shard manager remains preserved.
	discMgr, err := coreMgr.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	defer discMgr.Close()
	discBefore := obs.snapshot()
	entries, err := discMgr.Discover(ctx)
	if err != nil || len(entries) != 5 {
		t.Fatalf("explicit Discover entries=%d err=%v", len(entries), err)
	}
	discDelta := operationDelta(discBefore, obs.snapshot())
	if discDelta["state/read_dir"] != 1 || discDelta["state/read_record"] < 5 {
		t.Fatalf("explicit Discover delta=%v, expected full directory census", discDelta)
	}

	// Clean up live shard fixtures deterministically.
	zero := int64(0)
	if res, err := redialed.Shutdown(ctx, ShutdownOptions{GraceMS: &zero}); err != nil || !res.ShuttingDown {
		t.Fatalf("shutdown shard1=%+v err=%v", res, err)
	}
	wstestutil.WaitSignal(t, "shard1 joined", ended1)
	var r2 Record
	for _, e := range entries {
		if e.Record.ID == id2 {
			r2 = e.Record
			break
		}
	}
	if r2.ID != id2 {
		t.Fatal("missing shard2 in Discover")
	}
	c2, err := Attach(ctx, r2)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if res, err := c2.Shutdown(ctx, ShutdownOptions{GraceMS: &zero}); err != nil || !res.ShuttingDown {
		t.Fatalf("shutdown shard2=%+v err=%v", res, err)
	}
	wstestutil.WaitSignal(t, "shard2 joined", ended2)
}

func TestShardManagerRetiredObserverAndFailClosed(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("b", 64)
	idLive := strings.Repeat("1", 32)
	idSibling := strings.Repeat("2", 32)
	idDead := strings.Repeat("3", 32)
	idReused := strings.Repeat("4", 32)

	rLive, ended := serveShardFixture(t, ServeOptions{
		CacheDir:   root,
		InstanceID: idLive,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Starter:    newFakeShardStarter(4701),
	})

	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	siblingPort, siblingDialed := newSiblingGuardListener(t)
	rSibling := rLive
	rSibling.ID = idSibling
	rSibling.Port = siblingPort
	if err := publishRecord(shardsDir, rSibling, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shardsDir, "broken.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}

	obs := new(operationCounts)
	coreMgr, err := NewManager(EnsureOptions{
		CacheDir:   root,
		Executable: ExecutableIdentity{Path: exe, Hash: hash},
		Observe:    obs.observe,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer coreMgr.Close()
	discoveryMgr, err := coreMgr.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	defer discoveryMgr.Close()

	// 1. Live shard reports not retired with only one target read and one process query.
	before := obs.snapshot()
	if discoveryMgr.ShardRetired(ctx, rLive) {
		t.Fatal("live shard reported retired")
	}
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{
		"state/read_record":      1,
		"identity/query_process": 1,
	})

	// RestartSafe nil vs &true preserves immutable identity equivalence.
	rLiveSafe := rLive
	restartSafe := true
	rLiveSafe.RestartSafe = &restartSafe
	if discoveryMgr.ShardRetired(ctx, rLiveSafe) {
		t.Fatal("live shard with equivalent RestartSafe reported retired")
	}
	rLiveUnsafe := rLive
	restartUnsafe := false
	rLiveUnsafe.RestartSafe = &restartUnsafe
	if discoveryMgr.ShardRetired(ctx, rLiveUnsafe) {
		t.Fatal("mismatched RestartSafe failed to fail closed")
	}

	// 2. Cleanly shut down shard removes its record -> missing record reports retired.
	cLive, err := Attach(ctx, rLive)
	if err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	if res, err := cLive.Shutdown(ctx, ShutdownOptions{GraceMS: &zero}); err != nil || !res.ShuttingDown {
		cLive.Close()
		t.Fatalf("shutdown live shard=%+v err=%v", res, err)
	}
	cLive.Close()
	wstestutil.WaitSignal(t, "live shard retired", ended)

	before = obs.snapshot()
	if !discoveryMgr.ShardRetired(ctx, rLive) {
		t.Fatal("missing shard record did not report retired")
	}
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{
		"state/read_record": 1,
	})
	if !discoveryMgr.ShardRetired(ctx, rLiveSafe) {
		t.Fatal("missing shard with RestartSafe pointer did not report retired")
	}

	// 3. Dead PID record on disk reports retired without dialing or reclaiming.
	rDead := rLive
	rDead.ID = idDead
	rDead.PID = 2147483647
	rDead.Port = 1
	if dead, err := processDeadOrReused(rDead, nil); err != nil || !dead {
		t.Fatalf("dead fixture: dead=%v err=%v", dead, err)
	}
	if err := publishRecord(shardsDir, rDead, nil); err != nil {
		t.Fatal(err)
	}
	deadPath := filepath.Join(shardsDir, rDead.Generation()+".json")
	before = obs.snapshot()
	if !discoveryMgr.ShardRetired(ctx, rDead) {
		t.Fatal("dead-PID shard record did not report retired")
	}
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{
		"state/read_record":      1,
		"identity/query_process": 1,
	})
	if _, err := os.Stat(deadPath); err != nil {
		t.Fatalf("ShardRetired reclaimed dead record: %v", err)
	}

	// 4. Reused PID record on disk reports retired without dialing or reclaiming.
	selfID, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	rReused := rLive
	rReused.ID = idReused
	rReused.PID = os.Getpid()
	rReused.StartedAt = selfID.started.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	if selfID.ticks > 1 {
		rReused.StartTicks = selfID.ticks - 1
	} else {
		rReused.StartTicks = selfID.ticks + 1
	}
	if err := publishRecord(shardsDir, rReused, nil); err != nil {
		t.Fatal(err)
	}
	reusedPath := filepath.Join(shardsDir, rReused.Generation()+".json")
	before = obs.snapshot()
	if !discoveryMgr.ShardRetired(ctx, rReused) {
		t.Fatal("reused-PID shard record did not report retired")
	}
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{
		"state/read_record":      1,
		"identity/query_process": 1,
	})
	if _, err := os.Stat(reusedPath); err != nil {
		t.Fatalf("ShardRetired reclaimed reused-PID record: %v", err)
	}

	// 5. Fail-closed checks on mismatched, malformed, unsupported, invalid, wrong-kind, cancelled, and closed inputs.
	rMismatch := rDead
	rMismatch.Port = 2
	before = obs.snapshot()
	if discoveryMgr.ShardRetired(ctx, rMismatch) {
		t.Fatal("mismatched incarnation reported retired")
	}
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{
		"state/read_record": 1,
	})

	for _, raw := range [][]byte{[]byte("{broken"), []byte(`{"schema":99}`)} {
		if err := os.WriteFile(deadPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		before = obs.snapshot()
		if discoveryMgr.ShardRetired(ctx, rDead) {
			t.Fatalf("invalid/unsupported on-disk file %q reported retired", raw)
		}
		wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{
			"state/read_record": 1,
		})
	}

	// Non-shard records and invalid fields fail closed with zero file operations.
	coreRec := rLive
	coreRec.Kind = "core"
	emptyKindRec := rLive
	emptyKindRec.Kind = ""
	badIDRec := rLive
	badIDRec.ID = "not-32-hex"
	badPortRec := rLive
	badPortRec.Port = 0
	badTimeRec := rLive
	badTimeRec.StartedAt = "invalid"
	before = obs.snapshot()
	for _, bad := range []Record{{}, coreRec, emptyKindRec, badIDRec, badPortRec, badTimeRec} {
		if discoveryMgr.ShardRetired(ctx, bad) {
			t.Fatalf("invalid/non-shard record %+v reported retired", bad)
		}
	}

	// Wrong manager kind, mismatched instance manager, no-cache manager, cancelled/nil context, and closed manager fail closed.
	if coreMgr.ShardRetired(ctx, rLive) {
		t.Fatal("core manager ShardRetired did not fail closed")
	}
	ptyMgr, err := NewManager(EnsureOptions{Kind: "pty", CacheDir: root, Observe: obs.observe})
	if err != nil {
		t.Fatal(err)
	}
	defer ptyMgr.Close()
	if ptyMgr.ShardRetired(ctx, rLive) {
		t.Fatal("pty manager ShardRetired did not fail closed")
	}
	otherInstMgr, err := coreMgr.ShardManager(idSibling)
	if err != nil {
		t.Fatal(err)
	}
	defer otherInstMgr.Close()
	if otherInstMgr.ShardRetired(ctx, rLive) {
		t.Fatal("mismatched instance manager ShardRetired did not fail closed")
	}
	noCacheMgr, err := NewManager(EnsureOptions{Kind: "shard", Observe: obs.observe})
	if err != nil {
		t.Fatal(err)
	}
	defer noCacheMgr.Close()
	if noCacheMgr.ShardRetired(ctx, rLive) {
		t.Fatal("empty-cache manager ShardRetired did not fail closed")
	}
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if discoveryMgr.ShardRetired(cancelledCtx, rLive) {
		t.Fatal("cancelled context ShardRetired did not fail closed")
	}
	if discoveryMgr.ShardRetired(nil, rLive) { //nolint:staticcheck // test nil context guard
		t.Fatal("nil context ShardRetired did not fail closed")
	}
	closedMgr, err := coreMgr.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	if err := closedMgr.Close(); err != nil {
		t.Fatal(err)
	}
	if closedMgr.ShardRetired(ctx, rLive) {
		t.Fatal("closed manager ShardRetired did not fail closed")
	}
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{})

	if siblingDialed.Load() {
		t.Fatal("ShardRetired dialed sibling listener")
	}
}

func TestShardManagerAdapter(t *testing.T) {
	parent := &Manager{opts: EnsureOptions{CacheDir: t.TempDir()}}
	for _, adapter := range []string{"agy", "codex"} {
		mgr, err := parent.ShardManagerFor(strings.Repeat("a", 32), adapter)
		if err != nil {
			t.Fatal(err)
		}
		if mgr.opts.ShardAdapter != adapter || mgr.opts.Kind != "shard" || mgr.opts.InstanceID != strings.Repeat("a", 32) {
			t.Fatalf("options: %+v", mgr.opts)
		}
	}
	legacy, err := parent.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.opts.ShardAdapter != "" || parent.opts.ShardAdapter != "" {
		t.Fatal("adapter leaked")
	}
}

// This child exits before bootstrap; the parent checks the actual executable argv.
func init() {
	if path := os.Getenv("WS_TEST_SHARD_ADAPTER_ARGV"); path != "" && len(os.Args) > 1 && os.Args[1] == "holder" {
		if err := os.WriteFile(path, []byte(strings.Join(os.Args[1:], "\n")), 0600); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
}

func TestShardAdapterBootstrapPropagation(t *testing.T) {
	for _, adapter := range []string{"", "agy", "codex"} {
		t.Run(adapter, func(t *testing.T) {
			root := t.TempDir()
			capture := filepath.Join(root, "argv")
			t.Setenv("WS_TEST_SHARD_ADAPTER_ARGV", capture)
			executable, err := CurrentExecutableIdentity(nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = launchCore(integrationContext(t), filepath.Join(root, "holders-go", "shards"), EnsureOptions{Kind: "shard", InstanceID: strings.Repeat("a", 32), ShardAdapter: adapter, Executable: executable})
			if err == nil {
				t.Fatal("capture child unexpectedly bootstrapped")
			}
			data, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			args := string(data)
			if adapter == "" {
				if strings.Contains(args, "--shard-adapter") {
					t.Fatalf("legacy argv: %s", args)
				}
			} else if !strings.Contains(args, "--shard-adapter="+adapter+"\n") && !strings.HasSuffix(args, "--shard-adapter="+adapter) {
				t.Fatalf("missing adapter: %s", args)
			}
		})
	}
}
