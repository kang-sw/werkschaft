package wsdashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The browser write routes: POST /s/<reply-id>/message holds a message the
// user sent from the composer in the session's board-answer inbox, each send
// its own held message, and POST /s/<reply-id>/cancel takes a held message
// back. POST /s/<reply-id>/steer promotes a held message to steering, at the
// end of the steer queue: the adapter injects it at the session's next tool
// boundary instead of at the turn end. POST /s/<reply-id>/interrupt asks the adapter
// to stop the session's running turn: in one step under d.inboxMu it takes
// back every held message, steered or not, and writes an interrupt entry
// (wsinbox.Interrupt), answering the taken messages in queue order (steered
// first, then the rest, oldest first), each as a cancel answers one, so the page puts them back in its composer; its body is
// ignored. The inbox is the daemon's one write target; the
// session's host adapter drains it and injects the message as the user's own.
// The routes are offered only for a session with a live host adapter, require
// an Origin equal to the daemon's own (which stops cross-site form posts),
// and send no CORS headers.
//
// A message may attach images: new ones as base64 data, and ones a cancel
// returned to the composer as references to their already written files.
// Each carries the number the composer's text names it by ("[Image #N]").
// The route writes the new ones into the inbox's attachments directory in the
// same request that holds the message, and the held entry lists their
// absolute paths and numbers; the session receives each as an
// "Image #N: <path>" line it opens with its own read tool. Every send is its
// own held entry (wsinbox.Send never merges), so an entry's numbers are the
// ones its send's text names. A steer rewrites the entry whole, so a steered
// entry keeps its image paths and numbers.
//
// A message may instead be a slash command the composer picked: the body's
// command and args fields, never text the daemon parses. It is held as its
// own command entry (wsinbox.Command), which a steer turns into steered text
// holding its typed line for the agent to act on, and is offered
// only for a session whose adapter reports a command
// list in its snapshot, so an adapter that cannot run one never drains one.
// A cancel or interrupt answers a command entry with its command, so the
// page puts it back as a command selection.

const (
	// inboxBodyLimit bounds a write route's request body, and a message's
	// body when it has no attachments.
	inboxBodyLimit = 256 << 10
	// maxImageBytes bounds any one decoded attachment.
	maxImageBytes = 10 << 20
	// attachmentSweepAge is how old an attachment no entry lists must be
	// before a message write sweeps it (wsinbox.SweepAttachments).
	attachmentSweepAge = 24 * time.Hour
	// webBodyAllowance is what a message with picks or console errors may
	// add to inboxBodyLimit. Those elements are capped by wsinbox, not by the
	// text limit: at every cap they hold about 720 KB (50 picks of 2 KiB url
	// + 512 B selector + 1 KiB text, 10 console blocks of 2 KiB url + 50
	// lines of 1 KiB), and JSON escaping at most doubles quote-heavy text.
	webBodyAllowance = 2 << 20
)

// messageBodyLimit covers all eight shared slots at the base64-encoded
// per-file cap, plus the text-only limit and web allowance.
var messageBodyLimit = inboxBodyLimit + webBodyAllowance + wsinbox.MaxImages*base64.StdEncoding.EncodedLen(maxImageBytes)

