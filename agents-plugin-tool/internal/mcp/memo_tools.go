package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const (
	memoListTool   = "memo.list"
	memoAddTool    = "memo.add"
	memoEditTool   = "memo.edit"
	memoDeleteTool = "memo.delete"
)

// CompanionMemoHost serves Companion Brain's machine-global Dashboard Memo CRUD
// from daemon RAM and SQLite WAL storage.
type CompanionMemoHost interface {
	GlobalMemos() []wsdashboard.GlobalMemo
	AddGlobalMemo(ctx context.Context, text, sourceWorkspace string) (wsdashboard.GlobalMemo, []wsdashboard.GlobalMemo, error)
	EditGlobalMemo(ctx context.Context, id, text string) (wsdashboard.GlobalMemo, []wsdashboard.GlobalMemo, error)
	DeleteGlobalMemo(ctx context.Context, id string) ([]wsdashboard.GlobalMemo, error)
}

func isCompanionMemoTool(name string) bool {
	switch name {
	case memoListTool, memoAddTool, memoEditTool, memoDeleteTool:
		return true
	default:
		return false
	}
}

func memoTools() []map[string]any {
	return []map[string]any{
		{
			"name":        memoListTool,
			"description": "List all machine-global Dashboard Memos shared across every workspace and shown in Dashboard Memo.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"format":      stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        memoAddTool,
			"description": "Add a machine-global Dashboard Memo (max 8000 UTF-8 bytes after trimming) and broadcast live to open dashboard tabs.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"text":        stringProperty("Memo text to add (1 to 8000 UTF-8 bytes after trimming)."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"text"},
			},
		},
		{
			"name":        memoEditTool,
			"description": "Edit an existing machine-global Dashboard Memo by id (max 8000 UTF-8 bytes after trimming) and broadcast live to open dashboard tabs.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"id":          stringProperty("ID of the memo to update."),
					"text":        stringProperty("Replacement memo text (1 to 8000 UTF-8 bytes after trimming)."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"id", "text"},
			},
		},
		{
			"name":        memoDeleteTool,
			"description": "Delete a machine-global Dashboard Memo by id and broadcast live to open dashboard tabs.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"id":          stringProperty("ID of the memo to delete."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"id"},
			},
		},
	}
}

func (s *Server) companionMemoHost() CompanionMemoHost {
	if host, ok := s.companion.(CompanionMemoHost); ok {
		return host
	}
	return nil
}

func (s *Server) handleMemoTool(ctx context.Context, id json.RawMessage, name string, args map[string]any, caller sessionEntry, callerFound bool) response {
	if !callerFound || caller.companionRole != CompanionRoleWork {
		return errorResponse(id, -32601, fmt.Sprintf("tool not available in current %s MCP profile: %s", s.runtimeNamespace(), name))
	}
	host := s.companionMemoHost()
	if host == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: companion memo host is not available in this session", name))
	}

	switch name {
	case memoListTool:
		memos := host.GlobalMemos()
		if memos == nil {
			memos = []wsdashboard.GlobalMemo{}
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, map[string]any{"memos": memos, "count": len(memos)}, nil)
		}
		return toolTextResponse(id, formatGlobalMemosText(memos), nil)

	case memoAddTool:
		memo, all, err := host.AddGlobalMemo(ctx, stringValue(args["text"]), "")
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, map[string]any{"memo": memo, "count": len(all)}, nil)
		}
		return toolTextResponse(id, fmt.Sprintf("added memo %s (total: %d)\n%s", memo.ID, len(all), memo.Text), nil)

	case memoEditTool:
		memo, all, err := host.EditGlobalMemo(ctx, stringValue(args["id"]), stringValue(args["text"]))
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, map[string]any{"memo": memo, "count": len(all)}, nil)
		}
		return toolTextResponse(id, fmt.Sprintf("updated memo %s (total: %d)\n%s", memo.ID, len(all), memo.Text), nil)

	case memoDeleteTool:
		memoID := strings.TrimSpace(stringValue(args["id"]))
		all, err := host.DeleteGlobalMemo(ctx, memoID)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, map[string]any{"deleted_id": memoID, "count": len(all)}, nil)
		}
		return toolTextResponse(id, fmt.Sprintf("deleted memo %s (remaining: %d)", memoID, len(all)), nil)

	default:
		return errorResponse(id, -32602, fmt.Sprintf("unknown memo tool: %s", name))
	}
}

func formatGlobalMemosText(memos []wsdashboard.GlobalMemo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "memos: %d\n", len(memos))
	for _, m := range memos {
		fmt.Fprintf(&b, "- [%s] %s\n", m.ID, m.Text)
	}
	return b.String()
}
