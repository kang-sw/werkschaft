package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsreview"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (s *Server) handleGitStatus(id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := s.gitClient().Status(context.Background(), root)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	implTicket, err := activeImplTicket(root, result.Branch.Head, s.environ(), result.ChangedFiles)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	status := gitStatusResult{StatusResult: result, ImplTicket: implTicket, Nudge: implTicketNudge(implTicket)}
	// The ticket index is read from the local cache only: git.status never
	// pays a network round trip for ownership.
	if view := s.loadOwnershipView(root, true); view != nil && view.overlay != nil {
		if implTicket != nil && implTicket.State == "active" {
			implTicket.Owner = view.ownership(implTicket.Stem, implTicket.Status)
		}
		status.Leases = view.callerLeases()
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, status, nil)
	}
	return toolTextResponse(id, formatGitStatusWithImplTicket(result, implTicket)+formatIndexStatus(implTicket, status.Leases), nil)
}

// gitDiffNarrowing names git.diff's narrowing arguments for a fail-closed
// ws/do reply.
const gitDiffNarrowing = `paths, range, or mode: "stat"/"name_only"`

func (s *Server) handleGitDiff(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	rangeValue, _ := args["range"].(string)
	mode, _ := args["mode"].(string)
	result, err := s.gitClient().Diff(ctx, root, wsgit.DiffOptions{Range: rangeValue, Mode: mode, Paths: stringList(args["paths"])})
	if budget, inDo := wsdo.CallBudgetFrom(ctx); inDo && err == nil {
		// Inside ws/do the value lands in the script heap, not the model
		// context: serve the whole diff losslessly up to the ceiling and
		// fail closed above it instead of returning a truncated slice.
		if !wantsJSON(args) {
			if !budget.Fits(len(result.Output)) {
				return toolTextResponse(id, "", budget.Exceeded("git.diff", len(result.Output), gitDiffNarrowing))
			}
			return toolTextResponse(id, result.Output, nil)
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if size := len(raw) + 1; !budget.Fits(size) {
			return toolTextResponse(id, "", budget.Exceeded("git.diff", size, gitDiffNarrowing))
		}
		return toolTextResponse(id, string(raw)+"\n", nil)
	}
	if err == nil {
		// Bound the output before encoding: a direct reply lands in the
		// model context, and a ws/do script returning it whole is
		// byte-sliced at the outer MaxReturnBytes, where a sliced result is
		// unparseable. TruncateDiffResult applies the raw
		// cap, then shrinks escape-heavy diffs (quotes, backslashes and
		// control bytes inflate up to 6x when encoded) until the compact
		// result encoding fits; a JSON string is strictly smaller than that
		// encoding, so the text branch is bounded by the same call. The
		// truncation notice suggests alternatives based on mode and path count.
		result = wsgit.TruncateDiffResult(result)
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, result.Output, err)
}

func (s *Server) handleGitLog(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	rangeValue, _ := args["range"].(string)
	includeBody, _ := args["include_body"].(bool)
	paths := stringList(args["paths"])
	result, err := s.gitClient().Log(ctx, root, wsgit.LogOptions{Range: rangeValue, Limit: intFromArgument(args["limit"], 20), IncludeBody: includeBody, Paths: paths})
	if err == nil {
		shas := make([]string, 0, len(result.Commits))
		for _, c := range result.Commits {
			shas = append(shas, c.Hash)
		}
		rows := s.lookupCommitProvenance(ctx, root, shas)
		for i := range result.Commits {
			if p, ok := rows[result.Commits[i].Hash]; ok {
				result.Commits[i].Provenance = &p
			}
		}
	}

	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, formatGitLog(result), err)
}

func (s *Server) handleGitFollowups(id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := wsrationale.OpenFollowups(context.Background(), s.gitRunner(), root, wsrationale.FollowupOptions{
		Range:    optString(args["range"]),
		Category: optString(args["category"]),
		MinLevel: optString(args["min_level"]),
	})
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, wsrationale.FormatFollowups(result), err)
}

// rationaleJSONObserverKey scopes the strict formatter probe to one dispatch.
type rationaleJSONObserverKey struct{}

