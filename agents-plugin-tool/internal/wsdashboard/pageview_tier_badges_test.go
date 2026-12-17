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

func assertBadgeEqual(t *testing.T, label string, got, want *TierBadge) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("%s badge = %+v, want nil", label, got)
		}
		return
	}
	if got == nil || *got != *want {
		t.Fatalf("%s badge = %+v, want %+v", label, got, want)
	}
}

func assertHUDJSONBadge(t *testing.T, hud HUDView, slug, size string, want *TierBadge) {
	t.Helper()
	raw, err := pageFuncs("en", nil)["hudJSON"].(func(HUDView) (template.JS, error))(hud)
	if err != nil {
		t.Fatal(err)
	}
	var hudWire struct {
		Roots []json.RawMessage `json:"roots"`
	}
	if err = json.Unmarshal([]byte(raw), &hudWire); err != nil {
		t.Fatal(err)
	}
	b := hudWire.Roots[0]
	var wire map[string]any
	if err = json.Unmarshal(b, &wire); err != nil {
		t.Fatal(err)
	}
	if slug == "" {
		if _, ok := wire["tier_bundle"]; ok {
			t.Fatalf("empty provenance: %s", b)
		}
	}
	if want == nil {
		if _, ok := wire["badge"]; ok {
			t.Fatalf("HUD JSON unexpected badge: %s", b)
		}
		return
	}
	got, ok := wire["badge"].(map[string]any)
	if !ok {
		t.Fatalf("HUD JSON missing badge: %s", b)
	}
	assertOptField := func(key, expected string) {
		val, exists := got[key]
		if expected == "" {
			if exists {
				t.Fatalf("HUD JSON %s must be omitted for %+v: %s", key, want, b)
			}
			return
		}
		if !exists || val != expected {
			t.Fatalf("HUD JSON %s = %v (%v), want %q: %s", key, val, exists, expected, b)
		}
	}
	assertOptField("text", want.Text)
	assertOptField("color", want.Color)
	assertOptField("fg", want.FG)
	if size != "" && wire["tier_bundle_tier"] != size {
		t.Fatalf("HUD JSON tier_bundle_tier = %v, want %q: %s", wire["tier_bundle_tier"], size, b)
	}
}

func assertBadgeCarriers(t *testing.T, row RailRow, v SessionView, slug, size string, want *TierBadge) {
	t.Helper()
	for _, carrier := range []struct {
		name string
		data any
	}{
		{"rrow", row}, {"session-hover", row}, {"composerpills", v}, {"agent", v.Tree.Agents[0]}, {"r-tree", v},
	} {
		out := renderNamed(t, carrier.name, carrier.data)
		if strings.Contains(out, "ZgotmplZ") {
			t.Fatalf("%s CSS escaped: %s", carrier.name, out)
		}
		if want == nil {
			for _, attr := range []string{`data-tier-bundle=`, `data-tier-bundle-tier=`, `data-hb-text=`, `data-hb-bg=`, `--hb-bg:`, `--hb-fg:`} {
				if strings.Contains(out, attr) {
					t.Fatalf("%s unexpected %s: %s", carrier.name, attr, out)
				}
			}
			continue
		}
		harness := "codex"
		if carrier.name == "agent" || carrier.name == "r-tree" {
			harness = "claude"
		}
		contains(t, carrier.name, out, `data-h="`+harness+`"`, `data-tier-bundle="`+slug+`"`, `title="`+slug+` bundle · runs on `+harness+`"`)
		if size != "" {
			contains(t, carrier.name, out, `data-tier-bundle-tier="`+size+`"`)
		} else if strings.Contains(out, `data-tier-bundle-tier=`) {
			t.Fatalf("%s unexpected data-tier-bundle-tier: %s", carrier.name, out)
		}
		if want.Text != "" {
			contains(t, carrier.name, out, `data-hb-text="`+want.Text+`"`)
		} else if strings.Contains(out, `data-hb-text=`) {
			t.Fatalf("%s unexpected data-hb-text: %s", carrier.name, out)
		}
		if want.Color != "" {
			contains(t, carrier.name, out, `data-hb-bg="1"`, `style="--hb-bg:`+want.Color+`;--hb-fg:`+want.FG+`"`)
		} else {
			for _, attr := range []string{`data-hb-bg=`, `--hb-bg:`, `--hb-fg:`} {
				if strings.Contains(out, attr) {
					t.Fatalf("%s unexpected %s: %s", carrier.name, attr, out)
				}
			}
		}
	}
}

