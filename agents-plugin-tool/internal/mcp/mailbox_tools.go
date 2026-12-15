package mcp

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

// mailbox_tools.go implements the host-neutral MCP tools
// (mailbox.send/mailbox.recv/mailbox.lookup_peers, Decision 5; the fan-out
// send and mailbox.recipients live in mailbox_fanout.go and
// mailbox_groups.go) and the
// central response-piggyback wrapper (Decision: piggyback badge). Identity,
// registration, gating, and stamping policy live in mailbox_runtime.go;
// this file is the thin MCP-argument/response layer over it.

// mailboxUnknownSessionError mirrors resolveToolRoot/requireLeadSessionKey's
// unknown_session error text, so a stale/expired session_key produces the
// same re-login guidance from every ws.* tool.
func mailboxUnknownSessionError(tool string) error {
	return fmt.Errorf("%s: unknown_session: session key not found; "+
		"if you are the lead, re-bootstrap your session per ws:workflow-manual with your known root and retry the call", tool)
}

func (s *Server) handleMailboxSend(id json.RawMessage, args map[string]any) response {
	const tool = "mailbox.send"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	entry, found := s.lookupSession(sessionKey)
	if !found {
		return toolTextResponse(id, "", mailboxUnknownSessionError(tool))
	}
	if entry.companionRole == CompanionRoleMiniAssistant {
		if err := s.miniMailboxGuard(sessionKey, args); err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	fanOut, err := parseMailboxFanOut(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if fanOut != nil {
		return s.handleMailboxFanOut(id, args, sessionKey, entry, fanOut)
	}
	to, err := stringArg(tool, "to", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	content, err := stringArg(tool, "content", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	addr, err := wsmailbox.ParseAddress(to)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}

	content = stampSenderNote(content, entry, s.currentHarness(), s.runtimeNamespace())
	now := mailboxNowString()
	d, err := s.deliverMailboxCopy(sessionKey, entry, s.mailboxSendIdentity(sessionKey, entry), addr, content, now)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	s.markMailboxReplyOpened(sessionKey)

	// The send is enqueued: wake the mailbox waits. One this process hosts
	// (a daemon-hosted server) sees the in-process signal; on the direct
	// path the daemon's waits learn of it only from the nudge.
	if !d.held {
		s.wakeMailbox(sessionKey, entry.root)
	}
	s.recordLiveMail(sessionKey, d.history, d.historyNames)

	replyID := s.mailboxReplyID(sessionKey)
	stampLabel, stampValue := d.stamp()
	result := map[string]any{
		"to": to, "sent_at": now, "your_reply_id": wsmailbox.ReplyIDPrefix + replyID,
		"stamp": stampLabel, "stamp_value": stampValue,
	}
	addMailboxTransfer(result, d.transfer)
	addMailboxRedirect(result, d)
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, fmt.Sprintf("sent to %s\n%s: %s\nyour_reply_id: %s%s\n", to, stampLabel, stampValue, wsmailbox.ReplyIDPrefix, replyID)+mailboxRedirectText(d)+mailboxTransferText(d.transfer), nil)
}

// mailboxSendIdentity is what a send may claim for its sender: the named
// inbox it owns, if any.
type mailboxSendIdentity struct {
	isOwner  bool
	identity mailboxIdentity
	ownNamed string
}

// mailboxSendIdentity resolves the sender's claimable identity once per send.
// The from: stamp claims this process's WS_MAILBOX/WS_MAILBOX_AUTO identity
// on the sender's behalf, so it is itself gated by the caller==owner check
// (Decision 3: "governs the named slug inbox (send to it, recv from it, and
// its piggyback badge)") — a non-owner caller sharing this process must not
// be able to claim the owner's slug identity when sending, only fall back to
// its own reply-id. An unbound owner pointer (no ferrule yet) also means
// nobody may claim it.
func (s *Server) mailboxSendIdentity(sessionKey string, entry sessionEntry) mailboxSendIdentity {
	if isOwner, identity, oerr := s.mailboxOwnerCheck(sessionKey, entry.root); oerr == nil && isOwner {
		return mailboxSendIdentity{isOwner: true, identity: identity, ownNamed: identity.address()}
	}
	return mailboxSendIdentity{}
}

// mailboxDelivery is one enqueued copy: the stamps it carried and the
// sender's history entry recorded with it.
type mailboxDelivery struct {
	transfer       wsremote.AttachSendResult
	held           bool
	from, replyTo  string
	history        []mailboxHistoryEntry
	historyNames   []string
	targetReplyID  string
	redirected     bool
	redirectSource string
	redirectTarget string
}

// stamp is the label and value of the identity the copy carried.
func (d mailboxDelivery) stamp() (string, string) {
	if d.from != "" {
		return "from", d.from
	}
	return "reply_to", d.replyTo
}

// mailboxAddressString is addr's canonical "to" form.
func mailboxAddressString(addr wsmailbox.Address) string {
	if addr.Kind == wsmailbox.AddressSlug {
		return addr.Name + "@" + string(addr.Scope)
	}
	return wsmailbox.ReplyIDPrefix + addr.ReplyID
}

// deliverMailboxCopy enqueues one ordinary envelope carrying content for
// addr, stamped for that route, and records it in the sender's history. It
// commits local delivery and history together. Remote sends succeed before
// local history is committed; fan-out copies remain independent.
func (s *Server) deliverMailboxCopy(sessionKey string, entry sessionEntry, sender mailboxSendIdentity, addr wsmailbox.Address, content, now string) (mailboxDelivery, error) {
	var targetPath string
	var targetErr error
	if addr.Kind == wsmailbox.AddressSlug {
		targetPath, targetErr = s.resolveMailboxScope(addr.Scope, entry.root)
	}
	return s.deliverMailboxCopyAt(sessionKey, entry, sender, addr, targetPath, targetErr, content, now)
}

// deliverMailboxCopyAt is deliverMailboxCopy with a named address's store
// path already resolved (targetPath, or its resolution error targetErr), so
// a fan-out enqueues each copy at the path its group route records.
func (s *Server) deliverMailboxCopyAt(sessionKey string, entry sessionEntry, sender mailboxSendIdentity, addr wsmailbox.Address, targetPath string, targetErr error, content, now string) (mailboxDelivery, error) {
	return s.deliverMailboxCopyWithDedupe(sessionKey, entry, sender, addr, targetPath, targetErr, content, now, nil)
}

func (s *Server) deliverMailboxCopyWithDedupe(sessionKey string, entry sessionEntry, sender mailboxSendIdentity, addr wsmailbox.Address, targetPath string, targetErr error, content, now string, deliveredTargets map[string]mailboxDelivery) (mailboxDelivery, error) {
	// Authorize before publishing a return channel, contact or history entry.
	if addr.Kind == wsmailbox.RemotePeer {
		if _, err := s.validateRemotePeer(sessionKey, mailboxAddressString(addr)); err != nil {
			return mailboxDelivery{}, err
		}
	}
	if addr.Kind == wsmailbox.AddressSlug && targetErr != nil {
		return mailboxDelivery{}, targetErr
	}

	// Move redirects resolve inside the enqueue transaction below, never
	// before it: a Move records its redirect before it moves the source's
	// queue in its own mailbox transaction, so a send serializes with that
	// move. One committing first lands in the source queue and is moved; one
	// committing after sees the redirect and goes to the final target.
	var targetReplyID, redirectSource, redirectTarget string
	var redirected bool

	var from string
	if sender.isOwner {
		switch addr.Kind {
		case wsmailbox.AddressSlug:
			from = mailboxFromStamp(sender.identity, addr.Scope, false)
		case wsmailbox.AddressReplyID, wsmailbox.RemotePeer:
			from = mailboxFromStamp(sender.identity, "", true)
		}
	}

	// Universal send + always-on reply-id (Decision 11): every send opens/
	// refreshes the sender's own return channel, regardless of whether it
	// also holds a durable slug, and records the target as one of the
	// caller's correspondents. That, the enqueue, and the sender's history
	// entry are one store transaction: one ring record.
	counterparty := mailboxAddressString(addr)
	contact := mailboxContactFor(s.mailboxPaths(), counterparty, entry.root)

	replyTo := ""
	if from == "" {
		replyTo = wsmailbox.ReplyIDPrefix + s.mailboxReplyID(sessionKey)
	}
	envelope := wsmailbox.Envelope{From: from, ReplyTo: replyTo, Content: content, SentAt: now}
	sent := []mailboxHistoryEntry{{Direction: mailboxHistorySent, Counterparty: counterparty, Body: envelope.Content}}

	var transfer wsremote.AttachSendResult
	if addr.Kind == wsmailbox.RemotePeer {
		// Send before publishing history, without holding the mailbox mutex.
		var err error
		transfer, err = s.sendRemoteAttachments(sessionKey, entry, counterparty, remoteReplyContent(content))
		if err != nil {
			return mailboxDelivery{}, err
		}
	}
	var historyNames []string
	var hold *wsagent.CollectionMailHold
	var deduped bool
	if hook := s.mailbox.sendTxHook; hook != nil {
		hook()
	}
	werr := s.mailboxPaths().Store().Update("send", func(tx *wsmailbox.Tx) error {
		switch addr.Kind {
		case wsmailbox.AddressSlug:
			store, err := tx.Named(targetPath)
			if err != nil {
				return err
			}
			ownerReplyID := ""
			if owner := store.Presence[addr.Name].Owner; owner != "" {
				ownerReplyID = s.mailboxReplyID(owner)
			}
			finalReplyID, isRedirected, rerr := s.resolveMailRedirect(ownerReplyID)
			if rerr != nil {
				return rerr
			}
			if isRedirected {
				redirected = true
				redirectSource = ownerReplyID
				redirectTarget = finalReplyID
				targetReplyID = finalReplyID
				if prev, dup := deliveredTargets[finalReplyID]; dup {
					deduped = true
					from, replyTo = prev.from, prev.replyTo
					envelope = wsmailbox.Envelope{From: from, ReplyTo: replyTo, Content: content, SentAt: now}
					return nil
				}
				// Redirected mail leaves the named scope for the target's
				// reply-id queue, so recompute the sender stamp as a reply-id
				// route (keeping machine-scope slugs, falling back to id: for
				// worktree/clone slugs that may not match the new workspace).
				from = ""
				if sender.isOwner {
					from = mailboxFromStamp(sender.identity, "", true)
				}
				replyTo = ""
				if from == "" {
					replyTo = wsmailbox.ReplyIDPrefix + s.mailboxReplyID(sessionKey)
				}
				envelope = wsmailbox.Envelope{From: from, ReplyTo: replyTo, Content: content, SentAt: now}
				targetAddr := wsmailbox.ReplyIDPrefix + finalReplyID
				contact = mailboxContact{Address: targetAddr}
				sent = []mailboxHistoryEntry{{Direction: mailboxHistorySent, Counterparty: targetAddr, Body: envelope.Content}}
				reply := tx.Reply()
				s.publishReplyEntry(reply, sessionKey, entry.root, sender.ownNamed, contact)
				hold = s.collectionMail(sessionKey, finalReplyID)
				if err := tx.Enqueue("", finalReplyID, envelope, mailQueueHold(hold)); err != nil {
					return err
				}
			} else {
				reply := tx.Reply()
				s.publishReplyEntry(reply, sessionKey, entry.root, sender.ownNamed, contact)
				if ownerReplyID != "" {
					hold = s.collectionMail(sessionKey, ownerReplyID)
				}
				if err := tx.Enqueue(targetPath, addr.Name, envelope, mailQueueHold(hold)); err != nil {
					return err
				}
			}
		case wsmailbox.AddressReplyID:
			finalReplyID, isRedirected, rerr := s.resolveMailRedirect(addr.ReplyID)
			if rerr != nil {
				return rerr
			}
			targetReplyID = finalReplyID
			if isRedirected {
				redirected = true
				redirectSource = addr.ReplyID
				redirectTarget = finalReplyID
			}
			if prev, dup := deliveredTargets[finalReplyID]; dup {
				// An earlier copy of this fan-out already reached the target:
				// write nothing, report that copy's stamp.
				deduped = true
				from, replyTo = prev.from, prev.replyTo
				envelope = wsmailbox.Envelope{From: from, ReplyTo: replyTo, Content: content, SentAt: now}
				return nil
			}
			if isRedirected {
				targetAddr := wsmailbox.ReplyIDPrefix + finalReplyID
				contact = mailboxContact{Address: targetAddr}
				sent = []mailboxHistoryEntry{{Direction: mailboxHistorySent, Counterparty: targetAddr, Body: envelope.Content}}
			}
			reply := tx.Reply()
			s.publishReplyEntry(reply, sessionKey, entry.root, sender.ownNamed, contact)
			hold = s.collectionMail(sessionKey, targetReplyID)
			if err := tx.Enqueue("", targetReplyID, envelope, mailQueueHold(hold)); err != nil {
				return err
			}
		default:
			reply := tx.Reply()
			s.publishReplyEntry(reply, sessionKey, entry.root, sender.ownNamed, contact)
		}
		// A failed history stamp is logged, never surfaced: the mail goes.
		names, herr := appendMailboxHistoryTx(tx, sessionKey, sent)
		if herr != nil {
			s.debugEvent("mailbox.history_write_error", map[string]any{"error": herr.Error()})
		}
		historyNames = names
		return nil
	})
	if werr != nil {
		if addr.Kind != wsmailbox.RemotePeer {
			return mailboxDelivery{}, werr
		}
		// Remote acceptance is irreversible: retrying would duplicate delivery.
		s.debugEvent("mailbox.history_write_error", map[string]any{"error": werr.Error(), "remote_accepted": true})
		historyNames = nil
	}
	if !deduped && (addr.Kind == wsmailbox.AddressReplyID || redirected) && targetReplyID != "" {
		// The close drains after publishing its dead binding. A send that
		// commits after that drain gets the same notice through this path.
		s.drainDeadBindingMail(targetReplyID)
	}
	if redirected {
		s.maybePostMailRedirectNudge(sessionKey, entry.root, s.mailboxReplyID(sessionKey), redirectSource, redirectTarget, envelope)
	}
	d := mailboxDelivery{
		transfer:       transfer,
		from:           from,
		replyTo:        replyTo,
		history:        sent[:len(historyNames)],
		historyNames:   historyNames,
		held:           addr.Kind == wsmailbox.RemotePeer || deduped || (hold.Captured() && hold.Held()),
		targetReplyID:  targetReplyID,
		redirected:     redirected,
		redirectSource: redirectSource,
		redirectTarget: redirectTarget,
	}
	if !deduped && deliveredTargets != nil && targetReplyID != "" {
		deliveredTargets[targetReplyID] = d
	}
	return d, nil
}

func (s *Server) handleMailboxRecv(id json.RawMessage, args map[string]any) response {
	const tool = "mailbox.recv"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	entry, found := s.lookupSession(sessionKey)
	if !found {
		return toolTextResponse(id, "", mailboxUnknownSessionError(tool))
	}

	drained, history, keys, err := s.claimMail(sessionKey, entry, false)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	s.recordLiveMail(sessionKey, history, keys)

	if wantsJSON(args) {
		return toolJSONResponse(id, s.labelEnvelopes(drained, entry.root), nil)
	}
	if len(drained) == 0 {
		return toolTextResponse(id, "no unread mail\n", nil)
	}
	var b strings.Builder
	// The sender legend, when a sender has a label, is the first line.
	if legend := s.mailLegendLine(entry.root, s.envelopeLegendSenders(drained, entry.root)); legend != "" {
		b.WriteString(legend + "\n")
	}
	for _, m := range drained {
		fmt.Fprintf(&b, "[%s] %s: %s\n", m.SentAt, mailboxSender(m), m.Content)
	}
	return toolTextResponse(id, b.String(), nil)
}

// claimMail removes every message waiting for sessionKey from the queues it
// may drain (its owned named inbox and its own reply-id queue), oldest
// first, and records the claim: the senders as correspondents and one
// received entry per message in the session's mail history, all in one
// store transaction, so mail leaves its queue only together with its
// history entry. history and keys are those entries and their names, for
// the caller's mail lines in the conversation ring. mailbox.recv and the
// dashboard daemon's delivery to a session it hosts (LeadMailbox) both
// claim through it, so a message one of them took is gone for the other.
func (s *Server) claimMail(sessionKey string, entry sessionEntry, automatic bool) (drained []wsmailbox.Envelope, history []mailboxHistoryEntry, keys []string, err error) {
	var readErrs []error

	// Named-inbox drain: only when this session currently holds the owner
	// pointer (server-layer caller==owner gate, Decision 3).
	ownNamed, namedPath := "", ""
	var identity mailboxIdentity
	if isOwner, id, oerr := s.mailboxOwnerCheck(sessionKey, entry.root); oerr != nil {
		readErrs = append(readErrs, fmt.Errorf("named-inbox owner check: %w", oerr))
	} else if isOwner {
		identity = id
		ownNamed = identity.address()
		if path, perr := s.resolveMailboxScope(identity.Scope, entry.root); perr != nil {
			readErrs = append(readErrs, fmt.Errorf("named-inbox path: %w", perr))
		} else {
			namedPath = path
		}
	}

	// Own reply-id queue: always drained, authorized intrinsically by the
	// caller's own session_key (Decision 3's carve-out), independent of
	// owner status.
	replyID := s.mailboxReplyID(sessionKey)
	paths := s.mailboxPaths()
	werr := paths.Store().Update("recv", func(tx *wsmailbox.Tx) error {
		drained, history, keys = nil, nil, nil
		if namedPath != "" {
			if named, nerr := tx.ClaimQueue(namedPath, identity.Name, automatic); nerr != nil {
				readErrs = append(readErrs, fmt.Errorf("named-inbox drain: %w", nerr))
			} else {
				drained = append(drained, named...)
				store, _ := tx.Named(namedPath)
				if p, ok := store.Presence[identity.Name]; ok {
					p.LastSeen = mailboxNowString()
					store.Presence[identity.Name] = p
				}
			}
		}
		reply := tx.Reply()
		queued, _ := tx.ClaimQueue("", replyID, automatic)
		drained = append(drained, queued...)
		if len(drained) == 0 {
			return nil
		}
		sort.SliceStable(drained, func(i, j int) bool { return drained[i].SentAt < drained[j].SentAt })

		// Each drained envelope's counterparty (its From, else its ReplyTo:
		// the handle recv displays and replies to) becomes one of the
		// caller's correspondents; publishReplyEntry skips the caller's own
		// reply-id and owned named inbox.
		seen := map[string]bool{}
		var contacts []mailboxContact
		for _, m := range drained {
			handle := m.From
			if handle == "" {
				handle = m.ReplyTo
			}
			if handle == "" || seen[handle] {
				continue
			}
			seen[handle] = true
			contacts = append(contacts, mailboxContactInTx(tx, paths, handle, entry.root))
		}
		if len(contacts) > 0 {
			s.publishReplyEntry(reply, sessionKey, entry.root, ownNamed, contacts...)
		}

		// One received history entry per message, in the order recv
		// returns them. A failed stamp is logged, never surfaced: the
		// drained mail must still be returned.
		history = make([]mailboxHistoryEntry, 0, len(drained))
		for _, m := range drained {
			history = append(history, mailboxHistoryEntry{Direction: mailboxHistoryRecv, Counterparty: mailboxSender(m), Body: m.Content})
		}
		names, herr := appendMailboxHistoryTx(tx, sessionKey, history)
		if herr != nil {
			s.debugEvent("mailbox.history_write_error", map[string]any{"error": herr.Error()})
		}
		history, keys = history[:len(names)], names
		return nil
	})
	if werr != nil {
		// Nothing committed: every message is still queued.
		return nil, nil, nil, fmt.Errorf("mailbox drain: %w", werr)
	}

	if !automatic && s.remoteClaims != nil && len(drained) > 0 {
		if hookErr := s.remoteClaims.Claimed(replyID, drained); hookErr != nil {
			// The claim is already durable. Returning an error would hide the
			// claimed batch and invite a retry that cannot return it again.
			s.debugEvent("mailbox.remote_claim_error", map[string]any{"error": hookErr.Error()})
		}
	}

	// A genuine storage error must not be reported as "no unread mail": that
	// would silently hide mail the caller cannot currently reach behind an
	// indistinguishable empty-inbox response. Partial success (one queue
	// drained, the other errored) still returns what was actually drained,
	// with the error only logged.
	if len(readErrs) > 0 {
		if len(drained) == 0 {
			return nil, nil, nil, readErrs[0]
		}
		for _, rerr := range readErrs {
			s.debugEvent("mailbox.recv_partial_error", map[string]any{"error": rerr.Error()})
		}
	}
	return drained, history, keys, nil
}

// mailboxPeerOut is lookup_peers' per-peer JSON/text shape.
type mailboxPeerOut struct {
	Address   string `json:"address"`
	Harness   string `json:"harness,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	LastSeen  string `json:"last_seen"`
	Conflict  bool   `json:"conflict,omitempty"`
}

// mailboxCorrespondentOut is lookup_peers' per-correspondent JSON/text shape.
type mailboxCorrespondentOut struct {
	Relation     string `json:"relation,omitempty"`
	Address      string `json:"address"`
	LastExchange string `json:"last_exchange"`
	Harness      string `json:"harness,omitempty"`
	Cwd          string `json:"cwd,omitempty"`
}

// mailboxPeerListCap bounds lookup_peers' named-peer listing per queried
// scope; dead records are never pruned (out of scope), so the cap is what
// bounds output.
const mailboxPeerListCap = 20

func (s *Server) handleMailboxLookupPeers(id json.RawMessage, args map[string]any) response {
	const tool = "mailbox.lookup_peers"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	entry, found := s.lookupSession(sessionKey)
	if !found {
		return toolTextResponse(id, "", mailboxUnknownSessionError(tool))
	}
	scopeRaw, err := stringArg(tool, "scope", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if !wsmailbox.IsValidScope(scopeRaw) {
		return toolTextResponse(id, "", fmt.Errorf("%s: scope must be machine, worktree, or clone", tool))
	}
	scope := wsmailbox.Scope(scopeRaw)

	path, perr := s.resolveMailboxScope(scope, entry.root)
	if perr != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, perr))
	}
	store, lerr := s.mailboxPaths().Store().Load(path)
	if lerr != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, lerr))
	}

	// isOwner mirrors the exact condition self["address"] gets populated
	// under, so the peer-enumeration loop below can drop the caller's own
	// live entry with the same predicate. mailboxOwnerCheck already
	// resolves and Active-guards identity internally (file idiom, see
	// mailboxFromStamp/handleMailboxSend/mailboxHasConflict call sites), so
	// its returned identity is reused here rather than re-resolving it via
	// a second mailboxIdentityResolved() call.
	isOwner, identity, ownerErr := s.mailboxOwnerCheck(sessionKey, entry.root)
	if ownerErr != nil {
		isOwner = false
	}

	// Named peers: the most recent records in this scope regardless of
	// liveness (mail to an explicit WS_MAILBOX name queues and is drained
	// when that name is reclaimed), newest last_seen first, capped after
	// self-exclusion. Liveness is not displayed; it only gates the
	// auto-record exclusion and the conflict marker below.
	now := mailboxNow()
	names := make([]string, 0, len(store.Presence))
	for name := range store.Presence {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := store.Presence[names[i]].LastSeen, store.Presence[names[j]].LastSeen
		if a != b {
			return a > b
		}
		return names[i] < names[j]
	})
	var peers []mailboxPeerOut
	selfConflict := false
	for _, name := range names {
		p := store.Presence[name]
		live := mailboxPresenceLive(p, now)
		// A conflict is defined only between live processes (the dead-PID
		// override in mailboxPresenceLive), so a non-live record never
		// carries the marker even when its stored flag is set.
		conflict := p.Conflict && live
		// Self-exclusion (260913-bug-mailbox-lookup-peers-self-leak): the
		// caller's own registered named inbox must surface only under
		// self, never inside peers[]. A caller's own reply-id never faces
		// this because it lives in an entirely separate store (the reply-id
		// registry, not this scope's Presence map); a named inbox shares
		// this same Presence map with every other name in scope, so it
		// needs an explicit exclusion by owned identity (name+scope)
		// instead. This only ever drops the caller's own entry — a
		// genuinely distinct second name (or a conflicted duplicate of a
		// name this session does not own) is untouched.
		if isOwner && identity.Scope == scope && name == identity.Name {
			// Presence is name-keyed, so a contesting second live process
			// claiming this same name flags Conflict on THIS, the
			// rightful owner's, own record (mailbox_runtime.go's
			// ensureMailboxRegistered) rather than creating a second
			// entry. Dropping this entry must not swallow that signal —
			// the owner is the party that most needs the warning — so
			// relocate it into self instead (repair of the self-leak
			// hotfix, which dropped the entry without relocating this).
			selfConflict = conflict
			continue
		}
		// A WS_MAILBOX_AUTO stem is re-minted on restart, so mail to a dead
		// auto address is never drained: omit it.
		if p.Auto && !live {
			continue
		}
		if len(peers) == mailboxPeerListCap {
			continue
		}
		peers = append(peers, mailboxPeerOut{
			Address: name + "@" + string(scope), Harness: p.Harness, Cwd: p.Cwd, StartedAt: p.StartedAt, LastSeen: p.LastSeen, Conflict: conflict,
		})
	}

	self := map[string]any{}
	if isOwner {
		s.refreshMailboxPresenceHeartbeat(entry.root)
		self["address"] = identity.address()
		self["auto"] = identity.Auto
		if selfConflict {
			self["conflict"] = true
		}
	}
	if _, hasAddress := self["address"]; !hasAddress {
		// Decision 5: an env-less self-lookup — or a non-owner session
		// sharing this process's identity, which cannot recv from the named
		// inbox either — publishes the caller's reply-id (the same
		// channel-open a send performs) rather than returning an address
		// this particular session cannot actually use.
		if replyID, rerr := s.publishReplyID(sessionKey, entry.root, ""); rerr == nil {
			s.markMailboxReplyOpened(sessionKey)
			self["reply_id"] = wsmailbox.ReplyIDPrefix + replyID
		}
	}

	// Correspondents: only the caller's own exchange history, read from its
	// reply-id entry in the machine-tier registry, so it ignores scope.
	// Every entry is an address the caller already held or was handed
	// (delivery, not enumeration): other sessions' reply-ids stay
	// undiscoverable.
	correspondents := []mailboxCorrespondentOut{}
	if registry, lerr := s.mailboxPaths().Store().LoadReply(); lerr == nil {
		for _, c := range wsmailbox.SortedContacts(registry.Entries[s.mailboxReplyID(sessionKey)].Contacts) {
			if peerID, ok := strings.CutPrefix(c.Address, wsmailbox.ReplyIDPrefix); ok {
				if registry.Entries[peerID].Hidden || s.sessions.isCompanionReplyID(peerID) {
					continue
				}
			}
			out := mailboxCorrespondentOut{Address: c.Address, LastExchange: c.LastExchange, Harness: c.Harness, Cwd: c.Cwd}
			if addr, err := wsmailbox.ParseAddress(c.Address); err == nil && addr.Kind == wsmailbox.RemotePeer {
				peer, err := s.validateRemotePeer(sessionKey, c.Address)
				if err != nil {
					continue
				}
				out.Relation = remotePeerRelation(peer)
			}
			correspondents = append(correspondents, out)
		}
	}

	meshPeers := s.remoteMeshPeers(sessionKey)
	if wantsJSON(args) {
		out := map[string]any{"self": self, "peers": peers, "correspondents": correspondents}
		if len(meshPeers) > 0 {
			out["remote_mesh"] = meshPeers
		}
		return toolJSONResponse(id, out, nil)
	}
	var b strings.Builder
	for _, peer := range meshPeers {
		fmt.Fprintf(&b, "remote_mesh: %s host_label=%q session_label=%q\n", peer.Address, peer.HostLabel, peer.SessionLabel)
	}
	if addr, ok := self["address"].(string); ok {
		autoTag := ""
		if v, _ := self["auto"].(bool); v {
			autoTag = " (auto-identity)"
		}
		conflictTag := ""
		if v, _ := self["conflict"].(bool); v {
			conflictTag = " CONFLICT: another live process also claims this name"
		}
		fmt.Fprintf(&b, "self: %s%s%s\n", addr, autoTag, conflictTag)
	} else if rid, ok := self["reply_id"].(string); ok {
		fmt.Fprintf(&b, "self: %s (reply-id only; no durable inbox)\n", rid)
	}
	if len(peers) == 0 {
		b.WriteString("no peers\n")
	}
	for _, p := range peers {
		line := p.Address
		if p.Harness != "" {
			line += " harness=" + p.Harness
		}
		if p.Cwd != "" {
			line += " cwd=" + p.Cwd
		}
		if p.StartedAt != "" {
			line += " started_at=" + p.StartedAt
		}
		if p.LastSeen != "" {
			line += " last_seen=" + p.LastSeen
		}
		if p.Conflict {
			line += " CONFLICT: multiple live processes claim this name"
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("correspondents:\n")
	if len(correspondents) == 0 {
		b.WriteString("no correspondents\n")
	}
	for _, c := range correspondents {
		line := c.Address + " last_exchange=" + c.LastExchange
		if c.Relation != "" {
			line += " relation=" + c.Relation
		}
		if c.Harness != "" {
			line += " harness=" + c.Harness
		}
		if c.Cwd != "" {
			line += " cwd=" + c.Cwd
		}
		b.WriteString(line + "\n")
	}
	return toolTextResponse(id, b.String(), nil)
}

// --- central piggyback wrapper ------------------------------------------

// applyMailboxPiggyback appends an unread-mail badge to resp's text content
// when sessionKey has unread mail, per the single central dispatch wrapper
// decision. It is a no-op passthrough for any response shape it does not
// recognize (an error response, or one with no text content), and for a
// session with nothing to report.
//
// jsonFormat must be true when the original call requested format:"json"
// (wantsJSON(params.Arguments)): toolJSONResponse builds the exact same
// content[0]["text"] shape as a text response, just filled with marshalled
// JSON — concatenating badge text onto it would corrupt that JSON for any
// caller parsing it structurally. Rather than trying to detect this from
// the response shape alone (indistinguishable from plain text) or thread a
// sibling field through every arbitrarily-shaped JSON result (some of
// which marshal to a bare array, with no object to attach a field to), the
// badge is simply suppressed for JSON-format callers: automation consuming
// format:"json" is not the ambient-badge audience Decision 1's piggyback
// exists for.
func (s *Server) applyMailboxPiggyback(resp response, sessionKey string, jsonFormat bool) response {
	if jsonFormat {
		return resp
	}
	badge := s.mailboxPiggybackBadge(sessionKey)
	if badge == "" {
		return resp
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		return resp
	}
	if isErr, _ := result["isError"].(bool); isErr {
		return resp
	}
	appendToolText(result, badge)
	return resp
}

// mailboxPiggybackBadge computes the unread badge text for sessionKey, or
// "" when there is nothing to show. It is the single point that decides
// whether to touch mailbox storage at all: a session that carries no
// active process identity AND has never opened its own reply-id channel
// costs exactly one cheap in-memory-cost session-record read and no
// mailbox-store I/O (Decision 1's zero-overhead contract).
func (s *Server) mailboxPiggybackBadge(sessionKey string) string {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ""
	}
	identity := s.mailboxIdentityResolved()
	record, found := s.sessions.readState(sessionKey, partKey)
	if !found {
		return ""
	}
	checkReply := record.MailboxReplyOpened
	if !identity.Active && !checkReply {
		return ""
	}

	var unread int
	var senders []string

	if identity.Active {
		s.refreshMailboxPresenceHeartbeat(record.Root)
		if isOwner, _, oerr := s.mailboxOwnerCheck(sessionKey, record.Root); oerr == nil && isOwner {
			if path, perr := s.resolveMailboxScope(identity.Scope, record.Root); perr == nil {
				if _, _, queue, lerr := s.mailboxPaths().Store().NamedQueue(path, identity.Name); lerr == nil {
					if len(queue) > 0 {
						unread += len(queue)
						senders = append(senders, mailboxSenderLabels(queue)...)
					}
				}
			}
		}
	}

	if checkReply {
		replyID := s.mailboxReplyID(sessionKey)
		if queue, lerr := s.mailboxPaths().Store().ReplyQueue(replyID); lerr == nil && len(queue) > 0 {
			unread += len(queue)
			senders = append(senders, mailboxSenderLabels(queue)...)
		}
	}

	if unread == 0 {
		return ""
	}
	return formatMailboxBadge(unread, senders)
}

// mailboxSystemSender labels a message the ws runtime posted itself
// (wsmailbox.Store.PostSystem): one with neither a From nor a ReplyTo, which has
// no address to answer.
const mailboxSystemSender = "system"

// mailboxSender is the handle a message is shown under: its sender's
// address, else its reply handle, else its display label or mailboxSystemSender.
func mailboxSender(m wsmailbox.Envelope) string {
	switch {
	case m.From != "":
		return m.From
	case m.ReplyTo != "":
		return m.ReplyTo
	case m.Label != "":
		return m.Label
	}
	return mailboxSystemSender
}

func mailboxSenderLabels(queue []wsmailbox.Envelope) []string {
	out := make([]string, 0, len(queue))
	for _, m := range queue {
		out = append(out, mailboxSender(m))
	}
	return out
}

func dedupMailboxSenders(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// formatMailboxBadge renders the "unread N: from X -> call mailbox.recv"
// badge text, capped to 3 distinct sender handles.
func formatMailboxBadge(unread int, senders []string) string {
	labels := dedupMailboxSenders(senders)
	if len(labels) == 0 {
		return fmt.Sprintf("\nunread %d: call mailbox.recv\n", unread)
	}
	const capN = 3
	shown := labels
	suffix := ""
	if len(shown) > capN {
		shown = shown[:capN]
		suffix = ", …"
	}
	return fmt.Sprintf("\nunread %d: from %s%s -> call mailbox.recv\n", unread, strings.Join(shown, ", "), suffix)
}

// peerLeadNoteBody follows "[<product>" on the line a top-level lead's sends
// carry. Receivers tend to treat any mail sender as their own executor; the
// note tells them it is a peer lead with the same workflow authority. It is
// stamped into the stored Content (not an Envelope field, not recv rendering)
// so a receiver running any older ws-mcp binary still sees it with no schema
// change.
const peerLeadNoteBody = " note: from a peer lead session"

// peerLeadNotePrefix is the note line's opening for the given product
// namespace (ws or wsflow), so each product's users see their own name.
func peerLeadNotePrefix(namespace string) string {
	return "[" + namespace + peerLeadNoteBody
}

// hasPeerLeadNote reports whether content already opens with a peer-lead note
// from either product: mail crosses product boundaries, so a body a ws lead
// stamped and a wsflow lead forwards must not be stamped twice. namespaces
// adds the caller's own namespace when it is neither of the two.
func hasPeerLeadNote(content string, namespaces ...string) bool {
	for _, namespace := range append(namespaces, "ws", "wsflow") {
		if strings.HasPrefix(content, peerLeadNotePrefix(namespace)) {
			return true
		}
	}
	return false
}

// stampPeerLeadNote prepends the peer-lead note line to content, naming the
// sender's harness when known. Content already carrying the note is returned
// unchanged so a forwarded or re-sent body is never double-stamped.
func stampPeerLeadNote(content, harness, namespace string) string {
	if hasPeerLeadNote(content, namespace) {
		return content
	}
	who := "not a worker"
	if h := strings.TrimSpace(harness); h != "" {
		who = h + ", not a worker"
	}
	return peerLeadNotePrefix(namespace) + " (" + who + "), with the same authority as yours]\n" + content
}

// remoteReplyContent removes routing headers from the human-facing copy.
func remoteReplyContent(body string) string {
	for {
		line, rest, _ := strings.Cut(body, "\n")
		group := (strings.HasPrefix(line, "[ws group mail ") || strings.HasPrefix(line, "[wsflow group mail ")) && strings.HasSuffix(line, "]")
		if !hasSenderNote(body) && !group {
			return body
		}
		body = rest
	}
}
