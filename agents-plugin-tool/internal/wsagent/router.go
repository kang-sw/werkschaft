package wsagent

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

var _ wsdashboard.PageRouterHost = (*Runner)(nil)

const preRouterBudget = 5 * time.Minute

// routerWarmSlots bounds concurrent fire-and-forget prewarm goroutines.
// Admission is a non-blocking try: a full gate drops the prewarm and the
// later classification warms through the normal bounded Execute path, so
// recovery over many enabled leads never spawns unbounded work.
const routerWarmSlots = 8

// Warming is optional. It never submits a turn or resets a warm conversation.
type routerWarmer interface {
	EnsureWarm(context.Context, AcquireSpec) error
}

type userRouter struct {
	pool        SupervisorPool
	changed     func(string)
	idleTTL     time.Duration
	classifying chan struct{}

	// Additional capabilities register independently of read-only exploration.
	// The callback contributes only currently usable targets and must not
	// claim the input. Admission receives the original stamped inbox record.
	register func(*conv, Record, wsinbox.Entry, routerTargets) error

	// Bounded pre-Execute skip diagnostics, independent of the call log.
	skips routerSkipRing

	// warming admits at most routerWarmSlots concurrent prewarm goroutines.
	warming chan struct{}
}

// SetUserRouter wires the shared decision pool and page invalidation. Each
// classification and admission reads the live lead's per-session mode.
func (r *Runner) SetUserRouter(pool SupervisorPool, changed func(replyID string)) {
	if pool == nil {
		r.userRouter.Store(nil)
		return
	}
	u := &userRouter{
		pool: pool, changed: changed, idleTTL: 10 * time.Minute,
		// Bound outstanding calls even if a pool ignores cancellation.
		classifying: make(chan struct{}, 32),
		warming:     make(chan struct{}, routerWarmSlots),
	}
	if r.opts.BoardRouter != nil {
		u.register = u.boardTargets
	}
	r.userRouter.Store(u)
	// Leads already resident when the daemon wires the router late (after
	// they registered) get the same non-blocking prewarm arrange as a
	// fresh registration; the bounded gate drops any excess.
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		// Cheap pre-admission filter outside r.mu: only a currently live,
		// enabled lead may compete for a warming slot, so disabled or
		// child sessions recovered ahead of it cannot crowd it out, and
		// off registrations pay no goroutine or lock beyond this snapshot
		// read. The spawned goroutine still revalidates the incarnation.
		lead, _, live := r.routerLead(c.id)
		if !live || !r.userMessagePreRouterActive(lead) {
			continue
		}
		r.arrangeRouterWarm(c)
	}
}

// acquire resolves the shared tiny decision spec for lead and stamps the
// pre-router-only launch budget and the router idle TTL onto it. The
// startup override travels with the request (the daemon's pool is shared)
// and is not part of slot identity; IdleTTL keeps an enabled warm slot for
// up to the configured idle lifetime instead of the pool default.
func (u *userRouter) acquire(r *Runner, lead Record) (AcquireSpec, error) {
	spec, err := r.tinyAcquire(u.pool, lead.Root, lead.ReplyID, lead.Backend, routerInstructions)
	if err != nil {
		return AcquireSpec{}, err
	}
	spec.startupTimeout = preRouterBudget
	spec.IdleTTL = u.idleTTL
	return spec, nil
}

