package wsagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const (
	DefaultWebResearchSyncWindow     = 90 * time.Second
	DefaultWebResearchCeiling        = 5 * time.Minute
	DefaultWebResearchConcurrencyCap = 8
)

type WebResearchOutcome string

const (
	WebResearchOutcomeDone     WebResearchOutcome = "done"
	WebResearchOutcomePromoted WebResearchOutcome = "promoted"
)

type WebResearchRequest struct {
	Owner        string
	Caller       AgentCaller
	Prompt       string
	SystemPrompt string
	MaxUses      int
	SyncWindow   time.Duration
	Ceiling      time.Duration
	OnPromote    func(WebResearchResult) error
	// DeferPublication holds completion until the transport acknowledges the ID.
	DeferPublication bool
}

type WebResearchResult struct {
	// ReleasePublication is an idempotent acknowledgement on promoted results.
	ReleasePublication func()
	ID                 string
	Outcome            WebResearchOutcome
	Status             string
	Text               string
	Harness            string
	Model              string
}

type webResearchInterruptFence struct {
	turnGen uint64
	active  bool
}

type webResearchBudget struct {
	turnGen uint64
	used    int
}

// webResearchState owns only in-memory jobs and counters. It never registers
// helper conversations or persists a job store.
type webResearchState struct {
	mu      sync.Mutex
	jobs    map[string]*webResearchJob
	budgets map[string]webResearchBudget
	fenced  map[string]bool
	// treeFenced refcounts reversible tree-stop fences by owner,
	// independent of the close fence (fenced) above.
	treeFenced  map[string]int
	interrupted map[string]webResearchInterruptFence
	closed      bool
	changed     func()
	// Set before use in tests; production uses the defaults and Options.Timer.
	cap int
}

type webResearchJob struct {
	id, owner                                  string
	ownerGen                                   uint64
	turnGen                                    uint64
	ctx                                        context.Context
	cancel                                     context.CancelFunc
	done                                       chan struct{} // process closed and scratch/state directories removed
	noticeMu                                   sync.Mutex    // always before webResearchState.mu, never the reverse
	result                                     WebResearchResult
	err                                        error
	terminal, promoted, publishing, suppressed bool
	stopCeiling                                func()
	stopRetry                                  func()
	retryPending                               bool
	released                                   chan struct{} // completion admitted or explicitly suppressed
}

// CurrentTurnGen reads the resident owner's monotonic turn identity from memory.
// Research jobs keep their owner resident until completion admission.
func (r *Runner) CurrentTurnGen(id string) uint64 {
	if c := r.resident(id); c != nil {
		return c.turnGen.Load()
	}
	return 0
}

// SetWebResearchChanged installs the dashboard's live exec badge observer.
// The runner updates its own lifecycle counts even with no observer installed.
func (r *Runner) SetWebResearchChanged(fn func()) {
	r.webResearch.mu.Lock()
	r.webResearch.changed = fn
	r.webResearch.mu.Unlock()
}

