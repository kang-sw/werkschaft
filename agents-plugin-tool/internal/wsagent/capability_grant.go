package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// grantsOf is a memory-only snapshot. An unloaded legacy slot grants nothing.
func (r *Runner) grantsOf(id, dir string) capabilityGrants {
	slot := r.permissionSlot(id, dir)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if !slot.loaded || slot.err != nil {
		return capabilityGrants{}
	}
	return cloneCapabilityGrants(slot.grants)
}

func cloneCapabilityGrants(g capabilityGrants) capabilityGrants {
	g.Active = slices.Clone(g.Active)
	for i := range g.Active {
		g.Active[i].Paths = slices.Clone(g.Active[i].Paths)
		g.Active[i].Commands = slices.Clone(g.Active[i].Commands)
	}
	g.History = slices.Clone(g.History)
	return g
}

func parseCapabilityGrants(raw []byte) (capabilityGrants, error) {
	var members map[string]json.RawMessage
	if len(raw) == 0 {
		return capabilityGrants{}, nil
	}
	if err := json.Unmarshal(raw, &members); err != nil {
		return capabilityGrants{}, err
	}
	var g capabilityGrants
	if member, ok := members["capability_grants"]; ok {
		if err := json.Unmarshal(member, &g); err != nil {
			return g, fmt.Errorf("invalid capability_grants: %w", err)
		}
	}
	if len(g.History) > maxGrantHistory {
		g.History = slices.Clone(g.History[len(g.History)-maxGrantHistory:])
	}
	return g, nil
}

func (g *capabilityGrants) remember(e capabilityGrantEvent) {
	g.History = append(g.History, e)
	if len(g.History) > maxGrantHistory {
		g.History = slices.Clone(g.History[len(g.History)-maxGrantHistory:])
	}
}

func (g capabilityGrants) appliedLevel() PermissionLevel {
	level := g.BaseLevel
	for _, grant := range g.Active {
		if grant.Applied && grant.Authority.rank() > level.rank() {
			level = grant.Authority
		}
	}
	return level
}

// grantCeiling mirrors agentCeiling's detached lead fallback, using resident
// permission state only. Grant validation must not refresh a legacy sidecar.
func (r *Runner) grantCeiling(parent ParentRef) (PermissionLevel, error) {
	return r.grantCeilingWith(parent, r.grantRecordOf)
}

