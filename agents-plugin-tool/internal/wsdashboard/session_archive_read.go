package wsdashboard

import (
	"context"
	"encoding/json"
	"os"

	"github.com/kang-sw/devenv/internal/wsinbox"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// coldReader resolves only explicit historical access. It retains no parsed
// snapshots or entry bodies in the hot caches and never acquires a ring lease.
func (r pageReader) coldReader(id string) pageReader {
	if r.coldID == id || r.archive == nil {
		return r
	}
	r.archive.coldReaderCalls.Add(1)
	if !r.archiveCopy && r.index != nil {
		lookup := r.index.Session
		if r.fragment {
			lookup = r.index.PeekSession
		}
		if _, ok := lookup(id); ok {
			return r
		}
	}
	var path string
	var ok bool
	if r.archiveCopy {
		// Reconcile an old writer's duplicate before selecting its retained copy.
		var loc wsmeta.ArchiveLocation
		path, loc, ok = r.archive.Resolve(id)
		if ok && loc != wsmeta.ArchiveArchived {
			path, ok = r.archive.ResolveCopy(id)
		}
	} else {
		var loc wsmeta.ArchiveLocation
		path, loc, ok = r.archive.Resolve(id)
		ok = ok && loc == wsmeta.ArchiveArchived
	}
	if ok {
		r.coldID, r.coldDir = id, path
		r.entries, r.snapshots, r.agents = nil, nil, nil
	}
	return r
}

func (r pageReader) sessionDirFor(id string) string {
	if r.coldID == id {
		return r.coldDir
	}
	return SessionDir(r.dir, id)
}
func (r pageReader) sessionFor(id string) (Session, bool) {
	if r.coldID == id {
		rows, err := r.archive.meta.CatalogGet(context.Background(), []string{id})
		if err != nil {
			return Session{}, false
		}
		var s Session
		if json.Unmarshal(rows[id].RowJSON, &s) != nil {
			return Session{}, false
		}
		s.ReplyID, s.Live = id, false
		return s, true
	}
	if r.index == nil {
		return Session{}, false
	}
	return r.index.Session(id)
}
func (r pageReader) coldSnapshot(id string) *wslive.Snapshot {
	var snap *wslive.Snapshot
	err := r.coldRead(id, "snapshot", &snap, func() (any, error) {
		s, err := wslive.ReadSnapshot(wslive.SnapshotPath(r.sessionDirFor(id)))
		if os.IsNotExist(err) {
			return nil, nil
		}
		return &s, err
	})
	if err != nil || snap == nil {
		return nil
	}
	// Retained evidence is history, never proof of a present adapter.
	snap.Adapter = ""
	return snap
}

// Worktree deletion is an explicit rare action. Scan catalog metadata in
// bounded keyset pages; do not hydrate agent records or add a JSON-field index.
func (d *Daemon) worktreeSessionCandidates() []Session {
	sessions := d.index.Sessions()
	if d.archive == nil {
		return sessions
	}
	seen := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		seen[s.ReplyID] = true
	}
	for _, loc := range []wsmeta.ArchiveLocation{wsmeta.ArchiveArchived, wsmeta.ArchiveConflict} {
		after := ""
		for {
			rows, err := d.meta.CatalogByLocation(context.Background(), loc, after, 200)
			if err != nil {
				break
			}
			for _, row := range rows {
				var s Session
				if !seen[row.ReplyID] && json.Unmarshal(row.RowJSON, &s) == nil {
					s.ReplyID, s.Live = row.ReplyID, false
					sessions = append(sessions, s)
					seen[row.ReplyID] = true
				}
			}
			if len(rows) < 200 {
				break
			}
			after = rows[len(rows)-1].ReplyID
		}
	}
	return sessions
}

func (r pageReader) inboxFor(id string) string {
	if r.coldID != id {
		return sessionInbox(r.dir, id)
	}
	return wsinbox.Dir(r.sessionDirFor(id))
}

// Cold history does not enter the per-ID rendered-entry cache either.
func (r pageReader) entryCacheFor(id string, cache *entryCache) *entryCache {
	if r.coldReader(id).coldID == id {
		return nil
	}
	return cache
}

type coldInboxBody struct{ Held, Claimed, Drained []wsinbox.Record }
