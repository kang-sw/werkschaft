package wsdashboard

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The HTML preview's capability route:
//
//	GET /s/<reply-id>/fs/cap/<capability>/<path>
//
// serves the file at path, relative to the session's project root, for a
// preview card's sandboxed frame. An HTML or SVG file from a workspace may
// run script, so the card loads it in an iframe with sandbox="allow-scripts"
// and no allow-same-origin: its origin is opaque, it cannot read the
// dashboard page, and it sends no cookie. The route therefore cannot be
// admitted by the LAN token; it is admitted by the capability its path
// carries (previewCapability in access.go), which the preview route mints
// when the page opens an HTML or SVG preview. Because the capability is a
// path segment, the document's relative assets (its style sheets, scripts,
// images, and media) resolve under the same prefix and load with it.
//
// A capability is the expiry time and a MAC over the session's reply-id,
// its project root, and that expiry, under a key the daemon draws at start
// and never stores:
//
//   - it reads only the root it was minted for: under another session, or
//     once the session's root has changed, the MAC does not verify;
//   - it stops working fsCapabilityTTL after it was minted, and at a daemon
//     restart; the card asks for a fresh one when it reloads;
//   - it is minted only for the session's own root, never for a root the
//     explorer's "change root" picked (the preview route shows such a
//     file's source instead);
//   - it never reads a file whose written or resolved path from the root has
//     a dot-named segment (.env, .git/, .ssh/). The preview route shows
//     such a file's source instead of minting a capability.
//
// Every response carries a Content-Security-Policy that:
//
//   - sandboxes the document itself ("sandbox allow-scripts"), so the file
//     opened outside the card's frame, in a tab of its own, still runs in
//     an opaque origin and never in the daemon's;
//   - limits every load directive to the capability's own path prefix (and
//     data: or blob: where a document makes its own), so the document loads
//     nothing from another origin or any other dashboard route, and allows
//     no fetch at all (connect-src 'none');
//   - allows no form target and no base URL change.
//
// A capability is a bearer secret, and the document it serves can read it:
// a script sees it in location.href and can carry it off, by navigating its
// tab to another origin or by a channel no policy closes (WebRTC, a DNS
// prefetch). So the route keeps a file's bytes from a script whoever holds
// the capability, not only from the document:
//
//   - a request with Sec-Fetch-Dest: empty (fetch, XMLHttpRequest, a
//     beacon) is refused, whoever makes it, as the policy refuses the
//     document's own (capRefused);
//   - a request whose Origin is another origin's is refused (capRefused);
//   - Access-Control-Allow-Origin is "null", and only on a request from an
//     opaque origin (Origin: null) for a module script, a style sheet, or a
//     font (Sec-Fetch-Dest script, style, or font): the CORS loads an opaque
//     document needs for its own files (capCORS). A page gets those only as
//     code it runs, rules it applies, and a face it draws, and nosniff with
//     the route's own types keeps any other file from loading as one;
//   - the session page's policy (frame-src 'self', sessionPageCSP) stops a
//     preview's frame from navigating itself to another origin; a document
//     in a tab of its own still can.
//
// What another origin holding a capability still gets is what any page gets
// from a cross-origin load: a script run for its side effects, a style
// sheet's rules, an image or a frame it cannot read, never a file's bytes.
// Sec-Fetch-Site cannot tell the document from that page: Chromium marks
// every request an opaque-origin document makes cross-site, as it marks
// another site's, and a sandboxed frame on another site sends Origin "null"
// too. Every refusal answers 404.
//
// The file view's page route:
//
//	GET /s/<reply-id>/fs/view/<capability>/<path>
//
// is the same route for an HTML file the file view opens as a page in a tab
// of its own (handleFile redirects to it), with the same containment,
// policy, and checks and a capability of the same shape, which verifies on
// its own route only (the MAC covers the route), and three differences:
//
//   - an image is served under the image route's policy, so an SVG runs no
//     script even opened on its own;
//   - an HTML file must be UTF-8 text without NUL bytes and at most
//     fileViewMax, as the file view requires, and any other file at most
//     fsViewAssetMax;
//   - a document navigation (Sec-Fetch-Dest: document) with a capability
//     that no longer verifies, a reload after the expiry or a daemon
//     restart, is redirected to the file view of the same path, which mints
//     a fresh one behind the access guard.
//
// The policy carries no frame-ancestors: the board never frames the file
// view (it opens a tab), the sandboxed document's own requests carry an
// opaque Origin every write route refuses, and Chromium blocks every
// frame-ancestors source, even *, for a frame whose parent is opaque, so
// any value would break a document's frames of its own files.

