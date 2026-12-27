package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

func (b *Bridge) remoteEvent(ev TransportEvent) {
	b.roomSyncEvent(ev)
	switch ev.Kind {
	case TransportEventConnected:
		if b.activeRemoteGen.Load() != 0 && !b.remoteHasCallback.Load() {
			b.setConnState(ConnConnected)
		}
		c := b.opts.Store.ServeConfig()
		b.refreshAttachmentHealth(b.ctx, c.RelayURL, c.HostToken)
		b.flights = map[string]bridgeFlight{}
		b.mu.Lock()
		b.online = map[string]bool{}
		b.mu.Unlock()
		b.recoverPairing()
		b.ackInbound()
	case TransportEventDisconnected:
		b.mu.Lock()
		remote := b.remote
		b.online = map[string]bool{}
		b.mu.Unlock()
		if b.activeRemoteGen.Load() != 0 && !b.remoteHasCallback.Load() {
			st := ConnError
			if remote != nil {
				if cur := remote.Status().State; cur != "" {
					st = cur
				}
			}
			b.setConnState(st)
		}
		b.flights = map[string]bridgeFlight{}
		b.inbound = nil
	case TransportEventDeviceOnline:
		b.dropPushCooldown(ev.SlotID)
		if d, ok := b.deviceForSlot(ev.SlotID); ok {
			b.flushBeforeOnlineSnapshot()
			b.mu.Lock()
			b.online[ev.SlotID] = true
			b.mu.Unlock()
			raw, _ := b.attachmentSnapshot(b.directorySnapshot().remote, false)
			_ = b.sendEphemeral(d, raw)
		}
	case TransportEventDeviceOffline:
		b.mu.Lock()
		delete(b.online, ev.SlotID)
		b.mu.Unlock()
	case TransportEventPairRedeemed:
		if b.pairing != nil {
			if _, err := b.pairing.Approve(b.ctx, ev.PairingCode, ev.ClientBlob); err != nil {
				b.warn("remote pairing approval failed")
				b.recoverPairs = true
				b.pairRecoveryAt = b.opts.Now().Add(b.pairingRecoveryDelay(err))
			}
		}
	case TransportEventEnvelope:
		// Relay host sequences are global across devices; preserve receive order
		// so a transient admission failure cannot be skipped by a later ACK.
		b.inbound = append(b.inbound, ev)
	case TransportEventAccepted:
		key := tuple(ev.SlotID, ev.EnvelopeID)
		if flight, ok := b.flights[key]; ok {
			if d, ok := b.deviceForSlot(ev.SlotID); ok {
				b.queuePush(d, flight.row)
			}
			if b.opts.Mailbox.AckOutbox(flight.row.Seq) == nil {
				delete(b.flights, key)
				delete(b.retries, flight.row.Seq)
				delete(b.pushed, flight.row.Seq)
			}
		}
	case TransportEventError:
		for key, flight := range b.flights {
			if ev.SlotID != "" && ev.SlotID != flight.slotID {
				continue
			}
			if ev.EnvelopeID != "" && ev.EnvelopeID != NormalizeWireEnvelopeID(flight.row.EventID) {
				continue
			}
			delete(b.flights, key)
			if ev.ErrorCode == "invalid_envelope_id" && ev.SlotID != "" && ev.EnvelopeID != "" {
				b.warn("remote bridge dropped an outbox row rejected for invalid envelope ID")
				if b.opts.Mailbox.AckOutbox(flight.row.Seq) != nil {
					b.scheduleRetry(flight.row.Seq)
				}
			} else {
				b.scheduleRetry(flight.row.Seq)
			}
		}
	}
}

func (b *Bridge) localEvent(ev TransportEvent) {
	if !ev.TrustedLocal || ev.SlotID != LocalDrawerClientID {
		return
	}
	switch ev.Kind {
	case TransportEventEnvelope:
		var m MessageEnvelope
		if json.Unmarshal([]byte(ev.Ciphertext), &m) != nil || m.Type != "message" {
			return
		}
		_, err := b.opts.Mailbox.AdmitInbound(b.ctx, inboundMessage(m, LocalDrawerClientID, true))
		var refused *Error
		if errors.As(err, &refused) {
			raw, _ := b.rejected(m, refused.Code)
			_ = b.local.Send(b.ctx, TransportEnvelope{Ciphertext: string(raw), ConvID: m.ConvID})
		}
	case TransportEventLocalAck:
		rows, err := b.opts.Mailbox.ListPendingOutbox(LocalDrawerClientID, 0)
		if err != nil {
			return
		}
		for _, row := range rows {
			conv := row.ConvID
			if conv == "" {
				conv = "_system"
			}
			if conv != ev.ConvID {
				continue
			}
			if (ev.Seq > 0 && uint64(row.Seq) == ev.Seq) || (ev.Seq == 0 && uint64(row.Seq) <= ev.UpToSeq) {
				if b.opts.Mailbox.AckOutbox(row.Seq) == nil {
					delete(b.localSent, row.Seq)
				}
			}
		}
	}
}

