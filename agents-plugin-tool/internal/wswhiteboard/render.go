package wswhiteboard

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func resolvedTargets(deps []DependencyView) int {
	n := 0
	for _, dep := range deps {
		if dep.Resolved {
			n++
		}
	}
	return n
}

// templateFor is the template set that renders in lang; an unsupported or
// empty lang renders English.
func (a *pageAssets) templateFor(lang string) *template.Template {
	if t, ok := a.tmpls[lang]; ok {
		return t
	}
	return a.tmpl
}

// panelActionAttrs are the attributes of a panel row's file action link: the
// ones actionAttrs gives a markdown file target, so the link menu reads both
// alike, then the row's path as the title.
func panelActionAttrs(r PanelRow) template.HTMLAttr {
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	writeAttrs(w, append(actionAttrs(target{action: r.Action}), [2]string{"title", r.Path}))
	_ = w.Flush()
	return template.HTMLAttr(buf.String())
}

// Regions are a served page's board and panels rendered as fragments.
type Regions struct {
	// Board is the topic blocks and the reply bar.
	Board template.HTML
	// Panels is every panel, in order.
	Panels template.HTML
	// Mermaid reports that Board holds a mermaid block outside the topic-body
	// frames, so the page loads the shared mermaid script (MermaidAsset) and
	// MermaidInitScript; a frame loads them itself for a block in its body.
	Mermaid bool
	// Math reports that Board holds a math node outside the topic-body frames,
	// so the host page can load KaTeX on demand; a frame loads it itself for
	// math in its body.
	Math bool
	// CountPolicy and CountAcks are the header's counts: open policy and
	// check items (the amber "answer needed" chip), then open technical and
	// announced items.
	CountPolicy, CountAcks int
}

// TopicRegions is a board's ordered direct sections and non-topic bytes.
// Shell collects separators and trailing controls/deferred history. Live
// RenderUnits leaves Board empty; compatibility wrappers fill it on demand.
type TopicRegions struct {
	Board  template.HTML
	Topics []TopicUnit
	Shell  template.HTML
}

// TopicUnit is an immutable rendered topic, with the same hash as data-th.
type TopicUnit struct {
	ID, Hash string
	HTML     template.HTML
	Mermaid  bool
	Math     bool
	// after is template whitespace outside the section: it is reassembled
	// in place in Board, but must never enter a single-element wire unit.
	after template.HTML
}

// TopicReuse reuses a topic by its complete render revision. The caller owns
// the cache and must also invalidate it when its external render inputs change.
type TopicReuse func(id, revision string, render func() (TopicUnit, error)) (TopicUnit, error)

// RenderRegions renders view's board and panels as fragments. Each topic body
// renders inside its own sandboxed frame (framedDoc), since the page that
// hosts the fragments is served from the dashboard daemon's origin and a
// body's raw HTML and scripts must not run there. Build view with LayoutFull.
func RenderRegions(view View) (Regions, error) {
	regions, _, err := RenderRegionsWithTopics(view, nil)
	return regions, err
}

// RenderRegionsWithTopics is the aggregate compatibility wrapper around
// RenderUnits. Live consumers use RenderUnits and serialize only on demand.
func RenderRegionsWithTopics(view View, reuse TopicReuse) (Regions, *TopicRegions, error) {
	regions, units, err := RenderUnits(view, reuse)
	if err == nil {
		regions.Board = units.Serialize()
		units.Board = regions.Board
	}
	return regions, units, err
}

// RenderClosedTopics renders the closed topics of a view built with a
// ViewInput.Closed window as one fragment, as RenderRegions renders them on
// the board (each topic body in its sandboxed frame), followed by the
// show-more control when more remain: the served page's show-more answer.
func RenderClosedTopics(view View) (template.HTML, error) {
	return RenderClosedTopicsFor(wsdevassets.Current(), view)
}

// RenderClosedTopicsFor uses the captured source for every asset in this render.
func RenderClosedTopicsFor(snap *wsdevassets.Snapshot, view View) (template.HTML, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return "", fmt.Errorf("whiteboard page assets: %w", err)
	}
	view.Layout = LayoutFull
	var buf bytes.Buffer
	if err := a.templateFor(view.Lang).ExecuteTemplate(&buf, "closedpage", newPageData(view, a)); err != nil {
		return "", fmt.Errorf("whiteboard closed topics: %w", err)
	}
	return template.HTML(buf.String()), nil
}

// ScriptFragment describes one source file or separator snippet inside an
// assembled whiteboard script bundle. Separator/wrapper snippets leave File empty.
type ScriptFragment struct {
	File      string
	Body      string
	Generated bool
}

