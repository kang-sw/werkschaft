package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTierBadgeGlobalForgivingLoader(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	// Unknown routing and badge fields remain display-compatible.
	raw := []byte(`{"structured_overrides":{"agent.tier_routing":{"unknown":true,"bundles":{"work":{}}},"agent.tier_routing_badges":{"work":{"text":"G2","color":"#eeeeee","future":true},"invalid":{"text":"!","color":"#123456"},"bad slug":{"text":"AB","color":"#123456"}}}}`)
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	projectPath, err := wsconfig.Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(projectPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(projectPath, []byte(`{"structured_overrides":{"agent.tier_routing_badges":{"work":{"text":"P2","color":"#123456"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	badges := loadTierBadges(opts)
	if len(badges) != 1 || badges["work"].Text != "G2" {
		t.Fatal(badges)
	}
	if got := resolveTierBadge("work", "", "codex", badges); got == nil || got.FG != "#000000" {
		t.Fatal(got)
	}
	if err = os.WriteFile(path, []byte(`{`), 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	if got := loadTierBadges(opts); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestTierBadgePageReaderProvenance(t *testing.T) {
	for _, source := range []string{"session-meta", "record-snapshot", "disk-record", "cleared-meta", "cold-meta"} {
		t.Run(source, func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			writeTestReg(t, dir, Registration{ReplyID: "badgelead", Harness: "codex", Agent: true, Hosted: true, Project: project, RegisteredAt: stampFor(testNow)})
			snap := liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}})
			writeSnapshot(t, dir, "badgelead", snap)
			raw := []byte(`{"id":"badgelead","lead":true,"backend":"codex","tier_bundle":"work"}`)
			if err := os.WriteFile(filepath.Join(SessionDir(dir, "badgelead"), AgentRecordFileName), raw, 0600); err != nil {
				t.Fatal(err)
			}
			pages := newPageFake()
			pages.setPage("badgelead", PageContent{})
			index := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: func() time.Time { return testNow }})
			index.Refresh()
			cache := tierBadgeCache{badges: badgeTestMap(), next: testNow.Add(time.Hour)}
			r := pageReader{dir: dir, index: index, source: pages, now: func() time.Time { return testNow }, snapshots: &SnapshotCache{}, badges: &cache}
			want := "work"
			switch source {
			case "session-meta":
				r.agents = bootstrapMetaHost{meta: AgentSessionMeta{TierBundle: "work"}, found: true}
			case "record-snapshot":
				r.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{"badgelead": {TierBundle: "work", Lead: true}}}
			case "cleared-meta":
				r.agents = bootstrapMetaHost{found: true}
				want = ""
			case "cold-meta":
				r.agents = bootstrapMetaHost{}
				want = ""
			}
			v, ok := r.session("badgelead")
			if !ok {
				t.Fatal("missing view")
			}
			if v.TierBundle != want || (v.Badge != nil) != (want != "") {
				t.Fatalf("view bundle=%q badge=%+v want=%q", v.TierBundle, v.Badge, want)
			}
			// Cache publication/invalidation must change the rail's refresh stamp even
			// when no session revision changed (e.g. config.tune from another process).
			before, ok := r.indexStamp()
			if !ok {
				t.Fatal("missing stamp")
			}
			cache.mu.Lock()
			cache.rev++
			cache.badges = nil
			cache.mu.Unlock()
			after, ok := r.indexStamp()
			if !ok || before == after {
				t.Fatal("badge revision absent from rail stamp")
			}
		})
	}
}

func TestTierBadgeConfigResetInvalidatesBothKeys(t *testing.T) {
	for _, key := range []string{wsconfig.ItemAgentTierRouting, wsconfig.ItemAgentTierRoutingBadges} {
		t.Run(key, func(t *testing.T) {
			d := authFixture(t)
			d.config = settingsTestBackend(t)
			resolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"bundles":{"work":{"harness":"codex","model":"m"}}}`), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingBadges, json.RawMessage(`{"work":{"text":"AB","color":"#123456"}}`), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			d.tierBadges.badges = badgeTestMap()
			d.tierBadges.next = testNow.Add(time.Hour)
			cfg, _, err := wsconfig.ReadStoredConfig(d.config.Options, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			got := settingsRequest(t, d, "POST", "/api/config/reset", `{"scope":"global","key":"`+key+`","revision":"`+wsconfig.TierRoutingRevision(cfg)+`"}`, "http://127.0.0.1:43210")
			if got.Code != 200 {
				t.Fatalf("%d %s", got.Code, got.Body.String())
			}
			d.tierBadges.mu.Lock()
			defer d.tierBadges.mu.Unlock()
			if d.tierBadges.badges != nil {
				t.Fatal("reset kept stale badge")
			}
		})
	}
}

func TestTierBadgeRealLoaderRefreshAndOldWriterDeletion(t *testing.T) {
	t.Cleanup(wsconfig.CloseWatchers)
	opts := wsconfig.Options{ConfigHome: wstestutil.CanonicalTempDir(t)}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	write := func(routing string) {
		t.Helper()
		raw := `{"structured_overrides":{"agent.tier_routing":` + routing + `,"agent.tier_routing_badges":{"work":{"text":"AB","color":"#123456"},"keep":{"text":"CD","color":"#abcdef"}}}}`
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(path)
	}
	write(`{"future":true,"bundles":{"work":{},"keep":{}}}`)
	c := &tierBadgeCache{}
	t.Cleanup(c.close)
	refresh := func(now time.Time) tierBadgeMap {
		c.get(opts, now)
		waitBadgeCache(t, c)
		return c.get(opts, now)
	}
	if got := refresh(testNow); len(got) != 2 {
		t.Fatal(got)
	}
	// Drain native publication events before measuring unchanged refreshes.
	wsconfig.InvalidatePath(path)
	loadTierBadges(opts)
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 1; i <= 4; i++ {
		if got := refresh(testNow.Add(time.Duration(i) * 30 * time.Second)); len(got) != 2 {
			t.Fatal(got)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("unchanged refreshes performed %d file operations", delta)
	}
	// An old writer leaves the badge sibling untouched when removing routing.
	write(`{"future":{"new":true},"bundles":{"keep":{}}}`)
	got := refresh(testNow.Add(150 * time.Second))
	if len(got) != 1 || got["keep"].Text != "CD" || resolveTierBadge("work", "", "codex", got) != nil {
		t.Fatal(got)
	}
	wsconfig.CloseWatchers()
	if got := loadTierBadges(opts); len(got) != 1 || got["keep"].Text != "CD" {
		t.Fatal("restart", got)
	}
	for _, routing := range []string{`{}`, `{"bundles":{}}`, `null`, `{"bundles":[]}`} {
		write(routing)
		if got := loadTierBadges(opts); len(got) != 0 {
			t.Fatal(routing, got)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	if got := loadTierBadges(opts); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestTierBadgePageReaderSlotProvenance(t *testing.T) {
	customSmall := &TierBadge{Text: "DF", Color: "#eeeeee", FG: "#000000"}
	harnessMedium := &TierBadge{Text: "DF"}
	bundleDefault := &TierBadge{Text: "DF", Color: "#123456", FG: "#ffffff"}
	for _, tc := range []struct {
		name     string
		source   string
		wantSize string
		want     *TierBadge
		hudSize  string
		hudWant  *TierBadge
	}{
		{"session-meta-custom", "session-meta", "small", customSmall, "small", customSmall},
		{"session-meta-harness", "session-meta", "medium", harnessMedium, "medium", harnessMedium},
		{"record-snapshot-custom", "record-snapshot", "small", customSmall, "small", customSmall},
		{"disk-record-fallback", "disk-record", "large", bundleDefault, "large", bundleDefault},
		{"cleared-meta", "cleared-meta", "", nil, "small", customSmall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			writeTestReg(t, dir, Registration{ReplyID: "badgelead", Harness: "codex", Agent: true, Hosted: true, Project: project, RegisteredAt: stampFor(testNow)})
			snap := liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}})
			snap.Agents = []wslive.Agent{{ID: "pi:child", AgentKind: wslive.AgentKindPi, Harness: "claude", TierBundle: "multi", TierBundleTier: tc.hudSize, Status: wslive.StatusRunning}}
			writeSnapshot(t, dir, "badgelead", snap)
			raw := []byte(`{"id":"badgelead","lead":true,"backend":"codex","tier_bundle":"multi","tier_bundle_tier":"` + tc.wantSize + `"}`)
			if err := os.WriteFile(filepath.Join(SessionDir(dir, "badgelead"), AgentRecordFileName), raw, 0600); err != nil {
				t.Fatal(err)
			}
			pages := newPageFake()
			pages.setPage("badgelead", PageContent{})
			index := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: func() time.Time { return testNow }})
			index.Refresh()
			cache := tierBadgeCache{badges: badgeSlotTestMap(), next: testNow.Add(time.Hour)}
			r := pageReader{dir: dir, index: index, source: pages, now: func() time.Time { return testNow }, snapshots: &SnapshotCache{}, badges: &cache, harnesses: hudTestHarnesses()}
			wantSlug := "multi"
			switch tc.source {
			case "session-meta":
				r.agents = bootstrapMetaHost{meta: AgentSessionMeta{TierBundle: "multi", TierBundleTier: tc.wantSize}, found: true}
			case "record-snapshot":
				r.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{"badgelead": {TierBundle: "multi", TierBundleTier: tc.wantSize, Lead: true}}}
			case "cleared-meta":
				r.agents = bootstrapMetaHost{found: true}
				wantSlug = ""
			}
			v, ok := r.session("badgelead")
			if !ok {
				t.Fatal("missing view")
			}
			if v.TierBundle != wantSlug || v.TierBundleTier != tc.wantSize || !reflect.DeepEqual(v.Badge, tc.want) {
				t.Fatalf("view = (%q,%q,%+v), want (%q,%q,%+v)", v.TierBundle, v.TierBundleTier, v.Badge, wantSlug, tc.wantSize, tc.want)
			}
			if len(v.Tree.HUD.Roots) != 1 || v.Tree.HUD.Roots[0].TierBundle != "multi" || v.Tree.HUD.Roots[0].TierBundleTier != tc.hudSize {
				t.Fatalf("hud node provenance = %+v", v.Tree.HUD.Roots)
			}
			if !reflect.DeepEqual(v.Tree.HUD.Roots[0].Badge, tc.hudWant) {
				t.Fatalf("hud node badge = %+v, want %+v", v.Tree.HUD.Roots[0].Badge, tc.hudWant)
			}
		})
	}
}