func inboundMessage(m MessageEnvelope, client string, local bool) InboundRequest {
	return InboundRequest{ClientID: client, ConvID: m.ConvID, EventID: m.EventID, SessionReplyID: m.SessionReplyID,
		ConvKind: m.ConvKind, RoomTitle: m.RoomTitle, Sender: m.Sender, Members: m.Members, Content: m.Text, TrustedLocal: local}
}

func (b *Bridge) rejected(m MessageEnvelope, code ErrorCode) ([]byte, error) {
	id := NormalizeWireEnvelopeID("rejected:" + m.ConvID + ":" + m.SessionReplyID + ":" + m.EventID)
	return json.Marshal(ReceiptEnvelope{V: 1, Type: "receipt", EventID: id, OrigEventID: m.EventID, ConvID: m.ConvID,
		SessionReplyID: m.SessionReplyID, Status: "rejected", Reason: string(code), TS: stamp(b.opts.Now())})
}

func (b *Bridge) processInbound() {
	if b.opts.Now().Before(b.inboundRetry) {
		return
	}
	for len(b.inbound) > 0 && b.remote != nil {
		ev := b.inbound[0]
		key := bridgeWatermarkKey(b.opts.Store.ServeConfig())
		watermark := b.opts.Store.Watermark(key)
		if ev.Seq > watermark && !b.admitRemote(ev) {
			b.inboundRetry = b.opts.Now().Add(b.opts.RetryInitial)
			return
		}
		if ev.Seq > watermark {
			if b.opts.Store.SetWatermark(key, ev.Seq) != nil {
				return
			}
		}
		b.inbound = b.inbound[1:]
		b.inboundRetry = time.Time{}
		b.ackInbound()
	}
}

func (b *Bridge) ackInbound() {
	if b.remote == nil {
		return
	}
	key := bridgeWatermarkKey(b.opts.Store.ServeConfig())
	_ = b.remote.Send(b.ctx, TransportEnvelope{Kind: TransportSendAck, UpToSeq: b.opts.Store.Watermark(key)})
}

func (b *Bridge) admitRemote(ev TransportEvent) bool {
	d, ok := b.deviceForSlot(ev.SlotID)
	if !ok || ev.TrustedLocal {
		return true
	}
	h := b.opts.Store.HostIdentity()
	keys, err := DeriveDirectionalKeys(h.PrivateKey, d.PublicKey, h.HostID, d.SlotID)
	if err != nil {
		return true
	}
	raw, err := OpenEnvelope(keys.D2H, h.HostID, d.SlotID, "d2h", ev.EnvelopeID, ev.Ciphertext)
	if err != nil {
		return true
	}
	var header struct {
		V    int    `json:"v"`
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &header) != nil || header.V != 1 {
		return true
	}
	switch header.Type {
	case "transfer_approval_decision":
		return b.admitTransferDecision(d.SlotID, raw)
	case "push_prefs_upsert":
		return b.admitPushPrefs(d, raw)
	case "device_capabilities":
		return b.admitDeviceCapabilities(d, raw)
	case "room_manifest_upsert", "room_control":
		return b.admitRoomDevice(d.SlotID, header.Type, raw)
	case "message":
		var m MessageEnvelope
		if json.Unmarshal(raw, &m) != nil {
			return true
		}
		if len(m.Attachments) > 0 {
			return b.admitDeviceAttachments(d, m)
		}
		_, err = b.opts.Mailbox.AdmitInbound(b.ctx, inboundMessage(m, d.DeviceID, false))
		if err != nil {
			var refused *Error
			if !errors.As(err, &refused) {
				return false
			}
			receipt, _ := b.rejected(m, refused.Code)
			if b.sendEphemeral(d, receipt) != nil {
				return false
			}
		}
		if !b.admitRoomHuman(d.SlotID, m) {
			return false
		}
	case "push_subscribe":
		var p PushSubscribeEnvelope
		if json.Unmarshal(raw, &p) != nil {
			return true
		}
		push := DevicePushRecord{Endpoint: p.Push.Endpoint, P256DH: p.Push.P256DH, Auth: p.Push.Auth,
			VAPIDPublicKey: p.Push.VAPIDPublicKey, VAPIDPrivateKey: string(p.Push.VAPIDPrivateJWK)}
		if validateBridgePush(push, b.opts.HTTPClient) != nil {
			return true
		}
		d.Push = &push
		if b.opts.Store.UpsertDevice(d) != nil {
			return false
		}
	case "push_unsubscribe":
		d.Push = nil
		if b.opts.Store.UpsertDevice(d) != nil {
			return false
		}
	default:
		return true
	}
	return true
}

