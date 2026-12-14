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

func TestTierRoutingTierBadgesValidColor(t *testing.T) {
	for _, good := range []string{"#000000", "#ffffff", "#FFFFFF", "#aB09Ff"} {
		if !ValidTierBadgeColor(good) {
			t.Errorf("ValidTierBadgeColor(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "ffffff", "#fff", "#fffffff", "#gggggg", "red", "#12345g", " #ffffff"} {
		if ValidTierBadgeColor(bad) {
			t.Errorf("ValidTierBadgeColor(%q) = true, want false", bad)
		}
	}
}

func TestTierRoutingTierBadgesParseAndRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want TierRoutingTierBadges
	}{
		{"empty", ``, TierRoutingTierBadges{}},
		{"null", `null`, TierRoutingTierBadges{}},
		{"empty object", `{}`, TierRoutingTierBadges{}},
		{"empty slug omitted", `{"empty":{}}`, TierRoutingTierBadges{}},
		{"inherit only omitted", `{"multi":{"small":{"mode":"inherit"},"medium":{"mode":"inherit"}}}`, TierRoutingTierBadges{}},
		{
			"normalized mixed modes",
			`{"multi":{"small":{"mode":"harness"},"medium":{"mode":"custom","color":"#aB09Ff"},"large":{"mode":"inherit"}},"empty":{}}`,
			TierRoutingTierBadges{
				"multi": {
					"small":  {Mode: "harness"},
					"medium": {Mode: "custom", Color: "#aB09Ff"},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTierRoutingTierBadges(json.RawMessage(tc.raw))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got=%+v want=%+v", got, tc.want)
			}
		})
	}

	for _, bad := range []string{
		`[]`, `1`, `"bad"`,
		`{"Bad":{"small":{"mode":"harness"}}}`,
		`{"bad--slug":{"small":{"mode":"harness"}}}`,
		`{"bad":null}`, `{"bad":[]}`,
		`{"bad":{"Small":{"mode":"harness"}}}`,
		`{"bad":{"huge":{"mode":"harness"}}}`,
		`{"bad":{"small":null}}`, `{"bad":{"small":[]}}`, `{"bad":{"small":{}}}`,
		`{"bad":{"small":{"Mode":"harness"}}}`,
		`{"bad":{"small":{"mode":"Harness"}}}`,
		`{"bad":{"small":{"mode":"Inherit"}}}`,
		`{"bad":{"small":{"mode":"Custom","color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":null}}}`,
		`{"bad":{"small":{"mode":123}}}`,
		`{"bad":{"small":{"mode":"other"}}}`,
		`{"bad":{"small":{"mode":"harness","future":1}}}`,
		`{"bad":{"small":{"mode":"harness","text":null}}}`,
		`{"bad":{"small":{"mode":"harness","text":""}}}`,
		`{"bad":{"small":{"mode":"harness","text":"AB"}}}`,
		`{"bad":{"small":{"mode":"harness","color":null}}}`,
		`{"bad":{"small":{"mode":"harness","color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":"inherit","text":null}}}`,
		`{"bad":{"small":{"mode":"inherit","color":null}}}`,
		`{"bad":{"small":{"mode":"inherit","color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":"inherit","text":"AB","color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":"custom"}}}`,
		`{"bad":{"small":{"mode":"custom","text":"AB"}}}`,
		`{"bad":{"small":{"mode":"custom","text":"AB","color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":"custom","text":"","color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":"custom","Color":"#ffffff"}}}`,
		`{"bad":{"small":{"mode":"custom","color":null}}}`,
		`{"bad":{"small":{"mode":"custom","color":123}}}`,
		`{"bad":{"small":{"mode":"custom","color":"red"}}}`,
		`{"bad":{"small":{"mode":"custom","color":"#fff"}}}`,
		`{"bad":{"small":{"mode":"custom","color":"#gggggg"}}}`,
		`{"bad":{"small":{"mode":"custom","color":"#1234567"}}}`,
		`{"bad":{"small":{"mode":"custom","color":"#ffffff","future":1}}}`,
	} {
		if got, err := ParseTierRoutingTierBadges(json.RawMessage(bad)); err == nil {
			t.Errorf("accepted invalid %s -> %+v", bad, got)
		}
	}

	raw := json.RawMessage(`{
		"good": {
			"small": {"mode":"harness","text":"stale","future":1},
			"medium": {"mode":"custom","text":"A9","color":"#FFFFFF","future":true},
			"large": {"mode":"inherit"},
			"xlarge": {"mode":"custom","text":"!","color":"#abcdef"},
			"huge": {"mode":"harness"}
		},
		"dropcustom": {
			"small": {"mode":"custom","text":"AB"},
			"medium": {"mode":"custom","color":"red"},
			"large": {"mode":"custom","color":"#fff"},
			"xlarge": {"mode":"custom","color":123}
		},
		"Bad": {"small":{"mode":"harness"}},
		"onlybad": {"small":{"mode":"bogus"},"medium":null},
		"wrong": 3
	}`)
	wantRead := TierRoutingTierBadges{
		"good": {
			"small":  {Mode: "harness"},
			"medium": {Mode: "custom", Color: "#FFFFFF"},
			"xlarge": {Mode: "custom", Color: "#abcdef"},
		},
	}
	if got := ReadTierRoutingTierBadges(raw); !reflect.DeepEqual(got, wantRead) {
		t.Fatalf("forgiving reader=%+v want=%+v", got, wantRead)
	}
	for _, bad := range []string{`null`, `[]`, `no json`} {
		if got := ReadTierRoutingTierBadges(json.RawMessage(bad)); len(got) != 0 {
			t.Errorf("bad reader %s -> %+v", bad, got)
		}
	}
}