const (
	// fsCapabilityTTL is how long a minted capability is served.
	fsCapabilityTTL = 15 * time.Minute
	fsCapRoutePart  = "/fs/cap/"
	fsViewRoutePart = "/fs/view/"
	fsMockRoutePart = "/fs/mock/"
	// fsViewAssetMax bounds a file other than HTML the page route serves.
	fsViewAssetMax = 64 << 20
)

// capTypes supplement the shared video/audio types for the capability route;
// any other file is application/octet-stream. The tables are the routes' own,
// so the answer does not depend on the host's MIME registry.
var capTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".json":  "application/json",
	".map":   "application/json",
	".txt":   "text/plain; charset=utf-8",
	".md":    "text/plain; charset=utf-8",
	".csv":   "text/csv; charset=utf-8",
	".xml":   "application/xml",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".bmp":   "image/bmp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".wasm":  "application/wasm",
}

// fsCapKey returns the daemon's capability key, drawn on first use.
func (d *Daemon) fsCapKey() []byte {
	d.fsCapOnce.Do(func() {
		d.fsCapSecret = make([]byte, 32)
		if _, err := rand.Read(d.fsCapSecret); err != nil {
			// No key: every capability then fails to verify.
			d.fsCapSecret = nil
		}
	})
	return d.fsCapSecret
}

// fsCapNow is the capability clock; a test replaces fsNow.
func (d *Daemon) fsCapNow() time.Time {
	if d.fsNow != nil {
		return d.fsNow()
	}
	return time.Now()
}

// fsCapMAC is the MAC of a capability for the route part (fsCapRoutePart
// or fsViewRoutePart) and the session replyID with project root root that
// expires at the Unix time expiry.
func fsCapMAC(key []byte, part, replyID, root string, expiry int64) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(part))
	m.Write([]byte{0})
	m.Write([]byte(replyID))
	m.Write([]byte{0})
	m.Write([]byte(filepath.Clean(root)))
	m.Write([]byte{0})
	m.Write([]byte(strconv.FormatInt(expiry, 10)))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

// mintFSCapability mints a capability route capability for the session
// replyID and its project root root; empty when the daemon has no key.
func (d *Daemon) mintFSCapability(replyID, root string) string {
	return d.mintCapability(fsCapRoutePart, replyID, root)
}

// mintCapability mints a capability for the route part, the session
// replyID, and its project root root; empty when the daemon has no key.
// A capability verifies on its own route only.
func (d *Daemon) mintCapability(part, replyID, root string) string {
	key := d.fsCapKey()
	if key == nil {
		return ""
	}
	expiry := d.fsCapNow().Add(fsCapabilityTTL).Unix()
	return strconv.FormatInt(expiry, 36) + "-" + fsCapMAC(key, part, replyID, root, expiry)
}

// validCapability reports whether capability is one the daemon minted for
// the route part, the session replyID, and root and has not expired.
func (d *Daemon) validCapability(part, capability, replyID, root string) bool {
	key := d.fsCapKey()
	exp, mac, ok := strings.Cut(capability, "-")
	if key == nil || !ok || len(exp) > 13 {
		return false
	}
	expiry, err := strconv.ParseInt(exp, 36, 64)
	// Only the spelling the mint wrote verifies, so the capability the
	// route echoes into its policy is one the daemon made.
	if err != nil || strconv.FormatInt(expiry, 36) != exp || expiry <= d.fsCapNow().Unix() {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(mac), []byte(fsCapMAC(key, part, replyID, root, expiry))) == 1
}

