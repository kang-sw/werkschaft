package wslockview

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func identityProjector(t *testing.T, dir string, profiles map[string]string) *Projector {
	t.Helper()
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := p.OpenIdentityCache(dir); err != nil {
		t.Fatal(err)
	}
	p.SetProfileFingerprints(profiles)
	return p
}

// Pending includes in-flight work. Observations enqueue synchronously, so this
// barrier proves a zero-commit assertion after the writer has drained.
func identityDrain(t *testing.T, p *Projector, action string) IdentityCacheStats {
	t.Helper()
	var s IdentityCacheStats
	wstestutil.Wait(t, action+" cache drain", func() (bool, string) {
		s = p.IdentityCacheStats()
		return s.Pending == 0, fmt.Sprintf("%+v", s)
	})
	if s.Error != "" {
		t.Fatal(s.Error)
	}
	t.Logf("%s: %+v", action, s)
	return s
}

func identityAction(t *testing.T, p *Projector, action string, commits uint64, run func()) {
	t.Helper()
	before := identityDrain(t, p, action+" before")
	run()
	after := identityDrain(t, p, action+" after")
	if after.Commits-before.Commits != commits {
		t.Fatalf("%s commits: before=%+v after=%+v want delta=%d", action, before, after, commits)
	}
}

func identityRemote(t *testing.T, p *Projector, name string) RemoteProfile {
	t.Helper()
	s, err := p.CachedState()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range s.Remote {
		if r.Profile == name {
			return r
		}
	}
	return RemoteProfile{}
}