func TestTierRoutingTierBadgesValidateStoreAndPrune(t *testing.T) {
	routing := json.RawMessage(`{
		"bundles": {
			"multi": {"slots": {"small": {"harness":"codex","model":"m"}, "medium": {"harness":"claude","model":"m"}}},
			"legacy": {"harness":"codex","model":"m"}
		}
	}`)
	for _, bad := range []string{``, `null`, `[]`, `1`} {
		if _, err := ValidateTierRoutingTierBadgesForRouting(json.RawMessage(bad), routing); !errors.Is(err, ErrTierRoutingWrite) {
			t.Errorf("non-object %s err=%v want ErrTierRoutingWrite", bad, err)
		}
	}
	for _, okEmpty := range []string{`{}`, `{"missing":{"small":{"mode":"inherit"}}}`} {
		got, err := ValidateTierRoutingTierBadgesForRouting(json.RawMessage(okEmpty), nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("empty override %s got=%+v err=%v", okEmpty, got, err)
		}
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"missing bundle", `{"absent":{"small":{"mode":"harness"}}}`},
		{"legacy single-slot bundle", `{"legacy":{"small":{"mode":"harness"}}}`},
		{"missing slot on multi bundle", `{"multi":{"large":{"mode":"harness"}}}`},
		{"invalid routing with nonempty override", `{"multi":{"small":{"mode":"harness"}}}`},
	} {
		r := routing
		if tc.name == "invalid routing with nonempty override" {
			r = json.RawMessage(`[]`)
		}
		if _, err := ValidateTierRoutingTierBadgesForRouting(json.RawMessage(tc.raw), r); !errors.Is(err, ErrTierRoutingWrite) {
			t.Errorf("%s: err=%v want ErrTierRoutingWrite", tc.name, err)
		}
	}

	structured := map[string]json.RawMessage{ItemAgentTierRouting: routing}
	validRaw := json.RawMessage(`{"multi":{"small":{"mode":"harness"},"medium":{"mode":"inherit"}},"empty":{}}`)
	if err := StoreTierRoutingTierBadges(structured, validRaw); err != nil {
		t.Fatalf("store valid: %v", err)
	}
	stored, err := ParseTierRoutingTierBadges(structured[ItemAgentTierRoutingTierBadges])
	if err != nil || len(stored) != 1 || len(stored["multi"]) != 1 || stored["multi"]["small"].Mode != "harness" {
		t.Fatalf("normalized stored=%s err=%v", structured[ItemAgentTierRoutingTierBadges], err)
	}
	if err := StoreTierRoutingTierBadges(structured, json.RawMessage(`{"multi":{"large":{"mode":"harness"}}}`)); !errors.Is(err, ErrTierRoutingWrite) {
		t.Fatalf("invalid store err=%v", err)
	}
	if _, ok := structured[ItemAgentTierRoutingTierBadges]; !ok {
		t.Fatal("failed store mutated structured")
	}
	if err := StoreTierRoutingTierBadges(structured, json.RawMessage(`{"multi":{"small":{"mode":"custom","text":"AB","color":"#aB09Ff"}}}`)); !errors.Is(err, ErrTierRoutingWrite) {
		t.Fatalf("legacy text store err=%v", err)
	}
	if err := StoreTierRoutingTierBadges(structured, json.RawMessage(`{"multi":{"small":{"mode":"custom","color":"#aB09Ff"},"medium":{"mode":"inherit"}}}`)); err != nil {
		t.Fatalf("store custom: %v", err)
	}
	if storedCustom, err := ParseTierRoutingTierBadges(structured[ItemAgentTierRoutingTierBadges]); err != nil || storedCustom["multi"]["small"] != (TierRoutingTierBadge{Mode: "custom", Color: "#aB09Ff"}) {
		t.Fatalf("normalized custom stored=%s err=%v", structured[ItemAgentTierRoutingTierBadges], err)
	}
	if err := StoreTierRoutingTierBadges(structured, json.RawMessage(`{"multi":{"small":{"mode":"inherit"}}}`)); err != nil {
		t.Fatalf("inherit-only store: %v", err)
	}
	if _, ok := structured[ItemAgentTierRoutingTierBadges]; ok {
		t.Fatalf("inherit-only left key: %s", structured[ItemAgentTierRoutingTierBadges])
	}

	var nilBadges TierRoutingTierBadges
	nilBadges.Prune(nil)
	badges := TierRoutingTierBadges{
		"multi":   {"small": {Mode: "harness"}, "large": {Mode: "harness"}},
		"legacy":  {"small": {Mode: "harness"}},
		"missing": {"small": {Mode: "harness"}},
		"dropped": {"xlarge": {Mode: "harness"}},
	}
	badges.Prune(map[string]TierBundle{
		"multi":   {Slots: map[string]TierSlot{"small": {Harness: "codex", Model: "m"}}},
		"legacy":  {Harness: "codex", Model: "m"},
		"dropped": {Slots: map[string]TierSlot{"small": {Harness: "codex", Model: "m"}}},
	})
	wantPruned := TierRoutingTierBadges{"multi": {"small": {Mode: "harness"}}}
	if !reflect.DeepEqual(badges, wantPruned) {
		t.Fatalf("pruned=%+v want=%+v", badges, wantPruned)
	}
}

