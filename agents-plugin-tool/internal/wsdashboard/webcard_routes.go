package wsdashboard

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// The web card's dashboard routes (the proxy is webcard_proxy.go), all
// under /s/<reply-id>/web and all for a browser on this machine only
// (localViewer: a localhost proxy is an SSRF and execution surface):
//
//   - POST /s/<reply-id>/web registers a target, {url} (a localhost dev
//     server's page) or {path} (an HTML file under the session root: its
//     directory subtree is registered, or the file alone at the root's top;
//     webcard_proxy.go registerDir), and answers {id, kind ("dev" or
//     "static"), base, path}: the opaque registration id (the same target
//     keeps its id), what a pick's url starts with (the target's origin, or
//     the directory relative to the session root, "" for the root), and the path
//     to open on the proxy origin. The card never stores the id; a restored
//     card registers again. Gated by TrustedWrite (not local 404, another
//     origin 403); a refused target answers 400 with why, a full registry
//     or a bind failure 503. Verified owners may also mount outside folders
//     and ignored builds; owner entries require fileViewer's owner policy
//     at registration, wrapper loads, and beats. Outside base is absolute.
//     Every registration also returns origin_host (unbracketed hostname)
//     and origin (the full bound proxy origin without a trailing slash).
//     An optional card_instance_id acquires a lease and is echoed back.
//   - GET /s/<reply-id>/web/<id>?p=<path> is the card's wrapper frame. The
//     card's iframe loads it by a plain navigation, which sends no Origin,
//     so sameOrigin cannot gate it: it takes localViewer (else 404) plus
//     Sec-Fetch-Site same-origin and Sec-Fetch-Dest iframe (else 403). It
//     starts or recreates the target's listener and frames the proxied page
//     at p on the proxy origin. An unknown id answers 404 and the card
//     registers again once. Modern wrappers carry card_instance_id and the
//     admitted full origin; a mismatch emits gone without an inner iframe.
//   - POST /s/<reply-id>/web/<id>/beat is the wrapper's heartbeat, every
//     minute while it is open, which keeps the target live (webLiveWindow).
//     TrustedWrite-gated; an unknown/expired instance answers 404. Empty bodies
//     remain genuine ID-less legacy heartbeats.
//   - POST /s/<reply-id>/web/<id>/unregister releases one live static instance
//     named by card_instance_id. The last release closes the listener unless a
//     real legacy heartbeat/load is still live. Dev/global URL cards are refused.
//
// The wrapper's response is the one exception to writeHTML's frame refusal
// (frameAncestorsNone and X-Frame-Options DENY, pages.go): the session page
// frames it, so it sends frame-ancestors 'self' and SAMEORIGIN instead. It
// has no write control and a foreign origin still cannot frame it, so the
// clickjacking hazard writeHTML guards against (a framed page whose own
// script posts) does not apply. Its policy's frame-src names only its own
// card's proxy origin; the session page itself stays at frame-src 'self'.
//
// The postMessage protocol. Every message is an object whose wsWeb field
// names its type. The proxied page (the injected webinject.js) is the
// wrapper's inner frame, a grandchild of the session page, so its posts
// reach the card only through the wrapper's relay (webframe.js):
//
//   - The wrapper sends {wsWeb: "init", origin, late} to the exact proxy
//     origin. An isolated page binds the dashboard origin only when it
//     matches its parent sender on a supported loopback host and daemon
//     port. Same-host pages can also speak to a legacy wrapper directly.
//   - The inner frame posts only to that dashboard origin. The wrapper
//     relays only inner message types from its inner window at the proxy
//     origin. It reserves frame, beat and gone for its own use.
//   - host -> wrapper -> inner: the card posts to its iframe's window with
//     targetOrigin its own origin; the wrapper relays a message whose source
//     is its parent and whose origin is its own down to the inner frame with
//     targetOrigin the proxy origin; the injected script takes only a
//     message from its parent with the dashboard origin.
//   - The card host takes a message only when its origin is the page's own
//     and its source is the card's iframe window; a direct post from the
//     inner frame (another source) is dropped.
//
// The wrapper sends {wsWeb: "frame", proxy} on load and {wsWeb: "beat",
// proxy} on heartbeat success. A stale registration or changed listener
// origin yields {wsWeb: "gone"}. The inner frame signals readiness
// separately via {wsWeb: "ready", path} (the path, search and hash on the proxy
// origin); {wsWeb: "pick", path, selector, text} for a picked element;
// {wsWeb: "picking", on} when pick mode turns on or off on the page's side
// (a pick or Escape ends it); {wsWeb: "errors", count} when the error count
// changes; {wsWeb: "console", path, lines} answering an attach. Host ->
// inner (relayed): {wsWeb: "pick", on} turns pick mode on or off;
// {wsWeb: "attach"} asks for the collected errors, which the script sends
// and then clears, resetting its count.

