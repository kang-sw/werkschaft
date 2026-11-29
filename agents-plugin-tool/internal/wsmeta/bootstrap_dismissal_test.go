package wsmeta_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	_ "modernc.org/sqlite"
)

func TestBootstrapDismissalRefusesBeforeImport(t *testing.T) {
	s, err := wsmeta.Open(filepath.Join(t.TempDir(), "dashboard"), wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.PutBootstrapDismissal(context.Background(), "/repo/.git", 5); !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("PutBootstrapDismissal before import = %v, want ErrNotImported", err)
	}
}

func TestBootstrapDismissalPersistsAndStaysT0(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	if wsmeta.SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1 (T0 additive table)", wsmeta.SchemaVersion)
	}
	for _, c := range []struct {
		key string
		at  int64
	}{{"/repo/.git", 10}, {"/repo/.git", 99}, {"", 1}} {
		if err := s.PutBootstrapDismissal(ctx, c.key, c.at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.BootstrapDismissals) != 1 || snap.BootstrapDismissals["/repo/.git"] != 10 {
		t.Fatalf("BootstrapDismissals = %v, want the first time kept for one key", snap.BootstrapDismissals)
	}
}
