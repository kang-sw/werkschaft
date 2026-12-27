package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

//go:embed assets/insights.tmpl
var insightsTmplFS embed.FS

const insightsPageRoute = "/insights"

// insightsPageModule is the TypeScript entry (frontend/src/insights-page.ts)
// that builds the whole page from /api/insights/overview.
const insightsPageModule = "insights-page.mjs"

var insightsPageModuleOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, insightsPageModule)
	return hashFrontendModule("insights-page", body, err)
})

func insightsPageAsset() (string, []byte) {
	name, data, _ := insightsPageAssetFor(wsdevassets.Current())
	return name, data
}
func insightsPageAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, insightsPageModule)
		return liveFrontendModule("insights-page", body, err)
	}
	name, data := insightsPageModuleOnce()
	return name, data, nil
}

// insightsPageShell is everything a page request needs except the per-request
// language, theme and nonce: the parsed template, the inlined stylesheet and
// the module URL. Built once from embedded assets (RAM), so a page request
// touches no file; with dev assets on it is built once per source revision
// (liveInsightsShells), so a held tree serves its last-good shell or a hold
// error.
type insightsPageShell struct {
	tmpl      *template.Template
	css       template.CSS
	moduleURL string
}

var insightsPageShellOnce = sync.OnceValues(func() (insightsPageShell, error) { return loadInsightsPageShellFor(wsdevassets.Embedded()) })

// liveInsightsShells is registered in devassets.go. The shell is immutable
// once built, so every request of a revision shares it.
var liveInsightsShells wsdevassets.Cache[insightsPageShell]

func insightsShell() (insightsPageShell, error) { return insightsShellFor(wsdevassets.Current()) }

func insightsShellFor(snap *wsdevassets.Snapshot) (insightsPageShell, error) {
	if snap.Root != nil {
		return liveInsightsShells.Load(snap, func() (insightsPageShell, error) {
			return loadInsightsPageShellFor(snap)
		}, liveBuildReporter(snap))
	}
	return insightsPageShellOnce()
}

func readInsightsAsset(name string) ([]byte, error) {
	return readInsightsAssetFor(wsdevassets.Current(), name)
}
func readInsightsAssetFor(snap *wsdevassets.Snapshot, name string) ([]byte, error) {
	if root := snap.Root; root != nil {
		return root.ReadFile(devAssetDir + "/" + name)
	}
	if name == "insights.tmpl" {
		return insightsTmplFS.ReadFile("assets/" + name)
	}
	return embeddedDashboardAsset(name)
}

func loadInsightsPageShell() (insightsPageShell, error) {
	return loadInsightsPageShellFor(wsdevassets.Current())
}
func loadInsightsPageShellFor(snap *wsdevassets.Snapshot) (insightsPageShell, error) {
	raw, err := readInsightsAssetFor(snap, "insights.tmpl")
	if err != nil {
		return insightsPageShell{}, fmt.Errorf("read insights template: %w", err)
	}
	tmpl, err := template.New("insights").Parse(string(raw))
	if err != nil {
		return insightsPageShell{}, fmt.Errorf("parse insights template: %w", err)
	}
	board, err := wswhiteboard.PageAssetsFor(snap)
	if err != nil {
		return insightsPageShell{}, fmt.Errorf("read whiteboard tokens: %w", err)
	}
	dash, err := readInsightsAssetFor(snap, "dashboard.css")
	if err != nil {
		return insightsPageShell{}, fmt.Errorf("read dashboard tokens: %w", err)
	}
	own, err := readInsightsAssetFor(snap, "dashboard-insights.css")
	if err != nil {
		return insightsPageShell{}, fmt.Errorf("read insights css: %w", err)
	}
	// Only the canonical token rules travel: the page follows the dashboard
	// theme without inheriting either stylesheet's element or class rules.
	css := cssRootRules(string(board.CSS)) + "\n" + cssRootRules(string(dash)) + "\n" + string(own)
	shell := insightsPageShell{tmpl: tmpl, css: template.CSS(css)}
	name, _, moduleErr := insightsPageAssetFor(snap)
	if moduleErr != nil {
		return insightsPageShell{}, moduleErr
	}
	if name != "" {
		shell.moduleURL = "/s/" + name
	}
	return shell, nil
}

// rootSelector matches a selector list made only of :root with attribute or
// :not(...) refinements (the theme token blocks), never a descendant rule.
var rootSelector = regexp.MustCompile(`^:root(?:\[[^\]]*\]|:not\(\[[^\]]*\]\))*$`)