func (s *Server) handleRationaleQuery(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	for _, name := range []string{"before", "detail"} {
		if value, present := args[name]; present {
			if _, ok := value.(string); !ok {
				return toolTextResponse(id, "", fmt.Errorf("%s must be a string; got %s", name, jsonValueTypeName(value)))
			}
		}
	}
	for _, name := range []string{"paths", "kinds"} {
		value, present := args[name]
		if err := typedArrayRejection(name, value, present); err != nil {
			return toolTextResponse(id, "", err)
		}
		if items, ok := value.([]any); ok {
			for _, item := range items {
				if _, ok := item.(string); !ok {
					return toolTextResponse(id, "", fmt.Errorf("%s must be an array of strings; got %s element", name, jsonValueTypeName(item)))
				}
			}
		}
	}

	if value, present := args["include_merges"]; present && value != nil {
		if _, ok := value.(bool); !ok {
			return toolTextResponse(id, "", fmt.Errorf("include_merges must be a bool; got %s", jsonValueTypeName(value)))
		}
	}

	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var includeMerges *bool
	if b, ok := args["include_merges"].(bool); ok {
		includeMerges = &b
	}
	opts := wsrationale.Options{
		Before:        optString(args["before"]),
		Detail:        optString(args["detail"]),
		Query:         optString(args["query"]),
		Paths:         stringList(args["paths"]),
		Site:          optString(args["site"]),
		Occurrence:    intFromArgument(args["occurrence"], 0),
		Pickaxe:       optString(args["pickaxe"]),
		Since:         optString(args["since"]),
		Until:         optString(args["until"]),
		Stems:         stringList(args["stems"]),
		ExcludeStem:   optString(args["exclude_stem"]),
		Kinds:         stringList(args["kinds"]),
		IncludeMerges: includeMerges,
		Order:         optString(args["order"]),
		Limit:         intFromArgument(args["limit"], 0),
	}
	runner := s.rationaleGitRunner()
	opts.CommitSource = s.rationaleCommitSource(runner)
	// The corpus cache only serves the default/path/text scan; pickaxe and
	// site keep their separate scans and never lazily create (or consult) it.
	if opts.Pickaxe == "" && opts.Site == "" {
		opts.CorpusCache = s.rationaleCorpusCache()
	}
	result, err := wsrationale.Query(ctx, runner, root, opts)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if opts.Detail == wsrationale.DetailFull {
		var shas []string
		seen := map[string]bool{}
		for _, th := range result.Threads {
			for _, r := range th.Records {
				if r.Kind == "commit" && !seen[r.Hash] {
					seen[r.Hash] = true
					shas = append(shas, r.Hash)
				}
			}
		}
		rows := s.lookupCommitProvenance(ctx, root, shas)
		for ti := range result.Threads {
			for ri := range result.Threads[ti].Records {
				r := &result.Threads[ti].Records[ri]
				if r.Kind == "commit" {
					if p, ok := rows[r.Hash]; ok {
						r.Provenance = &p
					}
				}
			}
		}

	}
	if opts.Detail != wsrationale.DetailFull {
		if wantsJSON(args) {
			return toolTextResponse(id, wsrationale.FormatJSONBounded(result, wsrationale.CompactByteCeiling-1)+"\n", nil)
		}
		return toolTextResponse(id, wsrationale.FormatTextBounded(result, wsrationale.CompactByteCeiling), nil)
	}

	if budget, inDo := wsdo.CallBudgetFrom(ctx); inDo {
		// Inside ws/do: no 32 KiB record budget and no 4096-byte record
		// text cut; the whole result fits the ceiling or fails closed. The
		// default thread limit and the scan caps stay.
		const narrowing = "limit, paths, or a narrower query"
		if wantsJSON(args) {
			observe, _ := ctx.Value(rationaleJSONObserverKey{}).(func(int, bool))
			text, ok := wsrationale.FormatJSONWithinObserved(result, budget.Max()-1, observe)
			if !ok {
				return toolTextResponse(id, "", budget.Exceeded("rationale.query", -1, narrowing))
			}
			return toolTextResponse(id, text+"\n", nil)
		}
		text := wsrationale.FormatText(result)
		if !budget.Fits(len(text)) {
			return toolTextResponse(id, "", budget.Exceeded("rationale.query", len(text), narrowing))
		}
		return toolTextResponse(id, text, nil)
	}
	if wantsJSON(args) {
		return toolTextResponse(id, wsrationale.FormatJSONBounded(result, 32767)+"\n", nil)
	}
	return toolTextResponse(id, wsrationale.FormatTextBounded(result, 32768), nil)
}

