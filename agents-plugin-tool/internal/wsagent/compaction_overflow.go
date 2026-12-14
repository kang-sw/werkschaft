package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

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

// summaryPass is one row of the fixed D3 ladder.
type summaryPass struct {
	N     int  // 1..5
	Large bool // false: <= medium primary tuple; true: compaction-summary:large tuple
	Share int  // 1, 2 or 4 (newest 1/Share of the flattened delta byte mass)
}

// summaryPasses is the only delta reduction: no self tuple, no xlarge, no
// per-record clipping. Passes 2, 3 and 5 trim the oldest flattened events.
var summaryPasses = [...]summaryPass{{1, false, 1}, {2, false, 2}, {3, false, 4}, {4, true, 1}, {5, true, 2}}

// summaryLadderAttemptsPerPass covers the pass attempt plus its single repair.
const summaryLadderAttemptsPerPass = 2

// summaryLadderBudgetForPasses returns the ladder-wide wall-clock bound for n
// passes and their repairs at the supplied per-attempt budgets.
func summaryLadderBudgetForPasses(passes int, responseStart, inference time.Duration) time.Duration {
	if passes <= 0 {
		return 0
	}
	return time.Duration(passes*summaryLadderAttemptsPerPass) * (responseStart + inference)
}

// summaryLadderBudget is the ladder-wide wall-clock bound a caller applies
// around runSummaryLadder. It fits every pass and its repair at the supplied
// per-attempt response-start + inference budgets, so it only bounds the whole
// ladder and never preempts a pass the per-attempt budgets would still admit.
func summaryLadderBudget(responseStart, inference time.Duration) time.Duration {
	return summaryLadderBudgetForPasses(len(summaryPasses), responseStart, inference)
}

const (
	summaryRolePrimary = "compaction"
	summaryRoleLarge   = "compaction-large"
)

type summaryLadder struct {
	Primary   *AcquireSpec // <= medium tuple (small for small sessions); nil = tier unavailable
	Large     *AcquireSpec // compaction-summary:large tuple; nil = tier unavailable
	MaxPasses int          // > 0 caps executed (non-skipped) passes; <= 0 runs all passes
	Render    func(share int) (prompt string, omitted *wscompact.OmittedRange)
	// Attempt owns the per-pass response-start + inference budget.
	Attempt func(ctx context.Context, spec AcquireSpec, prompt, role string) (string, error)
	Prior   *wscompact.LeadSummary
	Log     func(step, class string)
}
type summaryLadderResult struct {
	Summary        *wscompact.LeadSummary
	Accepted       bool
	Err            error
	Class, Outcome string
	Attempts       int
	Pass           int                     // accepted pass number (0 when not accepted)
	Omitted        *wscompact.OmittedRange // omitted range of the accepted pass (nil for 1/1)
}

// summaryRejected classes are model responses that arrived but were unusable;
// they earn exactly one repair attempt within the same pass.
func summaryRejected(class string) bool {
	return class == "rejected_summary" || class == "invalid_json" || class == "schema_violation"
}

func ladderStopReason(ctx context.Context) string {
	reason := "canceled"
	if errors.Is(context.Cause(ctx), errSummarySuperseded) {
		reason = "superseded"
	} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = "ladder_deadline"
	}
	return reason
}

// runSummaryLadder runs the fixed D3 passes. It owns no deadlines: Attempt
// bounds each pass, and the caller bounds the whole ladder (summaryLadderBudget)
// and always lands on its deterministic fallback, on a fresh context, when the
// result is not accepted. Advancement: overflow, per-pass timeout or any other
// failure -> next pass; start failure or a nil tuple -> skip the rest of that
// tier (to Pass 4, or end after large); rejected -> one repair, then next pass;
// ladder context done -> stop; MaxPasses (> 0) -> stop after that many
// executed (non-skipped) passes once ctx.Err() has been checked.
func runSummaryLadder(ctx context.Context, l summaryLadder) summaryLadderResult {
	r := summaryLadderResult{Class: "unavailable", Outcome: "mechanical"}
	log := func(step, class string) {
		if l.Log != nil {
			l.Log(step, class)
		}
	}
	tierDown := map[bool]bool{}
	attemptedPasses := 0
	for _, pass := range summaryPasses {
		step := fmt.Sprintf("pass%d", pass.N)
		if ctx.Err() != nil {
			r.Summary, r.Accepted, r.Err, r.Class = nil, false, ctx.Err(), "canceled"
			log(step, "stopped:"+ladderStopReason(ctx))
			return r
		}
		if l.MaxPasses > 0 && attemptedPasses >= l.MaxPasses {
			return r
		}
		spec, role, outcome := l.Primary, summaryRolePrimary, "pooled"
		if pass.Large {
			spec, role, outcome = l.Large, summaryRoleLarge, "pooled_large"
		}
		if spec == nil || tierDown[pass.Large] {
			log(step, "skipped:unavailable")
			continue
		}
		attemptedPasses++
		prompt, omitted := l.Render(pass.Share)
		target := *spec
		target.summaryConsumer = true
		r.Attempts++
		raw, err := l.Attempt(ctx, target, prompt, role)
		r.Err = err
		r.Summary, r.Accepted, r.Class = classifyPooledSummary(ctx, raw, err, nil, l.Prior)
		if summaryRejected(r.Class) && ctx.Err() == nil {
			// One repair attempt per pass; the diagnostic is fixed text.
			log(step, "field=summary rule=nonempty_usable")
			r.Attempts++
			raw, err = l.Attempt(ctx, target, prompt+string(rune(10))+"Repair summary: field=summary rule=nonempty_usable. Return a complete summary with useful content.", role)
			r.Err = err
			r.Summary, r.Accepted, r.Class = classifyPooledSummary(ctx, raw, err, nil, l.Prior)
		}
		detail := pooledSummaryFailureDetail(r.Class, err)
		if r.Class == "context overflow" {
			detail = fmt.Sprintf("context overflow attempt=%d share=1/%d", r.Attempts, pass.Share)
		}
		log(step, detail)
		if r.Accepted {
			r.Outcome = summarySuccessOutcome(r.Class, outcome)
			r.Pass, r.Omitted = pass.N, omitted
			return r
		}
		if r.Class == "start_failed" {
			tierDown[pass.Large] = true
		}
	}
	// If the final pass (pass 5) itself ended with ctx.Err(), there is no next
	// iteration to emit stopped:<reason>; log it here so large-only and full
	// ladders still record ladder_deadline / canceled / superseded.
	if ctx.Err() != nil {
		r.Summary, r.Accepted, r.Err, r.Class = nil, false, ctx.Err(), "canceled"
		log(fmt.Sprintf("pass%d", summaryPasses[len(summaryPasses)-1].N), "stopped:"+ladderStopReason(ctx))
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
