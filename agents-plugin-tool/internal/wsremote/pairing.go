package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const pairClientInfo = "ws-remote-pair-v1/client-blob"
const pairReplyInfo = "ws-remote-pair-v1/host-reply"

type PairURI struct {
	RelayURL      string `json:"-"`
	HostID        string `json:"-"`
	HostPublicKey []byte `json:"-"`
	PairingCode   string `json:"-"`
	HostName      string `json:"-"`
}

func (PairURI) String() string     { return "PairURI{redacted}" }
func (p PairURI) GoString() string { return p.String() }

func validatePairURI(p PairURI) error {
	if _, err := ValidateRelayURL(p.RelayURL); err != nil {
		return err
	}
	if !bridgeIDPattern.MatchString(p.HostID) || !bridgeIDPattern.MatchString(p.PairingCode) || !utf8.ValidString(p.HostName) {
		return errors.New("wsremote: invalid pair URI identity")
	}
	return validatePairPublicKey(p.HostPublicKey)
}

func validatePairPublicKey(key []byte) error {
	pub, err := ecdh.X25519().NewPublicKey(key)
	if err != nil {
		return errors.New("wsremote: invalid pairing public key")
	}
	// A fixed probe rejects low-order public keys without generating entropy.
	probe, _ := ecdh.X25519().NewPrivateKey(make([]byte, 32))
	if _, err = probe.ECDH(pub); err != nil {
		return errors.New("wsremote: invalid pairing public key")
	}
	return nil
}

func FormatPairURI(p PairURI) (string, error) {
	if err := validatePairURI(p); err != nil {
		return "", err
	}
	// Keep the documented query order, independent of url.Values sorting.
	return "ws-pair://v1?relay=" + url.QueryEscape(p.RelayURL) + "&host=" + url.QueryEscape(p.HostID) + "&pk=" + base64.RawURLEncoding.EncodeToString(p.HostPublicKey) + "&code=" + url.QueryEscape(p.PairingCode) + "&name=" + url.QueryEscape(p.HostName), nil
}

func ParsePairURI(raw string) (PairURI, error) {
	var p PairURI
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "ws-pair://") {
		decoded, err := unwrapPWAPairURL(raw)
		if err != nil {
			return p, err
		}
		raw = decoded
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ws-pair" || u.Host != "v1" || u.User != nil || u.Path != "" || u.Fragment != "" || u.Opaque != "" {
		return p, errors.New("wsremote: invalid pair URI")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 5 {
		return p, errors.New("wsremote: invalid pair URI query")
	}
	for _, key := range []string{"relay", "host", "pk", "code", "name"} {
		if len(q[key]) != 1 {
			return p, errors.New("wsremote: invalid pair URI query")
		}
	}
	pub, err := decodeBase64URL(q.Get("pk"), 32)
	if err != nil {
		return p, err
	}
	p = PairURI{q.Get("relay"), q.Get("host"), pub, q.Get("code"), q.Get("name")}
	if err = validatePairURI(p); err != nil {
		return PairURI{}, err
	}
	return p, nil
}

// SlotTokenHash hashes the base64url bearer string, as the relay authenticates it.
func SlotTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Secret-bearing public records use separate wire structs for deliberate
// encryption. Generic JSON/debug rendering must never expose these secrets.
type PairClientPayload struct {
	DevicePublicKey []byte `json:"-"`
	DeviceLabel     string `json:"-"`
	DeviceKind      string `json:"-"`
	Nonce           string `json:"-"`
}

func (PairClientPayload) String() string     { return "PairClientPayload{redacted}" }
func (p PairClientPayload) GoString() string { return p.String() }

type pairClientWire struct {
	V                int             `json:"v"`
	DevicePub        string          `json:"device_pub"`
	DeviceLabel      string          `json:"device_label"`
	DeviceKind       string          `json:"device_kind"`
	Nonce            string          `json:"nonce"`
	DeviceEd25519Pub json.RawMessage `json:"device_ed25519_pub,omitempty"`
}

