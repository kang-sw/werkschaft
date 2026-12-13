package wsi18n

import (
	"strings"
	"testing"
)

func TestSquadLeaderI18nContracts(t *testing.T) {
	wantLocales := []string{"de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"}
	langs := Languages()
	if len(langs) != len(wantLocales) {
		t.Fatalf("Languages() count = %d, want %d (%v)", len(langs), len(wantLocales), wantLocales)
	}
	gotCodes := make(map[string]bool, len(langs))
	for _, l := range langs {
		gotCodes[l.Code] = true
	}
	for _, code := range wantLocales {
		if !gotCodes[code] {
			t.Fatalf("missing required locale %q", code)
		}
	}

	requiredKeys := []string{
		"rail.squad.leader",
		"rail.squad.leader.title",
		"js.rail.menu.promote_squad_leader",
		"js.rail.menu.squad_leader",
		"js.rail.layout.stars",
		// Retain legacy translations for mixed-version consumers. The rail
		// script contracts verify that retired favorite controls stay absent.
		"js.rail.menu.star",
		"js.rail.menu.unstar",
		"js.rail.starred",
	}

	// Exact locked shortcut wording.
	if got := T("en", "js.rail.menu.promote_squad_leader"); got != "Promote to Squad Leader" {
		t.Errorf("en js.rail.menu.promote_squad_leader = %q, want %q", got, "Promote to Squad Leader")
	}
	if got := T("ko", "js.rail.menu.promote_squad_leader"); got != "분대장으로 올리기" {
		t.Errorf("ko js.rail.menu.promote_squad_leader = %q, want %q", got, "분대장으로 올리기")
	}
	if got := T("en", "js.rail.menu.squad_leader"); got != "Squad Leader" {
		t.Errorf("en js.rail.menu.squad_leader = %q, want %q", got, "Squad Leader")
	}
	if got := T("ko", "js.rail.menu.squad_leader"); got != "분대장" {
		t.Errorf("ko js.rail.menu.squad_leader = %q, want %q", got, "분대장")
	}

	// Parity, placeholder match (none expected), safety, and downstream neutrality across all 11 locales.
	forbiddenSubstrings := []string{"<", ">", "devenv", "261212", "ai-docs", "agents-plugin"}
	for _, code := range wantLocales {
		tbl := Table(code)
		for _, k := range requiredKeys {
			v, ok := tbl[k]
			if !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s: missing or empty key %q", code, k)
				continue
			}
			if strings.Contains(v, "{0}") {
				t.Errorf("%s: unexpected placeholder in %q: %q", code, k, v)
			}
			low := strings.ToLower(v)
			for _, bad := range forbiddenSubstrings {
				if strings.Contains(low, bad) {
					t.Errorf("%s: key %q contains forbidden substring %q: %q", code, k, bad, v)
				}
			}
		}
	}
}
