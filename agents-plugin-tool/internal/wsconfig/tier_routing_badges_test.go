package wsconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTierRoutingBadgesParseAndRead(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, ``, `{"budget":{"text":"A2","color":"#aB09Ff"}}`} {
		if _, err := ParseTierRoutingBadges(json.RawMessage(raw)); err != nil {
			t.Errorf("valid %s: %v", raw, err)
		}
	}
	for _, raw := range []string{
		`[]`, `1`, `"bad"`, `{"Bad":{"text":"AB","color":"#ffffff"}}`, `{"bad--slug":{"text":"AB","color":"#ffffff"}}`,
		`{"bad":{"text":"A","color":"#ffffff"}}`, `{"bad":{"text":"ABC","color":"#ffffff"}}`, `{"bad":{"text":"é2","color":"#ffffff"}}`,
		`{"bad":{"text":"A!","color":"#ffffff"}}`, `{"bad":{"text":"AB","color":"red"}}`, `{"bad":{"text":"AB","color":"#fff"}}`,
		`{"bad":{"text":"AB","color":"#gggggg"}}`, `{"bad":{"text":"AB"}}`, `{"bad":null}`, `{"bad":{"text":"AB","color":"#ffffff","future":1}}`,
	} {
		if _, err := ParseTierRoutingBadges(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	raw := json.RawMessage(`{"good":{"text":"A9","color":"#FFFFFF","future":true},"bad":{"text":"!","color":"#ffffff"},"Bad":{"text":"AB","color":"#ffffff"},"wrong":3}`)
	got := ReadTierRoutingBadges(raw)
	if len(got) != 1 || got["good"] != (TierRoutingBadge{"A9", "#FFFFFF"}) {
		t.Fatalf("forgiving reader = %+v", got)
	}
	for _, raw := range []string{`null`, `[]`, `no json`} {
		if len(ReadTierRoutingBadges(json.RawMessage(raw))) != 0 {
			t.Errorf("bad reader %s", raw)
		}
	}
	for bg, want := range map[string]string{"#ffffff": "#000000", "#000000": "#ffffff", "#777777": "#000000", "#3b7be8": "#000000"} {
		if got := (TierRoutingBadge{Color: bg}).Foreground(); got != want {
			t.Errorf("%s foreground=%s want %s", bg, got, want)
		}
		lum := tierBadgeLuminance(bg)
		ratio := (lum + 0.05) / 0.05
		if want == "#ffffff" {
			ratio = 1.05 / (lum + 0.05)
		}
		if ratio < 4.5 {
			t.Errorf("contrast for %s=%f", bg, ratio)
		}
	}
}

func TestSyncTierRoutingBadges(t *testing.T) {
	old := `{"bundles":{"old":{"harness":"codex","model":"m"},"kept":{"harness":"codex","model":"m"}}}`
	next := `{"bundles":{"new":{"harness":"codex","model":"m"},"kept":{"harness":"codex","model":"m"}}}`
	badges := `{"old":{"text":"OL","color":"#123456","future":42},"new":{"text":"XX","color":"#ffffff"},"kept":{"text":"OK","color":"#000000"},"orphan":{"text":"OR","color":"#ffffff"}}`
	for _, tc := range []struct {
		name, prior, next, badges string
		rename                    *TierBundleRename
		want                      string
	}{
		{"prune", old, next, badges, nil, `{"kept":{"text":"OK","color":"#000000"}}`},
		{"rename overwrites and preserves raw fields", old, next, badges, &TierBundleRename{"old", "new"}, `{"kept":{"text":"OK","color":"#000000"},"new":{"text":"OL","color":"#123456","future":42}}`},
		{"recreated orphan", `{}`, next, `{"new":{"text":"OR","color":"#000000"}}`, nil, ``},
		{"invalid prior skips orphan pass", `[]`, next, `{"new":{"text":"NW","color":"#000000"}}`, nil, `{"new":{"text":"NW","color":"#000000"}}`},
		{"invalid new is no-op", old, `[]`, badges, nil, badges},
		{"reset removes key", old, ``, badges, nil, ``},
		{"empty removes key", old, next, `{}`, nil, ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(tc.next), ItemAgentTierRoutingBadges: json.RawMessage(tc.badges)}
			SyncTierRoutingBadges(cfg, json.RawMessage(tc.prior), tc.rename)
			raw, ok := cfg[ItemAgentTierRoutingBadges]
			if tc.want == "" {
				if ok {
					t.Fatalf("key retained: %s", raw)
				}
				return
			}
			var got, want any
			if json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(tc.want), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got=%s want=%s", raw, tc.want)
			}
		})
	}
	cfg := map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(next)}
	SyncTierRoutingBadges(cfg, nil, nil)
	if _, ok := cfg[ItemAgentTierRoutingBadges]; ok {
		t.Fatal("created absent badges")
	}
	// Badges stored with no routing key (older binary reset or external edit)
	// are orphans: recreating their slug must not inherit them.
	cfg = map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(next), ItemAgentTierRoutingBadges: json.RawMessage(`{"new":{"text":"OR","color":"#000000"}}`)}
	SyncTierRoutingBadges(cfg, nil, nil)
	if raw, ok := cfg[ItemAgentTierRoutingBadges]; ok {
		t.Fatalf("absent prior kept orphan: %s", raw)
	}
}

