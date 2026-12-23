package wsdashboard

import (
	"encoding/json"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestScriptBundlesExposeServingParts(t *testing.T) {
	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dashboard", "tracker", "usage", "cards", "preview", "files", "companion", "companion-rig-studio", "frame", "settings", "tier-routing"} {
		parts, ok := bundles[name]
		if !ok || len(parts) == 0 {
			t.Errorf("bundle %q is missing or empty", name)
		}
	}
	root := manifestModuleRoot(t)
	for name, parts := range bundles {
		for i, part := range parts {
			if part.Body == "" {
				t.Errorf("bundle %q part %d is empty", name, i)
			}
			if part.File == "" {
				continue
			}
			if strings.HasSuffix(part.File, ".mjs") {
				t.Errorf("bundle %q includes generated module %q", name, part.File)
			}
			if !strings.HasPrefix(part.File, "internal/wsdashboard/assets/") && !strings.HasPrefix(part.File, "internal/wswhiteboard/assets/") {
				t.Errorf("bundle %q has non-module path %q", name, part.File)
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, part.File))
			if err != nil {
				t.Errorf("bundle %q part %q is not an authored source: %v", name, part.File, err)
			} else if string(raw) != part.Body {
				t.Errorf("bundle %q part %q body differs from authored source", name, part.File)
			}
		}
	}
}

func manifestModuleRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("go.mod not found")
		}
		root = parent
	}
}

