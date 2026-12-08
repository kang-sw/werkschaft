package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type workspacePeersHost interface {
	WorkspacePeers(string) ([]wsdashboard.SessionPeer, error)
}

func (s *Server) handleMailboxWorkspacePeers(id json.RawMessage, args map[string]any) response {
	key, _ := args["session_key"].(string)
	rows, err := s.readWorkspacePeers(wsmailbox.ReplyID(strings.TrimSpace(key)))
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if rows == nil {
		rows = []wsdashboard.SessionPeer{}
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, rows, nil)
	}
	if len(rows) == 0 {
		return toolTextResponse(id, "No workspace peers.\n", nil)
	}
	var out strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&out, "%s: label=%q worktree=%q branch=%q harness=%s status=%s", row.Mailbox, row.Label, row.Worktree, row.Branch, row.Harness, row.Status)
		if row.Role != "" {
			fmt.Fprintf(&out, " role=%s", row.Role)
		}
		out.WriteByte('\n')
	}
	return toolTextResponse(id, out.String(), nil)
}

func (s *Server) readWorkspacePeers(replyID string) ([]wsdashboard.SessionPeer, error) {
	if host, ok := s.live.host.(workspacePeersHost); ok {
		return host.WorkspacePeers(replyID)
	}
	dir, err := s.dashboard.stateDir()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return wsdashboard.FetchSessionPeers(ctx, s.metaHTTPClient(), dir, replyID, s.endpoint)
}
