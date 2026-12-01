package wsledger

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Limit both positive and negative OIDs per command, leaving room for Git
// options and a long repository path under Windows' command-line limit.
const historyBatchSize = 64

type historyChange struct {
	ref, tip   string
	old        *refState
	owner      string
	claim      string
	appendOnly bool
	oids       []string
}

func (l *Ledger) refreshHistory(ctx context.Context, refs map[string]string) error {
	live := make(map[string]bool)
	liveClaims := make(map[string]bool)
	var warnings []Warning
	var changes []historyChange
	for _, name := range slices.Sorted(maps.Keys(refs)) {
		oid := refs[name]
		switch {
		case name == genesisRef:
			continue
		case strings.HasPrefix(name, memberPrefix):
			member, clone, ok := parseMemberRef(name)
			if !ok {
				warnings = append(warnings, Warning{Ref: name, Kind: WarnBadRef, Detail: "not a ledger member ref name"})
				continue
			}
			live[name] = true
			st := l.refs[name]
			if st == nil || st.tip != oid {
				changes = append(changes, historyChange{ref: name, tip: oid, old: st, owner: streamKey(member, clone)})
			}
		case strings.HasPrefix(name, claimPrefix):
			member, ok := parseClaimRef(name)
			if !ok {
				warnings = append(warnings, Warning{Ref: name, Kind: WarnBadRef, Detail: "not a ledger claim ref name"})
				continue
			}
			liveClaims[member] = true
			if c := l.claims[member]; c == nil || c.OID != oid {
				changes = append(changes, historyChange{ref: name, tip: oid, claim: member, oids: []string{oid}})
			}
		default:
			warnings = append(warnings, Warning{Ref: name, Kind: WarnBadRef, Detail: "not a ledger ref name"})
		}
	}

	graph, err := l.readHistoryGraph(ctx, changes)
	if err != nil {
		return err
	}
	parents := func(oid string) []string {
		if p, ok := graph[oid]; ok {
			return p
		}
		return l.historyParents[oid]
	}
	wanted := make(map[string]string)
	for i := range changes {
		change := &changes[i]
		if change.claim == "" {
			change.plan(parents)
		}
		for _, oid := range change.oids {
			wanted[oid] = change.ref
		}
	}
	raw, err := l.git.readHistoryPatches(ctx, wanted)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// All planned reads succeeded. Publish each parsed history and its tip
	// together. Cached graph entries only describe complete Git traversals.
	if len(graph) != 0 {
		if l.historyParents == nil {
			l.historyParents = make(map[string][]string)
		}
		maps.Copy(l.historyParents, graph)
	}
	for _, change := range changes {
		if change.claim != "" {
			c := &commitRec{OID: change.tip, Bad: "unreadable claim commit"}
			if record, ok := raw[change.tip]; ok {
				c = parseCommit(record)
				if c.Bad == "" {
					c.Bad = record.PatchBad
				}
			}
			l.claims[change.claim] = c
			continue
		}
		st := change.old
		if !change.appendOnly {
			st = &refState{owner: change.owner}
		}
		for i := len(change.oids) - 1; i >= 0; i-- {
			if record, ok := raw[change.oids[i]]; ok {
				st.absorb(record)
			}
		}
		st.tip = change.tip
		l.refs[change.ref] = st
	}
	maps.DeleteFunc(l.refs, func(ref string, _ *refState) bool { return !live[ref] })
	maps.DeleteFunc(l.claims, func(member string, _ *commitRec) bool { return !liveClaims[member] })
	l.badRefs = warnings
	return nil
}

func (l *Ledger) readHistoryGraph(ctx context.Context, changes []historyChange) (map[string][]string, error) {
	var streams []historyChange
	for _, change := range changes {
		if change.claim == "" {
			streams = append(streams, change)
		}
	}
	graph := make(map[string][]string)
	for batch := range slices.Chunk(streams, historyBatchSize) {
		// A replaced stream's cached tip can already be pruned. Git may
		// ignore missing arguments here. Patch reads still require every
		// selected commit to exist.
		args := []string{"rev-list", "--parents", "--ignore-missing"}
		seen := make(map[string]bool)
		var excludes []string
		for _, stream := range batch {
			if !seen[stream.tip] {
				seen[stream.tip] = true
				args = append(args, stream.tip)
			}
			if stream.old != nil && stream.old.tip != "" {
				excludes = append(excludes, "^"+stream.old.tip)
			}
		}
		args = append(append(args, excludes...), "--")
		out, err := l.git.run(ctx, args...)
		if err != nil {
			return nil, fmt.Errorf("ledger: read stream ancestry for %d refs starting at %s: %w", len(batch), batch[0].ref, err)
		}
		for rest := string(out); rest != ""; {
			var line string
			line, rest, _ = strings.Cut(rest, "\n")
			fields := strings.Fields(line)
			if len(fields) != 0 && oidRe.MatchString(fields[0]) {
				graph[fields[0]] = fields[1:]
			}
		}
	}
	return graph, nil
}

func (c *historyChange) plan(parents func(string) []string) {
	var old string
	if c.old != nil {
		old = c.old.tip
	}
	var merged bool
	for oid := c.tip; oid != ""; {
		if oid == old {
			c.appendOnly = true
			return
		}
		c.oids = append(c.oids, oid)
		p := parents(oid)
		merged = merged || len(p) > 1
		if len(p) == 0 {
			break
		}
		oid = p[0]
	}
	if old == "" || !merged || !walkParents(c.tip, parents, func(oid string) bool { return oid == old }) {
		return
	}
	// The prior tip is reachable via a merge parent. The old Git walk used
	// full ancestry for its exclusion even on a first-parent traversal.
	excluded := make(map[string]bool)
	walkParents(old, parents, func(oid string) bool { excluded[oid] = true; return false })
	for i, oid := range c.oids {
		if excluded[oid] {
			c.oids = c.oids[:i]
			break
		}
	}
	c.appendOnly = true
}

func walkParents(tip string, parents func(string) []string, visit func(string) bool) bool {
	seen := make(map[string]bool)
	stack := []string{tip}
	for len(stack) != 0 {
		oid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[oid] {
			continue
		}
		seen[oid] = true
		if visit(oid) {
			return true
		}
		stack = append(stack, parents(oid)...)
	}
	return false
}

func (g *gitRepo) readHistoryPatches(ctx context.Context, wanted map[string]string) (map[string]rawCommit, error) {
	result := make(map[string]rawCommit, len(wanted))
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(wanted)), historyBatchSize) {
		n := nonce()
		args := append(historyLogArgs(n), "--no-walk=unsorted", "--diff-merges=first-parent")
		args = append(append(args, batch...), "--")
		out, err := g.run(ctx, args...)
		if err != nil {
			return nil, fmt.Errorf("ledger: read claim or stream history for %d commits including %s: %w", len(batch), wanted[batch[0]], err)
		}
		for _, record := range parseHistoryLog(out, n) {
			result[record.OID] = record
		}
	}
	return result, nil
}

// refCommitList returns every parsed member ref, sorted by owner stream.
func (l *Ledger) refCommitList() []refCommits {
	var out []refCommits
	for _, st := range l.refs {
		out = append(out, refCommits{Owner: st.owner, Commits: st.commits})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}
