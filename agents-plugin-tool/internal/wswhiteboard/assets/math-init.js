(function () {
  // Renders .ws-math placeholders into native MathML via vendored KaTeX.
  // Leaves elements unmarked when window.katex is not loaded yet so lazy host
  // loaders can retry once the script finishes loading.
  function renderMath(root) {
    var katex = window.katex;
    if (!katex || typeof katex.renderToString !== "function") return;
    var scope = root || document;
    var nodes = [];
    if (scope && scope.nodeType === 1 && scope.matches && scope.matches(".ws-math:not([data-math-rendered])")) {
      nodes.push(scope);
    }
    if (scope && scope.querySelectorAll) {
      var list = scope.querySelectorAll(".ws-math:not([data-math-rendered])");
      for (var i = 0; i < list.length; i++) nodes.push(list[i]);
    }
    for (var j = 0; j < nodes.length; j++) {
      var el = nodes[j];
      if (el.hasAttribute("data-math-rendered")) continue;
      var tex = el.hasAttribute("data-ws-tex") ? (el.getAttribute("data-ws-tex") || "") : (el.textContent || "");
      if (!el.hasAttribute("data-ws-tex")) el.setAttribute("data-ws-tex", tex);
      var displayMode = el.getAttribute("data-ws-math") === "block";
      try {
        el.innerHTML = katex.renderToString(tex, {
          output: "mathml",
          displayMode: displayMode,
          throwOnError: false,
          trust: false,
          strict: "ignore"
        });
      } catch (e) {
        // Keep readable TeX intact if KaTeX throws unexpectedly.
      }
      el.setAttribute("data-math-rendered", "true");
    }
  }
  window.WsMath = { render: renderMath };
  renderMath(document);
})();