func (r *Runner) grantCeilingWith(parent ParentRef, lookup func(string) (Record, bool)) (PermissionLevel, error) {
	rec, ok := lookup(parent.ReplyID)
	if parent.Kind == ParentLead && (!ok || !rec.Lead) {
		return PermissionWorkdirWrite, nil
	}
	if !ok || rec.ClosedAt != "" {
		return "", fmt.Errorf("ancestor must be open with a current permission level")
	}
	level, explicit, err := r.residentPermissionSelection(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
	if parent.Kind == ParentLead {
		level, _, err = r.resolveLeadPermission(rec, level, explicit, err)
		if err == nil && level == "" {
			return PermissionWorkdirWrite, nil
		}
	} else if !explicit && err == nil && rec.ResolvedDefinition != nil {
		level = legacyWorkerPermission(*rec.ResolvedDefinition)
	}
	if err != nil {
		return "", err
	}
	if level.rank() == 0 {
		return "", fmt.Errorf("ancestor must have a current permission level")
	}
	return level, nil
}

// grantDescendant generalizes ownership only for capability mutations. Other
// agent controls deliberately retain ownAgent's direct-child rule.
func (r *Runner) grantDescendant(tool string, caller AgentCaller, address string) (Record, error) {
	id := agentID(address)
	rec, ok := r.memoryRecordOf(id)
	if ok && id != caller.Parent.ReplyID && rec.ClosedAt == "" && !rec.Lead && r.grantAncestor(caller.Parent, rec) {
		return rec, nil
	}
	return Record{}, &requestError{status: http.StatusNotFound, msg: tool + ": target must be an open hosted worker strictly descended from this session"}
}

func (r *Runner) grantAncestor(ancestor ParentRef, target Record) bool {
	seen := map[string]bool{target.ReplyID: true}
	for p := target.Parent; p != nil; {
		if *p == ancestor {
			return true
		}
		if seen[p.ReplyID] {
			return false
		}
		seen[p.ReplyID] = true
		rec, ok := r.memoryRecordOf(p.ReplyID)
		if !ok {
			return false
		}
		p = rec.Parent
	}
	return false
}

// holdGrantAdmission acquires descendant first, then walks upward, matching
// setPermissionLevel. It holds every intermediate parent stable as well.
func (r *Runner) holdGrantAdmission(target Record, caller AgentCaller) func() {
	return r.holdGrantAdmissionMode(target, caller, false)
}

// holdGrantAdmissionMode with exclusiveCaller takes the caller's own slot
// exclusively, last (still descendant first, never upgraded from a read
// lock), so an Owner lead grant commit serializes with every other lead
// permission write and admission.
func (r *Runner) holdGrantAdmissionMode(target Record, caller AgentCaller, exclusiveCaller bool) func() {
	slot := r.permissionSlot(target.ReplyID, wsdashboard.SessionDir(r.opts.Dir, target.ReplyID))
	slot.admission.Lock()
	releases := []func(){slot.admission.Unlock}
	holdCaller := func() {
		top := r.permissionSlot(caller.Parent.ReplyID, wsdashboard.SessionDir(r.opts.Dir, caller.Parent.ReplyID))
		top.admission.Lock()
		releases = append(releases, top.admission.Unlock)
	}
	seen := map[string]bool{target.ReplyID: true}
	for p := target.Parent; p != nil && !seen[p.ReplyID]; {
		seen[p.ReplyID] = true
		if exclusiveCaller && *p == caller.Parent {
			holdCaller()
			exclusiveCaller = false
			break
		}
		releases = append(releases, r.holdParentAdmission(p))
		if *p == caller.Parent {
			break
		}
		rec, ok := r.memoryRecordOf(p.ReplyID)
		if !ok {
			break
		}
		p = rec.Parent
	}
	if exclusiveCaller && !seen[caller.Parent.ReplyID] {
		holdCaller()
	}
	return func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
}

func grantForbidden(tool, rule string) error {
	return &requestError{status: http.StatusForbidden, msg: tool + ": " + rule}
}

var grantCommandName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

func grantCommandDenied(name string) bool {
	name = strings.ToLower(name)
	for _, suffix := range []string{".exe", ".com", ".cmd", ".bat"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return slices.Contains(strings.Fields("sh bash zsh dash fish ksh csh tcsh env xargs sudo su doas nohup timeout nice exec eval command builtin time watch python python3 node deno bun perl ruby php lua osascript awk gawk tclsh"), name)
}

// grantTildeRefused reports whether a grant path's '~' is refused. Before
// resolution canonical is empty. Off Windows any '~' is refused. On Windows an
// element starting with '~' (home shorthand) is refused, while an 8.3 short
// name such as RUNNER~1 in a temp path is allowed only when canonicalization
// (EvalSymlinks expands short names) leaves no '~'. The stored, enforced path
// therefore keeps the no-'~' invariant.
func grantTildeRefused(windows bool, raw, canonical string) bool {
	if !strings.ContainsRune(raw, '~') {
		return false
	}
	if !windows {
		return true
	}
	for _, e := range strings.FieldsFunc(raw, func(c rune) bool { return c == '\\' || c == '/' }) {
		if strings.HasPrefix(e, "~") {
			return true
		}
	}
	return strings.ContainsRune(canonical, '~')
}

func (r *Runner) canonicalGrantPath(path string) (string, error) {
	windows := runtime.GOOS == "windows"
	refuse := func() (string, error) {
		return "", badRequest("agent.grant: paths must be absolute, with no NUL or ~")
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || grantTildeRefused(windows, path, "") {
		return refuse()
	}
	protect := wsdashboard.NewProviderCredentialProtection()
	if protect.DeniesName(path) {
		return "", grantForbidden("agent.grant", "provider credential paths are protected")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", badRequest("agent.grant: paths must exist and resolve without dangling symlinks: %v", err)
	}
	if grantTildeRefused(windows, path, real) {
		return refuse()
	}
	if err := protect.CheckPath(real); err != nil {
		return "", grantForbidden("agent.grant", err.Error())
	}
	cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: r.opts.Config.CacheHome})
	if err != nil {
		return "", grantForbidden("agent.grant", "cannot resolve protected daemon cache root")
	}
	for _, base := range []string{r.opts.Dir, cache} {
		if base == "" {
			continue
		}
		// The state directory may itself be reached through a symlink.
		if resolved, err := filepath.EvalSymlinks(base); err == nil {
			base = resolved
		}
		if pathWithin(base, real) || pathWithin(real, base) {
			return "", grantForbidden("agent.grant", "daemon state and cache directories are protected")
		}
	}
	return real, nil
}

func (r *Runner) granterLive(id string) bool {
	rec, ok := r.memoryRecordOf(id)
	return !ok || rec.ClosedAt == ""
}

func (r *Runner) grantWriteReach(caller AgentCaller, level PermissionLevel, path string) bool {
	if level == PermissionFull {
		return true
	}
	root := caller.Root
	if caller.Parent.Kind == ParentConversation {
		if rec, ok := r.memoryRecordOf(caller.Parent.ReplyID); ok {
			root = rec.Root
		}
	}
	if real, err := filepath.EvalSymlinks(root); err == nil && pathWithin(real, path) {
		return true
	}
	g := r.grantsOf(caller.Parent.ReplyID, wsdashboard.SessionDir(r.opts.Dir, caller.Parent.ReplyID))
	for _, grant := range g.Active {
		if !r.grantLive(caller.Parent.ReplyID, grant) {
			continue
		}
		for _, p := range grant.Paths {
			if p.Access == GrantAccessWrite && pathWithin(p.Path, path) {
				return true
			}
		}
	}
	return false
}

// AgentGrant persists one narrowed exception on a hosted descendant. A
// top-level interactive lead asking for write paths beyond its reach gets one
// Owner approval card first (owner_grant_approval.go); on Allow the Owner
// lead grant and the child grant commit together or not at all.
func (r *Runner) AgentGrant(ctx context.Context, caller AgentCaller, req AgentGrantRequest) (AgentGrantResult, error) {
	const tool = "agent.grant"
	var result AgentGrantResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if len(req.ExtraPaths)+len(req.ExtraCommands) == 0 && req.Authority == "" {
		return result, badRequest(tool + ": at least one capability dimension is required")
	}
	if len(req.ExtraPaths) > maxGrantEntriesPerCall || len(req.ExtraCommands) > maxGrantEntriesPerCall {
		return result, badRequest(tool + ": at most 16 entries per dimension per call")
	}
	target, err := r.grantDescendant(tool, caller, req.Address)
	if err != nil {
		return result, err
	}
	lead, mode := r.ownerGrantLead(caller)
	var prompt ownerGrantPrompt
	result, notice, err := r.commitGrant(ctx, caller, req, target.ReplyID, mode, nil, lead, &prompt)
	if err == nil && len(prompt.dirs) > 0 {
		leadConv := r.resident(lead.ReplyID)
		if leadConv == nil {
			return AgentGrantResult{}, endedError(lead)
		}
		if err = leadConv.approveOwnerGrant(ctx, lead.OpenGen, target.ReplyID, prompt.dirs); err != nil {
			return AgentGrantResult{}, err
		}
		result, notice, err = r.commitGrant(ctx, caller, req, target.ReplyID, ownerGrantAsk, &prompt, lead, nil)
		if err == nil && r.notify != nil {
			r.notify(lead.ReplyID, lead.Root)
		}
	}
	if err != nil {
		return AgentGrantResult{}, err
	}
	r.capabilityGrantNotice(target.ReplyID, caller.Parent.ReplyID, notice, "added", result.Native)
	return result, nil
}

// commitGrant runs one grant attempt on the target loop. Before a card
// (approved nil) out-of-reach write paths of an eligible lead are only
// validated and returned in pending, with nothing written. After Allow it
// rechecks the target, the lead's identity and generation, that every
// request path still resolves to the canonical path the card was built from
// (a symlink retargeted meanwhile, even into existing reach, refuses) and
// that every still-missing path is one the user approved, rechecks
// cancellation, then writes any needed Owner lead grant (none when a
// concurrent one now covers it) before the child grant, rolling back exactly
// that lead grant if the child write fails. Once both are written the call
// succeeds: an idle target's elevation settles inside the child write.
func (r *Runner) commitGrant(ctx context.Context, caller AgentCaller, req AgentGrantRequest, target string, mode ownerGrantMode, approved *ownerGrantPrompt, lead Record, pending *ownerGrantPrompt) (AgentGrantResult, capabilityGrant, error) {
	const tool = "agent.grant"
	var result AgentGrantResult
	var notice capabilityGrant
	_, err := r.act(target, func(c *conv) error {
		rec := c.record()
		release := r.holdGrantAdmissionMode(rec, caller, approved != nil)
		defer func() { release() }()
		if approved != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			if rec.ClosedAt != "" || rec.Lead || !r.grantAncestor(caller.Parent, rec) {
				return &requestError{status: http.StatusNotFound, msg: tool + ": target must be an open hosted worker strictly descended from this session"}
			}
			now, nowMode := r.ownerGrantLead(caller)
			if nowMode != ownerGrantAsk || now.OpenGen != lead.OpenGen {
				return grantForbidden(tool, "the lead changed while the directory grant waited for approval")
			}
			lead = now
		}
		plan, err := r.planGrant(c, rec, caller, req, mode)
		if err != nil {
			return err
		}
		leadGrant := ""
		if len(plan.outside) > 0 {
			if err := r.ownerGrantFits(lead, plan.outside); err != nil {
				return err
			}
			if approved == nil {
				*pending = ownerGrantPrompt{dirs: plan.outside, paths: plan.grant.Paths}
				return nil
			}
		}
		if approved != nil {
			if !slices.Equal(plan.grant.Paths, approved.paths) {
				return grantForbidden(tool, "write paths changed after the user approved them")
			}
			for _, p := range plan.outside {
				if !slices.Contains(approved.dirs, p) {
					return grantForbidden(tool, "write paths changed after the user approved them")
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(plan.outside) > 0 {
				if leadGrant, err = r.writeOwnerLeadGrant(lead, plan.outside, rec.ReplyID); err != nil {
					return err
				}
			}
		}
		apply := approved != nil && c.grantLaunchIdle() && (plan.grant.Authority != "" || c.dirtyGrantLaunch)
		grant, launch, err := r.writeChildGrant(c, rec, plan, apply)
		if err != nil {
			if leadGrant != "" {
				if rollbackErr := r.rollbackOwnerLeadGrant(lead, leadGrant); rollbackErr != nil {
					return fmt.Errorf("%w (rollback failed: %v). The Owner-approved lead grant %s was removed from memory but may still be on disk. "+
						"If persisted, it will reappear after restart. Revoke it from the lead's dashboard menu or POST %s/%s/grants/revoke with {\"grant_id\":%q}",
						err, rollbackErr, leadGrant, RoutePrefix, lead.ReplyID, leadGrant)
				}
			}
			return err
		}
		if approved != nil {
			result, notice = r.finishApprovedChildGrant(c, rec, grant, plan.noOps, &release, plan.current, launch)
			return nil
		}
		result, notice, err = r.finishChildGrant(c, rec, grant, plan.noOps, &release)
		return err
	})
	return result, notice, err
}

// AgentRevoke removes only grants issued by the caller or its descendants.
// The mutation runs on the resident loop or, for a parked target, under
// admission without unparking it (runGrantRemoval); the removal notice
// steers a running turn or stages passively and never wakes an idle one.
func (r *Runner) AgentRevoke(caller AgentCaller, req AgentRevokeRequest) (AgentRevokeResult, error) {
	const tool = "agent.revoke"
	var result AgentRevokeResult
	if (req.GrantID != "") == req.All {
		return result, badRequest(tool + ": exactly one of grant_id or all is required")
	}
	target, err := r.grantDescendant(tool, caller, req.Address)
	if err != nil {
		return result, err
	}
	// Match open's admission check even when the target stays parked.
	if err := r.migrationAdmissionError(target.ReplyID); err != nil {
		return result, err
	}
	var removed []capabilityGrant
	err = r.runGrantRemoval(target.ReplyID, caller, func(c *conv) error {
		if c.silent != nil {
			return errClosed
		}
		rec := c.record()
		if rec.ClosedAt != "" {
			return endedError(rec)
		}
		if c.closedMirror.Load() {
			return endedError(rec)
		}
		if c.boardRoute.Load() != nil {
			return ErrConversationBusy
		}
		release := r.holdGrantAdmission(rec, caller)
		list, level, current, err := r.computeRevokeGrants(caller, req, rec, c.dir)
		release()
		if err != nil {
			return err
		}
		removed = list
		r.cascadeGrantsLater(rec.ReplyID)
		narrowed := level != current || c.nativeGrantPathsRemoved(removed)
		if narrowed {
			c.grantLevelChanged(level)
		}
		result.Address = AgentAddress(rec.ReplyID)
		result.Native = r.removalNativeState(rec, level, c, narrowed)
		for _, g := range removed {
			result.Revoked = append(result.Revoked, g.ID)
		}
		r.reportGrantRemovals(c, rec, []grantRemovalReport{{by: caller.Parent.ReplyID, grant: combinedRemovalGrant(removed), change: "removed"}}, result.Native)
		return nil
	}, func(rec Record) error {
		dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
		list, level, current, err := r.computeRevokeGrants(caller, req, rec, dir)
		if err != nil {
			return err
		}
		removed = list
		r.notePassiveGrantNarrowed(rec.ReplyID, dir, level, current)
		r.cascadeGrantsLater(rec.ReplyID)
		result.Address = AgentAddress(rec.ReplyID)
		result.Native = r.removalNativeState(rec, level, nil, level.rank() < current.rank())
		for _, g := range removed {
			result.Revoked = append(result.Revoked, g.ID)
		}
		r.reportGrantRemovals(nil, rec, []grantRemovalReport{{by: caller.Parent.ReplyID, grant: combinedRemovalGrant(removed), change: "removed"}}, result.Native)
		return nil
	})
	if errors.Is(err, errGrantTargetGone) {
		return AgentRevokeResult{}, endedError(target)
	}
	if err != nil {
		return AgentRevokeResult{}, err
	}
	return result, nil
}

// armGrantLaunch is loop-owned. Idle application and restart attach here.
func (c *conv) armGrantLaunch() { c.dirtyGrantLaunch = true }

func (r *Runner) grantView(rec Record, g capabilityGrant, level PermissionLevel) AgentGrantView {
	slot := r.permissionSlot(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
	slot.mu.Lock()
	bound := slot.grantLaunchLevel
	slot.mu.Unlock()
	by, policy := AgentAddress(g.By), r.lifecycle(rec.Backend)
	if g.By == ownerGrantBy {
		// A lead's native harness keeps its launch reach (a Codex lead is
		// never widened): only ws exec.* / fs.* serve an Owner grant.
		by, policy.PerTurnWriteGrants = ownerGrantViewBy, false
	}
	return AgentGrantView{ID: g.ID, By: by, At: g.At, Paths: slices.Clone(g.Paths), Commands: slices.Clone(g.Commands), Authority: string(g.Authority), Applied: g.Applied, Note: g.Note, Native: grantNativeState(rec, g, level, bound, policy)}
}

func (r *Runner) grantViews(rec Record, dir string) []AgentGrantView {
	grants := r.grantsOf(rec.ReplyID, dir)
	level, _, _ := r.residentPermissionSelection(rec.ReplyID, dir)
	var views []AgentGrantView
	for _, g := range grants.Active {
		views = append(views, r.grantView(rec, g, level))
	}
	return views
}

func grantSummary(g capabilityGrant) string {
	var parts []string
	for _, p := range g.Paths {
		parts = append(parts, p.Access+" "+p.Path)
	}
	for _, cmd := range g.Commands {
		parts = append(parts, "command "+cmd)
	}
	if g.Authority != "" {
		parts = append(parts, "authority "+string(g.Authority))
	}
	if len(parts) == 0 {
		return "no additional reach"
	}
	return strings.Join(strings.Fields(strings.Join(parts, "; ")), " ")
}

// grantNoticeText builds the one notice wording shared by the waking
// added path (Deliver) and the non-waking removal reports.
func grantNoticeText(g capabilityGrant, change, native string) string {
	text := fmt.Sprintf("Capability grant %s: %s %s. Native: %s. Note: %s", g.ID, change, grantSummary(g), native, strings.Join(strings.Fields(g.Note), " "))
	if strings.HasPrefix(native, "daemon-only") {
		text += ". Native harness tools keep their launch reach; use ws exec.* / fs.* for the granted reach."
	}
	return text
}

func (r *Runner) logGrantNotice(target, by string, g capabilityGrant, change, native string) {
	fmt.Fprintf(r.opts.Log, "agent %s: capability grant %s by %s: %s %s; native %s; note %s\n", target, g.ID, by, change, grantSummary(g), native, strings.Join(strings.Fields(g.Note), " "))
}

// capabilityGrantNotice delivers a grant *added* notice (unchanged waking
// semantics). Removal notices use reportGrantRemovals instead.
func (r *Runner) capabilityGrantNotice(target, by string, g capabilityGrant, change, native string) {
	text := grantNoticeText(g, change, native)
	r.logGrantNotice(target, by, g, change, native)
	if _, err := r.Deliver(target, Delivery{From: AgentAddress(by), Text: text, SystemNotice: true}); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: capability notice delivery: %v\n", target, err)
	}
}

// liveCapabilityGrants is the Layer 1 view: memory only, including granter
// liveness. Pending write reach stays out of WriteRoots until level apply.
func (r *Runner) liveCapabilityGrants(id, dir string) wsfs.CapabilityGrants {
	grants := r.grantsOf(id, dir)
	level, _, _ := r.residentPermissionSelection(id, dir)
	var out wsfs.CapabilityGrants
	for _, g := range grants.Active {
		if !r.grantLive(id, g) {
			continue
		}
		for _, p := range g.Paths {
			out.ReadRoots = append(out.ReadRoots, p.Path)
			if p.Access == GrantAccessWrite && level.rank() >= PermissionWorkdirWrite.rank() {
				out.WriteRoots = append(out.WriteRoots, p.Path)
			}
		}
		out.Programs = append(out.Programs, g.Commands...)
	}
	return out
}

// subtreeSummaryResult is one walk of a direct child's descendants: their
// active grants (at most maxSubtreeGrantRows, grantsMore counting the rest)
// and whether any descendant is active (descendantActive).
type subtreeSummaryResult struct {
	grants           []AgentSubtreeGrant
	grantsMore       int
	activeDescendant bool
}

// subtreeSummary walks child's descendants once, cycle-safe, from memory.
func (r *Runner) subtreeSummary(child string) subtreeSummaryResult {
	var out subtreeSummaryResult
	queue := []string{child}
	seen := map[string]bool{child: true}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, st := range r.Children(ParentRef{Kind: ParentConversation, ReplyID: id}) {
			if seen[st.ID] {
				continue
			}
			seen[st.ID] = true
			queue = append(queue, st.ID)
			rec, ok := r.memoryRecordOf(st.ID)
			if !ok || rec.ClosedAt != "" {
				continue
			}
			if !out.activeDescendant {
				out.activeDescendant = r.descendantActive(st, rec)
			}
			for _, g := range r.grantsOf(st.ID, wsdashboard.SessionDir(r.opts.Dir, st.ID)).Active {
				if len(out.grants) == maxSubtreeGrantRows {
					out.grantsMore++
					continue
				}
				out.grants = append(out.grants, AgentSubtreeGrant{Address: AgentAddress(st.ID), Label: rec.Label, GrantID: g.ID, By: AgentAddress(g.By), Summary: grantSummary(g)})
			}
		}
	}
	return out
}

// descendantActive mirrors the compact agent.list direct-child classifier
// minus its grant terms (SubtreeGrants already carry grant visibility): a
// non-closed descendant that runs, starts, works in the background, owns
// observed live exec jobs, has pending work, is awaited, or carries an
// unsettled error.
func (r *Runner) descendantActive(st State, rec Record) bool {
	switch AgentStatus(st) {
	case AgentClosed:
		return false
	case AgentRunning, AgentStarting, AgentBackground:
		return true
	}
	if st.LiveExec || r.observedExecLive(st.ID) > 0 || st.Held > 0 {
		return true
	}
	awaiting, settledInterrupt := r.childReportActivity(st, rec)
	return awaiting || st.Error != "" && !settledInterrupt
}
