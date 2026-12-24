package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The worker supervisor watches a long-running spawned worker turn and,
// through a two-stage EphemeralPool funnel, alerts the worker's parent when
// the turn looks stuck or is wasting its budget. A clock-only
// gate decides when a check runs; Stage 1 (triage) answers OK or WATCH, and
// only a WATCH escalates at once to Stage 2 (alert), the sole stage whose
// INTERVENE sends anything. Checks are daemon-internal one-shot calls, never
// child agents, and the alert goes to the parent only: the worker's own inbox
// and process are never touched.

// Fixed supervisor clock and stage constants. Only the alert cooldown and
// the per-turn alert cap are tunable (SupervisorPolicy).
const (
	supervisorTick           = 5 * time.Minute
	supervisorTurnThreshold  = 10 * time.Minute
	supervisorCheckSpacing   = 15 * time.Minute
	supervisorRetryBackoff   = time.Minute
	supervisorTriageTimeout  = 60 * time.Second
	supervisorAlertTimeout   = 120 * time.Second
	supervisorDiffTimeout    = 10 * time.Second
	supervisorDiffCap        = 4 << 10
	supervisorRingTail       = 20
	supervisorBriefCap       = 1200
	supervisorArgsCap        = 240
	supervisorReasonCap      = 600
	supervisorUntrackedMax   = 20
	supervisorExecJobsMax    = 10
	supervisorMaxConcurrency = 4

	// DefaultSupervisorCooldown spaces a worker's alerts; it survives turns.
	DefaultSupervisorCooldown = wsconfig.DefaultWorkerSupervisorCooldownMinutes * time.Minute
	// DefaultSupervisorAlertCap caps the alerts sent within one worker turn.
	DefaultSupervisorAlertCap = wsconfig.DefaultWorkerSupervisorAlertCap

	// SupervisorTriageRole and SupervisorAlertRole are the packaged
	// agent.tier_routing roles (and rsrc resources) of the two stages.
	SupervisorTriageRole = "worker-supervisor-triage"
	SupervisorAlertRole  = "worker-supervisor-alert"
)

// Stage verdicts.
const (
	supervisorOK        = "OK"
	supervisorWatch     = "WATCH"
	supervisorIntervene = "INTERVENE"
)

// supervisorFooter is the static lesson hint every alert ends with.
const supervisorFooter = "If this pattern recurs, consider recording the briefing lesson with agenda.set at your discretion."

// SupervisorPool is the slice of EphemeralPool the supervisor calls.
type SupervisorPool interface {
	Execute(ctx context.Context, req EphemeralRequest) (string, error)
	SupportsHarness(harness string) bool
}

// SupervisorStage is one stage's packaged role: its routing role and default
// size, its system prompt, and the JSON schema its reply must satisfy.
type SupervisorStage struct {
	Role         string
	Size         string
	SystemPrompt string
	Schema       json.RawMessage
}

// SupervisorStages are the triage (Stage 1) and alert (Stage 2) roles.
type SupervisorStages struct {
	Triage SupervisorStage
	Alert  SupervisorStage
}

// SupervisorPolicy is the enablement and guardrails for one worker. Zero
// Cooldown or AlertCap takes the package default.
type SupervisorPolicy struct {
	Enabled  bool
	Cooldown time.Duration
	AlertCap int
}

func (p SupervisorPolicy) withDefaults() SupervisorPolicy {
	if p.Cooldown <= 0 {
		p.Cooldown = DefaultSupervisorCooldown
	}
	if p.AlertCap <= 0 {
		p.AlertCap = DefaultSupervisorAlertCap
	}
	return p
}

// SupervisorWiring is what the daemon hands the runner before Start. A
// runner missing any of the three runs no supervisor.
type SupervisorWiring struct {
	Pool SupervisorPool
	// Policy reports whether a worker on harness is watched and with which
	// guardrails, read through a resolver over the worker's session and
	// project config; nil disables. ConfigSupervisorPolicy reads the
	// agent.worker_supervisor keys.
	Policy func(resolver *wsconfig.Resolver, harness string, rec Record) SupervisorPolicy
	// ParentHarness looks up an external lead in the daemon session index.
	// It must read memory only; nil leaves the worker harness as fallback.
	ParentHarness func(replyID string) string
	// Stages loads the two packaged stage roles.
	Stages func() (SupervisorStages, error)
}

// ConfigSupervisorPolicy is the daemon's Policy: agent.worker_supervisor for
// the worker's harness bucket (then .all, then the bare key; builtin off),
// with the cooldown and alert cap keys as guardrails.
func ConfigSupervisorPolicy(resolver *wsconfig.Resolver, harness string, rec Record) SupervisorPolicy {
	cfg := wsconfig.ResolveWorkerSupervisor(resolver, rec.WSKey, harness)
	return SupervisorPolicy{
		Enabled:  cfg.Enabled,
		Cooldown: time.Duration(cfg.CooldownMinutes) * time.Minute,
		AlertCap: cfg.AlertCap,
	}
}

