package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

// The explorer's native drag-out (the desktop shell, desktop/src/drag.rs):
// dragging rows out of the file browser into Finder, Windows Explorer, Slack
// or any other native drop target. The shell starts an OS drag session over
// real host paths, so those paths must come from the daemon and from nowhere
// else. Two routes make that so:
//
//   - POST /s/<reply-id>/fs/drag-prepare {"paths": [...][, "root": <abs>]} is
//     the page's call. It runs the clipboard route's whole gate once for every
//     path (hostFileTargets, fs_clipboard_route.go: localViewer, sameOrigin,
//     crossSiteFetch, containment in the browsing root lexically and through
//     every symlink, the request's sensitive-path denylist (fileViewer) as
//     written and as resolved,
//     files and folders only). It answers {"ticket": <32 hex>, "count": n} and
//     keeps the validated request under that ticket. It answers no path.
//   - POST /s/<reply-id>/fs/drag-redeem {"ticket": ...} is the shell's call,
//     made with the browser credential, the daemon's own Origin and the
//     endpoint bearer, from a ticket the page passed over the shell's
//     pinned-origin bridge. It checks the request-level parts (local peer, own
//     Origin, the bearer), spends the ticket (single use, fsDragTicketTTL, at
//     most fsDragTicketMax held), runs the path checks again as they stand now,
//     and answers {"paths": [...]} only when the result is still what prepare
//     saw.
//
// The bearer is what keeps the resolved host paths from the page. The page's
// scripts hold the browser cookie and the daemon's Origin like the shell does,
// but the endpoint file's token (the credential /shutdown and /shutdown/all
// take) is readable only by the same OS user's processes, and the page never
// has it. The bearer is checked before the ticket is looked at, so a page
// script that guesses or replays a ticket neither learns a path nor spends it.
//
// The page therefore never names a path to the native API and never reads one
// back: a script in the page can only ask for a drag of entries the clipboard
// route would have copied, and a changed entry (a link swapped in after
// prepare) refuses the redeem. The shell hands the OS exactly the resolved
// paths the daemon answered.

const (
	// fsDragTicketTTL is how long a prepared drag waits to be redeemed.
	fsDragTicketTTL = 30 * time.Second
	// fsDragTicketMax bounds the prepared drags the daemon holds.
	fsDragTicketMax = 32
	// fsDragRedeemBodyLimit bounds the redeem body: one 32-character ticket.
	fsDragRedeemBodyLimit = 1 << 10
)

// dragTickets holds the prepared drags. The zero value is ready.
type dragTickets struct {
	mu      sync.Mutex
	pending map[string]dragTicket
}

type dragTicket struct {
	targets fileTargets
	expires time.Time
}

// issue keeps t and returns its ticket; the oldest tickets go first when the
// store is full.
func (s *dragTickets) issue(now time.Time, t fileTargets) (string, bool) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false
	}
	id := hex.EncodeToString(raw[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]dragTicket)
	}
	for k, v := range s.pending {
		if !now.Before(v.expires) {
			delete(s.pending, k)
		}
	}
	for len(s.pending) >= fsDragTicketMax {
		oldest, first := "", time.Time{}
		for k, v := range s.pending {
			if oldest == "" || v.expires.Before(first) {
				oldest, first = k, v.expires
			}
		}
		delete(s.pending, oldest)
	}
	s.pending[id] = dragTicket{targets: t, expires: now.Add(fsDragTicketTTL)}
	return id, true
}

// take spends id: a second take, or one after the ticket expired, finds none.
func (s *dragTickets) take(now time.Time, id string) (fileTargets, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.pending[id]
	delete(s.pending, id)
	if !ok || !now.Before(t.expires) {
		return fileTargets{}, false
	}
	return t.targets, true
}

func (d *Daemon) dragNow() time.Time {
	if d.fsNow != nil {
		return d.fsNow()
	}
	return time.Now()
}

// handleFSDragPrepare serves the page's call of one session.
func (d *Daemon) handleFSDragPrepare(w http.ResponseWriter, r *http.Request, replyID string) {
	t, ok := d.hostFileTargets(w, r, replyID)
	if !ok {
		return
	}
	id, ok := d.dragTickets.issue(d.dragNow(), t)
	if !ok {
		http.Error(w, "no ticket could be made", http.StatusInternalServerError)
		return
	}
	writeFSJSON(w, false, map[string]any{"ticket": id, "count": len(t.real)})
}

// handleFSDragRedeem serves the shell's call, and only the shell's: it takes
// the endpoint bearer (endpointBearer, as /shutdown does). A ticket is not tied to the
// session path it is redeemed under: it is 128 random bits, and what it
// carries was validated for the session that prepared it.
func (d *Daemon) handleFSDragRedeem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !sameOrigin(r) || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	// Shell-only: before the body is read or any ticket is spent.
	if !d.endpointBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, fsDragRedeemBodyLimit)).Decode(&req); err != nil || len(req.Ticket) != 32 {
		http.Error(w, "malformed request", http.StatusBadRequest)
		return
	}
	t, ok := d.dragTickets.take(d.dragNow(), req.Ticket)
	if !ok {
		http.Error(w, "unknown or expired ticket", http.StatusNotFound)
		return
	}
	real, ok := clipboardTargets(d.fileViewer(r).newDenySet(), t.root, t.req)
	if !ok || !slices.Equal(real, t.real) {
		http.Error(w, "the entries changed since the drag was prepared", http.StatusConflict)
		return
	}
	writeFSJSON(w, false, map[string][]string{"paths": real})
}
