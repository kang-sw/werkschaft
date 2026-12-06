package wsremote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

type PairingCreateOptions struct {
	Scope    string `json:"scope,omitempty"`
	Approver *bool  `json:"approver,omitempty"`
}
type PairingScope struct {
	Scope    string `json:"scope"`
	Approver bool   `json:"approver"`
}
type pairingAccount interface {
	pairingDefaults() (member, available, firstDevice bool)
	certifyPairingDevice(context.Context, PairClientPayload, PairClientAccount, bool) (*PairReplyAccount, error)
}

func (p *PairingManager) choosePairingScope(options []PairingCreateOptions) (PairingScope, bool, error) {
	choice := PairingScope{Scope: "host"}
	var member, available, first bool
	if p.account != nil {
		member, available, first = p.account.pairingDefaults()
	}
	if len(options) > 1 {
		return choice, member, &APIError{StatusCode: 400, Code: "invalid_request"}
	}
	var opts PairingCreateOptions
	if len(options) == 1 {
		opts = options[0]
	}
	if opts.Scope != "" && opts.Scope != "host" && opts.Scope != "account" {
		return choice, member, &APIError{StatusCode: 400, Code: "invalid_request"}
	}
	if opts.Scope == "account" && !available {
		return choice, member, &APIError{StatusCode: 409, Code: "account_pairing_unavailable"}
	}
	if opts.Scope == "account" || (opts.Scope == "" && available) {
		choice.Scope, choice.Approver = "account", first
		if opts.Approver != nil {
			choice.Approver = *opts.Approver
		}
	}
	return choice, member, nil
}

