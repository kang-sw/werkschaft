package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wspackage"
)

const companionKeyPrefix = "dashboard.companion"

// productGuideNav is one Settings page and the sidebar group that holds it.
type productGuideNav struct{ Group, Destination string }

// productGuideRoute is one active settings key, its catalog section, and the
// Settings page that shows it.
type productGuideRoute struct{ Key, Section, Destination string }

// productGuideSource is what the Settings page and the config catalog declare.
type productGuideSource struct {
	Nav      []productGuideNav
	Routes   []productGuideRoute
	Sections []string // every catalog section, active or not
	Hidden   []string // companion keys the page never offers: retired, reserved, private
	Declared []string // companion keys the daemon's config catalog declares
}

// productGuideDeriveJS asks the real Settings modules where each key lives.
// The search corpus applies the deprecated, reserved, and private filters and
// the companion remap. It leaves the appearance section to its own renderer,
// so those keys go one at a time through the sidebar counts, which own the
// weather split.
const productGuideDeriveJS = `(function (catalog) {
  var problems = [], routes = [];
  var nav = [];
  window.WsSettingsNav.groups.forEach(function (group) {
    group.items.forEach(function (item) { nav.push({Group: group.id, Destination: item[0]}); });
  });
  var pages = nav.map(function (item) { return item.Destination; });
  var sections = Array.from(new Set(catalog.map(function (spec) { return spec.section; })));
  var adapters = sections.filter(function (name) { return !pages.includes(name); });
  var specs = new Map(catalog.map(function (spec) { return [spec.key, spec]; }));
  var families = catalog.filter(function (spec) { return spec.key.endsWith(".*"); });
  var rows = {selected: function () { return true; }, shadowed: function () { return false; }};
  var yes = function () { return true; }, no = function () { return false; };

  window.WsSettingsSearch.create({
    catalog: catalog, adapters: adapters, rows: rows, tr: String, sectionName: String, sectionNotes: {},
    visible: yes, getSnapshot: function () { return null; }, getFilter: function () { return "all"; },
    specFor: function (key) { return specs.get(key); }
  }).searchMatches("").forEach(function (item) {
    if (item.kind === "key") routes.push({Key: item.key, Section: specs.get(item.key).section, Destination: item.section});
  });

  var nodes = pages.map(function (name) {
    var count = {textContent: ""}, dot = {classList: {toggle: function () {}}};
    return {dataset: {settingsSection: name}, count: count, querySelector: function (s) { return s === ".cnt" ? count : dot; }};
  });
  var state = {snapshot: null, rows: rows, account: null};
  var page = window.WsSettingsSections.create({
    state: state, specs: specs, families: families, adapters: adapters, tr: String, count: {},
    view: {querySelector: function () { return null; }, querySelectorAll: function () { return nodes; }},
    isMachineSection: no, isCompanionSection: no
  });
  catalog.forEach(function (spec) {
    if (spec.section !== "appearance" || spec.surface) return;
    state.snapshot = {entries: [{key: spec.key}]};
    page.renderCounts();
    var hits = nodes.filter(function (node) { return String(node.count.textContent) !== ""; });
    if (hits.length !== 1) problems.push(spec.key + " counts on " + hits.length + " pages");
    hits.forEach(function (node) { routes.push({Key: spec.key, Section: spec.section, Destination: node.dataset.settingsSection}); });
  });

  // A search hit must land on a page that lists the key. The panels only know
  // the scenery split; the avatar and soul pages share the companion rows.
  state.snapshot = {entries: catalog.map(function (spec) { return {key: spec.key}; })};
  routes.forEach(function (route) {
    if (route.Section !== "companion") return;
    if (!page.sectionEntries(route.Destination).some(function (entry) { return entry.key === route.Key; })) {
      problems.push(route.Key + " is not listed on " + route.Destination);
    }
  });
  return JSON.stringify({Problems: problems, Nav: nav, Routes: routes, Sections: sections});
})`

