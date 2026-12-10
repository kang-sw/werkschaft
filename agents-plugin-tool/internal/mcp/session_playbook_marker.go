package mcp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The render playbook marker is forensic metadata outside recordParts.
// writeParts never touches it; older binaries never open it, and only
// whole-directory prune (or failed claim cleanup) removes it. This is T0:
// key.json rewrites, including fixed-struct legacy writers, preserve it.
const playbookMarkerName = "playbook.json"

// playbookMarker is the marker file's shape.
type playbookMarker struct {
	Playbook string `json:"playbook"`
}

// playbookMarkerEntry is one key's memoized marker read (sessionStore.playbookMarker):
// ok false caches an unmarked key too, so repeated provenance lookups
// also skip the file for ordinary keys.
type playbookMarkerEntry struct {
	playbook string
	ok       bool
}

// writePlaybookMarker records the playbook that minted key. It runs
// right after the mint, before the key is handed out.
func (s *sessionStore) writePlaybookMarker(key, playbook string) error {
	d, err := s.dirs()
	if err != nil {
		return err
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}
	payload, err := json.Marshal(playbookMarker{Playbook: playbook})
	if err != nil {
		return err
	}
	if err := s.writeFileAtomic(filepath.Join(d.keyDir(key), playbookMarkerName), payload); err != nil {
		return err
	}
	playbook = strings.TrimSpace(playbook)
	s.playbookMarker.Store(key, playbookMarkerEntry{playbook: playbook, ok: playbook != ""})
	return nil
}

// playbookMarkerOf returns the playbook that minted key; ok is
// false for an unmarked key or an unreadable marker.
//
// The marker is written once, before the key is handed out, and leaves only
// with the whole key directory, so the first read is memoized for the
// process: steady-state provenance lookups open no file.
// A cached answer cannot go stale for a live key; a key name re-claimed
// after a prune drops its entry in claimKey. Only an absent or malformed
// marker is cached as unmarked; any other read failure (a transient sharing
// violation) is retried on the next call.
func (s *sessionStore) playbookMarkerOf(key string) (string, bool) {
	if v, ok := s.playbookMarker.Load(key); ok {
		entry := v.(playbookMarkerEntry)
		return entry.playbook, entry.ok
	}
	d, err := s.dirs()
	if err != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return "", false
	}
	entry := playbookMarkerEntry{}
	data, err := wsstate.ReadFileOnce(filepath.Join(d.keyDir(key), playbookMarkerName))
	switch {
	case err == nil:
		var marker playbookMarker
		if json.Unmarshal(data, &marker) == nil && strings.TrimSpace(marker.Playbook) != "" {
			entry = playbookMarkerEntry{playbook: strings.TrimSpace(marker.Playbook), ok: true}
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", false
	}
	s.playbookMarker.Store(key, entry)
	return entry.playbook, entry.ok
}

// callerPlaybookStem prefers a runner record, then ordinary render metadata,
// then the existing sub-lead marker.
func (s *Server) callerPlaybookStem(key string, rec wsagent.Record, recFound bool) string {
	if recFound && rec.Playbook != "" {
		return rec.Playbook
	}
	if stem, ok := s.sessions.playbookMarkerOf(key); ok {
		return stem
	}
	stem, _ := s.sessions.subleadPlaybook(key)
	return stem
}
