package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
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
	return len(req.Chips)+len(req.Topics)+len(req.Mentions)+len(req.CloseRequests)+len(req.StagedActions) != 0
}

// directLead reports an explicit steer or Lead handoff: the user already
// chose the Lead, so the pre-router never sees the send.
func (req messageRequest) directLead() bool {
	return req.Steer || req.DirectLead || req.RouterCardID != ""
}

// Every other normal send is a candidate, attachments and pasted markup
// included. Only mechanical invariants remain: commands (including a
// leading / or ! the harness or composer runs) and a direct Lead choice.
// Voice input is eligible like typed text: the voice wrapper is
// synthesized later by Entry.Text().
// A staged action must reach the Lead, so it is no candidate either. It is not
// a directLead choice: a send to a busy Lead stays held, never a steer.
func (req messageRequest) routeCandidate() bool {
	if req.Command != "" || req.Args != "" || len(req.StagedActions) != 0 || req.directLead() {
		return false
	}
	text := strings.TrimSpace(req.Text)
	return !strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "!")
}

func (req messageRequest) entry(operator bool) wsinbox.Entry {
	return wsinbox.Entry{
		Operator: operator, User: true, Parts: []string{req.Text}, Chips: req.Chips,
		Topics: req.Topics, Mentions: req.Mentions, CloseRequests: req.CloseRequests,
		StagedActions: req.StagedActions,
		Picks:         req.Picks, Consoles: req.Consoles, UTCOffsetMinutes: req.UTCOffsetMinutes,
		WhiteboardFirst: req.WhiteboardFirst, VoiceInput: req.VoiceInput, Steer: req.Steer,
	}
}

type pageMessageRoute struct {
	staged *wsinbox.StagedMessage
	// files is the candidate's staged attachments, pinned until settled.
	files  *messageFiles
	target PageRoute
	routed bool
	// diag marks a trusted local, non-cross-site, opted-in send whose
	// HTTP-layer skips may be recorded at commit time.
	diag bool
	// handoff is a direct Lead handoff's resolved card, formatted at send.
	handoff *routerHandoff
}

// handleMessage serves POST /s/<reply-id>/message. A trusted local,
// opted-in candidate is staged and classified before PageInput, without
// holding d.inboxMu across classification.
func (d *Daemon) handleMessage(w http.ResponseWriter, r *http.Request, s Session, replyID, dir string, raw []byte, now time.Time) {
	req, code, msg := decodeMessage(raw)
	if code != 0 {
		http.Error(w, msg, code)
		return
	}
	local := localViewer(r)
	host, page := d.agents.(AgentPageInputHost)
	candidate := &pageMessageRoute{diag: local && r.Header.Get("X-WS-Router") == "1" && !crossSiteFetch(r)}
	defer d.releaseStaged(candidate)
	if req.RouterCardID != "" {
		candidate.handoff = d.resolveRouterHandoff(r, replyID, string(req.RouterCardID))
	}
	if candidate.diag {
		if status, answer := d.classifyMessage(r.Context(), s, replyID, dir, &req, page, now, candidate); status != 0 {
			http.Error(w, fmt.Sprint(answer), status)
			return
		}
	}
	var status int
	var answer any
	write := func() bool {
		status, answer = d.writeMessage(dir, replyID, req, local, now, candidate)
		return status == http.StatusOK && !candidate.routed
	}
	if page && (s.Hosted || s.Agent) {
		if err := host.PageInput(replyID, write); err != nil {
			if errors.Is(err, wsconfig.ErrDisabledHarness) {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		write()
	}
	if candidate.routed {
		// Ownership passed under PageInput. Start after all locks, even
		// if the browser disconnected. Replay answers without waking Lead.
		if candidate.staged.Journaled() {
			d.scheduleAnswerReplay(s.Registration)
		}
		candidate.target.Start()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, status, answer)
		return
	}
	if status == http.StatusOK {
		d.scheduleAnswerReplay(s.Registration)
	}
	d.inboxAnswered(w, s, status, answer)
}

// classifyMessage stages and classifies a router candidate, recording why
// any other opted-in send skipped the router. A nonzero status answers the
// request after a failed stage.
func (d *Daemon) classifyMessage(ctx context.Context, s Session, replyID, dir string, req *messageRequest, page bool, now time.Time, candidate *pageMessageRoute) (int, any) {
	router, routable := d.agents.(PageRouterHost)
	switch {
	case !page:
		d.recordRouterHTTPSkip(replyID, "http_page_unavailable")
	case !routerSession(s):
		d.recordRouterHTTPSkip(replyID, "http_session_ineligible")
	case !routable:
		d.recordRouterHTTPSkip(replyID, "http_router_unavailable")
	case !req.routeCandidate():
		d.recordRouterHTTPSkip(replyID, "http_input_ineligible")
	default:
		if status, answer := d.stageRouterCandidate(dir, replyID, req, true, now, candidate); status != 0 {
			d.recordRouterHTTPSkip(replyID, "http_stage_failed")
			return status, answer
		}
		candidate.target = router.ClassifyPageInput(ctx, replyID, candidate.staged.Entry())
	}
	return 0, nil
}

// Called under PageInput, inboxMu and any applicable board incarnation lock.
// A Lead verdict publishes with its commit-time steer decision; board input
// otherwise requires explicit admission even when it has no answers.
func (d *Daemon) commitPageMessage(dir, replyID string, req messageRequest, candidate *pageMessageRoute, now time.Time) (int, any) {
	if len(req.StagedActions) != 0 {
		candidate.target = nil // no verdict may route or steer a staged action
	}
	canSteer := d.canSteerInbox(replyID)
	steer := req.Steer && canSteer
	commit := candidate.staged.Commit
	var admit func(wsinbox.Record) bool
	open := candidate.target != nil && d.routerSessionOpen(replyID)
	if candidate.target != nil && !open && candidate.diag {
		d.recordRouterHTTPSkip(replyID, "http_session_closed")
	}
	if lead, ok := candidate.target.(LeadPageRoute); ok {
		steer = lead.SteerAtCommit(canSteer && open)
		commit = func(dir string, _ bool, _ func(wsinbox.Record) bool) (string, bool, error) {
			return candidate.staged.CommitLead(dir, steer)
		}
	} else if open {
		if candidate.staged.Journaled() || req.boardLinks() || strings.Contains(strings.ToLower(req.Text), "<wb:") {
			if board, ok := candidate.target.(BoardPageRoute); ok {
				commit, admit = candidate.staged.CommitBoard, board.AdmitBoard
			} else if candidate.diag {
				d.recordRouterHTTPSkip(replyID, "http_board_unsupported")
			}
		} else {
			admit = candidate.target.Admit
		}
	}
	id, routed, err := commit(dir, steer, admit)
	d.settleAttachments(candidate.files, err == nil, routed, now)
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
	return http.StatusOK, messageAck(id, steer, req)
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
