package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsredact"
)

const (
	summaryRolePrimary   = "compaction"
	summaryFoldMaxPasses = 8
	// summaryRepairSuffix is the fixed prefix of every repair suffix. A typed
	// substantive rejection appends one bounded diagnostic clause after it,
	// and a key rejection then appends foldCanonicalKeyClause.
	summaryRepairSuffix        = "\nRepair summary: field=summary rule=nonempty_usable. Return one JSON object using only listed prose keys. For a non-empty delta, add a changed, nonblank detail from this window in a field the caller has not fixed."
	foldDiagnosticSuffixPrefix = " Previous reply rejected: "
	foldDiagnosticSuffixSuffix = "."
	foldWindowClose            = "</fold-window>"
)

// foldCanonicalKeyClause names the only keys a reply may use. It is fixed text
// built from wscompact.ProseFields, never from a rejected reply, and is never
// cut by maxFoldDiagnosticBytes.
var foldCanonicalKeyClause = func() string {
	fields := wscompact.ProseFields()
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.Key
	}
	return " Use only these keys: " + strings.Join(keys, ", ") + "."
}()

// foldRepairReserveBytes bounds the largest repair suffix and is charged by
// every planning and dispatch check, whether or not a retry happens.
var foldRepairReserveBytes = len(summaryRepairSuffix) + len(foldDiagnosticSuffixPrefix) + maxFoldDiagnosticBytes +
	len(foldDiagnosticSuffixSuffix) + len(foldCanonicalKeyClause)

// foldRepairReserveText stands in for the largest retry suffix when fixed
// text is measured in tokens: the fixed prefix, then plain ASCII filling the
// rest of foldRepairReserveBytes like the typed diagnostic it reserves.
var foldRepairReserveText = summaryRepairSuffix + strings.Repeat(" ", foldRepairReserveBytes-len(summaryRepairSuffix))

// foldRepairSuffixForDiagnostic builds the retry suffix charged against
// foldRepairReserveBytes everywhere. An empty diagnostic preserves the plain
// fixed suffix used for zero-delta and untyped schema/invalid_json retries.
func foldRepairSuffixForDiagnostic(diagnostic string) string {
	if diagnostic == "" {
		return summaryRepairSuffix
	}
	diagnostic = diagnostic[:min(len(diagnostic), maxFoldDiagnosticBytes)]
	return summaryRepairSuffix + foldDiagnosticSuffixPrefix + diagnostic + foldDiagnosticSuffixSuffix
}

// foldRepairSuffix is the suffix a rejection earns for every later retry in
// its window: the diagnostic suffix, plus the canonical key list after an
// unknown or duplicate key.
func foldRepairSuffix(diagnostic string, rejection error) string {
	suffix := foldRepairSuffixForDiagnostic(diagnostic)
	if foldRejectionNeedsKeys(rejection) {
		suffix += foldCanonicalKeyClause
	}
	return suffix
}

func foldPassLimit(passes int) int {
	if passes <= 0 {
		return summaryFoldMaxPasses
	}
	return min(passes, summaryFoldMaxPasses)
}

// The cold probe shares the overall deadline. Each pass is budgeted for the
// inference-attempt ceiling with full response-start and inference budgets,
// plus bounded headroom for fast repairs, transient retries and backoff.
// A slow failure can still exhaust the fold, which then falls back.
func summaryFoldBudget(passes int, responseStart, inference time.Duration) time.Duration {
	perPass := summaryFoldInferenceMaxAttempts*(responseStart+inference) + summaryFoldFastRetryHeadroom
	return summaryProbeTimeout + time.Duration(foldPassLimit(passes))*perPass
}

type summarySnapshotFields struct {
	PriorSummary *wscompact.SummarySnapshot `json:"prior_summary,omitempty"`
	Task         any                        `json:"task"` // External worker task string or werkSummaryTask.
	State        string                     `json:"state,omitempty"`
	HeldMail     *string                    `json:"held_mail,omitempty"`
}

type summaryFoldInput struct {
	Snapshot           summarySnapshotFields // Final projection, including the current prior.
	InitialTask        string                // Worker task without a later instruction, when different.
	Delta              *wscompact.FoldInput
	Seed, Hint, Secret string
	// Token accounting reads the dispatch overhead that next's overhead
	// argument counts in bytes. runSummaryFold sets both from the request.
	systemPrompt, responseSchema string
}

