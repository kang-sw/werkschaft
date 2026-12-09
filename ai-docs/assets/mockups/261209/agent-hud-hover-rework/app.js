/* Agent HUD hover card rework — preview logic. Pure DOM, no network, fixtures inline.
   Field names mirror the real hudShowTooltip datum (label, harness, model, effort, tierRank, tierSource,
   state, elapsedMs, done, failed, outputTps, context*, chain, branch, dir) plus the NEW fields this
   proposal needs: playbook, role, authority, worktree, parent. */
(function () {
  "use strict";

  var SCENARIOS = [
    { key: "ops-runner", tab: "ops-runner",
      label: "w5090 1차 응급조치 실행 (GOCACHE 정리·오래된 __parallel 정리·parallel 슬롯 4 조정)",
      harness: "agy", model: "gemini-4-hydrogen", effort: "medium", tierRank: "small", tierSource: "agy.small",
      playbook: "ops-runner", role: "ops", authority: "workdir-write",
      state: "holding", stateText: "셸 종료 대기", elapsed: "3m 24s", done: 12, failed: 0, tps: 0,
      ctxPct: 10, ctxText: "50.0k / 500k", compaction: "", ancestry: ["논의"], worktree: "", branch: "",
      dir: "/s/framingdecibelbackshiftsubduing", nodeIdx: 1 },
    { key: "ticket-worker-elevated", tab: "ticket-worker-elevated",
      label: "Werkschaft 1급 auto 권한 모드 구현 (261209)",
      harness: "agy", model: "gemini-4-neon", effort: "xhigh", tierRank: "xlarge", tierSource: "agy.xlarge",
      playbook: "ticket-worker-elevated", role: "worker", authority: "workdir-write",
      state: "holding", stateText: "하위 대기", elapsed: "9m 7s", done: 32, failed: 0, tps: 0,
      ctxPct: 18, ctxText: "91.0k / 500k", compaction: "압축 1회 · 마지막 수동", ancestry: ["메인"],
      worktree: "alabaster-fall-comic", branch: "impl/develop/opium-swarm-slum",
      dir: "/s/alabasterfallcomicopiumswarmslum", nodeIdx: 1 },
    { key: "code-review-lite", tab: "code-review-lite",
      label: "컴포저 하네스 배지 통일 핫픽스 리뷰",
      harness: "codex", model: "gpt-6.1-sol", effort: "medium", tierRank: "small", tierSource: "codex.small",
      playbook: "code-review-lite", role: "reviewer", authority: "read-only",
      state: "thinking", stateText: "작업 중", elapsed: "48s", done: 9, failed: 1, tps: 42,
      ctxPct: 34, ctxText: "136k / 400k", compaction: "", ancestry: ["논의"],
      worktree: "deplored-aching-rut", branch: "", dir: "/s/deploredachingrutreviewlite", nodeIdx: 2 },
    { key: "no-playbook", tab: "플레이북 없음 (리드)",
      label: "메인 리드",
      harness: "agy", model: "gemini-4-neon", effort: "high", tierRank: "large", tierSource: "agy.large",
      playbook: null, role: "lead", authority: "full",
      state: "idle", stateText: "대기 중", elapsed: "1h 12m", done: 148, failed: 0, tps: 0,
      ctxPct: 62, ctxText: "310k / 500k", compaction: "", ancestry: [], worktree: "", branch: "",
      dir: "/s/mainleadsessionhome", nodeIdx: 0 },
    { key: "deep-lineage", tab: "긴 계보·고컨텍스트",
      label: "Playwright 회귀 테스트 원인 추적",
      harness: "claude", model: "claude-sonnet-4-6", effort: "high", tierRank: "medium", tierSource: "claude.medium",
      playbook: "explore", role: "explore", authority: "read-only",
      state: "tool", stateText: "도구 실행 중", elapsed: "14m 02s", done: 41, failed: 2, tps: 0,
      ctxPct: 84, ctxText: "168k / 200k", compaction: "압축 2회 · 마지막 자동", ancestry: ["메인", "Wave 2d 워커"],
      worktree: "faction-cathouse-helpline", branch: "", dir: "/s/factioncathousehelplineexplore", nodeIdx: 1 }
  ];

  var NOTES = {
    cur: ["<b>현재(Before)</b> — 실제 <code>dashboard-composer.css</code> <code>.tt-*</code> 규칙 그대로.",
      "행 2가 <code>medium small · agy.small · 3m 24s</code>로 라벨 없이 붙어 있고(<code>small</code> 중복), 행 4가 제목을 다시 반복하며, 마지막 줄이 원시 URL 슬러그입니다.",
      "플레이북·역할·권한 정보 없음."],
    a: ["<b>A · 2-Zone 시맨틱 카드</b> — 위 존은 <i>누구인가</i>(플레이북·역할·권한), 아래 존은 <i>어떻게 도는가</i>(모델·추론·티어·경과).",
      "티어는 <code>agy.small</code> 하나로 합쳐 <code>small</code> 중복 제거. 푸터는 상위 이름만(자기 제목 반복 없음) + 워크트리/브랜치 + 가벼운 열기 안내."],
    b: ["<b>B · 컴팩트 스펙 칩</b> — 가장 낮은 높이. 정체성 칩과 경과·성공 수를 한 줄에, 모델·추론과 티어는 서로 다른 톤의 알약으로 분리.",
      "라벨(<code>추론</code>, <code>티어</code>)이 알약 안에 들어가 <i>medium small</i>로 읽힐 여지가 없음. 푸터는 한 줄."],
    c: ["<b>C · 스펙 그리드</b> — 2열 key-value 그리드, 모든 필드에 흐린 마이크로 라벨. 처음 보는 사용자도 모호함 없음.",
      "플레이북이 없으면 이 옵션만 <code>없음</code>으로 칸을 유지(그리드 정렬 보존), A/B는 칩 자체를 생략."]
  };

  var ICONS = {
    book: '<path d="M4 4.5A1.5 1.5 0 0 1 5.5 3H12v10H5.5A1.5 1.5 0 0 0 4 14.5z"/><path d="M4 4.5v10"/>',
    pencil: '<path d="M3 13l.6-3L10.5 3.1a1.4 1.4 0 0 1 2 2L5.6 12z"/>',
    eye: '<path d="M1.5 8S4 3.5 8 3.5 14.5 8 14.5 8 12 12.5 8 12.5 1.5 8 1.5 8z"/><circle cx="8" cy="8" r="2"/>',
    shield: '<path d="M8 1.8l5 1.8v4c0 3-2.2 5.2-5 6.4-2.8-1.2-5-3.4-5-6.4v-4z"/>',
    clock: '<circle cx="8" cy="8" r="6"/><path d="M8 4.5V8l2.2 1.4"/>',
    branch: '<circle cx="4.5" cy="3.5" r="1.5"/><circle cx="4.5" cy="12.5" r="1.5"/><circle cx="11.5" cy="6" r="1.5"/><path d="M4.5 5v6M11.5 7.5c0 2.5-3 2.5-7 3.5"/>',
    arrow: '<path d="M5 11l6-6M6 5h5v5"/>'
  };
  var AUTH_LABEL = { "workdir-write": "쓰기", "read-only": "읽기전용", "full": "전체" };
  var AUTH_ICON = { "workdir-write": "pencil", "read-only": "eye", "full": "shield" };

  var S = { opt: "a", scen: 0, theme: "dark" };

  function $(id) { return document.getElementById(id); }
  function h(tag, cls, kids) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    (kids || []).forEach(function (k) {
      if (k == null || k === false) return;
      e.appendChild(typeof k === "string" ? document.createTextNode(k) : k);
    });
    return e;
  }
  function txt(tag, cls, s) { return h(tag, cls, [String(s)]); }
  function icon(name) {
    var s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("viewBox", "0 0 16 16"); s.setAttribute("class", "i"); s.setAttribute("aria-hidden", "true");
    s.innerHTML = ICONS[name];
    return s;
  }
  function hb(d, sm) { var e = h("span", "hb" + (sm ? " sm" : "")); e.setAttribute("data-h", d.harness); return e; }
  function ctxLevel(p) { return p >= 80 ? "crit" : p >= 60 ? "warn" : ""; }

  /* ---- shared building blocks ---- */
  function statePill(d) {
    var p = txt("span", "v-state", d.stateText); p.setAttribute("data-state", d.state); return p;
  }
  function head(d) {
    var t = txt("span", "v-title", d.label); t.title = d.label;
    return h("div", "v-head", [hb(d, false), t, statePill(d)]);
  }
  function playbookChip(d) {
    if (!d.playbook) return null;
    return h("span", "v-chip pb", [icon("book"), d.playbook]);
  }
  function roleChip(d) { var c = txt("span", "v-chip role", d.role); c.setAttribute("data-role", d.role); return c; }
  function authChip(d) {
    var c = h("span", "v-chip auth", [icon(AUTH_ICON[d.authority]), AUTH_LABEL[d.authority]]);
    c.setAttribute("data-auth", d.authority); c.title = d.authority; return c;
  }
  function stats(d, withTime) {
    var s = h("span", "v-stats", []);
    if (withTime) s.appendChild(h("span", "t", [icon("clock"), d.elapsed]));
    if (d.done > 0) s.appendChild(txt("span", "ok", "✓ " + d.done));
    if (d.failed > 0) s.appendChild(txt("span", "fail", "✗ " + d.failed));
    if (d.tps > 0) s.appendChild(txt("span", "tps", d.tps + " t/s"));
    return s;
  }
  function ctxRow(d, inlineCmp) {
    var lv = ctxLevel(d.ctxPct);
    var row = h("div", "v-ctx" + (lv ? " " + lv : ""), [
      txt("span", "pct", d.ctxPct + "%"),
      h("span", "bar", [(function () { var f = h("span", "fill"); f.style.width = d.ctxPct + "%"; return f; })()]),
      txt("span", "tok", d.ctxText)
    ]);
    if (d.compaction && inlineCmp) row.appendChild(txt("span", "v-cmp", d.compaction));
    return row;
  }
  function cmpSub(d) { return d.compaction ? txt("div", "v-cmp sub", d.compaction) : null; }
  function openHint() { return h("span", "v-open", ["클릭해 열기", icon("arrow")]); }
  function parentCrumb(d) {
    if (!d.ancestry.length) return null;
    var kids = [txt("span", "v-lbl", "상위")];
    d.ancestry.forEach(function (n, i) {
      if (i) kids.push(txt("span", "sep", "›"));
      kids.push(i === d.ancestry.length - 1 ? txt("b", "", n) : txt("span", "", n));
    });
    var p = h("span", "v-par", kids); p.title = d.ancestry.join(" › ");
    return p;
  }
  function wtChip(d, withBranch) {
    if (!d.worktree) return null;
    var kids = [icon("branch"), txt("span", "nm", d.worktree)];
    if (withBranch && d.branch) kids.push(txt("span", "br", "· " + d.branch));
    var c = h("span", "v-wt", kids); c.title = d.worktree + (d.branch ? " · " + d.branch : "");
    return c;
  }
  function footBand(d, mode) {
    var f = h("div", "v-foot");
    if (mode === "b") {
      var w = wtChip(d, false), p = parentCrumb(d);
      [p, w, openHint()].forEach(function (x) { if (x) f.appendChild(x); });
      return f;
    }
    var r1 = h("div", "v-foot-row", [parentCrumb(d), openHint()]);
    f.appendChild(r1);
    var w2 = wtChip(d, true);
    if (w2) f.appendChild(h("div", "v-foot-row", [w2]));
    return f;
  }
  function labelled(label, valueNode, cls) {
    var wrap = h("div", cls || "", [txt("span", "v-lbl", label), valueNode]);
    return wrap;
  }
  function val(s, cls) { var v = txt("span", "v-val" + (cls ? " " + cls : ""), s); v.title = s; return v; }

  /* ---- CURRENT (verbatim hudShowTooltip structure) ---- */
  function renderCurrent(d, tt) {
    var hd = h("div", "tt-head", [hb(d, true), txt("span", "tt-title", d.label), (function () {
      var p = txt("span", "tt-pill", d.stateText); p.setAttribute("data-state", d.state); return p;
    })()]);
    tt.appendChild(hd);
    var meta = h("div", "tt-meta", [txt("code", "", d.model), txt("span", "", d.effort),
      txt("span", "", d.tierRank + (d.tierSource ? " · " + d.tierSource : "")),
      txt("span", "", "· " + d.elapsed)]);
    if (d.branch) meta.appendChild(txt("span", "tt-chip tt-br", d.branch));
    if (d.done > 0 || d.failed > 0 || d.tps > 0) {
      var st = h("span", "tt-stats");
      if (d.done > 0) st.appendChild(txt("span", "tt-ok", "✓ " + d.done));
      if (d.failed > 0) st.appendChild(txt("span", "tt-fail", "✗ " + d.failed));
      if (d.tps > 0) st.appendChild(txt("span", "tt-tps", d.tps + " t/s"));
      meta.appendChild(st);
    }
    tt.appendChild(meta);
    var lv = ctxLevel(d.ctxPct);
    var ctx = h("div", "tt-ctx" + (lv ? " " + lv : ""), [txt("span", "pct", d.ctxPct + "%"),
      h("span", "bar", [(function () { var f = h("span", "fill"); f.style.width = d.ctxPct + "%"; return f; })()]),
      txt("span", "tok", d.ctxText)]);
    if (d.compaction) ctx.appendChild(h("div", "tt-cmp tt-cmp-inline", [txt("span", "cnt", d.compaction)]));
    tt.appendChild(ctx);
    tt.appendChild(txt("div", "tt-chain", d.ancestry.concat([d.label]).join(" › ")));
    tt.appendChild(h("div", "tt-hint", [txt("span", "tt-hint-main", "클릭: 세션 이동"), txt("span", "tt-hint-meta", d.dir)]));
  }

  /* ---- A: 2-zone semantic card ---- */
  function renderA(d, tt) {
    tt.appendChild(head(d));
    tt.appendChild(h("div", "v-ident", [playbookChip(d), roleChip(d), authChip(d)]));
    tt.appendChild(h("div", "v-run", [
      h("div", "v-run-grid", [
        labelled("모델", val(d.model, "mono")),
        labelled("추론", val(d.effort)),
        labelled("티어", val(d.tierSource, "mono"))
      ]),
      h("div", "v-run-foot", [stats(d, true)])
    ]));
    tt.appendChild(ctxRow(d, true));
    tt.appendChild(footBand(d, "a"));
  }

  /* ---- B: compact spec chips ---- */
  function renderB(d, tt) {
    tt.appendChild(head(d));
    var idRow = h("div", "v-row", [playbookChip(d), roleChip(d), authChip(d)]);
    idRow.appendChild(stats(d, true));
    tt.appendChild(idRow);
    tt.appendChild(h("div", "v-row", [
      h("span", "v-pill", [txt("span", "m", d.model), txt("span", "dot", "·"), txt("span", "k", "추론"), d.effort]),
      h("span", "v-pill", [txt("span", "k", "티어"), txt("span", "m", d.tierSource)])
    ]));
    var c = ctxRow(d, false);
    tt.appendChild(c);
    var cs = cmpSub(d); if (cs) tt.appendChild(cs);
    tt.appendChild(footBand(d, "b"));
  }

  /* ---- C: split header + key/value spec grid ---- */
  function cell(label, kids, cls) {
    return h("div", "v-cell" + (cls ? " " + cls : ""), [txt("span", "v-lbl", label), h("div", "vv", kids)]);
  }
  function renderC(d, tt) {
    tt.appendChild(head(d));
    var pb = d.playbook ? h("span", "v-chip pb", [icon("book"), d.playbook]) : txt("span", "v-val none", "없음");
    var act = cell("활동", [stats(d, false)]);
    act.style.gridColumn = "1 / -1";
    act.querySelector(".v-stats").style.marginLeft = "0";
    tt.appendChild(h("div", "v-grid", [
      cell("플레이북", [pb]),
      cell("역할 · 권한", [roleChip(d), authChip(d)]),
      cell("모델 · 추론", [val(d.model, "mono"), txt("span", "v-lbl", "·"), val(d.effort)]),
      cell("티어 · 경과", [val(d.tierSource, "mono"), txt("span", "v-lbl", "·"), val(d.elapsed)]),
      act
    ]));
    tt.appendChild(ctxRow(d, true));
    tt.appendChild(footBand(d, "c"));
  }

  /* ---- island + positioning ---- */
  function renderIsland(d) {
    var isl = $("agisland"); isl.textContent = "";
    var nodes = [{ h: "claude", st: "idle" }, { h: "codex", st: "idle" }, { h: "agy", st: "idle" }];
    nodes.splice(d.nodeIdx, 0, { h: d.harness, st: d.state, hot: true });
    nodes = nodes.slice(0, 3);
    if (!nodes.some(function (n) { return n.hot; })) nodes[d.nodeIdx] = { h: d.harness, st: d.state, hot: true };
    nodes.forEach(function (n) {
      var b = h("button", "hud-node" + (n.hot ? " is-hovered" : ""), [(function () { var e = txt("span", "hud-emblem", ""); e.setAttribute("data-h", n.h);
        e.textContent = n.h === "claude" ? "Cl" : n.h === "codex" ? "Co" : "Ag"; return e; })(), h("span", "hud-ring")]);
      b.type = "button"; b.setAttribute("data-state", n.st); b.setAttribute("tabindex", "-1");
      b.setAttribute("aria-label", n.hot ? d.label : "에이전트"); if (n.hot) b.id = "hot-node";
      isl.appendChild(b);
    });
    isl.appendChild(txt("span", "hud-folded", "+2"));
  }
  function place() {
    var stage = $("pv-stage"), tt = $("hud-tooltip"), node = $("hot-node"), isl = $("agisland");
    if (!node) return;
    var sr = stage.getBoundingClientRect(), nr = node.getBoundingClientRect(), ir = isl.getBoundingClientRect();
    var w = tt.offsetWidth;
    var left = nr.left + nr.width / 2 - sr.left - w / 2;
    left = Math.max(8, Math.min(left, sr.width - w - 8));
    tt.style.left = left + "px";
    tt.style.top = (ir.bottom - sr.top + 8) + "px";
  }

  function render() {
    var d = SCENARIOS[S.scen], tt = $("hud-tooltip");
    document.documentElement.setAttribute("data-theme", S.theme);
    tt.textContent = ""; tt.setAttribute("data-opt", S.opt);
    ({ cur: renderCurrent, a: renderA, b: renderB, c: renderC })[S.opt](d, tt);
    renderIsland(d);
    place();
    markSelected("pv-opt", "data-opt", S.opt);
    markSelected("pv-theme", "data-theme-set", S.theme);
    var scen = $("pv-scen").children;
    for (var i = 0; i < scen.length; i++) scen[i].setAttribute("aria-selected", String(i === S.scen));
    $("pv-note").innerHTML = "<ul>" + NOTES[S.opt].map(function (n) { return "<li>" + n + "</li>"; }).join("") + "</ul>";
  }
  function markSelected(id, attr, v) {
    var c = $(id).children;
    for (var i = 0; i < c.length; i++) c[i].setAttribute("aria-selected", String(c[i].getAttribute(attr) === v));
  }

  function init() {
    var sc = $("pv-scen");
    SCENARIOS.forEach(function (s, i) {
      var b = txt("button", "", s.tab); b.type = "button"; b.setAttribute("role", "tab");
      b.addEventListener("click", function () { S.scen = i; render(); });
      sc.appendChild(b);
    });
    $("pv-opt").addEventListener("click", function (e) {
      var o = e.target.closest("button"); if (!o) return; S.opt = o.getAttribute("data-opt"); render();
    });
    $("pv-theme").addEventListener("click", function (e) {
      var o = e.target.closest("button"); if (!o) return; S.theme = o.getAttribute("data-theme-set"); render();
    });
    document.addEventListener("keydown", function (e) {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      var opts = ["cur", "a", "b", "c"];
      if (e.key >= "1" && e.key <= "4") { S.opt = opts[+e.key - 1]; render(); }
      else if (e.key === "ArrowRight") { S.scen = (S.scen + 1) % SCENARIOS.length; render(); }
      else if (e.key === "ArrowLeft") { S.scen = (S.scen + SCENARIOS.length - 1) % SCENARIOS.length; render(); }
      else if (e.key === "t" || e.key === "T") { S.theme = S.theme === "dark" ? "light" : "dark"; render(); }
    });
    window.addEventListener("resize", place);
    render();
  }
  init();
})();
