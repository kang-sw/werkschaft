package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestAssembleDashboardScriptsUTF16SourceMap(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	var sm scriptSourceMapData
	if err := json.Unmarshal([]byte(a.data.ScriptSourceMap), &sm); err != nil {
		t.Fatalf("unmarshal ScriptSourceMap: %v", err)
	}
	read := readWithWordNavFor(wsdevassets.Current(), embeddedDashboardAsset)
	wantFiles := make([]string, 0, len(dashboardScriptFiles))
	for _, name := range dashboardScriptFiles {
		raw, err := read(name)
		if err != nil {
			t.Fatalf("read dashboard script %q: %v", name, err)
		}
		if len(raw) == 0 {
			if !generatedModuleName.MatchString(name) {
				t.Fatalf("static dashboard script %q is empty", name)
			}
			continue
		}
		wantFiles = append(wantFiles, name)
	}
	if len(wantFiles) == 0 {
		t.Fatal("wantFiles is empty")
	}
	if len(sm.Files) != len(wantFiles) {
		t.Fatalf("files len = %d, want %d", len(sm.Files), len(wantFiles))
	}
	wantUTF16 := len(utf16.Encode([]rune(string(a.data.Script))))
	if sm.TotalChars != wantUTF16 {
		t.Fatalf("TotalChars = %d, want %d", sm.TotalChars, wantUTF16)
	}
	prevChar := 0
	prevEndLine := 0
	for i, f := range sm.Files {
		if f.File != wantFiles[i] {
			t.Fatalf("file[%d] = %q, want %q", i, f.File, wantFiles[i])
		}
		if f.StartChar != prevChar || f.EndChar <= f.StartChar {
			t.Fatalf("non-contiguous char span for %s: %+v (prevEnd=%d)", f.File, f, prevChar)
		}
		if f.StartLine < 1 || f.StartLine < prevEndLine || f.EndLine < f.StartLine {
			t.Fatalf("invalid line span for %s: %+v (prevEndLine=%d)", f.File, f, prevEndLine)
		}
		prevChar = f.EndChar
		prevEndLine = f.EndLine
	}
	if prevChar != sm.TotalChars {
		t.Fatalf("last EndChar = %d, want TotalChars = %d", prevChar, sm.TotalChars)
	}
	if sm.ScriptFile == "" || sm.ScriptFile != a.data.ScriptFile {
		t.Fatalf("sm.ScriptFile = %q, want %q", sm.ScriptFile, a.data.ScriptFile)
	}
	if a.data.FrameSourceMapFile == "" {
		t.Fatal("FrameSourceMapFile is empty")
	}
	frameBody, ok := a.files[a.data.FrameSourceMapFile]
	if !ok {
		t.Fatalf("missing %s in a.files", a.data.FrameSourceMapFile)
	}
	if !strings.HasPrefix(frameBody.body, "window.wsSourceMap=") {
		t.Fatalf("unexpected frame source map body prefix: %q", frameBody.body[:min(32, len(frameBody.body))])
	}
}

