package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// The Companion Brain's read-only session peeks. The Brain is a guest in the
// user's sessions: it addresses one by reply-id (conv.sessions' session_id),
// never by session key, and a peek reads that session's board or workspace
// without writing, answering, or renewing anything. The daemon refuses an
// unlisted (companion), archived, or unknown session as "not found".

const (
	convBoardTool     = "conv.board"
	convWorkspaceTool = "conv.workspace"

	convWorkspaceLogDefault  = 10
	convWorkspaceLogMax      = 30
	convWorkspaceTicketsMax  = 15
	convWorkspacePeekTimeout = 15 * time.Second
)

// convPeekHost is the optional ConvHost extension answering the Brain's peeks
// (*wsdashboard.Daemon implements it). A host without it lists no peek tool.
type convPeekHost interface {
	ConvPeekTarget(ctx context.Context, sessionID string) (wsdashboard.ConvPeekTarget, error)
	ConvBoard(ctx context.Context, req wsdashboard.ConvBoardRequest) (wsdashboard.ConvBoardResponse, error)
}

var _ convPeekHost = (*wsdashboard.Daemon)(nil)

func isConvPeekTool(name string) bool {
	return name == convBoardTool || name == convWorkspaceTool
}

// convPeekAvailable reports whether this connection's host answers peeks.
func (s *Server) convPeekAvailable() bool {
	_, ok := s.conv.(convPeekHost)
	return ok
}

// convPeekRefusal gates the peek tools: companion-work only, on a host that
// answers them. An opted-in lead keeps its own conv tools but never peeks.
func (s *Server) convPeekRefusal(name string, companion bool) string {
	if !companion {
		return fmt.Sprintf("%s: permission denied: read-only session peeks are available to the companion-work session only", name)
	}
	if !s.convPeekAvailable() {
		return fmt.Sprintf("%s: session peeks are not available in this session", name)
	}
	return ""
}

func convPeekTools() []map[string]any {
	return []map[string]any{
		{
			"name":        convBoardTool,
			"description": "Read-only peek at a listed session's whiteboard by reply-id (session_id from conv.sessions): topics, panels, log, and open asks. Never writes or answers on it; reach the session with mailbox.send.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"session_id":  stringProperty("Target session reply-id (required)."),
					"payload":     objectProperty("Optional whiteboard.query payload (topic, ids, status, text, depth); omit for the overview."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_id"},
			},
		},
		{
			"name":        convWorkspaceTool,
			"description": "Read-only peek at a listed session's workspace by reply-id (session_id from conv.sessions): ready/todo tickets plus, in a git project, branch, status, and recent commits; a plain folder reports plain.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"session_id":  stringProperty("Target session reply-id (required)."),
					"log_limit":   integerProperty("Recent commits to show. Defaults to 10; max 30."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_id"},
			},
		},
	}
}

func convRequiredSessionID(tool string, args map[string]any) (string, error) {
	sessionID, err := optionalStringArg(args, "session_id")
	if err != nil {
		return "", fmt.Errorf("%s: %w", tool, err)
	}
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return "", fmt.Errorf("%s: session_id is required", tool)
	}
	return sessionID, nil
}

// optionalBoolArg reads an optional boolean argument; ok is false when absent.
func optionalBoolArg(args map[string]any, name string) (value, ok bool, err error) {
	raw, present := args[name]
	if !present || raw == nil {
		return false, false, nil
	}
	v, isBool := raw.(bool)
	if !isBool {
		return false, false, fmt.Errorf("%s must be a boolean", name)
	}
	return v, true, nil
}

// convReadOmissions resolves conv.read's prose-first flags: companion-work
// omits tool output and mail bodies by default, every other caller reads in
// full, and an explicit include_* argument overrides either default.
func convReadOmissions(args map[string]any, companion bool) (omitTools, omitMail bool, err error) {
	omitTools, omitMail = companion, companion
	if v, ok, err := optionalBoolArg(args, "include_tool_output"); err != nil {
		return false, false, err
	} else if ok {
		omitTools = !v
	}
	if v, ok, err := optionalBoolArg(args, "include_mail_content"); err != nil {
		return false, false, err
	} else if ok {
		omitMail = !v
	}
	return omitTools, omitMail, nil
}