func (in summaryFoldInput) intermediateSnapshot() summarySnapshotFields {
	s := in.Snapshot
	s.State = ""
	if in.InitialTask != "" {
		s.Task = in.InitialTask
	}
	return s
}

// The external task has an additional local frame outside the shared set.
var workerTaskClose = regexp.MustCompile(`(?i)<(/\s*worker-task\s*)>`)

func escapeSummaryField(text string) string {
	return workerTaskClose.ReplaceAllString(wscompact.EscapeFramingCloseTags(text), "&lt;$1&gt;")
}

func summaryField(text, secret string) string {
	return escapeSummaryField(wscompact.Scrub(text, secret))
}

func summaryPriorSnapshot(s *wscompact.LeadSummary, secret string) *wscompact.SummarySnapshot {
	if s == nil {
		return nil
	}
	prose := make([]string, len(s.Prose))
	for i, text := range s.Prose {
		prose[i] = escapeSummaryField(text)
	}
	return wscompact.SnapshotFromSummary(&wscompact.LeadSummary{Prose: prose}, secret)
}

func newSummaryFoldInput(span *wscompact.FlatSpan, delta *wscompact.FoldInput, prior *wscompact.LeadSummary, hint, secret string, fields summarySnapshotFields) summaryFoldInput {
	fields.PriorSummary = summaryPriorSnapshot(prior, secret)
	in := summaryFoldInput{Snapshot: fields, Delta: delta, Hint: wscompact.HintSection(hint, secret), Secret: secret}
	if fields.PriorSummary == nil {
		in.Seed = priorCompactionOutputBlock(span)
	}
	return in
}

type summaryFold struct {
	Pool           SupervisorPool
	Request        EphemeralRequest
	Input          summaryFoldInput
	Explicit       *wscompact.LeadDraft   // Authoritative worker fields, including clears.
	Resolved       *wscompact.LeadSummary // Supplies the worker's resolved reread paths.
	MaxPasses      int
	AttemptTimeout time.Duration // Werk also bounds startup and queueing per attempt.
	Log            func(step, class string)
	// LiveTokens supplies the live credentials masked in every dispatched
	// prompt. Nil masks nothing.
	LiveTokens wsredact.LiveLookup
	// Sleep waits out retry backoff and returns ctx.Err() if ctx ends first.
	// Production folds use summaryFoldSleep; nil skips the wait.
	Sleep func(ctx context.Context, d time.Duration) error
}

type summaryFoldResult struct {
	Summary        *wscompact.LeadSummary
	Accepted       bool
	Err            error
	Class, Outcome string
	Attempts       int
	HadRejection   bool // A substantive rejection can be followed by a different repair error.
	Pass           int  // Completed windows on success. Failed folds publish no progress.
}

type summaryFoldWindow struct {
	Prompt                      string
	End, DeltaBytes, FixedBytes int
	Final                       bool
}

func foldWindowOpen(index, total int, final bool) string {
	mode := "intermediate"
	if final {
		mode = "final"
	}
	return fmt.Sprintf("<fold-window index=\"%d\" total=\"%d\" mode=\"%s\">\n", index, total, mode)
}

// foldFrame is one fixed prompt measured in bytes and EstimateTextTokens.
type foldFrame struct{ bytes, tokens int }

