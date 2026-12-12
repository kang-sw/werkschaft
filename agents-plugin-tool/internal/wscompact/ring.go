package wscompact

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
)

// RingDialogResult holds the recent-dialog excerpt and metadata derived from a
// conversation's wslive ring entries.
type RingDialogResult struct {
	// Items is the exact pre-render selection input, including compacted wakes.
	Items         []DialogItem
	Dialog        string
	Ticket        string
	Playbook      string
	LastCompactAt time.Time
}

// newestCompactCut returns the index of the newest successful RingCompact cut
// (CompactFailed == false), or -1 when no successful compaction exists.
func newestCompactCut(records []wslive.RingRecord) int {
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind == wslive.RingCompact && !records[i].CompactFailed {
			return i
		}
	}
	return -1
}

// HasPostCutDelta reports whether records contain any meaningful activity
// strictly after the newest successful RingCompact cut (CompactFailed == false).
// UI and lifecycle records (RingCompact, RingTurn, RingCard, RingUI,
// RingWhiteboardEffects, notices, empty turns) do not count as meaningful delta.
func HasPostCutDelta(records []wslive.RingRecord) bool {
	start := newestCompactCut(records) + 1
	noop := func(string, bool, bool) {}
	for _, rec := range records[start:] {
		e := rec.RingEntry
		switch e.Kind {
		case wslive.RingUser, wslive.RingReply:
			text := e.Text
			if e.Kind == wslive.RingUser {
				text = ringUserWithoutRestore(text)
			}
			if strings.TrimSpace(text) != "" {
				return true
			}
		case wslive.RingTools:
			if len(ringToolItems(e.Tools, noop)) > 0 {
				return true
			}
		case wslive.RingMail, wslive.RingWake:
			return true
		case wslive.RingCommand:
			if strings.TrimSpace(e.Command) != "" || strings.TrimSpace(e.Text) != "" {
				return true
			}
		}
	}
	return false
}

// BuildRingDialog projects wslive ring records (oldest first) into a rolling
// bounded ## Dialog section for a ws-managed compaction checkpoint across prior
// RingCompact cuts up to DialogBytes, while anchoring LastCompactAt to the
// newest successful RingCompact record and preferring post-cut Ticket/Playbook
// observations with pre-cut fallback.
func BuildRingDialog(records []wslive.RingRecord, ringRef string, secrets ...string) RingDialogResult {
	return buildRingDialog(records, 0, newestCompactCut(records), ringRef, secrets...)
}

// BuildPostCutRingDialog projects only the wslive ring records strictly after
// the newest successful RingCompact record (the summarizer delta window).
func BuildPostCutRingDialog(records []wslive.RingRecord, ringRef string, secrets ...string) RingDialogResult {
	cutIdx := newestCompactCut(records)
	return buildRingDialog(records, cutIdx+1, cutIdx, ringRef, secrets...)
}

func buildRingDialog(records []wslive.RingRecord, start, cutIdx int, ringRef string, secrets ...string) RingDialogResult {
	var out RingDialogResult
	if cutIdx >= 0 && cutIdx < len(records) {
		out.LastCompactAt = records[cutIdx].At
	}
	var preTicket, prePlaybook, postTicket, postPlaybook string
	inPostCut := false
	observeText := func(text string, checkSkill, clipped bool) {
		if checkSkill {
			if skill := SkillRE.FindStringSubmatch(text); len(skill) > 0 {
				if pb := NormalizePlaybook(skill[1]); pb != "" {
					if inPostCut {
						postPlaybook = pb
					} else {
						prePlaybook = pb
					}
				}
			}
		}
		if ticket := completeTicketRef(text, clipped); ticket != "" {
			if inPostCut {
				postTicket = ticket
			} else {
				preTicket = ticket
			}
		}
	}

	items := make([]DialogItem, 0, max(0, len(records)-start))
	lastReply := -1
	for i := start; i < len(records); i++ {
		inPostCut = i > cutIdx
		rec := records[i]
		e := rec.RingEntry
		switch e.Kind {
		case wslive.RingCompact:
			lastReply = -1
		case wslive.RingUser:
			e.Text = ringUserWithoutRestore(e.Text)
			observeText(e.Text, true, e.Truncated)
			if strings.TrimSpace(e.Text) != "" {
				items = append(items, DialogItem{
					Kind:      DialogUser,
					Timestamp: rec.At,
					Truncated: e.Truncated,
					Text:      e.Text,
				})
			}
		case wslive.RingReply:
			observeText(e.Text, false, e.Truncated)
			if strings.TrimSpace(e.Text) != "" {
				items = append(items, DialogItem{
					Kind:      DialogAssistant,
					Timestamp: rec.At,
					Truncated: e.Truncated,
					Text:      e.Text,
				})
				lastReply = len(items) - 1
			}
		case wslive.RingTurn:
			if lastReply >= 0 && !e.Truncated && e.Failed == 0 {
				items[lastReply].Completed = !items[lastReply].Truncated
			}
			lastReply = -1
		case wslive.RingTools:
			toolItems := ringToolItems(e.Tools, observeText)
			for j := range toolItems {
				toolItems[j].Timestamp = rec.At
			}
			items = append(items, toolItems...)
		case wslive.RingMail:
			observeText(e.Peer, false, e.Truncated)
			observeText(e.Title, false, e.Truncated)
			observeText(e.Text, false, e.Truncated)
			items = append(items, DialogItem{
				Kind:       DialogMail,
				Truncated:  e.Truncated,
				bodyBytes:  e.BodyBytes,
				Timestamp:  rec.At,
				HistoryKey: e.HistoryKey,
				Direction:  string(e.Direction),
				Peer:       e.Peer,
				Title:      e.Title,
				Text:       e.Text,
			})
		case wslive.RingWake:
			observeText(e.Cause, false, e.Truncated)
			observeText(e.Source, false, e.Truncated)
			observeText(e.Caption, false, e.Truncated)
			observeText(e.Text, false, e.Truncated)
			items = append(items, DialogItem{
				Kind:      DialogWake,
				Truncated: e.Truncated,
				bodyBytes: e.BodyBytes,
				Timestamp: rec.At,
				Cause:     e.Cause,
				Source:    e.Source,
				Caption:   e.Caption,
				Text:      e.Text,
			})
		case wslive.RingCommand:
			observeText(e.Command, false, e.Truncated)
			observeText(e.Text, false, e.Truncated)
			items = append(items, DialogItem{
				Kind:      DialogCommand,
				Timestamp: rec.At,
				Command:   e.Command,
				Text:      e.Text,
			})
			// Skip UI / lifecycle-only rows: RingCompact, RingCard, RingUI,
			// RingWhiteboardEffects, notice, and unknown kinds.
		}
	}
	out.Ticket = postTicket
	if out.Ticket == "" {
		out.Ticket = preTicket
	}
	out.Playbook = postPlaybook
	if out.Playbook == "" {
		out.Playbook = prePlaybook
	}
	compactConsumedExecWakes(items)
	out.Items = items
	pointer := ""
	if ref := strings.TrimSpace(ringRef); ref != "" {
		pointer = "Conversation ring (relative to the session directory): " + ref
	}
	out.Dialog = BuildDialog(pointer, items, DialogBytes, secrets...)
	return out
}

