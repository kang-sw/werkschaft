package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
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

type APIError struct {
	StatusCode int            `json:"-"`
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Detail     map[string]any `json:"detail,omitempty"`
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

type TransportStatus struct {
	State       ConnectionState
	LastError   string
	RelayURL    string
	ConnectedAt time.Time
}

type TransportHealth struct {
	HealthOK bool      `json:"health_ok"`
	AuthOK   bool      `json:"auth_ok"`
	Protocol string    `json:"protocol"`
	Error    *APIError `json:"error,omitempty"`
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
		api, ok := err.(*APIError)
		if !ok {
			api = &APIError{Code: "relay_health_error", Message: err.Error()}
		}
		h.Error = api
		return h, err
	}
	base, err := RelayHTTPBaseURL(relayURL)
	if err != nil {
		return fail(err)
	}
	c := &RelayHTTPClient{baseURL: base, client: relayHTTPClient(client)}
	var out struct {
		Status   string `json:"status"`
		Protocol string `json:"protocol"`
	}
	if err = c.request(ctx, http.MethodGet, "/v1/health", nil, http.StatusOK, &out); err != nil {
		return fail(err)
	}
	h.Protocol = out.Protocol
	if out.Status != "ok" || out.Protocol != "ws-remote-relay/v1" {
		return fail(&APIError{Code: "invalid_relay_protocol", Message: "unexpected relay health response"})
	}
	h.HealthOK = true
	if hostID != "" && hostToken != "" {
		c.hostID, c.hostToken = hostID, hostToken
		if err = c.request(ctx, http.MethodGet, c.hostPath("slots"), nil, http.StatusOK, nil); err != nil {
			return fail(err)
		}
		h.AuthOK = true
	}
	return h, nil
}
