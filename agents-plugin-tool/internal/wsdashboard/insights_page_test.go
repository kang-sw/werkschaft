package wsdashboard

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestInsightsModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export {};"
	if err := os.WriteFile(filepath.Join(gen, insightsPageModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := generatedAssetFrom(root, insightsPageModule)
	if err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	if name, data := hashFrontendModule("insights-page", got, nil); !regexp.MustCompile(`^insights-page-[0-9a-f]{24}\.mjs$`).MatchString(name) || string(data) != body {
		t.Fatalf("hashed module %q %q", name, data)
	}
}

// TestInsightsPageRoute pins the page's admission: a top-level GET gets the
// iframe shell framing ?frame=1 plus the valid deep-link keys; the framed
// request gets the static page under its own nonce CSP, framable by the daemon
// only and framing same-origin reports only; a LAN viewer and a write method
// get nothing.
func TestInsightsPageRoute(t *testing.T) {
	wsdevassets.Revert()
	f := startPageFixture(t)
	get := func(target string, mutate func(*http.Request)) *http.Response {
		r := authRequest(http.MethodGet, target, "")
		r.AddCookie(authCookie(t, f.d))
		if mutate != nil {
			mutate(r)
		}
		return authServe(f.d, r).Result()
	}
	body := func(res *http.Response) string {
		var b bytes.Buffer
		_, _ = b.ReadFrom(res.Body)
		return b.String()
	}

	shell := get(insightsPageRoute, nil)
	if text := body(shell); shell.StatusCode != http.StatusOK || !strings.Contains(text, `/insights?frame=1`) {
		t.Fatalf("top-level /insights: %d, frame src missing", shell.StatusCode)
	}
	// A deep link's state keys reach the frame src only in their valid form.
	const id = "0123456789abcdef0123456789abcdef"
	deep := get(insightsPageRoute+"?tab=viewer&report="+id+"&drawer=1&x=1", nil)
	if text := body(deep); !strings.Contains(text, `src="/insights?frame=1&amp;tab=viewer&amp;drawer=1&amp;report=`+id+`"`) {
		t.Fatalf("deep link state not forwarded into the frame src")
	}
	bad := get(insightsPageRoute+"?tab=evil&report=ZZ&drawer=yes", nil)
	if text := body(bad); !strings.Contains(text, `src="/insights?frame=1"`) {
		t.Fatalf("invalid state keys must be dropped from the frame src")
	}

	framed := get(insightsPageRoute+"?frame=1", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: wsi18n.CookieName, Value: "ko"}) })
	text := body(framed)
	if framed.StatusCode != http.StatusOK {
		t.Fatalf("framed /insights: %d %s", framed.StatusCode, text)
	}
	csp := framed.Header.Get("Content-Security-Policy")
	nonce := regexp.MustCompile(`script-src 'nonce-([0-9a-f]{32})'`).FindStringSubmatch(csp)
	if nonce == nil || !strings.Contains(csp, "style-src 'nonce-"+nonce[1]+"'") || !strings.Contains(csp, frameAncestorsSelf) ||
		!strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("framed CSP: %s", csp)
	}
	if got := framed.Header.Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if strings.Count(text, `nonce="`+nonce[1]+`"`) < 2 || strings.Contains(text, ` style="`) {
		t.Fatal("every inline style and script must carry the response nonce, and no style attribute may appear")
	}
	for _, want := range []string{`id="insights"`, "window.wsI18n", "js.insights.coverage.tip", "--wb-fg", ".d-ins-scroll"} {
		if !strings.Contains(text, want) {
			t.Errorf("framed page lacks %q", want)
		}
	}
	if strings.Contains(text, "js.usage.") {
		t.Error("the framed page inlines only the js.insights. translation subset")
	}
	if name, _ := insightsPageAsset(); name != "" && !strings.Contains(text, `src="/s/`+name+`"`) {
		t.Errorf("framed page does not load %s", name)
	} else if name == "" && !strings.Contains(text, `class="d-ins-state"`) {
		t.Error("without a built module the page must say it is unavailable")
	}

	lan := get(insightsPageRoute+"?frame=1", func(r *http.Request) { r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345" })
	if lan.StatusCode == http.StatusOK {
		t.Fatalf("LAN viewer got the insights page")
	}
	cross := get(insightsPageRoute+"?frame=1", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
	if cross.StatusCode == http.StatusOK {
		t.Fatalf("a foreign Origin got the insights page")
	}
	post := authRequest(http.MethodPost, insightsPageRoute, "")
	post.AddCookie(authCookie(t, f.d))
	if got := authServe(f.d, post); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /insights = %d", got.Code)
	}
}

func TestInsightsModuleAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := insightsPageAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^insights-page-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest(http.MethodGet, "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	// The SVG namespace URI is a name, never fetched; any other URL would be.
	stripped := bytes.ReplaceAll(data, []byte("http://www.w3.org/2000/svg"), nil)
	if bytes.Contains(stripped, []byte("http://")) || bytes.Contains(stripped, []byte("https://")) {
		t.Fatal("the insights module must not reference an external URL")
	}
}

// TestInsightsPageTouchesNoFiles pins the performance contract
// (ai-docs/manuals/performance.md, Rules 1 and 5): once the shell is built,
// a framed page request makes exactly the file operations an equally
// authenticated request answering 404 makes (the cookie guard's own).
func TestInsightsPageTouchesNoFiles(t *testing.T) {
	wsdevassets.Revert()
	f := startPageFixture(t)
	settleHUDMeasurement(t, f.d)
	serve := func(target string) int {
		r := authRequest(http.MethodGet, target, "")
		r.AddCookie(authCookie(t, f.d))
		return authServe(f.d, r).Code
	}
	const rounds = 10
	measure := func(target string, want int) int64 {
		serve(target) // warm
		before := fileOps()
		for i := 0; i < rounds; i++ {
			if code := serve(target); code != want {
				t.Fatalf("%s = %d, want %d", target, code, want)
			}
		}
		return (fileOps() - before) / rounds
	}
	base := measure("/s/insights-page-000000000000000000000000.mjs", http.StatusNotFound)
	page := measure(insightsPageRoute+"?frame=1", http.StatusOK)
	t.Logf("file operations per request: framed /insights %d, 404 baseline %d", page, base)
	if page != base {
		t.Fatalf("framed /insights made %d file operations per request, baseline %d", page, base)
	}
}

func TestCSSRootRulesKeepOnlyTokenBlocks(t *testing.T) {
	css := `/* :root { --gone: 1 } */
:root { --a: "}"; --b: 1px; }
:root[data-theme="light"], :root:not([data-theme]) { --a: 2; }
:root body { color: red; }
@media (min-width: 10px) { :root { --m: 1; } }
.x, :root { --mixed: 1; }
html { --html: 1; }
`
	got := cssRootRules(css)
	want := ":root { --a: \"}\"; --b: 1px; }\n:root[data-theme=\"light\"], :root:not([data-theme]) { --a: 2; }\n"
	if got != want {
		t.Fatalf("cssRootRules:\n%s\nwant:\n%s", got, want)
	}
}

// TestInsightsShellCarriesTheTokensItUses pins that every --wb-* / --d-* token
// dashboard-insights.css reads without a fallback is defined by the inlined
// token blocks, in both themes' sources, so the standalone frame never renders
// an unset colour.
func TestInsightsShellCarriesTheTokensItUses(t *testing.T) {
	wsdevassets.Revert()
	shell, err := insightsShell()
	if err != nil {
		t.Fatal(err)
	}
	css := string(shell.css)
	own := mustAsset(t, "dashboard-insights.css")
	tokens := cssRootRules(strings.TrimSuffix(css, own))
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`var\((--[a-z0-9-]+)\)`).FindAllStringSubmatch(own, -1) {
		if !strings.HasPrefix(m[1], "--d-ins-") {
			used[m[1]] = true
		}
	}
	for _, name := range []string{"--wb-ok", "--wb-fail", "--wb-primary", "--wb-hot", "--wb-fg", "--wb-sans"} {
		used[name] = true
	}
	for name := range used {
		if !strings.Contains(tokens, name+":") {
			t.Errorf("the inlined token blocks do not define %s", name)
		}
	}
	if !strings.Contains(tokens, `[data-theme="light"]`) {
		t.Error("the inlined token blocks carry no light theme")
	}
}

func TestInsightsCSSUsesDInsPrefix(t *testing.T) {
	css := mustAsset(t, "dashboard-insights.css")
	if !strings.Contains(css, "class prefix: d-ins") {
		t.Error("dashboard-insights.css declares no \"class prefix: d-ins\" header comment")
	}
	for c := range cssClasses(css, "") {
		if !strings.HasPrefix(c, "d-ins-") {
			t.Errorf("dashboard-insights.css defines non-d-ins class .%s", c)
		}
	}
	if strings.Contains(css, "infinite") || strings.Contains(css, "@import") || strings.Contains(css, "url(") {
		t.Error("dashboard-insights.css must not animate indefinitely or load external resources")
	}
}
