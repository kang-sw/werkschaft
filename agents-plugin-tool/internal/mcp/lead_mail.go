package mcp

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wswake"
)

// LeadMailbox is the ws mailbox of the lead sessions the dashboard daemon
// hosts (internal/wsagent's LeadMail). Such a session runs no mailbox wait
// of its own: the daemon watches the session key's queues, claims what
// arrives through the store operations mailbox.recv uses, and hands each
// message to the session as the text of a user turn. It reads the stores of
// this process's environment, where the daemon keeps the keys it mints and
// the sessions it spawns keep theirs.
type LeadMailbox struct {
	dir    string
	server *Server
	wake   *wswake.Hub

	mu      sync.Mutex
	watches map[*leadMailWatch]struct{}

	// pmu guards the parked children's shared wake (WatchParked).
	pmu                sync.Mutex
	parkedW            map[*parkedMailWatch]struct{}
	pkick              chan struct{}
	pRunning           bool
	pScanG             uint64
	parkedStopWaitHook func() // Test seam, set before watches start; nil in production.
}

// leadMailWatch is one Watch call. claimed receives after a Drain took its
// key's mail, so the watch looks again at once.
type leadMailWatch struct {
	key     string
	claimed chan struct{}
	done    chan struct{}
	exited  chan struct{}
}

const (
	// leadMailLabel and leadMailRecvTool are the names the head of a
	// delivered batch carries (formatMailBatch). A session's own mailbox
	// wait knows its package's name and its harness's spelling of the recv
	// tool; the daemon serves every package and harness, so it uses the
	// canonical ones.
	leadMailLabel    = "ws mailbox"
	leadMailRecvTool = "mailbox.recv"
	// A failed read or claim must retry independently of the much longer
	// lost-notification backstop used while an empty queue waits for mail.
	leadMailRetryBackoff = 10 * time.Second
)

// NewLeadMailbox returns the mailbox of the hosted lead sessions whose
// registry lives in the daemon state directory dir.
func NewLeadMailbox(dir string) *LeadMailbox {
	// The daemon's environment is that of whichever session's launcher
	// started it. Its mailbox identity and hosted-session variables are
	// that session's, never a hosted lead's, so the claiming server starts
	// without them: a hosted lead is reached through its reply-id queue.
	var env []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "WS_MAILBOX") || strings.HasPrefix(name, "WS_HOSTED_") {
			continue
		}
		env = append(env, kv)
	}
	if env == nil {
		env = []string{}
	}
	server := NewServerWithOptions(ServerOptions{Env: env})
	server.live.daemonAdmission = true
	return &LeadMailbox{
		dir:     dir,
		server:  server,
		wake:    wswake.Mailbox,
		watches: map[*leadMailWatch]struct{}{},
	}
}

// WithLabels sets the sender-label resolver Legend reads, and returns m.
// Call it before the runner uses m.
func (m *LeadMailbox) WithLabels(labels MailLabelFunc) *LeadMailbox {
	m.server.mailLabels = labels
	return m
}

// WithRemote installs daemon-owned hooks before the runner uses m.
func (m *LeadMailbox) WithRemote(peers wsremote.PeerHooks, claims wsremote.ClaimHook) *LeadMailbox {
	m.server.remotePeers, m.server.remoteClaims = peers, claims
	return m
}

// Watch calls changed whenever the mailbox of key holds mail, until the
// returned stop is called; stop returns once no further call will come.
// While it runs the session has a listening marker owned by this process,
// so the mailbox panel reads it as waiting for mail.
func (m *LeadMailbox) Watch(root, key string, changed func()) (stop func()) {
	w := &leadMailWatch{key: key, claimed: make(chan struct{}, 1), done: make(chan struct{}), exited: make(chan struct{})}
	m.mu.Lock()
	m.watches[w] = struct{}{}
	m.mu.Unlock()
	go m.watch(w, root, changed)
	var once sync.Once
	return func() {
		once.Do(func() {
			close(w.done)
			<-w.exited
			m.mu.Lock()
			delete(m.watches, w)
			m.mu.Unlock()
		})
	}
}