func validateBridgePush(p DevicePushRecord, client *http.Client) error {
	if _, _, err := webPushEndpoint(p.Endpoint, client != nil); err != nil {
		return err
	}
	if _, _, err := webPushVAPIDKey(p); err != nil {
		return err
	}
	_, _, err := webPushSubscriptionKeys(p)
	return err
}

func (b *Bridge) scheduleRetry(seq int64) {
	r := b.retries[seq]
	if r.delay == 0 {
		r.delay = b.opts.RetryInitial
	} else {
		r.delay = min(r.delay*2, b.opts.RetryMax)
	}
	r.next = b.opts.Now().Add(r.delay)
	b.retries[seq] = r
}
func (b *Bridge) expireFlights() {
	b.expireRoomFlights()
	now := b.opts.Now()
	for key, flight := range b.flights {
		if now.Sub(flight.sentAt) >= b.opts.AckTimeout {
			delete(b.flights, key)
			b.scheduleRetry(flight.row.Seq)
		}
	}
}
func (b *Bridge) drain() {
	b.drainRoomSync()
	if generation := b.local.attachmentGeneration(); generation != b.localGeneration {
		b.localGeneration = generation
		b.localSent = map[int64]bool{}
	}

	localRows, err := b.opts.Mailbox.ListPendingOutbox(LocalDrawerClientID, 0)
	if err == nil && b.local.ConnectedCount() > 0 {
		for _, row := range localRows {
			if b.localSent[row.Seq] {
				continue
			}
			raw, err := encodeOutbox(row, true)
			if err != nil {
				continue
			}
			conv := row.ConvID
			if conv == "" {
				conv = "_system"
			}
			if b.local.sendGeneration(b.ctx, TransportEnvelope{Ciphertext: string(raw), Seq: uint64(row.Seq), ConvID: conv}, b.localGeneration) != nil {
				break // Durable replay resumes on delivery ACK or the retry tick.
			}
			b.localSent[row.Seq] = true
		}
	}
	if !b.anyRemoteConnected() {
		return
	}
	for _, d := range b.opts.Store.ListDevices() {
		rows, err := b.opts.Mailbox.ListPendingOutbox(d.DeviceID, 0)
		if err != nil {
			continue
		}
		for _, row := range rows {
			key := tuple(d.SlotID, NormalizeWireEnvelopeID(row.EventID))
			if _, ok := b.flights[key]; ok {
				continue
			}
			if retry := b.retries[row.Seq]; !retry.next.IsZero() && b.opts.Now().Before(retry.next) {
				continue
			}
			raw, err := encodeOutbox(row, false)
			encodeErr := err != nil
			if err == nil {
				err = b.sendEncrypted(d, NormalizeWireEnvelopeID(row.EventID), raw)
			}
			if encodeErr || errors.Is(err, errEnvelopeTooLarge) {
				// Keep the durable row until the relay accepts its compact
				// replacement. A reconnect can safely replay the same wire ID.
				raw, _ = json.Marshal(SystemNoticeEnvelope{V: 1, Type: "system_notice",
					EventID: row.EventID, ConvID: row.ConvID,
					Text: "A reply or notice could not be delivered because it exceeded the wire envelope cap or was invalid.",
					TS:   stamp(bridgeNonzeroTime(row.CreatedAt, time.Time{}))})
				err = b.sendEncrypted(d, NormalizeWireEnvelopeID(row.EventID), raw)
				row.Kind = "system_notice"
			}
			if err != nil {
				b.scheduleRetry(row.Seq)
				continue
			}
			b.flights[key] = bridgeFlight{slotID: d.SlotID, row: row, sentAt: b.opts.Now()}
			b.queuePush(d, row)
		}
	}
}