func (s *Server) handleGitMergeBase(id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	base, _ := args["base"].(string)
	head, _ := args["head"].(string)
	result, err := s.gitClient().MergeBase(context.Background(), root, base, head)
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, formatMergeBase(result), err)
}

func (s *Server) handleGitMerge(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	var preReview string
	if raw, present := args["pre_review"]; present {
		var ok bool
		preReview, ok = raw.(string)
		if !ok || (preReview != "full" && preReview != "lite" && preReview != "skip") {
			return toolTextResponse(id, "", fmt.Errorf("git.merge: pre_review must be full, lite, or skip"))
		}
	}
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	mergeBranch := optString(args["branch"])
	if mergeBranch == "" {
		mergeBranch = optString(args["target"])
	}
	unlock, err := wsgit.LockGitTransactionWithMeta(ctx, s.gitRunner(), root, wsgit.LockHolderMeta{Operation: "git.merge", SessionKey: optString(args["session_key"]), Worktree: root, Branch: mergeBranch})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	defer unlock()
	strategy, _ := args["strategy"].(string)
	branch, _ := args["branch"].(string)
	target, _ := args["target"].(string)
	releaseOverride, _ := args["release_target_override"].(bool)
	watermarkOverride, _ := args["watermark_override"].(bool)
	reason, _ := args["reason"].(string)
	expectedSource, _ := args["expected_source_oid"].(string)
	expectedTarget, _ := args["expected_target_oid"].(string)
	title, _ := args["title"].(string)
	description, _ := args["description"].(string)
	mergeAIContextRaw, mergeAIContextPresent := args["ai_context"]
	if err := typedArrayRejection("ai_context", mergeAIContextRaw, mergeAIContextPresent); err != nil {
		return toolTextResponse(id, "", err)
	}
	// Resolve the worktree pool root the same way worktree.acquire does, so a
	// held-target refusal can name a parallel lead's housekeeping checkout as
	// such. A worktree-listing failure passes no pool roots (unknown pool)
	// rather than failing the merge; a config load error (a malformed
	// committed repo file) fails loud like every other repo-anchored reader.
	var mergePoolRoots []string
	mergeSizeGuard := defaultMergeSizeGuard()
	var watermarkLookup wsreview.PolicyLookup
	if mergeKey, ok := args["session_key"].(string); ok && strings.TrimSpace(mergeKey) != "" {
		resolver := s.sessionResolver(mergeKey, builtinConfigDefaults())
		poolRV, poolErr := resolver.Get(mergeKey, wsconfig.ItemWorktreePool)
		if poolErr != nil {
			return toolTextResponse(id, "", fmt.Errorf("git.merge: %w", poolErr))
		}
		mergeSizeGuard = resolveMergeSizeGuard(&resolver, mergeKey)
		watermarkLookup = wsreview.ConfigPolicyLookup(&resolver, mergeKey)
		if entries, lerr := listWorktrees(ctx, s.gitRunner(), root); lerr == nil && len(entries) > 0 {
			mergePoolRoots = ownedPoolRoots(poolRV.Value, entries[0].Path)
		}
	}
	key := strings.TrimSpace(optString(args["session_key"]))
	p := s.assembleCommitProvenance(key, root)
	var trailers []string
	if s.commitProvenanceMode(key) == commitProvenanceAll {
		if trailer := p.Trailer(); trailer != "" {
			trailers = []string{trailer}
		}
	}
	if preReview != "" {
		trailers = append(trailers, "Pre-Review: "+preReview)
	}
	result, err := mergeImplBranch(ctx, root, s.gitRunner(), branch, target, wsgit.CommitOptions{
		Title: title, Description: description, AIContext: stringList(mergeAIContextRaw), UpdatedTickets: stringList(args["updated_tickets"]),
		Trailers: trailers,
	}, implMergeAcknowledgement{Strategy: strategy, ReleaseTargetOverride: releaseOverride, WatermarkOverride: watermarkOverride, Reason: reason, ExpectedSourceOID: expectedSource, ExpectedTargetOID: expectedTarget}, mergePoolRoots, mergeSizeGuard, watermarkLookup)
	caller := s.captureMergedImplLeaseCaller(ctx, root, result, err)
	if err == nil && result.Status == "merged" && result.Commit != "" {
		p.Branch = result.Target
		p.Kind = wsprovenance.KindMerge
		s.recordCommitProvenance(root, result.Commit, p)
	}
	// The next locked tickets.close can inspect the landed HEAD's provenance.
	unlock()
	result.Diagnostics = append(result.Diagnostics, s.releaseMergedImplLeases(ctx, root, result, caller)...)
	s.prepareMergeWatermarkHint(key, &result)
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, result.text(), err)
}

