package wsdashboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Names alone intentionally do not authorize identity evidence.
func identityProfiles(d *Daemon, profiles map[string]string) {
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	d.setLockProfilesLocked(names, profiles)
}

func identityProjector(t *testing.T, cache string) *wslockview.Projector {
	t.Helper()
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.OpenIdentityCache(cache); err != nil {
		t.Fatal(err)
	}
	return p
}

func identityDrain(t *testing.T, p *wslockview.Projector) wslockview.IdentityCacheStats {
	t.Helper()
	var stats wslockview.IdentityCacheStats
	wstestutil.Wait(t, "identity writer drained", func() (bool, string) {
		stats = p.IdentityCacheStats()
		return stats.Pending == 0, fmt.Sprintf("%+v", stats)
	})
	if stats.Error != "" {
		t.Fatal(stats)
	}
	return stats
}

func identityHost(t *testing.T, d *Daemon, p *wslockview.Projector, name, queue string, live bool, capacity int) {
	t.Helper()
	state, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	view := d.locksViewWithHistory(state, nil, false)
	for _, h := range view.Hosts {
		if h.ID != name {
			continue
		}
		if h.QueueID != queue || h.QueueVerifiedLive != live || len(h.Slots) != capacity {
			t.Fatalf("%s: %+v; want queue=%q live=%v rows=%d", name, h, queue, live, capacity)
		}
		return
	}
	t.Fatalf("missing host %s: %+v", name, view)
}

func identityFrame(fp, queue string, capacity int) wslockremote.TelemetryFrame {
	return wslockremote.TelemetryFrame{ProfileFingerprint: fp, QueueID: queue,
		DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: capacity}}}
}

func identityWake(t *testing.T, d *Daemon, fp, remote string) string {
	t.Helper()
	id := uuid.NewString()
	raw, err := json.Marshal(LockWakeBody{Domain: id, Lane: "default", Profile: "builder", Event: "running",
		ProfileFingerprint: fp, Remote: json.RawMessage(remote)})
	if err != nil {
		t.Fatal(err)
	}
	if w := releaseLockWake(t, d, string(raw)); w.Code != 204 {
		t.Fatalf("wake: %d %s", w.Code, w.Body)
	}
	return id
}

func TestLockIdentityStreamClearRestoreAndDuplicateJobEvidence(t *testing.T) {
	d, s, _ := remoteMetricsFixture(t)
	d.endpoint.Token = "secret"
	p := identityProjector(t, t.TempDir())
	s.p = p
	d.SetLockService(s)
	identityProfiles(d, map[string]string{"builder": "current"})
	metricsAnswer(t, d, "?scope=modal")
	call := s.next(t)
	frame := identityFrame("current", "shared", 2)
	call.deliver(t, frame)
	identityHost(t, d, p, "builder", "shared", true, 2)
	first := identityDrain(t, p)
	if first.Commits != 1 {
		t.Fatal(first)
	}

	// Current-generation declaration-only evidence clears both RAM and disk.
	identityWake(t, d, "current", `{"declared_lanes":{"default":{"capacity":3}}}`)
	identityHost(t, d, p, "builder", "", false, 3)
	cleared := identityDrain(t, p)
	if cleared.Commits != first.Commits+1 || cleared.Entries != 0 {
		t.Fatal(cleared)
	}
	call.deliver(t, frame)
	identityHost(t, d, p, "builder", "shared", true, 2)
	restored := identityDrain(t, p)
	if restored.Commits != cleared.Commits+1 {
		t.Fatal(restored)
	}

	// A repeated startup frame from this same stream cannot undo a newer job.
	identityWake(t, d, "current", `{"queue_id":"shared","declared_lanes":{"default":{"capacity":5}}}`)
	identityHost(t, d, p, "builder", "shared", true, 5)
	newer := identityDrain(t, p)
	for i := 0; i < 20; i++ {
		call.deliver(t, frame)
		metricsAnswer(t, d, "?scope=modal")
		identityHost(t, d, p, "builder", "shared", true, 5)
	}
	if got := identityDrain(t, p); got != newer {
		t.Fatalf("duplicate/read wrote cache: before=%+v after=%+v", newer, got)
	}

	// Legacy telemetry lacks evidence and must neither clear nor verify.
	sendTelemetry(t, d, LockTelemetryBody{Profile: "builder", Frame: wslockremote.TelemetryFrame{}})
	if got := identityDrain(t, p); got != newer {
		t.Fatal(got)
	}
	identityHost(t, d, p, "builder", "shared", true, 5)
	raw, _ := json.Marshal(LockTelemetryBody{Profile: "unknown", Frame: frame})
	if w := telemetryRequest(d, string(raw)); w.Code != 404 {
		t.Fatal(w.Code, w.Body)
	}
	if got := identityDrain(t, p); got != newer {
		t.Fatal(got)
	}

	// Projector replacement invalidates the transport memo even for identical data.
	replacement := identityProjector(t, t.TempDir())
	d.SetLockService(wakeLockService{p: replacement})
	call.hello(frame.ProfileFingerprint, frame.QueueID, frame.DeclaredLanes)
	call.callback(frame) // Both callbacks from the cancelled transport must be ignored.
	identityHost(t, d, replacement, "builder", "", false, 0)
	sendTelemetry(t, d, LockTelemetryBody{Profile: "builder", Frame: frame})
	identityHost(t, d, replacement, "builder", "shared", true, 2)
	if got := identityDrain(t, replacement); got.Commits != 1 {
		t.Fatal(got)
	}
}

