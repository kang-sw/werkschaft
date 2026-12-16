package holderhub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	shardFixtureLiveLimitEnv     = "WS_SHARD_FIXTURE_LIVE_LIMIT"
	shardFixtureLifetimeLimitEnv = "WS_SHARD_FIXTURE_LIFETIME_LIMIT"
	shardFixtureModeEnv          = "WS_SHARD_FIXTURE_MODE"
	shardFixtureACPArg           = "--shard-fake-acp"
	shardFixturePipeArg          = "--shard-pipe-child"
)

var shardExeIdentity struct {
	once sync.Once
	id   core.ExecutableIdentity
	err  error
}

func shardExecutableIdentity(t *testing.T) core.ExecutableIdentity {
	t.Helper()
	shardExeIdentity.once.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			shardExeIdentity.err = err
			return
		}
		shardExeIdentity.id, shardExeIdentity.err = core.HashExecutable(exe, nil)
	})
	if shardExeIdentity.err != nil {
		t.Fatal(shardExeIdentity.err)
	}
	return shardExeIdentity.id
}

// handleShardFixtureService lets the test binary serve `holder serve --kind=shard`
// out-of-process when spawned by wsholdergo.EnsureHolder during TestShard* runs.
func handleShardFixtureService(args []string) (int, bool) {
	if len(args) <= 1 || args[1] != "holder" {
		return 0, false
	}
	// Read fixture overrides before ScrubServiceEnvironment clears WS_* keys.
	liveLimit, _ := strconv.Atoi(os.Getenv(shardFixtureLiveLimitEnv))
	lifetimeLimit, _ := strconv.Atoi(os.Getenv(shardFixtureLifetimeLimitEnv))
	if lifetimeLimit < 0 {
		lifetimeLimit = 0
	}
	mode := os.Getenv(shardFixtureModeEnv)

	rest := args[2:]
	if len(rest) == 0 || rest[0] != "serve" {
		fmt.Fprintln(os.Stderr, "expected holder serve")
		return 2, true
	}
	fs := flag.NewFlagSet("holder serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	kind := fs.String("kind", "", "")
	cacheDir := fs.String("cache-dir", "", "")
	instanceID := fs.String("instance-id", "", "")
	fs.String("shard-adapter", "", "fixture mode supplies the starter")
	idle := fs.Duration("idle-grace", core.DefaultIdleGrace, "")
	unconsumed := fs.Duration("unconsumed-grace", core.DefaultUnconsumedGrace, "")
	if err := fs.Parse(rest[1:]); err != nil {
		return 2, true
	}
	if *kind != "shard" {
		fmt.Fprintf(os.Stderr, "shard fixture supports --kind=shard only, got %q\n", *kind)
		return 2, true
	}
	bootstrap := core.BootstrapFromEnvironment()
	if err := core.VerifyBootstrapIdentity(bootstrap); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	core.ScrubServiceEnvironment()
	restartSafe, err := core.PrepareServiceProcess()
	if err != nil {
		fmt.Fprintf(os.Stderr, "shard fixture ownership: %v\n", err)
		return 1, true
	}
	var starter core.Starter
	switch mode {
	case "native":
		starter = core.NativeStarter()
	default:
		starter = acpshard.New(core.NativeStarter(), filepath.Join(*cacheDir, "holders-go", "shards"), os.Stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = core.ServeHolder(ctx, core.ServeOptions{
		InstanceID:      *instanceID,
		Starter:         starter,
		Kind:            *kind,
		CacheDir:        *cacheDir,
		IdleGrace:       *idle,
		UnconsumedGrace: *unconsumed,
		Limits: core.Limits{
			LiveEntries:     liveLimit,
			LifetimeEntries: uint64(lifetimeLimit),
		},
		Bootstrap:   bootstrap,
		RestartSafe: &restartSafe,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "shard fixture serve: %v\n", err)
		return 1, true
	}
	return 0, true
}

// TestShardFakeACPChild runs an isolated fake ACP JSON-RPC process when invoked
// with `--shard-fake-acp` by acpshard during TestShard* integration tests.
func TestShardFakeACPChild(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != shardFixtureACPArg {
		return
	}
	writeLine := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	initCount := 0
	nextSession := 0
	sessions := map[string]string{}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			initCount++
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]any{"name": "shard-fake-acp", "version": "1.0"},
					"initCount":       initCount,
					"hostPID":         os.Getpid(),
				},
			})
		case "session/new":
			var params struct {
				Cwd string `json:"cwd"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			nextSession++
			sid := fmt.Sprintf("sess-%d", nextSession)
			sessions[sid] = params.Cwd
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"sessionId": sid,
				},
			})
		case "session/prompt":
			var params struct {
				SessionID string `json:"sessionId"`
				Prompt    string `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content": map[string]any{
							"type": "text",
							"text": fmt.Sprintf("pid:%d:%s:%s", os.Getpid(), params.SessionID, params.Prompt),
						},
					},
				},
			})
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"sessionId":  params.SessionID,
					"sessionCwd": sessions[params.SessionID],
					"hostPID":    os.Getpid(),
					"initCount":  initCount,
				},
			})
		case "session/close":
			var params struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			delete(sessions, params.SessionID)
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"closed": params.SessionID},
			})
		}
	}
	os.Exit(0)
}

