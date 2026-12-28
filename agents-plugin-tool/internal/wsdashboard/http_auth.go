package wsdashboard

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// HTTPAuth is the daemon's one HTTP auth service: the sealed per-target slot
// store, the account OpenRouter key that linked slots send, the in-memory
// OAuth token cache, and the resolvers that pick a slot for a request. ws/curl
// reaches it through the session resolver (resolveSession); trusted daemon
// extensions use Resolve and RoundTripper (http_auth_consumer.go). Raw secrets
// never leave this file's credential values and the guarded transport.
type HTTPAuth struct {
	store    httpAuthStore
	source   wscred.Source
	selfPort int
	network  curlNetwork
	now      func() time.Time
	tokens   httpAuthTokens
	// delegation holds the owner's per-slot setting (http_auth_delegation.go).
	delegation httpAuthDelegation
}

// httpAuthStore is the subset of *wshttpauth.Store the service reads; tests
// substitute an in-memory store with the same generation semantics.
type httpAuthStore interface {
	List() ([]wshttpauth.Slot, error)
	Lookup(id string) (wshttpauth.Slot, wshttpauth.Material, uint64, error)
	Grantable(id string) bool
	Rotate(id string, generation uint64, access, refresh wscred.Secret, expires time.Time) error
}

// curlSlotRunner is the agent runner's optional session-grant seam
// (wsagent.Runner): the store's delete purges grants through it, and new
// grants are validated against the store.
type curlSlotRunner interface {
	SetCurlSlotValidator(func(string) bool)
	PurgeCurlSlot(string) error
}

func newHTTPAuth(store httpAuthStore, source wscred.Source, selfPort int, network curlNetwork, now func() time.Time) *HTTPAuth {
	if now == nil {
		now = time.Now
	}
	return &HTTPAuth{store: store, source: source, selfPort: selfPort, network: network, now: now}
}

// newDaemonHTTPAuth builds the daemon's service over dir/auth (the
// directory holding credentials.json and the shared keyring) and binds the
// runner's grant purge and validator when agents provides them. A blank dir
// (a test daemon) yields nil, so nothing resolves against the process cwd.
func newDaemonHTTPAuth(dir string, port int, source wscred.Source, agents any) *HTTPAuth {
	if dir == "" || port < 1 || port > 65535 {
		return nil
	}
	runner, _ := agents.(curlSlotRunner)
	var purge func(string) error
	if runner != nil {
		purge = runner.PurgeCurlSlot
	}
	store := wshttpauth.New(filepath.Join(dir, "auth"), port, purge)
	a := newHTTPAuth(store, source, port, defaultCurlNetwork(), nil)
	if runner != nil {
		runner.SetCurlSlotValidator(a.explicitGrantable)
	}
	return a
}

// HTTPAuth returns the daemon's HTTP auth service, nil before startup or in
// a daemon without a state directory.
func (d *Daemon) HTTPAuth() *HTTPAuth { return d.httpAuth }

// explicitGrantable is the runner's grant validator: only a present
// explicit-grant slot that is not being deleted may be newly granted.
// Default-shared slots need no grant.
func (a *HTTPAuth) explicitGrantable(id string) bool {
	if a == nil || a.store == nil {
		return false
	}
	slot, _, _, err := a.store.Lookup(id)
	if err != nil || slot.Visibility != wshttpauth.ExplicitGrant {
		return false
	}
	return a.store.Grantable(id)
}

var (
	errHTTPAuthUnavailable = errors.New("HTTP auth store is unavailable or cannot be read; check Settings HTTP auth")
	errHTTPAuthChanged     = errors.New("HTTP auth slot changed or was removed during the request; retry")
	errHTTPAuthUnsafePath  = errors.New("HTTP auth managed hosts refuse paths with dot segments, empty segments, or encoded separators")
	errHTTPAuthDowngrade   = errors.New("HTTP auth managed hosts require https unless the slot opts in to plaintext http")
	// errHTTPAuthLeadOnly names no slot, so a refused session learns nothing
	// about which slots exist or match.
	errHTTPAuthLeadOnly = errors.New("stored HTTP auth credentials are available only to a top-level lead session; ask the lead to send this request")
	// errHTTPAuthRerouted ends an unmanaged request whose target a slot now governs.
	errHTTPAuthRerouted = errors.New("HTTP target became governed by an HTTP auth slot during the request; it was not rerouted")
	// errHTTPAuthNoOpenRouter refuses the former built-in alias while nothing
	// is registered for it.
	errHTTPAuthNoOpenRouter = errors.New("the openrouter alias is no longer built in and no HTTP auth slot provides it, so nothing was sent; the user can add an OpenRouter slot in Settings HTTP Auth")
)

