  // mermaid draws every undrawn mermaid block, loading the shared script
  // once; a call while it loads is covered by the draw its onload runs, and
  // a failed load (daemon restarting) is retried by the next call. roots
  // (an element or a list of them: what a swap just inserted) limits the
  // look for undrawn blocks to them; omitted, the whole page is looked at.
  var mermaidLoading = false, mermaidPending = new WeakSet(), mermaidAdmitted = new WeakSet();
  function mermaidDraw(pre) {
    mermaidPending.delete(pre);
    if (!pre.isConnected) return;
    mermaidAdmitted.add(pre);
    if (window.mermaid) { window.wbMermaid(); return; }
    if (mermaidLoading) return;
    mermaidLoading = true;
    var s = doc.createElement("script");
    s.src = window.wbMermaidFile;
    s.onload = function () {
      mermaidLoading = false;
      window.wbMermaid();
    };
    s.onerror = function () { mermaidLoading = false; s.remove(); };
    doc.head.appendChild(s);
  }
  // The renderer consults this for both its scan and async completions.
  window.wbMermaidAllowed = function (pre) {
    if (pre.hasAttribute("data-processed")) {
      mermaidAdmitted.add(pre);
    } else if (!mermaidAdmitted.has(pre)) {
      mermaid(pre);
      return false;
    }
    if (afterPaintPaused()) {
      if (!mermaidPending.has(pre)) {
        mermaidPending.add(pre);
        sessionAfterPaint(function () { mermaidDraw(pre); });
      }
      return false;
    }
    return true;
  };
  function mermaid(roots) {
    var list = roots == null ? [doc] : Array.isArray(roots) ? roots : [roots];
    if (!window.wbMermaidFile) return;
    list.forEach(function (r) {
      var nodes = r.matches && r.matches("pre.mermaid") ? (r.hasAttribute("data-processed") ? [] : [r]) : q("pre.mermaid:not([data-processed])", r);
      nodes.forEach(function (pre) {
        if (pre.hasAttribute("data-processed") || mermaidPending.has(pre)) return;
        mermaidPending.add(pre);
        var current = sessionCurrent();
        sessionAfterPaint(function () {
          if (!pre.isConnected || pre.hasAttribute("data-processed")) return;
          var watch = window.wbHistory && window.wbHistory.watch;
          if (!watch || !window.IntersectionObserver) { mermaidDraw(pre); return; }
          var handle, unwatched = false, disposeWatch = null;
          function unwatch() {
            if (!handle) return;
            var h = handle;
            handle = null;
            h.unwatch();
          }
          handle = watch(pre, { margin: "800px", onChange: function (report) {
            if (unwatched || !current() || !report.visible) return;
            unwatched = true;
            if (disposeWatch) {
              if (typeof sessionUnscope === "function") sessionUnscope(disposeWatch);
              disposeWatch();
            } else {
              unwatch();
            }
            if (pre.hasAttribute("data-processed")) return;
            if (!pre.hasAttribute("data-wb-src")) pre.setAttribute("data-wb-src", pre.textContent);
            if (!pre.hasAttribute("data-loading")) {
              pre.setAttribute("data-loading", "");
              pre.style.minHeight = Math.max(0, report.rect && report.rect.height || 0) + "px";
              var spinner = doc.createElement("span");
              spinner.className = "spin"; spinner.setAttribute("aria-hidden", "true");
              pre.replaceChildren(spinner);
            }
            sessionAfterPaint(function () { mermaidDraw(pre); });
          } });
          if (unwatched) unwatch();
          else if (handle) disposeWatch = sessionScoped(unwatch);
        });
      });
    });
  }
  onSessionReset(function () {
    mermaidPending = new WeakSet(); mermaidAdmitted = new WeakSet();
  });

  // math renders every unrendered .ws-math placeholder into native MathML via
  // vendored KaTeX, loading the shared script once on demand. A call while it
  // loads is covered by the onload pass, and a failed load resets so a later
  // call retries. Pages without unrendered math nodes incur zero script fetch.
  var mathLoading = false;
  function math(roots) {
    var list = roots == null ? [doc] : Array.isArray(roots) ? roots : [roots];
    if (!window.wbKatexFile || !list.some(function (r) {
      return !!r && ((r.nodeType === 1 && r.matches && r.matches(".ws-math:not([data-math-rendered])")) ||
        (r.querySelector && !!r.querySelector(".ws-math:not([data-math-rendered])")));
    })) return;
    if (window.katex) {
      if (window.WsMath && typeof window.WsMath.render === "function") {
        list.forEach(function (r) { if (r) window.WsMath.render(r); });
      } else if (typeof window.wbMath === "function") {
        window.wbMath();
      }
      return;
    }
    if (mathLoading) return;
    mathLoading = true;
    var s = doc.createElement("script");
    s.src = window.wbKatexFile;
    s.onload = function () {
      mathLoading = false;
      if (typeof window.wbMath === "function") window.wbMath();
      else if (window.WsMath && typeof window.WsMath.render === "function") window.WsMath.render(doc);
    };
    s.onerror = function () { mathLoading = false; if (s.parentNode) s.parentNode.removeChild(s); };
    doc.head.appendChild(s);
  }

  // --- closed topics past the board cap: dashboard-conv-closed.js -----------
