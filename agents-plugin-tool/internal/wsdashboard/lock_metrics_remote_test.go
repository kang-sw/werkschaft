package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type remoteMetricsClock struct {
	mu        sync.Mutex
	at        time.Time
	timers    []*remoteMetricsTimer
	scheduled chan remoteMetricsSchedule
}
type remoteMetricsSchedule struct {
	timer *remoteMetricsTimer
	delay time.Duration
}
type remoteMetricsTimer struct {
	clock *remoteMetricsClock
	ticks chan time.Time
	at    time.Time
	armed bool
}

func newRemoteMetricsClock() *remoteMetricsClock {
	return &remoteMetricsClock{at: time.Unix(1700000000, 0).UTC(), scheduled: make(chan remoteMetricsSchedule, 1000)}
}
func (c *remoteMetricsClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}
func (c *remoteMetricsClock) clock() lockMetricsClock {
	return lockMetricsClock{now: c.now, timer: func(d time.Duration) lockMetricsTimer {
		timer := &remoteMetricsTimer{clock: c, ticks: make(chan time.Time, 1)}
		c.mu.Lock()
		c.timers = append(c.timers, timer)
		c.mu.Unlock()
		timer.Reset(d)
		return timer
	}}
}
func (timer *remoteMetricsTimer) C() <-chan time.Time { return timer.ticks }
func (timer *remoteMetricsTimer) Reset(d time.Duration) bool {
	c := timer.clock
	c.mu.Lock()
	was := timer.armed
	timer.at, timer.armed = c.at.Add(d), true
	c.mu.Unlock()
	c.scheduled <- remoteMetricsSchedule{timer, d}
	return was
}
func (timer *remoteMetricsTimer) Stop() bool {
	c := timer.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	was := timer.armed
	timer.armed = false
	return was
}
func (c *remoteMetricsClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
	for _, timer := range c.timers {
		if timer.armed && !timer.at.After(c.at) {
			timer.armed = false
			timer.ticks <- c.at
		}
	}
}
func (c *remoteMetricsClock) wantDelay(t *testing.T, want time.Duration) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case event := <-c.scheduled:
		if event.delay != want {
			t.Fatalf("delay = %s, want %s", event.delay, want)
		}
	case <-ctx.Done():
		t.Fatal("remote timer not scheduled")
	}
}

type remoteMetricsFrame struct {
	frame wslockremote.TelemetryFrame
	ack   chan struct{}
}
type remoteMetricsHello struct {
	fingerprint string
	queueID     string
	lanes       map[string]wslockremote.DeclaredLane
	ack         chan struct{}
}
type remoteMetricsCall struct {
	profile   string
	hello     func(fingerprint, queueID string, lanes map[string]wslockremote.DeclaredLane)
	callback  func(wslockremote.TelemetryFrame)
	ctx       context.Context
	hellos    chan remoteMetricsHello
	frames    chan remoteMetricsFrame
	fail      chan error
	cancelled chan struct{}
	done      chan struct{}
	release   chan struct{}
}
type remoteMetricsService struct {
	wakeLockService
	mu                   sync.Mutex
	starts               chan *remoteMetricsCall
	total, live, maxLive int
	holdCancel           bool
}

