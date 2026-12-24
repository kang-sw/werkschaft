/* Voice Providers account settings section: Powerline priority bar, provider rows,
 * dedicated voice API key editors, and OpenRouter (Voice) shared-key modal. */
(function () {
  "use strict";

  var DEFAULT_PROVIDER_ROWS = [
    { id: "native", av: "OS", labelKey: "js.settings.voice.native_label", rowKey: "js.settings.voice.native_row" },
    { id: "openrouter", av: "OR", labelKey: "js.settings.voice.openrouter_label", rowKey: "js.settings.voice.openrouter_row" },
    { id: "openai_api", av: "OA", labelKey: "js.settings.voice.openai_label", rowKey: "js.settings.voice.openai_row", placeholder: "sk-…", prefix: "sk-", descKey: "js.settings.account.openai_api_description" },
    { id: "groq", av: "GQ", labelKey: "js.settings.voice.groq_label", rowKey: "js.settings.voice.groq_row", placeholder: "gsk_…", prefix: "gsk_", descKey: "js.settings.account.groq_description" }
  ];

  function parseOrderString(raw) {
    if (typeof raw !== "string") return [];
    var parts = raw.trim().split(/\s+/).filter(Boolean);
    var seen = Object.create(null);
    var out = [];
    for (var i = 0; i < parts.length; i++) {
      if (!seen[parts[i]]) {
        seen[parts[i]] = true;
        out.push(parts[i]);
      }
    }
    return out;
  }

  function hasGlobalOverride(entry) {
    if (!entry || !Array.isArray(entry.layers)) return false;
    for (var i = 0; i < entry.layers.length; i++) {
      if (entry.layers[i] && entry.layers[i].scope === "global" && entry.layers[i].present) return true;
    }
    return false;
  }

  function duckPercent(raw) {
    var text = String(raw == null ? "" : raw).trim();
    var n = Number(text);
    return text && Number.isInteger(n) ? Math.max(0, Math.min(100, n)) : 15;
  }

  function computeEffectiveVoiceConfig(entries) {
    var byKey = Object.create(null);
    (entries || []).forEach(function (e) { if (e && e.key) byKey[e.key] = e; });
    var orderEntry = byKey["dashboard.voice_backend_order"];
    var legacyEntry = byKey["dashboard.voice_backend"];
    var sharedEntry = byKey["dashboard.voice_openrouter_shared_key"];
    var str = function (k) { return byKey[k] ? String(byKey[k].value || "").trim() : ""; };
    var chunkEntry = byKey["dashboard.voice_silence_chunking"];
    var ms = parseInt(str("dashboard.voice_silence_threshold_ms"), 10);

    var storedOrder = parseOrderString(orderEntry ? String(orderEntry.value || "") : "");
    var legacyBackend = legacyEntry ? String(legacyEntry.value || "").trim() : "";
    var order = storedOrder.length ? storedOrder : (legacyBackend ? [legacyBackend] : ["native"]);

    var sharedExplicit = hasGlobalOverride(sharedEntry);
    var sharedVal = sharedEntry ? sharedEntry.value : undefined;
    var sharedNorm = sharedVal === true || sharedVal === false
      ? sharedVal
      : String(sharedVal == null ? "" : sharedVal).trim().toLowerCase();
    var sharedEffective = true;
    if (sharedExplicit) {
      if (sharedNorm === false || sharedNorm === "false") sharedEffective = false;
      else if (sharedNorm === true || sharedNorm === "true") sharedEffective = true;
    }

    return {
      order: order,
      storedOrder: storedOrder,
      legacyBackend: legacyBackend,
      sharedExplicit: sharedExplicit,
      sharedEffective: sharedEffective,
      openrouterModel: str("dashboard.voice_openrouter_model"),
      voiceModel: str("dashboard.voice_model"),
      pttDuckVolumePercent: duckPercent(byKey["dashboard.voice_ptt_duck_volume_percent"] && byKey["dashboard.voice_ptt_duck_volume_percent"].value),
      language: str("dashboard.voice_language"),
      silenceChunking: !(chunkEntry && (chunkEntry.value === false || String(chunkEntry.value || "").trim().toLowerCase() === "false")),
      silenceThresholdMs: ms > 0 ? Math.min(3000, Math.max(200, ms)) : 500
    };
  }

  function create(deps) {
    var el = deps.el;
    var button = deps.button;
    var append = deps.append;
    var request = deps.request;
    var accountRequest = deps.accountRequest;
    var hold = deps.hold;
    var message = deps.message;
    var password = deps.password;
    var field = deps.field;
    var errorText = deps.errorText;
    var getStatus = deps.getStatus;
    var getEndpoints = deps.getEndpoints;
    var onChange = deps.onChange || function () {};
    var onOpenLocal = deps.onOpenLocal || function () {};
    var onOpenAccount = typeof deps.onOpenAccount === "function" ? deps.onOpenAccount : null;
    var doc = deps.document || document;
    var win = deps.window || window;
    var t = function (key) {
      var out = typeof win.wsT === "function" ? win.wsT.apply(win, arguments) : key;
      for (var i = 1; i < arguments.length; i++) {
        out = String(out).replace(/%[sd]/, String(arguments[i]));
      }
      return out;
    };
    var btn = function (label, action, primary) {
      return button("btn" + (primary ? " pri" : ""), label, action);
    };

    var sectionEl = el("section", "vsec");
    sectionEl.dataset.voiceSection = "1";
    sectionEl.tabIndex = -1;
    var headingId = "voice-providers-title";
    var head = el("div", "vsec-head");
    var titleEl = el("h4", "", t("js.settings.voice.section_title"));
    titleEl.id = headingId;
    sectionEl.setAttribute("aria-labelledby", headingId);
    head.append(titleEl, el("p", "vsec-sub", t("js.settings.voice.section_subtitle")));

    var plWrap = el("div", "vpl-wrap");
    var plEl = el("div", "vpl");
    plEl.setAttribute("role", "list");
    plEl.setAttribute("aria-label", t("js.settings.voice.priority_aria"));
    plWrap.append(plEl);

    var hintEl = el("div", "vpl-hint");
    hintEl.append(
      el("span", "vpl-kbd", t("js.settings.voice.kbd_drag")),
      " " + t("js.settings.voice.hint_or") + " ",
      el("span", "vpl-kbd", "←"),
      el("span", "vpl-kbd", "→"),
      " " + t("js.settings.voice.hint_reorder")
    );
    var liveEl = el("div", "vsec-sr");
    liveEl.setAttribute("aria-live", "polite");
    var noticeEl = message("", "fail");
    noticeEl.hidden = true;
    var rowsEl = el("div", "vprows");

    var modalCtrl = null;
    var vmod = win.WsSettingsVoiceModel && typeof win.WsSettingsVoiceModel.create === "function"
      ? win.WsSettingsVoiceModel.create({
        el: el, request: request, t: t, errorText: errorText,
        onChange: function () { onChange(); },
        rerender: function () { if (modalCtrl) modalCtrl.renderOpenRouterModal(); }
      })
      : null;
    sectionEl.append(head, plWrap, hintEl, liveEl, noticeEl, rowsEl);
    if (vmod) sectionEl.append(vmod.languageEl);
    if (vmod && vmod.chunkingEl) sectionEl.append(vmod.chunkingEl);

    var duckRow = el("label", "vduck");
    var duckCopy = el("span", "vduck-copy");
    var duckDesc = el("span", "vsec-sub", t("js.settings.key.dashboard.voice_ptt_duck_volume_percent.description"));
    duckDesc.id = "voice-duck-description";
    duckCopy.append(el("span", "", t("js.settings.key.dashboard.voice_ptt_duck_volume_percent.label")), duckDesc);
    var duckInput = el("input", "vduck-input");
    duckInput.type = "number";
    duckInput.min = "0";
    duckInput.max = "100";
    duckInput.step = "1";
    duckInput.setAttribute("aria-describedby", duckDesc.id);
    duckInput.dataset.voiceDuck = "1";
    duckRow.append(duckCopy, duckInput, el("span", "vsec-sub", t("js.settings.unit.percent")));
    sectionEl.append(duckRow);
    duckInput.addEventListener("change", function () {
      var prev = state.voiceCfg.pttDuckVolumePercent;
      var next = duckPercent(duckInput.value);
      duckInput.value = String(next);
      duckInput.disabled = true;
      setNotice("");
      saveGlobalConfig("dashboard.voice_ptt_duck_volume_percent", next).then(function () {
        state.voiceCfg.pttDuckVolumePercent = next;
        onChange();
      }, function (err) {
        duckInput.value = String(prev);
        setNotice(errorText(err && err.code));
      }).finally(function () { duckInput.disabled = false; });
    });

    var state = {
      voiceCfg: {
        order: ["native"],
        storedOrder: [],
        legacyBackend: "",
        sharedExplicit: false,
        sharedEffective: true,
        openrouterModel: "",
        voiceModel: "",
        pttDuckVolumePercent: 15,
        language: "",
        silenceChunking: true,
        silenceThresholdMs: 500
      },
      nativeStatus: readNativeStatus(),
      modal: { open: false, shared: true, sharedTouched: false, key: "", saving: false, error: "", scrim: null, dlg: null }
    };
    var nativeUnsub = null;
    var dragId = null;
    var dropIdx = -1;
    var pendingFocusId = null;
    var savingOrder = false;
    var keyState = Object.create(null); // id -> { busy, error, form }

    function readNativeStatus() {
      var n = win.WsVoiceNative;
      if (n && typeof n.getStatus === "function") return n.getStatus();
      return { desktop: false, available: false, on_device: false, locale: "", reason: "desktop_only", ready: false };
    }

    function voiceKeyInfo(id) {
      var st = getStatus();
      var list = st && Array.isArray(st.voice_keys) ? st.voice_keys : [];
      for (var i = 0; i < list.length; i++) {
        if (list[i] && list[i].provider === id) return list[i];
      }
      return null;
    }

    function topOpenRouterInfo() {
      var st = getStatus();
      return (st && st.openrouter) || null;
    }

    function localEndpointNames() {
      var eps = getEndpoints();
      if (!eps || typeof eps !== "object") return [];
      return Object.keys(eps).sort();
    }

    function providerMeta(id) {
      for (var i = 0; i < DEFAULT_PROVIDER_ROWS.length; i++) {
        if (DEFAULT_PROVIDER_ROWS[i].id === id) {
          var s = DEFAULT_PROVIDER_ROWS[i];
          return { id: s.id, av: s.av, label: t(s.labelKey), row: t(s.rowKey), spec: s };
        }
      }
      if (id.indexOf("local/") === 0) {
        var name = id.slice(6);
        return { id: id, av: "LO", label: name || t("js.settings.voice.local_label"), row: t("js.settings.voice.local_row") + " (" + name + ")", spec: null };
      }
      return { id: id, av: id.slice(0, 2).toUpperCase(), label: id, row: id, spec: null };
    }

    function nativeReasonCopy(reason) {
      if (!state.nativeStatus.desktop || reason === "desktop_only") {
        return {
          seg: t("js.settings.voice.desktop_only"),
          pill: t("js.settings.voice.desktop_only"),
          tone: "off",
          hint: t("js.settings.voice.native_desktop_only_hint")
        };
      }
      if (reason === "permission_denied") {
        return {
          seg: t("js.settings.voice.native_permission_short"),
          pill: t("js.settings.voice.native_permission_pill"),
          tone: "warn",
          hint: t("js.settings.voice.native_permission_hint")
        };
      }
      if (reason === "privacy_disabled") {
        return {
          seg: t("js.settings.voice.native_privacy_short"),
          pill: t("js.settings.voice.native_privacy_pill"),
          tone: "warn",
          hint: t("js.settings.voice.native_privacy_hint")
        };
      }
      if (reason === "language_unavailable" || reason === "offline_pack_missing") {
        return {
          seg: t("js.settings.voice.native_lang_short"),
          pill: t("js.settings.voice.native_lang_pill"),
          tone: "warn",
          hint: t("js.settings.voice.native_lang_hint")
        };
      }
      return {
        seg: t("js.settings.voice.unavailable"),
        pill: t("js.settings.voice.unavailable"),
        tone: "warn",
        hint: reason ? t("js.settings.voice.native_unavailable_reason", reason) : t("js.settings.voice.native_unavailable_hint")
      };
    }

    function evalProvider(id) {
      if (id === "native") {
        var avail = !!(state.nativeStatus.desktop && state.nativeStatus.available);
        return {
          configured: true,
          available: avail,
          desktop: !!state.nativeStatus.desktop,
          reason: state.nativeStatus.reason || (state.nativeStatus.desktop ? "" : "desktop_only")
        };
      }
      if (id === "openrouter") {
        var top = topOpenRouterInfo();
        var topConfigured = !!(top && top.configured);
        var shared = !!(state.voiceCfg.sharedEffective && topConfigured);
        var ded = voiceKeyInfo("openrouter_voice");
        var dedConfigured = !!(ded && ded.configured);
        var mode = dedConfigured ? "dedicated" : (shared ? "shared" : "none");
        return {
          configured: mode !== "none",
          available: mode !== "none",
          mode: mode,
          sharedFlag: !!state.voiceCfg.sharedEffective,
          topConfigured: topConfigured,
          topMasked: (top && top.masked) || "",
          masked: (ded && ded.masked) || ""
        };
      }
      if (id.indexOf("local/") === 0) {
        var name = id.slice(6);
        var eps = getEndpoints();
        var exists = !!(eps && Object.prototype.hasOwnProperty.call(eps, name));
        return { configured: exists, available: exists };
      }
      var k = voiceKeyInfo(id);
      return { configured: !!(k && k.configured), available: !!(k && k.configured), masked: (k && k.masked) || "" };
    }

    function buildChain() {
      var list = [];
      var activeId = null;
      var order = state.voiceCfg.order.length ? state.voiceCfg.order : ["native"];
      for (var i = 0; i < order.length; i++) {
        var id = order[i];
        var ev = evalProvider(id);
        if (!ev.configured && id !== "native") continue;
        var st = ev.available ? (activeId ? "standby" : "active") : "unavailable";
        if (st === "active") activeId = id;
        list.push({ id: id, state: st, ev: ev });
      }
      return { chain: list, activeId: activeId };
    }

    function setNotice(text) {
      noticeEl.textContent = text || "";
      noticeEl.hidden = !text;
    }

    function saveGlobalConfig(key, value) {
      return request("/api/config/set", {
        scope: "global",
        key: key,
        selectors: {},
        value: value
      });
    }

    function persistOrder(nextOrder, announceText) {
      if (savingOrder) return Promise.resolve();
      savingOrder = true;
      setNotice("");
      var clean = [];
      var seen = Object.create(null);
      for (var i = 0; i < nextOrder.length; i++) {
        var id = String(nextOrder[i] || "").trim();
        if (id && !seen[id]) {
          seen[id] = true;
          clean.push(id);
        }
      }
      if (!clean.length) clean = ["native"];
      var prevOrder = state.voiceCfg.order.slice();
      state.voiceCfg.order = clean;
      state.voiceCfg.storedOrder = clean.slice();
      render();
      return saveGlobalConfig("dashboard.voice_backend_order", clean.join(" ")).then(function () {
        if (announceText) liveEl.textContent = announceText;
        onChange();
      }, function (err) {
        state.voiceCfg.order = prevOrder;
        setNotice(errorText(err && err.code));
        render();
      }).finally(function () {
        savingOrder = false;
      });
    }

    function ensureInOrder(id) {
      if (!id) return Promise.resolve();
      if (state.voiceCfg.order.indexOf(id) >= 0 && state.voiceCfg.storedOrder.length > 0) return Promise.resolve();
      var next = state.voiceCfg.order.slice();
      if (next.indexOf(id) < 0) next.push(id);
      return persistOrder(next);
    }

    function moveInChain(id, toIndex) {
      var built = buildChain();
      var shown = built.chain.map(function (c) { return c.id; });
      var from = shown.indexOf(id);
      if (from < 0) return;
      var to = Math.max(0, Math.min(shown.length - 1, toIndex));
      if (to === from) return;
      shown.splice(from, 1);
      shown.splice(to, 0, id);
      var k = 0;
      var next = state.voiceCfg.order.map(function (oid) {
        return shown.indexOf(oid) >= 0 ? shown[k++] : oid;
      });
      for (var j = k; j < shown.length; j++) {
        if (next.indexOf(shown[j]) < 0) next.push(shown[j]);
      }
      pendingFocusId = id;
      var meta = providerMeta(id);
      persistOrder(next, t("js.settings.voice.moved_announce", meta.label, String(to + 1)));
    }
    function renderPowerline() {
      plEl.replaceChildren();
      var built = buildChain();
      var chain = built.chain;
      if (!chain.length) {
        plEl.append(el("div", "vpl-empty", t("js.settings.voice.chain_empty")));
        return;
      }
      chain.forEach(function (item, idx) {
        var meta = providerMeta(item.id);
        var info = item.state === "active"
          ? t("js.settings.voice.state_active")
          : item.state === "standby"
            ? t("js.settings.voice.state_standby")
            : (item.id === "native" ? nativeReasonCopy(item.ev.reason).seg : t("js.settings.voice.unavailable"));
        var seg = el("div", "vpl-seg is-" + item.state);
        seg.setAttribute("role", "listitem");
        seg.tabIndex = 0;
        seg.draggable = true;
        seg.dataset.voiceId = item.id;
        seg.setAttribute("aria-label", t("js.settings.voice.segment_aria", String(idx + 1), meta.label, info));
        var sn = el("div", "vpl-sn");
        sn.append(el("span", "vpl-num", String(idx + 1)), el("span", "vpl-nm", meta.label));
        var si = el("div", "vpl-si", info);
        var mv = el("span", "vpl-mv");
        var leftBtn = button("", "‹", function (e) {
          if (e && e.stopPropagation) e.stopPropagation();
          moveInChain(item.id, idx - 1);
        });
        leftBtn.setAttribute("aria-label", t("js.settings.voice.move_left"));
        leftBtn.title = t("js.settings.voice.move_left");
        leftBtn.disabled = idx === 0;
        var rightBtn = button("", "›", function (e) {
          if (e && e.stopPropagation) e.stopPropagation();
          moveInChain(item.id, idx + 1);
        });
        rightBtn.setAttribute("aria-label", t("js.settings.voice.move_right"));
        rightBtn.title = t("js.settings.voice.move_right");
        rightBtn.disabled = idx === chain.length - 1;
        mv.append(leftBtn, rightBtn);
        seg.append(sn, si, mv);
        plEl.append(seg);
      });
      var dropbar = el("div", "vpl-dropbar");
      dropbar.dataset.voiceDropbar = "1";
      plEl.append(dropbar);
      if (pendingFocusId) {
        var target = plEl.querySelector('[data-voice-id="' + pendingFocusId + '"]');
        if (target && typeof target.focus === "function") target.focus();
        pendingFocusId = null;
      }
    }
    function bindPowerlineEvents() {
      function segments() {
        return Array.prototype.slice.call(plEl.querySelectorAll(".vpl-seg"));
      }
      function indexAt(clientX) {
        var segs = segments();
        for (var i = 0; i < segs.length; i++) {
          var r = segs[i].getBoundingClientRect();
          if (clientX < r.left + r.width / 2) return i;
        }
        return segs.length;
      }
      function showDropbar(i) {
        var bar = plEl.querySelector("[data-voice-dropbar]");
        var segs = segments();
        if (!bar || !segs.length) return;
        var plr = plEl.getBoundingClientRect();
        var x = i >= segs.length
          ? segs[segs.length - 1].getBoundingClientRect().right - plr.left - 6
          : segs[i].getBoundingClientRect().left - plr.left + (i === 0 ? 2 : 8);
        bar.style.left = x + "px";
        bar.style.display = "block";
      }
      function hideDropbar() {
        var bar = plEl.querySelector("[data-voice-dropbar]");
        if (bar) bar.style.display = "none";
      }
      plEl.addEventListener("dragstart", function (e) {
        var seg = e.target && e.target.closest ? e.target.closest(".vpl-seg") : null;
        if (!seg) return;
        dragId = seg.dataset.voiceId;
        seg.classList.add("is-drag");
        if (e.dataTransfer) {
          e.dataTransfer.effectAllowed = "move";
          try { e.dataTransfer.setData("text/plain", dragId); } catch (_) {}
        }
      });
      plEl.addEventListener("dragover", function (e) {
        if (!dragId) return;
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
        dropIdx = indexAt(e.clientX || 0);
        showDropbar(dropIdx);
      });
      plEl.addEventListener("dragleave", function (e) {
        if (!plEl.contains(e.relatedTarget)) hideDropbar();
      });
      plEl.addEventListener("drop", function (e) {
        if (!dragId) return;
        e.preventDefault();
        var built = buildChain();
        var shown = built.chain.map(function (c) { return c.id; });
        var from = shown.indexOf(dragId);
        var to = dropIdx > from ? dropIdx - 1 : dropIdx;
        var id = dragId;
        dragId = null;
        dropIdx = -1;
        hideDropbar();
        if (from >= 0 && to !== from) moveInChain(id, to);
        else renderPowerline();
      });
      plEl.addEventListener("dragend", function () {
        dragId = null;
        dropIdx = -1;
        hideDropbar();
        segments().forEach(function (s) { s.classList.remove("is-drag"); });
      });
      plEl.addEventListener("keydown", function (e) {
        var seg = e.target && e.target.closest ? e.target.closest(".vpl-seg") : null;
        if (!seg || e.target !== seg) return;
        var built = buildChain();
        var shown = built.chain.map(function (c) { return c.id; });
        var idx = shown.indexOf(seg.dataset.voiceId);
        if (idx < 0) return;
        if (e.key === "ArrowLeft") {
          e.preventDefault();
          moveInChain(seg.dataset.voiceId, idx - 1);
        } else if (e.key === "ArrowRight") {
          e.preventDefault();
          moveInChain(seg.dataset.voiceId, idx + 1);
        }
      });
    }
    function makePill(text, tone) {
      return el("span", "vprow-pill " + (tone || "off"), text);
    }
    function closeKeyForm(id) {
      var st = keyState[id];
      if (!st || !st.form) return;
      st.form.input.value = "";
      st.form.form.remove();
      st.form = null;
    }
    function showKeyForm(spec, row) {
      var st = keyState[spec.id] || (keyState[spec.id] = { busy: false, error: "", form: null });
      if (st.form || st.busy) return;
      st.error = "";
      var input = password("account-voice-" + spec.id, spec.placeholder);
      input.required = true;
      var hint = message("");
      var form = el("form", "account-drawer account-voice-form vprow-drawer");
      form.autocomplete = "off";
      var save = btn(t("js.settings.save"), null, true);
      save.type = "submit";
      var cancel = btn(t("js.settings.account.cancel"), function () {
        closeKeyForm(spec.id);
        modalCtrl.renderRows();
      });
      var error = message("", "fail");
      error.hidden = true;
      var configured = !!(voiceKeyInfo(spec.id) && voiceKeyInfo(spec.id).configured);
      form.append(
        append(el("div", "account-form"),
          field(t(configured ? "js.settings.account.replace_voice_key" : "js.settings.account.voice_key_label", t(spec.rowKey)), input, hint),
          append(el("div", "account-actions"), save, cancel)),
        error
      );
      var editor = { form: form, input: input, save: save, cancel: cancel, hint: hint, error: error };
      function syncHint() {
        error.hidden = true;
        var unusual = input.value.length > 0 && spec.prefix && input.value.indexOf(spec.prefix) !== 0;
        hint.textContent = unusual ? t("js.settings.account.voice_prefix_warning", spec.prefix) : t("js.settings.account.voice_key_help");
        hint.classList.toggle("warn", !!unusual);
        input.removeAttribute("aria-invalid");
      }
      input.addEventListener("input", syncHint);
      form.addEventListener("submit", function (event) {
        event.preventDefault();
        if (input.value && !st.busy) changeVoiceKey(spec, "set", editor);
      });
      syncHint();
      st.form = editor;
      row.append(form);
      input.focus();
    }
    function updateStatusVoiceKey(providerId, statusObj) {
      var st = getStatus();
      if (!st) return;
      var list = Array.isArray(st.voice_keys) ? st.voice_keys.slice() : [];
      var idx = list.findIndex(function (item) { return item && item.provider === providerId; });
      if (idx >= 0) list[idx] = statusObj;
      else list.push(statusObj);
      st.voice_keys = list;
    }
    function changeVoiceKey(spec, op, editor) {
      var st = keyState[spec.id] || (keyState[spec.id] = { busy: false, error: "", form: null });
      if (st.busy) return Promise.resolve();
      st.busy = true;
      st.error = "";
      if (editor) {
        editor.input.disabled = editor.save.disabled = editor.cancel.disabled = true;
        editor.save.textContent = t("js.settings.saving");
        editor.error.hidden = true;
      }
      modalCtrl.renderRows();
      var body = { op: op, provider: spec.id };
      if (editor) body.key = editor.input.value;
      var req = accountRequest("key", body);
      delete body.key;
      return req.then(function (result) {
        if (editor && st.form === editor) closeKeyForm(spec.id);
        if (result && result.status) updateStatusVoiceKey(spec.id, result.status);
        var followup = op === "set" ? ensureInOrder(spec.id) : Promise.resolve();
        return followup.then(function () {
          render();
          onChange();
        });
      }, function (err) {
        st.error = errorText(err && err.code);
        if (editor && st.form === editor) {
          editor.error.hidden = false;
          editor.error.textContent = st.error;
          if (err && err.code === "invalid_key") editor.input.setAttribute("aria-invalid", "true");
        }
      }).finally(function () {
        st.busy = false;
        if (editor && st.form === editor) {
          editor.input.disabled = editor.save.disabled = editor.cancel.disabled = false;
          editor.save.textContent = t("js.settings.save");
        }
        render();
      });
    }
    modalCtrl = win.WsSettingsVoiceModal.create({
      DEFAULT_PROVIDER_ROWS: DEFAULT_PROVIDER_ROWS,
      el: el,
      button: button,
      btn: btn,
      hold: hold,
      message: message,
      t: t,
      doc: doc,
      errorText: errorText,
      accountRequest: accountRequest,
      onChange: onChange,
      onOpenLocal: onOpenLocal,
      onOpenAccount: onOpenAccount,
      rowsEl: rowsEl,
      vmod: vmod,
      keyState: keyState,
      state: state,
      evalProvider: evalProvider,
      nativeReasonCopy: nativeReasonCopy,
      localEndpointNames: localEndpointNames,
      makePill: makePill,
      showKeyForm: showKeyForm,
      changeVoiceKey: changeVoiceKey,
      saveGlobalConfig: saveGlobalConfig,
      updateStatusVoiceKey: updateStatusVoiceKey,
      ensureInOrder: ensureInOrder,
      render: render
    });

    function render() {
      if (!duckInput.disabled) duckInput.value = String(state.voiceCfg.pttDuckVolumePercent);
      renderPowerline();
      modalCtrl.renderRows();
      if (state.modal.open) modalCtrl.renderOpenRouterModal();
    }

    function applyConfigSnapshot(config) {
      if (!config || !Array.isArray(config.entries)) return;
      state.voiceCfg = computeEffectiveVoiceConfig(config.entries);
      if (vmod) vmod.setConfig(state.voiceCfg);
      render();
    }

    function refreshConfig() {
      return request("/api/config/snapshot?scope=global").then(function (cfg) {
        applyConfigSnapshot(cfg);
      }, function () {});
    }

    function onDocKeyDown(e) {
      if (e && e.key === "Escape" && state.modal.open && !state.modal.saving) {
        modalCtrl.closeOpenRouterModal();
      }
    }

    function onNativeStatus(snap) {
      state.nativeStatus = snap || readNativeStatus();
      render();
    }

    bindPowerlineEvents();
    if (doc && doc.addEventListener) doc.addEventListener("keydown", onDocKeyDown);
    if (win.WsVoiceNative && typeof win.WsVoiceNative.subscribe === "function") {
      nativeUnsub = win.WsVoiceNative.subscribe(onNativeStatus);
    }
    render();

    return {
      element: sectionEl,
      render: render,
      applyConfigSnapshot: applyConfigSnapshot,
      refreshConfig: refreshConfig,
      isSharedOpenRouterKey: function () {
        return evalProvider("openrouter").mode === "shared";
      },
      closeEditors: function () {
        modalCtrl.closeOpenRouterModal();
        Object.keys(keyState).forEach(closeKeyForm);
        render();
      },
      focus: function (provider) {
        if (provider === "voice") {
          sectionEl.classList.remove("vsec-focus");
          sectionEl.classList.add("vsec-focus");
          if (typeof sectionEl.focus === "function") sectionEl.focus({ preventScroll: true });
          if (typeof sectionEl.scrollIntoView === "function") sectionEl.scrollIntoView({ block: "nearest" });
          return true;
        }
        var targetId = provider === "openrouter_voice" ? "openrouter" : provider;
        var row = rowsEl.querySelector('[data-voice-provider="' + targetId + '"]');
        if (row) {
          if (typeof row.focus === "function") row.focus({ preventScroll: true });
          if (typeof row.scrollIntoView === "function") row.scrollIntoView({ block: "nearest" });
          return true;
        }
        return false;
      },
      destroy: function () {
        modalCtrl.closeOpenRouterModal();
        if (nativeUnsub) { nativeUnsub(); nativeUnsub = null; }
        if (doc && doc.removeEventListener) doc.removeEventListener("keydown", onDocKeyDown);
      }
    };
  }

  window.WsSettingsVoice = {
    create: create,
    parseOrderString: parseOrderString,
    computeEffectiveVoiceConfig: computeEffectiveVoiceConfig
  };
})();
