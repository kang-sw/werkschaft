package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Board paths are pure joins under the daemon's dashboard directory.
func whiteboardBoardsRoot(dashboardDir string) string {
	if dashboardDir == "" {
		return ""
	}
	return filepath.Join(dashboardDir, "whiteboards")
}

func whiteboardBoardDir(dashboardDir, replyID string) string {
	if dashboardDir == "" || replyID == "" {
		return ""
	}
	return filepath.Join(dashboardDir, "whiteboards", replyID)
}

func (s *WhiteboardStores) boardsRoot() string { return whiteboardBoardsRoot(s.dashboardDir) }
func (s *WhiteboardStores) cacheRoot() string {
	if s.dashboardDir == "" {
		return ""
	}
	return filepath.Dir(s.dashboardDir)
}
func (s *WhiteboardStores) boardDirForReplyID(replyID string) string {
	return whiteboardBoardDir(s.dashboardDir, replyID)
}
func (s *WhiteboardStores) boardDirForKey(key string) string {
	return s.boardDirForReplyID(wsmailbox.ReplyID(key))
}
func legacyWhiteboardBoardDir(root, replyID string) string {
	return filepath.Join(root, filepath.FromSlash(legacyWhiteboardDirRel), replyID)
}

type legacyBoardReader func() (*wswhiteboard.State, error)

