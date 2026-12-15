package mcp

import (
	"fmt"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	// maxRedirectHops bounds single-hop Move redirect chain traversal
	// (A -> B -> ...). A chain requiring more than this many hops is rejected
	// as a delivery error without enqueuing anything.
	maxRedirectHops = 8

	// mailRedirectNudgeCap bounds the in-memory (sender, source) dedupe set;
	// cleared wholesale when full so per-send checks stay O(1) without scans.
	mailRedirectNudgeCap = 1024

	// mailRedirectNudgePrefix is the stable marker opening every system
	// redirect nudge posted back to a sender. Incoming content opening with
	// this prefix (after any leading routing headers) never triggers another
	// redirect nudge.
	mailRedirectNudgePrefix = "[mailbox redirect]"
)

type mailRedirectLookup interface {
	MailRedirect(replyID string) (target string, ok bool)
}

type retiredByMoveLookup interface {
	RetiredByMove(replyID string) bool
}

type mailRedirectNudgeKey struct {
	sender string
	source string
}

// mailRedirectNudgeSet tracks (sender, source) pairs that have already been
// sent a one-time redirect nudge. Its zero value is ready for concurrent use.
type mailRedirectNudgeSet struct {
	mu   sync.Mutex
	seen map[mailRedirectNudgeKey]struct{}
}

func (n *mailRedirectNudgeSet) claim(sender, source string) bool {
	key := mailRedirectNudgeKey{sender: sender, source: source}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen == nil {
		n.seen = make(map[mailRedirectNudgeKey]struct{})
	}
	if _, exists := n.seen[key]; exists {
		return false
	}
	if len(n.seen) >= mailRedirectNudgeCap {
		clear(n.seen)
	}
	n.seen[key] = struct{}{}
	return true
}

func (n *mailRedirectNudgeSet) forget(sender, source string) {
	n.mu.Lock()
	delete(n.seen, mailRedirectNudgeKey{sender: sender, source: source})
	n.mu.Unlock()
}

// mailRedirectLookup resolves the runner's in-memory single-hop redirect
// lookup. Leads receive the runner via s.agents; forwarding worker connections
// omit s.agents and reach the same runner via s.callerBinding.
func (s *Server) mailRedirectLookup() mailRedirectLookup {
	if s == nil {
		return nil
	}
	if r, ok := s.agents.(mailRedirectLookup); ok {
		return r
	}
	if r, ok := s.callerBinding.(mailRedirectLookup); ok {
		return r
	}
	return nil
}

func (s *Server) retiredByMoveLookup() retiredByMoveLookup {
	if s == nil {
		return nil
	}
	if r, ok := s.agents.(retiredByMoveLookup); ok {
		return r
	}
	if r, ok := s.callerBinding.(retiredByMoveLookup); ok {
		return r
	}
	return nil
}

func (s *Server) drainDeadBindingMail(replyID string) {
	if s == nil || replyID == "" {
		return
	}
	if runner, ok := s.agents.(interface{ DrainDeadBindingMail(string) }); ok {
		runner.DrainDeadBindingMail(replyID)
		return
	}
	if runner, ok := s.callerBinding.(interface{ DrainDeadBindingMail(string) }); ok {
		runner.DrainDeadBindingMail(replyID)
	}
}

// resolveMailRedirect resolves replyID across in-memory Move redirect hops
// with visited-set cycle detection and maxRedirectHops cap. Memory-only: never
// touches disk or wsmeta, and allocates nothing when replyID does not redirect.
func (s *Server) resolveMailRedirect(replyID string) (final string, redirected bool, err error) {
	if replyID == "" {
		return "", false, nil
	}
	lookup := s.mailRedirectLookup()
	if lookup == nil {
		return replyID, false, nil
	}
	rawNext, ok := lookup.MailRedirect(replyID)
	next := strings.TrimSpace(rawNext)
	if !ok || next == "" {
		return replyID, false, nil
	}
	visited := map[string]struct{}{replyID: {}}
	cur := replyID
	for hops := 1; ; hops++ {
		if _, seen := visited[next]; seen {
			return "", false, fmt.Errorf("mailbox redirect cycle detected for %s%s", wsmailbox.ReplyIDPrefix, replyID)
		}
		if hops > maxRedirectHops {
			return "", false, fmt.Errorf("mailbox redirect exceeded %d hops for %s%s", maxRedirectHops, wsmailbox.ReplyIDPrefix, replyID)
		}
		visited[next] = struct{}{}
		cur = next
		rawNext, ok = lookup.MailRedirect(cur)
		next = strings.TrimSpace(rawNext)
		if !ok || next == "" {
			return cur, true, nil
		}
	}
}