// SharedAssets are the assets for a page that hosts
// RenderRegions fragments: the stylesheet the fragments are styled by, the
// icon sprite they reference, the answer-form script that drives the board's
// reply bar (a function body: run it inside a function scope), and the
// mermaid theme script that runs after MermaidAsset.
type SharedAssets struct {
	CSS             template.CSS
	Sprite          template.HTML
	FormScript      template.JS
	SelectAllScript template.JS
	// AnswersScript defines window.wbAnswers, the answer-block builder
	// FormScript calls; a self-contained script for the page to inline once,
	// ahead of the first FormScript run.
	AnswersScript template.JS
	MermaidInit   template.JS
	MathInit      template.JS
	// ViewerScript is the image viewer, a self-contained script for the page
	// to inline once, outside any region (it listens on the document).
	ViewerScript template.JS
}

// PageAssets returns the served page's shared assets.
func PageAssets() (SharedAssets, error) {
	return PageAssetsFor(wsdevassets.Current())
}

// PageAssetsFor uses the captured source for every asset in this render.
func PageAssetsFor(snap *wsdevassets.Snapshot) (SharedAssets, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return SharedAssets{}, fmt.Errorf("whiteboard page assets: %w", err)
	}
	return sharedPageAssets(a), nil
}

func sharedPageAssets(a *pageAssets) SharedAssets {
	return SharedAssets{CSS: a.css, Sprite: a.sprite, FormScript: template.JS(scriptFragmentsBody(a.formParts)), AnswersScript: template.JS(scriptFragmentsBody(answerScriptParts(a.answers, a.boardPopupComposerParts, a.topicReplyBarParts))), SelectAllScript: template.JS(a.selectAll), MermaidInit: a.mermaidInit, MathInit: a.mathInit, ViewerScript: template.JS(a.viewer)}
}

// PageAssetsAndFragmentsFor resolves the shared assets and their source
// fragments together, so consumers assemble one coherent compiled output.
func PageAssetsAndFragmentsFor(snap *wsdevassets.Snapshot) (SharedAssets, []ScriptFragment, []ScriptFragment, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return SharedAssets{}, nil, nil, fmt.Errorf("whiteboard page assets: %w", err)
	}
	return sharedPageAssets(a), append([]ScriptFragment(nil), a.formParts...), append([]ScriptFragment(nil), a.viewerParts...), nil
}

// PageScriptFragments returns the ordered source and separator fragments for
// SharedAssets.FormScript and SharedAssets.ViewerScript.
func PageScriptFragments() (form, viewer []ScriptFragment, err error) {
	return PageScriptFragmentsFor(wsdevassets.Current())
}

// PageScriptFragmentsFor uses the captured source for every asset in this render.
func PageScriptFragmentsFor(snap *wsdevassets.Snapshot) (form, viewer []ScriptFragment, err error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return nil, nil, fmt.Errorf("whiteboard page assets: %w", err)
	}
	form = append([]ScriptFragment(nil), a.formParts...)
	viewer = append([]ScriptFragment(nil), a.viewerParts...)
	return form, viewer, nil
}

// pageData is what the fragment templates execute on.
type pageData struct {
	projection   *projectionBuilder
	nodeChildren template.HTML
	nodeLeaf     bool
	bodySlots    map[string]RenderedFragment
	frameSpec    *FramedDocSpec

	// Only finished conversation replies may emit interactive actions.
	allowActions    bool
	actionViewToken string
	actionViewUsed  bool
	// preserveWSTags keeps literal <ws:wref>/<ws:act> tags for semantic summary
	// extraction instead of lowering them to HTML chips or plain labels.
	preserveWSTags    bool
	enclosingControls *inlineRestoreContext
	View
	// docs holds each topic body's sandboxed frame, keyed by topic name.
	docs    map[string]template.HTML
	entries map[string]template.HTML
	// tmpl is the template set the page renders with (templateFor), which
	// TopicHTML executes the topic template from.
	tmpl         *template.Template
	lazyAssets   *pageAssets
	assets       *pageAssets
	topicReuse   TopicReuse
	topicUnits   map[string]TopicUnit
	topicContext string
	// framing is set while a framed body renders, so its file images take
	// DocImageSrc.
	framing bool
	// inDoc is set while any topic body renders, framed or not, so its file
	// targets never take OutsideImage as a src or link; a framed body's
	// image takes it only as a relay (relayImage).
	inDoc bool
	// relays collects the relay URLs of the framed body being rendered
	// (relayImage), which framedDoc lists on its frame.
	relays []string

	CountPolicy, CountAcks int
	// CountBulk is how many items the bulk checkbox answers.
	CountBulk int

	// Mermaid records blocks outside body frames so the hosting page can
	// load Mermaid for those regions. Each body frame loads its own assets.
	Mermaid                                   bool
	hasMath                                   bool
	hasView, viewMermaid, viewMath, viewChart bool
	replyViewKey                              string
	replyViews                                []replyView
	// noMermaid renders a mermaid fence as a plain code block (RenderText
	// without TextTargets.Mermaid).
	noMermaid bool
	// noInlineTags keeps the item pipelines' allowlisted inline tags
	// (inline_tags.go) escaped text, for RenderText: they are an item-field
	// rule, and other authors' text keeps every tag as text.
	noInlineTags bool
	// attachmentSrc is RenderText's TextTargets.AttachmentSrc.
	attachmentSrc func(oid string) string
	// wikiLink is RenderText's TextTargets.WikiLink.
	wikiLink func(name, path string) string

	icons map[string]bool
	// onPage holds every item ID the page renders, the targets an in-page
	// link may point at.
	onPage      map[int]bool
	panelOnPage map[string]bool
	md          *markdown
	// trusted, set only while a finished reply renders, records the opening
	// attributes of each link and image the markdown renderer resolved
	// (writeTrustRef) for the sanitizer.
	trusted        *[]trustedTarget
	refTrustPrefix string
	// svgIDs is the id prefix of the finished reply being sanitized.
	svgIDs string
	// footnotePrefix is the footnote id prefix of the text being rendered
	// (convert).
	footnotePrefix string
}