// arrangeRouterWarm fire-and-forgets an optional pool prewarm for c's live
// incarnation. It never blocks its caller (toggle, registration, or
// SetUserRouter): admission is a non-blocking try on the bounded warming
// gate, and all resolution and revalidation happen on the spawned
// goroutine, which re-checks the live lead gates (resident incarnation,
// not closed/parked/foreign/child, router still installed and active,
// runner not stopping) immediately before warming. Errors are silent: a
// failed prewarm never becomes a classification failure.
func (r *Runner) arrangeRouterWarm(c *conv) {
	if r == nil || c == nil {
		return
	}
	u := r.userRouter.Load()
	if u == nil || u.pool == nil {
		return
	}
	warmer, ok := u.pool.(routerWarmer)
	if !ok {
		return
	}
	if r.stopping.Load() {
		return
	}
	select {
	case u.warming <- struct{}{}:
	default:
		return
	}
	// Join the runner wait group under mu, mirroring pageRoute.Start, so
	// Close (which sets closing under mu before wg.Wait) cannot miss us.
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		<-u.warming
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		defer func() { <-u.warming }()
		liveLead := func() (Record, bool) {
			if r.userRouter.Load() != u || r.stopping.Load() || c.silent != nil || c.isForeign() ||
				r.resident(c.id) != c || c.closedOrParked.Load() {
				return Record{}, false
			}
			lead, _, live := r.routerLead(c.id)
			if !live || !r.userMessagePreRouterActive(lead) {
				return Record{}, false
			}
			return lead, true
		}
		lead, ok := liveLead()
		if !ok {
			return
		}
		spec, err := u.acquire(r, lead)
		if err != nil {
			return
		}
		// Revalidate after resolution: the spec was derived from lead, so
		// a generation/root/backend change since means it names a stale
		// incarnation. Skip silently; the new incarnation's own
		// registration or toggle arrange warms it.
		if now, ok := liveLead(); !ok || now.OpenGen != lead.OpenGen || now.Root != lead.Root || now.Backend != lead.Backend {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), preRouterBudget)
		defer cancel()
		if r.quit != nil {
			done := make(chan struct{})
			defer close(done)
			go func() {
				select {
				case <-r.quit:
					cancel()
				case <-done:
				}
			}()
		}
		_ = warmer.EnsureWarm(ctx, spec)
	}()
}

// A target returns nil to decline admission or work to start after the
// page and inbox locks are released. Lead always uses the normal inbox.
// The sanitized routing rationale belongs on the history card only, never in
// worker, Lead or durable text.
type routerTarget struct {
	description string
	board       string
	admit       func(record wsinbox.Record, reason string) func()
}

type routerTargets map[string]routerTarget

type pageRoute struct {
	c      *conv
	router *userRouter
	gen    uint64
	input  routerQuery
	target routerTarget
	// routeReason is the classifier's sanitized rationale, empty when it
	// gave no usable one.
	routeReason string
	admitted    sync.Once
	started     sync.Once
	run         func()
}

// Only a target that durably forwards the original may accept board input.
func (p *pageRoute) AdmitBoard(record wsinbox.Record) bool {
	return p.target.board == boardPre && p.Admit(record)
}

func (p *pageRoute) Admit(record wsinbox.Record) bool {
	ok := false
	p.admitted.Do(func() {
		c, r := p.c, p.c.r
		if record.ID() == "" {
			p.router.skipf(c.id, routerStageAdmission, routerSkipAdmissionNoRecord)
			return
		}
		if r.userRouter.Load() != p.router {
			p.router.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
			return
		}
		lead, _, live := r.routerLead(c.id)
		if !live || lead.OpenGen != p.gen || r.resident(c.id) != c {
			p.router.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
			return
		}
		if !r.userMessagePreRouterActive(lead) {
			p.router.skipf(c.id, routerStageAdmission, routerSkipRouterDisabled)
			return
		}
		input, _ := routerRequest(record.Entry, p.router.register != nil)
		if !input.equal(p.input) {
			p.router.skipf(c.id, routerStageAdmission, routerSkipAdmissionInputChanged)
			return
		}
		// The admitting target records its own deciding gate on decline.
		p.run = p.target.admit(record, p.routeReason)
		ok = p.run != nil
	})
	return ok
}

// Start belongs to the runner once Admit succeeds. HTTP cancellation must
// never abandon work for which the inbox has already relinquished ownership.
func (p *pageRoute) Start() {
	p.started.Do(func() {
		// Board admission already joined shutdown before staging the input.
		if p.target.board != "" && p.run != nil {
			p.run()
			return
		}
		r := p.c.r
		r.mu.Lock()
		defer r.mu.Unlock()
		if p.run == nil || r.closing {
			return
		}
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			p.run()
		}()
	})
}

func (u *userRouter) notify(id string) {
	if u.changed != nil {
		u.changed(id)
	}
}

// routerInput is routerRequest's text projection: the user's own text (or
// the structured board body) and whether an explorer may answer it.
func routerInput(e wsinbox.Entry, allowBoard bool) (query string, explore bool) {
	q, ok := routerRequest(e, allowBoard)
	if !ok {
		return "", false
	}
	return q.Text, q.explore()
}

