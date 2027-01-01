// Mockup shell: board canvas, toolbar, and wiring between MockApi and BoardDial.
(function () {
  var root = document.documentElement, bcol = document.getElementById("bcol");
  var data = null, cards = [], locked = false, pinBtn = document.getElementById("pin");
  var dial = window.BoardDial(document.querySelector(".dgrid"), {
    onPick: function (i) {
      var res = MockApi.pick(data.items, i); if (!res.ok) return;
      var n = cards[i]; locked = true;
      var top = n.offsetTop - bcol.offsetTop;
      bcol.scrollTop = res.data.align === "bottom" ? top + n.offsetHeight - bcol.clientHeight : top;
      n.classList.remove("flash"); void n.offsetWidth; n.classList.add("flash");
    },
    onUnpin: function () { pinBtn.setAttribute("aria-pressed", "false"); }
  });

  var TABLES = [
    [["검증 항목", "환경", "결과", "소요"], ["go test -run ^TestBoardDial", "darwin/arm64", "통과", "42.1s"], ["frontend build (100 bundles)", "linux/amd64", "통과", "3m 12s"], ["headless Playwright 앵커 회귀", "chromium-1255", "재시도 1", "58.7s"], ["typecheck + ratchet", "node 25.9", "통과", "21.4s"], ["-race 대상 테스트 묶음", "local pool", "통과", "6m 03s"]],
    [["표면", "예산", "현재", "여유"], ["첫 페인트 (보드 24장)", "120 ms", "87 ms", "+33 ms"], ["스크럽 프레임 정렬", "1 rAF/frame", "1", "0"], ["유휴 rAF", "0", "0", "0"], ["다이얼 DOM 노드", "≤ 120", "96", "24"]]
  ];
  function h(tag, cls, html) { var n = document.createElement(tag); if (cls) n.className = cls; if (html != null) n.innerHTML = html; return n; }
  function table(rows) {
    return "<table><thead><tr>" + rows[0].map(function (c) { return "<th>" + c + "</th>"; }).join("") + "</tr></thead><tbody>" +
      rows.slice(1).map(function (r) { return "<tr>" + r.map(function (c) { return "<td>" + c + "</td>"; }).join("") + "</tr>"; }).join("") + "</tbody></table>";
  }
  function card(it, i) {
    var s = h("section", "card" + (it.state === "closed" ? " closed" : ""));
    var head = h("div", "tbar"), name = h("h3", "tname"); name.textContent = it.title; head.appendChild(name);
    if (it.openAsks) head.appendChild(h("span", "chip ask", "미결 " + it.openAsks));
    head.appendChild(h("span", "chip", it.type === "card" ? it.kind : it.state));
    s.appendChild(head);
    s.appendChild(h("div", "", "현재 상태: <code>dashboard-board-dial.js</code>의 창 계산과 앵커 정렬을 확인했고, 오른쪽 끝 열까지 본문이 채워진 상태에서 글자 대비를 비교합니다 <span class='chip ok'>GREEN</span> <span class='chip fail'>회귀 1건</span>"));
    if (it.state === "closed") return s;
    if (i % 2 === 0) s.appendChild(h("div", "metrics", "<div class='metric'><b>87ms</b><span>첫 페인트</span></div><div class='metric'><b>18/24</b><span>다이얼 창</span></div><div class='metric'><b>+12</b><span>미로드 종료</span></div><div class='metric'><b>99.2%</b><span>테스트 통과율</span></div>"));
    s.appendChild(h("div", "", table(TABLES[i % TABLES.length])));
    if (it.openAsks) s.appendChild(h("div", "askcard", "<b>결정 필요 — 펼침 목록의 밀도를 어느 쪽으로 할까요?</b><div class='opts'><span>A 엣지 페이드</span><span>B 글래스 윙</span><span>C 초슬림 (권장 여부는 비교 후)</span></div>"));
    return s;
  }
  function render() {
    bcol.textContent = ""; cards = [];
    var lastClosed = data.items.map(function (x) { return x.state; }).lastIndexOf("closed");
    data.items.forEach(function (it, i) {
      var n = card(it, i); cards.push(n); bcol.appendChild(n);
      if (i === lastClosed && data.closedMore) bcol.appendChild(h("button", "closed-more", "닫힌 주제 더 보기 (" + data.closedMore + ")"));
    });
  }
  function load() {
    dial.clear(); bcol.innerHTML = "<div class='state-msg' role='status'>보드를 불러오는 중…</div>";
    MockApi.getBoard().then(function (res) {
      if (!res.ok) {
        bcol.innerHTML = "<div class='state-msg' role='alert'></div>";
        bcol.firstChild.textContent = res.error.message + " (" + res.error.code + ") ";
        var retry = h("button", "mk-btn", "다시 시도"); retry.onclick = load; bcol.firstChild.appendChild(retry);
        return;
      }
      data = res.data; render();
      var start = data.items.findIndex(function (x) { return x.id === "o6"; });
      dial.set(data, start); locked = true; bcol.scrollTop = cards[start].offsetTop - bcol.offsetTop;
    });
  }
  // Scroll sync only follows user scrolling; a pick keeps its own highlight.
  ["wheel", "pointerdown", "touchstart"].forEach(function (t) { bcol.addEventListener(t, function () { locked = false; }, { passive: true }); });
  bcol.addEventListener("scroll", function () {
    if (locked || !cards.length) return;
    var line = bcol.scrollTop + bcol.offsetTop + bcol.clientHeight * 0.35, idx = 0;
    for (var i = 0; i < cards.length; i++) if (cards[i].offsetTop <= line) idx = i;
    dial.follow(idx);
  });

  function press(seg, value) { seg.querySelectorAll("button").forEach(function (b) { b.setAttribute("aria-pressed", String(b.dataset.v === value)); }); }
  var optSeg = document.getElementById("opts"), themeSeg = document.getElementById("theme");
  var NOTES = { a: "A: 테두리 없는 우→좌 페이드. 읽기 영역 280px, 약 350px에서 소멸.", b: "B: 블러 + --hud-glass. 310px, 상태/미결/종료 칩.", c: "C: 26px 행 + 묶음 표지. 순서는 다이얼 점과 동일." };
  function setOption(o) { root.dataset.option = o; press(optSeg, o); document.getElementById("note").textContent = NOTES[o]; dial.option(o); }
  optSeg.addEventListener("click", function (e) { if (e.target.dataset.v) setOption(e.target.dataset.v); });
  themeSeg.addEventListener("click", function (e) { var v = e.target.dataset.v; if (v) { root.dataset.theme = v; press(themeSeg, v); } });
  pinBtn.addEventListener("click", function () { var on = pinBtn.getAttribute("aria-pressed") !== "true"; pinBtn.setAttribute("aria-pressed", String(on)); dial.pin(on); });
  document.getElementById("fail").addEventListener("click", function () { MockApi.failNextLoad(); load(); });

  setOption("a"); press(themeSeg, root.dataset.theme); load();
})();
