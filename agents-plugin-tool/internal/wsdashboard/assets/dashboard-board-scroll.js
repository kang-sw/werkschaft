// --- prefix-sum model, pure frame compute & thin ResizeObserver adapter ---
var vpMx = Math.max, vpMn = Math.min, vpN = v => typeof v === "number" && isFinite(v);

function createBoardViewportModel(o) {
  o = o || {};
  const opt = (v, d) => vpN(v) ? v : d;
  var gap = opt(o.gap, VP_CARD_GAP), fbH = opt(o.fallbackH, VP_FALLBACK_H), bandM = opt(o.bandMult, 1.5), hystM = opt(o.hystMult, 0.5), eps = opt(o.eps, VP_RESIZE_EPS);
  // viewPad: the column's padding-top; the sticky head line is railInset + viewPad below the scrollport top.
  var m = { keys: [], heights: [], measured: [], prefix: [0], indexByKey: new Map(), gap, boardOriginY: 0, topPadding: 0, bottomPadding: opt(o.botPad, VP_BOT_PAD), minBoardHeight: 0, moreHeight: 0, moreVisible: false, railInset: 0, viewPad: 0, viewH: 0, get count() { return m.keys.length; } };
  const N = () => m.keys.length, rebuild = from => {
    var n = N(), s = vpMx(0, vpMn(from || 0, n));
    if (m.prefix.length !== n + 1) m.prefix = new Array(n + 1);
    if (!s) m.prefix[0] = 0;
    for (var i = s; i < n; i++) m.prefix[i + 1] = m.prefix[i] + m.heights[i] + (i < n - 1 ? gap : 0);
  };
  const cardY = i => m.boardOriginY + m.topPadding + m.prefix[i], cardBottom = i => cardY(i) + m.heights[i], totalCardsH = () => N() ? m.prefix[N()] : 0;
  const moreY = () => m.boardOriginY + m.topPadding + totalCardsH() + (N() ? gap : 0);
  // Even a short board needs a full scrollport for a bottom-anchored reply.
  const boardHeight = () => vpMx(m.minBoardHeight, m.topPadding + totalCardsH() + (m.moreVisible ? (N() ? gap : 0) + m.moreHeight : 0) + m.bottomPadding);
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
    for (var k of "boardOriginY topPadding bottomPadding minBoardHeight moreHeight railInset viewPad viewH".split(" ")) if (vpN(l[k])) m[k] = k === "boardOriginY" ? l[k] : vpMx(0, l[k]);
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
    applyHeightUpdates: es => {
      var minI = N(), chg = false;
      const one = (k, nh) => {
        var i = m.indexByKey.get(k); if (i === undefined || !(nh > 0) || !isFinite(nh)) return;
        var oh = m.heights[i]; if (Math.abs(nh - oh) < eps) { m.measured[i] = true; return; }
        m.heights[i] = nh; m.measured[i] = true; chg = true; if (i < minI) minI = i;
      };
      if (es instanceof Map) es.forEach((v, k) => one(k, vpN(v) ? v : v && v.height));
      else if (Array.isArray(es)) for (var e of es) if (e) one(e.key, e.height);
      if (chg) rebuild(minI);
      return { changed: chg, minIdx: minI };
    },
    targetTopForIndex: (i, opt) => {
      if (i < 0 || i >= N()) return 0;
      opt = opt || {}; var y = cardY(i), h = m.heights[i], line = m.railInset + m.viewPad, u = vpMx(0, m.viewH - line - 6);
      if (vpN(opt.jumpOffset)) return clampScroll(y - opt.jumpOffset);
      if (opt.alignBottom === true && !opt.alignTop) return clampScroll(y + h - (vpN(opt.bandBottom) ? opt.bandBottom : m.viewH - 6));
      return clampScroll(opt.alignTop || h >= u ? y - line : y - line - vpMx(0, (u - h) / 2));
    }
  });
  return m;
}