// cssRootRules returns the top-level rules of css whose every selector is a
// :root token block (rootSelector), in source order. Comments are dropped,
// quoted strings never count as braces, and at-rules are skipped whole, so a
// token block inside @media stays out.
func cssRootRules(css string) string {
	css = stripCSSComments(css)
	var out strings.Builder
	depth, start := 0, 0
	for i := 0; i < len(css); i++ {
		switch c := css[i]; c {
		case '"', '\'':
			if end := strings.IndexByte(css[i+1:], c); end >= 0 {
				i += end + 1
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				rule := css[start : i+1]
				if keepRootRule(rule[:strings.IndexByte(rule, '{')]) {
					out.WriteString(strings.TrimSpace(rule))
					out.WriteByte('\n')
				}
				start = i + 1
			}
		}
	}
	return out.String()
}

func keepRootRule(selectors string) bool {
	selectors = strings.TrimSpace(selectors)
	if selectors == "" || strings.HasPrefix(selectors, "@") {
		return false
	}
	for _, s := range strings.Split(selectors, ",") {
		if !rootSelector.MatchString(strings.TrimSpace(s)) {
			return false
		}
	}
	return true
}

func stripCSSComments(s string) string {
	var b strings.Builder
	for {
		open := strings.Index(s, "/*")
		if open < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:open])
		end := strings.Index(s[open+2:], "*/")
		if end < 0 {
			return b.String()
		}
		s = s[open+2+end+2:]
	}
}

type insightsPageData struct {
	Lang, Theme, Nonce, Title, Unavailable string
	CSS                                    template.CSS
	I18nJS                                 template.JS
	ModuleURL                              string
}

// insightsPageCSP admits only this response's nonce and same-origin module
// and fetches; the iframe shell may frame it (frameAncestorsSelf), and its
// Report Viewer frames a stored report from the daemon (frame-src 'self'; the
// report's own CSP and the iframe sandbox keep it isolated).
func insightsPageCSP(nonce string) string {
	return "default-src 'none'; " +
		"script-src 'nonce-" + nonce + "' 'self'; " +
		"style-src 'nonce-" + nonce + "'; " +
		"connect-src 'self'; " +
		"img-src 'self' data:; " +
		"frame-src 'self'; " +
		"base-uri 'none'; " +
		"form-action 'none'; " +
		frameAncestorsSelf
}

func renderInsightsPageFor(snap *wsdevassets.Snapshot, lang, theme string) (string, string, error) {
	if !wsi18n.Supported(lang) {
		lang = wsi18n.Default
	}
	shell, err := insightsShellFor(snap)
	if err != nil {
		return "", "", err
	}
	var nonceRaw [16]byte
	if _, err := rand.Read(nonceRaw[:]); err != nil {
		return "", "", err
	}
	nonce := hex.EncodeToString(nonceRaw[:])
	data := insightsPageData{
		Lang: lang, Theme: theme, Nonce: nonce,
		Title:       wsi18n.T(lang, "js.insights.title"),
		Unavailable: wsi18n.T(lang, "js.insights.unavailable"),
		CSS:         shell.css,
		I18nJS:      wsi18n.SubsetScript(lang, "js.insights."),
		ModuleURL:   shell.moduleURL,
	}
	var buf bytes.Buffer
	if err := shell.tmpl.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("render insights template: %w", err)
	}
	return buf.String(), nonce, nil
}

// insightsFrameState carries the page's deep-link keys from a top-level
// /insights?tab=…&drawer=1&report=… into the frame src, each only in its valid
// form (frontend lib/insights/urlstate.ts parses the same keys); anything else
// is dropped so the shell never frames an arbitrary query.
func insightsFrameState(q url.Values) string {
	out := ""
	switch tab := q.Get("tab"); tab {
	case "insights", "gallery", "viewer":
		out += "&tab=" + tab
	}
	if q.Get("drawer") == "1" {
		out += "&drawer=1"
	}
	if id := q.Get("report"); insightsReportID.MatchString(id) {
		out += "&report=" + id
	}
	return out
}

// handleInsightsPage serves /insights, a global page beside /settings. A
// top-level request gets the iframe shell, which frames ?frame=1; the framed
// page is a static frame whose module draws every view from the RAM-only
// overview API. Local browsers only, as the settings page.
func (d *Daemon) handleInsightsPage(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	if !localBrowseViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !framedRequest(r) {
		d.serveShell(w, r, nil, insightsPageRoute+"?frame=1"+insightsFrameState(r.URL.Query()))
		return
	}
	snap := wsdevassets.Current()
	lang, _ := requestLang(r)
	html, nonce, err := renderInsightsPageFor(snap, lang, requestTheme(r))
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: render insights: %v\n", err)
		if writeLiveAssetError(w, r, snap, err, true) {
			return
		}
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	admitShellFrame(w, insightsPageCSP(nonce))
	writeHTML(w, html)
}