func TestAssembleDashboardScriptsNonASCIIBoundary(t *testing.T) {
	// Verify UTF-16 code unit counts (bmp 3-byte rune = 1 unit, astral emoji = 2 units)
	// and files missing trailing newlines stay exact across concatenation boundaries.
	orig := dashboardScriptFiles
	defer func() { dashboardScriptFiles = orig }()
	dashboardScriptFiles = []string{"a.js", "b.js", "c.js"}
	files := map[string]string{
		"a.js": "var x='…😀';\n", // 11 UTF-16 units: 7 ascii + 1 ('…') + 2 ('😀') + 2 ("';") + 1 ('\n') = 13? Verify below via utf16.Encode!
		"b.js": "var y=1;",      // No trailing newline
		"c.js": "var z=2;\n",    // Shares line 2 with b.js
	}
	raw, sm, err := assembleDashboardScripts(func(name string) ([]byte, error) {
		return []byte(files[name]), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != files["a.js"]+files["b.js"]+files["c.js"] {
		t.Fatalf("raw mismatch: %q", string(raw))
	}
	uA := len(utf16.Encode([]rune(files["a.js"])))
	uB := len(utf16.Encode([]rune(files["b.js"])))
	uC := len(utf16.Encode([]rune(files["c.js"])))
	if sm.TotalChars != uA+uB+uC || sm.TotalLines != 2 {
		t.Fatalf("totals = (%d chars, %d lines), want (%d, 2)", sm.TotalChars, sm.TotalLines, uA+uB+uC)
	}
	// Literal codes keep the encoder from only being checked against itself.
	if sm.Files[0].LineCodes != "N" || sm.Files[2].LineCodes != "J" {
		t.Fatalf("line codes = %q, %q; want \"N\", \"J\"", sm.Files[0].LineCodes, sm.Files[2].LineCodes)
	}
	if !reflect.DeepEqual(sm.Files[0], scriptFileRange{File: "a.js", StartChar: 0, EndChar: uA, StartLine: 1, EndLine: 1, LineStarts: []int{0, uA}, LineCodes: lineStartCodes([]int{0, uA})}) {
		t.Fatalf("file 0 = %+v", sm.Files[0])
	}
	if !reflect.DeepEqual(sm.Files[1], scriptFileRange{File: "b.js", StartChar: uA, EndChar: uA + uB, StartLine: 2, EndLine: 2, LineStarts: []int{0}}) {
		t.Fatalf("file 1 = %+v", sm.Files[1])
	}
	if !reflect.DeepEqual(sm.Files[2], scriptFileRange{File: "c.js", StartChar: uA + uB, EndChar: uA + uB + uC, StartLine: 2, EndLine: 2, LineStarts: []int{0, uC}, LineCodes: lineStartCodes([]int{0, uC})}) {
		t.Fatalf("file 2 = %+v", sm.Files[2])
	}
}

func TestSourceMapAndSysOpenPageDelivery(t *testing.T) {
	f := startPageFixture(t)
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}

	// Standalone shell / index and standalone session include inline window.wsSourceMap before main script.
	for _, path := range []string{"/", "/s/livesession"} {
		res, err := testClient().Get(f.base + path)
		if err != nil {
			t.Fatal(err)
		}
		page := readBody(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, res.StatusCode)
		}
		idxMap := strings.Index(page, "window.wsSourceMap =")
		idxScript := strings.Index(page, "var WsJank")
		if !strings.Contains(page, "//# sourceURL="+f.base+"/s/") {
			t.Fatal("inline bundle needs absolute same-origin identity")
		}
		if idxMap < 0 || idxScript <= idxMap {
			t.Fatalf("GET %s missing or out-of-order inline wsSourceMap (map=%d script=%d)", path, idxMap, idxScript)
		}
		if !strings.Contains(page, `data-sysopen="1"`) {
			t.Fatalf("GET %s missing data-sysopen on local viewer", path)
		}
	}

	// Framed session delivers external FrameSourceMapFile before ScriptFile.
	res, err := testClient().Get(f.base + "/s/livesession?frame=1")
	if err != nil {
		t.Fatal(err)
	}
	framePage := readBody(t, res)
	idxMapTag := strings.Index(framePage, `<script src="/s/`+a.data.FrameSourceMapFile+`"></script>`)
	idxMainTag := strings.Index(framePage, `<script src="/s/`+a.data.ScriptFile+`"></script>`)
	if idxMapTag < 0 || idxMainTag <= idxMapTag {
		t.Fatalf("framed session missing or out-of-order FrameSourceMapFile (map=%d main=%d)", idxMapTag, idxMainTag)
	}
}

