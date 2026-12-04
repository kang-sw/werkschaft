/* Companion Messenger theme preset gallery and live interactive preview for
 * the Appearance settings section. Loaded before dashboard-settings-appearance.js. */
(function () {
  "use strict";

  var SVG_NS = "http://www.w3.org/2000/svg";
  var CONFIG_KEY = "dashboard.companion_messenger_theme";
  var PRESET_ORDER = ["default", "butter", "skyline", "channel", "mint", "forest"];

  // Literal i18n keys per preset so wsi18n static sweeps see every key.
  var PRESETS = {
    default: {
      id: "default",
      labelKey: "js.settings.key.dashboard.companion_messenger_theme.default",
      descKey: "js.settings.appearance.messenger.preset.default_desc"
    },
    butter: {
      id: "butter",
      labelKey: "js.settings.key.dashboard.companion_messenger_theme.butter",
      descKey: "js.settings.appearance.messenger.preset.butter_desc"
    },
    skyline: {
      id: "skyline",
      labelKey: "js.settings.key.dashboard.companion_messenger_theme.skyline",
      descKey: "js.settings.appearance.messenger.preset.skyline_desc"
    },
    channel: {
      id: "channel",
      labelKey: "js.settings.key.dashboard.companion_messenger_theme.channel",
      descKey: "js.settings.appearance.messenger.preset.channel_desc"
    },
    mint: {
      id: "mint",
      labelKey: "js.settings.key.dashboard.companion_messenger_theme.mint",
      descKey: "js.settings.appearance.messenger.preset.mint_desc"
    },
    forest: {
      id: "forest",
      labelKey: "js.settings.key.dashboard.companion_messenger_theme.forest",
      descKey: "js.settings.appearance.messenger.preset.forest_desc"
    }
  };

  function normalizeTheme(raw) {
    var value = typeof raw === "string" ? raw.trim() : "";
    return Object.prototype.hasOwnProperty.call(PRESETS, value) ? value : "default";
  }

  function makeSvg(cls, name) {
    var svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("class", cls);
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    function add(tag, attrs) {
      var n = document.createElementNS(SVG_NS, tag);
      Object.keys(attrs).forEach(function (k) { n.setAttribute(k, attrs[k]); });
      svg.append(n);
    }
    switch (name) {
      case "palette":
        add("circle", { cx: "13.5", cy: "6.5", r: "1", fill: "currentColor", stroke: "none" });
        add("circle", { cx: "17.5", cy: "10.5", r: "1", fill: "currentColor", stroke: "none" });
        add("circle", { cx: "8.5", cy: "7.5", r: "1", fill: "currentColor", stroke: "none" });
        add("circle", { cx: "6.5", cy: "12.5", r: "1", fill: "currentColor", stroke: "none" });
        add("path", { d: "M12 2a10 10 0 0 0 0 20c1.4 0 2.5-1.1 2.5-2.5 0-.6-.2-1.1-.6-1.6-.4-.4-.6-1-.6-1.6a2.5 2.5 0 0 1 2.5-2.5H18a4 4 0 0 0 4-4c0-4.4-4.5-7.8-10-7.8Z" });
        break;
      case "cloud":
        add("path", { d: "M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" });
        break;
      case "avatar":
        add("path", { d: "M12 3a6 6 0 0 0-6 6v3a3 3 0 0 0 3 3h6a3 3 0 0 0 3-3V9a6 6 0 0 0-6-6Z" });
        add("circle", { cx: "9.5", cy: "10.5", r: "1", fill: "currentColor", stroke: "none" });
        add("circle", { cx: "14.5", cy: "10.5", r: "1", fill: "currentColor", stroke: "none" });
        add("path", { d: "M9.5 14c1 .9 4 .9 5 0" });
        add("path", { d: "M7 19c1.5-1.5 8.5-1.5 10 0" });
        break;
      case "layers":
        add("path", { d: "m12 2 9 4.5-9 4.5L3 6.5 12 2Z" });
        add("path", { d: "m3 12 9 4.5 9-4.5" });
        add("path", { d: "m3 17.5 9 4.5 9-4.5" });
        break;
      case "pin":
        add("path", { d: "M12 17v5" });
        add("path", { d: "M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16h14v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1Z" });
        break;
      case "gear":
        add("circle", { cx: "12", cy: "12", r: "3" });
        add("path", { d: "M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" });
        break;
      case "send":
        add("path", { d: "M22 2 11 13" });
        add("path", { d: "M22 2 15 22l-4-9-9-4Z" });
        break;
      case "check":
        add("path", { d: "M20 6 9 17l-5-5" });
        break;
    }
    return svg;
  }

  function formatColorHex(raw) {
    var s = String(raw || "").trim();
    if (!s || s === "transparent" || s === "rgba(0, 0, 0, 0)") return "";
    var m = s.match(/^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)(?:\s*,\s*([\d.]+))?\s*\)$/i);
    if (!m) return s;
    if (m[4] !== undefined && Number(m[4]) === 0) return "";
    var hex = [m[1], m[2], m[3]].map(function (v) {
      return Math.max(0, Math.min(255, Number(v))).toString(16).padStart(2, "0");
    }).join("");
    return "#" + hex;
  }

  function formatNowTime() {
    var now = new Date();
    var hh = String(now.getHours()).padStart(2, "0");
    var mm = String(now.getMinutes()).padStart(2, "0");
    return hh + ":" + mm;
  }

  function searchEntry(tr) {
    return {
      kind: "static",
      key: "",
      target: "appearance-messenger-theme",
      section: "appearance",
      label: tr("js.settings.key.dashboard.companion_messenger_theme.label"),
      description: tr("js.settings.key.dashboard.companion_messenger_theme.description"),
      keywords: tr("js.settings.appearance.search.messenger_theme")
    };
  }

  function create(ctx) {
    var el = ctx.el;
    var button = ctx.button;
    var tr = ctx.tr;

    var activePreset = "default";
    var busy = false;
    var canEdit = false;
    var cardButtons = {};
    var swatchRefs = {};

    function getRows() {
      return typeof ctx.getRows === "function" ? ctx.getRows() : (ctx.rows || null);
    }

    function getSnapshot() {
      return typeof ctx.getSnapshot === "function" ? ctx.getSnapshot() : null;
    }

    function getScope() {
      return typeof ctx.getScope === "function" ? ctx.getScope() : "global";
    }

    function getSelection() {
      return typeof ctx.getSelection === "function" ? ctx.getSelection() : { scope: "global", target: "", context: {} };
    }

    function getFailure() {
      return typeof ctx.getFailure === "function" ? ctx.getFailure() : "";
    }

    function findEntry() {
      var snap = getSnapshot();
      if (!snap || !Array.isArray(snap.entries)) return null;
      return snap.entries.find(function (item) { return item.key === CONFIG_KEY; }) || null;
    }

    function readRawValue(entry) {
      if (!entry) return "";
      var scope = getScope();
      var rows = getRows();
      var val = scope === "builtin" ? entry.default : (rows && typeof rows.selected === "function" ? rows.selected(entry) : undefined);
      if (val === undefined) val = entry.value;
      return val;
    }

    function computeEditState(entry) {
      var snap = getSnapshot();
      var rows = getRows();
      var spec = typeof ctx.specFor === "function" ? ctx.specFor(CONFIG_KEY) : null;
      if (!snap || !entry || !spec) {
        return { editable: false, reason: "" };
      }
      var editable = typeof ctx.editable === "function" ? !!ctx.editable(entry, spec) : !!entry.editable;
      var reason = "";
      if (!editable && rows && typeof rows.reasonLabel === "function") {
        reason = rows.reasonLabel(entry, spec);
      }
      return { editable: editable, reason: reason };
    }

    // Build a miniature real .ws-cm-popup thumbnail so preset selectors drive every surface.
    function buildThumbnail(id) {
      var popup = el("div", "ws-cm-popup ws-cm-popup--thumb");
      popup.dataset.cmTheme = id;
      popup.setAttribute("aria-hidden", "true");

      var hd = el("div", "ws-cm-header");
      var av = el("div", "ws-cm-avatar");
      var hash = el("span", "ws-cm-channel-hash", "#");
      var titleBar = el("span", "ap-thumb-title");
      hd.append(av, hash, titleBar);

      var thread = el("div", "ws-cm-thread");
      [
        { role: "ai", short: false },
        { role: "user", short: true }
      ].forEach(function (spec) {
        var row = el("div", "ws-cm-msg " + spec.role);
        var msgAv = el("div", "ws-cm-msg-av" + (spec.role === "user" ? " user-av" : ""));
        var col = el("div", "ws-cm-msg-col");
        var line = el("div", "ws-cm-bubble-line");
        var box = el("div", "ws-cm-bubble-box");
        var bub = el("div", "ws-cm-bubble");
        bub.append(
          el("span", "ap-thumb-line ap-thumb-line-hd" + (spec.short ? " is-short" : "")),
          el("span", "ap-thumb-line ap-thumb-line-bd" + (spec.short ? " is-mid" : ""))
        );
        box.append(bub);
        line.append(box);
        col.append(line);
        row.append(msgAv, col);
        thread.append(row);
      });

      var comp = el("div", "ws-cm-composer");
      var cc = el("div", "ccomp ws-cm-cc");
      var ccRow = el("div", "cc-row");
      var ccWell = el("div", "cc-well");
      var ccSend = el("div", "cc-send");
      ccSend.append(el("span", "ws-cm-send-lbl"));
      ccRow.append(ccWell, ccSend);
      cc.append(ccRow);
      comp.append(cc);

      popup.append(hd, thread, comp);
      return popup;
    }

    // Build a message row matching dashboard-companion-messenger.js class structure.
    // All text is assigned via textContent (never innerHTML).
    function buildPreviewRow(opts) {
      var isUser = opts.role === "user";
      var row = el("div", "ws-cm-msg " + (isUser ? "user" : "ai") + (opts.dateLabel ? " has-date-divider" : ""));

      if (opts.dateLabel) {
        var divider = el("div", "ws-cm-date-divider");
        divider.append(el("span", "", opts.dateLabel));
        row.append(divider);
      }

      var av = el("div", "ws-cm-msg-av" + (isUser ? " user-av" : ""));
      av.setAttribute("aria-hidden", "true");
      if (isUser) {
        av.textContent = tr("js.settings.appearance.messenger.preview_user_initial");
      } else {
        av.append(makeSvg("ws-cm-i", "avatar"));
      }
      row.append(av);

      var col = el("div", "ws-cm-msg-col");
      var senderRow = el("div", "ws-cm-sender-row");
      var sender = el("span", "ws-cm-sender", isUser
        ? tr("js.settings.appearance.messenger.preview_user")
        : tr("js.settings.appearance.messenger.preview_companion"));
      var inlineTime = el("time", "ws-cm-inline-time", opts.time);
      senderRow.append(sender, inlineTime);
      col.append(senderRow);

      var line = el("div", "ws-cm-bubble-line");
      var box = el("div", "ws-cm-bubble-box");
      var bubble = el("div", "ws-cm-bubble ws-cm-md");
      var para = el("p", "ws-cm-md-p", opts.text);
      bubble.append(para);
      if (opts.codeRef) {
        var pre = el("pre", "ws-cm-md-pre");
        var code = el("code", "", 'root.dataset.cmTheme = "default";');
        code.dataset.messengerPreviewCode = "1";
        pre.append(code);
        bubble.append(pre);
        opts.codeRef(code);
      }

      var inMeta = el("span", "ws-cm-inbubble-meta");
      inMeta.setAttribute("aria-hidden", "true");
      inMeta.append(el("time", "ws-cm-inbubble-time", opts.time));
      if (isUser) {
        // Single optional sent check only (no read label, no double check).
        inMeta.append(makeSvg("ws-cm-i ws-cm-sent-check", "check"));
      }
      box.append(bubble, inMeta);

      var outMeta = el("span", "ws-cm-out-meta");
      outMeta.append(el("time", "ws-cm-time", opts.time));
      line.append(box, outMeta);
      col.append(line);

      if (opts.pillText) {
        var pills = el("div", "ws-cm-meta-pills");
        pills.append(el("span", "ws-cm-react-pill mood-ok", opts.pillText));
        col.append(pills);
      }

      row.append(col);
      return row;
    }

    // ---- Build Gallery Section ----
    var section = el("section", "ap-section ap-messenger-section");
    section.dataset.settingsSearchTarget = "appearance-messenger-theme";
    section.dataset.appearanceMessengerGallery = "1";
    section.setAttribute("aria-labelledby", "ap-messenger-title");
    section.tabIndex = -1;

    var head = el("div", "ap-section-head");
    var titleWrap = el("div", "ap-section-title-wrap");
    var heading = el("h3", "", tr("js.settings.appearance.messenger.title"));
    heading.id = "ap-messenger-title";
    var keyCode = el("code", "skey", CONFIG_KEY);
    var scopeBadge = el("span", "scope-badge scope-global");
    scopeBadge.title = tr("js.settings.appearance.messenger.scope_hint");
    scopeBadge.append(makeSvg("i", "cloud"), el("span", "", tr("js.settings.appearance.messenger.scope")));

    var lockTag = el("span", "tag lock");
    lockTag.dataset.messengerLockReason = "1";
    lockTag.hidden = true;

    titleWrap.append(makeSvg("i", "palette"), heading, keyCode, scopeBadge, lockTag);

    var headActions = el("div", "ap-section-actions");
    var statusEl = el("span", "hint");
    statusEl.dataset.messengerStatus = "1";
    statusEl.setAttribute("role", "status");
    headActions.append(statusEl);
    head.append(titleWrap, headActions);

    var studio = el("div", "messenger-studio");

    // Left column: 6 preset radio cards + palette summary
    var gridWrap = el("div", "preset-grid-wrap");
    var radioGroup = el("div", "preset-grid");
    radioGroup.dataset.messengerPresetGroup = "1";
    radioGroup.setAttribute("role", "radiogroup");
    radioGroup.setAttribute("aria-label", tr("js.settings.appearance.messenger.group_aria"));

    PRESET_ORDER.forEach(function (id, index) {
      var spec = PRESETS[id];
      var card = button("preset-card", "", function () {
        selectPreset(id, false);
      });
      card.setAttribute("role", "radio");
      card.setAttribute("aria-checked", String(id === activePreset));
      card.tabIndex = id === activePreset ? 0 : -1;
      card.dataset.presetCard = id;

      var thumb = buildThumbnail(id);
      var meta = el("div", "preset-meta");
      var nameRow = el("div", "preset-name-row");
      nameRow.append(el("strong", "preset-name", tr(spec.labelKey)), el("code", "preset-id", id));
      meta.append(nameRow, el("span", "preset-desc", tr(spec.descKey)));
      card.append(thumb, meta);

      card.addEventListener("keydown", function (ev) {
        if (!canEdit || busy) return;
        var nextIdx = -1;
        if (ev.key === "ArrowRight" || ev.key === "ArrowDown") {
          nextIdx = (index + 1) % PRESET_ORDER.length;
        } else if (ev.key === "ArrowLeft" || ev.key === "ArrowUp") {
          nextIdx = (index - 1 + PRESET_ORDER.length) % PRESET_ORDER.length;
        } else if (ev.key === "Home") {
          nextIdx = 0;
        } else if (ev.key === "End") {
          nextIdx = PRESET_ORDER.length - 1;
        }
        if (nextIdx >= 0) {
          ev.preventDefault();
          var targetId = PRESET_ORDER[nextIdx];
          if (cardButtons[targetId] && typeof cardButtons[targetId].focus === "function") {
            cardButtons[targetId].focus();
          }
          selectPreset(targetId, true);
        }
      });

      cardButtons[id] = card;
      radioGroup.append(card);
    });

    // Palette summary card
    var paletteCard = el("div", "palette-summary-card");
    var paletteHead = el("div", "palette-summary-head");
    var paletteModeChip = el("span", "palette-mode-chip");
    paletteModeChip.dataset.messengerModeChip = "1";
    paletteHead.append(el("span", "palette-summary-title", tr("js.settings.appearance.messenger.palette_title")), paletteModeChip);

    var swatchesEl = el("div", "palette-swatches");
    [
      ["window", "js.settings.appearance.messenger.swatch_window"],
      ["header", "js.settings.appearance.messenger.swatch_header"],
      ["ai", "js.settings.appearance.messenger.swatch_ai"],
      ["user", "js.settings.appearance.messenger.swatch_user"]
    ].forEach(function (pair) {
      var item = el("div", "swatch-item");
      var chip = el("span", "swatch-chip");
      var swMeta = el("div", "swatch-meta");
      var val = el("code", "swatch-val", "—");
      swMeta.append(el("span", "swatch-lbl", tr(pair[1])), val);
      item.append(chip, swMeta);
      swatchesEl.append(item);
      swatchRefs[pair[0]] = { chip: chip, val: val };
    });

    var paletteNote = el("p", "palette-note", tr("js.settings.appearance.messenger.palette_note"));
    paletteCard.append(paletteHead, swatchesEl, paletteNote);
    gridWrap.append(radioGroup, paletteCard);

    // Right column: live interactive messenger preview (no per-preview theme toggle;
    // palettes anchor on :root[data-theme]).
    var previewDock = el("aside", "messenger-preview-dock");
    previewDock.setAttribute("aria-label", tr("js.settings.appearance.messenger.preview_aria"));
    var dockBar = el("div", "preview-dock-bar");
    dockBar.append(el("span", "preview-dock-lbl", tr("js.settings.appearance.messenger.preview_label")));

    var livePopup = el("div", "ws-cm-popup ws-cm-popup--preview");
    livePopup.dataset.cmTheme = activePreset;
    livePopup.dataset.appearanceMessengerPreview = "1";

    var liveHeader = el("header", "ws-cm-header");
    var liveAvatar = el("div", "ws-cm-avatar");
    liveAvatar.append(makeSvg("ws-cm-i", "avatar"));
    var liveStatusDot = el("span", "ws-cm-status-dot");
    liveStatusDot.dataset.state = "laptop";
    liveAvatar.append(liveStatusDot);

    var liveMeta = el("div", "ws-cm-head-meta");
    var liveNameRow = el("div", "ws-cm-name-row");
    var liveHash = el("span", "ws-cm-channel-hash", "#");
    liveHash.setAttribute("aria-hidden", "true");
    liveNameRow.append(
      liveHash,
      el("strong", "ws-cm-name", tr("js.settings.appearance.messenger.preview_companion")),
      el("span", "ws-cm-role-pill", "Co-Lead")
    );
    liveMeta.append(liveNameRow, el("div", "ws-cm-subtitle", tr("js.settings.appearance.messenger.preview_subtitle")));

    var liveHeadActions = el("div", "ws-cm-head-actions");
    liveHeadActions.setAttribute("aria-hidden", "true");
    ["layers", "pin", "gear"].forEach(function (iconName) {
      var dec = el("span", "ws-cm-ibtn");
      dec.append(makeSvg("ws-cm-i", iconName));
      if (iconName === "layers") dec.append(el("span", "ws-cm-ibtn-dot"));
      liveHeadActions.append(dec);
    });
    liveHeader.append(liveAvatar, liveMeta, liveHeadActions);

    var liveThread = el("div", "ws-cm-thread");
    liveThread.dataset.messengerPreviewThread = "1";
    var liveCodeEl = null;

    var aiRow1 = buildPreviewRow({
      role: "ai",
      dateLabel: tr("js.settings.appearance.messenger.preview_date"),
      time: "10:12",
      text: tr("js.settings.appearance.messenger.preview_msg1")
    });
    var userRow1 = buildPreviewRow({
      role: "user",
      time: "10:13",
      text: tr("js.settings.appearance.messenger.preview_msg2")
    });
    var aiRow2 = buildPreviewRow({
      role: "ai",
      time: "10:14",
      text: tr("js.settings.appearance.messenger.preview_msg3"),
      pillText: tr("js.settings.appearance.messenger.preview_pill"),
      codeRef: function (node) { liveCodeEl = node; }
    });
    var userRow2 = buildPreviewRow({
      role: "user",
      time: "10:15",
      text: tr("js.settings.appearance.messenger.preview_msg4")
    });
    liveThread.append(aiRow1, userRow1, aiRow2, userRow2);

    var liveAiBubble = aiRow1.querySelector(".ws-cm-bubble");
    var liveUserBubble = userRow1.querySelector(".ws-cm-bubble");

    // Interactive local-only composer
    var liveComposer = el("footer", "ws-cm-composer");
    var liveCC = el("div", "ccomp ws-cm-cc");
    var liveCCRow = el("div", "cc-row");
    var liveCCWell = el("div", "cc-well");
    var liveInput = el("input", "cc-input");
    liveInput.type = "text";
    liveInput.placeholder = tr("js.settings.appearance.messenger.preview_placeholder");
    liveInput.setAttribute("aria-label", tr("js.settings.appearance.messenger.preview_input_aria"));
    liveInput.dataset.messengerPreviewInput = "1";
    liveCCWell.append(liveInput);

    var liveSendBtn = button("cc-send", "", function () {
      appendLocalPreviewMessage();
    });
    liveSendBtn.dataset.messengerPreviewSend = "1";
    liveSendBtn.setAttribute("aria-label", tr("js.settings.appearance.messenger.preview_send_aria"));
    liveSendBtn.append(makeSvg("i cc-send-ico", "send"), el("span", "ws-cm-send-lbl", tr("js.settings.appearance.messenger.preview_send")));

    liveCCRow.append(liveCCWell, liveSendBtn);
    var liveCCBar = el("div", "cc-bar");
    var liveCCLeft = el("div", "cc-left");
    var livePresetTag = el("span", "cc-model-hint");
    livePresetTag.dataset.messengerPreviewTag = "1";
    liveCCLeft.append(livePresetTag);
    liveCCBar.append(liveCCLeft);
    liveCC.append(liveCCRow, liveCCBar);
    liveComposer.append(liveCC);

    liveInput.addEventListener("keydown", function (ev) {
      if (ev.key === "Enter" && !ev.isComposing) {
        ev.preventDefault();
        appendLocalPreviewMessage();
      }
    });

    function appendLocalPreviewMessage() {
      var text = String(liveInput.value || "").trim();
      if (!text) return;
      var row = buildPreviewRow({
        role: "user",
        time: formatNowTime(),
        text: text
      });
      row.dataset.messengerPreviewLocal = "1";
      liveThread.append(row);
      liveThread.scrollTop = liveThread.scrollHeight;
      liveInput.value = "";
    }

    livePopup.append(liveHeader, liveThread, liveComposer);
    previewDock.append(dockBar, livePopup);
    studio.append(gridWrap, previewDock);
    section.append(head, studio);

    function syncSwatches() {
      var isLight = document.documentElement && document.documentElement.dataset && document.documentElement.dataset.theme === "light";
      paletteModeChip.textContent = tr(isLight ? "js.settings.appearance.messenger.mode_light" : "js.settings.appearance.messenger.mode_dark");
      if (typeof window.getComputedStyle !== "function") return;
      try {
        var samples = {
          window: livePopup,
          header: liveHeader,
          ai: liveAiBubble,
          user: liveUserBubble
        };
        Object.keys(samples).forEach(function (key) {
          var node = samples[key];
          var ref = swatchRefs[key];
          if (!node || !ref) return;
          var cs = window.getComputedStyle(node);
          var raw = cs ? cs.backgroundColor : "";
          var hex = formatColorHex(raw);
          if (!hex && (key === "ai" || key === "user") && cs) {
            hex = formatColorHex(cs.color);
          }
          ref.chip.style.backgroundColor = hex || "transparent";
          ref.val.textContent = hex || "—";
        });
      } catch (_) { /* Non-browser DOM harness without full CSSOM. */ }
    }

    function applyVisualPreset(id) {
      var resolved = normalizeTheme(id);
      activePreset = resolved;
      livePopup.dataset.cmTheme = resolved;
      if (liveCodeEl) {
        liveCodeEl.textContent = 'root.dataset.cmTheme = "' + resolved + '";';
      }
      if (livePresetTag) {
        livePresetTag.textContent = tr("js.settings.appearance.messenger.preview_tag", tr(PRESETS[resolved].labelKey), resolved);
      }
      PRESET_ORDER.forEach(function (presetId) {
        var btn = cardButtons[presetId];
        if (!btn) return;
        var checked = presetId === resolved;
        btn.setAttribute("aria-checked", String(checked));
        btn.tabIndex = checked ? 0 : -1;
      });
      syncSwatches();
    }

    function applyEditState(state) {
      canEdit = state.editable;
      var disabled = !canEdit || busy;
      section.classList.toggle("is-disabled", !canEdit);
      radioGroup.setAttribute("aria-disabled", String(disabled));
      PRESET_ORDER.forEach(function (id) {
        var btn = cardButtons[id];
        if (!btn) return;
        btn.disabled = disabled;
        btn.setAttribute("aria-disabled", String(disabled));
      });
      lockTag.textContent = state.reason || "";
      lockTag.hidden = !state.reason;
    }

    async function selectPreset(id, restoreFocus) {
      if (!Object.prototype.hasOwnProperty.call(PRESETS, id) || busy) return;
      var entry = findEntry();
      var state = computeEditState(entry);
      if (!entry || !state.editable) return;
      var storedRaw = readRawValue(entry);
      if (storedRaw === id && activePreset === id) return;

      var rows = getRows();
      if (!rows || typeof rows.submitConfig !== "function") return;
      var hadFocus = restoreFocus || (radioGroup.contains && radioGroup.contains(document.activeElement));

      busy = true;
      section.setAttribute("aria-busy", "true");
      statusEl.className = "hint";
      statusEl.textContent = tr("js.settings.saving");
      applyEditState(state);
      applyVisualPreset(id);

      try {
        var sel = getSelection();
        var globalSelection = {
          scope: "global",
          target: "",
          context: sel && sel.context ? Object.assign({}, sel.context) : {}
        };
        await rows.submitConfig(entry, "set", id, { companion: false, selection: globalSelection });
        statusEl.className = "hint";
        statusEl.textContent = "";
      } catch (err) {
        var msg = typeof rows.statusText === "function"
          ? rows.statusText(err && err.code)
          : tr("js.settings.error.config_error");
        statusEl.className = "hint err";
        statusEl.textContent = msg;
        if (window.WsToast && typeof window.WsToast.show === "function") {
          window.WsToast.show(msg, { kind: "error" });
        }
      } finally {
        busy = false;
        section.removeAttribute("aria-busy");
        sync();
        if (hadFocus && cardButtons[activePreset] && typeof cardButtons[activePreset].focus === "function") {
          cardButtons[activePreset].focus({ preventScroll: true });
        }
      }
    }

    function sync() {
      var entry = findEntry();
      var state = computeEditState(entry);
      var fail = getFailure();
      if (!entry && fail && !busy) {
        var rows = getRows();
        statusEl.className = "hint err";
        statusEl.textContent = rows && typeof rows.statusText === "function"
          ? rows.statusText(fail)
          : tr("js.settings.error.config_error");
      }
      applyEditState(state);
      if (!busy) {
        applyVisualPreset(readRawValue(entry));
      } else {
        syncSwatches();
      }
    }

    sync();

    return {
      element: section,
      sync: sync,
      syncTheme: syncSwatches
    };
  }

  window.WsSettingsAppearanceMessenger = {
    create: create,
    searchEntry: searchEntry,
    normalizeTheme: normalizeTheme,
    presets: PRESET_ORDER.slice(),
    configKey: CONFIG_KEY
  };
})();
