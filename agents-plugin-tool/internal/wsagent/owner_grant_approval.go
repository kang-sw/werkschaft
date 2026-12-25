package wsagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// owner_grant_approval.go asks the user, on a daemon-owned card of the lead,
// to approve agent.grant write paths beyond a top-level lead's reach, and
// commits the Owner lead grant that the paired child grant rests on.

var errOwnerGrantDenied = errors.New("agent.grant: the user denied the directory write grant")

// ownerGrantTool is the approval card's tool name (ApprovalRequest.Tool).
const ownerGrantTool = "ws/agent.grant"

// ownerGrantMode classifies an agent.grant caller for out-of-reach write
// paths: refused as before, refused with the explicit-selection hint, or
// eligible to ask the Owner on a card.
type ownerGrantMode uint8

const (
	ownerGrantNone ownerGrantMode = iota
	// ownerGrantLegacy is an otherwise eligible lead whose workdir-write is
	// only legacy-derived: refused, told how the user selects it explicitly.
	ownerGrantLegacy
	ownerGrantAsk
)

// ownerGrantLegacyRule is the actionable refusal for ownerGrantLegacy.
// It promises no level selector, since some backends offer none, and names
// the lead menu's visible English labels (js.perm.level.workdir under
// js.lmenu.perm).
const ownerGrantLegacyRule = "write paths must be inside the granter's root or active write grants; an owner-approved directory grant requires an explicitly selected workdir-write lead permission. On supported backends, ask the user to first select \"Workdir write\" under \"Permission\" in this lead session's dashboard menu, then retry"

