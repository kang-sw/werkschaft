package wswhiteboard

import (
	"bytes"
	"embed"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
)

// The page assets: one template set, the shared stylesheet, the answer-form
// and dependency-popover scripts, the mermaid theme script, the script a
// served page's topic-body frames run, the image viewer script, and the icon
// sprite.
//
//go:embed assets/layout-phase.js assets/residency-ledger.js assets/activity-lease.js assets/page*.tmpl assets/page.css assets/page-*.css assets/stream.js assets/stream-*.js assets/chg.js assets/panel-diff.js assets/answers.js assets/board-popup-composer.js assets/board-popup-composer-*.js assets/topic-reply-bar.js assets/topic-reply-bar-*.js assets/form.js assets/topic-close.js assets/code.js assets/pill.js assets/pill-*.js assets/rail.js assets/ago.js assets/deps.js assets/card-find.js assets/mermaid-init.js assets/math-init.js assets/ws-view.css assets/ws-view-*.css assets/doc-frame.js assets/viewer.js assets/viewer.css assets/svg-view.js assets/select-all.js assets/sprite.svg
var assetFS embed.FS

// The dashboard and topic-body frames use this same byte-for-byte stylesheet
// assembly, preserving its cascade and frame hashes.
var pageStyleFiles = []string{
	"page.css",
	"page-items.css",
	"page-items-status.css",
	"page-stream.css",
	"page-stream-paired.css",
	"page-panel-diff.css",
	"page-panels.css",
	"page-sticky.css",
	"viewer.css",
	"page-bpc.css",
	"page-fold.css",
	"page-code.css",
}

// The page and dashboard use this same ordered stream-script assembly.
var pageStreamFiles = []string{
	"stream.js",
	"stream-payload.js",
	"stream-lazy.js",
	"stream-hydrate.js",
	"stream-navigation.js",
	"stream-navigation-init.js",
	"stream-range-read.js",
	"stream-range.js",
	"stream-view.js",
	"stream-view-owner.js",
	"stream-hold.js",
	"stream-panels.js",
	"stream-events.js",
}

// The view frame and build pipeline use this same byte-for-byte stylesheet
// assembly, preserving cascade order.
var wsViewStyleFiles = []string{
	"ws-view.css",
	"ws-view-canvas.css",
	"ws-view-controls.css",
	"ws-view-editorial.css",
	"ws-view-surfaces.css",
}

// The answer bundle uses this same ordered classic-IIFE fragment assembly.
var boardPopupComposerFiles = []string{
	"board-popup-composer.js",
	"board-popup-composer-ui.js",
	"board-popup-composer-lifecycle.js",
	"board-popup-composer-position.js",
}

// The answer bundle uses this same ordered classic-IIFE fragment assembly.
var topicReplyBarFiles = []string{
	"topic-reply-bar.js",
	"topic-reply-bar-expand.js",
}

// The form bundle uses this same ordered classic-IIFE fragment assembly.
var pillFiles = []string{
	"pill.js",
	"pill-ui.js",
	"pill-pager.js",
}

func readPageSource(read func(string) ([]byte, error), name string) ([]byte, error) {
	var files []string
	switch name {
	case "page.css":
		files = pageStyleFiles
	case "stream.js":
		files = pageStreamFiles
	case "ws-view.css":
		files = wsViewStyleFiles
	case "board-popup-composer.js":
		files = boardPopupComposerFiles
	case "topic-reply-bar.js":
		files = topicReplyBarFiles
	case "pill.js":
		files = pillFiles
	default:
		return read(name)
	}
	var source bytes.Buffer
	for _, file := range files {
		raw, err := read(file)
		if err != nil {
			return nil, err
		}
		source.Write(raw)
	}
	return source.Bytes(), nil
}

