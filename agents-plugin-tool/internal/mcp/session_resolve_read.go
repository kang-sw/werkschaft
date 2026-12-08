package mcp

import "errors"

// inspectAndTouch serializes the identity read and its activity touch with
// mutations. A writer cannot change key.json between identity validation and
// the read that owns the touch, even when the touch guard is already warm.
func (s *sessionStore) inspectAndTouch(key string) (sessionEntry, bool, bool) {
	d, err := s.dirs()
	if err != nil {
		return sessionEntry{}, false, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, _, err := loadRecordWithBoard(d, key, partKey, nil, s.readOnlyReader(d), s.openWhiteboard)
	if err != nil {
		return sessionEntry{}, false, errors.Is(err, errSessionUnreadable)
	}
	s.touch(d, key)
	s.cacheCompactionSummary(d, key, record, partKey, 0)
	if record.CompanionRole != "" {
		s.rememberCompanionRole(key, record.CompanionRole)
	}
	return sessionEntry{root: record.Root, scope: toolRole(record.Scope), parent: record.Parent, companionRole: record.CompanionRole}, true, false
}
