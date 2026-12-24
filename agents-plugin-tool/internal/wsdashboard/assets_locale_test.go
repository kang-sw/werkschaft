package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

// dashboardAssetIDPayload and hashDashboardAssetIDPayload are the
// pre-streaming materializing builders, kept test-only as the parity
// oracle for assetID (the heavy asset-ID probes share them).
func dashboardAssetIDPayload(data pageAssetsData, source string) []byte {
	data.InlineScript = ""
	raw, _ := json.Marshal(data)
	raw = append(raw, source...)
	for _, l := range wsi18n.Languages() {
		raw = append(raw, wsi18n.Script(l.Code)...)
	}
	return raw
}

func hashDashboardAssetIDPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:8])
}

const localeProbeSource = `{{define "probe"}}{{lang}}|{{t "lang.name"}}{{end}}`

func parseLocaleProbe(t *testing.T, lang string) *template.Template {
	t.Helper()
	tmpl := template.New("dashboard").Funcs(pageFuncs(lang, map[string]bool{}))
	if _, err := tmpl.New("dashboard.tmpl").Parse(localeProbeSource); err != nil {
		t.Fatalf("parse probe template for %q: %v", lang, err)
	}
	return tmpl
}

func TestDashboardTemplateLazyMemoFallbacks(t *testing.T) {
	a := &dashboardAssets{
		tmpl:       parseLocaleProbe(t, wsi18n.Default),
		tmplSource: localeProbeSource,
		tmplIcons:  map[string]bool{},
	}
	// Only an exact table code gets its own set: the default, empty,
	// unsupported and mixed-case codes all render the default set.
	for _, lang := range []string{wsi18n.Default, "", "zz", "EN", "KO", "zh-hant"} {
		if got := a.templateFor(lang); got != a.tmpl {
			t.Errorf("templateFor(%q) = %p, want the default set %p", lang, got, a.tmpl)
		}
	}
	if len(a.tmpls) != 0 {
		t.Fatalf("default/unsupported calls memoized %d locales, want none", len(a.tmpls))
	}
	ko := a.templateFor("ko")
	if ko == nil || ko == a.tmpl {
		t.Fatalf("templateFor(ko) = %p, want a lazily parsed non-default set", ko)
	}
	if got := a.templateFor("KO"); got != a.tmpl {
		t.Fatal("mixed-case KO must stay default even with ko memoized")
	}
	if got := a.templateFor("ko"); got != ko {
		t.Fatalf("templateFor(ko) second call = %p, want memoized %p", got, ko)
	}
	// A language sliced out of a large caller buffer resolves to the same
	// memo entry; the stored key is the cold-parse clone, not that slice.
	big := strings.Repeat("x", 4096) + "ja" + strings.Repeat("y", 4096)
	ja := a.templateFor(big[4096:4098])
	if got := a.templateFor("ja"); ja == nil || got != ja {
		t.Fatalf("buffer-sliced ja = %p, want the memoized ja set %p", got, ja)
	}
}

// Fixtures that pre-seed tmpls without retained source (the server-timing
// harness) keep working: seeded locales serve from the memo, everything
// else falls back to the default set.
func TestDashboardTemplateEmptySourceFixture(t *testing.T) {
	def := parseLocaleProbe(t, wsi18n.Default)
	preset := parseLocaleProbe(t, "ko")
	a := &dashboardAssets{tmpl: def, tmpls: map[string]*template.Template{"ko": preset}}
	for _, tc := range []struct {
		lang string
		want *template.Template
	}{
		{"ko", preset},
		{"ja", def},
		{"en", def},
		{"KO", def},
	} {
		if got := a.templateFor(tc.lang); got != tc.want {
			t.Errorf("templateFor(%q) = %p, want %p", tc.lang, got, tc.want)
		}
	}
}

func TestDashboardTemplateParseFailureFallsBack(t *testing.T) {
	def := parseLocaleProbe(t, wsi18n.Default)
	a := &dashboardAssets{
		tmpl:       def,
		tmplSource: `{{define "probe"}}{{if}}{{end}}`,
		tmplIcons:  map[string]bool{},
	}
	for i := 0; i < 2; i++ {
		if got := a.templateFor("ko"); got != def {
			t.Fatalf("call %d: templateFor(ko) on unparseable source = %p, want the default set %p", i, got, def)
		}
	}
	if len(a.tmpls) != 0 {
		t.Fatalf("failed parses memoized %d locales, want none", len(a.tmpls))
	}
}

