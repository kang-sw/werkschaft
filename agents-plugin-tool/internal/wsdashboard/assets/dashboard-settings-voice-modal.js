/* OpenRouter (Voice) shared-key modal and provider row renderer extracted from
 * dashboard-settings-voice.js. */
(function () {
  "use strict";

  function create(deps) {
    var DEFAULT_PROVIDER_ROWS = deps.DEFAULT_PROVIDER_ROWS;
    var el = deps.el;
    var button = deps.button;
    var btn = deps.btn;
    var hold = deps.hold;
    var message = deps.message;
    var t = deps.t;
    var doc = deps.doc;
    var errorText = deps.errorText;
    var accountRequest = deps.accountRequest;
    var onChange = deps.onChange;
    var onOpenLocal = deps.onOpenLocal;
    var onOpenAccount = deps.onOpenAccount;
    var rowsEl = deps.rowsEl;
    var vmod = deps.vmod;
    var keyState = deps.keyState;
    var state = deps.state;
    var evalProvider = deps.evalProvider;
    var nativeReasonCopy = deps.nativeReasonCopy;
    var localEndpointNames = deps.localEndpointNames;
    var makePill = deps.makePill;
    var showKeyForm = deps.showKeyForm;
    var changeVoiceKey = deps.changeVoiceKey;
    var saveGlobalConfig = deps.saveGlobalConfig;
    var updateStatusVoiceKey = deps.updateStatusVoiceKey;
    var ensureInOrder = deps.ensureInOrder;
    var render = deps.render;

    // --- OpenRouter (Voice) modal ---
    function closeOpenRouterModal() {
      var modal = state.modal;
      if (!modal.open) return;
      modal.open = false;
      modal.sharedTouched = false;
      modal.key = "";
      if (modal.scrim) {
        modal.scrim.remove();
        modal.scrim = null;
        modal.dlg = null;
      }
      var trigger = rowsEl.querySelector('[data-voice-provider="openrouter"] button');
      if (trigger && typeof trigger.focus === "function") trigger.focus();
    }

    function openOpenRouterModal() {
      var modal = state.modal;
      var ev = evalProvider("openrouter");
      modal.open = true;
      modal.shared = !!(ev.topConfigured && state.voiceCfg.sharedEffective);
      modal.sharedTouched = false;
      modal.key = "";
      modal.saving = false;
      modal.error = "";
      if (vmod) vmod.beginModal();
      if (!modal.scrim) {
        var scrim = el("div", "vmodal-scrim");
        scrim.dataset.voiceOrModal = "1";
        var dlg = el("div", "vmodal-dlg");
        dlg.setAttribute("role", "dialog");
        dlg.setAttribute("aria-modal", "true");
        dlg.setAttribute("aria-labelledby", "voice-or-modal-title");
        scrim.append(dlg);
        scrim.addEventListener("mousedown", function (e) {
          if (e.target === scrim && !modal.saving) closeOpenRouterModal();
        });
        doc.body.append(scrim);
        modal.scrim = scrim;
        modal.dlg = dlg;
      }
      renderOpenRouterModal();
    }

    function saveOpenRouterModal(removeDedicated) {
      var modal = state.modal;
      if (modal.saving) return;
      var ev = evalProvider("openrouter");
      var persistShared = !!(ev.topConfigured && modal.sharedTouched);
      var useShared = !!modal.shared;
      var rawKey = removeDedicated ? "" : String(modal.key || "").trim();
      if (rawKey && rawKey.indexOf("sk-or-") !== 0) {
        modal.error = t("js.settings.voice.or_key_prefix_error");
        renderOpenRouterModal();
        return;
      }
      var modelError = vmod ? vmod.validate() : "";
      if (modelError) {
        modal.error = modelError;
        renderOpenRouterModal();
        return;
      }
      modal.saving = true;
      modal.error = "";
      renderOpenRouterModal();
      // Persist dashboard.voice_openrouter_shared_key only when the user toggled
      // a visible switch (never write false silently without a Werk OpenRouter key).
      var chain = persistShared
        ? saveGlobalConfig("dashboard.voice_openrouter_shared_key", useShared).then(function () {
          state.voiceCfg.sharedExplicit = true;
          state.voiceCfg.sharedEffective = useShared;
        })
        : Promise.resolve();
      chain.then(function () {
        if (rawKey) {
          var body = { op: "set", provider: "openrouter_voice", key: rawKey };
          var req = accountRequest("key", body);
          delete body.key;
          return req.then(function (res) {
            if (res && res.status) updateStatusVoiceKey("openrouter_voice", res.status);
          });
        }
        if (removeDedicated) {
          return accountRequest("key", { op: "remove", provider: "openrouter_voice" }).then(function (res) {
            if (res && res.status) updateStatusVoiceKey("openrouter_voice", res.status);
          });
        }
      }).then(function () {
        return vmod ? vmod.commit() : null;
      }).then(function () {
        var after = evalProvider("openrouter");
        if (after.configured) return ensureInOrder("openrouter");
      }).then(function () {
        modal.saving = false;
        closeOpenRouterModal();
        render();
        onChange();
      }, function (err) {
        modal.saving = false;
        modal.error = errorText(err && err.code);
        renderOpenRouterModal();
      });
    }

    function renderOpenRouterModal() {
      var modal = state.modal;
      if (!modal.open || !modal.dlg) return;
      var dlg = modal.dlg;
      dlg.replaceChildren();
      var ev = evalProvider("openrouter");
      var topConfigured = ev.topConfigured;
      var shared = !!(topConfigured && modal.shared);

      var title = el("h4", "", t("js.settings.voice.or_modal_title"));
      title.id = "voice-or-modal-title";
      dlg.append(title, el("p", "vmodal-sub", t("js.settings.voice.or_modal_sub")));

      // Show "Reuse Werk OpenRouter key" toggle ONLY when the Werk OpenRouter key is configured.
      if (topConfigured) {
        var swRow = el("div", "vsw-row" + (shared ? " on" : ""));
        var swLabel = el("div", "vsw-label");
        swLabel.append(
          el("b", "", t("js.settings.voice.or_use_top_label")),
          el("span", "", t("js.settings.voice.or_use_top_desc", ev.topMasked || "sk-or-…"))
        );
        var sw = button("vsw", "", function () {
          if (modal.saving) return;
          modal.shared = !modal.shared;
          modal.sharedTouched = true;
          modal.error = "";
          renderOpenRouterModal();
        });
        sw.dataset.voiceOrShared = "1";
        sw.setAttribute("role", "switch");
        sw.setAttribute("aria-checked", String(shared));
        sw.setAttribute("aria-label", t("js.settings.voice.or_use_top_label"));
        swRow.append(swLabel, sw);
        dlg.append(swRow, el("p", "vmodal-note", t(shared ? "js.settings.voice.or_shared_on_note" : "js.settings.voice.or_shared_off_note")));
      } else {
        dlg.append(el("p", "vmodal-note warn", t("js.settings.voice.or_no_top_key_note")));
      }

      var flbl = el("label", "vmodal-flbl", t("js.settings.voice.or_dedicated_label"));
      flbl.htmlFor = "voice-or-dedicated-key";
      var inp = el("input", "vmodal-fin");
      inp.id = "voice-or-dedicated-key";
      inp.dataset.voiceOrKeyInput = "1";
      inp.type = "password";
      inp.autocomplete = "off";
      inp.spellcheck = false;
      inp.disabled = modal.saving;
      inp.placeholder = ev.masked
        ? "sk-or-v1-…"
        : (shared ? t("js.settings.voice.or_reusing_placeholder", ev.topMasked || "sk-or-…") : "sk-or-v1-…");
      inp.value = modal.key;
      inp.addEventListener("input", function () {
        modal.key = inp.value;
        modal.error = "";
      });
      dlg.append(flbl, inp);

      if (ev.masked) {
        dlg.append(el("p", "vmodal-note", t("js.settings.voice.or_current_dedicated", ev.masked)));
      }
      if (modal.error) {
        var errEl = el("p", "vmodal-err", modal.error);
        errEl.setAttribute("role", "alert");
        dlg.append(errEl);
      }

      if (vmod) vmod.renderModal(dlg, modal.saving);
      var foot = el("div", "vmodal-foot");
      if (ev.masked) {
        var removeBtn = btn(t("js.settings.voice.or_remove_dedicated"), function () {
          saveOpenRouterModal(true);
        });
        removeBtn.disabled = modal.saving;
        foot.append(removeBtn);
      }
      var cancelBtn = btn(t("js.settings.account.cancel"), closeOpenRouterModal);
      cancelBtn.disabled = modal.saving;
      var saveBtn = btn(modal.saving ? t("js.settings.saving") : t("js.settings.save"), function () {
        saveOpenRouterModal(false);
      }, true);
      saveBtn.dataset.voiceOrSave = "1";
      saveBtn.disabled = modal.saving;
      foot.append(cancelBtn, saveBtn);
      dlg.append(foot);
    }

    function renderRows() {
      rowsEl.replaceChildren();
      DEFAULT_PROVIDER_ROWS.forEach(function (spec) {
        var id = spec.id;
        var ev = evalProvider(id);
        var row = el("div", "vprow");
        row.dataset.voiceProvider = id;
        row.tabIndex = -1;

        var av = el("span", "vprow-av", spec.av);
        var main = el("div", "vprow-main");
        var nameLine = el("div", "vprow-name", t(spec.rowKey));
        var hint = el("div", "vprow-hint");
        var acts = el("div", "vprow-acts");

        if (id === "native") {
          if (ev.available) {
            nameLine.append(makePill(t("js.settings.voice.native_available"), "ok"));
            hint.textContent = t(state.nativeStatus.on_device ? "js.settings.voice.native_on_device_hint" : "js.settings.voice.native_available_hint");
          } else {
            var nc = nativeReasonCopy(ev.reason);
            if (!ev.desktop) row.classList.add("is-dimmed");
            nameLine.append(makePill(nc.pill, nc.tone));
            hint.textContent = nc.hint;
          }
        } else if (id === "openrouter") {
          if (ev.mode === "dedicated") {
            nameLine.append(makePill(t("js.settings.voice.or_status_dedicated"), "ok"));
            hint.textContent = t("js.settings.voice.or_hint_dedicated", ev.masked || "");
          } else if (ev.mode === "shared") {
            nameLine.append(makePill(t("js.settings.voice.or_status_shared"), "pri"));
            hint.textContent = t("js.settings.voice.or_hint_shared", ev.topMasked || "sk-or-…");
          } else {
            nameLine.append(makePill(t("js.settings.account.unset"), "off"));
            hint.textContent = t(ev.sharedFlag && !ev.topConfigured
              ? "js.settings.voice.or_hint_shared_missing_top"
              : "js.settings.voice.or_hint_unset");
          }
          if (vmod) {
            var modelPill = makePill(vmod.effectiveModel(), "model");
            modelPill.title = t("js.settings.voice.or_model_pill_tip", vmod.effectiveModel());
            nameLine.append(modelPill);
          }
          acts.append(btn(t("js.settings.voice.configure"), openOpenRouterModal));
          if (onOpenAccount) {
            var accountBtn = button("vprow-chip-link", t("js.settings.voice.manage_shared_key"), function () {
              onOpenAccount();
            });
            accountBtn.dataset.voiceOpenAccount = "1";
            acts.append(accountBtn);
          }
        } else {
          var st = keyState[id] || { busy: false, error: "", form: null };
          if (ev.configured) {
            nameLine.append(makePill(t("js.settings.account.key_set") + (ev.masked ? " · " + ev.masked : ""), "ok"));
            hint.textContent = t(spec.descKey);
            if (!st.form) {
              acts.append(
                btn(t("js.settings.account.replace_key"), function () { showKeyForm(spec, row); }),
                hold("i-trash", t("js.settings.account.remove_voice_key", t(spec.rowKey)), function () { changeVoiceKey(spec, "remove"); })
              );
            }
          } else {
            nameLine.append(makePill(t("js.settings.account.unset"), "off"));
            hint.textContent = t(spec.descKey);
            if (!st.form) {
              acts.append(btn(t("js.settings.account.add_key"), function () { showKeyForm(spec, row); }));
            }
          }
          if (st.busy) acts.querySelectorAll("button").forEach(function (b) { b.disabled = true; });
          if (st.error && !st.form) main.append(message(st.error, "fail"));
        }

        main.prepend(nameLine, hint);
        row.append(av, main, acts);
        if (keyState[id] && keyState[id].form) row.append(keyState[id].form.form);
        rowsEl.append(row);
      });

      // Local STT endpoints summary row.
      var locals = localEndpointNames();
      var localRow = el("div", "vprow");
      localRow.dataset.voiceProvider = "local";
      localRow.tabIndex = -1;
      var lAv = el("span", "vprow-av", "LO");
      var lMain = el("div", "vprow-main");
      var lName = el("div", "vprow-name", t("js.settings.voice.local_row"));
      var lHint = el("div", "vprow-hint");
      var lActs = el("div", "vprow-acts");
      if (locals.length) {
        lName.append(makePill(t("js.settings.account.endpoint_count", locals.length), "ok"));
        lHint.textContent = t("js.settings.voice.local_configured_hint", locals.map(function (n) { return "local/" + n; }).join(", "));
        var firstLocalId = "local/" + locals[0];
        if (state.voiceCfg.order.indexOf(firstLocalId) < 0) {
          lActs.append(btn(t("js.settings.voice.add_to_order"), function () { ensureInOrder(firstLocalId); }));
        }
      } else {
        lName.append(makePill(t("js.settings.account.unset"), "off"));
        lHint.textContent = t("js.settings.voice.local_empty_hint");
      }
      lActs.append(btn(t("js.settings.voice.manage_local"), onOpenLocal));
      lMain.append(lName, lHint);
      localRow.append(lAv, lMain, lActs);
      rowsEl.append(localRow);
    }

    return {
      closeOpenRouterModal: closeOpenRouterModal,
      openOpenRouterModal: openOpenRouterModal,
      renderOpenRouterModal: renderOpenRouterModal,
      renderRows: renderRows
    };
  }

  window.WsSettingsVoiceModal = { create: create };
})();
