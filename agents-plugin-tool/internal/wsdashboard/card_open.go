package wsdashboard

import (
	"context"
	"errors"
	"fmt"
)

// Agent card opens (session.open_card): a hosted lead asks its own session page
// to show a file preview or a directory explorer card.
//
// The cards render under the local owner's file policy, which skips the
// credential-location denial, so the server is the only guard on an
// agent-supplied path. Every path passes the strict checks before a request is
// published or queued, and again right before it is written to a page: the file
// system can change while a request waits. The page receives only the canonical
// slash-separated path relative to the session root, never an absolute path,
// because LAN viewers may hold a session stream too.

// CardOpenKind names a card a session page can open for its agent.
type CardOpenKind string

const (
	CardOpenPreview  CardOpenKind = "preview"
	CardOpenExplorer CardOpenKind = "explorer"
)

// CardOpenStatus is the outcome of an accepted request. Delivered means handed
// to at least one live page stream, not that the card rendered.
type CardOpenStatus string

const (
	CardOpenDelivered CardOpenStatus = "delivered"
	CardOpenQueued    CardOpenStatus = "queued"
	// CardOpenPendingConfirmation exposes no path until the local owner approves.
	CardOpenPendingConfirmation CardOpenStatus = "pending_user_confirmation"
)

// cardOpenEvent is the session stream's event name; its data is a
// cardOpenPayload.
const cardOpenEvent = "card-open"

// Session streams opt in to card opens with cardOpenAssetsQuery, the page's
// asset ID (its data-assets value). A page that already knows a daemon boot ID
// adds cardOpenBootQuery, so a page about to reload after a daemon restart
// never takes a request.
const (
	cardOpenAssetsQuery = "cardopen"
	cardOpenBootQuery   = "cardboot"
)

// CardOpenRequest is one agent request. ReplyID is the caller's trusted
// conversation binding, never an agent-supplied value.
type CardOpenRequest struct {
	ReplyID string
	Kind    CardOpenKind
	// Path is the preview's file or the explorer's directory ("" is the
	// session root), relative to the session root or absolute. Outside
	// targets require owner confirmation.
	Path string
	// Line is a positive preview line, 0 for none.
	Line  int
	Focus bool
}

// CardOpenResult reports an accepted request. Path is the canonical relative
// path the page receives, or empty while owner confirmation is pending.
type CardOpenResult struct {
	Status            CardOpenStatus
	RequestID         string
	Kind              CardOpenKind
	Path              string
	ActiveSubscribers int
}

// cardOpenPayload is a card-open event's data. A preview carries path, an
// explorer dir; focus is always present.
type cardOpenPayload struct {
	RequestID string       `json:"request_id"`
	Kind      CardOpenKind `json:"kind"`
	Path      string       `json:"path,omitempty"`
	Dir       *string      `json:"dir,omitempty"`
	Line      int          `json:"line,omitempty"`
	Focus     bool         `json:"focus"`
}

var (
	errCardOpenUnavailable = errors.New("opening dashboard cards is unavailable on this daemon")
	errCardOpenNotLead     = errors.New("only an open top-level hosted lead session can open dashboard cards")
	errCardOpenNoRoot      = errors.New("this session has no readable project root")
	errCardOpenKind        = errors.New("kind must be preview or explorer")
	errCardOpenNoPath      = errors.New("path is required for kind preview")
	errCardOpenLine        = errors.New("line must be a positive number and applies only to kind preview")
	errCardOpenMoved       = errors.New("path now resolves elsewhere")
)

