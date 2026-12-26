package wsdoc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// GitRunner is the minimal git surface the mutation helpers need. It matches
// wsgit.Runner so callers can pass wsgit.ExecRunner{} without wsdoc importing
// wsgit (which would invert the package dependency direction).
type GitRunner interface {
	RunGit(ctx context.Context, root string, args ...string) ([]byte, error)
}

type TicketCloseOptions struct {
	TicketStem string
	Status     string // "done" | "dropped"
	Resolution string // optional
	Today      string // YYYY-MM-DD, caller-supplied for testability
	// Env is the environment a sparse-checkout scope's git runs on; nil
	// means this process's own.
	Env []string
	// Plain marks root as a plain folder (Git explicitly reports no
	// repository; the caller resolves it): the move is a filesystem rename
	// and runner is never called.
	Plain bool
}

type TicketMoveOptions struct {
	TicketStem string
	To         string           // "idea" | "todo" | "ready"
	SageReview SageReviewConfig // resolved per-stage sage review config
	Today      string           // YYYY-MM-DD; when set, a ready/ landing writes `promoted: <Today>`
	Env        []string         // see TicketCloseOptions.Env
	Plain      bool             // see TicketCloseOptions.Plain
}

type TicketMutateResult struct {
	OldPath string
	NewPath string
	Tip     string

	// ReadySageGateUnresolved reports that a tickets.move landed at ready/
	// with at least one required sage-review stage still in a non-terminal
	// posture (unreviewed or blocked), so the ready-landing sage-gate reminder
	// applies. A move whose required stages are already completed or skipped
	// leaves it false, letting the MCP layer omit the redundant gate reminder.
	// Only TicketsMove sets it; TicketsClose and every error-path construction
	// leave it false. It is a plain Go field (the struct carries no JSON tags
	// and is never marshalled — it is rendered to text by the MCP layer), so
	// adding it is T0-transparent on the wire.
	ReadySageGateUnresolved bool

	// PartialMutationNotice is populated on the error paths that reject after
	// a source write already landed.
	//
	// The first is TicketsMove's non-ready
	// upward-move error path (idea -> todo, or a demote/re-promote round
	// trip re-entering todo), where blockedUpwardMoveError rejects a
	// required stage left in the "blocked" posture. prepareSageReviewForUpwardMove
	// already persisted the resolved sage-review-design/-completeness
	// frontmatter (self-healing legacy migration or posture normalization)
	// before that rejection runs, so the file on disk has changed even
	// though the call errors. A caller that sees a non-empty error AND a
	// non-empty PartialMutationNotice must not treat the file as
	// unchanged: a retry will not find the pre-call frontmatter.
	//
	// The ready-landing path (to == "ready") never populates this field for a
	// posture reason: that rejection was relocated to ws/git.commit's
	// ready-sage-posture guardrail (see blockedUpwardMoveError's doc
	// comment), so TicketsMove only emits a soft warning there and never
	// blocks — there is no write-then-reject window to report.
	//
	// The second is a git move (or, landing at ready/, the promoted: stamp
	// write) that fails after those writes, and it is reported only when a
	// sparse-checkout scope is active AND the file really differs from its
	// pre-call bytes (or, unscoped, when restoring them failed). The text names
	// only the writes that changed bytes: the sage postures, the promoted:
	// stamp, or both (settleMoveNotice). Both conditions are load-bearing: with
	// the filter off this field stays empty exactly as before this feature
	// existed (the ticket's byte-identical constraint), and a content-identical
	// re-persist never claims a change it did not make. The window it does
	// cover is the residual sparse-checkout case on git < 2.42, where
	// check-rules is absent so the destination pre-flight fails open. A scope
	// refusal caught by the pre-flight is NOT one of these: it runs before the
	// first write and is a true no-op, so it returns an empty result.
	PartialMutationNotice string

	// ReverseDependents lists open tickets whose blocked-by names the stem a
	// tickets.close just closed. TicketsClose never fills it: the MCP close
	// handler populates it after releasing the mutation lock (bounded,
	// fail-open FindOpenReverseDependents scan) and formatTicketMutate renders
	// it. Go-only like the fields above; empty means no extra output lines.
	ReverseDependents []ReverseDependent
}

