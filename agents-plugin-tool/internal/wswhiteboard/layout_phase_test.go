package wswhiteboard

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestLayoutPhaseStandaloneInstallOrder(t *testing.T) {
	absent := func() ([]byte, error) { return nil, os.ErrNotExist }
	a, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{view: absent, chart: absent})
	if err != nil {
		t.Fatal(err)
	}
	source, err := LayoutPhaseScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.formParts) == 0 || a.formParts[0].File != "wb/layout-phase.js" || a.formParts[0].Body != string(source) {
		t.Fatal("standalone form must install scheduler before its consumers")
	}
	if !strings.HasPrefix(a.docFrame, string(source)) {
		t.Fatal("topic body frame must install scheduler first")
	}
}

func TestLayoutPhaseLiveSnapshot(t *testing.T) {
	path := devTree(t)("layout-phase.js")
	want := []byte("// live scheduler fragment\n")
	if err := writeLiveAsset(t, path, want, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LayoutPhaseScriptFor(wsdevassets.Current())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("live fragment = %q", got)
	}
	embedded, err := LayoutPhaseScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(embedded, want) {
		t.Fatal("live snapshot changed embedded source")
	}
}

func TestActivityLeaseStandaloneInstallOrder(t *testing.T) {
	absent := func() ([]byte, error) { return nil, os.ErrNotExist }
	a, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{view: absent, chart: absent})
	if err != nil {
		t.Fatal(err)
	}
	layoutSrc, err := LayoutPhaseScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	leaseSrc, err := ActivityLeaseScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	// Shared adapters lead the standalone form: layout-phase, residency-ledger,
	// then activity-lease, each followed by a newline separator.
	if len(a.formParts) < 5 || a.formParts[2].File != "wb/residency-ledger.js" || a.formParts[4].File != "wb/activity-lease.js" || a.formParts[4].Body != string(leaseSrc) {
		t.Fatal("standalone form must install activity-lease right after the layout-phase and residency-ledger adapters")
	}
	wantPrefix := string(layoutSrc) + "\n" + string(leaseSrc)
	if !strings.HasPrefix(a.docFrame, wantPrefix) {
		t.Fatal("topic body frame must install activity-lease right after layout-phase")
	}
}

func TestActivityLeaseLiveSnapshot(t *testing.T) {
	path := devTree(t)("activity-lease.js")
	want := []byte("// live activity-lease fragment\n")
	if err := writeLiveAsset(t, path, want, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ActivityLeaseScriptFor(wsdevassets.Current())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("live fragment = %q", got)
	}
	embedded, err := ActivityLeaseScriptFor(wsdevassets.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(embedded, want) {
		t.Fatal("live snapshot changed embedded source")
	}
}
