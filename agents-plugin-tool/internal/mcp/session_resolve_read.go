package mcp

import "errors"

// inspectAndTouch serializes the identity read and its activity touch with
// mutations and compaction publishes via the per-key lock. A writer cannot
// change identity between validation and the read that owns the touch, even
// when the touch guard is already warm.
func (s *sessionStore) inspectAndTouch(key string) (sessionEntry, bool, bool) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return sessionEntry{}, false, false
	}
	d, err := s.dirs()
	if err != nil {
		return sessionEntry{}, false, true
	}
	unlock := s.lockSessionKey(d, key)
	defer unlock()
	record, err := s.loadRecordWithBoard(d, key, partKey, nil, nil)
	if err != nil {
		return sessionEntry{}, false, errors.Is(err, errSessionUnreadable)
	}
	s.touch(d, key)
	s.cacheCompactionSummary(d, key, record, partKey, 0)
	if record.CompanionRole != "" {
		s.rememberCompanionRole(key, record.CompanionRole)
	}
	return sessionEntry{root: record.Root, scope: toolRole(record.Scope), parent: record.Parent, companionRole: record.CompanionRole, cwd: record.HarnessCwd}, true, false
}
