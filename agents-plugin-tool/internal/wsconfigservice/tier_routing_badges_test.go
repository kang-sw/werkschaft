package wsconfigservice

import (
	"encoding/json"
	"errors"
	"reflect"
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
