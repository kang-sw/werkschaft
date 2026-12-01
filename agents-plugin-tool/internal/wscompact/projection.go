package wscompact

import (
	"crypto/sha256"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MailProjection is transient derived state for one delivered recovery payload.
// Project receives already-budgeted text, including restore, checkpoint and the
// triggering input together. It never reads history or changes delivery state.
type MailProjection struct{}

const mailProjectionAllowance = 80

type mailOccurrence struct {
	start, end                                                 int
	key, peer, direction, stamp, body, source, oldID, identity string
	indent                                                     string
}

type mailGroup struct {
	canonical int
	key, id   string
	members   []int
	sources   map[string]bool
}

var (
	mailBlockRE   = regexp.MustCompile(`(?ms)^<mail\b([^>]*?)>\n(.*?)\n</mail>`)
	wakeBlockRE   = regexp.MustCompile(`(?ms)^<wake\b([^>]*?)>\n(.*?)\n</wake>`)
	mailAttrRE    = regexp.MustCompile(`([a-z-]+)="([^"]*)"`)
	recentEntryRE = regexp.MustCompile(`(?m)^- id=([^\n ]+) from=([^\n ]+) at=([^\n ]+)(?: body-sha=([a-f0-9]{64}))?\n((?:  [^\n]*\n)*)`)
	envelopeRE    = regexp.MustCompile(`(?m)^(?:\([^\n()]+\) )?mail from ([^\n]+?) \(([^\n()]+)\):(?: \[body-sha=([a-f0-9]{64})\])?\n`)
	bodyLabelRE   = regexp.MustCompile(`^\[mail-body ([a-f0-9]{16}) at [^\]\n]+\]\n`)
	referenceRE   = regexp.MustCompile(`\[mail-ref ([a-f0-9]{16}) at [^\]\n]+\]`)
)

// MailBodyIdentity is derived before a renderer bounds a body. It travels only
// in existing recovery text metadata, never in raw ring/mail records or stores.
func MailBodyIdentity(body string) string {
	digest := sha256.Sum256([]byte(EscapeFramingCloseTags(body)))
	return fmt.Sprintf("%x", digest)
}

func submatch(text string, match []int, at int) string {
	if at+1 < len(match) && match[at] >= 0 {
		return text[match[at]:match[at+1]]
	}
	return ""
}

// annotateMailEnvelopes preserves the original identity in each envelope's
// existing header before whole-wake bounding can shorten its body.
func annotateMailEnvelopes(text string) string {
	matches := envelopeRE.FindAllStringSubmatchIndex(text, -1)
	var out strings.Builder
	pos := 0
	for i, m := range matches {
		if submatch(text, m, 6) != "" {
			continue
		}
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		body := strings.TrimRight(text[m[1]:end], "\r\n")
		if strings.HasPrefix(body, "[relation: ") {
			if _, rest, ok := strings.Cut(body, "\n"); ok {
				body = rest
			}
		}
		at := m[1] - 1
		out.WriteString(text[pos:at])
		fmt.Fprintf(&out, " [body-sha=%s]", MailBodyIdentity(body))
		pos = at
	}
	out.WriteString(text[pos:])
	return out.String()
}

func attrsOf(raw string) map[string]string {
	out := map[string]string{}
	for _, m := range mailAttrRE.FindAllStringSubmatch(raw, -1) {
		out[m[1]] = html.UnescapeString(m[2])
	}
	return out
}

func mailKey(key string) string  { return strings.TrimSuffix(strings.TrimSpace(key), ".json") }
func peerKey(peer string) string { return strings.TrimSpace(peer) }
func stampKey(stamp string) string {
	if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		return at.UTC().Format(time.RFC3339)
	}
	return ""
}

