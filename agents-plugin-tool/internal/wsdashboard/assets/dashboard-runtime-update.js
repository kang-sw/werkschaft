;(function () {
  // Runtime update notice (window.WsRuntimeUpdate). A desktop shell that
  // stages a newer daemon runtime offers werkschaftDesktop.runtimeUpdate:
  // state() -> Promise<{ pending, applying, error }>, onChange(cb) ->
  // unsubscribe, apply() -> Promise<{ ok, error? }> (a user click only) and
  // dismiss(). pending is null or { version, current, channel, minorChange }.
  // The top frame shows one sticky toast while an update is pending: the
  // version, a warning when the minor version changes (sessions on the old
  // minor need their plugin updated or restarted), the last error, and
  // [Restart service]. The toast is keyed by what it shows and rebuilt only
  // when that changes; it hides while the shell applies, and its close
  // button dismisses this version. No timers or frames run while idle.
  if (typeof window === "undefined" || window.WsRuntimeUpdate) return;

  // English copy used until the client tables carry the runtimeupdate keys.
  var EN = {
    ready: "Werkschaft background service v{0} is ready.",
    minor: "Minor version change (v{0} -> v{1}): sessions still on v{0} must update or restart their plugin.",
    failed: "Background service update failed: {0}",
    restart: "Restart service",
    close: "Close"
  };
  // Explicit full keys, so the i18n key sweep discovers every
  // js.runtimeupdate.* lookup by its double-quoted literal.
  var KEYS = {
    ready: "js.runtimeupdate.ready",
    minor: "js.runtimeupdate.minor",
    failed: "js.runtimeupdate.failed",
    restart: "js.runtimeupdate.restart",
    close: "js.runtimeupdate.close"
  };

  function fill(s, args) {
    return String(s).replace(/\{(\d+)\}/g, function (m, i) { return Number(i) < args.length ? String(args[Number(i)]) : m; });
  }

  function translator(t) {
    return function (name) {
      var args = Array.prototype.slice.call(arguments, 1);
      var key = KEYS[name] || name, s = key;
      if (typeof t === "function") { try { s = t.apply(null, [key].concat(args)); } catch (e) { s = key; } }
      return typeof s === "string" && s && s !== key ? s : fill(EN[name], args);
    };
  }

  // core is [major, minor] of a version string ("v0.55.1-rc.1" -> [0, 55]),
  // or null when it has none.
  function core(v) {
    var m = /^v?(\d+)\.(\d+)/.exec(typeof v === "string" ? v.trim() : "");
    return m ? [Number(m[1]), Number(m[2])] : null;
  }

  function minorChanged(pending) {
    if (!pending) return false;
    if (pending.minorChange === true) return true;
    var a = core(pending.version), b = core(pending.current);
    return !!(a && b && (a[0] !== b[0] || a[1] !== b[1]));
  }

  function errorText(e) {
    if (typeof e === "string") return e;
    if (e && typeof e.message === "string") return e.message;
    return e == null ? "" : String(e);
  }

  // mount wires the notice to win's runtimeUpdate bridge and returns
  // { render, destroy }, or null when this window has no such bridge.
  function mount(win, opts) {
    opts = opts || {};
    if (!win || win !== win.top) return null;
    var doc = win.document;
    if (doc && doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-login-gate")) return null;
    var caps = win.WsDesktopCaps;
    if (!caps || typeof caps.has !== "function" || !caps.has("runtime-update.v1")) return null;
    var api = win.werkschaftDesktop && win.werkschaftDesktop.runtimeUpdate;
    if (!api || typeof api.state !== "function" || typeof api.onChange !== "function") return null;
    var toasts = opts.toast || win.WsToast;
    if (!toasts || typeof toasts.show !== "function") return null;
    var t = opts.t || win.wsT, tr = translator(t);
    var closeLabel = typeof t === "function" ? t("js.runtimeupdate.close") : "";
    if (typeof closeLabel !== "string" || !closeLabel || closeLabel === "js.runtimeupdate.close") closeLabel = EN.close;

    var last = null, shown = null, shownKey = "", dismissed = "", changed = false, unsub = null;

    function close() {
      if (shown) { shown.close(); shown = null; }
    }

    function apply() {
      var res;
      try { res = api.apply(); } catch (e) { fail(errorText(e)); return; }
      Promise.resolve(res).then(function (r) {
        if (r && r.ok === false) fail(r.error ? errorText(r.error) : "failed");
      }, function (e) { fail(errorText(e) || "failed"); });
    }

    function fail(message) {
      var p = last && last.pending;
      if (!p) return;
      render({ pending: p, applying: false, error: message || "failed" });
    }

    function render(s) {
      last = s || null;
      var p = s && s.pending;
      var version = p && typeof p.version === "string" ? p.version : "";
      var minor = minorChanged(p);
      var error = s && s.error ? errorText(s.error) : "";
      var key = version && !(s && s.applying) && version !== dismissed
        ? [version, String(p.current || ""), minor ? 1 : 0, error].join("\n") : "";
      if (key === shownKey) return;
      close();
      shownKey = key;
      if (!key) return;
      var text = tr("ready", version);
      if (minor) {
        var from = core(p.current), to = core(p.version);
        text += " " + tr("minor", from ? from.join(".") : String(p.current || "?"), to ? to.join(".") : version);
      }
      if (error) text += " " + tr("failed", error);
      shown = toasts.show(text, {
        kind: minor || error ? "warn" : "info",
        sticky: true,
        dismiss: closeLabel,
        onClose: function () { shown = null; shownKey = ""; },
        onDismiss: function () {
          shown = null;
          dismissed = version;
          shownKey = "";
          if (typeof api.dismiss === "function") { try { api.dismiss(); } catch (e) {} }
        },
        // The toast closes itself before running an action; forget it so
        // the same notice (a repeated failure) can show again.
        actions: [{ label: tr("restart"), run: function () { shown = null; shownKey = ""; apply(); } }]
      });
    }

    try {
      unsub = api.onChange(function (s) { changed = true; render(s); });
    } catch (e) { unsub = null; }
    Promise.resolve().then(function () { return api.state(); }).then(function (s) {
      if (!changed) render(s);
    }, function () {});

    return {
      render: render,
      destroy: function () {
        close();
        if (typeof unsub === "function") { try { unsub(); } catch (e) {} }
        unsub = null;
      }
    };
  }

  var mounted = null;
  function autoMount() {
    if (!mounted) mounted = mount(window);
  }

  window.WsRuntimeUpdate = { mount: mount, minorChanged: minorChanged, core: core };
  if (typeof document !== "undefined" && !window.__wsRuntimeUpdateNoAuto) {
    window.addEventListener("werkschaft-update-ready", autoMount);
    autoMount();
  }
})();
