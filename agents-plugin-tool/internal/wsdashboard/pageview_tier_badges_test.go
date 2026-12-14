package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func badgeTestMap() tierBadgeMap {
	return tierBadgeMap{
		"work":    {TierRoutingBadge: wsconfig.TierRoutingBadge{Text: "A2", Color: "#123456"}},
		"invalid": {TierRoutingBadge: wsconfig.TierRoutingBadge{Text: "<x", Color: "red"}},
	}
}

func TestTierBadgeProjectionsAndCarriers(t *testing.T) {
	for _, tc := range []struct {
		name, slug string
		want       bool
	}{
		{"present", "work", true}, {"empty", "", false}, {"deleted-or-renamed", "gone", false}, {"invalid", "invalid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badges := badgeTestMap()
			reg := Registration{ReplyID: "lead", Harness: "codex", Hosted: true, HeartbeatAt: stampFor(testNow)}
			row := railRow(railInput{Session: Session{Registration: reg}, AgentMeta: railHistoryMeta{"lead": {TierBundle: tc.slug}}, Badges: badges}, true, testNow)
			if row.TierBundle != tc.slug || (row.Badge != nil) != tc.want {
				t.Fatalf("rail: %+v", row)
			}
			snap := &wslive.Snapshot{Adapter: "codex", UpdatedAt: testNow.UnixMilli(), HeartbeatMs: 30000,
				Agents: []wslive.Agent{{ID: "worker", Harness: "claude", TierBundle: tc.slug, Status: wslive.StatusRunning}}}
			v := buildSessionView(pageInputs{Session: Session{Registration: reg}, TierBundle: tc.slug, Badges: badges, Snapshot: snap, Lookup: sessionLookup{harnesses: hudTestHarnesses()}, Now: testNow})
			if v.TierBundle != tc.slug || (v.Badge != nil) != tc.want {
				t.Fatalf("session: %+v", v)
			}
			if len(v.Tree.Agents) != 1 || (v.Tree.Agents[0].Badge != nil) != tc.want {
				t.Fatalf("agent: %+v", v.Tree.Agents)
			}
			node := v.Tree.HUD.Roots[0]
			if node.TierBundle != tc.slug || (node.Badge != nil) != tc.want || node.Harness != "claude" {
				t.Fatalf("hud: %+v", node)
			}
			raw, err := pageFuncs("en", nil)["hudJSON"].(func(HUDView) (template.JS, error))(v.Tree.HUD)
			if err != nil {
				t.Fatal(err)
			}
			var hudWire struct {
				Roots []json.RawMessage `json:"roots"`
			}
			if err = json.Unmarshal([]byte(raw), &hudWire); err != nil {
				t.Fatal(err)
			}
			for _, carrier := range []struct {
				name string
				data any
			}{
				{"rrow", row}, {"session-hover", row}, {"composerpills", v}, {"agent", v.Tree.Agents[0]}, {"r-tree", v},
			} {
				out := renderNamed(t, carrier.name, carrier.data)
				if strings.Contains(out, `data-hb-text=`) != tc.want {
					t.Fatalf("%s badge: %s", carrier.name, out)
				}
				if tc.want {
					harness := "codex"
					if carrier.name == "agent" || carrier.name == "r-tree" {
						harness = "claude"
					}
					contains(t, carrier.name, out, `data-h="`+harness+`"`, `data-tier-bundle="work"`, `data-hb-text="A2"`, `style="--hb-bg:#123456;--hb-fg:#ffffff"`, `title="work bundle · runs on `+harness+`"`)
					if strings.Contains(out, "ZgotmplZ") {
						t.Fatalf("CSS escaped: %s", out)
					}
				}
			}
			b := hudWire.Roots[0]
			var wire map[string]any
			if err = json.Unmarshal(b, &wire); err != nil {
				t.Fatal(err)
			}
			if _, ok := wire["badge"]; ok != tc.want {
				t.Fatalf("HUD JSON: %s", b)
			}
			if tc.slug == "" {
				if _, ok := wire["tier_bundle"]; ok {
					t.Fatalf("empty provenance: %s", b)
				}
			}
			if tc.want {
				if got := wire["badge"].(map[string]any); got["text"] != "A2" || got["color"] != "#123456" || got["fg"] != "#ffffff" {
					t.Fatal(got)
				}
			}
		})
	}
	// A cold rail row has no metadata to join, even when its map is warm.
	row := railRow(railInput{Badges: badgeTestMap()}, false, testNow)
	if row.Badge != nil || row.TierBundle != "" {
		t.Fatal(row)
	}
	// Validate hostile slug escaping at the template boundary, independently of
	// config's stricter slug reader. It must stay data in both attributes.
	row = RailRow{Harness: "codex", TierBundle: `bad"><script>alert(1)</script>`, Badge: resolveTierBadge("work", "", "codex", badgeTestMap())}
	out := renderNamed(t, "session-hover", row)
	contains(t, "escaped slug", out, `data-tier-bundle="bad&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`, `title="bad&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt; bundle · runs on codex"`)
	if strings.Contains(out, "<script>") {
		t.Fatal(out)
	}
}