func ringToolItems(ts *wslive.ToolSummary, observe func(string, bool, bool)) []DialogItem {
	if ts == nil {
		return nil
	}
	var items []DialogItem
	hasCallArgs := false
	for _, batch := range ts.Batches {
		hasCallArgs = hasCallArgs || len(batch.CallArgs) > 0
		for _, call := range batch.CallArgs {
			name := strings.TrimSpace(call.Name)
			if name == "" || toolSearch(name) {
				continue
			}
			observe(call.ArgsPreview, false, utf8.RuneCountInString(call.ArgsPreview) >= wslive.ArgsPreviewCap)
			items = append(items, DialogItem{
				Kind:       DialogTool,
				ToolCallID: call.ID,
				ToolName:   name,
				ToolArgs:   call.ArgsPreview,
				ToolFailed: call.Failed,
			})
		}
	}
	if hasCallArgs {
		return items
	}
	for _, tally := range ts.Tools {
		name := strings.TrimSpace(tally.Name)
		if name == "" || toolSearch(name) {
			continue
		}
		observe(name, false, false)
		items = append(items, DialogItem{
			Kind:      DialogTool,
			ToolName:  name,
			ToolCalls: tally.Calls,
		})
	}
	return items
}

// ringUserWithoutRestore removes prior recovery scaffolding before projecting
// history. Keep any real input following the bundle; a truncated restore has
// no remaining user input to recover.
func ringUserWithoutRestore(text string) string {
	for {
		trimmed := strings.TrimSpace(text)
		if !strings.HasPrefix(trimmed, "<ws-restore>") && !strings.HasPrefix(trimmed, "<ws-restore ") {
			return text
		}
		_, tail, closed := strings.Cut(trimmed, "</ws-restore>")
		if !closed {
			return ""
		}
		text = strings.TrimSpace(tail)
	}
}

// completeTicketRef rejects stems cut by a preview ceiling. A complete ticket
// path wins over prose mentions; a bare stem at a known clipped boundary has
// no evidence of completion and must not replace an earlier complete ticket.
func completeTicketRef(text string, clipped bool) string {
	var fallback string
	for _, loc := range TicketRefRE.FindAllStringIndex(text, -1) {
		ref := text[loc[0]:loc[1]]
		suffix := text[loc[1]:]
		structured := strings.HasPrefix(ref, "ai-docs/tickets/") && strings.HasSuffix(ref, ".md")
		if !structured && (strings.HasPrefix(suffix, "...") || strings.HasPrefix(suffix, "…") || strings.HasPrefix(suffix, "-")) {
			continue
		}
		partialExtension := strings.HasPrefix(suffix, ".m") && !strings.HasPrefix(suffix, ".md")
		if !structured && (clipped && strings.TrimSpace(suffix) == "" || partialExtension) {
			continue
		}
		if structured {
			return ref
		}
		if fallback == "" {
			fallback = ref
		}
	}
	return fallback
}
