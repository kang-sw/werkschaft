package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func runScanCall(fn func()) <-chan struct{} {
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	return done
}

func TestShardScanFirstCaller(t *testing.T) {
	for _, first := range []string{"Run", "ScanForStartup", "Scan", "ScanForExec"} {
		t.Run(first, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			h := newObservedShardHub(t, root, nil)
			s := startInProcessShard(t, root, strings.Repeat("c", 32), 8100)
			id := detachedShardWorker(t, root, s)
			stale := staleLegacyScript(t, filepath.Join(root, "holders"))
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			var attempts atomic.Int32
			h.attachGeneration = func(ctx context.Context, r core.Record) (*core.Client, error) {
				if r.Kind == "shard" && attempts.Add(1) == 1 {
					close(entered)
					<-release
					return nil, errors.New("transient foreign attach failure")
				}
				return core.Attach(ctx, r)
			}
			call := map[string]func(){"Run": h.Run, "ScanForStartup": h.ScanForStartup, "Scan": h.Scan, "ScanForExec": h.ScanForExec}
			done := runScanCall(call[first])
			var followers <-chan struct{}
			t.Cleanup(func() {
				unblock()
				h.Close()
				wstestutil.WaitSignal(t, first+" joined", done)
				if followers != nil {
					wstestutil.WaitSignal(t, "startup callers joined", followers)
				}
			})
			wstestutil.WaitSignal(t, "shard attach entered", entered)
			switch first {
			case "Run":
				wstestutil.Wait(t, "legacy pruning while shard attach stalled", func() (bool, string) {
					_, err := os.Stat(stale)
					return os.IsNotExist(err), fmt.Sprint(err)
				})
			case "Scan": // A full scan must wait, without holding either legacy lock.
			default:
				wstestutil.WaitSignal(t, first+" returned before shard attach", done)
			}
			var pass, joined <-chan struct{}
			followers = runScanCall(func() {
				pass = h.ScanForRunnerStartup()
				h.ScanForStartup()
				h.ScanForExec()
				joined = h.ScanShardsForStartup()
			})
			wstestutil.WaitSignal(t, "runner, terminal and exec startup during shard attach", followers)
			if pass == nil || pass != joined {
				t.Fatal("startup callers did not join the same shard pass")
			}
			select {
			case <-pass:
				t.Fatal("shard pass finished before attachment")
			default:
			}
			if first == "Scan" {
				select {
				case <-done:
					t.Fatal("explicit scan returned before shard pass")
				default:
				}
			}
			checkPartial := func() {
				t.Helper()
				if !h.Snapshot().Incomplete || !h.ListForStartup(true).Incomplete || h.ListForStartup(false).Incomplete {
					t.Fatal("shard uncertainty must affect only shard and aggregate inventories")
				}
				for _, op := range []func(string) error{h.Stop, func(id string) error { return h.Input(id, nil, false) }} {
					if err := op(id); !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) {
						t.Fatalf("missing shard child: %v", err)
					}
					if err := op("gc-absent-1"); err != wsholder.ErrUnknownHolder {
						t.Fatalf("absent Core child: %v", err)
					}
				}
				h.mu.Lock()
				fenced := h.drainOnly[s.record.ID]
				h.mu.Unlock()
				if !fenced {
					t.Fatal("foreign shard lost its drain-only fence")
				}
			}
			checkPartial()
			unblock()
			wstestutil.WaitSignal(t, "failed shard pass signaled", pass)
			if first == "Scan" {
				wstestutil.WaitSignal(t, "explicit scan returned", done)
			}
			checkPartial()
			retry := h.ScanShardsForStartup()
			if retry == pass {
				t.Fatal("reused failed pass")
			}
			wstestutil.WaitSignal(t, "foreign child recovered", retry)
			list := h.ListForStartup(true)
			if list.Incomplete || len(list.Holders) != 1 || list.Holders[0].ID != id || !list.Holders[0].Attached || s.svc.State() != "draining" {
				t.Fatalf("recovered shards=%+v service=%s", list, s.svc.State())
			}
			if len(h.ListForStartup(false).Holders) != 0 || h.Snapshot().Incomplete || h.ScanForRunnerStartup() != retry || attempts.Load() != 2 {
				t.Fatal("successful shard pass was not isolated and reusable")
			}
		})
	}
}

