package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	xhtml "golang.org/x/net/html"
	"html"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func dashboardEffect(value string) wslive.RingEntry {
	entry, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "payload", Before: "old <b>value</b>", After: value},
		{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "recap", After: "Saved panel summary"},
	})
	return entry
}

func TestWhiteboardEffectsPanelRecapOnlyAndStable(t *testing.T) {
	entry := dashboardEffect(`<script>alert(1)</script><img src=x onerror="attack()"> **not markdown**`)
	entry.Truncated = true
	ring := []wslive.RingRecord{ringRecord(1, entry)}
	set, err := renderSessionRegions(historyView(ring, "", PageContent{}, sessionLookup{}), newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	html := string(set[regionEntries].HTML)
	for _, want := range []string{
		`<article class="wbeffects wbupdate" data-entry="` + ring[0].Name + `" data-at="` + ring[0].At.UTC().Format("2006-01-02T15:04:05.999999999Z") + `">`,
		"Saved panel summary",
		`data-wb-jump="p1"`,
		`data-wb-topic="topic-706c616e"`,
		`class="wbupdate-panel-wrap" data-wb-element="p1"`,
		`class="wbupdate-row wbupdate-panel wbupdate-panel-has-preview"`,
		`class="wbupdate-panel-body md"`,
		`<span class="wbupdate-preview-badge">Inline HTML content</span>`,
		`<strong>not markdown</strong>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q: %s", want, html)
		}
	}
	for _, bad := range []string{"<script", "<img", "<iframe", "<canvas", "alert(1)", "attack()", "old &lt;b&gt;value&lt;/b&gt;", "**not markdown**", `class="wbeffects" open`, "Committed whiteboard update", "Some changes or values were omitted", `class="wbeffect-note"`} {
		if strings.Contains(html, bad) {
			t.Errorf("executable/unsafe/before/retired content %q: %s", bad, html)
		}
	}
	bodyIdx := strings.Index(html, `<div class="wbupdate-panel-body md">`)
	if bodyIdx < 0 || strings.Contains(html[bodyIdx:], "<svg") {
		t.Errorf("panel preview body missing or emitted inline svg: %s", html)
	}
}

func TestWhiteboardEffectsVisibleBoundedFallback(t *testing.T) {
	for _, text := range []string{
		`<img src=x onerror="attack()">` + strings.Repeat("雪", 5000),
		`{"v":2,"effects":[{"kind":"item","id":1,"field":"title","after":"new"}]}`,
		`{"v":1,"effects":[{"kind":"future","field":"title","after":"invented"}]}`,
	} {
		ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: text})}
		set, err := renderSessionRegions(historyView(ring, "", PageContent{}, sessionLookup{}), nil)
		if err != nil {
			t.Fatal(err)
		}
		html := string(set[regionEntries].HTML)
		if !strings.Contains(html, "Details unavailable or unsupported") || !strings.Contains(html, `class="wbeffect-fallback"`) || !strings.Contains(html, `data-entry="`+ring[0].Name) {
			t.Fatalf("missing visible fallback: %s", html)
		}
		if strings.Contains(html, "<img") || strings.Contains(html, `class="wbeffect-values"`) || len(html) > 20*1024 {
			t.Fatalf("unbounded/interpreted fallback: %.400s", html)
		}
	}
}