// Only a fresh human send is eligible; an explicit steer (Steer) goes
// straight to the Lead and a promotion has SteeredFrom. VoiceInput alone
// does not disqualify: the voice wrapper is synthesized later by
// Entry.Text(). Only mechanical invariants remain: a leading command
// prefix, the user text size cap, and staged actions, which commit only on a
// turn the Lead receives. Attachments never disqualify; they
// travel as metadata (routerAttachments), never as bodies.
func routerRequest(e wsinbox.Entry, allowBoard bool) (routerQuery, bool) {
	if !e.User || e.Steer || e.Interrupt || e.Command != nil || e.Cron != nil || e.SystemNotice || e.EventID != "" ||
		e.SteeredFrom != "" || len(e.StagedActions) != 0 {
		return routerQuery{}, false
	}
	// Routing.Text precedes file block expansion. Without it, Parts is the
	// user's own text (a legacy combined entry keeps one paragraph each).
	text := strings.Join(e.Parts, "\n\n")
	if e.Routing != nil {
		text = e.Routing.Text
	}
	if len(text) > routerQueryMaxBytes {
		return routerQuery{}, false
	}
	lower := strings.ToLower(strings.TrimSpace(text))
	if strings.HasPrefix(lower, "/") || strings.HasPrefix(lower, "!") {
		return routerQuery{}, false
	}
	q := routerQuery{Attachments: routerAttachments(e)}
	if len(e.Chips)+len(e.Topics)+len(e.CloseRequests)+len(e.Mentions) != 0 || strings.Contains(lower, "<wb:") {
		if !allowBoard {
			return routerQuery{}, false
		}
		// The structured body keeps answers, mentions and close requests
		// (answer-only sends included) but never attachment bodies.
		view := e
		view.Routing, view.Parts = nil, []string{text}
		view.Picks, view.Consoles, view.Images, view.ImageNums = nil, nil, nil, nil
		body := view.Text()
		if len(body) > routerQueryMaxBytes || strings.TrimSpace(body) == "" {
			return routerQuery{}, false
		}
		q.Text, q.Board = body, true
		return q, true
	}
	q.Text = text
	return q, lower != "" || len(q.Attachments) != 0
}

// ClassifyPageInput does no admission or child work. All potentially blocking
// classifier steps share one deadline, including queueing and final validation.
func (r *Runner) ClassifyPageInput(ctx context.Context, replyID string, entry wsinbox.Entry) wsdashboard.PageRoute {
	u := r.userRouter.Load()
	if u == nil || u.pool == nil {
		if d := r.diagRouter(); d != nil {
			d.skipf(replyID, routerStageInput, routerSkipRouterUnavailable)
		}
		return nil
	}
	if r.stopping.Load() {
		u.skipf(replyID, routerStageInput, routerSkipRouterStopping)
		return nil
	}
	if ctx.Err() != nil {
		u.skipf(replyID, routerStageClassify, routerSkipClassifyCanceled)
		return nil
	}
	query, eligible := routerRequest(entry, u.register != nil)
	if !eligible {
		u.skipf(replyID, routerStageInput, routerSkipInputIneligible)
		return nil
	}
	// Capture the exact resident incarnation without waiting on a runner
	// lock. A parked child has a sentinel here and can never be a Lead.
	owner, _ := r.liveOwners.Load(replyID)
	c, ok := owner.(*conv)
	if !ok {
		u.skipf(replyID, routerStageInput, routerSkipSessionUnavailable)
		return nil
	}
	if c.closedOrParked.Load() {
		u.skipf(replyID, routerStageInput, routerSkipSessionClosed)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, preRouterBudget)
	defer cancel()
	deadline, _ := ctx.Deadline()
	select {
	case u.classifying <- struct{}{}:
	default:
		u.skipf(replyID, routerStageClassify, routerSkipClassifierBusy)
		return nil
	}
	result := make(chan wsdashboard.PageRoute, 1)
	go func() {
		defer func() { <-u.classifying }()
		result <- u.classify(ctx, c, entry, query)
	}()
	// The classify goroutine records its own terminal gate; only a route it
	// produced and this caller discarded as stale is recorded here.
	select {
	case <-ctx.Done():
	case <-r.quit:
	case <-c.done:
	case route := <-result:
		if route != nil {
			if ctx.Err() != nil || !time.Now().Before(deadline) {
				u.skipf(replyID, routerStageClassify, routerSkipClassifyCanceled)
			} else if r.stopping.Load() {
				u.skipf(replyID, routerStageInput, routerSkipRouterStopping)
			} else if c.closedOrParked.Load() {
				u.skipf(replyID, routerStageInput, routerSkipSessionClosed)
			} else {
				return route
			}
		}
	}
	return nil
}
