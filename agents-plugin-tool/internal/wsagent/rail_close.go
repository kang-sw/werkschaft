package wsagent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type railCloseRun struct {
	plan   *railClosePlan
	closed map[string]bool
	failed map[string]bool
}

func newRailCloseRun(plan *railClosePlan) *railCloseRun {
	return &railCloseRun{plan: plan, closed: map[string]bool{}, failed: map[string]bool{}}
}

func (t *railCloseRun) nodeClosed(id string) {
	if t.failed[id] {
		return
	}
	t.closed[id] = true
}

func (t *railCloseRun) nodeFailed(id string) {
	delete(t.closed, id)
	t.failed[id] = true
}

func (t *railCloseRun) outcome(preCascade, stale bool) railCloseOutcome {
	out := railCloseOutcome{
		Closed:            []string{},
		Failed:            []string{},
		Unattempted:       []string{},
		PreCascadeFailure: preCascade,
		Stale:             stale,
	}
	for _, id := range t.plan.order {
		switch {
		case t.closed[id]:
			out.Closed = append(out.Closed, id)
		case t.failed[id]:
			out.Failed = append(out.Failed, id)
		default:
			out.Unattempted = append(out.Unattempted, id)
		}
	}
	return out
}

func railCloseCallerBinding(req *http.Request, local, own bool) [32]byte {
	h := sha256.New()
	h.Write([]byte("rail-close-caller-v1\x00"))
	if local {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	if own {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	for _, line := range req.Header.Values("Cookie") {
		h.Write([]byte(line))
		h.Write([]byte{0})
	}
	if req.URL != nil && req.URL.RawQuery != "" {
		h.Write([]byte(req.URL.RawQuery))
		h.Write([]byte{0})
	}
	if auth := req.Header.Get("Authorization"); auth != "" {
		h.Write([]byte(auth))
		h.Write([]byte{0})
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func railCloseHeaderToken(req *http.Request) (token string, present, bad bool) {
	vals := req.Header.Values(railClosePlanHeader)
	if len(vals) == 0 {
		return "", false, false
	}
	if len(vals) != 1 {
		return "", true, true
	}
	token = strings.TrimSpace(vals[0])
	if token == "" || strings.Contains(token, ",") {
		return "", true, true
	}
	return token, true, false
}

func (r *Runner) railClosePreviewHTTP(req *http.Request, id string, local, own bool) (railClosePreview, error) {
	plan, err := r.buildRailClosePlan(id)
	if err != nil {
		return railClosePreview{}, err
	}
	if !plan.silent {
		if err := r.migrationAdmissionError(id); err != nil {
			return railClosePreview{}, err
		}
	}
	if !plan.complete || plan.preview.Affected == nil || plan.preview.Excluded == nil {
		if plan.preview.Affected == nil {
			plan.preview.Affected = []railCloseNode{}
		}
		if plan.preview.Excluded == nil {
			plan.preview.Excluded = []railCloseNode{}
		}
		plan.preview.Complete = false
		plan.preview.Token = ""
		return plan.preview, nil
	}
	token, err := railNewCloseToken()
	if err != nil {
		return railClosePreview{}, err
	}
	plan.preview.Token = token
	caller := railCloseCallerBinding(req, local, own)
	if !r.closePlans.put(r.opts.Now(), token, caller, plan) {
		plan.preview.Token = ""
		plan.preview.Complete = false
		return plan.preview, nil
	}
	return plan.preview, nil
}

func (r *Runner) railCloseOutcomeHTTP(req *http.Request, id, token string, local, own bool) (railCloseOutcome, error) {
	caller := railCloseCallerBinding(req, local, own)
	outcome, lerr := r.closePlans.outcome(r.opts.Now(), token, caller, id)
	switch lerr {
	case railClosePlanOK:
		return outcome, nil
	case railClosePlanWrongCaller:
		return railCloseOutcome{}, errRailCloseCaller
	default:
		return railCloseOutcome{}, errRailCloseNotFound
	}
}

func (r *Runner) closeConversationWithRailPlan(req *http.Request, id, token string, local, own bool) (State, error) {
	caller := railCloseCallerBinding(req, local, own)
	consumed, lerr := r.closePlans.consume(r.opts.Now(), token, caller, id)
	switch lerr {
	case railClosePlanOK:
	case railClosePlanWrongCaller:
		return State{}, errRailCloseCaller
	case railClosePlanMissing, railClosePlanExpired, railClosePlanWrongTarget, railClosePlanConsumed, railClosePlanIncomplete:
		return State{}, errRailCloseStale
	default:
		return State{}, errRailCloseStale
	}
	plan := consumed.plan
	run := newRailCloseRun(plan)
	record := func(preCascade, stale bool) {
		r.closePlans.recordOutcome(consumed.key, run.outcome(preCascade, stale))
	}

	if plan.silent {
		inc, ok := plan.nodes[id]
		r.mu.Lock()
		c := r.convs[id]
		ok = ok && c != nil && c == inc.inc.conv && r.convGen[id] == inc.inc.gen && r.unparking[id] == nil
		r.mu.Unlock()
		if ok {
			c.mu.Lock()
			ok = !c.closed && !c.parkedOut && c.silent != nil
			c.mu.Unlock()
		}
		if !ok {
			record(false, true)
			return State{}, errRailCloseStale
		}
		st, err := c.closeRouterWhen(nil)
		if err != nil {
			run.nodeFailed(id)
		} else {
			run.nodeClosed(id)
		}
		record(false, false)
		return st, err
	}

	if err := r.migrationAdmissionError(id); err != nil {
		record(false, true)
		return State{}, errRailCloseStale
	}
	fence, stale, ferr := r.fenceRailCloseMini(plan.managedMini, id, plan.miniID)
	if ferr != nil {
		if stale || errors.Is(ferr, errRailMiniCloseStale) {
			record(false, true)
			return State{}, errRailCloseStale
		}
		record(true, false)
		return State{}, ferr
	}
	if fence != nil {
		defer fence.release()
	}
	if r.opts.beforeOwnerCloseCascade != nil {
		r.opts.beforeOwnerCloseCascade(id)
	}
	if err := r.awaitExecBound(); err != nil {
		record(true, false)
		return State{}, fmt.Errorf("close %s: %w", id, err)
	}
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if err := r.migrationAdmissionError(id); err != nil {
		record(false, true)
		return State{}, errRailCloseStale
	}
	adm, ok := r.admitRailClosePlan(plan)
	if !ok {
		record(false, true)
		return State{}, errRailCloseStale
	}
	defer adm.release()

	// Rehydrate planned parked nodes before any destructive action. Target
	// first, then descendants in execution order (legacy open + descendants).
	if inc, ok := plan.nodes[id]; ok && inc.inc.kind == "parked" {
		if r.unpark(id) == nil {
			record(false, true)
			return State{}, errRailCloseStale
		}
	}
	for _, nid := range plan.order {
		if nid == id {
			continue
		}
		if inc, ok := plan.nodes[nid]; ok && inc.inc.kind == "parked" {
			if r.unpark(nid) == nil {
				record(false, true)
				return State{}, errRailCloseStale
			}
		}
	}

	if fence != nil {
		if len(plan.miniOrder) > 0 {
			miniRoot := plan.miniOrder[len(plan.miniOrder)-1]
			if err := r.migrationAdmissionError(miniRoot); err != nil {
				record(true, false)
				return State{}, err
			}
			if _, err := r.closeCascadeTracked(miniRoot, plan.miniOrder, run); err != nil {
				record(true, false)
				return State{}, err
			}
		}
		if err := fence.finish(context.Background()); err != nil {
			record(true, false)
			return State{}, err
		}
	}

	st, err := r.closeCascadeTracked(id, plan.targetOrder, run)
	record(false, false)
	return st, err
}