func TestFrameScriptSourceMapSubFiles(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	var sm scriptSourceMapData
	if err := json.Unmarshal([]byte(a.data.ScriptSourceMap), &sm); err != nil {
		t.Fatal(err)
	}
	if sm.FrameScriptFile == "" || sm.FrameScriptFile != a.data.FrameScriptFile {
		t.Fatalf("sm.FrameScriptFile = %q, want %q", sm.FrameScriptFile, a.data.FrameScriptFile)
	}
	frameBody := a.files[a.data.FrameScriptFile].body
	if frameBody == "" {
		t.Fatal("empty FrameScriptFile body")
	}

	byName := map[string]scriptFileRange{}
	prevEndChar := 0
	prevEndLine := 1
	for _, r := range sm.FrameFiles {
		if r.StartChar < prevEndChar || r.EndChar <= r.StartChar {
			t.Fatalf("non-monotonic FrameFiles char range for %s: %+v (prevEnd=%d)", r.File, r, prevEndChar)
		}
		if r.StartLine < prevEndLine || r.EndLine < r.StartLine {
			t.Fatalf("non-monotonic FrameFiles line range for %s: %+v (prevEndLine=%d)", r.File, r, prevEndLine)
		}
		prevEndChar = r.EndChar
		prevEndLine = r.EndLine
		if _, dup := byName[r.File]; dup {
			t.Fatalf("duplicate FrameFiles entry %q", r.File)
		}
		byName[r.File] = r
	}

	expected := []string{
		"confirm.js", "answers.js", "form.js", "code.js", "pill.js", "pill-ui.js", "wb/rail.js",
		"stream.js", "stream-payload.js", "stream-lazy.js", "stream-navigation-init.js", "stream-view.js", "stream-view-owner.js", "panel-diff.js", "card-find.js",
		"mermaid-init.js", "svg-view.js", "viewer.js", "toast.js", "hold-confirm.js",
		"tracker.js", "tracker-mount.js", "mention.js", "capsules-helpers.js", "capsules-render.js", "capsules.js", "ws-input-helpers.js", "ws-input.js",
		"rail.js", "memo-markdown.js", "memo.js", "usage.js", "usage-icons.js", "usage-charts.js", "usage-charts-mode.js", "usage-werk.js", "usage-werk-details.js", "usage-werk-table.js", "usage-popover-slots.js", "usage-popover-slots-rows.js", "usage-token-matrix.js", "usage-token-view-a.js", "usage-token-view-c.js", "usage-token-view-d.js", "usage-token-view-d-render.js", "usage-popover-render.js", "usage-popover.js", "shell.js", "gallery.js", "gal-launch-helpers.js", "gal-launch.js",
		"cards.js", "cards-toolbar.js", "cards-toolbar-swap.js", "cards-gallery.js", "cards-gallery-away.js", "cards-gallery-cursor.js", "cards-view-state.js", "cards-gallery-nav.js", "cards-gallery-global.js", "cards-gallery-global-panels.js", "cards-zoom.js", "cards-unit.js", "cards-sheet.js", "cards-drag.js", "cards-mount.js",
		"overview-cards.js", "overview-refresh.js", "overview.js", "preview.js", "panelcard.js",
		"files-dnd.js", "files.js", "files-arranged.js", "files-views.js", "files-search.js", "files-write.js", "files-dom.js",
	}
	lines := strings.Split(frameBody, "\n")
	for _, name := range expected {
		r, ok := byName[name]
		if !ok {
			t.Fatalf("missing %q in sm.FrameFiles", name)
		}
		if r.EndLine > len(lines) {
			t.Fatalf("%s EndLine=%d exceeds total lines=%d", name, r.EndLine, len(lines))
		}
	}

	// The split fragments remain adjacent in both the file list and the frame.
	streamRange := byName["stream.js"]
	payloadRange := byName["stream-payload.js"]
	lazyRange := byName["stream-lazy.js"]
	for i, r := range sm.FrameFiles {
		if r.File == "stream.js" && (i+1 >= len(sm.FrameFiles) || sm.FrameFiles[i+1].File != "stream-payload.js") {
			t.Fatal("stream-payload.js must immediately follow stream.js")
		}
		if r.File == "stream-payload.js" && (i+1 >= len(sm.FrameFiles) || sm.FrameFiles[i+1].File != "stream-lazy.js") {
			t.Fatal("stream-lazy.js must immediately follow stream-payload.js")
		}
		if r.File == "stream-view.js" && (i+1 >= len(sm.FrameFiles) || sm.FrameFiles[i+1].File != "stream-view-owner.js") {
			t.Fatal("stream-view-owner.js must immediately follow stream-view.js")
		}
		if r.File == "pill.js" && (i+1 >= len(sm.FrameFiles) || sm.FrameFiles[i+1].File != "pill-ui.js") {
			t.Fatal("pill-ui.js must immediately follow pill.js")
		}
	}
	units := utf16.Encode([]rune(frameBody))
	if payloadRange.StartChar != streamRange.EndChar || lazyRange.StartChar != payloadRange.EndChar || lazyRange.EndChar > len(units) {
		t.Fatalf("noncontiguous or out-of-frame stream ranges: %+v, %+v, %+v", streamRange, payloadRange, lazyRange)
	}
	prevEndLine = streamRange.EndLine
	for _, frag := range []struct {
		name string
		rng  scriptFileRange
	}{
		{"stream-payload.js", payloadRange},
		{"stream-lazy.js", lazyRange},
	} {
		raw, err := os.ReadFile("../wswhiteboard/assets/" + frag.name)
		if err != nil {
			t.Fatal(err)
		}
		source := string(raw)
		if strings.Contains(source, "\r") || !strings.HasSuffix(source, "\n") {
			t.Fatalf("%s must retain LF line endings and its trailing LF", frag.name)
		}
		mapped := string(utf16.Decode(units[frag.rng.StartChar:frag.rng.EndChar]))
		if mapped != source || frag.rng.EndChar-frag.rng.StartChar != len(utf16.Encode([]rune(source))) {
			t.Fatalf("%s UTF16 range differs from raw source", frag.name)
		}
		if strings.Count(frameBody, source) != 1 {
			t.Fatalf("%s raw source must occur exactly once in the frame", frag.name)
		}
		prefix := string(utf16.Decode(units[:frag.rng.StartChar]))
		wantStartLine := 1 + strings.Count(prefix, "\n")
		wantEndLine := wantStartLine + strings.Count(source, "\n") - 1
		if !strings.HasSuffix(prefix, "\n") || frag.rng.StartLine != prevEndLine+1 ||
			frag.rng.StartLine != wantStartLine || frag.rng.EndLine != wantEndLine {
			t.Fatalf("%s line range = %d..%d, want %d..%d adjacent to previous ending at %d",
				frag.name, frag.rng.StartLine, frag.rng.EndLine, wantStartLine, wantEndLine, prevEndLine)
		}
		prevEndLine = frag.rng.EndLine
	}

	// Verify specific sub-file lines map directly to their source lines inside FrameScriptFile.
	cardsRange := byName["cards.js"]
	cardsFirstLine := lines[cardsRange.StartLine-1]
	if !strings.HasPrefix(cardsFirstLine, "/*") && !strings.Contains(cardsFirstLine, "use strict") && !strings.Contains(string(a.data.CardsScript), cardsFirstLine) {
		t.Fatalf("unexpected cards.js start line %q at line %d", cardsFirstLine, cardsRange.StartLine)
	}
	pillRange := byName["pill.js"]
	pillUIRange := byName["pill-ui.js"]
	if pillUIRange.StartChar != pillRange.EndChar || pillUIRange.StartLine != pillRange.EndLine+1 {
		t.Fatalf("noncontiguous pill ranges: %+v, %+v", pillRange, pillUIRange)
	}
	svRange := byName["stream-view.js"]
	svOwnerRange := byName["stream-view-owner.js"]
	if svOwnerRange.StartChar != svRange.EndChar || svOwnerRange.StartLine != svRange.EndLine+1 {
		t.Fatalf("noncontiguous stream-view ranges: %+v, %+v", svRange, svOwnerRange)
	}
	for _, name := range []string{"stream-view.js", "stream-view-owner.js"} {
		r := byName[name]
		slice := strings.Join(lines[r.StartLine-1:r.EndLine], "\n")
		if !strings.Contains(string(a.data.FormScript), slice) {
			t.Fatalf("%s mapped line slice not contained in FormScript", name)
		}
		if strings.Count(frameBody, slice) != 1 {
			t.Fatalf("%s slice appeared %d times in FrameScriptFile, want 1", name, strings.Count(frameBody, slice))
		}
	}
}

