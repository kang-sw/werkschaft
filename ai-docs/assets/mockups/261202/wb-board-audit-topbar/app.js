(function () {
  "use strict";

  var doc = document;
  var root = doc.documentElement;
  var mockApi = window.WsBoardAuditMockApi;

  var state = {
    preset: "idle",
    pattern: "in-place", // "in-place" (Option A) | "sibling" (Option B)
    theme: "dark",
    width: "full", // "full" | "1100" | "760"
    clickOutcome: "proposals", // "proposals" | "clean" | "error"
    filter: "all",
    elapsedSec: 0,
    cleanCountdownSec: 4,
    topicName: "electron-unified-titlebar",
    scopeTopic: null,
    popoverOpen: false,
    filterPopOpen: false,
    findings: [],
    runTimerId: 0,
    runTimeoutId: 0,
    cleanTimerId: 0,
    topicSnippetOpen: true
  };

  var toolbar = doc.getElementById("board-toolbar");
  var face = doc.getElementById("board-toolbar-face");
  var row = doc.getElementById("board-tools");
  var auditSlot = doc.getElementById("board-audit-slot");
  var auditBtnA = doc.getElementById("audit-btn-a");
  var auditTriggerB = doc.getElementById("audit-trigger-b");
  var auditChipB = doc.getElementById("audit-chip-b");
  var auditPop = doc.getElementById("audit-pop");
  var auditPopList = doc.getElementById("audit-pop-list");
  var auditPopTitle = doc.getElementById("audit-pop-title");
  var auditPopScope = doc.getElementById("audit-pop-scope");
  var auditPopClose = doc.getElementById("audit-pop-close");
  var auditPopAck = doc.getElementById("audit-pop-ack");
  var topicAuditBtn = doc.getElementById("topic-audit-btn");
  var stageEl = doc.getElementById("mock-stage");
  var stageWidthLabel = doc.getElementById("stage-width-label");
  var stageFitLabel = doc.getElementById("stage-fit-label");

  var stateInline = doc.getElementById("board-state-inline");
  var stateMeta = doc.getElementById("board-state-meta");
  var statePipeline = doc.getElementById("board-state-pipeline");
  var stateTrigger = doc.getElementById("board-state-trigger");
  var statePop = doc.getElementById("board-state-pop");

  var topicSnippetBody = doc.getElementById("mock-topic-snippet");
  var topicSnippetToggle = doc.getElementById("mock-topic-toggle");

  function fmtSec(sec) {
    var s = Math.max(0, Math.floor(sec));
    var m = Math.floor(s / 60);
    var r = s % 60;
    return m + ":" + (r < 10 ? "0" : "") + r;
  }

  function clearTimers() {
    if (state.runTimerId) {
      clearInterval(state.runTimerId);
      state.runTimerId = 0;
    }
    if (state.runTimeoutId) {
      clearTimeout(state.runTimeoutId);
      state.runTimeoutId = 0;
    }
    if (state.cleanTimerId) {
      clearInterval(state.cleanTimerId);
      state.cleanTimerId = 0;
    }
  }

  function iconMarkup(kind, spinning) {
    var spinCls = spinning ? " is-spinning" : "";
    if (kind === "clean") {
      return '<svg class="i" aria-hidden="true"><use href="#i-check"/></svg>';
    }
    if (kind === "proposals") {
      return '<svg class="i" aria-hidden="true"><use href="#i-mail"/></svg>';
    }
    if (kind === "error") {
      return '<svg class="i" aria-hidden="true"><use href="#i-warn"/></svg>';
    }
    return '<svg class="i' + spinCls + '" aria-hidden="true"><use href="#i-reload"/></svg>';
  }

  function buildAuditLabel(st, isOptionBChip) {
    if (st === "running") {
      return (
        iconMarkup("reload", !isOptionBChip) +
        '<span class="audit-status-text">보드 점검 중 …</span>' +
        '<span class="audit-timer">' + fmtSec(state.elapsedSec) + "</span>"
      );
    }
    if (st === "topic-running") {
      return (
        iconMarkup("reload", !isOptionBChip) +
        '<span class="audit-topic-name" title="' + escapeAttr(state.topicName) + '">' + escapeHtml(state.topicName) + "</span>" +
        '<span class="audit-status-text">점검 중 …</span>' +
        '<span class="audit-timer">' + fmtSec(state.elapsedSec) + "</span>"
      );
    }
    if (st === "clean") {
      return (
        iconMarkup("clean", false) +
        '<span class="audit-status-text">이상 없음</span>' +
        '<span class="audit-timer">' + state.cleanCountdownSec + "s</span>" +
        '<span class="audit-dismiss" data-dismiss-clean="1" title="닫기">×</span>'
      );
    }
    if (st === "proposals") {
      var count = state.findings.length || 2;
      return (
        iconMarkup("proposals", false) +
        '<span class="audit-status-text">정리 제안 ' + count + "건</span>"
      );
    }
    if (st === "error") {
      return (
        iconMarkup("error", false) +
        '<span class="audit-status-text">점검 실패 · 재시도</span>'
      );
    }
    return iconMarkup("reload", false);
  }

  function escapeHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");
  }

  function escapeAttr(s) {
    return escapeHtml(s).replace(/"/g, "&quot;");
  }

  function renderFindings() {
    var list = state.findings;
    if (!list || !list.length) {
      auditPopList.innerHTML = "";
      return;
    }
    var html = list.map(function (f) {
      return (
        '<article class="audit-finding">' +
          '<div class="audit-finding-top">' +
            '<span class="audit-finding-topic">' + escapeHtml(f.topic) + "</span>" +
            (f.itemRef ? '<span class="audit-finding-item">' + escapeHtml(f.itemRef) + "</span>" : "") +
            (f.evidenceRef ? '<span class="audit-finding-ref">' + escapeHtml(f.evidenceRef) + "</span>" : "") +
          "</div>" +
          '<div class="audit-finding-title">' + escapeHtml(f.title) + "</div>" +
          '<div class="audit-finding-detail">' + escapeHtml(f.detail) + "</div>" +
          '<div class="audit-finding-suggest">→ ' + escapeHtml(f.suggestion) + "</div>" +
        "</article>"
      );
    }).join("");
    auditPopList.innerHTML = html;
    auditPopTitle.textContent = "정리 제안 " + list.length + "건";
    auditPopScope.textContent = state.scopeTopic ? state.scopeTopic : "전체 보드";
  }

  function placePopover() {
    if (auditPop.hidden) return;
    var anchor = state.pattern === "in-place" ? auditBtnA : auditChipB;
    if (!anchor || anchor.hidden) anchor = auditSlot;
    var slotRect = auditSlot.getBoundingClientRect();
    var anchorRect = anchor.getBoundingClientRect();
    var faceRect = face.getBoundingClientRect();
    var popW = Math.min(410, window.innerWidth - 24);
    var left = anchorRect.left - slotRect.left;
    if (slotRect.left + left + popW > faceRect.right) {
      left = Math.max(-slotRect.left + 8, faceRect.right - slotRect.left - popW);
    }
    auditPop.style.left = Math.round(left) + "px";
  }

  function renderAuditUI() {
    var st = state.preset;
    var isA = state.pattern === "in-place";
    auditSlot.setAttribute("data-pattern", state.pattern);

    auditBtnA.hidden = !isA;
    auditTriggerB.hidden = isA;

    if (isA) {
      auditBtnA.setAttribute("data-state", st);
      auditBtnA.innerHTML = buildAuditLabel(st, false);
      auditBtnA.classList.toggle("is-pulsing", st === "running" || st === "topic-running");
      if (st === "proposals") {
        auditBtnA.setAttribute("aria-haspopup", "dialog");
        auditBtnA.setAttribute("aria-expanded", String(state.popoverOpen));
        auditBtnA.title = "정리 제안 요약 보기";
      } else {
        auditBtnA.removeAttribute("aria-haspopup");
        auditBtnA.removeAttribute("aria-expanded");
        auditBtnA.title = st === "error" ? "다시 점검 실행" : "보드 정합성 점검";
      }
      auditChipB.hidden = true;
    } else {
      var running = st === "running" || st === "topic-running";
      auditTriggerB.setAttribute("data-running", running ? "true" : "false");
      auditTriggerB.innerHTML = iconMarkup("reload", running);
      auditTriggerB.title = "보드 정합성 점검";

      if (st === "idle") {
        auditChipB.hidden = true;
      } else {
        auditChipB.hidden = false;
        auditChipB.setAttribute("data-state", st);
        auditChipB.classList.toggle("is-pulsing", running);
        auditChipB.innerHTML = buildAuditLabel(st, true);
        if (st === "proposals") {
          auditChipB.setAttribute("aria-haspopup", "dialog");
          auditChipB.setAttribute("aria-expanded", String(state.popoverOpen));
          auditChipB.title = "정리 제안 요약 보기";
        } else {
          auditChipB.removeAttribute("aria-haspopup");
          auditChipB.removeAttribute("aria-expanded");
          auditChipB.title = st === "error" ? "다시 점검 실행" : "";
        }
      }
    }

    // Sync topic card refresh icon to reflect active topic audit
    var topicActive = st === "topic-running";
    topicAuditBtn.setAttribute("data-active", topicActive ? "true" : "false");
    topicAuditBtn.querySelector("svg").classList.toggle("is-spinning", topicActive);

    // Popover visibility
    var showPop = st === "proposals" && state.popoverOpen;
    auditPop.hidden = !showPop;
    if (showPop) {
      renderFindings();
      placePopover();
    }

    fitToolbar();
  }

  function startLiveTimersForPreset(preset) {
    clearTimers();
    if (preset === "running" || preset === "topic-running") {
      state.elapsedSec = preset === "running" ? 7 : 4;
      state.runTimerId = setInterval(function () {
        state.elapsedSec += 1;
        renderAuditUI();
      }, 1000);
    } else if (preset === "clean") {
      state.cleanCountdownSec = 4;
      state.cleanTimerId = setInterval(function () {
        state.cleanCountdownSec -= 1;
        if (state.cleanCountdownSec <= 0) {
          applyPreset("idle", { fromTimer: true });
          return;
        }
        renderAuditUI();
      }, 1000);
    }
  }

  function applyPreset(preset, opts) {
    opts = opts || {};
    clearTimers();
    state.preset = preset;
    state.popoverOpen = preset === "proposals" && !!opts.openPopover;

    if (preset === "topic-running") {
      state.scopeTopic = state.topicName;
    } else if (!opts.preserveScope) {
      state.scopeTopic = null;
    }

    if (preset === "proposals" || preset === "clean" || preset === "error") {
      var snap = mockApi.getPresetSnapshot(preset, state.scopeTopic);
      state.findings = snap.findings || [];
    } else {
      state.findings = [];
    }

    startLiveTimersForPreset(preset);
    syncControlButtons();
    renderAuditUI();
  }

  function runSimulatedAudit(topicOpt) {
    clearTimers();
    var isTopic = !!topicOpt;
    state.scopeTopic = topicOpt || null;
    state.preset = isTopic ? "topic-running" : "running";
    state.elapsedSec = 0;
    state.popoverOpen = false;
    syncControlButtons();
    renderAuditUI();

    mockApi.startAudit({
      topic: topicOpt || null,
      simulatedOutcome: state.clickOutcome,
      durationMs: 4000
    }).then(function (runInfo) {
      state.runTimerId = setInterval(function () {
        state.elapsedSec += 1;
        renderAuditUI();
      }, 1000);

      state.runTimeoutId = setTimeout(function () {
        clearTimers();
        mockApi.getAuditResult(runInfo).then(function (res) {
          if (!res.ok) {
            state.preset = "error";
            state.findings = [];
            syncControlButtons();
            renderAuditUI();
            return;
          }
          if (res.status === "clean") {
            applyPreset("clean", { preserveScope: true });
            return;
          }
          state.preset = "proposals";
          state.findings = res.findings || [];
          state.popoverOpen = true;
          syncControlButtons();
          renderAuditUI();
        });
      }, runInfo.durationMs);
    });
  }

  // ===== Responsive fitToolbar() matching real cards-toolbar.js =====
  var FIT_MODES = ["", "compact", "dropdown", "tight"];

  function toolbarRowFits() {
    var faceRect = face.getBoundingClientRect();
    if (!faceRect.width) return true;
    var acts = row.querySelector(".board-acts");
    var actsRect = acts ? acts.getBoundingClientRect() : null;

    if (!stateInline.hidden) {
      var metaRect = stateMeta.getBoundingClientRect();
      var pipeRect = statePipeline.getBoundingClientRect();
      if (actsRect && actsRect.width > 0 && metaRect.left < actsRect.right - 0.5) return false;
      if (metaRect.right > faceRect.right - 0.5) return false;
      if (pipeRect.right > faceRect.right - 0.5) return false;
      var chips = stateMeta.querySelectorAll(".board-state-radio");
      for (var i = 0; i < chips.length; i++) {
        if (chips[i].scrollWidth > chips[i].clientWidth + 1) return false;
      }
      var segs = statePipeline.querySelectorAll(".board-state-radio");
      for (var j = 0; j < segs.length; j++) {
        if (segs[j].scrollWidth > segs[j].clientWidth + 1) return false;
      }
      return true;
    }

    if (!stateTrigger.hidden) {
      var trigRect = stateTrigger.getBoundingClientRect();
      if (actsRect && actsRect.width > 0 && trigRect.left < actsRect.right - 0.5) return false;
      if (trigRect.right > faceRect.right - 0.5) return false;
    }
    return true;
  }

  function applyToolbarFit(mode) {
    if (mode) toolbar.setAttribute("data-toolbar-fit", mode);
    else toolbar.removeAttribute("data-toolbar-fit");
    var narrow = mode === "dropdown" || mode === "tight";
    stateInline.hidden = narrow;
    stateTrigger.hidden = !narrow;
  }

  function fitToolbar() {
    var chosen = FIT_MODES[FIT_MODES.length - 1];
    for (var i = 0; i < FIT_MODES.length; i++) {
      applyToolbarFit(FIT_MODES[i]);
      if (i === FIT_MODES.length - 1 || toolbarRowFits()) {
        chosen = FIT_MODES[i];
        break;
      }
    }
    var w = Math.round(face.getBoundingClientRect().width);
    stageWidthLabel.textContent = w + "px";
    stageFitLabel.textContent = chosen || "normal";
    placePopover();
  }

  function selectFilter(value) {
    state.filter = value;
    var allRadios = toolbar.querySelectorAll('[role="radio"][data-filter]');
    var activeLabel = "전체";
    var activeCount = "18";
    allRadios.forEach(function (el) {
      var match = el.getAttribute("data-filter") === value;
      el.setAttribute("aria-checked", match ? "true" : "false");
      if (match) {
        var lbl = el.querySelector(".board-state-label");
        var cnt = el.querySelector(".board-state-count");
        if (lbl) activeLabel = lbl.textContent;
        if (cnt) activeCount = cnt.textContent;
      }
    });
    stateTrigger.setAttribute("data-filter", value);
    stateTrigger.querySelector(".board-state-label").textContent = activeLabel;
    stateTrigger.querySelector(".board-state-count").textContent = activeCount;
    state.filterPopOpen = false;
    statePop.hidden = true;
    stateTrigger.setAttribute("aria-expanded", "false");
    fitToolbar();
  }

  function syncControlButtons() {
    doc.querySelectorAll("[data-preset]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-preset") === state.preset));
    });
    doc.querySelectorAll("[data-pattern-opt]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-pattern-opt") === state.pattern));
    });
    doc.querySelectorAll("[data-theme-opt]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-theme-opt") === state.theme));
    });
    doc.querySelectorAll("[data-width-opt]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-width-opt") === state.width));
    });
    doc.querySelectorAll("[data-outcome-opt]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-outcome-opt") === state.clickOutcome));
    });
  }

  function bindEvents() {
    // Preview control bar buttons
    doc.querySelectorAll("[data-preset]").forEach(function (b) {
      b.addEventListener("click", function () {
        var p = b.getAttribute("data-preset");
        applyPreset(p, { openPopover: p === "proposals" });
      });
    });

    doc.querySelectorAll("[data-pattern-opt]").forEach(function (b) {
      b.addEventListener("click", function () {
        state.pattern = b.getAttribute("data-pattern-opt");
        syncControlButtons();
        renderAuditUI();
      });
    });

    doc.querySelectorAll("[data-theme-opt]").forEach(function (b) {
      b.addEventListener("click", function () {
        state.theme = b.getAttribute("data-theme-opt");
        root.setAttribute("data-theme", state.theme);
        syncControlButtons();
      });
    });

    doc.querySelectorAll("[data-width-opt]").forEach(function (b) {
      b.addEventListener("click", function () {
        state.width = b.getAttribute("data-width-opt");
        if (state.width === "full") stageEl.removeAttribute("data-width");
        else stageEl.setAttribute("data-width", state.width);
        syncControlButtons();
        requestAnimationFrame(fitToolbar);
        setTimeout(fitToolbar, 220);
      });
    });

    doc.querySelectorAll("[data-outcome-opt]").forEach(function (b) {
      b.addEventListener("click", function () {
        state.clickOutcome = b.getAttribute("data-outcome-opt");
        syncControlButtons();
      });
    });

    // Audit button Option A
    auditBtnA.addEventListener("click", function (e) {
      if (e.target && e.target.closest && e.target.closest("[data-dismiss-clean]")) {
        e.stopPropagation();
        applyPreset("idle");
        return;
      }
      if (state.preset === "idle" || state.preset === "error") {
        runSimulatedAudit(null);
      } else if (state.preset === "proposals") {
        state.popoverOpen = !state.popoverOpen;
        renderAuditUI();
      } else if (state.preset === "clean") {
        runSimulatedAudit(null);
      }
    });

    // Audit controls Option B
    auditTriggerB.addEventListener("click", function () {
      if (state.preset === "running" || state.preset === "topic-running") return;
      runSimulatedAudit(null);
    });

    auditChipB.addEventListener("click", function (e) {
      if (e.target && e.target.closest && e.target.closest("[data-dismiss-clean]")) {
        e.stopPropagation();
        applyPreset("idle");
        return;
      }
      if (state.preset === "proposals") {
        state.popoverOpen = !state.popoverOpen;
        renderAuditUI();
      } else if (state.preset === "error") {
        runSimulatedAudit(null);
      }
    });

    // Topic card header refresh icon (left of pencil)
    topicAuditBtn.addEventListener("click", function () {
      runSimulatedAudit(state.topicName);
    });

    // Proposal Popover close
    auditPopClose.addEventListener("click", function () {
      state.popoverOpen = false;
      renderAuditUI();
    });
    auditPopAck.addEventListener("click", function () {
      state.popoverOpen = false;
      renderAuditUI();
    });

    // Toolbar state filter interactions
    toolbar.querySelectorAll('[role="radio"][data-filter]').forEach(function (el) {
      el.addEventListener("click", function () {
        selectFilter(el.getAttribute("data-filter"));
      });
    });

    stateTrigger.addEventListener("click", function (e) {
      e.stopPropagation();
      state.filterPopOpen = !state.filterPopOpen;
      statePop.hidden = !state.filterPopOpen;
      stateTrigger.setAttribute("aria-expanded", String(state.filterPopOpen));
      if (state.filterPopOpen) {
        var r = stateTrigger.getBoundingClientRect();
        var w = Math.min(232, window.innerWidth - 16);
        statePop.style.width = w + "px";
        statePop.style.left = Math.max(8, Math.min(r.right - w, window.innerWidth - w - 8)) + "px";
        statePop.style.top = (r.bottom + 8) + "px";
      }
    });

    // Dismiss popovers on outside click / Escape
    doc.addEventListener("click", function (e) {
      if (state.popoverOpen && !auditSlot.contains(e.target) && !auditPop.contains(e.target)) {
        state.popoverOpen = false;
        renderAuditUI();
      }
      if (state.filterPopOpen && !stateTrigger.contains(e.target) && !statePop.contains(e.target)) {
        state.filterPopOpen = false;
        statePop.hidden = true;
        stateTrigger.setAttribute("aria-expanded", "false");
      }
    });

    doc.addEventListener("keydown", function (e) {
      if (e.key === "Escape") {
        if (state.popoverOpen) {
          state.popoverOpen = false;
          renderAuditUI();
        }
        if (state.filterPopOpen) {
          state.filterPopOpen = false;
          statePop.hidden = true;
          stateTrigger.setAttribute("aria-expanded", "false");
        }
      }
    });

    // Topic snippet collapsible toggle
    topicSnippetToggle.addEventListener("click", function () {
      state.topicSnippetOpen = !state.topicSnippetOpen;
      topicSnippetBody.hidden = !state.topicSnippetOpen;
      topicSnippetToggle.textContent = state.topicSnippetOpen ? "접기" : "펼치기";
      topicSnippetToggle.setAttribute("aria-expanded", String(state.topicSnippetOpen));
    });

    if (window.ResizeObserver) {
      new ResizeObserver(function () {
        fitToolbar();
      }).observe(toolbar);
    }
    window.addEventListener("resize", fitToolbar);
  }

  root.setAttribute("data-theme", state.theme);
  bindEvents();
  syncControlButtons();
  renderAuditUI();
})();