func TestTierBadgeRealLoaderTierOnlyAndLegacyDeletion(t *testing.T) {
	t.Cleanup(wsconfig.CloseWatchers)
	opts := wsconfig.Options{ConfigHome: wstestutil.CanonicalTempDir(t)}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	write := func(routing string) {
		t.Helper()
		raw := `{"structured_overrides":{"agent.tier_routing":` + routing + `,"agent.tier_routing_badges":{"multi":{"text":"DF","color":"#123456"}},"agent.tier_routing_tier_badges":{"multi":{"small":{"mode":"custom","text":"S1","color":"#abcdef"},"medium":{"mode":"harness"}},"tieronly":{"small":{"mode":"custom","text":"T1","color":"#223344"}}}}}`
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(path)
	}
	write(`{"bundles":{"multi":{"slots":{"small":{},"medium":{}}},"tieronly":{"slots":{"small":{}}}}}`)
	c := &tierBadgeCache{}
	t.Cleanup(c.close)
	refresh := func(now time.Time) tierBadgeMap {
		c.get(opts, now)
		waitBadgeCache(t, c)
		return c.get(opts, now)
	}
	got := refresh(testNow)
	if b := resolveTierBadge("tieronly", "small", "codex", got); !reflect.DeepEqual(b, &TierBadge{Color: "#223344", FG: "#ffffff"}) {
		t.Fatalf("tier-only slug = %+v", b)
	}
	if b := resolveTierBadge("multi", "small", "codex", got); !reflect.DeepEqual(b, &TierBadge{Text: "DF", Color: "#abcdef", FG: "#000000"}) {
		t.Fatalf("multi custom slot = %+v", b)
	}
	if b := resolveTierBadge("multi", "medium", "codex", got); !reflect.DeepEqual(b, &TierBadge{Text: "DF"}) {
		t.Fatalf("multi harness slot = %+v, want text-only DF", b)
	}

	// Unchanged refreshes perform zero file I/O.
	wsconfig.InvalidatePath(path)
	loadTierBadges(opts)
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 1; i <= 4; i++ {
		if m := refresh(testNow.Add(time.Duration(i) * 30 * time.Second)); len(m) != 2 {
			t.Fatalf("unchanged refresh %d: %+v", i, m)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("unchanged refreshes performed %d file ops", delta)
	}

	// Legacy writer removes medium slot from multi and turns tieronly into single-slot without touching tier_badges.
	write(`{"bundles":{"multi":{"slots":{"small":{}}},"tieronly":{"harness":"codex","model":"m"}}}`)
	got = refresh(testNow.Add(150 * time.Second))
	if _, hasTierOnly := got["tieronly"]; hasTierOnly {
		t.Fatalf("legacy single-slot kept tier-only override: %+v", got)
	}
	if _, hasMedium := got["multi"].Slots["medium"]; hasMedium {
		t.Fatalf("deleted slot remained: %+v", got["multi"])
	}
	if b := resolveTierBadge("multi", "small", "codex", got); !reflect.DeepEqual(b, &TierBadge{Text: "DF", Color: "#abcdef", FG: "#000000"}) {
		t.Fatalf("remaining slot lost: %+v", b)
	}
	if b := resolveTierBadge("multi", "medium", "codex", got); !reflect.DeepEqual(b, &TierBadge{Text: "DF", Color: "#123456", FG: "#ffffff"}) {
		t.Fatalf("removed slot did not fall back to bundle default: %+v", b)
	}
}
