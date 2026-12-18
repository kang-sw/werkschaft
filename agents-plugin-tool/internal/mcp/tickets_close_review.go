package mcp

import (
	"context"
	"fmt"
	"sort"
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
		return nil, fmt.Errorf("tickets.close refused: review receipt gate could not inspect the current branch: %w; retry on an attached branch, or use lead review_gate_override: true with a nonblank reason", err)
	}
	baseBranch := ""
	if mergeRoot, _, ok := parseImplBranchRoot(branch); ok && mergeRoot != "" && mergeRoot != branch {
		baseBranch = mergeRoot
	}
	pureDocs := false
	if baseBranch != "" {
		pure, pureErr := wsreview.PureDocsRange(ctx, runner, root, baseBranch, head)
		if pureErr == nil && pure {
			pureDocs = true
		}
	}
	if pureDocs {
		gate.StatusLine = fmt.Sprintf("review-receipt: auto-allowed pure-docs (branch %s base %s head %s has only internal documentation changes)", branch, baseBranch, head)
		return gate, nil
	}

	if boolArgument(args["review_gate_override"]) {
		if boundErr := s.ticketsCloseReviewGateOverrideBoundRefusal(args, callerKey); boundErr != nil {
			return nil, boundErr
		}
		reason, actorReplyID, actorScope, authErr := s.authorizeTicketsCloseReviewGateOverride(args, sessionKey)
		if authErr != nil {
			return nil, authErr
		}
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
			Reason:       reason,
			CreatedAt:    createdAt,
		})
		writeCancel()
		if writeErr != nil {
			return nil, fmt.Errorf("tickets.close refused: review_gate_override audit write to clone-local project store %s failed: %w; no ticket changes were made; retry after store contention clears or use a same-daemon authenticated read-only reviewer to emit review.receipt", reviewGateStoreScope(storeDir), writeErr)
		}
		gate.StatusLine = "review-receipt: overridden by lead: " + reason
		return gate, nil
	}

	provRows := s.lookupCommitProvenance(ctx, root, []string{head})
	prov, provFound := provRows[head]
	implementerIDs := map[string]struct{}{}
	provMissing := !provFound
	provInvalid := false
	if provFound {
		implementerIDs = s.reviewIdentityIDsForReplyID(prov.ReplyID)
		if len(implementerIDs) == 0 {
			provInvalid = true
		}
	}

	store, storeDir, storeErr := s.reviewEvidenceStore(ctx, root)
	if storeErr != nil {
		parts := []string{fmt.Sprintf("clone-local project store %s unavailable while checking review evidence: %v", reviewGateStoreScope(storeDir), storeErr)}
		parts = append(parts, reviewGateProvenanceDiagnostics(provMissing, provInvalid, head)...)
		return nil, ticketsCloseReviewGateRefusal(parts, storeDir, stem, branch, head)
	}
	lookupCtx, lookupCancel := context.WithTimeout(ctx, reviewEvidenceDeadline)
	rows, lookupErr := store.LookupReviewReceipts(lookupCtx, stem, branch)
	lookupCancel()
	if lookupErr != nil {
		parts := []string{fmt.Sprintf("read review receipts from clone-local project store %s failed: %v", reviewGateStoreScope(storeDir), lookupErr)}
		parts = append(parts, reviewGateProvenanceDiagnostics(provMissing, provInvalid, head)...)
		return nil, ticketsCloseReviewGateRefusal(parts, storeDir, stem, branch, head)
	}

	closingIDs := s.reviewIdentityIDsForKey(sessionKey)
	accepted, receiptDiags := s.evaluateReviewReceipts(ctx, runner, root, head, rows, closingIDs, implementerIDs)
	provDiags := reviewGateProvenanceDiagnostics(provMissing, provInvalid, head)
	if accepted != nil && len(provDiags) == 0 {
		gate.StatusLine = fmt.Sprintf("review-receipt: satisfied ticket %s branch %s head %s reviewer %s reviewed_head %s verdict clean", stem, branch, head, accepted.ReviewerReplyID, accepted.ReviewedHead)
		return gate, nil
	}
	parts := append([]string{}, provDiags...)
	parts = append(parts, receiptDiags...)
	if accepted != nil {
		parts = append(parts, fmt.Sprintf("review receipt from %s at %s is clean, but HEAD commit_provenance is required to verify implementer independence", accepted.ReviewerReplyID, accepted.ReviewedHead))
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("no acceptable review receipt for ticket %s on branch %s at HEAD %s", stem, branch, head))
	}
	return nil, ticketsCloseReviewGateRefusal(parts, storeDir, stem, branch, head)
}