type pageAssets struct {
	generation uint64
	// tmpl is the English template set; tmpls holds one per language, each
	// parsed with the translation funcs bound to it (templateFor picks).
	tmpl  *template.Template
	tmpls map[string]*template.Template
	css   template.CSS
	// answers builds the answer block (window.wbAnswers), which form.js
	// and the dashboard composer read.
	answers                 string
	boardPopupComposerParts []ScriptFragment
	topicReplyBarParts      []ScriptFragment
	form               string
	topicClose         string
	// selectAll scopes page selections; sandboxed body frames never load it.
	selectAll string
	// code adds line numbers and a copy button to code blocks, on every
	// page that runs form (it follows form, which defines wbBindBoard) and
	// inside a topic-body frame.
	code   string
	stream string
	// pill is the open-question pill, shared by the full page and the dashboard.
	pill string
	// rail sticks the current topic's bar and shows the jump capsules, on the
	// same two.
	rail string
	// ago keeps the topic bars' updated-ago times current, on the same two.
	ago string
	// deps drives dependency popovers in the dashboard.
	deps string
	// cardFind provides in-card Ctrl/Cmd+F search on board cards.
	cardFind string
	// mermaidInit themes and runs mermaid after the shared script loads.
	mermaidInit template.JS
	// mathInit renders .ws-math placeholders into MathML after KaTeX loads.
	mathInit template.JS
	// chg draws a topic body's change marks (wbChangeBars, wbWatchChanges).
	chg string
	// panelDiff binds the latest panel's comparison controls, in host or frame.
	panelDiff string
	// docFrame runs inside a served page's topic-body frame (framedDoc).
	docFrame string
	// frameCSSFile and frameJSFile are what every topic-body frame loads
	// beside the page instead of inlining (framedDoc, FrameAsset): the page
	// stylesheet plus frameCSS, and docFrame, each under a name that carries
	// a hash of its bytes.
	frameCSSFile, frameJSFile frameFile
	viewCSSFile, viewJSFile, chartJSFile frameFile
	frameI18nFiles            map[string]frameFile
	// viewer is the image viewer, a self-contained script.
	viewer      string
	formParts   []ScriptFragment
	viewerParts []ScriptFragment
	sprite      template.HTML
	icons       map[string]bool
}

var (
	liveAssets   wsdevassets.Cache[*pageAssets]
	assetsOnce   sync.Once
	loadedAssets *pageAssets
	assetsErr    error

	spriteSymbolPattern = regexp.MustCompile(`<symbol id="i-([a-z0-9-]+)"`)
)

func init() { liveAssets.RegisterRevertClear() }

// fallbackIcon is the sprite symbol a panel gets when it names an unknown one.
const fallbackIcon = "list"

// loadAssets returns the page assets. The embedded copy is built once;
// live assets share one build per content revision, retaining the last good
// output if an edit temporarily fails to compile.
func loadAssets() (*pageAssets, error) {
	return loadAssetsFor(wsdevassets.Current())
}
func loadAssetsFor(snap *wsdevassets.Snapshot) (*pageAssets, error) {
	if root := snap.Root; root != nil {
		return liveAssets.Load(snap, func() (*pageAssets, error) {
			return buildAssets(snap,
				func(name string) ([]byte, error) { return root.ReadFile(devAssetDir + "/" + name) },
				generatedScripts{
					view: func() ([]byte, error) {
						return readLiveGenerated(snap, devGeneratedViewScript, generatedViewScript.Load())
					},
					chart: func() ([]byte, error) {
						return readLiveGenerated(snap, devGeneratedChartScript, generatedChartScript.Load())
					},
				},
			)
		}, snap.RecordError)
	}
	assetsOnce.Do(func() {
		loadedAssets, assetsErr = buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{
			view:  loadGeneratedViewScript,
			chart: loadGeneratedChartScript,
		})
	})
	return loadedAssets, assetsErr
}

// embeddedAsset reads an asset file from the embedded copy.
func embeddedAsset(name string) ([]byte, error) { return assetFS.ReadFile("assets/" + name) }

// devAssetDir is where the whiteboard assets live under a dev source root.
const devAssetDir = "internal/wswhiteboard/assets"

const (
	devGeneratedViewScript  = "internal/wsdashboard/assets/generated/ws-view-classic.mjs"
	devGeneratedChartScript = "internal/wsdashboard/assets/generated/ws-view-vega-lite-classic.mjs"
)

type generatedScripts struct {
	view, chart func() ([]byte, error)
}

var (
	generatedViewScript  atomic.Pointer[func() ([]byte, error)]
	generatedChartScript atomic.Pointer[func() ([]byte, error)]
)

// RegisterGeneratedViewScript supplies the embedded classic view bundle from
// the dashboard package without introducing an import cycle.
func RegisterGeneratedViewScript(fn func() ([]byte, error)) {
	generatedViewScript.Store(&fn)
}

// RegisterGeneratedChartScript supplies the embedded classic Vega-Lite bundle
// from the dashboard package without introducing an import cycle.
func RegisterGeneratedChartScript(fn func() ([]byte, error)) {
	generatedChartScript.Store(&fn)
}