func (r *Runner) notifyWebResearchChanged() {
	r.ExecJobsChanged()
	r.webResearch.mu.Lock()
	fn := r.webResearch.changed
	r.webResearch.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (r *Runner) webResearchRunningOwners() map[string]int {
	s := &r.webResearch
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[string]int{}
	for _, j := range s.jobs {
		counts[j.owner]++
	}
	return counts
}

// mergeWebResearchCounts takes copies: ExecJobs sources may return the same map
// for both owner views, so mutating either source would double-count research.
func (r *Runner) mergeWebResearchCounts(next, nextAgent map[string]int) (map[string]int, map[string]int) {
	next, nextAgent = maps.Clone(next), maps.Clone(nextAgent)
	if next == nil {
		next = map[string]int{}
	}
	if nextAgent == nil {
		nextAgent = map[string]int{}
	}
	for id, n := range r.webResearchRunningOwners() {
		next[id] += n
		nextAgent[id] += n
	}
	return next, nextAgent
}

func (r *Runner) RunWebResearch(ctx context.Context, drain <-chan struct{}, req WebResearchRequest) (WebResearchResult, error) {
	if req.Owner == "" || strings.TrimSpace(req.Prompt) == "" {
		return WebResearchResult{}, badRequest("web research requires an owner and a nonempty prompt")
	}
	owner, err := r.ExecOwner(req.Owner)
	if err != nil {
		return WebResearchResult{}, err
	}
	if err := ctx.Err(); err != nil {
		select {
		case <-drain:
		default:
			return WebResearchResult{}, err
		}
	}
	maxUses := req.MaxUses
	if maxUses <= 0 {
		maxUses = 2
	}
	s := &r.webResearch
	s.mu.Lock()
	if s.closed || s.fenced[req.Owner] || s.treeFenced[req.Owner] > 0 {
		s.mu.Unlock()
		return WebResearchResult{}, badRequest("web research owner is closing; start a new open turn before retrying")
	}
	// Read under the admission lock: concurrent calls cannot restore an older
	// generation's budget after a newer turn has already charged its first use.
	gen := r.CurrentTurnGen(req.Owner)
	if fence := s.interrupted[req.Owner]; fence.active {
		if gen <= fence.turnGen {
			s.mu.Unlock()
			return WebResearchResult{}, badRequest("web research owner turn was interrupted; wait for the next turn before retrying")
		}
		delete(s.interrupted, req.Owner)
	}
	budget := s.budgets[req.Owner]
	if budget.turnGen != gen {
		budget = webResearchBudget{turnGen: gen}
	}
	if budget.used >= maxUses {
		s.mu.Unlock()
		return WebResearchResult{}, badRequest("web research per-turn limit reached (%d); combine the research brief or wait for the next turn", maxUses)
	}
	budget.used++
	if s.budgets == nil {
		s.budgets = map[string]webResearchBudget{}
	}
	s.budgets[req.Owner] = budget
	cap := s.cap
	if cap <= 0 {
		cap = DefaultWebResearchConcurrencyCap
	}
	if len(s.jobs) >= cap {
		s.mu.Unlock()
		return WebResearchResult{}, badRequest("web research concurrency limit reached (%d); wait for a running research job to complete", cap)
	}
	// Independent from the MCP call context: close/interrupt/runner shutdown
	// cancel jobs explicitly and join their cleanup before returning.
	lifetime, cancel := context.WithCancel(context.Background())
	id := "research_" + newReportID()
	j := &webResearchJob{id: id, owner: req.Owner, ownerGen: owner.Gen, turnGen: gen, ctx: lifetime, cancel: cancel, done: make(chan struct{}), released: make(chan struct{}), result: WebResearchResult{ID: id}}
	if s.jobs == nil {
		s.jobs = map[string]*webResearchJob{}
	}
	s.jobs[id] = j
	s.mu.Unlock()
	r.notifyWebResearchChanged()
	target, routeErr := r.resolveWebResearchTarget(req.Caller, req.Owner, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem, Size: "small"})
	s.mu.Lock()
	j.result.Harness, j.result.Model = target.Harness, target.Binding.Model
	s.mu.Unlock()
	go r.runWebResearch(j, req, target, routeErr)
	window := req.SyncWindow
	if window <= 0 {
		window = DefaultWebResearchSyncWindow
	}
	windowC, stopWindow := r.opts.Timer(window)
	defer stopWindow()
	select {
	case <-j.done:
		return r.webResearchResult(j)
	case <-windowC:
		return r.promoteWebResearch(j, req)
	case <-drain:
		return r.promoteWebResearch(j, req)
	case <-ctx.Done():
		select {
		case <-drain:
			return r.promoteWebResearch(j, req)
		default:
			r.stopWebResearchJob(j)
			return WebResearchResult{}, ctx.Err()
		}
	}
}

func (r *Runner) webResearchResult(j *webResearchJob) (WebResearchResult, error) {
	r.webResearch.mu.Lock()
	defer r.webResearch.mu.Unlock()
	res := j.result
	res.Outcome, res.Status = WebResearchOutcomeDone, "done"
	return res, j.err
}

