package wsremote

import (
	"context"
	"encoding/json"
	"io"
	"sort"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
)

type bridgeAttachmentRelay struct {
	client          *wsblob.Client
	relayURL, token string
}

type bridgeAttachmentCapabilities struct {
	client     atomic.Pointer[bridgeAttachmentRelay]
	capable    atomic.Bool
	meshDirty  atomic.Bool
	advertised bool // bridge actor only
}

func appendAttachmentOwner(slots []RoomOwnerSlot, d PairedDevice, features []string) []RoomOwnerSlot {
	for _, f := range features {
		if f == "attachments" {
			return append(slots, RoomOwnerSlot{d.DeviceID, d.SlotID})
		}
	}
	return slots
}

func (b *Bridge) AttachOwnerSlots() []RoomOwnerSlot {
	slots := []RoomOwnerSlot{}
	if v := b.room.slots.Load(); v != nil && v.binding == b.opts.Store.meshBinding() {
		slots = append(slots, v.attachments...)
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].SlotID < slots[j].SlotID })
	return slots
}

func (b *Bridge) attachmentCapable() bool { return b.attachment.capable.Load() }
func (b *Bridge) setAttachmentCapable(capable bool) {
	if b.attachment.capable.Swap(capable) != capable {
		b.markDirectoryImmediate()
		signalBridge(b.directoryWake)
		b.wakeTransfers()
		b.attachment.meshDirty.Store(true)
		if b.mesh != nil {
			signalBridge(b.mesh.wake)
		}
	}
}

func (b *Bridge) initAttachmentContext() {
	m, ok := b.opts.Mailbox.(interface{ SetAttachmentContext(AttachmentContext) })
	if !ok {
		return
	}
	inbox := b.opts.SessionInbox
	if inbox == nil {
		inbox = func(string) (string, bool) { return "", false }
	}
	m.SetAttachmentContext(AttachmentContext{BlobStore: bridgeBlobStore{b}, Capable: b.attachmentCapable,
		SessionInbox: inbox, AttachOwnerSlots: b.AttachOwnerSlots, Notify: func() { signalBridge(b.wake) }})
}

func (b *Bridge) clearAttachmentRelay() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attachment.client.Store(nil)
	b.setAttachmentCapable(false)
}

func (b *Bridge) resetAttachmentRelay(c ServeConfig) {
	if c.TransportKind == TransportLocalOnly {
		return
	}
	base, err := RelayHTTPBaseURL(c.RelayURL)
	if err != nil {
		return
	}
	client, err := wsblob.NewClient(base, wsblob.Credentials{HostID: c.HostID, Token: c.HostToken}, wsblob.Options{HTTPClient: b.opts.HTTPClient})
	if err != nil {
		return
	}
	b.mu.Lock()
	b.attachment.client.Store(&bridgeAttachmentRelay{client: client, relayURL: c.RelayURL, token: c.HostToken})
	b.mu.Unlock()
}

func (b *Bridge) refreshAttachmentHealth(ctx context.Context, relayURL, token string) {
	client := b.attachment.client.Load()
	c := b.opts.Store.ServeConfig()
	if client == nil || c.TransportKind == TransportLocalOnly || c.RelayURL != relayURL || c.HostToken != token || client.relayURL != relayURL || client.token != token {
		return
	}
	blobs, _, err := client.client.Health(ctx)
	// A concurrent reconnect must not publish a stale probe for prior credentials.
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.attachment.client.Load() == client {
		b.setAttachmentCapable(err == nil && blobs)
	}
}

type bridgeBlobStore struct{ b *Bridge }

func (s bridgeBlobStore) Health(ctx context.Context) (bool, int64, error) {
	if c := s.b.attachment.client.Load(); c != nil {
		return c.client.Health(ctx)
	}
	return false, 0, ErrClosed
}
func (s bridgeBlobStore) Put(ctx context.Context, id string, body io.ReaderAt, size int64) error {
	if c := s.b.attachment.client.Load(); c != nil {
		return c.client.Put(ctx, id, body, size)
	}
	return ErrClosed
}
func (s bridgeBlobStore) Get(ctx context.Context, id string, size int64) (io.ReadCloser, error) {
	if c := s.b.attachment.client.Load(); c != nil {
		return c.client.Get(ctx, id, size)
	}
	return nil, ErrClosed
}

func (b *Bridge) attachmentSnapshot(entries []SessionDirectoryEntry, local bool) ([]byte, error) {
	base := DirectorySnapshotEnvelope{1, "directory_snapshot", entries, stamp(b.opts.Now())}
	capable := b.attachmentCapable()
	if local {
		capable = false
		return json.Marshal(struct {
			DirectorySnapshotEnvelope
			Attachments bool `json:"attachments"`
		}{base, capable})
	}
	return json.Marshal(struct {
		RoomDirectorySnapshotEnvelope
		Attachments bool `json:"attachments"`
	}{RoomDirectorySnapshotEnvelope{base, b.daemonRoomFanout()}, capable})
}

func (b *Bridge) publishAttachmentCapability() {
	capable := b.attachmentCapable()
	if capable == b.attachment.advertised {
		return
	}
	b.attachment.advertised = capable
	raw, _ := json.Marshal(struct {
		DirectoryDeltaEnvelope
		Attachments *bool `json:"attachments,omitempty"`
	}{DirectoryDeltaEnvelope{1, "directory_delta", []SessionDirectoryEntry{}, []string{}, stamp(b.opts.Now())}, &capable})
	b.sendOnline(raw)
}

func encodeAttachmentReply(row OutboxRow, local bool, conv, session, text, ts string, seq int64) ([]byte, error) {
	var p struct {
		Attachments []wsattach.Descriptor `json:"attachments"`
	}
	if err := json.Unmarshal(row.PayloadJSON, &p); err != nil {
		return nil, err
	}
	if local {
		p.Attachments = nil
	}
	return json.Marshal(ReplyEnvelope{V: 1, Type: "reply", EventID: row.EventID, ConvID: conv, Handle: row.Handle, SessionReplyID: session, Text: text, TS: ts, Seq: seq, Attachments: p.Attachments})
}