func (w SupervisorWiring) ready() bool {
	return w.Pool != nil && w.Policy != nil && w.Stages != nil
}

// SetSupervisor gives the runner its worker supervisor wiring. The daemon
// sets it before Start; the loop starts only with a complete wiring.
func (r *Runner) SetSupervisor(w SupervisorWiring) {
	r.mu.Lock()
	r.supervisor = w
	r.mu.Unlock()
}

func (r *Runner) supervisorWiring() SupervisorWiring {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.supervisor
}

// supervisorState is one conversation's supervisor bookkeeping, under c.mu.
// turn is the TurnStartedAt the check/retry/alert fields belong to;
// cooldownUntil belongs to the conversation and survives turns.
type supervisorState struct {
	turn          int64
	lastCheck     time.Time
	retryAfter    time.Time
	retryBackoff  time.Duration
	alerts        int
	watch         bool
	inFlight      bool
	cooldownUntil time.Time
}

// startSupervisor runs the clock-check loop when the wiring is complete.
func (r *Runner) startSupervisor() {
	if !r.supervisorWiring().ready() {
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		ticker := time.NewTicker(supervisorTick)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				r.superviseTick(r.opts.Now())
			case <-r.quit:
				return
			}
		}
	}()
}

// superviseTick starts one bounded batch, serial within each stage's slot key.
// The batch owns dispatch across ticks until both stages' queues drain.
func (r *Runner) superviseTick(now time.Time) *sync.WaitGroup {
	var wg sync.WaitGroup
	w := r.supervisorWiring()
	if !w.ready() {
		return &wg
	}
	r.mu.Lock()
	if r.closing || r.supervisorRunning {
		r.mu.Unlock()
		return &wg
	}
	r.supervisorRunning = true
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.wg.Add(1)
	r.mu.Unlock()
	wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer wg.Done()
		defer func() {
			r.mu.Lock()
			r.supervisorRunning = false
			r.mu.Unlock()
		}()
		var candidates []supervisorCandidate
		for _, c := range convs {
			select {
			case <-r.quit:
				return
			default:
			}
			rec, ok := c.superviseCandidate(now)
			if !ok {
				continue
			}
			resolver := c.rolloutResolver(rec)
			pol := w.Policy(&resolver, rec.Backend, rec)
			if pol.Enabled {
				candidates = append(candidates, supervisorCandidate{c: c, rec: rec, pol: pol.withDefaults()})
			}
		}
		if len(candidates) == 0 {
			return
		}
		stages, err := w.Stages()
		if err != nil {
			for _, candidate := range candidates {
				if turn, ok := candidate.c.superviseGate(r.supervisorGateNow(now), candidate.pol); ok {
					r.logSupervisor(candidate.rec, "stage roles unavailable: %v", err)
					candidate.c.superviseTriageFinished(turn, r.opts.Now(), false)
					candidate.c.superviseFinished(turn, false)
				}
			}
			return
		}
		queues := make(map[ephemeralSlotKey][]supervisorCandidate)
		for _, candidate := range candidates {
			candidate.cfg = r.supervisorConfig(candidate.rec)
			candidate.caller = r.supervisorCallerHarness(candidate.rec, w)
			candidate.spec, candidate.tier, err = r.supervisorTarget(candidate.cfg, w.Pool, stages.Triage,
				r.supervisorTierContext(candidate.rec.ReplyID, candidate.caller))
			if err != nil {
				if turn, ok := candidate.c.superviseGate(r.supervisorGateNow(now), candidate.pol); ok {
					r.logSupervisor(candidate.rec, "triage check failed: %v", err)
					candidate.c.superviseTriageFinished(turn, r.opts.Now(), false)
					candidate.c.superviseFinished(turn, false)
				}
				continue
			}
			key := slotKeyFor(candidate.spec)
			queues[key] = append(queues[key], candidate)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-r.quit:
				cancel()
			case <-ctx.Done():
			}
		}()
		batch := supervisorBatch{r: r, w: w, stages: stages, ctx: ctx,
			sem:    make(chan struct{}, supervisorMaxConcurrency),
			alerts: make(map[ephemeralSlotKey][]supervisorAlertJob)}
		for _, queue := range queues {
			batch.wg.Add(1)
			go func() {
				defer batch.wg.Done()
				for _, candidate := range queue {
					if !batch.acquire() {
						return
					}
					turn, ok := candidate.c.superviseGate(r.supervisorGateNow(now), candidate.pol)
					if !ok {
						<-batch.sem
						continue
					}
					batch.triage(candidate, turn)
				}
			}()
		}
		batch.wg.Wait()
	}()
	return &wg
}

