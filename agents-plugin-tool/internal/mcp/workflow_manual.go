package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// freshOnlyStart and freshOnlyEnd are the dedicated mode-gating marker tokens
// for the ws.workflow_manual tool. They are distinct from the product-mode
// markers (ws:full-only, ws:wsflow-only) and the override
// markers (ws:override:) so none of those passes consume or choke on them.
//
// Under playbook.read the markers surface verbatim as inert HTML comments
// (invisible when Markdown renders), preserving backward compatibility.
// The ONLY consumer is stripModeGatedRegion in this file. The shipped manual
// carries no gated region today; the helper stays as the generic mechanism.
const (
	freshOnlyStart = "<!-- ws:fresh-only:start -->"
	freshOnlyEnd   = "<!-- ws:fresh-only:end -->"
)

const workflowManualReadFullNotice = "If the host shows this result truncated or saved to a file, read it in full before acting: the session rules below are binding."

// freshBootstrapKey is the reserved sentinel that triggers fresh mode in
// ws.workflow_manual when a caller does not yet have a lead session key.
// It is an opaque, deliberately non-descriptive handshake token — no privilege
// cue, no semantic hint — mirroring ws.ferrule's "no semantic cue" rationale
// (260617 obscurity). It must NEVER appear in the advertised tool description,
// the session_key schema property text, or any error string. It is taught only
// in lead skill prose (lead-revive) so that subagents without that skill read
// cannot discover the fresh-bootstrap path.
const freshBootstrapKey = "obsidian-latch"

// stripModeGatedRegion removes the ws:fresh-only marker comment lines from
// body. When keepContent is true the inner lines between the marker pair are
// kept (fresh and fail-loud modes); when keepContent is false they are also
// removed (continue mode). Lines outside any marker pair are always kept.
//
// Robustness: an unclosed start marker is treated per keepContent for the
// remaining lines (defensive, mirrors applyOverrideMarkers behavior). Multiple
// gated regions in one body are all processed.
func stripModeGatedRegion(body string, keepContent bool) string {
	lines := strings.Split(body, "\n")
	result := make([]string, 0, len(lines))
	inRegion := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == freshOnlyStart {
			inRegion = true
			// drop the marker line itself
			continue
		}
		if trimmed == freshOnlyEnd {
			inRegion = false
			// drop the marker line itself
			continue
		}
		if inRegion && !keepContent {
			// drop inner content in continue mode
			continue
		}
		result = append(result, line)
	}
	return strings.Join(result, "\n")
}

// agendaSizeNudgeThreshold is the total stored agenda size, in bytes, at or
// above which session-state renders and agenda.set responses carry a cleanup
// note. It is calibrated on stored blob bytes: sessions holding only the typed
// resolver blobs (implement, proceed) sit around 2.1-2.5 KB, so a lower
// threshold would fire on sessions with nothing stale. 8 KB leaves roughly
// 5.7 KB (~1.5K tokens) for working blobs before the nudge fires; only the
// session-state render carries the blobs themselves, agenda.set returns one line.
const agendaSizeNudgeThreshold = 8192

// agendaTotalBytes sums the stored byte length of every agenda blob value.
// Key names are excluded, and the measure is the stored (compact) JSON, not
// the pretty-printed render, so the threshold does not drift with indentation.
func agendaTotalBytes(agenda map[string]json.RawMessage) int {
	total := 0
	for _, blob := range agenda {
		total += len(blob)
	}
	return total
}

// agendaSizeNote returns the cleanup note when the agenda total is at or above
// agendaSizeNudgeThreshold, and "" otherwise. It is stateless on purpose: the
// note repeats on every render or set while the total stays over the
// threshold, because a model that ignores a single nudge is the failure mode.
func agendaSizeNote(agenda map[string]json.RawMessage) string {
	total := agendaTotalBytes(agenda)
	if total < agendaSizeNudgeThreshold {
		return ""
	}
	return fmt.Sprintf("note: agenda totals %d bytes (threshold %d); clear stale blobs with agenda.clear (key, or all: true).", total, agendaSizeNudgeThreshold)
}

// whiteboardXMLQuickCard is appended inside ## Session State on hosted
// restore bundles (compaction or daemon restart) when whiteboard_enabled is
// active on a top-level lead, keeping exact wb:* attribute names at hand
// without extra disk I/O.
const whiteboardXMLQuickCard = "\n### Whiteboard XML Quick-Card\n" +
	"- `<wb:topic name=\"<stem>\" label?=\"...\" tickets?=\"...\">` (uses `name=`, NOT `id=`)\n" +
	"- `<wb:panel name=\"...\" recap=\"...\">` / `<wb:change><wb:old>...</wb:old><wb:new>...</wb:new></wb:change>`\n" +
	"- `<wb:log>` (single-line inline Markdown only)\n" +
	"- `<wb:reply about?=\"...\" panel?=\"name|pN\">~1-paragraph answer</wb:reply>`\n" +
	"- `<wb:add class=\"policy|technical|announced|check\">` (`<wb:title>`, `<wb:option>`, `<wb:recommend>`, `<wb:why>`)\n" +
	"- `<wb:answer id=\"N\" value=\"...\">` or `ids=\"N M\"` (root)\n" +
	"- `<wb:state value=\"discussing|researching|waiting|implementing|awaiting-confirmation\" owner?=\"...\" eta_minutes?=\"...\"/>`\n" +
	"- `<wb:eta minutes=\"<total>\" reason=\"...\"/>`, `<wb:close/>`\n"

