package wsremote

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func (e *MeshEngine) accountClient() (*AccountClient, error) {
	if !e.bound {
		return nil, meshAccountError("not_member")
	}
	return NewAccountClient(e.binding.RelayURL, e.bridge.opts.Store.HostIdentity().HostID, e.bridge.opts.Store.ServeConfig().HostToken, e.bridge.opts.HTTPClient)
}
func meshPauseGET(ctx context.Context, c *AccountClient) (*account.SignedMeshPause, error) {
	var out struct {
		Pause *account.SignedMeshPause `json:"pause"`
	}
	err := c.request(ctx, "GET", "/v1/account/mesh-pause", nil, &out)
	return out.Pause, err
}
func (e *MeshEngine) verifyPause(ctx context.Context, p account.SignedMeshPause, held uint64) bool {
	err := e.roster.AcceptMeshPause(p, held)
	if accountErrorCode(err) == "unknown_issuer" {
		_ = e.bridge.account.Sync(ctx)
		// Rebuild from persisted, verified data without recursively restoring a
		// held record or sending directory changes inside pause verification.
		a := e.bridge.opts.Store.accountState()
		if a.State != "member" || e.bridge.opts.Store.meshBinding() != e.binding {
			return false
		}
		r, err := verifiedAccountRoster(a)
		if err != nil || r == nil {
			return false
		}
		e.roster = r
		err = r.AcceptMeshPause(p, held)
		return err == nil
	}
	return err == nil
}

func (e *MeshEngine) applyPause(ctx context.Context, p account.SignedMeshPause) error {
	held := uint64(0)
	if old, ok := e.bridge.opts.Store.HeldMeshPause(e.binding.AccountID); ok {
		held = old.Record.PauseSeq
	}
	if p.Record.PauseSeq <= held || !e.verifyPause(ctx, p, held) {
		return nil
	}
	discard := p.Record.Paused || p.Record.PauseSeq > held+1
	if discard {
		// Close before taking Store.mu: an old in-flight send commits first and
		// is discarded; all later sends fail without writing. Gap resumes use
		// the same temporary closure and reopen only after their notices.
		e.paused = true
		e.pauseSeq = p.Record.PauseSeq
		e.publishGate()
	}
	if err := e.bridge.opts.Store.setHeldMeshPause(e.binding.AccountID, p, &e.binding); err != nil {
		e.ready = false
		return err
	}
	err := e.finishPause(p, discard)
	if err != nil {
		e.ready = false
	}
	return err
}
func (e *MeshEngine) restorePause(p account.SignedMeshPause) error {
	// The persisted record was authenticated before its commit. Recheck the
	// client rule against the current roster (pauses survive signer retirement).
	if e.roster.AcceptMeshPause(p, 0) != nil {
		return nil
	}
	_, applied := e.store.meshEngineMarker()
	discard := p.Record.Paused || p.Record.PauseSeq > applied+1
	if discard {
		e.paused = true
		e.pauseSeq = p.Record.PauseSeq
		e.publishGate()
	}
	return e.finishPause(p, discard)
}
func (e *MeshEngine) finishPause(p account.SignedMeshPause, discard bool) error {
	if discard {
		rows, err := e.store.DiscardMeshOutbox("")
		if err != nil {
			return err
		}
		e.discardNotices(rows, true)
		e.flights = map[string]MeshOutboxRow{}
	}
	if err := e.store.setMeshEngineMarker(e.binding.Epoch, p.Record.PauseSeq); err != nil {
		return err
	}
	e.paused = p.Record.Paused
	e.pauseSeq = p.Record.PauseSeq
	e.pausedBy = ""
	for _, entry := range e.roster.Entries(0) {
		id, _ := account.RecordID(entry.Record)
		if entry.Cert != nil && "cert:"+id == p.Record.Issuer {
			e.pausedBy = entry.Cert.Label
			break
		}
	}
	e.publishGate()
	// A directory changed while paused, or a new peer joined then. Resume
	// republishes state instead of relying on deltas that were never sent.
	if !e.paused && e.flushed {
		if err := e.sendSnapshots(); err != nil {
			return err
		}
		return e.sendHeads()
	}
	return nil
}