func TestTierRoutingTierBadgesSyncAndOldWriterT0(t *testing.T) {
	multiTwo := `{"bundles":{"old":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"kept":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}}}}`
	multiNext := `{"bundles":{"new":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"kept":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`
	rawNoop := `{"kept":{"small":{"mode":"custom","text":"OK","color":"#000000","future":42}}}`
	cfg := map[string]json.RawMessage{
		ItemAgentTierRouting:           json.RawMessage(multiTwo),
		ItemAgentTierRoutingBadges:     json.RawMessage(`{"kept":{"text":"KP","color":"#111111","future":9}}`),
		ItemAgentTierRoutingTierBadges: json.RawMessage(rawNoop),
	}
	SyncTierRoutingBadges(cfg, json.RawMessage(multiTwo), nil)
	if string(cfg[ItemAgentTierRoutingTierBadges]) != rawNoop {
		t.Fatalf("no-op rewrote raw bytes: got=%s want=%s", cfg[ItemAgentTierRoutingTierBadges], rawNoop)
	}

	tierBadges := `{"old":{"small":{"mode":"custom","text":"OL","color":"#123456","future":42}},"new":{"small":{"mode":"harness"}},"kept":{"small":{"mode":"harness","future":7},"medium":{"mode":"custom","color":"#ffffff"}},"orphan":{"small":{"mode":"harness"}}}`
	bundleBadges := `{"old":{"text":"OB","color":"#123456","future":1},"kept":{"text":"KB","color":"#000000"},"orphan":{"text":"OR","color":"#ffffff"}}`
	cfg = map[string]json.RawMessage{
		ItemAgentTierRouting:           json.RawMessage(multiNext),
		ItemAgentTierRoutingBadges:     json.RawMessage(bundleBadges),
		ItemAgentTierRoutingTierBadges: json.RawMessage(tierBadges),
	}
	SyncTierRoutingBadges(cfg, json.RawMessage(multiTwo), &TierBundleRename{From: "old", To: "new"})
	wantTier := `{"new":{"small":{"mode":"custom","text":"OL","color":"#123456","future":42}},"kept":{"small":{"mode":"harness","future":7}}}`
	var gotAny, wantAny any
	if json.Unmarshal(cfg[ItemAgentTierRoutingTierBadges], &gotAny) != nil || json.Unmarshal([]byte(wantTier), &wantAny) != nil || !reflect.DeepEqual(gotAny, wantAny) {
		t.Fatalf("sync/rename tier=%s want=%s", cfg[ItemAgentTierRoutingTierBadges], wantTier)
	}
	wantSyncedRead := TierRoutingTierBadges{
		"new":  {"small": {Mode: "custom", Color: "#123456"}},
		"kept": {"small": {Mode: "harness"}},
	}
	if gotRead := ReadTierRoutingTierBadges(cfg[ItemAgentTierRoutingTierBadges]); !reflect.DeepEqual(gotRead, wantSyncedRead) {
		t.Fatalf("read synced legacy=%+v want=%+v", gotRead, wantSyncedRead)
	}
	if !strings.Contains(string(cfg[ItemAgentTierRoutingBadges]), `"future":1`) {
		t.Fatalf("sibling bundle badge lost unknown field: %s", cfg[ItemAgentTierRoutingBadges])
	}

	// Old writer removed medium slot or whole bundle, then new writer recreates it.
	priorOldRemovedSlot := `{"bundles":{"b":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`
	nextRecreatedSlot := `{"bundles":{"b":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}}}}`
	cfg = map[string]json.RawMessage{
		ItemAgentTierRouting:           json.RawMessage(nextRecreatedSlot),
		ItemAgentTierRoutingTierBadges: json.RawMessage(`{"b":{"small":{"mode":"harness","future":3},"medium":{"mode":"custom","color":"#123456"}},"recreated":{"small":{"mode":"harness"}}}`),
	}
	SyncTierRoutingBadges(cfg, json.RawMessage(priorOldRemovedSlot), nil)
	wantRecreated := `{"b":{"small":{"mode":"harness","future":3}}}`
	gotAny, wantAny = nil, nil
	if json.Unmarshal(cfg[ItemAgentTierRoutingTierBadges], &gotAny) != nil || json.Unmarshal([]byte(wantRecreated), &wantAny) != nil || !reflect.DeepEqual(gotAny, wantAny) {
		t.Fatalf("recreated slot retained orphan=%s want=%s", cfg[ItemAgentTierRoutingTierBadges], wantRecreated)
	}

	// Old writer downgraded bundle to legacy, then new writer restores multi-tier slots.
	priorLegacy := `{"bundles":{"b":{"harness":"codex","model":"m"}}}`
	cfg = map[string]json.RawMessage{
		ItemAgentTierRouting:           json.RawMessage(nextRecreatedSlot),
		ItemAgentTierRoutingTierBadges: json.RawMessage(`{"b":{"small":{"mode":"harness"}}}`),
	}
	SyncTierRoutingBadges(cfg, json.RawMessage(priorLegacy), nil)
	if _, ok := cfg[ItemAgentTierRoutingTierBadges]; ok {
		t.Fatalf("legacy->multi retained orphan=%s", cfg[ItemAgentTierRoutingTierBadges])
	}

	// Post-pass drops multi->legacy downgrade and routing reset.
	cfg = map[string]json.RawMessage{
		ItemAgentTierRouting:           json.RawMessage(priorLegacy),
		ItemAgentTierRoutingTierBadges: json.RawMessage(`{"b":{"small":{"mode":"harness"}}}`),
	}
	SyncTierRoutingBadges(cfg, json.RawMessage(nextRecreatedSlot), nil)
	if _, ok := cfg[ItemAgentTierRoutingTierBadges]; ok {
		t.Fatalf("multi->legacy retained key=%s", cfg[ItemAgentTierRoutingTierBadges])
	}

	// Invalid prior skips orphan pass; invalid new leaves key untouched.
	cfg = map[string]json.RawMessage{
		ItemAgentTierRouting:           json.RawMessage(nextRecreatedSlot),
		ItemAgentTierRoutingTierBadges: json.RawMessage(`{"b":{"small":{"mode":"harness"}}}`),
	}
	SyncTierRoutingBadges(cfg, json.RawMessage(`[]`), nil)
	if _, ok := cfg[ItemAgentTierRoutingTierBadges]; !ok {
		t.Fatal("invalid prior dropped entries")
	}
	cfg[ItemAgentTierRouting] = json.RawMessage(`[]`)
	SyncTierRoutingBadges(cfg, json.RawMessage(nextRecreatedSlot), nil)
	if _, ok := cfg[ItemAgentTierRoutingTierBadges]; !ok {
		t.Fatal("invalid new routing modified key")
	}
}