// ownerGrantLead resolves the caller as a lead that may ask the Owner: a
// hosted, open, top-level interactive lead calling directly (never a token
// holder) whose explicit selection resolves to exactly workdir-write. A
// detached lead's fallback ceiling never qualifies; a legacy-derived
// workdir-write lead is classified ownerGrantLegacy. Memory only.
func (r *Runner) ownerGrantLead(caller AgentCaller) (Record, ownerGrantMode) {
	if caller.holder != nil || caller.Parent.Kind != ParentLead {
		return Record{}, ownerGrantNone
	}
	rec, ok := r.memoryRecordOf(caller.Parent.ReplyID)
	if !ok || !rec.topLevelInteractiveLead() || rec.ClosedAt != "" || rec.handedOff() {
		return Record{}, ownerGrantNone
	}
	selected, explicit, err := r.residentPermissionSelection(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
	if err != nil {
		return Record{}, ownerGrantNone
	}
	level, _, err := r.resolveLeadPermission(rec, selected, explicit, err)
	switch {
	case err != nil || level != PermissionWorkdirWrite:
		return Record{}, ownerGrantNone
	case !explicit:
		return rec, ownerGrantLegacy
	}
	return rec, ownerGrantAsk
}

// ownerGrantFits checks the lead's own grant bound for dirs. The caller holds
// the lead's admission (shared before the card, exclusive at commit).
func (r *Runner) ownerGrantFits(lead Record, dirs []string) error {
	paths := len(dirs)
	for _, g := range r.grantsOf(lead.ReplyID, wsdashboard.SessionDir(r.opts.Dir, lead.ReplyID)).Active {
		paths += len(g.Paths)
	}
	if paths > maxActiveGrantPaths {
		return grantForbidden("agent.grant", "the lead is limited to 32 active owner-approved paths")
	}
	return nil
}

// ownerGrantDescription is the card's English fallback; the dashboard
// localizes it from Input and renders the complete paths.
func ownerGrantDescription(lead, child string, dirs []string) string {
	return fmt.Sprintf("Allow lead %s to write in these directories outside its worktree and delegate that write access to child %s? The grant lasts for this lead session until it is closed or the grant is revoked from the dashboard: %s",
		AgentAddress(lead), AgentAddress(child), strings.Join(dirs, ", "))
}

// approveOwnerGrant shows one daemon-owned card on the lead loop and waits
// with no lock held. Deny, cancellation, a close or a changed generation
// return an error; the caller then mutates nothing. Distinct cards may wait
// on one lead at once: each commit after Allow serializes on the lead's
// exclusive admission and rechecks reach, so none needs to wait for another.
func (c *conv) approveOwnerGrant(ctx context.Context, gen uint64, child string, dirs []string) error {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	id := "grant-" + hex.EncodeToString(random[:])
	input, err := json.Marshal(map[string]any{"child": AgentAddress(child), "directories": dirs})
	if err != nil {
		return err
	}
	answer := make(chan execAnswer, 1)
	var refusal error
	if !c.do(func() {
		rec := c.record()
		switch {
		case c.closedMirror.Load() || rec.ClosedAt != "":
			refusal = endedError(rec)
		case !rec.topLevelInteractiveLead() || rec.OpenGen != gen:
			refusal = grantForbidden("agent.grant", "the lead changed before the directory grant could be shown")
		case ctx.Err() != nil:
			refusal = ctx.Err()
		}
		if refusal != nil {
			return
		}
		if c.grantAnswers == nil {
			c.grantAnswers = map[string]chan execAnswer{}
		}
		c.grantAnswers[id] = answer
		c.setStatus(func() {
			c.approvals = append(c.approvals, ApprovalRequest{
				ID: id, Tool: ownerGrantTool, Input: input,
				Description: ownerGrantDescription(rec.ReplyID, child, dirs), StartedAt: c.r.opts.Now().UnixMilli(),
			})
		})
		c.checkAction(false)
		c.showApprovals(false)
	}) {
		return endedError(c.record())
	}
	if refusal != nil {
		return refusal
	}
	defer pauseGrantApprovalTimer(ctx)()
	settle := func(a execAnswer) error {
		if a.allow {
			return nil
		}
		if message := strings.TrimSpace(a.message); message != "" {
			return &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%v: %s", errOwnerGrantDenied, message)}
		}
		return &requestError{status: http.StatusForbidden, msg: errOwnerGrantDenied.Error()}
	}
	select {
	case a := <-answer:
		return settle(a)
	case <-ctx.Done():
		c.do(func() { c.withdrawOwnerGrantApproval(id) })
		select {
		case a := <-answer:
			return settle(a)
		default:
		}
		return ctx.Err()
	case <-c.done:
		return endedError(c.record())
	}
}

// answerOwnerGrantApproval runs in the loop; the waiting agent.grant call
// owns the answer, which never reaches a process or Record.Answered.
func (c *conv) answerOwnerGrantApproval(id string, allow bool, message string) bool {
	answer, ok := c.grantAnswers[id]
	if !ok {
		return false
	}
	delete(c.grantAnswers, id)
	c.dropApproval(id, false)
	answer <- execAnswer{allow: allow, message: message}
	return true
}

func (c *conv) withdrawOwnerGrantApproval(id string) {
	if _, ok := c.grantAnswers[id]; !ok {
		return
	}
	delete(c.grantAnswers, id)
	c.dropApproval(id, false)
}

// writeOwnerLeadGrant persists one Owner grant for dirs on the lead under its
// exclusive admission, bound to the lead's current generation, and returns
// its id. The lead keeps its explicit level and selection source.
func (r *Runner) writeOwnerLeadGrant(lead Record, dirs []string, child string) (string, error) {
	dir := wsdashboard.SessionDir(r.opts.Dir, lead.ReplyID)
	level, explicit, err := r.residentPermissionSelection(lead.ReplyID, dir)
	if err != nil || !explicit {
		return "", grantForbidden("agent.grant", "the lead must have an explicit permission selection")
	}
	grants := r.grantsOf(lead.ReplyID, dir)
	if grants.BaseLevel == "" {
		grants.BaseLevel = level
	}
	if grants.NextID < 1 {
		grants.NextID = 1
	}
	grant := capabilityGrant{ID: fmt.Sprintf("g%d", grants.NextID), By: ownerGrantBy, At: r.opts.Now().UTC().Format(time.RFC3339Nano), OpenGen: lead.OpenGen, Note: "approved for " + AgentAddress(child)}
	for _, d := range dirs {
		grant.Paths = append(grant.Paths, GrantPath{Path: d, Access: GrantAccessWrite})
	}
	grants.NextID++
	grants.Active = append(grants.Active, grant)
	grants.remember(capabilityGrantEvent{ID: grant.ID, Op: "grant", By: ownerGrantBy, At: grant.At, Summary: grantSummary(grant)})
	if err := r.writePermissionGrants(lead.ReplyID, dir, level, grants); err != nil {
		return "", err
	}
	r.logGrantNotice(lead.ReplyID, ownerGrantBy, grant, "added", grantNativeDaemonOnly(lead.Backend))
	return grant.ID, nil
}

// rollbackOwnerLeadGrant removes exactly the grant id this call wrote, still
// under the lead's exclusive admission, when its child grant failed. If the
// rollback write itself fails, the grant still leaves memory (fail closed)
// and the write error is returned for the caller to report.
func (r *Runner) rollbackOwnerLeadGrant(lead Record, id string) error {
	dir := wsdashboard.SessionDir(r.opts.Dir, lead.ReplyID)
	level, _, _ := r.residentPermissionSelection(lead.ReplyID, dir)
	grants := r.grantsOf(lead.ReplyID, dir)
	i := slices.IndexFunc(grants.Active, func(g capabilityGrant) bool { return g.ID == id })
	if i < 0 {
		return nil
	}
	g := grants.Active[i]
	grants.Active = slices.Delete(grants.Active, i, i+1)
	grants.remember(capabilityGrantEvent{ID: id, Op: "revoke", By: ownerGrantBy, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: GrantReasonRolledBack, Summary: grantSummary(g)})
	if err := r.writePermissionGrants(lead.ReplyID, dir, level, grants); err != nil {
		r.dropGrantInRAM(lead.ReplyID, dir, id)
		fmt.Fprintf(r.opts.Log, "agent %s: roll back owner directory grant %s: %v (removed in memory only)\n", lead.ReplyID, id, err)
		r.logOwnerGrantRemoval(lead.ReplyID, g, GrantReasonRolledBack)
		return fmt.Errorf("roll back owner directory grant %s: %w", id, err)
	}
	r.logOwnerGrantRemoval(lead.ReplyID, g, GrantReasonRolledBack)
	return nil
}