// MermaidFile is the shared mermaid script's name, beside the page.
func (p *pageData) MermaidFile() string {
	name, _ := MermaidAsset()
	return name
}

// KaTeXFile is the shared KaTeX script's name, beside the page.
func (p *pageData) KaTeXFile() string {
	name, _ := KaTeXAsset()
	return name
}

// newPageData builds the data a page renders, with every topic body inside a
// sandboxed frame (framedDoc).
func newPageData(view View, a *pageAssets) *pageData {
	p := pageDataBase(view, a)
	topics := view.Topics
	if !view.LazyHistory {
		topics = append(append([]TopicView(nil), view.Topics...), view.DeferredTopics...)
	}
	for _, t := range topics {
		p.prepareTopic(t, a)
	}
	return p
}

// prepareTopic runs only after board-wide reference targets are complete.
func (p *pageData) prepareTopic(t TopicView, a *pageAssets) {
	// A lazy render emits only the current bodies of live rows; gap rows
	// and earlier versions come with the complete topic on demand.
	live := lazyLiveEntries(t, p.LazyHistory)
	pages := append([]EntryPage{t.Stream}, t.Older...)
	for _, page := range pages {
		for _, run := range page.Runs {
			e := run.Entry
			if e.Kind == EntryPanel && e.HasBody() && (live == nil || live[e.ID] && !e.Historical) {
				p.entries[e.ID] = p.panelHTML(t.Name, e, a)
			}
		}
	}
	if t.Doc == "" {
		return
	}
	page, pageMath := p.Mermaid, p.hasMath
	p.Mermaid, p.hasMath = false, false
	p.framing, p.inDoc, p.relays = true, true, nil
	p.observeRender("render/doc-body")
	html := p.renderDoc(t.Doc, t.DocMarks)
	p.framing, p.inDoc = false, false
	html = p.framedDoc(t.Name, "", html, t.DocStale, p.Mermaid, p.hasMath, p.relays, a, t.BodyUpdatedAt)
	p.Mermaid, p.hasMath = page, pageMath
	p.docs[t.Name] = html
}

// DocHTML is topic's rendered body (see docs).
func (p *pageData) DocHTML(topic string) template.HTML { return p.docs[topic] }

// EntryHTML is a panel's content, isolated just like the topic body.
func (p *pageData) EntryHTML(id string) template.HTML { return p.entries[id] }

