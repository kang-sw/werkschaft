package wsconfigservice

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// transferPortableKeys is deliberately explicit. A registry or manifest addition
// needs its own portability decision rather than inheriting a namespace grant.
var transferPortableKeys = map[string]string{
	"git.commit_provenance":                       "workflow",
	"review.watermark_mode":                       "workflow",
	"review.watermark_merges":                     "workflow",
	"review.watermark_lines":                      "workflow",
	"workflow.lang":                               "workflow",
	"workflow.profile":                            "workflow",
	"workflow.mode":                               "workflow",
	"workflow.prefer_subagent":                    "workflow",
	"workflow.prefer_diagram":                     "workflow",
	"workflow.whiteboard_enabled":                 "workflow",
	"workflow.whiteboard_log_emoji":               "workflow",
	"workflow.tracker_enabled":                    "workflow",
	"hosted.plugin_package":                       "workflow",
	"hosted.lead_idle_timeout_seconds":            "workflow",
	"bootstrap_alarm":                             "workflow",
	"sage_review":                                 "workflow",
	"sage_review_design":                          "workflow",
	"ticket_review_auto_ack":                      "workflow",
	"review_phase":                                "workflow",
	"agents.tier":                                 "fixed_tiers",
	"agents.model_aliases":                        "fixed_tiers",
	"agent.reject_bare_spawn_tier":                "tier_routing",
	"agent.tier_routing_expose":                   "tier_routing",
	"agent.tier_routing_guidance":                 "tier_routing",
	"agent.tier_routing_dynamic":                  "tier_routing",
	"agent.tier_routing_dynamic_classifier":       "tier_routing",
	"agent.tier_routing_badges":                   "tier_routing",
	"agent.tier_routing_tier_badges":              "tier_routing",
	"agent.tier_routing":                          "tier_routing",
	"agent.tier_aliases":                          "tier_routing",
	"prepare.mode":                                "agents",
	"prepare.timeout_sec":                         "agents",
	"agent.child_waiting_days":                    "agents",
	"agent.tiny":                                  "agents",
	"agent.user_message_pre_router":               "agents",
	"agent.keep_awake_during_turns":               "agents",
	"agent.quota_continuation":                    "agents",
	"mcp.code_mode":                               "agents",
	"exec.native_tool_removal":                    "agents",
	"exec.race_group_max_siblings":                "agents",
	"fs.native_tool_removal":                      "agents",
	"fs.pipe.enabled":                             "agents",
	"fs.read_confinement":                         "agents",
	"agent.worker_supervisor":                     "agents",
	"agent.worker_supervisor_cooldown_minutes":    "agents",
	"agent.worker_supervisor_alert_cap":           "agents",
	"agent.werk_web_research":                     "agents",
	"agent.werk_web_research_max_uses":            "agents",
	"agent.werk_web_research_sync_window_seconds": "agents",
	"agent.werk_web_search":                       "agents",
	"agent.werk_web_search_max_uses":              "agents",
	"agent.werk_web_search_max_results":           "agents",
	"agent.werk_web_search_engine":                "agents",
	"agent.werk_web_search_siwc":                  "agents",
	"code_index.enabled":                          "agents",
	"compaction.lead_mode":                        "compaction",
	"compaction.summary_mode":                     "compaction",
	"compaction.worker_mode":                      "compaction",
	"compaction.lead_advisory":                    "compaction",
	"compaction.lead_hard":                        "compaction",
	"compaction.worker_advisory":                  "compaction",
	"compaction.native_fallback_percent":          "compaction",
	"compaction.idle_nudge_tokens":                "compaction",
	"compaction.idle_nudge_seconds":               "compaction",
	"compaction.worker_hard":                      "compaction",
	"worktree.nudge_stale_days":                   "compaction",
	"worktree.nudge_preserved_gb":                 "compaction",
	"git.merge_size_soft_bytes":                   "compaction",
	"git.merge_size_hard_bytes":                   "compaction",
	"git.merge_size_extensions":                   "compaction",
	"git.merge_size_soft_lines":                   "compaction",
	"git.merge_size_hard_lines":                   "compaction",
	"claude.compaction_advisory_enabled":          "adapters",
	"claude.compaction_advisory_percent":          "adapters",
	"claude.manual_injection_enabled":             "adapters",
	"claude.mailbox_drain":                        "adapters",
	"claude.display_summary_enabled":              "adapters",
	"claude.status_band_enabled":                  "adapters",
	"claude.dashboard_enabled":                    "adapters",
	"claude.display_summary_model":                "adapters",
	"claude.display_summary_style":                "adapters",
	"claude.display_summary_context_tokens":       "adapters",
	"claude.mcp_watchdog_enabled":                 "adapters",
	"claude.mcp_watchdog_interval_minutes":        "adapters",
	"claude.exec_cutover_enabled":                 "adapters",
	"agy.model_wait_timeout_seconds":              "adapters",
	"agy.model_wait_retries":                      "adapters",
	"agy.stall_log_check":                         "adapters",
	"agy.http2_frame_trace":                       "adapters",
	"agy.prefer_native_subagent":                  "adapters",
	"agy.avoid_agy_subagent":                      "adapters",
	"agy.acp_multiplexer":                         "adapters",
	"codex.app_server_multiplexer":                "adapters",
	"dashboard.audit_session_cap_mib":             "adapters",
	"dashboard.audit_total_cap_mib":               "adapters",
	"dashboard.audit_raw_cap_mib":                 "adapters",
	"dashboard.audit_body_cap_kib":                "adapters",
	"dashboard.session_retention_days":            "adapters",
	"dashboard.audit_retention_days":              "adapters",
	"dashboard.voice_model":                       "adapters",
	"dashboard.voice_openrouter_model":            "adapters",
	"dashboard.voice_language":                    "adapters",
	"dashboard.voice_ptt_duck_volume_percent":     "adapters",
	"dashboard.voice_silence_chunking":            "adapters",
	"dashboard.voice_silence_threshold_ms":        "adapters",
	"dashboard.companion_level":                   "companion",
	"dashboard.companion_enabled":                 "companion",
	"dashboard.companion_mode":                    "companion",
	"dashboard.companion_director":                "companion",
	"dashboard.companion_stage_scene_tod":         "companion",
	"dashboard.companion_stage_scene_quality":     "companion",
	"dashboard.companion_stage_scene":             "companion",
	"dashboard.companion_window_mode":             "companion",
	"dashboard.companion_messenger_theme":         "companion",
	"dashboard.companion_stage_scene_view":        "companion",
	"dashboard.companion_pack":                    "companion",
	"dashboard.companion_preset":                  "companion",
	"dashboard.companion_outfit":                  "companion",
	"dashboard.companion_hair":                    "companion",
	"dashboard.companion_eyes":                    "companion",
	"dashboard.companion_attachments":             "companion",
	"dashboard.companion_palette":                 "companion",
	"dashboard.companion_agent_cooldown_seconds":  "companion",
	"dashboard.companion_agent_hourly_cap":        "companion",
	"dashboard.companion_soul":                    "companion",
	"dashboard.companion_body_tier":               "companion",
	"dashboard.companion_work_binding":            "companion",
	"dashboard.companion_work_tier":               "companion",
}