// Pairing runs on the bridge actor. Account activation/leave can hold op while
// waiting for that actor, so pairing reads a verified persisted snapshot rather
// than waiting for op. Store locks cover only copying or delta commits.
func (m *AccountManager) pairingSnapshot() (accountStored, *account.Roster, bool) {
	a := m.opts.Store.accountState()
	r, err := verifiedAccountRoster(a)
	if err != nil || r == nil || a.State != "member" {
		return a, r, false
	}
	h := m.opts.Store.HostIdentity()
	own, ok := r.Subject(accountPublic(a.ApproverPrivate))
	return a, r, ok && own.Active && own.Approver && own.Kind == "host" && own.SubjectID == h.HostID &&
		own.X25519Pub == base64.RawURLEncoding.EncodeToString(h.PublicKey)
}
func (m *AccountManager) pairingDefaults() (member, available, firstDevice bool) {
	a, r, available := m.pairingSnapshot()
	member, firstDevice = a.State == "member", true
	if r != nil {
		for _, s := range r.Subjects() {
			if s.Kind == "device" && s.Active {
				firstDevice = false
				break
			}
		}
	}
	return member, available, firstDevice
}
func pairingDeviceLabel(label string) string {
	label = strings.TrimSpace(label)
	if !utf8.ValidString(label) {
		return "device"
	}
	if len(label) > 128 {
		label = label[:128]
		for !utf8.ValidString(label) {
			label = label[:len(label)-1]
		}
		label = strings.TrimSpace(label)
	}
	if label == "" {
		return "device"
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f || r == 0x2028 || r == 0x2029 {
			return "device"
		}
	}
	return label
}
func (m *AccountManager) certifyPairingDevice(ctx context.Context, client PairClientPayload, extra PairClientAccount, approver bool) (*PairReplyAccount, error) {
	a, r, available := m.pairingSnapshot()
	if !available {
		return nil, &APIError{StatusCode: 409, Code: "account_pairing_unavailable"}
	}
	ed := base64.RawURLEncoding.EncodeToString(extra.DeviceEd25519Pub)
	if subject, ok := r.Subject(ed); ok && subject.Revoked {
		return nil, &account.Error{Code: "revoked_subject"}
	}
	issuer := ownApproverAccountCert(r, accountPublic(a.ApproverPrivate))
	rec := account.Record{Cert: &account.Cert{
		AccountID: a.AccountID, Kind: "device", SubjectID: account.DeviceID(extra.DeviceEd25519Pub),
		Label: pairingDeviceLabel(client.DeviceLabel), X25519Pub: base64.RawURLEncoding.EncodeToString(client.DevicePublicKey),
		Ed25519Pub: ed, Approver: approver, TokenHash: "", Issuer: "cert:" + issuer,
	}}
	signed, err := account.Sign(a.ApproverPrivate, rec)
	if err != nil {
		return nil, err
	}
	if _, _, err = r.Append(signed); err != nil {
		return nil, err
	}
	c, err := m.client(a, m.opts.Store.ServeConfig().HostToken)
	if err != nil {
		return nil, err
	}
	result, err := c.Cert(ctx, signed)
	if err != nil {
		return nil, err
	}
	id, _ := account.RecordID(rec)
	if result.RecordID != id {
		return nil, &account.Error{Code: "invalid_record"}
	}
	m.signal()
	// Refresh synchronously when it cannot deadlock the bridge actor. A current
	// lifecycle operation otherwise owns synchronization; Run also receives wake.
	if m.op.TryLock() {
		err = m.syncRosterLocked(ctx)
		m.publish(err)
		m.op.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return &PairReplyAccount{a.AccountID, a.RootPub, a.RelayURL, signed}, nil
}

func (p *PairingManager) approveAccount(ctx context.Context, code string, client PairClientPayload, extra PairClientAccount, approver bool) (PairedDevice, error) {
	if p.account == nil {
		return PairedDevice{}, &APIError{StatusCode: 409, Code: "account_pairing_unavailable"}
	}
	h := p.store.HostIdentity()
	id := account.AccountSlotID(extra.DeviceEd25519Pub)
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return PairedDevice{}, err
	}
	d := PairedDevice{DeviceID: id, SlotID: id, Label: client.DeviceLabel, Kind: client.DeviceKind, PublicKey: client.DevicePublicKey, SlotToken: base64.RawURLEncoding.EncodeToString(token[:]), PairedAt: p.now()}
	if existing, ok := p.store.Device(id); ok && existing.SlotID == id && bytes.Equal(existing.PublicKey, client.DevicePublicKey) {
		d = existing
	}
	if err := p.store.UpsertDevice(d); err != nil {
		return PairedDevice{}, err
	}
	acct, err := p.account.certifyPairingDevice(ctx, client, extra, approver)
	if err != nil {
		if accountErrorCode(err) == "revoked_subject" {
			err = errors.Join(err, p.relay.PairReject(ctx, code), p.store.deletePairingScope(code))
		}
		return d, err
	}
	seal := func() (string, error) {
		return SealHostReplyBlobAccount(h.PrivateKey, d.PublicKey, h.HostID, code, client.Nonce, PairHostReply{h.HostID, h.HostName, d.SlotID, d.SlotToken}, acct)
	}
	reply, err := seal()
	if err != nil {
		return d, err
	}
	err = p.relay.PairApprove(ctx, code, d.SlotID, SlotTokenHash(d.SlotToken), reply)
	var api *APIError
	if errors.As(err, &api) && api.StatusCode == 409 && api.Code == "slot_exists" {
		if _, err = rand.Read(token[:]); err != nil {
			return d, err
		}
		d.SlotToken = base64.RawURLEncoding.EncodeToString(token[:])
		if err = p.store.UpsertDevice(d); err != nil {
			return d, err
		}
		if err = p.relay.RevokeSlot(ctx, id); err != nil {
			if !errors.As(err, &api) || api.StatusCode != 404 {
				return d, err
			}
		}
		reply, err = seal()
		if err != nil {
			return d, err
		}
		err = p.relay.PairApprove(ctx, code, d.SlotID, SlotTokenHash(d.SlotToken), reply)
	}
	return d, err
}
