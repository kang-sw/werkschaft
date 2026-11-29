package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const (
	convSessionsTool = "conv.sessions"
	convSearchTool   = "conv.search"
	convHistoryTool  = "conv.history"
	convReadTool     = "conv.read"
	convRevealTool   = "conv.reveal"
)

// ConvHost bridges the MCP server to the dashboard daemon's conversation
// history index, live permission check, and rail reveal publisher
// (*wsdashboard.Daemon).
type ConvHost interface {
	ConvHistoryAccess(replyID string) bool
	ConvSessions(ctx context.Context, req wsdashboard.ConvSessionsRequest) (wsdashboard.ConvSessionsResponse, error)
	ConvSearch(ctx context.Context, req wsdashboard.ConvSearchRequest) (wsdashboard.ConvSearchResponse, error)
	ConvHistory(ctx context.Context, req wsdashboard.ConvHistoryRequest) (wsdashboard.ConvHistoryResponse, error)
	ConvRead(ctx context.Context, req wsdashboard.ConvReadRequest) (wsdashboard.ConvReadResponse, error)
	ConvRevealSession(ctx context.Context, req wsdashboard.ConvRevealRequest) (wsdashboard.ConvRevealResponse, error)
}

var _ ConvHost = (*wsdashboard.Daemon)(nil)

func isConvTool(name string) bool {
	switch name {
	case convSessionsTool, convSearchTool, convHistoryTool, convReadTool, convRevealTool,
		convBoardTool, convWorkspaceTool:
		return true
	default:
		return false
	}
}

// convToolsListed reports whether this connection advertises conv.* tools in
// tools/list and agy's directTools. Uses the trusted process start-time
// snapshot bound from ProxyHello (never forgeable by caller).
func (s *Server) convToolsListed() bool {
	return s.conversation != "" && s.convHistoryListed
}

