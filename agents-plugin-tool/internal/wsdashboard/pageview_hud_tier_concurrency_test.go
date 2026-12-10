package wsdashboard

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A stalled configuration read must not hold the HUD mutex: concurrent renders
// reuse a cold/stale entry, and a different root starts its own single flight.
func TestHUDTierCacheConcurrentBlockedLoad(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprintf("stale=%t", stale), func(t *testing.T) {
			now := time.Unix(100, 0)
			enteredA, enteredB := make(chan struct{}), make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var callsA, callsB, invalid atomic.Int32
			cfg := func(model string) hudTierConfig {
				return hudTierConfig{tiers: map[string]map[string]wsconfig.AgentTier{
					"codex": {"small": {Model: model}},
				}}
			}
			c := &hudTierCache{load: func(opts wsconfig.Options) hudTierConfig {
				if opts.ProjectRoot != opts.RepoRoot {
					invalid.Add(1)
				}
				switch opts.ProjectRoot {
				case "/a":
					if callsA.Add(1) == 1 {
						close(enteredA)
					}
				case "/b":
					if callsB.Add(1) == 1 {
						close(enteredB)
					}
				default:
					invalid.Add(1)
				}
				<-release
				return cfg(opts.ProjectRoot)
			}}
			if stale {
				c.entries = map[string]*hudTierEntry{"/a": {cfg: cfg("old"), next: now}}
			}
			firstDone, readersDone, otherDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			// Always release loaders and join render callers, including on a
			// failed liveness assertion, before the test's fixtures disappear.
			t.Cleanup(func() {
				unblock()
				wstestutil.WaitSignal(t, "first render joined", firstDone)
				wstestutil.WaitSignal(t, "concurrent renders joined", readersDone)
				wstestutil.WaitSignal(t, "other-root render joined", otherDone)
				wstestutil.Wait(t, "HUD loaders published", func() (bool, string) {
					c.mu.Lock()
					defer c.mu.Unlock()
					for root, e := range c.entries {
						if e.loading {
							return false, root + " is loading"
						}
					}
					return true, ""
				})
			})
			// Start all callers before any assertion can end this subtest, so
			// cleanup always has a completion event for each group.
			go func() {
				defer close(firstDone)
				c.get("/a", wsconfig.Options{}, now)
			}()
			go func() {
				defer close(readersDone)
				select {
				case <-enteredA:
				case <-release:
					return
				}
				var wg sync.WaitGroup
				for i := 0; i < 64; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						got := c.get("/a", wsconfig.Options{}, now)
						if stale {
							if got.tiers["codex"]["small"].Model != "old" {
								invalid.Add(1)
							}
						} else if len(got.tiers) != 0 {
							invalid.Add(1)
						}
						c.revision()
						c.configure(nil)
					}()
				}
				wg.Wait()
			}()
			go func() {
				defer close(otherDone)
				select {
				case <-enteredA:
				case <-release:
					return
				}
				c.get("/b", wsconfig.Options{}, now)
			}()
			wstestutil.WaitSignal(t, "first loader entered", enteredA)
			wstestutil.WaitSignal(t, "first render returned while loading", firstDone)
			wstestutil.WaitSignal(t, "concurrent renders returned while loading", readersDone)
			wstestutil.WaitSignal(t, "other root started loading", enteredB)
			wstestutil.WaitSignal(t, "other root render returned while loading", otherDone)
			if callsA.Load() != 1 || callsB.Load() != 1 || invalid.Load() != 0 || c.revision() != 0 {
				t.Fatalf("loading state: calls a=%d b=%d invalid=%d rev=%d", callsA.Load(), callsB.Load(), invalid.Load(), c.revision())
			}
			unblock()
			wstestutil.Wait(t, "both root configurations published", func() (bool, string) {
				return c.revision() == 2, "waiting for two publications"
			})
			for i := 0; i < 100; i++ {
				for _, root := range []string{"/a", "/b"} {
					got := c.get(root, wsconfig.Options{}, now.Add(29*time.Second))
					if got.tiers["codex"]["small"].Model != root {
						t.Fatalf("published config for %s = %+v", root, got)
					}
				}
			}
			if callsA.Load() != 1 || callsB.Load() != 1 {
				t.Fatal("warm HUD reads restarted configuration loads")
			}
		})
	}
}

// A loader blocked in config resolution must be joined before shutdown returns.
func TestHUDTierCacheCloseJoinsAndRejectsLoads(t *testing.T) {
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var calls atomic.Int32
	c := &hudTierCache{load: func(wsconfig.Options) hudTierConfig {
		calls.Add(1)
		close(entered)
		<-release
		return hudTierConfig{tiers: map[string]map[string]wsconfig.AgentTier{"codex": {"small": {Model: "mini"}}}}
	}}
	t.Cleanup(func() { unblock(); c.close() })
	c.get("/a", wsconfig.Options{}, testNow)
	wstestutil.WaitSignal(t, "HUD loader entered", entered)
	go func() { c.close(); close(closed) }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "HUD close joined", closed) })
	wstestutil.Wait(t, "HUD close fenced admission", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closed, "waiting for closed guard"
	})
	c.get("/b", wsconfig.Options{}, testNow)
	select {
	case <-closed:
		t.Fatal("close returned while loader blocked")
	default:
	}
	if calls.Load() != 1 {
		t.Fatal("closed cache admitted another load")
	}
	unblock()
	wstestutil.WaitSignal(t, "HUD close completed", closed)
	if c.revision() != 0 {
		t.Fatal("closed cache published late config")
	}
	c.close()
}