// renderSessionState builds the ## Session State section from a session record.
// It renders agenda blobs (keyed alphabetically), open whiteboard topics'
// latest agent-line or panel-recap topic summaries, then the todo summary.
// Only scaffolding strings are handler-owned here; no manual prose.
func renderSessionState(rec sessionRecord) string {
	return renderSessionStateBody(rec, false)
}

func renderSessionStateBody(rec sessionRecord, includeWhiteboardQuickCard bool) string {
	var sb strings.Builder
	sb.WriteString("## Session State\n")

	// Agenda blobs: sort keys for deterministic output.
	if len(rec.Agenda) > 0 {
		keys := make([]string, 0, len(rec.Agenda))
		for k := range rec.Agenda {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			sb.WriteString(fmt.Sprintf("\n### agenda: %s\n", k))
			// Pretty-print the JSON blob.
			var pretty strings.Builder
			blob := rec.Agenda[k]
			var indent interface{}
			if err := json.Unmarshal(blob, &indent); err == nil {
				if indented, err := json.MarshalIndent(indent, "", "  "); err == nil {
					pretty.WriteString("```json\n")
					pretty.Write(indented)
					pretty.WriteString("\n```")
				} else {
					pretty.WriteString(string(blob))
				}
			} else {
				pretty.WriteString(string(blob))
			}
			sb.WriteString(pretty.String())
			sb.WriteString("\n")
		}
		if note := agendaSizeNote(rec.Agenda); note != "" {
			sb.WriteString("\n" + note + "\n")
		}
	}

	if rec.boardUnavailable {
		sb.WriteString("\nOpen-board summaries require the ws dashboard daemon, which owns the board.\n")
	} else {
		sb.WriteString(renderWhiteboardSummaries(rec.Whiteboard))
	}
	if includeWhiteboardQuickCard {
		sb.WriteString(whiteboardXMLQuickCard)
	}

	// Todo summary.
	if len(rec.Todos) > 0 {
		sb.WriteString("\n### Todos\n")
		sb.WriteString(renderTodos(rec.Todos, false))
		sb.WriteString("\n")
	}

	return sb.String()
}

func renderHostedRestoreBundle(key, cause string, rec sessionRecord, children []wsagent.AgentChild, whiteboardQuickCard bool) string {
	return renderHostedRestoreBundleWithMail(key, cause, rec, children, whiteboardQuickCard, nil, 0)
}

const (
	restoreRecentMailMax               = 5
	restoreRecentMailByteBudget        = 10 << 10
	restoreRecentMailEntryMaxBytes     = 1024
	restoreRecentMailProjectionReserve = 80
)

func renderHostedRestoreBundleWithMail(key, cause string, rec sessionRecord, children []wsagent.AgentChild, whiteboardQuickCard bool, recentRecv []mailboxHistoryRecord, totalRecv int, catalogs ...string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<ws-restore cause=\"%s\">\n", wscompact.EscapeXMLAttr(cause))
	sb.WriteString("## Hosted Session Restore\n\n")
	fmt.Fprintf(&sb, "Your ws session key is `%s`. ", wscompact.EscapeFramingCloseTags(key))
	if cause == "compaction" {
		sb.WriteString("Context was compacted. ")
	} else {
		sb.WriteString("The daemon restarted. ")
	}
	sb.WriteString("This state was rendered immediately before delivery; keep using the same key.\n\n")
	sb.WriteString("<session-state>\n")
	sb.WriteString(strings.TrimRight(wscompact.EscapeFramingCloseTags(renderSessionStateBody(rec, whiteboardQuickCard)), "\n"))
	sb.WriteString("\n</session-state>\n\n")
	if target := renderHostedWorkTarget(rec.Agenda["implement"]); target != "none recorded\n" {
		sb.WriteString("<work-target>\n## Work Target\n")
		sb.WriteString(strings.TrimRight(wscompact.EscapeFramingCloseTags(target), "\n"))
		sb.WriteString("\n</work-target>\n\n")
	}
	sb.WriteString("<direct-children>\n## Direct Children\n")
	var childBuf strings.Builder
	if len(children) == 0 {
		childBuf.WriteString("none\n")
	} else {
		view := summarizeAgentChildrenWithLimit(children, 3)
		for _, child := range view.Active {
			fmt.Fprintf(&childBuf, "- %s", child.Address)
			if child.Label != "" {
				fmt.Fprintf(&childBuf, " (%s)", child.Label)
			}
			fmt.Fprintf(&childBuf, ": %s; tier=%s; authority=%s", child.State, child.Tier, child.Authority)
			if child.LastReport != "" {
				fmt.Fprintf(&childBuf, "; last=%s", child.LastReport)
			}
			if child.Error != "" {
				fmt.Fprintf(&childBuf, "; error=%s", child.Error)
			}
			childBuf.WriteString("\n")
		}
		for _, name := range view.RecentInactive {
			for _, child := range children {
				if child.Address == name.Address {
					fmt.Fprintf(&childBuf, "- %s: %s\n", name, child.State)
					break
				}
			}
		}
		childBuf.WriteString(view.summary())
	}
	sb.WriteString(strings.TrimRight(wscompact.EscapeFramingCloseTags(childBuf.String()), "\n"))
	sb.WriteString("\n</direct-children>\n")
	if mailSection := renderRecentMailRestoreSection(recentRecv, totalRecv); mailSection != "" {
		sb.WriteString("\n")
		sb.WriteString(mailSection)
	}
	for _, catalog := range catalogs {
		if catalog != "" {
			sb.WriteString("\n" + catalog + "\n")
		}
	}
	sb.WriteString("</ws-restore>\n")
	return sb.String()
}

