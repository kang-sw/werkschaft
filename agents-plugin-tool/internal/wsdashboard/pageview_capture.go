package wsdashboard

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// CaptureView owns at most one attachment from this message, never another
// message's image. The thumbnail lives in the popover, not the loose image row.
type CaptureView struct {
	Capture wsinbox.Capture
	Image   *AttachmentView
}

func renderCaptureInlineHTML(lang string, v *CaptureView) template.HTML {
	if v == nil {
		return ""
	}
	c := v.Capture
	esc := template.HTMLEscapeString
	label := func(key string) string { return captureBadgeLabel(lang, key) }
	head := label("label")
	if c.Card == "window" {
		head = label("window")
	}
	rect := fmt.Sprintf("%d,%d,%dx%d", c.Rect.X, c.Rect.Y, c.Rect.Width, c.Rect.Height)
	sub := c.Path
	if sub == "" {
		sub = rect
	}
	var b strings.Builder
	b.WriteString(`<span class="icapsule icapsule-capture" data-icapsule="1" role="button" tabindex="0" aria-haspopup="dialog" aria-expanded="false" title="` + esc(head) + `">`)
	b.WriteString(`<b class="icapsule-head">` + esc(head) + `</b><span class="icapsule-sub">` + esc(sub) + `</span>`)
	if v.Image != nil {
		b.WriteString(`<span class="icapsule-img-mk">#` + strconv.Itoa(v.Image.Num) + `</span>`)
	}
	b.WriteString(`<template class="icapsule-source"><div class="icapsule-pop-quotes">`)
	field := func(key, value string) {
		b.WriteString(`<div class="icapsule-pop-item"><div class="icapsule-pop-meta"><b>` + esc(label(key)) + `</b></div><pre class="icapsule-pop-quote">` + esc(value) + `</pre></div>`)
	}
	if c.Path != "" {
		field("path", c.Path)
	}
	field("rect", rect)
	field("raster", label("raster."+c.Raster))
	if c.LineageState != nil {
		field("lineage-state", label("lineage."+*c.LineageState))
	}
	if d := c.DOM; d != nil {
		b.WriteString(`<div class="icapsule-pop-meta-dim">` + esc(label("untrusted")) + `</div>`)
		field("incomplete", label("incomplete"))
		if len(d.Context) > 0 {
			field("context", strings.Join(d.Context, " > "))
		}
		if d.AncestorsTruncated {
			field("ancestors-truncated", label("ancestors-truncated"))
		}
		if d.Center != nil {
			field("center", *d.Center)
		}
		if len(d.Items) > 0 {
			b.WriteString(`<div class="icapsule-pop-meta"><b>` + esc(label("items")) + `</b></div>`)
			for _, item := range d.Items {
				b.WriteString(`<div class="icapsule-pop-item"><div class="icapsule-pop-meta"><b>` + esc(item.Selector) + `</b></div><pre class="icapsule-pop-quote">` + esc(item.Text) + `</pre></div>`)
			}
		}
		if d.ItemsTruncated {
			field("items-truncated", label("items-truncated"))
		}
		if d.BudgetTruncated {
			field("budget-truncated", label("budget-truncated"))
		}
	}
	b.WriteString(`</div>`)
	if img := v.Image; img != nil {
		b.WriteString(`<div class="icapsule-pop-imgs"><div class="icapsule-pop-meta"><b>` + esc(label("image")) + `</b></div>`)
		if img.Src != "" {
			b.WriteString(`<a class="thumb" href="` + esc(img.Src) + `" target="_blank" rel="noopener noreferrer" title="` + esc(img.Path) + `"><img class="icapsule-pop-img" src="` + esc(img.Src) + `" alt="` + esc(img.Name) + `" loading="lazy"><span class="tnum">#` + strconv.Itoa(img.Num) + `</span></a>`)
		} else {
			fallback := wsinbox.ImageMarker(img.Num)
			if img.Path != "" {
				fallback = fmt.Sprintf("Image #%d: %s", img.Num, img.Path)
			}
			b.WriteString(`<span class="ipath">` + esc(fallback) + `</span>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</template></span>`)
	if c.Note != "" {
		// The bubble preserves whitespace. Keep LF bytes and escape directly,
		// bypassing every envelope/marker hydrator for the decoded user note.
		b.WriteString(`<span class="icapsule-capture-note" aria-label="` + esc(label("note")) + `">` + esc(c.Note) + `</span>`)
	}
	return template.HTML(b.String())
}

// Keep full translation keys visible to the shared server/client key sweep.
func captureBadgeLabel(lang, key string) string {
	switch key {
	case "label":
		return wsi18n.T(lang, "js.capture.badge.label")
	case "path":
		return wsi18n.T(lang, "js.capture.badge.path")
	case "rect":
		return wsi18n.T(lang, "js.capture.badge.rect")
	case "raster":
		return wsi18n.T(lang, "js.capture.badge.raster")
	case "lineage-state":
		return wsi18n.T(lang, "js.capture.badge.lineage-state")
	case "context":
		return wsi18n.T(lang, "js.capture.badge.context")
	case "center":
		return wsi18n.T(lang, "js.capture.badge.center")
	case "items":
		return wsi18n.T(lang, "js.capture.badge.items")
	case "image":
		return wsi18n.T(lang, "js.capture.badge.image")
	case "note":
		return wsi18n.T(lang, "js.capture.badge.note")
	case "window":
		return wsi18n.T(lang, "js.capture.badge.window")
	case "raster.attached":
		return wsi18n.T(lang, "js.capture.badge.raster.attached")
	case "raster.older-shell":
		return wsi18n.T(lang, "js.capture.badge.raster.older-shell")
	case "raster.secondary-window":
		return wsi18n.T(lang, "js.capture.badge.raster.secondary-window")
	case "raster.unavailable":
		return wsi18n.T(lang, "js.capture.badge.raster.unavailable")
	case "raster.capture-failed":
		return wsi18n.T(lang, "js.capture.badge.raster.capture-failed")
	case "raster.image-removed":
		return wsi18n.T(lang, "js.capture.badge.raster.image-removed")
	case "lineage.ok":
		return wsi18n.T(lang, "js.capture.badge.lineage.ok")
	case "lineage.empty":
		return wsi18n.T(lang, "js.capture.badge.lineage.empty")
	case "lineage.timeout":
		return wsi18n.T(lang, "js.capture.badge.lineage.timeout")
	case "lineage.unavailable":
		return wsi18n.T(lang, "js.capture.badge.lineage.unavailable")
	case "ancestors-truncated":
		return wsi18n.T(lang, "js.capture.badge.ancestors-truncated")
	case "items-truncated":
		return wsi18n.T(lang, "js.capture.badge.items-truncated")
	case "budget-truncated":
		return wsi18n.T(lang, "js.capture.badge.budget-truncated")
	case "incomplete":
		return wsi18n.T(lang, "js.capture.badge.incomplete")
	case "untrusted":
		return wsi18n.T(lang, "js.capture.badge.untrusted")
	}
	return ""
}
