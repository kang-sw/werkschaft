package wsagent

import "github.com/kang-sw/devenv/internal/wsdashboard"

// projectedAuthority is a passive display lookup. It must not create a
// permission slot or invoke state/permission helpers that refresh disk state,
// and it must not wait on slot.mu: permission writers hold it across sidecar
// or SQLite persistence, which would stall the page/HUD render path.
func (r *Runner) projectedAuthority(rec Record, residentLevel PermissionLevel) string {
	var value any
	var found bool
	if r.meta != nil {
		value, found = r.perms.Load(rec.ReplyID)
	} else {
		value, found = permissionSelections.Load(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
	}
	if found {
		if level := residentSlotAuthority(value.(*permissionSelection)); level != "" {
			return level
		}
	}
	for _, level := range []PermissionLevel{residentLevel, PermissionLevel(rec.MCPEnv[EnvPermissionLevel]), r.permissionPolicy(rec.Backend).legacyLevelForRole(rec.PermissionMode, rec.CompanionRole)} {
		if level.rank() > 0 {
			return string(level)
		}
	}
	return ""
}

// residentSlotAuthority returns the slot's effective display level, or ""
// when the slot is unusable. When a writer holds slot.mu it serves the last
// level observed uncontended instead of waiting for persistence.
func residentSlotAuthority(slot *permissionSelection) string {
	if !slot.mu.TryLock() {
		cached, _ := slot.displayAuthority.Load().(string)
		return cached
	}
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
	out := ""
	if slot.loaded && slot.err == nil && level.rank() > 0 {
		out = string(level)
	}
	slot.displayAuthority.Store(out)
	slot.mu.Unlock()
	return out
}
