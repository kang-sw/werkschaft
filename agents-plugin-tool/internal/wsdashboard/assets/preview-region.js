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
  // Literal key maps keep every notice discoverable by the locale key sweep.
  var REGION_RASTER_NOTICE = {
    "older-shell": "js.preview.capture.fallback.older-shell",
    "secondary-window": "js.preview.capture.fallback.secondary-window",
    "unavailable": "js.preview.capture.fallback.unavailable",
    "capture-failed": "js.preview.capture.rasterfailed"
  };
  var REGION_LINEAGE_NOTICE = {
    empty: "js.preview.capture.lineage.empty",
    timeout: "js.preview.capture.lineage.timeout",
    unavailable: "js.preview.capture.lineage.unavailable"
  };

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
      bounds: function (s, geometry) {
        var img = s.anchor;
        if (!img || !img.naturalWidth || !img.naturalHeight) return null;
        var r = geometry ? geometry.anchor : regionAnchorBox(s), fit = window.getComputedStyle(img).objectFit || "fill";
        if (!r) return null;
        return s.mod.imageContentRect({ x: r.left, y: r.top, width: r.width, height: r.height },
          { width: img.naturalWidth, height: img.naturalHeight }, fit);
      },
      measure: function (s, sel, geometry) {
        var img = s.anchor, content = sel && (geometry ? geometry.content : this.bounds(s));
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
            var ctx = cv.getContext("2d");
            ctx.drawImage(img, crop.x, crop.y, crop.width, crop.height, 0, 0, crop.width, crop.height);
            if (s.annotate && s.annotate.strokes().length > 0) {
              s.mod.compositeStrokesOnCanvas(ctx, s.annotate.strokes(), crop, { width: crop.width, height: crop.height });
            }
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
      bounds: function (s, geometry) {
        var r = geometry ? geometry.anchor : regionAnchorBox(s);
        return r && r.width > 0 && r.height > 0 ? { x: r.left, y: r.top, width: r.width, height: r.height } : null;
      },
      // The frame rect is in the iframe's CSS px: undo any outer scale with
      // the layer's own ratio, then the card's preview zoom.
      measure: function (s, sel, geometry, exact) {
        var box = sel && (geometry ? geometry.content : this.bounds(s));
        if (!box) return null;
        var k = geometry ? geometry.scale : regionScale(s), z = s.card._previewZoom || 1;
        var r = s.mod.toFrameRect(
          { x: sel.x * k, y: sel.y * k, width: sel.width * k, height: sel.height * k },
          { x: box.x * k, y: box.y * k, width: box.width * k, height: box.height * k }, z);
        if (!exact) r = s.mod.outwardInt(r);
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
  function regionInvalidate(s, keepProducing) {
    s.resultSeq++;
    if (s.work) { s.work.stop(); s.work = null; }
    if (s.lineagePending) s.lineagePending.finish(null);
    s.result = null;
    s.pending = null;
    if (!keepProducing && s.annotate) s.annotate.setProducing(false);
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
  // regionLineage resolves the frame's reply as { outcome, lineage, context }:
  // "answered" for a correlated reply, "timeout" when the job deadline
  // elapsed first, and "unavailable" for a frame that cannot be asked or a
  // failed post (the message listener ignores uncorrelated replies).
  function regionLineage(s, job, rect) {
    var item = regionFrameItem(s);
    if (!item || !s.mod.previewFrame(item.frame)) return Promise.resolve({ outcome: "unavailable", lineage: null, context: null });
    var request;
    var answer = new Promise(function (resolve) {
      request = {
        id: ++regionLineageSeq,
        finish: function (reply) {
          if (s.lineagePending === request) s.lineagePending = null;
          resolve(reply);
        }
      };
      s.lineagePending = request;
      try { item.frame.contentWindow.postMessage({ wsPreviewLineage: { id: request.id, rect: rect } }, "*"); }
      catch (e) { request.finish({ outcome: "unavailable", lineage: null, context: null }); }
    });
    return job.wait(answer).then(function (reply) {
      request.finish(null);
      // A null settles only through the job signal (deadline) or an
      // invalidation; the latter never publishes, so a current job timed out.
      return reply || { outcome: job.current() ? "timeout" : "unavailable", lineage: null, context: null };
    });
  }
  // regionLineageOutcome is the captureLineageState input for a reply. Only
  // a complete, valid context proves an answer: a partial one can stem from
  // nested frames or node bounds as well as the collector deadline.
  function regionLineageOutcome(reply) {
    var c = reply && reply.outcome === "answered" ? reply.context : null;
    return { timedOut: !!reply && reply.outcome === "timeout", answered: !!c && !c.partial, hits: c ? c.hits.length : 0 };
  }
  // regionLineageView projects a frame result's context (or, without hits,
  // its legacy single lineage) and derives the lineage state from it.
  function regionLineageView(s, res) {
    var projection = (res.context && s.mod.projectCaptureContext(res.context)) || s.mod.legacyLineageProjection(res.lineage || null) || null;
    return { projection: projection, lineageState: s.mod.captureLineageState(projection, res.lineageOutcome || {}) };
  }
  // regionCaptureClassify finds the native capture host for start, or why
  // there is none, across the accessible same-origin ancestors (the bridge
  // can live on the outer shell rather than the session iframe). Priority:
  // a valid host (capture.rect.v1 with a callable bridge), then a secondary
  // window without capture.rect.v1, then an older shell (a declaration or a
  // capture.v1 bridge without capture.rect.v1), else "unavailable" (a plain
  // browser or a bridge that is not ready). Reading a cross-origin parent
  // throws and ends the walk. caps is the WsDesktopCaps API.
  function regionCaptureClassify(start, caps) {
    var secondary = false, older = false;
    for (var w = start; w;) {
      try {
        var isSecondary = w.werkschaftSecondary === true, c = caps ? caps.forWindow(w) : null;
        var rect = !!(c && c.has("capture.rect.v1"));
        if (rect && w.wsDaemonNativeCapture && typeof w.wsDaemonNativeCapture.capture === "function") return { host: w, cause: "ok" };
        if (!rect && isSecondary) secondary = true;
        if (!rect && c && (c.present() || c.has("capture.v1"))) older = true;
        if (w === w.parent) break;
        w = w.parent;
      } catch (e) { break; }
    }
    return { host: null, cause: secondary ? "secondary-window" : older ? "older-shell" : "unavailable" };
  }
  function regionCaptureHost() {
    return regionCaptureClassify(window, window.WsDesktopCaps || null);
  }
  function regionCaptureRect(s, host, pageRect) {
    return regionProjectRect(s, pageRect, host);
  }
  async function regionLiveCapture(s, job, host, expected) {
    // Keep the real IPC promise on the card even after a UI timeout/exit.
    // Releasing the UI wait must never allow overlapping native captures.
    while (s.card._pvCaptureFlight && job.active()) await job.wait(s.card._pvCaptureFlight);
    if (!job.active()) return null;
    var delay = 40, rect;
    try {
      if (!await job.wait(regionChromeHide(s)) || !job.active()) return null;
      while (job.active()) {
        var flight = Promise.resolve().then(function () {
          if (!job.active()) return null;
          // Every wait (prior IPC, chrome hide, busy retry) can move or clip
          // the selection. Re-read immediately before IPC; preserve the
          // content rect shared with lineage, or omit the raster.
          var page = s.rect(), visible = regionVisibleRect(s);
          page = page && visible && s.mod.intersectRect(page, visible);
          var projection = page && regionCaptureRect(s, host, page);
          var measured = projection && s.spec.measure(s, projection.pageRect);
          if (!measured || ["x", "y", "width", "height"].some(function (key) { return measured[key] !== expected[key]; })) return null;
          rect = projection.rect;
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
    var found = regionCaptureHost(), host = found.host, projection = host && pageRect && regionCaptureRect(s, host, pageRect);
    if (host) pageRect = projection && projection.pageRect;
    var selection = pageRect && s.spec.measure(s, pageRect, null, true);
    if (!selection) return Promise.resolve(null);
    // Keep the legacy integer rect, but never enlarge the snippet boundary.
    var rect = s.mod.outwardInt(selection);
    var job = regionWork(s);
    var out = { rect: rect, image: null, raster: host ? "capture-failed" : found.cause, rasterPending: !!host, lineage: null, lineageState: "unavailable", lineagePending: true, projection: null };
    function publish() {
      if (job.current()) regionSetResult(s, out);
    }
    var lineage = regionLineage(s, job, selection).then(function (reply) {
      out.lineagePending = false;
      out.lineage = reply.lineage || null;
      out.context = reply.context || s.mod.regionContext(null, rect, "frame");
      out.lineageOutcome = regionLineageOutcome(reply);
      var view = regionLineageView(s, out);
      out.projection = view.projection;
      out.lineageState = view.lineageState;
      publish();
    });
    var raster = host ? regionLiveCapture(s, job, host, rect).then(function (value) {
      if (!job.current()) return;
      if (value && value.image) {
        var strokes = s.annotate ? s.annotate.strokes() : [];
        if (strokes.length > 0) {
          return s.mod.compositeStrokesOnBlob(doc, value.image, strokes, selection).then(function (baked) {
            if (!job.current()) return;
            out.rasterPending = false;
            out.image = baked;
            out.density = value.density;
            out.raster = "ok";
            publish();
          });
        }
        out.rasterPending = false;
        out.image = value.image;
        out.density = value.density;
        out.raster = "ok";
        publish();
        return;
      }
      out.rasterPending = false;
      if (s.annotate && s.annotate.hasStrokes()) s.annotate.clearSilent();
      publish();
    }) : Promise.resolve();
    return Promise.all([lineage, raster]).then(function () {
      job.stop();
      if (s.work === job) s.work = null;
      return out;
    });
  }

  function regionCanAnnotate(s) {
    return !!(s.mod && s.annotate && (s.kind === "image" || !!regionCaptureHost().host));
  }
  function regionLayoutSnapshot(s, geometry) {
    var g = geometry || regionRead(s);
    var sourceSize = null;
    if (s.kind === "image") {
      sourceSize = s.anchor && s.anchor.naturalWidth && s.anchor.naturalHeight
        ? { width: s.anchor.naturalWidth, height: s.anchor.naturalHeight }
        : null;
    } else if (s.kind === "frame" && g.content) {
      var z = s.card._previewZoom || 1;
      sourceSize = { width: (g.content.width * g.scale) / z, height: (g.content.height * g.scale) / z };
    }
    return {
      layerSize: { width: g.width, height: g.height },
      layerOrigin: { x: g.layer.x, y: g.layer.y },
      layerScale: g.scale,
      selectionClient: g.rect !== undefined ? g.rect : regionRect(s, g.anchor),
      contentClient: g.content,
      sourceSize: sourceSize,
      visibleBoundsClient: g.visibleLayer !== undefined
        ? g.visibleLayer
        : (s.annotate && s.annotate.isActive() ? regionVisibleLayerRect(s, g) : null),
      dpr: window.devicePixelRatio || 1
    };
  }

  function regionOpen(card) {
    var kind = regionKind(card);
    if (card._pvRegion || !kind || !regionSupported() || !regionSessionOK(card)) return null;
    var spec = REGION_KINDS[kind], anchor = spec.anchor({ card: card });
    if (!anchor) return null;
    var s = {
      card: card, kind: kind, spec: spec, anchor: anchor, seq: ++regionSeq, mod: null, closed: false,
      annotate: null, fromStep2: false,
      layer: mk("div", "pv-rc-layer"), hint: mk("div", "pv-rc-hint"), box: mk("div", "pv-rc-box"), dims: mk("div", "pv-rc-dims"),
      sel: null, drag: null, result: null, resultSeq: 0, pending: null, invalid: false,
      note: null, noteGen: 0, noteText: "", content: null, thumbURL: "", chromeHidden: 0, frame: 0, cleanups: []
    };
    s.rect = function () { return regionRect(s); };
    // Popup positioning reuses the render snapshot instead of measuring the
    // same anchor again for each DOMRect property.
    s.anchorRect = {
      get left() { var r = s.popupRect; return r ? r.x : 0; },
      get top() { var r = s.popupRect; return r ? r.y : 0; },
      get right() { var r = s.popupRect; return r ? r.x + r.width : 0; },
      get bottom() { var r = s.popupRect; return r ? r.y + r.height : 0; },
      get width() { var r = s.popupRect; return r ? r.width : 0; },
      get height() { var r = s.popupRect; return r ? r.height : 0; }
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
      if (typeof mod.createAnnotationOverlay === "function") {
        s.annotate = mod.createAnnotationOverlay({
          doc: doc,
          layer: s.layer,
          t: wsT,
          readLayout: function () { return regionLayoutSnapshot(s, null); },
          isNoteOpen: function () { return !!s.note; },
          isHostDragging: function () { return !!s.drag; },
          onNext: function () { regionNext(s); },
          onCancel: function () { regionTeardown(s.card, "escape"); },
          onMutate: function () { regionInvalidate(s); }
        });
      }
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
    s.schedule = schedule;
    s.cleanups.push(function () { if (s.frame) cancelAnimationFrame(s.frame); s.frame = 0; s.pointer = null; });
    regionListen(s, layer, "pointerdown", function (e) { regionDown(s, e); });
    regionListen(s, layer, "pointermove", function (e) { regionMove(s, e); });
    regionListen(s, layer, "pointerup", function (e) { regionUp(s, e); });
    regionListen(s, layer, "pointercancel", function (e) { regionUp(s, e); });
    regionListen(s, layer, "lostpointercapture", function (e) { regionUp(s, e); });
    regionListen(s, layer, "selectstart", function (e) { e.preventDefault(); });
    regionListen(s, layer, "dragstart", function (e) { e.preventDefault(); });
    regionListen(s, doc, "scroll", schedule, { passive: true, capture: true });
    regionListen(s, window, "resize", schedule, { passive: true });
    if (s.kind === "image" && !s.anchor.complete) regionListen(s, s.anchor, "load", schedule);
    if (s.kind === "frame") {
      regionListen(s, window, "message", function (e) {
        var p = s.lineagePending, item = regionFrameItem(s);
        if (!p || !item || e.origin !== "null" || e.source !== item.frame.contentWindow) return;
        var response = s.mod.parseLineageResponse(e.data);
        // An uncorrelated reply (malformed, or a superseded request's) is
        // ignored: page script can post anything, and it must not preempt
        // the genuine reply. A request no reply answers ends as a timeout.
        if (!response || response.id !== p.id) return;
        p.finish({ outcome: "answered", lineage: response.lineage, context: s.mod.validFrameContext(e.data.wsPreviewLineage.context) });
      });
      regionListen(s, s.anchor, "load", function () {
        var hadNote = !!s.note;
        regionInvalidate(s);
        regionNoteClose(s);
        if (s.sel) {
          if (s.fromStep2 && s.annotate && !hadNote) regionPlace(s);
          else regionProduce(s);
        }
      });
    }
    if (typeof ResizeObserver === "function") {
      var ro = new ResizeObserver(schedule);
      ro.observe(body);
      s.cleanups.push(function () { ro.disconnect(); });
    }
    regionListen(s, doc, "keydown", function (e) {
      if (s.annotate && s.annotate.handleKeyDown(e)) return;
      if (e.key !== "Escape" || e.isComposing || e.defaultPrevented) return;
      // An open note popup owns Esc; its cancel ends camera mode.
      if (s.note) return;
      e.preventDefault();
      e.stopPropagation();
      if (s.drag) return;
      regionTeardown(s.card, "escape");
    }, true);
  }

