package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func coreRequiredManager(t *testing.T, root, hash string) *core.Manager {
	t.Helper()
	m, err := core.NewManager(core.EnsureOptions{
		CacheDir:   root,
		Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: hash},
		PrepareLaunch: func(context.Context) (core.ExecutableIdentity, func(), error) {
			return core.ExecutableIdentity{}, nil, errors.New("fixture forbids subprocesses")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func coreRequiredHub(t *testing.T, f *coreShardFixture, configure ...func(*Options)) *Hub {
	t.Helper()
	o := Options{
		Core:              coreRequiredManager(t, f.root, f.s.Endpoint().BinaryHash),
		Legacy:            wsholder.New(wsholder.Options{Dir: filepath.Join(t.TempDir(), "legacy")}),
		RequireCoreShards: true,
	}
	for _, change := range configure {
		change(&o)
	}
	h := New(o)
	t.Cleanup(h.Close)
	return h
}

func TestCoreRequiredColdAdmissionAndNoStandaloneFallback(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	if h.shardDiscovery != nil {
		t.Fatal("Core-required hub created standalone shard discovery")
	}
	// The hub has not scanned: admission must discover/adopt the real Core
	// generation through Core, without touching standalone shard discovery.
	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
	if err != nil || !IsShardID(id) {
		t.Fatalf("cold admission id=%q err=%v", id, err)
	}
	launches, _ := f.wire.snapshot()
	if len(launches) != 1 || launches[0].CandidateInstanceID == "" || launches[0].CandidateInstanceID[:16] == "" {
		t.Fatalf("launches=%+v", launches)
	}
	if f.native.Load() != 0 || f.factories.Load() != 1 {
		t.Fatalf("native=%d factories=%d", f.native.Load(), f.factories.Load())
	}
	if _, err := os.Stat(filepath.Join(f.root, "holders-go", "shards")); !os.IsNotExist(err) {
		t.Fatalf("tenant admission created standalone shard discovery: %v", err)
	}
	h.mu.Lock()
	g := h.entries[id].generation
	valid := len(h.generations) == 1 && h.generations[g.record.ID] == g && h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if !valid {
		t.Fatal("cold admission did not verify the real Core generation")
	}

	// No Core manager must refuse rather than fall back to standalone shards.
	standalone := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), RequireCoreShards: true})
	t.Cleanup(standalone.Close)
	if standalone.shardDiscovery != nil {
		t.Fatal("missing Core manager exposed standalone discovery")
	}
	if _, err := standalone.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"}); err == nil {
		t.Fatal("Core-required hub admitted without Core")
	}
}

func TestCoreRequiredMisconfiguredHubFailsClosed(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f, func(o *Options) { o.RequireCoreShards = false })
	h.Scan()
	h.mu.Lock()
	verified := false
	for _, g := range h.generations {
		if h.coreGenerationVerifiedLocked(g) {
			verified = true
		}
	}
	h.mu.Unlock()
	if !verified {
		t.Fatal("fixture Core was not verified before misconfiguration check")
	}
	if _, err := h.LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"}); !errors.Is(err, errCoreShardsRequired) {
		t.Fatalf("misconfigured hub LaunchShard err=%v, want errCoreShardsRequired", err)
	}
	h.DrainShards("agy", "slot", 7)
	h.DrainShardProfile("codex", "slot2", "profile-p")
	launches, drains := f.wire.snapshot()
	if len(launches) != 0 || len(drains) != 0 {
		t.Fatalf("misconfigured hub reached Core: launches=%d drains=%d", len(launches), len(drains))
	}
	h.mu.Lock()
	buckets, floors := len(h.shards), len(h.shardFloor)
	h.mu.Unlock()
	if buckets != 0 || floors != 0 {
		t.Fatalf("misconfigured hub selected standalone shards: buckets=%d floors=%d", buckets, floors)
	}
	if f.native.Load() != 0 || f.factories.Load() != 0 {
		t.Fatalf("misconfigured hub spawned: native=%d factories=%d", f.native.Load(), f.factories.Load())
	}
}

