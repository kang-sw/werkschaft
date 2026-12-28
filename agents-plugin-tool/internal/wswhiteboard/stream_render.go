package wswhiteboard

import (
	"html"
	"html/template"
	"regexp"
	"strings"
	"unicode/utf8"
)

// entryData pairs an entry with the rendering page without changing its model.
type entryData struct {
	EntryView
	Page *pageData
}

func (p *pageData) EntryOf(e EntryView) entryData { return entryData{EntryView: e, Page: p} }

func (d entryData) IsPanel() bool { return d.Kind == EntryPanel }

func (d entryData) HistoryItem() itemData {
	return itemData{ItemView: *d.Item, Page: d.Page, Static: true, History: &d.EntryView}
}

func (d entryData) PayloadClass() string {
	return "framed"
}

// entryPageData is one history page to render.
type entryPageData struct {
	Entries EntryPage
	Page    *pageData
}

func (p *pageData) EntryPageOf(entries EntryPage) entryPageData {
	return entryPageData{Entries: entries, Page: p}
}

// rowData pairs a log run's row with the rendering page. Stub renders a fold's
// bar and routing metadata without its members.
type rowData struct {
	StreamRow
	Page *pageData
	Stub bool
}

func (p *pageData) RowOf(r StreamRow) rowData { return rowData{StreamRow: r, Page: p} }

// Fold Bar B preview bounds: source bytes rendered, then shown code points.
const (
	foldPreviewSource = 2048
	foldPreviewRunes  = 120
)

var markupTag = regexp.MustCompile(`<[^>]*>`)

// Preview is the fold's second line: the plain text of its last folded log,
// as that log row shows it, cut to foldPreviewRunes. Empty when the fold holds
// no log; the template then shows the empty-log note. The bar reserves this
// slot for a later summary. stream-range.js derives the same text from the
// row's DOM when a history load cuts or merges the fold.
func (r rowData) Preview() string {
	for i := len(r.Systems) - 1; i >= 0; i-- {
		if e := r.Systems[i]; e.IsLog() {
			source := EntryReferenceSource(e.Entry)
			if len(source) > foldPreviewSource {
				cut := foldPreviewSource
				for cut > 0 && !utf8.RuneStart(source[cut]) {
					cut--
				}
				source = source[:cut]
			}
			return foldText(string(r.Page.Inline(source)))
		}
	}
	return ""
}

// foldText is rendered inline HTML's text content, whitespace collapsed and
// cut to foldPreviewRunes. The template escapes the result again.
func foldText(markup string) string {
	text := strings.Join(strings.Fields(html.UnescapeString(markupTag.ReplaceAllString(markup, ""))), " ")
	if utf8.RuneCountInString(text) <= foldPreviewRunes {
		return text
	}
	return string([]rune(text)[:foldPreviewRunes]) + "…"
}

// ReplyHTML renders a reply body as the board's compact block Markdown:
// every authored tag escaped but ws:wref references, so no panel embed or
// ws:view can run.
func (d entryData) ReplyHTML() template.HTML {
	if f, ok := d.Page.bodySlots["reply:"+d.ID]; ok {
		return fragmentSlot(f)
	}
	d.Page.observeRender("render/reply-body")
	return d.Page.Block(d.Text)
}