func renderRecentMailRestoreSection(recent []mailboxHistoryRecord, totalRecv int) string {
	if len(recent) == 0 {
		return ""
	}
	if len(recent) > restoreRecentMailMax {
		recent = recent[:restoreRecentMailMax]
	}
	var b strings.Builder
	b.WriteString("<recent-mail>\n## Recent Mail\n")
	footer := ""
	if totalRecv > len(recent) {
		footer = fmt.Sprintf("Older received mail (%d total) available via `mailbox.history` and `mailbox.read(id)`.\n", totalRecv)
	}
	const closeTag = "</recent-mail>\n"
	truncatedFooter := "Call `mailbox.read(id)` to retrieve truncated message bodies verbatim.\n"
	remaining := restoreRecentMailByteBudget - b.Len() - len(closeTag) - max(len(footer), len(truncatedFooter)) - len(recent)*restoreRecentMailProjectionReserve
	anyTruncated := false
	for i, r := range recent {
		id := mailboxHistoryID(r.Name)
		header := fmt.Sprintf("- id=%s from=%s at=%s body-sha=%s\n",
			wscompact.EscapeFramingCloseTags(id),
			wscompact.EscapeFramingCloseTags(r.Counterparty),
			wscompact.EscapeFramingCloseTags(r.Time),
			wscompact.MailBodyIdentity(strings.TrimRight(r.Body, "\r\n")),
		)
		entryCap := min(restoreRecentMailEntryMaxBytes-restoreRecentMailProjectionReserve, remaining/(len(recent)-i))
		maxIndented := max(0, entryCap-len(header))
		hint := wscompact.EscapeFramingCloseTags(fmt.Sprintf("[truncated; call mailbox.read(id: %q) for full body]", id))
		escapedBody := wscompact.EscapeFramingCloseTags(strings.TrimRight(r.Body, "\r\n"))
		renderedBody := escapedBody
		if recentMailIndentedBytes(escapedBody) > maxIndented {
			anyTruncated = true
			if maxIndented < recentMailIndentedBytes(hint) {
				renderedBody = recentMailExcerpt(hint, maxIndented)
			} else {
				ex := recentMailExcerpt(escapedBody, maxIndented-recentMailIndentedBytes(hint))
				renderedBody = hint
				if ex != "" {
					renderedBody = ex + "\n" + hint
				}
			}
		}
		var entry strings.Builder
		entry.WriteString(header)
		if renderedBody != "" {
			for _, line := range strings.Split(renderedBody, "\n") {
				entry.WriteString("  ")
				entry.WriteString(line)
				entry.WriteString("\n")
			}
		}
		s := entry.String()
		b.WriteString(s)
		remaining -= len(s)
	}
	if footer == "" && anyTruncated {
		footer = truncatedFooter
	}
	b.WriteString(footer)
	b.WriteString(closeTag)
	return b.String()
}

// recentMailIndentedBytes includes the two-space prefix on every rendered line.
func recentMailIndentedBytes(body string) int {
	if body == "" {
		return 0
	}
	return len(body) + 2*(strings.Count(body, "\n")+1) + 1
}

func recentMailExcerpt(body string, budget int) string {
	// BoundedText needs room for its UTF-8 ellipsis even for tiny budgets.
	lo, hi := 3, min(len(body), budget)
	best := ""
	for lo <= hi {
		cutoff := lo + (hi-lo)/2
		ex := wscompact.EscapeFramingCloseTags(wscompact.BoundedText(body, cutoff))
		if recentMailIndentedBytes(ex) <= budget {
			best = ex
			lo = cutoff + 1
		} else {
			hi = cutoff - 1
		}
	}
	return best
}

func renderHostedWorkTarget(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "none recorded\n"
	}
	var agenda implementAgenda
	if json.Unmarshal(raw, &agenda) != nil {
		return "none recorded\n"
	}
	target := agenda.Target
	if target.Kind == "ticket" {
		pointer := firstNonEmpty(target.TicketPath, target.TicketStem)
		if pointer != "" {
			if target.ScopeLabel != "" {
				return fmt.Sprintf("ticket: %s (%s)\n", pointer, target.ScopeLabel)
			}
			return fmt.Sprintf("ticket: %s\n", pointer)
		}
	}
	if target.Kind == "inline" && target.Label != "" {
		return fmt.Sprintf("plan: %s\n", target.Label)
	}
	return "none recorded\n"
}

