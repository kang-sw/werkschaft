/* wb-log-compaction mockup v2 — pure static fixture, no network. */
(function () {
  "use strict";

  var KEEP_LATEST = 3; // latest N wb:log entries stay expanded

  /* ---------- fixture ---------- */
  var T = [
    { k: "owner", t: "16:02", x: "아바타 설정과 풍경 설정을 분리해서 각각 독립 라이프사이클로 가자. 매니페스트·스토어·렌더러까지." },
    { k: "panel", t: "16:04" },
    { k: "reply", t: "16:21", qt: "16:19",
      about: "외관·풍경 분리가 정적 목업인지 실구현인지 확인",
      q: "외관·풍경 분리가 지금 정적 목업이야, 실구현이야?",
      body: "<ul><li><b>실구현</b>입니다. <code>avatar-settings</code>와 <code>scene-settings</code>가 별도 매니페스트·스토어로 갈라졌습니다 (2930)</li>"
          + "<li>렌더러는 두 설정을 각각 구독하며, 풍경이 바뀌어도 아바타 리깅 상태는 건드리지 않습니다</li>"
          + "<li>정적 목업(<code>companion-3d-scene-*</code>)은 참고용으로만 남겼습니다</li></ul>",
      refs: [["design-analysis", "v2"]] },
    { k: "sys", t: "16:23", ev: ["워커 에이전트 대기 해제", "락 갱신 · wsdashboard"] },
    { k: "log", t: "16:26", e: "🔧", x: "(2930)=ok 확인 — 분리 계약 반영, 워커에 매니페스트 스키마 전달" },
    { k: "sys", t: "16:28", ev: ["워크트리 상태 점검", "빌드 슬롯 획득 · w5090", "스트림 리스너 재연결"] },
    { k: "log", t: "16:34", e: "🔍", x: "메인 리드 확인 완료 — 렌더러 경계(아바타/풍경 구독) 점검 통과" },
    { k: "sys", t: "16:36", ev: ["ETA 타이머 갱신"] },
    { k: "log", t: "16:43", e: "⚠️", x: "6차 데몬 리로드 겹침 → 워커 재깨움" },
    { k: "sys", t: "16:45", ev: ["데몬 하트비트 지연 3s", "워커 에이전트 재기동"] },
    { k: "log", t: "16:52", e: "🔍", x: "[ETA +15분 연장 → 45분]" },
    { k: "sys", t: "16:55", ev: ["락 갱신 · wswhiteboard"] },
    { k: "log", t: "17:03", e: "🧪", x: "워커 중간 보고 수신 — 풍경 스토어 단위 테스트 11건 통과" },
    { k: "sys", t: "17:06", ev: ["테스트 슬롯 획득", "빌드 슬롯 반환 · w5090", "워크트리 상태 점검"] },
    { k: "log", t: "17:14", e: "🔍", x: "[ETA 연장 → 75분]" },
    { k: "sys", t: "17:17", ev: ["스트림 리스너 재연결", "ETA 타이머 갱신"] },
    { k: "log", t: "17:28", e: "🧪", x: "최종 진행 확인 — 회귀 14건 통과, 남은 항목은 리뷰 대기뿐" },
    { k: "sys", t: "17:31", ev: ["테스트 슬롯 반환"] },
    { k: "reply", t: "17:36", qt: "17:34",
      about: "독립 풍경 라이프사이클 테스트 보강 여부",
      q: "독립 풍경 라이프사이클 테스트는 보강했어?",
      body: "<p>네, 아바타 교체 중에도 풍경 인스턴스가 유지되는 케이스를 <code>scene_lifecycle_test</code>에 추가했습니다.</p>"
          + "<p>케이스 표와 근거는 아래 패널 참고.</p>",
      refs: [["state", "v2"]] },
    { k: "log", t: "17:43", e: "✅", x: "최종 검증 완료 및 code-review-lite:medium 착수" },
    { k: "sys", t: "17:50", ev: ["리뷰어 에이전트 기동"] },
    { k: "log", t: "17:58", e: "🔧", x: "Important 1건 회귀 테스트 추가·델타 리뷰 착수" },
    { k: "reply", t: "18:05",
      body: "<p>Important 1건은 풍경 해제 시 구독 누수였고, 회귀 테스트로 고정했습니다. 델타 리뷰만 남았습니다.</p>",
      refs: [["state", "v2"]] },
    { k: "log", t: "18:12", e: "✅", x: "델타 code-review-lite CLEAN · develop 병합 완료" }
  ];

  /* samples for the reply-block comparison (same three cases in every variant) */
  var SAMPLES = [
    { label: "① 짧은 about 1줄", t: "17:36", about: "독립 풍경 라이프사이클 테스트 보강 여부",
      body: "<p>네, 아바타 교체 중에도 풍경 인스턴스가 유지되는 케이스를 <code>scene_lifecycle_test</code>에 추가했습니다.</p><p>케이스 표와 근거는 패널 참고.</p>",
      refs: [["state", "v2"]] },
    { label: "② 긴 about 2줄 + 여러 문장·불릿 답변", t: "16:21",
      about: "외관·풍경 분리가 정적 목업인지 실구현인지, 그리고 아바타를 바꿀 때 풍경이 같이 초기화되는지도 함께 확인",
      body: "<p>둘 다 <b>실구현</b>이고, 아바타를 바꿔도 풍경은 초기화되지 않습니다.</p><ul><li><code>avatar-settings</code> · <code>scene-settings</code>가 별도 매니페스트·스토어 (2930)</li><li>렌더러가 두 설정을 각각 구독, 풍경 변경이 리깅 상태를 건드리지 않음</li><li>정적 목업은 참고용으로만 유지</li></ul>",
      refs: [["design-analysis", "v2"], ["state", "v2"]] },
    { label: "③ about 없음 · 리드의 직접 응답", t: "18:05",
      body: "<p>Important 1건은 풍경 해제 시 구독 누수였고, 회귀 테스트로 고정했습니다. 델타 리뷰만 남았습니다.</p>",
      refs: [["state", "v2"]] }
  ];
  var VARIANTS = [
    ["a", "Tonal Inset Quote Block", "카드 안쪽에 한 단계 눌린 톤 블록 · ? 아이콘 + italic about · 아래에 본문"],
    ["b", "Left Accent Bar Italic Quote", "별도 박스 없이 얇은 좌측 악센트 바 + 인라인 ? · 세로 무게 최소"],
    ["c", "Whisper Header + Soft Indent", "박스·바 없음, 타이포 위계만 · 우측 정렬 시각 · 본문은 인용 텍스트에 맞춰 들여쓰기"],
    ["d", "Tonal Bubble + Elbow Connector", "작은 톤 칩(? + italic) 아래 ㄴ자 커넥터가 답변으로 이어짐"]
  ];

  var EMOJI_ORDER = ["🔧", "🔍", "⚠️", "🧪", "✅"];
  var QI = '<svg class="qi" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="7" fill="currentColor" opacity=".18"/>'
    + '<path d="M6.1 6.4a1.95 1.95 0 1 1 3 1.65c-.75.45-1.1.85-1.1 1.55" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>'
    + '<circle cx="8" cy="11.7" r=".85" fill="currentColor"/></svg>';
  var ELBOW = '<svg class="elbow" viewBox="0 0 14 14" aria-hidden="true"><path d="M3 1v6.2a2.3 2.3 0 0 0 2.3 2.3H11M8.4 6.9l2.7 2.6-2.7 2.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>';

  /* ---------- helpers ---------- */
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var hist = $("#hist"), stream = $("#viewStream"), cmpView = $("#viewCompare"), root = document.documentElement;
  var view = "compare";

  function esc(s) { return String(s).replace(/[&<>]/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;" }[c]; }); }
  function chip(r) { return '<a class="wref" href="#" data-wref title="패널 ' + r[0] + ' ' + r[1] + '"><span class="g">▤</span>' + r[0] + " <em>" + r[1] + "</em></a>"; }
  function sysCount(g) { return g.ev.length; }

  function rowLog(it, extra) {
    extra = extra || {};
    return '<div class="row log' + (extra.cls ? " " + extra.cls : "") + '"><i class="evi lead">L</i><span class="at">' + it.t + '</span><span class="tx">'
      + it.e + " " + esc(it.x) + (extra.tag || "") + (extra.tuck || "") + "</span></div>";
  }
  function rowOwner(t, x) {
    return '<div class="row owner"><i class="evi owner">O</i><span class="at">' + t + '</span><span class="tx">' + esc(x) + "</span></div>";
  }
  function rowPanel() {
    return '<details class="entry-panel"><summary><span class="pmark">▤</span><span class="entry-recap">아바타·풍경 설정 분리 — 설계 분석</span><span class="pchev">▾</span>'
      + '<span class="pmeta"><span class="pfname">design-analysis</span><span class="pfver">v2/2</span><span class="at">16:04</span></span></summary>'
      + '<div class="doc-body"><p><b>상태</b> · 매니페스트 → 스토어 → 렌더러 3계층으로 분리, 각 계층이 독립 구독.</p>'
      + "<ul><li><code>avatar-settings</code>: 모델·리깅·표정 프리셋</li><li><code>scene-settings</code>: 풍경·조명·카메라</li><li>교체 순서: 풍경 스왑은 아바타 리깅 상태와 무관</li></ul>"
      + '<p>v2에서 <b>라이프사이클 독립</b> 항목이 추가되었습니다.</p></div></details>';
  }
  function rowReply(it) {
    return '<div class="reply' + (it.about ? "" : " noabout") + '"><i class="evi lead">L</i><span class="at">' + it.t + '</span><div class="rcard">'
      + (it.about ? '<div class="rabout">' + QI + '<span class="aq">' + esc(it.about) + '</span><span class="rt">' + it.t + "</span></div>" : "")
      + '<div class="rrow">' + (it.about ? ELBOW : "") + '<div class="rbody">' + it.body
      + (it.refs ? '<div class="refs">' + it.refs.map(chip).join("") + "</div>" : "") + "</div></div></div></div>";
  }
  function sysDetails(g) {
    var n = sysCount(g);
    return '<details class="system-run"><summary><span class="rl"><i class="evi sys"></i></span><span class="lbl">시스템 이벤트 ' + n + "개</span></summary>"
      + '<div class="sbody">' + g.ev.map(function (e) { return '<div><span class="at">' + g.t + "</span>" + esc(e) + "</div>"; }).join("") + "</div></details>";
  }

  /* ---------- Before: current timeline ---------- */
  function renderBefore() {
    var h = "";
    T.forEach(function (it) {
      if (it.k === "owner") h += rowOwner(it.t, it.x);
      else if (it.k === "panel") h += rowPanel();
      else if (it.k === "reply") { if (it.q) h += rowOwner(it.qt, it.q); }
      else if (it.k === "sys") h += sysDetails(it);
      else h += rowLog(it);
    });
    return h;
  }

  /* ---------- After: fold bar B + wb:reply ---------- */
  function planAfter() {
    var logs = T.filter(function (i) { return i.k === "log"; });
    var older = logs.slice(0, Math.max(0, logs.length - KEEP_LATEST));
    var latest = logs.slice(-KEEP_LATEST);
    var foldable = T.map(function (it) { return older.indexOf(it) >= 0; });
    T.forEach(function (it, i) { // system groups next to a foldable log join its run
      if (it.k !== "sys") return;
      var p = i - 1, n = i + 1;
      while (p >= 0 && T[p].k === "sys") p--;
      while (n < T.length && T[n].k === "sys") n++;
      foldable[i] = (p >= 0 && foldable[p]) || (n < T.length && foldable[n]);
    });
    return { foldable: foldable, latest: latest };
  }

  function summarize(run) {
    var logs = run.filter(function (i) { return i.k === "log"; });
    var nSys = run.filter(function (i) { return i.k === "sys"; }).reduce(function (a, g) { return a + sysCount(g); }, 0);
    var counts = {};
    logs.forEach(function (l) { counts[l.e] = (counts[l.e] || 0) + 1; });
    var pills = EMOJI_ORDER.filter(function (e) { return counts[e]; }).map(function (e) { return '<span class="sp">' + e + "<i>" + counts[e] + "</i></span>"; }).join("");
    return { nLogs: logs.length, nSys: nSys, span: run[0].t + "–" + run[run.length - 1].t, pills: pills, last: logs[logs.length - 1] };
  }

  var AI_SUMMARY = "매니페스트 분리 계약 확정 → 렌더러 경계 점검 통과 → 데몬 리로드 겹침 1회로 워커 재깨움 · ETA 75분까지 연장 → 회귀 14건 통과, 리뷰 대기";

  function runMarkup(run) {
    var s = summarize(run);
    var preview = s.last.e + " " + esc(s.last.x);
    var bar = '<summary class="runbar"><span class="caret"></span>'
      + '<span class="fb"><span class="l1"><span class="ttl">진행 로그 ' + s.nLogs + '건</span><span class="meta">' + s.span + '</span><span class="pills">' + s.pills + '</span><span class="meta">· 시스템 ' + s.nSys + "건</span></span>"
      + '<span class="l2"><span class="pv p1">마지막: ' + preview + '</span>'
      + '<span class="slot" title="Phase 2: LLM이 접힌 구간을 한 문장으로 요약해 이 자리에 표시">✦ 요약 자리 · Phase 2</span>'
      + '<span class="p2"><i class="aitag">✦ AI 요약</i>' + esc(AI_SUMMARY) + "</span></span></span></summary>";
    var body = '<div class="run-body"><div class="run-tools"><button type="button" data-sys-toggle>시스템 ' + s.nSys + "건 함께 보기</button></div>";
    run.forEach(function (it, i) {
      if (it.k === "log") {
        var nx = run[i + 1];
        var tuck = nx && nx.k === "sys" ? '<span class="tuck" title="' + esc(nx.ev.join(" · ")) + '">+시스템 ' + sysCount(nx) + "</span>" : "";
        body += rowLog(it, { tuck: tuck });
      } else {
        body += '<div class="row sysline"><i class="evi sys"></i><span class="at">' + it.t + '</span><span class="tx">시스템 ' + sysCount(it) + "건 · " + esc(it.ev.join(" · ")) + "</span></div>";
      }
    });
    return '<details class="log-run" data-nlogs="' + s.nLogs + '">' + bar + body + "</div></details>";
  }

  function renderAfter() {
    var plan = planAfter(), h = "", run = [];
    function flush() { if (run.length) { h += runMarkup(run); run = []; } }
    T.forEach(function (it, i) {
      if (plan.foldable[i]) { run.push(it); return; }
      flush();
      if (it.k === "owner") h += rowOwner(it.t, it.x);
      else if (it.k === "panel") h += rowPanel();
      else if (it.k === "reply") h += rowReply(it);
      else if (it.k === "sys") { /* tucked into the previous latest log */ }
      else {
        var nx = T[i + 1];
        var tuck = nx && nx.k === "sys" && !plan.foldable[i + 1] ? '<span class="tuck" title="' + esc(nx.ev.join(" · ")) + '">+시스템 ' + sysCount(nx) + "</span>" : "";
        var isCur = it === plan.latest[plan.latest.length - 1];
        h += rowLog(it, { cls: "latest-log" + (isCur ? " cur" : ""), tag: isCur ? '<span class="ptag cur">current</span>' : "", tuck: tuck });
      }
    });
    flush();
    return h;
  }

  /* ---------- reply-compare view ---------- */
  function renderCompare() {
    return VARIANTS.map(function (v) {
      return '<article class="vcard"><header class="vhead"><span class="vt"><code>R1-' + v[0] + "</code>" + v[1] + '</span><span class="vd">' + v[2] + "</span></header>"
        + '<div class="history-live" data-reply="' + v[0] + '">'
        + SAMPLES.map(function (s) { return '<div class="vcase">' + s.label + "</div>" + rowReply(s); }).join("") + "</div></article>";
    }).join("");
  }

  /* ---------- counters / controls ---------- */
  var rowsAt = {};
  function visibleRows() {
    var els = hist.querySelectorAll(".row, .reply, .runbar, .system-run > summary, .entry-panel > summary");
    var n = 0;
    els.forEach(function (el) { if (el.checkVisibility ? el.checkVisibility() : el.offsetParent !== null) n++; });
    return n;
  }
  function allRuns() { return Array.prototype.slice.call(hist.querySelectorAll(".log-run")); }
  function updateFoldAll() {
    var btn = $("#foldAll"), runs = allRuns();
    btn.hidden = view !== "stream" || !runs.length;
    var closed = runs.filter(function (d) { return !d.open; });
    var nClosed = closed.reduce(function (a, d) { return a + Number(d.dataset.nlogs); }, 0);
    btn.dataset.state = closed.length ? "closed" : "open";
    $("#foldAllLbl").textContent = closed.length ? "접힌 로그 " + nClosed + "건 모두 펼치기" : "진행 로그 접기";
  }
  function updateStat() {
    if (view === "compare") { $("#stat").textContent = "시안 4 × 케이스 3"; return; }
    rowsAt[view] = visibleRows();
    $("#stat").innerHTML = "화면 행 수 · Before <b>" + rowsAt.before + "</b> → After <b>" + rowsAt.stream + "</b> (접힘 기준) · 지금 보이는 행 <b>" + rowsAt[view] + "</b>";
  }
  var NOTES = {
    compare: "R1 확정 · 접힘 바 B 확정. 오너 질의 라벨을 없애고 about을 ? 아이콘 + italic 인용으로 표기 — 같은 세 케이스(짧은 about / 긴 about + 불릿 / about 없음)를 네 변형으로 비교. Dark/Light 전환 가능.",
    stream: "전체 스트림 — 접힘 바 B 고정. 상단 Reply 버튼으로 R1-a~d를, 슬롯 토글로 Phase 1/2 미리보기를 바꿔볼 수 있음. about 없는 reply(18:05)도 포함.",
    before: "Before — 현재 동작: wb:log 10건 전부 펼침, 사이사이 시스템 이벤트 9개 조각. wb:reply가 없어 오너 질의 O 행만 있고 답변은 별도 행이 못 됨."
  };
  function render() {
    cmpView.hidden = view !== "compare";
    stream.hidden = view === "compare";
    if (view === "compare") $("#cmpGrid").innerHTML = renderCompare();
    else hist.innerHTML = view === "before" ? renderBefore() : renderAfter();
    $("#grpReply").toggleAttribute("data-off", view !== "stream");
    $("#grpPhase").toggleAttribute("data-off", view !== "stream");
    $("#note").textContent = NOTES[view];
    updateFoldAll(); updateStat();
  }

  function setPressed(group, v) {
    document.querySelectorAll('[data-group="' + group + '"] button').forEach(function (b) { b.setAttribute("aria-pressed", String(b.dataset.v === v)); });
  }

  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-group] button");
    if (b) {
      var g = b.parentElement.dataset.group, v = b.dataset.v;
      setPressed(g, v);
      if (g === "view") { view = v; render(); }
      else if (g === "reply") stream.dataset.reply = v;
      else if (g === "phase") stream.dataset.phase = v;
      else if (g === "theme") root.dataset.theme = v;
      updateStat();
      return;
    }
    if (e.target.closest("[data-wref]")) { e.preventDefault(); return; }
    var st = e.target.closest("[data-sys-toggle]");
    if (st) {
      var on = st.closest(".run-body").classList.toggle("show-sys");
      if (!st.dataset.off) st.dataset.off = st.textContent;
      st.textContent = on ? "시스템 이벤트 숨기기" : st.dataset.off;
      updateStat();
    }
  });
  $("#foldAll").addEventListener("click", function () {
    var runs = allRuns(), anyClosed = runs.some(function (d) { return !d.open; });
    runs.forEach(function (d) { d.open = anyClosed; });
    updateFoldAll(); updateStat();
  });
  hist.addEventListener("toggle", function () { updateFoldAll(); updateStat(); }, true);

  // measure both stream views once so the density comparison is always available
  stream.hidden = false;
  view = "before"; render();
  view = "stream"; render();
  $("#count").textContent = T.reduce(function (a, i) { return a + (i.k === "sys" ? sysCount(i) : 1); }, 0);
  view = "compare"; render();
})();