// Check every emitted offset against the actual embedded fragments, not a
// proportional estimate: long lines, astral runes and shared-line joins matter.
func TestScriptLineStartMetadata(t *testing.T) {
	wsdevassets.Revert()
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	var sm scriptSourceMapData
	if err := json.Unmarshal([]byte(a.data.ScriptSourceMap), &sm); err != nil {
		t.Fatal(err)
	}
	inlineRanges := sm.InlineFiles
	if len(inlineRanges) == 0 {
		inlineRanges = sm.Files
	}
	type rangeGroup struct {
		source string
		ranges []scriptFileRange
	}
	groups := []rangeGroup{
		{string(a.data.Script), sm.Files},
		{a.files[a.data.FrameScriptFile].body, sm.FrameFiles},
		{normalizeInlineScript(string(a.data.Script)), inlineRanges},
	}
	for name, ranges := range sm.ResourceFiles {
		file, ok := a.files[name]
		if !ok {
			t.Fatalf("resource %s is not served", name)
		}
		groups = append(groups, rangeGroup{file.body, ranges})
	}
	for _, group := range groups {
		units := utf16.Encode([]rune(group.source))
		for _, f := range group.ranges {
			fragment := units[f.StartChar:f.EndChar]
			want := []int{0}
			for i, unit := range fragment {
				if unit == '\n' {
					want = append(want, i+1)
				}
			}
			starts := testLineStarts(t, f)
			if !reflect.DeepEqual(starts, want) {
				t.Fatalf("%s line index differs", f.File)
			}
			// Parity with the previous base36-comma wire format.
			legacy, err := decodeLegacyLineDeltas(encodeLegacyLineDeltas(want))
			if err != nil {
				t.Fatalf("%s legacy round trip: %v", f.File, err)
			}
			if !reflect.DeepEqual(starts, legacy) {
				t.Fatalf("%s line starts differ from the legacy encoding", f.File)
			}
			wantLine := 1
			for pos := range fragment {
				if pos > 0 && fragment[pos-1] == '\n' {
					wantLine++
				}
				line := sort.Search(len(starts), func(i int) bool { return starts[i] > pos })
				if line != wantLine {
					t.Fatalf("%s char %d: line=%d want=%d", f.File, pos, line, wantLine)
				}
			}
		}
	}
	if scriptHash([]byte(a.data.InlineScript)) != sm.InlineHash {
		t.Fatal("served inline bytes do not match their identity")
	}
	if sm.InlineHash == sm.BundleHash && len(sm.InlineFiles) != 0 {
		t.Fatal("duplicate inline line metadata")
	}
	if sm.BundleHash != scriptHash([]byte(a.data.Script)) || len(sm.BundleHash) != 64 {
		t.Fatal("bundle identity differs")
	}
	inline := normalizeInlineScript(string(a.data.Script))
	if sm.InlineHash != scriptHash([]byte(inline)) {
		t.Fatal("inline identity differs")
	}
	if string(a.data.withInlineOrigin("http://localhost:1234").InlineSourceURL) != "\n//# sourceURL=http://localhost:1234/s/"+sm.InlineScriptFile+"\n" {
		t.Fatal("inline sourceURL must name the indexed bytes")
	}

	// The size ceiling is only meaningful with every generated module present.
	// It runs last so an unbuilt skip never drops the assertions above.
	missing, err := missingSourceMapGeneratedModules(func(name string) ([]byte, error) {
		return generatedAssetFrom(nil, name)
	})
	if err != nil {
		t.Fatalf("read generated modules: %v", err)
	}
	if len(missing) > 0 {
		msg := fmt.Sprintf("frontend build has not run; node frontend/build.mjs emits %s", strings.Join(missing, ", "))
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	t.Logf("compact source map: %d bytes", len(a.data.ScriptSourceMap))
	if len(a.data.ScriptSourceMap) > 500000 {
		t.Fatalf("compact source map grew to %d bytes (limit 500000)", len(a.data.ScriptSourceMap))
	}
}

// sourceMapGeneratedModules derives the generated modules whose bytes feed the
// source map from the script manifests themselves.
func sourceMapGeneratedModules() []string {
	var modules []string
	for _, manifest := range [][]string{
		dashboardScriptFiles,
		dashboardMentionScriptFiles,
		dashboardOverviewLeadScriptFiles,
		dashboardCardsLeadScriptFiles,
		dashboardShellScriptFiles,
		generatedCommandScriptFiles,
		filesScriptFiles,
		{filesSortGroupModule, cardOpenModule},
		trackerScriptFiles,
		{commandShortcutModule},
		{captureSerializationModule},
		railScriptFiles,
		usageScriptFiles,
		cardsScriptFiles,
		overviewScriptFiles,
		previewScriptFiles,
		dashboardWebScriptFiles,
	} {
		for _, name := range manifest {
			if generatedModuleName.MatchString(name) {
				modules = append(modules, name)
			}
		}
	}
	slices.Sort(modules)
	return slices.Compact(modules)
}

// missingSourceMapGeneratedModules reports the modules that are absent or empty.
// Any other read failure is returned.
func missingSourceMapGeneratedModules(read func(string) ([]byte, error)) ([]string, error) {
	var missing []string
	for _, name := range sourceMapGeneratedModules() {
		raw, err := read(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, name)
		case err != nil:
			return nil, fmt.Errorf("%s: %w", name, err)
		case len(raw) == 0:
			missing = append(missing, name)
		}
	}
	return missing, nil
}

