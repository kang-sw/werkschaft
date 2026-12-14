package mcp

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

const (
	briefByteCapTier01 = 80
	briefByteCapTier2  = 96
)

// Children 2-7 of epic 261214-epic-mcp-schema-diet-and-gap-audit shrink this
// allowlist to zero. Entries may only be lowered or removed.
var briefByteCapAllowlist = map[string]int{
	"agenda.set":                    82,
	"agent.collection_release":      140,
	"agent.list":                    85,
	"agent.spawn_batch":             108,
	"call":                          103,
	"companion.act":                 132,
	"companion.delegate_work":       162,
	"companion.phone_pickup":        118,
	"companion.phone_putdown":       167,
	"companion.phone_read":          148,
	"companion.phone_send":          156,
	"companion.remember_episode":    119,
	"companion.remember_soul":       133,
	"conv.read":                     101,
	"conv.reveal":                   99,
	"conv.workspace":                120,
	"daemon.monitor":                102,
	"daemon.request_permission":     101,
	"delegation.report":             146,
	"doc":                           96,
	"exec.locked":                   81,
	"exec.result":                   134,
	"exec.run":                      167,
	"exec.shell":                    241,
	"exec.spawn":                    139,
	"exec.tail":                     110,
	"fs.edit":                       90,
	"fs.write":                      96,
	"git.commit":                    95,
	"git.followups":                 87,
	"git.log":                       92,
	"git.merge_plan":                87,
	"git.resolve_impl_branch":       88,
	"git.status":                    89,
	"mailbox.history":               85,
	"mailbox.read":                  81,
	"mailbox.send":                  101,
	"memo.add":                      116,
	"memo.edit":                     133,
	"memo.list":                     98,
	"note.write":                    97,
	"playbook.read":                 82,
	"playbook.render":               93,
	"rationale.query":               108,
	"review.marker":                 97,
	"session.register_user_command": 116,
	"studio.inspect":                229,
	"studio.preview":                119,
	"studio.std_list":               101,
	"studio.unpack":                 137,
	"tickets.create_empty":          87,
	"tickets.sage_stamp":            94,
	"tickets.verify":                95,
	"todo.add":                      98,
	"todo.check":                    94,
	"todo.list":                     87,
	"tracker.ui":                    101,
	"web.research":                  96,
	"wiki.query":                    109,
	"workflow_manual":               111,
	"workflow_state":                85,
	"worktree.acquire":              88,
	"worktree.release":              87,
}

// Children 2-7 of epic 261214-epic-mcp-schema-diet-and-gap-audit shrink this
// allowlist to zero. Entries may only be removed.
var briefDescDuplicationAllowlist = map[string]bool{
	"agent.interrupt":                 true,
	"agent.list":                      true,
	"companion.delegate_work":         true,
	"companion.phone_putdown":         true,
	"companion.phone_read":            true,
	"companion.phone_send":            true,
	"companion.recall_memory":         true,
	"companion.remember_episode":      true,
	"companion.speak":                 true,
	"conv.search":                     true,
	"conv.sessions":                   true,
	"convention.read":                 true,
	"cron":                            true,
	"dashboard.inbox_drain":           true,
	"dashboard.intake":                true,
	"delegation.report":               true,
	"exec.abort":                      true,
	"exec.list":                       true,
	"exec.raw.grep":                   true,
	"exec.raw.read":                   true,
	"exec.raw.tail":                   true,
	"exec.result":                     true,
	"exec.spawn":                      true,
	"exec.status":                     true,
	"exec.stop":                       true,
	"exec.tail":                       true,
	"exec.write":                      true,
	"ext.chat.get_messages":           true,
	"ext.chat.list_conversations":     true,
	"ext.chat.propose_message":        true,
	"ext.chat.propose_reaction":       true,
	"ext.chat.search":                 true,
	"ferrule":                         true,
	"fs.edit":                         true,
	"fs.write":                        true,
	"infra.read":                      true,
	"mailbox.lookup_peers":            true,
	"mailbox.workspace_peers":         true,
	"memo.add":                        true,
	"memo.delete":                     true,
	"memo.edit":                       true,
	"memo.list":                       true,
	"note.erase":                      true,
	"path.generate":                   true,
	"project_tree":                    true,
	"rationale.query":                 true,
	"runtime.debug_events":            true,
	"runtime.read":                    true,
	"session.unregister_user_command": true,
	"studio.file_delete":              true,
	"studio.preview":                  true,
	"studio.std_list":                 true,
	"studio.std_read":                 true,
	"studio.unpack":                   true,
	"tickets.release":                 true,
	"tracker.show":                    true,
}