type pairClientWrapper struct {
	V      int    `json:"v"`
	EphPub string `json:"eph_pub"`
	CT     string `json:"ct"`
}

func validatePairClient(p PairClientPayload) error {
	if p.DeviceKind != "pwa" && p.DeviceKind != "desktop" {
		return errors.New("wsremote: invalid pairing device kind")
	}
	if !utf8.ValidString(p.DeviceLabel) {
		return errors.New("wsremote: invalid pairing device label")
	}
	if _, err := decodeBase64URL(p.Nonce, 16); err != nil {
		return err
	}
	return validatePairPublicKey(p.DevicePublicKey)
}

func validatePairContext(hostID, code string) error {
	if !bridgeIDPattern.MatchString(hostID) || !bridgeIDPattern.MatchString(code) {
		return errors.New("wsremote: invalid pairing context")
	}
	return nil
}

func SealClientBlob(hostPublicKey []byte, hostID, code string, p PairClientPayload) (string, error) {
	return SealClientBlobAccount(hostPublicKey, hostID, code, p, nil)
}

func SealClientBlobAccount(hostPublicKey []byte, hostID, code string, p PairClientPayload, extra *PairClientAccount) (string, error) {
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, 24)
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return sealClientBlobAccount(hostPublicKey, hostID, code, p, extra, eph.Bytes(), nonce)
}

func sealClientBlob(hostPublicKey []byte, hostID, code string, p PairClientPayload, ephPrivate, nonce []byte) (string, error) {
	return sealClientBlobAccount(hostPublicKey, hostID, code, p, nil, ephPrivate, nonce)
}

func sealClientBlobAccount(hostPublicKey []byte, hostID, code string, p PairClientPayload, extra *PairClientAccount, ephPrivate, nonce []byte) (string, error) {
	if err := validatePairContext(hostID, code); err != nil {
		return "", err
	}
	if err := validatePairClient(p); err != nil {
		return "", err
	}
	key, err := sharedKey(ephPrivate, hostPublicKey, hostID+":"+code, pairClientInfo)
	if err != nil {
		return "", err
	}
	wire := pairClientWire{V: 1, DevicePub: base64.RawURLEncoding.EncodeToString(p.DevicePublicKey), DeviceLabel: p.DeviceLabel, DeviceKind: p.DeviceKind, Nonce: p.Nonce}
	if extra != nil && extra.DeviceEd25519Pub != nil {
		if len(extra.DeviceEd25519Pub) != 32 {
			return "", errors.New("wsremote: invalid pairing device Ed25519 key")
		}
		wire.DeviceEd25519Pub, _ = json.Marshal(base64.RawURLEncoding.EncodeToString(extra.DeviceEd25519Pub))
	}
	plain, err := json.Marshal(wire)
	if err != nil {
		return "", err
	}
	ct, err := sealWire(key, nonce, plain, []byte(pairClientInfo+":"+hostID+":"+code))
	if err != nil {
		return "", err
	}
	eph, _ := ecdh.X25519().NewPrivateKey(ephPrivate)
	wrapper, err := json.Marshal(pairClientWrapper{1, base64.RawURLEncoding.EncodeToString(eph.PublicKey().Bytes()), ct})
	if err != nil {
		return "", err
	}
	if base64.RawURLEncoding.EncodedLen(len(wrapper)) > 64*1024 {
		return "", errors.New("wsremote: oversized pairing blob")
	}
	return base64.RawURLEncoding.EncodeToString(wrapper), nil
}

func OpenClientBlob(hostPrivateKey []byte, hostID, code, blob string) (PairClientPayload, error) {
	return openClientBlob(hostPrivateKey, hostID, code, blob, nil)
}

func OpenClientBlobAccount(hostPrivateKey []byte, hostID, code, blob string) (PairClientPayload, PairClientAccount, error) {
	var extra PairClientAccount
	p, err := openClientBlob(hostPrivateKey, hostID, code, blob, &extra)
	return p, extra, err
}

