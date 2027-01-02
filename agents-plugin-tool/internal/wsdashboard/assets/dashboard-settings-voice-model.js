/* Voice settings helpers: the OpenRouter transcription model picker shown in the
 * OpenRouter (Voice) modal, and the Language hint and silence-chunking rows of the
 * Voice section. Loaded before dashboard-settings-voice.js, which treats this
 * module as optional. */
(function () {
  "use strict";

  var MODEL_KEY = "dashboard.voice_openrouter_model";
  var LEGACY_MODEL_KEY = "dashboard.voice_model";
  var LANG_KEY = "dashboard.voice_language";
  var CHUNK_KEY = "dashboard.voice_silence_chunking";
  var THRESHOLD_KEY = "dashboard.voice_silence_threshold_ms";
  var THRESHOLD_MIN = 200;
  var THRESHOLD_MAX = 3000;
  var THRESHOLD_DEFAULT = 500;
  var DEFAULT_MODEL = "openai/gpt-4o-transcribe";
  var MODEL_RE = /^[a-zA-Z0-9][a-zA-Z0-9._:\/-]{0,127}$/;
  var LANG_CODE = "[a-zA-Z]{2,3}(?:-[a-zA-Z0-9]{2,8})*";
  var LANG_RE = new RegExp("^" + LANG_CODE + "(?:," + LANG_CODE + "){0,7}$");
  // Endonyms keep the option text readable in every dashboard language.
  var LANGS = [["ko", "한국어"], ["en", "English"], ["ja", "日本語"], ["zh", "中文"],
    ["es", "Español"], ["fr", "Français"], ["de", "Deutsch"], ["it", "Italiano"],
    ["pt", "Português"], ["ru", "Русский"]];
  // Used only when the daemon's catalog route is unreachable (older daemon).
  var OFFLINE_MODELS = [
    { id: DEFAULT_MODEL }, { id: "elevenlabs/scribe-v2", diarize: true }, { id: "deepgram/nova-3", diarize: true },
    { id: "openai/gpt-4o-transcribe-diarize", diarize: true }, { id: "openai/whisper-large-v3-turbo" },
    { id: "openai/whisper-large-v3" }, { id: "openai/whisper-1" }
  ].map(function (m) { return { id: m.id, name: "", pricing: "", diarize: !!m.diarize, recommended: true }; });

  function langIsPreset(code) {
    return LANGS.some(function (l) { return l[0] === code; }) || String(code || "").trim().toLowerCase() === "auto";
  }

  function create(deps) {
    var el = deps.el;
    var request = deps.request;
    var t = deps.t;
    var errorText = deps.errorText;
    var onChange = deps.onChange || function () {};
    var rerender = deps.rerender || function () {};

    var cfg = { model: "", legacyModel: "", language: "", silenceChunking: true, silenceThresholdMs: THRESHOLD_DEFAULT };
    var cat = { state: "idle", source: "", defaultModel: DEFAULT_MODEL, models: [] };
    var draft = { model: "", start: "" };
    var lang = { busy: false, customOpen: false, error: "" };
    var chunk = { busy: false, error: "", draft: null };
    var modelRows = [];
    var customInput = null;

    function persist(key, value) {
      var body = { scope: "global", key: key, selectors: {} };
      if (value) {
        body.value = value;
        return request("/api/config/set", body);
      }
      return request("/api/config/reset", body);
    }

    // --- Language hint row ---
    var languageEl = el("div", "vlang");
    languageEl.dataset.voiceLanguage = "1";

    function renderLanguage() {
      languageEl.replaceChildren();
      var preset = !cfg.language || langIsPreset(cfg.language);
      var auto = String(cfg.language || "").trim().toLowerCase() === "auto";
      var custom = lang.customOpen || !preset;
      var head = el("div", "vlang-text");
      head.append(el("b", "", t("js.settings.voice.lang_label")), el("span", "", t("js.settings.voice.lang_help")));
      var sel = el("select", "vlang-sel");
      sel.id = "voice-language-select";
      sel.setAttribute("aria-label", t("js.settings.voice.lang_label"));
      sel.disabled = lang.busy;
      var opts = [["", t("js.settings.voice.lang_smart_default")], ["auto", t("js.settings.voice.lang_auto")]]
        .concat(LANGS.map(function (l) { return [l[0], l[1] + " (" + l[0] + ")"]; }))
        .concat([["__custom", t("js.settings.voice.lang_custom")]]);
      opts.forEach(function (o) {
        var opt = el("option", "", o[1]);
        opt.value = o[0];
        sel.append(opt);
      });
      sel.value = custom ? "__custom" : (auto ? "auto" : cfg.language);
      sel.addEventListener("change", function () {
        if (sel.value === "__custom") {
          lang.customOpen = true;
          renderLanguage();
          var input = languageEl.querySelector(".vlang-in");
          if (input && input.focus) input.focus();
          return;
        }
        lang.customOpen = false;
        saveLanguage(sel.value);
      });
      var controls = el("div", "vlang-ctl");
      controls.append(sel);
      var customLang = null;
      if (custom) {
        customLang = el("input", "vmodal-fin vlang-in");
        customLang.type = "text";
        customLang.autocomplete = "off";
        customLang.spellcheck = false;
        customLang.disabled = lang.busy;
        customLang.placeholder = t("js.settings.voice.lang_custom_placeholder");
        customLang.setAttribute("aria-label", t("js.settings.voice.lang_custom"));
        customLang.value = preset ? "" : cfg.language;
        customLang.addEventListener("change", function () {
          saveLanguage(customLang.value.replace(/\s+/g, ""));
        });
        controls.append(customLang);
      }
      languageEl.append(head, controls);
      if (lang.error) {
        var err = el("p", "vmodal-err vlang-err", lang.error);
        err.setAttribute("role", "alert");
        languageEl.append(err);
      }
    }

    function saveLanguage(value) {
      if (lang.busy) return;
      value = String(value == null ? "" : value).trim();
      if (value && !/^auto$/i.test(value) && !LANG_RE.test(value)) {
        lang.error = t("js.settings.voice.lang_invalid");
        renderLanguage();
        return;
      }
      lang.busy = true;
      lang.error = "";
      renderLanguage();
      persist(LANG_KEY, value).then(function () {
        cfg.language = value;
        lang.customOpen = false;
        onChange();
      }, function (err) {
        lang.error = errorText(err && err.code);
      }).finally(function () {
        lang.busy = false;
        renderLanguage();
      });
    }

    // --- Silence-chunking row ---
    var chunkingEl = el("div", "vchunk");
    chunkingEl.dataset.voiceChunking = "1";

    function chunkText(labelKey, descKey) {
      var head = el("div", "vlang-text");
      head.append(el("b", "", t(labelKey)), el("span", "", t(descKey)));
      return head;
    }

    function renderChunking() {
      chunkingEl.replaceChildren();
      var on = cfg.silenceChunking;
      var sw = el("button", "vsw");
      sw.type = "button";
      sw.dataset.voiceSilenceChunking = "1";
      sw.setAttribute("role", "switch");
      sw.setAttribute("aria-checked", String(on));
      sw.setAttribute("aria-label", t("js.settings.key.dashboard.voice_silence_chunking.label"));
      sw.disabled = chunk.busy;
      sw.addEventListener("click", function () { saveChunking(!cfg.silenceChunking); });

      var thHead = chunkText("js.settings.key.dashboard.voice_silence_threshold_ms.label", "js.settings.key.dashboard.voice_silence_threshold_ms.description");
      thHead.classList.toggle("off", !on);
      var input = el("input", "vmodal-fin vchunk-in");
      input.type = "number";
      input.setAttribute("min", String(THRESHOLD_MIN));
      input.setAttribute("max", String(THRESHOLD_MAX));
      input.setAttribute("step", "50");
      input.dataset.voiceSilenceThreshold = "1";
      input.setAttribute("aria-label", t("js.settings.key.dashboard.voice_silence_threshold_ms.label"));
      input.disabled = chunk.busy || !on;
      input.value = chunk.error && chunk.draft !== null ? chunk.draft : String(cfg.silenceThresholdMs);
      input.addEventListener("change", function () { saveThreshold(input.value); });
      var ctl = el("div", "vlang-ctl");
      ctl.append(input, el("span", "vchunk-unit", t("js.settings.unit.ms")));

      chunkingEl.append(chunkText("js.settings.key.dashboard.voice_silence_chunking.label", "js.settings.key.dashboard.voice_silence_chunking.description"), sw, thHead, ctl);
      if (chunk.error) {
        var err = el("p", "vmodal-err vlang-err vchunk-err", chunk.error);
        err.setAttribute("role", "alert");
        chunkingEl.append(err);
      }
    }

    function persistChunking(key, value) {
      chunk.busy = true;
      chunk.error = "";
      chunk.draft = null;
      renderChunking();
      // Always a set, never a reset: an explicit false must be stored because a
      // reset would restore the default (on).
      return request("/api/config/set", { scope: "global", key: key, value: value, selectors: {} }).then(function () {
        if (key === CHUNK_KEY) cfg.silenceChunking = value; else cfg.silenceThresholdMs = value;
        onChange();
      }, function (err) {
        chunk.error = errorText(err && err.code);
      }).finally(function () {
        chunk.busy = false;
        renderChunking();
      });
    }

    function saveChunking(next) {
      if (!chunk.busy) persistChunking(CHUNK_KEY, !!next);
    }

    function saveThreshold(raw) {
      if (chunk.busy) return;
      var text = String(raw == null ? "" : raw).trim();
      var ms = /^\d+$/.test(text) ? Number(text) : NaN;
      if (!(ms >= THRESHOLD_MIN && ms <= THRESHOLD_MAX)) {
        chunk.error = t("js.settings.voice.threshold_invalid");
        chunk.draft = text;
        renderChunking();
        return;
      }
      if (ms === cfg.silenceThresholdMs) {
        chunk.error = "";
        chunk.draft = null;
        renderChunking();
        return;
      }
      persistChunking(THRESHOLD_KEY, ms);
    }

    // --- OpenRouter model picker ---
    function loadCatalog() {
      if (cat.state === "loading") return;
      cat.state = "loading";
      rerender();
      request("/api/voice/openrouter/models").then(function (data) {
        if (!data || !Array.isArray(data.models) || !data.models.length) throw new Error("shape");
        cat = {
          state: "ready",
          source: data.source === "live" ? "live" : "fallback",
          defaultModel: typeof data.default_model === "string" && data.default_model ? data.default_model : DEFAULT_MODEL,
          models: data.models.filter(function (m) { return m && typeof m.id === "string" && m.id; })
        };
      }, function () {
        cat = { state: "ready", source: "fallback", defaultModel: DEFAULT_MODEL, models: OFFLINE_MODELS };
      }).then(rerender, rerender);
    }

    function catalogModels() {
      return cat.models.length ? cat.models : OFFLINE_MODELS;
    }

    function isCustom() {
      return !!draft.model && !catalogModels().some(function (m) { return m.id === draft.model; });
    }

    function syncModelRows() {
      modelRows.forEach(function (r) {
        var on = r.id === draft.model;
        r.node.setAttribute("aria-checked", String(on));
        r.node.classList.toggle("on", on);
      });
      if (customInput) customInput.classList.toggle("on", isCustom());
    }

    function modelRow(id, model, busy) {
      var node = el("button", "vmodel-row");
      node.type = "button";
      node.setAttribute("role", "radio");
      node.dataset.voiceModel = id;
      node.disabled = !!busy;
      var main = el("span", "vmodel-main");
      if (!id) {
        main.append(el("span", "vmodel-id", t("js.settings.voice.or_model_default", cat.defaultModel)));
      } else {
        main.append(el("span", "vmodel-id", id));
        if (model && model.name && model.name !== id) main.append(el("span", "vmodel-name", model.name));
      }
      node.append(main);
      if (model && model.diarize) {
        var badge = el("span", "vmodel-badge", t("js.settings.voice.or_model_diarize"));
        badge.title = t("js.settings.voice.or_model_diarize_tip");
        node.append(badge);
      }
      if (model && model.pricing) node.append(el("span", "vmodel-price", model.pricing));
      node.addEventListener("click", function () {
        draft.model = id;
        if (customInput) customInput.value = "";
        syncModelRows();
      });
      modelRows.push({ id: id, node: node });
      return node;
    }

    function renderModal(dlg, busy) {
      modelRows = [];
      var wrap = el("div", "vmodel");
      wrap.dataset.voiceModelPicker = "1";
      var lbl = el("div", "vmodal-flbl", t("js.settings.voice.or_model_label"));
      var list = el("div", "vmodel-list");
      list.setAttribute("role", "radiogroup");
      list.setAttribute("aria-label", t("js.settings.voice.or_model_label"));
      list.append(modelRow("", null, busy));
      var models = catalogModels();
      var rec = models.filter(function (m) { return m.recommended; });
      var more = models.filter(function (m) { return !m.recommended; });
      if (rec.length) list.append(el("div", "vmodel-group", t("js.settings.voice.or_model_recommended")));
      rec.forEach(function (m) { list.append(modelRow(m.id, m, busy)); });
      if (more.length) list.append(el("div", "vmodel-group", t("js.settings.voice.or_model_more")));
      more.forEach(function (m) { list.append(modelRow(m.id, m, busy)); });

      customInput = el("input", "vmodal-fin vmodel-custom");
      customInput.type = "text";
      customInput.autocomplete = "off";
      customInput.spellcheck = false;
      customInput.disabled = !!busy;
      customInput.dataset.voiceModelCustom = "1";
      customInput.placeholder = t("js.settings.voice.or_model_custom_placeholder");
      customInput.setAttribute("aria-label", t("js.settings.voice.or_model_custom_label"));
      customInput.value = isCustom() ? draft.model : "";
      customInput.addEventListener("input", function () {
        draft.model = customInput.value.trim();
        syncModelRows();
      });
      var source = cat.state === "loading" || cat.state === "idle"
        ? t("js.settings.voice.or_model_loading")
        : t(cat.source === "live" ? "js.settings.voice.or_model_source_live" : "js.settings.voice.or_model_source_fallback");
      wrap.append(lbl, list, el("div", "vmodel-clbl", t("js.settings.voice.or_model_custom_label")), customInput,
        el("p", "vmodal-note", source));
      dlg.append(wrap);
      syncModelRows();
    }

    renderLanguage();
    renderChunking();

    return {
      languageEl: languageEl,
      chunkingEl: chunkingEl,
      setConfig: function (c) {
        cfg.model = (c && c.openrouterModel) || "";
        cfg.legacyModel = c && c.legacyBackend === "openrouter" ? (c.voiceModel || "") : "";
        cfg.language = (c && c.language) || "";
        cfg.silenceChunking = !(c && c.silenceChunking === false);
        cfg.silenceThresholdMs = c && typeof c.silenceThresholdMs === "number" ? c.silenceThresholdMs : THRESHOLD_DEFAULT;
        if (!lang.busy) renderLanguage();
        if (!chunk.busy) renderChunking();
      },
      effectiveModel: function () {
        return cfg.model || cfg.legacyModel || cat.defaultModel;
      },
      beginModal: function () {
        // Start from the model that is actually in effect, so a stale legacy
        // dashboard.voice_model is shown (as a custom ID) instead of "Default".
        draft.start = draft.model = cfg.model || cfg.legacyModel;
        loadCatalog();
      },
      renderModal: renderModal,
      validate: function () {
        if (draft.model === draft.start) return "";
        return draft.model && !MODEL_RE.test(draft.model) ? t("js.settings.voice.or_model_invalid") : "";
      },
      commit: function () {
        if (draft.model === draft.start) return Promise.resolve();
        var next = draft.model;
        var done = persist(MODEL_KEY, next).then(function () { cfg.model = next; });
        // Default must really mean the built-in default: a legacy voice_model
        // that OpenRouter still honors would otherwise win silently.
        if (!next && cfg.legacyModel) {
          done = done.then(function () { return persist(LEGACY_MODEL_KEY, ""); })
            .then(function () { cfg.legacyModel = ""; });
        }
        return done;
      }
    };
  }

  window.WsSettingsVoiceModel = { create: create, defaultModel: DEFAULT_MODEL };
})();
