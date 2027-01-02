package wsi18n

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// The key sweep: every key a template, script, or Go call site names must be
// in the English table (a key missing from it would render as the key), every
// other table may hold only keys English has, and every English key is used
// somewhere (a table is not a dumping ground). The call forms it scans are
// the only forms the sources use: {{t "k"}}, {{tn "k" n}}, {{tcode "k" x}} in
// templates, wsT("k") and wsTn("k", n) in scripts, and wsi18n.T/Plural(lang,
// "k") in Go. The settings catalog also declares translation IDs for its rows.
var (
	csrKey  = regexp.MustCompile(`["'](wb\.csr\.[a-z0-9_.-]+)["']`)
	tmplKey = regexp.MustCompile(`\{\{-?\s*\(?(?:t|tn|tcode)\s+"([^"]+)"`)
	// A key may also open a parenthesised call inside a pipeline.
	tmplKeyNested = regexp.MustCompile(`\((?:t|tn|tcode)\s+"([^"]+)"`)
	// Every client key starts with ClientPrefix, so a quoted literal that
	// does is a use, whatever expression (a conditional) picks it.
	jsKey = regexp.MustCompile(`"(js\.[a-z0-9_.*-]+[a-z0-9_])"`)
	goKey = regexp.MustCompile(`wsi18n\.(?:T|Plural)\(\s*[A-Za-z_.]+,\s*"([^"]+)"`)
	// Plural keys name the base; the tables hold ".one" and ".other".
	pluralCall = regexp.MustCompile(`(?:\{\{-?\s*tn\s+|\bwsTn\(\s*|wsi18n\.Plural\(\s*[A-Za-z_.]+,\s*)"([^"]+)"`)
	// The shared remote UI looks up source text; the shell supplies a table
	// keyed by the suffix of js.remote.text.*. Quoted parentheses belong to
	// the text, while ternary comparison literals are not lookup values.
	remoteTextCall  = regexp.MustCompile(`\bt\(\s*((?:"(?:[^"\\]|\\.)*"|[^()"])*?)\s*\)`)
	remoteTextValue = regexp.MustCompile(`(?:^|[?:])\s*("(?:[^"\\]|\\.)*")`)
	remoteNavLabel  = regexp.MustCompile(`\bnav\(\s*("(?:[^"\\]|\\.)*")`)
	remoteEnglish   = regexp.MustCompile(`(?s)\bconst\s+english\s*:\s*Record<string,\s*string>\s*=\s*\{(.*?)\};`)
	remoteTextKey   = regexp.MustCompile(`("(?:[^"\\]|\\.)*")\s*:`)
	// dynamicJSKey flags runtime-concatenated or template-interpolated js.*
	// keys that bypass the static jsKey sweep.
	dynamicJSKey = regexp.MustCompile(`(?:"(js\.[^"\n]*)"\s*(?:\+|\.\s*concat\s*\()|'(js\.[^'\n]*)'\s*(?:\+|\.\s*concat\s*\()|` + "`" + `(js\.[^` + "`" + `\n]*)` + "`" + `\s*(?:\+|\.\s*concat\s*\()|` + "`" + `(js\.[^` + "`" + `]*\$\{))`)
	// wsTLiteralCall matches wsT / wsTn calls (bare or receiver-qualified such
	// as window.wsT or host.wsTn) whose entire first argument is a static
	// string or non-interpolated template literal.
	wsTLiteralCall = regexp.MustCompile(`\b(wsTn?)\s*\(\s*(?:"([^"\n]*)"|'([^'\n]*)'|` + "`" + `([^` + "`" + `$]*)` + "`" + `)\s*[,)]`)
)