// companionWorkConvCaller reports whether the trusted bound conversation is an
// open top-level companion-work record (memory-only record read, mirroring
// daemonControlCallRefusal). It grants guest reads of listed sessions
// (sessions, search, history, read) and the read-only peeks, never reveal.
func (s *Server) companionWorkConvCaller() bool {
	if s.conversation == "" || s.recordReader == nil {
		return false
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	return ok && rec.Lead && rec.Parent == nil && rec.ClosedAt == "" && isCompanionWorkRecord(rec)
}

// convToolListedFor reports whether one conv.* tool is advertised on this
// connection: the original five for an opted-in lead; for companion-work,
// every read tool (all but conv.reveal, which keeps the opt-in) plus the
// read-only peeks its host answers.
func (s *Server) convToolListedFor(name string) bool {
	if isConvPeekTool(name) {
		return s.convPeekAvailable() && s.companionWorkConvCaller()
	}
	if s.convToolsListed() {
		return true
	}
	return name != convRevealTool && s.conv != nil && s.companionWorkConvCaller()
}

// convAccessRefusal enforces live call-time authorization against the session's
// persisted conv_history_access flag. Revoking permission blocks calls
// immediately even before process stop; enabling before restart allows calls
// by name while schemas remain unlisted until restart (decision 1643).
func (s *Server) convAccessRefusal(name string) string {
	if !isConvTool(name) {
		return ""
	}
	if s.conversation == "" {
		return fmt.Sprintf("%s: permission denied: conversation history tools require a dashboard-hosted lead session with conversation history access enabled", name)
	}
	if s.conv == nil {
		return fmt.Sprintf("%s: conversation history host is not available in this session", name)
	}
	companion := s.companionWorkConvCaller()
	if isConvPeekTool(name) {
		return s.convPeekRefusal(name, companion)
	}
	if companion && name != convRevealTool {
		// companion-work reads listed sessions as a guest without the
		// conv_history_access opt-in (the daemon hides unlisted ones and
		// conv.read is prose-first); conv.reveal stays gated by the opt-in.
		return ""
	}
	if !s.conv.ConvHistoryAccess(s.conversation) {
		return fmt.Sprintf("%s: permission denied: conversation history access is disabled for this session (enable it in the session settings popover)", name)
	}
	return ""
}

func convTools() []map[string]any {
	return append([]map[string]any{
		{
			"name":        convSessionsTool,
			"description": "List dashboard sessions (metadata only, no message bodies). Defaults to the caller's workspace (companion-work: all). Rows show hosted, board/open-ask/focus flags, and, if active and hosted, a mailbox address (id:reply-id) for mailbox.send.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":      stringProperty(sessionKeyPropertyDescription),
					"workspace":        stringProperty(`Workspace path, or "all" (default: current).`),
					"status":           enumStringProperty(`Status filter (default "all").`, []string{"active", "archived", "closed", "all"}),
					"include_children": boolProperty("Include child/worker sessions (default false)."),
					"query":            stringProperty("Case-insensitive substring of ID, label, workspace, harness, or model."),
					"since":            stringProperty("Inclusive lower bound on last activity (RFC3339 or YYYY-MM-DD UTC)."),
					"until":            stringProperty("Inclusive upper bound on last activity (RFC3339 or YYYY-MM-DD UTC)."),
					"limit":            integerProperty("Max sessions. Default 20; max 100."),
					"offset":           integerProperty("Pagination offset (default 0)."),
					"format":           stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        convSearchTool,
			"description": "FTS5 search of conversation display rings. Defaults to the caller's workspace (companion-work: all); workspace \"all\" searches every one.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":   stringProperty(sessionKeyPropertyDescription),
					"query":         stringProperty("Words or quoted phrases (required)."),
					"session_id":    stringProperty("Restrict the search to one session reply-id."),
					"workspace":     stringProperty(`Workspace path or "all" (default: current).`),
					"status":        enumStringProperty(`Status filter (default "all").`, []string{"active", "archived", "closed", "all"}),
					"kinds":         stringArrayProperty("Entry kinds (user, reply, mail, tools, command, ...)."),
					"since":         stringProperty("Inclusive lower time bound (RFC3339 or YYYY-MM-DD UTC)."),
					"until":         stringProperty("Inclusive upper time bound (RFC3339 or YYYY-MM-DD UTC)."),
					"order":         enumStringProperty(`"relevance" (BM25, default) or "time" (newest first).`, []string{"relevance", "time"}),
					"limit":         integerProperty("Max hits. Default 20; max 50."),
					"snippet_chars": integerProperty("Snippet chars per hit. Default 200; max 500."),
					"format":        stringProperty(formatPropertyDescription),
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        convHistoryTool,
			"description": "Compact chronological index of one session's conversation ring entries (entry_id, timestamp, kind, preview, byte size, truncated flag) without full message bodies.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":   stringProperty(sessionKeyPropertyDescription),
					"session_id":    stringProperty("Target session reply-id (required)."),
					"kinds":         stringArrayProperty("Entry kinds (e.g. user, reply, mail, tools, compact, notice, command)."),
					"before":        stringProperty("Cursor: entries strictly before this entry_id."),
					"after":         stringProperty("Cursor: entries strictly after this entry_id."),
					"since":         stringProperty("Inclusive lower time bound (RFC3339 or YYYY-MM-DD UTC)."),
					"until":         stringProperty("Inclusive upper time bound (RFC3339 or YYYY-MM-DD UTC)."),
					"limit":         integerProperty("Max entries. Default 20; max 100."),
					"snippet_chars": integerProperty("Max preview chars per entry. Default 160; max 400."),
					"format":        stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_id"},
			},
		},
		{
			"name":        convReadTool,
			"description": "Read one ring entry's display text (entry_id, paged by byte_offset/max_bytes) or a window around around_entry_id; ids accept a unique prefix. Prose is verbatim; companion-work omits tool output and mail bodies by default.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":          stringProperty(sessionKeyPropertyDescription),
					"session_id":           stringProperty("Target session reply-id (required)."),
					"entry_id":             stringProperty("Entry to read; excludes around_entry_id."),
					"around_entry_id":      stringProperty("Center entry of a window read; excludes entry_id."),
					"context_before":       integerProperty("Entries before the center. Default 2; max 10."),
					"context_after":        integerProperty("Entries after the center. Default 2; max 10."),
					"max_bytes":            integerProperty("Max UTF-8 bytes returned. Default 16384; max 65536."),
					"byte_offset":          integerProperty("Byte offset when paging one entry_id read (default 0)."),
					"include_tool_output":  boolProperty("Keep tool arguments whole and command output (companion default false)."),
					"include_mail_content": boolProperty("Keep mail and wake bodies (companion default false)."),
					"format":               stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_id"},
			},
		},
		{
			"name":        convRevealTool,
			"description": "Highlight a session in the dashboard rail (with an optional message entry jump badge) and optionally revive an archived or non-pruned closed top-level lead session.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"session_id":  stringProperty("Target session reply-id (required)."),
					"entry_id":    stringProperty("Optional ring entry_id to attach as the #entry= jump target."),
					"revive":      boolProperty("Unhide an archived lead or reopen a non-pruned closed lead into the live rail before revealing (default false)."),
					"focus":       boolProperty("Navigate the focused browser tab to the session page at entry_id now (default false)."),
					"reason":      stringProperty("Optional short human-facing reason shown with the reveal."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_id"},
			},
		},
	}, convPeekTools()...)
}

