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
func withLiveSourceChip(r *http.Request, snap *wsdevassets.Snapshot, page string) string {
	if snap.Root == nil {
		return page
	}
	if !localViewer(r) || framedRequest(r) {
		return page
	}
	chip := `<a data-live-source-chip href="/dev/ems" style="position:fixed;right:12px;bottom:32px;z-index:60;border:0;border-radius:999px;padding:5px 12px;background:var(--wb-muted,#2b2d32);color:var(--wb-fg,#e7e7e4);font:600 12px system-ui;text-decoration:none;max-width:280px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">Live source · ` + html.EscapeString(filepath.Base(snap.Root.Dir())) + `</a>`
	// Insert before the closing body when present; legacy templates without it
	// still get a working recovery link appended to the document.
	if i := strings.LastIndex(page, "</body>"); i >= 0 {
		return page[:i] + chip + page[i:]
	}
	return page + chip
}
