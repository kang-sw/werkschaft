package wswhiteboard

import (
	"bytes"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestResidencyLedgerStandaloneInstallOrder(t *testing.T) {
	absent := func() ([]byte, error) { return nil, os.ErrNotExist }
	a, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{view: absent, chart: absent})
	if err != nil {
		t.Fatal(err)
	}
	source, err := ResidencyLedgerScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.formParts) < 3 || a.formParts[0].File != "wb/layout-phase.js" || a.formParts[2].File != "wb/residency-ledger.js" || a.formParts[2].Body != string(source) {
		t.Fatal("standalone form must install residency ledger immediately after layout-phase")
	}
}

func TestResidencyLedgerLiveSnapshot(t *testing.T) {
	path := devTree(t)("residency-ledger.js")
	want := []byte("// live residency ledger fragment\n")
	if err := writeLiveAsset(t, path, want, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ResidencyLedgerScriptFor(wsdevassets.Current())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("live fragment = %q", got)
	}
	embedded, err := ResidencyLedgerScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(embedded, want) {
		t.Fatal("live snapshot changed embedded source")
	}
}
