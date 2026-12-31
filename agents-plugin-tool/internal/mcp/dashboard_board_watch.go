package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdoc"
)

type boardWatchCandidate struct {
	paths       []string
	stamp       string
	tickets     bool
	ticketStamp string
}

// canonicalBoardWatch never sorts or compacts a caller's backing slice: image
// lists and watches may belong to an immutable render retained by another read.
func canonicalBoardWatch(paths []string) []string {
	paths = slices.Clone(paths)
	slices.Sort(paths)
	return slices.Compact(paths)
}

// Served todo/agenda panels are memory-only, and ticket/mailbox panels are
// omitted. The remaining file dependencies are images (including offscreen
// topics) and, only if TicketStatus is invoked, every ticket status directory.
func boardWatchCandidates(root string, images []string) []boardWatchCandidate {
	images = canonicalBoardWatch(images)
	withTickets := slices.Clone(images)
	for _, dir := range wsdoc.TicketStatusDirs {
		withTickets = append(withTickets, filepath.Join(root, filepath.FromSlash(wsdoc.TicketsDir), dir))
	}
	withTickets = canonicalBoardWatch(withTickets)
	candidates := []boardWatchCandidate{{paths: images}}
	if !slices.Equal(images, withTickets) {
		candidates = append(candidates, boardWatchCandidate{paths: withTickets, tickets: true})
	} else {
		candidates[0].tickets = true
	}
	return candidates
}

func matchingBoardWatch(candidates []boardWatchCandidate, actual []string) (boardWatchCandidate, bool) {
	actual = canonicalBoardWatch(actual)
	for _, candidate := range candidates {
		if slices.Equal(candidate.paths, actual) {
			return candidate, true
		}
	}
	return boardWatchCandidate{}, false
}

// boardTicketStamp supplements the ordinary watch stamp, whose one-second
// coalescing is shared outside this source and cannot be invalidated by a nudge.
// Only status-directory metadata is read; ticket contents and listings remain
// covered by the ordinary watch stamp.
type boardTicketStamp struct {
	mu    sync.Mutex
	at    time.Time
	stamp string
}

func boardTicketDirectoryStamp(root string) string {
	h := sha256.New()
	for _, dir := range wsdoc.TicketStatusDirs {
		path := filepath.Join(root, filepath.FromSlash(wsdoc.TicketsDir), dir)
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintf(h, "%s\x00%d\x00%d\x00%d\x01", dir, info.ModTime().UnixNano(), info.Size(), info.Mode())
		} else {
			fmt.Fprintf(h, "%s\x00%v\x01", dir, err)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m *boardMemo) ticketDirectoryStamp(root string, read func(string) string) string {
	m.mu.Lock()
	slot := m.ticketStamps[root]
	if slot == nil {
		if m.ticketStamps == nil || len(m.ticketStamps) >= boardMemoMax {
			m.ticketStamps = map[string]*boardTicketStamp{}
		}
		slot = new(boardTicketStamp)
		m.ticketStamps[root] = slot
	}
	m.mu.Unlock()
	// A nudge detaches the slot instead of resetting it. A calculation already
	// in flight can finish for its reader, but cannot republish over the nudge.
	// No shared map lock is held during IO, and concurrent readers of one slot
	// share its calculation. The timestamp precedes the dependent reads too.
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.at.IsZero() || time.Since(slot.at) >= historyValidation {
		slot.at = time.Now()
		slot.stamp = read(root)
	}
	return slot.stamp
}

func (m *boardMemo) invalidateTicketDirectoryStamp(root string) {
	m.mu.Lock()
	delete(m.ticketStamps, root)
	m.mu.Unlock()
}
