package wsagent

import "fmt"

// HotfixRelaxed derives posture from the live, RAM-only squad projection.
func (r *Runner) HotfixRelaxed(replyID string) bool {
	if r == nil || r.opts.SquadContext == nil {
		return false
	}
	v, ok := r.opts.SquadContext(replyID)
	return ok && v.LeaderID == replyID && v.HotfixOrig != ""
}

// Hotfix addendum of the <ws:squad> block. The wording is owner-locked: change
// it only with an owner decision. %[1]s is the sanitized <orig> branch name;
// the hotfix branch is always "hotfix/" + <orig>.
const (
	squadHotfixBranchPrefix = "hotfix/"

	squadHotfixActiveLeader = "Hotfix mode is active on `hotfix/%[1]s` (base: `%[1]s`): delegation posture is relaxed so you may inspect files, edit, build, and run commands directly on the root worktree. When finished, integrate `hotfix/%[1]s` into `%[1]s` before switching back and deleting it, then run mandatory exit reconciliation."
	squadHotfixActiveMember = "Hotfix mode is active on the root worktree (`hotfix/%[1]s`, managed by the Squad Leader): hold every merge from this worktree's shared checkout (merges switch that checkout) and continue your own work until hotfix mode ends; use a pooled worktree if a merge cannot wait."
	squadHotfixEndedLeader  = "Hotfix mode ended (`%[1]s` restored): normal delegation posture is back in effect. Complete mandatory exit reconciliation (full range review sweep and regression follow-up) if not yet done."
	squadHotfixEndedMember  = "Hotfix mode ended on root (`%[1]s` restored): normal merge handoffs targeting `%[1]s` may resume."
)

// squadHotfixLine returns the locked addendum body line for role ("leader" or
// "member"): the active variant while orig names a live hotfix, or the ended
// variant when ended is true. orig must already be sanitized for body text.
func squadHotfixLine(role, orig string, ended bool) string {
	var format string
	switch {
	case ended && role == "leader":
		format = squadHotfixEndedLeader
	case ended:
		format = squadHotfixEndedMember
	case role == "leader":
		format = squadHotfixActiveLeader
	default:
		format = squadHotfixActiveMember
	}
	return fmt.Sprintf(format, orig)
}
