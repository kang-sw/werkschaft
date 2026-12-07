// app.js — Interactive view controller for Werkschaft Lock Queue & History UI mockup.
// Talks only to window.MockLockApi so UI logic stays decoupled from fixture data.
(function (global) {
  "use strict";

  var api = global.MockLockApi;
  if (!api) return;

  var state = {
    open: true,
    tab: "active",
    scenario: "active-queued",
    viewport: "desktop",
    theme: "dark",
    locksData: null,
    historyData: null,
    execJobs: [],
    histFilter: "all",
    histQuery: "",
    expandedHist: Object.create(null),
    confirmAttemptId: "",
    fencingIds: Object.create(null),
    cancelingIds: Object.create(null),
    focusedAttemptId: "",
    busyRefresh: false,
    noteText: "",
    noteErr: false
  };

  var $ = function (id) { return document.getElementById(id); };

  var els = {
    simFrame: $("sim-frame"),
    simSse: $("sim-sse"),
    simSseRev: $("sim-sse-rev"),
    simToast: $("sim-toast"),
    talert: $("talert"),
    locksTrigger: $("locks-trigger"),
    lkPillLabel: $("lk-pill-label"),
    locksPop: $("locks-pop"),
    lkSum: $("lk-sum"),
    lkRefresh: $("lk-refresh"),
    lkClose: $("lk-close"),
    tabActive: $("tab-active"),
    tabHistory: $("tab-history"),
    badgeActive: $("badge-active"),
    badgeHistory: $("badge-history"),
    panelActive: $("panel-active"),
    panelHistory: $("panel-history"),
    lkAlertSlot: $("lk-alert-slot"),
    lkProfileStrip: $("lk-profile-strip"),
    lkActiveList: $("lk-active-list"),
    lkHistSearch: $("lk-hist-search"),
    lkHistoryList: $("lk-history-list"),
    lkClearHistory: $("lk-clear-history"),
    lkNote: $("lk-note"),
    xgroup: $("xgroup"),
    xtip: $("xtip"),
    btnSimStep: $("btn-sim-step")
  };

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function fmtDurationSec(sec) {
    var s = Math.max(0, Math.floor(sec));
    var m = Math.floor(s / 60);
    var r = s % 60;
    return (m < 10 ? "0" + m : String(m)) + ":" + (r < 10 ? "0" + r : String(r));
  }

  function fmtDurationShort(ms) {
    var s = Math.max(0, Math.floor(ms / 1000));
    if (s < 60) return s + "초";
    var m = Math.floor(s / 60);
    var r = s % 60;
    return m + "분 " + (r < 10 ? "0" + r : r) + "초";
  }

  function fmtAgo(ts) {
    var diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
    if (diffSec < 60) return diffSec + "초 전";
    var m = Math.floor(diffSec / 60);
    if (m < 60) return m + "분 전";
    return Math.floor(m / 60) + "시간 전";
  }

  function fmtEta(sec) {
    if (!sec || sec <= 0) return "";
    var mins = Math.max(1, Math.round(sec / 60));
    return "~" + mins + "분";
  }

  function cmdHead(cmd) {
    var c = String(cmd || "").trim().replace(/^ws-mcp\s+lock\s+.*?--\s*/, "");
    var parts = c.split(/\s+/);
    return parts.slice(0, 2).join(" ") || c.slice(0, 24);
  }

  var toastTimer = 0;
  function showToast(msg) {
    if (!els.simToast) return;
    els.simToast.textContent = msg;
    els.simToast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      els.simToast.hidden = true;
    }, 2600);
  }

  function setNote(text, isErr) {
    state.noteText = text || "";
    state.noteErr = !!isErr;
    if (!els.lkNote) return;
    els.lkNote.textContent = state.noteText;
    els.lkNote.classList.toggle("err", state.noteErr);
  }

  function stateLabel(item) {
    if (item.state === "queued") return "대기 #" + (item.queue_position || 1);
    if (item.state === "syncing") return "동기화 중";
    if (item.state === "fetching") return "회수 중";
    if (item.state === "suspect") return "응답 의심";
    if (item.state === "fencing") return "펜싱 중";
    return "실행 중";
  }

  function outcomeLabel(item) {
    switch (item.outcome) {
      case "completed": return "완료 0";
      case "fetched": return "회수 완료";
      case "timeout_124": return "타임아웃 124";
      case "fenced": return "강제 펜싱";
      case "canceled": return "대기 취소";
      default: return "오류 " + (item.exit_code != null ? item.exit_code : 1);
    }
  }

  function scopeLabel(item) {
    return item.domain === "remote" ? "원격 · " + (item.profile || "remote") : "로컬";
  }

  function livenessText(item) {
    if (item.state === "queued") {
      return item.external ? "PID " + (item.pid || "?") + " · 대기 중" : "대기열 대기 중";
    }
    if (item.liveness === "elevated") {
      return "PID " + item.pid + " · High-IL (권한 필요)";
    }
    if (item.liveness === "stale" || item.state === "suspect") {
      return "PID " + item.pid + " · 하트비트 지연 " + (item.heartbeat_age_sec || 65) + "s";
    }
    return (item.domain === "remote" ? "원격 PID " : "PID ") + (item.pid || "-") + " · 정상";
  }

  // ===== Render Bottom-Right Pill (#locks-trigger) =====
  function renderPill() {
    var data = state.locksData;
    if (!data) return;
    var sum = data.summary || { held: 0, queued: 0, remote: 0, has_fence: false, has_suspect: false, has_alert: false };

    if (els.simSseRev) els.simSseRev.textContent = "rev " + data.rev;

    var pillState = "idle";
    if (sum.has_alert || sum.has_fence) pillState = "error";
    else if (sum.queued > 0 || sum.has_suspect) pillState = "warn";
    else if (sum.held > 0) pillState = "active";

    els.locksTrigger.setAttribute("data-state", pillState);
    els.locksTrigger.setAttribute("aria-expanded", state.open ? "true" : "false");

    var label = "";
    if (sum.held === 0 && sum.queued === 0) {
      label = "Lock 0";
    } else {
      label = "Lock " + sum.held;
      if (sum.remote > 0) label += " · R" + sum.remote;
      if (sum.queued > 0) label += " +" + sum.queued;
    }
    els.lkPillLabel.textContent = label;

    var tip = "실행 잠금 · 활성 " + sum.held + (sum.remote > 0 ? " (원격 " + sum.remote + ")" : "") + " · 대기 " + sum.queued;
    els.locksTrigger.title = tip;
    els.locksTrigger.setAttribute("aria-label", tip);

    // Drawer header summary pill & tab badges
    if (sum.held === 0 && sum.queued === 0) {
      els.lkSum.textContent = "유휴";
      els.lkSum.setAttribute("data-tone", "idle");
    } else {
      var sumParts = ["활성 " + sum.held];
      if (sum.queued > 0) sumParts.push("대기 " + sum.queued);
      els.lkSum.textContent = sumParts.join(" · ");
      els.lkSum.setAttribute("data-tone", pillState);
    }

    els.badgeActive.textContent = "활성 " + sum.held + " · 대기 " + sum.queued;

    var meta = api.getMeta();
    if (meta.talert) {
      els.talert.textContent = meta.talert;
      els.talert.hidden = false;
    } else {
      els.talert.textContent = "";
      els.talert.hidden = true;
    }
  }

  // ===== Render Alert Banner (UAC / Fence Timeout) =====
  function renderAlertBanner() {
    var alert = state.locksData && state.locksData.alert;
    els.lkAlertSlot.textContent = "";
    if (!alert) {
      els.lkAlertSlot.hidden = true;
      return;
    }
    els.lkAlertSlot.hidden = false;
    var card = el("div", "lk-alert-card");
    card.setAttribute("role", "alert");

    var head = el("div", "lk-alert-head");
    head.appendChild(el("span", null, "⚠ " + alert.title));
    var sp = el("span", "lk-sp");
    head.appendChild(sp);
    var dismiss = el("button", "lk-btn lk-btn-ghost", "닫기");
    dismiss.type = "button";
    dismiss.addEventListener("click", function () {
      api.dismissAlert().then(refreshLocks);
    });
    head.appendChild(dismiss);
    card.appendChild(head);

    card.appendChild(el("p", "lk-alert-msg", alert.message));

    if (alert.guidance_cmd) {
      var cmdRow = el("div", "lk-alert-cmd-row");
      cmdRow.appendChild(el("code", null, alert.guidance_cmd));
      var copyBtn = el("button", "lk-btn", "복사");
      copyBtn.type = "button";
      copyBtn.addEventListener("click", function () {
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(alert.guidance_cmd).catch(function () {});
        }
        showToast("복사됨: " + alert.guidance_cmd);
      });
      cmdRow.appendChild(copyBtn);
      card.appendChild(cmdRow);
    }
    els.lkAlertSlot.appendChild(card);
  }

  // ===== Normalized Row Renderer (Local & Remote) =====
  function buildEntryRow(item, isQueued) {
    var row = el("article", "lk-row");
    row.setAttribute("data-attempt-id", item.attempt_id);
    if (isQueued) row.classList.add("is-queued");
    if (item.state === "fencing" || state.fencingIds[item.attempt_id]) row.classList.add("is-fencing");
    if (state.focusedAttemptId === item.attempt_id) row.classList.add("is-focused");

    // 1. Header: Scope chip + Lane chip + State pill
    var head = el("div", "lk-row-head");
    var scope = el("span", "lk-scope-chip" + (item.domain === "remote" ? " remote" : ""), scopeLabel(item));
    head.appendChild(scope);
    head.appendChild(el("span", "lk-lane-chip", item.lane));

    var stClass = state.fencingIds[item.attempt_id] ? "fencing" : item.state;
    var stText = state.fencingIds[item.attempt_id] ? "펜싱 중" : stateLabel(item);
    var stPill = el("span", "lk-state-pill " + stClass);
    if (stClass === "fencing") {
      stPill.appendChild(el("span", "lk-spinner"));
    }
    stPill.appendChild(document.createTextNode(stText));
    head.appendChild(stPill);
    row.appendChild(head);

    // 2. Command summary
    var cmd = el("pre", "lk-cmd", item.command);
    cmd.title = (item.cwd ? "[" + item.cwd + "] " : "") + item.command;
    row.appendChild(cmd);

    // 3. Owner & PID/liveness
    var ownerRow = el("div", "lk-owner-row");
    if (item.external || !item.owner) {
      var ext = el("span", "lk-sess-ext", "외부 CLI · ws-mcp lock");
      ext.title = "대시보드 외부 CLI에서 실행된 잠금입니다.";
      ownerRow.appendChild(ext);
    } else {
      var link = el("button", "lk-sess-link", "↗ " + item.owner.session_label + " · " + item.owner.harness);
      link.type = "button";
      link.title = "세션으로 이동: " + item.owner.session_label;
      link.addEventListener("click", function () {
        showToast("세션 이동: " + item.owner.session_label + " (" + item.owner.harness + ")");
      });
      ownerRow.appendChild(link);
    }

    var live = el("span", "lk-liveness");
    var ldot = el("i", "lk-live-dot " + (item.liveness || "alive"));
    live.appendChild(ldot);
    live.appendChild(document.createTextNode(livenessText(item)));
    ownerRow.appendChild(live);
    row.appendChild(ownerRow);

    // 4. Timing Strip: Observed (seen_at) + Hard Cap Countdown + Optional ETA
    var timing = el("div", "lk-timing");
    var tmeta = el("div", "lk-timing-meta");
    var observedSec = Math.max(0, Math.floor((Date.now() - item.seen_at) / 1000));
    var obsSpan = el("span", "lk-observed", (isQueued ? "대기 " : "관측 ") + fmtDurationSec(observedSec));
    obsSpan.setAttribute("data-seen-at", String(item.seen_at));
    obsSpan.setAttribute("data-prefix", isQueued ? "대기 " : "관측 ");
    obsSpan.title = "데몬 관측 시각(seen_at) 기준 경과 시간";
    tmeta.appendChild(obsSpan);

    if (item.timeout_sec) {
      var capSpan = el("span", "lk-cap-text");
      capSpan.setAttribute("data-timeout-sec", String(item.timeout_sec));
      capSpan.setAttribute("data-started-at", String(item.started_at));
      capSpan.setAttribute("data-is-queued", isQueued ? "1" : "0");
      updateCapElement(capSpan, null, item.started_at, item.timeout_sec, isQueued);
      tmeta.appendChild(capSpan);
    }

    if (item.eta_sec) {
      var etaSpan = el("span", "lk-eta-hint", "ETA " + fmtEta(item.eta_sec));
      etaSpan.title = "예상 소요 시간 힌트 (강제 상한과 별도)";
      tmeta.appendChild(etaSpan);
    }
    timing.appendChild(tmeta);

    if (!isQueued && item.timeout_sec) {
      var track = el("div", "lk-progress-track");
      var fill = el("div", "lk-progress-fill");
      fill.setAttribute("data-started-at", String(item.started_at));
      fill.setAttribute("data-timeout-sec", String(item.timeout_sec));
      updateCapElement(null, fill, item.started_at, item.timeout_sec, false);
      track.appendChild(fill);
      timing.appendChild(track);
    }
    row.appendChild(timing);

    // 5. Actions
    var actions = el("div", "lk-actions");
    if (!isQueued) {
      var isFencing = !!state.fencingIds[item.attempt_id] || item.state === "fencing";
      if (isFencing) {
        var waitText = item.domain === "remote" ? "원격 펜싱 중… (최대 90s)" : "로컬 펜싱 중… (최대 20s)";
        var busyBtn = el("button", "lk-btn lk-danger", waitText);
        busyBtn.type = "button";
        busyBtn.disabled = true;
        actions.appendChild(busyBtn);
      } else if (state.confirmAttemptId !== item.attempt_id) {
        var fenceBtn = el("button", "lk-btn lk-danger", "강제 해제(펜싱)");
        fenceBtn.type = "button";
        fenceBtn.addEventListener("click", function () {
          state.confirmAttemptId = item.attempt_id;
          renderActiveTab();
        });
        actions.appendChild(fenceBtn);
      }
      row.appendChild(actions);

      // Inline 2-step confirmation guard inside row
      if (state.confirmAttemptId === item.attempt_id && !isFencing) {
        var conf = el("div", "lk-confirm");
        conf.setAttribute("role", "alertdialog");
        conf.setAttribute("aria-label", "강제 해제(펜싱) 확인");
        conf.appendChild(el("div", "lk-confirm-title", "실행 중인 잠금을 강제 해제(펜싱)할까요?"));
        conf.appendChild(el("div", "lk-confirm-target",
          "대상: " + (item.profile ? item.profile + "/" : "local/") + item.lane + " · PID " + (item.pid || "-") + " · " + cmdHead(item.command)
        ));
        conf.appendChild(el("div", "lk-confirm-note",
          "프로세스 트리를 즉시 종료하고 레인을 해제합니다. (" + (item.domain === "remote" ? "원격 최대 90초 대기" : "로컬 최대 20초 대기") + ")"
        ));
        var cbtns = el("div", "lk-confirm-btns");
        var cancelConfirm = el("button", "lk-btn", "취소");
        cancelConfirm.type = "button";
        cancelConfirm.addEventListener("click", function () {
          state.confirmAttemptId = "";
          renderActiveTab();
        });
        var runFence = el("button", "lk-btn lk-danger-solid", "펜싱 실행");
        runFence.type = "button";
        runFence.addEventListener("click", function () {
          executeFence(item);
        });
        cbtns.appendChild(cancelConfirm);
        cbtns.appendChild(runFence);
        conf.appendChild(cbtns);
        row.appendChild(conf);
      }
    } else {
      if (item.external) {
        var noCancel = el("button", "lk-btn", "외부 CLI · 취소 불가");
        noCancel.type = "button";
        noCancel.disabled = true;
        noCancel.title = "not_cancelable: 외부 CLI(ws-mcp lock) 프로세스는 데몬이 취소할 수 없습니다. 해당 터미널에서 Ctrl+C로 중단하세요.";
        actions.appendChild(noCancel);
      } else {
        var canceling = !!state.cancelingIds[item.attempt_id];
        var cancelWaiterBtn = el("button", "lk-btn lk-danger", canceling ? "취소 중…" : "대기 취소");
        cancelWaiterBtn.type = "button";
        cancelWaiterBtn.disabled = canceling;
        cancelWaiterBtn.addEventListener("click", function () {
          executeCancelWaiter(item);
        });
        actions.appendChild(cancelWaiterBtn);
      }
      row.appendChild(actions);
    }

    return row;
  }

  function updateCapElement(capEl, fillEl, startedAt, timeoutSec, isQueued) {
    if (isQueued) {
      if (capEl) capEl.textContent = "상한 " + fmtDurationSec(timeoutSec) + " (exit 124)";
      return;
    }
    var elapsed = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
    var remain = Math.max(0, timeoutSec - elapsed);
    var ratio = Math.min(1, elapsed / timeoutSec);
    var tone = remain <= 60 ? "crit" : (ratio >= 0.75 || remain <= 120 ? "near" : "");
    if (capEl) {
      capEl.textContent = "상한 " + fmtDurationSec(timeoutSec) + " · 잔여 " + fmtDurationSec(remain);
      capEl.className = "lk-cap-text" + (tone ? " " + tone : "");
    }
    if (fillEl) {
      fillEl.style.width = Math.round(ratio * 100) + "%";
      fillEl.className = "lk-progress-fill" + (tone ? " " + tone : "");
    }
  }

  // ===== Render Active Tab =====
  function renderActiveTab() {
    var data = state.locksData;
    if (!data) return;

    els.lkProfileStrip.textContent = "";
    (data.profiles || []).forEach(function (prof) {
      var pill = el("span", "lk-prof-pill");
      pill.appendChild(el("i", "lk-prof-dot"));
      pill.appendChild(el("b", null, prof.label));
      pill.appendChild(document.createTextNode(" · " + prof.capacity_note));
      els.lkProfileStrip.appendChild(pill);
    });

    els.lkActiveList.textContent = "";
    var active = data.active || [];
    var queued = data.queued || [];

    if (active.length === 0 && queued.length === 0) {
      var empty = el("div", "lk-empty");
      empty.appendChild(el("strong", null, "현재 실행 중이거나 대기 중인 잠금이 없습니다"));
      empty.appendChild(el("span", null, "오른쪽 상단 '실행 이력' 탭에서 최근 완료·타임아웃·회수 내역을 확인할 수 있습니다."));
      var goHist = el("button", "lk-btn", "실행 이력 보기 →");
      goHist.type = "button";
      goHist.style.alignSelf = "center";
      goHist.addEventListener("click", function () { switchTab("history"); });
      empty.appendChild(goHist);
      els.lkActiveList.appendChild(empty);
      return;
    }

    if (active.length > 0) {
      var sec1 = el("div", "lk-sec-hd");
      sec1.appendChild(el("span", "lk-sec-lbl", "실행 중인 잠금"));
      sec1.appendChild(el("span", "lk-sec-cnt", String(active.length)));
      els.lkActiveList.appendChild(sec1);
      active.forEach(function (item) {
        els.lkActiveList.appendChild(buildEntryRow(item, false));
      });
    }

    if (queued.length > 0) {
      var sec2 = el("div", "lk-sec-hd");
      sec2.appendChild(el("span", "lk-sec-lbl", "대기열"));
      sec2.appendChild(el("span", "lk-sec-cnt", String(queued.length)));
      els.lkActiveList.appendChild(sec2);
      queued.forEach(function (item) {
        els.lkActiveList.appendChild(buildEntryRow(item, true));
      });
    }
  }

  // ===== Render History Tab =====
  function renderHistoryTab() {
    var hdata = state.historyData;
    if (!hdata) return;

    els.badgeHistory.textContent = "이력 " + hdata.total;
    els.lkHistoryList.textContent = "";

    var items = hdata.items || [];
    if (items.length === 0) {
      var empty = el("div", "lk-empty");
      empty.appendChild(el("strong", null, hdata.total === 0 ? "기록된 실행 이력이 없습니다" : "검색/필터 조건에 맞는 이력이 없습니다"));
      els.lkHistoryList.appendChild(empty);
      return;
    }

    items.forEach(function (item) {
      var row = el("div", "lk-hrow");
      var expanded = !!state.expandedHist[item.attempt_id];

      var btn = el("button", "lk-hrow-btn");
      btn.type = "button";
      btn.setAttribute("aria-expanded", expanded ? "true" : "false");

      var top = el("div", "lk-hrow-top");
      top.appendChild(el("span", "lk-out-badge " + item.outcome, outcomeLabel(item)));
      top.appendChild(el("span", "lk-scope-chip" + (item.domain === "remote" ? " remote" : ""), scopeLabel(item)));
      top.appendChild(el("span", "lk-lane-chip", item.lane));
      top.appendChild(el("span", "lk-h-time", fmtDurationShort(item.duration_ms) + " · " + fmtAgo(item.finished_at)));
      btn.appendChild(top);

      btn.appendChild(el("div", "lk-h-cmd", item.command));

      var meta = el("div", "lk-h-meta");
      meta.appendChild(el("span", null, item.owner ? item.owner.session_label + " (" + item.owner.harness + ")" : "외부 CLI (ws-mcp lock)"));
      if (item.fetch_paths && item.fetch_paths.length) {
        meta.appendChild(el("span", null, "· 회수 " + item.fetch_paths.length + "건"));
      }
      btn.appendChild(meta);

      btn.addEventListener("click", function () {
        state.expandedHist[item.attempt_id] = !state.expandedHist[item.attempt_id];
        renderHistoryTab();
      });
      row.appendChild(btn);

      if (expanded) {
        var det = el("div", "lk-h-detail");
        var kv = el("dl", "lk-h-kv");
        kv.appendChild(el("dt", null, "사유"));
        kv.appendChild(el("dd", null, item.reason || "-"));
        kv.appendChild(el("dt", null, "종료 코드"));
        kv.appendChild(el("dd", "mono", (item.exit_code != null ? "exit " + item.exit_code : "취소됨") + (item.signal ? " (" + item.signal + ")" : "")));
        kv.appendChild(el("dt", null, "작업 경로"));
        kv.appendChild(el("dd", "mono", item.cwd || "."));
        kv.appendChild(el("dt", null, "attempt_id"));
        kv.appendChild(el("dd", "mono", item.attempt_id));
        if (item.sync_dirs && item.sync_dirs.length) {
          kv.appendChild(el("dt", null, "sync_dirs"));
          kv.appendChild(el("dd", "mono", item.sync_dirs.join(", ")));
        }
        if (item.fetch_paths && item.fetch_paths.length) {
          kv.appendChild(el("dt", null, "fetch_paths"));
          var fdd = el("dd", "mono");
          var wrap = el("div", "lk-fetch-list");
          var isNonZero = item.exit_code != null && item.exit_code !== 0;
          var note = el("span", "lk-fetch-note" + (isNonZero ? " nonzero" : ""),
            isNonZero ? "오류/타임아웃(exit " + item.exit_code + ") 후에도 보존 회수됨:" : "정상 회수 완료:"
          );
          wrap.appendChild(note);
          item.fetch_paths.forEach(function (p) {
            wrap.appendChild(el("span", null, "• " + p));
          });
          fdd.appendChild(wrap);
          kv.appendChild(fdd);
        }
        det.appendChild(kv);
        row.appendChild(det);
      }

      els.lkHistoryList.appendChild(row);
    });
  }

  // ===== Render Composer Exec HUD Strip =====
  function renderExecHud() {
    var jobs = state.execJobs || [];
    els.xgroup.textContent = "";
    jobs.forEach(function (job) {
      var isQueued = job.lock_state === "queued";
      var isDone = job.state === "exited" || job.state === "stopped";
      var st = isQueued ? "queued" : (isDone ? "ok" : "running");

      var chip = el("button", "xchip" + (isDone ? " ended" : ""));
      chip.type = "button";
      chip.setAttribute("data-st", st);
      chip.setAttribute("data-job-id", job.id);

      var node = el("span", "xnode");
      node.setAttribute("data-st", st);
      var embText = isQueued ? "#" + job.queue_position : (job.origin === "user" ? "!" : ">_");
      var emb = el("span", "xemb" + (isQueued ? " queued" : (job.origin === "user" ? " user" : "")), embText);
      node.appendChild(emb);
      node.appendChild(el("span", "xring"));
      if (isDone) node.appendChild(el("span", "xbadge ok", "✓"));
      if (isQueued) node.appendChild(el("span", "xbadge warn", String(job.queue_position)));
      chip.appendChild(node);

      if (isQueued) {
        var loc = (job.lock_profile ? job.lock_profile + "/" : "") + (job.lock_lane || "default");
        chip.appendChild(el("span", "xlab", "대기 #" + job.queue_position + " · " + loc));
        if (job.lock_eta) chip.appendChild(el("span", "xst warn", job.lock_eta));
      } else {
        chip.appendChild(el("span", "xlab", cmdHead(job.command)));
        if (isDone) {
          chip.appendChild(el("span", "xst ok", "완료 0"));
        } else {
          var elapsed = el("span", "xel", fmtDurationSec(Math.max(0, Math.floor((Date.now() - job.started_at) / 1000))));
          elapsed.setAttribute("data-xsince", String(job.started_at));
          chip.appendChild(elapsed);
        }
      }

      chip.addEventListener("mouseenter", function () { showExecTip(job); });
      chip.addEventListener("mouseleave", hideExecTip);
      chip.addEventListener("focus", function () { showExecTip(job); });
      chip.addEventListener("blur", hideExecTip);
      chip.addEventListener("click", function () {
        if (isQueued && job.attempt_id) {
          openDrawerAndFocus(job.attempt_id);
        } else {
          showToast("Exec HUD: " + cmdHead(job.command) + (isDone ? " (완료)" : " (실행 중)"));
        }
      });

      els.xgroup.appendChild(chip);
    });
  }

  function showExecTip(job) {
    if (!els.xtip) return;
    els.xtip.textContent = "";
    var hd = el("div", "xtt-head");
    hd.appendChild(el("span", "xtt-title", job.id));
    var statusText = job.lock_state === "queued" ? "대기 #" + job.queue_position : (job.state === "exited" ? "완료 0" : "실행 중");
    hd.appendChild(el("span", "xtt-pill", statusText));
    els.xtip.appendChild(hd);
    els.xtip.appendChild(el("pre", "xtt-cmd", "$ " + job.command));

    var kv = el("dl", "xtt-kv");
    function addRow(k, v) {
      kv.appendChild(el("dt", null, k));
      kv.appendChild(el("dd", null, v));
    }
    if (job.lock_lane) {
      addRow("잠금 대상", (job.lock_profile ? job.lock_profile + " / " : "로컬 / ") + job.lock_lane);
    }
    if (job.lock_eta) addRow("예상 ETA", job.lock_eta);
    if (job.lock_timeout_sec) addRow("상한 시간", fmtDurationSec(job.lock_timeout_sec) + " (exit 124)");
    els.xtip.appendChild(kv);

    if (job.lock_state === "queued") {
      els.xtip.appendChild(el("div", "xtt-hint", "클릭하면 실행 잠금 큐에서 해당 대기 항목으로 이동합니다 →"));
    }
    els.xtip.hidden = false;
  }

  function hideExecTip() {
    if (els.xtip) els.xtip.hidden = true;
  }

  // ===== Actions =====
  function executeFence(item) {
    state.confirmAttemptId = "";
    state.fencingIds[item.attempt_id] = true;
    setNote("펜싱 요청 전송 중 (" + (item.profile || "local") + "/" + item.lane + ")…", false);
    renderActiveTab();

    api.fenceLock({
      domain: item.domain,
      profile: item.profile || "",
      lane: item.lane,
      attempt_id: item.attempt_id
    }).then(function (res) {
      delete state.fencingIds[item.attempt_id];
      if (!res.ok) {
        setNote(res.error || "펜싱 실패", true);
      } else {
        setNote("강제 해제(펜싱) 완료 — 실행 이력에 기록되었습니다.", false);
        showToast("펜싱 완료: " + (item.profile ? item.profile + "/" : "local/") + item.lane);
      }
      return Promise.all([refreshLocks(), refreshHistory(), refreshExecJobs()]);
    });
  }

  function executeCancelWaiter(item) {
    state.cancelingIds[item.attempt_id] = true;
    renderActiveTab();
    api.cancelWaiter({
      domain: item.domain,
      profile: item.profile || "",
      lane: item.lane,
      attempt_id: item.attempt_id
    }).then(function (res) {
      delete state.cancelingIds[item.attempt_id];
      if (!res.ok) {
        setNote(res.error || "대기 취소 실패", true);
      } else {
        setNote("대기열 항목이 취소되었습니다.", false);
        showToast("대기 취소됨: " + cmdHead(item.command));
      }
      return Promise.all([refreshLocks(), refreshHistory(), refreshExecJobs()]);
    });
  }

  function openDrawerAndFocus(attemptId) {
    state.open = true;
    els.locksPop.hidden = false;
    state.focusedAttemptId = attemptId || "";
    switchTab("active");
    setTimeout(function () {
      var target = els.lkActiveList.querySelector('[data-attempt-id="' + attemptId + '"]');
      if (target) {
        target.scrollIntoView({ block: "nearest", behavior: "smooth" });
      }
    }, 40);
  }

  function switchTab(tabName) {
    state.tab = tabName;
    var isActive = tabName === "active";
    els.tabActive.setAttribute("aria-selected", isActive ? "true" : "false");
    els.tabHistory.setAttribute("aria-selected", isActive ? "false" : "true");
    els.panelActive.hidden = !isActive;
    els.panelHistory.hidden = isActive;
    if (!isActive) refreshHistory();
  }

  function toggleDrawer(forceOpen) {
    state.open = typeof forceOpen === "boolean" ? forceOpen : !state.open;
    els.locksPop.hidden = !state.open;
    els.locksTrigger.setAttribute("aria-expanded", state.open ? "true" : "false");
    if (state.open) {
      els.locksPop.focus({ preventScroll: true });
    }
  }

  // ===== Data Refreshers =====
  function refreshLocks() {
    return api.getLocks().then(function (data) {
      state.locksData = data;
      renderPill();
      renderAlertBanner();
      renderActiveTab();
    });
  }

  function refreshHistory() {
    return api.getHistory({
      scope: state.histFilter,
      q: state.histQuery
    }).then(function (data) {
      state.historyData = data;
      renderHistoryTab();
    });
  }

  function refreshExecJobs() {
    return api.getExecJobs().then(function (data) {
      state.execJobs = data.jobs || [];
      renderExecHud();
    });
  }

  function refreshAll() {
    return Promise.all([refreshLocks(), refreshHistory(), refreshExecJobs()]);
  }

  // ===== Top Mockup Toolbar Controls =====
  function setScenario(name) {
    state.scenario = name;
    state.confirmAttemptId = "";
    state.focusedAttemptId = "";
    state.fencingIds = Object.create(null);
    state.cancelingIds = Object.create(null);
    document.querySelectorAll("[data-scenario]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-scenario") === name ? "true" : "false");
    });

    if (name === "mobile-alert") {
      setViewport("mobile");
    } else if (state.viewport === "mobile") {
      setViewport("desktop");
    }

    api.loadScenario(name).then(function () {
      if (name === "idle-history") {
        switchTab("history");
      } else {
        switchTab("active");
      }
      toggleDrawer(true);
      setNote("", false);
      return refreshAll();
    });
  }

  function setViewport(vp) {
    state.viewport = vp;
    els.simFrame.setAttribute("data-viewport", vp);
    document.querySelectorAll("[data-viewport-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-viewport-btn") === vp ? "true" : "false");
    });
  }

  function setTheme(theme) {
    state.theme = theme;
    if (theme === "light") {
      document.documentElement.setAttribute("data-theme", "light");
    } else {
      document.documentElement.removeAttribute("data-theme");
    }
    document.querySelectorAll("[data-theme-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-theme-btn") === theme ? "true" : "false");
    });
  }

  // ===== Event Wiring =====
  els.locksTrigger.addEventListener("click", function () {
    toggleDrawer();
  });

  els.lkClose.addEventListener("click", function () {
    toggleDrawer(false);
  });

  els.lkRefresh.addEventListener("click", function () {
    els.lkRefresh.classList.add("lk-spin");
    setNote("잠금 상태 새로고침 중…", false);
    refreshAll().then(function () {
      setTimeout(function () {
        els.lkRefresh.classList.remove("lk-spin");
        setNote("새로고침 완료", false);
      }, 280);
    });
  });

  els.tabActive.addEventListener("click", function () { switchTab("active"); });
  els.tabHistory.addEventListener("click", function () { switchTab("history"); });

  document.querySelectorAll(".lk-fchip").forEach(function (btn) {
    btn.addEventListener("click", function () {
      state.histFilter = btn.getAttribute("data-filter");
      document.querySelectorAll(".lk-fchip").forEach(function (b) {
        b.setAttribute("aria-pressed", b === btn ? "true" : "false");
      });
      refreshHistory();
    });
  });

  els.lkHistSearch.addEventListener("input", function (e) {
    state.histQuery = e.target.value || "";
    refreshHistory();
  });

  els.lkClearHistory.addEventListener("click", function () {
    api.clearHistory().then(function () {
      setNote("메모리 이력 링 버퍼를 비웠습니다.", false);
      return refreshHistory();
    });
  });

  document.querySelectorAll("[data-scenario]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setScenario(btn.getAttribute("data-scenario"));
    });
  });

  document.querySelectorAll("[data-viewport-btn]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setViewport(btn.getAttribute("data-viewport-btn"));
    });
  });

  document.querySelectorAll("[data-theme-btn]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setTheme(btn.getAttribute("data-theme-btn"));
    });
  });

  els.btnSimStep.addEventListener("click", function () {
    api.simulateStep().then(function (msg) {
      els.simSse.classList.add("pulse");
      setTimeout(function () { els.simSse.classList.remove("pulse"); }, 550);
      setNote("SSE 수신: " + msg, false);
      showToast(msg);
      return refreshAll();
    });
  });

  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") {
      if (state.confirmAttemptId) {
        state.confirmAttemptId = "";
        renderActiveTab();
      } else if (state.open) {
        toggleDrawer(false);
      }
    }
  });

  // Subscribe to simulated SSE locks/execjobs wakes
  api.subscribe(function () {
    refreshAll();
  });

  // 1-second live timer for observed duration, cap countdowns, and HUD elapsed time
  setInterval(function () {
    if (document.hidden) return;
    document.querySelectorAll("[data-seen-at]").forEach(function (node) {
      var seenAt = Number(node.getAttribute("data-seen-at"));
      var prefix = node.getAttribute("data-prefix") || "";
      node.textContent = prefix + fmtDurationSec(Math.max(0, Math.floor((Date.now() - seenAt) / 1000)));
    });
    document.querySelectorAll(".lk-cap-text[data-timeout-sec]").forEach(function (node) {
      updateCapElement(
        node,
        null,
        Number(node.getAttribute("data-started-at")),
        Number(node.getAttribute("data-timeout-sec")),
        node.getAttribute("data-is-queued") === "1"
      );
    });
    document.querySelectorAll(".lk-progress-fill[data-timeout-sec]").forEach(function (node) {
      updateCapElement(
        null,
        node,
        Number(node.getAttribute("data-started-at")),
        Number(node.getAttribute("data-timeout-sec")),
        false
      );
    });
    document.querySelectorAll("[data-xsince]").forEach(function (node) {
      var started = Number(node.getAttribute("data-xsince"));
      node.textContent = fmtDurationSec(Math.max(0, Math.floor((Date.now() - started) / 1000)));
    });
  }, 1000);

  // Boot
  setTheme("dark");
  setViewport("desktop");
  refreshAll();
})(window);
