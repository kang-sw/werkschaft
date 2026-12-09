package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	if got := resolveTierBadge("work", badges); got == nil || got.FG != "#000000" {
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
	refresh := func(now time.Time) wsconfig.TierRoutingBadges {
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
	if len(got) != 1 || got["keep"].Text != "CD" || resolveTierBadge("work", got) != nil {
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
