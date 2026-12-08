package wsremote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"golang.org/x/net/websocket"
)

type meshFrame struct {
	Type       string                   `json:"type"`
	SrcHost    string                   `json:"src_host,omitempty"`
	DstHost    string                   `json:"dst_host,omitempty"`
	EnvelopeID string                   `json:"envelope_id,omitempty"`
	Ciphertext string                   `json:"ciphertext,omitempty"`
	Seq        uint64                   `json:"seq,omitempty"`
	UpToSeq    uint64                   `json:"up_to_seq,omitempty"`
	Code       string                   `json:"code,omitempty"`
	Pause      *account.SignedMeshPause `json:"pause,omitempty"`
}

func (e *MeshEngine) connect(ctx context.Context) error {
	e.state = ConnConnecting
	e.publishStatus()
	// Fetch before dialing as well: a relay without retained frames still has
	// the signed pause state. An unavailable GET must not permit an early drain.
	c, err := e.accountClient()
	if err != nil {
		return err
	}
	p, err := meshPauseGET(ctx, c)
	if err != nil {
		return err
	}
	if p != nil {
		if err = e.applyPause(ctx, *p); err != nil {
			return err
		}
	}
	base, _ := RelayWSBaseURL(e.binding.RelayURL)
	origin, _ := RelayHTTPBaseURL(e.binding.RelayURL)
	cursors := e.bridge.opts.Store.MeshCursors()
	hosts := make([]string, 0, len(cursors))
	for h := range cursors {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	parts := make([]string, 0, len(hosts))
	for _, h := range hosts {
		parts = append(parts, h+":"+strconv.FormatUint(cursors[h], 10))
	}
	cfg, err := websocket.NewConfig(base+"/v1/mesh/ws?after="+url.QueryEscape(strings.Join(parts, ",")), origin)
	if err != nil {
		return err
	}
	cfg.Protocol = []string{wsremoterelay.Protocol}
	cfg.Header.Set("Authorization", "Bearer "+e.bridge.opts.Store.ServeConfig().HostToken)
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, err := cfg.DialContext(dialCtx)
	cancel()
	if err != nil {
		return err
	}
	if e.bridge.opts.Store.meshBinding() != e.binding {
		closeRelaySocket(ws)
		return meshAccountError("not_member")
	}
	ws.MaxPayloadBytes = wsremoterelay.MaxFrameBytes
	socketCtx, stop := context.WithCancel(ctx)
	e.ws = ws
	e.socketCancel = stop
	e.flushed = false
	e.state = ConnConnected
	e.retryNotices()
	e.nextPing = time.Now().Add(25 * time.Second)
	e.backoff = e.bridge.opts.RetryInitial
	e.readers.Add(1)
	go func() {
		defer e.readers.Done()
		closeOnCancel := context.AfterFunc(socketCtx, func() { closeRelaySocket(ws) })
		defer closeOnCancel()
		for {
			_ = ws.SetReadDeadline(time.Now().Add(45 * time.Second))
			var raw string
			err := websocket.Message.Receive(ws, &raw)
			var frame meshFrame
			if err == nil {
				if raw == "pong" {
					continue
				}
				if raw == "ping" {
					frame.Type = "ping"
				} else {
					err = json.Unmarshal([]byte(raw), &frame)
				}
			}
			select {
			case e.reads <- meshRead{ws, frame, err}:
			case <-socketCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return nil
}

func (e *MeshEngine) write(f meshFrame) error {
	if e.ws == nil {
		return fmt.Errorf("wsremote: mesh disconnected")
	}
	deadline := time.Now().Add(15 * time.Second)
	if !e.shutdownDeadline.IsZero() && e.shutdownDeadline.Before(deadline) {
		deadline = e.shutdownDeadline
	}
	_ = e.ws.SetWriteDeadline(deadline)
	if f.Type == "ping" || f.Type == "pong" {
		return websocket.Message.Send(e.ws, f.Type)
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return websocket.Message.Send(e.ws, string(raw))
}

func (e *MeshEngine) frame(ctx context.Context, f meshFrame) error {
	switch f.Type {
	case "ping":
		return e.write(meshFrame{Type: "pong"})
	case "mesh_paused", "mesh_resumed":
		if f.Pause != nil {
			return e.applyPause(ctx, *f.Pause)
		}
	case "flush_complete":
		e.flushed = true
		// Re-ACK durable cursors even when the previous ACK itself was lost.
		for host, seq := range e.bridge.opts.Store.MeshCursors() {
			if err := e.write(meshFrame{Type: "ack", SrcHost: host, UpToSeq: seq}); err != nil {
				return err
			}
		}
		if err := e.sendSnapshots(); err != nil {
			return err
		}
		return e.sendHeads()
	case "envelope":
		if !meshHostPattern.MatchString(f.SrcHost) || f.Seq == 0 {
			return nil
		}
		cursor := e.bridge.opts.Store.MeshCursors()[f.SrcHost]
		if f.Seq > cursor {
			consumeCap, err := e.applyInbound(ctx, f)
			if err != nil {
				return err
			}
			if err := e.bridge.opts.Store.advanceMeshCursor(f.SrcHost, f.Seq, &e.binding); err != nil {
				return err
			}
			// Consume capSeen only after the snapshot cursor commits so a
			// cursor-failure replay does not clear advertised features.
			if consumeCap {
				delete(e.capSeen, f.SrcHost)
			}
		}
		return e.write(meshFrame{Type: "ack", SrcHost: f.SrcHost, UpToSeq: max(cursor, f.Seq)})
	case "accepted":
		if row, ok := e.flights[f.EnvelopeID]; ok && row.PeerHostID == f.DstHost {
			if err := e.store.MeshAccepted(row.Seq); err != nil {
				return err
			}
			delete(e.flights, f.EnvelopeID)
		}
	case "error":
		if f.Code == "mesh_paused" {
			c, err := e.accountClient()
			if err != nil {
				return err
			}
			p, err := meshPauseGET(ctx, c)
			if err != nil {
				return err
			}
			if p != nil {
				return e.applyPause(ctx, *p)
			}
			return fmt.Errorf("wsremote: mesh pause record unavailable")
		}
		row, ok := e.flights[f.EnvelopeID]
		if !ok || row.PeerHostID != f.DstHost {
			return nil
		}
		if f.Code == "not_member" {
			if isMeshMailKind(row.Kind) {
				removed, err := e.store.MeshReceipt(row.PeerHostID, row.MailID, "delivered", "")
				if err != nil {
					return err
				}
				if removed != nil {
					e.refusedNotice(*removed, "peer_unavailable")
				}
			} else if err := e.store.MeshAccepted(row.Seq); err != nil {
				return err
			}
			delete(e.flights, f.EnvelopeID)
		} else {
			// Backoff applies to rate limits and transient store/protocol errors;
			// retain the durable row and reconnect without spinning on the frame.
			return fmt.Errorf("wsremote: mesh send refused")
		}
	}
	return nil
}

func (e *MeshEngine) inbound(ctx context.Context, f meshFrame) error {
	consumeCap, err := e.applyInbound(ctx, f)
	if err != nil {
		return err
	}
	if consumeCap {
		delete(e.capSeen, f.SrcHost)
	}
	return nil
}

func (e *MeshEngine) applyInbound(ctx context.Context, f meshFrame) (bool, error) {
	if e.paused {
		return false, nil
	}
	peer, ok := e.peers[f.SrcHost]
	if !ok {
		return false, nil
	}
	host := e.bridge.opts.Store.HostIdentity()
	key, err := DeriveMeshKey(host.PrivateKey, peer.key, e.binding.AccountID, f.SrcHost, host.HostID)
	if err != nil {
		return false, nil
	}
	raw, err := OpenMesh(key, e.binding.AccountID, f.SrcHost, host.HostID, f.EnvelopeID, f.Ciphertext)
	if err != nil {
		return false, nil
	}
	p, disposition, err := DecodeMeshPayload(raw)
	if err != nil || disposition == MeshIgnore {
		return false, nil
	}
	switch p.Kind {
	case "room_manifest":
		return false, e.roomAdmission(e.store.AdmitRoomManifest(f.SrcHost, *p.Manifest))
	case "room_event":
		return false, e.roomAdmission(e.store.AdmitRoomEvent(ctx, f.SrcHost, *p.RoomEvent))
	case "room_control":
		return false, e.roomAdmission(e.store.AdmitRoomControl(f.SrcHost, *p.Control))
	case "attach_mail":
		return false, e.store.admitMeshAttachments(ctx, f.SrcHost, peer.label, *p.AttachMail)
	case "mail":
		m := p.Mail
		_, err = e.store.AdmitMesh(ctx, MeshInbound{SrcHostID: f.SrcHost, SrcHostLabel: peer.label, MailID: m.MailID,
			FromSession: m.FromSession, FromLabel: m.FromLabel, ToSession: m.ToSession, Text: m.Text, Hops: m.Hops})
		return false, err
	case "receipt":
		r := p.Receipt
		row, err := e.store.MeshReceipt(f.SrcHost, r.MailID, r.Status, r.Reason)
		if err != nil {
			return false, err
		}
		if row != nil && r.Status == "refused" {
			e.refusedNotice(*row, r.Reason)
		}
	case "breaker":
		b := p.Breaker
		if _, ok := e.sessions[b.ToSession]; !ok {
			return false, nil
		}
		until, _ := time.Parse(time.RFC3339Nano, b.Until)
		edge := MeshEdge{MeshEndpoint{f.SrcHost, b.FromSession}, MeshEndpoint{host.HostID, b.ToSession}}
		if e.loop.InstallPeerBreaker(edge, until) {
			until = minTime(until, e.bridge.opts.Now().Add(meshBreakerOpen))
			e.breakerNotice(b.ToSession, e.peerSession(f.SrcHost, b.FromSession), until)
		}
	case "host_capabilities":
		if err = e.bridge.opts.Store.setPeerFeatures(f.SrcHost, p.Features, &e.binding); err != nil {
			return false, err
		}
		e.capSeen[f.SrcHost] = true
		e.publishPeerFeatures()
	case "directory_snapshot", "directory_delta":
		d, _ := e.bridge.opts.Store.MeshPeerDirectory(f.SrcHost)
		d.HostID = f.SrcHost
		d.HostLabel = peer.label
		if p.Kind == "directory_snapshot" {
			d.Entries = p.Entries
		} else {
			entries := map[string]SessionDirectoryEntry{}
			for _, s := range d.Entries {
				entries[s.SessionReplyID] = s
			}
			for _, id := range p.Remove {
				delete(entries, id)
			}
			for _, s := range p.Upsert {
				entries[s.SessionReplyID] = s
			}
			d.Entries = []SessionDirectoryEntry{}
			for _, s := range entries {
				d.Entries = append(d.Entries, s)
			}
			sort.Slice(d.Entries, func(i, j int) bool { return d.Entries[i].SessionReplyID < d.Entries[j].SessionReplyID })
		}
		if err = e.bridge.opts.Store.putMeshPeerDirectory(d, &e.binding); err != nil {
			return false, err
		}
		consumeCap := false
		if p.Kind == "directory_snapshot" {
			if !e.capSeen[f.SrcHost] {
				if err = e.bridge.opts.Store.setPeerFeatures(f.SrcHost, []string{}, &e.binding); err != nil {
					return false, err
				}
				e.publishPeerFeatures()
			}
			consumeCap = true
		}
		e.feedDirectory()
		return consumeCap, nil
	case "roster_head":
		return false, e.rosterHead(ctx, f.SrcHost, *p.Head)
	}
	return false, nil
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (e *MeshEngine) sendPayload(peer string, p MeshPayload) error {
	if e.paused || !e.flushed || e.ws == nil {
		return nil
	}
	p.V = 1
	p.SentAt = stamp(e.bridge.opts.Now())
	raw, err := EncodeMeshPayload(p)
	if err != nil {
		return err
	}
	id, err := RandomEnvelopeID()
	if err != nil {
		return err
	}
	return e.sendSealed(peer, id, raw)
}
func (e *MeshEngine) sendSealed(peer, id string, raw []byte) error {
	p, ok := e.peers[peer]
	if !ok {
		return meshAccountError("not_member")
	}
	host := e.bridge.opts.Store.HostIdentity()
	key, err := DeriveMeshKey(host.PrivateKey, p.key, e.binding.AccountID, host.HostID, peer)
	if err != nil {
		return err
	}
	wire, err := SealMesh(key, e.binding.AccountID, host.HostID, peer, id, raw)
	if err != nil {
		return err
	}
	return e.write(meshFrame{Type: "send", DstHost: peer, EnvelopeID: id, Ciphertext: wire})
}
func (e *MeshEngine) drain() error {
	rows, err := e.store.PendingMeshOutbox(64)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if _, ok := e.peers[r.PeerHostID]; !ok {
			if isMeshMailKind(r.Kind) {
				removed, err := e.store.MeshReceipt(r.PeerHostID, r.MailID, "delivered", "")
				if err != nil {
					return err
				}
				if removed != nil {
					e.refusedNotice(*removed, "peer_unavailable")
				}
			} else if err = e.store.MeshAccepted(r.Seq); err != nil {
				return err
			}
			continue
		}
		if e.roomAttachmentBlocked(r) {
			continue
		}
		// Sequence identifies immutable payload rows across reconnect/restart.
		// A consumed receipt replaces delivered with a fresh sequence.
		sum := sha256.Sum256([]byte(fmt.Sprintf("ws-mesh-outbox-v1/%s/%d/%d/%s", e.binding.AccountID, e.binding.Epoch, r.Seq, r.MailID)))
		id := hex.EncodeToString(sum[:16])
		if _, ok := e.flights[id]; ok {
			continue
		}
		if err = e.sendSealed(r.PeerHostID, id, r.PayloadJSON); err != nil {
			return err
		}
		e.flights[id] = r
	}
	return nil
}
func (e *MeshEngine) sendSnapshotWithEntries(host string, entries []SessionDirectoryEntry) error {
	features := e.attachmentHostFeatures()
	if err := e.sendPayload(host, MeshPayload{Kind: "host_capabilities", Features: features}); err != nil {
		return err
	}
	return e.sendPayload(host, MeshPayload{Kind: "directory_snapshot", Entries: entries})
}
func (e *MeshEngine) sendSnapshot(host string) error {
	entries := []SessionDirectoryEntry{}
	if e.enabled {
		entries = FilterRemoteSessions(e.bridge.ListSessions())
	}
	return e.sendSnapshotWithEntries(host, entries)
}
func (e *MeshEngine) sendSnapshots() error {
	remoteNext := FilterRemoteSessions(e.bridge.ListSessions())
	entries := []SessionDirectoryEntry{}
	if e.enabled {
		entries = remoteNext
	}
	for host := range e.peers {
		if err := e.sendSnapshotWithEntries(host, entries); err != nil {
			return err
		}
	}
	e.resetDirDebounce()
	e.directory = remoteNext
	return nil
}
func (e *MeshEngine) sendHeads() error {
	head := e.roster.Head()
	for host := range e.peers {
		if err := e.sendPayload(host, MeshPayload{Kind: "roster_head", Head: &head}); err != nil {
			return err
		}
	}
	return nil
}
func (e *MeshEngine) feedDirectory() {
	rows := []MeshPeerSession{}
	for _, d := range e.bridge.opts.Store.MeshPeerDirectories() {
		peer, ok := e.peers[d.HostID]
		if !ok {
			continue
		}
		for _, s := range d.Entries {
			rows = append(rows, MeshPeerSession{d.HostID, peer.label, s.SessionReplyID, s.SessionLabel})
		}
	}
	e.store.SetMeshDirectory(rows)
}
func (e *MeshEngine) peerSession(host, id string) MeshPeerSession {
	p := MeshPeerSession{HostID: host, HostLabel: e.peers[host].label, SessionID: id, SessionLabel: id}
	if d, ok := e.bridge.opts.Store.MeshPeerDirectory(host); ok {
		for _, s := range d.Entries {
			if s.SessionReplyID == id {
				p.SessionLabel = s.SessionLabel
				break
			}
		}
	}
	if p.HostLabel == "" {
		p.HostLabel = host
	}
	if p.SessionLabel == id {
		e.store.mu.Lock()
		for _, prior := range e.store.mesh.peers {
			if prior.Peer.HostID == host && prior.Peer.SessionID == id && prior.Peer.SessionLabel != "" {
				p.SessionLabel = prior.Peer.SessionLabel
				break
			}
		}
		e.store.mu.Unlock()
	}
	return p
}
func (e *MeshEngine) rosterHead(ctx context.Context, host string, head account.Head) error {
	binding := e.binding
	if head.Seq > e.roster.Head().Seq {
		_ = e.bridge.account.Sync(ctx)
		if err := e.refresh(); err != nil {
			return err
		}
		if !e.bound || e.binding != binding {
			return meshAccountError("not_member")
		}
	}
	reason := ""
	if head.Seq > e.roster.Head().Seq {
		reason = "unavailable"
	} else {
		hash := account.ZeroHash
		if head.Seq > 0 {
			entry := e.roster.Entries(head.Seq - 1)[0]
			id, _ := account.RecordID(entry.Record)
			hash = account.EntryHash(entry.Seq, entry.PrevHash, id)
		}
		if hash != head.Hash {
			reason = "hash_mismatch"
		}
	}
	if reason == "" {
		delete(e.warnings, host)
	} else {
		e.warnings[host] = MeshRosterWarning{host, e.peers[host].label, head.Seq, reason}
	}
	return nil
}
