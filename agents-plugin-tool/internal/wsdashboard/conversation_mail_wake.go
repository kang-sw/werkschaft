package wsdashboard

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var mailBatchHead = regexp.MustCompile(`^\[(?:ws|wsflow) mailbox\] ([1-9][0-9]*) message\(s\) arrived for session_key ([^\s.]+)\. They were already received through mailbox\.recv; do not call it again for these\.$`)

func isMailLegend(line string) bool {
	senders, ok := strings.CutPrefix(line, "[senders: ")
	if !ok || strings.ContainsAny(senders, "\r\n") {
		return false
	}
	senders, ok = strings.CutSuffix(senders, "]")
	return ok && strings.TrimSpace(senders) != ""
}

// trimMailLegend mirrors mcp.trimMailLegend for a standalone legend ahead
// of a headless envelope.
func trimMailLegend(text string) string {
	if !strings.HasPrefix(text, "[senders: ") {
		return text
	}
	line, rest, ok := strings.Cut(text, "\n\n")
	if !ok || !isMailLegend(line) || !strings.HasPrefix(rest, "mail from ") {
		return text
	}
	return rest
}

// Only the first envelope carries the recipient and count. Leave malformed
// heads in place so they cannot pass as bare envelopes or batch members.
func splitMailWake(text string) (envelope, recipient string, count int) {
	if !strings.HasPrefix(text, "[ws") {
		return trimMailLegend(text), "", 0
	}
	head, rest, ok := strings.Cut(text, "\n\n")
	if !ok {
		return text, "", 0
	}
	line, legend, hasLegend := strings.Cut(head, "\n")
	batch := mailBatchHead.FindStringSubmatch(line)
	if batch == nil || (hasLegend && !isMailLegend(legend)) {
		return text, "", 0
	}
	count, err := strconv.Atoi(batch[1])
	if err != nil {
		return text, "", 0
	}
	return rest, batch[2], count
}

// Parse only the first line. The body may itself quote entire envelopes.
func mailWakeSenderBody(envelope string) (peer, body string) {
	line, body, ok := strings.Cut(envelope, "\n")
	if !ok || !strings.HasSuffix(line, ":") {
		return "", ""
	}
	peer, ok = strings.CutPrefix(strings.TrimSuffix(line, ":"), "mail from ")
	if !ok {
		return "", ""
	}
	if open := strings.LastIndex(peer, " ("); open >= 0 {
		stamp, closed := strings.CutSuffix(peer[open+2:], ")")
		if !closed {
			return "", ""
		}
		if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil {
			return "", ""
		}
		peer = peer[:open]
	}
	return peer, wsmailbox.StripMailAmbient(body)
}

// Index the original page before projecting any matches. Steer confirmations
// may be interleaved, and neither claim time nor proximity disambiguates
// repeated deliveries or reclaimed history.
func linkMailWakes(entries []ConvEntry, self string) {
	if self == "" {
		return
	}
	type key struct{ peer, body string }
	type claim struct{ mail, wake, count, uses int }
	claims := make(map[key]claim)
	for i := range entries {
		mail := &entries[i]
		if mail.Kind != wslive.RingMail || mail.Direction != wslive.MailRecv || !mail.HasBody || mail.Peer == "" {
			continue
		}
		k := key{mail.Peer, mail.Body}
		c := claims[k]
		c.mail, c.count = i, c.count+1
		claims[k] = c
	}
	if len(claims) == 0 {
		return
	}
	for i := range entries {
		wake := &entries[i]
		if !wake.MailWake() || wake.Truncated {
			continue
		}
		envelope, recipient, count := splitMailWake(wake.Text)
		if count > 0 {
			// Live-state scrubbing can replace the session key with id:<reply-id>.
			id, scrubbed := strings.CutPrefix(recipient, wsmailbox.ReplyIDPrefix)
			if !scrubbed {
				id = wsmailbox.ReplyID(recipient)
			}
			if id != self {
				continue
			}
		}
		peer, body := mailWakeSenderBody(envelope)
		k := key{peer, wsmailbox.TrimRelationLine(body)}
		c := claims[k]
		if c.count == 1 {
			c.wake, c.uses = i, c.uses+1
			claims[k] = c
		}
	}
	for _, c := range claims {
		if c.count != 1 || c.uses != 1 {
			continue
		}
		wake, mail := entries[c.wake], entries[c.mail]
		// Retained system history must not turn a nudge into a peer card.
		// Legacy "unknown" nudges have no system identity to claim.
		if mail.Peer == wsmailbox.SystemLabel || mail.Peer == "unknown" {
			if _, topics := wake.boardNudge(); len(topics) > 0 {
				entries[c.mail].MailWakeSuppressed = mail.Peer == wsmailbox.SystemLabel
				continue
			}
		}
		mail.Key, mail.At = wake.Key, wake.At
		mail.Cause, mail.Source, mail.Caption, mail.Text = wake.Cause, wake.Source, wake.Caption, wake.Text
		mail.BodyBytes = max(mail.BodyBytes, wake.BodyBytes)
		entries[c.wake] = mail
		entries[c.mail].MailWakeSuppressed = true
	}
}