func (s *Server) handleConvTool(ctx context.Context, id json.RawMessage, name string, args map[string]any, meta map[string]any) response {
	if refusal := s.convAccessRefusal(name); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	switch name {
	case convSessionsTool:
		return s.handleConvSessions(ctx, id, args, meta)
	case convSearchTool:
		return s.handleConvSearch(ctx, id, args, meta)
	case convHistoryTool:
		return s.handleConvHistory(ctx, id, args)
	case convReadTool:
		return s.handleConvRead(ctx, id, args)
	case convRevealTool:
		return s.handleConvReveal(ctx, id, args)
	case convBoardTool:
		return s.handleConvBoard(ctx, id, args)
	case convWorkspaceTool:
		return s.handleConvWorkspace(ctx, id, args)
	default:
		return errorResponse(id, -32602, fmt.Sprintf("unknown tool: %s", name))
	}
}

func (s *Server) resolveConvCallerWorkspace(args map[string]any, meta map[string]any) string {
	if key, _ := args["session_key"].(string); strings.TrimSpace(key) != "" {
		if root, err := s.resolveToolRoot(args, meta); err == nil && strings.TrimSpace(root) != "" {
			return root
		}
	}
	root := strings.TrimSpace(s.root)
	if root != "" && root != "." {
		return root
	}
	return ""
}

func parseConvTimeBound(raw string, endOfDay bool) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().UnixMilli(), nil
		}
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			t = t.UTC().Add(24*time.Hour - time.Millisecond)
		}
		return t.UTC().UnixMilli(), nil
	}
	return 0, fmt.Errorf("invalid timestamp %q: expected RFC3339 or YYYY-MM-DD", raw)
}

func optionalStringArg(args map[string]any, name string) (string, error) {
	raw, ok := args[name]
	if !ok || raw == nil {
		return "", nil
	}
	val, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", name)
	}
	return val, nil
}

