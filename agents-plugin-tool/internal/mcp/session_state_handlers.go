package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsreview"
)

// --- MCP handlers ------------------------------------------------------------
//
// These parse arguments, drive the store, and format the compact text response.
// They are the dispatch targets for the ws.agenda.*, ws.route.resolve_*, and ws.todo.*
// cases in callTool. All session-state tools require a session_key and are
// reachable by any role that holds one (roleAllowsTool does not gate these
// prefixes), per the ticket's D3 scoping decision.

// sessionStateKey extracts and validates the required session_key argument.
func sessionStateKey(toolName string, args map[string]any) (string, error) {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("%s: session_key is required", toolName)
	}
	return key, nil
}

// routeEnvelope normalizes the public opaque route envelope. Wrapped calls
// authenticate with their outer session_key, while the typed resolver consumes
// only the inner params map. Unwrapped calls retain their established typed
// (and, for implement, legacy) shapes.
func routeEnvelope(toolName string, args map[string]any) (map[string]any, bool, error) {
	params, wrapped := args["params"]
	if !wrapped {
		return args, false, nil
	}
	for key := range args {
		if key != "session_key" && key != "params" {
			return nil, true, fmt.Errorf("%s: wrapped calls accept only session_key and params", toolName)
		}
	}
	inner, ok := params.(map[string]any)
	if !ok || inner == nil {
		return nil, true, fmt.Errorf("%s: params must be an object", toolName)
	}
	if _, hasSessionKey := inner["session_key"]; hasSessionKey {
		return nil, true, fmt.Errorf("%s: params.session_key is not allowed", toolName)
	}
	return inner, true, nil
}

// stringArg returns a trimmed required string argument or an error.
func stringArg(toolName, name string, args map[string]any) (string, error) {
	v, _ := args[name].(string)
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("%s: %s is required", toolName, name)
	}
	return v, nil
}

func rawStringArg(toolName, name string, args map[string]any) (string, error) {
	v, _ := args[name].(string)
	if v == "" {
		return "", fmt.Errorf("%s: %s is required", toolName, name)
	}
	return v, nil
}

func todoInstructionArg(toolName string, args map[string]any) (*string, error) {
	raw, ok := args["instruction"]
	if !ok || raw == nil {
		return nil, nil
	}
	instruction, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s: instruction must be a string or null", toolName)
	}
	return &instruction, nil
}

func (s *Server) handleAgendaSet(id json.RawMessage, args map[string]any) response {
	const tool = "agenda.set"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := stringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	value, ok := args["value"]
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: value is required", tool))
	}
	merge := false
	if rawMerge, present := args["merge"]; present && rawMerge != nil {
		b, isBool := rawMerge.(bool)
		if !isBool {
			// A non-bool merge must not fall back to replace: the caller meant
			// value as a patch, and replacing would drop the rest of the blob.
			return toolTextResponse(id, "", fmt.Errorf("%s: merge must be a boolean", tool))
		}
		merge = b
	}
	if _, isObject := value.(map[string]any); merge && !isObject {
		// RFC 7396 would let a non-object patch replace the blob whole and a
		// null patch store a null blob; merge mode accepts only an object.
		return toolTextResponse(id, "", fmt.Errorf("%s: value must be a JSON object when merge is true", tool))
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: value is not JSON-encodable: %w", tool, err))
	}
	var note string
	if merge {
		note, err = s.sessions.mergeAgendaNote(sessionKey, key, raw)
	} else {
		note, err = s.sessions.setAgendaNote(sessionKey, key, raw)
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	text := fmt.Sprintf("agenda set: %s\n", key)
	if note = s.gatedAgendaSizeNote(sessionKey, note); note != "" {
		text += note + "\n"
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) handleAgendaClear(id json.RawMessage, args map[string]any) response {
	const tool = "agenda.clear"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	all, _ := args["all"].(bool)
	if all {
		if err := s.sessions.clearAllAgenda(sessionKey); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		return toolTextResponse(id, "agenda cleared: all\n", nil)
	}
	key, err := stringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if err := s.sessions.clearAgenda(sessionKey, key); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("agenda cleared: %s\n", key), nil)
}

// agendaSummary renders a compact single-line preview of an agenda blob's
// JSON value for ws.agenda.list. Object blobs show their top-level keys;
// other JSON shapes fall back to a truncated raw rendering.
func agendaSummary(raw json.RawMessage) string {
	const maxLen = 80
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		summary := fmt.Sprintf("{%s}", strings.Join(keys, ", "))
		if len(summary) > maxLen {
			summary = summary[:maxLen-1] + "…"
		}
		return summary
	}
	flat := strings.Join(strings.Fields(string(raw)), " ")
	if len(flat) > maxLen {
		flat = flat[:maxLen-1] + "…"
	}
	return flat
}

// agendaPrettyValue renders a stored agenda blob as complete pretty-printed
// JSON. json.Indent reformats the stored bytes without decoding them, so
// numbers keep their exact precision; an unparsable blob is returned as stored.
func agendaPrettyValue(raw json.RawMessage) string {
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return string(raw)
	}
	return pretty.String()
}

