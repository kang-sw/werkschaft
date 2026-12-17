package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var _ wsagent.MoveMailSettlement = (*SessionMigrationStores)(nil)

func moveMailError(err error) error {
	if errors.Is(err, wsmailbox.ErrMoveMailCapacity) {
		return wsagent.ErrMoveMailCapacity
	}
	return err
}

func (s *SessionMigrationStores) moveMailbox() (wsmailbox.Store, error) {
	if s.mailbox == nil || s.mailbox.server == nil {
		return wsmailbox.Store{}, fmt.Errorf("move mail: mailbox is not configured")
	}
	return s.mailbox.server.mailboxPaths().Store(), nil
}

func (s *SessionMigrationStores) CheckMoveMail(ctx context.Context, src string, claimed int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := s.moveMailbox()
	if err != nil {
		return err
	}
	return moveMailError(store.CheckMoveMail(src, claimed))
}

func (s *SessionMigrationStores) ReserveMoveMail(ctx context.Context, opID, src, dst string, claimed int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := s.moveMailbox()
	if err != nil {
		return err
	}
	return moveMailError(store.ReserveMoveMail(opID, src, dst, claimed))
}

func (s *SessionMigrationStores) FenceMoveMail(opID, recipient string) error {
	store, err := s.moveMailbox()
	if err != nil {
		return err
	}
	return store.FenceMoveMail(opID, recipient)
}

func (s *SessionMigrationStores) ReleaseMoveMail(opID, recipient string) error {
	store, err := s.moveMailbox()
	if err != nil {
		return err
	}
	if err := store.ReleaseMoveMail(opID, recipient); err != nil {
		return moveMailError(err)
	}
	if s.mailbox.wake != nil {
		s.mailbox.wake.Wake()
	}
	return nil
}