// TestShardPipeChild runs an isolated line-echo process when invoked with
// `--shard-pipe-child` by native-starter shard fixtures.
func TestShardPipeChild(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != shardFixturePipeArg {
		return
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stdout, "pipe-error:%v\n", err)
		os.Exit(1)
	}
	defer ln.Close()
	var writeMu sync.Mutex
	emit := func(line string) {
		writeMu.Lock()
		fmt.Fprintln(os.Stdout, line)
		writeMu.Unlock()
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(conn)
			for sc.Scan() {
				emit("ctrl:" + sc.Text())
			}
			conn.Close()
		}
	}()
	emit("pipe-ready:" + ln.Addr().String())
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		text := scanner.Text()
		if text == "exit" {
			emit("pipe-bye")
			os.Exit(0)
		}
		emit("pipe-reply:" + text)
	}
	os.Exit(0)
}

func newRealShardHub(t *testing.T, root string, onExit func(wsholder.Descriptor, wsholder.Exit) error) *Hub {
	t.Helper()
	return newShardFixtureHub(t, core.EnsureOptions{CacheDir: root, Executable: shardExecutableIdentity(t)}, onExit)
}

func newShardFixtureHub(t *testing.T, opts core.EnsureOptions, onExit func(wsholder.Descriptor, wsholder.Exit) error) *Hub {
	t.Helper()
	open := func(o core.EnsureOptions, exit func(wsholder.Descriptor, wsholder.Exit) error) *Hub {
		t.Helper()
		mgr, err := core.NewManager(o)
		if err != nil {
			t.Fatal(err)
		}
		return New(Options{
			Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(o.CacheDir, "holders")}),
			Core:   mgr,
			OnExit: exit,
		})
	}
	h := open(opts, onExit)
	wstestutil.CloseBeforeTempDir(t, func() error {
		// Close only detaches. A replacement hub or a gate cleanup may have
		// closed this hub already. In-process services have their own later
		// registrations, so they have joined by now.
		h.Close()
		dir := filepath.Join(opts.CacheDir, "holders-go", "shards")
		files, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, f := range files {
			if !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			// Rediscover only within this test root, without stale clients,
			// callbacks or launch gates. Explicit StopAll may have run already.
			cleaner := open(core.EnsureOptions{CacheDir: opts.CacheDir, Executable: opts.Executable},
				func(wsholder.Descriptor, wsholder.Exit) error { return nil })
			result, release := cleaner.StopAllFenced()
			release()
			cleaner.Close()
			if len(result.Remaining) != 0 {
				return fmt.Errorf("shard cleanup in %s: %+v", dir, result.Remaining)
			}
			break
		}
		// Shutdown can reply after unlinking the record but before ServeHolder
		// closes and removes the owner lock. Windows forbids deleting it then.
		wstestutil.Wait(t, "shard services released "+dir, func() (bool, string) {
			files, err := os.ReadDir(dir)
			if err != nil {
				return os.IsNotExist(err), err.Error()
			}
			for _, f := range files {
				if strings.HasSuffix(f.Name(), ".owner.lock") || strings.HasSuffix(f.Name(), ".json") {
					return false, f.Name()
				}
			}
			return true, "released"
		})
		return nil
	})
	return h
}

func shardChildEnv() map[string]string {
	env := map[string]string{}
	if runtime.GOOS == "windows" {
		env["SYSTEMROOT"] = os.Getenv("SYSTEMROOT")
	}
	return env
}

