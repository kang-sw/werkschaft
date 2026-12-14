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
const mailStampDriftMax = 10 * time.Second

type mailOccurrence struct {
	start, end                                                 int
	entryStart                                                 int
	key, peer, direction, stamp, body, source, oldID, identity string
	refID                                                      string
	indent                                                     string
	ringAt                                                     string
	truncated, hasHint                                         bool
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
	envelopeRE    = regexp.MustCompile(`(?m)^(?:\([^\n()]+\) )?mail from ([^\n]+?)(?: \(([^\n()]+)\))?:(?: \[body-sha=([a-f0-9]{64})\])?\n`)
	bodyLabelRE   = regexp.MustCompile(`^\[mail-body ([a-f0-9]{16}) at [^\]\n]+\]\n`)
	referenceRE   = regexp.MustCompile(`\[mail-ref ([a-f0-9]{16}) at [^\]\n]+\]`)

	// Whole-payload scans: each returns exactly what its ^-anchored regex
	// above (or protectedTagPattern) returns, but skips to literal candidates.
	mailBlockScan     = newLineScan(`(?ms)`, `<mail\b([^>]*?)>\n(.*?)\n</mail>`, "<mail")
	wakeBlockScan     = newLineScan(`(?ms)`, `<wake\b([^>]*?)>\n(.*?)\n</wake>`, "<wake")
	recentEntryScan   = newLineScan(`(?m)`, `- id=([^\n ]+) from=([^\n ]+) at=([^\n ]+)(?: body-sha=([a-f0-9]{64}))?\n((?:  [^\n]*\n)*)`, "- id=")
	envelopeScan      = newLineScan(`(?m)`, `(?:\([^\n()]+\) )?mail from ([^\n]+?)(?: \(([^\n()]+)\))?:(?: \[body-sha=([a-f0-9]{64})\])?\n`, "mail from ")
	protectedTagScans = func() []lineScan {
		var scans []lineScan
		for _, tag := range protectedTags {
			scans = append(scans, newLineScan(`(?ms)`, protectedTagPattern(tag), "<"+tag))
		}
		return scans
	}()
	recentMailSectionRE = regexp.MustCompile(`(?ms)^<recent-mail>\n.*?^</recent-mail>\n?`)
)

// protectedTags frame bodies that are never scanned for triggering mail.
var protectedTags = []string{"dialog", "transcript", "failed-tools", "session-state", "rereads", "task", "lead-summary", "worker-summary", "tool-catalog"}

// protectedTagPattern is a protected block, without its leading ^ anchor.
func protectedTagPattern(tag string) string {
	return `<` + tag + `\b[^>]*>.*?^</` + tag + `>`
}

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
		body := strings.TrimRight(stripMailAmbient(strings.TrimRight(text[m[1]:end], "\r\n")), "\r\n")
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

func mailKey(key string) string { return strings.TrimSuffix(strings.TrimSpace(key), ".json") }
func peerKey(peer string) string {
	peer = strings.TrimSpace(peer)
	if peer == "unknown" {
		return "system"
	}
	return peer
}
func stampKey(stamp string) string {
	if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		return at.UTC().Format(time.RFC3339)
	}
	return ""
}

// ProjectRestore prefers bounded mail wakes in the retained chronological dialog.
// Only compaction restores enable omission; restart checkpoints may also carry
// a dialog and must retain the existing recent-mail projection.
func (p *MailProjection) ProjectRestore(payload, cause string) string {
	return p.project(payload, cause == "compaction" && strings.Contains(payload, "<dialog>"))
}

func (p *MailProjection) Project(payload string) string {
	return p.project(payload, false)
}