// fsCapabilityURL is the capability route URL of the file rel under the
// session replyID's root, with a fresh capability.
func (d *Daemon) fsCapabilityURL(replyID, root, rel string) string {
	return d.capabilityURL(fsCapRoutePart, d.mintFSCapability(replyID, root), replyID, rel)
}

// fsViewURL is the page route URL of the file rel under the session
// replyID's root, with a fresh capability; empty when the daemon has no
// capability key.
func (d *Daemon) fsViewURL(replyID, root, rel string) string {
	capability := d.mintCapability(fsViewRoutePart, replyID, root)
	if capability == "" {
		return ""
	}
	return d.capabilityURL(fsViewRoutePart, capability, replyID, rel)
}

// capabilityURL is the URL under the route part (fsCapRoutePart or
// fsViewRoutePart) of the file rel in the session replyID with capability.
func (d *Daemon) capabilityURL(part, capability, replyID, rel string) string {
	segs := strings.Split(filepath.ToSlash(rel), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "/s/" + replyID + part + capability + "/" + strings.Join(segs, "/")
}

// previewCapability reports a read of the capability route or the page
// route by its shape alone: the session routes LAN mode serves without the
// token, since the sandboxed document they serve sends no cookie. The route
// itself checks the capability and answers 404 without a valid one, and to
// a fetch or another origin's request (capRefused). Outside-root handlers
// additionally require localViewer, even when the capability is valid.
func previewCapability(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/s/")
	if !ok {
		return false
	}
	replyID, sub, ok := strings.Cut(rest, "/")
	if !ok || !ValidReplyID(replyID) {
		return false
	}
	for _, part := range []string{fsCapRoutePart, fsViewRoutePart, fsOutCapRoutePart, fsOutViewRoutePart, fsMockRoutePart} {
		if strings.HasPrefix(sub, strings.TrimPrefix(part, "/")) {
			return true
		}
	}
	return false
}

// capRefused reports a request the capability and page routes refuse
// whatever capability it carries (see the file comment): a fetch
// (Sec-Fetch-Dest: empty), whose answer a script reads, or one whose Origin
// is neither the daemon's own nor an opaque document's ("null").
func capRefused(r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" && origin != "null" && !sameOrigin(r) {
		return true
	}
	return r.Header.Get("Sec-Fetch-Dest") == "empty"
}

// capCORS reports a request the routes answer with
// Access-Control-Allow-Origin: null: an opaque document's CORS load of a
// module script, a style sheet, or a font, which it cannot load without
// one. A fetch is refused (capRefused), and an image, media, or a JSON
// module gets no grant, so no page reads their bytes (see the file comment).
func capCORS(r *http.Request) bool {
	if r.Header.Get("Origin") != "null" {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "script", "style", "font":
		return true
	}
	return false
}

// capHost admits the Host values the capability route writes into its
// policy: a host name or address with an optional port, and nothing a
// policy would read as a separator.
var capHost = regexp.MustCompile(`^[A-Za-z0-9.\-\[\]:]+$`)

// fsCapabilityCSP is the capability and page routes' policy for the path
// prefix prefix (an absolute URL ending in a slash); see the file comment.
func fsCapabilityCSP(prefix string) string {
	return "sandbox allow-scripts; default-src " + prefix +
		"; script-src " + prefix + " 'unsafe-inline'" +
		"; style-src " + prefix + " 'unsafe-inline'" +
		"; img-src " + prefix + " data: blob:" +
		"; media-src " + prefix + " data: blob:" +
		"; font-src " + prefix + " data:" +
		"; connect-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'"
}