func shardACPSpawnSpec(t *testing.T, cwd string) wsholder.SpawnSpec {
	t.Helper()
	exe := shardExecutableIdentity(t)
	return wsholder.SpawnSpec{
		Argv: []string{exe.Path, "-test.run=^TestShardFakeACPChild$", "--", shardFixtureACPArg},
		Mode: "pipe",
		Cwd:  cwd,
		Env:  shardChildEnv(),
	}
}

func shardPipeSpawnSpec(t *testing.T, cwd string) wsholder.SpawnSpec {
	t.Helper()
	exe := shardExecutableIdentity(t)
	return wsholder.SpawnSpec{
		Argv: []string{exe.Path, "-test.run=^TestShardPipeChild$", "--", shardFixturePipeArg},
		Mode: "pipe",
		Cwd:  cwd,
		Env:  shardChildEnv(),
	}
}

type shardSinkEvent struct {
	id    string
	event wsholder.Event
}

type shardRecorderSink struct {
	mu      sync.Mutex
	events  []shardSinkEvent
	outputs map[string]string
	exits   map[string]wsholder.Event
	gateFn  func(id string, e wsholder.Event)
}

func newShardRecorderSink() *shardRecorderSink {
	return &shardRecorderSink{
		outputs: map[string]string{},
		exits:   map[string]wsholder.Event{},
	}
}

func (s *shardRecorderSink) HolderEvent(id string, e wsholder.Event) {
	s.mu.Lock()
	gate := s.gateFn
	s.mu.Unlock()
	if gate != nil {
		gate(id, e)
	}
	s.mu.Lock()
	s.events = append(s.events, shardSinkEvent{id: id, event: e})
	if e.Event == "output" {
		s.outputs[id] += string(e.Data)
	}
	if e.Event == "exit" {
		s.exits[id] = e
	}
	s.mu.Unlock()
}

func (s *shardRecorderSink) setGate(fn func(id string, e wsholder.Event)) {
	s.mu.Lock()
	s.gateFn = fn
	s.mu.Unlock()
}

func (s *shardRecorderSink) output(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outputs[id]
}

func (s *shardRecorderSink) hasExit(id string) (wsholder.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev, ok := s.exits[id]
	return ev, ok
}

type shardChildSnapshot struct {
	entry         *entry
	client        *core.Client
	reattached    bool
	output, state string
}

// A fast exit may retire the entry even before Spawn's caller looks it up.
// Sample the hub and the recorder separately and report failures outside both locks.
func (s *shardRecorderSink) liveChild(t *testing.T, h *Hub, id, condition string) shardChildSnapshot {
	t.Helper()
	h.mu.Lock()
	e := h.entries[id]
	snap := shardChildSnapshot{entry: e, state: "entry retired"}
	dead := e == nil
	if e != nil {
		g, c := e.generation, e.clientLocked()
		snap.client = c
		snap.reattached = c != nil && e.attachedClient == c && g.setupUsers == 0 && h.roleConnectedLocked(g, harnessRole)
		dead = e.exitSeen || e.status.State == "exited" || e.status.Exit != nil
		snap.state = fmt.Sprintf("entry=%p generation=%s state=%s pid=%d exitSeen=%v exit=%+v client=%p attached=%p needsReattach=%v setup=%d",
			e, g.record.ID, e.status.State, e.status.PID, e.exitSeen, e.status.Exit, c, e.attachedClient, e.needsReattach, g.setupUsers)
	}
	h.mu.Unlock()
	s.mu.Lock()
	snap.output = s.outputs[id]
	exit, exited := s.exits[id]
	s.mu.Unlock()
	if dead || exited || strings.Contains(snap.output, "pipe-error:") {
		event, _ := json.Marshal(exit)
		t.Fatalf("%s: child=%s %s exitEvent=%s output=%q", condition, id, snap.state, event, snap.output)
	}
	return snap
}

func (s *shardRecorderSink) waitOutput(t *testing.T, h *Hub, id, want string) {
	t.Helper()
	condition := fmt.Sprintf("child %s output containing %q", id, want)
	wstestutil.Wait(t, condition, func() (bool, string) {
		snap := s.liveChild(t, h, id, condition)
		return strings.Contains(snap.output, want), fmt.Sprintf("%s output=%q", snap.state, snap.output)
	})
}

