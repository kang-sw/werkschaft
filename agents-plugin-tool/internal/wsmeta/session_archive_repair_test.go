package wsmeta

import (
	"context"
	"testing"
)

func TestArchiveRepairCheckpointAtomic(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	archiveOK(t, s.RequestArchiveRepair(ctx))
	want := ArchiveRepair{Pending: true, Bucket: "20261211", Entry: "id063"}
	row := archiveRow("relocated")
	archiveOK(t, s.PutArchiveRepair(ctx, want, []CatalogRow{row}))
	got, err := s.ArchiveRepairState(ctx)
	archiveOK(t, err)
	if got != want {
		t.Fatalf("%+v", got)
	}
	// Invalid row rolls back both relocation and scan checkpoint.
	bad := archiveRow("../invalid")
	if err := s.PutArchiveRepair(ctx, ArchiveRepair{}, []CatalogRow{bad}); err == nil {
		t.Fatal("accepted invalid row")
	}
	got, err = s.ArchiveRepairState(ctx)
	archiveOK(t, err)
	if got != want {
		t.Fatal("cursor advanced without rows")
	}
	archiveOK(t, s.RequestArchiveRepair(ctx))
	got, err = s.ArchiveRepairState(ctx)
	archiveOK(t, err)
	if got != want {
		t.Fatal("duplicate trigger reset cursor")
	}
}
