// Home harness readiness. Local cards combine support choices and account
// status. Remote cards use only the projected harness providers. The shared
// installer owns its dialog and polling. Sign-in uses a separate visible-only
// poll so dismissing an install never interrupts a pending login.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var PRIMARY = [
    { id: "claude", name: "js.onboarding.harness.name.claude", glyph: "C" },
    { id: "codex", name: "js.onboarding.harness.name.codex", glyph: "X" },
    { id: "agy", name: "js.onboarding.harness.name.agy", glyph: "A" }
  ];
  var CHIP = {
    ready: "js.onboarding.harness.chip.ready",
    unknown: "js.harness_install.auth_unknown",
    signin: "js.onboarding.harness.chip.signin",
    missing_override: "js.onboarding.harness.chip.missing_override",
    missing: "js.onboarding.harness.chip.missing"
  };
  var SOURCE_KEY = {
    path: "js.onboarding.harness.source_path",
    registry_path: "js.onboarding.harness.source_registry_path",
    heuristic: "js.onboarding.harness.source_heuristic",
    explicit: "js.onboarding.harness.source_explicit"
  };
  var AUTH_STATUS = "/api/account/harness-auth/status";
  var POLL_MS = 900;
  var FRESH_MS = 3000;
  var PENDING = ["starting", "waiting", "cancelling"];

  function list(v) { return Array.isArray(v) ? v : []; }
  function pending(a) { return !!(a && PENDING.indexOf(a.state) >= 0); }
  function find(arr, id) {
    for (var i = 0; i < arr.length; i++) if (arr[i] && arr[i].harness === id) return arr[i];
    return null;
  }

  function disabledHarness(name, choices) {
    if (typeof wsDisabledHarness === "function" && wsDisabledHarness(name)) return true;
    var list = choices && Array.isArray(choices.disabled_harnesses) ? choices.disabled_harnesses : [];
    var key = String(name == null ? "" : name).trim().toLowerCase();
    if (key === "pi") key = "werk";
    return !!key && list.some(function (item) { return String(item == null ? "" : item).trim().toLowerCase() === key; });
  }
  function aggregate(choices, status, remote) {
    var hs = list(choices && choices.harnesses);
    var auths = list(status && (remote ? status.providers : status.harness_auth));
    var harnesses = PRIMARY.filter(function (p) {
      return !disabledHarness(p.id, choices) && (!remote || find(auths, p.id));
    }).map(function (p) {
      var c = find(hs, p.id), a = find(auths, p.id);
      // The binary snapshot reflects the installer's rescan before a cached
      // choices list can. Older daemons still supply readiness via choices.
      var available = (remote || (a && a.install)) ? a.available : c && c.available;
      var state = (a && a.binary_source === "missing_override") ? "missing_override"
        : !available ? "missing"
        : a && a.auth_required ? "signin"
        : remote && (!a.probed || a.probing || a.status === "unknown" || a.status === "usage unavailable") ? "unknown"
        : "ready";
      var signIn = a && a.sign_in;
      if (remote && status.sign_in && status.sign_in.harness === p.id) signIn = status.sign_in;
      var attempt = signIn && signIn.state && signIn.state !== "idle" ? signIn : null;
      return {
        id: p.id, name: p.name, glyph: p.glyph, state: state,
        error: (c && c.error) || "", lead: !!(c && c.lead),
        auth: a, canSignIn: !!(a && (remote ? a.available && state !== "missing_override" : a.auth_required && a.available !== false)), attempt: attempt,
        binaryPath: (!remote && a && typeof a.binary_path === "string" && a.binary_path.trim()) || "",
        binarySource: (a && typeof a.binary_source === "string" && a.binary_source.trim()) || "",
        configuredOverride: (!remote && a && typeof a.configured_override === "string" && a.configured_override.trim()) || "",
        version: (a && typeof a.version === "string" && a.version.trim()) || ""
      };
    });
    var pi = (status && status.pi_runtime) || null;
    return {
      harnesses: harnesses,
      readyCount: harnesses.filter(function (h) { return h.state === "ready"; }).length,
      pi: { known: !!pi, installed: !!(pi && pi.installed), version: (pi && pi.version) || "", installing: !!(pi && pi.installing) },
      choicesOk: remote ? !!status : !!choices, statusOk: !!status
    };
  }
  function load(api) {
    return Promise.all([api("/support/choices"), api("/api/account/status")]).then(function (r) {
      return { choices: r[0].ok ? r[0].data : null, status: r[1].ok ? r[1].data : null };
    });
  }
  function sig(a) {
    return a ? [a.attempt, a.state, a.mode, a.authorize_url, a.verify_url, a.user_code, !!a.stdin_ready, !!a.callback_ready, a.browser_error].join("|") : "";
  }
  function safeUrl(u) { return /^https:\/\//i.test(String(u || "")) ? String(u) : ""; }

  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var remote = ctx.local === false, installer = null;
    var st = {
      disposed: false, poll: 0, inflight: false, busy: "", attempt: null, msg: null, rescanMsg: null,
      raw: ctx.state.harnessRaw || null, data: null, paste: null, pasteFor: "",
      tierOpen: null, tierHarness: "", tierCtrl: null, loadGen: 0
    };
    function read() {
      if (!remote) return load(ctx.api);
      return ctx.api(AUTH_STATUS).then(function (r) {
        return { choices: null, status: r.ok && r.data && Array.isArray(r.data.providers) ? r.data : null };
      });
    }
    function syncRaw(raw, fromInstaller) {
      st.raw = ctx.state.harnessRaw = raw;
      st.data = ctx.state.harness = aggregate(raw.choices, raw.status, remote);
      if (fromInstaller) return;
      var providers = raw.status && (remote ? raw.status.providers : raw.status.harness_auth);
      if (!Array.isArray(providers)) return;
      if (!installer && window.WsHarnessInstall && providers.some(function (p) { return p.install; })) {
        installer = window.WsHarnessInstall.create({
          local: ctx.local === true, t: t, seen: seen, onProviders: onProviders,
          onSignIn: function (name) {
            var h = harnessOf(name);
            if (h && !st.disposed && !st.attempt) startSignIn(h);
          }
        });
      }
      if (installer) installer.sync(providers);
    }
    if (st.raw) syncRaw(st.raw);
    var root = el("div", "wob-step wob-harness");
    root.setAttribute("data-onboarding-step", "harness");
    host.appendChild(root);

    function adoptAttempt() {
      if (probing()) startPoll();
      if (st.attempt || !st.data) return;
      st.data.harnesses.forEach(function (h) {
        if (!st.attempt && pending(h.attempt)) st.attempt = Object.assign({ harness: h.id }, h.attempt);
      });
      if (st.attempt) startPoll();
    }
    function policyGenNow() { return typeof wsHarnessPolicyGen === "function" ? wsHarnessPolicyGen() : undefined; }
    function apply(raw, policyGen) {
      if (raw && raw.choices && typeof wsAdoptChoicesDisabled === "function") wsAdoptChoicesDisabled(raw.choices, policyGen);
      syncRaw(raw);
      ctx.state.harnessAt = Date.now();
      if (typeof ctx.changed === "function") ctx.changed();
    }
    // The controller updates its own buttons and log. Patch readiness only
    // when discovery changed, leaving tier edits and sign-in inputs mounted.
    function onProviders(providers) {
      if (st.disposed || remote) return;
      var before = st.data;
      syncRaw({ choices: st.raw.choices, status: Object.assign({}, st.raw.status, { harness_auth: providers }) }, true);
      ctx.state.harnessAt = Date.now();
      if (typeof ctx.changed === "function") ctx.changed();
      st.data.harnesses.forEach(function (h) {
        if (st.attempt && st.attempt.harness === h.id) return;
        var old = before.harnesses.find(function (p) { return p.id === h.id; });
        if (old && old.state === h.state && old.binaryPath === h.binaryPath && old.binarySource === h.binarySource &&
            old.version === h.version && old.configuredOverride === h.configuredOverride) return;
        var node = root.querySelector('.wob-card[data-harness="' + h.id + '"]');
        if (node) node.replaceWith(card(h));
      });
      var note = root.querySelector(".wob-none-ready");
      if (note) note.hidden = st.data.readyCount > 0;
    }
    function initTierSelection() {
      if (st.tierOpen !== null || !st.data) return;
      var ready = null, hs = st.data.harnesses || [];
      for (var i = 0; i < hs.length; i++) if (hs[i].state === "ready") { ready = hs[i]; break; }
      st.tierHarness = (ready && ready.id) || (hs[0] && hs[0].id) || "claude";
      st.tierOpen = !!ready;
    }
    function syncTierCards() {
      if (st.disposed || !root) return;
      var T = !remote && NS.tiers;
      var hs = st.data ? st.data.harnesses : [];
      hs.forEach(function (h) {
        var c = root.querySelector(".wob-card[data-harness=\"" + h.id + "\"]");
        if (!c) return;
        var active = !!(st.tierOpen && st.tierHarness === h.id);
        if (active) c.setAttribute("data-tier-open", "true");
        else c.removeAttribute("data-tier-open");
        var tb = c.querySelector("[data-onboarding-tier-toggle]");
        if (tb) {
          tb.textContent = t(active ? "js.onboarding.tiers.toggle_hide" : "js.onboarding.tiers.toggle_show");
          tb.setAttribute("aria-expanded", active ? "true" : "false");
        }
        var dg = c.querySelector(".wob-card-digest");
        if (T && dg) {
          var sum = T.summarize(h.id, ctx.state.snapshot);
          dg.textContent = sum.text || t("js.onboarding.tiers.all_default");
          dg.hidden = !sum.text;
        }
      });
    }
    function harnessOf(id) {
      var hs = st.data ? st.data.harnesses : [];
      for (var i = 0; i < hs.length; i++) if (hs[i].id === id) return hs[i];
      return null;
    }
    function refresh() {
      var gen = ++st.loadGen, policyGen = policyGenNow();
      st.busy = "recheck";
      render();
      return read().then(function (raw) {
        if (st.disposed || gen !== st.loadGen) return;
        st.busy = "";
        apply(raw, policyGen);
        adoptAttempt();
        render();
      });
    }
    function availableCount() {
      return st.data.harnesses.filter(function (h) {
        return h.state === "ready" || h.state === "signin" || h.state === "unknown";
      }).length;
    }
    function rescan() {
      var gen = ++st.loadGen, policyGen = policyGenNow();
      var prevAvailable = availableCount();
      st.busy = "rescan";
      st.rescanMsg = null;
      render();
      var req = typeof ctx.postJson === "function"
        ? ctx.postJson("/api/account/harness-binary/rescan", {})
        : Promise.resolve({ ok: true, status: 200 });
      return req.then(function (r) {
        if (st.disposed) return;
        if (gen !== st.loadGen) { if (st.busy === "rescan") { st.busy = ""; render(); } return; }
        if (remote ? !r.ok || !r.data || !Array.isArray(r.data.providers) : !r.ok && r.status !== 404) {
          st.busy = "";
          st.rescanMsg = { kind: "err", text: t("js.onboarding.harness.rescan_failed") };
          render();
          return;
        }
        var refreshed = remote ? Promise.resolve({ choices: null, status: r.data }) : read();
        return refreshed.then(function (raw) {
          if (st.disposed || gen !== st.loadGen) return;
          st.busy = "";
          apply(raw, policyGen);
          adoptAttempt();
          var nextAvailable = availableCount();
          st.rescanMsg = nextAvailable > prevAvailable
            ? { kind: "ok", text: t("js.onboarding.harness.rescan_found") }
            : { kind: "", text: t("js.onboarding.harness.rescan_none") };
          render();
        });
      });
    }
    function seen() { return typeof ctx.seen !== "function" || ctx.seen(); }
    function probing() {
      var agy = remote && harnessOf("agy");
      return !!(agy && agy.auth.probing);
    }
    function startPoll() {
      if (st.poll || st.disposed || !seen()) return;
      st.poll = setInterval(tick, POLL_MS);
    }
    // onSeen pauses the poll while the card cannot be seen and resumes it,
    // reading at once, only for an attempt still pending.
    function onSeen(on) {
      if (st.disposed) return;
      if (installer) installer.visibility();
      if (!on) { stopPoll(); return; }
      if (pending(st.attempt) || probing()) { startPoll(); tick(); }
    }
    st.off = typeof ctx.onSeen === "function" ? ctx.onSeen(onSeen) : null;
    function stopPoll() {
      if (!st.poll) return;
      clearInterval(st.poll);
      st.poll = 0;
    }
    function tick() {
      if (st.inflight || st.disposed || !seen()) return;
      if (!st.attempt && !probing()) { stopPoll(); return; }
      st.inflight = true;
      var policyGen = policyGenNow();
      var attempt = st.attempt;
      ctx.api(remote ? AUTH_STATUS : "/api/account/status").then(function (r) {
        st.inflight = false;
        if (st.disposed || st.attempt !== attempt || policyGen !== policyGenNow()) return;
        if (!r.ok || !r.data || (remote && !Array.isArray(r.data.providers))) return;
        apply({ choices: st.raw ? st.raw.choices : null, status: r.data }, policyGen);
        if (!st.attempt) {
          if (!probing()) { stopPoll(); render(); }
          return;
        }
        var h = harnessOf(st.attempt.harness), a = h && h.attempt;
        if (a && (!a.attempt || !st.attempt.attempt || a.attempt === st.attempt.attempt) && pending(a)) {
          // Redraw only when the attempt changed, so a pasted code keeps focus.
          var was = sig(st.attempt);
          st.attempt = Object.assign({ harness: st.attempt.harness }, a);
          if (sig(st.attempt) !== was) render();
          return;
        }
        var who = st.attempt.harness;
        if (!probing()) stopPoll();
        st.attempt = null;
        if (a && a.state === "succeeded") {
          st.msg = { id: who, kind: "ok", text: t("js.onboarding.harness.signin_done") };
          if (!remote) refreshQuiet();
        } else if (a && a.state === "failed") st.msg = { id: who, kind: "err", text: t("js.onboarding.harness.signin_failed", a.reason || a.state) };
        render();
      });
    }
    function startSignIn(h) {
      st.busy = "signin:" + h.id;
      st.msg = null;
      render();
      var body = { harness: h.id };
      if (remote) {
        body.copy_only = true;
        if (h.id === "codex") body.mode = "device_auth";
      }
      ctx.postJson("/api/account/harness-auth/start", body).then(function (r) {
        if (st.disposed) return;
        st.busy = "";
        if (!r.ok || !r.data) {
          st.msg = { id: h.id, kind: "err", text: t("js.onboarding.harness.signin_failed", (r.data && r.data.error) || r.status) };
          render();
          return;
        }
        st.attempt = Object.assign({ state: "starting" }, r.data, body);
        startPoll();
        render();
      });
    }
    function cancelSignIn() {
      var a = st.attempt;
      if (!probing()) stopPoll();
      st.attempt = null;
      render();
      if (a) ctx.postJson("/api/account/harness-auth/cancel", { harness: a.harness, attempt: a.attempt });
    }
    function submitCode(value) {
      var a = st.attempt;
      if (!a || !value) return;
      ctx.postJson("/api/account/harness-auth/complete", { harness: a.harness, attempt: a.attempt, input: value }).then(function (r) {
        if (st.disposed || r.ok) return;
        st.msg = { id: a.harness, kind: "err", text: t("js.onboarding.harness.signin_failed", (r.data && r.data.error) || r.status) };
        render();
      });
    }

    function reverify() {
      st.busy = "reverify";
      st.msg = null;
      render();
      ctx.postJson("/api/account/harness-auth/reverify", { harness: "agy" }).then(function (r) {
        if (st.disposed) return;
        st.busy = "";
        if (r.ok && r.data && r.data.harness === "agy") {
          var providers = st.raw.status.providers.map(function (p) { return p.harness === "agy" ? r.data : p; });
          apply({ choices: null, status: { providers: providers } });
          if (r.data.probing) startPoll();
        } else st.msg = { id: "agy", kind: "err", text: t("js.harness_install.reverify_failed") };
        render();
      });
    }
    function chip(state) {
      var c = el("span", "wob-chip", t(CHIP[state]));
      c.setAttribute("data-tone", state === "ready" ? "ok" : (state === "signin" || state === "missing_override") ? "warn" : "muted");
      return c;
    }
    // attemptPanel keeps one paste input per attempt so a re-render while the
    // user types keeps the field and its focus.
    function attemptPanel(h) {
      var a = st.attempt, box = el("div", "wob-attempt");
      box.setAttribute("data-onboarding-attempt", h.id);
      box.setAttribute("role", "status");
      box.appendChild(el("p", "wob-attempt-text", t("js.onboarding.harness.signin_waiting")));
      var device = a.mode === "device_auth" || (remote && h.id === "codex");
      var url = safeUrl(device ? a.verify_url : a.authorize_url);
      if (url) {
        var link = el("a", "wob-link", t("js.onboarding.harness.signin_url"));
        link.href = url;
        link.target = "_blank";
        link.rel = "noopener noreferrer";
        box.appendChild(link);
      }
      if (device && a.user_code) {
        box.appendChild(el("p", "wob-card-note", t("js.harness_install.device_code")));
        box.appendChild(el("code", "wob-device-code", a.user_code));
      }
      if (!device && (a.stdin_ready || a.callback_ready)) {
        if (!st.paste || st.pasteFor !== a.attempt) {
          st.pasteFor = a.attempt;
          st.paste = el("form", "wob-paste");
          var inp = el("input", "wob-input");
          inp.type = "text";
          inp.autocomplete = "off";
          inp.setAttribute("aria-label", t("js.onboarding.harness.signin_paste"));
          inp.placeholder = t("js.onboarding.harness.signin_paste");
          st.paste.appendChild(inp);
          var go = el("button", "wob-btn wob-ghost", t("js.onboarding.harness.signin_submit"));
          go.type = "submit";
          st.paste.appendChild(go);
          st.paste.addEventListener("submit", function (e) { e.preventDefault(); submitCode(String(inp.value || "").trim()); });
        }
        box.appendChild(st.paste);
      }
      box.appendChild(button("wob-btn wob-ghost wob-cancel", t("js.onboarding.harness.signin_cancel"), cancelSignIn));
      return box;
    }
    function card(h) {
      var T = !remote && NS.tiers;
      var activeTier = !!(T && st.tierOpen && st.tierHarness === h.id);
      var c = el("article", "wob-card");
      c.setAttribute("data-harness", h.id);
      c.setAttribute("data-state", h.state);
      if (activeTier) c.setAttribute("data-tier-open", "true");
      var head = el("div", "wob-card-head");
      var g = el("span", "wob-glyph", h.glyph);
      g.setAttribute("aria-hidden", "true");
      head.appendChild(g);
      head.appendChild(el("span", "wob-card-name", t(h.name)));
      head.appendChild(chip(h.state));
      c.appendChild(head);
      if (h.state === "ready" && h.binaryPath) {
        var found = el("div", "wob-found");
        var pNode = el("span", "wob-bin-path", h.binaryPath);
        pNode.title = h.binaryPath;
        found.appendChild(pNode);
        var meta = el("div", "wob-bin-meta");
        var srcKey = SOURCE_KEY[h.binarySource];
        if (srcKey) meta.appendChild(el("span", "wob-bin-pill", t(srcKey)));
        if (h.version) meta.appendChild(el("span", "wob-bin-pill mono", h.version));
        if (meta.children.length) found.appendChild(meta);
        c.appendChild(found);
      }
      var preview = installer && h.auth && h.auth.install;
      var note = "";
      if (h.state === "missing_override") {
        note = remote ? t("js.harness_install.remote_override") : t("js.onboarding.harness.missing_override_hint", h.configuredOverride);
      } else if (h.state === "missing" && !preview) {
        note = t(remote ? "js.harness_install.remote_missing" : "js.onboarding.harness.missing_hint");
      } else if (!remote && h.state === "signin") {
        note = t(h.canSignIn ? "js.onboarding.harness.signin_here" : "js.onboarding.harness.signin_hint");
      }
      if (note) c.appendChild(el("p", "wob-card-note", note));
      if (T) {
        var sum = T.summarize(h.id, ctx.state.snapshot);
        var dg = el("p", "wob-card-digest", sum.text || "");
        dg.hidden = !sum.text;
        c.appendChild(dg);
      }
      var msg = st.msg && st.msg.id === h.id ? st.msg : null;
      if (msg) {
        var m = el("p", "wob-feedback", msg.text);
        m.setAttribute("data-kind", msg.kind);
        c.appendChild(m);
      }
      if (st.attempt && st.attempt.harness === h.id) {
        c.appendChild(attemptPanel(h));
        return c;
      }
      var acts = el("div", "wob-card-acts");
      // The installer paints the Home header and actions together.
      c.appendChild(acts);
      // A broken override needs a path repair. Keep an existing attempt
      // accessible for the installer's post-rescan recovery dialog.
      if (preview && (h.state !== "missing_override" || (ctx.local === true && preview.can_run === true && h.auth.install_attempt))) {
        installer.actions(acts, h.auth, t(h.name), "home");
      }
      if (h.canSignIn && (remote || h.state === "signin")) {
        var s = button("wob-btn wob-primary", t("js.onboarding.harness.sign_in"), function () { startSignIn(h); });
        s.disabled = !!st.busy || !!st.attempt;
        acts.appendChild(s);
      } else if (!remote && (h.state === "signin" || h.state === "missing_override")) {
        var openAcc = button("wob-btn wob-ghost", t("js.onboarding.harness.open_account"), function () {
          ctx.openSettings(h.state === "missing_override" ? "/settings?section=account&provider=" + h.id : "/settings?section=account");
        });
        if (h.state === "missing_override") openAcc.setAttribute("data-onboarding-open-account", h.id);
        acts.appendChild(openAcc);
      }
      if (h.state === "missing" || (remote && h.state === "missing_override")) {
        var isRescanning = st.busy === "rescan";
        var rs = button(preview ? "wob-btn wob-ghost wob-recheck" : "wob-btn wob-primary wob-recheck", "", rescan);
        rs.disabled = !!st.busy;
        rs.setAttribute("data-onboarding-rescan", h.id);
        var ico = isRescanning ? el("span", "wob-spin") : el("span", "wob-rescan-ico", "↻");
        ico.setAttribute("aria-hidden", "true");
        rs.appendChild(ico);
        rs.appendChild(el("span", "", t(isRescanning ? "js.onboarding.harness.rescanning" : "js.onboarding.harness.rescan")));
        acts.appendChild(rs);
      } else if (remote && h.id === "agy" && h.canSignIn) {
        var verify = button("wob-btn wob-ghost wob-recheck", t("js.harness_install.reverify"), reverify);
        verify.setAttribute("data-onboarding-reverify", h.id);
        verify.disabled = !!st.busy || !!st.attempt || probing();
        acts.appendChild(verify);
      } else if (!remote && h.state === "signin") {
        var re = button("wob-btn wob-ghost wob-recheck", t("js.onboarding.harness.recheck"), refresh);
        re.disabled = st.busy === "recheck";
        acts.appendChild(re);
      }
      if (T) {
        var tb = button("wob-btn wob-ghost wob-card-tier-btn", t(activeTier ? "js.onboarding.tiers.toggle_hide" : "js.onboarding.tiers.toggle_show"), function () {
          if (st.tierOpen && st.tierHarness === h.id) st.tierOpen = false;
          else { st.tierHarness = h.id; st.tierOpen = true; }
          render();
        });
        tb.setAttribute("data-onboarding-tier-toggle", h.id);
        tb.setAttribute("aria-expanded", activeTier ? "true" : "false");
        acts.appendChild(tb);
      }
      if (!acts.children.length) acts.remove();
      return c;
    }
    function piRow(pi) {
      var row = el("div", "wob-pi");
      row.setAttribute("data-onboarding-pi", pi.installed ? "installed" : "missing");
      row.appendChild(el("span", "wob-pi-name", t("js.onboarding.harness.pi")));
      row.appendChild(el("span", "wob-opt", t("js.onboarding.harness.optional")));
      var c = el("span", "wob-chip", pi.installed ? t("js.onboarding.harness.pi_installed", pi.version || "") : t("js.onboarding.harness.chip.missing"));
      c.setAttribute("data-tone", pi.installed ? "ok" : "muted");
      row.appendChild(c);
      row.appendChild(el("span", "wob-foot-sp"));
      row.appendChild(button("wob-link", t("js.onboarding.harness.open_account"), function () { ctx.openSettings("/settings?section=account"); }));
      return row;
    }
    function render() {
      if (st.disposed) return;
      var nonSW = !remote && (typeof ctx.isNonSWCopy === "function"
        ? !!ctx.isNonSWCopy()
        : !!(window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.isNonSWCopy === "function" && window.WsWorkflowModeUI.isNonSWCopy(ctx.state.projectSnapshot || ctx.state.snapshot)));
      root.textContent = "";
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.harness.title")));
      root.appendChild(el("p", "wob-step-lead", t(nonSW ? "js.onboarding.harness.non_sw.lead" : "js.onboarding.harness.lead")));
      if (!st.data) {
        var wait = el("p", "wob-loading", t("js.onboarding.harness.loading"));
        wait.setAttribute("role", "status");
        root.appendChild(wait);
        return;
      }
      if (!st.data.choicesOk) {
        root.appendChild(el("p", "wob-note", t("js.onboarding.harness.unavailable")));
        if (remote) {
          var retry = button("wob-btn wob-ghost", t("js.onboarding.harness.recheck"), refresh);
          retry.disabled = !!st.busy;
          root.appendChild(retry);
          return;
        }
      }
      if (st.tierCtrl && typeof st.tierCtrl.dispose === "function") {
        st.tierCtrl.dispose();
        st.tierCtrl = null;
      }
      if (!remote) initTierSelection();
      var cards = el("div", "wob-cards");
      st.data.harnesses.forEach(function (h) { cards.appendChild(card(h)); });
      root.appendChild(cards);
      if (st.rescanMsg) {
        var rm = el("p", "wob-feedback", st.rescanMsg.text);
        rm.setAttribute("role", "status");
        rm.setAttribute("data-onboarding-rescan-status", st.rescanMsg.kind || "info");
        if (st.rescanMsg.kind) rm.setAttribute("data-kind", st.rescanMsg.kind);
        root.appendChild(rm);
      }
      if (remote) return;
      if (st.tierOpen && !st.data.harnesses.some(function (h) { return h.id === st.tierHarness; })) {
        st.tierOpen = false;
        st.tierHarness = "";
      }
      if (NS.tiers && st.tierOpen) {
        var tierSlot = el("div", "wob-tiers-slot");
        root.appendChild(tierSlot);
        st.tierCtrl = NS.tiers.mount(ctx, tierSlot, {
          harness: st.tierHarness,
          harnesses: st.data.harnesses,
          choices: st.raw && st.raw.choices,
          onSelect: function (id) { st.tierHarness = id; syncTierCards(); },
          onClose: function () { st.tierOpen = false; render(); },
          onMutated: function () { if (!st.disposed) syncTierCards(); }
        });
      }
      root.appendChild(piRow(st.data.pi));
      var none = el("p", "wob-note wob-none-ready", t("js.onboarding.harness.none_ready"));
      none.hidden = st.data.readyCount > 0;
      root.appendChild(none);
    }

    // A readiness the card read a moment ago is fresh; an older one is read
    // again quietly, so a return to this chapter shows a sign-in finished
    // meanwhile and resumes polling one still pending.
    var fresh = st.data && Date.now() - (ctx.state.harnessAt || 0) < FRESH_MS;
    if (st.data) { adoptAttempt(); render(); if (!fresh) refreshQuiet(); } else refresh();
    function refreshQuiet() {
      var gen = ++st.loadGen, policyGen = policyGenNow();
      return read().then(function (raw) {
        if (st.disposed || gen !== st.loadGen) return;
        apply(raw, policyGen);
        adoptAttempt();
        render();
      });
    }
    var eventDoc = remote ? null : (typeof window !== "undefined" && window.parent && window.parent !== window && window.parent.document) || (typeof document !== "undefined" ? document : null);
    function onAccountChanged(event) {
      var detail = event && event.detail;
      if (detail && Array.isArray(detail.disabled_harnesses) && typeof wsSetDisabledHarnesses === "function") {
        wsSetDisabledHarnesses(detail.disabled_harnesses);
        if (!st.disposed && st.data) render();
      }
      if (!st.disposed) refreshQuiet();
    }
    if (eventDoc && typeof eventDoc.addEventListener === "function") {
      eventDoc.addEventListener("ws-account-changed", onAccountChanged);
    }
    return {
      dispose: function () {
        st.disposed = true;
        if (installer) installer.destroy();
        stopPoll();
        if (eventDoc && typeof eventDoc.removeEventListener === "function") {
          eventDoc.removeEventListener("ws-account-changed", onAccountChanged);
        }
        if (st.tierCtrl && typeof st.tierCtrl.dispose === "function") { st.tierCtrl.dispose(); st.tierCtrl = null; }
        if (st.off) { st.off(); st.off = null; }
        root.remove();
      },
      refresh: refresh,
      sync: function () {
        if (st.disposed) return;
        if (ctx.state.harnessRaw && ctx.state.harnessRaw !== st.raw) {
          syncRaw(ctx.state.harnessRaw);
          adoptAttempt();
        }
        render();
      },
      seen: onSeen,
      polling: function () { return !!st.poll; },
      attempt: function () { return st.attempt; }
    };
  }

  NS.harness = { mount: mount, aggregate: aggregate, load: load, POLL_MS: POLL_MS };
})();