func waitBadgeCache(t *testing.T, c *tierBadgeCache) {
	t.Helper()
	wstestutil.Wait(t, "badge loader published", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.loading, fmt.Sprintf("loading=%v revision=%d", c.loading, c.rev)
	})
}

func TestTierBadgeCacheRefreshAndInvalidation(t *testing.T) {
	var calls atomic.Int32
	c := tierBadgeCache{load: func(wsconfig.Options) tierBadgeMap { calls.Add(1); return badgeTestMap() }}
	opts := wsconfig.Options{}
	if got := c.get(opts, testNow); got != nil {
		t.Fatal("cold map", got)
	}
	waitBadgeCache(t, &c)
	if got := c.get(opts, testNow.Add(29*time.Second)); got["work"].Text != "A2" || calls.Load() != 1 {
		t.Fatal(got, calls.Load())
	}
	c.get(opts, testNow.Add(30*time.Second))
	waitBadgeCache(t, &c)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	c.invalidate()
	c.mu.Lock()
	empty := c.badges == nil
	c.mu.Unlock()
	if !empty {
		t.Fatal("invalidated map still visible")
	}
	c.get(opts, testNow.Add(31*time.Second))
	waitBadgeCache(t, &c)
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestTierBadgeCacheIdenticalRefreshKeepsRevision(t *testing.T) {
	var current atomic.Value
	current.Store(tierBadgeMap{})
	c := tierBadgeCache{load: func(wsconfig.Options) tierBadgeMap {
		return current.Load().(tierBadgeMap)
	}}
	opts := wsconfig.Options{}
	// An empty Global map never advances the revision page stamps fold in.
	c.get(opts, testNow)
	waitBadgeCache(t, &c)
	if rev := c.revision(); rev != 0 {
		t.Fatal("empty load advanced revision", rev)
	}
	current.Store(badgeTestMap())
	c.get(opts, testNow.Add(30*time.Second))
	waitBadgeCache(t, &c)
	changed := c.revision()
	if changed == 0 || c.get(opts, testNow.Add(31*time.Second))["work"].Text != "A2" {
		t.Fatal("changed map not published", changed)
	}
	current.Store(badgeTestMap())
	c.get(opts, testNow.Add(60*time.Second))
	waitBadgeCache(t, &c)
	if rev := c.revision(); rev != changed {
		t.Fatal("identical refresh advanced revision", changed, rev)
	}
	c.mu.Lock()
	next := c.next
	c.mu.Unlock()
	if !next.Equal(testNow.Add(90 * time.Second)) {
		t.Fatal("identical refresh must still advance the deadline", next)
	}
}

func TestTierBadgeCacheRejectsStalePublication(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	c := tierBadgeCache{load: func(wsconfig.Options) tierBadgeMap { close(entered); <-release; return badgeTestMap() }}
	c.get(wsconfig.Options{}, testNow)
	wstestutil.WaitSignal(t, "loader entered", entered)
	c.invalidate()
	once.Do(func() { close(release) })
	waitBadgeCache(t, &c)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.badges != nil || !c.next.IsZero() {
		t.Fatal("obsolete map resurrected", c.badges, c.next)
	}
}

func TestTierBadgeMultiRowRenderNoFileIO(t *testing.T) {
	var calls atomic.Int32
	c := tierBadgeCache{load: func(wsconfig.Options) tierBadgeMap { calls.Add(1); return badgeTestMap() }}
	r := pageReader{badges: &c, now: func() time.Time { return testNow }}
	r.badgeSnapshot()
	waitBadgeCache(t, &c)
	// Warm template loading before measuring the pure multi-row projection/render.
	renderNamed(t, "session-hover", RailRow{})
	badges := r.badgeSnapshot()
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("row%d", i)
		row := railRow(railInput{Session: Session{Registration: Registration{ReplyID: id, Harness: "codex"}}, AgentMeta: railHistoryMeta{id: {TierBundle: "work"}}, Badges: badges}, false, testNow)
		out := renderNamed(t, "rrow", row)
		if !strings.Contains(out, `data-hb-text="A2"`) {
			t.Fatal(out)
		}
	}
	if after := wsstate.FileIOCounters()["file_io_total"]; after != before {
		t.Fatalf("render performed %d file ops", after-before)
	}
	if calls.Load() != 1 {
		t.Fatalf("%d loads for 30 rows", calls.Load())
	}
}

