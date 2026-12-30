package wsdashboard

import (
	"encoding/json"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// cardOpenStream is one session page stream's side of the card opens. A nil
// one, of a stream that cannot show them, does nothing.
type cardOpenStream struct {
	d       *Daemon
	replyID string
	// pageID is the asset ID the page runs.
	pageID string
	owner  bool
	sub    *cardOpenSub
	// ended marks a page told of other assets: it stays skewed until it
	// reloads, even when its own assets come back.
	ended bool
}

// newCardOpenStream returns nil unless r is a whole session page that shows
// cards to a user: a filtered stream has no card surface, a plain GET is a
// liveness probe, and a screenshot render would swallow the queue unseen.
func (d *Daemon) newCardOpenStream(r *http.Request, replyID string, only regionFilter) *cardOpenStream {
	query := r.URL.Query()
	pageID := query.Get(cardOpenAssetsQuery)
	if !wsUpgrade(r) || replyID == "" || only != nil || pageID == "" || screenshotRenderStream(r) {
		return nil
	}
	if query.Has(cardOpenBootQuery) && query.Get(cardOpenBootQuery) != d.bootID {
		return nil
	}
	return &cardOpenStream{d: d, replyID: replyID, pageID: pageID, owner: d.outsideOwner(r)}
}

// screenshotRenderStream reports a stream of a headless screenshot page by its
// header or cookie. isScreenshotRenderOnly never accepts an upgrade, so it
// cannot tell here; a user's browser is never given the cookie.
func screenshotRenderStream(r *http.Request) bool {
	_, err := r.Cookie(daemonScreenshotCookieName)
	return err == nil || r.Header.Get(screenshotRenderHeader) != ""
}

func (s *cardOpenStream) wake() <-chan struct{} {
	if s == nil || s.sub == nil {
		return nil
	}
	return s.sub.wake
}

// assets follows an assets event the stream just sent: the page subscribes, or
// stays subscribed, only while id is its own. It then sends what waits, and
// reports false when the connection failed.
func (s *cardOpenStream) assets(sink streamSink, snap *wsdevassets.Snapshot, id string) bool {
	if s == nil || s.ended {
		return true
	}
	if id != s.pageID {
		s.ended = true
		s.close()
		return true
	}
	var drops []cardOpenDiscard
	if s.sub == nil {
		s.sub, drops = s.d.cardOpens.attach(s.replyID, snap, s.owner)
	} else {
		drops = s.d.cardOpens.refresh(s.sub, snap)
	}
	s.d.logCardOpenDiscards(drops)
	return s.send(sink)
}

// send writes the waiting requests, each checked again first. A request leaves
// the mailbox only after its write, so close queues a failed one again.
func (s *cardOpenStream) send(sink streamSink) bool {
	hub := &s.d.cardOpens
	for {
		item, drops := hub.next(s.sub)
		s.d.logCardOpenDiscards(drops)
		if item == nil {
			return true
		}
		if item.outside != nil && !s.sub.owner {
			// Confirmation delivery never grants a shared stream access.
			hub.wrote(s.sub, item)
			continue
		}
		if err := s.d.recheckCardOpen(s.replyID, item); err != nil {
			s.d.logCardOpenDiscards(hub.reject(s.sub, item, "failed recheck: "+err.Error()))
			continue
		}
		if !s.sub.live() {
			// The stream's asset wake decides whether this page goes on.
			hub.postpone(s.sub)
			return true
		}
		payload := cardOpenPayload{RequestID: item.id, Kind: item.kind, Line: item.line, Focus: item.focus}
		if item.kind == CardOpenExplorer {
			payload.Dir = &item.path
		} else {
			payload.Path = item.path
		}
		var data []byte
		if item.outside != nil {
			data, _ = json.Marshal(struct {
				RequestID string `json:"request_id"`
				Kind      string `json:"kind"`
				Focus     bool   `json:"focus"`
			}{item.id, "confirm", item.focus})
		} else {
			data, _ = json.Marshal(payload)
		}
		if sink.event(cardOpenEvent, data) != nil || sink.flush() != nil {
			return false
		}
		hub.wrote(s.sub, item)
	}
}

func (s *cardOpenStream) close() {
	if s == nil || s.sub == nil {
		return
	}
	s.d.logCardOpenDiscards(s.d.cardOpens.detach(s.sub))
	s.sub = nil
}