// messageRequest is the message route's body. Unknown fields are ignored.
type messageRequest struct {
	// nil preserves older pages' send behavior; an empty string names a
	// board that has never been loaded.
	BoardIncarnation *string             `json:"boardIncarnation"`
	UTCOffsetMinutes *int                `json:"utcOffsetMinutes,omitempty"`
	Text             string              `json:"text"`
	Chips            []wsinbox.Chip      `json:"chips"`
	Topics           []wsinbox.TopicNote `json:"topics"`
	// Mentions are the board text the user selected and added, in order.
	Mentions      []wsinbox.Mention      `json:"mentions"`
	CloseRequests []wsinbox.CloseRequest `json:"closeRequests"`
	// StagedActions are board changes that commit when the message is
	// delivered. They need BoardIncarnation, which decodeMessage stamps on
	// each one. T0: old daemons ignore them.
	StagedActions []wsinbox.StagedAction `json:"stagedActions,omitempty"`
	// Picks are the page elements picked in a web card, and Consoles the
	// console errors attached from one, in order.
	Picks    []wsinbox.Pick    `json:"picks"`
	Consoles []wsinbox.Console `json:"consoles"`
	// Images are new images; Refs name files a cancel returned, inside this
	// session's attachments directory, and RefNums, when present, holds each
	// ref's image number in order.
	Images  []imageUpload `json:"images"`
	Refs    []string      `json:"refs"`
	RefNums []int         `json:"refNums"`
	// All uploads and references share the same per-message count cap.
	TextFiles    []fileUpload `json:"textFiles"`
	TextFileRefs []fileRef    `json:"textFileRefs"`
	Files        []fileUpload `json:"files"`
	FileRefs     []fileRef    `json:"fileRefs"`
	// Command, when set, makes the message a slash command: its name
	// without the slash, and Args everything after it. It carries nothing
	// else.
	Command string `json:"command"`
	Args    string `json:"args"`
	// WhiteboardFirst is decoded for T0 compatibility with older pages; it no
	// longer changes lead mode. Older daemons ignore the field, and the runner
	// does not use it to append a directive.
	WhiteboardFirst bool `json:"whiteboard_first,omitempty"`
	VoiceInput      bool `json:"voiceInput,omitempty"`
	// Steer sends the message immediately as a steering entry in a single round
	// trip, avoiding a separate held-then-steer rewrite. T0: old daemons ignore it.
	// An explicit steer always goes straight to the Lead.
	Steer bool `json:"steer,omitempty"`
	// RouterCardID names an Explore card of this Lead's router history to
	// hand off (router_handoff.go); DirectLead skips the pre-router without
	// one. Either goes straight to the Lead. T0: old daemons ignore both.
	RouterCardID routerCardID `json:"router_card_id"`
	DirectLead   bool         `json:"direct_lead,omitempty"`
}

// sessionInbox is the absolute inbox directory of the session replyID in
// the state directory dir. It is absolute because an entry lists its images
// by absolute path, which the page then matches against it.
func sessionInbox(dir, replyID string) string {
	inbox := wsinbox.Dir(SessionDir(dir, replyID))
	if abs, err := filepath.Abs(inbox); err == nil {
		return abs
	}
	return inbox
}

// cancelRequest is the cancel and steer routes' body: the held message's id.
type cancelRequest struct {
	ID               string  `json:"id"`
	BoardIncarnation *string `json:"boardIncarnation"`
}

// sameOrigin reports whether r carries an Origin equal to the daemon's own
// origin as the request addressed it: http and the request's Host. A missing
// or opaque ("null") Origin is not the daemon's.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// inboxSession runs the write routes' shared checks on a request for the
// session replyID: a POST, the daemon's own Origin, a known session, and a
// live host adapter. On a refusal it has answered the request and ok is
// false.
func (d *Daemon) inboxSession(w http.ResponseWriter, r *http.Request, replyID string, now time.Time) (s Session, ok bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return s, false
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return s, false
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return s, false
	}
	if s, ok = d.index.Session(replyID); !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return s, false
	}
	// Admission must read current authority, not the presentation TTL. The
	// overlay-free read also skips retained history, which no write needs.
	if !d.pages().adapterPresent(replyID, now) {
		http.Error(w, "this session has no live host adapter: copy the answers into its terminal instead", http.StatusConflict)
		return s, false
	}
	return s, true
}

// inboxAnswered answers a write route with its inbox write's outcome, and
// on success runs the post-write wakes (inboxChanged).
func (d *Daemon) inboxAnswered(w http.ResponseWriter, s Session, status int, answer any) {
	if status == http.StatusOK {
		d.inboxChanged(s)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, status, answer)
		return
	}
	http.Error(w, fmt.Sprint(answer), status)
}

// inboxChanged follows a daemon write to session s's inbox (a write route's,
// or the answer check's nudge): it tells the index (a scheduled re-read the
// caller does not wait for), the session's streams, the hosted mailbox
// waits, and the agent runner (for a conversation it hosts) that the inbox
// changed.
func (d *Daemon) inboxChanged(s Session) {
	wsinbox.InvalidateNames(sessionInbox(d.dir, s.ReplyID))
	d.broker.wake(railListRepoKey)
	// A write can arrive before initial hydration, or with a Session captured
	// just before that hydration discovered its board. Preserve the full poke
	// for either case without doing store reads on the inbox notification path.
	full := s.HasBoard
	d.index.mu.Lock()
	if entry := d.index.sessions[s.ReplyID]; entry != nil {
		full = full || entry.pendingHydration || entry.session.HasBoard
	}
	d.index.mu.Unlock()
	if full {
		// Answer replay may also change board metadata asynchronously. Retain
		// the full board poke without coupling it to the replay worker's lock.
		d.index.Reread(s.ReplyID)
	} else {
		d.index.RereadLive(s.ReplyID, LiveInbox)
	}
	d.stats.WakeInbox.Add(1)
	d.broker.wake(inboxDep(s.ReplyID))
	if d.mailWake != nil {
		d.mailWake.Wake()
	}
	if (s.Agent || s.Hosted) && d.agents != nil {
		d.agents.InboxChanged(s.ReplyID)
	}
}

