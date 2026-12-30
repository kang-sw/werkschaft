package wsauditstore

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// segmentIdentity includes the source mtime, not just its sequence. An older
// writer may delete a RAW directory and start again at sequence one.
type segmentIdentity struct {
	dir  string
	seq  uint64
	seal int64
}

// retainedSegment describes physical representations; both may exist after a
// committed freeze whose RAW unlink failed. No decoded bodies or handles live
// here. rawSize is -1 for an archive discovered without opening its body.
type retainedSegment struct {
	id            segmentIdentity
	session       string
	rawSize       int64
	archiveSize   int64
	archiveName   string
	archiveCopies []archiveCopyInfo
	raw           bool
	sealed        bool
}

// directorySegmentIdentity omits the directory already owned by byDir's key.
type directorySegmentIdentity struct {
	seq  uint64
	seal int64
}

func (id segmentIdentity) inDirectory() directorySegmentIdentity {
	return directorySegmentIdentity{id.seq, id.seal}
}

type archiveCopyInfo struct {
	name string
	size int64
}

// segmentInventory has one writer. Readers copy metadata under mu and release
// it before opening files. Revision changes on representation/identity changes,
// not on every byte appended to the unsealed tail. candidateRevision is the
// writer-only subset of those changes that may create a retention candidate.
type segmentInventory struct {
	mu                sync.RWMutex
	entries           map[segmentIdentity]retainedSegment
	byDir             map[string]map[directorySegmentIdentity]struct{}
	raw               map[string]map[uint64]segmentIdentity
	revision          uint64
	candidateRevision uint64
	sessionRevisions  map[string]uint64
	rawBytes          int64
	floors            map[string]uint64
	sessionCandidates map[string]int
	candidateCount    int
}

func newSegmentInventory() *segmentInventory {
	return &segmentInventory{sessionRevisions: map[string]uint64{}, entries: map[segmentIdentity]retainedSegment{},
		byDir: map[string]map[directorySegmentIdentity]struct{}{}, raw: map[string]map[uint64]segmentIdentity{},
		floors: map[string]uint64{}, sessionCandidates: map[string]int{}}
}

// putEntry stores seg in entries and maintains the per-dir secondary index.
// Caller must hold i.mu.Lock().
func (i *segmentInventory) putEntry(seg retainedSegment) {
	// A singleton lives in archiveName/archiveSize without a second slice
	// allocation. Published projections restore its one-copy representation.
	if len(seg.archiveCopies) == 1 {
		seg.archiveName = seg.archiveCopies[0].name
		seg.archiveCopies = nil
	}
	if seg.raw {
		// freezeSegment reads RAW entries directly; its primary path stays
		// usable without a projection or changing that writer's contract.
		seg.archiveName = expandInventoryName(seg.id, seg.archiveName)
	} else {
		seg.archiveName = compactInventoryName(seg.id, seg.archiveName)
	}
	i.entries[seg.id] = seg
	ids := i.byDir[seg.id.dir]
	if ids == nil {
		ids = make(map[directorySegmentIdentity]struct{}, 4)
		i.byDir[seg.id.dir] = ids
	}
	ids[seg.id.inDirectory()] = struct{}{}
}

// deleteEntry removes id from entries and the per-dir secondary index.
// Caller must hold i.mu.Lock().
func (i *segmentInventory) deleteEntry(id segmentIdentity) {
	delete(i.entries, id)
	if ids := i.byDir[id.dir]; ids != nil {
		delete(ids, id.inDirectory())
		if len(ids) == 0 {
			delete(i.byDir, id.dir)
		}
	}
}

// maxRawSeq returns the highest RAW segment sequence for dir without allocating
// or scanning other sessions' entries.
func (i *segmentInventory) maxRawSeq(dir string) (uint64, bool) {
	i.mu.RLock()
	bySeq := i.raw[dir]
	var maxSeq uint64
	found := false
	for seq, id := range bySeq {
		if i.entries[id].raw && (!found || seq > maxSeq) {
			maxSeq = seq
			found = true
		}
	}
	i.mu.RUnlock()
	return maxSeq, found
}

