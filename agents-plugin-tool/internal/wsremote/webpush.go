package wsremote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/hkdf"
)

// WebPushPayload is the versioned plaintext encrypted for the push receiver.
type WebPushPayload struct {
	V           int    `json:"v"`
	Kind        string `json:"kind"`
	ConvID      string `json:"conv_id,omitempty"`
	RoomTitle   string `json:"room_title,omitempty"`
	SenderLabel string `json:"sender_label,omitempty"`
	HostLabel   string `json:"host_label,omitempty"`
	Preview     string `json:"preview,omitempty"`
	Quiet       bool   `json:"quiet,omitempty"`
	TS          string `json:"ts,omitempty"`
}

const (
	WebPushKindRemoteActivity          = "remote_activity"
	WebPushKindReply                   = "reply"
	WebPushKindTurnEndedNoReply        = "turn_ended_no_reply"
	WebPushKindRoomSyncEvent           = "room_sync_event"
	WebPushKindTransferApprovalRequest = "transfer_approval_request"
)

// WebPushSender encrypts and sends a versioned notification payload. Its zero value is
// ready to use; callers may inject a client and clock before concurrent use.
type WebPushSender struct {
	HTTPClient *http.Client
	Now        func() time.Time
}

// Send returns expired for a removed subscription (404 or 410). The caller owns
// removing that device's subscription; delivery never changes persisted state.
func (s *WebPushSender) Send(ctx context.Context, push DevicePushRecord, payload WebPushPayload) (expired bool, err error) {
	endpoint, audience, err := webPushEndpoint(push.Endpoint, s.HTTPClient != nil)
	if err != nil {
		return false, err
	}
	key, public, err := webPushVAPIDKey(push)
	if err != nil {
		return false, err
	}
	body, err := webPushBody(push, payload)
	if err != nil {
		return false, err
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"aud": audience,
		"exp": now().Add(12 * time.Hour).Unix(),
	}).SignedString(key)
	if err != nil {
		return false, errors.New("wsremote: signing web push authorization failed")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return false, errors.New("wsremote: invalid web push request")
	}
	req.Header.Set("Authorization", "vapid t="+token+", k="+base64.RawURLEncoding.EncodeToString(public))
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "60")
	client := http.Client{Timeout: 30 * time.Second}
	if s.HTTPClient != nil {
		client = *s.HTTPClient
	}
	// Redirects can disclose subscription credentials and invalidate the JWT
	// audience. Copy the client so the caller's redirect policy stays untouched.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, fmt.Errorf("wsremote: web push request failed: %w", ctx.Err())
		}
		// A url.Error includes the secret subscription URL; do not propagate it.
		return false, errors.New("wsremote: web push request failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return true, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("wsremote: web push returned HTTP %d", resp.StatusCode)
	}
	return false, nil
}

func webPushEndpoint(raw string, allowLoopback bool) (*url.URL, string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") || u.Opaque != "" {
		return nil, "", errors.New("wsremote: invalid web push endpoint")
	}
	host := strings.ToLower(u.Hostname())
	// Only an injected test client may target loopback endpoints.
	loopback := host == "localhost"
	if ip := net.ParseIP(host); ip != nil {
		loopback = ip.IsLoopback()
	}
	if (!allowLoopback && loopback) || (u.Scheme != "https" && (!allowLoopback || u.Scheme != "http" || (host != "127.0.0.1" && host != "::1"))) {
		return nil, "", errors.New("wsremote: web push endpoint requires HTTPS and a non-loopback host")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, "", errors.New("wsremote: invalid web push endpoint port")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, "", errors.New("wsremote: invalid web push endpoint port")
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" && !((u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80")) {
		host = net.JoinHostPort(u.Hostname(), port)
		host = strings.ToLower(host)
	}
	return u, u.Scheme + "://" + host, nil
}

func webPushVAPIDKey(push DevicePushRecord) (*ecdsa.PrivateKey, []byte, error) {
	var jwk struct {
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		X   string `json:"x"`
		Y   string `json:"y"`
		D   string `json:"d"`
	}
	bad := errors.New("wsremote: invalid device VAPID P-256 JWK")
	if json.Unmarshal([]byte(push.VAPIDPrivateKey), &jwk) != nil || jwk.Kty != "EC" || jwk.Crv != "P-256" {
		return nil, nil, bad
	}
	values := make([]*big.Int, 3)
	for i, encoded := range []string{jwk.X, jwk.Y, jwk.D} {
		b, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
		if err != nil || len(b) != 32 {
			return nil, nil, bad
		}
		values[i] = new(big.Int).SetBytes(b)
	}
	x, y, d := values[0], values[1], values[2]
	curve := elliptic.P256()
	if d.Sign() == 0 || d.Cmp(curve.Params().N) >= 0 || !curve.IsOnCurve(x, y) {
		return nil, nil, bad
	}
	derivedX, derivedY := curve.ScalarBaseMult(d.Bytes())
	if x.Cmp(derivedX) != 0 || y.Cmp(derivedY) != 0 {
		return nil, nil, bad
	}
	public := elliptic.Marshal(curve, x, y)
	if push.VAPIDPublicKey != "" {
		claimed, err := base64.RawURLEncoding.Strict().DecodeString(push.VAPIDPublicKey)
		if err != nil || !bytes.Equal(claimed, public) {
			return nil, nil, errors.New("wsremote: device VAPID public key mismatch")
		}
	}
	return &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y}, D: d}, public, nil
}

func webPushSubscriptionKeys(push DevicePushRecord) (*ecdh.PublicKey, []byte, error) {
	uaBytes, err := base64.RawURLEncoding.Strict().DecodeString(push.P256DH)
	if err != nil {
		return nil, nil, errors.New("wsremote: invalid push subscription public key")
	}
	ua, err := ecdh.P256().NewPublicKey(uaBytes)
	if err != nil {
		return nil, nil, errors.New("wsremote: invalid push subscription public key")
	}
	auth, err := base64.RawURLEncoding.Strict().DecodeString(push.Auth)
	if err != nil || len(auth) != 16 {
		return nil, nil, errors.New("wsremote: invalid push subscription auth secret")
	}
	return ua, auth, nil
}

func webPushBody(push DevicePushRecord, payload WebPushPayload) ([]byte, error) {
	ua, auth, err := webPushSubscriptionKeys(push)
	if err != nil {
		return nil, err
	}
	uaBytes := ua.Bytes()
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	secret, err := eph.ECDH(ua)
	if err != nil {
		return nil, err
	}
	public := eph.PublicKey().Bytes()
	info := append([]byte("WebPush: info\x00"), uaBytes...)
	info = append(info, public...)
	ikm := make([]byte, 32)
	if _, err = io.ReadFull(hkdf.New(sha256.New, secret, auth, info), ikm); err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return nil, err
	}
	cek, nonce := make([]byte, 16), make([]byte, 12)
	if _, err = io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// RFC 8188 header: salt16 || rs4 || idlen1 || ephemeral public key65.
	// RFC 8291 permits one record; sequence zero leaves the nonce unchanged.
	body := make([]byte, 21, 128)
	copy(body, salt)
	binary.BigEndian.PutUint32(body[16:20], 4096)
	body[20] = byte(len(public))
	body = append(body, public...)
	return gcm.Seal(body, nonce, append(marshalWebPushPayload(payload), 2), nil), nil
}
