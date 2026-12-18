package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
)

// archiveRepairBeforePutHook runs inside repairStep under a.mu immediately
// before PutArchiveRepairSeq so tests can exercise concurrent fallback readers.
// It is nil in production.
var archiveRepairBeforePutHook atomic.Pointer[func()]

// repairStep is never periodic. The durable pending flag is set only by an
// unresolved point probe. One bounded bucket batch commits rows and cursor.
func (a *sessionArchive) repairStep(ctx context.Context) error {
	state, err := a.meta.ArchiveRepairState(ctx)
	if err != nil || !state.Pending {
		return err
	}
	root := filepath.Join(a.dir, sessionsArchiveDirName)
	list := a.repairReadDir
	if list == nil {
		list = os.ReadDir
	}
	buckets := a.repairBuckets
	if buckets == nil {
		buckets, err = list(root)
	}
	if errors.Is(err, os.ErrNotExist) {
		a.repairBuckets = nil
		return a.meta.PutArchiveRepair(ctx, wsmeta.ArchiveRepair{}, nil)
	}
	if err != nil {
		return err
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Name() > buckets[j].Name() })
	a.repairBuckets = buckets
	for _, bucket := range buckets {
		name := bucket.Name()
		if !bucket.IsDir() || !validArchiveBucket(name) || state.Bucket != "" && name > state.Bucket {
			continue
		}
		entries, err := list(filepath.Join(root, name))
		if err != nil {
			return err
		}
		var batch []os.DirEntry
		for _, e := range entries {
			if e.IsDir() && ValidReplyID(e.Name()) && (name != state.Bucket || e.Name() > state.Entry) {
				batch = append(batch, e)
				if len(batch) == 64 {
					break
				}
			}
		}
		ids := make([]string, 0, len(batch))
		for _, e := range batch {
			ids = append(ids, e.Name())
		}
		existing, err := a.meta.CatalogGet(ctx, ids)
		if err != nil {
			return err
		}
		marked, err := a.meta.ExpiryMarked(ctx, ids)
		if err != nil {
			return err
		}
		var rows []wsmeta.CatalogRow
		for _, e := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			id := e.Name()
			if _, expiring := marked[id]; expiring {
				continue
			}
			row, ok := existing[id]
			if ok && row.Location != wsmeta.ArchiveMissing {
				continue
			}
			if !ok {
				raw, err := os.ReadFile(filepath.Join(root, name, id, registrationFileName))
				var reg Registration
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				if len(raw) > 0 {
					if err = json.Unmarshal(raw, &reg); err != nil {
						continue
					}
				}
				reg.ReplyID = id
				st, err := e.Info()
				if err != nil {
					return err
				}
				f := archiveFacts{Session: Session{Registration: reg}, DirMtime: st.ModTime()}
				row = archiveCatalogRow(f, a.now())
			}
			row.Location = wsmeta.ArchiveArchived
			row.BucketDate = name
			rows = append(rows, row)
		}
		state.Bucket = name
		if len(batch) == 64 {
			state.Entry = batch[len(batch)-1].Name()
		} else {
			state.Entry = "\xff"
		}
		// The location lock protects resolver caches, but never spans a scan/pass.
		// registrationFallback bypasses a.mu, so pre-write invalidation can allow
		// stale catalog repopulation; invalidate after PutArchiveRepairSeq even on error.
		a.mu.Lock()
		if hook := archiveRepairBeforePutHook.Load(); hook != nil && *hook != nil {
			(*hook)()
		}
		seq, err := a.meta.PutArchiveRepairSeq(ctx, state, rows)
		for _, r := range rows {
			a.invalidate(r.ReplyID)
		}
		a.mu.Unlock()
		if err != nil {
			return err
		}
		repairIDs := make([]string, 0, len(rows))
		for _, r := range rows {
			repairIDs = append(repairIDs, r.ReplyID)
		}
		a.noteCatalogWrite(repairIDs...)
		if seq > 0 {
			a.raiseSeqHigh(seq)
		}
		if len(batch) == 64 {
			a.notifyArchive("")
			return a.yieldBatch(ctx)
		}
		// Next invocation advances to the next older bucket.
		for _, b := range buckets {
			if b.IsDir() && validArchiveBucket(b.Name()) && b.Name() < name {
				state.Bucket = b.Name()
				state.Entry = ""
				if err := a.meta.PutArchiveRepair(ctx, state, nil); err != nil {
					return err
				}
				a.notifyArchive("")
				return a.yieldBatch(ctx)
			}
		}
		a.repairBuckets = nil
		return a.meta.PutArchiveRepair(ctx, wsmeta.ArchiveRepair{}, nil)
	}
	a.repairBuckets = nil
	return a.meta.PutArchiveRepair(ctx, wsmeta.ArchiveRepair{}, nil)
}