func briefTargetCapForTier(tier ToolTier) int {
	switch tier {
	case ToolTierDirect, ToolTierCore:
		return briefByteCapTier01
	default:
		return briefByteCapTier2
	}
}

type ratchetMeasurement struct {
	actual    int
	targetCap int
	surface   string
}

func evaluateShrinkingCeilingRatchet(measured map[string]ratchetMeasurement, allowlist map[string]int, unit string) []string {
	var violations []string
	for name, m := range measured {
		label := name
		if m.surface != "" {
			label = fmt.Sprintf("%s (%s)", name, m.surface)
		}
		ceiling, allowlisted := allowlist[name]
		switch {
		case m.actual > m.targetCap:
			if !allowlisted {
				violations = append(violations, fmt.Sprintf("%s: %s is %d B > %d B target cap (not allowlisted)", label, unit, m.actual, m.targetCap))
			} else if m.actual > ceiling {
				violations = append(violations, fmt.Sprintf("%s: %s grew to %d B > %d B allowlist ceiling", label, unit, m.actual, ceiling))
			} else if m.actual < ceiling {
				violations = append(violations, fmt.Sprintf("%s: stale allowlist ceiling %d B > current %d B (lower ceiling to %d)", label, ceiling, m.actual, m.actual))
			}
		case allowlisted:
			violations = append(violations, fmt.Sprintf("%s: stale allowlist entry (%s is %d B <= %d B target cap; remove from allowlist)", label, unit, m.actual, m.targetCap))
		}
	}
	for name := range allowlist {
		if _, ok := measured[name]; !ok {
			violations = append(violations, fmt.Sprintf("%s: unknown tool in allowlist (remove)", name))
		}
	}
	sort.Strings(violations)
	return violations
}

func TestToolBriefByteCapRatchet(t *testing.T) {
	t.Parallel()

	entries := AllToolCatalogMetadata()
	measured := make(map[string]ratchetMeasurement, len(entries))
	var violations []string

	for _, entry := range entries {
		if _, dup := measured[entry.Name]; dup {
			violations = append(violations, fmt.Sprintf("%s: duplicate entry in AllToolCatalogMetadata()", entry.Name))
			continue
		}
		// Measure after namespace expansion: the cap contract is the rendered
		// brief under the longest namespace ("wsflow" adds 4 B per ws reference).
		measured[entry.Name] = ratchetMeasurement{
			actual:    max(len(entry.Brief), len(namespaceText(entry.Brief, "wsflow"))),
			targetCap: briefTargetCapForTier(entry.Tier),
			surface:   fmt.Sprintf("T%d", entry.Tier),
		}
	}

	violations = append(violations, evaluateShrinkingCeilingRatchet(measured, briefByteCapAllowlist, "brief")...)
	sort.Strings(violations)
	if len(violations) > 0 {
		t.Fatalf("%d brief byte cap ratchet violation(s):\n%s", len(violations), strings.Join(violations, "\n"))
	}
}

func evaluateBriefDescNonDuplicationRatchet(entries []ToolCatalogEntry, wireDescByName map[string]string, allowlist map[string]bool) []string {
	seen := make(map[string]bool, len(entries))
	var violations []string

	for _, entry := range entries {
		seen[entry.Name] = true
		desc, ok := wireDescByName[entry.Name]
		if !ok {
			violations = append(violations, fmt.Sprintf("%s: missing from tools()", entry.Name))
			continue
		}
		if entry.WireDesc != "" {
			desc = entry.DocDescription
		}

		kind := ""
		switch {
		case desc == entry.Brief:
			kind = "exact"
		case entry.Brief != "" && strings.HasPrefix(desc, entry.Brief+" "):
			kind = "prefix"
		}

		allowlisted := allowlist[entry.Name]
		switch {
		case kind != "" && !allowlisted:
			violations = append(violations, fmt.Sprintf("%s: description duplicates Brief (%s) and is not allowlisted", entry.Name, kind))
		case kind == "" && allowlisted:
			violations = append(violations, fmt.Sprintf("%s: stale allowlist entry (description no longer duplicates Brief; remove from allowlist)", entry.Name))
		}
	}

	for name := range allowlist {
		if !seen[name] {
			violations = append(violations, fmt.Sprintf("%s: unknown tool in allowlist (remove)", name))
		}
	}

	sort.Strings(violations)
	return violations
}

