/* Settings -> Extensions: marketplace sources, trust-consent installation,
 * lifecycle & run_mode controls, declarative config_schema forms with masked
 * wscred secrets, webhook/OAuth loopback ingress, multi-step re-auth, and
 * optional non-secret sandboxed iframe UI panels. */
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

  function create(ctx) {
    var el = ctx.el;
    var button = ctx.button;
    var append = ctx.append;
    var tr = ctx.tr;

    var root = el("div", "ext-panel");
    root.setAttribute("data-ext-panel", "");

    var state = {
      loading: false,
      loaded: false,
      overview: null,
      error: "",
      notice: "",
      noticeKind: "",
      busy: new Set(),
      listings: new Map(), // sourceURL -> ExtensionInstallResult.listing
      tokenEditors: new Set(), // sourceURL with open PAT editor
      pendingConsent: null, // {source, item}
      localPath: "",
      pendingLocalConsent: null, // {target: "new" | pluginID, inspect}
      revealedWebhooks: new Map(), // pluginID -> {secret, webhook_url}
      confirmUninstall: new Set(), // pluginID -> 2-step confirm arm
      confirmUnregister: new Set(), // pluginID -> 2-step local unregister confirm arm (separate from confirmUninstall)
      activePanels: new Map(), // "pluginID:panelID" -> {pluginID, panelID, cap, channel, iframe, wrap, toggleBtn, readyTimer, height}
      panelEpoch: 0,
      messageBound: false,
      destroyed: false,
      noticeNode: null
    };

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
      if (!state.loaded) render();
      try {
        state.overview = await api("/api/extensions");
        state.error = "";
        state.loaded = true;
      } catch (err) {
        state.error = err && err.message ? err.message : tr("js.settings.extensions.load_failed");
      } finally {
        state.loading = false;
        render();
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

    function renderSourcesCard(overview) {
      var card = el("section", "ext-card");
      card.setAttribute("data-ext-sources-card", "");
      var head = append(
        el("div", "ext-card-head"),
        append(
          el("div", "ext-card-head-left"),
          el("h3", "ext-card-title", tr("js.settings.extensions.sources.title"))
        ),
        append(
          el("div", "ext-card-head-right"),
          el("span", "ext-card-meta", tr("js.settings.extensions.sources.count", (overview.sources || []).length))
        )
      );

      var body = el("div", "ext-card-body");
      var sources = overview.sources || [];

      if (sources.length === 0) {
        body.append(append(
          el("div", "ext-empty"),
          el("strong", "", tr("js.settings.extensions.sources.empty_title")),
          el("span", "", tr("js.settings.extensions.sources.empty_desc"))
        ));
      }

      // Add source input row
      var addInput = el("input", "ext-input");
      addInput.type = "url";
      addInput.placeholder = tr("js.settings.extensions.sources.placeholder");
      addInput.setAttribute("data-ext-source-input", "");
      addInput.setAttribute("aria-label", tr("js.settings.extensions.sources.placeholder"));

      var addBtn = button("ext-btn primary", tr("js.settings.extensions.sources.add"), async function () {
        var next = addInput.value.trim();
        if (!next) return;
        addBtn.disabled = true;
        try {
          var existing = sources.map(function (s) { return s.url; });
          if (!existing.includes(next)) existing.push(next);
          await saveSourceList(existing);
          setNotice("ok", tr("js.settings.extensions.sources.added"));
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.sources.save_failed"));
        } finally {
          addBtn.disabled = false;
          render();
        }
      });
      addBtn.setAttribute("data-ext-source-add", "");
      body.append(append(el("div", "ext-form-row"), addInput, addBtn));

      if (sources.length > 0) {
        var list = el("div", "ext-list");
        sources.forEach(function (src) {
          var row = el("div", "ext-source-row");
          row.setAttribute("data-ext-source-row", src.url);

          var urlSpan = el("span", "ext-row-url", src.url);
          var actions = el("div", "ext-row-actions");

          if (src.token_configured) {
            actions.append(el("span", "ext-badge connected", tr("js.settings.extensions.sources.token_set")));
          }

          var tokenBtn = button("ext-btn", tr("js.settings.extensions.sources.token_btn"), function () {
            if (state.tokenEditors.has(src.url)) state.tokenEditors.delete(src.url);
            else state.tokenEditors.add(src.url);
            render();
          });
          tokenBtn.setAttribute("data-ext-source-token-toggle", src.url);
          actions.append(tokenBtn);

          var browseKey = "fetch:" + src.url;
          var browseBtn = button("ext-btn primary",
            state.busy.has(browseKey) ? tr("js.settings.extensions.sources.browsing") : tr("js.settings.extensions.sources.browse"),
            async function () {
              state.busy.add(browseKey);
              state.pendingConsent = null;
              render();
              try {
                var res = await api("/api/extensions/sources/fetch", {source: src.url});
                if (res && res.listing) state.listings.set(src.url, res.listing);
                setNotice("", "");
              } catch (err) {
                if (err.data && err.data.listing) state.listings.set(src.url, err.data.listing);
                setNotice("err", err.message || tr("js.settings.extensions.sources.fetch_failed"));
              } finally {
                state.busy.delete(browseKey);
                render();
              }
            }
          );
          browseBtn.disabled = !!src.error || state.busy.has(browseKey);
          browseBtn.setAttribute("data-ext-source-browse", src.url);
          actions.append(browseBtn);

          var rmBtn = button("ext-btn danger", tr("js.settings.extensions.sources.remove"), async function () {
            rmBtn.disabled = true;
            try {
              var kept = sources.map(function (s) { return s.url; }).filter(function (u) { return u !== src.url; });
              state.listings.delete(src.url);
              await saveSourceList(kept);
              setNotice("ok", tr("js.settings.extensions.sources.removed"));
            } catch (err) {
              setNotice("err", err.message || tr("js.settings.extensions.sources.save_failed"));
            } finally {
              render();
            }
          });
          rmBtn.setAttribute("data-ext-source-remove", src.url);
          actions.append(rmBtn);

          row.append(append(el("div", "ext-row-top"), urlSpan, actions));

          if (src.error) {
            row.append(el("div", "ext-banner err", src.error));
          }

          if (state.tokenEditors.has(src.url)) {
            var tokInput = el("input", "ext-input");
            tokInput.type = "password";
            tokInput.autocomplete = "off";
            tokInput.placeholder = src.token_configured
              ? tr("js.settings.extensions.sources.token_replace_placeholder")
              : tr("js.settings.extensions.sources.token_placeholder");
            tokInput.setAttribute("data-ext-source-token-input", src.url);

            var saveTok = button("ext-btn primary", tr("js.settings.extensions.save"), async function () {
              var val = tokInput.value.trim();
              if (!val) return;
              saveTok.disabled = true;
              try {
                await api("/api/extensions/sources/token", {source: src.url, token: val});
                tokInput.value = "";
                state.tokenEditors.delete(src.url);
                setNotice("ok", tr("js.settings.extensions.sources.token_saved"));
                await refresh();
              } catch (err) {
                setNotice("err", err.message || tr("js.settings.extensions.sources.token_failed"));
                render();
              }
            });

            var clearTok = button("ext-btn danger", tr("js.settings.extensions.clear"), async function () {
              clearTok.disabled = true;
              try {
                await api("/api/extensions/sources/token", {source: src.url, token: ""});
                state.tokenEditors.delete(src.url);
                setNotice("ok", tr("js.settings.extensions.sources.token_cleared"));
                await refresh();
              } catch (err) {
                setNotice("err", err.message || tr("js.settings.extensions.sources.token_failed"));
                render();
              }
            });
            clearTok.hidden = !src.token_configured;

            row.append(append(el("div", "ext-form-row"), tokInput, saveTok, clearTok));
          }

          var listing = state.listings.get(src.url);
          if (listing) {
            row.append(renderListing(src.url, listing));
          }
          list.append(row);
        });
        body.append(list);
      }

      return append(card, head, body);
    }

    function renderListing(sourceURL, listing) {
      var box = el("div", "ext-list");
      box.setAttribute("data-ext-listing", sourceURL);

      if (listing.errors && listing.errors.length) {
        listing.errors.forEach(function (e) {
          box.append(el("div", "ext-banner err", e.message || tr("js.settings.extensions.sources.fetch_failed")));
        });
      }

      var entries = listing.extensions || [];
      if (!entries.length) {
        box.append(el("div", "ext-empty", tr("js.settings.extensions.listing.empty")));
        return box;
      }

      entries.forEach(function (item) {
        var row = el("div", "ext-listing-row");
        row.setAttribute("data-ext-listing-item", item.id);

        var title = append(
          el("div", "ext-card-head-left"),
          el("strong", "", item.name || item.id),
          el("span", "ext-card-meta", item.id + " · v" + (item.version || "?")),
          item.runtime ? el("span", "ext-badge", item.runtime) : el("span", "")
        );

        var actionLabel = item.status === "update"
          ? tr("js.settings.extensions.listing.update")
          : item.status === "installed"
            ? tr("js.settings.extensions.listing.reinstall")
            : tr("js.settings.extensions.listing.install");
        var installBtn = button("ext-btn primary", actionLabel, function () {
          state.pendingConsent = {source: sourceURL, item: item};
          render();
        });
        installBtn.setAttribute("data-ext-install-btn", item.id);

        row.append(append(el("div", "ext-row-top"), title, installBtn));
        if (item.description) row.append(el("div", "ext-field-desc", item.description));
        if (item.error && item.error.message) row.append(el("div", "ext-banner err", item.error.message));

        if (state.pendingConsent && state.pendingConsent.source === sourceURL && state.pendingConsent.item.id === item.id) {
          row.append(renderTrustConsentDialog(sourceURL, item));
        }

        box.append(row);
      });
      return box;
    }

    function renderTrustConsentDialog(sourceURL, item) {
      var dlg = el("div", "ext-consent");
      dlg.setAttribute("role", "dialog");
      dlg.setAttribute("data-ext-consent-dialog", item.id);

      var entryDesc = item.entrypoint ||
        (Array.isArray(item.command) && item.command.length ? item.command.join(" ") : item.url || "—");

      var dl = el("dl", "ext-consent-grid");
      append(dl,
        el("dt", "", tr("js.settings.extensions.consent.id")), el("dd", "", item.id),
        el("dt", "", tr("js.settings.extensions.consent.source")), el("dd", "", sourceURL),
        el("dt", "", tr("js.settings.extensions.consent.runtime")), el("dd", "", item.runtime || "—"),
        el("dt", "", tr("js.settings.extensions.consent.entry")), el("dd", "", entryDesc)
      );

      var installKey = "install:" + item.id;
      var confirmBtn = button("ext-btn primary",
        state.busy.has(installKey) ? tr("js.settings.extensions.consent.installing") : tr("js.settings.extensions.consent.confirm"),
        async function () {
          state.busy.add(installKey);
          render();
          try {
            await api("/api/extensions/sources/install", {
              source: sourceURL,
              ids: [item.id],
              trust_consent: true
            });
            state.pendingConsent = null;
            setNotice("ok", tr("js.settings.extensions.consent.installed", item.id));
            await refresh();
          } catch (err) {
            setNotice("err", err.message || tr("js.settings.extensions.consent.failed"));
          } finally {
            state.busy.delete(installKey);
            render();
          }
        }
      );
      confirmBtn.disabled = state.busy.has(installKey);
      confirmBtn.setAttribute("data-ext-consent-confirm", item.id);

      var cancelBtn = button("ext-btn", tr("js.settings.extensions.cancel"), function () {
        state.pendingConsent = null;
        render();
      });
      cancelBtn.setAttribute("data-ext-consent-cancel", item.id);

      return append(
        dlg,
        el("h4", "ext-consent-title", tr("js.settings.extensions.consent.title")),
        el("div", "ext-field-desc", tr("js.settings.extensions.consent.warning")),
        dl,
        append(el("div", "ext-row-actions"), confirmBtn, cancelBtn)
      );
    }

    function renderLocalTrustConsentDialog(pending) {
      var inspect = (pending && pending.inspect) || {};
      var manifest = inspect.manifest || {};
      var id = manifest.id || "";

      var dlg = el("div", "ext-consent");
      dlg.setAttribute("role", "dialog");
      dlg.setAttribute("data-ext-local-consent-dialog", id);

      var entryDesc = manifest.entrypoint ||
        (Array.isArray(manifest.command) && manifest.command.length ? manifest.command.join(" ") : "—");

      var dl = el("dl", "ext-consent-grid");
      append(dl,
        el("dt", "", tr("js.settings.extensions.consent.id")), el("dd", "", id || "—"),
        el("dt", "", tr("js.settings.extensions.local.dir_label")), el("dd", "", inspect.path || "—"),
        el("dt", "", tr("js.settings.extensions.consent.runtime")), el("dd", "", manifest.runtime || "—"),
        el("dt", "", tr("js.settings.extensions.consent.entry")), el("dd", "", entryDesc)
      );

      var regKey = "local-register:" + id;
      var confirmBtn = button("ext-btn primary",
        state.busy.has(regKey) ? tr("js.settings.extensions.local.registering") : tr("js.settings.extensions.local.consent_confirm"),
        async function () {
          state.busy.add(regKey);
          render();
          try {
            await api("/api/extensions/local/register", {
              path: inspect.path,
              trust_consent: true,
              expected_manifest_sha256: inspect.manifest_sha256
            });
            state.pendingLocalConsent = null;
            if (pending.target === "new") state.localPath = "";
            setNotice("ok", tr("js.settings.extensions.local.registered", id));
            await refresh();
          } catch (err) {
            setNotice("err", (err && err.message) || tr("js.settings.extensions.local.register_failed"));
          } finally {
            state.busy.delete(regKey);
            render();
          }
        }
      );
      confirmBtn.disabled = state.busy.has(regKey);
      confirmBtn.setAttribute("data-ext-local-consent-confirm", id);

      var cancelBtn = button("ext-btn", tr("js.settings.extensions.cancel"), function () {
        state.pendingLocalConsent = null;
        render();
      });
      cancelBtn.setAttribute("data-ext-local-consent-cancel", id);

      return append(
        dlg,
        el("h4", "ext-consent-title", tr("js.settings.extensions.consent.title")),
        el("div", "ext-field-desc", tr("js.settings.extensions.consent.warning")),
        dl,
        el("div", "ext-field-desc", tr("js.settings.extensions.local.unregister_safe_note")),
        append(el("div", "ext-row-actions"), confirmBtn, cancelBtn)
      );
    }

    function renderLocalDevCard() {
      var card = el("section", "ext-card");
      card.setAttribute("data-ext-local-card", "");
      var head = append(
        el("div", "ext-card-head"),
        append(
          el("div", "ext-card-head-left"),
          el("h3", "ext-card-title", tr("js.settings.extensions.local.title"))
        )
      );

      var body = el("div", "ext-card-body");
      body.append(el("div", "ext-field-desc", tr("js.settings.extensions.local.desc")));

      var pathInput = el("input", "ext-input");
      pathInput.type = "text";
      pathInput.value = state.localPath || "";
      pathInput.placeholder = tr("js.settings.extensions.local.placeholder");
      pathInput.setAttribute("data-ext-local-path-input", "");
      pathInput.setAttribute("aria-label", tr("js.settings.extensions.local.placeholder"));
      pathInput.addEventListener("input", function () {
        state.localPath = pathInput.value;
      });

      var inspectKey = "local-inspect:new";
      var inspectBtn = button("ext-btn primary",
        state.busy.has(inspectKey) ? tr("js.settings.extensions.local.inspecting") : tr("js.settings.extensions.local.inspect"),
        async function () {
          var nextPath = (pathInput.value || "").trim();
          state.localPath = pathInput.value || "";
          if (!nextPath) return;
          state.busy.add(inspectKey);
          render();
          try {
            var res = await api("/api/extensions/local/inspect", {path: nextPath});
            state.pendingLocalConsent = {target: "new", inspect: res};
            setNotice("", "");
          } catch (err) {
            state.pendingLocalConsent = null;
            setNotice("err", (err && err.message) || tr("js.settings.extensions.local.inspect_failed"));
          } finally {
            state.busy.delete(inspectKey);
            render();
          }
        }
      );
      inspectBtn.disabled = state.busy.has(inspectKey);
      inspectBtn.setAttribute("data-ext-local-inspect", "");

      body.append(append(el("div", "ext-form-row"), pathInput, inspectBtn));

      if (state.pendingLocalConsent && state.pendingLocalConsent.target === "new") {
        body.append(renderLocalTrustConsentDialog(state.pendingLocalConsent));
      }

      return append(card, head, body);
    }

    function renderExtensionCard(item) {
      var id = item.id;
      var manifest = item.manifest || {};
      var st = item.state || {};
      var rt = item.runtime || {};
      var auth = item.auth || {};

      var card = el("section", "ext-card");
      card.setAttribute("data-ext-card", id);
      if (item.local_dev) {
        card.setAttribute("data-ext-local-dev", "true");
      }

      var sm = statusMeta(item);
      var statusBadge = el("span", "ext-badge " + sm.cls, sm.text);
      statusBadge.setAttribute("data-ext-status-badge", id);

      var procBadge = el("span", "ext-badge", rt.running
        ? tr("js.settings.extensions.process.running", rt.pid || 0)
        : tr("js.settings.extensions.process.stopped"));
      procBadge.setAttribute("data-ext-running", rt.running ? "true" : "false");

      var headLeft = append(
        el("div", "ext-card-head-left"),
        el("h3", "ext-card-title", manifest.name || id),
        el("span", "ext-card-meta", id + " · v" + (manifest.version || "?")),
        el("span", "ext-badge", manifest.runtime || "python")
      );
      if (item.local_dev) {
        var localBadge = el("span", "ext-badge local-dev", tr("js.settings.extensions.local.badge"));
        localBadge.setAttribute("data-ext-local-badge", "");
        headLeft.append(localBadge);
      }

      var head = append(
        el("div", "ext-card-head"),
        headLeft,
        append(el("div", "ext-card-head-right"), statusBadge, procBadge)
      );

      var body = el("div", "ext-card-body");

      if (manifest.description) {
        body.append(el("div", "ext-field-desc", manifest.description));
      }
      if (item.local_dev) {
        var dirVal = el("span", "ext-mono-val", item.local_dir || "");
        dirVal.setAttribute("data-ext-local-dir", id);
        body.append(append(
          el("div", "ext-mono-row ext-local-dir-row"),
          el("span", "ext-field-label", tr("js.settings.extensions.local.dir_label")),
          dirVal
        ));
      }
      var hasLocalError = !!(item.local_dev && item.local_error);
      if (hasLocalError) {
        var localErrBanner = el("div", "ext-banner err", item.local_error);
        localErrBanner.setAttribute("data-ext-local-error", "");
        localErrBanner.setAttribute("role", "alert");
        body.append(localErrBanner);
      }
      if (rt.message) {
        body.append(el("div", "ext-banner " + (rt.status === "error" ? "err" : rt.status === "reauth_required" || rt.status === "rate_limited" ? "warn" : ""), rt.message));
      }
      if (rt.manual_restart_required) {
        body.append(el("div", "ext-banner err", tr("js.settings.extensions.manual_restart_notice")));
      }
      if (item.local_dev && !item.trust_valid && !item.local_error) {
        var reconsentKey = "local-reconsent:" + id;
        var reconsentBtn = button("ext-btn primary",
          state.busy.has(reconsentKey) ? tr("js.settings.extensions.local.inspecting") : tr("js.settings.extensions.local.reconsent_btn"),
          async function () {
            state.busy.add(reconsentKey);
            render();
            try {
              var res = await api("/api/extensions/local/inspect", {path: item.local_dir});
              state.pendingLocalConsent = {target: id, inspect: res};
              setNotice("", "");
            } catch (err) {
              state.pendingLocalConsent = null;
              setNotice("err", (err && err.message) || tr("js.settings.extensions.local.inspect_failed"));
            } finally {
              state.busy.delete(reconsentKey);
              render();
            }
          }
        );
        reconsentBtn.disabled = state.busy.has(reconsentKey) || !item.local_dir;
        reconsentBtn.setAttribute("data-ext-reconsent-btn", id);

        var reconsentBanner = append(
          el("div", "ext-banner warn ext-reconsent-banner"),
          el("span", "ext-reconsent-text", tr("js.settings.extensions.local.reconsent_notice")),
          reconsentBtn
        );
        reconsentBanner.setAttribute("data-ext-reconsent-banner", "");
        body.append(reconsentBanner);

        if (state.pendingLocalConsent && state.pendingLocalConsent.target === id) {
          body.append(renderLocalTrustConsentDialog(state.pendingLocalConsent));
        }
      }

      // Lifecycle controls bar: enable switch, run_mode toggle, test/restart/uninstall
      var enableSwitch = button("ext-switch", "", async function () {
        var nextEnabled = !st.enabled;
        enableSwitch.disabled = true;
        if (!nextEnabled) teardownExtensionPanels(id, {skipRevoke: false});
        try {
          await api("/api/extensions/" + encodeURIComponent(id) + "/enable", {enabled: nextEnabled});
          setNotice("ok", nextEnabled ? tr("js.settings.extensions.enabled_ok", id) : tr("js.settings.extensions.disabled_ok", id));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          await refresh();
        }
      });
      enableSwitch.disabled = hasLocalError;
      enableSwitch.setAttribute("role", "switch");
      enableSwitch.setAttribute("aria-checked", String(!!st.enabled));
      enableSwitch.setAttribute("aria-label", tr("js.settings.extensions.enable_label"));
      enableSwitch.setAttribute("data-ext-enable", id);

      var enableWrap = append(
        el("label", "ext-switch-wrap"),
        enableSwitch,
        el("span", "", st.enabled ? tr("js.settings.extensions.enabled") : tr("js.settings.extensions.disabled"))
      );

      var effectiveMode = st.effective_run_mode || "background";
      var seg = el("div", "ext-seg");
      seg.setAttribute("role", "group");
      seg.setAttribute("aria-label", tr("js.settings.extensions.run_mode.label"));
      ["background", "on-demand"].forEach(function (mode) {
        var lblKey = mode === "background"
          ? "js.settings.extensions.run_mode.background"
          : "js.settings.extensions.run_mode.on_demand";
        var btn = button("ext-seg-btn", tr(lblKey), async function () {
          if (effectiveMode === mode) return;
          btn.disabled = true;
          try {
            await api("/api/extensions/" + encodeURIComponent(id) + "/run-mode", {run_mode: mode});
            setNotice("ok", tr("js.settings.extensions.run_mode.saved"));
            await refresh();
          } catch (err) {
            setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
            render();
          }
        });
        btn.disabled = hasLocalError;
        btn.setAttribute("aria-pressed", String(effectiveMode === mode));
        btn.setAttribute("data-ext-runmode", mode);
        seg.append(btn);
      });

      var testBtn = button("ext-btn", tr("js.settings.extensions.test_connection"), async function () {
        testBtn.disabled = true;
        try {
          var res = await api("/api/extensions/" + encodeURIComponent(id) + "/test-connection", {});
          var ok = res && res.result && res.result.ok;
          setNotice(ok ? "ok" : "warn", (res && res.result && res.result.message) || (ok
            ? tr("js.settings.extensions.test_ok")
            : tr("js.settings.extensions.test_attention")));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
      testBtn.disabled = hasLocalError || !st.enabled;
      testBtn.setAttribute("data-ext-test", id);

      var restartBtn = button("ext-btn", tr("js.settings.extensions.restart"), async function () {
        restartBtn.disabled = true;
        try {
          await api("/api/extensions/" + encodeURIComponent(id) + "/restart", {});
          setNotice("ok", tr("js.settings.extensions.restarted", id));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          await refresh();
        }
      });
      restartBtn.disabled = hasLocalError || !st.enabled;
      restartBtn.setAttribute("data-ext-restart", id);

      var applyAction = rt.config_restart_required ? "restart_required" : rt.config_apply_action;
      if (!rt.manual_restart_required && (applyAction === "restart_required" || applyAction === "retry_recommended")) {
        var applyBanner = el("div", "ext-config-apply-banner" + (applyAction === "restart_required" ? " ext-config-apply-warning" : ""));
        applyBanner.setAttribute("data-ext-config-apply", applyAction);
        applyBanner.setAttribute("role", "status");
        applyBanner.append(el("span", "", configApplyText(applyAction) + (rt.config_apply_message ? " " + rt.config_apply_message : "")));
        var applyBtn = button("ext-btn", tr(applyAction === "restart_required" ? "js.settings.extensions.restart" : "js.settings.extensions.test_connection"), function () {
          (applyAction === "restart_required" ? restartBtn : testBtn).click();
        });
        applyBtn.disabled = hasLocalError || !st.enabled;
        applyBanner.append(applyBtn);
        body.append(applyBanner);
      }

      var uninstallActions = el("div", "ext-row-actions");
      if (item.local_dev) {
        if (state.confirmUnregister.has(id)) {
          var confirmUnreg = button("ext-btn danger", tr("js.settings.extensions.local.unregister_confirm"), async function () {
            confirmUnreg.disabled = true;
            if (!item.local_error) {
              teardownExtensionPanels(id, {skipRevoke: false});
            }
            try {
              await api("/api/extensions/local/unregister", {id: id});
              state.confirmUnregister.delete(id);
              if (!item.local_error) {
                state.revealedWebhooks.delete(id);
              }
              if (state.pendingLocalConsent && state.pendingLocalConsent.target === id) {
                state.pendingLocalConsent = null;
              }
              setNotice("ok", tr("js.settings.extensions.local.unregistered", id));
              await refresh();
            } catch (err) {
              setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
              render();
            }
          });
          confirmUnreg.setAttribute("data-ext-unregister-confirm", id);
          var cancelUnreg = button("ext-btn", tr("js.settings.extensions.cancel"), function () {
            state.confirmUnregister.delete(id);
            render();
          });
          cancelUnreg.setAttribute("data-ext-unregister-cancel", id);
          var unregHint = el("span", "ext-unregister-hint", tr("js.settings.extensions.local.unregister_hint"));
          unregHint.setAttribute("data-ext-unregister-hint", id);
          append(uninstallActions, confirmUnreg, cancelUnreg, unregHint);
        } else {
          var unregBtn = button("ext-btn danger", tr("js.settings.extensions.local.unregister"), function () {
            state.confirmUnregister.add(id);
            render();
          });
          unregBtn.setAttribute("data-ext-unregister", id);
          uninstallActions.append(unregBtn);
        }
      } else if (state.confirmUninstall.has(id)) {
        var confirmDel = button("ext-btn danger", tr("js.settings.extensions.uninstall_confirm"), async function () {
          confirmDel.disabled = true;
          teardownExtensionPanels(id, {skipRevoke: false});
          try {
            await api("/api/extensions/" + encodeURIComponent(id) + "/uninstall", {});
            state.confirmUninstall.delete(id);
            state.revealedWebhooks.delete(id);
            setNotice("ok", tr("js.settings.extensions.uninstalled", id));
            await refresh();
          } catch (err) {
            setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
            render();
          }
        });
        confirmDel.setAttribute("data-ext-uninstall-confirm", id);
        var cancelDel = button("ext-btn", tr("js.settings.extensions.cancel"), function () {
          state.confirmUninstall.delete(id);
          render();
        });
        append(uninstallActions, confirmDel, cancelDel);
      } else {
        var uninstallBtn = button("ext-btn danger", tr("js.settings.extensions.uninstall"), function () {
          state.confirmUninstall.add(id);
          render();
        });
        uninstallBtn.setAttribute("data-ext-uninstall", id);
        uninstallActions.append(uninstallBtn);
      }

      body.append(append(
        el("div", "ext-controls-bar"),
        enableWrap,
        seg,
        append(el("div", "ext-row-actions"), testBtn, restartBtn, uninstallActions)
      ));

      // Multi-step interactive re-auth prompt
      if (rt.active_challenge) {
        body.append(renderReauthBox(id, rt.active_challenge));
      }

      // Declarative config_schema form
      if (manifest.config_schema && Array.isArray(manifest.config_schema.fields) && manifest.config_schema.fields.length) {
        body.append(renderConfigSchemaForm(item));
      }

      // Optional non-secret sandboxed UI panels (Phase 4)
      if (Array.isArray(manifest.ui_panels) && manifest.ui_panels.length) {
        body.append(renderUIPanelsBlock(item));
      }

      // Ingress endpoints (OAuth callback + optional webhook secret URL)
      if (!item.local_error) {
        body.append(renderIngressBlock(item));
      }

      return append(card, head, body);
    }

    function renderReauthBox(pluginID, challenge) {
      var box = el("div", "ext-reauth-box");
      box.setAttribute("data-ext-reauth", pluginID);

      box.append(el("h4", "ext-consent-title", tr("js.settings.extensions.reauth.title")));
      if (challenge.message) {
        box.append(el("div", "ext-field-desc", challenge.message));
      }
      if (challenge.challenge_asset_blob_id) {
        var img = el("img", "ext-reauth-img");
        img.src = "/api/extensions/" + encodeURIComponent(pluginID) + "/blobs/" + encodeURIComponent(challenge.challenge_asset_blob_id);
        img.alt = tr("js.settings.extensions.reauth.asset_alt");
        img.setAttribute("data-ext-reauth-img", challenge.challenge_asset_blob_id);
        box.append(img);
      }
      if (challenge.qr_text) {
        var qr = el("pre", "ext-reauth-qr", challenge.qr_text);
        qr.setAttribute("data-ext-reauth-qr", "");
        box.append(qr);
      }

      var inputs = new Map();
      (challenge.fields_schema || []).forEach(function (field) {
        var wrap = el("div", "ext-field");
        wrap.append(el("label", "ext-field-label", field.label || field.key));
        var inp;
        if (field.type === "multiline_secret") {
          inp = el("textarea", "ext-textarea");
          inp.setAttribute("data-ws-secret", "1");
        } else {
          inp = el("input", "ext-input");
          inp.type = field.type === "secret" ? "password" : field.type === "external_url" ? "url" : "text";
        }
        inp.autocomplete = "off";
        inp.setAttribute("data-ext-reauth-field", field.key);
        if (field.placeholder) inp.placeholder = field.placeholder;
        inputs.set(field.key, inp);
        wrap.append(inp);
        box.append(wrap);
      });

      var submitBtn = button("ext-btn primary", tr("js.settings.extensions.reauth.submit"), async function () {
        submitBtn.disabled = true;
        var values = {};
        inputs.forEach(function (inp, k) { values[k] = inp.value; });
        try {
          var res = await api("/api/extensions/" + encodeURIComponent(pluginID) + "/auth/submit", {
            challenge_id: challenge.challenge_id,
            action: "submit",
            values: values
          });
          inputs.forEach(function (inp) { inp.value = ""; });
          var status = res && res.result && res.result.status;
          setNotice(status === "authenticated" ? "ok" : "warn",
            (res && res.result && res.result.message) || tr("js.settings.extensions.reauth.updated"));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
      submitBtn.setAttribute("data-ext-reauth-submit", pluginID);

      var cancelBtn = button("ext-btn", tr("js.settings.extensions.reauth.cancel"), async function () {
        cancelBtn.disabled = true;
        try {
          await api("/api/extensions/" + encodeURIComponent(pluginID) + "/auth/submit", {
            challenge_id: challenge.challenge_id,
            action: "cancel"
          });
          setNotice("ok", tr("js.settings.extensions.reauth.cancelled"));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
      cancelBtn.setAttribute("data-ext-reauth-cancel", pluginID);

      box.append(append(el("div", "ext-row-actions"), submitBtn, cancelBtn));
      return box;
    }

    function renderConfigSchemaForm(item) {
      var id = item.id;
      var fields = (item.manifest && item.manifest.config_schema && item.manifest.config_schema.fields) || [];
      var currentConfig = (item.state && item.state.config) || {};
      var secretStatuses = new Map();
      ((item.auth && item.auth.config_secrets) || []).forEach(function (s) {
        secretStatuses.set(s.key, s);
      });

      var block = el("div", "ext-section-block");
      block.setAttribute("data-ext-config-form", id);
      block.append(el("h4", "ext-section-heading", tr("js.settings.extensions.config.title")));

      var fieldControls = [];
      var clearSet = new Set();

      fields.forEach(function (f) {
        var wrap = el("div", "ext-field");
        var head = el("div", "ext-field-head");
        var label = el("label", "ext-field-label", f.label || f.key);
        head.append(label);

        var isSecret = f.type === "secret" || f.type === "multiline_secret";
        var sStatus = secretStatuses.get(f.key);
        if (isSecret && sStatus && sStatus.configured) {
          var badge = el("span", "ext-badge connected", tr("js.settings.extensions.config.secret_set", sStatus.masked || "••••"));
          badge.setAttribute("data-ext-secret-badge", f.key);
          head.append(badge);
        }
        wrap.append(head);
        if (f.description) wrap.append(el("div", "ext-field-desc", f.description));

        if (f.type === "bool") {
          var cb = el("input", "");
          cb.type = "checkbox";
          cb.checked = !!currentConfig[f.key];
          cb.setAttribute("data-ext-config-field", f.key);
          var row = append(el("label", "ext-switch-wrap"), cb, el("span", "", f.label || f.key));
          wrap.append(row);
          fieldControls.push({field: f, read: function () { return !!cb.checked; }, isSecret: false});
        } else if (f.type === "multiline_secret") {
          var ta = el("textarea", "ext-textarea");
          ta.autocomplete = "off";
          ta.setAttribute("data-ws-secret", "1");
          ta.setAttribute("data-ext-config-field", f.key);
          ta.placeholder = sStatus && sStatus.configured
            ? tr("js.settings.extensions.config.secret_replace_placeholder")
            : (f.placeholder || "");
          wrap.append(ta);
          fieldControls.push({field: f, read: function () { return ta.value; }, clearInput: function () { ta.value = ""; }, isSecret: true});
        } else {
          var inp = el("input", "ext-input");
          inp.autocomplete = "off";
          inp.setAttribute("data-ext-config-field", f.key);
          if (f.type === "secret") {
            inp.type = "password";
            inp.setAttribute("data-ws-secret", "1");
            inp.placeholder = sStatus && sStatus.configured
              ? tr("js.settings.extensions.config.secret_replace_placeholder")
              : (f.placeholder || "");
          } else {
            inp.type = f.type === "external_url" ? "url" : "text";
            inp.value = currentConfig[f.key] != null ? String(currentConfig[f.key]) : "";
            if (f.placeholder) inp.placeholder = f.placeholder;
          }
          wrap.append(inp);
          fieldControls.push({field: f, read: function () { return inp.value; }, clearInput: function () { inp.value = ""; }, isSecret: isSecret});
        }

        if (isSecret && sStatus && sStatus.configured) {
          var clrBtn = button("ext-btn danger", tr("js.settings.extensions.config.clear_secret"), function () {
            if (clearSet.has(f.key)) {
              clearSet.delete(f.key);
              clrBtn.textContent = tr("js.settings.extensions.config.clear_secret");
            } else {
              clearSet.add(f.key);
              clrBtn.textContent = tr("js.settings.extensions.config.clear_secret_pending");
            }
          });
          clrBtn.setAttribute("data-ext-secret-clear", f.key);
          wrap.append(append(el("div", "ext-row-actions"), clrBtn));
        }

        block.append(wrap);
      });

      var saveBtn = button("ext-btn primary", tr("js.settings.extensions.config.save"), async function () {
        saveBtn.disabled = true;
        var nextConfig = {};
        var nextSecrets = {};
        fieldControls.forEach(function (fc) {
          var v = fc.read();
          if (fc.isSecret) {
            if (typeof v === "string" && v !== "") nextSecrets[fc.field.key] = v;
          } else {
            nextConfig[fc.field.key] = v;
          }
        });
        try {
          var resp = await api("/api/extensions/" + encodeURIComponent(id) + "/config", {
            config: nextConfig,
            secrets: nextSecrets,
            clear_secrets: Array.from(clearSet)
          });
          fieldControls.forEach(function (fc) { if (fc.clearInput) fc.clearInput(); });
          var outcome = resp && resp.config_apply;
          var action = outcome && outcome.action;
          setNotice(action === "restart_required" || action === "reauth_required" ? "warn" : "ok",
            configApplyText(action) +
            (outcome && outcome.message ? " " + outcome.message : ""));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.config.save_failed"));
          render();
        }
      });
      saveBtn.setAttribute("data-ext-config-save", id);
      block.append(append(el("div", "ext-row-actions"), saveBtn));
      return block;
    }

    function renderIngressBlock(item) {
      var id = item.id;
      var manifest = item.manifest || {};
      var block = el("div", "ext-section-block");
      block.setAttribute("data-ext-ingress", id);
      block.append(el("h4", "ext-section-heading", tr("js.settings.extensions.ingress.title")));

      var copyText = function (txt) {
        if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
          navigator.clipboard.writeText(txt).catch(function () {});
        }
      };

      // OAuth loopback callback URL
      var oauthCopy = button("ext-btn", tr("js.settings.extensions.copy"), function () {
        copyText(item.oauth_callback_url || "");
        setNotice("ok", tr("js.settings.extensions.copied"));
        render();
      });
      block.append(append(
        el("div", "ext-field"),
        el("span", "ext-field-label", tr("js.settings.extensions.ingress.oauth_label")),
        append(el("div", "ext-mono-row"), el("span", "ext-mono-val", item.oauth_callback_url || ""), oauthCopy)
      ));

      if (manifest.webhook_ingress) {
        var revealed = state.revealedWebhooks.get(id);
        var whWrap = el("div", "ext-field");
        whWrap.append(el("span", "ext-field-label", tr("js.settings.extensions.ingress.webhook_label")));

        var actions = el("div", "ext-row-actions");
        var showBtn = button("ext-btn", revealed
          ? tr("js.settings.extensions.ingress.hide")
          : tr("js.settings.extensions.ingress.show"),
          async function () {
            if (revealed) {
              state.revealedWebhooks.delete(id);
              render();
              return;
            }
            showBtn.disabled = true;
            try {
              var res = await api("/api/extensions/" + encodeURIComponent(id) + "/webhook-secret", {action: "ensure"});
              state.revealedWebhooks.set(id, res);
              render();
            } catch (err) {
              setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
              render();
            }
          }
        );
        showBtn.setAttribute("data-ext-webhook-show", id);

        var rotateBtn = button("ext-btn danger", tr("js.settings.extensions.ingress.rotate"), async function () {
          rotateBtn.disabled = true;
          try {
            var res = await api("/api/extensions/" + encodeURIComponent(id) + "/webhook-secret", {action: "rotate"});
            state.revealedWebhooks.set(id, res);
            setNotice("ok", tr("js.settings.extensions.ingress.rotated"));
            await refresh();
          } catch (err) {
            setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
            render();
          }
        });
        rotateBtn.setAttribute("data-ext-webhook-rotate", id);

        append(actions, showBtn, rotateBtn);
        whWrap.append(actions);

        if (revealed && revealed.webhook_url) {
          var whVal = el("span", "ext-mono-val", revealed.webhook_url);
          whVal.setAttribute("data-ext-webhook-url", id);
          var whCopy = button("ext-btn", tr("js.settings.extensions.copy"), function () {
            copyText(revealed.webhook_url);
            setNotice("ok", tr("js.settings.extensions.copied"));
            render();
          });
          whWrap.append(append(el("div", "ext-mono-row"), whVal, whCopy));
        }
        block.append(whWrap);
      }

      return block;
    }

    function render() {
      teardownPanels({skipRevoke: false});
      root.replaceChildren();
      var nb = el("div", "ext-banner " + (state.noticeKind || ""), state.notice || "");
      nb.setAttribute("role", state.noticeKind === "err" ? "alert" : "status");
      nb.setAttribute("data-ext-notice", "");
      nb.hidden = !state.notice;
      state.noticeNode = nb;
      root.append(nb);
      if (state.error) {
        var eb = el("div", "ext-banner err", state.error);
        eb.setAttribute("role", "alert");
        root.append(eb);
      }
      if (!state.overview) {
        root.append(el("div", "ext-empty", tr("js.settings.loading")));
        return;
      }

      var ov = state.overview;
      if (ov.cache_enabled === false) {
        root.append(el("div", "ext-banner warn", tr("js.settings.extensions.cache_disabled", ov.cache_error || "")));
      }

      root.append(renderSourcesCard(ov));
      root.append(renderLocalDevCard());

      var installed = ov.extensions || [];
      if (installed.length === 0) {
        var emptyCard = append(
          el("section", "ext-card"),
          append(el("div", "ext-card-head"), el("h3", "ext-card-title", tr("js.settings.extensions.installed.title"))),
          append(
            el("div", "ext-card-body"),
            append(
              el("div", "ext-empty"),
              el("strong", "", tr("js.settings.extensions.installed.empty_title")),
              el("span", "", tr("js.settings.extensions.installed.empty_desc"))
            )
          )
        );
        emptyCard.setAttribute("data-ext-installed-card", "");
        root.append(emptyCard);
      } else {
        installed.forEach(function (item) {
          root.append(renderExtensionCard(item));
        });
      }
    }

    return {
      element: root,
      refresh: refresh,
      render: render,
      teardownPanels: teardownPanels,
      destroy: destroy
    };
  }

  window.WsSettingsExtensions = {create: create};
})();
