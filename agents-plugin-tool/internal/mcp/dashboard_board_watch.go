package mcp

import (
	"path/filepath"
	"slices"

	"github.com/kang-sw/devenv/internal/wsdoc"
)

type boardWatchCandidate struct {
	paths []string
	stamp string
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
		candidates = append(candidates, boardWatchCandidate{paths: withTickets})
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