// superviseCandidate copies the record of a conversation the supervisor
// may watch: an open spawned worker (a recorded parent, not a lead) in a
// running turn past the threshold, with no check in flight and its check or
// retry deadline reached. Only such a worker costs a Policy read.
func (c *conv) superviseCandidate(now time.Time) (Record, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	turn := c.rec.TurnStartedAt
	if c.silent != nil || c.closed || !c.turn || c.rec.Parent == nil || c.rec.Lead || turn == 0 || c.sup.inFlight {
		return Record{}, false
	}
	if now.Sub(time.UnixMilli(turn)) <= supervisorTurnThreshold {
		return Record{}, false
	}
	if c.sup.turn == turn && !c.sup.checkDue(now) {
		return Record{}, false
	}
	return c.rec, true
}

// superviseGate is the pure clock gate: the turn passed the threshold and
// its check/retry deadline, and no cooldown or cap rules out an alert.
// Passing marks a check in flight.
func (c *conv) superviseGate(now time.Time, pol SupervisorPolicy) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	turn := c.rec.TurnStartedAt
	if c.closed || !c.turn || turn == 0 || c.sup.inFlight {
		return 0, false
	}
	if c.sup.turn != turn {
		c.sup.turn, c.sup.lastCheck, c.sup.alerts, c.sup.watch = turn, time.Time{}, 0, false
		c.sup.retryAfter, c.sup.retryBackoff = time.Time{}, 0
	}
	if now.Sub(time.UnixMilli(turn)) <= supervisorTurnThreshold {
		return 0, false
	}
	if !c.sup.checkDue(now) {
		return 0, false
	}
	if now.Before(c.sup.cooldownUntil) || c.sup.alerts >= pol.AlertCap {
		return 0, false
	}
	c.sup.inFlight = true
	return turn, true
}

func (s *supervisorState) checkDue(now time.Time) bool {
	if !s.retryAfter.IsZero() {
		return !now.Before(s.retryAfter)
	}
	return s.lastCheck.IsZero() || now.Sub(s.lastCheck) >= supervisorCheckSpacing
}

// Stage 1 completion, rather than admission, starts the healthy cooldown.
// Transient errors get bounded exponential retry; success clears that history.
func (c *conv) superviseTriageFinished(turn int64, now time.Time, success bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sup.turn != turn {
		return
	}
	if success {
		c.sup.lastCheck = now
		c.sup.retryAfter, c.sup.retryBackoff = time.Time{}, 0
		return
	}
	backoff := c.sup.retryBackoff * 2
	if backoff == 0 {
		backoff = supervisorRetryBackoff
	}
	c.sup.retryBackoff = min(backoff, supervisorCheckSpacing)
	c.sup.retryAfter = now.Add(c.sup.retryBackoff)
}

// supervisorConfig is the runner config read for rec's project.
func (r *Runner) supervisorConfig(rec Record) wsconfig.Options {
	cfg := r.opts.Config
	cfg.RepoRoot = rec.Root
	if roots, ok := r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
		if root, found := roots.Root(rec.WSKey); found {
			cfg.RepoRoot = root
		}
	}
	return cfg
}

// supervisorGateNow refreshes admission after queue wait while retaining a
// synthetic future tick if the runner clock has not caught up to it.
func (r *Runner) supervisorGateNow(tick time.Time) time.Time {
	now := r.opts.Now()
	if tick.After(now) {
		return tick
	}
	return now
}

type supervisorCandidate struct {
	c      *conv
	rec    Record
	pol    SupervisorPolicy
	cfg    wsconfig.Options
	caller string
	spec   AcquireSpec
	tier   string
}

// supervisorSnapshot is a check's in-memory view of the worker turn.
type supervisorSnapshot struct {
	rec       Record
	gap       *wslive.ToolSummary
	telemetry wslive.TurnTelemetry
	authority PermissionLevel
	execJobs  []supervisorExecJob
	ringDir   string
	cwd       string
}

type supervisorExecJob struct {
	id        string
	command   string
	startedAt int64
}

type supervisorAlertJob struct {
	c      *conv
	snap   supervisorSnapshot
	pol    SupervisorPolicy
	turn   int64
	spec   AcquireSpec
	tier   string
	prompt string
}

// Stage 2 queues evaluate the Stage 1 snapshot captured before queue wait.
// The settled-turn check still drops alerts whose turn ended while queued.
type supervisorBatch struct {
	r      *Runner
	w      SupervisorWiring
	stages SupervisorStages
	ctx    context.Context
	sem    chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	alerts map[ephemeralSlotKey][]supervisorAlertJob
}

func (b *supervisorBatch) acquire() bool {
	select {
	case b.sem <- struct{}{}:
		// A ready semaphore must not win a select against an already closed quit.
		select {
		case <-b.r.quit:
			<-b.sem
			return false
		default:
			return true
		}
	case <-b.r.quit:
		return false
	}
}

func (c *conv) superviseFinished(turn int64, alerted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sup.inFlight = false
	if !alerted && c.sup.turn == turn {
		c.sup.watch = false
	}
}

