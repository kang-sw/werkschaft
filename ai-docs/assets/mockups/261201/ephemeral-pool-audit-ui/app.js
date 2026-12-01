(function (doc) {
  "use strict";

  var api = window.MockEphemeralAPI;
  if (!api) return;

  var state = {
    triggerOption: "option-b", // "option-a" | "option-b"
    theme: "dark",             // "dark" | "light"
    viewport: "desktop",       // "desktop" | "medium" | "compact"
    activePopover: "ephemeral",// null | "ephemeral" | "holders" | "usage"
    paused: false,
    filter: "all",             // "all" | "active" | "issues" | "rotation"
    selectedId: "ep_01jf9a7c2m",
    activeTab: "output",       // "system" | "prompt" | "output" | "error"
    wrap: true,
    snapshot: null,
    detail: null,
    detailError: null,
    copyTimer: 0
  };

  // DOM refs
  var simViewport = doc.getElementById("sim-viewport");
  var shellBottom = doc.getElementById("shell-bottom");
  var talert = doc.getElementById("talert");
  var epWrap = doc.getElementById("ep-trigger-wrap");
  var epStripBar = doc.getElementById("ep-strip-bar");
  var epTrigger = doc.getElementById("ephemeral-trigger");
  var holdersTrigger = doc.getElementById("holders-trigger");
  var usageTrigger = doc.getElementById("usage-trigger");

  var epPop = doc.getElementById("ep-pop");
  var epDetailPop = doc.getElementById("ep-detail-pop");
  var holdersPop = doc.getElementById("holders-pop");
  var usagePop = doc.getElementById("usage-pop");

  var epSumEl = doc.getElementById("ep-sum");
  var epLiveBadge = doc.getElementById("ep-live-badge");
  var epLiveLbl = doc.getElementById("ep-live-lbl");
  var epPauseBtn = doc.getElementById("ep-pause-btn");
  var epRefreshBtn = doc.getElementById("ep-refresh-btn");
  var epCloseBtn = doc.getElementById("ep-close-btn");
  var epFiltersEl = doc.getElementById("ep-filters");
  var epCapMetaEl = doc.getElementById("ep-cap-meta");
  var epListEl = doc.getElementById("ep-list");
  var epDrillHost = doc.getElementById("ep-drill-host");
  var epCrumbLbl = doc.getElementById("ep-crumb-lbl");
  var epBackBtn = doc.getElementById("ep-back-btn");

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function fmtMs(ms) {
    if (typeof ms !== "number" || !isFinite(ms) || ms < 0) return "—";
    if (ms < 1000) return Math.round(ms) + "ms";
    return (ms / 1000).toFixed(ms < 10000 ? 2 : 1) + "s";
  }

  function fmtBytes(n) {
    if (typeof n !== "number" || !isFinite(n) || n < 0) return "0 B";
    if (n < 1024) return Math.round(n) + " B";
    if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
    return (n / 1048576).toFixed(1) + " MB";
  }

  function fmtAge(ts) {
    if (!ts) return "—";
    var diff = Math.max(0, Date.now() - ts);
    if (diff < 5000) return "방금";
    var s = Math.floor(diff / 1000);
    if (s < 60) return s + "초 전";
    var m = Math.floor(s / 60);
    if (m < 60) return m + "분 전";
    return Math.floor(m / 60) + "시간 전";
  }

  function fmtClock(ts) {
    if (!ts) return "—";
    var d = new Date(ts);
    return [d.getHours(), d.getMinutes(), d.getSeconds()]
      .map(function (v) { return v < 10 ? "0" + v : String(v); })
      .join(":");
  }

  function statusLabel(st) {
    switch (st) {
      case "queued": return "대기";
      case "starting": return "시작중";
      case "running": return "실행중";
      case "succeeded": return "완료";
      case "failed": return "실패";
      case "timed_out": return "시간초과";
      case "cancelled": return "취소됨";
      default: return st || "알 수 없음";
    }
  }

  function shortFamily(family) {
    switch (family) {
      case "supervisor-stage1": return "sup1";
      case "supervisor-stage2": return "sup2";
      case "tier-router": return "tier";
      case "companion-director": return "comp";
      case "compaction-summary": return "cmpct";
      default: return (family || "call").slice(0, 6);
    }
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

    epWrap.setAttribute("data-option", state.triggerOption);
    epStripBar.hidden = state.triggerOption !== "option-b";

    // Sync toolbar buttons
    var btns = doc.querySelectorAll("[data-ctrl]");
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      var k = b.getAttribute("data-ctrl");
      var v = b.getAttribute("data-val");
      var on = (k === "option" && state.triggerOption === v) ||
               (k === "theme" && state.theme === v) ||
               (k === "vp" && state.viewport === v);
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
    var running = snap.active || 0;
    var queued = snap.queued || 0;
    var issues = 0;
    var hasFail = false;
    var hasWarn = false;
    for (var i = 0; i < calls.length; i++) {
      if (calls[i].status === "failed") { issues++; hasFail = true; }
      else if (calls[i].status === "timed_out") { issues++; hasWarn = true; }
    }

    var trigState = (running + queued) > 0 ? "active" : hasFail ? "fail" : hasWarn ? "warn" : "idle";
    epTrigger.setAttribute("data-state", trigState);

    var countText = (running + queued) > 0
      ? (running + queued) + "/" + calls.length
      : String(calls.length);
    var countEl = epTrigger.querySelector(".ep-count");
    if (countEl) countEl.textContent = countText;

    var tipParts = ["임시 에이전트 풀 (RAM 링 버퍼 " + calls.length + "/" + snap.capacity + ")"];
    if (running) tipParts.push("실행중 " + running);
    if (queued) tipParts.push("대기 " + queued);
    if (issues) tipParts.push("오류/시간초과 " + issues);
    var tip = tipParts.join(" · ");
    epTrigger.title = tip;
    epTrigger.setAttribute("aria-label", tip);

    // Option B recent-6 strip
    var recent = calls.slice(0, 6);
    var html = "";
    for (var r = 0; r < recent.length; r++) {
      var c = recent[r];
      var isCur = state.activePopover === "ephemeral" && state.selectedId === c.id;
      var cTip = c.attribution.caller_family + " · " + statusLabel(c.status) + " (" + c.runtime.harness + " / " + c.runtime.model + ")";
      html += '<button type="button" class="ep-strip-chip" data-strip-id="' + esc(c.id) + '" aria-current="' + (isCur ? "true" : "false") + '" title="' + esc(cTip) + '">' +
        '<span class="ep-sdot st-' + esc(c.status) + '"></span>' +
        '<span class="ep-strip-tag">' + esc(shortFamily(c.attribution.caller_family)) + "</span>" +
        "</button>";
    }
    epStripBar.innerHTML = html;
    fitBottomBar();
  }

  function renderPopoverChrome() {
    var snap = state.snapshot;
    if (!snap) return;

    var calls = snap.calls || [];
    var active = snap.active || 0;
    var queued = snap.queued || 0;
    var failCount = 0;
    var warnCount = 0;
    for (var i = 0; i < calls.length; i++) {
      if (calls[i].status === "failed") failCount++;
      if (calls[i].status === "timed_out") warnCount++;
    }

    if (active > 0 || queued > 0) {
      epSumEl.textContent = "실행 " + active + (queued ? " · 대기 " + queued : "");
      epSumEl.setAttribute("data-tone", "active");
    } else if (failCount > 0) {
      epSumEl.textContent = "실패 " + failCount + "건";
      epSumEl.setAttribute("data-tone", "fail");
    } else if (warnCount > 0) {
      epSumEl.textContent = "시간초과 " + warnCount + "건";
      epSumEl.setAttribute("data-tone", "warn");
    } else {
      epSumEl.textContent = "정상";
      epSumEl.setAttribute("data-tone", "ok");
    }

    epLiveBadge.setAttribute("data-paused", state.paused ? "true" : "false");
    epLiveLbl.textContent = state.paused ? "일시정지" : "실시간";
    epPauseBtn.setAttribute("aria-pressed", state.paused ? "true" : "false");
    epPauseBtn.title = state.paused ? "실시간 수신 재개" : "실시간 수신 일시정지";

    epCapMetaEl.innerHTML = "링 <b>" + calls.length + "/" + snap.capacity + "</b> · 퇴출 <b>" + snap.evicted_count + "</b>";

    // Filter chips
    var counts = { all: calls.length, active: 0, issues: 0, rotation: 0 };
    for (var j = 0; j < calls.length; j++) {
      var x = calls[j];
      if (x.status === "running" || x.status === "starting" || x.status === "queued") counts.active++;
      if (x.status === "failed" || x.status === "timed_out" || x.status === "cancelled") counts.issues++;
      if (x.attribution.context_mode === "BoundedRotation") counts.rotation++;
    }
    var defs = [
      ["all", "전체", counts.all, false],
      ["active", "실행/대기", counts.active, false],
      ["issues", "오류/중단", counts.issues, counts.issues > 0],
      ["rotation", "BoundedRotation", counts.rotation, false]
    ];
    epFiltersEl.innerHTML = defs.map(function (d) {
      return '<button type="button" class="ep-fchip' + (d[3] ? " has-err" : "") + '" data-filter="' + d[0] + '" aria-pressed="' + (state.filter === d[0] ? "true" : "false") + '">' +
        esc(d[1]) + " " + d[2] + "</button>";
    }).join("");
  }

  function filteredCalls() {
    var calls = (state.snapshot && state.snapshot.calls) || [];
    if (state.filter === "all") return calls;
    return calls.filter(function (c) {
      if (state.filter === "active") return c.status === "running" || c.status === "starting" || c.status === "queued";
      if (state.filter === "issues") return c.status === "failed" || c.status === "timed_out" || c.status === "cancelled";
      if (state.filter === "rotation") return c.attribution.context_mode === "BoundedRotation";
      return true;
    });
  }

  function renderList() {
    renderPopoverChrome();
    var list = filteredCalls();
    if (!list.length) {
      epListEl.innerHTML = '<div class="ep-empty">선택한 필터에 해당하는 링 버퍼 호출이 없습니다.</div>';
      return;
    }

    var html = "";
    for (var i = 0; i < list.length; i++) {
      var c = list[i];
      var sel = state.selectedId === c.id;
      var attr = c.attribution;
      var rt = c.runtime;
      var lc = c.lifecycle;

      var modeBadge = attr.context_mode === "BoundedRotation"
        ? '<span class="ep-mode-pill is-rot">BoundedRotation · turn ' + attr.rotation_turn + "/" + attr.rotation_limit + "</span>"
        : '<span class="ep-mode-pill">PureOneShot</span>';

      var flags = "";
      if (c.flags.has_raw_rejected) flags += '<span class="ep-flag schema-err">raw rejected</span>';
      if (c.flags.redacted) flags += '<span class="ep-flag redacted">[REDACTED]</span>';
      if (c.flags.truncated) flags += '<span class="ep-flag truncated">truncated</span>';
      if (c.usage === null && (c.status === "succeeded" || c.status === "timed_out" || c.status === "cancelled")) {
        flags += '<span class="ep-flag na-usage">usage: N/A</span>';
      }

      var timingStr = c.status === "queued"
        ? "대기 " + fmtMs(lc.queued_ms)
        : (lc.exec_ms != null ? fmtMs(lc.exec_ms) : "—");

      html += '<button type="button" class="ep-row' + (sel ? " is-sel" : "") + '" data-call-id="' + esc(c.id) + '">' +
        '<span class="ep-row-dot ep-sdot st-' + esc(c.status) + '"></span>' +
        '<span class="ep-row-main">' +
          '<span class="ep-row-l1">' +
            '<span class="ep-family">' + esc(attr.caller_family) + "</span>" +
            modeBadge +
          "</span>" +
          '<span class="ep-row-l2">' +
            '<span class="ep-purpose">' + esc(attr.purpose) + "</span>" +
            "<span>·</span>" +
            '<span class="ep-runtime">' + esc(rt.harness + " · " + rt.model + " · " + rt.effort) + "</span>" +
          "</span>" +
          (flags ? '<span class="ep-flags">' + flags + "</span>" : "") +
        "</span>" +
        '<span class="ep-row-right">' +
          '<span class="ep-status-pill st-' + esc(c.status) + '">' + esc(statusLabel(c.status)) + "</span>" +
          '<span class="ep-timing">' + esc(timingStr) + "</span>" +
          '<span class="ep-age">' + esc(fmtAge(lc.created_at)) + "</span>" +
        "</span>" +
      "</button>";
    }
    epListEl.innerHTML = html;
  }

  function renderCodeBody(text, field, detail) {
    var src = String(text || "");
    if (!src) {
      return '<div class="ep-empty-tab">기록된 내용이 없습니다.</div>';
    }
    var trunc = detail.stored_trunc && detail.stored_trunc[field];
    var reds = (detail.redactions || []).filter(function (r) { return r.field === field; });
    var lines = src.split("\n");
    var gapAfter = trunc ? 3 : -1; // place seam between head excerpt and tail excerpt in mock

    var html = '<div class="au-code' + (state.wrap ? " au-wrap" : "") + '">';
    for (var i = 0; i < lines.length; i++) {
      var ln = lines[i];
      var lineHtml = esc(ln);
      if (reds.length && lineHtml.indexOf("***") !== -1) {
        var r = reds[0];
        var chip = '<span class="au-red" title="마스킹 규칙: ' + esc(r.rule) + ' (' + r.length + 'B)">🔒 ' + esc(r.rule) + " · " + r.length + "B</span>";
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
    if (!detail) return { text: "", field: tab };
    if (tab === "system") return { text: detail.system_prompt, field: "system_prompt" };
    if (tab === "prompt") return { text: detail.prompt, field: "prompt" };
    if (tab === "output") {
      if (detail.flags.has_raw_rejected && detail.raw_rejected_output) {
        return { text: detail.raw_rejected_output, field: "raw_rejected_output" };
      }
      return { text: detail.output, field: "output" };
    }
    if (tab === "error") {
      if (!detail.error) return { text: "", field: "error" };
      var errTxt = "[" + detail.error.code + "]\n" + detail.error.message;
      if (detail.error.async_cleanup) errTxt += "\n\nasync_cleanup: " + detail.error.async_cleanup;
      return { text: errTxt, field: "error" };
    }
    return { text: "", field: tab };
  }

  function buildInspectorHTML(detail) {
    var attr = detail.attribution;
    var rt = detail.runtime;
    var lc = detail.lifecycle;
    var u = detail.usage;

    var modeText = attr.context_mode === "BoundedRotation"
      ? "BoundedRotation (turn " + attr.rotation_turn + "/" + attr.rotation_limit + " · 컨텍스트 유지)"
      : "PureOneShot (무상태 단일 실행)";

    var usageText = u
      ? "in " + u.input_tokens.toLocaleString() + " · out " + u.output_tokens.toLocaleString() +
        (u.cached_tokens ? " (cached " + u.cached_tokens.toLocaleString() + ")" : "") +
        " · total " + u.total_tokens.toLocaleString()
      : "N/A (미제공 또는 완료 전)";

    var timingText = "queue " + fmtMs(lc.queued_ms) + " · exec " + (lc.exec_ms != null ? fmtMs(lc.exec_ms) : "—");
    var isLive = detail.status === "running" || detail.status === "starting" || detail.status === "queued";

    var banners = "";
    if (detail.status === "failed" && detail.flags.has_raw_rejected) {
      banners += '<div class="ep-alert-banner is-fail"><span><strong>스키마 검증 실패:</strong> 거부된 원시 응답(Raw Rejected Output)이 아래 Output 탭에 그대로 보존되었습니다.</span></div>';
    } else if (detail.status === "timed_out" && detail.error && detail.error.async_cleanup) {
      banners += '<div class="ep-alert-banner is-warn"><span><strong>60초 상한 시간초과:</strong> ' + esc(detail.error.async_cleanup) + "</span></div>";
    }

    var outTabLabel = detail.flags.has_raw_rejected ? "Output (Raw Rejected)" : "Output";
    var payload = getTabPayload(detail, state.activeTab);
    var byteLen = payload.text ? new Blob([payload.text]).size : 0;

    var tabs = [
      ["system", "System Prompt", ""],
      ["prompt", "Prompt", detail.flags.truncated ? '<span class="ep-tab-badge is-warn">trunc</span>' : (detail.flags.redacted ? '<span class="ep-tab-badge is-warn">redacted</span>' : "")],
      ["output", outTabLabel, detail.flags.has_raw_rejected ? '<span class="ep-tab-badge is-err">rejected</span>' : ""],
      ["error", "Error", detail.error ? '<span class="ep-tab-badge is-err">1</span>' : ""]
    ];

    var tabsHtml = tabs.map(function (t) {
      return '<button type="button" class="ep-tab" role="tab" data-insp-tab="' + t[0] + '" aria-selected="' + (state.activeTab === t[0] ? "true" : "false") + '">' +
        esc(t[1]) + t[2] + "</button>";
    }).join("");

    return (
      '<div class="ep-insp-hd">' +
        '<span class="ep-sdot st-' + esc(detail.status) + '"></span>' +
        '<span class="ep-insp-title">' + esc(attr.caller_family) + "</span>" +
        '<span class="ep-status-pill st-' + esc(detail.status) + '">' + esc(statusLabel(detail.status)) + "</span>" +
        '<span class="ep-insp-id">#' + detail.seq + " · " + esc(detail.id) + "</span>" +
        '<span class="ep-sp"></span>' +
        (isLive ? '<button type="button" class="ep-tbtn" data-insp-cancel="' + esc(detail.id) + '" style="color:var(--wb-fail)">중단</button>' : "") +
        (!isNarrowMode() ? '<button type="button" class="ep-ibtn" data-insp-close title="상세 닫기" aria-label="상세 닫기"><svg class="i" viewBox="0 0 16 16"><path d="M4 4l8 8M12 4l-8 8"/></svg></button>' : "") +
      "</div>" +
      '<div class="ep-insp-scroll">' +
        '<div class="ep-meta-grid">' +
          '<div class="ep-kv"><span class="ep-k">Attribution · 역할 및 소유</span><span class="ep-v">' + esc(attr.purpose) + '</span><span class="ep-v-sub">세션 ' + esc(attr.owning_session) + " · " + esc(modeText) + "</span></div>" +
          '<div class="ep-kv"><span class="ep-k">Runtime · 실행 환경</span><span class="ep-v">' + esc(rt.harness + " · " + rt.model + " · " + rt.effort) + '</span><span class="ep-v-sub">단일 후크 EphemeralPool.Execute</span></div>' +
          '<div class="ep-kv"><span class="ep-k">Lifecycle · 지연/실행 시간</span><span class="ep-v">' + esc(timingText) + '</span><span class="ep-v-sub">생성 ' + esc(fmtClock(lc.created_at)) + (lc.ended_at ? " → 종료 " + esc(fmtClock(lc.ended_at)) : " · 진행중") + "</span></div>" +
          '<div class="ep-kv"><span class="ep-k">Token Usage · 토큰 사용량</span><span class="ep-v">' + esc(usageText) + '</span><span class="ep-v-sub">' + (detail.flags.redacted ? "[REDACTED] 시크릿 마스킹 적용" : "RAM 링 버퍼 보존") + "</span></div>" +
        "</div>" +
        banners +
        '<nav class="ep-tabs" role="tablist">' + tabsHtml + "</nav>" +
        '<div class="ep-tbar">' +
          '<span class="ep-tbar-info">' + (payload.text ? esc(fmtBytes(byteLen)) + " · " + payload.text.split("\n").length + " lines" : "비어 있음") + "</span>" +
          '<span class="ep-tbar-sp"></span>' +
          '<button type="button" class="ep-tbtn" data-insp-wrap aria-pressed="' + (state.wrap ? "true" : "false") + '">줄 바꿈</button>' +
          '<button type="button" class="ep-tbtn" data-insp-copy' + (!payload.text ? " disabled" : "") + ">복사</button>" +
        "</div>" +
        '<div class="ep-tabpanel">' + renderCodeBody(payload.text, payload.field, detail) + "</div>" +
      "</div>"
    );
  }

  function renderInspector() {
    var narrow = isNarrowMode();
    var hasSel = !!state.selectedId;

    if (state.activePopover !== "ephemeral" || !hasSel) {
      epPop.classList.remove("is-drilldown");
      epDetailPop.hidden = true;
      placePopovers();
      return;
    }

    var content = "";
    if (state.detailError) {
      content = '<div class="ep-empty-tab">' + esc(state.detailError) + "</div>";
    } else if (!state.detail) {
      content = '<div class="ep-empty-tab">상세 정보를 불러오는 중...</div>';
    } else {
      content = buildInspectorHTML(state.detail);
    }

    if (narrow) {
      epDetailPop.hidden = true;
      epPop.classList.add("is-drilldown");
      epCrumbLbl.textContent = state.detail
        ? state.detail.attribution.caller_family + " · #" + state.detail.seq
        : state.selectedId;
      epDrillHost.innerHTML = content;
    } else {
      epPop.classList.remove("is-drilldown");
      epDetailPop.innerHTML = content;
      epDetailPop.hidden = false;
    }
    placePopovers();
  }

  function placePopovers() {
    var vpRect = simViewport.getBoundingClientRect();
    var barRect = shellBottom.getBoundingClientRect();
    var vw = vpRect.width;
    var vh = vpRect.height;
    var margin = 8;
    var bottomAnchor = barRect.top - vpRect.top - 4;

    function placeAboveTrigger(popEl, trigEl) {
      if (!popEl || popEl.hidden || !trigEl) return;
      var a = trigEl.getBoundingClientRect();
      var maxH = Math.max(160, Math.min(560, vh - 56, Math.floor(bottomAnchor - margin)));
      popEl.style.maxHeight = maxH + "px";
      var w = popEl.offsetWidth;
      var h = Math.min(popEl.offsetHeight, maxH);
      var trigRight = a.right - vpRect.left;
      var left = Math.round(Math.max(margin, Math.min(trigRight - w, vw - w - margin)));
      var top = Math.round(Math.max(margin, bottomAnchor - h));
      popEl.style.left = left + "px";
      popEl.style.top = top + "px";
      return { left: left, top: top, width: w, height: h };
    }

    if (state.activePopover === "ephemeral") {
      var mainBox = placeAboveTrigger(epPop, epTrigger);
      if (!epDetailPop.hidden && mainBox) {
        var dMaxH = Math.max(220, Math.min(600, vh - 56, Math.floor(bottomAnchor - margin)));
        epDetailPop.style.maxHeight = dMaxH + "px";
        var dw = Math.min(530, mainBox.left - margin * 2);
        epDetailPop.style.width = Math.max(360, dw) + "px";
        var actualDw = epDetailPop.offsetWidth;
        var dh = Math.min(epDetailPop.offsetHeight, dMaxH);
        var dLeft = Math.max(margin, mainBox.left - 8 - actualDw);
        var dTop = Math.round(Math.max(margin, bottomAnchor - dh));
        epDetailPop.style.left = dLeft + "px";
        epDetailPop.style.top = dTop + "px";
      }
    } else if (state.activePopover === "holders") {
      placeAboveTrigger(holdersPop, holdersTrigger);
    } else if (state.activePopover === "usage") {
      placeAboveTrigger(usagePop, usageTrigger);
    }
  }

  function setPopover(kind) {
    state.activePopover = kind;
    epTrigger.setAttribute("aria-expanded", kind === "ephemeral" ? "true" : "false");
    holdersTrigger.setAttribute("aria-expanded", kind === "holders" ? "true" : "false");
    usageTrigger.setAttribute("aria-expanded", kind === "usage" ? "true" : "false");

    epPop.hidden = kind !== "ephemeral";
    holdersPop.hidden = kind !== "holders";
    usagePop.hidden = kind !== "usage";
    if (kind !== "ephemeral") epDetailPop.hidden = true;

    renderTrigger();
    if (kind === "ephemeral") {
      renderList();
      if (state.selectedId) loadDetail(state.selectedId, false);
      else renderInspector();
    } else {
      placePopovers();
    }
  }

  function pickDefaultTab(detail) {
    if (!detail) return "prompt";
    if (detail.status === "failed") return detail.flags.has_raw_rejected ? "output" : "error";
    if (detail.status === "timed_out" || detail.status === "cancelled") return "error";
    if (detail.output) return "output";
    return "prompt";
  }

  function loadDetail(id, autoTab) {
    if (!id) {
      state.detail = null;
      state.detailError = null;
      renderInspector();
      return;
    }
    api.getCall(id).then(function (rec) {
      if (state.selectedId !== id) return;
      state.detail = rec;
      state.detailError = null;
      if (autoTab) state.activeTab = pickDefaultTab(rec);
      renderInspector();
    }).catch(function (err) {
      if (state.selectedId !== id) return;
      state.detail = null;
      state.detailError = (err && err.message) || "항목을 찾을 수 없습니다 (링 버퍼에서 퇴출됨).";
      renderInspector();
    });
  }

  function selectCall(id, openPopover) {
    state.selectedId = id;
    if (openPopover && state.activePopover !== "ephemeral") {
      state.activePopover = "ephemeral";
      epPop.hidden = false;
      holdersPop.hidden = true;
      usagePop.hidden = true;
      epTrigger.setAttribute("aria-expanded", "true");
      holdersTrigger.setAttribute("aria-expanded", "false");
      usageTrigger.setAttribute("aria-expanded", "false");
    }
    renderTrigger();
    renderList();
    loadDetail(id, true);
  }

  function refreshCalls() {
    return api.listCalls().then(function (snap) {
      state.snapshot = snap;
      if (state.selectedId) {
        var stillPresent = snap.calls.some(function (c) { return c.id === state.selectedId; });
        if (!stillPresent) state.selectedId = null;
      }
      renderTrigger();
      if (state.activePopover === "ephemeral") {
        renderList();
        if (state.selectedId) loadDetail(state.selectedId, false);
        else renderInspector();
      }
    });
  }

  // Event listeners
  doc.addEventListener("click", function (e) {
    var ctrlBtn = e.target.closest && e.target.closest("[data-ctrl]");
    if (ctrlBtn) {
      var k = ctrlBtn.getAttribute("data-ctrl");
      var v = ctrlBtn.getAttribute("data-val");
      if (k === "option") state.triggerOption = v;
      else if (k === "theme") state.theme = v;
      else if (k === "vp") {
        state.viewport = v;
        if (v !== "desktop" && state.activePopover === "ephemeral" && state.selectedId) {
          // On narrow switches, stay coherent
        }
      }
      applyToolbarState();
      renderTrigger();
      if (state.activePopover === "ephemeral") renderInspector();
      else placePopovers();
      return;
    }

    var simBtn = e.target.closest && e.target.closest("[data-sim]");
    if (simBtn) {
      var simKind = simBtn.getAttribute("data-sim");
      var newId = api.simulate(simKind);
      // Automatically focus the newly created call if popover is open
      if (state.activePopover === "ephemeral") {
        selectCall(newId, false);
      }
      return;
    }

    var stripBtn = e.target.closest && e.target.closest("[data-strip-id]");
    if (stripBtn) {
      selectCall(stripBtn.getAttribute("data-strip-id"), true);
      return;
    }

    var fBtn = e.target.closest && e.target.closest("[data-filter]");
    if (fBtn) {
      state.filter = fBtn.getAttribute("data-filter");
      renderList();
      placePopovers();
      return;
    }

    var rowBtn = e.target.closest && e.target.closest("[data-call-id]");
    if (rowBtn) {
      selectCall(rowBtn.getAttribute("data-call-id"), false);
      return;
    }

    var tabBtn = e.target.closest && e.target.closest("[data-insp-tab]");
    if (tabBtn) {
      state.activeTab = tabBtn.getAttribute("data-insp-tab");
      renderInspector();
      return;
    }

    if (e.target.closest && e.target.closest("[data-insp-wrap]")) {
      state.wrap = !state.wrap;
      renderInspector();
      return;
    }

    var copyBtn = e.target.closest && e.target.closest("[data-insp-copy]");
    if (copyBtn && state.detail) {
      var payload = getTabPayload(state.detail, state.activeTab);
      if (payload.text && navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(payload.text).catch(function () {});
      }
      copyBtn.textContent = "복사됨";
      clearTimeout(state.copyTimer);
      state.copyTimer = setTimeout(function () {
        if (copyBtn) copyBtn.textContent = "복사";
      }, 1200);
      return;
    }

    var cancelBtn = e.target.closest && e.target.closest("[data-insp-cancel]");
    if (cancelBtn) {
      api.cancelCall(cancelBtn.getAttribute("data-insp-cancel"));
      return;
    }

    if (e.target.closest && e.target.closest("[data-insp-close]")) {
      state.selectedId = null;
      renderTrigger();
      renderList();
      renderInspector();
      return;
    }

    // Outside click inside simulated viewport closes open popovers
    if (state.activePopover && simViewport.contains(e.target)) {
      var insidePop = e.target.closest(".rpop") || e.target.closest("#ephemeral-trigger") ||
        e.target.closest("#holders-trigger") || e.target.closest("#usage-trigger");
      if (!insidePop) setPopover(null);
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

  epCloseBtn.addEventListener("click", function () {
    setPopover(null);
  });

  epPauseBtn.addEventListener("click", function () {
    state.paused = !state.paused;
    renderPopoverChrome();
    if (!state.paused) refreshCalls();
  });

  epRefreshBtn.addEventListener("click", function () {
    refreshCalls();
  });

  epBackBtn.addEventListener("click", function () {
    state.selectedId = null;
    renderTrigger();
    renderList();
    renderInspector();
  });

  doc.querySelectorAll("[data-close-sib]").forEach(function (btn) {
    btn.addEventListener("click", function () { setPopover(null); });
  });

  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && state.activePopover) {
      if (state.activePopover === "ephemeral" && state.selectedId) {
        state.selectedId = null;
        renderTrigger();
        renderList();
        renderInspector();
      } else {
        setPopover(null);
      }
    }
  });

  // Subscribe to simulated /rail/events "ephemeral-calls" updates
  api.subscribe(function (ev) {
    if (state.paused && ev.kind !== "tick") return;
    if (state.paused) return;
    state.snapshot = ev.snapshot;
    renderTrigger();
    if (state.activePopover === "ephemeral") {
      renderList();
      if (state.selectedId && (ev.call_id === state.selectedId || ev.kind === "tick")) {
        // Refresh selected detail smoothly without clobbering scroll/tab
        api.getCall(state.selectedId).then(function (rec) {
          if (state.selectedId !== rec.id) return;
          var panel = doc.querySelector(".ep-tabpanel");
          var prevScroll = panel ? panel.scrollTop : 0;
          state.detail = rec;
          renderInspector();
          var nextPanel = doc.querySelector(".ep-tabpanel");
          if (nextPanel) nextPanel.scrollTop = prevScroll;
        }).catch(function () {});
      }
    }
  });

  if (window.ResizeObserver) {
    new ResizeObserver(function () {
      applyToolbarState();
      if (state.activePopover === "ephemeral") renderInspector();
      else placePopovers();
    }).observe(simViewport);
  }

  // Boot
  applyToolbarState();
  refreshCalls().then(function () {
    setPopover("ephemeral");
  });
})(document);