func TestScriptBundlesPreserveOptionalSettingsExtras(t *testing.T) {
	_, err := buildDashboardAssets(wsdevassets.Embedded(), func(name string) ([]byte, error) {
		if name == "dashboard-settings-extras.js" {
			return nil, fs.ErrNotExist
		}
		return embeddedDashboardAsset(name)
	})
	if err != nil {
		t.Fatalf("optional settings extras became required: %v", err)
	}
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func assertFramePartsDropped(t *testing.T, a *dashboardAssets) {
	t.Helper()
	for name, parts := range map[string][]scriptPart{
		"wbFormParts": a.wbFormParts, "wbViewerParts": a.wbViewerParts,
		"trackerParts": a.trackerParts, "mentionParts": a.mentionParts,
		"usageParts": a.usageParts, "overviewParts": a.overviewParts,
		"cardsParts": a.cardsParts, "filesParts": a.filesParts, "webParts": a.webParts,
	} {
		if parts != nil {
			t.Errorf("%s retained %d parts after frame build, want dropped", name, len(parts))
		}
	}
}

// TestFramePartSpansPreserveSequence builds a synthetic frame with known
// inputs and checks the captured spans and rehydrated inspection parts
// against an independently written assembly: group order, whiteboard
// wrappers, group separators, generated and .mjs fragments, whiteboard
// origins, and non-ASCII text where Go byte offsets differ from UTF-16
// character offsets.
func TestFramePartSpansPreserveSequence(t *testing.T) {
	const nonASCII = "é😀"
	confirmBody := "confirm-" + nonASCII + "\n"
	answersBody := "answers-" + nonASCII
	toastBody := "toast"
	holdBody := "hold-confirm"
	railBody := "rail-" + nonASCII
	memoBody := "memo"
	shellBody := "shell-" + nonASCII
	previewBody := "preview"
	panelBody := "panelcard"
	mermaidInitBody := "mermaid-init-" + nonASCII
	mathInitBody := "math-init"

	formParts := []scriptPart{
		{file: "wb/form-a.js", content: "form-a-" + nonASCII + "\n"},
		{content: "\n"},
		{file: "form-b.js", content: "form-b"},
		{file: "form-generated.js", content: "form-generated", generated: true},
		{file: "form-module.mjs", content: "form-module"},
	}
	viewerParts := []scriptPart{
		{content: "(function () {\n"},
		{file: "svg-view.js", content: "viewer-" + nonASCII},
		{content: "overlay-generated", generated: true},
		{content: "\n;\n"},
		{file: "viewer.js", content: "viewer-body\n"},
		{content: "})();\n"},
	}
	trackerParts := []scriptPart{
		{file: "command-shortcut-classic.mjs", content: "shortcut-module"},
		{file: "tracker-a.js", content: "tracker-" + nonASCII},
		{content: "\n"},
		{file: "tracker-b.js", content: "tracker-b"},
	}
	mentionParts := []scriptPart{
		{file: "mention-a.js", content: "mention-" + nonASCII},
		{content: "\n"},
		{file: "mention-b.mjs", content: "mention-module"},
	}
	usageParts := []scriptPart{{file: "usage-a.js", content: "usage-" + nonASCII}}
	overviewParts := []scriptPart{
		{file: "overview-a.js", content: "overview"},
		{content: "\n;\n"},
		{file: "overview-b.js", content: "overview-b"},
	}
	cardsParts := []scriptPart{
		{file: "cards-lead.js", content: "cards-lead"},
		{content: "\n;\n"},
		{file: "cards-frag.js", content: "cards-frag-" + nonASCII},
	}
	filesParts := []scriptPart{{file: "files-a.js", content: "files-" + nonASCII}}
	webParts := []scriptPart{
		{file: "webcard-native.js", content: "web-a"},
		{content: "\n;\n"},
		{file: "webcard.js", content: "web-b"},
	}

	a := &dashboardAssets{
		wbFormParts: formParts, wbViewerParts: viewerParts,
		trackerParts: trackerParts, mentionParts: mentionParts, usageParts: usageParts,
		overviewParts: overviewParts, cardsParts: cardsParts, filesParts: filesParts, webParts: webParts,
		tierRoutingCSS: "tier-css", recoveryDumpScript: "dump();", tierRoutingScript: "tier();",
		data: pageAssetsData{
			Script: template.JS("script-body"), CSS: template.CSS("frame-css"),
			TrackerCSS: template.CSS("tracker-css"), WhiteboardCSS: template.CSS("wb-css"),
			XtermCSS: template.CSS("xterm-css"), ConfirmScript: template.JS(confirmBody),
			AnswersScript: template.JS(answersBody), ToastScript: template.JS(toastBody),
			HoldConfirmScript: template.JS(holdBody), RailScript: template.JS(railBody),
			MemoScript: template.JS(memoBody), ShellScript: template.JS(shellBody),
			PreviewScript: template.JS(previewBody), PanelScript: template.JS(panelBody),
			TerminalScript: template.JS("terminal-" + nonASCII),
			WebScript:      template.JS("web-a\n;\nweb-b"), SelectAllScript: template.JS("select-all"),
			CaptureScript: template.JS("capture"), MermaidInit: template.JS(mermaidInitBody),
			MathInit: template.JS(mathInitBody), MermaidFile: "mermaid-file.js", KaTeXFile: "katex-file.js",
			SettingsCSS: template.CSS("settings-css"), SettingsCatalog: template.JS("{}"),
			SettingsScript: template.JS("settings-script"),
		},
	}

	withWB := func(parts []scriptPart) []scriptPart {
		out := make([]scriptPart, len(parts))
		for i, part := range parts {
			part.wb = true
			out[i] = part
		}
		return out
	}
	wbBlock := []scriptPart{{content: "window.wbForm = function () {\n"}}
	wbBlock = append(wbBlock, withWB(formParts)...)
	wbBlock = append(wbBlock,
		scriptPart{content: "};\nwindow.wbMermaid = function () {\n"},
		scriptPart{file: "mermaid-init.js", content: mermaidInitBody},
		scriptPart{content: "};\nwindow.wbMermaidFile = \"mermaid-file.js\";\nwindow.wbMath = function () {\n"},
		scriptPart{file: "math-init.js", content: mathInitBody},
		scriptPart{content: "};\nwindow.wbKatexFile = \"katex-file.js\";"},
	)
	groups := [][]scriptPart{
		{{file: "confirm.js", content: confirmBody}},
		{{file: "answers.js", content: answersBody}},
		wbBlock,
		withWB(viewerParts),
		{{file: "toast.js", content: toastBody}},
		{{file: "hold-confirm.js", content: holdBody}},
		trackerParts,
		mentionParts,
		{{file: "rail.js", content: railBody}},
		{{file: "memo.js", content: memoBody}},
		usageParts,
		{{file: "shell.js", content: shellBody}},
		cardsParts,
		overviewParts,
		{{file: "preview.js", content: previewBody}},
		{{file: "panelcard.js", content: panelBody}},
		filesParts,
	}
	var expected []scriptPart
	for i, group := range groups {
		if i > 0 {
			expected = append(expected, scriptPart{content: "\n;\n"})
		}
		expected = append(expected, group...)
	}

	a.buildFrameFiles()
	assertFramePartsDropped(t, a)

	body := a.files[a.data.FrameScriptFile].body
	var wantBody strings.Builder
	for _, part := range expected {
		wantBody.WriteString(part.content)
	}
	if body != wantBody.String() {
		t.Fatalf("frame body differs from independent assembly")
	}
	if len(a.frameSpans) != len(expected) {
		t.Fatalf("frameSpans = %d spans, want %d independent parts", len(a.frameSpans), len(expected))
	}
	seenByteVsUTF16 := false
	off := 0
	for i, want := range expected {
		span := a.frameSpans[i]
		if span.file != want.file || span.generated != want.generated || span.wb != want.wb || span.start != off || span.end != off+len(want.content) {
			t.Errorf("span %d = %+v, want file=%q generated=%v wb=%v bytes [%d,%d)", i, span, want.file, want.generated, want.wb, off, off+len(want.content))
		}
		if span.start < 0 || span.end > len(body) || body[span.start:span.end] != want.content {
			t.Errorf("span %d bytes [%d,%d) do not slice part %q", i, span.start, span.end, want.file)
		}
		if len(want.content) != utf16Len(want.content) {
			seenByteVsUTF16 = true
		}
		off = span.end
	}
	if !seenByteVsUTF16 {
		t.Fatal("synthetic parts must include text whose byte length differs from its UTF-16 length")
	}
	if off != len(body) {
		t.Fatalf("spans tile %d bytes, frame body is %d bytes", off, len(body))
	}

	got := a.frameInspectionParts()
	if len(got) != len(expected) {
		t.Fatalf("frameInspectionParts = %d parts, want %d", len(got), len(expected))
	}
	for i, want := range expected {
		if got[i] != want {
			t.Errorf("inspection part %d = %+v, want %+v", i, got[i], want)
		}
	}

	// Source-map aliases stay in UTF-16 characters over the same sequence.
	var sm scriptSourceMapData
	if err := json.Unmarshal([]byte(a.data.ScriptSourceMap), &sm); err != nil {
		t.Fatalf("frame source map: %v", err)
	}
	type wantRange struct {
		file string
		char int
	}
	var wantRanges []wantRange
	charPos := 0
	for _, part := range expected {
		n := utf16Len(part.content)
		if part.file != "" && n > 0 {
			wantRanges = append(wantRanges, wantRange{part.file, charPos})
		}
		charPos += n
	}
	if len(sm.FrameFiles) != len(wantRanges) {
		t.Fatalf("FrameFiles = %d ranges, want %d", len(sm.FrameFiles), len(wantRanges))
	}
	for i, want := range wantRanges {
		if sm.FrameFiles[i].File != want.file || sm.FrameFiles[i].StartChar != want.char {
			t.Errorf("FrameFiles[%d] = %q@%d, want %q@%d", i, sm.FrameFiles[i].File, sm.FrameFiles[i].StartChar, want.file, want.char)
		}
	}
	webRanges := sm.ResourceFiles[a.data.FrameWebFile]
	if len(webRanges) != 2 || webRanges[0].File != "webcard-native.js" || webRanges[1].File != "webcard.js" {
		t.Errorf("FrameWebFile resource ranges = %+v, want webcard-native.js then webcard.js", webRanges)
	}

	// A repeat build call is a no-op over the retained final build.
	spansBefore := append([]framePartSpan(nil), a.frameSpans...)
	frameFileBefore := a.data.FrameScriptFile
	sourceMapBefore := string(a.data.ScriptSourceMap)
	a.buildFrameFiles()
	if a.data.FrameScriptFile != frameFileBefore || string(a.data.ScriptSourceMap) != sourceMapBefore || a.files[a.data.FrameScriptFile].body != body {
		t.Error("second buildFrameFiles changed the built frame")
	}
	if len(a.frameSpans) != len(spansBefore) {
		t.Fatalf("second buildFrameFiles changed span count %d -> %d", len(spansBefore), len(a.frameSpans))
	}
	for i, span := range spansBefore {
		if a.frameSpans[i] != span {
			t.Errorf("span %d changed on repeat build: %+v -> %+v", i, span, a.frameSpans[i])
		}
	}
}

// TestScriptBundlesFrameMatchesPriorAssembly checks the real embedded
// build: spans tile the retained frame body, rehydrated inspection parts
// equal the prior parts-first assembly reconstructed from the embedded
// sources, and the published frame bundle equals that prior sequence with
// whiteboard qualification, virtual replacements, and generated/.mjs
// exclusion applied.
func TestScriptBundlesFrameMatchesPriorAssembly(t *testing.T) {
	wsdevassets.Revert()
	assets, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	assertFramePartsDropped(t, assets)
	if len(assets.frameSpans) == 0 {
		t.Fatal("no frame spans captured")
	}
	body := assets.files[assets.data.FrameScriptFile].body
	off := 0
	for i, span := range assets.frameSpans {
		if span.start != off || span.end < span.start || span.end > len(body) {
			t.Fatalf("span %d = [%d,%d), want contiguous tiling at %d of %d bytes", i, span.start, span.end, off, len(body))
		}
		off = span.end
	}
	if off != len(body) {
		t.Fatalf("spans tile %d bytes, frame body is %d bytes", off, len(body))
	}

	prior := priorFrameInspectionSource(t, assets)
	got := assets.frameInspectionParts()
	if len(got) != len(prior) {
		t.Fatalf("inspection parts = %d, prior assembly = %d", len(got), len(prior))
	}
	for i, want := range prior {
		if got[i] != want {
			t.Errorf("inspection part %d = file=%q generated=%v wb=%v body %d bytes, want file=%q generated=%v wb=%v body %d bytes", i, got[i].file, got[i].generated, got[i].wb, len(got[i].content), want.file, want.generated, want.wb, len(want.content))
		}
	}

	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	wantFrame := priorFrameBundle(t, prior)
	gotFrame := bundles["frame"]
	if len(gotFrame) != len(wantFrame) {
		t.Fatalf("frame bundle = %d parts, prior transformed sequence = %d", len(gotFrame), len(wantFrame))
	}
	for i, want := range wantFrame {
		if gotFrame[i] != want {
			t.Errorf("frame part %d = file=%q body %d bytes, want file=%q body %d bytes", i, gotFrame[i].File, len(gotFrame[i].Body), want.File, len(want.Body))
		}
	}
}

func priorFrameInspectionSource(t *testing.T, built *dashboardAssets) []scriptPart {
	t.Helper()
	snap := wsdevassets.Embedded()
	wordRead := readWithWordNavFor(snap, embeddedDashboardAsset)
	readParts := func(read func(string) ([]byte, error), names []string, sep string) []scriptPart {
		t.Helper()
		parts, _, err := readNamedScriptParts(read, names, sep)
		if err != nil {
			t.Fatal(err)
		}
		return parts
	}
	tracker := readParts(wordRead, append([]string{"command-shortcut-classic.mjs"}, trackerScriptFiles...), "")
	mention := readParts(wordRead, dashboardMentionScriptFiles, "\n")
	overview := readParts(wordRead, dashboardOverviewScriptFiles, "\n;\n")
	usage := readParts(embeddedDashboardAsset, usageScriptFiles, "")
	cardsLead := readParts(wordRead, dashboardCardsLeadScriptFiles, "\n;\n")
	cardsFrag := readParts(embeddedDashboardAsset, cardsScriptFiles, "")
	cards := append(append(append([]scriptPart(nil), cardsLead...), scriptPart{content: "\n;\n"}), cardsFrag...)
	files := readParts(wordRead, append([]string{filesSortGroupModule}, filesScriptFiles...), "")
	_, formFrags, viewerFrags, err := wswhiteboard.PageAssetsAndFragmentsFor(snap)
	if err != nil {
		t.Fatal(err)
	}
	convert := func(frags []wswhiteboard.ScriptFragment) []scriptPart {
		out := make([]scriptPart, len(frags))
		for i, frag := range frags {
			out[i] = scriptPart{file: frag.File, content: frag.Body, generated: frag.Generated, wb: true}
		}
		return out
	}
	temp := &dashboardAssets{
		wbFormParts: convert(formFrags), wbViewerParts: convert(viewerFrags),
		trackerParts: tracker, mentionParts: mention, usageParts: usage,
		overviewParts: overview, cardsParts: cards, filesParts: files,
		data: built.data,
	}
	var source []scriptPart
	for i, group := range frameScriptGroups(temp, frameWhiteboardBlock(temp)) {
		if i > 0 {
			source = append(source, scriptPart{content: "\n;\n"})
		}
		source = append(source, group...)
	}
	return source
}

func priorFrameBundle(t *testing.T, source []scriptPart) []ScriptPart {
	t.Helper()
	whiteboardBundles, err := wswhiteboard.ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	previewParts, err := dashboardScriptParts(previewScriptFiles, "")
	if err != nil {
		t.Fatal(err)
	}
	railParts, err := dashboardScriptParts(railScriptFiles, "")
	if err != nil {
		t.Fatal(err)
	}
	shellParts, err := dashboardScriptParts(dashboardShellScriptFiles, "\n;\n")
	if err != nil {
		t.Fatal(err)
	}
	replacements := map[string][]ScriptPart{
		"answers.js": convertWhiteboardParts(whiteboardBundles["answers"]),
		"preview.js": previewParts,
		"rail.js":    railParts,
		"shell.js":   shellParts,
	}
	var frame []ScriptPart
	for _, part := range source {
		file := part.file
		if part.wb && file != "" {
			file = "wb/" + strings.TrimPrefix(file, "wb/")
		}
		if replacement, ok := replacements[file]; ok {
			frame = append(frame, replacement...)
			continue
		}
		if file == "mermaid-init.js" || file == "math-init.js" {
			file = "wb/" + file
		}
		if part.generated || (file != "" && strings.HasSuffix(file, ".mjs")) {
			continue
		}
		outFile := ""
		if file != "" {
			if strings.HasPrefix(file, "wb/") {
				outFile = "internal/wswhiteboard/assets/" + strings.TrimPrefix(file, "wb/")
			} else {
				outFile = "internal/wsdashboard/assets/" + file
			}
		}
		frame = append(frame, ScriptPart{File: outFile, Body: part.content})
	}
	return frame
}
