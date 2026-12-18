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

// Only a consumed token requires waiting for the controller to record stop intent.
var errQueueCancelled = errors.New("wslock: dequeue won the queue gate")

func queueGatePath(dir, id, state string) string {
	return filepath.Join(dir, ".tmp", id+".queue-"+state)
}

// withQueueGate serializes queued-gate state checks and transitions under a
// platform-appropriate gate. On Windows, an exclusive delete-on-close handle
// serializes same-process and cross-process contenders; on Unix, atomic rename
// already serializes contenders directly.
func withQueueGate(ctx context.Context, dir, id string, fn func() error) error {
	return withQueueGateOS(ctx, queueGatePath(dir, id, "gate"), fn)
}

// CancelQueued competes with Acquire's final gate and rechecks token state
// before transitioning ready->cancelled. The tokens live only under .tmp,
// which older v1 readers skip. Old controllers publish no token, so
// cancellation fails closed without touching their domains.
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
	if _, err := os.Stat(filepath.Join(dir, ".tmp")); err != nil {
		if os.IsNotExist(err) {
			return ErrNotQueued
		}
		return err
	}
	return withQueueGate(context.Background(), dir, id, func() error {
		cancelled := queueGatePath(dir, id, "cancelled")
		if _, err := os.Stat(cancelled); err == nil {
			// A previous Dequeue already won while the holder stop failed. Its
			// consumed token remains until completion, permitting a safe stop retry.
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		if _, err := os.Stat(queueGatePath(dir, id, "claimed")); err == nil {
			return ErrNotQueued
		} else if !os.IsNotExist(err) {
			return err
		}
		err := renameQueueFile(context.Background(), queueGatePath(dir, id, "ready"), cancelled)
		if os.IsNotExist(err) {
			if _, retryErr := os.Stat(cancelled); retryErr == nil {
				return nil
			} else if !os.IsNotExist(retryErr) {
				return retryErr
			}
			return ErrNotQueued
		}
		return err
	})
}

func (a *Lease) prepareQueueGate(ctx context.Context) error {
	if !a.lock.options.QueuedCancel {
		return nil
	}
	return withQueueGate(ctx, a.lock.dir, a.entry.id, func() error {
		a.lock.io.opens.Add(1)
		f, err := os.OpenFile(queueGatePath(a.lock.dir, a.entry.id, "ready"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		a.lock.io.closes.Add(1)
		return f.Close()
	})
}

func (a *Lease) claimQueueGate(ctx context.Context) error {
	if !a.lock.options.QueuedCancel {
		return ctx.Err()
	}
	return withQueueGate(ctx, a.lock.dir, a.entry.id, func() error {
		a.lock.io.stats.Add(1)
		if _, err := os.Stat(queueGatePath(a.lock.dir, a.entry.id, "cancelled")); err == nil {
			// A successful Dequeue consumed the token before critical work began.
			return errQueueCancelled
		} else if !os.IsNotExist(err) {
			return err
		}
		claimed := queueGatePath(a.lock.dir, a.entry.id, "claimed")
		a.lock.io.stats.Add(1)
		if _, err := os.Stat(claimed); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		a.lock.io.renames.Add(1)
		err := renameQueueFile(ctx, queueGatePath(a.lock.dir, a.entry.id, "ready"), claimed)
		if os.IsNotExist(err) {
			// A successful Dequeue consumed the token before critical work began.
			return errQueueCancelled
		}
		return err
	})
}

// removeQueueGate is used only after completion or an independent domain-empty
// proof. Fixed marker names avoid scanning .tmp or touching payload files.
func (l *Lock) removeQueueGate(id string) error {
	return withQueueGate(context.Background(), l.dir, id, func() error {
		return l.removeQueueMarkers(id)
	})
}

func (l *Lock) removeQueueMarkers(id string) error {
	for _, state := range []string{"ready", "claimed", "cancelled"} {
		if err := l.remove(filepath.Join(".tmp", id+".queue-"+state)); err != nil {
			return err
		}
	}
	return nil
}
