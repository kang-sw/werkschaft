package wsconfigservice

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"reflect"
	"testing"
)

func compatTransferCatalog(t *testing.T) *Catalog {
	c := transferCatalog(t)
	c.rules[compatTransferTier] = Rule{Key: compatTransferTier, GlobalOnly: true}
	c.keys = append(c.keys, compatTransferTier)
	return c
}

func compatTransferCheckPreview(t *testing.T, row TransferRow) {
	t.Helper()
	if row.Key != compatTransferBinding || row.Applicable || row.Status != "unknown_key" {
		t.Fatalf("old preview did not isolate unknown row: %+v", row)
	}
}

func compatTransferCheckApplied(t *testing.T, before, after wsconfig.Config, fields map[string]any) {
	t.Helper()
	if before.Overrides[compatTransferTier] != after.Overrides[compatTransferTier] ||
		!reflect.DeepEqual(before.StructuredOverrides[compatTransferBinding], after.StructuredOverrides[compatTransferBinding]) {
		t.Fatal("old importer touched destination Brain")
	}
}
