package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type lockWakes struct {
	local         []wsdashboard.LockWakeBody
	mu            sync.Mutex
	body          wsdashboard.LockWakeBody
	latest        *wsdashboard.LockWakeBody
	changed       chan struct{}
	done          chan struct{}
	cancel        context.CancelFunc
	stderr        io.Writer
	closed, final bool
	// terminalProof is set under mu when a remote terminal wake carrying
	// cleanup proof is published and cleared by the pump only after the
	// daemon confirms it (HTTP 204). close waits for the pump while it is
	// set instead of cancelling delivery at the ordinary timer.
	terminalProof bool
	waiting       sync.Once
}

func newLockWakes(opts lockControllerOptions, notice string) *lockWakes {
	return newLockWakesWithErrSender(opts, notice, func(ctx context.Context) func(context.Context, wsdashboard.LockWakeBody) error {
		transport := &http.Transport{Proxy: nil}
		go func() { <-ctx.Done(); transport.CloseIdleConnections() }()
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		return cachedLockWakeSender(func() (wsdashboard.Endpoint, error) {
			dir, err := wsdashboard.Dir(opts.lockRuntime().cacheHome())
			if err != nil {
				return wsdashboard.Endpoint{}, err
			}
			return wsdashboard.ReadEndpoint(dir)
		}, func(ctx context.Context, ep wsdashboard.Endpoint, body wsdashboard.LockWakeBody) error {
			return wsdashboard.SendLockWake(ctx, client, ep, body)
		}, time.Now)
	}, func() (<-chan time.Time, func()) {
		ticker := time.NewTicker(10 * time.Second)
		return ticker.C, ticker.Stop
	})
}

// Only failed delivery invalidates the RAM endpoint. Unavailable daemons are
// retried by replay, with discovery bounded independently of transition traffic.
// The returned error reports the failure that invalidated the endpoint (or a
// discovery failure) so the pump can synchronously retry a terminal proof;
// a non-terminal wake dropped by discovery backoff also reports an error,
// which the pump ignores exactly as it ignored the silent drop before.
func cachedLockWakeSender(discover func() (wsdashboard.Endpoint, error), send func(context.Context, wsdashboard.Endpoint, wsdashboard.LockWakeBody) error, now func() time.Time) func(context.Context, wsdashboard.LockWakeBody) error {
	var ep wsdashboard.Endpoint
	valid := false
	var next time.Time
	failures := 0
	return func(ctx context.Context, body wsdashboard.LockWakeBody) error {
		if !valid {
			// Terminal wakes are the last opportunity to record history and cleanup
			// proof: allow their bounded send even during discovery backoff. Each
			// such attempt rediscovers, so a restarted daemon is picked up.
			if now().Before(next) && body.Event != "released" && body.Event != "canceled" {
				return fmt.Errorf("lock wake discovery backed off")
			}
			var err error
			ep, err = discover()
			valid = err == nil
			if err != nil {
				delays := [...]time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second}
				next = now().Add(delays[min(failures, len(delays)-1)])
				failures++
				return err
			}
		}
		if err := send(ctx, ep, body); err == nil {
			failures = 0
			return nil
		} else {
			valid = false
			delays := [...]time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second}
			next = now().Add(delays[min(failures, len(delays)-1)])
			failures++
			return err
		}
	}
}

func newLockWakesSender(opts lockControllerOptions, notice string, factory func(context.Context) func(context.Context, wsdashboard.LockWakeBody)) *lockWakes {
	return newLockWakesWithTicks(opts, notice, factory, func() (<-chan time.Time, func()) {
		ticker := time.NewTicker(10 * time.Second)
		return ticker.C, ticker.Stop
	})
}

func newLockWakesWithTicks(opts lockControllerOptions, notice string, factory func(context.Context) func(context.Context, wsdashboard.LockWakeBody), ticks func() (<-chan time.Time, func())) *lockWakes {
	// Legacy in-process senders report no outcome; they keep the previous
	// fire-and-forget behavior for every wake, terminal proof included.
	return newLockWakesWithErrSender(opts, notice, func(ctx context.Context) func(context.Context, wsdashboard.LockWakeBody) error {
		send := factory(ctx)
		if send == nil {
			return nil
		}
		return func(ctx context.Context, body wsdashboard.LockWakeBody) error {
			send(ctx, body)
			return nil
		}
	}, ticks)
}

