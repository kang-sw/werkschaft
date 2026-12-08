package wslive

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// observedResweep bounds how long a load may trust the evidence
	// directory's own stat: past it, a rare recovery sweep checks records.
	// Records are write-once, so every legitimate add, prune or replacement
	// moves the directory mtime and is caught by the one-second validation
	// without this sweep; it only bounds an illegitimate in-place child edit.
	// A 5-minute bound cost every retained session slot a directory stat and
	// listing per 5 minutes (the file-access resweep wave) for no
	// legitimate gain.
	observedResweep = time.Hour
	// observedValidationInterval shares directory checks across concurrent loads.
	observedValidationInterval = time.Second
	// observedRacyWindow is how recent a directory mtime may be, relative to
	// the sweep that recorded it, and still be distrusted: an entry added on a
	// filesystem with coarse timestamps can keep the directory mtime equal.
	observedRacyWindow = 2 * time.Second
	// observedSessionCap bounds retained session slots. Past it the least
	// recently loaded session is evicted, so busy sessions stay warm; the
	// former whole-map wipe forced a cold full evidence read on every one.
	observedSessionCap = 256
)

// ObservedCache retains immutable evidence and derived model histories from
// legacy record files, then previous and active append-only NDJSON segments.
// Loads share validation for one second; Invalidate and Forget bypass it.
// Each segment gets one counted identity/size probe per validation. Growth
// tails from the last complete newline through a share-delete handle, while
// replacement, shrinkage or rotation rebuilds from both segments. Segment
// checks need no racy window. Late records or earlier duplicate winners
// rebuild the projection from retained records without another file read.
// While the legacy directory exists, its unchanged, settled stat is trusted;
// otherwise a listing reuses known names and reads only new ones. A full
// sweep checks listed metadata every observedResweep or when the directory
// stat is unusable, bounding in-place edits and name reuse. An absent legacy
// directory is checked only after observedResweep or Invalidate. The zero
// value is ready.
type ObservedCache struct {
	mu       sync.Mutex
	sessions map[string]*observedSlot
	tick     uint64 // Load counter for least-recently-used eviction; under mu
	opens    atomic.Int64
	// open, stat, readDir and now are instance-local test seams; set before
	// the first Load.
	open    func(string) (*os.File, error)
	stat    func(string) (os.FileInfo, error)
	readDir func(string) ([]os.DirEntry, error)
	now     func() time.Time
	// Segment seams use counted, share-delete operations by default.
	statPath    func(string) (wsstate.FileStamp, error)
	segmentOpen func(string) (*os.File, error)
	segmentRead func(io.Reader) ([]byte, error)
}

type observedSlot struct {
	used       uint64 // ObservedCache.tick at the last Load; under ObservedCache.mu
	mu         sync.Mutex
	loading    chan struct{} // one private sweep; warm readers never wait for it
	generation uint64        // invalidations during a sweep must not be lost
	read       observedRead
}

type observedRead struct {
	files    map[string]observedFile
	evidence *ObservedEvidence
	// winners records source/line precedence for normalized producer identities.
	// It is private to the slot, never part of a published view.
	winners       map[string]observedPosition
	segments      [2]observedSegment
	segmentsRead  bool
	legacyAbsent  bool
	legacyAt      time.Time
	legacyRecheck bool // invalidations, including ones racing publication
	// dirInfo is the evidence directory's stat taken before the last listing,
	// dirAt the clock reading before that stat, and sweptAt the clock reading
	// before the last full sweep.
	dirInfo        os.FileInfo
	dirAt, sweptAt time.Time
	checkedAt      time.Time // last directory validation, including failures
	checked        bool
}

// sweepDue reports that a load at clock now must stat every record.
func (s *observedRead) sweepDue(now time.Time) bool {
	d := now.Sub(s.sweptAt)
	return s.evidence == nil || s.dirInfo == nil || d < 0 || d >= observedResweep
}