func TestWhiteboardEffectsSavedLeadModeWithoutLiveState(t *testing.T) {
	now := testNow
	stale := liveSnap(now.Add(-time.Hour), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "stale streaming text"}})
	for _, snap := range []*wslive.Snapshot{nil, stale} {
		session := liveSession("self", "/proj", now.Add(-time.Hour))
		v := buildSessionView(pageInputs{Session: session, Snapshot: snap, Ring: []wslive.RingRecord{ringRecord(1, dashboardEffect("saved only"))}, Now: now})
		if v.Adapter || v.Live || v.ProcessRunning || !v.SavedConversation || v.Mode() != modeHistory || v.Conversation.Reply != nil || v.Conversation.Phase != "" || v.Host != nil || len(v.Commands) != 0 {
			t.Fatalf("fabricated live state: %+v", v)
		}
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := regions[regionEntries]; !ok {
			t.Fatal("saved entries region omitted")
		}
		for _, absent := range []string{regionTree, regionConvLive, regionCtx, regionCmds, regionSLine} {
			if _, ok := regions[absent]; ok {
				t.Errorf("live region %s present", absent)
			}
		}
		page, err := renderSessionPage(v, regions, true, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`data-mode="history"`, `id="tabbar"`, `id="convo"`, "Saved panel summary"} {
			if !strings.Contains(page, want) {
				t.Errorf("saved page lacks %q", want)
			}
		}
		for _, absent := range []string{`id="composer"`, `id="ctext"`, `id="splitter"`, `id="apbox"`, "stale streaming text"} {
			if strings.Contains(page, absent) {
				t.Errorf("saved page has %q", absent)
			}
		}
		// An empty legacy board remains board-only, and a runner child is
		// never promoted to an adapter-less lead history page.
		if empty := buildSessionView(pageInputs{Session: session, Now: now}); empty.Mode() != modeBoard {
			t.Fatal("empty board changed mode")
		}
		session.Agent = true
		if child := buildSessionView(pageInputs{Session: session, Ring: []wslive.RingRecord{ringRecord(1, dashboardEffect("child"))}, Now: now}); child.SavedConversation {
			t.Fatal("child promoted")
		}
	}
}

func TestWhiteboardEffectsPinnedOldRendererOmitsOnlyNewKind(t *testing.T) {
	// Full unedited template at 4ddb1910537678e2e8125ee448a1d26d6f4010ec.
	old, err := os.ReadFile("testdata/pre_effects/dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(old)); got != "3d68bf0856ccfebf24cb2b063c3298dabefa31a208be8ca119fe2be3f182b504" {
		t.Fatal("old renderer fixture changed: " + got)
	}
	a, err := buildDashboardAssets(wsdevassets.Embedded(), func(name string) ([]byte, error) {
		if name == "dashboard.tmpl" {
			return old, nil
		}
		return embeddedDashboardAsset(name)
	})
	if err != nil {
		t.Fatal(err)
	}
	entries := []ConvEntry{
		{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "legacy user"}, Key: "user"},
		{RingEntry: dashboardEffect("must be omitted"), Key: "effect"},
		{RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: toolsSummary()}, Key: "tools"},
		{RingEntry: wslive.RingEntry{Kind: wslive.RingCommand, Command: "/legacy", Text: "legacy output"}, Key: "command"},
	}
	var buf bytes.Buffer
	for _, entry := range entries {
		if err := a.tmpl.ExecuteTemplate(&buf, "entry", entry); err != nil {
			t.Fatal(err)
		}
	}
	html := buf.String()
	for _, want := range []string{"legacy user", "legacy output", `data-entry="tools"`, "whiteboard.update"} {
		if !strings.Contains(html, want) {
			t.Errorf("old renderer lost %q", want)
		}
	}
	if strings.Contains(html, "must be omitted") || strings.Contains(html, `data-entry="effect"`) {
		t.Fatal("old renderer interpreted new effects")
	}
}

func TestWhiteboardEffectsHistoryLayoutAndClientGuards(t *testing.T) {
	css, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	js, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	// Static tripwires, not browser geometry/interaction acceptance.
	for _, want := range []string{`.dgrid.history[data-tab="board"] > .convo`, `.dgrid.history[data-tab] > .bcol`, `.wbupdate-items { display: flex; flex-wrap: wrap;`, `white-space: pre-wrap; overflow-wrap: anywhere`} {
		if !strings.Contains(string(css), want) {
			t.Errorf("missing responsive guard %q", want)
		}
	}
	for _, forbidden := range []string{`.wbeffect-values`, `.wbeffect-id`, `.wbeffect-details`, `.wbupdate-options`, `.wbupdate-class`} {
		if strings.Contains(string(css), forbidden) {
			t.Errorf("obsolete diagnostic/item styling %q", forbidden)
		}
	}
	for _, want := range []string{`mode !== "history" ? WsRail.drafts`, `var liveMode = mode === "live"`, `q("details[data-key]"`, `convo.addEventListener("scroll", nearTop)`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("missing client guard %q", want)
		}
	}
}

