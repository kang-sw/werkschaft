package wsdashboard

import (
	"context"
	"sync"
	"sync/atomic"
)

// regionSplit belongs to a publication, or consecutive publications with equal
// region bytes and hash. It retains only the region and its decomposition, never
// a predecessor, session reads, view, or request. The fixed four cells are
// released with their publications; there is no separate cache.
type regionSplit[T any] struct {
	html         string
	hash         string
	once         sync.Once
	value        *T
	build        func(string) *T
	computations atomic.Uint32
	done         atomic.Bool
}

func (s *regionSplit[T]) get(ctx context.Context, timing *ServerTiming, split func(string) *T) (*T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, nil
	}
	// Include cache lookup/wait time on hits as well as computation on misses.
	started := timing.Start()
	defer timing.End("split", started, "")
	s.once.Do(func() {
		// Complete a context-independent parse even if this viewer cancels.
		// Cancellation must never consume Once with a spurious nil result.
		if s.build != nil {
			s.value = s.build(s.html)
			s.build = nil
		} else {
			s.value = split(s.html)
		}
		s.computations.Add(1)
		s.done.Store(true)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.value, nil
}

// peek distinguishes pending from completed-unparseable without creating demand.
// Together with cell identity and computations it is a publication-local seam.
func (s *regionSplit[T]) peek() (*T, bool) {
	if s == nil || !s.done.Load() {
		return nil, false
	}
	return s.value, true
}

type sessionSplits struct {
	tree, entries, panels *regionSplit[keyedRows]
	board                 *regionSplit[boardTopics]
}

func reuseRegionSplit[T any](region renderedRegion, current, previous *regionSplit[T]) *regionSplit[T] {
	for _, cell := range []*regionSplit[T]{previous, current} {
		if cell != nil && cell.hash == region.Hash && cell.html == string(region.HTML) {
			return cell
		}
	}
	return &regionSplit[T]{html: string(region.HTML), hash: region.Hash}
}

// withSessionSplits prepares lazy cells before publication. Cache producers call
// it again with their predecessor so full and live reads share equal regions
// alike. Copies share cell pointers, not sync.Once values.
func (pr pageRender) withSessionSplits(previous pageRender) pageRender {
	if pr.regions == nil {
		return pr
	}
	current, prev := pr.splits, previous.splits
	if current == nil {
		current = &sessionSplits{}
	}
	if prev == nil {
		prev = &sessionSplits{}
	}
	next := &sessionSplits{}
	if r, ok := pr.regions[regionTree]; ok && pr.tree == nil {
		next.tree = reuseRegionSplit(r, current.tree, prev.tree)
	}
	if r, ok := pr.regions[regionEntries]; ok && pr.entries == nil {
		next.entries = reuseRegionSplit(r, current.entries, prev.entries)
	}
	if r, ok := pr.regions[regionPanels]; ok && pr.panels == nil {
		next.panels = reuseRegionSplit(r, current.panels, prev.panels)
	}
	if r, ok := pr.regions[regionBoard]; ok && pr.board == nil && pr.boardJSON == nil {
		next.board = reuseRegionSplit(r, current.board, prev.board)
	}
	pr.splits = next
	return pr
}

// withEntrySplit installs an optional lazy construction plan before publication.
// The plan captures only immutable entry fragments and shell inputs, never a
// page, view, reads, or request. It falls back to splitEntryRows when unsafe.
// Equal predecessor regions can still reuse their existing cell.
func (pr pageRender) withEntrySplit(build func(string) *keyedRows) pageRender {
	pr = pr.withSessionSplits(pageRender{})
	if pr.splits != nil && pr.splits.entries != nil {
		pr.splits.entries = &regionSplit[keyedRows]{
			html: pr.splits.entries.html, hash: pr.splits.entries.hash, build: build,
		}
	}
	return pr
}

// keyedRows preserves explicit fixture decompositions and the existing rail.
func (pr pageRender) keyedRows(ctx context.Context, name string, timing *ServerTiming) (*keyedRows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var value *keyedRows
	var cell *regionSplit[keyedRows]
	var split func(string) *keyedRows
	switch name {
	case regionRail:
		value = pr.rail
	case regionTree:
		value, split = pr.tree, splitTreeRows
		if pr.splits != nil {
			cell = pr.splits.tree
		}
	case regionEntries:
		value, split = pr.entries, splitEntryRows
		if pr.splits != nil {
			cell = pr.splits.entries
		}
	case regionPanels:
		value, split = pr.panels, splitPanelRows
		if pr.splits != nil {
			cell = pr.splits.panels
		}
	}
	if value != nil {
		return value, nil
	}
	return cell.get(ctx, timing, split)
}

func (pr pageRender) boardTopics(ctx context.Context, timing *ServerTiming) (*boardTopics, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pr.board != nil || pr.splits == nil {
		return pr.board, nil
	}
	return pr.splits.board.get(ctx, timing, splitBoardTopics)
}

// windowSplits materializes only window inputs on a local render copy. Call
// outside window/select timing spans so split remains an exclusive leaf.
func (pr pageRender) windowSplits(ctx context.Context, timing *ServerTiming) (pageRender, error) {
	var err error
	pr.entries, err = pr.keyedRows(ctx, regionEntries, timing)
	if err != nil {
		return pr, err
	}
	pr.board, err = pr.boardTopics(ctx, timing)
	return pr, err
}
