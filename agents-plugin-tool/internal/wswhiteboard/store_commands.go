package wswhiteboard

import (
	"github.com/kang-sw/devenv/internal/wsxmlcmd"
	"slices"
	"strconv"
	"strings"
	"time"
)

func applyAnswer(p *problems, work *State, cmd command, mark int, now time.Time, closedBy map[int]string) {
	ids := answerIDs(p, cmd)
	answer, answerOK := cmd.Attr("value")
	if !answerOK {
		p.Add("%s: required (\"\" records a policy comment)", cmd.At("value"))
	}
	if answerOK && answer != "" {
		answerOK = wsxmlcmd.NonEmpty(p, cmd.At("value"), answer)
	}
	quote := cmd.Body
	quoteOK := wsxmlcmd.NonEmpty(p, cmd.Label()+" body (the user's verbatim words)", quote)
	assumed, _ := wsxmlcmd.BoolAttr(p, cmd, "assumed")
	if !answerOK || !quoteOK {
		return
	}
	for _, id := range ids {
		label := cmd.Label() + " " + FormatID(id)
		idx := work.index(id)
		if idx < 0 {
			p.Add("%s: not in the store", label)
			continue
		}
		item := &work.Items[idx]
		switch item.Status {
		case StatusWithdrawn, StatusSuperseded:
			if by, ok := closedBy[id]; ok && item.Status == StatusWithdrawn {
				p.Add("%s: %s earlier in this batch withdrew it; put the answers before the close", label, by)
				continue
			}
			p.Add("%s: is %s; patch its status to open before answering it", label, item.Status)
			continue
		}
		comment := answer == "" && item.Class == ClassPolicy
		if answer == "" && !comment {
			p.Add("%s: empty value is only for a policy comment", label)
			continue
		}
		if !comment && item.Class == ClassPolicy && len(item.Options) > 0 && optionLetter(answer, len(item.Options)) == "" {
			p.Add("%s: a policy answer value starts with its option letter (%s); got %q", label, letterRange(len(item.Options)), answer)
			continue
		}
		status := StatusAnswered
		if assumed {
			status = StatusAssumed
		}
		if comment {
			status = StatusCommented
		}
		if item.Status == status && item.Answer == answer && item.AnswerQuote == quote {
			continue
		}
		item.Answer = answer
		item.AnswerQuote = quote
		item.AnsweredAt = now.UTC().Format(time.RFC3339)
		item.Changed = mark
		work.settle(item)
		item.Status = status
		if comment {
			work.AnswerSeq = mark
			work.eventItem(item.Topic, item.ID, now, "Item {{%d}} user commented [%s], lead's move; owner quote: %q", item.ID, item.Class, quote)
		} else if assumed {
			work.eventItem(item.Topic, item.ID, now, "Item {{%d}} assumed [%s]: %s; owner quote: %q", item.ID, item.Class, answer, quote)
		} else {
			work.AnswerSeq = mark
			work.eventItem(item.Topic, item.ID, now, "Item {{%d}} answered [%s]: %s; owner quote: %q", item.ID, item.Class, answer, quote)
		}
	}
}