func (b *supervisorBatch) triage(candidate supervisorCandidate, turn int64) {
	r, c := b.r, candidate.c
	ownsToken, handedOff, succeeded := true, false, false
	defer func() {
		if ownsToken {
			<-b.sem
		}
		if !succeeded {
			c.superviseTriageFinished(turn, r.opts.Now(), false)
		}
		if !handedOff {
			c.superviseFinished(turn, false)
		}
	}()
	snap, ok := c.superviseSnapshot(turn)
	if !ok {
		return
	}
	prompt := r.supervisorPrompt(b.ctx, snap)
	triage, err := executeSupervisorStage(b.ctx, b.w.Pool, candidate.spec, candidate.tier, b.stages.Triage,
		"supervisor-stage1", snap.rec.ReplyID, prompt, supervisorTriageTimeout)
	if err != nil {
		r.logSupervisor(snap.rec, "triage check failed: %v", err)
		return
	}
	succeeded = true
	c.superviseTriageFinished(turn, r.opts.Now(), true)
	if triage.Verdict != supervisorWatch {
		return
	}
	c.mu.Lock()
	if c.sup.turn == turn {
		c.sup.watch = true
	}
	c.mu.Unlock()
	<-b.sem
	ownsToken = false

	select {
	case <-r.quit:
		return
	default:
	}
	spec, tier, err := r.supervisorTarget(candidate.cfg, b.w.Pool, b.stages.Alert,
		r.supervisorTierContext(snap.rec.ReplyID, candidate.caller))
	if err != nil {
		r.logSupervisor(snap.rec, "alert check failed: %v", err)
		return
	}
	job := supervisorAlertJob{c: c, snap: snap, pol: candidate.pol, turn: turn, spec: spec, tier: tier,
		prompt: prompt + "\n\n## Triage note\n" + clipRunes(triage.Reason, supervisorReasonCap)}
	b.enqueue(job)
	handedOff = true
}

func (b *supervisorBatch) enqueue(job supervisorAlertJob) {
	key := slotKeyFor(job.spec)
	b.mu.Lock()
	defer b.mu.Unlock()
	_, draining := b.alerts[key]
	b.alerts[key] = append(b.alerts[key], job)
	if !draining {
		// The Stage 1 producer remains registered until after this Add, so
		// Wait cannot see zero while another drain is being registered.
		b.wg.Add(1)
		go b.drainAlerts(key)
	}
}

func (b *supervisorBatch) drainAlerts(key ephemeralSlotKey) {
	defer b.wg.Done()
	for {
		b.mu.Lock()
		queue := b.alerts[key]
		if len(queue) == 0 {
			delete(b.alerts, key)
			b.mu.Unlock()
			return
		}
		job := queue[0]
		queue[0] = supervisorAlertJob{}
		b.alerts[key] = queue[1:]
		b.mu.Unlock()
		if !b.acquire() {
			// Keep popping after quit: every queued hand-off owns inFlight.
			job.c.superviseFinished(job.turn, false)
			continue
		}
		b.alert(job)
		<-b.sem
	}
}

func (b *supervisorBatch) alert(job supervisorAlertJob) {
	r, c := b.r, job.c
	alerted := false
	defer func() { c.superviseFinished(job.turn, alerted) }()
	verdict, err := executeSupervisorStage(b.ctx, b.w.Pool, job.spec, job.tier, b.stages.Alert,
		"supervisor-stage2", job.snap.rec.ReplyID, job.prompt, supervisorAlertTimeout)
	if err != nil {
		r.logSupervisor(job.snap.rec, "alert check failed: %v", err)
		return
	}
	if verdict.Verdict != supervisorIntervene {
		return
	}
	now := r.opts.Now()
	c.mu.Lock()
	current := !c.closed && c.turn && c.rec.TurnStartedAt == job.turn && c.sup.turn == job.turn
	if current {
		c.sup.alerts++
		c.sup.cooldownUntil = now.Add(job.pol.Cooldown)
		c.sup.watch = false
		alerted = true
	}
	c.mu.Unlock()
	if !current {
		r.logSupervisor(job.snap.rec, "dropped an alert for a turn that has settled")
		return
	}
	r.deliverSupervisorAlert(*job.snap.rec.Parent, supervisorAlertText(job.snap.rec, now.Sub(time.UnixMilli(job.turn)), verdict.Evidence))
}