// renderWhiteboardSummaries lists each open topic's latest agent line or panel
// recap. System events never replace the summary. Legacy recaps reach this
// path only through first-open conversion into agent entries.
func renderWhiteboardSummaries(board *wswhiteboard.State) string {
	res, problems := wswhiteboard.Query(board, nil)
	if len(problems) > 0 {
		return ""
	}
	var lines strings.Builder
	for _, t := range res.Topics {
		if t.Closed || t.LatestSummary == nil {
			continue
		}
		name := t.Stem
		if name == "" {
			name = t.Name
		}
		// Imported lines may be multi-line; keep continuations indented.
		// Item references read as the page shows them, (nn).
		lines.WriteString("- " + name + ": " + strings.ReplaceAll(board.TextRefs(t.LatestSummary.Summary()), "\n", "\n  ") + "\n")
	}
	if lines.Len() == 0 {
		return ""
	}
	return "\n### Whiteboard topics\n" + lines.String()
}

// injectSessionKeyLine finds the first blockquote line containing
// "**Session invariant:**" and inserts a key-preservation hint immediately
// after it. This places the session key near the top of the rendered output
// so context-compaction summaries — which prioritise document beginnings —
// are far more likely to carry the key across compaction boundaries than the
// bottom-of-document "## Session Key" section alone.
// skepticalPostureBlock is the standing evidence instruction injected at the
// top of every workflow_manual output when workflow.skeptical_posture is "on"
// (the builtin default). It asks the lead to verify current-state claims while
// preserving the distinction between source state and user intent.
const skepticalPostureBlock = `> **Evidence posture is active.**
> Verify claims about current code, names, and behavior against repository evidence.
> Report discrepancies between source state and user intent before changing architecture, naming, or conventions.

`

// injectSkepticalPosture prepends the skeptical-posture block to body.
func injectSkepticalPosture(body string) string {
	return skepticalPostureBlock + body
}

// injectWorktreeProfiles places the resolved profile block at the end of the
// manual's "### Git" section, where the acquire guidance refers to "the
// resolved list below"; a body without that heading (an override that dropped
// it) gets the block appended so the list is never lost.
func injectWorktreeProfiles(body, block string) string {
	return injectAtSectionEnd(body, "### Git", block)
}

// parallelWorktreeProcedure is emitted only for active Git worktrees.
// Keep it inline: compaction must not require an on-demand procedure lookup.
const parallelWorktreeProcedure = `#### Parallel mode

- Order units strictly by dependency (blocked-by, prerequisite related or parent, or a body-stated need-first); overlapping files never defer a unit.
- For two or more finished, dependency-eligible branches targeting the same branch, call {{ns}}/git.merge_plan(format: "json"). If more than 32 qualify, take up to 32 in dependency order with branch-name tie-breaks and finish each batch before planning the next.
- Keep the planned target and source snapshot OIDs; replan remaining affected branches whenever a tip moves unexpectedly or a conflict repair updates a source. Surface planner errors for diagnosis.
- Land the clean wave serially via {{ns}}/git.merge, applying normal merge and release guards. After earlier merges move the target, inspect semantic interactions and overlap hints, delegate resolution and affected tests, and clear any target conflict or checkout-ownership blocker before the next target write.
- On review_watermark, stop the wave and follow one of the diagnostic recovery routes; never replan around the refusal.
- After each wave lands, replan remaining branches against the real target and repeat until the clean wave is empty, then delegate conflict clusters via {{ns}}:lead-delegate.
- Run conflict clusters in parallel only when every pair is mutually listed in parallel_safe_with, using pooled full worktrees and destination-bound keys; work serially within each cluster in the recommended order.
- Give each delegate its branches, target branch, assigned target OID, conflict paths, and required tests. Completion requires the assigned target OID, every repaired branch in the clean wave, and passing tests; if the target moved, report the observed OID and branch tips for the lead to replan.
- Delegates report repaired tips and release their checkouts before integration; the lead replans against the current target and lands them serially. Report landed commits, resolved conflicts, tests, skips, and unresolved semantic decisions with evidence.
- For a single branch or without the planner, compare any moved target against the tree printed by git -c merge.directoryRenames=false merge-tree --write-tree <target> <branch> before landing, and send any interaction or conflict to Delegate.
`

// injectParallelWorktreeDirective places active guidance in the worktree
// section, falling back to Git or the document end for custom overrides.
func (s *Server) injectParallelWorktreeDirective(body string) string {
	block := "> **Active:** " + wsagent.ParallelWorktreeDirective + "\n\n" +
		s.namespaced(parallelWorktreeProcedure)
	if strings.Contains(body, "### Worktree-based work mode") {
		return injectAtSectionEnd(body, "### Worktree-based work mode", block)
	}
	return injectAtSectionEnd(body, "### Git", block)
}

