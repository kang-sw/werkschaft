package wsconfigservice

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestTierRoutingBadgesMutationAndTransfer(t *testing.T) {
	c := transferCatalog(t)
	c.rules[wsconfig.ItemAgentTierRoutingBadges] = Rule{Key: wsconfig.ItemAgentTierRoutingBadges, Type: "object", Structured: true, GlobalOnly: true, Editable: true,
		NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) {
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			_, err = wsconfig.ParseTierRoutingBadges(raw)
			return raw, err
		},
		CheckObject: func(_ wsconfig.Options, _ wsconfig.Scope, raw json.RawMessage, current wsconfig.Config) error {
			_, err := wsconfig.ValidateTierRoutingBadgesForRouting(raw, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			return err
		},
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	old := json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"m"}}}`)
	next := json.RawMessage(`{"bundles":{"new":{"harness":"codex","model":"m"}}}`)
	badge := json.RawMessage(`{"old":{"text":"AB","color":"#123456"}}`)
	replacement := json.RawMessage(`{"new":{"text":"NW","color":"#ffffff"}}`)
	seed := func() {
		t.Helper()
		if err := r.SetStructured(wsconfig.ItemAgentTierRouting, old, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		if err := r.SetStructured(wsconfig.ItemAgentTierRoutingBadges, badge, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	read := func() (wsconfig.Config, string) {
		t.Helper()
		cfg, rev, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg, rev
	}
	seed()
	var value any
	if err := json.Unmarshal(next, &value); err != nil {
		t.Fatal(err)
	}
	m, err := c.Validate(wsconfig.ScopeGlobal, Operation{Key: wsconfig.ItemAgentTierRouting, Action: "set", Value: value})
	if err != nil {
		t.Fatal(err)
	}
	m.TierBundleRename = &wsconfig.TierBundleRename{From: "old", To: "new"}
	m.TierRoutingBadges = replacement
	before, _ := read()
	m.Precondition = wsconfig.TierRoutingAt(wsconfig.TierRoutingRevision(before))
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	after, _ := read()
	if got := wsconfig.ReadTierRoutingBadges(after.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges]); got["new"].Text != "NW" || len(got) != 1 {
		t.Fatal(got)
	}
	projected := m.AfterWrite(wsconfig.ScopeGlobal, Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: before}})
	if got := wsconfig.ReadTierRoutingBadges(projected.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges]); got["new"].Text != "NW" {
		t.Fatal(got)
	}
	if wsconfig.ReadTierRoutingBadges(before.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])["old"].Text != "AB" {
		t.Fatal("projection mutated source")
	}

	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfig.ErrTierRoutingStale) {
		t.Fatalf("stale=%v", err)
	}
	seed()
	// Transfer records may arrive in either order. Replacement badges must be
	// checked against the imported graph, after deletion sync and before publish.
	for _, records := range [][]TransferRecord{
		{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil)},
		{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRoutingBadges, string(replacement), nil), transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil)},
		{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil), transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRoutingBadges, string(replacement), nil)},
	} {
		seed()
		_, rev := read()
		bundle := TransferBundle{Records: records}
		selection := make([]string, len(records))
		for i, record := range records {
			selection[i] = record.ID
		}
		if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, selection, rev); err != nil {
			t.Fatal(err)
		}
		cfg, _ := read()
		got := wsconfig.ReadTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])
		if len(records) == 1 {
			if len(got) != 0 {
				t.Fatalf("transfer retained orphans=%v", got)
			}
		} else if len(got) != 1 || got["new"].Text != "NW" {
			t.Fatal(got)
		}
	}
	seed()
	before, rev := read()
	records := []TransferRecord{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil), transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRoutingBadges, string(badge), nil)}
	selection := []string{records[0].ID, records[1].ID}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: records}, selection, rev); err == nil {
		t.Fatal("invalid badge import accepted")
	}
	cfg, _ := read()
	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("invalid import wrote something")
	}
}

func tierBadgesCatalog(t *testing.T) *Catalog {
	t.Helper()
	c := transferCatalog(t)
	c.rules[wsconfig.ItemAgentTierRoutingBadges] = Rule{Key: wsconfig.ItemAgentTierRoutingBadges, Type: "object", Structured: true, GlobalOnly: true, Editable: true,
		NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) {
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			_, err = wsconfig.ParseTierRoutingBadges(raw)
			return raw, err
		},
		CheckObject: func(_ wsconfig.Options, _ wsconfig.Scope, raw json.RawMessage, current wsconfig.Config) error {
			_, err := wsconfig.ValidateTierRoutingBadgesForRouting(raw, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			return err
		},
	}
	c.rules[wsconfig.ItemAgentTierRoutingTierBadges] = Rule{Key: wsconfig.ItemAgentTierRoutingTierBadges, Type: "object", Structured: true, GlobalOnly: true, Editable: true,
		NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) {
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			_, err = wsconfig.ParseTierRoutingTierBadges(raw)
			return raw, err
		},
		CheckObject: func(_ wsconfig.Options, _ wsconfig.Scope, raw json.RawMessage, current wsconfig.Config) error {
			_, err := wsconfig.ValidateTierRoutingTierBadgesForRouting(raw, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			return err
		},
	}
	return c
}

func TestTierRoutingTierBadgesMutationAndAfterWrite(t *testing.T) {
	c := tierBadgesCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	old := json.RawMessage(`{"bundles":{"old":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}}}}`)
	next := json.RawMessage(`{"bundles":{"new":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}}}}`)
	read := func() wsconfig.Config {
		t.Helper()
		cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if err := r.SetStructured(wsconfig.ItemAgentTierRouting, old, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := r.SetStructured(wsconfig.ItemAgentTierRoutingTierBadges, json.RawMessage(`{"old":{"small":{"mode":"harness"}}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}

	var value any
	if err := json.Unmarshal(next, &value); err != nil {
		t.Fatal(err)
	}
	m, err := c.Validate(wsconfig.ScopeGlobal, Operation{Key: wsconfig.ItemAgentTierRouting, Action: "set", Value: value})
	if err != nil {
		t.Fatal(err)
	}
	m.TierBundleRename = &wsconfig.TierBundleRename{From: "old", To: "new"}
	m.TierRoutingBadges = json.RawMessage(`{"new":{"text":"NW","color":"#ffffff"}}`)
	m.TierRoutingTierBadges = json.RawMessage(`{"new":{"small":{"mode":"custom","color":"#123456"},"medium":{"mode":"inherit"}},"empty":{}}`)

	// Non-Global scope or non-routing/reset mutation rejects TierRoutingTierBadges.
	if err := m.Apply(wsconfig.ScopeProject, opts, "", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("project scope with TierRoutingTierBadges=%v", err)
	}
	badReset := Mutation{Operation: Operation{Key: wsconfig.ItemAgentTierRouting, Action: "reset"}, StoredKey: wsconfig.ItemAgentTierRouting, IsStructured: true, TierRoutingTierBadges: json.RawMessage(`{}`)}
	if err := badReset.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reset with TierRoutingTierBadges=%v", err)
	}

	// Invalid TierRoutingTierBadges (including legacy text field) aborts atomically before writing routing or badges.
	before := read()
	for _, invalid := range []string{
		`{"new":{"large":{"mode":"harness"}}}`,
		`{"new":{"small":{"mode":"custom","text":"S1","color":"#123456"}}}`,
	} {
		badTier := m
		badTier.TierRoutingTierBadges = json.RawMessage(invalid)
		if err := badTier.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfig.ErrTierRoutingWrite) {
			t.Fatalf("invalid tierBadges %s=%v", invalid, err)
		}
		if !reflect.DeepEqual(before, read()) {
			t.Fatalf("failed atomic apply for %s wrote something", invalid)
		}
	}

	m.Precondition = wsconfig.TierRoutingAt(wsconfig.TierRoutingRevision(before))
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	after := read()
	gotTier := wsconfig.ReadTierRoutingTierBadges(after.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges])
	wantTier := wsconfig.TierRoutingTierBadges{"new": {"small": {Mode: "custom", Color: "#123456"}}}
	if !reflect.DeepEqual(gotTier, wantTier) {
		t.Fatalf("after tierBadges=%+v, want %+v", gotTier, wantTier)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfig.ErrTierRoutingStale) {
		t.Fatalf("stale=%v", err)
	}

	// AfterWrite mirrors normalization on Global routing set and preserves source snapshot.
	projected := m.AfterWrite(wsconfig.ScopeGlobal, Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: before}})
	projTier := wsconfig.ReadTierRoutingTierBadges(projected.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges])
	if !reflect.DeepEqual(projTier, wantTier) {
		t.Fatalf("projected tierBadges=%+v, want %+v", projTier, wantTier)
	}
	if !jsonEqual(projected.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges], after.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]) {
		t.Fatalf("AfterWrite=%s != disk=%s", projected.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges], after.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges])
	}
	if wsconfig.ReadTierRoutingTierBadges(before.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges])["old"]["small"].Mode != "harness" {
		t.Fatal("AfterWrite mutated source")
	}

	// Direct ItemAgentTierRoutingTierBadges set normalizes in Apply + AfterWrite, and inherit-only deletes key.
	var directVal any
	if err := json.Unmarshal([]byte(`{"new":{"small":{"mode":"harness"},"medium":{"mode":"inherit"}},"empty":{}}`), &directVal); err != nil {
		t.Fatal(err)
	}
	dm, err := c.Validate(wsconfig.ScopeGlobal, Operation{Key: wsconfig.ItemAgentTierRoutingTierBadges, Action: "set", Value: directVal})
	if err != nil {
		t.Fatal(err)
	}
	if err := dm.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	directDisk := read()
	directProj := dm.AfterWrite(wsconfig.ScopeGlobal, Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: after}})
	if !jsonEqual(directProj.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges], directDisk.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]) {
		t.Fatalf("direct AfterWrite=%s != disk=%s", directProj.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges], directDisk.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges])
	}

	var inheritOnlyVal any
	if err := json.Unmarshal([]byte(`{"new":{"small":{"mode":"inherit"}}}`), &inheritOnlyVal); err != nil {
		t.Fatal(err)
	}
	clearM, err := c.Validate(wsconfig.ScopeGlobal, Operation{Key: wsconfig.ItemAgentTierRoutingTierBadges, Action: "set", Value: inheritOnlyVal})
	if err != nil {
		t.Fatal(err)
	}
	if err := clearM.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	clearProj := clearM.AfterWrite(wsconfig.ScopeGlobal, Layers{Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: directDisk}})
	if _, ok := read().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]; ok {
		t.Fatal("direct inherit-only set retained key on disk")
	}
	if _, ok := clearProj.Files[wsconfig.ScopeGlobal].StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]; ok {
		t.Fatal("direct inherit-only AfterWrite retained key")
	}
}