// answerIDs reads an answer's id or ids attribute: exactly one of them, ids
// being space-separated positive numbers without repeats.
func answerIDs(p *problems, cmd command) []int {
	_, hasID := cmd.Attr("id")
	raw, hasIDs := cmd.Attr("ids")
	switch {
	case hasID && hasIDs:
		p.Add("%s: takes id or ids, not both", cmd.Label())
		return nil
	case hasID:
		if id, ok := wsxmlcmd.IntAttr(p, cmd, "id", true); ok {
			return []int{id}
		}
		return nil
	case !hasIDs:
		p.Add("%s: id (or ids) required", cmd.Label())
		return nil
	}
	var ids []int
	seen := map[int]bool{}
	for _, tok := range strings.Fields(raw) {
		id, err := strconv.Atoi(tok)
		if err != nil || id < 1 {
			p.Add("%s: %q is not a positive number", cmd.At("ids"), tok)
			continue
		}
		if seen[id] {
			p.Add("%s: %s is listed twice", cmd.At("ids"), FormatID(id))
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 && len(strings.Fields(raw)) == 0 {
		p.Add("%s: must list at least one id", cmd.At("ids"))
	}
	return ids
}

// patchClearValues are the list fields a patch's clear attribute empties.
var patchClearValues = []string{"options", "links"}

// applyPatch edits one item and returns its ID, 0 when the id attribute is
// unusable. Class and options change only on an item that is open once the
// patch's own status change applies, so one patch can reopen a settled item,
// reclass it, and give it new options: a stored answer means something only
// under the class and options it was given. A patch that really changes the
// title, the class, or the options of an item open after the patch, or sets a
// settled or assumed item back to open, is a re-ask and stamps ReaskedAt with
// now: the title and the options carry the question, so a rewritten title asks
// it again. A title fix on an item the patch leaves settled stamps nothing.
func applyPatch(p *problems, work *State, cmd command, mark int, now time.Time) int {
	before := len(p.List)
	idx, id := -1, 0
	if n, ok := wsxmlcmd.IntAttr(p, cmd, "id", true); ok {
		id = n
		if idx = work.index(n); idx < 0 {
			p.Add("%s: %s is not in the store", cmd.At("id"), FormatID(n))
		}
	}
	f := readItemFields(p, cmd)
	status := ""
	if _, present := cmd.Attr("status"); present {
		status, _ = wsxmlcmd.EnumAttr(p, cmd, "status", patchStatusValues)
	}
	class := ""
	if _, present := cmd.Attr("class"); present {
		class, _ = wsxmlcmd.EnumAttr(p, cmd, "class", classValues)
	}
	clear := map[string]bool{}
	if raw, present := cmd.Attr("clear"); present {
		for _, tok := range strings.Fields(raw) {
			if !slices.Contains(patchClearValues, tok) {
				p.Add("%s: must name %s; got %q", cmd.At("clear"), strings.Join(patchClearValues, " or "), tok)
				continue
			}
			clear[tok] = true
		}
	}
	if clear["options"] && f.hasOptions {
		p.Add("%s: clear=\"options\" and <wb:option> fields contradict each other", cmd.Label())
	}
	if clear["links"] && f.hasLinks {
		p.Add("%s: clear=\"links\" and <wb:link> fields contradict each other", cmd.Label())
	}
	if idx < 0 {
		return 0
	}
	prev := work.Items[idx]
	next := prev
	// The open checks below read the status this patch leaves the item in.
	after := prev.Status
	if status != "" {
		after = status
	}
	if f.title != nil && wsxmlcmd.NonEmpty(p, cmd.At("<wb:title>"), *f.title) {
		next.Title = *f.title
	}
	// Clearing a non-policy item's options repairs legacy residue (an older
	// daemon stored them; checkPolicyShape refuses new ones and the view hides
	// them), so it needs no re-ask: its answer was never an option pick.
	repair := !f.hasOptions && prev.Class != ClassPolicy && class != ClassPolicy
	if f.hasOptions || clear["options"] {
		if after != StatusOpen && !repair {
			p.Add("%s: %s is %s; options change only on an open item, since its answer is stored as an option letter (send status=\"open\" in the same patch to re-ask it)", cmd.At("<wb:option>"), FormatID(next.ID), after)
		} else {
			next.Options = f.options
		}
	}
	if class != "" {
		if after != StatusOpen {
			p.Add("%s: %s is %s; class changes only on an open item, since its answer was given under its class (send status=\"open\" in the same patch to re-ask it)", cmd.At("class"), FormatID(next.ID), after)
		} else {
			next.Class = class
		}
	}
	if f.recommend != nil {
		next.Recommendation = *f.recommend
	}
	if f.why != nil {
		next.Rationale = *f.why
	}
	if f.hasLinks || clear["links"] {
		next.Links = f.links
	}
	// An open item that still holds legacy options must be repaired before
	// other edits. A closed one cannot change class or gain options, so a
	// patch that keeps it closed and leaves its shape alone (status, why,
	// title, links) is not held to the shape it was stored with.
	closedShapeKept := prev.Status != StatusOpen && after != StatusOpen &&
		!f.hasOptions && !clear["options"] && class == "" && f.recommend == nil
	if !closedShapeKept {
		checkPolicyShape(p, cmd.Label(), next)
	}
	if len(p.List) > before {
		return id
	}
	if after == prev.Status && next.Class == prev.Class && next.Title == prev.Title &&
		next.Recommendation == prev.Recommendation && next.Rationale == prev.Rationale &&
		slices.Equal(next.Options, prev.Options) && slices.Equal(next.Links, prev.Links) {
		return id
	}
	next.Changed = mark
	reopened := false
	if status != "" && status != next.Status {
		next.Status = status
		if status == StatusOpen {
			// Reopening asks the item again: its earlier answer no longer
			// stands. Withdrawn and superseded items keep theirs as history.
			reopened = true
			next.Settled = 0
			next.Answer, next.AnswerQuote, next.AnsweredAt = "", "", ""
		} else {
			work.settle(&next)
		}
	}
	retitled := next.Status == StatusOpen && next.Title != prev.Title
	if reopened || retitled || next.Class != prev.Class || !slices.Equal(next.Options, prev.Options) {
		next.ReaskedAt = now.UTC().Format(reaskLayout)
		next.Asked = mark
	}
	work.Items[idx] = next
	work.eventItem(next.Topic, id, now, "Item {{%d}} patched [%s] (%s -> %s): %s", id, next.Class, prev.Status, next.Status, next.Title)
	return id
}

// applyBody replaces a topic's body whole; an empty (or blank) body clears
// it. The same body again is no change.
func applyBody(p *problems, work *State, base bodyOrigins, cmd command, topicOf topicResolver, mark int, now time.Time) {
	name, ok := topicOf(cmd)
	if !ok {
		return
	}
	body := cmd.Body
	if strings.TrimSpace(body) == "" {
		if work.TopicBody(name) != "" {
			work.appendLegacyContent(name, "", now)
			work.event(name, now, "Content cleared.")
			work.clearTopicBody(name)
		}
		return
	}
	if fullDocument(body) {
		p.Add("%s: a topic body takes markdown with inline HTML, not a full document (found <!DOCTYPE or <html)", cmd.Label())
		return
	}
	if work.TopicBody(name) != body {
		work.setTopicBody(name, body, mark, base)
		work.reopenWithEvent(name, now)
		work.appendLegacyContent(name, body, now)
		work.event(name, now, "Content updated.")
	}
}

// applyEdit replaces one exact match of old in a topic's body with new, or
// every match with replace_all="true".
func applyEdit(p *problems, work *State, base bodyOrigins, cmd command, topicOf topicResolver, mark int, now time.Time) {
	name, nameOK := topicOf(cmd)
	all, _ := wsxmlcmd.BoolAttr(p, cmd, "replace_all")
	old, hasOld := cmd.Single(p, "wb:old")
	repl, hasNew := cmd.Single(p, "wb:new")
	if !hasOld {
		p.Add("%s: required", cmd.At("<wb:old>"))
	} else if old == "" {
		p.Add("%s: must be non-empty", cmd.At("<wb:old>"))
	}
	if !hasNew {
		p.Add("%s: required (empty deletes the match)", cmd.At("<wb:new>"))
	}
	if !nameOK || !hasOld || old == "" || !hasNew {
		return
	}
	i := work.topicDocIndex(name)
	if i < 0 || work.Topics[i].Body == "" {
		p.Add("%s: topic %q has no body; set one with <wb:body>", cmd.Label(), name)
		return
	}
	body := work.Topics[i].Body
	if cmd.LiteralAmbiguous("wb:old", body) {
		p.Add("%s: <wb:old> is ambiguous: its entities decode, and its text as written also occurs in topic %q's body; wrap the operand in <wb:raw>...</wb:raw> to match that literal text, or write the decoded characters directly", cmd.Label(), name)
		return
	}
	switch n := strings.Count(body, old); {
	case n == 0:
		p.Add("%s: <wb:old> matches nothing in topic %q's body", cmd.Label(), name)
		return
	case n > 1 && !all:
		p.Add("%s: <wb:old> matches %d places in topic %q's body; widen it to one or set replace_all=\"true\"", cmd.Label(), n, name)
		return
	}
	next := strings.ReplaceAll(body, old, repl)
	if strings.TrimSpace(next) == "" {
		work.appendLegacyContent(name, "", now)
		work.event(name, now, "Content cleared.")
		work.clearTopicBody(name)
		return
	}
	if fullDocument(next) {
		p.Add("%s: the edited body would hold a full document (found <!DOCTYPE or <html)", cmd.Label())
		return
	}
	if next != body {
		work.setTopicBody(name, next, mark, base)
		work.reopenWithEvent(name, now)
		work.appendLegacyContent(name, next, now)
		work.event(name, now, "Content edited.")
	}
}

// checkPolicyShape checks the resulting add or patch: only policy items
// carry options or a recommendation, which must name one of those options.
func checkPolicyShape(p *problems, label string, item Item) {
	if item.Class != ClassPolicy && (len(item.Options) > 0 || item.Recommendation != "") {
		p.Add("%s: options and recommendations are only for policy items; use class=\"policy\" for a pick, or clear=\"options\" and an empty <wb:recommend> to repair this item", label)
		return
	}
	if item.Recommendation == "" {
		return
	}
	if len(item.Options) == 0 {
		p.Add("%s <wb:recommend>: names an option letter, so it needs options", label)
		return
	}
	if optionLetter(item.Recommendation, len(item.Options)) == "" {
		p.Add("%s <wb:recommend>: starts with its option letter (%s), optionally followed by \": <why>\"; got %q", label, letterRange(len(item.Options)), item.Recommendation)
	}
}

// OptionLetterFor returns the letter of the option at index i (a, b, c...).
func OptionLetterFor(i int) string {
	return string(rune('a' + i))
}

// optionLetter returns the option letter s starts with when it is followed by
// the end of s or a non-letter, and the letter names one of count options.
func optionLetter(s string, count int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	letter := strings.ToLower(s[:1])
	if letter < "a" || letter > "z" || int(letter[0]-'a') >= count {
		return ""
	}
	if len(s) > 1 {
		next := s[1]
		if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') {
			return ""
		}
	}
	return letter
}

// SplitLetter splits an answer or recommendation into its option letter and
// the remaining text, trimmed of the separator.
func SplitLetter(s string, count int) (string, string) {
	letter := optionLetter(s, count)
	if letter == "" {
		return "", strings.TrimSpace(s)
	}
	rest := strings.TrimSpace(s)[1:]
	rest = strings.TrimLeft(rest, " :,;-–—)")
	return letter, strings.TrimSpace(rest)
}

func letterRange(count int) string {
	if count <= 1 {
		return "a"
	}
	return "a-" + OptionLetterFor(count-1)
}
