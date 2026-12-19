package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Promote completes the durable move before any runner state is adopted.
func (a *sessionArchive) Promote(ctx context.Context, id string) (bool, error) {
	if !a.Enabled() {
		return false, nil
	}
	if !ValidReplyID(id) {
		return false, ErrArchiveMissing
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	release := a.lane([]string{id})
	defer release()
	defer a.invalidate(id)
	if err := a.recoverID(ctx, id); err != nil {
		return false, err
	}
	if marked, err := a.meta.ExpiryMarked(ctx, []string{id}); err != nil {
		return false, err
	} else if len(marked) > 0 {
		return false, ErrArchiveMissing
	}
	r, err := a.row(ctx, id)
	if err != nil {
		return false, err
	}
	if r.Location == wsmeta.ArchiveMissing {
		// The meta route admits missing IDs for creation too.
		a.admissions.Store(id, a.now())
		return false, ErrArchiveMissing
	}
	if r.Location != wsmeta.ArchiveArchived {
		a.admissions.Store(id, a.now())
		return false, nil
	}
	if !validArchiveBucket(r.BucketDate) {
		a.admissions.Store(id, a.now())
		return false, ErrArchiveMissing
	}
	hot, cold := SessionDir(a.dir, id), ArchivedSessionDir(a.dir, r.BucketDate, id)
	if archiveExists(hot) {
		r.Location = wsmeta.ArchiveConflict
		err := a.put(ctx, r)
		if err == nil {
			a.admissions.Store(id, a.now())
		}
		return false, err
	}
	if !archiveExists(cold) {
		a.admissions.Store(id, a.now())
		r.Location = wsmeta.ArchiveMissing
		return false, errors.Join(ErrArchiveMissing, a.put(ctx, r))
	}
	in := wsmeta.ArchiveIntent{ReplyID: id, GroupID: id, Op: "promote", Src: filepath.ToSlash(filepath.Join(sessionsDirName, id)), Dst: filepath.ToSlash(filepath.Join(sessionsArchiveDirName, r.BucketDate, id)), BucketDate: r.BucketDate, CreatedAt: a.now().UnixMilli()}
	if err := a.meta.PromoteBegin(ctx, in); err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(hot), 0755); err != nil {
		return false, err
	}
	a.forget(id)
	if err := renameRetry(ctx, a.rename, cold, hot); err != nil {
		return false, err
	}
	if err := a.commitPromotion(ctx, id); err != nil {
		return false, err
	}
	a.promotions.Add(1)
	a.notifyArchive(id) // the promoted row's hot hint and cooldown due re-derive
	return true, a.adopt(id)
}
func (a *sessionArchive) commitPromotion(ctx context.Context, id string) error {
	var seq int64
	err := a.layout.commitPromotion(ctx, id, func(p *wsmeta.RailLayoutPatch) error {
		var err error
		seq, err = a.meta.PromoteCommit(ctx, id, a.now().UnixMilli(), p)
		return err
	})
	a.coldReads.forget(id)
	a.invalidate(id)
	if err == nil {
		a.admissions.Store(id, a.now())
		a.raiseSeqHigh(seq)
	}
	return err
}
func (a *sessionArchive) adopt(id string) error {
	var err error
	if a.rt != nil {
		err = a.rt.AdoptArchived(id)
	}
	if a.idx != nil {
		a.idx.scheduleRegistrationRead(id)
	}
	return err
}
func (a *sessionArchive) recoverID(ctx context.Context, id string) error {
	in, ok, err := a.meta.IntentFor(ctx, id)
	if err != nil || !ok {
		return err
	}
	return a.recoverIntent(ctx, in)
}