// webRequestLimit bounds a registration body.
const webRequestLimit = 8 << 10

// webInnerSandbox is the wrapper's inner frame's sandbox: everything a dev
// page uses for itself, and no top navigation, so a page cannot navigate the
// dashboard away. allow-same-origin keeps the proxy's origin (its storage
// and cookies), which differs from the wrapper's, so the page cannot reach
// into the wrapper to lift the sandbox.
const webInnerSandbox = "allow-scripts allow-same-origin allow-forms allow-popups allow-modals allow-downloads allow-popups-to-escape-sandbox"

// webRegistration is the registration route's answer.
type webRegistration struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	Base           string `json:"base"`
	Path           string `json:"path"`
	OriginHost     string `json:"origin_host"`
	Origin         string `json:"origin"`
	CardInstanceID string `json:"card_instance_id,omitempty"`
}

// handleWeb serves the web card routes of one session; rest is the path
// after "web".
func (d *Daemon) handleWeb(w http.ResponseWriter, r *http.Request, replyID, rest string) {
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		d.registerWeb(w, r, replyID)
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	switch action {
	case "":
		d.serveWebFrame(w, r, replyID, id)
	case "beat":
		d.webBeat(w, r, replyID, id)
	case "unregister":
		d.webUnregister(w, r, replyID, id)
	default:
		http.NotFound(w, r)
	}
}