func TestLockIdentityHelloIdleMetricsAndBoundary(t *testing.T) {
	d, s, c := remoteMetricsFixture(t)
	p := identityProjector(t, t.TempDir())
	s.p = p
	d.SetLockService(s)
	identityProfiles(d, map[string]string{"builder": "current"})
	metricsAnswer(t, d, "?scope=modal")
	call := s.next(t)
	lanes := map[string]wslockremote.DeclaredLane{"default": {Capacity: 2, BaseCapacity: 1}}
	// Mismatched generation and empty identity fields cannot publish identity.
	call.deliverHello(t, "stale", "stale-pool", lanes)
	call.deliverHello(t, "", "empty-fingerprint", lanes)
	call.deliverHello(t, "current", "", lanes)
	identityHost(t, d, p, "builder", "", false, 0)
	if stats := identityDrain(t, p); stats.Commits != 0 || stats.Entries != 0 {
		t.Fatalf("ignored hello wrote identity cache: %+v", stats)
	}
	// Matching hello publishes the idle projection immediately, without a
	// synthetic metrics sample or health transition.
	call.deliverHello(t, "current", "shared", lanes)
	identityHost(t, d, p, "builder", "shared", true, 2)
	state, _ := p.State()
	view := d.locksViewWithHistory(state, nil, false)
	if len(view.Active) != 0 || len(view.Queued) != 0 {
		t.Fatalf("hello created active jobs: %+v", view)
	}
	for _, h := range view.Hosts {
		if h.ID == "builder" && h.Status != "idle" {
			t.Fatalf("hello host status=%q: %+v", h.Status, h)
		}
	}
	first := identityDrain(t, p)
	if first.Commits != 1 {
		t.Fatal(first)
	}
	host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if host == nil || host.Status != lockHostConnecting || host.SampledAt != nil ||
		host.CPUPct != 0 || len(host.Series) != 0 || len(host.Slots) != 0 {
		t.Fatalf("hello created sample/health: %+v", host)
	}
	// Duplicate hello reuses the stream memo and rewrites nothing.
	call.deliverHello(t, "current", "shared", lanes)
	identityHost(t, d, p, "builder", "shared", true, 2)
	if got := identityDrain(t, p); got != first {
		t.Fatalf("duplicate hello rewrote identity cache: before=%+v after=%+v", first, got)
	}
	// A healthy frame with the same identity shares that memo before owning
	// metrics health.
	frame := telemetryBody().Frame
	frame.QueueID, frame.ProfileFingerprint, frame.DeclaredLanes = "shared", "current", lanes
	call.deliver(t, frame)
	identityHost(t, d, p, "builder", "shared", true, 2)
	if got := identityDrain(t, p); got != first {
		t.Fatalf("same-identity frame rewrote memo: before=%+v after=%+v", first, got)
	}
	okAt := c.now()
	host = wantRemoteStatus(t, d, lockHostOK)
	if host.SampledAt == nil || !host.SampledAt.Equal(okAt) || host.CPUPct != 42.3 {
		t.Fatalf("healthy sample=%+v", host)
	}
	// Simulated transport failure keeps the healthy sample through the 15s
	// inclusive freshness boundary, then expires to the stream error state.
	call.fail <- fmt.Errorf("link lost")
	c.wantDelay(t, 2*time.Second)
	if host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]; host.Status != lockHostOK || host.SampledAt == nil || host.Error != "" {
		t.Fatalf("failure dropped fresh sample: %+v", host)
	}
	c.advance(15 * time.Second)
	retry := s.next(t)
	host = metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if host.Status != lockHostOK || host.SampledAt == nil || !host.SampledAt.Equal(okAt) || host.CPUPct != 42.3 {
		t.Fatalf("15s inclusive sample=%+v", host)
	}
	c.advance(time.Second)
	host = metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if host.Status != lockHostError || host.Error != "link lost" || host.SampledAt != nil || host.CPUPct != 0 {
		t.Fatalf("expired sample=%+v", host)
	}
	d.lockMetrics.close()
	wstestutil.WaitSignal(t, "retry stream joined", retry.done)
}

