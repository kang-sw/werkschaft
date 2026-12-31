package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The session whiteboard: whiteboard.update applies a command string to the
// authoritative topic-folder store (wswhiteboard.Apply). The daemon renders
// views from committed state; updates produce no derived page files.

const (
	whiteboardPlaybookName = "whiteboard"
	// whiteboardViewsPlaybookName is a playbook.read-only name, served only
	// to live board-sidecar executors (see readWhiteboardViews).
	whiteboardViewsPlaybookName = "whiteboard-views"
	// legacyWhiteboardDirRel is retained for legacy migration and retirement.
	legacyWhiteboardDirRel = "ai-docs/whiteboards"
	whiteboardOnValue      = "on"
)

var (
	errWhiteboardRefused = errors.New("whiteboard batch refused")
)

func isWhiteboardTool(name string) bool {
	return name == "whiteboard.update" || name == "whiteboard.query" || name == whiteboardReadReferencedTool
}

// whiteboardStatusPlaybookName is the print playbook teaching a sub-lead the
// status-only subset of the board grammar; refusals to a sub-lead key name it.
const whiteboardStatusPlaybookName = "whiteboard-status"

func whiteboardLeadOnlyDenial(name string) string {
	return fmt.Sprintf("%s is not available to a spawned session: the whiteboard is the top-level lead's channel to its user. Put what the user should see in your final report; your lead decides what reaches the board.", name)
}

// whiteboardSectionProvider supplies one auxiliary panel and
// declares which tool calls dirty it. Only real sections are registered; a
// provider with nothing to show yields no panel. A provider gathers its data
// once per call, so a page never observes mixed source data.
type whiteboardSectionProvider struct {
	id        string
	dirtiedBy []string
	panel     func(in whiteboardPanelInput) (wswhiteboard.Panel, bool)
}

// whiteboardPanelInput is everything a provider reads, resolved once by the
// renderer.
type whiteboardPanelInput struct {
	rec sessionRecord
	// root is the session root, where the ticket directories live.
	root       string
	sessionKey string
	replyID    string
	// lang is the viewer's language; empty selects English.
	lang string
	// watch, when not nil, is told each file and directory a panel read
	// that a writer may change without a nudge (the ticket directories and
	// files), which a served page names for its refresh check.
	watch func(path string)
	// history, when not nil, reads the session's mailbox history in place
	// of readMailboxHistory.
	history func() ([]mailboxHistoryRecord, error)
	// replies, when not nil, reads replyID's reply-registry entry and
	// queue length in place of the store's LoadReplyEntry (the served
	// page's shared read); false when it cannot be read.
	replies func(string) (wsmailbox.ReplyEntry, int, bool)
}

var whiteboardProviders = []whiteboardSectionProvider{
	{
		id:        "todo",
		dirtiedBy: []string{"todo.add", "todo.check", "todo.erase", "todo.clear", "todo.reorder", "route.resolve_implement"},
		panel:     todoPanel,
	},
	{
		id:        "agenda",
		dirtiedBy: []string{"agenda.set", "agenda.clear", "route.resolve_implement", "compact"},
		panel:     agendaPanel,
	},
	{
		id:        "tickets",
		dirtiedBy: []string{"tickets.move", "tickets.close", "tickets.create_empty"},
		panel:     ticketPanel,
	},
	{
		id:        "mailbox",
		dirtiedBy: []string{"mailbox.send", "mailbox.recv"},
		panel:     mailboxPanel,
	},
}

// todoPanel lists the unfinished todos in store order and folds the done ones
// below them.
func todoPanel(in whiteboardPanelInput) (wswhiteboard.Panel, bool) {
	todos := in.rec.Todos
	if len(todos) == 0 {
		return wswhiteboard.Panel{}, false
	}
	var rows, folded []wswhiteboard.PanelRow
	for _, todo := range todos {
		row := wswhiteboard.PanelRow{State: string(todo.Status), Label: todo.Key, Text: todo.Title}
		switch {
		case todo.Status != todoDone:
			rows = append(rows, row)
		default:
			folded = append(folded, row)
		}
	}
	count := len(todos) - len(rows)
	return wswhiteboard.Panel{ID: "todo", Title: wsi18n.T(in.lang, "panel.todo"), Icon: "todo", Count: fmt.Sprintf("%d/%d", count, len(todos)), Rows: rows, Folded: folded}, true
}

