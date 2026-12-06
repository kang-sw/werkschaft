package wsremote

import (
	"reflect"
	"testing"
)

func TestMeshDiscardNoticeIntentsAreAtomicAndMemoryOnly(t *testing.T) {
	for _, fault := range []string{
		"CREATE TRIGGER mesh_notice_fault BEFORE INSERT ON remote_mesh_notices BEGIN SELECT RAISE(ABORT,'notice unavailable'); END",
		"CREATE TRIGGER mesh_notice_fault BEFORE DELETE ON remote_mesh_outbox BEGIN SELECT RAISE(ABORT,'discard unavailable'); END",
	} {
		t.Run(fault, func(t *testing.T) {
			f := newMeshFixture(t, AutoWake)
			h := f.s.MeshPeers("local")[0].Address
			for _, body := range []string{"one", "two"} {
				if err := f.s.SendReply("local", h, body); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.s.MeshAccepted(meshRows(t, f.s)[0].Seq); err != nil {
				t.Fatal(err)
			}
			// Receipts and breakers are discarded without contributing to the count.
			meshAdmit(t, f.s, meshReq())
			meshSQL(t, f.s, fault)
			if _, err := f.s.discardMeshOutbox("", "pause_discard"); err == nil {
				t.Fatal("failed transaction committed")
			}
			if len(f.s.mesh.outbox) != 3 || len(f.s.pendingMeshNotices()) != 0 {
				t.Fatal("failed transaction changed memory")
			}
			f.reopen(t)
			if len(f.s.mesh.outbox) != 3 || len(f.s.pendingMeshNotices()) != 0 {
				t.Fatal("failed transaction changed durable state")
			}
			meshSQL(t, f.s, "DROP TRIGGER mesh_notice_fault")
			if _, err := f.s.discardMeshOutbox("", "pause_discard"); err != nil {
				t.Fatal(err)
			}
			notices := f.s.pendingMeshNotices()
			if len(notices) != 1 || notices[0].Count != 2 || notices[0].SessionReplyID != "local" || notices[0].Kind != "pause_discard" {
				t.Fatalf("notice count includes non-mail or lost accepted mail: %+v", notices)
			}
			f.reopen(t)
			if !reflect.DeepEqual(notices, f.s.pendingMeshNotices()) || len(f.s.mesh.outbox) != 0 {
				t.Fatal("discard and notice not restored together")
			}
			// Queue reads must use the restored memory, even with a broken connection.
			if err := f.s.conn.Close(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(notices, f.s.pendingMeshNotices()) {
				t.Fatal("notice read required SQL")
			}
		})
	}
}