func (p *pageData) panelHTML(topic string, e EntryView, a *pageAssets) template.HTML {
	p.observeRender("render/panel-body")
	if e.Mockup != nil {
		if p.MockupSrc != nil {
			if src := p.MockupSrc(e.ID, e.Mockup.SHA256); src != "" {
				title, key := topic+"/"+e.ID, "entry:"+e.ID
				return template.HTML(`<div class="mockup-wrap"><div class="doc-frame mockup-frame" title="` +
					template.HTMLEscapeString(title) + `" data-doc="` + template.HTMLEscapeString(key) +
					`" data-doc-key="` + template.HTMLEscapeString(key) + `" data-topic="` + template.HTMLEscapeString(topic) +
					`" data-entry="` + template.HTMLEscapeString(e.ID) + `" data-sandbox="` + frameSandbox +
					`" data-mockup-src="` + template.HTMLEscapeString(src) + `" data-mockup-sha="` + template.HTMLEscapeString(e.Mockup.SHA256) +
					`" data-fallback-text="` + template.HTMLEscapeString(e.Text) + `"></div></div>`)
			}
		}
		pageMermaid, pageMath := p.Mermaid, p.hasMath
		p.Mermaid, p.hasMath = false, false
		p.framing, p.inDoc, p.relays = true, true, nil
		out := template.HTML(`<p class="mockup-missing">Mockup snapshot unavailable.</p>`) + p.renderPanel(e)
		p.framing, p.inDoc = false, false
		out = p.framedDoc(topic, e.ID, out, false, p.Mermaid, p.hasMath, p.relays, a, "")
		p.Mermaid, p.hasMath = pageMermaid, pageMath
		return out
	}
	pageMermaid, pageMath := p.Mermaid, p.hasMath
	p.Mermaid, p.hasMath = false, false
	p.framing, p.inDoc, p.relays = true, true, nil
	out := p.renderPanel(e)
	p.framing, p.inDoc = false, false
	out = p.framedDoc(topic, e.ID, out, false, p.Mermaid, p.hasMath, p.relays, a, "")
	p.Mermaid, p.hasMath = pageMermaid, pageMath
	return out
}

// frameCSS is what a topic-body frame adds to the page stylesheet: a
// transparent page, so the topic card shows through, that never scrolls, since the host
// sizes the frame to its content.
const frameCSS = "html, body { background: transparent; overflow: hidden; }"

// Code controls and token colors also accompany standalone view stylesheets.
func viewStyles(view, code string) string { return view + "\n" + code }

// frameFile is one shared topic-body frame asset: its name, which carries a
// hash of its bytes, so a new build never changes the bytes under a name a
// cached frame still loads, and its bytes.
type frameFile struct {
	name string
	data []byte
}

func newFrameFile(ext, data string) frameFile {
	sum := sha256.Sum256([]byte(data))
	return frameFile{name: "wb-frame-" + hex.EncodeToString(sum[:])[:12] + "." + ext, data: []byte(data)}
}

// FrameAsset returns the bytes and content type of the shared topic-body
// frame asset called name (framedDoc), or ok false when no current asset has
// that name. A frame's document loads both by a relative name, so the
// daemon serves them beside the page that hosts the frames. Neither depends
// on any session: each is the page stylesheet or the frame script, the same
// for every viewer.
func FrameAsset(name string) (data []byte, contentType string, ok bool) {
	return FrameAssetFor(wsdevassets.Current(), name)
}

// FrameAssetFor uses the captured source for every asset in this render.
func FrameAssetFor(snap *wsdevassets.Snapshot, name string) (data []byte, contentType string, ok bool) {
	if name == "" {
		return nil, "", false
	}
	a, err := loadAssetsFor(snap)
	if err != nil {
		return nil, "", false
	}
	switch name {
	case a.frameCSSFile.name:
		return a.frameCSSFile.data, "text/css; charset=utf-8", true
	case a.viewCSSFile.name:
		return a.viewCSSFile.data, "text/css; charset=utf-8", true
	case a.viewJSFile.name:
		return a.viewJSFile.data, "text/javascript; charset=utf-8", true
	case a.chartJSFile.name:
		return a.chartJSFile.data, "text/javascript; charset=utf-8", true
	case a.frameJSFile.name:
		return a.frameJSFile.data, "text/javascript; charset=utf-8", true
	}
	for _, file := range a.frameI18nFiles {
		if name == file.name {
			return file.data, "text/javascript; charset=utf-8", true
		}
	}
	return nil, "", false
}

