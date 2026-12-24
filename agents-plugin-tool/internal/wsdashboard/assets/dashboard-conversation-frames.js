  // Conversation frames share the sandbox bridge but own their viewport band.
  // Element identity matters: mounting, folding and entry replacement all swap nodes.
  var convoBand = null;
  function convoFrame(f) {
    var box = entriesBox();
    return !!(f && f.isConnected && box && box.contains(f));
  }
  function convoFrameAllowed(m) {
    if (m.wbDoc === "act") return Boolean(navigator.userActivation && navigator.userActivation.isActive === true);
    return /^(height|jump|link|img|companion|frontend-dump|command-modal|escape|ctrl-space|rail|locks|search|overview|git|ticketmap|files)$/.test(m.wbDoc)
      && (!/^(companion|frontend-dump|command-modal|escape|ctrl-space|rail|locks|search|overview|git|ticketmap|files)$/.test(m.wbDoc)
        || !navigator.userActivation || navigator.userActivation.isActive);
  }
  function convoBandDrop(f) {
    if (!convoBand || !convoBand.nodes.has(f)) return;
    if (convoBand.near) convoBand.near.unobserve(f);
    if (convoBand.far) convoBand.far.unobserve(f);
    convoBand.nodes.delete(f);
    if (f.contentWindow) frameWins.delete(f.contentWindow);
    frameSizes.delete(f);
  }
  function convoBandWatch(f, near) {
    if (!convoBand || !convoFrame(f) || convoBand.nodes.has(f)) return;
    convoBand.nodes.set(f, { near: near === true });
    if (convoBand.near) { convoBand.near.observe(f); convoBand.far.observe(f); }
    else if (f.tagName === "DIV" && frameShown(f)) mountFramesPaced(f.parentNode);
  }
  function convoFrameSwap(from, to) {
    if (!convoBand || !convoBand.nodes.has(from)) return;
    var state = convoBand.nodes.get(from);
    convoBandDrop(from);
    convoBandWatch(to, state.near);
  }
  function convoFrameNear(f) {
    convoFramesSync();
    var state = convoBand && convoBand.nodes.get(f);
    return !convoBand || !convoBand.near || !!(state && state.near);
  }
  function convoFramesReset() {
    if (!convoBand) return;
    var b = convoBand; convoBand = null;
    if (b.near) { b.near.disconnect(); b.far.disconnect(); }
    if (b.resize) b.resize.disconnect();
    if (b.mutations) b.mutations.disconnect();
    if (b.task) clearTimeout(b.task);
    b.nodes.forEach(function (_, f) {
      if (f.contentWindow) frameWins.delete(f.contentWindow);
      frameSizes.delete(f);
    });
    b.nodes.clear();
  }
  function convoFrameScan(scope) {
    if (!scope || scope.nodeType !== 1) return;
    var list = scope.matches(".doc-frame") ? [scope] : q(".doc-frame", scope);
    list.forEach(function (f) {
      convoBandWatch(f);
      // A disclosure can hide an otherwise mounted document.
      if (f.tagName === "IFRAME" && !frameShown(f)) unmountFrame(f);
    });
  }
  function convoFramesSync() {
    var box = entriesBox(), scroller = $("convo");
    if (!box || !scroller) { convoFramesReset(); return; }
    if (convoBand && convoBand.box === box) return;
    convoFramesReset();
    var b = convoBand = { box: box, nodes: new Map(), near: null, far: null, task: 0 };
    function bands(height) {
      if (convoBand !== b) return;
      if (b.near) { b.near.disconnect(); b.far.disconnect(); }
      if (!window.IntersectionObserver) return;
      var h = height || window.innerHeight || 600;
      b.near = new IntersectionObserver(function (list) {
        if (convoBand !== b) return;
        list.forEach(function (r) {
          var state = b.nodes.get(r.target);
          if (!state) return;
          frameCapBand(r.target, r.isIntersecting, state.near);
          state.near = r.isIntersecting;
          if (state.near && frameShown(r.target)) {
            wakeFrames(r.target.parentNode);
            mountFramesPaced(r.target.parentNode);
          }
        });
      }, { root: scroller, rootMargin: h + "px 0px" });
      b.far = new IntersectionObserver(function (list) {
        if (convoBand !== b) return;
        list.forEach(function (r) {
          var f = r.target;
          if (b.nodes.has(f) && !r.isIntersecting && f.tagName === "IFRAME"
              && f !== doc.activeElement) unmountFrame(f);
        });
      }, { root: scroller, rootMargin: (3 * h) + "px 0px" });
      b.nodes.forEach(function (_, f) { b.near.observe(f); b.far.observe(f); });
    }
    function initialize() {
      if (convoBand !== b) return;
      var lastHeight = scroller.clientHeight;
      bands(lastHeight);
      if (window.ResizeObserver) {
        b.resize = new ResizeObserver(function (entries) {
          if (convoBand !== b) return;
          var h = entries[0] && entries[0].contentRect.height;
          if (h === lastHeight) return;
          lastHeight = h; bands(h);
        });
        b.resize.observe(scroller);
      }
      convoFrameScan(box);
    }
    if (swapBoot) wsReadPhase(initialize); else initialize();
    if (window.MutationObserver) {
      b.mutations = new MutationObserver(function (changes) {
        if (convoBand !== b) return;
        changes.forEach(function (c) {
          if (c.type === "childList") Array.prototype.forEach.call(c.addedNodes, convoFrameScan);
          else convoFrameScan(c.target);
        });
        // Prune removed rows after the whole merge, retaining moved fold clones.
        b.nodes.forEach(function (_, f) { if (!convoFrame(f)) convoBandDrop(f); });
      });
      b.mutations.observe(box, { childList: true, subtree: true, attributes: true,
        attributeFilter: ["open", "hidden"] });
    }
    if (!swapBoot) convoFrameScan(box);
  }
  // Empty bands still observe subsequent history and live entry insertions.
  onSessionBoot(convoFramesSync);
  // A clone is disconnected, so demoting it before insertion never commits an
  // unmanaged about:blank document and leaves the original's bridge intact.
  function convoFrameClone(copy) {
    q("iframe.doc-frame", copy).forEach(function (f) {
      var p = doc.createElement("div");
      Array.prototype.forEach.call(f.attributes, function (a) {
        if (a.name !== "srcdoc" && a.name !== "src" && a.name !== "sandbox") p.setAttribute(a.name, a.value);
      });
      p.setAttribute("data-sandbox", f.getAttribute("sandbox") || "");
      p.wbUnmounted = true;
      f.parentNode.replaceChild(p, f);
    });
  }
  // Router cards (#erouter-dock) mount their answer views on this same bridge
  // and permission filter. The stack owns their lifetime: it releases a card's
  // frames before it refills, collapses, evicts or disposes the card, so
  // nothing waits for a band or a mutation sweep to notice the removal.
  function routerFrame(f) {
    var dock = $("erouter-dock");
    return !!(f && f.isConnected && dock && dock !== f && dock.contains(f));
  }
  var routerFrames = {
    mount: function (scope) { if (routerFrame(scope)) mountFramesPaced(scope); },
    release: function (scope) {
      q("iframe.doc-frame", scope).forEach(function (f) {
        frameSizes.delete(f);
        unmountFrame(f, true);
        frameCapUnmount(f);
      });
      q("div.doc-frame", scope).forEach(function (p) {
        frameCapRelease(p);
        frameCapReleasePaused(p);
        p.remove();
      });
    }
  };
  function routerFrameHeights(batch) {
    batch.forEach(function (h, f) {
      if (!routerFrame(f)) return;
      f.style.height = Math.ceil(h) + "px";
      f.wbFirst = f.wbUnmounted = false;
      batch.delete(f);
      postTheme(f);
    });
  }
  function convoFrameHeights(batch) {
    var frames = [];
    batch.forEach(function (h, f) { if (convoFrame(f)) frames.push([f, Math.ceil(h)]); });
    if (!frames.length) return;
    var tok = ConvoScroll.captureAnchor();
    frames.forEach(function (pair) {
      var f = pair[0];
      f.style.height = pair[1] + "px";
      f.wbFirst = f.wbUnmounted = false;
      batch.delete(f);
      postTheme(f);
    });
    ConvoScroll.restoreAnchor(tok, true);
  }
