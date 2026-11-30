/* app.js — Interactive 4-Variant Token Cumulative Usage Mockup + Plan Usage Header Radio Switcher */
(function (window, document) {
  "use strict";

  var D = window.TokenMatrixMockData;
  var SVGNS = "http://www.w3.org/2000/svg";

  var VARIANT_META = {
    A: { label: "시안 A", title: "매트릭스 + 요약 스트립", desc: "KPI 4종 요약 + 5하네스 × 4구간(3H·24H·7D·35D) 매트릭스 · 행 확장 모델 상세" },
    B: { label: "시안 B", title: "누적 스택 타임라인 + 비중 보드", desc: "하네스별/토큰유형별 전환 스택 바 차트 + 툴팁 + 비중 보드 & 3H 스파크라인" },
    C: { label: "시안 C", title: "35일×시간대 밀도 히트맵 + 카드", desc: "실제 1H×35D(840버킷) 활동 히트맵 + 일별 드릴다운 + 5하네스 3H·7D 비교 카드" },
    D: { label: "시안 D", title: "밀집 텔레메트리 테이블 (Pro Compact)", desc: "슬림 7D 리본 + 빠른 기간 전환(3H·24H·7D·35D) + 정렬·확장형 텔레메트리 테이블" }
  };

  var TOKEN_TYPES = [
    { key: "cacheRead",  label: "캐시 읽기", colorVar: "--tm-cr" },
    { key: "cacheWrite", label: "캐시 쓰기", colorVar: "--tm-cw" },
    { key: "input",      label: "입력",     colorVar: "--tm-in" },
    { key: "output",     label: "출력",     colorVar: "--tm-out" }
  ];

  var state = {
    headerMode: "tokens", // "tokens" (default) | "progress" | "timeline"
    variant: "A",         // "A" | "B" | "C" | "D"
    widthMode: "wide",    // "wide" | "compact"
    legendOpen: false,

    // Variant A
    vaExpanded: { claude: true },

    // Variant B
    vbStackBy: "harness", // "harness" | "type"
    vbGranularity: "daily", // "daily" | "3h" | "hourly"
    vbDimKey: null,

    // Variant C
    vcHarness: "all",     // "all" | harness id
    vcMetric: "total",    // "total" | "output" | "cacheRead"
    vcPinnedDay: 34,      // default today (day 34)

    // Variant D
    vdRange: "7d",        // "3h" | "24h" | "7d" | "35d"
    vdExpandModels: true,
    vdShowZero: true,
    vdSortCol: "total",   // "total" | "input" | "output" | "cacheRead" | "cacheWrite"
    vdSortDir: "desc"
  };

  /* ---- Helpers ---- */
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }

  function svgEl(tag, attrs, text) {
    var n = document.createElementNS(SVGNS, tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        n.setAttribute(k, String(attrs[k]));
      });
    }
    if (text !== undefined) n.textContent = text;
    return n;
  }

  function fmtTok(n) {
    var v = Math.round(Number(n) || 0);
    if (v <= 0) return "0";
    if (v < 1000) return String(v);
    if (v < 999500) {
      var k = v / 1000;
      return (k >= 100 ? Math.round(k) : k.toFixed(1).replace(/\.0$/, "")) + "K";
    }
    if (v < 999500000) {
      var m = v / 1e6;
      return (m >= 100 ? Math.round(m) : m.toFixed(1).replace(/\.0$/, "")) + "M";
    }
    return (v / 1e9).toFixed(2).replace(/\.?0+$/, "") + "B";
  }

  function fmtExact(n) {
    return Math.round(Number(n) || 0).toLocaleString("ko-KR");
  }

  function cacheHitPct(tot) {
    if (!tot) return null;
    var cr = Number(tot.cacheRead) || 0;
    var denom = cr + (Number(tot.cacheWrite) || 0) + (Number(tot.input) || 0);
    if (denom <= 0) return null;
    return Math.round((cr / denom) * 1000) / 10;
  }

  function fmtKstDate(ms) {
    var d = new Date(ms + 9 * D.HOUR_MS);
    return (d.getUTCMonth() + 1) + "/" + d.getUTCDate();
  }

  function fmtKstDateLong(ms) {
    var d = new Date(ms + 9 * D.HOUR_MS);
    var wk = ["일", "월", "화", "수", "목", "금", "토"][d.getUTCDay()];
    return (d.getUTCMonth() + 1) + "월 " + d.getUTCDate() + "일 (" + wk + ")";
  }

  function pad2(n) { return n < 10 ? "0" + n : String(n); }

  function harnessBadge(hDef, small) {
    var b = el("span", "up-hb" + (small ? " sm" : ""), hDef.badge);
    b.setAttribute("data-k", hDef.id);
    return b;
  }

  function harnessById(id) {
    for (var i = 0; i < D.HARNESSES.length; i++) {
      if (D.HARNESSES[i].id === id) return D.HARNESSES[i];
    }
    return D.HARNESSES[0];
  }

  function rangeBounds(key) {
    var end = D.NOW_MS;
    if (key === "3h")  return { start: end - 3 * D.HOUR_MS,  end: end, label: "최근 3시간" };
    if (key === "24h") return { start: end - 24 * D.HOUR_MS, end: end, label: "최근 24시간" };
    if (key === "7d")  return { start: end - 7 * D.DAY_MS,   end: end, label: "최근 7일" };
    return { start: end - 35 * D.DAY_MS, end: end, label: "전체 35일" };
  }

  function buildCompBar(tot) {
    var bar = el("div", "va-comp-bar");
    var sum = tot.total || 0;
    if (sum <= 0) return bar;
    TOKEN_TYPES.forEach(function (tt) {
      var val = Number(tot[tt.key]) || 0;
      if (val <= 0) return;
      var seg = el("span", "va-comp-seg");
      seg.style.width = ((val / sum) * 100).toFixed(2) + "%";
      seg.style.background = "var(" + tt.colorVar + ")";
      seg.title = tt.label + ": " + fmtTok(val) + " (" + ((val / sum) * 100).toFixed(1) + "%)";
      bar.appendChild(seg);
    });
    return bar;
  }

  function positionTip(tip, stageRect, clientX, clientY) {
    tip.hidden = false;
    var tw = tip.offsetWidth || 180;
    var th = tip.offsetHeight || 90;
    var x = clientX - stageRect.left + 14;
    var y = clientY - stageRect.top - th - 10;
    if (x + tw > stageRect.width - 6) x = clientX - stageRect.left - tw - 14;
    if (x < 6) x = 6;
    if (y < 6) y = clientY - stageRect.top + 16;
    tip.style.transform = "translate3d(" + Math.round(x) + "px," + Math.round(y) + "px,0)";
  }

  function fillTip(tip, title, rows, foot) {
    tip.textContent = "";
    tip.appendChild(el("div", "tm-tip-title", title));
    rows.forEach(function (r) {
      if (r.div) {
        tip.appendChild(el("div", "tm-tip-div"));
        return;
      }
      var row = el("div", "tm-tip-row");
      if (r.color) {
        var dot = el("span", "tm-tip-dot");
        dot.style.background = r.color;
        row.appendChild(dot);
      }
      row.appendChild(el("span", "tm-tip-lbl", r.label));
      row.appendChild(el("span", "tm-tip-val", r.value));
      tip.appendChild(row);
    });
    if (foot) tip.appendChild(el("div", "tm-tip-foot", foot));
  }

  /* ---- Plan Usage Lightweight Preview (진행률 % | 타임라인 · 간트) ---- */
  function renderPlanUsagePreview(scrollEl) {
    var isTimeline = state.headerMode === "timeline";
    var grid = el("div", "pu-grid");

    ["5시간 윈도우", "주간 (7일) 윈도우"].forEach(function (winTitle, idx) {
      var kindKey = idx === 0 ? "fiveH" : "sevenD";
      var card = el("div", "pu-card");
      var ch = el("div", "pu-card-h");
      ch.appendChild(el("span", "pu-card-t", winTitle));
      ch.appendChild(el("span", "pu-card-s", isTimeline ? "wall-clock · 리셋 간트" : "윈도우 경과 % → 사용 %"));
      card.appendChild(ch);

      if (!isTimeline) {
        var svg = svgEl("svg", { "class": "pu-svg", viewBox: "0 0 320 116" });
        svg.appendChild(svgEl("polygon", { points: "26,98 304,12 26,12", fill: "var(--wb-fail)", opacity: "0.06" }));
        [0, 50, 100].forEach(function (p) {
          var y = 98 - (p / 100) * 86;
          svg.appendChild(svgEl("line", { x1: 26, x2: 304, y1: y, y2: y, stroke: "var(--wb-line)", "stroke-width": 0.7 }));
          svg.appendChild(svgEl("text", { x: 22, y: y + 3, "text-anchor": "end", fill: "var(--wb-muted-fg)", "font-size": 9 }, p + "%"));
        });
        svg.appendChild(svgEl("line", { x1: 26, y1: 98, x2: 304, y2: 12, stroke: "var(--wb-muted-fg)", "stroke-width": 1.2, "stroke-dasharray": "4 4", opacity: "0.7" }));
        D.PLAN_PREVIEW.forEach(function (item) {
          var w = item[kindKey];
          var pts = w.curve.map(function (pt) {
            return (26 + (pt[0] / 100) * 278).toFixed(1) + "," + (98 - (pt[1] / 100) * 86).toFixed(1);
          }).join(" ");
          svg.appendChild(svgEl("polyline", { points: pts, fill: "none", stroke: item.color, "stroke-width": 2, "stroke-linecap": "round", "stroke-linejoin": "round" }));
          var last = w.curve[w.curve.length - 1];
          var lx = 26 + (last[0] / 100) * 278;
          var ly = 98 - (last[1] / 100) * 86;
          svg.appendChild(svgEl("circle", { cx: lx, cy: ly, r: 3.5, fill: item.color, stroke: "var(--wb-card)", "stroke-width": 1.5 }));
        });
        card.appendChild(svg);
      } else {
        var glist = el("div", "pu-gantt-list");
        D.PLAN_PREVIEW.forEach(function (item) {
          var w = item[kindKey];
          var gr = el("div", "pu-g-item");
          gr.appendChild(el("span", "dim", item.badge + " · " + w.pct + "%"));
          var track = el("div", "pu-g-track");
          var fill = el("div", "pu-g-fill");
          fill.style.width = w.pct + "%";
          fill.style.background = w.pct > w.elapsedPct ? "var(--wb-fail)" : item.color;
          track.appendChild(fill);
          var nowMark = el("div", "pu-g-now");
          nowMark.style.left = w.elapsedPct + "%";
          track.appendChild(nowMark);
          gr.appendChild(track);
          gr.appendChild(el("span", "mono dim", "↻ " + w.reset));
          glist.appendChild(gr);
        });
        card.appendChild(glist);
      }
      grid.appendChild(card);
    });
    scrollEl.appendChild(grid);

    var g1Head = el("div", "pu-grp-title");
    g1Head.appendChild(el("span", "pu-grp-n", "1"));
    g1Head.appendChild(el("span", "", "외부 CLI 하네스 플랜 · 슬롯"));
    g1Head.appendChild(el("span", "dim", "기존 진행률 % / 간트 뷰 미리보기 — 상단 '토큰 누적 사용량' 배지를 눌러 전환"));
    scrollEl.appendChild(g1Head);

    var rowsBox = el("div", "pu-rows");
    D.PLAN_PREVIEW.forEach(function (item) {
      var row = el("div", "pu-row");
      var idCell = el("div", "pu-row-id");
      var hb = el("span", "up-hb", item.badge);
      hb.setAttribute("data-k", item.k);
      idCell.appendChild(hb);
      idCell.appendChild(el("span", "pu-row-name", item.name));
      idCell.appendChild(el("span", "tm-pill pri", item.slot));
      row.appendChild(idCell);

      ["fiveH", "sevenD"].forEach(function (k, ki) {
        var w = item[k];
        var cell = el("div", "pu-cell");
        var top = el("div", "pu-cell-top");
        top.appendChild(el("span", "pu-cell-k", ki === 0 ? "5H" : "7D"));
        top.appendChild(el("span", "pu-cell-n", w.pct + "%"));
        var isOver = w.delta.charAt(0) === "+";
        top.appendChild(el("span", "pu-cell-d " + (isOver ? "fail-ink" : "ok-ink"), w.delta));
        top.appendChild(el("span", "pu-cell-r", "↻ " + w.reset));
        cell.appendChild(top);
        var bar = el("div", "pu-bar");
        var f = el("div", "pu-bar-f");
        f.style.width = w.pct + "%";
        f.style.background = item.color;
        bar.appendChild(f);
        var nw = el("div", "pu-bar-now");
        nw.style.left = w.elapsedPct + "%";
        bar.appendChild(nw);
        cell.appendChild(bar);
        row.appendChild(cell);
      });
      rowsBox.appendChild(row);
    });
    scrollEl.appendChild(rowsBox);
  }

  /* ================================================================
     VARIANT A — 매트릭스 + 요약 스트립
     ================================================================ */
  function renderVariantA(scrollEl) {
    var q3h  = D.queryRange(D.NOW_MS - 3 * D.HOUR_MS,  D.NOW_MS, "all");
    var q24h = D.queryRange(D.NOW_MS - 24 * D.HOUR_MS, D.NOW_MS, "all");
    var q7d  = D.queryRange(D.NOW_MS - 7 * D.DAY_MS,   D.NOW_MS, "all");
    var q35d = D.queryRange(D.NOW_MS - 35 * D.DAY_MS,  D.NOW_MS, "all");
    var weeksAll = D.get5WeekWindows("all");

    var hit35 = cacheHitPct(q35d.totals) || 0;
    var pace3hPerHr = q3h.totals.total / 3;
    var avg24hPerHr = q24h.totals.total / 24;
    var paceDeltaPct = avg24hPerHr > 0 ? Math.round(((pace3hPerHr - avg24hPerHr) / avg24hPerHr) * 100) : 0;

    // Top weekly harness
    var topH = D.HARNESSES[0];
    var top7d = 0;
    D.HARNESSES.forEach(function (h) {
      var t = q7d.byHarness[h.id].total;
      if (t > top7d) { top7d = t; topH = h; }
    });
    var topShare = q7d.totals.total > 0 ? ((top7d / q7d.totals.total) * 100).toFixed(1) : "0";

    // 1) KPI Summary Strip
    var kpis = el("div", "va-kpis");

    var k1 = el("div", "va-kpi");
    k1.appendChild(el("div", "va-kpi-lbl", "총 누적 토큰 (35일)"));
    k1.appendChild(el("div", "va-kpi-val", fmtTok(q35d.totals.total)));
    k1.appendChild(el("div", "va-kpi-sub", "입력 " + fmtTok(q35d.totals.input) + " · 출력 " + fmtTok(q35d.totals.output) + " · 캐시 " + fmtTok(q35d.totals.cacheRead + q35d.totals.cacheWrite)));
    kpis.appendChild(k1);

    var k2 = el("div", "va-kpi");
    var k2l = el("div", "va-kpi-lbl");
    k2l.appendChild(el("span", "", "전체 캐시 적중률"));
    k2l.appendChild(el("span", "tm-pill ok", "캐시 읽기 " + fmtTok(q35d.totals.cacheRead)));
    k2.appendChild(k2l);
    k2.appendChild(el("div", "va-kpi-val", hit35.toFixed(1) + "%"));
    var meter = el("div", "va-kpi-meter");
    var mFill = el("i");
    mFill.style.width = Math.min(100, hit35) + "%";
    meter.appendChild(mFill);
    k2.appendChild(meter);
    kpis.appendChild(k2);

    var k3 = el("div", "va-kpi");
    var k3l = el("div", "va-kpi-lbl");
    k3l.appendChild(el("span", "", "최근 3H 페이스"));
    k3l.appendChild(el("span", "tm-pill " + (paceDeltaPct >= 0 ? "up" : ""), (paceDeltaPct >= 0 ? "+" : "") + paceDeltaPct + "% vs 24H"));
    k3.appendChild(k3l);
    k3.appendChild(el("div", "va-kpi-val", fmtTok(q3h.totals.total)));
    k3.appendChild(el("div", "va-kpi-sub", "시간당 " + fmtTok(pace3hPerHr) + " · " + fmtExact(q3h.totals.turns) + "턴"));
    kpis.appendChild(k3);

    var k4 = el("div", "va-kpi");
    k4.appendChild(el("div", "va-kpi-lbl", "주간 최다 하네스 (7D)"));
    var k4v = el("div", "va-kpi-val");
    k4v.appendChild(harnessBadge(topH, false));
    k4v.appendChild(el("span", "", fmtTok(top7d)));
    k4.appendChild(k4v);
    k4.appendChild(el("div", "va-kpi-sub", topH.label + " · 7D 전체의 " + topShare + "% 차지"));
    kpis.appendChild(k4);

    scrollEl.appendChild(kpis);

    // 2) Matrix Panel
    var panel = el("div", "va-panel");
    var phd = el("div", "va-panel-hd");
    var pt = el("div", "va-panel-title");
    pt.appendChild(el("span", "", "하네스 × 기간 누적 매트릭스"));
    pt.appendChild(el("span", "dim", "행을 클릭해 모델별 세부 내역과 5주 추이 펼치기"));
    phd.appendChild(pt);

    var leg = el("div", "va-legend");
    TOKEN_TYPES.forEach(function (tt) {
      var li = el("span", "va-leg-item");
      var dot = el("span", "va-leg-dot");
      dot.style.background = "var(" + tt.colorVar + ")";
      li.appendChild(dot);
      li.appendChild(el("span", "", tt.label));
      leg.appendChild(li);
    });
    phd.appendChild(leg);
    panel.appendChild(phd);

    var twrap = el("div", "va-tbl-wrap");
    var tbl = el("table", "va-tbl");
    var thead = el("thead");
    var hr = el("tr");
    [
      { cls: "col-h", text: "하네스" },
      { cls: "", text: "3H" },
      { cls: "", text: "24H" },
      { cls: "is-hi-col", text: "7D (현재 주간)" },
      { cls: "", text: "35D 누적" },
      { cls: "col-comp", text: "토큰 구성 비율 (35D)" }
    ].forEach(function (c) {
      hr.appendChild(el("th", c.cls, c.text));
    });
    thead.appendChild(hr);
    tbl.appendChild(thead);

    var tbody = el("tbody");
    D.HARNESSES.forEach(function (hDef) {
      var t3h  = q3h.byHarness[hDef.id];
      var t24h = q24h.byHarness[hDef.id];
      var t7d  = q7d.byHarness[hDef.id];
      var t35d = q35d.byHarness[hDef.id];
      var isZero = t35d.total <= 0;
      var isOpen = !!state.vaExpanded[hDef.id];

      var tr = el("tr", "va-row" + (isOpen ? " is-open" : "") + (isZero ? " is-zero" : ""));
      tr.addEventListener("click", function () {
        state.vaExpanded[hDef.id] = !state.vaExpanded[hDef.id];
        renderBody();
      });

      var tdH = el("td", "col-h");
      var hcell = el("div", "va-hcell");
      var chev = svgEl("svg", { "class": "va-chev", viewBox: "0 0 16 16" });
      chev.appendChild(svgEl("path", { d: "M6 4l4 4-4 4", fill: "none", stroke: "currentColor", "stroke-width": 1.8, "stroke-linecap": "round", "stroke-linejoin": "round" }));
      hcell.appendChild(chev);
      hcell.appendChild(harnessBadge(hDef, false));
      var htxt = el("div");
      htxt.appendChild(el("div", "va-hname", hDef.label));
      htxt.appendChild(el("div", "va-hsub", isZero ? "기록된 사용량 없음" : hDef.subLabel));
      hcell.appendChild(htxt);
      tdH.appendChild(hcell);
      tr.appendChild(tdH);

      function numTd(tot, cls, totalGrand) {
        var td = el("td", cls);
        if (tot.total <= 0) {
          td.appendChild(el("div", "va-num-main dim", "—"));
          return td;
        }
        td.appendChild(el("div", "va-num-main", fmtTok(tot.total)));
        var share = totalGrand > 0 ? ((tot.total / totalGrand) * 100).toFixed(0) + "%" : "";
        td.appendChild(el("div", "va-num-sub", share + " · " + fmtExact(tot.turns) + "턴"));
        td.title = fmtExact(tot.total) + " 토큰";
        return td;
      }

      tr.appendChild(numTd(t3h, "", q3h.totals.total));
      tr.appendChild(numTd(t24h, "", q24h.totals.total));
      tr.appendChild(numTd(t7d, "is-hi-col", q7d.totals.total));
      tr.appendChild(numTd(t35d, "", q35d.totals.total));

      var tdComp = el("td", "col-comp");
      var compWrap = el("div", "va-comp-wrap");
      compWrap.appendChild(buildCompBar(t35d));
      var compMeta = el("div", "va-comp-meta");
      var hit = cacheHitPct(t35d);
      compMeta.appendChild(el("span", "", hit === null ? "비활성 (0)" : "캐시 적중 " + hit.toFixed(0) + "%"));
      compMeta.appendChild(el("span", "mono", isZero ? "0%" : ((t35d.total / q35d.totals.total) * 100).toFixed(1) + "% 비중"));
      compWrap.appendChild(compMeta);
      tdComp.appendChild(compWrap);
      tr.appendChild(tdComp);

      tbody.appendChild(tr);

      // Expanded detail row
      if (isOpen) {
        var dtr = el("tr", "va-detail-tr");
        var dtd = el("td");
        dtd.colSpan = 6;
        if (isZero) {
          dtd.appendChild(el("div", "va-detail-box", "최근 35일간 이 하네스에 기록된 토큰 버킷이 없습니다 (0 턴)."));
        } else {
          var box = el("div", "va-detail-box");
          var h35Models = D.queryRange(D.NOW_MS - 35 * D.DAY_MS, D.NOW_MS, hDef.id).models;
          var subTbl = el("table", "va-subtbl");
          var sh = el("thead");
          var shr = el("tr");
          ["모델 (35D)", "캐시 읽기", "캐시 쓰기", "입력", "출력", "합계"].forEach(function (t) {
            shr.appendChild(el("th", "", t));
          });
          sh.appendChild(shr);
          subTbl.appendChild(sh);
          var sb = el("tbody");
          h35Models.forEach(function (m) {
            var mr = el("tr");
            mr.appendChild(el("td", "", m.modelLabel));
            mr.appendChild(el("td", "", fmtTok(m.cacheRead)));
            mr.appendChild(el("td", "", fmtTok(m.cacheWrite)));
            mr.appendChild(el("td", "", fmtTok(m.input)));
            mr.appendChild(el("td", "", fmtTok(m.output)));
            mr.appendChild(el("td", "", fmtTok(m.total)));
            sb.appendChild(mr);
          });
          subTbl.appendChild(sb);
          box.appendChild(subTbl);

          // 5-week mini bars for this harness
          var wkCard = el("div", "va-weeks-card");
          var wkHead = el("div", "va-panel-hd");
          wkHead.appendChild(el("span", "va-hname", "5주 추이 (7D 리셋 기준)"));
          wkHead.appendChild(el("span", "tm-pill", hDef.resetAnchor === "seven_day" ? "7D 리셋" : "UTC 주간"));
          wkCard.appendChild(wkHead);
          var hWeeks = D.get5WeekWindows(hDef.id);
          var maxW = 1;
          hWeeks.forEach(function (w) { if (w.totals.total > maxW) maxW = w.totals.total; });
          var barsRow = el("div", "va-weeks-bars");
          hWeeks.forEach(function (w, wi) {
            var col = el("div", "va-wk-col");
            var fill = el("div", "va-wk-fill");
            var hPct = Math.max(8, Math.round((w.totals.total / maxW) * 38));
            fill.style.height = hPct + "px";
            fill.style.background = w.current ? "var(" + hDef.colorVar + ")" : "color-mix(in srgb, var(" + hDef.colorVar + ") 55%, var(--wb-muted))";
            fill.title = fmtTok(w.totals.total);
            col.appendChild(fill);
            col.appendChild(el("span", "va-wk-lbl", w.current ? "이번 주" : ("W-" + (4 - wi))));
            barsRow.appendChild(col);
          });
          wkCard.appendChild(barsRow);
          box.appendChild(wkCard);
          dtd.appendChild(box);
        }
        dtr.appendChild(dtd);
        tbody.appendChild(dtr);
      }
    });
    tbl.appendChild(tbody);

    var tfoot = el("tfoot");
    var ftr = el("tr", "va-tfoot");
    ftr.appendChild(el("td", "col-h", "전체 합계"));
    ftr.appendChild(el("td", "", fmtTok(q3h.totals.total)));
    ftr.appendChild(el("td", "", fmtTok(q24h.totals.total)));
    ftr.appendChild(el("td", "is-hi-col", fmtTok(q7d.totals.total)));
    ftr.appendChild(el("td", "", fmtTok(q35d.totals.total)));
    var fComp = el("td", "col-comp");
    fComp.appendChild(buildCompBar(q35d.totals));
    ftr.appendChild(fComp);
    tfoot.appendChild(ftr);
    tbl.appendChild(tfoot);

    twrap.appendChild(tbl);
    panel.appendChild(twrap);
    scrollEl.appendChild(panel);
  }

  /* ================================================================
     VARIANT B — 누적 스택 타임라인 + 하네스 비중 보드
     ================================================================ */
  function renderVariantB(scrollEl) {
    var hero = el("div", "vb-hero");
    var hhd = el("div", "vb-hero-hd");
    var titleBox = el("div", "vb-hero-title");
    var granDesc = state.vbGranularity === "daily" ? "최근 35일 일별 누적 막대" :
      (state.vbGranularity === "3h" ? "최근 7일 · 56 × 3시간 버킷" : "최근 7일 · 시간대별(00–23시 KST) 패턴");
    titleBox.appendChild(el("b", "", "토큰 누적 스택 타임라인"));
    titleBox.appendChild(el("span", "", granDesc + " · 막대에 마우스를 올려 상세 분포 확인"));
    hhd.appendChild(titleBox);

    var ctrls = el("div", "vb-ctrl-grp");

    // Stack mode toggle: 하네스별 vs 토큰 유형별
    var stackSeg = el("div", "tm-seg");
    [["harness", "하네스별"], ["type", "토큰 유형별"]].forEach(function (cfg) {
      var b = el("button", "tm-seg-btn" + (state.vbStackBy === cfg[0] ? " is-on" : ""), cfg[1]);
      b.type = "button";
      b.addEventListener("click", function () {
        if (state.vbStackBy === cfg[0]) return;
        state.vbStackBy = cfg[0];
        state.vbDimKey = null;
        renderBody();
      });
      stackSeg.appendChild(b);
    });
    ctrls.appendChild(stackSeg);

    // Granularity toggle
    var granSeg = el("div", "tm-seg");
    [["daily", "일별 35D"], ["3h", "3시간 7D"], ["hourly", "시간대 24H"]].forEach(function (cfg) {
      var b = el("button", "tm-seg-btn" + (state.vbGranularity === cfg[0] ? " is-on" : ""), cfg[1]);
      b.type = "button";
      b.addEventListener("click", function () {
        if (state.vbGranularity === cfg[0]) return;
        state.vbGranularity = cfg[0];
        renderBody();
      });
      granSeg.appendChild(b);
    });
    ctrls.appendChild(granSeg);
    hhd.appendChild(ctrls);
    hero.appendChild(hhd);

    // Series list depending on stackBy
    var seriesDefs = state.vbStackBy === "harness"
      ? D.HARNESSES.filter(function (h) { return h.id !== "pi-rpc"; }).map(function (h) {
          return { key: h.id, label: h.label, color: "var(" + h.colorVar + ")" };
        })
      : TOKEN_TYPES.map(function (t) {
          return { key: t.key, label: t.label, color: "var(" + t.colorVar + ")" };
        });

    var legRow = el("div", "vb-legend-row");
    var legLeft = el("div", "tm-chips");
    seriesDefs.forEach(function (sd) {
      var isPin = state.vbDimKey === sd.key;
      var isDim = state.vbDimKey && !isPin;
      var btn = el("button", "vb-leg-pill" + (isPin ? " is-pin" : "") + (isDim ? " is-dim" : ""));
      btn.type = "button";
      var dot = el("span", "tm-tip-dot");
      dot.style.background = sd.color;
      btn.appendChild(dot);
      btn.appendChild(el("span", "", sd.label));
      btn.addEventListener("click", function () {
        state.vbDimKey = state.vbDimKey === sd.key ? null : sd.key;
        renderBody();
      });
      legLeft.appendChild(btn);
    });
    legRow.appendChild(legLeft);
    legRow.appendChild(el("span", "dim", state.vbDimKey ? "항목 다시 클릭해 강조 해제" : "범례 클릭으로 단일 항목 강조"));
    hero.appendChild(legRow);

    // Build series data
    var bars = [];
    if (state.vbGranularity === "daily") {
      bars = D.getDailySeries("all").map(function (d) {
        return {
          label: fmtKstDate(d.startMs),
          title: fmtKstDateLong(d.startMs),
          totals: d.totals,
          byHarness: d.byHarness
        };
      });
    } else if (state.vbGranularity === "3h") {
      bars = D.get3hSeries("all").map(function (s) {
        var st = new Date(s.startMs + 9 * D.HOUR_MS);
        var en = new Date(s.endMs + 9 * D.HOUR_MS);
        var tLbl = (st.getUTCMonth() + 1) + "/" + st.getUTCDate() + " " + pad2(st.getUTCHours()) + ":00–" + pad2(en.getUTCHours()) + ":00";
        return {
          label: st.getUTCHours() === 0 ? fmtKstDate(s.startMs) : "",
          title: tLbl + " KST",
          totals: s.totals,
          byHarness: s.byHarness
        };
      });
    } else {
      bars = D.getHourlyProfile(7, "all").map(function (h) {
        return {
          label: h.hour % 3 === 0 ? pad2(h.hour) + "시" : "",
          title: pad2(h.hour) + ":00–" + pad2((h.hour + 1) % 24) + ":00 KST (최근 7일 합산)",
          totals: h.totals,
          byHarness: h.byHarness
        };
      });
    }

    var maxVal = 1;
    bars.forEach(function (b) {
      var v = state.vbDimKey
        ? (state.vbStackBy === "harness" ? (b.byHarness[state.vbDimKey] || 0) : (b.totals[state.vbDimKey] || 0))
        : b.totals.total;
      if (v > maxVal) maxVal = v;
    });

    // SVG chart
    var stage = el("div", "vb-chart-stage");
    var tip = el("div", "tm-tip");
    tip.hidden = true;

    var W = 940, H = 185, L = 46, R = 10, T = 12, B = 24;
    var plotW = W - L - R, plotH = H - T - B, yb = H - B;
    var svg = svgEl("svg", { "class": "vb-svg", viewBox: "0 0 " + W + " " + H });

    [0, 0.5, 1].forEach(function (ratio, gi) {
      var tv = maxVal * ratio;
      var gy = yb - ratio * plotH;
      svg.appendChild(svgEl("line", { "class": gi === 0 ? "vb-gl base" : "vb-gl", x1: L, x2: L + plotW, y1: gy, y2: gy }));
      svg.appendChild(svgEl("text", { "class": "vb-yl", x: L - 6, y: gy + 3, "text-anchor": "end" }, fmtTok(tv)));
    });

    var slotW = plotW / bars.length;
    var barW = Math.max(2, slotW - (bars.length > 40 ? 2 : 4));

    bars.forEach(function (b, bi) {
      var bx = L + bi * slotW + (slotW - barW) / 2;
      if (b.label && (state.vbGranularity !== "daily" || bi % 5 === 0 || bi === bars.length - 1)) {
        svg.appendChild(svgEl("text", { "class": "vb-xl", x: bx + barW / 2, y: H - 6, "text-anchor": "middle" }, b.label));
      }
      var curY = yb;
      seriesDefs.forEach(function (sd) {
        if (state.vbDimKey && state.vbDimKey !== sd.key) return;
        var val = state.vbStackBy === "harness" ? (b.byHarness[sd.key] || 0) : (b.totals[sd.key] || 0);
        if (val <= 0) return;
        var segH = Math.max(1.2, (val / maxVal) * plotH);
        var topY = Math.max(T, curY - segH);
        svg.appendChild(svgEl("rect", {
          x: bx.toFixed(1),
          y: topY.toFixed(1),
          width: barW.toFixed(1),
          height: Math.max(1, curY - topY).toFixed(1),
          rx: 1.5,
          fill: sd.color
        }));
        curY = topY;
      });
    });

    var hoverBand = svgEl("rect", { "class": "vb-hover-band", x: L, y: T, width: slotW, height: plotH, visibility: "hidden" });
    svg.appendChild(hoverBand);
    var hit = svgEl("rect", { x: L, y: T, width: plotW, height: plotH, fill: "transparent", style: "cursor:crosshair" });
    svg.appendChild(hit);
    stage.appendChild(svg);
    stage.appendChild(tip);

    hit.addEventListener("pointermove", function (ev) {
      var rect = svg.getBoundingClientRect();
      var scaleX = rect.width > 0 ? W / rect.width : 1;
      var px = (ev.clientX - rect.left) * scaleX;
      var idx = Math.floor((px - L) / slotW);
      if (idx < 0 || idx >= bars.length) {
        hoverBand.setAttribute("visibility", "hidden");
        tip.hidden = true;
        return;
      }
      var b = bars[idx];
      hoverBand.setAttribute("x", (L + idx * slotW).toFixed(1));
      hoverBand.setAttribute("visibility", "visible");

      var rows = seriesDefs.map(function (sd) {
        var v = state.vbStackBy === "harness" ? (b.byHarness[sd.key] || 0) : (b.totals[sd.key] || 0);
        return { color: sd.color, label: sd.label, value: fmtTok(v) };
      });
      rows.push({ div: true });
      rows.push({ label: "합계", value: fmtTok(b.totals.total) });
      var hitPct = cacheHitPct(b.totals);
      var foot = fmtExact(b.totals.turns) + "턴" + (hitPct !== null ? " · 캐시 적중 " + hitPct.toFixed(0) + "%" : "");
      fillTip(tip, b.title, rows, foot);
      positionTip(tip, stage.getBoundingClientRect(), ev.clientX, ev.clientY);
    });
    hit.addEventListener("pointerleave", function () {
      hoverBand.setAttribute("visibility", "hidden");
      tip.hidden = true;
    });

    hero.appendChild(stage);
    scrollEl.appendChild(hero);

    // Lower 2-column Board: Left = Share Bars (35D), Right = 3H Burn Sparklines
    var board = el("div", "vb-board");
    var q35d = D.queryRange(D.NOW_MS - 35 * D.DAY_MS, D.NOW_MS, "all");
    var q3h = D.queryRange(D.NOW_MS - 3 * D.HOUR_MS, D.NOW_MS, "all");
    var q24h = D.queryRange(D.NOW_MS - 24 * D.HOUR_MS, D.NOW_MS, "all");

    // Left Card: Share Board
    var shareCard = el("div", "vb-card");
    var sch = el("div", "vb-card-h");
    sch.appendChild(el("b", "", "하네스별 누적 비중 (35D)"));
    sch.appendChild(el("span", "mono", "총 " + fmtTok(q35d.totals.total)));
    shareCard.appendChild(sch);
    var slist = el("div", "vb-share-list");
    D.HARNESSES.forEach(function (hDef) {
      var t = q35d.byHarness[hDef.id];
      var pct = q35d.totals.total > 0 ? (t.total / q35d.totals.total) * 100 : 0;
      var hit = cacheHitPct(t);
      var srow = el("div", "vb-srow" + (t.total <= 0 ? " is-zero" : ""));
      var top = el("div", "vb-srow-top");
      top.appendChild(harnessBadge(hDef, true));
      top.appendChild(el("span", "vb-srow-name", hDef.label));
      if (hit !== null) top.appendChild(el("span", "tm-pill ok", "캐시 " + hit.toFixed(0) + "%"));
      var meta = el("span", "vb-srow-meta");
      meta.appendChild(el("span", "mono", t.total > 0 ? fmtTok(t.total) : "0"));
      meta.appendChild(el("span", "mono dim", pct.toFixed(1) + "%"));
      top.appendChild(meta);
      srow.appendChild(top);
      var track = el("div", "vb-srow-track");
      var fill = el("div", "vb-srow-fill");
      fill.style.width = Math.max(t.total > 0 ? 2 : 0, pct).toFixed(1) + "%";
      fill.style.background = "var(" + hDef.colorVar + ")";
      track.appendChild(fill);
      srow.appendChild(track);
      slist.appendChild(srow);
    });
    shareCard.appendChild(slist);
    board.appendChild(shareCard);

    // Right Card: 3H Burn Sparklines (last 24H = 8 x 3H buckets)
    var sparkCard = el("div", "vb-card");
    var spch = el("div", "vb-card-h");
    spch.appendChild(el("b", "", "최근 3H 버닝 페이스 (24H 스파크라인)"));
    spch.appendChild(el("span", "mono", "3H 합계 " + fmtTok(q3h.totals.total)));
    sparkCard.appendChild(spch);
    var splist = el("div", "vb-spark-list");
    var series3h = D.get3hSeries("all").slice(-8); // last 24h in 8 x 3h points
    D.HARNESSES.forEach(function (hDef) {
      var v3h = q3h.byHarness[hDef.id].total;
      var v24Avg3h = q24h.byHarness[hDef.id].total / 8;
      var delta = v24Avg3h > 0 ? Math.round(((v3h - v24Avg3h) / v24Avg3h) * 100) : null;
      var sprow = el("div", "vb-sprow" + (v3h <= 0 && v24Avg3h <= 0 ? " is-zero" : ""));
      var idBox = el("div", "pu-row-id");
      idBox.appendChild(harnessBadge(hDef, true));
      idBox.appendChild(el("span", "vb-srow-name", hDef.label));
      sprow.appendChild(idBox);

      // Sparkline SVG
      var spSvg = svgEl("svg", { "class": "vb-spark-svg", viewBox: "0 0 110 22" });
      var vals = series3h.map(function (s) { return s.byHarness[hDef.id] || 0; });
      var maxS = Math.max.apply(null, vals.concat([1]));
      if (v24Avg3h > 0) {
        var pts = vals.map(function (v, idx) {
          var x = 3 + (idx / 7) * 104;
          var y = 19 - (v / maxS) * 15;
          return x.toFixed(1) + "," + y.toFixed(1);
        }).join(" ");
        spSvg.appendChild(svgEl("polyline", { points: pts, fill: "none", stroke: "var(" + hDef.colorVar + ")", "stroke-width": 1.8, "stroke-linecap": "round", "stroke-linejoin": "round" }));
        var lastY = 19 - (vals[vals.length - 1] / maxS) * 15;
        spSvg.appendChild(svgEl("circle", { cx: 107, cy: lastY.toFixed(1), r: 2.5, fill: "var(" + hDef.colorVar + ")" }));
      } else {
        spSvg.appendChild(svgEl("line", { x1: 3, y1: 18, x2: 107, y2: 18, stroke: "var(--wb-line)", "stroke-dasharray": "2 2" }));
      }
      sprow.appendChild(spSvg);
      sprow.appendChild(el("span", "mono", v3h > 0 ? fmtTok(v3h) : "0"));
      sprow.appendChild(el("span", "mono " + (delta === null ? "dim" : (delta >= 0 ? "ok-ink" : "dim")),
        delta === null ? "—" : ((delta >= 0 ? "+" : "") + delta + "%")));
      splist.appendChild(sprow);
    });
    sparkCard.appendChild(splist);
    board.appendChild(sparkCard);

    scrollEl.appendChild(board);
  }

  /* ================================================================
     VARIANT C — 35일×시간대 밀도 히트맵 + 하네스 카드
     ================================================================ */
  function renderVariantC(scrollEl) {
    var panel = el("div", "vc-panel");
    var hd = el("div", "vc-hd");

    var chips = el("div", "tm-chips");
    var allBtn = el("button", "tm-chip" + (state.vcHarness === "all" ? " is-on" : ""), "전체 하네스");
    allBtn.type = "button";
    allBtn.addEventListener("click", function () { state.vcHarness = "all"; renderBody(); });
    chips.appendChild(allBtn);

    var q35All = D.queryRange(D.NOW_MS - 35 * D.DAY_MS, D.NOW_MS, "all");
    D.HARNESSES.forEach(function (hDef) {
      var zero = q35All.byHarness[hDef.id].total <= 0;
      var btn = el("button", "tm-chip" + (state.vcHarness === hDef.id ? " is-on" : "") + (zero ? " is-zero" : ""));
      btn.type = "button";
      btn.appendChild(harnessBadge(hDef, true));
      btn.appendChild(el("span", "", hDef.label));
      btn.addEventListener("click", function () { state.vcHarness = hDef.id; renderBody(); });
      chips.appendChild(btn);
    });
    hd.appendChild(chips);

    var ctrl = el("div", "vc-ctrl");
    var mSeg = el("div", "tm-seg");
    [["total", "총 토큰"], ["output", "출력량"], ["cacheRead", "캐시 읽기"]].forEach(function (cfg) {
      var b = el("button", "tm-seg-btn" + (state.vcMetric === cfg[0] ? " is-on" : ""), cfg[1]);
      b.type = "button";
      b.addEventListener("click", function () { state.vcMetric = cfg[0]; renderBody(); });
      mSeg.appendChild(b);
    });
    ctrl.appendChild(mSeg);

    var scaleColors = [
      "var(--wb-well)",
      "color-mix(in srgb, var(--wb-primary) 24%, var(--wb-well))",
      "color-mix(in srgb, var(--wb-primary) 48%, var(--wb-well))",
      "color-mix(in srgb, var(--wb-primary) 76%, var(--wb-well))",
      "var(--wb-hot)"
    ];
    var scale = el("div", "vc-scale");
    scale.appendChild(el("span", "", "적음"));
    scaleColors.forEach(function (c) {
      var sw = el("span", "vc-swatch");
      sw.style.background = c;
      scale.appendChild(sw);
    });
    scale.appendChild(el("span", "", "피크"));
    ctrl.appendChild(scale);
    hd.appendChild(ctrl);
    panel.appendChild(hd);

    // Compute cell metric & max across 35×24 grid
    function cellVal(cell) {
      var src = state.vcHarness === "all" ? cell.totals : (cell.byHarness[state.vcHarness] || { total: 0, output: 0, cacheRead: 0 });
      return Number(src[state.vcMetric]) || 0;
    }

    var maxCell = 1;
    D.hourlyGrid.forEach(function (dayRow) {
      dayRow.cells.forEach(function (c) {
        var v = cellVal(c);
        if (v > maxCell) maxCell = v;
      });
    });

    var hmWrap = el("div", "vc-hm-wrap");
    var tip = el("div", "tm-tip");
    tip.hidden = true;

    var outer = el("div", "vc-hm-grid-outer");
    var yAxis = el("div", "vc-hm-y");
    yAxis.appendChild(el("div", "vc-hm-ylbl", "")); // header spacer
    for (var yr = 0; yr < 24; yr++) {
      yAxis.appendChild(el("div", "vc-hm-ylbl", yr % 6 === 0 ? pad2(yr) + "h" : ""));
    }
    outer.appendChild(yAxis);

    var colsWrap = el("div", "vc-hm-cols");
    var xLabels = el("div", "vc-hm-xlabels");
    for (var di = 0; di < D.hourlyGrid.length; di++) {
      var lblTxt = (di % 7 === 0) ? fmtKstDate(D.hourlyGrid[di].dayStartMs) : (di === 34 ? "오늘" : "");
      xLabels.appendChild(el("div", "vc-hm-xlbl", lblTxt));
    }
    colsWrap.appendChild(xLabels);

    var matrix = el("div", "vc-hm-matrix");
    D.hourlyGrid.forEach(function (dayRow) {
      var dayCol = el("div", "vc-hm-day" + (state.vcPinnedDay === dayRow.dayIndex ? " is-pin" : ""));
      dayRow.cells.forEach(function (cell) {
        var v = cellVal(cell);
        var ratio = v > 0 ? v / maxCell : 0;
        var levelIdx = v <= 0 ? 0 : (ratio < 0.22 ? 1 : ratio < 0.48 ? 2 : ratio < 0.78 ? 3 : 4);
        var sq = el("div", "vc-hm-cell");
        sq.style.background = scaleColors[levelIdx];
        sq.addEventListener("pointerenter", function (ev) {
          var src = state.vcHarness === "all" ? cell.totals : cell.byHarness[state.vcHarness];
          var hit = cacheHitPct(src);
          var rows = [
            { color: "var(--tm-cr)", label: "캐시 읽기", value: fmtTok(src.cacheRead) },
            { color: "var(--tm-in)", label: "입력", value: fmtTok(src.input) },
            { color: "var(--tm-out)", label: "출력", value: fmtTok(src.output) },
            { div: true },
            { label: "합계", value: fmtTok(src.total) }
          ];
          var foot = fmtExact(src.turns) + "턴" + (hit !== null ? " · 캐시 적중 " + hit.toFixed(0) + "%" : "") + " · 클릭해 일자 고정";
          fillTip(tip, fmtKstDateLong(cell.bucketStart) + " " + pad2(cell.hourIndex) + ":00", rows, foot);
          positionTip(tip, hmWrap.getBoundingClientRect(), ev.clientX, ev.clientY);
        });
        sq.addEventListener("pointermove", function (ev) {
          if (!tip.hidden) positionTip(tip, hmWrap.getBoundingClientRect(), ev.clientX, ev.clientY);
        });
        sq.addEventListener("click", function () {
          state.vcPinnedDay = dayRow.dayIndex;
          renderBody();
        });
        dayCol.appendChild(sq);
      });
      matrix.appendChild(dayCol);
    });
    matrix.addEventListener("pointerleave", function () { tip.hidden = true; });
    colsWrap.appendChild(matrix);
    outer.appendChild(colsWrap);
    hmWrap.appendChild(outer);
    hmWrap.appendChild(tip);
    panel.appendChild(hmWrap);

    // Pinned Day Summary Strip
    var pinDay = D.hourlyGrid[state.vcPinnedDay] || D.hourlyGrid[34];
    var pinTot = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, total: 0 };
    var peakHr = 0, peakVal = 0;
    pinDay.cells.forEach(function (c) {
      var s = state.vcHarness === "all" ? c.totals : c.byHarness[state.vcHarness];
      pinTot.input += s.input;
      pinTot.output += s.output;
      pinTot.cacheRead += s.cacheRead;
      pinTot.cacheWrite += s.cacheWrite;
      pinTot.turns += s.turns;
      pinTot.total += s.total;
      if (s.total > peakVal) { peakVal = s.total; peakHr = c.hourIndex; }
    });
    var pinStrip = el("div", "vc-pin-strip");
    pinStrip.appendChild(el("span", "", "선택 일자: " + fmtKstDateLong(pinDay.dayStartMs) + (pinDay.dayIndex === 34 ? " (오늘)" : "")));
    pinStrip.appendChild(el("span", "mono", "일간 합계 " + fmtTok(pinTot.total) + " · " + fmtExact(pinTot.turns) + "턴 · 피크 " + pad2(peakHr) + ":00 (" + fmtTok(peakVal) + ")"));
    panel.appendChild(pinStrip);
    scrollEl.appendChild(panel);

    // 5-Harness Cards comparing 3H vs 7D & cache savings
    var q3h = D.queryRange(D.NOW_MS - 3 * D.HOUR_MS, D.NOW_MS, "all");
    var q7d = D.queryRange(D.NOW_MS - 7 * D.DAY_MS, D.NOW_MS, "all");
    var cards = el("div", "vc-cards");
    D.HARNESSES.forEach(function (hDef) {
      var t3 = q3h.byHarness[hDef.id];
      var t7 = q7d.byHarness[hDef.id];
      var isZero = t7.total <= 0 && t3.total <= 0;
      var isOn = state.vcHarness === hDef.id;
      var card = el("div", "vc-card" + (isOn ? " is-on" : "") + (isZero ? " is-zero" : ""));
      card.addEventListener("click", function () {
        state.vcHarness = (state.vcHarness === hDef.id) ? "all" : hDef.id;
        renderBody();
      });

      var chd = el("div", "vc-card-hd");
      var cname = el("div", "vc-card-name");
      cname.appendChild(harnessBadge(hDef, true));
      cname.appendChild(el("span", "", hDef.label));
      chd.appendChild(cname);
      var hit7 = cacheHitPct(t7);
      chd.appendChild(el("span", "tm-pill " + (hit7 !== null ? "ok" : ""), hit7 !== null ? "절감 " + hit7.toFixed(0) + "%" : "미사용"));
      card.appendChild(chd);

      var nums = el("div", "vc-card-nums");
      var m3 = el("div", "vc-card-metric");
      m3.appendChild(el("span", "", "3H 롤링"));
      m3.appendChild(el("b", "", t3.total > 0 ? fmtTok(t3.total) : "—"));
      nums.appendChild(m3);
      var m7 = el("div", "vc-card-metric");
      m7.appendChild(el("span", "", "7D 누적"));
      m7.appendChild(el("b", "", t7.total > 0 ? fmtTok(t7.total) : "—"));
      nums.appendChild(m7);
      card.appendChild(nums);

      var cbar = el("div", "vc-card-bar");
      if (t7.total > 0) {
        TOKEN_TYPES.forEach(function (tt) {
          var v = t7[tt.key] || 0;
          if (v <= 0) return;
          var seg = el("span", "va-comp-seg");
          seg.style.width = ((v / t7.total) * 100).toFixed(1) + "%";
          seg.style.background = "var(" + tt.colorVar + ")";
          cbar.appendChild(seg);
        });
      }
      card.appendChild(cbar);

      var cfoot = el("div", "vc-card-foot");
      cfoot.appendChild(el("span", "", hDef.models[0] ? hDef.models[0].label : "모델 없음"));
      cfoot.appendChild(el("span", "mono", t7.turns > 0 ? fmtExact(t7.turns) + "턴" : "0턴"));
      card.appendChild(cfoot);

      cards.appendChild(card);
    });
    scrollEl.appendChild(cards);
  }

  /* ================================================================
     VARIANT D — 밀집 텔레메트리 테이블 (Pro Compact)
     ================================================================ */
  function renderVariantD(scrollEl) {
    var bounds = rangeBounds(state.vdRange);
    var q = D.queryRange(bounds.start, bounds.end, "all");
    var q7d = D.queryRange(D.NOW_MS - 7 * D.DAY_MS, D.NOW_MS, "all");
    var daily7 = D.getDailySeries("all").slice(-7);

    // 1) Slim 7D Trend Ribbon
    var rib = el("div", "vd-ribbon");
    var ribL = el("div", "vd-rib-l");
    var r1 = el("div", "vd-rib-stat");
    r1.appendChild(el("span", "", bounds.label + " 합계"));
    r1.appendChild(el("b", "", fmtTok(q.totals.total)));
    ribL.appendChild(r1);

    var r2 = el("div", "vd-rib-stat");
    var hit = cacheHitPct(q.totals);
    r2.appendChild(el("span", "", "캐시 적중"));
    r2.appendChild(el("b", "ok-ink", hit !== null ? hit.toFixed(1) + "%" : "—"));
    ribL.appendChild(r2);

    var r3 = el("div", "vd-rib-stat");
    r3.appendChild(el("span", "", "총 턴수"));
    r3.appendChild(el("b", "", fmtExact(q.totals.turns)));
    ribL.appendChild(r3);

    var r4 = el("div", "vd-rib-stat");
    r4.appendChild(el("span", "", "활성 하네스"));
    var activeCount = D.HARNESSES.filter(function (h) { return q.byHarness[h.id].total > 0; }).length;
    r4.appendChild(el("b", "", activeCount + " / " + D.HARNESSES.length));
    ribL.appendChild(r4);
    rib.appendChild(ribL);

    var ribSpark = el("div", "vd-rib-spark");
    ribSpark.appendChild(el("span", "dim", "7D 추이 (" + fmtTok(q7d.totals.total) + ")"));
    var rSvg = svgEl("svg", { "class": "vd-rib-svg", viewBox: "0 0 128 22" });
    var maxD = 1;
    daily7.forEach(function (d) { if (d.totals.total > maxD) maxD = d.totals.total; });
    daily7.forEach(function (d, i) {
      var bh = Math.max(2, Math.round((d.totals.total / maxD) * 18));
      rSvg.appendChild(svgEl("rect", {
        x: i * 18 + 2,
        y: 20 - bh,
        width: 13,
        height: bh,
        rx: 2,
        fill: i === 6 ? "var(--wb-primary)" : "color-mix(in srgb, var(--wb-primary) 45%, var(--wb-muted))"
      }));
    });
    ribSpark.appendChild(rSvg);
    rib.appendChild(ribSpark);
    scrollEl.appendChild(rib);

    // 2) Quick Range Selector + Toolbar
    var toolbar = el("div", "vd-toolbar");
    var rSeg = el("div", "tm-seg");
    [["3h", "3H"], ["24h", "24H"], ["7d", "7D"], ["35d", "35D"]].forEach(function (cfg) {
      var b = el("button", "tm-seg-btn" + (state.vdRange === cfg[0] ? " is-on" : ""), cfg[1]);
      b.type = "button";
      b.addEventListener("click", function () { state.vdRange = cfg[0]; renderBody(); });
      rSeg.appendChild(b);
    });
    toolbar.appendChild(rSeg);

    var tRight = el("div", "vd-toolbar-r");
    var chkModel = el("label", "vd-chk");
    var inpModel = el("input");
    inpModel.type = "checkbox";
    inpModel.checked = state.vdExpandModels;
    inpModel.addEventListener("change", function () { state.vdExpandModels = !!inpModel.checked; renderBody(); });
    chkModel.appendChild(inpModel);
    chkModel.appendChild(el("span", "", "모델별 세부 행 펼치기"));
    tRight.appendChild(chkModel);

    var chkZero = el("label", "vd-chk");
    var inpZero = el("input");
    inpZero.type = "checkbox";
    inpZero.checked = state.vdShowZero;
    inpZero.addEventListener("change", function () { state.vdShowZero = !!inpZero.checked; renderBody(); });
    chkZero.appendChild(inpZero);
    chkZero.appendChild(el("span", "", "미사용(0) 하네스 표시"));
    tRight.appendChild(chkZero);

    toolbar.appendChild(tRight);
    scrollEl.appendChild(toolbar);

    // 3) Telemetry Table
    var twrap = el("div", "vd-tbl-wrap");
    var tbl = el("table", "vd-tbl");
    var thead = el("thead");
    var hr = el("tr");

    var cols = [
      { key: null, label: "하네스 / 모델", cls: "col-name" },
      { key: "input", label: "입력 (Input)", dot: "--tm-in" },
      { key: "output", label: "출력 (Output)", dot: "--tm-out" },
      { key: "cacheRead", label: "캐시 읽기 (Cache R)", dot: "--tm-cr" },
      { key: "cacheWrite", label: "캐시 쓰기 (Cache W)", dot: "--tm-cw" },
      { key: "total", label: "합계 (Total)" },
      { key: null, label: "비중 (Share)" },
      { key: null, label: "캐시 적중" }
    ];
    cols.forEach(function (c) {
      var th = el("th", c.cls || "");
      if (c.key) {
        var isSorted = state.vdSortCol === c.key;
        var sbtn = el("button", "vd-sort-btn" + (isSorted ? " is-on" : ""));
        sbtn.type = "button";
        if (c.dot) {
          var d = el("span", "tm-tip-dot");
          d.style.background = "var(" + c.dot + ")";
          sbtn.appendChild(d);
        }
        sbtn.appendChild(el("span", "", c.label + (isSorted ? (state.vdSortDir === "desc" ? " ↓" : " ↑") : "")));
        sbtn.addEventListener("click", function () {
          if (state.vdSortCol === c.key) state.vdSortDir = state.vdSortDir === "desc" ? "asc" : "desc";
          else { state.vdSortCol = c.key; state.vdSortDir = "desc"; }
          renderBody();
        });
        th.appendChild(sbtn);
      } else {
        th.textContent = c.label;
      }
      hr.appendChild(th);
    });
    thead.appendChild(hr);
    tbl.appendChild(thead);

    // Sort harnesses
    var list = D.HARNESSES.map(function (hDef) {
      return { def: hDef, tot: q.byHarness[hDef.id] };
    }).filter(function (item) {
      return state.vdShowZero || item.tot.total > 0;
    });
    list.sort(function (a, b) {
      var av = a.tot[state.vdSortCol] || 0;
      var bv = b.tot[state.vdSortCol] || 0;
      if (av === bv) return 0;
      return state.vdSortDir === "desc" ? (bv - av) : (av - bv);
    });

    var tbody = el("tbody");
    list.forEach(function (item) {
      var hDef = item.def;
      var tot = item.tot;
      var isZero = tot.total <= 0;
      var share = q.totals.total > 0 ? (tot.total / q.totals.total) * 100 : 0;
      var hitH = cacheHitPct(tot);

      var tr = el("tr", "vd-hrow" + (isZero ? " is-zero" : " is-clickable"));
      if (!isZero) {
        tr.addEventListener("click", function () {
          state.vdExpandModels = !state.vdExpandModels;
          renderBody();
        });
      }
      var tdName = el("td", "col-name");
      var nWrap = el("div", "pu-row-id");
      nWrap.appendChild(harnessBadge(hDef, true));
      nWrap.appendChild(el("span", "", hDef.label));
      if (isZero) nWrap.appendChild(el("span", "tm-pill", "미사용"));
      else nWrap.appendChild(el("span", "dim", fmtExact(tot.turns) + "턴"));
      tdName.appendChild(nWrap);
      tr.appendChild(tdName);

      function vCell(val) {
        var td = el("td", val <= 0 ? "dim" : "", val <= 0 ? "—" : fmtTok(val));
        if (val > 0) td.title = fmtExact(val);
        return td;
      }
      tr.appendChild(vCell(tot.input));
      tr.appendChild(vCell(tot.output));
      tr.appendChild(vCell(tot.cacheRead));
      tr.appendChild(vCell(tot.cacheWrite));
      tr.appendChild(vCell(tot.total));

      var tdShare = el("td");
      var shCell = el("div", "vd-share-cell");
      var sbar = el("span", "vd-share-bar");
      var sfill = el("i");
      sfill.style.width = share.toFixed(1) + "%";
      sfill.style.background = "var(" + hDef.colorVar + ")";
      sbar.appendChild(sfill);
      shCell.appendChild(sbar);
      shCell.appendChild(el("span", "", isZero ? "0.0%" : share.toFixed(1) + "%"));
      tdShare.appendChild(shCell);
      tr.appendChild(tdShare);

      tr.appendChild(el("td", hitH !== null ? "ok-ink" : "dim", hitH !== null ? hitH.toFixed(1) + "%" : "—"));
      tbody.appendChild(tr);

      if (state.vdExpandModels && !isZero) {
        var mRows = q.models.filter(function (m) { return m.harness === hDef.id; });
        mRows.forEach(function (mr) {
          var mtr = el("tr", "vd-mrow");
          mtr.appendChild(el("td", "col-name", "↳ " + mr.modelLabel));
          mtr.appendChild(vCell(mr.input));
          mtr.appendChild(vCell(mr.output));
          mtr.appendChild(vCell(mr.cacheRead));
          mtr.appendChild(vCell(mr.cacheWrite));
          mtr.appendChild(vCell(mr.total));
          var mShare = q.totals.total > 0 ? (mr.total / q.totals.total) * 100 : 0;
          mtr.appendChild(el("td", "", mShare.toFixed(1) + "%"));
          var mHit = cacheHitPct(mr);
          mtr.appendChild(el("td", "", mHit !== null ? mHit.toFixed(1) + "%" : "—"));
          tbody.appendChild(mtr);
        });
      }
    });
    tbl.appendChild(tbody);

    var tfoot = el("tfoot");
    var ftr = el("tr", "vd-tfoot");
    ftr.appendChild(el("td", "col-name", "전체 합계 (" + bounds.label + ")"));
    ftr.appendChild(el("td", "", fmtTok(q.totals.input)));
    ftr.appendChild(el("td", "", fmtTok(q.totals.output)));
    ftr.appendChild(el("td", "", fmtTok(q.totals.cacheRead)));
    ftr.appendChild(el("td", "", fmtTok(q.totals.cacheWrite)));
    ftr.appendChild(el("td", "", fmtTok(q.totals.total)));
    ftr.appendChild(el("td", "", "100.0%"));
    ftr.appendChild(el("td", "ok-ink", hit !== null ? hit.toFixed(1) + "%" : "—"));
    tfoot.appendChild(ftr);
    tbl.appendChild(tfoot);

    twrap.appendChild(tbl);
    scrollEl.appendChild(twrap);
  }

  /* ---- Header, Legend, Variant Switcher Sync ---- */
  function syncChrome() {
    // Variant bar
    var vBtns = document.querySelectorAll(".mk-vbtn");
    Array.prototype.forEach.call(vBtns, function (b) {
      var on = b.getAttribute("data-variant") === state.variant;
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    });
    var vDesc = document.getElementById("variantDesc");
    if (vDesc) {
      var meta = VARIANT_META[state.variant];
      vDesc.textContent = meta.title + " — " + meta.desc;
    }

    // Width mode
    var wBtns = document.querySelectorAll(".mk-wbtn");
    Array.prototype.forEach.call(wBtns, function (b) {
      var on = b.getAttribute("data-width") === state.widthMode;
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    });
    var pop = document.getElementById("usagePop");
    if (pop) pop.setAttribute("data-width", state.widthMode);

    // Popover header mutually exclusive radio behavior
    var axisBtns = document.querySelectorAll(".up-as-opt");
    Array.prototype.forEach.call(axisBtns, function (b) {
      var m = b.getAttribute("data-mode");
      var on = state.headerMode === m;
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-checked", String(on));
    });
    var tokBtn = document.getElementById("tokRadioBtn");
    if (tokBtn) {
      var tokOn = state.headerMode === "tokens";
      tokBtn.classList.toggle("is-on", tokOn);
      tokBtn.setAttribute("aria-checked", String(tokOn));
    }

    // Legend bar
    var legBox = document.getElementById("upLegend");
    var legBtn = document.getElementById("legendBtn");
    if (legBox && legBtn) {
      legBtn.setAttribute("aria-expanded", String(state.legendOpen));
      legBox.hidden = !state.legendOpen;
      if (state.legendOpen) {
        legBox.textContent = "";
        if (state.headerMode === "tokens") {
          TOKEN_TYPES.forEach(function (tt) {
            var it = el("span", "up-legend-item");
            var sw = el("span", "up-swatch");
            sw.style.background = "var(" + tt.colorVar + ")";
            it.appendChild(sw);
            it.appendChild(el("b", "", tt.label));
            it.appendChild(el("span", "", tt.key === "cacheRead" ? "프롬프트 캐시 히트 토큰" :
              tt.key === "cacheWrite" ? "캐시 생성·갱신 토큰" :
              tt.key === "input" ? "신규 비캐시 입력 토큰" : "모델 생성 출력 토큰"));
            legBox.appendChild(it);
          });
        } else {
          [
            ["이상적 소비선", "var(--wb-muted-fg)", "초기화 기간 대비 균등 사용 기준"],
            ["과소비 구간", "var(--wb-fail)", "경과율보다 사용률이 높은 구간"],
            ["현재 시점", "var(--wb-fg)", "현재 시각 마커"]
          ].forEach(function (row) {
            var it = el("span", "up-legend-item");
            var sw = el("span", "up-swatch");
            sw.style.background = row[1];
            it.appendChild(sw);
            it.appendChild(el("b", "", row[0]));
            it.appendChild(el("span", "", row[2]));
            legBox.appendChild(it);
          });
        }
      }
    }
  }

  function renderBody() {
    syncChrome();
    var scrollEl = document.getElementById("upScroll");
    if (!scrollEl) return;
    scrollEl.textContent = "";

    if (state.headerMode !== "tokens") {
      renderPlanUsagePreview(scrollEl);
      return;
    }
    if (state.variant === "A") renderVariantA(scrollEl);
    else if (state.variant === "B") renderVariantB(scrollEl);
    else if (state.variant === "C") renderVariantC(scrollEl);
    else renderVariantD(scrollEl);
  }

  function bindEvents() {
    Array.prototype.forEach.call(document.querySelectorAll(".mk-vbtn"), function (b) {
      b.addEventListener("click", function () {
        state.variant = b.getAttribute("data-variant");
        state.headerMode = "tokens";
        renderBody();
      });
    });
    Array.prototype.forEach.call(document.querySelectorAll(".mk-wbtn"), function (b) {
      b.addEventListener("click", function () {
        state.widthMode = b.getAttribute("data-width");
        syncChrome();
      });
    });
    Array.prototype.forEach.call(document.querySelectorAll(".up-as-opt"), function (b) {
      b.addEventListener("click", function () {
        state.headerMode = b.getAttribute("data-mode");
        renderBody();
      });
    });
    var tokBtn = document.getElementById("tokRadioBtn");
    if (tokBtn) {
      tokBtn.addEventListener("click", function () {
        state.headerMode = "tokens";
        renderBody();
      });
    }
    var legBtn = document.getElementById("legendBtn");
    if (legBtn) {
      legBtn.addEventListener("click", function () {
        state.legendOpen = !state.legendOpen;
        syncChrome();
      });
    }
    var refBtn = document.getElementById("refreshBtn");
    if (refBtn) {
      refBtn.addEventListener("click", function () {
        var txt = document.getElementById("syncTxt");
        if (txt) {
          txt.textContent = "동기화 중…";
          window.setTimeout(function () { txt.textContent = "방금 동기화"; }, 320);
        }
      });
    }
  }

  bindEvents();
  renderBody();
})(window, document);
