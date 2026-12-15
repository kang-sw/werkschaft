package wsagent

import (
	"context"
	"errors"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// ErrMoveMailCapacity is distinct from untransferable turn input.
// A full mailbox blocks only Move and the user can drain it before retrying.
var ErrMoveMailCapacity = errors.New("drain mailbox backlog below 200 messages before moving")

// MoveMailSettlement coordinates the actor with the mailbox. No method
// holds the mailbox lock while calling the runner or the metadata store.
type MoveMailSettlement interface {
	// CheckMoveMail counts transferable claims and all source queues.
	CheckMoveMail(ctx context.Context, src string, claimed int) error
	// ReserveMoveMail admits the combined source and destination backlog
	// before the durable redirect. The reservation protects both sweeps.
	ReserveMoveMail(ctx context.Context, opID, src, dst string, claimed int) error
	// FenceMoveMail rebuilds delivery holds before startup admission, even
	// for a purged source or a quarantined chain's terminal recipient.
	// Each (opID, recipient) pair is independent and idempotent.
	FenceMoveMail(opID, recipient string) error
	// ReleaseMoveMail removes the matching live hold and reservation only
	// after abort or durable settlement, including receipt publication.
	ReleaseMoveMail(opID, recipient string) error
}

func moveMailRefusal(err error) error {
	if errors.Is(err, ErrMoveMailCapacity) {
		return &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockMailCapacity}},
		}
	}
	return err
}