func (p *MailProjection) Project(payload string) string {
	var all []mailOccurrence
	// Framed dialog bodies are already escaped and bounded. Never scan user or
	// assistant text for mail-shaped prose, only actual mail wakes and input.
	var protected [][2]int
	for _, m := range mailBlockRE.FindAllStringSubmatchIndex(payload, -1) {
		a := attrsOf(payload[m[2]:m[3]])
		source := "dialog-mail"
		if a["title"] == "mailbox.send" {
			source = "tool-mail"
		}
		all = append(all, mailOccurrence{start: m[4], end: m[5], key: mailKey(a["history-key"]), peer: a["peer"], direction: a["direction"], stamp: stampKey(a["timestamp"]), body: payload[m[4]:m[5]], source: source, identity: a["body-sha"]})
	}
	for _, m := range wakeBlockRE.FindAllStringSubmatchIndex(payload, -1) {
		a := attrsOf(payload[m[2]:m[3]])
		if a["cause"] == "mail" {
			all = append(all, envelopeOccurrences(payload, m[4], m[5], "dialog-wake")...)
		}
	}
	for _, tag := range []string{"dialog", "session-state", "rereads", "task", "lead-summary", "worker-summary"} {
		re := regexp.MustCompile(`(?ms)^<` + tag + `\b[^>]*>.*?^</` + tag + `>`)
		for _, m := range re.FindAllStringIndex(payload, -1) {
			protected = append(protected, [2]int{m[0], m[1]})
		}
	}
	for _, m := range recentEntryRE.FindAllStringSubmatchIndex(payload, -1) {
		// Recognize only the renderer-owned recent-mail section.
		before := payload[:m[0]]
		if strings.LastIndex(before, "<recent-mail>") <= strings.LastIndex(before, "</recent-mail>") {
			continue
		}
		body := strings.TrimSuffix(payload[m[10]:m[11]], "\n")
		lines := strings.Split(body, "\n")
		for i := range lines {
			lines[i] = strings.TrimPrefix(lines[i], "  ")
		}
		all = append(all, mailOccurrence{start: m[10], end: m[11], key: mailKey(payload[m[2]:m[3]]), peer: html.UnescapeString(payload[m[4]:m[5]]), direction: "recv", stamp: stampKey(payload[m[6]:m[7]]), body: strings.Join(lines, "\n"), identity: submatch(payload, m, 8), source: "recent-mail", indent: "  "})
	}
	for _, o := range envelopeOccurrences(payload, 0, len(payload), "triggering-mail") {
		inside := false
		for _, span := range protected {
			if o.start >= span[0] && o.start < span[1] {
				inside = true
				break
			}
		}
		if !inside {
			all = append(all, o)
		}
	}
	slices.SortFunc(all, func(a, b mailOccurrence) int { return a.start - b.start })
	// Strip only our own body label when a previously projected dialog joins the
	// final payload. References remain tied to the surviving canonical identity.
	for i := range all {
		if m := bodyLabelRE.FindStringSubmatch(all[i].body); len(m) > 0 {
			all[i].oldID = m[1]
			all[i].body = all[i].body[len(m[0]):]
		}
		if all[i].identity == "" {
			all[i].identity = MailBodyIdentity(all[i].body)
		}
	}
	var groups []mailGroup
	for i, o := range all {
		if o.body == "" || referenceRE.FindString(o.body) == o.body {
			continue
		}
		found := -1
		for j, g := range groups {
			c := all[g.canonical]
			if o.key != "" && g.key != "" {
				if o.key == g.key {
					found = j
					break
				}
				continue
			}
			// Cross-source, one-to-one fallback. Two identical messages within the
			// same source remain two messages even with equal second-resolution times.
			if !g.sources[o.source] && o.stamp != "" && o.stamp == c.stamp && peerKey(o.peer) == peerKey(c.peer) && o.direction == c.direction && o.identity == c.identity {
				found = j
				break
			}
		}
		if found < 0 {
			seed := o.key
			if seed == "" {
				seed = fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%d", o.peer, o.direction, o.stamp, o.body, i)
			}
			digest := sha256.Sum256([]byte(seed))
			groups = append(groups, mailGroup{canonical: i, key: o.key, id: fmt.Sprintf("%x", digest[:8]), members: []int{i}, sources: map[string]bool{o.source: true}})
		} else {
			g := &groups[found]
			g.members = append(g.members, i)
			g.sources[o.source] = true
			if g.key == "" {
				g.key = o.key
			}
			// Prefer an untruncated full body; fallback matching itself requires exact
			// text, so this primarily selects a full keyed entry over a bounded one.
			if len(o.body) > len(all[g.canonical].body) {
				g.canonical = i
			}
		}
	}
	replacements := map[int]string{}
	// Even unmatched triggering mail must retain framing safety. Parsed bodies
	// are escaped in memory; never rewrite the underlying mailbox entry.
	for i, o := range all {
		if o.source == "triggering-mail" && o.oldID == "" {
			replacements[i] = o.body
		}
	}
	aliases := map[string]string{}
	for _, g := range groups {
		if len(g.members) < 2 {
			continue
		}
		c := all[g.canonical]
		for _, i := range g.members {
			o := all[i]
			if o.oldID != "" {
				aliases[o.oldID] = fmt.Sprintf("[mail-ref %s at %s]", g.id, c.source)
			}
			text := fmt.Sprintf("[mail-ref %s at %s]", g.id, c.source)
			if i == g.canonical {
				text = fmt.Sprintf("[mail-body %s at %s]\n%s", g.id, c.source, o.body)
			}
			if o.indent != "" {
				text = o.indent + strings.ReplaceAll(text, "\n", "\n"+o.indent) + "\n"
			}
			replacements[i] = text
		}
	}
	var out strings.Builder
	pos := 0
	for i, o := range all {
		replacement, ok := replacements[i]
		if !ok || o.start < pos {
			continue
		}
		out.WriteString(payload[pos:o.start])
		out.WriteString(replacement)
		pos = o.end
	}
	out.WriteString(payload[pos:])
	result := out.String()
	result = referenceRE.ReplaceAllStringFunc(result, func(ref string) string {
		match := referenceRE.FindStringSubmatch(ref)
		if replacement := aliases[match[1]]; replacement != "" {
			return replacement
		}
		return ref
	})
	return result
}