func TestScriptLineStartMetadataMissingModuleGuard(t *testing.T) {
	modules := sourceMapGeneratedModules()
	if len(modules) == 0 || !slices.IsSorted(modules) || len(slices.Compact(slices.Clone(modules))) != len(modules) {
		t.Fatalf("modules must be non-empty, sorted and unique: %v", modules)
	}
	for _, want := range []string{"capture-serialization.mjs", "files-sort-group-classic.mjs", "model-picker-classic.mjs", "command-modal-classic.mjs"} {
		if !slices.Contains(modules, want) {
			t.Fatalf("modules lack %s: %v", want, modules)
		}
	}

	missing, err := missingSourceMapGeneratedModules(func(string) ([]byte, error) { return []byte("x"), nil })
	if err != nil || len(missing) != 0 {
		t.Fatalf("all present: missing=%v err=%v", missing, err)
	}

	absent, empty := modules[0], modules[len(modules)-1]
	missing, err = missingSourceMapGeneratedModules(func(name string) ([]byte, error) {
		switch name {
		case absent:
			return nil, fmt.Errorf("open %s: %w", name, fs.ErrNotExist)
		case empty:
			return nil, nil
		}
		return []byte("x"), nil
	})
	if err != nil || !reflect.DeepEqual(missing, []string{absent, empty}) {
		t.Fatalf("absent and empty: missing=%v err=%v", missing, err)
	}

	_, err = missingSourceMapGeneratedModules(func(string) ([]byte, error) { return nil, fs.ErrPermission })
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unexpected read error = %v, want fs.ErrPermission", err)
	}
}