// superviseSnapshot copies the worker's record and in-flight tool calls in its loop
// under inputMu -> mu; false when the turn it was gated for has settled.
func (c *conv) superviseSnapshot(turn int64) (supervisorSnapshot, bool) {
	var snap supervisorSnapshot
	var dir string
	var fallbackAuthority PermissionLevel
	valid := false
	c.do(func() {
		c.inputMu.Lock()
		defer c.inputMu.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed || !c.turn || c.rec.TurnStartedAt != turn || c.rec.Parent == nil {
			return
		}
		snap.rec = c.rec
		dir = c.dir
		if c.rec.ResolvedDefinition != nil {
			fallbackAuthority = legacyWorkerPermission(*c.rec.ResolvedDefinition)
		}
		parent := *c.rec.Parent
		snap.rec.Parent = &parent
		if c.live != nil {
			if c.live.st != nil {
				snap.gap = c.live.st.ToolGap()
				snap.telemetry = c.live.st.TurnTelemetry()
			}
			snap.ringDir = wslive.RingDir(c.live.dir)
		}
		snap.cwd = c.canonCwd
		if snap.cwd == "" {
			snap.cwd = c.canonRoot
		}
		valid = true
	})
	if valid {
		level, explicit, err := c.r.residentPermissionSelection(snap.rec.ReplyID, dir)
		snap.authority = fallbackAuthority
		if err == nil && explicit && level != "" {
			snap.authority = level
		}
		if jobs, ok := c.r.execJobs().(compactionExecLister); ok {
			views, _ := jobs.List(snap.rec.ReplyID)
			for _, job := range views {
				if job.Terminal() {
					continue
				}
				command := strings.TrimSpace(job.Command)
				if command == "" {
					command = strings.Join(job.Argv, " ")
				}
				snap.execJobs = append(snap.execJobs, supervisorExecJob{id: job.ID, command: command, startedAt: job.StartedAt})
				if len(snap.execJobs) == supervisorExecJobsMax {
					break
				}
			}
		}
	}
	return snap, valid
}

// supervisorCallerHarness keeps Caller relative to the parent that delegated
// the work. Both hosted records and the external session index are in memory.
func (r *Runner) supervisorCallerHarness(rec Record, w SupervisorWiring) string {
	if rec.Parent != nil {
		harness := ""
		if parent, ok := r.RecordByReplyID(rec.Parent.ReplyID); ok {
			harness = parent.Backend
		} else if w.ParentHarness != nil {
			harness = w.ParentHarness(rec.Parent.ReplyID)
		}
		if harness = strings.TrimSpace(harness); harness != "" {
			return harness
		}
	}
	return rec.Backend
}

// supervisorReply is a stage's validated JSON reply.
type supervisorReply struct {
	Verdict  string `json:"verdict"`
	Reason   string `json:"reason"`
	Evidence string `json:"evidence"`
}

// supervisorStage resolves stage's routed target, refuses a target harness
// whose registration rules out automated supervisor calls, and runs one
// schema-checked one-shot call.
func (r *Runner) supervisorStage(ctx context.Context, pool SupervisorPool, cfg wsconfig.Options, stage SupervisorStage, role, sessionReplyID, caller, prompt string, timeout time.Duration) (supervisorReply, error) {
	spec, routedTier, err := r.supervisorTarget(cfg, pool, stage, r.supervisorTierContext(sessionReplyID, caller))
	if err != nil {
		return supervisorReply{}, err
	}
	return executeSupervisorStage(ctx, pool, spec, routedTier, stage, role, sessionReplyID, prompt, timeout)
}

// executeSupervisorStage consumes a target resolved once before slot admission.
func executeSupervisorStage(ctx context.Context, pool SupervisorPool, spec AcquireSpec, routedTier string, stage SupervisorStage, role, sessionReplyID, prompt string, timeout time.Duration) (supervisorReply, error) {
	raw, err := pool.Execute(ctx, EphemeralRequest{
		Acquire:        spec,
		Prompt:         prompt,
		ResponseSchema: stage.Schema,
		Timeout:        timeout,
		Attribution: EphemeralAttribution{
			Role:    role,
			Tier:    routedTier,
			Session: sessionReplyID,
		},
	})
	if err != nil {
		return supervisorReply{}, err
	}
	var reply supervisorReply
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		return supervisorReply{}, fmt.Errorf("%w: %v", ErrInvalidJSONResponse, err)
	}
	return reply, nil
}

// supervisorTierContext is the bundle-first context a supervised session's
// stage roles resolve in: caller is supervisorCallerHarness, and the
// session's own launch bundle pairs only when its record's backend is
// caller (Runner.LaunchTierBundle), so a child watched on its parent's
// harness resolves @caller harness-only. The root lead side is live-first.
func (r *Runner) supervisorTierContext(sessionReplyID, caller string) wsconfig.TierContext {
	return r.TierContext(AgentCaller{Parent: ParentRef{ReplyID: sessionReplyID}, Harness: caller})
}

