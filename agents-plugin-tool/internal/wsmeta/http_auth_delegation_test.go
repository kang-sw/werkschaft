package wsmeta_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func requireHTTPAuthDelegations(t *testing.T, s *wsmeta.Store, want map[string]bool) {
	t.Helper()
	got, err := s.HTTPAuthDelegations(context.Background())
	if err != nil || got == nil || !maps.Equal(got, want) {
		t.Fatalf("delegations = %v, %v; want %v", got, err, want)
	}
}

func TestHTTPAuthDelegationStoreRefusesBeforeImport(t *testing.T) {
	ctx := context.Background()
	s := openHTTPAuthProposalStore(t, filepath.Join(t.TempDir(), "dashboard"), false)
	if got, err := s.HTTPAuthDelegations(ctx); got != nil || !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("read before import = %v, %v", got, err)
	}
	if err := s.SetHTTPAuthDelegable(ctx, "slt_a", true); !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("write before import = %v", err)
	}
	if err := s.DeleteHTTPAuthDelegations(ctx, []string{"slt_a"}); !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("delete before import = %v", err)
	}
}

func TestHTTPAuthDelegationStoreRoundTripAndReopen(t *testing.T) {
	ctx := context.Background()
	if wsmeta.SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1 (additive table)", wsmeta.SchemaVersion)
	}
	dir := filepath.Join(t.TempDir(), "dashboard")
	s := openHTTPAuthProposalStore(t, dir, true)
	requireHTTPAuthDelegations(t, s, map[string]bool{})

	for _, bad := range []string{"", "a\x00b", "\xff", strings.Repeat("x", 129)} {
		if err := s.SetHTTPAuthDelegable(ctx, bad, true); err == nil {
			t.Fatalf("accepted slot id %q", bad)
		}
	}
	set := func(id string, on bool) {
		t.Helper()
		if err := s.SetHTTPAuthDelegable(ctx, id, on); err != nil {
			t.Fatal(err)
		}
	}
	set("slt_a", true)
	set("slt_b", true)
	set("slt_b", false)
	set("slt_c", true)
	set("provider:openrouter", true)
	if err := s.DeleteHTTPAuthDelegations(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHTTPAuthDelegations(ctx, []string{"slt_c", "slt_missing"}); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"slt_a": true, "slt_b": false, "provider:openrouter": true}
	requireHTTPAuthDelegations(t, s, want)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := s.HTTPAuthDelegations(ctx); err == nil || got != nil {
		t.Fatalf("closed store answered %v, %v", got, err)
	}
	reopened := openHTTPAuthProposalStore(t, dir, false)
	requireHTTPAuthDelegations(t, reopened, want)
	// IDs are opaque: a row of the former built-in slot is removed like any other.
	if err := reopened.DeleteHTTPAuthDelegations(ctx, []string{"provider:openrouter"}); err != nil {
		t.Fatal(err)
	}
	delete(want, "provider:openrouter")
	requireHTTPAuthDelegations(t, reopened, want)
}

func TestHTTPAuthDelegationStoreBound(t *testing.T) {
	ctx := context.Background()
	s := openHTTPAuthProposalStore(t, filepath.Join(t.TempDir(), "dashboard"), true)
	for i := range wsmeta.MaxHTTPAuthDelegations {
		if err := s.SetHTTPAuthDelegable(ctx, fmt.Sprintf("slt_%d", i), true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetHTTPAuthDelegable(ctx, "slt_extra", true); !errors.Is(err, wsmeta.ErrHTTPAuthDelegationFull) {
		t.Fatalf("write past the bound = %v", err)
	}
	// A full table still takes a change to a slot it holds, and stays readable.
	if err := s.SetHTTPAuthDelegable(ctx, "slt_0", false); err != nil {
		t.Fatal(err)
	}
	got, err := s.HTTPAuthDelegations(ctx)
	if err != nil || len(got) != wsmeta.MaxHTTPAuthDelegations || got["slt_0"] || !got["slt_1"] {
		t.Fatalf("full table: %d rows, %v", len(got), err)
	}
	if err := s.DeleteHTTPAuthDelegations(ctx, []string{"slt_1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHTTPAuthDelegable(ctx, "slt_extra", true); err != nil {
		t.Fatalf("write after a delete = %v", err)
	}
}