func (s *Server) handleAgendaList(id json.RawMessage, args map[string]any) response {
	const tool = "agenda.list"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := optionalStringArg(args, "key")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	key = strings.TrimSpace(key)
	full, _, err := optionalBoolArg(args, "full")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if key != "" && full {
		return toolTextResponse(id, "", fmt.Errorf("%s: key and full are mutually exclusive; pass key for one blob or full: true for every blob", tool))
	}
	record, ok := s.sessions.readState(sessionKey, partAgenda)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	if key != "" {
		raw, found := record.Agenda[key]
		if !found {
			return toolTextResponse(id, "", fmt.Errorf("%s: agenda key %q not found", tool, key))
		}
		return toolTextResponse(id, agendaPrettyValue(raw)+"\n", nil)
	}
	if len(record.Agenda) == 0 {
		return toolTextResponse(id, "no agenda blobs\n", nil)
	}
	keys := make([]string, 0, len(record.Agenda))
	for k := range record.Agenda {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	if full {
		for i, k := range keys {
			if i > 0 {
				sb.WriteString("\n")
			}
			fmt.Fprintf(&sb, "### agenda: %s\n```json\n%s\n```\n", k, agendaPrettyValue(record.Agenda[k]))
		}
		return toolTextResponse(id, sb.String(), nil)
	}
	for _, k := range keys {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", k, agendaSummary(record.Agenda[k])))
	}
	return toolTextResponse(id, sb.String(), nil)
}

// handleEnter stores the typed payload (all args except session_key) under the
// mode's agenda key and replaces the todo list with the derived items.
func (s *Server) handleEnter(id json.RawMessage, tool, mode string, args map[string]any, todos []todoItem) response {
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	payload := map[string]any{}
	for k, v := range args {
		if k == "session_key" {
			continue
		}
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: payload is not JSON-encodable: %w", tool, err))
	}
	if err := s.sessions.enterMode(sessionKey, mode, raw, todos); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	text := fmt.Sprintf("entered %s mode; todo list replaced (%d items)\n%s\n", mode, len(todos), renderTodos(todos, false))
	if record, ok := s.sessions.readState(sessionKey, partKey); ok && !s.rootIsPlain(record.Root) {
		if reviewNudge := s.reviewWatermarkNudge(record.Root, sessionKey); reviewNudge != "" {
			text += "review-watermark: " + reviewNudge + "\n"
		}
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) handleEnterImplement(id json.RawMessage, args map[string]any) response {
	const tool = "route.resolve_implement"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// The legacy top-level argument path (delegation / plan_depth /
	// review_alloc / need_review / need_doc as bare arguments) is gone with the
	// axes it set: two of the three no longer select anything, and no shipped
	// caller sent them. Every call now resolves a target through one path.
	typedArgs, _, err := routeEnvelope(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	record, ok := s.sessions.readState(sessionKey, partKey)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	input, err := parseImplementInput(typedArgs)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	source := loadImplementRouteFacts(record.Root, input.Target, s.environ())
	normalized, _ := normalizeImplementFacts(input)
	peek, err := observeImplementBranch(s.gitClient(), record.Root, "")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: branch preflight failed: %w", tool, err))
	}
	targetBranch := implementTargetBranchName(implementMergeRootFor(peek.CurrentBranch), normalized.ScopeSlug)
	obs, err := observeImplementBranch(s.gitClient(), record.Root, targetBranch)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: branch preflight failed: %w", tool, err))
	}
	reviewPhase, err := s.resolveReviewPhase(sessionKey)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	input.ReviewPhase = reviewPhase
	result := resolveImplement(input, source, obs)
	rawAgenda, err := json.Marshal(result.Agenda)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: agenda is not JSON-encodable: %w", tool, err))
	}
	bindingAnchorClause := wsreview.ReadAgentsBindingAnchor(record.Root).PrepClause()
	todos := deriveImplementTodosFromVerdict(implementTodoVerdict{
		Delegation:          result.Verdict.Delegation,
		BranchPlan:          result.Verdict.BranchPlan,
		ReviewAlloc:         result.Verdict.ReviewAlloc,
		ReviewPhase:         result.Verdict.ReviewPhase,
		ReviewOverride:      result.Verdict.ReviewOverride,
		NeedReview:          result.Verdict.NeedReview,
		BindingAnchorClause: bindingAnchorClause,
		RouteFactsStatus:    source.Status,
	})
	if err := s.sessions.enterMode(sessionKey, "implement", rawAgenda, todos); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if clause := strings.TrimSpace(bindingAnchorClause); clause != "" {
		result.Raw += "Binding Anchor: " + strings.TrimRight(clause, ", ") + ".\n"
	}
	keys := make([]string, 0, len(todos))
	for _, todo := range todos {
		keys = append(keys, todo.Key)
	}
	result.Raw += "Installed todos: " + strings.Join(keys, ", ") + ". Advance via todo.check to view the next step's full instruction; inspect full instructions with todo.list(mode: \"full\") or todo.read(key).\n"
	if input.Format == "json" {
		text, err := implementResultJSON(result)
		return toolTextResponse(id, text, err)
	}
	raw := result.Raw
	if s.reviewNudgeWanted(sessionKey) && !s.rootIsPlain(record.Root) {
		if reviewNudge := s.reviewWatermarkNudge(record.Root, sessionKey); reviewNudge != "" {
			raw += "review-watermark: " + reviewNudge + "\n"
		}
	}
	return toolTextResponse(id, raw, nil)
}