// OpenSessionCard checks req and hands it to the session's live pages, or
// queues it for the next one.
func (d *Daemon) OpenSessionCard(ctx context.Context, req CardOpenRequest) (CardOpenResult, error) {
	if d == nil || d.index == nil || d.agents == nil {
		return CardOpenResult{}, errCardOpenUnavailable
	}
	switch {
	case req.Kind != CardOpenPreview && req.Kind != CardOpenExplorer:
		return CardOpenResult{}, errCardOpenKind
	case req.Kind == CardOpenPreview && req.Path == "":
		return CardOpenResult{}, errCardOpenNoPath
	case req.Line < 0 || (req.Line > 0 && req.Kind != CardOpenPreview):
		return CardOpenResult{}, errCardOpenLine
	}
	for {
		if err := ctx.Err(); err != nil {
			return CardOpenResult{}, err
		}
		// A session that closes between the check and the publish makes
		// publish refuse, so nothing outlives the close in its queue.
		closes := d.cardOpens.closeCount()
		path, err := d.checkCardOpen(req.ReplyID, req.Kind, req.Path)
		var outside *cardOpenOutside
		if errors.Is(err, errCardPathOutside) {
			root, rootErr := d.cardOpenRoot(req.ReplyID)
			if rootErr != nil {
				return CardOpenResult{}, rootErr
			}
			resolved, outsideErr := cardOpenOutsideTarget(root, req.Kind, req.Path)
			if outsideErr == nil {
				path, err = resolved, nil
				outside = &cardOpenOutside{replyID: req.ReplyID, root: root, original: req.Path}
			}
			// Keep the strict path-free outside refusal for invalid targets.
		}
		if err != nil {
			return CardOpenResult{}, err
		}
		item := &cardOpenItem{kind: req.Kind, path: path, line: req.Line, focus: req.Focus, outside: outside}
		live, drops, ok := d.cardOpens.publish(req.ReplyID, d.bootID[:min(12, len(d.bootID))], closes, item)
		if !ok {
			continue
		}
		d.logCardOpenDiscards(drops)
		status := CardOpenQueued
		if live > 0 {
			status = CardOpenDelivered
		}
		if outside != nil {
			status, path = CardOpenPendingConfirmation, ""
		}
		return CardOpenResult{Status: status, RequestID: item.id, Kind: req.Kind, Path: path, ActiveSubscribers: live}, nil
	}
}

// checkCardOpen checks the session's authority and path and returns the
// canonical path. The root is the one the page uses when a card names none.
func (d *Daemon) checkCardOpen(replyID string, kind CardOpenKind, path string) (string, error) {
	root, err := d.cardOpenRoot(replyID)
	if err != nil {
		return "", err
	}
	return cardOpenTarget(root, kind, path)
}

func (d *Daemon) cardOpenRoot(replyID string) (string, error) {
	rec, ok := d.agentRecord(replyID)
	if !ok || !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.CompanionRole != "" || d.isMiniSession(replyID) {
		return "", errCardOpenNotLead
	}
	s, ok := d.index.Session(replyID)
	if !ok || s.Project == "" {
		return "", errCardOpenNoRoot
	}
	return s.Project, nil
}

// recheckCardOpen checks a waiting request again: the session can close or
// move to a terminal and the file system change meanwhile. A path that now resolves elsewhere is not the
// one the agent asked for.
func (d *Daemon) recheckCardOpen(replyID string, item *cardOpenItem) error {
	if item.outside != nil {
		return d.recheckCardOpenOutside(replyID, item)
	}
	path, err := d.checkCardOpen(replyID, item.kind, item.path)
	if err == nil && path != item.path {
		err = errCardOpenMoved
	}
	return err
}

// CardOpenLeadClosed discards a closed lead's waiting requests. It can run on
// the agent runner's loop, so it never calls the runner.
func (d *Daemon) CardOpenLeadClosed(replyID string) {
	d.logCardOpenDiscards(d.cardOpens.clear(replyID))
}

func (d *Daemon) logCardOpenDiscards(drops []cardOpenDiscard) {
	for _, drop := range drops {
		if d.log != nil {
			fmt.Fprintf(d.log, "dashboard: card open %s discarded: %s\n", drop.id, drop.reason)
		}
	}
}