func TestTierRoutingTierBadgesTransfer(t *testing.T) {
	c := tierBadgesCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	old := json.RawMessage(`{"bundles":{"old":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"kept":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}}}}`)
	next := json.RawMessage(`{"bundles":{"new":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}},"kept":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`)
	replacement := json.RawMessage(`{"new":{"small":{"mode":"custom","color":"#123456"},"medium":{"mode":"inherit"}},"empty":{}}`)
	read := func() (wsconfig.Config, string) {
		t.Helper()
		cfg, rev, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg, rev
	}
	seed := func() {
		t.Helper()
		if err := r.SetStructured(wsconfig.ItemAgentTierRouting, old, wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		_, rev := read()
		// Seed raw JSON with unknown future fields on surviving slot to verify omission sync preserves them.
		if _, err := wsconfig.UpdateStoredConfigIf(opts, wsconfig.ScopeGlobal, rev, func(cfg *wsconfig.Config) error {
			if cfg.StructuredOverrides == nil {
				cfg.StructuredOverrides = map[string]json.RawMessage{}
			}
			cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] = json.RawMessage(`{"old":{"small":{"mode":"harness"}},"kept":{"small":{"mode":"harness","future":42},"medium":{"mode":"custom","text":"KM","color":"#abcdef"}}}`)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name    string
		records []TransferRecord
	}{
		{"omitted tier badges syncs and preserves raw fields", []TransferRecord{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil)}},
		{"tier badges before routing", []TransferRecord{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRoutingTierBadges, string(replacement), nil), transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil)}},
		{"routing before tier badges", []TransferRecord{transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil), transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRoutingTierBadges, string(replacement), nil)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed()
			_, rev := read()
			selection := make([]string, len(tc.records))
			for i, rec := range tc.records {
				selection[i] = rec.ID
			}
			if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: tc.records}, selection, rev); err != nil {
				t.Fatalf("ApplyTransfer: %v", err)
			}
			cfg, _ := read()
			raw := cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]
			got := wsconfig.ReadTierRoutingTierBadges(raw)
			if len(tc.records) == 1 {
				want := wsconfig.TierRoutingTierBadges{"kept": {"small": {Mode: "harness"}}}
				var rawMap map[string]map[string]map[string]any
				if !reflect.DeepEqual(got, want) || json.Unmarshal(raw, &rawMap) != nil || rawMap["kept"]["small"]["future"] != float64(42) {
					t.Fatalf("omission sync got=%+v raw=%s", got, raw)
				}
				return
			}
			want := wsconfig.TierRoutingTierBadges{"new": {"small": {Mode: "custom", Color: "#123456"}}}
			if !reflect.DeepEqual(got, want) || strings.Contains(string(raw), "inherit") || strings.Contains(string(raw), "empty") {
				t.Fatalf("ordered import got=%+v raw=%s", got, raw)
			}
		})
	}

	// Invalid tier badges against final routing fails atomically without writing anything.
	seed()
	before, rev := read()
	invalidRecords := []TransferRecord{
		transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, string(next), nil),
		transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRoutingTierBadges, `{"old":{"small":{"mode":"harness"}}}`, nil),
	}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: invalidRecords}, []string{invalidRecords[0].ID, invalidRecords[1].ID}, rev); err == nil {
		t.Fatal("invalid tier badge import accepted")
	}
	cfg, _ := read()
	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("invalid tier badge import wrote something")
	}
}