func TestWhiteboardPanelPreviewMarkdownAndBounds(t *testing.T) {
	md := strings.Join([]string{
		"## Overview",
		"",
		"- **Bold** and `inline`",
		"- ~~old~~ and 10~20분 and 100%~119%",
		"- [Safe](https://example.com) and [Bad](javascript:alert(1))",
		"",
		"> Quoted note",
		"",
		"| Col A | Col B |",
		"| --- | --- |",
		"| 1 | 2 |",
	}, "\n")
	out := string(whiteboardPanelPreview(md, "en"))
	for _, want := range []string{
		"<h2>Overview</h2>",
		"<strong>Bold</strong>",
		"<code>inline</code>",
		"<del>old</del>",
		`<a href="https://example.com" target="_blank" rel="noopener noreferrer">Safe</a>`,
		"<blockquote>",
		"<table>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing markdown preview element %q: %s", want, out)
		}
	}
	if strings.Contains(out, "<del>20분") || strings.Contains(out, "<del>119%") {
		t.Errorf("single-tilde ranges rendered as strikethrough: %s", out)
	}
	if strings.Contains(out, "javascript:") {
		t.Fatalf("unsafe javascript link survived: %s", out)
	}
	if !strings.Contains(out, ">Bad<") && !strings.Contains(out, "Bad") {
		t.Errorf("unlinked safe label lost: %s", out)
	}

	// Non-empty line cap (>12 lines) drops later lines cleanly.
	var manyLines []string
	for i := 1; i <= 16; i++ {
		manyLines = append(manyLines, fmt.Sprintf("Line %02d summary", i))
	}
	bounded := string(whiteboardPanelPreview(strings.Join(manyLines, "\n"), "en"))
	if !strings.Contains(bounded, "Line 01 summary") || !strings.Contains(bounded, "Line 12 summary") {
		t.Errorf("expected first 12 non-empty lines: %s", bounded)
	}
	if strings.Contains(bounded, "Line 13 summary") || strings.Contains(bounded, "Line 16 summary") {
		t.Errorf("expected tail lines beyond limit omitted: %s", bounded)
	}

	// Open code fence cut mid-block by line/rune limit closes cleanly.
	var fencedLines []string
	fencedLines = append(fencedLines, "```go")
	for i := 1; i <= 16; i++ {
		fencedLines = append(fencedLines, fmt.Sprintf("fmt.Println(%d)", i))
	}
	fencedLines = append(fencedLines, "```")
	fencedLines = append(fencedLines, "After fence")
	fencedOut := string(whiteboardPanelPreview(strings.Join(fencedLines, "\n"), "en"))
	if !strings.Contains(fencedOut, `<pre><code class="language-go">`) || !strings.Contains(fencedOut, `</code></pre>`) {
		t.Errorf("truncated fenced code block did not close cleanly: %s", fencedOut)
	}
	if strings.Contains(fencedOut, "After fence") {
		t.Errorf("content beyond pre-slice limit leaked: %s", fencedOut)
	}

	// Rune limit cuts cleanly on multibyte UTF-8 boundaries.
	korean := strings.Repeat("가", panelPreviewMaxRunes+100)
	koreanOut := string(whiteboardPanelPreview(korean, "ko"))
	if !utf8.ValidString(koreanOut) {
		t.Fatal("invalid UTF-8 after rune bounding")
	}
	if utf8.RuneCountInString(koreanOut) > panelPreviewMaxRunes+64 {
		t.Errorf("rune bound failed to cap long single line: len=%d", utf8.RuneCountInString(koreanOut))
	}
}