func TestTierBadgeConfigWriteInvalidatesBothKeys(t *testing.T) {
	for _, key := range []string{wsconfig.ItemAgentTierRouting, wsconfig.ItemAgentTierRoutingBadges} {
		t.Run(key, func(t *testing.T) {
			d := authFixture(t)
			d.config = settingsTestBackend(t)
			resolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
			graph := json.RawMessage(`{"bundles":{"work":{"harness":"codex","model":"m"}}}`)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, graph, wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			d.tierBadges.badges = badgeTestMap()
			d.tierBadges.next = testNow.Add(time.Hour)
			cfg, _, err := wsconfig.ReadStoredConfig(d.config.Options, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			value := string(graph)
			if key == wsconfig.ItemAgentTierRoutingBadges {
				value = `{"work":{"text":"B3","color":"#abcdef"}}`
			}
			body := fmt.Sprintf(`{"scope":"global","key":%q,"value":%s,"revision":%q}`, key, value, wsconfig.TierRoutingRevision(cfg))
			got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, "http://127.0.0.1:43210")
			if got.Code != 200 {
				t.Fatalf("%d %s", got.Code, got.Body.String())
			}
			d.tierBadges.mu.Lock()
			defer d.tierBadges.mu.Unlock()
			if d.tierBadges.badges != nil || !d.tierBadges.next.IsZero() {
				t.Fatal("write did not invalidate cache")
			}
		})
	}
}

func TestTierBadgeCacheCloseDrainsLoader(t *testing.T) {
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var calls atomic.Int32
	c := tierBadgeCache{load: func(wsconfig.Options) tierBadgeMap {
		calls.Add(1)
		close(entered)
		<-release
		return badgeTestMap()
	}}
	t.Cleanup(func() { once.Do(func() { close(release) }); c.close() })
	c.get(wsconfig.Options{}, testNow)
	wstestutil.WaitSignal(t, "loader entered", entered)
	go func() { c.close(); close(closed) }()
	wstestutil.Wait(t, "cache closing with loader held", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closed && c.loading, fmt.Sprintf("closed=%v loading=%v", c.closed, c.loading)
	})
	// The loader is held at its explicit release boundary, so a close at this
	// state must still be joining it rather than completing teardown.
	select {
	case <-closed:
		t.Fatal("close returned before loader")
	default:
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "cache close joined loader", closed)
	if got := c.get(wsconfig.Options{}, testNow.Add(time.Hour)); got != nil {
		t.Fatal("closed loader published", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("closed cache restarted loader: %d", calls.Load())
	}
}

func badgeSlotTestMap() tierBadgeMap {
	return tierBadgeMap{
		"multi": {
			TierRoutingBadge: wsconfig.TierRoutingBadge{Text: "DF", Color: "#123456"},
			Slots: map[string]wsconfig.TierRoutingTierBadge{
				"small":  {Mode: "custom", Text: "S1", Color: "#eeeeee"},
				"medium": {Mode: "harness"},
				"broken": {Mode: "custom", Text: "<", Color: "bad"},
			},
		},
		"tieronly": {
			Slots: map[string]wsconfig.TierRoutingTierBadge{
				"small":  {Mode: "custom", Text: "T1", Color: "#223344"},
				"medium": {Mode: "harness"},
			},
		},
	}
}

func TestTierBadgePrecedenceMatrix(t *testing.T) {
	badges := badgeSlotTestMap()
	for _, tc := range []struct {
		name             string
		slug, size, harn string
		wantNil          bool
		wantText, wantFG string
	}{
		{"custom_overrides_bundle_with_wcag_fg", "multi", "small", "claude", false, "S1", "#000000"},
		{"harness_mode_with_concrete_harness_defers", "multi", "medium", "claude", true, "", ""},
		{"harness_mode_without_concrete_harness_falls_back", "multi", "medium", "", false, "DF", "#ffffff"},
		{"unconfigured_size_falls_back_to_bundle", "multi", "large", "claude", false, "DF", "#ffffff"},
		{"missing_size_falls_back_to_bundle", "multi", "", "claude", false, "DF", "#ffffff"},
		{"invalid_custom_falls_back_to_bundle", "multi", "broken", "claude", false, "DF", "#ffffff"},
		{"tieronly_custom_works_without_bundle_default", "tieronly", "small", "codex", false, "T1", "#ffffff"},
		{"tieronly_harness_with_harness_nil", "tieronly", "medium", "codex", true, "", ""},
		{"tieronly_harness_without_harness_nil", "tieronly", "medium", "", true, "", ""},
		{"tieronly_missing_size_nil", "tieronly", "", "codex", true, "", ""},
		{"tieronly_unconfigured_size_nil", "tieronly", "large", "codex", true, "", ""},
		{"unknown_slug_nil", "missing", "small", "claude", true, "", ""},
		{"empty_slug_nil", "", "small", "claude", true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveTierBadge(tc.slug, tc.size, tc.harn, badges)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
				return
			}
			if got == nil || got.Text != tc.wantText || got.FG != tc.wantFG {
				t.Fatalf("got %+v, want text=%q fg=%q", got, tc.wantText, tc.wantFG)
			}
		})
	}
}

