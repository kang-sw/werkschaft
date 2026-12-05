(function (global) {
  "use strict";

  const SVG_NS = "http://www.w3.org/2000/svg";

  function makeSvg(doc, paths) {
    const svg = doc.createElementNS(SVG_NS, "svg");
    svg.setAttribute("class", "ws-cm-i");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    for (const spec of paths) {
      const el = doc.createElementNS(SVG_NS, spec.tag);
      for (const [k, v] of Object.entries(spec.attrs)) el.setAttribute(k, v);
      svg.append(el);
    }
    return svg;
  }

  const ICONS = {
    interrupt: [
      { tag: "circle", attrs: { cx: "12", cy: "12", r: "9" } },
      { tag: "path", attrs: { d: "M9 8v8M15 8v8" } }
    ],
    stopProcess: [{ tag: "path", attrs: { d: "M12 2v10M6.3 5.7a9 9 0 1 0 11.4 0" } }],
    resetSession: [{ tag: "path", attrs: { d: "M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7M14 10v7" } }],
    pin: [
      { tag: "path", attrs: { d: "M12 17v5" } },
      { tag: "path", attrs: { d: "M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 1 1 0 0 0 1-1V4a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v1a1 1 0 0 0 1 1 1 1 0 0 1 1 1z" } }
    ],
    gear: [
      { tag: "circle", attrs: { cx: "12", cy: "12", r: "3" } },
      { tag: "path", attrs: { d: "M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" } }
    ],
    close: [{ tag: "path", attrs: { d: "M6 6l12 12M18 6 6 18" } }],
    avatar: [
      { tag: "circle", attrs: { cx: "12", cy: "12", r: "9" } },
      { tag: "circle", attrs: { cx: "9.2", cy: "10.6", r: "1.1", fill: "currentColor", stroke: "none" } },
      { tag: "circle", attrs: { cx: "14.8", cy: "10.6", r: "1.1", fill: "currentColor", stroke: "none" } },
      { tag: "path", attrs: { d: "M9 14.5c.8 1.2 1.9 1.8 3 1.8s2.2-.6 3-1.8" } }
    ],
    external: [
      { tag: "path", attrs: { d: "M15 3h6v6" } },
      { tag: "path", attrs: { d: "M10 14 21 3" } },
      { tag: "path", attrs: { d: "M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" } }
    ],
  };

  function statusForSnapshot(snap, t) {
    const st = snap?.state || "laptop_ambient";
    const unreadAgent = Number(snap?.unreadAgent) || 0;
    if (snap?.pendingApproval && snap.pendingApproval.requestId) {
      return { dot: "approval", subtitle: t("js.companion.messenger.status.approval_paused", "Paused — waiting for 1-click approval") };
    }
    if (st === "phone_active") {
      return { dot: "phone", subtitle: t("js.companion.messenger.status.phone", "Checking smartphone with one hand") };
    }
    if (st === "laptop_work") {
      return { dot: "work", subtitle: t("js.companion.messenger.status.work", "Handling your request on laptop") };
    }
    if (snap?.unavailable) {
      return { dot: "unavailable", subtitle: t("js.companion.messenger.status.unavailable", "Companion is temporarily unavailable — send a message to retry") };
    }
    if (st === "laptop_sleepy") {
      return { dot: "sleepy", subtitle: t("js.companion.messenger.status.sleepy", "Dozing off… knock the glass to wake up") };
    }
    if (unreadAgent > 0) {
      return { dot: "buzz", subtitle: t("js.companion.messenger.status.buzz", "Smartphone buzz! Waiting to check") };
    }
    if (snap?.phoneFaceDown) {
      return { dot: "facedown", subtitle: t("js.companion.messenger.status.facedown", "Bleeh! Phone placed face-down") };
    }
    return { dot: "laptop", subtitle: t("js.companion.messenger.status.laptop", "Working on laptop · send a message to ping phone") };
  }

  const POPUP_DEFAULT_W = 360;
  const POPUP_DEFAULT_H = 540;
  const VIEWPORT_MARGIN = 12;
  const ANCHOR_GAP = 12;

  function clamp(v, lo, hi) {
    return Math.min(Math.max(v, lo), hi);
  }

  // Pure viewport-clamped anchor math (exported for unit tests).
  function computePopupRect(anchorRect, viewport, popupSize) {
    const vw = Math.max(320, Number(viewport?.width) || 1280);
    const vh = Math.max(320, Number(viewport?.height) || 800);
    const maxW = Math.max(260, vw - VIEWPORT_MARGIN * 2);
    const maxH = Math.max(280, vh - VIEWPORT_MARGIN * 2);
    const width = Math.min(Number(popupSize?.width) || POPUP_DEFAULT_W, maxW);
    const height = Math.min(Number(popupSize?.height) || POPUP_DEFAULT_H, maxH);

    let left = VIEWPORT_MARGIN;
    let top = vh - height - VIEWPORT_MARGIN;
    let caretSide = "left";
    let caretBottom = 96;

    if (anchorRect && Number.isFinite(anchorRect.right) && Number.isFinite(anchorRect.bottom) && anchorRect.width > 0) {
      const rightSpace = vw - anchorRect.right - ANCHOR_GAP - VIEWPORT_MARGIN;
      const leftSpace = anchorRect.left - ANCHOR_GAP - VIEWPORT_MARGIN;
      if (rightSpace >= width || rightSpace >= leftSpace) {
        left = clamp(anchorRect.right + ANCHOR_GAP, VIEWPORT_MARGIN, vw - width - VIEWPORT_MARGIN);
        caretSide = "left";
      } else {
        left = clamp(anchorRect.left - ANCHOR_GAP - width, VIEWPORT_MARGIN, vw - width - VIEWPORT_MARGIN);
        caretSide = "right";
      }
      const desiredBottom = Math.min(vh - VIEWPORT_MARGIN, Math.max(anchorRect.bottom, VIEWPORT_MARGIN + height));
      top = clamp(desiredBottom - height, VIEWPORT_MARGIN, vh - height - VIEWPORT_MARGIN);
      const anchorMidY = anchorRect.top + (anchorRect.height || 0) * 0.5;
      const popupBottom = top + height;
      caretBottom = clamp(Math.round(popupBottom - anchorMidY), 28, Math.max(28, height - 36));
    }

    return {
      left: Math.round(left), top: Math.round(top),
      width: Math.round(width), height: Math.round(height),
      caretSide, caretBottom: Math.round(caretBottom)
    };
  }

  const api = {
    ICONS, makeSvg, statusForSnapshot, computePopupRect, clamp
  };
  global.WsCompanionMessengerMd = api;
  if (global.WsCompanion) {
    global.WsCompanion.messengerMd = api;
  }
})(window);