// handleInboxWrite serves the message, cancel, steer, and interrupt routes
// of one session.
func (d *Daemon) handleInboxWrite(w http.ResponseWriter, r *http.Request, replyID, route string) {
	now := time.Now()
	s, ok := d.inboxSession(w, r, replyID, now)
	if !ok {
		return
	}
	limit := inboxBodyLimit
	if route == "message" {
		limit = messageBodyLimit
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		http.Error(w, "request body unreadable", http.StatusBadRequest)
		return
	}
	if len(raw) > limit {
		status := http.StatusBadRequest
		if route == "message" {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, "request body too large", status)
		return
	}
	dir := sessionInbox(d.dir, replyID)
	if route == "message" {
		d.handleMessage(w, r, s, replyID, dir, raw, now)
		return
	}
	d.inboxMu.Lock()
	status, answer := d.inboxWrite(dir, replyID, route, raw, now)
	d.inboxMu.Unlock()
	if route == "steer-all" && status == http.StatusOK {
		if m, ok := answer.(map[string]any); ok && m["count"] == 0 {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, status, answer)
			return
		}
	}
	d.inboxAnswered(w, s, status, answer)
}

var errBoardReplaced = errors.New("board-replaced")

func (d *Daemon) lockBoardIncarnation(replyID string, token *string) (func(), bool) {
	if token == nil {
		return func() {}, true // legacy page, unchanged admission
	}
	if d.index == nil {
		return nil, false
	}
	session, found := d.index.Session(replyID)
	if !found {
		return nil, false
	}
	if session.Agent {
		return func() {}, true
	}
	// HasBoard is presentation state and may lag a rendered/replaced board.
	// Tagged board-bearing input must consult the live incarnation gate.
	source, supported := d.source.(BoardInputSource)
	if !supported {
		return nil, false
	}
	return source.LockBoardIncarnation(session.Registration, *token)
}

// steerIncarnation picks the token a steer of entries is admitted against, nil
// when it needs none. An action keeps the token its send stored: the steer
// must match it, so a page showing a newer board cannot move the action there,
// and a request without a token is checked against the stored one.
func steerIncarnation(token *string, entries ...wsinbox.Entry) (_ *string, consistent bool) {
	linked := false
	for _, e := range entries {
		linked = linked || len(e.Chips)+len(e.Topics)+len(e.Mentions)+len(e.CloseRequests)+len(e.StagedActions) != 0
		for _, a := range e.StagedActions {
			if token == nil {
				token = &a.Incarnation
			}
			if *token != a.Incarnation {
				return nil, false
			}
		}
	}
	if !linked {
		return nil, true
	}
	return token, true
}

// DashboardAnswerSource records a durable board revision after a successful
// dashboard answer send. items and topics are the board item IDs and topic
// names the send answered. Implementations must tolerate repeated inbox IDs.
type DashboardAnswerSource interface {
	RecordDashboardAnswer(reg Registration, id string, at time.Time, items, topics []string) error
}

// ErrDashboardAnswerIdentity marks a journal entry whose registered identity
// no longer exists or matches. Retrying cannot restore that identity.
var ErrDashboardAnswerIdentity = errors.New("dashboard answer: session identity unavailable")