func TestTierBadgeSlotPropagationAndSameSlugTransitions(t *testing.T) {
	badges := badgeSlotTestMap()
	reg := Registration{ReplyID: "lead", Harness: "codex", Hosted: true, HeartbeatAt: stampFor(testNow)}
	for _, tc := range []struct {
		name     string
		slug     string
		size     string
		wantText string
	}{
		{"custom_slot", "multi", "small", "S1"},
		{"harness_slot", "multi", "medium", ""},
		{"fallback_slot", "multi", "large", "DF"},
		{"missing_size", "multi", "", "DF"},
		{"tieronly_custom", "tieronly", "small", "T1"},
		{"tieronly_missing_size", "tieronly", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := railRow(railInput{
				Session:   Session{Registration: reg},
				AgentMeta: railHistoryMeta{"lead": {TierBundle: tc.slug, TierBundleTier: tc.size}},
				Badges:    badges,
			}, true, testNow)
			wantBadge := tc.wantText != ""
			if row.TierBundle != tc.slug || row.TierBundleTier != tc.size || (row.Badge != nil) != wantBadge {
				t.Fatalf("rail = %+v", row)
			}
			if wantBadge && row.Badge.Text != tc.wantText {
				t.Fatalf("rail badge text = %q, want %q", row.Badge.Text, tc.wantText)
			}

			snap := &wslive.Snapshot{
				Adapter: "codex", UpdatedAt: testNow.UnixMilli(), HeartbeatMs: 30000,
				Agents: []wslive.Agent{{ID: "worker", Harness: "claude", TierBundle: tc.slug, TierBundleTier: tc.size, Status: wslive.StatusRunning}},
			}
			v := buildSessionView(pageInputs{
				Session:        Session{Registration: reg},
				TierBundle:     tc.slug,
				TierBundleTier: tc.size,
				Badges:         badges,
				Snapshot:       snap,
				Lookup:         sessionLookup{harnesses: hudTestHarnesses()},
				Now:            testNow,
			})
			if v.TierBundle != tc.slug || v.TierBundleTier != tc.size || (v.Badge != nil) != wantBadge {
				t.Fatalf("session = %+v", v)
			}
			if wantBadge && v.Badge.Text != tc.wantText {
				t.Fatalf("session badge text = %q, want %q", v.Badge.Text, tc.wantText)
			}
			if len(v.Tree.Agents) != 1 || (v.Tree.Agents[0].Badge != nil) != wantBadge {
				t.Fatalf("agent = %+v", v.Tree.Agents)
			}
			if wantBadge && v.Tree.Agents[0].Badge.Text != tc.wantText {
				t.Fatalf("agent badge text = %q, want %q", v.Tree.Agents[0].Badge.Text, tc.wantText)
			}
			node := v.Tree.HUD.Roots[0]
			if node.TierBundle != tc.slug || node.TierBundleTier != tc.size || (node.Badge != nil) != wantBadge {
				t.Fatalf("hud = %+v", node)
			}
			if wantBadge && node.Badge.Text != tc.wantText {
				t.Fatalf("hud badge text = %q, want %q", node.Badge.Text, tc.wantText)
			}
		})
	}
}

