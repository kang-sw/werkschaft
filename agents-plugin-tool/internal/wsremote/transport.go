package wsremote

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const LocalDrawerClientID = "local-drawer"

type TransportKind string

const (
	TransportCFOAuth       TransportKind = "cf_oauth"
	TransportDirectRelayWS TransportKind = "direct_relay_ws"
	TransportLocalOnly     TransportKind = "local_only"
)

type ConnectionState string

const (
	ConnDisconnected ConnectionState = "disconnected"
	ConnConnecting   ConnectionState = "connecting"
	ConnConnected    ConnectionState = "connected"
	ConnError        ConnectionState = "error"
)

func connectionStateToInt32(s ConnectionState) int32 {
	switch s {
	case ConnConnecting:
		return 1
	case ConnConnected:
		return 2
	case ConnError:
		return 3
	default:
		return 0
	}
}

func connectionStateFromInt32(v int32) ConnectionState {
	switch v {
	case 1:
		return ConnConnecting
	case 2:
		return ConnConnected
	case 3:
		return ConnError
	default:
		return ConnDisconnected
	}
}

type APIError struct {
	StatusCode int            `json:"-"`
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Detail     map[string]any `json:"detail,omitempty"`
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return e.Code + ": " + e.Message
}

type TransportStatus struct {
	State       ConnectionState
	LastError   string
	RelayURL    string
	ConnectedAt time.Time
}

type TransportHealth struct {
	RelayAccountHealth
	HealthOK bool      `json:"health_ok"`
	AuthOK   bool      `json:"auth_ok"`
	Protocol string    `json:"protocol"`
	Error    *APIError `json:"error,omitempty"`
}

var relayProbeMessages = map[string]string{
	"dns_lookup_failed":         "relay DNS lookup failed",
	"tls_handshake_failed":      "relay TLS handshake failed",
	"connection_refused":        "relay connection refused",
	"timeout":                   "relay health check timed out",
	"decode_error":              "relay health response was invalid",
	"unconfigured":              "relay is not configured",
	"unauthorized":              "relay authentication failed",
	"forbidden":                 "relay access was denied",
	"not_found":                 "relay endpoint was not found",
	"rate_limited":              "relay rate limit exceeded",
	"quota_exceeded":            "relay storage quota exceeded; check the relay storage limits before retrying",
	"store_error":               "relay storage operation failed",
	"invalid_relay_protocol":    "relay health response had an unsupported protocol",
	"invalid_request":           "relay health request was invalid",
	"network_or_protocol_error": "relay health check failed",
}

func relayProbeAPIError(status int, code string) *APIError {
	if status == http.StatusUnauthorized {
		code = "unauthorized"
	} else if status == http.StatusForbidden {
		code = "forbidden"
	} else if status == http.StatusNotFound {
		code = "not_found"
	} else if status == http.StatusConflict {
		code = "unconfigured"
	} else if status == http.StatusTooManyRequests && code != "quota_exceeded" {
		code = "rate_limited"
	}
	if _, ok := relayProbeMessages[code]; !ok {
		code = "network_or_protocol_error"
	}
	return &APIError{StatusCode: status, Code: code, Message: relayProbeMessages[code]}
}