func (m *LeadMailbox) watch(w *leadMailWatch, root string, changed func()) {
	defer close(w.exited)
	paths := m.server.mailboxPaths()
	pid := os.Getpid()
	_ = paths.WriteListeningMarker(wsmailbox.ListeningMarker{SessionKey: w.key, PID: pid, StartedAt: mailboxNowString()})
	// Owner-checked: a wait the session armed itself may have replaced it.
	defer func() { _ = paths.ClearListeningMarker(w.key, pid) }()

	target := wsmailbox.WaitTarget{SessionKey: w.key, Root: root, Paths: paths, Automatic: true}
	var sub *wswake.Sub
	var hard, nudge <-chan struct{}
	if m.wake != nil {
		sub = m.wake.Subscribe()
		defer sub.Close()
		hard, nudge = sub.Hard(), sub.Nudge()
	}
	// pause waits out d unless w.done closes or a claim/wake arrives; it
	// reports false only when the watch stopped.
	pause := func(d time.Duration, early, wakeHard, wakeNudge <-chan struct{}) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-w.done:
			return false
		case <-early:
		case <-wakeHard:
		case <-wakeNudge:
		case <-t.C:
		}
		select {
		case <-w.done:
			return false
		default:
		}
		return true
	}
	for {
		// The wait only peeks, and returns as soon as the queues hold mail:
		// this process's own mailbox writes and the daemon's nudges wake it,
		// and its poll covers a lost one.
		_, err := wsmailbox.Wait(target, wsmailbox.WaitOptions{Wake: m.wake, Done: w.done})
		if errors.Is(err, wsmailbox.ErrWaitCancelled) {
			return
		}
		if err != nil {
			// An unreadable store: look again later rather than end the
			// session's only mail delivery.
			if !pause(leadMailRetryBackoff, nil, nil, nil) {
				return
			}
			continue
		}
		// Drain pending claim/wake signals right before calling changed() so any
		// wake arriving during changed() or across the changed() -> pause() gap
		// stays buffered on the persistent subscription and ends pause() early.
		drainSignal(w.claimed)
		drainSignal(hard)
		drainSignal(nudge)
		changed()
		// The mail stays queued until Drain claims it, and the wait would
		// return over it at once: wait for a claim, a mailbox wake (such as a
		// new arrival while debounced mail waits), or the retry backoff.
		if !pause(leadMailRetryBackoff, w.claimed, hard, nudge) {
			return
		}
	}
}