func TestInlineScriptHTMLNormalization(t *testing.T) {
	parts := []scriptPart{{file: "a.js", content: "a\r\nb\rc\r"}, {file: "b.js", content: "\nx"}}
	normalized := normalizeInlineParts(parts)
	raw, ranges, _, _ := assembleScriptParts(normalized)
	if string(raw) != "a\nb\nc\nx" || !reflect.DeepEqual(ranges[0].LineStarts, []int{0, 2, 4, 6}) {
		t.Fatalf("normalized inline offsets: %q %+v", raw, ranges)
	}
}

func TestInlineIdentityOriginValidation(t *testing.T) {
	d := pageAssetsData{InlineScript: "body", InlineScriptFile: "dashboard-inline-abc.js"}
	for _, origin := range []string{"", "//host", "javascript:host", "http://host/x", "http://host?x", "http://user@host", "http://host\n//#oops", "http://<host>", "http://host\""} {
		if got := d.withInlineOrigin(origin); got.InlineSourceURL != "" {
			t.Fatalf("unsafe origin accepted: %q", origin)
		}
	}
	if d.withInlineOrigin("https://[::1]:8080").InlineSourceURL == "" {
		t.Fatal("IPv6 origin rejected")
	}
}

func TestScriptResourceLineMetadata(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	var sm scriptSourceMapData
	if err := json.Unmarshal([]byte(a.data.ScriptSourceMap), &sm); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{sm.TermFile, sm.WebFile, sm.SelectFile} {
		ranges := sm.ResourceFiles[name]
		if len(ranges) == 0 {
			t.Fatalf("resource %s has no source ranges", name)
		}
		raw := utf16.Encode([]rune(a.files[name].body))
		for _, r := range ranges {
			starts := []int{0}
			for i, unit := range raw[r.StartChar:r.EndChar] {
				if unit == '\n' {
					starts = append(starts, i+1)
				}
			}
			if !reflect.DeepEqual(testLineStarts(t, r), starts) {
				t.Fatalf("%s offsets differ", r.File)
			}
		}
	}
	web := sm.ResourceFiles[sm.WebFile]
	if len(web) != 2 || web[0].File != "webcard-native.js" || web[1].File != "webcard.js" {
		t.Fatalf("web source parts differ: %+v", web)
	}
}