func openClientBlob(hostPrivateKey []byte, hostID, code, blob string, extra *PairClientAccount) (PairClientPayload, error) {
	var p PairClientPayload
	if err := validatePairContext(hostID, code); err != nil {
		return p, err
	}
	wrapper, err := decodeBase64URL(blob, -1)
	if err != nil {
		return p, err
	}
	var w pairClientWrapper
	if json.Unmarshal(wrapper, &w) != nil || w.V != 1 {
		return p, errors.New("wsremote: invalid client blob wrapper")
	}
	eph, err := decodeBase64URL(w.EphPub, 32)
	if err != nil {
		return p, err
	}
	key, err := sharedKey(hostPrivateKey, eph, hostID+":"+code, pairClientInfo)
	if err != nil {
		return p, err
	}
	plain, err := openWire(key, w.CT, []byte(pairClientInfo+":"+hostID+":"+code))
	if err != nil {
		return p, err
	}
	var v pairClientWire
	if json.Unmarshal(plain, &v) != nil || v.V != 1 {
		return p, errors.New("wsremote: invalid client blob payload")
	}
	pub, err := decodeBase64URL(v.DevicePub, 32)
	if err != nil {
		return p, err
	}
	if len(v.DeviceEd25519Pub) != 0 {
		var text string
		if json.Unmarshal(v.DeviceEd25519Pub, &text) != nil {
			return p, errors.New("wsremote: invalid pairing device Ed25519 key")
		}
		ed, err := decodeBase64URL(text, 32)
		if err != nil {
			return p, err
		}
		if extra != nil {
			extra.DeviceEd25519Pub = ed
		}
	}
	p = PairClientPayload{pub, v.DeviceLabel, v.DeviceKind, v.Nonce}
	if err = validatePairClient(p); err != nil {
		return PairClientPayload{}, err
	}
	return p, nil
}

type PairHostReply struct {
	HostID    string `json:"-"`
	HostName  string `json:"-"`
	SlotID    string `json:"-"`
	SlotToken string `json:"-"`
}

func (PairHostReply) String() string     { return "PairHostReply{redacted}" }
func (p PairHostReply) GoString() string { return p.String() }

type pairReplyWire struct {
	V         int               `json:"v"`
	HostID    string            `json:"host_id"`
	HostName  string            `json:"host_name"`
	SlotID    string            `json:"slot_id"`
	SlotToken string            `json:"slot_token"`
	Account   *PairReplyAccount `json:"account,omitempty"`
}

func validatePairReply(hostID, code, clientNonce string, reply PairHostReply) error {
	if err := validatePairContext(hostID, code); err != nil {
		return err
	}
	if _, err := decodeBase64URL(clientNonce, 16); err != nil {
		return err
	}
	if hostID != reply.HostID || !bridgeIDPattern.MatchString(reply.SlotID) || reply.SlotID == LocalDrawerClientID || !utf8.ValidString(reply.HostName) {
		return errors.New("wsremote: invalid host reply identity")
	}
	_, err := decodeBase64URL(reply.SlotToken, 32)
	return err
}

func SealHostReplyBlob(hostPrivateKey, devicePublicKey []byte, hostID, code, clientNonce string, reply PairHostReply) (string, error) {
	return SealHostReplyBlobAccount(hostPrivateKey, devicePublicKey, hostID, code, clientNonce, reply, nil)
}

func SealHostReplyBlobAccount(hostPrivateKey, devicePublicKey []byte, hostID, code, clientNonce string, reply PairHostReply, extra *PairReplyAccount) (string, error) {
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return sealHostReplyBlobAccount(hostPrivateKey, devicePublicKey, hostID, code, clientNonce, reply, extra, nonce)
}

func sealHostReplyBlob(hostPrivateKey, devicePublicKey []byte, hostID, code, clientNonce string, reply PairHostReply, nonce []byte) (string, error) {
	return sealHostReplyBlobAccount(hostPrivateKey, devicePublicKey, hostID, code, clientNonce, reply, nil, nonce)
}