// loadProductGuideSource derives the Settings structure from the shipped
// assets. extra catalog rows stand for settings a later change would add.
func loadProductGuideSource(t *testing.T, extra ...map[string]any) productGuideSource {
	t.Helper()
	t.Setenv(wspackage.EnvDevCheckout, "")
	asset := func(name string) string {
		raw, err := os.ReadFile(filepath.Join("..", "wsdashboard", "assets", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	var catalog []map[string]any
	if err := json.Unmarshal([]byte(asset("dashboard-settings-catalog.json")), &catalog); err != nil {
		t.Fatal(err)
	}
	catalog = append(catalog, extra...)
	rows, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}

	vm := goja.New()
	run := func(name, code string) goja.Value {
		value, err := vm.RunScript(name, code)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return value
	}
	run("stub", `var window = {addEventListener: function () {}};
		function lazyModule(url) { throw new Error("unexpected lazy module " + url); }`)
	for _, name := range []string{"dashboard-settings-nav.js", "dashboard-settings-companion.js", "dashboard-settings-search.js", "dashboard-settings-sections.js"} {
		// goja has no dynamic import; deriving the structure must not need one.
		run(name, strings.ReplaceAll(asset(name), "import(", "lazyModule("))
	}
	var derived struct {
		Problems []string
		productGuideSource
	}
	if err := json.Unmarshal([]byte(run("derive", productGuideDeriveJS+"("+string(rows)+")").String()), &derived); err != nil {
		t.Fatal(err)
	}
	if len(derived.Problems) > 0 {
		t.Fatalf("Settings modules disagree: %q", derived.Problems)
	}
	src := derived.productGuideSource
	if len(src.Nav) == 0 || len(src.Routes) == 0 || len(src.Sections) == 0 {
		t.Fatalf("empty Settings structure: %+v", src)
	}

	active := map[string]bool{}
	for _, route := range src.Routes {
		if active[route.Key] {
			t.Fatalf("%s has two Settings pages", route.Key)
		}
		active[route.Key] = true
	}
	for _, row := range catalog {
		if key := row["key"].(string); strings.HasPrefix(key, companionKeyPrefix) && !active[key] {
			src.Hidden = append(src.Hidden, key)
		}
	}
	declared, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range declared.Entries(wsconfig.ScopeGlobal, wsconfigservice.Layers{}) {
		if strings.HasPrefix(entry.Key, companionKeyPrefix) {
			src.Declared = append(src.Declared, entry.Key)
		}
	}
	if len(src.Declared) == 0 {
		t.Fatal("the config catalog declares no companion key")
	}
	return src
}

// markdownTables returns the body rows of every table in text.
func markdownTables(text string) [][][]string {
	var tables [][][]string
	var rows [][]string
	flush := func() {
		if len(rows) > 2 { // header and delimiter
			tables = append(tables, rows[2:])
		}
		rows = nil
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 2 || !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
			flush()
			continue
		}
		cells := strings.Split(line[1:len(line)-1], "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	flush()
	return tables
}

var productGuideToken = regexp.MustCompile("^`([^`*\\s]+\\*?)`$")

// productGuideTokens parses a cell of comma-separated backticked IDs, where a
// lone dash means none and a key may end in * as a prefix pattern.
func productGuideTokens(cell string) ([]string, error) {
	if cell == "—" {
		return nil, nil
	}
	var out []string
	for _, item := range strings.Split(cell, ",") {
		match := productGuideToken.FindStringSubmatch(strings.TrimSpace(item))
		if match == nil {
			return nil, fmt.Errorf("cell %q is not a list of backticked IDs", cell)
		}
		out = append(out, match[1])
	}
	return out, nil
}

func productGuidePatternMatches(pattern, key string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(key, prefix)
	}
	return pattern == key
}

// productGuideRow is one destination of either map; Group is empty in the
// companion map.
type productGuideRow struct {
	Destination, Group string
	Sections, Patterns []string
}

// productGuideRows reads the only table with the given column count: 5 is
// destination, nav group, sections, keys, notes; 4 has no nav group.
func productGuideRows(guide string, columns int) ([]productGuideRow, []string) {
	var found [][][]string
	for _, table := range markdownTables(guide) {
		if len(table[0]) == columns {
			found = append(found, table)
		}
	}
	if len(found) != 1 {
		return nil, []string{fmt.Sprintf("%d tables with %d columns, want 1", len(found), columns)}
	}
	var rows []productGuideRow
	var problems []string
	seen := map[string]bool{}
	for _, cells := range found[0] {
		if len(cells) != columns {
			problems = append(problems, fmt.Sprintf("row %q has %d cells", cells, len(cells)))
			continue
		}
		var lists [][]string
		for _, cell := range cells[:columns-1] { // the last column is prose
			tokens, err := productGuideTokens(cell)
			if err != nil {
				problems = append(problems, err.Error())
			}
			lists = append(lists, tokens)
		}
		if len(lists[0]) != 1 || seen[lists[0][0]] {
			problems = append(problems, fmt.Sprintf("row %q does not name one new destination", cells[0]))
			continue
		}
		row := productGuideRow{Destination: lists[0][0], Sections: lists[columns-3], Patterns: lists[columns-2]}
		if columns == 5 {
			row.Group = strings.Join(lists[1], ",")
		}
		seen[row.Destination] = true
		rows = append(rows, row)
	}
	return rows, problems
}

// productGuideRouteProblems checks that rows send every route to its page: the
// most specific pattern for a key belongs to that page, each page lists
// exactly the catalog sections it draws from, and no pattern is stale.
func productGuideRouteProblems(rows []productGuideRow, routes []productGuideRoute) []string {
	var problems []string
	sections := map[string][]string{}
	for _, route := range routes {
		sections[route.Destination] = append(sections[route.Destination], route.Section)
		best, owners := -1, []string(nil)
		for _, row := range rows {
			for _, pattern := range row.Patterns {
				if !productGuidePatternMatches(pattern, route.Key) || len(pattern) < best {
					continue
				}
				if len(pattern) > best {
					best, owners = len(pattern), nil
				}
				owners = append(owners, row.Destination)
			}
		}
		if !slices.Equal(owners, []string{route.Destination}) {
			problems = append(problems, fmt.Sprintf("%s maps to %q, want %s", route.Key, owners, route.Destination))
		}
	}
	for _, row := range rows {
		if got, want := sortedSet(row.Sections), sortedSet(sections[row.Destination]); !slices.Equal(got, want) {
			problems = append(problems, fmt.Sprintf("%s lists catalog sections %q, want %q", row.Destination, got, want))
		}
		for _, pattern := range row.Patterns {
			if !slices.ContainsFunc(routes, func(route productGuideRoute) bool {
				return route.Destination == row.Destination && productGuidePatternMatches(pattern, route.Key)
			}) {
				problems = append(problems, fmt.Sprintf("%s: pattern %s matches none of its keys", row.Destination, pattern))
			}
		}
	}
	return problems
}

func sortedSet(values []string) []string {
	out := slices.Clone(values)
	slices.Sort(out)
	return slices.Compact(out)
}

// productGuideProblems compares the product guide's two Settings maps with src.
func productGuideProblems(guide string, src productGuideSource) []string {
	settings, problems := productGuideRows(guide, 5)
	companion, more := productGuideRows(guide, 4)
	problems = append(problems, more...)

	var gotNav, wantNav, listed []string
	for _, row := range settings {
		gotNav = append(gotNav, row.Group+"/"+row.Destination)
		listed = append(listed, row.Sections...)
	}
	for _, item := range src.Nav {
		wantNav = append(wantNav, item.Group+"/"+item.Destination)
	}
	if got, want := sortedSet(gotNav), sortedSet(wantNav); !slices.Equal(got, want) {
		problems = append(problems, fmt.Sprintf("settings map pages %q, want %q", got, want))
	}
	if got, want := sortedSet(listed), sortedSet(src.Sections); !slices.Equal(got, want) {
		problems = append(problems, fmt.Sprintf("settings map catalog sections %q, want %q", got, want))
	}
	problems = append(problems, productGuideRouteProblems(settings, src.Routes)...)

	var routes []productGuideRoute
	known := slices.Clone(src.Hidden)
	for _, route := range src.Routes {
		if strings.HasPrefix(route.Key, companionKeyPrefix) {
			routes = append(routes, route)
			known = append(known, route.Key)
		}
	}
	for _, key := range src.Declared {
		if !slices.Contains(known, key) {
			problems = append(problems, key+" is declared but has no Settings route")
		}
	}
	problems = append(problems, productGuideRouteProblems(companion, routes)...)
	// A pattern broad enough to take in a hidden key hides new families too.
	for _, row := range companion {
		for _, pattern := range row.Patterns {
			for _, key := range src.Hidden {
				if productGuidePatternMatches(pattern, key) {
					problems = append(problems, fmt.Sprintf("%s: pattern %s takes in hidden key %s", row.Destination, pattern, key))
				}
			}
		}
	}
	return problems
}

func readProductGuide(t *testing.T) string {
	t.Helper()
	t.Setenv(wspackage.EnvDevCheckout, "")
	guide, err := wsdoc.ReadInfraForPackage("wsflow-guide-werkschaft-product", "wsflow")
	if err != nil {
		t.Fatal(err)
	}
	return guide
}

// TestProductGuideMatchesSettingsStructure: the shipped product guide sends
// every active setting to the Settings page that really shows it.
func TestProductGuideMatchesSettingsStructure(t *testing.T) {
	guide, src := readProductGuide(t), loadProductGuideSource(t)
	for _, problem := range productGuideProblems(guide, src) {
		t.Error(problem)
	}
	destinations := map[string]string{}
	for _, route := range src.Routes {
		destinations[route.Key] = route.Destination
	}
	// The theme is the one companion key outside the companion section.
	if got := destinations["dashboard.companion_messenger_theme"]; got != "appearance" {
		t.Errorf("messenger theme is on %q, want appearance", got)
	}
	// Every page the guide names can be opened with daemon.ui.
	allowed := wsdashboard.AllowedUISettingsSections()
	rows, _ := productGuideRows(guide, 5)
	for _, row := range rows {
		if !slices.Contains(allowed, row.Destination) {
			t.Errorf("open_settings refuses %s", row.Destination)
		}
	}
}

// editProductGuideRows rewrites the table rows of one destination.
func editProductGuideRows(t *testing.T, guide, destination string, edit func(string) string) string {
	t.Helper()
	var out []string
	changed := false
	for _, line := range strings.Split(guide, "\n") {
		if strings.HasPrefix(line, "| `"+destination+"` |") {
			next := edit(line)
			changed = changed || next != line
			if line = next; line == "" {
				continue
			}
		}
		out = append(out, line)
	}
	if !changed {
		t.Fatalf("fixture edit changed no %s row", destination)
	}
	return strings.Join(out, "\n")
}

// TestProductGuideDriftIsDetected: each kind of drift between the guide and
// the Settings page is reported and names the item that drifted.
func TestProductGuideDriftIsDetected(t *testing.T) {
	guide, src := readProductGuide(t), loadProductGuideSource(t)
	if problems := productGuideProblems(guide, src); len(problems) > 0 {
		t.Fatalf("unchanged guide: %q", problems)
	}
	swap := func(from, to string) func(string) string {
		return func(line string) string { return strings.ReplaceAll(line, "`"+from+"`", "`"+to+"`") }
	}
	withNav := src
	withNav.Nav = append(slices.Clone(src.Nav), productGuideNav{Group: "workflow", Destination: "fixture_page"})
	withDeclared := src
	withDeclared.Declared = append(slices.Clone(src.Declared), "dashboard.companion_fixture_declared")

	misrouted := editProductGuideRows(t, guide, "companion_avatars", swap("dashboard.companion_sources", "dashboard.companion_soul_dir"))
	misrouted = editProductGuideRows(t, misrouted, "companion_soul", swap("dashboard.companion_soul_dir", "dashboard.companion_sources"))

	for _, tc := range []struct {
		name, guide string
		src         productGuideSource
		want        []string
	}{
		{"missing destination", editProductGuideRows(t, guide, "companion_soul", func(string) string { return "" }), src,
			[]string{"companion/companion_soul", "dashboard.companion_soul_dir"}},
		{"misrouted families", misrouted, src, []string{"dashboard.companion_sources", "dashboard.companion_soul_dir"}},
		{"wrong nav group", editProductGuideRows(t, guide, "scenery", func(line string) string { return strings.Replace(line, "| `appearance` |", "| `companion` |", 1) }), src,
			[]string{"companion/scenery"}},
		{"one shared prefix", editProductGuideRows(t, guide, "companion", swap("dashboard.companion_level", "dashboard.companion_*")), src,
			[]string{"dashboard.companion_mode"}},
		{"stale family", editProductGuideRows(t, guide, "companion_avatars", swap("dashboard.companion_pack", "dashboard.companion_removed")), src,
			[]string{"dashboard.companion_removed", "dashboard.companion_pack "}},
		{"new page", guide, withNav, []string{"workflow/fixture_page"}},
		{"declared without a route", guide, withDeclared, []string{"dashboard.companion_fixture_declared"}},
		// These two add catalog rows and go through the real Settings modules.
		{"new companion family", guide, loadProductGuideSource(t, map[string]any{"key": "dashboard.companion_fixture", "section": "companion"}),
			[]string{"dashboard.companion_fixture maps to []"}},
		{"new catalog section", guide, loadProductGuideSource(t, map[string]any{"key": "fixture.key", "section": "fixture_section"}),
			[]string{"fixture_section", "fixture.key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := strings.Join(productGuideProblems(tc.guide, tc.src), "\n")
			for _, want := range tc.want {
				if !strings.Contains(report, want) {
					t.Errorf("report lacks %q:\n%s", want, report)
				}
			}
		})
	}
}
