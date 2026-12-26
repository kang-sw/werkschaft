package wsagent

import (
	"fmt"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
)

// grantPlan is one fully validated agent.grant request, not yet written.
// outside lists the canonical write paths beyond the granter's reach; it is
// filled only when the caller may ask the Owner for them (ownerGrantAsk).
type grantPlan struct {
	current PermissionLevel
	grant   capabilityGrant
	noOps   []string
	outside []string
}

// ownerGrantPrompt is what one card showed: the out-of-reach directories and
// every canonical path of the request, which must resolve identically after
// Allow.
type ownerGrantPrompt struct {
	dirs  []string
	paths []GrantPath
}

// planGrant validates the whole request against resident state under the
// caller-held admission locks, without writing. Unless mode is ownerGrantAsk
// an out-of-reach write path fails as before (a legacy-derived lead with the
// explicit-selection hint); with it, each such path must also pass the Owner
// directory rules, so any failing path refuses the whole request before a
// card is shown.
func (r *Runner) planGrant(c *conv, rec Record, caller AgentCaller, req AgentGrantRequest, mode ownerGrantMode) (grantPlan, error) {
	const tool = "agent.grant"
	var plan grantPlan
	ceiling, err := r.grantCeiling(caller.Parent)
	if err != nil || ceiling.rank() < PermissionWorkdirWrite.rank() {
		return plan, grantForbidden(tool, "caller must currently be workdir-write or full")
	}
	current, explicit, err := r.residentPermissionSelection(rec.ReplyID, c.dir)
	if err != nil || !explicit {
		return plan, grantForbidden(tool, "target must have an explicit permission selection; legacy-derived targets are refused")
	}
	effective := current
	next := PermissionLevel(req.Authority)
	if req.Authority != "" {
		if next != PermissionWorkdirWrite && next != PermissionFull {
			return plan, badRequest(tool + ": authority must be workdir-write or full")
		}
		parentLevel, err := r.grantCeiling(*rec.Parent)
		if err != nil || next.rank() > ceiling.rank() || next.rank() > parentLevel.rank() {
			return plan, grantForbidden(tool, "authority must not exceed the granter or the target's direct parent")
		}
		if next.rank() <= current.rank() {
			return plan, grantForbidden(tool, "authority must be strictly above the target's current level")
		}
		delegated, _ := r.delegatedPermissionState(rec.ReplyID, c.dir)
		if !delegated {
			return plan, grantForbidden(tool, "authority elevation requires agent.spawn delegated provenance")
		}
		effective = next
	}
	grant := capabilityGrant{By: caller.Parent.ReplyID, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Authority: next, Note: req.Note}
	for _, p := range req.ExtraPaths {
		if p.Access != GrantAccessRead && p.Access != GrantAccessWrite {
			return plan, badRequest(tool + ": path access must be read or write")
		}
		path, err := r.canonicalGrantPath(p.Path)
		if err != nil {
			return plan, err
		}
		if p.Access == GrantAccessWrite {
			if effective.rank() < PermissionWorkdirWrite.rank() {
				return plan, grantForbidden(tool, "write paths require target workdir-write or an elevation in this call")
			}
			if !r.grantWriteReach(caller, ceiling, path) {
				switch mode {
				case ownerGrantAsk:
				case ownerGrantLegacy:
					return plan, grantForbidden(tool, ownerGrantLegacyRule)
				default:
					return plan, grantForbidden(tool, "write paths must be inside the granter's root or active write grants")
				}
				if err := r.ownerGrantDirCheck(p.Path, path); err != nil {
					return plan, err
				}
				if !slices.Contains(plan.outside, path) {
					plan.outside = append(plan.outside, path)
				}
			}
		}
		grant.Paths = append(grant.Paths, GrantPath{Path: path, Access: p.Access})
	}
	if len(req.ExtraCommands) > 0 && effective != PermissionReadOnly {
		return plan, grantForbidden(tool, "extra commands require a read-only target")
	}
	for _, name := range req.ExtraCommands {
		if !grantCommandName.MatchString(name) {
			return plan, badRequest(tool + ": commands must be bare names without paths, whitespace or shell metacharacters")
		}
		if grantCommandDenied(name) {
			return plan, grantForbidden(tool, "shells, launchers and interpreters are never grantable commands")
		}
		if execjob.ReadOnlyProgramAlias(name) {
			return plan, grantForbidden(tool, name+" is another spelling of an allowlisted read command; it is already allowed by its bare name")
		}
		if execjob.ReadOnlyProgramAllowed(name) {
			plan.noOps = append(plan.noOps, name+": already on the read-only allowlist")
		} else {
			grant.Commands = append(grant.Commands, name)
		}
	}
	paths, commands := len(grant.Paths), len(grant.Commands)
	for _, g := range r.grantsOf(rec.ReplyID, c.dir).Active {
		paths += len(g.Paths)
		commands += len(g.Commands)
	}
	if paths > maxActiveGrantPaths || commands > maxActiveGrantCommands {
		return plan, grantForbidden(tool, "target is limited to 32 active paths and 32 active commands")
	}
	plan.current, plan.grant = current, grant
	return plan, nil
}