func loadGeneratedScript(slot *atomic.Pointer[func() ([]byte, error)], filename string) ([]byte, error) {
	if provider := slot.Load(); provider != nil {
		return (*provider)()
	}
	// Test-only fallback for standalone package tests (go test ./internal/wswhiteboard),
	// where wsdashboard is not linked. cmd/ws-mcp always links wsdashboard and
	// registers its embedded provider; provider errors never fall back to disk.
	return os.ReadFile(filepath.Join("..", "wsdashboard", "assets", "generated", filename))
}

func loadGeneratedViewScript() ([]byte, error) {
	return loadGeneratedScript(&generatedViewScript, "ws-view-classic.mjs")
}

func loadGeneratedChartScript() ([]byte, error) {
	return loadGeneratedScript(&generatedChartScript, "ws-view-vega-lite-classic.mjs")
}

func loadOptionalFrameScript(read func() ([]byte, error), prefix string) (frameFile, error) {
	if read == nil {
		return frameFile{}, nil
	}
	raw, err := read()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return frameFile{}, nil
		}
		return frameFile{}, err
	}
	f := newFrameFile("js", string(raw))
	f.name = strings.Replace(f.name, "wb-frame-", prefix, 1)
	return f, nil
}

// frameKeyPrefix keeps the frame's copy and relative body-time strings local
// to the opaque-origin document, without the rest of the dashboard table.
const frameKeyPrefix = "js.wb."

func whiteboardClientScript(lang string) template.JS {
	return wsi18n.SubsetScriptKeys(lang, frameKeyPrefix,
		"wb.csr.conflict_settled", "wb.csr.conflict_deleted", "wb.csr.conflict_dismiss")
}

