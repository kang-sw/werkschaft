package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type boardAgentSources struct {
	records  AgentRecordReader
	snapshot func(string) *wslive.Snapshot
}

// SetBoardAgentSources binds only resident daemon evidence. The dashboard's
// page reader supplies a memory-only snapshot lookup, never a store reader.
func (src *DashboardSessionSource) SetBoardAgentSources(host any, snapshot func(string) *wslive.Snapshot) {
	sources := boardAgentSources{snapshot: snapshot}
	sources.records, _ = host.(AgentRecordReader)
	src.boards.mu.Lock()
	src.boards.agentSources = sources
	src.boards.mu.Unlock()
}

type dashboardBoardAgents struct {
	sources boardAgentSources
	owner   string
	badges  map[string]wswhiteboard.AgentBadge
}

func (src *DashboardSessionSource) boardAgents(owner string) *dashboardBoardAgents {
	src.boards.mu.Lock()
	sources := src.boards.agentSources
	src.boards.mu.Unlock()
	return &dashboardBoardAgents{sources: sources, owner: owner, badges: map[string]wswhiteboard.AgentBadge{}}
}

func (r *dashboardBoardAgents) AgentStatus(id string) (wswhiteboard.AgentBadge, bool) {
	if badge, ok := r.badges[id]; ok {
		return badge, true
	}
	b := wswhiteboard.AgentBadge{ReplyID: id, Status: "unknown"}
	// Lineage projects even open records through closedState; only resident
	// record stamps prove closure here.
	if r.sources.records != nil {
		if rec, ok := r.sources.records.RecordByReplyID(id); ok {
			b.Label, b.Model, b.Tier = rec.Label, rec.Model, rec.Tier
			if rec.ClosedAt != "" || (rec.HandedOffAt != "" && !wsdashboard.HeldAgentWorker(rec.Lead, rec.HolderID, rec.HandedOffAt)) {
				b.Status = "closed"
			}
		}
	}
	if b.Status != "closed" && r.sources.snapshot != nil {
		if snap := r.sources.snapshot(r.owner); snap != nil {
			for _, a := range snap.Agents {
				// Retained name check: older daemon snapshots identify hosted rows
				// by this persisted prefix (TestDashboardAgentBadgeProjection).
				if a.ReplyID != id && a.ID != "pi:"+id {
					continue
				}
				b.Status, b.Holding, b.Alive = a.Status, a.Holding, a.Alive
				if a.Label != "" {
					b.Label = a.Label
				}
				if a.Model != "" {
					b.Model = a.Model
				}
				break
			}
		}
	}
	if !slices.Contains([]string{"running", "done", "failed", "closed"}, b.Status) {
		b.Status = "unknown"
	}
	r.badges[id] = b
	return b, true
}

func (r *dashboardBoardAgents) captured() ([]string, string) {
	ids := make([]string, 0, len(r.badges))
	for id := range r.badges {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, r.stamp(ids)
}

func (r *dashboardBoardAgents) stamp(ids []string) string {
	var raw strings.Builder
	for _, id := range ids {
		badge, _ := r.AgentStatus(id)
		data, _ := json.Marshal(badge)
		raw.Write(data)
	}
	sum := sha256.Sum256([]byte(raw.String()))
	return hex.EncodeToString(sum[:])
}

// BoardAgentStamp covers exactly the status and identity fields badges render.
// Tokens, timestamps, tool activity and unrelated agents cannot move it.
func (src *DashboardSessionSource) BoardAgentStamp(owner string, ids []string) string {
	return src.boardAgents(owner).stamp(ids)
}

var _ wsdashboard.BoardTopicAgentSource = (*DashboardSessionSource)(nil)

// BoardTopicAgents reads only the board currently held by the daemon.
func (src *DashboardSessionSource) BoardTopicAgents(owner string) map[string][]wswhiteboard.TopicAgentLink {
	if src.store == nil || src.store.boards == nil {
		return nil
	}
	var links map[string][]wswhiteboard.TopicAgentLink
	src.store.boards.peekHeldByReplyID(owner, func(b *wswhiteboard.BoardDB) { links = b.TopicAgentRelations() })
	return links
}