func newRemoteMetricsService() *remoteMetricsService {
	return &remoteMetricsService{starts: make(chan *remoteMetricsCall, 100)}
}
func (s *remoteMetricsService) StreamRemoteTelemetry(ctx context.Context, profile string, callbacks LockTelemetryCallbacks) error {
	call := &remoteMetricsCall{hello: callbacks.Hello, callback: callbacks.Frame, profile: profile, ctx: ctx, hellos: make(chan remoteMetricsHello), frames: make(chan remoteMetricsFrame), fail: make(chan error, 1),
		cancelled: make(chan struct{}), done: make(chan struct{}), release: make(chan struct{})}
	s.mu.Lock()
	s.total++
	s.live++
	s.maxLive = max(s.maxLive, s.live)
	hold := s.holdCancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.live--
		s.mu.Unlock()
		close(call.done)
	}()
	s.starts <- call
	for {
		select {
		case <-ctx.Done():
			close(call.cancelled)
			if hold {
				<-call.release
			}
			return ctx.Err()
		case err := <-call.fail:
			return err
		case h := <-call.hellos:
			if callbacks.Hello != nil {
				callbacks.Hello(h.fingerprint, h.queueID, h.lanes)
			}
			close(h.ack)
		case f := <-call.frames:
			callbacks.Frame(f.frame)
			close(f.ack)
		}
	}
}
func (s *remoteMetricsService) next(t *testing.T) *remoteMetricsCall {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case call := <-s.starts:
		return call
	case <-ctx.Done():
		t.Fatal("stream did not start")
		return nil
	}
}
func (call *remoteMetricsCall) deliverHello(t *testing.T, fingerprint, queueID string, lanes map[string]wslockremote.DeclaredLane) {
	t.Helper()
	ack := make(chan struct{})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case call.hellos <- remoteMetricsHello{fingerprint, queueID, lanes, ack}:
	case <-ctx.Done():
		t.Fatal("stream did not accept hello")
	}
	wstestutil.WaitSignal(t, "hello landed", ack)
}
func (call *remoteMetricsCall) deliver(t *testing.T, frame wslockremote.TelemetryFrame) {
	t.Helper()
	ack := make(chan struct{})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case call.frames <- remoteMetricsFrame{frame, ack}:
	case <-ctx.Done():
		t.Fatal("stream did not accept frame")
	}
	wstestutil.WaitSignal(t, "frame landed", ack)
}
func remoteMetricsFixture(t *testing.T) (*Daemon, *remoteMetricsService, *remoteMetricsClock) {
	t.Helper()
	c := newRemoteMetricsClock()
	d := &Daemon{lockMetrics: newLockMetricsManager(&metricsFakeSampler{}, c.clock())}
	t.Cleanup(d.lockMetrics.close)
	d.SetLockProfiles([]string{"builder"})
	s := newRemoteMetricsService()
	d.SetLockService(s)
	return d, s, c
}
func wantRemoteStatus(t *testing.T, d *Daemon, status string) *lockMetricsHost {
	t.Helper()
	var host *lockMetricsHost
	wstestutil.Wait(t, "remote status "+status, func() (bool, string) {
		host = metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
		return host != nil && host.Status == status, fmt.Sprintf("%+v", host)
	})
	return host
}