// framedDoc wraps a rendered topic body in the sandboxed frame a served page
// shows it in, one frame per body. The page lives in the dashboard daemon's
// origin, whose routes post messages and steers to sessions, so a body's raw
// HTML must not run there:
// the frame's srcdoc document gets allow-scripts, so an inline canvas script
// still draws, but no allow-same-origin, so it runs in an opaque origin that
// can neither read the host page nor reach the daemon's routes with the
// viewer's credentials. allow-popups and allow-popups-to-escape-sandbox let
// a plain link open its new tab (<base target="_blank">) as an ordinary
// page; there is no allow-forms, allow-top-navigation, or allow-modals.
//
// The document loads the page stylesheet, so a body keeps the page's theme
// variables and light/dark switch, and doc-frame.js, which posts the
// content height and hands the host its marked-link and item-reference
// clicks (the host's half lives in the dashboard script), both as shared
// files beside the page (FrameAsset) rather than inline, so a board's
// frames parse them once and every document stays small. mermaid tells the
// frame to load the shared mermaid script beside the page for its own
// blocks. An image reaches the frame as whatever src ImageSrc (or
// DocImageSrc) gave it, except that the frame's requests carry no cookie, so
// an image a served page points at its cookie-gated image route for, inside
// the session root or outside it (whose bytes must not be handed to every
// viewer), keeps its path text marked data-relay instead, and the frame
// lists those URLs as its own
// data-relay, space-separated. The host fetches a URL its frame asks for only
// when it is on that list, which the body's own markup cannot extend, and
// hands the frame the image (doc-frame.js and the dashboard script).
// The frame carries its topic name as data-doc, so the host can keep each
// frame's height across a board swap.
//
// The server never mounts a frame: it writes an inert placeholder, a div
// carrying the frame's class and attributes, its document as data-srcdoc,
// and its sandbox token set as data-sandbox (frameSandbox). The host page
// replaces the placeholder with the iframe (dashboard.js mountFrame), sandbox
// and srcdoc set before it is connected, only once every <details> around it
// is open (mountFrames), so a frame under a closed fold costs no document
// until it is opened. An <iframe> left without srcdoc would not be inert: it
// commits an about:blank document synchronously as the page parses.
func (p *pageData) framedDoc(topic, entry string, body template.HTML, stale, mermaid, math bool, relays []string, a *pageAssets, bodyAt string) template.HTML {
	title, key, entryAttr := topic, "topic:"+topic, ""
	if entry != "" {
		title, key = topic+"/"+entry, "entry:"+entry
		entryAttr = ` data-entry="` + template.HTMLEscapeString(entry) + `"`
	}
	if entry != "" {
		bodyAt = ""
	}
	if p.projection != nil {
		p.frameSpec = &FramedDocSpec{Key: key, Topic: topic, Entry: entry, Sandbox: frameSandbox, Relay: append([]string(nil), relays...)}
	}
	doc := p.frameDocument(key, body, stale, mermaid || entry != "" && p.viewMermaid, math || entry != "" && p.viewMath, entry != "" && p.viewChart, entry != "" && p.hasView, a, bodyAt)
	relay := ""
	if len(relays) > 0 {
		relay = ` data-relay="` + template.HTMLEscapeString(strings.Join(relays, " ")) + `"`
	}
	return template.HTML(`<div class="doc-frame" title="` + template.HTMLEscapeString(title) + `" data-doc="` + template.HTMLEscapeString(key) + `" data-doc-key="` + template.HTMLEscapeString(key) + `" data-topic="` + template.HTMLEscapeString(topic) + `"` + entryAttr + relay + ` data-sandbox="` + frameSandbox + `" data-srcdoc="` +
		template.HTMLEscapeString(doc) + `"></div>`)
}

// frameSandbox is the sandbox token set of every srcdoc frame the daemon
// builds (SandboxedPage, and framedDoc's placeholder, whose data-sandbox the
// page copies onto the frame it mounts): allow-scripts, so the document's own
// scripts run, but no allow-same-origin, so they run in an opaque origin
// that can neither read the host page nor reach the daemon's routes with
// the viewer's credentials; popups open as ordinary pages. Adding a token
// here (allow-same-origin above all, or allow-forms, allow-top-navigation,
// allow-modals, allow-downloads) breaks that isolation for every frame.
const frameSandbox = "allow-scripts allow-popups allow-popups-to-escape-sandbox"

// SandboxedPage returns the frame that shows doc, a whole author-written
// HTML document, under frameSandbox: an <iframe> titled title whose srcdoc
// is doc verbatim, escaped as an attribute. Nothing is injected - no
// stylesheet, script, <base>, or CSP meta - so the author's page renders
// as written; the host neither posts to nor listens for messages from it.
//
// A srcdoc document inherits the policy container of the page that frames
// it, sandbox or not: whatever Content-Security-Policy the hosting page
// sends governs the author's page too. The tracker pages send only
// frame-src and frame-ancestors (pinned in the dashboard's page tests), so
// an author page may load scripts and styles from any origin; a later
// script-src, connect-src, or default-src on a page that hosts these
// frames silently breaks them, and frame-src 'self' already keeps an author
// page from framing another origin.
func SandboxedPage(title, doc string) template.HTML {
	return template.HTML(`<iframe title="` + template.HTMLEscapeString(title) + `" sandbox="` + frameSandbox + `" srcdoc="` +
		template.HTMLEscapeString(doc) + `"></iframe>`)
}

// staleClass is the class a topic body carries once its change marks are
// stale (TopicView.DocStale); chg.js dims the bars from it.
func staleClass(stale bool) string {
	if stale {
		return " chg-stale"
	}
	return ""
}

