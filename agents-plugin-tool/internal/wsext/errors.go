package wsext

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Standard JSON-RPC 2.0 error codes.
const (
	JSONRPCParseError     = -32700
	JSONRPCInvalidRequest = -32600
	JSONRPCMethodNotFound = -32601
	JSONRPCInvalidParams  = -32602
	JSONRPCInternalError  = -32603
	JSONRPCExtensionError = -32000
)

// Standardized ws-ext/v1 adapter error taxonomy codes.
const (
	ErrCodeAuthExpired          = "AUTH_EXPIRED"
	ErrCodeRateLimited          = "RATE_LIMITED"
	ErrCodePermissionDenied     = "PERMISSION_DENIED"
	ErrCodeMessageTooLong       = "MESSAGE_TOO_LONG"
	ErrCodeAttachmentTooLarge   = "ATTACHMENT_TOO_LARGE"
	ErrCodeConversationNotFound = "CONVERSATION_NOT_FOUND"
	ErrCodeNetworkTransient     = "NETWORK_TRANSIENT"
)

// Sentinel errors surfaced by the host, state store, cache, blobs, and transport.
var (
	ErrNewerSchema           = errors.New("extensions-state.json was written by a newer ws version")
	ErrCacheNewerSchema      = errors.New("ext-cache.sqlite was written by a newer ws version")
	ErrCacheClosed           = errors.New("extension cache store is closed")
	ErrCacheDisabled         = errors.New("extension cache store is unavailable")
	ErrBlobNotFound          = errors.New("extension blob not found")
	ErrBlobExpired           = errors.New("extension blob staging slot expired")
	ErrBlobTooLarge          = errors.New("extension blob exceeds max_size_bytes")
	ErrBlobHashMismatch      = errors.New("extension blob sha256 mismatch")
	ErrFrameTooLarge         = errors.New("ws-ext/v1 frame exceeds 4 MiB limit")
	ErrTransportClosed       = errors.New("ws-ext/v1 transport closed")
	ErrPluginNotFound        = errors.New("extension plugin is not registered")
	ErrPluginDisabled        = errors.New("extension plugin is disabled")
	ErrPluginSpecInvalid     = errors.New("plugin manifest or source directory is invalid")
	ErrTrustConsentRequired  = errors.New("extension plugin lacks valid trust consent")
	ErrReservedMethod        = errors.New("ws-ext/v1 method is reserved for protocol stage 2")
	ErrManualRestartRequired = errors.New("extension plugin stopped after repeated crashes; manual restart required")
	ErrNoActiveChallenge     = errors.New("extension plugin has no active re-auth challenge")
	ErrChallengeMismatch     = errors.New("challenge_id does not match the active re-auth challenge")
)

// IsKnownExtErrorCode reports whether code is one of the 7 canonical ws-ext/v1
// error taxonomy codes.
func IsKnownExtErrorCode(code string) bool {
	switch code {
	case ErrCodeAuthExpired,
		ErrCodeRateLimited,
		ErrCodePermissionDenied,
		ErrCodeMessageTooLong,
		ErrCodeAttachmentTooLarge,
		ErrCodeConversationNotFound,
		ErrCodeNetworkTransient:
		return true
	default:
		return false
	}
}

// RPCError is a JSON-RPC 2.0 error object returned over the wire.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if ext, ok := e.ExtError(); ok {
		if ext.Message != "" && ext.Message != ext.Code {
			return fmt.Sprintf("ws-ext error %s: %s", ext.Code, ext.Message)
		}
		return fmt.Sprintf("ws-ext error %s", ext.Code)
	}
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// ExtError is the parsed ws-ext/v1 standardized domain error carried inside an
// RPCError's data payload.
type ExtError struct {
	Code               string         `json:"code"`
	Message            string         `json:"message,omitempty"`
	ReauthRequired     bool           `json:"reauth_required,omitempty"`
	RetryAfterMs       int64          `json:"retry_after_ms,omitempty"`
	MaxTextBytes       int            `json:"max_text_bytes,omitempty"`
	MaxAttachmentBytes int64          `json:"max_attachment_bytes,omitempty"`
	RawData            map[string]any `json:"-"`
}

func (e *ExtError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message != "" && e.Message != e.Code {
		return fmt.Sprintf("ws-ext error %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("ws-ext error %s", e.Code)
}

// ExtError extracts the standardized ws-ext/v1 error taxonomy payload from an
// RPCError when present.
func (e *RPCError) ExtError() (*ExtError, bool) {
	if e == nil {
		return nil, false
	}
	var parsed ExtError
	if len(e.Data) > 0 {
		var raw map[string]any
		if json.Unmarshal(e.Data, &raw) == nil && raw != nil {
			parsed.RawData = raw
			if s, ok := raw["code"].(string); ok {
				parsed.Code = strings.TrimSpace(s)
			} else if s, ok := raw["error_code"].(string); ok {
				parsed.Code = strings.TrimSpace(s)
			}
			if b, ok := raw["reauth_required"].(bool); ok {
				parsed.ReauthRequired = b
			}
			if v, ok := jsonNumberInt64(raw["retry_after_ms"]); ok {
				parsed.RetryAfterMs = v
			}
			if v, ok := jsonNumberInt64(raw["max_text_bytes"]); ok {
				parsed.MaxTextBytes = int(v)
			}
			if v, ok := jsonNumberInt64(raw["max_attachment_bytes"]); ok {
				parsed.MaxAttachmentBytes = v
			}
		}
	}
	if parsed.Code == "" && IsKnownExtErrorCode(strings.TrimSpace(e.Message)) {
		parsed.Code = strings.TrimSpace(e.Message)
	}
	if !IsKnownExtErrorCode(parsed.Code) {
		return nil, false
	}
	parsed.Message = e.Message
	return &parsed, true
}

// ParseExtError unwraps an error returned by Supervisor/Transport and extracts
// its standardized ws-ext/v1 ExtError if present.
func ParseExtError(err error) (*ExtError, bool) {
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) {
		return rpcErr.ExtError()
	}
	var extErr *ExtError
	if errors.As(err, &extErr) && IsKnownExtErrorCode(extErr.Code) {
		return extErr, true
	}
	return nil, false
}

// NewExtRPCError builds a JSON-RPC 2.0 error carrying a standardized ws-ext/v1
// error taxonomy code and its optional metadata.
func NewExtRPCError(ext ExtError) (*RPCError, error) {
	if !IsKnownExtErrorCode(ext.Code) {
		return nil, fmt.Errorf("unknown ws-ext/v1 error code %q", ext.Code)
	}
	if ext.Code == ErrCodeRateLimited && ext.RetryAfterMs <= 0 {
		return nil, errors.New("RATE_LIMITED requires retry_after_ms > 0")
	}
	data := map[string]any{"code": ext.Code}
	if ext.ReauthRequired {
		data["reauth_required"] = true
	}
	if ext.RetryAfterMs > 0 {
		data["retry_after_ms"] = ext.RetryAfterMs
	}
	if ext.MaxTextBytes > 0 {
		data["max_text_bytes"] = ext.MaxTextBytes
	}
	if ext.MaxAttachmentBytes > 0 {
		data["max_attachment_bytes"] = ext.MaxAttachmentBytes
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	msg := ext.Message
	if msg == "" {
		msg = ext.Code
	}
	return &RPCError{
		Code:    JSONRPCExtensionError,
		Message: msg,
		Data:    raw,
	}, nil
}

func jsonNumberInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		iv, err := n.Int64()
		return iv, err == nil
	default:
		return 0, false
	}
}