func encodeOutbox(row OutboxRow, local bool) ([]byte, error) {
	var p struct {
		Status         string `json:"status"`
		Content        string `json:"content"`
		EventID        string `json:"event_id"`
		SessionReplyID string `json:"session_reply_id"`
		Reason         string `json:"reason"`
	}
	if err := json.Unmarshal(row.PayloadJSON, &p); err != nil {
		return nil, err
	}
	conv, seq := row.ConvID, int64(0)
	if local {
		seq = row.Seq
		if conv == "" {
			conv = "_system"
		}
	}
	ts := stamp(bridgeNonzeroTime(row.CreatedAt, time.Time{}))
	switch row.Kind {
	case "reply":
		return encodeAttachmentReply(row, local, conv, p.SessionReplyID, p.Content, ts, seq)
	case "receipt":
		return json.Marshal(ReceiptEnvelope{1, "receipt", row.EventID, p.EventID, conv, p.SessionReplyID, p.Status, p.Reason, ts, seq})
	case "turn_status":
		return json.Marshal(TurnStatusEnvelope{V: 1, Type: "turn_status", EventID: row.EventID, ConvID: conv, SessionReplyID: p.SessionReplyID, Status: p.Status, TS: ts, Seq: seq})
	case "system_notice":
		text := p.Content
		if p.Status == "gap" {
			text = string(row.PayloadJSON)
		}
		return json.Marshal(SystemNoticeEnvelope{1, "system_notice", row.EventID, conv, p.SessionReplyID, text, ts, seq})
	default:
		return nil, errors.New("wsremote: unsupported outbox kind")
	}
}

func (b *Bridge) queuePush(d PairedDevice, row OutboxRow) {
	if b.isOnline(d.SlotID) || d.Push == nil || b.pushed[row.Seq] {
		return
	}
	if row.Kind != "reply" {
		var p struct {
			Status string `json:"status"`
		}
		if row.Kind != "turn_status" || json.Unmarshal(row.PayloadJSON, &p) != nil || p.Status != "turn_ended_no_reply" {
			return
		}
	}
	b.pushed[row.Seq] = true
	b.enqueueWebPush(d, row.Seq, b.outboxPushRequest(row))
}
func (b *Bridge) flushPush() {
	for len(b.pushPending) > 0 {
		select {
		case b.pushJobs <- b.pushPending[0]:
			b.pushPending = b.pushPending[1:]
		default:
			return
		}
	}
}
func (b *Bridge) pushWorker() {
	defer b.workers.Done()
	for {
		select {
		case <-b.ctx.Done():
			return
		case job := <-b.pushJobs:
			current, ok := b.opts.Store.Device(job.device.DeviceID)
			if !ok || !reflect.DeepEqual(current.Push, job.device.Push) {
				continue
			}
			expired, _ := b.opts.PushSender.Send(b.ctx, *job.device.Push, job.payload)
			select {
			case b.pushResults <- bridgePushResult{job, expired}:
			case <-b.ctx.Done():
				return
			}
		}
	}
}
func (b *Bridge) completePush(result bridgePushResult) {
	if !result.expired {
		return
	}
	d, ok := b.opts.Store.Device(result.job.device.DeviceID)
	if !ok || !reflect.DeepEqual(d.Push, result.job.device.Push) {
		return
	}
	d.Push = nil
	if b.opts.Store.UpsertDevice(d) != nil {
		b.warn("remote push subscription cleanup failed")
	}
}

