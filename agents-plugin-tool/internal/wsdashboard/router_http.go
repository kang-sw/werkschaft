package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func routerSession(s Session) bool {
	return s.Hosted && !s.Agent && !s.Unlisted && s.ParentReplyID == "" && s.EndedAt == ""
}

func (d *Daemon) routerSessionOpen(replyID string) bool {
	if d.index == nil || !ValidReplyID(replyID) {
		return false
	}
	s, found := d.index.PeekSession(replyID)
	return found && routerSession(s)
}

// recordRouterHTTPSkip forwards one fixed HTTP-layer skip reason to the
// optional diagnostics host. Callers gate it to trusted local, non-cross-site,
// opted-in sends; a host without the interface silently drops the record,
// matching the ordinary delivery fallback.
func (d *Daemon) recordRouterHTTPSkip(replyID, reason string) {
	if host, ok := d.agents.(routerDiagnosticsHost); ok {
		host.RecordRouterHTTPSkip(replyID, reason)
	}
}

func (req messageRequest) boardLinks() bool {
	return len(req.Chips)+len(req.Topics)+len(req.Mentions)+len(req.CloseRequests) != 0
}

// Commands (including those expanded to text), web and file input stay
// on their existing paths. Voice input is eligible like typed text: the
// voice wrapper is synthesized later by Entry.Text(), so raw markup in
// Text still bypasses. Never resolve a reference for inference.
func (req messageRequest) routeCandidate() bool {
	if req.Command != "" || req.Args != "" ||
		req.attachmentCount() != 0 || len(req.RefNums)+len(req.Picks)+len(req.Consoles) != 0 {
		return false
	}
	text := strings.TrimSpace(req.Text)
	return !strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "!") &&
		!strings.Contains(text, "<textref") && !strings.Contains(text, "<textfile") &&
		!strings.Contains(text, `<file id="#`) && !strings.Contains(text, "<ws:") && !strings.Contains(text, "<ws-")
}

func (req messageRequest) entry(operator bool) wsinbox.Entry {
	return wsinbox.Entry{
		Operator: operator, User: true, Parts: []string{req.Text}, Chips: req.Chips,
		Topics: req.Topics, Mentions: req.Mentions, CloseRequests: req.CloseRequests,
		Picks: req.Picks, Consoles: req.Consoles, UTCOffsetMinutes: req.UTCOffsetMinutes,
		WhiteboardFirst: req.WhiteboardFirst, VoiceInput: req.VoiceInput, Steer: req.Steer,
	}
}

type pageMessageRoute struct {
	staged *wsinbox.StagedMessage
	target PageRoute
	routed bool
	// diag marks a trusted local, non-cross-site, opted-in send whose
	// HTTP-layer skips may be recorded at commit time.
	diag bool
}

// Called under PageInput, inboxMu and any applicable board incarnation lock.
// Board input requires explicit admission even when it has no answers.
func (d *Daemon) commitPageMessage(dir, replyID string, req messageRequest, candidate *pageMessageRoute) (int, any) {
	steer := req.Steer && d.canSteerInbox(replyID)
	commit := candidate.staged.Commit
	var admit func(wsinbox.Record) bool
	if candidate.target != nil {
		if d.routerSessionOpen(replyID) {
			if candidate.staged.Journaled() || req.boardLinks() || strings.Contains(strings.ToLower(req.Text), "<wb:") {
				if board, ok := candidate.target.(BoardPageRoute); ok {
					commit, admit = candidate.staged.CommitBoard, board.AdmitBoard
				} else if candidate.diag {
					d.recordRouterHTTPSkip(replyID, "http_board_unsupported")
				}
			} else {
				admit = candidate.target.Admit
			}
		} else if candidate.diag {
			d.recordRouterHTTPSkip(replyID, "http_session_closed")
		}
	}
	id, routed, err := commit(dir, steer, admit)
	if err != nil {
		if candidate.diag {
			d.recordRouterHTTPSkip(replyID, "http_commit_failed")
		}
		return d.messageSendError(err)
	}
	if routed {
		candidate.routed = true
		return http.StatusOK, map[string]any{"id": id, "routed": true}
	}
	return http.StatusOK, map[string]any{"id": id, "merged": false, "textFiles": 0, "files": 0, "steered": steer}
}

// Router history is private to a local browser viewing the named hosted
// Lead. The runner checks the open generation and card together on mutation.
func (d *Daemon) handleRouter(w http.ResponseWriter, r *http.Request, replyID string) {
	local, own := TrustedWrite(r)
	host, supported := d.agents.(RouterHistoryHost)
	if !local || !supported || !d.routerSessionOpen(replyID) {
		http.NotFound(w, r)
		return
	}
	write := r.Method == http.MethodPost
	if crossSiteFetch(r) || (!own && (write || r.Header.Get("Origin") != "")) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if write {
		var req struct {
			Generation string `json:"generation"`
			ID         string `json:"id"`
			Dismissed  *bool  `json:"dismissed"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF ||
			req.Generation == "" || req.ID == "" || req.Dismissed == nil {
			http.Error(w, "malformed router update", http.StatusBadRequest)
			return
		}
		if !host.SetRouterDismissed(replyID, req.Generation, req.ID, *req.Dismissed) {
			http.Error(w, "router history changed", http.StatusConflict)
			return
		}
		d.RouterChanged(replyID)
	} else if !readMethod(w, r) {
		return
	}
	snapshot := host.RouterHistory(replyID)
	if snapshot.Generation == "" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}
