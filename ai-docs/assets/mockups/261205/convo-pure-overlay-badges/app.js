"use strict";
(function () {
  var CODE = { claude: "Cl", codex: "Co", agy: "Ag", werk: "Wk", pi: "Pi" };
  var STATE_KO = { thinking: "사고 중", tool: "도구 실행", permission: "승인 대기", failed: "실패", ended: "종료", idle: "대기" };
  var ACT_KO = { spawn: "생성", send: "송신", recv: "수신", fail: "실패" };

  // Badge carriers per conversation row (mirrors edgeSummarizeEvents output).
  var EDGE = {
    k1: { agents: [
      { h: "claude", label: "researcher", state: "ended", act: "spawn", snip: "agent_spawn_playbook explore:small — 배지 CSS 위치 조사" },
      { h: "codex", label: "reviewer", state: "ended", act: "spawn", snip: "code-review-lite impl/develop/mockup-convo…" },
      { h: "agy", label: "mock-writer", state: "ended", act: "spawn", snip: "visual mockup — 접힌 턴 필 배치" }
    ], recv: 10, send: 2, time: "12:19..12:21" },
    k2: { agents: [
      { h: "claude", label: "explore-geom", state: "thinking", act: "spawn", snip: "getBoundingClientRect 기반 오버레이 배치 검증" },
      { h: "codex", label: "layout-probe", state: "tool", act: "spawn", snip: "exec_shell — playwright split-pane 520px 캡처" }
    ], recv: 1, send: 1, time: "12:23" },
    k3: { agents: [{ h: "werk", label: "release-bot", state: "permission", act: "spawn", snip: "git push origin impl/develop/… 승인 요청" }], recv: 0, send: 0, time: "12:24" },
    k4: { agents: [{ h: "codex", label: "linter", state: "failed", act: "fail", snip: "agent_spawn 실패 — tier 해석 불가" }], recv: 2, send: 1, time: "12:24..12:26" },
    k5: { agents: [{ h: "claude", label: "researcher", state: "idle", act: "recv", snip: "조사 완료 보고 — 인라인 배지가 row-content를 압박" }], recv: 1, send: 0, time: "12:20" },
    k6: { agents: [{ h: "claude", label: "composer-check", state: "thinking", act: "spawn", snip: "컴포저/패딩 0px 기준선 비교" }], recv: 0, send: 1, time: "12:27" }
  };

  var CHECK = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 8.5l3.2 3L13 4.8"/></svg>';
  var CHEV = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6l4 4 4-4"/></svg>';
  var SEND = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M13 6l6 6-6 6"/></svg>';

  function cluster(key, n, tools, mails, time) {
    return '<button class="wb-turn-cluster" type="button" aria-expanded="false" data-probe data-edge="' + key + '">' +
      '<span class="wbc-ico">' + CHECK + '</span><span class="wbc-main"><span class="wbc-count">접힌 턴 ' + n + '개</span>' +
      '<span class="wbc-chip">도구 ' + tools + '회</span><span class="wbc-chip">메일 ' + mails + '건</span></span>' +
      '<span class="wbc-time">' + time + '</span><span class="wbc-chev">' + CHEV + '</span></button>';
  }
  var ROWS = [
    '<div class="msg user" data-probe><div class="mh"><span>12:18</span><b>나</b></div><div class="bub">서브에이전트 배지가 접힌 턴 오른쪽에서 잘려. 대화창 레이아웃은 1px도 건드리지 말고 고쳐줘.</div></div>',
    '<div class="msg fromlead" data-probe><div class="mh conv-row"><b>lead</b><span>12:18</span></div><div class="bub md"><p>원인 확인했습니다. <code>2654af3d7</code>에서 배지가 <code>.row-content</code> 안으로 들어가 분할창(520px)에서 <code>[..|...|↙10|↗2]</code>처럼 잘립니다.</p><p>배지를 <code>#convo-shell</code>의 형제 오버레이 레이어로 분리해 텍스트 폭을 전혀 쓰지 않게 하겠습니다.</p></div></div>',
    cluster("k1", 5, 10, 16, "12:19..12:21"),
    '<div class="mailline" data-probe data-edge="k5"><span>↙</span><b>researcher</b><span>→ lead · 조사 완료 보고</span><time>12:20</time></div>',
    '<div class="msg fromlead" data-probe><div class="mh conv-row"><b>lead</b><span>12:22</span></div><div class="bub md"><p>리뷰어와 geometry 탐색을 병렬로 띄웠습니다. 진행 상황은 아래 턴에서 확인할 수 있어요.</p></div></div>',
    '<div class="d-turn-sum" data-probe data-edge="k2"><span class="live-dot"></span><b>턴 진행 중</b><span>· 도구 3회 · 사고 중…</span></div>',
    '<div class="apcard" data-probe data-edge="k3"><div><code>git push origin impl/develop/mockup-convo-pure-overlay-badges</code></div><div class="apdesc">release-bot이 push 승인을 요청합니다.</div><div class="acts"><button class="ok" type="button">승인</button><button type="button">거부</button></div></div>',
    cluster("k4", 3, 6, 4, "12:24..12:26"),
    '<div class="msg user" data-probe><div class="mh"><span>12:26</span><b>나</b></div><div class="bub">좋아, 오른쪽 위 모서리 칩이 가장 덜 거슬리는지도 비교해줘.</div></div>',
    '<div class="msg fromlead" data-probe data-edge="k6"><div class="mh conv-row"><b>lead</b><span>12:27</span></div><div class="bub md"><p>세 가지 배치를 같은 대화 위에 올려 비교합니다. 대화 영역 padding/버블 폭/컴포저는 배지 ON/OFF에 관계없이 동일해야 합니다.</p></div></div>'
  ];

  var st = { opt: "A", width: 520, theme: "dark", badges: true, guides: true, bSide: "right", cFb: "A", aw: 10 };
  var stage = document.getElementById("stage");
  var pop = document.getElementById("pop");
  var panes = [], popOwner = null, popPinned = false, hideT = 0;

  function el(tag, cls, txt) { var e = document.createElement(tag); if (cls) e.className = cls; if (txt != null) e.textContent = txt; return e; }

  // ---------- chip builders ----------
  function summary(d) {
    var fail = d.agents.some(function (a) { return a.state === "failed"; });
    var perm = d.agents.some(function (a) { return a.state === "permission"; });
    var live = d.agents.some(function (a) { return a.state === "thinking" || a.state === "tool"; });
    return { fail: fail, perm: perm, live: live };
  }
  function fullCluster(d, withLabel) {
    var s = summary(d);
    var c = el(withLabel ? "span" : "span", "d-edge-cluster" + (s.fail ? " d-edge-has-fail" : s.perm ? " d-edge-has-perm" : s.live ? " d-edge-has-live" : ""));
    var vis = d.agents.slice(0, 2), over = d.agents.length - vis.length;
    if (d.agents.length) {
      var bs = el("span", "d-edge-badges" + (vis.length === 2 ? " d-edge-pair" : ""));
      vis.forEach(function (a) {
        var b = el("span", "d-edge-badge", CODE[a.h] || "??");
        b.dataset.h = a.h;
        b.dataset.lifecycle = a.state === "ended" || a.state === "idle" ? "idle-report" : "spawn";
        if (a.state !== "ended" && a.state !== "idle") b.dataset.state = a.state;
        bs.appendChild(b);
      });
      c.appendChild(bs);
    }
    if (over > 0) c.appendChild(el("span", "d-edge-plus", "+" + over));
    if (withLabel) c.appendChild(el("span", "ovc-label", d.agents[0] ? d.agents[0].label : "메일"));
    if (d.recv || d.send) {
      var p = el("span", "d-edge-mail-pill");
      if (d.recv) { var r = el("span", "d-edge-mail-count", "↙" + d.recv); r.dataset.act = "recv"; p.appendChild(r); }
      if (d.send) { var q = el("span", "d-edge-mail-count", "↗" + d.send); q.dataset.act = "send"; p.appendChild(q); }
      c.appendChild(p);
    }
    return c;
  }
  function chipA(d) {
    var b = el("button", "ov-a"); b.type = "button"; b.dataset.chip = "a"; b.setAttribute("aria-haspopup", "dialog"); b.setAttribute("aria-expanded", "false");
    var slabs = el("span", "slabs");
    d.agents.slice(0, 3).forEach(function (a) {
      var s = el("span", "sl", st.aw >= 18 ? CODE[a.h] : ""); s.dataset.h = a.h;
      if (a.state === "ended" || a.state === "idle") s.dataset.idle = "1"; else s.dataset.state = a.state;
      slabs.appendChild(s);
    });
    if (d.recv || d.send) { var m = el("span", "sl mail"); if (!d.send) m.dataset.one = "recv"; else if (!d.recv) m.dataset.one = "send"; slabs.appendChild(m); }
    b.appendChild(slabs); b.appendChild(fullCluster(d, false)); b.lastChild.classList.add("full");
    return b;
  }
  function chipPlain(d, withLabel) {
    var b = el("button", withLabel ? "" : "ov-b", ""); b.type = "button"; b.dataset.chip = "p"; b.style.cssText += "border:0;background:transparent;padding:0;";
    b.setAttribute("aria-haspopup", "dialog"); b.setAttribute("aria-expanded", "false");
    b.appendChild(fullCluster(d, withLabel)); return b;
  }

  // ---------- popover (click/hover like real edge badges) ----------
  function popBuild(key) {
    var d = EDGE[key]; pop.textContent = "";
    var hd = el("div", "d-edge-pop-hd"); hd.appendChild(el("span", "", "서브에이전트 활동 · 메일"));
    hd.appendChild(el("span", "d-edge-pop-scope", d.agents.length + "명 · ↙" + d.recv + " ↗" + d.send + " · " + d.time)); pop.appendChild(hd);
    var list = el("div", "d-edge-pop-list");
    d.agents.forEach(function (a) {
      var it = el("button", "d-edge-pop-item"); it.type = "button";
      var bd = el("span", "d-edge-badge", CODE[a.h]); bd.dataset.h = a.h; if (a.state !== "ended" && a.state !== "idle") bd.dataset.state = a.state;
      var main = el("span", "d-edge-pop-main"), r1 = el("span", "d-edge-pop-r1");
      r1.appendChild(el("span", "d-edge-pop-pill", ACT_KO[a.act])).dataset.act = a.act;
      r1.appendChild(el("span", "d-edge-pop-name", a.label)); r1.appendChild(el("span", "d-edge-pop-state", STATE_KO[a.state]));
      main.appendChild(r1); main.appendChild(el("span", "d-edge-pop-r2", a.snip));
      it.appendChild(bd); it.appendChild(main);
      it.addEventListener("click", function () { var row = popOwner && popOwner.__row; popHide(); if (row) { row.scrollIntoView({ block: "center", behavior: "smooth" }); row.classList.add("flash"); setTimeout(function () { row.classList.remove("flash"); }, 1700); } });
      list.appendChild(it);
    });
    pop.appendChild(list);
    var ft = el("div", "d-edge-pop-foot"); ft.appendChild(el("span", "", "클릭: 고정 · 항목: 해당 턴으로 이동")); ft.appendChild(el("span", "", "Esc 닫기")); pop.appendChild(ft);
  }
  function popShow(chip, pin) {
    clearTimeout(hideT);
    if (popOwner && popOwner !== chip) popOwner.setAttribute("aria-expanded", "false");
    popOwner = chip; if (pin) popPinned = true;
    popBuild(chip.__key); pop.hidden = false; chip.setAttribute("aria-expanded", "true");
    var r = chip.getBoundingClientRect(), pw = pop.offsetWidth, ph = pop.offsetHeight;
    var left = Math.max(8, Math.min(r.left, window.innerWidth - pw - 8)), top = r.bottom + 6;
    if (top + ph > window.innerHeight - 8) top = Math.max(8, r.top - ph - 6);
    pop.style.left = left + "px"; pop.style.top = top + "px";
  }
  function popHide() { clearTimeout(hideT); pop.hidden = true; popPinned = false; if (popOwner) popOwner.setAttribute("aria-expanded", "false"); popOwner = null; }
  function schedHide() { clearTimeout(hideT); hideT = setTimeout(function () { if (!popPinned) popHide(); }, 180); }
  pop.addEventListener("mouseenter", function () { clearTimeout(hideT); });
  pop.addEventListener("mouseleave", function () { if (!popPinned) schedHide(); });
  document.addEventListener("pointerdown", function (e) { if (!pop.hidden && !pop.contains(e.target) && !(popOwner && popOwner.contains(e.target))) popHide(); });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape" && !pop.hidden) { var o = popOwner; popHide(); if (o) o.focus(); } });
  function wire(chip, key, row) {
    chip.__key = key; chip.__row = row;
    chip.addEventListener("mouseenter", function () { if (!popPinned) popShow(chip, false); });
    chip.addEventListener("mouseleave", schedHide);
    chip.addEventListener("focus", function () { if (!popPinned) popShow(chip, false); });
    chip.addEventListener("click", function (e) { e.stopPropagation(); if (popOwner === chip && popPinned) popHide(); else popShow(chip, true); });
  }

  // ---------- pane ----------
  function buildPane(mode) {
    var wrap = el("div", "mk-pane-wrap"); wrap.style.width = st.width + "px";
    var cap = el("div", "mk-cap"); wrap.appendChild(cap);
    var shell = el("div", "convo-shell"); shell.id = "convo-shell-" + mode;
    var convo = el("div", "convo"); convo.setAttribute("data-probe", "");
    var conv = el("div", "conv centries"); conv.innerHTML = ROWS.join("");
    convo.appendChild(conv); shell.appendChild(convo);
    var comp = el("div", "composer"); comp.setAttribute("data-probe", "");
    comp.innerHTML = '<div class="crow"><div class="cfield">서브에이전트에게 지시하거나 메시지를 입력…</div><button class="csend" type="button" aria-label="전송">' + SEND + '</button></div><div class="ctools"><span>claude · opus</span><span>컨텍스트 38%</span><span>샌드박스 켜짐</span></div>';
    shell.appendChild(comp);
    var ov = el("div", "ov"); ov.setAttribute("aria-label", "활동 배지 오버레이"); var clip = el("div", "ov-clip"); ov.appendChild(clip); shell.appendChild(ov);
    var g = el("div", "guides"); g.innerHTML = '<i data-t="좌 12px"></i><i class="r" data-t="우 12px"></i><b></b>'; shell.appendChild(g);
    wrap.appendChild(shell);
    var meas = el("div", "mk-meas"); wrap.appendChild(meas);
    stage.appendChild(wrap);
    var p = { mode: mode, wrap: wrap, cap: cap, shell: shell, convo: convo, conv: conv, comp: comp, ov: ov, clip: clip, g: g, meas: meas, chips: [], eff: mode };
    convo.addEventListener("scroll", function () { schedule(p); }, { passive: true });
    return p;
  }
  function effMode(p) {
    if (p.mode !== "C") return p.mode;
    var gutter = p.convo.offsetLeft;
    return gutter >= 150 ? "C" : st.cFb;
  }
  function buildChips(p) {
    p.clip.textContent = ""; p.chips = []; p.eff = effMode(p);
    var rows = p.conv.querySelectorAll("[data-edge]");
    rows.forEach(function (row) {
      var key = row.getAttribute("data-edge"), d = EDGE[key];
      var chip = p.eff === "A" ? chipA(d) : p.eff === "B" ? chipPlain(d, false) : chipPlain(d, true);
      wire(chip, key, row); p.clip.appendChild(chip);
      p.chips.push({ el: chip, row: row, anchor: row.matches(".msg") ? (row.querySelector(".bub") || row) : row });
    });
  }
  var rafs = new WeakMap();
  function schedule(p) { if (rafs.get(p)) return; rafs.set(p, requestAnimationFrame(function () { rafs.set(p, 0); position(p); })); }
  function position(p) {
    // read phase (no writes to convo): geometry only
    var sr = p.shell.getBoundingClientRect(), cr = p.convo.getBoundingClientRect();
    var top = cr.top - sr.top, h = cr.height, cl = cr.left - sr.left, crr = cr.right - sr.left;
    var reads = p.chips.map(function (c) { var r = c.anchor.getBoundingClientRect(); return { t: r.top - cr.top, l: r.left - sr.left, r: r.right - sr.left, w: c.el.offsetWidth }; });
    var cs = p.comp.getBoundingClientRect();
    // write phase: overlay + guides only
    p.clip.style.top = top + "px"; p.clip.style.height = h + "px";
    p.chips.forEach(function (c, i) {
      var m = reads[i], s = c.el.style;
      if (p.eff === "A") { s.left = "0px"; s.top = (m.t + 4) + "px"; }
      else if (p.eff === "B") {
        s.top = (m.t - 16) + "px";
        s.left = (st.bSide === "right" ? Math.min(m.r, crr) - 12 - m.w : Math.max(m.l, cl) + 12) + "px";
      } else { s.top = (m.t + 2) + "px"; s.left = Math.max(4, cl - 10 - m.w) + "px"; }
    });
    var gl = p.g.children; gl[0].style.left = (cl + 12) + "px"; gl[1].style.left = (crr - 12) + "px"; gl[2].style.top = (cs.top - sr.top) + "px";
    p.g.hidden = !st.guides;
  }

  // ---------- 0px proof: real DOM measurement with overlay ON vs OFF ----------
  function snap(p) { var out = []; p.shell.querySelectorAll("[data-probe]").forEach(function (n) { var r = n.getBoundingClientRect(); out.push([r.left, r.top, r.width, r.height]); }); out.push([p.convo.scrollWidth, p.convo.clientWidth, 0, 0]); return out; }
  function measure(p) {
    var was = p.ov.hasAttribute("data-off");
    p.ov.setAttribute("data-off", ""); var off = snap(p);
    p.ov.removeAttribute("data-off"); var on = snap(p);
    if (was) p.ov.setAttribute("data-off", "");
    var mx = 0; on.forEach(function (a, i) { a.forEach(function (v, j) { mx = Math.max(mx, Math.abs(v - off[i][j])); }); });
    var cs = getComputedStyle(p.conv), lead = p.conv.querySelector(".msg.fromlead"), usr = p.conv.querySelector(".msg.user");
    p.meas.innerHTML = "오버레이 ON↔OFF 실측 Δ <b>" + mx.toFixed(2) + "px</b> · " + off.length + "개 요소 · #convo padding " + cs.paddingLeft + "/" + cs.paddingRight +
      " · 리드 " + Math.round(lead.getBoundingClientRect().width) + "px · 유저 " + Math.round(usr.getBoundingClientRect().width) + "px (" + Math.round(usr.getBoundingClientRect().width / (p.conv.clientWidth - 24) * 1000) / 10 + "% / 86%)";
  }
  function caption(p) {
    var names = { A: "안 A · 좌측 경계 슬림 오버레이", B: "안 B · 턴 상단 테두리 플로팅 칩", C: "안 C · 하이브리드" };
    var sub = "";
    if (p.mode === "C") sub = p.eff === "C" ? "외곽 거터 " + p.convo.offsetLeft + "px 확보 → #convo 바깥에 라벨 칩" : "거터 " + p.convo.offsetLeft + "px 부족 → 안 " + p.eff + "로 클램프";
    else if (p.mode === "A") sub = "폭 " + st.aw + "px 탭 · 호버 시 확장";
    else sub = "top:-16px · 20px 칩 · " + (st.bSide === "right" ? "우측" : "좌측");
    p.cap.innerHTML = "<b></b><span></span>"; p.cap.firstChild.textContent = names[p.mode]; p.cap.lastChild.textContent = st.width + "px 창 · " + sub;
  }

  function render() {
    popHide(); stage.textContent = ""; panes = [];
    document.documentElement.style.setProperty("--a-w", st.aw + "px");
    var modes = st.opt === "ALL" ? ["A", "B", "C"] : [st.opt];
    modes.forEach(function (m) { panes.push(buildPane(m)); });
    panes.forEach(function (p) { buildChips(p); if (!st.badges) p.ov.setAttribute("data-off", ""); caption(p); position(p); });
    requestAnimationFrame(function () { panes.forEach(function (p) { position(p); measure(p); }); });
  }

  // ---------- controls ----------
  function seg(id, key, parse, after) {
    var box = document.getElementById(id);
    box.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      st[key] = parse ? parse(b.dataset.v) : b.dataset.v;
      box.querySelectorAll("button").forEach(function (x) { x.setAttribute("aria-pressed", String(x === b)); });
      if (after) after(); render();
    });
  }
  seg("s-opt", "opt", null, function () { document.getElementById("sub-b").hidden = !(st.opt === "B" || st.opt === "ALL"); document.getElementById("sub-c").hidden = !(st.opt === "C" || st.opt === "ALL"); document.getElementById("sub-a").hidden = !(st.opt === "A" || st.opt === "ALL"); });
  seg("s-w", "width", Number);
  seg("s-theme", "theme", null, function () { if (st.theme === "light") document.documentElement.setAttribute("data-theme", "light"); else document.documentElement.removeAttribute("data-theme"); });
  seg("s-badge", "badges", function (v) { return v === "on"; });
  seg("s-guide", "guides", function (v) { return v === "on"; });
  seg("s-bside", "bSide");
  seg("s-cfb", "cFb");
  seg("s-aw", "aw", Number);
  document.getElementById("sub-b").hidden = true; document.getElementById("sub-c").hidden = true;
  window.addEventListener("resize", function () { panes.forEach(schedule); });
  render();
  // Optional deep link, e.g. index.html#opt=ALL&w=1100&theme=light
  (location.hash || "").slice(1).split("&").forEach(function (kv) {
    var p = kv.split("="), map = { opt: "s-opt", w: "s-w", theme: "s-theme", badge: "s-badge", b: "s-bside", cfb: "s-cfb", aw: "s-aw" };
    var box = map[p[0]] && document.getElementById(map[p[0]]); var btn = box && box.querySelector('button[data-v="' + p[1] + '"]');
    if (btn) btn.click();
  });
})();
