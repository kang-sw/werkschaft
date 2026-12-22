package wsagent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Bounded pre-Execute skip observability. The ring lives on userRouter with
// the execution log untouched: fixed reason codes only, no message bodies or
// backend error text, and an O(1) append on the hot classify/admit paths.

const (
	routerSkipRingCap   = 64
	routerSkipIDMaxByte = 256

	routerStageHTTP      = "http"
	routerStageInput     = "input"
	routerStageClassify  = "classify"
	routerStageBoard     = "board"
	routerStageExplore   = "explore"
	routerStageAdmission = "admission"
)

// Fixed skip reason codes. HTTP-layer codes are the shared contract with the
// dashboard intake; internal codes name the deciding gate only.
const (
	routerSkipRouterUnavailable     = "router_unavailable"
	routerSkipRouterStopping        = "router_stopping"
	routerSkipRouterDisabled        = "router_disabled"
	routerSkipInputIneligible       = "input_ineligible"
	routerSkipSessionUnavailable    = "session_unavailable"
	routerSkipSessionClosed         = "session_closed"
	routerSkipSessionStale          = "session_stale"
	routerSkipClassifyCanceled      = "classify_canceled"
	routerSkipClassifyStale         = "classify_stale"
	routerSkipClassifierBusy        = "classifier_busy"
	routerSkipClassifierDeclined    = "classifier_declined"
	routerSkipClassifierInvalid     = "classifier_invalid_reply"
	routerSkipClassifierAcquire     = "classifier_acquire_failed"
	routerSkipClassifierExecute     = "classifier_execute_failed"
	routerSkipNoTargets             = "no_targets"
	routerSkipExploreUnavailable    = "explore_unavailable"
	routerSkipExploreSpecFailed     = "explore_spec_failed"
	routerSkipExploreBusy           = "explore_busy"
	routerSkipBoardIneligible       = "board_ineligible"
	routerSkipBoardBusy             = "board_busy"
	routerSkipBoardNotReady         = "board_not_ready"
	routerSkipBoardStale            = "board_stale"
	routerSkipBoardSpecFailed       = "board_spec_failed"
	routerSkipBoardReserveFailed    = "board_reserve_failed"
	routerSkipBoardAdmissionFailed  = "board_admission_failed"
	routerSkipAdmissionStale        = "admission_stale"
	routerSkipAdmissionInputChanged = "admission_input_changed"
	routerSkipAdmissionNoRecord     = "admission_no_record"
	routerSkipCardUnavailable       = "card_unavailable"
)

// ErrRouterBoardBusy marks an ordinary board-executor decline (busy or
// draining) from a BoardRouter reservation. The router records a skip for
// it, never a runtime failure.
var ErrRouterBoardBusy = errors.New("router board executor busy")

var routerHTTPSkipReasons = map[string]bool{
	"http_page_unavailable":   true,
	"http_session_ineligible": true,
	"http_router_unavailable": true,
	"http_input_ineligible":   true,
	"http_stage_failed":       true,
	"http_session_closed":     true,
	"http_board_unsupported":  true,
	"http_commit_failed":      true,
}

var routerSkipReasons = map[string]bool{
	routerSkipRouterUnavailable: true, routerSkipRouterStopping: true,
	routerSkipRouterDisabled: true, routerSkipInputIneligible: true,
	routerSkipSessionUnavailable: true, routerSkipSessionClosed: true,
	routerSkipSessionStale: true, routerSkipClassifyCanceled: true,
	routerSkipClassifyStale: true, routerSkipClassifierBusy: true,
	routerSkipClassifierDeclined: true, routerSkipClassifierInvalid: true,
	routerSkipClassifierAcquire: true, routerSkipClassifierExecute: true,
	routerSkipNoTargets: true, routerSkipExploreUnavailable: true,
	routerSkipExploreSpecFailed: true,
	routerSkipExploreBusy:       true, routerSkipBoardIneligible: true,
	routerSkipBoardBusy: true, routerSkipBoardNotReady: true,
	routerSkipBoardStale: true, routerSkipBoardSpecFailed: true,
	routerSkipBoardReserveFailed: true, routerSkipBoardAdmissionFailed: true,
	routerSkipAdmissionStale: true, routerSkipAdmissionInputChanged: true,
	routerSkipAdmissionNoRecord: true, routerSkipCardUnavailable: true,
}

var routerSkipStages = map[string]bool{
	routerStageHTTP: true, routerStageInput: true, routerStageClassify: true,
	routerStageBoard: true, routerStageExplore: true, routerStageAdmission: true,
}

