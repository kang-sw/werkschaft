package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func cloneStoreDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("invalid clone store directory %s", dir)
	}
	return nil
}

func requireAbsentClonePath(path string) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = os.ErrExist
		}
		return fmt.Errorf("clone destination %s: %w", path, err)
	}
	return nil
}

// loadCloneDestinationLocked reads the destination identity and agenda
// directly from sessions.db, bypassing the in-memory identity cache. The
// caller holds the destination key lock.
func (s *SessionMigrationStores) loadCloneDestinationLocked(d sessionDirs, key string) (sessionRecord, error) {
	var rec sessionRecord
	err := s.sessions.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		db.removeIdentityLocked(key)
		db.mu.Unlock()
		var readErr error
		rec, readErr = db.readParts(key, partKey|partAgenda, nil)
		return readErr
	})
	if err != nil {
		return sessionRecord{}, wrapSessionDBLoadError(err)
	}
	return rec, nil
}

// PublishCloneStores installs only into a newly reserved identity. The
// runner has already retired the creation journal. On any error it leaves
// final paths intact because a later process may have used them.
func (s *SessionMigrationStores) PublishCloneStores(ctx context.Context, dst wsagent.MigrationSessionRef) error {
	stage := wsagent.CloneStageFromContext(ctx)
	if stage == nil || !sessionKeyFilenamePattern.MatchString(dst.WSKey) || wsmailbox.ReplyID(dst.WSKey) != dst.ReplyID || s.boards == nil {
		return errors.New("invalid clone store destination")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d, err := s.sessions.dirs()
	if err != nil {
		return err
	}
	session := wsdashboard.SessionDir(s.dashboardDir, dst.ReplyID)
	inbox := wsinbox.Dir(session)
	board := s.boards.boardDirForReplyID(dst.ReplyID)
	for _, dir := range []string{filepath.Dir(session), session} {
		if err := cloneStoreDirectory(dir); err != nil {
			return err
		}
	}
	if err := cloneStoreDirectory(filepath.Dir(board)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, path := range []string{inbox, board} {
		if err := requireAbsentClonePath(path); err != nil {
			return err
		}
	}

	// Serialize the fresh SQL identity/agenda check and stage installation
	// with every other mutation of the destination key. stage.Install still
	// runs even when the stage has no blobs.
	unlock := s.sessions.lockSessionKey(d, dst.WSKey)
	defer unlock()

	rec, err := s.loadCloneDestinationLocked(d, dst.WSKey)
	if errors.Is(err, errSessionNotFound) {
		return errors.New("invalid clone session identity")
	}
	if err != nil {
		return err
	}
	if rec.Root != dst.Root || rec.Scope != string(roleLead) || rec.Parent != "" || rec.CompanionRole != "" {
		return errors.New("clone session key ownership changed")
	}
	if len(rec.Agenda) != 0 {
		return errors.New("clone agenda ownership changed")
	}

	// The source's prepare_state is not staged: the clone starts in a new
	// context that holds none of the rules its ledger records as delivered.
	attachments := wsinbox.AttachmentsDir(inbox)
	created := false
	return stage.Install(dst, func(name, path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch name {
		case "agenda":
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var agenda map[string]json.RawMessage
			if err := json.Unmarshal(data, &agenda); err != nil {
				return err
			}
			if len(rec.Agenda) != 0 || rec.Root != dst.Root {
				return errors.New("clone agenda ownership changed")
			}
			return s.writeAgendaLocked(d, dst.WSKey, &rec, agenda)
		case "board":
			if err := os.Mkdir(filepath.Dir(board), 0755); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := cloneStoreDirectory(filepath.Dir(board)); err != nil {
				return err
			}
			if err := os.Mkdir(board, 0755); err != nil {
				return err
			}
			return s.boards.useDirectoryQuiet(board, dst.Root, dst.WSKey, nil, false, func(slot *whiteboardSlot) error {
				if slot.board != nil {
					return os.ErrExist
				}
				b, _, err := wswhiteboard.LoadNewBoardDB(board, path, s.boards.options)
				if err == nil {
					slot.board = b
				}
				return err
			})
		default:
			file, ok := strings.CutPrefix(name, "attachment/")
			if !ok || !filepath.IsLocal(file) || file == "." || filepath.Base(file) != file {
				return errors.New("invalid staged attachment")
			}
			if !created {
				if err := os.Mkdir(inbox, 0755); err != nil {
					return err
				}
				if err := os.Mkdir(attachments, 0755); err != nil {
					return err
				}
				created = true
			}
			return os.Link(path, filepath.Join(attachments, file))
		}
	})
}
