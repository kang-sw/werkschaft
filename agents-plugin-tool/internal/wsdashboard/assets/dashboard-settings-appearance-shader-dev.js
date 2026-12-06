/* Classic Settings fragment: ShaderPack dev folders (list, add, remove, reload).
   Writes go through the daemon's trusted-write gate; the row holds no timers or
   subscriptions, so it needs no sync or destroy hook from the Appearance panel. */
(function () {
  "use strict";
  var ROUTE = "/api/scenery/packs/dev", RELOAD = "/api/scenery/packs/reload";

  function searchEntries(tr) {
    return [{kind: "static", key: "", target: "appearance-shader-dev", section: "appearance",
      label: tr("js.settings.appearance.shader_dev.title"), description: tr("js.settings.appearance.shader_dev.description"), keywords: tr("js.settings.appearance.shader_dev.search_keywords")}];
  }

  // Same-origin credentials let the browser attach the dashboard Origin and
  // cookie the trusted-write gate checks; non-2xx bodies carry {error}.
  async function api(method, path, body) {
    var opts = {method: method, credentials: "same-origin", cache: "no-store"};
    if (body !== undefined) {
      opts.headers = {"Content-Type": "application/json"};
      opts.body = JSON.stringify(body);
    }
    var resp = await fetch(path, opts);
    var data = null;
    try { data = await resp.json(); } catch (_err) { /* ignore non-JSON */ }
    if (!resp.ok) {
      var e = new Error((data && typeof data.error === "string" && data.error) || ("HTTP " + resp.status));
      e.status = resp.status;
      throw e;
    }
    return data;
  }

  function create(ctx) {
    var el = ctx.el, button = ctx.button, tr = ctx.tr;
    function t(key) {
      var args = Array.prototype.slice.call(arguments, 1);
      var text = tr(key);
      return args.length ? String(text).replace(/\{(\d+)\}/g, function (m, i) { return i < args.length ? String(args[i]) : m; }) : text;
    }
    var root = el("section", "shader-dev-card"), busy = false, loaded = false, unavailable = false, folders = [], sequence = 0;
    root.id = "settings-shader-dev-card";
    root.dataset.settingsSearchTarget = "appearance-shader-dev";
    root.setAttribute("tabindex", "-1");
    var title = el("h3", "", t("js.settings.appearance.shader_dev.title"));
    title.id = "settings-shader-dev-title";
    root.setAttribute("aria-labelledby", title.id);
    var list = el("ul", "shader-dev-list");
    list.setAttribute("aria-label", t("js.settings.appearance.shader_dev.title"));
    var empty = el("p", "hint shader-dev-empty", t("js.settings.appearance.shader_dev.loading"));
    var form = el("form", "shader-dev-add");
    var input = el("input", "shader-dev-path-input");
    input.type = "text"; input.autocomplete = "off"; input.spellcheck = false;
    input.setAttribute("aria-label", t("js.settings.appearance.shader_dev.path_label")); input.placeholder = t("js.settings.appearance.shader_dev.path_placeholder");
    var add = button("shader-dev-add-button", t("js.settings.appearance.shader_dev.add"), null);
    add.type = "submit";
    form.append(input, add);
    var reload = button("shader-dev-reload", t("js.settings.appearance.shader_dev.reload"), function () { run(function () { return api("POST", RELOAD); }, "js.settings.appearance.shader_dev.reloaded", false); });
    var actions = el("div", "shader-dev-actions"); actions.append(reload);
    var message = el("p", "shader-dev-message"); message.setAttribute("role", "status");
    var failure = el("p", "shader-dev-failure"); failure.setAttribute("role", "alert"); failure.hidden = true;
    root.append(title, el("p", "hint", t("js.settings.appearance.shader_dev.description")), list, empty, form, actions, message, failure);

    function describe(err) {
      if (err && err.status === 404) return t(loaded && !unavailable ? "js.settings.appearance.shader_dev.local_only" : "js.settings.appearance.shader_dev.unavailable");
      if (err && err.status === 403) return t("js.settings.appearance.shader_dev.same_origin");
      return t("js.settings.appearance.shader_dev.error", err && err.message ? err.message : String(err));
    }
    function controls() {
      var off = busy || unavailable;
      input.disabled = add.disabled = reload.disabled = off;
      list.querySelectorAll("button").forEach(function (b) { b.disabled = off; });
    }
    function render() {
      list.replaceChildren.apply(list, folders.map(function (folder) {
        var item = el("li", "shader-dev-folder");
        var info = el("div", "shader-dev-info");
        var path = el("code", "shader-dev-path", folder.path);
        info.append(path);
        if (folder.error) info.append(el("span", "shader-dev-folder-error", t("js.settings.appearance.shader_dev.folder_error", folder.error)));
        else if (folder.id) info.append(el("span", "shader-dev-id", t("js.settings.appearance.shader_dev.pack_id", folder.id)));
        var remove = button("shader-dev-remove", t("js.settings.appearance.shader_dev.remove"), function () {
          run(function () { return api("DELETE", ROUTE, {path: folder.path}); }, "js.settings.appearance.shader_dev.removed", true);
        });
        remove.setAttribute("aria-label", t("js.settings.appearance.shader_dev.remove_label", folder.path));
        item.append(info, remove);
        return item;
      }));
      empty.hidden = loaded && folders.length > 0;
      if (!empty.hidden) empty.textContent = t(loaded ? "js.settings.appearance.shader_dev.empty" : unavailable ? "js.settings.appearance.shader_dev.unavailable" : "js.settings.appearance.shader_dev.loading");
      controls();
    }
    function fail(err) { failure.textContent = describe(err); failure.hidden = false; message.textContent = ""; }
    function accept(data) {
      if (data && Array.isArray(data.folders)) folders = data.folders.filter(function (f) { return f && typeof f.path === "string"; });
    }
    async function run(write, done, listed) {
      if (busy) return false;
      var ticket = ++sequence;
      busy = true; failure.hidden = true; message.textContent = ""; controls();
      try {
        var data = await write();
        if (ticket !== sequence) return false;
        if (listed) accept(data);
        else accept(await api("GET", ROUTE));
        message.textContent = t(done);
        var feed = window.WsShaderPackFeed;
        if (feed && typeof feed.refresh === "function") {
          try { Promise.resolve(feed.refresh()).catch(function () {}); } catch (_) { /* feed refresh is best-effort */ }
        }
        return true;
      } catch (err) {
        if (ticket === sequence) fail(err);
        return false;
      } finally {
        if (ticket === sequence) { busy = false; render(); }
      }
    }
    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      var path = input.value.trim();
      if (!path) { failure.textContent = t("js.settings.appearance.shader_dev.path_required"); failure.hidden = false; message.textContent = ""; input.focus(); return; }
      run(function () { return api("POST", ROUTE, {path: path}); }, "js.settings.appearance.shader_dev.added", true).then(function (ok) { if (ok) input.value = ""; });
    });
    async function load() {
      var ticket = ++sequence;
      busy = true; controls();
      try {
        var data = await api("GET", ROUTE);
        if (ticket !== sequence) return;
        accept(data); loaded = true;
      } catch (err) {
        if (ticket !== sequence) return;
        if (err && err.status === 404) unavailable = true;
        else fail(err);
      } finally {
        if (ticket === sequence) { busy = false; render(); }
      }
    }
    render();
    load();
    return {element: root, reload: load};
  }

  window.WsSettingsAppearanceShaderDev = {create: create, searchEntries: searchEntries};
})();