func (s *Server) handleWorktreeAcquire(ctx context.Context, id json.RawMessage, args map[string]any) response {
	key, entry, err := s.requireWorktreeLeaseSessionKey("worktree.acquire", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	targetBranch, _ := args["target_branch"].(string)
	base, _ := args["base"].(string)
	if strings.TrimSpace(base) == "" {
		return toolTextResponse(id, "", fmt.Errorf("worktree.acquire: base is required"))
	}
	if _, legacy := args["sparse_paths"]; legacy {
		return toolTextResponse(id, "", fmt.Errorf("worktree.acquire: sparse_paths was removed; pass profile instead (profile %q is the ai-docs checkout sparse_paths: [\"ai-docs\"] gave)", worktreeProfileHousekeeping))
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	profiles, err := resolveWorktreeProfiles(&resolver)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("worktree.acquire: %w; fix or reset that profile (config.list shows the family's value_schema) before acquiring", err))
	}
	profileName, _ := args["profile"].(string)
	profileName = strings.TrimSpace(profileName)
	if profileName == "" {
		return toolTextResponse(id, "", fmt.Errorf("worktree.acquire: profile is required; resolved profiles: %s", worktreeProfileNames(profiles)))
	}
	profile, found := findWorktreeProfile(profiles, profileName)
	if !found {
		return toolTextResponse(id, "", fmt.Errorf("worktree.acquire: unknown profile %q; resolved profiles: %s", profileName, worktreeProfileNames(profiles)))
	}
	poolRV, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("worktree.acquire: %w", err))
	}
	worktreeTrash.maybeSweep(s.gitRunner(), entry.root, poolRV.Value)
	// The worktree key never exceeds the caller's scope: a delegate's acquire
	// mints a delegate key, so leasing a worktree cannot escalate to lead.
	mintScope := entry.scope
	result, err := acquireWorktreeWithOptions(ctx, worktreeIdentityRunner(s.gitRunner(), wsstate.NewManager(s.stateOptions())), s.environ(), entry.root, base, targetBranch, profile, poolRV.Value, key, func(mintPath string) (string, error) {
		wsstate.NewManager(s.stateOptions()).InvalidateParallelWorktreeMode(mintPath)
		// A new key inherits the caller's session override. Project config is
		// clone-wide and prepare.mode has no repo scope, so reuse prepareGate's
		// memo. A failed config read resolves to off and mints unconfirmed.
		s.codeCatalog.mu.RLock()
		memo, cached := s.codeCatalog.prepareModes[key]
		s.codeCatalog.mu.RUnlock()
		mode := memo.mode
		if !cached || memo.generation != webResearchConfigGeneration.Load() {
			mode = s.prepareMode(key)
		}
		resolved, err := s.resolveSession(sessionAccess{
			mode: sessionAccessMintIdentity, root: mintPath, scope: mintScope, parent: key,
			confirmPrepare: mode == PrepareModeEnforce,
		})
		return resolved.key, err
	}, worktreeAcquireOptions{PoolLockMeta: wsgit.LockHolderMeta{Operation: "worktree.acquire", SessionKey: key, Worktree: entry.root, Branch: targetBranch}, InspectOccupancy: s.inspectWorktreeAcquireOccupancy, FenceExec: s.worktreeAcquireExecFence, ActiveExecJobs: s.worktreeActiveExecJobs})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// Track the published lease in memory for the turn-done nudge; a failed
	// admin-dir read only loses the nudge, never the acquire.
	if adminDir, aerr := resolveWorktreeProvisionAdmin(ctx, s.gitRunner(), result.Path); aerr == nil {
		childWorktreeLeases.track(trackedWorktreeLease{Path: result.Path, AdminDir: adminDir, WorkerKey: result.WorkerKey, ParentKey: key, Conversation: s.conversation})
	}
	staleAfter, preservedLimit := worktreeNudgeThresholds(&resolver, key)
	if nudge, err := poolNudge(ctx, s.gitRunner(), entry.root, result.Pool, staleAfter, preservedLimit, time.Now()); err != nil {
		result.Warnings = append(result.Warnings, "stale-pool check failed: "+err.Error())
	} else {
		result.Nudge = nudge
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, result.text(), nil)
}