func testLineStarts(t *testing.T, f scriptFileRange) []int {
	t.Helper()
	if f.LineStarts != nil {
		return f.LineStarts
	}
	starts, err := decodeLineStartCodes(f.LineCodes)
	if err != nil {
		t.Fatalf("%s line codes: %v", f.File, err)
	}
	return starts
}

func decodeLineStartCodes(codes string) ([]int, error) {
	starts := []int{0}
	q, hasDigits := 0, false
	for i := 0; i < len(codes); i++ {
		switch c := codes[i]; {
		case c >= 'A' && c <= 'Z':
			starts = append(starts, starts[len(starts)-1]+q*26+int(c-'A'))
			q, hasDigits = 0, false
		case c >= '0' && c <= '9':
			q, hasDigits = q*36+int(c-'0'), true
		case c >= 'a' && c <= 'z':
			q, hasDigits = q*36+int(c-'a')+10, true
		default:
			return nil, fmt.Errorf("invalid byte %q at %d", c, i)
		}
	}
	if hasDigits {
		return nil, errors.New("unterminated delta")
	}
	return starts, nil
}

func encodeLegacyLineDeltas(starts []int) string {
	deltas := make([]string, 0, len(starts))
	for i := 1; i < len(starts); i++ {
		deltas = append(deltas, strconv.FormatInt(int64(starts[i]-starts[i-1]), 36))
	}
	return strings.Join(deltas, ",")
}