// handleFSCapability serves the capability route, or with view the page
// route; rest is the path after /fs/cap/ or /fs/view/, the capability and
// the file's path.
func (d *Daemon) handleFSCapability(w http.ResponseWriter, r *http.Request, replyID, rest string, view bool) {
	capability, path, ok := strings.Cut(rest, "/")
	if !ok || path == "" || capRefused(r) || d.index == nil || !ValidReplyID(replyID) || !capHost.MatchString(r.Host) {
		fsNotFound(w)
		return
	}
	s, found := d.index.Session(replyID)
	if !found || s.Project == "" {
		fsNotFound(w)
		return
	}
	part := fsCapRoutePart
	if view {
		part = fsViewRoutePart
	}
	if !d.validCapability(part, capability, replyID, s.Project) {
		if view && r.Header.Get("Sec-Fetch-Dest") == "document" {
			// A reload of the page after its capability expired: the file
			// view, behind the access guard, checks the path and mints anew.
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, FileSrc(replyID, path), http.StatusFound)
			return
		}
		fsNotFound(w)
		return
	}
	// The path is the URL's, so it is relative to the root by construction;
	// an absolute spelling is refused rather than resolved.
	native := filepath.FromSlash(path)
	if filepath.IsAbs(native) || isRooted(native) || filepath.VolumeName(native) != "" {
		fsNotFound(w)
		return
	}
	open := openContained
	if localViewer(r) {
		open = d.fileViewer(r).newDenySet().openLocal
	}
	f, rel, info, ok := open(s.Project, path)
	if !ok {
		fsNotFound(w)
		return
	}
	defer f.Close()
	if (view && dotDenied(s.Project, rel)) || (!view && framedDenied(r, s.Project, rel)) {
		fsNotFound(w)
		return
	}
	d.serveCapabilityFile(w, r, f, rel, info, "http://"+r.Host+"/s/"+replyID+part+capability+"/", view)
}

