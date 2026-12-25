package wsagent

import "strings"

// parentMailInstruction is the worker instruction a claimed batch carries:
// the bodies of its parent-relation messages in batch order, joined by blank
// lines like a steered inbox batch. Only the structural relation counts —
// m.Relation as Drain computed it, else relation(m.Sender) — so peer, child,
// remote, and system mail never supply an instruction, whatever their bodies
// say. relation must not take c.mu (mailChanged passes Runner.mailRelation over
// its pre-drain snapshot).
func parentMailInstruction(mail []ClaimedMail, relation func(sender string) string) string {
	var parts []string
	for _, m := range mail {
		rel := m.Relation
		if rel == "" && m.Sender != "" && relation != nil {
			rel = relation(m.Sender)
		}
		if rel != "parent" {
			continue
		}
		if body := claimedMailBody(m); body != "" {
			parts = append(parts, body)
		}
	}
	return strings.Join(parts, "\n\n")
}

// claimedMailBody is m's raw body: Body when Drain supplied it, else Text
// without the envelope a Drain that leaves Body empty may still emit — an
// optional batch head, the "mail from ...:" line, and the "[relation: ...]"
// line (formatMailBatch / formatMailEnvelope in internal/mcp).
func claimedMailBody(m ClaimedMail) string {
	if body := strings.TrimSpace(m.Body); body != "" {
		return body
	}
	text := m.Text
	if !strings.HasPrefix(text, "mail from ") {
		i := strings.Index(text, "\n\nmail from ")
		if i < 0 {
			return strings.TrimSpace(text)
		}
		text = text[i+2:]
	}
	head, rest, _ := strings.Cut(text, "\n")
	if !strings.HasSuffix(strings.TrimSpace(head), ":") {
		return strings.TrimSpace(text)
	}
	if strings.HasPrefix(rest, "[relation: ") {
		_, rest, _ = strings.Cut(rest, "\n")
	}
	return strings.TrimSpace(rest)
}
