package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsreview"
)

type ticketsCloseReviewGate struct {
	Phase      string
	Resolution string
	StatusLine string
}

func (g *ticketsCloseReviewGate) text() string {
	if g == nil {
		return ""
	}
	var b strings.Builder
	if g.StatusLine != "" {
		b.WriteString(g.StatusLine)
		if !strings.HasSuffix(g.StatusLine, "\n") {
			b.WriteByte('\n')
		}
	}
	if g.Phase != "" {
		fmt.Fprintf(&b, "review_phase: %s (resolution: %s)\n", g.Phase, g.Resolution)
	}
	return b.String()
}

func ticketsCloseSessionKey(args map[string]any, callerKey string) string {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	if key == "" {
		key = strings.TrimSpace(callerKey)
	}
	return key
}

// ticketsCloseReviewGateOverrideBoundRefusal enforces the connection-bound key
// equality rule before the override can reach authorization, audit, or writes.
func (s *Server) ticketsCloseReviewGateOverrideBoundRefusal(args map[string]any, callerKey string) error {
	key := ticketsCloseSessionKey(args, callerKey)
	if bound := strings.TrimSpace(s.connectionSessionKey()); bound != "" && key != bound {
		return fmt.Errorf("tickets.close refused: review_gate_override requires the connection-bound session_key; the supplied key does not match this connection's bound session key")
	}
	return nil
}

