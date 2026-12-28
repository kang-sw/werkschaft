package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

const (
	// httpAuthTokenTimeout bounds one token endpoint exchange.
	httpAuthTokenTimeout = 30 * time.Second
	// httpAuthTokenSkew refreshes a token this long before it expires (at
	// most half its lifetime).
	httpAuthTokenSkew = 60 * time.Second
	// httpAuthDefaultTokenLife is assumed for a machine token without
	// expires_in; httpAuthMaxTokenLife caps any reported lifetime.
	httpAuthDefaultTokenLife = 5 * time.Minute
	httpAuthMaxTokenLife     = 24 * time.Hour
	// httpAuthMaxTokenEntries bounds the machine token cache.
	httpAuthMaxTokenEntries = 256
	httpAuthMaxTokenBody    = 64 << 10
	httpAuthMaxTokenBytes   = 16 << 10
	// httpAuthFlightRetries bounds how often a waiter retries after the
	// fetching caller's own context ended its exchange.
	httpAuthFlightRetries = 3
)

// httpAuthTokens is the in-memory machine token cache (never persisted) and
// the single-flight table shared by machine fetches and interactive refreshes.
type httpAuthTokens struct {
	mu      sync.Mutex
	cache   map[string]httpAuthToken // slot ID → token for one generation
	flights map[httpAuthFlightKey]*httpAuthFlight
}

type httpAuthToken struct {
	gen       uint64
	token     wscred.Secret
	refreshAt time.Time
}

type httpAuthFlightKey struct {
	refresh bool
	id      string
	gen     uint64
}

type httpAuthFlight struct {
	done chan struct{}
	// Set before done closes.
	token wscred.Secret
	gen   uint64
	err   error
	// leaderCanceled marks an exchange ended by the fetching caller's own
	// context; waiters with live contexts retry instead of failing.
	leaderCanceled bool
}

// fresh reports a cached machine token usable at now for gen.
func (c *httpAuthTokens) cached(id string, gen uint64, now time.Time) (wscred.Secret, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[id]
	if !ok || e.gen != gen || !now.Before(e.refreshAt) {
		return wscred.Secret{}, false
	}
	return e.token, true
}

func (c *httpAuthTokens) store(id string, gen uint64, token wscred.Secret, refreshAt time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil {
		c.cache = map[string]httpAuthToken{}
	}
	if _, ok := c.cache[id]; !ok && len(c.cache) >= httpAuthMaxTokenEntries {
		for victim := range c.cache { // evict one arbitrary entry: O(1)
			delete(c.cache, victim)
			break
		}
	}
	c.cache[id] = httpAuthToken{gen: gen, token: token, refreshAt: refreshAt}
}

// do runs fetch once per key across concurrent callers. The caller that
// starts the flight runs it inline under its own context; the rest wait for
// its result or their own context.
func (c *httpAuthTokens) do(ctx context.Context, key httpAuthFlightKey, fetch func(context.Context) (wscred.Secret, uint64, error)) (wscred.Secret, uint64, error) {
	for attempt := 0; ; attempt++ {
		c.mu.Lock()
		if c.flights == nil {
			c.flights = map[httpAuthFlightKey]*httpAuthFlight{}
		}
		f := c.flights[key]
		if f == nil {
			f = &httpAuthFlight{done: make(chan struct{})}
			c.flights[key] = f
			c.mu.Unlock()
			f.token, f.gen, f.err = fetch(ctx)
			f.leaderCanceled = f.err != nil && ctx.Err() != nil
			c.mu.Lock()
			delete(c.flights, key)
			c.mu.Unlock()
			close(f.done)
			return f.token, f.gen, f.err
		}
		c.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return wscred.Secret{}, 0, curlContextError(ctx)
		}
		if f.leaderCanceled && ctx.Err() == nil && attempt < httpAuthFlightRetries {
			continue
		}
		return f.token, f.gen, f.err
	}
}

// tokenRefreshAt is when a token issued at now with lifetime life should be
// replaced: httpAuthTokenSkew early, at most half its lifetime.
func tokenRefreshAt(now time.Time, life time.Duration) time.Time {
	skew := httpAuthTokenSkew
	if life/2 < skew {
		skew = life / 2
	}
	return now.Add(life - skew)
}

