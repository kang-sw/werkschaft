package wsdashboard

import (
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

func assertFramePartsDropped(t *testing.T, a *dashboardAssets) {
	t.Helper()
	for name, parts := range map[string][]scriptPart{
		"wbFormParts": a.wbFormParts, "wbViewerParts": a.wbViewerParts,
		"trackerParts": a.trackerParts, "mentionParts": a.mentionParts, "memoParts": a.memoParts,
		"usageParts": a.usageParts, "overviewParts": a.overviewParts,
		"cardsParts": a.cardsParts, "filesParts": a.filesParts, "terminalParts": a.terminalParts, "webParts": a.webParts,
	} {
		if parts != nil {
			t.Errorf("%s retained %d parts after frame build, want dropped", name, len(parts))
		}
	}
}

// Spans are Go byte ranges: rehydration must reproduce the ordered parts
// (named, unnamed, generated, wb) exactly, including non-ASCII text.
func TestFramePartSpansPreserveSequence(t *testing.T) {
	parts := []scriptPart{
		{file: "a.js", content: "é😀"},
		{content: "\n;\n"},
		{file: "gen.js", content: "gen", generated: true},
		{content: "unnamed-gen", generated: true},
		{file: "wb/b.js", content: "wb", wb: true},
		{file: "mod.mjs", content: "m"},
		{content: "tail"},
	}
	a := &dashboardAssets{
		frameSpans: captureFrameSpans(parts),
		files:      map[string]dashboardFile{"frame.js": {body: "é😀\n;\ngenunnamed-genwbmtail"}},
		data:       pageAssetsData{FrameScriptFile: "frame.js"},
	}
	if end := a.frameSpans[0].end; end != len(parts[0].content) || end == len(utf16.Encode([]rune(parts[0].content))) {
		t.Errorf("first span end = %d, want %d bytes (not the UTF-16 length)", end, len(parts[0].content))
	}
	got := a.frameInspectionParts()
	if len(got) != len(parts) {
		t.Fatalf("frameInspectionParts = %d parts, want %d", len(got), len(parts))
	}
	for i, want := range parts {
		if got[i] != want {
			t.Errorf("part %d = %+v, want %+v", i, got[i], want)
		}
	}
}

// The real embedded build: rehydrated parts equal the prior parts-first
// assembly, and the published frame equals that sequence transformed
// (wb qualification, replacements, generated/.mjs exclusion).
func TestScriptBundlesFrameMatchesPriorAssembly(t *testing.T) {
	wsdevassets.Revert()
	assets, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	assertFramePartsDropped(t, assets)

	prior := priorFrameInspectionSource(t, assets)
	got := assets.frameInspectionParts()
	if len(got) != len(prior) {
		t.Fatalf("inspection parts = %d, prior assembly = %d", len(got), len(prior))
	}
	for i, want := range prior {
		if got[i] != want {
			t.Errorf("inspection part %d = file=%q gen=%v wb=%v %d bytes, want file=%q gen=%v wb=%v %d bytes",
				i, got[i].file, got[i].generated, got[i].wb, len(got[i].content), want.file, want.generated, want.wb, len(want.content))
		}
	}

	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	wantFrame := priorFrameBundle(t, prior)
	gotFrame := bundles["frame"]
	if len(gotFrame) != len(wantFrame) {
		t.Fatalf("frame bundle = %d parts, prior transformed = %d", len(gotFrame), len(wantFrame))
	}
	for i, want := range wantFrame {
		if gotFrame[i] != want {
			t.Errorf("frame part %d = file=%q %d bytes, want file=%q %d bytes", i, gotFrame[i].File, len(gotFrame[i].Body), want.File, len(want.Body))
		}
	}
}

func priorFrameInspectionSource(t *testing.T, built *dashboardAssets) []scriptPart {
	t.Helper()
	snap := wsdevassets.Embedded()
	wordRead := readWithWordNavFor(snap, embeddedDashboardAsset)
	readParts := func(read func(string) ([]byte, error), names []string, sep string) []scriptPart {
		parts, _, err := readNamedScriptParts(read, names, sep)
		if err != nil {
			t.Fatal(err)
		}
		return parts
	}
	overviewLead := readParts(wordRead, dashboardOverviewLeadScriptFiles, "\n;\n")
	overviewFrag := readParts(embeddedDashboardAsset, overviewScriptFiles, "")
	overviewParts := make([]scriptPart, 0, len(overviewLead)+1+len(overviewFrag))
	overviewParts = append(overviewParts, overviewLead...)
	if len(overviewLead) > 0 && len(overviewFrag) > 0 {
		overviewParts = append(overviewParts, scriptPart{content: "\n;\n"})
	}
	overviewParts = append(overviewParts, overviewFrag...)
	cardsLead := readParts(wordRead, dashboardCardsLeadScriptFiles, "\n;\n")
	cardsFrag := readParts(embeddedDashboardAsset, cardsScriptFiles, "")
	_, formFrags, viewerFrags, err := wswhiteboard.PageAssetsAndFragmentsFor(snap)
	if err != nil {
		t.Fatal(err)
	}
	convert := func(frags []wswhiteboard.ScriptFragment) []scriptPart {
		out := make([]scriptPart, len(frags))
		for i, frag := range frags {
			out[i] = scriptPart{file: frag.File, content: frag.Body, generated: frag.Generated, wb: true} // mirrors pages.go
		}
		return out
	}
	temp := &dashboardAssets{
		wbFormParts: convert(formFrags), wbViewerParts: convert(viewerFrags),
		trackerParts:  readParts(wordRead, append([]string{"command-shortcut-classic.mjs"}, trackerScriptFiles...), ""),
		mentionParts:  readParts(wordRead, dashboardMentionScriptFiles, "\n"),
		memoParts:     readParts(embeddedDashboardAsset, []string{"memo-markdown.js", "memo.js"}, "\n;\n"),
		usageParts:    readParts(embeddedDashboardAsset, usageScriptFiles, ""),
		overviewParts: overviewParts,
		cardsParts:    append(append(append([]scriptPart(nil), cardsLead...), scriptPart{content: "\n;\n"}), cardsFrag...),
		filesParts:    readParts(wordRead, append([]string{filesSortGroupModule, cardOpenModule}, filesScriptFiles...), ""),
		data:          built.data,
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
	wbBundles, err := wswhiteboard.ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	parts := func(files []string, sep string) []ScriptPart {
		out, err := dashboardScriptParts(files, sep)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	replacements := map[string][]ScriptPart{
		"answers.js": convertWhiteboardParts(wbBundles["answers"]),
		"preview.js": parts(previewScriptFiles, ""),
		"rail.js":    parts(railScriptFiles, ""),
		"shell.js":   parts(dashboardShellScriptFiles, "\n;\n"),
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
		if part.generated || strings.HasSuffix(file, ".mjs") {
			continue
		}
		out := ""
		if file != "" {
			out = dashboardManifestPath(file)
		}
		frame = append(frame, ScriptPart{File: out, Body: part.content})
	}
	return frame
}

func TestOverviewBundleAssemblyPreservesLeadSeparator(t *testing.T) {
	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	parts := bundles["overview"]
	if len(parts) < len(overviewScriptFiles)+1 {
		t.Fatalf("overview bundle has %d parts, want at least %d", len(parts), len(overviewScriptFiles)+1)
	}
	tail := parts[len(parts)-len(overviewScriptFiles):]
	for i, name := range overviewScriptFiles {
		wantFile := dashboardManifestPath(name)
		if tail[i].File != wantFile {
			t.Errorf("overview tail[%d].File = %q, want %q", i, tail[i].File, wantFile)
		}
	}
	sepPart := parts[len(parts)-len(overviewScriptFiles)-1]
	if sepPart.File != "" || sepPart.Body != "\n;\n" {
		t.Errorf("part before overview fragments = %+v, want unnamed \\n;\\n separator", sepPart)
	}
	fullOverview, err := dashboardTestAsset("overview.js")
	if err != nil {
		t.Fatal(err)
	}
	var joinedTail strings.Builder
	for _, p := range tail {
		joinedTail.WriteString(p.Body)
	}
	if joinedTail.String() != string(fullOverview) {
		t.Error("overview bundle fragments do not concatenate verbatim to logical overview.js")
	}

	built, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	gotOverview := string(built.data.OverviewScript)
	if !strings.HasSuffix(gotOverview, string(fullOverview)) {
		t.Error("OverviewScript does not end with verbatim logical overview.js")
	}
	prefix := strings.TrimSuffix(gotOverview, string(fullOverview))
	if prefix != "" && !strings.HasSuffix(prefix, "\n;\n") {
		t.Errorf("OverviewScript lead prefix does not end with \\n;\\n separator: tail=%q", prefix[max(0, len(prefix)-12):])
	}
}