func (s *Server) checkTicketsCloseReviewGate(ctx context.Context, root string, args map[string]any, callerKey, stem, status string, plain bool) (*ticketsCloseReviewGate, error) {
	stem = strings.TrimSpace(stem)
	status = strings.TrimSpace(status)
	if status != "done" || !wsdoc.ValidTicketStem(stem) {
		return nil, nil
	}
	sessionKey := ticketsCloseSessionKey(args, callerKey)
	override := boolArgument(args["review_gate_override"])
	var overrideReason, actorReplyID, actorScope string
	if override {
		if err := s.ticketsCloseReviewGateOverrideBoundRefusal(args, callerKey); err != nil {
			return nil, err
		}
		var err error
		overrideReason, actorReplyID, actorScope, err = s.authorizeTicketsCloseReviewGateOverride(args, sessionKey)
		if err != nil {
			return nil, err
		}
	}
	resolver := s.sessionResolver(sessionKey, builtinConfigDefaults())
	resolvedPhase, err := resolver.Get(sessionKey, wsconfig.ItemReviewPhase)
	if err != nil {
		return nil, fmt.Errorf("tickets.close refused: resolve review_phase: %w", err)
	}
	phase := normalizeReviewPhase(resolvedPhase.Value)
	gate := &ticketsCloseReviewGate{Phase: phase, Resolution: string(resolvedPhase.Scope)}
	if gate.Resolution == "" {
		gate.Resolution = string(wsconfig.ScopeBuiltin)
	}
	if plain {
		gate.StatusLine = "review-receipt: auto-allowed plain-folder (skipped: no Git branch or commit lineage)"
		return gate, nil
	}
	if phase == "off" {
		gate.StatusLine = "review-receipt: auto-allowed review_phase=off"
		return gate, nil
	}

	runner := s.gitRunner()
	branch, head, err := reviewAttachedBranchHead(ctx, runner, root)
	if err != nil {
		return nil, fmt.Errorf("tickets.close refused: review receipt gate could not inspect the current branch: %w; retry on an attached branch (a detached HEAD cannot be audited or matched to a review receipt)", err)
	}
	baseBranch := ""
	if mergeRoot, _, ok := parseImplBranchRoot(branch); ok && mergeRoot != "" && mergeRoot != branch {
		baseBranch = mergeRoot
	}
	if baseBranch != "" {
		if pure, pureErr := wsreview.PureDocsRange(ctx, runner, root, baseBranch, head); pureErr == nil && pure {
			gate.StatusLine = fmt.Sprintf("review-receipt: auto-allowed pure-docs (branch %s base %s head %s has only internal documentation changes)", branch, baseBranch, head)
			return gate, nil
		}
	}

	if override {
		store, storeDir, storeErr := s.reviewEvidenceStore(ctx, root)
		if storeErr != nil {
			return nil, fmt.Errorf("tickets.close refused: review_gate_override audit store clone-local project store %s unavailable: %w; no ticket changes were made; retry after store contention clears or use a same-daemon authenticated read-only reviewer to emit review.receipt", reviewGateStoreScope(storeDir), storeErr)
		}
		createdAt := time.Now().UTC().Format(time.RFC3339)
		if s.sessions != nil {
			createdAt = s.sessions.clock().UTC().Format(time.RFC3339)
		}
		writeCtx, writeCancel := context.WithTimeout(ctx, reviewEvidenceDeadline)
		writeErr := store.RecordReviewGateOverride(writeCtx, wsdostate.ReviewGateOverride{
			TicketStem:   stem,
			Branch:       branch,
			Head:         head,
			ActorReplyID: actorReplyID,
			ActorScope:   actorScope,
			Reason:       overrideReason,
			CreatedAt:    createdAt,
		})
		writeCancel()
		if writeErr != nil {
			return nil, fmt.Errorf("tickets.close refused: review_gate_override audit write to clone-local project store %s failed: %w; no ticket changes were made; retry after store contention clears or use a same-daemon authenticated read-only reviewer to emit review.receipt", reviewGateStoreScope(storeDir), writeErr)
		}
		gate.StatusLine = "review-receipt: overridden by lead: " + overrideReason
		return gate, nil
	}

	store, storeDir, storeErr := s.reviewEvidenceStore(ctx, root)
	if storeErr != nil {
		return nil, ticketsCloseReviewGateRefusal([]string{
			fmt.Sprintf("clone-local project store %s unavailable while checking review evidence: %v", reviewGateStoreScope(storeDir), storeErr),
		}, storeDir, stem, branch, head)
	}
	provCtx, provCancel := context.WithTimeout(ctx, reviewEvidenceDeadline)
	provRows, provErr := store.LookupCommitProvenance(provCtx, []string{head})
	provCancel()
	implementerIDs := map[string]struct{}{}
	provDiag := ""
	if provErr != nil {
		provDiag = fmt.Sprintf("read HEAD %s commit_provenance from clone-local project store %s failed: %v", head, reviewGateStoreScope(storeDir), provErr)
	} else if prov, found := provRows[head]; !found {
		provDiag = fmt.Sprintf("HEAD %s has no commit_provenance row in the clone-local project store; re-commit via ws/git.commit or use lead review_gate_override: true with a nonblank reason", head)
	} else {
		implementerIDs = s.reviewIdentityIDsForReplyID(prov.ReplyID)
		if len(implementerIDs) == 0 {
			provDiag = fmt.Sprintf("HEAD %s commit_provenance row has no valid canonical implementer reply-id; re-commit via ws/git.commit or use lead review_gate_override: true with a nonblank reason", head)
		}
	}

	lookupCtx, lookupCancel := context.WithTimeout(ctx, reviewEvidenceDeadline)
	rows, lookupErr := store.LookupReviewReceipts(lookupCtx, stem, branch)
	lookupCancel()
	if lookupErr != nil {
		parts := []string{fmt.Sprintf("read review receipts from clone-local project store %s failed: %v", reviewGateStoreScope(storeDir), lookupErr)}
		if provDiag != "" {
			parts = append(parts, provDiag)
		}
		return nil, ticketsCloseReviewGateRefusal(parts, storeDir, stem, branch, head)
	}

	closingIDs := s.reviewIdentityIDsForKey(sessionKey)
	accepted, receiptDiags := s.evaluateReviewReceipts(ctx, runner, root, head, rows, closingIDs, implementerIDs)
	if accepted != nil && provDiag == "" {
		gate.StatusLine = fmt.Sprintf("review-receipt: satisfied ticket %s branch %s head %s reviewer %s reviewed_head %s verdict %s", stem, branch, head, accepted.ReviewerReplyID, accepted.ReviewedHead, accepted.Verdict)
		return gate, nil
	}
	parts := make([]string, 0, len(receiptDiags)+2)
	if provDiag != "" {
		parts = append(parts, provDiag)
	}
	parts = append(parts, receiptDiags...)
	if accepted != nil {
		parts = append(parts, fmt.Sprintf("review receipt from %s at %s has verdict %s, but HEAD commit_provenance is required to verify implementer independence", accepted.ReviewerReplyID, accepted.ReviewedHead, accepted.Verdict))
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("no acceptable review receipt for ticket %s on branch %s at HEAD %s", stem, branch, head))
	}
	return nil, ticketsCloseReviewGateRefusal(parts, storeDir, stem, branch, head)
}