func TestWhiteboardPanelPreviewFragmentsAndSanitization(t *testing.T) {
	// Empty/whitespace payload omits preview container completely.
	emptyEntry, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "payload", After: "   \n\t\n"},
		{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "recap", After: "Header only recap"},
	})
	regions, err := renderSessionRegions(historyView([]wslive.RingRecord{ringRecord(1, emptyEntry)}, "", PageContent{}, sessionLookup{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	emptyHTML := string(regions[regionEntries].HTML)
	if strings.Contains(emptyHTML, "wbupdate-panel-wrap") || strings.Contains(emptyHTML, "wbupdate-panel-has-preview") || strings.Contains(emptyHTML, "wbupdate-panel-body") {
		t.Fatalf("whitespace-only panel emitted preview markup: %s", emptyHTML)
	}

	// Mockup boilerplate + follow-up text.
	mockupPayload := "Interactive HTML mockup snapshot from `ai-docs/assets/mockups/ui.html` (`snapshot-only`).\n\nPrimary CTA layout"
	mockupOut := string(whiteboardPanelPreview(mockupPayload, "en"))
	for _, want := range []string{
		`<span class="wbupdate-preview-badge">Mockup</span> <code>ai-docs/assets/mockups/ui.html</code>`,
		`<p>Primary CTA layout</p>`,
	} {
		if !strings.Contains(mockupOut, want) {
			t.Errorf("mockup preview missing %q: %s", want, mockupOut)
		}
	}

	// Diagram (mermaid), image with/without alt, SVG, HTML, wb:raw, consecutive collapsing, backtick preservation, sentinel forging.
	payload := strings.Join([]string{
		"```mermaid",
		"graph TD",
		"A-->B",
		"```",
		"",
		"![Architecture overview diagram with extra descriptive suffix](diagram.png) and ![](blank.png)",
		"",
		`<svg viewBox="0 0 10 10"><rect /></svg> <svg><circle /></svg>`,
		`<canvas width="10"></canvas> <script>evil()</script> <wb:raw><b>hidden</b></wb:raw>`,
		"Keep `<svg>` and `<script>` and `![alt](x)` literal.",
		"\uE000WSB:diagram\uE001",
		"```html",
		"<script>insideCode()</script>",
		"```",
	}, "\n")
	out := string(whiteboardPanelPreview(payload, "en"))
	for _, forbidden := range []string{
		"<img", "<svg", "<canvas", "<script", "<iframe", "<style", `class="mermaid"`, "wb:raw", "evil()", "\uE000", "\uE001",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("forbidden heavy/unsafe token %q in preview: %s", forbidden, out)
		}
	}
	if strings.Count(out, `<span class="wbupdate-preview-badge">Diagram</span>`) != 1 {
		t.Errorf("expected exactly 1 diagram badge (mermaid only, forged sentinel stripped): %s", out)
	}
	if strings.Count(out, `<span class="wbupdate-preview-badge">Inline SVG</span>`) != 1 {
		t.Errorf("expected consecutive SVGs to collapse into 1 badge: %s", out)
	}
	if strings.Count(out, `<span class="wbupdate-preview-badge">Inline HTML content</span>`) != 1 {
		t.Errorf("expected consecutive HTML fragments (canvas/script/wb:raw) to collapse into 1 badge: %s", out)
	}
	if strings.Count(out, `<span class="wbupdate-preview-badge">Inline image</span>`) != 2 {
		t.Errorf("expected 2 image badges: %s", out)
	}
	if !strings.Contains(out, `<span class="wbupdate-preview-alt">Architecture overview diagram with extr…</span>`) {
		t.Errorf("expected bounded image alt span: %s", out)
	}
	if !strings.Contains(out, "<code>&lt;svg&gt;</code>") || !strings.Contains(out, "<code>&lt;script&gt;</code>") || !strings.Contains(out, "&lt;script&gt;insideCode()&lt;/script&gt;") {
		t.Errorf("inline code or code fence tags were erroneously replaced: %s", out)
	}

	// Math comparison without closing '>` stays literal text rather than swallowing following lines.
	mathOut := string(whiteboardPanelPreview("if x<y\nnext line survives", "en"))
	if !strings.Contains(mathOut, "x&lt;y") || !strings.Contains(mathOut, "next line survives") {
		t.Errorf("unclosed comparison swallowed subsequent content: %s", mathOut)
	}
}

func TestWhiteboardPanelPreviewI18nAndCacheIsolation(t *testing.T) {
	payload := strings.Join([]string{
		"Interactive HTML mockup snapshot from `ai-docs/assets/mockups/board.html` (`snapshot-only`).",
		"",
		"![Hero](hero.png)",
		`<svg><rect/></svg>`,
		`<div>box</div>`,
		"```mermaid",
		"flowchart LR",
		"```",
	}, "\n")
	koOut := string(whiteboardPanelPreview(payload, "ko"))
	for _, want := range []string{"목업", "인라인된 이미지", "인라인된 SVG", "인라인된 HTML 콘텐츠", "다이어그램"} {
		if !strings.Contains(koOut, want) {
			t.Errorf("korean preview missing %q: %s", want, koOut)
		}
	}

	entry, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "payload", After: "Interactive HTML mockup snapshot from `mock.html`."},
		{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "recap", After: "Mock recap"},
	})
	ring := []wslive.RingRecord{ringRecord(1, entry)}
	cache := newEntryCache()

	vEn := historyView(ring, "", PageContent{}, sessionLookup{})
	vEn.Lang = "en"
	enRegions, err := renderSessionRegions(vEn, cache)
	if err != nil {
		t.Fatal(err)
	}
	vKo := historyView(ring, "", PageContent{}, sessionLookup{})
	vKo.Lang = "ko"
	koRegions, err := renderSessionRegions(vKo, cache)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(enRegions[regionEntries].HTML), `<span class="wbupdate-preview-badge">Mockup</span>`) {
		t.Errorf("en cache miss/render failed: %s", string(enRegions[regionEntries].HTML))
	}
	if !strings.Contains(string(koRegions[regionEntries].HTML), `<span class="wbupdate-preview-badge">목업</span>`) {
		t.Errorf("ko cache leaked en translation: %s", string(koRegions[regionEntries].HTML))
	}
}

