(function (doc) {
  "use strict";

  var api = window.MockEphemeralAPI;
  if (!api) return;

  var state = {
    theme: "dark",              // "dark" | "light"
    viewport: "desktop",        // "desktop" | "medium" | "compact"
    activePopover: "ephemeral", // null | "ephemeral" | "holders" | "usage"
    filter: "all",              // "all" | "on" | "err"
    onlyCurrentSession: false,
    snapshot: null,
    selectedId: "ep_01jf9a9e4m",
    auditOpen: true,
    auditDetail: null,
    auditError: null,
    auditTab: "output",         // "prompt" | "system" | "output" | "meta"
    wrap: true,
    dragPos: null,              // { left, top } when user drags .au-win
    copyTimer: 0
  };

  // DOM refs
  var simViewport = doc.getElementById("sim-viewport");
  var shellBottom = doc.getElementById("shell-bottom");
  var talert = doc.getElementById("talert");
  var epTrigger = doc.getElementById("ephemeral-trigger");
  var holdersTrigger = doc.getElementById("holders-trigger");
  var usageTrigger = doc.getElementById("usage-trigger");

  var epPop = doc.getElementById("ep-pop");
  var holdersPop = doc.getElementById("holders-pop");
  var usagePop = doc.getElementById("usage-pop");

  var epSumEl = doc.getElementById("ep-sum");
  var epRefreshBtn = doc.getElementById("ep-refresh-btn");
  var epCloseBtn = doc.getElementById("ep-close-btn");
  var epFiltersEl = doc.getElementById("ep-filters");
  var epCapMetaEl = doc.getElementById("ep-cap-meta");
  var epTbody = doc.getElementById("ep-tbody");
  var epEmpty = doc.getElementById("ep-empty");

  var auWin = doc.getElementById("ep-au-win");
  var auWhd = doc.getElementById("ep-au-whd");
  var auStatus = doc.getElementById("ep-au-status");
  var auName = doc.getElementById("ep-au-name");
  var auId = doc.getElementById("ep-au-id");
  var auPrev = doc.getElementById("ep-au-prev");
  var auNext = doc.getElementById("ep-au-next");
  var auCancel = doc.getElementById("ep-au-cancel");
  var auClose = doc.getElementById("ep-au-close");
  var auTabs = doc.getElementById("ep-au-tabs");
  var auTbar = doc.getElementById("ep-au-tbar");
  var auTbarInfo = doc.getElementById("ep-au-tbar-info");
  var auWrapBtn = doc.getElementById("ep-au-wrap");
  var auCopyBtn = doc.getElementById("ep-au-copy");
  var auPanel = doc.getElementById("ep-au-panel");

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function isOnStatus(st) {
    return st === "running" || st === "starting" || st === "queued";
  }

  function statusCode(st) {
    if (isOnStatus(st)) return "ON";
    if (st === "succeeded") return "OK";
    if (st === "failed") return "ERR";
    if (st === "timed_out") return "T/O";
    if (st === "cancelled") return "CNCL";
    return String(st || "?").toUpperCase();
  }

  function statusClass(st) {
    if (isOnStatus(st)) return "st-on";
    if (st === "succeeded") return "st-ok";
    if (st === "failed") return "st-err";
    if (st === "timed_out") return "st-to";
    return "st-cncl";
  }

  function fmtDur(ms) {
    if (typeof ms !== "number" || !isFinite(ms) || ms < 0) return "—";
    if (ms < 1000) return Math.round(ms) + "ms";
    return (ms / 1000).toFixed(1) + "s";
  }

  function fmtCompactTok(n) {
    if (typeof n !== "number" || !isFinite(n)) return "—";
    if (n < 1000) return String(Math.round(n));
    return (n / 1000).toFixed(1) + "k";
  }

  function fmtTokensCell(u) {
    if (!u) return "—";
    return fmtCompactTok(u.input_tokens) + " / " + fmtCompactTok(u.output_tokens);
  }

  function fmtClock(ts) {
    if (!ts) return "—";
    var d = new Date(ts);
    return [d.getHours(), d.getMinutes(), d.getSeconds()]
      .map(function (v) { return v < 10 ? "0" + v : String(v); })
      .join(":");
  }

  function fmtBytes(n) {
    if (typeof n !== "number" || !isFinite(n) || n < 0) return "0 B";
    if (n < 1024) return Math.round(n) + " B";
    if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
    return (n / 1048576).toFixed(1) + " MB";
  }

  function isNarrowMode() {
    var w = simViewport.clientWidth || 1440;
    return w < 1000 || state.viewport !== "desktop";
  }

  function applyToolbarState() {
    doc.documentElement.setAttribute("data-theme", state.theme);
    simViewport.setAttribute("data-vp", state.viewport);

    var w = simViewport.clientWidth || (state.viewport === "compact" ? 580 : state.viewport === "medium" ? 900 : 1440);
    var effectiveCompact = state.viewport === "compact" || w <= 600;
    var effectiveMedium = !effectiveCompact && (state.viewport === "medium" || w < 1000);

    simViewport.classList.toggle("is-compact", effectiveCompact);
    simViewport.classList.toggle("is-medium", effectiveMedium);
    talert.hidden = state.viewport !== "medium";

    var btns = doc.querySelectorAll("[data-ctrl]");
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      var k = b.getAttribute("data-ctrl");
      var v = b.getAttribute("data-val");
      var on = (k === "theme" && state.theme === v) || (k === "vp" && state.viewport === v);
      b.setAttribute("aria-pressed", on ? "true" : "false");
    }

    fitBottomBar();
  }

  function fitBottomBar() {
    var right = doc.getElementById("slot-bot-right");
    if (!shellBottom || !right) return;
    shellBottom.classList.remove("bu");
    if (right.scrollWidth > right.clientWidth + 1) {
      shellBottom.classList.add("bu");
    }
  }

  function renderTrigger() {
    var snap = state.snapshot;
    if (!snap) return;

    var calls = snap.calls || [];
    var onCount = snap.on_count || 0;
    var errCount = 0;
    for (var i = 0; i < calls.length; i++) {
      if (calls[i].status === "failed" || calls[i].status === "timed_out") errCount++;
    }

    epTrigger.setAttribute("data-state", onCount > 0 ? "on" : "idle");
    epTrigger.setAttribute("data-has-err", errCount > 0 ? "true" : "false");

    var countEl = epTrigger.querySelector(".ep-count");
    if (countEl) countEl.textContent = String(onCount);

    var tipParts = ["EphemeralPool — ON " + onCount + "건"];
    tipParts.push("링 버퍼 " + calls.length + "/" + snap.capacity);
    if (errCount > 0) tipParts.push("최근 오류/타임아웃 " + errCount + "건");
    var tip = tipParts.join(" · ");
    epTrigger.title = tip;
    epTrigger.setAttribute("aria-label", tip);

    fitBottomBar();
  }

  function filteredCalls() {
    var calls = (state.snapshot && state.snapshot.calls) || [];
    return calls.filter(function (c) {
      if (state.onlyCurrentSession && !c.attribution.is_current_session) return false;
      if (state.filter === "on") return isOnStatus(c.status);
      if (state.filter === "err") return c.status === "failed" || c.status === "timed_out";
      return true;
    });
  }

  function renderMatrixChrome() {
    var snap = state.snapshot;
    if (!snap) return;
    var calls = snap.calls || [];
    var onCount = snap.on_count || 0;

    epSumEl.textContent = (onCount > 0 ? onCount + " ON · " : "") + calls.length + "/" + snap.capacity;
    epSumEl.setAttribute("data-tone", onCount > 0 ? "on" : "idle");
    epCapMetaEl.innerHTML = "총 <b>" + snap.total_recorded + "</b> · 퇴출 <b>" + snap.evicted_count + "</b>";

    var errCnt = 0;
    var curSessCnt = 0;
    for (var i = 0; i < calls.length; i++) {
      if (calls[i].status === "failed" || calls[i].status === "timed_out") errCnt++;
      if (calls[i].attribution.is_current_session) curSessCnt++;
    }

    epFiltersEl.innerHTML =
      '<button type="button" class="ep-fchip" data-filter="all" aria-pressed="' + (state.filter === "all") + '">전체 ' + calls.length + "</button>" +
      '<button type="button" class="ep-fchip" data-filter="on" aria-pressed="' + (state.filter === "on") + '">실행 중 ' + onCount + "</button>" +
      '<button type="button" class="ep-fchip' + (errCnt > 0 ? " is-err" : "") + '" data-filter="err" aria-pressed="' + (state.filter === "err") + '">오류 ' + errCnt + "</button>" +
      '<span class="ep-fdiv" aria-hidden="true"></span>' +
      '<button type="button" class="ep-fchip" data-cur-sess aria-pressed="' + state.onlyCurrentSession + '">현재 세션 ' + curSessCnt + "</button>";
  }

  function renderMatrix() {
    renderMatrixChrome();
    var list = filteredCalls();
    if (!list.length) {
      epTbody.innerHTML = "";
      epEmpty.hidden = false;
      return;
    }
    epEmpty.hidden = true;

    var html = "";
    for (var i = 0; i < list.length; i++) {
      var c = list[i];
      var sel = state.auditOpen && state.selectedId === c.id;
      var attr = c.attribution;
      var rt = c.runtime;
      var lc = c.lifecycle;
      var on = isOnStatus(c.status);
      var durMs = c.status === "queued" || c.status === "starting" ? lc.queued_ms : lc.exec_ms;

      var rotHtml = attr.context_mode === "BoundedRotation"
        ? '<span class="ep-rot-tag" title="BoundedRotation 컨텍스트 유지">' + attr.rotation_turn + "/" + attr.rotation_limit + "</span>"
        : "";
      var flagDot = (c.flags.redacted || c.flags.truncated)
        ? '<span class="ep-flag-dot" title="' + (c.flags.redacted ? "[REDACTED] " : "") + (c.flags.truncated ? "truncated" : "") + '"></span>'
        : "";

      html += '<tr class="ep-mrow' + (sel ? " is-sel" : "") + '" data-call-id="' + esc(c.id) + '" tabindex="0">' +
        '<td><span class="ep-st ' + statusClass(c.status) + '">' + esc(statusCode(c.status)) + "</span></td>" +
        '<td><span class="ep-cell-role"><span class="ep-role-nm">' + esc(attr.role) + "</span>" + rotHtml + flagDot + "</span></td>" +
        '<td class="ep-cell-mono">' + esc(attr.tier) + "</td>" +
        '<td class="ep-cell-mono">' + esc(rt.harness) + "</td>" +
        '<td class="ep-cell-model" title="' + esc(rt.model + " · " + rt.effort) + '">' + esc(rt.model + " · " + rt.effort) + "</td>" +
        '<td class="ep-cell-mono num">' + esc(fmtTokensCell(c.usage)) + "</td>" +
        '<td class="ep-cell-mono ep-cell-dur num' + (on ? " is-live" : "") + '">' + esc(fmtDur(durMs)) + "</td>" +
        '<td class="ep-cell-mono num">' + esc(fmtClock(lc.created_at)) + "</td>" +
      "</tr>";
    }
    epTbody.innerHTML = html;
  }

  function renderCodeBody(text, field, detail) {
    var src = String(text || "");
    if (!src) {
      return '<div class="au-state">기록된 페이로드가 없습니다.</div>';
    }
    var trunc = detail.stored_trunc && detail.stored_trunc[field];
    var reds = (detail.redactions || []).filter(function (r) { return r.field === field; });
    var lines = src.split("\n");
    var gapAfter = trunc ? 2 : -1;

    var html = '<div class="au-code' + (state.wrap ? " au-wrap" : "") + '">';
    for (var i = 0; i < lines.length; i++) {
      var lineHtml = esc(lines[i]);
      if (reds.length && lineHtml.indexOf("***") !== -1) {
        var r = reds[0];
        var chip = '<span class="au-red" title="마스킹 규칙: ' + esc(r.rule) + " (" + r.length + 'B)">🔒 ' + esc(r.rule) + " · " + r.length + "B</span>";
        lineHtml = lineHtml.replace("***", chip);
      }
      html += '<div class="au-line"><span class="au-lnum">' + (i + 1) + '</span><span class="au-ltxt">' + (lineHtml || " ") + "</span></div>";
      if (trunc && i === gapAfter) {
        var omitted = Math.max(0, trunc.original_bytes - trunc.head_bytes - trunc.tail_bytes);
        html += '<div class="au-trunc-row"><span>truncated · 원본 ' + esc(fmtBytes(trunc.original_bytes)) + " 중 " + esc(fmtBytes(omitted)) + " 생략됨 (head " + trunc.head_bytes + " B · tail " + trunc.tail_bytes + " B 보존)</span></div>";
      }
    }
    html += "</div>";
    return html;
  }

  function getTabPayload(detail, tab) {
    if (!detail) return "";
    if (tab === "prompt") return detail.prompt || "";
    if (tab === "system") return detail.system_prompt || "";
    if (tab === "output") {
      if (detail.flags.has_raw_rejected && detail.raw_rejected_output) return detail.raw_rejected_output;
      return detail.output || "";
    }
    if (tab === "meta") {
      return JSON.stringify({
        id: detail.id,
        seq: detail.seq,
        status: detail.status,
        attribution: detail.attribution,
        runtime: detail.runtime,
        lifecycle: detail.lifecycle,
        usage: detail.usage,
        error: detail.error
      }, null, 2);
    }
    return "";
  }

  function renderAuditBanners(detail) {
    var html = "";
    if (detail.attribution.context_mode === "BoundedRotation") {
      html += '<div class="au-banner is-info"><span><strong>BoundedRotation 컨텍스트 유지:</strong> turn ' +
        detail.attribution.rotation_turn + "/" + detail.attribution.rotation_limit +
        " — 이전 턴 대화 컨텍스트가 유지된 상태에서 실행되었습니다 (PureOneShot 아님).</span></div>";
    }
    if (detail.status === "failed" && detail.flags.has_raw_rejected && detail.error) {
      html += '<div class="au-banner is-err"><span><strong>스키마 검증 실패 (' + esc(detail.error.code) + "):</strong> " +
        esc(detail.error.message) + " — 거부된 원시 응답(raw_rejected_output)을 보존했습니다.</span></div>";
    }
    if (detail.status === "timed_out" && detail.error) {
      html += '<div class="au-banner is-warn"><span><strong>60초 상한 타임아웃:</strong> ' +
        esc(detail.error.message) + (detail.error.async_cleanup ? " (" + esc(detail.error.async_cleanup) + ")" : "") + "</span></div>";
    }
    if (detail.status === "cancelled" && detail.error) {
      html += '<div class="au-banner"><span><strong>호출 취소됨:</strong> ' + esc(detail.error.message) + "</span></div>";
    }
    return html;
  }

  function renderAuditMeta(detail) {
    var attr = detail.attribution;
    var rt = detail.runtime;
    var lc = detail.lifecycle;
    var u = detail.usage;
    var rows = [
      ["호출 역할 / 패밀리", attr.role + " (" + attr.caller_family + ")"],
      ["목적", attr.purpose],
      ["소유 세션", attr.owning_session],
      ["컨텍스트 모드", attr.context_mode === "BoundedRotation" ? "BoundedRotation · turn " + attr.rotation_turn + "/" + attr.rotation_limit : "PureOneShot"],
      ["하네스 · 모델 · Effort", rt.harness + " · " + rt.model + " · " + rt.effort],
      ["티어", attr.tier],
      ["지연 / 실행 시간", "queue " + fmtDur(lc.queued_ms) + " · exec " + fmtDur(lc.exec_ms)],
      ["타임스탬프", "생성 " + fmtClock(lc.created_at) + (lc.ended_at ? " → 종료 " + fmtClock(lc.ended_at) : " · 진행중")],
      ["토큰 사용량 (in / out / cache)", u ? u.input_tokens.toLocaleString() + " / " + u.output_tokens.toLocaleString() + " / " + u.cached_tokens.toLocaleString() + " (합계 " + u.total_tokens.toLocaleString() + ")" : "N/A (미제공 또는 완료 전)"]
    ];
    if (detail.error) {
      rows.push(["오류 코드 / 메시지", detail.error.code + " — " + detail.error.message, true]);
      if (detail.error.async_cleanup) {
        rows.push(["비동기 정리", detail.error.async_cleanup, true]);
      }
    }
    return '<div class="au-meta">' + rows.map(function (r) {
      return '<div class="au-kv' + (r[2] ? " span2" : "") + '"><span class="au-k">' + esc(r[0]) + '</span><span class="au-v">' + esc(r[1]) + "</span></div>";
    }).join("") + "</div>";
  }

  function renderAuditPopup() {
    if (!state.auditOpen || !state.selectedId) {
      auWin.hidden = true;
      return;
    }

    var d = state.auditDetail;
    auWin.hidden = false;

    var list = filteredCalls();
    var idx = -1;
    for (var i = 0; i < list.length; i++) {
      if (list[i].id === state.selectedId) { idx = i; break; }
    }
    auPrev.disabled = idx <= 0;
    auNext.disabled = idx < 0 || idx >= list.length - 1;

    if (state.auditError) {
      auStatus.className = "ep-st st-err";
      auStatus.textContent = "ERR";
      auName.textContent = state.selectedId;
      auId.textContent = "";
      auCancel.hidden = true;
      auTbar.hidden = true;
      auPanel.innerHTML = '<div class="au-state">' + esc(state.auditError) + "</div>";
      placeAuditWin();
      return;
    }

    if (!d) {
      auPanel.innerHTML = '<div class="au-state">감사 로그를 불러오는 중...</div>';
      placeAuditWin();
      return;
    }

    auStatus.className = "ep-st " + statusClass(d.status);
    auStatus.textContent = statusCode(d.status);
    auName.textContent = d.attribution.role + " · " + d.runtime.harness + "/" + d.runtime.model;
    auId.textContent = "#" + d.seq + " · " + d.id;
    auCancel.hidden = !isOnStatus(d.status);

    var outTabTxt = d.flags.has_raw_rejected ? "응답 / Raw (거부됨)" : "응답 / Raw";
    var tabs = [
      ["prompt", "프롬프트", d.flags.truncated ? '<span class="au-tab-cnt is-warn">trunc</span>' : (d.flags.redacted ? '<span class="au-tab-cnt is-warn">masked</span>' : "")],
      ["system", "시스템", ""],
      ["output", outTabTxt, d.flags.has_raw_rejected ? '<span class="au-tab-cnt is-err">rejected</span>' : ""],
      ["meta", "메타", d.error ? '<span class="au-tab-cnt is-err">!</span>' : ""]
    ];
    auTabs.innerHTML = tabs.map(function (t) {
      return '<button type="button" class="au-tab" role="tab" data-au-tab="' + t[0] + '" aria-selected="' + (state.auditTab === t[0]) + '">' +
        esc(t[1]) + t[2] + "</button>";
    }).join("");

    var isMeta = state.auditTab === "meta";
    var text = getTabPayload(d, state.auditTab);
    auTbar.hidden = false;
    auWrapBtn.hidden = isMeta;
    auWrapBtn.setAttribute("aria-pressed", state.wrap ? "true" : "false");
    auCopyBtn.disabled = !text;

    if (isMeta) {
      auTbarInfo.textContent = "Execution Metadata · JSON 복사 가능";
      auPanel.innerHTML = renderAuditBanners(d) + renderAuditMeta(d);
    } else {
      var bytes = text ? new Blob([text]).size : 0;
      auTbarInfo.textContent = text ? fmtBytes(bytes) + " · " + text.split("\n").length + " lines" : "비어 있음";
      var field = state.auditTab === "prompt" ? "prompt" : state.auditTab === "system" ? "system_prompt" : (d.flags.has_raw_rejected ? "raw_rejected_output" : "output");
      auPanel.innerHTML = renderAuditBanners(d) + renderCodeBody(text, field, d);
    }

    placeAuditWin();
  }

  function placeMatrixPopover() {
    var vpRect = simViewport.getBoundingClientRect();
    var barRect = shellBottom.getBoundingClientRect();
    var vw = vpRect.width;
    var vh = vpRect.height;
    var margin = 8;
    var bottomAnchor = barRect.top - vpRect.top - 4;

    function placeAbove(popEl, trigEl) {
      if (!popEl || popEl.hidden || !trigEl) return;
      var a = trigEl.getBoundingClientRect();
      var maxH = Math.max(180, Math.min(520, vh - 54, Math.floor(bottomAnchor - margin)));
      popEl.style.maxHeight = maxH + "px";
      var w = popEl.offsetWidth;
      var h = Math.min(popEl.offsetHeight, maxH);
      var trigRight = a.right - vpRect.left;
      var left = Math.round(Math.max(margin, Math.min(trigRight - w, vw - w - margin)));
      var top = Math.round(Math.max(margin, bottomAnchor - h));
      popEl.style.left = left + "px";
      popEl.style.top = top + "px";
    }

    if (state.activePopover === "ephemeral") placeAbove(epPop, epTrigger);
    else if (state.activePopover === "holders") placeAbove(holdersPop, holdersTrigger);
    else if (state.activePopover === "usage") placeAbove(usagePop, usageTrigger);
  }

  function placeAuditWin() {
    if (auWin.hidden || isNarrowMode()) return;
    var vw = simViewport.clientWidth;
    var vh = simViewport.clientHeight;
    var margin = 10;
    var topLimit = 44;
    var botLimit = vh - 34;

    var w = Math.min(560, vw - margin * 2);
    var h = Math.min(510, botLimit - topLimit);
    auWin.style.width = w + "px";
    auWin.style.height = h + "px";

    if (state.dragPos) {
      var dl = Math.max(margin, Math.min(state.dragPos.left, vw - w - margin));
      var dt = Math.max(topLimit, Math.min(state.dragPos.top, botLimit - h));
      auWin.style.left = Math.round(dl) + "px";
      auWin.style.top = Math.round(dt) + "px";
      return;
    }

    // Position beside/left of matrix popover when room exists, else overlap cleanly offset
    var epLeft = parseFloat(epPop.style.left);
    var defaultLeft = !epPop.hidden && !isNaN(epLeft) && epLeft > 380
      ? Math.max(margin, epLeft - w - 10)
      : Math.max(margin, Math.round((vw - w) / 2 - 40));
    var defaultTop = Math.max(topLimit, Math.round(botLimit - h - 10));
    auWin.style.left = defaultLeft + "px";
    auWin.style.top = defaultTop + "px";
  }

  function setPopover(kind) {
    state.activePopover = kind;
    epTrigger.setAttribute("aria-expanded", kind === "ephemeral" ? "true" : "false");
    holdersTrigger.setAttribute("aria-expanded", kind === "holders" ? "true" : "false");
    usageTrigger.setAttribute("aria-expanded", kind === "usage" ? "true" : "false");

    epPop.hidden = kind !== "ephemeral";
    holdersPop.hidden = kind !== "holders";
    usagePop.hidden = kind !== "usage";

    if (kind === "ephemeral") {
      renderMatrix();
    }
    placeMatrixPopover();
    if (state.auditOpen) placeAuditWin();
  }

  function pickDefaultTab(d) {
    if (!d) return "prompt";
    if (d.status === "failed") return d.flags.has_raw_rejected ? "output" : "meta";
    if (d.status === "timed_out" || d.status === "cancelled") return "meta";
    if (d.output) return "output";
    return "prompt";
  }

  function loadAudit(id, autoTab) {
    if (!id) return;
    api.getCall(id).then(function (rec) {
      if (state.selectedId !== id) return;
      state.auditDetail = rec;
      state.auditError = null;
      if (autoTab) state.auditTab = pickDefaultTab(rec);
      renderMatrix();
      renderAuditPopup();
    }).catch(function (err) {
      if (state.selectedId !== id) return;
      state.auditDetail = null;
      state.auditError = (err && err.message) || "항목을 불러올 수 없습니다.";
      renderMatrix();
      renderAuditPopup();
    });
  }

  function openAuditRow(id) {
    state.selectedId = id;
    state.auditOpen = true;
    loadAudit(id, true);
  }

  function refreshAll() {
    return api.listCalls().then(function (snap) {
      state.snapshot = snap;
      renderTrigger();
      if (state.activePopover === "ephemeral") {
        renderMatrix();
        placeMatrixPopover();
      }
      if (state.auditOpen && state.selectedId) {
        loadAudit(state.selectedId, false);
      }
    });
  }

  // Dragging for desktop .au-win
  var drag = null;
  auWhd.addEventListener("pointerdown", function (e) {
    if (isNarrowMode() || e.target.closest("button")) return;
    var r = auWin.getBoundingClientRect();
    var vp = simViewport.getBoundingClientRect();
    drag = {
      id: e.pointerId,
      ox: e.clientX - r.left,
      oy: e.clientY - r.top,
      vpLeft: vp.left,
      vpTop: vp.top
    };
    auWhd.setPointerCapture(e.pointerId);
  });

  auWhd.addEventListener("pointermove", function (e) {
    if (!drag || e.pointerId !== drag.id) return;
    state.dragPos = {
      left: e.clientX - drag.vpLeft - drag.ox,
      top: e.clientY - drag.vpTop - drag.oy
    };
    placeAuditWin();
  });

  auWhd.addEventListener("pointerup", function (e) {
    if (drag && e.pointerId === drag.id) drag = null;
  });

  // Event delegation
  doc.addEventListener("click", function (e) {
    var ctrlBtn = e.target.closest && e.target.closest("[data-ctrl]");
    if (ctrlBtn) {
      var k = ctrlBtn.getAttribute("data-ctrl");
      var v = ctrlBtn.getAttribute("data-val");
      if (k === "theme") state.theme = v;
      else if (k === "vp") {
        state.viewport = v;
        state.dragPos = null;
      }
      applyToolbarState();
      placeMatrixPopover();
      renderAuditPopup();
      return;
    }

    var simBtn = e.target.closest && e.target.closest("[data-sim]");
    if (simBtn) {
      api.simulate(simBtn.getAttribute("data-sim"));
      return;
    }

    var fBtn = e.target.closest && e.target.closest("[data-filter]");
    if (fBtn) {
      state.filter = fBtn.getAttribute("data-filter");
      renderMatrix();
      placeMatrixPopover();
      return;
    }

    if (e.target.closest && e.target.closest("[data-cur-sess]")) {
      state.onlyCurrentSession = !state.onlyCurrentSession;
      renderMatrix();
      placeMatrixPopover();
      return;
    }

    var row = e.target.closest && e.target.closest("tr.ep-mrow[data-call-id]");
    if (row) {
      openAuditRow(row.getAttribute("data-call-id"));
      return;
    }

    var tabBtn = e.target.closest && e.target.closest("[data-au-tab]");
    if (tabBtn) {
      state.auditTab = tabBtn.getAttribute("data-au-tab");
      renderAuditPopup();
      return;
    }

    if (e.target.closest && e.target.closest("[data-close-sib]")) {
      setPopover(null);
      return;
    }

    // Outside click inside simViewport closes open matrix popover (not audit popup unless clicked outside both)
    if (simViewport.contains(e.target)) {
      var inTrig = e.target.closest("#ephemeral-trigger, #holders-trigger, #usage-trigger");
      var inPop = e.target.closest(".rpop");
      var inAu = e.target.closest("#ep-au-win");
      if (state.activePopover && !inTrig && !inPop && !inAu) {
        setPopover(null);
      }
    }
  });

  epTbody.addEventListener("keydown", function (e) {
    if (e.key === "Enter" || e.key === " ") {
      var row = e.target.closest && e.target.closest("tr.ep-mrow[data-call-id]");
      if (row) {
        e.preventDefault();
        openAuditRow(row.getAttribute("data-call-id"));
      }
    }
  });

  epTrigger.addEventListener("click", function () {
    setPopover(state.activePopover === "ephemeral" ? null : "ephemeral");
  });

  holdersTrigger.addEventListener("click", function () {
    setPopover(state.activePopover === "holders" ? null : "holders");
  });

  usageTrigger.addEventListener("click", function () {
    setPopover(state.activePopover === "usage" ? null : "usage");
  });

  epRefreshBtn.addEventListener("click", refreshAll);
  epCloseBtn.addEventListener("click", function () { setPopover(null); });

  auClose.addEventListener("click", function () {
    state.auditOpen = false;
    renderMatrix();
    renderAuditPopup();
  });

  auPrev.addEventListener("click", function () {
    var list = filteredCalls();
    for (var i = 0; i < list.length; i++) {
      if (list[i].id === state.selectedId && i > 0) {
        openAuditRow(list[i - 1].id);
        break;
      }
    }
  });

  auNext.addEventListener("click", function () {
    var list = filteredCalls();
    for (var i = 0; i < list.length; i++) {
      if (list[i].id === state.selectedId && i < list.length - 1) {
        openAuditRow(list[i + 1].id);
        break;
      }
    }
  });

  auCancel.addEventListener("click", function () {
    if (state.selectedId) api.cancelCall(state.selectedId);
  });

  auWrapBtn.addEventListener("click", function () {
    state.wrap = !state.wrap;
    renderAuditPopup();
  });

  auCopyBtn.addEventListener("click", function () {
    if (!state.auditDetail) return;
    var text = getTabPayload(state.auditDetail, state.auditTab);
    if (text && navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).catch(function () {});
    }
    auCopyBtn.textContent = "복사됨";
    clearTimeout(state.copyTimer);
    state.copyTimer = setTimeout(function () {
      auCopyBtn.textContent = "복사";
    }, 1200);
  });

  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape") {
      if (state.auditOpen) {
        state.auditOpen = false;
        renderMatrix();
        renderAuditPopup();
      } else if (state.activePopover) {
        setPopover(null);
      }
    }
  });

  // Live SSE event stream subscription (preserves active tab & scroll position)
  api.subscribe(function (ev) {
    state.snapshot = ev.snapshot;
    renderTrigger();

    if (state.activePopover === "ephemeral") {
      var wrapEl = doc.querySelector(".ep-table-wrap");
      var prevTblScroll = wrapEl ? wrapEl.scrollTop : 0;
      renderMatrix();
      if (wrapEl) wrapEl.scrollTop = prevTblScroll;
    }

    if (state.auditOpen && state.selectedId && (ev.call_id === state.selectedId || ev.kind === "tick")) {
      api.getCall(state.selectedId).then(function (rec) {
        if (state.selectedId !== rec.id || !state.auditOpen) return;
        var prevScroll = auPanel.scrollTop;
        state.auditDetail = rec;
        state.auditError = null;
        renderAuditPopup();
        auPanel.scrollTop = prevScroll;
      }).catch(function (err) {
        if (!state.auditOpen) return;
        state.auditDetail = null;
        state.auditError = (err && err.message) || "링 버퍼에서 퇴출됨";
        renderAuditPopup();
      });
    }
  });

  if (window.ResizeObserver) {
    new ResizeObserver(function () {
      applyToolbarState();
      placeMatrixPopover();
      renderAuditPopup();
    }).observe(simViewport);
  }

  // Boot
  applyToolbarState();
  refreshAll().then(function () {
    setPopover("ephemeral");
    renderAuditPopup();
  });
})(document);