func reviewGateStoreScope(storeDir string) string {
	storeDir = strings.TrimSpace(storeDir)
	if storeDir == "" {
		return "<unresolved clone-local project dir>"
	}
	return storeDir
}

func ticketsCloseReviewGateRefusal(parts []string, storeDir, stem, branch, head string) error {
	var b strings.Builder
	b.WriteString("tickets.close refused: ")
	b.WriteString(strings.Join(parts, "; "))
	b.WriteByte('\n')
	fmt.Fprintf(&b, "store_scope: clone-local project store %s (do-state.db; not git-tracked or replicated cross-machine)\n", reviewGateStoreScope(storeDir))
	fmt.Fprintf(&b, "ticket: %s branch: %s head: %s\n", stem, branch, head)
	fmt.Fprintf(&b, "remedies: rerun a same-daemon authenticated read-only reviewer to record its review verdict via review.receipt(ticket_stem: %q) on branch %q for a reviewed head that is an ancestor of %s; or retry as a top-level lead with review_gate_override: true and a nonblank reason\n", stem, branch, head)
	return fmt.Errorf("%s", b.String())
}

func (s *Server) authorizeTicketsCloseReviewGateOverride(args map[string]any, sessionKey string) (reason, actorReplyID, actorScope string, err error) {
	entry, found := s.lookupSession(sessionKey)
	if !found {
		return "", "", "", fmt.Errorf("tickets.close refused: review_gate_override requires a known top-level lead session")
	}
	if s.readOnlyAuthority() {
		return "", "", "", fmt.Errorf("tickets.close refused: review_gate_override is unavailable to read-only callers; only a top-level lead session may use it")
	}
	if !entry.isTopLevelLead() {
		return "", "", "", fmt.Errorf("tickets.close refused: review_gate_override is lead-only; workers, parented/child keys, delegates, and leaves are refused; ask the top-level lead to approve or use an independent same-daemon read-only reviewer")
	}
	trimmedReason, present, reasonErr := optionalReviewString(args, "reason")
	if reasonErr != nil {
		return "", "", "", fmt.Errorf("tickets.close refused: review_gate_override: %w", reasonErr)
	}
	if !present || trimmedReason == "" {
		return "", "", "", fmt.Errorf("tickets.close refused: review_gate_override requires a nonblank reason")
	}
	actorReplyID = validReviewCanonicalReplyID(wsmailbox.ReplyID(sessionKey))
	if actorReplyID == "" {
		for id := range s.reviewIdentityIDsForKey(sessionKey) {
			if actorReplyID == "" || id < actorReplyID {
				actorReplyID = id
			}
		}
	}
	if actorReplyID == "" {
		return "", "", "", fmt.Errorf("tickets.close refused: review_gate_override caller has no valid canonical reply-id for the audit row")
	}
	return trimmedReason, actorReplyID, string(entry.scope), nil
}

func validReviewCanonicalReplyID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !wsdashboard.ValidReplyID(raw) {
		return ""
	}
	return raw
}

func addReviewIdentityRecord(ids map[string]struct{}, rec wsagent.Record) {
	addReviewIdentityID(ids, rec.ReplyID)
	if rec.WSKey != "" {
		addReviewIdentityID(ids, wsmailbox.ReplyID(rec.WSKey))
	}
}