func drainSignal(ch <-chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

var _ wsagent.MailPeeker = (*LeadMailbox)(nil)

// PeekMailSenders returns, oldest first, one sender reply-id per message a
// Drain of key would claim now, or "" when the message has no sender, comes
// from a remote peer, or cannot be resolved from memory. It claims nothing,
// writes nothing, and reads no file.
func (m *LeadMailbox) PeekMailSenders(root, key string) ([]string, error) {
	store := m.server.mailboxPaths().Store()
	var readErrs []error
	var envelopes []wsmailbox.Envelope

	// Mirror claimMail's queue selection with automatic=true. For NewLeadMailbox,
	// WS_MAILBOX* is stripped so mailboxOwnerCheck short-circuits in memory.
	if isOwner, id, oerr := m.server.mailboxOwnerCheck(key, root); oerr != nil {
		readErrs = append(readErrs, fmt.Errorf("named-inbox owner check: %w", oerr))
	} else if isOwner {
		if path, perr := m.server.resolveMailboxScope(id.Scope, root); perr != nil {
			readErrs = append(readErrs, fmt.Errorf("named-inbox path: %w", perr))
		} else if _, _, named, nerr := store.NamedQueueAutomatic(path, id.Name); nerr != nil {
			readErrs = append(readErrs, fmt.Errorf("named-inbox peek: %w", nerr))
		} else {
			envelopes = append(envelopes, named...)
		}
	}

	replyID := m.server.mailboxReplyID(key)
	if queued, rerr := store.ReplyQueueAutomatic(replyID); rerr != nil {
		readErrs = append(readErrs, fmt.Errorf("reply-queue peek: %w", rerr))
	} else {
		envelopes = append(envelopes, queued...)
	}

	if len(envelopes) == 0 {
		if len(readErrs) > 0 {
			return nil, readErrs[0]
		}
		return nil, nil
	}
	sort.SliceStable(envelopes, func(i, j int) bool { return envelopes[i].SentAt < envelopes[j].SentAt })
	senders := make([]string, len(envelopes))
	for i, env := range envelopes {
		senders[i] = m.server.peekSenderReplyID(env, root)
	}
	return senders, nil
}

// Drain claims every message waiting for key, as mailbox.recv does: the
// messages leave their queues, their senders become the session's
// correspondents, and each is a received entry of its mail history and a
// mail line of its conversation ring. It returns one text per message,
// oldest first, which joined by blank lines read as the one prompt a
// session's own mailbox wait submits for the batch (formatMailBatch), each
// with its sender's reply-id; relation, when not nil, tags a message's
// head with how its sender relates to the session.
func (m *LeadMailbox) Drain(root, key string, relation func(sender string) string) ([]wsagent.ClaimedMail, error) {
	return m.drain(root, key, relation, false)
}

// DrainRingOrdered is Drain when wsagent already holds the ring ordering fence
// before its registration flock. It must not reacquire that non-reentrant fence.
// Direct callers use Drain, which acquires the fence at its hosted append.
func (m *LeadMailbox) DrainRingOrdered(root, key string, relation func(sender string) string) ([]wsagent.ClaimedMail, error) {
	return m.drain(root, key, relation, true)
}

func (m *LeadMailbox) drain(root, key string, relation func(sender string) string, ringOrdered bool) ([]wsagent.ClaimedMail, error) {
	entry, found := m.server.lookupSession(key)
	if !found {
		return nil, fmt.Errorf("mailbox: unknown session key")
	}
	if m.server.live.existing(key) == nil {
		dir := wslive.RingDir(wsdashboard.SessionDir(m.dir, wsmailbox.ReplyID(key)))
		if !ringOrdered {
			release := wslive.LockRingOrder(dir)
			defer release()
			if err := wslive.FlushRingRetry(dir); err != nil {
				return nil, err
			}
			ringOrdered = true
		} else if wslive.HasRingRetry(dir) {
			// The caller already holds registration ownership. It must drain
			// before that lock rather than recursively acquiring it here.
			return nil, fmt.Errorf("pending hosted tool completions")
		}
	}
	drained, history, keys, err := m.server.claimMail(key, entry, true)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	for w := range m.watches {
		if w.key == key {
			select {
			case w.claimed <- struct{}{}:
			default:
			}
		}
	}
	m.mu.Unlock()
	if len(drained) == 0 {
		return nil, nil
	}
	// The daemon serves this session's page whatever its dashboard key
	// reads, so the lines go to its ring directly; the page reads the ring
	// by listing it.
	if ls := m.server.live.existing(key); ls != nil {
		release, ownerErr := m.server.lockLiveRingOwner(key, ls.dir, ls.slot)
		ls.mu.Lock()
		ring := ls.state.FlushTools()
		if len(ring) > 0 {
			ls.dirty = true
			ls.scheduleLocked(currentLiveSeams().debounce)
		}
		ls.ringMu.Lock()
		ls.mu.Unlock()
		m.server.appendSessionRingOwned(key, ls, append(ring, mailRingLines(key, history, keys)...), ownerErr == nil)
		ls.ringMu.Unlock()
		if release != nil {
			release()
		}
	} else {
		// Hosted writers share the daemon's process-local reducer/append fence.
		dir := wsdashboard.SessionDir(m.dir, wsmailbox.ReplyID(key))
		if ringOrdered {
			m.server.appendLiveRing(key, dir, nil, mailRingLines(key, history, keys))
		} else {
			m.server.appendHostedRing(key, dir, mailRingLines(key, history, keys))
		}
	}
	senders := make([]string, len(drained))
	relations := make([]string, len(drained))
	for i, env := range drained {
		senders[i] = m.server.mailSenderReplyID(env, entry.root)
		if addr, err := wsmailbox.ParseAddress(mailboxSender(env)); err == nil && addr.Kind == wsmailbox.RemotePeer {
			// Remote provenance never inherits project peer-lead authority.
			relations[i] = "remote"
			if peer, err := m.server.validateRemotePeer(key, mailboxAddressString(addr)); err == nil {
				relations[i] = remotePeerRelation(peer)
			}
		} else if relation != nil {
			relations[i] = relation(senders[i])
		}
	}
	texts := formatMailBatch(leadMailLabel, leadMailRecvTool, key, drained, relations...)
	out := make([]wsagent.ClaimedMail, len(texts))
	for i, text := range texts {
		out[i] = wsagent.ClaimedMail{Text: text, Sender: senders[i]}
	}
	return out, nil
}

// mailSenderReplyID is the reply-id of env's sender, "" for none: its
// reply handle, or the reply-id of the session that owns its named
// address now (addressReplyID, resolved fresh: the relation and the wake
// decisions read it).
func (s *Server) mailSenderReplyID(env wsmailbox.Envelope, root string) string {
	return s.envelopeSenderReplyID(env, root, s.addressReplyID)
}

// peekSenderReplyID returns env's in-memory sender reply-id without calling
// addressReplyID or resolving named slugs (which could touch git or files).
func (s *Server) peekSenderReplyID(env wsmailbox.Envelope, root string) string {
	if addr, err := wsmailbox.ParseAddress(mailboxSender(env)); err == nil && addr.Kind == wsmailbox.RemotePeer {
		return ""
	}
	return s.envelopeSenderReplyID(env, root, func(wsmailbox.Address, string) string { return "" })
}

// labelSenderReplyID is mailSenderReplyID for a display label only: a named
// sender resolves through the display memo (labelAddressReplyID).
func (s *Server) labelSenderReplyID(env wsmailbox.Envelope, root string) string {
	return s.envelopeSenderReplyID(env, root, s.labelAddressReplyID)
}

func (s *Server) envelopeSenderReplyID(env wsmailbox.Envelope, root string, named func(wsmailbox.Address, string) string) string {
	for _, handle := range []string{env.ReplyTo, env.From} {
		if id, ok := strings.CutPrefix(handle, wsmailbox.ReplyIDPrefix); ok {
			return id
		}
	}
	addr, err := wsmailbox.ParseAddress(env.From)
	if env.From == "" || err != nil || addr.Kind != wsmailbox.AddressSlug {
		return ""
	}
	return named(addr, root)
}

// Return puts mail a Drain claimed for key, and the session never read,
// back at the head of the key's own reply-id queue, so the next claim (a
// terminal session's mailbox wait or mailbox.recv, once the daemon let the
// session go) delivers it. texts are Drain's texts, in its order. Each
// goes back as the envelope it was claimed from, as far as its text tells
// (parseMailText); a text that does not read as one goes back whole, from
// no sender. The first claim already recorded the mail's history entry and
// correspondent, so the second claim records each once more.
func (m *LeadMailbox) Return(root, key string, texts []string) error {
	if len(texts) == 0 {
		return nil
	}
	if _, found := m.server.lookupSession(key); !found {
		return fmt.Errorf("mailbox: unknown session key")
	}
	returned := make([]wsmailbox.Envelope, 0, len(texts))
	for _, text := range texts {
		returned = append(returned, parseMailText(text))
	}
	replyID := m.server.mailboxReplyID(key)
	if err := m.server.mailboxPaths().Store().Update("reply", func(tx *wsmailbox.Tx) error {
		tx.PrependReply(replyID, returned)
		return nil
	}); err != nil {
		return err
	}
	m.wake.Wake()
	return nil
}

// isMailBatchHead reports whether head, a text's first paragraph, is the
// one-line batch head formatMailBatch writes for the daemon's delivery.
func isMailBatchHead(head string) bool {
	return strings.HasPrefix(head, "["+leadMailLabel+"] ") && !strings.Contains(head, "\n")
}

// splitMailText reads one of formatMailBatch's texts, as Drain returned it
// or as a submission carried it with a sender legend: the head region (the
// batch head, with the legend as its second line when present) or a legend
// placed as its own first line is dropped, and the "mail from <handle>
// (<sent_at>):" line gives the sender's handle and the stamp; content is
// the body after it, without a relation line. ok is false for a text of
// another shape.
func splitMailText(text string) (handle, stamp, content string, ok bool) {
	body := text
	if strings.HasPrefix(body, "["+leadMailLabel+"] ") {
		if _, rest, found := strings.Cut(body, "\n\n"); found {
			body = rest
		}
	} else {
		body = trimMailLegend(body)
	}
	head, content, found := strings.Cut(body, ":\n")
	if !found || !strings.HasPrefix(head, "mail from ") {
		return "", "", "", false
	}
	handle = strings.TrimPrefix(head, "mail from ")
	if open := strings.LastIndex(handle, " ("); open >= 0 && strings.HasSuffix(handle, ")") {
		handle, stamp = handle[:open], handle[open+2:len(handle)-1]
	}
	if handle == "" || strings.ContainsAny(handle, "\n") {
		return "", "", "", false
	}
	return handle, stamp, trimRelationLine(content), true
}

// parseMailText reads one of formatMailBatch's texts back into the envelope
// it was made from (splitMailText): the "mail from <handle> (<sent_at>):"
// line gives the sender and the time. An address goes back as From; a
// display-only handle goes back as Label so it never becomes a
// correspondent or reply target. A text of another shape (a record written
// by other code) goes back whole with no sender and the current time.
func parseMailText(text string) wsmailbox.Envelope {
	whole := wsmailbox.Envelope{Content: text, SentAt: mailboxNowString()}
	handle, stamp, content, ok := splitMailText(text)
	if !ok {
		return whole
	}
	if stamp == "" {
		stamp = whole.SentAt
	}
	m := wsmailbox.Envelope{Content: content, SentAt: stamp}
	if handle == wsmailbox.SystemLabel {
		m.Label = handle
	} else if handle != "unknown" {
		if _, err := wsmailbox.ParseAddress(handle); err == nil {
			m.From = handle
		} else {
			m.Label = handle
		}
	}
	return m
}

// relationLines are the lines formatMailEnvelope opens a body with, one per
// relation the daemon's delivery computes.
var relationLines = []string{"[relation: parent]\n", "[relation: child]\n", "[relation: peer]\n", "[relation: remote]\n", "[relation: remote-owner]\n", "[relation: remote-room]\n"}

// trimRelationLine is content without the relation line a delivery opened
// it with.
func trimRelationLine(content string) string {
	for _, line := range relationLines {
		if rest, ok := strings.CutPrefix(content, line); ok {
			return rest
		}
	}
	return content
}

// formatMailEnvelope is one message as a session reads it: a "mail from
// <handle> (<sent_at>):" line, the handle being the sender's address or
// else its reply handle or display label, then the body. A relation (the
// daemon's delivery to a session it owns) opens the body as a
// "[relation: <relation>]" line. It is a line of its own, not part of the
// head, because a held text can reach an older binary's parseMailText
// (Return after a downgrade): that one keeps the sender and stamp, and the
// line stays in the body it delivers.
func formatMailEnvelope(m wsmailbox.Envelope, relation string) string {
	handle := strings.TrimSpace(m.From)
	if handle == "" {
		handle = strings.TrimSpace(m.ReplyTo)
	}
	if handle == "" {
		handle = strings.TrimSpace(m.Label)
	}
	if handle == "" {
		handle = "unknown"
	}
	head := "mail from " + handle
	if stamp := strings.TrimSpace(m.SentAt); stamp != "" {
		head += " (" + stamp + ")"
	}
	body := m.Content
	if relation != "" {
		body = "[relation: " + relation + "]\n" + body
	}
	return head + ":\n" + body
}

// formatMailBatch is a claimed batch as the texts of its messages, the
// first opening with the batch's head: joined by blank lines they are, byte
// for byte, the prompt the Claude adapter's mailbox wait submits for the
// same batch under the same label and recv tool name (its formatBatch).
// Go, Claude, and Pi envelope heads are pinned to matching literals in
// their test suites; change them together. relations, when given, open
// each message's body with a relation line (formatMailEnvelope); only the
// daemon's delivery gives them, so the adapters' prompts never carry one.
func formatMailBatch(label, recvTool, key string, mail []wsmailbox.Envelope, relations ...string) []string {
	texts := make([]string, 0, len(mail))
	for i, m := range mail {
		relation := ""
		if i < len(relations) {
			relation = relations[i]
		}
		texts = append(texts, formatMailEnvelope(m, relation))
	}
	if len(texts) > 0 {
		head := fmt.Sprintf("[%s] %d message(s) arrived for session_key %s. They were already received through %s; do not call it again for these.", label, len(mail), key, recvTool)
		texts[0] = head + "\n\n" + texts[0]
	}
	return texts
}