func TestWhiteboardPanelPreviewCSSAndJSContract(t *testing.T) {
	css, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	cssText := string(css)
	for _, want := range []string{".wbupdate-panel-wrap", ".wbupdate-panel-has-preview", ".wbupdate-panel-body", ".wbupdate-preview-badge", ".wbupdate-preview-alt"} {
		if !strings.Contains(cssText, want) {
			t.Errorf("missing CSS rule %q", want)
		}
	}
	for _, line := range strings.Split(cssText, "\n") {
		if (strings.Contains(line, ".wbupdate-panel") || strings.Contains(line, ".wbupdate-preview")) && strings.Contains(line, ":has(") {
			t.Fatalf("forbidden :has() selector in preview CSS: %s", line)
		}
	}

	js, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	jsText := string(js)
	for _, forbidden := range []string{"wbupdate-panel-body", "wbupdate-panel-has-preview", "wbupdate-preview-"} {
		if strings.Contains(jsText, forbidden) {
			t.Errorf("zero-JS contract violated; found %q in dashboard.js", forbidden)
		}
	}
}

func previewVisibleText(t *testing.T, source string) string {
	t.Helper()
	var out strings.Builder
	z := xhtml.NewTokenizer(strings.NewReader(source))
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return out.String()
		case xhtml.TextToken:
			out.Write(z.Text())
		}
	}
}

func TestWhiteboardPanelPreviewViewMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		want, absent  []string
	}{
		{"article", "<ws:view>\n" + strings.Repeat("\n<v:row/>", 20) +
			`<v:article eyebrow="Context" title="Bounded article" subtitle="Short subtitle"><v:lead>First <b>important</b> point &amp; conclusion.</v:lead><p>BODY-SECRET</p></v:article></ws:view>`,
			[]string{"Context", "Bounded article", "Short subtitle", "First important point & conclusion."}, []string{"BODY-SECRET"}},
		{"nested diagram", `<ws:view><v:row><v:card><v:mermaid title="Architecture &amp; flow">graph TD; BODY-SECRET-->B</v:mermaid></v:card></v:row></ws:view>`,
			[]string{"Architecture & flow"}, []string{"graph TD", "BODY-SECRET"}},
		{"nested chart", `<ws:view><v:row><v:card><v:chart title="Latency &amp; throughput">{"mark":"bar","data":{"values":[{"phase":"BODY-SECRET","ms":42}]}}</v:chart></v:card></v:row></ws:view>`,
			[]string{"Latency & throughput"}, []string{"BODY-SECRET", `"mark"`}},
		{"untitled chart", `<ws:view><v:chart>{"mark":"bar","data":{"values":[{"phase":"BODY-SECRET","ms":42}]}}</v:chart></ws:view>`,
			[]string{"Inline HTML content"}, []string{"BODY-SECRET", `"mark"`}},
		{"chart inside lead", `<ws:view><v:lead>Before<v:chart title="Latency">{"mark":"bar","BODY-SECRET":1}</v:chart>after</v:lead></ws:view>`,
			[]string{"Before after", "Latency"}, []string{"BODY-SECRET", `"mark"`}},
		{"entities", `<ws:view><v:article title="A &amp; B &lt; C &#x96EA; &quot;quote&quot; &amp;amp;"><v:lead>One &amp; two &amp;lt;b&amp;gt;</v:lead></v:article></ws:view>`,
			[]string{`A & B < C 雪 "quote" &amp;`, "One & two &lt;b&gt;"}, nil},
		{"mixed", "Before **prose**.\n\n" + `<ws:view><v:article title="Middle"><v:lead>Summary</v:lead>BODY-SECRET</v:article></ws:view>` + "\n\nAfter prose.",
			[]string{"Before prose.", "Middle", "Summary", "After prose."}, []string{"BODY-SECRET"}},
		{"missing metadata", `<ws:view><v:card>BODY-SECRET</v:card></ws:view>`, []string{"Inline HTML content"}, []string{"BODY-SECRET"}},
		{"unclosed root", `<ws:view><v:article title="Recovered"><v:lead>Short lead</v:lead>BODY-SECRET`, []string{"Recovered", "Short lead"}, []string{"BODY-SECRET"}},
		{"unclosed tag", `<ws:view title="broken><v:article title="BODY-SECRET">`, []string{"Inline HTML content"}, []string{"BODY-SECRET"}},
		{"empty root", `<ws:view/>`, []string{"Inline HTML content"}, nil},
		{"hostile", `<ws:view><script><v:article title="SCRIPT-SECRET"/></script><v:article title="&lt;img src=x onerror=attack()&gt; [click](https://example.com) &amp;amp;" onclick="attack()"><v:lead>Safe <script>BODY-SECRET</script> lead <img src=x onerror="attack()"/> text</v:lead></v:article></ws:view>`,
			[]string{"<img src=x onerror=attack()> [click](https://example.com) &amp;", "Safe lead text"}, []string{"SCRIPT-SECRET", "BODY-SECRET"}},
		{"sentinel entities", `<ws:view><v:article title="&#xE000;WSB:svg&#xE001;"/><v:lead>&#xE000;WSB:diagram&#xE001;</v:lead></ws:view>`, []string{"WSB:svg", "WSB:diagram"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := string(whiteboardPanelPreview(tc.payload, "en"))
			text := previewVisibleText(t, out)
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in %q (%s)", want, text, out)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out, absent) {
					t.Errorf("body leaked %q in %s", absent, out)
				}
			}
			for _, bad := range []string{"<ws:view", "<v:", "<script", "<style", "<img", "<svg", "<iframe", "<a ", "ws-view", "mermaid.js", "\uE000", "\uE001"} {
				if strings.Contains(out, bad) {
					t.Errorf("unsafe tag/asset/marker %q in %s", bad, out)
				}
			}
		})
	}
}