func (s *shardRecorderSink) outputEvents(id string) []wsholder.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []wsholder.Event
	for _, item := range s.events {
		if item.id == id && item.event.Event == "output" {
			out = append(out, item.event)
		}
	}
	return out
}

type shardFakeProcess struct {
	*process
	hostPID  int
	exitCode int
}

func newShardFakeProcess(hostPID, exitCode int) *shardFakeProcess {
	return &shardFakeProcess{process: newProcess(), hostPID: hostPID, exitCode: exitCode}
}

func (p *shardFakeProcess) PID() int { return p.hostPID }
func (p *shardFakeProcess) Wait() core.ExitStatus {
	<-p.done
	return core.ExitStatus{Code: p.exitCode}
}

type shardFakeStarter struct {
	mu      sync.Mutex
	hostPID int
	drain   func()
	procs   []*shardFakeProcess
	ch      chan *shardFakeProcess
}

func newShardFakeStarter(hostPID int) *shardFakeStarter {
	return &shardFakeStarter{hostPID: hostPID, ch: make(chan *shardFakeProcess, 32)}
}

func (s *shardFakeStarter) SetDrain(fn func()) {
	s.mu.Lock()
	s.drain = fn
	s.mu.Unlock()
}

func (s *shardFakeStarter) Start(_ context.Context, _ core.SpawnSpec) (core.Process, error) {
	p := newShardFakeProcess(s.hostPID, 0)
	s.mu.Lock()
	s.procs = append(s.procs, p)
	s.mu.Unlock()
	s.ch <- p
	return p, nil
}

func (s *shardFakeStarter) CloseHost() error { return nil }

func (s *shardFakeStarter) triggerDrain() {
	s.mu.Lock()
	fn := s.drain
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *shardFakeStarter) finishAll() {
	s.mu.Lock()
	procs := append([]*shardFakeProcess(nil), s.procs...)
	s.mu.Unlock()
	for _, p := range procs {
		p.unstoppable.Store(false)
		p.finish()
	}
}

type inProcessShard struct {
	svc        *core.Service
	record     core.Record
	recordPath string
	starter    *shardFakeStarter
	ended      chan struct{}
	cancel     context.CancelFunc
	removeOnce sync.Once
}

func (s *inProcessShard) removeRecord() {
	s.removeOnce.Do(func() {
		if s.recordPath != "" {
			_ = os.Remove(s.recordPath)
		}
	})
}

func startInProcessShard(t *testing.T, root, instanceID string, hostPID int, configure ...func(*core.Options)) *inProcessShard {
	t.Helper()
	exe := shardExecutableIdentity(t)
	starter := newShardFakeStarter(hostPID)
	ready, ended := make(chan struct{}), make(chan struct{})
	shardsDir := filepath.Join(root, "holders-go", "shards")
	if err := os.MkdirAll(shardsDir, 0700); err != nil {
		t.Fatal(err)
	}
	endpoint := core.Endpoint{
		ID:              instanceID,
		Kind:            "shard",
		ProtocolVersion: core.ProtocolVersion,
		BinaryHash:      exe.Hash,
		Token:           strings.Repeat("a", 64),
	}
	var recPath string
	opts := core.Options{
		Endpoint: endpoint,
		Starter:  starter,
		Hooks: core.Hooks{
			Ready:   func(context.Context, core.Endpoint) error { close(ready); return nil },
			Cleanup: func(context.Context, core.Endpoint) error { _ = os.Remove(recPath); return nil },
		},
	}
	for _, fn := range configure {
		fn(&opts)
	}
	svc, err := core.NewService(opts)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = svc.Serve(ctx, ln) }()
	wstestutil.WaitSignal(t, "in-process shard ready", ready)
	_, portStr, _ := net.SplitHostPort(svc.Endpoint().Address)
	port, _ := strconv.Atoi(portStr)
	unsafe := false
	record := core.Record{
		Schema:          1,
		ID:              endpoint.ID,
		PID:             hostPID + 10000,
		Port:            port,
		Token:           endpoint.Token,
		Kind:            "shard",
		ProtocolVersion: core.ProtocolVersion,
		BinaryHash:      exe.Hash,
		StartedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		StartTicks:      1,
		RestartSafe:     &unsafe,
	}
	recPath = filepath.Join(shardsDir, record.Generation()+".json")
	raw, _ := json.Marshal(record)
	if err := os.WriteFile(recPath, raw, 0600); err != nil {
		cancel()
		wstestutil.WaitSignal(t, "in-process shard cleanup", ended)
		t.Fatal(err)
	}
	s := &inProcessShard{
		svc:        svc,
		record:     record,
		recordPath: recPath,
		starter:    starter,
		ended:      ended,
		cancel:     cancel,
	}
	t.Cleanup(func() {
		starter.finishAll()
		cancel()
		wstestutil.WaitSignal(t, "in-process shard joined", ended)
	})
	return s
}