// Pure frame plan; one scroll write: jump > destination > held anchor > clamp. The held
// anchor (hold) moved by its card's model shift plus its own shift inside the
// card: the scroll follows it, whatever changed above it.
function vpComputeFrame(m, input) {
  var { top: seen, viewH, inset, pending, jump, dest, hold, nextFree, nodes } = input;
  var eps = VP_RESIZE_EPS, top = seen, write = false, behavior = "instant", force = false, why = "geometry", clearJump = false, clearDest = false, armJump = false;
  const moved = t => Math.abs(t - seen), indexOf = key => (key && m.indexByKey.has(key) ? m.indexByKey.get(key) : -1);
  if (pending.size) {
    var batch = [];
    pending.forEach((rec, key) => { if (rec.gen === input.gen) { batch.push({ key, height: rec.height }); input.heightCache.set(key, rec.height); } });
    pending.clear();
    if (batch.length) m.applyHeightUpdates(batch);
  }
  if (jump) {
    // A node jump lands its node at its held offset: its card's Y plus its live place in the card.
    var index = indexOf(jump.key), target = index < 0 ? m.clampScroll(jump.rawTop) : vpN(jump.relative) ? m.clampScroll(m.cardY(index) + jump.relative - jump.offset) : m.targetTopForIndex(index, jump);
    if (index < 0 && !vpN(jump.rawTop)) clearJump = true;
    else if (!(jump.smooth && jump.started)) {
      // A smooth jump already at its target never scrolls, so no scrollend would retire it: land it now.
      var glide = jump.smooth && moved(target) >= eps;
      top = jump.targetTop = target; write = true; behavior = glide ? "smooth" : "instant"; force = !!jump.force; why = jump.why || "jump";
      if (glide) jump.started = armJump = true; else clearJump = true;
    } else if (input.ended) { top = target; write = moved(top) >= eps; why = jump.why || "jump"; clearJump = true; }
    // Late layout moved the target under a glide: retarget it, never snap at its end.
    else if (Math.abs(target - jump.targetTop) >= eps && moved(target) >= eps) { top = jump.targetTop = target; write = force = armJump = true; behavior = "smooth"; why = jump.why || "jump"; }
  } else if (dest) {
    var di = indexOf(dest.key);
    if (di < 0) clearDest = true;
    else if (vpN(dest.relative)) { top = m.clampScroll(m.cardY(di) + dest.relative - dest.offset); write = moved(top) >= eps; }
  } else {
    var delta = hold && hold.index >= 0 ? m.cardY(hold.index) - hold.cardY + hold.shift : 0;
    if (nextFree && Math.abs(delta) >= eps) { top = m.clampScroll(seen + delta); write = moved(top) >= eps; }
    else if (nextFree && !input.gesturing && moved(m.clampScroll(seen)) >= 1) { top = m.clampScroll(seen); write = true; }
  }
  var all = { start: 0, end: nodes.length - 1 }, visible = nextFree ? m.visibleRange(top, viewH, inset) : all, mountedSet = new Set(), leaving = new Set();
  // An observer frame (settled) keeps the mounted range; the next animation frame moves it.
  var mount = !nextFree ? all : input.settled && input.isFree && input.mountEnd >= input.mountStart ? { start: input.mountStart, end: vpMn(input.mountEnd, nodes.length - 1) } : m.mountRange(top, viewH, input.isFree ? input.mountStart : 0, input.isFree ? input.mountEnd : -1);
  for (var i = mount.start; i <= mount.end; i++) if (nodes[i]) mountedSet.add(nodes[i]);
  input.mounted.forEach(n => { if (!mountedSet.has(n)) leaving.add(n); });
  return { top, write, behavior, force, why, clearJump, clearDest, armJump, visible, mount, mountedSet, leaving, topVisible: nodes.length ? m.readingIndex(top, viewH, inset) : -1 };
}