func TestShardScanCloseJoinsAttach(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	h := newObservedShardHub(t, root, nil)
	startInProcessShard(t, root, strings.Repeat("c", 32), 8100)
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	h.attachGeneration = func(ctx context.Context, _ core.Record) (*core.Client, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return nil, ctx.Err()
	}
	pass := h.ScanForRunnerStartup()
	wstestutil.WaitSignal(t, "attach awaiting shutdown", entered)
	closed := runScanCall(h.Close)
	wstestutil.WaitSignal(t, "attach context canceled", canceled)
	select {
	case <-closed:
		t.Fatal("Close returned with active attach")
	default:
	}
	unblock()
	wstestutil.WaitSignal(t, "Hub.Close joined stalled shard discovery", closed)
	select {
	case <-pass:
	default:
		t.Fatal("Close returned without signaling shard waiters")
	}
	if h.ScanShardsForStartup() != nil {
		t.Fatal("closed hub accepted shard retry")
	}
}

// drainInterceptConn emits one request per read. Stall after it has
// corrupted the first Drain, before the holder gets to answer it.
type stalledDrainConn struct {
	*drainInterceptConn
	stall func()
}

func (c *stalledDrainConn) Read(b []byte) (int, error) {
	n, err := c.drainInterceptConn.Read(b)
	if c.gate.drains.Load() != 0 {
		c.stall()
	}
	return n, err
}

func TestShardScanCoreRetirement(t *testing.T) {
	for _, phase := range []string{"drain", "reconnect"} {
		t.Run(phase, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			h := newObservedShardHub(t, root, nil)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			stall := sync.OnceFunc(func() { close(entered); <-release })
			var gate drainGateWrap
			gate.failOnce.Store(phase == "drain")
			s := startInProcessShard(t, root, strings.Repeat("f", 32), 8600, func(o *core.Options) {
				if phase == "drain" {
					o.Hooks.WrapConn = func(c net.Conn) net.Conn {
						return &stalledDrainConn{&drainInterceptConn{Conn: c, gate: &gate}, stall}
					}
				}
			})
			defer unblock()
			id := detachedShardWorker(t, root, s)
			if phase == "reconnect" {
				// Force a failed targeted dial into the fallback discovery pass.
				h.dialRole = func(context.Context, core.Endpoint) (*core.Client, error) {
					return nil, errors.New("fixture redial failed")
				}
				var attaches atomic.Int32
				h.attachGeneration = func(ctx context.Context, r core.Record) (*core.Client, error) {
					if attaches.Add(1) == 2 {
						stall()
					}
					return core.Attach(ctx, r)
				}
				h.Scan()
				// The fixture PID is synthetic. Change the on-disk identity so
				// ShardRetired cannot prove death from that PID before redial.
				rec := s.record
				rec.StartTicks++
				raw, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(s.recordPath, raw, 0600); err != nil {
					t.Fatal(err)
				}
				h.mu.Lock()
				e := h.entries[id]
				h.mu.Unlock()
				if e == nil {
					t.Fatal("foreign child not discovered")
				}
				h.mu.Lock()
				c := e.clientLocked()
				h.mu.Unlock()
				c.Close()
			}
			pass := h.ScanShardsForStartup()
			wstestutil.WaitSignal(t, phase+" stalled", entered)
			wstestutil.WaitSignal(t, "exec rescan during "+phase, runScanCall(h.ScanForExec))
			if !h.ListForStartup(true).Incomplete || h.ListForStartup(false).Incomplete {
				t.Fatal("wrong startup inventory during " + phase)
			}
			// Adopt an empty, old-hash Core on a separate connection. Only
			// the background Core retirement worker can shut it down here.
			_, svc, _, g, _, _ := fixture(t, nil)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			c, err := core.Dial(ctx, svc.Endpoint())
			if err != nil {
				t.Fatal(err)
			}
			old := h.adopt(g.record, c)
			h.requestRetirement()
			waitRetired(t, h, svc, old)
			if phase == "reconnect" {
				pass = h.ScanShardsForStartup()
			}
			unblock()
			wstestutil.WaitSignal(t, "stalled shard pass joined", pass)
			if phase == "drain" {
				if !h.ListForStartup(true).Incomplete {
					t.Fatal("failed Drain yielded complete pass")
				}
				wstestutil.WaitSignal(t, "retry failed Drain", h.ScanShardsForStartup())
			}
			h.mu.Lock()
			fenced := h.drainOnly[s.record.ID]
			h.mu.Unlock()
			list := h.ListForStartup(true)
			if !fenced || s.svc.State() != "draining" || list.Incomplete || len(list.Holders) != 1 || list.Holders[0].ID != id || !list.Holders[0].Attached {
				t.Fatalf("foreign shard after %s: fenced=%t state=%s inventory=%+v", phase, fenced, s.svc.State(), list)
			}
		})
	}
}