// frameDocStart opens every topic-body frame's document (framedDoc), the
// root ThemeFrames pins a theme on.
const frameDocStart = `<!DOCTYPE html><html>`

// ThemeFrames pins theme ("light", else "dark") on the root of every
// topic-body frame in board, as the host page pins it on its own root: a frame
// is a separate document under a transparent background that shows the host's
// pinned card. The daemon applies it per request, from the request's theme
// cookie, so the board itself renders theme-free; the page script carries a
// later switch to the frames (doc-frame.js). The match is a plain substring,
// so it pins a placeholder's data-srcdoc document (framedDoc) just as a
// frame's srcdoc one: the document must open with frameDocStart.
func ThemeFrames(board template.HTML, theme string) template.HTML {
	if theme != "light" {
		theme = "dark"
	}
	from := `srcdoc="` + template.HTMLEscapeString(frameDocStart)
	to := `srcdoc="` + template.HTMLEscapeString(`<!DOCTYPE html><html data-theme="`+theme+`">`)
	return template.HTML(strings.ReplaceAll(string(board), from, to))
}

// topicData is one topic block with the page it sits on.
type topicData struct {
	TopicView
	Page *pageData
}

// DocClass is the class list of the topic's framed body box, plus chg-stale
// once its change marks are stale (TopicView.DocStale).
func (d topicData) DocClass() string {
	return "framed" + staleClass(d.DocStale)
}

// TopicOf pairs a topic with the page for the topic template.
func (p *pageData) TopicOf(t TopicView) topicData { return topicData{TopicView: t, Page: p} }

// TopicHTML renders t's topic section. The section carries data-th, a hash of
// its own rendered bytes (data-th excluded): the board swap compares it in place of
// the section's whole HTML to keep an unchanged topic's node. Hashing the
// bytes covers everything the HTML compare covered (classes, frame
// documents, language); the theme is pinned after render (ThemeFrames), so
// the hash is theme-free. The section's opening tag holds no raw ">" (its
// attribute values are escaped), so data-th goes before the first one.
func (p *pageData) TopicHTML(t TopicView) (template.HTML, error) {
	if p.lazyAssets == nil {
		return p.renderTopicHTML(t)
	}
	unit, err := p.topicUnit(t)
	p.topicUnits[t.Name] = unit
	return unit.HTML + unit.after, err
}

func (p *pageData) renderTopicHTML(t TopicView) (template.HTML, error) {
	p.observeRender("render/topic-html")
	var buf bytes.Buffer
	if err := p.tmpl.ExecuteTemplate(&buf, "topic", p.TopicOf(t)); err != nil {
		return "", err
	}
	html := buf.String()
	sum := sha256.Sum256(buf.Bytes())
	at := strings.IndexByte(html, '>')
	if !strings.HasPrefix(html, "<section ") || at < 0 {
		return "", fmt.Errorf("topic %s: the section's opening tag is not first", t.Name)
	}
	return template.HTML(html[:at] + ` data-th="` + hex.EncodeToString(sum[:8]) + `"` + html[at:]), nil
}

// RecapHTML renders the topic's summary line: a stored recap through
// itemField, as an item's block fields render, salted with the topic's key;
// otherwise the head entry's summary inline.
func (p *pageData) RecapHTML(t TopicView) template.HTML {
	if f, ok := p.bodySlots["recap:"+t.Name]; ok {
		return fragmentSlot(f)
	}
	p.observeRender("render/inline-body")
	if t.SummaryHead() != nil {
		return p.Inline(t.Head.Summary())
	}
	return p.itemField(t.Recap, "topic/"+t.Name+"/recap")
}

// itemData is one item with the page it sits on.
type itemData struct {
	ItemView
	Page *pageData
	// Static renders the item's options as display, not answer controls
	// (the "opts" template), for a settled row's expanded body.
	Static bool
	// History is set only for the unified full-page timeline row.
	History *EntryView
	// AskClock/AskAt/AskReasked put a question's ask time and re-ask time in
	// its own history row, or in a stacked open card's jump to that row.
	AskClock, AskAt, AskReasked string
	// AskMs/AskStamp give the ask clock the same relative-time data every
	// other history clock carries.
	AskMs    int64
	AskStamp string
	// AskEntry is a bottom-stacked open ask's history event: its card links
	// there (the ask-time line) through the shared fragment navigation.
	AskEntry                                 string
	PreviousID, PreviousQuote, PreviousClock string
	// RationaleSurface scopes ws:view frame keys across repeated item surfaces.
	RationaleSurface string
}

// ItemOf pairs an item with the page for the item templates.
func (p *pageData) ItemOf(iv ItemView) itemData { return itemData{ItemView: iv, Page: p} }

