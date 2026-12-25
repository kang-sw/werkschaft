package mcp

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsindex"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// whiteboardApplyTickets is the wswhiteboard.TicketLeaseResolver the
// whiteboard.update path hands WaitingReadyUnstartedWarning after the apply
// returned, with every session and board lock released. The board itself
// only sees the embedded status-only whiteboardTickets (bounded stats) under
// its lock. The lease view is loaded lazily once per call, cache-only: no
// network fetch and no git log scan. It fails open: an absent, unknown or
// partially read index reports known=false so the warning falls back to the
// board's own implementing-topic evidence. Plain fields, no goroutines: one
// resolver serves one update.
type whiteboardApplyTickets struct {
	whiteboardTickets
	// load builds the ownership view (injectable in tests).
	load    func() *ownershipView
	loaded  bool
	view    *ownershipView
	started map[string]bool
}

func (w *whiteboardApplyTickets) TicketStarted(stem string) (started, known bool) {
	if !w.loaded {
		w.loaded = true
		if w.load != nil {
			w.view = w.load()
		}
	}
	v := w.view
	// A nil overlay is a view whose lease overlay failed to load: its empty
	// lease map would read every stem as unleased.
	if v == nil || v.state == wsindex.ViewAbsent || v.state == wsindex.ViewUnknown || v.overlay == nil {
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

// whiteboardLeaseView loads root's cache-only ownership view for the
// waiting_ready_unstarted warning (s.whiteboardLeaseLoad replaces it in
// tests).
func (s *Server) whiteboardLeaseView(root string) *ownershipView {
	if s.whiteboardLeaseLoad != nil {
		return s.whiteboardLeaseLoad(root)
	}
	return s.loadOwnershipView(root, true)
}

// appendWaitingReadyWarning renders out's waiting_ready_unstarted candidates
// against root's ticket index and appends a non-empty warning to Info and
// StructuralWarnings. Call it only after the apply returned (no session or
// board lock held): the lease view costs local git reads. It joins Info with
// "\n" when Info ends with a structural warning line, as the board joins
// those lines, and with a space otherwise, as joinInfo does.
func (s *Server) appendWaitingReadyWarning(out *wswhiteboard.Outcome, root string) {
	if len(out.WaitingReady) == 0 || root == "" {
		return
	}
	leases := &whiteboardApplyTickets{
		whiteboardTickets: whiteboardTickets{root: root},
		load:              func() *ownershipView { return s.whiteboardLeaseView(root) },
	}
	warning := wswhiteboard.WaitingReadyUnstartedWarning(out.WaitingReady, leases)
	if warning == "" {
		return
	}
	switch n := len(out.StructuralWarnings); {
	case out.Info == "":
		out.Info = warning
	case n > 0 && strings.HasSuffix(out.Info, out.StructuralWarnings[n-1]):
		out.Info += "\n" + warning
	default:
		out.Info += " " + warning
	}
	out.StructuralWarnings = append(out.StructuralWarnings, warning)
}
