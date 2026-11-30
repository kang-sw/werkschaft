// --- Home onboarding Setup 2: the Companion -------------------------------------
// (1) What the Companion is: the Companion Messenger chat, an optional 3D VRM
// Co-Lead in the session rail, and a guide that spotlights the UI. (2) The
// 3-way activation level, dashboard.companion_level (/api/config/set): off
// leaves the step unfinished; messenger finishes it at once (no avatar needed)
// with quick links to open the Messenger and pick a persona; avatar finishes
// it once a VRM pack is picked. Below the avatar level the avatar tiers stay
// one collapsed, dimmed, inert opt-in note. At the avatar level: (3) the
// official cast: the official pack source (POST /api/companion/sources/fetch,
// then /install with the picked ID, both {source: "official"}) checked only on
// a click, with an honest note while the catalog is empty, and a male
// character placeholder that is not out yet; (4) bring your own .vrm: the
// installed VRM packs with a quick pick, a dropzone and file picker importing
// the same way Settings does (POST /api/companion/packs/import-vrm, raw
// model/gltf-binary body, 32 MB), and a link to the avatar settings. Picking
// an avatar sets the avatar level with it and tells open pages through the
// "ws-companion-packs" channel. The step never loads the companion brain.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var PACK_KEY = "dashboard.companion_pack";
  var LEVEL_KEY = "dashboard.companion_level";
  var ENABLED_KEY = "dashboard.companion_enabled";
  var LEVELS = ["off", "messenger", "avatar"];
  var LEVEL_LABELS = {
    off: "js.settings.key.dashboard.companion_level.off",
    messenger: "js.settings.key.dashboard.companion_level.messenger",
    avatar: "js.settings.key.dashboard.companion_level.avatar"
  };
  var OFFICIAL = "official";
  // The daemon refuses a larger upload (companionVrmAssetCap); checking here
  // spares the transfer.
  var MAX_BYTES = 32 << 20;
  var INSTALLABLE = ["available", "update", "other", "installed"];
  var FEATURES = [
    ["chat", "js.onboarding.vrm.feat_chat", "js.onboarding.vrm.feat_chat_text"],
    ["avatar", "js.onboarding.vrm.feat_avatar", "js.onboarding.vrm.feat_avatar_text"],
    ["guide", "js.onboarding.vrm.feat_guide", "js.onboarding.vrm.feat_guide_text"]
  ];

  // readLevel answers the stored level, else (an older daemon) the legacy
  // enabled flag, on meaning avatar.
  function readLevel(level, enabled) {
    if (LEVELS.indexOf(level) >= 0) return level;
    return enabled === true || enabled === "true" ? "avatar" : "off";
  }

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
  // officialPick answers the official listing's first pack an install can
  // take (a hand-made directory holding the ID refuses one), or null.
  function officialPick(listing) {
    var packs = listing && Array.isArray(listing.packs) ? listing.packs : [];
    for (var i = 0; i < packs.length; i++) {
      if (packs[i] && packs[i].id && INSTALLABLE.indexOf(packs[i].status) >= 0) return packs[i];
    }
    return null;
  }
  // installedPack answers whether an install result wrote (or already held)
  // the pack id, with no error on it.
  function installedPack(result, id) {
    var packs = result && result.listing && Array.isArray(result.listing.packs) ? result.listing.packs : [];
    for (var i = 0; i < packs.length; i++) {
      var p = packs[i];
      if (p && p.id === id) return !p.error && (p.installed === true || p.status === "installed");
    }
    return false;
  }

  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var st = { disposed: false, loading: true, packs: [], active: "", level: "off", busy: false, feedback: null, ready: "", official: { state: "idle", text: "" } };
    var root = el("div", "wob-step wob-vrm");
    root.setAttribute("data-onboarding-step", "vrm");
    host.appendChild(root);

    function load() {
      return Promise.all([ctx.api("/api/companion/packs"), ctx.config(PACK_KEY), ctx.config(LEVEL_KEY), ctx.config(ENABLED_KEY)]).then(function (r) {
        if (st.disposed) return;
        st.loading = false;
        st.packs = r[0].ok ? vrmPacks(r[0].data) : [];
        st.active = typeof r[1] === "string" ? r[1] : "";
        st.level = readLevel(r[2], r[3]);
        render();
      });
    }
    function reloadPacks(extra) {
      return ctx.api("/api/companion/packs").then(function (r) {
        if (st.disposed) return;
        if (r.ok) st.packs = vrmPacks(r.data);
        if (extra && !st.packs.some(function (p) { return p.id === extra.id; })) st.packs.push({ id: extra.id, name: extra.name, renderer: "vrm" });
      });
    }
    // activate points the companion at a pack and sets the avatar level; the
    // shell hears the change from the daemon's companion push.
    function activate(id) {
      return ctx.setConfig(PACK_KEY, id).then(function (a) {
        if (!a.ok) return a;
        return ctx.setConfig(LEVEL_KEY, "avatar");
      }).then(function (b) {
        if (st.disposed) return b;
        if (b.ok) {
          st.active = id;
          st.level = "avatar";
          ctx.remember(PACK_KEY, id);
          ctx.remember(LEVEL_KEY, "avatar");
          ctx.notifyPacks(id);
        }
        return b;
      });
    }
    // setLevel writes dashboard.companion_level (the daemon mirrors the
    // legacy enabled flag in the same write).
    function setLevel(want) {
      if (st.busy || st.disposed || want === st.level || LEVELS.indexOf(want) < 0) return;
      st.busy = true;
      render();
      ctx.setConfig(LEVEL_KEY, want).then(function (r) {
        if (st.disposed) return;
        st.busy = false;
        if (r.ok) {
          st.level = want;
          if (want !== "avatar") st.ready = ""; // "<Name> is your 3D companion now." no longer holds
          ctx.remember(LEVEL_KEY, want);
          ctx.notifyPacks(st.active);
        }
        else st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") };
        render();
      });
    }
    function picked(name) {
      st.ready = name;
      st.feedback = null;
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
          if (st.disposed) return null;
          if (!w.ok) { st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") }; return null; }
          picked(pack.name || pack.id);
          return reloadPacks(pack);
        });
      }).then(function () {
        st.busy = false;
        render();
      });
    }
    // official checks the official source and installs its first pack. An
    // empty catalog is not an error: the note points at the dropzone below.
    function official() {
      if (st.busy || st.disposed) return;
      st.busy = true;
      st.official = { state: "checking", text: t("js.onboarding.vrm.official_checking") };
      render();
      var fail = function (res) {
        st.official = { state: "error", text: errorText(res, t("js.onboarding.vrm.official_failed")) };
      };
      ctx.postJson("/api/companion/sources/fetch", { source: OFFICIAL }).then(function (res) {
        if (st.disposed) return null;
        var listing = res.data && res.data.listing;
        var pick = res.ok ? officialPick(listing) : null;
        if (!pick) {
          var none = res.ok && listing && Array.isArray(listing.packs) && listing.packs.length === 0 && !(listing.errors && listing.errors.length);
          if (none) st.official = { state: "empty", text: t("js.onboarding.vrm.official_empty") };
          else fail(res);
          return null;
        }
        var name = pick.name || pick.id;
        var installed = pick.status === "installed" ? Promise.resolve(true) : (function () {
          st.official = { state: "installing", text: t("js.onboarding.vrm.official_installing", name) };
          render();
          return ctx.postJson("/api/companion/sources/install", { source: OFFICIAL, ids: [pick.id] }).then(function (r) {
            if (r.ok && installedPack(r.data, pick.id)) return true;
            fail(r);
            return false;
          });
        })();
        return installed.then(function (ok) {
          if (!ok || st.disposed) return null;
          return activate(pick.id).then(function (w) {
            if (st.disposed) return null;
            if (!w.ok) { st.official = { state: "error", text: t("js.onboarding.vrm.save_failed") }; return null; }
            st.official = { state: "done", text: "" };
            picked(name);
            return reloadPacks({ id: pick.id, name: name });
          });
        });
      }).then(function () {
        st.busy = false;
        render();
      });
    }

    function tier(id, label, dim) {
      var s = el("section", "wob-tier");
      s.setAttribute("data-tier", id);
      if (dim) {
        s.setAttribute("data-dim", "1");
        s.setAttribute("inert", "");
        s.setAttribute("aria-disabled", "true");
      }
      var head = el("p", "wob-tier-label");
      head.appendChild(el("span", "", t(label)));
      s.appendChild(head);
      return s;
    }
    function tierPill(s, text) {
      var pill = el("span", "wob-tier-pill", text);
      s.querySelector(".wob-tier-label").appendChild(pill);
      return pill;
    }
    function about() {
      var s = tier("about", "js.onboarding.vrm.tier_about", false);
      var ul = el("ul", "wob-feats");
      FEATURES.forEach(function (f) {
        var li = el("li", "wob-feat");
        li.setAttribute("data-feature", f[0]);
        var g = el("span", "wob-feat-glyph");
        g.setAttribute("aria-hidden", "true");
        li.appendChild(g);
        var body = el("span", "wob-feat-body");
        body.appendChild(el("strong", "wob-feat-title", t(f[1])));
        body.appendChild(el("span", "wob-feat-text", t(f[2])));
        li.appendChild(body);
        ul.appendChild(li);
      });
      s.appendChild(ul);
      return s;
    }
    // activeName answers the picked pack's display name, or "".
    function activeName() {
      if (st.ready) return st.ready;
      // "auto" speaks through the first installed pack.
      var p = st.active === "auto" ? st.packs[0] : st.packs.filter(function (x) { return x.id === st.active; })[0];
      return p ? (p.name || p.id) : st.active;
    }
    function ready(kind, text) {
      var box = el("div", "wob-ready");
      box.setAttribute("data-onboarding-ready", kind);
      box.setAttribute("role", "status");
      box.appendChild(el("p", "wob-ready-head", text));
      return box;
    }
    function messengerReady() {
      var box = ready("messenger", t("js.onboarding.vrm.messenger_ready"));
      var acts = el("div", "wob-ready-actions");
      if (ctx.shell && ctx.shell.available()) {
        var open = button("wob-link-pill", t("js.onboarding.vrm.open_messenger"), function () { ctx.shell.post("open-messenger", {}); });
        open.setAttribute("data-onboarding-open-messenger", "1");
        acts.appendChild(open);
      }
      var persona = button("wob-link-pill", t("js.onboarding.vrm.pick_persona"), function () { ctx.openSettings("/settings?section=companion_soul"); });
      persona.setAttribute("data-onboarding-persona", "1");
      acts.appendChild(persona);
      box.appendChild(acts);
      return box;
    }
    function choice() {
      var s = tier("enable", "js.onboarding.vrm.tier_enable", false);
      s.querySelector(".wob-tier-label").appendChild(el("code", "wob-tier-key", LEVEL_KEY));
      var seg = el("div", "wob-seg");
      seg.setAttribute("role", "radiogroup");
      seg.setAttribute("aria-label", t("js.onboarding.vrm.tier_enable"));
      LEVELS.forEach(function (id) {
        var b = button("wob-seg-btn", t(LEVEL_LABELS[id]), function () { setLevel(id); });
        b.setAttribute("role", "radio");
        b.setAttribute("aria-checked", st.level === id ? "true" : "false");
        b.setAttribute("data-onboarding-level", id);
        b.setAttribute("data-tier-choice", id);
        b.disabled = st.busy;
        seg.appendChild(b);
      });
      s.appendChild(seg);
      if (st.level === "off") s.appendChild(el("p", "wob-tier-note", t("js.onboarding.vrm.off_note")));
      else if (st.level === "messenger") s.appendChild(messengerReady());
      else if (st.active) s.appendChild(ready("avatar", t("js.onboarding.vrm.ready", activeName())));
      else s.appendChild(el("p", "wob-tier-note", t("js.onboarding.vrm.avatar_note")));
      return s;
    }
    // optIn is the collapsed avatar tier below the avatar level: one dimmed,
    // inert note that the avatar level opens the cast and the upload.
    function optIn() {
      var s = tier("avatar", "js.onboarding.vrm.tier_avatar", true);
      tierPill(s, t("js.onboarding.vrm.avatar_optional"));
      s.appendChild(el("p", "wob-tier-note", t(st.level === "messenger" ? "js.onboarding.vrm.messenger_cast_note" : "js.onboarding.vrm.off_cast_note")));
      return s;
    }
    function silhouette(kind) {
      var sil = el("span", "wob-sil");
      sil.setAttribute("data-sil", kind);
      sil.setAttribute("aria-hidden", "true");
      return sil;
    }
    function cast() {
      var s = tier("official", "js.onboarding.vrm.tier_avatar", false);
      tierPill(s, t("js.onboarding.vrm.avatar_active"));
      var grid = el("div", "wob-cast");
      var o = st.official;
      var a = el("article", "wob-castcard");
      a.setAttribute("data-cast", "official");
      a.setAttribute("data-state", o.state);
      a.appendChild(silhouette("official"));
      var ab = el("div", "wob-cast-body");
      ab.appendChild(el("strong", "wob-cast-title", t("js.onboarding.vrm.official_title")));
      ab.appendChild(el("span", "wob-cast-text", t("js.onboarding.vrm.official_text")));
      var get = button("wob-btn wob-primary wob-cast-btn", t("js.onboarding.vrm.official_get"), official);
      get.setAttribute("data-onboarding-official", "1");
      get.disabled = st.busy || o.state === "empty" || o.state === "done";
      ab.appendChild(get);
      a.appendChild(ab);
      grid.appendChild(a);
      var m = el("article", "wob-castcard");
      m.setAttribute("data-cast", "male");
      m.setAttribute("aria-disabled", "true");
      m.appendChild(silhouette("male"));
      var mb = el("div", "wob-cast-body");
      var head = el("span", "wob-cast-head");
      head.appendChild(el("strong", "wob-cast-title", t("js.onboarding.vrm.male_title")));
      head.appendChild(el("span", "wob-pill", t("js.onboarding.vrm.soon")));
      mb.appendChild(head);
      mb.appendChild(el("span", "wob-cast-text", t("js.onboarding.vrm.male_text")));
      m.appendChild(mb);
      grid.appendChild(m);
      s.appendChild(grid);
      if (o.text) {
        var n = el("p", o.state === "error" ? "wob-feedback" : "wob-note", o.text);
        n.setAttribute("data-onboarding-official-note", o.state);
        n.setAttribute("role", o.state === "error" ? "alert" : "status");
        if (o.state === "error") n.setAttribute("data-kind", "err");
        s.appendChild(n);
      }
      return s;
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
      txt.appendChild(el("span", "wob-drop-sub", t("js.onboarding.vrm.drop_sub")));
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
      // Moving over the zone's own children fires dragleave on the zone; only
      // leaving the zone itself clears the highlight.
      z.addEventListener("dragleave", function (e) {
        if (e && e.relatedTarget && z.contains(e.relatedTarget)) return;
        z.removeAttribute("data-over");
      });
      z.addEventListener("drop", function (e) {
        e.preventDefault();
        z.removeAttribute("data-over");
        var f = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
        if (f) handleFile(f);
      });
      return z;
    }
    function packCard(p) {
      var on = st.level === "avatar" && st.active === p.id;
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
          if (st.disposed) return;
          st.busy = false;
          if (w.ok) picked(p.name || p.id);
          else st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") };
          render();
        });
      });
      b.disabled = on || st.busy;
      b.setAttribute("data-onboarding-use", p.id);
      c.appendChild(b);
      return c;
    }
    function byo() {
      var s = tier("byo", "js.onboarding.vrm.tier_byo", false);
      s.appendChild(el("p", "wob-tier-text", t("js.onboarding.vrm.byo_text")));
      if (st.packs.length) {
        s.appendChild(el("p", "wob-sub", t("js.onboarding.vrm.packs")));
        var list = el("div", "wob-packs");
        st.packs.forEach(function (p) { list.appendChild(packCard(p)); });
        s.appendChild(list);
      }
      s.appendChild(dropzone(st.packs.length > 0));
      var link = button("wob-link", t("js.onboarding.vrm.settings_link"), function () { ctx.openSettings("/settings?section=companion_avatars"); });
      link.setAttribute("data-onboarding-settings", "companion");
      var acts = el("div", "wob-step-acts");
      acts.appendChild(link);
      s.appendChild(acts);
      return s;
    }
    function render() {
      if (st.disposed) return;
      root.textContent = "";
      root.setAttribute("data-level", st.level);
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.vrm.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.vrm.lead")));
      root.appendChild(about());
      if (st.loading) {
        var w = el("p", "wob-loading", t("js.onboarding.vrm.loading"));
        w.setAttribute("role", "status");
        root.appendChild(w);
        return;
      }
      root.setAttribute("data-state", st.packs.length ? "populated" : "empty");
      root.appendChild(choice());
      if (st.level === "avatar") {
        root.appendChild(cast());
        root.appendChild(byo());
      } else {
        root.appendChild(optIn());
      }
      if (st.feedback) {
        var f = el("p", "wob-feedback", st.feedback.text);
        f.setAttribute("data-kind", st.feedback.kind);
        f.setAttribute("role", st.feedback.kind === "err" ? "alert" : "status");
        root.appendChild(f);
      }
    }

    render();
    load();
    return {
      dispose: function () { st.disposed = true; root.remove(); },
      handleFile: handleFile,
      official: official,
      setLevel: setLevel
    };
  }

  NS.vrm = {
    mount: mount, readLevel: readLevel, validate: validate, stem: stem, vrmPacks: vrmPacks, errorText: errorText, importUrl: importUrl,
    officialPick: officialPick, installedPack: installedPack, MAX_BYTES: MAX_BYTES
  };
})();
