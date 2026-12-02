// --- prefix-sum model, pure frame compute & thin ResizeObserver adapter ---
var vpMx = Math.max, vpMn = Math.min, vpN = v => typeof v === "number" && isFinite(v);

function createBoardViewportModel(o) {
  o = o || {};
  const opt = (v, d) => vpN(v) ? v : d;
  var gap = opt(o.gap, VP_CARD_GAP), fbH = opt(o.fallbackH, VP_FALLBACK_H), bandM = opt(o.bandMult, 1.5), hystM = opt(o.hystMult, 0.5), eps = opt(o.eps, VP_RESIZE_EPS);
  var m = { keys: [], heights: [], measured: [], prefix: [0], indexByKey: new Map(), gap, boardOriginY: 0, topPadding: 0, bottomPadding: opt(o.botPad, VP_BOT_PAD), moreHeight: 0, moreVisible: false, railInset: 0, viewH: 0, get count() { return m.keys.length; } };
  const N = () => m.keys.length, rebuild = from => {
    var n = N(), s = vpMx(0, vpMn(from || 0, n));
    if (m.prefix.length !== n + 1) m.prefix = new Array(n + 1);
    if (!s) m.prefix[0] = 0;
    for (var i = s; i < n; i++) m.prefix[i + 1] = m.prefix[i] + m.heights[i] + (i < n - 1 ? gap : 0);
  };
  const cardY = i => m.boardOriginY + m.topPadding + m.prefix[i], cardBottom = i => cardY(i) + m.heights[i], totalCardsH = () => N() ? m.prefix[N()] : 0;
  const moreY = () => m.boardOriginY + m.topPadding + totalCardsH() + (N() ? gap : 0);
  const boardHeight = () => m.topPadding + totalCardsH() + (m.moreVisible ? (N() ? gap : 0) + m.moreHeight : 0) + m.bottomPadding;
  const extent = () => m.boardOriginY + boardHeight(), maxScroll = () => vpMx(0, extent() - m.viewH), clampScroll = t => vpMx(0, vpMn(maxScroll(), vpN(t) ? t : 0));
  const bs = fn => { var lo = 0, hi = N(); while (lo < hi) { var mid = (lo + hi) >>> 1; if (fn(mid)) lo = mid + 1; else hi = mid; } return lo; };
  const lb = y => bs(i => cardBottom(i) <= y), ub = y => bs(i => cardY(i) < y);
  const rng = (a, b) => { var n = N(); if (!n || b <= a) return { start: 0, end: -1 }; var lo = lb(a), hi = ub(b) - 1; return lo >= n || hi < 0 || lo > hi ? { start: 0, end: -1 } : { start: lo, end: hi }; };
  m.setItems = (next, lookup) => {
    var pH = new Map(), pM = new Map(), i;
    for (i = 0; i < N(); i++) { pH.set(m.keys[i], m.heights[i]); pM.set(m.keys[i], m.measured[i]); }
    m.keys = Array.isArray(next) ? next.slice() : []; var n = N();
    m.heights = new Array(n); m.measured = new Array(n); m.indexByKey = new Map();
    for (i = 0; i < n; i++) {
      var k = m.keys[i]; m.indexByKey.set(k, i);
      if (pH.has(k)) { m.heights[i] = pH.get(k); m.measured[i] = !!pM.get(k); }
      else { var v = typeof lookup === "function" ? lookup(k, i) : 0; m.heights[i] = v > 0 && isFinite(v) ? v : fbH; m.measured[i] = m.heights[i] === v; }
    }
    rebuild(0);
  };
  m.setLayout = l => {
    if (!l) return;
    for (var k of "boardOriginY topPadding bottomPadding moreHeight railInset viewH".split(" ")) if (vpN(l[k])) m[k] = k === "boardOriginY" ? l[k] : vpMx(0, l[k]);
    if (l.moreVisible != null) m.moreVisible = !!l.moreVisible;
  };
  Object.assign(m, {
    cardY, cardBottom, totalCardsH, moreY, boardHeight, extent, maxScroll, clampScroll,
    visibleRange: (t, vh, ins) => { var h = opt(vh, m.viewH); return h > 0 ? rng(t + opt(ins, m.railInset), t + h) : { start: 0, end: -1 }; },
    bandRange: (t, vh) => { var h = opt(vh, m.viewH); return h > 0 ? rng(t - bandM * h, t + h + bandM * h) : { start: 0, end: -1 }; },
    mountRange: (t, vh, ps, pe) => {
      var b = m.bandRange(t, vh), h = opt(vh, m.viewH);
      if (b.end < b.start || !vpN(ps) || !vpN(pe) || ps < 0 || pe < ps || pe >= N()) return b;
      var sp = (bandM + hystM) * h, k = rng(t - sp, t + h + sp);
      return k.end >= k.start ? { start: vpMn(b.start, vpMx(ps, k.start)), end: vpMx(b.end, vpMn(pe, k.end)) } : b;
    },
    readingIndex: (t, vh, ins) => N() ? vpMx(0, vpMn(N() - 1, lb(t + opt(ins, m.railInset)))) : -1,
    fractionalIndex: (t, ins) => {
      if (!N()) return 0;
      var r = opt(ins, m.railInset), i = m.readingIndex(t, m.viewH, r), sp = m.heights[i] + (i < N() - 1 ? gap : 0);
      return vpMx(0, vpMn(N() - 1, i + (sp > 0 ? vpMx(0, vpMn(0.999, (t + r - cardY(i)) / sp)) : 0)));
    },
    applyHeightUpdates: (es, refI) => {
      var dY = 0, minI = N(), chg = false;
      const one = (k, nh) => {
        var i = m.indexByKey.get(k); if (i === undefined || !(nh > 0) || !isFinite(nh)) return;
        var oh = m.heights[i]; if (Math.abs(nh - oh) < eps) { m.measured[i] = true; return; }
        if (vpN(refI) && refI >= 0 && i < refI) dY += nh - oh;
        m.heights[i] = nh; m.measured[i] = true; chg = true; if (i < minI) minI = i;
      };
      if (es instanceof Map) es.forEach((v, k) => one(k, vpN(v) ? v : v && v.height));
      else if (Array.isArray(es)) for (var e of es) if (e) one(e.key, e.height);
      if (chg) rebuild(minI);
      return { changed: chg, deltaY: dY, minIdx: minI };
    },
    targetTopForIndex: (i, opt) => {
      if (i < 0 || i >= N()) return 0;
      opt = opt || {}; var y = cardY(i), h = m.heights[i], u = vpMx(0, m.viewH - m.railInset - 6);
      return clampScroll(vpN(opt.jumpOffset) ? y - opt.jumpOffset : (opt.alignTop || h >= u ? y - m.railInset : y - m.railInset - vpMx(0, (u - h) / 2)));
    }
  });
  return m;
}
if (typeof window !== "undefined" && window.WsBoardViewport) window.WsBoardViewport.createModel = createBoardViewportModel;

