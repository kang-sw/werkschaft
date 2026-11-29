  // --- daemon guide intro: one-time start title card for ws/daemon.monitor -------
  // A monitor that arrives live with a title plays a center-screen title card
  // once: springy pop-in, a short hold, then a FLIP flight into the compact chip
  // (its collision-free slot from dashboard-daemon-guide-layout.js) while the
  // subtitle fades out; the chip then settles with a small bounce and keeps only
  // the main title. Monitor ids already seen in this tab never replay, so an SSE
  // reconnect or a repeated push is silent. A stop, a replacement monitor, or
  // reduced motion cancels the card with its timers and animations. Text only.
  if (shell && daemonBridgeEnabled && window.WsDaemonGuide && window.WsDaemonGuide.hooks) (function () {
    var G = window.WsDaemonGuide, I = G.internals, H = G.hooks;
    var POP_MS = 340, HOLD_MS = 1050, FLY_MS = 560, SETTLE_MS = 340, SEEN_MAX = 64;
    var seen = new Set(); // monitor ids whose card was already handled in this tab
    var cur = null; // {id, root, card, title, sub, anims, timers}
    var settleAnim = null; // the chip's landing bounce, cancelled with the card

    function reduced() {
      try { return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches); } catch (_) { return false; }
    }
    function remember(id) {
      seen.add(id);
      if (seen.size > SEEN_MAX) seen.delete(seen.values().next().value);
    }
    function play(c, el, frames, opts) {
      if (!el || typeof el.animate !== "function") return null;
      try {
        var a = el.animate(frames, opts);
        if (c) c.anims.push(a);
        return a;
      } catch (_) { return null; }
    }
    function later(c, fn, ms) {
      c.timers.push(setTimeout(function () { if (cur === c) fn(); }, ms));
    }
    // cancel drops the running card at once: timers, animations, and its node.
    function cancelSettle() {
      var a = settleAnim;
      settleAnim = null;
      if (a) { try { a.cancel(); } catch (_) {} }
    }
    function cancel() {
      var c = cur;
      if (!c) return;
      cur = null;
      c.timers.forEach(clearTimeout);
      c.anims.forEach(function (a) { try { a.cancel(); } catch (_) {} });
      c.root.remove();
      var chip = I.chip();
      if (chip) chip.removeAttribute("data-intro");
    }

    function node(cls, text) {
      var el = doc.createElement("div");
      el.className = cls;
      if (text) el.textContent = text;
      return el;
    }
    function build(info) {
      var root = node("dg-intro"), card = node("dg-intro-card");
      root.setAttribute("role", "status");
      var title = node("dg-intro-title", info.title);
      var sub = info.subtitle ? node("dg-intro-sub", info.subtitle) : null;
      var sheen = node("dg-intro-sheen");
      sheen.setAttribute("aria-hidden", "true");
      var rule = node("dg-intro-rule");
      rule.setAttribute("aria-hidden", "true");
      [rule, title, sub, sheen].forEach(function (n) { if (n) card.appendChild(n); });
      root.appendChild(card);
      return { root: root, card: card, title: title, sub: sub };
    }

    // settle plays the landing bounce on the compact chip.
    function settle(chip) {
      var t = chip.style.transform ? chip.style.transform + " " : "";
      cancelSettle();
      settleAnim = play(null, chip, [
        { opacity: 0.3, transform: t + "scale(.88)" },
        { opacity: 1, transform: t + "scale(1.08)", offset: 0.55 },
        { opacity: 1, transform: t + "scale(1)" }
      ], { duration: SETTLE_MS, easing: "cubic-bezier(.3, .9, .4, 1)" });
    }
    function land(c) {
      var chip = I.chip();
      if (chip) {
        chip.removeAttribute("data-intro");
        settle(chip);
      }
      later(c, cancel, 90);
    }
    // fly measures the card (First) and the chip's slot (Last), then runs the
    // inverse as one spring transform; the subtitle fades while the card shrinks.
    function fly(c) {
      var layout = G.layout, to = layout && layout.placeChip && layout.placeChip();
      if (!I.chip() || !to) { cancel(); return; }
      var r = c.card.getBoundingClientRect();
      if (!(r.width > 0 && r.height > 0)) { land(c); return; }
      var dx = to.x + to.w / 2 - (r.left + r.width / 2), dy = to.y + to.h / 2 - (r.top + r.height / 2);
      play(c, c.card, [
        { transform: "none", opacity: 1 },
        { transform: "translate(" + dx + "px," + dy + "px) scale(" + to.w / r.width + "," + to.h / r.height + ")", opacity: 1, offset: 0.88 },
        { transform: "translate(" + dx + "px," + dy + "px) scale(" + to.w / r.width + "," + to.h / r.height + ")", opacity: 0 }
      ], { duration: FLY_MS, easing: "cubic-bezier(.3, 1.3, .5, 1)", fill: "forwards" });
      play(c, c.title, [{ opacity: 1 }, { opacity: 1, offset: 0.35 }, { opacity: 0 }], { duration: FLY_MS, fill: "forwards" });
      if (c.sub) {
        play(c, c.sub, [{ opacity: 1, transform: "none" }, { opacity: 0, transform: "translateY(-6px)" }], { duration: 240, easing: "ease-in", fill: "forwards" });
      }
      later(c, function () { land(c); }, FLY_MS - 70);
    }
    function start(id, info) {
      cancel();
      cancelSettle();
      var chip = I.chip();
      if (!chip || reduced()) return; // the compact chip shows at once
      chip.setAttribute("data-intro", "1");
      var n = build(info);
      I.ensureLayer().appendChild(n.root);
      I.placeLayer();
      var c = cur = { id: id, root: n.root, card: n.card, title: n.title, sub: n.sub, anims: [], timers: [] };
      if (G.layout) G.layout.placeChip();
      play(c, n.card, [
        { opacity: 0, transform: "translateY(12px) scale(.7)" },
        { opacity: 1, transform: "translateY(0) scale(1)" }
      ], { duration: POP_MS, easing: "cubic-bezier(.34, 1.56, .64, 1)", fill: "backwards" });
      later(c, function () { fly(c); }, POP_MS + HOLD_MS);
    }
    // playLocal shows the card for a client-run tour (the Home setup wizard),
    // which has no monitor chip to fly into: pop in, hold, fade out. The
    // monitor hook leaves a local card alone; a live monitor's card replaces it.
    var FADE_MS = 260;
    function playLocal(info) {
      if (!info || !info.title || reduced()) return false;
      cancel();
      cancelSettle();
      var n = build({ title: String(info.title).slice(0, 120), subtitle: String(info.subtitle || "").slice(0, 240) });
      I.ensureLayer().appendChild(n.root);
      I.placeLayer();
      var c = cur = { id: "", local: true, root: n.root, card: n.card, title: n.title, sub: n.sub, anims: [], timers: [] };
      play(c, n.card, [
        { opacity: 0, transform: "translateY(12px) scale(.7)" },
        { opacity: 1, transform: "translateY(0) scale(1)" }
      ], { duration: POP_MS, easing: "cubic-bezier(.34, 1.56, .64, 1)", fill: "backwards" });
      later(c, function () {
        play(c, n.card, [{ opacity: 1, transform: "none" }, { opacity: 0, transform: "translateY(-8px) scale(.96)" }],
          { duration: FADE_MS, easing: "ease-in", fill: "forwards" });
        later(c, cancel, FADE_MS);
      }, POP_MS + HOLD_MS);
      return true;
    }

    // The monitor hook runs after every chip render with the live monitor ids
    // and their titles.
    H.monitor = function (st) {
      var live = (st && st.live) || [], info = (st && st.info) || {};
      if (cur && !cur.local && live.indexOf(cur.id) < 0) cancel();
      if (!cur && !live.length) cancelSettle();
      var fresh = live.filter(function (id) { return !seen.has(id); });
      fresh.forEach(remember);
      var first = fresh.filter(function (id) { return info[id] && info[id].title; })[0];
      if (first) start(first, info[first]);
    };
    G.intro = {
      cancel: cancel,
      play: playLocal,
      stats: function () { return { active: !!cur, id: cur ? cur.id : "", local: !!(cur && cur.local), seen: seen.size }; }
    };
  })();
