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

func badgeTestMap() wsconfig.TierRoutingBadges {
	return wsconfig.TierRoutingBadges{"work": {Text: "A2", Color: "#123456"}, "invalid": {Text: "<x", Color: "red"}}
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
	row = RailRow{Harness: "codex", TierBundle: `bad"><script>alert(1)</script>`, Badge: resolveTierBadge("work", badgeTestMap())}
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
	c := tierBadgeCache{load: func(wsconfig.Options) wsconfig.TierRoutingBadges { calls.Add(1); return badgeTestMap() }}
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
	current.Store(wsconfig.TierRoutingBadges{})
	c := tierBadgeCache{load: func(wsconfig.Options) wsconfig.TierRoutingBadges {
		return current.Load().(wsconfig.TierRoutingBadges)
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
	c := tierBadgeCache{load: func(wsconfig.Options) wsconfig.TierRoutingBadges { close(entered); <-release; return badgeTestMap() }}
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
	c := tierBadgeCache{load: func(wsconfig.Options) wsconfig.TierRoutingBadges { calls.Add(1); return badgeTestMap() }}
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
	c := tierBadgeCache{load: func(wsconfig.Options) wsconfig.TierRoutingBadges {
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
