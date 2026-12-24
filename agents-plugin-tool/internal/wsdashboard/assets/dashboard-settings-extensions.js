/* Settings -> Extensions: marketplace sources, trust-consent installation,
 * lifecycle & run_mode controls, declarative config_schema forms with masked
 * wscred secrets, webhook/OAuth loopback ingress, multi-step re-auth, and
 * optional non-secret sandboxed iframe UI panels.
 *
 * Modules: -state, -cards. */
(function () {
  "use strict";

  var ST = window.WsSettingsExtensionsState;
  var CD = window.WsSettingsExtensionsCards;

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

    var ext = {
      ctx: ctx,
      el: el,
      button: button,
      append: append,
      tr: tr,
      root: root,
      state: state,
      render: function () {}
    };
    var ops = ST.create(ext);
    Object.assign(ext, ops);
    var cards = CD.create(ext);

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

      var sm = ext.statusMeta(item);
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
              var res = await ext.api("/api/extensions/local/inspect", {path: item.local_dir});
              state.pendingLocalConsent = {target: id, inspect: res};
              ext.setNotice("", "");
            } catch (err) {
              state.pendingLocalConsent = null;
              ext.setNotice("err", (err && err.message) || tr("js.settings.extensions.local.inspect_failed"));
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
          body.append(cards.renderLocalTrustConsentDialog(state.pendingLocalConsent));
        }
      }

      // Lifecycle controls bar: enable switch, run_mode toggle, test/restart/uninstall
      var enableSwitch = button("ext-switch", "", async function () {
        var nextEnabled = !st.enabled;
        enableSwitch.disabled = true;
        if (!nextEnabled) ext.teardownExtensionPanels(id, {skipRevoke: false});
        try {
          await ext.api("/api/extensions/" + encodeURIComponent(id) + "/enable", {enabled: nextEnabled});
          ext.setNotice("ok", nextEnabled ? tr("js.settings.extensions.enabled_ok", id) : tr("js.settings.extensions.disabled_ok", id));
          await ext.refresh();
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          await ext.refresh();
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
            await ext.api("/api/extensions/" + encodeURIComponent(id) + "/run-mode", {run_mode: mode});
            ext.setNotice("ok", tr("js.settings.extensions.run_mode.saved"));
            await ext.refresh();
          } catch (err) {
            ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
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
          var res = await ext.api("/api/extensions/" + encodeURIComponent(id) + "/test-connection", {});
          var ok = res && res.result && res.result.ok;
          ext.setNotice(ok ? "ok" : "warn", (res && res.result && res.result.message) || (ok
            ? tr("js.settings.extensions.test_ok")
            : tr("js.settings.extensions.test_attention")));
          await ext.refresh();
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
      testBtn.disabled = hasLocalError || !st.enabled;
      testBtn.setAttribute("data-ext-test", id);

      var restartBtn = button("ext-btn", tr("js.settings.extensions.restart"), async function () {
        restartBtn.disabled = true;
        try {
          await ext.api("/api/extensions/" + encodeURIComponent(id) + "/restart", {});
          ext.setNotice("ok", tr("js.settings.extensions.restarted", id));
          await ext.refresh();
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          await ext.refresh();
        }
      });
      restartBtn.disabled = hasLocalError || !st.enabled;
      restartBtn.setAttribute("data-ext-restart", id);

      var applyAction = rt.config_restart_required ? "restart_required" : rt.config_apply_action;
      if (!rt.manual_restart_required && (applyAction === "restart_required" || applyAction === "retry_recommended")) {
        var applyBanner = el("div", "ext-config-apply-banner" + (applyAction === "restart_required" ? " ext-config-apply-warning" : ""));
        applyBanner.setAttribute("data-ext-config-apply", applyAction);
        applyBanner.setAttribute("role", "status");
        applyBanner.append(el("span", "", ext.configApplyText(applyAction) + (rt.config_apply_message ? " " + rt.config_apply_message : "")));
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
              ext.teardownExtensionPanels(id, {skipRevoke: false});
            }
            try {
              await ext.api("/api/extensions/local/unregister", {id: id});
              state.confirmUnregister.delete(id);
              if (!item.local_error) {
                state.revealedWebhooks.delete(id);
              }
              if (state.pendingLocalConsent && state.pendingLocalConsent.target === id) {
                state.pendingLocalConsent = null;
              }
              ext.setNotice("ok", tr("js.settings.extensions.local.unregistered", id));
              await ext.refresh();
            } catch (err) {
              ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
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
          ext.teardownExtensionPanels(id, {skipRevoke: false});
          try {
            await ext.api("/api/extensions/" + encodeURIComponent(id) + "/uninstall", {});
            state.confirmUninstall.delete(id);
            state.revealedWebhooks.delete(id);
            ext.setNotice("ok", tr("js.settings.extensions.uninstalled", id));
            await ext.refresh();
          } catch (err) {
            ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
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
        body.append(ext.renderUIPanelsBlock(item));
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
          var res = await ext.api("/api/extensions/" + encodeURIComponent(pluginID) + "/auth/submit", {
            challenge_id: challenge.challenge_id,
            action: "submit",
            values: values
          });
          inputs.forEach(function (inp) { inp.value = ""; });
          var status = res && res.result && res.result.status;
          ext.setNotice(status === "authenticated" ? "ok" : "warn",
            (res && res.result && res.result.message) || tr("js.settings.extensions.reauth.updated"));
          await ext.refresh();
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
          render();
        }
      });
      submitBtn.setAttribute("data-ext-reauth-submit", pluginID);

      var cancelBtn = button("ext-btn", tr("js.settings.extensions.reauth.cancel"), async function () {
        cancelBtn.disabled = true;
        try {
          await ext.api("/api/extensions/" + encodeURIComponent(pluginID) + "/auth/submit", {
            challenge_id: challenge.challenge_id,
            action: "cancel"
          });
          ext.setNotice("ok", tr("js.settings.extensions.reauth.cancelled"));
          await ext.refresh();
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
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
          var resp = await ext.api("/api/extensions/" + encodeURIComponent(id) + "/config", {
            config: nextConfig,
            secrets: nextSecrets,
            clear_secrets: Array.from(clearSet)
          });
          fieldControls.forEach(function (fc) { if (fc.clearInput) fc.clearInput(); });
          var outcome = resp && resp.config_apply;
          var action = outcome && outcome.action;
          ext.setNotice(action === "restart_required" || action === "reauth_required" ? "warn" : "ok",
            ext.configApplyText(action) +
            (outcome && outcome.message ? " " + outcome.message : ""));
          await ext.refresh();
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.config.save_failed"));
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
        ext.setNotice("ok", tr("js.settings.extensions.copied"));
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
              var res = await ext.api("/api/extensions/" + encodeURIComponent(id) + "/webhook-secret", {action: "ensure"});
              state.revealedWebhooks.set(id, res);
              render();
            } catch (err) {
              ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
              render();
            }
          }
        );
        showBtn.setAttribute("data-ext-webhook-show", id);

        var rotateBtn = button("ext-btn danger", tr("js.settings.extensions.ingress.rotate"), async function () {
          rotateBtn.disabled = true;
          try {
            var res = await ext.api("/api/extensions/" + encodeURIComponent(id) + "/webhook-secret", {action: "rotate"});
            state.revealedWebhooks.set(id, res);
            ext.setNotice("ok", tr("js.settings.extensions.ingress.rotated"));
            await ext.refresh();
          } catch (err) {
            ext.setNotice("err", err.message || tr("js.settings.extensions.action_failed"));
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
            ext.setNotice("ok", tr("js.settings.extensions.copied"));
            render();
          });
          whWrap.append(append(el("div", "ext-mono-row"), whVal, whCopy));
        }
        block.append(whWrap);
      }

      return block;
    }

    function render() {
      ext.teardownPanels({skipRevoke: false});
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

      root.append(cards.renderSourcesCard(ov));
      root.append(cards.renderLocalDevCard());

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

    ext.render = render;

    return {
      element: root,
      refresh: ext.refresh,
      render: render,
      teardownPanels: ext.teardownPanels,
      destroy: ext.destroy
    };
  }

  window.WsSettingsExtensions = {create: create};
})();
