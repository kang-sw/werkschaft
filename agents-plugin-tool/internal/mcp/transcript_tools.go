package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	transcriptSearchTool = "transcript.search"
	transcriptReadTool   = "transcript.read"
)

// TranscriptHost bridges the MCP server to the dashboard daemon's
// caller-scoped transcript search and verbatim reads (*wsdashboard.Daemon).
// Unlike ConvHost there is no conv_history_access gate: the resolved target
// is the whole scope. Only a live router binding can add the owning Lead.
type TranscriptHost interface {
	TranscriptSearch(ctx context.Context, req wsdashboard.TranscriptSearchRequest) (wsdashboard.TranscriptSearchResponse, error)
	TranscriptRead(ctx context.Context, req wsdashboard.TranscriptReadRequest) (wsdashboard.TranscriptReadResponse, error)
	TranscriptResolveTarget(ctx context.Context, callerReplyID, target string) (string, error)
}

var _ TranscriptHost = (*wsdashboard.Daemon)(nil)

func isTranscriptTool(name string) bool {
	return name == transcriptSearchTool || name == transcriptReadTool
}

// transcriptListed reports whether this connection advertises the transcript
// tools: only a dashboard-hosted session (its trusted token binding names the
// conversation) whose daemon answers them. Elsewhere a call by name gets the
// explicit unsupported refusal.
func (s *Server) transcriptListed() bool {
	if s.conversation == "" || s.transcript == nil {
		return false
	}
	if s.routerExplore {
		return s.routerExploreActive()
	}
	if !s.publicExecutorConnection() {
		return true
	}
	id, key := s.transcriptCaller()
	entry, found := s.lookupSession(key)
	if !found || !s.boardSidecarCaller(key) {
		return false
	}
	board, live := s.boardSidecarFor(key, entry)
	host, ok := s.callerBinding.(interface {
		RouterTranscriptOwns(callerID, callerKey, leadID string) bool
	})
	return live && ok && host.RouterTranscriptOwns(id, key, wsmailbox.ReplyID(board.boardKey))
}

// A missing marker cannot turn the executor into an ordinary worker.
// A record can only restrict access here. The runner checks the fresh
// marker, open request and live parent again for each transcript operation.
func (s *Server) publicExecutorConnection() bool {
	key := s.connectionSessionKey()
	if s.routerExplore || s.conversation == "" || s.hostedSessionKey() != "" {
		return false
	}
	// A resident record classifies ordinary workers without probing disk.
	if reader := s.agentRecordReader(); reader != nil {
		if rec, ok := reader.RecordByReplyID(s.conversation); ok {
			return rec.Playbook == whiteboardExecutorPlaybook
		}
	}
	if !s.boardSidecarCaller(key) {
		return false
	}
	_, marked := s.sessions.boardSidecarBoardKey(key)
	return marked
}

// transcriptCaller is the verified caller: the hosted conversation the
// connection's token bound, plus that session's own key for output scrubbing.
// Neither ever comes from tool arguments.
func (s *Server) transcriptCaller() (replyID, wsKey string) {
	replyID = s.conversation
	// Workers carry their own key in the daemon-supplied worker environment.
	// A matching token-bound conversation is required in either case.
	if key := s.connectionSessionKey(); key != "" && wsmailbox.ReplyID(key) == replyID {
		wsKey = key
	}
	return replyID, wsKey
}

// transcriptNotOwnedRefusal is the single refusal for every target that is
// not the caller or one of its descendants, so a refusal never reveals
// whether the named session exists.
func transcriptNotOwnedRefusal(tool string) string {
	return tool + ": target must be this session or one of its descendant sessions"
}

func transcriptUnsupportedRefusal(tool string) string {
	return tool + ": unsupported: transcript history is available only in dashboard-hosted sessions"
}

