package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

type mailboxPendingBlobs struct{ puts int }

func (*mailboxPendingBlobs) Health(context.Context) (bool, int64, error) { return true, 0, nil }
func (b *mailboxPendingBlobs) Put(context.Context, string, io.ReaderAt, int64) error {
	b.puts++
	return fmt.Errorf("unapproved upload")
}
func (*mailboxPendingBlobs) Get(context.Context, string, int64) (io.ReadCloser, error) {
	return nil, fmt.Errorf("unexpected download")
}

func TestMailboxMeshAttachmentPendingResultEndToEnd(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
			owner := wsmailbox.ReplyID(f.key)
			f.remote.SetMeshContext(wsremote.MeshContext{HostID: "host-local"})
			f.remote.SetMeshGate(&mailboxMeshGate{})
			f.remote.SetMeshDirectory([]wsremote.MeshPeerSession{{HostID: "host-peer", HostLabel: "Peer", SessionID: "remote", SessionLabel: "Remote"}})
			if err := f.remote.SetBinding(owner, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			blobs := &mailboxPendingBlobs{}
			f.remote.SetAttachmentContext(wsremote.AttachmentContext{BlobStore: blobs, Capable: func() bool { return true }, AttachOwnerSlots: func() []wsremote.RoomOwnerSlot {
				return []wsremote.RoomOwnerSlot{{DeviceID: "owner", SlotID: "owner-slot"}}
			}})
			f.remote.SetRoomContext(wsremote.RoomContext{HostID: "host-local", PeerHasFeature: func(host, feature string) bool { return host == "host-peer" && feature == "attachments" }})
			path := filepath.Join(f.root, "send.txt")
			if err := os.WriteFile(path, []byte("held file"), 0600); err != nil {
				t.Fatal(err)
			}
			handle := f.remote.MeshPeers(owner)[0].Address
			body := fmt.Sprintf("review this <ws:attach path=%q/>", filepath.ToSlash(path))
			result := callToolWithKey(t, f.server, 10, f.key, "mailbox.send", map[string]any{"to": handle, "content": body, "format": format})
			rows, err := f.remote.PendingRoomSync("owner", 0)
			if err != nil || len(rows) != 1 {
				t.Fatalf("approval rows %v %v", rows, err)
			}
			request, err := wsremote.ParseTransferApprovalRequest(rows[0].PayloadJSON)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"transfer_id", "transfer_status", "pending_approval", request.TransferID, "your_reply_id"} {
				if !strings.Contains(result, want) {
					t.Fatalf("result missing %s: %s", want, result)
				}
			}
			if format == "json" {
				var out map[string]any
				if err := json.Unmarshal([]byte(result), &out); err != nil {
					t.Fatal(err)
				}
				if out["transfer_id"] != request.TransferID || out["transfer_status"] != "pending_approval" {
					t.Fatal(out)
				}
			}
			if blobs.puts != 0 {
				t.Fatal("held send uploaded")
			}
			mesh, err := f.remote.PendingMeshOutbox(0)
			if err != nil || len(mesh) != 0 {
				t.Fatalf("unapproved delivery: %v %v", mesh, err)
			}
		})
	}
}