func TestLockMetricsRemoteConnectFrameAndOneStream(t *testing.T) {
	d, s, _ := remoteMetricsFixture(t)
	// The fixture cannot emit a frame until this poll has completed.
	first := metricsAnswer(t, d, "?scope=modal")
	if first.Hosts["builder"].Status != lockHostConnecting || first.Local.Status != lockHostOK {
		t.Fatal(first)
	}
	call := s.next(t)
	for i := 0; i < 50; i++ {
		if got := metricsAnswer(t, d, "?scope=modal").Hosts["builder"].Status; got != lockHostConnecting {
			t.Fatal(got)
		}
	}
	call.deliver(t, telemetryBody().Frame)
	host := wantRemoteStatus(t, d, lockHostOK)
	if host.CPUPct != 42.3 || host.MemUsedBytes != 128 || host.DiskReadBps != 111.2 || len(host.Slots) != 3 || host.Slots["parallel#1"].AttemptID != "two" {
		t.Fatalf("host = %+v", host)
	}
	d.lockMetrics.close()
	wstestutil.WaitSignal(t, "stream joined", call.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total != 1 || s.maxLive != 1 || s.live != 0 {
		t.Fatalf("streams total/live/max = %d/%d/%d", s.total, s.live, s.maxLive)
	}
}

func TestLockMetricsRemoteLingerRestartAndProfileRemoval(t *testing.T) {
	d, s, c := remoteMetricsFixture(t)
	startMetricsLoop(t, d.lockMetrics)
	c.wantDelay(t, lockMetricsCoarse)
	metricsAnswer(t, d, "?scope=modal")
	c.wantDelay(t, lockMetricsFine)
	first := s.next(t)
	// A reused answer still extends demand to this poll's receive time.
	c.advance(500 * time.Millisecond)
	metricsAnswer(t, d, "?scope=modal")
	c.advance(59500 * time.Millisecond)
	c.wantDelay(t, 500*time.Millisecond)
	c.advance(500 * time.Millisecond)
	c.wantDelay(t, lockMetricsCoarse)
	wstestutil.WaitSignal(t, "linger cancelled SSH context", first.cancelled)
	wstestutil.WaitSignal(t, "linger stream joined", first.done)
	wstestutil.Wait(t, "idle remote worker removed", func() (bool, string) {
		d.lockMetrics.mu.Lock()
		defer d.lockMetrics.mu.Unlock()
		return len(d.lockMetrics.remotes) == 0, "worker still registered"
	})
	if got := metricsAnswer(t, d, "?scope=modal").Hosts["builder"].Status; got != lockHostConnecting {
		t.Fatal(got)
	}
	c.wantDelay(t, lockMetricsFine)
	second := s.next(t)
	d.SetLockProfiles(nil)
	if got := metricsAnswer(t, d, "?scope=modal"); len(got.Hosts) != 1 {
		t.Fatal("removed profile retained in cache", got)
	}
	wstestutil.WaitSignal(t, "removed profile cancelled", second.cancelled)
	wstestutil.WaitSignal(t, "removed profile joined", second.done)
}

func TestLockMetricsRemoteBackoffAndReset(t *testing.T) {
	d, s, c := remoteMetricsFixture(t)
	metricsAnswer(t, d, "?scope=modal")
	for _, delay := range []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, 30 * time.Second} {
		call := s.next(t)
		call.fail <- errors.New("SSH connection lost")
		c.wantDelay(t, delay)
		host := wantRemoteStatus(t, d, lockHostError)
		if host.Error != "SSH connection lost" {
			t.Fatal(host)
		}
		// Poll before advancing so demand remains live through long retries.
		c.advance(delay)
		metricsAnswer(t, d, "?scope=modal")
	}
	call := s.next(t)
	call.deliver(t, telemetryBody().Frame)
	wantRemoteStatus(t, d, lockHostOK)
	call.fail <- errors.New("lost after frame")
	c.wantDelay(t, 2*time.Second)
	// A fresh frame overrides a stream failure; only stale live fields vanish.
	if host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]; host.Status != lockHostOK || host.Error != "" {
		t.Fatal(host)
	}
	c.advance(16 * time.Second)
	call = s.next(t)
	host := wantRemoteStatus(t, d, lockHostError)
	if host.Error != "lost after frame" || len(host.Slots) != 0 || len(host.Series) == 0 || host.SampledAt != nil {
		t.Fatal(host)
	}
	call.fail <- fmt.Errorf("wrapped: %w", wslockremote.ErrRemoteTelemetryUnsupported)
	c.wantDelay(t, 5*time.Second)
	host = wantRemoteStatus(t, d, lockHostUnavailable)
	if !strings.Contains(host.Error, "upgrade") {
		t.Fatal(host)
	}
}

