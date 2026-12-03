package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// boardAuditSnapshotView is the part of an audit snapshot the daemon reads
// back: evidence IDs for validation and each topic's history window.
type boardAuditSnapshotView struct {
	Mode   string `json:"mode"`
	Topics []struct {
		Name       string `json:"name"`
		Label      string `json:"label"`
		StateEntry string `json:"state_entry"`
		OnEntry    string `json:"on_entry"`
		Items      []struct {
			ID       int      `json:"id"`
			Evidence []string `json:"evidence"`
		} `json:"items"`
		Logs []struct {
			ID string `json:"id"`
		} `json:"logs"`
		Panels []struct {
			ID string `json:"id"`
		} `json:"panels"`
		StatePanel *struct {
			ID string `json:"id"`
		} `json:"state_panel"`
	} `json:"topics"`
}

func parseBoardAuditSnapshot(snapshot []byte) (boardAuditSnapshotView, error) {
	var board boardAuditSnapshotView
	err := json.Unmarshal(snapshot, &board)
	return board, err
}

// boardAuditDetailEvidence maps topic -> entry IDs fetched for the final pass.
func boardAuditDetailEvidence(details []byte) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	if len(details) == 0 {
		return out, nil
	}
	var doc struct {
		Details []struct {
			Topic   string `json:"topic"`
			Entries []struct {
				ID string `json:"id"`
			} `json:"entries"`
		} `json:"details"`
	}
	if err := json.Unmarshal(details, &doc); err != nil {
		return nil, err
	}
	for _, d := range doc.Details {
		for _, e := range d.Entries {
			if d.Topic != "" && e.ID != "" {
				if out[d.Topic] == nil {
					out[d.Topic] = map[string]bool{}
				}
				out[d.Topic][e.ID] = true
			}
		}
	}
	return out, nil
}

// boardAuditDetailRequests dedupes and caps the first pass's requests and
// anchors each topic_logs request before the snapshot's oldest included log,
// so the final pass receives only history the snapshot left out.
func boardAuditDetailRequests(in []wswhiteboard.AuditDetailRequest, snapshot []byte) []wswhiteboard.AuditDetailRequest {
	board, _ := parseBoardAuditSnapshot(snapshot)
	seen := map[wswhiteboard.AuditDetailRequest]bool{}
	var out []wswhiteboard.AuditDetailRequest
	for _, r := range in {
		r = wswhiteboard.AuditDetailRequest{Kind: strings.TrimSpace(r.Kind), ID: strings.TrimSpace(r.ID)}
		if r.ID == "" || seen[r] {
			continue
		}
		seen[r] = true
		if r.Kind == "topic_logs" {
			for _, t := range board.Topics {
				if (t.Name == r.ID || t.Label == r.ID) && len(t.Logs) > 0 {
					r.Before = t.Logs[0].ID
					break
				}
			}
		}
		if out = append(out, r); len(out) == wswhiteboard.AuditDetailMaxRequests {
			break
		}
	}
	return out
}

// boardAuditPasses runs the first pass and, only when it names records it needs
// verbatim, one final pass over the snapshot plus those records read in
// process. The final pass never loops: its need_details is ignored.
func (d *Daemon) boardAuditPasses(ctx context.Context, reg Registration, topic string, snapshot []byte) (boardAuditReply, error) {
	schema := json.RawMessage(boardAuditSchema)
	raw, err := d.boardAuditBackend.Run(ctx, reg, string(snapshot), boardAuditSystem, schema)
	if err != nil {
		return boardAuditReply{}, err
	}
	first, err := decodeBoardAuditPass(raw)
	if err != nil {
		return boardAuditReply{}, err
	}
	firstErr := validateBoardAuditReply(first.boardAuditReply, snapshot, nil)
	reqs := boardAuditDetailRequests(first.NeedDetails, snapshot)
	if len(reqs) == 0 {
		return first.boardAuditReply, firstErr
	}
	reply, err := d.boardAuditFinalPass(ctx, reg, topic, snapshot, reqs, schema)
	if err != nil && firstErr == nil && ctx.Err() == nil {
		// A failed drill-down keeps the valid first-pass verdict.
		if d.log != nil {
			fmt.Fprintln(d.log, "whiteboard audit final pass", reg.ReplyID, err)
		}
		return first.boardAuditReply, nil
	}
	return reply, err
}

func (d *Daemon) boardAuditFinalPass(ctx context.Context, reg Registration, topic string, snapshot []byte, reqs []wswhiteboard.AuditDetailRequest, schema json.RawMessage) (boardAuditReply, error) {
	details, err := d.boardAuditBackend.Details(reg, topic, reqs)
	if err != nil {
		return boardAuditReply{}, err
	}
	prompt := `{"final_pass":true,"snapshot":` + string(snapshot) + `,"details":` + string(details) + `}`
	raw, err := d.boardAuditBackend.Run(ctx, reg, prompt, boardAuditSystem, schema)
	if err != nil {
		return boardAuditReply{}, err
	}
	return parseBoardAuditReply(raw, snapshot, details)
}