// trusted reports that the slot's last listing still describes the directory
// now stat'ed as info at clock now.
func (s *observedRead) trusted(info os.FileInfo, now time.Time) bool {
	prev := s.dirInfo
	if s.sweepDue(now) || info == nil || !info.IsDir() || info.ModTime().IsZero() {
		return false
	}
	if !info.ModTime().Before(s.dirAt.Add(-observedRacyWindow)) {
		return false
	}
	// Not SameFileMetadata: it accepts regular files only, so no directory
	// was ever trusted and every validation listed.
	return wsstate.SameDirMetadata(prev, info)
}

// observedMidWriteWindow is how long an invalid record's mtime keeps it
// retryable; older invalid files (crash residue) are not re-read per load.
const observedMidWriteWindow = 5 * time.Second

func midWrite(f observedFile, now time.Time) bool {
	if f.valid || f.info == nil {
		return false
	}
	age := now.Sub(f.info.ModTime())
	return age < observedMidWriteWindow
}

type observedFile struct {
	info   os.FileInfo
	record ObservedRecord
	valid  bool
}

// ObservedEvidence is a shared read-only projection of retained observations.
// Its backing maps and histories are never mutated after publication.
type ObservedEvidence struct{ models map[string]*ObservedModel }

// Overlay adds this evidence without changing snapshot activity or borrowing
// another producer's evidence. The snapshot's newer live evidence still wins.
func (e *ObservedEvidence) Overlay(snap *Snapshot) {
	if e != nil && len(e.models) > 0 {
		overlayObserved(snap, e.models)
	}
}

// Load returns the prior immutable evidence while a warm refresh is in flight.
// Cold readers share the first sweep, without blocking invalidation.
// It reuses each unchanged record and extends immutable histories for new,
// chronologically trailing evidence. Deletions, replacements, earlier duplicate
// winners and late arrivals rebuild from retained records. Failure to list is
// retried at the next validation. All loads share validation for one second.
func (c *ObservedCache) Load(dir string) *ObservedEvidence {
	if c == nil {
		records, _ := ReadObserved(dir)
		st := NewState("")
		st.SeedObserved(records)
		return &ObservedEvidence{models: st.observed}
	}
	c.mu.Lock()
	slot := c.sessions[dir]
	if slot == nil {
		if c.sessions == nil {
			c.sessions = map[string]*observedSlot{}
		}
		if len(c.sessions) >= observedSessionCap {
			c.evictOldestLocked()
		}
		slot = &observedSlot{}
		c.sessions[dir] = slot
	}
	c.tick++
	slot.used = c.tick
	c.mu.Unlock()
	shared := slot
	clock := time.Now
	if c.now != nil {
		clock = c.now
	}
	var work observedRead
	var generation uint64
	for {
		shared.mu.Lock()
		if shared.loading != nil {
			if shared.read.evidence != nil {
				evidence := shared.read.evidence
				shared.mu.Unlock()
				return evidence
			}
			// Only cold readers wait for the first usable projection. No
			// mutex is held, so Invalidate and Forget still return at once.
			done := shared.loading
			shared.mu.Unlock()
			<-done
			continue
		}
		now := clock()
		if elapsed := now.Sub(shared.read.checkedAt); shared.read.checked && elapsed >= 0 && elapsed < observedValidationInterval {
			evidence := shared.read.evidence
			shared.mu.Unlock()
			return evidence
		}
		work, generation = shared.read, shared.generation
		shared.loading = make(chan struct{})
		shared.mu.Unlock()
		break
	}
	// All filesystem work and projection building happen on a private copy.
	// Only publication takes the slot lock; a slow AV scan cannot stall the
	// index's invalidation or queue every warm render behind this sweep.
	work.winners = maps.Clone(work.winners)
	slotRead := &work
	defer func() {
		shared.mu.Lock()
		if shared.generation != generation {
			work.checked = false
			work.legacyRecheck = true
		}
		shared.read = work
		close(shared.loading)
		shared.loading = nil
		shared.mu.Unlock()
	}()
	return c.loadObserved(dir, slotRead, clock())
}

func (c *ObservedCache) loadObserved(dir string, slot *observedRead, now time.Time) *ObservedEvidence {
	slot.checkedAt, slot.checked = now, true
	if err := c.loadSegments(dir, slot); err != nil {
		slot.checked = false
		return slot.evidence
	}
	return c.loadLegacy(dir, slot, now)
}