func TestDashboardTemplateConcurrentColdStart(t *testing.T) {
	a := &dashboardAssets{
		tmpl:       parseLocaleProbe(t, wsi18n.Default),
		tmplSource: localeProbeSource,
		tmplIcons:  map[string]bool{},
	}
	langs := []string{"ko", "ja", "en", "", "zz", "KO", "zh-hant"}
	const workers = 32
	results := make([][]*template.Template, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			mine := make([]*template.Template, len(langs))
			for i := 0; i < 50; i++ {
				for j, lang := range langs {
					mine[j] = a.templateFor(lang)
				}
			}
			results[w] = mine
		}(w)
	}
	close(start)
	wg.Wait()
	// One comparison pass after joining: every worker must have observed
	// the same set per language, with only ko and ja off the default.
	for w := 1; w < workers; w++ {
		for j, lang := range langs {
			if results[w][j] != results[0][j] {
				t.Fatalf("worker %d templateFor(%q) = %p, want worker 0's %p", w, lang, results[w][j], results[0][j])
			}
		}
	}
	for j, lang := range langs {
		got := results[0][j]
		if lang == "ko" || lang == "ja" {
			if got == nil || got == a.tmpl {
				t.Fatalf("templateFor(%q) = %p, want a lazily parsed non-default set", lang, got)
			}
		} else if got != a.tmpl {
			t.Fatalf("templateFor(%q) = %p, want the default set %p", lang, got, a.tmpl)
		}
	}
	if results[0][0] == results[0][1] {
		t.Fatal("cold start memoized one set for both ko and ja")
	}
}

// A broken dashboard template fails the build at startup: the default
// locale still parses eagerly.
func TestDashboardTemplateStartupFailureSurfaces(t *testing.T) {
	read := func(name string) ([]byte, error) {
		if name == "dashboard.tmpl" {
			return []byte(`{{define "dashboard"}}{{if}}`), nil
		}
		return embeddedDashboardAsset(name)
	}
	if _, err := buildDashboardAssets(wsdevassets.Embedded(), read); err == nil {
		t.Fatal("buildDashboardAssets with a broken dashboard.tmpl must fail")
	}
}

func TestDashboardAssetIDMatchesMaterializingOracle(t *testing.T) {
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	if a.tmpl == nil {
		t.Fatal("fresh build has no default template")
	}
	if len(a.tmpls) != 0 {
		t.Fatalf("fresh build parsed %d lazy locales eagerly, want none", len(a.tmpls))
	}
	if got := a.templateFor("en"); got != a.tmpl {
		t.Fatalf("templateFor(en) = %p, want the eager default %p", got, a.tmpl)
	}
	source := dashboardTemplateSource(func(name string) string {
		raw, err := embeddedDashboardAsset(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(raw)
	})
	if got := hashDashboardAssetIDPayload(dashboardAssetIDPayload(a.data, source)); got != a.data.ID {
		t.Fatalf("streaming assetID = %q, materializing oracle = %q", a.data.ID, got)
	}

	// InlineScript stays excluded (derived from Script), and the oracle
	// agrees on synthetic data too.
	data := pageAssetsData{Script: template.JS("script-body"), InlineScript: template.JS("derived"), CSS: template.CSS("css")}
	id := assetID(data, "tmpl-src")
	if want := hashDashboardAssetIDPayload(dashboardAssetIDPayload(data, "tmpl-src")); id != want {
		t.Fatalf("assetID = %q, oracle = %q", id, want)
	}
	data.InlineScript = template.JS("changed-derived")
	if got := assetID(data, "tmpl-src"); got != id {
		t.Fatalf("InlineScript change moved the ID: %q, want %q", got, id)
	}
	data.Script = template.JS("script-v2")
	if got := assetID(data, "tmpl-src"); got == id {
		t.Fatal("Script change kept the ID")
	}
}

// Lazily parsed locales render the real config-settings page
// byte-identically to eagerly parsed reference sets, for every language.
func TestDashboardTemplateRenderingParityAcrossLocales(t *testing.T) {
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	data := settingsPageData{Assets: a.data, Theme: "dark", HasAccount: true, XtermFile: a.data.FrameXtermFile}
	render := func(tmpl *template.Template) string {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "config-settings", data); err != nil {
			t.Fatalf("execute config-settings: %v", err)
		}
		return buf.String()
	}
	for _, l := range wsi18n.Languages() {
		lazy := a.templateFor(l.Code)
		got := render(lazy)
		ref, err := parseDashboardTemplate(l.Code, a.tmplSource, a.tmplIcons)
		if err != nil {
			t.Fatalf("parse %s reference: %v", l.Code, err)
		}
		if want := render(ref); got != want {
			t.Errorf("%s config-settings = %d bytes, eager reference = %d bytes", l.Code, len(got), len(want))
		}
		if again := a.templateFor(l.Code); again != lazy {
			t.Errorf("templateFor(%s) second call = %p, want memoized %p", l.Code, again, lazy)
		}
	}
	if len(a.tmpls) != len(wsi18n.Languages())-1 {
		t.Fatalf("memo holds %d locales, want every non-default language (%d)", len(a.tmpls), len(wsi18n.Languages())-1)
	}
}
