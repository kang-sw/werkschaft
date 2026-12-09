package wsagent

import "github.com/kang-sw/devenv/internal/wsdashboard"

// projectedAuthority is a passive display lookup. It must not create a
// permission slot or invoke state/permission helpers that refresh disk state.
func (r *Runner) projectedAuthority(rec Record, residentLevel PermissionLevel) string {
	var value any
	var found bool
	if r.meta != nil {
		value, found = r.perms.Load(rec.ReplyID)
	} else {
		value, found = permissionSelections.Load(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
	}
	if found {
		slot := value.(*permissionSelection)
		slot.mu.Lock()
		level := slot.level
		if slot.grants.BaseLevel.rank() > 0 {
			// BaseLevel is the last non-grant selection. Once present,
			// appliedLevel owns both elevation and return to that baseline
			// after revocation; max(slot.level, appliedLevel) could retain
			// a removed elevation.
			level = slot.grants.appliedLevel()
		} else if applied := slot.grants.appliedLevel(); applied.rank() > level.rank() {
			level = applied
		}
		usable := slot.loaded && slot.err == nil && level.rank() > 0
		slot.mu.Unlock()
		if usable {
			return string(level)
		}
	}
	for _, level := range []PermissionLevel{residentLevel, PermissionLevel(rec.MCPEnv[EnvPermissionLevel]), r.permissionPolicy(rec.Backend).legacyLevel(rec.PermissionMode)} {
		if level.rank() > 0 {
			return string(level)
		}
	}
	return ""
}