// lookupRaw returns the live RAW entry for id if it still exists as RAW.
func (i *segmentInventory) lookupRaw(id segmentIdentity) (retainedSegment, bool) {
	i.mu.RLock()
	seg, ok := i.entries[id]
	i.mu.RUnlock()
	if !ok || !seg.raw {
		return retainedSegment{}, false
	}
	return inventoryProjection(seg), true
}

// lookupLive resolves the current inventory entry for seg (falling back to the
// live RAW identity for (dir, seq) if sealing replaced an unsealed tail's mtime)
// and clones archiveCopies so callers can iterate safely after releasing mu.
func (i *segmentInventory) lookupLive(seg retainedSegment) (retainedSegment, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	current, ok := i.entries[seg.id]
	if !ok && seg.raw {
		if id, ok2 := i.raw[seg.id.dir][seg.id.seq]; ok2 {
			current, ok = i.entries[id]
		}
	}
	if !ok {
		return retainedSegment{}, false
	}
	return inventoryProjection(current), true
}

func (i *segmentInventory) snapshot(dir string) ([]retainedSegment, uint64) {
	out, rev, _ := i.snapshotWithSessionRev(dir)
	return out, rev
}

func (i *segmentInventory) snapshotWithSessionRev(dir string) ([]retainedSegment, uint64, uint64) {
	i.mu.RLock()
	var out []retainedSegment
	var sessionRev uint64
	if dir == "" {
		out = make([]retainedSegment, 0, len(i.entries))
		for _, seg := range i.entries {
			out = append(out, inventoryProjection(seg))
		}
	} else {
		ids := i.byDir[dir]
		out = make([]retainedSegment, 0, len(ids))
		for local := range ids {
			seg := i.entries[segmentIdentity{dir, local.seq, local.seal}]
			out = append(out, inventoryProjection(seg))
		}
		sessionRev = i.sessionRevisions[dir]
	}
	rev := i.revision
	i.mu.RUnlock()
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a].id, out[b].id
		if x.seal != y.seal {
			return x.seal < y.seal
		}
		if x.dir != y.dir {
			return x.dir < y.dir
		}
		return x.seq < y.seq
	})
	return out, rev, sessionRev
}

// Canonical basenames are determined by identity plus the 16 unique bytes.
// Valid full names cannot be 16 bytes long, so length distinguishes the compact
// form without another per-entry field. Noncanonical seal spellings (including
// -0 and leading zeros) must retain their exact original name.
func compactInventoryName(id segmentIdentity, name string) string {
	if name == "" || len(name) == 16 {
		return name
	}
	prefix := fmt.Sprintf("seg-%016d-%d-", id.seq, id.seal)
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".jsonl.gz") {
		return name
	}
	unique := name[len(prefix) : len(name)-len(".jsonl.gz")]
	if len(unique) != 32 {
		return name
	}
	for _, c := range unique {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return name
		}
	}
	decoded, err := hex.DecodeString(unique)
	if err != nil {
		return name
	}
	return string(decoded)
}

func expandInventoryName(id segmentIdentity, name string) string {
	if len(name) == 16 {
		return archiveName(id, hex.EncodeToString([]byte(name)))
	}
	return name
}

// inventoryProjection owns its copy slice even for a singleton. Consumers may
// retain it across unlinks or later inventory updates, and always see full paths.
func inventoryProjection(seg retainedSegment) retainedSegment {
	seg.archiveName = expandInventoryName(seg.id, seg.archiveName)
	if len(seg.archiveCopies) == 0 {
		if seg.archiveName != "" {
			seg.archiveCopies = []archiveCopyInfo{{seg.archiveName, seg.archiveSize}}
		}
	} else {
		copies := make([]archiveCopyInfo, len(seg.archiveCopies))
		for n, copy := range seg.archiveCopies {
			copies[n] = archiveCopyInfo{expandInventoryName(seg.id, copy.name), copy.size}
		}
		seg.archiveCopies = copies
	}
	return seg
}

