package mcp

import (
	"encoding/json"
	"io"
	"strings"
)

// A board explorer is the read-only leaf child whiteboard.explore spawns
// from the whiteboard-explore playbook. Its session row carries a marker
// naming the board-owning top-level lead's key in sessions.db's board_explorer
// column (legacy split files carry it in board-explorer.json and are imported
// on demand by ensureKey), written by the explore handler's playbook Bind
// right after the child key is minted and before the key is handed out. The
// marker admits exactly the two explorer tools against that lead's board
// (whiteboardToolAccess): whiteboard.query as a non-touching snapshot read
// (no seen marks, no knob writes, no idle-lease renewal) and
// whiteboard.read_referenced. A system-prompt marker alone grants nothing.
//
// Like the sub-lead marker (session_sublead.go), the marker sits outside
// recordParts, so identity or part rewrites never drop it.
const boardExplorerMarkerName = "board-explorer.json"

const (
	whiteboardExploreTool        = "whiteboard.explore"
	whiteboardReadReferencedTool = "whiteboard.read_referenced"
	// whiteboardExplorePlaybook is the explorer's playbook stem and tier role.
	whiteboardExplorePlaybook = "whiteboard-explore"
)

// boardExplorerMarker is the board_explorer marker's JSON payload shape.
type boardExplorerMarker struct {
	// BoardKey is the board-owning top-level lead's ws session key.
	BoardKey string `json:"board_key"`
}

// isBoardExplorerTool reports the tools a marked board explorer may call
// against its lead's board. read_referenced is exclusive to that capability.
func isBoardExplorerTool(name string) bool {
	return name == "whiteboard.query" || name == whiteboardReadReferencedTool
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
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	return s.withSessionDB(d, func(db *sessionDB) error {
		return db.writeMarker(key, "board_explorer", payload)
	})
}

func (s *sessionStore) boardExplorerBoardKey(key string) (string, bool) {
	d, err := s.dirs()
	if err != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return "", false
	}
	var data []byte
	err = s.withSessionDB(d, func(db *sessionDB) error {
		var rerr error
		data, rerr = db.readMarker(key, "board_explorer")
		return rerr
	})
	if err != nil || len(data) == 0 {
		return "", false
	}
	var marker boardExplorerMarker
	if json.Unmarshal(data, &marker) != nil {
		return "", false
	}
	boardKey := strings.TrimSpace(marker.BoardKey)
	if boardKey == "" {
		return "", false
	}
	return boardKey, true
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
