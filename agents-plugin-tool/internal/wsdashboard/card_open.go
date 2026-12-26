package wsdashboard

import (
	"context"
	"errors"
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
	// session root), relative to the session root or absolute inside it.
	Path string
	// Line is a positive preview line, 0 for none.
	Line  int
	Focus bool
}

// CardOpenResult reports an accepted request. Path is the canonical relative
// path the page receives.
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

var errCardOpenUnavailable = errors.New("opening dashboard cards is unavailable on this daemon")

// OpenSessionCard checks req and hands it to the session's live pages, or
// queues it for the next one.
func (d *Daemon) OpenSessionCard(ctx context.Context, req CardOpenRequest) (CardOpenResult, error) {
	return CardOpenResult{}, errCardOpenUnavailable
}
