package wslock

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// ErrNotQueued means acquisition already won, or this controller does not
// support queued cancellation. Neither case authorizes stopping its payload.
var ErrNotQueued = errors.New("wslock: attempt is not queued")

func queueGatePath(dir, id, state string) string {
	return filepath.Join(dir, ".tmp", id+".queue-"+state)
}

// CancelQueued competes with Acquire's final gate by renaming the same ready
// token. Exactly one rename can consume it. The token is a type-5 interprocess
// protocol file under .tmp, which older v1 readers already skip. Old controllers
// publish no token, so cancellation fails closed without touching their domains.
// After success the caller must stop the controller; Acquire waits for its
// context cancellation so the holder can record user-stop intent before exit.
func CancelQueued(root, lane, id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return ErrNotQueued
	}
	if root == "" {
		root, err = Root()
		if err != nil {
			return err
		}
	}
	dir, err := LaneDir(root, lane)
	if err != nil {
		return err
	}
	err = os.Rename(queueGatePath(dir, id, "ready"), queueGatePath(dir, id, "cancelled"))
	if os.IsNotExist(err) {
		// A previous Dequeue may have won while the holder stop failed. Its
		// consumed token remains until completion, permitting a safe stop retry.
		_, retryErr := os.Stat(queueGatePath(dir, id, "cancelled"))
		if retryErr == nil {
			return nil
		}
		if !os.IsNotExist(retryErr) {
			return retryErr
		}
		return ErrNotQueued
	}
	return err
}

func (a *Lease) prepareQueueGate() error {
	if !a.lock.options.QueuedCancel {
		return nil
	}
	a.lock.io.opens.Add(1)
	f, err := os.OpenFile(queueGatePath(a.lock.dir, a.entry.id, "ready"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	a.lock.io.closes.Add(1)
	return f.Close()
}

func (a *Lease) claimQueueGate() error {
	if !a.lock.options.QueuedCancel {
		return nil
	}
	a.lock.io.renames.Add(1)
	err := os.Rename(queueGatePath(a.lock.dir, a.entry.id, "ready"), queueGatePath(a.lock.dir, a.entry.id, "claimed"))
	if os.IsNotExist(err) {
		// A successful Dequeue consumed the token before critical work began.
		return context.Canceled
	}
	return err
}

// removeQueueGate is used only after completion or an independent domain-empty
// proof. Fixed marker names avoid scanning .tmp or touching payload files.
func (l *Lock) removeQueueGate(id string) error {
	for _, state := range []string{"ready", "claimed", "cancelled"} {
		if err := l.remove(filepath.Join(".tmp", id+".queue-"+state)); err != nil {
			return err
		}
	}
	return nil
}
