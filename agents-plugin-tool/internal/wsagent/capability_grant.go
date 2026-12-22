package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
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
	slot := r.permissionSlot(target.ReplyID, wsdashboard.SessionDir(r.opts.Dir, target.ReplyID))
	slot.admission.Lock()
	releases := []func(){slot.admission.Unlock}
	seen := map[string]bool{target.ReplyID: true}
	for p := target.Parent; p != nil && !seen[p.ReplyID]; {
		seen[p.ReplyID] = true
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
		if !r.granterLive(grant.By) {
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

// AgentGrant persists one narrowed exception on a hosted descendant.
func (r *Runner) AgentGrant(caller AgentCaller, req AgentGrantRequest) (AgentGrantResult, error) {
	const tool = "agent.grant"
	var result AgentGrantResult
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
	var notice capabilityGrant
	_, err = r.act(target.ReplyID, func(c *conv) error {
		rec := c.record()
		release := r.holdGrantAdmission(rec, caller)
		defer func() { release() }()
		ceiling, err := r.grantCeiling(caller.Parent)
		if err != nil || ceiling.rank() < PermissionWorkdirWrite.rank() {
			return grantForbidden(tool, "caller must currently be workdir-write or full")
		}
		current, explicit, err := r.residentPermissionSelection(rec.ReplyID, c.dir)
		if err != nil || !explicit {
			return grantForbidden(tool, "target must have an explicit permission selection; legacy-derived targets are refused")
		}
		effective := current
		next := PermissionLevel(req.Authority)
		if req.Authority != "" {
			if next != PermissionWorkdirWrite && next != PermissionFull {
				return badRequest(tool + ": authority must be workdir-write or full")
			}
			parentLevel, err := r.grantCeiling(*rec.Parent)
			if err != nil || next.rank() > ceiling.rank() || next.rank() > parentLevel.rank() {
				return grantForbidden(tool, "authority must not exceed the granter or the target's direct parent")
			}
			if next.rank() <= current.rank() {
				return grantForbidden(tool, "authority must be strictly above the target's current level")
			}
			delegated, _ := r.delegatedPermissionState(rec.ReplyID, c.dir)
			if !delegated {
				return grantForbidden(tool, "authority elevation requires agent.spawn delegated provenance")
			}
			effective = next
		}
		grant := capabilityGrant{By: caller.Parent.ReplyID, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Authority: next, Note: req.Note}
		for _, p := range req.ExtraPaths {
			if p.Access != GrantAccessRead && p.Access != GrantAccessWrite {
				return badRequest(tool + ": path access must be read or write")
			}
			path, err := r.canonicalGrantPath(p.Path)
			if err != nil {
				return err
			}
			if p.Access == GrantAccessWrite {
				if effective.rank() < PermissionWorkdirWrite.rank() {
					return grantForbidden(tool, "write paths require target workdir-write or an elevation in this call")
				}
				if !r.grantWriteReach(caller, ceiling, path) {
					return grantForbidden(tool, "write paths must be inside the granter's root or active write grants")
				}
			}
			grant.Paths = append(grant.Paths, GrantPath{Path: path, Access: p.Access})
		}
		if len(req.ExtraCommands) > 0 && effective != PermissionReadOnly {
			return grantForbidden(tool, "extra commands require a read-only target")
		}
		for _, name := range req.ExtraCommands {
			if !grantCommandName.MatchString(name) {
				return badRequest(tool + ": commands must be bare names without paths, whitespace or shell metacharacters")
			}
			if grantCommandDenied(name) {
				return grantForbidden(tool, "shells, launchers and interpreters are never grantable commands")
			}
			if execjob.ReadOnlyProgramAlias(name) {
				return grantForbidden(tool, name+" is another spelling of an allowlisted read command; it is already allowed by its bare name")
			}
			if execjob.ReadOnlyProgramAllowed(name) {
				result.NoOps = append(result.NoOps, name+": already on the read-only allowlist")
			} else {
				grant.Commands = append(grant.Commands, name)
			}
		}
		grants := r.grantsOf(rec.ReplyID, c.dir)
		paths, commands := len(grant.Paths), len(grant.Commands)
		for _, g := range grants.Active {
			paths += len(g.Paths)
			commands += len(g.Commands)
		}
		if paths > maxActiveGrantPaths || commands > maxActiveGrantCommands {
			return grantForbidden(tool, "target is limited to 32 active paths and 32 active commands")
		}
		if grants.BaseLevel == "" {
			grants.BaseLevel = current
		}
		if grants.NextID < 1 {
			grants.NextID = 1
		}
		grant.ID = fmt.Sprintf("g%d", grants.NextID)
		grants.NextID++
		grants.Active = append(grants.Active, grant)
		grants.remember(capabilityGrantEvent{ID: grant.ID, Op: "grant", By: grant.By, At: grant.At, Summary: grantSummary(grant)})
		if err := r.writePermissionGrants(rec.ReplyID, c.dir, current, grants); err != nil {
			return err
		}
		if grant.Authority != "" {
			c.armGrantLaunch()
		}
		release()
		release = func() {}
		if err := c.applyGrantLaunch(); err != nil {
			return err
		}
		for _, stored := range r.grantsOf(rec.ReplyID, c.dir).Active {
			if stored.ID == grant.ID {
				grant = stored
			}
		}
		current, _, _ = r.residentPermissionSelection(rec.ReplyID, c.dir)
		result.Address = AgentAddress(rec.ReplyID)
		result.Grant = r.grantView(rec, grant, current)
		result.Native = result.Grant.Native
		notice = grant
		return nil
	})
	if err != nil {
		return AgentGrantResult{}, err
	}
	r.capabilityGrantNotice(target.ReplyID, caller.Parent.ReplyID, notice, "added", result.Native)
	return result, nil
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
	var removed []capabilityGrant
	err = r.runGrantRemoval(target.ReplyID, caller, func(c *conv) error {
		// Keep the explicit revoke contract of r.act: migration admission,
		// closed conversations, board routes and silent routers are rejected
		// before the target mutation runs.
		if err := r.migrationAdmissionError(c.id); err != nil {
			return err
		}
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
		r.noteParkedGrantNarrowed(rec.ReplyID, dir, level, current)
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
	return AgentGrantView{ID: g.ID, By: AgentAddress(g.By), At: g.At, Paths: slices.Clone(g.Paths), Commands: slices.Clone(g.Commands), Authority: string(g.Authority), Applied: g.Applied, Note: g.Note, Native: grantNativeState(rec, g, level, bound, r.lifecycle(rec.Backend))}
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
		if !r.granterLive(g.By) {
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
