package wsdashboard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

// githubOAuthAppClientID is the built-in Werkschaft GitHub OAuth App's public
// client ID (Device Flow enabled; no client secret). It is a package var, not
// a const, so a build can inject it with
// -ldflags "-X github.com/kang-sw/devenv/internal/wsdashboard.githubOAuthAppClientID=<id>".
// While it is empty only github.com device sign-in is disabled; github.com
// PATs, GitHub Enterprise with an owner-supplied client ID, and GitLab stay
// available.
var githubOAuthAppClientID = ""

// Interactive OAuth sign-in (Settings direct entry only). The owner's click
// starts a flow; the daemon talks to the canonical forge endpoints, or a
// generic sign-in's owner-supplied token endpoint, itself, and a token
// reaches the slot store only on the owner's nonce-bound Save. No route
// returns or accepts an access, refresh, or device token, a code verifier, or
// a provider error text, and none returns a client secret.
const (
	httpAuthOAuthCallbackPath = httpAuthRoutePrefix + "/oauth/callback"

	httpAuthOAuthMaxFlows = 8
	// httpAuthOAuthDeviceMaxLife caps a device code's lifetime; the PKCE
	// browser step gets httpAuthOAuthPKCELife.
	httpAuthOAuthDeviceMaxLife = 15 * time.Minute
	httpAuthOAuthPKCELife      = 10 * time.Minute
	// httpAuthOAuthHold is how long an authorized flow waits for Save.
	httpAuthOAuthHold = 10 * time.Minute
	// httpAuthOAuthRetain keeps a finished flow's status readable.
	httpAuthOAuthRetain = 2 * time.Minute

	httpAuthOAuthMinInterval = 5 * time.Second
	httpAuthOAuthMaxInterval = 60 * time.Second
	httpAuthOAuthSlowDown    = 5 * time.Second
	// httpAuthOAuthPollFailures ends a device flow after this many
	// consecutive transport or response failures.
	httpAuthOAuthPollFailures = 3
	httpAuthOAuthMaxUserCode  = 32
	httpAuthOAuthMaxCode      = 2048

	httpAuthOAuthPending    = "pending"
	httpAuthOAuthAuthorized = "authorized"
	httpAuthOAuthSaving     = "saving"
	httpAuthOAuthSaved      = "saved"
	httpAuthOAuthDenied     = "denied"
	httpAuthOAuthExpired    = "expired"
	httpAuthOAuthFailed     = "failed"
	httpAuthOAuthCancelled  = "cancelled"

	httpAuthOAuthDeviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
)

// httpAuthOAuthScopes is each forge's closed scope list, in display order;
// the first two are the defaults.
var httpAuthOAuthScopes = map[string][]string{
	wshttpauth.ForgeGitHub: {"repo", "read:org", "workflow", "gist"},
	wshttpauth.ForgeGitLab: {"api", "read_user", "read_repository", "write_repository"},
}

// httpAuthOAuthFlow is one sign-in. Every field is guarded by the owning
// httpAuthOAuthFlows mutex; secret fields never reach a view or a log.
type httpAuthOAuthFlow struct {
	id       string
	method   string // wshttpauth.Device or wshttpauth.PKCE
	provider string // wshttpauth.ForgeGitHub, ForgeGitLab, or httpAuthOAuthGeneric
	gitHost  string // empty, like apiHost and origin, for a generic flow
	target   string // canonical API target
	apiHost  string
	clientID string
	scopes   []string
	// slotID and generation bind a re-authorization to the slot the
	// owner's start nonce named; a new slot has both empty.
	slotID        string
	generation    uint64
	tokenEndpoint string
	origin        string // scheme://authority of the forge (never caller text)
	// clientSecret is a generic flow's optional confidential client secret,
	// held until the slot is saved.
	clientSecret wscred.Secret
	// authorizeEndpoint and authorizeParams (a generic flow's own query
	// parameters) are the inputs startPKCE turns into authorizeURL.
	authorizeEndpoint string
	authorizeParams   url.Values

	status  string
	errCode string
	// expires is the pending deadline, the authorized hold, or the
	// finished flow's retention, by status.
	expires time.Time

	userCode        string
	verificationURI string
	interval        time.Duration
	deviceCode      wscred.Secret

	state        wscred.Secret
	verifier     wscred.Secret
	authorizeURL string // carries state: served only as a redirect
	callbackURL  string
	code         wscred.Secret

	access, refresh wscred.Secret
	tokenExpires    time.Time

	cancel context.CancelFunc
}

// httpAuthOAuthFlows is the daemon's bounded, in-memory set of interactive
// sign-ins. Nothing persists: a restart ends every flow.
type httpAuthOAuthFlows struct {
	mu     sync.Mutex
	flows  []*httpAuthOAuthFlow // oldest first, at most httpAuthOAuthMaxFlows
	ctx    context.Context
	stop   context.CancelFunc
	closed bool
	wg     sync.WaitGroup

	// Test seams: the clock, the wait between device polls, the built-in
	// GitHub client ID, and randomness.
	now      func() time.Time
	wait     func(context.Context, time.Duration) error
	clientID func() string
	read     func([]byte) (int, error)
}

func (m *httpAuthOAuthFlows) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *httpAuthOAuthFlows) builtinClientID() string {
	if m.clientID != nil {
		return m.clientID()
	}
	return githubOAuthAppClientID
}

func httpAuthOAuthSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *httpAuthOAuthFlows) random(n int) (string, bool) {
	buf := make([]byte, n)
	read := m.read
	if read == nil {
		read = rand.Read
	}
	if got, err := read(buf); err != nil || got != n {
		return "", false
	}
	return hex.EncodeToString(buf), true
}