func TestLockMetricsRemoteRetryAfterIdleDoesNotReconnect(t *testing.T) {
	d, s, c := remoteMetricsFixture(t)
	metricsAnswer(t, d, "?scope=modal")
	call := s.next(t)
	call.fail <- errors.New("offline")
	c.wantDelay(t, 2*time.Second)
	// Simulate wake from suspend: retry fires before the sampler can process
	// its idle deadline. The retry loop itself must reject expired demand.
	c.advance(61 * time.Second)
	wstestutil.Wait(t, "expired retry worker joined", func() (bool, string) {
		d.lockMetrics.mu.Lock()
		defer d.lockMetrics.mu.Unlock()
		return len(d.lockMetrics.remotes) == 0, "remote worker retained"
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total != 1 || s.live != 0 {
		t.Fatalf("expired retry reconnected: total/live = %d/%d", s.total, s.live)
	}
}

func TestLockMetricsRemotePillAndMissingCapability(t *testing.T) {
	d, s, _ := remoteMetricsFixture(t)
	// Arm the read-path sentinel after service attachment; attachment now
	// legitimately consults the projector to propagate configured profiles.
	forbidden := LockService(metricsForbiddenService{})
	d.lockService.Store(&forbidden)
	metricsAnswer(t, d, "?scope=pill")
	d.SetLockService(s)
	metricsAnswer(t, d, "?scope=pill")
	d.lockMetrics.mu.Lock()
	count := len(d.lockMetrics.remotes)
	d.lockMetrics.mu.Unlock()
	if count != 0 {
		t.Fatal("pill created a remote worker")
	}
	d.SetLockService(wakeLockService{})
	host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if host.Status != lockHostUnavailable {
		t.Fatal(host)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total != 0 {
		t.Fatal("service without capability started a stream")
	}
}

func TestLockMetricsRemoteDaemonCloseCancelsAndJoins(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	// Serve asynchronously reloads global config. Seed the real source before
	// startup so that reload cannot erase transient in-memory profiles.
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.Set(wslockremote.ProfilesConfigKey, `{"builder":{"host":"builder-host","remote_root":"/srv/build"},"other":{"host":"other-host","remote_root":"/srv/other"}}`, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Port: 0, Version: "1.0.0",
		LockWait: 200 * time.Millisecond, Harnesses: testHarnessTraits(), Config: &ConfigBackend{Options: opts}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	s := newRemoteMetricsService()
	s.holdCancel = true
	d.SetLockService(s)
	metricsAnswer(t, d, "?scope=modal")
	first, second := s.next(t), s.next(t)
	var release sync.Once
	releaseAll := func() { release.Do(func() { close(first.release); close(second.release) }) }
	t.Cleanup(releaseAll)
	closed := make(chan struct{})
	go func() { d.Close(); close(closed) }()
	wstestutil.WaitSignal(t, "first stream observed daemon cancellation", first.cancelled)
	wstestutil.WaitSignal(t, "second stream observed daemon cancellation", second.cancelled)
	// Both transports are at a known reaping boundary; Close must join them.
	select {
	case <-closed:
		t.Fatal("daemon closed before transports joined")
	default:
	}
	releaseAll()
	wstestutil.WaitSignal(t, "daemon joined all remote streams", closed)
	wstestutil.WaitSignal(t, "first transport returned", first.done)
	wstestutil.WaitSignal(t, "second transport returned", second.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live != 0 || s.total != 2 {
		t.Fatalf("live/total = %d/%d", s.live, s.total)
	}
}

func TestLockMetricsRemoteReopenWaitsForCancelledTransport(t *testing.T) {
	d, s, _ := remoteMetricsFixture(t)
	s.holdCancel = true
	metricsAnswer(t, d, "?scope=modal")
	first := s.next(t)
	t.Cleanup(func() { close(first.release) })
	d.SetLockProfiles(nil)
	metricsAnswer(t, d, "?scope=modal")
	wstestutil.WaitSignal(t, "old transport cancelled", first.cancelled)
	d.SetLockProfiles([]string{"builder"})
	if host := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]; host.Status != lockHostConnecting {
		t.Fatal(host)
	}
	s.mu.Lock()
	if s.total != 1 || s.live != 1 {
		t.Errorf("overlapping transports: total/live = %d/%d", s.total, s.live)
	}
	// The replacement may return immediately on cancellation during cleanup.
	s.holdCancel = false
	s.mu.Unlock()
	first.release <- struct{}{}
	second := s.next(t)
	d.lockMetrics.close()
	wstestutil.WaitSignal(t, "replacement joined", second.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.maxLive != 1 {
		t.Fatal("overlapping SSH transports", s.maxLive)
	}
}

func TestLockMetricsRemoteAllFailuresKeepLocal(t *testing.T) {
	d, s, c := remoteMetricsFixture(t)
	d.SetLockProfiles([]string{"builder", "other"})
	before := metricsAnswer(t, d, "?scope=modal")
	for i := 0; i < 2; i++ {
		call := s.next(t)
		call.fail <- errors.New("offline")
		c.wantDelay(t, 2*time.Second)
	}
	after := metricsAnswer(t, d, "?scope=modal")
	if before.Local != after.Local || after.Hosts["local"].Status != lockHostOK {
		t.Fatal("remote failures changed local block", before, after)
	}
	for _, profile := range []string{"builder", "other"} {
		if after.Hosts[profile].Status != lockHostError {
			t.Fatal(after.Hosts[profile])
		}
	}
}