// buildAssets reads every asset by file name through read and parses the
// template set.
func buildAssets(snap *wsdevassets.Snapshot, read func(name string) ([]byte, error), scripts generatedScripts) (*pageAssets, error) {
	var err error
	get := func(name string) string {
		if err != nil {
			return ""
		}
		var data []byte
		data, err = readPageSource(read, name)
		return string(data)
	}
	shortcutJS, shortcutErr := commandScriptFor(snap)
	if shortcutErr != nil {
		return nil, shortcutErr
	}
	svgView := get("svg-view.js")
	viewerSource := get("viewer.js")
	brokerJS, brokerErr := overlayScriptFor(snap)
	if brokerErr != nil {
		return nil, brokerErr
	}
	chg := get("chg.js")
	panelDiff := get("panel-diff.js")
	code := get("code.js")
	ago := get("ago.js")
	pillParts := make([]ScriptFragment, 0, len(pillFiles))
	var pillBuf bytes.Buffer
	for _, file := range pillFiles {
		var part string
		if err == nil {
			var raw []byte
			raw, err = read(file)
			part = string(raw)
		}
		pillParts = append(pillParts, ScriptFragment{File: file, Body: part})
		pillBuf.WriteString(part)
	}
	streamParts := make([]ScriptFragment, 0, len(pageStreamFiles))
	var streamBuf bytes.Buffer
	for _, file := range pageStreamFiles {
		var part string
		if err == nil {
			var raw []byte
			raw, err = read(file)
			part = string(raw)
		}
		streamParts = append(streamParts, ScriptFragment{File: file, Body: part})
		streamBuf.WriteString(part)
	}
	boardPopupComposerParts := make([]ScriptFragment, 0, len(boardPopupComposerFiles))
	for _, file := range boardPopupComposerFiles {
		var part string
		if err == nil {
			var raw []byte
			raw, err = read(file)
			part = string(raw)
		}
		boardPopupComposerParts = append(boardPopupComposerParts, ScriptFragment{File: file, Body: part})
	}
	topicReplyBarParts := make([]ScriptFragment, 0, len(topicReplyBarFiles))
	for _, file := range topicReplyBarFiles {
		var part string
		if err == nil {
			var raw []byte
			raw, err = read(file)
			part = string(raw)
		}
		topicReplyBarParts = append(topicReplyBarParts, ScriptFragment{File: file, Body: part})
	}
	docFrameParts := docFrameScriptParts(get("layout-phase.js"), get("activity-lease.js"), shortcutJS, svgView, ago, chg, code, panelDiff, get("doc-frame.js"))
	viewerParts := viewerScriptParts(svgView, brokerJS, viewerSource)
	a := &pageAssets{
		generation:              snap.Gen,
		css:                     template.CSS(get("page.css")),
		answers:                 get("answers.js"),
		boardPopupComposerParts: boardPopupComposerParts,
		topicReplyBarParts:      topicReplyBarParts,
		form:               get("form.js"),
		topicClose:         get("topic-close.js"),
		selectAll:          get("select-all.js"),
		code:               code,
		stream:             streamBuf.String(),
		pill:               pillBuf.String(),
		rail:               get("rail.js"),
		ago:                ago,
		deps:               get("deps.js"),
		cardFind:           get("card-find.js"),
		mermaidInit:        template.JS(get("mermaid-init.js")),
		mathInit:           template.JS(get("math-init.js")),
		docFrame:           scriptFragmentsBody(docFrameParts),
		chg:                chg,
		panelDiff:          panelDiff,
		viewer:             scriptFragmentsBody(viewerParts),
		sprite:             template.HTML(strings.TrimSpace(get("sprite.svg"))),
		icons:              map[string]bool{},
	}
	a.formParts = make([]ScriptFragment, 0, 16+len(pillParts)+len(streamParts))
	appendFormPart := func(file, body string) {
		if len(a.formParts) > 0 {
			a.formParts = append(a.formParts, ScriptFragment{Body: "\n"})
		}
		a.formParts = append(a.formParts, ScriptFragment{File: file, Body: body})
	}
	appendFormPart("wb/layout-phase.js", get("layout-phase.js"))
	appendFormPart("wb/residency-ledger.js", get("residency-ledger.js"))
	appendFormPart("wb/activity-lease.js", get("activity-lease.js"))
	appendFormPart("form.js", a.form)
	appendFormPart("topic-close.js", a.topicClose)
	appendFormPart("code.js", a.code)
	if len(a.formParts) > 0 {
		a.formParts = append(a.formParts, ScriptFragment{Body: "\n"})
	}
	a.formParts = append(a.formParts, pillParts...)
	appendFormPart("wb/rail.js", a.rail)
	appendFormPart("ago.js", a.ago)
	appendFormPart("deps.js", a.deps)
	if len(a.formParts) > 0 {
		a.formParts = append(a.formParts, ScriptFragment{Body: "\n"})
	}
	a.formParts = append(a.formParts, streamParts...)
	appendFormPart("panel-diff.js", a.panelDiff)
	appendFormPart("card-find.js", a.cardFind)
	a.viewerParts = viewerParts
	a.frameCSSFile = newFrameFile("css", string(a.css)+"\n"+frameCSS)
	a.frameJSFile = newFrameFile("js", a.docFrame)
	a.viewCSSFile = newFrameFile("css", viewStyles(get("ws-view.css"), get("page-code.css")))
	a.viewCSSFile.name = strings.Replace(a.viewCSSFile.name, "wb-frame-", "wb-ws-view-", 1)
	if err == nil {
		a.viewJSFile, err = loadOptionalFrameScript(scripts.view, "wb-ws-view-")
	}
	if err == nil {
		a.chartJSFile, err = loadOptionalFrameScript(scripts.chart, "wb-vega-lite-")
	}
	a.frameI18nFiles = map[string]frameFile{}
	for _, lang := range wsi18n.Languages() {
		a.frameI18nFiles[lang.Code] = newFrameFile("js", string(whiteboardClientScript(lang.Code)))
	}
	source := get("page.tmpl") + get("page-history.tmpl") + get("page-board.tmpl") + get("page-fold.tmpl") + get("page-pair.tmpl")
	if err != nil {
		return nil, err
	}
	for _, match := range spriteSymbolPattern.FindAllStringSubmatch(string(a.sprite), -1) {
		a.icons[match[1]] = true
	}
	a.tmpls = map[string]*template.Template{}
	for _, l := range wsi18n.Languages() {
		lang := l.Code
		funcs := template.FuncMap{
			"clockOf": func(at string, ms int64, stamp, clock, class string) clockView {
				return clockView{At: at, Ms: ms, Stamp: stamp, Clock: clock, Class: class}
			},
			"icon": func(name string) (template.HTML, error) {
				if !a.icons[name] {
					return "", fmt.Errorf("whiteboard page: no sprite symbol %q", name)
				}
				return template.HTML(`<svg class="i" aria-hidden="true"><use href="#i-` + name + `"/></svg>`), nil
			},
			// dropped is variadic on purpose: the legacy fixture template
			// (testdata/board-json-legacy/page.tmpl) still calls the 3-argument
			// form, so do not make it a required fourth parameter.
			"waitingSummary": func(deps []DependencyView, ready bool, waiters int, dropped ...bool) string {
				if len(deps) == 0 {
					return wsi18n.T(lang, "wb.waiting.reverse", waiters)
				}
				if ready && len(dropped) > 0 && dropped[0] {
					return wsi18n.T(lang, "wb.waiting.ready") + " · " + wsi18n.T(lang, "wb.waiting.blockerDropped")
				}
				if ready {
					return wsi18n.T(lang, "wb.waiting.ready") + " · " + wsi18n.T(lang, "wb.waiting.allResolved")
				}
				n := resolvedTargets(deps)
				return wsi18n.T(lang, "wb.waiting.progress", len(deps), n, len(deps)-n)
			},
			"waitingPercent": func(deps []DependencyView) int {
				if len(deps) == 0 {
					return 0
				}
				return resolvedTargets(deps) * 100 / len(deps)
			},
			"manualRelease": func(dep DependencyView) bool {
				return dep.Derived || strings.HasPrefix(dep.Token, "exec:")
			},
			"lines":       rationaleLines,
			"box":         rowBox,
			"href":        rowHref,
			"actionAttrs": panelActionAttrs,
			"t":           func(key string, args ...any) string { return wsi18n.T(lang, key, args...) },
		}
		// The file's template is "page.tmpl" under the root "page", as
		// ParseFS names it.
		t := template.New("page").Funcs(funcs)
		if _, err := t.New("page.tmpl").Parse(source); err != nil {
			return nil, err
		}
		a.tmpls[lang] = t
	}
	a.tmpl = a.tmpls[wsi18n.Default]
	return a, nil
}

