/* ==========================================================================
   Werkschaft Preview Card Long-Press Refresh (0.75s) -> Live File Tracking
   Uses MockTrackingApi (./mock-api.js) with zero external dependencies.
   ========================================================================== */
(function () {
  "use strict";

  var Api = window.MockTrackingApi;
  if (!Api) return;

  var HOLD_DURATION_MS = 750;

  var ICONS = {
    "file-code": '<path d="M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z"/><path d="M14 2v5a1 1 0 0 0 1 1h5"/><path d="M10 12.5 8 15l2 2.5"/><path d="m14 12.5 2 2.5-2 2.5"/>',
    "file-text": '<path d="M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z"/><path d="M14 2v5a1 1 0 0 0 1 1h5"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
    "image": '<rect width="18" height="18" x="3" y="3" rx="2" ry="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/>',
    "eye": '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>',
    "refresh-cw": '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
    "x": '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
    "save": '<path d="M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z"/><path d="M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7"/><path d="M7 3v4a1 1 0 0 0 1 1h7"/>',
    "rotate-ccw": '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>',
    "alert-triangle": '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
    "info": '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>',
    "plus": '<path d="M12 5v14M5 12h14"/>',
    "minus": '<path d="M5 12h14"/>'
  };

  function svgIcon(name) {
    return '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' + (ICONS[name] || ICONS["file-text"]) + "</svg>";
  }

  function escHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function shortSha(sha) {
    return sha ? String(sha).slice(0, 8) : "--------";
  }

  function lineCount(txt) {
    if (!txt) return 1;
    return String(txt).replace(/\r\n/g, "\n").split("\n").length;
  }

  function renderYamlLines(text, changedLineSet) {
    var pre = document.createElement("pre");
    pre.className = "pv-txt chroma";
    var lines = String(text || "").replace(/\r\n/g, "\n").split("\n");

    lines.forEach(function (ln, idx) {
      var row = document.createElement("span");
      row.className = "pv-code-line" + (changedLineSet && changedLineSet[idx] ? " is-line-flash" : "");

      var trimmed = ln.trimStart();
      if (!ln) {
        row.textContent = " ";
        pre.appendChild(row);
        return;
      }
      if (trimmed.charAt(0) === "#") {
        var cSpan = document.createElement("span");
        cSpan.className = "t-c";
        cSpan.textContent = ln;
        row.appendChild(cSpan);
        pre.appendChild(row);
        return;
      }
      var kv = ln.match(/^(\s*)([A-Za-z0-9_.-]+)(\s*:\s*)(.*)$/);
      if (kv) {
        if (kv[1]) row.appendChild(document.createTextNode(kv[1]));
        var kSpan = document.createElement("span");
        kSpan.className = "t-k";
        kSpan.textContent = kv[2];
        row.appendChild(kSpan);
        row.appendChild(document.createTextNode(kv[3]));
        var val = kv[4];
        if (val) {
          var vSpan = document.createElement("span");
          if (/^["'].*["']$/.test(val.trim())) vSpan.className = "t-s";
          else if (/^(true|false|null|\d+(?:\.\d+)?)$/.test(val.trim())) vSpan.className = "t-m";
          vSpan.textContent = val;
          row.appendChild(vSpan);
        }
        pre.appendChild(row);
        return;
      }
      row.textContent = ln;
      pre.appendChild(row);
    });

    return pre;
  }

  // --------------------------------------------------------------------------
  // Application State
  // --------------------------------------------------------------------------
  var state = {
    surfaceId: "text",
    widthMode: "wide",
    file: null,
    viewOnly: true,
    baseText: "",
    draftText: "",
    baseSha256: "",
    tracking: false,
    lastSyncAt: "",
    lastSyncEpochMs: 0,
    debouncePending: 0,
    simWritesTotal: 0,
    simRefreshesTotal: 0,
    simLogMsg: "새로고침 버튼을 0.75초 꾹 눌러 실시간 트래킹을 시작한 뒤 이벤트를 발생시켜 보세요.",
    saving: false,
    briefState: "", // "saved" | "refreshed" | ""
    guard: null, // { mode: "relock" | "reload_from_edit" | "track_from_edit" }
    conflict: null,
    trackingStopBanner: "",
    watchErrorBanner: "",
    eyePopOpen: false,
    eyePopHover: false,
    frameZoom: 1,
    htmlScrollTop: 0,
    htmlScrollLeft: 0,
    textScrollTop: 0,
    textScrollLeft: 0,
    imageScrollTop: 0,
    imageScrollLeft: 0,
    pendingFrameFlash: false
  };

  var timers = {
    briefState: 0,
    eyeFlash: 0,
    eyePop: 0,
    stopBanner: 0,
    cardFlash: 0,
    spin: 0,
    trackPop: 0,
    relTick: 0
  };

  var hold = {
    active: false,
    completed: false,
    rafId: 0,
    startTime: 0,
    perimeter: 72,
    source: "",
    lastHandledUpAt: 0
  };

  var dom = {
    stage: document.getElementById("stage"),
    cardHost: document.getElementById("card-host"),
    segSurface: document.getElementById("seg-surface"),
    segWidth: document.getElementById("seg-width"),
    readout: document.getElementById("readout"),
    simBadge: document.getElementById("sim-badge"),
    btnSimAtomic: document.getElementById("btn-sim-atomic"),
    btnSimBurst: document.getElementById("btn-sim-burst"),
    btnSimError: document.getElementById("btn-sim-error"),
    btnSimRestore: document.getElementById("btn-sim-restore"),
    simLogMsg: document.getElementById("sim-log-msg"),
    simLogMeta: document.getElementById("sim-log-meta")
  };

  var cardDom = null;

  function clearTimer(key) {
    if (timers[key]) {
      clearTimeout(timers[key]);
      timers[key] = 0;
    }
  }

  function isDirty() {
    return !!(state.file && state.file.writable && !state.viewOnly && state.draftText !== state.baseText);
  }

  function isEditing() {
    return !!(state.file && state.file.writable && !state.viewOnly);
  }

  function currentScrollTop() {
    if (state.surfaceId === "html") return Math.round(state.htmlScrollTop);
    if (state.surfaceId === "image") {
      return cardDom && cardDom.body ? Math.round(cardDom.body.scrollTop) : Math.round(state.imageScrollTop);
    }
    return cardDom && cardDom.body ? Math.round(cardDom.body.scrollTop) : Math.round(state.textScrollTop);
  }

  function saveCurrentBodyScroll() {
    if (!cardDom || !cardDom.body) return;
    if (state.surfaceId === "text" && state.viewOnly) {
      state.textScrollTop = cardDom.body.scrollTop;
      state.textScrollLeft = cardDom.body.scrollLeft;
    } else if (state.surfaceId === "image") {
      state.imageScrollTop = cardDom.body.scrollTop;
      state.imageScrollLeft = cardDom.body.scrollLeft;
    }
  }

  function formatCompactRelTime(epochMs) {
    if (!epochMs) return "0초";
    var sec = Math.max(0, Math.floor((Date.now() - epochMs) / 1000));
    if (sec < 60) return sec + "초";
    var min = Math.floor(sec / 60);
    if (min < 60) return min + "분";
    return Math.floor(min / 60) + "시간+";
  }

  function updateRefreshTooltipAndRel() {
    if (!cardDom || !cardDom.refreshBtn) return;
    var rbtn = cardDom.refreshBtn;
    var editing = isEditing();
    var dirty = isDirty();
    var rel = formatCompactRelTime(state.lastSyncEpochMs);

    if (cardDom.refreshRel) {
      cardDom.refreshRel.textContent = state.tracking ? rel : "";
    }

    if (editing) {
      rbtn.title = dirty
        ? "클릭: 새로고침 · 꾹 누르기(0.75초): 트래킹 전환 (미저장 확인)"
        : "클릭: 새로고침 · 꾹 누르기(0.75초): 편집 종료 후 트래킹 시작 (편집 모드와 동시 사용 불가)";
    } else if (state.tracking) {
      var syncClock = state.lastSyncAt || Api.nowClock();
      rbtn.title = "실시간 감시 중 · 마지막 갱신 " + rel + " 전 (" + syncClock + ") · 클릭: 즉시 새로고침 · 0.75초 길게 누르기: 감시 종료";
    } else {
      rbtn.title = "클릭: 새로고침 · 꾹 누르기(0.75초): 트래킹 모드 전환";
    }
    rbtn.setAttribute("aria-label", rbtn.title);
  }

  function stopRelTicker() {
    if (timers.relTick) {
      clearInterval(timers.relTick);
      timers.relTick = 0;
    }
  }

  function startRelTicker() {
    stopRelTicker();
    updateRefreshTooltipAndRel();
    timers.relTick = setInterval(function () {
      if (!state.tracking) {
        stopRelTicker();
        return;
      }
      updateRefreshTooltipAndRel();
    }, 1000);
  }

  // --------------------------------------------------------------------------
  // Tracking Mode Lifecycle
  // --------------------------------------------------------------------------
  function startTracking() {
    if (!state.file || state.file.missing) return;
    if (state.tracking) return;

    state.tracking = true;
    state.lastSyncAt = Api.nowClock();
    state.lastSyncEpochMs = Date.now();
    state.watchErrorBanner = "";
    state.trackingStopBanner = "";
    state.debouncePending = 0;
    startRelTicker();

    Api.subscribeWatch(state.surfaceId, {
      onDebounce: function (info) {
        if (!state.tracking) return;
        state.debouncePending = info.pendingCount;
        state.simWritesTotal += 1;
        state.simLogMsg = "wsdirwatch 연속 쓰기 감지 (" + info.pendingCount + "/" + info.totalPlanned + ") — 240ms 디바운스 병합 대기 중…";
        syncSimulatorBar();
        syncReadout();
      },
      onPush: function (ev) {
        if (!state.tracking || !ev || !ev.data) return;
        state.debouncePending = 0;
        if (ev.kind === "atomic") {
          state.simWritesTotal += 1;
        }
        state.simRefreshesTotal += 1;
        state.lastSyncAt = ev.data.updatedAt || Api.nowClock();
        state.lastSyncEpochMs = Date.now();
        state.simLogMsg = ev.kind === "debounce"
          ? "연속 쓰기 " + ev.coalescedWrites + "건 → 1회 인라인 새로고침으로 병합 반영 (rev " + ev.data.rev + ", " + state.lastSyncAt + ")"
          : "wsdirwatch 원자 저장 푸시 수신 → 즉시 인라인 갱신 (rev " + ev.data.rev + ", " + state.lastSyncAt + ")";

        applyInlineDataRefresh(ev.data, { fromWatch: true });
        syncHeaderState();
        syncFooter();
        syncSimulatorBar();
        syncReadout();
      },
      onError: function (err) {
        state.tracking = false;
        state.debouncePending = 0;
        stopRelTicker();
        if (state.file) state.file.missing = true;
        state.watchErrorBanner = (err && err.message) || "감시 중단됨 — 수동 새로고침 모드로 전환";
        state.simLogMsg = "감시 오류 발생 (" + ((err && err.code) || "ENOENT") + ") — 자동 감시를 중지하고 수동 새로고침 모드로 전환했습니다.";
        renderBanners();
        syncHeaderState();
        syncFooter();
        syncSimulatorBar();
        syncReadout();
      }
    });

    // If disk drifted while untracked, bring card up to date on track start
    Api.loadPreview(state.surfaceId).then(function (res) {
      if (!res.ok || !state.tracking) return;
      if (res.data.sha256 !== state.baseSha256) {
        state.lastSyncAt = res.data.updatedAt || Api.nowClock();
        state.lastSyncEpochMs = Date.now();
        applyInlineDataRefresh(res.data, { fromWatch: true });
      }
      syncHeaderState();
      syncFooter();
      syncSimulatorBar();
      syncReadout();
    });

    state.simLogMsg = "실시간 파일 트래킹 시작됨 (" + state.file.name + ") — wsdirwatch 구독 활성";
    triggerTrackPop();
    syncHeaderState();
    syncFooter();
    syncSimulatorBar();
    syncReadout();
  }

  function stopTracking(opts) {
    opts = opts || {};
    if (!state.tracking) return;
    state.tracking = false;
    state.debouncePending = 0;
    stopRelTicker();
    Api.unsubscribeWatch(state.surfaceId);

    if (opts.reason === "edit") {
      clearTimer("stopBanner");
      state.trackingStopBanner = "편집 모드 전환으로 실시간 트래킹을 중지했습니다";
      state.simLogMsg = "편집 모드 전환으로 실시간 트래킹이 자동 중지되었습니다.";
      timers.stopBanner = setTimeout(function () {
        state.trackingStopBanner = "";
        renderBanners();
        syncReadout();
      }, 4500);
    } else if (!opts.silent) {
      state.simLogMsg = "실시간 트래킹을 중지하고 수동 새로고침 모드로 전환했습니다.";
    }

    renderBanners();
    syncHeaderState();
    syncFooter();
    syncSimulatorBar();
    syncReadout();
  }

  function triggerTrackPop() {
    if (!cardDom || !cardDom.refreshBtn) return;
    clearTimer("trackPop");
    var btn = cardDom.refreshBtn;
    btn.classList.remove("is-track-pop");
    void btn.offsetWidth;
    btn.classList.add("is-track-pop");
    timers.trackPop = setTimeout(function () {
      btn.classList.remove("is-track-pop");
    }, 340);
  }

  function triggerSpin() {
    if (!cardDom || !cardDom.refreshBtn) return;
    clearTimer("spin");
    var btn = cardDom.refreshBtn;
    btn.classList.remove("is-spinning");
    void btn.offsetWidth;
    btn.classList.add("is-spinning");
    timers.spin = setTimeout(function () {
      btn.classList.remove("is-spinning");
    }, 440);
  }

  function triggerCardFlash(cls) {
    if (!cardDom || !cardDom.card) return;
    clearTimer("cardFlash");
    var c = cardDom.card;
    c.classList.remove("is-watch-flash", "is-manual-flash");
    void c.offsetWidth;
    c.classList.add(cls);
    timers.cardFlash = setTimeout(function () {
      c.classList.remove("is-watch-flash", "is-manual-flash");
    }, 980);
  }

  function setBriefState(kind) {
    clearTimer("briefState");
    state.briefState = kind;
    syncHeaderState();
    timers.briefState = setTimeout(function () {
      state.briefState = "";
      syncHeaderState();
    }, 2000);
  }

  // --------------------------------------------------------------------------
  // Inline Refresh & Scroll Preservation
  // --------------------------------------------------------------------------
  function applyInlineDataRefresh(data, opts) {
    opts = opts || {};
    var prevFile = state.file;
    state.file = data;
    state.baseText = data.text;
    state.draftText = data.text;
    state.baseSha256 = data.sha256;
    state.conflict = null;

    if (!cardDom) {
      renderCardFull();
      return;
    }

    if (data.kind === "text") {
      if (state.viewOnly) {
        saveCurrentBodyScroll();
        var changedMap = {};
        if (opts.fromWatch && Array.isArray(data.changedLines)) {
          data.changedLines.forEach(function (idx) { changedMap[idx] = true; });
        }
        renderTextViewBody(changedMap);
        cardDom.body.scrollTop = state.textScrollTop;
        cardDom.body.scrollLeft = state.textScrollLeft;
      } else {
        // Reloaded cleanly while in Edit mode
        if (cardDom.editor) cardDom.editor.value = state.draftText;
      }
    } else if (data.kind === "frame") {
      if (cardDom.frame && cardDom.frame.contentWindow && prevFile && !prevFile.missing) {
        cardDom.frame.contentWindow.postMessage({
          type: "pv-frame-patch",
          html: data.htmlBody
        }, "*");
      } else {
        state.pendingFrameFlash = !!opts.fromWatch;
        renderFrameBody();
      }
    } else if (data.kind === "image") {
      saveCurrentBodyScroll();
      if (cardDom.img) {
        cardDom.img.src = data.imageSrc;
        if (cardDom.imgWrap) {
          cardDom.imgWrap.classList.remove("is-img-flash");
          void cardDom.imgWrap.offsetWidth;
          cardDom.imgWrap.classList.add("is-img-flash");
        }
        cardDom.body.scrollTop = state.imageScrollTop;
        cardDom.body.scrollLeft = state.imageScrollLeft;
      } else {
        renderImageBody();
      }
    }

    if (opts.fromWatch) {
      triggerCardFlash("is-watch-flash");
    } else {
      triggerCardFlash("is-manual-flash");
      setBriefState("refreshed");
    }
  }

  function performOneShotRefresh() {
    if (!state.file) return;
    if (isDirty()) {
      state.guard = { mode: "reload_from_edit" };
      renderBanners();
      syncReadout();
      return;
    }

    triggerSpin();
    Api.loadPreview(state.surfaceId).then(function (res) {
      if (state.surfaceId !== (state.file && state.file.id)) return;
      if (!res.ok) {
        if (state.file) state.file.missing = true;
        renderMissingBody(res.message || "파일을 찾을 수 없습니다");
        syncHeaderState();
        syncFooter();
        syncSimulatorBar();
        syncReadout();
        return;
      }
      state.lastSyncAt = res.data.updatedAt || Api.nowClock();
      state.lastSyncEpochMs = Date.now();
      applyInlineDataRefresh(res.data, { fromWatch: false });
      state.simLogMsg = "수동 1회 새로고침 완료 (rev " + res.data.rev + ", " + state.lastSyncAt + ")";
      syncHeaderState();
      syncFooter();
      syncSimulatorBar();
      syncReadout();
    });
  }

  // --------------------------------------------------------------------------
  // 0.75s Long-Press Hold State Machine on Refresh Button (Dynamic Rect Ring)
  // --------------------------------------------------------------------------
  function configureHoldRing() {
    if (!cardDom || !cardDom.refreshBtn || !cardDom.holdRing || !cardDom.holdTrack || !cardDom.holdArc) {
      hold.perimeter = 72;
      return;
    }
    var w = Math.max(26, cardDom.refreshBtn.offsetWidth || 26);
    var h = Math.max(26, cardDom.refreshBtn.offsetHeight || 26);
    var inset = 1.25;
    var rw = Math.max(1, w - inset * 2);
    var rh = Math.max(1, h - inset * 2);
    var rx = state.tracking ? (rh / 2) : Math.min(6.5, rw / 2, rh / 2);
    var r = Math.min(rx, rw / 2, rh / 2);
    var perimeter = 2 * (Math.max(0, rw - 2 * r) + Math.max(0, rh - 2 * r)) + 2 * Math.PI * r;

    hold.perimeter = perimeter;
    cardDom.holdRing.setAttribute("viewBox", "0 0 " + w + " " + h);
    [cardDom.holdTrack, cardDom.holdArc].forEach(function (el) {
      el.setAttribute("x", String(inset));
      el.setAttribute("y", String(inset));
      el.setAttribute("width", String(rw));
      el.setAttribute("height", String(rh));
      el.setAttribute("rx", String(r));
      el.setAttribute("ry", String(r));
    });
    cardDom.holdArc.style.strokeDasharray = perimeter.toFixed(2);
    cardDom.holdArc.style.strokeDashoffset = perimeter.toFixed(2);
  }

  function setRingProgress(ratio) {
    if (!cardDom || !cardDom.holdArc) return;
    var clamped = Math.max(0, Math.min(1, ratio));
    cardDom.holdArc.style.strokeDashoffset = (hold.perimeter * (1 - clamped)).toFixed(2);
  }

  function cancelHoldUi() {
    if (hold.rafId) {
      cancelAnimationFrame(hold.rafId);
      hold.rafId = 0;
    }
    hold.active = false;
    if (cardDom && cardDom.refreshBtn) {
      cardDom.refreshBtn.classList.remove("is-holding");
    }
    if (cardDom && cardDom.holdTip) {
      cardDom.holdTip.classList.remove("is-open", "is-stop");
    }
    setRingProgress(0);
  }

  function completeLongPress() {
    hold.completed = true;
    cancelHoldUi();

    if (state.file && state.file.missing && !state.tracking) {
      state.simLogMsg = "삭제된 파일은 감시할 수 없습니다 — 먼저 '삭제된 파일 복원'을 누르세요.";
      syncSimulatorBar();
      return;
    }

    if (isEditing()) {
      if (isDirty()) {
        state.guard = { mode: "track_from_edit" };
        renderBanners();
        syncReadout();
        return;
      }
      // Clean edit mode -> exit edit mode and start tracking
      state.viewOnly = true;
      state.conflict = null;
      state.guard = null;
      renderCardFull();
      startTracking();
      return;
    }

    if (state.tracking) {
      stopTracking({ reason: "user" });
      triggerTrackPop();
    } else {
      startTracking();
    }
  }

  function startHold(source) {
    if (hold.active || !cardDom || !cardDom.refreshBtn) return;
    hold.active = true;
    hold.completed = false;
    hold.source = source;
    hold.startTime = performance.now();

    configureHoldRing();
    cardDom.refreshBtn.classList.add("is-holding");
    setRingProgress(0);

    if (cardDom.holdTip) {
      cardDom.holdTip.classList.toggle("is-stop", state.tracking);
      cardDom.holdTip.classList.add("is-open");
    }

    function step(now) {
      if (!hold.active) return;
      var elapsed = now - hold.startTime;
      var ratio = Math.min(1, elapsed / HOLD_DURATION_MS);
      setRingProgress(ratio);

      if (cardDom && cardDom.holdTip) {
        var rem = Math.max(0, (HOLD_DURATION_MS - elapsed) / 1000).toFixed(2);
        if (state.tracking) {
          cardDom.holdTip.textContent = "트래킹 중지 중… " + rem + "초";
        } else if (isEditing()) {
          cardDom.holdTip.textContent = "편집 종료 후 트래킹 전환… " + rem + "초";
        } else {
          cardDom.holdTip.textContent = "트래킹 모드 전환 중… " + rem + "초";
        }
      }

      if (elapsed >= HOLD_DURATION_MS) {
        completeLongPress();
        return;
      }
      hold.rafId = requestAnimationFrame(step);
    }

    hold.rafId = requestAnimationFrame(step);
  }

  // --------------------------------------------------------------------------
  // Text/Code Edit Mode & Eye View-Only Lock
  // --------------------------------------------------------------------------
  function hideEyePopover() {
    clearTimer("eyePop");
    state.eyePopOpen = false;
    if (cardDom && cardDom.eyePop) cardDom.eyePop.classList.remove("is-open");
  }

  function scheduleEyePopoverFade() {
    clearTimer("eyePop");
    timers.eyePop = setTimeout(function () {
      if (!state.eyePopHover) hideEyePopover();
    }, 2500);
  }

  function triggerLockedKeyFeedback() {
    if (!cardDom || !cardDom.eyeBtn || !state.file || !state.file.writable) return;
    clearTimer("eyeFlash");
    var btn = cardDom.eyeBtn;
    btn.classList.remove("is-denied-flash");
    void btn.offsetWidth;
    btn.classList.add("is-denied-flash");
    timers.eyeFlash = setTimeout(function () {
      btn.classList.remove("is-denied-flash");
    }, 920);

    if (cardDom.eyePop) {
      state.eyePopOpen = true;
      cardDom.eyePop.classList.add("is-open");
      scheduleEyePopoverFade();
    }
  }

  function isEditAttemptKey(e) {
    if (!e || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return false;
    if (e.key === "Backspace" || e.key === "Delete" || e.key === "Enter") return true;
    return typeof e.key === "string" && e.key.length === 1;
  }

  function unlockEditing() {
    if (!state.file || !state.file.writable || state.file.missing) return;
    hideEyePopover();
    saveCurrentBodyScroll();

    if (state.tracking) {
      stopTracking({ reason: "edit" });
    }

    state.viewOnly = false;
    state.guard = null;
    renderCardFull();
    syncSimulatorBar();
    syncReadout();

    if (cardDom && cardDom.editor) {
      cardDom.editor.focus();
      var len = cardDom.editor.value.length;
      cardDom.editor.setSelectionRange(len, len);
    }
  }

  function requestRelock() {
    if (isDirty()) {
      state.guard = { mode: "relock" };
      renderBanners();
      syncReadout();
      return;
    }
    state.viewOnly = true;
    state.conflict = null;
    state.guard = null;
    state.trackingStopBanner = "";
    renderCardFull();
    syncSimulatorBar();
    syncReadout();
  }

  function saveDraft(opts) {
    opts = opts || {};
    if (!state.file || !state.file.writable || state.saving) return Promise.resolve(false);
    var expected = opts.forceSha256 || state.baseSha256;
    if (!opts.force && !isDirty()) return Promise.resolve(true);

    state.saving = true;
    syncHeaderState();

    return Api.saveFile({
      id: state.file.id,
      text: state.draftText,
      expected_sha256: expected,
      force: !!opts.force
    }).then(function (res) {
      state.saving = false;
      if (res.ok) {
        state.baseText = state.draftText;
        state.baseSha256 = res.sha256;
        state.file.sha256 = res.sha256;
        state.file.rev = res.rev;
        state.file.updatedAt = res.updated_at;
        state.conflict = null;
        state.guard = null;
        setBriefState("saved");
        renderBanners();
        syncHeaderState();
        syncFooter();
        syncReadout();
        return true;
      }
      if (res.status === 409) {
        state.guard = null;
        state.conflict = res;
        renderBanners();
        syncHeaderState();
        syncReadout();
        return false;
      }
      if (res.status === 404) {
        state.file.missing = true;
        state.guard = null;
        state.watchErrorBanner = res.message || "파일이 디스크에서 삭제되었습니다";
        renderBanners();
        syncHeaderState();
        syncSimulatorBar();
        syncReadout();
        return false;
      }
      syncHeaderState();
      return false;
    });
  }

  function revertDraft() {
    if (!state.file) return;
    state.draftText = state.baseText;
    state.guard = null;
    state.conflict = null;
    if (cardDom && cardDom.editor) cardDom.editor.value = state.draftText;
    renderBanners();
    syncHeaderState();
    syncFooter();
    syncReadout();
  }

  // --------------------------------------------------------------------------
  // Surface Switching & Card Rendering
  // --------------------------------------------------------------------------
  function loadSurface(id) {
    if (state.tracking) {
      Api.unsubscribeWatch(state.surfaceId);
    }
    clearTimer("briefState");
    clearTimer("eyeFlash");
    clearTimer("eyePop");
    clearTimer("stopBanner");
    clearTimer("cardFlash");
    stopRelTicker();
    cancelHoldUi();

    state.surfaceId = id;
    state.tracking = false;
    state.viewOnly = true;
    state.debouncePending = 0;
    state.guard = null;
    state.conflict = null;
    state.trackingStopBanner = "";
    state.watchErrorBanner = "";
    state.eyePopOpen = false;
    state.briefState = "";
    state.frameZoom = 1;
    state.htmlScrollTop = 0;
    state.htmlScrollLeft = 0;
    state.textScrollTop = 0;
    state.textScrollLeft = 0;
    state.imageScrollTop = 0;
    state.imageScrollLeft = 0;

    syncDemoTabs();
    Api.loadPreview(id).then(function (res) {
      if (state.surfaceId !== id) return;
      if (!res.ok) {
        if (state.file) state.file.missing = true;
        renderMissingBody(res.message || "파일을 찾을 수 없습니다");
        syncSimulatorBar();
        syncReadout();
        return;
      }
      state.file = res.data;
      state.baseText = res.data.text;
      state.draftText = res.data.text;
      state.baseSha256 = res.data.sha256;
      state.lastSyncAt = res.data.updatedAt;
      state.simLogMsg = "카드 로드됨 (" + res.data.name + ") · 새로고침을 0.75초 꾹 눌러 트래킹을 시작하세요.";

      renderCardFull();
      syncSimulatorBar();
      syncReadout();
    });
  }

  function kindBadgeLabel(f) {
    if (f.kind === "frame") return "HTML";
    if (f.kind === "image") return "이미지";
    return "텍스트";
  }

  function iconNameForFile(f) {
    if (f.kind === "frame") return "file-code";
    if (f.kind === "image") return "image";
    return "file-code";
  }

  function renderCardFull() {
    var host = dom.cardHost;
    host.textContent = "";
    cardDom = null;

    var f = state.file;
    if (!f) return;

    var card = document.createElement("article");
    card.className = "bcard";
    card.setAttribute("data-kind", "preview");
    card.setAttribute("data-preview-kind", f.kind);

    var inner = document.createElement("div");
    inner.className = "bc-in";

    var headWrap = document.createElement("div");
    headWrap.className = "bc-head-wrap";

    var hd = document.createElement("header");
    hd.className = "bc-hd";

    var ic = document.createElement("span");
    ic.className = "bc-ic";
    ic.innerHTML = svgIcon(iconNameForFile(f));

    var nm = document.createElement("span");
    nm.className = "bc-nm";
    nm.textContent = f.name;
    nm.title = f.name;

    var sub = document.createElement("span");
    sub.className = "bc-sub";
    sub.textContent = f.path;
    sub.title = f.root + "/" + f.path;

    var kind = document.createElement("span");
    kind.className = "bc-kind";
    kind.textContent = kindBadgeLabel(f);

    var statePill = document.createElement("span");
    statePill.className = "pv-state-pill";
    statePill.hidden = true;

    var acts = document.createElement("span");
    acts.className = "bc-acts";

    var eyeBtn = null;
    if (f.writable) {
      eyeBtn = document.createElement("button");
      eyeBtn.type = "button";
      eyeBtn.className = "ibtn pv-eye-btn";
      eyeBtn.innerHTML = svgIcon("eye");
      eyeBtn.addEventListener("click", function () {
        if (state.viewOnly) unlockEditing();
        else requestRelock();
      });
      acts.appendChild(eyeBtn);
    }

    // Refresh / 0.75s Long-Press Track button (expands smoothly into compact live pill)
    var refreshBtn = document.createElement("button");
    refreshBtn.type = "button";
    refreshBtn.className = "ibtn pv-refresh-btn";
    refreshBtn.innerHTML =
      '<span class="pv-refresh-dot" aria-hidden="true"></span>' +
      svgIcon("refresh-cw") +
      '<span class="pv-refresh-rel" aria-hidden="true"></span>' +
      '<svg class="pv-hold-ring" viewBox="0 0 26 26" aria-hidden="true">' +
      '  <rect class="pv-hold-track" x="1.25" y="1.25" width="23.5" height="23.5" rx="6.5" ry="6.5"/>' +
      '  <rect class="pv-hold-arc" x="1.25" y="1.25" width="23.5" height="23.5" rx="6.5" ry="6.5"/>' +
      "</svg>";

    refreshBtn.addEventListener("pointerdown", function (e) {
      if (e.pointerType === "mouse" && e.button !== 0) return;
      e.preventDefault();
      startHold("pointer");
    });

    refreshBtn.addEventListener("pointerup", function () {
      if (!hold.active) return;
      var wasCompleted = hold.completed;
      cancelHoldUi();
      hold.lastHandledUpAt = performance.now();
      if (!wasCompleted) performOneShotRefresh();
    });

    refreshBtn.addEventListener("pointerleave", function () {
      if (hold.active && hold.source === "pointer") {
        cancelHoldUi();
      }
    });

    refreshBtn.addEventListener("pointercancel", function () {
      if (hold.active) cancelHoldUi();
    });

    refreshBtn.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && hold.active) {
        e.preventDefault();
        cancelHoldUi();
        return;
      }
      if ((e.key === "Enter" || e.key === " ") && !e.repeat && !hold.active) {
        e.preventDefault();
        startHold("keyboard");
      }
    });

    refreshBtn.addEventListener("keyup", function (e) {
      if ((e.key === "Enter" || e.key === " ") && hold.active && hold.source === "keyboard") {
        e.preventDefault();
        var wasCompleted = hold.completed;
        cancelHoldUi();
        hold.lastHandledUpAt = performance.now();
        if (!wasCompleted) performOneShotRefresh();
      }
    });

    refreshBtn.addEventListener("click", function (e) {
      // Fallback only for programmatic .click() without pointer/keyboard hold
      if (performance.now() - hold.lastHandledUpAt > 120 && e.detail === 0) {
        performOneShotRefresh();
      }
    });

    acts.appendChild(refreshBtn);

    hd.appendChild(ic);
    hd.appendChild(nm);
    hd.appendChild(sub);
    hd.appendChild(kind);
    hd.appendChild(statePill);
    hd.appendChild(acts);
    headWrap.appendChild(hd);

    // Editing Sub-Header Bar (.bc-edbar)
    var edBar = document.createElement("div");
    edBar.className = "bc-edbar";
    edBar.hidden = !isEditing();

    var edL = document.createElement("div");
    edL.className = "bc-edbar-l";
    if (f.writable) {
      var edTag = document.createElement("span");
      edTag.className = "pv-ed-tag";
      edTag.innerHTML = '<span class="pv-ed-dot" aria-hidden="true"></span><span>편집 모드</span>';
      edL.appendChild(edTag);

      var incompat = document.createElement("span");
      incompat.className = "pv-incompat-chip";
      incompat.textContent = "트래킹 비활성";
      incompat.title = "편집 모드에서는 실시간 트래킹을 함께 사용할 수 없습니다";
      edL.appendChild(incompat);
    }

    var edR = document.createElement("div");
    edR.className = "bc-edbar-r";

    var revertBtn = document.createElement("button");
    revertBtn.type = "button";
    revertBtn.className = "pv-act-btn ghost";
    revertBtn.innerHTML = svgIcon("rotate-ccw") + "<span>되돌리기</span>";
    revertBtn.addEventListener("click", revertDraft);

    var saveBtn = document.createElement("button");
    saveBtn.type = "button";
    saveBtn.className = "pv-act-btn primary";
    saveBtn.innerHTML = svgIcon("save") + '<span>저장</span><kbd class="pv-kbd">Ctrl+S</kbd>';
    saveBtn.addEventListener("click", function () { saveDraft(); });

    edR.appendChild(revertBtn);
    edR.appendChild(saveBtn);
    edBar.appendChild(edL);
    edBar.appendChild(edR);
    headWrap.appendChild(edBar);

    // Hold Progress Floating Tip
    var holdTip = document.createElement("div");
    holdTip.className = "pv-hold-tip";
    holdTip.setAttribute("aria-live", "polite");
    headWrap.appendChild(holdTip);

    // Anchored Eye Popover Tooltip
    var eyePop = null;
    if (f.writable) {
      eyePop = document.createElement("div");
      eyePop.className = "pv-eye-pop";
      eyePop.setAttribute("role", "status");
      eyePop.setAttribute("aria-live", "polite");

      var eyePopDot = document.createElement("span");
      eyePopDot.className = "pv-eye-pop-dot";
      eyePopDot.setAttribute("aria-hidden", "true");

      var eyePopAct = document.createElement("button");
      eyePopAct.type = "button";
      eyePopAct.className = "pv-eye-pop-act";
      eyePopAct.textContent = "보기 전용 모드입니다 · 눌러서 해제하기";
      eyePopAct.addEventListener("click", unlockEditing);

      var eyePopX = document.createElement("button");
      eyePopX.type = "button";
      eyePopX.className = "pv-eye-pop-x";
      eyePopX.title = "닫기";
      eyePopX.setAttribute("aria-label", "알림 닫기");
      eyePopX.innerHTML = svgIcon("x");
      eyePopX.addEventListener("click", hideEyePopover);

      eyePop.addEventListener("mouseenter", function () {
        state.eyePopHover = true;
        clearTimer("eyePop");
      });
      eyePop.addEventListener("mouseleave", function () {
        state.eyePopHover = false;
        if (state.eyePopOpen) scheduleEyePopoverFade();
      });

      eyePop.appendChild(eyePopDot);
      eyePop.appendChild(eyePopAct);
      eyePop.appendChild(eyePopX);
      headWrap.appendChild(eyePop);
    }

    var bannerSlot = document.createElement("div");

    var body = document.createElement("div");
    body.className = "bc-body";
    body.addEventListener("scroll", function () {
      saveCurrentBodyScroll();
      syncReadout();
    }, { passive: true });

    body.addEventListener("keydown", function (e) {
      if (!f.writable || !state.viewOnly) return;
      if (e.target && e.target.closest && e.target.closest("button, a, input, textarea")) return;
      if (e.key === "Escape" && state.eyePopOpen) {
        hideEyePopover();
        return;
      }
      if (isEditAttemptKey(e)) {
        e.preventDefault();
        triggerLockedKeyFeedback();
      }
    });

    var foot = document.createElement("div");
    foot.className = "pv-foot";
    var footL = document.createElement("span");
    footL.className = "pv-foot-l";
    var footR = document.createElement("span");
    footR.className = "pv-foot-r";
    foot.appendChild(footL);
    foot.appendChild(footR);

    var grip = document.createElement("div");
    grip.className = "bc-grip";
    grip.setAttribute("aria-hidden", "true");

    inner.appendChild(headWrap);
    inner.appendChild(bannerSlot);
    inner.appendChild(body);
    inner.appendChild(foot);
    inner.appendChild(grip);
    card.appendChild(inner);
    host.appendChild(card);

    cardDom = {
      card: card,
      eyeBtn: eyeBtn,
      eyePop: eyePop,
      refreshBtn: refreshBtn,
      refreshRel: refreshBtn.querySelector(".pv-refresh-rel"),
      holdRing: refreshBtn.querySelector(".pv-hold-ring"),
      holdTrack: refreshBtn.querySelector(".pv-hold-track"),
      holdArc: refreshBtn.querySelector(".pv-hold-arc"),
      holdTip: holdTip,
      statePill: statePill,
      edBar: edBar,
      revertBtn: revertBtn,
      saveBtn: saveBtn,
      bannerSlot: bannerSlot,
      body: body,
      footL: footL,
      footR: footR,
      editor: null,
      frame: null,
      imgWrap: null,
      img: null
    };

    renderBanners();
    renderBody();
    syncHeaderState();
    syncFooter();
  }

  function renderBanners() {
    if (!cardDom) return;
    var slot = cardDom.bannerSlot;
    slot.textContent = "";

    // 1. Auto-stopped tracking notice when entering Edit mode
    if (state.trackingStopBanner) {
      var infoBox = document.createElement("div");
      infoBox.className = "pv-banner info";
      infoBox.setAttribute("role", "status");

      var itop = document.createElement("div");
      itop.className = "pv-banner-top";
      itop.innerHTML = '<span class="pv-banner-ic">' + svgIcon("info") + "</span>";

      var icopy = document.createElement("div");
      icopy.className = "pv-banner-copy";
      var ititle = document.createElement("div");
      ititle.className = "pv-banner-title";
      ititle.textContent = state.trackingStopBanner;
      icopy.appendChild(ititle);
      itop.appendChild(icopy);

      var dismissBtn = document.createElement("button");
      dismissBtn.type = "button";
      dismissBtn.className = "pv-banner-dismiss";
      dismissBtn.title = "닫기";
      dismissBtn.setAttribute("aria-label", "알림 닫기");
      dismissBtn.innerHTML = svgIcon("x");
      dismissBtn.addEventListener("click", function () {
        state.trackingStopBanner = "";
        renderBanners();
      });
      itop.appendChild(dismissBtn);

      infoBox.appendChild(itop);
      slot.appendChild(infoBox);
    }

    // 2. Watch error fallback banner
    if (state.watchErrorBanner) {
      var errBox = document.createElement("div");
      errBox.className = "pv-banner error";
      errBox.setAttribute("role", "alert");

      var etop = document.createElement("div");
      etop.className = "pv-banner-top";
      etop.innerHTML = '<span class="pv-banner-ic">' + svgIcon("alert-triangle") + "</span>";

      var ecopy = document.createElement("div");
      ecopy.className = "pv-banner-copy";
      var etitle = document.createElement("div");
      etitle.className = "pv-banner-title";
      etitle.textContent = state.watchErrorBanner;
      var emeta = document.createElement("div");
      emeta.className = "pv-banner-meta";
      emeta.textContent = "대상 파일이 삭제되거나 이동되어 wsdirwatch 감시를 중지했습니다.";
      ecopy.appendChild(etitle);
      ecopy.appendChild(emeta);
      etop.appendChild(ecopy);

      var eacts = document.createElement("div");
      eacts.className = "pv-banner-acts";

      var bRestore = document.createElement("button");
      bRestore.type = "button";
      bRestore.className = "pv-bact primary";
      bRestore.textContent = "파일 복원 후 다시 감시";
      bRestore.addEventListener("click", function () {
        restoreMissingAndResume(true);
      });

      var bAck = document.createElement("button");
      bAck.type = "button";
      bAck.className = "pv-bact ghost";
      bAck.textContent = "수동 모드 유지";
      bAck.addEventListener("click", function () {
        state.watchErrorBanner = "";
        renderBanners();
      });

      eacts.appendChild(bRestore);
      eacts.appendChild(bAck);
      errBox.appendChild(etop);
      errBox.appendChild(eacts);
      slot.appendChild(errBox);
    }

    // 3. Unsaved-changes guard (Track from dirty Edit mode, Relock, or Reload)
    if (state.guard) {
      var g = state.guard;
      var isTrackGuard = g.mode === "track_from_edit";
      var msg = isTrackGuard
        ? "저장하지 않은 변경사항이 있습니다 — 트래킹 모드는 편집 모드와 함께 사용할 수 없습니다"
        : g.mode === "relock"
          ? "저장하지 않은 변경사항이 있습니다. 보기 전용으로 전환할까요?"
          : "저장하지 않은 변경사항이 있습니다. 디스크에서 다시 불러올까요?";

      var box = document.createElement("div");
      box.className = "pv-banner guard";
      box.setAttribute("role", "alert");

      var top = document.createElement("div");
      top.className = "pv-banner-top";
      top.innerHTML = '<span class="pv-banner-ic">' + svgIcon("alert-triangle") + "</span>";

      var copy = document.createElement("div");
      copy.className = "pv-banner-copy";
      var title = document.createElement("div");
      title.className = "pv-banner-title";
      title.textContent = msg;
      copy.appendChild(title);
      top.appendChild(copy);

      var acts = document.createElement("div");
      acts.className = "pv-banner-acts";

      var bSave = document.createElement("button");
      bSave.type = "button";
      bSave.className = isTrackGuard ? "pv-bact ok" : "pv-bact primary";
      bSave.textContent = isTrackGuard ? "저장 후 트래킹" : "저장 후 계속";
      bSave.addEventListener("click", function () {
        saveDraft().then(function (ok) {
          if (!ok) return;
          if (isTrackGuard) {
            state.viewOnly = true;
            renderCardFull();
            startTracking();
          } else if (g.mode === "relock") {
            state.viewOnly = true;
            renderCardFull();
          } else {
            performOneShotRefresh();
          }
          syncSimulatorBar();
          syncReadout();
        });
      });

      var bDiscard = document.createElement("button");
      bDiscard.type = "button";
      bDiscard.className = "pv-bact danger";
      bDiscard.textContent = isTrackGuard ? "변경 버리고 트래킹" : "변경 버리고 계속";
      bDiscard.addEventListener("click", function () {
        state.draftText = state.baseText;
        state.guard = null;
        if (isTrackGuard) {
          state.viewOnly = true;
          renderCardFull();
          startTracking();
        } else if (g.mode === "relock") {
          state.viewOnly = true;
          renderCardFull();
        } else {
          performOneShotRefresh();
        }
        syncSimulatorBar();
        syncReadout();
      });

      var bCancel = document.createElement("button");
      bCancel.type = "button";
      bCancel.className = "pv-bact ghost";
      bCancel.textContent = "취소";
      bCancel.addEventListener("click", function () {
        state.guard = null;
        renderBanners();
        syncReadout();
        if (cardDom && cardDom.editor) cardDom.editor.focus();
      });

      acts.appendChild(bSave);
      acts.appendChild(bDiscard);
      acts.appendChild(bCancel);
      box.appendChild(top);
      box.appendChild(acts);
      slot.appendChild(box);
    }

    // 4. 409 Conflict banner (if user edited while disk changed)
    if (state.conflict) {
      var c = state.conflict;
      var cbox = document.createElement("div");
      cbox.className = "pv-banner error";
      cbox.setAttribute("role", "alert");

      var ctop = document.createElement("div");
      ctop.className = "pv-banner-top";
      ctop.innerHTML = '<span class="pv-banner-ic">' + svgIcon("alert-triangle") + "</span>";

      var ccopy = document.createElement("div");
      ccopy.className = "pv-banner-copy";
      var ctitle = document.createElement("div");
      ctitle.className = "pv-banner-title";
      ctitle.textContent = "409 충돌 · 편집 중 디스크 파일이 외부에서 변경되었습니다";
      var cmeta = document.createElement("div");
      cmeta.className = "pv-banner-meta";
      cmeta.textContent = "기준 SHA " + shortSha(state.baseSha256) + " → 최신 SHA " + shortSha(c.current_sha256) + " (rev " + c.current_rev + ")";
      ccopy.appendChild(ctitle);
      ccopy.appendChild(cmeta);
      ctop.appendChild(ccopy);

      var cacts = document.createElement("div");
      cacts.className = "pv-banner-acts";

      var cReload = document.createElement("button");
      cReload.type = "button";
      cReload.className = "pv-bact primary";
      cReload.textContent = "디스크 버전 불러오기";
      cReload.addEventListener("click", function () {
        state.conflict = null;
        Api.loadPreview(state.surfaceId).then(function (res) {
          if (!res.ok) return;
          applyInlineDataRefresh(res.data, { fromWatch: false });
          renderBanners();
          syncHeaderState();
          syncFooter();
          syncReadout();
        });
      });

      var cForce = document.createElement("button");
      cForce.type = "button";
      cForce.className = "pv-bact warn";
      cForce.textContent = "내 변경으로 덮어쓰기";
      cForce.addEventListener("click", function () {
        saveDraft({ force: true, forceSha256: c.current_sha256 });
      });

      var cKeep = document.createElement("button");
      cKeep.type = "button";
      cKeep.className = "pv-bact ghost";
      cKeep.textContent = "계속 편집";
      cKeep.addEventListener("click", function () {
        state.conflict = null;
        renderBanners();
      });

      cacts.appendChild(cReload);
      cacts.appendChild(cForce);
      cacts.appendChild(cKeep);
      cbox.appendChild(ctop);
      cbox.appendChild(cacts);
      slot.appendChild(cbox);
    }
  }

  function renderTextViewBody(changedMap) {
    if (!cardDom) return;
    var body = cardDom.body;
    body.textContent = "";
    cardDom.editor = null;
    body.tabIndex = 0;
    body.setAttribute("aria-label", state.file.name + " 보기 전용 미리보기");

    var txtBox = document.createElement("div");
    txtBox.className = "pv-txtbox";
    var lines = document.createElement("div");
    lines.className = "pv-lines";
    lines.appendChild(renderYamlLines(state.baseText, changedMap));
    txtBox.appendChild(lines);
    body.appendChild(txtBox);
  }

  function renderFrameBody() {
    if (!cardDom || !state.file) return;
    var body = cardDom.body;
    body.textContent = "";
    body.removeAttribute("tabindex");

    var box = document.createElement("div");
    box.className = "pv-sand";

    var cap = document.createElement("div");
    cap.className = "pv-cap";
    var capTxt = document.createElement("span");
    capTxt.className = "pv-cap-txt";
    capTxt.textContent = "샌드박스 HTML 프리뷰 · 스크롤 위치 유지";
    cap.appendChild(capTxt);

    var zoomGrp = document.createElement("span");
    zoomGrp.className = "d-zoom-grp";

    var zOut = document.createElement("button");
    zOut.type = "button";
    zOut.className = "ibtn d-zoom-btn";
    zOut.title = "축소";
    zOut.innerHTML = svgIcon("minus");

    var zPct = document.createElement("button");
    zPct.type = "button";
    zPct.className = "d-zoom-pct";
    zPct.title = "배율 초기화 (100%)";

    var zIn = document.createElement("button");
    zIn.type = "button";
    zIn.className = "ibtn d-zoom-btn";
    zIn.title = "확대";
    zIn.innerHTML = svgIcon("plus");

    var stage = document.createElement("div");
    stage.className = "pv-sand-stage";

    function applyZoom(z) {
      state.frameZoom = Math.max(0.75, Math.min(1.5, Math.round(z * 100) / 100));
      zPct.textContent = Math.round(state.frameZoom * 100) + "%";
      zOut.disabled = state.frameZoom <= 0.75;
      zIn.disabled = state.frameZoom >= 1.5;
      if (state.frameZoom === 1) {
        stage.removeAttribute("data-zoom");
        stage.style.removeProperty("--wb-zoom");
      } else {
        stage.setAttribute("data-zoom", String(Math.round(state.frameZoom * 100)));
        stage.style.setProperty("--wb-zoom", String(state.frameZoom));
      }
    }

    zOut.addEventListener("click", function () { applyZoom(state.frameZoom - 0.1); });
    zPct.addEventListener("click", function () { applyZoom(1); });
    zIn.addEventListener("click", function () { applyZoom(state.frameZoom + 0.1); });
    applyZoom(state.frameZoom);

    zoomGrp.appendChild(zOut);
    zoomGrp.appendChild(zPct);
    zoomGrp.appendChild(zIn);
    cap.appendChild(zoomGrp);

    var fr = document.createElement("iframe");
    fr.setAttribute("sandbox", "allow-scripts");
    fr.setAttribute("referrerpolicy", "no-referrer");
    fr.title = state.file.path;
    fr.srcdoc = state.file.htmlSrcdoc;

    stage.appendChild(fr);
    box.appendChild(cap);
    box.appendChild(stage);
    body.appendChild(box);
    cardDom.frame = fr;
  }

  function renderImageBody() {
    if (!cardDom || !state.file) return;
    var body = cardDom.body;
    body.textContent = "";
    body.removeAttribute("tabindex");

    var wrap = document.createElement("div");
    wrap.className = "pv-img";
    var img = document.createElement("img");
    img.alt = state.file.name;
    img.src = state.file.imageSrc;
    wrap.appendChild(img);
    body.appendChild(wrap);

    cardDom.imgWrap = wrap;
    cardDom.img = img;
    body.scrollTop = state.imageScrollTop;
    body.scrollLeft = state.imageScrollLeft;
  }

  function renderMissingBody(msg) {
    if (!cardDom) return;
    var body = cardDom.body;
    body.textContent = "";
    cardDom.editor = null;
    cardDom.frame = null;
    cardDom.img = null;

    var box = document.createElement("div");
    box.className = "pv-missing";
    var p = document.createElement("p");
    p.innerHTML = "<strong>404 · 파일을 찾을 수 없습니다</strong> — " + escHtml(msg);
    var btn = document.createElement("button");
    btn.type = "button";
    btn.className = "pv-bact primary";
    btn.textContent = "삭제된 파일 복원";
    btn.addEventListener("click", function () { restoreMissingAndResume(false); });
    box.appendChild(p);
    box.appendChild(btn);
    body.appendChild(box);
  }

  function renderBody() {
    if (!cardDom || !state.file) return;
    var f = state.file;
    var body = cardDom.body;
    cardDom.editor = null;
    cardDom.frame = null;
    cardDom.img = null;
    cardDom.imgWrap = null;

    if (f.kind === "frame") {
      renderFrameBody();
      return;
    }
    if (f.kind === "image") {
      renderImageBody();
      return;
    }

    if (state.viewOnly) {
      renderTextViewBody(null);
      body.scrollTop = state.textScrollTop;
      body.scrollLeft = state.textScrollLeft;
      return;
    }

    // Editing mode (Text/Code)
    body.textContent = "";
    body.removeAttribute("tabindex");
    var edWrap = document.createElement("div");
    edWrap.className = "pv-ed-wrap";
    var ta = document.createElement("textarea");
    ta.className = "pv-editor";
    ta.spellcheck = false;
    ta.setAttribute("aria-label", f.name + " 편집기");
    ta.value = state.draftText;
    ta.addEventListener("input", function () {
      state.draftText = ta.value;
      if (state.briefState === "saved") {
        clearTimer("briefState");
        state.briefState = "";
      }
      syncHeaderState();
      syncFooter();
      syncReadout();
    });
    edWrap.appendChild(ta);
    body.appendChild(edWrap);
    cardDom.editor = ta;
  }

  function syncHeaderState() {
    if (!cardDom || !state.file) return;
    var f = state.file;
    var dirty = isDirty();
    var editing = isEditing();

    if (cardDom.eyeBtn) {
      cardDom.eyeBtn.setAttribute("aria-pressed", String(state.viewOnly));
      var eyeTip = state.viewOnly
        ? (state.tracking ? "편집 모드로 전환 (실시간 트래킹 중지됨)" : "보기 전용 모드 — 눌러서 해제하기")
        : "편집 중 — 눌러서 보기 전용으로 잠그기";
      cardDom.eyeBtn.title = eyeTip;
      cardDom.eyeBtn.setAttribute("aria-label", eyeTip);
    }

    // Refresh / Long-press Track button
    var rbtn = cardDom.refreshBtn;
    rbtn.setAttribute("data-tracking", String(state.tracking));
    rbtn.setAttribute("data-edit-incompat", String(editing));
    rbtn.setAttribute("aria-pressed", String(state.tracking));
    updateRefreshTooltipAndRel();

    // Transient state pill (dirty / saved / refreshed)
    var pill = cardDom.statePill;
    if (state.saving) {
      pill.hidden = false;
      pill.setAttribute("data-state", "refreshed");
      pill.textContent = "저장 중…";
    } else if (dirty) {
      pill.hidden = false;
      pill.setAttribute("data-state", "dirty");
      pill.textContent = "미저장";
    } else if (state.briefState === "saved") {
      pill.hidden = false;
      pill.setAttribute("data-state", "saved");
      pill.textContent = "저장됨";
    } else if (state.briefState === "refreshed") {
      pill.hidden = false;
      pill.setAttribute("data-state", "refreshed");
      pill.textContent = "새로고침됨";
    } else {
      pill.hidden = true;
      pill.removeAttribute("data-state");
      pill.textContent = "";
    }

    if (cardDom.edBar) {
      cardDom.edBar.hidden = !editing;
      cardDom.revertBtn.hidden = !dirty;
      cardDom.saveBtn.disabled = !dirty || state.saving;
    }
  }

  function syncFooter() {
    if (!cardDom || !state.file) return;
    var f = state.file;

    if (f.kind === "text") {
      var activeText = state.viewOnly ? state.baseText : state.draftText;
      var lines = lineCount(activeText);
      var bytes = Api.utf8ByteLength(activeText);
      cardDom.footL.innerHTML =
        '<span class="pv-eol-pill">' + escHtml(f.eol) + "</span>" +
        "<span>rev " + f.rev + "</span>" +
        "<span>" + lines + "줄 · " + bytes.toLocaleString("ko-KR") + " B</span>";
    } else if (f.kind === "frame") {
      cardDom.footL.innerHTML =
        '<span class="pv-eol-pill">HTML</span>' +
        "<span>rev " + f.rev + "</span>" +
        "<span>scroll " + Math.round(state.htmlScrollTop) + "px</span>";
    } else {
      cardDom.footL.innerHTML =
        '<span class="pv-eol-pill">PNG</span>' +
        "<span>rev " + f.rev + "</span>" +
        "<span>560×500</span>";
    }

    if (state.tracking) {
      cardDom.footR.textContent = "실시간 감시 중 · 0.75초 꾹 누르기로 중지";
    } else if (isEditing()) {
      cardDom.footR.textContent = "편집 모드 (트래킹 비활성) · Ctrl+S 저장";
    } else {
      cardDom.footR.textContent = "새로고침 0.75초 꾹 누르기 → 실시간 트래킹";
    }
  }

  // --------------------------------------------------------------------------
  // Top Harness & Bottom Watch Simulator Sync
  // --------------------------------------------------------------------------
  function syncDemoTabs() {
    dom.stage.setAttribute("data-w", state.widthMode);
    Array.prototype.forEach.call(dom.segSurface.querySelectorAll("button[data-surface]"), function (b) {
      var active = b.getAttribute("data-surface") === state.surfaceId;
      b.setAttribute("aria-pressed", String(active));
      b.setAttribute("aria-selected", String(active));
    });
    Array.prototype.forEach.call(dom.segWidth.querySelectorAll("button[data-width]"), function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-width") === state.widthMode));
    });
  }

  function syncSimulatorBar() {
    var f = state.file;
    var isMissing = !!(f && f.missing);

    if (state.debouncePending > 0) {
      dom.simBadge.setAttribute("data-state", "debounce");
      dom.simBadge.textContent = "디바운스 대기 중 (" + state.debouncePending + "/3 병합)…";
    } else if (isMissing || state.watchErrorBanner) {
      dom.simBadge.setAttribute("data-state", "error");
      dom.simBadge.textContent = "감시 중단 · 수동 복귀";
    } else if (state.tracking) {
      dom.simBadge.setAttribute("data-state", "active");
      dom.simBadge.textContent = "wsdirwatch 구독 중";
    } else {
      dom.simBadge.setAttribute("data-state", "idle");
      dom.simBadge.textContent = "대기 (수동 새로고침)";
    }

    dom.btnSimAtomic.disabled = !f || isMissing;
    dom.btnSimBurst.disabled = !f || isMissing;
    dom.btnSimError.disabled = !f || isMissing || !state.tracking;
    dom.btnSimError.title = !state.tracking
      ? "먼저 새로고침 버튼을 0.75초 꾹 눌러 실시간 트래킹을 시작하세요"
      : "대상 파일 삭제/이동을 시뮬레이션해 수동 새로고침 모드로 복귀합니다";

    dom.btnSimRestore.hidden = !isMissing;
    dom.simLogMsg.textContent = state.simLogMsg;
    dom.simLogMeta.textContent = "수신 쓰기 " + state.simWritesTotal + " · 병합 새로고침 " + state.simRefreshesTotal;
  }

  function syncReadout() {
    var f = state.file;
    if (!f) {
      dom.readout.textContent = "불러오는 중…";
      return;
    }
    var pillClass = "";
    var modeText = "수동 보기 (트래킹 꺼짐)";
    if (f.missing || state.watchErrorBanner) {
      pillClass = "error";
      modeText = "감시 중단 · 수동 모드";
    } else if (state.tracking) {
      pillClass = "tracking";
      modeText = "실시간 감시 중";
    } else if (isEditing()) {
      pillClass = isDirty() ? "dirty" : "editing";
      modeText = isDirty() ? "편집 중 (미저장)" : "편집 중 (트래킹 불가)";
    }

    var parts = [
      '<span class="mk-pill ' + pillClass + '">' + escHtml(modeText) + "</span>",
      "<span>rev <b>" + f.rev + "</b></span>",
      "<span>SHA <b>" + shortSha(state.baseSha256) + "</b></span>",
      "<span>scrollTop <b>" + currentScrollTop() + "px</b></span>"
    ];
    if (f.sha256 !== state.baseSha256 && !f.missing) {
      parts.push('<span style="color:var(--wb-warn)">디스크 최신 SHA ' + shortSha(f.sha256) + " (미반영 변경 있음)</span>");
    }
    dom.readout.innerHTML = parts.join("");
  }

  function restoreMissingAndResume(autoTrack) {
    var res = Api.restoreMissingFile(state.surfaceId);
    if (!res.ok) return;
    state.watchErrorBanner = "";
    applyInlineDataRefresh(res.data, { fromWatch: false });
    if (autoTrack) {
      startTracking();
    } else {
      state.simLogMsg = "삭제되었던 파일이 복원되었습니다 (수동 모드).";
    }
    renderBanners();
    syncHeaderState();
    syncFooter();
    syncSimulatorBar();
    syncReadout();
  }

  // --------------------------------------------------------------------------
  // Global Event Wiring
  // --------------------------------------------------------------------------
  dom.segSurface.addEventListener("click", function (e) {
    var btn = e.target.closest("button[data-surface]");
    if (!btn) return;
    var nextId = btn.getAttribute("data-surface");
    if (nextId && nextId !== state.surfaceId) loadSurface(nextId);
  });

  dom.segWidth.addEventListener("click", function (e) {
    var btn = e.target.closest("button[data-width]");
    if (!btn) return;
    state.widthMode = btn.getAttribute("data-width");
    syncDemoTabs();
  });

  dom.btnSimAtomic.addEventListener("click", function () {
    if (!state.file || state.file.missing) return;
    var res = Api.triggerExternalWrite(state.surfaceId);
    if (!res.ok) return;
    if (!res.pushed) {
      state.file.sha256 = res.data.sha256;
      state.file.rev = res.data.rev;
      state.simLogMsg = isEditing()
        ? "편집 중 외부 수정 발생 (rev " + res.data.rev + ") — 저장 시 409 충돌 또는 새로고침으로 확인하세요."
        : "디스크에 외부 수정이 발생했습니다 (트래킹 꺼짐 — 수동 새로고침 필요, rev " + res.data.rev + ").";
      syncSimulatorBar();
      syncReadout();
    }
  });

  dom.btnSimBurst.addEventListener("click", function () {
    if (!state.file || state.file.missing) return;
    var res = Api.triggerBurstWrites(state.surfaceId);
    if (!res.ok) return;
    if (!res.pushed) {
      state.file.sha256 = res.data.sha256;
      state.file.rev = res.data.rev;
      state.simLogMsg = "연속 저장 3건이 디스크에 기록되었습니다 (트래킹 꺼짐 — 수동 새로고침 시 최신 rev " + res.data.rev + " 반영).";
      syncSimulatorBar();
      syncReadout();
    }
  });

  dom.btnSimError.addEventListener("click", function () {
    if (!state.file || state.file.missing || !state.tracking) return;
    Api.triggerWatchError(state.surfaceId);
  });

  dom.btnSimRestore.addEventListener("click", function () {
    restoreMissingAndResume(false);
  });

  // Listen for sandboxed HTML preview iframe scroll & ready messages
  window.addEventListener("message", function (e) {
    if (!cardDom || !cardDom.frame || e.source !== cardDom.frame.contentWindow) return;
    var msg = e.data;
    if (!msg || typeof msg !== "object") return;
    if (msg.type === "pv-frame-scroll") {
      state.htmlScrollTop = Number(msg.top) || 0;
      state.htmlScrollLeft = Number(msg.left) || 0;
      syncFooter();
      syncReadout();
    } else if (msg.type === "pv-frame-ready") {
      cardDom.frame.contentWindow.postMessage({
        type: "pv-frame-restore",
        top: state.htmlScrollTop,
        left: state.htmlScrollLeft,
        flash: state.pendingFrameFlash
      }, "*");
      state.pendingFrameFlash = false;
    }
  });

  // Cancel hold cleanly if window loses focus or tab becomes hidden
  window.addEventListener("blur", function () {
    if (hold.active) cancelHoldUi();
  });
  document.addEventListener("visibilitychange", function () {
    if (document.hidden && hold.active) cancelHoldUi();
  });

  // Global Ctrl+S / Cmd+S handler when editing Text/Code
  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && String(e.key).toLowerCase() === "s") {
      if (!isEditing()) return;
      e.preventDefault();
      saveDraft();
    }
  });

  // Initialize default surface
  loadSurface("text");
})();
