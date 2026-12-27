package wsmeta_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	_ "modernc.org/sqlite"
)

func openHTTPAuthProposalStore(t *testing.T, dir string, cutover bool) *wsmeta.Store {
	t.Helper()
	s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if cutover {
		if _, err := s.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func httpAuthProposalRow(i int) wsmeta.HTTPAuthProposal {
	return wsmeta.HTTPAuthProposal{
		ID:        fmt.Sprintf("req-%02d", i),
		Requester: "lead",
		Recipe:    []byte(`{"slot":"api","target_url":"https://api.example.test/v1"}`),
		Status:    "pending",
		CreatedAt: int64(1000 + i),
	}
}

func TestHTTPAuthProposalStoreRefusesBeforeImport(t *testing.T) {
	s := openHTTPAuthProposalStore(t, filepath.Join(t.TempDir(), "dashboard"), false)
	if err := s.PutHTTPAuthProposal(context.Background(), httpAuthProposalRow(1)); !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("PutHTTPAuthProposal before import = %v, want ErrNotImported", err)
	}
	if _, err := s.HTTPAuthProposals(context.Background()); !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("HTTPAuthProposals before import = %v, want ErrNotImported", err)
	}
	if _, err := s.PruneHTTPAuthProposals(context.Background(), 1); !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("PruneHTTPAuthProposals before import = %v, want ErrNotImported", err)
	}
}

func TestHTTPAuthProposalStoreRoundTripPruneAndReopen(t *testing.T) {
	ctx := context.Background()
	if wsmeta.SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1 (T0 additive table)", wsmeta.SchemaVersion)
	}
	dir := filepath.Join(t.TempDir(), "dashboard")
	s := openHTTPAuthProposalStore(t, dir, true)
	for _, bad := range []wsmeta.HTTPAuthProposal{
		{Requester: "lead", Recipe: []byte(`{}`), Status: "pending"},
		{ID: "x", Requester: "bad id!", Recipe: []byte(`{}`), Status: "pending"},
		{ID: "x", Requester: "lead", Status: "pending"},
		{ID: "x", Requester: "lead", Recipe: []byte(`{}`)},
	} {
		if err := s.PutHTTPAuthProposal(ctx, bad); err == nil {
			t.Fatalf("PutHTTPAuthProposal(%+v) accepted an invalid row", bad)
		}
	}
	for i := 1; i <= 4; i++ {
		p := httpAuthProposalRow(i)
		if i <= 3 {
			p.Status, p.SavedMethod, p.DecidedAt, p.Notified = "saved", "bearer", int64(2000+i), true
		}
		if err := s.PutHTTPAuthProposal(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	// Upsert flips the pending row to a save attempt.
	pending := httpAuthProposalRow(4)
	pending.SaveAttempted = true
	if err := s.PutHTTPAuthProposal(ctx, pending); err != nil {
		t.Fatal(err)
	}
	n, err := s.PruneHTTPAuthProposals(ctx, 1)
	if err != nil || n != 2 {
		t.Fatalf("PruneHTTPAuthProposals = %d, %v; want 2 removed", n, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2 := openHTTPAuthProposalStore(t, dir, false)
	got, err := s2.HTTPAuthProposals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "req-03" || got[1].ID != "req-04" {
		t.Fatalf("rows after prune and reopen = %+v, want req-03 then req-04", got)
	}
	if g := got[0]; g.Status != "saved" || g.SavedMethod != "bearer" || g.DecidedAt != 2003 || !g.Notified || g.SaveAttempted {
		t.Fatalf("delivered row = %+v", g)
	}
	if g := got[1]; g.Status != "pending" || !g.SaveAttempted || g.Notified || g.Requester != "lead" ||
		string(g.Recipe) != string(pending.Recipe) || g.CreatedAt != pending.CreatedAt {
		t.Fatalf("pending row = %+v", g)
	}
}