func TestTierBadgeProjectionsAndCarriers(t *testing.T) {
	for _, tc := range []struct {
		name, slug, size string
		badges           tierBadgeMap
		want             *TierBadge
	}{
		{"present", "work", "", badgeTestMap(), &TierBadge{Text: "A2", Color: "#123456", FG: "#ffffff"}},
		{"empty", "", "", badgeTestMap(), nil},
		{"deleted-or-renamed", "gone", "", badgeTestMap(), nil},
		{"invalid", "invalid", "", badgeTestMap(), nil},
		{"partial-text-only-harness", "multi", "medium", badgeSlotTestMap(), &TierBadge{Text: "DF"}},
		{"partial-color-only-custom", "tieronly", "small", badgeSlotTestMap(), &TierBadge{Color: "#223344", FG: "#ffffff"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Registration{ReplyID: "lead", Harness: "codex", Hosted: true, HeartbeatAt: stampFor(testNow)}
			row := railRow(railInput{Session: Session{Registration: reg}, AgentMeta: railHistoryMeta{"lead": {TierBundle: tc.slug, TierBundleTier: tc.size}}, Badges: tc.badges}, true, testNow)
			if row.TierBundle != tc.slug || row.TierBundleTier != tc.size {
				t.Fatalf("rail provenance: %+v", row)
			}
			assertBadgeEqual(t, "rail", row.Badge, tc.want)
			snap := &wslive.Snapshot{Adapter: "codex", UpdatedAt: testNow.UnixMilli(), HeartbeatMs: 30000,
				Agents: []wslive.Agent{{ID: "worker", Harness: "claude", TierBundle: tc.slug, TierBundleTier: tc.size, Status: wslive.StatusRunning}}}
			v := buildSessionView(pageInputs{Session: Session{Registration: reg}, TierBundle: tc.slug, TierBundleTier: tc.size, Badges: tc.badges, Snapshot: snap, Lookup: sessionLookup{harnesses: hudTestHarnesses()}, Now: testNow})
			if v.TierBundle != tc.slug || v.TierBundleTier != tc.size {
				t.Fatalf("session provenance: %+v", v)
			}
			assertBadgeEqual(t, "session", v.Badge, tc.want)
			if len(v.Tree.Agents) != 1 {
				t.Fatalf("agent: %+v", v.Tree.Agents)
			}
			assertBadgeEqual(t, "agent", v.Tree.Agents[0].Badge, tc.want)
			node := v.Tree.HUD.Roots[0]
			if node.TierBundle != tc.slug || node.TierBundleTier != tc.size || node.Harness != "claude" {
				t.Fatalf("hud: %+v", node)
			}
			assertBadgeEqual(t, "hud", node.Badge, tc.want)
			assertBadgeCarriers(t, row, v, tc.slug, tc.size, tc.want)
			assertHUDJSONBadge(t, v.Tree.HUD, tc.slug, tc.size, tc.want)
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
				"small":   {Mode: "custom", Color: "#eeeeee"},
				"medium":  {Mode: "harness"},
				"large":   {Mode: "inherit"},
				"broken":  {Mode: "custom", Color: "bad"},
				"unknown": {Mode: "bogus"},
			},
		},
		"tieronly": {
			Slots: map[string]wsconfig.TierRoutingTierBadge{
				"small":  {Mode: "custom", Color: "#223344"},
				"medium": {Mode: "harness"},
				"large":  {Mode: "inherit"},
				"broken": {Mode: "custom", Color: "bad"},
			},
		},
		"malformedbundle": {
			TierRoutingBadge: wsconfig.TierRoutingBadge{Text: "<x", Color: "red"},
			Slots: map[string]wsconfig.TierRoutingTierBadge{
				"small":  {Mode: "custom", Color: "#223344"},
				"medium": {Mode: "harness"},
			},
		},
	}
}