// agendaPanel shows the agenda blobs in key order, each laid out whole as a
// foldable tree.
func agendaPanel(in whiteboardPanelInput) (wswhiteboard.Panel, bool) {
	agenda := in.rec.Agenda
	if len(agenda) == 0 {
		return wswhiteboard.Panel{}, false
	}
	keys := make([]string, 0, len(agenda))
	for k := range agenda {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	panel := wswhiteboard.Panel{ID: "agenda", Title: wsi18n.T(in.lang, "panel.agenda"), Icon: "agenda", Count: fmt.Sprint(len(keys))}
	for _, k := range keys {
		panel.Tree = append(panel.Tree, wswhiteboard.JSONTree("agenda/", k, agenda[k]))
	}
	return panel, true
}

func whiteboardPanels(in whiteboardPanelInput) []wswhiteboard.Panel {
	var panels []wswhiteboard.Panel
	for _, provider := range whiteboardProviders {
		if panel, ok := provider.panel(in); ok {
			panels = append(panels, panel)
		}
	}
	return panels
}

func whiteboardDirtyingTool(name string) bool {
	for _, provider := range whiteboardProviders {
		for _, dirty := range provider.dirtiedBy {
			if dirty == name {
				return true
			}
		}
	}
	return false
}

// handleWhiteboardUpdate applies a whiteboard.update call to the board of
// args' session_key. Dispatch rewrites delegated calls to the owner board.
// Status sub-leads retain StatusAuthor restrictions. A designated executor
// writes only for an active intent. Neither path changes the lead's knob
// or claims inputs from the lead's current inbox.
func (s *Server) handleWhiteboardUpdate(id json.RawMessage, args map[string]any, sublead *subleadBoard) response {
	const tool = "whiteboard.update"
	sidecar := sublead != nil && sublead.sidecar
	// Every executor entry counts toward the request's board-tool
	// evidence; a refusal that charges no intent key also counts as
	// unattributed so prepare cannot settle it as a clean noop. The deferred
	// charge runs after update.unlock (LIFO), never under p.mu.
	attributed := false
	if sidecar {
		s.noteBoardExecutorCall(sublead, boardExecutorUpdate)
		defer func() {
			if !attributed {
				s.noteBoardExecutorCall(sublead, boardExecutorUnattributedUpdate)
			}
		}()
	}
	key, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	refusal := func(problems []string) string {
		if sublead != nil && !sidecar {
			return s.commandRefusal(tool, problems, whiteboardStatusPlaybookName)
		}
		return s.whiteboardRefusal(tool, problems)
	}
	// The JSON payload object was replaced by the command string; the
	// precheck defers a call carrying it here (handlerOwnedArguments), so the
	// refusal names the replacement instead of a generic unknown argument.
	if _, present := args["payload"]; present {
		problems := []string{
			"payload: no longer accepted; whiteboard.update takes commands, one string of wb: commands",
		}
		if sidecar && sublead.boardKey == key {
			if raw, present := args["commands"]; present {
				if commandText, ok := raw.(string); ok {
					if update := s.boardIntentCandidateForCommands(sublead, commandText); update != nil {
						update.chargeRefusal(problems)
						attributed = true
					}
				}
			}
		}
		return toolErrorTextResponse(id, refusal(problems))
	}
	commands := ""
	if raw, present := args["commands"]; present {
		str, ok := raw.(string)
		if !ok {
			return toolErrorTextResponse(id, refusal([]string{
				"commands: must be a string of wb: commands, not a JSON value",
			}))
		}
		commands = str
	}
	var update *boardIntentUpdate
	if sidecar {
		if sublead.boardKey != key {
			return toolErrorTextResponse(id, "whiteboard executor owner mismatch")
		}
		update, commands, attributed, err = s.boardIntentUpdate(sublead, commands)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	var sourceResolver, chartResolver func(string) (string, string, func(), error)
	// A patch can introduce a chart source without a complete tag in commands.
	mayIntroduceChartSource := strings.Contains(commands, "<wb:change")
	if boardSourceMention.MatchString(commands) || mayIntroduceChartSource {
		if rec, readErr := s.sessions.readStateWithError(key, partKey); readErr == nil {
			sourceKey := key
			if sublead != nil {
				sourceKey = sublead.callerKey
			}
			panels := wswhiteboard.PanelSources(commands)
			if s.boardSourcesNeedPool(commands, rec.Root, panels) {
				sourceResolver = s.panelSourceResolver(sourceKey, rec.Root)
				chartResolver = sourceResolver
			} else if len(panels) > 0 || mayIntroduceChartSource {
				chartResolver = s.lazyPanelSourceResolver(sourceKey, rec.Root)
			}
		}
	}
	// applyRoot is the board's project root, captured under the apply lock
	// so the post-apply lease lookup needs no lock of its own.
	var applyRoot string
	batch := whiteboardBatch{
		commands: commands,
		env: func(rec *sessionRecord) wswhiteboard.Env {
			applyRoot = rec.Root
			env := wswhiteboard.Env{
				Now:            time.Now(),
				RelatableAgent: s.relatableAgent(key, update),
				// wb:panel src reads inside the session's project root, the root
				// board images resolve against.
				SourceRoot:         rec.Root,
				ResolvePanelSource: sourceResolver,
				ResolveChartSource: s.chartSourceResolver(rec.Root, chartResolver),
				Tickets:            &whiteboardTickets{root: rec.Root},
			}
			if sublead != nil && !sidecar {
				env.StatusAuthor = sublead.author
			}
			// A private routed execution has no completion the lead reads.
			env.SkipLeadNudges = sidecar && update.execution.route != nil
			return env
		},
	}
	if sidecar {
		batch.admit = func() error { return update.admit(s, sublead) }
		defer update.unlock()
	}
	if sublead == nil || sidecar {
		batch.stamp = func(ctx wswhiteboard.ApplyInputContext, fresh []wswhiteboard.Entry) error {
			s.stampFreshBoardInputs(key, update, ctx, fresh)
			return nil
		}
		batch.stampInitial = func(st *wswhiteboard.State, before int) { s.stampInitialInputs(key, update, st, before) }
	}
	var observed boardMutationObservation
	outcome, problems, err := s.sessions.applyWhiteboardObserved(key, batch, &observed)
	if sidecar {
		err = update.finish(outcome, observed.Committed, problems, err)
	}
	// The lease view behind waiting_ready_unstarted costs local git reads,
	// so it runs here, after every session, board and request lock is
	// released, and only for a response that prints the warning (a sub-lead
	// status write's result never carries Info).
	if observed.Committed && err == nil && (sublead == nil || sidecar) {
		s.appendWaitingReadyWarning(&outcome, applyRoot)
	}
	// The board commit and conversation projection are separate. Project
	// accepted commands once; board recovery never recreates ring entries.
	if observed.Committed {
		project := s.recordWhiteboardEffects
		if sidecar {
			project = update.execution.project
		}
		project(key, outcome.Effects)
		if sublead == nil {
			s.whiteboardSeen.observe(key, outcome.SeenIDs)
		}
	}
	s.debugEvent("whiteboard.commit_outcome", map[string]any{"committed": observed.Committed})
	if errors.Is(err, errWhiteboardRefused) {
		text := refusal(problems)
		if outcome.Unpartitioned {
			text += "\nWhole input refused without writes; command boundaries or rendering prerequisites are not safe for partial application.\n"
		} else {
			text += whiteboardFailedRetry(outcome)
		}
		return toolErrorTextResponse(id, text)
	}
	if err != nil {
		if observed.Committed {
			err = fmt.Errorf("board committed; %w; do not resend accepted commands to recover missing conversation history", err)
		} else {
			err = fmt.Errorf("board commitment not confirmed; %w; inspect the board before retrying commands", err)
		}
		text := fmt.Sprintf("%s: %v\n", tool, err)
		if observed.Committed {
			text += whiteboardCommittedErrorResult(outcome, sublead == nil)
		}
		for _, problem := range problems {
			text += "- " + problem + "\n"
		}
		text += whiteboardFailedRetry(outcome)
		return toolErrorTextResponse(id, text)
	}
	if sublead != nil && !sidecar {
		return s.subleadWhiteboardResult(id, outcome, problems)
	}
	// Dispatch has already resolved executor calls to the board owner's key.
	var sb strings.Builder
	for _, warning := range append(outcome.Warnings, wswhiteboard.TakeRenderErrors(wsmailbox.ReplyID(key))...) {
		sb.WriteString("warning: " + warning + "\n")
	}
	if sidecar {
		sb.WriteString(whiteboardAcceptedResult(outcome))
		// Structural warnings only, for the executor to relay; the stale,
		// transition and rubber-stamp nudges stay lead-only.
		for _, line := range outcome.StructuralWarnings {
			sb.WriteString("info: " + line + "\n")
		}
		sb.WriteString(whiteboardHeldPatchInfo(outcome.HeldPatches))
		if len(problems) != 0 {
			return toolErrorTextResponse(id, sb.String()+strings.Join(problems, "\n")+whiteboardFailedRetry(outcome))
		}
		return toolTextResponse(id, sb.String(), nil)
	}
	if len(problems) > 0 {
		fmt.Fprintf(&sb, "applied: %d accepted commands committed; failed commands were not applied.\n", outcome.Accepted)
	}
	if len(outcome.IDs) > 0 {
		labels := make([]string, len(outcome.IDs))
		for i, itemID := range outcome.IDs {
			labels[i] = wswhiteboard.FormatID(itemID)
		}
		sb.WriteString("ids: " + strings.Join(labels, ", ") + "\n")
	}
	full := "page not yet served"
	if url, ok := s.dashboardPageURL(key); ok {
		full = url
	}
	sb.WriteString("full: " + full + "\n")
	if outcome.Info != "" {
		sb.WriteString("info: " + outcome.Info + "\n")
	}
	sb.WriteString(whiteboardHeldPatchInfo(outcome.HeldPatches))
	if len(problems) == 0 {
		sb.WriteString(s.whiteboardSeen.remind(key, outcome.PreExistingOpenAsks))
	}
	if err := s.enableWhiteboardKnobForSession(key); err != nil {
		sb.WriteString("warning: " + err.Error() + "\n")
	}
	for _, summary := range outcome.Summaries {
		sb.WriteString(summary + "\n")
	}
	sb.WriteString(whiteboardAppliedInfo + "\n")
	if len(problems) > 0 {
		sb.WriteString("Problems:\n")
		for _, problem := range problems {
			sb.WriteString("- " + problem + "\n")
		}
		sb.WriteString(whiteboardFailedRetry(outcome))
		return toolErrorTextResponse(id, sb.String())
	}
	return toolTextResponse(id, sb.String(), nil)
}

// subleadWhiteboardResult is a committed sub-lead write's result: one
// acknowledgement line, or, when some commands failed, the accepted count,
// the problems, the whiteboard-status pointer, and the failed commands to
// resend.
func (s *Server) subleadWhiteboardResult(id json.RawMessage, out wswhiteboard.Outcome, problems []string) response {
	if len(problems) == 0 {
		return toolTextResponse(id, fmt.Sprintf("posted: %d status commands to your lead's whiteboard.\n", out.Accepted), nil)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "posted: %d status commands to your lead's whiteboard; the failed commands were not applied. Problems:\n", out.Accepted)
	for _, problem := range problems {
		sb.WriteString("- " + problem + "\n")
	}
	fmt.Fprintf(&sb, "\nSyntax and commands: the `%s` playbook (%s/playbook.read).\n", whiteboardStatusPlaybookName, s.runtimeNamespace())
	sb.WriteString(whiteboardFailedRetry(out))
	return toolErrorTextResponse(id, sb.String())
}

// whiteboardHeldPatchInfo is one line naming the patched items that were on
// user hold and whether each hold survived: a non-question edit keeps it; a
// re-ask or a status change away from open clears it.
func whiteboardHeldPatchInfo(patches []wswhiteboard.HeldPatch) string {
	if len(patches) == 0 {
		return ""
	}
	var kept, reasked, closed []string
	for _, p := range patches {
		label := wswhiteboard.FormatID(p.ID)
		switch {
		case p.Kept:
			kept = append(kept, label)
		case p.Open:
			reasked = append(reasked, label)
		default:
			closed = append(closed, label)
		}
	}
	var parts []string
	for _, group := range []struct {
		ids  []string
		text string
	}{
		{kept, "hold kept (non-question edit)"},
		{reasked, "hold cleared (question changed)"},
		{closed, "hold cleared (no longer open)"},
	} {
		if len(group.ids) > 0 {
			parts = append(parts, strings.Join(group.ids, ", ")+" "+group.text)
		}
	}
	return "info: patched items on user hold: " + strings.Join(parts, "; ") + ".\n"
}

func whiteboardFailedRetry(out wswhiteboard.Outcome) string {
	if out.Failed == "" {
		return ""
	}
	return "\n" + out.Failed + "\nCorrect and resend only the commands inside <wb:failed>, not the wrapper or accepted commands. After an uncertain commitment, inspect the board first; never replay the whole batch.\n"
}

func whiteboardAcceptedResult(out wswhiteboard.Outcome) string {
	text := fmt.Sprintf("applied: %d accepted commands committed.\n", out.Accepted)
	if len(out.IDs) > 0 {
		var ids []string
		for _, id := range out.IDs {
			ids = append(ids, wswhiteboard.FormatID(id))
		}
		text += "ids: " + strings.Join(ids, ", ") + "\n"
	}
	for _, summary := range out.Summaries {
		text += summary + "\n"
	}
	return text
}

// whiteboardCommittedErrorResult is the accepted part of an error result for a
// batch that did commit. The direct lead also gets the info line, whose nudges
// are not repeated later; a sub-lead or executor result never carries it.
func whiteboardCommittedErrorResult(out wswhiteboard.Outcome, directLead bool) string {
	text := whiteboardAcceptedResult(out)
	if directLead && out.Info != "" {
		text += "info: " + out.Info + "\n"
	}
	return text
}

// whiteboardAppliedInfo accompanies committed, successfully published updates.
const whiteboardAppliedInfo = "info: applied to the whiteboard; the user sees this content there. In whiteboard mode, do not repeat or summarize it in the conversation; write there only what the board does not carry."

func (s *Server) handleWhiteboardQuery(ctx context.Context, id json.RawMessage, args map[string]any, sublead *subleadBoard) response {
	const tool = "whiteboard.query"
	if sublead != nil && sublead.explorer {
		return s.handleExplorerQuery(ctx, id, args, sublead)
	}
	// An executor read counts even when refused, as a daemon-observed
	// board-tool call for this request.
	s.noteBoardExecutorCall(sublead, boardExecutorRead)
	key, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	rec, err := s.sessions.readWhiteboard(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return s.whiteboardQueryResponse(ctx, id, args, rec, key, sublead)
}

// Both snapshot readers use the same options, hold projection and formatting.
// Only a top-level lead query records seen item titles.
//
// Inside ws/do the byte cap is the call budget's ceiling: an explicit
// max_bytes (clamped to it) still authorizes a byte-truncated page, while an
// omitted max_bytes fails closed instead. Count paging (showing A-B of T;
// next: offset) is a complete page, not a truncation.
func (s *Server) whiteboardQueryResponse(ctx context.Context, id json.RawMessage, args map[string]any, rec sessionRecord, key string, sublead *subleadBoard) response {
	const tool = "whiteboard.query"
	payload := args["payload"]
	if _, explicit := args["payload"]; !explicit {
		flat := make(map[string]any)
		for _, field := range []string{"topic", "text", "body", "closed", "entries", "since", "last", "kind", "panel", "entry", "id", "ids", "status", "depth", "fields", "offset", "limit", "max_bytes"} {
			if value, present := args[field]; present {
				flat[field] = value
			}
		}
		if len(flat) > 0 {
			payload = flat
		}
	}
	opts := wswhiteboard.QueryOptions{Snoozes: rec.boardSnoozes, RubberStamps: rec.boardRubberStamps}
	budget, inDo := wsdo.CallBudgetFrom(ctx)
	if inDo {
		opts.MaxBytesCeiling = budget.Max()
	}
	result, problems := wswhiteboard.QueryWithHoldsOptions(rec.Whiteboard, rec.boardHeld, payload, opts)
	if len(problems) > 0 {
		return toolErrorTextResponse(id, s.whiteboardRefusal(tool, problems))
	}
	out := wswhiteboard.FormatQueryOutput(result)
	if inDo && !result.MaxBytesExplicit && out.FullBytes > 0 {
		narrowing := "limit/offset, ids, fields, or max_bytes for a truncated page"
		if result.Mode != "" {
			narrowing = "topic, since, last, or max_bytes for a truncated page"
		}
		return toolTextResponse(id, "", budget.Exceeded(tool, out.FullBytes, narrowing))
	}
	// Only the item query prints item titles. A sub-lead reads this board
	// under the lead's key, but cannot mark anything seen by that lead.
	// A plain silent explorer likewise delivers no item titles to the Lead.
	if sublead == nil && !(s.routerExplore && s.routerBoard == nil) && result.Mode == "" {
		s.whiteboardSeen.observe(key, out.PrintedIDs)
	}
	return toolTextResponse(id, out.Text, nil)
}

// whiteboardLoadTool replaces the caller's board with a board zip (the
// dashboard's board download). It is top-level-lead-only with no sub-lead
// pass-through, so it is not an isWhiteboardTool name: that gate would
// rewrite a sub-lead key onto its lead's board.
const whiteboardLoadTool = "whiteboard.load"

// handleWhiteboardLoad loads the zip at args' path into the caller's board
// store and keeps the previous board as a backup folder beside it. A
// successful load turns on the board knob and notifies the daemon.
func (s *Server) handleWhiteboardLoad(id json.RawMessage, args map[string]any) response {
	key, err := sessionStateKey(whiteboardLoadTool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	raw, _ := args["path"].(string)
	if strings.TrimSpace(raw) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: path is required", whiteboardLoadTool))
	}
	rec, err := s.sessions.readStateWithError(key, partKey)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", whiteboardLoadTool, err))
	}
	// The path is read on the machine running this server; a relative one
	// resolves against the session root.
	path := raw
	if !filepath.IsAbs(path) {
		path = filepath.Join(rec.Root, path)
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return toolTextResponse(id, "", fmt.Errorf("%s: no board zip at %s on the host running ws-mcp", whiteboardLoadTool, path))
	}
	if _, err := s.sessions.readWhiteboard(key); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", whiteboardLoadTool, err))
	}
	dir := s.sessions.boards.boardDirForKey(key)
	var backup string
	var topics int
	err = s.sessions.boards.use(rec.Root, key, nil, true, func(slot *whiteboardSlot) error {
		var err error
		if slot.board == nil {
			slot.board, topics, err = wswhiteboard.LoadNewBoardDB(dir, path, s.sessions.boards.options)
		} else {
			backup, topics, err = slot.board.LoadArchive(path, time.Now())
		}
		return err
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %s: %w", whiteboardLoadTool, path, err))
	}
	s.whiteboardSeen.forget(key)
	var sb strings.Builder
	fmt.Fprintf(&sb, "loaded: %d topics from %s\n", topics, path)
	if backup != "" {
		sb.WriteString("backup: the previous board is in " + backup + "\n")
	} else {
		sb.WriteString("backup: none; this session had no board\n")
	}
	if err := s.enableWhiteboardKnobForSession(key); err != nil {
		sb.WriteString("warning: " + err.Error() + "\n")
	}
	return toolTextResponse(id, sb.String(), nil)
}

// whiteboardRefusal lists problems with a compact playbook pointer for update,
// or the playbook's query section for query. Command retries add their complete
// rejected payloads separately; the central argument precheck has no such context.
func (s *Server) whiteboardRefusal(tool string, problems []string) string {
	if tool != "whiteboard.query" {
		return s.commandRefusal(tool, problems, whiteboardPlaybookName)
	}
	var sb strings.Builder
	writeRefusalProblems(&sb, tool, problems)
	if grammar := s.whiteboardPlaybookSection("## Query"); grammar != "" {
		sb.WriteString("\n" + grammar + "\n")
	} else {
		fmt.Fprintf(&sb, "\nRead the %s playbook with %s/playbook.read for the input format.\n", whiteboardPlaybookName, s.runtimeNamespace())
	}
	return sb.String()
}

// whiteboardPlaybookSection returns the playbook's section under heading
// (heading through the line before the next heading of its level or higher).
func (s *Server) whiteboardPlaybookSection(heading string) string {
	rsrcRoot, err := s.resolveRsrcRoot("")
	if err != nil {
		return ""
	}
	body, _, err := renderPlaybookBody(s, rsrcRoot, whiteboardPlaybookName, nil, s.configOptions(), "", "", "", nil, "")
	if err != nil {
		return ""
	}
	return markdownSection(body, heading)
}

// markdownSection returns the text from the line equal to heading up to the
// next heading of the same or a higher level, trimmed; "" when absent.
func markdownSection(body, heading string) string {
	level := strings.Index(heading, " ")
	lines := strings.Split(body, "\n")
	start := -1
	inFence := false
	for i, line := range lines {
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
		}
		if start < 0 {
			if strings.TrimSpace(line) == heading {
				start = i
			}
			continue
		}
		if !inFence && strings.HasPrefix(line, "#") {
			hashes := len(line) - len(strings.TrimLeft(line, "#"))
			if hashes <= level && strings.HasPrefix(line[hashes:], " ") {
				return strings.TrimSpace(strings.Join(lines[start:i], "\n"))
			}
		}
	}
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}

func responseIsError(resp response) bool {
	if resp.Error != nil {
		return true
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		return false
	}
	isError, _ := result["isError"].(bool)
	return isError
}

// liveReplyIDs returns the reply id of every session key in sessions.db. ok is
// false when the store cannot be read, does not exist, has not finished legacy
// import, or lists no key: none of those shows that a session is gone. It never
// creates the store.
func (s *sessionStore) liveReplyIDs() (map[string]bool, bool) {
	// Resolve the root without creating cache directories or sessions.db: an
	// absent, importing, or empty store is no evidence that a board's session
	// is gone, so it reports unknown and creates nothing.
	var cacheHome string
	var records *SessionRecordCaches
	if s != nil {
		cacheHome = s.cacheHome
		records = s.records
	}
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cacheHome})
	if err != nil {
		return nil, false
	}
	return liveReplyIDsInCache(cacheRoot, records)
}

