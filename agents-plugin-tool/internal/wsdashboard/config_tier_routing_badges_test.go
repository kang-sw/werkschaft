package wsdashboard

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestSettingsTierRoutingBadgesAtomicSave(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	opts := d.config.Options
	root := settingsTestWorkspace(t, d)
	opts.ProjectRoot = root
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	old := json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"m"}}}`)
	badge := json.RawMessage(`{"old":{"text":"AB","color":"#123456"}}`)
	load := func() wsconfig.Config {
		t.Helper()
		cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	seed := func() {
		t.Helper()
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, old, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingBadges, badge, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	send := func(action, body string, want int) string {
		t.Helper()
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, "http://127.0.0.1:43210")
		if got.Code != want {
			t.Fatalf("%s = %d %s want %d", body, got.Code, got.Body.String(), want)
		}
		return got.Body.String()
	}
	save := func(extra string) string {
		return `{"scope":"global","key":"agent.tier_routing","value":` + string(old) + `,"revision":"` + wsconfig.TierRoutingRevision(load()) + `"` + extra + `}`
	}
	seed()
	// Replacement badges use post-rename slugs and win after the rename sync.
	send("set", save(`,"bundle_rename":{"from":"old","to":"new"},"badges":{"new":{"text":"N2","color":"#abcdef"}}`), 200)
	cfg := load()
	if !strings.Contains(string(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting]), `"new"`) || len(wsconfig.ReadTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])) != 1 || wsconfig.ReadTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])["new"].Text != "N2" {
		t.Fatalf("combined save=%+v", cfg)
	}
	seed()
	send("set", save(`,"bundle_rename":{"from":"old","to":"new"}`), 200)
	if got := wsconfig.ReadTierRoutingBadges(load().StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges]); got["new"].Text != "AB" || len(got) != 1 {
		t.Fatal(got)
	}
	seed()
	for _, extra := range []string{
		`,"badges":[]`, `,"badges":null`, `,"badges":{"old":{"text":"!","color":"#ffffff"}}`, `,"badges":{"old":{"text":"OK","color":"#fff"}}`,
		`,"badges":{"missing":{"text":"OK","color":"#ffffff"}}`, `,"bundle_rename":{"from":"old","to":"new"},"badges":{"old":{"text":"OK","color":"#ffffff"}}`,
	} {
		before := wsconfig.TierRoutingRevision(load())
		body := send("set", save(extra), 400)
		if !strings.Contains(body, "invalid_request") || wsconfig.TierRoutingRevision(load()) != before {
			t.Fatalf("invalid save wrote something: %s", body)
		}
	}
	for _, scope := range []string{"project", "repo", "session"} {
		body := `{"scope":"` + scope + `","key":"agent.tier_routing","value":{},"badges":{},"revision":"ignored"}`
		if scope == "project" {
			body = strings.TrimSuffix(body, "}") + `,"target":"` + settingsID("workspace", root) + `"}`
		}
		send("set", body, 400)
	}
	send("set", `{"scope":"global","key":"workflow.profile","selectors":{"harness":"codex"},"value":"direct","badges":{}}`, 400)
	send("reset", `{"scope":"global","key":"agent.tier_routing","revision":"`+wsconfig.TierRoutingRevision(load())+`","badges":{}}`, 400)
	// A badge-only change moves the graph revision and fences both kinds of save.
	stale := wsconfig.TierRoutingRevision(load())
	send("set", `{"scope":"global","key":"agent.tier_routing_badges","value":{"old":{"text":"B2","color":"#654321"}}}`, 200)
	latest := wsconfig.TierRoutingRevision(load())
	if stale == latest {
		t.Fatal("badge-only edit retained revision")
	}
	send("set", `{"scope":"global","key":"agent.tier_routing","value":{},"badges":{},"revision":"`+stale+`"}`, 409)
	send("set", `{"scope":"global","key":"agent.tier_routing_badges","value":{},"revision":"`+stale+`"}`, 409)
	send("reset", `{"scope":"global","key":"agent.tier_routing_badges","revision":"`+stale+`"}`, 409)
	if wsconfig.TierRoutingRevision(load()) != latest {
		t.Fatal("stale request wrote data")
	}
	send("set", `{"scope":"global","key":"agent.tier_routing_badges","value":{"missing":{"text":"NO","color":"#000000"}}}`, 400)
	send("reset", `{"scope":"global","key":"agent.tier_routing_badges"}`, 200)
	if load().StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges] != nil {
		t.Fatal("badge-only reset retained key")
	}
	seed()
	opened := wsconfig.TierRoutingRevision(load())
	d.beforeConfigWrite = func(key string) {
		if key != wsconfig.ItemAgentTierRouting {
			return
		}
		d.beforeConfigWrite = nil
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingBadges, json.RawMessage(`{"old":{"text":"C3","color":"#123456"}}`), wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	send("set", `{"scope":"global","key":"agent.tier_routing","value":{},"badges":{},"revision":"`+opened+`"}`, 409)
	cfg = load()
	if len(wsconfig.ReadTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])) != 1 || wsconfig.ReadTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])["old"].Text != "C3" || !strings.Contains(string(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting]), `"old"`) {
		t.Fatal("racing badge-only save was overwritten")
	}
	send("reset", `{"scope":"global","key":"agent.tier_routing","revision":"`+wsconfig.TierRoutingRevision(load())+`"}`, 200)
	if load().StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges] != nil {
		t.Fatal("routing reset retained badges")
	}
	for _, scope := range []string{"project", "repo", "session"} {
		target := ""
		if scope == "project" {
			target = `,"target":"` + settingsID("workspace", root) + `"`
		}
		for _, action := range []string{"set", "reset"} {
			value := ""
			if action == "set" {
				value = `,"value":{}`
			}
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, `{"scope":"`+scope+`","key":"agent.tier_routing_badges"`+target+value+`}`, "http://127.0.0.1:43210")
			if got.Code == 200 {
				t.Fatalf("accepted %s %s", scope, action)
			}
		}
	}
}

func TestSettingsTierRoutingTierBadgesAtomicSave(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	opts := d.config.Options
	root := settingsTestWorkspace(t, d)
	opts.ProjectRoot = root
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	multiOld := json.RawMessage(`{"bundles":{"old":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"kept":{"slots":{"small":{"harness":"codex","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`)
	tierBadge := json.RawMessage(`{"old":{"small":{"mode":"custom","text":"AB","color":"#123456"},"medium":{"mode":"harness"}},"kept":{"small":{"mode":"harness"}}}`)
	load := func() wsconfig.Config {
		t.Helper()
		cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	seed := func() {
		t.Helper()
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, multiOld, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingTierBadges, tierBadge, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	send := func(action, body string, want int) string {
		t.Helper()
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, "http://127.0.0.1:43210")
		if got.Code != want {
			t.Fatalf("%s %s = %d %s want %d", action, body, got.Code, got.Body.String(), want)
		}
		return got.Body.String()
	}
	save := func(routing json.RawMessage, extra string) string {
		return `{"scope":"global","key":"agent.tier_routing","value":` + string(routing) + `,"revision":"` + wsconfig.TierRoutingRevision(load()) + `"` + extra + `}`
	}

	// Replacement tier_badges use post-rename slugs and win after rename sync.
	seed()
	send("set", save(multiOld, `,"bundle_rename":{"from":"old","to":"new"},"tier_badges":{"new":{"medium":{"mode":"custom","color":"#abcdef"}},"kept":{"small":{"mode":"inherit"}}}`), 200)
	cfg := load()
	wantReplaced := wsconfig.TierRoutingTierBadges{"new": {"medium": {Mode: "custom", Color: "#abcdef"}}}
	if !strings.Contains(string(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting]), `"new"`) ||
		!reflect.DeepEqual(wsconfig.ReadTierRoutingTierBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]), wantReplaced) {
		t.Fatalf("combined save=%+v", cfg)
	}

	// Omitting tier_badges on rename preserves and moves existing per-tier overrides.
	seed()
	send("set", save(multiOld, `,"bundle_rename":{"from":"old","to":"new"}`), 200)
	wantRenamed := wsconfig.TierRoutingTierBadges{
		"new":  {"small": {Mode: "custom", Color: "#123456"}, "medium": {Mode: "harness"}},
		"kept": {"small": {Mode: "harness"}},
	}
	if got := wsconfig.ReadTierRoutingTierBadges(load().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]); !reflect.DeepEqual(got, wantRenamed) {
		t.Fatalf("rename omission=%+v want=%+v", got, wantRenamed)
	}

	// Omitting tier_badges on slot/bundle deletion prunes dropped slots and bundles.
	multiTrimmed := json.RawMessage(`{"bundles":{"old":{"slots":{"small":{"harness":"codex","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`)
	seed()
	send("set", save(multiTrimmed, ``), 200)
	wantPruned := wsconfig.TierRoutingTierBadges{"old": {"small": {Mode: "custom", Color: "#123456"}}}
	if got := wsconfig.ReadTierRoutingTierBadges(load().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]); !reflect.DeepEqual(got, wantPruned) {
		t.Fatalf("delete prune=%+v want=%+v", got, wantPruned)
	}

	// Empty tier_badges clears the key atomically.
	seed()
	send("set", save(multiOld, `,"tier_badges":{}`), 200)
	if load().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatal("empty tier_badges retained key")
	}

	// Invalid tier_badges and non-Global-routing-set payloads are refused without modifying state.
	seed()
	for _, extra := range []string{
		`,"tier_badges":[]`,
		`,"tier_badges":null`,
		`,"tier_badges":{"old":{"small":{"mode":"custom","text":"OK","color":"#ffffff"}}}`,
		`,"tier_badges":{"old":{"small":{"mode":"custom","color":"#fff"}}}`,
		`,"tier_badges":{"old":{"small":{"mode":"harness","text":"OK","color":"#ffffff"}}}`,
		`,"tier_badges":{"legacy":{"small":{"mode":"harness"}}}`,
		`,"tier_badges":{"missing":{"small":{"mode":"harness"}}}`,
		`,"tier_badges":{"old":{"xlarge":{"mode":"harness"}}}`,
		`,"bundle_rename":{"from":"old","to":"new"},"tier_badges":{"old":{"small":{"mode":"harness"}}}`,
	} {
		before := wsconfig.TierRoutingRevision(load())
		body := send("set", save(multiOld, extra), 400)
		if !strings.Contains(body, "invalid_request") || wsconfig.TierRoutingRevision(load()) != before {
			t.Fatalf("invalid save wrote something: %s", body)
		}
	}
	for _, scope := range []string{"project", "repo", "session"} {
		body := `{"scope":"` + scope + `","key":"agent.tier_routing","value":{},"tier_badges":{},"revision":"ignored"}`
		if scope == "project" {
			body = strings.TrimSuffix(body, "}") + `,"target":"` + settingsID("workspace", root) + `"}`
		}
		send("set", body, 400)
	}
	send("set", `{"scope":"global","key":"workflow.profile","selectors":{"harness":"codex"},"value":"direct","tier_badges":{}}`, 400)
	send("reset", `{"scope":"global","key":"agent.tier_routing","revision":"`+wsconfig.TierRoutingRevision(load())+`","tier_badges":{}}`, 400)

	// Per-tier-badge-only writes move the graph revision and stale revisions return 409.
	stale := wsconfig.TierRoutingRevision(load())
	send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":{"old":{"small":{"mode":"custom","color":"#654321"}}}}`, 200)
	latest := wsconfig.TierRoutingRevision(load())
	if stale == latest {
		t.Fatal("tier-badge-only edit retained revision")
	}
	send("set", `{"scope":"global","key":"agent.tier_routing","value":{},"tier_badges":{},"revision":"`+stale+`"}`, 409)
	send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":{},"revision":"`+stale+`"}`, 409)
	send("reset", `{"scope":"global","key":"agent.tier_routing_tier_badges","revision":"`+stale+`"}`, 409)
	if wsconfig.TierRoutingRevision(load()) != latest {
		t.Fatal("stale request wrote data")
	}

	// Racing per-tier-badge save prevents a stale graph save from overwriting it.
	seed()
	opened := wsconfig.TierRoutingRevision(load())
	d.beforeConfigWrite = func(key string) {
		if key != wsconfig.ItemAgentTierRouting {
			return
		}
		d.beforeConfigWrite = nil
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingTierBadges, json.RawMessage(`{"old":{"small":{"mode":"custom","color":"#654321"}}}`), wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	send("set", `{"scope":"global","key":"agent.tier_routing","value":{},"tier_badges":{},"revision":"`+opened+`"}`, 409)
	cfg = load()
	if got := wsconfig.ReadTierRoutingTierBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]); got["old"]["small"].Color != "#654321" || !strings.Contains(string(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting]), `"old"`) {
		t.Fatalf("racing tier-badge save was overwritten: %+v", got)
	}

	// Routing reset clears per-tier badges, and non-global scopes refuse direct writes/resets.
	send("reset", `{"scope":"global","key":"agent.tier_routing","revision":"`+wsconfig.TierRoutingRevision(load())+`"}`, 200)
	if load().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatal("routing reset retained tier badges")
	}
	for _, scope := range []string{"project", "repo", "session"} {
		target := ""
		if scope == "project" {
			target = `,"target":"` + settingsID("workspace", root) + `"`
		}
		for _, action := range []string{"set", "reset"} {
			value := ""
			if action == "set" {
				value = `,"value":{}`
			}
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, `{"scope":"`+scope+`","key":"agent.tier_routing_tier_badges"`+target+value+`}`, "http://127.0.0.1:43210")
			if got.Code == 200 {
				t.Fatalf("accepted %s %s", scope, action)
			}
		}
	}
}