func TestSetGlobalTierRoutingIfPrunesBadgesWithoutPriorRouting(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	path, err := r.StructuredScopePath(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updateConfigFile(path, func(cfg *Config) error {
		cfg.StructuredOverrides = map[string]json.RawMessage{ItemAgentTierRoutingBadges: json.RawMessage(`{"budget":{"text":"B2","color":"#123456"}}`)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetGlobalTierRoutingIf(json.RawMessage(`{"bundles":{"budget":{"harness":"codex","model":"m"}}}`), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRoutingBadges]; ok {
		t.Fatalf("recreated bundle inherited orphan badge: %s", raw)
	}
}

func TestTierRoutingBadgesWriters(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	old := json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"m"}}}`)
	next := json.RawMessage(`{"bundles":{"new":{"harness":"codex","model":"m"}}}`)
	badge := json.RawMessage(`{"old":{"text":"AB","color":"#123456"}}`)
	load := func() Config {
		t.Helper()
		cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	seed := func() {
		t.Helper()
		if err := r.SetStructured(ItemAgentTierRouting, old, ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		if err := r.SetStructured(ItemAgentTierRoutingBadges, badge, ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	seed()
	for _, scope := range []Scope{ScopeProject, ScopeRepo, ScopeSession} {
		if err := r.SetStructured(ItemAgentTierRoutingBadges, badge, scope); err == nil {
			t.Errorf("accepted %s set", scope)
		}
		if err := r.UnsetStructured(ItemAgentTierRoutingBadges, scope); err == nil {
			t.Errorf("accepted %s reset", scope)
		}
	}
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(`{"nodes":{"mine":{}}}`), ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got := ReadTierRoutingBadges(load().StructuredOverrides[ItemAgentTierRoutingBadges]); len(got) != 1 {
		t.Fatal("project write touched Global badges")
	}
	if err := r.SetStructured(ItemAgentTierRoutingBadges, json.RawMessage(`{"missing":{"text":"NO","color":"#000000"}}`), ScopeGlobal); err == nil {
		t.Fatal("accepted missing bundle")
	}
	before := load()
	rev := TierRoutingRevision(before)
	refused := errors.New("refused")
	if err := r.SetGlobalTierRoutingIf(next, json.RawMessage(`{"new":{"text":"NW","color":"#abcdef"}}`), &TierBundleRename{"old", "new"}, func(cfg Config) error {
		if TierRoutingRevision(cfg) != rev {
			t.Error("wrong in-lock snapshot")
		}
		return refused
	}); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, load()) {
		t.Fatal("failed precondition wrote data")
	}
	if err := r.SetGlobalTierRoutingIf(next, nil, &TierBundleRename{"old", "new"}, TierRoutingAt(rev)); err != nil {
		t.Fatal(err)
	}
	if got := ReadTierRoutingBadges(load().StructuredOverrides[ItemAgentTierRoutingBadges]); len(got) != 1 || got["new"].Text != "AB" {
		t.Fatalf("rename=%v", got)
	}
	if err := r.SetGlobalTierRoutingIf(old, badge, nil, TierRoutingAt(rev)); !errors.Is(err, ErrTierRoutingStale) {
		t.Fatalf("stale=%v", err)
	}
	if got := load(); !strings.Contains(string(got.StructuredOverrides[ItemAgentTierRouting]), `"new"`) {
		t.Fatal("stale write changed graph")
	}
	replacement := json.RawMessage(`{"new":{"text":"R2","color":"#654321"}}`)
	if err := r.SetGlobalTierRoutingIf(next, replacement, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := ReadTierRoutingBadges(load().StructuredOverrides[ItemAgentTierRoutingBadges]); got["new"].Text != "R2" {
		t.Fatal(got)
	}
	before = load()
	if err := r.SetGlobalTierRoutingIf(old, replacement, nil, nil); err == nil {
		t.Fatal("accepted badges for previous graph")
	}
	if !reflect.DeepEqual(before, load()) {
		t.Fatal("invalid replacement wrote graph")
	}
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(`{}`), ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if load().StructuredOverrides[ItemAgentTierRoutingBadges] != nil {
		t.Fatal("delete did not prune")
	}
	seed()
	if err := r.UnsetStructured(ItemAgentTierRouting, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if load().StructuredOverrides[ItemAgentTierRoutingBadges] != nil {
		t.Fatal("reset did not prune")
	}
	seed()
	if err := r.SetGlobalTierRoutingIf(old, json.RawMessage(`{}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	if load().StructuredOverrides[ItemAgentTierRoutingBadges] != nil {
		t.Fatal("empty replacement retained key")
	}
}

func TestTierRoutingBadgesRevision(t *testing.T) {
	raw := json.RawMessage(`{"nodes":{}}`)
	cfg := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: raw}}
	sum := sha256.Sum256(append([]byte{'='}, raw...))
	want := hex.EncodeToString(sum[:16])
	if got := TierRoutingRevision(cfg); got != want {
		t.Fatalf("legacy revision=%s want %s", got, want)
	}
	cfg.StructuredOverrides[ItemAgentTierRoutingBadges] = json.RawMessage(`{"a":{"text":"AA","color":"#000000"}}`)
	if TierRoutingRevision(cfg) == want {
		t.Fatal("badges absent from revision")
	}
	before := TierRoutingRevision(cfg)
	cfg.StructuredOverrides[ItemAgentTierRoutingBadges] = json.RawMessage(`{"a":{"text":"BB","color":"#000000"}}`)
	if TierRoutingRevision(cfg) == before {
		t.Fatal("badge-only edit did not move revision")
	}
	opts := Options{ConfigHome: t.TempDir()}
	path, _ := GlobalPath(opts)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	stored, err := LoadTierRoutingStored(opts, ScopeGlobal)
	if err != nil || stored.Badges["a"].Text != "BB" || stored.Revision != TierRoutingRevision(cfg) {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}
