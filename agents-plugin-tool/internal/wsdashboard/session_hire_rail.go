package wsdashboard

import (
	"reflect"
	"sort"
	"strings"
)

// RailHirePending is a memory-only presentation of an active proposal.
type RailHirePending struct {
	ID, Label            string
	CreatedAt, ExpiresAt int64
}

func hiringLock(live bool, meta HiringMetadata, parent string) string {
	if !live {
		return "ended"
	}
	if meta.Hired {
		return "hired"
	}
	if parent != "" {
		return "nested"
	}
	return ""
}

// Called under hireMu; readers never take that lock or touch proposal files.
func (d *Daemon) indexHirePending(proposals []HireProposal) {
	next := map[string][]RailHirePending{}
	for _, p := range proposals {
		if p.Status != "pending" {
			continue
		}
		label := p.Label
		if label == "" {
			r := []rune(strings.Join(strings.Fields(p.Reason), " "))
			if len(r) > 48 {
				r = r[:48]
			}
			label = string(r)
		}
		next[p.Requester] = append(next[p.Requester], RailHirePending{p.ID, label, p.CreatedAt.UnixMilli(), p.ExpiresAt.UnixMilli()})
	}
	for _, rows := range next {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].CreatedAt < rows[j].CreatedAt })
	}
	d.hirePendingMu.Lock()
	changed := !reflect.DeepEqual(d.hirePending, next)
	d.hirePending = next
	d.hirePendingMu.Unlock()
	if changed {
		d.broker.wake(railListRepoKey)
	}
}

func (d *Daemon) railHiring(view *RailView, doc *railLayoutDoc) {
	facts := railFactsOf(*view)
	// Snapshot under the leaf locks, then do the per-row registration and
	// layout work with neither held. hirePending is replaced wholesale by
	// indexHirePending, never mutated, so holding the map is safe.
	d.hiringMu.RLock()
	hiring := make(map[string]HiringMetadata, len(d.hiring))
	for k, v := range d.hiring {
		hiring[k] = v
	}
	d.hiringMu.RUnlock()
	d.hirePendingMu.RLock()
	pending := d.hirePending
	d.hirePendingMu.RUnlock()
	add := func(rows []RailRow) {
		for i := range rows {
			row := &rows[i]
			reg, ok := d.Registration(d.dir, row.ReplyID)
			if !ok || reg.Agent || reg.Unlisted {
				continue
			}
			meta := hiring[row.ReplyID]
			scope := doc.scope(facts.rows[row.ReplyID].WS, facts, false)
			row.HireOn = meta.Enabled
			row.HireLock = hiringLock(d.regLive(reg, d.hireClock()), meta, scope.parent(row.ReplyID))
			row.HirePending = append([]RailHirePending(nil), pending[row.ReplyID]...)
		}
	}
	for i := range view.Workspaces {
		w := &view.Workspaces[i]
		add(w.Sessions)
		add(w.Ended)
		for j := range w.Worktrees {
			wt := &w.Worktrees[j]
			add(wt.Sessions)
			add(wt.Ended)
		}
	}
}
