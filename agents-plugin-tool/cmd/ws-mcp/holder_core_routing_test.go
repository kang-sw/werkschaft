package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type routingSink struct {
	mu     sync.Mutex
	events map[string][]wsholder.Event
}

func newRoutingSink() *routingSink {
	return &routingSink{events: map[string][]wsholder.Event{}}
}

func (s *routingSink) HolderEvent(id string, e wsholder.Event) {
	s.mu.Lock()
	s.events[id] = append(s.events[id], e)
	s.mu.Unlock()
}

func (s *routingSink) output(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, e := range s.events[id] {
		if e.Event == "output" {
			b.Write(e.Data)
		}
	}
	return b.String()
}

func (s *routingSink) dump(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, e := range s.events[id] {
		code := 0
		if e.ExitCode != nil {
			code = *e.ExitCode
		}
		fmt.Fprintf(&b, "[%s stream=%s data=%q exit=%d reason=%q]", e.Event, e.Stream, string(e.Data), code, e.Reason)
	}
	return b.String()
}

func (s *routingSink) count(id, event string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.events[id] {
		if e.Event == event {
			n++
		}
	}
	return n
}

type routingRig struct {
	t               *testing.T
	dir, cache      string
	root, slot, exe string
	identity        core.ExecutableIdentity
	sink            *routingSink
}

func newRoutingRig(t *testing.T) *routingRig {
	t.Helper()
	identity := cutoverIdentity(t, "")
	dir := wstestutil.CanonicalTempDir(t)
	// The production Core cache root is also the fixture root: the shard host
	// runs in <cache>/holders-go/shards and the fixture derives its root from
	// the bundled runtime path below that directory.
	cache := filepath.Join(dir, "live")
	root := cache
	slot := filepath.Join(root, "slot")
	for _, d := range []string{root, slot, filepath.Join(root, "peer")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &routingRig{t: t, dir: dir, cache: cache, root: root, slot: slot, exe: exe, identity: identity, sink: newRoutingSink()}
}

// openHub uses the actual production constructor and config: a separate Core
// cache root under the dashboard state directory and mandatory Core shards.
func (r *routingRig) openHub() *holderhub.Hub { return r.openHubObserve(nil) }

func (r *routingRig) openHubObserve(observe core.Observer) *holderhub.Hub {
	link := &hostedExecLink{}
	link.unavailable.Store(true)
	h := newDashboardHoldersWithCore(r.dir, io.Discard, link, core.EnsureOptions{CacheDir: r.cache, Executable: r.identity, Observe: observe})
	h.AddSink(r.sink)
	return h
}

func (r *routingRig) cleanupCore() {
	r.t.Helper()
	link := &hostedExecLink{}
	link.unavailable.Store(true)
	h := newDashboardHoldersWithCore(r.dir, io.Discard, link, core.EnsureOptions{CacheDir: r.cache, Executable: r.identity})
	result, release := h.StopAllFenced()
	release()
	h.Close()
	if len(result.Remaining) != 0 {
		r.t.Errorf("routing cleanup left %+v", result.Remaining)
	}
	cleanupHolderGeneration(r.t, r.cache, r.identity, nil)
}

func (r *routingRig) launchPeer(h *holderhub.Hub, session string) (string, int) {
	r.t.Helper()
	id, err := h.LaunchShard(wsholder.LaunchSpec{Session: json.RawMessage(session), RingBytes: 4096},
		wsholder.ShardKey{Harness: wsagent.BackendPiRPC, Slot: "slot", Profile: "shared", CredGen: 1})
	if err != nil {
		r.t.Fatalf("production shard launch: %v", err)
	}
	if !holderhub.IsShardID(id) {
		r.t.Fatalf("production shard launch returned non-tenant id %q", id)
	}
	cwd := filepath.Join(r.root, "peer")
	st, err := h.Spawn(id, wsholder.SpawnSpec{
		Cwd: cwd, Mode: "pipe", Argv: []string{r.exe, filepath.Join(r.root, "pi-mux-host.mjs"), "--mux"},
		Env: map[string]string{"HOLDER_MUX_FIXTURE": "1", "PI_CODING_AGENT_DIR": r.slot},
	})
	if err != nil {
		r.t.Fatalf("production tenant spawn: %v", err)
	}
	open, err := json.Marshal(map[string]any{
		"type": "open", "cwd": cwd, "agentDir": r.slot, "args": []string{"--mode", "rpc", "-e", "builtin:ws-bridge"},
		"mcp": map[string]string{"url": "https://invalid.test/peer", "token": "fixture-secret-peer"},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := h.Input(id, append(open, []byte("\n{\"type\":\"get_state\"}\n")...), false); err != nil {
		r.t.Fatalf("tenant open input: %v", err)
	}
	return id, st.PID
}

func waitRoutingOutput(t *testing.T, sink *routingSink, id, want string, count int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("tenant output %q count %d", want, count), func() (bool, string) {
		got := sink.output(id)
		return strings.Count(got, want) >= count, fmt.Sprintf("output=%q events=%s", got, sink.dump(id))
	})
}

func assertNoStandaloneShardNamespace(t *testing.T, dir, cache string) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	entries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: cache, Kind: "shard"})
	if err != nil || len(entries) != 0 {
		t.Fatalf("standalone shard discovery entries=%d err=%v", len(entries), err)
	}
	for _, root := range []string{filepath.Join(dir, wsholder.DirName, "shards"), filepath.Join(cache, wsholder.DirName, "shards")} {
		files, err := os.ReadDir(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file.Name(), ".json") || strings.HasSuffix(file.Name(), ".owner.lock") {
				t.Fatalf("standalone shard namespace file %s", filepath.Join(root, file.Name()))
			}
		}
	}
}