// httpAuthOpenRouterAlias was a built-in alias. While no slot has it as its
// alias or target host, a request for it is refused instead of being sent to
// whatever host the local network answers for that name.
const httpAuthOpenRouterAlias = "openrouter"

// httpAuthLabel names a slot in errors: its name and immutable ID only.
func httpAuthLabel(s wshttpauth.Slot) string { return fmt.Sprintf("%q [%s]", s.Name, s.ID) }

func httpAuthLabels(slots []wshttpauth.Slot) string {
	names := make([]string, 0, len(slots))
	for _, s := range slots {
		names = append(names, httpAuthLabel(s))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// httpAuthLinkedScope refuses a request to the linked slots' host that is
// outside every one of them. All linked slots share one scheme and port.
func httpAuthLinkedScope(linked []wshttpauth.Slot) error {
	var scheme, port string
	scopes := make([]string, 0, len(linked))
	for _, s := range linked {
		target, err := url.Parse(s.TargetURL)
		if err != nil || target.Host == "" {
			return errHTTPAuthUnavailable
		}
		scheme, port = strings.ToUpper(target.Scheme), curlURLPort(target)
		path := target.EscapedPath()
		if path == "" {
			path = "/"
		}
		scopes = append(scopes, httpAuthLabel(s)+" at "+path)
	}
	sort.Strings(scopes)
	return fmt.Errorf("the host of a linked HTTP auth slot requires %s on port %s and a path inside the slot's own: %s", scheme, port, strings.Join(scopes, ", "))
}

// httpAuthSecretMissing names a stored slot that has nothing to send.
func httpAuthSecretMissing(s wshttpauth.Slot) error {
	return fmt.Errorf("HTTP auth slot %s has no stored secret; enter it again or delete the slot in Settings HTTP Auth", httpAuthLabel(s))
}

// httpAuthLinkedUnavailable is a linked slot's fail-closed error; it names
// the slot and where its key is configured, never the key.
func httpAuthLinkedUnavailable(s wshttpauth.Slot) error {
	return fmt.Errorf("managed HTTP provider credential for HTTP auth slot %s is unavailable; configure it in Settings Account", httpAuthLabel(s))
}

func httpAuthNotGranted(slots []wshttpauth.Slot) error {
	return fmt.Errorf("HTTP auth slot %s matches this target but is not granted to this session; grant it in Session Controls (curl access slots)", httpAuthLabels(slots))
}

// sessionUsable admits default-shared slots and the explicit-grant slots the
// live session grant reader reports.
func sessionUsable(granted func(string) bool) func(wshttpauth.Slot) bool {
	return func(s wshttpauth.Slot) bool {
		switch s.Visibility {
		case wshttpauth.DefaultShared:
			return true
		case wshttpauth.ExplicitGrant:
			return granted != nil && granted(s.ID)
		}
		return false
	}
}

func trustedUsable(wshttpauth.Slot) bool { return true }

func noneUsable(wshttpauth.Slot) bool { return false }

// resolveSession is the ws/curl resolver. It returns the (alias-canonical)
// request URL and the pinned slot, or a nil target when no slot governs u.
// Slot usability, the requested selector, and every later re-check read the
// session's live state; session.Authorize is re-run at every pin check. A
// session without live managed access is refused every slot, default-shared
// ones included, whatever its grants say, unless it can ask for an
// approval: then the pin stays unusable until one is consumed.
func (a *HTTPAuth) resolveSession(u *url.URL, requested string, session CurlSession) (*url.URL, *httpAuthTarget, error) {
	if !session.managedAllowed() {
		if session.RequestApproval != nil {
			return a.resolveApproval(u, requested, session)
		}
		if requested != "" {
			// Refused before any lookup: the reply cannot confirm the selector.
			return nil, nil, errHTTPAuthLeadOnly
		}
		out, err := a.resolveUnmanaged(u, errHTTPAuthLeadOnly)
		return out, nil, err
	}
	out, t, err := a.resolve(u, requested, sessionUsable(session.Granted))
	if t != nil {
		t.live, t.granted, t.managed, t.session = session.Authorize, session.Granted, session.managedAllowed, true
		if t.live == nil {
			return nil, nil, errors.New("HTTP session authorization is unavailable")
		}
	}
	return out, t, err
}

// resolveUnmanaged returns u only while no slot governs it. Refusals that
// could describe a slot collapse into refusal.
func (a *HTTPAuth) resolveUnmanaged(u *url.URL, refusal error) (*url.URL, error) {
	out, t, err := a.resolve(u, "", noneUsable)
	switch {
	case err == nil && t == nil:
		return out, nil
	case errors.Is(err, errHTTPAuthUnavailable), errors.Is(err, errCurlTarget), errors.Is(err, errHTTPAuthNoOpenRouter),
		errors.Is(err, errHTTPAuthUnsafePath), errors.Is(err, errHTTPAuthDowngrade):
		return nil, err
	}
	return nil, refusal
}

// resolve picks the slot governing u. Rules, all failing closed:
//   - an alias host names its slot; it keeps the slot's scheme and port;
//   - the openrouter alias is refused while no slot provides it;
//   - on a managed host an unsafe path or an http downgrade is refused,
//     never sent unauthenticated;
//   - requested (an ID or name) must select exactly one matching slot;
//   - otherwise exactly one usable matching slot is used; several usable
//     ones are ambiguous and need requested; only unusable ones are refused
//     naming them.
func (a *HTTPAuth) resolve(u *url.URL, requested string, usable func(wshttpauth.Slot) bool) (*url.URL, *httpAuthTarget, error) {
	if a == nil || a.store == nil {
		return nil, nil, errHTTPAuthUnavailable
	}
	if u == nil || curlValidateURL(u) != nil {
		return nil, nil, errCurlTarget
	}
	slots, err := a.store.List()
	if err != nil {
		return nil, nil, errHTTPAuthUnavailable
	}
	out := *u
	var alias *wshttpauth.Slot
	host := strings.ToLower(u.Hostname())
	for i := range slots {
		if slots[i].Alias != "" && slots[i].Alias == host {
			alias = &slots[i]
			break
		}
	}
	if alias != nil {
		target, perr := url.Parse(alias.TargetURL)
		if perr != nil || target.Host == "" {
			return nil, nil, errHTTPAuthUnavailable
		}
		if !strings.EqualFold(u.Scheme, target.Scheme) || (u.Port() != "" && u.Port() != curlURLPort(target)) {
			return nil, nil, fmt.Errorf("HTTP auth alias of slot %s requires %s on the slot's own port", httpAuthLabel(*alias), target.Scheme)
		}
		out.Scheme, out.Host = target.Scheme, target.Host
	}
	var matched, linked []wshttpauth.Slot
	managedHost, httpsHost := false, false
	for _, s := range slots {
		if wshttpauth.SameHost(s, &out) {
			managedHost = true
			httpsHost = httpsHost || strings.HasPrefix(s.TargetURL, "https:")
			if s.Linked {
				linked = append(linked, s)
			}
		}
		if wshttpauth.Matches(s, &out) {
			matched = append(matched, s)
		}
	}
	if host == httpAuthOpenRouterAlias && alias == nil && !managedHost {
		return nil, nil, errHTTPAuthNoOpenRouter
	}
	if managedHost && !wshttpauth.SafeRequestPath(&out) {
		return nil, nil, errHTTPAuthUnsafePath
	}
	if managedHost && len(matched) == 0 && httpsHost && !strings.EqualFold(out.Scheme, "https") {
		return nil, nil, errHTTPAuthDowngrade
	}
	if len(linked) != 0 && len(matched) == 0 {
		// A linked slot's host is reachable only inside a slot's scope, never
		// as an unauthenticated pass-through.
		return nil, nil, httpAuthLinkedScope(linked)
	}
	if alias != nil {
		if requested != "" && requested != alias.ID && requested != alias.Name {
			return nil, nil, errors.New("HTTP auth slot selector does not name the alias's slot")
		}
		kept := matched[:0]
		for _, s := range matched {
			if s.ID == alias.ID {
				kept = append(kept, s)
			}
		}
		if len(kept) == 0 {
			return nil, nil, fmt.Errorf("HTTP auth alias path is outside slot %s's target scope", httpAuthLabel(*alias))
		}
		matched = kept
	}
	var pick wshttpauth.Slot
	switch {
	case requested != "":
		var sel []wshttpauth.Slot
		for _, s := range matched {
			if s.ID == requested || s.Name == requested {
				sel = append(sel, s)
			}
		}
		if len(sel) != 1 {
			if len(matched) == 0 {
				return nil, nil, errors.New("the requested HTTP auth slot does not match this target, and no slot does")
			}
			if len(sel) == 0 {
				return nil, nil, fmt.Errorf("the requested HTTP auth slot does not match this target; matching slots: %s", httpAuthLabels(matched))
			}
			return nil, nil, fmt.Errorf("HTTP auth slot selector is ambiguous; use a slot ID: %s", httpAuthLabels(sel))
		}
		if !usable(sel[0]) {
			return nil, nil, httpAuthNotGranted(sel)
		}
		pick = sel[0]
	case len(matched) == 0:
		return &out, nil, nil
	default:
		var ok []wshttpauth.Slot
		for _, s := range matched {
			if usable(s) {
				ok = append(ok, s)
			}
		}
		switch len(ok) {
		case 0:
			return nil, nil, httpAuthNotGranted(matched)
		case 1:
			pick = ok[0]
		default:
			return nil, nil, fmt.Errorf("several HTTP auth slots match this target; pass slot with one of: %s", httpAuthLabels(ok))
		}
	}
	t, err := a.pin(pick)
	if err != nil {
		return nil, nil, err
	}
	return &out, t, nil
}

// pin binds the selected slot's ID, generation, and visibility. A slot
// edited between List and Lookup is refused rather than re-resolved, and a
// slot without its secret is refused by name.
func (a *HTTPAuth) pin(listed wshttpauth.Slot) (*httpAuthTarget, error) {
	t := &httpAuthTarget{a: a, slot: listed}
	slot, _, gen, err := a.store.Lookup(listed.ID)
	if errors.Is(err, wshttpauth.ErrNoSecret) {
		return nil, httpAuthSecretMissing(slot)
	}
	if err != nil || gen == 0 || !httpAuthSameBinding(slot, listed) {
		return nil, errHTTPAuthChanged
	}
	t.slot = slot
	t.gen.Store(gen)
	return t, nil
}

// httpAuthSameBinding compares what decides where and how a secret is sent
// and who may use it.
func httpAuthSameBinding(a, b wshttpauth.Slot) bool {
	return a.ID == b.ID && a.Linked == b.Linked && a.TargetURL == b.TargetURL && a.AllowHTTPPlaintext == b.AllowHTTPPlaintext &&
		a.Visibility == b.Visibility && a.Method == b.Method && a.Field == b.Field && a.Prefix == b.Prefix &&
		a.TokenEndpoint == b.TokenEndpoint && a.ClientID == b.ClientID
}

// httpAuthTarget is one request's pinned slot. Every authorize call re-reads
// the store and, for a session, live managed access, the session gate, and the
// grant list.
type httpAuthTarget struct {
	a    *HTTPAuth
	slot wshttpauth.Slot
	gen  atomic.Uint64 // advanced only by this request's own token refresh

	session bool
	live    func() error
	granted func(string) bool
	managed func() bool
	// approval replaces granted and managed for a session that had to ask.
	approval *httpAuthApproval
}

// Slot returns the pinned slot's metadata (no secret).
func (t *httpAuthTarget) Slot() wshttpauth.Slot {
	s := t.slot
	s.Scopes = append([]string(nil), s.Scopes...)
	return s
}

// authorize is the pin check run before credential access, the token fetch,
// every dial, and every round trip.
func (t *httpAuthTarget) authorize() error { return t.check(false) }

// check is authorize; advanced admits a newer generation with the same
// binding (only before a rotatable token is read, see Credential).
func (t *httpAuthTarget) check(advanced bool) error {
	if t.approval != nil {
		return t.checkApproved(advanced)
	}
	if t.session {
		if t.managed == nil || !t.managed() {
			return errHTTPAuthLeadOnly
		}
		if t.live == nil || t.live() != nil {
			return errors.New("HTTP access is no longer authorized")
		}
	}
	slot, err := t.checkStored(advanced)
	if err != nil {
		return err
	}
	if t.session && !sessionUsable(t.granted)(slot) {
		return httpAuthNotGranted([]wshttpauth.Slot{slot})
	}
	return nil
}

// checkStored compares the pin with the stored slot, which it returns.
func (t *httpAuthTarget) checkStored(advanced bool) (wshttpauth.Slot, error) {
	if !t.a.store.Grantable(t.slot.ID) {
		return wshttpauth.Slot{}, errHTTPAuthChanged
	}
	slot, _, gen, err := t.a.store.Lookup(t.slot.ID)
	pinned := t.gen.Load()
	if err != nil || !httpAuthSameBinding(slot, t.slot) || gen < pinned || (gen != pinned && !advanced) {
		return wshttpauth.Slot{}, errHTTPAuthChanged
	}
	return slot, nil
}

// CheckCaller refuses a caller header (any casing) or query parameter (any
// casing) at the slot's injection point. Run it before any credential or
// token access.
func (t *httpAuthTarget) CheckCaller(header http.Header, rawQuery string) error {
	name, query := wshttpauth.InjectionPoint(t.slot)
	if name != "" {
		for key := range header {
			if strings.EqualFold(key, name) {
				return fmt.Errorf("caller %s header is forbidden for HTTP auth slot %s", name, httpAuthLabel(t.slot))
			}
		}
	}
	if query != "" {
		values, err := url.ParseQuery(rawQuery)
		if err != nil {
			return fmt.Errorf("HTTP auth slot %s needs a well-formed query string", httpAuthLabel(t.slot))
		}
		for key := range values {
			if strings.EqualFold(key, query) {
				return fmt.Errorf("caller %s query parameter is forbidden for HTTP auth slot %s", query, httpAuthLabel(t.slot))
			}
		}
	}
	return nil
}

// Network returns base adjusted for this slot's sends: a plaintext http
// destination never goes through a proxy (the guarded direct dial still
// refuses the daemon's own port), and localhost names resolve only to
// loopback addresses at every resolve and dial (the base resolver accepts
// whatever a name lookup answers), so a managed localhost credential cannot
// be steered to a non-loopback host by DNS.
func (t *httpAuthTarget) Network(base curlNetwork) curlNetwork {
	proxy := base.proxy
	base.proxy = func(req *http.Request) (*url.URL, error) {
		if !strings.EqualFold(req.URL.Scheme, "https") || proxy == nil {
			return nil, nil
		}
		return proxy(req)
	}
	lookup := base.lookup
	base.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if lookup == nil {
			return nil, errors.New("HTTP destination cannot be resolved")
		}
		ips, err := lookup(ctx, host)
		if err != nil || !httpAuthLocalName(host) {
			return ips, err
		}
		var pinned []netip.Addr
		for _, ip := range ips {
			if ip.IsValid() && ip.WithZone("").Unmap().IsLoopback() {
				pinned = append(pinned, ip)
			}
		}
		if len(pinned) == 0 {
			return nil, errors.New("HTTP auth pins localhost to loopback addresses")
		}
		return pinned, nil
	}
	return base
}

// httpAuthLocalName reports localhost or a *.localhost name (RFC 6761).
func httpAuthLocalName(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

// httpAuthCredential is one request's injection. Its value and masks are
// for the internal send pipeline only; never format or return them.
type httpAuthCredential struct {
	header string
	query  string
	value  string
	masks  []string
}

// Apply writes the credential into req, replacing any header casing variant.
func (c httpAuthCredential) Apply(req *http.Request) {
	if c.header != "" {
		for key := range req.Header {
			if strings.EqualFold(key, c.header) {
				delete(req.Header, key)
			}
		}
		if req.Header == nil {
			req.Header = http.Header{}
		}
		req.Header.Set(c.header, c.value)
		return
	}
	if c.query != "" {
		pair := url.QueryEscape(c.query) + "=" + url.QueryEscape(c.value)
		if req.URL.RawQuery == "" {
			req.URL.RawQuery = pair
		} else {
			req.URL.RawQuery += "&" + pair
		}
	}
}

// Masks returns every form in which the secret could surface (raw, header
// value, Basic payload, query- and path-escaped).
func (c httpAuthCredential) Masks() []string { return append([]string(nil), c.masks...) }

func newHTTPAuthCredential(header, query, value string, secrets ...string) httpAuthCredential {
	seen := map[string]bool{}
	var masks []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			masks = append(masks, s)
		}
	}
	for _, s := range append([]string{value}, secrets...) {
		add(s)
		add(url.QueryEscape(s))
		add(url.PathEscape(s))
	}
	return httpAuthCredential{header: header, query: query, value: value, masks: masks}
}