// TransferClassification reports policy only; the caller still validates the
// registered key, scope, selectors and every nested value before using a record.
// Unknown keys fail closed. Hard exclusions take precedence over prompt families.
func TransferClassification(key string) (category, disposition string) {
	if transferExcludedKey(key) {
		return "", "excluded"
	}
	if strings.HasPrefix(key, wsconfig.HarnessInstructionsPrefix) && wsconfig.ValidHarnessInstructionsName(strings.TrimPrefix(key, wsconfig.HarnessInstructionsPrefix)) {
		return "prompts", "portable"
	}
	if category, ok := transferPortableKeys[key]; ok {
		return category, "portable"
	}
	switch key {
	case "dashboard.enabled":
		return "adapters", "skip"
	case "dashboard.harness_update_check_enabled":
		return "adapters", "skip"
	case "dashboard.mailbox_undelivered_minutes":
		return "adapters", "skip"
	case "dashboard.voice_backend":
		return "adapters", "skip"
	case "dashboard.voice_backend_order":
		return "adapters", "skip"
	case wsconfig.HarnessInstructionsPrefix + "*", "preference.*", "prompt.*":
		return "prompts", "portable"
	case wsconfig.ReviewRulePrefix + "*":
		return "workflow", "portable"
	}
	if wsconfig.ValidReviewRuleKey(key) {
		return "workflow", "portable"
	}
	if wsconfig.ValidPreferenceKey(key) || strings.HasPrefix(key, "prompt.") && transferToken(key) && len(key) > len("prompt.") {
		return "prompts", "portable"
	}
	return "", "skip"
}