func newLockWakesWithErrSender(opts lockControllerOptions, notice string, factory func(context.Context) func(context.Context, wsdashboard.LockWakeBody) error, ticks func() (<-chan time.Time, func())) *lockWakes {
	ctx, cancel := context.WithCancel(context.Background())
	cwd := opts.Cwd
	if cwd == "" {
		cwd = opts.lockRuntime().Dir
	}
	priority := opts.Priority
	if priority == "" {
		priority = wslock.PriorityNormal
	}
	w := &lockWakes{body: wsdashboard.LockWakeBody{Domain: opts.Domain, Lane: opts.Lane, ETA: opts.ETA, Profile: opts.Remote.Profile, Notice: notice,
		Exclusive: opts.Exclusive, Priority: priority, JobBreakaway: opts.JobBreakaway,
		Command: strings.Join(opts.Payload, " "), Cwd: cwd, TimeoutSec: lockTimeoutSeconds(opts.Timeout),
		SyncDirs: append([]string(nil), opts.Remote.Sync...), FetchPaths: append([]string(nil), opts.Remote.Fetch...)},
		changed: make(chan struct{}, 1), done: make(chan struct{}), cancel: cancel, stderr: io.Discard}
	if opts.Stderr != nil {
		w.stderr = opts.Stderr
	}
	go func() {
		defer close(w.done)
		send := factory(ctx)
		if send == nil {
			return
		}
		var replay <-chan time.Time
		if opts.Remote.Profile != "" {
			var stop func()
			replay, stop = ticks()
			defer stop()
		}
		var retained *wsdashboard.LockWakeBody
		for {
			periodic := false
			select {
			case <-replay:
				periodic = true
			case <-w.changed:
			case <-ctx.Done():
				return
			}
			w.mu.Lock()
			body, closed := w.latest, w.closed
			bodies := w.local
			w.local = nil
			w.latest = nil
			if body != nil {
				retained = body
			}
			if periodic && body == nil && !closed && !w.final {
				body = retained
			}
			w.mu.Unlock()
			if body != nil {
				bodies = append(bodies, *body)
			}
			for _, body := range bodies {
				if lockWakeTerminalProof(body) {
					w.deliverTerminalProof(ctx, send, body)
					continue
				}
				bounded, done := context.WithTimeout(ctx, 250*time.Millisecond)
				_ = send(bounded, body)
				done()
			}
			if closed || body != nil && (body.Event == "released" || body.Event == "canceled") {
				return
			}
		}
	}()
	return w
}

// lockWakeTerminalProof reports whether a remote wake carries cleanup proof
// the daemon must durably record before it may answer 204: a ControlExit
// acknowledgement or a never-started rejection on a terminal transition.
// Non-terminal and local wakes are never proof, and a wake whose remote
// snapshot carries no recognized proof field is never promoted to proof.
func lockWakeTerminalProof(body wsdashboard.LockWakeBody) bool {
	if body.Profile == "" || (body.Event != "released" && body.Event != "canceled") {
		return false
	}
	var proof struct {
		Acknowledged bool   `json:"cleanup_acknowledged"`
		State        string `json:"cleanup_state"`
	}
	if json.Unmarshal(body.Remote, &proof) != nil {
		return false
	}
	return proof.Acknowledged || proof.State == "never_started"
}

const (
	terminalProofMaxAttempts = 6
	terminalProofSendTimeout = time.Second
	terminalProofRetryDelay  = 100 * time.Millisecond
)

// deliverTerminalProof runs on the pump goroutine, never on the controller
// goroutine that published the wake: the controller may already be returning
// its payload result, and it must not wait on its own exit path. Each attempt
// is context-bounded and the cached sender rediscovers the endpoint after a
// failure, so a restarted daemon is retried until the attempt budget ends.
// Exhaustion writes one sanitized diagnostic (profile and domain only: no
// endpoint, token, or transport error text) and changes nothing about the
// payload result the controller already chose.
func (w *lockWakes) deliverTerminalProof(ctx context.Context, send func(context.Context, wsdashboard.LockWakeBody) error, body wsdashboard.LockWakeBody) {
	for attempt := 1; attempt <= terminalProofMaxAttempts; attempt++ {
		bounded, done := context.WithTimeout(ctx, terminalProofSendTimeout)
		err := send(bounded, body)
		done()
		if err == nil {
			w.mu.Lock()
			w.terminalProof = false
			w.mu.Unlock()
			return
		}
		if attempt == terminalProofMaxAttempts {
			break
		}
		timer := time.NewTimer(terminalProofRetryDelay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			w.reportTerminalProofExhausted(body, attempt)
			return
		}
	}
	w.reportTerminalProofExhausted(body, terminalProofMaxAttempts)
}

func (w *lockWakes) reportTerminalProofExhausted(body wsdashboard.LockWakeBody, attempts int) {
	stderr := w.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	fmt.Fprintf(stderr, "ws-mcp lock: warning: terminal cleanup proof for profile %q domain %s was not confirmed by the daemon after %d attempts; remote cleanup remains unverified\n", body.Profile, body.Domain, attempts)
}

