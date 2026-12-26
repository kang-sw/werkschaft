package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsindex"
	"github.com/kang-sw/devenv/internal/wsreview"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (s *Server) handleTicketsQuery(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	fields, fieldErr := ticketQueryFields(args)
	if fieldErr != nil {
		return toolTextResponse(id, "", fieldErr)
	}
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	sessionKey, _ := args["session_key"].(string)
	query, _ := args["query"].(string)
	ticketStem, _ := args["ticket_stem"].(string)
	mentionsTicketStem, _ := args["mentions_ticket_stem"].(string)
	statuses := stringList(args["statuses"])
	// The assignee feature reads the committed ticket-assignee-aware flag and,
	// when on, the caller's git identity. Off ⇒ inert: no gate is attached and
	// the assigned_to_me omit-filter does nothing.
	assigneeAware, currentEmail, err := s.assigneeFeature(root, sessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// A pure point-resolve call - ticket_stem set, no query text, no
	// mentions_ticket_stem filter, and no statuses override - is exactly
	// the old tickets.status shape: reuse its logic (TicketsStatus +
	// formatTickets over a single-element slice) so the object-shaped
	// JSON and not-found error survive the collapse byte-identically
	// instead of falling through to TicketsFind's array/empty-on-miss
	// discovery shape.
	if strings.TrimSpace(ticketStem) != "" && strings.TrimSpace(query) == "" && strings.TrimSpace(mentionsTicketStem) == "" && len(statuses) == 0 {
		result, err := wsdoc.TicketsStatus(root, wsdoc.TicketStatusOptions{
			Env:            s.environ(),
			TicketStem:     ticketStem,
			IncludeDone:    true,
			IncludeDropped: true,
			// This point-resolve branch is a resolution surface by
			// definition: it answers "where is this stem", so a hidden
			// ticket must be reported as hidden-but-found rather than
			// absent.
			Resolve: true,
		})
		// The single-stem point-resolve is the one chokepoint both the
		// selector path and the directly-named-ticket path pass through, so
		// the dispatch-time hard gate is computed here and only here (the
		// projection field stays absent on every discovery listing). A gate
		// computation failure fails open — it must not turn a plain "where is
		// this stem" resolve into an error — since the promotion closure is
		// the other half of the same gate.
		if err == nil && result != nil {
			if block, blockErr := s.dispatchBlock(root, *result, s.environ()); blockErr == nil {
				result.DispatchBlocked = block
			}
			// The warning token rides both projections whenever the feature is
			// on, so the point-resolve path (a directly-named ticket) warns the
			// same way the discovery listing does.
			if assigneeAware {
				gate := wsdoc.AssigneeGateFor(result.Assignee, currentEmail)
				result.AssigneeGate = &gate
			}
		}
		var ownership *ownershipView
		if err == nil && result != nil {
			ownership = s.loadOwnershipView(root, false)
			if ownership != nil && ownership.state != wsindex.ViewAbsent {
				result.Ownership = ownership.ownership(result.Stem, result.Status)
				annotateImplBranchStaleness(ctx, s.gitRunner(), root, result.Ownership)
			}
		}
		if wantsJSON(args) {
			return ticketQueryJSONResponse(id, result, fields, err)
		}
		if result == nil {
			return toolTextResponse(id, "", err)
		}
		if ownership != nil {
			return toolTextResponse(id, formatTicketsWithOwnership(ownership, []wsdoc.TicketInfo{*result}, false), err)
		}
		return toolTextResponse(id, formatTickets([]wsdoc.TicketInfo{*result}), err)
	}
	// The explicit-stem form is a resolution query and must report a
	// hidden-but-found ticket; the free-text query form stays a discovery
	// surface, filesystem-only plus the aggregate hidden count below.
	offset, limit, err := ticketDiscoveryPagination(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	resolve := strings.TrimSpace(ticketStem) != ""
	// Selector hard-skip: when the caller asks for assigned_to_me and the
	// feature is on with a known identity, omit others'-assigned tickets from
	// the discovery result entirely (assign-any and self-assigned pass). An
	// unknown identity or an off feature leaves the filter empty, so the query
	// keeps returning the whole board.
	assignedToEmail := ""
	if assigneeAware && boolArgument(args["assigned_to_me"]) && strings.TrimSpace(currentEmail) != "" {
		assignedToEmail = currentEmail
	}
	// The ticket index overlay (nil when the project has no index): the
	// ownership filter drops others' leases and origin-closed tickets
	// before pagination, composing with assigned_to_me.
	ownership := s.loadOwnershipView(root, false)
	var excludeOwned func(wsdoc.TicketInfo) bool
	if ownership != nil && ownership.state != wsindex.ViewAbsent && boolArgument(args["unleased_or_mine"]) {
		excludeOwned = func(t wsdoc.TicketInfo) bool {
			return !availableToCaller(ownership.ownership(t.Stem, t.Status))
		}
	}
	result, total, err := wsdoc.TicketsFindPage(root, wsdoc.TicketFindOptions{
		Env:                s.environ(),
		Statuses:           statuses,
		IncludeDone:        boolArgument(args["include_done"]),
		IncludeDropped:     boolArgument(args["include_dropped"]),
		Query:              query,
		TicketStem:         ticketStem,
		MentionsTicketStem: mentionsTicketStem,
		Offset:             offset,
		Limit:              limit,
		Resolve:            resolve,
		AssignedToEmail:    assignedToEmail,
		Exclude:            excludeOwned,
	})
	// Attach the warning token to every returned ticket (the omit-filter, when
	// active, has already dropped the others'-assigned ones; plain queries keep
	// them, gated but visible, for design review and other contexts).
	if err == nil && assigneeAware {
		applyAssigneeGate(result, currentEmail)
	}
	if err == nil {
		annotateOwnership(ownership, result)
		annotateImplBranchStaleness(ctx, s.gitRunner(), root, ticketOwnerships(result)...)
	}
	if wantsJSON(args) {
		return ticketQueryJSONResponse(id, result, fields, err)
	}
	rawLimit, hasLimit := args["limit"]
	budget := ticketDiscoveryTextBudget
	if hasLimit && rawLimit != nil {
		budget = 0
	}
	text := formatTicketsBounded(result, offset, total, budget)
	if ownership != nil {
		text = formatTicketsWithOwnershipBounded(ownership, result, true, offset, total, budget)
	}
	if !resolve {
		text += ticketScopeAnnotation(root, effectiveTicketStatuses(args))
		for _, st := range effectiveTicketStatuses(args) {
			if st == "ready" {
				// The listing's caller-omission filters apply so the footer never
				// names a ticket the listing deliberately omitted; the text
				// query/mentions filters stay board-level (decision 8003).
				if line := s.unstartedReadyAdvisory(root, ownership, assignedToEmail, excludeOwned); line != "" {
					text += "tip: " + line + "\n"
				}
				break
			}
		}
	}
	return toolTextResponse(id, text, err)
}

func (s *Server) handleTicketsClose(ctx context.Context, id json.RawMessage, args, meta map[string]any, callerKey string) response {
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	unlock, err := s.lockTicketGitMutationWithMeta(ctx, root, "tickets.close", callerKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	defer unlock()
	stem, _ := args["stem"].(string)
	status, _ := args["status"].(string)
	resolution, _ := args["resolution"].(string)
	guard, err := s.guardMoveClose(root, "close", stem, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	plain := s.rootIsPlain(root)
	reviewGate, err := s.checkTicketsCloseReviewGate(ctx, root, args, callerKey, stem, status, plain)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := wsdoc.TicketsClose(root, s.gitRunner(), wsdoc.TicketCloseOptions{
		Env:        s.environ(),
		TicketStem: stem,
		Status:     status,
		Resolution: resolution,
		Today:      time.Now().Format("2006-01-02"),
		Plain:      plain,
	})
	if err != nil {
		// The error branch must not drop result: TicketsClose populates
		// PartialMutationNotice when its writes landed before the git move
		// failed, and the error's own widen-then-retry remedy would append a
		// second `## Resolution` section if the caller never learns that.
		// Same shape as tickets.move below.
		if result.PartialMutationNotice != "" {
			return toolErrorTextResponse(id, err.Error()+
				"\npartial-mutation: "+result.PartialMutationNotice+
				" A retry will not find an unchanged file.")
		}
		return toolTextResponse(id, "", err)
	}
	var caller indexCaller
	if !plain {
		caller = s.captureIndexCaller(ctx, root)
	}
	unlock()
	if deps, derr := wsdoc.FindOpenReverseDependents(root, s.environ(), strings.TrimSuffix(filepath.Base(result.NewPath), ".md")); derr == nil {
		result.ReverseDependents = deps
	}
	text := formatTicketMutate("closed", result)
	if reviewGate != nil {
		text += reviewGate.text()
	}
	text += guard.text()
	text += s.indexPiggyback(ctx, root, wsindex.OpClose, strings.TrimSuffix(filepath.Base(result.NewPath), ".md"), guard.override, caller)
	if plain {
		// No branch to merge and no review watermark outside Git.
		return toolTextResponse(id, text, nil)
	}
	if nudge := implementCloseMergeReviewNudge(s.gitClient(), root); nudge != "" {
		text += "next_instruction: " + nudge + "\n"
	}
	if s.reviewNudgeWanted(callerKey) {
		if reviewNudge := s.reviewWatermarkNudge(root, callerKey); reviewNudge != "" {
			text += "review-watermark: " + reviewNudge + "\n"
		}
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) handleReviewMarker(id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	ctx := context.Background()
	// Resolve the candidate before any bootstrap write so an unresolvable
	// candidate never creates a ledger.
	candidateSHA := ""
	if v, present := args["candidate"]; present && v != nil {
		if _, ok := v.(string); !ok {
			return toolTextResponse(id, "", fmt.Errorf("review.marker: candidate must be a revision string, got %T", v))
		}
	}
	if raw, _ := args["candidate"].(string); strings.TrimSpace(raw) != "" {
		if candidateSHA, err = resolveReviewMarkerCandidate(ctx, s.gitRunner(), root, strings.TrimSpace(raw)); err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	created := false
	if boolArgument(args["bootstrap"]) {
		if _, created, err = wsreview.BootstrapWith(ctx, s.gitRunner(), root); err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	// Both branches report the working-tree ledger folded at HEAD: a
	// just-created bootstrap entry is itself the folded frontier. A failed Git
	// inspection fails closed so unverified out-of-order entries never surface
	// as an established frontier.
	state, foldErr, err := readReviewLedgerState(ctx, s.gitRunner(), root, "HEAD")
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if foldErr != nil {
		return toolTextResponse(id, "", fmt.Errorf("review ledger fold failed at HEAD: %w; frontier, open claims, and pending fix witnesses are unknown", foldErr))
	}
	var facts *reviewGateFacts
	if candidateSHA != "" {
		f, err := computeReviewGateFacts(ctx, s.gitRunner(), root, state, candidateSHA)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		facts = &f
	}
	if wantsJSON(args) {
		v := reviewMarkerJSONValue(state)
		if facts != nil {
			facts.applyJSON(&v)
		}
		return toolJSONResponse(id, v, nil)
	}
	claims := reviewMarkerClaimText(state)
	if facts != nil {
		claims += facts.text()
	}
	if !state.Found {
		return toolTextResponse(id, "review ledger has no entry yet; call review.marker(bootstrap: true) to establish a baseline\n"+claims, nil)
	}
	entry := state.EffectiveFrontier
	if created {
		return toolTextResponse(id, fmt.Sprintf("bootstrapped review ledger baseline: %s..%s: %s\n", entry.Base, entry.Head, entry.Verdict)+claims, nil)
	}
	text := fmt.Sprintf("review ledger latest entry: %s..%s: %s%s\n", entry.Base, entry.Head, entry.Verdict, reviewRefSuffix(entry.Ref)) + claims
	if !boolArgument(args["bootstrap"]) && !s.rootIsPlain(root) {
		key, _ := args["session_key"].(string)
		if advisory := s.reviewMarkerWatermarkNudge(root, key); advisory != "" {
			text += "review-watermark: " + advisory + "\n"
		}
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) handleReviewStamp(id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if err := reviewStampBranchGuard(root, s.gitRunner()); err != nil {
		return toolTextResponse(id, "", err)
	}
	base, _ := args["base"].(string)
	head, _ := args["head"].(string)
	verdict, _ := args["verdict"].(string)
	ref, _ := args["ref"].(string)
	entry := wsreview.Entry{Base: base, Head: head, Verdict: verdict, Ref: ref}
	if err := wsreview.ValidateEntry(entry); err != nil {
		return toolTextResponse(id, "", err)
	}
	duplicate, err := wsreview.StampChecked(context.Background(), s.gitRunner(), root, entry)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if duplicate {
		return toolTextResponse(id, fmt.Sprintf("review ledger already records %s..%s: %s%s; nothing written\n", base, head, verdict, reviewRefSuffix(ref)), nil)
	}
	return toolTextResponse(id, fmt.Sprintf("stamped review ledger: %s..%s: %s%s\n", base, head, verdict, reviewRefSuffix(ref)), nil)
}

func reviewStampBranchGuard(root string, runner wsgit.Runner) error {
	track, err := wsreview.ResolveTrackWith(context.Background(), runner, root)
	if err != nil {
		return fmt.Errorf("review.stamp refused: resolve configured review track: %w", err)
	}
	branch, err := wsgit.CurrentBranch(context.Background(), runner, root)
	if err != nil {
		return fmt.Errorf("review.stamp refused: resolve current branch: %w", err)
	}
	if branch == "" {
		return fmt.Errorf("review.stamp refused: HEAD is detached; review.stamp may only append on the configured review track %q; check out that track before retrying", track)
	}
	if branch != track {
		return fmt.Errorf("review.stamp refused: current branch %q is not the configured review track %q; review.stamp may only append on the configured review track (never feature or impl/* branches); check out %q before retrying", branch, track, track)
	}
	return nil
}

func (s *Server) handleTicketsMove(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	unlock, err := s.lockTicketGitMutationWithMeta(ctx, root, "tickets.move", optString(args["session_key"]))
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	defer unlock()
	sessionKey, _ := args["session_key"].(string)
	stem, _ := args["stem"].(string)
	to, _ := args["to"].(string)
	entry, _ := s.lookupSession(strings.TrimSpace(sessionKey)) // resolveToolRoot verified the key.
	plain := s.rootIsPlain(root)
	checkRoot := func() error {
		// Native workers are parented; daemon-spawned workers instead have
		// parentless delegate keys. resolveToolRoot pins both to entry.root;
		// neither exemption asserts branch ownership or requires a lease.
		// A plain folder has no branch, so no worker branch can occupy it.
		if plain || entry.parent != "" || entry.scope == roleDelegate {
			return nil
		}
		return guardOccupiedRoot(ctx, s.gitRunner(), root)
	}
	// Run before ownership refresh or posture resolution can write.
	if err := checkRoot(); err != nil {
		return toolTextResponse(id, "", err)
	}
	sageReview, err := s.resolveSageReviewConfig(sessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	guard, err := s.guardMoveClose(root, "move", stem, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// Re-observe HEAD at the writer boundary after the intervening gates.
	// This detects observed changes, not arbitrary external Git races.
	if err := checkRoot(); err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := wsdoc.TicketsMove(root, s.gitRunner(), wsdoc.TicketMoveOptions{
		Env:        s.environ(),
		TicketStem: stem,
		To:         to,
		SageReview: sageReview,
		Today:      time.Now().Format("2006-01-02"),
		Plain:      plain,
	})
	if err != nil {
		if result.PartialMutationNotice != "" {
			return toolErrorTextResponse(id, err.Error()+
				"\npartial-mutation: frontmatter was written before this call blocked; "+
				result.PartialMutationNotice+
				" a retry will not find an unchanged file.")
		}
		return toolTextResponse(id, "", err)
	}
	var caller indexCaller
	if !plain {
		caller = s.captureIndexCaller(ctx, root)
	}
	unlock()
	if strings.TrimSpace(to) == "ready" {
		// Reuses the guard's ownership view: the move changed no lease.
		result.Tip = wsdoc.AppendTip(result.Tip, s.unstartedReadyAdvisory(root, guard.view, "", nil))
	}
	return toolTextResponse(id, formatTicketMutate("moved", result)+guard.text()+s.indexPiggyback(ctx, root, wsindex.OpRegister, strings.TrimSuffix(filepath.Base(result.NewPath), ".md"), guard.override, caller), nil)
}

func (s *Server) handleTicketsCreateEmpty(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	stem, _ := args["stem"].(string)
	initialState, _ := args["initial_state"].(string)
	sessionKey, _ := args["session_key"].(string)
	sageReview, err := s.resolveSageReviewConfig(sessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// Auto-fill the assignee at creation (the explicit ownership act). Inert
	// unless the ticket-assignee-aware flag is on; set_assignee (default true)
	// then chooses self / none / explicit emails.
	assigneeAware, currentEmail, err := s.assigneeFeature(root, sessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	rawSetAssignee, setAssigneePresent := args["set_assignee"]
	result, err := wsdoc.TicketCreate(root, wsdoc.TicketCreateOptions{
		Env:          s.environ(),
		Stem:         stem,
		InitialState: initialState,
		SageReview:   sageReview,
		Assignee:     resolveSetAssignee(rawSetAssignee, setAssigneePresent, assigneeAware, currentEmail),
	})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var caller indexCaller
	if !s.rootIsPlain(root) {
		caller = s.captureIndexCaller(ctx, root)
	}
	return toolTextResponse(id, strings.ReplaceAll(formatTicketCreate(result), "ws/", s.runtimeNamespace()+"/")+s.indexPiggyback(ctx, root, wsindex.OpRegister, strings.TrimSuffix(filepath.Base(result.Path), ".md"), nil, caller), nil)
}

func (s *Server) handleTicketsTemplate(id json.RawMessage, args map[string]any) response {
	typeStr, _ := args["type"].(string)
	text, err := wsdoc.TicketTemplate(typeStr)
	return toolTextResponse(id, text, err)
}

func (s *Server) handleTicketsChecklist(id json.RawMessage, args map[string]any) response {
	typeStr, _ := args["type"].(string)
	phaseStr, _ := args["phase"].(string)
	text, err := wsdoc.TicketChecklist(typeStr, phaseStr)
	return toolTextResponse(id, text, err)
}

func (s *Server) handleTicketsSageGate(id json.RawMessage, args, meta map[string]any) response {
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	sessionKey, _ := args["session_key"].(string)
	stem, _ := args["stem"].(string)
	landing, _ := args["landing"].(string)
	answer, _ := args["answer"].(string)
	sageReview, err := s.resolveSageReviewConfig(sessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := wsdoc.SageGate(root, wsdoc.SageGateOptions{
		Env:        s.environ(),
		TicketStem: stem,
		Landing:    landing,
		Answer:     answer,
	}, sageReview)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// The ask-decline path (recommended posture + answer=="no") writes and
	// persists the "skipped" posture inside wsdoc.SageGate itself and
	// stops there. This case proposes no commit at all — not an automatic
	// one, and not a suggested one: per 260725's tickets.sage_stamp
	// precedent ({#260720-wsdoc-commit-boundary}), a separate
	// canonically-titled commit for a posture flip swallows the ticket's
	// co-located real edits under a message that describes only the flip.
	// The write rides the caller's own next ordinary ws/git.commit, the
	// same guarded chokepoint every other ticket commit uses.
	return toolTextResponse(id, strings.ReplaceAll(formatSageGate(result), "ws/", s.runtimeNamespace()+"/"), nil)
}

func (s *Server) handleTicketsSageStamp(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	stem, _ := args["stem"].(string)
	stage, _ := args["stage"].(string)
	verdicts, err := parseSageVerdicts(args["verdicts"])
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := wsdoc.SageRecord(root, wsdoc.SageRecordOptions{
		TicketStem: stem,
		Stage:      stage,
		Verdicts:   verdicts,
		Today:      time.Now().Format("2006-01-02"),
	})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var caller indexCaller
	if !s.rootIsPlain(root) {
		caller = s.captureIndexCaller(ctx, root)
	}
	return toolTextResponse(id, strings.ReplaceAll(formatSageRecord(result), "ws/", s.runtimeNamespace()+"/")+s.indexPiggyback(ctx, root, wsindex.OpRegister, stem, nil, caller), nil)
}

func (s *Server) handleTicketsVerify(id json.RawMessage, args, meta map[string]any) response {
	if hasSpecStemArgument(args) {
		return toolTextResponse(id, "", fmt.Errorf("tickets tools use ticket_stem, not spec_stem"))
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := wsdoc.TicketVerifyEnv(root, stringList(args["paths"]), s.environ())
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, formatTicketVerify(result), err)
}

func (s *Server) handlePathGenerate(id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	kind, _ := args["kind"].(string)
	generated, err := wsstate.NewManager(s.stateOptions()).GeneratePaths(root, kind, stringList(args["stems"]))
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, _ := args["session_key"].(string)
	// A refused grant leaves the reserved files in place: an orphan empty
	// file is harmless, deleting content another process saved is not.
	if err := s.generatedWrites().grant(key, generated); err != nil {
		return toolTextResponse(id, "", err)
	}
	paths := make([]string, 0, len(generated))
	for _, path := range generated {
		paths = append(paths, path.Path)
	}
	return toolTextResponse(id, strings.Join(paths, "\n"), nil)
}

func (s *Server) handlePathWrite(id json.RawMessage, args, meta map[string]any) response {
	if _, err := s.resolveToolRoot(args, meta); err != nil {
		return toolTextResponse(id, "", err)
	}
	key, _ := args["session_key"].(string)
	path, pathOK := args["path"].(string)
	content, contentOK := args["content"].(string)
	if !pathOK || !contentOK {
		return toolTextResponse(id, "", fmt.Errorf("path.write: path and content must be strings"))
	}
	if err := s.generatedWrites().write(key, path, content); err != nil {
		return toolTextResponse(id, "", err)
	}
	return toolTextResponse(id, "wrote "+path+"\n", nil)
}

func (s *Server) handlePlaybookRead(id json.RawMessage, args map[string]any) response {
	name, _ := args["name"].(string)
	keyStr, _ := args["session_key"].(string)
	text, err := s.readPlaybook(name, keyStr, stringMapArgument(args["context"]))
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	return toolTextResponse(id, text+"\n", nil)
}

func (s *Server) handlePlaybookRender(id json.RawMessage, args, meta map[string]any) response {
	// name is <stem>[:<group>][:<size>]; everything below uses only the pure
	// stem (loader, plan reservation, tmp file name: Windows forbids ':').
	rawName, _ := args["name"].(string)
	spec, err := wsagent.ParsePlaybookSpec(rawName)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("playbook.render: %w", err))
	}
	name, group := spec.Stem, spec.Group
	callerContext := stringMapArgument(args["context"])
	rootOverride, _ := args["root_override"].(string)
	rootOverride = strings.TrimSpace(rootOverride)
	// tier_override is the unadvertised legacy size argument (T0): it applies
	// only when the name carries no group or size of its own.
	tierOverride, _ := args["tier_override"].(string)
	if spec.Explicit() && strings.TrimSpace(tierOverride) != "" {
		return toolTextResponse(id, "", fmt.Errorf("playbook.render: name %q already carries a group or size; drop tier_override", rawName))
	}
	if spec.Size != "" {
		tierOverride = spec.Size
	}

	// Determine worktree root: root_override (when set) or session-bound root.
	var worktreeRoot string
	if rootOverride != "" {
		var err error
		// Plain-aware, as the lead's own root is: a delegate or bootstrap
		// render binds to a plain folder too.
		rootOverride, err = canonicalSetupRoot(s.gitRunner(), rootOverride)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		worktreeRoot = rootOverride
	} else {
		var err error
		worktreeRoot, err = s.resolveToolRoot(args, meta)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	// Delegate worktrees do not contain the installed resource manifest.
	rsrcRoot, err := s.resolveRsrcRoot("")
	if err != nil {
		return toolTextResponse(id, "", err)
	}

	// Lead-gate: check caller entry to determine whether to mint a child key.
	// mintRoot is empty when caller is not a lead (no mint).
	var mintRoot string
	var parentKey string
	// Override lookup is built for any present session_key (shared helper with
	// the playbook.read path); it is independent of the lead-gate.
	renderSessionKey, _ := args["session_key"].(string)
	renderOverrideLookup, err := buildOverrideLookup(s, renderSessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	topLevelLead := false
	if keyStr, ok := args["session_key"].(string); ok && strings.TrimSpace(keyStr) != "" {
		capturedKey := strings.TrimSpace(keyStr)
		entry, err := s.resolveSession(sessionAccess{mode: sessionAccessLookup, key: capturedKey})
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if entry.found && entry.scope == roleLead {
			mintRoot = entry.root
			if rootOverride != "" {
				mintRoot = rootOverride
			}
			parentKey = entry.key
			topLevelLead = entry.entry().isTopLevelLead()
		}
	}
	callerContext, planStem := renderPlanStem(name, callerContext, topLevelLead)

	// Resolve workflow.lang for language-binding injection.
	renderLangResolver := s.sessionResolver(renderSessionKey, nil)
	renderWorkflowLangRV, err := renderLangResolver.Get(renderSessionKey, wsconfig.ItemWorkflowLang)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	renderProfile, err := s.callerPlaybookProfile(renderSessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	path, planPath, recommendedTier, err := renderPlaybookWithPlanGrouped(s, strings.TrimSpace(renderSessionKey), renderProfile, rsrcRoot, worktreeRoot, name, group, callerContext, s.configOptions(), mintRoot, parentKey, renderWorkflowLangRV.Value, renderOverrideLookup, tierOverride, planStem)
	harness := s.playbookHarness()
	// harness is the discovered caller harness (no render argument names
	// one), so its bundles are discovered with the key too (7334).
	text := s.withRecommendedRenderBindingIn(path, harness, recommendedTier, s.sessionConfigOptions(renderSessionKey), renderSessionKey, s.tierContext(harness, renderSessionKey))
	if planPath != "" {
		text += "\n" + planPathLinePrefix + planPath
	}
	return toolTextResponse(id, text+"\n", err)
}