func (e *MeshEngine) SetPaused(ctx context.Context, paused bool) (MeshStatus, error) {
	err := e.call(ctx, func(ctx context.Context) error {
		if !e.bound {
			return meshAccountError("not_member")
		}
		c, err := e.accountClient()
		if err != nil {
			return err
		}
		for attempt := 0; attempt < 2; attempt++ {
			current, err := meshPauseGET(ctx, c)
			if err != nil {
				return meshPauseAPIError(err)
			}
			if current != nil {
				if !e.verifyPause(ctx, *current, 0) {
					return meshAccountError("relay_unavailable")
				}
				if err = e.applyPause(ctx, *current); err != nil {
					return meshPauseAPIError(err)
				}
			}
			a := e.bridge.opts.Store.accountState()
			if a.State != "member" || e.bridge.opts.Store.meshBinding() != e.binding {
				return meshAccountError("not_member")
			}
			r, err := verifiedAccountRoster(a)
			if err != nil || r == nil {
				return meshAccountError("not_member")
			}
			issuer := ownAccountCert(r, accountPublic(a.ApproverPrivate))
			if !paused {
				issuer = ownApproverAccountCert(r, accountPublic(a.ApproverPrivate))
				if issuer == "" {
					return meshAccountError("not_approver")
				}
			}
			if issuer == "" {
				return meshAccountError("not_member")
			}
			seq := e.pauseSeq
			if current != nil {
				seq = max(seq, current.Record.PauseSeq)
			}
			p, err := account.SignMeshPause(a.ApproverPrivate, account.MeshPause{AccountID: e.binding.AccountID, PauseSeq: seq + 1, Paused: paused, Issuer: "cert:" + issuer})
			if err != nil {
				return meshAccountError("relay_unavailable")
			}
			err = c.request(ctx, "POST", "/v1/account/mesh-pause", p, nil)
			if accountErrorCode(err) == "stale_pause" && attempt == 0 {
				continue
			}
			if err != nil {
				return meshPauseAPIError(err)
			}
			return e.applyPause(ctx, p)
		}
		return meshAccountError("stale_pause")
	})
	if err != nil {
		err = meshPauseAPIError(err)
	}
	return e.Status(), err
}
func meshPauseAPIError(err error) error {
	switch accountErrorCode(err) {
	case "not_member", "unauthorized":
		return meshAccountError("not_member")
	case "not_approver":
		return meshAccountError("not_approver")
	case "stale_pause":
		return meshAccountError("stale_pause")
	default:
		return meshAccountError("relay_unavailable")
	}
}

func (e *MeshEngine) discardNotices(rows []MeshOutboxRow, pause bool) {
	counts := map[string]int{}
	for _, r := range rows {
		if r.Kind == "mail" {
			counts[r.SessionReplyID]++
		}
	}
	for session, n := range counts {
		text := fmt.Sprintf("[ws note: agent mesh stopped because this server left its account; %d outgoing mesh message(s) not yet confirmed were discarded.]", n)
		if pause {
			text = fmt.Sprintf("[ws note: agent mesh paused for this account; %d outgoing mesh message(s) not yet confirmed were discarded by mesh pause.]", n)
		}
		e.postNotice(session, text)
	}
}
func (e *MeshEngine) postNotice(session, text string) {
	notice := e.notice
	if notice == nil {
		notice = func(id, text string) error {
			if err := (wsmailbox.Paths{}).Store().PostSystem(id, "remote-mesh", text, e.bridge.opts.Now()); err != nil {
				return err
			}
			wswake.Mailbox.Wake()
			return nil
		}
	}
	if err := notice(session, text); err != nil {
		e.bridge.warn("agent mesh system notice could not be posted")
	}
}
func (e *MeshEngine) refusedNotice(row MeshOutboxRow, reason string) {
	p := e.peerSession(row.PeerHostID, row.PeerSessionID)
	e.postNotice(row.SessionReplyID, fmt.Sprintf("[ws note: mesh mail to %s / %s was refused (%s).]", sanitize(p.HostLabel, 64), sanitize(p.SessionLabel, 64), reason))
}
func (e *MeshEngine) breakerNotice(local string, p MeshPeerSession, until time.Time) {
	e.postNotice(local, fmt.Sprintf("[ws note: agent mesh loop breaker opened between this session and %s / %s for 10 minutes after repeated or rapidly alternating messages. It catches only fast, repetitive loops; slow varied exchanges are stopped with the mesh Pause switch in the dashboard or phone app.]", sanitize(p.HostLabel, 64), sanitize(p.SessionLabel, 64)))
	raw := marshalMeshNotice(e.bridge.opts.Now(), e.sessionLabel(local), p, until)
	_ = e.bridge.call(e.bridge.ctx, func() error {
		for _, device := range e.bridge.opts.Store.ListDevices() {
			_ = e.bridge.sendEphemeral(device, raw)
		}
		e.bridge.local.BroadcastRaw(raw)
		return nil
	})
}

func (e *MeshEngine) onTrip(t MeshTrip) {
	e.tripMu.Lock()
	e.pendingTrips = append(e.pendingTrips, t)
	e.tripMu.Unlock()
	signalBridge(e.wake)
}
func (e *MeshEngine) flushTrips() {
	e.tripMu.Lock()
	trips := e.pendingTrips
	e.pendingTrips = nil
	e.tripMu.Unlock()
	for _, t := range trips {
		if e.bound {
			e.trip(t)
		}
	}
}
func (e *MeshEngine) trip(t MeshTrip) {
	local, peer := t.Edge.Src, t.Edge.Dst
	if local.HostID != e.bridge.opts.Store.HostIdentity().HostID {
		local, peer = peer, local
	}
	p := t.Peer
	if p.HostLabel == "" {
		p = e.peerSession(peer.HostID, peer.SessionID)
	}
	e.breakerNotice(local.SessionID, p, t.Until)
	if err := e.store.QueueMeshBreaker(peer.HostID, MeshBreaker{FromSession: local.SessionID, ToSession: peer.SessionID, Until: stamp(t.Until)}); err != nil {
		e.bridge.warn("agent mesh breaker could not be queued")
	}
}
