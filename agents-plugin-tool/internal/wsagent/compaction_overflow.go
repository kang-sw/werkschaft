package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// backendTurnError retains wire evidence without changing the human-facing error.
type backendTurnError struct {
	Code, Message     string
	RPCCode           int
	HasRPCCode        bool
	confirmedOverflow bool
	Data              json.RawMessage
}

func (e *backendTurnError) Error() string { return e.Message }

func overflowCode(code string) bool {
	switch strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(code)) {
	case "contextlengthexceeded", "contextwindowexceeded", "prompttoolong":
		return true
	}
	return false
}

// Inspect only code/type fields and externally tagged enum keys, never arbitrary
// message/data strings (which may contain quoted historical model output).
func overflowWireCode(raw json.RawMessage) bool {
	var code string
	if json.Unmarshal(raw, &code) == nil {
		return overflowCode(code)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	for key, value := range obj {
		if overflowCode(key) {
			return true
		}
		if key == "code" || key == "type" {
			if json.Unmarshal(value, &code) == nil && overflowCode(code) {
				return true
			}
		}
	}
	return false
}

func isCompactionOverflow(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var classified interface{ ContextOverflow() bool }
	if errors.As(err, &classified) {
		return classified.ContextOverflow()
	}
	var coded interface{ ContextErrorCode() string }
	if errors.As(err, &coded) {
		return overflowCode(coded.ContextErrorCode())
	}

	return false
}

func ephemeralTurnError(ev Event) error {
	if ev.TurnErrorVal != nil {
		return ev.TurnErrorVal
	}
	if ev.TurnError != "" {
		return errors.New(ev.TurnError)
	}
	return errors.New(ev.ModelFailure)
}

type summaryLadder struct {
	Primary, Self      *AcquireSpec
	SkipSelfReason     string
	RetrySelfOnFailure bool
	Render             func(int) string
	Attempt            func(context.Context, AcquireSpec, string, string) (string, error)
	Prior              *wscompact.LeadSummary
	Log                func(string, string)
}
type summaryLadderResult struct {
	Summary        *wscompact.LeadSummary
	Accepted       bool
	Err            error
	Class, Outcome string
	Attempts       int
}

// runSummaryLadder owns no deadlines: external calls retain per-attempt budgets;
// Werk supplies its single watchdog-bounded context around this entire helper.
// The full-payload self attempt occupies step 2 even after a non-overflow primary
// rejection. Only a confirmed overflow of the last usable tuple permits shedding.
func runSummaryLadder(ctx context.Context, l summaryLadder) summaryLadderResult {
	r := summaryLadderResult{Class: "unavailable", Outcome: "mechanical"}
	log := func(step, class string) {
		if l.Log != nil {
			l.Log(step, class)
		}
	}
	if ctx.Err() != nil {
		r.Err, r.Class = ctx.Err(), "canceled"
		log("primary", r.Class)
		return r
	}
	full := l.Render(100)
	repairUsed := false
	attempt := func(spec AcquireSpec, role, step, prompt string, percent int) {
		if ctx.Err() != nil {
			r.Err, r.Class = ctx.Err(), "canceled"
			return
		}
		spec.summaryConsumer = true
		r.Attempts++
		raw, err := l.Attempt(ctx, spec, prompt, role)
		r.Err = err
		r.Summary, r.Accepted, r.Class = classifyPooledSummary(ctx, raw, err, nil, l.Prior)
		if !r.Accepted && err == nil && ctx.Err() == nil && !repairUsed {
			repairUsed = true
			// One repair attempt, including identical tuples; diagnostic is fixed text.
			log(step, "field=summary rule=nonempty_usable")
			r.Attempts++
			raw, err = l.Attempt(ctx, spec, prompt+string(rune(10))+"Repair summary: field=summary rule=nonempty_usable. Return a complete summary with useful content.", role)
			r.Err = err
			r.Summary, r.Accepted, r.Class = classifyPooledSummary(ctx, raw, err, nil, l.Prior)
		}
		detail := pooledSummaryFailureDetail(r.Class, err)
		if r.Class == "context overflow" {
			detail = fmt.Sprintf("context overflow attempt=%d retain=%d%%", r.Attempts, percent)
		}
		log(step, detail)
	}
	var usable *AcquireSpec
	if l.Primary != nil {
		usable = l.Primary
		attempt(*usable, "compaction", "primary", full, 100)
		if r.Accepted {
			r.Outcome = summarySuccessOutcome(r.Class, "pooled")
			return r
		}
	} else {
		log("primary", r.Class)
	}
	if ctx.Err() != nil {
		reason := "canceled"
		if errors.Is(context.Cause(ctx), errSummarySuperseded) {
			reason = "superseded"
		}
		log("fallback", "skipped:"+reason)
		return r
	}
	if r.Class == "rejected_summary" {
		return r
	}
	overflow := r.Class == "context overflow"
	if overflow || l.RetrySelfOnFailure || l.Primary == nil {
		reason := l.SkipSelfReason
		if l.Self == nil && reason == "" {
			reason = "no_self_tuple"
		}
		if reason == "" && l.Primary != nil && summaryTupleKey(*l.Primary) == summaryTupleKey(*l.Self) {
			reason = "same_tuple"
		}
		if reason != "" {
			log("fallback", "skipped:"+reason)
		} else {
			log("fallback", "attempted")
			usable = l.Self
			attempt(*usable, "compaction-self-fallback", "fallback result", full, 100)
			if r.Accepted {
				r.Outcome = summarySuccessOutcome(r.Class, "self_fallback")
				return r
			}
		}
	}
	if usable == nil || ctx.Err() != nil || r.Class != "context overflow" {
		return r
	}
	for _, percent := range wscompact.ShedPercents {
		if ctx.Err() != nil {
			return r
		}
		role := "compaction"
		if usable == l.Self {
			role = "compaction-self-fallback"
		}
		attempt(*usable, role, "shed", l.Render(percent), percent)
		if r.Accepted {
			r.Outcome = summarySuccessOutcome(r.Class, "pooled")
			if usable == l.Self {
				r.Outcome = summarySuccessOutcome(r.Class, "self_fallback")
			}
			return r
		}
		if ctx.Err() != nil || r.Class != "context overflow" {
			return r
		}
	}
	return r
}

// ContextOverflow is the typed-error seam used by the shared ladder.
func (e *backendTurnError) ContextOverflow() bool {
	return e.confirmedOverflow || overflowCode(e.Code) || overflowWireCode(e.Data)
}

func summarySuccessOutcome(class, normal string) string {
	if strings.HasPrefix(class, "pooled_salvaged") {
		return class
	}
	return normal
}
