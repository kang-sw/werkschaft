package mcp

import (
	"fmt"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// AuditVersion peeks at an already-held board without renewing its idle lease
// or serializing its contents. An absent board has no activity fingerprint.
func (s *WhiteboardStores) AuditVersion(root, replyID string) string {
	if root == "" || replyID == "" {
		return ""
	}
	version, err := s.withHeldBoard(root, replyID, false, func(board *wswhiteboard.BoardDB) (uint64, error) {
		return board.Revision(), nil
	})
	if err != nil {
		return ""
	}
	return version
}

// AuditSnapshot reads only an already held BoardDB. It never opens a store;
// instance plus revision protects results across board replacement/reopening.
func (s *WhiteboardStores) AuditSnapshot(root, replyID, topic string) ([]byte, string, error) {
	return s.auditSnapshot(root, replyID, topic, true)
}

// AuditSnapshotNoActivity reads an already held BoardDB without renewing its
// idle lease. Alarm evaluation is background observation, not user activity.
func (s *WhiteboardStores) AuditSnapshotNoActivity(root, replyID, topic string) ([]byte, string, error) {
	return s.auditSnapshot(root, replyID, topic, false)
}

func (s *WhiteboardStores) auditSnapshot(root, replyID, topic string, activity bool) ([]byte, string, error) {
	var payload []byte
	version, err := s.withHeldBoard(root, replyID, activity, func(board *wswhiteboard.BoardDB) (revision uint64, err error) {
		payload, revision, err = board.AuditSnapshot(topic)
		return revision, err
	})
	return payload, version, err
}

// AuditDetails serves a board audit's bounded second pass from the same held
// BoardDB. Like the dashboard board peek it neither renews the idle lease nor
// touches any session's whiteboard seen-state; it writes nothing.
func (s *WhiteboardStores) AuditDetails(root, replyID, topic string, reqs []wswhiteboard.AuditDetailRequest) ([]byte, string, error) {
	var payload []byte
	version, err := s.withHeldBoard(root, replyID, false, func(board *wswhiteboard.BoardDB) (revision uint64, err error) {
		payload, revision, err = board.AuditDetails(topic, reqs)
		return revision, err
	})
	return payload, version, err
}

func (s *WhiteboardStores) withHeldBoard(root, replyID string, activity bool, read func(*wswhiteboard.BoardDB) (uint64, error)) (string, error) {
	dir := filepath.Join(root, filepath.FromSlash(whiteboardDirRel), replyID)
	s.mu.Lock()
	slot := s.slots[dir]
	if s.closed || slot == nil {
		s.mu.Unlock()
		return "", fmt.Errorf("board is not loaded")
	}
	slot.users++
	s.mu.Unlock()
	slot.mu.Lock()
	defer slot.mu.Unlock()
	defer s.release(dir, slot, activity)
	if slot.board == nil {
		return "", fmt.Errorf("board is not loaded")
	}
	board := slot.board
	revision, err := read(board)
	return fmt.Sprintf("%d:%d", board.Instance(), revision), err
}
