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

// callerTierBundlesReader is the runner's memory-only bundle read for an
// authenticated connection (*wsagent.Runner.CallerTierBundles), the bundle
// pair of CallerRootLeadHarness.
type callerTierBundlesReader interface {
	CallerTierBundles(conversation, capability string) (callerBundle, leadBundle string)
}

// tierBundlesCallerReader is the runner's memory-only bundle read for a
// session key's caller (*wsagent.Runner.TierBundles), the bundle pair of
// RootLeadHarness.
type tierBundlesCallerReader interface {
	TierBundles(wsagent.AgentCaller) (callerBundle, leadBundle string)
}

var (
	_ callerTierBundlesReader = (*wsagent.Runner)(nil)
	_ tierBundlesCallerReader = (*wsagent.Runner)(nil)
)

// keyLeadReader is the reader tierContext discovers a session key's root
// lead through: the caller binding, else the hosted runner. ok is false for
// a blank key or when neither reads root leads.
func (s *Server) keyLeadReader(key string) (rootLeadCallerReader, bool) {
	if key == "" {
		return nil, false
	}
	if reader, ok := s.callerBinding.(rootLeadCallerReader); ok {
		return reader, true
	}
	if reader, ok := s.agents.(rootLeadCallerReader); ok {
		return reader, true
	}
	return nil, false
}

func (s *Server) keyTierCaller(caller, key string) wsagent.AgentCaller {
	return wsagent.AgentCaller{Parent: wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: s.mailboxReplyID(key)}, Harness: caller}
}

// tierContext is the bundle-first resolution context for a caller on
// callerHarness, discovered from one source per side so every bundle pairs
// with the harness it was read beside (7334): with a session key whose root
// lead is readable, the key's own record and root lead (keyLeadReader);
// otherwise the authenticated connection (tierLeadHarness), whose caller
// bundle is used only when the connection's verified backend is
// callerHarness. A reader that exposes no bundles leaves them blank, which
// resolves harness-only exactly as before.
func (s *Server) tierContext(callerHarness, key string) wsconfig.TierContext {
	ctx := wsconfig.TierContext{CallerHarness: callerHarness}
	if reader, ok := s.keyLeadReader(key); ok {
		caller := s.keyTierCaller(callerHarness, key)
		ctx.LeadHarness = reader.RootLeadHarness(caller)
		if bundles, ok := reader.(tierBundlesCallerReader); ok {
			ctx.CallerBundle, ctx.LeadBundle = bundles.TierBundles(caller)
		}
		return ctx
	}
	ctx.LeadHarness = s.tierLeadHarness(callerHarness)
	ctx.CallerBundle, ctx.LeadBundle = s.connectionTierBundles(callerHarness)
	return ctx
}

// connectionTierBundles is the authenticated connection's own and root-lead
// tier bundles (memory-only). The caller bundle is dropped unless the
// connection's verified backend is callerHarness, so a walk for another
// harness never borrows the connection's launch bundle.
func (s *Server) connectionTierBundles(callerHarness string) (callerBundle, leadBundle string) {
	reader, ok := s.callerBinding.(callerTierBundlesReader)
	if !ok {
		return "", ""
	}
	callerBundle, leadBundle = reader.CallerTierBundles(s.conversation, strings.TrimSpace(s.getenv(wsagent.EnvPiToken)))
	if backend := s.agentAdmissionBackend(); callerHarness == "" || (backend != callerHarness && backend != wsagent.TierRuntimeHarness(callerHarness)) {
		callerBundle = ""
	}
	return callerBundle, leadBundle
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
