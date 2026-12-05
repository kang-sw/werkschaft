package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"golang.org/x/net/html"
)

func reportTestDocument() insightsReportDocument {
	o := InsightsOverview{Version: 1, Range: "7d", Role: "all", Timezone: "UTC", Workspaces: []InsightsWorkspace{}, Friction: []InsightsFriction{}}
	o.Metrics.Sessions = 12
	o.Metrics.ToolCalls = 120
	o.Metrics.Turns = 24
	o.Hours[21] = 4
	o.Friction = []InsightsFriction{{Kind: "tool_failures", Count: insightsPtr(int64(3))}}
	return insightsReportDocument{SchemaVersion: 1, ID: strings.Repeat("a", 32), Title: "My report", CreatedMs: 1796428800000, Locale: "en", Theme: "dark", ScopeLabel: "All workspaces · 2", Preset: "personal_full", Sections: []string{"01", "03", "05", "snapshot"}, Snapshot: o, Figures: insightsReportFigures("en")}
}
func TestInsightsReportSchemaRejectsUngroundedAndUnknownValues(t *testing.T) {
	raw, _ := json.Marshal(reportTestDocument())
	if _, err := decodeInsightsReport(raw); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"unknown":        bytes.Replace(raw, []byte(`"schema_version":1`), []byte(`"extra":true,"schema_version":1`), 1),
		"unknown_nested": bytes.Replace(raw, []byte(`"metric_key":`), []byte(`"value":999,"metric_key":`), 1),
		"extra_document": append(append([]byte{}, raw...), []byte("{}")...),
	}
	for name, change := range map[string]func(*insightsReportDocument){
		"long_title":     func(d *insightsReportDocument) { d.Title = strings.Repeat("x", 241) },
		"long_label":     func(d *insightsReportDocument) { d.Figures[0].Label = strings.Repeat("x", 161) },
		"unknown_metric": func(d *insightsReportDocument) { d.Figures[0].MetricKey = "invented.number" },
		"non_numeric":    func(d *insightsReportDocument) { d.Figures[0].MetricKey = "timezone" },
		"untied_number":  func(d *insightsReportDocument) { d.Figures[0].Label = "We did 999 tasks" },
		"schema":         func(d *insightsReportDocument) { d.SchemaVersion = 2 },
	} {
		var d insightsReportDocument
		_ = json.Unmarshal(raw, &d)
		change(&d)
		cases[name], _ = json.Marshal(d)
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeInsightsReport(data); err == nil {
				t.Fatal("accepted invalid report")
			}
		})
	}
	if value, ok := insightsReportMetric(reportTestDocument().Snapshot, "metrics.sessions"); !ok || value != "12" {
		t.Fatalf("metric=%s/%v", value, ok)
	}
}

