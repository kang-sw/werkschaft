package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// SessionIndexStore persists derived index state in the daemon's held store.
// A nil store retains the file-only recovery path.
type SessionIndexStore interface {
	PutSessionIndex(context.Context, wsmeta.SessionIndexEntry) error
	PutSessionIndexBatch(context.Context, []wsmeta.SessionIndexEntry, bool) error
	DeleteSessionIndex(context.Context, string) error
}

// MarshalJSON retains the private live-store evidence across daemon restarts.
func (f LiveStoreFingerprint) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Known LiveStores
		Parts [4]string
	}{f.known, f.parts})
}

// UnmarshalJSON restores the independent live-store evidence.
func (f *LiveStoreFingerprint) UnmarshalJSON(raw []byte) error {
	var v struct {
		Known LiveStores
		Parts [4]string
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	f.known, f.parts = v.Known, v.Parts
	return nil
}

func indexTime(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}
func indexMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
func indexStamp(e wsmeta.SessionIndexEntry) wsstate.DirStamp {
	return wsstate.DirStamp{Mode: e.DirMode, Size: e.DirSize, MtimeNS: e.DirMtimeNS, Identity: e.DirIdentity}
}

// HydrateFromSnapshot restores frozen rows before the initial registry sweep.
// It publishes no changes and leaves Loaded false until disk reconciliation.
func (x *Index) HydrateFromSnapshot(snap *wsmeta.Snapshot) {
	if snap == nil || !snap.SessionIndexSeeded {
		return
	}
	x.mu.Lock()
	x.indexSeeded = true
	x.mu.Unlock()
	now := x.opts.Now()
	for id, row := range snap.SessionIndex {
		var reg Registration
		var live LiveStoreFingerprint
		if !ValidReplyID(id) || json.Unmarshal(row.RegistrationJSON, &reg) != nil || reg.ReplyID != id || (len(row.LiveStoresJSON) > 0 && json.Unmarshal(row.LiveStoresJSON, &live) != nil) {
			continue
		}
		eff := x.effective(reg, now)
		label := ""
		if x.opts.LabelLookup != nil {
			label = x.opts.LabelLookup(id)
		}
		data := SessionData{HasBoard: row.HasBoard, CountPolicy: row.CountPolicy, OpenAskIDs: row.OpenAskIDs, OpenUnheldAskIDs: hydratedUnheldAskIDs(row.OpenAskIDs, row.CountPolicy), CountUnheldAcks: row.CountUnheldAcks, OpenAckIDs: row.OpenAckIDs, Resumable: row.Resumable, Fingerprint: row.Fingerprint, NonLiveFingerprint: row.NonLiveFingerprint, LiveStores: live, SnapshotUpdatedAt: indexTime(row.SnapshotUpdatedAt), SnapshotStaleAt: indexTime(row.SnapshotStaleAt)}
		owned := x.opts.OwnedLive != nil && x.opts.OwnedLive(id)
		parked := x.opts.OwnedParked != nil && x.opts.OwnedParked(id)
		coldReg, cachedLive := eff, row.CachedLive
		if parked {
			// CachedLive includes the previous daemon's owned heartbeat, even for
			// processless parked children. Neither projection proves activity.
			coldReg, cachedLive, owned = x.withClosedAt(reg), false, false
		}
		cold := !coldReg.Live(now) && !cachedLive && !owned && (data.SnapshotStaleAt.IsZero() || !now.Before(data.SnapshotStaleAt))
		retry := row.DirIdentity == "" || eff.EndedAt != reg.EndedAt || (eff.EndedAt == "" && !cold)
		entry := &indexEntry{raw: reg.clone(), session: Session{Registration: eff, Live: row.CachedLive, Hidden: row.Hidden, Lifecycle: DeriveSessionLifecycle(eff, row.Hidden, now), HasBoard: data.HasBoard, CountPolicy: data.CountPolicy, OpenAskIDs: data.OpenAskIDs, OpenUnheldAskIDs: data.OpenUnheldAskIDs, CountUnheldAcks: data.CountUnheldAcks, OpenAckIDs: data.OpenAckIDs, Resumable: data.Resumable, Label: label, SnapshotUpdatedAt: data.SnapshotUpdatedAt, Rev: 1}, data: data, fingerprint: data.Fingerprint, snapshotStaleAt: data.SnapshotStaleAt, snapshotStale: row.CachedSnapshotStale, retry: retry, pendingHydration: row.DirIdentity == "", observedStamp: indexStamp(row), dirStamp: indexStamp(row), dirStampPersisted: row.DirIdentity != "", validatedAt: now}
		x.lanesMu.Lock()
		lane := x.hold(id)
		x.lanesMu.Unlock()
		lane.mu.Lock()
		x.mu.Lock()
		_, touched := x.registrations[id]
		// Once a listener row was reclaimed, the snapshot cannot distinguish it
		// from an untouched ID. Discover remaining absent rows from the registry
		// rather than resurrecting one from historical startup state.
		existing := x.sessions[id] != nil || touched || x.registrationFloor != 0
		if !existing {
			x.putEntryLocked(id, entry)
		}
		x.mu.Unlock()
		// Startup hooks may already have refreshed this row from newer runner/disk
		// state. Hydration must neither roll it back nor replace its parse cache.
		if !existing {
			seedRegistrationCache(x.opts.Dir, reg, indexStamp(row), now)
		}
		lane.mu.Unlock()
		x.lanesMu.Lock()
		x.unhold(id, lane)
		x.lanesMu.Unlock()
		// A boot anchor bounds subsequent revalidation from this verification pass,
		// rather than expiring every row together because the daemon was offline.
	}
}

// hydratedUnheldAskIDs rebuilds the unpersisted OpenUnheldAskIDs projection
// from a persisted row, whose CountPolicy already excludes daemon holds. It is
// exact when none or all open asks are unheld; otherwise which IDs were held
// is unknown, and it withholds every ID rather than surface a held one until
// the next board read (count-based consumers fall back to CountPolicy).
func hydratedUnheldAskIDs(asks string, unheld int) string {
	if unheld <= 0 || unheld < len(strings.Fields(asks)) {
		return ""
	}
	return asks
}

// seedRegistrationCache has no file metadata for point reads; those still stat
// and read once. Only listings may trust a persisted directory stamp.
func seedRegistrationCache(dir string, reg Registration, stamp wsstate.DirStamp, now time.Time) {
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	if registrationCache.entries == nil {
		registrationCache.entries = map[string]registrationCacheEntry{}
	}
	registrationCache.entries[RegistrationPath(dir, reg.ReplyID)] = registrationCacheEntry{reg: reg.clone(), dirStamp: stamp, dirAt: now}
}

func (x *Index) rowLocked(id string, entry *indexEntry) wsmeta.SessionIndexEntry {
	raw, _ := json.Marshal(entry.raw)
	live, _ := json.Marshal(entry.data.LiveStores)
	s, d := entry.session, entry.data
	stamp := entry.dirStamp
	// Empty identity is the existing restart retry marker, understood by older
	// binaries too; a lightweight row must never certify its store evidence.
	if entry.pendingHydration {
		stamp = wsstate.DirStamp{}
	}
	return wsmeta.SessionIndexEntry{ReplyID: id, RegistrationJSON: raw, Hidden: s.Hidden, EndedAt: s.EndedAt, UpdatedAt: x.opts.Now().UnixNano(), HasBoard: d.HasBoard, CountPolicy: d.CountPolicy, OpenAskIDs: d.OpenAskIDs, CountUnheldAcks: d.CountUnheldAcks, OpenAckIDs: d.OpenAckIDs, Resumable: d.Resumable, Fingerprint: entry.fingerprint, NonLiveFingerprint: d.NonLiveFingerprint, LiveStoresJSON: live, SnapshotUpdatedAt: indexMillis(d.SnapshotUpdatedAt), SnapshotStaleAt: indexMillis(d.SnapshotStaleAt), CachedLive: s.Live, CachedSnapshotStale: entry.snapshotStale, DirMode: stamp.Mode, DirSize: stamp.Size, DirMtimeNS: stamp.MtimeNS, DirIdentity: stamp.Identity}
}

// persistIndex runs under the session lane, after releasing the index mutex.
func (x *Index) persistIndex(id string, changed bool, stamp wsstate.DirStamp, seq uint64) {
	if x.opts.SessionIndex == nil {
		x.mu.Lock()
		// A zero stamp comes from a memory-sourced read (or a failed stat):
		// preserve the last observed stamp instead of zeroing it, so an
		// external deletion after an ownership handoff still differs from
		// the zero a missing directory stats as and wakes RefreshKnown.
		if entry := x.sessions[id]; entry != nil && stamp.Identity != "" && x.registrationSequenceLocked(id) == seq && !x.readErrors[id] {
			entry.observedStamp = stamp
		}
		x.mu.Unlock()
		return
	}
	x.mu.Lock()
	if x.registrationSequenceLocked(id) != seq {
		x.mu.Unlock()
		return
	}
	entry := x.sessions[id]
	if entry == nil {
		pending := x.indexDeletes[id]
		x.mu.Unlock()
		if changed || pending {
			err := x.opts.SessionIndex.DeleteSessionIndex(context.Background(), id)
			x.mu.Lock()
			if err != nil {
				x.indexDeletes[id] = true
			} else {
				delete(x.indexDeletes, id)
			}
			x.mu.Unlock()
			if err != nil {
				fmt.Fprintf(x.opts.Log, "dashboard: delete session index %s: %v\n", id, err)
			}
		}
		return
	}
	// Keep even racy pre-read evidence in memory to detect a visibility-only
	// replacement after a point read discarded the registration cache's stamp.
	if stamp.Identity != "" && !x.readErrors[id] {
		if entry.observedStamp != stamp {
			entry.dirStampPersisted = false
		}
		entry.observedStamp = stamp
	}
	if changed {
		entry.persistPending = true
		// A zero stamp (memory-sourced read) keeps the previously aged or
		// persisted directory stamp: the row below then persists the fresh
		// raw registration without certifying an identity never observed
		// from disk, and a later real change still differs from it.
		if stamp.Identity != "" {
			entry.dirStamp = agedIndexStamp(stamp, x.opts.Now())
			entry.dirStampPersisted = false
		}
	} else if !entry.retry && !entry.dirStampPersisted && !x.readErrors[id] {
		if aged := agedIndexStamp(stamp, x.opts.Now()); aged.Identity != "" {
			entry.dirStamp = aged
			entry.persistPending = true
		}
	}
	if !entry.persistPending || !x.indexSeeded {
		x.mu.Unlock()
		return
	}
	row := x.rowLocked(id, entry)
	x.mu.Unlock()
	err := x.opts.SessionIndex.PutSessionIndex(context.Background(), row)
	x.mu.Lock()
	if err == nil && x.registrationSequenceLocked(id) == seq && x.sessions[id] == entry {
		entry.persistPending = false
		entry.dirStampPersisted = row.DirIdentity != ""
	}
	x.mu.Unlock()
	if err != nil {
		fmt.Fprintf(x.opts.Log, "dashboard: persist session index %s: %v\n", id, err)
	}
}

// refreshListed serializes both the freeze decision and its aged-stamp update
// with point reads, so a newer lane update cannot be persisted with an old stamp.
// revalidated indicates live-row deadline expiry (registrationListedRevalidate), which must always force a disk reread
// even when a listing stamp lags behind os.Stat.
func (x *Index) refreshListed(reg Registration, stamp wsstate.DirStamp, changed, revalidated bool, sweep *RefreshSweep, phases ...wsstate.StartupPhase) {
	var phase wsstate.StartupPhase
	if len(phases) != 0 {
		phase = phases[0]
	}
	x.lanesMu.Lock()
	l := x.hold(reg.ReplyID)
	x.lanesMu.Unlock()
	defer func() { x.lanesMu.Lock(); x.unhold(reg.ReplyID, l); x.lanesMu.Unlock() }()
	l.mu.Lock()
	defer l.mu.Unlock()
	x.mu.Lock()
	entry := x.sessions[reg.ReplyID]
	var observed, persisted wsstate.DirStamp
	var validatedAt time.Time
	var retry, dirStampPersisted, persistPending bool
	if entry != nil {
		observed, persisted, retry = entry.observedStamp, entry.dirStamp, entry.retry
		dirStampPersisted, persistPending = entry.dirStampPersisted, entry.persistPending
		validatedAt = entry.validatedAt
	}
	if x.opts.SessionIndex != nil && entry != nil && observed.Identity != "" && observed != stamp {
		changed = true
	}
	x.mu.Unlock()
	ownedLive := x.opts.OwnedLive != nil && reg.EndedAt == "" && x.opts.OwnedLive(reg.ReplyID)
	if !ownedLive && reg.EndedAt == "" {
		if !validatedAt.IsZero() && x.opts.Now().Sub(validatedAt) >= registrationListedRevalidate {
			revalidated = true
		}
	} else if revalidated && (x.opts.SessionIndex == nil || observed.Identity == "" || observed == stamp) {
		changed, revalidated = false, false
	}
	if !changed && !revalidated && (x.endedApplied(reg) || x.coldApplied(reg)) {
		phase.Count("cached_skipped", 1)
		x.persistAgedStamp(reg.ReplyID, stamp)
		return
	}
	// On Windows NTFS, os.ReadDir ($INDEX_ALLOCATION) can lag behind os.Stat
	// ($STANDARD_INFORMATION) after SetFileTime/child updates, zeroing stamp
	// inside the racy window or returning an older stamp than observedStamp.
	// When an aged os.Stat stamp is already persisted and matches os.Stat, skip
	// re-reading the session's stores from disk unless periodic revalidation
	// expired.
	if !revalidated && x.opts.SessionIndex != nil && !retry && dirStampPersisted && !persistPending &&
		observed.Identity != "" && observed == persisted && stamp != observed &&
		(x.endedApplied(reg) || x.coldApplied(reg)) {
		statStamp := x.readIndexStamp(reg.ReplyID)
		if statStamp == observed && agedIndexStamp(statStamp, x.opts.Now()).Identity != "" &&
			time.Since(time.Unix(0, statStamp.MtimeNS)) >= fileCacheRacyWindow {
			phase.Count("cached_skipped", 1)
			return
		}
	}
	if sweep != nil && sweep.initial && !x.initialActive(reg) && x.deferListed(reg, stamp, sweep, phase) {
		return
	}
	phase.Count("full_reads", 1)
	var listed *Registration
	if !changed && !revalidated && sweep != nil {
		listed = &reg
	}
	x.readLaneListedLocked(reg.ReplyID, true, AllLiveStores, sweep, listed)
	x.persistAgedStamp(reg.ReplyID, stamp)
}

func (x *Index) persistAgedStamp(id string, stamp wsstate.DirStamp) {
	if x.opts.SessionIndex == nil {
		return
	}
	x.mu.Lock()
	if entry := x.sessions[id]; entry != nil && !entry.retry && !entry.dirStampPersisted && stamp.Identity != "" && entry.observedStamp == stamp {
		entry.dirStamp = stamp
		entry.persistPending = true
	}
	x.mu.Unlock()
	x.persistIndex(id, false, wsstate.DirStamp{}, x.registrationSequence(id))
}

// seedSessionIndex commits membership after reconciliation. Pending store
// evidence has empty DirIdentity and remains retryable on the next boot.
// Failed reads or writes remain eligible for a later refresh/backfill.
func (x *Index) seedSessionIndex() {
	if x.opts.SessionIndex == nil {
		return
	}
	x.mu.Lock()
	if x.indexSeeded {
		x.mu.Unlock()
		return
	}
	if len(x.readErrors) != 0 || len(x.indexDeletes) != 0 {
		x.mu.Unlock()
		return
	}
	rows := make([]wsmeta.SessionIndexEntry, 0, len(x.sessions))
	for id, entry := range x.sessions {
		rows = append(rows, x.rowLocked(id, entry))
	}
	// Hold the index lock through this single startup batch: otherwise a point
	// read could remove a row and the older batch would resurrect it afterwards.
	err := x.opts.SessionIndex.PutSessionIndexBatch(context.Background(), rows, true)
	if err == nil {
		x.indexSeeded = true
		for _, e := range x.sessions {
			e.persistPending = false
			e.dirStampPersisted = e.dirStamp.Identity != ""
		}
	}
	x.mu.Unlock()
	if err != nil {
		fmt.Fprintf(x.opts.Log, "dashboard: seed session index: %v\n", err)
	}
}

func (x *Index) applyReadStamped(id string, reg *Registration, full bool, stores LiveStores, sweep *RefreshSweep, stamp wsstate.DirStamp, seq uint64) bool {
	changed, applied := x.applyReadMemory(id, reg, full, stores, sweep, seq)
	if applied {
		x.persistIndex(id, changed, stamp, seq)
	} else if x.registrationSequence(id) != seq && !x.holds(id) {
		// A startup reconciliation may itself write a previously unindexed row.
		// Its listener advances the sequence without indexing it; this normal
		// read path supplies the trailing discovery that now needs fresh bytes.
		x.scheduleRegistrationRead(id)
	}
	return changed
}

func (x *Index) readIndexStamp(id string) wsstate.DirStamp {
	info, err := wsstate.Stat(filepath.Join(x.opts.Dir, sessionsDirName, id))
	if err != nil {
		return wsstate.DirStamp{}
	}
	return wsstate.DirStampOf(info)
}

// agedIndexStamp withholds durable identity inside the filesystem race window.
// Runtime comparisons may still use that evidence, but never skip a racy listing.
func agedIndexStamp(stamp wsstate.DirStamp, now time.Time) wsstate.DirStamp {
	if stamp.Identity == "" || now.Sub(time.Unix(0, stamp.MtimeNS)) < fileCacheRacyWindow {
		return wsstate.DirStamp{}
	}
	return stamp
}