// Genuine pre-card failures that publish a runtime_failure marker. Ordinary
// declines, busy/no-target paths, cancellations and post-card failures are
// deliberately absent.
var routerFailureReasons = map[string]bool{
	routerSkipClassifierAcquire:    true,
	routerSkipClassifierExecute:    true,
	routerSkipExploreSpecFailed:    true,
	routerSkipBoardSpecFailed:      true,
	routerSkipBoardReserveFailed:   true,
	routerSkipBoardAdmissionFailed: true,
}

type routerSkipRing struct {
	mu     sync.Mutex
	buf    [routerSkipRingCap]wsdashboard.RouterSkip
	next   int
	n      int
	counts map[string]uint64
}

func boundedRouterSession(id string) string {
	return strings.Clone(routerPrefix(id, routerSkipIDMaxByte))
}

func (u *userRouter) recordSkip(at int64, session, stage, reason string) {
	if u == nil || !routerSkipStages[stage] ||
		!routerSkipReasons[reason] && !routerHTTPSkipReasons[reason] {
		return
	}
	ring := &u.skips
	ring.mu.Lock()
	defer ring.mu.Unlock()
	if ring.counts == nil {
		ring.counts = make(map[string]uint64)
	}
	ring.counts[reason]++
	ring.buf[ring.next] = wsdashboard.RouterSkip{
		At: at, Session: boundedRouterSession(session), Stage: stage, Reason: reason,
	}
	ring.next = (ring.next + 1) % routerSkipRingCap
	if ring.n < routerSkipRingCap {
		ring.n++
	}
}

func (u *userRouter) skipf(session, stage, reason string) {
	u.recordSkip(time.Now().UnixMilli(), session, stage, reason)
}

func (r *Runner) diagRouter() *userRouter {
	if r == nil {
		return nil
	}
	if u := r.userRouter.Load(); u != nil {
		return u
	}
	u := &userRouter{
		idleTTL: 10 * time.Minute,
		// Bound outstanding calls even if a pool ignores cancellation.
		classifying: make(chan struct{}, 32),
	}
	if r.userRouter.CompareAndSwap(nil, u) {
		return u
	}
	return r.userRouter.Load()
}

// RecordRouterHTTPSkip is the dashboard intake's optional diagnostics host.
// Only the fixed HTTP reason whitelist is recorded.
func (r *Runner) RecordRouterHTTPSkip(replyID, reason string) {
	if r == nil || !routerHTTPSkipReasons[reason] {
		return
	}
	if u := r.diagRouter(); u != nil {
		u.recordSkip(r.now().UnixMilli(), replyID, routerStageHTTP, reason)
	}
}

// RouterPreExecute returns a detached summary: counts are global, recent
// rows are newest first and follow the session filter when one is given.
func (r *Runner) RouterPreExecute(session string) *RouterPreExecuteSummary {
	if r == nil {
		return nil
	}
	u := r.userRouter.Load()
	if u == nil {
		return nil
	}
	ring := &u.skips
	ring.mu.Lock()
	defer ring.mu.Unlock()
	out := &RouterPreExecuteSummary{
		Counts: make(map[string]uint64, len(ring.counts)),
		Recent: []wsdashboard.RouterSkip{},
	}
	for reason, n := range ring.counts {
		out.Counts[reason] = n
	}
	want := boundedRouterSession(session)
	for i := range ring.n {
		skip := ring.buf[(ring.next-1-i+routerSkipRingCap*2)%routerSkipRingCap]
		if session == "" || skip.Session == want {
			out.Recent = append(out.Recent, wsdashboard.RouterSkip{
				At: skip.At, Session: strings.Clone(skip.Session),
				Stage: skip.Stage, Reason: skip.Reason,
			})
		}
	}
	return out
}

func routerContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// skipPreCardFailure records a genuine pre-card failure, or an ordinary
// canceled skip when ctx has expired or err wraps cancellation/deadline.
// A late result after the caller fell back must never publish a marker.
func (u *userRouter) skipPreCardFailure(ctx context.Context, c *conv, gen uint64, stage, reason string, err error) {
	if (ctx != nil && ctx.Err() != nil) || routerContextErr(err) {
		u.skipf(c.id, stage, routerSkipClassifyCanceled)
		return
	}
	u.skipf(c.id, stage, reason)
	u.recordRuntimeFailure(c, gen, reason)
}