func (s *Server) handleWorktreeRelease(ctx context.Context, id json.RawMessage, args map[string]any) response {
	key, callerEntry, err := s.requireWorktreeLeaseSessionKey("worktree.release", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	unlock, err := wsgit.LockGitTransactionWithMeta(ctx, s.gitRunner(), callerEntry.root, wsgit.LockHolderMeta{Operation: "worktree.release", SessionKey: key, Worktree: callerEntry.root})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	defer unlock()
	path, _ := args["path"].(string)
	workerKey, _ := args["key"].(string)
	path = strings.TrimSpace(path)
	workerKey = strings.TrimSpace(workerKey)
	if path == "" && workerKey == "" {
		return toolTextResponse(id, "", fmt.Errorf("worktree.release: path or key is required"))
	}
	if path == "" {
		wentry, ok := s.lookupSession(workerKey)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("worktree.release: key %q is not a known session key", workerKey))
		}
		path = wentry.root
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	poolRV, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("worktree.release: %w", err))
	}
	lookup := func(name string) (resolvedWorktreeProfile, bool, error) {
		profiles, err := resolveWorktreeProfiles(&resolver)
		return staticProfileLookup(profiles, err)(name)
	}
	force, _ := args["force"].(bool)
	topLevel := callerEntry.isTopLevelLead()
	if force {
		// force cleans another holder's worktree and cancels the turns of
		// agents bound before it, so only a root lead session may use it.
		if !topLevel {
			return toolTextResponse(id, "", fmt.Errorf("worktree.release refuses force: only a root lead session (a lead key with no parent) may force a release; this key is a worker's or a child's. Nothing was changed. Release by identity, or ask the root lead"))
		}
	}
	worktreeTrash.maybeSweep(s.gitRunner(), callerEntry.root, poolRV.Value)
	caller := &worktreeReleaseCaller{LeadKey: key, WorkerKey: workerKey, IsTopLevelLead: topLevel, IsAncestor: s.sessions.isAncestor, Force: force, CheckChildren: func(ctx context.Context, target string) error {
		return s.closeOwnedIdleWorktreeChildren(ctx, target, key)
	}, CheckExecJobs: s.checkWorktreeLiveExecJobs, FenceExec: s.worktreeExecFence, CheckNotice: s.checkWorktreeReleaseNotice, Released: s.notifyWorktreeReleased}
	defer wsstate.NewManager(s.stateOptions()).InvalidateParallelWorktreeMode(path)
	result, err := releaseWorktreeAs(ctx, s.gitRunner(), s.environ(), path, poolRV.Value, lookup, caller)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	childWorktreeLeases.forget(result.Path)
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, result.text(), nil)
}