func writeRecordFile(t *testing.T, root string, rec core.Record) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "holders-go"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "holders-go", rec.Generation()+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCoreRequiredAuthenticationAndIncompleteCensusFailClosed(t *testing.T) {
	t.Run("authentication", func(t *testing.T) {
		f := newCoreShardFixture(t)
		root := t.TempDir()
		rec := f.g.record
		rec.Token = strings.Repeat("9", 64)
		writeRecordFile(t, root, rec)
		h := New(Options{
			Core:              coreRequiredManager(t, root, f.s.Endpoint().BinaryHash),
			Legacy:            wsholder.New(wsholder.Options{Dir: t.TempDir()}),
			RequireCoreShards: true,
		})
		t.Cleanup(h.Close)
		if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"}); err == nil {
			t.Fatal("unauthenticated Core admitted a tenant")
		}
		h.mu.Lock()
		uncertain := h.coreUncertain
		h.mu.Unlock()
		launches, _ := f.wire.snapshot()
		if !uncertain || len(launches) != 0 || f.native.Load() != 0 {
			t.Fatalf("uncertain=%v launches=%d native=%d", uncertain, len(launches), f.native.Load())
		}
		// Restore the authenticated record; a complete scan must recover while
		// never admitting a tenant before authentication succeeds.
		rec.Token = f.s.Endpoint().Token
		writeRecordFile(t, root, rec)
		h.Scan()
		h.mu.Lock()
		uncertain = h.coreUncertain
		h.mu.Unlock()
		if uncertain {
			t.Fatal("complete scan did not clear Core uncertainty")
		}
		if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"}); err != nil {
			t.Fatalf("recovered admission: %v", err)
		}
	})
	t.Run("incomplete-inventory", func(t *testing.T) {
		f := newCoreShardFixture(t)
		h := coreRequiredHub(t, f)
		h.Scan()
		f.wire.setReply(func(op string, b []byte) ([]byte, error) {
			if op == "shard_inventory" {
				var rep struct {
					ID uint64 `json:"request_id"`
				}
				if err := json.Unmarshal(b, &rep); err != nil {
					return nil, err
				}
				return []byte(fmt.Sprintf("{\"request_id\":%d,\"ok\":false,\"error\":{\"code\":\"inventory_failed\",\"message\":\"injected incomplete census\"}}\n", rep.ID)), nil
			}
			return b, nil
		})
		defer f.wire.setReply(nil)
		h.Scan()
		h.mu.Lock()
		uncertain := h.coreUncertain && h.coreShardInventoryErrorLocked() != nil
		h.mu.Unlock()
		if !uncertain {
			t.Fatal("incomplete Core tenant census did not retain uncertainty")
		}
		if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"}); err == nil {
			t.Fatal("incomplete Core census admitted a tenant")
		}
		launches, _ := f.wire.snapshot()
		if len(launches) != 0 {
			t.Fatalf("incomplete census reached shard_launch: %+v", launches)
		}
		f.wire.setReply(nil)
		h.Scan()
		if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"}); err != nil {
			t.Fatalf("complete rescan did not recover admission: %v", err)
		}
	})
}

func TestCoreRequiredInFlightCensusBlocksFastAdmission(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "list" {
			once.Do(func() { close(entered); <-release })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		h.Scan()
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "in-flight scan joined", scanDone)
	})
	wstestutil.WaitSignal(t, "in-flight Core census list", entered)
	h.mu.Lock()
	uncertain := h.coreUncertain
	h.mu.Unlock()
	if !uncertain {
		t.Fatal("in-flight Core scan left uncertainty clear")
	}
	type launchResult struct {
		id  string
		err error
	}
	results := make(chan launchResult, 1)
	authBefore := f.wire.count("auth")
	go func() {
		id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"})
		results <- launchResult{id, err}
	}()
	var early *launchResult
	wstestutil.Wait(t, "slow path discovery while scan in flight", func() (bool, string) {
		select {
		case r := <-results:
			early = &r
			return true, "admission returned"
		default:
		}
		return f.wire.count("auth") > authBefore, fmt.Sprintf("auth=%d", f.wire.count("auth"))
	})
	if early != nil {
		t.Fatalf("fast path admitted during incomplete scan: id=%s err=%v", early.id, early.err)
	}
	unblock()
	wstestutil.WaitSignal(t, "in-flight scan completed", scanDone)
	var got launchResult
	wstestutil.Wait(t, "admission after complete scan", func() (bool, string) {
		select {
		case got = <-results:
			return true, "returned"
		default:
			return false, "pending"
		}
	})
	if got.err != nil || got.id == "" {
		t.Fatalf("admission after scan id=%q err=%v", got.id, got.err)
	}
}

func TestCoreRequiredCensusPreservesErrorUntilComplete(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	h.mu.Lock()
	var g *generation
	for _, candidate := range h.generations {
		g = candidate
	}
	prior := errors.New("prior census failure")
	if g == nil {
		h.mu.Unlock()
		t.Fatal("scan did not adopt the real Core")
	}
	g.err = prior
	c := g.clients[harnessRole]
	h.mu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "list" {
			once.Do(func() { close(entered); <-release })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.censusRole(ctx, g, c, nil)
	}()
	wstestutil.WaitSignal(t, "blocked full census", entered)
	h.mu.Lock()
	stillPrior := g.err == prior
	h.mu.Unlock()
	if !stillPrior {
		t.Fatal("census cleared an error before completing")
	}
	unblock()
	wstestutil.WaitSignal(t, "full census joined", done)
	h.mu.Lock()
	cleared := g.err == nil && h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if !cleared {
		t.Fatal("complete census did not clear error and verify generation")
	}
}

