package holderhub

import (
	"bufio"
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The fake clock runs due callbacks outside its lock, after the test explicitly
// advances time. It never invokes an AfterFunc callback during registration.
type coreShardClock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*coreShardTimer]bool
}
type coreShardTimer struct {
	clock *coreShardClock
	due   time.Time
	fn    func()
}

func newCoreShardClock() *coreShardClock {
	return &coreShardClock{now: time.Unix(1000, 0), timers: make(map[*coreShardTimer]bool)}
}
func (c *coreShardClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *coreShardClock) AfterFunc(d time.Duration, fn func()) core.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &coreShardTimer{c, c.now.Add(d), fn}
	c.timers[timer] = true
	return timer
}
func (timer *coreShardTimer) Stop() bool {
	timer.clock.mu.Lock()
	defer timer.clock.mu.Unlock()
	active := timer.clock.timers[timer]
	delete(timer.clock.timers, timer)
	return active
}
func (c *coreShardClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *coreShardTimer
		for timer := range c.timers {
			if !timer.due.After(c.now) && (next == nil || timer.due.Before(next.due)) {
				next = timer
			}
		}
		if next != nil {
			delete(c.timers, next)
		}
		c.mu.Unlock()
		if next == nil {
			return
		}
		next.fn()
	}
}

type coreShardWire struct {
	mu       sync.Mutex
	launches []core.ShardLaunchOptions
	drains   []core.ShardDrainOptions
	fault    string
	requests map[string]int
	reply    func(string, []byte) ([]byte, error)
}

func (w *coreShardWire) snapshot() ([]core.ShardLaunchOptions, []core.ShardDrainOptions) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]core.ShardLaunchOptions(nil), w.launches...), append([]core.ShardDrainOptions(nil), w.drains...)
}
func (w *coreShardWire) wrap(c net.Conn) net.Conn {
	return &coreShardConn{Conn: c, reader: bufio.NewReader(c), wire: w, launchIDs: make(map[uint64]bool), operations: make(map[uint64]string)}
}

type coreShardConn struct {
	net.Conn
	reader     *bufio.Reader
	pending    []byte
	wire       *coreShardWire
	mu         sync.Mutex
	launchIDs  map[uint64]bool
	operations map[uint64]string
}

func (c *coreShardConn) Read(b []byte) (int, error) {
	if len(c.pending) == 0 {
		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			return 0, err
		}
		// Keep request correlation separate from the flat operation options.
		var envelope struct {
			Op string `json:"op"`
			ID uint64 `json:"request_id"`
		}
		if json.Unmarshal(line, &envelope) == nil {
			c.mu.Lock()
			c.operations[envelope.ID] = envelope.Op
			c.mu.Unlock()
			c.wire.mu.Lock()
			if c.wire.requests == nil {
				c.wire.requests = make(map[string]int)
			}
			c.wire.requests[envelope.Op]++
			switch envelope.Op {
			case "shard_launch":
				var o core.ShardLaunchOptions
				_ = json.Unmarshal(line, &o)
				c.wire.launches = append(c.wire.launches, o)
				c.mu.Lock()
				c.launchIDs[envelope.ID] = true
				c.mu.Unlock()
			case "shard_drain":
				var o core.ShardDrainOptions
				_ = json.Unmarshal(line, &o)
				c.wire.drains = append(c.wire.drains, o)
			}
			c.wire.mu.Unlock()
		}
		c.pending = line
	}
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}
func (c *coreShardConn) Write(b []byte) (int, error) {
	var rep struct {
		ID uint64 `json:"request_id"`
	}
	if json.Unmarshal(b, &rep) == nil {
		c.mu.Lock()
		op := c.operations[rep.ID]
		delete(c.operations, rep.ID)
		launch := c.launchIDs[rep.ID]
		delete(c.launchIDs, rep.ID)
		c.mu.Unlock()
		c.wire.mu.Lock()
		hook := c.wire.reply
		c.wire.mu.Unlock()
		if hook != nil && op != "" {
			out, err := hook(op, b)
			if err != nil {
				_ = c.Conn.Close()
				return 0, err
			}
			if _, err := c.Conn.Write(out); err != nil {
				return 0, err
			}
			return len(b), nil
		}
		if launch {
			c.wire.mu.Lock()
			fault := c.wire.fault
			c.wire.mu.Unlock()
			switch fault {
			case "missing":
				out := []byte(fmt.Sprintf("{\"request_id\":%d,\"ok\":true,\"result\":{}}\n", rep.ID))
				if _, err := c.Conn.Write(out); err != nil {
					return 0, err
				}
				return len(b), nil
			case "lost":
				_ = c.Conn.Close()
				return 0, io.ErrClosedPipe
			}
		}
	}
	return c.Conn.Write(b)
}

type coreShardFixture struct {
	h             *Hub
	s             *core.Service
	c             *core.Client
	g             *generation
	clock         *coreShardClock
	wire          *coreShardWire
	root          string
	factories     atomic.Int32
	closedHosts   atomic.Int32
	native        atomic.Int32
	launchProcess atomic.Int32
	mu            sync.Mutex
	processes     []*process
	specs         []core.SpawnSpec
}