// Every snapshot string field participates, including newly added fields.
func poisonReportStrings(v reflect.Value, text string) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(text)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			poisonReportStrings(v.Field(i), text)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			poisonReportStrings(v.Index(i), text)
		}
	case reflect.Pointer:
		if !v.IsNil() {
			poisonReportStrings(v.Elem(), text)
		}
	}
}
func TestInsightsReportEscapingOfflineCSPHashAndFallback(t *testing.T) {
	doc := reportTestDocument()
	hostile := `<img src="https://evil.invalid/x" onerror="alert(1)">`
	doc.Title = hostile
	doc.ScopeLabel = hostile
	for i := range doc.Figures {
		doc.Figures[i].Label = `<img src=x onerror=alert()>`
	}
	doc.Snapshot.Workspaces = []InsightsWorkspace{{Key: hostile, Label: hostile, Path: hostile}}
	doc.Snapshot.Harnesses = []InsightsHarness{{Harness: hostile}}
	doc.Snapshot.Tools = []InsightsTool{{Name: hostile}}
	doc.Snapshot.CoverageFacts = []string{hostile}
	poisonReportStrings(reflect.ValueOf(&doc.Snapshot).Elem(), hostile)
	privacy := insightsReportPrivacy{IDs: []string{hostile}, Roots: map[string]string{hostile: hostile}, Home: hostile}
	for _, runtime := range [][]byte{nil, []byte("globalThis.reportLoaded=true;")} {
		raw, csp, hash, err := renderInsightsReport(doc, privacy, runtime)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte("&lt;img")) {
			t.Fatal("hostile text not escaped")
		}
		root, err := html.Parse(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		scriptCount := 0
		var inspect func(*html.Node)
		inspect = func(n *html.Node) {
			if n.Type == html.ElementNode {
				if n.Data == "img" {
					t.Fatalf("unescaped element %s", n.Data)
				}
				if n.Data == "script" {
					scriptCount++
					if insightsNodeAttr(n, "nonce") == "" {
						t.Fatal("script lacks nonce")
					}
				}
				for _, a := range n.Attr {
					if strings.HasPrefix(a.Key, "on") {
						t.Fatalf("hostile event %s", a.Key)
					}
				}
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				inspect(child)
			}
		}
		inspect(root)
		if scriptCount != min(1, len(runtime)) {
			t.Fatalf("scripts=%d", scriptCount)
		}
		if !strings.Contains(csp, "default-src 'none'") || !bytes.Contains(raw, []byte("Content-Security-Policy")) {
			t.Fatal("missing CSP")
		}
		if regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']https?://|url\(\s*["']?https?://|@import`).Match(raw) {
			t.Fatal("external resource")
		}
		if len(hash) != 64 || !bytes.Contains(raw, []byte(hash)) {
			t.Fatal("source hash missing")
		}
		again, _, second, err := renderInsightsReport(doc, privacy, runtime)
		if err != nil || hash != second || bytes.Equal(raw, again) {
			t.Fatal("hash must ignore nonce; HTML must use fresh nonce")
		}
	}
	if validInsightsReportRuntime([]byte("</script><script>evil()")) {
		t.Fatal("accepted closing script")
	}
}
func TestInsightsReportShareableStructuralRemovalAndMasking(t *testing.T) {
	doc := reportTestDocument()
	const session = "session-secret-id"
	const reply = "reply-secret-id"
	doc.Title = "Retrospective " + session
	doc.ScopeLabel = "alpha"
	doc.Snapshot.Workspaces = []InsightsWorkspace{
		{Key: "/Users/private-person/work/alpha", Path: "/Users/private-person/work/alpha", Label: "alpha"},
		{Key: `C:\Users\private-person\work\beta`, Path: `C:\Users\private-person\work\beta`, Label: "beta"},
	}
	doc.Snapshot.Tools = []InsightsTool{{Name: "/opt/private/tools/hidden.sh " + reply + ` C:\outside\secret\tool.exe` + " /tmp/outside.txt"}}
	privacy := insightsReportPrivacy{IDs: []string{session, reply}, Roots: map[string]string{"/Users/private-person/work/alpha": "alpha", `C:\Users\private-person\work\beta`: "beta"}, Home: "/Users/private-person"}
	raw, csp, _, err := renderInsightsReport(doc, privacy, []byte("globalThis.offline=true;"))
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte("</article>"), []byte(`<section data-variant="full-only"><div><b title="`+session+`">raw quote</b></div></section><p>`+privacy.Home+`/notes.txt</p></article>`), 1)
	shared, err := shareableInsightsReport(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{session, reply, privacy.Home, "private-person", "/Users/", "/opt/private", "/tmp/", `C:\`, `C:\\`, "raw quote"} {
		if bytes.Contains(shared, []byte(secret)) {
			t.Fatalf("shared file leaks %q", secret)
		}
	}
	if !bytes.Contains(shared, []byte("alpha")) || !bytes.Contains(shared, []byte("beta")) || !bytes.Contains(shared, []byte("[session-")) || !bytes.Contains(shared, []byte("hidden.sh")) {
		t.Fatal("missing masked labels")
	}
	root, _ := html.Parse(bytes.NewReader(shared))
	var inspect func(*html.Node)
	inspect = func(n *html.Node) {
		if insightsNodeAttr(n, "data-variant") == "full-only" {
			t.Fatal("personal node retained")
		}
		if n.Data == "meta" && insightsNodeAttr(n, "http-equiv") == "Content-Security-Policy" && insightsNodeAttr(n, "content") != strings.Split(csp, "; frame-ancestors")[0] {
			t.Fatal("CSP changed")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			inspect(c)
		}
	}
	inspect(root)
	if _, err = shareableInsightsReport([]byte("<html>no manifest</html>")); err == nil {
		t.Fatal("masking must fail closed")
	}
	if got := privacy.mask("Press Ctrl/Cmd+C"); got != "Press Ctrl/Cmd+C" {
		t.Fatalf("prose changed: %q", got)
	}
}
func TestInsightsReportSkipsUnmatchedKeywordRows(t *testing.T) {
	doc := reportTestDocument()
	doc.Snapshot.Friction = append(doc.Snapshot.Friction,
		InsightsFriction{Kind: "keyword", Keyword: "matchedkw", Count: insightsPtr(int64(4))},
		InsightsFriction{Kind: "keyword", Keyword: "silentkw", Count: insightsPtr(int64(0))})
	raw, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	var inspect func(*html.Node)
	inspect = func(n *html.Node) {
		if n.Type == html.ElementNode && insightsNodeAttr(n, "class") == "d-ir-friction" {
			var b strings.Builder
			var text func(*html.Node)
			text = func(c *html.Node) {
				if c.Type == html.TextNode {
					b.WriteString(c.Data)
				}
				for k := c.FirstChild; k != nil; k = k.NextSibling {
					text(k)
				}
			}
			text(n)
			rows = append(rows, b.String())
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			inspect(c)
		}
	}
	inspect(root)
	joined := strings.Join(rows, "|")
	if len(rows) != 2 || !strings.Contains(joined, "matchedkw") || strings.Contains(joined, "silentkw") {
		t.Fatalf("friction rows = %q", rows)
	}
	if !bytes.Contains(raw, []byte(`&#34;silentkw&#34;`)) && !bytes.Contains(raw, []byte(`"silentkw"`)) {
		t.Fatal("the frozen snapshot must keep the unmatched keyword")
	}
}
func TestInsightsReportRuntimeDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	const body = "export const reportRuntime=true;"
	if err = os.WriteFile(filepath.Join(gen, insightsReportRuntimeModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := generatedAssetFrom(root, insightsReportRuntimeModule)
	if err != nil || string(got) != body {
		t.Fatalf("runtime=%q %v", got, err)
	}
}
func TestInsightsReportOfflineSample(t *testing.T) {
	dir := os.Getenv("WS_INSIGHTS_SAMPLE_DIR")
	if dir == "" {
		t.Skip("set WS_INSIGHTS_SAMPLE_DIR to export an offline report")
	}
	raw, _, _, err := renderInsightsReport(reportTestDocument(), insightsReportPrivacy{}, insightsReportRuntime())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "sample-report.html"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
