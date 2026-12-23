/* Settings -> Extensions state, API helpers, notice management, lifecycle
 * teardown, and non-secret sandboxed iframe UI panel bridge.
 * Split from dashboard-settings-extensions.js; paired with
 * dashboard-settings-extensions-cards.js. */
(function () {
  "use strict";

  var PANEL_HEIGHT_MIN = 120;
  var PANEL_HEIGHT_MAX = 800;
  var PANEL_HEIGHT_DEFAULT = 260;

  function clampPanelHeight(v) {
    var n = Number(v);
    if (!Number.isFinite(n) || n <= 0) return PANEL_HEIGHT_DEFAULT;
    return Math.max(PANEL_HEIGHT_MIN, Math.min(PANEL_HEIGHT_MAX, Math.round(n)));
  }

  function create(ext) {
    var ctx = ext.ctx;
    var el = ext.el;
    var button = ext.button;
    var append = ext.append;
    var tr = ext.tr;
    var root = ext.root;
    var state = ext.state;

    async function api(path, body) {
      var opts = {credentials: "same-origin", cache: "no-store"};
      if (body !== undefined) {
        opts.method = "POST";
        opts.headers = {"Content-Type": "application/json"};
        opts.body = JSON.stringify(body);
      }
      var resp = await fetch(path, opts);
      var data = null;
      try { data = await resp.json(); } catch (_err) { /* ignore non-JSON */ }
      if (!resp.ok) {
        var msg = (data && typeof data.error === "string" && data.error) ||
          (data && data.error && data.error.message) ||
          ("HTTP " + resp.status);
        var e = new Error(msg);
        e.status = resp.status;
        e.data = data;
        throw e;
      }
      return data;
    }

    function configApplyText(action) {
      switch (action) {
        case "applied": return tr("js.settings.extensions.config.applied");
        case "retry_recommended": return tr("js.settings.extensions.config.retry_recommended");
        case "restart_required": return tr("js.settings.extensions.config.restart_required");
        case "reauth_required": return tr("js.settings.extensions.config.reauth_required");
        case "restarted": return tr("js.settings.extensions.config.restarted");
        default: return tr("js.settings.extensions.config.saved");
      }
    }

    function setNotice(kind, text) {
      state.noticeKind = kind || "";
      state.notice = text || "";
    }

    function updateNoticeInPlace(kind, text) {
      setNotice(kind, text);
      if (!state.noticeNode) return;
      if (!state.notice) {
        state.noticeNode.hidden = true;
        state.noticeNode.textContent = "";
        return;
      }
      state.noticeNode.hidden = false;
      state.noticeNode.className = "ext-banner " + (state.noticeKind || "");
      state.noticeNode.setAttribute("role", state.noticeKind === "err" ? "alert" : "status");
      state.noticeNode.textContent = state.notice;
    }

    function panelKey(pluginID, panelID) {
      return pluginID + ":" + panelID;
    }

    function findOverviewItem(pluginID) {
      var list = (state.overview && state.overview.extensions) || [];
      for (var i = 0; i < list.length; i++) {
        if (list[i].id === pluginID && !(list[i].local_dev && list[i].local_error)) return list[i];
      }
      return null;
    }

    function nonSecretConfigOf(item) {
      var out = {};
      if (!item || !item.manifest || !item.manifest.config_schema || !Array.isArray(item.manifest.config_schema.fields)) {
        return out;
      }
      var cur = (item.state && item.state.config) || {};
      item.manifest.config_schema.fields.forEach(function (f) {
        if (f.type === "secret" || f.type === "multiline_secret") return;
        if (Object.prototype.hasOwnProperty.call(cur, f.key)) {
          out[f.key] = cur[f.key];
        }
      });
      return out;
    }

    function buildNonSecretPanelContext(item, panelID) {
      var manifest = (item && item.manifest) || {};
      var st = (item && item.state) || {};
      var rt = (item && item.runtime) || {};
      var docEl = typeof document !== "undefined" && document.documentElement;
      return {
        plugin_id: item ? item.id : "",
        panel_id: panelID,
        name: manifest.name || (item ? item.id : ""),
        version: manifest.version || "",
        enabled: !!st.enabled,
        effective_run_mode: st.effective_run_mode || "background",
        theme: (docEl && docEl.getAttribute && docEl.getAttribute("data-theme")) || "",
        lang: (docEl && docEl.getAttribute && docEl.getAttribute("lang")) || "",
        config: nonSecretConfigOf(item),
        runtime: {
          running: !!rt.running,
          status: rt.status || "",
          message: rt.message || "",
          retry_after_ms: Number(rt.retry_after_ms) || 0,
          capabilities: Array.isArray(rt.capabilities) ? rt.capabilities.slice() : [],
          limits: rt.limits ? Object.assign({}, rt.limits) : null
        }
      };
    }

    function bindMessageListener() {
      if (state.messageBound || state.destroyed) return;
      if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
        window.addEventListener("message", onPanelMessage);
        state.messageBound = true;
      }
    }

    function unbindMessageListener() {
      if (!state.messageBound) return;
      if (typeof window !== "undefined" && typeof window.removeEventListener === "function") {
        window.removeEventListener("message", onPanelMessage);
      }
      state.messageBound = false;
    }

    function revokePanelCapBestEffort(pluginID, panelID, cap) {
      if (!cap) return;
      var url = "/api/extensions/" + encodeURIComponent(pluginID) + "/panels/" + encodeURIComponent(panelID) + "/revoke";
      fetch(url, {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        keepalive: true,
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({cap: cap})
      }).catch(function () {});
    }

    function teardownPanel(key, opts) {
      var entry = state.activePanels.get(key);
      if (!entry) return;
      state.activePanels.delete(key);
      if (entry.readyTimer !== null && entry.readyTimer !== undefined) {
        clearTimeout(entry.readyTimer);
        entry.readyTimer = null;
      }
      if (entry.iframe) {
        try { entry.iframe.src = "about:blank"; } catch (_e) { /* ignore */ }
        if (typeof entry.iframe.remove === "function") entry.iframe.remove();
        entry.iframe = null;
      }
      if (entry.wrap) {
        if (typeof entry.wrap.replaceChildren === "function") entry.wrap.replaceChildren();
        entry.wrap.hidden = true;
      }
      if (entry.toggleBtn) {
        entry.toggleBtn.textContent = tr("js.settings.extensions.panels.open");
        entry.toggleBtn.setAttribute("aria-expanded", "false");
        entry.toggleBtn.disabled = false;
      }
      if (!(opts && opts.skipRevoke)) {
        revokePanelCapBestEffort(entry.pluginID, entry.panelID, entry.cap);
      }
      if (state.activePanels.size === 0) {
        unbindMessageListener();
      }
    }

    function teardownExtensionPanels(pluginID, opts) {
      var keys = [];
      state.activePanels.forEach(function (entry, k) {
        if (entry.pluginID === pluginID) keys.push(k);
      });
      keys.forEach(function (k) { teardownPanel(k, opts); });
    }

    function teardownPanels(opts) {
      state.panelEpoch += 1;
      var keys = Array.from(state.activePanels.keys());
      keys.forEach(function (k) { teardownPanel(k, opts); });
      unbindMessageListener();
    }

    function destroy() {
      state.destroyed = true;
      teardownPanels({skipRevoke: false});
      state.listings.clear();
      state.revealedWebhooks.clear();
      state.busy.clear();
      state.confirmUninstall.clear();
      state.confirmUnregister.clear();
      state.tokenEditors.clear();
      state.pendingConsent = null;
      state.pendingLocalConsent = null;
      state.localPath = "";
    }

    function postToPanel(entry, payload) {
      if (!entry || !entry.iframe || !entry.iframe.contentWindow) return;
      if (typeof entry.iframe.contentWindow.postMessage !== "function") return;
      entry.iframe.contentWindow.postMessage(Object.assign({
        wsExtPanel: "v1",
        channel: entry.channel
      }, payload), "*");
    }

    function patchHostNonSecretInputs(pluginID, cfg) {
      if (!root || typeof root.querySelectorAll !== "function") return;
      var card = root.querySelector('[data-ext-card="' + pluginID + '"]');
      if (!card) return;
      Object.keys(cfg || {}).forEach(function (k) {
        var inp = card.querySelector('[data-ext-config-field="' + k + '"]');
        if (!inp || inp.getAttribute("data-ws-secret") === "1" || inp.type === "password") return;
        if (inp.type === "checkbox") inp.checked = !!cfg[k];
        else inp.value = cfg[k] != null ? String(cfg[k]) : "";
      });
    }

    function onPanelMessage(ev) {
      if (state.destroyed || !ev) return;
      // Sandboxed iframes with sandbox="allow-scripts" (without allow-same-origin)
      // always run in an opaque origin ("null"). Refuse every other origin.
      if (ev.origin !== "null") return;
      var entry = null;
      state.activePanels.forEach(function (cand) {
        if (cand.iframe && cand.iframe.contentWindow === ev.source) entry = cand;
      });
      if (!entry) return;
      var msg = ev.data;
      if (!msg || typeof msg !== "object" || msg.wsExtPanel !== "v1") {
        return;
      }
      // "ready" is the initial bootstrap handshake before the iframe learns its
      // per-mount channel token; ev.source === entry.iframe.contentWindow and
      // ev.origin === "null" authenticate the exact mounted frame. Every other
      // capability requires the exact channel token delivered in "init".
      if (msg.type !== "ready" && msg.channel !== entry.channel) {
        return;
      }
      var hasID = msg.id !== undefined && msg.id !== null;
      function reply(ok, result, errCode) {
        if (!hasID) return;
        if (ok) postToPanel(entry, {id: msg.id, ok: true, result: result});
        else postToPanel(entry, {id: msg.id, ok: false, error: String(errCode || "error")});
      }

      var item = findOverviewItem(entry.pluginID);
      if (!item || !item.state || !item.state.enabled) {
        reply(false, null, "extension_unavailable");
        return;
      }

      switch (msg.type) {
        case "ready": {
          if (entry.readyTimer !== null && entry.readyTimer !== undefined) {
            clearTimeout(entry.readyTimer);
            entry.readyTimer = null;
          }
          var initCtx = buildNonSecretPanelContext(item, entry.panelID);
          postToPanel(entry, {type: "init", context: initCtx});
          if (hasID) reply(true, initCtx);
          return;
        }
        case "get_context": {
          reply(true, buildNonSecretPanelContext(item, entry.panelID));
          return;
        }
        case "set_height": {
          if (typeof msg.height !== "number" || !Number.isFinite(msg.height) || msg.height <= 0) {
            reply(false, null, "invalid_height");
            return;
          }
          var clamped = clampPanelHeight(msg.height);
          entry.height = clamped;
          if (entry.iframe && entry.iframe.style) {
            entry.iframe.style.height = clamped + "px";
          }
          reply(true, {height: clamped});
          return;
        }
        case "notify": {
          var level = msg.level === "ok" || msg.level === "warn" ? msg.level : "";
          var text = String(msg.message || "").replace(/[\r\n]+/g, " ").trim().slice(0, 200);
          if (!text) {
            reply(false, null, "empty_message");
            return;
          }
          updateNoticeInPlace(level, text);
          reply(true, {delivered: true});
          return;
        }
        case "save_config": {
          if (msg.secrets !== undefined || msg.clear_secrets !== undefined) {
            reply(false, null, "secret_or_undeclared_key_denied");
            return;
          }
          if (!msg.config || typeof msg.config !== "object" || Array.isArray(msg.config)) {
            reply(false, null, "invalid_config");
            return;
          }
          var fields = (item.manifest && item.manifest.config_schema && item.manifest.config_schema.fields) || [];
          var allowed = new Set();
          fields.forEach(function (f) {
            if (f.type !== "secret" && f.type !== "multiline_secret") allowed.add(f.key);
          });
          var incomingKeys = Object.keys(msg.config);
          for (var i = 0; i < incomingKeys.length; i++) {
            if (!allowed.has(incomingKeys[i])) {
              reply(false, null, "secret_or_undeclared_key_denied");
              return;
            }
          }
          var merged = Object.assign({}, nonSecretConfigOf(item));
          incomingKeys.forEach(function (k) { merged[k] = msg.config[k]; });
          api("/api/extensions/" + encodeURIComponent(entry.pluginID) + "/config", {config: merged})
            .then(function (res) {
              if (state.destroyed || state.activePanels.get(panelKey(entry.pluginID, entry.panelID)) !== entry) return;
              if (res && res.state && res.state.config && item.state) {
                item.state.config = res.state.config;
              } else if (item.state) {
                item.state.config = merged;
              }
              var clean = nonSecretConfigOf(item);
              patchHostNonSecretInputs(entry.pluginID, clean);
              reply(true, {config: clean});
            })
            .catch(function (err) {
              if (state.destroyed || state.activePanels.get(panelKey(entry.pluginID, entry.panelID)) !== entry) return;
              reply(false, null, (err && err.message) || "config_save_failed");
            });
          return;
        }
        default:
          reply(false, null, "unsupported_capability");
      }
    }

    async function openPanel(item, panel, wrap, toggleBtn) {
      var id = item.id;
      var key = panelKey(id, panel.id);
      if (state.activePanels.has(key)) {
        teardownPanel(key, {skipRevoke: false});
        return;
      }
      var epoch = state.panelEpoch;
      toggleBtn.disabled = true;
      toggleBtn.textContent = tr("js.settings.extensions.panels.opening");
      try {
        var res = await api("/api/extensions/" + encodeURIComponent(id) + "/panels/" + encodeURIComponent(panel.id) + "/session", {});
        if (state.destroyed || epoch !== state.panelEpoch) {
          revokePanelCapBestEffort(id, panel.id, res && res.cap);
          return;
        }
        var h = clampPanelHeight(panel.height);
        var iframe = el("iframe", "ext-panel-frame");
        // Strictly sandboxed: allow-scripts ONLY (opaque origin, no parent DOM,
        // no cookies, no forms, no popups, no top-navigation). HTTP response CSP
        // additionally enforces connect-src 'none' and sandbox allow-scripts.
        iframe.setAttribute("sandbox", "allow-scripts");
        iframe.setAttribute("referrerpolicy", "no-referrer");
        iframe.setAttribute("data-ext-panel-frame", key);
        iframe.title = panel.title || panel.id;
        if (!iframe.style) iframe.style = {};
        iframe.style.height = h + "px";
        iframe.src = res.frame_url;

        var entry = {
          pluginID: id,
          panelID: panel.id,
          cap: res.cap,
          channel: res.channel,
          iframe: iframe,
          wrap: wrap,
          toggleBtn: toggleBtn,
          readyTimer: null,
          height: h
        };
        entry.readyTimer = setTimeout(function () {
          entry.readyTimer = null;
          if (state.destroyed || state.activePanels.get(key) !== entry) return;
          var curItem = findOverviewItem(id);
          if (curItem && curItem.state && curItem.state.enabled) {
            postToPanel(entry, {type: "init", context: buildNonSecretPanelContext(curItem, panel.id)});
          }
        }, 1500);

        state.activePanels.set(key, entry);
        bindMessageListener();
        wrap.replaceChildren(iframe);
        wrap.hidden = false;
        toggleBtn.disabled = false;
        toggleBtn.textContent = tr("js.settings.extensions.panels.close");
        toggleBtn.setAttribute("aria-expanded", "true");
      } catch (err) {
        toggleBtn.disabled = false;
        toggleBtn.textContent = tr("js.settings.extensions.panels.open");
        toggleBtn.setAttribute("aria-expanded", "false");
        updateNoticeInPlace("err", (err && err.message) || tr("js.settings.extensions.panels.load_failed"));
      }
    }

    function renderUIPanelsBlock(item) {
      var id = item.id;
      var panels = (item.manifest && item.manifest.ui_panels) || [];
      var enabled = !!(item.state && item.state.enabled);

      var block = el("div", "ext-section-block");
      block.setAttribute("data-ext-ui-panels", id);
      block.append(append(
        el("div", "ext-field-head"),
        el("h4", "ext-section-heading", tr("js.settings.extensions.panels.title")),
        el("span", "ext-badge", tr("js.settings.extensions.panels.sandbox_badge"))
      ));
      block.append(el("div", "ext-field-desc", tr("js.settings.extensions.panels.sandbox_note")));

      if (!enabled) {
        block.append(el("div", "ext-empty", tr("js.settings.extensions.panels.enable_hint")));
        return block;
      }

      var list = el("div", "ext-panel-list");
      panels.forEach(function (panel) {
        var key = panelKey(id, panel.id);
        var row = el("div", "ext-panel-item");
        row.setAttribute("data-ext-ui-panel", key);

        var wrap = el("div", "ext-panel-frame-wrap");
        wrap.setAttribute("data-ext-panel-wrap", key);
        wrap.hidden = true;

        var toggleBtn = button("ext-btn", tr("js.settings.extensions.panels.open"), function () {
          return openPanel(item, panel, wrap, toggleBtn);
        });
        toggleBtn.setAttribute("aria-expanded", "false");
        toggleBtn.setAttribute("data-ext-panel-toggle", key);

        var titleGroup = append(
          el("div", "ext-card-head-left"),
          el("strong", "", panel.title || panel.id),
          el("span", "ext-card-meta", panel.id)
        );
        row.append(append(el("div", "ext-row-top"), titleGroup, toggleBtn));
        if (panel.description) {
          row.append(el("div", "ext-field-desc", panel.description));
        }
        row.append(wrap);
        list.append(row);
      });
      block.append(list);
      return block;
    }

    async function refresh() {
      state.loading = true;
      if (!state.loaded) ext.render();
      try {
        state.overview = await api("/api/extensions");
        state.error = "";
        state.loaded = true;
      } catch (err) {
        state.error = err && err.message ? err.message : tr("js.settings.extensions.load_failed");
      } finally {
        state.loading = false;
        ext.render();
      }
    }

    async function saveSourceList(urls) {
      var joined = urls.join("\n");
      await api("/api/config/set", {
        scope: "global",
        target: "",
        context: {worktree: "", session: ""},
        key: "dashboard.extension_sources",
        value: joined
      });
      if (typeof ctx.onSourcesSaved === "function") {
        try { await ctx.onSourcesSaved(); } catch (_e) { /* ignore */ }
      }
      await refresh();
    }

    function statusMeta(item) {
      var rt = item.runtime || {};
      var st = item.state || {};
      if (!st.enabled) {
        return {cls: "disabled", text: tr("js.settings.extensions.status.disabled")};
      }
      switch (rt.status) {
        case "connected":
          return {cls: "connected", text: tr("js.settings.extensions.status.connected")};
        case "syncing":
          return {cls: "syncing", text: tr("js.settings.extensions.status.syncing")};
        case "rate_limited": {
          var sec = Math.max(1, Math.ceil((Number(rt.retry_after_ms) || 0) / 1000));
          return {
            cls: "rate_limited",
            text: rt.retry_after_ms ? tr("js.settings.extensions.status.rate_limited_retry", sec) : tr("js.settings.extensions.status.rate_limited")
          };
        }
        case "reauth_required":
          return {cls: "reauth_required", text: tr("js.settings.extensions.status.reauth_required")};
        case "error":
          return {cls: "error", text: tr("js.settings.extensions.status.error")};
        default:
          if (rt.running) return {cls: "connected", text: tr("js.settings.extensions.status.running")};
          if (st.effective_run_mode === "on-demand") return {cls: "stopped", text: tr("js.settings.extensions.status.standby")};
          return {cls: "stopped", text: tr("js.settings.extensions.status.stopped")};
      }
    }

    return {
      api: api,
      configApplyText: configApplyText,
      setNotice: setNotice,
      updateNoticeInPlace: updateNoticeInPlace,
      teardownExtensionPanels: teardownExtensionPanels,
      teardownPanels: teardownPanels,
      destroy: destroy,
      renderUIPanelsBlock: renderUIPanelsBlock,
      refresh: refresh,
      saveSourceList: saveSourceList,
      statusMeta: statusMeta
    };
  }

  window.WsSettingsExtensionsState = {
    clampPanelHeight: clampPanelHeight,
    create: create
  };
})();
