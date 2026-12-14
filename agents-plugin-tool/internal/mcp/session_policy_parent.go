package mcp

import (
	"strings"
)

// An ordinary daemon-spawned worker's key has no Parent, while an inline
// playbook child can carry a parent and a playbook-derived scope. Both inherit
// the spawner's review_phase and sage knobs through this link. The key names
// that lead as its policy parent, and only the override lineage (walkLineage)
// follows the link; scope and adjacency never do. The one authority use is
// worktree.release's ancestor test (sessionStore.isAncestor), which lets the
// spawning lead release by path a pooled worktree its agent leased and
// grants nothing else.
//
// The link is stored in the dedicated sessions.db policy_parent column
// (legacy split files carry it in policy_parent.json and are imported on
// demand by ensureKey), outside recordParts like the sub-lead marker
// (session_sublead.go): writeParts updates only recordParts columns, so
// identity or part rewrites never drop it. Only row deletion or a failed
// claim removes it.
const policyParentName = "policy_parent.json"

// policyParentMarker is the legacy policy-parent marker file's JSON shape.
type policyParentMarker struct {
	Key string `json:"key"`
}

// policyParentEntry is retained until sessionStore.policyParent is retired.
type policyParentEntry struct{ key string }

// writePolicyParent records that key inherits session-scope overrides from
// parentKey. A claim writes it before publishing the key record.
func (s *sessionStore) writePolicyParent(d sessionDirs, key, parentKey string) error {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	err := s.withSessionDB(d, func(db *sessionDB) error {
		return db.writeMarker(key, "policy_parent", []byte(strings.TrimSpace(parentKey)))
	})
	// Clear any per-instance entry rather than retaining store-local marker
	// state that cannot observe writes or reclaims from other stores.
	s.policyParent.Delete(key)
	return err
}

// policyParentOf returns the key whose overrides key inherits, "" when it has
// none. Reads go directly through sessions.db (importing legacy split markers
// on demand while migration is incomplete) so updates and key reclaims across
// stores are never masked by a per-instance cache.
func (s *sessionStore) policyParentOf(d sessionDirs, key string) (string, bool) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return "", false
	}
	var data []byte
	err := s.withSessionDB(d, func(db *sessionDB) error {
		var rerr error
		data, rerr = db.readMarker(key, "policy_parent")
		return rerr
	})
	if err != nil || len(data) == 0 {
		return "", false
	}
	parent := strings.TrimSpace(string(data))
	if parent == "" {
		return "", false
	}
	return parent, true
}