// statusDirs maps a status token to its tickets-relative directory name.
var statusDirs = map[string]string{
	"idea":     "idea",
	"todo":     "todo",
	"ready":    "ready",
	".done":    ".done",
	".dropped": ".dropped",
}

func TicketsClose(root string, runner GitRunner, opts TicketCloseOptions) (TicketMutateResult, error) {
	stem := strings.TrimSpace(opts.TicketStem)
	if !ticketStemRE.MatchString(stem) {
		return TicketMutateResult{}, fmt.Errorf("stem must be a ticket stem")
	}

	status := strings.TrimSpace(opts.Status)
	var targetDir, dateField string
	switch status {
	case "done":
		targetDir = ".done"
		dateField = "completed"
	case "dropped":
		targetDir = ".dropped"
		dateField = "dropped"
	default:
		return TicketMutateResult{}, fmt.Errorf("status must be done or dropped")
	}

	scope := newTicketScopeEnv(root, opts.Env)
	oldPath, curStatus, hidden, err := findTicketPath(root, scope, stem)
	if err != nil {
		return TicketMutateResult{}, err
	}
	// Status preconditions first: an already-closed hidden stem gets the more
	// actionable "already closed" answer, since widening the scope would not
	// make the close succeed.
	if curStatus == ".done" || curStatus == ".dropped" {
		return TicketMutateResult{}, fmt.Errorf("ticket already closed: %s is in %s", stem, curStatus)
	}
	newPath := ticketRelPath(targetDir, stem)
	// Both scope pre-flights run before any source write, which is what makes
	// the refusal a genuine no-op. Ordering matters here more than in
	// TicketsMove: the writes below are non-idempotent (appendResolution
	// unconditionally appends a `## Resolution` section), so a refusal landing
	// after them would make the message's own widen-then-retry remedy corrupt
	// the ticket with a duplicate section.
	if hidden {
		// Under atomicGitMove a hidden source fails at `git add`, one step
		// earlier than a hidden destination, and both surface as the same
		// localized git advice text - so it is classified here instead.
		return TicketMutateResult{}, scopeBlockedMoveError("source ticket", oldPath)
	}
	if err := scopeDestinationError(scope, newPath); err != nil {
		return TicketMutateResult{}, err
	}
	if err := destinationDirError(root, newPath); err != nil {
		return TicketMutateResult{}, err
	}

	absOld := filepath.Join(root, filepath.FromSlash(oldPath))
	// Captured only under an active scope, which is the only configuration whose
	// git move can still fail after these writes for a scope reason (git < 2.42,
	// where the destination pre-flight fails open). With the filter off this
	// costs nothing and the error return below stays exactly today's.
	before := captureTicketBytes(scope, absOld)
	// Without a scope there is no notice channel, so a move failing after the
	// writes below restores these bytes instead (rollbackTicketWrites).
	original := captureUnscopedTicketBytes(scope, absOld)
	if err := writeFrontmatterField(absOld, map[string]string{dateField: opts.Today}); err != nil {
		return TicketMutateResult{}, err
	}
	if resolution := strings.TrimSpace(opts.Resolution); resolution != "" {
		if err := appendResolution(absOld, opts.Today, resolution); err != nil {
			// The close-date write above landed; report it exactly as a failed
			// move does when it cannot be undone.
			if ticketBytesChanged(absOld, before) || !rollbackTicketWrites(root, runner, opts.Plain, oldPath, original) {
				return TicketMutateResult{PartialMutationNotice: "the close date was already written to " + oldPath + " before appending the `## Resolution` section failed; the ticket was not moved."}, err
			}
			return TicketMutateResult{}, err
		}
	}

	if err := moveTicket(root, scope, runner, opts.Plain, oldPath, newPath); err != nil {
		// A write above landed, so this is a write-then-reject: the caller must
		// not treat the file as unchanged, and must not blind-retry a
		// non-idempotent appendResolution. Reported only when the file really
		// differs, so the notice never claims a change a content-identical
		// re-write did not make.
		if ticketBytesChanged(absOld, before) {
			return TicketMutateResult{PartialMutationNotice: partialCloseNotice(oldPath, opts.Resolution)}, err
		}
		if !rollbackTicketWrites(root, runner, opts.Plain, oldPath, original) {
			return TicketMutateResult{PartialMutationNotice: partialCloseNotice(oldPath, opts.Resolution)}, err
		}
		return TicketMutateResult{}, err
	}
	result := TicketMutateResult{OldPath: oldPath, NewPath: newPath}
	// Soft, non-blocking tip only (must-not-forget SOFT seed) — reuses
	// tickets_verify.go's ticketUnresolvedPhaseWarning so the phase/Result
	// scan logic is not duplicated between tickets.close and tickets.verify's
	// .done/.dropped branch.
	if raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(newPath))); err == nil {
		if warning := ticketUnresolvedPhaseWarning(string(raw), true); warning != "" {
			result.Tip = AppendTip(result.Tip, warning)
		}
	}
	return result, nil
}

