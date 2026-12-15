package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type cloneInstallGate struct {
	*fakeMigrationStores
	gate *migrationGate
}

func (s cloneInstallGate) PublishCloneStores(ctx context.Context, dst MigrationSessionRef) error {
	if err := s.fakeMigrationStores.PublishCloneStores(ctx, dst); err != nil {
		return err
	}
	return s.gate.pause(dst.ReplyID)
}

// Race the same identity both before the last freshness check and after
// store installation, where only the insert transaction can protect it.
func TestMigrationCloneDestinationCollision(t *testing.T) {
	for _, cut := range []string{"staged", "installed"} {
		for _, owner := range []string{"common", "durable", "redirect"} {
			t.Run(cut+"/"+owner, func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				h, stores, store := startMigrationMetaHarness(t)
				var gate *migrationGate
				if cut == "installed" {
					gate = newMigrationGate(t)
					h.opts.SessionMigration = cloneInstallGate{stores, gate}
					restartMigrationMetaRunner(t, h, store)
				}
				src := seedCloneCopies(t, h, stores)
				var id string
				if cut == "staged" {
					var rec Record
					gate, rec = pauseStagedClone(t, h, stores, src, 3)
					id = rec.ReplyID
				} else {
					id = gate.start(t, h, src, wsdashboard.MigrationClone)
					if stores.boards[id] != "board" {
						t.Fatal("board not installed at publication cut")
					}
				}
				if err := store.CheckCloneDestination(ctx, id); err != nil {
					t.Fatalf("unoccupied identity: %v", err)
				}
				raw, err := json.Marshal(Record{ReplyID: id, Backend: BackendClaude, Root: h.root, WSKey: "prior-owner", Lead: true})
				if err != nil {
					t.Fatal(err)
				}
				switch owner {
				case "common":
					err = store.PutRecord(ctx, id, "prior", raw)
				case "durable":
					err = store.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: BackendClaude, JSON: raw})
				case "redirect":
					putMoveTombstone(t, store, id, src)
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := store.CheckCloneDestination(ctx, id); !errors.Is(err, os.ErrExist) {
					t.Fatalf("occupied %s preflight: %v", owner, err)
				}
				for _, backend := range []string{"", BackendClaude} {
					err := store.CreateCloneRecord(ctx, id, backend, []byte(`{"replacement":true}`))
					if !errors.Is(err, os.ErrExist) {
						t.Fatalf("insert backend %q over %s: %v", backend, owner, err)
					}
				}
				res, err := gate.finish(t)
				if !errors.Is(err, os.ErrExist) || res.ReplyID != "" || h.runner.residentConv(id) || !h.runner.residentConv(src) {
					t.Fatalf("collision: %+v err=%v", res, err)
				}
				if row, ok, err := store.Record(ctx, id); err != nil || ok != (owner == "common") || ok && (row.SessionGen != "prior" || !retentionJSONEqual(row.JSON, raw)) {
					t.Fatalf("common owner changed: %+v %v", row, err)
				}
				if row, ok, err := store.DurableAgentRecord(ctx, id); err != nil || ok != (owner == "durable") || ok && (row.Backend != BackendClaude || !retentionJSONEqual(row.JSON, raw)) {
					t.Fatalf("durable owner changed: %+v %v", row, err)
				}
				if row, ok, err := store.SessionRedirect(ctx, id); err != nil || ok != (owner == "redirect") || ok && row.TargetReplyID != src {
					t.Fatalf("redirect changed: %+v %v", row, err)
				}
				if len(stores.discardCalls) != 0 {
					t.Fatal("destructive rollback on collision")
				}
				dir := filepath.Join(h.dir, cloneStageRoot, id)
				if cut == "staged" {
					assertNotExist(t, dir)
					assertNotExist(t, wsdashboard.SessionDir(h.dir, id))
					if len(stores.agendas) != 1 || len(stores.boards) != 1 || len(stores.attachments) != 1 {
						t.Fatal("installed stores over existing identity")
					}
				} else if !h.runner.migrationRecoveryPending(id) || readCloneStage(t, dir)[clonePublishing] == "" || stores.boards[id] != "board" {
					t.Fatal("missing recovery evidence after failed publication")
				}
			})
		}
	}
}