func (s *Server) reviewIdentityIDsForKey(key string) map[string]struct{} {
	ids := map[string]struct{}{}
	addReviewIdentityID(ids, wsmailbox.ReplyID(key))
	if rec, found, _ := s.lookupAgentRecord(key); found {
		addReviewIdentityRecord(ids, rec)
	}
	if rec, ok := s.reviewRecordForReplyID(wsmailbox.ReplyID(key)); ok {
		addReviewIdentityRecord(ids, rec)
	}
	return ids
}

func (s *Server) reviewIdentityIDsForReplyID(replyID string) map[string]struct{} {
	ids := map[string]struct{}{}
	addReviewIdentityID(ids, replyID)
	if rec, ok := s.reviewRecordForReplyID(replyID); ok {
		addReviewIdentityRecord(ids, rec)
	}
	return ids
}

func (s *Server) reviewRecordForReplyID(replyID string) (wsagent.Record, bool) {
	id := validReviewCanonicalReplyID(replyID)
	if id == "" {
		return wsagent.Record{}, false
	}
	reader := s.agentRecordReader()
	if reader == nil {
		return wsagent.Record{}, false
	}
	rec, ok := reader.RecordByReplyID(id)
	return rec, ok
}

func addReviewIdentityID(ids map[string]struct{}, raw string) {
	if id := validReviewCanonicalReplyID(raw); id != "" {
		ids[id] = struct{}{}
	}
}

func reviewIdentityIntersects(a, b map[string]struct{}) bool {
	for id := range a {
		if _, ok := b[id]; ok {
			return true
		}
	}
	return false
}

type reviewReceiptReasons struct {
	invalidReviewer     bool
	invalidAuthority    bool
	nonclean            bool
	invalidRoutedSkip   bool
	invalidHead         bool
	stale               bool
	codeAfterRoutedSkip bool
	selfClosing         bool
	selfImplementer     bool
}

func (r reviewReceiptReasons) diagnostics() []string {
	checks := []struct {
		set bool
		msg string
	}{
		{r.invalidReviewer, "review receipt(s) have invalid reviewer reply-id(s)"},
		{r.invalidAuthority, "review receipt(s) were not emitted with read-only authority"},
		{r.nonclean, "review receipt(s) are not clean (a clean or valid routed_skip independent read-only receipt is required)"},
		{r.invalidRoutedSkip, "routed_skip receipt(s) are invalid (must come from review-router with nonblank matched_rules and rationale)"},
		{r.invalidHead, "review receipt(s) have reviewed_head values that are not full 40-character hex commit SHAs"},
		{r.stale, "review receipt reviewed head(s) are not ancestors of the current HEAD (stale or other-branch receipts ignored)"},
		{r.codeAfterRoutedSkip, "code changes landed after routed_skip receipt(s) (or could not verify pure-docs diff after reviewed_head)"},
		{r.selfClosing, "review receipt reviewer identity is the closing caller (self-review refused, including identity aliases)"},
		{r.selfImplementer, "review receipt reviewer identity is the HEAD commit_provenance implementer (self-review refused, including identity aliases)"},
	}
	var diags []string
	for _, check := range checks {
		if check.set {
			diags = append(diags, check.msg)
		}
	}
	return diags
}