// supervisorTarget is a stage's acquire spec and routed tier label through the
// runner's routing graph in tierCtx (bundle-first, as config.resolve_agent
// previews it), as companion tiers resolve.
func (r *Runner) supervisorTarget(cfg wsconfig.Options, pool SupervisorPool, stage SupervisorStage, tierCtx wsconfig.TierContext) (AcquireSpec, string, error) {
	if stage.Role == "" {
		return AcquireSpec{}, "", errors.New("stage role is not declared")
	}
	size := wsconfig.NormalizedTier(stage.Size)
	if size == "" {
		size = "small"
	}
	graph, err := r.tierGraph(AgentCaller{Config: cfg})
	if err != nil {
		return AcquireSpec{}, "", err
	}
	routed, err := graph.ResolveIn(stage.Role+":"+size, tierCtx)
	if err != nil {
		return AcquireSpec{}, "", err
	}
	harness := TierRuntimeHarness(routed.Harness)
	if harness == "" {
		return AcquireSpec{}, "", fmt.Errorf("%s resolves to no harness", stage.Role)
	}
	resolver := NewTierBindingResolver(cfg, r.opts.Backends)
	if err := resolver.CheckHarness(harness); err != nil {
		return AcquireSpec{}, "", fmt.Errorf("%s: %w", stage.Role, err)
	}
	if supervisorIneligible(r.opts.Backends, harness) {
		return AcquireSpec{}, "", fmt.Errorf("%s resolves to %s, which is excluded from automated supervisor calls", stage.Role, harness)
	}
	if !pool.SupportsHarness(harness) {
		return AcquireSpec{}, "", fmt.Errorf("%s resolves to %s, which the ephemeral pool cannot run", stage.Role, harness)
	}
	binding, err := resolver.Routed(routed)
	if err != nil {
		return AcquireSpec{}, "", err
	}
	if why := r.workerProviderGap(harness, binding.Provider); why != "" {
		return AcquireSpec{}, "", errors.New(why)
	}
	routedTier := strings.TrimSpace(routed.Bundle)
	if routedTier == "" {
		routedTier = strings.TrimSpace(routed.Size)
	}
	if routedTier == "" {
		routedTier = size
	}
	return AcquireSpec{Harness: harness, Model: binding.Model, Effort: binding.Effort, Provider: binding.Provider,
		Mode: PureOneShot, SystemPrompt: stage.SystemPrompt}, routedTier, nil
}

// deliverSupervisorAlert routes an alert by the parent's kind: a hosted
// conversation parent's loop takes it as a steer, an external lead gets it
// through Options.SupervisorAlert. It is never a child report.
func (r *Runner) deliverSupervisorAlert(parent ParentRef, text string) {
	if parent.Kind == ParentConversation {
		t := r.convKnown(parent.ReplyID)
		for retries := 0; t != nil; retries++ {
			select {
			case <-r.quit:
				return
			default:
			}
			r.atParkBoundary("supervisor", t)
			delivered := false
			ran := t.do(func() {
				if !t.closedMirror.Load() && !t.quitting {
					t.takeSteer(text, 0)
					delivered = true
				}
			})
			if delivered {
				return
			}
			if !ran && t.isParkedOut() {
				t = r.retryUnpark(parent.ReplyID, retries)
				continue
			}
			break
		}
		fmt.Fprintf(r.opts.Log, "supervisor: parent %s is gone; dropped an alert\n", parent.ReplyID)
		return
	}
	if post := r.opts.SupervisorAlert; post != nil {
		post(parent, text)
		return
	}
	fmt.Fprintf(r.opts.Log, "supervisor: no alert route for parent %s; dropped: %s\n", parent.ReplyID, oneLine(text))
}

// supervisorAlertText is the parent's alert about worker rec.
func supervisorAlertText(rec Record, elapsed time.Duration, evidence string) string {
	var b strings.Builder
	name := rec.Label
	if name == "" {
		name = rec.ReplyID
	}
	fmt.Fprintf(&b, "Supervisor alert: worker %q (id:%s, %s) has been in its current turn for %s and may be stuck or wasting turn budget.\n",
		name, rec.ReplyID, rec.Backend, formatSupervisorElapsed(elapsed))
	if evidence = strings.TrimSpace(evidence); evidence != "" {
		fmt.Fprintf(&b, "Evidence: %s\n", clipRunes(evidence, supervisorBriefCap))
	}
	b.WriteString("Nothing was sent to the worker. Decide whether to ignore this, steer it with mailbox.send, or interrupt it with agent.interrupt.\nIn Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool.\n")
	b.WriteString(supervisorFooter)
	return b.String()
}

func (r *Runner) logSupervisor(rec Record, format string, args ...any) {
	fmt.Fprintf(r.opts.Log, "supervisor: worker %s: %s\n", rec.ReplyID, fmt.Sprintf(format, args...))
}