func (b *Bridge) ServeStatus() ServeStatusView {
	h, c := b.opts.Store.HostIdentity(), b.opts.Store.ServeConfig()
	b.mu.RLock()
	remote := b.remote
	b.mu.RUnlock()
	state := ConnDisconnected
	last := ""
	if remote != nil {
		s := remote.Status()
		state = s.State
	}
	// Transport error text may contain adapter-owned credentials. Views carry a
	// fixed diagnostic instead of reflecting arbitrary adapter errors.
	if state == ConnError {
		last = "remote transport error"
	}
	worker := b.opts.Store.CFDeployMetadata().WorkerName
	if worker == "" {
		worker = CFWorkerName(h.HostID)
	}
	return ServeStatusView{PWAOrigin: b.opts.Store.PWAOrigin(), PWAOriginOverride: b.opts.Store.PWAOriginOverride(), TransportKind: c.TransportKind, HostID: h.HostID, HostName: h.HostName,
		RelayURL: c.RelayURL, HasHostToken: c.HostToken != "", ConnectionState: state, LastError: last,
		PairedCount: len(b.opts.Store.ListDevices()), WorkerName: worker,
		HasStagedCFWorker: b.deploy.HasStagedWorker(), CanVerifyOnly: b.deploy.CanVerifyOnly(),
		ProtectionWarning: b.protectionWarning()}
}

// BridgeProtectionWarning is the status text for a salt-only keyring. It is
// fixed so the keyring path never reaches an HTTP client.
const BridgeProtectionWarning = "Remote bridge secrets use reduced salt-only protection because no machine identity was available when the keyring was created. Anyone with both remote-bridge.sqlite and the keyring (secret-keyring.json) can read the secrets. Protect backups of the keyring separately."

// protectionWarning derives the notice from the cached keyring state; it
// performs no file I/O.
func (b *Bridge) protectionWarning() string {
	if b.opts.Store == nil || b.opts.Store.opts.Secrets == nil || b.opts.Store.opts.Secrets.Warning() == "" {
		return ""
	}
	return BridgeProtectionWarning
}
func relayOrigin(raw string) string {
	base, err := RelayHTTPBaseURL(raw)
	if err != nil {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}
func (b *Bridge) UpdateServeConfig(ctx context.Context, u ServeConfigUpdate) (ServeStatusView, error) {
	if err := accountCredentialGuard(b.opts.Store.accountState().State); err != nil {
		return b.ServeStatus(), err
	}
	release, err := b.deploy.TryBeginOperation()
	if err != nil {
		return b.ServeStatus(), err
	}
	defer release()
	err = b.call(ctx, func() error {
		c := b.opts.Store.ServeConfig()
		if u.HostToken == "" && relayOrigin(c.RelayURL) != relayOrigin(u.RelayURL) {
			c.HostToken = ""
		}
		c.TransportKind, c.RelayURL = u.TransportKind, u.RelayURL
		if u.HostToken != "" {
			c.HostToken = u.HostToken
		}
		if err := validateBridgeConfig(c); err != nil {
			return err
		}
		if err := b.opts.Store.SetServeConfig(c); err != nil {
			return err
		}
		if c.TransportKind == TransportDirectRelayWS {
			if err := b.opts.Store.ClearCFOwnedDevices(); err != nil {
				return err
			}
		}
		if u.HostName != "" {
			if err := b.opts.Store.SetHostName(u.HostName); err != nil {
				return err
			}
		}
		return b.resetRemote(c)
	})
	return b.ServeStatus(), err
}
func (b *Bridge) CheckServeHealth(ctx context.Context, relayURL, hostToken string) (TransportHealth, error) {
	health, err := CheckRelayHealth(ctx, b.opts.HTTPClient, relayURL, b.opts.Store.HostIdentity().HostID, hostToken)
	b.refreshAttachmentHealth(ctx, relayURL, hostToken)
	return health, err
}
func (b *Bridge) StartCFDeploy(accountID string) (CFDeployStatus, error) {
	if err := accountCredentialGuard(b.opts.Store.accountState().State); err != nil {
		return CFDeployStatus{}, err
	}
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return CFDeployStatus{}, errors.New("wsremote: bridge is not started")
	}
	return b.deploy.Start(accountID)
}
func (b *Bridge) VerifyPendingCFDeploy() (CFDeployStatus, error) {
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return CFDeployStatus{}, errors.New("wsremote: bridge is not started")
	}
	return b.deploy.VerifyPending()
}

func (b *Bridge) DisconnectRemote(ctx context.Context) (ServeStatusView, error) {
	release, err := b.deploy.TryBeginOperation()
	if err != nil {
		return b.ServeStatus(), err
	}
	defer release()
	err = b.call(ctx, func() error {
		if err := b.opts.Store.DisconnectServeConfig(); err != nil {
			return err
		}
		return b.resetRemote(b.opts.Store.ServeConfig())
	})
	return b.ServeStatus(), err
}

