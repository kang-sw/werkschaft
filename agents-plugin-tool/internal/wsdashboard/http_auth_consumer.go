package wsdashboard

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Daemon-internal consumer API for trusted built-in extensions (Forge). It
// is independent of any session's curl access toggle or grant list: every
// stored slot is usable. Resolve returns slot metadata only. RoundTripper
// injects on a private clone of each request, hands back the caller's own
// request as resp.Request, and refuses to authenticate a redirect hop. The
// response it returns is a copy whose metadata never carries the credential:
// status line, header names and values are masked, trailers (which arrive
// only after the body's EOF) are dropped, and transport and body read errors
// quoting the credential are withheld.
//
// The response BODY is returned raw and unscanned: an upstream that echoes
// the credential echoes it to the caller. Only trusted in-daemon code may
// read it; never forward it to an MCP/LLM surface, log, or audit without
// redaction (ws/curl's own receive path does that).

var (
	// ErrHTTPAuthNoSlot is a target no stored slot governs.
	ErrHTTPAuthNoSlot = errors.New("no HTTP auth slot matches this target")
	// ErrHTTPAuthRedirect refuses a redirect hop; managed requests return
	// 3xx responses to the caller instead (use HTTPAuth.Client or
	// http.ErrUseLastResponse).
	ErrHTTPAuthRedirect = errors.New("HTTP auth requests never follow redirects; handle the 3xx response")
	errHTTPAuthRequest  = errors.New("HTTP auth request must be an absolute http(s) URL to the slot's canonical host with a matching Host, unique header names, and no routing headers")
	errHTTPAuthWithheld = errors.New("HTTP auth request failed; the transport error was withheld because it referenced credential material")
)

// Resolve returns the metadata of the slot that would authenticate target:
// slot (an ID or name) when given, otherwise the only matching slot. An
// ambiguous, unsafe, or unmatched target fails closed.
func (a *HTTPAuth) Resolve(target *url.URL, slot string) (wshttpauth.Slot, error) {
	_, t, err := a.resolve(target, slot, trustedUsable)
	if err != nil {
		return wshttpauth.Slot{}, err
	}
	if t == nil {
		return wshttpauth.Slot{}, ErrHTTPAuthNoSlot
	}
	return t.Slot(), nil
}

// RoundTripper returns a transport authenticating each request with slot (an
// ID or name; blank selects the only matching slot). A request outside every
// slot, or resolving to another slot than the one named, is refused. Sends
// use the guarded curl network: destination checks, the daemon self-port
// block, no proxy for plaintext http, and a pin re-check at every dial.
func (a *HTTPAuth) RoundTripper(slot string) http.RoundTripper {
	return &httpAuthTransport{a: a, slot: slot}
}