func routingCoreEntries(t *testing.T, cache string) []core.Discovered {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	found, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func routingCoreRecords(t *testing.T, cache string) []core.Record {
	t.Helper()
	var records []core.Record
	for _, entry := range routingCoreEntries(t, cache) {
		if entry.Err != nil {
			t.Fatal(entry.Err)
		}
		records = append(records, entry.Record)
	}
	return records
}

func routingCoreClient(t *testing.T, cache string) *core.Client {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var record core.Record
	wstestutil.Wait(t, "isolated authenticated Core holder", func() (bool, string) {
		found, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: cache})
		if err != nil {
			return false, err.Error()
		}
		if len(found) != 1 || !found[0].Authenticated || found[0].Err != nil {
			return false, fmt.Sprintf("generations=%d", len(found))
		}
		record = found[0].Record
		return true, ""
	})
	client, err := core.Attach(ctx, record)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func waitRoutingNoTenantChild(t *testing.T, client *core.Client, pid int) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	wstestutil.Wait(t, "Core tenant child acknowledged and absent", func() (bool, string) {
		inv, err := client.ShardInventory(ctx, core.ShardInventoryOptions{})
		if err != nil {
			return false, err.Error()
		}
		for _, tenant := range inv.Tenants {
			for _, child := range tenant.Children {
				if child.PID == pid && (child.State != "exited" || !child.Acked) {
					return false, fmt.Sprintf("tenant=%s state=%s child=%s state=%s acked=%v", tenant.TenantID, tenant.State, child.ChildID, child.State, child.Acked)
				}
			}
		}
		return true, ""
	})
}

func routingRandomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func writeRoutingCoreRecord(t *testing.T, cache string, rec core.Record) string {
	t.Helper()
	dir := filepath.Join(cache, "holders-go")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, rec.Generation()+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCoreRoutingProductionShardFirstEmptyRoot(t *testing.T) {
	r := newRoutingRig(t)
	t.Cleanup(r.cleanupCore)
	h := r.openHub()
	defer h.Close()

	// No prior Scan or Core generation exists: the first shard admission must
	// start Core and reserve a real Core tenant.
	id, pid := r.launchPeer(h, `{"kind":"worker","name":"peer"}`)
	waitRoutingOutput(t, r.sink, id, "state-peer", 1)
	if records := routingCoreRecords(t, r.cache); len(records) != 1 {
		t.Fatalf("Core generations=%d", len(records))
	}
	assertNoStandaloneShardNamespace(t, r.dir, r.cache)

	client := routingCoreClient(t, r.cache)
	defer client.Close()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	inv, err := client.ShardInventory(ctx, core.ShardInventoryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, tenant := range inv.Tenants {
		if tenant.Key.Harness != wsagent.BackendPiRPC {
			continue
		}
		for _, child := range tenant.Children {
			if child.PID == pid && child.State == "running" {
				seen = true
			}
		}
	}
	if !seen {
		t.Fatalf("active tenant child pid %d missing from Core inventory %+v", pid, inv)
	}
	h.Scan()
	listing := h.ListForStartup(true)
	if listing.Incomplete || len(listing.Holders) != 1 || listing.Holders[0].ID != id || !listing.Holders[0].Attached {
		t.Fatalf("production shard listing=%+v", listing)
	}
}

func TestCoreRoutingFailClosedWithoutStandaloneFallback(t *testing.T) {
	t.Run("authentication-uncertainty", func(t *testing.T) {
		r := newRoutingRig(t)
		t.Cleanup(r.cleanupCore)
		rec := startRoutingCoreService(t, r.identity)
		bad := rec
		bad.Token = routingRandomHex(t, 32)
		recordPath := writeRoutingCoreRecord(t, r.cache, bad)
		// Remove the test-owned record before the shared teardown inspects the
		// root; the in-process service never publishes or unlinks its own record.
		t.Cleanup(func() { _ = os.Remove(recordPath) })

		h := r.openHub()
		defer h.Close()
		_, err := h.LaunchShard(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"worker"}`)}, wsholder.ShardKey{Harness: wsagent.BackendPiRPC, Slot: "slot"})
		var protocol *core.Error
		if !errors.As(err, &protocol) || protocol.Code != "authentication" {
			t.Fatalf("unauthenticated Core admission error=%v", err)
		}
		assertNoStandaloneShardNamespace(t, r.dir, r.cache)
		entries := routingCoreEntries(t, r.cache)
		if len(entries) != 1 || entries[0].Record.ID != rec.ID || entries[0].Authenticated {
			t.Fatalf("uncertain Core spawned another generation: %+v", entries)
		}
	})

	t.Run("missing-capability", func(t *testing.T) {
		r := newRoutingRig(t)
		t.Cleanup(r.cleanupCore)
		rec := startRoutingCoreService(t, r.identity)
		recordPath := writeRoutingCoreRecord(t, r.cache, rec)
		t.Cleanup(func() { _ = os.Remove(recordPath) })

		h := r.openHub()
		defer h.Close()
		_, err := h.LaunchShard(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"worker"}`)}, wsholder.ShardKey{Harness: wsagent.BackendPiRPC, Slot: "slot"})
		var protocol *core.Error
		if !errors.As(err, &protocol) || protocol.Code != "unsupported_feature" || !protocol.PreAdmission {
			t.Fatalf("missing capability error=%v", err)
		}
		assertNoStandaloneShardNamespace(t, r.dir, r.cache)
		entries := routingCoreEntries(t, r.cache)
		if len(entries) != 1 || entries[0].Record.ID != rec.ID || !entries[0].Authenticated {
			t.Fatalf("missing capability spawned another generation: %+v", entries)
		}
	})
}

// startRoutingCoreService runs an isolated in-process Core endpoint that never
// launches subprocesses or advertises multi-tenant shards. Its record carries
// this process's exact kernel identity so discovery distinguishes a live
// unauthenticated endpoint from a dead record.
func startRoutingCoreService(t *testing.T, identity core.ExecutableIdentity) core.Record {
	t.Helper()
	ep := core.Endpoint{ID: routingRandomHex(t, 16), Kind: "core", ProtocolVersion: 1, BinaryHash: identity.Hash, Token: routingRandomHex(t, 32)}
	ready, ended := make(chan struct{}), make(chan struct{})
	service, err := core.NewService(core.Options{
		Endpoint: ep, IdleGrace: 48 * time.Hour, UnconsumedGrace: 48 * time.Hour,
		Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			return nil, errors.New("fixture forbids native spawn")
		}),
		Hooks: core.Hooks{Ready: func(context.Context, core.Endpoint) error { close(ready); return nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = service.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "routing Core service joined", ended)
	})
	wstestutil.WaitSignal(t, "routing Core service ready", ready)
	startedAt, ticks := routingSelfIdentity(t)
	unsafe := false
	return core.Record{
		Schema: 1, ID: ep.ID, PID: os.Getpid(), Port: ln.Addr().(*net.TCPAddr).Port,
		Token: ep.Token, Kind: "core", ProtocolVersion: 1, BinaryHash: ep.BinaryHash,
		StartedAt: startedAt, StartTicks: ticks, RestartSafe: &unsafe,
	}
}