// next measures the actual encoded snapshot and framing with an empty delta.
// Next supplies the projected total for this suffix. Replan after a merge
// because replacing or clearing prior fields changes the available space.
// Every window satisfies both the byte cap (deltaCap and FoldBudget) and
// FoldTokenBudget of the fixed text's density-aware token estimate.
func (in summaryFoldInput) next(start, completed, tokens, overhead, deltaCap int) (summaryFoldWindow, bool) {
	index := completed + 1
	plain, final := in.fixedBytes(overhead)
	finalOpen := foldWindowOpen(index, index, true)
	intermediateOpen := foldWindowOpen(index, index, false)
	// The delta joins the body at a newline, so its tokens add to these.
	plainBody := wscompact.SummaryInput(in.intermediateSnapshot(), "", in.Seed)
	frame := func(bytes int, open, body string) foldFrame {
		return foldFrame{bytes, wscompact.EstimateJoinedTextTokens(
			in.systemPrompt, in.responseSchema, open, body, foldWindowClose, foldRepairReserveText)}
	}
	limits := func(fixed foldFrame) wscompact.FoldLimits {
		return wscompact.FoldLimits{
			Bytes:  min(deltaCap, wscompact.FoldBudget(tokens, fixed.bytes)),
			Tokens: wscompact.FoldTokenBudget(tokens, fixed.tokens),
		}
	}
	// FoldLimits reads Tokens <= 0 as unbounded, so an exhausted token
	// budget must stop here exactly like an exhausted byte budget.
	exhausted := func(l wscompact.FoldLimits) bool { return l.Bytes <= 0 || l.Tokens <= 0 }
	plan := func(fixed foldFrame) (wscompact.FoldWindow, bool) {
		budget := limits(fixed)
		// At the exact byte ceiling only a genuinely empty stream can fit.
		// A zero native allowance or a halved-to-zero retry must still stop.
		if exhausted(budget) {
			if deltaCap <= 0 || in.Delta.Len() != 0 || fixed.bytes != wscompact.MaxFoldInputBytes ||
				wscompact.FoldBudget(tokens, 0) < fixed.bytes || wscompact.FoldTokenBudget(tokens, 0) < fixed.tokens {
				return wscompact.FoldWindow{}, false
			}
		}
		return in.Delta.NextLimits(start, budget)
	}

	// Final-only state, task updates and hints must not lower the intermediate
	// preview threshold. Reject impossible final content even if a smaller
	// intermediate snapshot would allow the first pass to run.
	finalFixed := frame(final+len(finalOpen), finalOpen, wscompact.SummaryInput(in.Snapshot, in.Hint, in.Seed))
	if in.Delta.Len() > 0 && exhausted(limits(finalFixed)) {
		minimal := in
		minimal.Seed, minimal.Snapshot.PriorSummary = "", nil
		minimum := frame(in.minimumFinalBytes(overhead)+len(finalOpen), finalOpen,
			wscompact.SummaryInput(minimal.Snapshot, minimal.Hint, ""))
		if exhausted(limits(minimum)) {
			return summaryFoldWindow{}, false
		}
	}
	intermediate := frame(plain+len(intermediateOpen), intermediateOpen, plainBody)
	fixed := intermediate
	var w wscompact.FoldWindow
	var ok bool
	// A shorter final label can fit a suffix that intermediate framing splits.
	// Measure that candidate first, without rendering a discarded split. Keep
	// intermediate preview thresholds when the suffix still needs more passes.
	if lf, li := limits(finalFixed), limits(intermediate); !exhausted(lf) && (lf.Bytes > li.Bytes || lf.Tokens > li.Tokens) {
		w, ok = in.Delta.NextSingleLimits(start, lf)
		if ok {
			fixed = finalFixed
		}
	}
	if !ok && in.Delta.Len()-start > 1 {
		w, ok = plan(fixed)
	}
	if !ok || (w.End == in.Delta.Len() && fixed != finalFixed) {
		// The final frame may fit by a few bytes even if the intermediate
		// frame did not. Final-only fields can instead split the suffix again.
		fixed = finalFixed
		w, ok = plan(fixed)
		if !ok {
			return summaryFoldWindow{}, false
		}
		if w.End < in.Delta.Len() {
			li, lf := limits(intermediate), limits(fixed)
			if exhausted(li) || exhausted(lf) {
				return summaryFoldWindow{}, false
			}
			w, ok = in.Delta.SplitFinalLimits(start, li, lf)
			if !ok {
				return summaryFoldWindow{}, false
			}
			fixed = intermediate
		}
	}

	fixedBytes := fixed.bytes
	open, snapshot, hint := finalOpen, in.Snapshot, in.Hint
	if w.End < in.Delta.Len() {
		snapshot, hint = in.intermediateSnapshot(), ""
		open = foldWindowOpen(index, completed+w.Windows, false)
		// Only totals beyond the pass cap can need more than one digit.
		// Each replan here strictly increases the reserved header length.
		for plain+len(open) > fixed.bytes {
			fixed = frame(plain+len(open), open, plainBody)
			w, ok = plan(fixed)
			if !ok || w.End == in.Delta.Len() {
				return summaryFoldWindow{}, false
			}
			open = foldWindowOpen(index, completed+w.Windows, false)
		}
		fixedBytes = plain + len(open)
	}
	if len(w.Stream) > wscompact.MaxFoldInputBytes-fixedBytes {
		return summaryFoldWindow{}, false
	}
	body := wscompact.SummaryInput(snapshot, hint, in.Seed+w.Stream)
	prompt := open + body + foldWindowClose
	if foldInputBytes(overhead, len(prompt), foldRepairReserveBytes) != fixedBytes+len(w.Stream) {
		return summaryFoldWindow{}, false
	}
	return summaryFoldWindow{
		Prompt: prompt, End: w.End,
		DeltaBytes: len(w.Stream), FixedBytes: fixedBytes, Final: w.End == in.Delta.Len(),
	}, true
}

