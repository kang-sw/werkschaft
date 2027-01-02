package wsconfigservice

import "testing"

func TestTransferClassification(t *testing.T) {
	for key, category := range transferPortableKeys {
		gotCategory, disposition := TransferClassification(key)
		if gotCategory != category || disposition != "portable" {
			t.Errorf("%s = %s/%s, want %s/portable", key, gotCategory, disposition, category)
		}
	}
	for _, key := range []string{"preference.default", "preference.my-slot", "prompt.UserPreferenceSection", "prompt.FutureRegisteredPoint", "preference.*", "prompt.*"} {
		if category, disposition := TransferClassification(key); category != "prompts" || disposition != "portable" {
			t.Errorf("%s = %s/%s, want prompts/portable", key, category, disposition)
		}
	}
	for _, key := range []string{"review.rules.*", "review.rules.default_posture", "review.rules.high_risk", "review.rules.lenses", "review.rules.sage", "review.rules.sweep", "review.rules.custom-slot"} {
		if category, disposition := TransferClassification(key); category != "workflow" || disposition != "portable" {
			t.Errorf("%s = %s/%s, want workflow/portable", key, category, disposition)
		}
	}
	for _, key := range []string{"dashboard.enabled", "dashboard.mailbox_undelivered_minutes", "dashboard.voice_backend", "dashboard.voice_backend_order"} {
		if category, disposition := TransferClassification(key); category != "adapters" || disposition != "skip" {
			t.Errorf("%s = %s/%s, want explicit skip", key, category, disposition)
		}
	}
	for _, key := range []string{"unknown", "claude.future_toggle", "agy.future_toggle", "dashboard.future_toggle", "agent.future_toggle", "prompt.", "preference.", "preference.Bad", "preference.a.b", "preference._bad", "review.rules.", "review.rules.Bad", "review.rules.a.b", "review.rules._bad"} {
		if category, disposition := TransferClassification(key); category != "" || disposition != "skip" {
			t.Errorf("%s = %s/%s, want unknown skip", key, category, disposition)
		}
	}
}

func TestTransferClassificationHardExclusionsOverrideFamilies(t *testing.T) {
	for _, key := range []string{
		"computer_use.gotto_hando_path", "computer_use.gotto_hando_mirror_url", "code_index.grammar_mirror_url", "code_index.grammar_local_dir",
		"agent.werk_endpoints", "agent.git_search_roots", "worktree_pool", "dashboard.port", "dashboard.lan_enabled", "dashboard.dev_source_swap_enabled", "dashboard.onboarding_completed", "dashboard.lang_seeded",
		"dashboard.voice_openrouter_shared_key", "dashboard.companion_sources", "dashboard.companion_soul_dir", "dashboard.ext_mail_archive_db_path", "agent.profile.custom", "worktree.profile.custom",
		"agent.profile.*", "worktree.profile.*", "dashboard.extension_sources", "future.api_key", "future.accessKey", "future.private_key", "future.secret",
		"future.password", "future.authorization", "future.credential_slots", "claude.future_token", "future.endpoint_definitions", "future.path", "future.paths", "future.source",
		"preference.api_key", "preference.password", "preference.auth-token", "preference.sources", "preference.local_path", "prompt.UserSecret", "prompt.Source", "prompt.local_dir",
		"review.rules.api_key", "review.rules.secret", "review.rules.local_path",
		"prompt.UserSource", "prompt.LocalDirectory", "dashboard.extensionSources",
	} {
		if _, disposition := TransferClassification(key); disposition != "excluded" {
			t.Errorf("%s = %s, want excluded", key, disposition)
		}
	}
}