func routingSelfIdentity(t *testing.T) (string, uint64) {
	t.Helper()
	stamp, err := dashboardProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatalf("self process identity: %v", err)
	}
	parts := strings.Split(stamp, ":")
	switch runtime.GOOS {
	case "linux":
		ticks, err := strconv.ParseUint(stamp, 10, 64)
		if err != nil {
			t.Fatalf("self process ticks %q: %v", stamp, err)
		}
		return time.Now().UTC().Format(time.RFC3339Nano), ticks
	case "windows":
		if len(parts) != 2 {
			t.Fatalf("self process identity %q", stamp)
		}
		hi, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			t.Fatalf("self process identity %q: %v", stamp, err)
		}
		lo, err := strconv.ParseUint(parts[1], 10, 64)
		if err != nil {
			t.Fatalf("self process identity %q: %v", stamp, err)
		}
		nsec := (int64(hi)<<32 + int64(lo) - 116444736000000000) * 100
		return time.Unix(0, nsec).UTC().Format(time.RFC3339Nano), 1
	default:
		if len(parts) != 2 {
			t.Fatalf("self process identity %q", stamp)
		}
		sec, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			t.Fatalf("self process identity %q: %v", stamp, err)
		}
		usec, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			t.Fatalf("self process identity %q: %v", stamp, err)
		}
		return time.Unix(sec, usec*1000).UTC().Format(time.RFC3339Nano), 1
	}
}
func TestCoreRoutingSameMinorHotReloadTenantRecovery(t *testing.T) {
	r := newRoutingRig(t)
	t.Cleanup(r.cleanupCore)
	const replyID = "routetenant"
	if err := wsdashboard.WriteRegistration(r.dir, wsdashboard.Registration{ReplyID: replyID, Project: r.dir, Hosted: true}); err != nil {
		t.Fatal(err)
	}
	h1 := r.openHub()
	id, pid := r.launchPeer(h1, `{"kind":"lead","name":"peer","reply_id":"`+replyID+`"}`)
	waitRoutingOutput(t, r.sink, id, "state-peer", 1)
	h1.Close()

	// Same executable identity/minor: the successor adopts the existing Core
	// generation and recovers the live gs- tenant without restarting it.
	h2 := r.openHub()
	defer h2.Close()
	h2.Scan()
	wstestutil.Wait(t, "same-minor Core tenant recovery", func() (bool, string) {
		listing := h2.ListForStartup(true)
		for _, holder := range listing.Holders {
			if holder.ID == id && holder.Attached && holder.Child != nil && holder.Child.State == "running" && holder.Child.PID == pid {
				return !listing.Incomplete, fmt.Sprintf("incomplete=%v holders=%+v", listing.Incomplete, listing.Holders)
			}
		}
		return false, fmt.Sprintf("incomplete=%v holders=%+v", listing.Incomplete, listing.Holders)
	})
	if records := routingCoreRecords(t, r.cache); len(records) != 1 {
		t.Fatalf("same-minor reload created Core generations=%d", len(records))
	}
	if err := h2.Input(id, []byte("{\"type\":\"get_state\"}\n"), false); err != nil {
		t.Fatal(err)
	}
	waitRoutingOutput(t, r.sink, id, "state-peer", 2)

	if err := h2.Stop(id); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "single durable tenant exit delivered", func() (bool, string) {
		return r.sink.count(id, "exit") == 1, fmt.Sprintf("exits=%d", r.sink.count(id, "exit"))
	})
	var stoppedAt string
	wstestutil.Wait(t, "durable lead exit registration", func() (bool, string) {
		reg, err := wsdashboard.ReadRegistrationFresh(r.dir, replyID)
		if err != nil || reg.HostStoppedAt == "" {
			return false, fmt.Sprintf("reg=%+v err=%v", reg, err)
		}
		stoppedAt = reg.HostStoppedAt
		return true, ""
	})
	client := routingCoreClient(t, r.cache)
	defer client.Close()
	waitRoutingNoTenantChild(t, client, pid)
	wstestutil.Wait(t, "tenant retired from production listing", func() (bool, string) {
		listing := h2.ListForStartup(true)
		return !listing.Incomplete && len(listing.Holders) == 0, fmt.Sprintf("listing=%+v", listing)
	})
	// Repeated listings and census must not replay the durable exit or Ack.
	_ = h2.List()
	_ = h2.ListForStartup(true)
	h2.Scan()
	if got := r.sink.count(id, "exit"); got != 1 {
		t.Fatalf("duplicate exit events=%d", got)
	}
	reg, err := wsdashboard.ReadRegistrationFresh(r.dir, replyID)
	if err != nil || reg.HostStoppedAt != stoppedAt {
		t.Fatalf("durable exit rewritten: %q -> %q err=%v", stoppedAt, reg.HostStoppedAt, err)
	}
}