// formatConvOmitted notes the bytes conv.read's prose-first rendering left out.
func formatConvOmitted(b *strings.Builder, omitted int) {
	if omitted > 0 {
		fmt.Fprintf(b, "omitted: %d bytes of tool output or mail content (include_tool_output / include_mail_content show them)\n", omitted)
	}
}

func (s *Server) handleConvBoard(ctx context.Context, id json.RawMessage, args map[string]any) response {
	const tool = convBoardTool
	host, _ := s.conv.(convPeekHost)
	sessionID, err := convRequiredSessionID(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var payload any
	if raw, ok := args["payload"]; ok && raw != nil {
		if _, isObject := raw.(map[string]any); !isObject {
			return toolTextResponse(id, "", fmt.Errorf("%s: payload must be an object", tool))
		}
		payload = raw
	}
	res, err := host.ConvBoard(ctx, wsdashboard.ConvBoardRequest{SessionID: sessionID, Payload: payload})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatConvBoardText(res), nil)
}

func formatConvPeekHeader(b *strings.Builder, t wsdashboard.ConvPeekTarget) {
	fmt.Fprintf(b, "session: %s  [%s]", t.SessionID, t.Status)
	if t.Label != "" {
		fmt.Fprintf(b, "  %q", t.Label)
	}
	b.WriteByte('\n')
	if t.Workspace != "" {
		fmt.Fprintf(b, "workspace: %s\n", t.Workspace)
	}
}

