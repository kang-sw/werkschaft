package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func nativeDiscardPastGrace(rec Record, now time.Time) bool {
	if rec.ClosedAt == "" || rec.HolderID != "" || rec.nativeDiscardedForClose() {
		return false
	}
	if !rec.Lead {
		return true
	}
	at, err := time.Parse(time.RFC3339, rec.ClosedAt)
	return err == nil && !at.IsZero() && now.Sub(at) >= nativeDiscardLeadGrace
}

// SweepClosedNativeDiscards retries children immediately and retires native
// lead transcripts after their reopen grace. Ineligible rows stay RAM-only.
func (r *Runner) SweepClosedNativeDiscards(ctx context.Context) int {
	if r == nil || !r.started.Load() || !r.startupReady() {
		return 0
	}
	now := r.opts.Now()
	eligible := func(id string, s closedSummary) bool {
		_, draining := r.deadBindings[id]
		return r.convs[id] == nil && !r.parked[id] && !draining &&
			r.nativeDiscarder(s.state.Backend) != nil && nativeDiscardPastGrace(s.record(), now)
	}
	var ids []string
	r.mu.Lock()
	for id, s := range r.closedIndex {
		if eligible(id, s) {
			ids = append(ids, id)
		}
	}
	r.mu.Unlock()
	discarded := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		func() {
			unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
			if err != nil {
				r.logNativeDiscardWarning(Record{ReplyID: id}, err)
				return
			}
			defer unlock()
			r.mu.Lock()
			s, found := r.closedIndex[id]
			ok := found && eligible(id, s)
			r.mu.Unlock()
			if !ok {
				return
			}
			rec, ok := r.loadClosedRecord(id)
			if !ok || !nativeDiscardPastGrace(rec, now) {
				return
			}
			d := r.nativeDiscarder(rec.Backend)
			if d == nil || rec.SessionID != "" && r.managedSlotsRoot() == "" {
				return
			}
			if rec.SessionID != "" {
				if r.hasOtherBackendSessionRef(rec.ReplyID, rec.Backend, rec.SessionID, now) {
					return
				}
				if err := d.DiscardNativeSession(ctx, r.nativeDiscardSpec(rec)); err != nil {
					r.logNativeDiscardWarning(rec, err)
					return
				}
			}
			rec.NativeDiscardedAt = now.UTC().Format(time.RFC3339)
			if err := r.persistClosedNativeRecord(rec); err != nil {
				r.logNativeDiscardWarning(rec, err)
				return
			}
			discarded++
		}()
	}
	return discarded
}

func (r *Runner) orphanSweepWarning(format string, args ...any) {
	if r != nil && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent: orphan native session sweep skipped: "+format+"\n", args...)
	}
}

