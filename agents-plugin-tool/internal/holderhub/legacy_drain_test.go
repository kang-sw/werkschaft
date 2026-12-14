package holderhub

import (
	"context"
	"encoding/json"
	"errors"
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

type drainHolder struct {
	svc    *core.Service
	record core.Record
}

// startRecordedHolder serves an in-process holder and publishes its schema-1
// record under <root>/holders-go[/pty], exactly where a daemon of that layout
// would leave it. Children are fixture processes finished at cleanup.
func startRecordedHolder(t *testing.T, root, idDigit, hashDigit, kind string) drainHolder {
	t.Helper()
	var mu sync.Mutex
	var all []*process
	ready, ended := make(chan struct{}), make(chan struct{})
	var recordPath string
	endpoint := core.Endpoint{ID: strings.Repeat(idDigit, 32), Kind: kind, ProtocolVersion: 1, BinaryHash: strings.Repeat(hashDigit, 64), Token: strings.Repeat("a", 64)}
	svc, err := core.NewService(core.Options{Endpoint: endpoint, Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
		p := newProcess()
		mu.Lock()
		all = append(all, p)
		mu.Unlock()
		if kind == "pty" {
			return &ptyProcess{process: p}, nil
		}
		return p, nil
	}), Hooks: core.Hooks{
		Ready:   func(context.Context, core.Endpoint) error { close(ready); return nil },
		Cleanup: func(context.Context, core.Endpoint) error { return os.Remove(recordPath) },
	}})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = svc.Serve(ctx, listener) }()
	wstestutil.WaitSignal(t, kind+" holder ready", ready)
	t.Cleanup(func() {
		mu.Lock()
		for _, p := range all {
			p.finish()
		}
		mu.Unlock()
		cancel()
		wstestutil.WaitSignal(t, kind+" holder joined", ended)
	})
	_, portText, _ := net.SplitHostPort(svc.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	safe := false
	record := core.Record{Schema: 1, ID: endpoint.ID, PID: 9999, Port: port, Token: endpoint.Token, Kind: kind, ProtocolVersion: 1, BinaryHash: endpoint.BinaryHash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &safe}
	dir := filepath.Join(root, "holders-go")
	if kind == "pty" {
		dir = filepath.Join(dir, "pty")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record)
	recordPath = filepath.Join(dir, record.Generation()+".json")
	if err := os.WriteFile(recordPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return drainHolder{svc: svc, record: record}
}

// orphanedChild spawns a running child on behalf of a departed daemon: the
// spawning connection closes, leaving the child for the next daemon's census.
func orphanedChild(t *testing.T, holder drainHolder) string {
	t.Helper()
	ctx, cancel := callContext(t)
	defer cancel()
	c, err := core.Dial(ctx, holder.svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	raw, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kind, mode := "worker", "pipe"
	if holder.record.Kind == "pty" {
		kind, mode = "terminal", "pty"
	}
	if _, err := c.Spawn(ctx, core.SpawnSpec{ChildID: raw, Kind: kind, Mode: mode, Argv: []string{"fixture"}, Cwd: os.TempDir(), Env: []string{}}); err != nil {
		t.Fatal(err)
	}
	return mappedKind(holder.record.Kind, raw)
}

type legacyDrainFixture struct {
	h                           *Hub
	legacyRoot, liveRoot        string
	legacyCore, legacyPTY       *drainHolder
	liveCore, livePTY           drainHolder
	legacyCoreID, legacyPTYID   string
	legacyCoreMgr, legacyPTYMgr *core.Manager
}

// newLegacyDrainFixture mirrors the production layout: current managers own
// <state>/live and drain-only managers read the pre-cutover <state> namespace.
// The legacy Core generation shares the current Core hash, so only its
// drain-only origin can authorize its retirement; legacy PTY has another hash.
func newLegacyDrainFixture(t *testing.T, withLegacy bool) *legacyDrainFixture {
	t.Helper()
	state := t.TempDir()
	f := &legacyDrainFixture{legacyRoot: state, liveRoot: filepath.Join(state, "live")}
	if withLegacy {
		lc := startRecordedHolder(t, f.legacyRoot, "4", "6", "core")
		lp := startRecordedHolder(t, f.legacyRoot, "5", "5", "pty")
		f.legacyCore, f.legacyPTY = &lc, &lp
		f.legacyCoreID = orphanedChild(t, lc)
		f.legacyPTYID = orphanedChild(t, lp)
	}
	f.liveCore = startRecordedHolder(t, f.liveRoot, "6", "6", "core")
	f.livePTY = startRecordedHolder(t, f.liveRoot, "7", "7", "pty")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manager := func(kind, root, hashDigit string, drain bool) *core.Manager {
		m, err := core.NewManager(core.EnsureOptions{Kind: kind, CacheDir: root, DrainOnly: drain, Executable: core.ExecutableIdentity{Path: exe, Hash: strings.Repeat(hashDigit, 64)}})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	f.legacyCoreMgr = manager("core", f.legacyRoot, "6", true)
	f.legacyPTYMgr = manager("pty", f.legacyRoot, "7", true)
	f.h = New(Options{
		Legacy:     wsholder.New(wsholder.Options{Dir: filepath.Join(state, "holders")}),
		Core:       manager("core", f.liveRoot, "6", false),
		PTY:        manager("pty", f.liveRoot, "7", false),
		LegacyCore: f.legacyCoreMgr,
		LegacyPTY:  f.legacyPTYMgr,
		OnExit:     func(wsholder.Descriptor, wsholder.Exit) error { return nil },
	})
	t.Cleanup(f.h.Close)
	return f
}

func generationOf(h *Hub, recordID string) *generation {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.generations[recordID]
}

func listed(l wsholder.Listing, id string) bool {
	for _, info := range l.Holders {
		if info.ID == id {
			return true
		}
	}
	return false
}

func discoveredIDs(t *testing.T, root, kind string) []string {
	t.Helper()
	ctx, cancel := callContext(t)
	defer cancel()
	records, err := core.Discover(ctx, core.DiscoveryOptions{Kind: kind, CacheDir: root})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range records {
		ids = append(ids, d.Record.ID)
	}
	return ids
}

// launchCurrent admits one Core and one PTY child and proves both landed on
// the current namespace's generations, never on a drain-only one.
func (f *legacyDrainFixture) launchCurrent(t *testing.T) (string, string) {
	t.Helper()
	coreID, err := f.h.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	spawn(t, f.h, coreID)
	ptyID := launchPTY(t, f.h, "terminal")
	spawnPTY(t, f.h, ptyID)
	if e := entryOf(f.h, coreID); e == nil || e.generation.record.ID != f.liveCore.record.ID {
		t.Fatalf("new Core child left the current namespace: %+v", e)
	}
	if e := entryOf(f.h, ptyID); e == nil || e.generation.record.ID != f.livePTY.record.ID {
		t.Fatalf("new PTY child left the current namespace: %+v", e)
	}
	return coreID, ptyID
}

func (f *legacyDrainFixture) assertAdopted(t *testing.T) {
	t.Helper()
	f.h.Scan()
	l := f.h.List()
	if l.Incomplete || !listed(l, f.legacyCoreID) || !listed(l, f.legacyPTYID) {
		t.Fatalf("pre-cutover children not adopted: incomplete=%v holders=%+v", l.Incomplete, l.Holders)
	}
	if e := entryOf(f.h, f.legacyCoreID); e == nil || e.generation.record.ID != f.legacyCore.record.ID {
		t.Fatal("legacy Core child not bound to its drain-only generation")
	}
	if e := entryOf(f.h, f.legacyPTYID); e == nil || e.generation.record.ID != f.legacyPTY.record.ID {
		t.Fatal("legacy PTY child not bound to its drain-only generation")
	}
	f.h.mu.Lock()
	marked := f.h.drainOnly[f.legacyCore.record.ID] && f.h.drainOnly[f.legacyPTY.record.ID] && !f.h.drainOnly[f.liveCore.record.ID] && !f.h.drainOnly[f.livePTY.record.ID]
	f.h.mu.Unlock()
	if !marked {
		t.Fatal("drain-only origin not tracked per generation")
	}
}

// A one-namespace census must not retire the other namespace's generations.
func (f *legacyDrainFixture) assertNamespacesUnchanged(t *testing.T) {
	t.Helper()
	if got := discoveredIDs(t, f.legacyRoot, "core"); len(got) != 1 || got[0] != f.legacyCore.record.ID {
		t.Fatalf("pre-cutover Core namespace changed: %v", got)
	}
	if got := discoveredIDs(t, f.legacyRoot, "pty"); len(got) != 1 || got[0] != f.legacyPTY.record.ID {
		t.Fatalf("pre-cutover PTY namespace changed: %v", got)
	}
	if got := discoveredIDs(t, f.liveRoot, "core"); len(got) != 1 || got[0] != f.liveCore.record.ID {
		t.Fatalf("current Core namespace changed: %v", got)
	}
	if got := discoveredIDs(t, f.liveRoot, "pty"); len(got) != 1 || got[0] != f.livePTY.record.ID {
		t.Fatalf("current PTY namespace changed: %v", got)
	}
}

func TestLegacyDrainAdoptsAndRetiresPreCutoverGenerations(t *testing.T) {
	f := newLegacyDrainFixture(t, true)
	f.assertAdopted(t)
	coreID, ptyID := f.launchCurrent(t)
	f.assertNamespacesUnchanged(t)
	for _, m := range []*core.Manager{f.legacyCoreMgr, f.legacyPTYMgr} {
		var refused *core.Error
		if _, err := m.Ensure(context.Background()); !errors.As(err, &refused) || refused.Code != "drain_only" {
			t.Fatalf("drain-only manager Ensure = %v", err)
		}
	}
	// Live pre-cutover children keep their generations serving.
	f.h.retireOtherHashes()
	if f.legacyCore.svc.State() != "accepting" || f.legacyPTY.svc.State() != "accepting" {
		t.Fatal("drain-only generation retired while its child was live")
	}
	legacyCoreGen, legacyPTYGen := generationOf(f.h, f.legacyCore.record.ID), generationOf(f.h, f.legacyPTY.record.ID)
	for _, id := range []string{f.legacyCoreID, f.legacyPTYID} {
		if err := f.h.Stop(id); err != nil {
			t.Fatalf("stop %s: %v", id, err)
		}
	}
	waitRetired(t, f.h, f.legacyCore.svc, legacyCoreGen)
	waitRetired(t, f.h, f.legacyPTY.svc, legacyPTYGen)
	if f.liveCore.svc.State() != "accepting" || f.livePTY.svc.State() != "accepting" {
		t.Fatal("current generation retired with the drained namespace")
	}
	f.h.Scan()
	l := f.h.List()
	if l.Incomplete || !listed(l, coreID) || !listed(l, ptyID) || listed(l, f.legacyCoreID) || listed(l, f.legacyPTYID) {
		t.Fatalf("post-retirement census: incomplete=%v holders=%+v", l.Incomplete, l.Holders)
	}
	if got := discoveredIDs(t, f.legacyRoot, "core"); len(got) != 0 {
		t.Fatalf("retired pre-cutover Core record remains: %v", got)
	}
	if got := discoveredIDs(t, f.legacyRoot, "pty"); len(got) != 0 {
		t.Fatalf("retired pre-cutover PTY record remains: %v", got)
	}
	f.h.mu.Lock()
	marks := len(f.h.drainOnly)
	f.h.mu.Unlock()
	if marks != 0 {
		t.Fatalf("drain-only marks outlived retirement: %d", marks)
	}
}

func TestLegacyDrainFullStopStopsBothNamespaces(t *testing.T) {
	f := newLegacyDrainFixture(t, true)
	f.assertAdopted(t)
	coreID, ptyID := f.launchCurrent(t)
	holders := []drainHolder{*f.legacyCore, *f.legacyPTY, f.liveCore, f.livePTY}
	gensByID := make(map[string]*generation, len(holders))
	for _, holder := range holders {
		g := generationOf(f.h, holder.record.ID)
		if g == nil {
			t.Fatalf("missing generation %s before full stop", holder.record.ID)
		}
		gensByID[holder.record.ID] = g
	}
	result, release := f.h.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("full stop left survivors: %+v", result.Remaining)
	}
	stopped := map[string]bool{}
	for _, id := range result.Stopped {
		stopped[id] = true
	}
	for _, id := range []string{f.legacyCoreID, f.legacyPTYID, coreID, ptyID} {
		if !stopped[id] {
			t.Fatalf("full stop skipped %s: %v", id, result.Stopped)
		}
	}
	for _, holder := range holders {
		waitRetired(t, f.h, holder.svc, gensByID[holder.record.ID])
	}
	f.h.mu.Lock()
	gens, marks := len(f.h.generations), len(f.h.drainOnly)
	f.h.mu.Unlock()
	if gens != 0 || marks != 0 {
		t.Fatalf("full stop retained generations=%d drain marks=%d", gens, marks)
	}
}

func TestLegacyDrainAbsentNamespaceIsNoop(t *testing.T) {
	f := newLegacyDrainFixture(t, false)
	f.h.Scan()
	if l := f.h.List(); l.Incomplete {
		t.Fatalf("missing pre-cutover namespace made the census incomplete: %+v", l)
	}
	f.launchCurrent(t)
	if _, err := f.legacyCoreMgr.Ensure(context.Background()); err == nil {
		t.Fatal("drain-only manager admitted an Ensure")
	}
	if _, err := os.Stat(filepath.Join(f.legacyRoot, "holders-go")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("drain-only managers created the pre-cutover namespace: %v", err)
	}
	f.h.mu.Lock()
	gens, marks := len(f.h.generations), len(f.h.drainOnly)
	f.h.mu.Unlock()
	if gens != 2 || marks != 0 {
		t.Fatalf("census generations=%d drain marks=%d", gens, marks)
	}
	liveCoreGen, livePTYGen := generationOf(f.h, f.liveCore.record.ID), generationOf(f.h, f.livePTY.record.ID)
	if liveCoreGen == nil || livePTYGen == nil {
		t.Fatalf("missing live generation before full stop: core=%v pty=%v", liveCoreGen, livePTYGen)
	}
	result, release := f.h.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("full stop without a pre-cutover namespace: %+v", result.Remaining)
	}
	waitRetired(t, f.h, f.liveCore.svc, liveCoreGen)
	waitRetired(t, f.h, f.livePTY.svc, livePTYGen)
}