var errSummaryFoldBudget = errors.New("insufficient_budget")

// attempt dispatches basePrompt plus retrySuffix, appended exactly once here.
// The caller passes the two separately so dispatch never guesses whether a
// prompt already carries a (variable-length) repair suffix: the base must fit
// with the full reserve, and the actual suffix must fit within that reserve.
// Live values are masked last, over the whole prompt. The mask is shorter than
// a value, so the checked sizes still bound the request.
func (f summaryFold) attempt(ctx context.Context, basePrompt, retrySuffix string) (string, error) {
	req := f.Request
	if len(retrySuffix) > foldRepairReserveBytes ||
		foldInputBytes(len(req.Acquire.SystemPrompt), len(req.ResponseSchema), len(basePrompt), foldRepairReserveBytes) > wscompact.MaxFoldInputBytes ||
		foldInputBytes(len(req.Acquire.SystemPrompt), len(req.ResponseSchema), len(basePrompt), len(retrySuffix)) > wscompact.MaxFoldInputBytes {
		return "", errSummaryFoldBudget
	}
	req.Prompt = f.LiveTokens.Mask(basePrompt + retrySuffix)
	req.ResponseSchema = append(json.RawMessage(nil), req.ResponseSchema...)
	if f.AttemptTimeout <= 0 {
		return f.Pool.Execute(ctx, req)
	}
	attempt, cancel := context.WithTimeout(ctx, f.AttemptTimeout)
	defer cancel()
	raw, err := f.Pool.Execute(attempt, req)
	if ctx.Err() == nil && attempt.Err() != nil && !errors.Is(err, ErrResponseStartTimeout) && !errors.Is(err, ErrInferenceTimeout) {
		return "", ErrInferenceTimeout
	}
	return raw, err
}

func foldStopReason(ctx context.Context) string {
	switch {
	case errors.Is(context.Cause(ctx), errSummarySuperseded):
		return "superseded"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "fold_deadline"
	default:
		return "canceled"
	}
}

