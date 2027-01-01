// Dot rail: trimmed port of dashboard-board-dial.js. Proposed delta: a non-interactive 1:1 title legend (.d-bdial-fly).
(function () {
  var MAX = 18, SLOT = 22, REST_H = 292, PITCH = { a: 16, b: 16, c: 17 };
  var ICONS = {
    topic: '<path d="M3.2 4.2h9.6a1.4 1.4 0 0 1 1.4 1.4v4.6a1.4 1.4 0 0 1-1.4 1.4H7.2l-2.6 2v-2H3.2a1.4 1.4 0 0 1-1.4-1.4V5.6a1.4 1.4 0 0 1 1.4-1.4Z"/>',
    closed: '<circle cx="8" cy="8" r="5.6"/><path d="M5.6 8.2l1.7 1.7 3.2-3.4"/>',
    term: '<rect x="2.2" y="3" width="11.6" height="10" rx="1.8"/><path d="M5 6.4L7.2 8.2 5 10M8.6 10h2.6"/>',
    file: '<path d="M4.2 2.4h5.2l3 3v8.2a1 1 0 0 1-1 1H4.2a1 1 0 0 1-1-1V3.4a1 1 0 0 1 1-1ZM9.4 2.4v3h3"/>',
    diff: '<rect x="2.4" y="2.6" width="11.2" height="10.8" rx="1.8"/><path d="M6 6.2h4M8 4.4v3.6M6 10.6h4"/>',
    note: '<rect x="2.6" y="2.6" width="10.8" height="10.8" rx="1.8"/><path d="M5.2 6h5.6M5.2 8.6h5.6M5.2 11.2h3.4"/>'
  };
  function el(tag, cls, text) { var n = document.createElement(tag); if (cls) n.className = cls; if (text != null) n.textContent = text; return n; }
  function fmt(i) { return "#" + String(i + 1).padStart(2, "0"); }
  function attr(n, k, v) { if (v == null) n.removeAttribute(k); else n.setAttribute(k, v); }

  window.BoardDial = function (host, opts) {
    var items = [], active = 0, winStart = 0, count = 0, stride = PITCH.a, option = "a", closedMore = 0;
    var rows = [], pointerY = null, pinned = false, hold = false, scrub = null, swallow = false, wheelAcc = 0, wheelAt = 0;
    var nav = el("nav", "d-board-dial"); nav.id = "bdial"; nav.setAttribute("aria-label", "보드 패널"); nav.hidden = true;
    var reticle = el("div", "d-board-dial-reticle"); reticle.setAttribute("aria-hidden", "true");
    var mask = el("div", "d-board-dial-mask"), track = el("div", "d-board-dial-track");
    // The legend is decorative: the dots already carry the titles as aria-label.
    var fly = el("div", "d-bdial-fly"); fly.setAttribute("aria-hidden", "true");
    var mist = el("div", "d-bdial-mist"), spot = el("div", "d-bdial-spot"), labels = el("div", "d-bdial-labels");
    var above = el("div", "d-bdial-cue up"), below = el("div", "d-bdial-cue down"), more = el("div", "d-bdial-cue more");
    fly.append(mist, spot, labels, above, below, more);
    mask.appendChild(track); nav.append(reticle, mask, fly); host.appendChild(nav);
    var tip = el("div", "d-board-dial-tip"); tip.setAttribute("role", "tooltip"); tip.hidden = true; document.body.appendChild(tip);

    function isOpen() { return nav.hasAttribute("data-open"); }
    function clamp(v, lo, hi) { return Math.max(lo, Math.min(hi, v)); }

    // The nav height is the same at rest and open, so opening never moves the hover zone.
    function measure() {
      count = Math.min(MAX, items.length);
      var avail = Math.max(120, host.clientHeight - 16);
      stride = Math.max(11, Math.min(PITCH[option], Math.floor((avail - 44) / Math.max(1, count))));
      nav.style.height = Math.max(Math.min(REST_H, avail), count * stride + 8) + "px";
      nav.style.setProperty("--s", stride + "px");
      nav.style.setProperty("--h", count * stride + "px");
    }
    function slotY(k) { return (k - (count - 1) / 2) * stride; } // slot center, from the nav center
    function slotAt(y) {
      var r = nav.getBoundingClientRect(), k = Math.floor((y - (r.top + r.height / 2 - count * stride / 2)) / stride);
      return k;
    }
    function hoverSlot() {
      if (!isOpen()) return -1;
      if (pointerY != null) { var k = slotAt(pointerY); return k >= 0 && k < count ? k : -1; }
      var f = nav.querySelector(".d-board-dial-dot:focus-visible");
      if (f) return +f.dataset.idx - winStart;
      // pinned preview: a fixed sample row a few dots above the active one
      return pinned ? clamp(active - winStart - 3, 0, count - 1) : -1;
    }
    function paintHover() {
      var h = hoverSlot(), center = h >= 0 ? h : active - winStart;
      for (var k = 0; k < rows.length; k++) {
        rows[k].classList.toggle("hov", k === h);
        attr(rows[k], "data-near", Math.abs(k - center) <= 2 ? Math.abs(k - center) : null);
        if (track.children[k]) track.children[k].classList.toggle("hov", k === h);
      }
      spot.style.top = "calc(50% + " + slotY(center) + "px)";
    }
    function paintLabels() {
      while (rows.length < count) {
        var r = el("div", "d-bdial-row"); r.append(el("span", "d-bdial-title"), el("span", "d-bdial-meta"));
        labels.appendChild(r); rows.push(r);
      }
      while (rows.length > count) labels.removeChild(rows.pop());
      rows.forEach(function (r, k) {
        var i = winStart + k, it = items[i], meta = [];
        r.style.top = "calc(50% + " + (slotY(k) - stride / 2) + "px)";
        r.dataset.row = i;
        r.firstChild.textContent = it.title;
        if (it.openAsks) meta.push("·" + it.openAsks);
        if (it.type === "card") meta.push("도킹"); else if (it.state === "closed") meta.push("종료");
        r.lastChild.textContent = option === "c" ? meta.join(" ") : "";
        attr(r, "data-closed", it.state === "closed" ? "1" : null);
        attr(r, "aria-current", i === active ? "true" : null);
      });
      var rest = items.length - winStart - count;
      above.textContent = winStart > 0 ? "▲ " + winStart : "";
      below.textContent = rest > 0 ? "▼ " + rest : "";
      more.textContent = closedMore ? "+" + closedMore + " 종료 토픽" : "";
    }
    function paint() {
      var n = items.length, open = isOpen(), pitch = open ? stride : SLOT;
      if (!n) return;
      // Normally the window follows the active item. After a click or drag it stays put, so the
      // dot under the pointer does not move away.
      if (!hold && !scrub) winStart = active - Math.floor(MAX / 2);
      else winStart = clamp(winStart, active - MAX + 1, active);
      winStart = clamp(winStart, 0, Math.max(0, n - MAX));
      var end = winStart + count;
      while (track.children.length < count) {
        var b = el("button", "d-board-dial-dot"); b.type = "button";
        var ic = el("span", "d-board-dial-ic"); ic.setAttribute("aria-hidden", "true");
        b.append(ic, el("span", "d-board-dial-tick")); track.appendChild(b);
      }
      for (var k = 0; k < count; k++) {
        var d = track.children[k], i = winStart + k, it = items[i], dist = Math.abs(i - active);
        d.style.top = (i * pitch) + "px"; d.style.height = pitch + "px"; d.style.marginTop = (-pitch / 2) + "px";
        var icon = it.type === "card" ? it.kind : it.state === "closed" ? "closed" : "topic";
        if (d._icon !== icon) { d._icon = icon; d.firstChild.innerHTML = '<svg viewBox="0 0 16 16">' + ICONS[icon] + '</svg><span class="d-board-dial-ring"></span>'; }
        attr(d, "data-idx", i); attr(d, "data-vtier", Math.min(5, dist));
        attr(d, "data-ask", it.openAsks ? "1" : null); attr(d, "data-closed", it.state === "closed" ? "1" : null);
        attr(d, "data-edge", (k === 0 && winStart > 0) || (i === end - 1 && end < n) ? "1" : null);
        attr(d, "aria-label", it.title); attr(d, "aria-current", dist === 0 ? "true" : null);
      }
      track.style.transform = "translate3d(0," + (open ? -(winStart + (count - 1) / 2) * stride : -active * SLOT) + "px,0)";
      reticle.style.top = open ? "calc(50% + " + slotY(active - winStart) + "px)" : "";
      reticle.style.height = open ? stride + "px" : "";
      // While closing, the legend keeps its last content for the short fade-out.
      if (open) { paintLabels(); paintHover(); }
    }
    // One source of truth for "the legend is visible". Never :focus-within: a mouse click must not stick.
    function sync() {
      var want = !nav.hidden && !nav.hasAttribute("data-dismissed") &&
        (pinned || !!scrub || nav.matches(":hover") || !!nav.querySelector(":focus-visible"));
      if (want === isOpen()) { if (want) paintHover(); return; }
      if (want) { hold = false; tip.hidden = true; }
      attr(nav, "data-open", want ? "" : null); paint();
    }
    function mark(i) { active = i; paint(); }
    function pick(i) { if (i < 0 || i >= items.length) return; mark(i); opts.onPick(i); }

    function showTip(dot) {
      if (isOpen()) { tip.hidden = true; return; }
      var i = +dot.dataset.idx, it = items[i]; tip.textContent = "";
      tip.append(el("span", "d-board-dial-tip-idx", fmt(i)), el("span", "d-board-dial-tip-title", it.title));
      tip.hidden = false;
      var r = dot.getBoundingClientRect(), t = tip.getBoundingClientRect();
      tip.style.transform = "translate3d(" + Math.round(Math.max(8, r.left - t.width - 8)) + "px," + Math.round(r.top + r.height / 2 - t.height / 2) + "px,0)";
    }
    function undismiss() { nav.removeAttribute("data-dismissed"); }
    function dismiss() {
      nav.setAttribute("data-dismissed", ""); tip.hidden = true;
      if (pinned) { pinned = false; opts.onUnpin(); }
      sync();
    }

    nav.addEventListener("pointerenter", function (e) { pointerY = e.clientY; undismiss(); sync(); });
    nav.addEventListener("pointermove", function (e) { pointerY = e.clientY; if (isOpen()) paintHover(); });
    nav.addEventListener("pointerleave", function () { pointerY = null; hold = false; undismiss(); tip.hidden = true; sync(); });
    nav.addEventListener("pointerover", function (e) { var d = e.target.closest(".d-board-dial-dot"); if (d && !scrub) showTip(d); });
    nav.addEventListener("focusin", function () { sync(); });
    nav.addEventListener("focusout", function (e) { if (!nav.contains(e.relatedTarget)) { undismiss(); setTimeout(sync, 0); } });
    // Escape must also work when the legend is only hover-open (focus elsewhere).
    document.addEventListener("keydown", function (e) { if (e.key === "Escape" && isOpen()) dismiss(); });
    nav.addEventListener("keydown", function (e) {
      var next;
      if (e.key === "ArrowUp") next = Math.max(0, active - 1);
      else if (e.key === "ArrowDown") next = Math.min(items.length - 1, active + 1);
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = items.length - 1;
      else return;
      e.preventDefault(); undismiss(); hold = false; pointerY = null; pick(next); sync();
      var d = track.children[next - winStart]; if (d) d.focus({ preventScroll: true });
      paintHover();
    });
    nav.addEventListener("click", function (e) {
      if (swallow) { swallow = false; return; }
      var dot = e.target.closest(".d-board-dial-dot");
      if (dot) { hold = isOpen(); pick(+dot.dataset.idx); }
    });
    nav.addEventListener("wheel", function (e) {
      e.preventDefault();
      var now = Date.now(); if (now - wheelAt > 200) wheelAcc = 0; wheelAt = now;
      wheelAcc += e.deltaY * (e.deltaMode ? 40 : 1);
      if (Math.abs(wheelAcc) >= 40) { hold = false; pick(active + (wheelAcc > 0 ? 1 : -1)); wheelAcc = 0; }
    }, { passive: false });
    nav.addEventListener("pointerdown", function (e) {
      if (e.button !== 0) return;
      pointerY = e.clientY;
      scrub = { id: e.pointerId, y: e.clientY, moved: false };
    });
    // Drag: the item under the pointer becomes active; one step past either end slides the window.
    document.addEventListener("pointermove", function (e) {
      if (!scrub || e.pointerId !== scrub.id) return;
      if (!scrub.moved) {
        if (Math.abs(e.clientY - scrub.y) <= 4) return;
        scrub.moved = true; nav.setAttribute("data-scrub", "1"); tip.hidden = true;
        try { nav.setPointerCapture(scrub.id); } catch (x) {}
        sync();
      }
      pointerY = e.clientY;
      var i = clamp(winStart + clamp(slotAt(e.clientY), -1, count), 0, items.length - 1);
      if (i !== active) pick(i); else paintHover();
    });
    function endScrub(e) {
      if (!scrub || e.pointerId !== scrub.id) return;
      if (scrub.moved) { swallow = true; hold = true; setTimeout(function () { swallow = false; }, 0); }
      scrub = null; nav.removeAttribute("data-scrub");
      var r = nav.getBoundingClientRect();
      if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) pointerY = null;
      setTimeout(sync, 0);
    }
    document.addEventListener("pointerup", endScrub);
    document.addEventListener("pointercancel", endScrub);
    window.addEventListener("resize", function () { if (items.length) { measure(); paint(); } });

    return {
      set: function (data, idx) {
        items = data.items; closedMore = data.closedMore; nav.hidden = items.length <= 1;
        track.textContent = ""; measure(); mark(idx); sync();
      },
      clear: function () { items = []; nav.hidden = true; nav.removeAttribute("data-open"); },
      follow: function (i) { if (i === active || scrub) return; hold = false; mark(i); },
      option: function (o) { option = o; if (items.length) { measure(); paint(); } },
      pin: function (on) { pinned = on; undismiss(); sync(); }
    };
  };
})();
