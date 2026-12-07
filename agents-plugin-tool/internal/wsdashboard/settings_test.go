package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestRootWithoutSessionsKeepsEmptySelectionAndSettings(t *testing.T) {
	d := startIndexedDaemon(t, t.TempDir(), newPageFake(), time.Hour)
	base := endpointURL(d.Endpoint(), "")
	code, shell := get(t, base+"/")
	if code != http.StatusOK || !strings.Contains(shell, `data-rid=""`) {
		t.Fatalf("empty root = %d, not an empty selection", code)
	}
	assertSettingsOwner(t, shell, true)
	if !strings.Contains(shell, `<span class="gn">Saved in this browser.<span class="meta settings-version">v`+d.Endpoint().Version+`</span><a class="d-settings-github" href="https://github.com/`+releaseRepository+`" target="_blank" rel="noopener noreferrer" aria-label="GitHub repository" title="GitHub repository"><svg `) {
		t.Error("Settings footer lacks the version followed by the GitHub repository link at the right end of the saved notice row")
	}
	code, frame := get(t, base+"/?frame=1")
	if code != http.StatusOK || mainPanel(frame) == "" || strings.Contains(mainPanel(frame), `data-region="sessions"`) || strings.Contains(mainPanel(frame), `href="/s/`) || strings.Contains(mainPanel(frame), `data-rid="`) || strings.Contains(frame, `data-region="sessions"`) {
		t.Fatalf("empty root frame = %d, main carries session content or is missing", code)
	}
	for _, path := range []string{"/s/", "/s/INVALID", "/s/missing", "/s/missing?frame=1"} {
		if code, _ := get(t, base+path); code != http.StatusNotFound {
			t.Errorf("%s = %d, want independent missing/invalid-session handling", path, code)
		}
	}
}

