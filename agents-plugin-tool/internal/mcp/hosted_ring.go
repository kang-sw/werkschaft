package mcp

import "github.com/kang-sw/devenv/internal/wslive"

// appendHostedRing joins the wsagent writer's apply-through-append ordering.
// The proxy MCP server, hosted runner and LeadMailbox run in the same daemon;
// neither hosted caller holds a liveSession or ownership lock here.
func (s *Server) appendHostedRing(key, dir string, entries []wslive.RingEntry) (int, bool) {
	release := wslive.LockRingOrder(wslive.RingDir(dir))
	defer release()
	if err := wslive.FlushRingRetry(wslive.RingDir(dir)); err != nil {
		return 0, false
	}
	return s.appendLiveRing(key, dir, nil, entries)
}
