// Inbox name listings, listing cache, and entry reads.
package wsinbox

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// filterNames keeps the names whose entry reads and satisfies keep; an entry
// that cannot be read (a claim took it meanwhile, or it does not parse) is
// dropped.
func filterNames(dir string, names []string, keep func(Entry) bool) []string {
	out := names[:0:0]
	for _, name := range names {
		if e, err := readEntry(filepath.Join(dir, name)); err == nil && keep(e) {
			out = append(out, name)
		}
	}
	return out
}

// entryNames lists dir's entry file names, oldest first.
func entryNames(dir string) ([]string, error) {
	des, err := wsstate.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(des))
	for _, de := range des {
		if !de.IsDir() && entryNamePattern.MatchString(de.Name()) {
			names = append(names, de.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Names returns the held entry names at dir, interrupt entries included,
// oldest first; a missing directory holds none. An entry file is never rewritten, so the names alone
// tell whether the inbox changed.
//
// Readers poll unchanged inboxes many times a second, so the last listing of
// a directory is reused while nothing can have changed it: no inbox write
// in this process since (namesGen and the directory generation), and a stat showing the directory's
// modification time unchanged, which catches a writer in another process.
// A listing is kept only when that time was already namesTrustAge old at the
// stat: a change in the same timestamp tick could keep the time and hide a
// message, and later changes stamp a later time.
//
// Authoritative callers always stat dir (maxAge == 0). Daemon polling sites
// backed by /nudge invalidation may opt into NamesWithin / DrainedNamesWithin.
func Names(dir string) ([]string, error) {
	return NamesWithin(dir, 0)
}

// NamesWithin is Names with an opt-in fallback revalidation window maxAge.
// When maxAge > 0, a cached listing (including a cached absence) from the
// current in-process write generation and per-dir invalidation generation is
// returned without statting dir until maxAge elapses or InvalidateNames / an
// in-process inbox write invalidates it. When maxAge <= 0, dir is always
// statted (the authoritative Names behavior).
func NamesWithin(dir string, maxAge time.Duration) ([]string, error) {
	dir = filepath.Clean(dir)
	now := currentNamesTime()
	gen, dirGen, l, hasCached := lookupNamesCache(dir)
	if maxAge > 0 && hasCached && l.gen == gen && l.dirGen == dirGen {
		if elapsed := now.Sub(l.checkedAt); elapsed >= 0 && elapsed < maxAge {
			if l.missing {
				return nil, nil
			}
			return slices.Clone(l.names), nil
		}
	}
	info, err := wsstate.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		storeNames(dir, namesListing{
			gen:       gen,
			dirGen:    dirGen,
			checkedAt: now,
			missing:   true,
		})
		return nil, nil
	}
	if err == nil {
		if hasCached && l.gen == gen && l.dirGen == dirGen && l.modTrusted && !l.missing && l.mod.Equal(info.ModTime()) {
			l.checkedAt = now
			storeNames(dir, l)
			return slices.Clone(l.names), nil
		}
	}
	names, listErr := entryNames(dir)
	if errors.Is(listErr, fs.ErrNotExist) {
		storeNames(dir, namesListing{
			gen:       gen,
			dirGen:    dirGen,
			checkedAt: now,
			missing:   true,
		})
		return nil, nil
	}
	if listErr == nil && err == nil {
		storeNames(dir, namesListing{
			gen:        gen,
			dirGen:     dirGen,
			checkedAt:  now,
			mod:        info.ModTime(),
			modTrusted: info.ModTime().Before(now.Add(-namesTrustAge)),
			names:      slices.Clone(names),
		})
	}
	return names, listErr
}

// namesTrustAge exceeds every local filesystem's directory timestamp
// granularity, FAT's two seconds included.
const namesTrustAge = 3 * time.Second

// namesCacheMax bounds the reused listings; past it they are all dropped.
const namesCacheMax = 4096

// namesNow is a package-level clock test seam; nil uses time.Now.
var namesNow = time.Now

func currentNamesTime() time.Time {
	if namesNow != nil {
		return namesNow()
	}
	return time.Now()
}

// namesGen fences global invalidations and cache resets. Individual writes
// invalidate their affected directories through InvalidateNames.
var namesGen atomic.Uint64

func bumpNames() { namesGen.Add(1) }

// Revision returns the memory-only write/invalidation fence for a directory.
// Derived daemon views can reuse parsed records until this fence changes.
func Revision(dir string) [4]uint64 {
	namesCache.Lock()
	defer namesCache.Unlock()
	return [4]uint64{namesGen.Load(),
		namesCache.dirGen[filepath.Clean(dir)],
		namesCache.dirGen[filepath.Clean(DrainedDir(dir))],
		namesCache.dirGen[filepath.Clean(claimDir(dir))]}
}

// InvalidateNames expires cached directory listings so the next NamesWithin or
// DrainedNamesWithin call stats disk immediately rather than waiting for its
// fallback window. With no dirs, every cached directory is invalidated; with
// one or more dirs, only those cleaned directory paths are invalidated. Any
// in-flight listing that started before invalidation is fenced out by its
// captured generation and will not repopulate stale data.
func InvalidateNames(dirs ...string) {
	if len(dirs) == 0 {
		bumpNames()
		return
	}
	namesCache.Lock()
	defer namesCache.Unlock()
	if len(namesCache.dirGen) >= namesCacheMax {
		namesCache.m = nil
		namesCache.dirGen = nil
		namesGen.Add(1)
		return
	}
	if namesCache.dirGen == nil {
		namesCache.dirGen = map[string]uint64{}
	}
	for _, dir := range dirs {
		clean := filepath.Clean(dir)
		namesCache.dirGen[clean]++
		delete(namesCache.m, clean)
	}
}

type namesListing struct {
	gen        uint64
	dirGen     uint64
	checkedAt  time.Time
	mod        time.Time
	modTrusted bool
	missing    bool
	names      []string
}

var namesCache struct {
	sync.Mutex
	m      map[string]namesListing
	dirGen map[string]uint64
}

func lookupNamesCache(dir string) (gen, dirGen uint64, l namesListing, ok bool) {
	namesCache.Lock()
	defer namesCache.Unlock()
	gen = namesGen.Load()
	dirGen = namesCache.dirGen[dir]
	l, ok = namesCache.m[dir]
	return gen, dirGen, l, ok
}

func storeNames(dir string, l namesListing) {
	namesCache.Lock()
	defer namesCache.Unlock()
	if namesGen.Load() != l.gen || namesCache.dirGen[dir] != l.dirGen {
		return
	}
	if namesCache.m == nil || len(namesCache.m) >= namesCacheMax {
		namesCache.m = map[string]namesListing{}
	}
	namesCache.m[dir] = l
}

// SteerNames returns the names of the held entries at dir marked for
// steering, oldest first; a missing directory holds none.
func SteerNames(dir string) ([]string, error) {
	names, err := Names(dir)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	return filterNames(dir, names, func(e Entry) bool { return e.Steer }), nil
}

// MessageNames returns the names of the held entries at dir that are
// messages, not interrupt entries, oldest first; a missing directory holds
// none.
func MessageNames(dir string) ([]string, error) {
	names, err := Names(dir)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	return filterNames(dir, names, func(e Entry) bool { return !e.Interrupt }), nil
}

// InterruptNames returns the names of the interrupt entries at dir, oldest
// first; a missing directory holds none.
func InterruptNames(dir string) ([]string, error) {
	names, err := Names(dir)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	return filterNames(dir, names, func(e Entry) bool { return e.Interrupt }), nil
}

// DrainedNames returns the drained record names of the inbox at dir, oldest
// first.
func DrainedNames(dir string) ([]string, error) { return Names(DrainedDir(dir)) }

// DrainedNamesWithin is DrainedNames with an opt-in fallback revalidation
// window maxAge (see NamesWithin).
func DrainedNamesWithin(dir string, maxAge time.Duration) ([]string, error) {
	return NamesWithin(DrainedDir(dir), maxAge)
}

// Held reads the held messages at dir in queue order (queueRecords);
// interrupt entries are left out. An entry that cannot be read (a claim took
// it meanwhile, or it does not parse) is skipped.
func Held(dir string) ([]Record, error) {
	records, _, err := HeldComplete(dir)
	return records, err
}

// HeldComplete is Held with a cache-fill completeness signal. A skipped
// unreadable entry makes complete false, while readable entries remain usable.
func HeldComplete(dir string) ([]Record, bool, error) {
	return HeldCompleteWithin(dir, 0)
}

// HeldCompleteWithin is HeldComplete with the opt-in listing revalidation
// window of NamesWithin. Entries are still read directly; delivery callers
// should use HeldComplete for authoritative external-write freshness.
func HeldCompleteWithin(dir string, maxAge time.Duration) ([]Record, bool, error) {
	records, complete, err := readAllCompleteWithin(dir, maxAge)
	if err != nil {
		return records, complete, err
	}
	return HeldRecords(records), complete, nil
}

// HeldRecords filters interrupt entries and orders stamp-ordered records into
// the steer and follow-up queues. It does not modify the input slice.
func HeldRecords(records []Record) []Record {
	out := make([]Record, 0, len(records))
	for _, r := range records {
		if !r.Entry.Interrupt {
			out = append(out, r)
		}
	}
	return queueRecords(out)
}

// Drained reads the drained records of the inbox at dir, oldest first.
func Drained(dir string) ([]Record, error) { return readAll(DrainedDir(dir)) }

// DrainedComplete is Drained with the same completeness signal as HeldComplete.
func DrainedComplete(dir string) ([]Record, bool, error) { return readAllComplete(DrainedDir(dir)) }

// DrainedCompleteWithin is DrainedComplete with the opt-in listing
// revalidation window of NamesWithin. Acknowledgement callers should use
// DrainedComplete to observe external deliveries immediately.
func DrainedCompleteWithin(dir string, maxAge time.Duration) ([]Record, bool, error) {
	return readAllCompleteWithin(DrainedDir(dir), maxAge)
}

// ReadDrained reads the one drained record name of the inbox at dir. A
// drained entry file is never rewritten, so a reader may keep a read record
// by its name.
func ReadDrained(dir, name string) (Record, error) {
	entry, err := readEntry(filepath.Join(DrainedDir(dir), name))
	if err != nil {
		return Record{}, err
	}
	return Record{Name: name, Entry: entry}, nil
}

// ReadHeld reads the one held entry name of the inbox at dir. A held entry
// file is never rewritten (Steer writes a fresh name), so a reader may keep
// what it read by its name.
func ReadHeld(dir, name string) (Entry, error) {
	return readEntry(filepath.Join(dir, name))
}

func readAll(dir string) ([]Record, error) {
	records, _, err := readAllComplete(dir)
	return records, err
}

func readAllComplete(dir string) ([]Record, bool, error) {
	return readAllCompleteWithin(dir, 0)
}

func readAllCompleteWithin(dir string, maxAge time.Duration) ([]Record, bool, error) {
	names, err := NamesWithin(dir, maxAge)
	if err != nil {
		return nil, false, err
	}
	complete := true
	out := make([]Record, 0, len(names))
	for _, name := range names {
		entry, err := readEntry(filepath.Join(dir, name))
		if err != nil {
			complete = false
			continue
		}
		out = append(out, Record{Name: name, Entry: entry})
	}
	return out, complete, nil
}