var archivePattern = regexp.MustCompile(`^seg-([0-9]{16})-(-?[0-9]+)-([0-9a-f]{32})\.jsonl\.gz$`)

const archiveTempPrefix = ".freeze-"

func parseArchive(dir, name string, size int64) (retainedSegment, bool) {
	m := archivePattern.FindStringSubmatch(name)
	if m == nil {
		return retainedSegment{}, false
	}
	seq, e1 := strconv.ParseUint(m[1], 10, 64)
	seal, e2 := strconv.ParseInt(m[2], 10, 64)
	if e1 != nil || e2 != nil || seq == 0 {
		return retainedSegment{}, false
	}
	return retainedSegment{id: segmentIdentity{dir, seq, seal}, rawSize: -1,
		archiveSize: size, archiveName: name, sealed: true}, true
}

func archiveName(id segmentIdentity, unique string) string {
	return fmt.Sprintf("seg-%016d-%d-%s.jsonl.gz", id.seq, id.seal, unique)
}

// archiveRoot resolves without touching disk; Open must not list another root.
// Reject nesting in either direction: an old removeAll(Root/session) must never
// be able to remove the only frozen copy.
func archiveRoot(root, archive string) (string, error) {
	if archive == "" {
		archive = filepath.Join(filepath.Dir(root), filepath.Base(root)+"-archive")
	}
	r, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	a, err := filepath.Abs(archive)
	if err != nil {
		return "", err
	}
	inside := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if inside(r, a) || inside(a, r) {
		return "", errors.New("wsauditstore: RAW and archive roots must be separate directories")
	}
	return archive, nil
}

// syncRaw applies a ring's bounded RAW metadata after a writer action. It never
// walks cold history or touches disk. Older archived generations are kept.
// Every change counts as a possible retention candidate.
func (i *segmentInventory) syncRaw(dir, session string, segs []segment) {
	i.syncRawFloor(dir, session, segs, math.MaxUint64)
}

// syncRawFloor is syncRaw for a writer that knows the session's protected
// window (Store.candidateFloor): below MaxUint64, removals and entries that
// are unsealed or sealed at or above floor cannot create a candidate.
func (i *segmentInventory) syncRawFloor(dir, session string, segs []segment, floor uint64) {
	all := floor == math.MaxUint64
	i.mu.Lock()
	defer i.mu.Unlock()
	i.floors[dir] = floor
	old := i.raw[dir]
	for _, id := range old {
		if seg := i.entries[id]; seg.raw {
			i.rawBytes -= seg.rawSize
		}
	}
	next := make(map[uint64]segmentIdentity, len(segs))
	for n, seg := range segs {
		seal := int64(0)
		if !seg.modified.IsZero() {
			seal = seg.modified.UnixNano()
		}
		id := segmentIdentity{dir, seg.seq, seal}
		next[seg.seq] = id
		entry := i.entries[id]
		sealed := n < len(segs)-1
		if !entry.raw {
			i.changedFor(dir, all || (sealed && seg.seq < floor))
		}
		entry.id, entry.session = id, session
		entry.raw, entry.rawSize, entry.sealed = true, seg.size, sealed
		i.rawBytes += seg.size
		i.putEntry(entry)
	}
	for seq, id := range old {
		if replacement, ok := next[seq]; ok && replacement == id {
			continue
		}
		entry := i.entries[id]
		if entry.raw {
			entry.raw = false
			i.changedFor(dir, all)
			if entry.archiveName == "" {
				i.deleteEntry(id)
			} else {
				i.putEntry(entry)
			}
		}
	}
	if len(next) == 0 {
		delete(i.raw, dir)
	} else {
		i.raw[dir] = next
	}
	i.recountCandidates(dir)
}