// clientCredentialsToken returns a cached or freshly fetched machine token
// for the pinned slot generation.
func (a *HTTPAuth) clientCredentialsToken(ctx context.Context, t *httpAuthTarget, slot wshttpauth.Slot, m wshttpauth.Material, gen uint64) (string, error) {
	if tok, ok := a.tokens.cached(slot.ID, gen, a.now()); ok {
		return tok.Reveal(), nil
	}
	tok, _, err := a.tokens.do(ctx, httpAuthFlightKey{id: slot.ID, gen: gen}, func(ctx context.Context) (wscred.Secret, uint64, error) {
		// A concurrent flight may have finished between the miss and here.
		if tok, ok := a.tokens.cached(slot.ID, gen, a.now()); ok {
			return tok, gen, nil
		}
		form := url.Values{"grant_type": {"client_credentials"}}
		if len(slot.Scopes) > 0 {
			form.Set("scope", strings.Join(slot.Scopes, " "))
		}
		resp, err := a.tokenExchange(ctx, t, slot, form, m.ClientSecret)
		if err != nil {
			return wscred.Secret{}, 0, err
		}
		life := resp.life
		if life <= 0 {
			life = httpAuthDefaultTokenLife
		}
		token := wscred.NewSecret(resp.access)
		a.tokens.store(slot.ID, gen, token, tokenRefreshAt(a.now(), life))
		return token, gen, nil
	})
	if err != nil {
		return "", err
	}
	return tok.Reveal(), nil
}

// interactiveToken returns an oauth2_device / oauth2_pkce access token,
// refreshing it near expiry. A refresh writes back through Store.Rotate
// (compare-and-swap on the pinned generation) and re-pins this request to
// the generation it produced; losing the swap adopts the winner's token only
// when the slot binding is unchanged and that token is fresh.
func (a *HTTPAuth) interactiveToken(ctx context.Context, t *httpAuthTarget, slot wshttpauth.Slot, m wshttpauth.Material, gen uint64) (string, error) {
	now := a.now()
	if slot.ExpiresAt.IsZero() || now.Add(httpAuthTokenSkew).Before(slot.ExpiresAt) {
		return m.AccessToken.Reveal(), nil
	}
	if m.RefreshToken.IsZero() || slot.TokenEndpoint == "" || slot.ClientID == "" {
		return "", fmt.Errorf("HTTP auth slot %s token expired; sign in again in Settings", httpAuthLabel(slot))
	}
	// adopt takes a newer generation's token written by another refresh,
	// only while the binding is unchanged and that token is fresh.
	adopt := func() (wscred.Secret, uint64, error) {
		cur, cm, g, lerr := a.store.Lookup(slot.ID)
		if lerr != nil || g <= gen || !httpAuthSameBinding(cur, slot) || cm.AccessToken.IsZero() ||
			(!cur.ExpiresAt.IsZero() && !a.now().Add(httpAuthTokenSkew).Before(cur.ExpiresAt)) {
			return wscred.Secret{}, 0, errHTTPAuthChanged
		}
		return cm.AccessToken, g, nil
	}
	tok, newGen, err := a.tokens.do(ctx, httpAuthFlightKey{refresh: true, id: slot.ID, gen: gen}, func(ctx context.Context) (wscred.Secret, uint64, error) {
		// A flight for gen may have finished between our read and here.
		if _, _, g, lerr := a.store.Lookup(slot.ID); lerr == nil && g != gen {
			return adopt()
		}
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {m.RefreshToken.Reveal()}}
		if m.ClientSecret.IsZero() {
			form.Set("client_id", slot.ClientID)
		}
		resp, err := a.tokenExchange(ctx, t, slot, form, m.ClientSecret)
		if err != nil {
			return wscred.Secret{}, 0, err
		}
		var expires time.Time
		if resp.life > 0 {
			expires = a.now().Add(resp.life)
		}
		access, refresh := wscred.NewSecret(resp.access), wscred.NewSecret(resp.refresh)
		switch err := a.store.Rotate(slot.ID, gen, access, refresh, expires); {
		case err == nil:
			cur, cm, g, lerr := a.store.Lookup(slot.ID)
			if lerr != nil || !httpAuthSameBinding(cur, slot) || cm.AccessToken.Reveal() != resp.access {
				return wscred.Secret{}, 0, errHTTPAuthChanged
			}
			return access, g, nil
		case errors.Is(err, wshttpauth.ErrStale):
			return adopt()
		default:
			return wscred.Secret{}, 0, fmt.Errorf("HTTP auth slot %s refreshed token could not be stored", httpAuthLabel(slot))
		}
	})
	if err != nil {
		return "", err
	}
	if !t.gen.CompareAndSwap(gen, newGen) && t.gen.Load() != newGen {
		return "", errHTTPAuthChanged
	}
	return tok.Reveal(), nil
}

type httpAuthTokenResponse struct {
	access, refresh string
	life            time.Duration
}