// seedInProcessShard registers an already-running in-process shard directly into
// h's shard pool so LaunchShard can exercise reuse, LRU eviction, or WrapConn
// gates without spawning 100+ OS processes.
func seedInProcessShard(t *testing.T, h *Hub, root string, key wsholder.ShardKey, instanceID string, hostPID int, configure ...func(*core.Options)) *inProcessShard {
	t.Helper()
	s := startInProcessShard(t, root, instanceID, hostPID, configure...)
	mgr, err := h.opts.Core.ShardManager(instanceID)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.initShardMapsLocked()
	inst := &shardInstance{
		key:        key,
		instanceID: instanceID,
		manager:    mgr,
	}
	b := h.shards[key]
	if b == nil {
		b = &shardBucket{key: key}
		h.shards[key] = b
		h.touchShardBucketLocked(b)
		h.evictShardBucketTailLocked()
	}
	h.indexShardInstanceLocked(b, inst)
	h.mu.Unlock()
	return s
}

func waitShardEntryRetired(t *testing.T, h *Hub, id string) {
	t.Helper()
	wstestutil.Wait(t, "shard entry retired "+id, func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		e := h.entries[id]
		if e == nil {
			return true, "retired"
		}
		return false, fmt.Sprintf("state=%s acked=%v exitSeen=%v persistErr=%v", e.status.State, e.status.Acked, e.exitSeen, e.persistErr)
	})
}

func waitShardGenerationRetired(t *testing.T, h *Hub, genID string) {
	t.Helper()
	wstestutil.Wait(t, "shard generation retired "+genID, func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.generations[genID] == nil {
			return true, "retired"
		}
		return false, "still retained"
	})
}

func sendJSONRPC(t *testing.T, h *Hub, id string, req any) {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if err := h.Input(id, b, false); err != nil {
		t.Fatal(err)
	}
}

// Count requests on all connections to one shard, including discovery probes.
type drainGateWrap struct {
	requests, lists, drains, acks, shutdowns atomic.Int32
	failOnce                                 atomic.Bool
}

type drainInterceptConn struct {
	net.Conn
	gate *drainGateWrap
	raw  []byte
	out  []byte
}

func (g *drainGateWrap) configure(o *core.Options) {
	o.Hooks.WrapConn = func(c net.Conn) net.Conn {
		return &drainInterceptConn{Conn: c, gate: g}
	}
}

func (c *drainInterceptConn) Read(b []byte) (int, error) {
	for len(c.out) == 0 {
		if idx := bytes.IndexByte(c.raw, '\n'); idx >= 0 {
			line := append([]byte(nil), c.raw[:idx+1]...)
			c.raw = c.raw[idx+1:]
			var req struct {
				Op string `json:"op"`
			}
			if json.Unmarshal(bytes.TrimSpace(line), &req) == nil {
				c.gate.requests.Add(1)
				switch req.Op {
				case "list":
					c.gate.lists.Add(1)
				case "ack":
					c.gate.acks.Add(1)
				case "shutdown":
					c.gate.shutdowns.Add(1)
				case "drain":
					c.gate.drains.Add(1)
					if c.gate.failOnce.Swap(false) {
						line = bytes.Replace(line, []byte(`"drain"`), []byte(`"xxxxx"`), 1)
					}
				}
			}
			c.out = append(c.out, line...)
			break
		}
		tmp := make([]byte, max(len(b), 1024))
		n, err := c.Conn.Read(tmp)
		if n > 0 {
			c.raw = append(c.raw, tmp[:n]...)
			continue
		}
		if len(c.raw) > 0 {
			c.out = append(c.out, c.raw...)
			c.raw = nil
			break
		}
		return 0, err
	}
	n := copy(b, c.out)
	c.out = c.out[n:]
	return n, nil
}
