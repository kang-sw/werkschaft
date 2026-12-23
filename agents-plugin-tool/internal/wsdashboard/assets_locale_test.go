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
// oracle for assetID: they build the whole payload in memory exactly as
// production did, so a streaming regression shows up as an ID mismatch
// here (and in the heavy asset-ID probes that share these helpers).
func dashboardAssetIDPayload(data pageAssetsData, source string) []byte {
	// InlineScript is derived from Script, and ScriptSourceMap carries the
	// hash of its exact normalized bytes. Avoid encoding that large copy twice.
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

const localeProbeSource = `{{define "probe"}}{{lang}}|{{t "lang.name"}}|{{tn "batch.calls" 4}}{{end}}`

func parseLocaleProbe(t *testing.T, lang, source string) *template.Template {
	t.Helper()
	tmpl := template.New("dashboard").Funcs(pageFuncs(lang, map[string]bool{}))
	if _, err := tmpl.New("dashboard.tmpl").Parse(source); err != nil {
		t.Fatalf("parse probe template for %q: %v", lang, err)
	}
	return tmpl
}

func renderLocaleProbe(t *testing.T, tmpl *template.Template) string {
	t.Helper()
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "probe", nil); err != nil {
		t.Fatalf("execute probe: %v", err)
	}
	return buf.String()
}

func TestDashboardTemplateLazyMemoFallbacks(t *testing.T) {
	a := &dashboardAssets{
		tmpl:       parseLocaleProbe(t, wsi18n.Default, localeProbeSource),
		tmplSource: localeProbeSource,
		tmplIcons:  map[string]bool{},
	}
	for _, lang := range []string{wsi18n.Default, "", "zz", "EN"} {
		if got := a.templateFor(lang); got != a.tmpl {
			t.Errorf("templateFor(%q) must be the default set, got %p want %p", lang, got, a.tmpl)
		}
	}
	if len(a.tmpls) != 0 {
		t.Fatalf("default/unsupported calls memoized %d locales, want none", len(a.tmpls))
	}

	ko := a.templateFor("ko")
	if ko == nil || ko == a.tmpl {
		t.Fatalf("templateFor(ko) = %p, want a lazily parsed non-default set", ko)
	}
	if got := a.templateFor("KO"); got != ko {
		t.Fatal("templateFor(KO) must share the normalized ko memo entry")
	}
	// A language sliced out of a large caller buffer resolves to the same
	// memo entry; the stored key is the canonical code, not that slice.
	big := strings.Repeat("x", 4096) + "ja" + strings.Repeat("y", 4096)
	ja := a.templateFor(big[4096:4098])
	if got := a.templateFor("ja"); ja == nil || got != ja {
		t.Fatalf("buffer-sliced ja = %p, want the memoized ja set %p", got, ja)
	}
	want := "ko|" + wsi18n.T("ko", "lang.name") + "|" + wsi18n.Plural("ko", "batch.calls", 4)
	if got := renderLocaleProbe(t, ko); got != want {
		t.Fatalf("ko probe = %q, want %q", got, want)
	}
}

// Fixtures that pre-seed tmpls without retained source (the server-timing
// harness) keep working: seeded locales serve from the memo, everything
// else falls back to the default set.
func TestDashboardTemplateEmptySourceFixture(t *testing.T) {
	def := parseLocaleProbe(t, wsi18n.Default, localeProbeSource)
	preset := parseLocaleProbe(t, "ko", localeProbeSource)
	a := &dashboardAssets{tmpl: def, tmpls: map[string]*template.Template{"ko": preset}}
	if got := a.templateFor("ko"); got != preset {
		t.Fatalf("templateFor(ko) = %p, want the pre-seeded set %p", got, preset)
	}
	if got := a.templateFor("ja"); got != def {
		t.Fatalf("templateFor(ja) without source = %p, want the default set %p", got, def)
	}
	if got := a.templateFor("en"); got != def {
		t.Fatalf("templateFor(en) = %p, want the default set %p", got, def)
	}
}

