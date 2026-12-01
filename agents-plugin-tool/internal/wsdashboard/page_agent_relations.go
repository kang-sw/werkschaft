package wsdashboard

import "github.com/kang-sw/devenv/internal/wslive"

// boardAgentSource projects badge evidence from the runner and snapshot cache.
// Both lookups are resident reads, including while processing live-only wakes.
type boardAgentSource interface {
	SetBoardAgentSources(host any, snapshot func(string) *wslive.Snapshot)
	BoardAgentStamp(owner string, ids []string) string
}

func (a agentSessions) SetBoardAgentSources(host any, snapshot func(string) *wslive.Snapshot) {
	if source, ok := a.inner.(boardAgentSource); ok {
		source.SetBoardAgentSources(host, snapshot)
	}
}

func (a agentSessions) BoardAgentStamp(owner string, ids []string) string {
	if source, ok := a.inner.(boardAgentSource); ok {
		return source.BoardAgentStamp(owner, ids)
	}
	return ""
}

func (r pageReader) bindBoardAgents() {
	if source, ok := r.source.(boardAgentSource); ok {
		source.SetBoardAgentSources(r.agents, func(id string) *wslive.Snapshot {
			if r.snapshots == nil {
				return nil
			}
			return r.snapshots.lastKnown(r.dir, id)
		})
	}
}

func (r pageReader) boardAgentsChanged(replyID string, page PageContent) bool {
	if len(page.BoardAgents) == 0 {
		return false
	}
	source, ok := r.source.(boardAgentSource)
	return ok && source.BoardAgentStamp(replyID, page.BoardAgents) != page.BoardAgentStamp
}

func (r pageReader) boardAgentStamp(replyID string, ids []string) string {
	if source, ok := r.source.(boardAgentSource); ok && len(ids) > 0 {
		return source.BoardAgentStamp(replyID, ids)
	}
	return ""
}