func reviewGateProvenanceDiagnostics(missing, invalid bool, head string) []string {
	switch {
	case missing:
		return []string{fmt.Sprintf("HEAD %s has no commit_provenance row in the clone-local project store; re-commit via ws/git.commit or use lead review_gate_override: true with a nonblank reason", head)}
	case invalid:
		return []string{fmt.Sprintf("HEAD %s commit_provenance row has no valid canonical implementer reply-id; re-commit via ws/git.commit or use lead review_gate_override: true with a nonblank reason", head)}
	default:
		return nil
	}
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
	fmt.Fprintf(&b, "remedies: rerun a same-daemon authenticated read-only reviewer to emit review.receipt(ticket_stem: %q, verdict: \"clean\") on branch %q for a reviewed head that is an ancestor of %s; or retry as a top-level lead with review_gate_override: true and a nonblank reason\n", stem, branch, head)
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
		ids := s.reviewIdentityIDsForKey(sessionKey)
		keys := make([]string, 0, len(ids))
		for id := range ids {
			keys = append(keys, id)
		}
		sort.Strings(keys)
		if len(keys) > 0 {
			actorReplyID = keys[0]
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

func (s *Server) reviewIdentityIDsForKey(key string) map[string]struct{} {
	ids := map[string]struct{}{}
	addReviewIdentityID(ids, wsmailbox.ReplyID(key))
	if rec, found, _ := s.lookupAgentRecord(key); found {
		addReviewIdentityID(ids, rec.ReplyID)
		if rec.WSKey != "" {
			addReviewIdentityID(ids, wsmailbox.ReplyID(rec.WSKey))
		}
	}
	if rec, ok := s.reviewRecordForReplyID(wsmailbox.ReplyID(key)); ok {
		addReviewIdentityID(ids, rec.ReplyID)
		if rec.WSKey != "" {
			addReviewIdentityID(ids, wsmailbox.ReplyID(rec.WSKey))
		}
	}
	return ids
}

func (s *Server) reviewIdentityIDsForReplyID(replyID string) map[string]struct{} {
	ids := map[string]struct{}{}
	addReviewIdentityID(ids, replyID)
	if rec, ok := s.reviewRecordForReplyID(replyID); ok {
		addReviewIdentityID(ids, rec.ReplyID)
		if rec.WSKey != "" {
			addReviewIdentityID(ids, wsmailbox.ReplyID(rec.WSKey))
		}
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

func (s *Server) evaluateReviewReceipts(ctx context.Context, runner wsgit.Runner, root, head string, rows []wsdostate.ReviewReceipt, closingIDs, implementerIDs map[string]struct{}) (*wsdostate.ReviewReceipt, []string) {
	if len(rows) == 0 {
		return nil, []string{"no review receipt exists for this ticket and branch in the clone-local project store"}
	}
	var (
		accepted         *wsdostate.ReviewReceipt
		staleHeads       []string
		noncleanVerdicts []string
		selfClosing      []string
		selfImplementer  []string
		invalidAuthority []string
		invalidReviewer  []string
	)
	ancestorCache := map[string]bool{}
	seenStale := map[string]bool{}
	seenNonclean := map[string]bool{}
	seenSelfClosing := map[string]bool{}
	seenSelfImplementer := map[string]bool{}
	seenInvalidAuth := map[string]bool{}
	seenInvalidReviewer := map[string]bool{}
	for i := range rows {
		row := rows[i]
		reviewerIDs := s.reviewIdentityIDsForReplyID(row.ReviewerReplyID)
		if len(reviewerIDs) == 0 {
			if id := strings.TrimSpace(row.ReviewerReplyID); !seenInvalidReviewer[id] {
				seenInvalidReviewer[id] = true
				invalidReviewer = append(invalidReviewer, id)
			}
			continue
		}
		if row.Authority != string(wsfs.AuthorityReadOnly) {
			label := fmt.Sprintf("%s (%s)", row.ReviewerReplyID, row.Authority)
			if !seenInvalidAuth[label] {
				seenInvalidAuth[label] = true
				invalidAuthority = append(invalidAuthority, label)
			}
			continue
		}
		if row.Verdict != "clean" {
			label := fmt.Sprintf("%s:%s", row.ReviewerReplyID, row.Verdict)
			if !seenNonclean[label] {
				seenNonclean[label] = true
				noncleanVerdicts = append(noncleanVerdicts, label)
			}
			continue
		}
		ancestor, cached := ancestorCache[row.ReviewedHead]
		if !cached {
			ok, err := reviewCommitIsAncestor(ctx, runner, root, row.ReviewedHead, head)
			ancestor = err == nil && ok
			ancestorCache[row.ReviewedHead] = ancestor
		}
		if !ancestor {
			if head := strings.TrimSpace(row.ReviewedHead); !seenStale[head] {
				seenStale[head] = true
				staleHeads = append(staleHeads, head)
			}
			continue
		}
		if reviewIdentityIntersects(reviewerIDs, closingIDs) {
			if !seenSelfClosing[row.ReviewerReplyID] {
				seenSelfClosing[row.ReviewerReplyID] = true
				selfClosing = append(selfClosing, row.ReviewerReplyID)
			}
			continue
		}
		if len(implementerIDs) > 0 && reviewIdentityIntersects(reviewerIDs, implementerIDs) {
			if !seenSelfImplementer[row.ReviewerReplyID] {
				seenSelfImplementer[row.ReviewerReplyID] = true
				selfImplementer = append(selfImplementer, row.ReviewerReplyID)
			}
			continue
		}
		if accepted == nil {
			copyRow := row
			accepted = &copyRow
		}
	}
	if accepted != nil {
		return accepted, nil
	}
	var diags []string
	if len(invalidReviewer) > 0 {
		diags = append(diags, "review receipt(s) have invalid reviewer reply-id(s): "+strings.Join(invalidReviewer, ", "))
	}
	if len(invalidAuthority) > 0 {
		diags = append(diags, "review receipt(s) were not emitted with read-only authority: "+strings.Join(invalidAuthority, ", "))
	}
	if len(noncleanVerdicts) > 0 {
		diags = append(diags, "review receipt(s) are not clean (a clean independent read-only receipt is required): "+strings.Join(noncleanVerdicts, ", "))
	}
	if len(staleHeads) > 0 {
		diags = append(diags, "review receipt reviewed head(s) are not ancestors of the current HEAD (stale or other-branch receipts ignored): "+strings.Join(staleHeads, ", "))
	}
	if len(selfClosing) > 0 {
		diags = append(diags, "review receipt reviewer identity is the closing caller (self-review refused, including identity aliases): "+strings.Join(selfClosing, ", "))
	}
	if len(selfImplementer) > 0 {
		diags = append(diags, "review receipt reviewer identity is the HEAD commit_provenance implementer (self-review refused, including identity aliases): "+strings.Join(selfImplementer, ", "))
	}
	return nil, diags
}
