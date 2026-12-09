package wsauditstore

import (
	"fmt"
	"path/filepath"
)

func (s *Store) deleteArchives(dir string) error {
	s.mu.Lock()
	info := s.sessions[dir]
	s.mu.Unlock()
	if info != nil {
		defer info.changing()()
	}
	defer s.clearSessionReads(dir)
	if err := removeAll(filepath.Join(s.opts.ArchiveRoot, dir)); err != nil {
		// Conservatively count every known archive until deletion can finish.
		// An explicit retry is allowed; ordinary appends never retry it.
		return fmt.Errorf("remove audit archives of session %s: %w", dir, err)
	}
	removed := s.segments.removeSession(dir)
	for path, size := range s.archiveTemps {
		if filepath.Dir(path) == filepath.Join(s.opts.ArchiveRoot, dir) {
			removed += size
			delete(s.archiveTemps, path)
		}
	}
	s.mu.Lock()
	s.total -= removed
	if info := s.sessions[dir]; info != nil && info.bytes == 0 {
		delete(s.sessions, dir)
	}
	s.mu.Unlock()
	return nil
}