func (s *Server) handleTodoAdd(id json.RawMessage, args map[string]any) response {
	const tool = "todo.add"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	title, err := rawStringArg(tool, "title", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	instruction, err := todoInstructionArg(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	position := "end"
	if raw, ok := args["position"]; ok && raw != nil {
		if str, ok := raw.(string); ok {
			position = str
		}
	}
	if position != "end" && position != "before" && position != "after" {
		return toolTextResponse(id, "", fmt.Errorf("%s: position must be one of end, before, after", tool))
	}
	refKeyRaw, refKeyPresent := args["ref_key"]
	refKey, _ := refKeyRaw.(string)
	if position == "end" {
		if refKeyPresent {
			return toolTextResponse(id, "", fmt.Errorf("%s: ref_key must be omitted when position is end", tool))
		}
		if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
			return todoAppend(list, normalizedKey, title, todoPending, instruction)
		}); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		return toolTextResponse(id, fmt.Sprintf("todo added: %s\n", normalizedKey), nil)
	}
	if refKey == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: ref_key is required when position is %s", tool, position))
	}
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoInsert(list, refKey, normalizedKey, title, todoPending, instruction, position == "after")
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("todo added: %s\n", normalizedKey), nil)
}

func (s *Server) handleTodoCheck(id json.RawMessage, args map[string]any) response {
	const tool = "todo.check"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	statusRaw, _ := args["status"].(string)
	status, err := parseTodoStatus(strings.TrimSpace(statusRaw))
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if strings.TrimSpace(statusRaw) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: status is required", tool))
	}
	updated, err := s.sessions.mutateTodosResult(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoCheck(list, normalizedKey, status)
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("todo %s: %s\n%s\n", status, normalizedKey, renderTodosCheckpoint(updated, normalizedKey)), nil)
}

func (s *Server) handleTodoErase(id json.RawMessage, args map[string]any) response {
	const tool = "todo.erase"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	normalizedKey, err := normalizeTodoKey(key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoErase(list, normalizedKey)
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, fmt.Sprintf("todo erased: %s\n", normalizedKey), nil)
}

func (s *Server) handleTodoClear(id json.RawMessage, args map[string]any) response {
	const tool = "todo.clear"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	doneOnly, _ := args["done_only"].(bool)
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoClear(list, doneOnly), nil
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if doneOnly {
		return toolTextResponse(id, "done todos cleared\n", nil)
	}
	return toolTextResponse(id, "todos cleared\n", nil)
}

func (s *Server) handleTodoList(id json.RawMessage, args map[string]any) response {
	const tool = "todo.list"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	record, ok := s.sessions.readState(sessionKey, partTodos)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	full := strings.TrimSpace(strings.ToLower(fmt.Sprint(args["mode"]))) == "full"
	return toolTextResponse(id, renderTodos(record.Todos, full)+"\n", nil)
}

func (s *Server) handleTodoRead(id json.RawMessage, args map[string]any) response {
	const tool = "todo.read"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	key, err := rawStringArg(tool, "key", args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	record, ok := s.sessions.readState(sessionKey, partTodos)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: session key not found: %s", tool, sessionKey))
	}
	item, err := todoRead(record.Todos, key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolJSONResponse(id, item, nil)
}

func (s *Server) handleTodoReorder(id json.RawMessage, args map[string]any) response {
	const tool = "todo.reorder"
	sessionKey, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	span, _ := args["span"].(map[string]any)
	if span == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: span {from_key, to_key} is required", tool))
	}
	fromKey, _ := span["from_key"].(string)
	toKey, _ := span["to_key"].(string)
	if fromKey == "" || toKey == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: span.from_key and span.to_key are required", tool))
	}
	position, _ := args["position"].(map[string]any)
	if position == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: position {before|after: ref_key} is required", tool))
	}
	var refKey string
	var after bool
	if v, ok := position["before"].(string); ok && v != "" {
		refKey, after = v, false
	} else if v, ok := position["after"].(string); ok && v != "" {
		refKey, after = v, true
	} else {
		return toolTextResponse(id, "", fmt.Errorf("%s: position must set either before or after to a ref_key", tool))
	}
	if err := s.sessions.mutateTodos(sessionKey, func(list []todoItem) ([]todoItem, error) {
		return todoReorder(list, fromKey, toKey, refKey, after)
	}); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	return toolTextResponse(id, "todo span reordered\n", nil)
}
