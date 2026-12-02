package mcp

import (
	"fmt"
	"path/filepath"
)

// AuditSnapshot reads only an already held BoardDB. It never opens a store;
// instance plus revision protects results across board replacement/reopening.
func (s *WhiteboardStores) AuditSnapshot(root, replyID, topic string) ([]byte, string, error) {
	var payload []byte
	var version string
	var err error
	dir := filepath.Join(root, filepath.FromSlash(whiteboardDirRel), replyID)
	s.mu.Lock()
	slot := s.slots[dir]
	if s.closed || slot == nil {
		s.mu.Unlock()
		return nil, "", fmt.Errorf("board is not loaded")
	}
	slot.users++
	s.mu.Unlock()
	slot.mu.Lock()
	defer slot.mu.Unlock()
	defer s.release(dir, slot, true)
	if slot.board == nil {
		return nil, "", fmt.Errorf("board is not loaded")
	}
	board := slot.board
	var revision uint64
	payload, revision, err = board.AuditSnapshot(topic)
	version = fmt.Sprintf("%d:%d", board.Instance(), revision)
	return payload, version, err
}
