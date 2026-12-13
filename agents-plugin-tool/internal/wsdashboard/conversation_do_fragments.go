package wsdashboard

import (
	"sort"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wslive"
)

// doFragment is derived entirely from the retained ring, never stored on disk.
// Only the head owns suffix-dependent aggregates, so growing a run invalidates
// its cached HTML without invalidating every continuation entry.
type doFragment struct {
	Key, Group, Parent string
	Head               bool
	Count              int
	DurationMs         int64
	In, Out            int
	// Used only during projection to fill a continuation after its parent resolves.
	head *doFragment
}

type doFragmentRun struct {
	head *doFragment
	seq  string
}

type doGroupIdentity struct{ seq, parent string }

func sortedFragmentSeqs(frags map[string]*doFragment) []string {
	keys := make([]string, 0, len(frags))
	for seq := range frags {
		keys = append(keys, seq)
	}
	sort.Strings(keys)
	return keys
}

// projectDoFragments visits each entry/call once and fills head aggregates in
// place before rendering or windowing. Nothing is moved across ring entries.
func projectDoFragments(entries []ConvEntry) {
	active := map[string]*doFragmentRun{}
	activeParents := map[string]*doFragmentRun{}
	known := map[doGroupIdentity]string{}
	parents := map[string]string{}
	for ei := range entries {
		e := &entries[ei]
		if e.Kind == wslive.RingTurn {
			known, parents = map[doGroupIdentity]string{}, map[string]string{}
		}
		if e.Kind != wslive.RingTools || e.Tools == nil {
			active, activeParents = map[string]*doFragmentRun{}, map[string]*doFragmentRun{}
			continue
		}
		// Usage-only entries are invisible and transparent.
		if e.Tools.Calls == 0 {
			continue
		}
		candidates := map[string]*doFragment{}
		for _, b := range e.Tools.Batches {
			for _, c := range b.CallArgs {
				seq := doSeq(c.ID)
				if seq == "" {
					continue
				}
				f := candidates[seq]
				if f == nil {
					f = &doFragment{Parent: c.ParentID}
					candidates[seq] = f
				}
				if f.Parent == "" {
					f.Parent = c.ParentID
				}
				f.Count++
				if b.Calls == 1 {
					f.DurationMs += max(b.DurationMs, 0)
				}
				f.In += max(c.InBytes, 0)
				f.Out += max(c.OutBytes, 0)
			}
		}
		next := map[string]*doFragmentRun{}
		for seq, stats := range candidates {
			run := active[seq]
			if run == nil || (run.head.Parent != "" && stats.Parent != "" && run.head.Parent != stats.Parent) {
				key := e.Key + ":" + seq
				group := ""
				if stats.Parent != "" {
					group = known[doGroupIdentity{seq, stats.Parent}]
				}
				if group == "" {
					group = key
				}
				run = &doFragmentRun{seq: seq, head: &doFragment{Key: key, Group: group, Parent: stats.Parent, Head: true}}
				if e.DoFrags == nil {
					e.DoFrags = map[string]*doFragment{}
				}
				e.DoFrags[seq] = run.head
			} else {
				if e.DoFrags == nil {
					e.DoFrags = map[string]*doFragment{}
				}
				e.DoFrags[seq] = &doFragment{Group: run.head.Group, head: run.head}
			}
			if run.head.Parent == "" && stats.Parent != "" {
				run.head.Parent = stats.Parent
				if group := known[doGroupIdentity{seq, stats.Parent}]; group != "" {
					run.head.Group = group
				}
			}
			h := run.head
			h.Count += stats.Count
			h.DurationMs += stats.DurationMs
			h.In += stats.In
			h.Out += stats.Out
			if h.Parent != "" {
				known[doGroupIdentity{seq, h.Parent}] = h.Group
				parents[h.Parent] = h.Group
			}
			if e.DoAnchors == nil {
				e.DoAnchors = map[string]string{}
			}
			e.DoAnchors[seq] = h.Group
			next[seq] = run
		}
		for _, b := range e.Tools.Batches {
			for _, c := range b.CallArgs {
				if run := activeParents[c.ID]; run != nil {
					next[run.seq] = run
				}
				// Even a separated outer stays in place but joins the inspector group.
				if group := parents[c.ID]; c.ID != "" && group != "" {
					if e.DoOuter == nil {
						e.DoOuter = map[string]string{}
					}
					e.DoOuter[c.ID] = group
				}
			}
		}
		active, activeParents = next, map[string]*doFragmentRun{}
		for _, run := range next {
			if run.head.Parent != "" {
				activeParents[run.head.Parent] = run
			}
		}
	}
	// A fragment can learn a non-empty parent from a later compatible child.
	// Fill identities once after the forward pass; no backward ring rescans.
	for i := range entries {
		e := &entries[i]
		for seq, f := range e.DoFrags {
			if f.head != nil {
				f.Group = f.head.Group
				f.head = nil
			}
			e.DoAnchors[seq] = f.Group
		}
	}
}

func fragmentRows(lang string, rows []auditCallRow, frags map[string]*doFragment) []auditCallRow {
	out := make([]auditCallRow, 0, len(rows)+1)
	for _, row := range rows {
		seq := doSeq(row.ID)
		if f := frags[seq]; f != nil {
			row.DoID, row.DoSeq, row.DoInner = f.Group, seq, true
			if f.Head {
				out = append(out, auditCallRow{DoHead: true, DoFrag: f.Key, DoID: f.Group, DoSeq: seq, ParentID: f.Parent,
					ArgsPreview: wsi18n.Plural(lang, "batch.calls", f.Count), Duration: batchSpanText(f.DurationMs), TokText: estContextText(f.In, f.Out)})
			}
		}
		out = append(out, row)
	}
	return out
}
