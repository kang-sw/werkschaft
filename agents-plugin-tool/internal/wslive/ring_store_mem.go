package wslive

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

var ringSegmentPattern = regexp.MustCompile(`^seg-([0-9]{16})\.jsonl$`)

func ringSegmentName(seq uint64) string {
	return fmt.Sprintf("seg-%016d.jsonl", seq)
}

func parseRingSegmentSeq(name string) (uint64, bool) {
	m := ringSegmentPattern.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	seq, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil || seq == 0 {
		return 0, false
	}
	return seq, true
}

// ringSegmentLine is one JSONL record in a segment file.
type ringSegmentLine struct {
	Name  string    `json:"name"`
	Entry RingEntry `json:"entry"`
	// PrevMax, written on the first line of a rotated segment (seq > 1), is
	// the maximum entry Name across all earlier segments so unpinned disk
	// paging can stop early only when enough strictly newer entries are seen.
	// Optional and ignored by older binaries (T0).
	PrevMax string `json:"prevMax,omitempty"`
}

// ringSegmentNameOnly decodes only the entry name from a JSONL line so
// unpinned RingNames calls skip RingEntry body decoding.
type ringSegmentNameOnly struct {
	Name string `json:"name"`
}

type ringSegMeta struct {
	seq   uint64
	count int
}

const ringEncodeBufMaxCap = 256 << 10 // 256 KiB retention ceiling for ringMem.encodeBuf

type ringMem struct {
	mu          sync.Mutex
	dir         string
	refs        int
	loaded      bool
	closed      bool
	records     []RingRecord // newest <= RingHistoryCap, sorted ascending by Name
	segments    []ringSegMeta
	legacyNames []string            // legacy .json files seen on disk
	legacySet   map[string]struct{} // fast membership check for SyncExternalRing
	file        *os.File
	idle        appendIdleHandle
	encodeBuf   bytes.Buffer // reused segment JSONL encode buffer; dropped past ringEncodeBufMaxCap and on full close()
	segSeq      uint64
	segEntries  int
	segBytes    int64
	segMaxName  string // max entry Name across all segments <= segSeq
	tornTail    bool   // newest segment on disk has a torn trailing line not yet truncated
	forceRotate bool   // newest segment disappeared; rotate to segSeq+1 on next write
	gen         uint64
	ctx         *ctxAcc // breakdown accumulator this load seeded (ctxbreakdown.go)
}

var (
	ringPinsMu sync.Mutex
	ringPins   = map[string]*ringMem{} // normalized ring dir -> *ringMem

	ringObserversMu  sync.RWMutex
	ringObservers    = map[uint64]RingObserver{}
	ringObserverNext uint64
)

// RingObserver receives incremental ring additions and RingHistoryCap evictions
// after the ring write commits. Callbacks run outside the ring's mutex so
// downstream index writers never block conversation ring updates.
//
// The delivered added and evicted slices are read-only, exact-capacity
// (len == cap, clipped with [:len:len]) shared slices owned immutably across
// observers: observers may retain and pass them across goroutines without
// copying, and MUST NOT mutate elements.
type RingObserver func(dir string, added []RingRecord, evicted []string)

// RegisterRingObserver registers fn to receive added and evicted ring entries
// across pinned and unpinned writes and external ring syncs. The returned
// function unregisters fn and is idempotent.
func RegisterRingObserver(fn RingObserver) func() {
	if fn == nil {
		return func() {}
	}
	ringObserversMu.Lock()
	ringObserverNext++
	id := ringObserverNext
	ringObservers[id] = fn
	ringObserversMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			ringObserversMu.Lock()
			delete(ringObservers, id)
			ringObserversMu.Unlock()
		})
	}
}

