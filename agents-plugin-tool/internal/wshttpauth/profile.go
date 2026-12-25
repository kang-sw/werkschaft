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
	ProviderRef        string    `json:"provider_ref,omitempty"`
}

// Material is for trusted writers and request injection only. Value holds
// the bearer, custom header, or query value. Machine tokens stay in RAM.
type Material struct {
	Value, Username, Password               wscred.Secret
	ClientSecret, AccessToken, RefreshToken wscred.Secret
}