func (s *sessionStore) readWhiteboard(key string) (sessionRecord, error) {
	d, err := s.dirs()
	if err != nil {
		return sessionRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, _, err := s.loadRecord(d, key, partWhiteboard, nil)
	if err == nil {
		s.touch(d, key)
	}
	return record, err
}

func (s *sessionStore) openWhiteboard(record *sessionRecord, key string, raw io.Writer, legacy legacyBoardReader) error {
	return s.snapshotWhiteboard(record, key, raw, legacy, true)
}

func (s *sessionStore) snapshotWhiteboard(record *sessionRecord, key string, raw io.Writer, legacy legacyBoardReader, activity bool) error {
	return s.readWhiteboardMode(record, key, raw, legacy, activity, boardReadFull)
}

// openWhiteboardMode returns the board opener for one read mode, for
// loaders that must name their authority (restore index reads).
func (s *sessionStore) openWhiteboardMode(mode boardReadMode) func(*sessionRecord, string, io.Writer, legacyBoardReader) error {
	return func(record *sessionRecord, key string, raw io.Writer, legacy legacyBoardReader) error {
		return s.readWhiteboardMode(record, key, raw, legacy, true, mode)
	}
}

// Each caller declares the least board authority its output needs.
type boardReadMode uint8

const (
	boardReadNone boardReadMode = iota
	boardReadMetadata
	boardReadDisplay
	// boardReadIndex fills only the metadata-only board index; the
	// record's Whiteboard state stays nil so no summary or body text
	// can leak through an opt-in restore render.
	boardReadIndex
	boardReadFull
)

func (s *sessionStore) readWhiteboardMode(record *sessionRecord, key string, raw io.Writer, legacy legacyBoardReader, activity bool, mode boardReadMode) error {
	record.Whiteboard = nil
	record.boardDisplay = nil
	record.boardIndex = nil
	if mode == boardReadNone {
		return nil
	}
	if s.boards == nil {
		record.Whiteboard = nil
		record.boardHeld = nil
		record.boardSnoozes = nil
		record.boardRubberStamps = nil
		record.boardStampedTopics = nil
		record.boardUnavailable = true
		return nil
	}
	var boardJSON []byte
	err := s.boards.useLegacy(record.Root, key, legacy, activity, func(slot *whiteboardSlot) error {
		record.Whiteboard = nil
		record.boardHeld = nil
		record.boardSnoozes = nil
		record.boardRubberStamps = nil
		record.boardStampedTopics = nil
		record.boardMockups = nil
		if slot.board != nil {
			switch mode {
			case boardReadDisplay:
				var err error
				record.boardDisplay, record.boardRevision, record.boardHeld, err = slot.board.DisplayProjectionErr()
				if err != nil {
					return err
				}
			case boardReadMetadata:
				record.Whiteboard, record.boardRevision, record.boardHeld = slot.board.TopicMetadata()
			case boardReadIndex:
				index := slot.board.BoardIndex(nil)
				record.boardIndex = &index
				record.boardRevision, record.boardHeld = slot.board.Revision(), slot.board.HeldIDs()
			case boardReadFull:
				record.Whiteboard, record.boardRevision, record.boardHeld = slot.board.SnapshotWithHolds()
				record.boardSnoozes = slot.board.ActiveSnoozes(time.Now())
				record.boardRubberStamps = slot.board.RubberStampQuotes()
			}
			record.boardInstance = slot.board.Instance()
			// The slot lock keeps this list in step with the state read above.
			record.boardStampedTopics = slot.board.RubberStampTopics()
			record.boardMockups = slot.board.MockupIndex()
			if raw != nil && record.Whiteboard != nil {
				if slot.rawBoard == nil || slot.rawBoardRevision != record.boardRevision || slot.rawBoardMode != mode {
					var err error
					slot.rawBoard, err = json.Marshal(record.Whiteboard)
					if err != nil {
						return err
					}
					slot.rawBoardRevision = record.boardRevision
					slot.rawBoardMode = mode
				}
				boardJSON = slot.rawBoard
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("open whiteboard: %w", err)
	}
	s.retireWhiteboardPages(record.Root)
	if raw != nil && record.Whiteboard != nil {
		fmt.Fprintf(raw, "\x00board\x00%d\x00", len(boardJSON))
		_, err = raw.Write(boardJSON)
		return err
	}
	return nil
}

// whiteboardBatch is one whiteboard.update command batch. env builds the apply
// environment from the loaded session record. stamp, when non-nil, stamps an
// open board's fresh entries (wswhiteboard.BoardDB.Apply's afterApply);
// stampInitial, when non-nil, stamps a new board's first State, whose entries
// are all newer than its before argument.
type whiteboardBatch struct {
	admit        func() error // recheck delegated write authority inside the board slot
	commands     string
	env          func(*sessionRecord) wswhiteboard.Env
	stamp        func(wswhiteboard.ApplyInputContext, []wswhiteboard.Entry) error
	stampInitial func(st *wswhiteboard.State, before int)
}

// applyWhiteboard commits batch to record's board under its slot: an open
// board applies it in place through BoardDB.Apply, and otherwise the batch
// builds the initial State of a new board. A refused batch commits nothing and
// returns errWhiteboardRefused with its outcome and problems.
func (s *sessionStore) applyWhiteboard(record *sessionRecord, key string, legacy legacyBoardReader, batch whiteboardBatch) (wswhiteboard.Outcome, []string, error) {
	var (
		outcome  wswhiteboard.Outcome
		problems []string
	)
	if s.boards == nil {
		return outcome, problems, errWhiteboardOwner
	}
	root := record.Root
	err := s.boards.useLegacy(root, key, legacy, true, func(slot *whiteboardSlot) error {
		s.retireWhiteboardPages(root)
		if batch.admit != nil {
			if err := batch.admit(); err != nil {
				return err
			}
		}
		env := batch.env(record)
		if slot.board != nil {
			var (
				committed bool
				err       error
			)
			outcome, problems, committed, err = slot.board.Apply(batch.commands, env, batch.stamp)
			if err == nil && !committed {
				err = errWhiteboardRefused
			}
			return err
		}
		initial := new(wswhiteboard.State)
		before := initial.EntrySeq
		outcome, problems = wswhiteboard.Apply(initial, batch.commands, env)
		if len(problems) > 0 && (outcome.Accepted == 0 || outcome.Unpartitioned) {
			return errWhiteboardRefused
		}
		if batch.stampInitial != nil {
			batch.stampInitial(initial, before)
			outcome.Warnings = append(outcome.Warnings, wswhiteboard.ReplyAboutWarnings(initial, before)...)
		}
		dir := s.boards.boardDirForKey(key)
		board, err := wswhiteboard.CreateBoardDBFromBatch(dir, initial, &outcome, s.boards.options)
		if err == nil {
			slot.board = board
		}
		return err
	})
	return outcome, problems, err
}

func (s *sessionStore) mutateWhiteboard(record *sessionRecord, key string, legacy legacyBoardReader, fn func(*sessionRecord) error) error {
	if s.boards == nil {
		return errWhiteboardOwner
	}
	root := record.Root
	return s.boards.useLegacy(root, key, legacy, true, func(slot *whiteboardSlot) error {
		s.retireWhiteboardPages(root)
		mutate := func(board *wswhiteboard.State) ([]wswhiteboard.MockupBundle, error) {
			record.Whiteboard = board
			record.pendingMockupBundles = nil
			if err := fn(record); err != nil {
				record.pendingMockupBundles = nil
				return nil, err
			}
			if record.Whiteboard != nil && record.Whiteboard != board {
				*board = *record.Whiteboard
			}
			bundles := record.pendingMockupBundles
			record.pendingMockupBundles = nil
			return bundles, nil
		}
		if slot.board != nil {
			return slot.board.UpdateWithBundles(mutate)
		}
		initial := new(wswhiteboard.State)
		bundles, err := mutate(initial)
		if err != nil {
			return err
		}
		dir := s.boards.boardDirForKey(key)
		board, err := wswhiteboard.CreateBoardDBWithBundles(dir, initial, bundles, s.boards.options)
		if err == nil {
			slot.board = board
		}
		return err
	})
}