func TestTierBadgeCacheSlotRevisionsAndWarmZeroIO(t *testing.T) {
	cloneMap := func(src tierBadgeMap) tierBadgeMap {
		out := make(tierBadgeMap, len(src))
		for slug, entry := range src {
			var slots map[string]wsconfig.TierRoutingTierBadge
			if entry.Slots != nil {
				slots = make(map[string]wsconfig.TierRoutingTierBadge, len(entry.Slots))
				for k, v := range entry.Slots {
					slots[k] = v
				}
			}
			out[slug] = tierBadgeEntry{TierRoutingBadge: entry.TierRoutingBadge, Slots: slots}
		}
		return out
	}

	var calls atomic.Int32
	var current atomic.Value
	current.Store(badgeSlotTestMap())
	c := tierBadgeCache{load: func(wsconfig.Options) tierBadgeMap {
		calls.Add(1)
		return cloneMap(current.Load().(tierBadgeMap))
	}}
	opts := wsconfig.Options{}
	c.get(opts, testNow)
	waitBadgeCache(t, &c)
	rev1 := c.revision()
	if rev1 == 0 {
		t.Fatal("initial slot load did not advance revision")
	}

	// Cloned identical slots must keep revision unchanged.
	c.get(opts, testNow.Add(30*time.Second))
	waitBadgeCache(t, &c)
	if rev := c.revision(); rev != rev1 {
		t.Fatalf("identical slot refresh advanced rev %d -> %d", rev1, rev)
	}

	// Changing only a slot entry (bundle default untouched) must advance revision.
	updated := badgeSlotTestMap()
	m := updated["multi"]
	m.Slots["small"] = wsconfig.TierRoutingTierBadge{Mode: "custom", Text: "S2", Color: "#abcdef"}
	updated["multi"] = m
	current.Store(updated)
	c.get(opts, testNow.Add(60*time.Second))
	waitBadgeCache(t, &c)
	rev2 := c.revision()
	if rev2 <= rev1 {
		t.Fatalf("changed slot did not advance rev: %d -> %d", rev1, rev2)
	}

	// Warm multi-row projection and render across sizes performs zero file I/O.
	r := pageReader{badges: &c, now: func() time.Time { return testNow.Add(61 * time.Second) }}
	renderNamed(t, "session-hover", RailRow{})
	badges := r.badgeSnapshot()
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 30; i++ {
		size := "small"
		switch i % 3 {
		case 1:
			size = "medium"
		case 2:
			size = "large"
		}
		id := fmt.Sprintf("slot-row-%d", i)
		row := railRow(railInput{
			Session:   Session{Registration: Registration{ReplyID: id, Harness: "codex"}},
			AgentMeta: railHistoryMeta{id: {TierBundle: "multi", TierBundleTier: size}},
			Badges:    badges,
		}, false, testNow)
		out := renderNamed(t, "rrow", row)
		switch size {
		case "small":
			if !strings.Contains(out, `data-hb-text="S2"`) {
				t.Fatalf("small slot render: %s", out)
			}
		case "medium":
			if strings.Contains(out, `data-hb-text=`) {
				t.Fatalf("medium harness slot rendered custom badge: %s", out)
			}
		case "large":
			if !strings.Contains(out, `data-hb-text="DF"`) {
				t.Fatalf("large fallback render: %s", out)
			}
		}
	}
	if after := wsstate.FileIOCounters()["file_io_total"]; after != before {
		t.Fatalf("warm multi-size render performed %d file ops", after-before)
	}
	if calls.Load() != 3 {
		t.Fatalf("unexpected load calls %d, want 3", calls.Load())
	}
}

func TestTierBadgeTierConfigWriteAndResetInvalidateCache(t *testing.T) {
	for _, action := range []string{"set", "reset"} {
		t.Run(action, func(t *testing.T) {
			d := authFixture(t)
			d.config = settingsTestBackend(t)
			resolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
			graph := json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, graph, wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingTierBadges, json.RawMessage(`{"multi":{"small":{"mode":"custom","text":"S1","color":"#123456"}}}`), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			d.tierBadges.mu.Lock()
			d.tierBadges.badges = badgeSlotTestMap()
			d.tierBadges.next = testNow.Add(time.Hour)
			d.tierBadges.mu.Unlock()
			cfg, _, err := wsconfig.ReadStoredConfig(d.config.Options, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			rev := wsconfig.TierRoutingRevision(cfg)
			var body string
			if action == "set" {
				body = fmt.Sprintf(`{"scope":"global","key":%q,"value":{"multi":{"small":{"mode":"custom","text":"S2","color":"#abcdef"}}},"revision":%q}`, wsconfig.ItemAgentTierRoutingTierBadges, rev)
			} else {
				body = fmt.Sprintf(`{"scope":"global","key":%q,"revision":%q}`, wsconfig.ItemAgentTierRoutingTierBadges, rev)
			}
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, "http://127.0.0.1:43210")
			if got.Code != 200 {
				t.Fatalf("%s %d %s", action, got.Code, got.Body.String())
			}
			d.tierBadges.mu.Lock()
			defer d.tierBadges.mu.Unlock()
			if d.tierBadges.badges != nil || !d.tierBadges.next.IsZero() {
				t.Fatalf("%s did not invalidate tier badge cache", action)
			}
		})
	}
}