// runSummaryFold owns a single cursor and one prose chain. Only a complete
// final window can replace the caller's prepared deterministic fallback.
func runSummaryFold(ctx context.Context, f summaryFold) summaryFoldResult {
	r := summaryFoldResult{Class: "unavailable", Outcome: "mechanical"}
	step := "pass1"
	log := func(class string) {
		if f.Log != nil {
			f.Log(step, class)
		}
	}
	stopped := func() bool {
		if ctx.Err() == nil {
			return false
		}
		r.Err, r.Class = ctx.Err(), "canceled"
		log("stopped:" + foldStopReason(ctx))
		return true
	}
	if stopped() || f.Pool == nil || f.Request.Acquire.Harness == "" {
		return r
	}
	f.Request.Acquire.summaryConsumer = true
	f.Request.Attribution.Role = summaryRolePrimary
	spec := f.Request.Acquire
	insufficient := func() summaryFoldResult {
		r.Class = "insufficient_budget"
		log(r.Class)
		return r
	}
	f.Input.Delta = f.Input.Delta.WithLiveTokens(f.LiveTokens)
	overhead := foldInputBytes(len(spec.SystemPrompt), len(f.Request.ResponseSchema))
	f.Input.systemPrompt, f.Input.responseSchema = spec.SystemPrompt, string(f.Request.ResponseSchema)
	if !f.Input.canFit(overhead) {
		return insufficient()
	}
	window := resolveSummaryWindow(ctx, f.Pool, spec)
	deltaCap := wscompact.FoldBudget(window.Effective, 0)
	var prior *wscompact.LeadSummary
	start, completed := 0, 0
	for pass := 1; pass <= foldPassLimit(f.MaxPasses); pass++ {
		step = fmt.Sprintf("pass%d", pass)
		if stopped() {
			return r
		}
		w, ok := f.Input.next(start, completed, window.Effective, overhead, deltaCap)
		if stopped() {
			return r
		}
		if !ok {
			return insufficient()
		}
		if !w.Final && pass == foldPassLimit(f.MaxPasses) {
			r.Class = "pass_limit"
			log(r.Class)
			return r
		}
		if prior == nil {
			prior = f.Input.Snapshot.PriorSummary.Summary()
		}
		var merged *wscompact.LeadSummary
		var retries summaryRetryCounts
		// The most recent rejection in this window alone selects the suffix of
		// every later attempt; a transient or timeout retry never earns one.
		basePrompt, repairSuffix := w.Prompt, ""
		for attempt := 0; ; attempt++ {
			if attempt > 0 && foldInputBytes(overhead, len(basePrompt), foldRepairReserveBytes) > wscompact.MaxFoldInputBytes {
				return insufficient()
			}
			if stopped() {
				return r
			}
			diag := EphemeralFoldDiagnostics{
				ObservedWindow: window.Observed, EffectiveWindow: window.Effective, Source: window.Source,
				FixedBytes: w.FixedBytes, DeltaBytes: w.DeltaBytes,
				DeltaBudget: min(deltaCap, wscompact.FoldBudget(window.Effective, w.FixedBytes)),
				Pass:        pass, Attempt: attempt + 1,
			}
			merged, r.Class, r.Err = f.validatedAttempt(ctx, basePrompt, repairSuffix, prior, w.End > start, diag)
			if errors.Is(r.Err, errSummaryFoldBudget) {
				return insufficient()
			}
			r.Attempts++
			rejected := summaryRejected(r.Class)
			if rejected && w.End > start {
				r.HadRejection = true
			}
			if stopped() {
				return r
			}
			delay, retry := retries.next(ctx, r.Class, r.Err, attempt+1)
			if !retry {
				break
			}
			if rejected {
				log("field=summary rule=nonempty_usable")
				// Only a substantive typed rejection earns diagnostic feedback;
				// zero-delta and untyped schema/invalid_json retries stay plain.
				// Pass-level summaries below remain class-only.
				diagnostic := ""
				if w.End > start {
					diagnostic = foldDiagnostic(r.Err)
				}
				repairSuffix = foldRepairSuffix(diagnostic, r.Err)
			} else {
				log("retry " + pooledSummaryFailureDetail(r.Class, r.Err))
			}
			if delay > 0 && f.Sleep != nil {
				// An interrupted backoff ends the fold exactly like a cancel.
				if err := f.Sleep(ctx, delay); err != nil {
					if stopped() {
						return r
					}
					r.Err, r.Class = err, "canceled"
					log("stopped:canceled")
					return r
				}
			}
		}
		log(pooledSummaryFailureDetail(r.Class, r.Err))
		if stopped() {
			return r
		}
		if r.Class == "context overflow" {
			// Halve the actual failed delta even for an underfilled window.
			// Learn a conservative model ceiling from the usable allowance
			// alone so a long fixed prefix or a tiny tail cannot halve the
			// reserve. Neither cursor nor prior advances on overflow.
			// A confirmed token-count carrier tightens past halving; the
			// ratio is numeric-only and never carries message text.
			ratio := 0.5
			var carrier interface{ overflowTokens() (int, int, bool) }
			if errors.As(r.Err, &carrier) {
				if actual, limit, ok := carrier.overflowTokens(); ok {
					ratio = min(0.5, 0.85*float64(limit)/float64(actual))
				}
			}
			if ratio == 0.5 {
				deltaCap = w.DeltaBytes / 2
				window.Effective -= max(1, wscompact.EstimateTokens(wscompact.FoldBudget(window.Effective, w.FixedBytes)/2))
			} else {
				deltaCap = int(float64(w.DeltaBytes) * ratio)
				usable := wscompact.EstimateTokens(wscompact.FoldBudget(window.Effective, w.FixedBytes))
				window.Effective -= max(1, int(math.Ceil((1-ratio)*float64(usable))))
			}
			window.Source = "overflow"
			tightenSummaryWindow(f.Pool, spec, window.Effective)
			continue
		}
		if merged == nil {
			return r
		}
		completed++
		if w.Final {
			r.Summary, r.Accepted, r.Pass, r.Outcome = merged, true, completed, "pooled"
			if strings.HasPrefix(r.Class, "pooled_salvaged") {
				r.Outcome = r.Class
			}
			return r
		}
		start = w.End
		f.Input.Seed = ""
		f.Input.Snapshot.PriorSummary = summaryPriorSnapshot(merged, f.Input.Secret)
		prior = nil
	}
	r.Class = "pass_limit"
	log(r.Class)
	return r
}
