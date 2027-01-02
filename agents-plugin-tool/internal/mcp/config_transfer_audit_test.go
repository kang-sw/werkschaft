package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// This independent inventory pins every reviewed key, including exclusions and
// intentional skips. New registry/catalog/manifest keys fail until reviewed even
// if a runtime credential guard would already exclude them.
func TestTransferPortabilityInventoryAudit(t *testing.T) {
	t.Parallel()

	expected := map[string]string{
		"exec.lock_sync_excludes":         "/excluded",
		"exec.lock_profile_disk_guards":   "/excluded",
		"exec.lock_profiles":              "/excluded",
		"dashboard.harness_binary_claude": "/excluded",
		"dashboard.harness_binary_codex":  "/excluded",
		"dashboard.harness_binary_agy":    "/excluded",

		"computer_use.gotto_hando_path":       "/excluded",
		"computer_use.gotto_hando_mirror_url": "/excluded",
		"code_index.enabled":                  "agents/portable",
		"code_index.grammar_mirror_url":       "/excluded",
		"code_index.grammar_local_dir":        "/excluded",
		"dashboard.weather_enabled":           "/excluded",
		"dashboard.weather_location_mode":     "/excluded",
		"dashboard.weather_city":              "/excluded",
		"dashboard.weather_coords":            "/excluded",
		"dashboard.weather_provider":          "/excluded",

		"review.watermark_mode":                       "workflow/portable",
		"review.watermark_merges":                     "workflow/portable",
		"review.watermark_lines":                      "workflow/portable",
		"review.rules.*":                              "workflow/portable",
		"agent.werk_endpoints":                        "/excluded",
		"workflow.lang":                               "workflow/portable",
		"workflow.profile":                            "workflow/portable",
		"workflow.mode":                               "workflow/portable",
		"workflow.prefer_subagent":                    "workflow/portable",
		"workflow.whiteboard_log_emoji":               "workflow/portable",
		"workflow.prefer_diagram":                     "workflow/portable",
		"workflow.whiteboard_enabled":                 "workflow/portable",
		"workflow.tracker_enabled":                    "workflow/portable",
		"hosted.plugin_package":                       "workflow/portable",
		"hosted.lead_idle_timeout_seconds":            "workflow/portable",
		"bootstrap_alarm":                             "workflow/portable",
		"sage_review":                                 "workflow/portable",
		"sage_review_design":                          "workflow/portable",
		"ticket_review_auto_ack":                      "workflow/portable",
		"review_phase":                                "workflow/portable",
		"agents.tier":                                 "fixed_tiers/portable",
		"agent.reject_bare_spawn_tier":                "tier_routing/portable",
		"agent.tier_routing_expose":                   "tier_routing/portable",
		"agent.tier_routing_guidance":                 "tier_routing/portable",
		"agent.tier_routing_dynamic":                  "tier_routing/portable",
		"agent.tier_routing_dynamic_classifier":       "tier_routing/portable",
		"agent.tier_routing_badges":                   "tier_routing/portable",
		"agent.tier_routing_tier_badges":              "tier_routing/portable",
		"agent.tier_routing":                          "tier_routing/portable",
		"agent.tier_aliases":                          "tier_routing/portable",
		"agent.child_waiting_days":                    "agents/portable",
		"prepare.mode":                                "agents/portable",
		"prepare.timeout_sec":                         "agents/portable",
		"agent.tiny":                                  "agents/portable",
		"agent.user_message_pre_router":               "agents/portable",
		"agent.keep_awake_during_turns":               "agents/portable",
		"agent.quota_continuation":                    "agents/portable",
		"agent.git_search_roots":                      "/excluded",
		"agent.disabled_harnesses":                    "/excluded",
		"mcp.code_mode":                               "agents/portable",
		"exec.native_tool_removal":                    "agents/portable",
		"exec.race_group_max_siblings":                "agents/portable",
		"fs.native_tool_removal":                      "agents/portable",
		"fs.pipe.enabled":                             "agents/portable",
		"fs.read_confinement":                         "agents/portable",
		"agent.worker_supervisor":                     "agents/portable",
		"agent.worker_supervisor_cooldown_minutes":    "agents/portable",
		"agent.worker_supervisor_alert_cap":           "agents/portable",
		"agent.werk_web_research":                     "agents/portable",
		"agent.werk_web_research_max_uses":            "agents/portable",
		"agent.werk_web_research_sync_window_seconds": "agents/portable",
		"agent.werk_web_search":                       "agents/portable",
		"agent.werk_web_search_max_uses":              "agents/portable",
		"agent.werk_web_search_max_results":           "agents/portable",
		"agent.werk_web_search_engine":                "agents/portable",
		"agent.werk_web_search_siwc":                  "agents/portable",
		"compaction.lead_mode":                        "compaction/portable",
		"compaction.summary_mode":                     "compaction/portable",
		"compaction.worker_mode":                      "compaction/portable",
		"compaction.lead_advisory":                    "compaction/portable",
		"compaction.lead_hard":                        "compaction/portable",
		"compaction.worker_advisory":                  "compaction/portable",
		"compaction.native_fallback_percent":          "compaction/portable",
		"compaction.idle_nudge_tokens":                "compaction/portable",
		"compaction.idle_nudge_seconds":               "compaction/portable",
		"compaction.worker_hard":                      "compaction/portable",
		"worktree.nudge_stale_days":                   "compaction/portable",
		"worktree.nudge_preserved_gb":                 "compaction/portable",
		"worktree_pool":                               "/excluded",
		"git.commit_provenance":                       "workflow/portable",
		"git.merge_size_soft_bytes":                   "compaction/portable",
		"git.merge_size_hard_bytes":                   "compaction/portable",
		"git.merge_size_extensions":                   "compaction/portable",
		"git.merge_size_soft_lines":                   "compaction/portable",
		"git.merge_size_hard_lines":                   "compaction/portable",
		"claude.compaction_advisory_enabled":          "adapters/portable",
		"claude.compaction_advisory_percent":          "adapters/portable",
		"claude.manual_injection_enabled":             "adapters/portable",
		"claude.mailbox_drain":                        "adapters/portable",
		"claude.display_summary_enabled":              "adapters/portable",
		"claude.status_band_enabled":                  "adapters/portable",
		"claude.dashboard_enabled":                    "adapters/portable",
		"claude.display_summary_model":                "adapters/portable",
		"claude.display_summary_style":                "adapters/portable",
		"claude.display_summary_context_tokens":       "adapters/portable",
		"claude.mcp_watchdog_enabled":                 "adapters/portable",
		"claude.mcp_watchdog_interval_minutes":        "adapters/portable",
		"claude.exec_cutover_enabled":                 "adapters/portable",
		"agy.model_wait_timeout_seconds":              "adapters/portable",
		"agy.model_wait_retries":                      "adapters/portable",
		"agy.stall_log_check":                         "adapters/portable",
		"agy.http2_frame_trace":                       "adapters/portable",
		"agy.prefer_native_subagent":                  "adapters/portable",
		"agy.avoid_agy_subagent":                      "adapters/portable",
		"agy.acp_multiplexer":                         "adapters/portable",
		"codex.app_server_multiplexer":                "adapters/portable",
		"dashboard.enabled":                           "adapters/skip",
		"dashboard.port":                              "/excluded",
		"dashboard.lan_enabled":                       "/excluded",
		"dashboard.dev_source_swap_enabled":           "/excluded",
		"dashboard.harness_update_check_enabled":      "adapters/skip",
		"dashboard.mailbox_undelivered_minutes":       "adapters/skip",
		"dashboard.audit_session_cap_mib":             "adapters/portable",
		"dashboard.audit_total_cap_mib":               "adapters/portable",
		"dashboard.audit_raw_cap_mib":                 "adapters/portable",
		"dashboard.audit_body_cap_kib":                "adapters/portable",
		"dashboard.session_retention_days":            "adapters/portable",
		"dashboard.audit_retention_days":              "adapters/portable",
		"dashboard.lang_seeded":                       "/excluded",
		"dashboard.onboarding_completed":              "/excluded",
		"dashboard.voice_backend":                     "adapters/skip",
		"dashboard.voice_backend_order":               "adapters/skip",
		"dashboard.voice_openrouter_shared_key":       "/excluded",
		"dashboard.voice_model":                       "adapters/portable",
		"dashboard.voice_openrouter_model":            "adapters/portable",
		"dashboard.voice_language":                    "adapters/portable",
		"dashboard.voice_ptt_duck_volume_percent":     "adapters/portable",
		"dashboard.voice_silence_chunking":            "adapters/portable",
		"dashboard.voice_silence_threshold_ms":        "adapters/portable",
		"dashboard.companion_level":                   "companion/portable",
		"dashboard.companion_enabled":                 "companion/portable",
		"dashboard.companion_mode":                    "companion/portable",
		"dashboard.companion_director":                "companion/portable",
		"dashboard.companion_window_mode":             "companion/portable",
		"dashboard.companion_messenger_theme":         "companion/portable",
		"dashboard.companion_stage_scene_view":        "companion/portable",
		"dashboard.companion_stage_scene":             "companion/portable",
		"dashboard.companion_stage_scene_tod":         "companion/portable",
		"dashboard.companion_stage_scene_quality":     "companion/portable",
		"dashboard.companion_pack":                    "companion/portable",
		"dashboard.companion_preset":                  "companion/portable",
		"dashboard.companion_outfit":                  "companion/portable",
		"dashboard.companion_hair":                    "companion/portable",
		"dashboard.companion_eyes":                    "companion/portable",
		"dashboard.companion_attachments":             "companion/portable",
		"dashboard.companion_palette":                 "companion/portable",
		"dashboard.companion_agent_cooldown_seconds":  "companion/portable",
		"dashboard.companion_agent_hourly_cap":        "companion/portable",
		"dashboard.companion_sources":                 "/excluded",
		"dashboard.extension_sources":                 "/excluded",
		"dashboard.ext_mail_archive_db_path":          "/excluded",
		"dashboard.companion_soul":                    "companion/portable",
		"dashboard.companion_soul_dir":                "/excluded",
		"dashboard.companion_body_tier":               "companion/portable",
		"dashboard.companion_work_binding":            "companion/portable",
		"dashboard.companion_work_tier":               "companion/portable",
		"worktree.profile.*":                          "/excluded",
		"agent.profile.*":                             "/excluded",
		"preference.*":                                "prompts/portable",
		"prompt.*":                                    "prompts/portable",
		"agent.harness_instructions.*":                "prompts/portable",
		"agents.model_aliases":                        "fixed_tiers/portable",
	}
	observed := map[string]bool{}
	check := func(source, key string) {
		t.Helper()
		observed[key] = true
		want, ok := expected[key]
		if !ok {
			t.Errorf("%s: unclassified transfer key %q; add an explicit portability decision", source, key)
			return
		}
		category, disposition := wsconfigservice.TransferClassification(key)
		if got := category + "/" + disposition; got != want {
			t.Errorf("%s: %s = %s, want %s", source, key, got, want)
		}
	}
	for _, entry := range configRegistry {
		check("registry", entry.Key)
	}
	for _, keys := range [][]declaredConfigKey{{worktreeNudgeStaleDaysKey, worktreeNudgePreservedGBKey}, gitMergeSizeKeys, reviewWatermarkKeys, werkWebSearchKeys, werkWebResearchKeys, workerSupervisorKeys} {
		for _, key := range keys {
			check("scalar registry", key.Key)
		}
	}
	pkg := os.DirFS("../../../agents-plugin-wsflow")
	rsrc := os.DirFS("../../../agents-plugin-wsflow/rsrc")
	catalog, err := dashboardConfigCatalog(pkg, rsrc)
	if err != nil {
		t.Fatal(err)
	}
	points, err := scanOverridePoints(rsrc)
	if err != nil {
		t.Fatal(err)
	}
	generated := map[string]bool{}
	if len(points) == 0 {
		t.Fatal("no generated prompt registrations audited")
	}
	for _, point := range points {
		key := promptKnobEntry(point.PointId).Key
		generated[key] = true
		expected[key] = "prompts/portable"
		check("generated prompt registry", key)
	}
	for _, key := range catalog.Keys() {
		if strings.HasPrefix(key, "prompt.") && !generated[key] {
			t.Errorf("catalog prompt %q has no generated registration", key)
		}
		check("server catalog", key)
	}
	raw, err := os.ReadFile("../wsdashboard/assets/dashboard-settings-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Key string }
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		check("UI catalog", row.Key)
	}
	for _, name := range []string{"config-manifest.json", "agy-config-manifest.json", "dashboard-config-manifest.json"} {
		raw, err := os.ReadFile("../../../agents-plugin-wsflow/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct{ Keys []struct{ Key string } }
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		if len(manifest.Keys) == 0 {
			t.Fatalf("%s: empty key inventory", name)
		}
		for _, key := range manifest.Keys {
			check(name, key.Key)
		}
	}
	check("raw config", "agents.model_aliases")
	for key := range expected {
		if !observed[key] {
			t.Errorf("reviewed key %s is absent from all live inventories", key)
		}
	}
}