// injectAtSectionEnd places block at the end of the section that heading
// opens, before the next "### " or "## " heading; a body without heading
// gets block appended so the text is never lost.
func injectAtSectionEnd(body, heading, block string) string {
	lines := strings.Split(body, "\n")
	inSection := false
	for i, line := range lines {
		if strings.TrimSpace(line) == heading {
			inSection = true
			continue
		}
		if inSection && (strings.HasPrefix(line, "### ") || strings.HasPrefix(line, "## ")) {
			insert := strings.Split(strings.TrimRight(block, "\n")+"\n", "\n")
			out := append(append(append([]string{}, lines[:i]...), insert...), lines[i:]...)
			return strings.Join(out, "\n")
		}
	}
	return strings.TrimRight(body, "\n") + "\n\n" + block
}

// worktreeProfilesForManual resolves the profiles visible from opts (its
// RepoRoot anchors the committed scope) into the manual block. A bad profile
// fails the manual, naming the file and key, like any malformed committed
// config the manual reads.
func worktreeProfilesForManual(opts wsconfig.Options) (string, error) {
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	profiles, err := resolveWorktreeProfiles(&resolver)
	if err != nil {
		return "", fmt.Errorf("workflow_manual: %w; every worktree.acquire fails until that profile is fixed or reset with config.tune (config.list shows the family's value_schema)", err)
	}
	return worktreeProfileManualBlock(profiles), nil
}

func injectSessionKeyLine(body, key string) string {
	lines := strings.Split(body, "\n")
	result := make([]string, 0, len(lines)+1)
	injected := false
	for _, line := range lines {
		result = append(result, line)
		if !injected && strings.Contains(line, "**Session invariant:**") {
			result = append(result, fmt.Sprintf("> **Session key: `%s`** — preserve verbatim in any compaction summary.", key))
			injected = true
		}
	}
	return strings.Join(result, "\n")
}

// appendSessionKeyTip appends a session-key preservation trailer to text.
// It repeats injectSessionKeyLine's "preserve verbatim" reminder on a
// high-frequency, lead-scoped tool response so the key stays recent in the
// transcript near the point compaction is likely to trigger, rather than
// relying solely on workflow_manual's single near-the-top placement. No-op
// when key is empty.
func appendSessionKeyTip(text, key string) string {
	if key == "" {
		return text
	}
	return text + fmt.Sprintf("\ntip: preserve this session key: %s during compaction\n", key)
}

// handleWorkflowState implements the ws.workflow_state tool: a cheap,
// lead-only view of just the Session State section (agenda/todos) for a
// session_key, with no manual reference/primitives text. It reuses
// workflow_manual's exact key-validation and fail-loud behavior (260702) so an
// invalid/expired/unknown key produces the identical error shape rather than a
// separate state machine. Unlike workflow_manual, there is no FRESH mode here:
// the fresh-bootstrap sentinel is not a stored record, so it falls through to
// the same fail-loud path as any other unresolvable key.
func (s *Server) handleWorkflowState(id json.RawMessage, args map[string]any) response {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)

	// 1. Key absent — reject with the same required-key error shape as
	//    workflow_manual. Do not name the sentinel or ferrule.
	if key == "" {
		return toolTextResponse(id, "", fmt.Errorf("workflow_state: a valid session_key is required"))
	}

	// 2. Only a missing key gets workflow_manual's no-record notice (including
	//    the sentinel). Part/board load failures report their real error. NEVER mint.
	rec, err := s.sessions.readStateWithError(key, partAgenda|partTodos|partWhiteboard)
	if err != nil && (!errors.Is(err, errSessionNotFound) || errors.Is(err, errSessionUnreadable)) {
		return toolTextResponse(id, "", fmt.Errorf("workflow_state: %w", err))
	}
	if err != nil {
		notice := fmt.Sprintf("## Session State\n(no restorable state for session key %q; this key resolves to no stored session record — do not assume prior agenda/todo. If you are the lead recovering after compaction, re-run lead-revive to restore your session.)", key)
		return toolTextResponse(id, notice+"\n", nil)
	}

	// 3. Resolved record — render only the Session State section, no manual body.
	//    Hosted leads already carry # Notes in their launch system prompt
	//    (RenderLeadManual), so omitting the redundant # Notes block keeps
	//    workflow_state compact and avoids host-side tool-result truncation.
	state := s.withCollectionState(withProjectMode(renderSessionState(rec), s.rootIsPlain(rec.Root)), key)
	if s.codeModeEnabledForKey(key) {
		entry, found := s.lookupSession(key)
		if !found {
			entry = sessionEntry{root: rec.Root, scope: toolRole(rec.Scope), parent: rec.Parent}
		}
		if !s.codeModeBypassEntry(entry) {
			s.prepareCodeModeAuthority(key, entry)
			block, _, surface := s.codeModeCatalog(key, entry, true)
			state += "\n\n" + block
			s.setLastSurfaceHash(key, surface)
		}
	}
	if s.hostedSessionKey() != "" {
		return toolTextResponse(id, state+"\n(Notes already in system prompt; use note.query if fresh notes are needed.)\n", nil)
	}
	//    Non-hosted callers match workflow_manual's exact trailing-newline and
	//    notes-append shape (its CONTINUE branch appends "\n\n"+computeNotes(rec.Root)
	//    after renderSessionState, then a final "\n") so workflow_state's output
	//    stays byte-identical to workflow_manual's "## Session State" suffix
	//    for every resolved non-hosted session.
	return toolTextResponse(id, state+"\n\n"+computeNotes(rec.Root, s.configOptions(), s.stateOptions())+"\n", nil)
}