func (s *Server) handleWorktreeRemove(id json.RawMessage, args map[string]any) response {
	key, err := s.requireLeadSessionKey("worktree.remove", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	path, _ := args["path"].(string)
	workerKey, _ := args["key"].(string)
	path = strings.TrimSpace(path)
	workerKey = strings.TrimSpace(workerKey)
	if path == "" && workerKey == "" {
		return toolTextResponse(id, "", fmt.Errorf("worktree.remove: path or key is required"))
	}
	if path == "" {
		wentry, ok := s.lookupSession(workerKey)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("worktree.remove: key %q is not a known session key", workerKey))
		}
		path = wentry.root
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	poolRV, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("worktree.remove: %w", err))
	}
	lookup := func(name string) (resolvedWorktreeProfile, bool, error) {
		profiles, err := resolveWorktreeProfiles(&resolver)
		return staticProfileLookup(profiles, err)(name)
	}
	staleAfter, _ := worktreeNudgeThresholds(&resolver, key)
	// The caller's repository resolves an unregistered pool directory,
	// which git cannot resolve from the directory itself.
	callerRoot := ""
	if lead, ok := s.lookupSession(key); ok {
		callerRoot = lead.root
		worktreeTrash.maybeSweep(s.gitRunner(), callerRoot, poolRV.Value)
	}
	defer wsstate.NewManager(s.stateOptions()).InvalidateParallelWorktreeMode(path)
	result, err := removeWorktreeFenced(context.Background(), s.gitRunner(), s.environ(), path, poolRV.Value, staleAfter, time.Now(), lookup, s.worktreeExecFence, s.worktreeOccupancy, callerRoot)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if result.Path != "" {
		childWorktreeLeases.forget(result.Path)
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, result.text(), nil)
}

const worktreeListTimeout = 90 * time.Second

func (s *Server) handleWorktreeList(ctx context.Context, id json.RawMessage, args map[string]any) response {
	ctx, cancel := context.WithTimeout(ctx, worktreeListTimeout)
	defer cancel()
	key, err := s.requireLeadSessionKey("worktree.list", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	entry, _ := s.lookupSession(key) // requireLeadSessionKey verified it exists and is lead
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	poolRV, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("worktree.list: %w", err))
	}
	worktreeTrash.maybeSweep(s.gitRunner(), entry.root, poolRV.Value)
	result, err := listPoolWorktrees(ctx, s.gitRunner(), entry.root, poolRV.Value, s.sessions.recordMtime, worktreeListRuntime{Occupancy: s.worktreeOccupancySnapshot, ActiveJobs: s.worktreeActiveExecJobs})
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	return toolTextResponse(id, result.text(), err)
}

