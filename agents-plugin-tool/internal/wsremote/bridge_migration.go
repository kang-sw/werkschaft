package wsremote

import (
	"context"
	"encoding/json"
	"time"
)

// All migration transport state belongs to the bridge actor. Each relay has its
// own ordered receive queue, watermark and ACK stream; sequence spaces never mix.
type bridgeMigration struct {
	remote   RemoteTransport
	config   ServeConfig
	inbound  []TransportEvent
	retry    time.Time
	online   map[string]bool
	notified map[string]bool
	ready    bool
}

func (b *Bridge) resetLegacyRemote() error {
	b.closeLegacyRemote()
	l := b.opts.Store.legacy()
	if b.opts.Store.accountState().State != "member" || l.RelayURL == "" {
		return nil
	}
	c := ServeConfig{TransportKind: TransportDirectRelayWS, RelayURL: l.RelayURL, HostID: b.opts.Store.HostIdentity().HostID, HostToken: l.HostToken}
	key := bridgeWatermarkKey(c)
	r, err := b.opts.RemoteFactory(RelayWSTransportOptions{RelayURL: c.RelayURL, HostID: c.HostID, HostToken: c.HostToken,
		AfterSeq: func() uint64 { return b.opts.Store.Watermark(key) }, HTTPClient: b.opts.HTTPClient, Logf: b.opts.Logf})
	if err != nil {
		return err
	}
	if err = r.Connect(b.ctx); err != nil {
		_ = r.Close()
		return err
	}
	b.migration = bridgeMigration{remote: r, config: c, online: map[string]bool{}, notified: map[string]bool{}}
	return nil
}

func (b *Bridge) closeLegacyRemote() {
	if b.migration.remote != nil {
		_ = b.migration.remote.Close()
	}
	b.mu.Lock()
	for slot := range b.migration.online {
		if b.opts.Store.legacy().RelayURL != "" && !b.opts.Store.slotMoved(slot) {
			delete(b.online, slot)
		}
	}
	b.mu.Unlock()
	b.migration = bridgeMigration{}
}

func (b *Bridge) legacyFrames() <-chan TransportEvent {
	if b.migration.remote == nil {
		return nil
	}
	return b.migration.remote.Frames()
}

func (b *Bridge) transportForSlot(slot string) RemoteTransport {
	if b.opts.Store.legacy().RelayURL != "" && hostScopedSlot(slot) && !b.opts.Store.slotMoved(slot) && b.opts.Store.accountState().State == "member" {
		return b.migration.remote
	}
	return b.remote
}

func (b *Bridge) anyRemoteConnected() bool {
	return (b.remote != nil && b.remote.Status().State == ConnConnected) ||
		(b.migration.remote != nil && b.migration.remote.Status().State == ConnConnected)
}

func (b *Bridge) restoreLegacyOnline() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for slot := range b.migration.online {
		if !b.opts.Store.slotMoved(slot) {
			b.online[slot] = true
		}
	}
}

func (b *Bridge) accountRemoteEvent(ev TransportEvent) {
	base, _ := RelayHTTPBaseURL(b.opts.Store.accountState().RelayURL)
	accountSource := b.opts.Store.accountState().State == "member" && b.relay != nil && b.relay.baseURL == base
	if accountSource && (ev.Kind == TransportEventDeviceOnline || ev.Kind == TransportEventEnvelope) {
		if err := b.opts.Store.markSlotMoved(ev.SlotID); err != nil {
			b.warn("remote relay migration progress could not be saved")
			return // Do not ACK or reroute on unpersisted progress; replay recovers it.
		}
	}
	b.remoteEvent(ev)
	if ev.Kind == TransportEventConnected || ev.Kind == TransportEventDisconnected {
		b.restoreLegacyOnline()
	}
	b.finishRelayMove()
}