// AskOf is an open ask's bottom card: the item with its ask-time line.
func (p *pageData) AskOf(a openAsk) itemData {
	return itemData{ItemView: a.Item, Page: p, AskEntry: a.Entry, AskClock: a.Clock, AskAt: a.At, AskMs: a.Ms, AskStamp: a.Stamp, AskReasked: a.Reasked, PreviousID: a.PreviousID, PreviousQuote: a.PreviousQuote, PreviousClock: a.PreviousClock, RationaleSurface: "card"}
}

// Num is the item's number as its label shows it, without the parentheses;
// the reply grammar wraps it back as (nn).
func (d itemData) Num() string { return strings.TrimSuffix(strings.TrimPrefix(d.Label, "("), ")") }

// Void reports a withdrawn or superseded item: settled without an answer.
func (d itemData) Void() bool {
	return d.Status == StatusWithdrawn || d.Status == StatusSuperseded
}

// Assumed reports an item whose answer is the lead's reading, which its
// settled row marks.
func (d itemData) Assumed() bool { return d.Status == StatusAssumed }

// PickedOption is the option a settled or assumed answer chose, nil when none.
func (d itemData) PickedOption() *OptionView {
	for i := range d.Options {
		if d.Options[i].Picked {
			return &d.Options[i]
		}
	}
	return nil
}

// AsStatic is the item with its options rendered Static.
func (d itemData) AsStatic() itemData {
	d.Static = true
	return d
}

// TimelineCheck keeps an assumed check's real controls (its veto note) in
// its history row. An open check's controls stack at the topic's bottom.
func (d itemData) TimelineCheck() bool {
	return d.Page != nil && d.Class == ClassCheck && d.HistoryAnchor() && d.Assumed()
}

// Expandable reports whether a row has controls, options or rationale beyond
// its compact text. Links never count; the compact row prints them.
func (d itemData) Expandable() bool {
	return d.TimelineCheck() || len(d.Options) > 0 || d.Rationale != ""
}

// OptionHTML and RecHTML render through itemField; RationaleHTML renders
// through rationaleField so ask-card wb:why supports sandboxed <ws:view>
// frames with per-surface unique data-doc-key values and ws:act disabled.
func (d itemData) OptionHTML(o OptionView) template.HTML {
	return d.Page.itemField(o.Text, fmt.Sprintf("%d/option/%s", d.ID, o.Letter))
}

func (d itemData) rationaleSurface() string {
	if d.RationaleSurface != "" {
		return d.RationaleSurface
	}
	if d.History != nil {
		if d.History.ID != "" {
			return "history:" + d.History.ID
		}
		return "history:ask"
	}
	if d.Status == StatusOpen {
		return "card"
	}
	return "srow"
}

func (d itemData) rationaleViewKey() string {
	return fmt.Sprintf("item:%d:why:%s", d.ID, d.rationaleSurface())
}

func (d itemData) RationaleHTML() template.HTML {
	return d.Page.rationaleField(d.Rationale, fmt.Sprintf("%d/why", d.ID), d.rationaleViewKey())
}

// RationaleLines returns the non-view inline prose lines for open technical,
// announced, and check rows so <ws:view> blocks render outside <label>.
func (d itemData) RationaleLines() []string {
	prose, _ := splitRationaleViews(d.Rationale)
	return rationaleLines(prose)
}

// RationaleViewsHTML renders any column-0 <ws:view> blocks extracted from an
// open technical, announced, or check row's wb:why outside its <label>.
func (d itemData) RationaleViewsHTML() template.HTML {
	_, views := splitRationaleViews(d.Rationale)
	if views == "" {
		return ""
	}
	return d.Page.rationaleField(views, fmt.Sprintf("%d/why", d.ID), d.rationaleViewKey())
}

func (d itemData) RecHTML() template.HTML {
	return d.Page.itemField(d.RecText, fmt.Sprintf("%d/recommend", d.ID))
}

// PickedChip is the picked option's chip text: its first line as inline
// markdown, with the HTML an option may hold dropped to its text (PlainHTML),
// since the chip sits in one line of the settled row's summary.
func (d itemData) PickedChip(o OptionView) template.HTML {
	refs := PrepareReferenceText(o.Text, d.Page.References)
	return refs.HTML(string(d.Page.FirstLine(PlainHTML(refs.Source))))
}

// Stacked reports whether the item's options render as stacked cards: any
// option holds block content (IsBlock).
func (d itemData) Stacked() bool {
	for _, o := range d.Options {
		if d.Page.IsBlock(o.Text) {
			return true
		}
	}
	return false
}