// isSystemMailboxEnvelope reports whether env is system-originated: it carries
// SystemLabel (or any display-only label) or has neither From nor ReplyTo.
func isSystemMailboxEnvelope(env wsmailbox.Envelope) bool {
	if strings.TrimSpace(env.Label) != "" {
		return true
	}
	return strings.TrimSpace(env.From) == "" && strings.TrimSpace(env.ReplyTo) == ""
}

// isMailRedirectNudgeContent reports whether content is itself a redirect
// nudge, ignoring any leading sender-note or group-marker routing lines.
func isMailRedirectNudgeContent(content string, namespaces ...string) bool {
	body := content
	for {
		trimmed := strings.TrimLeft(body, " \t\r\n")
		if strings.HasPrefix(trimmed, mailRedirectNudgePrefix) {
			return true
		}
		line, rest, hasNewline := strings.Cut(body, "\n")
		if !hasNewline {
			return false
		}
		if hasSenderNote(body, namespaces...) || isMailboxGroupMarkerLine(line, namespaces...) {
			body = rest
			continue
		}
		return false
	}
}

func isMailboxGroupMarkerLine(line string, namespaces ...string) bool {
	if !strings.HasSuffix(line, "]") {
		return false
	}
	for _, ns := range append(namespaces, "ws", "wsflow") {
		if ns != "" && strings.HasPrefix(line, "["+ns+" group mail ") {
			return true
		}
	}
	return false
}

func (s *Server) isSenderRetiredByMove(replyID string) bool {
	if replyID == "" {
		return false
	}
	if lookup := s.retiredByMoveLookup(); lookup != nil && lookup.RetiredByMove(replyID) {
		return true
	}
	if lookup := s.mailRedirectLookup(); lookup != nil {
		if target, ok := lookup.MailRedirect(replyID); ok && strings.TrimSpace(target) != "" {
			return true
		}
	}
	return false
}

func (s *Server) shouldPostMailRedirectNudge(env wsmailbox.Envelope, senderReplyID, sourceReplyID, finalReplyID string) bool {
	if senderReplyID == "" || sourceReplyID == "" || finalReplyID == "" {
		return false
	}
	if senderReplyID == sourceReplyID || senderReplyID == finalReplyID {
		return false
	}
	if isSystemMailboxEnvelope(env) {
		return false
	}
	if isMailRedirectNudgeContent(env.Content, s.runtimeNamespace()) {
		return false
	}
	if s.isSenderRetiredByMove(senderReplyID) {
		return false
	}
	return true
}

func formatMailRedirectNudge(sourceReplyID, finalReplyID string) string {
	return fmt.Sprintf(
		"%s Mail sent to %s%s was delivered to %s%s because that session moved and its reply-id changed. Address %s%s from now on.",
		mailRedirectNudgePrefix,
		wsmailbox.ReplyIDPrefix, sourceReplyID,
		wsmailbox.ReplyIDPrefix, finalReplyID,
		wsmailbox.ReplyIDPrefix, finalReplyID,
	)
}

// maybePostMailRedirectNudge posts at most one system redirect nudge per
// (senderReplyID, sourceReplyID) pair back to the sender and wakes the
// mailbox. Must be called outside any mailbox store transaction.
func (s *Server) maybePostMailRedirectNudge(sessionKey, senderRoot, senderReplyID, sourceReplyID, finalReplyID string, env wsmailbox.Envelope) bool {
	if !s.shouldPostMailRedirectNudge(env, senderReplyID, sourceReplyID, finalReplyID) {
		return false
	}
	if !s.mailbox.redirectNudges.claim(senderReplyID, sourceReplyID) {
		return false
	}
	text := formatMailRedirectNudge(sourceReplyID, finalReplyID)
	if err := s.mailboxPaths().Store().PostSystem(senderReplyID, wsmailbox.SystemLabel, text, mailboxNow()); err != nil {
		s.mailbox.redirectNudges.forget(senderReplyID, sourceReplyID)
		s.debugEvent("mailbox.redirect_nudge_error", map[string]any{"error": err.Error()})
		return false
	}
	s.wakeMailbox(sessionKey, senderRoot)
	return true
}

func addMailboxRedirect(result map[string]any, d mailboxDelivery) {
	if d.redirected && d.redirectTarget != "" {
		result["redirected_to"] = wsmailbox.ReplyIDPrefix + d.redirectTarget
	}
}

func mailboxRedirectText(d mailboxDelivery) string {
	if !d.redirected || d.redirectTarget == "" {
		return ""
	}
	return "redirected_to: " + wsmailbox.ReplyIDPrefix + d.redirectTarget + "\n"
}
