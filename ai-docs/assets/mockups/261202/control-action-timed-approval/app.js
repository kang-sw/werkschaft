/* ==========================================================================
   Werkschaft Control-Action Timed Approval UI Controller (app.js)
   Portable view/state layer backed exclusively by mock-api.js.
   Renders identical unified section[data-daemon-confirm] & Active-TTL Grant
   surfaces across Regular Session (520px) and Companion Messenger (360px).
   ========================================================================== */

(function () {
  "use strict";

  var api = window.createMockDaemonApi();

  var uiState = {
    view: "both",       // "both" | "pane" | "messenger"
    scenario: "single", // "single" | "bundle" | "grants" | "queue"
    singleVariant: "curl",
    popOpen: {
      pane: false,
      messenger: false
    },
    busy: false
  };

  var toastTimer = 0;

  var els = {
    paneCol: document.getElementById("col-pane"),
    msgCol: document.getElementById("col-messenger"),
    paneFrame: document.getElementById("sim-pane-frame"),
    paneDot: document.getElementById("pane-status-dot"),
    panePhase: document.getElementById("pane-phase-badge"),
    paneConvo: document.getElementById("convo"),
    paneBanner: document.getElementById("dc-banner-pane"),
    paneGrantSlot: document.getElementById("dc-grant-slot-pane"),
    msgDot: document.getElementById("cm-status-dot"),
    msgSubtitle: document.getElementById("cm-subtitle"),
    msgThread: document.getElementById("cm-thread"),
    msgBanner: document.getElementById("dc-banner-messenger"),
    msgGrantWrap: document.getElementById("dc-grant-wrap-messenger"),
    subGroup: document.getElementById("demo-sub-group"),
    toast: document.getElementById("demo-toast"),
    toastText: document.getElementById("demo-toast-text")
  };

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (typeof text === "string") node.textContent = text;
    return node;
  }

  function fmtSecondsLeft(deadlineMs) {
    return Math.max(0, Math.ceil((deadlineMs - Date.now()) / 1000));
  }

  function fmtMmSs(msLeft) {
    var sec = Math.max(0, Math.ceil(msLeft / 1000));
    var m = Math.floor(sec / 60);
    var s = sec % 60;
    return String(m).padStart(2, "0") + ":" + String(s).padStart(2, "0");
  }

  function showToast(message, tone) {
    if (!els.toast || !els.toastText) return;
    els.toastText.textContent = message;
    els.toast.setAttribute("data-tone", tone || "ok");
    els.toast.classList.add("is-shown");
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      els.toast.classList.remove("is-shown");
    }, 2600);
  }

  function appendChatEcho(text, tone) {
    var cls = tone === "fail" ? "is-fail" : tone === "warn" ? "is-warn" : "is-ok";
    var mark = tone === "fail" ? "✕" : tone === "warn" ? "•" : "✓";

    if (els.paneConvo) {
      var pLine = el("div", "sysline " + cls);
      pLine.appendChild(el("span", "mk", mark));
      pLine.appendChild(el("span", "", text));
      els.paneConvo.appendChild(pLine);
      els.paneConvo.scrollTop = els.paneConvo.scrollHeight;
    }

    if (els.msgThread) {
      var mLine = el("div", "ws-cm-echo " + cls);
      mLine.appendChild(el("span", "mk", mark));
      mLine.appendChild(el("span", "", text));
      els.msgThread.appendChild(mLine);
      els.msgThread.scrollTop = els.msgThread.scrollHeight;
    }
  }

  function resetChatEchoes() {
    if (els.paneConvo) {
      els.paneConvo.querySelectorAll(".sysline[data-live-echo='1'], .sysline").forEach(function (n) {
        if (!n.hasAttribute("data-seed")) n.remove();
      });
    }
    if (els.msgThread) {
      els.msgThread.querySelectorAll(".ws-cm-echo").forEach(function (n) {
        if (!n.hasAttribute("data-seed")) n.remove();
      });
    }
  }

  /* ------------------------------------------------------------------------
     Unified Confirmation Card Renderer (section[data-daemon-confirm])
     Renders identically for both [data-dc-dock="pane"] & [data-dc-dock="messenger"]
     ------------------------------------------------------------------------ */
  function renderConfirmBanner(bannerEl, dock, snap) {
    if (!bannerEl) return;
    var req = snap.active_request;
    if (!req) {
      bannerEl.replaceChildren();
      bannerEl.hidden = true;
      bannerEl.removeAttribute("data-request-id");
      bannerEl.removeAttribute("data-dc-mode");
      return;
    }

    var isBundle = req.mode === "bundle";
    bannerEl.hidden = false;
    bannerEl.setAttribute("data-dc-dock", dock);
    bannerEl.setAttribute("data-dc-mode", isBundle ? "bundle" : "single");
    bannerEl.setAttribute("data-request-id", req.request_id);
    bannerEl.setAttribute("data-ws-dom-exclude", "1");
    bannerEl.replaceChildren();

    var copy = el("div", "daemon-confirm-copy");

    // Header: Title + optional duration pill + optional queue badge + countdown timer
    var hd = el("div", "daemon-confirm-hd");
    hd.appendChild(el("strong", "", isBundle ? "제어 권한 일괄 요청" : "대시보드 제어 작업 승인"));

    if (isBundle) {
      var reqMins = Math.round((req.requested_ttl_sec || 900) / 60);
      hd.appendChild(el("span", "dc-ttl-pill", reqMins + "분간"));
    }

    if (snap.queue_count > 0) {
      hd.appendChild(el("span", "dc-queue-badge", "+" + snap.queue_count + "건 대기"));
    }

    var secLeft = fmtSecondsLeft(req.deadline);
    var timerEl = el("span", "daemon-confirm-timer", secLeft + "초 남음");
    timerEl.setAttribute("data-dc-timer", "1");
    timerEl.setAttribute("data-deadline", String(req.deadline));
    if (secLeft <= 20) timerEl.setAttribute("data-urgent", "1");
    hd.appendChild(timerEl);
    copy.appendChild(hd);

    if (isBundle) {
      // Proactive request_permission: reason box + explicit scannable scope chips
      if (req.reason) {
        copy.appendChild(el("p", "dc-reason-box", req.reason));
      }
      var scopeList = el("div", "dc-scope-list");
      (req.scopes || []).forEach(function (item) {
        var chip = el("code", "dc-scope-chip");
        var dot = el("span", "dc-kind-dot");
        dot.setAttribute("data-kind", item.kind || "curl");
        chip.appendChild(dot);
        chip.appendChild(document.createTextNode(item.scope));
        chip.title = item.label || item.scope;
        scopeList.appendChild(chip);
      });
      copy.appendChild(scopeList);
    } else {
      // Reactive single control action: target pill + summary
      var targetRow = el("div", "dc-target-row");
      var badge = el("code", "daemon-confirm-badge");
      var kindDot = el("span", "dc-kind-dot");
      kindDot.setAttribute("data-kind", req.kind || "curl");
      badge.appendChild(kindDot);
      badge.appendChild(document.createTextNode(req.badge || req.tool));
      targetRow.appendChild(badge);
      copy.appendChild(targetRow);

      if (req.summary) {
        copy.appendChild(el("p", "daemon-confirm-summary", req.summary));
      }
    }

    bannerEl.appendChild(copy);

    // Controls: 1-row on Pane (>400px), balanced 2-row on Messenger (<=400px)
    var controls = el("div", "daemon-confirm-controls");
    var primaryGroup = el("div", "dc-ctl-primary");
    var secondaryGroup = el("div", "dc-ctl-secondary");

    function makeDecisionBtn(label, decision, ttlSec, cls, ariaLabel) {
      var btn = el("button", "btn" + (cls ? " " + cls : ""), label);
      btn.type = "button";
      btn.disabled = uiState.busy;
      btn.setAttribute("data-daemon-confirm-action", decision);
      if (ttlSec > 0) btn.setAttribute("data-ttl-sec", String(ttlSec));
      if (ariaLabel) {
        btn.setAttribute("aria-label", ariaLabel);
        btn.title = ariaLabel;
      }
      btn.addEventListener("click", function (e) {
        // Production invariant (anti-self-approval): if (!e || e.isTrusted !== true) return;
        if (!e || uiState.busy) return;
        handleDecision(req, decision, ttlSec);
      });
      return btn;
    }

    if (isBundle) {
      var fullSec = req.requested_ttl_sec || 900;
      var shortSec = req.shorter_ttl_sec || 300;
      var fullMins = Math.round(fullSec / 60);
      var shortMins = Math.round(shortSec / 60);
      primaryGroup.append(
        makeDecisionBtn(fullMins + "분간 일괄 승인", "approve", fullSec, "pri"),
        makeDecisionBtn(shortMins + "분만", "approve", shortSec, "ttl")
      );
      var scopeCount = (req.scopes || []).length;
      secondaryGroup.append(
        el("span", "dc-ctl-hint", "명시된 " + scopeCount + "개 권한만 허용"),
        makeDecisionBtn("거부", "deny", 0, "deny"),
        makeDecisionBtn("×", "dismiss", 0, "daemon-confirm-close", "닫기")
      );
    } else {
      primaryGroup.append(
        makeDecisionBtn("승인", "approve", 0, "pri"),
        makeDecisionBtn("5분", "approve", 300, "ttl"),
        makeDecisionBtn("15분", "approve", 900, "ttl")
      );
      secondaryGroup.append(
        el("span", "dc-ctl-hint", "1회 실행 또는 기간 자동 승인"),
        makeDecisionBtn("거부", "deny", 0, "deny"),
        makeDecisionBtn("×", "dismiss", 0, "daemon-confirm-close", "닫기")
      );
    }

    controls.append(primaryGroup, secondaryGroup);
    bannerEl.appendChild(controls);
  }

  /* ------------------------------------------------------------------------
     Active-TTL Grant Pill (Pane) & Slim Strip (Messenger) + Borderless Popover
     ------------------------------------------------------------------------ */
  function maxRemainingMs(grants) {
    var now = Date.now();
    var maxMs = 0;
    grants.forEach(function (g) {
      var rem = g.expires_at - now;
      if (rem > maxMs) maxMs = rem;
    });
    return maxMs;
  }

  function buildGrantPopover(surface, grants) {
    var pop = el("div", "dc-grant-pop");
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", "활성 제어 권한 목록");
    pop.setAttribute("data-ws-dom-exclude", "1");

    var hd = el("div", "dc-pop-hd");
    hd.appendChild(el("span", "dc-pop-title", "자동 승인된 제어 권한"));
    hd.appendChild(el("span", "dc-pop-count", grants.length + "개"));
    var allRevoke = el("button", "dc-pop-all-revoke", "전체 취소");
    allRevoke.type = "button";
    allRevoke.addEventListener("click", function () {
      handleRevokeAll();
    });
    hd.appendChild(allRevoke);
    pop.appendChild(hd);

    var list = el("div", "dc-pop-list");
    grants.forEach(function (g) {
      var remMs = g.expires_at - Date.now();
      var row = el("div", "dc-pop-item");

      var meta = el("div", "dc-pop-item-meta");
      var scopeEl = el("div", "dc-pop-item-scope");
      var dot = el("span", "dc-kind-dot");
      dot.setAttribute("data-kind", g.kind || "curl");
      scopeEl.appendChild(dot);
      scopeEl.appendChild(document.createTextNode(g.scope));
      scopeEl.title = g.scope;
      meta.appendChild(scopeEl);
      meta.appendChild(el("div", "dc-pop-item-sub", g.source + " · " + (g.label || "명시적 범위")));

      var ttlEl = el("span", "dc-pop-item-ttl", fmtMmSs(remMs));
      ttlEl.setAttribute("data-grant-exp", String(g.expires_at));
      if (remMs <= 60000) ttlEl.setAttribute("data-expiring", "1");

      var delBtn = el("button", "dc-pop-item-revoke", "×");
      delBtn.type = "button";
      delBtn.title = "이 권한만 취소";
      delBtn.setAttribute("aria-label", g.scope + " 권한 취소");
      delBtn.addEventListener("click", function (e) {
        e.stopPropagation();
        handleRevokeOne(g.grant_id);
      });

      row.append(meta, ttlEl, delBtn);
      list.appendChild(row);
    });
    pop.appendChild(list);

    pop.appendChild(el("div", "dc-pop-foot", "만료 시간이 지나거나 취소하면 다음 제어 작업부터 다시 확인을 요청합니다."));
    return pop;
  }

  function renderGrantSurface(surface, containerEl, grants) {
    if (!containerEl) return;
    containerEl.replaceChildren();

    if (!grants.length) {
      containerEl.hidden = true;
      uiState.popOpen[surface] = false;
      return;
    }

    containerEl.hidden = false;
    var remMs = maxRemainingMs(grants);
    var expiring = remMs <= 60000;
    var isOpen = Boolean(uiState.popOpen[surface]);

    var shell = el("div", surface === "pane" ? "dc-grant-pill" : "dc-grant-strip");
    shell.setAttribute("data-ws-dom-exclude", "1");
    shell.setAttribute("data-grant-summary", surface);
    if (expiring) shell.setAttribute("data-expiring", "1");

    var trigger = el("button", "dc-grant-trigger");
    trigger.type = "button";
    trigger.setAttribute("aria-expanded", isOpen ? "true" : "false");
    trigger.setAttribute("aria-haspopup", "dialog");
    trigger.title = "클릭하여 자동 승인된 권한 상세 보기";

    trigger.appendChild(el("span", "dc-grant-dot"));
    trigger.appendChild(el("span", "", "제어 승인 중"));
    trigger.appendChild(el("span", "dc-grant-sep", "·"));
    trigger.appendChild(el("span", "", grants.length + "개"));
    trigger.appendChild(el("span", "dc-grant-sep", "·"));

    var timeEl = el("span", "dc-grant-time", fmtMmSs(remMs));
    timeEl.setAttribute("data-grant-max", "1");
    trigger.appendChild(timeEl);
    trigger.appendChild(el("span", "dc-grant-caret", "▴"));

    trigger.addEventListener("click", function (e) {
      e.stopPropagation();
      uiState.popOpen[surface] = !uiState.popOpen[surface];
      renderAll(api.snapshot());
    });

    var revokeBtn = el("button", "dc-grant-revoke", "취소");
    revokeBtn.type = "button";
    revokeBtn.title = "모든 자동 승인 즉시 취소";
    revokeBtn.addEventListener("click", function (e) {
      e.stopPropagation();
      handleRevokeAll();
    });

    shell.appendChild(trigger);
    if (surface === "pane") {
      shell.appendChild(el("span", "dc-grant-divider"));
    }
    shell.appendChild(revokeBtn);
    containerEl.appendChild(shell);

    if (isOpen) {
      containerEl.appendChild(buildGrantPopover(surface, grants));
    }
  }

  /* ------------------------------------------------------------------------
     Surface Header Status Sync & Full Render
     ------------------------------------------------------------------------ */
  function syncSurfaceStatus(snap) {
    var hasReq = Boolean(snap.active_request);
    var hasGrants = snap.active_grants.length > 0;

    if (els.paneFrame) {
      els.paneFrame.setAttribute("data-has-confirm", hasReq ? "1" : "0");
      els.paneFrame.setAttribute("data-has-grants", hasGrants ? "1" : "0");
    }

    if (els.paneDot && els.panePhase) {
      if (hasReq) {
        els.paneDot.setAttribute("data-state", "approval");
        els.panePhase.setAttribute("data-state", "approval");
        els.panePhase.textContent = "권한 대기";
      } else if (hasGrants) {
        els.paneDot.setAttribute("data-state", "active");
        els.panePhase.setAttribute("data-state", "active");
        els.panePhase.textContent = "제어 승인 중";
      } else {
        els.paneDot.setAttribute("data-state", "idle");
        els.panePhase.setAttribute("data-state", "idle");
        els.panePhase.textContent = "대기 중";
      }
    }

    if (els.msgDot && els.msgSubtitle) {
      if (hasReq) {
        els.msgDot.setAttribute("data-state", "approval");
        els.msgSubtitle.textContent = snap.active_request.mode === "bundle"
          ? "제어 권한 일괄 승인 대기 중"
          : "대시보드 제어 작업 승인 대기 중";
      } else if (hasGrants) {
        els.msgDot.setAttribute("data-state", "work");
        els.msgSubtitle.textContent = "자동 승인 활성 (" + snap.active_grants.length + "개 권한)";
      } else {
        els.msgDot.setAttribute("data-state", "idle");
        els.msgSubtitle.textContent = "리드 세션과 연동됨 · 대기 중";
      }
    }
  }

  function syncDemoChrome() {
    document.querySelectorAll("[data-view-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-view-btn") === uiState.view ? "true" : "false");
    });
    if (els.paneCol) els.paneCol.hidden = uiState.view === "messenger";
    if (els.msgCol) els.msgCol.hidden = uiState.view === "pane";

    document.querySelectorAll("[data-scenario-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-scenario-btn") === uiState.scenario ? "true" : "false");
    });

    if (els.subGroup) {
      els.subGroup.hidden = uiState.scenario !== "single";
    }
    document.querySelectorAll("[data-variant-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-variant-btn") === uiState.singleVariant ? "true" : "false");
    });
  }

  function renderAll(snap) {
    syncDemoChrome();
    syncSurfaceStatus(snap);
    renderConfirmBanner(els.paneBanner, "pane", snap);
    renderConfirmBanner(els.msgBanner, "messenger", snap);
    renderGrantSurface("pane", els.paneGrantSlot, snap.active_grants);
    renderGrantSurface("messenger", els.msgGrantWrap, snap.active_grants);
  }

  /* ------------------------------------------------------------------------
     User Actions (wired to mock-api.js)
     ------------------------------------------------------------------------ */
  function handleDecision(req, decision, ttlSec) {
    uiState.busy = true;
    renderAll(api.snapshot());

    api.bridgeReply({
      request_id: req.request_id,
      nonce: req.nonce,
      tab_id: req.tab_id,
      decision: decision,
      ttl_sec: ttlSec
    }).then(function (res) {
      uiState.busy = false;
      if (!res.ok) {
        showToast("요청이 이미 만료되었거나 처리되었습니다", "warn");
        renderAll(res.snapshot || api.snapshot());
        return;
      }

      if (decision === "approve") {
        if (ttlSec > 0) {
          var mins = Math.round(ttlSec / 60);
          var count = res.granted_scopes.length;
          var msg = req.mode === "bundle"
            ? count + "개 제어 권한을 " + mins + "분간 일괄 승인했습니다"
            : req.badge + " · " + mins + "분간 자동 승인이 활성화되었습니다";
          appendChatEcho(msg, "ok");
          showToast(msg, "ok");
        } else {
          var onceMsg = (req.badge || "제어 작업") + " 1회 승인 완료";
          appendChatEcho(onceMsg, "ok");
          showToast(onceMsg, "ok");
        }
        if (res.auto_approved && res.auto_approved.length > 0) {
          res.auto_approved.forEach(function (autoReq) {
            appendChatEcho("자동 승인 적용: " + autoReq.badge, "ok");
          });
        }
      } else if (decision === "deny") {
        var denyMsg = (req.mode === "bundle" ? "제어 권한 일괄 요청" : req.badge) + "이 거부되었습니다";
        appendChatEcho(denyMsg, "fail");
        showToast(denyMsg, "fail");
      } else {
        var disMsg = "승인 요청을 닫았습니다";
        appendChatEcho(disMsg, "warn");
        showToast(disMsg, "warn");
      }

      renderAll(res.snapshot);
    });
  }

  function handleRevokeAll() {
    api.revokeGrants({ all: true }).then(function (res) {
      uiState.popOpen.pane = false;
      uiState.popOpen.messenger = false;
      appendChatEcho("자동 승인이 취소되었습니다", "warn");
      showToast("자동 승인이 취소되었습니다", "warn");
      renderAll(res.snapshot);
    });
  }

  function handleRevokeOne(grantId) {
    api.revokeGrants({ grant_id: grantId }).then(function (res) {
      var scope = res.revoked_scopes[0] || "권한";
      var msg = scope + " 자동 승인이 취소되었습니다";
      if (res.snapshot.active_grants.length === 0) {
        uiState.popOpen.pane = false;
        uiState.popOpen.messenger = false;
      }
      appendChatEcho(msg, "warn");
      showToast(msg, "warn");
      renderAll(res.snapshot);
    });
  }

  /* ------------------------------------------------------------------------
     Live 1-second Countdown Ticker (in-place text updates, no DOM churn)
     ------------------------------------------------------------------------ */
  function tickTimers() {
    var expired = api.pruneExpired();
    if (expired) {
      renderAll(api.snapshot());
      return;
    }

    // Update pending request countdown timers
    document.querySelectorAll("[data-dc-timer='1']").forEach(function (node) {
      var deadline = Number(node.getAttribute("data-deadline")) || 0;
      var left = fmtSecondsLeft(deadline);
      node.textContent = left + "초 남음";
      if (left <= 20) node.setAttribute("data-urgent", "1");
      else node.removeAttribute("data-urgent");
    });

    // Update active grant pill & popover countdowns
    var snap = api.snapshot();
    if (snap.active_grants.length > 0) {
      var maxMs = maxRemainingMs(snap.active_grants);
      var expiring = maxMs <= 60000;
      var formattedMax = fmtMmSs(maxMs);

      document.querySelectorAll("[data-grant-max='1']").forEach(function (node) {
        node.textContent = formattedMax;
      });
      document.querySelectorAll("[data-grant-summary]").forEach(function (node) {
        if (expiring) node.setAttribute("data-expiring", "1");
        else node.removeAttribute("data-expiring");
      });
      document.querySelectorAll("[data-grant-exp]").forEach(function (node) {
        var exp = Number(node.getAttribute("data-grant-exp")) || 0;
        var rem = exp - Date.now();
        node.textContent = fmtMmSs(rem);
        if (rem <= 60000) node.setAttribute("data-expiring", "1");
        else node.removeAttribute("data-expiring");
      });
    }
  }

  /* ------------------------------------------------------------------------
     Event Wiring: Demo Topbar, Escape & Outside Click Popover Dismissal
     ------------------------------------------------------------------------ */
  function bindDemoControls() {
    document.querySelectorAll("[data-view-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        uiState.view = btn.getAttribute("data-view-btn");
        syncDemoChrome();
      });
    });

    document.querySelectorAll("[data-scenario-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var next = btn.getAttribute("data-scenario-btn");
        uiState.scenario = next;
        uiState.popOpen.pane = false;
        uiState.popOpen.messenger = false;

        if (next === "single") {
          api.loadScenario("single", { variant: uiState.singleVariant });
          showToast("시나리오 1: 반응형 개별 승인 요청 표시", "ok");
        } else if (next === "bundle") {
          api.loadScenario("bundle");
          showToast("시나리오 2: 선제 일괄 권한 요청(daemon.request_permission)", "ok");
        } else if (next === "grants") {
          api.loadScenario("grants");
          showToast("시나리오 3: 활성 TTL 상태 필 · 클릭해 세부 권한 확인", "ok");
        } else if (next === "queue") {
          api.loadScenario("queue");
          showToast("시나리오 4: 3건 중 1건 표시 (+2건 대기)", "ok");
        }
        renderAll(api.snapshot());
      });
    });

    document.querySelectorAll("[data-variant-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        uiState.scenario = "single";
        uiState.singleVariant = btn.getAttribute("data-variant-btn");
        api.loadScenario("single", { variant: uiState.singleVariant });
        renderAll(api.snapshot());
      });
    });

    var resetBtn = document.getElementById("demo-reset-btn");
    if (resetBtn) {
      resetBtn.addEventListener("click", function () {
        uiState.scenario = "single";
        uiState.singleVariant = "curl";
        uiState.popOpen.pane = false;
        uiState.popOpen.messenger = false;
        resetChatEchoes();
        api.loadScenario("reset");
        api.loadScenario("single", { variant: "curl" });
        renderAll(api.snapshot());
        showToast("초기 상태로 복원했습니다", "ok");
      });
    }

    document.addEventListener("click", function (e) {
      if (!uiState.popOpen.pane && !uiState.popOpen.messenger) return;
      var target = e.target;
      var inPane = els.paneGrantSlot && els.paneGrantSlot.contains(target);
      var inMsg = els.msgGrantWrap && els.msgGrantWrap.contains(target);
      var changed = false;
      if (uiState.popOpen.pane && !inPane) {
        uiState.popOpen.pane = false;
        changed = true;
      }
      if (uiState.popOpen.messenger && !inMsg) {
        uiState.popOpen.messenger = false;
        changed = true;
      }
      if (changed) renderAll(api.snapshot());
    });

    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && (uiState.popOpen.pane || uiState.popOpen.messenger)) {
        uiState.popOpen.pane = false;
        uiState.popOpen.messenger = false;
        renderAll(api.snapshot());
      }
    });
  }

  // Bootstrap
  bindDemoControls();
  api.loadScenario("single", { variant: "curl" });
  renderAll(api.snapshot());
  setInterval(tickTimers, 1000);
})();