func decodeLegacyLineDeltas(encoded string) ([]int, error) {
	starts := []int{0}
	if encoded == "" {
		return starts, nil
	}
	for _, delta := range strings.Split(encoded, ",") {
		n, err := strconv.ParseInt(delta, 36, 32)
		if err != nil {
			return nil, err
		}
		starts = append(starts, starts[len(starts)-1]+int(n))
	}
	return starts, nil
}

func TestLineStartCodesRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		starts []int
		codes  string
	}{
		{[]int{0}, ""},
		{[]int{0, 0}, "A"},
		{[]int{0, 1}, "B"},
		{[]int{0, 25}, "Z"},
		{[]int{0, 26}, "1A"},
		{[]int{0, 91}, "3N"},
		{[]int{0, 935}, "zZ"},
		{[]int{0, 936}, "10A"},
		{[]int{0, 100000}, "2yuE"},
		{[]int{0, 1, 27, 27, 963, 100963}, "B1AA10A2yuE"},
	} {
		if got := lineStartCodes(tc.starts); got != tc.codes {
			t.Fatalf("lineStartCodes(%v) = %q, want %q", tc.starts, got, tc.codes)
		}
		got, err := decodeLineStartCodes(tc.codes)
		if err != nil || !reflect.DeepEqual(got, tc.starts) {
			t.Fatalf("decodeLineStartCodes(%q) = %v, %v; want %v", tc.codes, got, err, tc.starts)
		}
	}
}

func TestLineStartCodesRejectsMalformed(t *testing.T) {
	for _, codes := range []string{"0", "3", ",", "B,C", "A0"} {
		if got, err := decodeLineStartCodes(codes); err == nil {
			t.Fatalf("decodeLineStartCodes(%q) = %v, want an error", codes, got)
		}
	}
}

func TestAssembleInlineCRLFMetadata(t *testing.T) {
	orig := dashboardScriptFiles
	defer func() { dashboardScriptFiles = orig }()
	dashboardScriptFiles = []string{"a.js", "b.js"}
	parts := map[string]string{"a.js": "a\r", "b.js": "\nb"}
	raw, sm, err := assembleDashboardScripts(func(name string) ([]byte, error) { return []byte(parts[name]), nil })
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "a\r\nb" || sm.BundleHash != scriptHash(raw) || sm.InlineHash != scriptHash([]byte("a\nb")) {
		t.Fatal("inline identity must cover the browser-normalized bytes")
	}
	if len(sm.InlineFiles) != 2 || sm.InlineFiles[0].EndChar != 2 || sm.InlineFiles[1].StartChar != 2 {
		t.Fatalf("CRLF pair split between source fragments: %+v", sm.InlineFiles)
	}
}

func TestReadNamedScriptPartsSkipsEmptyOptionalPart(t *testing.T) {
	files := map[string][]byte{
		"mention.js":             []byte("var a = 1;"),
		"macos-word-nav-classic": nil,
		"capsules.js":            []byte("var b = 2;"),
	}
	parts, joined, err := readNamedScriptParts(func(name string) ([]byte, error) {
		return files[name], nil
	}, []string{"mention.js", "macos-word-nav-classic", "capsules.js"}, "\n")
	if err != nil {
		t.Fatal(err)
	}
	if joined != "var a = 1;\nvar b = 2;" {
		t.Fatalf("joined = %q, want no extra separator for empty part", joined)
	}
	_, ranges, _, _ := assembleScriptParts(parts)
	if len(ranges) != 2 || ranges[0].File != "mention.js" || ranges[1].File != "capsules.js" {
		t.Fatalf("ranges = %+v, want only non-empty files", ranges)
	}
	if ranges[0].EndChar <= ranges[0].StartChar || ranges[1].StartChar < ranges[0].EndChar || ranges[1].EndChar <= ranges[1].StartChar {
		t.Fatalf("non-monotonic ranges: %+v", ranges)
	}
}