// Without generated assets keep the single centre response. Only a fully
// selected, visible direct text node is eligible for the legacy excerpt.
const previewLineageResponder = `(function(){try{
var privateText = /password|passwd|secret|token|api[-_\s]?key|credential|cookie|bearer|private[-_\s]?key|auth[-_\s]?key|[?&]login=|ws_dashboard_|(?:sk-|ghp_|AIza)[\w-]{10,}|:\/\/|\b(?:blob|data|mailto):/i;
function safe(v) {
 return v && /^[a-z_][a-z0-9_-]{0,47}$/i.test(v) && !privateText.test(v) && !/(?:[0-9a-f]{12}|\d{8}|[a-z0-9_]{24})/i.test(v);
}
function segment(el) {
 var v = el.localName.toLowerCase(), id = el.getAttribute("id");
 if (!safe(v)) v = "element";
 if (safe(id)) v += "#" + id;
 var classes = (el.getAttribute("class") || "").slice(0,512).trim().split(/\s+/,3);
 classes.forEach(function(c) { if (safe(c) && v.length + c.length < 120) v += "." + c; });
 return v;
}
// Keep computed-paint eligibility aligned with the generated collector.
function visiblePaint(paint) {
 var match = /^(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color)\((.*)\)$/.exec(paint);
 if (!match) return false;
 var value = match[1], alpha = value.includes("/") ? value.split("/").pop() :
 /^(rgba|hsla)\(/.test(paint) ? value.split(",").pop() : "1";
 return parseFloat(alpha) > 0;
}
function obscuresText(s) {
 return s.clip !== "auto" || s.clipPath !== "none" || s.maskImage !== "none" ||
 /url\(/.test(s.filter) || /opacity\(\s*0(?:\.0*)?%?\s*\)/.test(s.filter);
}
function visibleTextPaint(el, s) {
 if (s.fontSize === "0px" || s.getPropertyValue("-webkit-text-security") !== "none") return false;
 if (el.namespaceURI === "http://www.w3.org/2000/svg") {
 return visiblePaint(s.fill) && parseFloat(s.fillOpacity) > 0 ||
 visiblePaint(s.stroke) && parseFloat(s.strokeOpacity) > 0 && parseFloat(s.strokeWidth) > 0;
 }
 return visiblePaint(s.webkitTextFillColor || s.color);
}
function excerpt(el, r) {
 var t = el.firstChild;
 if (!t || t.nodeType !== 3 || t.length > 2048 || !visibleTextPaint(el, getComputedStyle(el))) return "";
 var raw = t.data.replace(/\s+/g," ").trim();
 if (privateText.test(raw) || /[\x00-\x1f\x7f-\x9f\u202a-\u202e\u2066-\u2069]/.test(raw)) return "";
 var range = document.createRange();
 range.selectNodeContents(t);
 var b = range.getBoundingClientRect();
 if (!b.width || !b.height || b.left < Math.max(r.x,0) || b.top < Math.max(r.y,0) ||
 b.right > Math.min(innerWidth,r.x+r.width) || b.bottom > Math.min(innerHeight,r.y+r.height)) return "";
 for (var a = el; a; a = a.parentElement) {
 var s = getComputedStyle(a), box = a.getBoundingClientRect();
 if (obscuresText(s) ||
 b.left < box.left || b.right > box.right || b.top < box.top || b.bottom > box.bottom) return "";
 }
 return Array.from(raw).slice(0,200).join("");
}
window.addEventListener("message", function(e) { try {
 if (window.parent === window || e.source !== window.parent) return;
 var m = e.data && e.data.wsPreviewLineage, r = m && m.rect;
 if (!m || !Number.isSafeInteger(m.id) || m.id <= 0 || !r || r.width <= 0 || r.height <= 0 ||
 ![r.x,r.y,r.width,r.height].every(function(v) { return typeof v === "number" && Number.isFinite(v); })) return;
 var el = document.elementFromPoint(r.x+r.width/2, r.y+r.height/2), chain = [], depth = 0;
 for (var a = el; a; a = a.parentElement) {
 var s = getComputedStyle(a);
 if (++depth > 96 || a.isContentEditable || privateText.test((a.getAttribute("id") || "").slice(0,128)) ||
 a.matches('form,fieldset,input,textarea,option,select,output,datalist,[contenteditable],[hidden],[aria-hidden="true"],[data-ws-dom-exclude="1"],[data-daemon-confirm],[data-camera-chrome=""],[role="textbox"],[role="searchbox"]') ||
 s.display === "none" || s.visibility !== "visible" || s.opacity === "0" || s.contentVisibility === "hidden") { el = null; chain = []; break; }
 if (a !== el && chain.length < 12) chain.unshift(segment(a));
 }
 parent.postMessage({wsPreviewLineage:{id:m.id,ok:!!el,chain:chain,target:el ? segment(el) : "",text:el ? excerpt(el,r) : ""}}, "*");
} catch (_) {} });
} catch (_) {}})();`

// svgRootClose validates complete XML and locates the root's explicit closing tag.
// Self-closing roots and malformed or multi-root documents stay intact.
func svgRootClose(data []byte) (int, bool) {
	d := xml.NewDecoder(bytes.NewReader(data))
	depth, roots, closeAt := 0, 0, -1
	for {
		offset := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			return closeAt, depth == 0 && roots == 1 && closeAt >= 0
		}
		if err != nil {
			return 0, false
		}
		switch t := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if t.Name.Local != "svg" || (t.Name.Space != "" && t.Name.Space != "http://www.w3.org/2000/svg") {
					return 0, false
				}
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 && bytes.HasPrefix(data[offset:], []byte("</")) {
				closeAt = offset
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) != 0 {
				return 0, false
			}
		}
	}
}

func injectPreviewSVGLineage(data []byte, body string) []byte {
	if strings.Contains(body, "]]>") {
		return data
	}
	idx, ok := svgRootClose(data)
	if !ok {
		return data
	}
	script := "<script xmlns=\"http://www.w3.org/2000/svg\"><![CDATA[" + body + "]]></script>"
	out := make([]byte, 0, len(data)+len(script))
	out = append(out, data[:idx]...)
	out = append(out, script...)
	out = append(out, data[idx:]...)
	if _, ok := svgRootClose(out); !ok {
		return data
	}
	return out
}