func sealHostReplyBlobAccount(hostPrivateKey, devicePublicKey []byte, hostID, code, clientNonce string, reply PairHostReply, extra *PairReplyAccount, nonce []byte) (string, error) {
	if err := validatePairReply(hostID, code, clientNonce, reply); err != nil {
		return "", err
	}
	key, err := sharedKey(hostPrivateKey, devicePublicKey, hostID+":"+code+":"+clientNonce, pairReplyInfo)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(pairReplyWire{1, reply.HostID, reply.HostName, reply.SlotID, reply.SlotToken, extra})
	if err != nil {
		return "", err
	}
	return sealWire(key, nonce, plain, []byte(pairReplyInfo+":"+hostID+":"+code+":"+clientNonce))
}

func OpenHostReplyBlob(devicePrivateKey, hostPublicKey []byte, hostID, code, clientNonce, blob string) (PairHostReply, error) {
	return openHostReplyBlob(devicePrivateKey, hostPublicKey, hostID, code, clientNonce, blob, nil)
}

func OpenHostReplyBlobAccount(devicePrivateKey, hostPublicKey []byte, hostID, code, clientNonce, blob string) (PairHostReply, *PairReplyAccount, error) {
	var extra *PairReplyAccount
	reply, err := openHostReplyBlob(devicePrivateKey, hostPublicKey, hostID, code, clientNonce, blob, &extra)
	return reply, extra, err
}

func openHostReplyBlob(devicePrivateKey, hostPublicKey []byte, hostID, code, clientNonce, blob string, extra **PairReplyAccount) (PairHostReply, error) {
	var reply PairHostReply
	if err := validatePairContext(hostID, code); err != nil {
		return reply, err
	}
	if _, err := decodeBase64URL(clientNonce, 16); err != nil {
		return reply, err
	}
	key, err := sharedKey(devicePrivateKey, hostPublicKey, hostID+":"+code+":"+clientNonce, pairReplyInfo)
	if err != nil {
		return reply, err
	}
	plain, err := openWire(key, blob, []byte(pairReplyInfo+":"+hostID+":"+code+":"+clientNonce))
	if err != nil {
		return reply, err
	}
	var w pairReplyWire
	if json.Unmarshal(plain, &w) != nil || w.V != 1 {
		return reply, errors.New("wsremote: invalid host reply payload")
	}
	reply = PairHostReply{w.HostID, w.HostName, w.SlotID, w.SlotToken}
	if extra != nil {
		*extra = w.Account
	}
	if err = validatePairReply(hostID, code, clientNonce, reply); err != nil {
		return PairHostReply{}, err
	}
	return reply, nil
}

// PairingCreateResult is the explicit localhost API response, including the
// one-time pairing credential. Debug rendering remains redacted.
type PairingCreateResult struct {
	PWAPairURL     string        `json:"pwa_pair_url"`
	PWAOrigin      string        `json:"pwa_origin"`
	PairingCode    string        `json:"pairing_code"`
	PairURI        string        `json:"pair_uri"`
	QRSVG          string        `json:"qr_svg"`
	ExpiresAt      time.Time     `json:"expires_at"`
	AccountPairing *PairingScope `json:"account_pairing,omitempty"`
}

func (PairingCreateResult) String() string     { return "PairingCreateResult{redacted}" }
func (p PairingCreateResult) GoString() string { return p.String() }

type pairApproval struct {
	done    chan struct{}
	blobSum [32]byte
	device  PairedDevice
	err     error
	expires time.Time
}

type PairingManager struct {
	store   *BridgeStore
	relay   *RelayHTTPClient
	now     func() time.Time
	mu      sync.Mutex
	codes   map[string]*pairApproval
	warn    func(string)
	account pairingAccount
}