func (s *Server) handleTranscriptTool(ctx context.Context, id json.RawMessage, name string, args map[string]any) response {
	if !s.transcriptListed() {
		return toolErrorTextResponse(id, transcriptUnsupportedRefusal(name))
	}
	caller, callerKey := s.transcriptCaller()
	targetRaw, err := optionalStringArg(args, "target")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	var target string
	if host, ok := s.transcript.(interface {
		TranscriptResolveTargetFor(ctx context.Context, callerID, callerKey, target string) (string, error)
	}); ok {
		target, err = host.TranscriptResolveTargetFor(ctx, caller, callerKey, strings.TrimSpace(targetRaw))
	} else {
		target, err = s.transcript.TranscriptResolveTarget(ctx, caller, strings.TrimSpace(targetRaw))
	}
	if err != nil {
		return s.transcriptError(id, name, err)
	}
	switch name {
	case transcriptSearchTool:
		return s.handleTranscriptSearch(ctx, id, args, caller, callerKey, target)
	case transcriptReadTool:
		return s.handleTranscriptRead(ctx, id, args, caller, callerKey, target)
	default:
		return errorResponse(id, -32602, fmt.Sprintf("unknown tool: %s", name))
	}
}

func (s *Server) transcriptError(id json.RawMessage, tool string, err error) response {
	if errors.Is(err, wsdashboard.ErrTranscriptNotOwned) {
		return toolErrorTextResponse(id, transcriptNotOwnedRefusal(tool))
	}
	return toolErrorTextResponse(id, fmt.Sprintf("%s: %v", tool, err))
}

// transcriptBlankArg refuses a key the caller supplied as an empty or
// whitespace-only string. Omitting the key (or passing null) keeps its default;
// an explicitly blank id or cursor is a lost value, and silently paging from
// the oldest record instead would hand back unrelated history.
func transcriptBlankArg(args map[string]any, names ...string) error {
	for _, name := range names {
		if v, ok := args[name].(string); ok && strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s must not be empty; omit it instead", name)
		}
	}
	return nil
}

func (s *Server) handleTranscriptSearch(ctx context.Context, id json.RawMessage, args map[string]any, caller, callerKey, target string) response {
	const tool = transcriptSearchTool
	if err := transcriptBlankArg(args, "cursor"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	var str [5]string
	for i, field := range []string{"query", "since", "until", "order", "cursor"} {
		v, err := optionalStringArg(args, field)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		str[i] = strings.TrimSpace(v)
	}
	query, sinceRaw, untilRaw, order, cursor := str[0], str[1], str[2], str[3], str[4]
	sinceMs, err := parseConvTimeBound(sinceRaw, false)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: since: %w", tool, err))
	}
	untilMs, err := parseConvTimeBound(untilRaw, true)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: until: %w", tool, err))
	}
	limit, maxBytes, err := transcriptBounds(args)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	res, err := s.transcript.TranscriptSearch(ctx, wsdashboard.TranscriptSearchRequest{
		CallerReplyID: caller,
		CallerWSKey:   callerKey,
		TargetReplyID: target,
		Query:         query,
		Sources:       stringList(args["sources"]),
		Kinds:         stringList(args["kinds"]),
		SinceMs:       sinceMs,
		UntilMs:       untilMs,
		Order:         order,
		Limit:         limit,
		Cursor:        cursor,
		MaxBytes:      maxBytes,
	})
	if err != nil {
		return s.transcriptError(id, tool, err)
	}
	if res.Hits == nil {
		res.Hits = []wsdashboard.TranscriptHit{}
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatTranscriptSearchText(res), nil)
}

func (s *Server) handleTranscriptRead(ctx context.Context, id json.RawMessage, args map[string]any, caller, callerKey, target string) response {
	const tool = transcriptReadTool
	if err := transcriptBlankArg(args, "id", "cursor"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	var str [3]string
	for i, field := range []string{"source", "id", "cursor"} {
		v, err := optionalStringArg(args, field)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		str[i] = strings.TrimSpace(v)
	}
	source, recordID, cursor := str[0], str[1], str[2]
	if source == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: source is required (audit or ring)", tool))
	}
	var window [2]int
	for i, field := range []string{"before", "after"} {
		n, err := exactIntegerArgument(args, field, 0)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
		}
		if n < 0 {
			return toolTextResponse(id, "", fmt.Errorf("%s: %s must be 0 or greater", tool, field))
		}
		window[i] = n
	}
	limit, maxBytes, err := transcriptBounds(args)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	res, err := s.transcript.TranscriptRead(ctx, wsdashboard.TranscriptReadRequest{
		CallerReplyID: caller,
		CallerWSKey:   callerKey,
		TargetReplyID: target,
		Source:        source,
		ID:            recordID,
		Before:        window[0],
		After:         window[1],
		Cursor:        cursor,
		Limit:         limit,
		MaxBytes:      maxBytes,
	})
	if err != nil {
		return s.transcriptError(id, tool, err)
	}
	if res.Records == nil {
		res.Records = []wsdashboard.TranscriptRecord{}
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatTranscriptReadText(res), nil)
}