func (p *MailProjection) project(payload string, inlineDialog bool) string {
	var all []mailOccurrence
	// Framed dialog bodies are already escaped and bounded. Never scan user or
	// assistant text for mail-shaped prose, only actual mail wakes and input.
	var protected [][2]int
	for _, m := range mailBlockScan.findAll(payload) {
		a := attrsOf(payload[m[2]:m[3]])
		source := "dialog-mail"
		if a["title"] == "mailbox.send" {
			source = "tool-mail"
		}
		all = append(all, mailOccurrence{start: m[4], end: m[5], key: mailKey(a["history-key"]), peer: a["peer"], direction: a["direction"], stamp: stampKey(a["timestamp"]), body: payload[m[4]:m[5]], source: source, identity: a["body-sha"]})
	}
	for _, m := range wakeBlockScan.findAll(payload) {
		a := attrsOf(payload[m[2]:m[3]])
		if a["cause"] == "mail" {
			all = append(all, envelopeOccurrences(payload, m[4], m[5], "dialog-wake", mailKey(a["mail-id"]), stampKey(a["timestamp"]))...)
		}
	}
	for _, scan := range protectedTagScans {
		for _, m := range scan.findAll(payload) {
			protected = append(protected, [2]int{m[0], m[1]})
		}
	}
	for _, m := range recentEntryScan.findAll(payload) {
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
		all = append(all, mailOccurrence{start: m[10], end: m[11], entryStart: m[0], key: mailKey(payload[m[2]:m[3]]), peer: html.UnescapeString(payload[m[4]:m[5]]), direction: "recv", stamp: stampKey(payload[m[6]:m[7]]), body: strings.Join(lines, "\n"), identity: submatch(payload, m, 8), source: "recent-mail", indent: "  "})
	}
	for _, o := range envelopeOccurrences(payload, 0, len(payload), "triggering-mail", "", "") {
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
		all[i].truncated, all[i].hasHint = mailTruncation(all[i].body)
		if all[i].source == "triggering-mail" {
			all[i].truncated, all[i].hasHint = false, false
		}
		if ref := referenceRE.FindStringSubmatch(all[i].body); len(ref) > 0 && ref[0] == all[i].body {
			all[i].refID = ref[1]
		}
		if all[i].identity == "" && all[i].refID == "" {
			all[i].identity = MailBodyIdentity(all[i].body)
		}
	}
	// References retain their original source and clocks. Reattach them to the
	// labelled body before matching, so repeated projection cannot forget a
	// contradictory send clock or make a same-source repeat look cross-source.
	canonicalIDs := map[string]int{}
	for i, o := range all {
		if o.oldID != "" {
			canonicalIDs[o.oldID] = i
		}
	}
	for i := range all {
		if canonical, ok := canonicalIDs[all[i].refID]; ok && all[i].identity == "" {
			all[i].identity = all[canonical].identity
		}
	}
	groups := groupMailOccurrences(all)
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
		// Wakes have already passed the 1 KiB per-mail and 16 KiB dialog caps.
		// A previously projected reference has no body to promote. Keep its
		// recent-mail safety net rather than copying a potentially larger body
		// into the bounded wake or deleting the referenced canonical body.
		hasWake := false
		if inlineDialog {
			for _, i := range g.members {
				if all[i].source == "dialog-wake" && all[i].refID == "" {
					hasWake = true
					if all[g.canonical].source != "triggering-mail" {
						g.canonical = i
					}
					break
				}
			}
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
			if hasWake && o.source == "recent-mail" {
				all[i].start = o.entryStart
				text = ""
			} else if o.indent != "" {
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
	if inlineDialog && strings.Contains(result, "<recent-mail>") {
		result = recentMailSectionRE.ReplaceAllStringFunc(result, func(section string) string {
			if !recentEntryRE.MatchString(section) {
				return ""
			}
			return section
		})
	}
	return result
}

func envelopeOccurrences(payload string, start, end int, source, key, ringAt string) []mailOccurrence {
	text := payload[start:end]
	matches := envelopeScan.findAll(text)
	var out []mailOccurrence
	if len(matches) != 1 {
		key = ""
	}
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
		// Ambient context belongs to the wake, not the delivered mail body.
		bodyEnd = bodyStart + len(stripMailAmbient(text[bodyStart:bodyEnd]))
		// Relations are delivery metadata and must survive alongside the reference.
		if strings.HasPrefix(text[bodyStart:bodyEnd], "[relation: ") {
			if cut := strings.IndexByte(text[bodyStart:bodyEnd], '\n'); cut >= 0 {
				bodyStart += cut + 1
			}
		}
		out = append(out, mailOccurrence{start: start + bodyStart, end: start + bodyEnd, peer: html.UnescapeString(text[m[2]:m[3]]), direction: "recv", stamp: stampKey(submatch(text, m, 4)), body: EscapeFramingCloseTags(text[bodyStart:bodyEnd]), identity: submatch(text, m, 6), source: source, key: key, ringAt: ringAt})
	}
	return out
}

// stripMailAmbient recognizes only the trailing block appendAmbient emits.
func stripMailAmbient(body string) string {
	if strings.HasSuffix(body, "</ws-ambient>") {
		if at := strings.LastIndex(body, "\n\n<ws-ambient>"); at >= 0 {
			return body[:at]
		}
	}
	return body
}

var mailReadHintRE = regexp.MustCompile(`^\[truncated; call mailbox\.read\(id: "(?:[^"\\]|\\.)*"\) for full body\]$`)

func mailTruncation(body string) (truncated, hasHint bool) {
	body = strings.TrimRight(body, "\r\n")
	line := body[strings.LastIndexByte(body, '\n')+1:]
	if mailReadHintRE.MatchString(line) {
		return true, true
	}
	return line == restoredMailGenericNotice, false
}

func groupMailOccurrences(all []mailOccurrence) []mailGroup {
	var groups []mailGroup
	assigned := map[int]int{}
	add := func(i int) {
		o := all[i]
		seed := o.key
		if seed == "" {
			seed = fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%d", o.peer, o.direction, o.stamp, o.body, i)
		}
		digest := sha256.Sum256([]byte(seed))
		id := fmt.Sprintf("%x", digest[:8])
		if o.key == "" && o.oldID != "" {
			id = o.oldID
		}
		assigned[i] = len(groups)
		groups = append(groups, mailGroup{canonical: i, key: o.key, id: id, members: []int{i}, sources: map[string]bool{o.source: true}})
	}
	appendMember := func(g *mailGroup, i int) {
		g.members = append(g.members, i)
		g.sources[all[i].source] = true
	}
	valid := func(o mailOccurrence) bool {
		return o.body != "" && o.refID == ""
	}
	// Pass 1: a retained history key is authoritative; distinct keys stay apart.
	for i, o := range all {
		if !valid(o) || o.key == "" {
			continue
		}
		found := -1
		for j := range groups {
			if groups[j].key == o.key {
				found = j
				break
			}
		}
		if found < 0 {
			add(i)
		} else {
			appendMember(&groups[found], i)
			assigned[i] = found
		}
	}
	// Previously projected membership is already proven by the renderer's
	// labels, including unkeyed groups. Preserve it before either fallback pass.
	labelGroups := map[string]int{}
	for i, o := range all {
		if o.oldID == "" {
			continue
		}
		group, ok := assigned[i]
		if !ok {
			add(i)
			group = assigned[i]
		}
		labelGroups[o.oldID] = group
	}
	for i, o := range all {
		if group, ok := labelGroups[o.refID]; ok {
			appendMember(&groups[group], i)
			assigned[i] = group
			if groups[group].key == "" {
				groups[group].key = o.key
			}
		}
	}
	// Pass 2 retains the existing ordered, cross-source same-stamp pairing,
	// including two identical deliveries represented twice in each source.
	for i, o := range all {
		if _, ok := assigned[i]; ok || !valid(o) || o.key != "" {
			continue
		}
		found := -1
		for j, g := range groups {
			if g.sources[o.source] || o.stamp == "" {
				continue
			}
			for _, member := range g.members {
				c := all[member]
				if o.stamp == c.stamp && sameMailIdentity(o, c) {
					found = j
					break
				}
			}
			if found >= 0 {
				break
			}
		}
		if found < 0 {
			add(i)
		} else {
			appendMember(&groups[found], i)
		}
	}
	// Pass 3 computes every eligible partner before merging. Neither proximity
	// nor iteration order can choose between repeated equal-body deliveries.
	partners := make([][]int, len(groups))
	for a := range groups {
		for b := a + 1; b < len(groups); b++ {
			if mailDriftGroupsMatch(groups[a], groups[b], all) {
				partners[a] = append(partners[a], b)
				partners[b] = append(partners[b], a)
			}
		}
	}
	removed := make([]bool, len(groups))
	for a, ps := range partners {
		if len(ps) != 1 {
			continue
		}
		b := ps[0]
		if b < a || len(partners[b]) != 1 {
			continue
		}
		for _, i := range groups[b].members {
			appendMember(&groups[a], i)
		}
		if groups[a].key == "" {
			groups[a].key = groups[b].key
		}
		removed[b] = true
	}
	out := groups[:0]
	for i, g := range groups {
		if removed[i] {
			continue
		}
		if g.key != "" {
			digest := sha256.Sum256([]byte(g.key))
			g.id = fmt.Sprintf("%x", digest[:8])
		}
		for _, member := range g.members {
			if all[member].refID == "" && preferMailOccurrence(all[member], all[g.canonical]) {
				g.canonical = member
			}
		}
		out = append(out, g)
	}
	return out
}

func sameMailIdentity(a, b mailOccurrence) bool {
	return peerKey(a.peer) == peerKey(b.peer) && a.direction == b.direction && a.identity == b.identity
}

func preferMailOccurrence(a, b mailOccurrence) bool {
	if a.truncated != b.truncated {
		return !a.truncated
	}
	if !a.truncated && (a.source == "triggering-mail") != (b.source == "triggering-mail") {
		return a.source == "triggering-mail"
	}
	if a.truncated && a.hasHint != b.hasHint {
		return a.hasHint
	}
	return len(a.body) > len(b.body)
}

func mailDriftGroupsMatch(a, b mailGroup, all []mailOccurrence) bool {
	if a.key != "" && b.key != "" {
		return false
	}
	for source := range a.sources {
		if b.sources[source] {
			return false
		}
	}
	matched := false
	for _, i := range a.members {
		for _, j := range b.members {
			if !sameMailIdentity(all[i], all[j]) {
				return false
			}
			ok, comparable := causalDriftMatch(all[i], all[j])
			if comparable && !ok {
				return false
			}
			matched = matched || ok
		}
	}
	return matched
}

// causalDriftMatch returns comparable only when the source pair carries the
// clocks needed to prove the causal window. Missing clocks cannot prove drift.
func causalDriftMatch(a, b mailOccurrence) (bool, bool) {
	if a.source > b.source {
		a, b = b, a
	}
	ta, ea := time.Parse(time.RFC3339Nano, a.stamp)
	tb, eb := time.Parse(time.RFC3339Nano, b.stamp)
	between := func(earlier, later time.Time) bool {
		delta := later.Sub(earlier)
		return delta >= 0 && delta <= mailStampDriftMax
	}
	switch a.source + "/" + b.source {
	case "dialog-wake/recent-mail":
		if eb != nil {
			return false, false
		}
		if ring, err := time.Parse(time.RFC3339Nano, a.ringAt); err == nil {
			return (ea != nil || !tb.Before(ta)) && between(tb, ring), true
		}
		return ea == nil && between(ta, tb), ea == nil
	case "dialog-mail/dialog-wake":
		if ea != nil {
			return false, false
		}
		if ring, err := time.Parse(time.RFC3339Nano, b.ringAt); err == nil {
			return between(ta, ring), true
		}
		return eb == nil && between(tb, ta), eb == nil
	case "dialog-mail/recent-mail":
		return ea == nil && eb == nil && between(tb, ta), ea == nil && eb == nil
	case "recent-mail/triggering-mail":
		return ea == nil && eb == nil && between(tb, ta), ea == nil && eb == nil
	case "dialog-wake/triggering-mail":
		return ea == nil && eb == nil && ta.Equal(tb), ea == nil && eb == nil
	case "dialog-mail/triggering-mail":
		return ea == nil && eb == nil && between(tb, ta), ea == nil && eb == nil
	case "dialog-mail/tool-mail":
		return a.direction == "sent" && ea == nil && eb == nil && (between(ta, tb) || between(tb, ta)), a.direction == "sent" && ea == nil && eb == nil
	}
	return false, false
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

var toolCatalogBlockRE = regexp.MustCompile(`(?ms)^<tool-catalog hash="([^"\r\n<>]+)">\n.*?^</tool-catalog>`)
var toolCatalogHashRE = regexp.MustCompile(`<tool-catalog hash="([^"\r\n<>]+)"(?:>| status="current"/>)`)

// ExtractToolCatalogHash reads the catalog installed in the launch prompt.
func ExtractToolCatalogHash(text string) string {
	if match := toolCatalogHashRE.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

// DedupToolCatalog compares against the permanent launch prompt, never a prior
// restore: transient replacements do not survive the next compaction.
func DedupToolCatalog(bundle, installedHash string) string {
	if installedHash == "" {
		return bundle
	}
	return toolCatalogBlockRE.ReplaceAllStringFunc(bundle, func(block string) string {
		if ExtractToolCatalogHash(block) == installedHash {
			return `<tool-catalog hash="` + installedHash + `" status="current"/>`
		}
		return block
	})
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