func parseReviewReceiptCreatedAt(raw string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

// reviewReceiptCreatedAtCompare orders timestamps newest-first by parsed time;
// a valid timestamp beats an empty or unparseable one, and two unparseable
// values fall back to higher lexical order.
func reviewReceiptCreatedAtCompare(a, b string) int {
	ta, oka := parseReviewReceiptCreatedAt(a)
	tb, okb := parseReviewReceiptCreatedAt(b)
	switch {
	case oka && okb:
		if ta.After(tb) {
			return 1
		}
		if ta.Before(tb) {
			return -1
		}
		return 0
	case oka:
		return 1
	case okb:
		return -1
	default:
		return strings.Compare(a, b)
	}
}

// reviewReceiptBetter reports whether candidate outranks current for selection:
// exact current HEAD beats a strict ancestor, then newer CreatedAt, then
// lowercased ReviewedHead ASC and ReviewerReplyID ASC as deterministic ties.
func reviewReceiptBetter(candidate, current wsdostate.ReviewReceipt, trimmedHead string) bool {
	candidateExact := strings.EqualFold(strings.TrimSpace(candidate.ReviewedHead), trimmedHead)
	currentExact := strings.EqualFold(strings.TrimSpace(current.ReviewedHead), trimmedHead)
	if candidateExact != currentExact {
		return candidateExact
	}
	if cmp := reviewReceiptCreatedAtCompare(candidate.CreatedAt, current.CreatedAt); cmp != 0 {
		return cmp > 0
	}
	candidateHead := strings.ToLower(candidate.ReviewedHead)
	currentHead := strings.ToLower(current.ReviewedHead)
	if candidateHead != currentHead {
		return candidateHead < currentHead
	}
	return candidate.ReviewerReplyID < current.ReviewerReplyID
}

func (s *Server) evaluateReviewReceipts(ctx context.Context, runner wsgit.Runner, root, head string, rows []wsdostate.ReviewReceipt, closingIDs, implementerIDs map[string]struct{}) (*wsdostate.ReviewReceipt, []string) {
	if len(rows) == 0 {
		return nil, []string{"no review receipt exists for this ticket and branch in the clone-local project store"}
	}
	trimmedHead := strings.TrimSpace(head)
	var reasons reviewReceiptReasons
	ancestorCache := map[string]bool{}
	pureDocsCache := map[string]bool{}
	var best wsdostate.ReviewReceipt
	found := false
	for i := range rows {
		row := rows[i]
		reviewerIDs := s.reviewIdentityIDsForReplyID(row.ReviewerReplyID)
		if len(reviewerIDs) == 0 {
			reasons.invalidReviewer = true
			continue
		}
		if row.Authority != string(wsfs.AuthorityReadOnly) {
			reasons.invalidAuthority = true
			continue
		}
		isRoutedSkip := row.Verdict == "routed_skip"
		if row.Verdict != "clean" && !isRoutedSkip {
			reasons.nonclean = true
			continue
		}
		if isRoutedSkip && (row.ReviewerPlaybook != "review-router" || strings.TrimSpace(row.MatchedRules) == "" || strings.TrimSpace(row.Rationale) == "") {
			reasons.invalidRoutedSkip = true
			continue
		}
		if !reviewPinnedSHARE.MatchString(row.ReviewedHead) {
			reasons.invalidHead = true
			continue
		}
		if reviewIdentityIntersects(reviewerIDs, closingIDs) {
			reasons.selfClosing = true
			continue
		}
		if len(implementerIDs) > 0 && reviewIdentityIntersects(reviewerIDs, implementerIDs) {
			reasons.selfImplementer = true
			continue
		}
		// Skip redundant git subprocesses (ancestry and PureDocsBetween) once a
		// valid receipt is already found that outranks this candidate.
		if found && !reviewReceiptBetter(row, best, trimmedHead) {
			continue
		}
		reviewedHead := strings.ToLower(row.ReviewedHead)
		ancestor, cached := ancestorCache[reviewedHead]
		if !cached {
			ok, err := reviewCommitIsAncestor(ctx, runner, root, reviewedHead, head)
			ancestor = err == nil && ok
			ancestorCache[reviewedHead] = ancestor
		}
		if !ancestor {
			reasons.stale = true
			continue
		}
		if isRoutedSkip && !strings.EqualFold(reviewedHead, trimmedHead) {
			pure, cached := pureDocsCache[reviewedHead]
			if !cached {
				ok, err := wsreview.PureDocsBetween(ctx, runner, root, reviewedHead, head)
				pure = err == nil && ok
				pureDocsCache[reviewedHead] = pure
			}
			if !pure {
				reasons.codeAfterRoutedSkip = true
				continue
			}
		}
		best = row
		found = true
	}
	if found {
		return &best, nil
	}
	return nil, reasons.diagnostics()
}
