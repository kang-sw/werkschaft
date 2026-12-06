package wsremote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// op serializes reconciliation with account mutations. Store methods only copy
// or commit rows; every network request and bridge callback runs after unlock.
func (m *AccountManager) reconcileSlotsLocked(ctx context.Context) error {
	if m.opts.Store.accountState().State != "member" || m.roster == nil {
		return nil
	}
	client, err := m.memberClient()
	if err != nil {
		return err
	}
	var errs []error
	var pairedSlots map[string]bool
	for _, sub := range m.roster.Subjects() {
		if sub.Kind != "device" {
			continue
		}
		ed, err := base64.RawURLEncoding.Strict().DecodeString(sub.Ed25519Pub)
		if err != nil {
			return &account.Error{Code: "invalid_record"}
		}
		slot := account.AccountSlotID(ed)
		if sub.Active && !sub.Revoked {
			d, exists := m.opts.Store.Device(slot)
			g, hasGrant := m.opts.Store.slotGrant(slot)
			key, err := base64.RawURLEncoding.Strict().DecodeString(sub.X25519Pub)
			if err != nil {
				return &account.Error{Code: "invalid_record"}
			}
			if exists && bytes.Equal(d.PublicKey, key) {
				if hasGrant && g.Posted {
					continue
				}
				if !hasGrant {
					if pairedSlots == nil {
						pairedSlots, err = m.pairingSlots(ctx, client.relay)
						if err != nil {
							return err
						}
					}
					if pairedSlots[slot] {
						continue
					}
				}
			}
			if err = m.issueSlotGrant(ctx, client, sub, slot, key); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		// Only listed subjects authorize cleanup; absent subjects (including a
		// pairing whose certificate is still in flight) are deliberately untouched.
		if err = m.revokeAccountSlot(ctx, client, slot); err != nil {
			errs = append(errs, err)
		}
		if !sub.Revoked {
			continue
		}
		keys := map[string]bool{}
		for _, e := range m.roster.Entries(0) {
			if e.Cert != nil && e.Cert.Ed25519Pub == sub.Ed25519Pub {
				keys[e.Cert.X25519Pub] = true
			}
		}
		for _, guest := range m.opts.Store.ListDevices() {
			if strings.HasPrefix(guest.SlotID, "acct-") || !keys[base64.RawURLEncoding.EncodeToString(guest.PublicKey)] {
				continue
			}
			if err = m.revokeAccountSlot(ctx, client, guest.SlotID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func revokeSlotIfPresent(ctx context.Context, client *RelayHTTPClient, slot string) error {
	err := client.RevokeSlot(ctx, slot)
	var api *APIError
	if errors.As(err, &api) && api.StatusCode == 404 {
		return nil
	}
	return err
}

func (m *AccountManager) revokeAccountSlot(ctx context.Context, client *AccountClient, slot string) error {
	// Revoke even if only a grant row remains after recovery.
	if err := revokeSlotIfPresent(ctx, client.relay, slot); err != nil {
		return err
	}
	for _, d := range m.opts.Store.ListDevices() {
		if d.SlotID != slot {
			continue
		}
		if m.opts.OnRevokeDevice != nil {
			return m.opts.OnRevokeDevice(ctx, d)
		}
		return m.opts.Store.DeleteDevice(d.DeviceID)
	}
	return m.opts.Store.deleteSlotGrant(slot)
}

func (m *AccountManager) issueSlotGrant(ctx context.Context, client *AccountClient, sub account.Subject, slot string, key []byte) error {
	grantID, nonce, err := NewSlotGrantID()
	if err != nil {
		return err
	}
	var token [32]byte
	if _, err = rand.Read(token[:]); err != nil {
		return err
	}
	d := PairedDevice{DeviceID: slot, SlotID: slot, Label: sub.Label, Kind: "pwa", PublicKey: key,
		SlotToken: base64.RawURLEncoding.EncodeToString(token[:]), PairedAt: m.opts.Now()}
	g := slotGrantRow{SlotID: slot, DeviceID: sub.SubjectID, GrantID: grantID, Nonce: nonce}
	if err = m.opts.Store.stageSlotGrant(d, g); err != nil {
		return err
	}
	if err = revokeSlotIfPresent(ctx, client.relay, slot); err != nil {
		return err
	}
	if err = client.ImportSlot(ctx, slot, SlotTokenHash(d.SlotToken)); err != nil {
		return err
	}
	host := m.opts.Store.HostIdentity()
	sealed, err := SealSlotGrant(host.PrivateKey, key, host.HostID, grantID, g.Nonce, PairHostReply{host.HostID, host.HostName, slot, d.SlotToken})
	if err != nil {
		return err
	}
	if err = client.PostGrant(ctx, AccountSlotGrant{GrantID: grantID, HostID: host.HostID, DeviceID: sub.SubjectID, SlotID: slot, Nonce: g.Nonce, Sealed: sealed}); err != nil {
		return err
	}
	return m.opts.Store.markSlotGrantPosted(g)
}

// A local device row is staged before PairApprove and is not proof of a relay
// slot. Read pending pairings BEFORE slots: an approval moving between those
// states must appear in at least one snapshot. Live pairings retain ownership
// of their credentials; expired interrupted pairings fall through to grants.
// This uses existing relay endpoints and adds no persisted state or file I/O.
func (m *AccountManager) pairingSlots(ctx context.Context, relay *RelayHTTPClient) (map[string]bool, error) {
	now := m.opts.Now()
	pending, err := relay.PairPending(ctx)
	if err != nil {
		return nil, err
	}
	slots, err := relay.ListSlots(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(slots)+len(pending))
	for _, slot := range slots {
		out[slot] = true
	}
	h := m.opts.Store.HostIdentity()
	for _, pair := range pending {
		if !pair.ExpiresAt.After(now) {
			continue
		}
		_, extra, err := OpenClientBlobAccount(h.PrivateKey, h.HostID, pair.PairingCode, pair.ClientBlob)
		if err == nil && len(extra.DeviceEd25519Pub) != 0 {
			out[account.AccountSlotID(extra.DeviceEd25519Pub)] = true
		}
	}
	return out, nil
}