func TestWhiteboardPanelPreviewViewBounds(t *testing.T) {
	field := strings.Repeat("雪", 10000)
	payload := `<ws:view>\n` + strings.Repeat("<v:row>BODY-SECRET</v:row>\n", 10000) +
		`<v:article eyebrow="` + field + `" title="` + field + `" subtitle="` + field + `"><v:lead>` + field + `</v:lead></v:article><v:mermaid title="` + field + `">BODY-SECRET</v:mermaid></ws:view>`
	summary := previewViewSummary(payload)
	if utf8.RuneCountInString(summary) > panelPreviewMaxRunes || len(summary) > 4*panelPreviewMaxRunes ||
		len(strings.FieldsFunc(summary, func(r rune) bool { return r == '\n' })) > panelPreviewMaxNonEmptyLines {
		t.Fatalf("summary exceeds source byte/rune/line cap: bytes=%d runes=%d", len(summary), utf8.RuneCountInString(summary))
	}
	out := string(whiteboardPanelPreview(payload, "en"))
	text := previewVisibleText(t, out)
	if strings.Contains(out, "BODY-SECRET") || !utf8.ValidString(out) || len(out) > 4*panelPreviewMaxRunes+512 ||
		utf8.RuneCountInString(text) > panelPreviewMaxRunes {
		t.Fatalf("unbounded or leaking output: bytes=%d text runes=%d", len(out), utf8.RuneCountInString(text))
	}
	// Each field keeps its own top snippet even when preceding fields are huge.
	if strings.Count(text, "…") != 5 {
		t.Fatalf("expected five independently truncated metadata fields: %q", text)
	}
	// Hundreds of views cannot expand a card past the shared preview budget.
	out = string(whiteboardPanelPreview(strings.Repeat(`<ws:view><v:article title="Short title"/></ws:view>`+"\n", 1000), "en"))
	if strings.Count(out, "Short title") > panelPreviewMaxNonEmptyLines ||
		utf8.RuneCountInString(previewVisibleText(t, out)) > panelPreviewMaxRunes {
		t.Fatalf("repeated views escaped aggregate cap: %s", out)
	}
	// ASCII punctuation expands during Markdown escaping and HTML encoding.
	out = string(whiteboardPanelPreview(`<ws:view><v:article title="`+strings.Repeat("&amp;", 1000)+`"/></ws:view>`, "en"))
	if strings.Count(out, "&amp;") > 120 || len(out) > 1024 {
		t.Fatalf("entity encoding escaped the field byte cap: %d", len(out))
	}
}

func TestWhiteboardPanelPreviewViewCodeExamples(t *testing.T) {
	indented := "    <ws:view><v:article title=\"Example\"/></ws:view>"
	if got := replacePreviewViews(indented); got != indented {
		t.Fatalf("indented source must remain untouched: %s", got)
	}
	view := `<ws:view><v:article title="Example"/></ws:view>`
	for _, payload := range []string{
		"~~~xml\n" + view + "\n~~~",
		"`" + view + "`",
		"`example\n" + view + "\nend`",
	} {
		out := string(whiteboardPanelPreview(payload, "en"))
		if strings.Contains(out, "wbupdate-preview-badge") || !strings.Contains(out, html.EscapeString("<ws:view>")) {
			t.Errorf("literal example interpreted as a view: %s", out)
		}
	}
}

