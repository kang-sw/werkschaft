package wsdashboard

import "github.com/kang-sw/devenv/internal/wswhiteboard"

// ReadTopicTail forwards board reads; agent conversations have no board.
func (s agentSessions) ReadTopicTail(reg Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool) {
	if src, ok := s.inner.(TopicTailSource); ok && !reg.Agent {
		return src.ReadTopicTail(reg, lang, names, limit)
	}
	return nil, false
}

// ReadTopicEntry forwards board reads; agent conversations have no board.
func (s agentSessions) ReadTopicEntry(reg Registration, lang, name, entry string) (TopicEntry, bool) {
	if src, ok := s.inner.(TopicEntrySource); ok && !reg.Agent {
		return src.ReadTopicEntry(reg, lang, name, entry)
	}
	return TopicEntry{}, false
}
