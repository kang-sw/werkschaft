// Tier Routing wire drag and drop. Dragging a group card, a leaf source card,
// a concrete tier segment of the horizontal 4-split strip, a project bare-size
// row, or an exception pin onto a terminal (harness card, size chip, bundle,
// Caller, or @lead), a group card, or one of their tier pins/drop segments.
// Outer card margins carry the wildcard "*" drop (and multi-tier cards the
// wildcard grab), while the four centered strip zones carry explicit S/M/L/XL
// routes. Every drop zone is judged when the drag starts (self, cycle, and
// hop-limit refusals dim the zone and say why in the tip), lane previews follow
// the cursor, and Esc cancels. While a drag is active near any edge of the
// graph viewport, a phased Read -> Compute -> Write frame loop pans the
// scrollport and re-evaluates the drop target under the stationary pointer.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const THRESHOLD = 5, HOTZONE = 52, MAX_PAN_STEP = 18;
  let attachSeq = 0;

  function clamp(value, min, max) { return Math.max(min, Math.min(max, value)); }
  function edgeSpeed(distance) {
    if (distance < 0 || distance >= HOTZONE) return 0;
    const proximity = (HOTZONE - distance) / HOTZONE;
    return Math.max(1, Math.round(MAX_PAN_STEP * proximity * proximity));
  }
  // panPlan computes one frame's clamped scroll deltas for a pointer near any
  // of the four visible viewport edges. Velocity ramps quadratically toward
  // the edge and is capped at MAX_PAN_STEP pixels per axis per frame.
  function panPlan(box, x, y) {
    if (!box) return { dx: 0, dy: 0 };
    const width = box.width || 0, height = box.height || 0;
    if (width <= 0 || height <= 0) return { dx: 0, dy: 0 };
    const left = box.left, top = box.top, right = left + width, bottom = top + height;
    const maxLeft = Math.max(0, (box.scrollWidth || 0) - width);
    const maxTop = Math.max(0, (box.scrollHeight || 0) - height);
    const scrollLeft = box.scrollLeft || 0, scrollTop = box.scrollTop || 0;
    let dx = 0, dy = 0;
    if (y >= top && y <= bottom) {
      if (x >= left - HOTZONE && x <= left + HOTZONE) {
        const speed = edgeSpeed(Math.abs(x - left));
        if (speed && scrollLeft > 0) dx = -speed;
      } else if (x >= right - HOTZONE && x <= right + HOTZONE) {
        const speed = edgeSpeed(Math.abs(right - x));
        if (speed && scrollLeft < maxLeft) dx = speed;
      }
    }
    if (x >= left && x <= right) {
      if (y >= top - HOTZONE && y <= top + HOTZONE) {
        const speed = edgeSpeed(Math.abs(y - top));
        if (speed && scrollTop > 0) dy = -speed;
      } else if (y >= bottom - HOTZONE && y <= bottom + HOTZONE) {
        const speed = edgeSpeed(Math.abs(bottom - y));
        if (speed && scrollTop < maxTop) dy = speed;
      }
    }
    const nextLeft = clamp(scrollLeft + dx, 0, maxLeft);
    const nextTop = clamp(scrollTop + dy, 0, maxTop);
    return { dx: nextLeft - scrollLeft, dy: nextTop - scrollTop };
  }

  function attach(host) {
    const S = host.S, root = host.root;
    const rubber = G.el("div", "rubber"), tip = G.el("div", "dragtip");
    const svg = G.svgEl("svg"), path = G.svgEl("path"), dot = G.svgEl("circle");
    path.setAttribute("class", "rubber-path");
    dot.setAttribute("r", "4");
    dot.setAttribute("class", "rubber-dot");
    svg.append(path, dot);
    rubber.append(svg, tip);
    root.append(rubber);
    let pending = null;
    let pointer = { x: 0, y: 0 };
    let pointerRev = 0, dragSerial = 0, jobEpoch = 0;
    let readQueued = false;
    const activeHandles = [];
    const owner = "tier-routing-drag-" + (++attachSeq);
    const listeners = function (on) {
      const act = on ? "addEventListener" : "removeEventListener";
      window[act]("pointermove", onMove);
      window[act]("pointerup", onUp);
      window[act]("pointercancel", onCancel);
      window[act]("keydown", onKey, true);
    };
    function phased() {
      return typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function";
    }
    function remember(handle) {
      if (handle && typeof handle.cancel === "function") activeHandles.push(handle);
      return handle;
    }
    function forget(handle) {
      const at = activeHandles.indexOf(handle);
      if (at >= 0) activeHandles.splice(at, 1);
    }
    function cancelAllJobs() {
      jobEpoch++;
      activeHandles.forEach(function (handle) {
        try { handle.cancel(); } catch (error) { /* scheduler already retired it */ }
      });
      activeHandles.length = 0;
      readQueued = false;
      if (window.wsLayoutScheduler && typeof window.wsLayoutScheduler.cancelOwner === "function") {
        try { window.wsLayoutScheduler.cancelOwner(owner); } catch (error) { /* scheduler already gone */ }
      }
    }
    root.addEventListener("pointerdown", function (e) {
      if (e.button !== 0 || S.drag || !host.editable) return;
      if (e.target.closest("select, option, input, button, .insp, a")) return;
      const node = e.target.closest("[data-node]"), row = e.target.closest("[data-bare]");
      let src = null;
      if (node) {
        const grab = e.target.closest("[data-tier-grab]");
        const chip = e.target.closest("[data-selector]");
        const selector = grab ? grab.dataset.tierGrab : chip ? chip.dataset.selector : "*";
        src = { type: "node", name: node.dataset.node, selector: selector, el: node };
      } else if (row) src = { type: "bare", size: row.dataset.bare, el: row };
      if (!src) return;
      pending = { src: src, x: e.clientX, y: e.clientY, port: !!e.target.closest("[data-port]") };
      listeners(true);
      if (pending.port) e.preventDefault();
    });

    function center(el) {
      const r = el.getBoundingClientRect();
      return { x: r.left + r.width / 2, y: r.top + r.height / 2, tier: "" };
    }
    function rectCenter(el) {
      const r = el.getBoundingClientRect();
      return { x: r.left + r.width / 2, y: r.top + r.height / 2, tier: "*" };
    }
    function sourcePins(src) {
      if (src.type === "bare") {
        const port = src.el.querySelector("[data-port]");
        const c = port ? center(port) : rectCenter(src.el);
        c.tier = "*";
        return [c];
      }
      const selector = src.selector || "*";
      const outs = Array.from(src.el.querySelectorAll("[data-pin-out]"));
      if (selector !== "*") {
        const match = outs.find(function (p) { return p.dataset.pinOut === selector; });
        if (match) { const c = center(match); c.tier = selector; return [c]; }
        // An idle tier pin exists only when that selector has an explicit
        // edge; preview from its virtual anchor on the card edge instead.
        const r = src.el.getBoundingClientRect();
        const anchor = M.pinAnchor ? M.pinAnchor(selector) : 0.5;
        return [{ x: r.right, y: r.top + r.height * anchor, tier: selector }];
      }
      const single = outs.find(function (p) { return p.dataset.pinOut === "single"; });
      if (single) { const c = center(single); c.tier = "single"; return [c]; }
      // Wildcard fallback drags from the surrounding card margin and previews
      // from the outer edge center, matching the fallback wire anchor.
      const r = src.el.getBoundingClientRect();
      return [{ x: r.right, y: r.top + r.height / 2, tier: "*" }];
    }
    function curve(f, x2, y2) {
      const dx = Math.max(40, Math.abs(x2 - f.x) / 2);
      return "M" + f.x + "," + f.y + " C" + (f.x + dx) + "," + f.y + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2;
    }
    function onMove(e) {
      if (!pending) return;
      if (!S.drag) {
        if (Math.hypot(e.clientX - pending.x, e.clientY - pending.y) < THRESHOLD) return;
        start(pending.src);
      }
      if (phased()) {
        pointer = { x: e.clientX, y: e.clientY };
        pointerRev++;
        requestRead();
      } else update(e);
    }
    function zoneValue(z) { return z.dataset.drop || z.dataset.dropSlot || ""; }
    function judge(src, zone) { return M.evalDrop(S.view, src, zoneValue(zone)); }
    function start(src) {
      cancelAllJobs();
      dragSerial++;
      S.drag = { src: src, hot: null, pins: null, from: null };
      host.setHover(null);
      document.body.classList.add("tr-dragging");
      root.classList.add("dragging");
      root.dataset.dragTier = src.selector || "*";
      src.el.classList.add("drag-src");
      root.querySelectorAll("[data-drop], [data-drop-slot]").forEach(function (z) {
        const r = judge(src, z);
        z.dataset.ok = r.ok ? "1" : "0";
        z.classList.add(r.ok ? "dz-ok" : "dz-no");
      });
      rubber.classList.add("on");
    }
    function zoneAt(x, y) {
      const ef = document.elementFromPoint;
      const t = ef ? ef.call(document, x, y) : null;
      const z = t && t.closest ? t.closest("[data-drop], [data-drop-slot]") : null;
      return z && root.contains(z) ? z : null;
    }
    function hotParent(z) {
      const p = z.parentElement || z.parentNode;
      return p && p.closest ? (p.closest(".term") || p.closest("[data-node]")) : null;
    }
    function setHot(z) {
      const d = S.drag;
      if (!d || d.hot === z) return;
      if (d.hot) {
        d.hot.classList.remove("dz-hot");
        const par = hotParent(d.hot);
        if (par) par.classList.remove("dz-hot-parent");
      }
      d.hot = z;
      if (z) {
        z.classList.add("dz-hot");
        const par = hotParent(z);
        if (par) par.classList.add("dz-hot-parent");
      }
    }
    function pinIn(card, slot) {
      if (!card) return null;
      return card.querySelector('[data-pin-in="' + slot + '"]') || card.querySelector('[data-pin-in="single"]');
    }
    function effectiveSlot(slot, src) {
      return slot === "*" && src && src.selector && src.selector !== "*" ? src.selector : slot;
    }
    function snapPoint(z, src, res) {
      const card = z.classList.contains("term") || z.classList.contains("node") ? z : (z.closest(".term") || z.closest("[data-node]"));
      if (z.classList.contains("pin")) {
        const slot = effectiveSlot(z.dataset.pinIn, src);
        const pin = pinIn(card, slot) || z;
        return center(pin);
      }
      if (z.dataset.dropSlot) {
        const slot = effectiveSlot(z.dataset.dropTier || String(z.dataset.dropSlot).split(":").pop(), src);
        const pin = pinIn(card, slot);
        if (pin) return center(pin);
        const r = z.getBoundingClientRect();
        return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
      }
      const cardEl = card || z;
      const cr = cardEl.getBoundingClientRect();
      let slot = "";
      const ptr = res && res.ptr || "";
      const m = /[:.](small|medium|large|xlarge|\*)$/.exec(ptr);
      if (m && m[1] !== "*") slot = m[1];
      else if (m && m[1] === "*") slot = src && src.selector && src.selector !== "*" ? src.selector : "*";
      if (slot && slot !== "*") {
        const pin = pinIn(card, slot);
        if (pin) return center(pin);
      }
      if (card) {
        const single = card.querySelector('[data-pin-in="single"]');
        if (single) return center(single);
      }
      // Outer-margin wildcard drops (and 4-slot wildcard fallbacks) snap to
      // the target card's left edge center, matching the wire's headIn anchor.
      return { x: cr.left, y: cr.top + cr.height / 2 };
    }
    function evaluate(x, y) {
      const d = S.drag;
      if (!d) return null;
      const pins = sourcePins(d.src);
      d.pins = pins;
      d.from = pins[0];
      const z = zoneAt(x, y);
      let x2 = x, y2 = y, cls = "", text = "";
      const name = d.src.type === "node"
        ? d.src.name + (d.src.selector && d.src.selector !== "*" ? " · " + M.sh(d.src.selector) : "")
        : tr("js.settings.tier_routing.bare.title") + " " + d.src.size;
      if (z) {
        const r = judge(d.src, z);
        if (r.ok) {
          const pt = snapPoint(z, d.src, r);
          x2 = pt.x;
          y2 = pt.y;
          cls = "ok";
          text = name + " → " + r.text;
        } else {
          cls = "no";
          text = "✕ " + r.reason;
        }
      } else text = tr("js.settings.tier_routing.drop.hint");
      return {
        z: z, x2: x2, y2: y2, cls: cls, text: text,
        tipLeft: Math.min(window.innerWidth - 20, x + 14), tipTop: y + 16
      };
    }
    function paint(ui) {
      const d = S.drag;
      if (!d || !ui || !d.from) return;
      setHot(ui.z);
      tip.textContent = ui.text;
      tip.className = "dragtip " + ui.cls;
      tip.style.left = ui.tipLeft + "px";
      tip.style.top = ui.tipTop + "px";
      const f = d.from;
      path.setAttribute("d", curve(f, ui.x2, ui.y2));
      path.setAttribute("class", "rubber-path " + ui.cls);
      dot.setAttribute("cx", ui.x2);
      dot.setAttribute("cy", ui.y2);
      dot.setAttribute("class", "rubber-dot " + ui.cls);
    }
    function update(e) {
      paint(evaluate(e.clientX, e.clientY));
    }
    function requestRead() {
      if (!phased() || !S.drag || readQueued) return;
      readQueued = true;
      const serial = dragSerial, epoch = jobEpoch;
      let handle = null;
      handle = remember(window.wsReadPhase(function () {
        if (handle) forget(handle);
        readQueued = false;
        if (epoch !== jobEpoch || !S.drag || serial !== dragSerial) return;
        readFrame(serial);
      }, { owner: owner, key: "drag-read" }));
    }
    function readFrame(serial) {
      const gscroll = root.querySelector(".gscroll");
      let box = null, pan = { dx: 0, dy: 0 };
      if (gscroll) {
        const rect = gscroll.getBoundingClientRect();
        box = {
          left: rect.left, top: rect.top,
          width: gscroll.clientWidth, height: gscroll.clientHeight,
          scrollWidth: gscroll.scrollWidth, scrollHeight: gscroll.scrollHeight,
          scrollLeft: gscroll.scrollLeft, scrollTop: gscroll.scrollTop
        };
        pan = panPlan(box, pointer.x, pointer.y);
      }
      const ui = evaluate(pointer.x, pointer.y);
      const rev = pointerRev, epoch = jobEpoch;
      let writeHandle = null;
      writeHandle = remember(window.wsWritePhase(function () {
        if (writeHandle) forget(writeHandle);
        if (epoch !== jobEpoch || !S.drag || serial !== dragSerial) return;
        let panned = false;
        const liveScroll = root.querySelector(".gscroll");
        if (liveScroll && box && (pan.dx || pan.dy)) {
          liveScroll.scrollLeft = box.scrollLeft + pan.dx;
          liveScroll.scrollTop = box.scrollTop + pan.dy;
          panned = true;
        }
        paint(ui);
        if ((panned || pointerRev !== rev) && S.drag && serial === dragSerial) requestRead();
      }, { owner: owner, key: "drag-write" }));
    }
    function end() {
      cancelAllJobs();
      dragSerial++;
      listeners(false);
      pending = null;
      pointer = { x: 0, y: 0 };
      document.body.classList.remove("tr-dragging");
      root.classList.remove("dragging");
      if (root.dataset) delete root.dataset.dragTier;
      rubber.classList.remove("on");
      root.querySelectorAll(".dz-ok, .dz-no, .dz-hot, .dz-hot-parent, .drag-src").forEach(function (n) {
        n.classList.remove("dz-ok", "dz-no", "dz-hot", "dz-hot-parent", "drag-src");
        delete n.dataset.ok;
      });
      S.drag = null;
      if (host.afterDrag) host.afterDrag();
    }
    function finishDrop(z, res, src) {
      end();
      if (!z) return;
      if (!res || !res.ok) {
        host.toast(tr("js.settings.tier_routing.drop.rejected", res ? res.reason : ""), "bad");
        z.classList.remove("shake");
        void z.offsetWidth;
        z.classList.add("shake");
        setTimeout(function () { z.classList.remove("shake"); }, 400);
        return;
      }
      host.applyDrop(src, res);
    }
    function onUp(e) {
      const d = S.drag, p = pending;
      if (!d) {
        listeners(false);
        pending = null;
        if (p && p.src.type === "node") host.toggleNode(p.src.name);
        return;
      }
      const src = d.src;
      if (phased()) {
        pointer = { x: e.clientX, y: e.clientY };
        pointerRev++;
        cancelAllJobs();
        const epoch = jobEpoch, serial = dragSerial;
        let readHandle = null;
        readHandle = remember(window.wsReadPhase(function () {
          if (readHandle) forget(readHandle);
          if (epoch !== jobEpoch || !S.drag || serial !== dragSerial) return;
          const ui = evaluate(pointer.x, pointer.y);
          const z = ui ? ui.z : null;
          const res = z ? judge(src, z) : null;
          const writeEpoch = jobEpoch;
          let writeHandle = null;
          writeHandle = remember(window.wsWritePhase(function () {
            if (writeHandle) forget(writeHandle);
            if (writeEpoch !== jobEpoch || !S.drag || serial !== dragSerial) return;
            finishDrop(z, res, src);
          }, { owner: owner, key: "drag-drop-write" }));
        }, { owner: owner, key: "drag-drop-read" }));
        return;
      }
      const z = zoneAt(e.clientX, e.clientY), res = z ? judge(src, z) : null;
      finishDrop(z, res, src);
    }
    function onCancel() {
      if (S.drag) end();
      else {
        cancelAllJobs();
        listeners(false);
        pending = null;
      }
    }
    function onKey(e) {
      if (e.key === "Escape") { e.stopPropagation(); onCancel(); }
    }
    return { cancel: onCancel };
  }

  window.WsTierDrag = { attach: attach, THRESHOLD: THRESHOLD, HOTZONE: HOTZONE, MAX_PAN_STEP: MAX_PAN_STEP, panPlan: panPlan };
})();