func injectPreviewHTMLLineage(data []byte) []byte {
	idx := lastASCIIFoldIndex(data, "</body>")
	if idx < 0 {
		idx = lastASCIIFoldIndex(data, "</html>")
	}
	if idx < 0 {
		idx = len(data)
	}
	script := previewLineageBridgeScript()
	out := make([]byte, 0, len(data)+len(script))
	out = append(out, data[:idx]...)
	out = append(out, script...)
	out = append(out, data[idx:]...)
	return injectPreviewZoomBridge(out)
}

const previewZoomBridgeScript = `<script>(function(){try{window.addEventListener("wheel",function(e){if(e.ctrlKey||e.metaKey){e.preventDefault();if(e.deltaY)parent.postMessage({wsPreviewZoom:e.deltaY<0?1:-1,deltaY:e.deltaY,deltaMode:e.deltaMode},"*");}},{passive:false,capture:true});window.addEventListener("keydown",function(e){if((e.ctrlKey||e.metaKey)&&(e.key==="0"||e.code==="Digit0")&&!e.altKey){e.preventDefault();parent.postMessage({wsPreviewZoom:0},"*");}},{capture:true});}catch(_){}})();</script><script>(function () {
  var query = new URLSearchParams(location.search);
  ["ws_preview", "_", "t", "v", "cb", "ts"].forEach(function (key) { query.delete(key); });
  query.sort();
  var docPath = location.pathname.replace(/^\/s\/[^/]+\/fs\/(?:cap|ocap|mock)\/[^/]+\//, "") + (query.size ? "?" + query.toString() : "");
  var targets = [], pending = null, cancelledGen = null, raf = 0, settle = 0, deadline = 0, ro = null, mo = null, reachedAt = 0, restoreClamped = false;
  function post(m) { parent.postMessage(m, "*"); }
  function selector(el) {
    var parts = [], depth = 0;
    while (el && el.nodeType === 1 && depth++ < 16) {
      var n = 1, p = el.previousElementSibling;
      while (p) { if (p.localName === el.localName) n++; p = p.previousElementSibling; }
      parts.unshift(el.localName + ":nth-of-type(" + n + ")");
      if (el === document.documentElement) { var sel = parts.join(">"); return sel.length <= 256 ? sel : null; }
      el = el.parentElement;
    }
    return null;
  }
  function remember(el) {
    if (!el || el.nodeType !== 1 || el === document.scrollingElement) return;
    var sel = selector(el); if (!sel) return;
    targets = targets.filter(function (t) { return t.sel !== sel; });
    if (el.scrollLeft || el.scrollTop) targets.push({ sel: sel, x: el.scrollLeft, y: el.scrollTop });
    targets = targets.slice(-8);
  }
  function state(clamped) {
    targets = targets.filter(function (t) {
      var el; try { el = document.querySelector(t.sel); } catch (_) {}
      if (!el || !(el.scrollLeft || el.scrollTop)) return false;
      t.x = el.scrollLeft; t.y = el.scrollTop; return true;
    });
    return { docPath: docPath, x: window.scrollX, y: window.scrollY, targets: targets.slice(), clamped: !!clamped, settled: !clamped && !pending && document.readyState === "complete" };
  }
  function report(e) {
    if (pending) return;
    if (e) remember(e.target);
    if (!raf) { post({ wsPreviewScroll: state(restoreClamped) }); raf = requestAnimationFrame(function () { raf = 0; if (!pending) post({ wsPreviewScroll: state(restoreClamped) }); }); }
  }
  function apply() {
    if (!pending) return;
    window.scrollTo(pending.x || 0, pending.y || 0);
    (pending.targets || []).slice(-8).forEach(function (t) {
      if (!t || typeof t.sel !== "string" || t.sel.length > 256) return;
      var el; try { el = document.querySelector(t.sel); } catch (_) {}
      if (el) { el.scrollLeft = t.x || 0; el.scrollTop = t.y || 0; }
    });
  }
  function disconnect() {
    clearTimeout(settle); clearTimeout(deadline); settle = deadline = 0;
    if (ro) ro.disconnect(); if (mo) mo.disconnect(); ro = mo = null;
  }
  function reached() {
    function at(el, x, y) {
      return el && Math.abs(el.scrollLeft - x) <= 2 && Math.abs(el.scrollTop - y) <= 2 &&
        el.scrollWidth - el.clientWidth >= x - 2 && el.scrollHeight - el.clientHeight >= y - 2;
    }
    return at(document.scrollingElement, pending.x || 0, pending.y || 0) &&
      (pending.targets || []).every(function (t) {
        var el; try { el = document.querySelector(t.sel); } catch (_) {}
        return at(el, t.x || 0, t.y || 0);
      });
  }
  function finish() {
    if (!pending) return;
    apply(); targets = (pending.targets || []).slice(-8);
    var clamped = !reached(), done = pending; pending = null; disconnect();
    restoreClamped = clamped;
    post({ wsPreviewRestoreDone: true, gen: done.gen, docPath: docPath, state: state(clamped) });
  }
  function replay() {
    if (!pending) return;
    apply();
    if (document.readyState !== "complete") return;
    if (!deadline) deadline = setTimeout(finish, 3000);
    if (!ro && typeof ResizeObserver === "function") {
      ro = new ResizeObserver(replay); ro.observe(document.documentElement);
      if (document.body) ro.observe(document.body);
    }
    if (!mo && typeof MutationObserver === "function") {
      mo = new MutationObserver(replay);
      mo.observe(document.documentElement, { childList: true, subtree: true, attributes: true, characterData: true });
    }
    clearTimeout(settle);
    if (!reached()) { reachedAt = 0; return; }
    if (!reachedAt) reachedAt = Date.now();
    // Retain the target through immediate post-load layout, even if initially reached.
    settle = setTimeout(function () { if (pending && reached()) finish(); else replay(); }, Math.max(150, 500 - (Date.now() - reachedAt)));
  }
  function flush() {
    if (pending) return;
    if (raf) cancelAnimationFrame(raf); raf = 0;
    post({ wsPreviewScroll: state(restoreClamped) });
  }
  window.addEventListener("scrollend", flush);
  window.addEventListener("pagehide", function () { flush(); disconnect(); });
  document.addEventListener("visibilitychange", function () { if (document.hidden) flush(); });
  if (document.fonts) document.fonts.ready.then(replay);
  function ready() { post({ wsPreviewReady: 1, docPath: docPath }); replay(); }
  window.addEventListener("scroll", report, { passive: true });
  document.addEventListener("scroll", report, { capture: true, passive: true });
  window.addEventListener("message", function (e) {
    var m = e.data && e.data.wsPreviewRestoreScroll;
    if (e.source !== parent || !m || m.docPath !== docPath || m.gen === cancelledGen) return;
    if (pending && pending.gen === m.gen) { replay(); return; }
    disconnect(); reachedAt = 0; restoreClamped = false; pending = m; replay();
  });
  ["wheel", "touchstart", "pointerdown", "keydown"].forEach(function (type) {
    window.addEventListener(type, function (e) {
      if (type === "keydown" && (e.ctrlKey || e.metaKey || e.altKey || ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "PageUp", "PageDown", "Home", "End", " ", "Spacebar"].indexOf(e.key) < 0)) return;
      // Passive layout and lifecycle reports must retain a timed-out target.
      // User input releases it, including input arriving after the deadline.
      restoreClamped = false;
      if (!pending) return;
      var old = pending; cancelledGen = old.gen; pending = null;
      disconnect();
      post({ wsPreviewRestoreCancel: true, gen: old.gen, docPath: docPath }); report();
    }, { capture: true, passive: true });
  });
  document.addEventListener("DOMContentLoaded", ready); window.addEventListener("load", ready);
  if (document.readyState !== "loading") ready();
})();</script>`