function vpComputeFrame(m, s) {
  var abs = Math.abs, eps = VP_RESIZE_EPS, dY = 0, nTop = s.sTop, doW = false, beh = "instant", frc = false, why = "geometry", clrJ = false, armJ = false;
  var rOld = !(s.fl & 4) && s.rdg && m.indexByKey.has(s.rdg.key) ? m.indexByKey.get(s.rdg.key) : -1, refI = rOld >= 0 ? rOld : m.readingIndex(s.sTop, s.vh, s.ins);
  if (s.pH.size) {
    var bat = []; s.pH.forEach((r, k) => { if (r && r.gen === s.g) { bat.push({ key: k, height: r.height }); s.hCache.set(k, r.height); } });
    s.pH.clear(); if (bat.length) dY = m.applyHeightUpdates(bat, refI).deltaY;
  }
  var r = s.rFix, fr = s.nPres === "free";
  if (s.jmp) {
    var j = s.jmp, jI = j.key && m.indexByKey.has(j.key) ? m.indexByKey.get(j.key) : -1;
    if (jI >= 0 || vpN(j.rawTop)) {
      var dst = jI >= 0 ? m.targetTopForIndex(jI, j) : m.clampScroll(j.rawTop);
      if (j.smooth && j.go) { if (s.endP) { nTop = dst; doW = abs(nTop - s.sTop) >= eps; why = j.why || "jump"; clrJ = true; } }
      else { nTop = dst; doW = true; beh = j.smooth ? "smooth" : "instant"; frc = !!j.force; why = j.why || "jump"; j.tT = nTop; if (j.smooth) { j.go = true; armJ = true; } else clrJ = true; }
    } else clrJ = true;
  } else if (r && r.idx >= 0) {
    var tT = m.clampScroll(m.cardY(r.idx) + r.rel - r.off);
    if (abs(tT - s.sTop) < 1 && r.alt && abs(r.alt) >= 1) tT = m.clampScroll(s.sTop + r.alt);
    if (abs(tT - s.sTop) >= 1) { nTop = tT; doW = true; why = r.why || "geometry"; }
  } else if (s.fresh && m.count > 0) { nTop = m.clampScroll(m.cardY(0) - s.ins - (s.pTop || 0)); doW = abs(nTop - s.sTop) >= eps; }
  else if (fr && !s.skipD && abs(dY) >= eps) { nTop = m.clampScroll(s.sTop + dY); doW = true; }
  else if (fr && !s.gest) { var cl = m.clampScroll(s.sTop); if (abs(cl - s.sTop) >= 1) { nTop = cl; doW = true; } }
  var fullR = { start: 0, end: s.ns.length - 1 }, vis = fr ? m.visibleRange(nTop, s.vh, s.ins) : fullR;
  var mnt = fr ? m.mountRange(nTop, s.vh, s.pres === "free" ? s.mS : 0, s.pres === "free" ? s.mE : -1) : fullR, nSet = new Set(), lvg = new Set();
  for (var k = mnt.start; k <= mnt.end; k++) if (s.ns[k]) nSet.add(s.ns[k]);
  s.mSet.forEach(p => { if (!nSet.has(p)) lvg.add(p); });
  return { nTop, doW, beh, frc, why, clrJ, armJ, vis, mnt, nSet, lvg, tVis: s.ns.length ? m.readingIndex(nTop, s.vh, s.ins) : -1 };
}