func newCoreShardFixture(t *testing.T, configure ...func(*core.Options)) *coreShardFixture {
	t.Helper()
	f := &coreShardFixture{clock: newCoreShardClock(), wire: &coreShardWire{}, root: t.TempDir()}
	ep := core.Endpoint{ID: strings.Repeat("1", 32), Kind: "core", ProtocolVersion: 1, BinaryHash: strings.Repeat("2", 64), Token: strings.Repeat("3", 64)}
	var identity [16]byte
	if _, err := rand.Read(identity[:]); err != nil {
		t.Fatal(err)
	}
	ep.ID = hex.EncodeToString(identity[:])
	ready, ended := make(chan struct{}), make(chan struct{})
	o := core.Options{Endpoint: ep, Clock: f.clock, IdleGrace: 48 * time.Hour, UnconsumedGrace: 48 * time.Hour,
		Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			f.native.Add(1)
			return nil, errors.New("unexpected native spawn")
		}),
		ShardNeutralDir: filepath.Join(f.root, "holders-go", "shards"), ShardDiagnostics: io.Discard,
		ShardAdapters: func(string, string, io.Writer) (core.ShardStarter, error) {
			f.factories.Add(1)
			return &coreShardStarter{fixture: f}, nil
		},
		Hooks: core.Hooks{Ready: func(context.Context, core.Endpoint) error { close(ready); return nil }, WrapConn: f.wire.wrap}}
	for _, change := range configure {
		change(&o)
	}
	s, err := core.NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	f.s = s
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = s.Serve(ctx, ln) }()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "Core service joined", ended) })
	wstestutil.WaitSignal(t, "Core service ready", ready)
	call, stop := wstestutil.WaitContext(t)
	defer stop()
	c, err := core.Dial(call, s.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	f.c = c
	t.Cleanup(func() { c.Close() })
	m, err := core.NewManager(core.EnsureOptions{CacheDir: f.root, Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: ep.BinaryHash},
		PrepareLaunch: func(context.Context) (core.ExecutableIdentity, func(), error) {
			f.launchProcess.Add(1)
			return core.ExecutableIdentity{}, nil, errors.New("fixture forbids subprocesses")
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	_, portText, _ := net.SplitHostPort(s.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	unsafe := false
	r := core.Record{Schema: 1, ID: ep.ID, PID: os.Getpid(), Port: port, Token: ep.Token, Kind: "core", ProtocolVersion: 1, BinaryHash: ep.BinaryHash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe}
	if err := os.MkdirAll(filepath.Join(f.root, "holders-go"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r)
	if err := os.WriteFile(filepath.Join(f.root, "holders-go", r.Generation()+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	f.h = New(Options{Core: m, Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(f.root, "legacy")})})
	hc, err := m.Ensure(call)
	if err != nil {
		t.Fatal(err)
	}
	f.g = f.h.adopt(r, hc)
	t.Cleanup(func() { f.h.Close() })
	// Teardown consumes remaining results and expires unused reservations only
	// after assertions. Lifecycle tests observe real tenant cleanup themselves;
	// no synthetic child keeps the physical Core alive.
	t.Cleanup(func() {
		f.h.Close()
		defer func() {
			if n := f.launchProcess.Load(); n != 0 {
				t.Errorf("attempted subprocess launches=%d", n)
			}
		}()
		select {
		case <-ended:
			return
		default:
		}
		f.mu.Lock()
		procs := append([]*process(nil), f.processes...)
		f.mu.Unlock()
		for _, p := range procs {
			p.finish()
		}
		ctx, stop := wstestutil.WaitContext(t)
		defer stop()
		if !f.c.Supports(core.FeatureMultiTenantShards) {
			return
		}
		wstestutil.Wait(t, "fixture processes exited", func() (bool, string) {
			inv, err := f.c.ShardInventory(ctx, core.ShardInventoryOptions{})
			if err != nil {
				select {
				case <-ended:
					return true, "Core retired"
				default:
				}
				return false, err.Error()
			}
			for _, tenant := range inv.Tenants {
				for _, child := range tenant.Children {
					if child.State != "reserved" && child.State != "exited" {
						return false, child.State
					}
					if child.State == "exited" {
						if err := f.c.Ack(ctx, child.ChildID); err != nil {
							return false, err.Error()
						}
					}
				}
			}
			return true, "exited"
		})
		f.clock.advance(20 * time.Second)
		f.clock.advance(core.DefaultIdleGrace)
		wstestutil.Wait(t, "listenerless tenants released", func() (bool, string) {
			inv, err := f.c.ShardInventory(ctx, core.ShardInventoryOptions{})
			select {
			case <-ended:
				return true, "Core retired"
			default:
			}
			return err == nil && len(inv.Tenants) == 0, fmt.Sprintf("tenants=%d err=%v", len(inv.Tenants), err)
		})
	})
	return f
}

type coreShardStarter struct{ fixture *coreShardFixture }

func (s *coreShardStarter) Start(_ context.Context, spec core.SpawnSpec) (core.Process, error) {
	p := newProcess()
	s.fixture.mu.Lock()
	s.fixture.processes = append(s.fixture.processes, p)
	s.fixture.specs = append(s.fixture.specs, spec)
	s.fixture.mu.Unlock()
	return p, nil
}
func (*coreShardStarter) SetDrain(func()) {}
func (s *coreShardStarter) CloseHost() error {
	s.fixture.closedHosts.Add(1)
	return nil
}

func coreShardLaunch(t *testing.T, h *Hub, key wsholder.ShardKey) string {
	t.Helper()
	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, key)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
func coreShardInventory(t *testing.T, c *core.Client) core.ShardInventory {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	v, err := c.ShardInventory(ctx, core.ShardInventoryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func coreShardError(t *testing.T, err error, code string, uncertain bool) {
	t.Helper()
	var e *core.Error
	if !errors.As(err, &e) || e.Code != code || e.Uncertain != uncertain || e.PreAdmission == uncertain {
		t.Fatalf("error=%#v want code=%s uncertain=%v", err, code, uncertain)
	}
}