// Thin ResizeObserver adapter: inner cards only. A delivery runs the frame's
// anchor hold before paint; mount changes wait for the next animation frame.
var vpCardRO = null, vpCardROGen = 0, vpObserved = new Set(), vpColRO = null, vpColROGen = 0, vpColSeen = new WeakMap(), vpFaceEl = null, vpReplyEl = null;
const vpBox = e => e.borderBoxSize?.[0]?.blockSize ?? e.contentRect?.height ?? 0;
const vpBoxW = e => e.borderBoxSize?.[0]?.inlineSize ?? e.contentRect?.width ?? 0;
const vpRO = (m, n) => { if (vpCardRO) try { vpCardRO[m](n); } catch {} };
function vpSyncObserved(set, gen) {
  if (!set?.size) { vpCardRO?.disconnect(); vpObserved.clear(); return; }
  if (typeof ResizeObserver !== "function") return;
  if (!vpCardRO || vpCardROGen !== gen) { vpCardRO?.disconnect(); vpObserved.clear(); vpCardROGen = gen; var g = gen; vpCardRO = new ResizeObserver(es => BoardViewport.recordCardSizes(es, g)); }
  vpObserved.forEach(n => { if (!set.has(n) || !n.isConnected || vpHas(n, "data-overview-placeholder") || vpHas(n, "data-overview-live")) { vpRO("unobserve", n); vpObserved.delete(n); } });
  set.forEach(n => { if (n?.isConnected && !vpObserved.has(n) && !vpHas(n, "data-max") && !vpHas(n, "data-overview-placeholder") && !vpHas(n, "data-overview-live")) { vpRO("observe", n); vpObserved.add(n); } });
}
function vpUnobserveNode(n) { if (n && vpObserved.has(n)) { vpRO("unobserve", n); vpObserved.delete(n); } }
function vpColTargetChanged(target, w, h) {
  var prev = vpColSeen.get(target);
  if (prev && Math.abs(w - prev.w) < 1 && Math.abs(h - prev.h) < 1) return false;
  vpColSeen.set(target, { w, h });
  return true;
}
function vpSyncReplyObserver(reply) {
  if (reply === vpReplyEl || !vpColRO) return;
  if (vpReplyEl) { vpColRO.unobserve(vpReplyEl); vpColSeen.delete(vpReplyEl); }
  vpReplyEl = reply;
  if (reply) vpColRO.observe(reply);
}
function vpAttachColObserver(col) {
  if (typeof ResizeObserver !== "function" || !col) return;
  vpColRO?.disconnect(); vpColSeen = new WeakMap(); vpFaceEl = anchorToolbarFace(); vpReplyEl = col.querySelector?.(".reply") || null;
  var g = vpColROGen = BoardViewport.generation();
  var observer = vpColRO = new ResizeObserver(es => {
    if (observer !== vpColRO || g !== vpColROGen || g !== BoardViewport.generation()) return;
    var p = {}, any = false;
    for (var e of es) {
      var w = Math.round(vpBoxW(e)), h = Math.round(vpBox(e));
      if (!vpColTargetChanged(e.target, w, h)) continue;
      // Invalidate only. A client box includes rounded padding even for
      // zero content, but a hidden column has no client box at all.
      if (e.target === col) any = true;
      else if (e.target === vpFaceEl) { p.bar = vpBox(e); any = true; }
      else if (e.target === vpReplyEl) { p.reply = vpBox(e); any = true; }
    }
    if (any) BoardViewport.recordViewportSizes(p);
  });
  for (var t of [col, vpFaceEl, vpReplyEl]) if (t) vpColRO.observe(t);
}
function vpDisconnectObservers() { vpCardRO?.disconnect(); vpColRO?.disconnect(); vpCardRO = vpColRO = vpFaceEl = vpReplyEl = null; vpColROGen = 0; vpColSeen = new WeakMap(); vpObserved.clear(); }
