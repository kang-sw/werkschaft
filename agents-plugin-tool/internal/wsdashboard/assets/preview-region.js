  // Region capture ("camera mode") on image and frame preview cards.
  // Concatenated inside the preview bundle IIFE between preview-track.js and
  // preview-edit.js. One capture session per card lives on card._pvRegion; the
  // overlay layer is the only node it adds to the card body, and every
  // listener it binds is pushed onto session.cleanups, so regionTeardown
  // leaves the card exactly as it was. Geometry comes from the lazily
  // imported preview-region-capture module (root data-preview-region-module).
  PV_ICONS.camera = '<path d="M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3z"/><circle cx="12" cy="13" r="3"/>';
  var REGION_HANDLES = ["nw", "n", "ne", "e", "se", "s", "sw", "w"];
  var REGION_ABS = /^(?:\/|[A-Za-z]:[\\/]|\\\\)/;
  var regionModule = null, regionSeq = 0, regionLineageSeq = 0, regionLive = [];

  function regionLoad() {
    if (!regionModule) {
      regionModule = import(root.getAttribute("data-preview-region-module")).catch(function (e) {
        regionModule = null;
        throw e;
      });
    }
    return regionModule;
  }
  function regionKind(card) {
    var k = card && card.el && card.el.getAttribute ? card.el.getAttribute("data-preview-kind") : "";
    return REGION_KINDS[k] ? k : "";
  }
  function regionSupported() {
    return !!(window.WsComposer && typeof window.WsComposer.addPreviewRegionCapture === "function" &&
      typeof window.WsComposer.openCaptureNote === "function" && root.getAttribute("data-preview-region-module"));
  }
  function regionSessionOK(card) { return sessionActive && !card._previewClosed; }
  function regionToast(text) {
    if (window.WsToast && typeof window.WsToast.show === "function") window.WsToast.show(text, { kind: "warn" });
  }
  // regionPath is the capture's absolute file path: the preview answer's
  // abs when the host gave one, else root + path as openWeb builds it.
  function regionPath(card) {
    var d = card.data, abs = card._previewAbs;
    if (typeof abs === "string" && REGION_ABS.test(abs)) return abs;
    if (!d.out && d.root) return d.root.replace(/[\\/]+$/, "") + "/" + d.path;
    return d.path;
  }

  // Header action: one persistent .ibtn per card (panes included), shown
  // only for image/frame previews while the composer exposes its capture
  // API; disabled while no session can receive the capture (3344).
  function regionAction(card) {
    var st = card._pvEdit;
    if (!regionKind(card) || !regionSupported() || (st && !st.viewOnly)) {
      regionTeardown(card, "retarget");
      return null;
    }
    if (!card._pvRegionBtn) {
      var b = mk("button", "ibtn pv-cam-btn");
      b.type = "button";
      b.setAttribute("data-pv-camera", "");
      b.setAttribute("data-bpc-exempt", "");
      b.innerHTML = '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' + PV_ICONS.camera + "</svg>";
      b._pvRegionAction = true;
      b.addEventListener("click", function (e) {
        e.preventDefault();
        e.stopPropagation();
        if (card._pvRegion) regionTeardown(card, "toggle");
        else regionOpen(card);
      });
      card._pvRegionBtn = b;
    }
    regionSyncButton(card);
    return card._pvRegionBtn;
  }
  function regionSyncButton(card) {
    var b = card && card._pvRegionBtn;
    if (!b) return;
    var on = !!card._pvRegion, ok = regionSessionOK(card);
    var label = !ok ? wsT("js.preview.capture.nosession") : on ? wsT("js.preview.capture.exit") : wsT("js.preview.capture.open");
    b.setAttribute("aria-pressed", on ? "true" : "false");
    b.disabled = !ok && !on;
    b.title = label;
    b.setAttribute("aria-label", label);
  }

  // Per-kind hooks. anchor(s) is the element the selection is stored
  // relative to; bounds(s) the drawable content rect in viewport px;
  // measure(s, r) the attachable rect for a viewport selection r (null when
  // nothing attachable); produce(s) resolves the attachment
  // {rect, image, raster, lineage, lineageState} or null.
  var REGION_KINDS = {
    image: {
      unit: "px",
      anchor: function (s) { return s.card.body.querySelector(".pv-img img"); },
      bounds: function (s) {
        var img = s.anchor;
        if (!img || !img.naturalWidth || !img.naturalHeight) return null;
        var r = img.getBoundingClientRect(), fit = window.getComputedStyle(img).objectFit || "fill";
        return s.mod.imageContentRect({ x: r.left, y: r.top, width: r.width, height: r.height },
          { width: img.naturalWidth, height: img.naturalHeight }, fit);
      },
      measure: function (s, sel) {
        var img = s.anchor, content = sel && this.bounds(s);
        return content ? s.mod.intrinsicCrop(sel, content, { width: img.naturalWidth, height: img.naturalHeight }) : null;
      },
      produce: function (s) {
        var img = s.anchor, crop = this.measure(s, s.rect());
        if (!crop) return Promise.resolve(null);
        var out = { rect: crop, image: null, raster: "capture-failed", lineage: null, lineageState: "none" };
        return new Promise(function (resolve) {
          try {
            var cv = doc.createElement("canvas");
            cv.width = crop.width;
            cv.height = crop.height;
            cv.getContext("2d").drawImage(img, crop.x, crop.y, crop.width, crop.height, 0, 0, crop.width, crop.height);
            cv.toBlob(function (blob) {
              if (blob && blob.type === "image/png" && blob.size) { out.image = blob; out.raster = "ok"; }
              resolve(out);
            }, "image/png");
          } catch (e) { resolve(out); }
        });
      }
    },
    frame: {
      unit: "css px",
      anchor: function (s) { return s.card.body.querySelector(".pv-sand-stage > iframe"); },
      bounds: function (s) {
        var r = s.anchor && s.anchor.getBoundingClientRect();
        return r && r.width > 0 && r.height > 0 ? { x: r.left, y: r.top, width: r.width, height: r.height } : null;
      },
      // The frame rect is in the iframe's CSS px: undo any outer scale with
      // the layer's own ratio, then the card's preview zoom.
      measure: function (s, sel) {
        var box = sel && this.bounds(s);
        if (!box) return null;
        var k = regionScale(s), z = s.card._previewZoom || 1;
        var r = s.mod.outwardInt(s.mod.toFrameRect(
          { x: sel.x * k, y: sel.y * k, width: sel.width * k, height: sel.height * k },
          { x: box.x * k, y: box.y * k, width: box.width * k, height: box.height * k }, z));
        return r.width > 0 && r.height > 0 ? r : null;
      },
      produce: function (s) { return regionFrameProduce(s); }
    }
  };

  function regionFrameItem(s) {
    return previewFrames.find(function (item) { return item.owner === s.card && item.frame === s.anchor; });
  }
  // Invalidate as soon as a drag changes the selection, not just at pointerup.
  // A frame reload and every camera exit take this same cancellation path.
  function regionInvalidate(s) {
    s.resultSeq++;
    if (s.work) { s.work.stop(); s.work = null; }
    if (s.lineagePending) s.lineagePending.finish(null);
    s.result = null;
    s.pending = null;
  }
  function regionWork(s) {
    var resolve, job = { seq: s.resultSeq, end: performance.now() + s.mod.CAPTURE_DEADLINE_MS, stopped: false };
    job.signal = new Promise(function (r) { resolve = r; });
    job.stop = function () {
      if (job.stopped) return;
      job.stopped = true;
      clearTimeout(job.timer);
      resolve(null);
    };
    job.timer = setTimeout(job.stop, s.mod.CAPTURE_DEADLINE_MS);
    job.current = function () { return !s.closed && s.resultSeq === job.seq; };
    job.active = function () { return job.current() && !job.stopped && performance.now() < job.end; };
    job.wait = function (p) { return Promise.race([p, job.signal]); };
    s.work = job;
    return job;
  }
  function regionLineage(s, job, rect) {
    var item = regionFrameItem(s);
    if (!item) return Promise.resolve(null);
    var request;
    var answer = new Promise(function (resolve) {
      request = {
        id: ++regionLineageSeq,
        finish: function (lineage) {
          if (s.lineagePending === request) s.lineagePending = null;
          resolve(lineage);
        }
      };
      s.lineagePending = request;
      try { item.frame.contentWindow.postMessage({ wsPreviewLineage: { id: request.id, rect: rect } }, "*"); }
      catch (e) { request.finish(null); }
    });
    return job.wait(answer).then(function (lineage) {
      request.finish(null);
      return lineage;
    });
  }
  // The bridge can live on the outer shell rather than the session iframe.
  // Cross-origin parents cannot be inspected and end the same-origin walk.
  function regionCaptureHost() {
    for (var w = window; w;) {
      try {
        if (window.WsDesktopCaps && window.WsDesktopCaps.forWindow(w).has("capture.rect.v1") &&
            w.wsDaemonNativeCapture && typeof w.wsDaemonNativeCapture.capture === "function") return w;
        if (w === w.parent) break;
        w = w.parent;
      } catch (e) { break; }
    }
    return null;
  }
  function regionCaptureRect(s, host, pageRect) {
    var r = pageRect, w = window;
    try {
      while (w !== host) {
        var frame = w.frameElement, b = frame.getBoundingClientRect();
        r = { x: r.x + b.left + frame.clientLeft, y: r.y + b.top + frame.clientTop, width: r.width, height: r.height };
        w = w.parent;
        r = s.mod.intersectRect(r, { x: 0, y: 0, width: w.innerWidth, height: w.innerHeight });
        if (!r) return null;
      }
      return s.mod.outwardInt(r);
    } catch (e) { return null; }
  }
  async function regionLiveCapture(s, job, host, rect) {
    // Keep the real IPC promise on the card even after a UI timeout/exit.
    // Releasing the UI wait must never allow overlapping native captures.
    while (s.card._pvCaptureFlight && job.active()) await job.wait(s.card._pvCaptureFlight);
    if (!job.active()) return null;
    var delay = 40;
    try {
      if (!await job.wait(regionChromeHide(s)) || !job.active()) return null;
      while (job.active()) {
        var flight = Promise.resolve().then(function () {
          if (!job.active()) return null;
          return host.wsDaemonNativeCapture.capture({ rect: rect });
        }).catch(function () { return null; });
        s.card._pvCaptureFlight = flight;
        flight.then(function () {
          if (s.card._pvCaptureFlight === flight) s.card._pvCaptureFlight = null;
        });
        var response = await job.wait(flight);
        if (!job.active() || !response) return null;
        if (response.ok === true) {
          var bytes = Uint8Array.from(atob(response.png_base64), function (c) { return c.charCodeAt(0); });
          var blob = new Blob([bytes], { type: "image/png" });
          var image = await job.wait(createImageBitmap(blob).then(function (bitmap) {
            var density = s.mod.captureScale(rect, { width: bitmap.width, height: bitmap.height });
            bitmap.close();
            return { image: blob, density: density };
          }));
          return job.active() ? image : null;
        }
        if (response.error !== "busy") return null;
        // The timer is a bounded busy backoff, cancelled on replacement/exit.
        await new Promise(function (resolve) {
          var timer = setTimeout(resolve, Math.min(delay, Math.max(0, job.end - performance.now())));
          job.signal.then(function () { clearTimeout(timer); resolve(); });
        });
        delay = Math.min(250, delay * 2);
      }
    } catch (e) { return null; }
    finally { regionChromeShow(s); }
    return null;
  }
  function regionFrameProduce(s) {
    var pageRect = s.rect(), visible = regionVisibleRect(s);
    pageRect = pageRect && visible && s.mod.intersectRect(pageRect, visible);
    var rect = pageRect && s.spec.measure(s, pageRect), host = regionCaptureHost();
    var captureRect = host && pageRect && regionCaptureRect(s, host, pageRect);
    if (!rect || (host && !captureRect)) return Promise.resolve(null);
    var job = regionWork(s);
    var out = { rect: rect, image: null, raster: host ? "capture-failed" : "browser-fallback", rasterPending: !!host, lineage: null, lineageState: "unavailable", lineagePending: true };
    function publish() {
      if (job.current()) regionSetResult(s, out);
    }
    var lineage = regionLineage(s, job, rect).then(function (value) {
      out.lineagePending = false;
      out.lineage = value;
      out.lineageState = value ? "ok" : "unavailable";
      publish();
    });
    var raster = host ? regionLiveCapture(s, job, host, captureRect).then(function (value) {
      out.rasterPending = false;
      if (value) { out.image = value.image; out.density = value.density; out.raster = "ok"; }
      publish();
    }) : Promise.resolve();
    return Promise.all([lineage, raster]).then(function () {
      job.stop();
      if (s.work === job) s.work = null;
      return out;
    });
  }

  function regionOpen(card) {
    var kind = regionKind(card);
    if (card._pvRegion || !kind || !regionSupported() || !regionSessionOK(card)) return null;
    var spec = REGION_KINDS[kind], anchor = spec.anchor({ card: card });
    if (!anchor) return null;
    var s = {
      card: card, kind: kind, spec: spec, anchor: anchor, seq: ++regionSeq, mod: null, closed: false,
      layer: mk("div", "pv-rc-layer"), hint: mk("div", "pv-rc-hint"), box: mk("div", "pv-rc-box"), dims: mk("div", "pv-rc-dims"),
      sel: null, drag: null, result: null, resultSeq: 0, pending: null, invalid: false,
      note: null, noteGen: 0, noteText: "", content: null, thumbURL: "", chromeHidden: 0, frame: 0, cleanups: []
    };
    s.rect = function () { return regionRect(s); };
    s.anchorRect = {
      get left() { var r = s.rect(); return r ? r.x : 0; },
      get top() { var r = s.rect(); return r ? r.y : 0; },
      get right() { var r = s.rect(); return r ? r.x + r.width : 0; },
      get bottom() { var r = s.rect(); return r ? r.y + r.height : 0; },
      get width() { var r = s.rect(); return r ? r.width : 0; },
      get height() { var r = s.rect(); return r ? r.height : 0; }
    };
    var layer = s.layer;
    layer.setAttribute("data-bpc-exempt", "");
    layer.setAttribute("data-pv-capture-layer", "");
    s.hint.appendChild(mk("span", "pv-rc-hint-dot"));
    s.hint.appendChild(mk("span", "pv-rc-hint-txt", wsT("js.preview.capture.hint")));
    s.hint.firstChild.setAttribute("aria-hidden", "true");
    s.hint.setAttribute("role", "status");
    s.box.hidden = true;
    s.box.appendChild(s.dims);
    REGION_HANDLES.forEach(function (h) {
      var el = mk("span", "pv-rc-handle h-" + h);
      el.setAttribute("data-handle", h);
      el.setAttribute("aria-hidden", "true");
      s.box.appendChild(el);
    });
    var grip = mk("span", "pv-rc-grip");
    grip.setAttribute("data-handle", "move");
    grip.title = wsT("js.preview.capture.move");
    grip.appendChild(mk("span", "pv-rc-grip-dots"));
    s.box.appendChild(grip);
    layer.appendChild(s.box);
    layer.appendChild(s.hint);
    card._pvRegion = s;
    regionLive.push(s);
    card.body.setAttribute("data-pv-capture", "");
    card.body.appendChild(layer);
    regionBind(s);
    regionPlace(s);
    regionSyncButton(card);
    regionLoad().then(function (mod) {
      if (s.closed) return;
      s.mod = mod;
      layer.setAttribute("data-ready", "");
      regionPlace(s);
    }, function () {
      if (s.closed) return;
      regionToast(wsT("js.preview.capture.failed"));
      regionTeardown(card, "module");
    });
    return s;
  }

  function regionListen(s, target, type, fn, opts) {
    target.addEventListener(type, fn, opts);
    s.cleanups.push(function () { target.removeEventListener(type, fn, opts); });
  }
  function regionBind(s) {
    var layer = s.layer, body = s.card.body;
    function schedule() {
      if (s.frame || s.closed) return;
      s.frame = requestAnimationFrame(function () { s.frame = 0; if (!s.closed) regionPlace(s); });
    }
    s.cleanups.push(function () { if (s.frame) cancelAnimationFrame(s.frame); s.frame = 0; });
    regionListen(s, layer, "pointerdown", function (e) { regionDown(s, e); });
    regionListen(s, layer, "pointermove", function (e) { regionMove(s, e); });
    regionListen(s, layer, "pointerup", function (e) { regionUp(s, e); });
    regionListen(s, layer, "pointercancel", function (e) { regionUp(s, e); });
    regionListen(s, layer, "lostpointercapture", function (e) { regionUp(s, e); });
    regionListen(s, layer, "selectstart", function (e) { e.preventDefault(); });
    regionListen(s, layer, "dragstart", function (e) { e.preventDefault(); });
    regionListen(s, body, "scroll", schedule, { passive: true });
    regionListen(s, window, "resize", schedule, { passive: true });
    if (s.kind === "image" && !s.anchor.complete) regionListen(s, s.anchor, "load", schedule);
    if (s.kind === "frame") {
      regionListen(s, window, "message", function (e) {
        var p = s.lineagePending, item = regionFrameItem(s);
        if (!p || !item || e.source !== item.frame.contentWindow) return;
        var response = s.mod.parseLineageResponse(e.data);
        if (response && response.id === p.id) p.finish(response.ok ? response.lineage : null);
      });
      regionListen(s, s.anchor, "load", function () {
        regionInvalidate(s);
        regionNoteClose(s);
        if (s.sel) regionProduce(s);
      });
    }
    if (typeof ResizeObserver === "function") {
      var ro = new ResizeObserver(schedule);
      ro.observe(body);
      s.cleanups.push(function () { ro.disconnect(); });
    }
    regionListen(s, doc, "keydown", function (e) {
      if (e.key !== "Escape" || e.isComposing) return;
      // An open note popup owns Esc; its cancel ends camera mode.
      if (s.note) return;
      e.preventDefault();
      e.stopPropagation();
      regionTeardown(s.card, "escape");
    }, true);
  }

  // regionScale is layer-local px per viewport px (undoes board zoom or
  // any transform on an ancestor).
  function regionScale(s) {
    var w = s.layer.getBoundingClientRect().width;
    return w > 0 && s.layer.offsetWidth > 0 ? s.layer.offsetWidth / w : 1;
  }
  function regionAnchorBox(s) {
    var r = s.anchor && s.anchor.isConnected ? s.anchor.getBoundingClientRect() : null;
    return r && r.width > 0 && r.height > 0 ? r : null;
  }
  // The selection is stored as fractions of the anchor box so it follows
  // scrolling and zoom; regionRect is its current viewport rect.
  function regionRect(s) {
    var a = s.sel && regionAnchorBox(s);
    if (!a) return null;
    return { x: a.left + s.sel.fx * a.width, y: a.top + s.sel.fy * a.height, width: s.sel.fw * a.width, height: s.sel.fh * a.height };
  }
  function regionSetRect(s, r) {
    var a = regionAnchorBox(s);
    s.sel = a && r ? { fx: (r.x - a.left) / a.width, fy: (r.y - a.top) / a.height, fw: r.width / a.width, fh: r.height / a.height } : null;
  }
  // regionVisibleRect is the drawable area in viewport px: the kind's
  // content rect clipped to the layer, the viewport, and every clipping
  // ancestor between the anchor and the card body.
  function regionVisibleRect(s) {
    if (!s.mod || !s.anchor || !s.anchor.isConnected) return null;
    var content = s.spec.bounds(s);
    if (!content) return null;
    var lr = s.layer.getBoundingClientRect(), clips = [
      { x: lr.left, y: lr.top, width: lr.width, height: lr.height },
      { x: 0, y: 0, width: window.innerWidth || root.clientWidth, height: window.innerHeight || root.clientHeight }
    ];
    for (var el = s.anchor.parentElement; el && el !== s.card.body; el = el.parentElement) {
      var cs = window.getComputedStyle(el);
      if (cs.overflowX !== "visible" || cs.overflowY !== "visible") {
        var cr = el.getBoundingClientRect();
        clips.push({ x: cr.left, y: cr.top, width: cr.width, height: cr.height });
      }
    }
    return s.mod.intersectRect.apply(null, [content].concat(clips));
  }
  function regionPlace(s) {
    var body = s.card.body, st = s.layer.style;
    st.left = body.scrollLeft + "px";
    st.top = body.scrollTop + "px";
    st.width = body.clientWidth + "px";
    st.height = body.clientHeight + "px";
    regionRender(s);
    if (s.note && window.BoardPopupComposer && window.BoardPopupComposer.shared) window.BoardPopupComposer.shared().reposition();
  }
  function regionRender(s) {
    var r = s.rect(), box = s.box;
    s.layer.classList.toggle("has-selection", !!r);
    if (!r) {
      box.hidden = true;
    } else {
      var lr = s.layer.getBoundingClientRect(), k = regionScale(s), top = (r.y - lr.top) * k;
      box.hidden = false;
      box.style.left = (r.x - lr.left) * k + "px";
      box.style.top = top + "px";
      box.style.width = r.width * k + "px";
      box.style.height = r.height * k + "px";
      box.classList.toggle("is-near-top", top < 24);
      var m = s.mod && s.spec.measure(s, r);
      s.dims.textContent = m ? m.width + " × " + m.height + " " + s.spec.unit : "—";
    }
    var warn = s.invalid && !s.drag;
    s.hint.hidden = !!r && !warn;
    s.hint.classList.toggle("is-warn", warn);
    s.hint.lastChild.textContent = warn ? wsT("js.preview.capture.invalid") : wsT("js.preview.capture.hint");
  }

  function regionClampPoint(b, x, y) {
    return { x: Math.max(b.x, Math.min(b.x + b.width, x)), y: Math.max(b.y, Math.min(b.y + b.height, y)) };
  }
  function regionDown(s, e) {
    if (!s.mod || s.drag || !e.isPrimary || (e.pointerType === "mouse" && e.button !== 0)) return;
    e.preventDefault();
    e.stopPropagation();
    var bounds = regionVisibleRect(s);
    if (!bounds) return;
    var hit = e.target && e.target.closest ? e.target.closest("[data-handle]") : null;
    var handle = hit && s.box.contains(hit) ? hit.getAttribute("data-handle") : null, cur = s.rect();
    if (!handle && cur && e.clientX >= cur.x && e.clientX <= cur.x + cur.width && e.clientY >= cur.y && e.clientY <= cur.y + cur.height) handle = "move";
    var orig = cur && s.mod.intersectRect(cur, bounds);
    if (handle && orig) {
      s.drag = { id: e.pointerId, handle: handle, x0: e.clientX, y0: e.clientY, orig: orig, bounds: bounds, moved: false };
    } else {
      var p = regionClampPoint(bounds, e.clientX, e.clientY);
      s.drag = { id: e.pointerId, handle: null, x0: p.x, y0: p.y, bounds: bounds, moved: false };
    }
    try { s.layer.setPointerCapture(e.pointerId); } catch (err) {}
    s.layer.setAttribute("data-drag", s.drag.handle || "draw");
    s.box.classList.toggle("is-moving", s.drag.handle === "move");
  }
  function regionMove(s, e) {
    var d = s.drag;
    if (!d || e.pointerId !== d.id) return;
    e.preventDefault();
    var r;
    if (d.handle) {
      r = s.mod.adjustRect(d.orig, d.handle, e.clientX - d.x0, e.clientY - d.y0, d.bounds);
    } else {
      var p = regionClampPoint(d.bounds, e.clientX, e.clientY);
      r = s.mod.rectFromPoints(d.x0, d.y0, p.x, p.y);
      // A press without a real drag leaves the current selection alone.
      if (!d.moved && (r.width < s.mod.MIN_SELECTION || r.height < s.mod.MIN_SELECTION)) return;
      if (!d.moved) regionNoteClose(s);
    }
    if (!d.moved) regionInvalidate(s);
    d.moved = true;
    regionSetRect(s, r);
    regionPlace(s);
  }
  function regionUp(s, e) {
    var d = s.drag;
    if (!d || e.pointerId !== d.id) return;
    s.drag = null;
    s.layer.removeAttribute("data-drag");
    s.box.classList.remove("is-moving");
    try { if (s.layer.hasPointerCapture(d.id)) s.layer.releasePointerCapture(d.id); } catch (err) {}
    if (!d.moved) { regionRender(s); return; }
    var r = s.rect();
    if (!d.handle && (!r || r.width < s.mod.MIN_SELECTION || r.height < s.mod.MIN_SELECTION)) {
      regionSetRect(s, null);
      regionRender(s);
      return;
    }
    // A cancelled pointer still leaves the selection it drew; settle it.
    regionProduce(s);
  }

  // regionProduce runs the kind's produce hook for the settled selection;
  // only the latest request may publish (resultSeq).
  function regionProduce(s) {
    regionInvalidate(s);
    var seq = s.resultSeq;
    var p = Promise.resolve().then(function () {
      return s.closed || seq !== s.resultSeq ? null : s.spec.produce(s);
    }).then(function (res) {
      if (s.closed || seq !== s.resultSeq) return;
      s.pending = null;
      regionSetResult(s, res || null);
    }, function () {
      if (s.closed || seq !== s.resultSeq) return;
      s.pending = null;
      regionSetResult(s, null);
    });
    s.pending = p;
    return p;
  }
  function regionSetResult(s, res) {
    var image = res && res.image;
    if (image !== s.thumbBlob) {
      if (s.thumbURL) URL.revokeObjectURL(s.thumbURL);
      s.thumbURL = image ? URL.createObjectURL(image) : "";
      s.thumbBlob = image;
    }
    s.result = res;
    s.invalid = !res;
    regionRender(s);
    if (!res) { regionNoteClose(s); return; }
    regionContent(s);
    regionNoteOpen(s);
  }

  // regionContent (re)builds the note's content node in place: path chip,
  // rect chip, reselect, thumbnail or omitted notice, and the lineage box
  // on frame cards.
  function regionContent(s) {
    var res = s.result, path = regionPath(s.card), c = s.content;
    if (!c) {
      c = s.content = mk("div", "pv-rc-note");
      c.setAttribute("data-pv-capture-note", "");
    }
    c.textContent = "";
    var chips = mk("div", "pv-rc-chips");
    var pathChip = mk("span", "pv-rc-path", "@" + baseName(path));
    pathChip.title = path;
    chips.appendChild(pathChip);
    var r = res.rect, rectChip = mk("span", "pv-rc-rect", r.x + ", " + r.y + " · " + r.width + "×" + r.height + " " + s.spec.unit);
    rectChip.title = rectChip.textContent;
    chips.appendChild(rectChip);
    var again = mk("button", "pv-rc-reselect", wsT("js.preview.capture.reselect"));
    again.type = "button";
    again.title = wsT("js.preview.capture.reselect.title");
    again.addEventListener("click", function (e) {
      e.preventDefault();
      regionReselect(s);
    });
    chips.appendChild(again);
    c.appendChild(chips);
    var row = mk("div", "pv-rc-row");
    if (res.image && s.thumbURL) {
      var wrap = mk("div", "pv-rc-thumb"), img = mk("img", "pv-rc-thumb-img");
      if (res.density) img.onload = function () {
        img.style.width = img.naturalWidth / res.density.sx + "px";
        img.style.height = img.naturalHeight / res.density.sy + "px";
      };
      img.src = s.thumbURL;
      img.alt = wsT("js.preview.capture.thumb");
      wrap.appendChild(img);
      wrap.appendChild(mk("span", "pv-rc-thumb-badge", "PNG"));
      row.appendChild(wrap);
    } else {
      var omitted = mk("div", "pv-rc-omitted");
      omitted.setAttribute("data-raster", res.rasterPending ? "pending" : res.raster);
      omitted.innerHTML = '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="M12 8v4"/><path d="M12 16h.01"/></svg>';
      omitted.appendChild(mk("span", "", res.rasterPending ? wsT("js.loading") : res.raster === "browser-fallback" ? wsT("js.preview.capture.fallback") : wsT("js.preview.capture.rasterfailed")));
      row.appendChild(omitted);
    }
    if (s.kind === "frame") row.appendChild(regionLineageBox(res));
    c.appendChild(row);
    return c;
  }
  function regionLineageBox(res) {
    var box = mk("div", "pv-rc-lineage"), head = mk("div", "pv-rc-lineage-head"), l = res.lineage;
    box.setAttribute("data-lineage", res.lineageState);
    head.appendChild(mk("span", "pv-rc-lineage-lbl", wsT("js.preview.capture.lineage")));
    if (l) head.appendChild(mk("span", "pv-rc-lineage-count", wsT("js.preview.capture.lineage.count", String(l.chain.length + 1))));
    box.appendChild(head);
    var chain = mk("div", "pv-rc-lineage-chain", l ? l.chain.concat(l.target).join(" > ") : res.lineagePending ? wsT("js.loading") : wsT("js.preview.capture.lineage.unavailable"));
    chain.title = chain.textContent;
    box.appendChild(chain);
    if (l && l.text) box.appendChild(mk("div", "pv-rc-lineage-excerpt", l.text));
    return box;
  }

  function regionNoteValue() {
    var ta = doc.querySelector('.bpc-pop[data-kind="capture-note"] .bpc-input');
    return ta ? ta.value : "";
  }
  function regionNoteOpen(s) {
    if (s.closed || !s.result) return;
    if (s.note) {
      if (window.BoardPopupComposer && window.BoardPopupComposer.shared) window.BoardPopupComposer.shared().reposition();
      return;
    }
    var gen = ++s.noteGen;
    s.note = window.WsComposer.openCaptureNote({
      key: "preview-capture:" + s.seq, title: baseName(regionPath(s.card)), content: s.content, value: s.noteText,
      anchorRect: s.anchorRect, applyLabel: wsT("js.preview.capture.attach"),
      onApply: function (text) {
        if (gen !== s.noteGen) return;
        s.note = null;
        s.noteText = typeof text === "string" ? text : "";
        regionApply(s, s.noteText);
      },
      onCancel: function (reason) {
        if (gen !== s.noteGen) return;
        s.note = null;
        regionTeardown(s.card, reason || "cancel");
      }
    });
  }
  // regionNoteClose closes the note on the overlay's own behalf (a new draw,
  // reselect, an empty crop), keeping its typed text for the next open.
  function regionNoteClose(s) {
    if (!s.note) return;
    s.noteText = regionNoteValue() || s.noteText;
    s.noteGen++;
    var n = s.note;
    s.note = null;
    n.close("reselect");
  }
  function regionReselect(s) {
    regionNoteClose(s);
    regionInvalidate(s);
    s.invalid = false;
    regionSetRect(s, null);
    regionRender(s);
  }
  function regionApply(s, text) {
    function go() {
      if (s.closed) return;
      var res = s.result;
      if (!res) { s.invalid = true; regionRender(s); return; }
      var out = window.WsComposer.addPreviewRegionCapture({
        path: regionPath(s.card), card: s.kind, rect: res.rect, image: res.image, raster: res.raster,
        lineage: res.lineage, lineageState: res.lineageState, note: text
      });
      if (out && out.ok) { regionTeardown(s.card, "applied"); return; }
      if (out && out.reason === "no-session") {
        regionToast(wsT("js.preview.capture.nocomposer"));
        regionTeardown(s.card, "no-session");
        return;
      }
      regionToast(wsT("js.preview.capture.rejected"));
      regionNoteOpen(s);
    }
    // Run after the popup finishes its own apply bookkeeping, and after any
    // produce still in flight for the latest selection. Re-check after a
    // replacement while waiting, rather than attaching a previous generation.
    function latest() {
      var pending = s.pending;
      return Promise.resolve(pending).then(function () {
        if (!s.closed && s.pending && s.pending !== pending) return latest();
        go();
      });
    }
    latest();
  }

  // Chrome hide/show for a live pixel capture (leaf 6): hides the overlay
  // layer and the capture note while the page is captured. Calls nest;
  // regionChromeHide resolves after the hidden state has been painted.
  function regionChromeHide(s) {
    if (!s || s.closed) return Promise.resolve(false);
    if (s.chromeHidden++ === 0) {
      s.layer.setAttribute("data-chrome", "hidden");
      root.setAttribute("data-pv-capture-chrome", "hidden");
    }
    return new Promise(function (resolve) {
      requestAnimationFrame(function () { requestAnimationFrame(function () { resolve(!s.closed); }); });
    });
  }
  function regionChromeShow(s) {
    if (!s || s.chromeHidden <= 0) return;
    if (--s.chromeHidden === 0) {
      s.layer.removeAttribute("data-chrome");
      if (!regionLive.some(function (o) { return o.chromeHidden > 0; })) root.removeAttribute("data-pv-capture-chrome");
    }
  }

  // regionTeardown ends a card's camera mode: closes its note, runs every
  // cleanup, removes the layer, revokes the thumbnail, and resyncs the
  // header button. Safe to call on cards without a session.
  function regionTeardown(card, reason) {
    var s = card && card._pvRegion;
    if (!s) return;
    card._pvRegion = null;
    s.closed = true;
    regionInvalidate(s);
    var i = regionLive.indexOf(s);
    if (i >= 0) regionLive.splice(i, 1);
    if (s.note) {
      s.noteGen++;
      var n = s.note;
      s.note = null;
      n.close("close");
    }
    if (s.drag) {
      try { if (s.layer.hasPointerCapture(s.drag.id)) s.layer.releasePointerCapture(s.drag.id); } catch (err) {}
      s.drag = null;
    }
    s.cleanups.splice(0).forEach(function (fn) { try { fn(); } catch (err) {} });
    if (s.chromeHidden) { s.chromeHidden = 1; regionChromeShow(s); }
    if (s.layer.parentNode) s.layer.parentNode.removeChild(s.layer);
    if (card.body && card.body.removeAttribute) card.body.removeAttribute("data-pv-capture");
    if (s.thumbURL) { URL.revokeObjectURL(s.thumbURL); s.thumbURL = ""; }
    if (reason === "session") regionToast(wsT("js.preview.capture.cancelled.session"));
    regionSyncButton(card);
  }
  // regionSessionLost cancels every open capture with a notice when the
  // session goes away (3344); global cards keep a disabled camera.
  function regionSessionLost() {
    regionLive.slice().forEach(function (s) { regionTeardown(s.card, "session"); });
    globalPreviews.forEach(regionSyncButton);
  }
  function regionSessionBack() { globalPreviews.forEach(regionSyncButton); }