func (d *Daemon) registerWeb(w http.ResponseWriter, r *http.Request, replyID string) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !own {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	var s Session
	if replyID != LocalBrowseAnchor {
		var ok bool
		s, ok = d.webSession(replyID)
		if !ok {
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
	}
	var req struct {
		URL            string          `json:"url"`
		Path           string          `json:"path"`
		CardInstanceID json.RawMessage `json:"card_instance_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, webRequestLimit)).Decode(&req); err != nil || (req.URL == "") == (req.Path == "") {
		http.Error(w, "the body names a url or a path", http.StatusBadRequest)
		return
	}
	instance := ""
	if len(req.CardInstanceID) != 0 {
		if json.Unmarshal(req.CardInstanceID, &instance) != nil || !validWebInstanceID(instance) {
			http.Error(w, "invalid card_instance_id", http.StatusBadRequest)
			return
		}
	}
	var response webRegistration
	registration := webRegistrationContext{instance: instance, viewerHost: canonicalLoopback(r.Host), response: &response}
	if replyID == LocalBrowseAnchor && req.Path != "" {
		http.Error(w, "host web card supports url targets only", http.StatusBadRequest)
		return
	}
	var (
		e     *webEntry
		inner string
		err   error
	)
	if req.URL != "" {
		e, inner, err = d.web.registerURL(req.URL, registration)
	} else {
		e, inner, err = d.web.registerDirForOwner(s.Project, req.Path, d.fileViewer(r).owner, registration)
	}
	var refusal *webRefusal
	switch {
	case errors.As(err, &refusal):
		http.Error(w, refusal.Error(), http.StatusBadRequest)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	kind := "dev"
	if e.target == nil {
		kind = "static"
	}
	w.Header().Set("Cache-Control", "no-store")
	response.ID, response.Kind, response.Base, response.Path = e.id, kind, e.base, inner
	response.CardInstanceID = instance
	writeJSON(w, http.StatusOK, response)
}

func (d *Daemon) webBeat(w http.ResponseWriter, r *http.Request, replyID, id string) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !own {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if replyID == LocalBrowseAnchor && !d.web.isDevTarget(id) {
		http.Error(w, "unknown web card target", http.StatusNotFound)
		return
	}
	if d.web.ownerOnlyTarget(id) && !d.fileViewer(r).owner {
		http.NotFound(w, r)
		return
	}
	instance, ok := readWebInstance(w, r, false)
	if !ok {
		return
	}
	if !d.web.beatInstance(id, instance, canonicalLoopback(r.Host)) {
		http.Error(w, "unknown web card target", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readWebInstance accepts an empty legacy beat body, but unregister always
// requires a valid nonempty instance. Malformed JSON never becomes a legacy beat.
func readWebInstance(w http.ResponseWriter, r *http.Request, required bool) (string, bool) {
	var req map[string]json.RawMessage
	dec := json.NewDecoder(io.LimitReader(r.Body, webRequestLimit))
	err := dec.Decode(&req)
	if err == io.EOF && !required {
		return "", true
	}
	if err != nil || req == nil {
		http.Error(w, "the body names a card_instance_id", http.StatusBadRequest)
		return "", false
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return "", false
	}
	raw, supplied := req["card_instance_id"]
	if !supplied && !required {
		return "", true
	}
	var instance string
	if !supplied || json.Unmarshal(raw, &instance) != nil || !validWebInstanceID(instance) {
		http.Error(w, "invalid card_instance_id", http.StatusBadRequest)
		return "", false
	}
	return instance, true
}

func (d *Daemon) webUnregister(w http.ResponseWriter, r *http.Request, replyID, id string) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !own {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if replyID == LocalBrowseAnchor || (d.web.ownerOnlyTarget(id) && !d.fileViewer(r).owner) {
		http.NotFound(w, r)
		return
	}
	instance, ok := readWebInstance(w, r, true)
	if !ok {
		return
	}
	if !d.web.unregisterInstance(id, instance, canonicalLoopback(r.Host)) {
		http.Error(w, "unknown web card instance", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeWebGone deliberately emits no inner iframe. The dashboard must register
// and admit the new listener origin before retrying after a forced port rebind.
func writeWebGone(w http.ResponseWriter) {
	nonce := webNonce()
	w.Header().Set("Content-Security-Policy", webFrameCSP(nonce, "'none'"))
	writeWebFrame(w, http.StatusOK, "", `<script nonce="`+nonce+`">parent.postMessage({wsWeb:'gone'},location.origin)</script>`)
}

func (g *webRegistry) isDevTarget(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.byID[id]
	return e != nil && e.target != nil
}

// webSession is the indexed session replyID, which has a root.
func (d *Daemon) webSession(replyID string) (Session, bool) {
	if d.index == nil || !ValidReplyID(replyID) {
		return Session{}, false
	}
	s, ok := d.index.Session(replyID)
	return s, ok && s.Project != ""
}

func (d *Daemon) serveWebFrame(w http.ResponseWriter, r *http.Request, replyID, id string) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !readMethod(w, r) {
		return
	}
	if r.Header.Get("Sec-Fetch-Site") != "same-origin" || r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		http.Error(w, "the web card frame loads only inside its card", http.StatusForbidden)
		return
	}
	host := canonicalLoopback(r.Host)
	if host == "" {
		http.NotFound(w, r)
		return
	}
	if replyID == LocalBrowseAnchor {
		if !d.web.isDevTarget(id) {
			http.Error(w, "unknown web card target", http.StatusNotFound)
			return
		}
	} else if _, ok := d.webSession(replyID); !ok {
		http.NotFound(w, r)
		return
	}
	// Apply the same owner restriction before touching activity or recreating
	// the listener. Fetch metadata above is the wrapper's navigation gate;
	// iframe navigations carry no Origin header.
	if d.web.ownerOnlyTarget(id) && !d.fileViewer(r).owner {
		http.NotFound(w, r)
		return
	}
	instance := r.URL.Query().Get("card_instance_id")
	if _, supplied := r.URL.Query()["card_instance_id"]; supplied && !validWebInstanceID(instance) {
		http.Error(w, "invalid card_instance_id", http.StatusBadRequest)
		return
	}
	e, port, err := d.web.frameForInstance(id, instance, host)
	if e == nil || (replyID == LocalBrowseAnchor && e.target == nil) {
		http.Error(w, "unknown web card target", http.StatusNotFound)
		return
	}
	if errors.Is(err, errWebOriginChanged) {
		writeWebGone(w)
		return
	}
	if err != nil {
		writeWebFrame(w, http.StatusServiceUnavailable, "", "<p class=\"err\">"+html.EscapeString(err.Error())+"</p>")
		return
	}
	p := r.URL.Query().Get("p")
	if !webFramePath(p) {
		p = "/"
	}
	// host is request-derived, but hostGuard and localViewer admitted only
	// a loopback name, and canonicalLoopback maps it to one of three fixed
	// spellings, never the raw header text: the frame-src, the inner frame,
	// and the script's dashboard origin all use that same host name, so the
	// in-root/dev cards and their proxies stay same-site. Outside scopes
	// select their entry-specific isolated hostname instead.
	proxy := "http://" + net.JoinHostPort(e.originHost(host), strconv.Itoa(port))
	if expected, supplied := r.URL.Query()["origin"]; (instance != "" || supplied) &&
		(len(expected) != 1 || expected[0] != proxy) {
		writeWebGone(w)
		return
	}
	snap := wsdevassets.Current()
	frame, err := webAssetFor(snap, "webframe.js")
	if err != nil {
		if errors.Is(err, wsdevassets.ErrHeld) {
			// Framed inside its card, so answer with a framable wrapper
			// rather than the DENY-framed literal recovery page.
			msg := "live source held"
			if localViewer(r) {
				msg = err.Error()
			}
			writeWebFrame(w, http.StatusServiceUnavailable, "", `<p class="err">`+html.EscapeString(msg)+` — <a href="/dev/ems" target="_top">Open emergency recovery</a></p>`)
			return
		}
		http.Error(w, "the web card frame script is missing", http.StatusInternalServerError)
		return
	}
	nonce := webNonce()
	body := `<iframe id="f" src="` + html.EscapeString(proxy+p) + `" sandbox="` + webInnerSandbox + `" referrerpolicy="no-referrer"></iframe>` +
		`<script nonce="` + nonce + `">` + string(frame) + `</script>`
	w.Header().Set("Content-Security-Policy", webFrameCSP(nonce, proxy))
	writeWebFrame(w, http.StatusOK, ` data-instance="`+html.EscapeString(instance)+`" data-proxy="`+html.EscapeString(proxy)+`" data-beat="/s/`+html.EscapeString(replyID)+`/web/`+html.EscapeString(id)+`/beat"`, body)
}

// webFrameCSP is the wrapper's policy: its own nonced script, inline style,
// heartbeats to its own origin, frames from its card's proxy origin only,
// and framing by its own origin only.
func webFrameCSP(nonce, proxy string) string {
	return "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'unsafe-inline'; connect-src 'self'; frame-src " + proxy +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
}

// writeWebFrame writes the wrapper page. It sets its own framing headers,
// the exception to writeHTML's (see the file comment): writeHTML sets
// X-Frame-Options DENY unconditionally. A caller that sets no policy (an
// error page) gets one that frames under its own origin only.
func writeWebFrame(w http.ResponseWriter, status int, attrs, body string) {
	h := w.Header()
	if h.Get("Content-Security-Policy") == "" {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	}
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `<!doctype html><html`+attrs+`><head><meta charset="utf-8"><style>`+
		`html,body{margin:0;height:100%;overflow:hidden;background:#fff}iframe{display:block;border:0;width:100%;height:100%}`+
		`.err{margin:12px;font:13px/1.4 system-ui,sans-serif;color:#b42318}</style></head><body>`+body+`</body></html>`)
}

// canonicalLoopback is the canonical name of a loopback Host header
// (localhost, 127.0.0.1, or ::1, lower case, port and brackets dropped), ""
// for any other host.
func canonicalLoopback(hostport string) string {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	}
	switch h = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")); h {
	case "localhost", "127.0.0.1", "::1":
		return h
	}
	return ""
}

// webFramePath reports a path the wrapper may open on the proxy origin: one
// starting with a single slash (so it stays on that origin) and holding no
// white space or control character.
func webFramePath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || len(p) > 4096 {
		return false
	}
	for _, c := range p {
		if c <= 0x20 || c == 0x7f || c == '\\' {
			return false
		}
	}
	return true
}

func webNonce() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return base64.RawURLEncoding.EncodeToString(buf)
}
