(function (C) {
  "use strict";

  // Rail alert source pill (.ws-companion-alert-src): when a rail row raises
  // the companion's `!` (a pending approval or a new ask), the pill names that
  // session and why ("<session> · Approval" / "<session> · New ask") and
  // jumps to it in one click through the rail row's own link, so the jump is
  // the canonical rail navigation (shell route, rail close) and not a copy.
  // - textContent-only (a session label is user text; zero innerHTML).
  // - Titles fold control and bidi-override characters and clip with an
  //   ellipsis; CSS clips the rendered width again.
  // - Width is measured once per text change; per-frame placement only
  //   writes a transform.
  const TITLE_MAX = 32;
  const TOOLTIP_MAX = 120;
  const PAD = 8;
  const GAP = 6;
  const DEFAULT_BOTTOM = 32;
  const REASONS = {
    approval: ["js.companion.alert.approval", "Approval"],
    ask: ["js.companion.alert.ask", "New ask"]
  };
  const UNSAFE = /[\u0000-\u001f\u007f-\u009f\u00ad\u061c\u200b-\u200f\u2028-\u202e\u2060-\u206f\ufeff]+/g;

  function tOr(key, fallback) {
    if (typeof window.wsT === "function") {
      const val = window.wsT(key);
      if (val && val !== key) return val;
    }
    return fallback;
  }

  function clamp(v, lo, hi) { return hi < lo ? lo : v < lo ? lo : v > hi ? hi : v; }

  // snapPx rounds a CSS px coordinate to the device pixel grid (DPR 1-2):
  // crisp text, and half-px steps at DPR 2 for smoother micro-motion.
  function snapPx(v) {
    const dpr = Math.max(1, Math.min(window.devicePixelRatio || 1, 2));
    return Math.round(v * dpr) / dpr;
  }

  // cleanTitle folds a raw label to one safe line of at most max runes,
  // ending in an ellipsis when clipped; an empty label falls back.
  function cleanTitle(raw, fallback, max = TITLE_MAX) {
    const fold = s => typeof s === "string" ? s.replace(UNSAFE, " ").replace(/\s+/g, " ").trim() : "";
    const text = fold(raw) || fold(fallback);
    const runes = Array.from(text);
    return runes.length > max ? runes.slice(0, max - 1).join("").trimEnd() + "\u2026" : text;
  }

  // rowTitle reads a rail row's human label (a renamed session's label span,
  // else its reply id), or the raw label text from a structured rail snapshot.
  function rowTitle(row, rid) {
    const node = row?.querySelector?.(".rl .rid") || row?.querySelector?.(".rid");
    return cleanTitle(typeof row === "string" ? row : node?.textContent, rid, TOOLTIP_MAX);
  }

  function reasonLabel(reason) {
    const pair = REASONS[reason] || REASONS.ask;
    return tOr(pair[0], pair[1]);
  }

  // jump clicks the rail row's link for rid; false when the rail has no row.
  function jump(doc, rid) {
    if (!rid || typeof doc?.querySelector !== "function") return false;
    const esc = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(rid) : String(rid).replace(/["\\]/g, "\\$&");
    const row = doc.querySelector('.rs[data-rid="' + esc + '"]');
    const link = row?.querySelector?.("a.rl[href]") || row?.querySelector?.("a[href]");
    if (!link || typeof link.click !== "function") return false;
    link.click();
    return true;
  }

  function measureBottom(doc) {
    try {
      const bar = doc?.getElementById?.("shell-bottom") || doc?.querySelector?.(".shell-bottom");
      const r = bar && !bar.hidden && bar.getBoundingClientRect?.();
      if (r && Number.isFinite(r.height) && r.height > 0) return Math.ceil(r.height) + 6;
    } catch (_) { /* fake DOM */ }
    return DEFAULT_BOTTOM;
  }

  function create(parentNode, doc) {
    let el = null, titleEl = null, reasonEl = null, current = null;
    let width = 0, height = 24, bottom = DEFAULT_BOTTOM, bottomVh = -1, lastLeft = NaN, lastTop = NaN;

    function onClick(event) {
      if (!current) return;
      // A modified or middle click keeps the link's own behavior (new tab).
      if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const rid = current.rid;
      if (jump(doc, rid)) {
        event.preventDefault();
        event.stopPropagation?.();
      }
      // Without a rail row the plain link click reaches the shell's own
      // link interception (same-origin /s/<rid> navigation).
      hide();
    }

    function ensure() {
      if (el || !parentNode || !doc) return el;
      el = doc.createElement("a");
      lastLeft = lastTop = NaN;
      el.className = "ws-companion-alert-src";
      el.setAttribute("aria-live", "polite");
      el.dataset.open = "0";
      el.hidden = true;
      titleEl = doc.createElement("span");
      titleEl.className = "ws-companion-alert-title";
      const sep = doc.createElement("span");
      sep.className = "ws-companion-alert-sep";
      sep.setAttribute("aria-hidden", "true");
      sep.textContent = "\u00b7";
      reasonEl = doc.createElement("span");
      reasonEl.className = "ws-companion-alert-reason";
      el.append(titleEl, sep, reasonEl);
      el.addEventListener("click", onClick);
      parentNode.append(el);
      return el;
    }

    // show labels the pill for one alert source {rid, title, reason}.
    function show(src) {
      const rid = typeof src?.rid === "string" ? src.rid : "";
      if (!rid) return false;
      const node = ensure();
      if (!node) return false;
      const reason = src.reason === "approval" ? "approval" : "ask";
      const full = cleanTitle(src.title, rid, TOOLTIP_MAX);
      const title = cleanTitle(full, rid);
      const label = reasonLabel(reason);
      const changed = !current || current.rid !== rid || current.reason !== reason || current.title !== title || node.hidden;
      current = { rid, reason, title };
      titleEl.textContent = title;
      reasonEl.textContent = label;
      node.dataset.reason = reason;
      node.setAttribute("href", "/s/" + encodeURIComponent(rid));
      node.title = tOr("js.companion.alert.open", "Open this session") + ": " + full;
      node.setAttribute("aria-label", full + " \u00b7 " + label);
      node.hidden = false;
      node.dataset.open = "1";
      if (changed) {
        width = node.offsetWidth || 0;
        height = node.offsetHeight || 24;
        bottomVh = -1;
      }
      return true;
    }

    function hide() {
      current = null;
      if (!el) return;
      el.dataset.open = "0";
      el.hidden = true;
    }

    // position perches the pill over the character's head, above a visible
    // quip bubble (ctx.above) so the two never overlap, clamped on screen.
    // A per-frame head crown anchor (ctx.headAnchor) wins over the coarse
    // projected bounds; coordinates snap to device pixels and an unchanged
    // placement skips the transform write.
    function position(ctx) {
      if (!el || el.hidden || !ctx) return null;
      const vw = ctx.vw > 0 ? ctx.vw : 1280, vh = ctx.vh > 0 ? ctx.vh : 800;
      if (!width) { width = el.offsetWidth || 140; height = el.offsetHeight || 24; }
      if (bottomVh !== vh) { bottom = measureBottom(doc); bottomVh = vh; }
      const ha = ctx.headAnchor, pb = ctx.projectedBounds, bb = ctx.bodyBox;
      let x = Number.isFinite(ctx.position?.x) ? ctx.position.x : vw / 2, top = (ctx.position?.y || 120) - (ctx.vrmHeight || 160);
      if (ha && Number.isFinite(ha.viewportX) && Number.isFinite(ha.viewportY)) {
        x = ha.viewportX;
        top = ha.viewportY;
      } else if (pb && Number.isFinite(pb.viewportX) && Number.isFinite(pb.viewportY) && pb.width > 0 && pb.height > 0) {
        x = pb.viewportX + pb.width / 2;
        top = pb.viewportY;
      } else if (bb && Number.isFinite(bb.x) && Number.isFinite(bb.y)) {
        x = bb.x + (bb.width || 0) / 2;
        top = bb.y;
      }
      let rawTop = top - height - GAP;
      if (Number.isFinite(ctx.above)) rawTop = Math.min(rawTop, ctx.above - height - GAP);
      const left = snapPx(clamp(x - width / 2, PAD, vw - width - PAD));
      const y = snapPx(clamp(rawTop, PAD, vh - bottom - height - PAD));
      if (left !== lastLeft || y !== lastTop) {
        lastLeft = left;
        lastTop = y;
        el.style.transform = "translate3d(" + left + "px," + y + "px,0)";
      }
      return { left, top: y, width, height };
    }

    function dispose() {
      current = null;
      if (el) {
        el.removeEventListener?.("click", onClick);
        el.remove?.();
        el = null;
      }
    }

    return {
      show,
      hide,
      position,
      dispose,
      current() { return current; },
      element() { return el; },
      isVisible() { return !!(el && !el.hidden); }
    };
  }

  C.alertSource = { TITLE_MAX, cleanTitle, rowTitle, jump, create };
})(window.WsCompanion);
