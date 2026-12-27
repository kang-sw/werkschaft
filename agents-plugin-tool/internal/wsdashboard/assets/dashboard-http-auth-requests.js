// --- HTTP auth requests -------------------------------------------------------
// Single-use approvals share the badge and popover, never the lead proposal
// actions or IDs. They are readable even when the proposal store is down.
// A top-level lead's http_auth.request_secret returns pending at once; the
// owner answers here. Like session hire requests: a topbar badge (inserted
// beside #d-hire-badge) counts pending requests, a request first seen after
// the page loaded shows an arrival toast (never focused, never opening
// anything by itself), and the badge or the toast opens the queue popover of
// cards. Each card shows the requester, target, slot/alias, method, injection
// and visibility, a mutation warning when the recipe targets an existing
// slot, and the lead's reason as untrusted text (textContent only), with
// Review (the shared modal, window.openHTTPAuthRegistration), Later and
// Reject. Review and Reject act on trusted clicks only; Reject mints a
// single-use nonce (POST registrations {request_id}) and posts reject.
//
// The list comes from GET /api/http-auth/requests (pending only, metadata
// only; never a secret). It reloads on page load (restart recovery: the
// first load never toasts), on "ws:http-auth-changed", when the page becomes
// visible, and on a slow poll that runs only while the page is visible.
// Rules come from window.WsHTTPAuthModel; without it the UI stays off.
(function () {
  "use strict";
  var API = "/api/http-auth";
  var POLL_MS = 20000;
  var TOAST_MS = 8000;
  var REASON_MAX = 600;
  var TOAST_LINE_MAX = 120;

  function isLocalViewer(win, doc) {
    return !!(win && typeof win.wsIsLocalViewer === "function" && win.wsIsLocalViewer(doc));
  }

  function create(env) {
    var M = env.model, win = env.win, doc = env.doc;
    var S = {
      list: [], seen: new Set(), loaded: false, failure: "", off: false, gen: 0, sig: null,
      approvals: [], deciding: new Set(), decisionErrors: new Set(), unavailable: false,
      loading: null, reload: false,
      rejecting: {}, errors: {}, toast: null, toastTimer: 0, pop: null, poll: 0, started: false, badge: null
    };

    function tr(key) { return env.tr.apply(null, arguments); }
    // Named wsTn so the i18n key scanner expands the plural literals below.
    function wsTn(key, n) {
      return typeof env.trn === "function" ? env.trn(key, n) : env.tr(key + (n === 1 ? ".one" : ".other"), n);
    }
    function mk(tag, cls, text) {
      var n = doc.createElement(tag);
      if (cls) n.className = cls;
      if (text !== undefined && text !== null) n.textContent = String(text);
      return n;
    }
    function put(parent, child) { parent.appendChild(child); return child; }
    function btn(cls, text, onClick) {
      var b = mk("button", cls, text);
      b.type = "button";
      if (onClick) b.addEventListener("click", onClick);
      return b;
    }
    function modal() { return win.WsHTTPAuthModal || null; }
    function methodLabel(m) {
      var H = modal();
      return H && typeof H.methodLabelKey === "function" ? tr(H.methodLabelKey(m || "")) : (m || "");
    }
    function injection(x) {
      var H = modal();
      return H && typeof H.injectionText === "function" ? H.injectionText({auth_method: x.auth_method || "", field: x.field, prefix: x.prefix}) : "";
    }
    function errText(code) {
      var H = modal();
      return H && typeof H.errorKey === "function" ? tr(H.errorKey(code)) : code;
    }
    function sel(v) {
      return win.CSS && win.CSS.escape ? win.CSS.escape(v) : String(v).replace(/["\\]/g, "\\$&");
    }
    function find(id) {
      for (var i = 0; i < S.list.length; i++) if (S.list[i].id === id) return S.list[i];
      return null;
    }
    // The rail label is free text, so the reply ID always follows it in its own
    // element; an unnamed requester shows the ID alone.
    function requesterLabel(rid) {
      return rid && typeof env.railName === "function" ? M.requesterLabel(env.railName(rid), rid) : "";
    }
    function putRequester(parent, rid) {
      if (!rid) { put(parent, doc.createTextNode(tr("js.http_auth.requests.card.lead"))); return; }
      var label = requesterLabel(rid);
      if (label) {
        put(parent, mk("bdi", "d-hq-who-label", label));
        put(parent, doc.createTextNode(" "));
      }
      put(parent, mk("code", "d-hq-who-id", rid));
    }

    // ageText is how long ago the lead asked; "" without a usable time.
    function ageText(r) {
      var at = M.timeMs(r.created_at);
      if (!at) return "";
      var s = Math.max(0, Math.floor(((env.now ? env.now() : Date.now()) - at) / 1000));
      if (s < 60) return tr("js.relago.now");
      if (s < 3600) return tr("js.relago.m", Math.floor(s / 60));
      if (s < 86400) return tr("js.relago.h", Math.floor(s / 3600));
      var d = Math.floor(s / 86400);
      if (d < 30) return tr("js.relago.d", d);
      return d < 365 ? tr("js.relago.mo", Math.floor(d / 30)) : tr("js.relago.y", Math.floor(d / 365));
    }

    // --- network ---------------------------------------------------------------
    function request(path, body) {
      var opts = body === undefined
        ? {headers: {"Accept": "application/json"}, credentials: "same-origin"}
        : {method: "POST", credentials: "same-origin", headers: {"Content-Type": "application/json", "Accept": "application/json"}, body: JSON.stringify(body)};
      if (body === undefined && win.AbortSignal && win.AbortSignal.timeout) opts.signal = win.AbortSignal.timeout(POLL_MS);
      return env.fetch(API + "/" + path, opts).then(function (res) {
        return res.json().catch(function () { return null; }).then(function (data) {
          if (res.ok && data) return data;
          var err = new Error("http_auth");
          err.status = res.status;
          err.code = M.errorCode(res.status, data);
          throw err;
        });
      }, function () {
        var err = new Error("http_auth");
        err.status = 0;
        err.code = "network";
        throw err;
      });
    }

    function load() {
      if (!S.started || S.off || !visible() || !isLocalViewer(win, doc)) return Promise.resolve();
      if (S.loading) {
        S.reload = true;
        return S.loading;
      }
      var gen = ++S.gen;
      S.loading = request("requests").then(function (body) {
        if (gen !== S.gen) return;
        apply(body);
      }, function (err) {
        if (gen !== S.gen) return;
        // An older daemon (no route) or a viewer that is not the owner:
        // turn the whole UI off instead of polling a missing endpoint.
        if (err.status === 404 || err.status === 403) {
          S.off = true;
          stopPoll();
          S.list = [];
          S.approvals = [];
          toastHide();
          badge();
          closePop(false);
          return;
        }
        // The daemon returns 503 for an unavailable proposal store only
        // after the last in-memory approval has left the queue.
        if (err.code === "requests_unavailable" && S.approvals.length) {
          apply({requests_unavailable: true});
          return;
        }
        S.failure = err.code || "unknown";
        drawPop();
      }).finally(function () {
        S.loading = null;
        if (S.reload) {
          S.reload = false;
          load();
        }
      });
      return S.loading;
    }

    function apply(body) {
      S.failure = "";
      S.unavailable = !!body.requests_unavailable;
      var previous = new Set(S.approvals.map(function (a) { return a.approval_id; }));
      S.approvals = M.curlApprovals(body.approvals);
      var pending = new Set(S.approvals.map(function (a) { return a.approval_id; }));
      var arrivals = M.newArrivals(previous, pending, !S.loaded);
      S.decisionErrors.forEach(function (id) { if (!pending.has(id)) S.decisionErrors.delete(id); });
      S.list = M.orderRequests(Array.isArray(body.requests) ? body.requests : []);
      var ids = S.list.map(function (r) { return r.id; });
      var fresh = M.newArrivals(S.seen, ids, !S.loaded);
      S.loaded = true;
      if (!S.unavailable) S.seen = new Set(ids);
      Object.keys(S.rejecting).forEach(function (id) { if (!find(id)) delete S.rejecting[id]; });
      Object.keys(S.errors).forEach(function (id) { if (!find(id)) delete S.errors[id]; });
      badge();
      if (arrivals.length || fresh.length) toastShow(arrivals.length ? arrivals : fresh, arrivals.length > 0, arrivals.length + fresh.length);
      else if (S.toast && !(S.toast.approval ? pending.has(S.toast.id) : find(S.toast.id))) toastHide();
      drawPop();
    }

    // --- badge -----------------------------------------------------------------
    function ensureBadge() {
      if (S.badge && S.badge.isConnected !== false) return S.badge;
      var b = doc.getElementById("d-hq-badge");
      if (!b) {
        b = btn("d-hire-badge d-hq-badge", "", function () { if (S.pop) closePop(true); else openPop(b); });
        b.id = "d-hq-badge";
        b.hidden = true;
        b.setAttribute("aria-haspopup", "dialog");
        var anchor = doc.getElementById("d-hire-badge");
        if (anchor && anchor.parentNode) anchor.parentNode.insertBefore(b, anchor.nextSibling);
        else return null;
      }
      S.badge = b;
      return b;
    }
    function badge() {
      var b = ensureBadge();
      if (!b) return;
      var n = S.list.length + S.approvals.length;
      var text = S.approvals.length ? tr("js.http_auth.approval.badge", n) : n ? wsTn("js.http_auth.requests.badge", n) : "";
      if (b.textContent !== text) b.textContent = text;
      if (b.hidden !== !n) b.hidden = !n;
      b.setAttribute("aria-expanded", String(!!S.pop));
    }

    // --- arrival toast ------------------------------------------------------------
    function toastShow(ids, approval, total) {
      toastHide();
      var id = ids[ids.length - 1];
      var r = approval ? S.approvals.find(function (a) { return a.approval_id === id; }) : find(id);
      if (!r) return;
      var x = r.recipe || {};
      var t = mk("div", "d-hire-toast d-hq-toast");
      t.setAttribute("role", "status");
      t.setAttribute("aria-live", "polite");
      t.setAttribute("data-ws-dom-exclude", "1");
      t.setAttribute(approval ? "data-hq-approval" : "data-hq-id", id);
      var hd = put(t, mk("div", "d-hire-toast-hd"));
      var title = put(hd, mk("b", "d-hire-toast-title"));
      if (approval) title.textContent = tr("js.http_auth.approval.title");
      else tr(M.isMutation(r) ? "js.http_auth.requests.toast.title_mutation" : "js.http_auth.requests.toast.title", "\uE000").split("\uE000").forEach(function (part, i) {
        if (i) putRequester(title, r.requester);
        put(title, doc.createTextNode(part));
      });
      if (total > 1) put(hd, mk("span", "d-hire-toast-more", wsTn("js.http_auth.requests.toast.more", total - 1)));
      var x1 = put(hd, btn("d-hire-x", "×", toastHide));
      x1.setAttribute("aria-label", tr("js.http_auth.requests.close"));
      put(t, mk("div", "d-hire-toast-line", approval ? r.requester : M.snippet((r.domain || x.target_url || "") + " · " + (x.slot || ""), TOAST_LINE_MAX)));
      var acts = put(t, mk("div", "d-hq-toast-acts"));
      var rv = put(acts, btn("d-hire-toast-review", tr("js.http_auth.requests.toast.review"), function (e) {
        if (!e || !e.isTrusted) return;
        toastHide();
        openPop(S.badge, id, approval);
      }));
      rv.setAttribute("data-hq-act", "toast-review");
      var later = put(acts, btn("d-hire-toast-review d-hq-later", tr("js.http_auth.requests.card.later"), toastHide));
      later.setAttribute("data-hq-act", "toast-later");
      doc.body.appendChild(t);
      S.toast = {el: t, id: id, approval: approval};
      S.toastTimer = env.setTimeout(toastHide, TOAST_MS);
    }
    function toastHide() {
      if (S.toastTimer) env.clearTimeout(S.toastTimer);
      S.toastTimer = 0;
      if (S.toast && S.toast.el.parentNode) S.toast.el.parentNode.removeChild(S.toast.el);
      S.toast = null;
    }

    // --- queue popover --------------------------------------------------------------
    function openPop(anchor, focusId, approval) {
      closePop(false);
      var p = mk("div", "d-hq-pop");
      p.setAttribute("role", "dialog");
      p.setAttribute("aria-label", tr("js.http_auth.requests.title"));
      p.setAttribute("data-ws-dom-exclude", "1");
      p.tabIndex = -1;
      var hd = put(p, mk("div", "d-hq-pop-hd"));
      var title = put(hd, mk("b", "d-hq-pop-title"));
      var sub = put(hd, mk("span", "d-hq-pop-sub"));
      var x = put(hd, btn("d-hire-x", "×", function () { closePop(true); }));
      x.setAttribute("aria-label", tr("js.http_auth.requests.close"));
      var note = put(p, mk("p", "d-hq-note"));
      var scroll = put(p, mk("div", "d-hq-list"));
      var approvals = put(scroll, mk("div", "d-hq-group"));
      approvals.setAttribute("role", "list");
      var list = put(scroll, mk("div", "d-hq-group"));
      list.setAttribute("role", "list");
      p.addEventListener("keydown", function (e) {
        if (e.key === "Escape") { e.preventDefault(); closePop(true); }
      });
      doc.body.appendChild(p);
      S.pop = {el: p, title: title, sub: sub, note: note, list: list, approvals: approvals, cards: new Map(),
        anchor: anchor || null, focusId: approval ? "" : focusId, focusApproval: approval ? focusId : "", sig: null, ages: {}};
      badge();
      // Focus the dialog first so drawPop can move focus onto the card the
      // toast asked for.
      if (p.focus) p.focus();
      drawPop();
      load();
    }
    function closePop(refocus) {
      var P = S.pop;
      if (!P) return;
      win.WsInfoTip.dismiss(P.el);
      S.pop = null;
      if (P.el.parentNode) P.el.parentNode.removeChild(P.el);
      badge();
      if (refocus && P.anchor && P.anchor.isConnected && !P.anchor.hidden && P.anchor.focus) P.anchor.focus();
    }
    function drawPop() {
      var P = S.pop;
      if (!P) return;
      var hasApprovals = S.approvals.length > 0;
      var title = tr(hasApprovals ? "js.http_auth.approval.queue" : "js.http_auth.requests.title");
      if (P.title.textContent !== title) {
        P.title.textContent = title;
        P.el.setAttribute("aria-label", title);
        P.sub.textContent = tr(hasApprovals ? "js.http_auth.approval.hint" : "js.http_auth.requests.sub");
      }
      var text = S.failure ? tr("js.http_auth.requests.load_failed", errText(S.failure))
        : S.unavailable ? tr("js.http_auth.modal.err.requests_unavailable")
        : !S.loaded ? tr("js.http_auth.requests.loading")
        : !S.list.length && !hasApprovals ? tr("js.http_auth.requests.empty") : "";
      if (P.note.textContent !== text) P.note.textContent = text;
      P.note.hidden = !text;
      P.note.setAttribute("role", S.failure || S.unavailable ? "alert" : "status");
      drawApprovals(P);
      var sig = M.requestSig(S.list) + "\n" + JSON.stringify(S.rejecting) + JSON.stringify(S.errors) +
        JSON.stringify(S.list.map(function (r) { return requesterLabel(r.requester); }));
      if (sig === P.sig) {
        // Only the clock moved: update ages in place so focus and presses survive.
        S.list.forEach(function (r) {
          var at = P.ages[r.id], age = ageText(r);
          if (at && at.textContent !== age) at.textContent = age;
        });
        return;
      }
      P.sig = sig;
      var focusedAct = doc.activeElement && P.list.contains(doc.activeElement) ? doc.activeElement.getAttribute("data-hq-key") : "";
      win.WsInfoTip.dismiss(P.list);
      P.list.textContent = "";
      P.ages = {};
      S.list.forEach(function (r) { P.list.appendChild(card(r)); });
      var target = focusedAct ? P.list.querySelector('[data-hq-key="' + sel(focusedAct) + '"]') : null;
      if (!target && P.focusId) {
        target = P.list.querySelector('[data-hq-key="' + sel("review:" + P.focusId) + '"]');
        if (target) P.focusId = "";
      }
      if (target && target.focus) target.focus();
    }

    // Broker IDs identify immutable requests. Keep unrelated cards mounted
    // during polls, decisions and changes to the separate proposal list.
    function drawApprovals(P) {
      var pending = new Set(S.approvals.map(function (a) { return a.approval_id; }));
      P.cards.forEach(function (entry, id) {
        if (pending.has(id)) return;
        if (entry.el.contains(doc.activeElement)) P.el.focus();
        P.approvals.removeChild(entry.el);
        P.cards.delete(id);
      });
      S.approvals.forEach(function (a, index) {
        var id = a.approval_id, entry = P.cards.get(id);
        if (!entry) {
          entry = approvalCard(a);
          P.cards.set(id, entry);
          P.approvals.insertBefore(entry.el, P.approvals.children[index] || null);
        }
        var busy = S.deciding.has(id);
        if (entry.allow.disabled !== busy) {
          if (busy && entry.el.contains(doc.activeElement)) entry.el.focus();
          entry.allow.disabled = entry.deny.disabled = busy;
          entry.el.setAttribute("aria-busy", String(busy));
        }
        var failed = S.decisionErrors.has(id);
        if (failed !== !entry.error.hidden) {
          entry.error.hidden = !failed;
          entry.error.textContent = failed ? tr("js.http_auth.approval.failed") : "";
        }
        if (id === P.focusApproval) {
          P.focusApproval = "";
          entry.el.focus();
        }
      });
    }

    function approvalCard(a) {
      var id = a.approval_id, f = a.facts;
      var c = mk("article", "d-hq-card d-hq-approval");
      c.tabIndex = -1;
      c.setAttribute("role", "listitem");
      c.setAttribute("data-approval-id", id);
      c.setAttribute("data-ws-dom-exclude", "1");
      var hd = put(c, mk("div", "d-hq-hd"));
      put(hd, mk("strong", "d-hq-title", tr("js.http_auth.approval.title")));
      put(hd, mk("span", "d-hq-q", tr("js.http_auth.modal.lock.requester")));
      put(hd, mk("code", "d-hq-who-id", a.requester));
      put(hd, mk("span", "d-hq-q", tr("js.http_auth.approval.id")));
      put(hd, mk("code", "d-hq-chip", id));
      if (a.label) {
        var label = put(c, mk("div", "d-hq-meta"));
        put(label, mk("span", "d-hq-q", tr("js.http_auth.approval.label")));
        put(label, mk("bdi", "d-hq-who-label", a.label));
      }
      var row = put(c, mk("div", "d-hq-target"));
      put(row, mk("code", "d-hq-pill d-hq-tech", f.method));
      put(row, mk("code", "d-hq-url", f.target));
      if (f.target.startsWith("http:")) put(row, mk("span", "d-hq-pill d-hq-warn", tr("js.http_auth.requests.card.lan")));
      var meta = put(c, mk("div", "d-hq-meta"));
      put(meta, mk("bdi", "d-hq-slot", tr("js.http_auth.store.slot", f.slot_name)));
      put(meta, mk("span", "d-hq-q", tr("js.http_auth.modal.lock.slot_id")));
      put(meta, mk("code", "d-hq-chip", f.slot_id));
      put(meta, mk("span", "", tr("js.http_auth.approval.generation", f.generation)));
      var sizes = put(c, mk("div", "d-hq-meta"));
      put(sizes, mk("span", "", tr("js.http_auth.approval.bytes", f.body_bytes, f.file_bytes)));
      put(sizes, mk("span", "d-hq-pill", tr(f.has_query ? "js.http_auth.approval.query" : "js.http_auth.approval.no_query")));
      put(sizes, mk("span", "d-hq-pill", tr(f.has_headers ? "js.http_auth.approval.headers" : "js.http_auth.approval.no_headers")));
      var digest = put(c, mk("div", "d-hq-meta"));
      put(digest, mk("span", "d-hq-q", tr("js.http_auth.approval.digest")));
      put(digest, mk("code", "d-hq-chip d-hq-digest", a.digest));
      if (f.metadata_unavailable) put(c, mk("p", "d-hq-interrupted", tr("js.http_auth.delegation.unavailable")));
      var error = put(c, mk("p", "d-hq-err"));
      error.setAttribute("role", "alert");
      error.hidden = true;
      var actions = put(c, mk("div", "d-hq-acts"));
      function action(approve) {
        var text = tr(approve ? "js.http_auth.approval.allow" : "js.http_auth.approval.deny");
        var b = put(actions, btn("d-hq-btn" + (approve ? " d-hq-pri" : ""), text, function (e) {
          if (!e || !e.isTrusted || !S.pop || !S.pop.approvals.contains(c) || !S.started || !visible() || !isLocalViewer(win, doc)) return;
          decide(id, approve);
        }));
        b.setAttribute("data-hq-key", (approve ? "approve:" : "deny:") + id);
        return b;
      }
      return {el: c, error: error, allow: action(true), deny: action(false)};
    }

    function decide(id, approve) {
      if (S.deciding.has(id)) return;
      S.deciding.add(id);
      S.decisionErrors.delete(id);
      drawPop();
      function finish(failed) {
        S.deciding.delete(id);
        S.gen++; // Ignore a poll that began before this decision.
        if (failed) {
          if (S.approvals.some(function (a) { return a.approval_id === id; })) S.decisionErrors.add(id);
        } else {
          S.approvals = S.approvals.filter(function (a) { return a.approval_id !== id; });
          if (S.toast && S.toast.approval && S.toast.id === id) toastHide();
        }
        if (!S.started) return;
        badge();
        drawPop();
        load();
      }
      request("approval-nonce", {approval_id: id}).then(function (reg) {
        if (typeof reg.nonce !== "string" || !reg.nonce) throw new Error("invalid_nonce");
        return request("decide", {approval_id: id, approve: approve, nonce: reg.nonce});
      }).then(function () { finish(false); }, function () { finish(true); });
    }

    function card(r) {
      var x = r.recipe || {}, mut = M.isMutation(r), t = M.targetParts(x.target_url);
      var c = mk("article", "d-hq-card" + (mut ? " is-mut" : ""));
      c.setAttribute("role", "listitem");
      c.setAttribute("data-hq-id", r.id);
      c.setAttribute("data-ws-dom-exclude", "1");
      c.setAttribute("aria-label", tr("js.http_auth.requests.card.aria", x.slot || ""));
      var hd = put(c, mk("div", "d-hq-hd"));
      put(hd, mk("strong", "d-hq-title", tr(mut ? "js.http_auth.requests.card.mutation" : "js.http_auth.requests.card.new")));
      var who = put(hd, mk("span", "d-hq-who"));
      var harness = r.requester && typeof env.railHarness === "function" ? env.railHarness(r.requester) : "";
      if (harness) {
        var hb = put(who, mk("span", "hb sm"));
        hb.setAttribute("data-h", harness);
        hb.setAttribute("aria-hidden", "true");
      }
      putRequester(put(who, mk("span", "d-hq-who-name")), r.requester);
      who.setAttribute("role", "group");
      who.setAttribute("aria-label", tr("js.http_auth.requests.card.lead"));
      if (mut) put(hd, mk("span", "d-hq-pill d-hq-fail", tr("js.http_auth.requests.card.mutation_pill")));
      if (t && t.scheme === "http") put(hd, mk("span", "d-hq-pill d-hq-warn", tr("js.http_auth.requests.card.lan")));
      put(hd, mk("span", "d-hq-pill d-hq-warn d-hq-dot", tr("js.http_auth.requests.card.pending")));
      var age = ageText(r);
      if (age) S.pop.ages[r.id] = put(hd, mk("span", "d-hq-age", age));

      var row = put(c, mk("div", "d-hq-target"));
      var code = put(row, mk("code", "d-hq-url"));
      if (t) {
        put(code, mk("span", t.scheme === "http" ? "d-hq-scheme d-hq-http" : "d-hq-scheme", t.scheme + "://"));
        put(code, mk("span", "", t.host + t.path));
      } else code.textContent = x.target_url || "";
      put(row, mk("span", "d-hq-slot", tr("js.http_auth.store.slot", x.slot || "")));
      if (x.alias) put(row, mk("span", "d-hq-alias", tr("js.http_auth.store.alias", x.alias)));

      var meta = put(c, mk("div", "d-hq-meta"));
      put(meta, mk("span", "d-hq-pill", methodLabel(x.auth_method)));
      var inj = injection(x);
      if (inj && !M.isOAuth(x.auth_method)) put(meta, mk("code", "d-hq-chip", inj));
      var shared = x.visibility === "default-shared";
      var access = tr(shared ? "js.http_auth.requests.card.shared" : "js.http_auth.requests.card.explicit");
      put(meta, mk("span", "d-hq-pill " + (shared ? "d-hq-fail" : "d-hq-tech"), access));
      put(meta, win.WsInfoTip.create(doc, tr(shared ? "js.http_auth.modal.vis.shared_sub" : "js.http_auth.modal.vis.explicit_sub"), access).el);
      if (mut) put(c, mk("p", "d-hq-mut", tr("js.http_auth.requests.card.mutation_target", x.target_slot_id)));

      var why = put(c, mk("p", "d-hq-reason"));
      put(why, mk("span", "d-hq-q", tr("js.http_auth.requests.card.reason_label")));
      put(why, mk("span", "d-hq-why", M.snippet(x.reason, REASON_MAX) || tr("js.http_auth.requests.card.no_reason")));
      if (r.save_interrupted) {
        var warn = put(c, mk("p", "d-hq-interrupted", tr("js.http_auth.requests.card.interrupted")));
        warn.setAttribute("role", "status");
      }
      if (S.errors[r.id]) {
        var err = put(c, mk("p", "d-hq-err", tr("js.http_auth.requests.card.failed", errText(S.errors[r.id]))));
        err.setAttribute("role", "alert");
      }
      var acts = put(c, mk("div", "d-hq-acts"));
      var busy = !!S.rejecting[r.id];
      var review = put(acts, btn("d-hq-btn " + (mut ? "d-hq-danger" : "d-hq-pri"), tr(mut ? "js.http_auth.requests.card.review_mutation" : "js.http_auth.requests.card.review"), function (e) {
        if (!e || !e.isTrusted) return;
        var open = env.open();
        if (!open) { S.errors[r.id] = "unavailable"; drawPop(); return; }
        win.WsInfoTip.dismiss(c);
        open({request_id: r.id, entry: "lead"});
      }));
      review.setAttribute("data-hq-key", "review:" + r.id);
      review.disabled = busy;
      var later = put(acts, btn("d-hq-btn d-hq-ghost", tr("js.http_auth.requests.card.later"), function () { closePop(true); }));
      later.setAttribute("data-hq-key", "later:" + r.id);
      var rej = put(acts, btn("d-hq-btn d-hq-ghost", tr(busy ? "js.http_auth.requests.card.rejecting" : "js.http_auth.requests.card.reject"), function (e) {
        if (!e || !e.isTrusted) return;
        reject(r.id);
      }));
      rej.setAttribute("data-hq-key", "reject:" + r.id);
      rej.disabled = busy;
      put(acts, mk("span", "d-hq-hint", tr("js.http_auth.requests.card.hint")));
      return c;
    }

    function reject(id) {
      if (S.rejecting[id]) return Promise.resolve(false);
      S.rejecting[id] = true;
      delete S.errors[id];
      drawPop();
      return request("registrations", {request_id: id}).then(function (reg) {
        return request("reject", {request_id: id, nonce: reg && reg.nonce});
      }).then(function () {
        delete S.rejecting[id];
        S.gen++;
        S.list = S.list.filter(function (r) { return r.id !== id; });
        badge();
        if (S.toast && !S.toast.approval && S.toast.id === id) toastHide();
        drawPop();
        load();
        return true;
      }, function (err) {
        delete S.rejecting[id];
        S.errors[id] = err && err.code || "unknown";
        drawPop();
        return false;
      });
    }

    // --- lifecycle --------------------------------------------------------------------
    function visible() { return doc.visibilityState !== "hidden"; }
    function startPoll() {
      if (S.poll || S.off || !visible()) return;
      S.poll = env.setInterval(function () { if (!S.loading) load(); }, POLL_MS);
    }
    function stopPoll() {
      if (S.poll) env.clearInterval(S.poll);
      S.poll = 0;
    }
    function suspend() {
      stopPoll();
      toastHide();
      S.gen++;
      S.reload = false;
    }
    function onVisibility() {
      if (!visible()) { suspend(); return; }
      load();
      startPoll();
    }
    function onChanged(e) {
      var d = e && e.detail || {};
      S.gen++;
      if (d.request_id) { delete S.rejecting[d.request_id]; delete S.errors[d.request_id]; }
      load();
    }

    return {
      start: function () {
        if (S.started || !isLocalViewer(win, doc)) return Promise.resolve();
        S.started = true;
        win.addEventListener("ws:http-auth-changed", onChanged);
        doc.addEventListener("visibilitychange", onVisibility);
        startPoll();
        return load();
      },
      stop: function () {
        S.started = false;
        suspend();
        closePop(false);
        win.removeEventListener("ws:http-auth-changed", onChanged);
        doc.removeEventListener("visibilitychange", onVisibility);
      },
      load: load,
      reject: reject,
      openQueue: function (focusId) { openPop(ensureBadge(), focusId); },
      closeQueue: function () { closePop(false); },
      state: S
    };
  }

  function railRow(rid) {
    var rail = document.getElementById("rail");
    if (!rail) return null;
    var key = window.CSS && window.CSS.escape ? window.CSS.escape(rid) : String(rid).replace(/["\\]/g, "\\$&");
    return rail.querySelector('.rs[data-rid="' + key + '"]');
  }
  function railName(rid) {
    var row = railRow(rid), nm = row && row.querySelector(".rid");
    return (nm && nm.textContent || "").trim();
  }
  // The row's own badge comes before any nested child rows.
  function railHarness(rid) {
    var row = railRow(rid), hb = row && row.querySelector(".hb[data-h]");
    return hb && hb.getAttribute("data-h") || "";
  }

  // railName is shared with the registration modal.
  window.WsHTTPAuthRequests = {create: create, railName: railName};
  if (typeof document === "undefined" || !isLocalViewer(window, document) || !window.WsHTTPAuthModel || typeof window.wsT !== "function" || !document.getElementById("d-hire-badge")) return;
  window.wsHTTPAuthRequests = create({
    model: window.WsHTTPAuthModel, win: window, doc: document,
    fetch: function (url, opts) { return window.fetch(url, opts); },
    tr: function () { return window.wsT.apply(null, arguments); },
    trn: typeof window.wsTn === "function" ? function (k, n) { return window.wsTn(k, n); } : null,
    open: function () { return typeof window.openHTTPAuthRegistration === "function" ? window.openHTTPAuthRegistration : null; },
    railName: railName, railHarness: railHarness,
    setTimeout: function (fn, ms) { return window.setTimeout(fn, ms); },
    clearTimeout: function (id) { window.clearTimeout(id); },
    setInterval: function (fn, ms) { return window.setInterval(fn, ms); },
    clearInterval: function (id) { window.clearInterval(id); }
  });
  window.wsHTTPAuthRequests.start();
})();
