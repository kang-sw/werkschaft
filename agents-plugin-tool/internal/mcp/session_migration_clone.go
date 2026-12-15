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
	for _, dir := range []string{filepath.Dir(session), session, d.sessions, d.keyDir(dst.WSKey)} {
		if err := cloneStoreDirectory(dir); err != nil {
			return err
		}
	}
	if err := cloneStoreDirectory(filepath.Dir(board)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	agenda := d.partPath(dst.WSKey, partAgenda)
	for _, path := range []string{inbox, board, agenda} {
		if err := requireAbsentClonePath(path); err != nil {
			return err
		}
	}
	keyPath := d.partPath(dst.WSKey, partKey)
	if st, err := os.Lstat(keyPath); err != nil || !st.Mode().IsRegular() {
		return errors.New("invalid clone session key file")
	}
	_, v, err := readRecordFile(keyPath, func() any { return new(sessionKeyRecord) })
	if err != nil {
		return err
	}
	key := v.(*sessionKeyRecord)
	if key.Root != dst.Root || key.Scope != string(roleLead) || key.Parent != "" || key.CompanionRole != "" {
		return errors.New("clone session key ownership changed")
	}
	attachments := wsinbox.AttachmentsDir(inbox)
	created := false
	return stage.Install(dst, func(name, path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch name {
		case "agenda":
			_, v, err := readRecordFile(path, func() any { return new(map[string]json.RawMessage) })
			if err != nil {
				return err
			}
			return s.sessions.mutateRecord(dst.WSKey, partAgenda, func(rec *sessionRecord) error {
				if len(rec.Agenda) != 0 || rec.Root != dst.Root {
					return errors.New("clone agenda ownership changed")
				}
				if err := requireAbsentClonePath(agenda); err != nil {
					return err
				}
				rec.Agenda = *v.(*map[string]json.RawMessage)
				return nil
			})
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