// close cancels every flow and joins the device pollers. Later starts fail.
func (m *httpAuthOAuthFlows) close() {
	m.mu.Lock()
	m.closed = true
	if m.stop != nil {
		m.stop()
	}
	for _, f := range m.flows {
		m.dropSecretsLocked(f)
	}
	m.flows = nil
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *httpAuthOAuthFlows) dropSecretsLocked(f *httpAuthOAuthFlow) {
	if f.cancel != nil {
		f.cancel()
	}
	f.deviceCode, f.state, f.verifier, f.code = wscred.Secret{}, wscred.Secret{}, wscred.Secret{}, wscred.Secret{}
	f.access, f.refresh, f.clientSecret = wscred.Secret{}, wscred.Secret{}, wscred.Secret{}
	f.authorizeURL, f.authorizeEndpoint, f.authorizeParams = "", "", nil
}

// finishLocked moves f to a final status, drops its secrets, and keeps its
// status readable for httpAuthOAuthRetain.
func (m *httpAuthOAuthFlows) finishLocked(f *httpAuthOAuthFlow, status, code string) {
	f.status, f.errCode = status, code
	f.expires = m.clock().Add(httpAuthOAuthRetain)
	m.dropSecretsLocked(f)
}

func httpAuthOAuthFinal(status string) bool {
	switch status {
	case httpAuthOAuthPending, httpAuthOAuthAuthorized, httpAuthOAuthSaving:
		return false
	}
	return true
}

// pruneLocked expires due flows and removes finished ones past retention.
// The set holds at most httpAuthOAuthMaxFlows entries, so a pass is O(1).
func (m *httpAuthOAuthFlows) pruneLocked() {
	now := m.clock()
	kept := m.flows[:0]
	for _, f := range m.flows {
		if now.Before(f.expires) {
			kept = append(kept, f)
			continue
		}
		switch f.status {
		case httpAuthOAuthPending, httpAuthOAuthAuthorized:
			m.finishLocked(f, httpAuthOAuthExpired, "")
			kept = append(kept, f)
		case httpAuthOAuthSaving:
			kept = append(kept, f) // the saver finishes it
		default:
			m.dropSecretsLocked(f)
		}
	}
	clear(m.flows[len(kept):])
	m.flows = kept
}

// addLocked inserts f, evicting the oldest finished flow, else the oldest
// flow not being saved, when the set is full.
func (m *httpAuthOAuthFlows) addLocked(f *httpAuthOAuthFlow) error {
	m.pruneLocked()
	if len(m.flows) >= httpAuthOAuthMaxFlows {
		victim := -1
		for i, g := range m.flows {
			if httpAuthOAuthFinal(g.status) {
				victim = i
				break
			}
		}
		if victim < 0 {
			for i, g := range m.flows {
				if g.status != httpAuthOAuthSaving {
					victim = i
					break
				}
			}
		}
		if victim < 0 {
			return httpAuthFail(http.StatusTooManyRequests, "too_many_flows")
		}
		m.dropSecretsLocked(m.flows[victim])
		m.flows[victim].status = httpAuthOAuthCancelled
		m.flows = append(m.flows[:victim], m.flows[victim+1:]...)
	}
	m.flows = append(m.flows, f)
	return nil
}

func (m *httpAuthOAuthFlows) findLocked(id string) *httpAuthOAuthFlow {
	m.pruneLocked()
	for _, f := range m.flows {
		if f.id == id {
			return f
		}
	}
	return nil
}

// httpAuthOAuthView is everything the owner UI sees of a flow: the
// user-facing device code and verification page, the redirect path that
// opens the provider's sign-in page, and the status. No secret.
type httpAuthOAuthView struct {
	FlowID          string    `json:"flow_id"`
	Provider        string    `json:"provider"`
	Method          string    `json:"auth_method"`
	GitHost         string    `json:"git_host"`
	TargetURL       string    `json:"target_url"`
	APIHost         string    `json:"api_host"`
	SlotID          string    `json:"slot_id,omitempty"`
	Scopes          []string  `json:"scopes"`
	Status          string    `json:"status"`
	Error           string    `json:"error,omitempty"`
	ExpiresAt       time.Time `json:"expires_at"`
	UserCode        string    `json:"user_code,omitempty"`
	VerificationURI string    `json:"verification_uri,omitempty"`
	Interval        int       `json:"interval,omitempty"`
	AuthorizePath   string    `json:"authorize_path,omitempty"`
	CallbackURL     string    `json:"callback_url,omitempty"`
}

func (f *httpAuthOAuthFlow) view() httpAuthOAuthView {
	v := httpAuthOAuthView{
		FlowID: f.id, Provider: f.provider, Method: f.method, GitHost: f.gitHost,
		TargetURL: f.target, APIHost: f.apiHost, SlotID: f.slotID,
		Scopes: append([]string{}, f.scopes...), Status: f.status, Error: f.errCode,
		ExpiresAt: f.expires.UTC(),
	}
	if f.status == httpAuthOAuthPending {
		if f.method == wshttpauth.Device {
			v.UserCode, v.VerificationURI = f.userCode, f.verificationURI
			v.Interval = int(f.interval / time.Second)
		} else {
			v.AuthorizePath = httpAuthRoutePrefix + "/oauth/authorize/" + f.id
			v.CallbackURL = f.callbackURL
		}
	}
	return v
}

