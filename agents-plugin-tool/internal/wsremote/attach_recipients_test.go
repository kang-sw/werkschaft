package wsremote

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDeviceAttachmentSameHostRecipients(t *testing.T) {
	for _, phase := range []string{"in-flight", "completed", "restart-pending", "restart-completed", "legacy-pending"} {
		t.Run(phase, func(t *testing.T) {
			plain := []byte("shared group file")
			descriptor, sealed := inboundTestDescriptor(t, plain, 1)
			entered, release := make(chan struct{}), make(chan struct{})
			var once, unblock sync.Once
			defer unblock.Do(func() { close(release) })
			blobs := &inboundTestBlobs{get: func(ctx context.Context, _ string, _ int64) (io.ReadCloser, error) {
				once.Do(func() { close(entered) })
				select {
				case <-release:
					return io.NopCloser(bytes.NewReader(sealed)), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}}
			f := newBridgeTestFixture(t, false)
			f.directory.entries = append(f.directory.entries, SessionDirectoryEntry{SessionReplyID: "second", DeliveryMode: AutoWake, Status: "active"})
			if err := f.mailbox.SetBinding("second", RemoteBound); err != nil {
				t.Fatal(err)
			}
			inbox := func(id string) (string, bool) {
				return filepath.Join(f.dir, "inbox", id), id == "session" || id == "second"
			}
			configure := func() { f.mailbox.SetAttachmentContext(AttachmentContext{BlobStore: blobs, SessionInbox: inbox}) }
			f.opts.SessionInbox = inbox
			f.start()
			configure()
			device, key := f.seed("group-phone")
			m := bridgeTestMessage("shared-event", "shared-room", "session")
			m.ConvKind = Group
			m.RoomTitle = "Shared"
			m.Attachments = []wsattach.Descriptor{descriptor}
			if phase == "legacy-pending" {
				// Preserve the exact pre-upgrade job ID and JSON request.
				j := attachJob{ID: tuple(string(attachJobDevice), device.DeviceID, m.ConvID, m.EventID), Source: attachJobDevice,
					Request: attachJobRequest{Device: m, ClientID: device.DeviceID, SlotID: device.SlotID, Attachments: m.Attachments}}
				if err := f.mailbox.queueAttachJob(j); err != nil {
					t.Fatal(err)
				}
			} else {
				f.inbound(device, key, 1, "first-frame", m)
			}
			wstestutil.WaitSignal(t, "first recipient download held", entered)
			received := map[string]bool{}
			check := func() {
				got := inboundTestDelivery(t, f)
				if received[got.SessionReplyID] || !strings.Contains(got.Envelope.Content, m.Text) {
					t.Fatalf("duplicate or missing text: %+v", got)
				}
				received[got.SessionReplyID] = true
				dir, _ := inbox(got.SessionReplyID)
				inboundTestTag(t, dir, got, plain, 1)
			}
			completed := phase == "completed" || phase == "restart-completed"
			if completed {
				unblock.Do(func() { close(release) })
				check()
				inboundTestEmpty(t, f.mailbox)
			}
			if strings.HasPrefix(phase, "restart-") {
				if err := f.bridge.Close(); err != nil {
					t.Fatal(err)
				}
				opts := f.mailbox.opts
				if err := f.mailbox.Close(); err != nil {
					t.Fatal(err)
				}
				var err error
				f.mailbox, err = Open(f.dir, opts)
				if err != nil {
					t.Fatal(err)
				}
				f.opts.Mailbox = f.mailbox
				f.bridge, err = NewBridge(f.opts)
				if err != nil {
					t.Fatal(err)
				}
				configure()
				if err := f.bridge.Start(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			// Replay the first target too: legacy IDs and retained admissions must
			// dedupe only that recipient, never the second member of the group.
			f.inbound(device, key, 2, "first-replay", m)
			m.SessionReplyID = "second"
			f.inbound(device, key, 3, "second-frame", m)
			if !completed {
				inboundTestJobs(t, f.mailbox, func(jobs map[string]attachJob) bool { return len(jobs) == 2 })
			}
			unblock.Do(func() { close(release) })
			for len(received) < 2 {
				check()
			}
			inboundTestEmpty(t, f.mailbox)
			if !received["session"] || !received["second"] || blobs.calls.Load() != map[bool]int64{false: 2, true: 3}[phase == "restart-pending"] {
				t.Fatalf("recipients=%v downloads=%d", received, blobs.calls.Load())
			}
			if len(f.deliveries) != 0 {
				t.Fatal(fmt.Sprint("duplicate deliveries: ", len(f.deliveries)))
			}
		})
	}
}