func (*PairingManager) String() string     { return "PairingManager{redacted}" }
func (p *PairingManager) GoString() string { return p.String() }

func NewPairingManager(store *BridgeStore, relay *RelayHTTPClient) *PairingManager {
	return &PairingManager{store: store, relay: relay, now: time.Now, codes: make(map[string]*pairApproval)}
}

func (p *PairingManager) ready() error {
	if p.store == nil || p.relay == nil || p.store.HostIdentity().HostID != p.relay.hostID {
		return errors.New("wsremote: pairing requires matching bridge and relay identities")
	}
	return nil
}

func (p *PairingManager) Create(ctx context.Context, options ...PairingCreateOptions) (PairingCreateResult, error) {
	var result PairingCreateResult
	if err := p.ready(); err != nil {
		return result, err
	}
	choice, member, err := p.choosePairingScope(options)
	if err != nil {
		return result, err
	}
	if err = p.store.prunePairingScopes(p.now()); err != nil {
		return result, err
	}
	code, expires, err := p.relay.PairCreate(ctx)
	if err != nil {
		return result, err
	}
	if expires.IsZero() || !expires.After(p.now()) {
		return result, errors.New("wsremote: invalid pairing expiration")
	}
	h := p.store.HostIdentity()
	uri, err := FormatPairURI(PairURI{p.relay.baseURL, h.HostID, h.PublicKey, code, h.HostName})
	if err != nil {
		return result, err
	}
	origin := p.store.PWAOrigin()
	pwaURL, err := FormatPWAPairURL(origin, uri)
	if err != nil {
		return result, err
	}
	svg, err := RenderQRSVG(pwaURL)
	if err != nil {
		return result, err
	}
	if err = p.store.setPairingScope(code, pairingChoice{choice, expires}); err != nil {
		return result, errors.Join(err, p.relay.PairReject(ctx, code))
	}
	result = PairingCreateResult{PairingCode: code, PairURI: uri, QRSVG: svg, ExpiresAt: expires, PWAPairURL: pwaURL, PWAOrigin: origin}
	if member {
		result.AccountPairing = &choice
	}
	return result, nil
}

func (p *PairingManager) Approve(ctx context.Context, code, blob string) (PairedDevice, error) {
	if err := p.ready(); err != nil {
		return PairedDevice{}, err
	}
	if err := validatePairContext(p.relay.hostID, code); err != nil {
		return PairedDevice{}, err
	}
	if len(blob) > 64*1024 {
		return PairedDevice{}, errors.New("wsremote: oversized pairing blob")
	}
	if err := p.store.prunePairingScopes(p.now()); err != nil {
		return PairedDevice{}, err
	}
	sum := sha256.Sum256([]byte(blob))
	p.mu.Lock()
	for c, call := range p.codes {
		if !call.expires.IsZero() && !call.expires.After(p.now()) {
			delete(p.codes, c)
		}
	}
	if call := p.codes[code]; call != nil {
		p.mu.Unlock()
		if call.blobSum != sum {
			return PairedDevice{}, errors.New("wsremote: pairing redemption changed")
		}
		select {
		case <-ctx.Done():
			return PairedDevice{}, ctx.Err()
		case <-call.done:
			return clonePairedDevice(call.device), call.err
		}
	}
	// Never evict a successful unexpired approval: a live event can overlap
	// reconnect recovery. Bound memory and refuse new work until capacity frees.
	if len(p.codes) >= 256 {
		p.mu.Unlock()
		return PairedDevice{}, errors.New("wsremote: pairing approval capacity reached")
	}
	call := &pairApproval{done: make(chan struct{}), blobSum: sum}
	p.codes[code] = call
	p.mu.Unlock()
	d, err := p.approve(ctx, code, blob)
	if err == nil {
		err = p.store.deletePairingScope(code)
	}
	p.mu.Lock()
	call.device, call.err = clonePairedDevice(d), err
	if err != nil {
		delete(p.codes, code)
	} else {
		call.expires = p.now().Add(5 * time.Minute)
	}
	close(call.done)
	p.mu.Unlock()
	return d, err
}