func TicketsMove(root string, runner GitRunner, opts TicketMoveOptions) (TicketMutateResult, error) {
	stem := strings.TrimSpace(opts.TicketStem)
	if !ticketStemRE.MatchString(stem) {
		return TicketMutateResult{}, fmt.Errorf("stem must be a ticket stem")
	}

	to := strings.TrimSpace(opts.To)
	switch to {
	case "idea", "todo", "ready":
	default:
		return TicketMutateResult{}, fmt.Errorf("to must be idea, todo, or ready")
	}

	scope := newTicketScopeEnv(root, opts.Env)
	oldPath, curStatus, hidden, err := findTicketPath(root, scope, stem)
	if err != nil {
		return TicketMutateResult{}, err
	}
	// Status preconditions before the scope checks — see TicketsClose.
	if curStatus == to {
		return TicketMutateResult{}, fmt.Errorf("ticket already at status %s: %s", to, stem)
	}
	if curStatus == ".done" || curStatus == ".dropped" {
		return TicketMutateResult{}, fmt.Errorf("ticket is closed (%s); reopen is out of scope", curStatus)
	}
	// Non-implementation categories (epic, research, workset) are board
	// artifacts, never execution targets, so they never enter ready/ — the
	// implementation queue lead-run drains. Like TicketCreate, this rejects
	// board artifacts: without it a stray tickets.move(epic, to:
	// "ready") would succeed against the prose bar and hand a worker an epic.
	// Placed before any write so the rejection is a genuine no-op. sage_gate is
	// decoupled from this path (see tickets_sage.go's epic-at-ready branch), so
	// barring the move here leaves a direct sage_gate(epic, landing: "ready")
	// reachable and design-only.
	if to == "ready" {
		if match := ticketCategoryRE.FindStringSubmatch(stem); len(match) == 2 && nonImplementationCategories[match[1]] {
			return TicketMutateResult{}, fmt.Errorf("%s tickets never enter ready/: %s is a %s ticket, a board artifact rather than an execution target; ready/ is the implementation queue", match[1], stem, match[1])
		}
		// Promotion closure: a typed blocked-by prerequisite must already be in
		// ready/ or .done/ before the consumer lands. Placed before any write so
		// the refusal is a genuine no-op. Status-only by design — the
		// phase-granular ### Result predicate is the dispatch gate's job, and the
		// same-batch case stays with the promotion playbook.
		if err := blockedByPromotionError(root, scope, filepath.Join(root, filepath.FromSlash(oldPath))); err != nil {
			return TicketMutateResult{}, err
		}
		// A pending Open Decision Queue section holds unsettled items; a worker
		// reading it in ready/ would take them as decisions. Refused before any
		// write, like the checks above.
		if hasOpenDecisionQueue(filepath.Join(root, filepath.FromSlash(oldPath))) {
			return TicketMutateResult{}, fmt.Errorf("%s %s to ready/", openDecisionQueueRefusal, stem)
		}
	}
	newPath := ticketRelPath(to, stem)
	// Both scope pre-flights run before prepareSageReviewForUpwardMove, which
	// persists sage-review frontmatter at settlement boundaries. Refusing after
	// that write would leave the working tree dirty while the caller was told
	// the call was a no-op.
	if hidden {
		// This case only becomes reachable because tickets.status now resolves
		// hidden stems, so a caller can name a ticket it cannot see.
		return TicketMutateResult{}, scopeBlockedMoveError("source ticket", oldPath)
	}
	if err := scopeDestinationError(scope, newPath); err != nil {
		return TicketMutateResult{}, err
	}
	if err := destinationDirError(root, newPath); err != nil {
		return TicketMutateResult{}, err
	}

	absOld := filepath.Join(root, filepath.FromSlash(oldPath))
	if to == "ready" {
		if err := invalidRouteFactValues(absOld, stem); err != nil {
			return TicketMutateResult{}, err
		}
	}
	// See TicketsClose: scope-gated capture, so the filter-off path pays nothing
	// and its git-move failure returns exactly today's empty result.
	before := captureTicketBytes(scope, absOld)

	designRequired, completenessRequired := sageReviewStageRequirement(stem)
	settlesReview := isUpwardMove(curStatus, to) && (to == "ready" || (designRequired && !completenessRequired))
	var readySageWarning string
	var readySageGateUnresolved bool
	// partial tracks which writes this call actually changed, so a
	// write-then-reject notice names exactly those (see settleMoveNotice).
	var partial settleMoveWrites
	// The only writes before the move are the settlement and the ready-landing
	// promoted: stamp below; see TicketsClose for why an unscoped move
	// restores them on failure.
	var original []byte
	if settlesReview {
		original = captureUnscopedTicketBytes(scope, absOld)
		postures, changed, err := prepareSageReviewForUpwardMove(absOld, stem, opts.SageReview)
		if err != nil {
			return TicketMutateResult{}, err
		}
		// Remembered for the failure paths below: these are the values this
		// call persisted, as opposed to whatever the file happens to carry.
		partial.postures, partial.posturesChanged = postures, changed
		if to == "ready" {
			// Recompute the ready-landing problem set from the postures
			// prepareSageReviewForUpwardMove already resolved and persisted,
			// rather than have that function build the warning itself — it
			// no longer needs to know the destination status at all (see its
			// doc comment). readyPostureProblems stays the single pure
			// implementation of "which stage(s) are non-terminal", shared
			// with tickets_verify.go's hard guardrail.
			designRequired, completenessRequired := sageReviewStageRequirement(stem)
			problems := readyPostureProblems(designRequired, postures.Design, completenessRequired, postures.Completeness)
			readySageWarning = readySagePostureWarning(problems, opts.Env)
			// The same problem set drives the MCP layer's ready-landing
			// next_instruction: a non-empty set means the sage-review gate is
			// still unresolved, so the reminder applies; an empty set (every
			// required stage already completed/skipped) leaves the flag false so
			// the redundant reminder is omitted. Reuses `problems` — no extra
			// I/O and no second readiness computation.
			readySageGateUnresolved = len(problems) > 0
		} else if err := blockedUpwardMoveError(postures); err != nil {
			// Epic idea -> todo settlement keeps its blocked-design guard.
			// prepareSageReviewForUpwardMove already wrote the resolved
			// postures to disk above (self-healing legacy migration or
			// posture-normalization write), so this rejection is a
			// write-then-reject, not a no-op-then-reject: report it via
			// PartialMutationNotice so the caller knows a retry will not
			// find an unchanged file.
			return TicketMutateResult{PartialMutationNotice: sageReviewPostureTip(postures)}, err
		}
	}

	// promoted: is frontmatter-only (sage body digests ignore it) and is
	// written inside the settle window so the rollback `original` captured
	// above covers it. Every to==ready move from idea/todo is upward, so
	// settlesReview is true here; an empty Today writes nothing.
	if to == "ready" && settlesReview && strings.TrimSpace(opts.Today) != "" {
		promoted := strings.TrimSpace(opts.Today)
		changed, err := writeFrontmatterFieldChanged(absOld, map[string]string{"promoted": promoted})
		if err != nil {
			// Same two guards as the git-move failure below.
			if ticketBytesChanged(absOld, before) || !rollbackTicketWrites(root, runner, opts.Plain, oldPath, original) {
				return TicketMutateResult{PartialMutationNotice: settleMoveNotice(partial)}, err
			}
			return TicketMutateResult{}, err
		}
		if changed {
			partial.promoted = promoted
		}
	}

	if err := moveTicket(root, scope, runner, opts.Plain, oldPath, newPath); err != nil {
		// Two guards, both required. ticketBytesChanged keeps the notice to a
		// file this call actually changed: reading the postures back off disk
		// (the previous shape) reported every ticket that merely *carries*
		// postures, including one whose required stages were re-persisted
		// byte-identically. And settleMoveNotice names only the writes that
		// changed bytes (postures from prepareSageReviewForUpwardMove's return,
		// not a re-read; the promoted: stamp when it moved), so the text cannot
		// describe a stage this call never touched or omit one it did.
		if ticketBytesChanged(absOld, before) {
			return TicketMutateResult{PartialMutationNotice: settleMoveNotice(partial)}, err
		}
		if settlesReview && !rollbackTicketWrites(root, runner, opts.Plain, oldPath, original) {
			return TicketMutateResult{PartialMutationNotice: settleMoveNotice(partial)}, err
		}
		return TicketMutateResult{}, err
	}

	result := TicketMutateResult{OldPath: oldPath, NewPath: newPath, ReadySageGateUnresolved: readySageGateUnresolved}
	if settlesReview {
		postures := currentSageReviewPostures(filepath.Join(root, filepath.FromSlash(newPath)), stem)
		if tip := sageReviewPostureTip(postures); tip != "" {
			result.Tip = AppendTip(result.Tip, tip+epicSkippedDesignNote(designRequired, completenessRequired, postures.Design))
		}
	}
	if to == "ready" {
		if missingRouteFacts(filepath.Join(root, filepath.FromSlash(newPath)), stem) {
			result.Tip = AppendTip(result.Tip, routeFactsMoveTip)
		}
		// Soft warning only: ws/tickets.verify / ws/git.commit's
		// ready-sage-posture guardrail is the sole HARD enforcement point
		// (single chokepoint) — this call never blocks the move itself.
		if readySageWarning != "" {
			result.Tip = AppendTip(result.Tip, readySageWarning)
		}
		// Promotion-time dependency advisory: the closure above already refused
		// the idea/todo cases, so this soft layer covers only the in-between it
		// allows — a typed blocked-by prerequisite in ready/ but not yet
		// code-landed. Non-blocking; fails open on a scan error since the
		// dispatch gate backstops the hard cases.
		if warning, werr := blockedByPromotionWarning(opts.Env, root, filepath.Join(root, filepath.FromSlash(newPath))); werr == nil && warning != "" {
			result.Tip = AppendTip(result.Tip, warning)
		}
	}
	return result, nil
}