// listLiveReplyIDsInCache enumerates reply IDs from <cacheRoot>/sessions.db via
// the optional shared SessionRecordCaches (or an unshared handle when nil or
// unbound) without creating the store or scanning legacy directories. ok is
// true only when sessions.db exists, legacy import is complete, and the SQL
// query succeeds, including when sessions is legitimately empty. Callers that
// delete retired boards use liveReplyIDsInCache, which additionally requires at
// least one row so an empty store never authorizes deletion.
func listLiveReplyIDsInCache(cacheRoot string, shared ...*SessionRecordCaches) (map[string]bool, bool) {
	root, err := canonicalSessionCacheRoot(cacheRoot)
	if err != nil {
		return nil, false
	}
	var records *SessionRecordCaches
	if len(shared) > 0 {
		records = shared[0]
	}
	var boundOrClosing bool
	if records != nil {
		records.mu.Lock()
		boundOrClosing = records.sessionBound || records.sessionClosed || records.bindCh != nil
		records.mu.Unlock()
	}
	if !boundOrClosing {
		info, err := wsstate.Stat(filepath.Join(root, sessionDBName))
		if err != nil || info.IsDir() {
			return nil, false
		}
	}
	d := sessionDirs{
		sessions: filepath.Join(root, sessionsDirName),
		legacy:   filepath.Join(root, legacyKeysDirName),
	}
	var (
		live   map[string]bool
		listed bool
	)
	err = records.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		if !db.complete.Load() {
			return nil
		}
		db.mu.Lock()
		defer db.mu.Unlock()

		rows, err := db.db.QueryContext(context.Background(), `SELECT reply_id FROM sessions`)
		if err != nil {
			return err
		}
		out := map[string]bool{}
		for rows.Next() {
			var replyID string
			if err := rows.Scan(&replyID); err != nil {
				_ = rows.Close()
				return err
			}
			if replyID != "" {
				out[replyID] = true
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		live = out
		listed = true
		return nil
	})
	if err != nil || !listed {
		return nil, false
	}
	return live, true
}