func (p *PairingManager) approve(ctx context.Context, code, blob string) (PairedDevice, error) {
	h := p.store.HostIdentity()
	client, extra, err := OpenClientBlobAccount(h.PrivateKey, h.HostID, code, blob)
	if err != nil {
		return PairedDevice{}, errors.Join(err, p.relay.PairReject(ctx, code), p.store.deletePairingScope(code))
	}
	choice := p.store.pairingScope(code, p.now())
	if choice.Scope == "account" && len(extra.DeviceEd25519Pub) != 0 {
		return p.approveAccount(ctx, code, client, extra, choice.Approver)
	}
	slot := make([]byte, 12)
	token := make([]byte, 32)
	if _, err = rand.Read(slot); err != nil {
		return PairedDevice{}, err
	}
	if _, err = rand.Read(token); err != nil {
		return PairedDevice{}, err
	}
	id := "dev-" + hex.EncodeToString(slot)
	d := PairedDevice{DeviceID: id, SlotID: id, Label: client.DeviceLabel, Kind: client.DeviceKind, PublicKey: client.DevicePublicKey, SlotToken: base64.RawURLEncoding.EncodeToString(token), PairedAt: p.now()}
	// Retain credentials after an unknown remote outcome. If a new pair finds
	// that slot occupied, rotate it only after the relay confirms the conflict.
	fresh := d
	for _, existing := range p.store.ListDevices() {
		if !strings.HasPrefix(existing.SlotID, "acct-") && bytes.Equal(existing.PublicKey, d.PublicKey) {
			d = existing
			break
		}
	}
	reply, err := SealHostReplyBlob(h.PrivateKey, d.PublicKey, h.HostID, code, client.Nonce, PairHostReply{h.HostID, h.HostName, d.SlotID, d.SlotToken})
	if err != nil {
		return PairedDevice{}, err
	}
	if err = p.store.UpsertDevice(d); err != nil {
		return PairedDevice{}, err
	}
	err = p.relay.PairApprove(ctx, code, d.SlotID, SlotTokenHash(d.SlotToken), reply)
	var apiErr *APIError
	if d.SlotID != fresh.SlotID && errors.As(err, &apiErr) && apiErr.StatusCode == 409 && apiErr.Code == "slot_exists" {
		oldSlot := d.SlotID
		d.SlotID, d.SlotToken = fresh.SlotID, fresh.SlotToken
		reply, err = SealHostReplyBlob(h.PrivateKey, d.PublicKey, h.HostID, code, client.Nonce, PairHostReply{h.HostID, h.HostName, d.SlotID, d.SlotToken})
		if err != nil {
			return d, err
		}
		// Persist before sending: even a lost retry response must leave the
		// host able to authenticate credentials delivered to the phone.
		if err = p.store.UpsertDevice(d); err != nil {
			return d, err
		}
		err = p.relay.PairApprove(ctx, code, d.SlotID, SlotTokenHash(d.SlotToken), reply)
		// The persisted replacement supersedes the old slot even when the
		// retry response is lost after the relay commits approval.
		if revokeErr := p.relay.RevokeSlot(ctx, oldSlot); revokeErr != nil && p.warn != nil {
			p.warn("remote superseded pairing slot cleanup failed")
		}
	}
	return d, err
}

func (p *PairingManager) RecoverPending(ctx context.Context) error {
	if err := p.ready(); err != nil {
		return err
	}
	if err := p.store.prunePairingScopes(p.now()); err != nil {
		return err
	}
	pending, err := p.relay.PairPending(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, pair := range pending {
		if pair.ExpiresAt.IsZero() || !pair.ExpiresAt.After(p.now()) || (pair.Status != "" && pair.Status != "pending" && pair.Status != "redeemed") {
			continue
		}
		if _, err = p.Approve(ctx, pair.PairingCode, pair.ClientBlob); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
