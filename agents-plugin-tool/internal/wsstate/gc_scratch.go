package wsstate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ScratchGCOptions tunes the background scratch sweep.
type ScratchGCOptions struct {
	Now           func() time.Time
	Grace         time.Duration             // <=0 uses GCGrace.
	TTL           time.Duration             // <=0 uses ScratchIdleTTL.
	Live          func(replyID string) bool // nil means nothing live.
	LiveUncertain bool                      // An incomplete live set forbids deletion.
	Stop          func() bool
}

// ScratchGCResult counts removed scratch entries and their measured bytes.
type ScratchGCResult struct {
	Entries int
	Bytes   int64
}

// GCScratch measures opaque scratch files (storage type 5) off the interactive
// path. A concurrent write delta between measurement and SetScratchOccupancy
// may be overwritten until the next sweep or write delta.
func GCScratch(cacheRoot string, opts ScratchGCOptions) ScratchGCResult {
	var res GCResult
	if _, err := os.Lstat(ScratchRootDir(cacheRoot)); errors.Is(err, fs.ErrNotExist) {
		// No scratch area: every cached occupancy is stale.
		scratchOccupancy.mu.Lock()
		clear(scratchOccupancy.bytes)
		scratchOccupancy.mu.Unlock()
		return ScratchGCResult{}
	}
	if !scratchRootOrdinary(cacheRoot) {
		return ScratchGCResult{}
	}
	entries, err := os.ReadDir(ScratchRootDir(cacheRoot))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ScratchGCResult{}
	}
	seen := make(map[string]bool, len(entries))
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Grace <= 0 {
		opts.Grace = GCGrace
	}
	if opts.TTL <= 0 {
		opts.TTL = ScratchIdleTTL
	}
	now := opts.Now()
	stopped := func() bool { return opts.Stop != nil && opts.Stop() }
	for _, entry := range entries {
		if stopped() {
			return ScratchGCResult{res.Entries, res.Bytes}
		}
		id := entry.Name()
		seen[id] = true
		if !ValidScratchSegment(id) {
			continue
		}
		path := filepath.Join(ScratchRootDir(cacheRoot), id)
		item, ok := measureEntry(path, opts.Stop)
		if !ok {
			continue
		}
		protected := opts.Live != nil && opts.Live(id)
		// Never resolve agents through a top-level link or through an agents link.
		info, statErr := os.Lstat(path)
		if statErr != nil {
			continue
		}
		if info.IsDir() && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			agents := filepath.Join(path, ScratchAgentsDirName)
			ai, ae := os.Lstat(agents)
			if ae != nil && !errors.Is(ae, fs.ErrNotExist) {
				protected = true
			}
			if ae == nil && ai.IsDir() && ai.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
				children, readErr := os.ReadDir(agents)
				if readErr != nil {
					protected = true
				}
				for _, child := range children {
					if ValidScratchSegment(child.Name()) && opts.Live != nil && opts.Live(child.Name()) {
						protected = true
					}
				}
			}
		}
		if stopped() {
			return ScratchGCResult{res.Entries, res.Bytes}
		}
		age := now.Sub(item.mod)
		// Recheck the boundary after callbacks and measurement, immediately
		// before a deletion can resolve a path through it.
		if !scratchRootOrdinary(cacheRoot) {
			return ScratchGCResult{res.Entries, res.Bytes}
		}
		// RemoveAll unlinks symlinks; on Windows Go treats junctions as
		// ModeIrregular and removes the reparse point without traversing it.
		if !opts.LiveUncertain && !protected && age > opts.TTL && age > opts.Grace && removeItem(item, &res) {
			ForgetScratchOccupancy(id)
		} else {
			SetScratchOccupancy(id, item.size)
		}
	}
	if stopped() {
		return ScratchGCResult{res.Entries, res.Bytes}
	}
	scratchOccupancy.mu.Lock()
	for id := range scratchOccupancy.bytes {
		if !seen[id] {
			delete(scratchOccupancy.bytes, id)
		}
	}
	scratchOccupancy.mu.Unlock()
	return ScratchGCResult{res.Entries, res.Bytes}
}

func scratchRootOrdinary(cacheRoot string) bool {
	info, err := os.Lstat(ScratchRootDir(cacheRoot))
	return err == nil && info.IsDir() && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 && !scratchReparsePoint(info)
}