func (s *Server) handleGitCommit(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	unlock, err := wsgit.LockGitTransactionWithMeta(ctx, s.gitRunner(), root, wsgit.LockHolderMeta{Operation: "git.commit", SessionKey: optString(args["session_key"]), Worktree: root, Branch: optString(args["expected_branch"])})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	defer unlock()
	title, _ := args["title"].(string)
	description, _ := args["description"].(string)
	aiContextRawValue, aiContextPresent := args["ai_context"]
	aiContextItems, aiContextIsArray := aiContextRawValue.([]any)
	aiContextRawEntryCount := -1
	aiContextRawBytes := 0
	if aiContextIsArray {
		aiContextRawEntryCount = len(aiContextItems)
		for _, item := range aiContextItems {
			if text, ok := item.(string); ok {
				aiContextRawBytes += len(text)
			}
		}
	}
	if err := typedArrayRejection("ai_context", aiContextRawValue, aiContextPresent); err != nil {
		// Emit the debug event on the reject path too — the ring buffer
		// exists specifically to diagnose ai_context arrival shape, and a
		// wrong-type call is exactly the case it needs to catch.
		// type_mismatch distinguishes it from the absent/empty/all-blank
		// events normalizeCommitOptions classifies below.
		s.debugEvent("git.commit.ai_context_received", map[string]any{
			"present":               aiContextPresent,
			"raw_entry_count":       aiContextRawEntryCount,
			"raw_bytes":             aiContextRawBytes,
			"post_trim_entry_count": 0,
			"type_mismatch":         true,
		})
		return toolTextResponse(id, "", err)
	}
	// Use stringListKeepBlank, not stringList: stringList silently drops
	// exact-empty-string entries, which would make an ["" ] payload
	// indistinguishable from an empty array by the time wsgit sees it.
	// wsgit.normalizeCommitOptions is the single source of truth for
	// TrimSpace-based blank classification (shared with the CLI commit
	// path); it needs the untouched, type-checked entries to classify
	// "present but all blank" the same way regardless of whether an
	// entry is "" or whitespace-only.
	aiContext := stringListKeepBlank(aiContextRawValue)
	aiContextPostTrimCount := 0
	for _, entry := range aiContext {
		if strings.TrimSpace(entry) != "" {
			aiContextPostTrimCount++
		}
	}
	s.debugEvent("git.commit.ai_context_received", map[string]any{
		"present":               aiContextPresent,
		"raw_entry_count":       aiContextRawEntryCount,
		"raw_bytes":             aiContextRawBytes,
		"post_trim_entry_count": aiContextPostTrimCount,
	})
	// SparseScopeActive is computed here, not inside wsgit: the
	// {#260720-wsdoc-commit-boundary} rule forbids wsdoc importing wsgit,
	// not the reverse, and internal/mcp already imports both — the
	// established bridge for this shape (mirrors the Verifier injection
	// above). wsdoc.SparseCheckoutActive is the cheap gate (no index
	// enumeration), matching #260810's guardrail that the unscoped path
	// (the common case) pays no extra cost.
	expectedBranch, _ := args["expected_branch"].(string)
	// followups is an argument-level gate (the tool is shared with workers
	// and delegates): checked before Commit stages anything, so a refused
	// call mutates nothing. resolves is open to every caller because the
	// fixing commit is usually not the root lead's.
	followups, followupsPresent, err := followupsArgument(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if followupsPresent && len(followups) > 0 {
		if err := s.requireRootLeadForFollowups(args); err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	resolvesRaw, resolvesPresent := args["resolves"]
	if err := typedArrayRejection("resolves", resolvesRaw, resolvesPresent); err != nil {
		return toolTextResponse(id, "", err)
	}
	resolves := stringList(resolvesRaw)
	// Resolve warnings read the history before this commit lands; they
	// never block it.
	var resolveWarnings []string
	if len(resolves) > 0 {
		warnings, werr := wsrationale.ResolveWarnings(ctx, s.gitRunner(), root, resolves)
		if werr != nil {
			warnings = []string{fmt.Sprintf("resolves: could not check ids against history: %v", werr)}
		}
		resolveWarnings = warnings
	}
	updatedTickets := stringList(args["updated_tickets"])
	key := strings.TrimSpace(optString(args["session_key"]))
	p := s.assembleCommitProvenance(key, root)
	var trailers []string
	if mode := s.commitProvenanceMode(key); mode == commitProvenanceCommit || mode == commitProvenanceAll {
		if trailer := p.Trailer(); trailer != "" {
			trailers = []string{trailer}
		}
	}
	result, err := wsgit.Client{Runner: s.gitRunner(), Verifier: s.verifyAdapter}.Commit(ctx, root, wsgit.CommitOptions{
		Paths:                         stringList(args["paths"]),
		Title:                         title,
		Description:                   description,
		AIContext:                     aiContext,
		UpdatedTickets:                updatedTickets,
		SuppressInferredTicketUpdates: updatedTickets != nil && len(updatedTickets) == 0,
		Followups:                     followups,
		Resolves:                      resolves,
		Trailers:                      trailers,
		ExpectedBranch:                expectedBranch,
		SparseScopeActive:             wsdoc.SparseCheckoutActiveEnv(root, s.environ()),
	})
	if err == nil && result.Hash != "" {
		p.Branch = strings.TrimSpace(expectedBranch)
		p.Kind = wsprovenance.KindCommit
		s.recordCommitProvenance(root, result.Hash, p)
	}
	if err == nil {
		result.Warnings = append(result.Warnings, resolveWarnings...)
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, err)
	}
	// Re-inject the current session's todo summary after the commit output
	// (text mode only). resolveToolRoot already required session_key, so it is
	// available in args.
	commitText := formatGitCommit(result)
	commitKey, _ := args["session_key"].(string)
	commitKey = strings.TrimSpace(commitKey)
	if commitKey != "" {
		// An all-done or all-deferred list has nothing to update, and its
		// summary renders as a bare "..." block, so it adds no reminder.
		if rec, ok := s.sessions.readState(commitKey, partTodos); ok && hasActiveTodo(rec.Todos) {
			commitText += fmt.Sprintf("\n## TODO(%s reminder: update this if stale)\n%s\n", s.runtimeNamespace(), renderTodos(rec.Todos, false))
		}
	}
	commitText = appendSessionKeyTip(commitText, commitKey)
	return toolTextResponse(id, commitText, err)
}
