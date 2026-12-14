package mcp

import (
	"errors"
	"path/filepath"
)

// initialIdentity is pre-lock evidence. The delivery closure keeps identity's
// uncached, sharing-violation-retrying read immediately before enqueue.
func (n *WhiteboardNudges) initialIdentity(t nudgeTarget) (sessionRecord, bool) {
	if n.records == nil {
		return n.identity(t)
	}
	d := n.dirs()
	r, _, err := loadRecordWith(d, t.key, partKey, nil, n.records.cache(d).read)
	return r, err == nil && r.Scope == string(roleLead) && r.Parent == "" && r.Root == t.root && filepath.IsAbs(r.Root)
}

func (n *WhiteboardNudges) pokedRecord(t nudgeTarget) (nudgeKeyIdentity, bool) {
	d := n.dirs()
	if n.records == nil {
		r, _, err := loadRecordWith(d, t.key, partKey, nil, readRecordFile)
		if err != nil {
			return nudgeKeyIdentity{}, false
		}
		return nudgeKeyIdentity{r.Root, r.Scope, r.Parent}, true
	}
	c := n.records.cache(d)
	r, _, err := loadRecordWith(d, t.key, partKey, nil, c.read)
	// Unreadable records also match errSessionNotFound for legacy callers.
	// Only true absence warrants the one disk recheck before forgetting a key.
	if errors.Is(err, errSessionNotFound) && !errors.Is(err, errSessionUnreadable) {
		c.forgetKey(t.key)
		r, _, err = loadRecordWith(d, t.key, partKey, nil, c.read)
	}
	if err != nil {
		return nudgeKeyIdentity{}, false
	}
	return nudgeKeyIdentity{r.Root, r.Scope, r.Parent}, true
}