func TestWhiteboardPanelPreviewViewFormatting(t *testing.T) {
	for _, lang := range []string{"en", "ko"} {
		out := string(whiteboardPanelPreview(`<ws:view><v:mermaid title="Architecture &amp; flow">secret</v:mermaid></ws:view>`, lang))
		label := "Diagram"
		if lang == "ko" {
			label = "다이어그램"
		}
		if !strings.Contains(out, `">`+label+`</span> <strong>Architecture &amp; flow</strong>`) {
			t.Fatal(out)
		}
		chartOut := string(whiteboardPanelPreview(`<ws:view><v:chart title="Latency &amp; P95">{"BODY-SECRET":1}</v:chart></ws:view>`, lang))
		if !strings.Contains(chartOut, `">`+label+`</span> <strong>Latency &amp; P95</strong>`) || strings.Contains(chartOut, "BODY-SECRET") {
			t.Fatalf("chart preview (%s): %s", lang, chartOut)
		}
	}
	for _, title := range []string{"雪の題", "!title!", "[title]", `\title\`, "*title*", "&title&"} {
		out := string(whiteboardPanelPreview(`<ws:view><v:article eyebrow="Context" title="`+html.EscapeString(title)+`" subtitle="Subtitle"><v:lead>Lead</v:lead></v:article></ws:view>`, "en"))
		if !strings.Contains(out, `</span> Context · <strong>`+html.EscapeString(title)+`</strong></p>`+"\n<p>Subtitle</p>\n<p>Lead</p>") {
			t.Fatal(out)
		}
	}
	for _, tc := range []struct{ source, want string }{
		{`This is <b>done</b>.`, "This is done."},
		{`Safe<script>BODY-SECRET</script>lead`, "Safe lead"},
		{`<p>One</p><p>Two</p>`, "One Two"},
	} {
		out := string(whiteboardPanelPreview(`<ws:view><v:lead>`+tc.source+`</v:lead></ws:view>`, "en"))
		if !strings.Contains(out, `</span> `+tc.want+`</p>`) {
			t.Fatal(out)
		}
	}
	out := string(whiteboardPanelPreview("Before prose.\n<ws:view><v:article title=\"Next\"/></ws:view>", "en"))
	if !strings.Contains(out, "<p>Before prose.</p>\n<p><span") {
		t.Fatal(out)
	}
	for n := panelPreviewMaxRunes - 16; n <= panelPreviewMaxRunes; n++ {
		out := string(whiteboardPanelPreview(strings.Repeat("x", n)+"\n\n<ws:view><v:article title=\"Late\"/></ws:view>", "en"))
		for _, bad := range []string{"\uE000", "\uE001", "WSB:"} {
			if strings.Contains(out, bad) {
				t.Fatalf("n=%d: %s", n, out)
			}
		}
	}
	field := strings.Repeat(`!&\*[]`, 100)
	source := `<ws:view><v:article title="` + html.EscapeString(field) + `"><v:lead>` + html.EscapeString(field) + `</v:lead></v:article></ws:view>`
	summary := previewViewSummary(source)
	if (len(summary)-len(strings.TrimRight(summary, `\`)))%2 != 0 || utf8.RuneCountInString(summary) > panelPreviewMaxRunes {
		t.Fatal(summary)
	}
	out = string(whiteboardPanelPreview(source, "en"))
	if strings.Contains(out, "**") || strings.Contains(out, "BODY-SECRET") {
		t.Fatal(out)
	}
	want := "Inline HTML content " + truncateRunes(field, 120) + " " + truncateRunes(field, 240)
	// Escaped source consumes the shared budget, so compare its exact visible prefix.
	got := strings.Join(strings.Fields(previewVisibleText(t, out)), " ")
	if !strings.HasPrefix(want, got) || utf8.RuneCountInString(got) > panelPreviewMaxRunes {
		t.Fatalf("display %q; expected prefix of %q", got, want)
	}
}

func TestWhiteboardPanelPreviewIndentedProse(t *testing.T) {
	for _, source := range []string{"    prose", "first\n\n    later"} {
		got := string(whiteboardPanelPreview(source, "en"))
		if !strings.Contains(got, "<p>") || strings.Contains(got, "<pre") || strings.Contains(got, "<code") {
			t.Fatalf("indented preview: %s", got)
		}
	}
	got := string(whiteboardPanelPreview("prose\n\n    later", "en"))
	if !strings.Contains(got, "later") {
		t.Fatalf("dropped indented paragraph: %s", got)
	}
	got = string(whiteboardPanelPreview("```go\n  inner\n```", "en"))
	if !strings.Contains(got, "<pre>") || !strings.Contains(got, "  inner") {
		t.Fatalf("fence: %s", got)
	}
}
