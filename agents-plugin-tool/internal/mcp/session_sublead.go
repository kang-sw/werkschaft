package mcp

import (
	"encoding/json"
	"strings"
	"sync"
)

// A sub-lead is a lead-scoped key minted by a render of a `role: sublead`
// playbook (childRoleForPlaybookRole). It carries a marker naming the
// minting playbook, which admits it to a status-only path onto its
// top-level lead's whiteboard (subleadBoardFor) and attributes what it
// posts there.
//
// The marker is stored in the dedicated sessions.db sublead column (legacy
// split files carry it in sublead.json and are imported on demand by
// ensureKey). writeParts updates only recordParts columns, so identity or part
// rewrites never drop it; only row deletion or a failed claim removes it.
const subleadMarkerName = "sublead.json"

// subleadPlaybookRole is the playbook frontmatter role whose render mints a
// marked sub-lead key.
const subleadPlaybookRole = "sublead"

// subleadMarker is the sublead marker's JSON payload shape.
type subleadMarker struct {
	Playbook string `json:"playbook"`
}

// subleadMaxDepth bounds the Parent walk from a sub-lead to its top-level
// lead, so a corrupt parent chain cannot loop.
const subleadMaxDepth = 16

// writeSubleadMarker marks key as a sub-lead minted by playbook. It runs
// right after the mint, before the key is handed out.
func (s *sessionStore) writeSubleadMarker(key, playbook string) error {
	return s.writePlaybookColumnMarker("sublead", key, playbook, &s.sublead)
}

// subleadPlaybook returns the playbook that minted key as a sub-lead; ok is
// false for an unmarked key or an unreadable marker.
func (s *sessionStore) subleadPlaybook(key string) (string, bool) {
	return s.readPlaybookColumnMarker("sublead", key)
}

func (s *sessionStore) writePlaybookColumnMarker(column, key, playbook string, cache *sync.Map) error {
	d, err := s.dirs()
	if err != nil {
		return err
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}
	payload, err := json.Marshal(subleadMarker{Playbook: playbook})
	if err != nil {
		return err
	}
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	err = s.withSessionDB(d, func(db *sessionDB) error {
		return db.writeMarker(key, column, payload)
	})
	// Clear any per-instance entry rather than retaining store-local marker
	// state that cannot observe writes or reclaims from other stores.
	if cache != nil {
		cache.Delete(key)
	}
	return err
}

func (s *sessionStore) readPlaybookColumnMarker(column, key string) (string, bool) {
	d, err := s.dirs()
	if err != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return "", false
	}
	var data []byte
	err = s.withSessionDB(d, func(db *sessionDB) error {
		var rerr error
		data, rerr = db.readMarker(key, column)
		return rerr
	})
	if err != nil || len(data) == 0 {
		return "", false
	}
	var marker subleadMarker
	if json.Unmarshal(data, &marker) != nil {
		return "", false
	}
	playbook := strings.TrimSpace(marker.Playbook)
	if playbook == "" {
		return "", false
	}
	return playbook, true
}

// subleadBoard is a marked sub-lead admitted to its top-level lead's board.
type subleadBoard struct {
	// explorer selects non-touching reads and never grants sub-lead writes.
	explorer bool
	// callerKey retains source-read authority when dispatch targets the owner's board.
	callerKey string
	// author is the marker's playbook name, the attribution of every log
	// line and panel recap the sub-lead posts.
	author string
	// boardKey is the top-level lead's key the Parent walk resolved; the
	// write, the board refresh, and the dashboard nudge all target it.
	boardKey string
}

// subleadBoardFor resolves a marked sub-lead key to its top-level lead's
// board by walking Parent. ok is false for an unmarked key (a worker, an
// agent-card child), a non-lead key, and a chain that does not end at a live
// top-level lead.
func (s *Server) subleadBoardFor(key string, entry sessionEntry) (subleadBoard, bool) {
	key = strings.TrimSpace(key)
	if entry.scope != roleLead || entry.parent == "" {
		return subleadBoard{}, false
	}
	author, marked := s.sessions.subleadPlaybook(key)
	if !marked {
		return subleadBoard{}, false
	}
	current := entry
	for depth := 0; depth < subleadMaxDepth; depth++ {
		parentKey := current.parent
		parent, found := s.lookupSession(parentKey)
		if !found {
			return subleadBoard{}, false
		}
		if parent.isTopLevelLead() {
			return subleadBoard{author: author, boardKey: parentKey, callerKey: key}, true
		}
		current = parent
	}
	return subleadBoard{}, false
}