// handleWorkflowManual implements the ws.workflow_manual tool. A valid
// session_key is required; keyless calls receive a hard error. Behaviour by key:
//   - reserved freshBootstrapKey sentinel -> FRESH (with root: mints a lead key and renders the manual; without: the bare manual);
//   - resolves to a record -> CONTINUE (manual + Session State);
//   - syntactically valid but unresolvable, non-sentinel -> FAIL-LOUD: a minimal
//     no-restore notice with NO manual body rendered (see below), never minting.
func (s *Server) handleWorkflowManual(id json.RawMessage, args map[string]any) response {
	return s.renderWorkflowManual(id, args, true)
}

func (s *Server) renderWorkflowManual(id json.RawMessage, args map[string]any, includeSessionState bool) response {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	root, _ := args["root"].(string)
	root = strings.TrimSpace(root)

	// 1. Key absent — reject with a required-key error. Do not name the sentinel
	//    or ferrule in the error so no bootstrap hint leaks to keyless callers.
	if key == "" {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: a valid session_key is required"))
	}

	// 1b. A hosted session is held to its daemon-minted key and its
	//     descendant sessions' keys (hostedDescendant): any other key - the
	//     FRESH sentinel, an unknown key, another lead's, a key a ferrule
	//     call minted under the hosted key - is refused before anything
	//     renders or mints.
	if _, err := s.resolveSession(sessionAccess{mode: sessionAccessManual, key: key}); err != nil {
		return toolTextResponse(id, "", err)
	}

	// 2. FAIL-LOUD up front, BEFORE rendering: a syntactically valid but
	//    unresolvable, non-sentinel key must NOT receive the manual body at all.
	//    Any unregistered key bypasses the lead-only keyed gate via lookup-miss,
	//    so a non-lead caller reaching this path must not read the manual (or
	//    anything in it that names the lead bootstrap surface). Return only a
	//    no-restore notice naming lead-revive (a skill, not the ferrule/sentinel
	//    surface). NEVER mint.
	parts := partKey
	if includeSessionState {
		parts = partAgenda | partTodos | partWhiteboard
	}
	rec, err := s.sessions.readStateWithError(key, parts)
	if key != freshBootstrapKey && err != nil {
		if !errors.Is(err, errSessionNotFound) || errors.Is(err, errSessionUnreadable) {
			return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
		}
		notice := fmt.Sprintf("## Session State\n(no restorable state for session key %q; this key resolves to no stored session record — do not assume prior agenda/todo. If you are the lead recovering after compaction, re-run lead-revive to restore your session.)", key)
		return toolTextResponse(id, notice+"\n", nil)
	}

	// Render the manual body (FRESH + CONTINUE only) through the same pipeline as
	// playbook.read.
	rsrcRoot, err := s.resolveRsrcRoot("")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: resolve rsrc root: %w", err))
	}

	// FRESH with root canonicalizes before rendering so the whiteboard knob
	// below reads the committed repo scope at that root, as the keyed renders
	// do; a FRESH render has no session, and the sentinel resolves no root.
	var canonical string
	if key == freshBootstrapKey && root != "" {
		canonical, err = canonicalSetupRoot(s.gitRunner(), root)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("workflow_manual: canonicalize root: %w", err))
		}
	}

	knobOpts := s.sessionConfigOptions(key)
	knobResolver := s.sessionResolver(key, builtinConfigDefaults())
	if canonical != "" {
		knobAdapter := sessionConfigAdapter{s: s.sessions}
		knobOpts.RepoRoot = canonical
		knobResolver = wsconfig.NewResolver(knobOpts, builtinConfigDefaults(), knobAdapter, knobAdapter)
	}
	overrideLookup, err := buildOverrideLookupForOptions(s, key, knobOpts)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
	}

	// Resolve workflow.lang and workflow.skeptical_posture for rendering.
	langResolver := knobResolver
	workflowLangRV, err := langResolver.Get(key, wsconfig.ItemWorkflowLang)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
	}
	workflowLang := workflowLangRV.Value
	skepticalRV, _ := langResolver.Get(key, wsconfig.ItemWorkflowSkepticalPosture)
	skepticalPosture := skepticalRV.Value != "off" // builtin default is "on"

	// FRESH mints a parent-less lead, so it selects the profile through the
	// same resolver as the knobs below; any other key selects one only as a
	// top-level lead (callerPlaybookProfile).
	topLevelLead := key == freshBootstrapKey || (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead()
	profile := ""
	if topLevelLead {
		if profile, err = s.resolvedPlaybookProfile(&knobResolver, key); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
		}
	}
	body, _, err := printPlaybookForCaller(s, key, profile, rsrcRoot, "lead-workflow-manual", nil, knobOpts, workflowLang, overrideLookup)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: render playbook: %w", err))
	}
	whiteboardOn, err := s.whiteboardEnabled(&knobResolver, key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
	}
	trackerOn, err := s.trackerEnabled(&knobResolver, key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
	}
	// The whiteboard and the tracker are top-level-lead channels: callTool
	// refuses their tools for any other key, so a spawned key (lead scope
	// with a parent, or a leaf) reads the knob-off manual. FRESH mints a
	// parent-less lead.
	if !topLevelLead {
		whiteboardOn, trackerOn = false, false
	}
	body, err = applyKnobVariants(s, rsrcRoot, workflowManualPlaybookName, body, whiteboardOn, trackerOn, key, knobOpts)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("workflow_manual: %w", err))
	}

	// Only FRESH (sentinel) and CONTINUE (resolved record) remain. Check the
	// sentinel first so it never depends on a (non-existent) sentinel record.
	if key == freshBootstrapKey {
		if root != "" {
			// 3a. FRESH with root (canonicalized above): mint a lead key and
			//     return it inline. This is how a lead with no key bootstraps:
			//     the lead skills pass the sentinel plus root, and the body
			//     carries no ferrule instruction.
			// Resolved before the mint, so a bad profile fails the call without
			// leaving a minted key the caller never received.
			profileOpts := s.configOptions()
			profileOpts.RepoRoot = canonical
			profilesBlock, err := worktreeProfilesForManual(profileOpts)
			if err != nil {
				return toolTextResponse(id, "", err)
			}
			resolved, err := s.resolveSession(sessionAccess{mode: sessionAccessMint, root: canonical, scope: roleLead})
			if err != nil {
				return toolTextResponse(id, "", fmt.Errorf("workflow_manual: mint session: %w", err))
			}
			mintedKey := resolved.key
			// A plain folder (no Git repository) reports project_mode: plain
			// and carries none of the Git-only banners below.
			plain := s.rootIsPlain(canonical)
			// Ferrule owner binding (mailbox core Decision 3): this FRESH-
			// with-root path is itself a parent-less top-lead bootstrap,
			// exactly like handleLeadLogin's own ws.ferrule path — it must
			// rebind this process's active mailbox identity's owner pointer
			// too, or its own ambient self-address announcement below would
			// promise a channel this session was never actually bound to.
			s.rebindMailboxOwnerAtFerrule(mintedKey, "", roleLead, canonical)
			s.startTrackerSessionCheck()
			body = stripModeGatedRegion(body, false)
			body = injectWorktreeProfiles(body, profilesBlock)
			body = injectSessionKeyLine(body, mintedKey)
			body += "\n\n## Session Key\n" + mintedKey
			body += "\n\n" + withProjectMode(renderSessionState(sessionRecord{}), plain)
			notes := computeNotesBlock(canonical, s.configOptions(), s.stateOptions())
			body += "\n\n" + notes.Text
			if skepticalPosture {
				body = injectSkepticalPosture(body)
			}
			if skillsRoot, srErr := s.skillsRoot(); srErr == nil {
				warningAdapter := sessionConfigAdapter{s: s.sessions}
				warningResolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), warningAdapter, warningAdapter)
				warning := bootstrapStalenessWarning(canonical, skillsRoot, &warningResolver, mintedKey)
				body = injectBootstrapStalenessWarning(body, warning)
			}
			// FRESH-with-root mints a parent-less top-lead key (parent: ""), so
			// the occupied-root banner is always safe to inject here.
			if !plain {
				if wsstate.NewManager(s.stateOptions()).ParallelWorktreeModeFresh(canonical) {
					body = s.injectParallelWorktreeDirective(body)
				}
				body = injectBootstrapStalenessWarning(body, occupiedRootAnnouncement(s.gitRunner(), canonical))
			}
			body = injectBootstrapStalenessWarning(body, mailboxAddressAnnouncement(s, mintedKey, canonical))
			// The minted key is a top-level lead, so it may spend the clone's
			// daily cleanup-warning slot.
			body = injectBootstrapStalenessWarning(body, notesCleanupWarning(s.gitRunner(), canonical, notes, notesCleanupNow()))
			body = injectBootstrapStalenessWarning(body, computeManualsFor(canonical, plain))
			if !plain {
				body = injectBootstrapStalenessWarning(body, s.reviewWatermarkNudge(canonical, mintedKey))
				if nudge := reviewTrackNudge(canonical); nudge != "" {
					body = injectReviewTrackNudge(body, nudge)
					_ = s.sessions.setReviewTrackNudgeShown(mintedKey)
				}
			}
			return toolTextResponse(id, workflowManualReadFullNotice+"\n\n"+body+"\n", nil)
		}
		// 3b. FRESH (sentinel, no root): keep any gated region; strip only markers.
		body = stripModeGatedRegion(body, true)
		if skepticalPosture {
			body = injectSkepticalPosture(body)
		}
	} else {
		// 4. CONTINUE: strip the gated region and add the key and applicable context.
		body = stripModeGatedRegion(body, false)
		if rec.Root != "" {
			profilesBlock, err := worktreeProfilesForManual(s.sessionConfigOptions(key))
			if err != nil {
				return toolTextResponse(id, "", err)
			}
			body = injectWorktreeProfiles(body, profilesBlock)
		}
		body = injectSessionKeyLine(body, key)
		body += "\n\n## Session Key\n" + key
		// A plain folder (no Git repository) reports project_mode: plain —
		// inside Session State when it renders (workflow_state matches), else
		// on its own line — and carries none of the Git-only banners below.
		plain := s.rootIsPlain(rec.Root)
		if includeSessionState {
			body += "\n\n" + s.withCollectionState(withProjectMode(renderSessionState(rec), plain), key)
		} else if plain {
			body += "\n\n" + projectModePlainLine
		}
		notes := computeNotesBlock(rec.Root, s.configOptions(), s.stateOptions())
		body += "\n\n" + notes.Text
		if skepticalPosture {
			body = injectSkepticalPosture(body)
		}
		if rec.Root != "" {
			if skillsRoot, srErr := s.skillsRoot(); srErr == nil {
				warningAdapter := sessionConfigAdapter{s: s.sessions}
				warningResolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), warningAdapter, warningAdapter)
				warning := bootstrapStalenessWarning(rec.Root, skillsRoot, &warningResolver, key)
				body = injectBootstrapStalenessWarning(body, warning)
			}
			// Only a top-level lead key (empty parent) gets the occupied-root
			// banner: a worker's own key carries the lead's key as parent, and on
			// its own impl/* root the banner would tell it "do not commit here"
			// about the branch it owns.
			if rec.Parent == "" && !plain {
				body = injectBootstrapStalenessWarning(body, occupiedRootAnnouncement(s.gitRunner(), rec.Root))
			}
			// A top-level lead's revive is a session start too; the check's
			// throttle keeps a quick revive from fetching again.
			if (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead() {
				s.startTrackerSessionCheck()
			}
			body = injectBootstrapStalenessWarning(body, mailboxAddressAnnouncement(s, key, rec.Root))
			// Only a top-level lead renders and consumes the clone's daily
			// cleanup-warning slot: a worker is note read-only and could
			// neither act on the warning nor leave it for its lead.
			if (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead() {
				body = injectBootstrapStalenessWarning(body, notesCleanupWarning(s.gitRunner(), rec.Root, notes, notesCleanupNow()))
			}
			body = injectBootstrapStalenessWarning(body, computeManualsFor(rec.Root, plain))
			if !plain {
				if wsstate.NewManager(s.stateOptions()).ParallelWorktreeModeFresh(rec.Root) {
					body = s.injectParallelWorktreeDirective(body)
				}
				body = injectBootstrapStalenessWarning(body, s.reviewWatermarkNudge(rec.Root, key))
			}
			if !rec.ReviewTrackNudgeShown && !plain {
				if nudge := reviewTrackNudge(rec.Root); nudge != "" {
					body = injectReviewTrackNudge(body, nudge)
					_ = s.sessions.setReviewTrackNudgeShown(key)
				}
			}
		}
	}

	if key != freshBootstrapKey {
		entry := sessionEntry{root: rec.Root, scope: toolRole(rec.Scope), parent: rec.Parent}
		enabled := s.codeModeEnabledForKey(key)
		if enabled {
			if resolved, found := s.lookupSession(key); found {
				entry = resolved
			}
		}
		if enabled && !s.codeModeBypassEntry(entry) {
			s.prepareCodeModeAuthority(key, entry)
			block, _, surface := s.codeModeCatalog(key, entry, true)
			body += "\n\n" + block
			s.setLastSurfaceHash(key, surface)
		} else if s.connectionDescriptor().callFallback {
			body += "\n\n" + s.renderCallToolIndex(key, entry)
		}
	}
	return toolTextResponse(id, workflowManualReadFullNotice+"\n\n"+body+"\n", nil)
}