func formatConvBoardText(res wsdashboard.ConvBoardResponse) string {
	var b strings.Builder
	formatConvPeekHeader(&b, res.ConvPeekTarget)
	if len(res.OpenAskIDs) > 0 {
		fmt.Fprintf(&b, "open asks: %d (%s)\n", len(res.OpenAskIDs), strings.Join(res.OpenAskIDs, " "))
	} else if res.OpenAsks > 0 {
		fmt.Fprintf(&b, "open asks: %d\n", res.OpenAsks)
	}
	if strings.TrimSpace(res.Board) == "" {
		b.WriteString("no whiteboard\n")
		return b.String()
	}
	b.WriteString("\n")
	b.WriteString(res.Board)
	if !strings.HasSuffix(res.Board, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

// convWorkspaceTicket is one ready/todo ticket in a workspace peek.
type convWorkspaceTicket struct {
	Stem   string `json:"stem"`
	Status string `json:"status"`
	Title  string `json:"title,omitempty"`
}

// convWorkspacePeek is conv.workspace's result. A section that cannot be read
// is left out and named in Problems; the others still answer. Plain marks a
// plain (non-git) folder workspace, which has no git sections by design.
type convWorkspacePeek struct {
	wsdashboard.ConvPeekTarget
	Plain        bool                  `json:"plain,omitempty"`
	Git          *wsgit.StatusResult   `json:"git,omitempty"`
	Commits      []wsgit.Commit        `json:"commits,omitempty"`
	Tickets      []convWorkspaceTicket `json:"tickets,omitempty"`
	TicketsTotal int                   `json:"tickets_total,omitempty"`
	Problems     []string              `json:"problems,omitempty"`
	log          *wsgit.LogResult
}

func (s *Server) handleConvWorkspace(ctx context.Context, id json.RawMessage, args map[string]any) response {
	const tool = convWorkspaceTool
	host, _ := s.conv.(convPeekHost)
	sessionID, err := convRequiredSessionID(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	limit, err := exactIntegerArgument(args, "log_limit", convWorkspaceLogDefault)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	limit = min(max(limit, 1), convWorkspaceLogMax)
	target, err := host.ConvPeekTarget(ctx, sessionID)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", tool, err))
	}
	peek := s.peekWorkspace(ctx, target, limit)
	if wantsJSON(args) {
		return toolJSONResponse(id, peek, nil)
	}
	return toolTextResponse(id, formatConvWorkspaceText(peek), nil)
}

// peekWorkspace reads target's workspace: git status and recent commits (a
// git project only; a plain folder is marked Plain instead) and the
// ready/todo tickets (none when it has no board). Each section fails on its
// own.
func (s *Server) peekWorkspace(ctx context.Context, target wsdashboard.ConvPeekTarget, limit int) convWorkspacePeek {
	peek := convWorkspacePeek{ConvPeekTarget: target}
	root := strings.TrimSpace(target.Workspace)
	if root == "" {
		peek.Problems = append(peek.Problems, "workspace: unknown for this session")
		return peek
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		peek.Problems = append(peek.Problems, "workspace: not an accessible directory")
		return peek
	}
	ctx, cancel := context.WithTimeout(ctx, convWorkspacePeekTimeout)
	defer cancel()
	peek.Plain = convPeekPlainFolder(root)
	if !peek.Plain {
		if st, err := s.gitClient().Status(ctx, root); err != nil {
			peek.Problems = append(peek.Problems, "git status: "+err.Error())
		} else {
			peek.Git = &st
		}
		if lg, err := s.gitClient().Log(ctx, root, wsgit.LogOptions{Limit: limit}); err != nil {
			peek.Problems = append(peek.Problems, "git log: "+err.Error())
		} else {
			peek.Commits, peek.log = lg.Commits, &lg
		}
	}
	tickets, err := wsdoc.TicketsList(root, wsdoc.TicketListOptions{Statuses: []string{"ready", "todo"}})
	if err != nil {
		// A workspace without a ticket board simply has no tickets.
		if !errors.Is(err, fs.ErrNotExist) {
			peek.Problems = append(peek.Problems, "tickets: "+err.Error())
		}
		return peek
	}
	peek.TicketsTotal = len(tickets)
	for _, t := range tickets {
		if len(peek.Tickets) >= convWorkspaceTicketsMax {
			break
		}
		peek.Tickets = append(peek.Tickets, convWorkspaceTicket{Stem: t.Stem, Status: t.Status, Title: t.Title})
	}
	return peek
}

// convPeekPlainFolder reports whether root is a plain (non-git) folder: no
// .git entry (a directory, or a worktree's or submodule's file) at root or any
// ancestor, the same walk git's own discovery makes.
func convPeekPlainFolder(root string) bool {
	dir := filepath.Clean(root)
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
}

func formatConvWorkspaceText(peek convWorkspacePeek) string {
	var b strings.Builder
	formatConvPeekHeader(&b, peek.ConvPeekTarget)
	if peek.HasBoard || peek.OpenAsks > 0 {
		fmt.Fprintf(&b, "board: %v  open_asks=%d\n", peek.HasBoard, peek.OpenAsks)
	}
	if peek.Plain {
		b.WriteString("plain folder: not a git repository (no branch, status, or commits)\n")
	}
	if peek.Git != nil {
		b.WriteString("\n--- git ---\n")
		b.WriteString(formatGitStatusWithImplTicket(*peek.Git, nil))
	}
	if peek.log != nil {
		b.WriteString("\n--- recent commits ---\n")
		b.WriteString(formatGitLog(*peek.log))
	}
	if peek.TicketsTotal > 0 {
		b.WriteString("\n--- tickets (ready/todo) ---\n")
		for _, t := range peek.Tickets {
			fmt.Fprintf(&b, "%s  [%s]", t.Stem, t.Status)
			if t.Title != "" {
				fmt.Fprintf(&b, "  %s", t.Title)
			}
			b.WriteByte('\n')
		}
		if more := peek.TicketsTotal - len(peek.Tickets); more > 0 {
			fmt.Fprintf(&b, "... and %d more\n", more)
		}
	}
	for _, p := range peek.Problems {
		fmt.Fprintf(&b, "problem: %s\n", p)
	}
	return b.String()
}