func TestCoreRequiredStaleCensusCannotClearNewerError(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	h.mu.Lock()
	var g *generation
	for _, candidate := range h.generations {
		g = candidate
	}
	if g == nil {
		h.mu.Unlock()
		t.Fatal("scan did not adopt the real Core")
	}
	c := g.clients[harnessRole]
	h.mu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "list" {
			once.Do(func() { close(entered); <-release })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.censusRole(ctx, g, c, nil)
	}()
	wstestutil.WaitSignal(t, "stale census in list", entered)
	newer := errors.New("newer Core census failure")
	h.mu.Lock()
	h.setGenerationErrorLocked(g, newer)
	h.markIncompleteLocked("core")
	h.mu.Unlock()
	unblock()
	wstestutil.WaitSignal(t, "stale census joined", done)
	h.mu.Lock()
	kept := g.err == newer && !h.coreGenerationVerifiedLocked(g)
	errNow := g.err
	verified := h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if !kept {
		t.Fatalf("stale successful census cleared newer error: err=%v verified=%v", errNow, verified)
	}
}

func TestCoreRequiredCompetingSlowSelectionPreservesScanUncertainty(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	entered, release := make(chan struct{}), make(chan struct{})
	var gateMu sync.Mutex
	gateBlocked := false
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "auth" {
			gateMu.Lock()
			block := !gateBlocked
			if block {
				gateBlocked = true
			}
			gateMu.Unlock()
			if block {
				close(entered)
				<-release
			}
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		h.Scan()
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "competing scan joined", scanDone)
	})
	wstestutil.WaitSignal(t, "scan discovery auth", entered)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	type ensureResult struct {
		g   *generation
		err error
	}
	result := make(chan ensureResult, 1)
	go func() {
		g, err := h.ensureCoreShardGeneration(ctx)
		result <- ensureResult{g, err}
	}()
	var got ensureResult
	wstestutil.Wait(t, "competing slow selection completed", func() (bool, string) {
		select {
		case got = <-result:
			return true, "returned"
		default:
			return false, "pending"
		}
	})
	if got.err == nil || got.g != nil || !errors.Is(got.err, errCoreShardInventory) {
		t.Fatalf("slow selection during competing census g=%v err=%v, want errCoreShardInventory refusal", got.g, got.err)
	}
	h.mu.Lock()
	uncertainWhileScanning := h.coreUncertain
	h.mu.Unlock()
	if !uncertainWhileScanning {
		t.Fatal("competing slow selection cleared uncertainty while scan in flight")
	}
	unblock()
	wstestutil.WaitSignal(t, "competing scan completed", scanDone)
	h.mu.Lock()
	uncertainAfter := h.coreUncertain
	inFlight := h.coreInventoryInFlight
	h.mu.Unlock()
	if uncertainAfter || inFlight != 0 {
		t.Fatalf("complete scan did not clear uncertainty: uncertain=%v inFlight=%d", uncertainAfter, inFlight)
	}
	recovered, err := h.ensureCoreShardGeneration(ctx)
	if err != nil || recovered == nil {
		t.Fatalf("selection after competing scan g=%v err=%v", recovered, err)
	}
}

