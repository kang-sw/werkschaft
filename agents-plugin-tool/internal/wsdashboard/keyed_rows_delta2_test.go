package wsdashboard

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestKeyedRowsDelta2Membership(t *testing.T) {
	a := func(kids string) string { return treeTestRow("a", "A", kids) }
	b := func(kids string) string { return treeTestRow("b", "B", kids) }
	c := treeTestRow("c", "C", "")
	tree := func(rows string) string { return "<div class=\"tree\">" + rows + "</div>" }
	entry := func(key, body string) string { return "<div data-entry=\"" + key + "\">" + body + "</div>" }
	entries := func(rows string) string {
		return "<div class=\"thead\">static</div><div class=\"centries\">" + rows + "</div>"
	}
	ea, eb, ec := entry("a", "A"), entry("b", "B"), entry("c", "C")
	for _, tc := range []struct {
		name, region, before, after string
		keys                        []string
		shell                       bool
		parents                     []int
	}{
		{"tree add", regionTree, tree(a(b("")) + c), tree(a(b("")+treeTestRow("d", "D", "")) + c), []string{"agent-a", "agent-d"}, true, []int{-1, 0, 0, -1}},
		{"tree remove", regionTree, tree(a(b("")) + c), tree(a("") + c), []string{"agent-a"}, true, []int{-1, -1}},
		{"tree reorder", regionTree, tree(a(b("")) + c), tree(c + a(b(""))), []string{"agent-a"}, true, []int{-1, -1, 1}},
		{"tree reparent", regionTree, tree(a(b("") + c)), tree(a(b(c))), []string{"agent-a", "agent-b"}, false, []int{-1, 0, 1}},
		{"tree empty", regionTree, tree(a("")), tree(""), []string{}, true, []int{}},
		{"entries append", regionEntries, entries(ea + eb), entries(ea + eb + ec), []string{"c"}, true, nil},
		{"entries remove", regionEntries, entries(ea + eb), entries(ea), []string{}, true, nil},
		{"entries reorder", regionEntries, entries(ea + eb), entries(eb + ea), []string{}, false, nil},
		{"entries shell", regionEntries, entries(ea + eb), strings.Replace(entries(ea+eb), "static", "changed", 1), []string{}, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			split, rebuild, event := splitTreeRows, treeRowsRebuild, "tree-rows"
			if tc.region == regionEntries {
				split, rebuild, event = splitEntryRows, entryRowsRebuild, "entry-rows"
			}
			before, after := split(tc.before), split(tc.after)
			if before == nil || after == nil {
				t.Fatal("invalid fixture decomposition")
			}
			d := &Daemon{stats: &streamStats{}}
			for _, delta2 := range []bool{false, true} {
				state := &keyedRowState{name: tc.region, previous: before, initialized: true, delta2: delta2}
				held := map[string]string{tc.region: newRegion(tc.before).Hash}
				sink := &railRowsSink{fail: true}
				send := func() bool {
					_, ok := d.sendRegions(sink, regionSet{tc.region: newRegion(tc.after)}, held, nil, nil, []rowRegion{{state: state, next: after}})
					return ok
				}
				if send() || state.previous != before || held[tc.region] != newRegion(tc.before).Hash {
					t.Fatal("failed membership write advanced baseline")
				}
				sink.fail = false
				if !send() || state.previous != after || len(sink.events) != 1 {
					t.Fatal("membership retry failed")
				}
				e := sink.events[0]
				if !delta2 {
					want, _ := json.Marshal(regionEvent{Name: tc.region, Hash: newRegion(tc.after).Hash, HTML: tc.after})
					if e.name != "region" || e.data != string(want) {
						t.Fatalf("legacy output changed: %+v", e)
					}
					continue
				}
				var patch keyedRowsEvent
				var wire map[string]json.RawMessage
				if e.name != event || json.Unmarshal([]byte(e.data), &patch) != nil || json.Unmarshal([]byte(e.data), &wire) != nil {
					t.Fatalf("membership delta missing: %+v", e)
				}
				keys := []string{}
				for _, row := range patch.Rows {
					keys = append(keys, row.Key)
					if row.Hash != newRegion(row.HTML).Hash {
						t.Fatal("incomplete row hash")
					}
				}
				if !reflect.DeepEqual(keys, tc.keys) || !slices.Equal(patch.Order, after.order) {
					t.Fatalf("rows=%v want=%v order=%v", keys, tc.keys, patch.Order)
				}
				if (wire["shell"] != nil) != tc.shell || (wire["parents"] != nil) != (tc.region == regionTree) {
					t.Fatalf("unexpected additive fields: %s", e.data)
				}
				if patch.Parents != nil && !reflect.DeepEqual(*patch.Parents, tc.parents) {
					t.Fatalf("parents=%v want=%v", *patch.Parents, tc.parents)
				}
				if tc.shell && !reflect.DeepEqual(patch.Shell, after.shell) {
					t.Fatal("shell differs from shared decomposition")
				}
				// Apply exactly the wire payload to a private baseline, including
				// removals inferred from order; immutable shared renders stay intact.
				applied := &keyedRows{order: patch.Order, shell: before.shell, parents: before.parents, rows: map[string]keyedRow{}}
				if patch.Shell != nil {
					applied.shell = patch.Shell
				}
				if patch.Parents != nil {
					applied.parents = *patch.Parents
				}
				for _, key := range patch.Order {
					applied.rows[key] = before.rows[key]
				}
				for _, row := range patch.Rows {
					applied.rows[row.Key] = row
				}
				if raw := rebuild(applied); raw != tc.after || newRegion(raw).Hash != patch.Hash {
					t.Fatal("delta did not reconstruct exact full region")
				}
			}
		})
	}
}