// relayProbeError turns transport and relay responses into a closed,
// credential-safe diagnostic vocabulary. It intentionally does not preserve
// either the wrapped error text or an untrusted relay message.
func relayProbeError(err error) *APIError {
	if err == nil {
		return nil
	}
	var api *APIError
	if errors.As(err, &api) && api != nil {
		return relayProbeAPIError(api.StatusCode, api.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return relayProbeAPIError(0, "timeout")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return relayProbeAPIError(0, "timeout")
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return relayProbeAPIError(0, "dns_lookup_failed")
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return relayProbeAPIError(0, "connection_refused")
	}
	var recordValue tls.RecordHeaderError
	if errors.As(err, &recordValue) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var recordErr *tls.RecordHeaderError
	if errors.As(err, &recordErr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var verifyErr *tls.CertificateVerificationError
	if errors.As(err, &verifyErr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var alertValue tls.AlertError
	if errors.As(err, &alertValue) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var alertErr *tls.AlertError
	if errors.As(err, &alertErr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var systemRoots x509.SystemRootsError
	if errors.As(err, &systemRoots) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var systemRootsErr *x509.SystemRootsError
	if errors.As(err, &systemRootsErr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var unknownAuthority x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthority) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var unknownAuthorityErr *x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthorityErr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var hostnameErr x509.HostnameError
	if errors.As(err, &hostnameErr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var hostnamePtr *x509.HostnameError
	if errors.As(err, &hostnamePtr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var invalidCert x509.CertificateInvalidError
	if errors.As(err, &invalidCert) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var invalidCertPtr *x509.CertificateInvalidError
	if errors.As(err, &invalidCertPtr) {
		return relayProbeAPIError(0, "tls_handshake_failed")
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return relayProbeAPIError(0, "decode_error")
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return relayProbeAPIError(0, "decode_error")
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return relayProbeAPIError(0, "decode_error")
	}
	return relayProbeAPIError(0, "network_or_protocol_error")
}

type TransportSendKind string

const (
	TransportSendEnvelope TransportSendKind = "send"
	TransportSendAck      TransportSendKind = "ack"
)

type TransportEnvelope struct {
	Kind                           TransportSendKind
	SlotID, EnvelopeID, Ciphertext string
	UpToSeq, Seq                   uint64
	ConvID                         string
}

type TransportEventKind string

const (
	TransportEventEnvelope      TransportEventKind = "envelope"
	TransportEventAccepted      TransportEventKind = "accepted"
	TransportEventFlushComplete TransportEventKind = "flush_complete"
	TransportEventGapDetected   TransportEventKind = "gap_detected"
	TransportEventDeviceOnline  TransportEventKind = "device_online"
	TransportEventDeviceOffline TransportEventKind = "device_offline"
	TransportEventPairRedeemed  TransportEventKind = "pair_redeemed"
	TransportEventError         TransportEventKind = "error"
	TransportEventConnected     TransportEventKind = "connected"
	TransportEventDisconnected  TransportEventKind = "disconnected"
	TransportEventLocalAck      TransportEventKind = "local_ack"
)

type TransportEvent struct {
	Kind                                                               TransportEventKind
	SlotID, EnvelopeID, Ciphertext, CreatedAt, PairingCode, ClientBlob string
	ErrorCode, ErrorMessage, ConvID, LocalConnID                       string
	Seq, HeadSeq, EarliestSeq, UpToSeq                                 uint64
	TrustedLocal                                                       bool
}

type RemoteTransport interface {
	Connect(context.Context) error
	Send(context.Context, TransportEnvelope) error
	Frames() <-chan TransportEvent
	Status() TransportStatus
	Health(context.Context) (TransportHealth, error)
	Close() error
}

// ValidateRelayURL permits plaintext only for literal loopback addresses, so a
// hostname or DNS change cannot silently move credentials off the local host.
func ValidateRelayURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("wsremote: invalid relay URL")
	}
	switch u.Scheme {
	case "https", "wss":
	case "http", "ws":
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("wsremote: plaintext relay URL requires a literal loopback address")
		}
	default:
		return nil, fmt.Errorf("wsremote: unsupported relay URL scheme")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, fmt.Errorf("wsremote: relay URL must not contain a query or fragment")
	}
	return u, nil
}

func relayBaseURL(raw string, ws bool) (string, error) {
	u, err := ValidateRelayURL(raw)
	if err != nil {
		return "", err
	}
	if ws {
		if u.Scheme == "https" {
			u.Scheme = "wss"
		}
		if u.Scheme == "http" {
			u.Scheme = "ws"
		}
	} else {
		if u.Scheme == "wss" {
			u.Scheme = "https"
		}
		if u.Scheme == "ws" {
			u.Scheme = "http"
		}
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func RelayHTTPBaseURL(raw string) (string, error) { return relayBaseURL(raw, false) }
func RelayWSBaseURL(raw string) (string, error)   { return relayBaseURL(raw, true) }

func relayHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{Timeout: 15 * time.Second}
	}
	return client
}

// RelayPendingPair is the authenticated recovery view of a redeemed pair.
type RelayPendingPair struct {
	PairingCode string    `json:"pairing_code"`
	ClientBlob  string    `json:"client_blob"`
	ExpiresAt   time.Time `json:"expires_at"`
	Status      string    `json:"status"`
}

type RelayHTTPClient struct {
	baseURL, hostID, hostToken string
	client                     *http.Client
}

func NewRelayHTTPClient(relayURL, hostID, hostToken string, client *http.Client) (*RelayHTTPClient, error) {
	base, err := RelayHTTPBaseURL(relayURL)
	if err != nil {
		return nil, err
	}
	if hostID == "" || hostToken == "" {
		return nil, fmt.Errorf("wsremote: host ID and token are required")
	}
	return &RelayHTTPClient{base, hostID, hostToken, relayHTTPClient(client)}, nil
}

func (c *RelayHTTPClient) request(ctx context.Context, method, path string, body any, status int, out any) error {
	var data string
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		data = string(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, strings.NewReader(data))
	if err != nil {
		return err
	}
	if c.hostToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.hostToken)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("wsremote: relay HTTP request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		var v struct {
			Error json.RawMessage `json:"error"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 96*1024)).Decode(&v)
		api := &APIError{Code: "relay_http_error", Message: fmt.Sprintf("relay returned HTTP %d", resp.StatusCode)}
		var code string
		if json.Unmarshal(v.Error, &code) == nil && code != "" {
			api.Code = code
		}
		var nested APIError
		if json.Unmarshal(v.Error, &nested) == nil && nested.Code != "" {
			api = &nested
		}
		api.StatusCode = resp.StatusCode
		if api.Code == "quota_exceeded" || api.Code == "store_error" || resp.StatusCode == http.StatusTooManyRequests {
			return relayProbeAPIError(api.StatusCode, api.Code)
		}
		return api
	}
	if out != nil {
		return json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 96*1024)).Decode(out)
	}
	return nil
}

func (c *RelayHTTPClient) hostPath(path string) string {
	return "/v1/hosts/" + url.PathEscape(c.hostID) + "/" + path
}

func (c *RelayHTTPClient) PairCreate(ctx context.Context) (string, time.Time, error) {
	var out struct {
		PairingCode string    `json:"pairing_code"`
		ExpiresAt   time.Time `json:"expires_at"`
	}
	err := c.request(ctx, http.MethodPost, c.hostPath("pair/create"), struct{}{}, http.StatusCreated, &out)
	return out.PairingCode, out.ExpiresAt, err
}

func (c *RelayHTTPClient) PairPending(ctx context.Context) ([]RelayPendingPair, error) {
	var out struct {
		Pending []RelayPendingPair `json:"pending"`
	}
	err := c.request(ctx, http.MethodGet, c.hostPath("pair/pending"), nil, http.StatusOK, &out)
	return out.Pending, err
}

func (c *RelayHTTPClient) PairApprove(ctx context.Context, code, slot, hash, blob string) error {
	if !relayIDPattern.MatchString(slot) {
		return fmt.Errorf("wsremote: invalid slot ID")
	}
	return c.request(ctx, http.MethodPost, c.hostPath("pair/approve"), map[string]string{"pairing_code": code, "slot_id": slot, "slot_token_hash": hash, "host_reply_blob": blob}, http.StatusOK, nil)
}

func (c *RelayHTTPClient) PairReject(ctx context.Context, code string) error {
	return c.request(ctx, http.MethodPost, c.hostPath("pair/reject"), map[string]string{"pairing_code": code}, http.StatusOK, nil)
}

func (c *RelayHTTPClient) RevokeSlot(ctx context.Context, slot string) error {
	if !relayIDPattern.MatchString(slot) {
		return fmt.Errorf("wsremote: invalid slot ID")
	}
	err := c.request(ctx, http.MethodDelete, c.hostPath("slots/"+url.PathEscape(slot)), nil, http.StatusNoContent, nil)
	var api *APIError
	if errors.As(err, &api) && (api.StatusCode == http.StatusNotFound || api.StatusCode == http.StatusGone) {
		return nil
	}
	return err
}

func (c *RelayHTTPClient) ListSlots(ctx context.Context) ([]string, error) {
	var out struct {
		Slots []struct {
			SlotID string `json:"slot_id"`
		} `json:"slots"`
	}
	err := c.request(ctx, http.MethodGet, c.hostPath("slots"), nil, http.StatusOK, &out)
	slots := make([]string, 0, len(out.Slots))
	for _, slot := range out.Slots {
		slots = append(slots, slot.SlotID)
	}
	return slots, err
}

func (c *RelayHTTPClient) Health(ctx context.Context) (TransportHealth, error) {
	return CheckRelayHealth(ctx, c.client, c.baseURL, c.hostID, c.hostToken)
}

func CheckRelayHealth(ctx context.Context, client *http.Client, relayURL, hostID, hostToken string) (TransportHealth, error) {
	h := TransportHealth{}
	fail := func(err error) (TransportHealth, error) {
		api := relayProbeError(err)
		h.Error = api
		return h, api
	}
	base, err := RelayHTTPBaseURL(relayURL)
	if err != nil {
		return fail(err)
	}
	c := &RelayHTTPClient{baseURL: base, client: relayHTTPClient(client)}
	var out struct {
		Status   string `json:"status"`
		Protocol string `json:"protocol"`
		RelayAccountHealth
	}
	if err = c.request(ctx, http.MethodGet, "/v1/health", nil, http.StatusOK, &out); err != nil {
		return fail(err)
	}
	if out.Status != "ok" || out.Protocol != "ws-remote-relay/v1" {
		return fail(&APIError{Code: "decode_error", Message: "unexpected relay health response"})
	}
	h.RelayAccountHealth = out.RelayAccountHealth
	h.HealthOK = true
	h.Protocol = "ws-remote-relay/v1"
	if hostID != "" && hostToken != "" {
		c.hostID, c.hostToken = hostID, hostToken
		if err = c.request(ctx, http.MethodGet, c.hostPath("slots"), nil, http.StatusOK, nil); err != nil {
			return fail(err)
		}
		h.AuthOK = true
	}
	return h, nil
}
