package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// toolAliasTable spells ws's canonical (dotted) tool names the way one
// connection's host accepts them. A nil table is the identity.
type toolAliasTable struct {
	toAlias     map[string]string
	toCanonical map[string]string
}

// buildToolAliasTable spells every name under scheme (wsagent.ApplyToolNameScheme)
// and refuses a table that is not one-to-one: two names with one alias, or an
// alias that is another tool's canonical name, would make a call ambiguous.
// The identity scheme returns nil.
func buildToolAliasTable(scheme string, names []string) (*toolAliasTable, error) {
	if scheme == "" {
		return nil, nil
	}
	canonical := make(map[string]bool, len(names))
	for _, name := range names {
		canonical[name] = true
	}
	table := &toolAliasTable{toAlias: make(map[string]string, len(names)), toCanonical: make(map[string]string, len(names))}
	for _, name := range names {
		alias, ok := wsagent.ApplyToolNameScheme(scheme, name)
		if !ok {
			return nil, fmt.Errorf("unknown tool-name scheme %q", scheme)
		}
		if other, taken := table.toCanonical[alias]; taken && other != name {
			return nil, fmt.Errorf("tool-name scheme %q gives %q and %q one alias %q", scheme, other, name, alias)
		}
		if canonical[alias] && alias != name {
			return nil, fmt.Errorf("tool-name scheme %q spells %q as %q, the canonical name of another tool", scheme, name, alias)
		}
		table.toAlias[name] = alias
		table.toCanonical[alias] = name
	}
	return table, nil
}

// advertised is the name a connection's tool list shows for canonical name.
func (t *toolAliasTable) advertised(name string) string {
	if t != nil {
		if alias, ok := t.toAlias[name]; ok {
			return alias
		}
	}
	return name
}

// canonical maps an advertised alias back to its canonical name; any other
// name, a canonical one included, is returned as it is.
func (t *toolAliasTable) canonical(name string) string {
	if t != nil {
		if canonical, ok := t.toCanonical[name]; ok {
			return canonical
		}
	}
	return name
}

// connectionDescriptor is what a hosted conversation's backend registration says
// about the connection: its tool-name aliases, the harness its workflow
// manual renders under, and whether it is a hosted lead's that runs without
// ws's plugin skills (wsagent.BackendRegistration.PlaybookCommands), so that
// text rendered for it names the ws server and playbook commands. The zero
// value is an ordinary connection.
type connectionDescriptor struct {
	aliases          *toolAliasTable
	manualHarness    string
	toolsAlwaysLoad  bool
	callFallback     bool
	directTools      []string
	playbookCommands bool
	// preferNativeSubagent marks a hosted lead whose backend registration
	// sets PreferNativeSubagent: text it executes itself resolves its live
	// delegation policy (nativeFirstTerminology or spawnOnlyTerminology).
	preferNativeSubagent bool
	resolveLeadSubagent  func(cfg wsconfig.Options, reader wsconfig.SessionReader, wsKey string) wsagent.LeadSubagentPolicy
	// leadRender marks the throwaway server of a daemon-side render for a
	// hosted lead (hostedRenderServer): it serves no connection, but renders
	// as the lead's own daemon-hosted connection would.
	leadRender bool
}

// connectionDescriptor reads the descriptor of the backend registration the
// connection's record names (wsagent.Record.Backend), through the runner
// that hosts it. A worker carries its own delegate key in its MCP environment;
// that identity selects spelling only, never the hosted-lead key rule. It is
// resolved once, retrying only while the record is not readable yet or the
// daemon is unavailable.
func (s *Server) connectionDescriptor() connectionDescriptor {
	d, _ := s.connectionDescriptorWithError()
	return d
}

func (s *Server) connectionDescriptorWithError() (connectionDescriptor, error) {
	s.descriptorMu.Lock()
	defer s.descriptorMu.Unlock()
	if s.descriptorResolved {
		return s.descriptor, nil
	}
	key := s.hostedSessionKey()
	worker := key == ""
	if worker {
		key = s.getenv(wsagent.EnvAgentSessionKey)
	}
	if key == "" {
		s.descriptorResolved = true
		return s.descriptor, nil
	}
	registrations := s.agentBackends()
	if len(registrations) == 0 {
		return s.descriptor, nil
	}
	rec, ok, err := s.callerRecord(key)
	if err != nil {
		return connectionDescriptor{}, err
	}
	if !ok {
		return connectionDescriptor{}, nil
	}
	if worker && rec.Lead {
		s.descriptorResolved = true
		return s.descriptor, nil
	}
	s.descriptorResolved = true
	reg, ok := registrations[0][rec.Backend]
	if !ok {
		return s.descriptor, nil
	}
	s.descriptor.manualHarness = reg.ManualHarness
	s.descriptor.toolsAlwaysLoad = reg.ToolsAlwaysLoad
	// Workers keep their ordinary loadout; fallback is a hosted lead surface.
	s.descriptor.callFallback = reg.CallFallback && !worker && rec.Lead
	if !worker && rec.Lead {
		s.descriptor.directTools = reg.DirectTools
	}
	// Only the lead runs without ws's skills; a worker's text is rendered
	// as before, whatever its profile keeps.
	s.descriptor.playbookCommands = reg.PlaybookCommands && rec.Lead
	s.descriptor.preferNativeSubagent = reg.PreferNativeSubagent && !worker && rec.Lead
	if s.descriptor.preferNativeSubagent {
		s.descriptor.resolveLeadSubagent = reg.ResolveLeadSubagent
	}
	catalog := readOnlyTools()
	names := make([]string, 0, len(catalog))
	for _, tool := range catalog {
		if name, _ := tool["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	table, err := buildToolAliasTable(reg.ToolNameScheme, names)
	if err != nil {
		// Dotted names still work for a host that takes them.
		if s.diag != nil {
			fmt.Fprintf(s.diag, "ws-mcp: tool aliases disabled for this connection: %v\n", err)
		}
	}
	s.descriptor.aliases = table
	return s.descriptor, nil
}

// playbookHarness is the harness a playbook render selects its overlay
// under: the connection's detected harness, else the one its backend
// registration declares for a hosted lead's manual.
func (s *Server) playbookHarness() string {
	if harness := s.currentHarness(); harness != "" {
		return harness
	}
	return s.connectionDescriptor().manualHarness
}

// leadSubagentPolicy resolves the caller's live LeadSubagentPolicy per render
// so config changes in project or global settings take effect on the next
// self-executed render without reconnecting.
func (s *Server) leadSubagentPolicy(descriptor connectionDescriptor, callerKey string) wsagent.LeadSubagentPolicy {
	if !descriptor.preferNativeSubagent {
		return wsagent.LeadSubagentPolicy{}
	}
	if descriptor.resolveLeadSubagent != nil {
		cfg := s.sessionConfigOptions(callerKey)
		adapter := sessionConfigAdapter{s: s.sessions}
		return descriptor.resolveLeadSubagent(cfg, adapter, callerKey)
	}
	return wsagent.LeadSubagentPolicy{
		Active:                true,
		PreferNativeSubagent:  true,
		AvoidSameHarnessSpawn: true,
	}
}
