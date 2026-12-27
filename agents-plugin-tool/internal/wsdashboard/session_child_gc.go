package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// pruneClosedChildren is called only by the serial background cache loop.
// runSessionGC must first establish source readiness and WaitArchiveReady.
// The cursor is discovery state; all deletion authority is revalidated below.
func (d *Daemon) pruneClosedChildren(ctx context.Context, now time.Time) (removed int, err error) {
	defer func() {
		if e := d.reapDetachedChildren(ctx, now); e != nil && d.log != nil && ctx.Err() == nil {
			fmt.Fprintf(d.log, "dashboard: reap detached child sessions (check .session-reap permissions or open handles): %v\n", e)
		}
	}()
	if err = ctx.Err(); err != nil {
		return
	}
	a := d.archive
	if !a.Enabled() || !a.reconciled.Load() || a.rt == nil || a.idx == nil || !a.idx.Loaded() || now.Before(d.childGC.retryAt) || !d.enterMeta() {
		return
	}
	defer d.leaveMeta()
	ids, next, err := d.meta.SessionGCChildPage(ctx, d.childGC.after)
	if err != nil {
		return 0, err
	}
	advance := true
	defer func() {
		if err == nil {
			err = ctx.Err()
		}
		if removed > 0 {
			d.childGC.progress = true
		}
		if !advance || err != nil {
			return
		}
		d.childGC.after = next
		if next == 0 && err == nil {
			if !d.childGC.progress {
				d.childGC.retryAt = now.Add(12 * time.Hour)
			} else {
				d.childGC.retryAt = time.Time{}
			}
			d.childGC.progress = false
		}
	}()
	owner, ok := d.support.(interface {
		ArchiveSupportMembership([]string) (map[string]bool, bool)
	})
	if !ok || d.childGC.absent == nil {
		advance = false
		return
	}
	if len(ids) == 0 {
		return
	}
	runtime := a.rt.ArchiveFacts(ids)
	support, known := owner.ArchiveSupportMembership(ids)
	if !known {
		advance = false
		return
	}
	// Memory vetoes precede all further metadata and file inspection.
	survivors := make([]string, 0, len(ids))
	for _, id := range ids {
		s, _, certain := d.childGCSession(id)
		r := runtime[id]
		if !certain || support[id] || a.recentAdmission(id) || childGCRuntimeProtected(r) || childGCRecent(s, r, now, d.sessionRetention()) || s.Live || d.regLive(s.Registration, now) || archiveStaticPinned(archiveFacts{Session: s, Runtime: r}) {
			continue
		}
		survivors = append(survivors, id)
	}
	if len(survivors) == 0 {
		return
	}
	rows, err := d.meta.CatalogGet(ctx, survivors)
	if err != nil {
		return 0, err
	}
	absent := d.childGC.absent(ctx, survivors) // sessions.db queries must stay outside archive locks.
	if absent == nil {
		advance = false
		return
	}
	probes := make(map[string]func() bool)
	var candidates []string
	for _, id := range survivors {
		if err = ctx.Err(); err != nil {
			return
		}
		row, exists := rows[id]
		if !exists || !childGCExpired(row, now, d.sessionRetention()) {
			continue
		}
		if runtime[id].Known {
			probe := d.childGC.probe
			if probe != nil {
				probes[id] = probe(id)
			} else {
				probes[id] = wsinbox.ProbeHeldEmpty(wsinbox.Dir(SessionDir(d.dir, id)))
			}
			if probes[id] == nil {
				continue
			}
		}
		candidates = append(candidates, id)
	}
	if len(candidates) == 0 {
		return
	}
	// Inspect merged records after slow inbox work, so a change during the
	// inspection cannot be hidden by an earlier snapshot.
	records, durable, err := d.meta.SessionGCRecords(ctx, candidates)
	if err != nil {
		return 0, err
	}
	planner, _ := d.agents.(ChildGCPlanner)
	for _, id := range candidates {
		if err = ctx.Err(); err != nil {
			return
		}
		if durable[id] {
			continue
		}
		var commit ChildGCCommit
		var finish func()
		var dest string
		// A child in a closed lead group follows the archive's atomic group
		// expiry path; cache GC must not detach one member independently.
		parentID := runtime[id].Parent
		if parentID == "" {
			if rec, _, ok := parseRawRecordClock(records[id]); ok && rec.Parent != nil {
				parentID = rec.Parent.ReplyID
			}
		}
		if parentID != "" {
			if lead, closed := a.closedLeadStatus(ctx, parentID); lead && closed {
				continue
			}
		}
		group, groupLead, groupIsChild, groupKnown := a.childMarkGroup(ctx, id, rows[id])
		if !groupKnown || (groupIsChild && groupLead != "") || len(group) != 1 {
			// Closed lead groups (including nested descendant seeds) and
			// ambiguous group discovery expire only through the archive path.
			continue
		}
		if runtime[id].Known {
			if groupPlanner, ok := d.agents.(ChildGCGroupPlanner); ok {
				commit = groupPlanner.PrepareChildGCGroup(ctx, []string{id})
			} else if planner != nil {
				commit = planner.PrepareChildGC(ctx, id)
			}
			if commit == nil {
				continue
			}
			var e error
			dest, e = prepareChildDetach(d.dir)
			if e != nil {
				continue
			}
		}
		changed, gone, actionErr := func() (bool, bool, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			release := a.lane([]string{id})
			defer release()
			if e := ctx.Err(); e != nil {
				return false, false, e
			}
			if a.recentAdmission(id) {
				return false, false, nil
			}
			s, indexed, certain := d.childGCSession(id)
			r := a.rt.ArchiveFacts([]string{id})[id]
			sup, known := owner.ArchiveSupportMembership([]string{id})
			if !certain || !known || sup[id] || childGCRuntimeProtected(r) || childGCRecent(s, r, now, d.sessionRetention()) {
				return false, false, nil
			}
			rec, agent := d.agentRecord(id)
			row := rows[id]
			freshRows, rowErr := d.meta.CatalogGet(ctx, []string{id})
			if rowErr != nil || len(freshRows) != 1 {
				return false, false, rowErr
			}
			row = freshRows[id]
			if group, groupLead, groupIsChild, groupKnown := a.childMarkGroup(ctx, id, row); !groupKnown || (groupIsChild && groupLead != "") || len(group) != 1 {
				return false, false, nil
			}
			marked, markErr := d.meta.ExpiryMarked(ctx, []string{id})
			if markErr != nil {
				return false, false, markErr
			}
			if len(marked) > 0 {
				return false, false, nil
			}
			if !r.Known && !indexed && !agent && len(records[id]) == 0 && !durable[id] && !sup[id] && absent[id] {
				if _, e := os.Lstat(SessionDir(d.dir, id)); !os.IsNotExist(e) {
					return false, false, nil
				}
				ok, e := d.meta.ReleaseChildExpiry(ctx, id, max(row.ExpiryBasisAt, row.PromotedAt))
				if ok {
					a.invalidate(id)
				}
				return ok, true, e
			}
			if !agent || !r.Known || rec.Lead || commit == nil || probes[id] == nil || !probes[id]() {
				return false, false, nil
			}
			reg, e := ReadRegistrationFresh(d.dir, id)
			if e != nil || !reg.Agent {
				return false, false, nil
			}
			// Keep raw clocks for expiry; closure projection is only liveness evidence.
			if d.regLive(d.index.effective(reg, now), now) {
				return false, false, nil
			}
			if !indexed {
				if reg.Project == "" || !projectStatRemoved(reg.Project) {
					return false, false, nil
				}
				// Agent source reads have no board projection. The zero-count
				// catalog and raw fresh registration supply this fallback.
				s = Session{Registration: reg}
			} else {
				s.Live = d.regLive(d.index.effective(s.Registration, now), now)
			}
			basis, ok := d.childExpiryBasis(now, row, reg, s, rec, r, records[id])
			if !ok {
				return false, false, nil
			}
			ok, e = d.meta.ConfirmChildExpiry(ctx, id, basis)
			if e != nil || !ok {
				return false, false, e
			}
			if e = ctx.Err(); e != nil {
				return false, false, e
			}
			if !probes[id]() {
				return false, false, nil
			}
			wslive.DropRing(wslive.RingDir(SessionDir(d.dir, id)))
			finish = commit(func() bool { return a.rename(SessionDir(d.dir, id), dest) == nil })
			if finish == nil {
				return false, false, nil
			}
			a.invalidate(id)
			return true, false, nil
		}()
		if dest != "" && finish == nil {
			_ = os.Remove(filepath.Dir(dest))
		}
		if actionErr != nil {
			return removed, actionErr
		}
		if !changed {
			continue
		}
		removed++
		if gone {
			// No notification follows; drop the cached row here.
			forgetRegistration(RegistrationPath(d.dir, id))
			continue
		}
		// Notifications and runner cleanup may reenter archive/index paths.
		notifyRegistration(d.dir, id, nil)
		finish()
		if e := d.deleteSessionMeta(id); e != nil && d.log != nil {
			fmt.Fprintf(d.log, "dashboard: delete pruned session metadata %s: %v\n", id, e)
		}
		d.deleteConvIndexSession(id)
		d.index.scheduleRegistrationRead(id)
	}
	return
}