// supervisorPrompt is the bounded worker-turn context both stages read.
func (r *Runner) supervisorPrompt(ctx context.Context, snap supervisorSnapshot) string {
	rec := snap.rec
	start := time.UnixMilli(rec.TurnStartedAt)
	elapsed := r.opts.Now().Sub(start)
	var b strings.Builder
	fmt.Fprintf(&b, "## Worker\nlabel: %s\nharness: %s\n", rec.Label, rec.Backend)
	if snap.authority != "" {
		fmt.Fprintf(&b, "authority: %s\n", snap.authority)
	}
	fmt.Fprintf(&b, "turn elapsed: %s\n", formatSupervisorElapsed(elapsed))
	t := snap.telemetry
	if t.HasContextTokens {
		if t.ContextWindow > 0 {
			fmt.Fprintf(&b, "context: %d/%d (%.1f%%)", t.ContextTokens, t.ContextWindow, t.ContextPercent)
		} else {
			fmt.Fprintf(&b, "context: %d tokens", t.ContextTokens)
		}
		if t.TurnAddedTokens > 0 {
			fmt.Fprintf(&b, " (+%d this turn)", t.TurnAddedTokens)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "turn tools: %d batches, %d calls (%d failed)\n", t.ToolBatches, t.ToolCallsDone+t.ToolCallsFailed, t.ToolCallsFailed)
	fmt.Fprintf(&b, "\n## Initial brief\n%s\n", clipRunes(strings.TrimSpace(rec.InitialPrompt), supervisorBriefCap))
	if latest := strings.TrimSpace(rec.LatestInstruction); latest != "" && latest != strings.TrimSpace(rec.InitialPrompt) {
		fmt.Fprintf(&b, "\n## Latest instruction\n%s\n", clipRunes(latest, supervisorBriefCap))
	}
	diff := ""
	if probe := r.supervisorDiff; probe != nil {
		diff = probe(ctx, snap.cwd)
	} else {
		diff = defaultSupervisorDiff(ctx, snap.cwd)
	}
	hasDiff := strings.TrimSpace(diff) != ""
	if diff = strings.TrimSpace(diff); diff == "" {
		diff = "(no uncommitted changes, or unavailable)"
	}
	fmt.Fprintf(&b, "\n## Working tree (git diff --stat)\n%s\n", diff)
	if snap.authority != PermissionReadOnly {
		probe := r.supervisorUntracked
		if probe == nil {
			probe = defaultSupervisorUntracked
		}
		untracked := strings.TrimSpace(probe(ctx, snap.cwd))
		if untracked != "" {
			fmt.Fprintf(&b, "\n## Untracked files\n%s\n", untracked)
		}
		if !hasDiff && untracked == "" {
			commits := r.supervisorCommits
			if commits == nil {
				commits = defaultSupervisorCommits
			}
			if text := strings.TrimSpace(commits(ctx, snap.cwd, rec.TurnStartedAt/1000)); text != "" {
				fmt.Fprintf(&b, "\n## Commits this turn\n%s\n", text)
			}
		}
	}
	if len(snap.execJobs) > 0 {
		b.WriteString("\n## Running background exec jobs\n")
		for _, job := range snap.execJobs {
			elapsed := "unknown"
			if job.startedAt > 0 {
				elapsed = max(time.Duration(0), r.opts.Now().Sub(time.UnixMilli(job.startedAt)).Round(time.Second)).String()
			}
			fmt.Fprintf(&b, "- %s (%s): %s\n", job.id, elapsed, clipRunes(oneLine(job.command), supervisorArgsCap))
		}
	}
	var latestMail *wslive.RingRecord
	if snap.ringDir != "" {
		if tail, mail, ok := wslive.ReadPinnedRingTailWithLatestMail(snap.ringDir, supervisorRingTail); ok {
			writeSupervisorTimeline(&b, tail, start)
			latestMail = mail
		}
	}
	if snap.gap != nil && snap.gap.Calls > 0 {
		b.WriteString("\n## Running tool calls\n")
		writeSupervisorTools(&b, *snap.gap, "", true)
	}
	if latestMail != nil {
		fmt.Fprintf(&b, "\n## Latest mail\n%s %s: %s\n", latestMail.Direction, latestMail.Peer, clipRunes(oneLine(latestMail.Title), supervisorArgsCap))
	}
	return b.String()
}

// writeSupervisorTimeline writes the turn's ring entries with offsets from
// the turn start; the latest mail is rendered after the running tool calls.
func writeSupervisorTimeline(b *strings.Builder, ring []wslive.RingRecord, start time.Time) {
	wrote := false
	for i := range ring {
		e := ring[i]
		if e.At.Before(start) {
			continue
		}
		if !wrote {
			b.WriteString("\n## Turn timeline\n")
			wrote = true
		}
		at := formatSupervisorOffset(e.At.Sub(start))
		switch e.Kind {
		case wslive.RingTools:
			if e.Tools != nil {
				writeSupervisorTools(b, *e.Tools, at, false)
			}
		case wslive.RingMail:
			fmt.Fprintf(b, "[%s] mail %s %s: %s\n", at, e.Direction, e.Peer, clipRunes(oneLine(e.Title), supervisorArgsCap))
		case wslive.RingReply, wslive.RingUser:
			fmt.Fprintf(b, "[%s] %s: %s\n", at, e.Kind, clipRunes(oneLine(e.Text), supervisorArgsCap))
		case wslive.RingCompact:
			fmt.Fprintf(b, "[%s] compaction\n", at)
		}
	}
}

// writeSupervisorTools writes a tool summary's batches: each call's name,
// argument preview, and status. Only completed batches carry a duration.
func writeSupervisorTools(b *strings.Builder, s wslive.ToolSummary, at string, running bool) {
	prefix := ""
	if at != "" {
		prefix = "[" + at + "] "
	}
	if len(s.Batches) == 0 {
		if running {
			fmt.Fprintf(b, "%stools: %d calls [running]\n", prefix, s.Calls)
			return
		}
		fmt.Fprintf(b, "%stools: %d calls, %d failed, %s\n", prefix, s.Calls, s.Failed, time.Duration(s.DurationMs)*time.Millisecond)
		return
	}
	for _, batch := range s.Batches {
		dur := (time.Duration(batch.DurationMs) * time.Millisecond).Round(time.Second)
		if len(batch.CallArgs) == 0 {
			if running {
				fmt.Fprintf(b, "%s%s (%d calls) [running]\n", prefix, strings.Join(batch.Names, ", "), batch.Calls)
				continue
			}
			fmt.Fprintf(b, "%s%s (%d calls, %d failed, %s)\n", prefix, strings.Join(batch.Names, ", "), batch.Calls, batch.Failed, dur)
			continue
		}
		for _, call := range batch.CallArgs {
			if running {
				fmt.Fprintf(b, "%s%s %s [running]\n", prefix, call.Name, clipRunes(oneLine(call.ArgsPreview), supervisorArgsCap))
				continue
			}
			status := "ok"
			if call.Failed {
				status = "failed"
			}
			fmt.Fprintf(b, "%s%s %s [%s, batch %s]\n", prefix, call.Name, clipRunes(oneLine(call.ArgsPreview), supervisorArgsCap), status, dur)
		}
	}
	if s.BatchesOmitted > 0 {
		fmt.Fprintf(b, "%s(%d more batches omitted)\n", prefix, s.BatchesOmitted)
	}
}

// defaultSupervisorDiff is the bounded `git diff --stat` of dir against
// HEAD, without taking git's optional locks; "" when it fails.
func defaultSupervisorDiff(ctx context.Context, dir string) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, supervisorDiffTimeout)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir, "diff", "--stat", "HEAD"))
	configureOneShotCmd(cmd)
	cmd.WaitDelay = time.Second
	out := &cappedBuffer{limit: supervisorDiffCap}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return ""
	}
	text := out.buf.String()
	if out.cut {
		text += "\n(diff stat truncated)"
	}
	return text
}