func TestDashboardTemplateParseFailureFallsBack(t *testing.T) {
	def := parseLocaleProbe(t, wsi18n.Default, localeProbeSource)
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
		tmpl:       parseLocaleProbe(t, wsi18n.Default, localeProbeSource),
		tmplSource: localeProbeSource,
		tmplIcons:  map[string]bool{},
	}
	const workers = 32
	type seen struct{ ko, ja, def *template.Template }
	results := make([]seen, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			var mine seen
			for i := 0; i < 50; i++ {
				for _, lang := range []string{"ko", "KO", "ja", "en", "", "zz"} {
					got := a.templateFor(lang)
					switch lang {
					case "ko", "KO":
						if mine.ko == nil {
							mine.ko = got
						} else if got != mine.ko {
							t.Errorf("worker %d: %q gave a second ko set", w, lang)
							return
						}
					case "ja":
						if mine.ja == nil {
							mine.ja = got
						} else if got != mine.ja {
							t.Errorf("worker %d: %q gave a second ja set", w, lang)
							return
						}
					default:
						if got != a.tmpl {
							t.Errorf("worker %d: %q must be the default set", w, lang)
							return
						}
						mine.def = got
					}
				}
			}
			// Concurrent execution on the cold-parsed set must render the
			// same localized probe for everyone.
			var buf bytes.Buffer
			if err := mine.ko.ExecuteTemplate(&buf, "probe", nil); err != nil {
				t.Errorf("worker %d: execute ko probe: %v", w, err)
				return
			}
			if want := "ko|" + wsi18n.T("ko", "lang.name") + "|" + wsi18n.Plural("ko", "batch.calls", 4); buf.String() != want {
				t.Errorf("worker %d: ko probe = %q, want %q", w, buf.String(), want)
			}
			results[w] = mine
		}(w)
	}
	close(start)
	wg.Wait()
	for w := 1; w < workers; w++ {
		if results[w] != results[0] {
			t.Fatalf("worker %d memoized different sets than worker 0", w)
		}
	}
	if results[0].ko == nil || results[0].ja == nil || results[0].ko == results[0].ja {
		t.Fatalf("cold start produced ko=%p ja=%p, want two distinct sets", results[0].ko, results[0].ja)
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
	if langs := wsi18n.Languages(); len(langs) != 11 {
		t.Fatalf("Languages() = %d locales, want the 11 whose scripts the ID covers", len(langs))
	}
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
	payload := dashboardAssetIDPayload(a.data, source)
	if got := hashDashboardAssetIDPayload(payload); got != a.data.ID {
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

// Lazily parsed locales render byte-identically to eagerly parsed
// reference sets, across several languages.
func TestDashboardTemplateRenderingParityAcrossLocales(t *testing.T) {
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	const probe = `{{define "probe"}}{{lang}}|{{t "lang.name"}}|{{tn "batch.calls" 4}}{{end}}`
	requested := []string{"en", "ko", "ja", "de", "zh-Hans", "zh-Hant", "pt-BR", "fr"}
	seen := map[string]bool{}
	wantMemo := 0
	for _, code := range requested {
		seen[code] = true
		if code != wsi18n.Default {
			wantMemo++
		}
		lazy := a.templateFor(code)
		if _, err := lazy.New("probe").Parse(probe); err != nil {
			t.Fatalf("add probe to %s set: %v", code, err)
		}
		var got bytes.Buffer
		if err := lazy.ExecuteTemplate(&got, "probe", nil); err != nil {
			t.Fatalf("execute %s probe: %v", code, err)
		}
		ref := template.New("dashboard").Funcs(pageFuncs(code, a.tmplIcons))
		if _, err := ref.New("dashboard.tmpl").Parse(a.tmplSource + probe); err != nil {
			t.Fatalf("parse %s reference: %v", code, err)
		}
		var want bytes.Buffer
		if err := ref.ExecuteTemplate(&want, "probe", nil); err != nil {
			t.Fatalf("execute %s reference probe: %v", code, err)
		}
		if got.String() != want.String() {
			t.Errorf("%s probe = %q, eager reference = %q", code, got.String(), want.String())
		}
		if !strings.HasPrefix(got.String(), code+"|") {
			t.Errorf("%s probe = %q, must render in its own language", code, got.String())
		}
		if again := a.templateFor(code); again != lazy {
			t.Errorf("templateFor(%s) second call = %p, want memoized %p", code, again, lazy)
		}
	}
	if len(a.tmpls) != wantMemo {
		t.Fatalf("memo holds %d locales, want the %d non-default requested", len(a.tmpls), wantMemo)
	}
	for _, l := range wsi18n.Languages() {
		if !seen[l.Code] {
			if _, ok := a.tmpls[l.Code]; ok {
				t.Fatalf("locale %s was never requested but got parsed", l.Code)
			}
			break
		}
	}
}