func TestTierBadgePrecedenceMatrix(t *testing.T) {
	badges := badgeSlotTestMap()
	bundleDefault := &TierBadge{Text: "DF", Color: "#123456", FG: "#ffffff"}
	for _, tc := range []struct {
		name             string
		slug, size, harn string
		want             *TierBadge
	}{
		// 6-case matrix: bundle set
		{"set_inherit_explicit", "multi", "large", "claude", bundleDefault},
		{"set_inherit_omitted_slot", "multi", "xlarge", "claude", bundleDefault},
		{"set_inherit_empty_size", "multi", "", "claude", bundleDefault},
		{"set_harness_keeps_bundle_text_only", "multi", "medium", "claude", &TierBadge{Text: "DF"}},
		{"set_harness_empty_harness_falls_back", "multi", "medium", "", bundleDefault},
		{"set_custom_keeps_bundle_text_with_slot_bg", "multi", "small", "claude", &TierBadge{Text: "DF", Color: "#eeeeee", FG: "#000000"}},
		// 6-case matrix: bundle unset
		{"unset_inherit_explicit_nil", "tieronly", "large", "codex", nil},
		{"unset_inherit_omitted_slot_nil", "tieronly", "xlarge", "codex", nil},
		{"unset_inherit_empty_size_nil", "tieronly", "", "codex", nil},
		{"unset_harness_with_harness_nil", "tieronly", "medium", "codex", nil},
		{"unset_harness_without_harness_nil", "tieronly", "medium", "", nil},
		{"unset_custom_emits_bg_and_fg_without_text", "tieronly", "small", "codex", &TierBadge{Color: "#223344", FG: "#ffffff"}},
		// Fallbacks for malformed / unknown entries
		{"set_invalid_custom_falls_back_to_bundle", "multi", "broken", "claude", bundleDefault},
		{"set_unknown_mode_falls_back_to_bundle", "multi", "unknown", "claude", bundleDefault},
		{"unset_invalid_custom_nil", "tieronly", "broken", "codex", nil},
		{"malformed_bundle_custom_slot_omits_bad_text", "malformedbundle", "small", "codex", &TierBadge{Color: "#223344", FG: "#ffffff"}},
		{"malformed_bundle_harness_slot_nil", "malformedbundle", "medium", "codex", nil},
		{"malformed_bundle_omitted_slot_nil", "malformedbundle", "xlarge", "codex", nil},
		{"unknown_slug_nil", "missing", "small", "claude", nil},
		{"empty_slug_nil", "", "small", "claude", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertBadgeEqual(t, tc.name, resolveTierBadge(tc.slug, tc.size, tc.harn, badges), tc.want)
		})
	}
}