// Board-lock timeouts are worth a few retries. Other failures cannot be
// repaired by replaying the same send; dropping a marker never drops the input.
func retryDashboardAnswer(err error, attempts int) bool {
	return attempts < 5 && (errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timed out locking whiteboard folder"))
}

// Replay is also kicked by the index on startup. Stable original IDs make a
// crash after the board write but before unlinking safe.
func (d *Daemon) scheduleAnswerReplay(reg Registration) {
	source, ok := d.source.(DashboardAnswerSource)
	if !ok {
		return
	}
	d.inboxMu.Lock()
	pending, known := d.answerPending[reg.ReplyID]
	if !known {
		// Discover recovery journals once, not on every session event.
		files, err := wsstate.ReadDir(filepath.Join(sessionInbox(d.dir, reg.ReplyID), "answer-pending"))
		pending = len(files) != 0 || (err != nil && !os.IsNotExist(err))
		if d.answerPending == nil {
			d.answerPending = make(map[string]bool)
		}
		d.answerPending[reg.ReplyID] = pending
	}
	d.inboxMu.Unlock()
	if !pending {
		return
	}
	if _, loaded := d.answerReplay.LoadOrStore(reg.ReplyID, struct{}{}); loaded {
		return
	}
	go func() {
		attempts := map[string]int{}
		for {
			d.inboxMu.Lock()
			err := wsinbox.ReplayAnswerJournal(sessionInbox(d.dir, reg.ReplyID), func(id string, entry wsinbox.Entry) error {
				// Replay owns the journal scan/unlink lock, never a board lock.
				d.inboxMu.Unlock()
				defer d.inboxMu.Lock()
				items, topics := answeredTargets(entry)
				err := source.RecordDashboardAnswer(reg, id, time.UnixMilli(entry.SentAt), items, topics)
				if err != nil {
					attempts[id]++
					if retryDashboardAnswer(err, attempts[id]) {
						return err
					}
					fmt.Fprintf(d.log, "dashboard: discard board answer %s after %d attempts: %v\n", id, attempts[id], err)
				}
				delete(attempts, id)
				return nil
			})
			if err == nil {
				// Delete under the send lock: a send either precedes this scan or
				// schedules a fresh one after the old loop is removed.
				// A send may have committed while the board lock was held.
				// Re-scan under inboxMu before declaring the journal empty.
				files, scanErr := wsstate.ReadDir(filepath.Join(sessionInbox(d.dir, reg.ReplyID), "answer-pending"))
				if len(files) != 0 || (scanErr != nil && !os.IsNotExist(scanErr)) {
					d.inboxMu.Unlock()
					continue
				}
				d.answerPending[reg.ReplyID] = false
				d.answerReplay.Delete(reg.ReplyID)
				d.inboxMu.Unlock()
				return
			}
			d.inboxMu.Unlock()
			fmt.Fprintf(d.log, "dashboard: record board answer revision: %v\n", err)
			select {
			case <-d.stop:
				d.answerReplay.Delete(reg.ReplyID)
				return
			case <-time.After(30 * time.Second):
			}
		}
	}()
}

// answeredTargets lists the board item IDs and topic names entry answers.
func answeredTargets(entry wsinbox.Entry) (items, topics []string) {
	for _, chip := range entry.Chips {
		items = append(items, chip.ID)
	}
	for _, note := range entry.Topics {
		topics = append(topics, note.Topic)
	}
	return items, topics
}

func hasBoardAnswer(req messageRequest) bool {
	for _, chip := range req.Chips {
		if chip.Answer != "" || strings.TrimSpace(chip.Note) != "" {
			return true
		}
	}
	return len(req.Topics) != 0
}

func decodeMessage(raw []byte) (messageRequest, int, string) {
	var req messageRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return req, http.StatusBadRequest, "malformed message"
	}
	if len(req.StagedActions) != 0 {
		if req.BoardIncarnation == nil {
			return req, http.StatusBadRequest, "staged actions need the boardIncarnation they were staged on"
		}
		// The send is admitted against this token, so it alone may name the
		// board an action applies to.
		for i := range req.StagedActions {
			req.StagedActions[i].Incarnation = *req.BoardIncarnation
		}
	}
	if req.attachmentCount() == 0 {
		limit := inboxBodyLimit
		if len(req.Picks) > 0 || len(req.Consoles) > 0 {
			limit += webBodyAllowance
		}
		if len(raw) > limit {
			return req, http.StatusBadRequest, "request body too large"
		}
	}
	if n := req.attachmentCount(); n > wsinbox.MaxImages {
		return req, http.StatusRequestEntityTooLarge, fmt.Sprintf("%d attachments: a message holds at most %d", n, wsinbox.MaxImages)
	}
	return req, 0, ""
}