// Client returns an http.Client over RoundTripper(slot) that returns 3xx
// responses instead of following them.
func (a *HTTPAuth) Client(slot string) *http.Client {
	return &http.Client{
		Transport:     a.RoundTripper(slot),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type httpAuthTransport struct {
	a    *HTTPAuth
	slot string
}

func (rt *httpAuthTransport) RoundTrip(req *http.Request) (resp *http.Response, err error) {
	defer func() {
		// The RoundTripper contract: the request body is closed even on error.
		if err != nil && req != nil && req.Body != nil {
			_ = req.Body.Close()
		}
	}()
	if req == nil || req.URL == nil {
		return nil, errHTTPAuthRequest
	}
	// net/http sets Response only on a redirect hop it is following.
	if req.Response != nil {
		return nil, ErrHTTPAuthRedirect
	}
	if !httpAuthRequestShape(req) {
		return nil, errHTTPAuthRequest
	}
	u, t, err := rt.a.resolve(req.URL, rt.slot, trustedUsable)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrHTTPAuthNoSlot
	}
	if u.Scheme != req.URL.Scheme || u.Host != req.URL.Host {
		// An alias resolved: consumers must address the canonical target.
		return nil, errHTTPAuthRequest
	}
	if err := t.CheckCaller(req.Header, req.URL.RawQuery); err != nil {
		return nil, err
	}
	ctx := req.Context()
	cred, err := t.Credential(ctx)
	if err != nil {
		return nil, err
	}
	secrets := newCurlSecretSet(cred.Masks()...)
	network := t.Network(rt.a.network)
	if _, _, err := network.resolve(ctx, req.URL.Hostname(), curlURLPort(req.URL), rt.a.selfPort); err != nil {
		return nil, httpAuthScrubError(err, secrets)
	}
	send := req.Clone(ctx)
	if send.Header == nil {
		// Query injection leaves headers alone; a transport refuses a nil map.
		send.Header = http.Header{}
	}
	cred.Apply(send)
	var received atomic.Int64
	client, _ := network.client(rt.a.selfPort, CurlSession{Authorize: t.authorize}, true, &received)
	raw, err := client.Transport.RoundTrip(send)
	if err != nil {
		if raw != nil && raw.Body != nil {
			_ = raw.Body.Close()
		}
		return nil, httpAuthScrubError(err, secrets)
	}
	return httpAuthResponse(raw, req, secrets), nil
}

// httpAuthResponse returns a shallow copy of raw for the caller: masked status
// and header names/values, no trailers, and a body whose read and close errors
// are scrubbed. raw.Trailer stays attached to raw's body only, so values that
// arrive at EOF never reach the caller. A masked Location stays parseable
// against the request URL, so a client still returns the 3xx unchanged.
func httpAuthResponse(raw *http.Response, req *http.Request, secrets *curlSecretSet) *http.Response {
	resp := *raw
	resp.Request = req
	resp.Status = secrets.mask(raw.Status)
	resp.Trailer = nil
	resp.Header = httpAuthMaskHeader(raw.Header, req.URL, secrets)
	if raw.Body != nil {
		resp.Body = &httpAuthBody{body: raw.Body, secrets: secrets}
	}
	return &resp
}

func httpAuthMaskHeader(h http.Header, base *url.URL, secrets *curlSecretSet) http.Header {
	if h == nil {
		return nil
	}
	keys := make([]string, 0, len(h))
	for key := range h {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make(http.Header, len(h))
	for _, key := range keys {
		name := secrets.mask(key)
		for _, value := range h[key] {
			masked := secrets.mask(value)
			if masked != value && strings.EqualFold(key, "Location") {
				if _, err := base.Parse(masked); err != nil {
					masked = wsredact.CredentialMask
				}
			}
			out[name] = append(out[name], masked)
		}
	}
	return out
}

// httpAuthBody passes body bytes through untouched (see the package comment)
// but withholds read and close errors that quote the credential, such as a
// malformed chunk or trailer line.
type httpAuthBody struct {
	body    io.ReadCloser
	secrets *curlSecretSet
}

func (b *httpAuthBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	return n, httpAuthScrubError(err, b.secrets)
}

func (b *httpAuthBody) Close() error {
	return httpAuthScrubError(b.body.Close(), b.secrets)
}

// httpAuthRequestShape refuses what could send the credential elsewhere or
// twice, or outside the checked target scope: a Host override naming another
// authority, a Host or framing header, userinfo, an opaque URL or a raw path
// that is not the wire form of the checked path, CONNECT, request trailers
// (sent after the body, they could restate the injected header), and header
// names repeated under different casing.
func httpAuthRequestShape(req *http.Request) bool {
	if req.URL.User != nil || !req.URL.IsAbs() || req.URL.Opaque != "" {
		return false
	}
	if req.URL.RawPath != "" && req.URL.RawPath != req.URL.EscapedPath() {
		return false
	}
	if strings.EqualFold(req.Method, http.MethodConnect) || len(req.Trailer) != 0 {
		return false
	}
	if req.Host != "" && !strings.EqualFold(req.Host, req.URL.Host) {
		return false
	}
	seen := make(map[string]bool, len(req.Header))
	for key, values := range req.Header {
		if !curlHTTPToken(key) {
			return false
		}
		canonical := http.CanonicalHeaderKey(key)
		if seen[canonical] {
			return false
		}
		seen[canonical] = true
		switch strings.ToLower(key) {
		case "host", "content-length", "transfer-encoding", "connection", "trailer", "upgrade", "proxy-authorization":
			return false
		}
		for _, v := range values {
			if !curlHeaderText(v) {
				return false
			}
		}
	}
	return true
}

// httpAuthScrubError keeps err (and its type, including io.EOF) unless its
// text carries a secret form, which replaces it with a fixed error.
func httpAuthScrubError(err error, secrets *curlSecretSet) error {
	if err == nil || !secrets.contains(err.Error()) {
		return err
	}
	return errHTTPAuthWithheld
}
