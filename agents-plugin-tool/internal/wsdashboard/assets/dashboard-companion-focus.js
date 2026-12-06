(function (C) {
  "use strict";

  // Input kinds that count as the user being here. A press or keystroke
  // inside a session frame never reaches this window, so the shell relays
  // one as a document event (ws-shell-focus on a press, ws-shell-activity,
  // throttled, on typing or scrolling).
  const INPUTS = ["pointerdown", "keydown", "wheel", "touchstart"];
  const RELAYS = ["ws-shell-focus", "ws-shell-activity"];
  const AWAY_AFTER_MS = 5 * 60 * 1000;

  // focusReporter tells the daemon which session and resolved pack this
  // shell's companion shows, so an agent director can digest that session.
  // Every report is tied to the shell stream's token and is best-effort: a
  // refusal, an older daemon (404), a gone stream (410) or a network error
  // is ignored without a retry; the next state change reports again.
  // It sends nothing unless the config is at the avatar level in agent mode
  // (WsCompanion.levelOf), and it sends a
  // clear only after a non-empty report for the same token.
  //
  // It also detects the user going away: input only stamps lastUserAt in
  // memory (never a POST per event); one timer, armed for the time left until
  // the threshold, flips away when nothing came, and a hidden tab is away at
  // once. Each edge posts once: every report while away carries away:true,
  // the first after waking carries away:false, and an active report omits the
  // field (an older daemon ignores it; T0). Subscribers hear every edge.
  function focusReporter(env = {}) {
    const doc = env.document, win = env.window || doc;
    const now = env.now || (() => Date.now());
    const setT = env.setTimeout || (typeof setTimeout === "function" ? setTimeout : null);
    const clearT = env.clearTimeout || (typeof clearTimeout === "function" ? clearTimeout : () => {});
    const threshold = env.awayThresholdMs > 0 ? env.awayThresholdMs : AWAY_AFTER_MS;
    const capture = { capture: true, passive: true };
    const subs = new Set();
    let token = "", config = null, rid = "", pack = "", last = null;
    let lastUserAt = now(), away = false, timer = null, disposed = false;

    // Only the avatar level runs a Puppeteer: the messenger level never
    // reports focus, whatever its director says.
    function agent() { return !!config && C.levelOf?.(config) === "avatar" && config.director === "agent"; }
    function visible() { return doc?.visibilityState === "visible"; }

    function post(body) {
      // A viewer the daemon refused the Brain reaches only refusals here; a LAN
      // viewer with the token reports like a local one. keepalive lets the
      // away edge survive a phone locking or switching apps (small body).
      if (env.skip?.()) return;
      try {
        const request = (env.fetch || fetch)("/api/companion/focus", {
          method: "POST",
          credentials: "same-origin",
          keepalive: true,
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body)
        });
        Promise.resolve(request).catch(() => {});
      } catch (_) { /* best effort */ }
    }

    function sync() {
      if (!token || disposed) return;
      const shown = agent() && visible() && rid && pack;
      const sessionId = shown ? rid : "", resolved = shown ? pack : "";
      const gone = agent() && away;
      const prior = last && last.token === token ? last : null;
      if (!!prior?.away === gone && (sessionId ? prior?.sessionId === sessionId && prior.pack === resolved : !prior?.sessionId)) return;
      const body = { token, sessionId, pack: resolved };
      if (gone) body.away = true;
      else if (prior?.away && agent()) body.away = false;
      last = { token, sessionId, pack: resolved, away: gone };
      post(body);
    }

    function arm() {
      if (timer !== null) { clearT(timer); timer = null; }
      if (disposed || away || !setT) return;
      timer = setT(check, Math.max(0, lastUserAt + threshold - now()));
    }

    function check() {
      timer = null;
      if (now() - lastUserAt >= threshold) setAway(true);
      else arm();
    }

    function setAway(next) {
      if (disposed || away === next) return;
      away = next;
      if (!next) lastUserAt = now();
      sync();
      C.stateMachine?.reportMetadata?.({ ui: { away } });
      for (const fn of [...subs]) { try { fn(away); } catch (_) { /* a listener's fault */ } }
      arm();
    }

    function input() {
      lastUserAt = now();
      if (away && visible()) setAway(false);
    }

    function onVisibility() {
      if (visible()) setAway(false);
      else setAway(true);
      sync();
    }

    doc?.addEventListener?.("visibilitychange", onVisibility);
    for (const kind of INPUTS) win?.addEventListener?.(kind, input, capture);
    // Relays are document events with their own names, never INPUTS, so they
    // listen on the document even when it doubles as the window.
    for (const kind of RELAYS) doc?.addEventListener?.(kind, input);
    if (doc && !visible()) away = true;
    arm();

    return {
      token(next) { token = typeof next === "string" ? next : ""; sync(); },
      config(next) { config = next && typeof next === "object" ? next : null; sync(); },
      show(nextRid, nextPack) { rid = nextRid || ""; pack = nextPack || ""; sync(); },
      away() { return away; },
      subscribe(fn) {
        if (typeof fn !== "function") return () => {};
        subs.add(fn);
        return () => { subs.delete(fn); };
      },
      dispose() {
        if (disposed) return;
        disposed = true;
        if (timer !== null) { clearT(timer); timer = null; }
        doc?.removeEventListener?.("visibilitychange", onVisibility);
        for (const kind of INPUTS) win?.removeEventListener?.(kind, input, capture);
        for (const kind of RELAYS) doc?.removeEventListener?.(kind, input);
        subs.clear();
      }
    };
  }

  C.focusReporter = focusReporter;
  if (typeof document !== "undefined" && document.addEventListener) {
    C.focus = focusReporter({ document, window, skip: () => !!window.WsCompanionMessenger?.isBrainDenied?.() });
  }
})(window.WsCompanion);