func TestCoreRoutingStartupCoreDiscoveryBarrier(t *testing.T) {
	r := newRoutingRig(t)
	t.Cleanup(r.cleanupCore)
	old := r.openHub()
	id, pid := r.launchPeer(old, `{"kind":"worker","name":"peer"}`)
	waitRoutingOutput(t, r.sink, id, "state-peer", 1)
	old.Close()

	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var claimed atomic.Bool
	observe := func(op core.FileOperation) {
		if op.Operation == "read_record" && claimed.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	}
	h := r.openHubObserve(observe)
	t.Cleanup(func() {
		unblock()
		h.Close()
	})
	done := make(chan struct{})
	var pass <-chan struct{}
	go func() {
		defer close(done)
		pass = h.ScanForRunnerStartup()
	}()
	wstestutil.WaitSignal(t, "startup Core discovery blocked on read_record", entered)
	select {
	case <-done:
		t.Fatal("startup scan completed while Core discovery was blocked")
	default:
	}
	if listing := h.ListForStartup(true); !listing.Incomplete {
		t.Fatalf("gs- listing reported complete during stalled Core discovery: %+v", listing)
	}
	if _, err := h.Status(id); !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) {
		t.Fatalf("stalled Core discovery Status error=%v, want incomplete", err)
	}
	// Release before waiting for startup completion. Publication and recovery
	// must not wait for Core discovery to finish first.
	unblock()
	wstestutil.WaitSignal(t, "startup scan returned after Core discovery release", done)
	wstestutil.WaitSignal(t, "startup shard pass completed", pass)
	wstestutil.Wait(t, "recovered Core tenant after stalled discovery", func() (bool, string) {
		listing := h.ListForStartup(true)
		if listing.Incomplete || len(listing.Holders) != 1 {
			return false, fmt.Sprintf("incomplete=%v holders=%+v", listing.Incomplete, listing.Holders)
		}
		holder := listing.Holders[0]
		if holder.ID != id || !holder.Attached || holder.Child == nil || holder.Child.State != "running" || holder.Child.PID != pid {
			return false, fmt.Sprintf("holder=%+v", holder)
		}
		return true, ""
	})
	if st, err := h.Status(id); err != nil || st.Child.PID != pid || st.Child.State != "running" {
		t.Fatalf("recovered tenant status=%+v err=%v", st, err)
	}
	if err := h.Input(id, []byte("{\"type\":\"get_state\"}\n"), false); err != nil {
		t.Fatal(err)
	}
	waitRoutingOutput(t, r.sink, id, "state-peer", 2)
}

func TestCoreRoutingDrainActiveTenant(t *testing.T) {
	r := newRoutingRig(t)
	t.Cleanup(r.cleanupCore)
	h := r.openHub()
	defer h.Close()
	id, pid := r.launchPeer(h, `{"kind":"worker","name":"peer"}`)
	waitRoutingOutput(t, r.sink, id, "state-peer", 1)

	h.DrainShards(wsagent.BackendPiRPC, "slot", 0)
	client := routingCoreClient(t, r.cache)
	defer client.Close()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	wstestutil.Wait(t, "active tenant drained in Core inventory", func() (bool, string) {
		inv, err := client.ShardInventory(ctx, core.ShardInventoryOptions{})
		if err != nil {
			return false, err.Error()
		}
		for _, tenant := range inv.Tenants {
			if tenant.Key.Harness != wsagent.BackendPiRPC || tenant.State != "draining" {
				continue
			}
			for _, child := range tenant.Children {
				if child.PID == pid && child.State == "running" {
					return true, ""
				}
			}
		}
		return false, fmt.Sprintf("tenants=%+v", inv.Tenants)
	})
	if err := h.Input(id, []byte("{\"type\":\"get_state\"}\n"), false); err != nil {
		t.Fatal(err)
	}
	waitRoutingOutput(t, r.sink, id, "state-peer", 2)
	assertNoStandaloneShardNamespace(t, r.dir, r.cache)
	if records := routingCoreRecords(t, r.cache); len(records) != 1 {
		t.Fatalf("drained production tenant Core generations=%d", len(records))
	}

	if err := h.Stop(id); err != nil {
		t.Fatal(err)
	}
	waitRoutingNoTenantChild(t, client, pid)
	wstestutil.Wait(t, "drained tenant retired from Core inventory", func() (bool, string) {
		inv, err := client.ShardInventory(ctx, core.ShardInventoryOptions{})
		if err != nil {
			return false, err.Error()
		}
		for _, tenant := range inv.Tenants {
			if tenant.Key.Harness == wsagent.BackendPiRPC && tenant.Key.Slot == "slot" {
				return false, fmt.Sprintf("tenant=%+v", tenant)
			}
		}
		return true, ""
	})
}
