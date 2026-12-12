package wsagent

// ArchiveSupportIDs returns the current support owners without loading history.
func (s *Support) ArchiveSupportIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.state.Stores))
	for _, id := range s.state.Stores {
		out = append(out, id)
	}
	return out
}
