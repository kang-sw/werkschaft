// Package wshttpauth owns daemon-private, per-target HTTP credentials.
package wshttpauth

import (
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	DefaultShared = "default-shared"
	ExplicitGrant = "explicit-grant"

	Bearer            = "bearer"
	Header            = "header"
	Basic             = "basic"
	Query             = "query"
	ClientCredentials = "oauth2_client_credentials"
	Device            = "oauth2_device"
	PKCE              = "oauth2_pkce"

	// ProviderOpenRouter names the provider whose key a linked slot sends; the
	// key stays in credentials.json (wscred.ProviderOpenRouter).
	ProviderOpenRouter = string(wscred.ProviderOpenRouter)
	// LinkedOpenRouterID is the reserved ID of a former built-in slot. No slot
	// has it, and a sealed document holding it is refused.
	LinkedOpenRouterID = "provider:openrouter"

	// linkedScheme, linkedHost and linkedPort are the only origin a linked
	// slot may target.
	linkedScheme = "https"
	linkedHost   = "openrouter.ai"
	linkedPort   = 443
)

// Slot is the non-secret portion of a profile. TargetURL binds the scheme,
// host, effective port and path prefix. Only ID can identify a session grant.
type Slot struct {
	ID                 string    `json:"id"`
	Name               string    `json:"slot"`
	Alias              string    `json:"alias,omitempty"`
	TargetURL          string    `json:"target_url"`
	AllowHTTPPlaintext bool      `json:"allow_http_plaintext,omitempty"`
	GitHost            string    `json:"git_host,omitempty"`
	APIHost            string    `json:"api_host,omitempty"`
	Visibility         string    `json:"visibility"`
	Method             string    `json:"auth_method"`
	Field              string    `json:"field,omitempty"`
	Prefix             string    `json:"prefix,omitempty"`
	TokenEndpoint      string    `json:"token_endpoint,omitempty"`
	ClientID           string    `json:"client_id,omitempty"`
	Scopes             []string  `json:"scopes,omitempty"`
	ExpiresAt          time.Time `json:"expires_at,omitempty"`
	// Linked marks a slot that sends the account's OpenRouter key instead of
	// a secret of its own. It is never serialized: a stored slot is linked
	// exactly when linkedShape says so. On Save it only asks a create to link.
	Linked bool `json:"-"`
}

// Material is for trusted writers and request injection only. Value holds
// the bearer, custom header, or query value. Machine tokens stay in RAM.
type Material struct {
	Value, Username, Password               wscred.Secret
	ClientSecret, AccessToken, RefreshToken wscred.Secret
}

// IsZero reports whether m carries no secret at all.
func (m Material) IsZero() bool {
	return m.Value.IsZero() && m.Username.IsZero() && m.Password.IsZero() &&
		m.ClientSecret.IsZero() && m.AccessToken.IsZero() && m.RefreshToken.IsZero()
}

// clone returns s with its own Scopes slice.
func (s Slot) clone() Slot {
	if s.Scopes != nil {
		s.Scopes = append([]string(nil), s.Scopes...)
	}
	return s
}
