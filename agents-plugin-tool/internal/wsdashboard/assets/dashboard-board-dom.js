  // Phase 1 adapter: reset output and the existing attributed native writer.
  // Ordinary free-canvas output moves here with the unified geometry pipeline.
  var BoardViewportDOM = {
    origin: function (col) { return col.getBoundingClientRect().top + (col.clientTop || 0); },
    scroll: function (col, top, behavior, force) {
      if (behavior === "smooth" || force) col.scrollTo({ top: top, behavior: behavior === "smooth" ? "smooth" : "instant" });
      else col.scrollTop = top;
    },
    reset: function (col, board, nodes, parked, toolbar) {
      if (col && col.hasAttribute("data-board-free")) col.removeAttribute("data-board-free");
      if (board && board.style.minHeight) board.style.minHeight = "";
      nodes.forEach(function (n) {
        if (n.style && n.style.top) n.style.top = "";
        if (n.hasAttribute("data-wb-offwindow")) n.removeAttribute("data-wb-offwindow");
        if (parked.has(n)) n.removeAttribute("inert");
      });
      // Keep the framework toolbar attached: its observer belongs to the shell.
      if (board) Array.prototype.slice.call(board.childNodes).forEach(function (n) {
        if (n !== toolbar) board.removeChild(n);
      });
      if (col) this.scroll(col, 0, "instant", false);
    }
  };