// formatMailBatch puts the header on only the first mail; runner emits one
// wake per mail. The count bounds membership, including peer/malformed mails.
// Without that header (for example at a page boundary), do not infer a batch.
func collapseBoardNudges(entries []ConvEntry) {
	remaining, run, source := 0, -1, ""
	for i := range entries {
		e := &entries[i]
		if !e.MailWake() && !e.MatchedMailWake() {
			remaining, run = 0, -1
			continue
		}
		envelope, _, count := splitMailWake(e.Text)
		if count > 0 {
			remaining = count
			run, source = -1, e.Source
		} else if e.Source != source || strings.HasPrefix(envelope, "[") {
			remaining = 0
		}
		if remaining <= 0 {
			run = -1
			continue
		}
		remaining--
		if e.MatchedMailWake() {
			// A peer consumes one slot but only ends the adjacent nudge run.
			run = -1
			continue
		}
		if _, topics := e.boardNudge(); len(topics) == 0 {
			run = -1
			continue
		}
		if run < 0 {
			run = i
			continue
		}
		first := &entries[run]
		if len(first.BoardNudgeMails) == 0 {
			first.BoardNudgeMails = []string{first.Text}
			first.BoardNudgeBytes = max(first.BodyBytes, len(first.Text))
		}
		first.BoardNudgeMails = append(first.BoardNudgeMails, e.Text)
		first.BoardNudgeBytes += max(e.BodyBytes, len(e.Text))
		e.MailWakeSuppressed = true
	}
}

// Recognize system and legacy senderless nudges from the raw wake text,
// independently of whether the mailbox history still holds their bodies.
func (e ConvEntry) boardNudge() (reasons, topics []string) {
	if !e.MailWake() || e.Truncated || e.Peer != "" {
		return nil, nil
	}
	if len(e.BoardNudgeMails) == 0 {
		return boardNudgeMail(e.Text)
	}
	for _, text := range e.BoardNudgeMails {
		r, t := boardNudgeMail(text)
		for _, reason := range r {
			if !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
		}
		for _, topic := range t {
			if !slices.Contains(topics, topic) {
				topics = append(topics, topic)
			}
		}
	}
	return reasons, topics
}

// The state token uses the existing mail-wake replacement path when a window
// grows/shrinks a collapsed run. The same token invalidates its cached HTML.
func (e ConvEntry) BoardNudgeState() string {
	if len(e.BoardNudgeMails) < 2 {
		return ""
	}
	return fmt.Sprintf("nudge-%x", sha256.Sum256([]byte(strings.Join(e.BoardNudgeMails, "\x00"))))
}

func (e ConvEntry) WakeText() string {
	if len(e.BoardNudgeMails) > 1 {
		return strings.Join(e.BoardNudgeMails, "\n\n")
	}
	return e.Text
}

func boardNudgeMail(text string) (reasons, topics []string) {
	envelope, _, _ := splitMailWake(text)
	from, body := mailWakeSenderBody(envelope)
	if from != "unknown" && from != wsmailbox.SystemLabel {
		return nil, nil
	}
	line, rest, ok := strings.Cut(body, "\n")
	reasonText, prefix := strings.CutPrefix(line, "Whiteboard lead nudge (")
	reasonText, suffix := strings.CutSuffix(reasonText, ").")
	if !ok || !prefix || !suffix {
		return nil, nil
	}
	seenReasons := map[string]bool{}
	for _, reason := range strings.Split(reasonText, ", ") {
		switch reason {
		case "overdue", "unblocked", "hourly":
			if !seenReasons[reason] {
				reasons = append(reasons, reason)
				seenReasons[reason] = true
			}
		default:
			return nil, nil
		}
	}
	seenTopics := map[string]bool{}
	for _, line := range strings.Split(rest, "\n") {
		bullet, ok := strings.CutPrefix(line, "- ")
		if !ok || bullet == "none" {
			continue
		}
		label := ""
		if i := strings.Index(bullet, "; owner "); i >= 0 && seenReasons["overdue"] {
			label = bullet[:i]
		} else if i := strings.Index(bullet, ": ready to proceed; "); i >= 0 && seenReasons["unblocked"] {
			label = bullet[:i]
		} else if i := strings.LastIndex(bullet, ": "); i >= 0 && seenReasons["hourly"] {
			label = bullet[:i]
		}
		label = strings.TrimSpace(label)
		if label == "" {
			return nil, nil
		}
		if !seenTopics[label] {
			topics = append(topics, label)
			seenTopics[label] = true
		}
	}
	if len(topics) == 0 {
		return nil, nil
	}
	return reasons, topics
}

func (e ConvEntry) MatchedMailWake() bool { return e.Kind == wslive.RingMail && e.Cause == "mail" }

// MailBytes returns the payload byte count for a mail or mail-wake row,
// combining persisted BodyBytes, hydrated Body, matched wake Text, and
// summed collapsed board-nudge payloads.
func (e ConvEntry) MailBytes() int {
	if e.Kind == wslive.RingMail {
		if e.MatchedMailWake() {
			return max(e.BodyBytes, len(e.Body), len(e.Text))
		}
		return max(e.BodyBytes, len(e.Body))
	}
	if e.MailWake() {
		if e.BoardNudgeBytes > 0 {
			return e.BoardNudgeBytes
		}
		return max(e.BodyBytes, len(e.WakeText()))
	}
	return 0
}

// MailTokText formats the added-context token estimate ("+N") for mail and
// mail-wake rows using the same formula as tool/activity rows.
func (e ConvEntry) MailTokText() string {
	return estContextText(0, e.MailBytes())
}

// MailTokTitle formats the single-payload tooltip ("~N tok (X B)") for mail
// and mail-wake rows.
func (e ConvEntry) MailTokTitle() string {
	b := e.MailBytes()
	est := estContextTokens(0, b)
	if est <= 0 {
		return ""
	}
	return "~" + compactTokens(est) + " tok (" + fmtBytes(int64(b)) + ")"
}