// sendCommand holds one slash command in the inbox at dir as its own entry.
// The adapter runs a held command with no model turn and no approval, so it
// is refused unless local reports a browser on this machine (the gate of the
// terminals; a LAN token viewer never passes), the session's adapter reports
// a command list, and the name is one of that list's.
func (d *Daemon) sendCommand(dir, replyID string, req messageRequest, local bool, now time.Time) (int, any) {
	if !local {
		return http.StatusForbidden, "slash commands run only from a browser on this machine"
	}
	if req.attachmentCount() != 0 {
		return http.StatusBadRequest, "a slash command carries no attachments"
	}
	snap := d.pages().readFreshSnapshot(replyID)
	if snap == nil || len(snap.Commands) == 0 {
		return http.StatusConflict, "this session's host adapter runs no slash commands from the dashboard"
	}
	if !slices.ContainsFunc(snap.Commands, func(c wslive.SlashCommand) bool { return c.Name == req.Command }) {
		return http.StatusBadRequest, fmt.Sprintf("/%s is not a command this session runs", req.Command)
	}
	entry := wsinbox.Entry{Operator: true, Parts: []string{req.Text}, Chips: req.Chips, Topics: req.Topics, Mentions: req.Mentions, CloseRequests: req.CloseRequests, StagedActions: req.StagedActions, Picks: req.Picks, Consoles: req.Consoles, Command: &wsinbox.Command{Name: req.Command, Args: req.Args}, UTCOffsetMinutes: req.UTCOffsetMinutes}
	d.inboxMu.Lock()
	name, _, err := wsinbox.Send(dir, entry, now)
	d.inboxMu.Unlock()
	if err != nil {
		if errors.Is(err, wsinbox.ErrEmpty) || errors.Is(err, wsinbox.ErrInvalid) {
			return http.StatusBadRequest, err.Error()
		}
		fmt.Fprintf(d.log, "dashboard: inbox send: %v\n", err)
		return http.StatusInternalServerError, "could not hold the command"
	}
	return http.StatusOK, map[string]any{"id": wsinbox.Record{Name: name}.ID(), "merged": false}
}

func (d *Daemon) messageSendError(err error) (int, string) {
	if errors.Is(err, wsinbox.ErrEmpty) || errors.Is(err, wsinbox.ErrInvalid) {
		return http.StatusBadRequest, err.Error()
	}
	fmt.Fprintf(d.log, "dashboard: inbox send: %v\n", err)
	return http.StatusInternalServerError, "could not hold the message"
}

// heldAnswer is the page's copy of a held message taken back from the inbox
// at dir: its text, its chips, topic notes, mentions, picks, and console
// blocks (never null), and
// the names and numbers of its images inside the inbox's attachments
// directory. Text and binary files stay in text as daemon-authored tags.
// The images stay on disk:
// the page shows them as chips that reference the files, and a re-send
// references them. A command entry's copy also carries its command
// ({name, args}), which the page restores as a command selection. A
// handoff's server-built context never returns (splitRouterHandoff).
func heldAnswer(dir string, entry wsinbox.Entry) map[string]any {
	// A chip's send time is the inbox's own record (Send sets it on the
	// re-send), so the page's copy leaves it out.
	chips := make([]wsinbox.Chip, len(entry.Chips))
	for i, c := range entry.Chips {
		c.SentAt = 0
		chips[i] = c
	}
	images, nums := []string{}, []int{}
	attachDir := wsinbox.AttachmentsDir(dir)
	entryNums := entry.Nums()
	for i, path := range entry.Images {
		if name, ok := wsinbox.AttachmentName(attachDir, path); ok {
			images = append(images, name)
			nums = append(nums, entryNums[i])
		}
	}
	topics := append([]wsinbox.TopicNote{}, entry.Topics...)
	mentions := append([]wsinbox.Mention{}, entry.Mentions...)
	picks := append([]wsinbox.Pick{}, entry.Picks...)
	consoles := append([]wsinbox.Console{}, entry.Consoles...)
	// sentAt lets the page keep the newest send's answer when two restored
	// messages answer one item: an interrupt answers in queue order, where a
	// promoted older send comes first.
	// A handoff restores only the user's own text, plus router_card_id for
	// a resolved card so a re-send repeats the handoff.
	parts, cardID := splitRouterHandoff(entry)
	out := map[string]any{"text": strings.Join(parts, "\n\n"), "chips": chips, "topics": topics, "mentions": mentions, "closeRequests": append([]wsinbox.CloseRequest{}, entry.CloseRequests...), "stagedActions": append([]wsinbox.StagedAction{}, entry.StagedActions...), "picks": picks, "consoles": consoles, "images": images, "nums": nums, "sentAt": entry.SentAt}
	if entry.Command != nil {
		out["command"] = *entry.Command
	}
	if entry.VoiceInput {
		out["voiceInput"] = true
	}
	if cardID != "" {
		out["router_card_id"] = cardID
	}
	return out
}