func TestSettingsVersionFooterStyleKeepsNoticeAndVersionInline(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		`.gmenu .gn { display: flex;`,
		`white-space: nowrap;`,
		`.gmenu .gn .settings-version { margin-left: auto; flex: none; }`,
		`.gmenu .gn .d-settings-github { flex: none;`,
		`.gmenu .gn .d-settings-github:hover, .gmenu .gn .d-settings-github:focus-visible { color: var(--wb-fg); }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard.css lacks Settings footer rule %q", want)
		}
	}
}

func TestSettingsModalFlexHeightChainAndNonShrinkingCards(t *testing.T) {
	css := mustAsset(t, "dashboard-settings.css")
	for _, want := range []string{
		":root[data-settings-modal] .dbody {\n  display: flex;\n  flex: 1 1 0;\n  min-height: 0;",
		".scontent {\n  flex: 1 1 0;\n  min-width: 0;\n  min-height: 0;",
		".scontent > * { flex: none; }",
		".klist { display: flex; flex-direction: column; gap: 9px; flex: none; }",
		".klist > * { flex: none; }",
		"[data-settings-view] .sgroup {\n  flex: none;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-settings.css lacks flex-height/non-shrink contract %q", want)
		}
	}
}

func TestSettingsTierHarnessGridThreePlusTwo(t *testing.T) {
	css := mustAsset(t, "dashboard-settings.css")
	for _, want := range []string{
		".tier-htabs {\n  display: grid;\n  grid-template-columns: repeat(4, minmax(0, 1fr));",
		"@media (min-width: 681px) {",
		".tier-htabs:has(> .tier-htab:nth-child(5):last-child) {\n    grid-template-columns: repeat(6, minmax(0, 1fr));",
		".tier-htabs:has(> .tier-htab:nth-child(5):last-child) > .tier-htab:nth-child(-n+3) {\n    grid-column: span 2;",
		".tier-htabs:has(> .tier-htab:nth-child(5):last-child) > .tier-htab:nth-child(n+4) {\n    grid-column: span 3;",
		"@media (max-width: 680px) {\n  .tier-htabs { grid-template-columns: repeat(2, minmax(0, 1fr)); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-settings.css lacks 3+2 harness grid contract %q", want)
		}
	}
}

func TestTierRoutingGraphScrollsHorizontallyOnly(t *testing.T) {
	css := mustAsset(t, "dashboard-settings-tiers-graph.css")
	start := strings.Index(css, ".tr-card .gscroll {")
	if start < 0 {
		t.Fatal("dashboard-settings-tiers-graph.css missing .tr-card .gscroll rule")
	}
	end := strings.Index(css[start:], "}")
	if end < 0 {
		t.Fatal("dashboard-settings-tiers-graph.css has unterminated .tr-card .gscroll rule")
	}
	rule := css[start : start+end+1]
	for _, want := range []string{"overflow-x: auto;", "overflow-y: hidden;"} {
		if !strings.Contains(rule, want) {
			t.Errorf(".gscroll rule %q lacks %q", rule, want)
		}
	}
	for _, forbid := range []string{"overflow: auto", "overflow-y: auto", "overflow-y: scroll", "max-height"} {
		if strings.Contains(rule, forbid) {
			t.Errorf(".gscroll rule %q must not contain %q", rule, forbid)
		}
	}
}

// Option A reserves names a full column and defines destination hues in each
// theme; the browser acceptance additionally measures every rendered name.
func TestTierRoutingOptionADestinationTokensAndColumnBudget(t *testing.T) {
	tokens := mustAsset(t, "dashboard-settings-tiers-tokens.css")
	for _, theme := range []string{":root {", `:root:not([data-theme="light"]) {`, `:root[data-theme="dark"] {`} {
		start := strings.Index(tokens, theme)
		if start < 0 {
			t.Fatalf("missing destination theme %q", theme)
		}
		end := strings.Index(tokens[start:], "}")
		if end < 0 {
			t.Fatalf("unterminated destination theme %q", theme)
		}
		rule := tokens[start : start+end]
		for _, dest := range []string{"caller", "lead", "codex", "claude", "agy", "pi-rpc", "werk", "bundle", "other"} {
			if !strings.Contains(rule, "--tr-d-"+dest+": #") {
				t.Errorf("theme %q lacks destination %q", theme, dest)
			}
		}
	}
	graph := mustAsset(t, "dashboard-settings-tiers-graph.js")
	for _, want := range []string{"minmax(232px, 1fr)", "plan.max * 232 + 200 + plan.max * 34 + 28"} {
		if !strings.Contains(graph, want) {
			t.Errorf("Option A column budget lacks %q", want)
		}
	}
	css := mustAsset(t, "dashboard-settings-tiers-graph.css")
	for _, want := range []string{"overflow-x: auto;", "overflow-y: hidden;", "gap: 0 34px;"} {
		if !strings.Contains(css, want) {
			t.Errorf("Option A horizontal canvas lacks %q", want)
		}
	}
}

// Every selector of the tier routing stylesheets stays under .tr-card (or the
// drag-state body class) so the editor cannot restyle the settings page, and
// every inspector floats without reserving graph space at any viewport width.
func TestTierRoutingStylesAreScoped(t *testing.T) {
	for _, name := range []string{"dashboard-settings-tiers.css", "dashboard-settings-tiers-graph.css", "dashboard-settings-tiers-bundle.css"} {
		for _, selector := range ruleSelectors(mustAsset(t, name)) {
			if !strings.HasPrefix(selector, ".tr-card") && !strings.HasPrefix(selector, "body.tr-dragging") {
				t.Errorf("%s has an unscoped selector: %.80s", name, selector)
			}
		}
	}
	css := mustAsset(t, "dashboard-settings-tiers.css")
	for _, want := range []string{"position: fixed; z-index: 3500;", "overflow-y: auto;", "width: min(360px, calc(100vw - 16px));", "background: var(--wb-card); border-radius: 10px;", "var(--wb-shadow-hi), inset 0 0 0 1px var(--wb-line)", "prefers-reduced-motion"} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-settings-tiers.css lacks %q", want)
		}
	}
	for _, forbid := range []string{".has-insp", "290px", "min(40vh, 330px)"} {
		if strings.Contains(css, forbid) {
			t.Errorf("floating inspectors must not reserve graph space: %q", forbid)
		}
	}
	graphCSS := mustAsset(t, "dashboard-settings-tiers-graph.css")
	if !strings.Contains(graphCSS, ".tr-card .stage-wrap { display: grid; grid-template-columns: minmax(0, 1fr);") {
		t.Error("Tier Routing graph must always use a single full-width column")
	}
}

// Settings and the tutorial embed must ship the same bundle modules in dependency order.
func TestTierRoutingBundleAssetAssembly(t *testing.T) {
	assets, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	css := []string{"dashboard-settings-tiers.css", "dashboard-settings-tiers-graph.css", "dashboard-settings-tiers-bundle.css"}
	script := []string{"dashboard-settings-combobox.js", "dashboard-settings-tiers-model.js", "dashboard-settings-tiers-bundle-ops.js", "dashboard-settings-tiers-graph.js", "dashboard-settings-tiers-bundle-matrix.js", "dashboard-settings-tiers-bundle-modal.js", "dashboard-settings-tiers-tip.js", "dashboard-settings-tiers-drag.js", "dashboard-settings-tiers-inspector.js", "dashboard-settings-tiers.js"}
	for _, assembly := range []struct {
		name   string
		source string
		files  []string
	}{
		{"tierRoutingCSS", assets.tierRoutingCSS, css},
		{"SettingsCSS", string(assets.data.SettingsCSS), css},
		{"tierRoutingScript", assets.tierRoutingScript, script},
		{"SettingsScript", string(assets.data.SettingsScript), script},
	} {
		t.Run(assembly.name, func(t *testing.T) {
			lastEnd := 0
			for _, name := range assembly.files {
				source := mustAsset(t, name)
				index := strings.Index(assembly.source, source)
				if index < lastEnd {
					t.Fatalf("%s missing or out of order in %s", name, assembly.name)
				}
				lastEnd = index + len(source)
			}
		})
	}
}

// ruleSelectors lists every comma-separated selector of the style rules in
// css, at any depth of @media, but not the step names inside @keyframes.
func ruleSelectors(css string) []string {
	var out []string
	var prelude strings.Builder
	var kinds []string
	for i := 0; i < len(css); i++ {
		switch c := css[i]; {
		case c == '/' && i+1 < len(css) && css[i+1] == '*':
			end := strings.Index(css[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 3
		case c == '{':
			head := strings.TrimSpace(prelude.String())
			prelude.Reset()
			switch {
			case strings.HasPrefix(head, "@"):
				kinds = append(kinds, map[bool]string{true: "keyframes", false: "block"}[strings.Contains(head, "keyframes")])
			case len(kinds) > 0 && kinds[len(kinds)-1] == "keyframes":
				kinds = append(kinds, "step")
			default:
				for _, selector := range strings.Split(head, ",") {
					out = append(out, strings.TrimSpace(selector))
				}
				kinds = append(kinds, "rule")
			}
		case c == '}':
			prelude.Reset()
			if len(kinds) > 0 {
				kinds = kinds[:len(kinds)-1]
			}
		case c == ';':
			prelude.Reset()
		default:
			prelude.WriteByte(c)
		}
	}
	return out
}

// The footer link, launcher download destinations, and plugin manifest links
// name one repository: the daemon restates runtime.json's release_repository
// (see releaseRepository).
func TestSettingsGitHubLinkMatchesReleaseDestinations(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	const expectedReleaseRepository = "kang-sw/werkschaft"
	if releaseRepository != expectedReleaseRepository {
		t.Fatalf("releaseRepository = %q, want %q", releaseRepository, expectedReleaseRepository)
	}
	expectedURL := "https://github.com/" + expectedReleaseRepository

	for _, path := range []string{
		"agents-plugin-wsflow/runtime.json",
	} {
		raw, err := os.ReadFile(filepath.Join(repoRoot, path))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var contract struct {
			ReleaseRepository string `json:"release_repository"`
		}
		if err := json.Unmarshal(raw, &contract); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if contract.ReleaseRepository != expectedReleaseRepository {
			t.Errorf("%s release_repository = %q, want %q", path, contract.ReleaseRepository, expectedReleaseRepository)
		}
	}

	for _, path := range []string{
		"agents-plugin-wsflow/.codex-plugin/plugin.json",
		"agents-plugin-wsflow/.claude-plugin/plugin.json",
	} {
		raw, err := os.ReadFile(filepath.Join(repoRoot, path))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var manifest struct {
			Repository string `json:"repository"`
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if manifest.Repository != expectedURL {
			t.Errorf("%s repository = %q, want %q", path, manifest.Repository, expectedURL)
		}
	}
}

// Opt in with an already cached Playwright module and browser. Both daemons
// own temporary stores/listeners; usage is fulfilled by the browser fixture.
func TestSettingsAndEmptyRootBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := startPageFixture(t)
	empty := startIndexedDaemon(t, t.TempDir(), newPageFake(), time.Hour)
	cmd := exec.Command("node", "testdata/settings-root.browser.cjs", f.base, endpointURL(empty.Endpoint(), ""))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Settings/root browser: %v", err)
	}
}