func envelopeOccurrences(payload string, start, end int, source string) []mailOccurrence {
	text := payload[start:end]
	matches := envelopeRE.FindAllStringSubmatchIndex(text, -1)
	var out []mailOccurrence
	for i, m := range matches {
		bodyStart, bodyEnd := m[1], len(text)
		if i+1 < len(matches) {
			bodyEnd = matches[i+1][0]
		}
		// Renderer framing and the batch separator are not mail content.
		for _, boundary := range []string{"\n</wake>", "\n</ws-restore>", "\n</compaction-checkpoint>"} {
			if cut := strings.Index(text[bodyStart:bodyEnd], boundary); cut >= 0 {
				bodyEnd = bodyStart + cut
			}
		}
		for bodyEnd > bodyStart && (text[bodyEnd-1] == '\n' || text[bodyEnd-1] == '\r') {
			bodyEnd--
		}
		// Relations are delivery metadata and must survive alongside the reference.
		if strings.HasPrefix(text[bodyStart:bodyEnd], "[relation: ") {
			if cut := strings.IndexByte(text[bodyStart:bodyEnd], '\n'); cut >= 0 {
				bodyStart += cut + 1
			}
		}
		out = append(out, mailOccurrence{start: start + bodyStart, end: start + bodyEnd, peer: html.UnescapeString(text[m[2]:m[3]]), direction: "recv", stamp: stampKey(text[m[4]:m[5]]), body: EscapeFramingCloseTags(text[bodyStart:bodyEnd]), identity: submatch(text, m, 6), source: source})
	}
	return out
}

var execFieldRE = regexp.MustCompile(`(?m)^(exec_id|status|exit_code|elapsed): ([^\n]+)$`)

func compactConsumedExecWakes(items []DialogItem) {
	completed := false
	for i := len(items) - 1; i >= 0; i-- {
		item := &items[i]
		if item.Kind == DialogAssistant && item.Completed {
			completed = true
		}
		if item.Kind != DialogWake || item.Cause != "background_exit" || !completed {
			continue
		}
		fields := map[string]string{}
		// Only the metadata prefix is authoritative; output can repeat field names.
		prefix := strings.SplitN(item.Text, "output", 2)[0]
		for _, m := range execFieldRE.FindAllStringSubmatch(prefix, -1) {
			if fields[m[1]] == "" {
				fields[m[1]] = m[2]
			}
		}
		code := fields["exit_code"]
		if strings.HasPrefix(fields["status"], "exited ") {
			code = strings.TrimPrefix(fields["status"], "exited ")
		}
		_, codeErr := strconv.Atoi(code)
		_, elapsedErr := time.ParseDuration(fields["elapsed"])
		if codeErr != nil || elapsedErr != nil || !strings.HasPrefix(fields["status"], "exited") || fields["exec_id"] == "" || (item.Source != "" && item.Source != fields["exec_id"]) {
			continue
		}
		item.Text = fmt.Sprintf("exec_id=%s exit_code=%s elapsed=%s; output handled; use exec.tail(exec_id) for retained output", fields["exec_id"], code, fields["elapsed"])
	}
}

// OmitWhiteboardQuickCard removes only the renderer-owned card section. The
// caller must have evidence of installed permanent guidance for this process.
func OmitWhiteboardQuickCard(bundle string) string {
	start := strings.Index(bundle, "\n### Whiteboard XML Quick-Card\n")
	if start < 0 {
		return bundle
	}
	end := len(bundle)
	for _, marker := range []string{"\n### ", "\n</session-state>"} {
		if at := strings.Index(bundle[start+1:], marker); at >= 0 && start+1+at < end {
			end = start + 1 + at
		}
	}
	return bundle[:start] + bundle[end:]
}
