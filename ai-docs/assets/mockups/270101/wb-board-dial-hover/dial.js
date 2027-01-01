// Dot rail: trimmed port of dashboard-board-dial.js. Title list (.d-bdial-fly): the proposed delta.
(function () {
  var MAX = 18, SLOT = 22;
  var STATE = { implementing: "구현 중", researching: "연구 중", discussing: "논의 중", waiting: "대기", "awaiting-confirmation": "확인 대기", closed: "종료" };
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
  function group(it) { return it.type === "card" ? "도킹 카드" : it.state === "closed" ? "종료 토픽" : "열린 토픽"; }

  window.BoardDial = function (host, opts) {
    var items = [], active = 0, winStart = 0, rows = [], option = "a";
    var wasOpen = false, closeTimer = 0, scrub = null, swallow = false, wheelAcc = 0, wheelAt = 0;
    var nav = el("nav", "d-board-dial"); nav.id = "bdial"; nav.setAttribute("aria-label", "보드 패널"); nav.hidden = true;
    var reticle = el("div", "d-board-dial-reticle"); reticle.setAttribute("aria-hidden", "true");
    var mask = el("div", "d-board-dial-mask"), track = el("div", "d-board-dial-track");
    var fly = el("div", "d-bdial-fly"), scroller = el("div", "d-bdial-scroll"), more = el("div", "d-bdial-more");
    scroller.setAttribute("role", "group"); scroller.setAttribute("aria-label", "토픽 목록");
    mask.appendChild(track); fly.append(scroller, more); nav.append(reticle, mask, fly); host.appendChild(nav);
    var tip = el("div", "d-board-dial-tip"); tip.setAttribute("role", "tooltip"); tip.hidden = true; document.body.appendChild(tip);

    function isOpen() { return !nav.hasAttribute("data-dismissed") && (nav.matches("[data-pin], [data-scrub], :hover") || !!nav.querySelector(":focus-visible")); }
    function reveal(center) {
      var row = rows[active]; if (!row) return;
      var top = row.offsetTop, h = row.offsetHeight, view = scroller.clientHeight;
      if (center) scroller.scrollTop = top - (view - h) / 2;
      else if (top < scroller.scrollTop) scroller.scrollTop = top;
      else if (top + h > scroller.scrollTop + view) scroller.scrollTop = top + h - view;
    }
    function opened() { clearTimeout(closeTimer); if (!wasOpen && isOpen()) { wasOpen = true; tip.hidden = true; reveal(true); } }
    function maybeClosed() { clearTimeout(closeTimer); closeTimer = setTimeout(function () { if (!isOpen()) wasOpen = false; }, 150); }

    function buildRows() {
      scroller.textContent = ""; rows = []; var last = null;
      items.forEach(function (it, i) {
        if (option === "c" && group(it) !== last) { last = group(it); scroller.appendChild(el("div", "d-bdial-group", last)); }
        var b = el("button", "d-bdial-row"); b.type = "button"; b.dataset.row = i;
        var closed = it.state === "closed"; if (closed) b.dataset.closed = "1";
        var dot = el("span", "d-bdial-state"); dot.dataset.state = it.type === "card" ? "card" : it.state; dot.setAttribute("aria-hidden", "true");
        b.append(dot, el("span", "d-bdial-title", it.title));
        var label = it.type === "card" ? "도킹" : STATE[it.state];
        b.title = it.title + " · " + label + (it.openAsks ? " · 미결 " + it.openAsks : "");
        if (it.openAsks) b.appendChild(el("span", "d-bdial-tag ask", "미결 " + it.openAsks));
        if (it.type === "card") b.appendChild(el("span", "d-bdial-tag", "도킹"));
        else if (closed && option === "b") b.appendChild(el("span", "d-bdial-tag", "종료"));
        else if (!closed && option === "b" && !it.openAsks) b.appendChild(el("span", "d-bdial-tag", label));
        scroller.appendChild(b); rows.push(b);
      });
    }
    function paintDots() {
      var n = items.length;
      if (!scrub || !scrub.moved) winStart = n <= MAX ? 0 : Math.max(0, Math.min(n - MAX, active - Math.floor(MAX / 2)));
      var end = Math.min(n, winStart + MAX);
      while (track.children.length < end - winStart) {
        var b = el("button", "d-board-dial-dot"); b.type = "button";
        var ic = el("span", "d-board-dial-ic"); ic.setAttribute("aria-hidden", "true");
        b.append(ic, el("span", "d-board-dial-tick")); track.appendChild(b);
      }
      for (var k = 0; k < track.children.length; k++) {
        var d = track.children[k], i = winStart + k, it = items[i], dist = Math.abs(i - active);
        d.style.top = (i * SLOT) + "px";
        var icon = it.type === "card" ? it.kind : it.state === "closed" ? "closed" : "topic";
        if (d._icon !== icon) { d._icon = icon; d.firstChild.innerHTML = '<svg viewBox="0 0 16 16">' + ICONS[icon] + '</svg><span class="d-board-dial-ring"></span>'; }
        attr(d, "data-idx", i); attr(d, "data-vtier", Math.min(5, dist));
        attr(d, "data-ask", it.openAsks ? "1" : null); attr(d, "data-closed", it.state === "closed" ? "1" : null);
        attr(d, "data-edge", (k === 0 && winStart > 0) || (i === end - 1 && end < n) ? "1" : null);
        attr(d, "aria-label", it.title); attr(d, "aria-current", dist === 0 ? "true" : null);
      }
      track.style.transform = "translate3d(0," + (-active * SLOT) + "px,0)";
    }
    function mark(i) {
      active = i; paintDots();
      rows.forEach(function (r, k) { attr(r, "aria-current", k === i ? "true" : null); });
    }
    function pick(i) { if (i < 0 || i >= items.length) return; mark(i); opts.onPick(i); }

    function showTip(dot) {
      if (isOpen()) { tip.hidden = true; return; }
      var i = +dot.dataset.idx, it = items[i]; tip.textContent = "";
      tip.append(el("span", "d-board-dial-tip-idx", fmt(i)), el("span", "d-board-dial-tip-title", it.title));
      tip.hidden = false;
      var r = dot.getBoundingClientRect(), t = tip.getBoundingClientRect();
      tip.style.transform = "translate3d(" + Math.round(Math.max(8, r.left - t.width - 8)) + "px," + Math.round(r.top + r.height / 2 - t.height / 2) + "px,0)";
    }
    function dismiss() { nav.setAttribute("data-dismissed", ""); nav.removeAttribute("data-pin"); wasOpen = false; tip.hidden = true; opts.onUnpin(); }
    function undismiss() { nav.removeAttribute("data-dismissed"); }

    nav.addEventListener("pointerenter", function () { undismiss(); opened(); });
    nav.addEventListener("pointerleave", function () { undismiss(); tip.hidden = true; maybeClosed(); });
    nav.addEventListener("pointerover", function (e) { var d = e.target.closest(".d-board-dial-dot"); if (d && !scrub) showTip(d); });
    nav.addEventListener("focusin", function (e) { if (!e.target.matches(":focus-visible")) return; opened(); var d = e.target.closest(".d-board-dial-dot"); if (d) showTip(d); });
    nav.addEventListener("focusout", function (e) { if (!nav.contains(e.relatedTarget)) { undismiss(); tip.hidden = true; maybeClosed(); } });
    // Escape must also work when the list is only hover-open (focus elsewhere).
    document.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !isOpen()) return;
      var inList = fly.contains(document.activeElement);
      dismiss();
      if (inList) { var d = track.children[active - winStart]; if (d) d.focus({ preventScroll: true }); }
    });
    nav.addEventListener("keydown", function (e) {
      if (e.key === "Escape") return;
      var row = e.target.closest(".d-bdial-row"), from = row ? +row.dataset.row : active, next;
      if (e.key === "ArrowUp") next = Math.max(0, from - 1);
      else if (e.key === "ArrowDown") next = Math.min(items.length - 1, from + 1);
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = items.length - 1;
      else return;
      e.preventDefault(); undismiss();
      if (row) { rows[next].focus(); return; } // in the list arrows move focus; Enter jumps
      pick(next); reveal(false);
      var d = track.children[next - winStart]; if (d) d.focus({ preventScroll: true });
    });
    nav.addEventListener("click", function (e) {
      if (swallow) { swallow = false; return; }
      var row = e.target.closest(".d-bdial-row"), dot = e.target.closest(".d-board-dial-dot");
      if (row) pick(+row.dataset.row); else if (dot) pick(+dot.dataset.idx);
    });
    nav.addEventListener("wheel", function (e) {
      if (fly.contains(e.target)) return; // list scrolls natively; no scrub
      e.preventDefault();
      var now = Date.now(); if (now - wheelAt > 200) wheelAcc = 0; wheelAt = now;
      wheelAcc += e.deltaY * (e.deltaMode ? 40 : 1);
      if (Math.abs(wheelAcc) >= 40) { pick(active + (wheelAcc > 0 ? 1 : -1)); wheelAcc = 0; reveal(false); }
    }, { passive: false });
    nav.addEventListener("pointerdown", function (e) {
      if (e.button !== 0 || fly.contains(e.target)) return;
      var d = e.target.closest(".d-board-dial-dot");
      scrub = { id: e.pointerId, y: e.clientY, from: d ? +d.dataset.idx : active, moved: false };
    });
    document.addEventListener("pointermove", function (e) {
      if (!scrub || e.pointerId !== scrub.id) return;
      if (!scrub.moved) {
        if (Math.abs(e.clientY - scrub.y) <= 4) return;
        scrub.moved = true; nav.setAttribute("data-scrub", "1"); tip.hidden = true;
        try { nav.setPointerCapture(scrub.id); } catch (x) {}
      }
      var i = Math.max(0, Math.min(items.length - 1, scrub.from + Math.round((e.clientY - scrub.y) / 16)));
      if (i !== active) { pick(i); reveal(false); }
    });
    function endScrub(e) {
      if (!scrub || e.pointerId !== scrub.id) return;
      if (scrub.moved) { swallow = true; setTimeout(function () { swallow = false; }, 0); }
      scrub = null; nav.removeAttribute("data-scrub"); paintDots(); maybeClosed();
    }
    document.addEventListener("pointerup", endScrub);
    document.addEventListener("pointercancel", endScrub);

    return {
      set: function (data, idx) {
        items = data.items; nav.hidden = items.length <= 1;
        more.textContent = data.closedMore ? "+" + data.closedMore + " 종료 토픽" : "";
        buildRows(); mark(idx);
      },
      clear: function () { items = []; nav.hidden = true; },
      follow: function (i) { if (i === active || scrub) return; mark(i); if (wasOpen && !nav.matches(":hover")) reveal(false); },
      option: function (o) { option = o; if (items.length) { buildRows(); mark(active); reveal(true); } },
      pin: function (on) { undismiss(); attr(nav, "data-pin", on ? "" : null); if (on) { tip.hidden = true; reveal(true); } }
    };
  };
})();
