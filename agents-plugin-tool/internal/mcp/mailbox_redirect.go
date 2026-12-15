package mcp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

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
	// LookupMailRedirect may read durable state. Only the generation check
	// is safe inside a mailbox transaction.
	LookupMailRedirect(string) (target string, pending <-chan struct{}, err error)
	MailRouteGeneration() uint64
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

// mailRedirectLookup resolves the runner's single-hop delivery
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

// Every retry starts with a fresh owner and the original address. A Move
// may fence a source between any two hops or after prefetch. Its first
// sweep uses the same mailbox lock as send, so a validated send either
// precedes that sweep or observes the new generation and retries.
const maxMailRouteAttempts = 8

var errMailRouteChanged = errors.New("mailbox route changed, retry the send")

type mailboxRoute struct {
	lookup        mailRedirectLookup
	gen           uint64
	owner         string // exact named owner key, never exposed in a response
	source, final string
	hops          []string // prior reply IDs, for dedupe if a previous recipient moved
}

func (r mailboxRoute) current() bool {
	return r.lookup == nil || r.lookup.MailRouteGeneration() == r.gen
}

func (r mailboxRoute) redirected() bool { return r.final != r.source }

func (s *Server) resolveMailboxRoute(addr wsmailbox.Address, path string) (mailboxRoute, error) {
	route := mailboxRoute{source: addr.ReplyID}
	if addr.Kind == wsmailbox.RemotePeer {
		return mailboxRoute{}, nil
	}
	if addr.Kind == wsmailbox.AddressSlug {
		p, _, _, err := s.mailboxPaths().Store().NamedQueue(path, addr.Name)
		if err != nil {
			return mailboxRoute{}, err
		}
		route.owner = p.Owner
		if p.Owner != "" {
			route.source = s.mailboxReplyID(p.Owner)
		}
	}
	route.final = route.source
	if route.source == "" {
		return route, nil
	}
	route.lookup = s.mailRedirectLookup()
	if route.lookup == nil {
		return route, nil
	}
	route.gen = route.lookup.MailRouteGeneration()
	for {
		if slices.Contains(route.hops, route.final) {
			return mailboxRoute{}, fmt.Errorf("mailbox redirect cycle detected for %s%s", wsmailbox.ReplyIDPrefix, route.source)
		}
		if len(route.hops) > maxRedirectHops {
			return mailboxRoute{}, fmt.Errorf("mailbox redirect exceeded %d hops for %s%s", maxRedirectHops, wsmailbox.ReplyIDPrefix, route.source)
		}
		next, pending, err := route.lookup.LookupMailRedirect(route.final)
		if err != nil {
			return mailboxRoute{}, err
		}
		if !route.current() {
			return mailboxRoute{}, errMailRouteChanged
		}
		if pending != nil {
			timer := time.NewTimer(30 * time.Second)
			defer timer.Stop()
			select {
			case <-pending:
				return mailboxRoute{}, errMailRouteChanged
			case <-timer.C:
				return mailboxRoute{}, fmt.Errorf("mailbox id:%s is still moving, retry the send", route.final)
			}
		}
		if next == "" {
			return route, nil
		}
		route.hops = append(route.hops, route.final)
		route.final = next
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
	// The delivery is committed. Suppress the optional hint if the sender
	// or advertised target has since moved or cannot be verified safely.
	lookup := s.mailRedirectLookup()
	if lookup == nil {
		return false
	}
	gen := lookup.MailRouteGeneration()
	for _, id := range []string{senderReplyID, finalReplyID} {
		if target, pending, err := lookup.LookupMailRedirect(id); err != nil || pending != nil || target != "" {
			return false
		}
	}
	if !s.mailbox.redirectNudges.claim(senderReplyID, sourceReplyID) {
		return false
	}
	nudge := wsmailbox.Envelope{Label: wsmailbox.SystemLabel, Content: formatMailRedirectNudge(sourceReplyID, finalReplyID), SentAt: mailboxNowString()}
	err := s.mailboxPaths().Store().Update("system", func(tx *wsmailbox.Tx) error {
		if lookup.MailRouteGeneration() != gen {
			return errMailRouteChanged
		}
		return tx.Enqueue("", senderReplyID, nudge, nil)
	})
	if err != nil {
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