// Credential re-checks the pin, then builds the injection: stored material,
// the account key of a linked slot, or an OAuth access token (fetched or
// refreshed under the same pin). Errors never carry secret material.
func (t *httpAuthTarget) Credential(ctx context.Context) (httpAuthCredential, error) {
	slot := t.slot
	rotatable := slot.Method == wshttpauth.Device || slot.Method == wshttpauth.PKCE
	if err := t.check(rotatable); err != nil {
		return httpAuthCredential{}, err
	}
	if slot.Linked {
		if t.a.source == nil {
			return httpAuthCredential{}, httpAuthLinkedUnavailable(slot)
		}
		cred, err := t.a.source.Credential(ctx, wscred.Request{Provider: wscred.ProviderOpenRouter, AgentSession: t.session})
		if err != nil || cred.Secret.IsZero() {
			if ctx.Err() != nil {
				return httpAuthCredential{}, curlContextError(ctx)
			}
			return httpAuthCredential{}, httpAuthLinkedUnavailable(slot)
		}
		secret := cred.Secret.Reveal()
		if !curlHeaderText(secret) {
			return httpAuthCredential{}, fmt.Errorf("managed HTTP provider credential for HTTP auth slot %s is invalid", httpAuthLabel(slot))
		}
		if err := t.authorize(); err != nil {
			return httpAuthCredential{}, err
		}
		return newHTTPAuthCredential("Authorization", "", "Bearer "+secret, secret), nil
	}
	cur, m, gen, err := t.a.store.Lookup(slot.ID)
	if err != nil || !httpAuthSameBinding(cur, slot) {
		return httpAuthCredential{}, errHTTPAuthChanged
	}
	if pinned := t.gen.Load(); gen != pinned {
		// Another request's refresh rotated the interactive token (Rotate
		// bumps the generation) while the destination, method, injection,
		// and visibility stayed bound: adopt the newer generation before
		// reading any secret. Every later check is strict again.
		if !rotatable || gen < pinned || !t.gen.CompareAndSwap(pinned, gen) {
			return httpAuthCredential{}, errHTTPAuthChanged
		}
	}
	var c httpAuthCredential
	switch slot.Method {
	case wshttpauth.Bearer:
		v := m.Value.Reveal()
		c = newHTTPAuthCredential("Authorization", "", "Bearer "+v, v)
	case wshttpauth.Header:
		v := m.Value.Reveal()
		c = newHTTPAuthCredential(http.CanonicalHeaderKey(slot.Field), "", slot.Prefix+v, v)
	case wshttpauth.Basic:
		user, pass := m.Username.Reveal(), m.Password.Reveal()
		payload := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		c = newHTTPAuthCredential("Authorization", "", "Basic "+payload, payload, pass, user+":"+pass)
	case wshttpauth.Query:
		v := m.Value.Reveal()
		c = newHTTPAuthCredential("", slot.Field, v)
	case wshttpauth.ClientCredentials:
		token, terr := t.a.clientCredentialsToken(ctx, t, cur, m, gen)
		if terr != nil {
			return httpAuthCredential{}, terr
		}
		c = newHTTPAuthCredential("Authorization", "", "Bearer "+token, token)
	case wshttpauth.Device, wshttpauth.PKCE:
		token, terr := t.a.interactiveToken(ctx, t, cur, m, gen)
		if terr != nil {
			return httpAuthCredential{}, terr
		}
		c = newHTTPAuthCredential("Authorization", "", "Bearer "+token, token)
	default:
		return httpAuthCredential{}, fmt.Errorf("HTTP auth slot %s has an unsupported method", httpAuthLabel(slot))
	}
	if c.header != "" && !curlHeaderText(c.value) {
		return httpAuthCredential{}, fmt.Errorf("HTTP auth slot %s credential is invalid", httpAuthLabel(slot))
	}
	if err := t.authorize(); err != nil {
		return httpAuthCredential{}, err
	}
	return c, nil
}

// managedDestination reports whether u's host is a stored slot's target host
// or alias, or the openrouter alias, for the unmanaged-redirect refusal. A
// store that cannot be read counts as managed (fail closed).
func (a *HTTPAuth) managedDestination(u *url.URL) bool {
	if a == nil || a.store == nil || u == nil {
		return true
	}
	slots, err := a.store.List()
	if err != nil {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if host == httpAuthOpenRouterAlias {
		return true
	}
	for _, s := range slots {
		if (s.Alias != "" && s.Alias == host) || wshttpauth.SameHost(s, u) {
			return true
		}
	}
	return false
}
