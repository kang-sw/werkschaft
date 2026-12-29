(function () {
  // The web card (window.WsWeb), a kind on the board card framework
  // (cards.js). A card shows a page of a localhost dev server, or an HTML
  // file or a local site directory, through the daemon's proxy: its iframe
  // loads the card's wrapper frame, which frames the proxied page on the
  // proxy's own origin and relays postMessage between that page's injected
  // script and this card. The routes and the message protocol are in
  // webcard_routes.go's file comment.
  //
  // Only a browser on the daemon's machine is offered web cards (the page's
  // data-sysopen): without it this module registers nothing, and no web
  // control shows anywhere.
  //
  // A card's record is its target, {url} (a dev server's page) or {path}
  // (a workspace file or local folder). Restoring a card registers the
  // target again, even after a daemon restart. An outside folder remains
  // the target on navigation since only the folder can be registered.
  //
  // A page that is not on this machine (http or https off loopback) is
  // not proxied: in the desktop app the card shows it in the isolated
  // browser (webcard-native.js: a native child with a profile of its own, and
  // a chrome of Back, Forward, and the address bar); elsewhere the card says
  // to open it in the system browser. The record is the same {url}.
  //
  // The card takes a message only when it comes from its own iframe's
  // window on this page's origin: the proxied page is the wrapper's inner
  // frame, whose own posts (another source) are dropped, and every post
  // this card makes names this page's origin. A pick or a console block is
  // taken only as the answer to the user's own toggle or attach, so a page
  // cannot put elements into the message on its own.
  var doc = document, root = doc.documentElement, cards = window.WsCards, WN = window.WsWebNative;
  if (!cards || !root.hasAttribute("data-sysopen")) return;
  var KIND = "web", hooks = {}, ui = {}, sessionActive = true, globalCards = [];
  // BASE is the body's base height in px. The byte limits are the inbox's
  // (wsinbox): a message over one is refused whole, so every value the
  // card hands the composer stays within them.
  var BASE = 420, URL_BYTES = 2048, SELECTOR_BYTES = 512, TEXT_BYTES = 1024, LINE_BYTES = 1024, LINES = 50;
  // SETTLE is how long after the frame's load the card waits for the
  // wrapper's frame message before it takes the load for a failed one, in ms.
  var SETTLE = 150, READY_WAIT = 8000;

  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function rid() { return hooks.rid || root.getAttribute("data-rid") || ""; }
  function ridFor(card) { return card && card._global ? "host0" : rid(); }
  function isActive(card) { return card && card.w && !card.w.dead && (card._global ? true : sessionActive); }
  function toast(s) { if (hooks.toast) hooks.toast(s); }
  function toastFor(card, s) {
    if (card && card._global && typeof card.toast === "function") card.toast(s);
    else toast(s);
  }
  function hostPost(route, body, done) {
    if (typeof fetch !== "function") { done(false, wsT("js.post.nobrowser")); return; }
    fetch("/s/host0/" + route, {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (r) {
      return r.text().then(function (s) {
        if (!r.ok) { done(false, (s || "").trim() || "HTTP " + r.status); return; }
        var v = {};
        try { v = JSON.parse(s); } catch (e) { v = {}; }
        done(true, v);
      }, function () { done(false, wsT("js.post.unreachable")); });
    }, function () { done(false, wsT("js.post.unreachable")); });
  }
  function postFor(card, route, body, done) {
    if (card && card._global) {
      if (typeof card.post === "function") card.post(route, body, done);
      else hostPost(route, body, done);
      return true;
    }
    if (!hooks.post) return false;
    hooks.post(route, body, done);
    return true;
  }
  function saveCard(card) {
    if (typeof card.save === "function") card.save();
    if (card._global && card.data && card.data.url) {
      if (typeof card.onNavigate === "function") card.onNavigate(card.data.url);
      if (typeof card.onUpdate === "function") card.onUpdate({ url: card.data.url });
    }
  }
  function str(v) { return typeof v === "string" ? v : ""; }
  function baseName(p) { var s = p.replace(/[\\/]+$/, ""); return s.slice(Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\")) + 1) || p; }

  // UTF-8 length, and a cut to at most max bytes that never splits a code
  // point (a lone surrogate counts as the 3-byte replacement character it
  // becomes on the server).
  function width(s, i) {
    var c = s.charCodeAt(i);
    if (c < 0x80) return 1;
    if (c < 0x800) return 2;
    if (c >= 0xd800 && c < 0xdc00 && i + 1 < s.length && (s.charCodeAt(i + 1) & 0xfc00) === 0xdc00) return 4;
    return 3;
  }
  function bytes(s) {
    var n = 0;
    for (var i = 0; i < s.length; i++) { var w = width(s, i); n += w; if (w === 4) i++; }
    return n;
  }
  function cut(s, max) {
    var n = 0;
    for (var i = 0; i < s.length; i++) {
      var w = width(s, i);
      if (n + w > max) return s.slice(0, i);
      n += w;
      if (w === 4) i++;
    }
    return s;
  }
  function oneLine(s) { return s.replace(/[\r\n]+/g, " "); }

  // --- targets --------------------------------------------------------------------
  function parse(href) {
    try { return new URL(href); } catch (e) { return null; }
  }
  function defaultPort(u) { return u.port || (u.protocol === "https:" ? "443" : "80"); }
  function loopbackHost(h) { h = h.toLowerCase(); return h === "localhost" || h === "127.0.0.1" || h === "[::1]"; }
  // originKey is a URL's origin with its port made explicit, as the
  // registration route writes a dev target's base.
  function originKey(u) { return u.protocol + "//" + u.hostname.toLowerCase() + ":" + defaultPort(u); }
  // localLink reports a link a click opens in a web card: http or https on
  // localhost, 127.0.0.1, or [::1] exactly, and not this page's own port
  // (the dashboard), which keeps the ordinary link behaviour.
  function localLink(href) {
    var u = parse(str(href));
    if (!u || (u.protocol !== "http:" && u.protocol !== "https:") || u.username || u.password || !loopbackHost(u.hostname)) return false;
    var here = location.port || (location.protocol === "https:" ? "443" : "80");
    return defaultPort(u) !== here;
  }
  // target reads what the "+ Web" input or a card's address bar holds: an
  // http(s) URL, or a bare loopback host and port, is a dev server's page
  // ({url}); anything else is a workspace path ({path}).
  function target(text) {
    var s = str(text).trim();
    if (!s) return null;
    if (/^https?:\/\//i.test(s)) return { url: s };
    if (/^(localhost|127\.0\.0\.1|\[::1\]):[0-9]+(?:[\/?#]|$)/i.test(s)) return { url: "http://" + s };
    return { path: s };
  }
  function sameTarget(a, b) { return a.url ? a.url === b.url : !!a.path && a.path === b.path; }

  // Only the top dashboard has a preload. The session can use that window's
  // bridges directly, without a message relay or exposing IPC to subframes.
  function dashboardHost() {
    try {
      if (window.top && window.top.location.origin === location.origin) return window.top;
    } catch (e) { /* inaccessible parent */ }
    return window;
  }
  function desktop() {
    var host = dashboardHost(), caps = window.WsDesktopCaps.forWindow(host);
    // The user agent also covers the interval before a late preload declares
    // capabilities. It can require verification, never grant it.
    if (caps.present()) {
      if (caps.shell() !== "electron") return null;
    } else if (!host.werkschaftWebcard && !/Electron\//i.test(window.navigator?.userAgent)) {
      try { if (host.__wsDesktopCaps?.shell !== "electron") return null; }
      catch (e) { /* inaccessible declaration cannot grant admission */ }
    }
    return { host: host, bridge: caps.webcard() };
  }
  // A newly opened tab can inherit sessionStorage from its opener. Only a
  // reload reuses that nonce. Session frames share the top document's value
  // across SPA remounts, independently of the saved board record.
  function instanceID(card) {
    var host = dashboardHost(), key = "ws.dashboard.webcard.tab";
    if (!host.__wsWebcardTab) {
      var nonce;
      try {
        if (host.performance.getEntriesByType("navigation")[0]?.type === "reload") nonce = host.sessionStorage.getItem(key);
      } catch (e) { /* storage unavailable */ }
      if (!/^[a-f0-9]{32}$/.test(nonce)) nonce = window.crypto.randomUUID().replace(/-/g, "");
      host.__wsWebcardTab = nonce;
      try { host.sessionStorage.setItem(key, nonce); } catch (e) { /* page memory only */ }
    }
    var id = host.__wsWebcardTab + "_" + ridFor(card) + "_" + card.id;
    return card.id && /^[A-Za-z0-9_-]{1,128}$/.test(id) ? id : window.crypto.randomUUID();
  }
  function proxyOrigin(value, host) {
    var u = parse(str(value));
    return !!u && u.origin === value && u.protocol === "http:" && u.hostname === host &&
      Number(u.port) > 0 && u.port !== location.port;
  }
  function registration(v, payload) {
    if (!v || !/^[A-Za-z0-9_-]{1,128}$/.test(str(v.id)) || v.kind !== (payload.url ? "dev" : "static") ||
        typeof v.base !== "string" || !/^\/(?![\/\\])/.test(str(v.path))) return null;
    var reg = { id: v.id, kind: v.kind, base: v.base };
    reg.outside = v.kind === "static" && /^(?:[a-z]:)?[\/\\]/i.test(v.base);
    if (!("origin" in v || "origin_host" in v || "card_instance_id" in v)) return reg.outside ? null : reg;
    if (!/^[a-f0-9]{24}$/.test(v.id) || v.card_instance_id !== payload.card_instance_id ||
        !loopbackHost(location.hostname)) return null;
    if (v.kind === "dev") {
      var target = parse(payload.url);
      if (!target || !localLink(payload.url) || originKey(target) !== v.base) return null;
    }
    var host = reg.outside ? v.id + ".localhost" : location.hostname;
    if (v.origin_host !== (host === "[::1]" ? "::1" : host) || !proxyOrigin(v.origin, host)) return null;
    reg.origin = v.origin;
    return reg;
  }
  function pair(reg) { return { id: reg.id, origin: reg.origin }; }

  // pageURL is the address a pick or a console block names for the page at
  // p (its path, search, and hash on the proxy origin): a dev server's page
  // is its own URL; a static page is its workspace path, the registered
  // directory (relative to the session root) and the decoded file path. A
  // decoded name holding a control character or a ".." step stays encoded:
  // the page posts the path, and an encoded "%2F.." must not climb out of
  // the registered directory once decoded.
  function pageURL(w, p) {
    if (!w.reg) return "";
    if (w.reg.kind === "dev") return cut(oneLine(w.reg.base + p), URL_BYTES);
    // Composer references can leave this device. Keep the local mount path
    // out of them, even when the site navigates to a top-level file.
    if (w.reg.outside) return cut(oneLine(w.reg.origin + p), URL_BYTES);
    var m = /^([^?#]*)(.*)$/.exec(p), name = m[1].replace(/^\//, "");
    try {
      var d = decodeURIComponent(name);
      if (!/[\x00-\x1f\x7f]/.test(d) && !/(^|[\/\\])\.\.([\/\\]|$)/.test(d)) name = d;
    } catch (e) { /* kept encoded */ }
    return cut(oneLine((w.reg.base ? w.reg.base + "/" : "") + name + m[2]) || ".", URL_BYTES);
  }
  // record is the card's record for the page at p: a dev page's URL; a
  // static page's workspace path when it is a file at the top of the
  // registered directory (a deeper one would register a narrower directory
  // on restore, on another proxy origin), else null (the record stays).
  // The decoded name must still be one file name: the page posts the path,
  // and a "..%2Fother%2Fx.html" would otherwise point the restored card at
  // another file of the root.
  function record(w, p) {
    if (w.reg.kind === "dev") return { url: pageURL(w, p) };
    if (w.reg.outside) return null;
    var name = /^\/([^?#\/]+)(?:[?#]|$)/.exec(p), d;
    if (!name) return null;
    try { d = decodeURIComponent(name[1]); } catch (e) { return null; }
    if (/[\/\\\x00-\x1f\x7f]/.test(d) || d === "." || d === "..") return null;
    return { path: pageURL(w, "/" + name[1]) };
  }

  // --- the card ---------------------------------------------------------------------
  function head(card) {
    var w = card.w, d = card.data, name = "";
    if (w.reg && w.reg.kind === "dev") { var b = parse(w.reg.base); name = b ? b.host : w.reg.base; }
    else if (d.url) { var u = parse(d.url); name = u ? u.host : d.url; }
    else name = baseName(d.path || "");
    var meta = { icon: "globe", name: name, sub: w.cur && w.reg ? pageURL(w, w.cur) : d.url || d.path || "", badge: wsT("js.web.kind") };
    if (typeof card.title === "function") card.title(meta);
    else if (typeof card.setTitle === "function") card.setTitle(meta.name || meta.sub || "");
  }
  // paint draws the card's own state: the address bar (unless it is being
  // edited), the pick toggle and attach button (usable once the current
  // page's script answered), the error badge, and the note.
  function paint(card) {
    var w = card.w, here = w.cur && w.reg ? pageURL(w, w.cur) : card.data.url || card.data.path || "";
    if (w.reg && w.reg.outside) here = card.data.path;
    var ext = !!(w.ext && w.ext.on);
    if (ext) here = w.ext.url || here;
    if (!w.keepAddress && doc.activeElement !== w.bar) w.bar.value = here;
    w.frame.title = here;
    if (w.pick) {
      var off = wsT("js.web.unavailable");
      w.pick.disabled = w.att.disabled = !w.ready;
      w.pick.title = w.ready ? wsT("js.web.pick") : off;
      w.pick.setAttribute("aria-label", w.pick.title);
      w.pick.setAttribute("aria-pressed", String(!!w.picking));
      w.att.title = w.ready ? wsT("js.web.attach") : off;
      w.att.setAttribute("aria-label", w.att.title);
      w.badge.hidden = !w.errors;
      w.badge.textContent = w.errors > 99 ? "99+" : String(w.errors);
    }
    w.tab.disabled = ext && w.ext.c && w.ext.c.cardKey ? !w.ext.live() : !tabHref(card);
    w.tab.title = ext ? wsT("js.web.native.system") : wsT("js.web.tab");
    w.tab.setAttribute("aria-label", w.tab.title);
    head(card);
  }
  function note(card, text) {
    card.w.note.textContent = text || "";
    card.w.note.hidden = !text;
  }
  function send(card, m) {
    var win = card.w.frame.contentWindow;
    if (win) win.postMessage(m, location.origin);
  }
  function cancelWait(w) {
    if (w.settle) clearTimeout(w.settle);
    if (w.diagnostic) clearTimeout(w.diagnostic);
    w.settle = w.diagnostic = 0;
    if (w.cancelBridge) w.cancelBridge();
  }
  function begin(card) {
    var w = card.w;
    cancelWait(w);
    w.want = w.ready = w.picking = w.armed = w.asked = false;
    w.proxy = "";
    w.refresh = w.pending = null;
    w.turn++;
    return w.turn;
  }
  function current(card, w, turn) {
    return card.w === w && w.turn === turn && !w.dead && !w.release && !card.disposed;
  }
  // Admission is required even when reusing a dev registration for a
  // different page. A verified origin may have expired since the last load.
  function admit(card, navigate) {
    var w = card.w, turn = w.turn, reg = w.reg, shell = desktop();
    if (!shell) { navigate(); return; }
    if (!reg.origin) { fail(card, wsT("js.web.shell")); return; }
    if (!shell.bridge) {
      note(card, wsT("js.web.shell"));
      function ready() {
        if (!current(card, w, turn) || !desktop()?.bridge) return;
        w.cancelBridge();
        admit(card, navigate);
      }
      shell.host.addEventListener("werkschaft-webcard-ready", ready);
      w.cancelBridge = function () {
        shell.host.removeEventListener("werkschaft-webcard-ready", ready);
        w.cancelBridge = null;
      };
      return;
    }
    verify(shell.bridge, reg).then(function (ok) {
      if (!current(card, w, turn)) return;
      if (ok && desktop()?.bridge === shell.bridge) navigate();
      else fail(card, wsT("js.web.shell"));
    });
  }
  async function verify(bridge, reg) {
    try { return await bridge.admit(pair(reg)) === true; }
    catch (e) { return false; }
  }
  function refresh(card) {
    var w = card.w, turn = w.turn, shell = desktop();
    if (!shell || w.refresh) return;
    w.refresh = verify(shell.bridge, w.reg).then(function (ok) {
      if (!current(card, w, turn)) return;
      w.refresh = null;
      if (!ok) fail(card, wsT("js.web.shell"));
    });
  }
  // register asks the registration route for the card's target (or t, a
  // new one, which becomes the record once it is taken) and loads the
  // page it answers; again (a reload or a retry) keeps the page the card
  // shows while the registration is the same. A refusal shows in the card
  // instead of the page.
  function register(card, t, again) {
    var w = card.w;
    if (!isActive(card)) return;
    w.keepAddress = false;
    var turn = begin(card), want = t || card.data;
    if (card._global && (!want || !want.url)) {
      fail(card, wsT("js.web.failed", wsT("js.pins.launch.web.url_only")));
      return;
    }
    if (want.url && WN && w.ext && WN.external(want.url)) {
      if (w.leave) window.removeEventListener("pagehide", w.leave);
      w.leave = null;
      w.reg = null;
      w.cur = "";
      w.frame.hidden = true;
      w.frame.src = "about:blank";
      if (t) { card.data = { url: want.url }; saveCard(card); }
      w.ext.show(want.url);
      paint(card);
      return;
    }
    // A deliberate change of mode abandons this key even if the child
    // already retired. Frame disposal still uses stop(card, false).
    if (w.ext && w.ext.on) { w.ext.stop(true); paint(card); }
    note(card, "");
    if (!w.leave) {
      w.leave = function (event) { if (!event.persisted && card.w === w) stop(card, false); };
      window.addEventListener("pagehide", w.leave);
    }
    var payload = want.url ? { url: want.url } : { path: want.path };
    payload.card_instance_id = w.instance;
    w.pending = payload;
    if (payload.path) w.registering++;
    postFor(card, "web", payload, function (ok, v) {
      var reg = ok && registration(v, payload);
      if (payload.path) {
        w.registering--;
        if (w.release) {
          release(w, reg);
          return;
        }
      }
      if (!current(card, w, turn)) return;
      w.pending = null;
      if (!reg) {
        fail(card, ok ? wsT("js.web.lost") : wsT("js.web.failed", str(v)));
        return;
      }
      var p = again && w.reg && w.reg.id === reg.id && w.cur ? w.cur : v.path;
      w.reg = reg;
      if (t) {
        card.data = want.url ? { url: want.url } : { path: want.path };
        saveCard(card);
      }
      load(card, p);
    });
  }
  // fail shows text in place of the page.
  function fail(card, text) {
    var w = card.w;
    cancelWait(w);
    w.want = false;
    w.ready = w.picking = w.armed = w.asked = false;
    w.frame.hidden = true;
    if (w.frame.parentNode) w.frame.remove();
    note(card, text);
    paint(card);
  }
  function makeFrame(card) {
    var frame = mk("iframe", "wc-frame");
    frame.addEventListener("load", function () {
      if (card.w.frame === frame) loaded(card);
    });
    return frame;
  }
  // Every modern navigation has a fresh source window. A late ready or
  // gone from the previous document cannot affect this registration.
  function load(card, p) {
    var w = card.w, reg = w.reg;
    w.cur = p;
    w.framed = false;
    w.errors = 0;
    if (w.frame.parentNode && reg.origin) {
      w.frame.remove();
      w.frame = makeFrame(card);
    }
    paint(card);
    admit(card, function () {
      var src = "/s/" + encodeURIComponent(w.rid) + "/web/" + encodeURIComponent(reg.id) + "?p=" + encodeURIComponent(p);
      if (reg.origin) src += "&card_instance_id=" + encodeURIComponent(w.instance) + "&origin=" + encodeURIComponent(reg.origin);
      w.want = true;
      note(card, "");
      w.frame.hidden = false;
      w.frame.src = src;
      if (!w.frame.parentNode) card.body.appendChild(w.frame);
    });
  }
  // retry registers again, once, when the wrapper says its registration is
  // gone or did not come up at all (a daemon restart); a second failure in
  // a row shows in the card. A wrapper that comes up resets it.
  function retry(card) {
    var w = card.w;
    if (w.retried) {
      note(card, wsT("js.web.lost"));
      return;
    }
    w.retried = true;
    register(card, null, true);
  }
  // loaded checks, SETTLE after the frame's load, that the wrapper came up.
  // A load since then owns the frame flag, so this check stands down: it
  // would take that load's flag and leave its check none, which registers
  // again and reloads the page.
  function loaded(card) {
    var w = card.w, turn = w.turn;
    if (w.dead || !w.want) return;
    if (w.settle) clearTimeout(w.settle);
    w.settle = setTimeout(function () {
      if (!current(card, w, turn) || !w.want) return;
      w.settle = 0;
      if (!w.framed) retry(card);
      w.framed = false;
    }, SETTLE);
  }
  function reload(card) {
    if (!isActive(card) || card.disposed) return false;
    var w = card.w;
    if (w.ext && w.ext.on && w.ext.live()) w.ext.reload();
    else register(card, null, true);
    return true;
  }
  function reloadButton(card) {
    var ext = card.w.ext;
    if (ext && ext.c && ext.c.cardKey && ext.loading) ext.c.stop();
    else reload(card);
  }
  function tabHref(card) {
    var w = card.w;
    if (w.reg && w.reg.kind === "static") return w.proxy && w.cur ? w.proxy + w.cur : "";
    return card.data.url || "";
  }
  function openTab(card) {
    var href = tabHref(card);
    var ext = card.w.ext;
    if (ext && ext.c && ext.c.cardKey) { ext.system(); return; }
    if (href) window.open(href, "_blank", "noopener");
  }
  function togglePick(card) {
    var w = card.w;
    if (!w.ready) return;
    w.armed = !w.picking;
    send(card, { wsWeb: "pick", on: w.armed });
  }
  function attach(card) {
    var w = card.w;
    if (!w.ready) return;
    w.asked = true;
    send(card, { wsWeb: "attach" });
  }
  // go opens what the address bar holds: a page on the dev server the card
  // shows only moves the wrapper; anything else registers again.
  function go(card) {
    var w = card.w;
    if (!isActive(card)) return;
    var t = target(w.bar.value);
    if (!t) { paint(card); return; }
    if (card._global && !t.url) {
      note(card, wsT("js.web.failed", wsT("js.pins.launch.web.url_only")));
      return;
    }
    if (t.url && w.reg && w.reg.kind === "dev") {
      var u = parse(t.url), b = parse(w.reg.base);
      if (u && b && originKey(u) === originKey(b)) {
        begin(card);
        card.data = { url: t.url };
        saveCard(card);
        load(card, u.pathname + u.search + u.hash);
        return;
      }
    }
    register(card, t);
  }

  // take handles a message from the card's own frame.
  function take(card, m) {
    var w = card.w, type = m.wsWeb;
    if (!w.want || !w.reg || w.release || card.disposed) return;
    if (type === "frame") {
      if (w.reg.origin ? m.proxy !== w.reg.origin :
          !loopbackHost(location.hostname) || !proxyOrigin(m.proxy, location.hostname)) return;
      w.proxy = m.proxy;
      w.framed = true;
      w.retried = false;
      note(card, "");
      if (w.reg.origin && !w.ready && !w.diagnostic) {
        var turn = w.turn;
        w.diagnostic = setTimeout(function () {
          if (!current(card, w, turn) || w.ready || !w.want) return;
          w.diagnostic = 0;
          note(card, wsT(desktop() ? "js.web.shell" : w.reg.outside ? "js.web.resolve" : "js.web.lost"));
        }, READY_WAIT);
      }
      paint(card);
    } else if (type === "beat") {
      if (w.reg.origin && m.proxy === w.reg.origin && w.proxy === m.proxy) refresh(card);
    } else if (type === "gone") {
      retry(card);
    } else if (type === "ready") {
      var p = str(m.path);
      if (p.charAt(0) !== "/" || (w.reg.origin && !w.proxy)) return;
      if (w.diagnostic) clearTimeout(w.diagnostic);
      w.diagnostic = 0;
      note(card, "");
      w.cur = p;
      w.ready = true;
      w.picking = w.armed = w.asked = false;
      w.errors = 0;
      var r = w.reg && record(w, p);
      if (r && !sameTarget(r, card.data)) {
        card.data = r;
        saveCard(card);
      }
      paint(card);
    } else if (type === "picking") {
      w.picking = m.on === true;
      if (!w.picking) w.armed = false;
      paint(card);
    } else if (type === "pick") {
      var sel = str(m.selector), path = str(m.path);
      if (card._global || !w.armed || !sel.trim() || bytes(sel) > SELECTOR_BYTES || /[\r\n]/.test(sel) || path.charAt(0) !== "/") return;
      w.armed = false;
      if (hooks.addPick) hooks.addPick({ url: pageURL(w, path), selector: sel.trim(), text: cut(oneLine(str(m.text)).trim(), TEXT_BYTES) });
    } else if (type === "errors") {
      var n = m.count;
      if (typeof n !== "number" || !(n >= 0) || n !== Math.floor(n)) return;
      w.errors = n;
      paint(card);
    } else if (type === "console") {
      if (card._global || !w.asked || str(m.path).charAt(0) !== "/") return;
      w.asked = false;
      var lines = (Array.isArray(m.lines) ? m.lines : []).filter(function (l) { return typeof l === "string"; }).map(function (l) {
        return cut(oneLine(l), LINE_BYTES);
      }).filter(function (l) { return l.trim(); }).slice(-LINES);
      w.errors = 0;
      paint(card);
      if (!lines.length) toastFor(card, wsT("js.web.noerrors"));
      else if (hooks.addConsole) hooks.addConsole({ url: pageURL(w, m.path), lines: lines });
    }
  }
  window.addEventListener("message", function (e) {
    var m = e.data;
    if (e.origin !== location.origin || !e.source || !m || typeof m !== "object" || typeof m.wsWeb !== "string") return;
    var all = cards.list(KIND).concat(globalCards);
    var card = all.filter(function (c) { return c.w && !c.w.dead && c.w.frame.contentWindow === e.source; })[0];
    if (card) take(card, m);
  });

  function build(card) {
    var w = card.w = { turn: 0, reg: null, cur: "", proxy: "", errors: 0,
      rid: ridFor(card), instance: instanceID(card), post: hooks.post, registering: 0 };
    card.body.textContent = "";
    var bar = mk("div", "wc-bar");
    w.bar = mk("input", "fpin wc-url");
    w.bar.type = "text";
    w.bar.spellcheck = false;
    w.bar.setAttribute("autocomplete", "off");
    w.bar.setAttribute("aria-label", wsT("js.web.bar"));
    bar.appendChild(w.bar);
    w.note = mk("div", "wc-note");
    w.note.setAttribute("role", "alert");
    w.note.hidden = true;
    w.frame = makeFrame(card);
    [bar, w.note].forEach(function (n) { card.body.appendChild(n); });
    if (!card._global) folderDrop(card.el || card.body, card);
    w.bar.addEventListener("keydown", function (e) {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); w.keepAddress = false; go(card); }
      else if (e.key === "Escape") { e.preventDefault(); w.keepAddress = false; w.bar.blur(); paint(card); }
    });
    w.bar.addEventListener("blur", function (e) {
      // Zoom moves focus off the input and repaints on every state reply.
      // Leave an unfinished address and its selection intact across both.
      var zoom = w.ext && w.ext.c && w.ext.c.zoom;
      w.keepAddress = !!(zoom && zoom.ui.contains(e.relatedTarget) && w.bar.value !== w.ext.url);
      paint(card);
    });
    // Pick and attach go to the composer: a page without one (or a global
    // panel surviving across session swaps) gets neither.
    var hasComposer = !card._global && !!hooks.addPick;
    var acts = [];
    if (hasComposer) {
      acts.push({ icon: "square-mouse-pointer", title: wsT("js.web.pick"), cls: "wc-pick", run: togglePick });
      acts.push({ icon: "bug", title: wsT("js.web.attach"), cls: "wc-att", run: attach });
    }
    acts.push({ icon: "refresh-cw", title: wsT("js.web.reload"), run: reloadButton });
    acts.push({ icon: "external-link", title: wsT("js.web.tab"), cls: "wc-tab", run: openTab });
    var btns;
    if (typeof card.actions === "function") {
      btns = card.actions(acts) || [];
    } else {
      btns = acts.map(function (act) {
        var b = mk("button", "ibtn" + (act.cls ? " " + act.cls : ""));
        b.type = "button";
        b.innerHTML = cards.icon(act.icon);
        b.title = act.title;
        b.setAttribute("aria-label", act.title);
        b.addEventListener("click", function () { act.run(card); });
        bar.appendChild(b);
        return b;
      });
    }
    if (hasComposer) {
      w.pick = btns[0];
      w.att = btns[1];
      w.badge = mk("span", "wc-badge");
      w.badge.setAttribute("aria-hidden", "true");
      w.badge.hidden = true;
      w.att.appendChild(w.badge);
      // Escape inside the page ends pick mode there; focus left on the
      // toggle (it was just clicked) ends it here, before a maximized
      // card's Escape takes the key.
      w.pick.addEventListener("keydown", function (e) {
        if (e.key !== "Escape" || !(w.picking || w.armed)) return;
        e.preventDefault();
        w.armed = false;
        send(card, { wsWeb: "pick", on: false });
      });
    }
    w.reload = btns[btns.length - 2];
    w.tab = btns[btns.length - 1];
    if (WN) {
      w.ext = WN.view({
        actions: { reload: w.reload, tab: w.tab, pick: w.pick, att: w.att },
        row: bar,
        bar: w.bar,
        body: card.body,
        note: function (text) { if (!w.dead) note(card, text); },
        saved: function (url) {
          if (w.dead || card.data.url === url) return;
          w.keepAddress = false;
          card.data = { url: url };
          saveCard(card);
        },
        paint: function () { if (!w.dead) paint(card); }
      });
    }
    paint(card);
    register(card);
  }

  // Card.close is synchronous and also runs during promotion. Only a guard
  // with a user opener may authorize removed to release this instance.
  var guards = new WeakMap();
  function closing(card, opener) {
    var w = card.w;
    if (!opener) { guards.delete(card); return true; }
    if (card._global || !(card.data.path || w?.pending?.path)) return true;
    var existing = guards.get(card);
    if (existing && existing.owner === w && existing.turn === w?.turn) return existing.promise;
    var guard = { confirmed: false, owner: w, turn: w?.turn };
    guards.set(card, guard);
    guard.promise = window.wsConfirm(wsT("js.web.close.confirm"), { opener: opener }).then(function (accepted) {
      if (guards.get(card) !== guard) return false;
      if (!accepted || card.disposed || card.w !== w || w?.dead ||
          w?.turn !== guard.turn || !(card.data.path || w?.pending?.path)) {
        guards.delete(card);
        return false;
      }
      guard.confirmed = true;
      return true;
    });
    return guard.promise;
  }
  function removed(card) {
    var guard = guards.get(card), w = card.w;
    guards.delete(card);
    if (!guard?.confirmed || !w || w.dead || card._global || guard.owner !== w || guard.turn !== w.turn) return;
    w.release = new Map();
    release(w, w.reg);
  }
  // A close can race registration, including a reload of the same lease.
  // Drain outstanding replies before unregistering each static ID once.
  function release(w, reg) {
    if (reg && reg.origin && reg.kind === "static") {
      if (!w.release.has(reg.id)) w.release.set(reg.id, new Set());
      w.release.get(reg.id).add(reg.origin);
    }
    if (w.registering) return;
    w.release.forEach(function (origins, id) {
      var route = "web/" + encodeURIComponent(id) + "/unregister";
      // The dashboard post hook reads the live session ID. Pin the route
      // explicitly when a reply outlives the originating session.
      if (w.rid !== rid()) route = "/s/" + encodeURIComponent(w.rid) + "/" + route;
      w.post(route, { card_instance_id: w.instance }, async function () {
        var bridge = desktop()?.bridge;
        // Racing replies can name the same ID before and after a rebind.
        if (!bridge) return;
        for (var origin of origins) {
          try { await bridge.revoke({ id: id, origin: origin }); }
          catch (e) { /* the shell also expires unrefreshed admissions */ }
        }
      });
    });
    w.release.clear();
  }
  function stop(card, terminal) {
    var w = card.w;
    if (!w || w.dead) return;
    guards.delete(card);
    cancelWait(w);
    if (w.leave) window.removeEventListener("pagehide", w.leave);
    w.dead = true;
    w.turn++;
    w.want = w.ready = w.picking = w.armed = w.asked = false;
    if (w.ext) w.ext.stop(terminal === true);
    w.frame.src = "about:blank";
  }
  cards.register(KIND, {
    base: BASE,
    open: build,
    closing: closing,
    removed: removed,
    close: function (card) { stop(card, true); },
    dispose: stop
  });

  // Folder bridges live on the dashboard, never on the proxied page.
  function folderHost() {
    var mode = root.getAttribute("data-mode");
    if (!sessionActive || !hooks.rid || hooks.rid !== root.getAttribute("data-rid") ||
        (mode !== "live" && mode !== "board") || root.hasAttribute("data-worktree") ||
        root.getAttribute("data-sysopen") !== "1" || root.hasAttribute("data-login-gate")) return null;
    var host = dashboardHost();
    if (host !== window.top || host.document.documentElement.hasAttribute("data-login-gate")) return null;
    return host;
  }
  function picker() {
    var host = folderHost();
    return host && window.WsDesktopCaps.forWindow(host).folderPicker();
  }
  function syncPicker() {
    if (picker()) {
      if (!ui.folder.parentNode) ui.row.appendChild(ui.folder);
    } else if (ui.folder.parentNode) ui.folder.remove();
  }
  function stopPicker() {
    ui.picking = null;
    if (!ui.host) return;
    ui.host.removeEventListener("werkschaft-folder-picker-ready", syncPicker);
    window.removeEventListener("pagehide", pickerPageHide);
    ui.host = null;
  }
  function pickerPageHide(e) {
    ui.picking = null;
    if (!e.persisted) stopPicker();
  }
  function watchPicker() {
    stopPicker();
    ui.host = folderHost();
    if (ui.host) {
      ui.host.addEventListener("werkschaft-folder-picker-ready", syncPicker);
      window.addEventListener("pagehide", pickerPageHide);
    }
    syncPicker();
  }
  async function pickFolder() {
    var bridge = picker(), session = hooks;
    if (!bridge || ui.pop.hidden || ui.picking) return;
    var request = ui.picking = {}, result;
    // Keep the native call in the click's user activation.
    try { result = await bridge.pick(); }
    catch (e) { /* the typed address remains available */ }
    if (request !== ui.picking) return;
    ui.picking = null;
    if (session !== hooks || picker() !== bridge || result?.canceled !== false || !str(result.path)) return;
    closePop(false);
    open({ path: result.path });
  }
  function folderDrop(zone, card) {
    var w = card && card.w, drag;
    function bridge(e) {
      var items = e.dataTransfer?.items;
      if (e.defaultPrevented || items?.length !== 1 || items[0].kind !== "file" || items[0].type ||
          window.WsFilesDnd?.nativePaths() || (drag && drag.rid !== rid()) ||
          (card && (!current(card, w, drag ? drag.turn : w.turn) || w.rid !== rid()))) return null;
      var host = folderHost();
      if (!host) return null;
      var caps = window.WsDesktopCaps.forWindow(host);
      if (caps.shell() !== "electron" || !caps.has("folder-drop.v1")) return null;
      var drop = host.werkschaftFolderDrop;
      return typeof drop?.pathFor === "function" ? drop : null;
    }
    // Drag events in the page iframe do not bubble to the session. Once a
    // possible folder enters the card chrome, keep the drop on that card.
    function restore() {
      if (drag && w) w.frame.style.pointerEvents = "";
      drag = null;
    }
    function over(e) {
      if (!bridge(e)) return;
      if (!drag) drag = { rid: rid(), turn: w?.turn };
      if (w && w.frame.style.pointerEvents !== "none") w.frame.style.pointerEvents = "none";
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
    }
    zone.addEventListener("dragenter", over);
    zone.addEventListener("dragover", over);
    zone.addEventListener("dragleave", function (e) {
      if (!zone.contains(e.relatedTarget)) restore();
    });
    zone.addEventListener("dragend", restore);
    zone.addEventListener("drop", function (e) {
      var drop = bridge(e), path;
      restore();
      if (!drop) return;
      try {
        var item = e.dataTransfer.items[0];
        if (!item.webkitGetAsEntry()?.isDirectory) return;
        var file = item.getAsFile();
        if (file) path = str(drop.pathFor(file));
      } catch (err) { return; }
      if (!path) return;
      e.preventDefault();
      if (card) register(card, { path: path });
      else { closePop(false); open({ path: path }); }
    });
  }

  // --- the toolbar's web button and URL/path popover --------------------------------
  // The button lives in the toolbar's #board-web-slot, right after the
  // terminal slot (Decision 41). The popover opens below the button.
  function closePop(refocus) {
    if (!ui.pop || ui.pop.hidden) return;
    ui.pop.hidden = true;
    ui.picking = null;
    ui.btn.setAttribute("aria-expanded", "false");
    if (refocus) ui.btn.focus();
  }
  function placePop() {
    var pop = ui.pop;
    var bounds = { left: 8, right: window.innerWidth - 8, top: 8, bottom: window.innerHeight - 8 };
    var col = ui.col && ui.col.getClientRects().length ? ui.col.getBoundingClientRect() : null;
    if (col) {
      bounds.left = Math.max(bounds.left, col.left + 8);
      bounds.right = Math.min(bounds.right, col.right - 8);
      bounds.top = Math.max(bounds.top, col.top + 8);
      bounds.bottom = Math.min(bounds.bottom, col.bottom - 8);
    }
    pop.style.right = ""; pop.style.left = "0px"; pop.style.top = "0px"; pop.style.maxHeight = "";
    pop.style.maxWidth = Math.max(0, bounds.right - bounds.left) + "px";
    var pb = pop.getBoundingClientRect(), bb = ui.btn.getBoundingClientRect();
    var left = bb.left, right = left + pb.width;
    var top = Math.max(bounds.top, Math.min(bb.bottom + 4, bounds.bottom - 72));
    if (right > bounds.right) left -= right - bounds.right;
    if (left < bounds.left) left = bounds.left;
    // The zero-offset rectangle gives the positioned toolbar slot's origin.
    pop.style.left = (left - pb.left) + "px"; pop.style.top = (top - pb.top) + "px";
    pop.style.maxHeight = Math.max(0, bounds.bottom - top) + "px";
  }
  function openPop() {
    syncPicker();
    ui.in.value = "";
    ui.pop.hidden = false;
    placePop();
    ui.btn.setAttribute("aria-expanded", "true");
    ui.in.focus();
  }
  function button() {
    var slot = doc.getElementById("board-web-slot");
    if (!slot) return;
    ui.btn = mk("button", "board-action wnew");
    ui.btn.type = "button";
    ui.btn.innerHTML = cards.icon("globe");
    ui.btn.appendChild(mk("span", "board-label", wsT("js.web.new")));
    ui.btn.title = wsT("js.web.new.title");
    ui.btn.setAttribute("aria-label", wsT("js.web.new"));
    ui.btn.setAttribute("aria-haspopup", "dialog");
    ui.btn.setAttribute("aria-expanded", "false");
    slot.appendChild(ui.btn);
    var pop = ui.pop = mk("div", "tpop wpop");
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", wsT("js.web.pop.label"));
    pop.hidden = true;
    pop.appendChild(mk("div", "lb", wsT("js.web.pop.label")));
    var row = ui.row = mk("div", "tprow");
    ui.in = mk("input", "fpin");
    ui.in.type = "text";
    ui.in.spellcheck = false;
    ui.in.setAttribute("autocomplete", "off");
    ui.in.placeholder = wsT("js.web.pop.placeholder");
    ui.in.setAttribute("aria-label", wsT("js.web.pop.placeholder"));
    ui.go = mk("button", "btn pr", wsT("js.web.pop.open"));
    ui.go.type = "button";
    row.appendChild(ui.in);
    row.appendChild(ui.go);
    pop.appendChild(row);
    slot.appendChild(pop);
    ui.folder = mk("button", "ibtn wc-folder");
    ui.folder.type = "button";
    ui.folder.innerHTML = cards.icon("folder-open");
    ui.folder.title = wsT("js.web.folder");
    ui.folder.setAttribute("aria-label", ui.folder.title);
    ui.folder.addEventListener("click", pickFolder);
    folderDrop(slot);

    ui.btn.addEventListener("click", function () { if (pop.hidden) openPop(); else closePop(true); });
    ui.go.addEventListener("click", function () {
      var t = target(ui.in.value);
      if (!t) { ui.in.focus(); return; }
      closePop(false);
      open(t);
    });
    ui.in.addEventListener("keydown", function (e) {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); ui.go.click(); }
    });
    pop.addEventListener("keydown", function (e) {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closePop(true); }
    });
    doc.addEventListener("mousedown", function (e) {
      if (!pop.hidden && !pop.contains(e.target) && !ui.btn.contains(e.target)) closePop(false);
    }, true);
  }

  // open shows t ({url} or {path}) in a web card: the card already on that
  // target registers and loads again, else a new card opens.
  function open(t) {
    if (!sessionActive || !t || !t.url === !t.path) return null;
    var data = t.url ? { url: String(t.url) } : { path: String(t.path) };
    var card = cards.list(KIND).filter(function (c) { return sameTarget(data, c.data); })[0];
    if (card) reload(card);
    else card = cards.open(KIND, data);
    if (!card) return null;
    card.fold(false);
    card.show();
    return card;
  }

  function findGlobal(cardOrId) {
    if (!cardOrId) return -1;
    for (var i = 0; i < globalCards.length; i++) {
      if (globalCards[i] === cardOrId || (typeof cardOrId === "string" && globalCards[i].id === cardOrId)) return i;
    }
    return -1;
  }
  // The gallery sets disposed both on panel removal and on pagehide.
  // Capture unloading before its teardown runs, even for retired children
  // whose geometry listeners have already stopped.
  var unloading = false;
  function globalPageHide(e) { if (!e.persisted) unloading = true; }
  function unmountGlobal(cardOrId) {
    var i = findGlobal(cardOrId);
    if (i < 0) return false;
    var card = globalCards.splice(i, 1)[0];
    if (WN && !globalCards.length) window.removeEventListener("pagehide", globalPageHide, true);
    stop(card, !unloading && card.disposed);
    if (card.body) card.body.textContent = "";
    return true;
  }
  function updateGlobal(cardOrId, data) {
    var i = findGlobal(cardOrId);
    if (i < 0) return false;
    var card = globalCards[i];
    var nextUrl = str(data && data.url).trim();
    if (!nextUrl || nextUrl === str(card.data && card.data.url)) return false;
    card.data = { url: nextUrl };
    var w = card.w;
    if (w && w.reg && w.reg.kind === "dev") {
      var u = parse(nextUrl), b = parse(w.reg.base);
      if (u && b && originKey(u) === originKey(b)) {
        begin(card);
        load(card, u.pathname + u.search + u.hash);
        return true;
      }
    }
    register(card, null, false);
    return true;
  }
  function mountGlobal(card) {
    if (!card || !card.body) return null;
    if (card.id) unmountGlobal(card.id);
    card._global = true;
    card.data = { url: str(card.data && card.data.url).trim() };
    if (WN && !globalCards.length) window.addEventListener("pagehide", globalPageHide, true);
    globalCards.push(card);
    build(card);
    return {
      card: card,
      reload: function () { return reload(card); },
      update: function (data) { return updateGlobal(card, data); },
      unmount: function () { return unmountGlobal(card); }
    };
  }

  window.WsWeb = {
    // setup hands the kind the page's own pieces: post (a session write
    // route, which passes a refusal's text through), toast, rid, and the
    // composer's addPick({url, selector, text}) and addConsole({url,
    // lines}); a page without a composer hands neither, and its cards
    // offer no pick or attach. The page calls it before it mounts the
    // card framework, which restores the stored cards.
    setup: function (h) { hooks = h || {}; sessionActive = true; },
    unmount: function () {
      sessionActive = false;
      stopPicker();
      closePop(false);
      if (ui.in) ui.in.value = "";
      cards.list(KIND).forEach(function (card) { stop(card, false); });
      hooks = {};
    },
    // mount adds the toolbar's web button. The page mounts the card
    // framework (and the terminal kind, whose button stands first) before it.
    mount: function (col) {
      if (!col) return;
      ui.col = col;
      if (!ui.btn) button();
      if (ui.btn) watchPicker();
    },
    open: open,
    reload: reload,
    mountGlobal: mountGlobal,
    unmountGlobal: unmountGlobal,
    updateGlobal: updateGlobal,
    // ready tells whether the page mounted the kind (quick-launch gating).
    ready: function () { return sessionActive && !!ui.btn; },
    localLink: localLink,
    target: target
  };
})();