func TestTierBadgeSlotPropagationAndSameSlugTransitions(t *testing.T) {
	badges := badgeSlotTestMap()
	reg := Registration{ReplyID: "lead", Harness: "codex", Hosted: true, HeartbeatAt: stampFor(testNow)}
	bundleDefault := &TierBadge{Text: "DF", Color: "#123456", FG: "#ffffff"}
	for _, tc := range []struct {
		name string
		slug string
		size string
		want *TierBadge
	}{
		{"set_custom_slot", "multi", "small", &TierBadge{Text: "DF", Color: "#eeeeee", FG: "#000000"}},
		{"set_harness_slot", "multi", "medium", &TierBadge{Text: "DF"}},
		{"set_inherit_slot", "multi", "large", bundleDefault},
		{"set_omitted_slot", "multi", "xlarge", bundleDefault},
		{"set_missing_size", "multi", "", bundleDefault},
		{"unset_custom_slot", "tieronly", "small", &TierBadge{Color: "#223344", FG: "#ffffff"}},
		{"unset_harness_slot", "tieronly", "medium", nil},
		{"unset_inherit_slot", "tieronly", "large", nil},
		{"unset_missing_size", "tieronly", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := railRow(railInput{
				Session:   Session{Registration: reg},
				AgentMeta: railHistoryMeta{"lead": {TierBundle: tc.slug, TierBundleTier: tc.size}},
				Badges:    badges,
			}, true, testNow)
			if row.TierBundle != tc.slug || row.TierBundleTier != tc.size {
				t.Fatalf("rail provenance = %+v", row)
			}
			assertBadgeEqual(t, "rail", row.Badge, tc.want)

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
			if v.TierBundle != tc.slug || v.TierBundleTier != tc.size {
				t.Fatalf("session provenance = %+v", v)
			}
			assertBadgeEqual(t, "session", v.Badge, tc.want)
			if len(v.Tree.Agents) != 1 {
				t.Fatalf("agent = %+v", v.Tree.Agents)
			}
			assertBadgeEqual(t, "agent", v.Tree.Agents[0].Badge, tc.want)
			node := v.Tree.HUD.Roots[0]
			if node.TierBundle != tc.slug || node.TierBundleTier != tc.size {
				t.Fatalf("hud provenance = %+v", node)
			}
			assertBadgeEqual(t, "hud", node.Badge, tc.want)
			assertBadgeCarriers(t, row, v, tc.slug, tc.size, tc.want)
			assertHUDJSONBadge(t, v.Tree.HUD, tc.slug, tc.size, tc.want)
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
	m.Slots["small"] = wsconfig.TierRoutingTierBadge{Mode: "custom", Color: "#abcdef"}
	updated["multi"] = m
	current.Store(updated)
	c.get(opts, testNow.Add(60*time.Second))
	waitBadgeCache(t, &c)
	rev2 := c.revision()
	if rev2 <= rev1 {
		t.Fatalf("changed slot did not advance rev: %d -> %d", rev1, rev2)
	}

	// Warm multi-row projection and render across all 4 DOM states performs zero file I/O.
	r := pageReader{badges: &c, now: func() time.Time { return testNow.Add(61 * time.Second) }}
	renderNamed(t, "session-hover", RailRow{})
	badges := r.badgeSnapshot()
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 40; i++ {
		slug, size := "multi", "small"
		switch i % 5 {
		case 1:
			slug, size = "multi", "medium"
		case 2:
			slug, size = "multi", "large"
		case 3:
			slug, size = "tieronly", "small"
		case 4:
			slug, size = "tieronly", "medium"
		}
		id := fmt.Sprintf("slot-row-%d", i)
		row := railRow(railInput{
			Session:   Session{Registration: Registration{ReplyID: id, Harness: "codex"}},
			AgentMeta: railHistoryMeta{id: {TierBundle: slug, TierBundleTier: size}},
			Badges:    badges,
		}, false, testNow)
		out := renderNamed(t, "rrow", row)
		switch i % 5 {
		case 0:
			contains(t, "multi/small", out, `data-hb-text="DF"`, `data-hb-bg="1"`, `style="--hb-bg:#abcdef;--hb-fg:#000000"`)
		case 1:
			contains(t, "multi/medium", out, `data-hb-text="DF"`)
			if strings.Contains(out, `data-hb-bg=`) || strings.Contains(out, `--hb-bg:`) {
				t.Fatalf("medium harness slot emitted custom bg: %s", out)
			}
		case 2:
			contains(t, "multi/large", out, `data-hb-text="DF"`, `data-hb-bg="1"`, `style="--hb-bg:#123456;--hb-fg:#ffffff"`)
		case 3:
			contains(t, "tieronly/small", out, `data-hb-bg="1"`, `style="--hb-bg:#223344;--hb-fg:#ffffff"`)
			if strings.Contains(out, `data-hb-text=`) {
				t.Fatalf("tieronly custom emitted text: %s", out)
			}
		case 4:
			if strings.Contains(out, `data-hb-text=`) || strings.Contains(out, `data-hb-bg=`) {
				t.Fatalf("tieronly harness emitted badge attrs: %s", out)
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
	for _, tc := range []struct {
		name   string
		action string
		value  string
	}{
		{"set_custom", "set", `{"multi":{"small":{"mode":"custom","color":"#abcdef"}}}`},
		{"set_harness", "set", `{"multi":{"small":{"mode":"harness"}}}`},
		{"reset", "reset", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := authFixture(t)
			d.config = settingsTestBackend(t)
			resolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
			graph := json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, graph, wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingTierBadges, json.RawMessage(`{"multi":{"small":{"mode":"custom","color":"#123456"}}}`), wsconfig.ScopeGlobal); err != nil {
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
			if tc.action == "set" {
				body = fmt.Sprintf(`{"scope":"global","key":%q,"value":%s,"revision":%q}`, wsconfig.ItemAgentTierRoutingTierBadges, tc.value, rev)
			} else {
				body = fmt.Sprintf(`{"scope":"global","key":%q,"revision":%q}`, wsconfig.ItemAgentTierRoutingTierBadges, rev)
			}
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+tc.action, body, "http://127.0.0.1:43210")
			if got.Code != 200 {
				t.Fatalf("%s %d %s", tc.name, got.Code, got.Body.String())
			}
			d.tierBadges.mu.Lock()
			defer d.tierBadges.mu.Unlock()
			if d.tierBadges.badges != nil || !d.tierBadges.next.IsZero() {
				t.Fatalf("%s did not invalidate tier badge cache", tc.name)
			}
		})
	}
}