func TestTierRoutingTierBadgesWritersSnapshotAndRevision(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	old := json.RawMessage(`{"bundles":{"old":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`)
	next := json.RawMessage(`{"bundles":{"new":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`)
	oldTier := json.RawMessage(`{"old":{"small":{"mode":"custom","color":"#123456"},"medium":{"mode":"inherit"}}}`)
	load := func() Config {
		t.Helper()
		cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	if err := r.SetStructured(ItemAgentTierRouting, old, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := r.SetStructured(ItemAgentTierRoutingTierBadges, json.RawMessage(`{"old":{"small":{"mode":"custom","text":"AB","color":"#123456"}}}`), ScopeGlobal); !errors.Is(err, ErrTierRoutingWrite) {
		t.Fatalf("accepted legacy text write err=%v", err)
	}
	if err := r.SetStructured(ItemAgentTierRoutingTierBadges, oldTier, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	// Direct write normalized out inherit.
	if got := ReadTierRoutingTierBadges(load().StructuredOverrides[ItemAgentTierRoutingTierBadges]); len(got["old"]) != 1 || got["old"]["small"] != (TierRoutingTierBadge{Mode: "custom", Color: "#123456"}) {
		t.Fatalf("normalized direct write=%+v", got)
	}
	for _, scope := range []Scope{ScopeProject, ScopeRepo, ScopeSession} {
		if err := r.SetStructured(ItemAgentTierRoutingTierBadges, oldTier, scope); err == nil {
			t.Errorf("accepted %s set", scope)
		}
		if err := r.UnsetStructured(ItemAgentTierRoutingTierBadges, scope); err == nil {
			t.Errorf("accepted %s reset", scope)
		}
	}
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(`{"nodes":{"mine":{}}}`), ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got := ReadTierRoutingTierBadges(load().StructuredOverrides[ItemAgentTierRoutingTierBadges]); len(got) != 1 {
		t.Fatal("project write touched Global tier badges")
	}
	if err := r.SetStructured(ItemAgentTierRoutingTierBadges, json.RawMessage(`{"legacy":{"small":{"mode":"harness"}}}`), ScopeGlobal); !errors.Is(err, ErrTierRoutingWrite) {
		t.Fatalf("accepted legacy bundle err=%v", err)
	}

	// SetGlobalTierRoutingWithBadgesIf: precondition failure, nil preserves synced, {} clears, invalid aborts.
	before := load()
	rev := TierRoutingRevision(before)
	refused := errors.New("refused")
	if err := r.SetGlobalTierRoutingWithBadgesIf(next, nil, json.RawMessage(`{"new":{"small":{"mode":"harness"}}}`), &TierBundleRename{"old", "new"}, func(cfg Config) error {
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
	if err := r.SetGlobalTierRoutingWithBadgesIf(next, json.RawMessage(`{"new":{"text":"NW","color":"#000000"}}`), nil, &TierBundleRename{"old", "new"}, TierRoutingAt(rev)); err != nil {
		t.Fatal(err)
	}
	if got := ReadTierRoutingTierBadges(load().StructuredOverrides[ItemAgentTierRoutingTierBadges]); got["new"]["small"] != (TierRoutingTierBadge{Mode: "custom", Color: "#123456"}) {
		t.Fatalf("nil tierBadges did not preserve synced rename=%+v", got)
	}
	before = load()
	if err := r.SetGlobalTierRoutingWithBadgesIf(old, nil, json.RawMessage(`{"old":{"large":{"mode":"harness"}}}`), nil, nil); !errors.Is(err, ErrTierRoutingWrite) {
		t.Fatalf("invalid tierBadges accepted: %v", err)
	}
	if !reflect.DeepEqual(before, load()) {
		t.Fatal("invalid tierBadges wrote routing")
	}
	if err := r.SetGlobalTierRoutingWithBadgesIf(next, nil, json.RawMessage(`{}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := load().StructuredOverrides[ItemAgentTierRoutingTierBadges]; ok {
		t.Fatal("empty {} did not clear tier badges")
	}

	// Unset routing syncs even when only orphan tier badges remain.
	path, err := r.StructuredScopePath(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updateConfigFile(path, func(cfg *Config) error {
		cfg.StructuredOverrides = map[string]json.RawMessage{
			ItemAgentTierRoutingTierBadges: json.RawMessage(`{"orphan":{"small":{"mode":"harness"}}}`),
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.UnsetStructured(ItemAgentTierRouting, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if _, ok := load().StructuredOverrides[ItemAgentTierRoutingTierBadges]; ok {
		t.Fatal("unset routing did not prune orphan tier badges")
	}

	// Snapshot, LoadTierRoutingStored, and Revision (;tier_badges= only when present).
	rawRouting := json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m","future":1}}},"legacy":{"harness":"codex","model":"m"}},"future":true}`)
	cfg := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: rawRouting}}
	sum := sha256.Sum256(append([]byte{'='}, rawRouting...))
	wantRev := hex.EncodeToString(sum[:16])
	if got := TierRoutingRevision(cfg); got != wantRev {
		t.Fatalf("revision without tier badges=%s want %s", got, wantRev)
	}
	cfg.StructuredOverrides[ItemAgentTierRoutingBadges] = json.RawMessage(`{"multi":{"text":"MB","color":"#112233"},"stale":{"text":"ST","color":"#000000"}}`)
	cfg.StructuredOverrides[ItemAgentTierRoutingTierBadges] = json.RawMessage(`{"multi":{"small":{"mode":"harness","future":9},"large":{"mode":"harness"}},"legacy":{"small":{"mode":"harness"}},"stale":{"small":{"mode":"harness"}}}`)
	if TierRoutingRevision(cfg) == wantRev {
		t.Fatal("tier badges absent from revision")
	}
	beforeRev := TierRoutingRevision(cfg)
	cfg.StructuredOverrides[ItemAgentTierRoutingTierBadges] = json.RawMessage(`{"multi":{"small":{"mode":"custom","text":"MM","color":"#112233","future":9},"large":{"mode":"harness"}},"legacy":{"small":{"mode":"harness"}},"stale":{"small":{"mode":"harness"}}}`)
	if TierRoutingRevision(cfg) == beforeRev {
		t.Fatal("tier-badge-only edit did not move revision")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	snapBadges, snapTierBadges := GlobalTierRoutingBadgeSnapshot(opts)
	if len(snapBadges) != 1 || snapBadges["multi"].Text != "MB" {
		t.Fatalf("snapshot badges=%+v", snapBadges)
	}
	if len(snapTierBadges) != 1 || len(snapTierBadges["multi"]) != 1 || snapTierBadges["multi"]["small"] != (TierRoutingTierBadge{Mode: "custom", Color: "#112233"}) {
		t.Fatalf("snapshot tierBadges=%+v", snapTierBadges)
	}
	if wrap := GlobalTierRoutingBadges(opts); !reflect.DeepEqual(wrap, snapBadges) {
		t.Fatalf("wrapper=%+v want=%+v", wrap, snapBadges)
	}

	// LoadTierRoutingStored: Global prunes TierBadges against parsed routing; Project keeps nil.
	storedOpts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	storedPath, err := GlobalPath(storedOpts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(storedPath), 0700); err != nil {
		t.Fatal(err)
	}
	cfg.StructuredOverrides[ItemAgentTierRouting] = json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`)
	data, _ = json.Marshal(cfg)
	if err := os.WriteFile(storedPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	storedGlobal, err := LoadTierRoutingStored(storedOpts, ScopeGlobal)
	if err != nil {
		t.Fatalf("LoadTierRoutingStored global: %v", err)
	}
	wantStoredTier := TierRoutingTierBadges{"multi": {"small": {Mode: "custom", Color: "#112233"}}}
	if !reflect.DeepEqual(storedGlobal.TierBadges, wantStoredTier) || storedGlobal.Revision != TierRoutingRevision(cfg) {
		t.Fatalf("stored global=%+v", storedGlobal)
	}
	storedProject, err := LoadTierRoutingStored(storedOpts, ScopeProject)
	if err != nil {
		t.Fatalf("LoadTierRoutingStored project: %v", err)
	}
	if storedProject.TierBadges != nil {
		t.Fatalf("project scope populated TierBadges=%+v", storedProject.TierBadges)
	}
}

func TestTierRoutingTierBadgesRawOnDiskPreservedAcrossRoutingOnlySaveAndRename(t *testing.T) {
	t.Parallel()
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	path, err := r.StructuredScopePath(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}

	initialRouting := json.RawMessage(`{"bundles":{"a":{"slots":{"small":{"harness":"codex","model":"m1"}}},"b":{"slots":{"small":{"harness":"claude","model":"m1"}}}}}`)
	rawTierBadges := json.RawMessage(`{"a":{"small":{"mode":"custom","color":"#ABCDEF"}},"b":{"small":{"mode":"harness","future":7}}}`)
	if _, err := updateConfigFile(path, func(cfg *Config) error {
		cfg.StructuredOverrides = map[string]json.RawMessage{
			ItemAgentTierRouting:           initialRouting,
			ItemAgentTierRoutingTierBadges: rawTierBadges,
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	readDiskTierBadges := func() map[string]map[string]map[string]any {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var disk struct {
			StructuredOverrides map[string]json.RawMessage `json:"structured_overrides"`
		}
		if err := json.Unmarshal(raw, &disk); err != nil {
			t.Fatal(err)
		}
		rawEntry, ok := disk.StructuredOverrides[ItemAgentTierRoutingTierBadges]
		if !ok {
			t.Fatalf("missing %s on disk: %s", ItemAgentTierRoutingTierBadges, raw)
		}
		var decoded map[string]map[string]map[string]any
		if err := json.Unmarshal(rawEntry, &decoded); err != nil {
			t.Fatalf("unmarshal %s: %v (%s)", ItemAgentTierRoutingTierBadges, err, rawEntry)
		}
		return decoded
	}

	// Step 1: Model-only change in bundle a with omitted tier_badges (nil).
	initialCfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	modelUpdated := json.RawMessage(`{"bundles":{"a":{"slots":{"small":{"harness":"codex","model":"m2"}}},"b":{"slots":{"small":{"harness":"claude","model":"m1"}}}}}`)
	if err := r.SetGlobalTierRoutingWithBadgesIf(modelUpdated, nil, nil, nil, TierRoutingAt(TierRoutingRevision(initialCfg))); err != nil {
		t.Fatalf("model-only save: %v", err)
	}
	afterModel := readDiskTierBadges()
	if got := afterModel["a"]["small"]; got["mode"] != "custom" || got["color"] != "#ABCDEF" || len(got) != 2 {
		t.Fatalf("bundle a raw fields after model-only save = %+v", got)
	}
	if got := afterModel["b"]["small"]; got["mode"] != "harness" || got["future"] != float64(7) || len(got) != 2 {
		t.Fatalf("bundle b raw fields after model-only save = %+v", got)
	}

	// Step 2: Rename a -> a-renamed with omitted tier_badges (nil).
	afterModelCfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	renamed := json.RawMessage(`{"bundles":{"a-renamed":{"slots":{"small":{"harness":"codex","model":"m2"}}},"b":{"slots":{"small":{"harness":"claude","model":"m1"}}}}}`)
	if err := r.SetGlobalTierRoutingWithBadgesIf(renamed, nil, nil, &TierBundleRename{From: "a", To: "a-renamed"}, TierRoutingAt(TierRoutingRevision(afterModelCfg))); err != nil {
		t.Fatalf("rename save: %v", err)
	}
	afterRename := readDiskTierBadges()
	if _, stillOld := afterRename["a"]; stillOld {
		t.Fatalf("old slug a still present after rename: %+v", afterRename)
	}
	if got := afterRename["a-renamed"]["small"]; got["mode"] != "custom" || got["color"] != "#ABCDEF" || len(got) != 2 {
		t.Fatalf("renamed bundle raw fields = %+v", got)
	}
	if got := afterRename["b"]["small"]; got["mode"] != "harness" || got["future"] != float64(7) || len(got) != 2 {
		t.Fatalf("unrelated bundle b raw fields after rename = %+v", got)
	}
}