func (c *ObservedCache) loadLegacy(dir string, slot *observedRead, now time.Time) *ObservedEvidence {
	if elapsed := now.Sub(slot.legacyAt); slot.legacyAbsent && !slot.legacyRecheck && elapsed >= 0 && elapsed < observedResweep {
		return slot.evidence
	}
	slot.legacyRecheck = false
	stat := c.stat
	if stat == nil {
		stat = wsstate.Stat
	}
	evidenceDir := filepath.Join(dir, ObservedDirName)
	dirInfo, dirErr := stat(evidenceDir)
	if errors.Is(dirErr, os.ErrNotExist) {
		slot.missingLegacy(now)
		return slot.evidence
	}
	slot.legacyAbsent = false
	if dirErr == nil && slot.trusted(dirInfo, now) {
		return slot.evidence
	}
	readDir := c.readDir
	if readDir == nil {
		readDir = wsstate.ReadDir
	}
	entries, err := readDir(evidenceDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			slot.missingLegacy(now)
		} else {
			// Preserve both legacy records and segment evidence on a failed
			// listing; the next validation must try again.
			slot.dirInfo = nil
			slot.checked = false
		}
		return slot.evidence
	}
	full := slot.sweepDue(now) || dirErr != nil
	// An unusable directory stat leaves nothing to trust: every load sweeps.
	slot.dirInfo, slot.dirAt = nil, now
	if dirErr == nil {
		slot.dirInfo = dirInfo
	}
	if full {
		slot.sweptAt = now
	}
	files := make(map[string]observedFile, len(entries))
	changed := slot.evidence == nil
	appendOnly := slot.evidence != nil
	var added []string
	// unread is a listed record that could not be stat'ed or read: the
	// directory is not trusted until a later listing reads it.
	unread := false
	cleaner := NewState("")
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		// An invalid record this fresh may be another process mid-write
		// (AppendObserved creates, then writes): it is re-checked and keeps
		// the directory untrusted until it settles or ages out.
		if prev, ok := slot.files[entry.Name()]; ok && !full && !midWrite(prev, now) {
			files[entry.Name()] = prev
			continue
		}
		path := filepath.Join(evidenceDir, entry.Name())
		info, err := observedEntryInfo(entry, path, stat)
		if err != nil {
			changed = true
			appendOnly = false
			unread = true
			continue
		}
		prev, ok := slot.files[entry.Name()]
		if ok && wsstate.SameFileMetadata(prev.info, info) {
			files[entry.Name()] = prev
			if midWrite(prev, now) {
				unread = true
			}
			continue
		}
		changed = true
		if ok {
			appendOnly = false
		} else {
			added = append(added, entry.Name())
		}
		open := c.open
		if open == nil {
			open = wsstate.Open
		}
		c.opens.Add(1)
		r, valid, err := readObservedRecord(path, open)
		if err == nil {
			if valid {
				o := cleaner.cleanObservation(&r.ModelObservation)
				valid = o != nil && (r.AgentID == "" || agentIDPattern.MatchString(r.AgentID))
				if valid {
					r.ModelObservation = *o
				}
			}
			f := observedFile{info: info, record: r, valid: valid}
			files[entry.Name()] = f
			if midWrite(f, now) {
				unread = true
			}
		} else {
			unread = true
		}
	}
	if unread {
		// Retried at every validation, as before directory trust worked; an
		// unchanged directory would otherwise hide it until the re-sweep.
		slot.dirInfo = nil
	}
	if len(files) != len(slot.files) {
		changed = true
	}
	// A deletion can accompany additions without changing the file count.
	if appendOnly {
		for name := range slot.files {
			if _, ok := files[name]; !ok {
				appendOnly = false
				break
			}
		}
	}
	if changed {
		var additions []positionedObservation
		for _, name := range added {
			if f := files[name]; f.valid {
				additions = append(additions, positionedObservation{f.record, observedPosition{name: name}})
			}
		}
		slot.files = files
		if !appendOnly || !slot.extend(additions) {
			slot.rebuild()
		}
	}
	return slot.evidence
}