// ImageViewerAssets supplies only overlay styles and the shared viewer script.
// Standalone hosts avoid importing whiteboard page layout styles.
func ImageViewerAssets() (SharedAssets, error) {
	css, err := embeddedAsset("viewer.css")
	if err != nil {
		return SharedAssets{}, err
	}
	svg, err := embeddedAsset("svg-view.js")
	if err != nil {
		return SharedAssets{}, err
	}
	viewer, err := embeddedAsset("viewer.js")
	if err != nil {
		return SharedAssets{}, err
	}
	sprite, err := embeddedAsset("sprite.svg")
	broker, brokerErr := overlayScriptFor(wsdevassets.Embedded())
	if brokerErr != nil {
		return SharedAssets{}, brokerErr
	}
	return SharedAssets{CSS: template.CSS(css), ViewerScript: template.JS(broker + "\n;\n" + string(svg) + "\n" + string(viewer)), Sprite: template.HTML(strings.Replace(string(sprite), `style="position:absolute"`, `class="wbv-sprite"`, 1))}, err
}

// AssetRevisionFor identifies the compiled output used by board/topic memos.
// Failed edits retain the last good revision instead of invalidating its HTML.
func AssetRevisionFor(snap *wsdevassets.Snapshot) (uint64, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return 0, err
	}
	return a.generation, nil
}

// LayoutPhaseScriptFor returns the shared per-document scheduler fragment from
// the same snapshot as the consuming bundle, including live-source swaps.
func LayoutPhaseScriptFor(snap *wsdevassets.Snapshot) ([]byte, error) {
	if snap.Root != nil {
		return snap.Root.ReadFile(devAssetDir + "/layout-phase.js")
	}
	return embeddedAsset("layout-phase.js")
}

// ResidencyLedgerScriptFor returns the shared per-document DOM residency ledger
// fragment from the same snapshot as the consuming bundle, including live swaps.
func ResidencyLedgerScriptFor(snap *wsdevassets.Snapshot) ([]byte, error) {
	if snap.Root != nil {
		return snap.Root.ReadFile(devAssetDir + "/residency-ledger.js")
	}
	return embeddedAsset("residency-ledger.js")
}

// ActivityLeaseScriptFor returns the shared per-document visibility and
// activity-lease fragment from the same snapshot as the consuming bundle.
func ActivityLeaseScriptFor(snap *wsdevassets.Snapshot) ([]byte, error) {
	if snap.Root != nil {
		return snap.Root.ReadFile(devAssetDir + "/activity-lease.js")
	}
	return embeddedAsset("activity-lease.js")
}