func notifyRingObservers(dir string, added []RingRecord, evicted []string) {
	if len(added) == 0 && len(evicted) == 0 {
		return
	}
	ringObserversMu.RLock()
	if len(ringObservers) == 0 {
		ringObserversMu.RUnlock()
		return
	}
	fns := make([]RingObserver, 0, len(ringObservers))
	for _, fn := range ringObservers {
		fns = append(fns, fn)
	}
	ringObserversMu.RUnlock()

	cleanDir := filepath.Clean(dir)
	var addedCopy []RingRecord
	if len(added) > 0 {
		addedCopy = make([]RingRecord, len(added))
		copy(addedCopy, added)
		addedCopy = addedCopy[:len(added):len(added)]
	}
	var evictedCopy []string
	if len(evicted) > 0 {
		evictedCopy = make([]string, len(evicted))
		copy(evictedCopy, evicted)
		evictedCopy = evictedCopy[:len(evicted):len(evicted)]
	}
	for _, fn := range fns {
		fn(cleanDir, addedCopy, evictedCopy)
	}
}

func normPathKey(path string) string {
	clean := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

func pathUnderRoot(dir, root string) bool {
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if runtime.GOOS == "windows" {
		return len(dir) > len(prefix) && strings.EqualFold(dir[:len(prefix)], prefix)
	}
	return strings.HasPrefix(dir, prefix)
}

// PinRing pins the conversation ring at dir into daemon RAM and enables
// append-only JSONL segment writes for it while a HostedSlot owns the session.
// Active writers retain their handles; idle expiry releases only the handle.
// Calls are reference-counted per dir; the returned release is idempotent.
func PinRing(dir string) func() error {
	clean := filepath.Clean(dir)
	key := normPathKey(clean)
	ringPinsMu.Lock()
	rm := ringPins[key]
	if rm == nil {
		rm = &ringMem{dir: clean, legacySet: map[string]struct{}{}, idle: appendIdleHandle{queue: &liveAppendHandles}}
		ringPins[key] = rm
	}
	rm.refs++
	ringPinsMu.Unlock()

	var once sync.Once
	var err error
	return func() error {
		once.Do(func() {
			err = unpinInstance(key, rm)
		})
		return err
	}
}

func unpinInstance(key string, target *ringMem) error {
	ringPinsMu.Lock()
	rm := ringPins[key]
	if rm == nil || (target != nil && rm != target) {
		ringPinsMu.Unlock()
		return nil
	}
	rm.refs--
	if rm.refs > 0 {
		ringPinsMu.Unlock()
		return nil
	}
	delete(ringPins, key)
	ringPinsMu.Unlock()
	return rm.close()
}

// UnpinRing decrements the pin count for dir; when the last pin releases, it
// drops the RAM cache entry and closes any held segment file descriptor.
func UnpinRing(dir string) error {
	return unpinInstance(normPathKey(dir), nil)
}

// UnpinRingsUnder unpins every ring under sessionsRoot and closes all held
// segment file descriptors. Called on daemon shutdown before releasing the
// daemon instance lock.
func UnpinRingsUnder(sessionsRoot string) error {
	cleanRoot := filepath.Clean(sessionsRoot)
	var list []*ringMem
	ringPinsMu.Lock()
	for key, rm := range ringPins {
		if pathUnderRoot(rm.dir, cleanRoot) {
			delete(ringPins, key)
			list = append(list, rm)
		}
	}
	ringPinsMu.Unlock()

	var errs []error
	for _, rm := range list {
		if err := rm.close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// DropRing forcibly evicts dir from the pinned RAM cache and closes any open
// segment file descriptor so directory removal succeeds on Windows.
func DropRing(dir string) {
	key := normPathKey(dir)
	ringPinsMu.Lock()
	rm := ringPins[key]
	delete(ringPins, key)
	ringPinsMu.Unlock()
	if rm != nil {
		_ = rm.close()
	}
}

// RingPinned reports whether dir currently has a pinned RAM ring cache entry.
func RingPinned(dir string) bool {
	return pinnedRing(dir) != nil
}

// pinnedRingCount returns the number of currently pinned ring directories (test seam).
func pinnedRingCount() int {
	ringPinsMu.Lock()
	defer ringPinsMu.Unlock()
	return len(ringPins)
}

func pinnedRing(dir string) *ringMem {
	key := normPathKey(dir)
	ringPinsMu.Lock()
	rm := ringPins[key]
	ringPinsMu.Unlock()
	return rm
}

func (rm *ringMem) close() error {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.closed = true
	rm.encodeBuf = bytes.Buffer{}
	dropCtxBreakdown(rm.dir, rm.ctx)
	return rm.closeAppendLocked()
}