// checkWord splits a check's answer at its first word: the word, lowered,
// when it is "ok" or "no" standing alone or followed by punctuation ("no,
// use A", "ok - one typo"), and the text after it with the joining spaces and punctuation
// trimmed. Any other answer, "no problem" included, returns "" and the whole
// answer, trimmed.
func checkWord(answer string) (word, rest string) {
	a := strings.TrimSpace(answer)
	end := strings.IndexFunc(a, func(r rune) bool { return !unicode.IsLetter(r) })
	if end < 0 {
		end = len(a)
	}
	after := strings.TrimLeftFunc(a[end:], unicode.IsSpace)
	if next, _ := utf8.DecodeRuneInString(after); after != "" && !unicode.IsPunct(next) {
		return "", a
	}
	switch w := strings.ToLower(a[:end]); w {
	case "ok", "no":
		return w, strings.TrimLeftFunc(a[end:], func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	}
	return "", a
}

// CheckVerdict is an answered or assumed check's stamp, "ok" or "no", when
// its answer starts with that word (case aside); "" for any other answer and
// for an open check.
func (d itemData) CheckVerdict() string {
	if d.Status == StatusOpen {
		return ""
	}
	word, _ := checkWord(d.Answer)
	return word
}

// CheckNo reports a check answered no, which its row marks with a red x and
// the user's words.
func (d itemData) CheckNo() bool { return d.CheckVerdict() == "no" }

// CheckReading is the part of a check's answer its stamp does not show: the
// text after ok or no ("no, use the other one"), or the whole answer when it
// starts with neither. Empty for an open check.
func (d itemData) CheckReading() string {
	if d.Status == StatusOpen {
		return ""
	}
	_, rest := checkWord(d.Answer)
	return rest
}

// Reading is the lead's reading of the answer beyond a picked option: the
// text after the option letter, or the whole answer when it names none.
func (d itemData) Reading() string {
	if d.Page != nil && d.Class == ClassCheck {
		return d.CheckReading()
	}
	if d.PickedOption() != nil {
		return d.AnswerText
	}
	return d.Answer
}

// textPart is a run of lead-authored text; Ref is the item it anchors to,
// zero for plain text.
type textPart struct {
	HTML   template.HTML
	Text   string
	Ref    int
	Target string
}

// Parts projects authored references for the plain text template.
func (p *pageData) Parts(s string) []textPart {
	refs := PrepareReferenceText(s, p.References)
	var parts []textPart
	rest := refs.Source
	for i, ref := range refs.refs {
		before, after, ok := strings.Cut(rest, refs.marker(i))
		if !ok {
			continue
		}
		if before != "" {
			parts = append(parts, textPart{Text: before})
		}
		part := textPart{Text: ref.Label, HTML: RenderReference(ref)}
		if ref.Resolved {
			part.Target = ref.Anchor
		}
		parts = append(parts, part)
		rest = after
	}
	if rest != "" {
		parts = append(parts, textPart{Text: rest})
	}
	return parts
}

// Parts splits the item's lead-authored text for the "text" template.
func (d itemData) Parts(s string) []textPart { return d.Page.Parts(s) }

// panelData is one panel with the page it sits on.
type panelData struct {
	Panel
	Page *pageData
}

// PanelOf pairs a panel with the page for the panel template.
func (p *pageData) PanelOf(panel Panel) panelData { return panelData{Panel: panel, Page: p} }

// IconName is the panel's sprite symbol, or the fallback when the sprite has
// no symbol of that name.
func (d panelData) IconName() string {
	if d.Page.icons[d.Icon] {
		return d.Icon
	}
	return fallbackIcon
}

// rationaleLines splits a rationale into its non-blank lines, one ack-row
// reason each.
func rationaleLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// rowHref trusts a panel row link that is a relative path or a file: URL.
// html/template rewrites any file: URL to #ZgotmplZ; every other scheme keeps
// the template's normal URL filtering.
func rowHref(link string) any {
	u, err := url.Parse(link)
	if err == nil && (u.Scheme == "" || u.Scheme == "file") {
		return template.URL(link)
	}
	return link
}

// rowBox is the sprite symbol of the checklist box a panel row's state shows.
func rowBox(state string) string {
	switch state {
	case "done":
		return "box-done"
	case "wip":
		return "box-wip"
	case "defer":
		return "box-defer"
	default:
		return "box"
	}
}

// clockView is the "clock" template's input: one entry-at time element with
// its datetime, exact stamp, Unix-millisecond time and any extra class.
type clockView struct {
	At    string
	Ms    int64
	Stamp string
	Clock string
	Class string
}

// ReferenceHTML renders an attributed entry without changing its stored text.
func (e entryData) ReferenceHTML() template.HTML { return e.Page.Inline(EntryReferenceSource(e.Entry)) }