func TestLockIdentityConfigReassignmentFencesLateStreamsAndWakes(t *testing.T) {
	d, s, _ := remoteMetricsFixture(t)
	d.endpoint.Token = "secret"
	p := identityProjector(t, t.TempDir())
	s.p = p
	d.SetLockService(s)
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	d.config = &ConfigBackend{Options: opts}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	configure := func(host string) {
		t.Helper()
		raw := fmt.Sprintf(`{"builder":{"host":%q,"remote_root":"/srv/build"}}`, host)
		if err := resolver.Set(wslockremote.ProfilesConfigKey, raw, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		d.loadLockProfiles()
	}
	configure("old-host")
	oldFP := d.lockFingerprint("builder")
	s.holdCancel = true
	metricsAnswer(t, d, "?scope=modal")
	old := s.next(t)
	t.Cleanup(func() {
		select {
		case <-old.release:
		default:
			close(old.release)
		}
	})
	oldFrame := identityFrame(oldFP, "old-pool", 2)
	old.deliver(t, oldFrame)
	identityHost(t, d, p, "builder", "old-pool", true, 2)
	configure("new-host")
	wstestutil.WaitSignal(t, "reassignment cancelled old stream", old.cancelled)
	nextFP := d.lockFingerprint("builder")
	if oldFP == nextFP || nextFP == "" {
		t.Fatal("configuration did not advance generation")
	}
	old.callback(oldFrame)
	identityHost(t, d, p, "builder", "", false, 0)
	// Replacement must wait until the cancelled transport returns.
	metricsAnswer(t, d, "?scope=modal")
	s.mu.Lock()
	if s.total != 1 || s.live != 1 {
		t.Errorf("overlapping transport: %d/%d", s.total, s.live)
	}
	s.holdCancel = false
	s.mu.Unlock()
	close(old.release)
	next := s.next(t)
	next.deliver(t, identityFrame(nextFP, "new-pool", 4))
	identityHost(t, d, p, "builder", "new-pool", true, 4)
	before := identityDrain(t, p)
	for _, fp := range []string{"", oldFP} {
		for _, remote := range []string{`{"queue_id":"wrong","declared_lanes":{"default":{"capacity":9}}}`, `{"declared_lanes":{"default":{"capacity":1}}}`} {
			id := identityWake(t, d, fp, remote)
			state, _ := p.State()
			found := false
			for _, r := range state.Remote {
				for _, a := range r.Attempts {
					if a.Domain == id {
						found = true
					}
				}
			}
			if !found {
				t.Fatal("legacy/stale job disappeared", id, state)
			}
			identityHost(t, d, p, "builder", "new-pool", true, 4)
		}
	}
	old.callback(oldFrame)
	if got := identityDrain(t, p); got != before {
		t.Fatalf("stale evidence wrote: %+v -> %+v", before, got)
	}
	d.lockMetrics.close()
	wstestutil.WaitSignal(t, "replacement joined", next.done)
	next.callback(identityFrame(nextFP, "late-pool", 7))
	identityHost(t, d, p, "builder", "new-pool", true, 4)
}

func TestLockIdentityOfflineRestoreWithoutJobs(t *testing.T) {
	cache := t.TempDir()
	profiles := map[string]string{"builder": "fp", "alias": "alias-fp", "distinct": "other-fp"}
	d, _ := telemetryFixture(t)
	identityProfiles(d, profiles)
	p := identityProjector(t, cache)
	d.SetLockService(wakeLockService{p: p})
	for name, fp := range profiles {
		queue := "shared"
		if name == "distinct" {
			queue = "separate"
		}
		sendTelemetry(t, d, LockTelemetryBody{Profile: name, Frame: identityFrame(fp, queue, 2)})
	}
	identityDrain(t, p)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	// An offline edit of one alias must invalidate only that alias.
	for _, edited := range []bool{false, true} {
		t.Run(fmt.Sprintf("edited=%v", edited), func(t *testing.T) {
			next, _ := telemetryFixture(t)
			current := map[string]string{}
			for name, fp := range profiles {
				current[name] = fp
			}
			if edited {
				current["alias"] = "reassigned"
			}
			identityProfiles(next, current)
			restored := identityProjector(t, cache)
			next.SetLockService(wakeLockService{p: restored})
			identityHost(t, next, restored, "builder", "shared", false, 2)
			identityHost(t, next, restored, "distinct", "separate", false, 2)
			if edited {
				identityHost(t, next, restored, "alias", "", false, 0)
			} else {
				identityHost(t, next, restored, "alias", "shared", false, 2)
			}
			state, _ := restored.State()
			view := next.locksViewWithHistory(state, nil, false)
			if len(view.Active) != 0 || len(view.Queued) != 0 || len(view.History) != 0 {
				t.Fatal(view)
			}
			stats := identityDrain(t, restored)
			if stats.StartupRows != 3 || stats.StartupBytes == 0 {
				t.Fatal(stats)
			}
			for i := 0; i < 20; i++ {
				next.locksViewWithHistory(state, nil, false)
				metricsAnswer(t, next, "?scope=pill")
			}
			if after := identityDrain(t, restored); !reflect.DeepEqual(stats, after) {
				t.Fatal(stats, after)
			}
			// Re-verification only changes freshness; unchanged durable records
			// must not be rewritten, and the unverified alias stays cached.
			sendTelemetry(t, next, LockTelemetryBody{Profile: "builder", Frame: identityFrame("fp", "shared", 2)})
			identityHost(t, next, restored, "builder", "shared", true, 2)
			if !edited {
				identityHost(t, next, restored, "alias", "shared", false, 2)
				sendTelemetry(t, next, LockTelemetryBody{Profile: "alias", Frame: identityFrame("alias-fp", "shared", 2)})
				identityHost(t, next, restored, "alias", "shared", true, 2)
			}
			if after := identityDrain(t, restored); after != stats {
				t.Fatal("freshness rewrote cache", stats, after)
			}
		})
	}
}

func TestLockIdentityDeclarationClearSurvivesRestart(t *testing.T) {
	cache := t.TempDir()
	d, _ := telemetryFixture(t)
	identityProfiles(d, map[string]string{"builder": "fp"})
	p := identityProjector(t, cache)
	d.SetLockService(wakeLockService{p: p})
	sendTelemetry(t, d, LockTelemetryBody{Profile: "builder", Frame: identityFrame("fp", "pool", 2)})
	identityDrain(t, p)
	identityWake(t, d, "fp", `{"declared_lanes":{"default":{"capacity":3}}}`)
	stats := identityDrain(t, p)
	if stats.Entries != 0 || stats.Commits != 2 {
		t.Fatal(stats)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	next, _ := telemetryFixture(t)
	identityProfiles(next, map[string]string{"builder": "fp"})
	restored := identityProjector(t, cache)
	next.SetLockService(wakeLockService{p: restored})
	identityHost(t, next, restored, "builder", "", false, 0)
	if got := identityDrain(t, restored); got.StartupRows != 0 || got.Commits != 0 {
		t.Fatal(got)
	}
}

func TestLockIdentityWakeJSONMixedVersions(t *testing.T) {
	// New writer -> old permissive reader. The marker is an optional addition;
	// execution fields remain usable by an old controller/daemon shape.
	raw, err := json.Marshal(LockWakeBody{Domain: "job", Profile: "builder", Lane: "default", Event: "running",
		ProfileFingerprint: "generation", Remote: json.RawMessage(`{"queue_id":"pool","declared_lanes":{"default":{"capacity":2}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Domain  string          `json:"domain"`
		Profile string          `json:"profile"`
		Lane    string          `json:"lane"`
		Event   string          `json:"event"`
		Remote  json.RawMessage `json:"remote"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.Domain != "job" || old.Profile != "builder" || old.Lane != "default" || old.Event != "running" || len(old.Remote) == 0 {
		t.Fatal(string(raw), old, err)
	}
	// Old writer -> new reader. Absence cannot be upgraded to current evidence.
	var current LockWakeBody
	legacy := `{"domain":"job","profile":"builder","lane":"default","event":"running","remote":{"declared_lanes":{"default":{"capacity":2}}},"future":true}`
	if err := json.Unmarshal([]byte(legacy), &current); err != nil || current.ProfileFingerprint != "" || current.Domain != "job" || current.Profile != "builder" || current.Event != "running" {
		t.Fatal(current, err)
	}
}

func TestLockHostTelemetrySnapshots(t *testing.T) {
	for _, path := range []string{"http", "modal"} {
		t.Run(path, func(t *testing.T) {
			d, s, c := remoteMetricsFixture(t)
			d.endpoint.Token = "secret"
			s.p = identityProjector(t, t.TempDir())
			d.SetLockService(s)
			identityProfiles(d, map[string]string{"builder": "current"})
			send := func(frame wslockremote.TelemetryFrame) {
				sendTelemetry(t, d, LockTelemetryBody{Profile: "builder", Frame: frame})
			}
			if path == "modal" {
				metricsAnswer(t, d, "?scope=modal")
				call := s.next(t)
				send = func(frame wslockremote.TelemetryFrame) { call.deliver(t, frame) }
			}
			check := func(fresh bool, waiting int, age time.Duration) {
				t.Helper()
				got := d.LockHosts()
				if len(got) != 2 || got[1].Profile != "builder" || got[1].Fresh != fresh || got[1].Waiting != waiting || got[1].Age != age {
					t.Fatalf("hosts=%+v want builder fresh=%v waiting=%d age=%v", got, fresh, waiting, age)
				}
			}
			frame := identityFrame("current", "pool", 2)
			send(frame)
			check(false, 0, 0)
			frame.Lanes = json.RawMessage(`{}`)
			send(frame)
			check(true, 0, 0)
			c.advance(10 * time.Second)
			send(frame)
			c.advance(6 * time.Second)
			check(true, 0, 0)
			frame.Lanes = json.RawMessage(`{"build":{"Attempts":[{"ID":"job","Phase":"waiting"}]}}`)
			send(frame)
			check(true, 1, 0)
			c.advance(10 * time.Second)
			send(frame)
			c.advance(6 * time.Second)
			check(true, 1, 0)
			for _, raw := range []string{"", "null", "[]"} {
				frame.Lanes = nil
				if raw != "" {
					frame.Lanes = json.RawMessage(raw)
				}
				send(frame)
			}
			frame.Lanes = json.RawMessage(`{}`)
			frame.ProfileFingerprint = "old"
			send(frame)
			c.advance(10 * time.Second)
			check(false, 0, 16*time.Second)
			frame.ProfileFingerprint = "current"
			frame.QueueID = ""
			send(frame)
			check(true, 0, 0)
		})
	}
}