func liveReplyIDsInCache(cacheRoot string, shared ...*SessionRecordCaches) (map[string]bool, bool) {
	live, ok := listLiveReplyIDsInCache(cacheRoot, shared...)
	if !ok || len(live) == 0 {
		return nil, false
	}
	return live, true
}

// whiteboardEnabled includes board instructions for hosted WhiteboardOnly
// top-level leads, then reads the knob that adds the whiteboard section to the
// workflow manual and the knob-on variant of lead-ticket,
// for this server's session harness. resolver carries the reader's scopes:
// the lead's session resolver, or a root-anchored one for a bootstrap render
// that has no session yet; it must be built with builtinConfigDefaults so the
// bare key's builtin applies.
func (s *Server) whiteboardEnabled(resolver *wsconfig.Resolver, sessionKey string) (bool, error) {
	if s.recordReader != nil && sessionKey != "" {
		if entry, found := s.lookupSession(sessionKey); found && entry.isTopLevelLead() {
			if rec, ok := s.recordReader.RecordByReplyID(wsmailbox.ReplyID(sessionKey)); ok && rec.Lead && rec.Parent == nil && rec.WhiteboardOnly {
				return true, nil
			}
		}
	}
	return s.bucketedKnobOn(resolver, sessionKey, wsconfig.ItemWorkflowWhiteboardEnabled)
}

