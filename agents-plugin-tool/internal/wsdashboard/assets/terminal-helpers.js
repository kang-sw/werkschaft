(function () {
  // The terminal card (window.WsTerm), a kind on the board card framework
  // (cards.js). A card shows one of the daemon's terminals: a shell on a
  // holder's PTY (terminals.go), reached through the terminal routes and
  // one WebSocket per card (terminal_routes.go documents the routes and the
  // frames). The emulator is the vendored xterm.js (assets/xterm), loaded
  // from beside the page when the first card needs it.
  //
  // The page offers terminals only when the server marked it data-term (a
  // browser on the daemon's machine, and a daemon that runs terminals); its
  // value is the emulator script's name. Without it nothing registers or shows.
  //
  // A card's record is the terminal's id and folder. Its output is the
  // holder's: a card that opens asks for everything the holder's ring
  // holds (from=0), and one that loses its socket connects again from the
  // record after the last it took, so a gap the holder reports is shown at
  // its place in the output. The daemon is the record of which terminals
  // exist: the page reads its list on load and when it becomes visible
  // again, opens a card for each of this session's terminals that has none
  // (at the terminal's start time, so it stands where it stood), and drops
  // the cards whose terminal is gone. A viewer that received ordered exit
  // keeps its scrollback in memory until Close; reload reconciles it away.
  var doc = document, root = doc.documentElement, cards = window.WsCards;
  var script = root.getAttribute("data-term"), worktree = root.getAttribute("data-worktree") || "";
  var rid = worktree ? "host0" : root.getAttribute("data-rid");
  if (!cards || !script || !rid) return;
  var KIND = "terminal";
  // ROWS: base height in rows; SCROLLBACK: emulator lines; FIT_WAIT: resize
  // debounce ms; RETRY: reconnect delays ms, the last repeating.
  var ROWS = 14, SCROLLBACK = 5000, FIT_WAIT = 150, RETRY = [300, 700, 1500, 3000, 6000, 10000];
  // IN_MAX: most UTF-16 units one input frame carries.
  var IN_MAX = 64 * 1024;
  // GUESS: a row's px height before the emulator measures one.
  var GUESS = 17;
  // SYMBOLS is the symbols-only Nerd Font the page's inlined stylesheet
  // declares (terminal_routes.go termSymbolsFamily: change the two
  // together). The emulator lists it after the page's monospace stack, so
  // letters keep that font and a prompt's powerline separators and icons
  // come from this one. The emulator's DOM renderer draws a fallback glyph
  // at its font's own width and only fixes its advance to the cell, so the
  // font's glyphs are redrawn to fit a cell (assets/nerdfont/fit.py); a 1em
  // glyph would spill into the next cell and show cut in half under that
  // cell's background. FONT_WAIT bounds the wait for it in ms: the
  // emulator measures its cells when it opens, so it opens once the font
  // is in or the wait is over.
  var SYMBOLS = "WsNerdSymbols", FONT_WAIT = 1500;
  var loading = null, cellH = 0;
  var bridge = { rid: function () { return rid; }, toast: function () {}, reconcile: function () {} };

  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function baseName(p) { var s = (p || "").replace(/[\\/]+$/, ""); return s.slice(Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\")) + 1) || p || ""; }
  function route(rest) { return "/s/" + bridge.rid() + "/terminals" + (rest || ""); }
  function toast(s) { bridge.toast(s); }
  function bytes(b64) {
    var s = atob(b64 || ""), n = s.length, a = new Uint8Array(n);
    for (var i = 0; i < n; i++) a[i] = s.charCodeAt(i);
    return a;
  }

  // emulator loads the vendored xterm.js and the symbols font once; it
  // resolves when window.Terminal and window.FitAddon are there and the
  // font is in, failed, or past FONT_WAIT.
  function emulator() {
    if (!loading) {
      var code = new Promise(function (ok, fail) {
        if (window.Terminal && window.FitAddon) { ok(); return; }
        var s = doc.createElement("script");
        s.src = "/s/" + encodeURIComponent(script);
        s.onload = function () { if (window.Terminal && window.FitAddon) ok(); else fail(); };
        s.onerror = function () { loading = null; fail(); };
        doc.head.appendChild(s);
      });
      var font = new Promise(function (ok) {
        if (!doc.fonts || !doc.fonts.load) { ok(); return; }
        setTimeout(ok, FONT_WAIT);
        doc.fonts.load('13px "' + SYMBOLS + '"', "\ue0b0").then(ok, ok);
      });
      loading = Promise.all([code, font]);
    }
    return loading;
  }

  // --- theme: the card's own colours, with an ANSI palette for each --------
  var DARK = {
    black: "#2b2d32", red: "#f0797e", green: "#6cc39a", yellow: "#e3b341", blue: "#7aa2ff", magenta: "#c79bf2", cyan: "#5fc4cc", white: "#d4d5d8",
    brightBlack: "#6b7079", brightRed: "#ff9a9e", brightGreen: "#8fd9b3", brightYellow: "#f2cc6b", brightBlue: "#a3c0ff", brightMagenta: "#dcbcfa", brightCyan: "#8adbe1", brightWhite: "#f3f3f0"
  };
  var LIGHT = {
    black: "#1b1d21", red: "#c0262d", green: "#1d7348", yellow: "#8a5a00", blue: "#2457c5", magenta: "#8a3fb5", cyan: "#0e7a83", white: "#8b9097",
    brightBlack: "#5f646b", brightRed: "#d9434a", brightGreen: "#2a8f5c", brightYellow: "#a36b00", brightBlue: "#2b62d9", brightMagenta: "#a052cf", brightCyan: "#138f99", brightWhite: "#b9bdc3"
  };
  // rgb parses standard hex/rgb/rgba CSS colours directly without DOM probes,
  // caching resolved values and falling back to a browser probe only for other syntax.
  var rgbCache = Object.create(null);
  function rgb(color) {
    var s = String(color || "").trim();
    if (rgbCache[s]) return rgbCache[s];
    var out = null, m;
    if ((m = /^#([0-9a-f]{3}|[0-9a-f]{4}|[0-9a-f]{6}|[0-9a-f]{8})$/i.exec(s))) {
      var h = m[1];
      if (h.length <= 4) out = [parseInt(h[0] + h[0], 16), parseInt(h[1] + h[1], 16), parseInt(h[2] + h[2], 16)];
      else out = [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16)];
    } else if ((m = /^rgba?\(\s*(\d+(?:\.\d+)?)\s*[,\s]\s*(\d+(?:\.\d+)?)\s*[,\s]\s*(\d+(?:\.\d+)?)/i.exec(s))) {
      out = [+m[1], +m[2], +m[3]];
    } else {
      var probe = mk("span");
      probe.style.color = s;
      probe.style.display = "none";
      doc.body.appendChild(probe);
      var pm = getComputedStyle(probe).color.match(/\d+(\.\d+)?/g) || [0, 0, 0];
      probe.parentNode.removeChild(probe);
      out = [+pm[0], +pm[1], +pm[2]];
    }
    rgbCache[s] = out;
    return out;
  }
  function hex(c) { return "#" + c.map(function (v) { return ("0" + Math.round(v).toString(16)).slice(-2); }).join(""); }
  function theme() {
    var cs = getComputedStyle(root), bg = rgb(cs.getPropertyValue("--wb-card").trim() || "#fff"), fg = rgb(cs.getPropertyValue("--wb-fg").trim() || "#000");
    var dark = 0.299 * bg[0] + 0.587 * bg[1] + 0.114 * bg[2] < 128, pal = dark ? DARK : LIGHT, t = {};
    Object.keys(pal).forEach(function (k) { t[k] = pal[k]; });
    t.background = hex(bg);
    t.foreground = hex(fg);
    t.cursor = hex(fg);
    t.cursorAccent = hex(bg);
    t.selectionBackground = dark ? "#3a4a6b" : "#c9d8f7";
    return t;
  }
  function retheme() {
    var t = theme();
    cards.list(KIND).forEach(function (c) { if (c.t && c.t.term) c.t.term.options.theme = t; });
  }
  function terminalFontFamily() {
    return (getComputedStyle(root).getPropertyValue("--ws-font-term").trim() || "monospace") + ', "' + SYMBOLS + '"';
  }
  function refont() {
    var family = terminalFontFamily();
    cards.list(KIND).forEach(function (c) {
      if (!c.t || !c.t.term || c.t.term.options.fontFamily === family) return;
      c.t.term.options.fontFamily = family;
      fit(c);
      c.t.term.clearTextureAtlas();
    });
  }
  new MutationObserver(function (changes) {
    if (changes.some(function (change) { return change.attributeName === "data-theme"; })) retheme();
    refont();
  }).observe(root, { attributes: true, attributeFilter: ["data-theme", "style"] });

  // --- sizes -----------------------------------------------------------------
  // PAD is what the body holds besides the rows: the emulator's padding
  // (the stylesheet's .tm-host .xterm) and the body's top border.
  var PAD = 8 + 1;
  // base is the body height that fits ROWS rows, from the emulator's
  // measured row height once there is one.
  function base() { return Math.ceil(ROWS * (cellH || GUESS)) + PAD; }
  // measure reads the row height the emulator measured; a changed one
  // sets every card's base again.
  function measure(term) {
    var scr = term.element && term.element.querySelector(".xterm-screen"), h = 0;
    if (scr && term.rows) h = scr.getBoundingClientRect().height / term.rows;
    if (!(h > 0)) {
      try { h = term._core._renderService.dimensions.css.cell.height; } catch (e) { h = 0; }
    }
    if (h > 0 && Math.abs(h - cellH) > 0.01) {
      cellH = h;
      cards.list(KIND).forEach(function (c) { if (!c.folded) c.paint(); });
    }
  }
  function shows(c) { return !c.folded && c.t.host.clientHeight > 0 && c.t.host.clientWidth > 0; }
  // fit fits the emulator to the card's body and sends the size when its
  // rows or columns changed. A folded or hidden card fits nothing: its
  // body has no size, and the PTY keeps the last one.
  function fit(c) {
    var s = c.t;
    clearTimeout(s.fitTimer);
    s.fitTimer = 0;
    if (!s.term || s.gone || !shows(c)) return;
    // A frozen panel's size is not measured; the thaw refits it once.
    if (window.WsPanelFreeze && window.WsPanelFreeze.defer(c.el, "term-fit", function () { fit(c); })) return;
    var jank = typeof window !== "undefined" ? window.WsJank : null;
    var jTok = jank && jank.begin ? jank.begin("term", "term.fit") : null;
    try {
      measure(s.term);
      var d = null;
      try { d = s.fit.proposeDimensions(); } catch (e) { d = null; }
      if (!d || !(d.rows > 0) || !(d.cols > 0)) return;
      if (d.rows !== s.term.rows || d.cols !== s.term.cols) s.term.resize(d.cols, d.rows);
      sendSize(c);
    } finally {
      if (jTok) jank.end(jTok);
    }
  }
  // sendSize sends the emulator's size unless the daemon has it. A folded
  // or hidden card sends none, on a new connection too: its emulator was
  // never fitted, and its size would become the PTY's.
  function sendSize(c) {
    var s = c.t;
    if (!s.term || s.exited || !shows(c)) return;
    var r = s.term.rows, k = s.term.cols;
    if (s.sent && s.sent.rows === r && s.sent.cols === k) return;
    if (send(c, { t: "size", rows: r, cols: k })) s.sent = { rows: r, cols: k };
  }
  function later(c) {
    if (c.t.gone) return;
    clearTimeout(c.t.fitTimer);
    c.t.fitTimer = setTimeout(function () { fit(c); }, FIT_WAIT);
  }

  // --- the socket ------------------------------------------------------------
  function send(c, frame) {
    var ws = c.t.ws;
    if (c.t.gone || !ws || ws.readyState !== 1) return false;
    ws.send(JSON.stringify(frame));
    return true;
  }
  function connect(c) {
    var s = c.t;
    clearTimeout(s.retryTimer);
    s.retryTimer = 0;
    if (s.gone || s.exited || s.ws) return;
    var url = (location.protocol === "https:" ? "wss:" : "ws:") + "//" + location.host + route("/" + encodeURIComponent(c.data.tid) + "/ws?from=" + (s.last ? s.last + 1 : 0));
    var ws;
    try { ws = new WebSocket(url); } catch (e) { retry(c); return; }
    s.ws = ws;
    s.sent = null;
    ws.onopen = function () {
      if (s.ws !== ws) return;
      fit(c);
      sendSize(c);
    };
    ws.onmessage = function (m) {
      if (s.ws !== ws) return;
      var f;
      try { f = JSON.parse(m.data); } catch (e) { return; }
      frame(c, f);
    };
    ws.onclose = function () {
      if (s.ws !== ws) return;
      s.ws = null;
      if (!s.gone && !s.exited) {
        if (window.wsDashboardLoginProbe) window.wsDashboardLoginProbe();
        retry(c);
      }
    };
  }
  // retry connects again after a delay that grows with each failure; a
  // second failure in a row also asks the daemon whether the terminal is
  // still there.
  function retry(c) {
    var s = c.t;
    if (s.gone || s.exited || s.retryTimer) return;
    s.fails++;
    status(c);
    if (s.fails >= 2) bridge.reconcile();
    s.retryTimer = setTimeout(function () { s.retryTimer = 0; connect(c); }, RETRY[Math.min(s.fails - 1, RETRY.length - 1)]);
  }
  function frame(c, f) {
    var s = c.t;
    switch (f.t) {
      case "hello":
        s.fails = 0;
        s.live = true;
        // hello precedes replay; only the ordered exit record ends this viewer.
        status(c);
        break;
      case "out":
        if (f.seq) s.last = f.seq;
        var outBytes = bytes(f.data);
        var jankOut = typeof window !== "undefined" ? window.WsJank : null;
        var jTokOut = jankOut && jankOut.begin ? jankOut.begin("term", "term.write") : null;
        try {
          s.term.write(outBytes);
        } finally {
          if (jTokOut) jankOut.end(jTokOut, { bytes: outBytes && typeof outBytes.length === "number" ? outBytes.length : 0 });
        }
        break;
      case "exit":
        if (f.seq) s.last = f.seq;
        if (f.seq) ended(c, f);
        break;
      case "gap":
        // The marker in the output stands where the records went missing;
        // the line over the emulator says so while the marker may have
        // scrolled away under what followed (a gap is a full ring).
        if (f.to) s.last = f.to - 1;
        s.gaps++;
        s.term.write("\x1b[0m\r\n\x1b[7m " + wsT("js.term.gap") + " \x1b[0m\r\n");
        s.gap.hidden = false;
        break;
      case "closed":
        if (f.reaped && s.exited) break;
        gone(c);
        break;
      case "ping":
        send(c, { t: "pong" });
        break;
    }
  }
  // ended shows the shell's exit status and a close button in the card,
  // and the terminal takes no more input.
  function ended(c, f) {
    var s = c.t;
    if (s.exited) return;
    s.exited = { code: f.exit_code, signal: f.signal };
    clearTimeout(s.retryTimer);
    s.retryTimer = 0;
    if (s.term) s.term.options.disableStdin = true;
    var text = f.signal != null ? wsT("js.term.exit.signal", f.signal) : f.exit_code != null ? wsT("js.term.exit.code", f.exit_code) : wsT("js.term.exit.done");
    s.endText.textContent = text;
    s.end.hidden = false;
    c.el.setAttribute("data-exited", "");
    status(c);
  }
  // gone drops a card whose terminal no longer exists, without asking.
  function gone(c) {
    c.t.gone = true;
    c.close();
  }
  // status writes the header: the folder, and the kind's word, or the
  // card's state while it is not plainly running.
  function status(c) {
    var s = c.t, word = wsT("js.term.kind");
    if (s.exited) word = wsT("js.term.state.exited");
    else if (s.fails && !(s.ws && s.ws.readyState === 1 && s.live)) word = wsT("js.term.state.wait");
    c.title({ icon: "square-terminal", name: baseName(c.data.cwd) || wsT("js.term.kind"), sub: c.data.cwd || "", badge: word });
  }

  // --- the folded line ---------------------------------------------------------
  // lastLine is the last line of the screen that holds anything: at a
  // prompt, the prompt.
  function lastLine(term) {
    var b = term.buffer.active, y = b.baseY + b.cursorY, stop = Math.max(0, y - term.rows);
    for (; y >= stop; y--) {
      var l = b.getLine(y), t = l ? l.translateToString(true) : "";
      if (t.trim()) return t;
    }
    return "";
  }
  function foldLine(c) {
    var s = c.t;
    if (!s.term) return;
    var t = lastLine(s.term);
    if (s.foldEl.textContent !== t) s.foldEl.textContent = t;
  }

  function initTermBody(c, onClose) {
    var s = c.t;
    c.body.textContent = "";
    s.gap = mk("div", "tm-gap");
    s.gap.hidden = true;
    s.gap.setAttribute("role", "status");
    s.gap.appendChild(mk("span", null, wsT("js.term.gap.note")));
    var dismiss = mk("button", "ibtn");
    dismiss.type = "button";
    dismiss.innerHTML = cards.icon("x");
    dismiss.title = wsT("js.term.gap.dismiss");
    dismiss.setAttribute("aria-label", wsT("js.term.gap.dismiss"));
    dismiss.addEventListener("click", function () { s.gap.hidden = true; if (s.term) s.term.focus(); });
    s.gap.appendChild(dismiss);
    s.host = mk("div", "tm-host");
    s.end = mk("div", "tm-end");
    s.end.hidden = true;
    s.endText = mk("span", "tm-endtx");
    var close = mk("button", "btn", wsT("js.card.close"));
    close.type = "button";
    close.addEventListener("click", onClose);
    s.end.appendChild(s.endText);
    s.end.appendChild(close);
    c.body.appendChild(s.gap);
    c.body.appendChild(s.host);
    c.body.appendChild(s.end);
  }

  window.__WsTermHelpers = {
    doc: doc, root: root, cards: cards, script: script,
    KIND: KIND, ROWS: ROWS, SCROLLBACK: SCROLLBACK, FIT_WAIT: FIT_WAIT,
    RETRY: RETRY, IN_MAX: IN_MAX, GUESS: GUESS, SYMBOLS: SYMBOLS, FONT_WAIT: FONT_WAIT, PAD: PAD,
    bind: function (b) { if (b) bridge = b; },
    mk: mk, baseName: baseName, route: route, toast: toast, bytes: bytes, emulator: emulator,
    theme: theme, retheme: retheme, terminalFontFamily: terminalFontFamily, refont: refont,
    base: base, measure: measure, shows: shows, fit: fit, sendSize: sendSize, later: later,
    send: send, connect: connect, retry: retry, frame: frame, ended: ended, gone: gone, status: status,
    lastLine: lastLine, foldLine: foldLine, initTermBody: initTermBody
  };
})();