func TestToolBriefDescriptionNonDuplicationRatchet(t *testing.T) {
	t.Parallel()

	wireDescByName := make(map[string]string)
	for _, tool := range tools() {
		name, _ := tool["name"].(string)
		desc, _ := tool["description"].(string)
		wireDescByName[name] = desc
	}

	violations := evaluateBriefDescNonDuplicationRatchet(AllToolCatalogMetadata(), wireDescByName, briefDescDuplicationAllowlist)
	if len(violations) > 0 {
		t.Fatalf("%d brief/description duplication ratchet violation(s):\n%s", len(violations), strings.Join(violations, "\n"))
	}
}

func TestShrinkingRatchetEvaluator(t *testing.T) {
	t.Parallel()

	measured := map[string]ratchetMeasurement{
		"ok.tool":       {actual: 70, targetCap: 80, surface: "T1"},
		"new.offender":  {actual: 90, targetCap: 80, surface: "T1"},
		"grew.tool":     {actual: 105, targetCap: 80, surface: "T1"},
		"exact.ceiling": {actual: 100, targetCap: 80, surface: "T1"},
		"stale.ceiling": {actual: 95, targetCap: 80, surface: "T1"},
		"stale.fixed":   {actual: 75, targetCap: 80, surface: "T1"},
	}
	allowlist := map[string]int{
		"grew.tool":     100,
		"exact.ceiling": 100,
		"stale.ceiling": 100,
		"stale.fixed":   90,
		"ghost.tool":    120,
	}
	got := evaluateShrinkingCeilingRatchet(measured, allowlist, "brief")
	want := []string{
		"ghost.tool: unknown tool in allowlist (remove)",
		"grew.tool (T1): brief grew to 105 B > 100 B allowlist ceiling",
		"new.offender (T1): brief is 90 B > 80 B target cap (not allowlisted)",
		"stale.ceiling (T1): stale allowlist ceiling 100 B > current 95 B (lower ceiling to 95)",
		"stale.fixed (T1): stale allowlist entry (brief is 75 B <= 80 B target cap; remove from allowlist)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ceiling ratchet mismatch:\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	entries := []ToolCatalogEntry{
		{Name: "clean.tool", Brief: "Short brief."},
		{Name: "exact.new", Brief: "Exact brief."},
		{Name: "prefix.new", Brief: "Prefix brief."},
		{Name: "wiredesc.dup", Brief: "Wire brief.", WireDesc: "Compact wire.", DocDescription: "Wire brief. Extra doc prose."},
		{Name: "stale.cleaned", Brief: "Clean now."},
	}
	wireDesc := map[string]string{
		"clean.tool":    "Different full description.",
		"exact.new":     "Exact brief.",
		"prefix.new":    "Prefix brief. More details.",
		"wiredesc.dup":  "Compact wire.",
		"stale.cleaned": "No longer duplicates.",
	}
	dupAllowlist := map[string]bool{
		"stale.cleaned": true,
		"ghost.dup":     true,
	}
	gotDup := evaluateBriefDescNonDuplicationRatchet(entries, wireDesc, dupAllowlist)
	wantDup := []string{
		"exact.new: description duplicates Brief (exact) and is not allowlisted",
		"ghost.dup: unknown tool in allowlist (remove)",
		"prefix.new: description duplicates Brief (prefix) and is not allowlisted",
		"stale.cleaned: stale allowlist entry (description no longer duplicates Brief; remove from allowlist)",
		"wiredesc.dup: description duplicates Brief (prefix) and is not allowlisted",
	}
	if strings.Join(gotDup, "\n") != strings.Join(wantDup, "\n") {
		t.Fatalf("non-duplication ratchet mismatch:\ngot:\n%s\nwant:\n%s", strings.Join(gotDup, "\n"), strings.Join(wantDup, "\n"))
	}
}
