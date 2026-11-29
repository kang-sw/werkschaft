// --- Home onboarding Step 2: companion avatar (VRM) -----------------------------
// Lists the installed VRM packs (GET /api/companion/packs, renderer "vrm").
// With none, a dropzone and file picker import a .vrm the same way Settings
// does (POST /api/companion/packs/import-vrm, raw model/gltf-binary body),
// then turn the companion on with that pack through /api/config/set and tell
// open pages through the "ws-companion-packs" channel. With packs installed it
// offers a quick pick, the companion_enabled toggle, and a compact dropzone.
// The step never loads the companion brain; Next and Skip always proceed.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var PACK_KEY = "dashboard.companion_pack";
  var ENABLED_KEY = "dashboard.companion_enabled";
  // The daemon refuses a larger upload (companionVrmAssetCap); checking here
  // spares the transfer.
  var MAX_BYTES = 32 << 20;

  function vrmPacks(catalog) {
    var packs = catalog && Array.isArray(catalog.packs) ? catalog.packs : [];
    return packs.filter(function (p) { return p && p.renderer === "vrm" && p.id; });
  }
  // validate answers the i18n key of the reason a file is refused, or "".
  function validate(file) {
    if (!file) return "js.onboarding.vrm.invalid_ext";
    if (!/\.vrm$/i.test(String(file.name || ""))) return "js.onboarding.vrm.invalid_ext";
    if (typeof file.size === "number" && file.size > MAX_BYTES) return "js.onboarding.vrm.too_large";
    return "";
  }
  function stem(filename) {
    var base = String(filename || "avatar.vrm").replace(/^.*[/\\]/, "");
    return base.replace(/\.vrm$/i, "").trim() || "avatar";
  }
  function errorText(res, fallback) {
    var d = res && res.data;
    if (d) {
      if (typeof d.error === "string" && d.error) return d.error;
      if (d.error && typeof d.error.message === "string" && d.error.message) return d.error.message;
      if (d.listing && Array.isArray(d.listing.errors) && d.listing.errors.length) return d.listing.errors[0].message || fallback;
    }
    return fallback;
  }
  function importUrl(file) {
    return "/api/companion/packs/import-vrm?name=" + encodeURIComponent(stem(file.name)) +
      "&filename=" + encodeURIComponent(String(file.name || ""));
  }

  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var st = { disposed: false, loading: true, packs: [], active: "", enabled: false, busy: false, feedback: null, ready: "" };
    var root = el("div", "wob-step wob-vrm");
    root.setAttribute("data-onboarding-step", "vrm");
    host.appendChild(root);
    ctx.setNext(true);

    function load() {
      return Promise.all([ctx.api("/api/companion/packs"), ctx.config(PACK_KEY), ctx.config(ENABLED_KEY)]).then(function (r) {
        if (st.disposed) return;
        st.loading = false;
        st.packs = r[0].ok ? vrmPacks(r[0].data) : [];
        st.active = typeof r[1] === "string" ? r[1] : "";
        st.enabled = r[2] === true || r[2] === "true";
        render();
      });
    }
    // activate points the companion at a pack and turns it on; the shell
    // hears the change from the daemon's companion push.
    function activate(id) {
      return ctx.setConfig(PACK_KEY, id).then(function (a) {
        if (!a.ok) return a;
        return ctx.setConfig(ENABLED_KEY, true);
      }).then(function (b) {
        if (st.disposed) return b;
        if (b.ok) {
          st.active = id;
          st.enabled = true;
          remember(PACK_KEY, id);
          remember(ENABLED_KEY, true);
          ctx.notifyPacks(id);
        }
        return b;
      });
    }
    // remember keeps the wizard's cached snapshot in step with a write.
    function remember(key, value) {
      var snap = ctx.state.snapshot, list = snap && Array.isArray(snap.entries) ? snap.entries : null;
      if (!list) return;
      for (var i = 0; i < list.length; i++) if (list[i] && list[i].key === key) { list[i].value = value; return; }
      list.push({ key: key, value: value });
    }
    function handleFile(file) {
      if (st.busy || st.disposed) return;
      var bad = validate(file);
      if (bad) {
        st.feedback = { kind: "err", text: t(bad) };
        render();
        return;
      }
      st.busy = true;
      st.feedback = { kind: "info", text: t("js.onboarding.vrm.importing", file.name) };
      render();
      ctx.api(importUrl(file), { method: "POST", headers: { "Content-Type": "model/gltf-binary" }, body: file }).then(function (res) {
        if (st.disposed) return null;
        if (!res.ok || !res.data || !res.data.id) {
          st.feedback = { kind: "err", text: errorText(res, t("js.onboarding.vrm.import_failed")) };
          return null;
        }
        var pack = res.data;
        return activate(pack.id).then(function (w) {
          if (st.disposed) return;
          if (!w.ok) { st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") }; return; }
          st.ready = pack.name || pack.id;
          st.feedback = null;
          return ctx.api("/api/companion/packs").then(function (r) {
            if (!st.disposed && r.ok) st.packs = vrmPacks(r.data);
            if (!st.packs.some(function (p) { return p.id === pack.id; })) st.packs.push({ id: pack.id, name: pack.name, renderer: "vrm" });
          });
        });
      }).then(function () {
        st.busy = false;
        render();
      });
    }

    function dropzone(compact) {
      var z = el("div", "wob-drop" + (compact ? " wob-drop-compact" : ""));
      z.setAttribute("data-onboarding-drop", compact ? "compact" : "empty");
      z.setAttribute("role", "button");
      z.tabIndex = 0;
      z.setAttribute("aria-label", t("js.onboarding.vrm.choose"));
      if (st.busy) z.setAttribute("aria-busy", "true");
      var input = el("input", "wob-sr");
      input.type = "file";
      input.accept = ".vrm";
      input.tabIndex = -1;
      input.setAttribute("data-onboarding-file", "1");
      input.addEventListener("change", function () {
        var f = input.files && input.files[0];
        input.value = "";
        if (f) handleFile(f);
      });
      z.appendChild(input);
      var g = el("span", "wob-drop-glyph", "+");
      g.setAttribute("aria-hidden", "true");
      z.appendChild(g);
      var txt = el("span", "wob-drop-text");
      txt.appendChild(el("strong", "", t(compact ? "js.onboarding.vrm.add_another" : "js.onboarding.vrm.drop")));
      if (!compact) txt.appendChild(el("span", "wob-drop-sub", t("js.onboarding.vrm.drop_sub")));
      z.appendChild(txt);
      var pick = function () { if (!st.busy) input.click(); };
      z.addEventListener("click", function (e) { if (e.target !== input) pick(); });
      z.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); pick(); }
      });
      z.addEventListener("dragover", function (e) {
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
        z.setAttribute("data-over", "1");
      });
      z.addEventListener("dragleave", function () { z.removeAttribute("data-over"); });
      z.addEventListener("drop", function (e) {
        e.preventDefault();
        z.removeAttribute("data-over");
        var f = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
        if (f) handleFile(f);
      });
      return z;
    }
    function packCard(p) {
      var on = st.active === p.id;
      var c = el("article", "wob-pack");
      c.setAttribute("data-pack", p.id);
      if (on) c.setAttribute("data-active", "1");
      var g = el("span", "wob-glyph", String(p.name || p.id).charAt(0).toUpperCase());
      g.setAttribute("aria-hidden", "true");
      c.appendChild(g);
      c.appendChild(el("span", "wob-pack-name", p.name || p.id));
      var b = button("wob-btn " + (on ? "wob-ghost" : "wob-primary"), t(on ? "js.onboarding.vrm.in_use" : "js.onboarding.vrm.use"), function () {
        if (on || st.busy) return;
        st.busy = true;
        render();
        activate(p.id).then(function (w) {
          st.busy = false;
          st.feedback = w.ok ? null : { kind: "err", text: t("js.onboarding.vrm.save_failed") };
          render();
        });
      });
      b.disabled = on || st.busy;
      b.setAttribute("data-onboarding-use", p.id);
      c.appendChild(b);
      return c;
    }
    function toggle() {
      var lab = el("label", "wob-toggle");
      var box = el("input", "");
      box.type = "checkbox";
      box.checked = st.enabled;
      box.disabled = st.busy;
      box.setAttribute("data-onboarding-enabled", "1");
      box.addEventListener("change", function () {
        var want = !!box.checked;
        st.busy = true;
        ctx.setConfig(ENABLED_KEY, want).then(function (r) {
          if (st.disposed) return;
          st.busy = false;
          if (r.ok) { st.enabled = want; remember(ENABLED_KEY, want); ctx.notifyPacks(st.active); }
          else st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") };
          render();
        });
      });
      lab.appendChild(box);
      lab.appendChild(el("span", "wob-toggle-track"));
      lab.appendChild(el("span", "wob-toggle-label", t("js.onboarding.vrm.enabled")));
      return lab;
    }
    function render() {
      if (st.disposed) return;
      root.textContent = "";
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.vrm.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.vrm.lead")));
      if (st.loading) {
        var w = el("p", "wob-loading", t("js.onboarding.vrm.loading"));
        w.setAttribute("role", "status");
        root.appendChild(w);
        return;
      }
      if (st.ready) {
        var ok = el("p", "wob-ready", t("js.onboarding.vrm.ready", st.ready));
        ok.setAttribute("data-onboarding-ready", "1");
        root.appendChild(ok);
      }
      if (st.packs.length) {
        root.setAttribute("data-state", "populated");
        root.appendChild(el("p", "wob-sub", t("js.onboarding.vrm.packs")));
        var list = el("div", "wob-packs");
        st.packs.forEach(function (p) { list.appendChild(packCard(p)); });
        root.appendChild(list);
        root.appendChild(toggle());
        root.appendChild(dropzone(true));
      } else {
        root.setAttribute("data-state", "empty");
        root.appendChild(dropzone(false));
      }
      if (st.feedback) {
        var f = el("p", "wob-feedback", st.feedback.text);
        f.setAttribute("data-kind", st.feedback.kind);
        f.setAttribute("role", st.feedback.kind === "err" ? "alert" : "status");
        root.appendChild(f);
      }
      var acts = el("div", "wob-step-acts");
      var link = button("wob-link", t("js.onboarding.vrm.settings_link"), function () { ctx.openSettings("/settings?section=companion_avatars"); });
      acts.appendChild(link);
      if (!st.ready) {
        var skip = button("wob-link", t("js.onboarding.vrm.skip"), function () { ctx.next(); });
        skip.setAttribute("data-onboarding-vrm-skip", "1");
        acts.appendChild(skip);
      }
      root.appendChild(acts);
    }

    render();
    load();
    return {
      dispose: function () { st.disposed = true; root.remove(); },
      handleFile: handleFile
    };
  }

  NS.vrm = { mount: mount, validate: validate, stem: stem, vrmPacks: vrmPacks, errorText: errorText, importUrl: importUrl, MAX_BYTES: MAX_BYTES };
})();