// transcriptBounds reads limit and max_bytes; zero selects the daemon's
// default and values above the maximum clamp there.
func transcriptBounds(args map[string]any) (limit, maxBytes int, err error) {
	if limit, err = exactIntegerArgument(args, "limit", 0); err != nil {
		return 0, 0, err
	}
	if limit < 0 {
		return 0, 0, errors.New("limit must be 0 or greater")
	}
	if maxBytes, err = exactIntegerArgument(args, "max_bytes", 0); err != nil {
		return 0, 0, err
	}
	if maxBytes < 0 {
		return 0, 0, errors.New("max_bytes must be 0 or greater")
	}
	return limit, maxBytes, nil
}

func formatTranscriptSearchText(res wsdashboard.TranscriptSearchResponse) string {
	var b strings.Builder
	if res.Indexing != "" {
		fmt.Fprintf(&b, "indexing: %s\n", res.Indexing)
	}
	if res.ScanCapped {
		b.WriteString("scan_capped: true (continue with next_cursor)\n")
	}
	if res.HistoryEvicted {
		b.WriteString("history_evicted: true\n")
	}
	if len(res.Hits) == 0 {
		b.WriteString("no matches\n")
	}
	for _, h := range res.Hits {
		fmt.Fprintf(&b, "%s  source=%s id=%s  [%s]  epoch=%d", h.Timestamp, h.Source, h.ID, h.Kind, h.CompactionEpoch)
		if h.Tool != "" {
			fmt.Fprintf(&b, "  tool=%s", h.Tool)
		}
		if h.CallID != "" {
			fmt.Fprintf(&b, "  call_id=%s", h.CallID)
		}
		b.WriteByte('\n')
		if h.Snippet != "" {
			fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(h.Snippet, "\n", " "))
		}
	}
	if res.NextCursor != "" {
		fmt.Fprintf(&b, "next_cursor: %s\n", res.NextCursor)
	}
	return b.String()
}

func formatTranscriptReadText(res wsdashboard.TranscriptReadResponse) string {
	var b strings.Builder
	if res.HistoryEvicted {
		b.WriteString("history_evicted: true\n")
	}
	if len(res.Records) == 0 {
		b.WriteString("no records\n")
	}
	for _, r := range res.Records {
		fmt.Fprintf(&b, "--- source=%s id=%s [%s] %s (%dB", r.Source, r.ID, r.Kind, r.Timestamp, r.Bytes)
		if r.Offset > 0 || r.Truncated {
			fmt.Fprintf(&b, ", slice %d..%d", r.Offset, r.Offset+len(r.Text))
		}
		if r.Truncated {
			b.WriteString(", truncated")
		}
		b.WriteByte(')')
		if r.Tool != "" {
			fmt.Fprintf(&b, " tool=%s", r.Tool)
		}
		if r.CallID != "" {
			fmt.Fprintf(&b, " call_id=%s", r.CallID)
		}
		if r.Match {
			b.WriteString(" [MATCH]")
		}
		b.WriteString(" ---\n")
		b.WriteString(r.Text)
		if !strings.HasSuffix(r.Text, "\n") {
			b.WriteByte('\n')
		}
	}
	if res.NextCursor != "" {
		fmt.Fprintf(&b, "next_cursor: %s\n", res.NextCursor)
	}
	return b.String()
}
