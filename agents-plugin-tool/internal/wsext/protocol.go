package wsext

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Core ws-ext/v1 protocol constants.
const (
	ProtocolV1    = "ws-ext/v1"
	MaxFrameBytes = 4 * 1024 * 1024 // 4 MiB

	RuntimePython = "python"
	RuntimeExec   = "exec"

	RunModeBackground = "background"
	RunModeOnDemand   = "on-demand"
)

// Adapter status values reported via ext/status and ext/test_connection.
const (
	StateConnected      = "connected"
	StateSyncing        = "syncing"
	StateRateLimited    = "rate_limited"
	StateReauthRequired = "reauth_required"
	StateError          = "error"
)

// Auth state and interactive re-auth challenge status/action constants.
const (
	AuthStateAuthenticated  = "authenticated"
	AuthStateReauthRequired = "reauth_required"

	AuthStatusAuthenticated = "authenticated"
	AuthStatusChallenge     = "challenge"
	AuthStatusFailed        = "failed"

	AuthActionSubmit = "submit"
	AuthActionCancel = "cancel"
)

// Host -> Ext JSON-RPC 2.0 methods.
const (
	MethodExtInitialize     = "ext/initialize"
	MethodExtPing           = "ext/ping"
	MethodExtShutdown       = "ext/shutdown"
	MethodExtTestConnection = "ext/test_connection"
	MethodExtHTTPRequest    = "ext/http_request"
	MethodExtOAuthCallback  = "ext/oauth_callback"
	MethodAuthSubmit        = "auth/submit"
	MethodSyncStart         = "sync/start"
	MethodSyncStop          = "sync/stop"
	MethodSyncNow           = "sync/now"
	MethodHistoryFetch      = "history/fetch"
	MethodBlobFetch         = "blob/fetch"
	// MethodExtAction is reserved for protocol stage 2 interactive_actions.
	// The protocol stage 1 host never sends it and answers adapter calls with -32601.
	MethodExtAction = "ext/action"
)

// Ext -> Host JSON-RPC 2.0 methods.
const (
	MethodCacheUpsert        = "cache/upsert"
	MethodEventEphemeral     = "event/ephemeral"
	MethodExtStatus          = "ext/status"
	MethodExtProgress        = "ext/progress"
	MethodExtLog             = "ext/log"
	MethodSyncCursorSave     = "sync/cursor_save"
	MethodSyncCursorLoad     = "sync/cursor_load"
	MethodAuthReauthRequired = "auth/reauth_required"
	MethodAuthSessionSave    = "auth/session_save"
	MethodAuthSessionClear   = "auth/session_clear"
	MethodBlobPrepare        = "blob/prepare"
	MethodBlobCommit         = "blob/commit"
	MethodBlobAbort          = "blob/abort"
	// MethodHostEvent is reserved for protocol stage 2 daemon_events.
	// The protocol stage 1 host never sends it and answers adapter calls with -32601.
	MethodHostEvent = "host/event"
)

var (
	pluginIDRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	configKeyRe   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	challengeIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)
)

// IsReservedMethod reports whether method is reserved for protocol stage 2
// (ext/action or host/event).
func IsReservedMethod(method string) bool {
	return method == MethodExtAction || method == MethodHostEvent
}

// ValidatePluginID validates a ws-ext/v1 plugin ID.
func ValidatePluginID(id string) error {
	if !pluginIDRe.MatchString(id) || id == "default" || id == "auto" {
		return fmt.Errorf("invalid extension plugin id %q", id)
	}
	return nil
}

// NetworkConfig carries normalized proxy and CA settings passed to adapters
// both in ext/initialize and as standard subprocess environment variables.
type NetworkConfig struct {
	HTTPProxy    string `json:"http_proxy"`
	HTTPSProxy   string `json:"https_proxy"`
	NoProxy      string `json:"no_proxy"`
	CABundlePath string `json:"ca_bundle_path"`
	TLSVerify    bool   `json:"tls_verify"`
}

