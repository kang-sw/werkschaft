(function () {
  "use strict";

  var SOFT_CAP_PCT = 70;
  var HARD_CAP_PCT = 80;
  var SOFT_MIN_K = 40;
  var SOFT_MAX_K = 850;
  var HARD_MIN_K = 80;
  var HARD_MAX_K = 950;
  var MIN_GAP_K = 10;

  var DEFAULTS = {
    lead_advisory: "70%|180k",
    lead_hard: "80%|250k",
    worker_advisory: "70%|200k",
    worker_hard: "80%|500k"
  };

  var TOKEN_PART_RE = /^(?:[0-9]*[1-9][0-9]*(?:\.[0-9]+)?|0+\.[0-9]*[1-9][0-9]*)([km])$/;
  var PCT_PART_RE = /^(?:100|[1-9][0-9]?)%?$/;

  function parseThreshold(raw) {
    var rawStr = raw == null ? "" : String(raw).trim();
    var empty = { pct: null, tokensK: null, raw: rawStr };
    if (!rawStr) return empty;

    var parts = rawStr.split("|");
    if (parts.length > 2) return empty;

    var pct = null;
    var tokensK = null;
    for (var i = 0; i < parts.length; i++) {
      var part = parts[i].trim().toLowerCase();
      if (!part) return empty;
      var tokMatch = TOKEN_PART_RE.exec(part);
      if (tokMatch) {
        if (tokensK !== null) return empty;
        var num = parseFloat(part.slice(0, -1));
        if (!Number.isFinite(num) || num <= 0) return empty;
        tokensK = tokMatch[1] === "m" ? num * 1000 : num;
        continue;
      }
      if (PCT_PART_RE.test(part)) {
        if (pct !== null) return empty;
        var p = parseInt(part.replace(/%$/, ""), 10);
        if (!Number.isFinite(p) || p < 1 || p > 100) return empty;
        pct = p;
        continue;
      }
      return empty;
    }

    if (pct === null && tokensK === null) return empty;
    return { pct: pct, tokensK: tokensK, raw: rawStr };
  }

  function effectiveTokens(parsed, windowTokens) {
    var p = typeof parsed === "string" ? parseThreshold(parsed) : parsed;
    if (!p || !(windowTokens > 0)) return null;
    var point = Infinity;
    if (p.pct > 0 && windowTokens > 0) {
      point = windowTokens * p.pct / 100;
    }
    if (p.tokensK > 0 && windowTokens > 0 && p.tokensK * 1000 <= windowTokens) {
      point = Math.min(point, p.tokensK * 1000);
    }
    return Number.isFinite(point) ? Math.round(point) : null;
  }

  function isSoftKind(kind) {
    return kind === "soft" || kind === "advisory";
  }

  function formatThreshold(kind, tokensK) {
    var k = Math.round(Number(tokensK));
    return (isSoftKind(kind) ? SOFT_CAP_PCT : HARD_CAP_PCT) + "%|" + k + "k";
  }

  function getBoundsFor(kind, siblingK) {
    var hasSibling = typeof siblingK === "number" && Number.isFinite(siblingK) && siblingK > 0;
    if (isSoftKind(kind)) {
      if (hasSibling && siblingK <= SOFT_MIN_K) {
        var safeMax = Math.ceil(siblingK) - 1;
        if (safeMax < 1) return null;
        return { min: 1, max: safeMax };
      }
      var maxSoft = hasSibling
        ? Math.max(SOFT_MIN_K, Math.min(SOFT_MAX_K, Math.floor(siblingK) - MIN_GAP_K))
        : SOFT_MAX_K;
      return { min: SOFT_MIN_K, max: maxSoft };
    }
    if (hasSibling && siblingK >= HARD_MAX_K) {
      var safeMin = Math.floor(siblingK) + 1;
      return { min: safeMin, max: safeMin };
    }
    var minHard = hasSibling
      ? Math.min(HARD_MAX_K, Math.max(HARD_MIN_K, Math.ceil(siblingK) + MIN_GAP_K))
      : HARD_MIN_K;
    return { min: minHard, max: HARD_MAX_K };
  }

  function clampRoleK(kind, rawK, siblingK) {
    var bounds = getBoundsFor(kind, siblingK);
    if (!bounds) return null;
    var n = Math.round(Number(rawK));
    if (!Number.isFinite(n)) return bounds.min;
    if (n < bounds.min) return bounds.min;
    if (n > bounds.max) return bounds.max;
    return n;
  }

  function formatTokenCount(tokens) {
    if (tokens == null || !Number.isFinite(tokens) || tokens <= 0) return "—";
    if (tokens >= 1000000) {
      var m = tokens / 1000000;
      return (Math.abs(m - Math.round(m)) < 0.05 ? String(Math.round(m)) : String(Number(m.toFixed(1)))) + "M";
    }
    if (tokens >= 1000) {
      var k = tokens / 1000;
      return (Math.abs(k - Math.round(k)) < 0.05 ? String(Math.round(k)) : String(Number(k.toFixed(1)))) + "K";
    }
    return String(Math.round(tokens));
  }

  function makeTranslator(customT) {
    var base = typeof customT === "function" ? customT
      : (typeof window.wsT === "function" ? window.wsT : null);
    return function (key) {
      var args = Array.prototype.slice.call(arguments, 1);
      if (base) return base.apply(null, [key].concat(args));
      return args.reduce(function (acc, val, idx) {
        return acc.replace(new RegExp("\\{" + idx + "\\}", "g"), String(val));
      }, key);
    };
  }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function isLegacyThreshold(kind, parsed) {
    if (!parsed || !parsed.raw) return false;
    var expectedPct = isSoftKind(kind) ? SOFT_CAP_PCT : HARD_CAP_PCT;
    return parsed.pct !== expectedPct || parsed.tokensK === null;
  }

  function normalizeSlot(slot, rawItem) {
    var item = rawItem && typeof rawItem === "object" ? rawItem : {};
    var kind = slot.endsWith("_advisory") ? "soft" : "hard";
    var defaultRaw = item.defaultRaw || DEFAULTS[slot];
    var raw = item.raw !== undefined && item.raw !== null && String(item.raw).trim() !== ""
      ? String(item.raw).trim()
      : defaultRaw;
    var parsed = parseThreshold(raw);
    var defaultParsed = parseThreshold(defaultRaw);
    var fallbackK = defaultParsed.tokensK != null ? Math.round(defaultParsed.tokensK) : (kind === "soft" ? 180 : 250);
    return {
      slot: slot,
      key: item.key || ("compaction." + slot),
      kind: kind,
      expectedPct: kind === "soft" ? SOFT_CAP_PCT : HARD_CAP_PCT,
      raw: raw,
      defaultRaw: defaultRaw,
      parsed: parsed,
      fallbackK: fallbackK,
      keyLabel: item.keyLabel || ("compaction." + slot),
      description: item.description || "",
      editable: item.editable !== undefined ? !!item.editable : true,
      lockReason: item.lockReason || "",
      overridden: !!item.overridden,
      hasDraft: !!item.hasDraft,
      entry: item.entry,
      spec: item.spec,
      warnings: Array.isArray(item.warnings) ? item.warnings : [],
      renderProvenance: typeof item.renderProvenance === "function" ? item.renderProvenance : null,
      onMountField: typeof item.onMountField === "function" ? item.onMountField : null,
      item: item
    };
  }

  function render(options) {
    var opts = options || {};
    var mode = opts.mode === "settings" ? "settings" : "hub";
    var tr = makeTranslator(opts.t);
    var values = opts.values || {};
    var onSaveKey = typeof opts.onSaveKey === "function" ? opts.onSaveKey : null;
    var onRoleChange = typeof opts.onRoleChange === "function" ? opts.onRoleChange : null;

    var slots = {
      lead_advisory: normalizeSlot("lead_advisory", values.lead_advisory),
      lead_hard: normalizeSlot("lead_hard", values.lead_hard),
      worker_advisory: normalizeSlot("worker_advisory", values.worker_advisory),
      worker_hard: normalizeSlot("worker_hard", values.worker_hard)
    };

    var activeRole = opts.initialRole === "worker" ? "worker" : "lead";
    var liveK = { soft: null, hard: null };
    var roleQueues = {
      lead: { inFlight: false, items: [] },
      worker: { inFlight: false, items: [] }
    };
    var statusTimer = null;

    var root = el("section", "cmp-widget" + (mode === "settings" ? " cmp-mode-settings" : " cmp-mode-hub"));
    root.dataset.cmpWidget = "1";
    root.dataset.cmpMode = mode;
    root.setAttribute("aria-label", tr("js.compaction_widget.aria"));

    // Header: Lead / Worker role tabs + fixed safety cap summary + status pill
    var hd = el("div", "cmp-widget-hd");
    var tabList = el("div", "cmp-role-tabs");
    tabList.setAttribute("role", "tablist");
    tabList.setAttribute("aria-label", tr("js.compaction_widget.role_tabs_aria"));

    var roleTabs = {};
    ["lead", "worker"].forEach(function (role) {
      var tab = el("button", "cmp-role-tab", tr(role === "lead" ? "js.compaction_widget.role.lead" : "js.compaction_widget.role.worker"));
      tab.type = "button";
      tab.setAttribute("role", "tab");
      tab.dataset.cmpRole = role;
      tab.setAttribute("aria-selected", String(role === activeRole));
      tab.addEventListener("click", function () {
        setRole(role, true);
      });
      tab.addEventListener("keydown", function (e) {
        if (!e) return;
        if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
          if (typeof e.preventDefault === "function") e.preventDefault();
          var next = role === "lead" ? "worker" : "lead";
          setRole(next, true);
          if (roleTabs[next] && typeof roleTabs[next].focus === "function") roleTabs[next].focus();
        }
      });
      roleTabs[role] = tab;
      tabList.append(tab);
    });

    var meta = el("div", "cmp-widget-meta");
    var capPill = el("span", "cmp-lock-pill", tr("js.compaction_widget.safety_cap"));
    var statusPill = el("span", "cmp-status-pill");
    statusPill.setAttribute("role", "status");
    statusPill.hidden = true;
    meta.append(capPill, statusPill);
    hd.append(tabList, meta);

    var fieldsGrid = el("div", "cmp-fields");

    // Live Context Window Preview panel (200K & 1M)
    var previewBox = el("div", "cmp-preview-box");
    previewBox.setAttribute("aria-live", "polite");

    var previewHd = el("div", "cmp-preview-top");
    var previewTitle = el("span", "cmp-preview-title", tr("js.compaction_widget.preview.title"));
    var storedChip = el("code", "cmp-stored-chip");
    storedChip.dataset.cmpStoredChip = "1";
    previewHd.append(previewTitle, storedChip);

    var previewRows = el("div", "cmp-preview-rows");
    var windowRefs = {};
    [
      { tokens: 200000, label: "200K" },
      { tokens: 1000000, label: "1M" }
    ].forEach(function (winSpec) {
      var row = el("div", "cmp-preview-row");
      row.dataset.cmpWindow = String(winSpec.tokens);
      var winBadge = el("span", "cmp-win-badge", winSpec.label);
      var track = el("div", "cmp-bar-track");
      track.setAttribute("aria-hidden", "true");
      var softBar = el("div", "cmp-bar-soft");
      var hardBar = el("div", "cmp-bar-hard");
      track.append(softBar, hardBar);
      var readout = el("span", "cmp-preview-readout");
      readout.dataset.cmpWindowReadout = String(winSpec.tokens);
      row.append(winBadge, track, readout);
      previewRows.append(row);
      windowRefs[winSpec.tokens] = { row: row, softBar: softBar, hardBar: hardBar, readout: readout };
    });

    var previewNote = el("p", "cmp-preview-note", tr("js.compaction_widget.preview.note"));
    previewBox.append(previewHd, previewRows, previewNote);

    root.append(hd, fieldsGrid, previewBox);

    function showStatus(text, isError) {
      if (statusTimer) {
        clearTimeout(statusTimer);
        statusTimer = null;
      }
      if (!text) {
        statusPill.hidden = true;
        statusPill.textContent = "";
        statusPill.classList.remove("is-err");
        return;
      }
      statusPill.hidden = false;
      statusPill.textContent = text;
      statusPill.classList.toggle("is-err", !!isError);
      if (!isError) {
        statusTimer = setTimeout(function () {
          statusPill.hidden = true;
        }, 2400);
      }
    }

    function roleOfSlot(slotState) {
      return slotState.slot.indexOf("worker_") === 0 ? "worker" : "lead";
    }

    function activeSlots() {
      return {
        soft: slots[activeRole + "_advisory"],
        hard: slots[activeRole + "_hard"]
      };
    }

    function displayKFor(slotState) {
      if (slotState.parsed.tokensK != null && Number.isFinite(slotState.parsed.tokensK)) {
        return Math.round(slotState.parsed.tokensK);
      }
      return slotState.fallbackK;
    }

    function siblingKForSlot(slotState) {
      var role = roleOfSlot(slotState);
      var sib = slotState.kind === "soft" ? slots[role + "_hard"] : slots[role + "_advisory"];
      if (sib.parsed.tokensK != null && Number.isFinite(sib.parsed.tokensK) && sib.parsed.tokensK > 0) {
        return sib.parsed.tokensK;
      }
      return null;
    }

    function siblingKFor(kind) {
      var pair = activeSlots();
      return siblingKForSlot(kind === "soft" ? pair.soft : pair.hard);
    }

    function effectiveParsedFor(kind, slotState) {
      if (liveK[kind] != null) {
        return {
          pct: slotState.expectedPct,
          tokensK: liveK[kind],
          raw: formatThreshold(kind, liveK[kind])
        };
      }
      if (slotState.pendingK != null) {
        return {
          pct: slotState.expectedPct,
          tokensK: slotState.pendingK,
          raw: formatThreshold(kind, slotState.pendingK)
        };
      }
      return slotState.parsed;
    }

    function drainRoleQueue(role) {
      var q = roleQueues[role];
      while (!q.inFlight && q.items.length > 0) {
        var next = q.items.shift();
        executeSlotCommit(next.slotState, next.rawK);
      }
    }

    function executeSlotCommit(slotState, rawK) {
      if (!slotState.editable) return;
      var role = roleOfSlot(slotState);
      var q = roleQueues[role];
      var kind = slotState.kind;
      liveK[kind] = null;
      var finalK = clampRoleK(kind, rawK, siblingKForSlot(slotState));
      if (finalK === null) {
        slotState.pendingK = null;
        if (slotState.syncUI) slotState.syncUI();
        if (role === activeRole) updatePreview();
        showStatus(tr("js.compaction_widget.save_error"), true);
        return;
      }

      var formatted = formatThreshold(kind, finalK);
      if (formatted === slotState.raw) {
        slotState.pendingK = null;
        if (slotState.syncUI) slotState.syncUI();
        if (role === activeRole) updatePreview();
        return;
      }

      slotState.pendingK = finalK;
      if (slotState.syncUI) slotState.syncUI();
      if (role === activeRole) updatePreview();

      if (!onSaveKey) {
        slotState.raw = formatted;
        slotState.parsed = parseThreshold(formatted);
        slotState.pendingK = null;
        if (slotState.syncUI) slotState.syncUI();
        if (role === activeRole) updatePreview();
        return;
      }

      function finishSuccess() {
        slotState.raw = formatted;
        slotState.parsed = parseThreshold(formatted);
        slotState.pendingK = null;
        if (slotState.syncUI) slotState.syncUI();
        if (role === activeRole) updatePreview();
        if (mode === "hub") showStatus(tr("js.compaction_widget.saved"), false);
        q.inFlight = false;
        drainRoleQueue(role);
      }

      function finishFailure() {
        slotState.pendingK = null;
        if (slotState.syncUI) slotState.syncUI();
        if (role === activeRole) updatePreview();
        showStatus(tr("js.compaction_widget.save_error"), true);
        q.inFlight = false;
        drainRoleQueue(role);
      }

      q.inFlight = true;
      try {
        var pending = onSaveKey(slotState.key, formatted, slotState.item);
        if (pending && typeof pending.then === "function") {
          pending.then(function (res) {
            if (res && res.ok === false) {
              finishFailure();
              return;
            }
            finishSuccess();
          }, function () {
            finishFailure();
          });
        } else {
          finishSuccess();
        }
      } catch (err) {
        finishFailure();
      }
    }

    function enqueueSlotCommit(slotState, rawK) {
      if (!slotState.editable) return;
      var q = roleQueues[roleOfSlot(slotState)];
      if (q.inFlight) {
        liveK[slotState.kind] = null;
        for (var i = 0; i < q.items.length; i++) {
          if (q.items[i].slotState === slotState) {
            q.items[i].rawK = rawK;
            return;
          }
        }
        q.items.push({ slotState: slotState, rawK: rawK });
        return;
      }
      executeSlotCommit(slotState, rawK);
    }

    function updatePreview() {
      var pair = activeSlots();
      var softParsed = effectiveParsedFor("soft", pair.soft);
      var hardParsed = effectiveParsedFor("hard", pair.hard);

      storedChip.textContent = (softParsed.raw || pair.soft.raw) + " · " + (hardParsed.raw || pair.hard.raw);

      [200000, 1000000].forEach(function (winTokens) {
        var ref = windowRefs[winTokens];
        var effSoft = effectiveTokens(softParsed, winTokens);
        var effHard = effectiveTokens(hardParsed, winTokens);
        var softPct = effSoft != null ? Math.max(0, Math.min(100, (effSoft / winTokens) * 100)) : 0;
        var hardPct = effHard != null ? Math.max(0, Math.min(100, (effHard / winTokens) * 100)) : 0;
        ref.softBar.style.width = softPct.toFixed(1) + "%";
        ref.hardBar.style.left = hardPct.toFixed(1) + "%";
        ref.hardBar.hidden = effHard == null;
        ref.readout.textContent = tr(
          "js.compaction_widget.preview.window",
          formatTokenCount(effSoft),
          formatTokenCount(effHard)
        );
      });
    }

    function buildField(slotState) {
      var kind = slotState.kind;
      var isSoft = kind === "soft";
      var field = el("div", "cmp-field" +
        (slotState.overridden ? " is-overridden" : "") +
        (!slotState.editable ? " is-disabled" : "") +
        (slotState.hasDraft ? " is-draft" : ""));
      field.dataset.configKey = slotState.key;
      field.dataset.cmpKind = kind;

      var head = el("div", "cmp-field-head");
      var titleWrap = el("div", "cmp-field-title-wrap");

      var labelText = tr(isSoft ? "js.compaction_widget.soft.label" : "js.compaction_widget.hard.label");
      var lbl = el("label", "cmp-field-lbl", labelText);
      titleWrap.append(lbl);

      if (mode === "settings") {
        titleWrap.append(el("code", "cmp-key-code", slotState.keyLabel));
      }

      var capBadge = el("span", "cmp-ratio-lock", tr(isSoft ? "js.compaction_widget.soft.cap" : "js.compaction_widget.hard.cap"));
      titleWrap.append(capBadge);

      var legacyChip = el("span", "cmp-legacy-chip");
      legacyChip.dataset.cmpLegacy = "1";
      function syncLegacyChip() {
        if (isLegacyThreshold(kind, slotState.parsed)) {
          legacyChip.hidden = false;
          legacyChip.textContent = tr("js.compaction_widget.legacy_active", slotState.raw);
        } else {
          legacyChip.hidden = true;
          legacyChip.textContent = "";
        }
      }
      syncLegacyChip();
      titleWrap.append(legacyChip);

      if (!slotState.editable && slotState.lockReason) {
        titleWrap.append(el("span", "cmp-tag-lock", slotState.lockReason));
      }

      head.append(titleWrap);

      var drawerNode = null;
      if (slotState.renderProvenance) {
        var provHost = el("div", "cmp-field-prov");
        var provResult = slotState.renderProvenance(field);
        if (provResult && provResult.node) {
          provHost.append(provResult.node);
          head.append(provHost);
        } else if (provResult && provResult.nodeType) {
          provHost.append(provResult);
          head.append(provHost);
        }
        if (provResult && provResult.drawer) {
          drawerNode = provResult.drawer;
        }
      }

      field.append(head);

      if (mode === "settings" && slotState.description) {
        field.append(el("p", "cmp-field-desc", slotState.description));
      }

      if (slotState.warnings.length) {
        var warnBox = el("div", "cmp-field-warnings");
        slotState.warnings.forEach(function (w) {
          if (typeof w === "string") {
            var wn = el("div", "cmp-warn", w);
            wn.setAttribute("role", "status");
            warnBox.append(wn);
          } else if (w) {
            warnBox.append(w);
          }
        });
        field.append(warnBox);
      }

      var ctrls = el("div", "cmp-field-ctrls");
      var slider = document.createElement("input");
      slider.type = "range";
      slider.className = "cmp-slider";
      slider.min = String(isSoft ? SOFT_MIN_K : HARD_MIN_K);
      slider.max = String(isSoft ? SOFT_MAX_K : HARD_MAX_K);
      slider.step = "10";
      var initialK = slotState.pendingK != null ? slotState.pendingK : displayKFor(slotState);
      slider.value = String(Math.max(Number(slider.min), Math.min(Number(slider.max), initialK)));
      slider.disabled = !slotState.editable;
      slider.setAttribute("aria-label", tr(isSoft ? "js.compaction_widget.soft.slider_aria" : "js.compaction_widget.hard.slider_aria"));
      slider.dataset.cmpSlider = kind;

      var numBox = el("div", "cmp-num-box");
      var numInput = document.createElement("input");
      numInput.disabled = !slotState.editable;
      numInput.setAttribute("aria-label", tr(isSoft ? "js.compaction_widget.soft.input_aria" : "js.compaction_widget.hard.input_aria"));
      numInput.dataset.cmpInput = kind;

      var numHandle = null;
      slotState.syncUI = function () {
        var displayVal = slotState.pendingK != null ? slotState.pendingK : displayKFor(slotState);
        slider.value = String(Math.max(Number(slider.min), Math.min(Number(slider.max), displayVal)));
        if (numHandle) numHandle.setValue(displayVal);
        else numInput.value = String(displayVal);
        syncLegacyChip();
      };

      var commitValue = function (clampedK) {
        enqueueSlotCommit(slotState, clampedK);
      };

      if (window.WsNumericInput && typeof window.WsNumericInput.attach === "function") {
        numHandle = window.WsNumericInput.attach(numInput, {
          value: initialK,
          className: "cmp-num-input",
          getBounds: function () {
            return getBoundsFor(kind, siblingKFor(kind));
          },
          onPreview: function (parsed) {
            if (!slotState.editable) return;
            var previewK = clampRoleK(kind, parsed, siblingKFor(kind));
            if (previewK === null) {
              liveK[kind] = null;
              var fallback = slotState.pendingK != null ? slotState.pendingK : displayKFor(slotState);
              slider.value = String(Math.max(Number(slider.min), Math.min(Number(slider.max), fallback)));
              updatePreview();
              return;
            }
            liveK[kind] = previewK;
            slider.value = String(Math.max(Number(slider.min), Math.min(Number(slider.max), previewK)));
            updatePreview();
          },
          onCommit: function (clamped) {
            commitValue(clamped);
          },
          onRevert: function (committed) {
            liveK[kind] = null;
            var fallback = committed != null ? committed : displayKFor(slotState);
            slider.value = String(Math.max(Number(slider.min), Math.min(Number(slider.max), fallback)));
            updatePreview();
          }
        });
      } else {
        numInput.type = "text";
        numInput.inputMode = "numeric";
        numInput.autocomplete = "off";
        numInput.spellcheck = false;
        numInput.className = "ws-num-input cmp-num-input";
        numInput.value = String(initialK);
      }

      slider.addEventListener("input", function () {
        if (!slotState.editable) return;
        var clamped = clampRoleK(kind, slider.value, siblingKFor(kind));
        if (clamped === null) {
          liveK[kind] = null;
          if (slotState.syncUI) slotState.syncUI();
          updatePreview();
          return;
        }
        slider.value = String(clamped);
        numInput.value = String(clamped);
        liveK[kind] = clamped;
        updatePreview();
      });

      slider.addEventListener("change", function () {
        if (!slotState.editable) return;
        var clamped = clampRoleK(kind, slider.value, siblingKFor(kind));
        commitValue(clamped === null ? slider.value : clamped);
      });

      numBox.append(numInput, el("span", "cmp-num-unit", "K"));
      ctrls.append(slider, numBox);
      field.append(ctrls);

      if (drawerNode) field.append(drawerNode);
      if (slotState.onMountField) slotState.onMountField(field, slotState.item);

      return field;
    }

    function renderRoleFields() {
      liveK.soft = null;
      liveK.hard = null;
      ["lead", "worker"].forEach(function (role) {
        roleTabs[role].setAttribute("aria-selected", String(role === activeRole));
      });
      var pair = activeSlots();
      fieldsGrid.replaceChildren(buildField(pair.soft), buildField(pair.hard));
      updatePreview();
    }

    function setRole(role, notify) {
      var normalized = role === "worker" ? "worker" : "lead";
      if (normalized === activeRole) return;
      activeRole = normalized;
      renderRoleFields();
      if (notify && onRoleChange) onRoleChange(activeRole);
    }

    renderRoleFields();

    root.getRole = function () { return activeRole; };
    root.setRole = function (role) { setRole(role, false); };
    return root;
  }

  window.WsCompactionWidget = {
    parseThreshold: parseThreshold,
    effectiveTokens: effectiveTokens,
    formatThreshold: formatThreshold,
    clampRoleK: clampRoleK,
    render: render
  };
})();