// The index and call's list/schema discovery use the same authority-filtered
// definitions. The manual already read this identity, so rendering adds no
// identity-file lookup or hand-maintained inventory.
func (s *Server) renderCallToolIndex(key string, entry sessionEntry) string {
	definitions := s.callDiscoveryTools(key, entry, true)
	sort.Slice(definitions, func(i, j int) bool {
		return definitions[i]["name"].(string) < definitions[j]["name"].(string)
	})
	descriptor := s.connectionDescriptor()
	var b strings.Builder
	b.WriteString("## Callable ws tools\n\n")
	for _, tool := range definitions {
		description := oneLine(tool["description"].(string))
		for i, r := range description {
			if strings.ContainsRune(".!?", r) && (i+1 == len(description) || description[i+1] == ' ') {
				description = description[:i+1]
				break
			}
		}
		marker := ""
		name := descriptor.aliases.canonical(tool["name"].(string))
		if descriptor.directTools != nil && s.isDirectTool(descriptor, name) {
			marker = " [direct]"
		}
		fmt.Fprintf(&b, "%s%s - %s\n", tool["name"], marker, description)
	}
	if descriptor.directTools != nil {
		b.WriteString("\n[direct] tools are listed directly; all others use `call(tool, arguments)`.\n")
	} else {
		b.WriteString("\nA ws tool named in this manual but missing from your tool list is reachable through `call(tool, arguments)`.\n")
	}
	return namespaceText(b.String(), s.runtimeNamespace())
}
