/* Settings -> Extensions: marketplace sources, trust-consent installation,
 * lifecycle & run_mode controls, declarative config_schema forms with masked
 * wscred secrets, webhook/OAuth loopback ingress, and multi-step re-auth. */
(function () {
  "use strict";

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
      revealedWebhooks: new Map(), // pluginID -> {secret, webhook_url}
      confirmUninstall: new Set() // pluginID -> 2-step confirm arm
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

    function setNotice(kind, text) {
      state.noticeKind = kind || "";
      state.notice = text || "";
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

    function renderExtensionCard(item) {
      var id = item.id;
      var manifest = item.manifest || {};
      var st = item.state || {};
      var rt = item.runtime || {};
      var auth = item.auth || {};

      var card = el("section", "ext-card");
      card.setAttribute("data-ext-card", id);

      var sm = statusMeta(item);
      var statusBadge = el("span", "ext-badge " + sm.cls, sm.text);
      statusBadge.setAttribute("data-ext-status-badge", id);

      var procBadge = el("span", "ext-badge", rt.running
        ? tr("js.settings.extensions.process.running", rt.pid || 0)
        : tr("js.settings.extensions.process.stopped"));
      procBadge.setAttribute("data-ext-running", rt.running ? "true" : "false");

      var head = append(
        el("div", "ext-card-head"),
        append(
          el("div", "ext-card-head-left"),
          el("h3", "ext-card-title", manifest.name || id),
          el("span", "ext-card-meta", id + " · v" + (manifest.version || "?")),
          el("span", "ext-badge", manifest.runtime || "python")
        ),
        append(el("div", "ext-card-head-right"), statusBadge, procBadge)
      );

      var body = el("div", "ext-card-body");

      if (manifest.description) {
        body.append(el("div", "ext-field-desc", manifest.description));
      }
      if (rt.message) {
        body.append(el("div", "ext-banner " + (rt.status === "error" ? "err" : rt.status === "reauth_required" || rt.status === "rate_limited" ? "warn" : ""), rt.message));
      }
      if (rt.manual_restart_required) {
        body.append(el("div", "ext-banner err", tr("js.settings.extensions.manual_restart_notice")));
      }

      // Lifecycle controls bar: enable switch, run_mode toggle, test/restart/uninstall
      var enableSwitch = button("ext-switch", "", async function () {
        var nextEnabled = !st.enabled;
        enableSwitch.disabled = true;
        try {
          await api("/api/extensions/" + encodeURIComponent(id) + "/enable", {enabled: nextEnabled});
          setNotice("ok", nextEnabled ? tr("js.settings.extensions.enabled_ok", id) : tr("js.settings.extensions.disabled_ok", id));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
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
      testBtn.disabled = !st.enabled;
      testBtn.setAttribute("data-ext-test", id);

      var restartBtn = button("ext-btn", tr("js.settings.extensions.restart"), async function () {
        restartBtn.disabled = true;
        try {
          await api("/api/extensions/" + encodeURIComponent(id) + "/restart", {});
          setNotice("ok", tr("js.settings.extensions.restarted", id));
          await refresh();
        } catch (err) {
          setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
      restartBtn.disabled = !st.enabled;
      restartBtn.setAttribute("data-ext-restart", id);

      var uninstallActions = el("div", "ext-row-actions");
      if (state.confirmUninstall.has(id)) {
        var confirmDel = button("ext-btn danger", tr("js.settings.extensions.uninstall_confirm"), async function () {
          confirmDel.disabled = true;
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

      // Ingress endpoints (OAuth callback + optional webhook secret URL)
      body.append(renderIngressBlock(item));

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
          await api("/api/extensions/" + encodeURIComponent(id) + "/config", {
            config: nextConfig,
            secrets: nextSecrets,
            clear_secrets: Array.from(clearSet)
          });
          fieldControls.forEach(function (fc) { if (fc.clearInput) fc.clearInput(); });
          setNotice("ok", tr("js.settings.extensions.config.saved"));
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
      root.replaceChildren();
      if (state.notice) {
        var nb = el("div", "ext-banner " + state.noticeKind, state.notice);
        nb.setAttribute("role", state.noticeKind === "err" ? "alert" : "status");
        root.append(nb);
      }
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
      render: render
    };
  }

  window.WsSettingsExtensions = {create: create};
})();