func (s *Server) handleConvSessions(ctx context.Context, id json.RawMessage, args map[string]any, meta map[string]any) response {
	const tool = convSessionsTool
	workspace, err := optionalStringArg(args, "workspace")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	status, err := optionalStringArg(args, "status")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	query, err := optionalStringArg(args, "query")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	sinceRaw, err := optionalStringArg(args, "since")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	untilRaw, err := optionalStringArg(args, "until")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	sinceMs, err := parseConvTimeBound(sinceRaw, false)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: since: %w", tool, err))
	}
	untilMs, err := parseConvTimeBound(untilRaw, true)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: until: %w", tool, err))
	}
	limit, err := exactIntegerArgument(args, "limit", wsdashboard.DefaultConvSessionsLimit)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	offset, err := exactIntegerArgument(args, "offset", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if offset < 0 {
		return toolTextResponse(id, "", fmt.Errorf("%s: offset must be 0 or greater", tool))
	}
	companion := s.companionWorkConvCaller()
	if companion && strings.TrimSpace(workspace) == "" {
		workspace = "all"
	}
	res, err := s.conv.ConvSessions(ctx, wsdashboard.ConvSessionsRequest{
		CallerCompanion: companion,
		CallerWorkspace: s.resolveConvCallerWorkspace(args, meta),
		Workspace:       workspace,
		Status:          status,
		IncludeChildren: boolArgument(args["include_children"]),
		Query:           query,
		SinceMs:         sinceMs,
		UntilMs:         untilMs,
		Limit:           limit,
		Offset:          offset,
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatConvSessionsText(res), nil)
}

func (s *Server) handleConvSearch(ctx context.Context, id json.RawMessage, args map[string]any, meta map[string]any) response {
	const tool = convSearchTool
	query, err := optionalStringArg(args, "query")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if strings.TrimSpace(query) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: query is required", tool))
	}
	sessionID, err := optionalStringArg(args, "session_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	workspace, err := optionalStringArg(args, "workspace")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	status, err := optionalStringArg(args, "status")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	order, err := optionalStringArg(args, "order")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	sinceRaw, err := optionalStringArg(args, "since")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	untilRaw, err := optionalStringArg(args, "until")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	sinceMs, err := parseConvTimeBound(sinceRaw, false)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: since: %w", tool, err))
	}
	untilMs, err := parseConvTimeBound(untilRaw, true)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: until: %w", tool, err))
	}
	limit, err := exactIntegerArgument(args, "limit", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	snippetChars, err := exactIntegerArgument(args, "snippet_chars", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	companion := s.companionWorkConvCaller()
	if companion && strings.TrimSpace(workspace) == "" {
		// The Brain's own workspace holds no user sessions.
		workspace = "all"
	}
	res, err := s.conv.ConvSearch(ctx, wsdashboard.ConvSearchRequest{
		CallerCompanion: companion,
		CallerWorkspace: s.resolveConvCallerWorkspace(args, meta),
		Query:           query,
		SessionID:       strings.TrimSpace(sessionID),
		Workspace:       workspace,
		Status:          status,
		Kinds:           stringList(args["kinds"]),
		SinceMs:         sinceMs,
		UntilMs:         untilMs,
		Order:           order,
		Limit:           limit,
		SnippetChars:    snippetChars,
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatConvSearchText(res), nil)
}

func (s *Server) handleConvHistory(ctx context.Context, id json.RawMessage, args map[string]any) response {
	const tool = convHistoryTool
	sessionID, err := optionalStringArg(args, "session_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if strings.TrimSpace(sessionID) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: session_id is required", tool))
	}
	before, err := optionalStringArg(args, "before")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	after, err := optionalStringArg(args, "after")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	sinceRaw, err := optionalStringArg(args, "since")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	untilRaw, err := optionalStringArg(args, "until")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	sinceMs, err := parseConvTimeBound(sinceRaw, false)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: since: %w", tool, err))
	}
	untilMs, err := parseConvTimeBound(untilRaw, true)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: until: %w", tool, err))
	}
	limit, err := exactIntegerArgument(args, "limit", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	snippetChars, err := exactIntegerArgument(args, "snippet_chars", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	res, err := s.conv.ConvHistory(ctx, wsdashboard.ConvHistoryRequest{
		CallerCompanion: s.companionWorkConvCaller(),
		SessionID:       strings.TrimSpace(sessionID),
		Kinds:           stringList(args["kinds"]),
		Before:          strings.TrimSpace(before),
		After:           strings.TrimSpace(after),
		SinceMs:         sinceMs,
		UntilMs:         untilMs,
		Limit:           limit,
		SnippetChars:    snippetChars,
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatConvHistoryText(res), nil)
}

func (s *Server) handleConvRead(ctx context.Context, id json.RawMessage, args map[string]any) response {
	const tool = convReadTool
	sessionID, err := optionalStringArg(args, "session_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if strings.TrimSpace(sessionID) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: session_id is required", tool))
	}
	entryID, err := optionalStringArg(args, "entry_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	aroundID, err := optionalStringArg(args, "around_entry_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	rawBefore, hasBefore := args["context_before"]
	if rawBefore == nil {
		hasBefore = false
	}
	rawAfter, hasAfter := args["context_after"]
	if rawAfter == nil {
		hasAfter = false
	}
	contextBefore := 0
	if hasBefore {
		contextBefore, err = exactIntegerArgument(args, "context_before", 0)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		if contextBefore < 0 {
			return toolTextResponse(id, "", fmt.Errorf("%s: context_before must be 0 or greater", tool))
		}
	}
	contextAfter := 0
	if hasAfter {
		contextAfter, err = exactIntegerArgument(args, "context_after", 0)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		if contextAfter < 0 {
			return toolTextResponse(id, "", fmt.Errorf("%s: context_after must be 0 or greater", tool))
		}
	}
	maxBytes, err := exactIntegerArgument(args, "max_bytes", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if maxBytes < 0 {
		return toolTextResponse(id, "", fmt.Errorf("%s: max_bytes must be 0 or greater", tool))
	}
	byteOffset, err := exactIntegerArgument(args, "byte_offset", 0)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if byteOffset < 0 {
		return toolTextResponse(id, "", fmt.Errorf("%s: byte_offset must be 0 or greater", tool))
	}
	companion := s.companionWorkConvCaller()
	omitTools, omitMail, err := convReadOmissions(args, companion)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	res, err := s.conv.ConvRead(ctx, wsdashboard.ConvReadRequest{
		CallerCompanion: companion,
		OmitToolOutput:  omitTools,
		OmitMailContent: omitMail,
		SessionID:       strings.TrimSpace(sessionID),
		EntryID:         strings.TrimSpace(entryID),
		AroundEntryID:   strings.TrimSpace(aroundID),
		ContextBefore:   contextBefore,
		ContextAfter:    contextAfter,
		HasBefore:       hasBefore,
		HasAfter:        hasAfter,
		ByteOffset:      byteOffset,
		MaxBytes:        maxBytes,
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatConvReadText(res), nil)
}

func (s *Server) handleConvReveal(ctx context.Context, id json.RawMessage, args map[string]any) response {
	const tool = convRevealTool
	sessionID, err := optionalStringArg(args, "session_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if strings.TrimSpace(sessionID) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: session_id is required", tool))
	}
	entryID, err := optionalStringArg(args, "entry_id")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	reason, err := optionalStringArg(args, "reason")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	res, err := s.conv.ConvRevealSession(ctx, wsdashboard.ConvRevealRequest{
		SessionID: strings.TrimSpace(sessionID),
		EntryID:   strings.TrimSpace(entryID),
		Revive:    boolArgument(args["revive"]),
		Focus:     boolArgument(args["focus"]),
		Reason:    strings.TrimSpace(reason),
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatConvRevealText(res), nil)
}

func formatConvTS(tsMs int64) string {
	if tsMs <= 0 {
		return "-"
	}
	return time.UnixMilli(tsMs).UTC().Format(time.RFC3339)
}

func formatConvSessionsText(res wsdashboard.ConvSessionsResponse) string {
	var b strings.Builder
	if res.Indexing != "" {
		fmt.Fprintf(&b, "indexing: %s\n", res.Indexing)
	}
	if len(res.Sessions) == 0 {
		b.WriteString("no matching sessions\n")
		return b.String()
	}
	for _, s := range res.Sessions {
		fmt.Fprintf(&b, "%s  [%s]", s.SessionID, s.Status)
		if s.Label != "" {
			fmt.Fprintf(&b, "  %q", s.Label)
		}
		fmt.Fprintf(&b, "  entries=%d", s.EntryCount)
		if s.Harness != "" {
			if s.Model != "" {
				fmt.Fprintf(&b, "  %s/%s", s.Harness, s.Model)
			} else {
				fmt.Fprintf(&b, "  %s", s.Harness)
			}
		}
		if s.Parent != "" {
			fmt.Fprintf(&b, "  parent=%s", s.Parent)
		} else if s.IsChild {
			b.WriteString("  child=true")
		}
		if s.LastActiveAt != "" {
			fmt.Fprintf(&b, "  last=%s", s.LastActiveAt)
		}
		if s.Workspace != "" {
			fmt.Fprintf(&b, "  ws=%s", s.Workspace)
		}
		if s.Mailbox != "" {
			fmt.Fprintf(&b, "  hosted  mailbox=%s", s.Mailbox)
		} else if s.Hosted {
			b.WriteString("  hosted")
		}
		if s.HasBoard {
			b.WriteString("  board")
		}
		if s.OpenAsks > 0 {
			fmt.Fprintf(&b, "  open_asks=%d", s.OpenAsks)
		}
		if s.Focused {
			b.WriteString("  focused")
		}
		b.WriteByte('\n')
	}
	if res.Total > len(res.Sessions) {
		fmt.Fprintf(&b, "showing %d-%d of %d\n", res.Offset+1, res.Offset+len(res.Sessions), res.Total)
	}
	return b.String()
}

func formatConvSearchText(res wsdashboard.ConvSearchResponse) string {
	var b strings.Builder
	if res.Indexing != "" {
		fmt.Fprintf(&b, "indexing: %s\n", res.Indexing)
	}
	if len(res.Hits) == 0 {
		b.WriteString("no matches\n")
		return b.String()
	}
	for _, h := range res.Hits {
		fmt.Fprintf(&b, "%s  %s  %s  [%s]", h.SessionID, h.EntryID, formatConvTS(h.TS), h.Kind)
		if h.SessionStatus != "" {
			if h.SessionLabel != "" {
				fmt.Fprintf(&b, "  (%s: %s)", h.SessionStatus, h.SessionLabel)
			} else {
				fmt.Fprintf(&b, "  (%s)", h.SessionStatus)
			}
		}
		if h.Truncated {
			b.WriteString("  [truncated]")
		}
		b.WriteByte('\n')
		if h.Kind == "mail" && (h.Direction != "" || h.Peer != "" || h.Title != "") {
			fmt.Fprintf(&b, "  mail: %s %s %s\n", h.Direction, h.Peer, h.Title)
		}
		if h.Snippet != "" {
			fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(h.Snippet, "\n", " "))
		}
	}
	return b.String()
}

func formatConvHistoryText(res wsdashboard.ConvHistoryResponse) string {
	var b strings.Builder
	if len(res.Items) == 0 {
		fmt.Fprintf(&b, "no history entries for %s\n", res.SessionID)
		return b.String()
	}
	for _, item := range res.Items {
		trunc := ""
		if item.Truncated {
			trunc = ", truncated"
		}
		fmt.Fprintf(&b, "%s  %s  [%s]  (%dB%s)  %s\n",
			item.EntryID,
			formatConvTS(item.TS),
			item.Kind,
			item.Bytes,
			trunc,
			strings.ReplaceAll(item.Preview, "\n", " "),
		)
	}
	if res.HasMore {
		b.WriteString("has_more: true\n")
	}
	return b.String()
}

func formatConvReadText(res wsdashboard.ConvReadResponse) string {
	var b strings.Builder
	if res.Mode == "window" {
		fmt.Fprintf(&b, "session: %s\ntarget: %s\nentries: %d (total_bytes=%d", res.SessionID, res.TargetEntryID, len(res.Entries), res.TotalBytes)
		if res.WindowClipped {
			b.WriteString(", window_clipped=true")
		}
		b.WriteString(")\n")
		formatConvOmitted(&b, res.OmittedBytes)
		for _, e := range res.Entries {
			marker := ""
			if e.EntryID == res.TargetEntryID {
				marker = " [TARGET]"
			}
			trunc := ""
			if e.StoredTruncated {
				trunc = ", truncated"
			}
			fmt.Fprintf(&b, "\n--- %s [%s] %s (%dB%s)%s ---\n", e.EntryID, e.Kind, formatConvTS(e.TS), e.FullBytes, trunc, marker)
			if e.Kind == "mail" && (e.Direction != "" || e.Peer != "" || e.Title != "") {
				fmt.Fprintf(&b, "mail: %s %s — %s\n", e.Direction, e.Peer, e.Title)
			}
			b.WriteString(e.Text)
			if !strings.HasSuffix(e.Text, "\n") {
				b.WriteByte('\n')
			}
		}
		return b.String()
	}
	if res.Entry == nil {
		return errors.New("empty read response").Error() + "\n"
	}
	e := res.Entry
	fmt.Fprintf(&b, "session: %s\nentry_id: %s\nkind: %s\nts: %s\nbytes: %d (slice %d..%d, truncated=%v, has_more=%v)\n",
		res.SessionID, e.EntryID, e.Kind, formatConvTS(e.TS), e.FullBytes, res.ByteOffset, res.NextOffset, e.StoredTruncated, res.HasMore)
	formatConvOmitted(&b, res.OmittedBytes)
	if e.Kind == "mail" && (e.Direction != "" || e.Peer != "" || e.Title != "") {
		fmt.Fprintf(&b, "mail: %s %s — %s\n", e.Direction, e.Peer, e.Title)
	}
	b.WriteByte('\n')
	b.WriteString(e.Text)
	if !strings.HasSuffix(e.Text, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func formatConvRevealText(res wsdashboard.ConvRevealResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "session: %s\nstatus: %s\nrevived: %v\nfocused: %v\nemitted: %v\n",
		res.SessionID, res.Status, res.Revived, res.Focused, res.Emitted)
	if res.EntryID != "" {
		fmt.Fprintf(&b, "entry_id: %s\n", res.EntryID)
	}
	return b.String()
}
