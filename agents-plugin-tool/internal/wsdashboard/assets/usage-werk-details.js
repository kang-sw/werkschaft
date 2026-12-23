    function computeWerkRightAxis(sc, yb, T) {
      var allBal = sc.bpts.slice();
      sc.topups.forEach(function (tu) { allBal.push(tu.after); });
      var minBal = Math.min.apply(null, allBal), maxBal = Math.max.apply(null, allBal), span = Math.max(1, maxBal - minBal);
      var pieces;
      if (werkAxis === "zero" || (minBal < 10 && sc.topups.length === 0)) {
        var s0 = werkNiceStep(Math.max(maxBal, 1) / 3);
        pieces = [{ lo: 0, hi: Math.max(s0, Math.ceil((maxBal * (werkAxis === "zero" ? 1.06 : 1.08)) / s0) * s0), st: s0 }];
      } else if (sc.topups.length === 1) {
        var tu0 = sc.topups[0], preVals = sc.bpts.slice(0, tu0.b + 1), postVals = [tu0.after].concat(sc.bpts.slice(tu0.b + 1));
        var loPre = Math.min.apply(null, preVals), hiPre = Math.max.apply(null, preVals);
        var loPost = Math.min.apply(null, postVals), hiPost = Math.max.apply(null, postVals);
        if (loPost - hiPre > span * 0.25) {
          var st1 = werkNiceStep(Math.max(1, hiPre - loPre) / 2), st2 = werkNiceStep(Math.max(1, hiPost - loPost) / 2);
          var p1lo = Math.max(0, Math.floor((loPre - Math.max(1, hiPre - loPre) * 0.18) / st1) * st1);
          var p1hi = Math.ceil((hiPre + Math.max(1, hiPre - loPre) * 0.14) / st1) * st1;
          var p2lo = Math.floor((loPost - Math.max(1, hiPost - loPost) * 0.18) / st2) * st2;
          var p2hi = Math.ceil((hiPost + Math.max(1, hiPost - loPost) * 0.15) / st2) * st2;
          if (p2lo > p1hi + 2) pieces = [{ lo: p1lo, hi: p1hi, st: st1 }, { lo: p2lo, hi: p2hi, st: st2 }];
        }
      }
      if (!pieces) {
        var st = werkNiceStep(span / 3.2);
        var yl = Math.floor((minBal - span * 0.22) / st) * st, yh = Math.ceil((maxBal + span * 0.16) / st) * st;
        if (yl <= 2) yl = 0;
        if (yh <= yl) yh = yl + st;
        pieces = [{ lo: yl, hi: yh, st: st }];
      }
      var G = 16, n = pieces.length, totSpan = 0;
      pieces.forEach(function (p) { totSpan += Math.max(1, p.hi - p.lo); });
      var zoomedBottom = (n === 1 && pieces[0].lo > 0) ? 18 : 0;
      var scale = Math.max(40, yb - T - zoomedBottom - G * (n - 1)) / Math.max(1, totSpan);
      var off = zoomedBottom, ps = [];
      pieces.forEach(function (p) { var h = Math.max(1, p.hi - p.lo) * scale; ps.push({ lo: p.lo, hi: p.hi, st: p.st, off: off, h: h }); off += h + G; });
      return {
        pieces: pieces, G: G, ps: ps, zoomedBottom: zoomedBottom,
        YR: function (v) {
          for (var pi = 0; pi < ps.length; pi++) {
            var p = ps[pi];
            if (v <= p.hi + 1e-9) {
              if (v >= p.lo - 1e-9 || pi === 0) return yb - p.off - (v - p.lo) * scale;
              var q = ps[pi - 1], y0 = yb - q.off - q.h, y1 = yb - p.off;
              return y0 + ((v - q.hi) / Math.max(1e-6, p.lo - q.hi)) * (y1 - y0);
            }
          }
          var z = ps[ps.length - 1];
          return yb - z.off - (v - z.lo) * scale;
        }
      };
    }

    function renderWerkTab1Chart(bodyEl, panelEl, tipEl, sc) {
      bodyEl.textContent = "";
      var hasBars = sc.models.length > 0 && (werkMetric === "cost" ? sc.weeklyCost > 0 : sc.weeklyTok > 0);
      var hasCurve = sc.hasLiveBalance && Array.isArray(sc.bpts);
      if (!hasBars && !hasCurve) {
        bodyEl.appendChild(el("div", "up-w-empty", werkEmptyLabel(sc)));
        return { applyModelHi: function () {} };
      }
      var W = Math.max(240, Math.round(bodyEl.clientWidth || 340)), H = W < 360 ? 188 : 182;
      var L = werkMetric === "cost" ? 36 : 40, R = hasCurve ? 50 : 12, T = 22, B = 28, yb = H - B;
      var plotW = Math.max(100, W - L - R), spanMs = Math.max(1, sc.windowEnd - sc.windowStart);
      var Xt = function (ts) { return L + ((ts - sc.windowStart) / spanMs) * plotW; };
      var Xb = function (idx) { return Xt(sc.windowStart + idx * sc.bucketMs); };
      var maxBarW = Math.min(26, (plotW / 7) * 0.56);

      var dayTotals = werkMetric === "cost" ? sc.dayCostTot : sc.dayTokTot;
      var maxDay = Math.max.apply(null, dayTotals.concat([0])), floorDay = Math.max(maxDay, werkMetric === "cost" ? 3e-4 : 1);
      var leftStep = werkNiceStep((floorDay * 1.18) / 3);
      var leftMax = Math.max(leftStep, Math.ceil((floorDay * 1.12) / leftStep) * leftStep);
      var YL = function (v) { return yb - (v / leftMax) * (yb - T); };
      var fmtLeft = function (v, axis) { return v === 0 ? "0" : (werkMetric === "cost" ? (axis ? werkAxisUsd(v, leftStep) : werkUsd(v)) : werkTok(v)); };

      var col = werkCurveColor(sc), lay = hasCurve ? computeWerkRightAxis(sc, yb, T) : null, YR = lay ? lay.YR : null;
      var stage = el("div", "up-w-stage");
      var svg = svgNode("svg", { "class": "up-w-svg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": t("werkT1Title") });
      var cid = makeWerkClip(svg, "wt1_", L, T, plotW, yb);

      svg.appendChild(svgNode("text", { "class": "up-w-ax-hdr", x: L - 6, y: 10, "text-anchor": "end" }, werkMetric === "cost" ? t("werkT1AxisLCost") : t("werkT1AxisLTok")));
      svg.appendChild(svgNode("text", { "class": "up-w-xl-now", x: W - R - 3, y: 10, "text-anchor": "end" }, "\u25cf " + t("now")));
      if (hasCurve) svg.appendChild(svgNode("text", { "class": "up-w-ax-hdr", x: W - R + 8, y: 10, "text-anchor": "start", style: "fill:" + col }, t("werkT1AxisR")));

      for (var lv = 0; lv <= leftMax + leftStep * 1e-6; lv += leftStep) {
        var ylv = YL(lv);
        svg.appendChild(svgNode("line", { "class": "up-w-gl", x1: L, x2: W - R, y1: ylv, y2: ylv }));
        svg.appendChild(svgNode("text", { x: L - 6, y: ylv + 3, "text-anchor": "end" }, fmtLeft(lv, true)));
      }

      var rx = W - R;
      if (hasCurve) {
        svg.appendChild(svgNode("line", { "class": "up-w-ax-line", x1: rx, x2: rx, y1: T - 2, y2: yb }));
        var zoomedSingle = lay.pieces.length === 1 && lay.pieces[0].lo > 0, breakY = yb - 9, placedY = [];
        lay.pieces.forEach(function (tp) {
          for (var rv = Math.ceil(tp.lo / tp.st - 1e-9) * tp.st; rv <= tp.hi + tp.st * 1e-6; rv += tp.st) {
            var yr = YR(rv);
            if (yr < T - 2 || yr > yb + 2 || (zoomedSingle && Math.abs(yr - breakY) < 15)) continue;
            if (placedY.some(function (py) { return Math.abs(py - yr) < 14; })) continue;
            placedY.push(yr);
            svg.appendChild(svgNode("line", { x1: rx, x2: rx + 3, y1: yr, y2: yr, stroke: "var(--wb-muted-fg)", "stroke-width": 1, opacity: 0.6 }));
            svg.appendChild(svgNode("text", { "class": "up-w-ax-r", x: rx + 7, y: yr + 3, "text-anchor": "start" }, werkUsd(rv, tp.st % 1 === 0 ? 0 : 1)));
          }
        });
        if (zoomedSingle) {
          svg.appendChild(svgNode("line", { x1: L, x2: rx, y1: yb - lay.zoomedBottom, y2: yb - lay.zoomedBottom, stroke: "var(--wb-line)", "stroke-width": 0.7, "stroke-dasharray": "2 3", opacity: 0.55 }));
          svg.appendChild(svgNode("path", { d: "M" + (rx - 4) + " " + (breakY + 2) + "L" + (rx - 1) + " " + (breakY - 2) + "L" + (rx + 2) + " " + (breakY + 3) + "L" + (rx + 5) + " " + (breakY - 1), fill: "none", stroke: "var(--wb-warn)", "stroke-width": 1.6, "stroke-linecap": "round", "stroke-linejoin": "round" }));
          svg.appendChild(svgNode("text", { "class": "up-w-cap", x: rx + 8, y: breakY + 3, "text-anchor": "start" }, "\u2248 " + werkUsd(lay.pieces[0].lo, 0) + "~"));
        } else if (lay.ps.length > 1) {
          for (var gi = 1; gi < lay.ps.length; gi++) {
            var gy = yb - lay.ps[gi].off;
            svg.appendChild(svgNode("rect", { x: L, y: gy, width: plotW, height: lay.G, fill: "var(--up-tone-a)", opacity: 0.85 }));
            [gy, gy + lay.G].forEach(function (yy) { svg.appendChild(svgNode("line", { x1: L, x2: rx, y1: yy, y2: yy, stroke: "var(--wb-line)", "stroke-width": 0.8, "stroke-dasharray": "2 3" })); });
            svg.appendChild(svgNode("path", { d: "M" + (rx - 4) + " " + (gy + 6) + "L" + (rx - 1) + " " + (gy + 2) + "L" + (rx + 2) + " " + (gy + 8) + "L" + (rx + 5) + " " + (gy + 4), fill: "none", stroke: "var(--wb-warn)", "stroke-width": 1.6, "stroke-linecap": "round", "stroke-linejoin": "round" }));
            svg.appendChild(svgNode("text", { "class": "up-w-cap", x: L + 6, y: gy + lay.G / 2 + 3 }, t("werkT1SkipRange", werkUsd(lay.ps[gi - 1].hi, 0), werkUsd(lay.ps[gi].lo, 0))));
          }
        } else if (!placedY.some(function (py) { return Math.abs(py - yb) < 10; })) {
          svg.appendChild(svgNode("text", { "class": "up-w-ax-r", x: rx + 7, y: yb + 3, "text-anchor": "start" }, "$0"));
        }
      }

      var plotG = svgNode("g", { "clip-path": "url(#" + cid + "c)" }), barSegs = [];
      svg.appendChild(plotG);
      if (hasBars) {
        for (var d = 0; d < sc.days.length; d++) {
          var dd = sc.days[d], xL = Xt(dd.visStart), xR = Xt(dd.visEnd);
          var bw = Math.max(2, Math.min(maxBarW, (xR - xL) * 0.72));
          var x0 = Math.max(L, Math.min(L + plotW - bw, (xL + xR) / 2 - bw / 2)), acc = 0;
          sc.models.forEach(function (M, m) {
            var vv = werkMetric === "cost" ? sc.perDay[d][m] : sc.dtok[d][m];
            if (vv <= 0) return;
            var y1 = YL(acc), y2 = YL(acc + vv);
            acc += vv;
            var seg = svgNode("rect", { "class": "up-w-bar", x: x0.toFixed(1), y: y2.toFixed(1), width: bw.toFixed(1), height: Math.max(0.8, y1 - y2).toFixed(1), rx: 1.5, fill: "var(--" + M.k + ")", opacity: 0.48, "data-m": m, "data-d": d });
            barSegs.push(seg);
            plotG.appendChild(seg);
          });
        }
      }

      if (hasCurve) {
        var buildPath = function (fromIdx, toIdx, startVal) {
          var cmds = [];
          for (var i = fromIdx; i <= toIdx; i++) cmds.push((i === fromIdx ? "M" : "L") + Xb(i).toFixed(1) + " " + YR((i === fromIdx && startVal !== undefined) ? startVal : sc.bpts[i]).toFixed(1));
          return cmds.join("");
        };
        var paths = [], curStart = 0, curStartVal = undefined;
        sc.topups.forEach(function (tu) { paths.push(buildPath(curStart, tu.b, curStartVal)); curStart = tu.b; curStartVal = tu.after; });
        paths.push(buildPath(curStart, 56, curStartVal));
        paths.forEach(function (dStr) {
          plotG.appendChild(svgNode("path", { d: dStr, fill: "none", stroke: "var(--up-tone-a)", "stroke-width": 4.6, "stroke-linejoin": "round", "stroke-linecap": "round" }));
          plotG.appendChild(svgNode("path", { d: dStr, fill: "none", stroke: col, "stroke-width": 2.2, "stroke-linejoin": "round", "stroke-linecap": "round" }));
        });
        sc.topups.forEach(function (tu) {
          var tx = Xb(tu.b), ty0 = YR(tu.before), ty1 = YR(tu.after), lblLeft = tx - L > 90;
          plotG.appendChild(svgNode("line", { x1: tx, x2: tx, y1: ty0, y2: ty1, stroke: "var(--up-tone-a)", "stroke-width": 4.4 }));
          plotG.appendChild(svgNode("line", { x1: tx, x2: tx, y1: ty0, y2: ty1, stroke: "var(--wb-ok)", "stroke-width": 2.1, "stroke-linecap": "round" }));
          plotG.appendChild(svgNode("path", { d: "M" + (tx - 3.5) + " " + (ty1 + 5) + "L" + tx + " " + (ty1 + 0.5) + "L" + (tx + 3.5) + " " + (ty1 + 5), fill: "none", stroke: "var(--wb-ok)", "stroke-width": 2, "stroke-linecap": "round", "stroke-linejoin": "round" }));
          svg.appendChild(svgNode("text", { "class": "up-w-up", x: tx + (lblLeft ? -6 : 6), y: Math.min(ty0 - 6, ty1 + 14), "text-anchor": lblLeft ? "end" : "start" }, t("werkT1TopupLbl", werkUsd(tu.amt, 0))));
        });
        var liveX = Xb(56), liveY = YR(sc.balance);
        svg.appendChild(svgNode("circle", { cx: liveX, cy: liveY, r: 6.5, fill: col, opacity: 0.22 }));
        svg.appendChild(svgNode("circle", { cx: liveX, cy: liveY, r: 4, fill: col, stroke: "var(--up-tone-a)", "stroke-width": 1.8 }));
      }
      drawWerkXAxis(svg, L, yb, plotW, sc, Xt);

      var crs = el("div", "up-w-crs"), cdot = el("div", "up-w-cdot"), hit = el("div", "up-w-hit");
      crs.hidden = true; cdot.hidden = true; cdot.style.borderColor = col;
      stage.appendChild(svg); stage.appendChild(crs);
      if (hasCurve) stage.appendChild(cdot);
      stage.appendChild(hit); bodyEl.appendChild(stage);

      bindWerkChartHover(hit, stage, panelEl, W, H, L, plotW, function (b, stageRect, panelRect) {
        var sw = (stageRect && stageRect.width) || W, sh = (stageRect && stageRect.height) || H;
        var scaleX = sw / W, scaleY = sh / H, xCss = Xb(b + 1) * scaleX, anchorY = (T + (yb - T) * 0.45) * scaleY;
        crs.hidden = false;
        crs.style.top = Math.round((T - 4) * scaleY) + "px";
        crs.style.height = Math.round((yb - T + 4) * scaleY) + "px";
        crs.style.transform = "translate3d(" + xCss.toFixed(1) + "px, 0, 0)";
        var rows = [];
        if (hasCurve) {
          var balVal = sc.bpts[b + 1], yCss = YR(balVal) * scaleY;
          cdot.hidden = false;
          cdot.style.transform = "translate3d(" + xCss.toFixed(1) + "px, " + yCss.toFixed(1) + "px, 0)";
          anchorY = yCss;
          rows.push({ l: t("werkTipBal"), v: werkUsd(balVal) });
        }
        rows.push({ l: t("werkTip3hSpend"), v: werkMetric === "cost" ? (sc.byBucket[b].known ? "\u2212" + werkUsd(sc.btot[b]) : "—") : werkTok(sc.btokTot[b]), c: (werkMetric === "cost" ? sc.btot[b] : sc.btokTot[b]) > 0 ? "neg" : "" });
        sc.topups.forEach(function (tu) { if (tu.b === b) rows.push({ l: t("werkTipTopup"), v: "+" + werkUsd(tu.amt, 0), c: "pos" }); });
        var modelRows = [];
        sc.order.forEach(function (m) {
          var v = werkMetric === "cost" ? sc.buckets[b][m] : sc.btok[b][m];
          if (v > 0 || (werkMetric === "cost" && sc.models[m].known[b])) modelRows.push({ mk: sc.models[m].k, l: sc.models[m].short, v: werkMetric === "cost" ? werkUsd(v) : werkTok(v) });
        });
        if (modelRows.length) { rows.push({ div: true }); rows = rows.concat(modelRows); }
        var bTs = sc.windowStart + b * sc.bucketMs, foot = "";
        for (var di = 0; di < sc.days.length; di++) {
          if (bTs >= sc.days[di].startMs && bTs < sc.days[di].endMs) {
            foot = t("werkTipDayTotal", sc.days[di].m + "/" + sc.days[di].d + " " + sc.days[di].wd, werkMetric === "cost" ? (sc.dayKnown[di] ? werkUsd(sc.dayCostTot[di]) : "—") : werkTok(sc.dayTokTot[di]));
            break;
          }
        }
        rows = rows.concat(werkBucketHarnessRows(sc.byBucket[b]));
        fillWerkTip(tipEl, werkBucketLabel(sc, b) + (b === 55 ? " · " + t("now") : ""), rows, foot);
        var cw = (panelRect && panelRect.width) || sw, ch = (panelRect && panelRect.height) || (sh + 36);
        var offX = (stageRect && panelRect) ? (stageRect.left - panelRect.left) : 0;
        var offY = (stageRect && panelRect) ? (stageRect.top - panelRect.top) : 28;
        positionWerkTip(tipEl, cw, ch, offX + xCss, offY + anchorY);
      }, function () { crs.hidden = true; cdot.hidden = true; tipEl.hidden = true; });

      return {
        applyModelHi: function (k) {
          barSegs.forEach(function (s) {
            var m = Number(getAttr(s, "data-m"));
            toggleCls(s, "is-dim", k !== null && m !== k);
            toggleCls(s, "is-hi", k !== null && m === k);
          });
        }
      };
    }

    function renderWerkTab2Chart(bodyEl, panelEl, tipEl, sc) {
      bodyEl.textContent = "";
      var cumSeries = werkMetric === "cost" ? sc.cumCost : sc.cumTok;
      var finalTotal = sc.models.length ? werkSum(cumSeries[56]) : 0;
      if (!sc.models.length || finalTotal <= 0) {
        bodyEl.appendChild(el("div", "up-w-empty", werkEmptyLabel(sc)));
        return { applyModelHi: function () {} };
      }
      var W = Math.max(240, Math.round(bodyEl.clientWidth || 560)), H = W < 440 ? 190 : 182;
      var L = werkMetric === "cost" ? 42 : 46, R = 52, T = 22, B = 28, yb = H - B;
      var plotW = Math.max(100, W - L - R), spanMs = Math.max(1, sc.windowEnd - sc.windowStart);
      var Xt = function (ts) { return L + ((ts - sc.windowStart) / spanMs) * plotW; };
      var Xb = function (idx) { return Xt(sc.windowStart + idx * sc.bucketMs); };
      var floorTotal = Math.max(finalTotal, werkMetric === "cost" ? 4e-4 : 1);
      var step = werkNiceStep((floorTotal * 1.08) / 4), ymax = Math.max(step, Math.ceil((floorTotal * 1.05) / step) * step);
      var Y = function (v) { return yb - (v / ymax) * (yb - T); };
      var fmtV = function (v, axis) { return v === 0 ? (werkMetric === "cost" ? "$0" : "0") : (werkMetric === "cost" ? (axis ? werkAxisUsd(v, step) : werkUsd(v)) : werkTok(v)); };

      var stage = el("div", "up-w-stage");
      var svg = svgNode("svg", { "class": "up-w-svg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": t("werkT2Title") });
      var cid = makeWerkClip(svg, "wt2_", L, T, plotW, yb);

      svg.appendChild(svgNode("text", { "class": "up-w-ax-hdr", x: L - 6, y: 10, "text-anchor": "end" }, werkMetric === "cost" ? t("werkT2AxisCost") : t("werkT2AxisTok")));
      svg.appendChild(svgNode("text", { "class": "up-w-xl-now", x: L + plotW - 3, y: 10, "text-anchor": "end" }, "\u25cf " + t("now")));
      for (var v = 0; v <= ymax + step * 1e-6; v += step) {
        var yv = Y(v);
        svg.appendChild(svgNode("line", { "class": "up-w-gl", x1: L, x2: L + plotW, y1: yv, y2: yv }));
        svg.appendChild(svgNode("text", { x: L - 6, y: yv + 3, "text-anchor": "end" }, fmtV(v, true)));
      }
      for (var d = 0; d < sc.days.length; d++) {
        if (sc.days[d].startMs > sc.windowStart && sc.days[d].startMs < sc.windowEnd) {
          var mx = Xt(sc.days[d].startMs).toFixed(1);
          svg.appendChild(svgNode("line", { "class": "up-w-mgl", x1: mx, x2: mx, y1: T, y2: yb, stroke: "var(--wb-line)", "stroke-width": 0.6, opacity: 0.45, "stroke-dasharray": "2 3" }));
        }
      }

      var plotG = svgNode("g", { "clip-path": "url(#" + cid + "c)" }), bands = [], lines = [], upperByOrder = [];
      svg.appendChild(plotG);
      var topYAt = new Array(57).fill(0);
      sc.order.forEach(function (m) {
        var upPts = [], loPts = [], upperArr = [];
        for (var i = 0; i <= 56; i++) {
          var loVal = topYAt[i], hiVal = loVal + cumSeries[i][m];
          topYAt[i] = hiVal; upperArr.push(hiVal);
          upPts.push([Xb(i), Y(hiVal)]); loPts.push([Xb(i), Y(loVal)]);
        }
        upperByOrder.push({ m: m, vals: upperArr });
        var polyD = "M" + upPts.map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L") +
          "L" + loPts.slice().reverse().map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L") + "Z";
        var band = svgNode("path", { "class": "up-w-strata-band", d: polyD, fill: "var(--" + sc.models[m].k + ")", "fill-opacity": 0.62, "data-m": m });
        var topLine = svgNode("path", { "class": "up-w-strata-line", d: "M" + upPts.map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L"), stroke: "var(--" + sc.models[m].k + ")", "data-m": m });
        plotG.appendChild(band); plotG.appendChild(topLine);
        bands.push(band); lines.push(topLine);
      });

      var rightX = Xb(56), topEndY = Y(finalTotal);
      svg.appendChild(svgNode("line", { x1: rightX, x2: rightX, y1: T, y2: yb, stroke: "var(--wb-line)", "stroke-width": 0.9 }));
      svg.appendChild(svgNode("circle", { cx: rightX, cy: topEndY, r: 4, fill: "var(--wb-fg)", stroke: "var(--up-tone-a)", "stroke-width": 1.6 }));
      svg.appendChild(svgNode("text", { "class": "up-w-end-lbl", x: rightX + 6, y: topEndY + 3, "text-anchor": "start" }, fmtV(finalTotal, false)));
      var prevLblY = topEndY + 12;
      for (var k = sc.order.length - 1; k >= 0; k--) {
        var mEnd = sc.order[k], ym = Y(upperByOrder[k].vals[56] - cumSeries[56][mEnd] / 2);
        if (ym - prevLblY >= 13 && ym <= yb - 5) {
          svg.appendChild(svgNode("text", { x: rightX + 6, y: ym + 3, "text-anchor": "start", style: "font-size:8.5px;font-weight:700;fill:var(--" + sc.models[mEnd].k + ")" }, werkPct(cumSeries[56][mEnd] / finalTotal)));
          prevLblY = ym;
        }
      }
      drawWerkXAxis(svg, L, yb, plotW, sc, Xt);

      var crs = el("div", "up-w-crs"), hit = el("div", "up-w-hit");
      crs.hidden = true;
      var sDots = sc.order.map(function (m) { var dtEl = el("div", "up-w-sdot"); dtEl.style.background = "var(--" + sc.models[m].k + ")"; dtEl.hidden = true; return dtEl; });
      stage.appendChild(svg); stage.appendChild(crs);
      sDots.forEach(function (dtEl) { stage.appendChild(dtEl); });
      stage.appendChild(hit); bodyEl.appendChild(stage);

      bindWerkChartHover(hit, stage, panelEl, W, H, L, plotW, function (b, stageRect, panelRect) {
        var idx = b + 1, sw = (stageRect && stageRect.width) || W, sh = (stageRect && stageRect.height) || H;
        var scaleX = sw / W, scaleY = sh / H, xCss = Xb(idx) * scaleX;
        var cumTotAt = werkSum(cumSeries[idx]), burstAt = werkMetric === "cost" ? sc.btot[b] : sc.btokTot[b];
        crs.hidden = false;
        crs.style.top = Math.round((T - 4) * scaleY) + "px";
        crs.style.height = Math.round((yb - T + 4) * scaleY) + "px";
        crs.style.transform = "translate3d(" + xCss.toFixed(1) + "px, 0, 0)";
        upperByOrder.forEach(function (u, uk) {
          sDots[uk].hidden = false;
          sDots[uk].style.transform = "translate3d(" + xCss.toFixed(1) + "px, " + (Y(u.vals[idx]) * scaleY).toFixed(1) + "px, 0)";
        });
        var rows = [
          { l: t("werkTipCumTotal"), v: werkMetric === "cost" && !sc.cumKnown[b + 1] ? "—" : fmtV(cumTotAt, false) },
          { l: t("werkTip3hInc"), v: werkMetric === "cost" && !sc.byBucket[b].known ? "—" : "+" + fmtV(burstAt, false), c: burstAt > 0 ? "pos" : "" },
          { div: true }
        ];
        sc.order.forEach(function (m) {
          var mv = cumSeries[idx][m], mb = werkMetric === "cost" ? sc.buckets[b][m] : sc.btok[b][m];
          var known = werkMetric === "tok" || sc.models[m].firstKnown <= b;
          rows.push({ mk: sc.models[m].k, l: sc.models[m].short + " (" + werkShare(known ? mv : null, cumTotAt) + ")",
            v: known ? fmtV(mv, false) + (mb > 0 ? " (+" + fmtV(mb, false) + ")" : "") : "—" });
        });
        rows = rows.concat(werkBucketHarnessRows(sc.byBucket[b]));
        fillWerkTip(tipEl, werkBucketLabel(sc, b) + (b === 55 ? " · " + t("now") : ""), rows);
        var cw = (panelRect && panelRect.width) || sw, ch = (panelRect && panelRect.height) || (sh + 52);
        var offX = (stageRect && panelRect) ? (stageRect.left - panelRect.left) : 0;
        var offY = (stageRect && panelRect) ? (stageRect.top - panelRect.top) : 28;
        positionWerkTip(tipEl, cw, ch, offX + xCss, offY + Y(cumTotAt) * scaleY);
      }, function () {
        crs.hidden = true;
        sDots.forEach(function (dtEl) { dtEl.hidden = true; });
        tipEl.hidden = true;
      });

      return {
        applyModelHi: function (k) {
          bands.forEach(function (bd) { toggleCls(bd, "is-dim", k !== null && Number(getAttr(bd, "data-m")) !== k); });
          lines.forEach(function (ln) {
            var m = Number(getAttr(ln, "data-m"));
            toggleCls(ln, "is-dim", k !== null && m !== k);
            toggleCls(ln, "is-hi", k !== null && m === k);
          });
        }
      };
    }

    function openAccountSettings(anchor) {
      if (openSettings) openSettings("/settings?section=account", anchor);
      else if (window.location) window.location.href = "/settings?section=account";
    }
    function buildWerkPlaceholder() {
      var ph = el("div", "up-ph");
      ph.appendChild(el("b", "", t("group2Title")));
      ph.appendChild(el("span", "", t("group2Body")));
      ph.appendChild(el("span", "up-rsp"));
      var cta = el("a", "up-w-ghost", t("werkSetupCta"));
      cta.href = "/settings?section=account";
      if (openSettings) {
        cta.addEventListener("click", function (ev) {
          if (ev && (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button)) return;
          if (ev && ev.preventDefault) ev.preventDefault();
          if (ev && ev.stopPropagation) ev.stopPropagation();
          openAccountSettings(cta);
        });
      }
      ph.appendChild(cta);
      return ph;
    }
    function flushWerkCharts() {
      if (typeof werkPendingDraw === "function") { var fn = werkPendingDraw; werkPendingDraw = null; fn(); }
    }

    function patchWerkText(node, value) {
      if (node.textContent !== value) node.textContent = value;
    }

    // Harnesses and sources each have a fixed order. Prune absent keys first
    // so adding or losing one never detaches the surviving labels or values.
    function patchWerkDetails(detail, kind, items) {
      var cls = kind === "harness" ? "up-w-harnesses" : "up-w-sources";
      var line = detail.querySelector("." + cls), attr = "data-" + kind;
      if (!items.length) {
        if (line) detail.removeChild(line);
        return;
      }
      if (!line) {
        line = el("div", cls);
        if (kind === "harness" && detail.children.length) detail.insertBefore(line, detail.children[0]);
        else detail.appendChild(line);
      }
      var keys = new Set(items.map(function (item) { return item.id; }));
      Array.from(line.children).forEach(function (span) {
        if (!keys.has(getAttr(span, attr))) line.removeChild(span);
      });
      items.forEach(function (item, index) {
        var span = line.children[index];
        if (!span || getAttr(span, attr) !== item.id) {
          var next = span;
          span = el("span", "", item.l + " ");
          span.setAttribute(attr, item.id);
          span.appendChild(el("b"));
          if (next) line.insertBefore(span, next);
          else line.appendChild(span);
        }
        patchWerkText(span.querySelector("b"), item.v);
      });
    }

