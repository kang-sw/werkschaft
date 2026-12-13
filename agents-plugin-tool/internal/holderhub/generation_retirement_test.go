package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func retirementFixture(t *testing.T, kind string, exit func(wsholder.Descriptor, wsholder.Exit) error, configure ...func(*core.Options)) (*Hub, *core.Service, *generation, func() *process) {
	t.Helper()
	if kind == "core" {
		h, svc, _, g, ps, _ := fixture(t, exit, configure...)
		return h, svc, g, func() *process { return <-ps }
	}
	h, _, _, _, _, _ := fixture(t, exit)
	ps := make(chan *process, 256)
	svc, g, _ := installPTYWithOptions(t, h, t.TempDir(), "4", core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
		p := newProcess()
		t.Cleanup(p.finish)
		ps <- p
		return &ptyProcess{process: p}, nil
	}), nil, configure...)
	return h, svc, g, func() *process { return <-ps }
}

func expectedHash(t *testing.T, h *Hub, kind, hash string) {
	t.Helper()
	manager, err := core.NewManager(replacementManagerOptions(t, kind, hash))
	if err != nil {
		t.Fatal(err)
	}
	h.scanMu.Lock()
	if kind == "core" {
		old := h.opts.Core
		h.opts.Core = manager
		t.Cleanup(func() { _ = old.Close() })
	} else {
		old := h.opts.PTY
		h.opts.PTY = manager
		t.Cleanup(func() { _ = old.Close() })
	}
	h.scanMu.Unlock()
}

func remoteChild(t *testing.T, g *generation) string {
	t.Helper()
	raw, err := g.clients[harnessRole].Reserve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func remoteSpawn(t *testing.T, g *generation, raw string) error {
	t.Helper()
	kind, mode := "worker", "pipe"
	if g.record.Kind == "pty" {
		kind, mode = "terminal", "pty"
	}
	_, err := g.clients[harnessRole].Spawn(context.Background(), core.SpawnSpec{ChildID: raw, Kind: kind, Mode: mode, Argv: []string{"fixture"}, Cwd: os.TempDir(), Env: []string{}})
	return err
}
func waitRemoteExit(t *testing.T, g *generation, raw string) {
	t.Helper()
	wstestutil.Wait(t, "remote exited", func() (bool, string) {
		st, err := g.clients[harnessRole].Status(context.Background(), raw)
		return err == nil && st.State == "exited", fmt.Sprintf("%s %v", st.State, err)
	})
}
func waitRetired(t *testing.T, h *Hub, svc *core.Service, g *generation) {
	t.Helper()
	wstestutil.Wait(t, "old generation retired", func() (bool, string) {
		h.mu.Lock()
		retained := h.generations[g.record.ID] != nil
		h.mu.Unlock()
		return !retained && svc.State() == "closed", fmt.Sprintf("retained=%v state=%s", retained, svc.State())
	})
}

func TestOtherHashRetirementInventory(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		for _, state := range []string{"empty", "all-acked", "reserved", "running", "exited-unacked", "pending", "second-page"} {
			t.Run(kind+"/"+state, func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				var p *process
				configure := func(o *core.Options) {
					if state == "pending" {
						p = newProcess()
						t.Cleanup(p.finish)
						o.Starter = core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
							close(entered)
							<-release
							if kind == "pty" {
								return &ptyProcess{process: p}, nil
							}
							return p, nil
						})
					}
				}
				h, svc, g, next := retirementFixture(t, kind, func(wsholder.Descriptor, wsholder.Exit) error { return errors.New("not durable") }, configure)
				expectedHash(t, h, kind, strings.Repeat("b", 64))
				var pageIDs []string
				if state == "second-page" {
					for i := 0; i < 129; i++ {
						pageIDs = append(pageIDs, remoteChild(t, g))
					}
					sort.Strings(pageIDs)
				}
				var spawnDone chan error
				if state != "empty" {
					raw := ""
					if state == "second-page" {
						raw = pageIDs[128]
					} else {
						raw = remoteChild(t, g)
					}
					if state != "reserved" {
						if state == "pending" {
							spawnDone = make(chan error, 1)
							completed := make(chan struct{})
							t.Cleanup(func() {
								close(release)
								wstestutil.WaitSignal(t, "pending spawn joined", completed)
								if err := <-spawnDone; err != nil {
									t.Error(err)
								}
							})
							go func() { defer close(completed); spawnDone <- remoteSpawn(t, g, raw) }()
							wstestutil.WaitSignal(t, "starter pending", entered)
						} else {
							if err := remoteSpawn(t, g, raw); err != nil {
								t.Fatal(err)
							}
							p = next()
							if state == "all-acked" || state == "exited-unacked" {
								p.finish()
								waitRemoteExit(t, g, raw)
								if state == "all-acked" {
									if err := g.clients[harnessRole].Ack(context.Background(), raw); err != nil {
										t.Fatal(err)
									}
								}
							}
						}
					}
				}
				// Complete the proof synchronously for negative assertions; no scheduler
				// observation window can substitute for reaching the final inventory.
				h.retireOtherHashes()
				eligible := state == "empty" || state == "all-acked" || state == "reserved"
				if eligible {
					waitRetired(t, h, svc, g)
				} else if svc.State() != "accepting" {
					t.Fatalf("blocked generation state=%s", svc.State())
				}
			})
		}
	}
}

