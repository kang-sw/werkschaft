package wsagent

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// RevokeOwnerGrant is the trusted dashboard revoke (POST
// /agents/<id>/grants/revoke): it removes one Owner-issued directory grant
// from top-level lead id and cascades to every descendant grant that rested
// on it. Like agent.revoke it runs on the resident loop or, passive (a
// settled historical lead; leads never park), under the admission
// runGrantRemoval already holds, so it never wakes the lead. agent.revoke
// keeps refusing lead targets.
func (r *Runner) RevokeOwnerGrant(id, grantID string) (State, error) {
	if grantID == "" {
		return State{}, badRequest("grant_id is required")
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		return State{}, errUnknown
	}
	if !rec.topLevelInteractiveLead() {
		return State{}, &requestError{status: http.StatusForbidden, msg: "owner directory grants apply to top-level lead sessions only"}
	}
	if err := r.migrationAdmissionError(id); err != nil {
		return State{}, err
	}
	// revoke mutates and persists under the lead's admission, which its
	// caller holds: the passive branch of runGrantRemoval takes it before
	// onPassive, the resident callback takes it itself.
	revoke := func(rec Record, dir string) error {
		level, explicit, err := r.residentPermissionSelection(rec.ReplyID, dir)
		if err != nil || !explicit {
			return &requestError{status: http.StatusConflict, msg: "the lead has no explicit permission selection"}
		}
		grants := r.grantsOf(rec.ReplyID, dir)
		i := slices.IndexFunc(grants.Active, func(g capabilityGrant) bool { return g.ID == grantID && g.By == ownerGrantBy })
		if i < 0 {
			return &requestError{status: http.StatusNotFound, msg: "no matching active owner directory grant"}
		}
		g := grants.Active[i]
		grants.Active = slices.Delete(grants.Active, i, i+1)
		grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: ownerGrantBy, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: GrantReasonExplicit, Summary: grantSummary(g)})
		if err := r.writePermissionGrants(rec.ReplyID, dir, level, grants); err != nil {
			return err
		}
		r.logOwnerGrantRemoval(rec.ReplyID, g, GrantReasonExplicit)
		return nil
	}
	err := r.runGrantRemoval(id, AgentCaller{}, func(c *conv) error {
		rec := c.record()
		if c.silent != nil || c.closedMirror.Load() || rec.ClosedAt != "" {
			return endedError(rec)
		}
		release := r.holdGrantAdmission(rec, AgentCaller{})
		err := revoke(rec, c.dir)
		release()
		if err != nil {
			return err
		}
		r.cascadeGrantsLater(rec.ReplyID)
		c.changed(false)
		return nil
	}, func(rec Record) error {
		if err := revoke(rec, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)); err != nil {
			return err
		}
		r.cascadeGrantsLater(rec.ReplyID)
		return nil
	})
	if errors.Is(err, errGrantTargetGone) {
		return State{}, endedError(rec)
	}
	if err != nil {
		return State{}, err
	}
	return r.Get(id)
}
