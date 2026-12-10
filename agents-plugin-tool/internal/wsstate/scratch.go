package wsstate

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// scratch.go is the session-shared scratchpad layout under
// <cacheRoot>/scratch/<root-reply-id>/ (ticket
// 261210-feat-session-shared-scratchpad-dir): its path helpers, the
// process-level occupancy tracker that the daemon's file tools and its
// background GC (gc_scratch.go) share, and its bounds.
//
// Nothing here touches the filesystem: the directories are created lazily by
// the first ws/fs.write or ws/fs.edit into them, and only the background GC
// walks them.

const (
	// ScratchDirName names the scratchpad area under the cache root, a
	// sibling of proj/ and dashboard/.
	ScratchDirName = "scratch"
	// ScratchAgentsDirName names the per-agent folders under one session's
	// scratchpad: <cacheRoot>/scratch/<root-reply-id>/agents/<reply-id>/.
	ScratchAgentsDirName = "agents"
	// ScratchIdleTTL is how long an inactive session's scratchpad is kept
	// after its newest entry was modified.
	ScratchIdleTTL = 7 * 24 * time.Hour
	// ScratchWarnBytes is the occupancy above which a compaction restore
	// warns about one session's scratchpad.
	ScratchWarnBytes int64 = 1 << 30
)

// scratchSegment is the accepted shape of a <root-reply-id> or
// <child-reply-id> path segment: the daemon's reply-id alphabet
// (wsdashboard.ValidReplyID), never a session key.
var scratchSegment = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// ValidScratchSegment reports whether id is usable as one scratchpad path
// segment: non-empty lowercase alphanumerics, at most 64 bytes, so it can
// hold no separator, no "..", and no volume or drive syntax.
func ValidScratchSegment(id string) bool { return scratchSegment.MatchString(id) }

// ScratchRootDir is <cacheRoot>/scratch.
func ScratchRootDir(cacheRoot string) string {
	return filepath.Join(cacheRoot, ScratchDirName)
}

// SessionScratchDir is <cacheRoot>/scratch/<rootReplyID>, the scratchpad a
// session tree shares. rootReplyID must be a valid segment.
func SessionScratchDir(cacheRoot, rootReplyID string) (string, error) {
	if !ValidScratchSegment(rootReplyID) {
		return "", fmt.Errorf("invalid scratchpad root reply-id %q", rootReplyID)
	}
	return filepath.Join(ScratchRootDir(cacheRoot), rootReplyID), nil
}

// ChildScratchDir is <cacheRoot>/scratch/<rootReplyID>/agents/<childReplyID>,
// the one folder a read-only member of the tree may write.
func ChildScratchDir(cacheRoot, rootReplyID, childReplyID string) (string, error) {
	session, err := SessionScratchDir(cacheRoot, rootReplyID)
	if err != nil {
		return "", err
	}
	if !ValidScratchSegment(childReplyID) {
		return "", fmt.Errorf("invalid scratchpad child reply-id %q", childReplyID)
	}
	return filepath.Join(session, ScratchAgentsDirName, childReplyID), nil
}

// ScratchRootReplyIDOf returns the <root-reply-id> segment of path when path
// lies strictly inside ScratchRootDir(cacheRoot)/<root-reply-id>/, compared
// lexically (case-insensitively on Windows). It touches no file.
func ScratchRootReplyIDOf(cacheRoot, path string) (string, bool) {
	if cacheRoot == "" || path == "" {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(ScratchRootDir(cacheRoot)), filepath.Clean(path))
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	if !ValidScratchSegment(first) {
		return "", false
	}
	return first, true
}

// scratchOccupancy is the process-level, memory-only byte count of each
// session scratchpad, keyed by root reply-id. The background GC sets exact
// totals; the daemon's file tools add each write's net byte delta between
// sweeps. Readers never touch the filesystem.
var scratchOccupancy struct {
	mu    sync.Mutex
	bytes map[string]int64
}

// ScratchOccupancy returns the cached byte count of rootReplyID's scratchpad;
// ok is false when nothing is cached for it.
func ScratchOccupancy(rootReplyID string) (bytes int64, ok bool) {
	scratchOccupancy.mu.Lock()
	defer scratchOccupancy.mu.Unlock()
	bytes, ok = scratchOccupancy.bytes[rootReplyID]
	return bytes, ok
}

// AddScratchOccupancy adds delta (negative for a shrinking write) to
// rootReplyID's cached count, clamped at zero. An invalid id is ignored.
func AddScratchOccupancy(rootReplyID string, delta int64) {
	if !ValidScratchSegment(rootReplyID) || delta == 0 {
		return
	}
	scratchOccupancy.mu.Lock()
	defer scratchOccupancy.mu.Unlock()
	if scratchOccupancy.bytes == nil {
		scratchOccupancy.bytes = map[string]int64{}
	}
	next := scratchOccupancy.bytes[rootReplyID] + delta
	if next < 0 {
		next = 0
	}
	scratchOccupancy.bytes[rootReplyID] = next
}

// SetScratchOccupancy replaces rootReplyID's cached count with an exact total
// (a GC sweep's measurement), clamped at zero. An invalid id is ignored.
func SetScratchOccupancy(rootReplyID string, bytes int64) {
	if !ValidScratchSegment(rootReplyID) {
		return
	}
	if bytes < 0 {
		bytes = 0
	}
	scratchOccupancy.mu.Lock()
	defer scratchOccupancy.mu.Unlock()
	if scratchOccupancy.bytes == nil {
		scratchOccupancy.bytes = map[string]int64{}
	}
	scratchOccupancy.bytes[rootReplyID] = bytes
}

// ForgetScratchOccupancy drops rootReplyID's cached count (its scratchpad was
// removed).
func ForgetScratchOccupancy(rootReplyID string) {
	scratchOccupancy.mu.Lock()
	defer scratchOccupancy.mu.Unlock()
	delete(scratchOccupancy.bytes, rootReplyID)
}
