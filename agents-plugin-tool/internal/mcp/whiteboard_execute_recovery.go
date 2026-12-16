package mcp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Repeat spawn's overlay and tier walk without rendering another system
// prompt or loading its substitutions on every dispatch.
func (s *Server) resolveBoardExecutorRoute(resolve func(string) (string, error)) error {
	resources, err := s.resolveRsrcRoot("")
	if err != nil {
		return err
	}
	profile, err := s.callerPlaybookProfile(s.hostedSessionKey())
	if err != nil {
		return err
	}
	inline := inlinePlaybookRender{resolve: resolve, boardPlaybook: whiteboardExecutorPlaybook}
	pb, _, _, err := inline.loadPlaybook(whiteboardExecutorPlaybook, s.playbookHarness(), "", func(target string) (wsrsrc.LoadedPlaybook, error) {
		return wsrsrc.LoadFS(resources, whiteboardExecutorPlaybook, target, profile, nil)
	})
	if err != nil {
		return err
	}
	if pb.Meta.Kind == wsrsrc.KindInternal || inline.role != "worker" || inline.webResearchOnly {
		return errors.New("whiteboard executor requires the worker role")
	}
	return nil
}

var errBoardExecutorBinding = errors.New("whiteboard executor binding unavailable")

// The runner checks the original worker before calling. A missing or closed
// conversation can be replaced, but never gets its credential back.
func (s *Server) recoverBoardExecutorKey(board, child string, rec wsagent.Record) error {
	if child == board || !sessionKeyFilenamePattern.MatchString(board) || !sessionKeyFilenamePattern.MatchString(child) {
		return errBoardExecutorBinding
	}
	if rec.WSKey != "" && (!rec.BoardSidecarFor(board, child) || rec.ReplyID != wsmailbox.ReplyID(child) || !filepath.IsAbs(rec.Root)) {
		return errBoardExecutorBinding
	}
	d, err := s.sessions.dirs()
	if err != nil {
		return errBoardExecutorBinding
	}
	// A shared record cache can still contain the old key after pruning.
	info, err := wsstate.Lstat(d.partPath(child, partKey))
	if errors.Is(err, fs.ErrNotExist) {
		return s.restoreBoardExecutorKey(d, board, child, rec)
	}
	if err != nil || !info.Mode().IsRegular() {
		return errBoardExecutorBinding
	}
	entry, found, _ := s.sessions.inspect(child)
	if !found || entry.scope != roleLead || entry.parent != board || entry.companionRole != "" ||
		(rec.WSKey != "" && entry.root != rec.Root) {
		return errBoardExecutorBinding
	}
	if owner, marked := s.sessions.boardSidecarBoardKey(child); !marked || owner != board {
		return errBoardExecutorBinding
	}
	if policy, ok := s.sessions.policyParentOf(d, child); !ok || policy != board {
		return errBoardExecutorBinding
	}
	return nil
}

// Only a previously issued sidecar can reclaim key.json inside an existing
// directory. Ordinary minting still requires exclusive directory creation.
func (s *Server) restoreBoardExecutorKey(d sessionDirs, board, child string, rec wsagent.Record) error {
	store := s.sessions
	dir := d.keyDir(child)
	if info, err := wsstate.Lstat(d.sessions); err != nil || !info.IsDir() {
		return errBoardExecutorBinding
	}
	if _, err := wsstate.Lstat(d.legacyPath(child)); !errors.Is(err, fs.ErrNotExist) {
		return errBoardExecutorBinding
	}
	before, err := wsstate.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return wsagent.ErrBoardSidecarUnavailable
	}
	if err != nil || !before.IsDir() {
		return errBoardExecutorBinding
	}
	lockPath := filepath.Join(dir, recordLockName)
	lock, err := wsstate.Lstat(lockPath)
	if err != nil || !lock.Mode().IsRegular() {
		return errBoardExecutorBinding
	}
	unlock, err := store.lockRecord(d, child)
	if err != nil {
		return errBoardExecutorBinding
	}
	defer unlock()

	if after, err := wsstate.Lstat(dir); err != nil || !after.IsDir() || !os.SameFile(before, after) {
		return errBoardExecutorBinding
	}
	if after, err := wsstate.Lstat(lockPath); err != nil || !os.SameFile(lock, after) {
		return errBoardExecutorBinding
	}
	path := d.partPath(child, partKey)
	for _, conflict := range []string{path, d.legacyPath(child), filepath.Join(dir, subleadMarkerName), filepath.Join(dir, boardExplorerMarkerName)} {
		if _, err := wsstate.Lstat(conflict); !errors.Is(err, fs.ErrNotExist) {
			return errBoardExecutorBinding
		}
	}
	// Both markers predate publication. Neither may be synthesized from
	// the runner record or a memoized answer for the same key name.
	marker, err := wsstate.Lstat(filepath.Join(dir, boardSidecarMarkerName))
	if errors.Is(err, fs.ErrNotExist) {
		return wsagent.ErrBoardSidecarUnavailable
	}
	if err != nil || !marker.Mode().IsRegular() {
		return errBoardExecutorBinding
	}
	if owner, marked := store.readBoardSidecarMarker(child, false); !marked || owner != board {
		return errBoardExecutorBinding
	}
	if rec.WSKey == "" || rec.ClosedAt != "" || rec.RetiredNonRecoverable {
		return wsagent.ErrBoardSidecarUnavailable
	}
	if !s.validBoardExecutorParent(d, board, child, rec) {
		return errBoardExecutorBinding
	}

	key := sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: rec.Root, Scope: string(roleLead), Parent: board}
	payload, err := json.Marshal(key)
	if err != nil || writeClaimFile(path, payload) != nil {
		return errBoardExecutorBinding
	}
	store.policyParent.Store(child, policyParentEntry{key: board})
	store.clearLastTouched(child)
	if cache := store.recordCache(d); cache != nil {
		cache.put(path, payload)
	}
	store.lineage(d).noteClaimed(child, board, key.Scope, key.Root)
	return nil
}

// Called with the child record locked. Read both persisted identities
// afresh and check the current binding after any wait for the lock.
func (s *Server) validBoardExecutorParent(d sessionDirs, board, child string, rec wsagent.Record) bool {
	s.sessions.policyParent.Delete(child)
	policyPath := filepath.Join(d.keyDir(child), policyParentName)
	if info, err := wsstate.Lstat(policyPath); err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := wsstate.ReadFileOnce(policyPath)
	var policy policyParentMarker
	if err != nil || json.Unmarshal(data, &policy) != nil || policy.Key != board {
		return false
	}

	if info, err := wsstate.Lstat(d.keyDir(board)); err != nil || !info.IsDir() {
		return false
	}
	if info, err := wsstate.Lstat(d.partPath(board, partKey)); err != nil || !info.Mode().IsRegular() {
		return false
	}
	parent, legacy, err := s.sessions.loadRecord(d, board, partKey, nil)
	if err != nil || legacy || parent.Scope != string(roleLead) || parent.Parent != "" || parent.CompanionRole != "" || parent.Root != rec.Root {
		return false
	}
	lead, live := s.boardSidecarLead(board)
	return live && lead.BoardSidecarKey == child && lead.ReplyID == rec.Parent.ReplyID && lead.Root == rec.Root
}