// Intent paths are reconstructed from validated IDs and buckets, rather than
// trusting relative paths read from durable storage.
func (a *sessionArchive) recoverIntent(ctx context.Context, in wsmeta.ArchiveIntent) error {
	if !ValidReplyID(in.ReplyID) || !validArchiveBucket(in.BucketDate) {
		return ErrArchiveMissing
	}
	id := in.ReplyID
	defer a.invalidate(id)
	if marked, err := a.meta.ExpiryMarked(ctx, []string{id}); err != nil {
		return err
	} else if len(marked) > 0 {
		// An expiry-marked session is past the point of no return: never revive
		// it or mark it missing; clear the stale move intent so ExpireCommit can finish.
		return a.meta.ClearIntent(ctx, id, true)
	}
	hot, cold := SessionDir(a.dir, id), ArchivedSessionDir(a.dir, in.BucketDate, id)
	h, c := archiveExists(hot), archiveExists(cold)
	rows, err := a.meta.CatalogGet(ctx, []string{id})
	if err != nil {
		return err
	}
	r := rows[id]
	r.ReplyID = id
	r.BucketDate = in.BucketDate
	if h && c {
		r.Location = wsmeta.ArchiveConflict
		if err := a.put(ctx, r); err != nil {
			return err
		}
		return a.meta.ClearIntent(ctx, id, true)
	}
	if !h && c {
		if err := os.MkdirAll(filepath.Dir(hot), 0755); err != nil {
			return err
		}
		a.forget(id)
		if err := renameRetry(ctx, a.rename, cold, hot); err != nil {
			return err
		}
		h = true
	}
	if !h {
		r.Location = wsmeta.ArchiveMissing
		if err := a.put(ctx, r); err != nil {
			return err
		}
		return a.meta.ClearIntent(ctx, id, true)
	}
	if in.Op == "promote" {
		if err := a.commitPromotion(ctx, id); err != nil {
			return err
		}
	} else {
		r.Location = wsmeta.ArchiveHot
		if err := a.put(ctx, r); err != nil {
			return err
		}
		if err := a.layout.commitPromotion(ctx, id, func(p *wsmeta.RailLayoutPatch) error {
			if p == nil {
				return nil
			}
			return a.meta.UpdateRailLayoutWithShadow(ctx, *p, nil, nil)
		}); err != nil {
			return err
		}
		if err := a.meta.ClearIntent(ctx, id, true); err != nil {
			return err
		}
	}
	return a.adopt(id)
}
func (a *sessionArchive) start(ctx context.Context) error {
	if !a.Enabled() {
		return nil
	}
	intents, err := a.meta.IntentsPending(ctx)
	if err != nil {
		return err
	}
	for _, in := range intents {
		a.mu.Lock()
		release := a.lane([]string{in.ReplyID})
		err = a.recoverIntent(ctx, in)
		release()
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if err := a.reconcile(ctx, a.snapshotListed()); err != nil {
		return err
	}
	// A completed migration can predate this boot and its outstanding intents.
	a.reconciled.Store(true)
	a.initArchiveState(ctx)
	if a.expiryReady == nil {
		a.expiryReady = make(chan struct{})
	}
	if a.daemon != nil && a.daemon.noArchiveWorker {
		a.signalExpiryReady()
		return nil
	}
	a.workerDone = make(chan struct{})
	expiryDone := make(chan struct{})
	go func() {
		defer close(expiryDone)
		a.runExpiryLoop(ctx)
	}()
	go func() {
		defer func() {
			<-expiryDone
			close(a.workerDone)
		}()
		a.runWorker(ctx)
	}()
	return nil
}

// reconcile uses names captured by the initial hot listing; archive history is
// never walked. Missing cold locations are detected only on explicit access.
func (a *sessionArchive) reconcile(ctx context.Context, names []string) error {
	if !a.Enabled() {
		return nil
	}
	markedListed, err := a.meta.ExpiryMarked(ctx, names)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(names))
	for _, id := range names {
		seen[id] = true
	}
	for _, id := range names {
		if _, expiring := markedListed[id]; expiring {
			continue
		}
		if err := a.reconcileOne(ctx, id, true); err != nil {
			return err
		}
	}
	for _, loc := range []wsmeta.ArchiveLocation{wsmeta.ArchiveHot, wsmeta.ArchivePendingHot} {
		after := ""
		for {
			rows, err := a.meta.CatalogByLocation(ctx, loc, after, 200)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.ReplyID
			}
			markedPage, err := a.meta.ExpiryMarked(ctx, ids)
			if err != nil {
				return err
			}
			a.setHotExpiryExcluding(rows, markedPage)
			for _, r := range rows {
				after = r.ReplyID
				if seen[r.ReplyID] {
					continue
				}
				if _, expiring := markedPage[r.ReplyID]; expiring {
					continue
				}
				if err := a.reconcileOne(ctx, r.ReplyID, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
func (a *sessionArchive) reconcileOne(ctx context.Context, id string, listed bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	release := a.lane([]string{id})
	defer release()
	rows, err := a.meta.CatalogGet(ctx, []string{id})
	if err != nil {
		return err
	}
	r, ok := rows[id]
	if !ok {
		return nil
	}
	if listed {
		if r.Location == wsmeta.ArchiveArchived && archiveExists(SessionDir(a.dir, id)) {
			r.Location = wsmeta.ArchiveConflict
			return a.put(ctx, r)
		}
		return nil
	}
	if r.Location != wsmeta.ArchiveHot && r.Location != wsmeta.ArchivePendingHot {
		return nil
	}
	if archiveExists(SessionDir(a.dir, id)) {
		return nil
	}
	retention := RegistryRetention
	if a.daemon != nil {
		retention = a.daemon.sessionRetention()
	}
	// Child and lead-group expiry evidence is released only by the coordinated
	// child proof path after key GC proves absence and durable/support/record
	// vetoes are resolved. Startup must never CatalogDelete it.
	if r.ExpiryClass == "closed_subagent" || r.ExpiryClass == "retired_lead" {
		return nil
	}
	if r.ExpiryClass != "" && r.ExpiryBasisAt > 0 && time.UnixMilli(r.ExpiryBasisAt).Add(retention).Before(a.now()) {
		err := a.meta.CatalogDelete(ctx, []string{id})
		if err == nil {
			a.noteCatalogWrite(id)
		}
		a.invalidate(id)
		return err
	}
	r.Location = wsmeta.ArchiveMissing
	return a.put(ctx, r)
}

// Startup must retain shadows for interrupted archives too: their catalog rows
// are still hot, but an intervening old daemon may have pruned their layout.
func restoreArchiveLayout(ctx context.Context, layout *railLayoutStore, meta *wsmeta.Store) error {
	if meta == nil || layout == nil {
		return nil
	}
	provider := catalogArchivedProvider(meta)
	intents, err := meta.IntentsPending(ctx)
	if err != nil {
		return err
	}
	pending := make(map[string]bool, len(intents))
	for _, in := range intents {
		pending[in.ReplyID] = true
	}
	layout.setArchivedProvider(func(ctx context.Context, ids []string) (map[string]railInput, error) {
		archived, err := provider(ctx, ids)
		if err != nil {
			return nil, err
		}
		marked, err := meta.ExpiryMarked(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if _, expiring := marked[id]; expiring {
				delete(archived, id)
				continue
			}
			if pending[id] {
				archived[id] = railInput{}
			}
		}
		return archived, nil
	})
	defer layout.setArchivedProvider(provider)
	return layout.restoreFromShadow(ctx)
}