// observedEntryInfo is a record's metadata for intake and sweeps. A regular
// entry's listing already carries it: free on Windows (the directory query
// returns size, times and attributes), one uncounted lstat elsewhere, never a
// path open. Under on-access antivirus a per-record path stat cost every full
// sweep one scanned open per record (the 5-minute resweep wave). The listing
// precedes the read just as the stat did, so a write landing in between is
// kept under the older metadata and reread at the next sweep. Any other entry
// (a symlink) is stat'ed, following it as before.
func observedEntryInfo(entry os.DirEntry, path string, stat func(string) (os.FileInfo, error)) (os.FileInfo, error) {
	if entry.Type().IsRegular() {
		return entry.Info()
	}
	return stat(path)
}

// extend handles the ordinary append path without revalidating or sorting the
// retained records. Nothing published is modified: touched models own new
// histories, and untouched producers keep their existing immutable projections.
// Less common changes fall back to the canonical retained-record rebuild.
func (s *observedRead) extend(added []positionedObservation) bool {
	var additions []ObservedRecord
	winners := make(map[string]observedPosition, len(added))
	for _, addition := range added { // canonical source order
		r, at := addition.record, addition.at
		key := observationKey(r)
		if prev, ok := s.winners[key]; ok {
			if at.before(prev) {
				return false
			}
			continue
		}
		if _, ok := winners[key]; ok {
			continue
		}
		if model := s.evidence.models[r.AgentID]; model != nil {
			last := ObservedRecord{AgentID: r.AgentID, ModelObservation: model.Current}
			if r.At < last.At || (r.At == last.At && key < observationKey(last)) {
				return false
			}
		}
		winners[key] = at
		additions = append(additions, r)
	}
	if len(additions) == 0 {
		return true
	}
	sort.Slice(additions, func(i, j int) bool {
		if additions[i].At != additions[j].At {
			return additions[i].At < additions[j].At
		}
		return observationKey(additions[i]) < observationKey(additions[j])
	})
	models := make(map[string]*ObservedModel, len(s.evidence.models)+1)
	for id, model := range s.evidence.models {
		models[id] = model
	}
	touched := map[string]bool{}
	for _, r := range additions {
		model := models[r.AgentID]
		if !touched[r.AgentID] {
			if model == nil {
				model = &ObservedModel{}
			} else {
				model = model.clone()
			}
			models[r.AgentID], touched[r.AgentID] = model, true
		}
		if model.Current.Model != r.Model {
			model.History = append(model.History, ModelChange{Previous: model.Current.Model, Model: r.Model, At: r.At, Source: r.Source})
		}
		model.Current = r.ModelObservation
	}
	for key, name := range winners {
		s.winners[key] = name
	}
	s.evidence = &ObservedEvidence{models: models}
	return true
}

// evictOldestLocked drops the least recently loaded session slot. A reader
// still holding the evicted slot finishes on it; the next Load starts cold.
// The scan is linear over at most observedSessionCap slots, which is noise
// beside the evidence read it saves. Caller holds c.mu.
func (c *ObservedCache) evictOldestLocked() {
	oldest, oldestUsed, found := "", uint64(0), false
	for dir, slot := range c.sessions {
		if !found || slot.used < oldestUsed {
			oldest, oldestUsed, found = dir, slot.used, true
		}
	}
	delete(c.sessions, oldest)
}

// Invalidate expires directory validation after a change signal while retaining
// decoded records and immutable histories for reuse by the next load.
func (c *ObservedCache) Invalidate(dir string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	slot := c.sessions[dir]
	c.mu.Unlock()
	if slot != nil {
		slot.mu.Lock()
		slot.read.checked = false
		slot.read.legacyRecheck = true
		slot.generation++
		slot.mu.Unlock()
	}
}

// Forget drops session-local evidence when it leaves the dashboard index.
func (c *ObservedCache) Forget(dir string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.sessions, dir)
	c.mu.Unlock()
}

// Opens reports record-file and segment open attempts, excluding listings and stats.
func (c *ObservedCache) Opens() int64 {
	if c == nil {
		return 0
	}
	return c.opens.Load()
}