// tokenExchange POSTs form to the slot's token endpoint through the guarded
// curl network: the endpoint's scheme follows the slot's plaintext opt-in,
// destination checks run even on a substituted transport, the client never
// follows a redirect, the pin is re-checked at dispatch and every dial, and
// the exchange is time-bounded. Errors are fixed text.
func (a *HTTPAuth) tokenExchange(ctx context.Context, t *httpAuthTarget, slot wshttpauth.Slot, form url.Values, clientSecret wscred.Secret) (httpAuthTokenResponse, error) {
	fail := func(reason string) (httpAuthTokenResponse, error) {
		return httpAuthTokenResponse{}, fmt.Errorf("HTTP auth slot %s token request %s", httpAuthLabel(slot), reason)
	}
	ctx, cancel := context.WithTimeout(ctx, httpAuthTokenTimeout)
	defer cancel()
	endpoint, err := url.Parse(slot.TokenEndpoint)
	if err != nil || curlValidateURL(endpoint) != nil || endpoint.RawQuery != "" ||
		!(endpoint.Scheme == "https" || (endpoint.Scheme == "http" && slot.AllowHTTPPlaintext)) {
		return fail("has an invalid token endpoint")
	}
	// A refresh's result is written back by a compare-and-swap Rotate, so a
	// concurrent rotation (a newer generation with the same binding) may
	// land during it; every other change still fails the exchange.
	authorize := t.authorize
	if slot.Method == wshttpauth.Device || slot.Method == wshttpauth.PKCE {
		authorize = func() error { return t.check(true) }
	}
	if err := authorize(); err != nil {
		return httpAuthTokenResponse{}, err
	}
	network := t.Network(a.network)
	if _, _, err := network.resolve(ctx, endpoint.Hostname(), curlURLPort(endpoint), a.selfPort); err != nil {
		if ctx.Err() != nil {
			return httpAuthTokenResponse{}, curlContextError(ctx)
		}
		return fail("failed destination validation")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return fail("cannot be created")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	setHTTPAuthClientBasic(req, slot.ClientID, clientSecret)
	var received atomic.Int64
	client, transport := network.client(a.selfPort, CurlSession{Authorize: authorize}, true, &received)
	defer transport.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return httpAuthTokenResponse{}, curlContextError(ctx)
		}
		return fail("failed destination, redirect, authorization, or transport validation")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail("was refused with HTTP " + strconv.Itoa(resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, httpAuthMaxTokenBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return httpAuthTokenResponse{}, curlContextError(ctx)
		}
		return fail("response could not be read")
	}
	if len(raw) > httpAuthMaxTokenBody {
		return fail("response is too large")
	}
	var body struct {
		AccessToken  string          `json:"access_token"`
		TokenType    string          `json:"token_type"`
		ExpiresIn    json.RawMessage `json:"expires_in"`
		RefreshToken string          `json:"refresh_token"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return fail("response is not a JSON token")
	}
	clear(raw)
	if !httpAuthTokenText(body.AccessToken) || (body.RefreshToken != "" && !httpAuthTokenText(body.RefreshToken)) {
		return fail("response has no usable token")
	}
	if body.TokenType != "" && !strings.EqualFold(body.TokenType, "bearer") {
		return fail("response is not a bearer token")
	}
	life, ok := httpAuthExpiresIn(body.ExpiresIn)
	if !ok {
		return fail("response has an invalid expires_in")
	}
	if err := authorize(); err != nil {
		return httpAuthTokenResponse{}, err
	}
	return httpAuthTokenResponse{access: body.AccessToken, refresh: body.RefreshToken, life: life}, nil
}

// setHTTPAuthClientBasic authenticates a token request as a confidential
// client (client_secret_basic); without a secret it leaves req unchanged.
func setHTTPAuthClientBasic(req *http.Request, clientID string, secret wscred.Secret) {
	if secret.IsZero() {
		return
	}
	// RFC 6749 §2.3.1: form-encode both parts of the Basic credential.
	req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret.Reveal()))
}

func httpAuthTokenText(s string) bool {
	if s == "" || len(s) > httpAuthMaxTokenBytes || !utf8.ValidString(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

// httpAuthExpiresIn reads a seconds count (a JSON number or numeric string);
// absent is zero. It is capped at httpAuthMaxTokenLife.
func httpAuthExpiresIn(raw json.RawMessage) (time.Duration, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return 0, true
	}
	text = strings.Trim(text, `"`)
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || n < 0 || n != n {
		return 0, false
	}
	life := time.Duration(n * float64(time.Second))
	if n > httpAuthMaxTokenLife.Seconds() {
		life = httpAuthMaxTokenLife
	}
	return life, true
}
