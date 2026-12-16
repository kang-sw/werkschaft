package mcp

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// A board explorer is the read-only leaf child whiteboard.explore spawns
// from the whiteboard-explore playbook. Its key directory carries a marker
// naming the board-owning top-level lead's key, written by the explore handler's
// playbook Bind right after the child key is minted and before the key is
// handed out. The marker admits exactly the two explorer tools against that
// lead's board (whiteboardToolAccess): whiteboard.query as a non-touching
// snapshot read (no seen marks, no knob writes, no idle-lease renewal) and
// whiteboard.read_referenced. A system-prompt marker alone grants nothing.
//
// Like the sub-lead marker (session_sublead.go), the file sits outside
// recordParts, so key.json rewrites never drop it, and an older daemon never
// opens it.
const boardExplorerMarkerName = "board-explorer.json"

const (
	whiteboardExploreTool        = "whiteboard.explore"
	whiteboardReadReferencedTool = "whiteboard.read_referenced"
	// whiteboardExplorePlaybook is the explorer's playbook stem and tier role.
	whiteboardExplorePlaybook = "whiteboard-explore"
)

// boardExplorerMarker is the marker file's shape.
type boardExplorerMarker struct {
	// BoardKey is the board-owning top-level lead's ws session key.
	BoardKey string `json:"board_key"`
}

// isBoardExplorerTool reports the tools a marked board explorer may call
// against its lead's board. read_referenced is exclusive to that capability.
func isBoardExplorerTool(name string) bool {
	return name == "whiteboard.query" || name == whiteboardReadReferencedTool
}

// Marker files are type-5 identity blobs, written once before handing out a key.
// Negative entries are memoized too; transient I/O failures are retried.
type boardExplorerCacheEntry struct {
	generation uint64        // sidecar publication only
	listing    *lineageStamp // sidecar listing only
	boardKey   string
	ok         bool
}

// Marker identity blobs remain durable; eviction only causes a lazy reread.
// Limit both positive and negative entries, including malformed marker values.
const boardExplorerCacheLimit = 256

type boardExplorerCache struct {
	mu      sync.Mutex
	entries map[string]boardExplorerCacheEntry
}

func (c *boardExplorerCache) Load(key string) (boardExplorerCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	return entry, ok
}
func (c *boardExplorerCache) Store(key string, entry boardExplorerCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(key)+len(entry.boardKey) > 1024 {
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]boardExplorerCacheEntry)
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= boardExplorerCacheLimit {
		for old := range c.entries {
			delete(c.entries, old)
			break
		}
	}
	c.entries[key] = entry
}
func (c *boardExplorerCache) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (s *sessionStore) writeBoardExplorerMarker(key, boardKey string) error {
	d, err := s.dirs()
	if err != nil {
		return err
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}
	payload, err := json.Marshal(boardExplorerMarker{BoardKey: boardKey})
	if err != nil {
		return err
	}
	if err := s.writeFileAtomic(filepath.Join(d.keyDir(key), boardExplorerMarkerName), payload); err != nil {
		return err
	}
	boardKey = strings.TrimSpace(boardKey)
	s.boardExplorer.Store(key, boardExplorerCacheEntry{boardKey: boardKey, ok: boardKey != ""})
	return nil
}

func (s *sessionStore) boardExplorerBoardKey(key string) (string, bool) {
	if v, ok := s.boardExplorer.Load(key); ok {
		entry := v
		return entry.boardKey, entry.ok
	}
	d, err := s.dirs()
	if err != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return "", false
	}
	entry := boardExplorerCacheEntry{}
	data, err := wsstate.ReadFileOnce(filepath.Join(d.keyDir(key), boardExplorerMarkerName))
	switch {
	case err == nil:
		var marker boardExplorerMarker
		if json.Unmarshal(data, &marker) == nil && strings.TrimSpace(marker.BoardKey) != "" {
			entry = boardExplorerCacheEntry{boardKey: strings.TrimSpace(marker.BoardKey), ok: true}
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", false
	}
	s.boardExplorer.Store(key, entry)
	return entry.boardKey, entry.ok
}

func (s *Server) boardExplorerFor(key string, entry sessionEntry) (*subleadBoard, bool) {
	if entry.scope != roleLeaf || entry.parent == "" {
		return nil, false
	}
	boardKey, ok := s.sessions.boardExplorerBoardKey(key)
	if !ok {
		return nil, false
	}
	parent, live, _ := s.sessions.inspect(entry.parent)
	if !live {
		return nil, false
	}
	if boardKey == entry.parent {
		if !parent.isTopLevelLead() {
			return nil, false
		}
	} else if sidecar, ok := s.boardSidecarFor(entry.parent, parent); !ok || sidecar.boardKey != boardKey {
		return nil, false
	}
	return &subleadBoard{callerKey: key, boardKey: boardKey, explorer: true}, true
}

// peekWhiteboard reads one snapshot without touching key activity or board lease.
func (s *sessionStore) peekWhiteboard(key string) (sessionRecord, error) {
	d, err := s.dirs()
	if err != nil {
		return sessionRecord{}, err
	}
	rec, _, err := loadRecordWithBoard(d, key, partKey|partWhiteboard, nil, s.readOnlyReader(d), func(rec *sessionRecord, key string, raw io.Writer, legacy legacyBoardReader) error {
		return s.readWhiteboardMode(rec, key, raw, legacy, false, boardReadFull)
	})
	return rec, err
}