func TestOtherHashRetirementAfterAck(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			var durable atomic.Bool
			h, svc, g, next := retirementFixture(t, kind, func(wsholder.Descriptor, wsholder.Exit) error {
				if !durable.Load() {
					return errors.New("persistence unavailable")
				}
				return nil
			})
			var id string
			if kind == "core" {
				id = reserve(t, h, g, "worker")
				spawn(t, h, id)
			} else {
				id = launchPTY(t, h, "terminal")
				spawnPTY(t, h, id)
			}
			e := entryOf(h, id)
			expectedHash(t, h, kind, strings.Repeat("b", 64))
			next().finish()
			wstestutil.WaitSignal(t, "exit delivered", e.exitDelivered)
			if kind == "core" {
				wstestutil.Wait(t, "failed persistence recorded", func() (bool, string) {
					h.mu.Lock()
					defer h.mu.Unlock()
					return e.persistErr != nil, fmt.Sprint(e.persistErr)
				})
			}
			h.retireOtherHashes()
			if svc.State() != "accepting" {
				t.Fatal("unacked generation retired")
			}
			durable.Store(true)
			if kind == "core" {
				if err := h.persistExit(e); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := h.Stop(id); err != nil {
					t.Fatal(err)
				}
			}
			waitRetired(t, h, svc, g)
			h.Scan()
			if h.List().Incomplete {
				t.Fatal("automatic retirement left reconnect ghost")
			}
		})
	}
}

func TestOtherHashRetirementPreservesUncertaintyAndCurrent(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			h, svc, g, _ := retirementFixture(t, kind, nil)
			h.retireOtherHashes()
			if svc.State() != "accepting" {
				t.Fatal("current hash retired")
			}
			expectedHash(t, h, kind, strings.Repeat("b", 64))
			h.scanRecords(context.Background(), []core.Discovered{{Record: g.record, Err: errors.New("authentication refused")}}, kind, nil)
			h.retireOtherHashes()
			if svc.State() != "accepting" {
				t.Fatal("unauthenticated generation retired")
			}
			// Change the fixture's proof inputs atomically with respect to the queued
			// scan worker; clearing the auth error alone would authorize retirement.
			h.scanMu.Lock()
			h.mu.Lock()
			g.err = nil
			h.mu.Unlock()
			// No manager means no known expected hash, hence no retirement authority.
			if kind == "core" {
				h.opts.Core = nil
			} else {
				h.opts.PTY = nil
			}
			h.scanMu.Unlock()
			h.retireOtherHashes()
			if svc.State() != "accepting" {
				t.Fatal("unknown expected hash retired")
			}
		})
	}
}

func TestOtherHashRepeatedReloadCensus(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			h, _, _, _, _, _ := fixture(t, nil)
			cache := t.TempDir()
			var services []*core.Service
			var generations []*generation
			for _, digit := range []string{"4", "5", "6", "7"} {
				svc, g, _ := installGenerationWithOptions(t, h, cache, digit, kind, nil, nil)
				services = append(services, svc)
				generations = append(generations, g)
			}
			dir := filepath.Join(cache, "holders-go")
			if kind == "pty" {
				dir = filepath.Join(dir, "pty")
			}
			future := filepath.Join(dir, "future.json")
			data := []byte(fmt.Sprintf(`{"schema":999,"kind":%q}`, kind))
			if err := os.WriteFile(future, data, 0600); err != nil {
				t.Fatal(err)
			}
			h.Scan()
			for i := 0; i < 3; i++ {
				waitRetired(t, h, services[i], generations[i])
			}
			if services[3].State() != "accepting" {
				t.Fatal("current generation retired")
			}
			got, err := os.ReadFile(future)
			if err != nil || string(got) != string(data) {
				t.Fatalf("unknown record changed: %v", err)
			}
		})
	}
}