func (r *Runner) promoteWebResearch(j *webResearchJob, req WebResearchRequest) (WebResearchResult, error) {
	s := &r.webResearch
	s.mu.Lock()
	if j.suppressed {
		s.mu.Unlock()
		<-j.done
		return r.webResearchResult(j)
	}
	if j.terminal {
		s.mu.Unlock()
		return r.webResearchResult(j)
	}
	j.promoted, j.publishing = true, true
	ceiling := req.Ceiling
	if ceiling <= 0 {
		ceiling = DefaultWebResearchCeiling
	}
	ceilingC, stop := r.opts.Timer(ceiling)
	j.stopCeiling = stop
	res := j.result
	res.Outcome, res.Status = WebResearchOutcomePromoted, "running"
	s.mu.Unlock()
	go func() {
		select {
		case <-ceilingC:
			s.mu.Lock()
			if !j.terminal {
				j.err = fmt.Errorf("web research timed out after post-promotion ceiling %s", ceiling)
				j.cancel()
			}
			s.mu.Unlock()
		case <-j.done:
		}
	}()
	if req.OnPromote != nil {
		if err := req.OnPromote(res); err != nil {
			// As with hosted exec, a failed ID publication still owes the
			// ordinary completion notice, which includes the ID itself.
			fmt.Fprintf(r.opts.Log, "web research %s: publish id: %v\n", j.id, err)
		}
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			s.mu.Lock()
			j.publishing = false
			s.mu.Unlock()
			r.finishWebResearchNotice(j)
		})
	}
	if req.DeferPublication {
		res.ReleasePublication = release
	} else {
		release()
	}
	return res, nil
}

func (r *Runner) runWebResearch(j *webResearchJob, req WebResearchRequest, target WebResearchTarget, routeErr error) {
	var text string
	err := routeErr
	if err == nil {
		text, err = r.executeWebResearch(j, req, target)
	}
	j.cancel()
	s := &r.webResearch
	s.mu.Lock()
	j.result.Text = text
	if j.err == nil {
		j.err = err
	}
	j.terminal = true
	if j.stopCeiling != nil {
		j.stopCeiling()
	}
	s.mu.Unlock()
	r.finishWebResearchNotice(j)
	close(j.done)
}

// AwaitWebResearchDoneForTest blocks until every currently live web research
// job for owner has reached terminal status and completed its initial
// finishWebResearchNotice check (closing j.done), or ctx is canceled.
func (r *Runner) AwaitWebResearchDoneForTest(ctx context.Context, owner string) error {
	r.webResearch.mu.Lock()
	var dones []<-chan struct{}
	for _, j := range r.webResearch.jobs {
		if j.owner == owner {
			dones = append(dones, j.done)
		}
	}
	r.webResearch.mu.Unlock()
	for _, ch := range dones {
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// finishWebResearchNotice serializes admission with explicit cancellation.
// A finishing promoted job remains live until AdmitCompletion records c.held;
// only then may execReconsider release a leaf's held report.
func (r *Runner) finishWebResearchNotice(j *webResearchJob) {
	j.noticeMu.Lock()
	s := &r.webResearch
	s.mu.Lock()
	if !j.terminal || (j.publishing && !j.suppressed) || s.jobs[j.id] != j {
		s.mu.Unlock()
		j.noticeMu.Unlock()
		return
	}
	notice := j.promoted && !j.suppressed
	text := fmt.Sprintf("[ws web research] %s completed.\n%s", j.id, j.result.Text)
	if j.err != nil {
		text = fmt.Sprintf("[ws web research] %s failed: %v", j.id, j.err)
	}
	s.mu.Unlock()
	if notice {
		out, err := r.AdmitCompletion(j.owner, j.ownerGen, wsinbox.ExecEventPrefix+j.id+":exit", text)
		if err != nil || out == CompletionDeferred {
			if err != nil {
				fmt.Fprintf(r.opts.Log, "web research %s: completion notice: %v\n", j.id, err)
			}
			// Keep the liveness hold until the inbox actually accepts the
			// notice. A temporary handoff or write failure cannot release it.
			s.mu.Lock()
			if !j.retryPending {
				retryC, stop := r.opts.Timer(time.Second)
				j.stopRetry, j.retryPending = stop, true
				go func() {
					select {
					case <-retryC:
						s.mu.Lock()
						j.retryPending = false
						s.mu.Unlock()
						r.finishWebResearchNotice(j)
					case <-j.released:
					case <-r.quit:
					}
				}()
			}
			s.mu.Unlock()
			j.noticeMu.Unlock()
			return
		}
	}
	s.mu.Lock()
	if j.stopRetry != nil {
		j.stopRetry()
	}
	close(j.released)
	delete(s.jobs, j.id)
	s.mu.Unlock()
	j.noticeMu.Unlock()
	r.notifyWebResearchChanged()
}

func (r *Runner) stopWebResearchJob(j *webResearchJob) {
	j.noticeMu.Lock()
	r.webResearch.mu.Lock()
	j.suppressed = true
	j.cancel()
	r.webResearch.mu.Unlock()
	j.noticeMu.Unlock()
	<-j.done
	r.finishWebResearchNotice(j)
}

// The two admission fences are always written together under exec.fenceMu,
// so the research fence also tells us whether the hosted fence was ours.
func (r *Runner) fenceWebResearch(ids []string) map[string]execFence {
	fences := make(map[string]execFence, len(ids))
	s := &r.webResearch
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fenced == nil {
		s.fenced = map[string]bool{}
	}
	for _, id := range ids {
		if _, seen := fences[id]; seen {
			continue
		}
		owner, _ := r.liveOwners.Load(id)
		c, _ := owner.(*conv)
		fences[id] = execFence{incarnation: c, acquired: !s.fenced[id]}
		s.fenced[id] = true
	}
	return fences
}

// fenceWebResearchTree refcounts reversible tree-stop fences for ids
// and snapshots their running research jobs atomically with the fence.
// The release lifts only this call's holds (idempotent), independent
// of the close fence in fenced.
func (r *Runner) fenceWebResearchTree(ids []string) (map[string]int, func()) {
	s := &r.webResearch
	s.mu.Lock()
	if s.treeFenced == nil {
		s.treeFenced = map[string]int{}
	}
	live := map[string]int{}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		s.treeFenced[id]++
	}
	for _, j := range s.jobs {
		if seen[j.owner] {
			live[j.owner]++
		}
	}
	s.mu.Unlock()
	var once sync.Once
	return live, func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			for id := range seen {
				if n := s.treeFenced[id]; n <= 1 {
					delete(s.treeFenced, id)
				} else {
					s.treeFenced[id] = n - 1
				}
			}
		})
	}
}

