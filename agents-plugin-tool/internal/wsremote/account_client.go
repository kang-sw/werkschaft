package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// AccountHTTPError preserves the response status and supports errors.As to the
// shared protocol Error. Remote text is never included in error messages.
type AccountHTTPError struct {
	StatusCode int
	Protocol   *account.Error
}

func (e *AccountHTTPError) Error() string { return e.Protocol.Code }
func (e *AccountHTTPError) Unwrap() error { return e.Protocol }

func accountErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var member *AccountMemberError
	if errors.As(err, &member) {
		return "account_member"
	}
	var leave *AccountLeaveError
	if errors.As(err, &leave) {
		return "needs_approver_revoke"
	}
	var api *APIError
	if errors.As(err, &api) && (api.Code == "quota_exceeded" || api.Code == "store_error" || api.Code == "rate_limited") {
		return api.Code
	}
	var e *account.Error
	if errors.As(err, &e) {
		if e.Code == "stale_pause" || e.Code == "relay_unavailable" {
			return e.Code
		}
		if e.Code == "move_not_available" {
			return e.Code
		}
		switch e.Code {
		case "invalid_record", "unauthorized", "stale_request", "replayed_request", "unknown_issuer", "invalid_signature", "issuer_invalid", "unknown_subject", "account_mismatch", "revoked_subject", "subject_conflict", "token_conflict", "head_mismatch", "unclaimed", "already_claimed", "rate_limited", "quota_exceeded", "unconfigured", "store_error", "invalid_body", "unknown_device", "host_mismatch", "slot_exists", "enrollment_expired", "sas_mismatch", "v2_required", "finish_setup_needed", "not_member", "subject_active", "not_approver":
			return e.Code
		}
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "network_or_protocol_error"
}

// AccountClient uses the existing relay URL validation, HTTP transport and
// timeout defaults. Empty tokens are valid for enrollment and signed posts.
type AccountClient struct{ relay *RelayHTTPClient }

func NewAccountClient(relayURL, hostID, token string, client *http.Client) (*AccountClient, error) {
	base, err := RelayHTTPBaseURL(relayURL)
	if err != nil {
		return nil, err
	}
	return &AccountClient{&RelayHTTPClient{baseURL: base, hostID: hostID, hostToken: token, client: relayHTTPClient(client)}}, nil
}
func (c *AccountClient) request(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return &account.Error{Code: "invalid_record"}
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.relay.baseURL+path, strings.NewReader(string(raw)))
	if err != nil {
		return errors.New("wsremote: invalid account request")
	}
	if c.relay.hostToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.relay.hostToken)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.relay.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("wsremote: account request failed")
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 8*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var v struct {
			Error string `json:"error"`
		}
		_ = dec.Decode(&v)
		code := accountErrorCode(&account.Error{Code: v.Error})
		if resp.StatusCode == http.StatusTooManyRequests && code != "quota_exceeded" {
			code = "rate_limited"
		}
		return &AccountHTTPError{resp.StatusCode, &account.Error{Code: code}}
	}
	if out != nil && dec.Decode(out) != nil {
		return errors.New("wsremote: invalid account response")
	}
	return nil
}

type AccountAppendResult struct {
	AccountID string       `json:"account_id,omitempty"`
	RecordID  string       `json:"record_id"`
	Seq       uint64       `json:"seq"`
	Head      account.Head `json:"head"`
}
type AccountEnrollmentResult struct {
	EnrollmentID string    `json:"enrollment_id"`
	ExpiresAt    time.Time `json:"expires_at"`
}
type AccountPendingEnrollment struct {
	account.Enrollment
	EnrollmentID string    `json:"enrollment_id"`
	ExpiresAt    time.Time `json:"expires_at"`
	SAS          string    `json:"sas,omitempty"`
}
type AccountRosterResponse struct {
	AccountID string          `json:"account_id"`
	RootPub   string          `json:"root_pub"`
	Head      account.Head    `json:"head"`
	Entries   []account.Entry `json:"entries"`
}
type AccountSlotGrant struct {
	GrantID  string `json:"grant_id"`
	HostID   string `json:"host_id"`
	DeviceID string `json:"device_id"`
	SlotID   string `json:"slot_id"`
	Nonce    string `json:"nonce"`
	Sealed   string `json:"sealed"`
}

func (c *AccountClient) Bootstrap(ctx context.Context, rootPub string, cert account.SignedRecord) (AccountAppendResult, error) {
	var out AccountAppendResult
	err := c.request(ctx, "POST", "/v1/account/bootstrap", struct {
		RootPub  string               `json:"root_pub"`
		HostCert account.SignedRecord `json:"host_cert"`
	}{rootPub, cert}, &out)
	return out, err
}
func (c *AccountClient) Enroll(ctx context.Context, e account.Enrollment) (AccountEnrollmentResult, error) {
	var out AccountEnrollmentResult
	err := c.request(ctx, "POST", "/v1/account/enroll", e, &out)
	return out, err
}
func (c *AccountClient) Enrollments(ctx context.Context) ([]AccountPendingEnrollment, error) {
	var out struct {
		Enrollments []AccountPendingEnrollment `json:"enrollments"`
	}
	err := c.request(ctx, "GET", "/v1/account/enrollments", nil, &out)
	return out.Enrollments, err
}
func (c *AccountClient) append(ctx context.Context, path string, s account.SignedRecord) (AccountAppendResult, error) {
	var out AccountAppendResult
	err := c.request(ctx, "POST", "/v1/account/"+path, s, &out)
	return out, err
}
func (c *AccountClient) Cert(ctx context.Context, s account.SignedRecord) (AccountAppendResult, error) {
	return c.append(ctx, "certs", s)
}
func (c *AccountClient) Revoke(ctx context.Context, s account.SignedRecord) (AccountAppendResult, error) {
	return c.append(ctx, "revocations", s)
}
func (c *AccountClient) Roster(ctx context.Context, afterSeq uint64) (AccountRosterResponse, error) {
	var out AccountRosterResponse
	err := c.request(ctx, "GET", "/v1/account/roster?after_seq="+strconv.FormatUint(afterSeq, 10), nil, &out)
	return out, err
}
func (c *AccountClient) PostGrant(ctx context.Context, g AccountSlotGrant) error {
	return c.request(ctx, "POST", "/v1/account/grants", g, nil)
}
func (c *AccountClient) ImportSlot(ctx context.Context, slotID, tokenHash string) error {
	return c.request(ctx, "POST", "/v1/hosts/"+url.PathEscape(c.relay.hostID)+"/slots/import",
		map[string]string{"slot_id": slotID, "slot_token_hash": tokenHash}, nil)
}
