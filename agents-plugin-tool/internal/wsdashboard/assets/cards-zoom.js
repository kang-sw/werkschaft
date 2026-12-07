  var ZOOM_STEPS = [0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.25, 1.5, 2];
  var MIN_ZOOM = ZOOM_STEPS[0], MAX_ZOOM = ZOOM_STEPS[ZOOM_STEPS.length - 1];
  var zoomByKey = new Map();
  var wheelRawByKey = new Map();
  var origZoomClear = zoomByKey.clear;
  zoomByKey.clear = function () {
    wheelRawByKey.clear();
    return origZoomClear.call(zoomByKey);
  };
  var zoomBound = false;

  function normZoom(z) {
    var n = Number(z);
    if (!isFinite(n) || n <= 0) return 1;
    var clamped = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, n));
    return Math.round(clamped * 100) / 100;
  }
  function stepZoomValue(cur, dir) {
    if (dir === 0) return 1;
    var z = normZoom(cur);
    if (dir > 0) {
      for (var i = 0; i < ZOOM_STEPS.length; i++) {
        if (ZOOM_STEPS[i] > z + 1e-6) return ZOOM_STEPS[i];
      }
      return MAX_ZOOM;
    }
    for (var j = ZOOM_STEPS.length - 1; j >= 0; j--) {
      if (ZOOM_STEPS[j] < z - 1e-6) return ZOOM_STEPS[j];
    }
    return MIN_ZOOM;
  }
  function wheelDeltaPx(deltaY, deltaMode) {
    var dy = Number(deltaY);
    if (!isFinite(dy) || !dy) return 0;
    var scale = deltaMode === 1 ? 16 : deltaMode === 2 ? 400 : 1;
    return Math.max(-320, Math.min(320, dy * scale));
  }
  // A discrete mouse-wheel notch (line/page deltaMode, or >= WHEEL_MOUSE_PX in pixel mode)
  // steps one ZOOM_STEPS notch like the toolbar +/- ladder; a smooth trackpad pinch
  // (< WHEEL_MOUSE_PX in pixel mode) stays continuous. Mirrors gallery.js RAIL_WHEEL_MOUSE_PX.
  var WHEEL_MOUSE_PX = 48;
  function wheelZoomValue(cur, deltaY, deltaMode) {
    var n = Number(cur);
    var base = isFinite(n) && n > 0 ? Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, n)) : 1;
    var rawDy = Number(deltaY);
    if (!isFinite(rawDy) || !rawDy) return base;
    if (deltaMode !== 0 || Math.abs(rawDy) >= WHEEL_MOUSE_PX) return stepZoomValue(base, rawDy < 0 ? 1 : -1);
    var dy = wheelDeltaPx(deltaY, deltaMode);
    if (!dy) return base;
    return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, base * Math.exp(-dy * 0.008)));
  }
  function zoomSvg(pathD) {
    return '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="' + pathD + '"/></svg>';
  }
  function zoomLabel(translated, key, fallback) {
    return translated && translated !== key ? translated : fallback;
  }
  function buildZoomGroup(onAction) {
    var grp = doc.createElement("span");
    grp.className = "d-zoom-grp";
    grp.setAttribute("role", "group");
    var tOut = zoomLabel(typeof wsT === "function" ? wsT("js.preview.zoom.out") : "", "js.preview.zoom.out", "Zoom out");
    var tReset = zoomLabel(typeof wsT === "function" ? wsT("js.preview.zoom.reset") : "", "js.preview.zoom.reset", "Reset zoom (100%)");
    var tIn = zoomLabel(typeof wsT === "function" ? wsT("js.preview.zoom.in") : "", "js.preview.zoom.in", "Zoom in");
    var outBtn = doc.createElement("button");
    outBtn.type = "button";
    outBtn.className = "ibtn d-zoom-btn d-zoom-out";
    outBtn.title = tOut;
    outBtn.setAttribute("aria-label", tOut);
    outBtn.innerHTML = zoomSvg("M5 12h14");
    var pctBtn = doc.createElement("button");
    pctBtn.type = "button";
    pctBtn.className = "d-zoom-pct";
    pctBtn.title = tReset;
    pctBtn.setAttribute("aria-label", tReset);
    pctBtn.textContent = "100%";
    var inBtn = doc.createElement("button");
    inBtn.type = "button";
    inBtn.className = "ibtn d-zoom-btn d-zoom-in";
    inBtn.title = tIn;
    inBtn.setAttribute("aria-label", tIn);
    inBtn.innerHTML = zoomSvg("M12 5v14M5 12h14");
    grp._zp = { out: outBtn, pct: pctBtn, in: inBtn };
    grp.appendChild(outBtn);
    grp.appendChild(pctBtn);
    grp.appendChild(inBtn);
    grp.addEventListener("click", function (e) { e.preventDefault(); e.stopPropagation(); });
    if (onAction) {
      outBtn.addEventListener("click", function (e) { e.preventDefault(); e.stopPropagation(); onAction(-1); });
      pctBtn.addEventListener("click", function (e) { e.preventDefault(); e.stopPropagation(); onAction(0); });
      inBtn.addEventListener("click", function (e) { e.preventDefault(); e.stopPropagation(); onAction(1); });
    }
    return grp;
  }
  function applyZoomToGroup(grp, z) {
    if (!grp) return;
    var pct = Math.round(z * 100);
    var p = grp._zp;
    var outBtn = (p && p.out) || (grp.querySelector && grp.querySelector(".d-zoom-out"));
    var pctBtn = (p && p.pct) || (grp.querySelector && grp.querySelector(".d-zoom-pct"));
    var inBtn = (p && p.in) || (grp.querySelector && grp.querySelector(".d-zoom-in"));
    if (pctBtn) pctBtn.textContent = pct + "%";
    if (outBtn) outBtn.disabled = z <= MIN_ZOOM;
    if (inBtn) inBtn.disabled = z >= MAX_ZOOM;
    if (z === 1) grp.removeAttribute && grp.removeAttribute("data-zoom-custom");
    else grp.setAttribute && grp.setAttribute("data-zoom-custom", String(pct));
  }
  function applyZoomToTarget(target, z) {
    if (!target) return;
    if (z === 1) {
      if (target.removeAttribute) target.removeAttribute("data-zoom");
      if (target.style) {
        if (target.style.removeProperty) target.style.removeProperty("--wb-zoom");
        else delete target.style["--wb-zoom"];
      }
    } else {
      if (target.setAttribute) target.setAttribute("data-zoom", String(Math.round(z * 100)));
      if (target.style) {
        if (target.style.setProperty) target.style.setProperty("--wb-zoom", String(z));
        else target.style["--wb-zoom"] = String(z);
      }
    }
  }
  function mockupKeyOfWrap(wrap) {
    if (!wrap || !wrap.querySelector) return "";
    var fr = wrap.querySelector(".doc-frame");
    if (!fr) return "";
    return fr.getAttribute("data-doc-key") || fr.getAttribute("data-doc") || fr.getAttribute("data-mockup-src") || "";
  }
  function getMockupZoom(key) {
    return key && zoomByKey.has(key) ? zoomByKey.get(key) : 1;
  }
  function syncWrapAndChrome(wrap, z) {
    applyZoomToTarget(wrap, z);
    var det = wrap.closest && wrap.closest("details.entry-panel");
    if (det) {
      var sum = null;
      for (var n = det.firstElementChild; n; n = n.nextElementSibling) {
        if (n.tagName === "SUMMARY") { sum = n; break; }
      }
      if (sum) applyZoomToGroup(child(sum, "d-zoom-grp"), z);
    }
    var cardEl = wrap.closest && wrap.closest('.bcard[data-kind="panel"]');
    if (cardEl && cardEl.querySelector) {
      var acts = cardEl.querySelector(".bc-hd .bc-acts");
      if (acts) applyZoomToGroup(child(acts, "d-zoom-grp"), z);
    }
  }
  function syncMockupElement(el) {
    if (!el) return;
    var wrap = el.classList && el.classList.contains("mockup-wrap") ? el : (el.closest ? el.closest(".mockup-wrap") : null);
    if (!wrap && el.querySelector) wrap = el.querySelector(".mockup-wrap");
    if (!wrap) return;
    var key = mockupKeyOfWrap(wrap);
    if (!key) return;
    syncWrapAndChrome(wrap, getMockupZoom(key));
  }
  function applyMockupZoom(key, z) {
    viewZoomKeys.add(key);
    if (z === 1) zoomByKey.delete(key); else zoomByKey.set(key, z);
    var seen = [];
    function checkWrap(w) {
      if (!w || seen.indexOf(w) >= 0) return;
      seen.push(w);
      if (mockupKeyOfWrap(w) === key) syncWrapAndChrome(w, z);
    }
    if (doc.querySelectorAll) {
      Array.prototype.forEach.call(doc.querySelectorAll(".mockup-wrap"), checkWrap);
    }
    cards.forEach(function (c) {
      if (c && c.el && c.el.querySelectorAll) {
        Array.prototype.forEach.call(c.el.querySelectorAll(".mockup-wrap"), checkWrap);
      }
    });
    return z;
  }
  function setMockupZoom(key, nextZoom) {
    if (!key) return 1;
    wheelRawByKey.delete(key);
    return applyMockupZoom(key, normZoom(nextZoom));
  }
  function wheelMockupZoom(key, deltaY, deltaMode) {
    if (!key) return 1;
    var dy = wheelDeltaPx(deltaY, deltaMode);
    if (!dy) return getMockupZoom(key);
    var cur = wheelRawByKey.has(key) ? wheelRawByKey.get(key) : getMockupZoom(key);
    var rawNext = wheelZoomValue(cur, deltaY, deltaMode);
    if (rawNext === 1) wheelRawByKey.delete(key); else wheelRawByKey.set(key, rawNext);
    return applyMockupZoom(key, normZoom(rawNext));
  }
  function stepMockupZoom(key, dir) {
    if (!key) return 1;
    return setMockupZoom(key, stepZoomValue(getMockupZoom(key), dir));
  }
  function findMockupWrapForTarget(t) {
    if (!t || !t.closest) return null;
    var wrap = t.closest(".mockup-wrap");
    if (wrap) {
      var ownerDet = wrap.closest("details.entry-panel");
      if (ownerDet && !ownerDet.open) return null;
      if (doc.documentElement && doc.documentElement.hasAttribute("data-overview") && !wrap.closest(".overview-preview-stage") && !wrap.closest(".bgal")) return null;
      return wrap;
    }
    var det = t.closest("details.entry-panel[data-zoom-ctrl][open]");
    if (det) {
      if (doc.documentElement && doc.documentElement.hasAttribute("data-overview") && !det.closest(".overview-preview-stage") && !det.closest(".bgal")) return null;
      return det.querySelector(".doc-body > .mockup-wrap") || det.querySelector(".mockup-wrap");
    }
    var pcard = t.closest('.bcard[data-kind="panel"]');
    if (pcard && (pcard.getAttribute("data-size") !== "fold" || pcard.hasAttribute("data-max") || pcard.hasAttribute("data-overview-live"))) {
      if (doc.documentElement && doc.documentElement.hasAttribute("data-overview") && !pcard.closest(".overview-preview-stage") && !pcard.closest(".bgal")) return null;
      return pcard.querySelector(".panel-card-doc > .mockup-wrap");
    }
    return null;
  }
  function onMockupWheel(e) {
    if (!e || e.defaultPrevented || e._wsZoomHandled || !(e.ctrlKey || e.metaKey)) return;
    var wrap = findMockupWrapForTarget(e.target);
    if (!wrap) return;
    var key = mockupKeyOfWrap(wrap);
    if (!key) return;
    e._wsZoomHandled = true;
    e.preventDefault();
    if (typeof e.deltaY !== "number" || !isFinite(e.deltaY) || !e.deltaY) return;
    wheelMockupZoom(key, e.deltaY, e.deltaMode);
  }
  function onMockupZoomMessage(e) {
    if (!e || !e.source || !e.data || typeof e.data !== "object") return;
    var dir = e.data.wsPreviewZoom;
    if (dir !== 1 && dir !== -1 && dir !== 0) return;
    var frames = [];
    function collect(f) {
      if (f && frames.indexOf(f) < 0) frames.push(f);
    }
    if (doc.querySelectorAll) {
      Array.prototype.forEach.call(doc.querySelectorAll(".mockup-wrap > iframe.doc-frame.mockup-frame"), collect);
    }
    cards.forEach(function (c) {
      if (c && c.el && c.el.querySelectorAll) {
        Array.prototype.forEach.call(c.el.querySelectorAll(".mockup-wrap > iframe.doc-frame.mockup-frame"), collect);
      }
    });
    for (var i = 0; i < frames.length; i++) {
      var f = frames[i];
      if (f.contentWindow && e.source === f.contentWindow) {
        var key = mockupKeyOfWrap(f.parentNode) || f.getAttribute("data-doc-key") || f.getAttribute("data-doc") || f.getAttribute("data-mockup-src") || "";
        if (key) {
          if (dir === 0) stepMockupZoom(key, 0);
          else if (typeof e.data.deltaY === "number" && isFinite(e.data.deltaY)) {
            if (e.data.deltaY) wheelMockupZoom(key, e.data.deltaY, e.data.deltaMode);
          } else stepMockupZoom(key, dir);
        }
        return;
      }
    }
  }