func (w *lockWakes) event(e wslock.Event) {
	if e.Kind == "Published:waiting" {
		w.waiting.Do(func() {
			w.mu.Lock()
			w.body.PID = e.Identity.PID
			w.mu.Unlock()
			w.send("waiting")
		})
	}
}

// bindProfile captures the configuration actually used to dial this attempt.
// Remote controls never supply or replace this generation.
func (w *lockWakes) bindProfile(profile wslockremote.Profile) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body.ProfileFingerprint = profile.IdentityFingerprint()
}

func (w *lockWakes) publishLocked(event string) {
	if w.closed || w.final {
		return
	}
	now := time.Now().UnixMilli()
	switch event {
	case "waiting", "queued":
		if w.body.EnqueuedAt == 0 {
			w.body.EnqueuedAt = now
		}
	case "acquired", "syncing":
		if w.body.StartedAt == 0 {
			w.body.StartedAt = now
		}
	case "released", "canceled":
		w.body.FinishedAt = now
	}
	body := w.body
	body.Slots = append([]int(nil), w.body.Slots...)
	body.Event = event
	if lockWakeTerminalProof(body) {
		w.terminalProof = true
	}
	if w.body.Profile == "" {
		// Phase 1 has at most three lifecycle messages and preserves each one.
		if len(w.local) < 4 {
			w.local = append(w.local, body)
		}
	} else {
		w.latest = &body
	}
	w.final = event == "released" || event == "canceled"
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

func (w *lockWakes) send(event string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.publishLocked(event)
}

// result prepares a remote terminal transition without publishing a second wake.
func (w *lockWakes) result(outcome string, code int, signal string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body.Outcome, w.body.ExitCode, w.body.Signal = outcome, &code, signal
}

// finish attaches the terminal result before publishing the final transition.
func (w *lockWakes) finish(event, outcome string, code int, signal string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body.Outcome, w.body.ExitCode, w.body.Signal = outcome, &code, signal
	w.publishLocked(event)
}

func (w *lockWakes) fetch(status wslock.FetchStatus) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body.FetchStatus = &status
}

func (w *lockWakes) notice(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.body.Notice == "" {
		w.body.Notice = text
		return
	}
	if strings.Contains(w.body.Notice, text) {
		return
	}
	w.body.Notice = w.body.Notice + "; " + text
}

func (w *lockWakes) configure(capacity int, jobBreakaway bool, notice string, baseCapacity ...int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if capacity > 0 {
		w.body.Capacity = capacity
	}
	if len(baseCapacity) > 0 {
		w.body.BaseCapacity = baseCapacity[0]
	}
	w.body.JobBreakaway = jobBreakaway
	w.body.Notice = notice
}

func (w *lockWakes) lease(lease *wslock.Lease) {
	if lease == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if lease.Capacity > 0 {
		w.body.Capacity = lease.Capacity
	}
	w.body.Tier = lease.Tier
	if lease.BaseSlots < lease.Capacity {
		w.body.BaseCapacity = lease.BaseSlots
	}
	w.body.Slot = lease.Slot
	w.body.Slots = append([]int(nil), lease.Slots...)
	w.body.Exclusive = lease.Exclusive
	if lease.Priority != "" {
		w.body.Priority = lease.Priority
	}
}