// fenceWebResearchInterrupt shares the admission lock with job insertion.
func (r *Runner) fenceWebResearchInterrupt(owner string, gen uint64) uint64 {
	s := &r.webResearch
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.interrupted == nil {
		s.interrupted = map[string]webResearchInterruptFence{}
	}
	fence := s.interrupted[owner]
	if gen > fence.turnGen {
		fence.turnGen = gen
	}
	fence.active = true
	s.interrupted[owner] = fence
	return fence.turnGen
}

func (r *Runner) clearWebResearchInterruptIfUnmatched(owner string) {
	s := &r.webResearch
	s.mu.Lock()
	defer s.mu.Unlock()
	fence := s.interrupted[owner]
	gen := r.CurrentTurnGen(owner)
	if gen == 0 || gen != fence.turnGen {
		delete(s.interrupted, owner)
	}
}

func (r *Runner) stopWebResearchUpTo(owner string, gen uint64) {
	r.stopMatchingWebResearch(func(j *webResearchJob) bool { return j.owner == owner && j.turnGen <= gen })
}

func (r *Runner) stopWebResearch(owner string, all bool) {
	s := &r.webResearch
	s.mu.Lock()
	if all {
		s.closed = true
		clear(s.interrupted)
	} else {
		delete(s.interrupted, owner)
	}
	s.mu.Unlock()
	r.stopMatchingWebResearch(func(j *webResearchJob) bool { return all || j.owner == owner })
}

func (r *Runner) stopMatchingWebResearch(matches func(*webResearchJob) bool) {
	s := &r.webResearch
	s.mu.Lock()
	var jobs []*webResearchJob
	for _, j := range s.jobs {
		if matches(j) {
			jobs = append(jobs, j)
		}
	}
	s.mu.Unlock()
	// Cancel every helper before joining any of them; never join on the actor.
	for _, j := range jobs {
		j.noticeMu.Lock()
		s.mu.Lock()
		j.suppressed = true
		j.cancel()
		s.mu.Unlock()
		j.noticeMu.Unlock()
	}
	for _, j := range jobs {
		<-j.done
		r.finishWebResearchNotice(j)
	}
}