// enableWhiteboardKnobForSession turns workflow.whiteboard_enabled on at
// session scope after a successful whiteboard.update, so a session that
// started using the board keeps the manual's whiteboard mandate (revive
// included) when the knob resolves off. See enableBucketedKnobForSession for
// the write rule. Callers reach it only past the top-level-lead gate on the
// whiteboard tools.
func (s *Server) enableWhiteboardKnobForSession(sessionKey string) error {
	if err := s.enableBucketedKnobForSession(sessionKey, wsconfig.ItemWorkflowWhiteboardEnabled); err != nil {
		return fmt.Errorf("whiteboard knob not enabled: %w", err)
	}
	return nil
}

// bucketedKnobOn reads a harness-bucketed on/off knob (item is the bare key)
// for this server's session harness. resolver must be built with
// builtinConfigDefaults so the bare key's builtin applies.
func (s *Server) bucketedKnobOn(resolver *wsconfig.Resolver, sessionKey, item string) (bool, error) {
	rv, _, err := resolveHarnessBucketed(resolver, sessionKey, item, s.playbookHarness())
	if err != nil {
		return false, fmt.Errorf("resolve %s: %w", item, err)
	}
	return strings.ToLower(strings.TrimSpace(rv.Value)) == whiteboardOnValue, nil
}

// enableBucketedKnobForSession turns a harness-bucketed on/off knob on at
// session scope when it resolves off. It writes what config.tune with scope
// session writes: the session's harness bucket. A session-scope value for the
// harness's read buckets or the bare key is the session's own choice and is
// left alone, so an explicit session off stands.
func (s *Server) enableBucketedKnobForSession(sessionKey, item string) error {
	resolver := s.sessionResolver(sessionKey, builtinConfigDefaults())
	on, err := s.bucketedKnobOn(&resolver, sessionKey, item)
	if err != nil {
		return err
	}
	if on {
		return nil
	}
	harness := s.playbookHarness()
	buckets := harnessBucketReadOrder(harness)
	storeKeys := []string{item}
	for _, bucket := range buckets {
		storeKeys = append(storeKeys, harnessBucketKey(item, bucket))
	}
	for _, storeKey := range storeKeys {
		if value, ok := s.sessions.getOverride(sessionKey, storeKey); ok && strings.TrimSpace(value) != "" {
			return nil
		}
	}
	return resolver.Set(harnessBucketKey(item, buckets[0]), whiteboardOnValue,
		wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: sessionKey})
}