// writeChildGrant persists a validated plan on the target and returns the
// stored grant with its id. The caller holds target admission. With apply
// (an approved call on an idle target) every pending authority, the new one
// included, settles in this same write as applyGrantLaunch would settle it,
// so nothing fallible follows the commit; the new grant failing that
// revalidation refuses the call before anything is written. The returned
// launch is non-nil exactly when apply settled it.
func (r *Runner) writeChildGrant(c *conv, rec Record, plan grantPlan, apply bool) (capabilityGrant, *grantLaunch, error) {
	grant := plan.grant
	grants := r.grantsOf(rec.ReplyID, c.dir)
	if grants.BaseLevel == "" {
		grants.BaseLevel = plan.current
	}
	if grants.NextID < 1 {
		grants.NextID = 1
	}
	grant.ID = fmt.Sprintf("g%d", grants.NextID)
	grants.NextID++
	grants.Active = append(grants.Active, grant)
	grants.remember(capabilityGrantEvent{ID: grant.ID, Op: "grant", By: grant.By, At: grant.At, Summary: grantSummary(grant)})
	level := plan.current
	var launch *grantLaunch
	if apply {
		settled := r.settlePendingAuthority(rec, &grants, plan.current)
		for i, g := range settled.dropped {
			if g.ID == grant.ID {
				return capabilityGrant{}, nil, grantForbidden("agent.grant", "the authority no longer fits ("+settled.reasons[i]+")")
			}
		}
		if settled.changed {
			level = settled.level
		}
		launch = &settled
	}
	if err := r.writePermissionGrants(rec.ReplyID, c.dir, level, grants); err != nil {
		return capabilityGrant{}, nil, err
	}
	return grant, launch, nil
}

// finishChildGrant arms and applies an elevation after admission unlocks
// (release runs exactly once) and builds the answer.
func (r *Runner) finishChildGrant(c *conv, rec Record, grant capabilityGrant, noOps []string, release *func()) (AgentGrantResult, capabilityGrant, error) {
	if grant.Authority != "" {
		c.armGrantLaunch()
	}
	(*release)()
	*release = func() {}
	if err := c.applyGrantLaunch(); err != nil {
		return AgentGrantResult{}, grant, err
	}
	result, grant := r.childGrantResult(c, rec, grant, noOps)
	return result, grant, nil
}

// finishApprovedChildGrant is finishChildGrant for an approved call, whose
// Owner lead grant and child grant are both committed: it cannot fail, so
// the call never reports a refusal while both grants stand. An elevation
// either settled in the commit (launch) or stays armed for the next launch
// boundary, as on a working target.
func (r *Runner) finishApprovedChildGrant(c *conv, rec Record, grant capabilityGrant, noOps []string, release *func(), current PermissionLevel, launch *grantLaunch) (AgentGrantResult, capabilityGrant) {
	if launch == nil && grant.Authority != "" {
		c.armGrantLaunch()
	}
	(*release)()
	*release = func() {}
	if launch != nil {
		c.finishGrantLaunch(rec, current, *launch)
	}
	return r.childGrantResult(c, rec, grant, noOps)
}

func (r *Runner) childGrantResult(c *conv, rec Record, grant capabilityGrant, noOps []string) (AgentGrantResult, capabilityGrant) {
	for _, stored := range r.grantsOf(rec.ReplyID, c.dir).Active {
		if stored.ID == grant.ID {
			grant = stored
		}
	}
	current, _, _ := r.residentPermissionSelection(rec.ReplyID, c.dir)
	result := AgentGrantResult{Address: AgentAddress(rec.ReplyID), Grant: r.grantView(rec, grant, current), NoOps: noOps}
	result.Native = result.Grant.Native
	return result, grant
}
