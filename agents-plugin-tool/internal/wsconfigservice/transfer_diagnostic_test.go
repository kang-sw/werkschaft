package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestExportTransferNonTokenDiagnosticKey(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	key := "unknown key /private/value"
	saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{
		Overrides:           map[string]string{key: "private value"},
		StructuredOverrides: map[string]json.RawMessage{key: json.RawMessage(`{"private":"value"}`)},
	})
	bundle, err := c.StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Diagnostics) != 2 {
		t.Fatalf("diagnostics = %+v", bundle.Diagnostics)
	}
	for _, d := range bundle.Diagnostics {
		if d.Key != "" || d.Code != "unknown_key" || d.Scope != wsconfig.ScopeGlobal {
			t.Fatalf("diagnostic = %+v", d)
		}
	}
	data, err := c.ExportTransfer(opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeTransferBundle(data); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(key)) {
		t.Fatal("unsafe key leaked")
	}
}