func identityWake(t *testing.T, p *Projector, fp, raw string) {
	t.Helper()
	if err := p.Wake(WakeMeta{Profile: "builder", ProfileFingerprint: fp, Domain: "job", Lane: "default", Event: "released", Remote: json.RawMessage(raw)}); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityClearRestoreIdentical(t *testing.T) {
	dir := t.TempDir()
	p := identityProjector(t, dir, map[string]string{"builder": "fp"})
	lanes := map[string]wslock.DeclaredLane{"default": {Capacity: 6, BaseCapacity: 2}}
	identityAction(t, p, "first verification", 1, func() {
		if !p.ObserveRemoteIdentity("builder", "fp", "pool", lanes) {
			t.Fatal("not published")
		}
	})
	r := identityRemote(t, p, "builder")
	if r.QueueID != "pool" || !r.QueueVerifiedLive || r.Connected || len(r.Attempts) != 0 || !r.CapacityKnown || r.DeclaredLanes["default"].BaseCapacity != 2 {
		t.Fatal(r)
	}
	identityAction(t, p, "legacy telemetry", 0, func() {
		identityWake(t, p, "fp", `{}`)
		if p.ObserveRemoteIdentity("builder", "fp", "", nil) {
			t.Fatal("legacy telemetry changed identity")
		}
	})
	for _, fp := range []string{"", "old"} {
		identityAction(t, p, "fenced wake "+fp, 0, func() {
			identityWake(t, p, fp, `{"declared_lanes":{"default":{"capacity":1}}}`)
			identityWake(t, p, fp, `{"queue_id":"wrong"}`)
		})
		if got := identityRemote(t, p, "builder"); !reflect.DeepEqual(got, r) {
			t.Fatalf("fenced wake: %+v", got)
		}
	}
	identityAction(t, p, "declaration clear", 1, func() {
		identityWake(t, p, "fp", `{"declared_lanes":{"default":{"capacity":2}}}`)
	})
	if got := identityRemote(t, p, "builder"); got.QueueID != "" || got.QueueVerifiedLive || !got.CapacityKnown {
		t.Fatal(got)
	}
	identityAction(t, p, "same frame restores", 1, func() {
		if !p.ObserveRemoteIdentity("builder", "fp", "pool", lanes) {
			t.Fatal("clear suppressed re-verification")
		}
	})
	revision := p.Revision()
	handle := p.identityCache.db
	identityAction(t, p, "identical frames and RAM reads", 0, func() {
		for i := 0; i < 100; i++ {
			if p.ObserveRemoteIdentity("builder", "fp", "pool", lanes) {
				t.Fatal("identical publish")
			}
			p.CachedState()
			p.Watch()
			p.Counts()
			p.CachedStatus("default", "job")
			if !p.RemoteIdentityLive("builder", "fp") {
				t.Fatal("lost verification")
			}
			if p.identityCache.db != handle {
				t.Fatal("cache handle replaced")
			}
		}
		p.SetProfileFingerprints(map[string]string{"builder": "fp"})
	})
	if p.Revision() != revision {
		t.Fatal("unchanged evidence/read changed revision")
	}
	identityAction(t, p, "changed lanes", 1, func() {
		p.ObserveRemoteIdentity("builder", "fp", "pool", map[string]wslock.DeclaredLane{"burst": {Capacity: 8, BaseCapacity: 3}})
	})
	if got := identityRemote(t, p, "builder"); len(got.DeclaredLanes) != 1 || got.DeclaredLanes["burst"].Capacity != 8 {
		t.Fatal(got)
	}
	identityAction(t, p, "changed queue clears declarations", 1, func() { p.ObserveRemoteIdentity("builder", "fp", "other", nil) })
	if got := identityRemote(t, p, "builder"); got.QueueID != "other" || got.CapacityKnown || len(got.DeclaredLanes) != 0 {
		t.Fatal(got)
	}
	identityAction(t, p, "clear before restart", 1, func() { identityWake(t, p, "fp", `{"declared_lanes":{"default":{"capacity":2}}}`) })
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	restored := identityProjector(t, dir, map[string]string{"builder": "fp"})
	if len(identityRemote(t, restored, "builder").DeclaredLanes) != 0 || identityRemote(t, restored, "builder").QueueID != "" {
		t.Fatal("cleared cache resurrected")
	}
}

func TestIdentityRestartAliasFreshness(t *testing.T) {
	for _, order := range [][]string{{"a", "b"}, {"b", "a"}} {
		t.Run(order[0]+"-first", func(t *testing.T) {
			dir := t.TempDir()
			profiles := map[string]string{"a": "fp-a", "b": "fp-b", "similar-endpoint": "fp-c"}
			p := identityProjector(t, dir, profiles)
			for _, name := range []string{"a", "b"} {
				identityAction(t, p, "verify "+name, 1, func() { p.ObserveRemoteIdentity(name, profiles[name], "shared", nil) })
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			p = identityProjector(t, dir, profiles)
			startup := identityDrain(t, p, "restart")
			if startup.StartupRows != 2 || startup.StartupBytes == 0 || startup.Entries != 2 || startup.Bytes == 0 {
				t.Fatal(startup)
			}
			for _, name := range order {
				if got := identityRemote(t, p, name); got.QueueID != "shared" || got.QueueVerifiedLive || got.Connected || len(got.Attempts) != 0 {
					t.Fatal(got)
				}
			}
			if identityRemote(t, p, "similar-endpoint").QueueID != "" {
				t.Fatal("heuristic merge")
			}
			for i, name := range order {
				identityAction(t, p, "freshness "+name, 0, func() { p.ObserveRemoteIdentity(name, profiles[name], "shared", nil) })
				for j, alias := range order {
					if identityRemote(t, p, alias).QueueVerifiedLive != (j <= i) {
						t.Fatal("alias freshness leaked", alias)
					}
				}
			}
			identityAction(t, p, "distinct queue", 1, func() { p.ObserveRemoteIdentity("similar-endpoint", "fp-c", "distinct", nil) })
			if identityRemote(t, p, "similar-endpoint").QueueID != "distinct" {
				t.Fatal("distinct queue merged")
			}
		})
	}
}

func TestIdentityGenerationInvalidation(t *testing.T) {
	for _, offline := range []bool{false, true} {
		for _, kind := range []string{"retarget", "remove", "rename"} {
			t.Run(fmt.Sprintf("%s/offline=%t", kind, offline), func(t *testing.T) {
				dir := t.TempDir()
				p := identityProjector(t, dir, map[string]string{"builder": "old"})
				identityAction(t, p, "seed", 1, func() { p.ObserveRemoteIdentity("builder", "old", "old-pool", nil) })
				next := map[string]string{}
				if kind == "retarget" {
					next["builder"] = "new"
				}
				if kind == "rename" {
					next["renamed"] = "old"
				}
				if offline {
					if err := p.Close(); err != nil {
						t.Fatal(err)
					}
					p = identityProjector(t, dir, next)
					s := identityDrain(t, p, "offline reconcile")
					if s.Commits != 1 || s.Entries != 0 {
						t.Fatal(s)
					}
				} else {
					identityAction(t, p, "live reconcile", 1, func() { p.SetProfileFingerprints(next) })
				}
				if identityRemote(t, p, "builder").QueueID != "" || identityRemote(t, p, "renamed").QueueID != "" {
					t.Fatal("stale evidence")
				}
				identityAction(t, p, "late old evidence", 0, func() {
					p.ObserveRemoteIdentity("builder", "old", "old-pool", nil)
					identityWake(t, p, "old", `{"queue_id":"old-pool"}`)
					identityWake(t, p, "", `{"declared_lanes":{"default":{"capacity":1}}}`)
				})
				if identityRemote(t, p, "builder").QueueID != "" {
					t.Fatal("late evidence accepted")
				}
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
				p = identityProjector(t, dir, next)
				if s := identityDrain(t, p, "reopen after invalidation"); s.StartupRows != 0 {
					t.Fatal(s)
				}
			})
		}
	}
}

func TestIdentityCacheOpenFailureAndClosing(t *testing.T) {
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	bad := t.TempDir() + "/file"
	if err := os.WriteFile(bad, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.OpenIdentityCache(bad); err == nil {
		t.Fatal("expected open failure")
	}
	p.SetProfileFingerprints(map[string]string{"builder": "fp"})
	if !p.ObserveRemoteIdentity("builder", "fp", "live", nil) || !p.RemoteIdentityLive("builder", "fp") {
		t.Fatal("open failure disabled live verification")
	}
	if s := p.IdentityCacheStats(); s != (IdentityCacheStats{}) {
		t.Fatal(s)
	}
	if err := p.OpenIdentityCache(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := p.OpenIdentityCache(t.TempDir()); err == nil {
		t.Fatal("duplicate open")
	}
	// Close must drain admitted evidence even without a prior wait.
	p.ObserveRemoteIdentity("builder", "fp", "changed", nil)
	_, ch := p.Watch()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "close publishes", ch)
	s := identityDrain(t, p, "closed")
	if s.Commits != 1 || s.Entries != 1 {
		t.Fatal(s)
	}
	if p.ObserveRemoteIdentity("builder", "fp", "late", nil) {
		t.Fatal("closed accepted evidence")
	}
	p.SetProfileFingerprints(nil)
	if err := p.OpenIdentityCache(t.TempDir()); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := p.CachedState(); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}
