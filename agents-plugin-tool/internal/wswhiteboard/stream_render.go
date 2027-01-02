package wswhiteboard

import (
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsi18n"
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

// FoldPreview returns the bounded single-line inline summary for non-.entry-text
// system rows (item history cards) so client rangeLabel matches server Preview().
func (d entryData) FoldPreview() string { return d.Page.entryFoldPreview(d.Entry) }

// clampFoldBytes caps source to foldPreviewSource bytes at a valid UTF-8 boundary.
func clampFoldBytes(source string) string {
	if len(source) <= foldPreviewSource {
		return source
	}
	cut := foldPreviewSource
	for cut > 0 && !utf8.RuneStart(source[cut]) {
		cut--
	}
	return source[:cut]
}

// entryFoldPreview renders one entry's bounded plain-text inline preview using
// EntryReferenceSource, capped to foldPreviewSource bytes and foldPreviewRunes.
// Immutable comment events render with their localized label and owner quote so
// the raw internal storage phrasing never leaks into fold chrome or attributes.
func (p *pageData) entryFoldPreview(e Entry) string {
	if quote := (EntryView{Entry: e}).CommentQuote(); quote != "" {
		var parts []string
		if ref := foldText(string(p.Inline(fmt.Sprintf(`<ws:wref q="%d"/>`, e.ItemID)))); ref != "" {
			parts = append(parts, ref)
		}
		if label := strings.TrimSpace(wsi18n.T(p.Lang, "wb.commented")); label != "" {
			parts = append(parts, label)
		}
		quote = clampFoldBytes(quote)
		if head := strings.Join(parts, " · "); head != "" {
			return clampFoldText(head + ": " + quote)
		}
		return clampFoldText(quote)
	}
	source := clampFoldBytes(EntryReferenceSource(e))
	return foldText(string(p.Inline(source)))
}

// Preview is the fold's inline summary: the plain text of its last folded log,
// or for a single-event system-only fold, that event's bounded 1-line summary.
// Empty when a multi-event fold holds no log (or a single system event has no
// text); the template then shows the empty-log note. stream-range-read.js
// derives the same text from the row's DOM when a history load cuts or merges
// the fold.
func (r rowData) Preview() string {
	for i := len(r.Systems) - 1; i >= 0; i-- {
		if e := r.Systems[i]; e.IsLog() {
			return r.Page.entryFoldPreview(e.Entry)
		}
	}
	if r.SingleSystem() {
		return r.Page.entryFoldPreview(r.Systems[0].Entry)
	}
	return ""
}

// clampFoldText collapses whitespace and cuts plain text to foldPreviewRunes.
func clampFoldText(raw string) string {
	text := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(text) <= foldPreviewRunes {
		return text
	}
	return string([]rune(text)[:foldPreviewRunes]) + "…"
}

// foldText is rendered inline HTML's text content, whitespace collapsed and
// cut to foldPreviewRunes. The template escapes the result again.
func foldText(markup string) string {
	return clampFoldText(html.UnescapeString(markupTag.ReplaceAllString(markup, "")))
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