// buildProtectedNativeSessionCensus unions every authority, including legacy
// disk projections. Any unreadable source makes absence unprovable.
func (r *Runner) buildProtectedNativeSessionCensus(ctx context.Context) (map[string]map[string]bool, bool) {
	if r == nil || !r.started.Load() || !r.startupReady() {
		r.orphanSweepWarning("runner startup not complete")
		return nil, false
	}
	protected := map[string]map[string]bool{}
	seen := map[string]struct{}{}
	var convs []*conv
	var records []Record
	cold := map[string]closedSummary{}
	parked := map[string]bool{}
	r.mu.Lock()
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	for id, yes := range r.parked {
		parked[id] = yes
	}
	for _, rec := range r.closed {
		records = append(records, rec)
	}
	for id, s := range r.closedIndex {
		cold[id] = s
	}
	for _, binding := range r.deadBindings {
		records = append(records, binding.rec)
		parked[binding.rec.ReplyID] = true
	}
	r.mu.Unlock()
	add := func(rec Record, live bool) {
		seen[rec.ReplyID] = struct{}{}
		if rec.SessionID == "" || !(live || parked[rec.ReplyID] || rec.HolderID != "" ||
			rec.ClosedAt == "" && rec.HandedOffAt != "" || !rec.nativeDiscardedForClose()) {
			return
		}
		if protected[rec.Backend] == nil {
			protected[rec.Backend] = map[string]bool{}
		}
		protected[rec.Backend][rec.SessionID] = true
	}
	for _, c := range convs {
		add(c.record(), true)
	}
	for _, rec := range records {
		add(rec, false)
	}
	if r.meta != nil {
		census, err := r.meta.ProtectedNativeSessionRefs(ctx)
		if err != nil {
			r.orphanSweepWarning("wsmeta records: %v", err)
			return nil, false
		}
		for _, id := range census.KnownIDs {
			seen[id] = struct{}{}
		}
		for _, ref := range census.Refs {
			add(Record{
				ReplyID:           ref.ReplyID,
				Backend:           ref.Backend,
				SessionID:         ref.SessionID,
				HolderID:          ref.HolderID,
				ClosedAt:          ref.ClosedAt,
				HandedOffAt:       ref.HandedOffAt,
				NativeDiscardedAt: ref.NativeDiscardedAt,
			}, false)
		}
	}
	if r.durableRecords != nil {
		rows, err := r.durableRecords.DurableAgentRecords(ctx)
		if err != nil {
			r.orphanSweepWarning("durable agent records: %v", err)
			return nil, false
		}
		for _, row := range rows {
			rec, err := decodeRecord("durable agent record", row.ReplyID, row.JSON)
			if err != nil {
				r.orphanSweepWarning("durable record %s: %v", row.ReplyID, err)
				return nil, false
			}
			add(rec, false)
		}
	}
	sessions := filepath.Join(r.opts.Dir, "sessions")
	var entries []os.DirEntry
	info, err := os.Stat(sessions)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// An absent sessions directory contributes no records.
	case err != nil:
		r.orphanSweepWarning("%s: %v", sessions, err)
		return nil, false
	case !info.IsDir():
		r.orphanSweepWarning("%s: not a directory", sessions)
		return nil, false
	default:
		entries, err = os.ReadDir(sessions)
		if err != nil {
			// Once present, any read failure makes the census incomplete.
			// Windows can classify ReadDir on a regular file as not-exist.
			r.orphanSweepWarning("%s: %v", sessions, err)
			return nil, false
		}
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			r.orphanSweepWarning("%s: %v", sessions, ctx.Err())
			return nil, false
		}
		if !entry.IsDir() {
			continue
		}
		// SQLite and resident records already supplied this identity. Missing
		// sidecars are normal after the metadata cutover.
		if _, known := seen[entry.Name()]; known {
			continue
		}
		dir := filepath.Join(sessions, entry.Name())
		regPath := filepath.Join(dir, "registration.json")
		raw, err := wsstate.ReadFileOnce(regPath)
		var reg wsdashboard.Registration
		if err == nil {
			err = json.Unmarshal(raw, &reg)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.orphanSweepWarning("%s: %v", regPath, err)
			return nil, false
		}
		if err == nil && !reg.Agent && !reg.Hosted {
			continue
		}
		// Unknown legacy projections remain a protection source. A sweep must
		// never pay the interactive reader's rename-race retry budget.
		path := recordPath(dir)
		raw, err = wsstate.ReadFileOnce(path)
		var rec Record
		if err == nil {
			rec, err = decodeRecord(path, entry.Name(), raw)
		}
		if err != nil {
			// A registered worker or hosted lead can be between atomic rename
			// steps on Windows. One missing read cannot prove it has no native
			// identity: defer the destructive sweep until publication completes.
			if !errors.Is(err, fs.ErrNotExist) || reg.Agent || reg.Hosted {
				r.orphanSweepWarning("%s: %v", path, err)
				return nil, false
			}
		} else {
			add(rec, false)
		}
	}
	for id, s := range cold {
		rec := s.record()
		if !parked[id] && rec.HolderID == "" && !(rec.ClosedAt == "" && rec.HandedOffAt != "") && rec.nativeDiscardedForClose() {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		// Store/disk enumeration above already tried every retained source. A
		// summary cannot supply SessionID and must never stand in for its payload.
		r.orphanSweepWarning("protected cold record %s could not be resolved", id)
		return nil, false
	}
	if ctx.Err() != nil {
		r.orphanSweepWarning("census: %v", ctx.Err())
		return nil, false
	}
	return protected, true
}

func (r *Runner) SweepOrphanNativeSessions(ctx context.Context) int {
	protected, ok := r.buildProtectedNativeSessionCensus(ctx)
	if !ok {
		return 0
	}
	n := r.sweepOrphanNativeArtifacts(ctx, protected, r.opts.Now())
	if n > 0 && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent: removed %d orphan native sessions from managed slots\n", n)
	}
	return n
}