func TestCoreRequiredIncompleteCensusCannotProveAbsence(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	ghost := &generation{record: core.Record{Schema: 1, ID: strings.Repeat("e", 32), Kind: "core",
		ProtocolVersion: 1, BinaryHash: strings.Repeat("2", 64)}}
	h.mu.Lock()
	h.generations[ghost.record.ID] = ghost
	h.mu.Unlock()
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "list" {
			var rep struct {
				ID uint64 `json:"request_id"`
			}
			if err := json.Unmarshal(b, &rep); err != nil {
				return nil, err
			}
			return []byte(fmt.Sprintf("{\"request_id\":%d,\"ok\":false,\"error\":{\"code\":\"inventory_failed\",\"message\":\"injected partial census\"}}\n", rep.ID)), nil
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	h.Scan()
	h.mu.Lock()
	kept := h.generations[ghost.record.ID] == ghost
	incomplete := h.coreInventoryIncompleteLocked()
	h.mu.Unlock()
	if !kept {
		t.Fatal("incomplete Core census forgot an unseen generation")
	}
	if !incomplete {
		t.Fatal("incomplete Core census was not reported incomplete")
	}
	if listing := h.ListForStartup(true); !listing.Incomplete {
		t.Fatal("incomplete Core census presented shard inventory as authoritative")
	}
	f.wire.setReply(nil)
	h.Scan()
	h.mu.Lock()
	removed := h.generations[ghost.record.ID] == nil
	h.mu.Unlock()
	if !removed {
		t.Fatal("complete Core census did not remove the absent ghost generation")
	}
}

func TestCoreRequiredPTYUncertaintyDoesNotBlockShardInventory(t *testing.T) {
	f := newCoreShardFixture(t)
	badRoot := filepath.Join(t.TempDir(), "pty-not-a-directory")
	if err := os.WriteFile(badRoot, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	pty, err := core.NewManager(core.EnsureOptions{
		Kind: "pty", CacheDir: badRoot, DrainOnly: true,
		Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: f.s.Endpoint().BinaryHash},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := coreRequiredHub(t, f, func(o *Options) { o.PTY = pty })
	h.Scan()
	h.mu.Lock()
	ptyIncomplete := h.incomplete
	coreIncomplete := h.coreInventoryIncompleteLocked()
	h.mu.Unlock()
	if !ptyIncomplete {
		t.Fatal("failing PTY discovery did not record PTY uncertainty")
	}
	if coreIncomplete {
		t.Fatal("PTY uncertainty marked Core inventory incomplete")
	}
	if listing := h.ListForStartup(true); listing.Incomplete {
		t.Fatal("PTY uncertainty presented unrelated shard inventory as incomplete")
	}
	if err := h.Stop("gs-" + strings.Repeat("0", 32)); !errors.Is(err, wsholder.ErrUnknownHolder) {
		t.Fatalf("unrelated missing shard target=%v, want ErrUnknownHolder", err)
	}
	if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"}); err != nil {
		t.Fatalf("PTY uncertainty refused independent shard admission: %v", err)
	}
}

func TestCoreRequiredHarnessReplacementBeforeLaunchRequiresNewCensus(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	h.mu.Lock()
	var g *generation
	for _, candidate := range h.generations {
		g = candidate
	}
	if g == nil {
		h.mu.Unlock()
		t.Fatal("scan did not adopt the real Core")
	}
	old := g.clients[harnessRole]
	h.mu.Unlock()
	g.setupMu.Lock()
	held := true
	defer func() {
		if held {
			g.setupMu.Unlock()
		}
	}()
	type launchResult struct {
		id  string
		err error
	}
	result := make(chan launchResult, 1)
	go func() {
		id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
		result <- launchResult{id, err}
	}()
	wstestutil.Wait(t, "launch selected and pinned setup", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return g.setupUsers > 0, fmt.Sprintf("setupUsers=%d", g.setupUsers)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	next, err := core.Dial(ctx, f.s.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	h.adoptRole(g, next, harnessRole)
	h.mu.Lock()
	replaced := g.clients[harnessRole] == next && old != next && !h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if !replaced {
		t.Fatal("harness replacement did not invalidate verification")
	}
	var launchMu sync.Mutex
	var launchChecked bool
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "shard_launch" {
			h.mu.Lock()
			verified := g.clients[harnessRole] == next && h.coreGenerationVerifiedLocked(g) && g.err == nil
			h.mu.Unlock()
			launchMu.Lock()
			launchChecked = verified
			launchMu.Unlock()
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	held = false
	g.setupMu.Unlock()
	var got launchResult
	wstestutil.Wait(t, "launch after harness replacement", func() (bool, string) {
		select {
		case got = <-result:
			return true, "returned"
		default:
			return false, "pending"
		}
	})
	if got.err != nil || got.id == "" {
		t.Fatalf("launch id=%q err=%v", got.id, got.err)
	}
	launchMu.Lock()
	checked := launchChecked
	launchMu.Unlock()
	if !checked {
		t.Fatal("ShardLaunch used an unverified replaced harness client")
	}
	h.mu.Lock()
	finalClient := g.clients[harnessRole]
	verified := h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if finalClient != next || !verified {
		t.Fatalf("final client=%p want=%p verified=%v", finalClient, next, verified)
	}
}

func TestCoreRequiredHarnessReplacementDuringFloorsRequiresNewCensus(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	// Establish a local floor without updating the generation's applied
	// version, so the next LaunchShard must replay it before admission.
	h.DrainShards("agy", "slot", 5)
	h.mu.Lock()
	var g *generation
	for _, candidate := range h.generations {
		g = candidate
	}
	if g == nil {
		h.mu.Unlock()
		t.Fatal("scan did not adopt the real Core")
	}
	old := g.clients[harnessRole]
	h.mu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "shard_drain" {
			once.Do(func() { close(entered); <-release })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	type launchResult struct {
		id  string
		err error
	}
	result := make(chan launchResult, 1)
	go func() {
		id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "slot"})
		result <- launchResult{id, err}
	}()
	wstestutil.WaitSignal(t, "launch floor replay", entered)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	next, err := core.Dial(ctx, f.s.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	h.adoptRole(g, next, harnessRole)
	h.mu.Lock()
	replaced := g.clients[harnessRole] == next && old != next && !h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if !replaced {
		t.Fatal("harness replacement did not invalidate verification")
	}
	var launchMu sync.Mutex
	var launchChecked bool
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "shard_launch" {
			h.mu.Lock()
			verified := g.clients[harnessRole] == next && h.coreGenerationVerifiedLocked(g) && g.err == nil
			h.mu.Unlock()
			launchMu.Lock()
			launchChecked = verified
			launchMu.Unlock()
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	unblock()
	var got launchResult
	wstestutil.Wait(t, "launch after floor-time harness replacement", func() (bool, string) {
		select {
		case got = <-result:
			return true, "returned"
		default:
			return false, "pending"
		}
	})
	if got.err != nil || got.id == "" {
		t.Fatalf("launch id=%q err=%v", got.id, got.err)
	}
	launchMu.Lock()
	checked := launchChecked
	launchMu.Unlock()
	if !checked {
		t.Fatal("ShardLaunch used an unverified replaced harness client after floor replay")
	}
}

type launchTapConn struct {
	net.Conn
	mu       sync.Mutex
	launches int
}

func (c *launchTapConn) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"op":"shard_launch"`)) {
		c.mu.Lock()
		c.launches++
		c.mu.Unlock()
	}
	return c.Conn.Write(b)
}

func (c *launchTapConn) launchCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.launches
}

func dialLaunchTap(t *testing.T, ctx context.Context, ep core.Endpoint) (*core.Client, *launchTapConn) {
	t.Helper()
	var tap *launchTapConn
	c, err := core.Dial(ctx, ep, core.ClientOptions{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		tap = &launchTapConn{Conn: conn}
		return tap, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return c, tap
}

func TestCoreRequiredNewerFailedDiscoveryRefusesSupersededSelection(t *testing.T) {
	f := newCoreShardFixture(t)
	legacyRoot := t.TempDir()
	legacy, err := core.NewManager(core.EnsureOptions{
		Kind: "core", CacheDir: legacyRoot, DrainOnly: true,
		Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: f.s.Endpoint().BinaryHash},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := coreRequiredHub(t, f, func(o *Options) { o.LegacyCore = legacy })
	h.Scan()
	h.mu.Lock()
	var g *generation
	for _, candidate := range h.generations {
		g = candidate
	}
	if g == nil {
		h.mu.Unlock()
		t.Fatal("scan did not adopt the real Core")
	}
	h.clearCoreGenerationVerifiedLocked(g)
	before := h.coreUncertainFailure
	h.mu.Unlock()
	recordPath := filepath.Join(f.root, "holders-go", g.record.Generation()+".json")
	recordBytes, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(legacyRoot, "holders-go")
	t.Cleanup(func() {
		_ = os.WriteFile(recordPath, recordBytes, 0600)
		_ = os.Remove(legacyPath)
	})

	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := sync.OnceFunc(func() { close(release) })
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "list" {
			once.Do(func() { close(entered); <-release })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	type launchResult struct {
		id  string
		err error
	}
	result := make(chan launchResult, 1)
	launchDone := make(chan struct{})
	go func() {
		defer close(launchDone)
		id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
		result <- launchResult{id, err}
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "superseded selection joined", launchDone)
	})
	wstestutil.WaitSignal(t, "superseded selection census list", entered)

	// A newer failed discovery must not carry g.err: hide the active record so
	// the concurrent census does not need this blocked connection, and make the
	// legacy namespace discovery fail after this selection pass started.
	if err := os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("not-a-directory"), 0600); err != nil {
		t.Fatal(err)
	}
	h.scanCoreWithBudget(30 * time.Second)
	h.mu.Lock()
	failedEpoch := h.coreUncertain && h.coreUncertainFailure > before &&
		h.coreShardInventoryErrorLocked() == nil && g.err == nil
	h.mu.Unlock()
	if !failedEpoch {
		t.Fatal("newer failed discovery did not leave uncertainty without a generation error")
	}
	if err := os.WriteFile(recordPath, recordBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(legacyPath); err != nil {
		t.Fatal(err)
	}
	unblock()
	var got launchResult
	wstestutil.Wait(t, "superseded selection refused", func() (bool, string) {
		select {
		case got = <-result:
			return true, "returned"
		default:
			return false, "pending"
		}
	})
	if got.err == nil || got.id != "" || !errors.Is(got.err, errCoreShardInventory) {
		t.Fatalf("superseded launch id=%q err=%v, want errCoreShardInventory refusal", got.id, got.err)
	}
	h.mu.Lock()
	uncertain := h.coreUncertain
	verified := h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if !uncertain || !verified {
		t.Fatalf("superseded selection uncertain=%v verified=%v", uncertain, verified)
	}
	launches, _ := f.wire.snapshot()
	if len(launches) != 0 {
		t.Fatalf("superseded selection reached shard_launch: %+v", launches)
	}

	f.wire.setReply(nil)
	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
	if err != nil || id == "" {
		t.Fatalf("recovered admission id=%q err=%v", id, err)
	}
	h.mu.Lock()
	uncertain = h.coreUncertain
	h.mu.Unlock()
	if uncertain {
		t.Fatal("recovered admission left Core uncertainty")
	}
	launches, _ = f.wire.snapshot()
	if len(launches) != 1 {
		t.Fatalf("recovered launches=%d want 1", len(launches))
	}
	if _, err := os.Stat(filepath.Join(f.root, "holders-go", "shards")); !os.IsNotExist(err) {
		t.Fatalf("Core-required admission created standalone shard discovery: %v", err)
	}
}

func TestCoreRequiredExecRoleReplacementDuringFloorsUsesCurrentClient(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	h.Scan()
	// Establish a local floor without updating the generation's applied
	// version, so the next LaunchShard must replay it before admission.
	h.DrainShards("agy", "slot", 5)
	h.mu.Lock()
	var g *generation
	for _, candidate := range h.generations {
		g = candidate
	}
	if g == nil {
		h.mu.Unlock()
		t.Fatal("scan did not adopt the real Core")
	}
	h.mu.Unlock()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var dialMu sync.Mutex
	var taps []*launchTapConn
	h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
		c, tap := dialLaunchTap(t, ctx, ep)
		dialMu.Lock()
		taps = append(taps, tap)
		dialMu.Unlock()
		return c, nil
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := sync.OnceFunc(func() { close(release) })
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "shard_drain" {
			once.Do(func() { close(entered); <-release })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)
	type launchResult struct {
		id  string
		err error
	}
	result := make(chan launchResult, 1)
	launchDone := make(chan struct{})
	go func() {
		defer close(launchDone)
		id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{
			RingBytes: 1024, Session: json.RawMessage(`{"kind":"exec"}`),
		}, wsholder.ShardKey{Harness: "agy", Slot: "slot"})
		result <- launchResult{id, err}
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "exec role launch joined", launchDone)
	})
	wstestutil.WaitSignal(t, "exec launch floor replay", entered)
	dialMu.Lock()
	if len(taps) != 1 {
		dialMu.Unlock()
		t.Fatalf("exec role dials=%d want 1", len(taps))
	}
	oldTap := taps[0]
	dialMu.Unlock()
	next, nextTap := dialLaunchTap(t, ctx, f.s.Endpoint())
	t.Cleanup(func() { _ = next.Close() })
	h.adoptRole(g, next, execRole)
	h.mu.Lock()
	replaced := g.clients[execRole] == next
	h.mu.Unlock()
	if !replaced {
		t.Fatal("exec role replacement did not install new client")
	}
	unblock()
	var got launchResult
	wstestutil.Wait(t, "exec launch after role replacement", func() (bool, string) {
		select {
		case got = <-result:
			return true, "returned"
		default:
			return false, "pending"
		}
	})
	if got.err != nil || got.id == "" {
		t.Fatalf("exec launch id=%q err=%v", got.id, got.err)
	}
	if nextTap.launchCount() != 1 || oldTap.launchCount() != 0 {
		t.Fatalf("launch clients next=%d old=%d, want next=1 old=0", nextTap.launchCount(), oldTap.launchCount())
	}
	h.mu.Lock()
	finalClient := g.clients[execRole]
	harness := g.clients[harnessRole]
	verified := h.coreGenerationVerifiedLocked(g)
	h.mu.Unlock()
	if finalClient != next || harness == nil || !verified {
		t.Fatalf("final exec client=%p want=%p harness=%p verified=%v", finalClient, next, harness, verified)
	}
}

func TestCoreRequiredLegacyCoreErrorNotClearedByActiveRediscovery(t *testing.T) {
	f := newCoreShardFixture(t)
	badRoot := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(badRoot, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := core.NewManager(core.EnsureOptions{
		Kind:       "core",
		CacheDir:   badRoot,
		DrainOnly:  true,
		Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: f.s.Endpoint().BinaryHash},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := coreRequiredHub(t, f, func(o *Options) { o.LegacyCore = legacy })
	h.Scan()
	h.mu.Lock()
	uncertain := h.coreUncertain
	h.mu.Unlock()
	if !uncertain {
		t.Fatal("legacy Core discovery error did not mark Core uncertainty")
	}
	if listing := h.ListForStartup(true); !listing.Incomplete {
		t.Fatal("incomplete Core discovery presented shard inventory as authoritative")
	}
	if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"}); err == nil {
		t.Fatal("admission ignored independent legacy Core error")
	}
	h.mu.Lock()
	stillUncertain := h.coreUncertain
	h.mu.Unlock()
	if !stillUncertain {
		t.Fatal("active-only rediscovery cleared independent legacy Core error")
	}
	launches, _ := f.wire.snapshot()
	if len(launches) != 0 {
		t.Fatalf("legacy error reached shard_launch: %+v", launches)
	}
}

func startCompatCore(t *testing.T, f *coreShardFixture, id, hash string) *core.Service {
	t.Helper()
	ep := core.Endpoint{ID: id, Kind: "core", ProtocolVersion: 1, BinaryHash: hash, Token: strings.Repeat("5", 64)}
	ready, ended := make(chan struct{}), make(chan struct{})
	o := core.Options{
		Endpoint: ep, Clock: f.clock, IdleGrace: 48 * time.Hour, UnconsumedGrace: 48 * time.Hour,
		Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			return nil, errors.New("unexpected native spawn")
		}),
		ShardNeutralDir: filepath.Join(f.root, "holders-go", "shards"), ShardDiagnostics: io.Discard,
		ShardAdapters: func(string, string, io.Writer) (core.ShardStarter, error) {
			return &coreShardStarter{fixture: f}, nil
		},
		Hooks: core.Hooks{Ready: func(context.Context, core.Endpoint) error { close(ready); return nil }},
	}
	s, err := core.NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(ended)
		_ = s.Serve(ctx, ln)
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "compat Core joined", ended)
	})
	wstestutil.WaitSignal(t, "compat Core ready", ready)
	return s
}

func writeCompatRecord(t *testing.T, root string, s *core.Service, started time.Time) core.Record {
	t.Helper()
	ep := s.Endpoint()
	_, portText, err := net.SplitHostPort(ep.Address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	unsafe := false
	r := core.Record{Schema: 1, ID: ep.ID, PID: os.Getpid(), Port: port, Token: ep.Token, Kind: "core",
		ProtocolVersion: 1, BinaryHash: ep.BinaryHash, StartedAt: started.UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe}
	if err := os.MkdirAll(filepath.Join(root, "holders-go"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "holders-go", r.Generation()+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCoreRequiredSelectsExpectedCapableAndCompatibleNonRetiring(t *testing.T) {
	f := newCoreShardFixture(t)
	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	now := time.Now().UTC()
	// Expected hash wins even when a later compatible generation exists.
	root := t.TempDir()
	expectedRecord := writeCompatRecord(t, root, f.s, now)
	writeCompatRecord(t, root, compat, now.Add(time.Second))
	hm := coreRequiredManager(t, root, f.s.Endpoint().BinaryHash)
	h := New(Options{Core: hm, Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), RequireCoreShards: true})
	t.Cleanup(h.Close)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	g, err := h.ensureCoreShardGeneration(ctx)
	if err != nil || g == nil || g.record.ID != expectedRecord.ID {
		t.Fatalf("expected selection g=%+v err=%v want=%s", g, err, expectedRecord.ID)
	}

	// Without the expected hash, the authenticated compatible generation is
	// chosen; a retiring generation is never selected.
	compatRoot := t.TempDir()
	compatRecord := writeCompatRecord(t, compatRoot, compat, now)
	hm2 := coreRequiredManager(t, compatRoot, f.s.Endpoint().BinaryHash)
	h2 := New(Options{Core: hm2, Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), RequireCoreShards: true})
	t.Cleanup(h2.Close)
	g2, err := h2.ensureCoreShardGeneration(ctx)
	if err != nil || g2 == nil || g2.record.ID != compatRecord.ID {
		t.Fatalf("compatible selection g=%+v err=%v want=%s", g2, err, compatRecord.ID)
	}
	h2.mu.Lock()
	g2.retiring = true
	h2.mu.Unlock()
	if _, err := h2.ensureCoreShardGeneration(ctx); err == nil {
		t.Fatal("retiring generation was selected")
	}

	// A drain-only legacy generation is never selected for tenant admission.
	drainLegacy, err := core.NewManager(core.EnsureOptions{
		Kind: "core", CacheDir: compatRoot, DrainOnly: true,
		Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: f.s.Endpoint().BinaryHash},
	})
	if err != nil {
		t.Fatal(err)
	}
	h3 := New(Options{
		Core:              coreRequiredManager(t, t.TempDir(), f.s.Endpoint().BinaryHash),
		LegacyCore:        drainLegacy,
		Legacy:            wsholder.New(wsholder.Options{Dir: t.TempDir()}),
		RequireCoreShards: true,
	})
	t.Cleanup(h3.Close)
	if _, err := h3.ensureCoreShardGeneration(ctx); err == nil {
		t.Fatal("drain-only generation was selected")
	}
}

func TestCoreRequiredCredentialsDrainAndSingleDiscovery(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	if h.shardDiscovery != nil {
		t.Fatal("Core-required hub created standalone shard discovery")
	}
	authBefore := f.wire.count("auth")
	listBefore := f.wire.count("list")
	inventoryBefore := f.wire.count("shard_inventory")
	const callers = 4
	type launchResult struct {
		id  string
		err error
	}
	results := make(chan launchResult, callers)
	var wg sync.WaitGroup
	keys := []wsholder.ShardKey{{Harness: "agy"}, {Harness: "codex"}, {Harness: "pi-rpc"}, {Harness: "acp"}}
	for _, key := range keys {
		key := key
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, key)
			results <- launchResult{id, err}
		}()
	}
	joined := make(chan struct{})
	go func() {
		wg.Wait()
		close(joined)
	}()
	wstestutil.WaitSignal(t, "concurrent cold admissions joined", joined)
	ids := map[string]bool{}
	for i := 0; i < callers; i++ {
		r := <-results
		if r.err != nil || r.id == "" {
			t.Fatalf("concurrent admission id=%q err=%v", r.id, r.err)
		}
		ids[r.id] = true
	}
	if len(ids) != callers {
		t.Fatalf("admission IDs=%v", ids)
	}
	// One manager discovery authenticates the record (temp client), then one
	// adopted harness client is attached and censused once for all callers.
	if got := f.wire.count("auth") - authBefore; got != 2 {
		t.Fatalf("single discovery auth attaches=%d, want 2", got)
	}
	if got := f.wire.count("list") - listBefore; got != 1 {
		t.Fatalf("single discovery Core lists=%d, want 1", got)
	}
	if got := f.wire.count("shard_inventory") - inventoryBefore; got != 1 {
		t.Fatalf("single discovery tenant inventories=%d, want 1", got)
	}
	launches, _ := f.wire.snapshot()
	if len(launches) != callers {
		t.Fatalf("launches=%d want %d", len(launches), callers)
	}
	candidates := map[string]bool{}
	for _, l := range launches {
		if len(l.CandidateInstanceID) != 32 || l.CandidateInstanceID[:16] == "" || l.CandidateInstanceID[16:] == strings.Repeat("0", 16) {
			t.Fatalf("mandatory candidate identity missing: %+v", l)
		}
		candidates[l.CandidateInstanceID] = true
	}
	if len(candidates) != callers {
		t.Fatalf("candidate identities=%v", candidates)
	}
	h.DrainShards("agy", "slot", 7)
	h.DrainShardProfile("codex", "slot2", "profile-p")
	_, drains := f.wire.snapshot()
	if len(drains) != 2 {
		t.Fatalf("drains=%+v", drains)
	}
	for _, d := range drains {
		if d.DaemonBootNonce == "" || d.DaemonBootNonce != h.shardBoot {
			t.Fatalf("mandatory daemon boot nonce missing: %+v boot=%s", d, h.shardBoot)
		}
	}
	if drains[0].Harness != "agy" || drains[0].Slot != "slot" || drains[0].CredGen != 7 {
		t.Fatalf("credential drain=%+v", drains[0])
	}
	if drains[1].Harness != "codex" || drains[1].Slot != "slot2" || drains[1].Profile == nil || *drains[1].Profile != "profile-p" {
		t.Fatalf("profile drain=%+v", drains[1])
	}
	if _, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy", Slot: "slot"}); err != nil {
		t.Fatalf("post-floor launch: %v", err)
	}
	launches, _ = f.wire.snapshot()
	if launches[len(launches)-1].CredGen != 7 {
		t.Fatalf("floor not applied to launch: %+v", launches[len(launches)-1])
	}
	if _, err := os.Stat(filepath.Join(f.root, "holders-go", "shards")); !os.IsNotExist(err) {
		t.Fatalf("Core-required admission created standalone shard discovery: %v", err)
	}
}

func TestCoreRequiredTenantSpawnExpiryStopRetirementAndLocking(t *testing.T) {
	f := newCoreShardFixture(t)
	h := coreRequiredHub(t, f)
	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	e := h.entries[id]
	raw := e.raw
	h.mu.Unlock()
	if e == nil {
		t.Fatal("launch entry missing")
	}
	f.clock.advance(20 * time.Second) // service sweep removes the expired reservation
	_, err = h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"})
	var expired *core.Error
	if !errors.As(err, &expired) || expired.Code != "result_expired" || !expired.Uncertain || expired.PreAdmission {
		t.Fatalf("post-sweep Spawn expiry=%v", err)
	}
	h.mu.Lock()
	retained := h.entries[id] == e && e.spawnAttempted && e.status.State == "reserved" && e.raw == raw && !e.status.Acked
	h.mu.Unlock()
	if !retained {
		t.Fatal("authoritative tenant expiry lost the unspawned reservation")
	}
	if err := h.Stop(id); err != nil {
		t.Fatalf("Stop after service sweep: %v", err)
	}
	h.mu.Lock()
	retired := h.entries[id] == nil && h.rawIDs[raw] == ""
	h.mu.Unlock()
	if !retired || f.wire.count("stop") == 0 {
		t.Fatalf("expired reservation retired=%v stopRPC=%d", retired, f.wire.count("stop"))
	}
	// Replacement admission uses a fresh reservation identity, never the old raw.
	replacement, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy"})
	if err != nil || replacement == id {
		t.Fatalf("replacement id=%q err=%v old=%s", replacement, err, id)
	}
	h.mu.Lock()
	replacementRaw := h.entries[replacement].raw
	h.mu.Unlock()
	if replacementRaw == raw {
		t.Fatalf("replacement reused raw identity %s", raw)
	}

	// stopError must classify/validate reservation state under Hub.mu while
	// delivery or another goroutine mutates status.
	id2, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	e2 := h.entries[id2]
	raw2 := e2.raw
	client := e2.clientLocked()
	h.mu.Unlock()
	stopMut := make(chan struct{})
	var writers sync.WaitGroup
	writers.Add(2)
	go func() {
		defer writers.Done()
		for {
			select {
			case <-stopMut:
				return
			default:
			}
			h.mu.Lock()
			if e2.status.State == "reserved" {
				e2.status.State = "running"
			} else {
				e2.status.State = "reserved"
			}
			e2.status.Acked = !e2.status.Acked
			h.mu.Unlock()
		}
	}()
	callerDone := make(chan struct{})
	go func() {
		defer writers.Done()
		defer close(callerDone)
		for i := 0; i < 200; i++ {
			_ = h.stopError(id2, e2, client, &core.Error{Code: "result_expired", ChildID: raw2})
		}
	}()
	wstestutil.WaitSignal(t, "stopError concurrent caller joined", callerDone)
	close(stopMut)
	joined := make(chan struct{})
	go func() {
		writers.Wait()
		close(joined)
	}()
	wstestutil.WaitSignal(t, "stopError locking regression joined", joined)
}
