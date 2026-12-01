// Tier routing editor drag and drop: a node card, a node's port, or a project
// bare-size row or exception chip is dragged onto a terminal (a harness card for <harness>.*, a
// size chip for <harness>.<size>, a bundle, or the caller card to clear the
// pointer, or explicit @caller/@lead cards) or onto a group. Every drop zone is judged when the drag starts
// (self, cycle, and hop-limit refusals dim the zone and say why in the tip), a
// rubber band follows the cursor, and Esc cancels. The drag only reads and
// edits through the host; the daemon validates the result on preview/save.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const THRESHOLD = 5;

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

    function listeners(on) {
      const act = on ? "addEventListener" : "removeEventListener";
      window[act]("pointermove", onMove);
      window[act]("pointerup", onUp);
      window[act]("pointercancel", onCancel);
      window[act]("keydown", onKey, true);
    }
    root.addEventListener("pointerdown", function (e) {
      if (e.button !== 0 || S.drag || !host.editable) return;
      if (e.target.closest("select, option, input, button, .insp, a")) return;
      const node = e.target.closest("[data-node]"), row = e.target.closest("[data-bare]");
      let src = null;
      if (node) {
        const chip = e.target.closest("[data-selector]");
        src = { type: "node", name: node.dataset.node, selector: chip ? chip.dataset.selector : "*", el: node };
      }
      else if (row) src = { type: "bare", size: row.dataset.bare, el: row };
      if (!src) return;
      pending = { src: src, x: e.clientX, y: e.clientY, port: !!e.target.closest("[data-port]") };
      listeners(true);
      if (pending.port) e.preventDefault();
    });

    function portCenter(src) {
      const r = src.el.querySelector("[data-port]").getBoundingClientRect();
      return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
    }
    function onMove(e) {
      if (!pending) return;
      if (!S.drag) {
        if (Math.hypot(e.clientX - pending.x, e.clientY - pending.y) < THRESHOLD) return;
        start(pending.src);
      }
      update(e);
    }
    function judge(src, zone) { return M.evalDrop(S.view, src, zone.dataset.drop, S.view.harness); }
    function start(src) {
      S.drag = { src: src, hot: null, from: portCenter(src) };
      host.setHover(null);
      document.body.classList.add("tr-dragging");
      root.classList.add("dragging");
      src.el.classList.add("drag-src");
      root.querySelectorAll("[data-drop]").forEach(function (z) {
        const r = judge(src, z);
        z.dataset.ok = r.ok ? "1" : "0";
        z.classList.add(r.ok ? "dz-ok" : "dz-no");
      });
      rubber.classList.add("on");
    }
    function zoneAt(x, y) {
      const t = document.elementFromPoint(x, y), z = t && t.closest ? t.closest("[data-drop]") : null;
      return z && root.contains(z) ? z : null;
    }
    function setHot(z) {
      const d = S.drag;
      if (d.hot === z) return;
      if (d.hot) {
        d.hot.classList.remove("dz-hot");
        const par = d.hot.parentElement && d.hot.parentElement.closest(".term");
        if (par) par.classList.remove("dz-hot-parent");
      }
      d.hot = z;
      if (z) {
        z.classList.add("dz-hot");
        const par = z.parentElement && z.parentElement.closest(".term");
        if (par) par.classList.add("dz-hot-parent");
      }
    }
    function update(e) {
      const d = S.drag, z = zoneAt(e.clientX, e.clientY);
      setHot(z);
      let x2 = e.clientX, y2 = e.clientY, cls = "";
      const name = d.src.type === "node" ? d.src.name : tr("js.settings.tier_routing.bare.title") + " " + d.src.size;
      if (z) {
        const r = judge(d.src, z), zr = z.getBoundingClientRect();
        const th = z.classList.contains("term") && z.querySelector(".th");
        const head = th ? th.getBoundingClientRect() : zr;
        if (r.ok) {
          x2 = zr.left;
          y2 = head.top + head.height / 2;
          if (z.classList.contains("tchip")) { x2 = zr.left + zr.width / 2; y2 = zr.top; }
          cls = "ok";
          tip.textContent = name + " → " + r.text;
        } else {
          cls = "no";
          tip.textContent = "✕ " + r.reason;
        }
      } else tip.textContent = tr("js.settings.tier_routing.drop.hint");
      tip.className = "dragtip " + cls;
      tip.style.left = Math.min(window.innerWidth - 20, e.clientX + 14) + "px";
      tip.style.top = (e.clientY + 16) + "px";
      const f = d.from, dx = Math.max(40, Math.abs(x2 - f.x) / 2);
      path.setAttribute("d", "M" + f.x + "," + f.y + " C" + (f.x + dx) + "," + f.y + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2);
      path.setAttribute("class", "rubber-path " + cls);
      dot.setAttribute("cx", x2);
      dot.setAttribute("cy", y2);
      dot.setAttribute("class", "rubber-dot " + cls);
    }
    function end() {
      listeners(false);
      pending = null;
      document.body.classList.remove("tr-dragging");
      root.classList.remove("dragging");
      rubber.classList.remove("on");
      root.querySelectorAll(".dz-ok, .dz-no, .dz-hot, .dz-hot-parent, .drag-src").forEach(function (n) {
        n.classList.remove("dz-ok", "dz-no", "dz-hot", "dz-hot-parent", "drag-src");
      });
      S.drag = null;
      if (host.afterDrag) host.afterDrag();
    }
    function onUp(e) {
      const d = S.drag, p = pending;
      if (!d) {
        listeners(false);
        pending = null;
        if (p && p.src.type === "node") host.toggleNode(p.src.name);
        return;
      }
      const z = zoneAt(e.clientX, e.clientY), src = d.src, res = z ? judge(src, z) : null;
      end();
      if (!z) return;
      if (!res.ok) {
        host.toast(tr("js.settings.tier_routing.drop.rejected", res.reason), "bad");
        z.classList.remove("shake");
        void z.offsetWidth;
        z.classList.add("shake");
        setTimeout(function () { z.classList.remove("shake"); }, 400);
        return;
      }
      host.applyDrop(src, res);
    }
    function onCancel() {
      if (S.drag) end();
      else { listeners(false); pending = null; }
    }
    function onKey(e) {
      if (e.key === "Escape") { e.stopPropagation(); onCancel(); }
    }
    return { cancel: onCancel };
  }

  window.WsTierDrag = { attach: attach, THRESHOLD: THRESHOLD };
})();
