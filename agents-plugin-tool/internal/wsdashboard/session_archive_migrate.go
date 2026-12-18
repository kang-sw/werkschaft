package wsdashboard

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"os"
	"reflect"
	"runtime"
	"sort"
	"time"
)

const archiveHotTarget = 500

func (a *sessionArchive) collectArchiveFacts(ctx context.Context, ids []string, fallback bool) (map[string]archiveFacts, error) {
	ids = a.filterValidReplyIDs(ids)
	if len(ids) == 0 {
		return map[string]archiveFacts{}, nil
	}
	a.factsCollected.Add(int64(len(ids)))
	rows, err := a.meta.CatalogGet(ctx, ids)
	if err != nil {
		return nil, err
	}
	runtime := map[string]ArchiveRuntimeFacts{}
	if a.rt != nil {
		runtime = a.rt.ArchiveFacts(ids)
	}
	support := map[string]bool{}
	supportKnown := true
	if a.daemon != nil && a.daemon.support != nil {
		if owner, ok := a.daemon.support.(interface{ ArchiveSupportIDs() []string }); ok {
			for _, id := range owner.ArchiveSupportIDs() {
				support[id] = true
			}
		} else {
			supportKnown = false
		}
	}
	out := make(map[string]archiveFacts, len(ids))
	for _, id := range ids {
		s, ok := a.idx.PeekSession(id)
		f := archiveFacts{Runtime: runtime[id], Catalog: rows[id], Support: support[id], Uncertain: !supportKnown}
		if !ok {
			s = Session{Registration: Registration{ReplyID: id}}
			if fallback {
				a.registrationReads.Add(1)
				reg, e := ReadRegistrationFresh(a.dir, id)
				if e == nil {
					s.Registration = reg
				} else if !errors.Is(e, os.ErrNotExist) {
					f.Uncertain = true
				}
				if st, e := os.Stat(SessionDir(a.dir, id)); e == nil {
					f.DirMtime = st.ModTime()
				}
			} else {
				f.Uncertain = true
			}
		}
		s.Lifecycle = DeriveSessionLifecycle(s.Registration, s.Hidden, a.now())
		if a.daemon != nil {
			if a.daemon.snapshots != nil {
				if snap := a.daemon.snapshots.lastKnown(a.dir, id); snap != nil {
					if at := lastToolAt(snap.Lead); at > 0 {
						f.ToolAt = time.UnixMilli(at)
					}
				}
			}
			if c := a.daemon.railMsgs; c != nil {
				c.mu.Lock()
				entry := c.sessions[id]
				c.mu.Unlock()
				if entry.msg.LastAt > 0 {
					f.MessageAt = time.UnixMilli(entry.msg.LastAt)
				}
			}
		}
		if at, ok := a.admissions.Load(id); ok {
			f.AdmittedAt = at.(time.Time)
		}
		f.Session = s
		if at, _ := archiveClock(f, a.now()); at.IsZero() {
			if st, err := os.Stat(SessionDir(a.dir, id)); err == nil {
				f.DirMtime = st.ModTime()
			}
		}
		out[id] = f
	}
	return out, nil
}
func (a *sessionArchive) yieldBatch(ctx context.Context) error {
	if a.yield != nil {
		return a.yield(ctx)
	}
	runtime.Gosched()
	return ctx.Err()
}
func (a *sessionArchive) migrateStep(ctx context.Context) (bool, error) {
	if a != nil {
		a.pruneAdmissions()
	}
	if !a.Enabled() {
		return true, nil
	}
	m, err := a.meta.ArchiveMigrationState(ctx)
	if err != nil || m.Complete {
		if err == nil && m.Complete {
			a.classified.Store(true)
			a.consumeListed()
		}
		return m.Complete, err
	}
	if !m.Classified {
		names := a.snapshotListed()
		start := sort.SearchStrings(names, m.Cursor)
		for start < len(names) && names[start] <= m.Cursor {
			start++
		}
		end := min(start+64, len(names))
		ids := names[start:end]
		facts, e := a.collectArchiveFacts(ctx, ids, true)
		if e != nil {
			return false, e
		}
		var changed []wsmeta.CatalogRow
		// Parent facts come from hydrated facts, hot index, or already-archived catalog rows.
		if e = a.populateParentClosed(ctx, facts); e != nil {
			return false, e
		}
		for _, id := range ids {
			f, ok := facts[id]
			if !ok || !ValidReplyID(id) {
				continue
			}
			row := archiveCatalogRow(f, a.now())
			if f.Catalog.ReplyID == "" {
				row.Location = wsmeta.ArchiveHot
				if row.Tier >= 1 && row.Tier <= 4 {
					row.Location = wsmeta.ArchivePendingHot
				}
			}
			if !reflect.DeepEqual(row, f.Catalog) {
				changed = append(changed, row)
			}
		}
		if len(ids) > 0 {
			m.Cursor = ids[len(ids)-1]
		}
		if end == len(names) {
			m.Classified = true
			m.Phase = "move"
			m.Cursor = ""
		}
		if err = a.meta.CatalogPutBatch(ctx, changed, &m); err != nil {
			return false, err
		}
		changedIDs := make([]string, 0, len(changed))
		for _, r := range changed {
			changedIDs = append(changedIDs, r.ReplyID)
		}
		a.noteCatalogWrite(changedIDs...)
		if m.Classified {
			a.classified.Store(true)
			a.wakeRail()
		}
		a.setHotExpiry(changed)
		return false, a.yieldBatch(ctx)
	}
	a.classified.Store(true)
	a.consumeListed() // Classification and startup reconciliation no longer need the name list.
	moved, err := a.evictPass(ctx)
	if err != nil {
		return false, err
	}
	if a.evictMore(moved) && a.hotCount() > archiveHotTarget {
		return false, a.yieldBatch(ctx)
	}
	rows, err := a.meta.CatalogByLocation(ctx, wsmeta.ArchivePendingHot, "", 64)
	if err != nil {
		return false, err
	}
	for i := range rows {
		rows[i].Location = wsmeta.ArchiveHot
	}
	if len(rows) < 64 {
		m.Complete = true
		m.Phase = "done"
		m.Cursor = ""
	}
	seq, err := a.meta.CatalogPutBatchSeq(ctx, rows, &m)
	if err != nil {
		return false, err
	}
	memberIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		memberIDs = append(memberIDs, r.ReplyID)
	}
	a.noteCatalogWrite(memberIDs...)
	if seq > 0 {
		a.raiseSeqHigh(seq)
	}
	if m.Complete {
		a.classified.Store(true)
	}
	return m.Complete, a.yieldBatch(ctx)
}
func (a *sessionArchive) hotCount() int {
	if a.idx == nil {
		return 0
	}
	return a.idx.membershipCount()
}

// Catalogue keys are type-2 SQLite state. Classification and its cursor commit
// together; a failed batch is safe to replay without remapping prior keys.

func (a *sessionArchive) captureListed(names []string) {
	a.listedMu.Lock()
	defer a.listedMu.Unlock()
	if a.listedConsumed || a.listedCaptured {
		return
	}
	a.listed = append([]string(nil), names...)
	sort.Strings(a.listed)
	a.listedSorted = true
	a.listedCaptured = true
}

func (a *sessionArchive) snapshotListed() []string {
	a.listedMu.Lock()
	defer a.listedMu.Unlock()
	if !a.listedSorted {
		sort.Strings(a.listed)
		a.listedSorted = true
	}
	return append([]string(nil), a.listed...)
}

func (a *sessionArchive) consumeListed() {
	a.listedMu.Lock()
	defer a.listedMu.Unlock()
	a.listed = nil
	a.listedSorted = false
	a.listedConsumed = true
}