// DefaultNetworkConfig returns a NetworkConfig with strict TLS verification on.
func DefaultNetworkConfig() NetworkConfig {
	return NetworkConfig{TLSVerify: true}
}

// NetworkOptions configures host network settings for adapters. Leaving
// TLSVerify nil defaults to strict TLS verification enabled (true), even when
// proxy or CA bundle fields are populated.
type NetworkOptions struct {
	HTTPProxy    string
	HTTPSProxy   string
	NoProxy      string
	CABundlePath string
	TLSVerify    *bool
}

// Resolve converts NetworkOptions into a wire NetworkConfig with TLSVerify
// defaulting to true unless explicitly set to false.
func (o NetworkOptions) Resolve() NetworkConfig {
	tlsVerify := true
	if o.TLSVerify != nil {
		tlsVerify = *o.TLSVerify
	}
	return NetworkConfig{
		HTTPProxy:    o.HTTPProxy,
		HTTPSProxy:   o.HTTPSProxy,
		NoProxy:      o.NoProxy,
		CABundlePath: o.CABundlePath,
		TLSVerify:    tlsVerify,
	}
}

// LimitsHint communicates host-side wire limits during ext/initialize.
type LimitsHint struct {
	MaxFrameBytes int `json:"max_frame_bytes"`
}

// InitializeParams is the Host -> Ext ext/initialize request payload.
// RuntimeSession is carried as raw JSON bytes so opaque adapter values
// (including 64-bit integer IDs) round-trip without float64 rounding.
type InitializeParams struct {
	Protocol       string            `json:"protocol"`
	PluginID       string            `json:"plugin_id"`
	InstanceID     string            `json:"instance_id"`
	Config         map[string]any    `json:"config"`
	ConfigSecrets  map[string]string `json:"config_secrets"`
	RuntimeSession json.RawMessage   `json:"runtime_session"`
	Network        NetworkConfig     `json:"network"`
	LimitsHint     LimitsHint        `json:"limits_hint"`
}

// AdapterLimits is returned by ext/initialize to describe adapter-side caps.
type AdapterLimits struct {
	MaxTextBytes         int      `json:"max_text_bytes,omitempty"`
	MaxAttachmentsPerMsg int      `json:"max_attachments_per_msg,omitempty"`
	MaxAttachmentBytes   int64    `json:"max_attachment_bytes,omitempty"`
	SupportedReactions   []string `json:"supported_reactions,omitempty"`
}

// InitializeResult is returned by Ext -> Host in response to ext/initialize.
type InitializeResult struct {
	Protocol     string        `json:"protocol"`
	Capabilities []string      `json:"capabilities,omitempty"`
	Limits       AdapterLimits `json:"limits"`
	AuthState    string        `json:"auth_state"`
}

// ValidateInitializeResult validates the adapter's ext/initialize reply.
func ValidateInitializeResult(r InitializeResult) error {
	if r.Protocol != ProtocolV1 {
		return fmt.Errorf("ext/initialize protocol %q does not match %q", r.Protocol, ProtocolV1)
	}
	switch r.AuthState {
	case "", AuthStateAuthenticated, AuthStateReauthRequired:
	default:
		return fmt.Errorf("ext/initialize unsupported auth_state %q", r.AuthState)
	}
	return nil
}