// httpAuthOAuthStartBody starts one forge sign-in. Nonce is a registration
// nonce minted without request_id (lead requests never sign in) and for
// exactly slot_id (empty for a new slot). The provider endpoints derive from
// git_host alone.
type httpAuthOAuthStartBody struct {
	Nonce    string   `json:"nonce"`
	SlotID   string   `json:"slot_id,omitempty"`
	GitHost  string   `json:"git_host"`
	ClientID string   `json:"client_id,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
}

// httpAuthOAuthPlan validates a start body into an unstarted flow: the
// canonical forge mapping, the client ID rule (the built-in GitHub App for
// github.com, an owner-supplied ID elsewhere), the closed scope list, and
// the re-authorized slot's binding.
func (d *Daemon) httpAuthOAuthPlan(a *HTTPAuth, forge string, body httpAuthOAuthStartBody, intent httpAuthNonceIntent) (*httpAuthOAuthFlow, error) {
	target, apiHost, err := wshttpauth.ForgeTarget(forge, body.GitHost)
	if err != nil {
		return nil, httpAuthFail(http.StatusBadRequest, "invalid_git_host")
	}
	f := &httpAuthOAuthFlow{
		provider: forge, gitHost: body.GitHost, target: target, apiHost: apiHost,
		origin: "https://" + body.GitHost, slotID: intent.Target, generation: intent.Generation,
	}
	clientID := body.ClientID
	switch {
	case forge == wshttpauth.ForgeGitHub && body.GitHost == "github.com":
		if clientID != "" {
			return nil, httpAuthFail(http.StatusBadRequest, "client_id_not_allowed")
		}
		if clientID = d.httpAuthOAuth.builtinClientID(); clientID == "" {
			return nil, httpAuthFail(http.StatusConflict, "github_oauth_app_unconfigured")
		}
	case clientID == "":
		return nil, httpAuthFail(http.StatusBadRequest, "client_id_required")
	}
	if !httpAuthOAuthClientID(clientID) {
		return nil, httpAuthFail(http.StatusBadRequest, "invalid_client_id")
	}
	f.clientID = clientID
	if f.scopes, err = httpAuthOAuthScopeList(forge, body.Scopes); err != nil {
		return nil, err
	}
	if forge == wshttpauth.ForgeGitHub {
		f.method, f.tokenEndpoint = wshttpauth.Device, f.origin+"/login/oauth/access_token"
	} else {
		f.method, f.tokenEndpoint = wshttpauth.PKCE, f.origin+"/oauth/token"
		f.authorizeEndpoint = f.origin + "/oauth/authorize"
	}
	if f.slotID != "" {
		slot, _, gen, err := a.ownerLookup(f.slotID)
		switch {
		case err != nil:
			return nil, httpAuthStoreError(err)
		case slot.Linked:
			return nil, wshttpauth.ErrReadOnly
		case gen != f.generation:
			return nil, wshttpauth.ErrStale
		}
	}
	return f, nil
}

func httpAuthOAuthClientID(id string) bool {
	if id == "" || len(id) > 256 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if c := id[i]; c <= 0x20 || c >= 0x7f || c == ':' {
			return false
		}
	}
	return true
}

// httpAuthOAuthScopeList checks scopes against the forge's closed list and
// returns them deduplicated in list order; empty selects the defaults.
func httpAuthOAuthScopeList(forge string, scopes []string) ([]string, error) {
	allowed := httpAuthOAuthScopes[forge]
	if len(scopes) == 0 {
		return append([]string(nil), allowed[:2]...), nil
	}
	want := map[string]bool{}
	for _, s := range scopes {
		known := false
		for _, a := range allowed {
			known = known || a == s
		}
		if !known {
			return nil, httpAuthFail(http.StatusBadRequest, "invalid_scope")
		}
		want[s] = true
	}
	var out []string
	for _, a := range allowed {
		if want[a] {
			out = append(out, a)
		}
	}
	return out, nil
}

// httpAuthOAuthPost POSTs form to endpoint (an https URL built from a
// canonical forge host, or a validated generic token endpoint) through the
// guarded curl network: the destination is checked before dispatch and at
// every dial and proxy choice (the daemon's own port is refused), no redirect
// is followed, alive is re-checked at dispatch and dial, and the exchange and
// body are bounded. A clientSecret authenticates clientID with HTTP Basic. It
// returns the status and the bounded body for the caller to parse; it never
// surfaces provider text.
func httpAuthOAuthPost(ctx context.Context, a *HTTPAuth, endpoint string, form url.Values, clientID string, clientSecret wscred.Secret, alive func() error) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, httpAuthTokenTimeout)
	defer cancel()
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || curlValidateURL(u) != nil || u.RawQuery != "" {
		return 0, nil, errors.New("invalid provider endpoint")
	}
	if err := alive(); err != nil {
		return 0, nil, err
	}
	network := a.network
	if _, _, err := network.resolve(ctx, u.Hostname(), curlURLPort(u), a.selfPort); err != nil {
		return 0, nil, errors.New("provider destination refused")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	setHTTPAuthClientBasic(req, clientID, clientSecret)
	var received atomic.Int64
	client, transport := network.client(a.selfPort, CurlSession{Authorize: alive}, true, &received)
	defer transport.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, errors.New("provider request failed")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, httpAuthMaxTokenBody+1))
	if err != nil || len(raw) > httpAuthMaxTokenBody {
		return 0, nil, errors.New("provider response unreadable")
	}
	return resp.StatusCode, raw, nil
}

// httpAuthOAuthReply is the subset of a device-code or token response the
// daemon reads. error_description and error_uri are never read.
type httpAuthOAuthReply struct {
	DeviceCode   string          `json:"device_code"`
	UserCode     string          `json:"user_code"`
	ExpiresIn    json.RawMessage `json:"expires_in"`
	Interval     json.RawMessage `json:"interval"`
	AccessToken  string          `json:"access_token"`
	TokenType    string          `json:"token_type"`
	RefreshToken string          `json:"refresh_token"`
	Error        string          `json:"error"`
}

// parseHTTPAuthOAuthReply reads a JSON reply. OAuth errors arrive as 200
// (GitHub) or 400 (RFC 6749/8628); any other status is refused.
func parseHTTPAuthOAuthReply(status int, raw []byte) (httpAuthOAuthReply, bool) {
	var r httpAuthOAuthReply
	defer clear(raw)
	if status != http.StatusOK && status != http.StatusBadRequest {
		return r, false
	}
	if json.Unmarshal(raw, &r) != nil || (status == http.StatusBadRequest && r.Error == "") {
		return httpAuthOAuthReply{}, false
	}
	return r, true
}

// httpAuthOAuthErrorCode maps a provider's OAuth error to a fixed code.
func httpAuthOAuthErrorCode(e string) string {
	switch e {
	case "access_denied":
		return "access_denied"
	case "expired_token":
		return "expired_token"
	case "device_flow_disabled":
		return "device_flow_disabled"
	}
	return "provider_refused"
}

// httpAuthOAuthTokens validates a token reply: a bearer access token,
// optional refresh token, and expiry relative to now (zero: non-expiring).
func httpAuthOAuthTokens(r httpAuthOAuthReply, now time.Time) (access, refresh wscred.Secret, expires time.Time, ok bool) {
	if !httpAuthTokenText(r.AccessToken) || (r.RefreshToken != "" && !httpAuthTokenText(r.RefreshToken)) {
		return
	}
	if r.TokenType != "" && !strings.EqualFold(r.TokenType, "bearer") {
		return
	}
	life, valid := httpAuthExpiresIn(r.ExpiresIn)
	if !valid {
		return
	}
	if life > 0 {
		expires = now.Add(life)
	}
	return wscred.NewSecret(r.AccessToken), wscred.NewSecret(r.RefreshToken), expires, true
}

func httpAuthOAuthSeconds(raw json.RawMessage, def, lo, hi time.Duration) (time.Duration, bool) {
	d, ok := httpAuthExpiresIn(raw)
	if !ok {
		return 0, false
	}
	if d == 0 {
		d = def
	}
	return min(max(d, lo), hi), true
}

func httpAuthOAuthUserCode(s string) bool {
	if s == "" || len(s) > httpAuthOAuthMaxUserCode {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// alive returns the pin check for a flow's network call: the flow is still
// in want and the set is open.
func (m *httpAuthOAuthFlows) alive(f *httpAuthOAuthFlow, want string) func() error {
	return func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed || f.status != want {
			return errors.New("HTTP auth sign-in is no longer active")
		}
		return nil
	}
}

func (m *httpAuthOAuthFlows) baseLocked() (context.Context, error) {
	if m.closed {
		return nil, httpAuthFail(http.StatusServiceUnavailable, "http_auth_unavailable")
	}
	if m.ctx == nil {
		m.ctx, m.stop = context.WithCancel(context.Background())
	}
	return m.ctx, nil
}

// startDevice requests a device code from the forge (the owner's click is
// the trigger), registers the flow, and starts its bounded poller.
func (m *httpAuthOAuthFlows) startDevice(ctx context.Context, a *HTTPAuth, f *httpAuthOAuthFlow) (httpAuthOAuthView, error) {
	id, ok := m.random(16)
	if !ok {
		return httpAuthOAuthView{}, httpAuthFail(http.StatusServiceUnavailable, "nonce_unavailable")
	}
	f.id, f.status = "oaf_"+id, httpAuthOAuthPending
	m.mu.Lock()
	_, err := m.baseLocked()
	m.mu.Unlock()
	if err != nil {
		return httpAuthOAuthView{}, err
	}
	form := url.Values{"client_id": {f.clientID}, "scope": {strings.Join(f.scopes, " ")}}
	status, raw, err := httpAuthOAuthPost(ctx, a, f.origin+"/login/device/code", form, f.clientID, wscred.Secret{}, m.alive(f, httpAuthOAuthPending))
	if err != nil {
		return httpAuthOAuthView{}, httpAuthFail(http.StatusBadGateway, "provider_unreachable")
	}
	r, ok := parseHTTPAuthOAuthReply(status, raw)
	if !ok {
		return httpAuthOAuthView{}, httpAuthFail(http.StatusBadGateway, "provider_response_invalid")
	}
	if r.Error != "" {
		return httpAuthOAuthView{}, httpAuthFail(http.StatusBadGateway, httpAuthOAuthErrorCode(r.Error))
	}
	life, okLife := httpAuthOAuthSeconds(r.ExpiresIn, httpAuthOAuthDeviceMaxLife, httpAuthOAuthMinInterval, httpAuthOAuthDeviceMaxLife)
	interval, okInt := httpAuthOAuthSeconds(r.Interval, httpAuthOAuthMinInterval, httpAuthOAuthMinInterval, httpAuthOAuthMaxInterval)
	if !okLife || !okInt || !httpAuthTokenText(r.DeviceCode) || !httpAuthOAuthUserCode(r.UserCode) {
		return httpAuthOAuthView{}, httpAuthFail(http.StatusBadGateway, "provider_response_invalid")
	}
	f.deviceCode, f.userCode, f.interval = wscred.NewSecret(r.DeviceCode), r.UserCode, interval
	// The verification page is the forge's own, never the provider's text.
	f.verificationURI = f.origin + "/login/device"
	m.mu.Lock()
	defer m.mu.Unlock()
	base, err := m.baseLocked()
	if err != nil {
		return httpAuthOAuthView{}, err
	}
	f.expires = m.clock().Add(life)
	var pollCtx context.Context
	pollCtx, f.cancel = context.WithCancel(base)
	if err := m.addLocked(f); err != nil {
		f.cancel()
		return httpAuthOAuthView{}, err
	}
	m.wg.Add(1)
	go m.pollDevice(pollCtx, a, f)
	return f.view(), nil
}

// pollDevice polls the token endpoint at the provider's interval until the
// owner approves or denies, the code expires, the flow is cancelled, or the
// daemon stops. An approved token is held in memory for Save only.
func (m *httpAuthOAuthFlows) pollDevice(ctx context.Context, a *HTTPAuth, f *httpAuthOAuthFlow) {
	defer m.wg.Done()
	wait := m.wait
	if wait == nil {
		wait = httpAuthOAuthSleep
	}
	m.mu.Lock()
	clientID := f.clientID
	interval, form := f.interval, url.Values{
		"client_id": {clientID}, "device_code": {f.deviceCode.Reveal()}, "grant_type": {httpAuthOAuthDeviceGrant},
	}
	m.mu.Unlock()
	alive := m.alive(f, httpAuthOAuthPending)
	failures := 0
	for {
		if wait(ctx, interval) != nil {
			return
		}
		m.mu.Lock()
		m.pruneLocked()
		live := f.status == httpAuthOAuthPending
		m.mu.Unlock()
		if !live {
			return
		}
		status, raw, err := httpAuthOAuthPost(ctx, a, f.tokenEndpoint, form, clientID, wscred.Secret{}, alive)
		if ctx.Err() != nil {
			return
		}
		r, ok := parseHTTPAuthOAuthReply(status, raw)
		if err != nil || !ok {
			if failures++; failures >= httpAuthOAuthPollFailures {
				m.end(f, httpAuthOAuthPending, httpAuthOAuthFailed, "provider_unreachable")
				return
			}
			continue
		}
		failures = 0
		switch r.Error {
		case "":
			access, refresh, expires, ok := httpAuthOAuthTokens(r, m.clock())
			if !ok {
				m.end(f, httpAuthOAuthPending, httpAuthOAuthFailed, "provider_response_invalid")
				return
			}
			m.mu.Lock()
			if f.status == httpAuthOAuthPending {
				f.status, f.expires = httpAuthOAuthAuthorized, m.clock().Add(httpAuthOAuthHold)
				f.access, f.refresh, f.tokenExpires, f.deviceCode = access, refresh, expires, wscred.Secret{}
			}
			m.mu.Unlock()
			return
		case "authorization_pending":
		case "slow_down":
			interval = min(interval+httpAuthOAuthSlowDown, httpAuthOAuthMaxInterval)
		case "expired_token":
			m.end(f, httpAuthOAuthPending, httpAuthOAuthExpired, "")
			return
		case "access_denied":
			m.end(f, httpAuthOAuthPending, httpAuthOAuthDenied, "access_denied")
			return
		default:
			m.end(f, httpAuthOAuthPending, httpAuthOAuthFailed, httpAuthOAuthErrorCode(r.Error))
			return
		}
	}
}

// end finishes f only while it is still in from.
func (m *httpAuthOAuthFlows) end(f *httpAuthOAuthFlow, from, status, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.status == from {
		m.finishLocked(f, status, code)
	}
}

// startPKCE registers an authorization-code flow with an S256 challenge. It
// makes no network call: the owner's browser opens the provider's sign-in
// page through the authorize redirect, and the code arrives at the callback.
// A flow it refuses keeps no secret.
func (m *httpAuthOAuthFlows) startPKCE(f *httpAuthOAuthFlow, callbackURL string) (_ httpAuthOAuthView, err error) {
	defer func() {
		if err != nil {
			m.mu.Lock()
			m.dropSecretsLocked(f)
			m.mu.Unlock()
		}
	}()
	id, ok1 := m.random(16)
	state, ok2 := m.random(32)
	verifierRaw := make([]byte, 32)
	read := m.read
	if read == nil {
		read = rand.Read
	}
	if n, err := read(verifierRaw); !ok1 || !ok2 || err != nil || n != len(verifierRaw) {
		return httpAuthOAuthView{}, httpAuthFail(http.StatusServiceUnavailable, "nonce_unavailable")
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierRaw)
	clear(verifierRaw)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{}
	maps.Copy(q, f.authorizeParams) // first, so a generated value always wins
	maps.Copy(q, url.Values{
		"client_id": {f.clientID}, "redirect_uri": {callbackURL}, "response_type": {"code"}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	})
	if len(f.scopes) > 0 {
		q.Set("scope", strings.Join(f.scopes, " "))
	}
	f.id, f.status, f.callbackURL = "oaf_"+id, httpAuthOAuthPending, callbackURL
	f.state, f.verifier = wscred.NewSecret(state), wscred.NewSecret(verifier)
	f.authorizeURL = f.authorizeEndpoint + "?" + q.Encode()
	f.authorizeEndpoint, f.authorizeParams = "", nil
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.baseLocked(); err != nil {
		return httpAuthOAuthView{}, err
	}
	f.expires = m.clock().Add(httpAuthOAuthPKCELife)
	if err := m.addLocked(f); err != nil {
		return httpAuthOAuthView{}, err
	}
	return f.view(), nil
}

// authorizeURL returns a pending PKCE flow's provider sign-in URL.
func (m *httpAuthOAuthFlows) authorizeURLOf(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.findLocked(id)
	if f == nil || f.method != wshttpauth.PKCE || f.status != httpAuthOAuthPending {
		return "", false
	}
	return f.authorizeURL, true
}

// callback records a provider's answer for the pending PKCE flow whose state
// matches (compared in constant time against every pending flow). The state
// is single-use: any answer ends the pending phase. It makes no network call.
func (m *httpAuthOAuthFlows) callback(state, code, providerErr string) bool {
	if state == "" || len(state) > 256 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	var hit *httpAuthOAuthFlow
	for _, f := range m.flows {
		if f.method == wshttpauth.PKCE && f.status == httpAuthOAuthPending &&
			subtle.ConstantTimeCompare([]byte(f.state.Reveal()), []byte(state)) == 1 {
			hit = f
		}
	}
	if hit == nil {
		return false
	}
	hit.state, hit.authorizeURL = wscred.Secret{}, ""
	switch {
	case providerErr == "access_denied":
		m.finishLocked(hit, httpAuthOAuthDenied, "access_denied")
	case providerErr != "":
		m.finishLocked(hit, httpAuthOAuthFailed, "provider_refused")
	case code == "" || len(code) > httpAuthOAuthMaxCode || !httpAuthTokenText(code):
		m.finishLocked(hit, httpAuthOAuthFailed, "provider_response_invalid")
	default:
		hit.status, hit.code = httpAuthOAuthAuthorized, wscred.NewSecret(code)
		hit.expires = m.clock().Add(httpAuthOAuthHold)
	}
	return true
}

func (m *httpAuthOAuthFlows) viewOf(id string) (httpAuthOAuthView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.findLocked(id)
	if f == nil {
		return httpAuthOAuthView{}, false
	}
	return f.view(), true
}

// cancelFlow ends a pending or authorized flow; a finished one is left as is.
func (m *httpAuthOAuthFlows) cancelFlow(id string) (httpAuthOAuthView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.findLocked(id)
	if f == nil {
		return httpAuthOAuthView{}, false
	}
	if f.status == httpAuthOAuthPending || f.status == httpAuthOAuthAuthorized {
		m.finishLocked(f, httpAuthOAuthCancelled, "")
	}
	return f.view(), true
}

// claim moves an authorized flow bound to intent's slot and generation to
// saving, so exactly one Save uses its grant.
func (m *httpAuthOAuthFlows) claim(id string, intent httpAuthNonceIntent) (*httpAuthOAuthFlow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.findLocked(id)
	switch {
	case f == nil:
		return nil, httpAuthFail(http.StatusNotFound, "flow_not_found")
	case f.status != httpAuthOAuthAuthorized:
		return nil, httpAuthFail(http.StatusConflict, "flow_not_authorized")
	case f.slotID != intent.Target:
		return nil, httpAuthFail(http.StatusBadRequest, "slot_mismatch")
	case f.generation != intent.Generation:
		return nil, wshttpauth.ErrStale
	}
	f.status = httpAuthOAuthSaving
	return f, nil
}

// exchangeCode trades a claimed PKCE flow's code for tokens (once; the code
// is spent whatever the answer). Tokens that arrive after close are dropped:
// close already cleared the flow, its client secret included.
func (m *httpAuthOAuthFlows) exchangeCode(ctx context.Context, a *HTTPAuth, f *httpAuthOAuthFlow) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return httpAuthFail(http.StatusServiceUnavailable, "http_auth_unavailable")
	}
	if f.method != wshttpauth.PKCE || f.code.IsZero() {
		m.mu.Unlock()
		return nil
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {f.code.Reveal()}, "redirect_uri": {f.callbackURL},
		"code_verifier": {f.verifier.Reveal()},
	}
	clientID, clientSecret := f.clientID, f.clientSecret
	if clientSecret.IsZero() {
		form.Set("client_id", clientID)
	}
	f.code, f.verifier = wscred.Secret{}, wscred.Secret{}
	m.mu.Unlock()
	status, raw, err := httpAuthOAuthPost(ctx, a, f.tokenEndpoint, form, clientID, clientSecret, m.alive(f, httpAuthOAuthSaving))
	if err != nil {
		return httpAuthFail(http.StatusBadGateway, "provider_unreachable")
	}
	r, ok := parseHTTPAuthOAuthReply(status, raw)
	if !ok || status != http.StatusOK {
		return httpAuthFail(http.StatusBadGateway, "provider_refused")
	}
	if r.Error != "" {
		return httpAuthFail(http.StatusBadGateway, httpAuthOAuthErrorCode(r.Error))
	}
	access, refresh, expires, ok := httpAuthOAuthTokens(r, m.clock())
	if !ok {
		return httpAuthFail(http.StatusBadGateway, "provider_response_invalid")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return httpAuthFail(http.StatusServiceUnavailable, "http_auth_unavailable")
	}
	f.access, f.refresh, f.tokenExpires = access, refresh, expires
	return nil
}

// slotLocked builds the slot a claimed flow saves. The owner chooses only the
// slot name, alias, and visibility; every other field comes from the flow,
// and a different value the owner sent is refused.
func (f *httpAuthOAuthFlow) slotLocked(prof wshttpauth.Slot) (wshttpauth.Slot, error) {
	c := wshttpauth.Slot{
		ID: f.slotID, Name: prof.Name, Alias: prof.Alias, Visibility: prof.Visibility,
		TargetURL: f.target, GitHost: f.gitHost, APIHost: f.apiHost, Method: f.method,
		TokenEndpoint: f.tokenEndpoint, ClientID: f.clientID, Scopes: append([]string(nil), f.scopes...),
		ExpiresAt: f.tokenExpires,
	}
	locked := func(given, want string) bool { return given != "" && given != want }
	if locked(prof.ID, c.ID) || locked(prof.TargetURL, c.TargetURL) || locked(prof.GitHost, c.GitHost) ||
		locked(prof.APIHost, c.APIHost) || locked(prof.Method, c.Method) || locked(prof.TokenEndpoint, c.TokenEndpoint) ||
		locked(prof.ClientID, c.ClientID) || prof.Field != "" || prof.Prefix != "" || prof.AllowHTTPPlaintext ||
		prof.Linked || !prof.ExpiresAt.IsZero() || (len(prof.Scopes) > 0 && strings.Join(prof.Scopes, " ") != strings.Join(c.Scopes, " ")) {
		return wshttpauth.Slot{}, httpAuthFail(http.StatusBadRequest, "locked_field")
	}
	return c, nil
}

// checkProfile refuses a profile slotLocked would refuse.
func (m *httpAuthOAuthFlows) checkProfile(f *httpAuthOAuthFlow, prof wshttpauth.Slot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := f.slotLocked(prof)
	return err
}

// candidate is the slot and secrets a claimed flow with a grant saves.
func (m *httpAuthOAuthFlows) candidate(f *httpAuthOAuthFlow, prof wshttpauth.Slot) (wshttpauth.Slot, wshttpauth.Material, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := f.slotLocked(prof)
	if err != nil {
		return wshttpauth.Slot{}, wshttpauth.Material{}, err
	}
	if f.access.IsZero() {
		return wshttpauth.Slot{}, wshttpauth.Material{}, httpAuthFail(http.StatusConflict, "flow_not_authorized")
	}
	mat := wshttpauth.Material{AccessToken: f.access, RefreshToken: f.refresh, ClientSecret: f.clientSecret}
	return c, mat, nil
}

// settle ends a Save: a saved flow drops its grant; a refused save returns
// the flow to authorized (keeping its unspent code or exchanged token) so the
// owner can fix the name and retry; an exchange failure or close ends it.
func (m *httpAuthOAuthFlows) settle(f *httpAuthOAuthFlow, saved, retry bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.status != httpAuthOAuthSaving {
		return
	}
	switch {
	case saved:
		m.finishLocked(f, httpAuthOAuthSaved, "")
	case retry && !m.closed && !(f.access.IsZero() && f.code.IsZero()) && m.clock().Before(f.expires):
		f.status = httpAuthOAuthAuthorized
	default:
		m.finishLocked(f, httpAuthOAuthFailed, "save_failed")
	}
}

// httpAuthOAuthSave is the Save branch for an interactive sign-in: the owner's
// nonce (minted for the flow's slot) and the flow's claimed grant produce one
// slot write. No secret comes from the request body.
func (d *Daemon) httpAuthOAuthSave(ctx context.Context, writer httpAuthWriter, intent httpAuthNonceIntent, body httpAuthSaveBody) (wshttpauth.Slot, error) {
	a, err := d.httpAuthService()
	if err != nil {
		return wshttpauth.Slot{}, err
	}
	m := &d.httpAuthOAuth
	f, err := m.claim(body.OAuthFlowID, intent)
	if err != nil {
		return wshttpauth.Slot{}, err
	}
	prof := body.Profile
	if f.provider == httpAuthOAuthGeneric {
		// A generic flow's fixed fields are checked before its code is spent
		// and its client secret sent.
		err := httpAuthOAuthGenericSlot(a, f)
		if err == nil {
			err = m.checkProfile(f, prof)
		}
		if err != nil {
			m.settle(f, false, true)
			return wshttpauth.Slot{}, err
		}
	}
	if err := m.exchangeCode(ctx, a, f); err != nil {
		m.settle(f, false, false)
		return wshttpauth.Slot{}, err
	}
	if prof.Name == "" && f.slotID != "" {
		if old, _, _, err := a.ownerLookup(f.slotID); err == nil {
			prof.Name = old.Name
		}
	}
	cand, mat, err := m.candidate(f, prof)
	if err != nil {
		m.settle(f, false, true)
		return wshttpauth.Slot{}, err
	}
	saved, err := writer.SaveIfGeneration(cand, mat, intent.Generation)
	m.settle(f, err == nil, true)
	return saved, err
}

// httpAuthOAuthConfig is the owner UI's capability read: whether github.com
// device sign-in is available (and the fixed reason when not), the callback
// URL to register with a GitLab application, and the scope lists.
func (d *Daemon) httpAuthOAuthConfig() (any, error) {
	if _, err := d.httpAuthService(); err != nil {
		return nil, err
	}
	out := map[string]any{
		"github_com_device": d.httpAuthOAuth.builtinClientID() != "",
		"callback_url":      d.httpAuthOAuthCallbackURL(),
		"scopes":            httpAuthOAuthScopes,
		"default_scopes": map[string][]string{
			wshttpauth.ForgeGitHub: httpAuthOAuthScopes[wshttpauth.ForgeGitHub][:2],
			wshttpauth.ForgeGitLab: httpAuthOAuthScopes[wshttpauth.ForgeGitLab][:2],
		},
	}
	if d.httpAuthOAuth.builtinClientID() == "" {
		out["github_com_device_reason"] = "github_oauth_app_unconfigured"
	}
	return out, nil
}

// httpAuthOAuthCallbackURL is the fixed loopback redirect URI on the daemon's
// own port (RFC 8252 loopback literal), registered once in the forge app.
func (d *Daemon) httpAuthOAuthCallbackURL() string {
	return "http://127.0.0.1:" + strconv.Itoa(d.httpAuth.selfPort) + httpAuthOAuthCallbackPath
}

// httpAuthOAuthStart is the start route of one interactive method: the device
// flow for GitHub, else PKCE for GitLab or a generic provider.
func (d *Daemon) httpAuthOAuthStart(forge string) func(http.ResponseWriter, *http.Request) (any, error) {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		var body httpAuthOAuthStartBody
		var generic *httpAuthOAuthGenericBody
		var err error
		if forge == wshttpauth.ForgeGitLab {
			body, generic, err = decodeHTTPAuthPKCEStart(w, r)
		} else {
			err = decodeHTTPAuthBody(w, r, &body)
		}
		if err != nil {
			return nil, err
		}
		nonce, slotID := body.Nonce, body.SlotID
		if generic != nil {
			nonce, slotID = generic.Nonce, generic.SlotID
		}
		a, err := d.httpAuthService()
		if err != nil {
			return nil, err
		}
		intent, err := d.consumeHTTPAuthNonce(nonce, "", slotID)
		if err != nil {
			return nil, err
		}
		var f *httpAuthOAuthFlow
		if generic != nil {
			f, err = httpAuthOAuthGenericPlan(a, generic, intent)
		} else {
			f, err = d.httpAuthOAuthPlan(a, forge, body, intent)
		}
		if err != nil {
			return nil, err
		}
		if forge == wshttpauth.ForgeGitHub {
			return d.httpAuthOAuth.startDevice(r.Context(), a, f)
		}
		return d.httpAuthOAuth.startPKCE(f, d.httpAuthOAuthCallbackURL())
	}
}

type httpAuthOAuthFlowBody struct {
	FlowID string `json:"flow_id"`
}

func (d *Daemon) httpAuthOAuthCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthOAuthFlowBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	v, ok := d.httpAuthOAuth.cancelFlow(body.FlowID)
	if !ok {
		return nil, httpAuthFail(http.StatusNotFound, "flow_not_found")
	}
	return v, nil
}

// httpAuthOAuthGet serves the flow status read and the PKCE authorize
// redirect (a same-site navigation from the owner's click). It reports
// whether sub named one of them.
func (d *Daemon) httpAuthOAuthGet(w http.ResponseWriter, r *http.Request, sub string) bool {
	id, isFlow := strings.CutPrefix(sub, "oauth/flows/")
	authID, isAuth := strings.CutPrefix(sub, "oauth/authorize/")
	if !isFlow && !isAuth {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return true
	}
	if isFlow {
		v, ok := d.httpAuthOAuth.viewOf(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "flow_not_found"})
			return true
		}
		writeJSON(w, http.StatusOK, v)
		return true
	}
	target, ok := d.httpAuthOAuth.authorizeURLOf(authID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "flow_not_found"})
		return true
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target, http.StatusSeeOther)
	return true
}

// httpAuthOAuthCallbackScript drops the query (code and state) from the
// tab's current history entry; the page's CSP admits only this script by
// hash.
const httpAuthOAuthCallbackScript = `history.replaceState(null,"",location.pathname)`

// httpAuthOAuthCallbackPage is the callback's only response body: fixed,
// escaped translations with no request data, so the code and state are never
// reflected. lang is a table code from requestLang, never a raw header or
// cookie value; text is one of the callback's own translations.
func httpAuthOAuthCallbackPage(lang, text string) string {
	return `<!doctype html><html lang="` + html.EscapeString(lang) + `"><meta charset="utf-8"><title>` +
		html.EscapeString(wsi18n.T(lang, "http_auth.callback.title")) + `</title>` +
		`<script>` + httpAuthOAuthCallbackScript + `</script>` +
		`<p>` + html.EscapeString(text) + `</p><p>` +
		html.EscapeString(wsi18n.T(lang, "http_auth.callback.close")) + `</p>`
}

var httpAuthOAuthCallbackCSP = func() string {
	sum := sha256.Sum256([]byte(httpAuthOAuthCallbackScript))
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}()

// httpAuthOAuthCallback answers the forge's redirect after the owner signs
// in. It is exempt from the dashboard cookie (a cross-site navigation never
// carries the SameSite=Strict cookie) and so does nothing but match a
// pending flow's single-use state and record its code in memory; the code
// exchange and the slot write wait for the owner's nonce-bound Save. Only
// GET consumes a state (a HEAD probe never does), and nothing here logs the
// request URL.
func (d *Daemon) httpAuthOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	q := r.URL.Query()
	matched := d.httpAuth != nil && d.httpAuthOAuth.callback(q.Get("state"), q.Get("code"), q.Get("error"))
	lang, _ := requestLang(r)
	status, text := http.StatusOK, wsi18n.T(lang, "http_auth.callback.received")
	if !matched {
		status, text = http.StatusNotFound, wsi18n.T(lang, "http_auth.callback.inactive")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", httpAuthOAuthCallbackCSP)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, httpAuthOAuthCallbackPage(lang, text))
}
