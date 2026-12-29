package mcp

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// ClaudeNativeAutoAllowedTools uses the same trusted options as the lead's
// connection. Host rules only pre-approve visible tools; they grant no authority.
func ClaudeNativeAutoAllowedTools(opts ServerOptions, reg wsagent.BackendRegistration, key string) ([]string, error) {
	s := NewServerWithOptions(opts)
	defer s.Close()
	var names []string
	for _, tool := range readOnlyTools() {
		names = append(names, tool["name"].(string))
	}
	aliases, err := buildToolAliasTable(reg.ToolNameScheme, names)
	if err != nil {
		return nil, err
	}
	s.descriptor = connectionDescriptor{
		aliases: aliases, manualHarness: reg.ManualHarness, callFallback: reg.CallFallback,
		directTools: reg.DirectTools, playbookCommands: reg.PlaybookCommands,
	}
	s.descriptorResolved = true
	entry, found := s.lookupSession(key)
	if !found {
		return nil, fmt.Errorf("native auto allowlist requires a known session")
	}
	listed := s.callDiscoveryTools(key, entry, true)
	// Code mode exposes only Tier 0 directly. Ordinary tools stay fast inside
	// do, whose dispatch separately refuses protected exec operations.
	if projection, enforce := s.prepareListingFor(key, entry, true); enforce {
		listed = projection.direct
	} else if s.codeModeEnabledForKey(key) && !s.codeModeBypassEntry(entry) {
		listed = s.filterCodeModeTier0(s.descriptor, listed)
	} else if reg.DirectTools != nil {
		listed = slices.DeleteFunc(listed, func(tool map[string]any) bool {
			return !s.isDirectTool(s.descriptor, aliases.canonical(tool["name"].(string)))
		})
	}
	var allowed []string
	for _, tool := range listed {
		alias := tool["name"].(string)
		if wsagent.IsNativeAutoIndirectBlockedExec(aliases.canonical(alias)) {
			continue
		}
		// Claude's CLI uses mcp__<server>__<sanitized-tool>, including when
		// the MCP connection itself supports dotted names.
		allowed = append(allowed, "mcp__"+claudeRuleName(wsagent.ReservedMCPServer)+"__"+claudeRuleName(alias))
	}
	slices.Sort(allowed)
	return slices.Compact(allowed), nil
}

var claudeRuleUnsafe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func claudeRuleName(name string) string { return claudeRuleUnsafe.ReplaceAllString(name, "_") }

// canonicalInnerToolName accepts advertised aliases and the namespace spellings
// used by discovery without making underscore collisions ambiguous.
func (s *Server) canonicalInnerToolName(name string) string {
	name = strings.TrimSpace(name)
	for _, prefix := range []string{
		"mcp__" + wsagent.ReservedMCPServer + "__", "mcp__" + s.runtimeNamespace() + "__",
		s.runtimeNamespace() + "/", s.runtimeNamespace() + ".", s.runtimeNamespace() + ":",
		"ws/", "ws.", "ws:",
	} {
		name = strings.TrimPrefix(name, prefix)
	}
	name = s.connectionDescriptor().aliases.canonical(name)
	if _, ok := readOnlyTool(name); ok {
		return name
	}
	var matched string
	for _, tool := range readOnlyTools() {
		canonical := tool["name"].(string)
		if strings.ReplaceAll(canonical, ".", "_") == name {
			if matched != "" && matched != canonical {
				return name
			}
			matched = canonical
		}
	}
	if matched != "" {
		return matched
	}
	return name
}

// nativeAutoIndirectRefusal is shared by preDispatchCheck and runtime dispatch.
// The connection callback alone selects strategy; inner session_key is irrelevant.
func (s *Server) nativeAutoIndirectRefusal(canonical string) string {
	if !s.isNativeAuto() || !wsagent.IsNativeAutoIndirectBlockedExec(canonical) {
		return ""
	}
	direct := "mcp__" + wsagent.ReservedMCPServer + "__" + strings.ReplaceAll(canonical, ".", "_")
	if canonical == "exec.spawn" {
		direct = "mcp__" + wsagent.ReservedMCPServer + "__exec_shell or mcp__" + wsagent.ReservedMCPServer + "__exec_run"
	}
	return canonical + " requires native auto classification; invoke " + direct + " as a direct top-level MCP tool call, outside ws/call and ws/do."
}