func remoteUITextKeys(name, source string) ([]string, error) {
	values := map[string]bool{}
	add := func(quoted string) error {
		value, err := strconv.Unquote(quoted)
		if err != nil {
			return err
		}
		values["js.remote.text."+value] = true
		return nil
	}
	for _, call := range remoteTextCall.FindAllStringSubmatch(source, -1) {
		for _, value := range remoteTextValue.FindAllStringSubmatch(call[1], -1) {
			if err := add(value[1]); err != nil {
				return nil, err
			}
		}
	}
	for _, label := range remoteNavLabel.FindAllStringSubmatch(source, -1) {
		if err := add(label[1]); err != nil {
			return nil, err
		}
	}
	if name == "ui-strings.ts" {
		for _, dictionary := range remoteEnglish.FindAllStringSubmatch(source, -1) {
			for _, key := range remoteTextKey.FindAllStringSubmatch(dictionary[1], -1) {
				if err := add(key[1]); err != nil {
					return nil, err
				}
			}
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// sourceRoots are the directories whose templates, scripts, and Go files the
// sweep reads, relative to this package.
var sourceRoots = []string{"../wsdashboard", "../wswhiteboard", "../mcp", "../../frontend/src"}

func usedKeys(t *testing.T) (keys, plural map[string]string) {
	t.Helper()
	keys, plural = map[string]string{}, map[string]string{}
	for _, root := range sourceRoots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			name := info.Name()
			if strings.HasSuffix(name, "_test.go") {
				return nil
			}
			var res []*regexp.Regexp
			switch filepath.Ext(name) {
			case ".tmpl":
				res = []*regexp.Regexp{tmplKey, tmplKeyNested}
			case ".js":
				res = []*regexp.Regexp{jsKey}
			case ".ts":
				if strings.HasSuffix(name, ".test.ts") {
					return nil
				}
				res = []*regexp.Regexp{jsKey}
			case ".json":
				if name != "dashboard-settings-catalog.json" {
					return nil
				}
				res = []*regexp.Regexp{jsKey}
			case ".go":
				res = []*regexp.Regexp{goKey}
			default:
				return nil
			}
			res = append(res, csrKey)
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, re := range res {
				for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
					// pre_effects/dashboard.tmpl is a SHA256-pinned historical fixture that
					// still references the retired OS-theme keys; ignore them only there so
					// any live reintroduction still fails the sweep.
					if filepath.ToSlash(path) == "../wsdashboard/testdata/pre_effects/dashboard.tmpl" &&
						(m[1] == "gear.theme.auto" || m[1] == "gear.theme.auto.sub") {
						continue
					}
					keys[m[1]] = path
				}
			}
			// The timeline derives these hint keys from the selection's mode.
			if name == "dashboard-companion-rig-studio-timeline.js" {
				for _, mode := range []string{"ik", "pole", "look", "prop"} {
					keys["js.companion.rig_studio.hint."+mode] = path
				}
			}
			if filepath.Ext(name) == ".ts" && filepath.Base(filepath.Dir(path)) == "remote-chat" && strings.HasPrefix(name, "ui-") {
				remoteKeys, err := remoteUITextKeys(name, string(raw))
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				for _, key := range remoteKeys {
					keys[key] = path
				}
			}
			for _, m := range pluralCall.FindAllStringSubmatch(string(raw), -1) {
				plural[m[1]] = path
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// A plural call names the base; expand it to the two forms.
	for base, path := range plural {
		delete(keys, base)
		keys[base+".one"] = path
		keys[base+".other"] = path
	}
	// Role descriptions are addressed dynamically by the tier graph.
	roles, err := wsrsrc.TierRoles(os.DirFS("../../../agents-plugin-wsflow/rsrc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range roles {
		keys["js.tiers.playbook."+role.Role+".description"] = "tier-routing role " + role.Role
	}
	// Workflow-mode titles, summaries, and badges are addressed dynamically
	// from the mode registry by ID, like the tier roles above.
	for _, spec := range wsflowmode.List() {
		for _, key := range []string{spec.TitleKey, spec.SummaryKey, spec.BadgeKey} {
			keys[key] = "workflow-mode registry " + string(spec.ID)
		}
	}
	// No tier-routing supplement remains here: 18 of the 20
	// harness/single_source keys now have literal call sites in
	// assets/dashboard-settings-tiers*.js, which the sweep above finds
	// directly. The other two (single_source.preview/.preview_note) have
	// no live consumer and are compatibility exceptions in
	// TestEveryEnglishKeyIsUsed below.
	return keys, plural
}

func TestRemoteUITextKeysFollowLookupInputs(t *testing.T) {
	source := `
const english: Record<string, string> = { "辞書のみ": "Dictionary only" };
t("機器名 (任意)");
t("Text with \"quotes\"");
t(receipt.status === "consumed_by_cli" ? "CLI 受信" : "未受信");
t(tab === "chats" ? "チャット" : tab === "addressbook" ? "連絡先" : "Serve");
t(room.muted ? "音声を有効化" : "ミュート");
nav("ナビ", "+", rail, action);
t(label);
const unrelated = "使われていない文字列";
`
	got, err := remoteUITextKeys("ui-strings.ts", source)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"js.remote.text.辞書のみ", "js.remote.text.機器名 (任意)", `js.remote.text.Text with "quotes"`,
		"js.remote.text.CLI 受信", "js.remote.text.未受信", "js.remote.text.チャット",
		"js.remote.text.連絡先", "js.remote.text.Serve", "js.remote.text.音声を有効化",
		"js.remote.text.ミュート", "js.remote.text.ナビ",
	}
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("remote lookup keys = %q, want %q", got, want)
	}
	withoutDictionary, err := remoteUITextKeys("ui-shell.ts", source)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range withoutDictionary {
		if key == "js.remote.text.辞書のみ" {
			t.Fatal("dictionary keys are only declared by ui-strings.ts")
		}
	}
}

func TestEveryUsedKeyIsInTheEnglishTable(t *testing.T) {
	keys, _ := usedKeys(t)
	if len(keys) < 100 {
		t.Fatalf("the sweep found only %d keys: its patterns or roots are stale", len(keys))
	}
	en := Table(Default)
	var missing []string
	for k, path := range keys {
		if _, ok := en[k]; !ok {
			missing = append(missing, k+" ("+path+")")
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("keys used but missing from tables/en.json:\n%s", strings.Join(missing, "\n"))
	}
}

func TestEveryEnglishKeyIsUsed(t *testing.T) {
	keys, _ := usedKeys(t)
	var unused []string
	for k := range Table(Default) {
		// Retain the former long ETA label for older rendered pages, and
		// deprecated terminal handoff keys until Phase 2 removal
		// (261124-refactor-remove-terminal-handoff).
		if k == nameKey || k == "js.wb.state.eta" ||
			k == "js.lead.handoff" || k == "js.lead.handoff.note" ||
			k == "js.lead.handoff.confirm.one" || k == "js.lead.handoff.confirm.other" {
			continue
		}
		// Compatibility translations retained across the rail/turn UI retirement.
		// Keeping these keys does not re-enable their former controls.
		switch k {
		case "conv.turn.failed",
			"conv.turn.folded",
			"conv.turn.mails.one",
			"conv.turn.mails.other",
			"conv.turn.plain",
			"conv.turn.tools.one",
			"conv.turn.tools.other",
			"conv.turn.wake",
			"js.conv.cluster.mails.one",
			"js.conv.cluster.mails.other",
			"js.conv.cluster.toggle",
			"js.conv.cluster.tools.one",
			"js.conv.cluster.tools.other",
			"js.conv.cluster.turns.one",
			"js.conv.cluster.turns.other",
			"js.rail.menu.star",
			"js.rail.menu.unstar",
			"js.rail.starred",
			// Compatibility translations retained after deprecating compaction.summary_mode in onboarding.
			"js.onboarding.compaction.summary.pooled",
			"js.onboarding.compaction.summary.self",
			"js.onboarding.compaction.summary_mode.desc",
			"js.onboarding.compaction.summary_mode.label",
			// Compatibility translations retained for the retired synthetic
			// single-source preview node (decision 6252): its consumers were
			// removed when the authoritative backend DTO replaced the
			// synthesized preview, but both keys stay in all 11 shipped locale
			// tables under the prerequisite's 20-key contract (the wsdashboard
			// delivery test still pins that count and delivery in every served
			// table). Keeping them does not re-enable the preview UI.
			"js.settings.tier_routing.single_source.preview",
			"js.settings.tier_routing.single_source.preview_note",
			// ac36b9b0c9da (261220-feat-rail-virtual-groups-icon-toggle-dnd-and-density)
			// replaced the pill toggle with icon-only rail.virtual.toggle and removed
			// .vg-hint; explicitly retain rail.virtual.on/off per the ticket decision,
			// and rail.virtual.hint in all 11 shipped locale tables under the project's
			// no-dropped-keys compatibility policy, without restoring the controls.
			"rail.virtual.hint",
			"rail.virtual.off",
			"rail.virtual.on",
			// 261223-feat-window-camera-instant-attach removed the pre-attach
			// capture-note popover from window-camera capture; retain its
			// window-only note keys in all 11 locale tables under the
			// no-dropped-keys compatibility policy (js.camera.note.title and
			// js.camera.note.attach remain live).
			"js.camera.note.reselect",
			"js.camera.note.thumb",
			"js.camera.note.to":
			continue
		}
		if _, ok := keys[k]; !ok {
			unused = append(unused, k)
		}
	}
	sort.Strings(unused)
	if len(unused) > 0 {
		t.Fatalf("keys in tables/en.json that no template, script, or Go call site uses:\n%s", strings.Join(unused, "\n"))
	}
}

// The workflow-mode registry metadata, settings, and live controls
// must be present in every locale's own table. Table
// returns that table with no English fallback, so a missing translation
// cannot pass by borrowing the English text the way a T lookup would.
func TestWorkflowModeKeysInEveryLocaleTable(t *testing.T) {
	keys := []string{
		"js.settings.key.workflow.mode.label",
		"js.settings.key.workflow.mode.description",
		"js.lead.workflow_mode.label",
		"js.lead.workflow_mode.default",
		"js.lead.workflow_mode.plain_hint",
		"js.lead.workflow_prefer_subagent.label",
		"js.lead.workflow_prefer_subagent.description",
		"js.controls.workflow_mode_hint",
		"js.controls.workflow_override",
		"head.workflow_mode.override_title",
		"rail.workflow_mode.override_title",
	}
	for _, spec := range wsflowmode.List() {
		keys = append(keys, spec.TitleKey, spec.SummaryKey, spec.BadgeKey)
	}
	if len(keys) != 17 {
		t.Fatalf("workflow-mode key set = %d keys %q, want 17 (six registry keys, two catalog keys, plus nine control/badge keys)", len(keys), keys)
	}
	langs := Languages()
	if len(langs) != 11 {
		t.Fatalf("Languages() = %d locales, want 11", len(langs))
	}
	for _, lang := range langs {
		table := Table(lang.Code)
		for _, k := range keys {
			if strings.TrimSpace(table[k]) == "" {
				t.Errorf("%s: key %q is missing or empty in its own table", lang.Code, k)
			}
		}
	}
}

func TestOtherTablesHoldOnlyEnglishKeysAndNames(t *testing.T) {
	en := Table(Default)
	for _, l := range Languages() {
		if l.Code == Default {
			continue
		}
		table := Table(l.Code)
		if table[nameKey] == "" {
			t.Errorf("%s: no %s, so the gear menu cannot name it", l.Code, nameKey)
		}
		for k, v := range table {
			if _, ok := en[k]; !ok {
				t.Errorf("%s: key %q is not in the English table", l.Code, k)
			}
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s: key %q is empty", l.Code, k)
			}
		}
	}
}

// Every table holds every English key: the fallback to English keeps a
// missing translation readable, but a page then mixes two languages, so a
// shipped table is complete.
func TestOtherTablesHoldEveryEnglishKey(t *testing.T) {
	en := Table(Default)
	for _, l := range Languages() {
		if l.Code == Default {
			continue
		}
		table := Table(l.Code)
		var missing []string
		for k := range en {
			if _, ok := table[k]; !ok {
				missing = append(missing, k)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			t.Errorf("%s: %d English keys missing:\n%s", l.Code, len(missing), strings.Join(missing, "\n"))
		}
	}
}

// The HUD peek's footer names the streams inside its localized template: the
// page appends nothing to it, so every table carries the whole line.
func TestExecHUDFooterTemplateNamesTheStreams(t *testing.T) {
	for _, l := range Languages() {
		if v := Table(l.Code)["js.xhud.out.tail"]; !strings.Contains(v, "stdout+stderr") {
			t.Errorf("%s: js.xhud.out.tail %q does not carry the stream label", l.Code, v)
		}
	}
	for _, f := range []string{"../wsdashboard/assets/dashboard-exec-hud-peek.js", "../wsdashboard/assets/dashboard-exec-hud-peek-output.js"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"stdout+stderr"`) || strings.Contains(string(raw), `" · stdout`) {
			t.Errorf("%s concatenates the stream label outside the localized template", f)
		}
	}
}

// A translation must keep every placeholder its English text has, and add
// none, or a call site's arguments land in the wrong place.
func TestPlaceholdersMatchEnglish(t *testing.T) {
	ph := regexp.MustCompile(`\{[0-9]+\}`)
	set := func(s string) string {
		found := ph.FindAllString(s, -1)
		sort.Strings(found)
		return strings.Join(found, ",")
	}
	en := Table(Default)
	for _, l := range Languages() {
		if l.Code == Default {
			continue
		}
		for k, v := range Table(l.Code) {
			if set(v) != set(en[k]) {
				t.Errorf("%s: %q has placeholders [%s], English has [%s]", l.Code, k, set(v), set(en[k]))
			}
		}
	}
}

// A count key has both forms in every table that has either.
func TestPluralKeysComeInPairs(t *testing.T) {
	for _, l := range Languages() {
		table := Table(l.Code)
		for k := range table {
			if base, ok := strings.CutSuffix(k, ".one"); ok {
				if _, ok := table[base+".other"]; !ok {
					t.Errorf("%s: %q has no .other form", l.Code, k)
				}
			}
			if base, ok := strings.CutSuffix(k, ".other"); ok {
				if _, ok := table[base+".one"]; !ok {
					t.Errorf("%s: %q has no .one form", l.Code, k)
				}
			}
		}
	}
}

func checkSettingsStrings(keys, table map[string]string) error {
	var missing []string
	for key := range keys {
		if strings.HasPrefix(key, "js.settings.") && strings.TrimSpace(table[key]) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return fmt.Errorf("missing settings strings: %s", strings.Join(missing, ", "))
}

func TestSettingsStringsAreCompleteWithoutFallback(t *testing.T) {
	keys, _ := usedKeys(t)
	for _, lang := range Languages() {
		table := Table(lang.Code)
		if err := checkSettingsStrings(keys, table); err != nil {
			t.Errorf("%s: %v", lang.Code, err)
		}
	}
	table := Table("ko")
	delete(table, "js.settings.context_missing")
	if err := checkSettingsStrings(keys, table); err == nil || !strings.Contains(err.Error(), "js.settings.context_missing") {
		t.Fatalf("missing localized context notice was not reported: %v", err)
	}
}

func TestRelatedAgentLabelsAcrossAllLocales(t *testing.T) {
	if got := len(Languages()); got != 11 {
		t.Fatalf("locale count = %d, want 11", got)
	}
	for _, lang := range Languages() {
		for _, key := range []string{"wb.agents.related", "wb.agents.active", "wb.agents.none", "wb.agents.history", "wb.agents.show_history", "wb.agents.live"} {
			value, ok := Table(lang.Code)[key]
			if !ok || strings.TrimSpace(value) == "" {
				t.Errorf("%s: missing translation for %s", lang.Code, key)
			}
			if lang.Code != Default && value == Table(Default)[key] {
				t.Errorf("%s: untranslated label %s", lang.Code, key)
			}
			if key == "wb.agents.show_history" {
				if strings.Count(value, "{0}") != 1 || strings.Contains(T(lang.Code, key, 3), "{0}") {
					t.Errorf("%s: history count placeholder invalid: %q", lang.Code, value)
				}
			}
		}
	}
}

// The pre-router hint must be present and non-empty in every locale's own
// table (no English fallback), stay a single line without semicolons, and
// drop the stale 3-second and 5-minute budget wording. Exact localized prose is
// intentionally not snapshotted: copyedits must not break this parity gate.
func TestPreRouterHintInEveryLocale(t *testing.T) {
	if got := len(Languages()); got != 11 {
		t.Fatalf("locale count = %d, want 11", got)
	}
	for _, lang := range Languages() {
		value, ok := Table(lang.Code)["js.controls.pre_router_hint"]
		if !ok || strings.TrimSpace(value) == "" {
			t.Errorf("%s: missing js.controls.pre_router_hint in its own table", lang.Code)
			continue
		}
		if strings.ContainsAny(value, "\n\r;；") {
			t.Errorf("%s: pre_router_hint %q must be one line without semicolons", lang.Code, value)
		}
	}
	en := Table(Default)["js.controls.pre_router_hint"]
	for _, stale := range []string{"3 second", "3-second", "5 minute", "5-minute"} {
		if strings.Contains(en, stale) {
			t.Errorf("English pre_router_hint keeps stale %q wording: %q", stale, en)
		}
	}
}

func TestCurlControlKeysInEveryLocale(t *testing.T) {
	keys := []string{
		"js.controls.curl_slots",
		"js.controls.curl_counts",
		"js.controls.curl_shared_title",
		"js.controls.import_unsupported",
		"js.controls.curl_read_only",
	}
	langs := Languages()
	if len(langs) != 11 {
		t.Fatalf("Languages() = %d locales, want 11", len(langs))
	}
	en := Table(Default)
	for _, lang := range langs {
		table := Table(lang.Code)
		for _, k := range keys {
			v := strings.TrimSpace(table[k])
			if v == "" {
				t.Errorf("%s: key %q is missing or empty in its own table", lang.Code, k)
				continue
			}
			if lang.Code != Default && v == en[k] {
				t.Errorf("%s: key %q is untranslated (%q)", lang.Code, k, v)
			}
		}
		if !strings.Contains(table["js.controls.curl_read_only"], "ws/curl") {
			t.Errorf("%s: missing tool name in js.controls.curl_read_only", lang.Code)
		}
		if !strings.Contains(strings.ToLower(table["js.controls.import_unsupported"]), "curl") {
			t.Errorf("%s: js.controls.import_unsupported %q should mention curl", lang.Code, table["js.controls.import_unsupported"])
		}
	}
}

// The split local/remote Computer Use controls (ticket
// 261224-feat-computer-use-remote-ssh-and-toggle-split) must be translated in
// every locale's own table, keep the missing-profile placeholder, and keep the
// literal tool/target and setting names the hints point users at.
func TestComputerUseRemoteControlKeysInEveryLocale(t *testing.T) {
	keys := []string{
		"js.controls.computer_local",
		"js.controls.computer_local_hint",
		"js.controls.computer_remote",
		"js.controls.computer_remote_hint",
		"js.controls.computer_remote_desc",
		"js.controls.computer_remote_profile",
		"js.controls.computer_remote_setup",
		"js.controls.computer_remote_pick",
		"js.controls.computer_remote_missing",
		"js.controls.computer_remote_gone",
		"js.controls.computer_target",
	}
	langs := Languages()
	if len(langs) != 11 {
		t.Fatalf("Languages() = %d locales, want 11", len(langs))
	}
	en := Table(Default)
	for _, lang := range langs {
		table := Table(lang.Code)
		for _, k := range keys {
			v := strings.TrimSpace(table[k])
			if v == "" {
				t.Errorf("%s: key %q is missing or empty in its own table", lang.Code, k)
				continue
			}
			if lang.Code != Default && v == en[k] {
				t.Errorf("%s: key %q is untranslated (%q)", lang.Code, k, v)
			}
		}
		if !strings.Contains(table["js.controls.computer_remote_missing"], "{0}") {
			t.Errorf("%s: js.controls.computer_remote_missing %q lacks the {0} profile placeholder", lang.Code, table["js.controls.computer_remote_missing"])
		}
		desc := table["js.controls.computer_remote_desc"]
		for _, want := range []string{"ws/computer_use", `"remote"`, "gotto-hando --bridge", "SSH"} {
			if !strings.Contains(desc, want) {
				t.Errorf("%s: js.controls.computer_remote_desc %q must mention %s", lang.Code, desc, want)
			}
		}
		if !strings.Contains(table["js.controls.computer_remote_setup"], "exec.lock_profiles") {
			t.Errorf("%s: js.controls.computer_remote_setup %q must name exec.lock_profiles", lang.Code, table["js.controls.computer_remote_setup"])
		}
		target := table["js.controls.computer_target"]
		if !strings.Contains(target, "local") || !strings.Contains(target, "remote") {
			t.Errorf("%s: js.controls.computer_target %q must name both target values", lang.Code, target)
		}
	}
}

func TestHeldSystemOriginLocaleParity(t *testing.T) {
	paths, err := filepath.Glob("tables/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 11 {
		t.Fatalf("locale count = %d", len(paths))
	}
	for _, path := range paths {
		lang := strings.TrimSuffix(filepath.Base(path), ".json")
		value := Table(lang)["origin.system"]
		if strings.TrimSpace(value) == "" {
			t.Errorf("%s lacks origin.system", lang)
		}
		if lang == "en" && value != "system" || lang == "ko" && value != "시스템" {
			t.Errorf("%s origin.system = %q", lang, value)
		}
	}
}

type dynamicKeyAllowEntry struct {
	path      string
	signature string
	reason    string
	expected  []string
}

func dynamicClientKeyAllowlist(t *testing.T) []dynamicKeyAllowEntry {
	t.Helper()
	roles, err := wsrsrc.TierRoles(os.DirFS("../../../agents-plugin-wsflow/rsrc"))
	if err != nil {
		t.Fatal(err)
	}
	roleKeys := make([]string, 0, len(roles))
	for _, role := range roles {
		roleKeys = append(roleKeys, "js.tiers.playbook."+role.Role+".description")
	}

	modeSpecs := wsflowmode.List()
	modeKeys := make([]string, 0, len(modeSpecs))
	for _, spec := range modeSpecs {
		derived := "js.workflow.mode." + string(spec.ID) + ".title"
		if spec.TitleKey != derived {
			t.Fatalf("workflow mode %q TitleKey = %q, want %q", spec.ID, spec.TitleKey, derived)
		}
		modeKeys = append(modeKeys, spec.TitleKey)
	}

	return []dynamicKeyAllowEntry{
		{
			path:      "../wsdashboard/assets/dashboard-settings-tiers-graph.js",
			signature: `"js.tiers.playbook." + node.name + ".description"`,
			reason:    "server-registry-driven: wsrsrc.TierRoles",
			expected:  roleKeys,
		},
		{
			path:      "../../frontend/src/workflow-mode-banner.ts",
			signature: `"js.workflow.mode." + mode + ".title"`,
			reason:    "server-registry-driven: wsflowmode.List()",
			expected:  modeKeys,
		},
	}
}

func collectClientScriptSources(t *testing.T, roots []string) map[string]string {
	t.Helper()
	sources := make(map[string]string)
	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			name := info.Name()
			if info.IsDir() {
				if name == "generated" || name == "testdata" || name == "node_modules" || name == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			ext := filepath.Ext(name)
			if ext != ".js" && ext != ".ts" {
				return nil
			}
			if strings.HasSuffix(name, ".test.js") || strings.HasSuffix(name, ".test.ts") ||
				strings.HasSuffix(name, ".test.cjs") || strings.HasSuffix(name, ".browser.cjs") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sources[filepath.ToSlash(path)] = string(raw)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return sources
}

func lineSpanAt(src string, start, end int) (int, string) {
	lineNo := strings.Count(src[:start], "\n") + 1
	lineStart := strings.LastIndexByte(src[:start], '\n') + 1
	lineEnd := strings.IndexByte(src[end:], '\n')
	if lineEnd < 0 {
		lineEnd = len(src)
	} else {
		lineEnd += end
	}
	return lineNo, src[lineStart:lineEnd]
}

func checkClientScriptSources(sources map[string]string, clientTable map[string]string, allow []dynamicKeyAllowEntry) []string {
	var violations []string
	seenAllow := make(map[string]bool, len(allow))
	for i, entry := range allow {
		if strings.TrimSpace(entry.path) == "" || strings.TrimSpace(entry.signature) == "" || strings.TrimSpace(entry.reason) == "" {
			violations = append(violations, fmt.Sprintf("allowlist[%d]: path, signature, and reason must be non-empty", i))
			continue
		}
		dupKey := entry.path + "\x00" + entry.signature
		if seenAllow[dupKey] {
			violations = append(violations, fmt.Sprintf("duplicate dynamic i18n allowlist entry: %s (%s)", entry.path, entry.signature))
		}
		seenAllow[dupKey] = true
		if len(entry.expected) == 0 {
			violations = append(violations, fmt.Sprintf("allowlist entry %s (%s): expected key list must be non-empty", entry.path, entry.signature))
		}
		for _, k := range entry.expected {
			if !isClientKey(k) {
				violations = append(violations, fmt.Sprintf("allowlist entry %s (%s): expected key %q is not shipped by isClientKey", entry.path, entry.signature, k))
			} else if strings.TrimSpace(clientTable[k]) == "" {
				violations = append(violations, fmt.Sprintf("allowlist entry %s (%s): expected key %q missing from ClientTable(Default)", entry.path, entry.signature, k))
			}
		}
	}

	paths := make([]string, 0, len(sources))
	for p := range sources {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	matched := make([]int, len(allow))
	for _, relPath := range paths {
		src := sources[relPath]
		for _, loc := range dynamicJSKey.FindAllStringIndex(src, -1) {
			lineNo, span := lineSpanAt(src, loc[0], loc[1])
			allowed := false
			for i, entry := range allow {
				if entry.path == relPath && strings.Contains(span, entry.signature) {
					matched[i]++
					allowed = true
					break
				}
			}
			if !allowed {
				violations = append(violations, fmt.Sprintf("%s:%d: unallowlisted dynamic client i18n key construction: %s", relPath, lineNo, strings.TrimSpace(span)))
			}
		}
		for _, m := range wsTLiteralCall.FindAllStringSubmatchIndex(src, -1) {
			fnName := src[m[2]:m[3]]
			var key string
			for _, g := range []int{2, 3, 4} {
				if m[2*g] >= 0 {
					key = src[m[2*g]:m[2*g+1]]
					break
				}
			}
			lineNo := strings.Count(src[:m[0]], "\n") + 1
			if !isClientKey(key) {
				violations = append(violations, fmt.Sprintf("%s:%d: %s(%q) is not shipped by isClientKey", relPath, lineNo, fnName, key))
				continue
			}
			if fnName == "wsTn" {
				if strings.TrimSpace(clientTable[key+".one"]) == "" || strings.TrimSpace(clientTable[key+".other"]) == "" {
					violations = append(violations, fmt.Sprintf("%s:%d: %s(%q) missing .one/.other in ClientTable(Default)", relPath, lineNo, fnName, key))
				}
				continue
			}
			if strings.TrimSpace(clientTable[key]) == "" {
				violations = append(violations, fmt.Sprintf("%s:%d: %s(%q) missing from ClientTable(Default)", relPath, lineNo, fnName, key))
			}
		}
	}

	for i, entry := range allow {
		if matched[i] == 0 {
			violations = append(violations, fmt.Sprintf("stale dynamic i18n allowlist entry: %s (%s) matched 0 sites", entry.path, entry.signature))
		}
	}
	sort.Strings(violations)
	return violations
}

// Guard 4: reject unallowlisted dynamic js.* key construction and any literal
// wsT/wsTn call whose key is not shipped by isClientKey or is absent from
// ClientTable(Default), while continuing to allow static-literal ternaries,
// const-map lookups, and thin t(key) wrappers scanned by jsKey.
func TestClientScriptKeyGuard(t *testing.T) {
	sources := collectClientScriptSources(t, sourceRoots)
	if len(sources) < 50 {
		t.Fatalf("client script scan found only %d files: sourceRoots may be stale", len(sources))
	}
	allow := dynamicClientKeyAllowlist(t)
	if violations := checkClientScriptSources(sources, ClientTable(Default), allow); len(violations) > 0 {
		t.Fatalf("client script i18n key guard violations:\n%s", strings.Join(violations, "\n"))
	}
}

func TestClientScriptKeyGuardSynthetic(t *testing.T) {
	table := map[string]string{
		"js.a":                    "Alpha",
		"js.b":                    "Beta",
		"js.count.one":            "{0} item",
		"js.count.other":          "{0} items",
		"js.half.one":             "{0} half",
		"js.role.alpha.desc":      "Alpha role",
		"wb.csr.conflict_settled": "Settled",
	}

	t.Run("rejects dynamic double-quote, single-quote, concat, and template-literal js keys", func(t *testing.T) {
		sources := map[string]string{
			"a.js": `
const x = wsT("js.foo." + name);
const y = wsT('js.bar.' + name);
const z = wsT(` + "`js.baz.${name}`" + `);
const w = wsT("js.qux.".concat(name));
`,
		}
		got := checkClientScriptSources(sources, table, nil)
		if len(got) != 4 {
			t.Fatalf("got %d violations %q, want 4", len(got), got)
		}
		for _, want := range []string{`"js.foo." + name`, `'js.bar.' + name`, "`js.baz.${name}`", `"js.qux.".concat(name)`} {
			found := false
			for _, v := range got {
				if strings.Contains(v, want) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("violations %q missing %q", got, want)
			}
		}
	})

	t.Run("fails closed on stale or drifted allowlist entries and missing expected keys", func(t *testing.T) {
		allow := []dynamicKeyAllowEntry{
			{
				path:      "gone.js",
				signature: `"js.role." + r + ".desc"`,
				reason:    "registry-driven",
				expected:  []string{"js.role.alpha.desc"},
			},
			{
				path:      "present.js",
				signature: `"js.role." + r + ".desc"`,
				reason:    "registry-driven",
				expected:  []string{"js.role.missing.desc"},
			},
		}
		sources := map[string]string{
			"present.js": `const k = "js.role." + r + ".desc"; wsT(k);`,
		}
		got := checkClientScriptSources(sources, table, allow)
		if len(got) != 2 {
			t.Fatalf("got %d violations %q, want 2 (stale entry + missing expected key)", len(got), got)
		}
		joined := strings.Join(got, "\n")
		if !strings.Contains(joined, "stale dynamic i18n allowlist entry: gone.js") {
			t.Errorf("missing stale allowlist violation: %s", joined)
		}
		if !strings.Contains(joined, `expected key "js.role.missing.desc" missing from ClientTable(Default)`) {
			t.Errorf("missing expected-key violation: %s", joined)
		}
	})

	t.Run("rejects non-isClientKey literals and missing wsT/wsTn client keys", func(t *testing.T) {
		sources := map[string]string{
			"bad.ts": `
const a = wsT("non.client.key");
const b = window.wsT('another.non.client');
const c = wsT(` + "`static.non.client`" + `);
const d = wsT("js.does.not.exist");
const e = wsTn("js.missing.plural", n);
const f = host.wsTn("js.half", n);
`,
		}
		got := checkClientScriptSources(sources, table, nil)
		if len(got) != 6 {
			t.Fatalf("got %d violations %q, want 6", len(got), got)
		}
		joined := strings.Join(got, "\n")
		for _, want := range []string{
			`wsT("non.client.key") is not shipped by isClientKey`,
			`wsT("another.non.client") is not shipped by isClientKey`,
			`wsT("static.non.client") is not shipped by isClientKey`,
			`wsT("js.does.not.exist") missing from ClientTable(Default)`,
			`wsTn("js.missing.plural") missing .one/.other in ClientTable(Default)`,
			`wsTn("js.half") missing .one/.other in ClientTable(Default)`,
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("missing violation %q in:\n%s", want, joined)
			}
		}
	})

	t.Run("allows static ternaries, const maps, thin wrappers, valid client keys, and allowlisted dynamic sites", func(t *testing.T) {
		allow := []dynamicKeyAllowEntry{
			{
				path:      "ok.ts",
				signature: `"js.role." + role + ".desc"`,
				reason:    "registry-driven",
				expected:  []string{"js.role.alpha.desc"},
			},
		}
		sources := map[string]string{
			"ok.ts": `
const MAP = { a: "js.a", b: "js.b" };
function t(key: string) { return window.wsT(key); }
const s1 = wsT(ok ? "js.a" : "js.b");
const s2 = wsT(MAP[kind]);
const s3 = t("js.a");
const s4 = wsT("js.a");
const s5 = window.wsT("wb.csr.conflict_settled");
const s6 = wsTn("js.count", n);
const s7 = wsT("js.role." + role + ".desc");
const prefix = "js.remote.text.";
const check = val.startsWith('js.extchat.');
`,
		}
		if got := checkClientScriptSources(sources, table, allow); len(got) != 0 {
			t.Fatalf("unexpected violations on valid code:\n%s", strings.Join(got, "\n"))
		}
	})
}
