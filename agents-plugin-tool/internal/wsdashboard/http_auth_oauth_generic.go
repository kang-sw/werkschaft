package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

const (
	// httpAuthOAuthGeneric is the provider of a PKCE sign-in whose endpoints
	// the owner supplies instead of a forge host. Its slot has no git_host or
	// api_host.
	httpAuthOAuthGeneric = "generic"
	// httpAuthOAuthMaxAuthorize bounds the authorize endpoint and the extra
	// parameters, each, so the redirect stays within common header limits.
	httpAuthOAuthMaxAuthorize = 4 << 10
)

// httpAuthOAuthGenericBody starts a generic PKCE sign-in. Provider is always
// httpAuthOAuthGeneric. An empty ClientSecret is a public client: a stored
// secret is never reused. AuthorizeEndpoint and ExtraAuthorizeParams live only
// in the flow.
type httpAuthOAuthGenericBody struct {
	Nonce                string   `json:"nonce"`
	SlotID               string   `json:"slot_id,omitempty"`
	Provider             string   `json:"provider"`
	TargetURL            string   `json:"target_url"`
	TokenEndpoint        string   `json:"token_endpoint"`
	ClientID             string   `json:"client_id"`
	ClientSecret         string   `json:"client_secret,omitempty"`
	Scopes               []string `json:"scopes,omitempty"`
	AuthorizeEndpoint    string   `json:"authorize_endpoint"`
	ExtraAuthorizeParams string   `json:"extra_authorize_params,omitempty"`
}

// decodeHTTPAuthPKCEStart reads a PKCE start body: the generic form when it
// names that provider, else the forge form. Each form refuses the other's
// members as unknown, so a mixed body never starts a flow.
func decodeHTTPAuthPKCEStart(w http.ResponseWriter, r *http.Request) (forge httpAuthOAuthStartBody, generic *httpAuthOAuthGenericBody, err error) {
	var raw json.RawMessage
	if err := decodeHTTPAuthBody(w, r, &raw); err != nil {
		return forge, nil, err
	}
	defer clear(raw)
	var peek struct {
		Provider string `json:"provider"`
	}
	var body any = &forge
	if json.Unmarshal(raw, &peek) == nil && peek.Provider == httpAuthOAuthGeneric {
		generic = &httpAuthOAuthGenericBody{}
		body = generic
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	// The decoder replaces invalid UTF-8, which would change a client secret.
	if dec.Decode(body) != nil || (generic != nil && !utf8.Valid(raw)) {
		return httpAuthOAuthStartBody{}, nil, httpAuthFail(http.StatusBadRequest, "invalid_json")
	}
	return forge, generic, nil
}

// httpAuthOAuthGenericPlan validates a generic start body into an unstarted
// flow, so every bad fixed input is refused before the provider issues a code.
func httpAuthOAuthGenericPlan(a *HTTPAuth, body *httpAuthOAuthGenericBody, intent httpAuthNonceIntent) (*httpAuthOAuthFlow, error) {
	secret := wscred.NewSecret(body.ClientSecret)
	slot, err := wshttpauth.ValidateGenericPKCE(body.TargetURL, body.TokenEndpoint, body.ClientID, body.Scopes, secret, a.selfPort)
	if err != nil {
		return nil, err
	}
	endpoint, params, err := httpAuthOAuthAuthorize(body.AuthorizeEndpoint, body.ExtraAuthorizeParams)
	if err != nil {
		return nil, err
	}
	f := &httpAuthOAuthFlow{
		provider: httpAuthOAuthGeneric, method: slot.Method, target: slot.TargetURL,
		tokenEndpoint: slot.TokenEndpoint, clientID: slot.ClientID, clientSecret: secret, scopes: slot.Scopes,
		slotID: intent.Target, generation: intent.Generation,
		authorizeEndpoint: endpoint, authorizeParams: params,
	}
	if err := httpAuthOAuthGenericSlot(a, f); err != nil {
		return nil, err
	}
	return f, nil
}

// httpAuthOAuthGenericSlot checks the stored slot a generic flow signs in
// again: still at the flow's generation, itself a generic PKCE slot, and with
// the same target, token endpoint, and client ID. A new slot always passes.
func httpAuthOAuthGenericSlot(a *HTTPAuth, f *httpAuthOAuthFlow) error {
	if f.slotID == "" {
		return nil
	}
	slot, _, gen, err := a.ownerLookup(f.slotID)
	switch {
	case err != nil:
		return httpAuthStoreError(err)
	case slot.Linked:
		return wshttpauth.ErrReadOnly
	case gen != f.generation:
		return wshttpauth.ErrStale
	case slot.Method != wshttpauth.PKCE, slot.GitHost != "", slot.APIHost != "",
		slot.TargetURL != f.target, slot.TokenEndpoint != f.tokenEndpoint, slot.ClientID != f.clientID:
		return httpAuthFail(http.StatusBadRequest, "locked_field")
	}
	return nil
}

// httpAuthOAuthAuthorize splits an owner-supplied authorize endpoint into its
// query-free URL and the parameters to send: the endpoint's own plus extra (a
// form-encoded query string). Either source naming a parameter the daemon
// generates, or both naming the same one, is refused.
func httpAuthOAuthAuthorize(endpoint, extra string) (string, url.Values, error) {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > httpAuthOAuthMaxAuthorize || httpAuthOAuthRawUnsafe(endpoint) ||
		u.Scheme != "https" || curlValidateURL(u) != nil {
		return "", nil, httpAuthFail(http.StatusBadRequest, "invalid_authorize_endpoint")
	}
	params, ok := httpAuthOAuthParams(u.RawQuery)
	more, okMore := httpAuthOAuthParams(extra)
	if !ok || !okMore || strings.HasPrefix(extra, "?") {
		return "", nil, httpAuthFail(http.StatusBadRequest, "invalid_authorize_params")
	}
	for name, values := range more {
		if _, dup := params[name]; dup {
			return "", nil, httpAuthFail(http.StatusBadRequest, "invalid_authorize_params")
		}
		params[name] = values
	}
	u.RawQuery, u.ForceQuery = "", false
	return u.String(), params, nil
}

// httpAuthOAuthParams parses one application/x-www-form-urlencoded source.
// Names are judged decoded, so an escaped reserved name is refused too;
// repeated names keep their values in order.
func httpAuthOAuthParams(raw string) (url.Values, bool) {
	if len(raw) > httpAuthOAuthMaxAuthorize || httpAuthOAuthRawUnsafe(raw) {
		return nil, false
	}
	q, err := url.ParseQuery(raw) // refuses a bad escape and a raw ';'
	if err != nil {
		return nil, false
	}
	for name, values := range q {
		if httpAuthOAuthReserved(name) || !utf8.ValidString(name) {
			return nil, false
		}
		for _, v := range values {
			if !utf8.ValidString(v) {
				return nil, false
			}
		}
	}
	return q, true
}

// httpAuthOAuthReserved reports an authorize parameter startPKCE generates.
func httpAuthOAuthReserved(name string) bool {
	switch name {
	case "client_id", "redirect_uri", "response_type", "scope", "state", "code_challenge", "code_challenge_method":
		return true
	}
	return false
}

// httpAuthOAuthRawUnsafe reports a byte that must be percent-encoded in a URL
// or query: a control, a space, a backslash, or '#' (any fragment, even an
// empty one).
func httpAuthOAuthRawUnsafe(raw string) bool {
	for i := 0; i < len(raw); i++ {
		if c := raw[i]; c <= 0x20 || c == 0x7f || c == '\\' || c == '#' {
			return true
		}
	}
	return false
}