func (i *segmentInventory) addArchive(seg retainedSegment) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	entry := i.entries[seg.id]
	name := compactInventoryName(seg.id, seg.archiveName)
	if entry.archiveName == "" {
		if !entry.raw {
			entry = seg
		}
		entry.archiveName, entry.archiveSize = name, seg.archiveSize
		entry.archiveCopies = nil
	} else {
		primary := compactInventoryName(seg.id, entry.archiveName)
		if primary == name {
			return false
		}
		for _, copy := range entry.archiveCopies {
			if copy.name == name {
				return false
			}
		}
		// Never append into a slice shared with a previously stored value.
		if len(entry.archiveCopies) == 0 {
			entry.archiveCopies = []archiveCopyInfo{{primary, entry.archiveSize}, {name, seg.archiveSize}}
		} else {
			copies := make([]archiveCopyInfo, len(entry.archiveCopies)+1)
			copy(copies, entry.archiveCopies)
			copies[len(entry.archiveCopies)] = archiveCopyInfo{name, seg.archiveSize}
			entry.archiveCopies = copies
		}
		entry.archiveSize += seg.archiveSize
	}
	i.putEntry(entry)
	i.changed(seg.id.dir)
	return true
}

func (i *segmentInventory) removeSession(dir string) int64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	var bytes int64
	for local := range i.byDir[dir] {
		id := segmentIdentity{dir, local.seq, local.seal}
		seg := i.entries[id]
		bytes += seg.archiveSize
		if seg.raw {
			i.rawBytes -= seg.rawSize
		}
		delete(i.entries, id)
	}
	delete(i.byDir, dir)
	delete(i.raw, dir)
	i.candidateCount -= i.sessionCandidates[dir]
	delete(i.sessionCandidates, dir)
	delete(i.floors, dir)
	i.revision++
	i.candidateRevision++ // an explicit deletion rearms a stall
	i.sessionRevisions[dir]++
	return bytes
}

func (s *Store) alive(info *sessionInfo) bool {
	// The writer owns session identity. Callback code runs with neither
	// Store.mu nor info.mu held and must consult an in-memory registry only.
	return s.opts.IsAlive == nil || (info.session != "" && s.opts.IsAlive(info.session))
}

func (i *segmentInventory) rawSize() int64 {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.rawBytes
}

func protectedSegment(seg retainedSegment, info *sessionInfo, alive bool) bool {
	if !alive {
		return false
	}
	start, known := info.window()
	return !seg.sealed || !known || seg.id.seq >= start
}

func (seg retainedSegment) sealTime() time.Time { return time.Unix(0, seg.id.seal) }

// recountCandidates holds i.mu and counts a superset of freeze candidates:
// keepRAW <= max RAW seq, alive windows protect seq >= floor, and failed
// sessions have floor zero. Overcounts only cost a pass. Lifecycle pushes and
// dormancy deadline passes refresh floors before re-latching (decision 3629).
func (i *segmentInventory) recountCandidates(dir string) {
	floor, known := i.floors[dir]
	if !known {
		floor = math.MaxUint64
	}
	var maxSeq uint64
	for seq := range i.raw[dir] {
		maxSeq = max(maxSeq, seq)
	}
	n := 0
	for _, id := range i.raw[dir] {
		seg := i.entries[id]
		if seg.raw && seg.sealed && id.seq < floor && id.seq < maxSeq {
			n++
		}
	}
	i.candidateCount += n - i.sessionCandidates[dir]
	if n == 0 && len(i.raw[dir]) == 0 {
		delete(i.sessionCandidates, dir)
	} else {
		i.sessionCandidates[dir] = n
	}
}

func (i *segmentInventory) setCandidateFloor(dir string, floor uint64) {
	i.mu.Lock()
	defer i.mu.Unlock()
	current, known := i.floors[dir]
	if !known {
		current = math.MaxUint64
	}
	if current != floor {
		i.floors[dir] = floor
		i.recountCandidates(dir)
	}
}

func (i *segmentInventory) freezableCandidates() int {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.candidateCount
}
