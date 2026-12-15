package wsagent

// MCP compatibility identifiers are kept apart from the common-code scanner.
func mcpHarnessNameSites(compactKeys, detect string) []nameSite {
	return []nameSite{
		site("internal/mcp/server_fs_image.go", "BackendPi", 1, classExternal, "retired Pi bridge client identity keeps the Anthropic image cap", "TestFSImageCaps"),
		site("internal/mcp/lead_delegation_gate.go", "CLAUDE.md", 1, classExternal, "workflow instruction filename the lead delegation gate keeps directly readable", "TestLeadDelegationAllowlist"),
		site("internal/mcp/dashboard_agent_relations.go", "pi:", 1, classPersisted, "the hosted row id prefix retained in snapshots from older daemons", "TestDashboardAgentBadgeProjection"),
		site("internal/mcp/compaction.go", "claude.compaction_advisory_enabled", 1, classPersisted, "config keys a user's config may hold", compactKeys),
		site("internal/mcp/compaction.go", "claude.compaction_advisory_percent", 1, classPersisted, "config keys a user's config may hold", compactKeys),
		site("internal/mcp/compaction.go", "pi.compaction_advisory_percent", 1, classPersisted, "config keys a user's config may hold", compactKeys),
		site("internal/mcp/compaction.go", "pi.compaction_hard_percent", 1, classPersisted, "config keys a user's config may hold", compactKeys),
		site("internal/mcp/dashboard_settings_config.go", "claude.status_band_enabled", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.model_wait_timeout_seconds", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.model_wait_retries", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.stall_log_check", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.http2_frame_trace", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.prefer_native_subagent", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.avoid_agy_subagent", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "agy.acp_multiplexer", 1, classPersisted, "persisted config keys the settings page routes by group", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/dashboard_settings_config.go", "claude.", 1, classPersisted, "the harness-bucketed config key prefix the settings page groups by", "TestDashboardAdapterReadLimitsKeepHarnessKeyScopes"),
		site("internal/mcp/server_dispatch.go", "pi.list", 1, classExternal, "hidden legacy Pi history read tool name", "TestRetiredPiListUsesCallerOwnership"),
		site("internal/mcp/server_dispatch.go", "pi.transcript", 1, classExternal, "hidden legacy Pi history read tool name", "TestRetiredPiTranscriptUsesCallerOwnership"),
		site("internal/mcp/server_harness.go", "x-codex-turn-metadata", 2, classExternal, "Codex's own request metadata key and its raw marker", detect),
		site("internal/mcp/server_harness.go", "codex", 3, classExternal, "historical raw initialize substring and its precedence over claude", detect),
		site("internal/mcp/server_harness.go", "claude", 2, classExternal, "historical raw initialize substring", detect),
		site("internal/mcp/server_inventory.go", "antigravity/alwaysLoad", 1, classExternal, "the _meta key Antigravity's client reads to always load a tool", "TestHostedAgyToolsAlwaysLoad"),
	}
}