// settleMoveWrites records what TicketsMove's pre-move writes changed on disk.
type settleMoveWrites struct {
	postures        sageReviewPostures
	posturesChanged bool
	promoted        string // the promoted: date, set only when that write changed bytes
}

// settleMoveNotice is the PartialMutationNotice for a move that failed after
// its pre-move writes: it names the sage postures only when their write
// changed bytes, and the promoted: stamp when that write did. When the file
// changed but neither write reports a change (e.g. a failed write left it
// unreadable or truncated), it says so without attributing a field.
func settleMoveNotice(w settleMoveWrites) string {
	var notice string
	if w.posturesChanged {
		notice = sageReviewPostureTip(w.postures)
	}
	if w.promoted != "" {
		notice = AppendTip(notice, "promoted: "+w.promoted+" written.")
	}
	if notice == "" {
		notice = "the ticket file changed before the move failed."
	}
	return notice
}

// AppendTip joins advisory tip messages so multiple warnings from independent
// checks all remain visible in the response instead of overwriting each other.
// Exported so the MCP layer's post-unlock ready-landing advisories share the
// same join rule.
func AppendTip(existing, addition string) string {
	if existing == "" {
		return addition
	}
	if addition == "" {
		return existing
	}
	return existing + " " + addition
}

// ticketCategoryRE extracts the category token from a ticket stem
// (YYMMDD-<category>-<slug>), mirroring the ticket-authoring convention.
var ticketCategoryRE = regexp.MustCompile(`^\d{6}-([a-z]+)-`)

