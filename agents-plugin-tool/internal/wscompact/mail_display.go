package wscompact

import (
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var (
	replyAddressRE    = regexp.MustCompile(`^Reply with mailbox\.send\(to: "(id:[A-Za-z0-9._-]+)"\)\.$`)
	turnDoneRE        = regexp.MustCompile(`^\[subagent (id:[A-Za-z0-9._-]+)(?: "(?:[^"\\]|\\.)*")?\] turn done$`)
	senderNoteRE      = regexp.MustCompile(`^\[(?:ws|wsflow) note: from (?:a peer lead session \((?:[A-Za-z0-9._-]+, )?not a worker\), with the same authority as yours|the user's Companion Brain \((?:[A-Za-z0-9._-]+, )?advisory/relayed assistant context — not an authoritative peer lead directive\))\]$`)
	whiteboardNudgeRE = regexp.MustCompile(`^Whiteboard lead nudge \((?:hourly|overdue|unblocked)(?:, (?:hourly|overdue|unblocked))*\)\.$`)
)

// MailDisplayBody removes only recognized leading delivery framing for recovery
// previews. Callers must derive identity and raw-title pairing before using it;
// this text is never written back to mailbox history or the conversation ring.
func MailDisplayBody(body string) string {
	body = wsmailbox.TrimRelationLine(body)
	line, rest, hasLine := strings.Cut(body, "\n")
	if hasLine && senderNoteRE.MatchString(strings.TrimSuffix(line, "\r")) {
		body = rest
		line, rest, hasLine = strings.Cut(body, "\n")
	}
	if reply := replyAddressRE.FindStringSubmatch(strings.TrimSuffix(line, "\r")); hasLine && reply != nil {
		next, tail, ok := strings.Cut(rest, "\n")
		if done := turnDoneRE.FindStringSubmatch(strings.TrimSuffix(next, "\r")); ok && done != nil && done[1] == reply[1] {
			return strings.TrimLeft(tail, "\r\n")
		}
		return body
	}
	if hasLine && turnDoneRE.MatchString(strings.TrimSuffix(line, "\r")) {
		return strings.TrimLeft(rest, "\r\n")
	}
	return body
}

func stripDeliveryHeader(body string) string {
	line, rest, ok := strings.Cut(body, "\n")
	if ok && restoreMailBatchHeadRE.MatchString(strings.TrimSuffix(line, "\r")) {
		return strings.TrimLeft(rest, "\r\n")
	}
	return body
}

// Hash annotations must already reflect the raw bodies before wrappers change.
func displayMailEnvelopes(body string) string {
	matches := envelopeRE.FindAllStringIndex(body, -1)
	var out strings.Builder
	pos := 0
	for i, m := range matches {
		end := len(body)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		out.WriteString(body[pos:m[1]])
		out.WriteString(MailDisplayBody(body[m[1]:end]))
		pos = end
	}
	out.WriteString(body[pos:])
	return out.String()
}

func ephemeralWake(item DialogItem) bool {
	if item.Truncated || item.Cause != "mail" {
		return false
	}
	body := stripDeliveryHeader(item.Text)
	matches := envelopeRE.FindAllStringSubmatchIndex(body, -1)
	if len(matches) != 1 || matches[0][0] != 0 {
		return false
	}
	m := matches[0]
	peer := peerKey(body[m[2]:m[3]])
	raw := strings.TrimSpace(wsmailbox.StripMailAmbient(strings.TrimRight(body[m[1]:], "\r\n")))
	preview := strings.TrimSpace(MailDisplayBody(raw))
	if preview == "(no final message)" {
		for _, line := range strings.SplitN(raw, "\n", 5) {
			if turnDoneRE.MatchString(strings.TrimSuffix(line, "\r")) {
				return true
			}
		}
	}
	line, _, _ := strings.Cut(raw, "\n")
	return peer == "system" && whiteboardNudgeRE.MatchString(strings.TrimSuffix(line, "\r"))
}
