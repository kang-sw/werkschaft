(function () {
  "use strict";

  var HARNESSES = [
    { key: "claude", label: "Claude", code: "C" },
    { key: "codex", label: "Codex", code: "X" },
    { key: "agy", label: "AgY", code: "A" },
    { key: "pi-rpc", label: "pi-rpc", code: "P" },
    { key: "werk", label: "Werk", code: "W" }
  ];

  var PERM_LEVELS = [
    { key: "", label: "기본" },
    { key: "read-only", label: "읽기 전용" },
    { key: "workdir-write", label: "작업폴더 쓰기" },
    { key: "full", label: "전체 (바이패스)", full: true }
  ];

  var NATIVE_MAP = {
    claude: {
      modes: ["auto", "default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"],
      map: { "read-only": "plan", "workdir-write": "acceptEdits", full: "bypassPermissions" },
      models: [
        { id: "claude-opus-4-6", sub: "Opus 4.6 · 최상위 추론", efforts: ["low", "medium", "high", "max"] },
        { id: "claude-sonnet-4-6", sub: "Sonnet 4.6 · 균형", efforts: ["low", "medium", "high", "max"] },
        { id: "claude-haiku-4-5", sub: "Haiku 4.5 · 고속", efforts: ["low", "medium", "high"] },
        { id: "claude-3-5-haiku", sub: "Legacy · 노력 없음", efforts: [] }
      ],
      efforts: ["low", "medium", "high", "max"]
    },
    codex: {
      modes: ["read-only", "workspace-write", "danger-full-access"],
      map: { "read-only": "read-only", "workdir-write": "workspace-write", full: "danger-full-access" },
      models: [
        { id: "gpt-5.4", sub: "Flagship", efforts: ["low", "medium", "high", "xhigh"] },
        { id: "gpt-5.4-mini", sub: "Fast", efforts: ["low", "medium", "high"] },
        { id: "o3", sub: "Reasoning", efforts: ["low", "medium", "high"] },
        { id: "gpt-4.1", sub: "Non-reasoning · 노력 없음", efforts: [] }
      ],
      efforts: ["low", "medium", "high", "xhigh"]
    },
    agy: {
      modes: ["default", "bypass"],
      map: {},
      models: [
        { id: "gemini-4-neon", sub: "Neon", efforts: ["low", "medium", "high"] },
        { id: "gemini-4-hydrogen", sub: "Hydrogen", efforts: ["low", "medium", "high"] },
        { id: "gemini-3.5-pro", sub: "Pro", efforts: ["low", "medium", "high"] },
        { id: "gemini-2.5-flash", sub: "Flash · 노력 없음", efforts: [] }
      ],
      efforts: ["low", "medium", "high"]
    },
    "pi-rpc": {
      modes: [],
      map: {},
      models: [
        { id: "claude-opus-4-6", sub: "Anthropic", efforts: ["low", "medium", "high", "max"] },
        { id: "gpt-5.4", sub: "OpenAI", efforts: ["low", "medium", "high", "xhigh"] },
        { id: "gemini-4-hydrogen", sub: "Google", efforts: ["low", "medium", "high"] },
        { id: "o3", sub: "OpenAI", efforts: ["low", "medium", "high"] }
      ],
      efforts: ["low", "medium", "high"]
    },
    werk: {
      modes: [],
      map: {},
      models: [
        { id: "anthropic/claude-opus-4-6", sub: "Anthropic", efforts: ["low", "medium", "high", "max"] },
        { id: "openai/gpt-5.4", sub: "OpenAI", efforts: ["low", "medium", "high", "xhigh"] },
        { id: "google/gemini-3.5-pro", sub: "Google", efforts: ["low", "medium", "high"] },
        { id: "anthropic/claude-haiku-4-5", sub: "Anthropic", efforts: ["low", "medium", "high"] }
      ],
      efforts: ["low", "medium", "high"]
    }
  };

  var STATE_PRESETS = {
    active_lead: {
      id: "active_lead",
      tabLabel: "활성 리드 (기본)",
      sessionName: "ws-dashboard-redesign",
      replyId: "eaterybotanicalsnifffreeness",
      harness: "claude",
      model: "claude-opus-4-6",
      effort: "high",
      permSupported: true,
      permLevel: "workdir-write",
      permSource: "explicit",
      derivedLevel: "",
      nativeMode: "acceptEdits",
      activeMode: "acceptEdits",
      evidence: "advisory",
      dcSupported: true,
      dcEnabled: false,
      dcPending: false,
      convEnabled: true,
      convPending: false,
      mcpBroken: "",
      safeStop: true,
      processRunning: true,
      hidden: false,
      isChild: false,
      starred: false,
      canMoveUnder: true,
      moveTargets: [
        { id: "plum-otter-kite", name: "ws-core-refactor" },
        { id: "amber-lynx-reef", name: "release-0.54-audit" }
      ],
      moveOpen: false,
      advOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      hsSwitching: false,
      revive: ""
    },
    harness_selected: {
      id: "harness_selected",
      tabLabel: "하네스 전환 선택됨",
      sessionName: "frontend-ts-migration",
      replyId: "calmcedarorbit",
      harness: "claude",
      model: "claude-sonnet-4-6",
      effort: "medium",
      permSupported: true,
      permLevel: "",
      permSource: "derived",
      derivedLevel: "workdir-write",
      nativeMode: "acceptEdits",
      activeMode: "acceptEdits",
      evidence: "advisory",
      dcSupported: true,
      dcEnabled: false,
      dcPending: false,
      convEnabled: false,
      convPending: false,
      mcpBroken: "",
      safeStop: true,
      processRunning: true,
      hidden: false,
      isChild: false,
      starred: false,
      canMoveUnder: true,
      moveTargets: [
        { id: "plum-otter-kite", name: "ws-core-refactor" },
        { id: "amber-lynx-reef", name: "release-0.54-audit" }
      ],
      moveOpen: false,
      advOpen: false,
      hsTarget: "pi-rpc",
      hsModel: "gpt-5.4",
      hsEffort: "high",
      hsSwitching: false,
      revive: ""
    },
    warning_pending: {
      id: "warning_pending",
      tabLabel: "전체 권한 · 재시작 대기 · MCP 오류",
      sessionName: "hotfix-daemon-ipc",
      replyId: "briskwalnutplummet",
      harness: "claude",
      model: "claude-opus-4-6",
      effort: "max",
      permSupported: true,
      permLevel: "full",
      permSource: "explicit",
      derivedLevel: "",
      nativeMode: "bypassPermissions",
      activeMode: "bypassPermissions",
      evidence: "advisory",
      dcSupported: true,
      dcEnabled: true,
      dcPending: true,
      convEnabled: true,
      convPending: true,
      mcpBroken: "ws",
      safeStop: false,
      processRunning: true,
      hidden: false,
      isChild: false,
      starred: true,
      canMoveUnder: true,
      moveTargets: [
        { id: "plum-otter-kite", name: "ws-core-refactor" }
      ],
      moveOpen: false,
      advOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      hsSwitching: false,
      revive: ""
    },
    child_and_ended: {
      id: "child_and_ended",
      tabLabel: "하위 에이전트 / 보관됨",
      sessionName: "sub-review-pass",
      replyId: "mintcanaryridge",
      harness: "codex",
      model: "gpt-5.4",
      effort: "high",
      permSupported: false,
      permLevel: "read-only",
      permSource: "explicit",
      derivedLevel: "",
      nativeMode: "read-only",
      activeMode: "read-only",
      evidence: "partial",
      dcSupported: false,
      dcEnabled: false,
      dcPending: false,
      convEnabled: false,
      convPending: false,
      mcpBroken: "",
      safeStop: false,
      processRunning: false,
      hidden: false,
      isChild: true,
      starred: false,
      canMoveUnder: false,
      moveTargets: [],
      moveOpen: false,
      advOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      hsSwitching: false,
      revive: ""
    }
  };

  var currentView = "wide";
  var currentStateKey = "active_lead";
  var subVariantChild = true;
  var liveState = cloneState(STATE_PRESETS.active_lead);
  var renaming = false;
  var copiedFlash = false;
  var modelDropOpen = false;
  var modelSearchQuery = "";
  var modelHiIdx = -1;

  function cloneState(src) {
    return JSON.parse(JSON.stringify(src));
  }

  function harnessMeta(key) {
    for (var i = 0; i < HARNESSES.length; i++) {
      if (HARNESSES[i].key === key) return HARNESSES[i];
    }
    return { key: key || "claude", label: key || "Claude", code: (key || "C").slice(0, 1).toUpperCase() };
  }

  function icon(name, extraCls) {
    var s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("class", "i" + (extraCls ? " " + extraCls : ""));
    s.setAttribute("viewBox", "0 0 16 16");
    s.setAttribute("aria-hidden", "true");
    var u = document.createElementNS("http://www.w3.org/2000/svg", "use");
    u.setAttribute("href", "#i-" + name);
    s.appendChild(u);
    return s;
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = text;
    return n;
  }

  function btn(cls, text) {
    var b = el("button", cls, text);
    b.type = "button";
    return b;
  }

  function createHelpTip(text, alignLeft) {
    var wrap = el("span", "rm-tip-wrap" + (alignLeft ? " align-left" : ""));
    var q = wrap.appendChild(btn("rm-qmark", "?"));
    q.setAttribute("aria-label", "설명 보기");
    var tip = wrap.appendChild(el("span", "rm-tooltip", text));
    tip.setAttribute("role", "tooltip");
    q.addEventListener("click", function (e) {
      e.stopPropagation();
      var wasOpen = wrap.classList.contains("is-open");
      document.querySelectorAll(".rm-tip-wrap.is-open").forEach(function (w) {
        w.classList.remove("is-open");
      });
      if (!wasOpen) wrap.classList.add("is-open");
    });
    return wrap;
  }

  function applyHoldConfirm(button, shouldHold, onConfirm) {
    var timer = 0;
    var ready = false;
    var active = false;
    var DUR = 1500;

    function reset() {
      if (timer) { clearTimeout(timer); timer = 0; }
      ready = false;
      active = false;
      button.classList.remove("hold-active", "hold-ready");
    }

    button.addEventListener("pointerdown", function (e) {
      if (button.disabled || e.button !== 0) return;
      if (!shouldHold()) return;
      e.preventDefault();
      reset();
      active = true;
      button.classList.add("hold-active");
      timer = setTimeout(function () {
        timer = 0;
        ready = true;
        button.classList.remove("hold-active");
        button.classList.add("hold-ready");
      }, DUR);
    });

    button.addEventListener("pointerup", function () {
      if (!shouldHold()) {
        if (!button.disabled) onConfirm(false);
        return;
      }
      var wasReady = ready;
      reset();
      if (wasReady && !button.disabled) onConfirm(true);
    });

    button.addEventListener("keydown", function (e) {
      if (button.disabled || e.repeat) return;
      if (e.key !== " " && e.key !== "Enter") return;
      if (!shouldHold()) return;
      e.preventDefault();
      if (active) return;
      reset();
      active = true;
      button.classList.add("hold-active");
      timer = setTimeout(function () {
        timer = 0;
        ready = true;
        button.classList.remove("hold-active");
        button.classList.add("hold-ready");
      }, DUR);
    });

    button.addEventListener("keyup", function (e) {
      if (e.key !== " " && e.key !== "Enter") return;
      if (!shouldHold()) return;
      var wasReady = ready;
      reset();
      if (wasReady && !button.disabled) onConfirm(true);
    });

    button.addEventListener("pointerleave", reset);
    button.addEventListener("pointercancel", reset);
    button.addEventListener("blur", reset);
    button.addEventListener("click", function () {
      if (!shouldHold() && !active && !button.disabled) onConfirm(false);
    });
  }

  function modelMeta(harnessKey, modelId) {
    var cfg = NATIVE_MAP[harnessKey] || NATIVE_MAP.claude;
    for (var i = 0; i < cfg.models.length; i++) {
      if (cfg.models[i].id === modelId) return cfg.models[i];
    }
    return null;
  }

  function effortsForSelection(harnessKey, modelId) {
    var cfg = NATIVE_MAP[harnessKey] || NATIVE_MAP.claude;
    var m = modelId ? modelMeta(harnessKey, modelId) : null;
    if (m && Array.isArray(m.efforts)) return m.efforts.slice();
    return (cfg.efforts || []).slice();
  }

  function fuzzyMatch(text, query) {
    var q = String(query || "").toLowerCase().replace(/\s+/g, "");
    if (!q) return { score: 0, indices: [] };
    var s = String(text || "").toLowerCase();
    var at = -1, score = 0, run = 0, indices = [];
    for (var i = 0; i < q.length; i++) {
      var j = s.indexOf(q[i], at + 1);
      if (j < 0) return null;
      run = j === at + 1 ? run + 1 : 0;
      score += 1 + run * 2 + (j === 0 || /[^a-z0-9]/.test(s[j - 1]) ? 3 : 0);
      indices.push(j);
      at = j;
    }
    return { score: score - s.length / 100, indices: indices };
  }

  function appendHighlightedText(parent, text, indices) {
    var str = String(text || "");
    if (!indices || !indices.length) {
      parent.appendChild(document.createTextNode(str));
      return;
    }
    var markSet = Object.create(null);
    indices.forEach(function (idx) { markSet[idx] = true; });
    var buf = "", inMark = false;
    function flush() {
      if (!buf) return;
      if (inMark) parent.appendChild(el("mark", "rm-fuzzy-hit", buf));
      else parent.appendChild(document.createTextNode(buf));
      buf = "";
    }
    for (var i = 0; i < str.length; i++) {
      var m = !!markSet[i];
      if (m !== inMark) {
        flush();
        inMark = m;
      }
      buf += str[i];
    }
    flush();
  }

  function buildFuzzyModelField(opts) {
    var field = el("div", "rm-field");
    var lblRow = field.appendChild(el("div", "rm-flbl-row"));
    var lblL = lblRow.appendChild(el("div", "rm-flbl-l"));
    lblL.appendChild(el("span", "rm-flbl", "모델"));
    if (opts.tagText) lblRow.appendChild(el("span", "rm-model-tag", opts.tagText));

    var cb = field.appendChild(el("div", "rm-model-cb"));
    var curMeta = opts.value ? modelMeta(opts.harness, opts.value) : null;

    var trig = cb.appendChild(btn("rm-model-trig"));
    trig.disabled = !!opts.disabled;
    trig.setAttribute("aria-haspopup", "listbox");
    trig.setAttribute("aria-expanded", String(!!modelDropOpen && !opts.disabled));
    trig.setAttribute("aria-label", "모델 선택");
    trig.appendChild(el("span", "rm-model-trig-name" + (!opts.value ? " is-default" : ""), opts.value || "기본값"));
    if (curMeta && curMeta.sub) {
      trig.appendChild(el("span", "rm-model-trig-sub", curMeta.sub));
    } else if (!opts.value) {
      trig.appendChild(el("span", "rm-model-trig-sub", "하네스 기본"));
    }
    trig.appendChild(icon("chev", "rm-model-chev"));

    var pop = cb.appendChild(el("div", "rm-model-pop"));
    pop.hidden = !modelDropOpen || !!opts.disabled;

    var searchWrap = pop.appendChild(el("div", "rm-model-search-wrap"));
    searchWrap.appendChild(icon("search"));
    var searchIn = searchWrap.appendChild(el("input", "rm-model-search"));
    searchIn.type = "text";
    searchIn.autocomplete = "off";
    searchIn.spellcheck = false;
    searchIn.placeholder = "모델 검색…";
    searchIn.setAttribute("aria-label", "모델 검색");
    searchIn.value = modelSearchQuery;

    var list = pop.appendChild(el("ul", "rm-model-list"));
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", "모델 목록");

    var cfg = NATIVE_MAP[opts.harness] || NATIVE_MAP.claude;
    function getItems() {
      var raw = [];
      if (opts.harness !== "werk") {
        raw.push({ id: "", label: "기본값", sub: "하네스 기본 모델", isDefault: true });
      }
      (cfg.models || []).forEach(function (m) {
        raw.push({ id: m.id, label: m.id, sub: m.sub || "", isDefault: false });
      });
      var q = modelSearchQuery.trim();
      if (!q) {
        return raw.map(function (it) { return { item: it, indices: [] }; });
      }
      var scored = [];
      raw.forEach(function (it, idx) {
        var mId = fuzzyMatch(it.label, q);
        if (mId) {
          scored.push({ item: it, indices: mId.indices, score: mId.score + 10, idx: idx });
        } else if (it.sub) {
          var mSub = fuzzyMatch(it.sub, q);
          if (mSub) scored.push({ item: it, indices: [], score: mSub.score, idx: idx });
        }
      });
      scored.sort(function (a, b) { return b.score - a.score || a.idx - b.idx; });
      return scored;
    }

    var renderedEntries = [];
    function renderOptions() {
      list.textContent = "";
      renderedEntries = getItems();
      if (!renderedEntries.length) {
        list.appendChild(el("li", "rm-model-empty", "일치하는 모델이 없습니다."));
        return;
      }
      if (modelHiIdx >= renderedEntries.length) modelHiIdx = renderedEntries.length - 1;
      renderedEntries.forEach(function (entry, idx) {
        var it = entry.item;
        var selected = it.id === (opts.value || "");
        var li = list.appendChild(el("li", "rm-model-opt" + (idx === modelHiIdx ? " is-hi" : "")));
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", String(selected));
        li.setAttribute("data-model-id", it.id);
        var nm = li.appendChild(el("span", "rm-model-opt-name" + (it.isDefault ? " is-default" : "")));
        if (entry.indices.length) appendHighlightedText(nm, it.label, entry.indices);
        else nm.textContent = it.label;
        if (it.sub) li.appendChild(el("small", "rm-model-opt-sub", it.sub));
        if (selected) li.appendChild(icon("check", "rm-model-chk"));
        li.addEventListener("mousedown", function (e) {
          e.preventDefault();
          e.stopPropagation();
          pickEntry(it.id);
        });
      });
    }

    function pickEntry(modelId) {
      modelDropOpen = false;
      modelSearchQuery = "";
      modelHiIdx = -1;
      opts.onPick(modelId);
    }

    renderOptions();

    cb.addEventListener("click", function (e) {
      e.stopPropagation();
    });

    trig.addEventListener("click", function (e) {
      e.stopPropagation();
      if (opts.disabled) return;
      modelDropOpen = !modelDropOpen;
      modelSearchQuery = "";
      modelHiIdx = -1;
      renderAll();
      if (modelDropOpen) {
        setTimeout(function () {
          var inp = document.querySelector(".rm-model-pop:not([hidden]) .rm-model-search");
          if (inp && inp.focus) inp.focus();
        }, 0);
      }
    });

    searchIn.addEventListener("input", function () {
      modelSearchQuery = searchIn.value;
      modelHiIdx = -1;
      renderOptions();
    });

    searchIn.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown") {
        e.preventDefault();
        if (!renderedEntries.length) return;
        modelHiIdx = modelHiIdx < 0 ? 0 : (modelHiIdx + 1) % renderedEntries.length;
        renderOptions();
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        if (!renderedEntries.length) return;
        modelHiIdx = modelHiIdx <= 0 ? renderedEntries.length - 1 : modelHiIdx - 1;
        renderOptions();
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (renderedEntries.length) {
          var targetIdx = modelHiIdx >= 0 ? modelHiIdx : 0;
          pickEntry(renderedEntries[targetIdx].item.id);
        }
      } else if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        modelDropOpen = false;
        modelSearchQuery = "";
        modelHiIdx = -1;
        renderAll();
      }
    });

    return field;
  }

  function buildEffortField(opts) {
    var levels = effortsForSelection(opts.harness, opts.model);
    var activeIdx = opts.value ? levels.indexOf(opts.value) : -1;
    var hasLevels = levels.length > 0;
    var isOff = !!opts.disabled || !hasLevels;

    var field = el("div", "rm-field");
    var lblRow = field.appendChild(el("div", "rm-flbl-row"));
    var lblL = lblRow.appendChild(el("div", "rm-flbl-l"));
    lblL.appendChild(el("span", "rm-flbl", "노력 수준"));
    var valText = !hasLevels ? "지원 안 함" : (activeIdx >= 0 ? levels[activeIdx] : (opts.value || "기본값"));
    lblL.appendChild(el("span", "rm-eff-val" + (activeIdx < 0 || !hasLevels ? " is-muted" : ""), valText));

    if (hasLevels && opts.value && !opts.disabled) {
      var rst = lblRow.appendChild(btn("rm-eff-rst", "기본값"));
      rst.setAttribute("aria-label", "노력 수준 기본값으로 되돌리기");
      rst.addEventListener("click", function () {
        opts.onPick("");
      });
    }

    var wrap = field.appendChild(el("div", "rm-eff-wrap"));
    var knob = wrap.appendChild(el("div", "rm-knob"));
    knob.setAttribute("role", "slider");
    knob.setAttribute("aria-label", "노력 수준");
    knob.setAttribute("aria-disabled", String(isOff));
    knob.tabIndex = isOff ? -1 : 0;
    knob.setAttribute("aria-valuemin", "0");
    knob.setAttribute("aria-valuemax", String(Math.max(0, levels.length - 1)));
    knob.setAttribute("aria-valuenow", String(Math.max(0, activeIdx)));
    knob.setAttribute("aria-valuetext", activeIdx >= 0 ? levels[activeIdx] : "기본값");
    if (isOff) knob.setAttribute("data-off", "true");

    var track = knob.appendChild(el("div", "rm-ktrack"));
    function pct(i, n) { return n < 2 ? 50 : (i / (n - 1)) * 100; }

    var thumbEl = null;
    if (hasLevels) {
      levels.forEach(function (lv, i) {
        var dot = track.appendChild(el("span", "rm-kdot" + (i === activeIdx ? " on" : "")));
        dot.style.left = pct(i, levels.length) + "%";
        dot.setAttribute("data-effort", lv);
        dot.setAttribute("data-idx", String(i));
        dot.title = lv;
      });
      if (activeIdx >= 0) {
        thumbEl = track.appendChild(el("span", "rm-kthumb"));
        thumbEl.style.left = pct(activeIdx, levels.length) + "%";
      }

      var stops = wrap.appendChild(el("div", "rm-eff-stops"));
      levels.forEach(function (lv, i) {
        var sb = stops.appendChild(btn("rm-eff-stop" + (i === activeIdx ? " is-active" : ""), lv));
        sb.disabled = !!opts.disabled;
        sb.setAttribute("data-effort-stop", lv);
        sb.addEventListener("click", function () {
          if (!opts.disabled) opts.onPick(lv);
        });
      });

      var dragIdx = -1;
      function idxFromPointer(e) {
        var dotEl = e.target && e.target.closest ? e.target.closest(".rm-kdot") : null;
        if (dotEl) {
          var di = Number(dotEl.getAttribute("data-idx"));
          if (!isNaN(di)) return di;
        }
        var r = track.getBoundingClientRect ? track.getBoundingClientRect() : { left: 0, width: 0 };
        if (!r || !r.width) return activeIdx >= 0 ? activeIdx : 0;
        return Math.round(Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * (levels.length - 1));
      }

      function previewStop(i) {
        var dots = track.querySelectorAll(".rm-kdot");
        dots.forEach(function (d, j) { d.classList.toggle("on", j === i); });
        if (!thumbEl) {
          thumbEl = track.appendChild(el("span", "rm-kthumb"));
        }
        thumbEl.style.left = pct(i, levels.length) + "%";
      }

      knob.addEventListener("pointerdown", function (e) {
        if (isOff || (e && e.button)) return;
        dragIdx = idxFromPointer(e);
        if (knob.setPointerCapture && e.pointerId != null) {
          try { knob.setPointerCapture(e.pointerId); } catch (_) {}
        }
        previewStop(dragIdx);
        if (e.preventDefault) e.preventDefault();
        if (knob.focus) knob.focus({ preventScroll: true });
      });

      knob.addEventListener("pointermove", function (e) {
        if (dragIdx < 0) return;
        var next = idxFromPointer(e);
        if (next !== dragIdx) {
          dragIdx = next;
          previewStop(next);
        }
      });

      knob.addEventListener("pointerup", function () {
        if (dragIdx < 0) return;
        var picked = levels[dragIdx];
        dragIdx = -1;
        opts.onPick(picked);
      });

      knob.addEventListener("pointercancel", function () {
        if (dragIdx < 0) return;
        dragIdx = -1;
        renderAll();
      });

      knob.addEventListener("keydown", function (e) {
        if (isOff) return;
        var n = levels.length, cur = activeIdx, next = cur;
        if (e.key === "ArrowRight" || e.key === "ArrowUp") next = cur < 0 ? 0 : Math.min(n - 1, cur + 1);
        else if (e.key === "ArrowLeft" || e.key === "ArrowDown") next = cur < 0 ? 0 : Math.max(0, cur - 1);
        else if (e.key === "Home") next = 0;
        else if (e.key === "End") next = n - 1;
        else if (e.key === "Backspace" || e.key === "Delete") {
          e.preventDefault();
          if (opts.value) opts.onPick("");
          return;
        } else return;
        e.preventDefault();
        if (next !== cur) opts.onPick(levels[next]);
      });
    } else {
      wrap.appendChild(el("span", "rm-eff-none", "이 모델은 노력 수준 설정을 지원하지 않습니다."));
    }

    return field;
  }

  function permLabel(lvl) {
    var found = PERM_LEVELS.filter(function (x) { return x.key === lvl; })[0];
    return found ? found.label : "기본";
  }

  function evidenceLabel(ev) {
    if (ev === "partial") return "부분";
    if (ev === "advisory") return "권고";
    if (ev === "mismatch") return "불일치";
    return "관측 대기";
  }

  function statusSummary(st) {
    if (st.hidden) return { cls: "idle", txt: "보관됨" };
    if (st.mcpBroken) return { cls: "warn", txt: "MCP 오류" };
    if (st.isChild) return { cls: "child", txt: st.processRunning ? "하위 · 실행 중" : "하위 · 읽기 전용" };
    if (st.processRunning) return { cls: "", txt: "실행 중" };
    return { cls: "idle", txt: "휴면" };
  }

  /* ===== LEFT COLUMN: Identity + Generic Actions + Lifecycle/Danger ===== */
  function renderLeftColumn(st) {
    var col = el("div", "rm-col-act");
    var hm = harnessMeta(st.harness);
    var stat = statusSummary(st);

    // 1. Compact Session Identity Mini-Header
    var idHead = col.appendChild(el("div", "rm-id-head"));
    var idTop = idHead.appendChild(el("div", "rm-id-top"));
    var badge = idTop.appendChild(el("span", "rm-id-badge" + (st.mcpBroken ? " warn" : (!st.processRunning ? " ended" : "")), hm.code));
    badge.title = hm.label;

    if (renaming) {
      var inp = idTop.appendChild(el("input", "rm-id-rename"));
      inp.type = "text";
      inp.value = st.sessionName;
      inp.setAttribute("aria-label", "세션 이름 입력");
      setTimeout(function () { inp.focus(); inp.select(); }, 0);
      inp.addEventListener("keydown", function (e) {
        if (e.key === "Enter") {
          var v = inp.value.trim();
          if (v) st.sessionName = v;
          renaming = false;
          showToast("이름이 변경되었습니다.");
          renderAll();
        } else if (e.key === "Escape") {
          renaming = false;
          renderAll();
        }
      });
      inp.addEventListener("blur", function () {
        renaming = false;
        renderAll();
      });
    } else {
      idTop.appendChild(el("span", "rm-id-title", st.sessionName));
    }

    var idMeta = idHead.appendChild(el("div", "rm-id-meta"));
    idMeta.appendChild(el("span", "rm-status-pill " + stat.cls, stat.txt));
    idMeta.appendChild(el("span", "rm-id-rid", st.replyId));

    // 2. Generic Row Actions
    var actGrp = col.appendChild(el("div", "rm-act-group"));
    actGrp.appendChild(el("div", "rm-sec-lbl", "액션"));

    var bRen = actGrp.appendChild(btn("rm-item"));
    bRen.appendChild(icon("pencil"));
    bRen.appendChild(el("span", "rm-t", "이름 변경"));
    bRen.addEventListener("click", function () {
      renaming = true;
      renderAll();
    });

    var bCopy = actGrp.appendChild(btn("rm-item"));
    bCopy.appendChild(icon(copiedFlash ? "check" : "copy"));
    bCopy.appendChild(el("span", "rm-t", "주소 복사"));
    if (copiedFlash) bCopy.appendChild(el("span", "rm-tag-ok", "복사됨"));
    bCopy.addEventListener("click", function () {
      copiedFlash = true;
      showToast("복사됨: " + st.replyId + "@worktree");
      renderAll();
      setTimeout(function () {
        copiedFlash = false;
        renderAll();
      }, 1200);
    });

    var bStar = actGrp.appendChild(btn("rm-item"));
    bStar.setAttribute("data-star", String(!!st.starred));
    bStar.appendChild(icon("pin", "rm-star"));
    bStar.appendChild(el("span", "rm-t", st.starred ? "즐겨찾기 해제" : "즐겨찾기"));
    bStar.addEventListener("click", function () {
      st.starred = !st.starred;
      showToast(st.starred ? "즐겨찾기에 추가했습니다." : "즐겨찾기를 해제했습니다.");
      renderAll();
    });

    if (st.processRunning || !st.revive) {
      var bUnder = actGrp.appendChild(btn("rm-item"));
      bUnder.appendChild(icon("swap"));
      bUnder.appendChild(el("span", "rm-t", "하위로 이동"));
      bUnder.appendChild(icon("chev", "rm-chev"));
      if (!st.canMoveUnder || !st.moveTargets.length) {
        bUnder.setAttribute("aria-disabled", "true");
        bUnder.title = "아래로 옮길 세션이 없음";
      } else {
        bUnder.setAttribute("aria-expanded", String(!!st.moveOpen));
        bUnder.addEventListener("click", function () {
          st.moveOpen = !st.moveOpen;
          renderAll();
        });
      }

      if (st.canMoveUnder && st.moveTargets.length && st.moveOpen) {
        var sub = actGrp.appendChild(el("div", "rm-sub"));
        st.moveTargets.forEach(function (t) {
          var sb = sub.appendChild(btn("rm-item"));
          sb.appendChild(el("span", "rm-t", t.name));
          sb.appendChild(el("span", "rm-sub-id", t.id));
          sb.addEventListener("click", function () {
            st.moveOpen = false;
            showToast(t.name + " 아래로 이동");
            renderAll();
          });
        });
      }
    }

    if (st.isChild) {
      var bDet = actGrp.appendChild(btn("rm-item"));
      bDet.appendChild(icon("back"));
      bDet.appendChild(el("span", "rm-t", "분리"));
      bDet.title = "상위 세션에서 분리";
      bDet.addEventListener("click", function () {
        st.isChild = false;
        showToast("상위 세션에서 분리되었습니다.");
        renderAll();
      });
    }

    if (st.revive) {
      var bRev = actGrp.appendChild(btn("rm-item rm-revive"));
      bRev.appendChild(icon("reload"));
      bRev.appendChild(el("span", "rm-t", st.revive === "takeover" ? "이어받기" : "복구/재개"));
      bRev.addEventListener("click", function () {
        st.revive = "";
        st.hidden = false;
        st.processRunning = true;
        showToast("세션을 다시 열었습니다.");
        renderAll();
      });
    }

    // 3. Bottom Lifecycle & Danger Section
    var life = col.appendChild(el("div", "rm-life"));
    life.appendChild(el("div", "rm-sec-lbl", "세션 제어"));

    // Restart (shown only when MCP broken)
    if (st.mcpBroken) {
      var resBtn = life.appendChild(btn("rm-lbtn warn"));
      resBtn.appendChild(icon("reload"));
      resBtn.appendChild(el("span", "rm-lbtn-lbl", "재시작"));
      resBtn.appendChild(el("span", "rm-lbtn-hint", "MCP: " + st.mcpBroken));
      resBtn.title = "MCP 끊김(" + st.mcpBroken + ")을 복구하기 위해 프로세스를 재시작합니다.";
      resBtn.addEventListener("click", function () {
        st.mcpBroken = "";
        st.dcPending = false;
        st.convPending = false;
        showToast("MCP 재연결을 위해 세션을 재시작했습니다.");
        renderAll();
      });
    }

    // Stop (safe-stop moon click vs unsafe 1.5s hold red progress bar)
    var unsafeStop = st.processRunning && !st.safeStop;
    var stopBtn = life.appendChild(btn("rm-lbtn rm-hold" + (unsafeStop ? " danger" : "")));
    stopBtn.disabled = !st.processRunning;
    stopBtn.appendChild(icon(st.processRunning && st.safeStop ? "moon" : "stop"));
    stopBtn.appendChild(el("span", "rm-lbtn-lbl", "중지"));
    stopBtn.appendChild(el("span", "rm-lbtn-hint", !st.processRunning ? "실행 안 됨" : st.safeStop ? "즉시 실행" : "1.5초 누르기"));
    stopBtn.appendChild(el("span", "rm-lbtn-ready", "놓으면 중지"));
    applyHoldConfirm(stopBtn, function () { return unsafeStop; }, function () {
      st.processRunning = false;
      st.dcPending = false;
      st.convPending = false;
      showToast("세션을 중지했습니다.");
      renderAll();
    });

    // Archive / Unarchive (hidden for child)
    if (!st.isChild) {
      var archBtn = life.appendChild(btn("rm-lbtn rm-hold"));
      archBtn.appendChild(icon(st.hidden ? "archive-restore" : "archive"));
      archBtn.appendChild(el("span", "rm-lbtn-lbl", st.hidden ? "보관 해제" : "보관"));
      archBtn.appendChild(el("span", "rm-lbtn-hint", st.hidden ? "즉시 실행" : "1.5초 누르기"));
      archBtn.appendChild(el("span", "rm-lbtn-ready", "놓으면 보관"));
      applyHoldConfirm(archBtn, function () { return !st.hidden; }, function () {
        st.hidden = !st.hidden;
        if (st.hidden) {
          st.processRunning = false;
          st.revive = "reopen";
        }
        showToast(st.hidden ? "세션을 보관했습니다." : "보관을 해제했습니다.");
        renderAll();
      });
    }

    // Close (1.5s hold red)
    var closeBtn = life.appendChild(btn("rm-lbtn rm-hold danger"));
    closeBtn.appendChild(icon("power"));
    closeBtn.appendChild(el("span", "rm-lbtn-lbl", "닫기"));
    closeBtn.appendChild(el("span", "rm-lbtn-hint", "1.5초 누르기"));
    closeBtn.appendChild(el("span", "rm-lbtn-ready", "놓으면 닫기"));
    closeBtn.title = "대화와 프로세스를 종료합니다 (1.5초 길게 눌러 실행)";
    applyHoldConfirm(closeBtn, function () { return true; }, function () {
      st.processRunning = false;
      st.revive = "reopen";
      showToast("세션을 닫았습니다.");
      renderAll();
    });

    return col;
  }

  /* ===== RIGHT COLUMN: Unified Hero Card + Permission + Toggles ===== */
  function renderRightColumn(st) {
    var col = el("div", "rm-col-setup");
    var cfg = NATIVE_MAP[st.harness] || NATIVE_MAP.claude;
    var isLead = !st.isChild;
    var hm = harnessMeta(st.harness);
    var hasTarget = isLead && !!st.hsTarget && st.hsTarget !== st.harness && !!NATIVE_MAP[st.hsTarget];
    var activeHarness = hasTarget ? st.hsTarget : st.harness;
    var activeModel = hasTarget ? st.hsModel : st.model;
    var activeEffort = hasTarget ? st.hsEffort : st.effort;
    var targetMeta = hasTarget ? harnessMeta(st.hsTarget) : null;

    // 1. Unified Top Hero Card (Model & Effort <-> Harness Switch)
    var hsCard = col.appendChild(el("div", "rm-card rm-hs-card" + (hasTarget ? " has-target" : "")));
    var hsHd = hsCard.appendChild(el("div", "rm-card-hd"));
    var hsTitle = hsHd.appendChild(el("div", "rm-card-title"));
    hsTitle.appendChild(el("span", null, hasTarget ? "하네스 전환" : "모델 · 추론 강도"));
    hsTitle.appendChild(createHelpTip(
      hasTarget
        ? "체크포인트 핸드오프로 다른 하네스에서 세션을 이어갑니다. 세션 ID, 대화 기록, 보드 상태가 유지됩니다."
        : "현재 하네스의 모델과 노력 수준을 변경합니다. 변경 사항은 다음 턴부터 적용됩니다.",
      true
    ));
    if (hasTarget && targetMeta) {
      hsHd.appendChild(el("span", "rm-hs-cur is-switch", hm.label + " → " + targetMeta.label));
    } else {
      hsHd.appendChild(el("span", "rm-hs-cur", hm.label));
    }

    // 5-Pill Harness Bar (Lead only; current harness uses soft background tint, no "현재" text)
    if (isLead) {
      var hsBar = hsCard.appendChild(el("div", "rm-hs-bar"));
      hsBar.setAttribute("role", "radiogroup");
      hsBar.setAttribute("aria-label", "하네스 선택");
      HARNESSES.forEach(function (h) {
        var isCur = h.key === st.harness;
        var isSelected = activeHarness === h.key;
        var pill = hsBar.appendChild(btn("rm-hs-pill" + (isCur ? " is-current" : ""), h.label));
        pill.setAttribute("role", "radio");
        pill.setAttribute("aria-checked", String(isSelected));
        pill.title = isCur ? "현재 실행 중인 하네스 (" + h.label + ")" : h.label + "(으)로 전환 선택";
        pill.addEventListener("click", function () {
          if (st.hsSwitching) return;
          modelDropOpen = false;
          modelSearchQuery = "";
          modelHiIdx = -1;
          if (isCur) {
            if (!st.hsTarget) return;
            st.hsTarget = "";
            st.hsModel = "";
            st.hsEffort = "";
          } else {
            st.hsTarget = h.key;
            var tCfg = NATIVE_MAP[h.key];
            var firstModel = tCfg && tCfg.models && tCfg.models[0] ? tCfg.models[0].id : "";
            var tEfforts = effortsForSelection(h.key, firstModel);
            st.hsModel = firstModel;
            st.hsEffort = tEfforts.length ? tEfforts[Math.min(2, tEfforts.length - 1)] : "";
          }
          renderAll();
        });
      });
    }

    // Stacked 2 Vertical Full-Width Rows: Model (Fuzzy Dropdown) + Effort (Knob Track)
    var heroStack = hsCard.appendChild(el("div", "rm-hero-stack"));

    heroStack.appendChild(buildFuzzyModelField({
      harness: activeHarness,
      value: activeModel,
      disabled: st.hsSwitching,
      tagText: hasTarget ? "대상 모델" : "",
      onPick: function (nextModel) {
        var nextEfforts = effortsForSelection(activeHarness, nextModel);
        if (hasTarget) {
          st.hsModel = nextModel;
          if (!nextEfforts.length) st.hsEffort = "";
          else if (st.hsEffort && nextEfforts.indexOf(st.hsEffort) < 0) st.hsEffort = nextEfforts[nextEfforts.length - 1];
          showToast("대상 모델 선택: " + (nextModel || "기본값"));
        } else {
          st.model = nextModel;
          if (!nextEfforts.length) st.effort = "";
          else if (st.effort && nextEfforts.indexOf(st.effort) < 0) st.effort = nextEfforts[nextEfforts.length - 1];
          showToast("모델 적용 (다음 턴): " + (nextModel || "기본값"));
        }
        renderAll();
      }
    }));

    heroStack.appendChild(buildEffortField({
      harness: activeHarness,
      model: activeModel,
      value: activeEffort,
      disabled: st.hsSwitching,
      onPick: function (nextEffort) {
        if (hasTarget) {
          st.hsEffort = nextEffort;
          showToast("대상 노력 수준: " + (nextEffort || "기본값"));
        } else {
          st.effort = nextEffort;
          showToast("노력 수준 적용 (다음 턴): " + (nextEffort || "기본값"));
        }
        renderAll();
      }
    }));

    // Dynamic Footer: Subtle auto-apply cue when current harness selected, OR Switch CTA when switching
    if (hasTarget && targetMeta) {
      var hsFoot = hsCard.appendChild(el("div", "rm-hs-foot"));
      var flowTxt = hsFoot.appendChild(el("span", "rm-hs-flow"));
      flowTxt.appendChild(document.createTextNode(hm.label + " → "));
      flowTxt.appendChild(el("b", null, targetMeta.label));
      flowTxt.appendChild(document.createTextNode(" · " + (activeModel || "기본값") + (activeEffort ? " · " + activeEffort : "")));

      var hsGo = hsFoot.appendChild(btn("rm-hs-go", st.hsSwitching ? "전환 중…" : "하네스 전환"));
      hsGo.disabled = st.hsSwitching;
      hsGo.addEventListener("click", function () {
        if (!st.hsTarget || st.hsSwitching) return;
        st.hsSwitching = true;
        renderAll();
        setTimeout(function () {
          var nextHarness = st.hsTarget;
          var nextCfg = NATIVE_MAP[nextHarness] || NATIVE_MAP.claude;
          var fallbackModel = nextCfg.models && nextCfg.models[0] ? nextCfg.models[0].id : "";
          var nextEfforts = effortsForSelection(nextHarness, st.hsModel || fallbackModel);
          st.harness = nextHarness;
          st.model = st.hsModel || fallbackModel;
          st.effort = nextEfforts.length ? (st.hsEffort || nextEfforts[0]) : "";
          st.nativeMode = nextCfg.map[st.permLevel] || nextCfg.modes[0] || "default";
          st.activeMode = st.processRunning ? st.nativeMode : "";
          st.hsTarget = "";
          st.hsModel = "";
          st.hsEffort = "";
          st.hsSwitching = false;
          showToast("하네스를 " + harnessMeta(nextHarness).label + "(으)로 전환했습니다.");
          renderAll();
        }, 550);
      });
    } else {
      var cue = hsCard.appendChild(el("div", "rm-hero-cue"));
      cue.appendChild(el("span", "rm-hero-cue-dot"));
      cue.appendChild(el("span", null, "모델·노력 수준 변경 시 다음 턴부터 자동 적용됨"));
    }

    if (!isLead) {
      var ro = col.appendChild(el("div", "rm-readonly-note"));
      ro.appendChild(icon("lock"));
      ro.appendChild(el("span", null, "하위 에이전트는 하네스 전환, 권한, MCP 토글을 변경할 수 없습니다."));
    }

    // 3. Compressed Permission Row Card
    if (isLead) {
      var permCard = col.appendChild(el("div", "rm-card"));
      var permRow = permCard.appendChild(el("div", "rm-perm-row"));

      var pLbl = permRow.appendChild(el("span", "rm-perm-lbl"));
      pLbl.appendChild(el("span", null, "권한"));
      pLbl.appendChild(createHelpTip("세션의 파일·셸 접근 수준을 지정합니다. 낮추기는 유지되며 전체(바이패스)는 확인 후 적용됩니다.", true));

      var pSelWrap = permRow.appendChild(el("div", "rm-sel-wrap compact"));
      if (!st.permSupported) pSelWrap.setAttribute("data-off", "true");
      var pSel = pSelWrap.appendChild(el("select", "rm-sel sans"));
      pSel.setAttribute("aria-label", "권한 수준 선택");
      pSel.disabled = !st.permSupported;
      PERM_LEVELS.forEach(function (lvl) {
        var o = el("option", null, lvl.label);
        o.value = lvl.key;
        pSel.appendChild(o);
      });
      var effectiveLvl = st.permSource === "explicit" ? st.permLevel : (st.derivedLevel || "");
      pSel.value = st.permSource === "explicit" ? st.permLevel : "";
      pSelWrap.appendChild(icon("chev", "rm-sel-chev"));
      pSel.addEventListener("change", function () {
        st.permSource = "explicit";
        st.permLevel = pSel.value;
        st.derivedLevel = "";
        var mapped = cfg.map[pSel.value];
        if (mapped) {
          st.nativeMode = mapped;
          st.activeMode = st.processRunning ? mapped : "";
        }
        st.evidence = pSel.value === "read-only" ? "partial" : "advisory";
        showToast("권한 변경: " + permLabel(pSel.value));
        renderAll();
      });

      // Subtle Status Pill
      var pillInfo = st.permSource === "derived"
        ? { cls: "derived", txt: "파생" }
        : effectiveLvl === "full"
          ? { cls: "bypass", txt: "바이패스" }
          : effectiveLvl
            ? { cls: "applied", txt: "적용됨" }
            : { cls: "", txt: "기본값" };
      permRow.appendChild(el("span", "rm-perm-pill " + pillInfo.cls, pillInfo.txt));

      // Quiet Advanced Disclosure Toggle
      if (cfg.modes.length) {
        var advBtn = permRow.appendChild(btn("rm-adv-btn"));
        advBtn.setAttribute("aria-expanded", String(!!st.advOpen));
        advBtn.appendChild(el("span", null, "고급"));
        advBtn.appendChild(el("span", "rm-ar", "▾"));
        advBtn.addEventListener("click", function () {
          st.advOpen = !st.advOpen;
          renderAll();
        });
      }

      if (st.advOpen && cfg.modes.length) {
        var ownedMode = st.permSupported && st.permSource === "explicit" && st.permLevel ? (cfg.map[st.permLevel] || "") : "";
        var advTray = permCard.appendChild(el("div", "rm-perm-adv"));
        var advHd = advTray.appendChild(el("div", "rm-perm-adv-hd"));
        advHd.appendChild(el("span", null, "네이티브 모드 · " + hm.label + " · 근거: " + evidenceLabel(st.evidence)));
        advHd.appendChild(el("span", "rm-own-badge", ownedMode ? "권한 수준이 결정" : "직접 선택 가능"));

        var cap = advTray.appendChild(el("div", "rm-cap"));
        cfg.modes.forEach(function (m) {
          var isDng = m === "bypassPermissions" || m === "danger-full-access" || m === "bypass";
          var mb = cap.appendChild(btn(isDng ? "dng" : "", m));
          var curNative = ownedMode || st.nativeMode;
          mb.setAttribute("aria-checked", String(m === curNative));
          mb.disabled = !!ownedMode;
          mb.addEventListener("click", function () {
            if (mb.disabled) return;
            st.nativeMode = m;
            st.activeMode = st.processRunning ? m : "";
            showToast("네이티브 모드: " + m);
            renderAll();
          });
        });
      }
    }

    // 4. Compressed Single-Line Toggle Rows with [?] Hover Tooltips
    if (isLead) {
      var togCard = col.appendChild(el("div", "rm-card rm-tog-card"));

      if (st.dcSupported) {
        togCard.appendChild(buildToggleBlock({
          title: "대시보드 제어 MCP",
          tip: "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다. 변경 작업은 원클릭 승인이 필요합니다.",
          checked: !!st.dcEnabled,
          pending: !!st.dcPending,
          pendingText: st.dcEnabled ? "재시작 후 도구 활성화" : "재시작 후 목록에서 제거",
          processRunning: st.processRunning,
          onToggle: function () {
            st.dcEnabled = !st.dcEnabled;
            st.dcPending = st.processRunning;
            renderAll();
          },
          onStopNow: function () {
            st.processRunning = false;
            st.dcPending = false;
            st.convPending = false;
            showToast("세션을 중지했습니다.");
            renderAll();
          }
        }));
      }

      togCard.appendChild(buildToggleBlock({
        title: "전체 대화 기록 접근",
        tip: "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다.",
        checked: !!st.convEnabled,
        pending: !!st.convPending,
        pendingText: "스키마 반영을 위해 중지 필요",
        processRunning: st.processRunning,
        onToggle: function () {
          st.convEnabled = !st.convEnabled;
          st.convPending = st.processRunning;
          renderAll();
        },
        onStopNow: function () {
          st.processRunning = false;
          st.dcPending = false;
          st.convPending = false;
          showToast("세션을 중지했습니다.");
          renderAll();
        }
      }));
    }

    return col;
  }

  function buildToggleBlock(opts) {
    var blk = el("div", "rm-tog-blk");
    var row = blk.appendChild(el("div", "rm-tog-row"));
    var left = row.appendChild(el("div", "rm-tog-left"));
    left.appendChild(el("span", "rm-tog-title", opts.title));
    left.appendChild(createHelpTip(opts.tip, false));

    var sw = row.appendChild(btn("rm-sw"));
    sw.setAttribute("role", "switch");
    sw.setAttribute("aria-checked", String(!!opts.checked));
    sw.setAttribute("aria-label", opts.title);
    sw.appendChild(el("span", "rm-sw-state", opts.checked ? "켬" : "끔"));
    sw.appendChild(el("i"));
    sw.addEventListener("click", opts.onToggle);

    if (opts.pending) {
      var pend = blk.appendChild(el("div", "rm-pend-strip"));
      pend.appendChild(el("span", "rm-pend-badge", "재시작 필요"));
      pend.appendChild(el("span", "rm-pend-msg", opts.pendingText));
      var stopNow = pend.appendChild(btn("rm-pend-stop", "지금 중지"));
      stopNow.disabled = !opts.processRunning;
      stopNow.addEventListener("click", opts.onStopNow);
    }
    return blk;
  }

  function renderRedesignPopover(st, viewMode) {
    var pop = el("div", "rm-pop " + (viewMode === "mobile" ? "is-mobile" : "is-wide"));
    pop.appendChild(renderLeftColumn(st));
    pop.appendChild(renderRightColumn(st));
    return pop;
  }

  /* ===== BEFORE: Production Single-Column Reference ===== */
  function renderBeforePopover(st) {
    var pop = el("div", "rm-before");
    var list = pop.appendChild(el("div", "bf-list"));

    var items = [
      { ic: "pencil", t: "이름 바꾸기 (대시보드 표시용)" },
      { ic: "copy", t: "메일함 주소 복사" },
      { ic: "pin", t: st.starred ? "즐겨찾기 해제" : "즐겨찾기에 추가" },
      { ic: "", t: "다른 세션 아래로 이동", chev: true }
    ];
    if (st.isChild) items.push({ ic: "back", t: "상위 세션에서 분리" });
    if (st.revive) items.push({ ic: "", t: "다시 열기" });

    items.forEach(function (it) {
      var r = list.appendChild(el("div", "bf-rmi"));
      r.appendChild(it.ic ? icon(it.ic) : el("span", "i"));
      r.appendChild(el("span", null, it.t));
      if (it.chev) r.appendChild(icon("chev", "bf-go"));
    });

    var sess = pop.appendChild(el("div", "bf-sess"));
    sess.appendChild(el("div", "bf-hd", "대시보드가 실행하는 세션"));

    var pms = sess.appendChild(el("div", "bf-pmstate"));
    pms.appendChild(el("span", "bf-pmk", "의도"));
    pms.appendChild(el("span", null, permLabel(st.permLevel || st.derivedLevel) + (st.permSource === "explicit" ? " · 명시적 선택" : " · 추정")));
    pms.appendChild(el("span", "bf-pmk", "네이티브"));
    pms.appendChild(el("span", null, st.harness + " " + st.nativeMode));
    pms.appendChild(el("span", "bf-pmk", "근거"));
    pms.appendChild(el("span", null, evidenceLabel(st.evidence)));

    if (!st.isChild && st.dcSupported) {
      var dc = sess.appendChild(el("div", "bf-dc"));
      var dchd = dc.appendChild(el("div", "bf-dchd"));
      dchd.appendChild(el("span", null, "대시보드 제어 MCP"));
      var swm = dchd.appendChild(el("span", "bf-sw-mock"));
      swm.appendChild(el("i"));
      swm.appendChild(el("span", null, st.dcEnabled ? "켬" : "끔"));
      dc.appendChild(el("p", "bf-desc", "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다(변경 작업은 여전히 원클릭 승인이 필요합니다)."));
    }

    var opts = sess.appendChild(el("div", "bf-opts"));
    var r1 = opts.appendChild(el("div", "bf-row"));
    r1.appendChild(el("label", null, "모델"));
    r1.appendChild(el("span", "bf-sel", st.model || "기본값"));
    var r2 = opts.appendChild(el("div", "bf-row"));
    r2.appendChild(el("label", null, "권한 모드"));
    r2.appendChild(el("span", "bf-sel", st.nativeMode));
    var r3 = opts.appendChild(el("div", "bf-row"));
    r3.appendChild(el("label", null, "노력 수준"));
    r3.appendChild(el("span", "bf-sel", st.effort || "기본값"));

    if (!st.isChild) {
      var conv = sess.appendChild(el("div", "bf-conv"));
      var swc = conv.appendChild(el("span", "bf-sw-mock"));
      swc.appendChild(el("i"));
      swc.appendChild(el("span", null, "전체 대화 기록 접근 권한"));
      swc.style.fontWeight = "600";
      conv.appendChild(el("p", "bf-desc", "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다."));

      var hs = sess.appendChild(el("div", "bf-hs"));
      hs.appendChild(el("span", null, "▸ 하네스 전환"));
      hs.appendChild(el("span", "bf-cur", st.harness));
    }

    var acts = sess.appendChild(el("div", "bf-acts"));
    var bfActs = [
      { ic: st.processRunning && st.safeStop ? "moon" : "stop", cls: st.processRunning && !st.safeStop ? " danger" : "", t: "중지", sub: "프로세스를 끝냅니다. 다음 메시지나 메일이 오면 다시 시작합니다." }
    ];
    if (st.mcpBroken) {
      bfActs.push({ ic: "reload", cls: "", t: "재시작", sub: "MCP 끊김: " + st.mcpBroken + ". 새 프로세스에서 대화를 이어갑니다." });
    }
    if (!st.isChild) {
      bfActs.push({ ic: st.hidden ? "archive-restore" : "archive", cls: "", t: st.hidden ? "보관 해제" : "보관", sub: "레일에서 숨깁니다. · 길게 눌러 실행" });
    }
    bfActs.push({ ic: "power", cls: " danger", t: "삭제", sub: "대화와 프로세스를 종료합니다. · 길게 눌러 실행" });
    bfActs.forEach(function (a) {
      var row = acts.appendChild(el("div", "bf-act" + a.cls));
      row.appendChild(icon(a.ic));
      var b = row.appendChild(el("div"));
      b.appendChild(el("div", null, a.t));
      b.appendChild(el("div", "bf-act-sub", a.sub));
    });

    return pop;
  }

  var toastTimer = 0;
  function showToast(msg) {
    var t = document.getElementById("mk-toast");
    if (!t) return;
    t.textContent = msg;
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, 2200);
  }

  function renderRailSim() {
    var box = document.getElementById("mk-rail-sim");
    if (!box) return;
    box.textContent = "";

    var ws = box.appendChild(el("div", "mk-rail-ws"));
    ws.appendChild(icon("repo"));
    ws.appendChild(el("span", null, "devenv"));

    var wt = box.appendChild(el("div", "mk-rail-wt"));
    wt.appendChild(icon("branch"));
    wt.appendChild(el("span", null, "develop"));

    var rows = [
      { key: "active_lead", name: "ws-dashboard-redesign", h: "C", time: "2m", cur: currentStateKey === "active_lead" },
      { key: "harness_selected", name: "frontend-ts-migration", h: "C", time: "14m", cur: currentStateKey === "harness_selected" },
      { key: "warning_pending", name: "hotfix-daemon-ipc", h: "C", warn: true, time: "방금", cur: currentStateKey === "warning_pending" },
      { key: "child_and_ended", name: subVariantChild ? "sub-review-pass" : "archived-legacy-lead", h: subVariantChild ? "X" : "A", child: subVariantChild, ended: true, time: "1h", cur: currentStateKey === "child_and_ended" }
    ];

    rows.forEach(function (r) {
      var row = box.appendChild(el("div", "mk-rs" + (r.cur ? " cur" : "") + (r.child ? " child" : "") + (r.ended ? " archived" : "")));
      row.appendChild(el("span", "mk-hi" + (r.warn ? " warn" : "") + (r.ended ? " ended" : ""), r.h));
      row.appendChild(el("span", "mk-rid", r.name));
      row.appendChild(el("span", "mk-rtime", r.time));
      row.addEventListener("click", function () {
        selectState(r.key);
      });
    });

    var tip = box.appendChild(el("div", "mk-rail-tip"));
    tip.appendChild(el("b", null, "v3 인터랙션 가이드"));
    tip.appendChild(el("span", null, "• 상단 필에서 현재 하네스(모델·노력 직접 변경)와 다른 하네스(전환 모드)를 오갑니다."));
    tip.appendChild(el("span", null, "• 모델 버튼을 눌러 퍼지 검색·키보드 이동으로 모델을 고를 수 있습니다."));
    tip.appendChild(el("span", null, "• 노력 수준 트랙의 스톱을 클릭하거나 방향키로 강도를 조절할 수 있습니다."));

    if (currentStateKey === "child_and_ended") {
      var subToggle = box.appendChild(btn("mk-rail-subbtn", subVariantChild ? "보관됨/종료 리드 상태로 전환" : "하위 에이전트 상태로 돌아가기"));
      subToggle.addEventListener("click", function () {
        toggleChildOrArchived();
      });
    }
  }

  function toggleChildOrArchived() {
    subVariantChild = !subVariantChild;
    modelDropOpen = false;
    modelSearchQuery = "";
    modelHiIdx = -1;
    liveState = cloneState(STATE_PRESETS.child_and_ended);
    if (!subVariantChild) {
      liveState.isChild = false;
      liveState.sessionName = "archived-legacy-lead";
      liveState.harness = "agy";
      liveState.model = "gemini-4-neon";
      liveState.effort = "high";
      liveState.nativeMode = "bypass";
      liveState.activeMode = "";
      liveState.permSupported = true;
      liveState.permLevel = "full";
      liveState.dcSupported = true;
      liveState.dcEnabled = false;
      liveState.hidden = true;
      liveState.processRunning = false;
      liveState.revive = "reopen";
    }
    renderAll();
  }

  function renderPreview() {
    var stageGrid = document.getElementById("mk-stage-grid");
    var railSim = document.getElementById("mk-rail-sim");
    var previewCol = document.getElementById("mk-preview-col");
    if (!stageGrid || !previewCol) return;

    previewCol.textContent = "";
    var isCompare = currentView === "compare";
    stageGrid.classList.toggle("compare", isCompare);
    railSim.hidden = isCompare;

    if (isCompare) {
      var beforeCard = previewCol.appendChild(el("div", "mk-col-card"));
      var bfHd = beforeCard.appendChild(el("div", "mk-col-hd"));
      bfHd.appendChild(el("span", "mk-pill", "Before"));
      bfHd.appendChild(el("span", null, "기존 단일 열 (330px · 긴 설명 문단 + 접힌 하네스 전환)"));
      if (currentStateKey === "child_and_ended") {
        var cmpToggle = bfHd.appendChild(btn("mk-pill-btn", subVariantChild ? "보관됨 상태로 전환" : "하위 에이전트로 전환"));
        cmpToggle.addEventListener("click", toggleChildOrArchived);
      }
      beforeCard.appendChild(renderBeforePopover(liveState));

      var afterWideCard = previewCol.appendChild(el("div", "mk-col-card"));
      var afHd = afterWideCard.appendChild(el("div", "mk-col-hd"));
      afHd.appendChild(el("span", "mk-pill new", "After · v3 넓은 뷰"));
      afHd.appendChild(el("span", null, "2컬럼 통합 히어로 (644px · 퍼지 모델 검색 + 노력 수준 트랙)"));
      afterWideCard.appendChild(renderRedesignPopover(liveState, "wide"));
      return;
    }

    var card = previewCol.appendChild(el("div", "mk-col-card"));
    var hd = card.appendChild(el("div", "mk-col-hd"));
    hd.appendChild(el("span", "mk-pill new", currentView === "wide" ? "넓은 뷰 · 2컬럼 (644px)" : "모바일 뷰 · 1컬럼 (356px)"));
    hd.appendChild(el("span", null, STATE_PRESETS[currentStateKey].tabLabel));
    if (currentStateKey === "child_and_ended") {
      var hdToggle = hd.appendChild(btn("mk-pill-btn", subVariantChild ? "보관됨 상태로 전환" : "하위 에이전트로 전환"));
      hdToggle.addEventListener("click", toggleChildOrArchived);
    }
    card.appendChild(renderRedesignPopover(liveState, currentView));
  }

  function selectState(key) {
    currentStateKey = key;
    subVariantChild = true;
    renaming = false;
    copiedFlash = false;
    modelDropOpen = false;
    modelSearchQuery = "";
    modelHiIdx = -1;
    liveState = cloneState(STATE_PRESETS[key]);
    renderTabs();
    renderAll();
  }

  function renderTabs() {
    document.querySelectorAll("[data-view]").forEach(function (b) {
      b.setAttribute("aria-selected", String(b.getAttribute("data-view") === currentView));
    });
    document.querySelectorAll("[data-state]").forEach(function (b) {
      b.setAttribute("aria-selected", String(b.getAttribute("data-state") === currentStateKey));
    });
  }

  function renderAll() {
    renderRailSim();
    renderPreview();
  }

  document.addEventListener("click", function () {
    document.querySelectorAll(".rm-tip-wrap.is-open").forEach(function (w) {
      w.classList.remove("is-open");
    });
    if (modelDropOpen) {
      modelDropOpen = false;
      modelSearchQuery = "";
      modelHiIdx = -1;
      renderAll();
    }
  });

  document.addEventListener("DOMContentLoaded", function () {
    document.querySelectorAll("[data-view]").forEach(function (b) {
      b.addEventListener("click", function () {
        currentView = b.getAttribute("data-view");
        modelDropOpen = false;
        modelSearchQuery = "";
        modelHiIdx = -1;
        renderTabs();
        renderAll();
      });
    });
    document.querySelectorAll("[data-state]").forEach(function (b) {
      b.addEventListener("click", function () {
        selectState(b.getAttribute("data-state"));
      });
    });
    renderTabs();
    renderAll();
  });
})();