func (d *Daemon) childGCSession(id string) (s Session, found, certain bool) {
	x := d.index
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.readErrors) != 0 {
		return s, false, false
	}
	e := x.sessions[id]
	if e == nil {
		return s, false, true
	}
	// The displayed registration already projects runner closure; expiry needs raw clocks.
	s = e.session
	s.Registration = e.raw
	return s, true, !e.pendingHydration
}

func childGCRuntimeProtected(r ArchiveRuntimeFacts) bool {
	return r.Lead || r.Known && !r.Closed && !r.Retired || r.Resident || r.Busy || r.TurnOpen || r.ExecLive > 0 || r.CronHeld || r.CronScheduled || r.UnreadMail > 0 || r.CompanionRole != "" || r.MiniOwnerReplyID != "" || r.MiniReplyID != ""
}

func childGCExpired(row wsmeta.CatalogRow, now time.Time, retention time.Duration) bool {
	return row.Location == wsmeta.ArchiveHot && row.ExpiryClass == "closed_subagent" && row.ExpiryBasisAt > 0 && row.UnreadMail == 0 && row.OpenAsks == 0 && row.OpenAcks == 0 && time.UnixMilli(max(row.ExpiryBasisAt, row.PromotedAt)).Add(retention).Before(now)
}

func childGCRecent(s Session, r ArchiveRuntimeFacts, now time.Time, retention time.Duration) bool {
	cutoff := now.Add(-retention)
	for _, at := range []time.Time{s.LastSeen(), r.CreatedAt, r.LastActiveAt, r.EndedAt} {
		if !at.IsZero() && !at.Before(cutoff) {
			return true
		}
	}
	return false
}
