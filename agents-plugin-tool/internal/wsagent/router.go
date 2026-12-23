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
	}
	if r.opts.BoardRouter != nil {
		u.register = u.boardTargets
	}
	r.userRouter.Store(u)
}

// A target returns nil to decline admission or work to start after the
// page and inbox locks are released. Lead always uses the normal inbox.
type routerTarget struct {
	description string
	board       string
	admit       func(wsinbox.Record) func()
}

type routerTargets map[string]routerTarget

type pageRoute struct {
	c        *conv
	router   *userRouter
	gen      uint64
	input    string
	target   routerTarget
	admitted sync.Once
	started  sync.Once
	run      func()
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
		input, _ := routerInput(record.Entry, p.router.register != nil)
		if input != p.input {
			p.router.skipf(c.id, routerStageAdmission, routerSkipAdmissionInputChanged)
			return
		}
		// The admitting target records its own deciding gate on decline.
		p.run = p.target.admit(record)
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

// Only a fresh human send is eligible. Steer is also set on ordinary
// questions submitted to a busy Lead. A promotion has SteeredFrom instead.
// VoiceInput alone does not disqualify: the voice wrapper is synthesized
// later by Entry.Text(), while raw markup in Parts is still rejected below.
func routerInput(e wsinbox.Entry, allowBoard bool) (query string, explore bool) {
	if !e.User || e.Interrupt || e.Command != nil || e.Cron != nil || e.SystemNotice || e.EventID != "" ||
		e.SteeredFrom != "" || len(e.Images)+len(e.ImageNums)+len(e.Picks)+len(e.Consoles) != 0 || len(e.Parts) > 1 {
		return "", false
	}
	if len(e.Parts) == 1 {
		query = e.Parts[0]
	}
	if len(query) > routerQueryMaxBytes {
		return "", false
	}
	text := strings.ToLower(strings.TrimSpace(query))
	if strings.HasPrefix(text, "/") || strings.Contains(text, "/lead-") || strings.Contains(text, "@lead") || strings.Contains(text, "<textfile") ||
		strings.Contains(text, "<ws:") || strings.Contains(text, "<ws-") {
		return "", false
	}
	switch strings.Trim(text, " \t\r\n.!?。！？,~") {
	case "y", "n", "yes", "no", "yeah", "yep", "nope", "ok", "okay", "sure", "agreed", "confirm", "confirmed",
		"approve", "approved", "reject", "go", "go ahead", "go on", "do it", "lgtm", "sounds good", "yes please", "proceed", "continue", "stop", "cancel", "thanks",
		"네", "넵", "예", "응", "ㅇ", "ㅇㅇ", "아니", "아니요", "좋아", "좋아요", "좋습니다", "ㅇㅋ", "맞아", "맞아요", "확인", "승인", "진행", "진행해", "진행해줘", "진행해 줘", "진행하세요", "진행해 주세요", "진행해주세요", "계속", "취소", "오케이", "👍", "✅":
		return "", false
	}
	if len(e.Chips)+len(e.Topics)+len(e.CloseRequests)+len(e.Mentions) != 0 || strings.Contains(text, "<wb:") {
		if allowBoard {
			if body := e.Text(); len(body) <= routerQueryMaxBytes {
				return body, false
			}
		}
		return "", false
	}
	return query, text != ""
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
	query, explore := routerInput(entry, u.register != nil)
	if strings.TrimSpace(query) == "" {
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
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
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
		result <- u.classify(ctx, c, entry, query, explore)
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