func (b *Bridge) TeardownCFWorker(ctx context.Context, accountID string, force ...bool) (ServeStatusView, error) {
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return b.ServeStatus(), errors.New("wsremote: bridge is not started")
	}
	if state := b.account.Status().State; state == "member" || state == "enrolling" {
		return b.leaveSharedCF(ctx, len(force) > 0 && force[0])
	}
	err := b.deploy.Teardown(ctx, accountID, func(cbCtx context.Context) error {
		return b.call(cbCtx, func() error {
			cfg, meta := b.opts.Store.ServeConfig(), b.opts.Store.CFDeployMetadata()
			shouldPurgeCF := cfg.TransportKind == TransportCFOAuth || (cfg.TransportKind == TransportLocalOnly && meta.CFOwnedDevices)
			if !shouldPurgeCF {
				return b.opts.Store.ResetAfterCFTeardown(false)
			}
			for _, d := range b.opts.Store.ListDevices() {
				if err := b.opts.Mailbox.RevokeClient(d.DeviceID); err != nil {
					return err
				}
				rows, err := b.opts.Mailbox.ListPendingOutbox(d.DeviceID, 0)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if err := b.opts.Mailbox.AckOutbox(row.Seq); err != nil {
						return err
					}
					delete(b.retries, row.Seq)
					delete(b.pushed, row.Seq)
				}
				if err := b.opts.Store.DeleteDevice(d.DeviceID); err != nil {
					return err
				}
			}
			b.mu.Lock()
			b.online = map[string]bool{}
			b.mu.Unlock()
			b.flights = map[string]bridgeFlight{}
			if err := b.opts.Store.ResetAfterCFTeardown(true); err != nil {
				return err
			}
			return b.resetRemote(b.opts.Store.ServeConfig())
		})
	})
	return b.ServeStatus(), err
}

func (b *Bridge) CFDeployStatus() CFDeployStatus { return b.deploy.Status() }
func (b *Bridge) CancelCFDeploy() bool           { return b.deploy.Cancel() }
func (b *Bridge) CreatePairing(ctx context.Context, options ...PairingCreateOptions) (PairingCreateResult, error) {
	var result PairingCreateResult
	if _, _, err := (&PairingManager{account: b.account}).choosePairingScope(options); err != nil {
		return result, err
	}
	err := b.call(ctx, func() error {
		if b.pairing == nil {
			return &APIError{StatusCode: 409, Code: "relay_not_configured"}
		}
		var err error
		result, err = b.pairing.Create(ctx, options...)
		if err == nil {
			b.recoverPairs = true
			b.pairRecoveryAt = time.Time{}
		}
		return err
	})
	return result, err
}
func (b *Bridge) ListDevices() []DeviceView {
	out := []DeviceView{}
	for _, d := range b.opts.Store.ListDevices() {
		paired, seen := d.PairedAt, d.LastSeenAt
		if paired.IsZero() {
			paired = bridgeNonzeroTime(b.opts.Store.HostIdentity().CreatedAt, b.opts.Now())
		}
		if seen.IsZero() {
			seen = paired
		}
		out = append(out, DeviceView{d.DeviceID, d.Label, d.Kind, b.isOnline(d.SlotID), d.Push != nil, paired, seen})
	}
	return out
}
func (b *Bridge) RevokeDevice(ctx context.Context, deviceID string) error {
	return b.call(ctx, func() error {
		d, ok := b.opts.Store.Device(deviceID)
		if !ok {
			return refusal(PeerUnavailable, "unknown device")
		}
		if d.SlotID != "" {
			if d.SlotID == LocalDrawerClientID || !relayIDPattern.MatchString(d.SlotID) {
				return errors.New("wsremote: invalid slot ID")
			}
			if b.relay == nil {
				return errors.New("wsremote: relay is not configured; relay slot revocation cannot be confirmed")
			}
			if err := b.relay.RevokeSlot(ctx, d.SlotID); err != nil {
				return err
			}
		}
		return b.deletePairedDevice(d)
	})
}

var _ BridgeMailbox = (*Store)(nil)

func (b *Bridge) UpdatePWAOrigin(ctx context.Context, raw string) (ServeStatusView, error) {
	err := b.call(ctx, func() error { return b.opts.Store.SetPWAOrigin(raw) })
	return b.ServeStatus(), err
}