// Scans enqueue retirement independently of admission; launches select current.
func TestOtherHashAdmissionRetirementBarrier(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			h, oldSvc, old, _ := retirementFixture(t, kind, nil)
			currentSvc, current, _ := installGenerationWithOptions(t, h, t.TempDir(), "8", kind, nil, nil)
			h.Scan()
			launched := make(chan string, 1)
			launchErr := make(chan error, 1)
			launchDone := make(chan struct{})
			go func() {
				defer close(launchDone)
				var id string
				var err error
				if kind == "core" {
					id, err = h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
				} else {
					id, err = h.Launch([]byte(`{"kind":"terminal"}`))
				}
				launched <- id
				launchErr <- err
			}()
			wstestutil.WaitSignal(t, "admission and retirement barrier released", launchDone)
			id := <-launched
			if err := <-launchErr; err != nil {
				t.Fatal(err)
			}
			if e := entryOf(h, id); e == nil || e.generation != current {
				t.Fatal("new admission reached other hash")
			}
			// old's record is in a different fixture cache, but its authenticated
			// connection remains part of the hub and is eligible after scan census.
			waitRetired(t, h, oldSvc, old)
			if currentSvc.State() != "accepting" {
				t.Fatal("current reservation retired")
			}
		})
	}
}

// inventoryFailureConn injects a protocol List error while preserving the
// authenticated socket; retirement must keep it available for a later proof.
type inventoryFailureConn struct {
	net.Conn
	fail *atomic.Bool
}

func (c *inventoryFailureConn) Write(b []byte) (int, error) {
	var reply struct {
		RequestID uint64                     `json:"request_id"`
		Result    map[string]json.RawMessage `json:"result"`
	}
	if json.Unmarshal(b, &reply) == nil && reply.Result["children"] != nil && c.fail.Load() {
		replacement, _ := json.Marshal(map[string]any{"request_id": reply.RequestID, "ok": false, "error": map[string]string{"code": "internal", "message": "fixture inventory unavailable"}})
		replacement = append(replacement, 10)
		if _, err := c.Conn.Write(replacement); err != nil {
			return 0, err
		}
		return len(b), nil
	}
	return c.Conn.Write(b)
}
func TestOtherHashInventoryErrorKeepsAuthenticatedClient(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			var fail atomic.Bool
			h, svc, g, _ := retirementFixture(t, kind, nil, func(o *core.Options) {
				o.Hooks.WrapConn = func(c net.Conn) net.Conn { return &inventoryFailureConn{Conn: c, fail: &fail} }
			})
			expectedHash(t, h, kind, strings.Repeat("b", 64))
			client := g.clients[harnessRole]
			fail.Store(true)
			h.retireOtherHashes()
			h.mu.Lock()
			retained := h.generations[g.record.ID] == g && g.clients[harnessRole] == client
			h.mu.Unlock()
			if !retained || client.Err() != nil || svc.State() != "accepting" {
				t.Fatal("List uncertainty discarded generation/client")
			}
			fail.Store(false)
			h.requestRetirement()
			waitRetired(t, h, svc, g)
		})
	}
}

func TestOtherHashDelayedSocketCloseHasNoGhost(t *testing.T) {
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			var mu sync.Mutex
			var wrapped []*delayedCloseConn
			release := func() {
				mu.Lock()
				defer mu.Unlock()
				for _, c := range wrapped {
					c.release()
				}
			}
			h, svc, g, _ := retirementFixture(t, kind, nil, func(o *core.Options) {
				o.Hooks.WrapConn = func(c net.Conn) net.Conn {
					dc := &delayedCloseConn{Conn: c, closeEntered: make(chan struct{}), releaseClose: make(chan struct{})}
					mu.Lock()
					wrapped = append(wrapped, dc)
					mu.Unlock()
					return dc
				}
			})
			t.Cleanup(release)
			expectedHash(t, h, kind, strings.Repeat("b", 64))
			client := g.clients[harnessRole]
			h.requestRetirement()
			waitRetired(t, h, svc, g)
			if client.Err() == nil {
				t.Fatal("retirement left client open")
			}
			h.Scan()
			h.mu.Lock()
			retained := h.generations[g.record.ID] != nil
			h.mu.Unlock()
			if retained || h.List().Incomplete {
				t.Fatal("retired generation reconnected")
			}
			release()
		})
	}
}

// Each replacement gets a private discovery directory, even when TestMain is bypassed.
func replacementManagerOptions(t *testing.T, kind, hash string) core.EnsureOptions {
	t.Helper()
	return core.EnsureOptions{Kind: kind, CacheDir: t.TempDir(), Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: hash}}
}

func TestReplacementManagerCacheIsolation(t *testing.T) {
	a := replacementManagerOptions(t, "core", strings.Repeat("a", 64))
	b := replacementManagerOptions(t, "pty", strings.Repeat("b", 64))
	if a.CacheDir == "" || b.CacheDir == "" || a.CacheDir == b.CacheDir || !filepath.IsAbs(a.CacheDir) || !filepath.IsAbs(b.CacheDir) {
		t.Fatalf("replacement caches are not isolated: %q, %q", a.CacheDir, b.CacheDir)
	}
}
