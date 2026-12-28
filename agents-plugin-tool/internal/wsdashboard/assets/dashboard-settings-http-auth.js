/* Settings → HTTP Auth Store: the owner's daemon-private ws/curl and Forge
 * credential slots. Lists GET /api/http-auth/slots (metadata only; secrets are
 * never returned), filters by visibility/OAuth with counts and a search box,
 * and opens the shared registration modal (window.openHTTPAuthRegistration,
 * http-auth-modal-classic.mjs) to add, sign in with GitHub/GitLab, edit, or
 * rotate. Deletion is an inline strip with a 1.5s hold-confirm bar that only
 * fires from a trusted pointer or key gesture; it mints a single-use nonce
 * (POST registrations {slot_id}) and posts delete. The OpenRouter card
 * links the Account key after a 1s hold. Key edits stay in Account.
 * Rules come from window.WsHTTPAuthModel
 * (frontend/src/http-auth-requests-model.ts); without it the section stays
 * hidden. Loaded before dashboard-settings.js. */
(function () {
  "use strict";
  var API = "/api/http-auth";
  var FILTER_KEYS = {all: "js.http_auth.store.filter.all", shared: "js.http_auth.store.filter.shared", explicit: "js.http_auth.store.filter.explicit", oauth: "js.http_auth.store.filter.oauth"};
  var ROTATE_KEYS = {reauth: "js.http_auth.store.rotate.reauth", client_secret: "js.http_auth.store.rotate.client_secret", secret: "js.http_auth.store.rotate.secret"};

  // ctx: {el, button, tr, svgIcon?, selectSection?(name, provider), fetch?, hold?, opener?, win?, now?}
  function create(ctx) {
    var M = window.WsHTTPAuthModel;
    if (!M) return null;
    var el = ctx.el, tr = ctx.tr;
    // put appends and returns the child (ctx.append returns the parent).
    function put(parent, child) { parent.appendChild(child); return child; }
    var win = ctx.win || window;
    var tips = win.WsInfoTip;
    var doc = win.document;
    var fetchFn = ctx.fetch || function (url, opts) { return win.fetch(url, opts); };
    var now = ctx.now || function () { return Date.now(); };
    var state = {
      filter: "all", query: "", slots: null, failure: "", notice: "", deleting: "", busy: "", delError: "",
      linkedKeyConfigured: false, registering: "", registerError: "", focusOpenRouter: false,
      gen: 0, visit: 0, open: false, loading: false, flash: "", delegation: null, toggling: false, toggleError: ""
    };

    var disposeRegistration;
    var root = el("div", "hs-store");
    root.setAttribute("data-http-auth-store", "");
    var head = put(root, el("div", "hs-hd"));
    var acts = put(head, el("div", "hs-acts"));
    acts.setAttribute("data-ws-dom-exclude", "1");
    var signIn = put(acts, ctx.button("hs-btn", tr("js.http_auth.store.sign_in"), function (e) { openModal(e, {forge: "github", entry: "settings"}); }));
    signIn.setAttribute("data-hs-sign-in", "");
    var add = put(acts, ctx.button("hs-btn pri", tr("js.http_auth.store.add"), function (e) { openModal(e, {entry: "settings"}); }));
    add.setAttribute("data-hs-add", "");
    var envelope = put(head, el("p", "hs-envelope"));
    var envText = put(envelope, el("span", "hs-env-text"));
    var policy = tr("js.http_auth.store.envelope");
    envText.textContent = policy.split(" · ")[0];
    put(envelope, tips.create(doc, policy, envText.textContent).el);
    if (ctx.svgIcon) envelope.prepend(ctx.svgIcon("i-lock"));
    var tools = put(head, el("div", "hs-tools"));
    var seg = put(tools, el("div", "hs-seg"));
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", tr("js.http_auth.store.filter_label"));
    var search = el("input", "hs-search");
    search.type = "search";
    search.placeholder = tr("js.http_auth.store.search");
    search.setAttribute("aria-label", tr("js.http_auth.store.search"));
    search.setAttribute("data-hs-search", "");
    search.addEventListener("input", function () { state.query = search.value; renderList(); });
    put(tools, search);
    var status = put(root, el("p", "hs-status"));
    status.setAttribute("role", "status");
    status.hidden = true;
    var list = put(root, el("div", "hs-list"));
    list.setAttribute("role", "list");

    function methodLabel(method, slot) {
      var H = win.WsHTTPAuthModal;
      return H && typeof H.methodLabelKey === "function" ? tr(H.methodLabelKey(method, slot)) : method;
    }
    function injection(s) {
      var H = win.WsHTTPAuthModal;
      return H && typeof H.injectionText === "function" ? H.injectionText(s) : "";
    }
    function errText(code) {
      var H = win.WsHTTPAuthModal;
      return H && typeof H.errorKey === "function" ? tr(H.errorKey(code), code) : code;
    }
    function opener() {
      return ctx.opener || (typeof win.openHTTPAuthRegistration === "function" ? win.openHTTPAuthRegistration : null);
    }

    // Opening the modal mints a nonce for an owner write, so it only follows
    // a trusted click; scripted clicks (agent DOM control) are ignored.
    function openModal(e, opts) {
      if (!e || !e.isTrusted) return;
      var open = opener();
      if (!open) { showStatus(tr("js.http_auth.store.unavailable"), true); return; }
      tips.dismiss(root);
      open(opts);
    }

    function showStatus(text, alert) {
      status.textContent = text || "";
      status.hidden = !text;
      status.setAttribute("role", alert ? "alert" : "status");
    }

    function load() {
      var gen = ++state.gen;
      state.loading = true;
      return fetchFn(API + "/slots", {headers: {"Accept": "application/json"}, credentials: "same-origin"}).then(function (res) {
        return res.json().catch(function () { return null; }).then(function (body) {
          if (gen !== state.gen) return;
          acts.hidden = [401, 403, 404].includes(res.status);
          if (res.ok && body && Array.isArray(body.slots)) {
            state.slots = body.slots;
            state.linkedKeyConfigured = body.linked_key_configured === true;
            state.delegation = body.delegation;
            state.failure = "";
          } else {
            if (acts.hidden) state.slots = null;
            state.failure = M.errorCode(res.status, body);
          }
          finishLoad();
        });
      }, function () {
        if (gen !== state.gen) return;
        state.failure = "network";
        finishLoad();
      });
    }

    function finishLoad() {
      state.loading = false;
      // Only the latest read after the POST settles can unlock registration.
      var readback = state.registering === "reading";
      if (readback) {
        state.registering = "";
        if (state.failure && !state.registerError) state.slots = null;
      }
      var linked = state.slots && state.slots.some(M.isLinked);
      if (linked) state.registerError = "";
      render();
      if (!state.failure && (state.focusOpenRouter || (readback && linked))) revealOpenRouter();
    }

    function revealOpenRouter() {
      function target() {
        return list.querySelector("[data-hs-openrouter]") || list.querySelector(".hs-row[data-linked]");
      }
      if (!target()) {
        state.filter = "all";
        search.value = state.query = "";
        render();
      }
      if (state.focusOpenRouter) {
        state.focusOpenRouter = false;
        var node = target();
        node.focus({preventScroll: true});
        node.scrollIntoView({block: "nearest"});
      }
    }

    function render() {
      renderSeg();
      renderList();
    }

    function renderSeg() {
      var c = M.counts(state.slots || []);
      seg.replaceChildren();
      M.FILTERS.forEach(function (f) {
        var b = ctx.button("hs-seg-btn", tr(FILTER_KEYS[f]), function () {
          state.filter = f;
          render();
          var cur = seg.querySelector('[data-hs-filter="' + f + '"]');
          if (cur) cur.focus();
        });
        b.setAttribute("role", "radio");
        b.setAttribute("aria-checked", String(state.filter === f));
        b.setAttribute("data-hs-filter", f);
        put(b, el("span", "hs-n", String(c[f])));
        put(seg, b);
      });
    }

    function renderList() {
      var active = root.ownerDocument && root.ownerDocument.activeElement;
      var focusedKey = active && list.contains(active) ? active.getAttribute("data-hs-key") : "";
      if (disposeRegistration) disposeRegistration();
      tips.dismiss(list);
      list.replaceChildren();
      if (!state.slots) {
        showStatus(state.failure ? tr("js.http_auth.store.load_failed", errText(state.failure)) : tr("js.http_auth.store.loading"), !!state.failure);
        return;
      }
      showStatus(state.failure ? tr("js.http_auth.store.load_failed", errText(state.failure)) : state.toggleError || state.notice, !!(state.failure || state.toggleError));
      var rows = M.visibleSlots(state.slots, state.filter, state.query, methodLabel);
      if (!state.slots.length && !state.query.trim()) {
        put(list, el("div", "hs-empty", tr("js.http_auth.store.empty")));
      }
      rows.forEach(function (s) { list.append(slotRow(s)); });
      if (!state.slots.some(M.isLinked)) appendOpenRouter();
      if (!list.children.length) put(list, el("div", "hs-empty", tr("js.http_auth.store.no_match")));
      if (focusedKey) {
        var again = list.querySelector('[data-hs-key="' + cssEscape(focusedKey) + '"]');
        if (again) again.focus();
      }
    }

    function appendOpenRouter() {
      var card = el("div", "hs-openrouter");
      card.setAttribute("role", "listitem");
      card.setAttribute("data-hs-openrouter", "");
      card.setAttribute("data-ws-dom-exclude", "1");
      card.tabIndex = -1;
      var copy = put(card, el("div", "hs-or-copy"));
      put(copy, el("strong", "", tr("js.http_auth.store.openrouter.title")));
      var H = ctx.hold || win.WsHoldConfirm;
      var available = H && typeof H.attach === "function";
      var hold;
      if (state.linkedKeyConfigured) {
        put(copy, el("span", "", tr("js.http_auth.store.openrouter.description")));
        var action = put(card, el("div", "hs-or-action"));
        hold = put(action, ctx.button("hs-btn hs-hold hs-register", state.registering ?
          tr("js.http_auth.store.openrouter.busy") : tr("js.http_auth.store.openrouter.register"), null));
        hold.setAttribute("data-hs-register", "");
        hold.setAttribute("data-ws-dom-exclude", "1");
        hold.disabled = !!state.registering || !available;
        var hint = put(action, el("span", "", available ? tr("js.http_auth.store.openrouter.hold") : tr("js.http_auth.store.unavailable")));
        hint.id = "hs-openrouter-hint";
        hold.setAttribute("aria-describedby", hint.id);
      } else {
        put(copy, el("span", "", tr("js.http_auth.store.openrouter.hint")));
        var jump = put(card, ctx.button("hs-btn", tr("js.http_auth.store.openrouter.account"), function (e) {
          if (e.isTrusted && state.open && list.contains(jump)) ctx.selectSection("account", "openrouter");
        }));
        jump.setAttribute("data-hs-account", "");
        jump.disabled = !ctx.selectSection;
      }
      if (state.registerError) {
        put(card, el("div", "hs-or-error", state.registerError)).setAttribute("role", "alert");
      }
      var query = state.query.trim().toLowerCase();
      if (query && !("openrouter " + card.textContent.toLowerCase()).includes(query)) return;
      put(list, card);
      if (state.open && hold && !hold.disabled) attachRegistration(H, hold, card);
    }

    function attachRegistration(H, hold, card) {
      var trusted = false, active = false, confirmed = false;
      function canStart() {
        return trusted && state.open && !state.registering && !hold.disabled && hold.isConnected && list.contains(hold);
      }
      function revoke() {
        trusted = active = confirmed = false;
        win.removeEventListener("pointerup", release, true);
        win.removeEventListener("keyup", release, true);
      }
      // hold-confirm runs first in window capture. Consume its confirmation
      // in the same release dispatch, where isTrusted is still available even
      // for a synthetic keyup sent directly to window.
      function release(e) {
        if (!confirmed) return;
        var valid = e.isTrusted && canStart();
        revoke();
        if (valid) {
          hold.disabled = true;
          hold.textContent = tr("js.http_auth.store.openrouter.busy");
          registerOpenRouter();
        }
      }
      ["pointerdown", "keydown"].forEach(function (type) {
        hold.addEventListener(type, function (e) {
          if (!e.isTrusted) revoke();
          else if (!active) trusted = true;
        }, true);
      });
      ["pointerup", "keyup", "click"].forEach(function (type) {
        hold.addEventListener(type, function (e) { if (!e.isTrusted) revoke(); }, true);
      });
      var controller = H.attach(hold, {
        mode: "bar", duration: 1000, canStart: canStart,
        onStart: function () {
          if (!canStart()) return;
          active = true;
          win.addEventListener("pointerup", release, true);
          win.addEventListener("keyup", release, true);
          state.registerError = "";
          var error = card.querySelector(".hs-or-error");
          if (error) card.removeChild(error);
        },
        onCancel: revoke,
        onConfirm: function (node, held) {
          confirmed = active && node === hold && held && canStart();
          if (!confirmed) revoke();
        }
      });
      disposeRegistration = function () {
        revoke();
        controller.destroy();
        disposeRegistration = null;
      };
    }

    function registerOpenRouter() {
      var visit = state.visit;
      state.registering = "posting";
      post("registrations", {}).then(function (reg) {
        if (typeof reg.nonce !== "string" || !reg.nonce) throw Object.assign(new Error("http_auth"), {code: "invalid_nonce"});
        return post("save", {
          nonce: reg.nonce, linked_provider: "openrouter",
          profile: {
            slot: "openrouter", alias: "openrouter", visibility: "explicit-grant",
            auth_method: "bearer", target_url: "https://openrouter.ai/"
          }
        });
      }).then(function (data) {
        if (!data.slot || !data.slot.id || !M.isLinked(data.slot)) throw new Error("http_auth");
        return data.slot;
      }).then(function (slot) {
        state.registering = state.open ? "reading" : "";
        win.dispatchEvent(new win.CustomEvent("ws:http-auth-changed", {detail: {action: "saved", slot: slot}}));
      }, function (err) {
        state.registering = state.open ? "reading" : "";
        if (!state.open) return;
        if (state.visit === visit) {
          state.registerError = err.code === "conflict" ? tr("js.http_auth.store.openrouter.conflict") :
            tr("js.http_auth.store.openrouter.failed", errText(err.code || "unknown"));
          renderList();
        }
        // The key may have disappeared, or the write may have landed despite a lost response.
        return load();
      });
    }

    function cssEscape(v) {
      return win.CSS && win.CSS.escape ? win.CSS.escape(v) : String(v).replace(/["\\]/g, "\\$&");
    }

    // sameScope lists the slots whose origin matches and whose path prefix
    // overlaps s, itself included: one request could match any of them.
    function sameScope(s) {
      var a = M.targetParts(s.target_url);
      if (!a) return [s];
      return state.slots.filter(function (o) {
        var b = M.targetParts(o.target_url);
        if (!b || b.scheme !== a.scheme || b.host !== a.host) return false;
        var p = a.path + "/", q = b.path + "/";
        return p.indexOf(q) === 0 || q.indexOf(p) === 0;
      });
    }

    function pill(cls, text) { return el("span", "hs-pill " + cls, text); }

    function iconButton(cls, icon, label, key, disabled, onClick) {
      var b = ctx.button("hs-ibtn " + cls, "", onClick);
      b.setAttribute("aria-label", label);
      b.setAttribute("data-hs-key", key);
      b.disabled = !!disabled;
      if (ctx.svgIcon) b.append(ctx.svgIcon(icon));
      return b;
    }

    function slotRow(s) {
      var linked = M.isLinked(s), mk = M.monoKind(s), t = M.targetParts(s.target_url);
      var row = el("div", "hs-row" + (state.flash === s.id ? " is-new" : ""));
      row.setAttribute("role", "listitem");
      row.setAttribute("data-slot-id", s.id);
      if (linked) {
        row.setAttribute("data-linked", "");
        row.tabIndex = -1;
      }
      var mono = put(row, el("span", "hs-mono", mk.letter));
      mono.setAttribute("data-k", mk.kind);
      mono.setAttribute("aria-hidden", "true");
      var main = put(row, el("div", "hs-main"));
      var l1 = put(main, el("div", "hs-l1"));
      var host = put(l1, el("span", "hs-host"));
      if (t) {
        put(host, el("span", "hs-scheme" + (t.scheme === "http" ? " hs-http" : ""), t.scheme + "://"));
        put(host, el("span", "hs-hostname", t.host));
        put(host, el("span", "hs-path", t.path || "/"));
      } else host.textContent = s.target_url || "";
      put(l1, el("span", "hs-slot", tr("js.http_auth.store.slot", s.slot)));
      if (s.alias) put(l1, el("span", "hs-alias", tr("js.http_auth.store.alias", s.alias)));
      var l2 = put(main, el("div", "hs-l2"));
      put(l2, el("span", "hs-meth", methodLabel(s.auth_method, s)));
      var inj = injection(s);
      if (inj && !M.isOAuth(s.auth_method)) put(l2, el("code", "", inj));
      if (s.git_host) put(l2, el("span", "", tr("js.http_auth.store.git_host", s.git_host) + (s.api_host ? " → " + s.api_host : "")));
      if (s.client_id) put(l2, el("span", "", tr("js.http_auth.store.client", s.client_id)));
      var shared = M.isShared(s);
      var access = put(row, el("div", "hs-access"));
      var label = tr(shared ? "js.http_auth.store.badge.shared" : "js.http_auth.store.badge.explicit");
      put(access, pill(shared ? "ok" : "tech", label));
      put(access, tips.create(doc, tr(shared ? "js.http_auth.modal.vis.shared_sub" : "js.http_auth.modal.vis.explicit_sub"), label).el);
      if (linked) {
        put(l2, pill("pri", tr("js.http_auth.store.badge.linked")));
        if (!state.linkedKeyConfigured) put(l2, pill("warn", tr("js.http_auth.store.badge.linked_key_missing")));
      }
      if (M.isOAuth(s.auth_method) && s.scopes && s.scopes.length) put(l2, pill("ghost", tr("js.http_auth.store.badge.scopes", s.scopes.join(", "))));
      var mins = M.expiresIn(s.expires_at, now());
      if (mins !== null) put(l2, pill(mins < 0 ? "warn" : "ghost num", mins < 0 ? tr("js.http_auth.store.badge.expired") : tr("js.http_auth.store.badge.expires_in", mins)));
      if (s.auth_method === "query") put(l2, pill("pri", tr("js.http_auth.store.badge.query_masked")));
      if (s.allow_http_plaintext) put(l2, pill("warn", tr("js.http_auth.store.badge.http_plaintext")));
      var same = sameScope(s);
      if (same.length > 1) {
        var conflict = put(l2, el("span", "hs-conflict"));
        var clash = put(conflict, pill("warn", tr("js.http_auth.store.overlap", same.length)));
        var names = same.map(function (o) { return o.slot; }).join(", ");
        put(conflict, tips.create(doc, tr("js.controls.curl_collision", t.host, same.length, names) + "\n" + tr("js.http_auth.store.overlap_help"), clash.textContent).el);
        clash.setAttribute("data-hs-same", String(same.length));
      }

      var policy = state.failure ? null : M.delegationFor(state.delegation, s.id);
      if (policy !== null) put(main, delegationControl(s, policy));

      function manageKey(e) {
        if (e.isTrusted && state.open && typeof ctx.selectSection === "function") ctx.selectSection("account", "openrouter");
      }
      var rot = linked ? tr("js.http_auth.store.linked_manage") : tr(ROTATE_KEYS[M.rotateKind(s)]);
      var actions = put(row, el("div", "hs-row-acts"));
      actions.setAttribute("data-ws-dom-exclude", "1");
      put(actions, iconButton("", "i-pencil", linked ? tr("js.http_auth.store.linked_edit") : tr("js.http_auth.store.edit"), "edit:" + s.id, false,
        function (e) { openModal(e, {slot_id: s.id, entry: "settings"}); }));
      put(actions, iconButton("", "i-refresh", rot, "rotate:" + s.id, linked && !ctx.selectSection,
        linked ? manageKey : function (e) { openModal(e, {slot_id: s.id, entry: "settings", rotate: true}); }));
      put(actions, iconButton("danger", "i-trash", linked ? tr("js.http_auth.store.linked_delete") : tr("js.http_auth.store.delete"), "delete:" + s.id, false,
        function (e) {
          if (!e || !e.isTrusted) return;
          state.deleting = state.deleting === s.id ? "" : s.id;
          state.delError = "";
          renderList();
        }));
      if (linked) {
        var note = put(l2, el("span", "hs-linked-note"));
        var link = put(note, ctx.button("hs-link", rot, manageKey));
        link.setAttribute("data-hs-key", "linked:" + s.id);
        link.setAttribute("data-hs-account", "");
        put(note, tips.create(doc, tr("js.http_auth.store.linked_note"), tr("js.http_auth.store.badge.linked")).el);
      }
      if (state.deleting === s.id) row.append(deleteStrip(s, t));
      return row;
    }

    function delegationControl(s, policy) {
      var wrap = el("div", "hs-delegation");
      wrap.setAttribute("data-ws-dom-exclude", "1");
      var unavailable = policy === "unavailable";
      var label = tr("js.http_auth.delegation.label");
      var toggle = put(wrap, ctx.button("hs-delegate", label, function (e) {
        if (!e || !e.isTrusted || !state.open || !list.contains(toggle) || toggle.disabled || state.toggling) return;
        setDelegation(s.id, !policy);
      }));
      toggle.setAttribute("role", "switch");
      toggle.setAttribute("data-hs-key", "delegable:" + s.id);
      toggle.setAttribute("aria-checked", String(!unavailable && policy === true));
      toggle.setAttribute("aria-label", label + " · " + s.slot + " · " + s.target_url);
      toggle.disabled = unavailable || state.toggling;
      var help = tips.create(doc, tr("js.http_auth.delegation.help"), label);
      put(wrap, help.el);
      toggle.setAttribute("aria-describedby", help.q.getAttribute("aria-describedby"));
      if (unavailable) put(wrap, pill("warn", tr("js.http_auth.delegation.unavailable")));
      return wrap;
    }

    function setDelegation(id, enabled) {
      state.toggling = true;
      state.notice = state.toggleError = "";
      showStatus("", false);
      list.querySelectorAll(".hs-delegate").forEach(function (b) { b.disabled = true; });
      // Read back even on a failed write. A lost response cannot tell us
      // whether the setting changed, and the credential itself stays untouched.
      function finish(failed) {
        state.toggling = false;
        if (!state.open) return;
        state.toggleError = failed ? tr("js.http_auth.delegation.failed") : "";
        state.delegation = null;
        return load();
      }
      post("delegation-nonce", {slot_id: id}).then(function (reg) {
        if (typeof reg.nonce !== "string" || !reg.nonce) throw new Error("invalid_nonce");
        return post("delegation", {slot_id: id, delegable: enabled, nonce: reg.nonce});
      }).then(function () { return finish(false); }, function () { return finish(true); });
    }

    function deleteStrip(s, t) {
      var strip = el("div", "hs-del");
      strip.setAttribute("role", "group");
      strip.setAttribute("aria-label", tr("js.http_auth.store.del.label"));
      strip.setAttribute("data-ws-dom-exclude", "1");
      var name = (t ? t.host : s.target_url) + " · " + s.slot;
      put(strip, el("p", "", tr(M.isLinked(s) ? "js.http_auth.store.del.linked_text" : "js.http_auth.store.del.text", name)));
      if (state.delError) {
        var err = put(strip, el("p", "hs-del-err", tr("js.http_auth.store.del.failed", errText(state.delError))));
        err.setAttribute("role", "alert");
      }
      var cancel = put(strip, ctx.button("hs-btn hs-ghost", tr("js.http_auth.store.del.cancel"), function () {
        state.deleting = "";
        state.delError = "";
        renderList();
      }));
      cancel.setAttribute("data-hs-key", "cancel:" + s.id);
      var busy = state.busy === s.id;
      var hold = put(strip, ctx.button("hs-btn danger hs-hold", tr(busy ? "js.http_auth.store.del.busy" : "js.http_auth.store.del.hold"), null));
      hold.setAttribute("data-hs-key", "hold:" + s.id);
      if (!busy) hold.setAttribute("aria-label", tr("js.http_auth.store.del.hold_title"));
      hold.disabled = busy;
      // hold-confirm.js does not look at isTrusted; the gesture that starts
      // a hold must be a real pointer or key press, and any synthetic event
      // on the button revokes it until the next trusted press.
      var trusted = false;
      ["pointerdown", "keydown"].forEach(function (type) {
        hold.addEventListener(type, function (e) { trusted = !!e.isTrusted; }, true);
      });
      ["pointerup", "keyup", "click"].forEach(function (type) {
        hold.addEventListener(type, function (e) { if (!e.isTrusted) trusted = false; }, true);
      });
      var H = ctx.hold || win.WsHoldConfirm;
      if (H && typeof H.attach === "function") {
        H.attach(hold, {mode: "bar", duration: 1500, onConfirm: function () {
          if (!trusted) return;
          trusted = false;
          remove(s);
        }});
      }
      return strip;
    }

    function post(path, body) {
      return fetchFn(API + "/" + path, {
        method: "POST", credentials: "same-origin",
        headers: {"Content-Type": "application/json", "Accept": "application/json"},
        body: JSON.stringify(body)
      }).then(function (res) {
        return res.json().catch(function () { return null; }).then(function (data) {
          if (res.ok && data) return data;
          var err = new Error("http_auth");
          err.code = M.errorCode(res.status, data);
          throw err;
        });
      }, function () {
        var err = new Error("http_auth");
        err.code = "network";
        throw err;
      });
    }

    function remove(s) {
      if (state.busy) return;
      state.busy = s.id;
      state.delError = "";
      renderList();
      post("registrations", {slot_id: s.id}).then(function (reg) {
        return post("delete", {slot_id: s.id, nonce: reg.nonce});
      }).then(function () {
        state.busy = "";
        state.deleting = "";
        state.toggleError = "";
        state.notice = tr("js.http_auth.store.deleted", s.slot);
        if (M.isLinked(s)) {
          // Account may now be open. The list's own listener reloads it once if still visible.
          win.dispatchEvent(new win.CustomEvent("ws:http-auth-changed", {detail: {action: "deleted", slot: s}}));
        } else if (state.open) return load();
      }, function (err) {
        state.busy = "";
        state.delError = err && err.code || "unknown";
        renderList();
      });
    }

    function onChanged(e) {
      var d = e && e.detail || {};
      state.flash = d.action !== "deleted" && d.slot && d.slot.id ? d.slot.id : "";
      state.toggleError = "";
      if (d.action !== "deleted") state.notice = "";
      if (state.open) load();
    }

    return {
      element: root,
      open: function () {
        if (!state.open) {
          state.open = true;
          state.slots = null;
          state.failure = "";
          state.notice = "";
          state.flash = "";
          win.addEventListener("ws:http-auth-changed", onChanged);
        }
        render();
        return load();
      },
      focus: function (target) {
        if (!state.open || target !== "openrouter") return;
        state.focusOpenRouter = true;
        if (!state.loading && state.slots && !state.failure) revealOpenRouter();
      },
      refresh: function () { return load(); },
      teardown: function () {
        if (!state.open) return;
        tips.dismiss(root);
        state.open = false;
        state.visit++;
        state.focusOpenRouter = false;
        state.registerError = "";
        if (state.registering === "reading") state.registering = "";
        if (disposeRegistration) disposeRegistration();
        state.deleting = "";
        state.busy = "";
        state.gen++;
        state.toggleError = "";
        state.delegation = null;
        win.removeEventListener("ws:http-auth-changed", onChanged);
      },
      destroy: function () { this.teardown(); }
    };
  }

  window.WsSettingsHTTPAuth = {create: create};
})();