// defaultSupervisorUntracked bounds both captured bytes and displayed paths.
func defaultSupervisorUntracked(ctx context.Context, dir string) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, supervisorDiffTimeout)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir, "status", "--porcelain", "--untracked-files=normal"))
	configureOneShotCmd(cmd)
	cmd.WaitDelay = time.Second
	out := &cappedBuffer{limit: supervisorDiffCap}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return ""
	}
	var paths []string
	for _, line := range strings.Split(out.buf.String(), "\n") {
		if strings.HasPrefix(line, "?? ") {
			paths = append(paths, strings.TrimPrefix(line, "?? "))
		}
	}
	if len(paths) == 0 && !out.cut {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d untracked:\n", len(paths))
	for _, path := range paths[:min(len(paths), supervisorUntrackedMax)] {
		fmt.Fprintln(&b, path)
	}
	if len(paths) > supervisorUntrackedMax {
		fmt.Fprintf(&b, "... (%d more)\n", len(paths)-supervisorUntrackedMax)
	}
	if out.cut {
		b.WriteString("(untracked list truncated)\n")
	}
	return strings.TrimSpace(b.String())
}

// defaultSupervisorCommits finds progress already committed during this turn.
func defaultSupervisorCommits(ctx context.Context, dir string, turnStartSec int64) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, supervisorDiffTimeout)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir, "log", "--format=%h %s", fmt.Sprintf("--since=@%d", turnStartSec), "-n", "5"))
	configureOneShotCmd(cmd)
	cmd.WaitDelay = time.Second
	out := &cappedBuffer{limit: supervisorDiffCap}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return ""
	}
	text := out.buf.String()
	if out.cut {
		text += "\n(commit list truncated)"
	}
	return text
}

// cappedBuffer keeps the first limit bytes written and drops the rest.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
	cut   bool
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	if room := w.limit - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
			w.cut = true
		} else {
			w.buf.Write(p)
		}
	} else if len(p) > 0 {
		w.cut = true
	}
	return len(p), nil
}

func formatSupervisorElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return d.Round(time.Minute).String()
}

func formatSupervisorOffset(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int64(d / time.Second)
	return fmt.Sprintf("+%02d:%02d", secs/60, secs%60)
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
