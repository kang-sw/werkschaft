package mcp

import (
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"strings"
)

type rootLeadHarnessReader interface {
	CallerRootLeadHarness(conversation, capability string) string
}
type rootLeadCallerReader interface {
	RootLeadHarness(wsagent.AgentCaller) string
}

// tierLeadHarness uses only runner memory. Explicit simulation context wins
// over the authenticated connection, then defaults to the caller.
func (s *Server) tierLeadHarness(caller string, explicit ...string) string {
	if len(explicit) > 0 {
		return explicit[0]
	}
	if reader, ok := s.callerBinding.(rootLeadHarnessReader); ok {
		if h := reader.CallerRootLeadHarness(s.conversation, strings.TrimSpace(s.getenv(wsagent.EnvPiToken))); h != "" {
			return h
		}
	}
	return caller
}

func (s *Server) tierLeadHarnessForKey(caller, key string) string {
	if key != "" {
		if reader, ok := s.callerBinding.(rootLeadCallerReader); ok {
			return reader.RootLeadHarness(wsagent.AgentCaller{Parent: wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: s.mailboxReplyID(key)}, Harness: caller})
		}
		if reader, ok := s.agents.(rootLeadCallerReader); ok {
			return reader.RootLeadHarness(wsagent.AgentCaller{Parent: wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: s.mailboxReplyID(key)}, Harness: caller})
		}
	}
	return s.tierLeadHarness(caller)
}

func refuseDirectDynamicTier(opts wsconfig.Options, tier string) error {
	if err := wsconfig.RefuseDirectDynamicTierToken(tier); err != nil {
		return err
	}
	aliases, err := wsconfig.LoadTierAliases(opts)
	if err == nil {
		return wsconfig.RefuseDynamicTierToken(aliases[strings.ToLower(strings.TrimSpace(tier))])
	}
	return nil
}

// rejectBareSpawnTier resolves the caller's scoped opt-in policy. Inspection
// tools continue accepting bare sizes; spawn admission applies the refusal.
func (s *Server) rejectBareSpawnTier(sessionKey string) bool {
	resolver := wsconfig.NewResolver(s.sessionConfigOptions(sessionKey), map[string]string{wsconfig.ItemAgentRejectBareSpawnTier: "false"}, sessionConfigAdapter{s: s.sessions}, nil)
	value, err := resolver.Get(sessionKey, wsconfig.ItemAgentRejectBareSpawnTier)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(value.Value)) {
	case "true", "on", "1", "yes":
		return true
	default:
		return false
	}
}