func isHTMLCapExt(ext string) bool {
	return strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm")
}

func wantsPreviewZoomBridge(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.EqualFold(r.Header.Get("Sec-Fetch-Dest"), "iframe") || r.URL.Query().Get("ws_preview") == "1"
}

func lastASCIIFoldIndex(data []byte, lowerNeedle string) int {
	n := len(lowerNeedle)
	for i := len(data) - n; i >= 0; i-- {
		match := true
		for j := 0; j < n; j++ {
			b := data[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// injectPreviewZoomBridge returns a newly allocated copy of an HTML document
// with a passive-false wheel / Ctrl-0 listener posting zoom deltas and reset to parent.
// Never mutates data in place; runs only under CSP inline script rules without
// weakening sandbox isolation.
func injectPreviewZoomBridge(data []byte) []byte {
	idx := lastASCIIFoldIndex(data, "</body>")
	if idx < 0 {
		idx = lastASCIIFoldIndex(data, "</html>")
	}
	out := make([]byte, 0, len(data)+len(previewZoomBridgeScript))
	if idx < 0 {
		out = append(out, data...)
		out = append(out, previewZoomBridgeScript...)
		return out
	}
	out = append(out, data[:idx]...)
	out = append(out, previewZoomBridgeScript...)
	out = append(out, data[idx:]...)
	return out
}

// serveCapabilityFile writes the opened file f, at rel under its root with
// stat info, as the capability route serves one, or with view as the page
// route does, under the policy for the path prefix prefix (see the file
// comment). The in-root routes and the outside-link routes (fs_outside.go)
// share it once each has checked its own capability and refusals.
func (d *Daemon) serveCapabilityFile(w http.ResponseWriter, r *http.Request, f io.ReadSeeker, rel string, info os.FileInfo, prefix string, view bool) {
	ext := strings.ToLower(filepath.Ext(rel))
	ctype, ok := capTypes[ext]
	if !ok {
		if ctype, ok = videoType(rel); !ok {
			if ctype, ok = audioType(rel); !ok {
				ctype = "application/octet-stream"
			}
		}
	}
	csp := fsCapabilityCSP(prefix)
	content := f
	if view {
		if _, image := imageType(rel); image {
			csp = imageContentSecurityPolicy
		}
		switch {
		case isHTMLCapExt(ext):
			data, ok := readViewable(f, info)
			if !ok {
				fsNotFound(w)
				return
			}
			content = bytes.NewReader(data)
		case info.Size() > fsViewAssetMax:
			fsNotFound(w)
			return
		}
	} else if (isHTMLCapExt(ext) || ext == ".svg") && wantsPreviewZoomBridge(r) {
		if isHTMLCapExt(ext) && info.Size() > fileViewMax {
			var err error
			content, err = spliceLargePreviewHTML(f, info.Size())
			if err != nil {
				fsNotFound(w)
				return
			}
		} else if data, ok := readViewable(f, info); ok {
			if ext == ".svg" {
				content = bytes.NewReader(injectPreviewSVGLineage(data, previewResponder()))
			} else {
				content = bytes.NewReader(injectPreviewHTMLLineage(data))
			}
		} else if _, err := f.Seek(0, io.SeekStart); err != nil {
			fsNotFound(w)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", csp)
	if capCORS(r) {
		h.Set("Access-Control-Allow-Origin", "null")
	}
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	http.ServeContent(w, r, "", info.ModTime(), content)
}

// framedDenied applies the same dot-path policy to local and LAN previews.
func framedDenied(_ *http.Request, root, rel string) bool {
	return capDenied(root, rel)
}

// capDenied refuses dot-named paths, including symlink-resolved names.
func capDenied(root, rel string) bool {
	return dotDenied(root, rel)
}

// dotDenied reports a dot-named segment in the written or symlink-resolved
// path (.env, .git/, .ssh/), or a path it cannot resolve.
func dotDenied(root, rel string) bool {
	full := filepath.Join(filepath.Clean(root), rel)
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return true
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return true
	}
	realRel, err := filepath.Rel(realRoot, real)
	if err != nil {
		return true
	}
	for _, p := range []string{rel, realRel} {
		for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
			if strings.HasPrefix(seg, ".") {
				return true
			}
		}
	}
	return false
}
