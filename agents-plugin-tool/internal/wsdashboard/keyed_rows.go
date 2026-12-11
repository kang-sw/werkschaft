package wsdashboard

import "slices"

// keyedRows is an immutable decomposition of a shared render. Region-specific
// splitters retain every byte in shell fragments and complete HTML-hashed rows.
// Only trees have parents; their shell contains private descendant slots.
type keyedRows struct {
	order   []string
	rows    map[string]keyedRow
	shell   []string
	parents []int
}

type keyedRow struct {
	Key  string `json:"key"`
	Hash string `json:"hash"`
	HTML string `json:"html"`
}

// keyedRowsEvent keeps the legacy {hash, order, rows} shape for row edits.
// With rowdelta=2, tree/entries membership or shell changes also carry shell
// only when it differs (one tree fragment; len(order)+1 entry fragments).
// Tree membership deltas always carry parents, including [] for an empty tree;
// a pointer distinguishes that empty topology from an omitted legacy field.
type keyedRowsEvent struct {
	Hash    string     `json:"hash"`
	Order   []string   `json:"order"`
	Rows    []keyedRow `json:"rows"`
	Shell   []string   `json:"shell,omitempty"`
	Parents *[]int     `json:"parents,omitempty"`
}

// Baselines belong to a connection, never the shared page. A successful full
// initializes even an unparseable region; only an explicit matching resume
// claim can skip the first full. resumed records skips in actual send order.
type keyedRowState struct {
	name        string
	previous    *keyedRows
	initialized bool
	delta2      bool
	resume      bool
	resumed     *[]string
}

// rowRegion pairs a connection's state with this render's immutable input.
// A nil state preserves legacy full-region delivery for that region.
type rowRegion struct {
	state *keyedRowState
	next  *keyedRows
}

func (s *keyedRowState) event(region renderedRegion, next *keyedRows) (string, any) {
	// Rail permits reordering under an unchanged shell. Tree/entries relax
	// legacy window and topology constraints only for rowdelta=2 connections.
	if next != nil && s.previous != nil {
		sameShell := slices.Equal(next.shell, s.previous.shell)
		legacy := sameShell && (s.name == regionRail ||
			(slices.Equal(next.order, s.previous.order) && slices.Equal(next.parents, s.previous.parents)))
		if !legacy && !(s.delta2 && (s.name == regionTree || s.name == regionEntries)) {
			return "region", regionEvent{Name: s.name, Hash: region.Hash, HTML: string(region.HTML)}
		}
		e := keyedRowsEvent{Hash: region.Hash, Order: next.order, Rows: []keyedRow{}}
		if !legacy {
			if !sameShell {
				e.Shell = next.shell
			}
			if s.name == regionTree {
				parents := next.parents
				if parents == nil {
					parents = []int{}
				}
				e.Parents = &parents
			}
		}
		for _, key := range next.order {
			row := next.rows[key]
			if old, ok := s.previous.rows[key]; !ok || old.Hash != row.Hash {
				e.Rows = append(e.Rows, row)
			}
		}
		name := s.name + "-rows"
		if s.name == regionEntries {
			name = "entry-rows"
		} else if s.name == regionPanels {
			name = "panel-rows"
		}
		return name, e
	}
	return "region", regionEvent{Name: s.name, Hash: region.Hash, HTML: string(region.HTML)}
}
