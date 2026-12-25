package mcp

import (
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsindex"
)

// whiteboardApplyTickets is the wswhiteboard.TicketLeaseResolver the
// whiteboard.update path hands the board for structural warnings. It runs
// under the board/session lock, and only when a waiting topic with a ready
// ticket target and no open ask exists. TicketStatus is bounded stats; the
// lease view is loaded lazily once per call, cache-only: no network fetch and
// no git log scan. It fails open: an absent or unknown index reports
// known=false so the board falls back to its own implementing-topic evidence.
// Plain fields, no goroutines: one resolver serves one apply.
type whiteboardApplyTickets struct {
	root string
	// load builds the ownership view (injectable in tests).
	load    func() *ownershipView
	loaded  bool
	view    *ownershipView
	started map[string]bool
}

func (w *whiteboardApplyTickets) TicketStatus(stem string) (string, bool) {
	return wsdoc.TicketStatus(w.root, stem)
}

func (w *whiteboardApplyTickets) TicketStarted(stem string) (started, known bool) {
	if !w.loaded {
		w.loaded = true
		if w.load != nil {
			w.view = w.load()
		}
	}
	v := w.view
	if v == nil || v.state == wsindex.ViewAbsent || v.state == wsindex.ViewUnknown {
		return false, false
	}
	if got, ok := w.started[stem]; ok {
		return got, true
	}
	o := v.ownership(stem, "ready")
	got := o.OriginClosed
	switch o.Level {
	case wsdoc.OwnershipSelf, wsdoc.OwnershipLocal, wsdoc.OwnershipRemote:
		got = true
	}
	if w.started == nil {
		w.started = map[string]bool{}
	}
	w.started[stem] = got
	return got, true
}
