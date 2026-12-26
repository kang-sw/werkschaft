package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// owner_grant.go is the Owner-issued lead grant model: a write-only grant the
// user approved on a top-level interactive lead, so the lead may write and
// delegate inside a directory outside its worktree. It lives in the lead's
// own capability_grants member and is bound to one open generation.

// ownerGrantBy is the reserved granter of an Owner-issued lead grant. It can
// never be a reply id (wsmailbox reply ids are lowercase letters only), so no
// hosted record, ancestor walk or path-fit loop can match it, and a grant can
// never validate itself through its holder's own list.
const ownerGrantBy = "@owner"

// ownerGrantViewBy is AgentGrantView.By for an Owner-issued grant.
const ownerGrantViewBy = "owner"

// ownerGrantShape reports a well-formed Owner grant: write paths only, each
// absolute, with no commands, authority or applied elevation.
func ownerGrantShape(g capabilityGrant) bool {
	if g.By != ownerGrantBy || len(g.Paths) == 0 || len(g.Commands) > 0 || g.Authority != "" || g.Applied {
		return false
	}
	for _, p := range g.Paths {
		if p.Access != GrantAccessWrite || !filepath.IsAbs(p.Path) {
			return false
		}
	}
	return true
}

// ownerGrantReason applies the Owner origin rules to a grant held by rec.
// decided is false for an ordinary grant on a worker, which keeps the
// existing granter checks. A lead holds Owner grants only; an Owner grant
// lives only on an open top-level interactive lead in the generation it was
// approved in, so a close (OpenGen++) ends it even before any purge runs.
// Memory only.
func ownerGrantReason(rec Record, g capabilityGrant) (reason string, decided bool) {
	owner := g.By == ownerGrantBy
	switch {
	case !owner && !rec.Lead:
		return "", false
	case !owner || !rec.topLevelInteractiveLead() || !ownerGrantShape(g):
		return GrantReasonInvalid, true
	case rec.ClosedAt != "" || g.OpenGen != rec.OpenGen:
		return GrantReasonGranterClosed, true
	}
	return "", true
}

// grantLive reports whether g, held by holder, confers reach now: an Owner
// grant by its holder's open generation, any other grant by its granter's
// liveness (unchanged). Memory only; it never reads a store or the disk.
func (r *Runner) grantLive(holder string, g capabilityGrant) bool {
	if g.By != ownerGrantBy {
		return r.granterLive(g.By)
	}
	rec, ok := r.memoryRecordOf(holder)
	if !ok {
		return false
	}
	reason, _ := ownerGrantReason(rec, g)
	return reason == ""
}

// ownerGrantDirCheck adds the Owner directory rules on top of
// canonicalGrantPath for one requested path (raw as given, canonical as
// resolved): both spellings valid UTF-8 (the JSON card and store cannot
// represent anything else exactly), no .git element in either (matched
// case-insensitively like wsfs checkGitMetadata), both clear of the model
// write protection (provider credential names, their resolved targets and the
// daemon state directory), and the canonical path an existing directory.
// Filesystem reads: before the card, after Allow and at recovery only, never
// on a live access path.
func (r *Runner) ownerGrantDirCheck(raw, canonical string) error {
	const tool = "agent.grant"
	if !utf8.ValidString(raw) || !utf8.ValidString(canonical) {
		return badRequest(tool + ": owner-approved directory paths must be valid UTF-8")
	}
	for _, p := range []string{raw, canonical} {
		for _, part := range strings.Split(filepath.ToSlash(p), "/") {
			if strings.EqualFold(part, ".git") {
				return grantForbidden(tool, "Git metadata (.git) is never an owner-approved directory")
			}
		}
	}
	protect := wsdashboard.NewModelFileWriteProtectionFor(wsdashboard.ModelFileWriteOptions{
		State:    wsstate.Options{CacheHome: r.opts.Config.CacheHome},
		Home:     envValue(r.opts.Config.Env, "HOME"),
		StateDir: r.opts.Dir,
	})
	for _, p := range []string{raw, canonical} {
		if err := protect.CheckPath(p); err != nil {
			return grantForbidden(tool, err.Error())
		}
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return badRequest(tool + ": owner-approved paths must be existing directories")
	}
	return nil
}

// ownerGrantPathsIntact re-canonicalizes an Owner grant's paths at recovery:
// a directory that vanished, became a link elsewhere, is no longer a
// directory or now falls under the hard denylist or the Owner directory rules
// ends the grant. Recovery only (filesystem reads).
func (r *Runner) ownerGrantPathsIntact(g capabilityGrant) bool {
	for _, p := range g.Paths {
		real, err := r.canonicalGrantPath(p.Path)
		if err != nil || real != p.Path || r.ownerGrantDirCheck(p.Path, real) != nil {
			return false
		}
	}
	return true
}

// dropGrantInRAM removes grant id from the resident slot without a store
// write, so a rollback whose own write failed still fails closed in memory.
// The raw body's capability_grants member follows, so a later strategy-only
// write cannot resurrect it either. The caller holds the holder's admission.
func (r *Runner) dropGrantInRAM(holder, dir, id string) {
	slot := r.permissionSlot(holder, dir)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	i := slices.IndexFunc(slot.grants.Active, func(g capabilityGrant) bool { return g.ID == id })
	if i < 0 {
		return
	}
	slot.grants.Active = slices.Delete(slices.Clone(slot.grants.Active), i, i+1)
	var members map[string]json.RawMessage
	if json.Unmarshal(slot.rawBody, &members) != nil || members == nil {
		return
	}
	if _, ok := members["capability_grants"]; !ok {
		return
	}
	members["capability_grants"], _ = json.Marshal(slot.grants)
	if raw, err := json.Marshal(members); err == nil {
		slot.rawBody = raw
	}
}

// logOwnerGrantRemoval is the visible removal diagnostic for an Owner grant
// (or a malformed lead-held grant), so it never vanishes silently.
func (r *Runner) logOwnerGrantRemoval(lead string, g capabilityGrant, reason string) {
	fmt.Fprintf(r.opts.Log, "agent %s: owner directory grant %s removed (%s): %s\n", lead, g.ID, reason, grantSummary(g))
}

// purgeOwnerGrants drops every grant a closing lead holds under its
// exclusive admission. The OpenGen binding already ends them; the purge keeps
// the persisted body from carrying them into a reopen. The caller cascades.
func (r *Runner) purgeOwnerGrants(rec Record, dir string) {
	if !rec.Lead {
		return
	}
	slot := r.permissionSlot(rec.ReplyID, dir)
	slot.admission.Lock()
	defer slot.admission.Unlock()
	grants := r.grantsOf(rec.ReplyID, dir)
	if len(grants.Active) == 0 {
		return
	}
	level, explicit, err := r.residentPermissionSelection(rec.ReplyID, dir)
	if err != nil || !explicit {
		fmt.Fprintf(r.opts.Log, "agent %s: purge owner directory grants: no explicit permission selection\n", rec.ReplyID)
		return
	}
	at := r.opts.Now().UTC().Format(time.RFC3339Nano)
	for _, g := range grants.Active {
		grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: g.By, At: at, Reason: GrantReasonGranterClosed, Summary: grantSummary(g)})
		r.logOwnerGrantRemoval(rec.ReplyID, g, GrantReasonGranterClosed)
	}
	grants.Active = nil
	if err := r.writePermissionGrants(rec.ReplyID, dir, level, grants); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: purge owner directory grants: %v\n", rec.ReplyID, err)
	}
}
