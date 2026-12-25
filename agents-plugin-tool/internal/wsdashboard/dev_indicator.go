package wsdashboard

import (
	"html"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// withLiveSourceChip uses the page's captured generation. The inactive path
// returns the original bytes without config reads, asset reads or allocation.
// While the live source is held (in-memory mount state, no disk probe) the
// page is last-good output, so the chip says so and names the hold reason.
func withLiveSourceChip(r *http.Request, snap *wsdevassets.Snapshot, page string) string {
	if snap.Root == nil {
		return page
	}
	if !localViewer(r) || framedRequest(r) {
		return page
	}
	base := html.EscapeString(filepath.Base(snap.Root.Dir()))
	const chipStyle = "position:fixed;right:12px;bottom:32px;z-index:60;border:0;border-radius:999px;padding:5px 12px;background:var(--wb-muted,#2b2d32);color:var(--wb-fg,#e7e7e4);font:600 12px system-ui;text-decoration:none;max-width:280px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap"
	var chip string
	if reason, held := snap.HoldReason(); !held {
		chip = `<a data-live-source-chip href="/dev/ems" style="` + chipStyle + `">Live source · ` + base + `</a>`
	} else {
		chip = `<a data-live-source-chip data-live-source-held="true" href="/dev/ems" title="` + html.EscapeString("Live source held: "+reason) + `" style="` + chipStyle + `;color:var(--wb-warn-ink,#e0a36c);box-shadow:inset 0 0 0 1.5px color-mix(in srgb,var(--wb-warn,#e0a36c) 55%,transparent)">Live source held · ` + base + `</a>`
	}
	// Insert before the closing body when present; legacy templates without it
	// still get a working recovery link appended to the document.
	if i := strings.LastIndex(page, "</body>"); i >= 0 {
		return page[:i] + chip + page[i:]
	}
	return page + chip
}