// TestConnectionResult is returned by Host -> Ext ext/test_connection.
type TestConnectionResult struct {
	OK      bool   `json:"ok"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// ValidateTestConnectionResult validates an ext/test_connection reply.
func ValidateTestConnectionResult(r TestConnectionResult) error {
	switch r.State {
	case StateConnected, StateRateLimited, StateReauthRequired, StateError:
		return nil
	default:
		return fmt.Errorf("ext/test_connection unsupported state %q", r.State)
	}
}

// AuthFieldSchema describes one interactive re-auth input field.
type AuthFieldSchema struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// AuthSubmitParams is the Host -> Ext auth/submit request payload.
type AuthSubmitParams struct {
	ChallengeID string            `json:"challenge_id"`
	Action      string            `json:"action"`
	Values      map[string]string `json:"values,omitempty"`
}

// AuthChallengeResult is the shared wire shape for auth/submit responses and
// auth/reauth_required requests. ChallengeAssetBlobID is carried as an opaque
// string through the Phase 2 state machine; blob resolution happens in Phase 3.
type AuthChallengeResult struct {
	Status               string            `json:"status"`
	ChallengeID          string            `json:"challenge_id,omitempty"`
	FieldsSchema         []AuthFieldSchema `json:"fields_schema,omitempty"`
	ChallengeAssetBlobID string            `json:"challenge_asset_blob_id,omitempty"`
	QRText               string            `json:"qr_text,omitempty"`
	Message              string            `json:"message,omitempty"`
}

// ValidateAuthChallengeResult checks fields of an auth/reauth_required request
// or auth/submit reply.
func ValidateAuthChallengeResult(r AuthChallengeResult) error {
	switch r.Status {
	case AuthStatusAuthenticated, AuthStatusChallenge, AuthStatusFailed:
	default:
		return fmt.Errorf("unsupported auth status %q", r.Status)
	}
	if r.Status == AuthStatusChallenge {
		if strings.TrimSpace(r.ChallengeID) == "" {
			return errors.New("challenge status requires a non-empty challenge_id")
		}
		if !challengeIDRe.MatchString(r.ChallengeID) {
			return fmt.Errorf("invalid challenge_id %q", r.ChallengeID)
		}
	}
	seen := make(map[string]struct{}, len(r.FieldsSchema))
	for i, f := range r.FieldsSchema {
		if !configKeyRe.MatchString(f.Key) {
			return fmt.Errorf("fields_schema[%d]: invalid key %q", i, f.Key)
		}
		if _, dup := seen[f.Key]; dup {
			return fmt.Errorf("fields_schema[%d]: duplicate key %q", i, f.Key)
		}
		seen[f.Key] = struct{}{}
		switch f.Type {
		case "multiline_secret", "external_url", "string", "secret":
		default:
			return fmt.Errorf("fields_schema[%d]: unsupported type %q", i, f.Type)
		}
	}
	return nil
}

// AuthSessionSaveParams is the Ext -> Host auth/session_save request payload.
type AuthSessionSaveParams struct {
	RuntimeSession map[string]any `json:"runtime_session"`
}

// StatusNotification is the Ext -> Host ext/status notification payload.
type StatusNotification struct {
	State        string `json:"state"`
	RetryAfterMs int64  `json:"retry_after_ms,omitempty"`
	Message      string `json:"message,omitempty"`
}

// ValidateStatusNotification validates an ext/status notification payload.
func ValidateStatusNotification(n StatusNotification) error {
	switch n.State {
	case StateConnected, StateSyncing, StateRateLimited, StateReauthRequired, StateError:
		return nil
	default:
		return fmt.Errorf("unsupported ext/status state %q", n.State)
	}
}

// ProgressNotification is the Ext -> Host ext/progress notification payload.
type ProgressNotification struct {
	Task  string `json:"task"`
	Scope string `json:"scope,omitempty"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// LogNotification is the Ext -> Host ext/log notification payload.
type LogNotification struct {
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Fields  map[string]any `json:"fields,omitempty"`
}

// OAuthCallbackParams is the Host -> Ext ext/oauth_callback request payload.
type OAuthCallbackParams struct {
	Query string `json:"query"`
}

// HTTPRequestParams is the Host -> Ext ext/http_request request payload.
type HTTPRequestParams struct {
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Query      string              `json:"query"`
	Headers    map[string][]string `json:"headers"`
	BodyText   *string             `json:"body_text,omitempty"`
	BodyBlobID string              `json:"body_blob_id,omitempty"`
}

// HTTPRequestResult is the Ext -> Host ext/http_request response payload.
type HTTPRequestResult struct {
	Status   int                 `json:"status"`
	Headers  map[string][]string `json:"headers,omitempty"`
	BodyText string              `json:"body_text,omitempty"`
}