func TestKeyedRowsDelta2LegacyShapeAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		split     func(string) *keyedRows
	}{
		{regionTree, treeTestRow("a", "before", ""), splitTreeRows},
		{regionEntries, `<div class="centries"><div data-entry="a">before</div></div>`, splitEntryRows},
		{regionPanels, `<details class="panel" id="p-todo"><summary>Tasks</summary>before</details>`, splitPanelRows},
		{regionRail, `<div class="rs" data-rid="a">before</div>`, splitRailRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.split(tc.raw)
			raw := strings.Replace(tc.raw, "before", "after", 1)
			after := tc.split(raw)
			legacy := &keyedRowState{name: tc.name, previous: before, initialized: true}
			modern := &keyedRowState{name: tc.name, previous: before, initialized: true, delta2: true}
			oldName, oldData := legacy.event(newRegion(raw), after)
			newName, newData := modern.event(newRegion(raw), after)
			oldJSON, _ := json.Marshal(oldData)
			newJSON, _ := json.Marshal(newData)
			if oldName == "region" || newName != oldName || string(oldJSON) != string(newJSON) {
				t.Fatalf("legacy eligible shape changed: %s / %s", oldJSON, newJSON)
			}
			var wire map[string]json.RawMessage
			if json.Unmarshal(newJSON, &wire) != nil || len(wire) != 3 {
				t.Fatalf("legacy delta gained fields: %s", newJSON)
			}
			for _, pair := range [][2]*keyedRows{{nil, after}, {before, nil}, {nil, nil}} {
				modern.previous = pair[0]
				if name, _ := modern.event(newRegion(raw), pair[1]); name != "region" {
					t.Fatal("uncertain baseline did not use full region")
				}
			}
			if tc.name == regionRail || tc.name == regionPanels {
				modern.previous = before
				changed := "\n" + raw
				if name, _ := modern.event(newRegion(changed), tc.split(changed)); name != "region" {
					t.Fatal("rowdelta=2 changed rail/panel fallback")
				}
			}
		})
	}
}

func TestEntryRowsShellInvariantToContent(t *testing.T) {
	f := startPageFixture(t)
	src := f.d.sessionPageSource("livesession", "en", "")
	page := f.d.cache.acquire(src.key)
	defer f.d.cache.release(src.key, page)
	first, _ := f.d.cache.get(page, src, false)
	first.entries, _ = first.keyedRows(src.requestContext(), regionEntries, nil)
	entryRowsSetBodies(t, f, map[string]string{"hist-1.json": "different contents", "hist-gone.json": "now available"})
	next, _ := f.d.cache.get(page, src, false)
	next.entries, _ = next.keyedRows(src.requestContext(), regionEntries, nil)
	if first.entries == nil || next.entries == nil || first.regions[regionEntries].Hash == next.regions[regionEntries].Hash {
		t.Fatal("fixture did not change entries")
	}
	if !reflect.DeepEqual(first.entries.shell, next.entries.shell) {
		t.Fatal("entry content changed the static header/shell")
	}
}