// canSteerInbox reads fresh metadata, preserving adapter behavior when the
// runner has no catalog verdict.
func (d *Daemon) canSteerInbox(replyID string) bool {
	if host, ok := d.agents.(AgentSessionMetaHost); ok {
		if meta, found := host.SessionMeta(replyID); found && meta.CanSteer != nil {
			return *meta.CanSteer
		}
	}
	return true
}

// inboxWrite performs the cancel, steer, and interrupt routes against the
// inbox at dir; d.inboxMu is held, so the daemon's own sends, cancels,
// steers, and interrupts never race each other or the attachment sweep, and
// the inbox's claims settle a race with the adapter's drain.
func (d *Daemon) inboxWrite(dir, replyID, route string, raw []byte, now time.Time) (int, any) {
	switch route {
	case "cancel":
		var req cancelRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return http.StatusBadRequest, "malformed cancel"
		}
		name, ok := wsinbox.NameForID(req.ID)
		if !ok {
			return http.StatusBadRequest, "malformed message id"
		}
		entry, err := wsinbox.Cancel(dir, name)
		if errors.Is(err, wsinbox.ErrGone) {
			return http.StatusConflict, "the session already received this message"
		}
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: inbox cancel: %v\n", err)
			return http.StatusInternalServerError, "could not cancel the message"
		}
		return http.StatusOK, heldAnswer(dir, entry)
	case "steer":
		var req cancelRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return http.StatusBadRequest, "malformed steer"
		}
		name, ok := wsinbox.NameForID(req.ID)
		if !ok {
			return http.StatusBadRequest, "malformed message id"
		}
		var unlock func()
		defer func() {
			if unlock != nil {
				unlock()
			}
		}()
		if !d.canSteerInbox(replyID) {
			return http.StatusConflict, "mid-turn steering is unsupported"
		}
		steered, err := wsinbox.SteerWithAdmission(dir, name, func(entry wsinbox.Entry) error {
			token, consistent := steerIncarnation(req.BoardIncarnation, entry)
			if !consistent {
				return errBoardReplaced
			}
			if token == nil {
				return nil
			}
			// Match send's inbox -> incarnation order and retain both locks
			// through publication. Reuse Steer's existing entry read.
			var admitted bool
			unlock, admitted = d.lockBoardIncarnation(replyID, token)
			if !admitted {
				return errBoardReplaced
			}
			return nil
		})
		if errors.Is(err, errBoardReplaced) {
			return http.StatusConflict, "board-replaced"
		}
		if errors.Is(err, wsinbox.ErrGone) {
			return http.StatusConflict, "the session already received this message"
		}
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: inbox steer: %v\n", err)
			return http.StatusInternalServerError, "could not steer the message"
		}
		return http.StatusOK, map[string]any{"id": wsinbox.Record{Name: steered}.ID()}
	case "steer-all":
		var req struct {
			BoardIncarnation *string `json:"boardIncarnation"`
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return http.StatusBadRequest, "malformed steer-all"
			}
		}
		var unlock func()
		defer func() {
			if unlock != nil {
				unlock()
			}
		}()
		if !d.canSteerInbox(replyID) {
			return http.StatusConflict, "mid-turn steering is unsupported"
		}
		remapped, err := wsinbox.SteerAllRemappedWithAdmission(dir, func(entries []wsinbox.Entry) error {
			token, consistent := steerIncarnation(req.BoardIncarnation, entries...)
			if !consistent {
				return errBoardReplaced
			}
			if token == nil {
				return nil
			}
			var admitted bool
			unlock, admitted = d.lockBoardIncarnation(replyID, token)
			if !admitted {
				return errBoardReplaced
			}
			return nil
		})
		if errors.Is(err, errBoardReplaced) {
			return http.StatusConflict, "board-replaced"
		}
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: inbox steer-all: %v\n", err)
			return http.StatusInternalServerError, "could not steer the messages"
		}
		return http.StatusOK, map[string]any{"ok": true, "count": len(remapped), "remapped": remapped}
	case "interrupt":
		records, _, err := wsinbox.Interrupt(dir, now)
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: inbox interrupt: %v\n", err)
			return http.StatusInternalServerError, "could not interrupt the session"
		}
		// The owner stopped the turn: its answer check waits for the next
		// turn that ends normally.
		d.recordInterrupt(dir, now)
		held := make([]map[string]any, 0, len(records))
		for _, r := range records {
			item := heldAnswer(dir, r.Entry)
			item["id"] = r.ID()
			held = append(held, item)
		}
		return http.StatusOK, map[string]any{"held": held}
	}
	return http.StatusNotFound, "not found"
}