// Thin ResizeObserver adapter: inner cards only; zero DOM writes in RO.
var vpCardRO = null, vpCardROGen = 0, vpObserved = new Set(), vpColRO = null, vpFaceEl = null, vpReplyEl = null;
const vpBox = (e, k) => e[k]?.[0]?.blockSize ?? e.contentRect?.height ?? 0;
const vpRO = (m, n) => { if (vpCardRO) try { vpCardRO[m](n); } catch {} };
function vpSyncObserved(set, gen) {
  if (!set?.size) { vpCardRO?.disconnect(); vpObserved.clear(); return; }
  if (typeof ResizeObserver !== "function") return;
  if (!vpCardRO || vpCardROGen !== gen) { vpCardRO?.disconnect(); vpObserved.clear(); vpCardROGen = gen; var g = gen; vpCardRO = new ResizeObserver(es => BoardViewport.recordCardSizes(es, g)); }
  vpObserved.forEach(n => { if (!set.has(n) || !n.isConnected) { vpRO("unobserve", n); vpObserved.delete(n); } });
  set.forEach(n => { if (n?.isConnected && !vpObserved.has(n) && !vpHas(n, "data-max") && !BoardViewportDOM.isSlotHost(n)) { vpRO("observe", n); vpObserved.add(n); } });
}
function vpUnobserveNode(n) { if (n && vpObserved.has(n)) { vpRO("unobserve", n); vpObserved.delete(n); } }
function vpAttachColObserver(col) {
  if (typeof ResizeObserver !== "function" || !col) return;
  vpColRO?.disconnect(); vpFaceEl = anchorToolbarFace(); vpReplyEl = col.querySelector?.(".reply") || null;
  var g = BoardViewport.generation();
  vpColRO = new ResizeObserver(es => {
    if (g !== BoardViewport.generation()) return;
    var p = {}, any = false;
    for (var e of es) {
      if (e.target === col) { var bw = e.contentBoxSize?.[0]?.inlineSize ?? e.contentRect?.width ?? 0, bh = vpBox(e, "contentBoxSize"); if (bw > 0 && bh > 0) { p.w = bw; p.h = bh; any = true; } }
      else if (e.target === vpFaceEl) { p.bar = vpBox(e, "borderBoxSize"); any = true; }
      else if (e.target === vpReplyEl) { p.reply = vpBox(e, "borderBoxSize"); any = true; }
    }
    if (any) BoardViewport.recordViewportSizes(p);
  });
  for (var t of [col, vpFaceEl, vpReplyEl]) if (t) vpColRO.observe(t);
}
function vpDisconnectObservers() { vpCardRO?.disconnect(); vpColRO?.disconnect(); vpCardRO = vpColRO = vpFaceEl = vpReplyEl = null; vpObserved.clear(); }