func (r *Runner) executeWebResearch(j *webResearchJob, req WebResearchRequest, target WebResearchTarget) (string, error) {
	reg := r.opts.Backends[target.Harness]
	if reg.Backend == nil {
		return "", errors.New("web research backend unavailable")
	}
	if err := j.ctx.Err(); err != nil {
		return "", err
	}
	scratch, err := PrepareWebResearchScratchDir(r.opts.Dir, j.id)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	system := req.SystemPrompt
	if !webResearchPrompt(system) {
		system += "\n" + PlaybookWebResearchOnlyMarker
	}
	spec := StartSpec{
		lookPath:       r.lookPathFn(),
		binaryResolver: r.harnessResolver(),
		Ephemeral:      true, WebResearchOnly: true, PermissionLevel: PermissionReadOnly,
		Root: scratch, Cwd: scratch, Model: target.Binding.Model,
		Provider: target.Binding.Provider, Effort: target.Binding.Effort,
		SystemPrompt: system, Env: r.environ(),
		sessionConfig: func() (wsconfig.Options, wsconfig.SessionReader, string) {
			reader, _ := r.opts.Keys.(wsconfig.SessionReader)
			return req.Caller.Config, reader, req.Caller.PolicyKey
		},
	}
	if reg.Lifecycle.EphemeralIsolatedStateDir {
		state, err := os.MkdirTemp(r.opts.Dir, "web-research-state-*")
		if err != nil {
			return "", err
		}
		spec.ephemeralStateDir = state
		defer os.RemoveAll(state)
	}
	if r.strictSlotAdmission(target.Harness) {
		// Credentials or the registry may have changed since routing. Use
		// the directory admitted here without a second registry lookup.
		spec.AccountSlotID = target.accountSlotID
		spec.AccountConfigDir, err = r.ResolveEphemeralAccountSlot(target.Harness, storedAccountSlotID(target.accountSlotID))
		if err != nil {
			return "", err
		}
	} else if r.opts.AccountSlots != nil && wscred.SupportedSlotHarness(target.Harness) {
		slot, _ := r.webResearchAccountSlot(req.Owner, target.Harness)
		spec.AccountSlotID = r.resolveAccountSlotID(target.Harness, slot)
		spec.AccountConfigDir = r.resolveAccountSlotConfigDir(target.Harness, slot)
		if spec.AccountSlotID != wscred.DefaultAccountSlotID && spec.AccountConfigDir == "" {
			return "", errors.New("web research account slot config directory is unavailable")
		}
	}
	proc, err := reg.Backend.Start(j.ctx, spec)
	if err != nil {
		if proc != nil {
			_ = proc.Close()
		}
		return "", err
	}
	var once sync.Once
	closeProc := func() { once.Do(func() { _ = proc.Close() }) }
	defer closeProc()
	return webResearchReply(j.ctx, proc, req.Prompt, closeProc)
}

func webResearchReply(ctx context.Context, proc Process, prompt string, closeProc func()) (string, error) {
	// Some transports block Send until their reader handles events. Consume
	// both concurrently, and close/join Send before releasing scratch state.
	sent := make(chan error, 1)
	go func() { sent <- proc.Send(prompt) }()
	defer func() {
		if sent != nil {
			closeProc()
			<-sent
		}
	}()
	var final []string
	var partial string
	events := proc.Events()
	var terminal bool
	var turnErr error
	for {
		if terminal && sent == nil {
			if turnErr != nil {
				return "", turnErr
			}
			if len(final) > 0 {
				return strings.Join(final, "\n"), nil
			}
			return partial, nil
		}
		select {
		case err := <-sent:
			sent = nil
			if err != nil {
				return "", err
			}
		case <-ctx.Done():
			return "", ctx.Err()
		case ev, ok := <-events:
			if !ok {
				return "", io.ErrClosedPipe
			}
			if ev.degeneration != nil {
				return "", errors.New(degenerationAbortedError)
			}
			if ev.Live != nil && ev.Live.Kind == wslive.KindReply {
				if text := strings.TrimSpace(ev.Live.Text); text != "" {
					if ev.Live.Final {
						final = append(final, text)
					} else {
						partial = text
					}
				}
			}
			if ev.Fatal != nil {
				return "", ev.Fatal
			}
			if ev.ModelFailure != "" {
				return "", errors.New(ev.ModelFailure)
			}
			if ev.TurnEnd {
				terminal, events = true, nil
				if ev.TurnError != "" {
					turnErr = errors.New(ev.TurnError)
				}
			}
		}
	}
}