func (b *Bridge) legacyRemoteEvent(ev TransportEvent) {
	switch ev.Kind {
	case TransportEventConnected, TransportEventDisconnected:
		b.mu.Lock()
		for slot := range b.migration.online {
			if !b.opts.Store.slotMoved(slot) {
				delete(b.online, slot)
			}
		}
		b.mu.Unlock()
		b.migration.online = map[string]bool{}
		b.migration.notified = map[string]bool{}
		b.migration.inbound = nil
		b.migration.retry = time.Time{}
		for key, f := range b.flights {
			if b.transportForSlot(f.slotID) == b.migration.remote {
				delete(b.flights, key)
			}
		}
		if ev.Kind == TransportEventConnected {
			b.ackLegacyInbound()
			b.sendRelayMoveNotices()
		}
	case TransportEventEnvelope:
		b.migration.inbound = append(b.migration.inbound, ev)
	case TransportEventDeviceOnline:
		if _, ok := b.deviceForSlot(ev.SlotID); !ok || !hostScopedSlot(ev.SlotID) {
			return
		}
		b.migration.online[ev.SlotID] = true
		if !b.opts.Store.slotMoved(ev.SlotID) {
			b.remoteEvent(ev)
		}
	case TransportEventDeviceOffline:
		delete(b.migration.online, ev.SlotID)
		if !b.opts.Store.slotMoved(ev.SlotID) {
			b.remoteEvent(ev)
		}
	case TransportEventAccepted, TransportEventError:
		b.remoteEvent(ev)
	}
}

func (b *Bridge) processLegacyInbound() {
	if b.opts.Now().Before(b.migration.retry) {
		return
	}
	for len(b.migration.inbound) > 0 && b.migration.remote != nil {
		ev := b.migration.inbound[0]
		key := bridgeWatermarkKey(b.migration.config)
		watermark := b.opts.Store.Watermark(key)
		if ev.Seq > watermark && !b.admitRemote(ev) {
			b.migration.retry = b.opts.Now().Add(b.opts.RetryInitial)
			return
		}
		if ev.Seq > watermark {
			if b.opts.Store.SetWatermark(key, ev.Seq) != nil {
				return
			}
		}
		b.migration.inbound = b.migration.inbound[1:]
		b.migration.retry = time.Time{}
		b.ackLegacyInbound()
	}
}

func (b *Bridge) ackLegacyInbound() {
	if b.migration.remote == nil {
		return
	}
	_ = b.migration.remote.Send(b.ctx, TransportEnvelope{Kind: TransportSendAck, UpToSeq: b.opts.Store.Watermark(bridgeWatermarkKey(b.migration.config))})
}

func (b *Bridge) migrationReady(ctx context.Context) error {
	return b.call(ctx, func() error {
		// Retry construction after an activation-time factory failure.
		if b.migration.remote == nil {
			if err := b.resetLegacyRemote(); err != nil {
				return err
			}
		}
		b.migration.ready = true
		b.sendRelayMoveNotices()
		b.finishRelayMove()
		return nil
	})
}

func (b *Bridge) sendRelayMoveNotices() {
	if !b.migration.ready || b.migration.remote == nil {
		return
	}
	view := b.opts.Store.migrationStatus()
	if view == nil {
		return
	}
	raw, _ := json.Marshal(struct {
		V          int                     `json:"v"`
		Type       string                  `json:"type"`
		Upsert     []SessionDirectoryEntry `json:"upsert"`
		Remove     []string                `json:"remove"`
		TS         string                  `json:"ts"`
		RelayMoved struct {
			RelayURL string `json:"relay_url"`
		} `json:"relay_moved"`
	}{V: 1, Type: "directory_delta", Upsert: []SessionDirectoryEntry{}, Remove: []string{}, TS: stamp(b.opts.Now()),
		RelayMoved: struct {
			RelayURL string `json:"relay_url"`
		}{b.opts.Store.ServeConfig().RelayURL}})
	for _, row := range view.Unmoved {
		// One queued notice per connection is sufficient. Repeating it on every
		// roster poll would fill an offline legacy device's bounded relay queue.
		if b.migration.notified[row.SlotID] {
			continue
		}
		if d, ok := b.opts.Store.Device(row.DeviceID); ok {
			if b.sendEphemeral(d, raw) == nil {
				b.migration.notified[row.SlotID] = true
			}
		}
	}
}

func (b *Bridge) finishRelayMove() {
	if b.opts.Store.accountState().State != "member" {
		return
	}
	view := b.opts.Store.migrationStatus()
	if view == nil || len(view.Unmoved) > 0 {
		return
	}
	if b.opts.Store.endRelayMove() != nil {
		b.warn("remote relay migration cleanup failed")
		return
	}
	// At natural completion all legacy online slots now route to the account.
	b.migration.online = nil
	b.closeLegacyRemote()
}
