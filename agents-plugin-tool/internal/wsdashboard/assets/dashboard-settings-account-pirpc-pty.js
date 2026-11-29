/* Group 3 of Settings -> Account: ephemeral xterm.js PTY login modal (Terminal Login fallback). */
(function () {
  "use strict";

  const SYMBOLS_FONT = "WsNerdSymbols";
  const FONT_WAIT_MS = 1500;
  const FIT_DEBOUNCE_MS = 120;

  const DARK_PALETTE = {
    black: "#2b2d32", red: "#f0797e", green: "#6cc39a", yellow: "#e3b341",
    blue: "#7aa2ff", magenta: "#c79bf2", cyan: "#5fc4cc", white: "#d4d5d8",
    brightBlack: "#6b7079", brightRed: "#ff9a9e", brightGreen: "#8fd9b3", brightYellow: "#f2cc6b",
    brightBlue: "#a3c0ff", brightMagenta: "#dcbcfa", brightCyan: "#8adbe1", brightWhite: "#f3f3f0"
  };
  const LIGHT_PALETTE = {
    black: "#1b1d21", red: "#c0262d", green: "#1d7348", yellow: "#8a5a00",
    blue: "#2457c5", magenta: "#8a3fb5", cyan: "#0e7a83", white: "#8b9097",
    brightBlack: "#5f646b", brightRed: "#d9434a", brightGreen: "#2a8f5c", brightYellow: "#a36b00",
    brightBlue: "#2b62d9", brightMagenta: "#a052cf", brightCyan: "#138f99", brightWhite: "#b9bdc3"
  };

  let xtermLoadPromise = null;

  function termScriptName() {
    return document.documentElement?.getAttribute("data-term") || "";
  }

  function decodeBase64Bytes(b64) {
    const raw = typeof atob === "function" ? atob(b64 || "") : "";
    const out = new Uint8Array(raw.length);
    for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
    return out;
  }

  function parseHexOrRgb(color, fallback) {
    const s = String(color || "").trim();
    let m = /^#([0-9a-f]{3}|[0-9a-f]{4}|[0-9a-f]{6}|[0-9a-f]{8})$/i.exec(s);
    if (m) {
      const h = m[1];
      if (h.length <= 4) {
        return [parseInt(h[0] + h[0], 16), parseInt(h[1] + h[1], 16), parseInt(h[2] + h[2], 16)];
      }
      return [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16)];
    }
    m = /^rgba?\(\s*(\d+(?:\.\d+)?)\s*[,\s]\s*(\d+(?:\.\d+)?)\s*[,\s]\s*(\d+(?:\.\d+)?)/i.exec(s);
    if (m) return [+m[1], +m[2], +m[3]];
    return fallback;
  }

  function toHex(rgb) {
    return "#" + rgb.map(v => ("0" + Math.max(0, Math.min(255, Math.round(v))).toString(16)).slice(-2)).join("");
  }

  function buildTermTheme() {
    let bgStr = "#1e1f22";
    let fgStr = "#e6e6e6";
    if (typeof window.getComputedStyle === "function" && document.documentElement) {
      try {
        const cs = window.getComputedStyle(document.documentElement);
        bgStr = cs.getPropertyValue("--wb-card").trim() || bgStr;
        fgStr = cs.getPropertyValue("--wb-fg").trim() || fgStr;
      } catch (_) {}
    }
    const bg = parseHexOrRgb(bgStr, [30, 31, 34]);
    const fg = parseHexOrRgb(fgStr, [230, 230, 230]);
    const dark = 0.299 * bg[0] + 0.587 * bg[1] + 0.114 * bg[2] < 128;
    const pal = Object.assign({}, dark ? DARK_PALETTE : LIGHT_PALETTE);
    pal.background = toHex(bg);
    pal.foreground = toHex(fg);
    pal.cursor = toHex(fg);
    pal.cursorAccent = toHex(bg);
    pal.selectionBackground = dark ? "#3a4a6b" : "#c9d8f7";
    return pal;
  }

  function loadXterm() {
    if (window.Terminal && window.FitAddon) return Promise.resolve();
    if (!xtermLoadPromise) {
      const script = termScriptName();
      const code = new Promise((resolve, reject) => {
        if (window.Terminal && window.FitAddon) { resolve(); return; }
        if (!script) { reject(new Error("xterm_unavailable")); return; }
        const s = document.createElement("script");
        s.src = "/s/" + encodeURIComponent(script);
        s.onload = () => {
          if (window.Terminal && window.FitAddon) resolve();
          else { xtermLoadPromise = null; reject(new Error("xterm_load_failed")); }
        };
        s.onerror = () => { xtermLoadPromise = null; reject(new Error("xterm_load_failed")); };
        (document.head || document.documentElement || document.body).append(s);
      });
      const font = new Promise(resolve => {
        if (!document.fonts || typeof document.fonts.load !== "function") { resolve(); return; }
        const timer = window.setTimeout(resolve, FONT_WAIT_MS);
        document.fonts.load('13px "' + SYMBOLS_FONT + '"', "\ue0b0").then(
          () => { window.clearTimeout(timer); resolve(); },
          () => { window.clearTimeout(timer); resolve(); }
        );
      });
      xtermLoadPromise = Promise.all([code, font]);
    }
    return xtermLoadPromise;
  }

  function buildWsUrl(wsPath) {
    if (/^wss?:\/\//i.test(wsPath)) return wsPath;
    const proto = (typeof location !== "undefined" && location.protocol === "https:") ? "wss:" : "ws:";
    const host = (typeof location !== "undefined" && location.host) ? location.host : "127.0.0.1";
    return proto + "//" + host + wsPath;
  }

  function create(ctx) {
    const {el, append, t, h, accountRequest, refreshStatus, invalidateChoices, render} = ctx;
    let modal = null; // active PTY login modal controller

    function teardownModal(restoreFocus) {
      if (!modal) return;
      const cur = modal;
      modal = null;
      cur.closed = true;
      cur.running = false;
      if (cur.fitTimer !== null) {
        window.clearTimeout(cur.fitTimer);
        cur.fitTimer = null;
      }
      if (cur.statusPollTimer !== null) {
        window.clearTimeout(cur.statusPollTimer);
        cur.statusPollTimer = null;
      }
      if (cur.onKeyDown) document.removeEventListener("keydown", cur.onKeyDown, true);
      if (cur.themeObserver) {
        try { cur.themeObserver.disconnect(); } catch (_) {}
      }
      if (cur.mediaQuery && cur.onMediaChange && typeof cur.mediaQuery.removeEventListener === "function") {
        cur.mediaQuery.removeEventListener("change", cur.onMediaChange);
      }
      if (cur.resizeObserver) {
        try { cur.resizeObserver.disconnect(); } catch (_) {}
      }
      if (cur.ws) {
        try { cur.ws.onopen = cur.ws.onmessage = cur.ws.onerror = cur.ws.onclose = null; cur.ws.close(); } catch (_) {}
      }
      if (cur.term && typeof cur.term.dispose === "function") {
        try { cur.term.dispose(); } catch (_) {}
      }
      if (cur.backdrop && cur.backdrop.parentNode) {
        cur.backdrop.remove();
      }
      if (restoreFocus && cur.opener && cur.opener.isConnected && typeof cur.opener.focus === "function") {
        cur.opener.focus({preventScroll: true});
      }
      render();
    }

    function updateModalPill(cur, state) {
      if (!cur || !cur.pillSlot) return;
      cur.pillSlot.replaceChildren();
      if (state === "succeeded") {
        cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_succeeded"), "ok", "", true));
      } else if (state === "failed") {
        cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_failed"), "fail"));
      } else if (state === "cancelled") {
        cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_cancelled"), ""));
      } else {
        cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_running"), "busy"));
      }
    }

    async function completeModalLogin(cur) {
      if (!cur || cur.closed || cur.busy) return;
      cur.busy = true;
      cur.errEl.textContent = "";
      cur.errEl.hidden = true;
      cur.verifyBtn.disabled = true;
      cur.cancelBtn.disabled = true;
      try {
        const res = await accountRequest("pi/login/complete", {attempt: cur.attempt});
        if (cur.closed) return;
        if (res?.state === "succeeded") {
          cur.running = false;
          updateModalPill(cur, "succeeded");
          invalidateChoices();
          await refreshStatus();
          teardownModal(true);
          return;
        }
        cur.errEl.textContent = h.errorText(res?.reason || "auth_not_ready");
        cur.errEl.hidden = false;
      } catch (error) {
        if (!cur.closed) {
          cur.errEl.textContent = h.errorText(error.code);
          cur.errEl.hidden = false;
        }
      } finally {
        if (!cur.closed) {
          cur.busy = false;
          cur.verifyBtn.disabled = false;
          cur.cancelBtn.disabled = false;
        }
      }
    }

    async function cancelModalLogin(cur) {
      if (!cur || cur.closed) return;
      const attempt = cur.attempt;
      const wasRunning = cur.running;
      teardownModal(true);
      if (wasRunning && attempt) {
        try {
          await accountRequest("pi/login/cancel", {attempt});
        } catch (_) {}
        try { await refreshStatus(); } catch (_) {}
      }
    }

    function pollExitOutcome(cur, triesLeft) {
      if (!cur || cur.closed) return;
      if (cur.statusPollTimer !== null) {
        window.clearTimeout(cur.statusPollTimer);
        cur.statusPollTimer = null;
      }
      cur.statusPollTimer = window.setTimeout(async () => {
        cur.statusPollTimer = null;
        if (cur.closed) return;
        try {
          const st = await accountRequest("pi/login/status");
          if (cur.closed) return;
          if (st?.attempt === cur.attempt && st.state && st.state !== "running") {
            cur.running = false;
            updateModalPill(cur, st.state);
            if (st.state === "succeeded") {
              invalidateChoices();
              await refreshStatus();
              teardownModal(true);
              return;
            }
            if (st.state === "failed") {
              cur.errEl.textContent = h.errorText(st.reason, "js.settings.account.slot_login_failed");
              cur.errEl.hidden = false;
              cur.verifyBtn.disabled = true;
              await refreshStatus();
              return;
            }
            await refreshStatus();
            teardownModal(true);
            return;
          }
        } catch (_) {}
        if (triesLeft > 1 && !cur.closed) pollExitOutcome(cur, triesLeft - 1);
        else if (!cur.closed) cur.running = false;
      }, 250);
    }

    async function openPtyModal(started, opener) {
      if (modal) teardownModal(false);

      const backdrop = el("div", "acc-pty-backdrop");
      backdrop.dataset.piPtyModal = "1";
      const dialog = el("div", "acc-pty-modal");
      dialog.setAttribute("role", "dialog");
      dialog.setAttribute("aria-modal", "true");
      dialog.setAttribute("aria-labelledby", "acc-pty-modal-title");

      const head = el("div", "acc-pty-head");
      const title = el("h3", "acc-pty-title", t("js.settings.account.pi_modal_title"));
      title.id = "acc-pty-modal-title";
      const slotTag = el("span", "acc-pty-slot", started.label || started.slot_id || "");
      const pillSlot = el("span", "");
      const closeBtn = el("button", "acc-pty-close", "×");
      closeBtn.type = "button";
      closeBtn.setAttribute("aria-label", t("js.settings.account.cancel"));
      head.append(title, slotTag, pillSlot, el("span", "acc-pty-sp"), closeBtn);

      const hintKey = started.provider ? "js.settings.account.pi_modal_hint_provider" : "js.settings.account.pi_modal_hint";
      const hint = el("p", "acc-pty-hint", t(hintKey));
      const termHost = el("div", "acc-pty-term");
      const loadingEl = el("div", "acc-pty-loading", t("js.settings.account.pi_modal_loading"));
      termHost.append(loadingEl);

      const foot = el("div", "acc-pty-foot");
      const errEl = el("p", "acc-pty-err");
      errEl.setAttribute("role", "alert");
      errEl.hidden = true;
      const verifyBtn = h.ab(t("js.settings.account.pi_modal_verify"), null, {cls: "solid"});
      verifyBtn.dataset.piModalComplete = "1";
      const cancelBtn = h.ab(t("js.settings.account.cancel"), null);
      cancelBtn.dataset.piModalCancel = "1";
      foot.append(errEl, append(el("div", "acc-pty-acts"), cancelBtn, verifyBtn));

      dialog.append(head, hint, termHost, foot);
      backdrop.append(dialog);
      document.body.append(backdrop);

      const cur = {
        attempt: started.attempt,
        slotId: started.slot_id,
        wsPath: started.ws_path,
        running: true,
        closed: false,
        busy: false,
        opener,
        backdrop,
        dialog,
        pillSlot,
        termHost,
        errEl,
        verifyBtn,
        cancelBtn,
        term: null,
        fitAddon: null,
        ws: null,
        resizeObserver: null,
        fitTimer: null,
        statusPollTimer: null,
        themeObserver: null,
        mediaQuery: null,
        onMediaChange: null,
        onKeyDown: null
      };
      modal = cur;
      updateModalPill(cur, "running");

      verifyBtn.addEventListener("click", () => completeModalLogin(cur));
      cancelBtn.addEventListener("click", () => cancelModalLogin(cur));
      closeBtn.addEventListener("click", () => cancelModalLogin(cur));
      cur.onKeyDown = ev => {
        if (ev.key !== "Escape") return;
        const inTerm = !!(cur.termHost && (
          (ev.target && ev.target.nodeType && cur.termHost.contains(ev.target)) ||
          (document.activeElement && document.activeElement.nodeType && cur.termHost.contains(document.activeElement))
        ));
        if (cur.running && inTerm) return;
        ev.preventDefault();
        ev.stopPropagation();
        cancelModalLogin(cur);
      };
      document.addEventListener("keydown", cur.onKeyDown, true);

      try {
        await loadXterm();
        if (cur.closed) return;
        loadingEl.remove();

        const TerminalCtor = window.Terminal;
        const FitCtor = window.FitAddon?.FitAddon || window.FitAddon;
        const term = new TerminalCtor({
          cursorBlink: true,
          fontSize: 13,
          fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "' + SYMBOLS_FONT + '", monospace',
          scrollback: 2000,
          theme: buildTermTheme()
        });
        const fitAddon = typeof FitCtor === "function" ? new FitCtor() : null;
        if (fitAddon && typeof term.loadAddon === "function") term.loadAddon(fitAddon);
        if (typeof term.open === "function") term.open(termHost);
        if (fitAddon && typeof fitAddon.fit === "function") {
          try { fitAddon.fit(); } catch (_) {}
        }
        cur.term = term;
        cur.fitAddon = fitAddon;

        const applyTheme = () => {
          if (cur.term && cur.term.options) cur.term.options.theme = buildTermTheme();
        };
        if (typeof window.MutationObserver === "function" && document.documentElement) {
          cur.themeObserver = new window.MutationObserver(applyTheme);
          cur.themeObserver.observe(document.documentElement, {attributes: true, attributeFilter: ["data-theme"]});
        }
        if (typeof window.matchMedia === "function") {
          const mq = window.matchMedia("(prefers-color-scheme: dark)");
          if (mq && typeof mq.addEventListener === "function") {
            cur.mediaQuery = mq;
            cur.onMediaChange = applyTheme;
            mq.addEventListener("change", applyTheme);
          }
        }

        const wsSend = payload => {
          if (cur.ws && cur.ws.readyState === 1) {
            try { cur.ws.send(JSON.stringify(payload)); } catch (_) {}
          }
        };
        const sendSize = () => {
          if (!cur.term) return;
          const rows = cur.term.rows || 24;
          const cols = cur.term.cols || 80;
          wsSend({t: "size", rows, cols});
        };

        if (typeof term.onData === "function") {
          term.onData(data => wsSend({t: "in", data}));
        }
        if (typeof window.ResizeObserver === "function") {
          cur.resizeObserver = new window.ResizeObserver(() => {
            if (cur.closed) return;
            if (cur.fitTimer !== null) window.clearTimeout(cur.fitTimer);
            cur.fitTimer = window.setTimeout(() => {
              cur.fitTimer = null;
              if (cur.closed) return;
              if (cur.fitAddon && typeof cur.fitAddon.fit === "function") {
                try { cur.fitAddon.fit(); } catch (_) {}
              }
              sendSize();
            }, FIT_DEBOUNCE_MS);
          });
          cur.resizeObserver.observe(termHost);
        }

        const WS = window.WebSocket;
        if (typeof WS !== "function" || !started?.ws_path) throw new Error("ws_unavailable");
        const ws = new WS(buildWsUrl(started.ws_path));
        cur.ws = ws;
        ws.onopen = () => {
          if (cur.closed) return;
          sendSize();
          if (typeof term.focus === "function") term.focus();
        };
        ws.onmessage = ev => {
          if (cur.closed) return;
          let frame = null;
          try { frame = JSON.parse(ev.data); } catch (_) { return; }
          if (!frame || typeof frame !== "object") return;
          if (frame.t === "hello") {
            if (frame.state && frame.state !== "running") { cur.running = false; pollExitOutcome(cur, 6); }
            sendSize();
          } else if (frame.t === "out" && frame.data) {
            if (typeof term.write === "function") term.write(decodeBase64Bytes(frame.data));
          } else if (frame.t === "gap") {
            if (typeof term.writeln === "function") term.writeln("\r\n[" + t("js.settings.account.pi_modal_gap") + "]");
          } else if (frame.t === "ping") {
            wsSend({t: "pong"});
          } else if (frame.t === "exit" || frame.t === "closed") {
            cur.running = false;
            pollExitOutcome(cur, 8);
          }
        };
        ws.onerror = () => {
          if (!cur.closed && cur.running) {
            cur.errEl.textContent = t("js.settings.account.request_failed");
            cur.errEl.hidden = false;
          }
        };
      } catch (error) {
        if (!cur.closed) {
          loadingEl.remove();
          cur.errEl.textContent = h.errorText(error?.code, "js.settings.account.pi_pty_unavailable");
          cur.errEl.hidden = false;
        }
      }
      render();
    }

    return {
      open: openPtyModal,
      cancel() { if (modal) cancelModalLogin(modal); },
      teardown: teardownModal,
      isRunning() { return !!(modal && modal.running); },
      slotId() { return modal ? modal.slotId : ""; }
    };
  }

  window.WsSettingsAccountPiPty = {create, termScriptName};
}());
