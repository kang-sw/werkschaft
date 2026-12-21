package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Keep the same actor throughout Clone, but do not start a heartbeat,
// registration, live slot, or ordinary shutdown flush until publication.
func (c *conv) awaitClonePublication() {
	for {
		select {
		case fn := <-c.reqs:
			fn()
			c.mu.Lock()
			staged, closed := c.rec.cloneStaged, c.closed
			c.mu.Unlock()
			if !staged {
				c.loop()
				return
			}
			if !closed {
				continue
			}
		case <-c.r.quit:
		}
		c.live.closeSlot()
		close(c.done)
		c.r.wg.Done()
		return
	}
}

// An unpublished actor owns no final paths. In particular neither normal
// close nor Move's destructive rollback is safe after a failed publication.
func (r *Runner) abortClone(s *CloneStage) error {
	c := s.owner
	c.do(func() {
		c.mu.Lock()
		c.closed = true
		c.syncStateLocked()
		c.mu.Unlock()
	})
	<-c.done
	id := s.dst.ReplyID
	l := r.summaryLock(id)
	l.Lock()
	r.summaryMu.Lock()
	if r.summaryOwners[id] == c {
		delete(r.summaryOwners, id)
	}
	r.summaryMu.Unlock()
	l.Unlock()
	r.mu.Lock()
	if r.convs[id] == c {
		delete(r.convs, id)
	}
	r.liveOwners.CompareAndDelete(id, c)
	r.mu.Unlock()
	r.leadLabelMu.Lock()
	delete(r.createdLeadLabels, id)
	r.leadLabelMu.Unlock()
	if s.publishing {
		r.deferMigrationRecovery(id)
		return fmt.Errorf("clone %s retained for recovery after interrupted publication", id)
	}
	r.perms.Delete(id)
	permissionSelections.Delete(c.dir)
	return s.discard()
}

func (r *Runner) checkFreshClone(dst MigrationSessionRef) error {
	dir := wsdashboard.SessionDir(r.opts.Dir, dst.ReplyID)
	if err := cloneDirectory(filepath.Dir(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = os.ErrExist
		}
		return fmt.Errorf("clone destination %s: %w", dst.ReplyID, err)
	}
	if r.meta != nil {
		return r.meta.CheckCloneDestination(context.Background(), dst.ReplyID)
	}
	if r.durableRecords != nil {
		return r.durableRecords.CheckCloneDestination(context.Background(), dst.ReplyID)
	}
	return r.durableRecordsErr
}

func (r *Runner) commitCloneDestination(ctx context.Context, s *CloneStage, snap migrationTurnSnap) error {
	c, dst := s.owner, s.dst
	var err error
	// Preserve the persistence fault seam before crossing the publication
	// boundary, including for a private durable record.
	if !c.do(func() {
		c.wmu.Lock()
		defer c.wmu.Unlock()
		if err = r.checkMigrationDestination(c, dst); err != nil {
			return
		}
		next := c.record()
		next.cloneStaged = false
		if c.onPersistRecord != nil {
			err = c.onPersistRecord(next)
		}
		if err == nil && r.durableProcess(next.Backend) && r.opts.beforeDurableWrite != nil {
			err = r.opts.beforeDurableWrite(next)
		}
	}) {
		return errClosed
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := snap.source.recheckCloneSnapshot(snap); err != nil {
		return err
	}
	if err := r.checkMigrationDestination(c, dst); err != nil {
		return err
	}
	if err := r.checkFreshClone(dst); err != nil {
		return err
	}
	if err := s.markPublishing(); err != nil {
		return err
	}
	if err := os.Mkdir(c.dir, 0755); err != nil {
		return err
	}
	if err := r.opts.SessionMigration.PublishCloneStores(ctx, dst); err != nil {
		return err
	}
	if s.permission != "" {
		if err := r.writePermissionSelectionStrategy(dst.ReplyID, c.dir, s.permission, s.strategy); err != nil {
			return err
		}
	}

	if r.durableProcess(c.record().Backend) {
		release, err := r.admitDurableTransition()
		if err != nil {
			return err
		}
		defer release()
	}
	if err := r.publishClone(ctx, s, snap); err != nil {
		return err
	}
	if !c.isForeign() {
		c.startMailWatch(c.record())
	}
	if err := s.removeVerified(clonePublishing); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: remove published clone stage: %v\n", dst.ReplyID, err)
	}
	return nil
}

func (r *Runner) publishClone(ctx context.Context, s *CloneStage, snap migrationTurnSnap) error {
	c, dst := s.owner, s.dst
	r.leadLabelMu.Lock()
	label, err := r.assignLeadLabelLocked(c.record(), c.dir, s.label)
	if err == nil && label != "" {
		if r.createdLeadLabels == nil {
			r.createdLeadLabels = map[string]string{}
		}
		r.createdLeadLabels[dst.ReplyID] = label
	}
	r.leadLabelMu.Unlock()
	if err != nil {
		return err
	}
	// Installation may have blocked on a store. Recheck the source actor
	// after all copies and the destination owner under its write lock.
	if err := snap.source.recheckCloneSnapshot(snap); err != nil {
		return err
	}
	if !c.do(func() {
		c.wmu.Lock()
		defer func() {
			c.wmu.Unlock()
			if err == nil {
				c.startRegistration(false)
			}
		}()
		if err = r.checkMigrationDestination(c, dst); err != nil {
			return
		}
		if err = ctx.Err(); err != nil {
			return
		}
		if err = cloneDirectory(c.dir); err != nil {
			return
		}
		next := c.record()
		next.cloneStaged = false
		if err = r.createCloneRecord(ctx, c.dir, next); err != nil {
			return
		}
		c.mu.Lock()
		c.rec.cloneStaged = false
		c.recordDirty = false
		c.mu.Unlock()
	}) {
		return errClosed
	}
	return err
}

func (r *Runner) createCloneRecord(ctx context.Context, dir string, rec Record) error {
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = recordSchemaVersion
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if r.durableProcess(rec.Backend) {
		if r.durableRecords == nil {
			return errors.New("durable clone store unavailable")
		}
		if err := r.durableRecords.CreateCloneRecord(ctx, rec.ReplyID, rec.Backend, raw); err != nil {
			return err
		}
		if r.meta == nil {
			r.publishDurableProjection(dir, durableHistoryProjection(rec))
		}
		return nil
	}
	if r.meta != nil {
		r.recordBaseMu.Lock()
		defer r.recordBaseMu.Unlock()
		if err := r.meta.CreateCloneRecord(ctx, rec.ReplyID, "", raw); err != nil {
			return err
		}
		if r.recordBase == nil {
			r.recordBase = map[string][]byte{}
		}
		r.recordBase[rec.ReplyID] = raw
	} else {
		// Link the complete record without replacing a raced file.
		f, err := os.CreateTemp(dir, ".clone-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(raw)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		if err := os.Link(f.Name(), recordPath(dir)); err != nil {
			return err
		}
	}
	if observe := recordWritten.Load(); observe != nil {
		(*observe)(dir, rec)
	}
	return nil
}
