package wsdashboard

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Daemon-internal consumer API for trusted built-in extensions (Forge). It
// is independent of any session's curl access toggle or grant list: every
// stored slot is usable. It never returns a raw secret: Resolve returns slot
// metadata, and RoundTripper injects on a private clone of each request,
// hands back the caller's own request as resp.Request, masks the secret in
// response headers and errors, and refuses to authenticate a redirect hop.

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
	masks := cred.Masks()
	network := t.Network(rt.a.network)
	if _, _, err := network.resolve(ctx, req.URL.Hostname(), curlURLPort(req.URL), rt.a.selfPort); err != nil {
		return nil, httpAuthScrubError(err, masks)
	}
	send := req.Clone(ctx)
	cred.Apply(send)
	var received atomic.Int64
	client, _ := network.client(rt.a.selfPort, CurlSession{Authorize: t.authorize}, true, &received)
	resp, err = client.Transport.RoundTrip(send)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, httpAuthScrubError(err, masks)
	}
	resp.Request = req
	httpAuthScrubHeaders(resp.Header, masks)
	httpAuthScrubHeaders(resp.Trailer, masks)
	return resp, nil
}

// httpAuthRequestShape refuses what could send the credential elsewhere or
// twice: a Host override naming another authority, a Host or framing header,
// userinfo, and header names repeated under different casing.
func httpAuthRequestShape(req *http.Request) bool {
	if req.URL.User != nil || !req.URL.IsAbs() {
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

func httpAuthContainsAny(text string, masks []string) bool {
	for _, m := range masks {
		if m != "" && strings.Contains(text, m) {
			return true
		}
	}
	return false
}

// httpAuthScrubError keeps err (and its type) unless its text carries a
// secret form, which replaces it with a fixed error.
func httpAuthScrubError(err error, masks []string) error {
	if err == nil || !httpAuthContainsAny(err.Error(), masks) {
		return err
	}
	return errHTTPAuthWithheld
}

func httpAuthScrubHeaders(h http.Header, masks []string) {
	for key, values := range h {
		for i, v := range values {
			for _, m := range masks {
				if m != "" && strings.Contains(v, m) {
					v = strings.ReplaceAll(v, m, wsredact.CredentialMask)
				}
			}
			values[i] = v
		}
		h[key] = values
	}
}
