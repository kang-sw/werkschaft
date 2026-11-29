(function () {
  "use strict";

  const HOST_PRESETS = {
    companion: { width: 360, height: 556, label: "컴패니언 패널 (드래그 리사이즈)" },
    tracker: { width: 420, height: 556, label: "트래커 지원 패널 (420px)" },
    card: { width: 320, height: 520, label: "카드 에이전트 (320px)" },
  };

  const HARNESS_META = {
    claude: { code: "Cl", name: "Claude" },
    codex: { code: "Co", name: "Codex" },
    agy: { code: "Ag", name: "Agy" },
    openrouter: { code: "Or", name: "OpenRouter" },
  };

  const EFFORT_LABELS = {
    wide: { low: "low", medium: "medium", high: "high", xhigh: "xhigh" },
    medium: { low: "lo", medium: "med", high: "hi", xhigh: "xh" },
    narrow: { low: "L", medium: "M", high: "H", xhigh: "XH" },
  };

  const RING_CIRCUMFERENCE = 2 * Math.PI * 8.5; // r = 8.5 -> 53.407
  const CTX_CYCLE = [19, 64, 86];

  const CTX_PRESETS = {
    19: { pct: 19, cur: "42,642", max: "200,000", cache: "84%", cacheTok: "35,819 tok", tone: "var(--wb-ok)" },
    64: { pct: 64, cur: "128,400", max: "200,000", cache: "79%", cacheTok: "101,436 tok", tone: "var(--wb-warn)" },
    86: { pct: 86, cur: "172,180", max: "200,000", cache: "71%", cacheTok: "122,248 tok", tone: "var(--wb-fail)" },
  };

  const state = {
    theme: "dark",
    host: "companion",
    mode: "idle", // idle | running | multiline | popover
    showBefore: false,
    harness: "claude",
    model: "sonnet",
    effort: "high",
    ctxPct: 19,
    openPop: null, // null | 'ctx' | 'model'
    agPopOpen: false,
    hasCmd: true,
    hasImg: true,
    companionSize: { width: 360, height: 556 },
  };

  const root = document.documentElement;
  const beforeCol = document.getElementById("before-col");
  const toggleBeforeBtn = document.getElementById("toggle-before");
  const mainFrame = document.getElementById("main-host-frame");
  const beforeFrame = beforeCol ? beforeCol.querySelector(".before-frame") : null;
  const composerA = document.getElementById("composer-a");
  const mpNameEl = document.getElementById("mp-name");
  const mpEffortEl = document.getElementById("mp-effort");
  const modelPillEl = document.getElementById("model-pill");
  const harnessBtnEl = document.getElementById("harness-btn");
  const ctxRingBtn = document.getElementById("ctx-ring-btn");
  const ctxPctLabel = document.getElementById("ctx-pct-label");
  const ctxTooltip = document.getElementById("ctx-tooltip");
  const agOverlay = document.getElementById("ag-overlay");
  const agPillBtn = document.getElementById("ag-pill-btn");
  const agMiniPop = document.getElementById("ag-mini-pop");
  const cbadgesEl = document.getElementById("cbadges");
  const sizeReadout = document.getElementById("size-readout");
  const resetSizeBtn = document.getElementById("reset-size-btn");
  const resizeLiveBadge = document.getElementById("resize-live-badge");
  const hostCaptionTitle = document.getElementById("host-caption-title");
  const metricComposerH = document.getElementById("metric-composer-h");
  const metricStripH = document.getElementById("metric-strip-h");
  const metricTruncReadout = document.getElementById("metric-trunc-readout");

  let ctxTipTimer = null;

  function clamp(val, min, max) {
    return Math.min(Math.max(val, min), max);
  }

  function getActiveDimensions() {
    if (state.host === "companion") {
      return {
        width: state.companionSize.width,
        height: state.companionSize.height,
      };
    }
    const preset = HOST_PRESETS[state.host] || HOST_PRESETS.companion;
    return { width: preset.width, height: preset.height };
  }

  function getCompactTier(renderedWidth) {
    if (renderedWidth >= 400) return "wide";
    if (renderedWidth >= 345) return "medium";
    return "narrow";
  }

  function syncTheme() {
    root.setAttribute("data-theme", state.theme);
    document.querySelectorAll("[data-theme-btn]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.themeBtn === state.theme));
    });
  }

  function applyFrameDimensions(frame, dims, hostKey) {
    if (!frame) return;
    frame.style.setProperty("--host-w", `${dims.width}px`);
    frame.style.setProperty("--host-h", `${dims.height}px`);
    frame.dataset.host = hostKey;

    const compHd = frame.querySelector('[data-hd="companion"]');
    const trkHd = frame.querySelector('[data-hd="tracker"]');
    const cardHd = frame.querySelector('[data-hd="card"]');
    if (compHd) compHd.hidden = hostKey !== "companion";
    if (trkHd) trkHd.hidden = hostKey !== "tracker";
    if (cardHd) cardHd.hidden = hostKey !== "card";
  }

  function syncHost() {
    const dims = getActiveDimensions();
    document.querySelectorAll("[data-host-btn]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.hostBtn === state.host));
    });

    applyFrameDimensions(mainFrame, dims, state.host);
    applyFrameDimensions(beforeFrame, HOST_PRESETS[state.host] || HOST_PRESETS.companion, state.host);

    if (hostCaptionTitle) {
      hostCaptionTitle.textContent = (HOST_PRESETS[state.host] || HOST_PRESETS.companion).label;
    }

    updateSizeReadout();
    syncResponsiveMicroBar();
    measureHeights();
  }

  function updateSizeReadout() {
    const dims = getActiveDimensions();
    const measuredW = mainFrame ? Math.round(mainFrame.getBoundingClientRect().width) : dims.width;
    const measuredH = mainFrame ? Math.round(mainFrame.getBoundingClientRect().height) : dims.height;
    const w = measuredW > 0 ? measuredW : dims.width;
    const h = measuredH > 0 ? measuredH : dims.height;

    if (sizeReadout) {
      sizeReadout.textContent = `${w} × ${h}px`;
    }
    if (resizeLiveBadge) {
      resizeLiveBadge.textContent = `${w} × ${h}`;
    }
    if (resetSizeBtn) {
      const modified =
        state.host === "companion" &&
        (state.companionSize.width !== 360 || state.companionSize.height !== 556);
      resetSizeBtn.hidden = !modified;
    }
  }

  function syncHeaderModelSubtitle() {
    const hName = (HARNESS_META[state.harness] || HARNESS_META.claude).name.toLowerCase();
    document.querySelectorAll(".cm-subtitle").forEach((el) => {
      el.textContent = `${hName} · ${state.model} · ${state.effort}`;
    });
    document.querySelectorAll(".tk-sub").forEach((el) => {
      el.textContent = `지원 에이전트 · ${state.model} · ${state.effort}`;
    });
    document.querySelectorAll(".card-chip").forEach((el) => {
      el.textContent = state.model;
      el.title = state.model;
    });
  }

  function autoResizeTextarea(ta) {
    if (!ta) return;
    ta.style.overflowY = "hidden";
    ta.style.height = "auto";
    const natural = ta.scrollHeight;
    const next = Math.min(Math.max(natural, 30), 88);
    ta.style.height = `${next}px`;
    ta.style.overflowY = natural > 88 ? "auto" : "hidden";
  }

  function syncContextRings() {
    const preset = CTX_PRESETS[state.ctxPct] || CTX_PRESETS[19];
    const offset = RING_CIRCUMFERENCE * (1 - preset.pct / 100);

    document.querySelectorAll(".ctx-ring-arc").forEach((arc) => {
      arc.setAttribute("stroke-dasharray", RING_CIRCUMFERENCE.toFixed(2));
      arc.setAttribute("stroke-dashoffset", offset.toFixed(2));
      arc.style.setProperty("--ring-color", preset.tone);
    });

    if (ctxRingBtn) {
      ctxRingBtn.style.setProperty("--ring-color", preset.tone);
      ctxRingBtn.title = `컨텍스트 ${preset.pct}% (${preset.cur} / ${preset.max} tok · 캐시 ${preset.cache}) — 클릭 시 19%/64%/86% 전환`;
      ctxRingBtn.setAttribute(
        "aria-label",
        `컨텍스트 사용량 ${preset.pct}%, ${preset.cur} / ${preset.max} 토큰, 클릭하여 프리셋 전환`
      );
    }

    if (ctxPctLabel) {
      ctxPctLabel.textContent = `${preset.pct}%`;
      ctxPctLabel.style.setProperty("--ring-color", preset.tone);
    }

    if (ctxTooltip) {
      ctxTooltip.style.setProperty("--ring-color", preset.tone);
      const tipPct = ctxTooltip.querySelector(".ctx-tip-pct");
      const tipTok = ctxTooltip.querySelector(".ctx-tip-tok");
      const tipCache = ctxTooltip.querySelector(".ctx-tip-cache");
      if (tipPct) tipPct.textContent = `${preset.pct}%`;
      if (tipTok) tipTok.textContent = `${preset.cur} / ${preset.max} tok`;
      if (tipCache) tipCache.textContent = `캐시 ${preset.cache}`;
    }

    document.querySelectorAll(".ctx-popover").forEach((pop) => {
      pop.style.setProperty("--ring-color", preset.tone);
      const pctChip = pop.querySelector(".pop-pct-chip");
      const barFill = pop.querySelector(".pop-bar-fill");
      const tokVal = pop.querySelector('[data-ctx="tok"]');
      const cacheVal = pop.querySelector('[data-ctx="cache"]');
      if (pctChip) pctChip.textContent = `${preset.pct}%`;
      if (barFill) barFill.style.width = `${preset.pct}%`;
      if (tokVal) tokVal.textContent = `${preset.cur} / ${preset.max} tok`;
      if (cacheVal) cacheVal.textContent = `${preset.cache} (${preset.cacheTok})`;
      pop.querySelectorAll(".pop-preset-btn").forEach((btn) => {
        btn.classList.toggle("is-on", Number(btn.dataset.preset) === state.ctxPct);
      });
    });

    syncResponsiveMicroBar();
  }

  /**
   * Fits `fullModel` inside `.mp-name` preserving its trailing suffix with a
   * leading ellipsis (`…claude-sonnet-4-6`) and strictly LTR punctuation.
   */
  function fitSuffixEllipsis(el, fullModel) {
    if (!el) return fullModel;
    el.style.width = "";
    el.textContent = fullModel;
    el.dataset.fullModel = fullModel;

    const budget = el.clientWidth;
    if (budget <= 0 || el.scrollWidth <= budget + 0.5) {
      return fullModel;
    }

    // Lock the flex-assigned width while binary searching the longest fitting suffix.
    el.style.width = `${budget}px`;
    let lo = 1;
    let hi = fullModel.length - 1;
    let best = "…";

    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const candidate = `…${fullModel.slice(-mid)}`;
      el.textContent = candidate;
      if (el.scrollWidth <= el.clientWidth + 0.5) {
        best = candidate;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }

    el.textContent = best;
    el.style.width = "";
    return best;
  }

  function syncResponsiveMicroBar() {
    if (!mainFrame) return;
    const frameRect = mainFrame.getBoundingClientRect();
    const measuredW = frameRect.width > 0 ? frameRect.width : getActiveDimensions().width;
    const tier = getCompactTier(measuredW);
    mainFrame.dataset.compactTier = tier;

    // 1. Progressive Effort compaction BEFORE fitting Model so Model reclaims freed width.
    const tierMap = EFFORT_LABELS[tier] || EFFORT_LABELS.medium;
    const compactEffort = tierMap[state.effort] || state.effort;
    if (mpEffortEl) {
      mpEffortEl.textContent = compactEffort;
      mpEffortEl.dataset.fullEffort = state.effort;
    }

    // 2. Suffix-preserving ellipsis on Model name (strictly LTR, never flipped).
    const shownModel = fitSuffixEllipsis(mpNameEl, state.model);

    if (modelPillEl) {
      const hMeta = HARNESS_META[state.harness] || HARNESS_META.claude;
      modelPillEl.title = `${hMeta.name} · ${state.model} · ${state.effort}`;
      modelPillEl.setAttribute("aria-label", `모델 ${state.model}, 추론 강도 ${state.effort}`);
    }

    if (metricTruncReadout) {
      metricTruncReadout.textContent = `${shownModel} · ${compactEffort}`;
    }
  }

  function syncHarnessAndModelControls() {
    const hMeta = HARNESS_META[state.harness] || HARNESS_META.claude;

    if (harnessBtnEl) {
      const emb = harnessBtnEl.querySelector(".harness-emblem");
      if (emb) {
        emb.dataset.h = state.harness;
        emb.textContent = hMeta.code;
      }
      harnessBtnEl.title = `하네스 선택: ${hMeta.name}`;
      harnessBtnEl.setAttribute("aria-label", `하네스 선택: ${hMeta.name}`);
    }

    document.querySelectorAll("[data-model-preset]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.modelPreset === state.model));
    });

    if (composerA) {
      composerA.querySelectorAll("[data-pick-harness]").forEach((btn) => {
        btn.setAttribute("aria-selected", String(btn.dataset.pickHarness === state.harness));
      });
      composerA.querySelectorAll("[data-pick-model]").forEach((btn) => {
        btn.setAttribute("aria-selected", String(btn.dataset.pickModel === state.model));
      });
      composerA.querySelectorAll("[data-pick-effort]").forEach((btn) => {
        btn.setAttribute("aria-selected", String(btn.dataset.pickEffort === state.effort));
      });
    }

    syncHeaderModelSubtitle();
    syncResponsiveMicroBar();
  }

  function syncPopovers() {
    if (!composerA) return;
    const ctxPop = composerA.querySelector(".ctx-popover");
    const mdlPop = composerA.querySelector(".model-popover");

    if (ctxRingBtn) ctxRingBtn.setAttribute("aria-expanded", String(state.openPop === "ctx"));
    if (modelPillEl) modelPillEl.setAttribute("aria-expanded", String(state.openPop === "model"));
    if (harnessBtnEl) harnessBtnEl.setAttribute("aria-expanded", String(state.openPop === "model"));
    if (ctxPop) ctxPop.hidden = state.openPop !== "ctx";
    if (mdlPop) mdlPop.hidden = state.openPop !== "model";
  }

  function syncAgHierarchyPopover() {
    if (!agPillBtn || !agMiniPop) return;
    const showPop = state.mode === "running" && state.agPopOpen;
    agPillBtn.setAttribute("aria-expanded", String(showPop));
    agMiniPop.hidden = !showPop;
  }

  function applyModeToTextareas() {
    const sampleMulti =
      "컴패니언과 트래커 지원 창이 동일한 컴포저를 쓰도록 정리하고, 320px 카드 폭에서도 배지가 겹치지 않게 맞춰 주세요.";

    const ta = document.getElementById("ta-a");
    if (!ta) return;
    ta.value = state.mode === "multiline" ? sampleMulti : "";
    autoResizeTextarea(ta);
  }

  function syncMode() {
    document.querySelectorAll("[data-mode-btn]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.modeBtn === state.mode));
    });

    const isRunning = state.mode === "running";
    const isMultiline = state.mode === "multiline";

    if (mainFrame) {
      mainFrame.dataset.mode = state.mode;
    }

    // Header status dots
    document.querySelectorAll(".cm-status-dot, .card-dot").forEach((dot) => {
      dot.classList.toggle("is-running", isRunning);
    });

    // Top-right [Ag] [+5] hierarchy overlay (only in running state)
    if (agOverlay) {
      agOverlay.hidden = !isRunning;
    }
    if (!isRunning) {
      state.agPopOpen = false;
    }
    syncAgHierarchyPopover();

    // Live streaming area (.clive-fixed): empty/hidden when idle so 0px void
    document.querySelectorAll(".clive-fixed").forEach((clive) => {
      clive.hidden = !isRunning;
    });

    // Seam-straddling badge rail (.cbadges): 0 flow height, hidden when not running
    if (cbadgesEl) {
      cbadgesEl.hidden = !isRunning;
    }

    if (composerA) {
      const attach = composerA.querySelector(".attach-strip");
      if (attach) {
        attach.hidden = !(isMultiline && (state.hasCmd || state.hasImg));
        const cmdEl = attach.querySelector(".cmd-capsule");
        const imgEl = attach.querySelector(".img-chip");
        if (cmdEl) cmdEl.hidden = !state.hasCmd;
        if (imgEl) imgEl.hidden = !state.hasImg;
      }
      const sendBtn = composerA.querySelector(".send-btn");
      if (sendBtn) {
        sendBtn.title = isRunning ? "메시지 전송 / 개입 (Enter)" : "전송";
        sendBtn.setAttribute("aria-label", isRunning ? "메시지 전송 또는 개입" : "전송");
      }
    }

    if (state.mode === "popover") {
      state.openPop = "model";
    } else {
      state.openPop = null;
    }

    if (isMultiline) {
      state.hasCmd = true;
      state.hasImg = true;
    }

    applyModeToTextareas();
    syncPopovers();
    syncResponsiveMicroBar();
    measureHeights();
  }

  function syncBeforePanel() {
    if (beforeCol) beforeCol.hidden = !state.showBefore;
    if (toggleBeforeBtn) {
      toggleBeforeBtn.setAttribute("aria-pressed", String(state.showBefore));
    }
    measureHeights();
  }

  function measureHeights() {
    requestAnimationFrame(() => {
      const aPill = document.getElementById("height-a");
      if (composerA && aPill) {
        const hA = Math.round(composerA.getBoundingClientRect().height);
        aPill.textContent = `${hA}px`;
        if (metricComposerH) metricComposerH.textContent = `${hA}px`;
      }
      if (metricStripH) {
        metricStripH.textContent = "0px";
      }
      updateSizeReadout();
    });
  }

  function inferHarnessForPreset(modelName) {
    if (modelName.startsWith("openrouter/")) return "openrouter";
    if (modelName.startsWith("openai/")) return "codex";
    return "claude";
  }

  function showCtxCycleTooltipBrief() {
    if (!ctxTooltip) return;
    ctxTooltip.hidden = false;
    if (ctxTipTimer) clearTimeout(ctxTipTimer);
    ctxTipTimer = setTimeout(() => {
      ctxTooltip.hidden = true;
    }, 2200);
  }

  // Top toolbar bindings
  document.querySelectorAll("[data-theme-btn]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.theme = btn.dataset.themeBtn;
      syncTheme();
    });
  });

  document.querySelectorAll("[data-host-btn]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.host = btn.dataset.hostBtn;
      syncHost();
    });
  });

  document.querySelectorAll("[data-mode-btn]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.mode = btn.dataset.modeBtn;
      syncMode();
    });
  });

  document.querySelectorAll("[data-model-preset]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.model = btn.dataset.modelPreset;
      state.harness = inferHarnessForPreset(state.model);
      syncHarnessAndModelControls();
    });
  });

  if (toggleBeforeBtn) {
    toggleBeforeBtn.addEventListener("click", () => {
      state.showBefore = !state.showBefore;
      syncBeforePanel();
    });
  }

  if (resetSizeBtn) {
    resetSizeBtn.addEventListener("click", () => {
      state.companionSize = { width: 360, height: 556 };
      syncHost();
    });
  }

  // Composer controls
  if (composerA) {
    composerA.querySelectorAll('[data-pop-trigger="model"], [data-pop-trigger="harness"]').forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        state.openPop = state.openPop === "model" ? null : "model";
        syncPopovers();
      });
    });

    if (ctxRingBtn) {
      ctxRingBtn.addEventListener("click", (e) => {
        e.stopPropagation();
        const idx = CTX_CYCLE.indexOf(state.ctxPct);
        state.ctxPct = CTX_CYCLE[(idx + 1) % CTX_CYCLE.length];
        syncContextRings();
        showCtxCycleTooltipBrief();
      });
    }

    composerA.querySelectorAll(".pop-preset-btn").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        state.ctxPct = Number(btn.dataset.preset);
        syncContextRings();
      });
    });

    composerA.querySelectorAll("[data-pick-harness]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        state.harness = btn.dataset.pickHarness;
        syncHarnessAndModelControls();
      });
    });

    composerA.querySelectorAll("[data-pick-model]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        state.model = btn.dataset.pickModel;
        syncHarnessAndModelControls();
      });
    });

    composerA.querySelectorAll("[data-pick-effort]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        state.effort = btn.dataset.pickEffort;
        syncHarnessAndModelControls();
      });
    });

    composerA.querySelectorAll("[data-remove-cmd]").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.hasCmd = false;
        syncMode();
      });
    });

    composerA.querySelectorAll("[data-remove-img]").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.hasImg = false;
        syncMode();
      });
    });

    const ta = document.getElementById("ta-a");
    if (ta) {
      ta.addEventListener("input", () => {
        autoResizeTextarea(ta);
        measureHeights();
      });
    }
  }

  // Mid status strip interactions
  const midStopBtn = document.getElementById("mid-stop-btn");
  if (midStopBtn) {
    midStopBtn.addEventListener("click", () => {
      state.mode = "idle";
      syncMode();
    });
  }

  const midSubagentBtn = document.getElementById("mid-subagent-btn");
  if (midSubagentBtn) {
    midSubagentBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      state.agPopOpen = !state.agPopOpen;
      syncAgHierarchyPopover();
    });
  }

  if (agPillBtn) {
    agPillBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      state.agPopOpen = !state.agPopOpen;
      syncAgHierarchyPopover();
    });
  }

  // Scroll-to-bottom floating pills
  document.querySelectorAll(".jump-bottom-pill").forEach((btn) => {
    btn.addEventListener("click", () => {
      const stage = btn.closest(".chat-stage");
      const scroller = stage && stage.querySelector(".chat-scroll");
      if (scroller) {
        scroller.scrollTo({ top: scroller.scrollHeight, behavior: "smooth" });
      }
    });
  });

  // Companion drag-resize (left, top, top-left handles)
  if (mainFrame) {
    let dragState = null;

    mainFrame.querySelectorAll("[data-resize-dir]").forEach((grip) => {
      grip.addEventListener("pointerdown", (e) => {
        if (state.host !== "companion") return;
        e.preventDefault();
        const dir = grip.dataset.resizeDir;
        dragState = {
          dir,
          startX: e.clientX,
          startY: e.clientY,
          startW: state.companionSize.width,
          startH: state.companionSize.height,
        };
        mainFrame.classList.add("is-resizing");
        if (resizeLiveBadge) resizeLiveBadge.hidden = false;
        grip.setPointerCapture(e.pointerId);
      });

      grip.addEventListener("pointermove", (e) => {
        if (!dragState) return;
        const dx = dragState.startX - e.clientX;
        const dy = dragState.startY - e.clientY;
        if (dragState.dir === "l" || dragState.dir === "tl") {
          // Centered horizontally -> 2*dx keeps left edge locked under pointer
          state.companionSize.width = clamp(Math.round(dragState.startW + dx * 2), 320, 560);
        }
        if (dragState.dir === "t" || dragState.dir === "tl") {
          state.companionSize.height = clamp(Math.round(dragState.startH + dy), 360, 680);
        }
        applyFrameDimensions(mainFrame, state.companionSize, "companion");
        updateSizeReadout();
        syncResponsiveMicroBar();
      });

      const endDrag = () => {
        if (!dragState) return;
        dragState = null;
        mainFrame.classList.remove("is-resizing");
        if (resizeLiveBadge) resizeLiveBadge.hidden = true;
        measureHeights();
      };

      grip.addEventListener("pointerup", endDrag);
      grip.addEventListener("pointercancel", endDrag);
    });

    if (typeof ResizeObserver === "function") {
      const ro = new ResizeObserver(() => {
        updateSizeReadout();
        syncResponsiveMicroBar();
      });
      ro.observe(mainFrame);
    }
  }

  window.addEventListener("resize", () => {
    syncResponsiveMicroBar();
    updateSizeReadout();
  });

  // Close popovers on outside click
  document.addEventListener("click", (e) => {
    if (!e.target.closest(".c-popover, [data-pop-trigger], [data-mode-btn], [data-model-preset]")) {
      if (state.openPop) {
        state.openPop = null;
        syncPopovers();
      }
    }
    if (!e.target.closest("#ag-overlay, #mid-subagent-btn")) {
      if (state.agPopOpen) {
        state.agPopOpen = false;
        syncAgHierarchyPopover();
      }
    }
  });

  // Initial render
  syncTheme();
  syncContextRings();
  syncHarnessAndModelControls();
  syncHost();
  syncMode();
  syncBeforePanel();
})();