// Remote lanes and holder remain raw worker JSON; the controller never
// interprets target-host identities or rewrites the snapshot's shape.
func (w *lockWakes) remote(event string, m wslockremote.Control) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if m.Lane != "" {
		w.body.Lane = m.Lane
	}
	if m.RequestedLane != "" {
		w.body.RequestedLane = m.RequestedLane
	}
	// Resolution happens once per attempt, so the flag is sticky: controller-made
	// cancel controls (zero Control) must not clear it.
	if m.LaneFallback {
		w.body.LaneFallback = true
	}
	if m.Tier != "" {
		w.body.Tier = m.Tier
	}
	if m.BaseCapacity > 0 {
		w.body.BaseCapacity = m.BaseCapacity
	}
	if m.Capacity > 0 {
		w.body.Capacity = m.Capacity
	}
	if len(m.Slots) > 0 {
		w.body.Slot = m.Slot
		w.body.Slots = append([]int(nil), m.Slots...)
	}
	if m.Exclusive {
		w.body.Exclusive = true
	}
	if m.Priority != "" {
		w.body.Priority = m.Priority
	}
	if m.JobBreakaway {
		w.body.JobBreakaway = true
	}
	if m.GuardReason != "" {
		w.body.GuardReason = m.GuardReason
	}
	if m.GuardProcess != "" {
		w.body.GuardProcess = m.GuardProcess
	}
	// Keep the latest snapshot when later transitions omit it.
	var last struct {
		QueueID       string                               `json:"queue_id,omitempty"`
		CapacityKnown bool                                 `json:"capacity_known,omitempty"`
		DeclaredLanes map[string]wslockremote.DeclaredLane `json:"declared_lanes,omitempty"`
		Profile       string                               `json:"profile"`
		State         string                               `json:"state"`
		Position      int                                  `json:"position"`
		Holder        json.RawMessage                      `json:"holder"`
		Lanes         json.RawMessage                      `json:"lanes"`

		Lane                string `json:"lane,omitempty"`
		RequestedLane       string `json:"requested_lane,omitempty"`
		LaneFallback        bool   `json:"lane_fallback,omitempty"`
		Tier                string `json:"tier,omitempty"`
		BaseCapacity        int    `json:"base_capacity,omitempty"`
		Capacity            int    `json:"capacity,omitempty"`
		Slot                int    `json:"slot,omitempty"`
		Slots               []int  `json:"slots,omitempty"`
		Exclusive           bool   `json:"exclusive,omitempty"`
		Priority            string `json:"priority,omitempty"`
		JobBreakaway        bool   `json:"job_breakaway,omitempty"`
		CleanupAcknowledged bool   `json:"cleanup_acknowledged,omitempty"`
		Code                any    `json:"code"`
		GuardReason         string `json:"guard_reason,omitempty"`
		GuardProcess        string `json:"guard_process,omitempty"`
	}
	_ = json.Unmarshal(w.body.Remote, &last)
	if m.QueueID != "" && m.QueueID != last.QueueID {
		last.DeclaredLanes = nil
		last.CapacityKnown = false
	}
	if m.QueueID != "" || len(m.DeclaredLanes) > 0 {
		last.QueueID = m.QueueID
	}
	if len(m.DeclaredLanes) > 0 {
		last.CapacityKnown = m.CapacityKnown
	}
	if m.Lane != "" {
		last.Lane = m.Lane
	}
	if m.RequestedLane != "" {
		last.RequestedLane = m.RequestedLane
	}
	if m.LaneFallback {
		last.LaneFallback = true
	}
	if len(m.DeclaredLanes) > 0 {
		last.DeclaredLanes = wslock.CloneDeclaredLanes(m.DeclaredLanes)
	}
	if m.Tier != "" {
		last.Tier = m.Tier
	}
	if m.BaseCapacity > 0 {
		last.BaseCapacity = m.BaseCapacity
	}
	last.CleanupAcknowledged = m.Type == wslockremote.ControlExit
	last.Profile, last.State, last.Position, last.Code = w.body.Profile, m.State, m.Position, m.Code
	if m.Holder != nil {
		last.Holder = m.Holder
	}
	if m.Lanes != nil {
		last.Lanes = m.Lanes
	}
	if m.Capacity > 0 {
		last.Capacity = m.Capacity
	}
	if len(m.Slots) > 0 {
		last.Slot = m.Slot
		last.Slots = append([]int(nil), m.Slots...)
	}
	if m.Exclusive {
		last.Exclusive = true
	}
	if m.Priority != "" {
		last.Priority = m.Priority
	}
	if m.JobBreakaway {
		last.JobBreakaway = true
	}
	if m.GuardReason != "" {
		last.GuardReason = m.GuardReason
	}
	if m.GuardProcess != "" {
		last.GuardProcess = m.GuardProcess
	}
	raw, err := json.Marshal(last)
	if err != nil {
		return
	}
	w.body.Remote = raw
	w.publishLocked(event)
}

func (w *lockWakes) close() {
	w.mu.Lock()
	w.closed = true
	pendingProof := w.terminalProof
	select {
	case w.changed <- struct{}{}:
	default:
	}
	w.mu.Unlock()
	if pendingProof && w.done != nil {
		// A terminal remote proof is the controller's last chance to record
		// cleanup durability. The pump owns its bounded retry budget (each
		// attempt context-bounded, attempts capped), so waiting for the pump
		// here cannot hang on the transport and must not cancel delivery at
		// the ordinary timer below. Local and non-proof wakes keep the timer.
		<-w.done
		w.cancel()
		return
	}
	timer := time.NewTimer(800 * time.Millisecond)
	defer timer.Stop()
	defer w.cancel()
	select {
	case <-w.done:
	case <-timer.C:
	}
}

// remoteNeverStarted is emitted only by a controller that sent no start frame.
func (w *lockWakes) remoteNeverStarted(event string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body.Remote = json.RawMessage(`{"cleanup_state":"never_started"}`)
	w.publishLocked(event)
}
