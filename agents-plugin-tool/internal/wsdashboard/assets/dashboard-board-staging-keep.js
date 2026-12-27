  // --- keyed frame reuse: a changed topic keeps its unchanged entry frames --
  // An entry frame (data-doc-key entry:eN) is immutable per entry, and an item
  // frame (item:N:why:surface) is keyed per surface, so inside
  // a changed topic an incoming entry or item placeholder takes the old topic's
  // mounted frame of the same data-doc-key and the same data-srcdoc (the
  // same key need not mean the same document: image inlining and relay
  // lists change it); each old frame pairs once, so duplicate keys pair off
  // one by one. Only Element.moveBefore keeps a frame's document across a
  // move, and only between connected nodes: frameKeep moves the paired old
  // frames into a hidden holder on the page before anything detaches them,
  // and frameKept moves each into its placeholder's place, the placeholder
  // dropped, once the new section stands on the page. A placeholder that
  // stays unpaired is mounted as usual (mountFrames). A frame a graft holds
  // (frameGraft's chain) and the topic-body frame (topic:, a stable key over
  // changing content) are never paired. Without moveBefore nothing is kept.
  function frameKeep(changed) {
    if (!changed.length || !doc.body) return null;
    var move = !!doc.body.moveBefore;
    var pairs = [];
    changed.forEach(function (c) {
      // Timeline anchors can become inert gaps after an append. Replay only
      // already-admitted rows before looking for their frame placeholders;
      // the normal post-morph restore still owns folds, mounting and layout.
      if (move && window.wbHistory) window.wbHistory.prepare(c.n, window.wbHistory.capture(c.old));
      function frameKeepKey(el) {
        if (el.hasAttribute("data-mockup-sha")) return "m\n" + el.getAttribute("data-doc-key") + "\n" + el.getAttribute("data-mockup-sha");
        if (el.hasAttribute("data-srcdoc")) return "s\n" + el.getAttribute("data-doc-key") + "\n" + el.getAttribute("data-srcdoc");
        return "";
      }
      var held = c.g ? c.g.oc[0] : null, olds = {};
      var sheet = c.old.querySelector(".entry-panel[data-max]");
      var views = new Map();
      function livePanel(f) {
        var panel = f.closest(".entry-panel");
        return panel && /^p[1-9][0-9]*$/.test(panel.id) ? panel.id : "";
      }
      q('iframe.doc-frame[data-doc-key^="entry:"]:not(.doc-frame-next), iframe.doc-frame[data-doc-key^="item:"]:not(.doc-frame-next)', c.old).forEach(function (f) {
        if (f === held || (sheet && sheet.contains(f))) return;
        if (f.wbViewState) {
          var id = livePanel(f);
          if (id) views.set(id, views.has(id) ? null : f.wbViewState);
        }
        if (!move) return;
        var k = frameKeepKey(f);
        if (!k) return;
        (olds[k] = olds[k] || []).push(f);
      });
      q('div.doc-frame[data-doc-key^="entry:"], div.doc-frame[data-doc-key^="item:"]', c.n).forEach(function (p) {
        if (c.g && (p === c.g.nc[0] || (c.g.sheet && c.g.sheet.next.contains(p)))) return;
        // Scope the handoff to the changed topic and the current panel.
        // Its former eN can also be present in the historical row.
        if (views.size && p.hasAttribute("data-srcdoc")) {
          var id = livePanel(p);
          if (views.get(id)) p.wbViewState = views.get(id);
        }
        if (!move) return;
        var k = frameKeepKey(p);
        var list = k ? olds[k] : null;
        if (list && list.length) {
          var match = list.shift();
          if (!match.wbViewState || livePanel(match) === livePanel(p)) pairs.push({ f: match, p: p });
        }
      });
    });
    if (!pairs.length) return null;
    var holder = doc.createElement("div");
    holder.hidden = true;
    doc.body.appendChild(holder);
    pairs.forEach(function (x) { holder.moveBefore(x.f, null); });
    return { holder: holder, pairs: pairs };
  }
  function frameKept(r) {
    if (!r) return;
    r.pairs.forEach(function (x) {
      var at = x.p.parentNode;
      if (!at || !x.p.isConnected) return;
      at.moveBefore(x.f, x.p);
      at.removeChild(x.p);
      if (x.f.hasAttribute && (x.f.hasAttribute("data-mockup-src") || x.f.classList && x.f.classList.contains("mockup-frame")) && window.WsCards && window.WsCards.syncMockupElement) {
        window.WsCards.syncMockupElement(x.f);
      }
    });
    r.holder.parentNode.removeChild(r.holder);
  }
  // --- a changed topic's body frame, double-buffered --------------------------
  // A changed topic's new section would bring a new body frame, blank until
  // its document loads and reports a height. Instead, when the topic stays
  // open and its old section would stay where it stands, or the browser
  // can move it without reloading its frame (frameGrafts), the old section
  // is kept: its content becomes the new section's, except the
  // path down to the old body frame, and the new frame loads beside the old
  // one, unseen and out of the layout (.doc-frame-next), at the old one's
  // height. Once the new frame has loaded and drawn, it takes the old one's
  // place in the same frame (frameShow, frameReveal); one that never loads
  // shows after frameRevealMs anyway.
  var frameRevealMs = 1500;
  // frameChain is the path from frame f up to section sec, f first, or null.
  function frameChain(f, sec) {
    var c = [];
    for (var x = f; x && x !== sec; x = x.parentNode) c.push(x);
    return x === sec ? c.concat(sec) : null;
  }
  // frameGraftable returns the graft of new section n into old section old
  // (both open, each with a body frame of the same topic document on paths
  // of the same shape), or null.
  function frameGraftable(old, n) {
    if (old.classList.contains("closed") || n.classList.contains("closed")) return null;
    var of = q(".doc-frame:not(.doc-frame-next)", old)[0], nf = q(".doc-frame", n)[0];
    if (!of || !nf || of.getAttribute("data-doc") !== nf.getAttribute("data-doc")) return null;
    // A panel-only topic's first frame is an entry, not a body to reload:
    // leave it to frameKeep's key-and-document match like every other panel.
    if (!/^topic:/.test(of.getAttribute("data-doc-key") || "")) return null;
    var oc = frameChain(of, old), nc = frameChain(nf, n);
    if (!oc || !nc || oc.length !== nc.length) return null;
    // The frames themselves may differ in kind (a mounted iframe, an
    // incoming placeholder: frameGraft mounts it).
    for (var i = 1; i < oc.length; i++) if (oc[i].tagName !== nc[i].tagName) return null;
    return { old: old, n: n, oc: oc, nc: nc };
  }
  // frameGrafts returns the grafts that move nothing settling el into want
  // would not move anyway, each graft's new section standing for its old
  // one: moving a frame reloads it, so a topic whose old section would move
  // (an update moves its topic to the head), or would push kept topics
  // around it, takes its new section as before. When the grafts together
  // move something, each one that alone moves nothing is kept, if those
  // together still move nothing. Where the browser has Element.moveBefore,
  // settle moves a kept node without reloading its frames (cards.js), so
  // every graft is kept, whatever moves.
  function frameGrafts(el, want, grafts) {
    if (!grafts.length || el.moveBefore) return grafts;
    var base = settleMoves(el, want);
    function still(gs) {
      var by = new Map(gs.map(function (g) { return [g.n, g.old]; })), ok = true;
      settleMoves(el, want.map(function (n) { return by.get(n) || n; })).forEach(function (n) { if (!base.has(n)) ok = false; });
      return ok;
    }
    if (still(grafts)) return grafts;
    var each = grafts.filter(function (g) { return still([g]); });
    return each.length && still(each) ? each : [];
  }
  // settleMoves returns the nodes already in el that settling el into want
  // moves. It replays WsCards.settle (cards.js) on a list: keep the two in
  // step.
  function settleMoves(el, want) {
    var keep = new Set(want), moved = new Set(), i = 0;
    var cur = Array.prototype.filter.call(el.childNodes, function (n) { return keep.has(n); });
    want.forEach(function (n) {
      if (cur[i] === n) { i++; return; }
      var j = cur.indexOf(n);
      if (j >= 0 && n.nodeType === 1 && n.hasAttribute("data-card")) {
        var past = cur.splice(i, j - i);
        past.forEach(function (p) { moved.add(p); });
        cur.splice.apply(cur, [i + 1, 0].concat(past));
      } else {
        if (j >= 0) { moved.add(n); cur.splice(j, 1); }
        cur.splice(i, 0, n);
      }
      i++;
    });
    return moved;
  }
  // Keep the sticky header and its rail-owned state through a topic morph.
  // Server attributes still win except for the rail's live geometry.
  function keepTopicHead(old, next) {
    var head = old.querySelector(".tophead"), incoming = next.querySelector(".tophead");
    if (!head || !incoming) return;
    var stuck = head.classList.contains("wb-stuck"), top = head.style.getPropertyValue("--wb-rail-top");
    Array.prototype.slice.call(head.attributes).forEach(function (a) { if (!incoming.hasAttribute(a.name)) head.removeAttribute(a.name); });
    Array.prototype.forEach.call(incoming.attributes, function (a) { if (head.getAttribute(a.name) !== a.value) head.setAttribute(a.name, a.value); });
    if (stuck) head.classList.add("wb-stuck");
    if (top) head.style.setProperty("--wb-rail-top", top);
    if (head.innerHTML !== incoming.innerHTML) head.innerHTML = incoming.innerHTML;
    incoming.parentNode.replaceChild(head, incoming);
  }
  // frameGraft moves g's new section content into its old section, level by
  // level down the frame's path: each kept element takes the new element's
  // attributes and children, except its child on the path, which stays.
  // At the bottom an unchanged document stays live; a changed frame goes
  // in after the old one, pending.
  function frameGraft(g) {
    var owner = window.WsBoardScroll, token = owner && owner.beginUpdate("graft");
    try {
    var of = g.oc[0], mounted = of.tagName === "IFRAME";
    var same = of.getAttribute("data-doc-key") === g.nc[0].getAttribute("data-doc-key") && of.getAttribute("data-srcdoc") === g.nc[0].getAttribute("data-srcdoc");
    if (same) of.wbOut = false;
    // The next frame of a mounted frame is mounted before it goes in, and
    // before anything holds it (expandos, the load listener): a placeholder
    // would show nothing to reveal. The next frame of an unmounted one (a
    // closed fold, a topic far from the view) is a placeholder that simply
    // takes the old one's place: the topic mounts it once it comes near
    // (viewport bands).
    if (!same && mounted && g.nc[0].tagName !== "IFRAME") g.nc[0] = mountFrame(g.nc[0]);
    var nf = g.nc[0];
    if (!same && mounted) frameNext(nf, of);
    for (var i = g.oc.length - 1; i > 0; i--) {
      var oa = g.oc[i], na = g.nc[i], oc = g.oc[i - 1], nc = g.nc[i - 1], before = true;
      var keepOverviewLive = i === g.oc.length - 1 && oa.hasAttribute("data-overview-live");
      var keepOverviewHere = i === g.oc.length - 1 && oa.classList.contains("overview-here");
      Array.prototype.slice.call(oa.attributes).forEach(function (a) { if (!na.hasAttribute(a.name)) oa.removeAttribute(a.name); });
      Array.prototype.forEach.call(na.attributes, function (a) { if (oa.getAttribute(a.name) !== a.value) oa.setAttribute(a.name, a.value); });
      if (keepOverviewLive) oa.setAttribute("data-overview-live", "");
      if (keepOverviewHere) oa.classList.add("overview-here");
      var head = oa.querySelector(":scope > .tophead");
      if (head && na.querySelector(":scope > .tophead")) keepTopicHead(oa, na);
      Array.prototype.slice.call(oa.childNodes).forEach(function (c) { if (c !== oc) oa.removeChild(c); });
      Array.prototype.slice.call(na.childNodes).forEach(function (c) {
        if (c === nc) { before = false; if (c === nf && !same) oa.appendChild(c); }
        else if (before) oa.insertBefore(c, oc);
        else oa.appendChild(c);
      });
    }
    if (!same && !mounted) of.parentNode.removeChild(of);
    } finally { if (token) { owner.applyGeometryDelta("graft", { layout: true }); owner.commitUpdate(token); } }
  }
  // frameNext makes nf the pending next frame of mounted frame of.
  function frameNext(nf, of) {
    nf.classList.add("doc-frame-next");
    nf.setAttribute("tabindex", "-1");
    nf.setAttribute("aria-hidden", "true");
    nf.wbNext = true;
    nf.wbOld = of;
    of.wbOut = true;
    // A later morph can detach the pair before the session ends. Keep
    // cancellation reachable until either the paint or the fallback wins.
    var pending = frameNext.pending || (frameNext.pending = new Set());
    pending.add(nf);
    nf.addEventListener("load", function () { if (nf.wbNext) frameShow(nf); }, { once: true });
    var timer = setTimeout(function () { timer = 0; frameReveal(nf); }, frameRevealMs);
    nf.wbCancelReveal = function () {
      if (timer) clearTimeout(timer);
      if (nf.wbRevealFrame) cancelAnimationFrame(nf.wbRevealFrame);
      nf.wbRevealFrame = 0;
      nf.wbCancelReveal = null;
      pending.delete(nf);
    };
  }