func transferExcludedKey(key string) bool {
	switch key {
	case "dashboard.harness_binary_claude", "dashboard.harness_binary_codex", "dashboard.harness_binary_agy":
		// Executable selection belongs to this machine.
		return true
	case "dashboard.weather_enabled", "dashboard.weather_location_mode", "dashboard.weather_city", "dashboard.weather_coords", "dashboard.weather_provider":
		return true
	}
	switch key {
	case "computer_use.gotto_hando_path", "computer_use.gotto_hando_mirror_url":
		// Executable selection and corporate mirrors belong to this machine.
		return true
	case "code_index.grammar_mirror_url", "code_index.grammar_local_dir":
		// Grammar mirrors and local blob directories belong to this machine.
		return true
	case "exec.lock_profiles", "exec.lock_profile_disk_guards", "exec.lock_sync_excludes":
		// SSH destinations and workspace paths belong to this machine.
		return true
	case "agent.werk_endpoints":
		return true
	case "agent.git_search_roots":
		return true
	case "agent.disabled_harnesses":
		// Which harnesses this machine has and disables stays local.
		return true
	case "worktree_pool":
		return true
	case "dashboard.port":
		return true
	case "dashboard.lan_enabled":
		return true
	case "dashboard.dev_source_swap_enabled":
		// The opt-in lets this machine's daemon serve a source tree as code on
		// the dashboard origin; it never travels with a transfer.
		return true
	case "dashboard.lang_seeded":
		return true
	case "dashboard.onboarding_completed":
		return true
	case "dashboard.voice_openrouter_shared_key":
		return true
	case "dashboard.companion_sources":
		return true
	case "dashboard.extension_sources":
		return true
	case "dashboard.companion_soul_dir":
		return true
	case "dashboard.ext_mail_archive_db_path":
		return true
	}
	if strings.HasPrefix(key, "agent.profile.") || strings.HasPrefix(key, "worktree.profile.") {
		return true
	}
	normalized := normalizeCredentialKey(key)
	for _, marker := range []string{"apikey", "accesskey", "privatekey", "secret", "password", "authorization", "credential", "endpoint"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	// The existing context-token budget is a count, not an authentication token.
	if key != "claude.display_summary_context_tokens" && key != "compaction.idle_nudge_tokens" && strings.Contains(normalized, "token") {
		return true
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(key), func(r rune) bool { return r == '.' || r == '_' || r == '-' }) {
		switch part {
		case "path", "paths", "dir", "directory", "directories", "root", "roots", "source", "sources":
			return true
		}
	}
	for _, suffix := range []string{"path", "paths", "dir", "directory", "directories", "root", "roots", "source", "sources"} {
		if strings.HasSuffix(normalized, suffix) {
			return true
		}
	}
	return false
}