// nonImplementationCategories are the ticket categories that never carry
// implementation phases: an epic decomposes into children, and research and
// legacy workset tickets are board artifacts. Checks that only make sense for a
// ticket that will actually be routed and implemented skip these. TicketsMove
// and TicketCreate also read this set to reject board artifacts at ready/.
var nonImplementationCategories = map[string]bool{
	"epic":     true,
	"research": true,
	"workset":  true,
}

// invalidRouteFactValues validates present enum values while preserving the
// existing missing-section advisory and non-implementation category exemptions.
func invalidRouteFactValues(path, stem string) error {
	match := ticketCategoryRE.FindStringSubmatch(stem)
	if len(match) == 2 && nonImplementationCategories[match[1]] {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, facts := ticketRouteFacts(string(raw))
	if err := ValidateRouteFactValues(facts); err != nil {
		return fmt.Errorf("invalid %s: %w", RouteFactsHeading, err)
	}
	return nil
}

// TicketOwesRouteFacts reports whether a ticket of this stem is routed and
// implemented, so a ready/ copy of it must carry a `## Route Facts` section.
// Epic, research and workset tickets are board artifacts and owe none.
func TicketOwesRouteFacts(stem string) bool {
	match := ticketCategoryRE.FindStringSubmatch(stem)
	return len(match) != 2 || !nonImplementationCategories[match[1]]
}

// missingRouteFacts reports whether a ticket landing in ready/ owes a
// `## Route Facts` section and does not have one. Value validation is a
// separate check. A ticket with no implementation phases is never routed, so
// it has no facts to carry.
func missingRouteFacts(ticketAbsPath, stem string) bool {
	match := ticketCategoryRE.FindStringSubmatch(stem)
	if len(match) == 2 && nonImplementationCategories[match[1]] {
		return false
	}
	raw, err := os.ReadFile(ticketAbsPath)
	if err != nil {
		// Unreadable is not "missing": the callers that reach here already
		// surface a file-level failure of their own, and refusing a promotion
		// on an I/O error would misname the problem.
		return false
	}
	present, _ := ticketRouteFacts(string(raw))
	return !present
}

// openDecisionQueueRefusal is the tickets.move refusal text; the sage_gate
// stop instruction states the same remedy.
const openDecisionQueueRefusal = "ticket has a pending ## Open Decision Queue section; its items are unsettled working state, not decisions. Settle the queue (announced defaults and technical decisions acknowledged, every policy question settled), move each settled item into its home section, and delete the section before promoting"

// hasOpenDecisionQueue reports whether a ticket carries a pending
// `## Open Decision Queue` section. The match is the exact level-2 line
// (trailing whitespace allowed, no leading indentation) outside fenced code
// blocks, so a ticket quoting the heading in an example fence is not refused.
// The section is refused whatever its item statuses: settled items leave it,
// so any section still present is unsettled state a worker would otherwise
// read as decisions. An unreadable file is not "pending": the callers surface
// their own file-level failure (see missingRouteFacts).
func hasOpenDecisionQueue(ticketAbsPath string) bool {
	raw, err := os.ReadFile(ticketAbsPath)
	if err != nil {
		return false
	}
	return containsOpenDecisionQueue(string(raw))
}

// routeFactsMoveTip is the soft counterpart to the SageGate refusal, attached
// to a ready/ move so a lead calling tickets.move directly still learns the
// ticket cannot be routed yet.
const routeFactsMoveTip = "No ## Route Facts section; the implementation route reads its facts from that section, so populate it before dispatching a worker."

// statusRank orders the active status axis idea < todo < ready so a move toward
// a higher rank counts as upward (promotion).
func statusRank(status string) int {
	switch status {
	case "idea":
		return 0
	case "todo":
		return 1
	case "ready":
		return 2
	default:
		return -1
	}
}

func isUpwardMove(from, to string) bool {
	fr, tr := statusRank(from), statusRank(to)
	if fr < 0 || tr < 0 {
		return false
	}
	return tr > fr
}
